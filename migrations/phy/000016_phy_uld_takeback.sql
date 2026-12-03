-- IDP-Cargo PHY V2.125 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Take-back after the hand-over (V2.125, stage 5; 验收标准_阶段5_打板与ULD.md 八.5): a ULD handed over and returned to the
-- forwarder whole (build_up_takeback), reopened with it in the same transaction, so that it is weighed and completed
-- again before it is handed over again; packs taken back from a ULD the airline holds (OFFLOADED_BY_FORWARDER on the
-- CLOSED build-up handed over), after which its weighing no longer covers its content; the airline's re-weighing of a
-- ULD it holds (build_up_reweighing), which becomes its effective weighing (uld_effective). The load plan's ULD rows
-- name the effective weighing they counted. This migration redefines check_build_up_unload_weighing of 000013,
-- check_load_plan_confirmation_uld of 000014, check_build_up_reopen, check_build_up_addition,
-- load_plan_confirmation_holds and check_reopen_after_build_up of 000015 and packs_taken_back of 000010 (each as noted where it is redefined); 000001
-- through 000015 are otherwise unchanged.

-- Whether the airline holds a build-up's ULD: its completion in force is handed over (a take-back reopens it).
CREATE FUNCTION cargo_phy.build_up_held(p_tenant text, p_execution text) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT cargo_phy.build_up_completed(p_tenant, p_execution) AND EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h
    WHERE h.tenant_id = p_tenant AND h.execution_id = p_execution AND h.completion_no = (SELECT max(d.completion_no)
      FROM cargo_phy.build_up_completion d WHERE d.tenant_id = p_tenant AND d.execution_id = p_execution))
$fn$;

-- A ULD returned to the forwarder whole: the hand-over it ends, why, the terminal's return receipt, who and when.
CREATE TABLE cargo_phy.build_up_takeback (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 completion_no integer NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 evidence_source text NOT NULL CHECK (length(btrim(evidence_source)) BETWEEN 1 AND 64),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 128),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 evidence_occurred_at timestamptz NOT NULL,
 taken_back_by text NOT NULL CHECK (length(btrim(taken_back_by)) > 0),
 taken_back_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, completion_no),
 FOREIGN KEY (tenant_id, execution_id, completion_no) REFERENCES cargo_phy.build_up_handover (tenant_id, execution_id, completion_no),
 CONSTRAINT build_up_takeback_evidence_time CHECK (evidence_occurred_at <= taken_back_at)
);

-- A take-back ends the hand-over of the completion in force of a CLOSED build-up of a CLOSED consolidation the airline
-- holds, it and its receipt dated not before the hand-over, it not before the carrier's evidence and the re-weighings
-- (V2.125's review, M2); the completion is reopened in the
-- same transaction (build_up_takeback_reopened; check_build_up_reopen admits the reopening of a completion handed over
-- only with its take-back written in it).
CREATE FUNCTION cargo_phy.check_build_up_takeback() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  h cargo_phy.build_up_handover;
  s text;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  SELECT state INTO s FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR SHARE;
  SELECT * INTO h FROM cargo_phy.build_up_handover WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id
    AND completion_no = NEW.completion_no;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state <> 'CLOSED' OR s IS DISTINCT FROM 'CLOSED'
     OR NOT cargo_phy.build_up_held(NEW.tenant_id, NEW.execution_id)
     OR NEW.completion_no <> (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
          AND d.execution_id = NEW.execution_id)
     OR NEW.evidence_occurred_at < h.handed_over_at
     OR NEW.taken_back_at < greatest(h.handed_over_at, (SELECT max(e.recorded_at) FROM cargo_phy.carrier_load_evidence e
          WHERE e.tenant_id = NEW.tenant_id AND e.execution_id = NEW.execution_id), (SELECT max(g.recorded_at) FROM cargo_phy.build_up_reweighing g
          WHERE g.tenant_id = NEW.tenant_id AND g.execution_id = NEW.execution_id)) THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% is no ULD the airline holds, of a CLOSED consolidation, to take back now', NEW.tenant_id,
      NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_takeback_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_takeback_rules BEFORE INSERT ON cargo_phy.build_up_takeback FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_takeback();
CREATE TRIGGER build_up_takeback_immutable BEFORE UPDATE OR DELETE ON cargo_phy.build_up_takeback
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();

CREATE FUNCTION cargo_phy.check_build_up_takeback_reopened() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_reopen r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id
       AND r.completion_no = NEW.completion_no) THEN
    RAISE EXCEPTION 'cargo_phy: ULD %/% is taken back without its completion % reopened', NEW.tenant_id, NEW.execution_id, NEW.completion_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_takeback_reopened';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER build_up_takeback_reopened AFTER INSERT ON cargo_phy.build_up_takeback DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_takeback_reopened();

