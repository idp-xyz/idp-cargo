-- IDP-Cargo CUS (V2.155) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Screening (验收标准_阶段7_报关与舱单.md 六 "V2.153：筛查", 三 6, 二十一; the owner's thirty-fifth decision 3 and 4):
--   * a tenant's lists (its own, 十九 3), each of a kind (the Chinese lists hold, the foreign ones hint); versions
--     numbered, IMPORTED with their source, digest and entries, made ACTIVE by another person than who imported them
--     (the one active before SUPERSEDED in the same transaction); at most one IMPORTED and one ACTIVE; entries written
--     with their version only;
--   * a case per subject (a party, with who last recorded its identifiers; an address an order overrides, with its order
--     and who entered it: the run's operator); runs numbered, each reading every list's active version, verified ones
--     only, with its matches (each naming its entry by what it says; a match of a Chinese list at MEDIUM or HIGH holds);
--     the outcome HELD exactly when a match holds, HINT when another matches, CLEAR with none;
--   * decisions on the case's latest run: a RELEASE of a HELD run (not by the run's operator), a REVIEW of the release
--     of a HIGH match by another person (not the operator, not before the release), a CONFIRM of a held run not released
--     with its report (REPORTED or NOT_REQUIRED and its detail); a confirmed hit is final: no run holding on an entry once
--     confirmed is released or reviewed, the entry held while listed though the subject no longer matches it
--     (matched_on 'confirmed'; 二十四, the owner's thirty-seventh decision 1).
-- Everything is immutable but a version's status and verification. Writers hold the list's or the case's row.
-- 000001 to 000004 are unchanged. Locks: new tables; command_receipt's result type check is replaced (an ACCESS
-- EXCLUSIVE lock on that table, briefly).

ALTER TABLE cargo_cus.command_receipt DROP CONSTRAINT command_receipt_result_type,
  ADD CONSTRAINT command_receipt_result_type CHECK (result_type IN ('Capability','Case','Declaration','Blocked','CustomsReceipt','Manifest',
    'ScreeningList','ScreeningCase'));

CREATE TABLE cargo_cus.screening_list (
 tenant_id text NOT NULL,
 list_id text NOT NULL CHECK (list_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
 kind text NOT NULL CHECK (kind IN ('CN_EXPORT_CONTROL','CN_EXPORT_CONTROL_WATCH','CN_UNRELIABLE_ENTITY','CN_COUNTERMEASURE','US_LIST','EU_LIST')),
 title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 200),
 created_by text NOT NULL CHECK (length(btrim(created_by)) > 0),
 created_at timestamptz NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 PRIMARY KEY (tenant_id, list_id)
);

CREATE TABLE cargo_cus.screening_list_version (
 tenant_id text NOT NULL,
 list_id text NOT NULL,
 version integer NOT NULL CHECK (version > 0),
 source_url text NOT NULL CHECK (source_url ~ '^https?://' AND length(source_url) <= 500),
 retrieved_at timestamptz NOT NULL,
 sha256 char(64) NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 status text NOT NULL CHECK (status IN ('IMPORTED','ACTIVE','SUPERSEDED')),
 imported_by text NOT NULL CHECK (length(btrim(imported_by)) > 0),
 imported_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 verified_by text CHECK (length(btrim(verified_by)) > 0),
 verified_at timestamptz,
 PRIMARY KEY (tenant_id, list_id, version),
 FOREIGN KEY (tenant_id, list_id) REFERENCES cargo_cus.screening_list (tenant_id, list_id),
 CONSTRAINT screening_version_verified CHECK ((status = 'IMPORTED') = (verified_by IS NULL) AND (verified_by IS NULL) = (verified_at IS NULL)
   AND (verified_by IS NULL OR (verified_by <> imported_by AND verified_at >= imported_at)) AND retrieved_at <= imported_at)
);
CREATE UNIQUE INDEX screening_version_one_imported ON cargo_cus.screening_list_version (tenant_id, list_id) WHERE status = 'IMPORTED';
CREATE UNIQUE INDEX screening_version_one_active ON cargo_cus.screening_list_version (tenant_id, list_id) WHERE status = 'ACTIVE';

CREATE TABLE cargo_cus.screening_list_entry (
 tenant_id text NOT NULL,
 list_id text NOT NULL,
 version integer NOT NULL,
 entry_no integer NOT NULL CHECK (entry_no > 0),
 name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 500),
 aliases text[] NOT NULL DEFAULT '{}',
 identifiers text[] NOT NULL DEFAULT '{}',
 country text NOT NULL DEFAULT '' CHECK (length(country) <= 8),
 raw text NOT NULL DEFAULT '' CHECK (length(raw) <= 4000),
 PRIMARY KEY (tenant_id, list_id, version, entry_no),
 FOREIGN KEY (tenant_id, list_id, version) REFERENCES cargo_cus.screening_list_version (tenant_id, list_id, version)
);

