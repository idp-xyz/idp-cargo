-- IDP-Cargo PHY V2.123 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The booking's load plan confirmation (V2.123, stage 5; the owner's decisions of 2026-12-03 in 验收标准_阶段5_打板与ULD.md,
-- 八.3 and 八.3a): per booking of a CLOSED air consolidation, the forwarder confirms that every piece of the booking's
-- houses is placed (on a ULD of the booking, or loose) and that the booking's cargo is within what the airline
-- confirmed, line by line of its capacity (八.3b). A confirmation is a header with its line, ULD and house rows, written in
-- one transaction and never changed; it records what it confirmed on, so that a delivery (V2.124) can tell whether it
-- still holds. 000001 through 000013 are unchanged, but that 000013's check_build_up_completion is redefined here: a ULD
-- assigned to a line after its planning (八.3c) leaves out the booking's figures frozen at its planning.
--
-- Only PHY's domain keeps, since PHY may not read BOOK's or FUL's tables: that the booking is in force for the
-- consolidation and its capacity version and allowance are BOOK's; that the houses are the booking's (FUL's links, or
-- the booking the only one in force) and their lines and capacity versions; that a ULD of a unit planned against no
-- booking is the booking's, on its one line; the lines' allowances and per-ULD limits; the loose cargo's weight (its lots'
-- latest measure allotted, 八.3c); the hints (pieces, volume); the basis's hash. The database
-- keeps PHY's own facts: the figures and their sums line by line, the ULDs' completions and lines, the houses' packs,
-- the loose lines' measures, the time order, every booked ULD with cargo counted, and one ULD, one booking among the
-- rows; it checks the set at commit from every row written.

-- A planned ULD assigned to a line of its booking's capacity version in force (八.3c): after the airline changes the
-- booking, a ULD planned under the earlier version is assigned explicitly; the latest assignment is in force.
CREATE TABLE cargo_phy.planned_load_unit_assignment (
 tenant_id text NOT NULL,
 consolidation_id text NOT NULL,
 unit_no integer NOT NULL,
 assignment_no integer NOT NULL CHECK (assignment_no > 0),
 booking_id text NOT NULL CHECK (length(btrim(booking_id)) BETWEEN 1 AND 128),
 capacity_version integer NOT NULL CHECK (capacity_version > 0),
 capacity_line integer NOT NULL CHECK (capacity_line > 0),
 assigned_by text NOT NULL CHECK (length(btrim(assigned_by)) > 0),
 assigned_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, consolidation_id, unit_no, assignment_no),
 FOREIGN KEY (tenant_id, consolidation_id, unit_no) REFERENCES cargo_phy.planned_load_unit (tenant_id, consolidation_id, unit_no)
);

-- An assignment is of a ULD planned (not removed) on a consolidation that is OPEN or CLOSED, numbered next, dated not
-- before the consolidation's latest version, the unit's planning and its previous assignment. The consolidation row is
-- locked by PHY's command (FOR UPDATE); the trigger takes it FOR SHARE.
CREATE FUNCTION cargo_phy.check_unit_assignment() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_phy.consolidation;
  u cargo_phy.planned_load_unit;
BEGIN
  SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
  SELECT * INTO u FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id AND unit_no = NEW.unit_no;
  IF c.state NOT IN ('OPEN','CLOSED') OR u.kind IS DISTINCT FROM 'ULD' OR u.status <> 'PLANNED'
     OR NEW.assignment_no <> 1 + (SELECT count(*) FROM cargo_phy.planned_load_unit_assignment a WHERE a.tenant_id = NEW.tenant_id
          AND a.consolidation_id = NEW.consolidation_id AND a.unit_no = NEW.unit_no)
     OR NEW.assigned_at < greatest(u.planned_at, (SELECT max(v.written_at) FROM cargo_phy.consolidation_version v WHERE v.tenant_id = NEW.tenant_id
          AND v.consolidation_id = NEW.consolidation_id), (SELECT max(a.assigned_at) FROM cargo_phy.planned_load_unit_assignment a
          WHERE a.tenant_id = NEW.tenant_id AND a.consolidation_id = NEW.consolidation_id AND a.unit_no = NEW.unit_no)) THEN
    RAISE EXCEPTION 'cargo_phy: unit % of %/% is a planned ULD of an OPEN or CLOSED consolidation, assigned next, after its latest change', NEW.unit_no,
      NEW.tenant_id, NEW.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_assignment_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER planned_load_unit_assignment_rules BEFORE INSERT ON cargo_phy.planned_load_unit_assignment
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_unit_assignment();
CREATE TRIGGER planned_load_unit_assignment_immutable BEFORE UPDATE OR DELETE ON cargo_phy.planned_load_unit_assignment
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();

