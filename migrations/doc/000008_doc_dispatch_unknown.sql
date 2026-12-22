-- IDP-Cargo DOC (V2.159) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The dispatches whose outcome is not known, which the documents team's to-do lists once that has lasted 7 days
-- (验收标准_阶段8_费用余下与后台作业.md 七 3): an index; no table or rule changes.

CREATE INDEX document_dispatch_unknown ON cargo_doc.document_dispatch (tenant_id, prepared_at) WHERE state = 'UNKNOWN';
