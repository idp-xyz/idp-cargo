-- IDP-Cargo SEA V2.202 (a carrier's loading report an operator released is no loading) / PostgreSQL 16.
-- Run only as the migrator role, never at service start. 000001 through 000017 are unchanged.
-- The owner's word of 2026-12-30 (验收标准_阶段12_试点准备.md 十): once an operator has found that the container a carrier
-- reported loaded was not, and released the conflict, that report dates nothing on board and does not keep the container
-- from rolling to another movement. A release names its report by the number the report has on its movement, and a
-- movement numbers its reports from 1: once the container has rolled, the same number is another report's. So a release
-- now names the movement of its report too.
--   carrier_conflict_release.movement_id: the movement whose report the release is of, the one the visit is in when it is
--     written. A writer that does not know the column (the version before) has it filled in. The rows written before
--     keep NULL (no row is written here).
--   release_movement(): that movement, for a row with NULL the one the visit was in when the release was recorded, by its
--     rolls (business times, which never go back on a visit; the time of entry where they are equal).
--   carrier_conflict_release_once: one release at most of a report against a seal and its sealed-at, now per movement. The
--     key does not see that a row with NULL is of the same movement; the check at commit does.
--   carrier_conflict_release_of_movement: an index, for a movement's released reports.
-- Object replaced, with every rule of its latest earlier definition:
--   cargo_sea.check_carrier_conflict_release_at_commit()   000011 (gains the movement, and one release at most also beside
--                                                          a row with NULL)
-- Only the domain keeps what a released report no longer counts for.
-- Locks: ADD COLUMN (nullable, no default) and the constraint swap take ACCESS EXCLUSIVE on carrier_conflict_release for
-- their own duration, CREATE INDEX a SHARE lock; each reads the table once; no row is written. The table's grants cover the column.

ALTER TABLE cargo_sea.carrier_conflict_release ADD COLUMN movement_id text;
ALTER TABLE cargo_sea.carrier_conflict_release DROP CONSTRAINT carrier_conflict_release_once,
  ADD CONSTRAINT carrier_conflict_release_once UNIQUE (tenant_id, visit_id, movement_id, fact_no, phy_seal, phy_sealed_at);
CREATE INDEX carrier_conflict_release_of_movement ON cargo_sea.carrier_conflict_release (tenant_id, movement_id, fact_no);

CREATE FUNCTION cargo_sea.fill_release_movement() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.movement_id IS NULL THEN
    SELECT v.movement_id INTO NEW.movement_id FROM cargo_sea.container_visit v WHERE v.tenant_id = NEW.tenant_id AND v.visit_id = NEW.visit_id;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER carrier_conflict_release_movement BEFORE INSERT ON cargo_sea.carrier_conflict_release
  FOR EACH ROW EXECUTE FUNCTION cargo_sea.fill_release_movement();

-- The movement whose report the release is of.
CREATE FUNCTION cargo_sea.release_movement(cargo_sea.carrier_conflict_release) RETURNS text LANGUAGE sql STABLE AS $fn$
  SELECT coalesce($1.movement_id,
    (SELECT r.from_movement_id FROM cargo_sea.container_visit_roll r
      WHERE r.tenant_id = $1.tenant_id AND r.visit_id = $1.visit_id AND (r.recorded_at, r.entered_at) > ($1.recorded_at, $1.entered_at) ORDER BY r.roll_no LIMIT 1),
    (SELECT v.movement_id FROM cargo_sea.container_visit v WHERE v.tenant_id = $1.tenant_id AND v.visit_id = $1.visit_id))
$fn$;

CREATE OR REPLACE FUNCTION cargo_sea.check_carrier_conflict_release_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  v cargo_sea.container_visit;
  broken text;
  n int;
  top int;
BEGIN
  SELECT * INTO v FROM cargo_sea.container_visit WHERE tenant_id = NEW.tenant_id AND visit_id = NEW.visit_id FOR SHARE;
  IF v.status IN ('ASSIGNED','RELEASED') THEN
    broken := 'a conflict is released on a stuffed container';
  ELSIF v.written_xact IS DISTINCT FROM pg_current_xact_id() THEN
    broken := 'a release is written with a step of its visit''s revision';
  ELSE
    broken := cargo_sea.visit_inconsistency(v);
  END IF;
  IF broken IS NULL AND NEW.movement_id IS DISTINCT FROM v.movement_id THEN
    broken := 'a release names the movement its visit is in';
  END IF;
  IF broken IS NULL AND (SELECT m.state FROM cargo_sea.ocean_movement m
       WHERE m.tenant_id = v.tenant_id AND m.movement_id = v.movement_id) IS DISTINCT FROM 'OPEN' THEN
    broken := 'a conflict is released only while the movement is open';
  END IF;
  IF broken IS NULL AND NOT EXISTS (SELECT 1 FROM cargo_sea.ocean_carrier_fact f
       WHERE f.tenant_id = v.tenant_id AND f.movement_id = v.movement_id AND f.fact_no = NEW.fact_no AND f.kind = 'LOADED_ON_BOARD') THEN
    broken := 'a release is of a loading the carrier reported on the visit''s movement';
  END IF;
  IF broken IS NULL THEN
    SELECT count(*), coalesce(max(r.release_no), 0) INTO n, top FROM cargo_sea.carrier_conflict_release r
      WHERE r.tenant_id = v.tenant_id AND r.visit_id = v.visit_id;
    IF top <> n THEN
      broken := 'releases are numbered without gaps';
    END IF;
  END IF;
  IF broken IS NULL AND EXISTS (SELECT 1 FROM cargo_sea.carrier_conflict_release r
       WHERE r.tenant_id = NEW.tenant_id AND r.visit_id = NEW.visit_id AND r.release_no <> NEW.release_no AND r.movement_id IS NULL AND r.fact_no = NEW.fact_no
         AND r.phy_seal = NEW.phy_seal AND r.phy_sealed_at = NEW.phy_sealed_at AND cargo_sea.release_movement(r) = NEW.movement_id) THEN
    broken := 'a report is released once against a seal';
  END IF;
  IF broken IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_sea: release %/%/%: %', NEW.tenant_id, NEW.visit_id, NEW.release_no, broken
      USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_conflict_release_consistent';
  END IF;
  RETURN NULL;
END $fn$;
