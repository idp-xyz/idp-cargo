-- IDP-Cargo CUS (V2.152) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- House manifests (验收标准_阶段7_报关与舱单.md 六 V2.151, 三 4, 十五, 十六):
--   * one per house document and the master it is under, open until customs deleted it or its house went before it was
--     ever handed over (ENDED, with the reason); its versions are DOC's data, drafted to file or to delete, prepared and
--     frozen, superseded by the next prepared; a version after the first states its reason; L0 (another files it) becomes
--     L1 while it was never handed over and has no receipt (the owner's decision, 十八 2);
--   * a hand-over (L1) of the latest version, prepared, to a transmitter the house manifest capability lists, checked as
--     a declaration's hand-over is (then and now, under the capability's shared lock), never of a version customs
--     returned (by a return that counts, not older than an acceptance that counts); none sent while another waits (with
--     the transmitter, and no receipt of it counts); after the filing's time limit (the one its first hand-over recorded),
--     at the later of its time and its entry, a change or a deletion of a filing handed over states its change
--     application (Order 172, art. 31; the owner's decision, 十八 1); outcomes as a declaration's, RETURNED by a return
--     that counts (the manifest's row held, as a check holds it); one customs answered is not failed;
--   * customs' receipts of a hand-over (L1) or of the manifest (L0), immutable, one per source's message; their checks:
--     verified (another person for an official document uploaded), not matched (at recording), disputed (not one that
--     returned a hand-over or ended the manifest).
-- What only the domain keeps: that a version's data is DOC's as it stands (re-read when prepared and handed over);
-- which receipts move what.
-- 000001 to 000003 are unchanged. Locks: new tables; command_receipt's result type check is replaced (an ACCESS
-- EXCLUSIVE lock on that table, briefly).

ALTER TABLE cargo_cus.command_receipt DROP CONSTRAINT command_receipt_result_type,
  ADD CONSTRAINT command_receipt_result_type CHECK (result_type IN ('Capability','Case','Declaration','Blocked','CustomsReceipt','Manifest'));

CREATE TABLE cargo_cus.house_manifest (
 tenant_id text NOT NULL,
 manifest_id text NOT NULL CHECK (manifest_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
 document_id text NOT NULL CHECK (length(btrim(document_id)) BETWEEN 1 AND 128),
 master_number text NOT NULL CHECK (length(btrim(master_number)) BETWEEN 1 AND 64),
 shipment_id text NOT NULL CHECK (length(btrim(shipment_id)) BETWEEN 1 AND 128),
 legal_entity_id text NOT NULL CHECK (length(btrim(legal_entity_id)) BETWEEN 1 AND 128),
 level text NOT NULL CHECK (level IN ('L0','L1')),
 status text NOT NULL CHECK (status IN ('OPEN','ENDED')),
 end_reason text CHECK (length(btrim(end_reason)) BETWEEN 1 AND 500),
 created_by text NOT NULL CHECK (length(btrim(created_by)) > 0),
 created_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, manifest_id),
 CONSTRAINT house_manifest_end CHECK ((status = 'ENDED') = (end_reason IS NOT NULL))
);
-- One open house manifest of a house document under a master.
CREATE UNIQUE INDEX house_manifest_one_open ON cargo_cus.house_manifest (tenant_id, document_id, master_number) WHERE status = 'OPEN';
CREATE INDEX house_manifest_of_document ON cargo_cus.house_manifest (tenant_id, document_id);
CREATE INDEX house_manifest_of_shipment ON cargo_cus.house_manifest (tenant_id, shipment_id);

CREATE TABLE cargo_cus.manifest_version (
 tenant_id text NOT NULL,
 manifest_id text NOT NULL,
 version integer NOT NULL CHECK (version > 0),
 purpose text NOT NULL CHECK (purpose IN ('FILE','DELETE')),
 status text NOT NULL CHECK (status IN ('DRAFT','PREPARED','SUPERSEDED')),
 content jsonb NOT NULL CHECK (jsonb_typeof(content) = 'object'),
 sha256 char(64) CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 drafted_by text NOT NULL CHECK (length(btrim(drafted_by)) > 0),
 drafted_at timestamptz NOT NULL,
 draft_entered_at timestamptz NOT NULL,
 prepared_by text CHECK (length(btrim(prepared_by)) > 0),
 prepared_at timestamptz,
 prepared_entered_at timestamptz,
 PRIMARY KEY (tenant_id, manifest_id, version),
 FOREIGN KEY (tenant_id, manifest_id) REFERENCES cargo_cus.house_manifest (tenant_id, manifest_id),
 CONSTRAINT manifest_version_reason CHECK (version = 1 OR reason IS NOT NULL),
 CONSTRAINT manifest_version_first_files CHECK (version > 1 OR purpose = 'FILE'),
 CONSTRAINT manifest_version_prepared CHECK ((status = 'DRAFT') = (sha256 IS NULL) AND (sha256 IS NULL) = (prepared_by IS NULL)
   AND (prepared_by IS NULL) = (prepared_at IS NULL) AND (prepared_at IS NULL) = (prepared_entered_at IS NULL))
);
CREATE UNIQUE INDEX manifest_version_one_draft ON cargo_cus.manifest_version (tenant_id, manifest_id) WHERE status = 'DRAFT';
CREATE UNIQUE INDEX manifest_version_one_prepared ON cargo_cus.manifest_version (tenant_id, manifest_id) WHERE status = 'PREPARED';

CREATE TABLE cargo_cus.manifest_submission (
 tenant_id text NOT NULL,
 submission_id text NOT NULL CHECK (length(btrim(submission_id)) BETWEEN 1 AND 64),
 manifest_id text NOT NULL,
 version integer NOT NULL,
 transmitter_party_id text NOT NULL CHECK (length(btrim(transmitter_party_id)) BETWEEN 1 AND 64),
 transmitter_code text CHECK (transmitter_code ~ '^[0-9A-Z]{10}$'),
 capability_version integer,
 status text NOT NULL CHECK (status IN ('SENT','ACKNOWLEDGED','FAILED','UNKNOWN','BLOCKED','RETURNED')),
 pdf_sha256 char(64) CHECK (pdf_sha256 ~ '^[0-9a-f]{64}$'),
 block_reason text CHECK (length(btrim(block_reason)) BETWEEN 1 AND 1000),
 deadline_at timestamptz,
 deadline_source text CHECK (length(btrim(deadline_source)) BETWEEN 1 AND 300),
 change_situation text CHECK (length(btrim(change_situation)) BETWEEN 1 AND 500),
 change_evidence_reference text CHECK (length(btrim(change_evidence_reference)) BETWEEN 1 AND 200),
 change_evidence_sha256 char(64) CHECK (change_evidence_sha256 ~ '^[0-9a-f]{64}$'),
 sent_by text NOT NULL CHECK (length(btrim(sent_by)) > 0),
 sent_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, submission_id),
 FOREIGN KEY (tenant_id, manifest_id, version) REFERENCES cargo_cus.manifest_version (tenant_id, manifest_id, version),
 CONSTRAINT manifest_submission_blocked CHECK ((status = 'BLOCKED') = (block_reason IS NOT NULL)
   AND (status = 'BLOCKED') = (transmitter_code IS NULL) AND (status = 'BLOCKED') = (capability_version IS NULL)
   AND (status = 'BLOCKED') = (pdf_sha256 IS NULL) AND (deadline_at IS NULL) = (deadline_source IS NULL)),
 CONSTRAINT manifest_submission_change CHECK ((change_situation IS NULL) = (change_evidence_reference IS NULL)
   AND (change_situation IS NULL) = (change_evidence_sha256 IS NULL) AND (status <> 'BLOCKED' OR change_situation IS NULL))
);

