-- IDP-Cargo CUS (V2.149) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Export declaration data prepared for the case's broker and handed over to it (验收标准_阶段7_报关与舱单.md 六 V2.149, 九):
--   * a declaration of a case in progress (its broker entrusted) is a series of versions: the last may be a draft, which
--     changes until it is prepared; a prepared version never changes, and is superseded when a later one is prepared;
--     a new version follows a prepared one that no hand-over holds;
--   * a hand-over (FilingSubmission, channel BROKER) of the latest version, prepared, to the case's broker, checked against
--     the export declaration capability as a case is (in force at the hand-over's time and now, under the capability's
--     shared lock), with the digest of the PDF handed over; at most one holds a declaration at a time (SENT,
--     ACKNOWLEDGED, UNKNOWN); a refused one is recorded BLOCKED (FilingBlocked); outcomes are added, never changed, and
--     the hand-over's status is the one its outcomes lead to.
-- Locks: new tables; command_receipt's result type check is replaced (an ACCESS EXCLUSIVE lock on that table, briefly).

ALTER TABLE cargo_cus.command_receipt DROP CONSTRAINT command_receipt_result_type_check,
  ADD CONSTRAINT command_receipt_result_type CHECK (result_type IN ('Capability','Case','Declaration','Blocked'));

CREATE TABLE cargo_cus.export_declaration (
 tenant_id text NOT NULL,
 declaration_id text NOT NULL CHECK (length(btrim(declaration_id)) BETWEEN 1 AND 64),
 case_id text NOT NULL,
 shipment_id text NOT NULL,
 created_by text NOT NULL CHECK (length(btrim(created_by)) > 0),
 created_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, declaration_id),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_cus.customs_case (tenant_id, case_id)
);
CREATE INDEX export_declaration_of_case ON cargo_cus.export_declaration (tenant_id, case_id);

CREATE TABLE cargo_cus.declaration_version (
 tenant_id text NOT NULL,
 declaration_id text NOT NULL,
 version integer NOT NULL CHECK (version > 0),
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
 PRIMARY KEY (tenant_id, declaration_id, version),
 FOREIGN KEY (tenant_id, declaration_id) REFERENCES cargo_cus.export_declaration (tenant_id, declaration_id),
 CONSTRAINT declaration_version_reason CHECK (version = 1 OR reason IS NOT NULL),
 CONSTRAINT declaration_version_prepared CHECK ((status = 'DRAFT') = (sha256 IS NULL) AND (sha256 IS NULL) = (prepared_by IS NULL)
   AND (prepared_by IS NULL) = (prepared_at IS NULL) AND (prepared_at IS NULL) = (prepared_entered_at IS NULL))
);
-- One draft and one prepared version at a time.
CREATE UNIQUE INDEX declaration_version_one_draft ON cargo_cus.declaration_version (tenant_id, declaration_id) WHERE status = 'DRAFT';
CREATE UNIQUE INDEX declaration_version_one_prepared ON cargo_cus.declaration_version (tenant_id, declaration_id) WHERE status = 'PREPARED';

CREATE TABLE cargo_cus.filing_submission (
 tenant_id text NOT NULL,
 submission_id text NOT NULL CHECK (length(btrim(submission_id)) BETWEEN 1 AND 64),
 declaration_id text NOT NULL,
 version integer NOT NULL,
 channel text NOT NULL DEFAULT 'BROKER' CHECK (channel = 'BROKER'),
 broker_party_id text NOT NULL CHECK (length(btrim(broker_party_id)) BETWEEN 1 AND 64),
 broker_customs_code text CHECK (broker_customs_code ~ '^[0-9A-Z]{10}$'),
 capability_version integer,
 status text NOT NULL CHECK (status IN ('SENT','ACKNOWLEDGED','FAILED','UNKNOWN','BLOCKED')),
 pdf_sha256 char(64) CHECK (pdf_sha256 ~ '^[0-9a-f]{64}$'),
 block_reason text CHECK (length(btrim(block_reason)) BETWEEN 1 AND 1000),
 sent_by text NOT NULL CHECK (length(btrim(sent_by)) > 0),
 sent_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, submission_id),
 FOREIGN KEY (tenant_id, declaration_id, version) REFERENCES cargo_cus.declaration_version (tenant_id, declaration_id, version),
 -- a hand-over names the code, the capability version and the PDF; a blocked one names why instead
 CONSTRAINT filing_submission_blocked CHECK ((status = 'BLOCKED') = (block_reason IS NOT NULL)
   AND (status = 'BLOCKED') = (broker_customs_code IS NULL) AND (status = 'BLOCKED') = (capability_version IS NULL)
   AND (status = 'BLOCKED') = (pdf_sha256 IS NULL))
);
-- At most one hand-over holds a declaration with the broker.
CREATE UNIQUE INDEX filing_submission_one_live ON cargo_cus.filing_submission (tenant_id, declaration_id) WHERE status IN ('SENT','ACKNOWLEDGED','UNKNOWN');

