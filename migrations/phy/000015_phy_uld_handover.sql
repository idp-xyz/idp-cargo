-- IDP-Cargo PHY V2.124 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Delivery (V2.124, stage 5; 验收标准_阶段5_打板与ULD.md 八.3, 八.3b): a completed ULD handed to the airline whole, once
-- per completion (build_up_handover), and the loose tender of a consolidation that plans a ULD closed, each only while
-- the booking's load plan confirmation holds by PHY's facts (load_plan_confirmation_holds). From its hand-over a ULD takes
-- the carrier's evidence, not dated before it, and counts as tendered: a consolidation is reconciled once its completed
-- ULDs are handed over. This migration redefines check_build_up_addition, check_reopen_after_build_up and
-- check_build_up_reopen of 000013 (the carrier's evidence, the reconciliation, no rework once handed over; nothing else);
-- 000001 through 000014 are unchanged.
--
-- Only PHY's domain keeps: the booking's capacity, its houses' links and the basis's hash (a delivery checks them with the
-- load plan before its transaction and in it); the database keeps that the latest confirmation of a booking counting the
-- cargo delivered still holds by PHY's facts.

CREATE TABLE cargo_phy.build_up_handover (
 tenant_id text NOT NULL,
 execution_id text NOT NULL,
 completion_no integer NOT NULL,
 evidence_source text NOT NULL CHECK (length(btrim(evidence_source)) BETWEEN 1 AND 64),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 128),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 evidence_occurred_at timestamptz NOT NULL,
 handed_over_by text NOT NULL CHECK (length(btrim(handed_over_by)) > 0),
 handed_over_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, execution_id, completion_no),
 FOREIGN KEY (tenant_id, execution_id, completion_no) REFERENCES cargo_phy.build_up_completion (tenant_id, execution_id, completion_no),
 CONSTRAINT build_up_handover_evidence_time CHECK (evidence_occurred_at <= handed_over_at)
);

