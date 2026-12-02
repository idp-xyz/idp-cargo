-- IDP-Cargo FUL, stage 4 (V2.114) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- One-step operations (the owner's acceptance criteria in 验收标准_阶段4_执行中的异常.md, "做法", 2026-12-02): the platform
-- runs an operation that spans modules (attach a house, move it to another consolidation, follow a booking change) in a
-- fixed order of steps, each committed in its own module under the person's identity; FUL keeps the record, as ORG keeps
-- an onboarding's. The record is the request (its id, kind, SHA-256, who asked and when, the consolidations, booking and
-- shipments it acts on), its steps planned, and of each step the command the platform issued (id and payload, resent
-- unchanged to finish it), who it was issued for, and the module's refusal. Nothing is rolled back: a refused step stops
-- the operation, which is finished by sending the same request again or abandoned by whoever asked for it, with a reason.
--   execution_operation: the operation; only its state, its abandonment, revision and updated_at change, and a DONE or
--     ABANDONED operation never changes again.
--   execution_operation_shipment: the shipments it acts on, written with it; immutable.
--   execution_operation_step: its steps, planned with it; a step goes PLANNED -> ISSUED -> DONE or REFUSED, a REFUSED one
--     is ISSUED again as its next attempt with another command id, a DONE one never changes, and a step is ISSUED only
--     when every step before it is DONE.
--   At commit an operation's state is its steps': DONE when every step is, STOPPED when one is REFUSED, RUNNING otherwise;
--   ABANDONED when not every step is DONE.
--   An operation is abandoned only while no runner holds it: the platform's runner holds the session advisory lock
--   cargo_ful.operation_run_key(tenant_id, operation_id) while it runs the operation.
-- Locks: new tables only; CREATE TABLE and CREATE TRIGGER on them lock nothing else.

CREATE TABLE cargo_ful.execution_operation (
 tenant_id text NOT NULL,
 operation_id text NOT NULL CHECK (length(btrim(operation_id)) BETWEEN 1 AND 128),
 kind text NOT NULL CHECK (kind IN ('ATTACH','CHANGE_CONSOLIDATION','BOOKING_CHANGE')),
 request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
 requested_by text NOT NULL CHECK (length(btrim(requested_by)) BETWEEN 1 AND 128),
 requested_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 consolidation_id text CHECK (length(btrim(consolidation_id)) BETWEEN 1 AND 128),
 to_consolidation_id text CHECK (length(btrim(to_consolidation_id)) BETWEEN 1 AND 128),
 booking_id text CHECK (length(btrim(booking_id)) BETWEEN 1 AND 128),
 state text NOT NULL CHECK (state IN ('RUNNING','STOPPED','DONE','ABANDONED')),
 abandoned_by text,
 abandon_reason text CHECK (length(btrim(abandon_reason)) BETWEEN 1 AND 500),
 abandoned_at timestamptz,
 abandon_entered_at timestamptz,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, operation_id),
 CONSTRAINT execution_operation_subject CHECK ((kind = 'CHANGE_CONSOLIDATION') = (to_consolidation_id IS NOT NULL)
   AND (kind = 'BOOKING_CHANGE') = (booking_id IS NOT NULL) AND (consolidation_id IS NOT NULL OR booking_id IS NOT NULL)
   AND (kind <> 'CHANGE_CONSOLIDATION' OR (consolidation_id IS NOT NULL AND to_consolidation_id <> consolidation_id))),
 CONSTRAINT execution_operation_abandoned CHECK ((state = 'ABANDONED') = (abandoned_by IS NOT NULL)
   AND (abandoned_by IS NULL) = (abandon_reason IS NULL) AND (abandoned_by IS NULL) = (abandoned_at IS NULL)
   AND (abandoned_by IS NULL) = (abandon_entered_at IS NULL) AND abandoned_by IS NOT DISTINCT FROM (CASE WHEN abandoned_by IS NULL THEN NULL ELSE requested_by END)
   AND (abandoned_at IS NULL OR abandoned_at >= requested_at))
);

CREATE TABLE cargo_ful.execution_operation_shipment (
 tenant_id text NOT NULL,
 operation_id text NOT NULL,
 shipment_id text NOT NULL CHECK (length(btrim(shipment_id)) BETWEEN 1 AND 128),
 PRIMARY KEY (tenant_id, operation_id, shipment_id),
 FOREIGN KEY (tenant_id, operation_id) REFERENCES cargo_ful.execution_operation (tenant_id, operation_id)
);

