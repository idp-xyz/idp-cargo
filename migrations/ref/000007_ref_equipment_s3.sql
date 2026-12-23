-- IDP-Cargo reference data / PostgreSQL 16 (V2.169, stage 9). Run only as the migrator role, never at service start.
-- Edition EQUIPMENT-2026-12-S3 (验收标准_阶段9_试点前.md 四 2): S2 whole (its container size-types, ULD types, figures and
-- sources), and four ISO 6346 size-types more, each figure a source's typical value, read on 2026-12-23, NOT VERIFIED
-- (待核: to be checked against the pilot's carriers before the pilot; a container's own CSC plate always governs):
--   22R1, 45R1: CMA CGM's reefer technical specifications
--     (https://www.cmacgm-group.com/en/activities/shipping-everything/reefer/technical-specifications; "non-contractual"):
--     20' reefer maximum gross 30,480 kg, average tare 3,010 kg, nominal 28.6 m3; 40' high cube reefer 34,000 kg,
--     4,740 kg, 68 m3. DSV gives 3,080 kg and 28.3 m3 for a 20' reefer, 4,480 kg and 67.3 m3 for a 40' one.
--   22U1, 42U1: DSV's open top container page
--     (https://www.dsv.com/en-us/our-solutions/modes-of-transport/sea-freight/shipping-container-dimensions/open-top-container;
--     "representative", varying by manufacturer, age and owner): 20' tare 2,350 kg, payload 28,130 kg, 32.5 m3; 40'
--     tare 3,850 kg, payload 26,630 kg, 66.4 m3. The page gives no maximum gross: tare and payload make 30,480 kg, the
--     ISO 668 rating, taken as the maximum gross.
-- Not loaded: 45ft (L5G1), flat racks and tanks (no source read; a flat rack has no capacity). The four rows below
-- (code,description,teu,max_gross_kg,tare_kg,capacity_cm3, one line each, sorted) have SHA-256 eae9775d217287be59b24a97c97397d0b2cd1433e92cd6eaef300c8212df00e8.

INSERT INTO cargo_ref.equipment_edition (edition, source, source_digest, published, note) VALUES ('EQUIPMENT-2026-12-S3',
  'S2 whole; 22R1 and 45R1 from CMA CGM''s reefer technical specifications; 22U1 and 42U1 from DSV''s open top container page',
  'sha256:eae9775d217287be59b24a97c97397d0b2cd1433e92cd6eaef300c8212df00e8', DATE '2026-12-23',
  'The four size-types added are typical values, not verified (待核): to be checked against the pilot''s carriers before the pilot');

INSERT INTO cargo_ref.container_size_type (edition, code, description, teu, max_gross_kg, tare_kg, capacity_cm3)
  SELECT 'EQUIPMENT-2026-12-S3', code, description, teu, max_gross_kg, tare_kg, capacity_cm3
  FROM cargo_ref.container_size_type WHERE edition = 'EQUIPMENT-2026-12-S2';
INSERT INTO cargo_ref.container_size_type (edition, code, description, teu, max_gross_kg, tare_kg, capacity_cm3) VALUES
  ('EQUIPMENT-2026-12-S3', '22R1', '20ft x 8ft 6in mechanically refrigerated container', 1, 30480, 3010, 28600000),
  ('EQUIPMENT-2026-12-S3', '45R1', '40ft x 9ft 6in high cube mechanically refrigerated container', 2, 34000, 4740, 68000000),
  ('EQUIPMENT-2026-12-S3', '22U1', '20ft x 8ft 6in open top container', 1, 30480, 2350, 32500000),
  ('EQUIPMENT-2026-12-S3', '42U1', '40ft x 8ft 6in open top container', 2, 30480, 3850, 66400000);

INSERT INTO cargo_ref.reference_source (edition, source_id, kind, publisher, title, url, accessed, note)
  SELECT 'EQUIPMENT-2026-12-S3', source_id, kind, publisher, title, url, accessed, note
  FROM cargo_ref.reference_source WHERE edition = 'EQUIPMENT-2026-12-S2';
INSERT INTO cargo_ref.uld_type (edition, code, category, description)
  SELECT 'EQUIPMENT-2026-12-S3', code, category, description FROM cargo_ref.uld_type WHERE edition = 'EQUIPMENT-2026-12-S2';
INSERT INTO cargo_ref.uld_figure (edition, code, figure, scope, value, source_id, verification, note)
  SELECT 'EQUIPMENT-2026-12-S3', code, figure, scope, value, source_id, verification, note
  FROM cargo_ref.uld_figure WHERE edition = 'EQUIPMENT-2026-12-S2';

-- S3 is the current edition from here; S2 is kept as it was.
UPDATE cargo_ref.equipment_edition SET is_current = false WHERE edition = 'EQUIPMENT-2026-12-S2';
UPDATE cargo_ref.equipment_edition SET is_current = true WHERE edition = 'EQUIPMENT-2026-12-S3';
