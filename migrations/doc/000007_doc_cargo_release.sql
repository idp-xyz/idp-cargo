-- IDP-Cargo DOC V2.154, the cargo release case / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A house document's release at destination (验收标准_阶段7_报关与舱单.md 六 "V2.152：放货案", 三 5, 二十; the owner's
-- thirty-fifth decision; the design's DDD-028 to 032):
--   * one case open per house document (HAWB, HBL, house sea waybill), opened on an issued document (its originals
--     surrendered or not), closed once with its reason while no authorization is in force;
--   * checks, numbered, each with the four conditions (CUSTOMS, DOCUMENT_CONTROL, CREDIT, SCREENING) and their results
--     and bases; credit overrides with their reasons;
--   * authorizations, numbered, each made on the case's latest check, made with it and passing (every condition PASSED
--     or NOT_ENABLED), while no earlier one is in force (revoked, or past its cut-off date); a cut-off after it;
--   * one revocation of an authorization in force, with its reason, LATE exactly when the agent reported the release
--     under it (nothing is undone, DDD-032);
--   * the sendings to the authorization's agent (the instruction made with the authorization, the notice with the
--     revocation), with their outcomes (PREPARED, then SENT, FAILED or UNKNOWN; UNKNOWN then SENT or FAILED; SENT names
--     the channel's reference); a sending's status is its last outcome's;
--   * the agent's reports: the cargo released under the latest authorization, not before it; an original surrendered at
--     destination, of a document issued as originals, once per serial.
-- Every record is immutable but the case's status and the sendings' status. Writers hold the case's row. "In force" is
-- judged both at the record's time and at the database's clock, and no record is dated more than five minutes ahead of
-- it (the record window's skew; the review of V2.154, H2, and its recheck, N1); an authorization the agent used (a release reported
-- under it) is spent: the case closes without revoking it (二十二 1). The tables of 000001 through 000006 are not
-- touched; only the receipt's list of result types is extended.

CREATE TABLE cargo_doc.release_case (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 case_id text NOT NULL CHECK (case_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
 document_id text NOT NULL,
 kind text NOT NULL CHECK (kind IN ('HAWB','HBL','HOUSE_SEA_WAYBILL')),
 shipment_id text NOT NULL CHECK (length(btrim(shipment_id)) BETWEEN 1 AND 128),
 legal_entity_id text NOT NULL CHECK (length(btrim(legal_entity_id)) BETWEEN 1 AND 128),
 release_type text NOT NULL CHECK (release_type IN ('CONSIGNEE_NAMED','EXPRESS','ORIGINALS','SEA_WAYBILL')),
 original_count integer NOT NULL CHECK (original_count BETWEEN 0 AND 9),
 status text NOT NULL CHECK (status IN ('OPEN','CLOSED')),
 close_reason text CHECK (length(btrim(close_reason)) BETWEEN 1 AND 500),
 closed_by text CHECK (length(btrim(closed_by)) > 0),
 closed_at timestamptz,
 opened_by text NOT NULL CHECK (length(btrim(opened_by)) > 0),
 opened_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, case_id),
 FOREIGN KEY (tenant_id, document_id) REFERENCES cargo_doc.transport_document (tenant_id, document_id),
 CONSTRAINT release_case_closed CHECK ((status = 'CLOSED') = (close_reason IS NOT NULL) AND (close_reason IS NULL) = (closed_by IS NULL)
   AND (closed_by IS NULL) = (closed_at IS NULL)),
 CONSTRAINT release_case_originals CHECK ((release_type = 'ORIGINALS') = (original_count > 0))
);
CREATE UNIQUE INDEX release_case_one_open ON cargo_doc.release_case (tenant_id, document_id) WHERE status = 'OPEN';
CREATE INDEX release_case_of_shipment ON cargo_doc.release_case (tenant_id, shipment_id);

CREATE TABLE cargo_doc.release_check (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 check_no integer NOT NULL CHECK (check_no > 0),
 document_version integer NOT NULL CHECK (document_version > 0),
 checked_by text NOT NULL CHECK (length(btrim(checked_by)) > 0),
 checked_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, check_no),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_doc.release_case (tenant_id, case_id)
);

