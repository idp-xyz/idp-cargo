-- IDP-Cargo CUS (V2.201) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- 验收标准_阶段12_试点准备.md 九 3 (the owner's decision of 2026-12-27): once customs has the shipment's export declaration, a change or
-- a deletion of a house manifest filed is handed over with its change application, before the time limit too (Order 172,
-- article 30). 000004 asks for it after the time limit only.
--   * export_declared reads whether customs has the declaration, as the domain's Clearance.Declared: a receipt of the
--     shipment's case (not cancelled) that is not disputed, checked already or not, other than a rejection or a withdrawal
--     approved; of a hand-over still with the broker; of an exporter's case, with no return verified of the same number at or
--     after it (of any number, when it states none);
--   * manifest_submission.no_later_than (九 2): of a hand-over made while the time limit was not known (a booking without its CY
--     cut-off), the latest the limit could be; the filing's limit is not later than it afterwards, whatever becomes of the
--     house or its booking (十八 1), as the domain's FilingLimit;
--   * check_manifest_submission is 000004's, redefined whole, with the first rule before the time limit's and the time limit
--     so bounded; check_manifest_submission_change is 000004's with the new column among those that never change.
-- No row changes: a hand-over recorded before keeps what it was recorded with, and none has a no_later_than.
-- Locks: ACCESS EXCLUSIVE on manifest_submission while the column and its check are added (its rows are read once).

ALTER TABLE cargo_cus.manifest_submission ADD COLUMN no_later_than timestamptz,
  ADD CONSTRAINT manifest_submission_no_later_than CHECK (no_later_than IS NULL OR deadline_at IS NULL);

CREATE FUNCTION cargo_cus.export_declared(p_tenant text, p_shipment text) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT EXISTS (SELECT 1 FROM cargo_cus.customs_case c JOIN cargo_cus.customs_receipt r ON r.tenant_id = c.tenant_id AND r.case_id = c.case_id
      LEFT JOIN cargo_cus.filing_submission s ON s.tenant_id = r.tenant_id AND s.submission_id = r.submission_id
    WHERE c.tenant_id = p_tenant AND c.shipment_id = p_shipment AND c.status <> 'CANCELLED' AND r.kind NOT IN ('REJECTED','WITHDRAWAL_APPROVED')
      AND NOT EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'DISPUTED')
      AND CASE WHEN r.submission_id IS NOT NULL THEN s.status IN ('SENT','ACKNOWLEDGED','UNKNOWN')
        ELSE NOT EXISTS (SELECT 1 FROM cargo_cus.customs_receipt e WHERE e.tenant_id = r.tenant_id AND e.case_id = r.case_id
          AND e.kind IN ('REJECTED','WITHDRAWAL_APPROVED') AND e.source <> 'CUSTOMER' AND e.customs_at >= r.customs_at
          AND (r.declaration_no IS NULL OR e.declaration_no = r.declaration_no)
          AND (SELECT k.outcome FROM cargo_cus.receipt_check k WHERE k.tenant_id = e.tenant_id AND k.receipt_id = e.receipt_id
               ORDER BY k.check_no DESC LIMIT 1) = 'VERIFIED') END)
$fn$;

