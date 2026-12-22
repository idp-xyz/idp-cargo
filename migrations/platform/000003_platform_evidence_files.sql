-- IDP-Cargo platform (V2.161) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The evidence files the records cite (验收标准_阶段8_费用余下与后台作业.md 九; the owner's thirty-ninth decision 11): one
-- row per file stored, with the module it was uploaded for, its SHA-256, media type and size, who uploaded it and when.
-- The bytes are in the evidence store (S3, or a local directory), under the tenant and the storage id.
--   * a file is at most 20 MB, a PDF, an e-mail, a PNG or a JPEG; its SHA-256 is 64 lower-case hex characters;
--   * a tenant's module holds one file per SHA-256 (an upload of the same bytes answers the file stored);
--   * the time is the database's; rows are kept as written.

CREATE TABLE cargo_platform.evidence_file (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 storage_id text NOT NULL CHECK (storage_id ~ '^EV-[0-9a-f]{32}$'),
 module text NOT NULL CHECK (module IN ('BOOK','DOC','SEA','CUS','FIN')),
 sha256 char(64) NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 media_type text NOT NULL CHECK (media_type IN ('application/pdf','message/rfc822','image/png','image/jpeg')),
 size_bytes integer NOT NULL CHECK (size_bytes BETWEEN 1 AND 20971520),
 uploaded_by text NOT NULL CHECK (length(btrim(uploaded_by)) > 0),
 uploaded_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, storage_id),
 UNIQUE (tenant_id, module, sha256)
);

CREATE FUNCTION cargo_platform.check_evidence_file() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP <> 'INSERT' THEN
    RAISE EXCEPTION 'cargo_platform: the evidence files are kept as written' USING ERRCODE = 'restrict_violation', CONSTRAINT = 'evidence_file_kept';
  END IF;
  NEW.uploaded_at := now();
  RETURN NEW;
END $fn$;
CREATE TRIGGER evidence_file_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_platform.evidence_file FOR EACH ROW
  EXECUTE FUNCTION cargo_platform.check_evidence_file();

ALTER TABLE cargo_platform.evidence_file ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_platform.evidence_file FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_platform.evidence_file USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
