-- IDP-Cargo platform (V2.199) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- 验收标准_阶段12_试点准备.md 六: with a real identity platform a person's id is an opaque key, which the screens showed for
-- whoever did a thing. The people who signed in, as their token named them: the name the screens show for an id, and the
-- roles by which a colleague is chosen. Records keep the id alone. Written when the UI asks who it is, once a day at most
-- unless the name or the roles changed; deleted three years after the last sign-in, purged with the personal data (V2.160).

CREATE TABLE cargo_platform.person (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 actor_id text NOT NULL CHECK (length(btrim(actor_id)) BETWEEN 1 AND 128),
 name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 100),
 roles text[] NOT NULL CHECK (array_position(roles, NULL) IS NULL AND cardinality(roles) <= 50),
 first_seen_at timestamptz NOT NULL,
 last_seen_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, actor_id)
);
CREATE INDEX person_by_time ON cargo_platform.person (tenant_id, last_seen_at);

-- The database stamps the times; a person seen in the last three years is kept.
CREATE FUNCTION cargo_platform.check_person() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'INSERT' THEN
    NEW.first_seen_at := now();
    NEW.last_seen_at := now();
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE' AND (NEW.tenant_id, NEW.actor_id, NEW.first_seen_at) IS NOT DISTINCT FROM (OLD.tenant_id, OLD.actor_id, OLD.first_seen_at) THEN
    NEW.last_seen_at := greatest(now(), OLD.last_seen_at);
    RETURN NEW;
  END IF;
  IF TG_OP = 'DELETE' AND OLD.last_seen_at < now() - interval '3 years' THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'cargo_platform: a person is kept three years after the last sign-in' USING ERRCODE = 'restrict_violation', CONSTRAINT = 'person_kept';
END $fn$;
CREATE TRIGGER person_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.person FOR EACH ROW EXECUTE FUNCTION cargo_platform.check_person();

ALTER TABLE cargo_platform.person ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.person FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.person USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));

-- a personal data request looks here too, and may find more than it lists (V2.199's review, L3)
ALTER TABLE cargo_platform.personal_data_request DROP CONSTRAINT personal_data_request_incomplete_check;
ALTER TABLE cargo_platform.personal_data_request ADD CONSTRAINT personal_data_request_incomplete_check
  CHECK (incomplete <@ ARRAY['ORG','COM','SEA','DOC','PLATFORM']);
