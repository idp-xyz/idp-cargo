-- IDP-Cargo FIN (V2.164) / PostgreSQL 16. Run only as the migrator role, never at service start. Tracking reads a
-- tenant's creditor invoices in dispute at every refresh (验收标准_阶段8_费用余下与后台作业.md 十二之二 5): a partial index of
-- them. No table is changed.

CREATE INDEX creditor_invoice_disputed ON cargo_fin.creditor_invoice (tenant_id, invoice_id) WHERE state = 'DISPUTED';
