-- IDP-Cargo EVT V0.1 (V2.143) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Tracking: the evidence an operator records of a shipment or a consolidation that no other context holds (a release at
-- the destination as the agent reported it, a delivery), with the document that shows it. What the other contexts hold
-- is read from them at every view and is not copied here. 验收标准_阶段6_跟踪与里程碑.md 六 (V2.143).
--   * evidence is insert-only, of a milestone an operator records; the same fact (subject, milestone, classifier,
--     document, event time) is recorded once, and again only to record anew a fact whose evidence was retracted, or
--     corrected by evidence that was (rerecords names that evidence, once);
--   * of one fact at most one piece of evidence stands (is not superseded), whether it was recorded as evidence of its
--     own or as the correction of other evidence; writers of one fact wait for one another;
--   * evidence is corrected or retracted by a supersession, once; a correction is new evidence that names the evidence
--     it corrects, which was recorded before it, of the same subject, milestone and classifier, written in the
--     supersession's transaction at the supersession's business time.
-- No foreign key leaves cargo_evt: a subject is another context's shipment or consolidation id.
CREATE SCHEMA IF NOT EXISTS cargo_evt;

CREATE TABLE cargo_evt.evidence (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 evidence_id text NOT NULL CHECK (length(btrim(evidence_id)) BETWEEN 1 AND 64),
 subject_kind text NOT NULL CHECK (subject_kind IN ('SHIPMENT','CONSOLIDATION')),
 subject_id text NOT NULL CHECK (length(btrim(subject_id)) BETWEEN 1 AND 64),
 code text NOT NULL CONSTRAINT evidence_code CHECK (code IN ('PICKED_UP','RECEIVED_FROM_FLIGHT','DEVANNED','DESTINATION_RELEASED',
   'ARRIVAL_NOTIFIED','COLLECTED','OUT_FOR_DELIVERY','DELIVERED')),
 classifier text NOT NULL CHECK (classifier IN ('ACTUAL','ESTIMATED')),
 event_at timestamptz NOT NULL,
 document_source text NOT NULL CHECK (length(btrim(document_source)) BETWEEN 1 AND 200),
 document_reference text NOT NULL CHECK (length(btrim(document_reference)) BETWEEN 1 AND 200),
 document_sha256 char(64) CHECK (document_sha256 ~ '^[0-9a-f]{64}$'),
 transport text CHECK (length(transport) BETWEEN 1 AND 200),
 location text CHECK (length(location) BETWEEN 1 AND 200),
 pieces bigint,
 total_pieces bigint,
 note text CHECK (length(note) BETWEEN 1 AND 1000),
 supersedes text,
 rerecords text,
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, evidence_id),
 CONSTRAINT evidence_pieces CHECK ((pieces IS NULL) = (total_pieces IS NULL) AND (pieces IS NULL OR (pieces > 0 AND pieces <= total_pieces))),
 CONSTRAINT evidence_actual_not_ahead CHECK (classifier <> 'ACTUAL' OR event_at <= recorded_at),
 CONSTRAINT evidence_supersedes_another CHECK (supersedes IS DISTINCT FROM evidence_id AND rerecords IS DISTINCT FROM evidence_id),
 CONSTRAINT evidence_correction_or_rerecord CHECK (supersedes IS NULL OR rerecords IS NULL),
 CONSTRAINT evidence_supersedes_evidence FOREIGN KEY (tenant_id, supersedes) REFERENCES cargo_evt.evidence (tenant_id, evidence_id),
 CONSTRAINT evidence_rerecords_evidence FOREIGN KEY (tenant_id, rerecords) REFERENCES cargo_evt.evidence (tenant_id, evidence_id)
);
CREATE INDEX evidence_of_subject ON cargo_evt.evidence (tenant_id, subject_kind, subject_id, evidence_id);
CREATE UNIQUE INDEX evidence_corrects_once ON cargo_evt.evidence (tenant_id, supersedes) WHERE supersedes IS NOT NULL;
CREATE UNIQUE INDEX evidence_rerecords_once ON cargo_evt.evidence (tenant_id, rerecords) WHERE rerecords IS NOT NULL;
-- The same fact once: by its columns, not by a digest the writer computes. A correction (supersedes) is another fact
-- than the evidence it corrects; a fact recorded anew (rerecords) is told from the superseded evidence it follows.
CREATE UNIQUE INDEX evidence_once ON cargo_evt.evidence (tenant_id, subject_kind, subject_id, code, classifier, event_at, document_source,
  document_reference, coalesce(supersedes, ''), coalesce(rerecords, ''));

