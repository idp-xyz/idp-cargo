-- IDP-Cargo BOOK V2.127 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- One air consolidation, one MAWB, several bookings (验收标准_阶段5_打板与ULD.md 八.6a, the owner's decision of 2026-12-03):
-- the live bookings of an air consolidation may share the carrier's MAWB number when they fall under the same master
-- contract as BOOK can check it: the same consolidation, carrier and legal entity, from the same origin to the same
-- destination. Bookings of another consolidation still may not hold it; whether the airline accepts the bookings under
-- one AWB is checked by people. Every other reference stays unique among the carrier's live bookings, as 000001 had it.
-- The holders must still agree whenever one of them changes (at commit). 000001 and 000002 are otherwise unchanged.

DROP INDEX cargo_book.carrier_reference_live;
CREATE UNIQUE INDEX carrier_reference_live ON cargo_book.carrier_reference (tenant_id, carrier_party_id, ref_type, value)
  WHERE live AND ref_type <> 'MAWB_NUMBER';

-- A booking's route as its latest request states it: the first leg's loading and the last leg's discharge.
CREATE FUNCTION cargo_book.booking_route(p_tenant text, p_booking text, OUT origin text, OUT destination text) LANGUAGE sql STABLE AS $fn$
  WITH v AS (SELECT max(version_no) AS version_no FROM cargo_book.booking_request_version WHERE tenant_id = p_tenant AND booking_id = p_booking)
  SELECT (SELECT l.loading_code FROM cargo_book.booking_request_leg l, v WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no LIMIT 1),
    (SELECT l.discharge_code FROM cargo_book.booking_request_leg l, v WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no DESC LIMIT 1)
$fn$;

-- A live MAWB number is held by bookings of one master contract only: every other live booking of the carrier holding it
-- is an air consolidation booking of the same consolidation, legal entity and route. Claims of one number wait for each
-- other (a transaction-scoped advisory lock on the tenant, carrier and number). The refusal carries 000001's index name,
-- so BOOK answers it as before (the reference in use).
CREATE FUNCTION cargo_book.check_shared_mawb() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  b cargo_book.carrier_booking;
  o text;
  d text;
BEGIN
  IF NEW.ref_type <> 'MAWB_NUMBER' OR NOT NEW.live THEN
    RETURN NEW;
  END IF;
  PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id || '|' || NEW.carrier_party_id || '|' || NEW.value, 0));
  SELECT * INTO b FROM cargo_book.carrier_booking WHERE tenant_id = NEW.tenant_id AND booking_id = NEW.booking_id;
  SELECT r.origin, r.destination INTO o, d FROM cargo_book.booking_route(NEW.tenant_id, NEW.booking_id) r;
  IF EXISTS (SELECT 1 FROM cargo_book.carrier_reference r JOIN cargo_book.carrier_booking x ON x.tenant_id = r.tenant_id AND x.booking_id = r.booking_id
       WHERE r.tenant_id = NEW.tenant_id AND r.carrier_party_id = NEW.carrier_party_id AND r.ref_type = 'MAWB_NUMBER' AND r.value = NEW.value
         AND r.live AND r.booking_id <> NEW.booking_id
         AND (x.kind <> 'AIR_CONSOL' OR b.kind <> 'AIR_CONSOL' OR x.consumer_kind <> b.consumer_kind OR x.consumer_id <> b.consumer_id
           OR x.legal_entity_id <> b.legal_entity_id
           OR NOT EXISTS (SELECT 1 FROM cargo_book.booking_route(x.tenant_id, x.booking_id) y WHERE y.origin = o AND y.destination = d))) THEN
    RAISE EXCEPTION 'cargo_book: MAWB % of carrier % is held by a live booking under another master contract', NEW.value, NEW.carrier_party_id
      USING ERRCODE = 'unique_violation', CONSTRAINT = 'carrier_reference_live';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER carrier_reference_shared_mawb BEFORE INSERT OR UPDATE OF live ON cargo_book.carrier_reference
  FOR EACH ROW EXECUTE FUNCTION cargo_book.check_shared_mawb();

-- Whether the live holders of a MAWB number fall under one master contract: one holder, or air consolidation bookings
-- all of one consolidation, legal entity and route.
CREATE FUNCTION cargo_book.mawb_holders_agree(p_tenant text, p_carrier text, p_value text) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT count(DISTINCT x.booking_id) <= 1 OR (bool_and(x.kind = 'AIR_CONSOL' AND x.consumer_id IS NOT NULL)
    AND count(DISTINCT concat_ws('|', x.consumer_kind, x.consumer_id, x.legal_entity_id, rt.origin, rt.destination)) = 1)
  FROM cargo_book.carrier_reference r JOIN cargo_book.carrier_booking x ON x.tenant_id = r.tenant_id AND x.booking_id = r.booking_id
    CROSS JOIN LATERAL cargo_book.booking_route(x.tenant_id, x.booking_id) rt
  WHERE r.tenant_id = p_tenant AND r.carrier_party_id = p_carrier AND r.ref_type = 'MAWB_NUMBER' AND r.value = p_value AND r.live
$fn$;

-- At commit, whenever a booking holding a live MAWB number changes (its consolidation, its legal entity, its status) or
-- a new request version states its route: the number's live holders still agree (V2.127's review H2; 验收标准 八.6b 2),
-- under the same advisory lock as a claim of the number.
CREATE FUNCTION cargo_book.check_booking_shared_mawb() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  m record;
BEGIN
  FOR m IN SELECT DISTINCT r.carrier_party_id, r.value FROM cargo_book.carrier_reference r WHERE r.tenant_id = NEW.tenant_id
      AND r.booking_id = NEW.booking_id AND r.ref_type = 'MAWB_NUMBER' AND r.live ORDER BY r.carrier_party_id, r.value LOOP
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id || '|' || m.carrier_party_id || '|' || m.value, 0));
    IF NOT cargo_book.mawb_holders_agree(NEW.tenant_id, m.carrier_party_id, m.value) THEN
      RAISE EXCEPTION 'cargo_book: booking %/% takes MAWB % of carrier % away from the bookings sharing it', NEW.tenant_id, NEW.booking_id, m.value,
        m.carrier_party_id USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_booking_shared_mawb';
    END IF;
  END LOOP;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER carrier_booking_shared_mawb AFTER UPDATE ON cargo_book.carrier_booking DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_book.check_booking_shared_mawb();
CREATE CONSTRAINT TRIGGER booking_request_shared_mawb AFTER INSERT ON cargo_book.booking_request_version DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_book.check_booking_shared_mawb();