CREATE OR REPLACE FUNCTION cargo_cus.check_manifest_submission() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  m cargo_cus.house_manifest;
  v cargo_cus.manifest_version;
  v_then cargo_cus.filing_capability_version;
  v_now cargo_cus.filing_capability_version;
  t_now timestamptz;
  t_then timestamptz;
  filing_limit timestamptz;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO m FROM cargo_cus.house_manifest WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id FOR UPDATE;
  SELECT * INTO v FROM cargo_cus.manifest_version WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id ORDER BY version DESC LIMIT 1;
  IF NEW.status NOT IN ('SENT','BLOCKED') OR m.status IS DISTINCT FROM 'OPEN' OR m.level IS DISTINCT FROM 'L1' OR v.version IS DISTINCT FROM NEW.version
     OR v.status IS DISTINCT FROM 'PREPARED' OR EXISTS (SELECT 1 FROM cargo_cus.manifest_submission e WHERE e.tenant_id = NEW.tenant_id
       AND e.manifest_id = NEW.manifest_id AND e.version = NEW.version AND (e.status = 'RETURNED'
         OR EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt rr WHERE rr.tenant_id = e.tenant_id AND rr.submission_id = e.submission_id AND rr.kind = 'RETURNED'
           AND EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = rr.tenant_id AND k.receipt_id = rr.receipt_id AND k.outcome = 'VERIFIED')
           AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = rr.tenant_id AND k.receipt_id = rr.receipt_id AND k.outcome = 'DISPUTED')
           AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt ra WHERE ra.tenant_id = e.tenant_id AND ra.submission_id = e.submission_id
             AND ra.kind = 'ACCEPTED' AND ra.customs_at > rr.customs_at
             AND EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = ra.tenant_id AND k.receipt_id = ra.receipt_id AND k.outcome = 'VERIFIED')
             AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = ra.tenant_id AND k.receipt_id = ra.receipt_id
               AND k.outcome = 'DISPUTED'))))) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is of the latest version, prepared and never returned, of an open L1 house manifest', NEW.tenant_id,
      NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_of_version';
  END IF;
  IF NEW.status = 'SENT' AND EXISTS (SELECT 1 FROM cargo_cus.manifest_submission e WHERE e.tenant_id = NEW.tenant_id AND e.manifest_id = NEW.manifest_id
       AND e.status IN ('SENT','ACKNOWLEDGED','UNKNOWN') AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt r WHERE r.tenant_id = e.tenant_id
         AND r.submission_id = e.submission_id
         AND EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'VERIFIED')
         AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'DISPUTED'))) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is sent while another of its house manifest waits for the transmitter''s or customs'' answer',
      NEW.tenant_id, NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_pending';
  END IF;
  IF NEW.sent_at < v.prepared_at OR EXISTS (SELECT 1 FROM cargo_cus.manifest_submission e WHERE e.tenant_id = NEW.tenant_id
       AND e.manifest_id = NEW.manifest_id AND e.submission_id <> NEW.submission_id AND (e.sent_at > NEW.sent_at
         OR EXISTS (SELECT 1 FROM cargo_cus.manifest_submission_outcome o WHERE o.tenant_id = e.tenant_id AND o.submission_id = e.submission_id
           AND o.recorded_at > NEW.sent_at))) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is dated before its version was prepared, or before what became of an earlier hand-over',
      NEW.tenant_id, NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_time';
  END IF;
  IF NEW.status = 'SENT' AND NEW.change_situation IS NULL AND EXISTS (SELECT 1 FROM cargo_cus.manifest_submission e JOIN cargo_cus.manifest_version ev
       ON ev.tenant_id = e.tenant_id AND ev.manifest_id = e.manifest_id AND ev.version = e.version WHERE e.tenant_id = NEW.tenant_id
       AND e.manifest_id = NEW.manifest_id AND e.status NOT IN ('BLOCKED','FAILED') AND ev.purpose = 'FILE') THEN
    -- V2.201: no receipt of the shipment's customs case is recorded or checked meanwhile
    PERFORM 1 FROM cargo_cus.customs_case c WHERE c.tenant_id = m.tenant_id AND c.shipment_id = m.shipment_id AND c.status <> 'CANCELLED' FOR NO KEY UPDATE;
    IF cargo_cus.export_declared(m.tenant_id, m.shipment_id) THEN
      RAISE EXCEPTION 'cargo_cus: hand-over %/% changes a filing of goods declared for export without the change application', NEW.tenant_id,
        NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_change_application';
    END IF;
    -- the first limit recorded that is not later than the latest it could be at an earlier hand-over; without one, the
    -- earliest of now's and of what the hand-overs recorded as the latest (V2.201)
    SELECT e.deadline_at INTO filing_limit FROM cargo_cus.manifest_submission e WHERE e.tenant_id = NEW.tenant_id AND e.manifest_id = NEW.manifest_id
      AND e.status NOT IN ('BLOCKED','FAILED') AND e.deadline_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_submission p
        WHERE p.tenant_id = e.tenant_id AND p.manifest_id = e.manifest_id AND p.status NOT IN ('BLOCKED','FAILED') AND p.no_later_than < e.deadline_at
          AND (p.sent_at, p.entered_at, p.submission_id) < (e.sent_at, e.entered_at, e.submission_id))
      ORDER BY e.sent_at, e.entered_at, e.submission_id LIMIT 1;
    IF filing_limit IS NULL THEN
      SELECT least(NEW.deadline_at, NEW.no_later_than, min(p.no_later_than)) INTO filing_limit FROM cargo_cus.manifest_submission p
        WHERE p.tenant_id = NEW.tenant_id AND p.manifest_id = NEW.manifest_id AND p.status NOT IN ('BLOCKED','FAILED');
    END IF;
    IF filing_limit IS NOT NULL AND greatest(NEW.sent_at, NEW.entered_at) > filing_limit THEN
      RAISE EXCEPTION 'cargo_cus: hand-over %/% changes a filing after its time limit (%) without the change application', NEW.tenant_id,
        NEW.submission_id, filing_limit USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_change_application';
    END IF;
  END IF;
  IF NEW.status = 'SENT' THEN
    PERFORM pg_advisory_xact_lock_shared(hashtextextended(concat_ws(chr(31), 'cargo_cus.filing_capability', m.tenant_id, m.legal_entity_id, 'HOUSE_MANIFEST'), 0));
    t_now := clock_timestamp();
    t_then := least(NEW.sent_at, t_now);
    SELECT * INTO v_then FROM cargo_cus.filing_capability_version WHERE tenant_id = m.tenant_id AND legal_entity_id = m.legal_entity_id
      AND filing_kind = 'HOUSE_MANIFEST' AND recorded_at <= t_then ORDER BY version DESC LIMIT 1;
    SELECT * INTO v_now FROM cargo_cus.filing_capability_version WHERE tenant_id = m.tenant_id AND legal_entity_id = m.legal_entity_id
      AND filing_kind = 'HOUSE_MANIFEST' ORDER BY version DESC LIMIT 1;
    IF v_then.version IS DISTINCT FROM NEW.capability_version OR v_then.status IS DISTINCT FROM 'ACTIVE' OR v_now.status IS DISTINCT FROM 'ACTIVE'
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.filing_capability_broker b WHERE b.tenant_id = m.tenant_id AND b.legal_entity_id = m.legal_entity_id
         AND b.filing_kind = 'HOUSE_MANIFEST' AND b.version = v_then.version AND b.party_id = NEW.transmitter_party_id
         AND b.customs_code = NEW.transmitter_code AND b.valid_from <= t_then AND (b.valid_until IS NULL OR t_then < b.valid_until))
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.filing_capability_broker b WHERE b.tenant_id = m.tenant_id AND b.legal_entity_id = m.legal_entity_id
         AND b.filing_kind = 'HOUSE_MANIFEST' AND b.version = v_now.version AND b.party_id = NEW.transmitter_party_id
         AND b.valid_from <= t_now AND (b.valid_until IS NULL OR t_now < b.valid_until)) THEN
      RAISE EXCEPTION 'cargo_cus: transmitter % of hand-over %/% is not one the house manifest capability lists as valid, at its time (version %) and now (version %)',
        NEW.transmitter_party_id, NEW.tenant_id, NEW.submission_id, v_then.version, v_now.version
        USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_transmitter_in_force';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;

-- A hand-over changes its status only (000004's, with no_later_than).
CREATE OR REPLACE FUNCTION cargo_cus.check_manifest_submission_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (NEW.tenant_id, NEW.submission_id, NEW.manifest_id, NEW.version, NEW.transmitter_party_id, NEW.transmitter_code, NEW.capability_version, NEW.pdf_sha256,
      NEW.block_reason, NEW.deadline_at, NEW.deadline_source, NEW.no_later_than, NEW.change_situation, NEW.change_evidence_reference,
      NEW.change_evidence_sha256, NEW.sent_by, NEW.sent_at, NEW.entered_at)
     IS DISTINCT FROM (OLD.tenant_id, OLD.submission_id, OLD.manifest_id, OLD.version, OLD.transmitter_party_id, OLD.transmitter_code, OLD.capability_version,
      OLD.pdf_sha256, OLD.block_reason, OLD.deadline_at, OLD.deadline_source, OLD.no_later_than, OLD.change_situation, OLD.change_evidence_reference,
      OLD.change_evidence_sha256, OLD.sent_by, OLD.sent_at, OLD.entered_at) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% changes only its status', OLD.tenant_id, OLD.submission_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_frozen';
  END IF;
  RETURN NEW;
END $fn$;
