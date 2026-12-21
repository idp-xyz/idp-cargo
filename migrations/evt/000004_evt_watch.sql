-- IDP-Cargo EVT V2.146 / PostgreSQL 16. Run only as the migrator role, never at service start. The worker's record of
-- what it refreshed the exception cases for (stage 6; 验收标准_阶段6_跟踪与里程碑.md 六 V2.145 2): a module's event is
-- refreshed once; the subjects events named are checked on the worker's schedule until they are done. 000001 through
-- 000003 are unchanged.
--
-- Added, each insert-only:
--   check_tenant: the tenants an event was refreshed for, which the worker's schedule lists across tenants. It holds the
--     tenant's id and when it was first seen, nothing else: every tenant reads it (as the worker already reads Bento's
--     outbox across tenants); a tenant writes only its own row.
--   event_refreshed: a module's event (its Bento event id) refreshed for one of its subjects, at the worker's time; row
--     security by tenant.
--   subject_done: a subject found done at a time (every step of its view achieved or not applicable, no case open); a
--     later event refreshed for it watches it again; row security by tenant.

CREATE TABLE cargo_evt.check_tenant (
 tenant_id text PRIMARY KEY CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 first_seen_at timestamptz NOT NULL
);

CREATE TABLE cargo_evt.event_refreshed (
 tenant_id text NOT NULL REFERENCES cargo_evt.check_tenant (tenant_id),
 event_id text NOT NULL CHECK (length(btrim(event_id)) BETWEEN 1 AND 128),
 subject_kind text NOT NULL CHECK (subject_kind IN ('SHIPMENT','CONSOLIDATION')),
 subject_id text NOT NULL CHECK (length(btrim(subject_id)) BETWEEN 1 AND 64),
 source text NOT NULL CHECK (length(btrim(source)) BETWEEN 1 AND 64),
 event_type text NOT NULL CHECK (length(btrim(event_type)) BETWEEN 1 AND 128),
 refreshed_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, event_id, subject_kind, subject_id)
);
CREATE INDEX event_refreshed_subject ON cargo_evt.event_refreshed (tenant_id, subject_kind, subject_id, refreshed_at);

CREATE TABLE cargo_evt.subject_done (
 tenant_id text NOT NULL REFERENCES cargo_evt.check_tenant (tenant_id),
 subject_kind text NOT NULL CHECK (subject_kind IN ('SHIPMENT','CONSOLIDATION')),
 subject_id text NOT NULL CHECK (length(btrim(subject_id)) BETWEEN 1 AND 64),
 done_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, subject_kind, subject_id, done_at)
);

DO $tables$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['check_tenant','event_refreshed','subject_done'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_evt.%I FOR EACH ROW EXECUTE FUNCTION cargo_evt.refuse_change()',
      tbl || '_immutable', tbl);
  END LOOP;
  ALTER TABLE cargo_evt.check_tenant ENABLE ROW LEVEL SECURITY;
  ALTER TABLE cargo_evt.check_tenant FORCE ROW LEVEL SECURITY;
  CREATE POLICY read_every_tenant ON cargo_evt.check_tenant FOR SELECT USING (true);
  CREATE POLICY write_own_tenant ON cargo_evt.check_tenant FOR INSERT WITH CHECK (tenant_id = current_setting('app.tenant_id', true));
  FOREACH tbl IN ARRAY ARRAY['event_refreshed','subject_done'] LOOP
    EXECUTE format('ALTER TABLE cargo_evt.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_evt.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_evt.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $tables$;
