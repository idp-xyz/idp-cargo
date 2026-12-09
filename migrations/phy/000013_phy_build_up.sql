-- IDP-Cargo PHY V2.122 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The build-up of a ULD (V2.122, stage 5; the owner's decisions of 2026-12-02 and 2026-12-03 in 验收标准_阶段5_打板与ULD.md,
-- 四 and 八.2, 八.4): a load execution of kind BUILD_UP fills a planned ULD of a CLOSED air consolidation, as a STUFFING
-- fills a container. It records its ULD (number, owner, tare, nets, straps and dunnage, a marked maximum gross), its
-- serviceability checks and its weighings, and is closed only by its completion, written with the close in one
-- transaction. The completion checks the ULD itself; the booking's whole allowance is the booking's load plan's (V2.123).
-- While a completion is in force nothing is added to the build-up; a completed ULD not handed over is reopened to be
-- reworked (改装, 八.3a 7: build_up_reopen), its completion kept, then weighed and completed again (completion_no). Packs
-- unloaded from a ULD are weighed (reversal_line.weighed_weight). check_load_execution_change (000007) is redefined to let
-- a BUILD_UP go from CLOSED to LOADING by a reopening. The rules on the execution's other rows stay as they are (they hold for every kind); the build-up's
-- own rules are triggers of their own, named to run after the existing ones (which lock the execution row first). Until
-- whole ULDs are handed to the airline (V2.124) a build-up takes no carrier evidence, and a consolidation with a
-- completed ULD is neither reopened nor reconciled. 000001 through 000012 are unchanged.
--
-- The whole of a ULD's line unloaded takes the line's live weight and keeps its weight as weighed against it
-- (build_up_unload_weighing): beyond PHY's tolerance a discrepancy, accepted with a reason before the ULD completes again
-- (八.4). A serviceability check is of the ULD record in force when it is made.
--
-- Only PHY's domain keeps: that a weighing's or an unload weighing's tolerance is PHY's settings in force when it is
-- recorded (phy.P3, phy.P4, V2.120), and a weighing's estimated flag; that a consolidation's unit and the ULD's figures
-- were frozen from their sources (V2.121); that a build-up's lines, reversals and holds come in business-time order
-- with its records, weighings, completions and reopenings (the database orders those among themselves).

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

-- packs unloaded from a ULD as weighed (V2.122, 验收标准 八.4), in their line's unit; NULL on every other reversal
ALTER TABLE cargo_phy.reversal_line ADD COLUMN weighed_weight bigint CHECK (weighed_weight > 0);

