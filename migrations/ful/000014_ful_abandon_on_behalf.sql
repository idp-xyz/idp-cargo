-- IDP-Cargo FUL, stage 4 (V2.116) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The owner's decision of 2026-12-02: when whoever asked for a one-step operation is away, a supervisor granted by name
-- the permission to abandon others' operations (ful:AbandonOthersExecutionOperation) abandons one that is not done (as
-- whoever asked for it may: stopped, or unfinished while no one is sending it), with a reason; the record says it was
-- abandoned on the requester's behalf.
--   execution_operation.abandoned_on_behalf: true when someone other than whoever asked for it abandoned it; false on
--     every earlier row.
--   execution_operation_abandoned: an operation is abandoned by whoever asked for it, or on behalf by someone else,
--     who is named as whoever asked for it is (1 to 128 characters, not blank).
-- One column with a constant default (no row is rewritten) and the check replaced. Only the domain keeps that the person
-- holds the permission by name.
-- Locks: ALTER TABLE takes ACCESS EXCLUSIVE on cargo_ful.execution_operation while it checks its rows against the rule.

ALTER TABLE cargo_ful.execution_operation ADD COLUMN abandoned_on_behalf boolean NOT NULL DEFAULT false,
  DROP CONSTRAINT execution_operation_abandoned,
  ADD CONSTRAINT execution_operation_abandoned CHECK ((state = 'ABANDONED') = (abandoned_by IS NOT NULL)
    AND (abandoned_by IS NULL) = (abandon_reason IS NULL) AND (abandoned_by IS NULL) = (abandoned_at IS NULL)
    AND (abandoned_by IS NULL) = (abandon_entered_at IS NULL)
    AND (abandoned_by IS NULL OR abandoned_on_behalf = (abandoned_by <> requested_by))
    AND (abandoned_by IS NOT NULL OR NOT abandoned_on_behalf)
    AND (abandoned_at IS NULL OR abandoned_at >= requested_at)
    AND (abandoned_by IS NULL OR length(btrim(abandoned_by)) BETWEEN 1 AND 128));
