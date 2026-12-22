-- IDP-Cargo CUS (V2.150) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Customs' receipts, their checks and the release evidence (验收标准_阶段7_报关与舱单.md 六 V2.150, 十一):
--   * a receipt (accepted, rejected, inspection, held, released, cleared, an amendment approved or refused, a withdrawal
--     approved) is of a broker case's hand-over, or of an exporter's case itself (an official document uploaded, or
--     what the customer says); it is never changed or deleted, and a case's source and message number name one receipt;
--   * a receipt's checks are added, never changed: verified (a second person, not who recorded it, for a release, an
--     inspection, a hold and any official document uploaded), the numbers not matching (at recording), disputed (with
--     its reason; final); what the customer says is never checked;
--   * a rejection or a withdrawal verified, not older than the hand-over's acceptance, release or clearance, returns the
--     hand-over (outcome RETURNED): it no longer holds its version, which may be followed by the next and handed over
--     again; a receipt that returned a hand-over is not disputed;
--   * the release evidence of a shipment is versions, never changed: released (on verified, undisputed release or
--     clearance receipts of its case) and revoked (with its reason, on the receipt or the hand-over that took it back) in
--     turn; a hand-over sent while it is in force revokes it in the same transaction (the owner's decision of 2026-12-22,
--     十二 1);
--   * a hand-over customs answered (with receipts) is not failed; a version customs returned is not handed over again;
--   * an exporter's case's receipts, other than the customer's word, state the declaration's number: each number is a
--     filing (十二 2);
--   * a case handed over or with receipts is not cancelled.
-- What only the domain keeps: which receipts move a hand-over's status (the highest of its acceptance, release and
-- clearance, never back), when a hold is lifted, and that the release evidence is issued exactly when every filing of
-- the case (withdrawn ones aside) is released and none is held, re-issued when a receipt it rests on is disputed and
-- another still releases, and issued again when the hand-over that revoked it fails.
-- 000001 and 000002 are unchanged; check_submission_outcomes (000002's) is redefined here whole, with RETURNED.
-- Locks: new tables; command_receipt's result type check, filing_submission's status check and submission_outcome's
-- outcome check are replaced (an ACCESS EXCLUSIVE lock on each of those tables, briefly).

ALTER TABLE cargo_cus.command_receipt DROP CONSTRAINT command_receipt_result_type,
  ADD CONSTRAINT command_receipt_result_type CHECK (result_type IN ('Capability','Case','Declaration','Blocked','CustomsReceipt'));
ALTER TABLE cargo_cus.filing_submission DROP CONSTRAINT filing_submission_status_check,
  ADD CONSTRAINT filing_submission_status_check CHECK (status IN ('SENT','ACKNOWLEDGED','FAILED','UNKNOWN','BLOCKED','RETURNED'));
ALTER TABLE cargo_cus.submission_outcome DROP CONSTRAINT submission_outcome_outcome_check,
  ADD CONSTRAINT submission_outcome_outcome_check CHECK (outcome IN ('ACKNOWLEDGED','FAILED','UNKNOWN','NOT_RECEIVED','RETURNED'));

CREATE TABLE cargo_cus.customs_receipt (
 tenant_id text NOT NULL,
 receipt_id text NOT NULL CHECK (receipt_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
 case_id text NOT NULL,
 declaration_id text,
 submission_id text,
 kind text NOT NULL CHECK (kind IN ('ACCEPTED','REJECTED','INSPECTION','HELD','RELEASED','CLEARED','AMENDMENT_APPROVED','AMENDMENT_REFUSED',
   'WITHDRAWAL_APPROVED')),
 source text NOT NULL CHECK (source IN ('BROKER','CARRIER','OFFICIAL_UPLOAD','CUSTOMER')),
 message_id text NOT NULL CHECK (length(btrim(message_id)) BETWEEN 1 AND 128),
 customs_at timestamptz NOT NULL,
 unified_no text CHECK (unified_no ~ '^[0-9A-Z]{1,32}$'),
 declaration_no text CHECK (declaration_no ~ '^[0-9]{18}$'),
 bill_no text CHECK (length(btrim(bill_no)) BETWEEN 1 AND 64),
 evidence_reference text CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 received_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, receipt_id),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_cus.customs_case (tenant_id, case_id),
 FOREIGN KEY (tenant_id, submission_id) REFERENCES cargo_cus.filing_submission (tenant_id, submission_id),
 -- an acceptance states the declaration's number; a rejection or a refused amendment its reason; a receipt other than
 -- the customer's word names its evidence; a broker's or a carrier's states the bill; a hand-over is named with its
 -- declaration
 CONSTRAINT customs_receipt_content CHECK ((kind <> 'ACCEPTED' OR declaration_no IS NOT NULL)
   AND (kind NOT IN ('REJECTED','AMENDMENT_REFUSED') OR reason IS NOT NULL)
   AND (source = 'CUSTOMER' OR (evidence_reference IS NOT NULL AND evidence_sha256 IS NOT NULL))
   AND (source NOT IN ('BROKER','CARRIER') OR bill_no IS NOT NULL)
   AND ((declaration_id IS NULL) = (submission_id IS NULL)))
);
-- A case's source and message number name one receipt: recorded again, the first is answered.
CREATE UNIQUE INDEX customs_receipt_message ON cargo_cus.customs_receipt (tenant_id, case_id, source, message_id);
CREATE INDEX customs_receipt_of_submission ON cargo_cus.customs_receipt (tenant_id, submission_id) WHERE submission_id IS NOT NULL;

CREATE TABLE cargo_cus.receipt_check (
 tenant_id text NOT NULL,
 receipt_id text NOT NULL,
 check_no integer NOT NULL CHECK (check_no > 0),
 outcome text NOT NULL CHECK (outcome IN ('VERIFIED','NOT_MATCHED','DISPUTED')),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
 checked_by text NOT NULL CHECK (length(btrim(checked_by)) > 0),
 checked_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, receipt_id, check_no),
 FOREIGN KEY (tenant_id, receipt_id) REFERENCES cargo_cus.customs_receipt (tenant_id, receipt_id),
 CONSTRAINT receipt_check_reason CHECK ((outcome = 'VERIFIED') = (reason IS NULL))
);

