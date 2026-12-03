-- IDP-Cargo PHY V2.126 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The re-plan of cargo in a consolidation that plans ULDs (V2.126, stage 5; 验收标准_阶段5_打板与ULD.md 八.7, 八.7a, 八.7b:
-- whether cargo may be re-planned rests on the facts in force, not on what it went through): a house of a CLOSED air
-- consolidation that has planned a ULD (cargo_phy.plans_ulds, removed or not) is refreshed to exactly the packs still
-- loaded, or, with nothing of it loaded, leaves it (detached or transferred): what is on a ULD, on a tender or with the
-- airline stays until it is unloaded or taken back; what was never built, unloaded or taken back may go. A weighing of
-- its packs off a ULD beyond the tolerance is accepted first. Packs that went to the airline with a hand-over come off
-- only as taken back. Such a consolidation keeps the delivery gate though all its cargo ends up loose (八.7b 11). A
-- consolidation of loose cargo only keeps stages 3 and 4's rules. This migration redefines check_membership_entry and
-- check_live_entry_open of 000010, check_tender_load_plan of 000015 and check_build_up_addition of 000016 (nothing else
-- changes); 000001 through 000016 are otherwise unchanged.

-- Whether the consolidation has planned a ULD, removed since or not.
CREATE FUNCTION cargo_phy.plans_ulds(p_tenant text, p_consolidation text) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit u WHERE u.tenant_id = p_tenant AND u.consolidation_id = p_consolidation AND u.kind = 'ULD')
$fn$;

-- Whether a weighing of the house's packs unloaded from the consolidation's ULDs is a discrepancy not accepted.
CREATE FUNCTION cargo_phy.off_uld_weighing_open(p_tenant text, p_consolidation text, p_shipment text) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT EXISTS (SELECT 1 FROM cargo_phy.build_up_unload_weighing w
    JOIN cargo_phy.reversal_line r ON r.tenant_id = w.tenant_id AND r.execution_id = w.execution_id AND r.reversal_no = w.reversal_no
    JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
    WHERE w.tenant_id = p_tenant AND l.consolidation_id = p_consolidation AND l.shipment_id = p_shipment AND w.variance AND w.accepted_at IS NULL)
$fn$;

-- 000010's, but that a house of a CLOSED air consolidation that plans ULDs is refreshed, and, with nothing of it loaded
-- (000010's rule), leaves, its weighings off the ULDs accepted, not before its latest reversal.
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
       AND (cargo_phy.packs_taken_back(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id) > 0
         OR cargo_phy.plans_ulds(NEW.tenant_id, NEW.consolidation_id))) THEN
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
       AND NOT (k = 'AIR_CONSOL' AND cargo_phy.plans_ulds(NEW.tenant_id, NEW.consolidation_id)
         AND NOT cargo_phy.off_uld_weighing_open(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id)
         AND NEW.ended_at >= coalesce((SELECT max(r.reversed_at) FROM cargo_phy.reversal_line r JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id
           AND l.execution_id = r.execution_id AND l.line_no = r.line_no WHERE r.tenant_id = NEW.tenant_id AND l.consolidation_id = NEW.consolidation_id
           AND l.shipment_id = NEW.shipment_id), NEW.ended_at)) THEN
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

-- 000010's, but that the refreshed entry of a house of a CLOSED air consolidation that plans ULDs is live too, planning at
-- least the packs still loaded (part or all of what is not loaded leaves, 八.7b 2) and dated not before the house's latest
-- reversal there; a consolidation of loose cargo only still plans exactly the packs loaded; and that no refresh is live
-- while a weighing of its packs off the ULDs is a discrepancy not accepted.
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
       OR prev.successor_no IS DISTINCT FROM e.entry_no OR (cargo_phy.packs_taken_back(e.tenant_id, e.consolidation_id, e.shipment_id) = 0
         AND NOT cargo_phy.plans_ulds(e.tenant_id, e.consolidation_id))
       OR cargo_phy.off_uld_weighing_open(e.tenant_id, e.consolidation_id, e.shipment_id)
       OR e.packs < cargo_phy.live_packs_of_house(e.tenant_id, e.consolidation_id, e.shipment_id)
       OR (e.packs > cargo_phy.live_packs_of_house(e.tenant_id, e.consolidation_id, e.shipment_id)
         AND NOT cargo_phy.plans_ulds(e.tenant_id, e.consolidation_id))
       OR e.packs >= prev.packs
       OR (cargo_phy.plans_ulds(e.tenant_id, e.consolidation_id) AND e.attached_at < coalesce((SELECT max(r.reversed_at) FROM cargo_phy.reversal_line r
         JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
         WHERE r.tenant_id = e.tenant_id AND l.consolidation_id = e.consolidation_id AND l.shipment_id = e.shipment_id), e.attached_at)) THEN
      RAISE EXCEPTION 'cargo_phy: house %/% is refreshed in the closed consolidation % only to the packs still loaded after packs were taken back from the carrier, or when it plans ULDs',
        e.tenant_id, e.shipment_id, e.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_closed_refresh';
    END IF;
    RETURN NULL;
  END IF;
  RAISE EXCEPTION 'cargo_phy: house %/% cannot join consolidation % while it is %', NEW.tenant_id, NEW.shipment_id, NEW.consolidation_id, s
    USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_consolidation_open';