-- Evidence that no longer stands: corrected by new_evidence_id, or retracted (no new evidence). Once per evidence.
CREATE TABLE cargo_evt.evidence_supersession (
 tenant_id text NOT NULL,
 evidence_id text NOT NULL,
 new_evidence_id text,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
 superseded_by text NOT NULL CHECK (length(btrim(superseded_by)) > 0),
 superseded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, evidence_id),
 CONSTRAINT evidence_supersession_of FOREIGN KEY (tenant_id, evidence_id) REFERENCES cargo_evt.evidence (tenant_id, evidence_id),
 CONSTRAINT evidence_supersession_by FOREIGN KEY (tenant_id, new_evidence_id) REFERENCES cargo_evt.evidence (tenant_id, evidence_id),
 CONSTRAINT evidence_supersession_another CHECK (new_evidence_id IS DISTINCT FROM evidence_id)
);
CREATE UNIQUE INDEX evidence_supersession_new_once ON cargo_evt.evidence_supersession (tenant_id, new_evidence_id) WHERE new_evidence_id IS NOT NULL;

CREATE TABLE cargo_evt.command_receipt (
 tenant_id text NOT NULL,
 command_id text NOT NULL,
 request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
 result_type text NOT NULL CHECK (result_type = 'Evidence'),
 result_id text NOT NULL,
 completed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, command_id)
);

-- Evidence and its supersessions are never changed or deleted.
CREATE FUNCTION cargo_evt.refuse_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  RAISE EXCEPTION 'cargo_evt: % rows are immutable', TG_TABLE_NAME USING ERRCODE = 'check_violation', CONSTRAINT = 'evidence_immutable';
END $fn$;
CREATE TRIGGER evidence_immutable BEFORE UPDATE OR DELETE ON cargo_evt.evidence FOR EACH ROW EXECUTE FUNCTION cargo_evt.refuse_change();
CREATE TRIGGER evidence_supersession_immutable BEFORE UPDATE OR DELETE ON cargo_evt.evidence_supersession FOR EACH ROW
  EXECUTE FUNCTION cargo_evt.refuse_change();

-- Evidence names evidence recorded before it: a row that corrects or re-records a row of its own statement is refused,
-- so that no two rows name each other.
CREATE FUNCTION cargo_evt.check_names_recorded() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (NEW.supersedes IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_evt.evidence WHERE tenant_id = NEW.tenant_id AND evidence_id = NEW.supersedes))
     OR (NEW.rerecords IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_evt.evidence WHERE tenant_id = NEW.tenant_id AND evidence_id = NEW.rerecords)) THEN
    RAISE EXCEPTION 'cargo_evt: evidence %/% names evidence that is not recorded', NEW.tenant_id, NEW.evidence_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'evidence_names_recorded';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER evidence_names_recorded BEFORE INSERT ON cargo_evt.evidence FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_names_recorded();

-- One standing statement of a fact. A writer of a fact takes the fact's lock until its transaction ends, so that the
-- check at commit sees every other writer's committed rows; the check refuses evidence that stands beside other
-- standing evidence of the same subject, milestone, classifier, event time and document.
CREATE FUNCTION cargo_evt.lock_fact() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended(concat_ws(chr(31), 'cargo_evt.evidence', NEW.tenant_id, NEW.subject_kind, NEW.subject_id, NEW.code,
    NEW.classifier, extract(epoch FROM NEW.event_at)::text, NEW.document_source, NEW.document_reference), 0));
  RETURN NEW;
END $fn$;
CREATE TRIGGER evidence_fact_lock BEFORE INSERT ON cargo_evt.evidence FOR EACH ROW EXECUTE FUNCTION cargo_evt.lock_fact();

CREATE FUNCTION cargo_evt.check_one_stands() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_evt.evidence o WHERE o.tenant_id = NEW.tenant_id AND o.evidence_id = NEW.evidence_id) THEN
    RAISE EXCEPTION 'cargo_evt: the check of evidence %/% cannot see it', NEW.tenant_id, NEW.evidence_id
      USING ERRCODE = 'unique_violation', CONSTRAINT = 'evidence_one_stands';
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_evt.evidence_supersession x WHERE x.tenant_id = NEW.tenant_id AND x.evidence_id = NEW.evidence_id) THEN
    RETURN NULL;
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_evt.evidence o
      WHERE o.tenant_id = NEW.tenant_id AND o.evidence_id <> NEW.evidence_id
        AND (o.subject_kind, o.subject_id, o.code, o.classifier, o.event_at, o.document_source, o.document_reference)
          = (NEW.subject_kind, NEW.subject_id, NEW.code, NEW.classifier, NEW.event_at, NEW.document_source, NEW.document_reference)
        AND NOT EXISTS (SELECT 1 FROM cargo_evt.evidence_supersession x WHERE x.tenant_id = o.tenant_id AND x.evidence_id = o.evidence_id)) THEN
    RAISE EXCEPTION 'cargo_evt: other evidence of the fact of evidence %/% stands', NEW.tenant_id, NEW.evidence_id
      USING ERRCODE = 'unique_violation', CONSTRAINT = 'evidence_one_stands';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER evidence_one_stands AFTER INSERT ON cargo_evt.evidence DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_one_stands();

