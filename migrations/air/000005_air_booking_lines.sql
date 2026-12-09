-- IDP-Cargo AIR V2.129 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- One air consolidation, one MAWB, several bookings with several lines, cargo on several flights (验收标准_阶段5_打板与ULD.md
-- 八.6a, 八.6c 2): a movement links every booking of its consolidation that holds its MAWB, each booking's capacity
-- versions in order, each with its lines and their flights; a house flies on the line FUL links it to; a booking with no
-- live house is taken off the movement (八.6b 2) before its MAWB is withdrawn. 000001 to 000004 are otherwise unchanged.

-- several bookings to a movement, each booking's capacity versions in order (the same again only after it was taken off,
-- 八.6d 2: checked by booking_link_order below)
ALTER TABLE cargo_air.booking_link DROP CONSTRAINT booking_link_tenant_id_movement_id_capacity_version_key,
  ADD CONSTRAINT booking_link_booking UNIQUE (tenant_id, movement_id, link_no, booking_id);

-- the flights of each line of a capacity version
ALTER TABLE cargo_air.flight_segment ADD COLUMN line_no integer NOT NULL DEFAULT 1 CHECK (line_no BETWEEN 1 AND 20),
  DROP CONSTRAINT flight_segment_pkey, ADD PRIMARY KEY (tenant_id, movement_id, link_no, line_no, segment_no);

-- a booking taken off the movement: its latest link, never the MAWB's booking, with no live house on it at commit
CREATE TABLE cargo_air.booking_unlink (
 tenant_id text NOT NULL,
 movement_id text NOT NULL,
 unlink_no integer NOT NULL CHECK (unlink_no > 0),
 booking_id text NOT NULL,
 link_no integer NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 unlinked_by text NOT NULL CHECK (length(btrim(unlinked_by)) > 0),
 unlinked_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, movement_id, unlink_no),
 CONSTRAINT booking_unlink_once UNIQUE (tenant_id, movement_id, link_no),
 FOREIGN KEY (tenant_id, movement_id, link_no, booking_id) REFERENCES cargo_air.booking_link (tenant_id, movement_id, link_no, booking_id)
);
CREATE TRIGGER booking_unlink_immutable BEFORE UPDATE OR DELETE ON cargo_air.booking_unlink
  FOR EACH ROW EXECUTE FUNCTION cargo_air.reject_row_change();
ALTER TABLE cargo_air.booking_unlink ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_air.booking_unlink FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_air.booking_unlink USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));

-- the booking line a house flies on (both or none; none for a house FUL links to no line)
ALTER TABLE cargo_air.house_waybill ADD COLUMN carrier_booking_id text, ADD COLUMN carrier_capacity_version integer,
  ADD COLUMN carrier_line integer,
  ADD CONSTRAINT house_waybill_carrier_line CHECK ((carrier_booking_id IS NULL) = (carrier_line IS NULL)
    AND (carrier_booking_id IS NULL) = (carrier_capacity_version IS NULL) AND (carrier_line IS NULL OR carrier_line BETWEEN 1 AND 20));

-- Whether a movement links a booking now: it has a link of it after its latest unlink.
CREATE FUNCTION cargo_air.booking_linked(p_tenant text, p_movement text, p_booking text) RETURNS integer LANGUAGE sql STABLE AS $fn$
  SELECT max(l.link_no) FROM cargo_air.booking_link l WHERE l.tenant_id = p_tenant AND l.movement_id = p_movement AND l.booking_id = p_booking
    AND l.link_no > coalesce((SELECT max(u.link_no) FROM cargo_air.booking_unlink u WHERE u.tenant_id = p_tenant AND u.movement_id = p_movement
      AND u.booking_id = p_booking), 0)
$fn$;

-- An unlink names the booking's latest link, not the MAWB's booking; at commit no live house is on the booking.
CREATE FUNCTION cargo_air.check_booking_unlink() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  m cargo_air.air_movement;
BEGIN
  SELECT * INTO m FROM cargo_air.air_movement WHERE tenant_id = NEW.tenant_id AND movement_id = NEW.movement_id FOR SHARE;
  IF m.mawb_booking_id = NEW.booking_id
     OR NEW.link_no IS DISTINCT FROM (SELECT max(l.link_no) FROM cargo_air.booking_link l WHERE l.tenant_id = NEW.tenant_id
       AND l.movement_id = NEW.movement_id AND l.booking_id = NEW.booking_id)
     OR EXISTS (SELECT 1 FROM cargo_air.house_waybill h WHERE h.tenant_id = NEW.tenant_id AND h.movement_id = NEW.movement_id
       AND h.carrier_booking_id = NEW.booking_id AND h.ended_at IS NULL) THEN
    RAISE EXCEPTION 'cargo_air: booking %/% is taken off movement % only when it is not the MAWB''s and carries no live house', NEW.tenant_id,
      NEW.booking_id, NEW.movement_id USING ERRCODE = 'check_violation', CONSTRAINT = 'booking_unlink_rules';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER booking_unlink_rules AFTER INSERT ON cargo_air.booking_unlink DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_air.check_booking_unlink();