CREATE TABLE cargo_cus.manifest_submission_outcome (
 tenant_id text NOT NULL,
 submission_id text NOT NULL,
 outcome_no integer NOT NULL CHECK (outcome_no > 0),
 outcome text NOT NULL CHECK (outcome IN ('ACKNOWLEDGED','FAILED','UNKNOWN','NOT_RECEIVED','RETURNED')),
 evidence_reference text CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, submission_id, outcome_no),
 FOREIGN KEY (tenant_id, submission_id) REFERENCES cargo_cus.manifest_submission (tenant_id, submission_id),
 CONSTRAINT manifest_outcome_evidence CHECK (outcome = 'UNKNOWN' OR evidence_reference IS NOT NULL),
 CONSTRAINT manifest_outcome_reason CHECK (outcome NOT IN ('FAILED','NOT_RECEIVED') OR reason IS NOT NULL)
);

CREATE TABLE cargo_cus.manifest_receipt (
 tenant_id text NOT NULL,
 receipt_id text NOT NULL CHECK (receipt_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
 manifest_id text NOT NULL,
 submission_id text,
 kind text NOT NULL CHECK (kind IN ('ACCEPTED','RETURNED','CHANGE_APPROVED','CHANGE_REFUSED','DELETED')),
 source text NOT NULL CHECK (source IN ('TRANSMITTER','CARRIER','OFFICIAL_UPLOAD')),
 message_id text NOT NULL CHECK (length(btrim(message_id)) BETWEEN 1 AND 128),
 customs_at timestamptz NOT NULL,
 house_number text NOT NULL CHECK (length(btrim(house_number)) BETWEEN 1 AND 64),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) NOT NULL CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 received_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, receipt_id),
 FOREIGN KEY (tenant_id, manifest_id) REFERENCES cargo_cus.house_manifest (tenant_id, manifest_id),
 FOREIGN KEY (tenant_id, submission_id) REFERENCES cargo_cus.manifest_submission (tenant_id, submission_id),
 CONSTRAINT manifest_receipt_reason CHECK (kind NOT IN ('RETURNED','CHANGE_REFUSED') OR reason IS NOT NULL)
);
CREATE UNIQUE INDEX manifest_receipt_message ON cargo_cus.manifest_receipt (tenant_id, manifest_id, source, message_id);

