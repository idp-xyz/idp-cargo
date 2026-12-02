-- IDP-Cargo ORG V2.119 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The tenant's verified airline ULD data (stage 5; the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md: three
-- sources of ULD limits, the reference data's preset types, the tenant's verified airline data, the booking's limits).
-- For an airline and an IATA ULD type, versions of the figures the airline's own document gives, each proposed by one
-- person with the document and decided by another: VERIFIED (the latest verified version is in force) or REJECTED with
-- a reason. At most one version waits for its decision.
--   carrier_uld_spec: an airline's data for a type and its revision (the only row that changes, by its revision).
--   carrier_uld_spec_version: a version, who proposed it, when, on what document.
--   carrier_uld_spec_figure: its figures, each for a scope (the reference data's names: a maximum gross for ANY,
--     MAIN_DECK or LOWER_DECK; a tare for ANY; a volume or height for ANY or a CONTOUR_<code>), above 0.
--   carrier_uld_spec_decision: its decision, by another person than its proposer.
-- What the database refuses: a type that is not an IATA code of a container (A, D, R) or a pallet (P, F); a party that is
-- not the tenant's; versions not numbered 1, 2, 3...; a version proposed while the one before it waits for its decision;
-- a version without a figure, and a figure written after its version's transaction (so a decided version's figures are
-- the ones its decider read); a figure outside the names and scopes above, or of 0 or less; a decision by the proposer (the decision repeats the
-- proposer in its foreign key); a decision before its proposal; a rejection without a reason, a verification with one;
-- a document reference, a note, a reason or a person's id blank, padded or too long; a change of any row but the
-- revision of carrier_uld_spec; another tenant's rows. Only the domain keeps that the party is an active airline with
-- its IATA designator, that the proposer holds ProposeCarrierULDSpec and the decider VerifyCarrierULDSpec.

CREATE TABLE cargo_org.carrier_uld_spec (
 tenant_id text NOT NULL,
 party_id text NOT NULL,
 uld_type text NOT NULL CHECK (uld_type ~ '^[ADRPF][A-Z]{2}$'),
 revision bigint NOT NULL CHECK (revision > 0),
 PRIMARY KEY (tenant_id, party_id, uld_type),
 FOREIGN KEY (tenant_id, party_id) REFERENCES cargo_org.business_party (tenant_id, party_id)
);

CREATE TABLE cargo_org.carrier_uld_spec_version (
 tenant_id text NOT NULL,
 party_id text NOT NULL,
 uld_type text NOT NULL,
 version_no integer NOT NULL CHECK (version_no > 0),
 evidence_ref text NOT NULL CHECK (length(evidence_ref) BETWEEN 1 AND 500 AND evidence_ref = btrim(evidence_ref)),
 note text CHECK (note IS NULL OR (length(note) BETWEEN 1 AND 1000 AND note = btrim(note))),
 proposed_by text NOT NULL CHECK (length(proposed_by) BETWEEN 1 AND 128 AND proposed_by = btrim(proposed_by)),
 proposed_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, party_id, uld_type, version_no),
 UNIQUE (tenant_id, party_id, uld_type, version_no, proposed_by, proposed_at),
 FOREIGN KEY (tenant_id, party_id, uld_type) REFERENCES cargo_org.carrier_uld_spec (tenant_id, party_id, uld_type)
);

CREATE TABLE cargo_org.carrier_uld_spec_figure (
 tenant_id text NOT NULL,
 party_id text NOT NULL,
 uld_type text NOT NULL,
 version_no integer NOT NULL,
 figure text NOT NULL,
 scope text NOT NULL,
 value bigint NOT NULL CHECK (value > 0),
 PRIMARY KEY (tenant_id, party_id, uld_type, version_no, figure, scope),
 FOREIGN KEY (tenant_id, party_id, uld_type, version_no) REFERENCES cargo_org.carrier_uld_spec_version (tenant_id, party_id, uld_type, version_no),
 CONSTRAINT carrier_uld_spec_figure_scope CHECK (CASE figure
   WHEN 'MAX_GROSS_KG' THEN scope IN ('ANY', 'MAIN_DECK', 'LOWER_DECK')
   WHEN 'TARE_KG' THEN scope = 'ANY'
   WHEN 'VOLUME_CM3' THEN scope = 'ANY' OR scope ~ '^CONTOUR_[A-Z0-9]{1,8}$'
   WHEN 'HEIGHT_MM' THEN scope = 'ANY' OR scope ~ '^CONTOUR_[A-Z0-9]{1,8}$'
   ELSE false END)
);

CREATE TABLE cargo_org.carrier_uld_spec_decision (
 tenant_id text NOT NULL,
 party_id text NOT NULL,
 uld_type text NOT NULL,
 version_no integer NOT NULL,
 proposed_by text NOT NULL,
 proposed_at timestamptz NOT NULL,
 decision text NOT NULL CHECK (decision IN ('VERIFIED', 'REJECTED')),
 reason text,
 decided_by text NOT NULL CHECK (length(decided_by) BETWEEN 1 AND 128 AND decided_by = btrim(decided_by)),
 decided_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id, party_id, uld_type, version_no),
 FOREIGN KEY (tenant_id, party_id, uld_type, version_no, proposed_by, proposed_at)
   REFERENCES cargo_org.carrier_uld_spec_version (tenant_id, party_id, uld_type, version_no, proposed_by, proposed_at),
 CONSTRAINT carrier_uld_spec_decider CHECK (decided_by <> proposed_by AND decided_at >= proposed_at),
 CONSTRAINT carrier_uld_spec_decision_reason CHECK ((decision = 'REJECTED') = (reason IS NOT NULL)
   AND (reason IS NULL OR (length(reason) BETWEEN 1 AND 1000 AND reason = btrim(reason))))
);