CREATE TABLE cargo_cus.screening_case (
 tenant_id text NOT NULL,
 case_id text NOT NULL CHECK (case_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
 subject_kind text NOT NULL CHECK (subject_kind IN ('PARTY','ORDER_ADDRESS')),
 subject_id text NOT NULL CHECK (length(btrim(subject_id)) BETWEEN 1 AND 200),
 order_id text CHECK (length(btrim(order_id)) BETWEEN 1 AND 128),
 created_at timestamptz NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, case_id),
 CONSTRAINT screening_case_order CHECK ((subject_kind = 'ORDER_ADDRESS') = (order_id IS NOT NULL))
);
CREATE UNIQUE INDEX screening_case_of_subject ON cargo_cus.screening_case (tenant_id, subject_kind, subject_id);

CREATE TABLE cargo_cus.screening_run (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 run_no integer NOT NULL CHECK (run_no > 0),
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 subject_name text NOT NULL,
 subject_aliases text[] NOT NULL DEFAULT '{}',
 subject_identifiers text[] NOT NULL DEFAULT '{}',
 subject_country text NOT NULL DEFAULT '',
 operator text,
 lists jsonb NOT NULL CHECK (jsonb_typeof(lists) = 'array'),
 outcome text NOT NULL CHECK (outcome IN ('CLEAR','HINT','HELD')),
 screened_by text NOT NULL CHECK (length(btrim(screened_by)) > 0),
 screened_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, run_no),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_cus.screening_case (tenant_id, case_id)
);
CREATE INDEX screening_run_recent ON cargo_cus.screening_run (tenant_id, screened_at);

CREATE TABLE cargo_cus.screening_match (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 run_no integer NOT NULL,
 match_no integer NOT NULL CHECK (match_no > 0),
 list_id text NOT NULL,
 list_version integer NOT NULL,
 entry_no integer NOT NULL,
 entity text NOT NULL CHECK (length(entity) BETWEEN 1 AND 100),
 level text NOT NULL CHECK (level IN ('HIGH','MEDIUM','LOW')),
 holds boolean NOT NULL,
 matched_on text NOT NULL CHECK (matched_on IN ('name','alias','identifier','confirmed')),
 PRIMARY KEY (tenant_id, case_id, run_no, match_no),
 FOREIGN KEY (tenant_id, case_id, run_no) REFERENCES cargo_cus.screening_run (tenant_id, case_id, run_no),
 FOREIGN KEY (tenant_id, list_id, list_version, entry_no) REFERENCES cargo_cus.screening_list_entry (tenant_id, list_id, version, entry_no)
);

CREATE TABLE cargo_cus.screening_decision (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 decision_no integer NOT NULL CHECK (decision_no > 0),
 run_no integer NOT NULL,
 kind text NOT NULL CHECK (kind IN ('RELEASE','REVIEW','CONFIRM')),
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 basis text CHECK (length(btrim(basis)) BETWEEN 1 AND 500),
 report text CHECK (report IN ('REPORTED','NOT_REQUIRED')),
 report_detail text CHECK (length(btrim(report_detail)) BETWEEN 1 AND 500),
 decided_by text NOT NULL CHECK (length(btrim(decided_by)) > 0),
 decided_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, decision_no),
 FOREIGN KEY (tenant_id, case_id, run_no) REFERENCES cargo_cus.screening_run (tenant_id, case_id, run_no),
 CONSTRAINT screening_decision_fields CHECK ((kind = 'RELEASE') = (basis IS NOT NULL) AND (kind = 'CONFIRM') = (report IS NOT NULL)
   AND (report IS NULL) = (report_detail IS NULL))
);