CREATE TABLE cargo_cus.manifest_receipt_check (
 tenant_id text NOT NULL,
 receipt_id text NOT NULL,
 check_no integer NOT NULL CHECK (check_no > 0),
 outcome text NOT NULL CHECK (outcome IN ('VERIFIED','NOT_MATCHED','DISPUTED')),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
 checked_by text NOT NULL CHECK (length(btrim(checked_by)) > 0),
 checked_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, receipt_id, check_no),
 FOREIGN KEY (tenant_id, receipt_id) REFERENCES cargo_cus.manifest_receipt (tenant_id, receipt_id),
 CONSTRAINT manifest_receipt_check_reason CHECK ((outcome = 'VERIFIED') = (reason IS NULL))
);

CREATE TRIGGER house_manifest_kept BEFORE DELETE ON cargo_cus.house_manifest FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
CREATE TRIGGER manifest_version_kept BEFORE DELETE ON cargo_cus.manifest_version FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
CREATE TRIGGER manifest_submission_kept BEFORE DELETE ON cargo_cus.manifest_submission FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
DO $immutable$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['manifest_submission_outcome','manifest_receipt','manifest_receipt_check'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_cus.%I FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change()', tbl || '_immutable', tbl);
  END LOOP;
END $immutable$;

-- A house manifest is opened at revision 1; it changes its revision by one, and is ended (with the reason) once; open,
-- never handed over and without receipts, L0 becomes L1 (the manifest's row is held by who writes either).
CREATE FUNCTION cargo_cus.check_house_manifest() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'OPEN' OR NEW.revision <> 1 THEN
      RAISE EXCEPTION 'cargo_cus: house manifest %/% opens at revision 1', NEW.tenant_id, NEW.manifest_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'house_manifest_change';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.manifest_id, NEW.document_id, NEW.master_number, NEW.shipment_id, NEW.legal_entity_id, NEW.created_by, NEW.created_at,
      NEW.entered_at) IS DISTINCT FROM (OLD.tenant_id, OLD.manifest_id, OLD.document_id, OLD.master_number, OLD.shipment_id, OLD.legal_entity_id,
      OLD.created_by, OLD.created_at, OLD.entered_at)
     OR NEW.revision <> OLD.revision + 1 OR (OLD.status = 'ENDED' AND (NEW.status, NEW.end_reason) IS DISTINCT FROM (OLD.status, OLD.end_reason))
     OR (NEW.level IS DISTINCT FROM OLD.level AND (OLD.level <> 'L0' OR NEW.level <> 'L1' OR OLD.status <> 'OPEN' OR NEW.status <> 'OPEN'
       OR EXISTS (SELECT 1 FROM cargo_cus.manifest_submission s WHERE s.tenant_id = OLD.tenant_id AND s.manifest_id = OLD.manifest_id)
       OR EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt r WHERE r.tenant_id = OLD.tenant_id AND r.manifest_id = OLD.manifest_id))) THEN
    RAISE EXCEPTION 'cargo_cus: house manifest %/% changes only its revision, by one, ends once, and becomes L1 before it is handed over or answered',
      OLD.tenant_id, OLD.manifest_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'house_manifest_change';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER house_manifest_checked BEFORE INSERT OR UPDATE ON cargo_cus.house_manifest FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_house_manifest();

