-- IDP-Cargo platform (V2.172) / PostgreSQL 16. Run only as the migrator role, never at service start. Personal data
-- requests (验收标准_阶段10_收尾余项.md 二 1): a person's request to read, correct or delete what the tenant keeps of them,
-- handled by its privacy staff. A request keeps where the contexts keep the person (the hits), never the values looked
-- for nor those found; its events say what was done and when. Kept three years after it is closed, then purged. A hit
-- names a contact by its key, not its id (五之一 修正一); incomplete names the contexts that had more places than they
-- list (1000 each).

CREATE TABLE cargo_platform.personal_data_request (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 request_id text NOT NULL CHECK (request_id ~ '^PDR-[0-9a-f]{32}$'),
 kind text NOT NULL CHECK (kind IN ('ACCESS','CORRECTION','DELETION')),
 requester_reference text NOT NULL CHECK (length(btrim(requester_reference)) BETWEEN 1 AND 100),
 looked_for text[] NOT NULL CHECK (cardinality(looked_for) BETWEEN 1 AND 3 AND looked_for <@ ARRAY['name','phone','email']),
 hits jsonb NOT NULL CHECK (jsonb_typeof(hits) = 'array'),
 incomplete text[] NOT NULL DEFAULT '{}' CHECK (incomplete <@ ARRAY['ORG','COM','SEA','DOC']),
 status text NOT NULL CHECK (status IN ('OPEN','ANSWERED','CLOSED')),
 opened_by text NOT NULL CHECK (length(btrim(opened_by)) BETWEEN 1 AND 128),
 opened_at timestamptz NOT NULL,
 closed_by text CHECK (closed_by IS NULL OR length(btrim(closed_by)) BETWEEN 1 AND 128),
 closed_at timestamptz,
 outcome text CHECK (outcome IS NULL OR length(btrim(outcome)) BETWEEN 1 AND 500),
 PRIMARY KEY (tenant_id, request_id),
 CONSTRAINT personal_data_request_closed CHECK ((status = 'CLOSED') = (closed_by IS NOT NULL AND closed_at IS NOT NULL AND outcome IS NOT NULL))
);
CREATE INDEX personal_data_request_open ON cargo_platform.personal_data_request (tenant_id, opened_at) WHERE status <> 'CLOSED';

CREATE TABLE cargo_platform.personal_data_request_event (
 tenant_id text NOT NULL,
 request_id text NOT NULL,
 event_no integer NOT NULL CHECK (event_no >= 1),
 kind text NOT NULL CHECK (kind IN ('OPENED','COPIED','NOTED','CLOSED')),
 actor_id text NOT NULL CHECK (length(btrim(actor_id)) BETWEEN 1 AND 128),
 note text CHECK (note IS NULL OR length(btrim(note)) BETWEEN 1 AND 500),
 at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, request_id, event_no),
 FOREIGN KEY (tenant_id, request_id) REFERENCES cargo_platform.personal_data_request (tenant_id, request_id) ON DELETE CASCADE
);

CREATE FUNCTION cargo_platform.check_personal_data_request() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'OPEN' THEN
      RAISE EXCEPTION 'cargo_platform: a request is opened' USING ERRCODE = 'check_violation', CONSTRAINT = 'personal_data_request_opens';
    END IF;
    NEW.opened_at := now();
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE'
     AND (NEW.tenant_id, NEW.request_id, NEW.kind, NEW.requester_reference, NEW.looked_for, NEW.hits, NEW.incomplete, NEW.opened_by, NEW.opened_at)
         IS NOT DISTINCT FROM (OLD.tenant_id, OLD.request_id, OLD.kind, OLD.requester_reference, OLD.looked_for, OLD.hits, OLD.incomplete, OLD.opened_by, OLD.opened_at)
     AND ((OLD.status = 'OPEN' AND NEW.status = 'ANSWERED') OR (OLD.status IN ('OPEN','ANSWERED') AND NEW.status = 'CLOSED')) THEN
    IF NEW.status = 'CLOSED' THEN
      NEW.closed_at := now();
    END IF;
    RETURN NEW;
  END IF;
  IF TG_OP = 'DELETE' AND OLD.status = 'CLOSED' AND OLD.closed_at < now() - interval '3 years' THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'cargo_platform: a request goes OPEN, ANSWERED, CLOSED, keeps what it found, and is kept three years after it is closed'
    USING ERRCODE = 'restrict_violation', CONSTRAINT = 'personal_data_request_kept';
END $fn$;
CREATE TRIGGER personal_data_request_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.personal_data_request
  FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_personal_data_request();

-- An event is only added, numbered after the last, stamped by the database; it goes with its request. Once the request is
-- closed, only its one CLOSED event is added (the review's L1).
CREATE FUNCTION cargo_platform.check_personal_data_request_event() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.event_no <> 1 + coalesce((SELECT max(e.event_no) FROM cargo_platform.personal_data_request_event e
         WHERE e.tenant_id = NEW.tenant_id AND e.request_id = NEW.request_id), 0) THEN
      RAISE EXCEPTION 'cargo_platform: a request''s events are numbered without gaps' USING ERRCODE = 'check_violation', CONSTRAINT = 'personal_data_request_event_numbered';
    END IF;
    IF (SELECT r.status FROM cargo_platform.personal_data_request r WHERE r.tenant_id = NEW.tenant_id AND r.request_id = NEW.request_id) = 'CLOSED'
       AND (NEW.kind <> 'CLOSED' OR EXISTS (SELECT 1 FROM cargo_platform.personal_data_request_event e
         WHERE e.tenant_id = NEW.tenant_id AND e.request_id = NEW.request_id AND e.kind = 'CLOSED')) THEN
      RAISE EXCEPTION 'cargo_platform: nothing is added to a closed request but its closing' USING ERRCODE = 'check_violation', CONSTRAINT = 'personal_data_request_event_closed';
    END IF;
    NEW.at := now();
    RETURN NEW;
  END IF;
  IF TG_OP = 'DELETE' AND NOT EXISTS (SELECT 1 FROM cargo_platform.personal_data_request r WHERE r.tenant_id = OLD.tenant_id AND r.request_id = OLD.request_id) THEN
    RETURN OLD; -- with its request, purged after three years
  END IF;
  RAISE EXCEPTION 'cargo_platform: a request''s events are only added' USING ERRCODE = 'restrict_violation', CONSTRAINT = 'personal_data_request_event_kept';
END $fn$;
CREATE TRIGGER personal_data_request_event_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.personal_data_request_event
  FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_personal_data_request_event();

ALTER TABLE cargo_platform.personal_data_request ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.personal_data_request FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.personal_data_request USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
ALTER TABLE cargo_platform.personal_data_request_event ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.personal_data_request_event FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.personal_data_request_event USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
