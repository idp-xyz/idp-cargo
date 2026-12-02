-- IDP-Cargo reference data / PostgreSQL 16 (V2.118, stage 5). Run only as the migrator role, never at service start.
-- ULD types and their figures (backlog PB8; the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md): an IATA
-- ULD type code with its category, and each figure (base, height, tare, maximum gross, volume, the IATA tare allowance)
-- for a scope (ANY, a deck, a contour), with the source it is taken from and whether it is verified. A figure is that
-- source's own value, never an industry-wide one, and a figure no source gives is not loaded: a ULD is planned on these
-- figures, but its build-up is completed on its own marked maximum gross or the tenant's verified airline data.
-- Kept in the equipment editions, whose rows never change (cargo_ref.refuse_equipment_rewrite).

CREATE TABLE cargo_ref.reference_source (
  edition text NOT NULL REFERENCES cargo_ref.equipment_edition (edition),
  source_id text NOT NULL CHECK (source_id ~ '^[A-Z0-9][A-Z0-9_-]{0,31}$'),
  kind text NOT NULL CHECK (kind IN ('AIRLINE_SPECIFICATION','EQUIPMENT_DOCUMENT','IATA_DOCUMENT')),
  publisher text NOT NULL CHECK (length(btrim(publisher)) BETWEEN 1 AND 200),
  title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 300),
  url text CHECK (url IS NULL OR url ~ '^https?://[^[:space:]]+$'),
  accessed date NOT NULL,
  note text CHECK (note IS NULL OR length(btrim(note)) BETWEEN 1 AND 1000),
  PRIMARY KEY (edition, source_id)
);

-- An IATA ULD type: the first letter is its category (A, D and R containers; P and F pallets).
CREATE TABLE cargo_ref.uld_type (
  edition text NOT NULL REFERENCES cargo_ref.equipment_edition (edition),
  code text NOT NULL CHECK (code ~ '^[A-Z]{3}$'),
  category text NOT NULL CHECK (category IN ('CONTAINER','PALLET')),
  description text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 200),
  PRIMARY KEY (edition, code),
  CONSTRAINT uld_type_category_letter CHECK ((category = 'CONTAINER' AND left(code, 1) IN ('A','D','R'))
    OR (category = 'PALLET' AND left(code, 1) IN ('P','F')))
);

-- A figure of a type, for a scope, from a source. Lengths in millimetres, weights in kilograms, volumes in cubic
-- centimetres. The heights and volumes of a pallet are its contours'.
CREATE TABLE cargo_ref.uld_figure (
  edition text NOT NULL,
  code text NOT NULL,
  figure text NOT NULL CHECK (figure IN ('BASE_LENGTH_MM','BASE_WIDTH_MM','HEIGHT_MM','TARE_KG','MAX_GROSS_KG','VOLUME_CM3','TARE_ALLOWANCE_KG')),
  scope text NOT NULL CHECK (scope ~ '^(ANY|MAIN_DECK|LOWER_DECK|CONTOUR_[A-Z0-9]{1,8})$'),
  value bigint NOT NULL CHECK (value > 0),
  source_id text NOT NULL,
  verification text NOT NULL CHECK (verification IN ('UNVERIFIED','VERIFIED')),
  note text CHECK (note IS NULL OR length(btrim(note)) BETWEEN 1 AND 1000),
  PRIMARY KEY (edition, code, figure, scope),
  FOREIGN KEY (edition, code) REFERENCES cargo_ref.uld_type (edition, code),
  FOREIGN KEY (edition, source_id) REFERENCES cargo_ref.reference_source (edition, source_id),
  -- a base is of the type, a weight of the type or a deck, a height or volume of the type or a contour
  CONSTRAINT uld_figure_scope CHECK (CASE
    WHEN figure IN ('BASE_LENGTH_MM','BASE_WIDTH_MM','TARE_KG','TARE_ALLOWANCE_KG') THEN scope = 'ANY'
    WHEN figure = 'MAX_GROSS_KG' THEN scope IN ('ANY','MAIN_DECK','LOWER_DECK')
    ELSE scope = 'ANY' OR scope LIKE 'CONTOUR\_%' END)
);