-- At commit: a house manifest has its first version; one ended by customs' deletion has a counted DELETED receipt of
-- the manifest (L0) or of a deletion's hand-over, and one ended otherwise was never handed over (blocked or failed aside).
CREATE FUNCTION cargo_cus.check_house_manifest_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  m cargo_cus.house_manifest;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO m FROM cargo_cus.house_manifest WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id;
  IF NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_version v WHERE v.tenant_id = m.tenant_id AND v.manifest_id = m.manifest_id AND v.version = 1)
     OR (m.status = 'ENDED' AND NOT (
       EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt r WHERE r.tenant_id = m.tenant_id AND r.manifest_id = m.manifest_id AND r.kind = 'DELETED'
         AND (r.submission_id IS NULL OR EXISTS (SELECT 1 FROM cargo_cus.manifest_submission s JOIN cargo_cus.manifest_version v ON v.tenant_id = s.tenant_id
           AND v.manifest_id = s.manifest_id AND v.version = s.version WHERE s.tenant_id = r.tenant_id AND s.submission_id = r.submission_id
           AND v.purpose = 'DELETE'))
         AND EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'VERIFIED')
         AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'DISPUTED'))
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_submission s WHERE s.tenant_id = m.tenant_id AND s.manifest_id = m.manifest_id
         AND s.status NOT IN ('BLOCKED','FAILED')))) THEN
    RAISE EXCEPTION 'cargo_cus: house manifest %/% has its first version, and ends only by customs'' deletion or before it was ever handed over',
      m.tenant_id, m.manifest_id USING ERRCODE = 'check_violation', CONSTRAINT = 'house_manifest_ended';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER house_manifest_ended AFTER INSERT OR UPDATE ON cargo_cus.house_manifest DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_house_manifest_at_commit();

-- A version follows the last of an open manifest: the first a draft to file; a later one a draft, after the last was
-- prepared (and not dated before it). Only a draft changes, into a prepared version not dated before it was drafted;
-- a prepared one is only superseded. The first version files (a CHECK). Writers hold the manifest's row.
CREATE FUNCTION cargo_cus.check_manifest_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  m cargo_cus.house_manifest;
  last cargo_cus.manifest_version;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO m FROM cargo_cus.house_manifest WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id FOR UPDATE;
  IF TG_OP = 'INSERT' THEN
    SELECT * INTO last FROM cargo_cus.manifest_version WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id ORDER BY version DESC LIMIT 1;
    IF NEW.status <> 'DRAFT' OR m.status IS DISTINCT FROM 'OPEN' OR NEW.version <> coalesce(last.version, 0) + 1
       OR (last.version IS NULL AND NEW.purpose <> 'FILE')
       OR (last.version IS NOT NULL AND (last.status <> 'PREPARED' OR NEW.drafted_at < last.prepared_at)) THEN
      RAISE EXCEPTION 'cargo_cus: version % of house manifest %/% is a draft following the last prepared one, of an open manifest', NEW.version,
        NEW.tenant_id, NEW.manifest_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_version_next';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.manifest_id, NEW.version) IS DISTINCT FROM (OLD.tenant_id, OLD.manifest_id, OLD.version)
     OR NOT ((OLD.status = 'DRAFT' AND NEW.status IN ('DRAFT','PREPARED') AND m.status = 'OPEN' AND (NEW.prepared_at IS NULL OR NEW.prepared_at >= NEW.drafted_at))
       OR (OLD.status = 'PREPARED' AND NEW.status = 'SUPERSEDED' AND (NEW.purpose, NEW.content, NEW.sha256, NEW.reason, NEW.drafted_by, NEW.drafted_at,
         NEW.draft_entered_at, NEW.prepared_by, NEW.prepared_at, NEW.prepared_entered_at) IS NOT DISTINCT FROM (OLD.purpose, OLD.content, OLD.sha256,
         OLD.reason, OLD.drafted_by, OLD.drafted_at, OLD.draft_entered_at, OLD.prepared_by, OLD.prepared_at, OLD.prepared_entered_at)))
     OR (OLD.status = 'DRAFT' AND NEW.status = 'PREPARED' AND (NEW.content, NEW.purpose) IS DISTINCT FROM (OLD.content, OLD.purpose)) THEN
    RAISE EXCEPTION 'cargo_cus: version % of house manifest %/% is % and does not become % so', OLD.version, OLD.tenant_id, OLD.manifest_id, OLD.status,
      NEW.status USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_version_frozen';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER manifest_version_checked BEFORE INSERT OR UPDATE ON cargo_cus.manifest_version FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_version();