CREATE TABLE cargo_doc.release_check_condition (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 check_no integer NOT NULL,
 condition text NOT NULL CHECK (condition IN ('CUSTOMS','DOCUMENT_CONTROL','CREDIT','SCREENING')),
 result text NOT NULL CHECK (result IN ('PASSED','FAILED','UNKNOWN','NOT_ENABLED')),
 basis text NOT NULL CHECK (length(btrim(basis)) BETWEEN 1 AND 500),
 PRIMARY KEY (tenant_id, case_id, check_no, condition),
 FOREIGN KEY (tenant_id, case_id, check_no) REFERENCES cargo_doc.release_check (tenant_id, case_id, check_no)
);

CREATE TABLE cargo_doc.release_credit_override (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 override_no integer NOT NULL CHECK (override_no > 0),
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 overridden_by text NOT NULL CHECK (length(btrim(overridden_by)) > 0),
 overridden_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, override_no),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_doc.release_case (tenant_id, case_id)
);

CREATE TABLE cargo_doc.release_authorization (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 authorization_no integer NOT NULL CHECK (authorization_no > 0),
 check_no integer NOT NULL,
 agent_party_id text NOT NULL CHECK (length(btrim(agent_party_id)) BETWEEN 1 AND 128),
 release_to text NOT NULL CHECK (length(btrim(release_to)) BETWEEN 1 AND 500),
 valid_until timestamptz,
 authorized_by text NOT NULL CHECK (length(btrim(authorized_by)) > 0),
 authorized_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, authorization_no),
 FOREIGN KEY (tenant_id, case_id, check_no) REFERENCES cargo_doc.release_check (tenant_id, case_id, check_no),
 CONSTRAINT release_authorization_until CHECK (valid_until IS NULL OR valid_until > authorized_at)
);

CREATE TABLE cargo_doc.release_revocation (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 authorization_no integer NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 late boolean NOT NULL,
 revoked_by text NOT NULL CHECK (length(btrim(revoked_by)) > 0),
 revoked_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, authorization_no),
 FOREIGN KEY (tenant_id, case_id, authorization_no) REFERENCES cargo_doc.release_authorization (tenant_id, case_id, authorization_no)
);

CREATE TABLE cargo_doc.release_sending (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 sending_no integer NOT NULL CHECK (sending_no > 0),
 kind text NOT NULL CHECK (kind IN ('INSTRUCTION','REVOCATION')),
 authorization_no integer NOT NULL,
 recipient_party_id text NOT NULL CHECK (length(btrim(recipient_party_id)) BETWEEN 1 AND 128),
 channel text NOT NULL CHECK (channel IN ('EMAIL_PDF','PRINT_HANDOVER','PORTAL')),
 template text NOT NULL CHECK (length(btrim(template)) BETWEEN 1 AND 64),
 pdf_sha256 char(64) NOT NULL CHECK (pdf_sha256 ~ '^[0-9a-f]{64}$'),
 status text NOT NULL CHECK (status IN ('PREPARED','SENT','FAILED','UNKNOWN')),
 prepared_by text NOT NULL CHECK (length(btrim(prepared_by)) > 0),
 prepared_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, sending_no),
 FOREIGN KEY (tenant_id, case_id, authorization_no) REFERENCES cargo_doc.release_authorization (tenant_id, case_id, authorization_no)
);

CREATE TABLE cargo_doc.release_sending_outcome (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 sending_no integer NOT NULL,
 outcome_no integer NOT NULL CHECK (outcome_no > 0),
 outcome text NOT NULL CHECK (outcome IN ('SENT','FAILED','UNKNOWN')),
 reference text CHECK (length(btrim(reference)) BETWEEN 1 AND 200),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, sending_no, outcome_no),
 FOREIGN KEY (tenant_id, case_id, sending_no) REFERENCES cargo_doc.release_sending (tenant_id, case_id, sending_no),
 CONSTRAINT release_sending_outcome_reference CHECK (outcome <> 'SENT' OR reference IS NOT NULL)
);