CREATE TABLE cargo_ful.execution_operation_step (
 tenant_id text NOT NULL,
 operation_id text NOT NULL,
 step_no integer NOT NULL CHECK (step_no BETWEEN 1 AND 200),
 module text NOT NULL CHECK (module IN ('PHY','FUL','AIR','SEA','BOOK')),
 command text NOT NULL CHECK (length(btrim(command)) BETWEEN 1 AND 128),
 subject text NOT NULL CHECK (length(btrim(subject)) BETWEEN 1 AND 128),
 state text NOT NULL CHECK (state IN ('PLANNED','ISSUED','DONE','REFUSED')),
 attempt integer NOT NULL CHECK (attempt >= 0),
 command_id text CHECK (length(btrim(command_id)) BETWEEN 1 AND 128),
 payload jsonb,
 issued_by text CHECK (length(btrim(issued_by)) BETWEEN 1 AND 128),
 issued_at timestamptz,
 refusal text CHECK (length(btrim(refusal)) BETWEEN 1 AND 500),
 changed_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, operation_id, step_no),
 FOREIGN KEY (tenant_id, operation_id) REFERENCES cargo_ful.execution_operation (tenant_id, operation_id),
 CONSTRAINT execution_operation_step_fields CHECK ((state = 'PLANNED') = (attempt = 0) AND (attempt = 0) = (command_id IS NULL)
   AND (command_id IS NULL) = (payload IS NULL) AND (command_id IS NULL) = (issued_by IS NULL) AND (command_id IS NULL) = (issued_at IS NULL)
   AND (state = 'REFUSED') = (refusal IS NOT NULL) AND (payload IS NULL OR jsonb_typeof(payload) = 'object')),
 CONSTRAINT execution_operation_step_command_once UNIQUE (tenant_id, operation_id, command_id)
);

CREATE TRIGGER execution_operation_shipment_immutable BEFORE UPDATE OR DELETE ON cargo_ful.execution_operation_shipment
  FOR EACH ROW EXECUTE FUNCTION cargo_ful.reject_row_change();

-- The key of the advisory lock a runner holds while it runs an operation (the platform's runner takes it by this
-- function): the tenant's length before it, so that no tenant and operation make another pair's text.
CREATE FUNCTION cargo_ful.operation_run_key(p_tenant text, p_operation text) RETURNS bigint LANGUAGE sql IMMUTABLE AS $fn$
  SELECT hashtextextended(length(p_tenant)::text || ':' || p_tenant || p_operation, 0)
$fn$;

