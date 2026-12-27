-- IDP-Cargo SEA V2.198 (a container's plate corrected, and its VGM held against its maximum gross) / PostgreSQL 16.
-- Run only as the migrator role, never at service start. 000001 through 000016 are unchanged.
-- 验收标准_阶段12_试点准备.md 五: the tare and the maximum gross of a container were recorded at its assignment and
-- never again: one mistyped refused a right VGM for good, and a VGM over the maximum gross was taken.
--   container_plate_correction: one immutable row per correction (or first record) of a visit's plate, from what to what,
--     why, by whom and when. The visit's plate columns change only with it, written in the same transaction. after_assertion
--     is how many VGM assertions the visit had then: those stay as they were stated, the later ones are held against the plate.
-- Objects replaced, each with every rule of its latest earlier definition:
--   cargo_sea.check_visit_change()             000014 (gains the correction)
--   cargo_sea.visit_inconsistency()            000011 (the tare holds the assertions made since the last correction)
--   cargo_sea.check_vgm_assertion_at_commit()  000008 (a new assertion fits the plate, the maximum gross as well; an earlier one stands)
-- Only the domain keeps that a correction is dated not before the visit's last change, that a VGM the corrected plate
-- refuses is a pending item of the movement, and that the movement's finalized doc facts then go back to open.
-- Deployment: SEA writes the plate columns, whose UPDATE grant is in migrations/grants/cargo_app.sql: apply the migration,
-- then the grants, before SEA runs.
-- Locks: the foreign key takes SHARE ROW EXCLUSIVE on container_visit for its own duration; no table is rewritten, no row
-- is read or written.

CREATE TABLE cargo_sea.container_plate_correction (
 tenant_id text NOT NULL,
 visit_id text NOT NULL,
 correction_no integer NOT NULL CHECK (correction_no > 0),
 from_tare_kg bigint, -- NULL, all three, when the plate was not known yet
 from_max_gross_kg bigint,
 from_source text,
 to_tare_kg bigint NOT NULL,
 to_max_gross_kg bigint NOT NULL,
 to_source text NOT NULL,
 after_assertion integer NOT NULL CHECK (after_assertion >= 0), -- set by the database
 reason text NOT NULL CHECK (length(btrim(reason)) > 0 AND length(reason) <= 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, visit_id, correction_no),
 FOREIGN KEY (tenant_id, visit_id) REFERENCES cargo_sea.container_visit (tenant_id, visit_id),
 CONSTRAINT container_plate_correction_from CHECK (num_nulls(from_tare_kg, from_max_gross_kg, from_source) IN (0, 3)),
 CONSTRAINT container_plate_correction_to CHECK (to_tare_kg > 0 AND to_max_gross_kg > to_tare_kg AND to_source IN ('CSC_PLATE','CARRIER')),
 CONSTRAINT container_plate_correction_changes CHECK ((from_tare_kg, from_max_gross_kg, from_source) IS DISTINCT FROM (to_tare_kg, to_max_gross_kg, to_source))
);

-- A correction is immutable; it is the next of its visit and starts from the plate the visit has.
CREATE FUNCTION cargo_sea.check_plate_correction() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP <> 'INSERT' THEN
    RAISE EXCEPTION 'cargo_sea: a plate correction is never changed' USING ERRCODE = 'restrict_violation';
  END IF;
  IF NEW.correction_no <> 1 + coalesce((SELECT max(c.correction_no) FROM cargo_sea.container_plate_correction c
       WHERE c.tenant_id = NEW.tenant_id AND c.visit_id = NEW.visit_id), 0)
     OR NOT EXISTS (SELECT 1 FROM cargo_sea.container_visit v WHERE v.tenant_id = NEW.tenant_id AND v.visit_id = NEW.visit_id AND v.status <> 'RELEASED'
       AND (v.tare_kg, v.max_gross_kg, v.plate_source) IS NOT DISTINCT FROM (NEW.from_tare_kg, NEW.from_max_gross_kg, NEW.from_source)) THEN
    RAISE EXCEPTION 'cargo_sea: plate correction % of container visit %/% is its next, of a visit not released, and starts from the plate the visit has',
      NEW.correction_no, NEW.tenant_id, NEW.visit_id USING ERRCODE = 'check_violation', CONSTRAINT = 'container_plate_correction_next';
  END IF;
  SELECT coalesce(max(a.version), 0) INTO NEW.after_assertion FROM cargo_sea.vgm_assertion a
    WHERE a.tenant_id = NEW.tenant_id AND a.visit_id = NEW.visit_id;
  RETURN NEW;
END $fn$;
CREATE TRIGGER container_plate_correction_rules BEFORE INSERT OR UPDATE OR DELETE ON cargo_sea.container_plate_correction FOR EACH ROW
  EXECUTE FUNCTION cargo_sea.check_plate_correction();

-- At commit the visit has the plate its last correction gives: a correction is not written without the change it states.
CREATE FUNCTION cargo_sea.check_plate_correction_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_sea.container_visit v JOIN LATERAL (SELECT c.to_tare_kg, c.to_max_gross_kg, c.to_source
         FROM cargo_sea.container_plate_correction c WHERE c.tenant_id = v.tenant_id AND c.visit_id = v.visit_id
         ORDER BY c.correction_no DESC LIMIT 1) last ON true
       WHERE v.tenant_id = NEW.tenant_id AND v.visit_id = NEW.visit_id
         AND (v.tare_kg, v.max_gross_kg, v.plate_source) IS NOT DISTINCT FROM (last.to_tare_kg, last.to_max_gross_kg, last.to_source)) THEN
    RAISE EXCEPTION 'cargo_sea: container visit %/% has the plate its last correction gives', NEW.tenant_id, NEW.visit_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'container_plate_correction_applied';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER container_plate_correction_applied AFTER INSERT ON cargo_sea.container_plate_correction
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_sea.check_plate_correction_at_commit();

