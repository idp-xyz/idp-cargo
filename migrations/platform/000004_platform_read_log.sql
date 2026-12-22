-- IDP-Cargo platform (V2.168) / PostgreSQL 16. Run only as the migrator role, never at service start. The log of large
-- reads (验收标准_阶段9_试点前.md 三 3): a read that answered 100 items or more, who read it, which route, how many and
-- when (the database's time); no item itself. Kept three years, then purged with the personal data (V2.160).

CREATE TABLE cargo_platform.read_log (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 read_id text NOT NULL CHECK (read_id ~ '^RL-[0-9a-f]{32}$'),
 actor_id text NOT NULL CHECK (length(btrim(actor_id)) BETWEEN 1 AND 128),
 route text NOT NULL CHECK (length(btrim(route)) BETWEEN 1 AND 300),
 item_count integer NOT NULL CHECK (item_count > 0),
 read_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, read_id)
);
CREATE INDEX read_log_by_time ON cargo_platform.read_log (tenant_id, read_at);

CREATE FUNCTION cargo_platform.check_read_log() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'INSERT' THEN
    NEW.read_at := now();
    RETURN NEW;
  END IF;
  IF TG_OP = 'DELETE' AND OLD.read_at < now() - interval '3 years' THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'cargo_platform: the read log keeps its rows, three years' USING ERRCODE = 'restrict_violation', CONSTRAINT = 'read_log_kept';
END $fn$;
CREATE TRIGGER read_log_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.read_log FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_read_log();

ALTER TABLE cargo_platform.read_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.read_log FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.read_log USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));

-- The worker logs the read log's purge in the purge log as context PLATFORM (V2.168's review, M1).
ALTER TABLE cargo_platform.purge_run DROP CONSTRAINT purge_run_context_check;
ALTER TABLE cargo_platform.purge_run ADD CONSTRAINT purge_run_context_check CHECK (context IN ('COM','ORG','SEA','DOC','PLATFORM'));
