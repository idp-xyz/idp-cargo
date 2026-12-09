-- IDP-Cargo AIR V2.130 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The master air waybill's weights from its ULDs (验收标准_阶段5_打板与ULD.md 八.6, 八.6c 1, 八.6e): each house entry freezes
-- the completed ULDs with packs of the house, as FUL relays PHY's evidence: the ULD's number, type and owner, its tare and
-- nets, the gross weighed with them and its cargo weight in force, its chargeable weight, whether that weight covers its
-- content, its live pieces of every house, and the house's pieces, allotted weight and volume on it. Rows are immutable,
-- one a ULD an entry, written by the transaction that writes the entry while it is live (an entry's facts never grow
-- later, and an entry ended in that transaction takes none), within the house's pieces, never on planned quantities.
-- 000001 to 000005 are unchanged.

-- A house entry also freezes its pieces on ULDs being built, reopened or reworked, which Finalize refuses (0 on every
-- earlier row; the entry itself can only be ended, 000001).
ALTER TABLE cargo_air.house_waybill ADD COLUMN open_uld_pieces bigint NOT NULL DEFAULT 0,
  ADD CONSTRAINT house_waybill_open_uld_pieces CHECK (open_uld_pieces >= 0);

CREATE TABLE cargo_air.house_waybill_uld (
 tenant_id text NOT NULL,
 movement_id text NOT NULL,
 entry_no integer NOT NULL,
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
 house_weight_unit text CHECK (house_weight_unit IN ('KGM','GRM','TNE')),
 house_weight bigint NOT NULL CHECK (house_weight >= 0),
 house_volume_unit text CHECK (house_volume_unit IN ('MTQ','DMQ','LTR','CMQ')),
 house_volume bigint NOT NULL DEFAULT 0 CHECK (house_volume >= 0),
 PRIMARY KEY (tenant_id, movement_id, entry_no, uld_no),
 CONSTRAINT house_waybill_uld_once UNIQUE (tenant_id, movement_id, entry_no, execution_id),
 FOREIGN KEY (tenant_id, movement_id, entry_no) REFERENCES cargo_air.house_waybill (tenant_id, movement_id, entry_no),
 CONSTRAINT house_waybill_uld_pieces CHECK (house_pieces <= uld_pieces),
 CONSTRAINT house_waybill_uld_weight CHECK ((house_weight_unit IS NULL) = (house_weight = 0)),
 CONSTRAINT house_waybill_uld_volume CHECK ((house_volume_unit IS NULL) = (house_volume = 0))
);
CREATE TRIGGER house_waybill_uld_immutable BEFORE UPDATE OR DELETE ON cargo_air.house_waybill_uld
  FOR EACH ROW EXECUTE FUNCTION cargo_air.reject_row_change();
ALTER TABLE cargo_air.house_waybill_uld ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_air.house_waybill_uld FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_air.house_waybill_uld USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));

CREATE FUNCTION cargo_air.check_house_uld_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  e cargo_air.house_waybill;
BEGIN
  SELECT * INTO e FROM cargo_air.house_waybill x WHERE x.tenant_id = NEW.tenant_id AND x.movement_id = NEW.movement_id AND x.entry_no = NEW.entry_no;
  IF NOT EXISTS (SELECT 1 FROM cargo_air.house_waybill x WHERE x.tenant_id = NEW.tenant_id AND x.movement_id = NEW.movement_id
       AND x.entry_no = NEW.entry_no AND x.xmin = pg_current_xact_id()::xid)
     OR e.ended_at IS NOT NULL OR e.basis = 'PLANNED'
     OR (SELECT sum(u.house_pieces) FROM cargo_air.house_waybill_uld u WHERE u.tenant_id = NEW.tenant_id AND u.movement_id = NEW.movement_id
       AND u.entry_no = NEW.entry_no) > e.pieces THEN
    RAISE EXCEPTION 'cargo_air: ULDs of house waybill %/%/% are written with its live entry, on measures, within its pieces', NEW.tenant_id,
      NEW.movement_id, NEW.entry_no USING ERRCODE = 'check_violation', CONSTRAINT = 'house_waybill_uld_with_entry';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER house_waybill_uld_with_entry AFTER INSERT ON cargo_air.house_waybill_uld
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_air.check_house_uld_at_commit();