ALTER TABLE cargo_sea.container_plate_correction ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_sea.container_plate_correction FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_sea.container_plate_correction
  USING (tenant_id = current_setting('app.tenant_id', true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id', true));

CREATE OR REPLACE FUNCTION cargo_sea.check_visit_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  step text[] := ARRAY['revision','updated_at','written_xact'];
  stuffing text[] := ARRAY['status','execution_id','difference_reason','stuffed_by','stuffed_at','stuffed_phy_seal','stuffed_phy_sealed_at','revision','updated_at','written_xact'];
  release text[] := ARRAY['status','release_reason','released_by','released_at','revision','updated_at','written_xact'];
  move text[] := ARRAY['status','revision','updated_at','written_xact'];
  roll text[] := ARRAY['movement_id','revision','updated_at','written_xact'];
  plate text[] := ARRAY['tare_kg','max_gross_kg','plate_source','revision','updated_at','written_xact'];
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_sea: container visit %/% is never deleted', OLD.tenant_id, OLD.visit_id USING ERRCODE = 'restrict_violation';
  END IF;
  NEW.written_xact := pg_current_xact_id();
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'ASSIGNED' OR NEW.revision <> 1 THEN
      RAISE EXCEPTION 'cargo_sea: container visit %/% starts ASSIGNED at revision 1', NEW.tenant_id, NEW.visit_id
        USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
  END IF;
  IF NEW.revision = OLD.revision + 1 AND (
       (OLD.status = 'ASSIGNED' AND NEW.status = 'STUFFED' AND to_jsonb(OLD) - stuffing = to_jsonb(NEW) - stuffing)
    OR (OLD.status = 'ASSIGNED' AND NEW.status = 'RELEASED' AND to_jsonb(OLD) - release = to_jsonb(NEW) - release)
    OR (OLD.status = 'STUFFED' AND NEW.status = 'VGM_SUBMITTED' AND to_jsonb(OLD) - move = to_jsonb(NEW) - move)
    OR (OLD.status = 'VGM_SUBMITTED' AND NEW.status = 'GATED_IN' AND to_jsonb(OLD) - move = to_jsonb(NEW) - move)
    OR (OLD.status = 'GATED_IN' AND NEW.status = 'LOADED' AND to_jsonb(OLD) - move = to_jsonb(NEW) - move)
    OR (OLD.status = 'GATED_IN' AND NEW.status = 'VGM_SUBMITTED' AND to_jsonb(OLD) - move = to_jsonb(NEW) - move)
    OR (OLD.status <> 'RELEASED' AND NEW.status = OLD.status AND to_jsonb(OLD) - step = to_jsonb(NEW) - step)
    OR (OLD.status IN ('STUFFED','VGM_SUBMITTED','GATED_IN') AND NEW.status = OLD.status AND NEW.movement_id <> OLD.movement_id
        AND to_jsonb(OLD) - roll = to_jsonb(NEW) - roll
        AND EXISTS (SELECT 1 FROM cargo_sea.container_visit_roll r WHERE r.tenant_id = NEW.tenant_id AND r.visit_id = NEW.visit_id
             AND r.from_movement_id = OLD.movement_id AND r.to_movement_id = NEW.movement_id AND r.xmin = pg_current_xact_id()::xid)
        AND EXISTS (SELECT 1 FROM cargo_sea.ocean_movement m WHERE m.tenant_id = NEW.tenant_id AND m.movement_id = NEW.movement_id
             AND m.consolidation_id = NEW.consolidation_id AND m.kind = 'SEA_LCL_OWN' AND m.state <> 'CANCELLED'))
    OR (OLD.status <> 'RELEASED' AND NEW.status = OLD.status AND to_jsonb(OLD) - plate = to_jsonb(NEW) - plate
        AND EXISTS (SELECT 1 FROM cargo_sea.container_plate_correction c WHERE c.tenant_id = NEW.tenant_id AND c.visit_id = NEW.visit_id
             AND (c.from_tare_kg, c.from_max_gross_kg, c.from_source) IS NOT DISTINCT FROM (OLD.tare_kg, OLD.max_gross_kg, OLD.plate_source)
             AND (c.to_tare_kg, c.to_max_gross_kg, c.to_source) IS NOT DISTINCT FROM (NEW.tare_kg, NEW.max_gross_kg, NEW.plate_source)
             AND c.xmin = pg_current_xact_id()::xid))) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'cargo_sea: container visit %/% leaves ASSIGNED once, for STUFFED or RELEASED; STUFFED only for VGM_SUBMITTED, that only for GATED_IN, GATED_IN only for LOADED or back to VGM_SUBMITTED; a sealed container not loaded moves to another movement of its consolidation only with its roll; its plate changes only with its correction; otherwise only its revision moves, by one, and never once released',
    OLD.tenant_id, OLD.visit_id USING ERRCODE = 'restrict_violation';
END $fn$;

CREATE OR REPLACE FUNCTION cargo_sea.visit_inconsistency(v cargo_sea.container_visit) RETURNS text LANGUAGE plpgsql AS $fn$
DECLARE
  m cargo_sea.ocean_movement;
  n int;
  top int;
  early boolean;
  versions int;
  version_top int;
  signed int;
  events int;
  event_top int;
  last_in int;
  last_out int;
  last_load int;
  restated int;
BEGIN
  SELECT * INTO m FROM cargo_sea.ocean_movement WHERE tenant_id = v.tenant_id AND movement_id = v.movement_id FOR SHARE;
  IF m.kind IS DISTINCT FROM 'SEA_LCL_OWN' OR m.consolidation_id IS DISTINCT FROM v.consolidation_id THEN
    RETURN 'a container is assigned on an own-container movement, for its consolidation';
  END IF;
  IF v.status <> 'RELEASED' AND m.state = 'CANCELLED' THEN
    RETURN 'a movement that is not open holds no container';
  END IF;
  SELECT count(*), coalesce(max(s.seal_no), 0), coalesce(bool_or(s.recorded_at < v.assigned_at), false) INTO n, top, early
    FROM cargo_sea.container_seal s WHERE s.tenant_id = v.tenant_id AND s.visit_id = v.visit_id;
  IF top <> n THEN
    RETURN 'seals are numbered without gaps';
  END IF;
  IF early THEN
    RETURN 'a seal is recorded not before the container was assigned';
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_sea.container_seal a JOIN cargo_sea.container_seal b
       ON b.tenant_id = a.tenant_id AND b.visit_id = a.visit_id AND b.seal_no = a.seal_no + 1
       WHERE a.tenant_id = v.tenant_id AND a.visit_id = v.visit_id AND (b.number = a.number OR b.recorded_at < a.recorded_at)) THEN
    RETURN 'a further seal has another number and is recorded not before the one it replaces';
  END IF;
  IF v.status IN ('STUFFED','VGM_SUBMITTED','GATED_IN','LOADED') AND n = 0 THEN
    RETURN 'a stuffed container has a seal';
  END IF;
  SELECT count(*), coalesce(max(e.event_no), 0),
         coalesce(max(e.event_no) FILTER (WHERE e.kind = 'GATE_IN_TERMINAL'), 0),
         coalesce(max(e.event_no) FILTER (WHERE e.kind = 'GATE_OUT_TERMINAL'), 0),
         coalesce(max(e.event_no) FILTER (WHERE e.kind = 'LOADED_ON_BOARD'), 0)
    INTO events, event_top, last_in, last_out, last_load
    FROM cargo_sea.container_event e WHERE e.tenant_id = v.tenant_id AND e.visit_id = v.visit_id;
  IF event_top <> events THEN
    RETURN 'container events are numbered without gaps';
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_sea.container_event e WHERE e.tenant_id = v.tenant_id AND e.visit_id = v.visit_id AND e.recorded_at < v.assigned_at) THEN
    RETURN 'a container event is recorded not before the container was assigned';
  END IF;
  IF (v.status IN ('GATED_IN','LOADED')) IS DISTINCT FROM (last_in > last_out) THEN
    RETURN 'a container is gated in or loaded exactly when its latest gate-in comes after its latest gate-out';
  END IF;
  IF (v.status = 'LOADED') IS DISTINCT FROM (last_load > 0) THEN
    RETURN 'a container is loaded exactly when it is recorded loaded on board';
  END IF;
  IF last_load > 0 AND last_out > last_load THEN
    RETURN 'a container is taken back out of the terminal only while it is not loaded: no gate-out comes after a loading';
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_sea.container_event o WHERE o.tenant_id = v.tenant_id AND o.visit_id = v.visit_id
       AND o.kind = 'GATE_OUT_TERMINAL'
       AND (SELECT p.kind FROM cargo_sea.container_event p WHERE p.tenant_id = o.tenant_id AND p.visit_id = o.visit_id
              AND p.kind IN ('GATE_IN_TERMINAL','GATE_OUT_TERMINAL') AND p.event_no < o.event_no
            ORDER BY p.event_no DESC LIMIT 1) IS DISTINCT FROM 'GATE_IN_TERMINAL') THEN
    RETURN 'a gate-out follows a gate-in of the same container with no gate-out between them';
  END IF;
  IF v.status IN ('VGM_SUBMITTED','GATED_IN','LOADED') THEN
    SELECT count(*), coalesce(max(a.version), 0) INTO versions, version_top FROM cargo_sea.vgm_assertion a
      WHERE a.tenant_id = v.tenant_id AND a.visit_id = v.visit_id;
    SELECT cargo_sea.vgm_signatory_count(v.visit_id) INTO signed;
    IF versions = 0 OR version_top <> versions OR signed <> versions THEN
      RETURN 'a submitted container has its VGM assertions, numbered without gaps, each with its signatory';
    END IF;
    -- a mass stated before the plate was corrected stays as it was stated: only the later ones are held against it
    SELECT coalesce(max(c.after_assertion), 0) INTO restated FROM cargo_sea.container_plate_correction c
      WHERE c.tenant_id = v.tenant_id AND c.visit_id = v.visit_id;
    IF v.tare_kg IS NOT NULL AND EXISTS (SELECT 1 FROM cargo_sea.vgm_assertion a
         WHERE a.tenant_id = v.tenant_id AND a.visit_id = v.visit_id AND a.version > restated AND a.mass_grams < v.tare_kg * 1000) THEN
      RETURN 'the verified gross mass is not below the tare';
    END IF;
  END IF;
  RETURN NULL;
