-- IDP-Cargo FIN, stage 11 (V2.193) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The lists of a tenant's debtor receipts and creditor payments (验收标准_阶段11_界面.md 二十四 1), the latest first, a page at
-- a time. Indexes only: no row changes.
-- Locks: CREATE INDEX takes SHARE on each table while it builds: its writers wait.

CREATE INDEX debtor_receipt_recorded ON cargo_fin.debtor_receipt (tenant_id, recorded_at DESC, receipt_id DESC);
CREATE INDEX creditor_payment_recorded ON cargo_fin.creditor_payment (tenant_id, recorded_at DESC, payment_id DESC);