-- Whether a booking's confirmation holds by PHY's facts, as the domain's basis counts them: it is the booking's latest;
-- the set is still whole (every booked ULD with cargo counted, one ULD one booking, the sums); each ULD still has the
-- counted completion in force and its unit is still of the booking, on the line and version counted, or of none; each
-- house still has its live entry and planned packs, its packs on build-ups and loose as counted, and no lot of its live
-- loose lines was measured again since the confirmation was entered (the loose weight is the lots' latest measure
-- allotted, which the domain keeps, 八.3c); no hold is placed on an execution not given up with live packs of its houses
-- (the review of V2.124: H1, H2, H4).
CREATE FUNCTION cargo_phy.load_plan_confirmation_holds(p_tenant text, p_consolidation text, p_booking text, p_no integer) RETURNS boolean
  LANGUAGE sql STABLE AS $fn$
  SELECT p_no = (SELECT max(p.confirmation_no) FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = p_tenant
      AND p.consolidation_id = p_consolidation AND p.booking_id = p_booking)
    AND cargo_phy.load_plan_confirmation_why(p_tenant, p_consolidation, p_booking, p_no) IS NULL
    AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_uld u JOIN cargo_phy.load_execution x ON x.tenant_id = u.tenant_id
        AND x.execution_id = u.execution_id
      WHERE u.tenant_id = p_tenant AND u.consolidation_id = p_consolidation AND u.booking_id = p_booking AND u.confirmation_no = p_no
        AND (x.state <> 'CLOSED' OR NOT cargo_phy.build_up_completed(x.tenant_id, x.execution_id)
          OR u.completion_no <> (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = x.tenant_id
            AND d.execution_id = x.execution_id)
          OR EXISTS (SELECT 1 FROM cargo_phy.unit_booking(x.tenant_id, x.consolidation_id, x.load_unit_no) b WHERE b.booking_id IS NOT NULL
            AND (b.booking_id <> p_booking OR b.capacity_line <> u.line_no OR b.capacity_version IS DISTINCT FROM (SELECT p.capacity_version
              FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = p_tenant AND p.consolidation_id = p_consolidation
              AND p.booking_id = p_booking AND p.confirmation_no = p_no)))))
    AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_house o
      WHERE o.tenant_id = p_tenant AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no
        AND (NOT EXISTS (SELECT 1 FROM cargo_phy.membership_entry e WHERE e.tenant_id = p_tenant AND e.shipment_id = o.shipment_id
              AND e.consolidation_id = p_consolidation AND e.end_kind IS NULL AND e.entry_no = o.entry_no AND e.packs = o.planned_packs)
          OR o.uld_packs <> (SELECT s.packs FROM cargo_phy.shipment_live(p_tenant, p_consolidation, o.shipment_id, 'BUILD_UP') s)
          OR o.loose_packs <> (SELECT s.packs FROM cargo_phy.shipment_live(p_tenant, p_consolidation, o.shipment_id, 'TENDER') s)
          OR EXISTS (SELECT 1 FROM cargo_phy.load_line l JOIN cargo_phy.load_execution x ON x.tenant_id = l.tenant_id AND x.execution_id = l.execution_id
              WHERE l.tenant_id = p_tenant AND x.consolidation_id = p_consolidation AND l.shipment_id = o.shipment_id AND x.kind = 'TENDER'
                AND x.state <> 'CANCELLED'
                AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id
                  AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0)
                AND EXISTS (SELECT 1 FROM cargo_phy.measurement_version m WHERE m.tenant_id = l.tenant_id AND m.lot_id = l.lot_id
                  AND m.entered_at > (SELECT p.entered_at FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = p_tenant
                    AND p.consolidation_id = p_consolidation AND p.booking_id = p_booking AND p.confirmation_no = p_no)))))
    AND NOT EXISTS (SELECT 1 FROM cargo_phy.hold_entry h JOIN cargo_phy.load_execution x ON x.tenant_id = h.tenant_id AND x.execution_id = h.execution_id
      WHERE h.tenant_id = p_tenant AND x.consolidation_id = p_consolidation AND h.released_at IS NULL AND x.state <> 'CANCELLED'
        AND EXISTS (SELECT 1 FROM cargo_phy.load_line l JOIN cargo_phy.load_plan_confirmation_house o ON o.tenant_id = l.tenant_id
            AND o.shipment_id = l.shipment_id AND o.consolidation_id = p_consolidation AND o.booking_id = p_booking AND o.confirmation_no = p_no
          WHERE l.tenant_id = h.tenant_id AND l.execution_id = h.execution_id
            AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id
              AND r.execution_id = l.execution_id AND r.line_no = l.line_no), 0)))
$fn$;

-- A hand-over hands over the completion in force of a CLOSED build-up of a CLOSED consolidation, once, it and its receipt
-- dated not before the completion, while the latest confirmation of a booking that counts the ULD with that completion
-- holds (八.3), dated not after the hand-over (the review of V2.124: L3, M1). The
-- execution row is locked first, as every addition to an execution locks it.
CREATE FUNCTION cargo_phy.check_build_up_handover() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  d cargo_phy.build_up_completion;
  s text;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  SELECT state INTO s FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR SHARE;
  SELECT * INTO d FROM cargo_phy.build_up_completion WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id
    AND completion_no = NEW.completion_no;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state <> 'CLOSED' OR s IS DISTINCT FROM 'CLOSED'
     OR NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id)
     OR NEW.completion_no <> (SELECT max(c.completion_no) FROM cargo_phy.build_up_completion c WHERE c.tenant_id = NEW.tenant_id
          AND c.execution_id = NEW.execution_id)
     OR NEW.handed_over_at < d.completed_at OR NEW.evidence_occurred_at < d.completed_at THEN
    RAISE EXCEPTION 'cargo_phy: load execution %/% is no completed ULD of a CLOSED consolidation to hand over now', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_handover_rules';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.load_plan_confirmation_uld u WHERE u.tenant_id = NEW.tenant_id AND u.consolidation_id = x.consolidation_id
       AND u.execution_id = NEW.execution_id AND u.completion_no = NEW.completion_no
       AND cargo_phy.load_plan_confirmation_holds(u.tenant_id, u.consolidation_id, u.booking_id, u.confirmation_no)
       AND (SELECT p.confirmed_at FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id = u.tenant_id AND p.consolidation_id = u.consolidation_id
         AND p.booking_id = u.booking_id AND p.confirmation_no = u.confirmation_no) <= NEW.handed_over_at) THEN
    RAISE EXCEPTION 'cargo_phy: the ULD of %/% is handed over only while a confirmed load plan of its booking holds', NEW.tenant_id, NEW.execution_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_handover_load_plan';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_handover_rules BEFORE INSERT ON cargo_phy.build_up_handover FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_handover();
