-- IDP-Cargo CUS, stage 11 (V2.192) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The lists of a tenant's customs cases and house manifests (验收标准_阶段11_界面.md 二十三 1), the latest first, a page at a
-- time. Indexes only: no row changes.
-- Locks: CREATE INDEX takes SHARE on each table while it builds: its writers wait.

CREATE INDEX customs_case_opened ON cargo_cus.customs_case (tenant_id, opened_at DESC, case_id DESC);
CREATE INDEX house_manifest_created ON cargo_cus.house_manifest (tenant_id, created_at DESC, manifest_id DESC);
-- a row is read whole: the hand-overs of a declaration and of a house manifest are found by it
CREATE INDEX filing_submission_of_declaration ON cargo_cus.filing_submission (tenant_id, declaration_id);
CREATE INDEX manifest_submission_of_manifest ON cargo_cus.manifest_submission (tenant_id, manifest_id);