CREATE TABLE cargo_doc.release_report (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 report_no integer NOT NULL CHECK (report_no > 0),
 kind text NOT NULL CHECK (kind IN ('RELEASED','ORIGINAL_SURRENDERED')),
 authorization_no integer,
 original_serial integer CHECK (original_serial BETWEEN 1 AND 9),
 delivered_to text CHECK (length(btrim(delivered_to)) BETWEEN 1 AND 500),
 reported_at timestamptz NOT NULL,
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) NOT NULL CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, report_no),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_doc.release_case (tenant_id, case_id),
 CONSTRAINT release_report_kind CHECK ((kind = 'RELEASED') = (authorization_no IS NOT NULL) AND (kind = 'RELEASED') = (delivered_to IS NOT NULL)
   AND (kind = 'ORIGINAL_SURRENDERED') = (original_serial IS NOT NULL) AND reported_at <= recorded_at)
);
CREATE UNIQUE INDEX release_report_original_once ON cargo_doc.release_report (tenant_id, case_id, original_serial) WHERE kind = 'ORIGINAL_SURRENDERED';
CREATE UNIQUE INDEX release_report_released_once ON cargo_doc.release_report (tenant_id, case_id, authorization_no) WHERE kind = 'RELEASED';

DO $immutable$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['release_check','release_check_condition','release_credit_override','release_authorization','release_revocation',
      'release_sending_outcome','release_report'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_doc.%I FOR EACH ROW EXECUTE FUNCTION cargo_doc.reject_row_change()',
      tbl || '_immutable', tbl);
  END LOOP;
END $immutable$;
CREATE TRIGGER release_case_kept BEFORE DELETE ON cargo_doc.release_case FOR EACH ROW EXECUTE FUNCTION cargo_doc.reject_row_change();
CREATE TRIGGER release_sending_kept BEFORE DELETE ON cargo_doc.release_sending FOR EACH ROW EXECUTE FUNCTION cargo_doc.reject_row_change();

-- An authorization in force at a time: given by then, not revoked, before its cut-off; live: in force, not used.
CREATE FUNCTION cargo_doc.release_in_force(t text, c text, a integer, at timestamptz) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT EXISTS (SELECT 1 FROM cargo_doc.release_authorization x WHERE x.tenant_id = t AND x.case_id = c AND x.authorization_no = a
    AND x.authorized_at <= at AND (x.valid_until IS NULL OR x.valid_until > at)
    AND NOT EXISTS (SELECT 1 FROM cargo_doc.release_revocation r WHERE r.tenant_id = t AND r.case_id = c AND r.authorization_no = a))
$fn$;
CREATE FUNCTION cargo_doc.release_live(t text, c text, a integer, at timestamptz) RETURNS boolean LANGUAGE sql STABLE AS $fn$
  SELECT cargo_doc.release_in_force(t, c, a, at) AND NOT EXISTS (SELECT 1 FROM cargo_doc.release_report p WHERE p.tenant_id = t AND p.case_id = c
    AND p.kind = 'RELEASED' AND p.authorization_no = a)
$fn$;

-- A record's time is not more than the record window's skew ahead of the database's clock.
CREATE FUNCTION cargo_doc.release_not_ahead(at timestamptz, what text) RETURNS void LANGUAGE plpgsql AS $fn$
BEGIN
  IF at > statement_timestamp() + interval '5 minutes' THEN
    RAISE EXCEPTION 'cargo_doc: % is dated ahead of the database clock', what USING ERRCODE = 'check_violation', CONSTRAINT = 'release_time_ahead';
  END IF;
END $fn$;

-- A case opens at revision 1 on an issued house document of its kind, legal entity and shipment, OPEN; it changes only
-- its status (OPEN to CLOSED, once, while no authorization is live then), its revision (by one) and updated_at.
CREATE FUNCTION cargo_doc.check_release_case() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  d cargo_doc.transport_document;
  last integer;