END $fn$;

CREATE OR REPLACE FUNCTION cargo_sea.check_vgm_assertion_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  v cargo_sea.container_visit;
  cut timestamptz;
  st text;
BEGIN
  SELECT * INTO v FROM cargo_sea.container_visit WHERE tenant_id = NEW.tenant_id AND visit_id = NEW.visit_id FOR SHARE;
  IF v.status IS DISTINCT FROM 'VGM_SUBMITTED' OR (TG_OP = 'INSERT' AND v.written_xact IS DISTINCT FROM pg_current_xact_id()) THEN
    RAISE EXCEPTION 'cargo_sea: VGM assertion %/%/% is written with a step of a submitted visit', NEW.tenant_id, NEW.visit_id, NEW.version
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
  END IF;
  IF TG_OP = 'UPDATE' AND v.written_xact IS DISTINCT FROM pg_current_xact_id() THEN
    RAISE EXCEPTION 'cargo_sea: the carrier''s answer to VGM assertion %/%/% is written with a step of the visit', NEW.tenant_id, NEW.visit_id, NEW.version
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
  END IF;
  SELECT m.state INTO st FROM cargo_sea.ocean_movement m WHERE m.tenant_id = v.tenant_id AND m.movement_id = v.movement_id FOR SHARE;
  IF TG_OP = 'INSERT' AND st IS DISTINCT FROM 'OPEN' THEN
    RAISE EXCEPTION 'cargo_sea: VGM assertion %/%/% is recorded while the movement is open', NEW.tenant_id, NEW.visit_id, NEW.version
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
  END IF;
  IF TG_OP = 'UPDATE' AND NEW.response = 'REJECTED' AND st IS DISTINCT FROM 'OPEN' THEN
    RAISE EXCEPTION 'cargo_sea: VGM assertion %/%/% is rejected while the movement is open', NEW.tenant_id, NEW.visit_id, NEW.version
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
  END IF;
  IF TG_OP = 'UPDATE' AND st IS DISTINCT FROM 'OPEN' AND st IS DISTINCT FROM 'FINAL' THEN
    RAISE EXCEPTION 'cargo_sea: the carrier''s answer to VGM assertion %/%/% is recorded while the movement is open or final', NEW.tenant_id, NEW.visit_id, NEW.version
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
  END IF;
  -- the tare here too: visit_inconsistency leaves out an assertion that a correction of the same transaction follows
  IF TG_OP = 'INSERT' AND NEW.mass_grams < v.tare_kg * 1000 THEN
    RAISE EXCEPTION 'cargo_sea: VGM assertion %/%/% is below the tare of the container''s plate', NEW.tenant_id, NEW.visit_id, NEW.version
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
  END IF;
  IF TG_OP = 'INSERT' AND NEW.mass_grams > v.max_gross_kg * 1000 THEN
    RAISE EXCEPTION 'cargo_sea: VGM assertion %/%/% is over the maximum gross of the container''s plate', NEW.tenant_id, NEW.visit_id, NEW.version
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
  END IF;
  IF TG_OP = 'INSERT' THEN
    SELECT c.cut_off_at INTO cut FROM cargo_sea.voyage_cut_off c
      JOIN cargo_sea.booking_link l ON l.tenant_id = c.tenant_id AND l.movement_id = c.movement_id AND l.link_no = c.link_no
      WHERE c.tenant_id = v.tenant_id AND c.movement_id = v.movement_id AND c.leg_no = 1 AND c.kind = 'VGM'
        AND l.link_no = (SELECT max(link_no) FROM cargo_sea.booking_link WHERE tenant_id = v.tenant_id AND movement_id = v.movement_id);
    -- A missing cut-off makes "submitted after it" false, so a reason is refused; after it, a reason is required.
    IF (cut IS NOT NULL AND NEW.submitted_at > cut) IS DISTINCT FROM (NEW.late_reason IS NOT NULL) THEN
      RAISE EXCEPTION 'cargo_sea: VGM assertion %/%/% has a late reason exactly when it is submitted after the VGM cut-off', NEW.tenant_id, NEW.visit_id, NEW.version
        USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_assertion_consistent';
    END IF;
  END IF;
  RETURN NULL;
END $fn$;