-- 000015's, but that a completion handed over is reopened with its take-back written in the same transaction (the
-- carrier's evidence of an earlier hand-over no longer keeps a later completion from its rework).
CREATE OR REPLACE FUNCTION cargo_phy.check_build_up_reopen() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
     OR (EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id
          AND h.completion_no = NEW.completion_no)
        AND NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_takeback t WHERE t.tenant_id = NEW.tenant_id AND t.execution_id = NEW.execution_id
          AND t.completion_no = NEW.completion_no AND t.xmin = pg_current_xact_id()::xid))
     OR NEW.tag_reference IS DISTINCT FROM x.close_evidence_reference OR NEW.tag_sha256 IS DISTINCT FROM x.close_evidence_sha256
     OR NEW.tag_occurred_at IS DISTINCT FROM x.close_evidence_occurred_at OR NEW.closed_by IS DISTINCT FROM x.closed_by
     OR NEW.closed_at IS DISTINCT FROM x.closed_at OR NEW.closed_entered_at IS DISTINCT FROM x.closed_entered_at THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% reopens its completion in force while it is CLOSED, its consolidation CLOSED, not handed over or taken back now, '
      'keeping its close facts', NEW.tenant_id, NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_reopen_rules';
  END IF;
  RETURN NEW;
END $fn$;

-- 000015's, but that packs are taken back (OFFLOADED_BY_FORWARDER) only from a ULD handed over, and, while the airline
-- holds it (build_up_held), only taken back: the reversal is written on the CLOSED build-up, weighed as any.
CREATE OR REPLACE FUNCTION cargo_phy.check_build_up_addition() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
  IF TG_TABLE_NAME = 'carrier_load_evidence' THEN
    -- V2.124: the carrier's evidence follows a ULD once its completion in force is handed over, not dated before it
    IF NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) OR NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h
         WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id AND h.handed_over_at <= NEW.recorded_at
           AND h.completion_no = (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
             AND d.execution_id = NEW.execution_id)) THEN
      RAISE EXCEPTION 'cargo_phy: build-up %/% takes carrier evidence once its ULD is handed over, dated not before', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_load_evidence_build_up';
    END IF;
    RETURN NEW;
  END IF;
  IF (x.state = 'CLOSED' OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id))
     AND NOT (TG_TABLE_NAME = 'reversal_line' AND x.state = 'CLOSED' AND cargo_phy.build_up_held(NEW.tenant_id, NEW.execution_id)) THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is completed; nothing is added to it unless it is reopened (%)', NEW.tenant_id, NEW.execution_id, TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = TG_TABLE_NAME || '_build_up';
  END IF;
  IF TG_TABLE_NAME = 'reversal_line' THEN
    -- V2.125: packs are taken back only from a ULD handed over, not before its first hand-over; while the airline holds it,
    -- only taken back
    IF NEW.reason = 'OFFLOADED_BY_FORWARDER' AND NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h WHERE h.tenant_id = NEW.tenant_id
         AND h.execution_id = NEW.execution_id AND h.handed_over_at <= NEW.reversed_at) THEN
      RAISE EXCEPTION 'cargo_phy: packs are taken back from ULD %/% only once it was handed over', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_build_up_taken_back';
    END IF;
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