DO $immutable$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['screening_list_entry','screening_run','screening_match','screening_decision'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_cus.%I FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change()', tbl || '_immutable', tbl);
  END LOOP;
END $immutable$;
CREATE TRIGGER screening_list_kept BEFORE DELETE ON cargo_cus.screening_list FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
CREATE TRIGGER screening_version_kept BEFORE DELETE ON cargo_cus.screening_list_version FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();
CREATE TRIGGER screening_case_kept BEFORE DELETE ON cargo_cus.screening_case FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();

-- A list changes its revision only, by one.
CREATE FUNCTION cargo_cus.check_screening_list() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (NEW.tenant_id, NEW.list_id, NEW.kind, NEW.title, NEW.created_by, NEW.created_at) IS DISTINCT FROM (OLD.tenant_id, OLD.list_id, OLD.kind, OLD.title,
      OLD.created_by, OLD.created_at) OR NEW.revision <> OLD.revision + 1 THEN
    RAISE EXCEPTION 'cargo_cus: list %/% changes only its revision, by one', OLD.tenant_id, OLD.list_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_list_change';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_list_checked BEFORE UPDATE ON cargo_cus.screening_list FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_list();

-- A version follows the last, IMPORTED; then IMPORTED becomes ACTIVE (verified) and ACTIVE SUPERSEDED, nothing else
-- changes. The writer holds the list.
CREATE FUNCTION cargo_cus.check_screening_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.screening_list WHERE tenant_id = NEW.tenant_id AND list_id = NEW.list_id FOR NO KEY UPDATE;
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'IMPORTED' OR NEW.version <> coalesce((SELECT max(version) FROM cargo_cus.screening_list_version WHERE tenant_id = NEW.tenant_id
         AND list_id = NEW.list_id), 0) + 1 THEN
      RAISE EXCEPTION 'cargo_cus: version % of list %/% follows the last, IMPORTED', NEW.version, NEW.tenant_id, NEW.list_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_version_next';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.list_id, NEW.version, NEW.source_url, NEW.retrieved_at, NEW.sha256, NEW.imported_by, NEW.imported_at, NEW.entered_at)
       IS DISTINCT FROM (OLD.tenant_id, OLD.list_id, OLD.version, OLD.source_url, OLD.retrieved_at, OLD.sha256, OLD.imported_by, OLD.imported_at, OLD.entered_at)
     OR NOT ((OLD.status = 'IMPORTED' AND NEW.status = 'ACTIVE') OR (OLD.status = 'ACTIVE' AND NEW.status = 'SUPERSEDED'
       AND (NEW.verified_by, NEW.verified_at) IS NOT DISTINCT FROM (OLD.verified_by, OLD.verified_at))) THEN
    RAISE EXCEPTION 'cargo_cus: version % of list %/% is % and does not become % so', OLD.version, OLD.tenant_id, OLD.list_id, OLD.status, NEW.status
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_version_change';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_version_checked BEFORE INSERT OR UPDATE ON cargo_cus.screening_list_version FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_version();

-- At commit: a version has its entries; one superseded has a later one active.
CREATE FUNCTION cargo_cus.check_screening_versions() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_cus.screening_list_entry e WHERE e.tenant_id = NEW.tenant_id AND e.list_id = NEW.list_id AND e.version = NEW.version)
     OR (NEW.status = 'SUPERSEDED' AND NOT EXISTS (SELECT 1 FROM cargo_cus.screening_list_version v WHERE v.tenant_id = NEW.tenant_id
       AND v.list_id = NEW.list_id AND v.version > NEW.version AND v.status IN ('ACTIVE','SUPERSEDED'))) THEN
    RAISE EXCEPTION 'cargo_cus: version % of list %/% has its entries, and is superseded by a later one', NEW.version, NEW.tenant_id, NEW.list_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_versions_ordered';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER screening_versions_ordered AFTER INSERT OR UPDATE ON cargo_cus.screening_list_version DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_versions();

-- An entry is of a version written in the same transaction, IMPORTED.
CREATE FUNCTION cargo_cus.check_screening_entry() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  st text;
  mine boolean;
BEGIN
  -- xmin read by name: a row variable does not carry it
  SELECT v.status, v.xmin::text = (pg_current_xact_id()::xid)::text INTO st, mine FROM cargo_cus.screening_list_version v
    WHERE v.tenant_id = NEW.tenant_id AND v.list_id = NEW.list_id AND v.version = NEW.version FOR SHARE;
  IF st IS DISTINCT FROM 'IMPORTED' OR mine IS NOT TRUE THEN
    RAISE EXCEPTION 'cargo_cus: an entry of version % of list %/% is written with its version', NEW.version, NEW.tenant_id, NEW.list_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_entry_with_version';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_entry_checked BEFORE INSERT ON cargo_cus.screening_list_entry FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_entry();

