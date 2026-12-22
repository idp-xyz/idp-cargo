-- IDP-Cargo platform (V2.158) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The events the worker's subscribers handled (验收标准_阶段8_费用余下与后台作业.md 六; the owner's thirty-ninth
-- decision 10; corrected after the review, 六之二): one row per tenant, subscriber and event, DONE or FAILED, with the
-- event's subject (its subject_id, from which the worker rebuilds the event to try it again), the attempts made and the
-- last error.
--   * a DONE row stays as it is: an event a subscriber handled is not handled again;
--   * a FAILED row is tried again (the worker's schedule, backing off): its attempts grow by one each time, its times
--     move forward, and it becomes DONE or stays FAILED with the newer error;
--   * the event's identity and subject never change, and rows are never deleted.
-- The tables of the contexts are not touched.

CREATE SCHEMA IF NOT EXISTS cargo_platform;

CREATE TABLE cargo_platform.inbox (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 subscriber text NOT NULL CHECK (subscriber ~ '^[a-z][a-z0-9.-]{0,63}$'),
 event_id text NOT NULL CHECK (length(event_id) BETWEEN 1 AND 128),
 source text NOT NULL CHECK (length(source) BETWEEN 1 AND 128),
 event_type text NOT NULL CHECK (length(event_type) BETWEEN 1 AND 128),
 subject_id text NOT NULL CHECK (length(subject_id) <= 256),
 status text NOT NULL CHECK (status IN ('DONE','FAILED')),
 attempts integer NOT NULL CHECK (attempts > 0),
 last_error text CHECK (length(last_error) BETWEEN 1 AND 1000),
 first_at timestamptz NOT NULL,
 last_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, subscriber, event_id),
 CONSTRAINT inbox_error CHECK ((status = 'FAILED') = (last_error IS NOT NULL) AND last_at >= first_at)
);
CREATE INDEX inbox_failed ON cargo_platform.inbox (tenant_id, last_at) WHERE status = 'FAILED';

CREATE FUNCTION cargo_platform.check_inbox() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_platform: the inbox keeps its rows' USING ERRCODE = 'restrict_violation', CONSTRAINT = 'inbox_kept';
  END IF;
  IF (NEW.tenant_id, NEW.subscriber, NEW.event_id, NEW.source, NEW.event_type, NEW.subject_id, NEW.first_at)
       IS DISTINCT FROM (OLD.tenant_id, OLD.subscriber, OLD.event_id, OLD.source, OLD.event_type, OLD.subject_id, OLD.first_at)
     OR OLD.status = 'DONE' OR NEW.attempts <> OLD.attempts + 1 OR NEW.last_at < OLD.last_at THEN
    RAISE EXCEPTION 'cargo_platform: the inbox row of % for event % is tried again only while FAILED, its attempts by one',
      OLD.subscriber, OLD.event_id USING ERRCODE = 'check_violation', CONSTRAINT = 'inbox_change';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER inbox_checked BEFORE UPDATE OR DELETE ON cargo_platform.inbox FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_inbox();

ALTER TABLE cargo_platform.inbox ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.inbox FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.inbox USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