-- 000013's, but that an unload weighing is also accepted while the airline holds the ULD (packs taken back from it).
CREATE OR REPLACE FUNCTION cargo_phy.check_build_up_unload_weighing() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
    IF OLD.accepted_at IS NOT NULL OR NEW.accepted_at IS NULL
       OR ((x.state NOT IN ('OPEN','LOADING','ON_HOLD') OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id))
         AND NOT (x.state = 'CLOSED' AND cargo_phy.build_up_held(NEW.tenant_id, NEW.execution_id))) OR NEW.accepted_at < (SELECT v.reversed_at FROM cargo_phy.reversal_line v
            WHERE v.tenant_id = NEW.tenant_id AND v.execution_id = NEW.execution_id AND v.reversal_no = NEW.reversal_no)
       OR to_jsonb(OLD) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason']
          IS DISTINCT FROM to_jsonb(NEW) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason'] THEN
      RAISE EXCEPTION 'cargo_phy: unload weighing %/%/% is accepted once while its ULD is being built or the airline holds it', NEW.tenant_id, NEW.execution_id, NEW.reversal_no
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

-- The weight in grams of what came off a build-up after its first seen reversals, as weighed when it came off (the
-- weight weighed, else the reversal's), as PHY's domain adds it.
CREATE FUNCTION cargo_phy.uld_came_off_g(p_tenant text, p_execution text, p_seen integer) RETURNS numeric LANGUAGE sql STABLE AS $fn$
  SELECT coalesce(sum(cargo_phy.grams(l.gross_weight_unit, coalesce(r.weighed_weight, r.gross_weight))), 0)
    FROM cargo_phy.reversal_line r
    JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
  WHERE r.tenant_id = p_tenant AND r.execution_id = p_execution AND r.reversal_no > p_seen
$fn$;

-- The airline's re-weighing of a ULD it holds: the completion handed over and the reversals it saw, who weighed it with
-- the evidence, the gross and the deductions as at the completion, the cargo, the cargo expected, the tolerance in
-- force, the variance and its acceptance.
CREATE TABLE cargo_phy.build_up_reweighing (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 reweighing_no integer NOT NULL CHECK (reweighing_no > 0),
 completion_no integer NOT NULL,
 reversals_seen integer NOT NULL CHECK (reversals_seen >= 0),
 weighed_by_party text NOT NULL CHECK (weighed_by_party IN ('AIRLINE','GROUND_HANDLER')),
 evidence_source text NOT NULL CHECK (length(btrim(evidence_source)) BETWEEN 1 AND 64),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 128),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 evidence_occurred_at timestamptz NOT NULL,
 gross_kg bigint NOT NULL CHECK (gross_kg BETWEEN 1 AND 100000),
 tare_kg bigint NOT NULL CHECK (tare_kg >= 0),
 nets_kg bigint NOT NULL CHECK (nets_kg >= 0),
 cargo_kg bigint NOT NULL CHECK (cargo_kg > 0),
 expected_g bigint NOT NULL CHECK (expected_g >= 0),
 tolerance_bp bigint NOT NULL CHECK (tolerance_bp BETWEEN 0 AND 10000),
 tolerance_floor_kg bigint NOT NULL CHECK (tolerance_floor_kg BETWEEN 0 AND 1000),
 settings_version integer NOT NULL CHECK (settings_version >= 0),
 tolerance_g bigint NOT NULL,
 variance boolean NOT NULL,
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 accepted_by text,
 accepted_at timestamptz,
 accept_entered_at timestamptz,
 accept_reason text,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, reweighing_no),
 FOREIGN KEY (tenant_id, execution_id, completion_no) REFERENCES cargo_phy.build_up_handover (tenant_id, execution_id, completion_no),
 CONSTRAINT build_up_reweighing_cargo CHECK (cargo_kg = gross_kg - tare_kg - nets_kg),
 CONSTRAINT build_up_reweighing_tolerance CHECK (tolerance_g = greatest(expected_g * tolerance_bp / 10000, tolerance_floor_kg * 1000)),
 CONSTRAINT build_up_reweighing_variance CHECK (variance = (abs(cargo_kg * 1000 - expected_g) > tolerance_g)),
 CONSTRAINT build_up_reweighing_evidence_time CHECK (evidence_occurred_at <= recorded_at),
 CONSTRAINT build_up_reweighing_accepted CHECK ((accepted_at IS NULL) = (accepted_by IS NULL) AND (accepted_at IS NULL) = (accept_entered_at IS NULL)
   AND (accepted_at IS NULL) = (accept_reason IS NULL) AND (accepted_at IS NULL OR (variance AND accepted_at >= recorded_at
   AND length(btrim(accepted_by)) > 0 AND length(btrim(accept_reason)) BETWEEN 1 AND 500)))
);