-- A case changes its revision only, by one.
CREATE FUNCTION cargo_cus.check_screening_case() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (NEW.tenant_id, NEW.case_id, NEW.subject_kind, NEW.subject_id, NEW.order_id, NEW.created_at) IS DISTINCT FROM (OLD.tenant_id, OLD.case_id,
      OLD.subject_kind, OLD.subject_id, OLD.order_id, OLD.created_at) OR NEW.revision <> OLD.revision + 1 THEN
    RAISE EXCEPTION 'cargo_cus: screening case %/% changes only its revision, by one', OLD.tenant_id, OLD.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_case_change';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_case_checked BEFORE UPDATE ON cargo_cus.screening_case FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_case();

-- A run follows the last, not dated before it; the writer holds the case.
CREATE FUNCTION cargo_cus.check_screening_run() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  last cargo_cus.screening_run;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.screening_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR NO KEY UPDATE;
  SELECT * INTO last FROM cargo_cus.screening_run WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id ORDER BY run_no DESC LIMIT 1;
  IF NEW.run_no <> coalesce(last.run_no, 0) + 1 OR NEW.screened_at < last.screened_at THEN
    RAISE EXCEPTION 'cargo_cus: run % of screening case %/% follows the last, not dated before it', NEW.run_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_run_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_run_checked BEFORE INSERT ON cargo_cus.screening_run FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_run();

-- A match is of its case's latest run, written in the same transaction, against a version of a list the run names; it holds
-- exactly when its list is Chinese and it is MEDIUM or HIGH.
CREATE FUNCTION cargo_cus.check_screening_match() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  latest integer;
  lists jsonb;
  mine boolean;
  l cargo_cus.screening_list;
BEGIN
  -- the run written in this transaction (xmin read by name: a row variable does not carry it)
  SELECT r.run_no, r.lists, r.xmin::text = (pg_current_xact_id()::xid)::text INTO latest, lists, mine FROM cargo_cus.screening_run r
    WHERE r.tenant_id = NEW.tenant_id AND r.case_id = NEW.case_id ORDER BY r.run_no DESC LIMIT 1;
  SELECT * INTO l FROM cargo_cus.screening_list WHERE tenant_id = NEW.tenant_id AND list_id = NEW.list_id;
  IF latest IS DISTINCT FROM NEW.run_no OR mine IS NOT TRUE
     OR NOT EXISTS (SELECT 1 FROM cargo_cus.screening_list_version v WHERE v.tenant_id = NEW.tenant_id AND v.list_id = NEW.list_id
       AND v.version = NEW.list_version AND v.verified_by IS NOT NULL)
     OR NOT lists @> jsonb_build_array(jsonb_build_object('list_id', NEW.list_id, 'version', NEW.list_version))
     OR NEW.holds IS DISTINCT FROM (l.kind LIKE 'CN\_%' AND NEW.level IN ('MEDIUM','HIGH')) THEN
    RAISE EXCEPTION 'cargo_cus: match % of run %/%/% is of the run''s lists, verified, and holds exactly when a Chinese list matches at MEDIUM or HIGH',
      NEW.match_no, NEW.tenant_id, NEW.case_id, NEW.run_no USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_match_of_run';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_match_checked BEFORE INSERT ON cargo_cus.screening_match FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_match();

-- At commit: a run's outcome is HELD exactly when a match holds, HINT when another matches, CLEAR with none.
CREATE FUNCTION cargo_cus.check_screening_outcome() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  want text;
  r cargo_cus.screening_run;
BEGIN
  SELECT * INTO r FROM cargo_cus.screening_run WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND run_no = NEW.run_no;
  want := CASE
    WHEN EXISTS (SELECT 1 FROM cargo_cus.screening_match m WHERE m.tenant_id = r.tenant_id AND m.case_id = r.case_id AND m.run_no = r.run_no AND m.holds) THEN 'HELD'
    WHEN EXISTS (SELECT 1 FROM cargo_cus.screening_match m WHERE m.tenant_id = r.tenant_id AND m.case_id = r.case_id AND m.run_no = r.run_no) THEN 'HINT'
    ELSE 'CLEAR' END;
  IF r.outcome IS DISTINCT FROM want THEN
    RAISE EXCEPTION 'cargo_cus: run %/%/% is % but its matches make it %', r.tenant_id, r.case_id, r.run_no, r.outcome, want
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_run_outcome';
  END IF;
  -- the run read every list's active version, and only verified versions (the review of V2.155, M6)
  IF EXISTS (SELECT 1 FROM cargo_cus.screening_list_version v WHERE v.tenant_id = r.tenant_id AND v.status = 'ACTIVE'
       AND NOT r.lists @> jsonb_build_array(jsonb_build_object('list_id', v.list_id, 'version', v.version)))
     OR EXISTS (SELECT 1 FROM jsonb_array_elements(r.lists) x WHERE NOT EXISTS (SELECT 1 FROM cargo_cus.screening_list_version v
       WHERE v.tenant_id = r.tenant_id AND v.list_id = x->>'list_id' AND v.version = (x->>'version')::integer AND v.verified_by IS NOT NULL)) THEN
    RAISE EXCEPTION 'cargo_cus: run %/%/% reads every list''s active version, verified ones only', r.tenant_id, r.case_id, r.run_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_run_lists';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER screening_run_outcome AFTER INSERT ON cargo_cus.screening_run DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_outcome();