CREATE TRIGGER build_up_handover_immutable BEFORE UPDATE OR DELETE ON cargo_phy.build_up_handover
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();

-- A tender of an air consolidation that plans a ULD (八.3b) closes only while every house with live packs on it is
-- counted by the latest confirmation of a booking that holds, dated not after the close. It runs after load_execution_rules and _uld, which check
-- and lock the change.
CREATE FUNCTION cargo_phy.check_tender_load_plan() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  bare text;
BEGIN
  IF NEW.kind <> 'TENDER' OR NEW.state <> 'CLOSED' OR OLD.state = 'CLOSED' OR NOT EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit u
       WHERE u.tenant_id = NEW.tenant_id AND u.consolidation_id = NEW.consolidation_id AND u.kind = 'ULD' AND u.status <> 'REMOVED') THEN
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
CREATE TRIGGER load_execution_uld_plan BEFORE UPDATE ON cargo_phy.load_execution FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_tender_load_plan();

-- 000013's, with the hand-over: a ULD takes the carrier's evidence once handed over (nothing else changes).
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
  IF x.state = 'CLOSED' OR cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id) THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is completed; nothing is added to it unless it is reopened (%)', NEW.tenant_id, NEW.execution_id, TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = TG_TABLE_NAME || '_build_up';
  END IF;
  IF TG_TABLE_NAME = 'reversal_line' THEN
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

-- 000013's, with the hand-over: a consolidation is reconciled once its completed ULDs holding cargo are handed over.
CREATE OR REPLACE FUNCTION cargo_phy.check_reopen_after_build_up() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  latest timestamptz;
BEGIN
  IF NEW.change = 'RECONCILED' AND EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id
       AND x.consolidation_id = NEW.consolidation_id AND x.kind = 'BUILD_UP' AND x.state = 'CLOSED'
       AND cargo_phy.live_packs(x.tenant_id, x.execution_id) > 0
       AND NOT EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h WHERE h.tenant_id = x.tenant_id AND h.execution_id = x.execution_id
         AND h.completion_no = (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = x.tenant_id
           AND d.execution_id = x.execution_id))) THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has a completed ULD not handed over; it is not reconciled', NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reconcile_after_handover';
  END IF;
  IF NEW.change <> 'REOPENED' THEN
    RETURN NEW;
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_phy.load_execution x WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id
       AND x.kind = 'BUILD_UP' AND x.state = 'CLOSED') THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% has a ULD built up; it cannot reopen', NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reopen_after_build_up';
  END IF;
  SELECT greatest(max(x.opened_at), max(x.started_at), max(x.cancelled_at),
      max((SELECT max(l.loaded_at) FROM cargo_phy.load_line l WHERE l.tenant_id = x.tenant_id AND l.execution_id = x.execution_id)),
      max((SELECT max(r.reversed_at) FROM cargo_phy.reversal_line r WHERE r.tenant_id = x.tenant_id AND r.execution_id = x.execution_id)),
      max((SELECT max(greatest(h.placed_at, h.released_at)) FROM cargo_phy.hold_entry h
        WHERE h.tenant_id = x.tenant_id AND h.execution_id = x.execution_id)),
      max((SELECT max(b.recorded_at) FROM cargo_phy.build_up_uld b WHERE b.tenant_id = x.tenant_id AND b.execution_id = x.execution_id)),
      max((SELECT max(k.checked_at) FROM cargo_phy.build_up_check k WHERE k.tenant_id = x.tenant_id AND k.execution_id = x.execution_id)),
      max((SELECT max(greatest(w.weighed_at, w.accepted_at)) FROM cargo_phy.build_up_weighing w
        WHERE w.tenant_id = x.tenant_id AND w.execution_id = x.execution_id)),
      max((SELECT max(d.completed_at) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = x.tenant_id AND d.execution_id = x.execution_id)),
      max((SELECT max(r.reopened_at) FROM cargo_phy.build_up_reopen r WHERE r.tenant_id = x.tenant_id AND r.execution_id = x.execution_id)))
    INTO latest FROM cargo_phy.load_execution x
    WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id AND x.kind = 'BUILD_UP';
  IF NEW.written_at < latest THEN
    RAISE EXCEPTION 'cargo_phy: version % of consolidation %/% is dated before its build-up', NEW.version_no, NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_reopen_after_build_up_time';
  END IF;
  RETURN NEW;