BEGIN
  IF TG_OP = 'INSERT' THEN
    SELECT * INTO d FROM cargo_doc.transport_document WHERE tenant_id = NEW.tenant_id AND document_id = NEW.document_id;
    PERFORM cargo_doc.release_not_ahead(NEW.opened_at, 'a release case');
    IF NEW.status <> 'OPEN' OR NEW.revision <> 1 OR d.kind IS DISTINCT FROM NEW.kind OR d.state NOT IN ('ISSUED','SURRENDERED')
       OR d.legal_entity_id IS DISTINCT FROM NEW.legal_entity_id OR d.shipment_id IS DISTINCT FROM NEW.shipment_id THEN
      RAISE EXCEPTION 'cargo_doc: release case %/% opens OPEN at revision 1 on an issued house document of its kind', NEW.tenant_id, NEW.case_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'release_case_opened';
    END IF;
    RETURN NEW;
  END IF;
  SELECT max(authorization_no) INTO last FROM cargo_doc.release_authorization WHERE tenant_id = OLD.tenant_id AND case_id = OLD.case_id;
  IF (NEW.tenant_id, NEW.case_id, NEW.document_id, NEW.kind, NEW.shipment_id, NEW.legal_entity_id, NEW.release_type, NEW.original_count, NEW.opened_by,
      NEW.opened_at, NEW.entered_at) IS DISTINCT FROM (OLD.tenant_id, OLD.case_id, OLD.document_id, OLD.kind, OLD.shipment_id, OLD.legal_entity_id,
      OLD.release_type, OLD.original_count, OLD.opened_by, OLD.opened_at, OLD.entered_at)
     OR NEW.revision <> OLD.revision + 1 OR (OLD.status = 'CLOSED' AND (NEW.status, NEW.close_reason, NEW.closed_by, NEW.closed_at)
       IS DISTINCT FROM (OLD.status, OLD.close_reason, OLD.closed_by, OLD.closed_at))
     OR (OLD.status = 'OPEN' AND NEW.status = 'CLOSED' AND (NEW.closed_at > statement_timestamp() + interval '5 minutes' OR last IS NOT NULL
       AND (cargo_doc.release_live(NEW.tenant_id, NEW.case_id, last, NEW.closed_at) OR cargo_doc.release_live(NEW.tenant_id, NEW.case_id, last, statement_timestamp())))) THEN
    RAISE EXCEPTION 'cargo_doc: release case %/% changes only its revision, by one, and closes once while no authorization is in force',
      OLD.tenant_id, OLD.case_id USING ERRCODE = 'check_violation', CONSTRAINT = 'release_case_change';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_case_checked BEFORE INSERT OR UPDATE ON cargo_doc.release_case FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_case();

-- A record of an open case follows its kind's last (numbered from 1, not dated before it); the writer holds the case.
CREATE FUNCTION cargo_doc.release_open(t text, c text) RETURNS cargo_doc.release_case LANGUAGE plpgsql AS $fn$
DECLARE
  rc cargo_doc.release_case;
BEGIN
  SELECT * INTO rc FROM cargo_doc.release_case WHERE tenant_id = t AND case_id = c FOR NO KEY UPDATE;
  IF rc.status IS DISTINCT FROM 'OPEN' THEN
    RAISE EXCEPTION 'cargo_doc: release case %/% is not open', t, c USING ERRCODE = 'check_violation', CONSTRAINT = 'release_case_open';
  END IF;
  RETURN rc;
END $fn$;

CREATE FUNCTION cargo_doc.check_release_check() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  rc cargo_doc.release_case;
  last cargo_doc.release_check;
BEGIN
  rc := cargo_doc.release_open(NEW.tenant_id, NEW.case_id);
  PERFORM cargo_doc.release_not_ahead(NEW.checked_at, 'a check');
  SELECT * INTO last FROM cargo_doc.release_check WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id ORDER BY check_no DESC LIMIT 1;
  IF NEW.check_no <> coalesce(last.check_no, 0) + 1 OR NEW.checked_at < coalesce(last.checked_at, rc.opened_at) THEN
    RAISE EXCEPTION 'cargo_doc: check % of release case %/% follows the last, not dated before it', NEW.check_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_check_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_check_checked BEFORE INSERT ON cargo_doc.release_check FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_check();

-- At commit: a check has the four conditions.
CREATE FUNCTION cargo_doc.check_release_check_conditions() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (SELECT count(*) FROM cargo_doc.release_check_condition WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND check_no = NEW.check_no) <> 4 THEN
    RAISE EXCEPTION 'cargo_doc: check % of release case %/% records the four conditions', NEW.check_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_check_conditions';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER release_check_conditions AFTER INSERT ON cargo_doc.release_check DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_check_conditions();
CREATE CONSTRAINT TRIGGER release_check_condition_count AFTER INSERT ON cargo_doc.release_check_condition DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_check_conditions();

CREATE FUNCTION cargo_doc.check_release_override() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  rc cargo_doc.release_case;
BEGIN
  rc := cargo_doc.release_open(NEW.tenant_id, NEW.case_id);
  IF NEW.override_no <> coalesce((SELECT max(override_no) FROM cargo_doc.release_credit_override WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id), 0) + 1
     OR NEW.overridden_at < rc.opened_at THEN
    RAISE EXCEPTION 'cargo_doc: credit override % of release case %/% follows the last', NEW.override_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_override_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_override_checked BEFORE INSERT ON cargo_doc.release_credit_override FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_override();

