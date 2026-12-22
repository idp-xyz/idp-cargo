-- IDP-Cargo CUS V0.1 (V2.148) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Customs coordination, China export, L1 at most (design 25 OD-1; the owner's thirty-third decision; 验收标准_阶段7_报关与舱单.md
-- 六 V2.148):
--   * a legal entity's filing capability for a kind of filing is a series of versions, each in force from the time CUS
--     recorded it (never backdated): L0 (the customer files and gives us its evidence) or L1 (we prepare the data for
--     the customs brokers it lists, each with its customs code, as ORG holds it, the evidence of its registration and
--     a validity). L2 (filing in the tenant's own name) is not offered in N1. A suspension is a version of its own.
--   * a customs case per shipment (OD-7), at most one not cancelled: who exports (a party with its customs identifier,
--     frozen), who files (the exporter at L0, or a broker of the export declaration capability in force at L1, its
--     capability version and customs code frozen), the entrustment of a broker (versions) and the supporting documents
--     (versions per document). A case moves to IN_PROGRESS with its entrustment; it is cancelled with a reason.
-- No foreign key leaves cargo_cus: parties, legal entities, shipments and orders are other contexts' ids.
CREATE SCHEMA IF NOT EXISTS cargo_cus;

CREATE TABLE cargo_cus.filing_capability_version (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 legal_entity_id text NOT NULL CHECK (length(btrim(legal_entity_id)) BETWEEN 1 AND 128),
 filing_kind text NOT NULL CHECK (filing_kind IN ('EXPORT_DECLARATION','HOUSE_MANIFEST')),
 version integer NOT NULL CHECK (version > 0),
 status text NOT NULL CHECK (status IN ('ACTIVE','SUSPENDED')),
 level text NOT NULL CONSTRAINT filing_capability_level CHECK (level IN ('L0','L1')),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, legal_entity_id, filing_kind, version),
 CONSTRAINT filing_capability_reason CHECK (version = 1 OR reason IS NOT NULL)
);

-- The brokers an L1 version lists: the customs code ORG held for the party when the version was recorded, the evidence
-- of its registration as a customs broker (报关企业备案) and its validity (an open end while it holds).
CREATE TABLE cargo_cus.filing_capability_broker (
 tenant_id text NOT NULL,
 legal_entity_id text NOT NULL,
 filing_kind text NOT NULL,
 version integer NOT NULL,
 party_id text NOT NULL CHECK (length(btrim(party_id)) BETWEEN 1 AND 64),
 customs_code text NOT NULL CONSTRAINT filing_capability_broker_code CHECK (customs_code ~ '^[0-9A-Z]{10}$'),
 valid_from timestamptz NOT NULL,
 valid_until timestamptz,
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 PRIMARY KEY (tenant_id, legal_entity_id, filing_kind, version, party_id),
 FOREIGN KEY (tenant_id, legal_entity_id, filing_kind, version) REFERENCES cargo_cus.filing_capability_version (tenant_id, legal_entity_id, filing_kind, version),
 CONSTRAINT filing_capability_broker_validity CHECK (valid_until IS NULL OR valid_until > valid_from)
);
-- what a case freezes of its broker: the party and its code in one version
CREATE UNIQUE INDEX filing_capability_broker_code_key ON cargo_cus.filing_capability_broker (tenant_id, legal_entity_id, filing_kind, version, party_id, customs_code);

