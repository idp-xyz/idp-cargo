-- IDP-Cargo PHY V2.122 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The build-up of a ULD (V2.122, stage 5; the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md): a load
-- execution of kind BUILD_UP fills a planned ULD of a CLOSED air consolidation, as a STUFFING fills a container. It
-- records its ULD (number, owner, tare, nets, straps and dunnage, a marked maximum gross), its serviceability checks and
-- its weighings, and is closed only by its completion, written with the close in one transaction. The rules on the
-- execution's other rows stay as they are (they hold for every kind); the build-up's own rules are triggers of their
-- own, named to run after the existing ones (which lock the execution row first). Until whole ULDs are handed to the
-- airline (V2.123) a build-up takes no carrier evidence and, once completed, no reversal.

ALTER TABLE cargo_phy.load_execution
  DROP CONSTRAINT load_execution_kind_check,
  ADD CONSTRAINT load_execution_kind_check CHECK (kind IN ('TENDER','STUFFING','BUILD_UP')),
  DROP CONSTRAINT load_execution_unit,
  ADD CONSTRAINT load_execution_unit CHECK ((kind <> 'TENDER') = (load_unit_no IS NOT NULL)),
  ADD CONSTRAINT load_execution_build_up_tag CHECK (kind <> 'BUILD_UP' OR closed_at IS NULL OR close_evidence_source = 'ULD_TAG'),
  -- 000006's, with a build-up given up as a stuffing is
  DROP CONSTRAINT load_execution_cancelled,
  ADD CONSTRAINT load_execution_cancelled CHECK ((state = 'CANCELLED') = (cancelled_at IS NOT NULL)
    AND (cancelled_by IS NULL) = (cancelled_at IS NULL) AND (cancelled_entered_at IS NULL) = (cancelled_at IS NULL)
    AND (cancel_reason IS NULL) = (cancelled_at IS NULL) AND (state <> 'CANCELLED' OR kind IN ('STUFFING','BUILD_UP'))
    AND (cancelled_at IS NULL OR (cancelled_at >= opened_at AND (started_at IS NULL OR cancelled_at >= started_at))));

CREATE TABLE cargo_phy.build_up_uld (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 record_no integer NOT NULL CHECK (record_no > 0),
 uld_number text NOT NULL CHECK (uld_number ~ '^[A-Z]{3}[0-9]{4,5}[A-Z0-9]{2}$'),
 owner text NOT NULL CHECK (owner IN ('AIRLINE','FORWARDER','OTHER')),
 tare_kg bigint NOT NULL CHECK (tare_kg BETWEEN 1 AND 10000),
 tare_includes_nets boolean NOT NULL,
 nets_kg bigint NOT NULL CHECK (nets_kg BETWEEN 0 AND 2000),
 straps_kg bigint NOT NULL CHECK (straps_kg BETWEEN 0 AND 2000),
 marked_max_gross_kg bigint CHECK (marked_max_gross_kg BETWEEN 1 AND 100000),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, record_no),
 FOREIGN KEY (tenant_id, execution_id) REFERENCES cargo_phy.load_execution (tenant_id, execution_id),
 CONSTRAINT build_up_uld_nets CHECK (NOT tare_includes_nets OR nets_kg = 0),
 CONSTRAINT build_up_uld_marked CHECK (marked_max_gross_kg IS NULL OR marked_max_gross_kg > tare_kg)
);

CREATE TABLE cargo_phy.build_up_check (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 check_no integer NOT NULL CHECK (check_no > 0),
 passed boolean NOT NULL,
 note text CHECK (note IS NULL OR (length(btrim(note)) BETWEEN 1 AND 500)),
 evidence_source text NOT NULL CHECK (length(btrim(evidence_source)) BETWEEN 1 AND 64),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 128),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 evidence_occurred_at timestamptz NOT NULL,
 checked_by text NOT NULL CHECK (length(btrim(checked_by)) > 0),
 checked_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, check_no),
 FOREIGN KEY (tenant_id, execution_id) REFERENCES cargo_phy.load_execution (tenant_id, execution_id),
 CONSTRAINT build_up_check_failed CHECK (passed OR note IS NOT NULL)
);