-- At commit: a correction and its supersession are one. Evidence that names the evidence it corrects is the new
-- evidence of that evidence's supersession, of the same subject, milestone and classifier; a supersession that names new
-- evidence is of evidence that new evidence names, recorded at the supersession's business time; a supersession is of
-- evidence the transaction can see and is not dated before it.
CREATE FUNCTION cargo_evt.check_supersession() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  old cargo_evt.evidence;
  fresh cargo_evt.evidence;
  s cargo_evt.evidence_supersession;
  named text; -- the evidence corrected, as the new row names it
BEGIN
  IF TG_TABLE_NAME = 'evidence' THEN
    IF NEW.supersedes IS NULL THEN
      RETURN NULL;
    END IF;
    named := NEW.supersedes;
    SELECT * INTO s FROM cargo_evt.evidence_supersession WHERE tenant_id = NEW.tenant_id AND evidence_id = named;
    fresh := NEW;
  ELSE
    s := NEW;
    named := NEW.evidence_id;
    SELECT * INTO fresh FROM cargo_evt.evidence WHERE tenant_id = NEW.tenant_id AND evidence_id = NEW.new_evidence_id;
  END IF;
  SELECT * INTO old FROM cargo_evt.evidence WHERE tenant_id = s.tenant_id AND evidence_id = s.evidence_id;
  IF s.evidence_id IS NULL OR old.evidence_id IS NULL OR s.new_evidence_id IS DISTINCT FROM fresh.evidence_id
     OR (fresh.evidence_id IS NOT NULL AND (fresh.supersedes IS DISTINCT FROM s.evidence_id OR fresh.recorded_at IS DISTINCT FROM s.superseded_at
       OR (fresh.subject_kind, fresh.subject_id, fresh.code, fresh.classifier) IS DISTINCT FROM (old.subject_kind, old.subject_id, old.code, old.classifier))) THEN
    RAISE EXCEPTION 'cargo_evt: a correction of evidence %/% is new evidence of the same subject, milestone and classifier, written with its supersession',
      NEW.tenant_id, named USING ERRCODE = 'check_violation', CONSTRAINT = 'evidence_correction';
  END IF;
  IF s.superseded_at < old.recorded_at THEN
    RAISE EXCEPTION 'cargo_evt: the supersession of evidence %/% is dated before it', s.tenant_id, s.evidence_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'evidence_supersession_time';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER evidence_correction AFTER INSERT ON cargo_evt.evidence DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_supersession();
CREATE CONSTRAINT TRIGGER evidence_supersession_correction AFTER INSERT ON cargo_evt.evidence_supersession DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_supersession();

-- At commit: evidence that records a fact anew follows evidence of the same fact that was evidence of its own (no
-- correction) and that nothing stands in the place of: it was retracted, or its corrections ended in a retraction.
CREATE FUNCTION cargo_evt.check_rerecord() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  old cargo_evt.evidence;
  cur text;
  nxt text;
  seen boolean;
BEGIN
  IF NEW.rerecords IS NULL THEN
    RETURN NULL;
  END IF;
  SELECT * INTO old FROM cargo_evt.evidence WHERE tenant_id = NEW.tenant_id AND evidence_id = NEW.rerecords;
  cur := NEW.rerecords;
  LOOP -- follow the corrections to their end: a retraction, or evidence that stands
    SELECT true, x.new_evidence_id INTO seen, nxt FROM cargo_evt.evidence_supersession x WHERE x.tenant_id = NEW.tenant_id AND x.evidence_id = cur;
    EXIT WHEN seen IS NOT TRUE OR nxt IS NULL;
    cur := nxt;
  END LOOP;
  IF old.evidence_id IS NULL OR old.supersedes IS NOT NULL OR seen IS NOT TRUE
     OR (old.subject_kind, old.subject_id, old.code, old.classifier, old.event_at, old.document_source, old.document_reference)
        IS DISTINCT FROM (NEW.subject_kind, NEW.subject_id, NEW.code, NEW.classifier, NEW.event_at, NEW.document_source, NEW.document_reference) THEN
    RAISE EXCEPTION 'cargo_evt: evidence %/% records anew the fact of evidence of its own that nothing stands in the place of', NEW.tenant_id, NEW.evidence_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'evidence_rerecord';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER evidence_rerecord AFTER INSERT ON cargo_evt.evidence DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_rerecord();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['evidence','evidence_supersession','command_receipt'] LOOP
    EXECUTE format('ALTER TABLE cargo_evt.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_evt.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_evt.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