-- A re-weighing is of a ULD the airline holds, with packs on it, numbered next, of the completion in force, counting
-- every reversal, its deductions the completion's ULD record's, its cargo expected the last effective weighing's less
-- what came off since, it and its ticket dated not before the hand-over and the packs taken back it covers (V2.125's
-- review, M2); written open. Only its variance is accepted later, once, while
-- the airline holds the ULD on the same completion; it is never deleted.
CREATE FUNCTION cargo_phy.check_build_up_reweighing() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  d cargo_phy.build_up_completion;
  u cargo_phy.build_up_uld;
  h cargo_phy.build_up_handover;
  last_g numeric;
  seen integer;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: re-weighing %/%/% cannot be deleted', OLD.tenant_id, OLD.execution_id, OLD.reweighing_no
      USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  IF TG_OP = 'UPDATE' THEN
    IF OLD.accepted_at IS NOT NULL OR NEW.accepted_at IS NULL OR NOT cargo_phy.build_up_held(NEW.tenant_id, NEW.execution_id)
       OR NEW.completion_no <> (SELECT max(c.completion_no) FROM cargo_phy.build_up_completion c WHERE c.tenant_id = NEW.tenant_id
            AND c.execution_id = NEW.execution_id)
       OR to_jsonb(OLD) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason']
          IS DISTINCT FROM to_jsonb(NEW) - ARRAY['accepted_by','accepted_at','accept_entered_at','accept_reason'] THEN
      RAISE EXCEPTION 'cargo_phy: re-weighing %/%/% is accepted once while the airline holds its ULD', NEW.tenant_id, NEW.execution_id,
        NEW.reweighing_no USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  SELECT * INTO d FROM cargo_phy.build_up_completion WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id
    AND completion_no = NEW.completion_no;
  SELECT * INTO u FROM cargo_phy.build_up_uld WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id AND record_no = d.uld_record_no;
  SELECT * INTO h FROM cargo_phy.build_up_handover WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id
    AND completion_no = NEW.completion_no;
  SELECT g.cargo_kg * 1000, g.reversals_seen INTO last_g, seen FROM cargo_phy.build_up_reweighing g WHERE g.tenant_id = NEW.tenant_id
    AND g.execution_id = NEW.execution_id AND g.completion_no = NEW.completion_no ORDER BY g.reweighing_no DESC LIMIT 1;
  IF NOT FOUND THEN
    SELECT d.cargo_kg * 1000, w.reversals_seen INTO last_g, seen FROM cargo_phy.build_up_weighing w WHERE w.tenant_id = NEW.tenant_id
      AND w.execution_id = NEW.execution_id AND w.weighing_no = d.weighing_no;
  END IF;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state <> 'CLOSED' OR NOT cargo_phy.build_up_held(NEW.tenant_id, NEW.execution_id)
     OR NEW.completion_no <> (SELECT max(c.completion_no) FROM cargo_phy.build_up_completion c WHERE c.tenant_id = NEW.tenant_id
          AND c.execution_id = NEW.execution_id)
     OR NEW.reweighing_no <> 1 + (SELECT count(*) FROM cargo_phy.build_up_reweighing g WHERE g.tenant_id = NEW.tenant_id
          AND g.execution_id = NEW.execution_id)
     OR NEW.reversals_seen <> (SELECT count(*) FROM cargo_phy.reversal_line v WHERE v.tenant_id = NEW.tenant_id AND v.execution_id = NEW.execution_id)
     OR cargo_phy.live_packs(NEW.tenant_id, NEW.execution_id) < 1
     OR NEW.tare_kg <> u.tare_kg OR NEW.nets_kg <> u.nets_kg
     OR NEW.expected_g <> greatest(last_g - cargo_phy.uld_came_off_g(NEW.tenant_id, NEW.execution_id, seen), 0)
     OR greatest(NEW.recorded_at, NEW.evidence_occurred_at) < greatest(h.handed_over_at, (SELECT max(v.reversed_at)
          FROM cargo_phy.reversal_line v WHERE v.tenant_id = NEW.tenant_id AND v.execution_id = NEW.execution_id))
     OR NEW.evidence_occurred_at < greatest(h.handed_over_at, (SELECT max(v.reversed_at) FROM cargo_phy.reversal_line v
          WHERE v.tenant_id = NEW.tenant_id AND v.execution_id = NEW.execution_id))
     OR NEW.accepted_at IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_phy: re-weighing %/%/% is of a ULD the airline holds, numbered next, of its completion in force, seeing every reversal, '
      'its deductions and expected cargo as they are, written open', NEW.tenant_id, NEW.execution_id, NEW.reweighing_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_reweighing_rules';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_reweighing_rules BEFORE INSERT OR UPDATE OR DELETE ON cargo_phy.build_up_reweighing
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_reweighing();