-- A weighing keeps what it weighed (the execution's lines and reversals then, the ULD record in force) and its sums in
-- grams: the expected gross, and the tolerance, the greater of its basis points of the expected gross (rounded down)
-- and its floor; a gross beyond the tolerance is a weight discrepancy, accepted once with a reason or weighed again.
CREATE TABLE cargo_phy.build_up_weighing (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 weighing_no integer NOT NULL CHECK (weighing_no > 0),
 lines_seen integer NOT NULL CHECK (lines_seen > 0),
 reversals_seen integer NOT NULL CHECK (reversals_seen >= 0),
 uld_record_no integer NOT NULL CHECK (uld_record_no > 0),
 gross_kg bigint NOT NULL CHECK (gross_kg BETWEEN 1 AND 100000),
 scale text NOT NULL CHECK (length(btrim(scale)) BETWEEN 1 AND 64),
 ticket_source text NOT NULL CHECK (length(btrim(ticket_source)) BETWEEN 1 AND 64),
 ticket_reference text NOT NULL CHECK (length(btrim(ticket_reference)) BETWEEN 1 AND 128),
 ticket_sha256 char(64) CHECK (ticket_sha256 ~ '^[0-9a-f]{64}$'),
 ticket_occurred_at timestamptz NOT NULL,
 expected_g bigint NOT NULL CHECK (expected_g > 0),
 tolerance_bp bigint NOT NULL CHECK (tolerance_bp BETWEEN 0 AND 10000),
 tolerance_floor_kg bigint NOT NULL CHECK (tolerance_floor_kg BETWEEN 0 AND 1000),
 settings_version integer NOT NULL CHECK (settings_version >= 0),
 tolerance_g bigint NOT NULL,
 estimated boolean NOT NULL,
 variance boolean NOT NULL,
 weighed_by text NOT NULL CHECK (length(btrim(weighed_by)) > 0),
 weighed_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 accepted_by text,
 accepted_at timestamptz,
 accept_entered_at timestamptz,
 accept_reason text,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, weighing_no),
 FOREIGN KEY (tenant_id, execution_id, uld_record_no) REFERENCES cargo_phy.build_up_uld (tenant_id, execution_id, record_no),
 CONSTRAINT build_up_weighing_tolerance CHECK (tolerance_g = greatest(expected_g * tolerance_bp / 10000, tolerance_floor_kg * 1000)),
 CONSTRAINT build_up_weighing_variance CHECK (variance = (abs(gross_kg * 1000 - expected_g) > tolerance_g)),
 CONSTRAINT build_up_weighing_accepted CHECK ((accepted_at IS NULL) = (accepted_by IS NULL) AND (accepted_at IS NULL) = (accept_entered_at IS NULL)
   AND (accepted_at IS NULL) = (accept_reason IS NULL) AND (accepted_at IS NULL OR (variance AND accepted_at >= weighed_at
   AND length(btrim(accepted_by)) > 0 AND length(btrim(accept_reason)) BETWEEN 1 AND 500)))
);