CREATE TABLE cargo_cus.customs_case (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 case_id text NOT NULL CHECK (length(btrim(case_id)) BETWEEN 1 AND 64),
 shipment_id text NOT NULL CHECK (length(btrim(shipment_id)) BETWEEN 1 AND 128),
 legal_entity_id text NOT NULL CHECK (length(btrim(legal_entity_id)) BETWEEN 1 AND 128),
 exporter_party_id text NOT NULL CHECK (length(btrim(exporter_party_id)) BETWEEN 1 AND 64),
 exporter_party_revision bigint NOT NULL CHECK (exporter_party_revision > 0),
 exporter_identifier_type text NOT NULL CHECK (exporter_identifier_type IN ('CN_USCC','CN_CUSTOMS')),
 exporter_identifier text NOT NULL CONSTRAINT customs_case_exporter_identifier CHECK (
   (exporter_identifier_type = 'CN_USCC' AND exporter_identifier ~ '^[0-9A-HJ-NPQRTUWXY]{2}[0-9]{6}[0-9A-HJ-NPQRTUWXY]{10}$')
   OR (exporter_identifier_type = 'CN_CUSTOMS' AND exporter_identifier ~ '^[0-9A-Z]{10}$')),
 filer text NOT NULL CHECK (filer IN ('EXPORTER','BROKER')),
 level text NOT NULL CHECK (level IN ('L0','L1')),
 filing_kind text NOT NULL DEFAULT 'EXPORT_DECLARATION' CHECK (filing_kind = 'EXPORT_DECLARATION'),
 capability_version integer,
 broker_party_id text,
 broker_customs_code text,
 status text NOT NULL CHECK (status IN ('OPEN','IN_PROGRESS','CANCELLED')),
 cancel_reason text CHECK (length(btrim(cancel_reason)) BETWEEN 1 AND 500),
 cancelled_by text CHECK (length(btrim(cancelled_by)) > 0),
 cancelled_at timestamptz,
 opened_by text NOT NULL CHECK (length(btrim(opened_by)) > 0),
 opened_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id),
 -- the exporter files at L0 with no broker; a broker files at L1, one of the capability version the case froze
 CONSTRAINT customs_case_filer CHECK (
   (filer = 'EXPORTER' AND level = 'L0' AND capability_version IS NULL AND broker_party_id IS NULL AND broker_customs_code IS NULL)
   OR (filer = 'BROKER' AND level = 'L1' AND capability_version IS NOT NULL AND broker_party_id IS NOT NULL AND broker_customs_code IS NOT NULL)),
 CONSTRAINT customs_case_broker_of_capability FOREIGN KEY (tenant_id, legal_entity_id, filing_kind, capability_version, broker_party_id, broker_customs_code)
   REFERENCES cargo_cus.filing_capability_broker (tenant_id, legal_entity_id, filing_kind, version, party_id, customs_code),
 CONSTRAINT customs_case_cancellation CHECK ((status = 'CANCELLED') = (cancelled_at IS NOT NULL)
   AND (cancelled_at IS NULL) = (cancelled_by IS NULL) AND (cancelled_at IS NULL) = (cancel_reason IS NULL))
);
-- One case per shipment that is not cancelled (OD-7).
CREATE UNIQUE INDEX customs_case_one_per_shipment ON cargo_cus.customs_case (tenant_id, shipment_id) WHERE status <> 'CANCELLED';

-- The orders of the shipment when the case opened.
CREATE TABLE cargo_cus.customs_case_order (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 128),
 PRIMARY KEY (tenant_id, case_id, order_id),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_cus.customs_case (tenant_id, case_id)
);

-- The exporter's entrustment of the broker (报关委托): electronic through the single window, or a signed agreement.
CREATE TABLE cargo_cus.case_entrustment (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 version integer NOT NULL CHECK (version > 0),
 method text NOT NULL CHECK (method IN ('ELECTRONIC','PAPER')),
 reference text NOT NULL CHECK (length(btrim(reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 valid_from timestamptz NOT NULL,
 valid_until timestamptz,
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, version),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_cus.customs_case (tenant_id, case_id),
 CONSTRAINT case_entrustment_validity CHECK (valid_until IS NULL OR valid_until > valid_from),
 CONSTRAINT case_entrustment_reason CHECK (version = 1 OR reason IS NOT NULL)
);

-- Supporting documents: what the document is and where it is kept, never its content; a correction is a new version.
CREATE TABLE cargo_cus.case_supporting_document (
 tenant_id text NOT NULL,
 case_id text NOT NULL,
 document_id text NOT NULL CHECK (length(btrim(document_id)) BETWEEN 1 AND 64),
 version integer NOT NULL CHECK (version > 0),
 document_type text NOT NULL CHECK (document_type IN ('COMMERCIAL_INVOICE','PACKING_LIST','SALES_CONTRACT','EXPORT_LICENCE','CERTIFICATE','OTHER')),
 reference text NOT NULL CHECK (length(btrim(reference)) BETWEEN 1 AND 200),
 issued_on date,
 issuing_authority text CHECK (length(btrim(issuing_authority)) BETWEEN 1 AND 200),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 200),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, case_id, document_id, version),
 FOREIGN KEY (tenant_id, case_id) REFERENCES cargo_cus.customs_case (tenant_id, case_id),
 CONSTRAINT case_supporting_document_reason CHECK (version = 1 OR reason IS NOT NULL)
);