-- At commit: every version superseded has a later one prepared, and a draft is the last version.
CREATE FUNCTION cargo_cus.check_manifest_versions() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF EXISTS (SELECT 1 FROM cargo_cus.manifest_version s WHERE s.tenant_id = NEW.tenant_id AND s.manifest_id = NEW.manifest_id AND s.status = 'SUPERSEDED'
       AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_version p WHERE p.tenant_id = s.tenant_id AND p.manifest_id = s.manifest_id
         AND p.status = 'PREPARED' AND p.version > s.version))
     OR EXISTS (SELECT 1 FROM cargo_cus.manifest_version dr WHERE dr.tenant_id = NEW.tenant_id AND dr.manifest_id = NEW.manifest_id AND dr.status = 'DRAFT'
       AND dr.version <> (SELECT max(version) FROM cargo_cus.manifest_version WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id)) THEN
    RAISE EXCEPTION 'cargo_cus: the versions of house manifest %/% are out of order', NEW.tenant_id, NEW.manifest_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_versions_ordered';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER manifest_versions_ordered AFTER INSERT OR UPDATE ON cargo_cus.manifest_version DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_versions();

-- A hand-over is of the latest version, prepared, of an open L1 manifest, never of a version customs returned (a
-- hand-over of it RETURNED, or with a return that counts not older than every acceptance of it that counts), not dated
-- before the version was prepared nor before what became of an earlier hand-over. Sent after a filing was handed over,
-- later than the filing's time limit (the first one a hand-over of it recorded, else its own) at its time or its entry,
-- it states its change application. Sent, it is checked against the house manifest capability of the manifest's legal
-- entity as a declaration's hand-over is against its own.
CREATE FUNCTION cargo_cus.check_manifest_submission() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
    SELECT e.deadline_at INTO filing_limit FROM cargo_cus.manifest_submission e WHERE e.tenant_id = NEW.tenant_id AND e.manifest_id = NEW.manifest_id
      AND e.status NOT IN ('BLOCKED','FAILED') AND e.deadline_at IS NOT NULL ORDER BY e.sent_at, e.submission_id LIMIT 1;
    filing_limit := coalesce(filing_limit, NEW.deadline_at);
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
CREATE TRIGGER manifest_submission_checked BEFORE INSERT ON cargo_cus.manifest_submission FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_submission();

-- A hand-over changes its status only.
CREATE FUNCTION cargo_cus.check_manifest_submission_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (NEW.tenant_id, NEW.submission_id, NEW.manifest_id, NEW.version, NEW.transmitter_party_id, NEW.transmitter_code, NEW.capability_version, NEW.pdf_sha256,
      NEW.block_reason, NEW.deadline_at, NEW.deadline_source, NEW.change_situation, NEW.change_evidence_reference, NEW.change_evidence_sha256, NEW.sent_by,
      NEW.sent_at, NEW.entered_at)
     IS DISTINCT FROM (OLD.tenant_id, OLD.submission_id, OLD.manifest_id, OLD.version, OLD.transmitter_party_id, OLD.transmitter_code, OLD.capability_version,
      OLD.pdf_sha256, OLD.block_reason, OLD.deadline_at, OLD.deadline_source, OLD.change_situation, OLD.change_evidence_reference, OLD.change_evidence_sha256,
      OLD.sent_by, OLD.sent_at, OLD.entered_at) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% changes only its status', OLD.tenant_id, OLD.submission_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_frozen';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER manifest_submission_frozen BEFORE UPDATE ON cargo_cus.manifest_submission FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_submission_change();

