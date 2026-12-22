-- IDP-Cargo platform (V2.170) / PostgreSQL 16. Run only as the migrator role, never at service start. The carriers'
-- inbound messages (验收标准_阶段9_试点前.md 五 and 五之二): a connection per carrier and format with its own key; the
-- route from a connection's id to its tenant, which the receiving end reads before it knows the tenant; each message
-- received once per connection, with the outcome of each of its events. The raw message is an evidence file.

-- A connection: one carrier (an ORG party), one format, a 32-byte key for the messages' signatures. Kept: it is stopped,
-- never deleted; its key is replaced, never read back but by the receiving end.
CREATE TABLE cargo_platform.inbound_connection (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 connection_id text NOT NULL CHECK (connection_id ~ '^IC-[0-9a-f]{32}$'),
 name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 100),
 format text NOT NULL CHECK (format IN ('DCSA_TNT','AIR_STATUS')),
 carrier_party_id text NOT NULL CHECK (length(btrim(carrier_party_id)) BETWEEN 1 AND 128),
 active boolean NOT NULL,
 secret bytea NOT NULL CHECK (length(secret) = 32),
 secret_command text NOT NULL CHECK (length(btrim(secret_command)) BETWEEN 1 AND 200),
 revision bigint NOT NULL CHECK (revision >= 1),
 created_by text NOT NULL CHECK (length(btrim(created_by)) BETWEEN 1 AND 128),
 created_at timestamptz NOT NULL,
 changed_by text NOT NULL CHECK (length(btrim(changed_by)) BETWEEN 1 AND 128),
 changed_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, connection_id),
 UNIQUE (connection_id)
);

CREATE FUNCTION cargo_platform.check_inbound_connection() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.revision <> 1 OR NOT NEW.active OR NEW.changed_by <> NEW.created_by THEN
      RAISE EXCEPTION 'cargo_platform: a connection starts active at revision 1' USING ERRCODE = 'check_violation', CONSTRAINT = 'inbound_connection_starts';
    END IF;
    NEW.created_at := now();
    NEW.changed_at := NEW.created_at;
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE'
     AND (NEW.tenant_id, NEW.connection_id, NEW.name, NEW.format, NEW.carrier_party_id, NEW.created_by, NEW.created_at)
         IS NOT DISTINCT FROM (OLD.tenant_id, OLD.connection_id, OLD.name, OLD.format, OLD.carrier_party_id, OLD.created_by, OLD.created_at)
     AND NEW.revision = OLD.revision + 1
     AND (NEW.secret = OLD.secret) = (NEW.secret_command = OLD.secret_command) THEN
    NEW.changed_at := now();
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'cargo_platform: a connection changes its state or its key, one revision at a time, and is never deleted'
    USING ERRCODE = 'restrict_violation', CONSTRAINT = 'inbound_connection_kept';
END $fn$;
CREATE TRIGGER inbound_connection_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.inbound_connection
  FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_inbound_connection();

-- The route of a connection to its tenant: written with the connection, never changed. It has no row security: the
-- receiving end reads it before it knows the tenant, and it holds no tenant's data but the pair.
CREATE TABLE cargo_platform.inbound_route (
 connection_id text PRIMARY KEY,
 tenant_id text NOT NULL,
 FOREIGN KEY (tenant_id, connection_id) REFERENCES cargo_platform.inbound_connection (tenant_id, connection_id)
);
CREATE FUNCTION cargo_platform.check_inbound_route() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  RAISE EXCEPTION 'cargo_platform: a connection''s route is written once' USING ERRCODE = 'restrict_violation', CONSTRAINT = 'inbound_route_kept';
END $fn$;
CREATE TRIGGER inbound_route_checked BEFORE UPDATE OR DELETE ON cargo_platform.inbound_route
  FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_inbound_route();

-- A message, once per connection and message id, its raw body an evidence file; DONE when no event waits, TO_DO while
-- one does, DISMISSED by an operator with a reason. Kept.
CREATE TABLE cargo_platform.inbound_message (
 tenant_id text NOT NULL,
 connection_id text NOT NULL,
 message_id text NOT NULL CHECK (message_id ~ '^[!-~]{1,100}$'),
 sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 storage_id text NOT NULL CHECK (length(btrim(storage_id)) BETWEEN 1 AND 128),
 received_at timestamptz NOT NULL,
 events integer NOT NULL CHECK (events BETWEEN 0 AND 500),
 status text NOT NULL CHECK (status IN ('DONE','TO_DO','DISMISSED')),
 attempts integer NOT NULL CHECK (attempts BETWEEN 1 AND 1000),
 dismissed_by text CHECK (dismissed_by IS NULL OR length(btrim(dismissed_by)) BETWEEN 1 AND 128),
 replayed_by text CHECK (replayed_by IS NULL OR length(btrim(replayed_by)) BETWEEN 1 AND 128), -- who replayed it last (the review's L6)
 dismiss_reason text CHECK (dismiss_reason IS NULL OR length(btrim(dismiss_reason)) BETWEEN 1 AND 500),
 changed_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, connection_id, message_id),
 FOREIGN KEY (tenant_id, connection_id) REFERENCES cargo_platform.inbound_connection (tenant_id, connection_id),
 CONSTRAINT inbound_message_dismissal CHECK ((status = 'DISMISSED') = (dismissed_by IS NOT NULL AND dismiss_reason IS NOT NULL))
);
CREATE INDEX inbound_message_to_do ON cargo_platform.inbound_message (tenant_id, received_at) WHERE status = 'TO_DO';