-- A completed ULD's effective weighing: of its completion in force, its latest re-weighing, else the completion's own;
-- the cargo in kilograms, and whether it covers the ULD's content (no reversal after the weighing it is).
CREATE FUNCTION cargo_phy.uld_effective(p_tenant text, p_execution text, OUT completion_no integer, OUT reweighing_no integer,
  OUT cargo_kg bigint, OUT covers boolean) LANGUAGE sql STABLE AS $fn$
  WITH d AS (SELECT c.completion_no, c.cargo_kg, w.reversals_seen FROM cargo_phy.build_up_completion c
      JOIN cargo_phy.build_up_weighing w ON w.tenant_id = c.tenant_id AND w.execution_id = c.execution_id AND w.weighing_no = c.weighing_no
      WHERE c.tenant_id = p_tenant AND c.execution_id = p_execution ORDER BY c.completion_no DESC LIMIT 1),
    g AS (SELECT r.reweighing_no, r.cargo_kg, r.reversals_seen FROM cargo_phy.build_up_reweighing r, d
      WHERE r.tenant_id = p_tenant AND r.execution_id = p_execution AND r.completion_no = d.completion_no ORDER BY r.reweighing_no DESC LIMIT 1)
  SELECT d.completion_no, g.reweighing_no, coalesce(g.cargo_kg, d.cargo_kg),
    coalesce(g.reversals_seen, d.reversals_seen) = (SELECT count(*) FROM cargo_phy.reversal_line v WHERE v.tenant_id = p_tenant
      AND v.execution_id = p_execution)
  FROM d LEFT JOIN g ON true
$fn$;

