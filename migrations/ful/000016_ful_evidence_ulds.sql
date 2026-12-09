-- IDP-Cargo FUL V2.130 (stage 5) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- With every load evidence version, the completed ULDs of the attached consolidation with packs of the shipment, as PHY
-- reports them (PhysicalLoadEvidence v1; 验收标准_阶段5_打板与ULD.md 八.6, 八.6c 1, 八.6e): the ULD's number, type and owner,
-- its tare and nets, the gross weighed with them and the cargo weight in force, its chargeable weight on that weighing,
-- whether that weighing covers its content, its live pieces of every house, and the shipment's pieces, allotted weight
-- and volume on it; and the shipment's packs on ULDs being built, reopened or reworked (open_uld_packs, 0 on every
-- earlier row). AIR's master takes its weights from them. Rows are immutable and written with their evidence version; versions
-- recorded before keep none.

ALTER TABLE cargo_ful.shipment_load_evidence ADD COLUMN open_uld_packs bigint NOT NULL DEFAULT 0,
  ADD CONSTRAINT shipment_load_evidence_open_uld_packs CHECK (open_uld_packs >= 0 AND (open_uld_packs = 0 OR consolidation_id IS NOT NULL));

CREATE TABLE cargo_ful.shipment_load_evidence_uld (
 tenant_id text NOT NULL,
 shipment_id text NOT NULL,
 evidence_no integer NOT NULL,
 uld_no integer NOT NULL CHECK (uld_no > 0),
 execution_id text NOT NULL CHECK (length(btrim(execution_id)) BETWEEN 1 AND 128),
 uld_number text NOT NULL CHECK (length(btrim(uld_number)) BETWEEN 1 AND 35),
 uld_type text CHECK (length(btrim(uld_type)) BETWEEN 1 AND 35),
 uld_owner text CHECK (length(btrim(uld_owner)) BETWEEN 1 AND 128),
 tare_kg bigint NOT NULL CHECK (tare_kg BETWEEN 0 AND 100000),
 nets_kg bigint NOT NULL CHECK (nets_kg BETWEEN 0 AND 100000),
 gross_kg bigint NOT NULL CHECK (gross_kg BETWEEN 1 AND 100000),
 cargo_kg bigint NOT NULL CHECK (cargo_kg BETWEEN 0 AND 100000),
 chargeable_kg bigint NOT NULL CHECK (chargeable_kg BETWEEN 0 AND 100000),
 weight_covers boolean NOT NULL,
 uld_pieces bigint NOT NULL CHECK (uld_pieces > 0),
 house_pieces bigint NOT NULL CHECK (house_pieces > 0),
 house_weight_unit text CHECK (house_weight_unit IN ('KGM','GRM','TNE','LBR')),
 house_weight bigint NOT NULL CHECK (house_weight >= 0),
 house_volume_unit text CHECK (house_volume_unit ~ '^[A-Z0-9]{1,3}$'),
 house_volume bigint NOT NULL DEFAULT 0 CHECK (house_volume >= 0),
 handed_over boolean NOT NULL,
 PRIMARY KEY (tenant_id, shipment_id, evidence_no, uld_no),
 CONSTRAINT shipment_load_evidence_uld_once UNIQUE (tenant_id, shipment_id, evidence_no, execution_id),
 FOREIGN KEY (tenant_id, shipment_id, evidence_no) REFERENCES cargo_ful.shipment_load_evidence (tenant_id, shipment_id, evidence_no),
 CONSTRAINT shipment_load_evidence_uld_pieces CHECK (house_pieces <= uld_pieces),
 CONSTRAINT shipment_load_evidence_uld_weight CHECK ((house_weight_unit IS NULL) = (house_weight = 0)),
 CONSTRAINT shipment_load_evidence_uld_volume CHECK ((house_volume_unit IS NULL) = (house_volume = 0))
);

CREATE TRIGGER shipment_load_evidence_uld_immutable BEFORE UPDATE OR DELETE ON cargo_ful.shipment_load_evidence_uld
  FOR EACH ROW EXECUTE FUNCTION cargo_ful.reject_row_change();

-- At commit, ULD rows are written by the transaction that writes their evidence version (as flight rows), of a version
-- that names a consolidation.
CREATE FUNCTION cargo_ful.check_evidence_uld_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_ful.shipment_load_evidence x WHERE x.tenant_id = NEW.tenant_id AND x.shipment_id = NEW.shipment_id
       AND x.evidence_no = NEW.evidence_no AND x.consolidation_id IS NOT NULL AND x.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_ful: ULDs of load evidence %/%/% are written with it, of a consolidation', NEW.tenant_id, NEW.shipment_id, NEW.evidence_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'shipment_load_evidence_uld_written';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER shipment_load_evidence_uld_written AFTER INSERT ON cargo_ful.shipment_load_evidence_uld
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_ful.check_evidence_uld_at_commit();

ALTER TABLE cargo_ful.shipment_load_evidence_uld ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_ful.shipment_load_evidence_uld FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_ful.shipment_load_evidence_uld USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