-- A completion is the build-up's close: what it read and what it found, written with the execution's close.
CREATE TABLE cargo_phy.build_up_completion (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 uld_record_no integer NOT NULL,
 check_no integer NOT NULL,
 weighing_no integer NOT NULL,
 contour_passed boolean NOT NULL CHECK (contour_passed),
 contour text CHECK (contour ~ '^[A-Z0-9]{1,8}$'),
 position_pending boolean NOT NULL,
 security_seal text CHECK (security_seal IS NULL OR (length(security_seal) BETWEEN 1 AND 64 AND security_seal = btrim(security_seal))),
 tag_destination text NOT NULL CHECK (tag_destination ~ '^[A-Z]{3}$'),
 gross_kg bigint NOT NULL,
 cargo_kg bigint NOT NULL CHECK (cargo_kg > 0),
 chargeable_kg bigint NOT NULL CHECK (chargeable_kg > 0),
 deducted_tare_kg bigint NOT NULL CHECK (deducted_tare_kg > 0),
 allowance_unverified boolean NOT NULL,
 limit_kg bigint CHECK (limit_kg > 0),
 limit_source text CHECK (limit_source IN ('MARKED','AIRLINE','BOOKING','REFERENCE')),
 booking_id text,
 allowance_g bigint CHECK (allowance_g >= 0),
 others_cargo_kg bigint NOT NULL CHECK (others_cargo_kg >= 0),
 loose_kg bigint NOT NULL CHECK (loose_kg >= 0),
 completed_by text NOT NULL CHECK (length(btrim(completed_by)) > 0),
 completed_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id),
 FOREIGN KEY (tenant_id, execution_id, uld_record_no) REFERENCES cargo_phy.build_up_uld (tenant_id, execution_id, record_no),
 FOREIGN KEY (tenant_id, execution_id, check_no) REFERENCES cargo_phy.build_up_check (tenant_id, execution_id, check_no),
 FOREIGN KEY (tenant_id, execution_id, weighing_no) REFERENCES cargo_phy.build_up_weighing (tenant_id, execution_id, weighing_no),
 CONSTRAINT build_up_completion_limit CHECK ((limit_kg IS NULL) = (limit_source IS NULL) AND (limit_kg IS NULL OR gross_kg <= limit_kg)),
 CONSTRAINT build_up_completion_allowance CHECK (allowance_g IS NULL OR booking_id IS NOT NULL),
 CONSTRAINT build_up_completion_booking CHECK (booking_id IS NOT NULL OR (others_cargo_kg = 0 AND loose_kg = 0))
);