CREATE TABLE cargo_cus.submission_outcome (
 tenant_id text NOT NULL,
 submission_id text NOT NULL,
 outcome_no integer NOT NULL CHECK (outcome_no > 0),
 outcome text NOT NULL CHECK (outcome IN ('ACKNOWLEDGED','FAILED','UNKNOWN','NOT_RECEIVED')),
 evidence_reference text CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, submission_id, outcome_no),
 FOREIGN KEY (tenant_id, submission_id) REFERENCES cargo_cus.filing_submission (tenant_id, submission_id),
 CONSTRAINT submission_outcome_evidence CHECK (outcome = 'UNKNOWN' OR evidence_reference IS NOT NULL),
 CONSTRAINT submission_outcome_reason CHECK (outcome NOT IN ('FAILED','NOT_RECEIVED') OR reason IS NOT NULL)
);

CREATE TRIGGER export_declaration_kept BEFORE DELETE ON cargo_cus.export_declaration FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
CREATE TRIGGER declaration_version_kept BEFORE DELETE ON cargo_cus.declaration_version FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
CREATE TRIGGER filing_submission_kept BEFORE DELETE ON cargo_cus.filing_submission FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
CREATE TRIGGER submission_outcome_immutable BEFORE UPDATE OR DELETE ON cargo_cus.submission_outcome FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();

-- A declaration is of a case in progress (its broker entrusted), of the case's shipment; it changes only its revision,
-- by one.
CREATE FUNCTION cargo_cus.check_declaration() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_cus.customs_case;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF TG_OP = 'INSERT' THEN
    SELECT * INTO c FROM cargo_cus.customs_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR SHARE;
    IF c.status IS DISTINCT FROM 'IN_PROGRESS' OR c.shipment_id IS DISTINCT FROM NEW.shipment_id OR NEW.revision <> 1 THEN
      RAISE EXCEPTION 'cargo_cus: declaration %/% is of case % in progress, of its shipment, at revision 1', NEW.tenant_id, NEW.declaration_id, NEW.case_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'export_declaration_of_case';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.declaration_id, NEW.case_id, NEW.shipment_id, NEW.created_by, NEW.created_at, NEW.entered_at)
       IS DISTINCT FROM (OLD.tenant_id, OLD.declaration_id, OLD.case_id, OLD.shipment_id, OLD.created_by, OLD.created_at, OLD.entered_at)
     OR NEW.revision <> OLD.revision + 1 THEN
    RAISE EXCEPTION 'cargo_cus: declaration %/% changes only its revision, by one', OLD.tenant_id, OLD.declaration_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'export_declaration_revision';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER export_declaration_checked BEFORE INSERT OR UPDATE ON cargo_cus.export_declaration FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_declaration();

-- At commit: a declaration has its first version.
CREATE FUNCTION cargo_cus.check_declaration_has_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF NOT EXISTS (SELECT 1 FROM cargo_cus.declaration_version v WHERE v.tenant_id = NEW.tenant_id AND v.declaration_id = NEW.declaration_id AND v.version = 1) THEN
    RAISE EXCEPTION 'cargo_cus: declaration %/% is written with its first version', NEW.tenant_id, NEW.declaration_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'export_declaration_versions';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER export_declaration_versions AFTER INSERT ON cargo_cus.export_declaration DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_declaration_has_version();