-- A ULD row names the effective weighing it counted: the re-weighing (none: the completion's own).
ALTER TABLE cargo_phy.load_plan_confirmation_uld ADD COLUMN reweighing_no integer,
  ADD FOREIGN KEY (tenant_id, execution_id, reweighing_no) REFERENCES cargo_phy.build_up_reweighing (tenant_id, execution_id, reweighing_no);

-- 000014's, but that a ULD row counts the ULD's effective weighing (uld_effective) as it is, covering its content, with
-- no re-weighing or unload weighing variance open, re-weighed not after the confirmation.
CREATE OR REPLACE FUNCTION cargo_phy.check_load_plan_confirmation_uld() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
     OR NOT EXISTS (SELECT 1 FROM cargo_phy.uld_effective(NEW.tenant_id, NEW.execution_id) e WHERE e.completion_no = NEW.completion_no
          AND e.reweighing_no IS NOT DISTINCT FROM NEW.reweighing_no AND e.cargo_kg = NEW.cargo_kg AND e.covers)
     OR EXISTS (SELECT 1 FROM cargo_phy.build_up_reweighing g WHERE g.tenant_id = NEW.tenant_id AND g.execution_id = NEW.execution_id
          AND g.completion_no = NEW.completion_no AND g.variance AND g.accepted_at IS NULL)
     OR EXISTS (SELECT 1 FROM cargo_phy.build_up_unload_weighing w WHERE w.tenant_id = NEW.tenant_id AND w.execution_id = NEW.execution_id
          AND w.variance AND w.accepted_at IS NULL)
     OR (of IS NOT NULL AND (of <> NEW.booking_id OR line <> NEW.line_no OR version IS DISTINCT FROM (SELECT p.capacity_version
          FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id AND p.consolidation_id = NEW.consolidation_id
          AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no)))
     OR greatest(d.completed_at, (SELECT g.recorded_at FROM cargo_phy.build_up_reweighing g WHERE g.tenant_id = NEW.tenant_id
          AND g.execution_id = NEW.execution_id AND g.reweighing_no = NEW.reweighing_no)) > (SELECT p.confirmed_at FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = NEW.tenant_id
          AND p.consolidation_id = NEW.consolidation_id AND p.booking_id = NEW.booking_id AND p.confirmation_no = NEW.confirmation_no) THEN
    RAISE EXCEPTION 'cargo_phy: the ULD of %/% is counted with its completion in force and its effective weighing (covering its content, no variance open), of a unit of booking % on its line or of none, completed '
      'not after the confirmation, with its header',
      NEW.tenant_id, NEW.execution_id, NEW.booking_id USING ERRCODE = 'check_violation', CONSTRAINT = 'load_plan_confirmation_uld_rules';
  END IF;
  RETURN NEW;
END $fn$;

-- 000015's, but that each ULD row's effective weighing is still the ULD's and still covers its content.
CREATE OR REPLACE FUNCTION cargo_phy.load_plan_confirmation_holds(p_tenant text, p_consolidation text, p_booking text, p_no integer) RETURNS boolean
  LANGUAGE sql STABLE AS $fn$
  SELECT p_no = (SELECT max(p.confirmation_no) FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = p_tenant
      AND p.consolidation_id = p_consolidation AND p.booking_id = p_booking)
    AND cargo_phy.load_plan_confirmation_why(p_tenant, p_consolidation, p_booking, p_no) IS NULL
    AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_uld u JOIN cargo_phy.load_execution x ON x.tenant_id = u.tenant_id
        AND x.execution_id = u.execution_id
      WHERE u.tenant_id = p_tenant AND u.consolidation_id = p_consolidation AND u.booking_id = p_booking AND u.confirmation_no = p_no
        AND (x.state <> 'CLOSED' OR NOT cargo_phy.build_up_completed(x.tenant_id, x.execution_id)
          OR u.completion_no <> (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = x.tenant_id
            AND d.execution_id = x.execution_id)
          OR NOT EXISTS (SELECT 1 FROM cargo_phy.uld_effective(x.tenant_id, x.execution_id) e WHERE e.completion_no = u.completion_no
            AND e.reweighing_no IS NOT DISTINCT FROM u.reweighing_no AND e.covers)
          OR EXISTS (SELECT 1 FROM cargo_phy.unit_booking(x.tenant_id, x.consolidation_id, x.load_unit_no) b WHERE b.booking_id IS NOT NULL
            AND (b.booking_id <> p_booking OR b.capacity_line <> u.line_no OR b.capacity_version IS DISTINCT FROM (SELECT p.capacity_version
              FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = p_tenant AND p.consolidation_id = p_consolidation
              AND p.booking_id = p_booking AND p.confirmation_no = p_no)))))
    AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_house o
      WHERE o.tenant_id = p_tenant AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no
        AND (NOT EXISTS (SELECT 1 FROM cargo_phy.membership_entry e WHERE e.tenant_id = p_tenant AND e.shipment_id = o.shipment_id
              AND e.consolidation_id = p_consolidation AND e.end_kind IS NULL AND e.entry_no = o.entry_no AND e.packs = o.planned_packs)
          OR o.uld_packs <> (SELECT s.packs FROM cargo_phy.shipment_live(p_tenant, p_consolidation, o.shipment_id, 'BUILD_UP') s)
          OR o.loose_packs <> (SELECT s.packs FROM cargo_phy.shipment_live(p_tenant, p_consolidation, o.shipment_id, 'TENDER') s)
          OR EXISTS (SELECT 1 FROM cargo_phy.load_line l JOIN cargo_phy.load_execution x ON x.tenant_id = l.tenant_id AND x.execution_id = l.execution_id
              WHERE l.tenant_id = p_tenant AND x.consolidation_id = p_consolidation AND l.shipment_id = o.shipment_id AND x.kind = 'TENDER'
                AND x.state <> 'CANCELLED'
                AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id
                  AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0)
                AND EXISTS (SELECT 1 FROM cargo_phy.measurement_version m WHERE m.tenant_id = l.tenant_id AND m.lot_id = l.lot_id
                  AND m.entered_at > (SELECT p.entered_at FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = p_tenant
                    AND p.consolidation_id = p_consolidation AND p.booking_id = p_booking AND p.confirmation_no = p_no)))))
    AND NOT EXISTS (SELECT 1 FROM cargo_phy.hold_entry h JOIN cargo_phy.load_execution x ON x.tenant_id = h.tenant_id AND x.execution_id = h.execution_id
      WHERE h.tenant_id = p_tenant AND x.consolidation_id = p_consolidation AND h.released_at IS NULL AND x.state <> 'CANCELLED'
        AND EXISTS (SELECT 1 FROM cargo_phy.load_line l JOIN cargo_phy.load_plan_confirmation_house o ON o.tenant_id = l.tenant_id
            AND o.shipment_id = l.shipment_id AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no
          WHERE l.tenant_id = h.tenant_id AND l.execution_id = h.execution_id
            AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id
              AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0)))