END $fn$;

-- A house of a CLOSED air consolidation that plans ULDs leaves only with every weighing of its packs off a ULD settled,
-- checked again at commit (a weighing written after the entry's end in the same transaction; V2.126's review of the
-- rework, H2).
CREATE FUNCTION cargo_phy.check_leaving_off_uld_weighing() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.end_kind IN ('DETACHED','TRANSFERRED') AND EXISTS (SELECT 1 FROM cargo_phy.consolidation c WHERE c.tenant_id = NEW.tenant_id
       AND c.consolidation_id = NEW.consolidation_id AND c.state = 'CLOSED' AND c.kind = 'AIR_CONSOL')
     AND cargo_phy.off_uld_weighing_open(NEW.tenant_id, NEW.consolidation_id, NEW.shipment_id) THEN
    RAISE EXCEPTION 'cargo_phy: house %/% leaves consolidation % with a weighing of its packs off a ULD not accepted', NEW.tenant_id, NEW.shipment_id,
      NEW.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_off_uld_weighing';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER membership_entry_off_uld_weighing AFTER UPDATE ON cargo_phy.membership_entry DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_leaving_off_uld_weighing();

-- 000015's, but that a consolidation that has planned a ULD, removed since or not, keeps the gate (八.7b 11).
CREATE OR REPLACE FUNCTION cargo_phy.check_tender_load_plan() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  bare text;
BEGIN
  IF NEW.kind <> 'TENDER' OR NEW.state <> 'CLOSED' OR OLD.state = 'CLOSED' OR NOT EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit u
       WHERE u.tenant_id = NEW.tenant_id AND u.consolidation_id = NEW.consolidation_id AND u.kind = 'ULD') THEN
    RETURN NEW;
  END IF;
  SELECT l.shipment_id INTO bare FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id
    AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id AND r.execution_id = l.execution_id
      AND r.line_no = l.line_no), 0)
    AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_house o WHERE o.tenant_id = l.tenant_id AND o.consolidation_id = NEW.consolidation_id
      AND o.shipment_id = l.shipment_id AND o.loose_packs > 0
      AND cargo_phy.load_plan_confirmation_holds(o.tenant_id, o.consolidation_id, o.booking_id, o.confirmation_no)
      AND (SELECT p.confirmed_at FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = o.tenant_id AND p.consolidation_id = o.consolidation_id
        AND p.booking_id = o.booking_id AND p.confirmation_no = o.confirmation_no) <= NEW.closed_at)
    LIMIT 1;
  IF bare IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_phy: tender %/% closes only while a confirmed load plan holds for house %', NEW.tenant_id, NEW.execution_id, bare
      USING ERRCODE = 'check_violation', CONSTRAINT = 'load_execution_tender_load_plan';
  END IF;
  RETURN NEW;
END $fn$;