-- A version is added as a draft that follows the last version, which is prepared and held by no hand-over, of a
-- declaration whose case is in progress, not dated before the last was prepared. A draft changes its content until it
-- is prepared, while the case is in progress, and is not prepared before it was drafted; a prepared version is only
-- superseded; nothing else changes. Writers of a declaration's versions and hand-overs lock its row, so that the last
-- version they read is the last one written.
CREATE FUNCTION cargo_cus.check_declaration_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  last cargo_cus.declaration_version;
  case_status text;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.export_declaration WHERE tenant_id = NEW.tenant_id AND declaration_id = NEW.declaration_id FOR UPDATE;
  SELECT c.status INTO case_status FROM cargo_cus.export_declaration d JOIN cargo_cus.customs_case c ON c.tenant_id = d.tenant_id AND c.case_id = d.case_id
    WHERE d.tenant_id = NEW.tenant_id AND d.declaration_id = NEW.declaration_id FOR SHARE OF c;
  IF TG_OP = 'INSERT' THEN
    SELECT * INTO last FROM cargo_cus.declaration_version WHERE tenant_id = NEW.tenant_id AND declaration_id = NEW.declaration_id
      ORDER BY version DESC LIMIT 1;
    IF NEW.status <> 'DRAFT' OR case_status IS DISTINCT FROM 'IN_PROGRESS' OR NEW.version <> coalesce(last.version, 0) + 1
       OR (last.version IS NOT NULL AND (last.status <> 'PREPARED' OR NEW.drafted_at < last.prepared_at))
       OR EXISTS (SELECT 1 FROM cargo_cus.filing_submission s WHERE s.tenant_id = NEW.tenant_id AND s.declaration_id = NEW.declaration_id
         AND s.status IN ('SENT','ACKNOWLEDGED','UNKNOWN')) THEN
      RAISE EXCEPTION 'cargo_cus: version % of declaration %/% is a draft following a prepared version no hand-over holds, in a case in progress',
        NEW.version, NEW.tenant_id, NEW.declaration_id USING ERRCODE = 'check_violation', CONSTRAINT = 'declaration_version_next';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.declaration_id, NEW.version) IS DISTINCT FROM (OLD.tenant_id, OLD.declaration_id, OLD.version)
     OR NOT ((OLD.status = 'DRAFT' AND NEW.status IN ('DRAFT','PREPARED'))
       OR (OLD.status = 'PREPARED' AND NEW.status = 'SUPERSEDED'
         AND (NEW.content, NEW.sha256, NEW.reason, NEW.drafted_by, NEW.drafted_at, NEW.draft_entered_at, NEW.prepared_by, NEW.prepared_at, NEW.prepared_entered_at)
           IS NOT DISTINCT FROM (OLD.content, OLD.sha256, OLD.reason, OLD.drafted_by, OLD.drafted_at, OLD.draft_entered_at, OLD.prepared_by,
             OLD.prepared_at, OLD.prepared_entered_at)))
     OR (OLD.status = 'DRAFT' AND NEW.status = 'PREPARED' AND NEW.content IS DISTINCT FROM OLD.content) THEN
    RAISE EXCEPTION 'cargo_cus: version % of declaration %/% is % and does not become % so', OLD.version, OLD.tenant_id, OLD.declaration_id, OLD.status, NEW.status
      USING ERRCODE = 'check_violation', CONSTRAINT = 'declaration_version_frozen';
  END IF;
  IF OLD.status = 'DRAFT' AND (case_status IS DISTINCT FROM 'IN_PROGRESS' OR NEW.prepared_at < NEW.drafted_at) THEN
    RAISE EXCEPTION 'cargo_cus: the draft of declaration %/% changes while its case is in progress, and is not prepared before it was drafted',
      OLD.tenant_id, OLD.declaration_id USING ERRCODE = 'check_violation', CONSTRAINT = 'declaration_version_draft';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER declaration_version_checked BEFORE INSERT OR UPDATE ON cargo_cus.declaration_version
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_declaration_version();

