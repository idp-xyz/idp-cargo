-- IDP-Cargo EVT V2.164 / PostgreSQL 16. Run only as the migrator role, never at service start. FIN joined to tracking
-- (验收标准_阶段8_费用余下与后台作业.md 十二; the owner's thirty-ninth decision 5): exception_case's kinds gain COST_DISPUTE, a
-- supplier's invoice matched to a shipment's or a consolidation's costs in dispute, which ends only when FIN records the
-- dispute resolved or the invoice cancelled. No handling limit setting: the case waits on the supplier.
-- Locks: exception_case's kind check is replaced (an ACCESS EXCLUSIVE lock on that table, briefly).

ALTER TABLE cargo_evt.exception_case DROP CONSTRAINT exception_case_kind_check,
  ADD CONSTRAINT exception_case_kind_check
    CHECK (kind IN ('OFFLOAD','CAPACITY_CHANGE','EVIDENCE_CONFLICT','DEADLINE','OVERDUE','BOOKING_UNANSWERED','CUSTOMS_HOLD','DECLARATION_REJECTED',
      'MANIFEST_RETURNED','MANIFEST_DEADLINE','COST_DISPUTE'));