CREATE TABLE cargo_cus.release_evidence (
 tenant_id text NOT NULL,
 shipment_id text NOT NULL,
 version integer NOT NULL CHECK (version > 0),
 case_id text NOT NULL,
 status text NOT NULL CHECK (status IN ('RELEASED','REVOKED')),
 level text NOT NULL CHECK (level IN ('L0','L1')),
 receipt_ids text[] NOT NULL CHECK (cardinality(receipt_ids) <= 100),
 submission_id text,
 declaration_numbers text[] NOT NULL DEFAULT '{}' CHECK (cardinality(declaration_numbers) <= 100),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
 issued_by text NOT NULL CHECK (length(btrim(issued_by)) > 0),
 issued_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, shipment_id, version),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_cus.customs_case (tenant_id, case_id),
 FOREIGN KEY (tenant_id, submission_id) REFERENCES cargo_cus.filing_submission (tenant_id, submission_id),
 CONSTRAINT release_evidence_reason CHECK ((status = 'REVOKED') = (reason IS NOT NULL)),
 -- released on receipts; revoked on the receipts or the hand-over that took it back
 CONSTRAINT release_evidence_cause CHECK ((status = 'RELEASED' AND cardinality(receipt_ids) >= 1 AND submission_id IS NULL)
   OR (status = 'REVOKED' AND (cardinality(receipt_ids) >= 1 OR submission_id IS NOT NULL)))
);

