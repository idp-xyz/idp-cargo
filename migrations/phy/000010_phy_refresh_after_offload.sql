-- IDP-Cargo PHY, stage 4 (V2.112) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A house of a CLOSED consolidation is refreshed to fewer packs once the forwarder took pieces of it back from the
-- carrier after the tender (the owner's decision of 2026-11-26: the airline offloaded them, and the forwarder re-plans
-- them on another master as a shipment of their own while the house keeps what flew). Until now a CLOSED
-- consolidation's houses were frozen but for leaving it, so the house could never be re-planned to what was loaded
-- and the consolidation never reconciled.
--
-- The CLOSED case of an air consolidation (AIR_CONSOL: the owner's decision is for air; a sea co-load's documents were
-- not analysed for it) gains one exception in each of two rules:
--   - the live entry ends as REFRESHED (membership_entry_frozen) when the house has packs taken back from the carrier,
--     reversals OFFLOADED_BY_FORWARDER of its lines entered after the tender of their load execution was closed (new
--     function cargo_phy.packs_taken_back);
--   - the entry that continues it is live in the CLOSED consolidation (membership_entry_consolidation_open) when it is
--     the successor of an entry of the same consolidation ended as REFRESHED, the house has packs taken back from the
--     carrier, and the new entry plans exactly the packs still loaded, fewer than the entry it continues
--     (membership_entry_closed_refresh, new).
-- And, new for every consolidation (membership_entry_successor_present): at commit, an entry ended as REFRESHED or
-- TRANSFERRED has its successor, the entry it names, which starts as it ended and names it as its predecessor; a
-- REFRESHED one's successor is in the same consolidation. Until now a direct write could end a loaded house's entry with
-- no successor, so that the house left its consolidation's houses while its packs stayed loaded.
-- check_membership_entry_loaded (000002) still refuses at commit a live entry that plans fewer packs than are loaded.
-- What the database does not keep is what the domain keeps: the plan is newer, of the consolidation's mode, route and
-- legal entity, and planned.
--
-- Objects of earlier migrations replaced here, each with every rule of its latest definition (file of that
-- definition):
--   cargo_phy.check_membership_entry()   000009_phy_shut_out_house_leaves
--   cargo_phy.check_live_entry_open()    000001_phy_consolidation_membership
--
-- Locks: CREATE OR REPLACE FUNCTION locks no table; CREATE TRIGGER takes SHARE ROW EXCLUSIVE on
-- cargo_phy.membership_entry. No table changes and no row is rewritten.

-- The house's packs taken back from the carrier: reversals OFFLOADED_BY_FORWARDER of its lines entered after the tender of
-- their load execution was closed (a closed tender is handed to the carrier).
CREATE FUNCTION cargo_phy.packs_taken_back(p_tenant text, p_consolidation text, p_shipment text) RETURNS bigint LANGUAGE sql STABLE AS $fn$
  SELECT coalesce(sum(r.packs), 0) FROM cargo_phy.reversal_line r
    JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
    JOIN cargo_phy.load_execution x ON x.tenant_id = r.tenant_id AND x.execution_id = r.execution_id
  WHERE r.tenant_id = p_tenant AND l.consolidation_id = p_consolidation AND l.shipment_id = p_shipment
    AND r.reason = 'OFFLOADED_BY_FORWARDER' AND x.state = 'CLOSED' AND r.entered_at >= x.closed_entered_at
$fn$;

-- An entry is only ended, once (000009), and, new: while its consolidation is CLOSED, the entry of a house with packs
-- taken back from the carrier may end as REFRESHED.
CREATE OR REPLACE FUNCTION cargo_phy.check_membership_entry() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  ends text[] := ARRAY['end_kind','end_reason','end_text','ended_by','ended_at','end_entered_at','successor_no',
    'end_rework_execution_id','end_rework_no'];
  s text;
  k text;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: membership entries are kept' USING ERRCODE = 'restrict_violation';
  END IF;
  IF OLD.ended_at IS NOT NULL OR NEW.ended_at IS NULL OR to_jsonb(OLD) - ends IS DISTINCT FROM to_jsonb(NEW) - ends THEN
    RAISE EXCEPTION 'cargo_phy: membership entry %/%/% can only be ended, once', OLD.tenant_id, OLD.shipment_id, OLD.entry_no
      USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT state, kind INTO s, k FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
  PERFORM 1 FROM cargo_phy.consol_membership WHERE tenant_id = NEW.tenant_id AND shipment_id = NEW.shipment_id AND stage = NEW.stage FOR NO KEY UPDATE NOWAIT;
  IF s IS DISTINCT FROM 'OPEN' AND NOT (s = 'CLOSED' AND NEW.end_kind IN ('SHIPMENT_CANCELLED','DETACHED','TRANSFERRED'))
     AND NOT (s = 'CLOSED' AND k = 'AIR_CONSOL' AND NEW.end_kind = 'REFRESHED'
       AND cargo_phy.packs_taken_back(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id) > 0) THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% is %; its houses are frozen', NEW.tenant_id, NEW.consolidation_id, s
      USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_frozen';
  END IF;
  IF s = 'OPEN' AND NEW.end_rework_no IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_phy: entry %/%/% ends in the open consolidation % and names no rework', NEW.tenant_id, NEW.shipment_id, NEW.entry_no,
      NEW.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_rework_link';
  END IF;
  IF s = 'CLOSED' AND NEW.end_kind IN ('DETACHED','TRANSFERRED') THEN
    IF NEW.end_rework_no IS NOT NULL OR EXISTS (SELECT 1 FROM cargo_phy.reversal_line r JOIN cargo_phy.load_line l
         ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
         WHERE r.tenant_id = NEW.tenant_id AND r.rework_no IS NOT NULL
           AND l.consolidation_id = NEW.consolidation_id AND l.shipment_id = NEW.shipment_id) THEN
      IF NOT EXISTS (SELECT 1 FROM cargo_phy.reversal_line r JOIN cargo_phy.load_line l
           ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
           WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.end_rework_execution_id AND r.rework_no = NEW.end_rework_no
             AND l.consolidation_id = NEW.consolidation_id AND l.shipment_id = NEW.shipment_id) THEN
        RAISE EXCEPTION 'cargo_phy: house %/% was unloaded in a rework of consolidation %/% and the entry does not name one of them, or it names one that did not unload the house; its entry is frozen',
          NEW.tenant_id, NEW.shipment_id, NEW.tenant_id, NEW.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_rework_link';
      END IF;
    ELSIF NOT coalesce(k IN ('SEA_LCL_OWN','SEA_LCL_COLOAD'), false) THEN
      RAISE EXCEPTION 'cargo_phy: house %/% was unloaded in no rework of the closed consolidation % of kind %; its entry is frozen', NEW.tenant_id, NEW.shipment_id,
        NEW.consolidation_id, k USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_closed_sea_only';
    END IF;
    IF cargo_phy.live_packs_of_house(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id) > 0 THEN
      RAISE EXCEPTION 'cargo_phy: house %/% still has packs loaded in the closed consolidation %', NEW.tenant_id, NEW.shipment_id, NEW.consolidation_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_rework_loaded';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;

