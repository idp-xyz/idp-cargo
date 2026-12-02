-- IDP-Cargo reference data / PostgreSQL 16 (V2.118, stage 5). Run only as the migrator role, never at service start.
-- The rules a mode measures cargo by for its charges and apportionments (backlog PB8: volumetric factors and rounding
-- per mode, with editions), until now constants in AIR and FIN. A rule's code always means the same parameters: the
-- cargo's grams are the greater of its gross weight and the weight its volume stands for (volume_cm3 cubic centimetres
-- for mass_g grams, rounded up), rounded up to a step of rounding_g grams. AIR's chargeable weight is that, in grams; the
-- sea W/M freight measure is that in thousandths of a freight tonne (the grams over 1,000, the step being 1,000 g). An
-- edition says which rule is in force for each mode; AIR and FIN record the rule they measured by, so a later edition
-- never changes a figure already recorded. Not tenant data: no row level security; the application reads it.

CREATE TABLE cargo_ref.measure_rule (
  code text PRIMARY KEY CHECK (code ~ '^[A-Z0-9][A-Z0-9-]{0,63}$'),
  mode text NOT NULL CHECK (mode IN ('AIR','SEA_LCL')),
  kind text NOT NULL CHECK (kind IN ('AIR_CHARGEABLE','FREIGHT_TONNE')),
  volume_cm3 bigint NOT NULL CHECK (volume_cm3 > 0),
  mass_g bigint NOT NULL CHECK (mass_g > 0),
  rounding_g bigint NOT NULL CHECK (rounding_g > 0),
  description text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 300),
  source text NOT NULL CHECK (length(btrim(source)) BETWEEN 1 AND 300),
  CONSTRAINT measure_rule_kind_of_mode CHECK ((mode = 'AIR') = (kind = 'AIR_CHARGEABLE')),
  -- a freight tonne is counted in thousandths: its step is a kilogram
  CONSTRAINT measure_rule_freight_tonne_step CHECK (kind <> 'FREIGHT_TONNE' OR rounding_g = 1000),
  -- AIR records chargeable weights on the half-kilogram step (air/000001): an air rule rounds to whole half kilograms
  CONSTRAINT measure_rule_air_step CHECK (kind <> 'AIR_CHARGEABLE' OR rounding_g % 500 = 0),
  UNIQUE (code, mode)
);

CREATE TABLE cargo_ref.measure_edition (
  edition text PRIMARY KEY CHECK (edition ~ '^[A-Z0-9][A-Z0-9._-]{0,63}$'),
  source text NOT NULL CHECK (length(btrim(source)) > 0),
  published date NOT NULL,
  note text,
  is_current boolean NOT NULL DEFAULT false,
  loaded_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX measure_edition_one_current ON cargo_ref.measure_edition (is_current) WHERE is_current;

-- The rule in force for each mode in an edition.
CREATE TABLE cargo_ref.measure_rule_in_force (
  edition text NOT NULL REFERENCES cargo_ref.measure_edition (edition),
  mode text NOT NULL,
  code text NOT NULL,
  PRIMARY KEY (edition, mode),
  FOREIGN KEY (code, mode) REFERENCES cargo_ref.measure_rule (code, mode)
);

-- Rules and editions never change once loaded; only which edition is current may change.
CREATE FUNCTION cargo_ref.refuse_measure_rewrite() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_TABLE_NAME = 'measure_edition' AND TG_OP = 'UPDATE' THEN -- nested: the other tables have no such fields
    IF (NEW.edition, NEW.source, NEW.published, NEW.note, NEW.loaded_at)
        IS NOT DISTINCT FROM (OLD.edition, OLD.source, OLD.published, OLD.note, OLD.loaded_at) THEN
      RETURN NEW;
    END IF;
  END IF;
  RAISE EXCEPTION 'cargo_ref: % rows cannot be %d', TG_TABLE_NAME, lower(TG_OP) USING ERRCODE = 'restrict_violation';
END $fn$;
CREATE TRIGGER measure_rule_kept BEFORE UPDATE OR DELETE ON cargo_ref.measure_rule
  FOR EACH ROW EXECUTE FUNCTION cargo_ref.refuse_measure_rewrite();
CREATE TRIGGER measure_edition_kept BEFORE UPDATE OR DELETE ON cargo_ref.measure_edition
  FOR EACH ROW EXECUTE FUNCTION cargo_ref.refuse_measure_rewrite();
CREATE TRIGGER measure_rule_in_force_kept BEFORE UPDATE OR DELETE ON cargo_ref.measure_rule_in_force
  FOR EACH ROW EXECUTE FUNCTION cargo_ref.refuse_measure_rewrite();

-- The rules AIR and FIN measured by as constants until V2.118, unchanged.
INSERT INTO cargo_ref.measure_rule (code, mode, kind, volume_cm3, mass_g, rounding_g, description, source) VALUES
  ('AIR-VOLUMETRIC-6000-HALF-KG-V1', 'AIR', 'AIR_CHARGEABLE', 6000, 1000, 500,
   'The greater of gross weight and volumetric weight at 6,000 cm3 per kg, rounded up to the next half kilogram',
   'IATA practice for air cargo (TACT Rules), as AIR and FIN applied it since their first versions; the TACT text is to be read before the pilot'),
  ('SEA-LCL-WM-1000-V1', 'SEA_LCL', 'FREIGHT_TONNE', 1000000, 1000000, 1000,
   'W/M: the greater of the weight in tonnes and the volume in cubic metres (1 m3 for 1,000 kg), in thousandths, each rounded up',
   'The LCL freight tonne as FIN applied it since FIN V0.5');
INSERT INTO cargo_ref.measure_edition (edition, source, published, note, is_current) VALUES ('MEASURE-2026-12-S1',
  'The rules AIR and FIN applied as constants until V2.118', DATE '2026-12-02', 'Unchanged figures; the rules moved to reference data', true);
INSERT INTO cargo_ref.measure_rule_in_force (edition, mode, code) VALUES
  ('MEASURE-2026-12-S1', 'AIR', 'AIR-VOLUMETRIC-6000-HALF-KG-V1'),
  ('MEASURE-2026-12-S1', 'SEA_LCL', 'SEA-LCL-WM-1000-V1');