-- 000007's rule of an execution's changes, the same but that a BUILD_UP goes from CLOSED back to LOADING, changing only
-- its close facts (cleared), when its completion is reopened for rework (check_build_up_execution, build_up_reopen).
CREATE OR REPLACE FUNCTION cargo_phy.check_load_execution_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  fixed text[] := ARRAY['tenant_id','execution_id','consolidation_id','kind','transport_mode','facility_location','facility_code',
    'load_unit_no','opened_by','opened_at','opened_entered_at','created_at'];
  seal_facts text[] := ARRAY['state','closed_by','closed_at','closed_entered_at','close_evidence_source','close_evidence_reference',
    'close_evidence_sha256','close_evidence_occurred_at','revision','updated_at'];
  k text;
  c cargo_phy.consolidation;
  u cargo_phy.planned_load_unit;
  live bigint;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% cannot be deleted', OLD.tenant_id, OLD.execution_id USING ERRCODE = 'restrict_violation';
  END IF;
  IF TG_OP = 'INSERT' THEN
    SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
    IF NEW.kind = 'STUFFING' THEN
      SELECT * INTO u FROM cargo_phy.planned_load_unit
        WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id AND unit_no = NEW.load_unit_no;
      IF c.consolidation_id IS NULL OR c.kind <> 'SEA_LCL_OWN' OR c.state <> 'CLOSED' OR c.transport_mode <> NEW.transport_mode
         OR NEW.state <> 'OPEN' OR u.status IS DISTINCT FROM 'PLANNED'
         OR NEW.opened_at < greatest((SELECT max(v.written_at) FROM cargo_phy.consolidation_version v
               WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = NEW.consolidation_id),
             (SELECT max(greatest(p.planned_at, p.removed_at)) FROM cargo_phy.planned_load_unit p
               WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id),
             (SELECT max(x.cancelled_at) FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id
               AND x.consolidation_id = NEW.consolidation_id AND x.load_unit_no = NEW.load_unit_no)) THEN
        RAISE EXCEPTION 'cargo_phy: consolidation %/% takes no stuffing of unit % now', NEW.tenant_id, NEW.consolidation_id, NEW.load_unit_no
          USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_stuffing';
      END IF;
      RETURN NEW;
    END IF;
    IF c.consolidation_id IS NULL OR c.kind NOT IN ('AIR_CONSOL','SEA_LCL_COLOAD') OR c.state NOT IN ('OPEN','CLOSED')
       OR c.transport_mode <> NEW.transport_mode OR NEW.state <> 'OPEN' THEN
      RAISE EXCEPTION 'cargo_phy: consolidation %/% takes no tender now', NEW.tenant_id, NEW.consolidation_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_consolidation';
    END IF;
    RETURN NEW;
  END IF;
  FOREACH k IN ARRAY fixed LOOP
    IF to_jsonb(OLD)->k IS DISTINCT FROM to_jsonb(NEW)->k THEN
      RAISE EXCEPTION 'cargo_phy: load execution %/% keeps its %', OLD.tenant_id, OLD.execution_id, k USING ERRCODE = 'restrict_violation';
    END IF;
  END LOOP;
  IF OLD.state = 'CANCELLED' THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% is cancelled and changes no more', OLD.tenant_id, OLD.execution_id USING ERRCODE = 'restrict_violation';
  END IF;
  IF (OLD.state = 'CLOSED' AND NEW.state NOT IN ('REWORK','LOADING') AND to_jsonb(OLD) - ARRAY['revision','updated_at'] IS DISTINCT FROM to_jsonb(NEW) - ARRAY['revision','updated_at'])
     OR (OLD.state = 'CLOSED' AND NEW.state = 'REWORK' AND (NEW.kind <> 'STUFFING' OR to_jsonb(OLD) - seal_facts IS DISTINCT FROM to_jsonb(NEW) - seal_facts))
     -- V2.122: a completed ULD reopened for rework (check_build_up_execution checks its reopening)
     OR (OLD.state = 'CLOSED' AND NEW.state = 'LOADING' AND (NEW.kind <> 'BUILD_UP' OR to_jsonb(OLD) - seal_facts IS DISTINCT FROM to_jsonb(NEW) - seal_facts))
     OR (OLD.state NOT IN ('CLOSED','REWORK') AND NEW.state = 'REWORK')
     OR (OLD.state = 'REWORK' AND NEW.state NOT IN ('REWORK','CLOSED','CANCELLED'))
     OR (OLD.state = 'REWORK' AND NEW.state = 'REWORK' AND to_jsonb(OLD) - ARRAY['revision','updated_at'] IS DISTINCT FROM to_jsonb(NEW) - ARRAY['revision','updated_at'])
     OR (OLD.state <> 'OPEN' AND NEW.state = 'OPEN') OR (OLD.state = 'OPEN' AND NEW.state NOT IN ('OPEN','LOADING','CANCELLED'))
     OR (OLD.state = 'ON_HOLD' AND NEW.state = 'CLOSED') THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% cannot go from % to %', OLD.tenant_id, OLD.execution_id, OLD.state, NEW.state
      USING ERRCODE = 'restrict_violation';
  END IF;
  IF OLD.state = 'CLOSED' AND NEW.state = 'REWORK' THEN
    SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
    IF c.state IS DISTINCT FROM 'CLOSED' THEN
      RAISE EXCEPTION 'cargo_phy: consolidation %/% is %; only a CLOSED one has a container opened for rework', NEW.tenant_id, NEW.consolidation_id, c.state
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_rework_consolidation';
    END IF;
    IF EXISTS (SELECT 1 FROM cargo_phy.carrier_load_evidence e WHERE e.tenant_id = NEW.tenant_id AND e.execution_id = NEW.execution_id) THEN
      RAISE EXCEPTION 'cargo_phy: load execution %/% has carrier evidence and is not opened for rework', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_rework_carrier';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM cargo_phy.stuffing_rework r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id
         AND r.ended_kind IS NULL AND r.xmin = pg_current_xact_id()::xid) THEN
      RAISE EXCEPTION 'cargo_phy: load execution %/% is opened for rework with no rework recorded in this transaction', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_rework_record';
    END IF;
  END IF;
  IF NEW.state = 'CANCELLED' THEN
    IF to_jsonb(OLD) - ARRAY['state','cancelled_by','cancelled_at','cancelled_entered_at','cancel_reason','revision','updated_at']
       IS DISTINCT FROM to_jsonb(NEW) - ARRAY['state','cancelled_by','cancelled_at','cancelled_entered_at','cancel_reason','revision','updated_at'] THEN
      RAISE EXCEPTION 'cargo_phy: load execution %/% is cancelled and keeps the rest of its row', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'restrict_violation';
    END IF;
    SELECT coalesce(sum(l.packs), 0) - coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r
        WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id), 0) INTO live
      FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id;
    IF live > 0 THEN
      RAISE EXCEPTION 'cargo_phy: load execution %/% has % live packs and is not given up', NEW.tenant_id, NEW.execution_id, live
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_cancelled_packs';
    END IF;
  END IF;
  IF NEW.kind = 'STUFFING' AND NEW.state = 'CLOSED' AND OLD.state <> 'CLOSED' AND NEW.close_evidence_reference ~ '(^[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]|[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]$)' THEN
    RAISE EXCEPTION 'cargo_phy: the seal of container %/% has a blank at an end of its reference', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_seal_blank';
  END IF;
  IF NEW.kind = 'STUFFING' AND NEW.state = 'CLOSED' AND OLD.state <> 'CLOSED' THEN
    SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
    IF c.state IS DISTINCT FROM 'CLOSED' OR NEW.closed_at < (SELECT max(v.written_at) FROM cargo_phy.consolidation_version v
         WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = NEW.consolidation_id) THEN
      RAISE EXCEPTION 'cargo_phy: consolidation %/% is %; its containers are sealed once it is CLOSED, after its latest version', NEW.tenant_id, NEW.consolidation_id,
        c.state USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_seal_frozen';
    END IF;
  END IF;
  IF OLD.state = 'REWORK' AND NEW.state = 'CLOSED' THEN
    SELECT coalesce(sum(l.packs), 0) - coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r
        WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id), 0) INTO live
      FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id;
    IF live < 1 THEN
      RAISE EXCEPTION 'cargo_phy: load execution %/% holds no live packs and is not sealed again', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_reseal_cargo';
    END IF;
    IF EXISTS (SELECT 1 FROM cargo_phy.stuffing_rework r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id
         AND cargo_phy.seal_key(r.broken_seal_reference) = cargo_phy.seal_key(NEW.close_evidence_reference)) THEN
      RAISE EXCEPTION 'cargo_phy: seal % was on container %/% before and is not put back', NEW.close_evidence_reference, NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_reseal_new';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;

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
 -- a forwarder's tare deducted is capped by the allowance, its nets are not: they are recorded apart (the review of V2.122)
 CONSTRAINT build_up_uld_forwarder_nets CHECK (owner <> 'FORWARDER' OR NOT tare_includes_nets),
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
 uld_record_no integer NOT NULL,
 PRIMARY KEY (tenant_id, execution_id, check_no),
 FOREIGN KEY (tenant_id, execution_id) REFERENCES cargo_phy.load_execution (tenant_id, execution_id),
 FOREIGN KEY (tenant_id, execution_id, uld_record_no) REFERENCES cargo_phy.build_up_uld (tenant_id, execution_id, record_no),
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
 completion_no integer NOT NULL CHECK (completion_no > 0),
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
 completed_by text NOT NULL CHECK (length(btrim(completed_by)) > 0),
 completed_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, completion_no),
 FOREIGN KEY (tenant_id, execution_id, uld_record_no) REFERENCES cargo_phy.build_up_uld (tenant_id, execution_id, record_no),
 FOREIGN KEY (tenant_id, execution_id, check_no) REFERENCES cargo_phy.build_up_check (tenant_id, execution_id, check_no),
 FOREIGN KEY (tenant_id, execution_id, weighing_no) REFERENCES cargo_phy.build_up_weighing (tenant_id, execution_id, weighing_no),
 CONSTRAINT build_up_completion_limit CHECK ((limit_kg IS NULL) = (limit_source IS NULL) AND (limit_kg IS NULL OR gross_kg <= limit_kg))
);