-- At commit, an entry inserted or still live has its consolidation OPEN, read under the consolidation's FOR SHARE lock,
-- which CloseConsolidation's FOR UPDATE waits for (000001); or, new, the consolidation is CLOSED and the entry is the
-- successor of an entry of the same AIR_CONSOL consolidation ended as REFRESHED, the house has packs taken back from the
-- carrier, and the entry plans exactly the packs still loaded, fewer than the entry it continues.
CREATE OR REPLACE FUNCTION cargo_phy.check_live_entry_open() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  e cargo_phy.membership_entry;
  prev cargo_phy.membership_entry;
  s text;
  k text;
BEGIN
  SELECT * INTO e FROM cargo_phy.membership_entry
    WHERE tenant_id = NEW.tenant_id AND shipment_id = NEW.shipment_id AND stage = NEW.stage AND entry_no = NEW.entry_no;
  IF e.ended_at IS NOT NULL THEN
    RETURN NULL;
  END IF;
  SELECT state, kind INTO s, k FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
  IF s = 'OPEN' THEN
    RETURN NULL;
  END IF;
  IF s = 'CLOSED' AND e.start_kind = 'REFRESHED' THEN
    SELECT * INTO prev FROM cargo_phy.membership_entry
      WHERE tenant_id = e.tenant_id AND shipment_id = e.shipment_id AND stage = e.stage AND entry_no = e.predecessor_no;
    IF k IS DISTINCT FROM 'AIR_CONSOL' OR prev.consolidation_id IS DISTINCT FROM e.consolidation_id OR prev.end_kind IS DISTINCT FROM 'REFRESHED'
       OR prev.successor_no IS DISTINCT FROM e.entry_no OR cargo_phy.packs_taken_back(e.tenant_id, e.consolidation_id, e.shipment_id) = 0
       OR e.packs <> cargo_phy.live_packs_of_house(e.tenant_id, e.consolidation_id, e.shipment_id) OR e.packs >= prev.packs THEN
      RAISE EXCEPTION 'cargo_phy: house %/% is refreshed in the closed consolidation % only to the packs still loaded after packs were taken back from the carrier',
        e.tenant_id, e.shipment_id, e.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_closed_refresh';
    END IF;
    RETURN NULL;
  END IF;
  RAISE EXCEPTION 'cargo_phy: house %/% cannot join consolidation % while it is %', NEW.tenant_id, NEW.shipment_id, NEW.consolidation_id, s
    USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_consolidation_open';
END $fn$;

-- At commit, an entry ended as REFRESHED or TRANSFERRED has its successor: the entry it names, which starts as it ended and
-- names it as its predecessor; a REFRESHED one's successor is in the same consolidation. The commands write both in one
-- transaction; a writer outside them that ends an entry with no successor, or continues a refresh elsewhere, is refused.
CREATE FUNCTION cargo_phy.check_membership_successor() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  e cargo_phy.membership_entry;
  next cargo_phy.membership_entry;
BEGIN
  SELECT * INTO e FROM cargo_phy.membership_entry
    WHERE tenant_id = NEW.tenant_id AND shipment_id = NEW.shipment_id AND stage = NEW.stage AND entry_no = NEW.entry_no;
  IF e.end_kind IS NULL OR e.end_kind NOT IN ('REFRESHED','TRANSFERRED') THEN
    RETURN NULL;
  END IF;
  SELECT * INTO next FROM cargo_phy.membership_entry
    WHERE tenant_id = e.tenant_id AND shipment_id = e.shipment_id AND stage = e.stage AND entry_no = e.successor_no;
  IF next.entry_no IS NULL OR next.start_kind IS DISTINCT FROM e.end_kind OR next.predecessor_no IS DISTINCT FROM e.entry_no
     OR (e.end_kind = 'REFRESHED' AND next.consolidation_id IS DISTINCT FROM e.consolidation_id) THEN
    RAISE EXCEPTION 'cargo_phy: membership entry %/%/% ended as % has no successor that continues it', e.tenant_id, e.shipment_id, e.entry_no, e.end_kind
      USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_successor_present';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER membership_entry_successor_present AFTER UPDATE ON cargo_phy.membership_entry
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_membership_successor();
