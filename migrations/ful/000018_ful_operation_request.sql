-- IDP-Cargo FUL, stage 11 (V2.189) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A one-step operation keeps the request it was asked with (验收标准_阶段11_界面.md 二十 1), so that whoever asked for it
-- finishes it from any device: until now FUL kept only the request's SHA-256, and a stopped operation went on only when
-- the same request was sent again. execution_operation gains request, a JSON object written with the operation and frozen
-- like its SHA-256 (check_execution_operation_change redefined from 000017, its latest definition; 000001 through 000017
-- are otherwise unchanged). Operations recorded before keep none: they are finished by sending the request again, or
-- abandoned.
--   execution_operation_requested: the operations' list, the latest asked first.
-- Locks: ALTER TABLE takes ACCESS EXCLUSIVE on cargo_ful.execution_operation while it checks its rows, CREATE INDEX
-- SHARE while it builds.

ALTER TABLE cargo_ful.execution_operation ADD COLUMN request jsonb
  CONSTRAINT execution_operation_request CHECK (jsonb_typeof(request) = 'object');

CREATE INDEX execution_operation_requested ON cargo_ful.execution_operation (tenant_id, requested_at DESC, operation_id DESC);

-- 000017's, with the request frozen too.
CREATE OR REPLACE FUNCTION cargo_ful.check_execution_operation_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'DELETE' OR OLD.state IN ('DONE','ABANDONED')
     OR (NEW.tenant_id, NEW.operation_id, NEW.kind, NEW.request_sha256, NEW.requested_by, NEW.requested_at, NEW.entered_at,
         NEW.consolidation_id, NEW.to_consolidation_id, NEW.booking_id, NEW.to_booking_id, NEW.request)
        IS DISTINCT FROM (OLD.tenant_id, OLD.operation_id, OLD.kind, OLD.request_sha256, OLD.requested_by, OLD.requested_at, OLD.entered_at,
         OLD.consolidation_id, OLD.to_consolidation_id, OLD.booking_id, OLD.to_booking_id, OLD.request)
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