-- A reopening of a completed ULD not handed over, to rework it (改装): the completion it reopens (at most once), why, who
-- and when, and the close facts the execution held (the ULD tag, who closed it, when), cleared from the execution in
-- the same transaction as it goes back to LOADING.
CREATE TABLE cargo_phy.build_up_reopen (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 completion_no integer NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 reopened_by text NOT NULL CHECK (length(btrim(reopened_by)) > 0),
 reopened_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 tag_reference text NOT NULL,
 tag_sha256 char(64) CHECK (tag_sha256 ~ '^[0-9a-f]{64}$'),
 tag_occurred_at timestamptz NOT NULL,
 closed_by text NOT NULL,
 closed_at timestamptz NOT NULL,
 closed_entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, completion_no),
 FOREIGN KEY (tenant_id, execution_id, completion_no) REFERENCES cargo_phy.build_up_completion (tenant_id, execution_id, completion_no),
 CONSTRAINT build_up_reopen_time CHECK (reopened_at >= closed_at)
);

-- The whole of a ULD's line unloaded, weighed against the weight it carried (八.4): the reversal takes the line's live
-- weight; this keeps the weight as weighed, both in grams, with PHY's tolerance then, estimated when the line's weight
-- was apportioned. Beyond the tolerance it is a discrepancy, accepted once with a reason while the ULD is being built.
CREATE TABLE cargo_phy.build_up_unload_weighing (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 reversal_no integer NOT NULL,
 expected_g bigint NOT NULL CHECK (expected_g >= 0),
 weighed_g bigint NOT NULL CHECK (weighed_g > 0),
 tolerance_bp bigint NOT NULL CHECK (tolerance_bp BETWEEN 0 AND 10000),
 tolerance_floor_kg bigint NOT NULL CHECK (tolerance_floor_kg BETWEEN 0 AND 1000),
 settings_version integer NOT NULL CHECK (settings_version >= 0),
 tolerance_g bigint NOT NULL,
 estimated boolean NOT NULL,
 variance boolean NOT NULL,
 accepted_by text,
 accepted_at timestamptz,
 accept_entered_at timestamptz,
 accept_reason text,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, reversal_no),
 FOREIGN KEY (tenant_id, execution_id, reversal_no) REFERENCES cargo_phy.reversal_line (tenant_id, execution_id, reversal_no),
 CONSTRAINT build_up_unload_weighing_tolerance CHECK (tolerance_g = greatest(expected_g * tolerance_bp / 10000, tolerance_floor_kg * 1000)),
 CONSTRAINT build_up_unload_weighing_variance CHECK (variance = (abs(weighed_g - expected_g) > tolerance_g)),
 CONSTRAINT build_up_unload_weighing_accepted CHECK ((accepted_at IS NULL) = (accepted_by IS NULL) AND (accepted_at IS NULL) = (accept_entered_at IS NULL)
   AND (accepted_at IS NULL) = (accept_reason IS NULL) AND (accepted_at IS NULL OR (variance AND length(btrim(accepted_by)) > 0
   AND length(btrim(accept_reason)) BETWEEN 1 AND 500)))
);