-- The shipments an operation acts on are written with it, by the transaction that inserts it (its first revision).
CREATE FUNCTION cargo_ful.check_execution_operation_shipment() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM 1 FROM cargo_ful.execution_operation o WHERE o.tenant_id = NEW.tenant_id AND o.operation_id = NEW.operation_id FOR UPDATE;
  IF NOT EXISTS (SELECT 1 FROM cargo_ful.execution_operation o WHERE o.tenant_id = NEW.tenant_id AND o.operation_id = NEW.operation_id
       AND o.revision = 1 AND o.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_ful: the shipments of one-step operation %/% are written with it', NEW.tenant_id, NEW.operation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'execution_operation_shipment_with_operation';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER execution_operation_shipment_with_operation BEFORE INSERT ON cargo_ful.execution_operation_shipment
  FOR EACH ROW EXECUTE FUNCTION cargo_ful.check_execution_operation_shipment();

-- An operation is never deleted; only its state, its abandonment, its revision (by one) and updated_at change, and a DONE
-- or ABANDONED operation never changes again. It is abandoned only while no runner holds it (the advisory lock of
-- operation_run_key, which this transaction takes until it ends).
CREATE FUNCTION cargo_ful.check_execution_operation_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'DELETE' OR OLD.state IN ('DONE','ABANDONED')
     OR (NEW.tenant_id, NEW.operation_id, NEW.kind, NEW.request_sha256, NEW.requested_by, NEW.requested_at, NEW.entered_at,
         NEW.consolidation_id, NEW.to_consolidation_id, NEW.booking_id)
        IS DISTINCT FROM (OLD.tenant_id, OLD.operation_id, OLD.kind, OLD.request_sha256, OLD.requested_by, OLD.requested_at, OLD.entered_at,
         OLD.consolidation_id, OLD.to_consolidation_id, OLD.booking_id)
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
CREATE TRIGGER execution_operation_frozen BEFORE UPDATE OR DELETE ON cargo_ful.execution_operation
  FOR EACH ROW EXECUTE FUNCTION cargo_ful.check_execution_operation_change();

-- A step is planned with its operation, by the transaction that inserts the operation (its first revision); it is never deleted and keeps its
-- module, command and subject; it goes PLANNED -> ISSUED (attempt 1), ISSUED -> DONE or REFUSED (the same attempt and
-- command), REFUSED -> ISSUED (the next attempt, another command id); it is ISSUED only when every step before it is
-- DONE, and changes only while its operation is RUNNING or STOPPED, whose row is locked first.
CREATE FUNCTION cargo_ful.check_execution_operation_step() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  op cargo_ful.execution_operation;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_ful: steps of one-step operations are never deleted' USING ERRCODE = 'check_violation',
      CONSTRAINT = 'execution_operation_step_change';
  END IF;
  SELECT * INTO op FROM cargo_ful.execution_operation o WHERE o.tenant_id = NEW.tenant_id AND o.operation_id = NEW.operation_id FOR UPDATE;
  IF TG_OP = 'INSERT' THEN
    IF NEW.state <> 'PLANNED' OR op.revision <> 1 OR NOT EXISTS (SELECT 1 FROM cargo_ful.execution_operation o WHERE o.tenant_id = NEW.tenant_id
         AND o.operation_id = NEW.operation_id AND o.xmin = pg_current_xact_id()::xid) THEN
      RAISE EXCEPTION 'cargo_ful: step %/%/% is planned with its operation', NEW.tenant_id, NEW.operation_id, NEW.step_no
        USING ERRCODE = 'check_violation', CONSTRAINT = 'execution_operation_step_change';
    END IF;
    RETURN NEW;
  END IF;
  IF op.state IN ('DONE','ABANDONED')
     OR (NEW.tenant_id, NEW.operation_id, NEW.step_no, NEW.module, NEW.command, NEW.subject)
        IS DISTINCT FROM (OLD.tenant_id, OLD.operation_id, OLD.step_no, OLD.module, OLD.command, OLD.subject)
     OR NOT ((OLD.state = 'PLANNED' AND NEW.state = 'ISSUED' AND NEW.attempt = 1)
          OR (OLD.state = 'ISSUED' AND NEW.state IN ('DONE','REFUSED') AND NEW.attempt = OLD.attempt
              AND (NEW.command_id, NEW.payload, NEW.issued_by, NEW.issued_at) IS NOT DISTINCT FROM (OLD.command_id, OLD.payload, OLD.issued_by, OLD.issued_at))
          OR (OLD.state = 'REFUSED' AND NEW.state = 'ISSUED' AND NEW.attempt = OLD.attempt + 1 AND NEW.command_id <> OLD.command_id))
     OR NEW.changed_at < OLD.changed_at THEN
    RAISE EXCEPTION 'cargo_ful: step %/%/% cannot go from % to % here', NEW.tenant_id, NEW.operation_id, NEW.step_no, OLD.state, NEW.state
      USING ERRCODE = 'check_violation', CONSTRAINT = 'execution_operation_step_change';
  END IF;
  IF NEW.state = 'ISSUED' AND EXISTS (SELECT 1 FROM cargo_ful.execution_operation_step s WHERE s.tenant_id = NEW.tenant_id
       AND s.operation_id = NEW.operation_id AND s.step_no < NEW.step_no AND s.state <> 'DONE') THEN
    RAISE EXCEPTION 'cargo_ful: step %/%/% is issued before a step before it is done', NEW.tenant_id, NEW.operation_id, NEW.step_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'execution_operation_step_order';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER execution_operation_step_rules BEFORE INSERT OR UPDATE OR DELETE ON cargo_ful.execution_operation_step
  FOR EACH ROW EXECUTE FUNCTION cargo_ful.check_execution_operation_step();

-- At commit an operation has steps, numbered from 1 without a gap, and its state is theirs: DONE when every step is DONE,
-- STOPPED when one is REFUSED, RUNNING otherwise; ABANDONED when not every step is DONE.
CREATE FUNCTION cargo_ful.check_execution_operation_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  op cargo_ful.execution_operation;
  n integer;
  top integer;
  done integer;
  refused integer;
BEGIN
  SELECT * INTO op FROM cargo_ful.execution_operation o WHERE o.tenant_id = NEW.tenant_id AND o.operation_id = NEW.operation_id;
  SELECT count(*), coalesce(max(step_no), 0), count(*) FILTER (WHERE state = 'DONE'), count(*) FILTER (WHERE state = 'REFUSED')
    INTO n, top, done, refused FROM cargo_ful.execution_operation_step s WHERE s.tenant_id = op.tenant_id AND s.operation_id = op.operation_id;
  IF n = 0 OR top <> n
     OR (op.state = 'DONE') <> (done = n)
     OR (op.state = 'ABANDONED' AND done = n)
     OR (op.state = 'STOPPED') <> (refused > 0 AND op.state <> 'ABANDONED' AND done < n)
     OR (op.state = 'RUNNING' AND (refused > 0 OR done = n)) THEN
    RAISE EXCEPTION 'cargo_ful: one-step operation %/% is % with % of % steps done and % refused', op.tenant_id, op.operation_id, op.state, done, n, refused
      USING ERRCODE = 'check_violation', CONSTRAINT = 'execution_operation_state_matches_steps';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER execution_operation_state_matches_steps AFTER INSERT OR UPDATE ON cargo_ful.execution_operation
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_ful.check_execution_operation_at_commit();
CREATE CONSTRAINT TRIGGER execution_operation_step_state_matches AFTER INSERT OR UPDATE ON cargo_ful.execution_operation_step
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_ful.check_execution_operation_at_commit();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['execution_operation','execution_operation_shipment','execution_operation_step'] LOOP
    EXECUTE format('ALTER TABLE cargo_ful.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_ful.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_ful.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