DO $immutable$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['customs_receipt','receipt_check','release_evidence'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_cus.%I FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change()', tbl || '_immutable', tbl);
  END LOOP;
END $immutable$;

-- A receipt is of a case not cancelled: of a broker case's hand-over (of one of its declarations, neither blocked nor
-- failed: the hand-over's row is held, so that it is not failed meanwhile), or of an exporter's case itself, from an
-- official document uploaded (stating the declaration's number) or the customer's word. It is not received before
-- customs' time, nor before its case opened; customs' time on it is not before its hand-over was sent.
CREATE FUNCTION cargo_cus.check_customs_receipt() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_cus.customs_case;
  s cargo_cus.filing_submission;
  d cargo_cus.export_declaration;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO c FROM cargo_cus.customs_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR SHARE;
  IF NEW.submission_id IS NOT NULL THEN
    SELECT * INTO s FROM cargo_cus.filing_submission WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id FOR SHARE;
    SELECT * INTO d FROM cargo_cus.export_declaration WHERE tenant_id = NEW.tenant_id AND declaration_id = s.declaration_id;
  END IF;
  IF c.status IS DISTINCT FROM 'OPEN' AND c.status IS DISTINCT FROM 'IN_PROGRESS'
     OR (c.filer = 'BROKER' AND (NEW.submission_id IS NULL OR s.declaration_id IS DISTINCT FROM NEW.declaration_id
         OR d.case_id IS DISTINCT FROM NEW.case_id OR s.status IN ('BLOCKED','FAILED')))
     OR (c.filer = 'EXPORTER' AND (NEW.submission_id IS NOT NULL OR NEW.source NOT IN ('OFFICIAL_UPLOAD','CUSTOMER')
         OR (NEW.source <> 'CUSTOMER' AND NEW.declaration_no IS NULL))) THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% is of a hand-over of case % (not blocked or failed), or of an exporter''s case from an official document or the customer',
      NEW.tenant_id, NEW.receipt_id, NEW.case_id USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_receipt_of_case';
  END IF;
  IF NEW.customs_at > NEW.received_at OR NEW.received_at < c.opened_at OR NEW.customs_at < s.sent_at THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% is received at or after customs'' time and not before its case opened; customs'' time is not before its hand-over was sent',
      NEW.tenant_id, NEW.receipt_id USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_receipt_time';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER customs_receipt_checked BEFORE INSERT ON cargo_cus.customs_receipt FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_customs_receipt();

-- A check follows the last of its receipt, not dated before it nor before the receipt was received. The customer's word
-- is never checked; nothing follows a dispute, and only a dispute follows a verification; the numbers not matching is
-- the first check, by who recorded the receipt; a release, an inspection, a hold and any official document uploaded
-- are verified by another person; a receipt that returned a hand-over is not disputed. Its writers hold the case's row,
-- as the writers of a returned hand-over and of the release evidence do.
CREATE FUNCTION cargo_cus.check_receipt_check() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  r cargo_cus.customs_receipt;
  last cargo_cus.receipt_check;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO r FROM cargo_cus.customs_receipt WHERE tenant_id = NEW.tenant_id AND receipt_id = NEW.receipt_id;
  PERFORM 1 FROM cargo_cus.customs_case WHERE tenant_id = r.tenant_id AND case_id = r.case_id FOR NO KEY UPDATE;
  SELECT * INTO last FROM cargo_cus.receipt_check WHERE tenant_id = NEW.tenant_id AND receipt_id = NEW.receipt_id ORDER BY check_no DESC LIMIT 1;
  IF NEW.check_no <> coalesce(last.check_no, 0) + 1 OR NEW.checked_at < r.received_at OR NEW.checked_at < last.checked_at THEN
    RAISE EXCEPTION 'cargo_cus: check % of receipt %/% follows the last, not dated before it nor before the receipt was received', NEW.check_no,
      NEW.tenant_id, NEW.receipt_id USING ERRCODE = 'check_violation', CONSTRAINT = 'receipt_check_next';
  END IF;
  IF r.source = 'CUSTOMER' OR last.outcome = 'DISPUTED' OR (last.outcome = 'VERIFIED' AND NEW.outcome <> 'DISPUTED')
     OR (NEW.outcome = 'NOT_MATCHED' AND (NEW.check_no <> 1 OR NEW.checked_by <> r.recorded_by)) THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% does not take a check % after %', NEW.tenant_id, NEW.receipt_id, NEW.outcome, coalesce(last.outcome, 'none')
      USING ERRCODE = 'check_violation', CONSTRAINT = 'receipt_check_order';
  END IF;
  IF NEW.outcome = 'VERIFIED' AND (r.kind IN ('RELEASED','INSPECTION','HELD') OR r.source = 'OFFICIAL_UPLOAD') AND NEW.checked_by = r.recorded_by THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% is verified by another person than who recorded it', NEW.tenant_id, NEW.receipt_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'receipt_check_second_person';
  END IF;
  IF NEW.outcome = 'DISPUTED' AND EXISTS (SELECT 1 FROM cargo_cus.submission_outcome o WHERE o.tenant_id = r.tenant_id AND o.submission_id = r.submission_id
       AND o.outcome = 'RETURNED' AND o.evidence_reference = r.receipt_id) THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% returned its hand-over and is not disputed', NEW.tenant_id, NEW.receipt_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'receipt_check_returned';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER receipt_check_checked BEFORE INSERT ON cargo_cus.receipt_check FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_receipt_check();

-- A hand-over customs answered (with receipts) is not failed, nor found not received: its row is held against a receipt
-- written meanwhile. A hand-over is returned by the rejection or the withdrawal it names, of it, verified and not
-- disputed, and not older by customs' time than an acceptance, a release or a clearance of it that counts; the case's
-- row is held against a check written meanwhile.
CREATE FUNCTION cargo_cus.check_outcome_customs() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  r cargo_cus.customs_receipt;
BEGIN
  IF NEW.outcome IN ('FAILED','NOT_RECEIVED') THEN
    PERFORM 1 FROM cargo_cus.filing_submission WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id FOR NO KEY UPDATE;
    IF EXISTS (SELECT 1 FROM cargo_cus.customs_receipt e WHERE e.tenant_id = NEW.tenant_id AND e.submission_id = NEW.submission_id) THEN
      RAISE EXCEPTION 'cargo_cus: hand-over %/% has customs'' receipts and is not failed', NEW.tenant_id, NEW.submission_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'submission_outcome_answered';
    END IF;
  END IF;
  IF NEW.outcome <> 'RETURNED' THEN
    RETURN NEW;
  END IF;
  SELECT * INTO r FROM cargo_cus.customs_receipt WHERE tenant_id = NEW.tenant_id AND receipt_id = NEW.evidence_reference;
  PERFORM 1 FROM cargo_cus.customs_case WHERE tenant_id = r.tenant_id AND case_id = r.case_id FOR NO KEY UPDATE;
  IF r.submission_id IS DISTINCT FROM NEW.submission_id OR r.kind NOT IN ('REJECTED','WITHDRAWAL_APPROVED')
     OR NOT EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'VERIFIED')
     OR EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'DISPUTED')
     OR EXISTS (SELECT 1 FROM cargo_cus.customs_receipt e WHERE e.tenant_id = r.tenant_id AND e.submission_id = r.submission_id
       AND e.kind IN ('ACCEPTED','RELEASED','CLEARED') AND e.customs_at > r.customs_at
       AND EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = e.tenant_id AND k.receipt_id = e.receipt_id AND k.outcome = 'VERIFIED')
       AND NOT EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = e.tenant_id AND k.receipt_id = e.receipt_id AND k.outcome = 'DISPUTED')) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is returned by a verified rejection or withdrawal of it, not older than what customs accepted, released or cleared of it',
      NEW.tenant_id, NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'submission_outcome_returned';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER submission_outcome_customs BEFORE INSERT ON cargo_cus.submission_outcome FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_outcome_customs();