-- Whether a build-up has a completion in force: more completions than reopenings.
CREATE FUNCTION cargo_phy.build_up_completed(p_tenant text, p_execution text) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT (SELECT count(*) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = p_tenant AND d.execution_id = p_execution)
    > (SELECT count(*) FROM cargo_phy.build_up_reopen r WHERE r.tenant_id = p_tenant AND r.execution_id = p_execution)
$fn$;

-- The live grams of an execution's lines: each line's live weight (its gross less its reversals') in grams, rounded up
-- line by line, as PHY's domain adds them.
CREATE FUNCTION cargo_phy.live_grams(p_tenant text, p_execution text) RETURNS numeric LANGUAGE sql STABLE AS $fn$
  SELECT coalesce(sum(cargo_phy.grams(l.gross_weight_unit, (l.gross_weight - coalesce((SELECT sum(r.gross_weight) FROM cargo_phy.reversal_line r
      WHERE r.tenant_id = l.tenant_id AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0))::bigint)), 0)
    FROM cargo_phy.load_line l WHERE l.tenant_id = p_tenant AND l.execution_id = p_execution
$fn$;

-- A build-up opens on a planned ULD of a CLOSED air consolidation, dated not before the consolidation's latest version,
-- its units' latest change and the latest cancellation of a build-up on the unit; it closes only with its completion,
-- written in the same transaction before the close, its tag the ULD's number, at the completion's time by its author,
-- the completion's weighing still counting the lines and reversals, nothing live missing and no hold placed. It goes
-- back from CLOSED to LOADING only with the reopening of its completion written in the same transaction before
-- (check_build_up_reopen checked it against the close facts then).
-- (load_execution_rules, which runs first, admits a BUILD_UP's opening as a tender's on an AIR_CONSOL; this trigger
-- narrows it.)
CREATE FUNCTION cargo_phy.check_build_up_execution() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_phy.consolidation;
  u cargo_phy.planned_load_unit;
  done cargo_phy.build_up_completion;
  w cargo_phy.build_up_weighing;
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
  IF OLD.state = 'CLOSED' AND NEW.state = 'LOADING' AND NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_reopen r
       WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id AND r.xmin = pg_current_xact_id()::xid
         AND r.completion_no = (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
           AND d.execution_id = NEW.execution_id)) THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is reopened only with the reopening of its completion, written in this transaction', NEW.tenant_id,
      NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_build_up_reopen';
  END IF;
  IF NEW.state = 'CANCELLED' AND EXISTS (SELECT 1 FROM cargo_phy.build_up_unload_weighing uw WHERE uw.tenant_id = NEW.tenant_id
       AND uw.execution_id = NEW.execution_id AND uw.variance AND uw.accepted_at IS NULL) THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% has an unload weighing discrepancy not accepted; it is not given up', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_build_up_unload_open';
  END IF;
  IF NEW.state = 'CLOSED' AND OLD.state <> 'CLOSED' THEN
    SELECT * INTO done FROM cargo_phy.build_up_completion WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id
      ORDER BY completion_no DESC LIMIT 1;
    SELECT b.uld_number INTO number FROM cargo_phy.build_up_uld b
      WHERE b.tenant_id = NEW.tenant_id AND b.execution_id = NEW.execution_id AND b.record_no = done.uld_record_no;
    SELECT * INTO w FROM cargo_phy.build_up_weighing WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id
      AND weighing_no = done.weighing_no;
    IF done.execution_id IS NULL OR NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
         AND d.execution_id = NEW.execution_id AND d.completion_no = done.completion_no AND d.xmin = pg_current_xact_id()::xid)
       OR NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id)
       OR NEW.closed_at <> done.completed_at OR NEW.closed_by <> done.completed_by OR NEW.close_evidence_reference IS DISTINCT FROM number
       OR w.lines_seen <> (SELECT count(*) FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id)
       OR w.reversals_seen <> (SELECT count(*) FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id)
       OR EXISTS (SELECT 1 FROM cargo_phy.hold_entry h WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id AND h.released_at IS NULL)
       OR cargo_phy.live_packs(NEW.tenant_id, NEW.execution_id) < 1 THEN
      RAISE EXCEPTION 'cargo_phy: build-up %/% closes only with its completion, written in this transaction, its tag the ULD''s number, its weighing '
        'current, its cargo on it and no hold placed', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_build_up_completion';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_execution_uld BEFORE INSERT OR UPDATE ON cargo_phy.load_execution
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_execution();