-- The live grams of an execution's lines: each line's live weight (its gross less its reversals') in grams, rounded up
-- line by line, as PHY's domain adds them.
CREATE FUNCTION cargo_phy.live_grams(p_tenant text, p_execution text) RETURNS numeric LANGUAGE sql STABLE AS $fn$
  SELECT coalesce(sum(cargo_phy.grams(l.gross_weight_unit, (l.gross_weight - coalesce((SELECT sum(r.gross_weight) FROM cargo_phy.reversal_line r
      WHERE r.tenant_id = l.tenant_id AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0))::bigint)), 0)
    FROM cargo_phy.load_line l WHERE l.tenant_id = p_tenant AND l.execution_id = p_execution
$fn$;

-- A build-up opens on a planned ULD of a CLOSED air consolidation, dated not before the consolidation's latest version,
-- its units' latest change and the latest cancellation of a build-up on the unit; it closes only with its completion,
-- written in the same transaction before the close, its tag the ULD's number, at the completion's time by its author.
-- (load_execution_rules, which runs first, admits a BUILD_UP's opening as a tender's on an AIR_CONSOL; this trigger
-- narrows it.)
CREATE FUNCTION cargo_phy.check_build_up_execution() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_phy.consolidation;
  u cargo_phy.planned_load_unit;
  done cargo_phy.build_up_completion;
  number text;
BEGIN
  IF NEW.kind <> 'BUILD_UP' THEN
    RETURN NEW;
  END IF;
  IF TG_OP = 'INSERT' THEN
    SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
    SELECT * INTO u FROM cargo_phy.planned_load_unit
      WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id AND unit_no = NEW.load_unit_no;
    IF c.consolidation_id IS NULL OR c.kind <> 'AIR_CONSOL' OR c.state <> 'CLOSED' OR NEW.transport_mode <> 'AIR' OR NEW.state <> 'OPEN'
       OR u.kind IS DISTINCT FROM 'ULD' OR u.status IS DISTINCT FROM 'PLANNED'
       OR NEW.opened_at < greatest((SELECT max(v.written_at) FROM cargo_phy.consolidation_version v
             WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = NEW.consolidation_id),
           (SELECT max(greatest(p.planned_at, p.removed_at)) FROM cargo_phy.planned_load_unit p
             WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id),
           (SELECT max(x.cancelled_at) FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id
             AND x.consolidation_id = NEW.consolidation_id AND x.load_unit_no = NEW.load_unit_no)) THEN
      RAISE EXCEPTION 'cargo_phy: consolidation %/% takes no build-up of unit % now', NEW.tenant_id, NEW.consolidation_id, NEW.load_unit_no
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_build_up';
    END IF;
    RETURN NEW;
  END IF;
  IF NEW.state = 'CLOSED' AND OLD.state <> 'CLOSED' THEN
    SELECT * INTO done FROM cargo_phy.build_up_completion WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
    SELECT b.uld_number INTO number FROM cargo_phy.build_up_uld b
      WHERE b.tenant_id = NEW.tenant_id AND b.execution_id = NEW.execution_id AND b.record_no = done.uld_record_no;
    IF done.execution_id IS NULL OR NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
         AND d.execution_id = NEW.execution_id AND d.xmin = pg_current_xact_id()::xid)
       OR NEW.closed_at <> done.completed_at OR NEW.closed_by <> done.completed_by OR NEW.close_evidence_reference IS DISTINCT FROM number THEN
      RAISE EXCEPTION 'cargo_phy: build-up %/% closes only with its completion, written in this transaction, its tag the ULD''s number',
        NEW.tenant_id, NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_build_up_completion';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_execution_uld BEFORE INSERT OR UPDATE ON cargo_phy.load_execution
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_execution();

-- A build-up's lines come while its consolidation is CLOSED, dated not before its latest version (as a stuffing's); a
-- completed build-up takes no reversal, and a build-up no carrier evidence, until ULDs are handed over (V2.123). The
-- execution row is locked by the rules trigger, which runs first.
CREATE FUNCTION cargo_phy.check_build_up_addition() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  s text;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' THEN
    RETURN NEW;
  END IF;
  IF TG_TABLE_NAME = 'carrier_load_evidence' THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% takes no carrier evidence before its ULD is handed over', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_load_evidence_build_up';
  END IF;
  IF TG_TABLE_NAME = 'reversal_line' AND x.state = 'CLOSED' THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is completed; its ULD is not unloaded line by line', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_build_up';
  END IF;
  IF TG_TABLE_NAME = 'load_line' THEN
    SELECT state INTO s FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR SHARE;
    IF s IS DISTINCT FROM 'CLOSED' OR NEW.loaded_at < (SELECT max(v.written_at) FROM cargo_phy.consolidation_version v
         WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = x.consolidation_id) THEN
      RAISE EXCEPTION 'cargo_phy: consolidation %/% is %; its ULDs are built up once it is CLOSED, after its latest version', NEW.tenant_id,
        x.consolidation_id, s USING ERRCODE = 'check_violation', CONSTRAINT = 'load_line_build_up_frozen';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_line_uld BEFORE INSERT ON cargo_phy.load_line FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_addition();
CREATE TRIGGER reversal_line_uld BEFORE INSERT ON cargo_phy.reversal_line FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_addition();
CREATE TRIGGER carrier_load_evidence_uld BEFORE INSERT ON cargo_phy.carrier_load_evidence
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_addition();