-- 000016's, but that packs that went to the airline with a hand-over come off the ULD only as taken back (the review of
-- V2.126, M1).
CREATE OR REPLACE FUNCTION cargo_phy.check_build_up_addition() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  l cargo_phy.load_line;
  s text;
  live_packs bigint;
  live_weight bigint;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' THEN
    IF (to_jsonb(NEW)->>'weighed_weight') IS NOT NULL THEN -- only a reversal has the column
      RAISE EXCEPTION 'cargo_phy: only a ULD''s unloaded packs are weighed on their reversal (%/%)', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_weighed';
    END IF;
    RETURN NEW;
  END IF;
  IF TG_TABLE_NAME = 'carrier_load_evidence' THEN
    -- V2.124: the carrier's evidence follows a ULD once its completion in force is handed over, not dated before it
    IF NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) OR NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h
         WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id AND h.handed_over_at <= NEW.recorded_at
           AND h.completion_no = (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
             AND d.execution_id = NEW.execution_id)) THEN
      RAISE EXCEPTION 'cargo_phy: build-up %/% takes carrier evidence once its ULD is handed over, dated not before', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_load_evidence_build_up';
    END IF;
    RETURN NEW;
  END IF;
  IF (x.state = 'CLOSED' OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id))
     AND NOT (TG_TABLE_NAME = 'reversal_line' AND x.state = 'CLOSED' AND cargo_phy.build_up_held(NEW.tenant_id, NEW.execution_id)) THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is completed; nothing is added to it unless it is reopened (%)', NEW.tenant_id, NEW.execution_id, TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = TG_TABLE_NAME || '_build_up';
  END IF;
  IF TG_TABLE_NAME = 'reversal_line' THEN
    -- V2.125: packs are taken back only from a ULD handed over, not before its first hand-over; while the airline holds it,
    -- only taken back
    IF NEW.reason = 'OFFLOADED_BY_FORWARDER' AND NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h JOIN cargo_phy.load_line v
         ON v.tenant_id = h.tenant_id AND v.execution_id = h.execution_id AND v.line_no = NEW.line_no
         WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id AND h.handed_over_at <= NEW.reversed_at
         AND h.handed_over_at >= v.loaded_at) THEN
      RAISE EXCEPTION 'cargo_phy: packs are taken back from ULD %/% only once it was handed over', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_build_up_taken_back';
    END IF;
    -- V2.126's review, M1: packs that went to the airline with a hand-over come off only as taken back
    IF NEW.reason <> 'OFFLOADED_BY_FORWARDER' AND EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h JOIN cargo_phy.load_line v
         ON v.tenant_id = h.tenant_id AND v.execution_id = h.execution_id WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id
         AND v.line_no = NEW.line_no AND h.handed_over_at >= v.loaded_at) THEN
      RAISE EXCEPTION 'cargo_phy: packs of ULD %/% line % went to the airline; they come off only as taken back', NEW.tenant_id, NEW.execution_id,
        NEW.line_no USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_build_up_taken_back';
    END IF;
    SELECT * INTO l FROM cargo_phy.load_line WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id AND line_no = NEW.line_no;
    SELECT l.packs - coalesce(sum(r.packs), 0), l.gross_weight - coalesce(sum(r.gross_weight), 0) INTO live_packs, live_weight
      FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id AND r.line_no = NEW.line_no;
    IF (CASE WHEN NEW.weighed_weight IS NULL THEN NEW.packs <> live_packs OR l.basis <> 'MEASURED' OR NEW.gross_weight <> live_weight
               OR EXISTS (SELECT 1 FROM cargo_phy.reversal_line r WHERE r.tenant_id = NEW.tenant_id AND r.execution_id = NEW.execution_id
                 AND r.line_no = NEW.line_no)
             WHEN NEW.packs < live_packs THEN NEW.gross_weight <> NEW.weighed_weight OR NEW.weighed_weight >= live_weight
             ELSE NEW.packs <> live_packs OR NEW.gross_weight <> live_weight END) THEN
      RAISE EXCEPTION 'cargo_phy: packs unloaded from ULD %/% are weighed: a part takes its weight and leaves the rest, the whole line its live weight '
        '(unweighed only the whole of a line measured by itself, nothing off it yet)', NEW.tenant_id, NEW.execution_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'reversal_line_build_up_weighed';
    END IF;
  END IF;
  IF TG_TABLE_NAME = 'load_line' THEN
    SELECT state INTO s FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR SHARE;
    IF s IS DISTINCT FROM 'CLOSED' OR NEW.loaded_at < (SELECT max(v.written_at) FROM cargo_phy.consolidation_version v
         WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = x.consolidation_id) THEN
      RAISE EXCEPTION 'cargo_phy: consolidation %/% is %; its ULDs are built up once it is CLOSED, after its latest version', NEW.tenant_id,
        x.consolidation_id, s USING ERRCODE = 'check_violation', CONSTRAINT = 'load_line_build_up_frozen';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
