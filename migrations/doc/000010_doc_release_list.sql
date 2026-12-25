-- IDP-Cargo DOC, stage 11 (V2.192) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The list of a tenant's cargo release cases (验收标准_阶段11_界面.md 二十三 1), the latest opened first, a page at a time. An
-- index only: no row changes.
-- Locks: CREATE INDEX takes SHARE on the table while it builds: its writers wait.

CREATE INDEX release_case_opened ON cargo_doc.release_case (tenant_id, opened_at DESC, case_id DESC);