CREATE TABLE cargo_cus.command_receipt (
 tenant_id text NOT NULL,
 command_id text NOT NULL,
 request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
 result_type text NOT NULL CHECK (result_type IN ('Capability','Case')),
 result_id text NOT NULL,
 result_revision bigint,
 completed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, command_id)
);

-- The checks below read rows other transactions write (the last capability version, the case, the order) and decide on
-- them: they run at READ COMMITTED, where each statement sees what was committed before it, never at a snapshot taken
-- earlier in the transaction (REPEATABLE READ, SERIALIZABLE), which would miss a version or a cancellation committed
-- meanwhile. The application's transactions run at READ COMMITTED.
CREATE FUNCTION cargo_cus.require_read_committed() RETURNS void LANGUAGE plpgsql AS $fn$
BEGIN
  IF current_setting('transaction_isolation') <> 'read committed' THEN
    RAISE EXCEPTION 'cargo_cus: CUS''s checks run at READ COMMITTED, not %', current_setting('transaction_isolation')
      USING ERRCODE = 'check_violation', CONSTRAINT = 'cus_read_committed';
  END IF;
END $fn$;

-- Versions, the brokers they list, a case's orders, entrustments and documents are never changed or deleted; a case
-- is never deleted.
CREATE FUNCTION cargo_cus.refuse_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  RAISE EXCEPTION 'cargo_cus: % rows are never %d', TG_TABLE_NAME, lower(TG_OP) USING ERRCODE = 'restrict_violation', CONSTRAINT = 'cus_immutable';
END $fn$;
DO $immutable$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['filing_capability_version','filing_capability_broker','customs_case_order','case_entrustment','case_supporting_document'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_cus.%I FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change()', tbl || '_immutable', tbl);
  END LOOP;
END $immutable$;
CREATE TRIGGER customs_case_kept BEFORE DELETE ON cargo_cus.customs_case FOR EACH ROW EXECUTE FUNCTION cargo_cus.refuse_change();

-- A capability version follows the last one of its legal entity and kind, and is recorded at the time it is written:
-- not before its transaction started, not after the moment it is inserted, and not before the version it follows. So a
-- new version is in force from the time it is recorded, never backdated. Writers of one capability take its lock (the
-- application takes it before it reads the last version and the time).
CREATE FUNCTION cargo_cus.check_capability_next() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  last cargo_cus.filing_capability_version;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  PERFORM pg_advisory_xact_lock(hashtextextended(concat_ws(chr(31), 'cargo_cus.filing_capability', NEW.tenant_id, NEW.legal_entity_id, NEW.filing_kind), 0));
  SELECT * INTO last FROM cargo_cus.filing_capability_version
    WHERE tenant_id = NEW.tenant_id AND legal_entity_id = NEW.legal_entity_id AND filing_kind = NEW.filing_kind ORDER BY version DESC LIMIT 1;
  IF NEW.version <> coalesce(last.version, 0) + 1 OR NEW.recorded_at < last.recorded_at THEN
    RAISE EXCEPTION 'cargo_cus: capability version % of %/% % does not follow version % recorded at %', NEW.version, NEW.tenant_id, NEW.legal_entity_id,
      NEW.filing_kind, coalesce(last.version, 0), last.recorded_at USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_capability_next';
  END IF;
  IF NEW.recorded_at < now() OR NEW.recorded_at > clock_timestamp() THEN
    RAISE EXCEPTION 'cargo_cus: capability version % of %/% % is dated %, not the time it is written', NEW.version, NEW.tenant_id, NEW.legal_entity_id,
      NEW.filing_kind, NEW.recorded_at USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_capability_time';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER filing_capability_next BEFORE INSERT ON cargo_cus.filing_capability_version FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_capability_next();

-- A version's brokers are written in the transaction that writes the version: a committed version never gains one.
CREATE FUNCTION cargo_cus.check_broker_with_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_cus.filing_capability_version v WHERE v.tenant_id = NEW.tenant_id AND v.legal_entity_id = NEW.legal_entity_id
      AND v.filing_kind = NEW.filing_kind AND v.version = NEW.version AND v.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_cus: broker % of capability version % of %/% % is written with the version', NEW.party_id, NEW.version, NEW.tenant_id,
      NEW.legal_entity_id, NEW.filing_kind USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_capability_broker_with_version';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER filing_capability_broker_with_version BEFORE INSERT ON cargo_cus.filing_capability_broker
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_broker_with_version();

-- At commit: an L1 version lists at least one broker, an L0 version none.
CREATE FUNCTION cargo_cus.check_capability_brokers() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  v cargo_cus.filing_capability_version;
  brokers integer;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO v FROM cargo_cus.filing_capability_version
    WHERE tenant_id = NEW.tenant_id AND legal_entity_id = NEW.legal_entity_id AND filing_kind = NEW.filing_kind AND version = NEW.version;
  SELECT count(*) INTO brokers FROM cargo_cus.filing_capability_broker
    WHERE tenant_id = NEW.tenant_id AND legal_entity_id = NEW.legal_entity_id AND filing_kind = NEW.filing_kind AND version = NEW.version;
  IF v.version IS NULL OR (v.level = 'L1') <> (brokers > 0) THEN
    RAISE EXCEPTION 'cargo_cus: capability version % of %/% % is % with % brokers: L1 lists brokers, L0 none', NEW.version, NEW.tenant_id, NEW.legal_entity_id,
      NEW.filing_kind, v.level, brokers USING ERRCODE = 'check_violation', CONSTRAINT = 'filing_capability_brokers';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER filing_capability_brokers AFTER INSERT ON cargo_cus.filing_capability_version DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_capability_brokers();
CREATE CONSTRAINT TRIGGER filing_capability_broker_level AFTER INSERT ON cargo_cus.filing_capability_broker DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_capability_brokers();

-- A case opens OPEN at revision 1. A broker files it only as the export declaration capability allows, under the
-- capability's lock (shared: cases do not wait for one another, a version's writer waits for them): the version in
-- force at the case's business time, or at the moment it is written when the business time is still ahead (what is
-- in force then is not known yet), is the one it froze, is ACTIVE and lists the broker as valid then; and the version
-- in force now (the last one) is ACTIVE and lists the broker as valid now. A capability suspended or changed before the
-- case is written is never bypassed by an earlier business time, and one recorded after it never contradicts it.
CREATE FUNCTION cargo_cus.check_case_opened() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  v_then cargo_cus.filing_capability_version;
  v_now cargo_cus.filing_capability_version;
  t_now timestamptz;
  t_then timestamptz;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF NEW.status <> 'OPEN' OR NEW.revision <> 1 THEN
    RAISE EXCEPTION 'cargo_cus: case %/% opens OPEN at revision 1', NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_opened';
  END IF;
  IF NEW.filer = 'BROKER' THEN
    PERFORM pg_advisory_xact_lock_shared(hashtextextended(concat_ws(chr(31), 'cargo_cus.filing_capability', NEW.tenant_id, NEW.legal_entity_id, NEW.filing_kind), 0));
    t_now := clock_timestamp();
    t_then := least(NEW.opened_at, t_now);
    SELECT * INTO v_then FROM cargo_cus.filing_capability_version WHERE tenant_id = NEW.tenant_id AND legal_entity_id = NEW.legal_entity_id
      AND filing_kind = NEW.filing_kind AND recorded_at <= t_then ORDER BY version DESC LIMIT 1;
    SELECT * INTO v_now FROM cargo_cus.filing_capability_version WHERE tenant_id = NEW.tenant_id AND legal_entity_id = NEW.legal_entity_id
      AND filing_kind = NEW.filing_kind ORDER BY version DESC LIMIT 1;
    IF v_then.version IS DISTINCT FROM NEW.capability_version OR v_then.status IS DISTINCT FROM 'ACTIVE' OR v_now.status IS DISTINCT FROM 'ACTIVE'
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.filing_capability_broker b WHERE b.tenant_id = NEW.tenant_id AND b.legal_entity_id = NEW.legal_entity_id
         AND b.filing_kind = NEW.filing_kind AND b.version = v_then.version AND b.party_id = NEW.broker_party_id
         AND b.valid_from <= t_then AND (b.valid_until IS NULL OR t_then < b.valid_until))
       OR NOT EXISTS (SELECT 1 FROM cargo_cus.filing_capability_broker b WHERE b.tenant_id = NEW.tenant_id AND b.legal_entity_id = NEW.legal_entity_id
         AND b.filing_kind = NEW.filing_kind AND b.version = v_now.version AND b.party_id = NEW.broker_party_id
         AND b.valid_from <= t_now AND (b.valid_until IS NULL OR t_now < b.valid_until)) THEN
      RAISE EXCEPTION 'cargo_cus: broker % of case %/% is not one the capability in force lists as valid, at the case''s time (version %) and now (version %)',
        NEW.broker_party_id, NEW.tenant_id, NEW.case_id, v_then.version, v_now.version
        USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_broker_in_force';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER customs_case_opened BEFORE INSERT ON cargo_cus.customs_case FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_case_opened();

