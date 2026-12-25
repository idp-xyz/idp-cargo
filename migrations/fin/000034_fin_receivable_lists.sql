-- IDP-Cargo FIN, stage 11 (V2.190) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The lists of the jobs, the debit and credit notes and the fapiao of a tenant (验收标准_阶段11_界面.md 二十一 1), the
-- latest first, a page at a time. Indexes only: no row changes.
-- Locks: CREATE INDEX takes SHARE on each table while it builds: its writers wait.

CREATE INDEX freight_job_opened ON cargo_fin.freight_job (tenant_id, opened_at DESC, job_id DESC);
CREATE INDEX debtor_invoice_issued ON cargo_fin.debtor_invoice (tenant_id, issued_at DESC, invoice_id DESC);
CREATE INDEX fapiao_record_requested ON cargo_fin.fapiao_record (tenant_id, requested_at DESC, fapiao_id DESC);