$fn$;

-- 000010's, but that a ULD's packs taken back are its reversals OFFLOADED_BY_FORWARDER entered after its first hand-over
-- (while the airline held it, or once it was returned), and that packs taken back and loaded again in the consolidation
-- did not leave it: of each lot, the packs taken back count up to the drop of the house's live packs in the
-- consolidation from just before the lot's first take-back to now (验收标准 八.10; V2.125's review, M3, and its
-- verification, N1), as PHY's HouseTakeBacks counts them.
CREATE OR REPLACE FUNCTION cargo_phy.packs_taken_back(p_tenant text, p_consolidation text, p_shipment text) RETURNS bigint LANGUAGE sql STABLE AS $fn$
  WITH back AS (SELECT l.lot_id, sum(r.packs) AS packs, min(r.entered_at) AS first_at FROM cargo_phy.reversal_line r
      JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
      JOIN cargo_phy.load_execution x ON x.tenant_id = r.tenant_id AND x.execution_id = r.execution_id
    WHERE r.tenant_id = p_tenant AND l.consolidation_id = p_consolidation AND l.shipment_id = p_shipment
      AND r.reason = 'OFFLOADED_BY_FORWARDER' AND CASE WHEN x.kind = 'BUILD_UP' THEN r.entered_at >= (SELECT min(h.entered_at)
        FROM cargo_phy.build_up_handover h WHERE h.tenant_id = x.tenant_id AND h.execution_id = x.execution_id)
        ELSE x.state = 'CLOSED' AND r.entered_at >= x.closed_entered_at END
    GROUP BY l.lot_id)
  SELECT coalesce(sum(least(b.packs, greatest(
      (SELECT coalesce(sum(l.packs - coalesce((SELECT sum(v.packs) FROM cargo_phy.reversal_line v WHERE v.tenant_id = l.tenant_id
          AND v.execution_id = l.execution_id AND v.line_no = l.line_no AND v.entered_at < b.first_at), 0)), 0)
        FROM cargo_phy.load_line l WHERE l.tenant_id = p_tenant AND l.consolidation_id = p_consolidation AND l.shipment_id = p_shipment
          AND l.lot_id = b.lot_id AND l.entered_at < b.first_at)
      - (SELECT coalesce(sum(l.packs - coalesce((SELECT sum(v.packs) FROM cargo_phy.reversal_line v WHERE v.tenant_id = l.tenant_id
          AND v.execution_id = l.execution_id AND v.line_no = l.line_no), 0)), 0)
        FROM cargo_phy.load_line l WHERE l.tenant_id = p_tenant AND l.consolidation_id = p_consolidation AND l.shipment_id = p_shipment
          AND l.lot_id = b.lot_id), 0))), 0)::bigint
  FROM back b