-- An authorization follows the last, on the case's latest check made with it, while no earlier one is in force.
CREATE FUNCTION cargo_doc.check_release_authorization() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  k cargo_doc.release_check;
  last integer;
BEGIN
  PERFORM cargo_doc.release_open(NEW.tenant_id, NEW.case_id);
  SELECT * INTO k FROM cargo_doc.release_check WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id ORDER BY check_no DESC LIMIT 1;
  SELECT max(authorization_no) INTO last FROM cargo_doc.release_authorization WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id;
  IF NEW.authorization_no <> coalesce(last, 0) + 1 THEN
    RAISE EXCEPTION 'cargo_doc: authorization % of release case %/% follows the last', NEW.authorization_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_authorization_next';
  END IF;
  PERFORM cargo_doc.release_not_ahead(NEW.authorized_at, 'an authorization');
  IF last IS NOT NULL AND (cargo_doc.release_in_force(NEW.tenant_id, NEW.case_id, last, NEW.authorized_at)
     OR cargo_doc.release_in_force(NEW.tenant_id, NEW.case_id, last, statement_timestamp())) THEN
    RAISE EXCEPTION 'cargo_doc: release case %/% has authorization % in force', NEW.tenant_id, NEW.case_id, last
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_authorization_in_force';
  END IF;
  IF k.check_no IS DISTINCT FROM NEW.check_no OR k.checked_at IS DISTINCT FROM NEW.authorized_at OR NEW.valid_until <= NEW.entered_at
     OR EXISTS (SELECT 1 FROM cargo_doc.release_check_condition x WHERE x.tenant_id = NEW.tenant_id AND x.case_id = NEW.case_id AND x.check_no = NEW.check_no
       AND x.result NOT IN ('PASSED','NOT_ENABLED'))
     OR (SELECT count(*) FROM cargo_doc.release_check_condition x WHERE x.tenant_id = NEW.tenant_id AND x.case_id = NEW.case_id
       AND x.check_no = NEW.check_no) <> 4 THEN
    RAISE EXCEPTION 'cargo_doc: authorization % of release case %/% is made with the latest check, which passes', NEW.authorization_no,
      NEW.tenant_id, NEW.case_id USING ERRCODE = 'check_violation', CONSTRAINT = 'release_authorization_check';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_authorization_checked BEFORE INSERT ON cargo_doc.release_authorization FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_authorization();

-- A revocation is of the latest authorization, in force then, not before it; LATE exactly when the agent reported the
-- release under it.
CREATE FUNCTION cargo_doc.check_release_revocation() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  a cargo_doc.release_authorization;
BEGIN
  PERFORM cargo_doc.release_open(NEW.tenant_id, NEW.case_id);
  PERFORM cargo_doc.release_not_ahead(NEW.revoked_at, 'a revocation');
  SELECT * INTO a FROM cargo_doc.release_authorization WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id ORDER BY authorization_no DESC LIMIT 1;
  IF a.authorization_no IS DISTINCT FROM NEW.authorization_no OR NEW.revoked_at < a.authorized_at
     OR NOT cargo_doc.release_in_force(NEW.tenant_id, NEW.case_id, NEW.authorization_no, NEW.revoked_at)
     OR NEW.late IS DISTINCT FROM EXISTS (SELECT 1 FROM cargo_doc.release_report p WHERE p.tenant_id = NEW.tenant_id AND p.case_id = NEW.case_id
       AND p.kind = 'RELEASED' AND p.authorization_no = NEW.authorization_no) THEN
    RAISE EXCEPTION 'cargo_doc: the revocation of authorization % of release case %/% is of the latest, in force, late exactly when its release was reported',
      NEW.authorization_no, NEW.tenant_id, NEW.case_id USING ERRCODE = 'check_violation', CONSTRAINT = 'release_revocation_of_authorization';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_revocation_checked BEFORE INSERT ON cargo_doc.release_revocation FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_revocation();

