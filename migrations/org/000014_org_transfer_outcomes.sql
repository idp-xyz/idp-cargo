-- IDP-Cargo ORG (V2.159) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The outcomes of the dispatches whose contacts ORG's register counts (验收标准_阶段8_费用余下与后台作业.md 七; the
-- owner's thirty-ninth decision 9): DOC's outcome of each dispatch as the worker reports it (SENT, UNKNOWN, FAILED),
-- or EXPIRED for a dispatch left PREPARED 30 days, numbered from 1, append only; the latest counts.
--   * a reservation whose dispatch's latest outcome is SENT or UNKNOWN is not released: the persons were (or may have
--     been) transferred abroad;
--   * an outcome is of a dispatch the register holds, and not dated before the one before.
-- The tables of 000001 to 000013 are not changed; a trigger is added to the reservations.

CREATE TABLE cargo_org.contact_transfer_outcome (
  tenant_id text NOT NULL,
  dispatch_id text NOT NULL,
  outcome_no integer NOT NULL CHECK (outcome_no > 0),
  outcome text NOT NULL CHECK (outcome IN ('SENT','UNKNOWN','FAILED','EXPIRED')),
  recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
  recorded_at timestamptz NOT NULL,
  entered_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id, dispatch_id, outcome_no),
  FOREIGN KEY (tenant_id, dispatch_id) REFERENCES cargo_org.contact_transfer_dispatch (tenant_id, dispatch_id)
);

CREATE TRIGGER contact_transfer_outcome_immutable BEFORE UPDATE OR DELETE ON cargo_org.contact_transfer_outcome FOR EACH ROW
  EXECUTE FUNCTION cargo_org.contact_transfer_immutable();

CREATE FUNCTION cargo_org.check_transfer_outcome() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  last cargo_org.contact_transfer_outcome;
BEGIN
  -- the year's register row, as ORG's commands lock it: outcomes and releases of the year do not pass each other
  PERFORM 1 FROM cargo_org.contact_transfer_register r WHERE r.tenant_id = NEW.tenant_id
    AND r.year = (SELECT d.year FROM cargo_org.contact_transfer_dispatch d WHERE d.tenant_id = NEW.tenant_id AND d.dispatch_id = NEW.dispatch_id)
    FOR NO KEY UPDATE;
  SELECT * INTO last FROM cargo_org.contact_transfer_outcome WHERE tenant_id = NEW.tenant_id AND dispatch_id = NEW.dispatch_id
    ORDER BY outcome_no DESC LIMIT 1;
  IF NEW.outcome_no <> coalesce(last.outcome_no, 0) + 1 OR NEW.recorded_at < last.recorded_at THEN
    RAISE EXCEPTION 'cargo_org: outcome % of dispatch %/% follows the last, not dated before it', NEW.outcome_no, NEW.tenant_id, NEW.dispatch_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'contact_transfer_outcome_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER contact_transfer_outcome_checked BEFORE INSERT ON cargo_org.contact_transfer_outcome FOR EACH ROW
  EXECUTE FUNCTION cargo_org.check_transfer_outcome();

-- a reservation is not released while its dispatch's latest outcome is SENT or UNKNOWN
CREATE FUNCTION cargo_org.check_transfer_release() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF OLD.released_at IS NULL AND NEW.released_at IS NOT NULL AND (SELECT o.outcome FROM cargo_org.contact_transfer_outcome o
       WHERE o.tenant_id = NEW.tenant_id AND o.dispatch_id = NEW.dispatch_id ORDER BY o.outcome_no DESC LIMIT 1) IN ('SENT','UNKNOWN') THEN
    RAISE EXCEPTION 'cargo_org: dispatch %/% was sent, or its outcome is not known: its reservation stays', NEW.tenant_id, NEW.dispatch_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'contact_transfer_release_locked';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER contact_transfer_release_locked BEFORE UPDATE ON cargo_org.contact_transfer_reservation FOR EACH ROW
  EXECUTE FUNCTION cargo_org.check_transfer_release();

ALTER TABLE cargo_org.contact_transfer_outcome ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_org.contact_transfer_outcome FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_org.contact_transfer_outcome USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
