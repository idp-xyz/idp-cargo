-- IDP-Cargo FIN, stage 11 (V2.191) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The lists of a tenant's creditor invoices and cost pools (验收标准_阶段11_界面.md 二十二 1), the latest first, a page at a
-- time. Indexes only: no row changes.
-- Locks: CREATE INDEX takes SHARE on each table while it builds: its writers wait.

CREATE INDEX creditor_invoice_recorded ON cargo_fin.creditor_invoice (tenant_id, recorded_at DESC, invoice_id DESC);
CREATE INDEX consol_cost_pool_opened ON cargo_fin.consol_cost_pool (tenant_id, opened_at DESC, pool_id DESC);
