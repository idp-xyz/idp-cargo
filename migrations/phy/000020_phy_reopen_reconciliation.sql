-- IDP-Cargo PHY, after stage 5 (V2.133) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A reconciliation is reopened (the owner's sixteenth decision, 八.10a 1 corrected, and the decisions of 2026-12-09,
-- 验收标准_阶段5之后_重开对账): a RECONCILED consolidation goes back to CLOSED by a version RECONCILIATION_REOPENED, with
-- a reason, and is reconciled again with the same checks. Until now a reconciled consolidation never changed again
-- (000001), so cargo taken back from the airline after it could be neither re-planned nor built up again.
--
-- Redefined here, each from its latest definition; 000001 through 000019 are unchanged:
--   cargo_phy.reject_consolidation_change()    latest in 000001_phy_consolidation_membership: a RECONCILED root changes
--                                               only back to CLOSED (its state, current version, revision, updated_at);
--                                               a CANCELLED one still never changes
--   cargo_phy.check_consolidation_version()    latest in 000006_phy_cancelled_stuffing: RECONCILIATION_REOPENED follows a
--                                               RECONCILED version only
--   consolidation_version_change_check, consolidation_version_state (latest in 000002) and consolidation_version_reason
--   (latest in 000005): the new change, which leaves the state CLOSED and carries a reason.
-- The root's state is its latest version's at commit (consolidation_current_version, 000001), so a root back to CLOSED
-- has a RECONCILIATION_REOPENED version, the only one that may follow a RECONCILED one. That check ran only when the root
-- was written; a version written without its root is now checked at commit too (consolidation_version_current, the
-- review of V2.133, H1), so versions cannot follow a RECONCILED one while the root stays RECONCILED. A partial index
-- finds the reopens for the operator's to-dos (the review's M1).

ALTER TABLE cargo_phy.consolidation_version
  DROP CONSTRAINT consolidation_version_change_check,
  ADD CONSTRAINT consolidation_version_change_check CHECK (change IN ('CREATED','AMENDED','CLOSED','REOPENED','CANCELLED','RECONCILED',
    'RECONCILIATION_REOPENED')),
  DROP CONSTRAINT consolidation_version_state,
  ADD CONSTRAINT consolidation_version_state CHECK (CASE change
    WHEN 'CREATED' THEN state = 'OPEN' WHEN 'REOPENED' THEN state = 'OPEN' WHEN 'CLOSED' THEN state = 'CLOSED'
    WHEN 'CANCELLED' THEN state = 'CANCELLED' WHEN 'RECONCILED' THEN state = 'RECONCILED' WHEN 'RECONCILIATION_REOPENED' THEN state = 'CLOSED'
    ELSE state IN ('OPEN','CLOSED') END),
  DROP CONSTRAINT consolidation_version_reason,
  ADD CONSTRAINT consolidation_version_reason CHECK (CASE WHEN change IN ('AMENDED','REOPENED','CANCELLED','RECONCILIATION_REOPENED')
    THEN reason IS NOT NULL WHEN change = 'CLOSED' THEN true ELSE reason IS NULL END);

-- Only the state, the current version, the revision and updated_at of a consolidation change; a cancelled one never
-- changes again, and a reconciled one only goes back to CLOSED (its reconciliation reopened). Consolidations are never
-- deleted.
CREATE OR REPLACE FUNCTION cargo_phy.reject_consolidation_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  changeable text[] := ARRAY['state','current_version','revision','updated_at'];
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% cannot be deleted', OLD.tenant_id, OLD.consolidation_id USING ERRCODE = 'restrict_violation';
  END IF;
  IF OLD.state = 'CANCELLED' OR (OLD.state = 'RECONCILED' AND NEW.state <> 'CLOSED')
     OR to_jsonb(OLD) - changeable IS DISTINCT FROM to_jsonb(NEW) - changeable THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% changes only its state, never once cancelled, and once reconciled only back to CLOSED',
      OLD.tenant_id, OLD.consolidation_id USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $fn$;

-- 000006's, but that RECONCILIATION_REOPENED follows a RECONCILED version.
CREATE OR REPLACE FUNCTION cargo_phy.check_consolidation_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_phy.consolidation;
  prev cargo_phy.consolidation_version;
BEGIN
  SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR NO KEY UPDATE;
  SELECT * INTO prev FROM cargo_phy.consolidation_version
    WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id ORDER BY version_no DESC LIMIT 1;
  IF NOT FOUND THEN
    prev.version_no := 0;
  END IF;
  IF c.consolidation_id IS NULL OR NEW.version_no <> prev.version_no + 1 OR (NEW.version_no = 1) <> (NEW.change = 'CREATED')
     OR (prev.version_no > 0 AND (NEW.written_at < prev.written_at OR NOT CASE NEW.change
          WHEN 'AMENDED' THEN prev.state IN ('OPEN','CLOSED') WHEN 'CLOSED' THEN prev.state = 'OPEN'
          WHEN 'CANCELLED' THEN prev.state = 'OPEN' WHEN 'REOPENED' THEN prev.state = 'CLOSED'
          WHEN 'RECONCILED' THEN prev.state = 'CLOSED' WHEN 'RECONCILIATION_REOPENED' THEN prev.state = 'RECONCILED'
          ELSE false END))
     OR (c.transport_mode = 'AIR') <> (NEW.origin_iata IS NOT NULL) THEN
    RAISE EXCEPTION 'cargo_phy: version % does not follow consolidation %/%', NEW.version_no, NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation';
  END IF;
  IF NEW.change IN ('CANCELLED','RECONCILED') AND EXISTS (SELECT 1 FROM cargo_phy.load_execution x
       WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id AND x.state NOT IN ('CLOSED','CANCELLED')) THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has a load execution open', NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_executions_closed';
  END IF;
  IF NEW.change = 'REOPENED' AND EXISTS (SELECT 1 FROM cargo_phy.load_execution x JOIN cargo_phy.load_line l
       ON l.tenant_id = x.tenant_id AND l.execution_id = x.execution_id
       WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id AND x.state = 'CLOSED'
         AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r
           WHERE r.tenant_id = l.tenant_id AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0)) THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has tendered cargo; it cannot reopen', NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reopen_before_tender';
  END IF;
  RETURN NEW;
END $fn$;

-- The review of V2.133, H1: every version written is checked at commit against its root, as the root's own writes are
-- (000001's function, unchanged): its root's current version and state are the latest version's.
CREATE CONSTRAINT TRIGGER consolidation_version_current AFTER INSERT ON cargo_phy.consolidation_version
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_consolidation_current();

-- The review of V2.133, M1: the reopens of a tenant, for the operator's to-dos (ListReopenedReconciliations).
CREATE INDEX consolidation_version_reconciliation_reopened ON cargo_phy.consolidation_version (tenant_id, consolidation_id, version_no)
  WHERE change = 'RECONCILIATION_REOPENED';