-- A case's status moves forward only: OPEN to IN_PROGRESS, either to CANCELLED; a cancelled case never changes again.
-- What the case froze when it opened never changes.
CREATE FUNCTION cargo_cus.check_case_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF OLD.status = 'CANCELLED' THEN
    RAISE EXCEPTION 'cargo_cus: case %/% is cancelled; it never changes again', OLD.tenant_id, OLD.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_cancelled';
  END IF;
  IF (NEW.tenant_id, NEW.case_id, NEW.shipment_id, NEW.legal_entity_id, NEW.exporter_party_id, NEW.exporter_party_revision, NEW.exporter_identifier_type,
      NEW.exporter_identifier, NEW.filer, NEW.level, NEW.filing_kind, NEW.capability_version, NEW.broker_party_id, NEW.broker_customs_code, NEW.opened_by,
      NEW.opened_at, NEW.entered_at)
     IS DISTINCT FROM (OLD.tenant_id, OLD.case_id, OLD.shipment_id, OLD.legal_entity_id, OLD.exporter_party_id, OLD.exporter_party_revision,
      OLD.exporter_identifier_type, OLD.exporter_identifier, OLD.filer, OLD.level, OLD.filing_kind, OLD.capability_version, OLD.broker_party_id,
      OLD.broker_customs_code, OLD.opened_by, OLD.opened_at, OLD.entered_at) THEN
    RAISE EXCEPTION 'cargo_cus: what case %/% froze when it opened never changes', OLD.tenant_id, OLD.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_frozen';
  END IF;
  IF NEW.status <> OLD.status AND NOT ((OLD.status, NEW.status) IN (('OPEN','IN_PROGRESS'), ('OPEN','CANCELLED'), ('IN_PROGRESS','CANCELLED'))) THEN
    RAISE EXCEPTION 'cargo_cus: case %/% does not move from % to %', OLD.tenant_id, OLD.case_id, OLD.status, NEW.status
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_transition';
  END IF;
  IF NEW.revision <> OLD.revision + 1 THEN
    RAISE EXCEPTION 'cargo_cus: case %/% is written at revision % after %', OLD.tenant_id, OLD.case_id, NEW.revision, OLD.revision
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_revision';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER customs_case_change BEFORE UPDATE ON cargo_cus.customs_case FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_case_change();