-- A build-up's lines come while its consolidation is CLOSED, dated not before its latest version (as a stuffing's).
-- While it is CLOSED or a completion is in force (written and not reopened), a build-up takes no line, reversal or hold.
-- A reversal of a ULD's line is weighed: a part takes its weight, below the line's live weight; the whole line takes the
-- live weight (its weight as weighed kept in build_up_unload_weighing); only the whole of a line measured by itself,
-- with nothing off it yet, comes off unweighed; never more packs than are live. A reversal of a ULD's line is weighed: the
-- whole live line of a line weighed by itself (MEASURED) may reuse its weight; any other gives the packs' weight as
-- weighed, which a part takes (and leaves weight to the rest) and the whole line closes on its live weight. A build-up
-- takes no carrier evidence until its ULD is handed over (V2.124); no other kind's reversal is weighed. The execution
-- row is locked by the rules trigger, which runs first.
CREATE FUNCTION cargo_phy.check_build_up_addition() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  l cargo_phy.load_line;
  s text;
  live_packs bigint;
  live_weight bigint;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' THEN
    IF (to_jsonb(NEW)->>'weighed_weight') IS NOT NULL THEN -- only a reversal has the column
      RAISE EXCEPTION 'cargo_phy: only a ULD''s unloaded packs are weighed on their reversal (%/%)', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_weighed';
    END IF;
    RETURN NEW;
  END IF;
  IF x.state = 'CLOSED' OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is completed; nothing is added to it unless it is reopened (%)', NEW.tenant_id, NEW.execution_id, TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = TG_TABLE_NAME || '_build_up';
  END IF;
  IF TG_TABLE_NAME = 'carrier_load_evidence' THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% takes no carrier evidence before its ULD is handed over', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_load_evidence_build_up';
  END IF;
  IF TG_TABLE_NAME = 'reversal_line' THEN
    SELECT * INTO l FROM cargo_phy.load_line WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id AND line_no = NEW.line_no;
    SELECT l.packs - coalesce(sum(r.packs), 0), l.gross_weight - coalesce(sum(r.gross_weight), 0) INTO live_packs, live_weight
      FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id AND r.line_no = NEW.line_no;
    IF (CASE WHEN NEW.weighed_weight IS NULL THEN NEW.packs <> live_packs OR l.basis <> 'MEASURED' OR NEW.gross_weight <> live_weight
               OR EXISTS (SELECT 1 FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id
                 AND r.line_no = NEW.line_no)
             WHEN NEW.packs < live_packs THEN NEW.gross_weight <> NEW.weighed_weight OR NEW.weighed_weight >= live_weight
             ELSE NEW.packs <> live_packs OR NEW.gross_weight <> live_weight END) THEN
      RAISE EXCEPTION 'cargo_phy: packs unloaded from ULD %/% are weighed: a part takes its weight and leaves the rest, the whole line its live weight '
        '(unweighed only the whole of a line measured by itself, nothing off it yet)', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_build_up_weighed';
    END IF;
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
CREATE TRIGGER hold_entry_uld BEFORE INSERT ON cargo_phy.hold_entry FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_addition();
CREATE TRIGGER carrier_load_evidence_uld BEFORE INSERT ON cargo_phy.carrier_load_evidence
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_addition();

