-- IDP-Cargo EVT V0.2 (V2.144) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Exception cases (验收标准_阶段6_跟踪与里程碑.md 五 1, 六 V2.144, 九): a case is opened for one occurrence the platform
-- found (its trigger key), and its life is a sequence of events, which are only added:
--   * a case's id is derived from its tenant and trigger key, and a key has one case;
--   * its first event is OPENED, with its severity and no assignee, written with it; only the first;
--   * events are numbered from 1 without gaps; nothing follows RESOLVED or CANCELLED; an event is not dated before the
--     event before it, nor more than a day after it was recorded (the module's record window is the finer rule);
--   * TAKEN: the actor takes it for themselves, does not hold it already, and states why when another holds it;
--     ASSIGNED: to another than who holds it, with the reason; NOTED, RESOLVED and CANCELLED state their text and assign
--     no one; SEVERITY_RAISED raises the severity; only OPENED and SEVERITY_RAISED state a severity.
-- The domain holds the same rules (internal/contexts/evt/internal/domain/cases.go); a test feeds both the same events.

-- Text is something other than white space, as the domain reads white space (Go's unicode.IsSpace), whatever the
-- database's locale.
-- (a SQL-standard body, parsed once here: no session setting changes how it reads)
CREATE FUNCTION cargo_evt.has_text(t text) RETURNS boolean LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
  RETURN t ~ '[^\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]';

CREATE TABLE cargo_evt.exception_case (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 case_id text NOT NULL,
 trigger_key text NOT NULL CHECK (length(btrim(trigger_key)) BETWEEN 1 AND 400),
 kind text NOT NULL CHECK (kind IN ('OFFLOAD','CAPACITY_CHANGE','EVIDENCE_CONFLICT')),
 role text NOT NULL CHECK (cargo_evt.has_text(role) AND length(role) <= 64),
 subject_kind text NOT NULL CHECK (subject_kind IN ('SHIPMENT','CONSOLIDATION')),
 subject_id text NOT NULL CHECK (length(btrim(subject_id)) BETWEEN 1 AND 64),
 consolidation_id text CHECK (length(btrim(consolidation_id)) BETWEEN 1 AND 64),
 shipments text[] NOT NULL DEFAULT '{}' CONSTRAINT exception_case_shipments CHECK (array_position(shipments, NULL) IS NULL),
 why text NOT NULL CHECK (cargo_evt.has_text(why) AND length(why) <= 1000),
 where_to text NOT NULL CHECK (cargo_evt.has_text(where_to) AND length(where_to) <= 200),
 since timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id),
 CONSTRAINT exception_case_once UNIQUE (tenant_id, trigger_key),
 CONSTRAINT exception_case_id CHECK (case_id = 'EC-' || upper(substr(encode(sha256(convert_to(tenant_id || chr(31) || trigger_key, 'UTF8')), 'hex'), 1, 16)))
);
CREATE INDEX exception_case_of_consolidation ON cargo_evt.exception_case (tenant_id, consolidation_id) WHERE consolidation_id IS NOT NULL;
CREATE INDEX exception_case_of_subject ON cargo_evt.exception_case (tenant_id, subject_kind, subject_id);

CREATE TABLE cargo_evt.case_event (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 event_no integer NOT NULL CHECK (event_no >= 1),
 kind text NOT NULL CHECK (kind IN ('OPENED','TAKEN','ASSIGNED','NOTED','SEVERITY_RAISED','RESOLVED','CANCELLED')),
 actor text NOT NULL CONSTRAINT case_event_actor CHECK (cargo_evt.has_text(actor) AND length(actor) <= 128),
 assignee text CONSTRAINT case_event_assignee CHECK (cargo_evt.has_text(assignee) AND length(assignee) <= 128),
 severity text CHECK (severity IN ('LOW','MEDIUM','HIGH')),
 reason text CONSTRAINT case_event_reason CHECK (cargo_evt.has_text(reason) AND length(reason) <= 1000),
 at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, event_no),
 CONSTRAINT case_event_of FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_evt.exception_case (tenant_id, case_id),
 -- a coarse guard: the module's record window (default five minutes of skew, configurable) is the finer rule
 CONSTRAINT case_event_not_ahead CHECK (at <= entered_at + interval '1 day'),
 CONSTRAINT case_event_severity CHECK ((severity IS NOT NULL) = (kind IN ('OPENED','SEVERITY_RAISED')))
);

-- A command on a case is answered again, when sent again, with the case and its revision after it.
ALTER TABLE cargo_evt.command_receipt ADD COLUMN result_revision integer;
ALTER TABLE cargo_evt.command_receipt DROP CONSTRAINT command_receipt_result_type_check;
ALTER TABLE cargo_evt.command_receipt ADD CONSTRAINT command_receipt_result CHECK (
  (result_type = 'Evidence' AND result_revision IS NULL) OR (result_type = 'Case' AND result_revision IS NOT NULL AND result_revision >= 2));

