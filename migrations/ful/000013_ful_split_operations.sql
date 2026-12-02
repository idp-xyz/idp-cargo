-- IDP-Cargo FUL, stage 4 (V2.115) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- One-step operations that split a house (the owner's acceptance criteria in 验收标准_阶段4_执行中的异常.md, "做法":
-- 交货前短装 and 交货后甩货改配): SHORT_SHIP before the tender and REPLAN_OFFLOADED after the airline offloaded pieces.
-- The house keeps the pieces that stay, the rest becomes a shipment of its own, reserved in COM (a step of COM's), and
-- goes to the consolidation the operation names, as a change of consolidation names it.
--   execution_operation.kind: the two kinds added.
--   execution_operation_subject: a change of consolidation names the other consolidation; a split may; no other kind
--     does; the other consolidation is never the one acted on.
--   execution_operation_step.module: COM added.
-- Locks: ALTER TABLE takes ACCESS EXCLUSIVE on cargo_ful.execution_operation and execution_operation_step while it checks
-- their rows against the new rules.

ALTER TABLE cargo_ful.execution_operation DROP CONSTRAINT execution_operation_kind_check,
  ADD CONSTRAINT execution_operation_kind_check CHECK (kind IN ('ATTACH','CHANGE_CONSOLIDATION','BOOKING_CHANGE','SHORT_SHIP','REPLAN_OFFLOADED')),
  DROP CONSTRAINT execution_operation_subject,
  ADD CONSTRAINT execution_operation_subject CHECK ((kind = 'BOOKING_CHANGE') = (booking_id IS NOT NULL)
    AND (consolidation_id IS NOT NULL OR booking_id IS NOT NULL)
    AND (kind <> 'CHANGE_CONSOLIDATION' OR to_consolidation_id IS NOT NULL)
    AND (to_consolidation_id IS NULL OR kind IN ('CHANGE_CONSOLIDATION','SHORT_SHIP','REPLAN_OFFLOADED'))
    AND (to_consolidation_id IS NULL OR (consolidation_id IS NOT NULL AND to_consolidation_id <> consolidation_id)));

ALTER TABLE cargo_ful.execution_operation_step DROP CONSTRAINT execution_operation_step_module_check,
  ADD CONSTRAINT execution_operation_step_module_check CHECK (module IN ('PHY','FUL','AIR','SEA','BOOK','COM'));