-- A build-up's ULD records, checks and weighings come in order while it is being built (OPEN, LOADING, ON_HOLD), the
-- execution row locked first; a ULD is of the planned type; a weighing counts the lines and reversals and the ULD
-- record in force, and its expected gross is the live lines' grams with the tare, the nets and the straps and dunnage.
CREATE FUNCTION cargo_phy.check_build_up_record() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  u cargo_phy.planned_load_unit;
  b cargo_phy.build_up_uld;
  n integer;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state NOT IN ('OPEN','LOADING','ON_HOLD') THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% is no build-up being built', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = TG_TABLE_NAME || '_building';
  END IF;
  CASE TG_TABLE_NAME
  WHEN 'build_up_uld' THEN
    SELECT count(*) INTO n FROM cargo_phy.build_up_uld WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
    SELECT * INTO u FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id AND unit_no = x.load_unit_no;
    IF NEW.record_no <> n + 1 OR left(NEW.uld_number, 3) <> u.type_code THEN
      RAISE EXCEPTION 'cargo_phy: ULD record % of %/% is the next one, a ULD of type %', NEW.record_no, NEW.tenant_id, NEW.execution_id, u.type_code
        USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_uld_record';
    END IF;
  WHEN 'build_up_check' THEN
    SELECT count(*) INTO n FROM cargo_phy.build_up_check WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
    IF NEW.check_no <> n + 1 THEN
      RAISE EXCEPTION 'cargo_phy: check % of %/% is not the next one', NEW.check_no, NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_check_record';
    END IF;
  ELSE
    SELECT count(*) INTO n FROM cargo_phy.build_up_weighing WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
    SELECT * INTO b FROM cargo_phy.build_up_uld WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY record_no DESC LIMIT 1;
    IF NEW.weighing_no <> n + 1 OR NEW.uld_record_no IS DISTINCT FROM b.record_no
       OR NEW.lines_seen <> (SELECT count(*) FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id)
       OR NEW.reversals_seen <> (SELECT count(*) FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id)
       OR NEW.expected_g <> cargo_phy.live_grams(NEW.tenant_id, NEW.execution_id) + (b.tare_kg + b.nets_kg + b.straps_kg) * 1000 THEN
      RAISE EXCEPTION 'cargo_phy: weighing % of %/% is the next one, of the lines, reversals and ULD record in force, with their expected gross',
        NEW.weighing_no, NEW.tenant_id, NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_weighing_record';
    END IF;
  END CASE;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_uld_rules BEFORE INSERT ON cargo_phy.build_up_uld FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_record();
CREATE TRIGGER build_up_check_rules BEFORE INSERT ON cargo_phy.build_up_check FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_record();
CREATE TRIGGER build_up_weighing_rules BEFORE INSERT ON cargo_phy.build_up_weighing FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_record();
CREATE TRIGGER build_up_uld_immutable BEFORE UPDATE OR DELETE ON cargo_phy.build_up_uld FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();
CREATE TRIGGER build_up_check_immutable BEFORE UPDATE OR DELETE ON cargo_phy.build_up_check FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();
CREATE TRIGGER build_up_completion_immutable BEFORE UPDATE OR DELETE ON cargo_phy.build_up_completion
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();

-- A weighing changes only by its acceptance, once, of the latest weighing while the build-up is being built; it is
-- never deleted.
CREATE FUNCTION cargo_phy.check_build_up_weighing_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: weighing %/%/% cannot be deleted', OLD.tenant_id, OLD.execution_id, OLD.weighing_no USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  IF OLD.accepted_at IS NOT NULL OR NEW.accepted_at IS NULL OR x.state NOT IN ('OPEN','LOADING','ON_HOLD')
     OR to_jsonb(OLD) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason']
        IS DISTINCT FROM to_jsonb(NEW) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason']
     OR EXISTS (SELECT 1 FROM cargo_phy.build_up_weighing w WHERE w.tenant_id = NEW.tenant_id AND w.execution_id = NEW.execution_id
          AND w.weighing_no > NEW.weighing_no) THEN
    RAISE EXCEPTION 'cargo_phy: weighing %/%/% is accepted once, the latest, while its ULD is being built', NEW.tenant_id, NEW.execution_id,
      NEW.weighing_no USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_weighing_change BEFORE UPDATE OR DELETE ON cargo_phy.build_up_weighing
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_weighing_change();