-- An event of a message: what it said, and what became of it: APPLIED by a context's command (its target named),
-- RECORDED only (no command takes it), or TO_DO with the reason. An APPLIED or RECORDED event is final.
CREATE TABLE cargo_platform.inbound_event (
 tenant_id text NOT NULL,
 connection_id text NOT NULL,
 message_id text NOT NULL,
 event_no integer NOT NULL CHECK (event_no BETWEEN 1 AND 500),
 summary text NOT NULL CHECK (length(btrim(summary)) BETWEEN 1 AND 300),
 outcome text NOT NULL CHECK (outcome IN ('APPLIED','RECORDED','TO_DO')),
 target text CHECK (target IS NULL OR length(btrim(target)) BETWEEN 1 AND 200),
 reason text CHECK (reason IS NULL OR length(btrim(reason)) BETWEEN 1 AND 1000),
 changed_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, connection_id, message_id, event_no),
 FOREIGN KEY (tenant_id, connection_id, message_id) REFERENCES cargo_platform.inbound_message (tenant_id, connection_id, message_id),
 CONSTRAINT inbound_event_target CHECK ((outcome = 'APPLIED') = (target IS NOT NULL)),
 CONSTRAINT inbound_event_reason CHECK (outcome = 'APPLIED' OR reason IS NOT NULL)
);

CREATE FUNCTION cargo_platform.check_inbound_message() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'TO_DO' OR NEW.attempts <> 1 THEN
      RAISE EXCEPTION 'cargo_platform: a message is written waiting, at its first attempt' USING ERRCODE = 'check_violation', CONSTRAINT = 'inbound_message_starts';
    END IF;
    NEW.received_at := now();
    NEW.changed_at := NEW.received_at;
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE' AND OLD.status = 'TO_DO'
     AND (NEW.tenant_id, NEW.connection_id, NEW.message_id, NEW.sha256, NEW.storage_id, NEW.received_at, NEW.events)
         IS NOT DISTINCT FROM (OLD.tenant_id, OLD.connection_id, OLD.message_id, OLD.sha256, OLD.storage_id, OLD.received_at, OLD.events)
     AND NEW.attempts IN (OLD.attempts, OLD.attempts + 1) THEN
    -- DONE only with no event waiting; DISMISSED only with one
    IF NEW.status <> 'TO_DO' AND (NEW.status = 'DONE') = EXISTS (SELECT 1 FROM cargo_platform.inbound_event e WHERE e.tenant_id = NEW.tenant_id
         AND e.connection_id = NEW.connection_id AND e.message_id = NEW.message_id AND e.outcome = 'TO_DO') THEN
      RAISE EXCEPTION 'cargo_platform: a message is DONE when none of its events waits, DISMISSED while one does'
        USING ERRCODE = 'check_violation', CONSTRAINT = 'inbound_message_outcome';
    END IF;
    NEW.changed_at := now();
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'cargo_platform: a message changes only while it waits, and is never deleted'
    USING ERRCODE = 'restrict_violation', CONSTRAINT = 'inbound_message_kept';
END $fn$;
CREATE TRIGGER inbound_message_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.inbound_message
  FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_inbound_message();

CREATE FUNCTION cargo_platform.check_inbound_event() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'INSERT' THEN
    -- written waiting, with its message, in the message's own transaction, within its count (the review's M3)
    IF NEW.outcome <> 'TO_DO' OR NOT EXISTS (SELECT 1 FROM cargo_platform.inbound_message m WHERE m.tenant_id = NEW.tenant_id
         AND m.connection_id = NEW.connection_id AND m.message_id = NEW.message_id AND m.status = 'TO_DO' AND m.attempts = 1
         AND NEW.event_no <= m.events AND m.xmin = pg_current_xact_id()::xid) THEN
      RAISE EXCEPTION 'cargo_platform: an event is written waiting, with its message, within its count'
        USING ERRCODE = 'check_violation', CONSTRAINT = 'inbound_event_starts';
    END IF;
    NEW.changed_at := now();
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE' AND OLD.outcome = 'TO_DO'
     AND (NEW.tenant_id, NEW.connection_id, NEW.message_id, NEW.event_no, NEW.summary)
         IS NOT DISTINCT FROM (OLD.tenant_id, OLD.connection_id, OLD.message_id, OLD.event_no, OLD.summary)
     AND EXISTS (SELECT 1 FROM cargo_platform.inbound_message m WHERE m.tenant_id = NEW.tenant_id AND m.connection_id = NEW.connection_id
                 AND m.message_id = NEW.message_id AND m.status = 'TO_DO') THEN
    NEW.changed_at := now();
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'cargo_platform: an event changes only while it and its message wait, and is never deleted'
    USING ERRCODE = 'restrict_violation', CONSTRAINT = 'inbound_event_kept';
END $fn$;
CREATE TRIGGER inbound_event_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.inbound_event
  FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_inbound_event();

ALTER TABLE cargo_platform.inbound_connection ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.inbound_connection FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.inbound_connection USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
ALTER TABLE cargo_platform.inbound_message ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.inbound_message FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.inbound_message USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
ALTER TABLE cargo_platform.inbound_event ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.inbound_event FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.inbound_event USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));

-- The raw messages are evidence files of SEA (DCSA) and AIR (air status), in JSON.
ALTER TABLE cargo_platform.evidence_file DROP CONSTRAINT evidence_file_module_check;
ALTER TABLE cargo_platform.evidence_file ADD CONSTRAINT evidence_file_module_check CHECK (module IN ('BOOK','DOC','SEA','CUS','FIN','AIR'));
ALTER TABLE cargo_platform.evidence_file DROP CONSTRAINT evidence_file_media_type_check;
ALTER TABLE cargo_platform.evidence_file ADD CONSTRAINT evidence_file_media_type_check
  CHECK (media_type IN ('application/pdf','message/rfc822','image/png','image/jpeg','application/json'));