END $fn$;

-- 000013's, but that a completion handed over is not reopened for rework (the review of V2.124, H3): the ULD is taken
-- back from the airline first (V2.125).
CREATE OR REPLACE FUNCTION cargo_phy.check_build_up_reopen() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  x cargo_phy.load_execution;
  s text;
BEGIN
  SELECT * INTO x FROM cargo_phy.load_execution WHERE tenant_id = NEW.tenant_id AND execution_id = NEW.execution_id FOR UPDATE;
  SELECT state INTO s FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = x.consolidation_id FOR SHARE;
  IF x.kind IS DISTINCT FROM 'BUILD_UP' OR x.state <> 'CLOSED' OR s IS DISTINCT FROM 'CLOSED'
     OR NOT cargo_phy.build_up_completed(NEW.tenant_id, NEW.execution_id)
     OR NEW.completion_no <> (SELECT max(d.completion_no) FROM cargo_phy.build_up_completion d WHERE d.tenant_id = NEW.tenant_id
          AND d.execution_id = NEW.execution_id)
     OR EXISTS (SELECT 1 FROM cargo_phy.carrier_load_evidence e WHERE e.tenant_id = NEW.tenant_id AND e.execution_id = NEW.execution_id)
     OR EXISTS (SELECT 1 FROM cargo_phy.build_up_handover h WHERE h.tenant_id = NEW.tenant_id AND h.execution_id = NEW.execution_id
          AND h.completion_no = NEW.completion_no)
     OR NEW.tag_reference IS DISTINCT FROM x.close_evidence_reference OR NEW.tag_sha256 IS DISTINCT FROM x.close_evidence_sha256
     OR NEW.tag_occurred_at IS DISTINCT FROM x.close_evidence_occurred_at OR NEW.closed_by IS DISTINCT FROM x.closed_by
     OR NEW.closed_at IS DISTINCT FROM x.closed_at OR NEW.closed_entered_at IS DISTINCT FROM x.closed_entered_at THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% reopens its completion in force while it is CLOSED, its consolidation CLOSED, not handed over, nothing with the carrier, '
      'keeping its close facts', NEW.tenant_id, NEW.execution_id USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_reopen_rules';
  END IF;
  RETURN NEW;
END $fn$;

DO $rls$
BEGIN
  ALTER TABLE cargo_phy.build_up_handover ENABLE ROW LEVEL SECURITY;
  ALTER TABLE cargo_phy.build_up_handover FORCE ROW LEVEL SECURITY;
  CREATE POLICY tenant_isolation ON cargo_phy.build_up_handover USING (tenant_id = current_setting('app.tenant_id',true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
END $rls$;
