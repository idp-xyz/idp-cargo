-- IDP-Cargo platform (V2.196) / PostgreSQL 16. Run only as the migrator role, never at service start. A note, or a copy, of a
-- personal data request is recorded once for its command (验收标准_阶段11_界面.md 二十七之二): the UI sends the same command
-- again when its answer was lost, and an event is only ever added. The events recorded before name no command.
ALTER TABLE cargo_platform.personal_data_request_event
  ADD COLUMN command_id text CHECK (command_id IS NULL OR length(command_id) BETWEEN 1 AND 200);
CREATE UNIQUE INDEX personal_data_request_event_command
  ON cargo_platform.personal_data_request_event (tenant_id, request_id, command_id) WHERE command_id IS NOT NULL;
