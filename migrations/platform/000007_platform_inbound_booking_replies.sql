-- the carriers' booking replies (验收标准_阶段10_收尾余项.md 四 1, V2.174): a connection may take DCSA Booking 2.0
-- notifications (DCSA_BOOKING), whose messages are kept as BOOK's evidence (the module BOOK, allowed since 000003).
ALTER TABLE cargo_platform.inbound_connection DROP CONSTRAINT inbound_connection_format_check;
ALTER TABLE cargo_platform.inbound_connection ADD CONSTRAINT inbound_connection_format_check
  CHECK (format IN ('DCSA_TNT','AIR_STATUS','DCSA_BOOKING'));
