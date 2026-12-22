-- IDP-Cargo platform (V2.160) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The log of the three-year purge (验收标准_阶段8_费用余下与后台作业.md 八 2): one row per batch the worker purged, of a
-- tenant, a context and a kind, with how many rows and when; no personal data. Stamped on the database's clock and kept
-- as written.

CREATE TABLE cargo_platform.purge_run (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 run_id uuid NOT NULL DEFAULT gen_random_uuid(),
 context text NOT NULL CHECK (context IN ('COM','ORG','SEA','DOC')),
 kind text NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_]{0,63}$'),
 rows integer NOT NULL CHECK (rows > 0),
 at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, run_id)
);
CREATE INDEX purge_run_by_time ON cargo_platform.purge_run (tenant_id, at);

CREATE FUNCTION cargo_platform.check_purge_run() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP <> 'INSERT' THEN
    RAISE EXCEPTION 'cargo_platform: the purge log keeps its rows as written' USING ERRCODE = 'restrict_violation', CONSTRAINT = 'purge_run_kept';
  END IF;
  NEW.at := now();
  RETURN NEW;
END $fn$;
CREATE TRIGGER purge_run_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.purge_run FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_purge_run();

ALTER TABLE cargo_platform.purge_run ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.purge_run FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.purge_run USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
