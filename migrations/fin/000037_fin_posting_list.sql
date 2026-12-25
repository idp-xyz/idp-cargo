-- IDP-Cargo FIN, stage 11 (V2.194) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The list of a tenant's posting instructions (验收标准_阶段11_界面.md 二十五 1), the latest first, a page at a time. An index
-- only: no row changes.
-- Locks: CREATE INDEX takes SHARE on the table while it builds: its writers wait.

CREATE INDEX posting_instruction_created ON cargo_fin.posting_instruction (tenant_id, created_at DESC, instruction_id DESC);