-- At commit: every version superseded has a later one prepared, no hand-over holds a version that is not prepared,
-- and a draft is the last version.
CREATE FUNCTION cargo_cus.check_declaration_versions() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF EXISTS (SELECT 1 FROM cargo_cus.declaration_version s WHERE s.tenant_id = NEW.tenant_id AND s.declaration_id = NEW.declaration_id
       AND s.status = 'SUPERSEDED' AND NOT EXISTS (SELECT 1 FROM cargo_cus.declaration_version p WHERE p.tenant_id = s.tenant_id
         AND p.declaration_id = s.declaration_id AND p.status = 'PREPARED' AND p.version > s.version))
     OR EXISTS (SELECT 1 FROM cargo_cus.filing_submission h JOIN cargo_cus.declaration_version v ON v.tenant_id = h.tenant_id
       AND v.declaration_id = h.declaration_id AND v.version = h.version WHERE h.tenant_id = NEW.tenant_id AND h.declaration_id = NEW.declaration_id
       AND h.status IN ('SENT','ACKNOWLEDGED','UNKNOWN') AND v.status <> 'PREPARED')
     OR EXISTS (SELECT 1 FROM cargo_cus.declaration_version dr WHERE dr.tenant_id = NEW.tenant_id AND dr.declaration_id = NEW.declaration_id
       AND dr.status = 'DRAFT' AND dr.version <> (SELECT max(version) FROM cargo_cus.declaration_version WHERE tenant_id = NEW.tenant_id
         AND declaration_id = NEW.declaration_id)) THEN
    RAISE EXCEPTION 'cargo_cus: the versions of declaration %/% are out of order', NEW.tenant_id, NEW.declaration_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'declaration_versions_ordered';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER declaration_versions_ordered AFTER INSERT OR UPDATE ON cargo_cus.declaration_version DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_declaration_versions();

-- A hand-over is of the latest version, prepared, of a declaration whose case is in progress, to the case's broker. A
-- hand-over (SENT) is checked against the export declaration capability as a case opens, under its shared lock: at
-- least(the hand-over's time, now) the version in force is the one it names, ACTIVE, listing the broker with its code as
-- valid then; the version in force now is ACTIVE and lists the broker as valid now. A blocked one records the refusal.
CREATE FUNCTION cargo_cus.check_submission() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_cus.customs_case;
  v cargo_cus.declaration_version;
  v_then cargo_cus.filing_capability_version;
  v_now cargo_cus.filing_capability_version;
  t_now timestamptz;
  t_then timestamptz;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.export_declaration WHERE tenant_id = NEW.tenant_id AND declaration_id = NEW.declaration_id FOR UPDATE;
  SELECT c2.* INTO c FROM cargo_cus.export_declaration d JOIN cargo_cus.customs_case c2 ON c2.tenant_id = d.tenant_id AND c2.case_id = d.case_id
    WHERE d.tenant_id = NEW.tenant_id AND d.declaration_id = NEW.declaration_id FOR SHARE OF c2;
  SELECT * INTO v FROM cargo_cus.declaration_version WHERE tenant_id = NEW.tenant_id AND declaration_id = NEW.declaration_id
    ORDER BY version DESC LIMIT 1;
  IF NEW.status NOT IN ('SENT','BLOCKED') OR c.status IS DISTINCT FROM 'IN_PROGRESS' OR c.filer IS DISTINCT FROM 'BROKER'
     OR NEW.broker_party_id IS DISTINCT FROM c.broker_party_id OR v.version IS DISTINCT FROM NEW.version OR v.status IS DISTINCT FROM 'PREPARED' THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is of the latest version, prepared, of a case in progress, to its broker', NEW.tenant_id, NEW.submission_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_of_version';
  END IF;
  IF NEW.sent_at < v.prepared_at OR EXISTS (SELECT 1 FROM cargo_cus.filing_submission e WHERE e.tenant_id = NEW.tenant_id
       AND e.declaration_id = NEW.declaration_id AND e.submission_id <> NEW.submission_id AND (e.sent_at > NEW.sent_at
         OR EXISTS (SELECT 1 FROM cargo_cus.submission_outcome o WHERE o.tenant_id = e.tenant_id AND o.submission_id = e.submission_id
           AND o.recorded_at > NEW.sent_at))) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is dated before its version was prepared, or before what became of an earlier hand-over',
      NEW.tenant_id, NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_time';
  END IF;
  IF NEW.status = 'SENT' THEN
    PERFORM pg_advisory_xact_lock_shared(hashtextextended(concat_ws(chr(31), 'cargo_cus.filing_capability', c.tenant_id, c.legal_entity_id, c.filing_kind), 0));
    t_now := clock_timestamp();
    t_then := least(NEW.sent_at, t_now);
    SELECT * INTO v_then FROM cargo_cus.filing_capability_version WHERE tenant_id = c.tenant_id AND legal_entity_id = c.legal_entity_id
      AND filing_kind = c.filing_kind AND recorded_at <= t_then ORDER BY version DESC LIMIT 1;
    SELECT * INTO v_now FROM cargo_cus.filing_capability_version WHERE tenant_id = c.tenant_id AND legal_entity_id = c.legal_entity_id
      AND filing_kind = c.filing_kind ORDER BY version DESC LIMIT 1;
    IF v_then.version IS DISTINCT FROM NEW.capability_version OR v_then.status IS DISTINCT FROM 'ACTIVE' OR v_now.status IS DISTINCT FROM 'ACTIVE'
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.filing_capability_broker b WHERE b.tenant_id = c.tenant_id AND b.legal_entity_id = c.legal_entity_id
         AND b.filing_kind = c.filing_kind AND b.version = v_then.version AND b.party_id = NEW.broker_party_id AND b.customs_code = NEW.broker_customs_code
         AND b.valid_from <= t_then AND (b.valid_until IS NULL OR t_then < b.valid_until))
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.filing_capability_broker b WHERE b.tenant_id = c.tenant_id AND b.legal_entity_id = c.legal_entity_id
         AND b.filing_kind = c.filing_kind AND b.version = v_now.version AND b.party_id = NEW.broker_party_id
         AND b.valid_from <= t_now AND (b.valid_until IS NULL OR t_now < b.valid_until)) THEN
      RAISE EXCEPTION 'cargo_cus: broker % of hand-over %/% is not one the capability in force lists as valid, at its time (version %) and now (version %)',
        NEW.broker_party_id, NEW.tenant_id, NEW.submission_id, v_then.version, v_now.version
        USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_broker_in_force';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER filing_submission_checked BEFORE INSERT ON cargo_cus.filing_submission FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_submission();