-- A version customs returned (rejected, or its withdrawal approved) is not handed over again: the next is.
CREATE FUNCTION cargo_cus.check_submission_not_returned() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF EXISTS (SELECT 1 FROM cargo_cus.filing_submission e WHERE e.tenant_id = NEW.tenant_id AND e.declaration_id = NEW.declaration_id
       AND e.version = NEW.version AND e.status = 'RETURNED') THEN
    RAISE EXCEPTION 'cargo_cus: version % of declaration %/% was returned by customs and is not handed over again', NEW.version, NEW.tenant_id,
      NEW.declaration_id USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_not_returned';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER filing_submission_not_returned BEFORE INSERT ON cargo_cus.filing_submission FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_submission_not_returned();

-- At commit: a hand-over sent leaves its shipment's release evidence not in force (十二 1: revoked in its transaction).
CREATE FUNCTION cargo_cus.check_submission_revokes_release() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF (SELECT e.status FROM cargo_cus.release_evidence e JOIN cargo_cus.export_declaration d ON d.tenant_id = e.tenant_id AND d.shipment_id = e.shipment_id
      WHERE d.tenant_id = NEW.tenant_id AND d.declaration_id = NEW.declaration_id ORDER BY e.version DESC LIMIT 1) = 'RELEASED' THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is sent while its shipment''s release evidence is in force', NEW.tenant_id, NEW.submission_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_release_revoked';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER filing_submission_release_revoked AFTER INSERT ON cargo_cus.filing_submission DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW WHEN (NEW.status = 'SENT') EXECUTE FUNCTION cargo_cus.check_submission_revokes_release();