CREATE TRIGGER exception_case_immutable BEFORE UPDATE OR DELETE ON cargo_evt.exception_case FOR EACH ROW EXECUTE FUNCTION cargo_evt.refuse_change();
CREATE TRIGGER case_event_immutable BEFORE UPDATE OR DELETE ON cargo_evt.case_event FOR EACH ROW EXECUTE FUNCTION cargo_evt.refuse_change();

-- An event follows the case's events (see the head of this file), the events before its number: two writers of the same
-- number are judged on the same events and meet at the primary key; a number that follows one not yet committed finds
-- no event before it.
CREATE FUNCTION cargo_evt.check_case_event() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  prev cargo_evt.case_event;
  holder text;
  rank_now integer;
  ranks constant jsonb := '{"LOW":1,"MEDIUM":2,"HIGH":3}';
  why text;
  con text;
BEGIN
  IF NEW.event_no = 1 THEN
    IF NEW.kind <> 'OPENED' OR NEW.assignee IS NOT NULL THEN
      RAISE EXCEPTION 'cargo_evt: case %/% is opened first, with its severity', NEW.tenant_id, NEW.case_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_first';
    END IF;
    RETURN NEW;
  END IF;
  SELECT * INTO prev FROM cargo_evt.case_event WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND event_no = NEW.event_no - 1;
  IF prev.event_no IS NULL THEN
    RAISE EXCEPTION 'cargo_evt: event % of case %/% follows no event %', NEW.event_no, NEW.tenant_id, NEW.case_id, NEW.event_no - 1
      USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_sequence';
  END IF;
  IF prev.kind IN ('RESOLVED','CANCELLED') THEN
    RAISE EXCEPTION 'cargo_evt: case %/% is %', NEW.tenant_id, NEW.case_id, lower(prev.kind)
      USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_closed';
  END IF;
  IF NEW.at < prev.at THEN
    RAISE EXCEPTION 'cargo_evt: event % of case %/% is dated before the event before it', NEW.event_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_time';
  END IF;
  SELECT e.assignee INTO holder FROM cargo_evt.case_event e
   WHERE e.tenant_id = NEW.tenant_id AND e.case_id = NEW.case_id AND e.event_no < NEW.event_no AND e.kind IN ('TAKEN','ASSIGNED') ORDER BY e.event_no DESC LIMIT 1;
  SELECT (ranks ->> e.severity)::integer INTO rank_now FROM cargo_evt.case_event e
   WHERE e.tenant_id = NEW.tenant_id AND e.case_id = NEW.case_id AND e.event_no < NEW.event_no AND e.kind IN ('OPENED','SEVERITY_RAISED') ORDER BY e.event_no DESC LIMIT 1;
  CASE NEW.kind
    WHEN 'OPENED' THEN
      why := 'a case is opened once, first'; con := 'case_event_first';
    WHEN 'TAKEN' THEN
      IF NEW.assignee IS DISTINCT FROM NEW.actor OR NEW.assignee IS NOT DISTINCT FROM holder OR (holder IS NOT NULL AND NEW.reason IS NULL) THEN
        why := 'a person takes a case for themselves, not held by them, stating why when another holds it'; con := 'case_event_take';
      END IF;
    WHEN 'ASSIGNED' THEN
      IF NEW.assignee IS NULL OR NEW.assignee IS NOT DISTINCT FROM holder OR NEW.reason IS NULL THEN
        why := 'a case is assigned to another than who holds it, with the reason'; con := 'case_event_assign';
      END IF;
    WHEN 'SEVERITY_RAISED' THEN
      IF (ranks ->> NEW.severity)::integer <= coalesce(rank_now, 0) OR NEW.assignee IS NOT NULL THEN
        why := 'a severity is only raised'; con := 'case_event_raise';
      END IF;
    ELSE -- NOTED, RESOLVED, CANCELLED
      IF NEW.reason IS NULL OR NEW.assignee IS NOT NULL THEN
        why := 'it states its text and assigns no one'; con := 'case_event_text';
      END IF;
  END CASE;
  IF con IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_evt: event % (%) of case %/%: %', NEW.event_no, NEW.kind, NEW.tenant_id, NEW.case_id, why
      USING ERRCODE = 'check_violation', CONSTRAINT = con;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER case_event_follows BEFORE INSERT ON cargo_evt.case_event FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_case_event();

-- At commit: a case has its first event, written with it.
CREATE FUNCTION cargo_evt.check_case_opened() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_evt.case_event e WHERE e.tenant_id = NEW.tenant_id AND e.case_id = NEW.case_id AND e.event_no = 1) THEN
    RAISE EXCEPTION 'cargo_evt: case %/% is written with its opening', NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'exception_case_opened';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER exception_case_opened AFTER INSERT ON cargo_evt.exception_case DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_case_opened();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['exception_case','case_event'] LOOP
    EXECUTE format('ALTER TABLE cargo_evt.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_evt.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_evt.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