-- A sending follows the last, PREPARED, to the authorization's agent: the instruction made with the authorization, the
-- notice with its revocation. Then it changes only its status.
CREATE FUNCTION cargo_doc.check_release_sending() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  a cargo_doc.release_authorization;
  r cargo_doc.release_revocation;
BEGIN
  IF TG_OP = 'UPDATE' THEN
    IF (NEW.tenant_id, NEW.case_id, NEW.sending_no, NEW.kind, NEW.authorization_no, NEW.recipient_party_id, NEW.channel, NEW.template, NEW.pdf_sha256,
        NEW.prepared_by, NEW.prepared_at, NEW.entered_at) IS DISTINCT FROM (OLD.tenant_id, OLD.case_id, OLD.sending_no, OLD.kind, OLD.authorization_no,
        OLD.recipient_party_id, OLD.channel, OLD.template, OLD.pdf_sha256, OLD.prepared_by, OLD.prepared_at, OLD.entered_at) THEN
      RAISE EXCEPTION 'cargo_doc: sending %/%/% changes only its status', OLD.tenant_id, OLD.case_id, OLD.sending_no
        USING ERRCODE = 'check_violation', CONSTRAINT = 'release_sending_frozen';
    END IF;
    RETURN NEW;
  END IF;
  PERFORM cargo_doc.release_open(NEW.tenant_id, NEW.case_id);
  SELECT * INTO a FROM cargo_doc.release_authorization WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND authorization_no = NEW.authorization_no;
  SELECT * INTO r FROM cargo_doc.release_revocation WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND authorization_no = NEW.authorization_no;
  IF NEW.sending_no <> coalesce((SELECT max(sending_no) FROM cargo_doc.release_sending WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id), 0) + 1
     OR NEW.status <> 'PREPARED' OR NEW.recipient_party_id IS DISTINCT FROM a.agent_party_id
     OR NEW.template IS DISTINCT FROM (ARRAY['IDP-REL-V1','IDP-REL-REVOKE-V1'])[(NEW.kind <> 'INSTRUCTION')::int + 1]
     OR (NEW.kind = 'INSTRUCTION' AND (NEW.prepared_at IS DISTINCT FROM a.authorized_at OR r.authorization_no IS NOT NULL
       OR EXISTS (SELECT 1 FROM cargo_doc.release_sending s WHERE s.tenant_id = NEW.tenant_id AND s.case_id = NEW.case_id
         AND s.authorization_no = NEW.authorization_no AND s.kind = 'INSTRUCTION')))
     OR (NEW.kind = 'REVOCATION' AND (r.authorization_no IS NULL OR NEW.prepared_at IS DISTINCT FROM r.revoked_at
       OR EXISTS (SELECT 1 FROM cargo_doc.release_sending s WHERE s.tenant_id = NEW.tenant_id AND s.case_id = NEW.case_id
         AND s.authorization_no = NEW.authorization_no AND s.kind = 'REVOCATION'))) THEN
    RAISE EXCEPTION 'cargo_doc: sending % of release case %/% follows the last, PREPARED, to the agent, with its authorization or revocation',
      NEW.sending_no, NEW.tenant_id, NEW.case_id USING ERRCODE = 'check_violation', CONSTRAINT = 'release_sending_of_authorization';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_sending_checked BEFORE INSERT OR UPDATE ON cargo_doc.release_sending FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_sending();

-- At commit: every authorization has its instruction, every revocation its notice.
CREATE FUNCTION cargo_doc.check_release_sent() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_doc.release_sending s WHERE s.tenant_id = NEW.tenant_id AND s.case_id = NEW.case_id
       AND s.authorization_no = NEW.authorization_no AND s.kind = CASE WHEN TG_TABLE_NAME = 'release_authorization' THEN 'INSTRUCTION' ELSE 'REVOCATION' END) THEN
    RAISE EXCEPTION 'cargo_doc: % % of release case %/% has its sending', TG_TABLE_NAME, NEW.authorization_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_sent';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER release_authorization_sent AFTER INSERT ON cargo_doc.release_authorization DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_sent();
CREATE CONSTRAINT TRIGGER release_revocation_sent AFTER INSERT ON cargo_doc.release_revocation DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_sent();

-- An outcome follows the sending's last: PREPARED then SENT, FAILED or UNKNOWN; UNKNOWN then SENT or FAILED; not dated
-- before the sending. The writer holds the case.
CREATE FUNCTION cargo_doc.check_release_outcome() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  s cargo_doc.release_sending;
  last cargo_doc.release_sending_outcome;