-- An outcome follows the last of its hand-over, not dated before the hand-over.
CREATE FUNCTION cargo_cus.check_outcome() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  s cargo_cus.filing_submission;
  last integer;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO s FROM cargo_cus.filing_submission WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id FOR SHARE;
  SELECT max(outcome_no) INTO last FROM cargo_cus.submission_outcome WHERE tenant_id = NEW.tenant_id AND submission_id = NEW.submission_id;
  IF NEW.outcome_no <> coalesce(last, 0) + 1 OR NEW.recorded_at < s.sent_at THEN
    RAISE EXCEPTION 'cargo_cus: outcome % of hand-over %/% follows the last one and is not dated before the hand-over', NEW.outcome_no, NEW.tenant_id,
      NEW.submission_id USING ERRCODE = 'check_violation', CONSTRAINT = 'submission_outcome_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER submission_outcome_next BEFORE INSERT ON cargo_cus.submission_outcome FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_outcome();

-- At commit: a hand-over's status is the one its outcomes lead to from SENT, each a step it takes (a receipt, a
-- failure or no answer of one sent; a receipt, a failure or not received of one with no answer); a blocked one has none.
CREATE FUNCTION cargo_cus.check_submission_outcomes() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
      ELSE 'INVALID' END;
  END LOOP;
  IF st IS DISTINCT FROM s.status THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% is % but its outcomes lead to %', NEW.tenant_id, NEW.submission_id, s.status, st
      USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_outcomes';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER filing_submission_outcomes AFTER INSERT OR UPDATE ON cargo_cus.filing_submission DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_submission_outcomes();
CREATE CONSTRAINT TRIGGER submission_outcome_leads AFTER INSERT ON cargo_cus.submission_outcome DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_submission_outcomes();

-- A hand-over changes its status only (the column grant); what it names never changes.
CREATE FUNCTION cargo_cus.check_submission_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (NEW.tenant_id, NEW.submission_id, NEW.declaration_id, NEW.version, NEW.channel, NEW.broker_party_id, NEW.broker_customs_code, NEW.capability_version,
      NEW.pdf_sha256, NEW.block_reason, NEW.sent_by, NEW.sent_at, NEW.entered_at)
     IS DISTINCT FROM (OLD.tenant_id, OLD.submission_id, OLD.declaration_id, OLD.version, OLD.channel, OLD.broker_party_id, OLD.broker_customs_code,
      OLD.capability_version, OLD.pdf_sha256, OLD.block_reason, OLD.sent_by, OLD.sent_at, OLD.entered_at) THEN
    RAISE EXCEPTION 'cargo_cus: hand-over %/% changes only its status', OLD.tenant_id, OLD.submission_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_submission_frozen';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER filing_submission_frozen BEFORE UPDATE ON cargo_cus.filing_submission FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_submission_change();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['export_declaration','declaration_version','filing_submission','submission_outcome'] LOOP
    EXECUTE format('ALTER TABLE cargo_cus.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_cus.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_cus.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
