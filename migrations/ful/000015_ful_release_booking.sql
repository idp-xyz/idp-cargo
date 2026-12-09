-- IDP-Cargo FUL, stage 5 (V2.129) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The one-step release of a booking from its consolidation's master (验收标准_阶段5_打板与ULD.md 八.6d 1): AIR takes the
-- booking off the movement, then BOOK withdraws its MAWB number. Like a booking change, it names the booking.
--   execution_operation.kind: RELEASE_BOOKING added.
--   execution_operation_subject: a booking change or a release, and only they, name the booking.
-- Locks: ALTER TABLE takes ACCESS EXCLUSIVE on cargo_ful.execution_operation while it checks its rows.

ALTER TABLE cargo_ful.execution_operation DROP CONSTRAINT execution_operation_kind_check,
  ADD CONSTRAINT execution_operation_kind_check CHECK (kind IN ('ATTACH','CHANGE_CONSOLIDATION','BOOKING_CHANGE','SHORT_SHIP','REPLAN_OFFLOADED',
    'RELEASE_BOOKING')),
  DROP CONSTRAINT execution_operation_subject,
  ADD CONSTRAINT execution_operation_subject CHECK ((kind IN ('BOOKING_CHANGE','RELEASE_BOOKING')) = (booking_id IS NOT NULL)
    AND (consolidation_id IS NOT NULL OR booking_id IS NOT NULL)
    AND (kind <> 'CHANGE_CONSOLIDATION' OR to_consolidation_id IS NOT NULL)
    AND (to_consolidation_id IS NULL OR kind IN ('CHANGE_CONSOLIDATION','SHORT_SHIP','REPLAN_OFFLOADED'))
    AND (to_consolidation_id IS NULL OR (consolidation_id IS NOT NULL AND to_consolidation_id <> consolidation_id)));