-- A build-up's ULD records, checks and weighings come in order while it is being built (OPEN, LOADING, ON_HOLD) with no
-- completion in force, dated not before its opening, the execution row locked first; a ULD is of the planned type; a weighing
-- counts the lines and reversals and the ULD record in force, its expected gross is the live lines' grams with the tare,
-- the nets and the straps and dunnage, and it is written open (accepted later, by its own update).
CREATE FUNCTION cargo_phy.check_build_up_record() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  u cargo_phy.planned_load_unit;
  b cargo_phy.build_up_uld;
  n integer;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state NOT IN ('OPEN','LOADING','ON_HOLD') OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% is no build-up being built', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = TG_TABLE_NAME || '_building';
  END IF;
  CASE TG_TABLE_NAME
  WHEN 'build_up_uld' THEN
    SELECT count(*) INTO n FROM cargo_phy.build_up_uld WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
    SELECT * INTO u FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id AND unit_no = x.load_unit_no;
    IF NEW.record_no <> n + 1 OR left(NEW.uld_number, 3) <> u.type_code OR NEW.recorded_at < x.opened_at THEN
      RAISE EXCEPTION 'cargo_phy: ULD record % of %/% is the next one, a ULD of type %, dated after the opening', NEW.record_no, NEW.tenant_id,
        NEW.execution_id, u.type_code USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_uld_record';
    END IF;
  WHEN 'build_up_check' THEN
    SELECT count(*) INTO n FROM cargo_phy.build_up_check WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
    IF NEW.check_no <> n + 1 OR NEW.checked_at < x.opened_at OR NEW.uld_record_no IS DISTINCT FROM (SELECT max(b2.record_no)
         FROM cargo_phy.build_up_uld b2 WHERE b2.tenant_id = NEW.tenant_id AND b2.execution_id = NEW.execution_id) THEN
      RAISE EXCEPTION 'cargo_phy: check % of %/% is the next one, of the ULD record in force, dated after the opening', NEW.check_no, NEW.tenant_id,
        NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_check_record';
    END IF;
  ELSE
    SELECT count(*) INTO n FROM cargo_phy.build_up_weighing WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
    SELECT * INTO b FROM cargo_phy.build_up_uld WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id ORDER BY record_no DESC LIMIT 1;
    IF NEW.weighing_no <> n + 1 OR NEW.uld_record_no IS DISTINCT FROM b.record_no OR NEW.accepted_at IS NOT NULL OR NEW.weighed_at < b.recorded_at
       OR NEW.lines_seen <> (SELECT count(*) FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id)
       OR NEW.reversals_seen <> (SELECT count(*) FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id)
       OR NEW.expected_g <> cargo_phy.live_grams(NEW.tenant_id, NEW.execution_id) + (b.tare_kg + b.nets_kg + b.straps_kg) * 1000 THEN
      RAISE EXCEPTION 'cargo_phy: weighing % of %/% is the next one, written open, of the lines, reversals and ULD record in force, with their expected gross',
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

-- A weighing changes only by its acceptance, once, of the latest weighing while the build-up is being built with no
-- completion in force; it is never deleted.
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
          AND w.weighing_no > NEW.weighing_no)
     OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) THEN
    RAISE EXCEPTION 'cargo_phy: weighing %/%/% is accepted once, the latest, while its ULD is being built', NEW.tenant_id, NEW.execution_id,
      NEW.weighing_no USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_weighing_change BEFORE UPDATE OR DELETE ON cargo_phy.build_up_weighing
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_weighing_change();