-- At commit: a case IN_PROGRESS has its broker's entrustment. A case opens OPEN.
CREATE FUNCTION cargo_cus.check_case_entrusted() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF NEW.status = 'IN_PROGRESS' AND NOT EXISTS (SELECT 1 FROM cargo_cus.case_entrustment e WHERE e.tenant_id = NEW.tenant_id AND e.case_id = NEW.case_id) THEN
    RAISE EXCEPTION 'cargo_cus: case %/% is in progress without an entrustment', NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_entrusted';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER customs_case_entrusted AFTER INSERT OR UPDATE ON cargo_cus.customs_case DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_case_entrusted();

-- An entrustment, or a version of a supporting document, follows the last one, on a case that is not cancelled; an
-- entrustment only on a case a broker files.
CREATE FUNCTION cargo_cus.check_case_addition() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_cus.customs_case;
  last integer;
BEGIN
  PERFORM cargo_cus.require_read_committed();
  SELECT * INTO c FROM cargo_cus.customs_case WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id FOR SHARE;
  IF c.status = 'CANCELLED' THEN
    RAISE EXCEPTION 'cargo_cus: case %/% is cancelled; no % row is added to it', NEW.tenant_id, NEW.case_id, TG_TABLE_NAME
      USING ERRCODE = 'restrict_violation', CONSTRAINT = 'customs_case_open';
  END IF;
  IF TG_TABLE_NAME = 'case_entrustment' THEN
    IF c.filer <> 'BROKER' THEN
      RAISE EXCEPTION 'cargo_cus: case %/% is filed by the exporter; it has no entrustment', NEW.tenant_id, NEW.case_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'case_entrustment_broker';
    END IF;
    SELECT max(version) INTO last FROM cargo_cus.case_entrustment WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id;
  ELSE
    SELECT max(version) INTO last FROM cargo_cus.case_supporting_document
      WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND document_id = NEW.document_id;
  END IF;
  IF NEW.version <> coalesce(last, 0) + 1 THEN
    RAISE EXCEPTION 'cargo_cus: % version % of case %/% does not follow version %', TG_TABLE_NAME, NEW.version, NEW.tenant_id, NEW.case_id, coalesce(last, 0)
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_next_version';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER case_entrustment_next BEFORE INSERT ON cargo_cus.case_entrustment FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_case_addition();
CREATE TRIGGER case_supporting_document_next BEFORE INSERT ON cargo_cus.case_supporting_document FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_case_addition();