-- A version is the next number, proposed once the version before it is decided.
CREATE FUNCTION cargo_org.check_carrier_uld_spec_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  last integer;
BEGIN
  SELECT max(v.version_no) INTO last FROM cargo_org.carrier_uld_spec_version v
    WHERE v.tenant_id = NEW.tenant_id AND v.party_id = NEW.party_id AND v.uld_type = NEW.uld_type;
  IF NEW.version_no <> coalesce(last, 0) + 1 THEN
    RAISE EXCEPTION 'cargo_org: version % of % for % is not the next (%)', NEW.version_no, NEW.uld_type, NEW.party_id, coalesce(last, 0) + 1
      USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_uld_spec_version_next';
  END IF;
  IF last IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cargo_org.carrier_uld_spec_decision d WHERE d.tenant_id = NEW.tenant_id AND d.party_id = NEW.party_id
       AND d.uld_type = NEW.uld_type AND d.version_no = last) THEN
    RAISE EXCEPTION 'cargo_org: version % of % for % waits for its decision', last, NEW.uld_type, NEW.party_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_uld_spec_version_pending';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER carrier_uld_spec_version_next BEFORE INSERT ON cargo_org.carrier_uld_spec_version FOR EACH ROW
  EXECUTE FUNCTION cargo_org.check_carrier_uld_spec_version();

-- A version's figures are written with it, and it has at least one, both checked at commit: a figure added later, to a
-- version waiting or decided, would reach force without a second person reading it.
CREATE FUNCTION cargo_org.check_carrier_uld_spec_figure_with_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_org.carrier_uld_spec_version v WHERE v.tenant_id = NEW.tenant_id AND v.party_id = NEW.party_id
       AND v.uld_type = NEW.uld_type AND v.version_no = NEW.version_no AND v.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_org: the figures of version % of % for % are written with it', NEW.version_no, NEW.uld_type, NEW.party_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_uld_spec_figure_with_version';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER carrier_uld_spec_figure_with_version AFTER INSERT ON cargo_org.carrier_uld_spec_figure
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_org.check_carrier_uld_spec_figure_with_version();

CREATE FUNCTION cargo_org.check_carrier_uld_spec_version_figures() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_org.carrier_uld_spec_figure f WHERE f.tenant_id = NEW.tenant_id AND f.party_id = NEW.party_id
       AND f.uld_type = NEW.uld_type AND f.version_no = NEW.version_no) THEN
    RAISE EXCEPTION 'cargo_org: version % of % for % has no figure', NEW.version_no, NEW.uld_type, NEW.party_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'carrier_uld_spec_version_figures';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER carrier_uld_spec_version_figures AFTER INSERT ON cargo_org.carrier_uld_spec_version
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_org.check_carrier_uld_spec_version_figures();

-- Rows are only inserted; the data's revision only moves up.
CREATE FUNCTION cargo_org.carrier_uld_spec_kept() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_TABLE_NAME = 'carrier_uld_spec' AND TG_OP = 'UPDATE' THEN
    IF (NEW.tenant_id, NEW.party_id, NEW.uld_type) IS NOT DISTINCT FROM (OLD.tenant_id, OLD.party_id, OLD.uld_type) AND NEW.revision > OLD.revision THEN
      RETURN NEW;
    END IF;
  END IF;
  RAISE EXCEPTION 'cargo_org: % rows are kept', TG_TABLE_NAME USING ERRCODE = 'restrict_violation';
END $fn$;
CREATE TRIGGER carrier_uld_spec_kept BEFORE UPDATE OR DELETE ON cargo_org.carrier_uld_spec FOR EACH ROW EXECUTE FUNCTION cargo_org.carrier_uld_spec_kept();
CREATE TRIGGER carrier_uld_spec_version_kept BEFORE UPDATE OR DELETE ON cargo_org.carrier_uld_spec_version FOR EACH ROW
  EXECUTE FUNCTION cargo_org.carrier_uld_spec_kept();
CREATE TRIGGER carrier_uld_spec_figure_kept BEFORE UPDATE OR DELETE ON cargo_org.carrier_uld_spec_figure FOR EACH ROW
  EXECUTE FUNCTION cargo_org.carrier_uld_spec_kept();
CREATE TRIGGER carrier_uld_spec_decision_kept BEFORE UPDATE OR DELETE ON cargo_org.carrier_uld_spec_decision FOR EACH ROW
  EXECUTE FUNCTION cargo_org.carrier_uld_spec_kept();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['carrier_uld_spec', 'carrier_uld_spec_version', 'carrier_uld_spec_figure', 'carrier_uld_spec_decision'] LOOP
    EXECUTE format('ALTER TABLE cargo_org.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_org.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format('CREATE POLICY tenant_isolation ON cargo_org.%I USING (tenant_id = current_setting(''app.tenant_id'', true)) '
      'WITH CHECK (tenant_id = current_setting(''app.tenant_id'', true))', tbl);
  END LOOP;
END $rls$;