-- The function that keeps the equipment rows (ref/000003) compared the edition's columns in one condition, which
-- PostgreSQL evaluates whole: on container_size_type a change was refused with SQLSTATE 42703 (no such field) instead
-- of 23001. Redefined with the comparison nested, so that every table it keeps refuses with restrict_violation, and
-- equipment_edition still lets only is_current change.
CREATE OR REPLACE FUNCTION cargo_ref.refuse_equipment_rewrite() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_TABLE_NAME = 'equipment_edition' AND TG_OP = 'UPDATE' THEN
    IF (NEW.edition, NEW.source, NEW.source_digest, NEW.published, NEW.note, NEW.loaded_at)
        IS NOT DISTINCT FROM (OLD.edition, OLD.source, OLD.source_digest, OLD.published, OLD.note, OLD.loaded_at) THEN
      RETURN NEW;
    END IF;
  END IF;
  RAISE EXCEPTION 'cargo_ref: % rows of edition % cannot be %d', TG_TABLE_NAME, OLD.edition, lower(TG_OP)
    USING ERRCODE = 'restrict_violation';
END $fn$;

CREATE TRIGGER reference_source_kept BEFORE UPDATE OR DELETE ON cargo_ref.reference_source
  FOR EACH ROW EXECUTE FUNCTION cargo_ref.refuse_equipment_rewrite();
CREATE TRIGGER uld_type_kept BEFORE UPDATE OR DELETE ON cargo_ref.uld_type
  FOR EACH ROW EXECUTE FUNCTION cargo_ref.refuse_equipment_rewrite();
CREATE TRIGGER uld_figure_kept BEFORE UPDATE OR DELETE ON cargo_ref.uld_figure
  FOR EACH ROW EXECUTE FUNCTION cargo_ref.refuse_equipment_rewrite();

-- Edition EQUIPMENT-2026-12-S2: the S1 container size-types unchanged, and the first ULD types. Every ULD figure is
-- UNVERIFIED and read on the airline's own page on 2026-12-02 (/home/tops/idp-cargo-tools/v2118/uld-sources.md):
--   CV  Cargolux's ULD page (its column MRW is the maximum gross; M/D main deck, BLY belly);
--   ABC AirBridgeCargo's ULD specifications.
-- Other sources disagree: AKE tare 82 kg and maximum gross 1,588 kg and 4.5 m3 at ABC (100 kg, 1,587 kg and 4.3 m3 at
-- CV); PMC's Q7 volume 19.35 m3 at CV (21.2 at ABC); PAG 5,000 kg and 170 kg in a Boeing document no longer online.
-- Not loaded: AKH's figures (Air Canada's page could not be read without a browser; forwarders' pages are no source);
-- PLA's belly figure (CV prints 4,626 kg, above its main-deck 3,175 kg, as for PAG); every IATA tare allowance (no
-- public source). The compiled figures (code,figure,scope,value,source, one line each, sorted) have SHA-256
-- 2d4919e9e759e528133363156ecf0cfb249fd359a0351baadf516aaebdf27dc0.

INSERT INTO cargo_ref.equipment_edition (edition, source, source_digest, published, note) VALUES ('EQUIPMENT-2026-12-S2',
  'S1''s container size-types; ULD types with figures read on airlines'' ULD pages (Cargolux, AirBridgeCargo), each figure naming its source',
  'sha256:2d4919e9e759e528133363156ecf0cfb249fd359a0351baadf516aaebdf27dc0', DATE '2026-12-02',
  'Container size-types as in S1; ULD figures unverified, to be verified before the pilot; AKH without figures');

INSERT INTO cargo_ref.container_size_type (edition, code, description, teu, max_gross_kg, tare_kg, capacity_cm3)
  SELECT 'EQUIPMENT-2026-12-S2', code, description, teu, max_gross_kg, tare_kg, capacity_cm3
  FROM cargo_ref.container_size_type WHERE edition = 'EQUIPMENT-2026-11-S1';

INSERT INTO cargo_ref.reference_source (edition, source_id, kind, publisher, title, url, accessed, note) VALUES
  ('EQUIPMENT-2026-12-S2', 'CV', 'AIRLINE_SPECIFICATION', 'Cargolux Airlines International', 'ULDs (fleet and equipment)',
   'http://www.cargolux.com/fleet-equipment/ulds', DATE '2026-12-02', 'No page date. MRW is the maximum gross; M/D main deck, BLY belly.'),
  ('EQUIPMENT-2026-12-S2', 'ABC', 'AIRLINE_SPECIFICATION', 'AirBridgeCargo Airlines', 'ULD Specifications',
   'https://airbridgecargo.com/en/page/70/loading-devices', DATE '2026-12-02', 'Footer (c) 2026; no page date.');