BEGIN
  PERFORM 1 FROM cargo_doc.release_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR NO KEY UPDATE;
  SELECT * INTO s FROM cargo_doc.release_sending WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND sending_no = NEW.sending_no;
  SELECT * INTO last FROM cargo_doc.release_sending_outcome WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND sending_no = NEW.sending_no
    ORDER BY outcome_no DESC LIMIT 1;
  IF NEW.outcome_no <> coalesce(last.outcome_no, 0) + 1 OR NEW.recorded_at < s.prepared_at OR (last.outcome IS NOT NULL AND last.outcome <> 'UNKNOWN')
     OR (last.outcome = 'UNKNOWN' AND NEW.outcome = 'UNKNOWN') THEN
    RAISE EXCEPTION 'cargo_doc: outcome % of sending %/%/% does not follow', NEW.outcome_no, NEW.tenant_id, NEW.case_id, NEW.sending_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_outcome_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_outcome_checked BEFORE INSERT ON cargo_doc.release_sending_outcome FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_outcome();

-- At commit: a sending's status is its last outcome's, PREPARED with none.
CREATE FUNCTION cargo_doc.check_release_sending_status() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  s cargo_doc.release_sending;
BEGIN
  SELECT * INTO s FROM cargo_doc.release_sending WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND sending_no = NEW.sending_no;
  IF s.status IS DISTINCT FROM coalesce((SELECT o.outcome FROM cargo_doc.release_sending_outcome o WHERE o.tenant_id = s.tenant_id AND o.case_id = s.case_id
       AND o.sending_no = s.sending_no ORDER BY o.outcome_no DESC LIMIT 1), 'PREPARED') THEN
    RAISE EXCEPTION 'cargo_doc: sending %/%/% is % but its outcomes say otherwise', s.tenant_id, s.case_id, s.sending_no, s.status
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_sending_status';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER release_sending_status AFTER INSERT OR UPDATE ON cargo_doc.release_sending DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_sending_status();
CREATE CONSTRAINT TRIGGER release_outcome_status AFTER INSERT ON cargo_doc.release_sending_outcome DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_sending_status();

-- A report follows the last: the release under an authorization of the case, not before it (once each, by its unique
-- index: an earlier one's late release is recorded under it, the review of V2.154 M4); an original of a document issued
-- as originals (once per serial, by its unique index).
CREATE FUNCTION cargo_doc.check_release_report() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  rc cargo_doc.release_case;
  a cargo_doc.release_authorization;
BEGIN
  rc := cargo_doc.release_open(NEW.tenant_id, NEW.case_id);
  PERFORM cargo_doc.release_not_ahead(NEW.recorded_at, 'a report');
  SELECT * INTO a FROM cargo_doc.release_authorization WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND authorization_no = NEW.authorization_no;
  IF NEW.report_no <> coalesce((SELECT max(report_no) FROM cargo_doc.release_report WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id), 0) + 1
     OR (NEW.kind = 'RELEASED' AND (a.authorization_no IS NULL OR NEW.reported_at < a.authorized_at))
     OR (NEW.kind = 'ORIGINAL_SURRENDERED' AND (rc.release_type <> 'ORIGINALS' OR NEW.original_serial > rc.original_count)) THEN
    RAISE EXCEPTION 'cargo_doc: report % of release case %/% is the release under an authorization of it, or an original of the document',
      NEW.report_no, NEW.tenant_id, NEW.case_id USING ERRCODE = 'check_violation', CONSTRAINT = 'release_report_of_case';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER release_report_checked BEFORE INSERT ON cargo_doc.release_report FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_release_report();

ALTER TABLE cargo_doc.command_receipt DROP CONSTRAINT command_receipt_result_type_check;
ALTER TABLE cargo_doc.command_receipt ADD CONSTRAINT command_receipt_result_type_check
  CHECK (result_type IN ('TransportDocument','IssuanceAuthority','DocumentDispatch','CarrierDocument','ReleaseCase'));

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['release_case','release_check','release_check_condition','release_credit_override','release_authorization',
      'release_revocation','release_sending','release_sending_outcome','release_report'] LOOP
    EXECUTE format('ALTER TABLE cargo_doc.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_doc.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_doc.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