-- A case's orders are written with the case.
CREATE FUNCTION cargo_cus.check_order_with_case() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_cus.customs_case c WHERE c.tenant_id = NEW.tenant_id AND c.case_id = NEW.case_id
      AND c.xmin = pg_current_xact_id()::xid AND c.revision = 1) THEN
    RAISE EXCEPTION 'cargo_cus: order % of case %/% is written with the case', NEW.order_id, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'customs_case_order_with_case';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER customs_case_order_with_case BEFORE INSERT ON cargo_cus.customs_case_order FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_order_with_case();

-- At commit: an entrustment leaves its case no longer OPEN.
CREATE FUNCTION cargo_cus.check_entrustment_moves_case() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_cus.require_read_committed();
  IF EXISTS (SELECT 1 FROM cargo_cus.customs_case c WHERE c.tenant_id = NEW.tenant_id AND c.case_id = NEW.case_id AND c.status = 'OPEN') THEN
    RAISE EXCEPTION 'cargo_cus: the entrustment of case %/% leaves it open; the case moves to IN_PROGRESS', NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'case_entrustment_moves_case';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER case_entrustment_moves_case AFTER INSERT ON cargo_cus.case_entrustment DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_cus.check_entrustment_moves_case();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['filing_capability_version','filing_capability_broker','customs_case','customs_case_order','case_entrustment',
      'case_supporting_document','command_receipt'] LOOP
    EXECUTE format('ALTER TABLE cargo_cus.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_cus.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_cus.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $rls$;
