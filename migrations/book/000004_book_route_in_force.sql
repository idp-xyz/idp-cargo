-- IDP-Cargo BOOK, stage 5's closing (V2.136) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A booking's route in force (the owner's eighteenth decision, 2026-12-09; the audit of V2.132, SP-C6, and the review of
-- V2.136): the route of the request the capacity in force answers, before any capacity the latest request's. A request the
-- carrier refused, or has not answered yet, changes no route in force. BOOK's domain (Booking.RequestInForce), its view
-- (CarrierBooking.RequestInForce, which AIR reads) and this database read the same. The bookings sharing a MAWB agree on
-- their routes in force, and none of them waits for the carrier on another route: no booking joins the sharing meanwhile,
-- and no holder asks for another route (000003's rule, kept). Every answer of the carrier is checked at commit, a refusal
-- included; a request's legs are written with it. Redefines 000003's cargo_book.booking_route, cargo_book.mawb_holders_agree
-- and cargo_book.check_shared_mawb; 000001 through 000003 are otherwise unchanged. Holders that disagree are listed as notices,
-- which cargo-migrate prints.

CREATE OR REPLACE FUNCTION cargo_book.booking_route(p_tenant text, p_booking text, OUT origin text, OUT destination text) LANGUAGE sql STABLE AS $fn$
  WITH v AS (SELECT coalesce(
      (SELECT r.answers_request_version FROM cargo_book.carrier_response r JOIN cargo_book.carrier_booking b ON b.tenant_id = r.tenant_id
         AND b.booking_id = r.booking_id WHERE r.tenant_id = p_tenant AND r.booking_id = p_booking AND r.capacity_version = b.current_capacity_version
         ORDER BY r.step_no DESC LIMIT 1),
      (SELECT max(q.version_no) FROM cargo_book.booking_request_version q WHERE q.tenant_id = p_tenant AND q.booking_id = p_booking)) AS version_no)
  SELECT (SELECT l.loading_code FROM cargo_book.booking_request_leg l, v WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no LIMIT 1),
    (SELECT l.discharge_code FROM cargo_book.booking_request_leg l, v WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no DESC LIMIT 1)
$fn$;

-- A booking's route the carrier has yet to answer: its latest request's when no answer but an acknowledgement answers it;
-- no row otherwise.
CREATE FUNCTION cargo_book.booking_pending_route(p_tenant text, p_booking text) RETURNS TABLE (origin text, destination text) LANGUAGE sql STABLE AS $fn$
  WITH v AS (SELECT q.version_no FROM cargo_book.booking_request_version q WHERE q.tenant_id = p_tenant AND q.booking_id = p_booking
      AND q.version_no = (SELECT max(x.version_no) FROM cargo_book.booking_request_version x WHERE x.tenant_id = p_tenant AND x.booking_id = p_booking)
      AND NOT EXISTS (SELECT 1 FROM cargo_book.carrier_response r WHERE r.tenant_id = q.tenant_id AND r.booking_id = q.booking_id
        AND r.answers_request_version = q.version_no AND r.kind <> 'ACKNOWLEDGED'))
  SELECT (SELECT l.loading_code FROM cargo_book.booking_request_leg l WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no LIMIT 1),
    (SELECT l.discharge_code FROM cargo_book.booking_request_leg l WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no DESC LIMIT 1)
  FROM v
$fn$;

-- Whether the live holders of a MAWB number fall under one master contract: one holder, or air consolidation bookings all
-- of one consolidation, legal entity and route in force (none unknown), none waiting for the carrier on another route.
CREATE OR REPLACE FUNCTION cargo_book.mawb_holders_agree(p_tenant text, p_carrier text, p_value text) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT count(DISTINCT x.booking_id) <= 1 OR (bool_and(x.kind = 'AIR_CONSOL' AND x.consumer_id IS NOT NULL AND rt.origin IS NOT NULL
      AND rt.destination IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_book.booking_pending_route(x.tenant_id, x.booking_id) z
        WHERE z.origin IS DISTINCT FROM rt.origin OR z.destination IS DISTINCT FROM rt.destination))
    AND count(DISTINCT concat_ws('|', x.consumer_kind, x.consumer_id, x.legal_entity_id, rt.origin, rt.destination)) = 1)
  FROM cargo_book.carrier_reference r JOIN cargo_book.carrier_booking x ON x.tenant_id = r.tenant_id AND x.booking_id = r.booking_id
    CROSS JOIN LATERAL cargo_book.booking_route(x.tenant_id, x.booking_id) rt
  WHERE r.tenant_id = p_tenant AND r.carrier_party_id = p_carrier AND r.ref_type = 'MAWB_NUMBER' AND r.value = p_value AND r.live