-- At the commit that writes it, a live house entry's booking line is a line of the capacity version the movement links
-- now of the booking, and that version is the one FUL linked the house to (八.6d 2: a house by booking, capacity version
-- and line). A later link of a newer version may drop the line: the house is then stale, which Finalize refuses until
-- AIR refreshes it on FUL's new line. The movement row is locked first, as every change of the movement locks it.
CREATE FUNCTION cargo_air.check_house_carrier_line() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM 1 FROM cargo_air.air_movement WHERE tenant_id = NEW.tenant_id AND movement_id = NEW.movement_id FOR SHARE;
  IF NEW.carrier_booking_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_air.house_waybill h WHERE h.tenant_id = NEW.tenant_id
       AND h.movement_id = NEW.movement_id AND h.entry_no = NEW.entry_no AND h.ended_at IS NOT NULL)
     AND (cargo_air.booking_linked(NEW.tenant_id, NEW.movement_id, NEW.carrier_booking_id) IS NULL
     OR NOT EXISTS (SELECT 1 FROM cargo_air.booking_link l JOIN cargo_air.flight_segment s ON s.tenant_id = l.tenant_id AND s.movement_id = l.movement_id
       AND s.link_no = l.link_no AND s.line_no = NEW.carrier_line
       WHERE l.tenant_id = NEW.tenant_id AND l.movement_id = NEW.movement_id AND l.capacity_version = NEW.carrier_capacity_version
         AND l.link_no = cargo_air.booking_linked(NEW.tenant_id, NEW.movement_id, NEW.carrier_booking_id))) THEN
    RAISE EXCEPTION 'cargo_air: house entry %/%/% flies on a line of a booking the movement does not link', NEW.tenant_id, NEW.movement_id, NEW.entry_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'house_waybill_carrier_line_linked';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER house_waybill_carrier_line_linked AFTER INSERT ON cargo_air.house_waybill DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_air.check_house_carrier_line();

-- A booking's capacity versions in order: a link takes a newer version of its booking than its latest link, or the same
-- again once the booking was taken off at that link (八.6d 2); the lines of a link are numbered from 1 without gaps (at
-- commit, once its segments are written).
CREATE FUNCTION cargo_air.check_booking_link_order() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  prev cargo_air.booking_link;
BEGIN
  SELECT * INTO prev FROM cargo_air.booking_link l WHERE l.tenant_id = NEW.tenant_id AND l.movement_id = NEW.movement_id
    AND l.booking_id = NEW.booking_id AND l.link_no < NEW.link_no ORDER BY l.link_no DESC LIMIT 1;
  IF prev.link_no IS NOT NULL AND (NEW.capacity_version < prev.capacity_version OR (NEW.capacity_version = prev.capacity_version
       AND NOT EXISTS (SELECT 1 FROM cargo_air.booking_unlink u WHERE u.tenant_id = NEW.tenant_id AND u.movement_id = NEW.movement_id
         AND u.link_no = prev.link_no)))
     OR (SELECT count(DISTINCT s.line_no) FROM cargo_air.flight_segment s WHERE s.tenant_id = NEW.tenant_id AND s.movement_id = NEW.movement_id
       AND s.link_no = NEW.link_no) IS DISTINCT FROM (SELECT max(s.line_no) FROM cargo_air.flight_segment s WHERE s.tenant_id = NEW.tenant_id
       AND s.movement_id = NEW.movement_id AND s.link_no = NEW.link_no) THEN
    RAISE EXCEPTION 'cargo_air: link %/%/% takes booking %''s capacity version % out of order, or its lines with gaps', NEW.tenant_id, NEW.movement_id,
      NEW.link_no, NEW.booking_id, NEW.capacity_version USING ERRCODE = 'check_violation', CONSTRAINT = 'booking_link_order';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER booking_link_order AFTER INSERT ON cargo_air.booking_link DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_air.check_booking_link_order();

-- Flight segments are written with their link, in its transaction, and keep its lines without gaps (the check of the
-- corrections: a segment added to a link later).
CREATE FUNCTION cargo_air.check_flight_segment_with_link() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_air.booking_link l WHERE l.tenant_id = NEW.tenant_id AND l.movement_id = NEW.movement_id AND l.link_no = NEW.link_no
       AND l.xmin = pg_current_xact_id()::xid)
     OR (SELECT count(DISTINCT s.line_no) FROM cargo_air.flight_segment s WHERE s.tenant_id = NEW.tenant_id AND s.movement_id = NEW.movement_id
       AND s.link_no = NEW.link_no) <> (SELECT max(s.line_no) FROM cargo_air.flight_segment s WHERE s.tenant_id = NEW.tenant_id
       AND s.movement_id = NEW.movement_id AND s.link_no = NEW.link_no) THEN
    RAISE EXCEPTION 'cargo_air: segment %/%/% line % is written with its link, its lines without gaps', NEW.tenant_id, NEW.movement_id, NEW.link_no,
      NEW.line_no USING ERRCODE = 'check_violation', CONSTRAINT = 'flight_segment_with_link';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER flight_segment_with_link AFTER INSERT ON cargo_air.flight_segment DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_air.check_flight_segment_with_link();

