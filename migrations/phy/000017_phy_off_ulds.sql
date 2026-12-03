-- IDP-Cargo PHY V2.126 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The re-plan of cargo off a ULD (V2.126, stage 5; 验收标准_阶段5_打板与ULD.md 八.7, 八.7a): a house of a CLOSED air
-- consolidation whose packs came off its ULDs (cargo_phy.packs_off_ulds: unloaded before a hand-over or taken back
-- after it) is refreshed to the packs still loaded, as one with packs taken back from the carrier is (000010), or, with
-- nothing of it loaded, leaves it (detached or transferred), as a house of a CLOSED sea consolidation does. This
-- migration redefines check_membership_entry and check_live_entry_open of 000010 (nothing else changes); 000001
-- through 000016 are otherwise unchanged.

-- The house's packs that came off the consolidation's ULDs: its reversals on build-ups, whatever their reason.
CREATE FUNCTION cargo_phy.packs_off_ulds(p_tenant text, p_consolidation text, p_shipment text) RETURNS bigint LANGUAGE sql STABLE AS $fn$
  SELECT coalesce(sum(r.packs), 0)::bigint FROM cargo_phy.reversal_line r
    JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
    JOIN cargo_phy.load_execution x ON x.tenant_id = r.tenant_id AND x.execution_id = r.execution_id
  WHERE r.tenant_id = p_tenant AND l.consolidation_id = p_consolidation AND l.shipment_id = p_shipment AND x.kind = 'BUILD_UP'
$fn$;

-- 000010's, but that a house of a CLOSED air consolidation whose packs came off its ULDs is refreshed, and, with nothing
-- of it loaded, leaves.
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
       AND cargo_phy.packs_taken_back(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id)
         + cargo_phy.packs_off_ulds(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id) > 0) THEN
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
    ELSIF NOT coalesce(k IN ('SEA_LCL_OWN','SEA_LCL_COLOAD'), false)
       AND NOT (k = 'AIR_CONSOL' AND cargo_phy.packs_off_ulds(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id) > 0) THEN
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

-- 000010's, but that the refreshed entry of a house whose packs came off the consolidation's ULDs is live too.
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
       OR prev.successor_no IS DISTINCT FROM e.entry_no OR cargo_phy.packs_taken_back(e.tenant_id, e.consolidation_id, e.shipment_id)
         + cargo_phy.packs_off_ulds(e.tenant_id, e.consolidation_id, e.shipment_id) = 0
       OR e.packs <> cargo_phy.live_packs_of_house(e.tenant_id, e.consolidation_id, e.shipment_id) OR e.packs >= prev.packs THEN
      RAISE EXCEPTION 'cargo_phy: house %/% is refreshed in the closed consolidation % only to the packs still loaded after packs were taken back from the carrier or came off its ULDs',
        e.tenant_id, e.shipment_id, e.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_closed_refresh';
    END IF;
    RETURN NULL;
  END IF;
  RAISE EXCEPTION 'cargo_phy: house %/% cannot join consolidation % while it is %', NEW.tenant_id, NEW.shipment_id, NEW.consolidation_id, s
    USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_consolidation_open';
END $fn$;