-- A unit's booking, capacity version and line in force: its latest assignment's, else its plan's.
CREATE FUNCTION cargo_phy.unit_booking(p_tenant text, p_consolidation text, p_unit integer, OUT booking_id text, OUT capacity_version integer,
  OUT capacity_line integer) LANGUAGE sql STABLE AS $fn$
  SELECT coalesce(a.booking_id, u.booking_id), coalesce(a.capacity_version, u.capacity_version), coalesce(a.capacity_line, u.capacity_line)
    FROM cargo_phy.planned_load_unit u LEFT JOIN LATERAL (SELECT x.booking_id, x.capacity_version, x.capacity_line
      FROM cargo_phy.planned_load_unit_assignment x WHERE x.tenant_id = u.tenant_id AND x.consolidation_id = u.consolidation_id
        AND x.unit_no = u.unit_no ORDER BY x.assignment_no DESC LIMIT 1) a ON true
    WHERE u.tenant_id = p_tenant AND u.consolidation_id = p_consolidation AND u.unit_no = p_unit
$fn$;

-- 000013's completion rule, the same but that a ULD assigned to a line after its planning (八.3c) leaves out the
-- booking's figures frozen at its planning; the load plan checks the line's per-ULD limits in force.
CREATE OR REPLACE FUNCTION cargo_phy.check_build_up_completion() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  assigned boolean;
  x cargo_phy.load_execution;
  c cargo_phy.consolidation;
  u cargo_phy.planned_load_unit;
  b cargo_phy.build_up_uld;
  w cargo_phy.build_up_weighing;
  k cargo_phy.build_up_check;
  deck text;
  allowance bigint;
  low bigint;
  cargo_limit bigint;
  why text;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  assigned := EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit_assignment a WHERE a.tenant_id = NEW.tenant_id AND a.consolidation_id = x.consolidation_id
    AND a.unit_no = x.load_unit_no);
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state <> 'LOADING' THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% is no build-up being loaded', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_completion_building';
  END IF;
  SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR SHARE;
  SELECT * INTO u FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id AND unit_no = x.load_unit_no;
  SELECT * INTO b FROM cargo_phy.build_up_uld WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY record_no DESC LIMIT 1;
  SELECT * INTO k FROM cargo_phy.build_up_check WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY check_no DESC LIMIT 1;
  SELECT * INTO w FROM cargo_phy.build_up_weighing WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY weighing_no DESC LIMIT 1;
  deck := CASE WHEN NEW.position_pending THEN NULL ELSE u.deck END; -- the position waits: every deck's figures apply
  SELECT f.value INTO allowance FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id AND f.consolidation_id = x.consolidation_id
    AND f.unit_no = x.load_unit_no AND f.source = 'REFERENCE' AND f.figure = 'TARE_ALLOWANCE_KG' AND f.scope = 'ANY' AND f.verified;
  SELECT min(f.value) INTO low FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id AND f.consolidation_id = x.consolidation_id
    AND f.unit_no = x.load_unit_no AND f.figure = 'MAX_GROSS_KG' AND (f.source <> 'REFERENCE' OR f.verified) AND (f.source <> 'BOOKING' OR NOT assigned)
    AND (f.scope = 'ANY' OR f.scope = deck OR (deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')));
  low := least(low, b.marked_max_gross_kg);
  SELECT min(f.value) INTO cargo_limit FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id
    AND f.consolidation_id = x.consolidation_id AND f.unit_no = x.load_unit_no AND f.source = 'BOOKING' AND NOT assigned AND f.figure = 'MAX_CARGO_KG'
    AND (f.scope = 'ANY' OR f.scope = deck OR (deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')));
  why := CASE
    WHEN c.state IS DISTINCT FROM 'CLOSED' OR NEW.completed_at < (SELECT max(v.written_at) FROM cargo_phy.consolidation_version v
           WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = x.consolidation_id) THEN 'its consolidation is not CLOSED before it'
    WHEN cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) OR NEW.completion_no <> 1 + (SELECT count(*)
           FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id AND d.execution_id = NEW.execution_id)
      THEN 'it is not the next completion of a ULD with none in force'
    WHEN NEW.uld_record_no IS DISTINCT FROM b.record_no OR NEW.check_no IS DISTINCT FROM k.check_no OR NEW.weighing_no IS DISTINCT FROM w.weighing_no
      THEN 'it names the latest ULD record, check and weighing'
    WHEN NEW.completed_at < greatest(b.recorded_at, k.checked_at, w.weighed_at, w.accepted_at, (SELECT max(r.reopened_at)
           FROM cargo_phy.build_up_reopen r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id), (SELECT max(uw.accepted_at)
           FROM cargo_phy.build_up_unload_weighing uw WHERE uw.tenant_id = NEW.tenant_id AND uw.execution_id = NEW.execution_id))
      THEN 'it is dated before the records it names, its reopening or an unload weighing''s acceptance'
    WHEN cargo_phy.live_packs(NEW.tenant_id, NEW.execution_id) < 1 THEN 'nothing is on the ULD'
    WHEN EXISTS (SELECT 1 FROM cargo_phy.hold_entry h WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id AND h.released_at IS NULL)
      THEN 'a hold is placed'
    WHEN (SELECT b2.uld_number FROM cargo_phy.build_up_uld b2 WHERE b2.tenant_id = NEW.tenant_id AND b2.execution_id = NEW.execution_id
           AND b2.record_no = k.uld_record_no) IS DISTINCT FROM b.uld_number THEN 'its check was made on another ULD'
    WHEN NOT k.passed THEN 'its check failed'
    WHEN EXISTS (SELECT 1 FROM cargo_phy.build_up_unload_weighing uw WHERE uw.tenant_id = NEW.tenant_id AND uw.execution_id = NEW.execution_id
           AND uw.variance AND uw.accepted_at IS NULL) THEN 'packs unloaded from it weigh beyond the tolerance, not accepted'
    WHEN w.uld_record_no <> b.record_no
      OR w.lines_seen <> (SELECT count(*) FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id)
      OR w.reversals_seen <> (SELECT count(*) FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id)
      THEN 'its weighing is stale'
    WHEN w.variance AND w.accepted_at IS NULL THEN 'its weighing is a discrepancy not accepted'
    WHEN NEW.gross_kg <> w.gross_kg OR NEW.cargo_kg <> w.gross_kg - b.tare_kg - b.nets_kg
      OR NEW.deducted_tare_kg <> CASE WHEN b.owner = 'FORWARDER' AND allowance IS NOT NULL THEN least(b.tare_kg, allowance) ELSE b.tare_kg END
      OR NEW.allowance_unverified <> (b.owner = 'FORWARDER' AND allowance IS NULL)
      OR NEW.chargeable_kg <> w.gross_kg - NEW.deducted_tare_kg - b.nets_kg THEN 'its weights do not follow from the weighing and the ULD'
    WHEN low IS NULL OR NEW.limit_kg IS DISTINCT FROM low
      OR NOT (NEW.limit_source = 'MARKED' AND b.marked_max_gross_kg = low OR EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit_figure f
           WHERE f.tenant_id = NEW.tenant_id AND f.consolidation_id = x.consolidation_id AND f.unit_no = x.load_unit_no AND f.figure = 'MAX_GROSS_KG'
             AND f.source = NEW.limit_source AND f.value = low AND (f.source <> 'REFERENCE' OR f.verified) AND (f.source <> 'BOOKING' OR NOT assigned)
             AND (f.scope = 'ANY' OR f.scope = deck OR (deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')))))
      THEN 'its limit is not the lowest that applies, from its source'
    WHEN b.marked_max_gross_kg IS NULL AND NOT EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id
           AND f.consolidation_id = x.consolidation_id AND f.unit_no = x.load_unit_no AND f.source = 'AIRLINE' AND f.figure = 'MAX_GROSS_KG'
           AND (f.scope = 'ANY' OR f.scope = deck OR (deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')))) THEN 'no rated maximum gross'
    WHEN NEW.cargo_kg > cargo_limit THEN 'its cargo is above the booking''s limit per ULD'
    WHEN EXISTS (SELECT 1 FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id
           AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id AND r.execution_id = l.execution_id
             AND r.line_no = l.line_no), 0)
           AND (SELECT s.outcome FROM cargo_phy.screening_result s WHERE s.tenant_id = l.tenant_id AND s.lot_id = l.lot_id
             ORDER BY s.result_no DESC LIMIT 1) IS DISTINCT FROM 'PASSED'
           AND (SELECT s.outcome FROM cargo_phy.screening_result s WHERE s.tenant_id = l.tenant_id AND s.lot_id = l.lot_id
             ORDER BY s.result_no DESC LIMIT 1) IS DISTINCT FROM 'NOT_REQUIRED') THEN 'a lot on it is not cleared by screening'
    END;
  IF why IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is not completed: %', NEW.tenant_id, NEW.execution_id, why
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_completion_rules';
  END IF;
  RETURN NEW;
END $fn$;

CREATE TABLE cargo_phy.load_plan_confirmation (
 tenant_id text NOT NULL,
 consolidation_id text NOT NULL,
 booking_id text NOT NULL CHECK (length(btrim(booking_id)) BETWEEN 1 AND 128),
 confirmation_no integer NOT NULL CHECK (confirmation_no > 0),
 capacity_version integer NOT NULL CHECK (capacity_version > 0),
 allowance_g bigint NOT NULL CHECK (allowance_g >= 0),
 uld_g bigint NOT NULL CHECK (uld_g >= 0),
 loose_g bigint NOT NULL CHECK (loose_g >= 0),
 pieces bigint NOT NULL CHECK (pieces > 0),
 basis char(64) NOT NULL CHECK (basis ~ '^[0-9a-f]{64}$'),
 confirmed_by text NOT NULL CHECK (length(btrim(confirmed_by)) > 0),
 confirmed_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, consolidation_id, booking_id, confirmation_no),
 FOREIGN KEY (tenant_id, consolidation_id) REFERENCES cargo_phy.consolidation (tenant_id, consolidation_id),
 CONSTRAINT load_plan_confirmation_allowance CHECK (uld_g + loose_g <= allowance_g)
);

-- A capacity line a confirmation counted (one that carries cargo): its allowance, and its cargo on ULDs and loose.
CREATE TABLE cargo_phy.load_plan_confirmation_line (
 tenant_id text NOT NULL,
 consolidation_id text NOT NULL,
 booking_id text NOT NULL,
 confirmation_no integer NOT NULL,
 line_no integer NOT NULL CHECK (line_no > 0),
 allowance_g bigint NOT NULL CHECK (allowance_g >= 0),
 uld_g bigint NOT NULL CHECK (uld_g >= 0),
 loose_g bigint NOT NULL CHECK (loose_g >= 0),
 PRIMARY KEY (tenant_id, consolidation_id, booking_id, confirmation_no, line_no),
 FOREIGN KEY (tenant_id, consolidation_id, booking_id, confirmation_no)
   REFERENCES cargo_phy.load_plan_confirmation (tenant_id, consolidation_id, booking_id, confirmation_no),
 CONSTRAINT load_plan_confirmation_line_allowance CHECK (uld_g + loose_g <= allowance_g)
);

-- A ULD a confirmation counted: its build-up, its line, and the completion in force, with its cargo weight.
CREATE TABLE cargo_phy.load_plan_confirmation_uld (
 tenant_id text NOT NULL,
 consolidation_id text NOT NULL,
 booking_id text NOT NULL,
 confirmation_no integer NOT NULL,
 execution_id text NOT NULL,
 line_no integer NOT NULL,
 completion_no integer NOT NULL,
 cargo_kg bigint NOT NULL CHECK (cargo_kg > 0),
 PRIMARY KEY (tenant_id, consolidation_id, booking_id, confirmation_no, execution_id),
 FOREIGN KEY (tenant_id, consolidation_id, booking_id, confirmation_no, line_no)
   REFERENCES cargo_phy.load_plan_confirmation_line (tenant_id, consolidation_id, booking_id, confirmation_no, line_no),
 FOREIGN KEY (tenant_id, execution_id, completion_no) REFERENCES cargo_phy.build_up_completion (tenant_id, execution_id, completion_no)
);

-- A house a confirmation counted: its live entry, its link to the booking (0: none, the booking the only one in force)
-- and line, its planned packs, all placed: on the confirmation's ULDs or loose, with the loose packs' weight in grams.
CREATE TABLE cargo_phy.load_plan_confirmation_house (
 tenant_id text NOT NULL,
 consolidation_id text NOT NULL,
 booking_id text NOT NULL,
 confirmation_no integer NOT NULL,
 shipment_id text NOT NULL,
 entry_no integer NOT NULL CHECK (entry_no > 0),
 link_no integer NOT NULL CHECK (link_no >= 0),
 line_no integer NOT NULL,
 planned_packs bigint NOT NULL CHECK (planned_packs > 0),
 uld_packs bigint NOT NULL CHECK (uld_packs >= 0),
 loose_packs bigint NOT NULL CHECK (loose_packs >= 0),
 loose_g bigint NOT NULL CHECK (loose_g >= 0),
 PRIMARY KEY (tenant_id, consolidation_id, booking_id, confirmation_no, shipment_id),
 FOREIGN KEY (tenant_id, consolidation_id, booking_id, confirmation_no, line_no)
   REFERENCES cargo_phy.load_plan_confirmation_line (tenant_id, consolidation_id, booking_id, confirmation_no, line_no),
 CONSTRAINT load_plan_confirmation_house_placed CHECK (uld_packs + loose_packs = planned_packs)
);

-- A shipment's live packs on the consolidation's executions of a kind, and their weight in grams (each line's live
-- weight rounded up, as PHY's domain adds them).
CREATE FUNCTION cargo_phy.shipment_live(p_tenant text, p_consolidation text, p_shipment text, p_kind text, OUT packs bigint, OUT grams numeric)
  LANGUAGE sql STABLE AS $fn$
  SELECT coalesce(sum(l.packs - r.packs), 0)::bigint, coalesce(sum(cargo_phy.grams(l.gross_weight_unit, (l.gross_weight - r.weight)::bigint)), 0)
    FROM cargo_phy.load_line l JOIN cargo_phy.load_execution x ON x.tenant_id = l.tenant_id AND x.execution_id = l.execution_id
    CROSS JOIN LATERAL (SELECT coalesce(sum(v.packs), 0) AS packs, coalesce(sum(v.gross_weight), 0) AS weight FROM cargo_phy.reversal_line v
      WHERE v.tenant_id = l.tenant_id AND v.execution_id = l.execution_id AND v.line_no = l.line_no) r
    WHERE l.tenant_id = p_tenant AND x.consolidation_id = p_consolidation AND l.shipment_id = p_shipment AND x.kind = p_kind
      AND x.state <> 'CANCELLED'
$fn$;

-- A confirmation is of an air consolidation that is CLOSED, dated not before its latest version nor the booking's
-- previous confirmation, numbered next for the booking. The consolidation row is locked FOR SHARE (PHY holds it FOR
-- UPDATE while it confirms).
CREATE FUNCTION cargo_phy.check_load_plan_confirmation() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_phy.consolidation;
  n integer;
  previous timestamptz;
BEGIN
  SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
  SELECT count(*), max(p.confirmed_at) INTO n, previous FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id
    AND p.consolidation_id = NEW.consolidation_id AND p.booking_id = NEW.booking_id;
  IF c.kind IS DISTINCT FROM 'AIR_CONSOL' OR c.state <> 'CLOSED' OR NEW.confirmation_no <> n + 1 OR NEW.confirmed_at < previous
     OR NEW.confirmed_at < (SELECT max(v.written_at) FROM cargo_phy.consolidation_version v WHERE v.tenant_id = NEW.tenant_id
          AND v.consolidation_id = NEW.consolidation_id) THEN
    RAISE EXCEPTION 'cargo_phy: booking %''s load plan on %/% is confirmed next, on a CLOSED air consolidation, after its latest version',
      NEW.booking_id, NEW.tenant_id, NEW.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'load_plan_confirmation_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_plan_confirmation_rules BEFORE INSERT ON cargo_phy.load_plan_confirmation
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation();

-- A line row is written with its header.
CREATE FUNCTION cargo_phy.check_load_plan_confirmation_line() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id
       AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no AND p.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_phy: line % of booking %''s load plan confirmation is written with its header', NEW.line_no, NEW.booking_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'load_plan_confirmation_line_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_plan_confirmation_line_rules BEFORE INSERT ON cargo_phy.load_plan_confirmation_line
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation_line();

-- A ULD row names a build-up of the consolidation with its completion in force and that completion's cargo weight, of
-- a unit planned against the booking (on the row's line) or against none, completed not after the confirmation; written
-- with its header.
CREATE FUNCTION cargo_phy.check_load_plan_confirmation_uld() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  d cargo_phy.build_up_completion;
  of text;
  line integer;
  version integer;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
  SELECT * INTO d FROM cargo_phy.build_up_completion WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id
    AND completion_no = NEW.completion_no;
  SELECT b.booking_id, b.capacity_line, b.capacity_version INTO of, line, version FROM cargo_phy.unit_booking(NEW.tenant_id, x.consolidation_id,
    x.load_unit_no) b;
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id
       AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no AND p.xmin = pg_current_xact_id()::xid)
     OR x.kind IS DISTINCT FROM 'BUILD_UP' OR x.consolidation_id <> NEW.consolidation_id OR x.state <> 'CLOSED'
     OR NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id)
     OR NEW.completion_no <> (SELECT max(c.completion_no) FROM cargo_phy.build_up_completion c WHERE c.tenant_id = NEW.tenant_id
          AND c.execution_id = NEW.execution_id)
     OR NEW.cargo_kg <> d.cargo_kg OR (of IS NOT NULL AND (of <> NEW.booking_id OR line <> NEW.line_no OR version IS DISTINCT FROM (SELECT p.capacity_version
          FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id
          AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no)))
     OR d.completed_at > (SELECT p.confirmed_at FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id
          AND p.consolidation_id = NEW.consolidation_id AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no) THEN
    RAISE EXCEPTION 'cargo_phy: the ULD of %/% is counted with its completion in force, of a unit of booking % on its line or of none, completed '
      'not after the confirmation, with its header',
      NEW.tenant_id, NEW.execution_id, NEW.booking_id USING ERRCODE = 'check_violation', CONSTRAINT = 'load_plan_confirmation_uld_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_plan_confirmation_uld_rules BEFORE INSERT ON cargo_phy.load_plan_confirmation_uld
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation_uld();

-- A house row names the house's live entry in the consolidation, its planned packs and its packs on build-ups and loose
-- (on tenders) as they are; written with its header, not dated before the house's lines and reversals in the
-- consolidation's executions not given up. The loose packs' weight is their lots' latest measure allotted (八.3c): PHY's
-- domain keeps it.
CREATE FUNCTION cargo_phy.check_load_plan_confirmation_house() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  e cargo_phy.membership_entry;
  on_ulds record;
  loose record;
BEGIN
  SELECT * INTO e FROM cargo_phy.membership_entry WHERE tenant_id = NEW.tenant_id AND shipment_id = NEW.shipment_id
    AND consolidation_id = NEW.consolidation_id AND end_kind IS NULL;
  SELECT * INTO on_ulds FROM cargo_phy.shipment_live(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id, 'BUILD_UP');
  SELECT * INTO loose FROM cargo_phy.shipment_live(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id, 'TENDER');
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id
       AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no AND p.xmin = pg_current_xact_id()::xid)
     OR e.entry_no IS DISTINCT FROM NEW.entry_no OR e.packs <> NEW.planned_packs OR on_ulds.packs <> NEW.uld_packs
     OR loose.packs <> NEW.loose_packs
     OR (SELECT p.confirmed_at FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id
          AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no)
        < (SELECT greatest(max(l.loaded_at), max((SELECT max(r.reversed_at) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id
             AND r.execution_id = l.execution_id AND r.line_no = l.line_no)))
           FROM cargo_phy.load_line l JOIN cargo_phy.load_execution x ON x.tenant_id = l.tenant_id AND x.execution_id = l.execution_id
           WHERE l.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id AND l.shipment_id = NEW.shipment_id
             AND x.state <> 'CANCELLED') THEN
    RAISE EXCEPTION 'cargo_phy: house %/% is counted with its live entry and its packs as they are (% on ULDs, % loose), not after the '
      'confirmation, with its header',
      NEW.tenant_id, NEW.shipment_id, on_ulds.packs, loose.packs USING ERRCODE = 'check_violation', CONSTRAINT = 'load_plan_confirmation_house_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_plan_confirmation_house_rules BEFORE INSERT ON cargo_phy.load_plan_confirmation_house
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation_house();

-- What is wrong with a confirmation as a set, if anything (NULL: nothing): its rows add up to its header and its line
-- rows (the ULDs' cargo, the loose weight, the pieces, the allowances); every house on its ULDs is one of its houses and
-- its houses' packs on build-ups are all on its ULDs (one ULD, one booking); every build-up of the consolidation with
-- live packs, of a unit planned against the booking, is one of its ULDs.
CREATE FUNCTION cargo_phy.load_plan_confirmation_why(p_tenant text, p_consolidation text, p_booking text, p_no integer) RETURNS text
  LANGUAGE plpgsql STABLE AS $fn$
DECLARE
  h cargo_phy.load_plan_confirmation;
BEGIN
  SELECT * INTO h FROM cargo_phy.load_plan_confirmation WHERE tenant_id = p_tenant AND consolidation_id = p_consolidation AND booking_id = p_booking
    AND confirmation_no = p_no;
  IF h.tenant_id IS NULL THEN
    RETURN 'its rows have no header';
  END IF;
  RETURN CASE
    WHEN h.uld_g <> (SELECT coalesce(sum(u.cargo_kg), 0) * 1000 FROM cargo_phy.load_plan_confirmation_uld u WHERE u.tenant_id = p_tenant
           AND u.consolidation_id = p_consolidation AND u.booking_id = p_booking AND u.confirmation_no = p_no)
      THEN 'its ULDs do not add up to its ULD weight'
    WHEN h.loose_g <> (SELECT coalesce(sum(o.loose_g), 0) FROM cargo_phy.load_plan_confirmation_house o WHERE o.tenant_id = p_tenant
           AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no)
      OR h.pieces <> (SELECT coalesce(sum(o.planned_packs), 0) FROM cargo_phy.load_plan_confirmation_house o WHERE o.tenant_id = p_tenant
           AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no)
      THEN 'its houses do not add up to its loose weight and pieces'
    WHEN (SELECT coalesce(sum(l.allowance_g), 0) FROM cargo_phy.load_plan_confirmation_line l WHERE l.tenant_id = p_tenant
           AND l.consolidation_id = p_consolidation AND l.booking_id = p_booking AND l.confirmation_no = p_no) > h.allowance_g
      OR h.uld_g <> (SELECT coalesce(sum(l.uld_g), 0) FROM cargo_phy.load_plan_confirmation_line l WHERE l.tenant_id = p_tenant
           AND l.consolidation_id = p_consolidation AND l.booking_id = p_booking AND l.confirmation_no = p_no)
      OR h.loose_g <> (SELECT coalesce(sum(l.loose_g), 0) FROM cargo_phy.load_plan_confirmation_line l WHERE l.tenant_id = p_tenant
           AND l.consolidation_id = p_consolidation AND l.booking_id = p_booking AND l.confirmation_no = p_no)
      OR EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_line l WHERE l.tenant_id = p_tenant AND l.consolidation_id = p_consolidation
           AND l.booking_id = p_booking AND l.confirmation_no = p_no
           AND (l.uld_g <> (SELECT coalesce(sum(u.cargo_kg), 0) * 1000 FROM cargo_phy.load_plan_confirmation_uld u WHERE u.tenant_id = p_tenant
                  AND u.consolidation_id = p_consolidation AND u.booking_id = p_booking AND u.confirmation_no = p_no AND u.line_no = l.line_no)
             OR l.loose_g <> (SELECT coalesce(sum(o.loose_g), 0) FROM cargo_phy.load_plan_confirmation_house o WHERE o.tenant_id = p_tenant
                  AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no AND o.line_no = l.line_no)))
      THEN 'its lines do not add up to it and to their ULDs and houses'
    WHEN EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_uld u JOIN cargo_phy.load_line l ON l.tenant_id = u.tenant_id
           AND l.execution_id = u.execution_id
           WHERE u.tenant_id = p_tenant AND u.consolidation_id = p_consolidation AND u.booking_id = p_booking AND u.confirmation_no = p_no
             AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id
               AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0)
             AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_house o WHERE o.tenant_id = p_tenant
               AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no AND o.shipment_id = l.shipment_id))
      THEN 'a ULD it counts holds a house it does not'
    WHEN (SELECT coalesce(sum(o.uld_packs), 0) FROM cargo_phy.load_plan_confirmation_house o WHERE o.tenant_id = p_tenant
           AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no)
      <> (SELECT coalesce(sum(l.packs - coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id
           AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0)), 0)
          FROM cargo_phy.load_plan_confirmation_uld u JOIN cargo_phy.load_line l ON l.tenant_id = u.tenant_id AND l.execution_id = u.execution_id
          WHERE u.tenant_id = p_tenant AND u.consolidation_id = p_consolidation AND u.booking_id = p_booking AND u.confirmation_no = p_no)
      THEN 'its houses have packs on ULDs it does not count'
    WHEN EXISTS (SELECT 1 FROM cargo_phy.load_execution x
           WHERE x.tenant_id = p_tenant AND x.consolidation_id = p_consolidation AND x.kind = 'BUILD_UP' AND x.state <> 'CANCELLED'
             AND (SELECT b.booking_id FROM cargo_phy.unit_booking(x.tenant_id, x.consolidation_id, x.load_unit_no) b) = p_booking
             AND cargo_phy.live_packs(x.tenant_id, x.execution_id) > 0
             AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_uld u WHERE u.tenant_id = p_tenant AND u.consolidation_id = p_consolidation
               AND u.booking_id = p_booking AND u.confirmation_no = p_no AND u.execution_id = x.execution_id))
      THEN 'a ULD of the booking with cargo is not counted'
    END;