-- A completion is written before its execution's close in one transaction (check_build_up_execution), while the
-- build-up is LOADING and its consolidation CLOSED, dated not before the consolidation's latest version. It names the
-- latest ULD record, a passed latest check and the latest weighing, which counts the lines and reversals as they are and
-- is no discrepancy left open; its weights follow from them; the limit is the lowest total-gross limit that applies and
-- a rated maximum gross is known; the cargo is within the booking's per-ULD cargo limit; every lot on the ULD is
-- cleared by screening; and, under the consolidation's row lock (completions of one consolidation run one at a time),
-- the other completed ULDs of the booking carry others_cargo_kg, within the allowance with this one and the loose cargo.
CREATE FUNCTION cargo_phy.check_build_up_completion() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  c cargo_phy.consolidation;
  u cargo_phy.planned_load_unit;
  b cargo_phy.build_up_uld;
  w cargo_phy.build_up_weighing;
  k cargo_phy.build_up_check;
  nets bigint;
  allowance bigint;
  low bigint;
  cargo_limit bigint;
  others bigint;
  why text;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state <> 'LOADING' THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% is no build-up being loaded', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_completion_building';
  END IF;
  SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR UPDATE;
  SELECT * INTO u FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id AND unit_no = x.load_unit_no;
  SELECT * INTO b FROM cargo_phy.build_up_uld WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY record_no DESC LIMIT 1;
  SELECT * INTO k FROM cargo_phy.build_up_check WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY check_no DESC LIMIT 1;
  SELECT * INTO w FROM cargo_phy.build_up_weighing WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY weighing_no DESC LIMIT 1;
  nets := b.nets_kg;
  SELECT f.value INTO allowance FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id AND f.consolidation_id = x.consolidation_id
    AND f.unit_no = x.load_unit_no AND f.source = 'REFERENCE' AND f.figure = 'TARE_ALLOWANCE_KG' AND f.scope = 'ANY';
  -- the figures that apply on the ULD's deck, every deck while the position waits
  SELECT min(f.value) INTO low FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id AND f.consolidation_id = x.consolidation_id
    AND f.unit_no = x.load_unit_no AND f.figure = 'MAX_GROSS_KG' AND (f.source <> 'REFERENCE' OR f.verified)
    AND (f.scope = 'ANY' OR f.scope = u.deck OR (u.deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')));
  low := least(low, b.marked_max_gross_kg);
  SELECT min(f.value) INTO cargo_limit FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id
    AND f.consolidation_id = x.consolidation_id AND f.unit_no = x.load_unit_no AND f.source = 'BOOKING' AND f.figure = 'MAX_CARGO_KG'
    AND (f.scope = 'ANY' OR f.scope = u.deck OR (u.deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')));
  SELECT coalesce(sum(d.cargo_kg), 0) INTO others FROM cargo_phy.build_up_completion d JOIN cargo_phy.load_execution e
      ON e.tenant_id = d.tenant_id AND e.execution_id = d.execution_id
    JOIN cargo_phy.planned_load_unit p ON p.tenant_id = e.tenant_id AND p.consolidation_id = e.consolidation_id AND p.unit_no = e.load_unit_no
    WHERE d.tenant_id = NEW.tenant_id AND e.consolidation_id = x.consolidation_id AND d.execution_id <> NEW.execution_id
      AND e.state = 'CLOSED' AND p.booking_id = u.booking_id;
  why := CASE
    WHEN c.state IS DISTINCT FROM 'CLOSED' OR NEW.completed_at < (SELECT max(v.written_at) FROM cargo_phy.consolidation_version v
           WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = x.consolidation_id) THEN 'its consolidation is not CLOSED before it'
    WHEN NEW.uld_record_no IS DISTINCT FROM b.record_no OR NEW.check_no IS DISTINCT FROM k.check_no OR NEW.weighing_no IS DISTINCT FROM w.weighing_no
      THEN 'it names the latest ULD record, check and weighing'
    WHEN NOT k.passed THEN 'its check failed'
    WHEN w.uld_record_no <> b.record_no
      OR w.lines_seen <> (SELECT count(*) FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id)
      OR w.reversals_seen <> (SELECT count(*) FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id)
      THEN 'its weighing is stale'
    WHEN w.variance AND w.accepted_at IS NULL THEN 'its weighing is a discrepancy not accepted'
    WHEN NEW.gross_kg <> w.gross_kg OR NEW.cargo_kg <> w.gross_kg - b.tare_kg - nets
      OR NEW.deducted_tare_kg <> CASE WHEN b.owner = 'FORWARDER' AND allowance IS NOT NULL THEN least(b.tare_kg, allowance) ELSE b.tare_kg END
      OR NEW.allowance_unverified <> (b.owner = 'FORWARDER' AND allowance IS NULL)
      OR NEW.chargeable_kg <> w.gross_kg - NEW.deducted_tare_kg - nets THEN 'its weights do not follow from the weighing and the ULD'
    WHEN low IS NULL OR NEW.limit_kg IS DISTINCT FROM low THEN 'its limit is not the lowest that applies'
    WHEN b.marked_max_gross_kg IS NULL AND NOT EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id
           AND f.consolidation_id = x.consolidation_id AND f.unit_no = x.load_unit_no AND f.source = 'AIRLINE' AND f.figure = 'MAX_GROSS_KG'
           AND (f.scope = 'ANY' OR f.scope = u.deck OR (u.deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')))) THEN 'no rated maximum gross'
    WHEN NEW.cargo_kg > cargo_limit THEN 'its cargo is above the booking''s limit per ULD'
    WHEN NEW.booking_id IS DISTINCT FROM u.booking_id OR NEW.others_cargo_kg <> others
      THEN 'it names the ULD''s booking and the cargo of its other completed ULDs'
    WHEN NEW.allowance_g IS NOT NULL AND (NEW.others_cargo_kg + NEW.cargo_kg + NEW.loose_kg) * 1000 > NEW.allowance_g THEN 'the booking''s allowance is exceeded'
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
CREATE TRIGGER build_up_completion_rules BEFORE INSERT ON cargo_phy.build_up_completion
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_completion();

-- A completion's execution is CLOSED at commit: the completion and the close go together.
CREATE FUNCTION cargo_phy.check_build_up_completion_closed() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id AND x.execution_id = NEW.execution_id
       AND x.state = 'CLOSED') THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% has a completion and is not closed', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_completion_closed';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER build_up_completion_closed AFTER INSERT ON cargo_phy.build_up_completion DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_completion_closed();

-- A consolidation does not reopen once a ULD of it is built up (completed), nor with a reopen dated before its
-- build-ups' changes. It runs after consolidation_version_rules, which locks the consolidation row.
CREATE FUNCTION cargo_phy.check_reopen_after_build_up() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  latest timestamptz;
BEGIN
  IF NEW.change <> 'REOPENED' THEN
    RETURN NEW;
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id
       AND x.kind = 'BUILD_UP' AND x.state = 'CLOSED') THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has a ULD built up; it cannot reopen', NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reopen_after_build_up';
  END IF;
  SELECT greatest(max(x.opened_at), max(x.started_at), max(x.cancelled_at),
      max((SELECT max(l.loaded_at) FROM cargo_phy.load_line l WHERE l.tenant_id = x.tenant_id AND l.execution_id = x.execution_id)),
      max((SELECT max(r.reversed_at) FROM cargo_phy.reversal_line r WHERE r.tenant_id = x.tenant_id AND r.execution_id = x.execution_id)),
      max((SELECT max(greatest(h.placed_at, h.released_at)) FROM cargo_phy.hold_entry h
        WHERE h.tenant_id = x.tenant_id AND h.execution_id = x.execution_id)),
      max((SELECT max(b.recorded_at) FROM cargo_phy.build_up_uld b WHERE b.tenant_id = x.tenant_id AND b.execution_id = x.execution_id)),
      max((SELECT max(k.checked_at) FROM cargo_phy.build_up_check k WHERE k.tenant_id = x.tenant_id AND k.execution_id = x.execution_id)),
      max((SELECT max(greatest(w.weighed_at, w.accepted_at)) FROM cargo_phy.build_up_weighing w
        WHERE w.tenant_id = x.tenant_id AND w.execution_id = x.execution_id)))
    INTO latest FROM cargo_phy.load_execution x
    WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id AND x.kind = 'BUILD_UP';
  IF NEW.written_at < latest THEN
    RAISE EXCEPTION 'cargo_phy: version % of consolidation %/% is dated before its build-up', NEW.version_no, NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reopen_after_build_up_time';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER consolidation_version_uld BEFORE INSERT ON cargo_phy.consolidation_version
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_reopen_after_build_up();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['build_up_uld','build_up_check','build_up_weighing','build_up_completion'] LOOP
    EXECUTE format('ALTER TABLE cargo_phy.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_phy.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_phy.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
