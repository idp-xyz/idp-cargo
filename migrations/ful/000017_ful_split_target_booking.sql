-- IDP-Cargo FUL, stage 5's closing (V2.136) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A split names the booking its rest is linked to (the audit of V2.132, SP-L2): a split within the consolidation, to
-- another booking's line, recorded no target and read as a rest attached nowhere. execution_operation gains
-- to_booking_id, for a short-shipment or a re-plan only, frozen like the operation's other subjects
-- (check_execution_operation_change redefined from 000012, its only definition; 000001 through 000016 are otherwise
-- unchanged). Operations recorded before keep no target booking.
-- Locks: ALTER TABLE takes ACCESS EXCLUSIVE on cargo_ful.execution_operation while it checks its rows.

ALTER TABLE cargo_ful.execution_operation ADD COLUMN to_booking_id text CHECK (length(btrim(to_booking_id)) BETWEEN 1 AND 128),
  ADD CONSTRAINT execution_operation_to_booking CHECK (to_booking_id IS NULL OR kind IN ('SHORT_SHIP','REPLAN_OFFLOADED'));

-- 000012's, with the target booking frozen too.
CREATE OR REPLACE FUNCTION cargo_ful.check_execution_operation_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'DELETE' OR OLD.state IN ('DONE','ABANDONED')
     OR (NEW.tenant_id, NEW.operation_id, NEW.kind, NEW.request_sha256, NEW.requested_by, NEW.requested_at, NEW.entered_at,
         NEW.consolidation_id, NEW.to_consolidation_id, NEW.booking_id, NEW.to_booking_id)
        IS DISTINCT FROM (OLD.tenant_id, OLD.operation_id, OLD.kind, OLD.request_sha256, OLD.requested_by, OLD.requested_at, OLD.entered_at,
         OLD.consolidation_id, OLD.to_consolidation_id, OLD.booking_id, OLD.to_booking_id)
     OR NEW.revision <> OLD.revision + 1 THEN
    RAISE EXCEPTION 'cargo_ful: one-step operation %/% changes only its state and abandonment, until it is done or abandoned',
      OLD.tenant_id, OLD.operation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'execution_operation_frozen';
  END IF;
  IF NEW.state = 'ABANDONED' AND NOT pg_try_advisory_xact_lock(cargo_ful.operation_run_key(NEW.tenant_id, NEW.operation_id)) THEN
    RAISE EXCEPTION 'cargo_ful: one-step operation %/% is being run; it is abandoned once its run ends', NEW.tenant_id, NEW.operation_id
      USING ERRCODE = 'lock_not_available', CONSTRAINT = 'execution_operation_not_running';
  END IF;
  RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
END $fn$;