-- 000002's fold, redefined whole: a hand-over the broker may hold (sent, acknowledged, no answer) is returned.
CREATE OR REPLACE FUNCTION cargo_cus.check_submission_outcomes() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  s cargo_cus.filing_submission;
  o cargo_cus.submission_outcome;
  st text;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO s FROM cargo_cus.filing_submission WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id;
  st := CASE WHEN s.status = 'BLOCKED' THEN 'BLOCKED' ELSE 'SENT' END;
  FOR o IN SELECT * FROM cargo_cus.submission_outcome WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id ORDER BY outcome_no LOOP
    st := CASE
      WHEN st IN ('SENT','UNKNOWN') AND o.outcome = 'ACKNOWLEDGED' THEN 'ACKNOWLEDGED'
      WHEN st IN ('SENT','UNKNOWN') AND o.outcome = 'FAILED' THEN 'FAILED'
      WHEN st = 'SENT' AND o.outcome = 'UNKNOWN' THEN 'UNKNOWN'
      WHEN st = 'UNKNOWN' AND o.outcome = 'NOT_RECEIVED' THEN 'FAILED'
      WHEN st IN ('SENT','ACKNOWLEDGED','UNKNOWN') AND o.outcome = 'RETURNED' THEN 'RETURNED'
      ELSE 'INVALID' END;
  END LOOP;
  IF st IS DISTINCT FROM s.status THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is % but its outcomes lead to %', NEW.tenant_id, NEW.submission_id, s.status, st
      USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_outcomes';
  END IF;
  RETURN NULL;
END $fn$;