$fn$;

-- 000003's, comparing routes in force, none unknown, and refusing a claim while a booking waits on another route.
CREATE OR REPLACE FUNCTION cargo_book.check_shared_mawb() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
           OR x.legal_entity_id <> b.legal_entity_id OR o IS NULL OR d IS NULL
           OR NOT EXISTS (SELECT 1 FROM cargo_book.booking_route(x.tenant_id, x.booking_id) y WHERE y.origin = o AND y.destination = d)
           -- V2.136 (the eighteenth decision): no booking joins the sharing while one of them waits for the carrier on another route
           OR EXISTS (SELECT 1 FROM cargo_book.booking_pending_route(x.tenant_id, x.booking_id) z WHERE z.origin IS DISTINCT FROM o OR z.destination IS DISTINCT FROM d)
           OR EXISTS (SELECT 1 FROM cargo_book.booking_pending_route(NEW.tenant_id, NEW.booking_id) z WHERE z.origin IS DISTINCT FROM o
             OR z.destination IS DISTINCT FROM d))) THEN
    RAISE EXCEPTION 'cargo_book: MAWB % of carrier % is held by a live booking under another master contract', NEW.value, NEW.carrier_party_id
      USING ERRCODE = 'unique_violation', CONSTRAINT = 'carrier_reference_live';
  END IF;
  RETURN NEW;
END $fn$;

-- Every answer of the carrier (a refusal, a change, a confirmation) is checked at commit as a change of the booking is.
CREATE CONSTRAINT TRIGGER carrier_response_shared_mawb AFTER INSERT ON cargo_book.carrier_response DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_book.check_booking_shared_mawb();

-- A request's legs are written with the request (the re-check of V2.136, R-P1; since 000001 a leg added later to the request
-- in force moved its route with no check of the bookings sharing its MAWB). 000002 has the same rule for a request's ULDs.
CREATE FUNCTION cargo_book.check_request_leg_with_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_book.booking_request_version v WHERE v.tenant_id = NEW.tenant_id AND v.booking_id = NEW.booking_id
       AND v.version_no = NEW.version_no AND v.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_book: the legs of booking %/% request % are written with it', NEW.tenant_id, NEW.booking_id, NEW.version_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'booking_request_leg_with_version';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER booking_request_leg_with_version AFTER INSERT ON cargo_book.booking_request_leg
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_book.check_request_leg_with_version();

-- Holders that do not agree under the route in force (written before this rule) are listed for people to settle: their
-- MAWB is withdrawn from all but one, or the carrier's answer recorded again. The listing runs bound to each tenant, with
-- carrier_reference not forced for its owner while its tenants are listed (as rate/000006).
ALTER TABLE cargo_book.carrier_reference NO FORCE ROW LEVEL SECURITY;
DO $list$
DECLARE
  t text;
  m record;
  bound text := current_setting('app.tenant_id', true);
BEGIN
  FOR t IN SELECT DISTINCT tenant_id FROM cargo_book.carrier_reference WHERE ref_type = 'MAWB_NUMBER' AND live ORDER BY 1 LOOP
    PERFORM set_config('app.tenant_id', t, true);
    FOR m IN SELECT DISTINCT r.carrier_party_id, r.value FROM cargo_book.carrier_reference r WHERE r.tenant_id = t AND r.ref_type = 'MAWB_NUMBER'
        AND r.live ORDER BY 1, 2 LOOP
      IF NOT cargo_book.mawb_holders_agree(t, m.carrier_party_id, m.value) THEN
        RAISE NOTICE 'book/000004: tenant %, carrier %, MAWB %: its holders do not agree on their routes in force; settle them', t,
          m.carrier_party_id, m.value;
      END IF;
    END LOOP;
  END LOOP;
  PERFORM set_config('app.tenant_id', coalesce(bound, ''), true);
END $list$;
ALTER TABLE cargo_book.carrier_reference FORCE ROW LEVEL SECURITY;