$fn$;

-- 000015's, but that a consolidation is not reconciled either while a ULD the airline holds, with packs on it, has packs
-- taken back and is not re-weighed (its effective weighing does not cover its content) or its re-weighing's variance is
-- open (V2.125's review, L4).
CREATE OR REPLACE FUNCTION cargo_phy.check_reopen_after_build_up() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  latest timestamptz;
BEGIN
  IF NEW.change = 'RECONCILED' AND EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id
       AND x.consolidation_id = NEW.consolidation_id AND x.kind = 'BUILD_UP' AND x.state = 'CLOSED'
       AND cargo_phy.live_packs(x.tenant_id, x.execution_id) > 0
       AND NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h WHERE h.tenant_id = x.tenant_id AND h.execution_id = x.execution_id
         AND h.completion_no = (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = x.tenant_id
           AND d.execution_id = x.execution_id))) THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has a completed ULD not handed over; it is not reconciled', NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reconcile_after_handover';
  END IF;
  IF NEW.change = 'RECONCILED' AND EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id
       AND x.consolidation_id = NEW.consolidation_id AND x.kind = 'BUILD_UP' AND x.state = 'CLOSED'
       AND cargo_phy.live_packs(x.tenant_id, x.execution_id) > 0 AND cargo_phy.build_up_held(x.tenant_id, x.execution_id)
       AND (NOT (SELECT e.covers FROM cargo_phy.uld_effective(x.tenant_id, x.execution_id) e)
         OR EXISTS (SELECT 1 FROM cargo_phy.build_up_reweighing g WHERE g.tenant_id = x.tenant_id AND g.execution_id = x.execution_id
           AND g.variance AND g.accepted_at IS NULL AND g.completion_no = (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d
             WHERE d.tenant_id = x.tenant_id AND d.execution_id = x.execution_id)))) THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has a ULD with packs taken back and not re-weighed, or its re-weighing''s variance open; '
      'it is not reconciled', NEW.tenant_id,
      NEW.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reconcile_after_reweighing';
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

DO $rls$
BEGIN
  ALTER TABLE cargo_phy.build_up_takeback ENABLE ROW LEVEL SECURITY;
  ALTER TABLE cargo_phy.build_up_takeback FORCE ROW LEVEL SECURITY;
  CREATE POLICY tenant_isolation ON cargo_phy.build_up_takeback USING (tenant_id = current_setting('app.tenant_id',true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
  ALTER TABLE cargo_phy.build_up_reweighing ENABLE ROW LEVEL SECURITY;
  ALTER TABLE cargo_phy.build_up_reweighing FORCE ROW LEVEL SECURITY;
  CREATE POLICY tenant_isolation ON cargo_phy.build_up_reweighing USING (tenant_id = current_setting('app.tenant_id',true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
END $rls$;