-- An unload weighing is written, not accepted, with its reversal (in this transaction): the whole of a build-up's line
-- weighed, its weights the reversal's live weight and weight as weighed in grams, estimated when the line was apportioned.
-- A ULD's whole line weighed at another weight than it carried has its unload weighing at commit.
CREATE FUNCTION cargo_phy.check_build_up_unload_weighing() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  r cargo_phy.reversal_line;
  l cargo_phy.load_line;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: unload weighing %/%/% cannot be deleted', OLD.tenant_id, OLD.execution_id, OLD.reversal_no USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  IF TG_OP = 'UPDATE' THEN
    IF OLD.accepted_at IS NOT NULL OR NEW.accepted_at IS NULL OR x.state NOT IN ('OPEN','LOADING','ON_HOLD')
       OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) OR NEW.accepted_at < (SELECT v.reversed_at FROM cargo_phy.reversal_line v
            WHERE v.tenant_id = NEW.tenant_id AND v.execution_id = NEW.execution_id AND v.reversal_no = NEW.reversal_no)
       OR to_jsonb(OLD) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason']
          IS DISTINCT FROM to_jsonb(NEW) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason'] THEN
      RAISE EXCEPTION 'cargo_phy: unload weighing %/%/% is accepted once while its ULD is being built', NEW.tenant_id, NEW.execution_id, NEW.reversal_no
        USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  SELECT * INTO r FROM cargo_phy.reversal_line WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id AND reversal_no = NEW.reversal_no;
  SELECT * INTO l FROM cargo_phy.load_line WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id AND line_no = r.line_no;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR r.weighed_weight IS NULL OR NEW.accepted_at IS NOT NULL
     OR NOT EXISTS (SELECT 1 FROM cargo_phy.reversal_line v WHERE v.tenant_id = NEW.tenant_id AND v.execution_id = NEW.execution_id
          AND v.reversal_no = NEW.reversal_no AND v.xmin = pg_current_xact_id()::xid)
     OR l.packs <> (SELECT sum(v.packs) FROM cargo_phy.reversal_line v WHERE v.tenant_id = r.tenant_id AND v.execution_id = r.execution_id
          AND v.line_no = r.line_no)
     OR NEW.expected_g <> cargo_phy.grams(l.gross_weight_unit, r.gross_weight) OR NEW.weighed_g <> cargo_phy.grams(l.gross_weight_unit, r.weighed_weight)
     OR NEW.estimated <> (l.basis = 'APPORTIONED') THEN
    RAISE EXCEPTION 'cargo_phy: unload weighing %/%/% is of the whole of a ULD''s line weighed in this transaction, its weights the reversal''s, written open',
      NEW.tenant_id, NEW.execution_id, NEW.reversal_no USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_unload_weighing_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_unload_weighing_rules BEFORE INSERT OR UPDATE OR DELETE ON cargo_phy.build_up_unload_weighing
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_unload_weighing();

CREATE FUNCTION cargo_phy.check_build_up_unload_weighed() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.weighed_weight IS NOT NULL AND NEW.weighed_weight <> NEW.gross_weight AND NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_unload_weighing u
       WHERE u.tenant_id = NEW.tenant_id AND u.execution_id = NEW.execution_id AND u.reversal_no = NEW.reversal_no) THEN
    RAISE EXCEPTION 'cargo_phy: the whole line unloaded in reversal %/%/% is weighed at another weight than it carried, with no unload weighing',
      NEW.tenant_id, NEW.execution_id, NEW.reversal_no USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_unload_weighing';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER reversal_line_unload_weighing AFTER INSERT ON cargo_phy.reversal_line DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_unload_weighed();

-- The live packs of an execution: its lines' packs less their reversals'.
CREATE FUNCTION cargo_phy.live_packs(p_tenant text, p_execution text) RETURNS bigint LANGUAGE sql STABLE AS $fn$
  SELECT coalesce((SELECT sum(l.packs) FROM cargo_phy.load_line l WHERE l.tenant_id = p_tenant AND l.execution_id = p_execution), 0)
    - coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = p_tenant AND r.execution_id = p_execution), 0)
$fn$;