END $fn$;

-- At commit, from every row written (header, line, ULD, house), the confirmation as a set is checked: a deferred check
-- on the header alone would run once, and rows written after it was made IMMEDIATE would escape it.
CREATE FUNCTION cargo_phy.check_load_plan_confirmation_rows() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  why text;
BEGIN
  why := cargo_phy.load_plan_confirmation_why(NEW.tenant_id, NEW.consolidation_id, NEW.booking_id, NEW.confirmation_no);
  IF why IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_phy: booking %''s load plan confirmation % on %/%: %', NEW.booking_id, NEW.confirmation_no, NEW.tenant_id,
      NEW.consolidation_id, why USING ERRCODE = 'check_violation', CONSTRAINT = 'load_plan_confirmation_rows';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER load_plan_confirmation_rows AFTER INSERT ON cargo_phy.load_plan_confirmation DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation_rows();
CREATE CONSTRAINT TRIGGER load_plan_confirmation_line_rows AFTER INSERT ON cargo_phy.load_plan_confirmation_line DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation_rows();
CREATE CONSTRAINT TRIGGER load_plan_confirmation_uld_rows AFTER INSERT ON cargo_phy.load_plan_confirmation_uld DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation_rows();
CREATE CONSTRAINT TRIGGER load_plan_confirmation_house_rows AFTER INSERT ON cargo_phy.load_plan_confirmation_house DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_load_plan_confirmation_rows();

CREATE TRIGGER load_plan_confirmation_immutable BEFORE UPDATE OR DELETE ON cargo_phy.load_plan_confirmation
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();
CREATE TRIGGER load_plan_confirmation_line_immutable BEFORE UPDATE OR DELETE ON cargo_phy.load_plan_confirmation_line
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();
CREATE TRIGGER load_plan_confirmation_uld_immutable BEFORE UPDATE OR DELETE ON cargo_phy.load_plan_confirmation_uld
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();
CREATE TRIGGER load_plan_confirmation_house_immutable BEFORE UPDATE OR DELETE ON cargo_phy.load_plan_confirmation_house
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['planned_load_unit_assignment','load_plan_confirmation','load_plan_confirmation_line','load_plan_confirmation_uld',
      'load_plan_confirmation_house'] LOOP
    EXECUTE format('ALTER TABLE cargo_phy.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_phy.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_phy.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