CREATE CONSTRAINT TRIGGER screening_match_outcome AFTER INSERT ON cargo_cus.screening_match DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_outcome();

-- A decision follows the last, on the case's latest run, HELD, not dated before it: a RELEASE (one, not by the run's
-- operator); a REVIEW of the run's release by another person; a CONFIRM (one). The writer holds the case.
CREATE FUNCTION cargo_cus.check_screening_decision() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  r cargo_cus.screening_run;
  rel cargo_cus.screening_decision;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM 1 FROM cargo_cus.screening_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR NO KEY UPDATE;
  SELECT * INTO r FROM cargo_cus.screening_run WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id ORDER BY run_no DESC LIMIT 1;
  SELECT * INTO rel FROM cargo_cus.screening_decision WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND run_no = NEW.run_no AND kind = 'RELEASE';
  IF NEW.decision_no <> coalesce((SELECT max(decision_no) FROM cargo_cus.screening_decision WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id), 0) + 1
     OR r.run_no IS DISTINCT FROM NEW.run_no OR r.outcome <> 'HELD' OR NEW.decided_at < r.screened_at
     OR EXISTS (SELECT 1 FROM cargo_cus.screening_decision d WHERE d.tenant_id = NEW.tenant_id AND d.case_id = NEW.case_id AND d.run_no = NEW.run_no
       AND (d.kind = NEW.kind OR d.kind = 'CONFIRM'))
     OR (NEW.kind IN ('RELEASE','REVIEW') AND NEW.decided_by IS NOT DISTINCT FROM r.operator)
     OR (NEW.kind = 'REVIEW' AND (rel.decision_no IS NULL OR rel.decided_by = NEW.decided_by OR NEW.decided_at < rel.decided_at
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.screening_match m WHERE m.tenant_id = NEW.tenant_id AND m.case_id = NEW.case_id AND m.run_no = NEW.run_no
         AND m.holds AND m.level = 'HIGH')))
     -- a confirmed hit is final: no run holding on an entry once confirmed is released or reviewed (the owner's
     -- thirty-seventh decision 1)
     OR (NEW.kind IN ('RELEASE','REVIEW') AND EXISTS (SELECT 1 FROM cargo_cus.screening_match m WHERE m.tenant_id = NEW.tenant_id
       AND m.case_id = NEW.case_id AND m.run_no = NEW.run_no AND m.holds AND m.entity IN (SELECT c.entity FROM cargo_cus.screening_match c
         JOIN cargo_cus.screening_decision d ON d.tenant_id = c.tenant_id AND d.case_id = c.case_id AND d.run_no = c.run_no AND d.kind = 'CONFIRM'
         WHERE c.tenant_id = NEW.tenant_id AND c.case_id = NEW.case_id AND c.holds)))
     -- a confirmation of a hold not released: not after a review, nor after the release of a run without a HIGH match
     OR (NEW.kind = 'CONFIRM' AND (EXISTS (SELECT 1 FROM cargo_cus.screening_decision d WHERE d.tenant_id = NEW.tenant_id AND d.case_id = NEW.case_id
       AND d.run_no = NEW.run_no AND d.kind = 'REVIEW') OR (rel.decision_no IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_cus.screening_match m
       WHERE m.tenant_id = NEW.tenant_id AND m.case_id = NEW.case_id AND m.run_no = NEW.run_no AND m.holds AND m.level = 'HIGH')))) THEN
    RAISE EXCEPTION 'cargo_cus: decision % (%) of screening case %/% does not follow', NEW.decision_no, NEW.kind, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'screening_decision_of_run';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER screening_decision_checked BEFORE INSERT ON cargo_cus.screening_decision FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_screening_decision();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['screening_list','screening_list_version','screening_list_entry','screening_case','screening_run','screening_match',
      'screening_decision'] LOOP
    EXECUTE format('ALTER TABLE cargo_cus.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_cus.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_cus.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