-- A release evidence version follows the last of its shipment, released and revoked in turn, not dated before it; it is
-- of the shipment's case, not cancelled, at its level; it rests on receipts of that case (a released one on verified,
-- undisputed releases or clearances), or a revoked one on a hand-over of its declarations. Its writers hold the case's
-- row.
CREATE FUNCTION cargo_cus.check_release_evidence() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_cus.customs_case;
  last cargo_cus.release_evidence;
  id text;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO c FROM cargo_cus.customs_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR NO KEY UPDATE;
  IF c.shipment_id IS DISTINCT FROM NEW.shipment_id OR c.status = 'CANCELLED' OR c.level IS DISTINCT FROM NEW.level THEN
    RAISE EXCEPTION 'cargo_cus: release evidence %/% version % is of the shipment''s case, not cancelled, at its level', NEW.tenant_id, NEW.shipment_id,
      NEW.version USING ERRCODE = 'check_violation', CONSTRAINT = 'release_evidence_of_case';
  END IF;
  SELECT * INTO last FROM cargo_cus.release_evidence WHERE tenant_id = NEW.tenant_id AND shipment_id = NEW.shipment_id ORDER BY version DESC LIMIT 1;
  IF NEW.version <> coalesce(last.version, 0) + 1 OR NEW.status = coalesce(last.status, 'REVOKED') OR NEW.issued_at < last.issued_at THEN
    RAISE EXCEPTION 'cargo_cus: release evidence %/% version % follows the last, released and revoked in turn, not dated before it', NEW.tenant_id,
      NEW.shipment_id, NEW.version USING ERRCODE = 'check_violation', CONSTRAINT = 'release_evidence_next';
  END IF;
  IF NEW.submission_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_cus.filing_submission s JOIN cargo_cus.export_declaration d
       ON d.tenant_id = s.tenant_id AND d.declaration_id = s.declaration_id WHERE s.tenant_id = NEW.tenant_id AND s.submission_id = NEW.submission_id
       AND d.case_id = NEW.case_id) THEN
    RAISE EXCEPTION 'cargo_cus: release evidence %/% version % is revoked by a hand-over of its case''s declarations', NEW.tenant_id, NEW.shipment_id,
      NEW.version USING ERRCODE = 'check_violation', CONSTRAINT = 'release_evidence_basis';
  END IF;
  FOREACH id IN ARRAY NEW.receipt_ids LOOP
    IF NOT EXISTS (SELECT 1 FROM cargo_cus.customs_receipt r WHERE r.tenant_id = NEW.tenant_id AND r.receipt_id = id AND r.case_id = NEW.case_id
         AND (NEW.status = 'REVOKED' OR (r.kind IN ('RELEASED','CLEARED')
           AND EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'VERIFIED')
           AND NOT EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'DISPUTED')))) THEN
      RAISE EXCEPTION 'cargo_cus: release evidence %/% version % rests on receipt % of its case (a verified, undisputed release or clearance when released)',
        NEW.tenant_id, NEW.shipment_id, NEW.version, id USING ERRCODE = 'check_violation', CONSTRAINT = 'release_evidence_basis';
    END IF;
  END LOOP;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_evidence_checked BEFORE INSERT ON cargo_cus.release_evidence FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_release_evidence();

-- A case handed over (a hand-over of its declarations the broker may hold, or returned) or with receipts is not
-- cancelled.
CREATE FUNCTION cargo_cus.check_case_not_filed() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.status = 'CANCELLED' AND OLD.status <> 'CANCELLED' AND (
       EXISTS (SELECT 1 FROM cargo_cus.customs_receipt r WHERE r.tenant_id = NEW.tenant_id AND r.case_id = NEW.case_id)
       OR EXISTS (SELECT 1 FROM cargo_cus.filing_submission s JOIN cargo_cus.export_declaration d ON d.tenant_id = s.tenant_id
         AND d.declaration_id = s.declaration_id WHERE d.tenant_id = NEW.tenant_id AND d.case_id = NEW.case_id
         AND s.status IN ('SENT','ACKNOWLEDGED','UNKNOWN','RETURNED'))) THEN
    RAISE EXCEPTION 'cargo_cus: case %/% was handed over or has receipts and is not cancelled', NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_filed';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER customs_case_not_filed BEFORE UPDATE ON cargo_cus.customs_case FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_case_not_filed();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['customs_receipt','receipt_check','release_evidence'] LOOP
    EXECUTE format('ALTER TABLE cargo_cus.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_cus.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_cus.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