-- A completion is written before its execution's close in one transaction (check_build_up_execution), the next of the
-- build-up's with none in force (the first, or the next after a reopening, dated not before it), while the build-up is
-- LOADING with cargo on it and no hold placed, and its consolidation CLOSED, dated not before the
-- consolidation's latest version nor the records it names. It names the latest ULD record, a passed latest check and the
-- latest weighing, which counts the lines and reversals as they are and is no discrepancy left open; its weights follow
-- from them; the limit is the lowest total-gross limit that applies (every deck's while the position waits for the
-- airline) with its source, and a rated maximum gross is known; the cargo is within the booking's per-ULD cargo limit;
-- every lot on the ULD is cleared by screening. The booking's whole allowance is not the completion's (验收标准 八.2).
CREATE FUNCTION cargo_phy.check_build_up_completion() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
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
    AND f.unit_no = x.load_unit_no AND f.figure = 'MAX_GROSS_KG' AND (f.source <> 'REFERENCE' OR f.verified)
    AND (f.scope = 'ANY' OR f.scope = deck OR (deck IS NULL AND f.scope IN ('MAIN_DECK','LOWER_DECK')));
  low := least(low, b.marked_max_gross_kg);
  SELECT min(f.value) INTO cargo_limit FROM cargo_phy.planned_load_unit_figure f WHERE f.tenant_id = NEW.tenant_id
    AND f.consolidation_id = x.consolidation_id AND f.unit_no = x.load_unit_no AND f.source = 'BOOKING' AND f.figure = 'MAX_CARGO_KG'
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
             AND f.source = NEW.limit_source AND f.value = low AND (f.source <> 'REFERENCE' OR f.verified)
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

-- A reopening reopens the completion in force of a CLOSED build-up of a CLOSED consolidation, with no carrier evidence
-- on it, written before the execution goes back to LOADING (the execution row locked first): it keeps the close facts
-- the execution holds, and is dated not before them.
CREATE FUNCTION cargo_phy.check_build_up_reopen() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  s text;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  SELECT state INTO s FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR SHARE;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state <> 'CLOSED' OR s IS DISTINCT FROM 'CLOSED'
     OR NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id)
     OR NEW.completion_no <> (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
          AND d.execution_id = NEW.execution_id)
     OR EXISTS (SELECT 1 FROM cargo_phy.carrier_load_evidence e WHERE e.tenant_id = NEW.tenant_id AND e.execution_id = NEW.execution_id)
     OR NEW.tag_reference IS DISTINCT FROM x.close_evidence_reference OR NEW.tag_sha256 IS DISTINCT FROM x.close_evidence_sha256
     OR NEW.tag_occurred_at IS DISTINCT FROM x.close_evidence_occurred_at OR NEW.closed_by IS DISTINCT FROM x.closed_by
     OR NEW.closed_at IS DISTINCT FROM x.closed_at OR NEW.closed_entered_at IS DISTINCT FROM x.closed_entered_at THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% reopens its completion in force while it is CLOSED, its consolidation CLOSED, nothing with the carrier, '
      'keeping its close facts', NEW.tenant_id, NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_reopen_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_reopen_rules BEFORE INSERT ON cargo_phy.build_up_reopen FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_reopen();
CREATE TRIGGER build_up_reopen_immutable BEFORE UPDATE OR DELETE ON cargo_phy.build_up_reopen FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();

-- A reopening's execution is not CLOSED on the completion it reopened at commit: it went back to LOADING with it.
CREATE FUNCTION cargo_phy.check_build_up_reopen_loading() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id AND x.execution_id = NEW.execution_id AND x.state = 'CLOSED')
     AND NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% has its completion reopened and is still closed', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_reopen_loading';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER build_up_reopen_loading AFTER INSERT ON cargo_phy.build_up_reopen DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_reopen_loading();

-- A consolidation is neither reconciled nor reopened while a completed ULD of it holds cargo (not handed over before
-- V2.124), nor reopened with a reopen dated before its build-ups' changes. It runs after consolidation_version_rules,
-- which locks the consolidation row.
CREATE FUNCTION cargo_phy.check_reopen_after_build_up() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  latest timestamptz;
BEGIN
  IF NEW.change = 'RECONCILED' AND EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id
       AND x.consolidation_id = NEW.consolidation_id AND x.kind = 'BUILD_UP' AND x.state = 'CLOSED'
       AND cargo_phy.live_packs(x.tenant_id, x.execution_id) > 0) THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has a completed ULD not handed over; it is not reconciled', NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reconcile_after_handover';
  END IF;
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
        WHERE w.tenant_id = x.tenant_id AND w.execution_id = x.execution_id)),
      max((SELECT max(d.completed_at) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = x.tenant_id AND d.execution_id = x.execution_id)),
      max((SELECT max(r.reopened_at) FROM cargo_phy.build_up_reopen r WHERE r.tenant_id = x.tenant_id AND r.execution_id = x.execution_id)))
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
  FOREACH tbl IN ARRAY ARRAY['build_up_uld','build_up_check','build_up_weighing','build_up_completion','build_up_reopen','build_up_unload_weighing'] LOOP
    EXECUTE format('ALTER TABLE cargo_phy.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_phy.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_phy.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