-- An outcome follows the last of its hand-over, not dated before it; one customs answered (with receipts) is not
-- failed nor found not received; RETURNED is written by a return of it that counts, not older than an acceptance of it
-- that counts. Writers hold the manifest's row first, as a check and a hand-over do.
CREATE FUNCTION cargo_cus.check_manifest_outcome() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  s cargo_cus.manifest_submission;
  r cargo_cus.manifest_receipt;
  last integer;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.house_manifest h WHERE h.tenant_id = NEW.tenant_id AND h.manifest_id = (SELECT e.manifest_id FROM cargo_cus.manifest_submission e
    WHERE e.tenant_id = NEW.tenant_id AND e.submission_id = NEW.submission_id) FOR NO KEY UPDATE;
  SELECT * INTO s FROM cargo_cus.manifest_submission WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id FOR NO KEY UPDATE;
  SELECT max(outcome_no) INTO last FROM cargo_cus.manifest_submission_outcome WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id;
  IF NEW.outcome_no <> coalesce(last, 0) + 1 OR NEW.recorded_at < s.sent_at THEN
    RAISE EXCEPTION 'cargo_cus: outcome % of hand-over %/% follows the last one and is not dated before the hand-over', NEW.outcome_no, NEW.tenant_id,
      NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_outcome_next';
  END IF;
  IF NEW.outcome IN ('FAILED','NOT_RECEIVED') AND EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt e WHERE e.tenant_id = NEW.tenant_id
       AND e.submission_id = NEW.submission_id) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% has customs'' receipts and is not failed', NEW.tenant_id, NEW.submission_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_outcome_answered';
  END IF;
  IF NEW.outcome = 'RETURNED' THEN
    SELECT * INTO r FROM cargo_cus.manifest_receipt WHERE tenant_id = NEW.tenant_id AND receipt_id = NEW.evidence_reference;
    IF r.submission_id IS DISTINCT FROM NEW.submission_id OR r.kind IS DISTINCT FROM 'RETURNED'
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'VERIFIED')
       OR EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id AND k.outcome = 'DISPUTED')
       OR EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt e WHERE e.tenant_id = r.tenant_id AND e.submission_id = r.submission_id AND e.kind = 'ACCEPTED'
         AND e.customs_at > r.customs_at
         AND EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = e.tenant_id AND k.receipt_id = e.receipt_id AND k.outcome = 'VERIFIED')
         AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id = e.tenant_id AND k.receipt_id = e.receipt_id AND k.outcome = 'DISPUTED')) THEN
      RAISE EXCEPTION 'cargo_cus: hand-over %/% is returned by a verified return of it, not older than an acceptance of it', NEW.tenant_id, NEW.submission_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_outcome_returned';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER manifest_outcome_checked BEFORE INSERT ON cargo_cus.manifest_submission_outcome FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_outcome();

-- At commit: a hand-over's status is the one its outcomes lead to (as a declaration's).
CREATE FUNCTION cargo_cus.check_manifest_submission_outcomes() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  s cargo_cus.manifest_submission;
  o cargo_cus.manifest_submission_outcome;
  st text;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO s FROM cargo_cus.manifest_submission WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id;
  st := CASE WHEN s.status = 'BLOCKED' THEN 'BLOCKED' ELSE 'SENT' END;
  FOR o IN SELECT * FROM cargo_cus.manifest_submission_outcome WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id ORDER BY outcome_no LOOP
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
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_submission_outcomes';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER manifest_submission_outcomes AFTER INSERT OR UPDATE ON cargo_cus.manifest_submission DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_submission_outcomes();
CREATE CONSTRAINT TRIGGER manifest_outcome_leads AFTER INSERT ON cargo_cus.manifest_submission_outcome DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_submission_outcomes();

