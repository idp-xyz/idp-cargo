-- IDP-Cargo CUS, stage 11 (V2.192) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A message whose receipt was marked disputed is recorded again under its own number (验收标准_阶段11_界面.md 二十三之三): a
-- source's message number names one receipt of a case, or of a house manifest, that is not disputed. The unique indexes of
-- 000003 and 000004 become plain ones, and the rule a trigger's, with their names and error code. A writer holds the
-- case's or the manifest's row first, as the writers of a check do: two of the same message do not pass each other. No
-- row changes: what is stored holds the stricter rule.
-- Locks: DROP INDEX takes ACCESS EXCLUSIVE on each table and CREATE INDEX SHARE while it builds: its readers wait for the
-- first, its writers for both.

DROP INDEX cargo_cus.customs_receipt_message;
CREATE INDEX customs_receipt_message ON cargo_cus.customs_receipt (tenant_id, case_id, source, message_id);
DROP INDEX cargo_cus.manifest_receipt_message;
CREATE INDEX manifest_receipt_message ON cargo_cus.manifest_receipt (tenant_id, manifest_id, source, message_id);

CREATE FUNCTION cargo_cus.check_customs_receipt_again() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.customs_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR NO KEY UPDATE;
  IF EXISTS (SELECT 1 FROM cargo_cus.customs_receipt x WHERE x.tenant_id = NEW.tenant_id AND x.case_id = NEW.case_id AND x.source = NEW.source
       AND x.message_id = NEW.message_id AND NOT EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = x.tenant_id
         AND k.receipt_id = x.receipt_id AND k.outcome = 'DISPUTED')) THEN
    RAISE EXCEPTION 'cargo_cus: message % of % of case % has a receipt not disputed', NEW.message_id, NEW.source, NEW.case_id
      USING ERRCODE = 'unique_violation', CONSTRAINT = 'customs_receipt_message';
  END IF;
  RETURN NEW;
END $fn$;
-- before customs_receipt_checked, by name: the case's row is held for the write from the start, not after a share of it
CREATE TRIGGER customs_receipt_again BEFORE INSERT ON cargo_cus.customs_receipt FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_customs_receipt_again();

CREATE FUNCTION cargo_cus.check_manifest_receipt_again() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.house_manifest WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id FOR NO KEY UPDATE;
  IF EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt x WHERE x.tenant_id = NEW.tenant_id AND x.manifest_id = NEW.manifest_id AND x.source = NEW.source
       AND x.message_id = NEW.message_id AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = x.tenant_id
         AND k.receipt_id = x.receipt_id AND k.outcome = 'DISPUTED')) THEN
    RAISE EXCEPTION 'cargo_cus: message % of % of house manifest % has a receipt not disputed', NEW.message_id, NEW.source, NEW.manifest_id
      USING ERRCODE = 'unique_violation', CONSTRAINT = 'manifest_receipt_message';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER manifest_receipt_again BEFORE INSERT ON cargo_cus.manifest_receipt FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_receipt_again();
