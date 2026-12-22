-- IDP-Cargo CUS (V2.156) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The screening gate (验收标准_阶段7_报关与舱单.md 六 "V2.154：筛查门", 四 9 and 10, 二十三; the owner's thirty-sixth
-- decision 1): a tenant's gate, by versions numbered from 1, each ENABLED or DISABLED in turn (the first enables it),
-- by a compliance person, at a time not before the version before; a disabling with its reason. Immutable; writers hold
-- the tenant's previous version by its number (the primary key makes a second writer of the same number fail). No gate
-- recorded: not enabled. The tables of 000001 through 000005 are not touched; only the receipt's list of result types
-- is extended.

ALTER TABLE cargo_cus.command_receipt DROP CONSTRAINT command_receipt_result_type,
  ADD CONSTRAINT command_receipt_result_type CHECK (result_type IN ('Capability','Case','Declaration','Blocked','CustomsReceipt','Manifest',
    'ScreeningList','ScreeningCase','ScreeningGate'));

CREATE TABLE cargo_cus.screening_gate (
 tenant_id text NOT NULL,
 version integer NOT NULL CHECK (version > 0),
 enabled boolean NOT NULL,
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 set_by text NOT NULL CHECK (length(btrim(set_by)) > 0),
 set_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, version),
 CONSTRAINT screening_gate_reason CHECK (enabled OR reason IS NOT NULL)
);

CREATE TRIGGER screening_gate_immutable BEFORE UPDATE OR DELETE ON cargo_cus.screening_gate FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();

CREATE FUNCTION cargo_cus.check_screening_gate() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  last cargo_cus.screening_gate;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO last FROM cargo_cus.screening_gate WHERE tenant_id = NEW.tenant_id ORDER BY version DESC LIMIT 1;
  IF NEW.version <> coalesce(last.version, 0) + 1 OR NEW.enabled = coalesce(last.enabled, false) OR NEW.set_at < last.set_at
     OR NEW.set_at > statement_timestamp() + interval '5 minutes' THEN
    RAISE EXCEPTION 'cargo_cus: version % of the screening gate of % follows the last, turning it the other way, not dated before it',
      NEW.version, NEW.tenant_id USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_gate_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_gate_checked BEFORE INSERT ON cargo_cus.screening_gate FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_gate();

ALTER TABLE cargo_cus.screening_gate ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_cus.screening_gate FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_cus.screening_gate USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