-- A receipt is of an open manifest: of one of its hand-overs (L1; neither blocked nor failed: the hand-over's row is
-- held), or of the manifest (L0); received at or after customs' time on it, which is not before its hand-over was sent.
CREATE FUNCTION cargo_cus.check_manifest_receipt() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  m cargo_cus.house_manifest;
  s cargo_cus.manifest_submission;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO m FROM cargo_cus.house_manifest WHERE tenant_id = NEW.tenant_id AND manifest_id = NEW.manifest_id FOR SHARE;
  IF NEW.submission_id IS NOT NULL THEN
    SELECT * INTO s FROM cargo_cus.manifest_submission WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id FOR SHARE;
  END IF;
  IF m.status IS DISTINCT FROM 'OPEN'
     OR (m.level = 'L1' AND (NEW.submission_id IS NULL OR s.manifest_id IS DISTINCT FROM NEW.manifest_id OR s.status IN ('BLOCKED','FAILED')))
     OR (m.level = 'L0' AND NEW.submission_id IS NOT NULL) THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% is of an open house manifest: of one of its hand-overs (L1), not blocked or failed, or of the manifest (L0)',
      NEW.tenant_id, NEW.receipt_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_receipt_of_manifest';
  END IF;
  IF NEW.customs_at > NEW.received_at OR NEW.customs_at < s.sent_at OR NEW.received_at < m.created_at THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% is received at or after customs'' time, which is not before its hand-over was sent', NEW.tenant_id,
      NEW.receipt_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_receipt_time';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER manifest_receipt_checked BEFORE INSERT ON cargo_cus.manifest_receipt FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_receipt();

-- A check follows the last of its receipt, not dated before it nor the receipt; only a dispute follows a verification,
-- nothing a dispute; the numbers not matching is the first check, by who recorded the receipt; an official document
-- uploaded is verified by another person; a receipt that returned a hand-over, or a deletion that ended the manifest,
-- is not disputed. Writers hold the manifest's row.
CREATE FUNCTION cargo_cus.check_manifest_receipt_check() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  r cargo_cus.manifest_receipt;
  m cargo_cus.house_manifest;
  last cargo_cus.manifest_receipt_check;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO r FROM cargo_cus.manifest_receipt WHERE tenant_id = NEW.tenant_id AND receipt_id = NEW.receipt_id;
  SELECT * INTO m FROM cargo_cus.house_manifest WHERE tenant_id = r.tenant_id AND manifest_id = r.manifest_id FOR NO KEY UPDATE;
  SELECT * INTO last FROM cargo_cus.manifest_receipt_check WHERE tenant_id = NEW.tenant_id AND receipt_id = NEW.receipt_id ORDER BY check_no DESC LIMIT 1;
  IF NEW.check_no <> coalesce(last.check_no, 0) + 1 OR NEW.checked_at < r.received_at OR NEW.checked_at < last.checked_at THEN
    RAISE EXCEPTION 'cargo_cus: check % of receipt %/% follows the last, not dated before it nor before the receipt was received', NEW.check_no,
      NEW.tenant_id, NEW.receipt_id USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_receipt_check_next';
  END IF;
  IF last.outcome = 'DISPUTED' OR (last.outcome = 'VERIFIED' AND NEW.outcome <> 'DISPUTED')
     OR (NEW.outcome = 'NOT_MATCHED' AND (NEW.check_no <> 1 OR NEW.checked_by <> r.recorded_by)) THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% does not take a check % after %', NEW.tenant_id, NEW.receipt_id, NEW.outcome, coalesce(last.outcome, 'none')
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_receipt_check_order';
  END IF;
  IF NEW.outcome = 'VERIFIED' AND r.source = 'OFFICIAL_UPLOAD' AND NEW.checked_by = r.recorded_by THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% is verified by another person than who recorded it', NEW.tenant_id, NEW.receipt_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_receipt_check_second_person';
  END IF;
  IF NEW.outcome = 'DISPUTED' AND (EXISTS (SELECT 1 FROM cargo_cus.manifest_submission_outcome o WHERE o.tenant_id = r.tenant_id
       AND o.submission_id = r.submission_id AND o.outcome = 'RETURNED' AND o.evidence_reference = r.receipt_id)
     OR (r.kind = 'DELETED' AND m.status = 'ENDED')) THEN
    RAISE EXCEPTION 'cargo_cus: receipt %/% returned its hand-over or ended the house manifest and is not disputed', NEW.tenant_id, NEW.receipt_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'manifest_receipt_check_acted_on';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER manifest_receipt_check_checked BEFORE INSERT ON cargo_cus.manifest_receipt_check FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_manifest_receipt_check();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['house_manifest','manifest_version','manifest_submission','manifest_submission_outcome','manifest_receipt','manifest_receipt_check'] LOOP
    EXECUTE format('ALTER TABLE cargo_cus.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_cus.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_cus.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