INSERT INTO cargo_ref.uld_type (edition, code, category, description) VALUES
  ('EQUIPMENT-2026-12-S2', 'AKE', 'CONTAINER', 'LD3: contoured lower-deck container, half width, one angled side'),
  ('EQUIPMENT-2026-12-S2', 'AKH', 'CONTAINER', 'LD3-45: contoured lower-deck container for narrow-body aircraft'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'PALLET', '96 x 125 in general-purpose pallet'),
  ('EQUIPMENT-2026-12-S2', 'PAG', 'PALLET', '88 x 125 in general-purpose pallet'),
  ('EQUIPMENT-2026-12-S2', 'PLA', 'PALLET', '60.4 x 125 in pallet');

INSERT INTO cargo_ref.uld_figure (edition, code, figure, scope, value, source_id, verification, note) VALUES
  ('EQUIPMENT-2026-12-S2', 'AKE', 'BASE_LENGTH_MM', 'ANY', 1562, 'CV', 'UNVERIFIED', 'external 1562 x 1534 x 1626 mm'),
  ('EQUIPMENT-2026-12-S2', 'AKE', 'BASE_WIDTH_MM', 'ANY', 1534, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'AKE', 'HEIGHT_MM', 'ANY', 1626, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'AKE', 'TARE_KG', 'ANY', 100, 'CV', 'UNVERIFIED', 'ABC gives 82 kg'),
  ('EQUIPMENT-2026-12-S2', 'AKE', 'MAX_GROSS_KG', 'MAIN_DECK', 1587, 'CV', 'UNVERIFIED', 'printed 1587 M/D; ABC gives 1,588 kg'),
  ('EQUIPMENT-2026-12-S2', 'AKE', 'VOLUME_CM3', 'ANY', 4300000, 'CV', 'UNVERIFIED', 'ABC gives 4.5 m3 (AS1825)'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'BASE_LENGTH_MM', 'ANY', 3175, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'BASE_WIDTH_MM', 'ANY', 2440, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'TARE_KG', 'ANY', 120, 'ABC', 'UNVERIFIED', 'CV gives no tare'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'MAX_GROSS_KG', 'MAIN_DECK', 6804, 'CV', 'UNVERIFIED', 'printed 6804 M/D'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'MAX_GROSS_KG', 'LOWER_DECK', 5034, 'CV', 'UNVERIFIED', 'printed 5034 BLY'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'HEIGHT_MM', 'CONTOUR_LD', 1626, 'ABC', 'UNVERIFIED', 'printed H 162.6 cm (64 in); CV belly 1620 mm'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'VOLUME_CM3', 'CONTOUR_LD', 11500000, 'ABC', 'UNVERIFIED', 'CV belly 10.85 m3'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'HEIGHT_MM', 'CONTOUR_Q6', 2438, 'ABC', 'UNVERIFIED', 'printed H 243.8 cm (96 in)'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'VOLUME_CM3', 'CONTOUR_Q6', 17000000, 'ABC', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'HEIGHT_MM', 'CONTOUR_Q7', 2997, 'ABC', 'UNVERIFIED', 'printed H 299.7 cm (118 in); CV 3000 mm'),
  ('EQUIPMENT-2026-12-S2', 'PMC', 'VOLUME_CM3', 'CONTOUR_Q7', 21200000, 'ABC', 'UNVERIFIED', 'CV gives 19.35 m3'),
  ('EQUIPMENT-2026-12-S2', 'PAG', 'BASE_LENGTH_MM', 'ANY', 3175, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PAG', 'BASE_WIDTH_MM', 'ANY', 2235, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PAG', 'TARE_KG', 'ANY', 100, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PAG', 'MAX_GROSS_KG', 'MAIN_DECK', 6804, 'CV', 'UNVERIFIED', 'printed 6804 M/D'),
  ('EQUIPMENT-2026-12-S2', 'PAG', 'MAX_GROSS_KG', 'LOWER_DECK', 4626, 'CV', 'UNVERIFIED', 'printed 4626 BLY'),
  ('EQUIPMENT-2026-12-S2', 'PLA', 'BASE_LENGTH_MM', 'ANY', 3175, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PLA', 'BASE_WIDTH_MM', 'ANY', 1534, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PLA', 'TARE_KG', 'ANY', 130, 'CV', 'UNVERIFIED', NULL),
  ('EQUIPMENT-2026-12-S2', 'PLA', 'MAX_GROSS_KG', 'ANY', 3175, 'CV', 'UNVERIFIED', 'printed "MRW 3175 700" without a deck; its 4626 BLY, above it, is not taken');

-- S2 is the current edition from here; S1 is kept as it was.
UPDATE cargo_ref.equipment_edition SET is_current = false WHERE edition = 'EQUIPMENT-2026-11-S1';
UPDATE cargo_ref.equipment_edition SET is_current = true WHERE edition = 'EQUIPMENT-2026-12-S2';
