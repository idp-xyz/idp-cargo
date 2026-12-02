-- IDP-Cargo PHY V2.121 / PostgreSQL 16. Run only as the migrator role, never at service start. ULD load units (stage 5;
-- the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md): an air consolidation plans the ULDs its cargo is to
-- be built up on, each with the limits then known frozen with their sources: the reference data's figures of its IATA
-- type in the current equipment edition (an airline's own published page, verified or not), the tenant's verified data
-- of the booking's airline (ORG) and the booking's per-ULD limits (BOOK). 000001 through 000011 are unchanged; this
-- migration redefines two of their functions (check_planned_load_unit of 000003, check_close_envelope of 000005).
--
-- Changed: planned_load_unit admits the kind ULD on an AIR_CONSOL consolidation, with its IATA type, the reference
-- edition (a foreign key to cargo_ref.uld_type), its deck and contour (NULL: to be confirmed), the booking's capacity
-- line and the airline's data version it was planned against (NULL when none); a container's columns are NULL for it, and
-- a container's ULD columns NULL. Existing rows are containers and keep every value. A consolidation's close is checked
-- against the envelope of its containers only: a ULD has no envelope before its build-up.
-- Added: planned_load_unit_figure, a ULD's figures, each for a scope from a source (REFERENCE, AIRLINE, BOOKING) with the
-- source's reference, whether it is verified and, for a booking's total-gross limit, what it is (its basis).
--
-- What the database refuses: a ULD on another kind of consolidation, or of a type the edition named does not have; a
-- container with a ULD's columns, a ULD with a container's, a deck other than MAIN_DECK or LOWER_DECK, a contour other
-- than 1 to 8 capitals and digits, a booking's line or an airline's version named in part; a figure of a container, a
-- figure name its source does not give, a scope out of form or that the figure cannot have, a value of 0 or less, more than
-- 64 figures, a reference figure that is not the
-- reference data's row (its value, its source, its verification) for the unit's edition and type, the reference data's
-- figures of the type not all frozen (at commit), an airline's or a booking's figure on a unit that names no airline's
-- data or booking, an airline's or a booking's figure not verified, a basis on anything but a booking's total-gross limit
-- or none on it; a figure written after its unit's transaction or after its removal; a change or deletion of a figure;
-- another tenant's rows.
-- What only the domain keeps: that the airline's and the booking's figures are what ORG and BOOK said when the unit was
-- planned (PHY may not read them; the composition root asks them), and which booking and airline those are.

ALTER TABLE cargo_phy.planned_load_unit
  DROP CONSTRAINT planned_load_unit_kind_check,
  DROP CONSTRAINT planned_load_unit_type_code_check,
  ALTER COLUMN equipment_edition DROP NOT NULL,
  ALTER COLUMN teu_tenths DROP NOT NULL,
  ALTER COLUMN max_gross_kg DROP NOT NULL,
  ALTER COLUMN tare_kg DROP NOT NULL,
  ALTER COLUMN capacity_cm3 DROP NOT NULL,
  ADD COLUMN uld_edition text,
  ADD COLUMN deck text,
  ADD COLUMN contour text,
  ADD COLUMN booking_id text,
  ADD COLUMN capacity_version integer,
  ADD COLUMN capacity_line integer,
  ADD COLUMN airline_party_id text,
  ADD COLUMN airline_version integer,
  ADD CONSTRAINT planned_load_unit_uld_type FOREIGN KEY (uld_edition, type_code) REFERENCES cargo_ref.uld_type (edition, code),
  ADD CONSTRAINT planned_load_unit_shape CHECK (CASE kind
    WHEN 'CONTAINER' THEN type_code ~ '^[0-9A-Z]{2}[A-Z][0-9A-Z]$' AND equipment_edition IS NOT NULL AND teu_tenths IS NOT NULL
      AND max_gross_kg IS NOT NULL AND tare_kg IS NOT NULL AND capacity_cm3 IS NOT NULL AND uld_edition IS NULL AND deck IS NULL AND contour IS NULL
      AND booking_id IS NULL AND capacity_version IS NULL AND capacity_line IS NULL AND airline_party_id IS NULL AND airline_version IS NULL
    WHEN 'ULD' THEN type_code ~ '^[ADRPF][A-Z]{2}$' AND uld_edition IS NOT NULL AND equipment_edition IS NULL AND teu_tenths IS NULL
      AND max_gross_kg IS NULL AND tare_kg IS NULL AND capacity_cm3 IS NULL
      AND (deck IS NULL OR deck IN ('MAIN_DECK','LOWER_DECK')) AND (contour IS NULL OR contour ~ '^[A-Z0-9]{1,8}$')
      AND (booking_id IS NULL) = (capacity_version IS NULL) AND (booking_id IS NULL) = (capacity_line IS NULL)
      AND (booking_id IS NULL OR (length(btrim(booking_id)) BETWEEN 1 AND 128 AND capacity_version > 0 AND capacity_line > 0))
      AND (airline_party_id IS NULL) = (airline_version IS NULL)
      AND (airline_party_id IS NULL OR (length(btrim(airline_party_id)) BETWEEN 1 AND 128 AND airline_version > 0))
    ELSE false END);

CREATE TABLE cargo_phy.planned_load_unit_figure (
 tenant_id text NOT NULL,
 consolidation_id text NOT NULL,
 unit_no integer NOT NULL,
 source text NOT NULL CHECK (source IN ('REFERENCE','AIRLINE','BOOKING')),
 figure text NOT NULL,
 scope text NOT NULL CHECK (scope ~ '^(ANY|MAIN_DECK|LOWER_DECK|CONTOUR_[A-Z0-9]{1,8})$'),
 value bigint NOT NULL CHECK (value > 0),
 reference text NOT NULL CHECK (reference ~ '^[A-Za-z0-9][A-Za-z0-9._:/-]{0,199}$'),
 verified boolean NOT NULL,
 basis text,
 PRIMARY KEY (tenant_id, consolidation_id, unit_no, source, figure, scope),
 FOREIGN KEY (tenant_id, consolidation_id, unit_no) REFERENCES cargo_phy.planned_load_unit (tenant_id, consolidation_id, unit_no),
 CONSTRAINT planned_load_unit_figure_name CHECK (CASE source
   WHEN 'REFERENCE' THEN figure IN ('BASE_LENGTH_MM','BASE_WIDTH_MM','HEIGHT_MM','TARE_KG','MAX_GROSS_KG','VOLUME_CM3','TARE_ALLOWANCE_KG')
   WHEN 'AIRLINE' THEN figure IN ('MAX_GROSS_KG','TARE_KG','VOLUME_CM3','HEIGHT_MM') AND verified
   ELSE figure IN ('MAX_GROSS_KG','MAX_CARGO_KG') AND verified END),
 -- a base or a tare for the type, a total-gross or cargo limit for the type or a deck, a height or volume for the type or
 -- a contour (the reference data's rule, and ORG's)
 CONSTRAINT planned_load_unit_figure_scope CHECK (CASE
   WHEN figure IN ('BASE_LENGTH_MM','BASE_WIDTH_MM','TARE_KG','TARE_ALLOWANCE_KG') THEN scope = 'ANY'
   WHEN figure IN ('MAX_GROSS_KG','MAX_CARGO_KG') THEN scope IN ('ANY','MAIN_DECK','LOWER_DECK')
   ELSE scope = 'ANY' OR scope LIKE 'CONTOUR\_%' END),
 CONSTRAINT planned_load_unit_figure_basis CHECK ((basis IS NOT NULL) = (source = 'BOOKING' AND figure = 'MAX_GROSS_KG')
   AND (basis IS NULL OR (length(basis) BETWEEN 1 AND 200 AND basis = btrim(basis))))
);

-- A figure is of a ULD planned in this very transaction and not removed (the unit's row is written once more only by its
-- removal, which gives it this transaction's xmin too: a figure follows its planning, never a removal), from a source the
-- unit names; a reference figure is the reference data's row of the unit's edition and type.
CREATE FUNCTION cargo_phy.check_planned_load_unit_figure() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  u cargo_phy.planned_load_unit;
BEGIN
  SELECT * INTO u FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id AND unit_no = NEW.unit_no;
  -- the row's xmin is read from the table: a row variable carries the columns, not the system ones
  IF u.kind IS DISTINCT FROM 'ULD' OR NOT EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit p WHERE p.tenant_id = NEW.tenant_id
       AND p.consolidation_id = NEW.consolidation_id AND p.unit_no = NEW.unit_no AND p.status = 'PLANNED' AND p.xmin = pg_current_xact_id()::xid)
     OR NEW.source = 'AIRLINE' AND u.airline_party_id IS NULL
     OR NEW.source = 'BOOKING' AND u.booking_id IS NULL
     OR NEW.source = 'REFERENCE' AND NOT EXISTS (SELECT 1 FROM cargo_ref.uld_figure f WHERE f.edition = u.uld_edition AND f.code = u.type_code
       AND f.figure = NEW.figure AND f.scope = NEW.scope AND f.value = NEW.value AND f.source_id = NEW.reference
       AND (f.verification = 'VERIFIED') = NEW.verified) THEN
    RAISE EXCEPTION 'cargo_phy: figure % % % of unit %/%/% is not its source''s', NEW.source, NEW.figure, NEW.scope, NEW.tenant_id, NEW.consolidation_id,
      NEW.unit_no USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_figure_source';
  END IF;
  -- at most 64 figures, counted on each insert (not deferrable: the re-check of V2.121's review); the figures written
  -- before it in the transaction, the same statement's included, are counted
  IF (SELECT count(*) FROM cargo_phy.planned_load_unit_figure x WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id
       AND x.unit_no = NEW.unit_no) >= 64 THEN
    RAISE EXCEPTION 'cargo_phy: ULD %/%/% has 64 figures already', NEW.tenant_id, NEW.consolidation_id, NEW.unit_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_uld_figures_count';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER planned_load_unit_figure_source BEFORE INSERT ON cargo_phy.planned_load_unit_figure
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_planned_load_unit_figure();

-- A figure is written with its unit (checked at commit).
CREATE FUNCTION cargo_phy.check_planned_load_unit_figure_with_unit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.planned_load_unit u WHERE u.tenant_id = NEW.tenant_id AND u.consolidation_id = NEW.consolidation_id
       AND u.unit_no = NEW.unit_no AND u.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_phy: the figures of unit %/%/% are written with it', NEW.tenant_id, NEW.consolidation_id, NEW.unit_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_figure_with_unit';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER planned_load_unit_figure_with_unit AFTER INSERT ON cargo_phy.planned_load_unit_figure
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_planned_load_unit_figure_with_unit();

-- At commit, a ULD has frozen every figure the reference data gives its type in its edition (and 64 figures at most,
-- which each figure's insert checks too, so that a SET CONSTRAINTS cannot leave figures uncounted). Made immediate by a
-- SET CONSTRAINTS, the reference count is checked before the figures and refuses the unit: it can be made stricter,
-- never escaped.
CREATE FUNCTION cargo_phy.check_planned_uld_reference_figures() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.kind = 'ULD' AND (SELECT count(*) FROM cargo_phy.planned_load_unit_figure x WHERE x.tenant_id = NEW.tenant_id
       AND x.consolidation_id = NEW.consolidation_id AND x.unit_no = NEW.unit_no) > 64 THEN
    RAISE EXCEPTION 'cargo_phy: ULD %/%/% has more than 64 figures', NEW.tenant_id, NEW.consolidation_id, NEW.unit_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_uld_figures_count';
  END IF;
  IF NEW.kind = 'ULD' AND (SELECT count(*) FROM cargo_ref.uld_figure f WHERE f.edition = NEW.uld_edition AND f.code = NEW.type_code)
       <> (SELECT count(*) FROM cargo_phy.planned_load_unit_figure x WHERE x.tenant_id = NEW.tenant_id AND x.consolidation_id = NEW.consolidation_id
         AND x.unit_no = NEW.unit_no AND x.source = 'REFERENCE') THEN
    RAISE EXCEPTION 'cargo_phy: ULD %/%/% has not frozen every reference figure of %', NEW.tenant_id, NEW.consolidation_id, NEW.unit_no, NEW.type_code
      USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_uld_reference_figures';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER planned_uld_reference_figures AFTER INSERT ON cargo_phy.planned_load_unit
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_planned_uld_reference_figures();

CREATE TRIGGER planned_load_unit_figure_immutable BEFORE UPDATE OR DELETE ON cargo_phy.planned_load_unit_figure
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();
ALTER TABLE cargo_phy.planned_load_unit_figure ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.planned_load_unit_figure FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_phy.planned_load_unit_figure USING (tenant_id = current_setting('app.tenant_id', true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id', true));

-- 000003's unit rules, with the ULD: a unit follows the consolidation's previous one; a container on an own-container
-- LCL consolidation with its type's reference limits, a ULD on an air consolidation (its type is the edition's, by the
-- foreign key). Only its removal is written later, once, while the consolidation is OPEN or CLOSED; units are never
-- deleted; a planning or removal is not dated before the consolidation's latest change.
CREATE OR REPLACE FUNCTION cargo_phy.check_planned_load_unit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  removal text[] := ARRAY['status','remove_reason','removed_by','removed_at','remove_entered_at'];
  c cargo_phy.consolidation;
  t cargo_ref.container_size_type;
  last integer;
  latest timestamptz;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: planned load units are kept' USING ERRCODE = 'restrict_violation';
  END IF;
  IF TG_OP = 'UPDATE' AND (OLD.status <> 'PLANNED' OR NEW.status <> 'REMOVED' OR to_jsonb(OLD) - removal IS DISTINCT FROM to_jsonb(NEW) - removal) THEN
    RAISE EXCEPTION 'cargo_phy: planned load unit %/%/% can only be removed, once', OLD.tenant_id, OLD.consolidation_id, OLD.unit_no
      USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT * INTO c FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR NO KEY UPDATE;
  IF c.state IS NULL OR c.state NOT IN ('OPEN','CLOSED') THEN
    RAISE EXCEPTION 'cargo_phy: consolidation %/% is %; its load units are frozen', NEW.tenant_id, NEW.consolidation_id, c.state
      USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_frozen';
  END IF;
  SELECT greatest((SELECT max(written_at) FROM cargo_phy.consolidation_version v
      WHERE v.tenant_id = NEW.tenant_id AND v.consolidation_id = NEW.consolidation_id),
    (SELECT max(greatest(u.planned_at, u.removed_at)) FROM cargo_phy.planned_load_unit u
      WHERE u.tenant_id = NEW.tenant_id AND u.consolidation_id = NEW.consolidation_id)) INTO latest;
  IF (CASE TG_OP WHEN 'INSERT' THEN NEW.planned_at ELSE NEW.removed_at END) < latest THEN
    RAISE EXCEPTION 'cargo_phy: load unit %/%/% is dated before the consolidation''s latest change', NEW.tenant_id, NEW.consolidation_id,
      NEW.unit_no USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_time';
  END IF;
  IF TG_OP = 'UPDATE' THEN
    RETURN NEW;
  END IF;
  SELECT max(unit_no) INTO last FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id;
  IF NEW.unit_no <> coalesce(last, 0) + 1 OR NEW.status <> 'PLANNED' THEN
    RAISE EXCEPTION 'cargo_phy: load unit % does not follow consolidation %/%', NEW.unit_no, NEW.tenant_id, NEW.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_follows';
  END IF;
  IF NEW.kind = 'ULD' THEN
    IF c.kind <> 'AIR_CONSOL' THEN
      RAISE EXCEPTION 'cargo_phy: consolidation %/% is %; ULDs are planned on AIR_CONSOL', NEW.tenant_id, NEW.consolidation_id, c.kind
        USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_follows';
    END IF;
    RETURN NEW;
  END IF;
  SELECT * INTO t FROM cargo_ref.container_size_type WHERE edition = NEW.equipment_edition AND code = NEW.type_code;
  IF c.kind <> 'SEA_LCL_OWN' OR t.code IS NULL
     OR NEW.teu_tenths <> t.teu * 10 OR NEW.max_gross_kg <> t.max_gross_kg OR NEW.tare_kg <> t.tare_kg OR NEW.capacity_cm3 <> t.capacity_cm3 THEN
    RAISE EXCEPTION 'cargo_phy: load unit % does not follow consolidation %/% or its type''s reference limits', NEW.unit_no, NEW.tenant_id,
      NEW.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_load_unit_follows';
  END IF;
  RETURN NEW;
END $fn$;

-- 000005's close rule, against the containers' envelope only: a ULD has no envelope before its build-up.
CREATE OR REPLACE FUNCTION cargo_phy.check_close_envelope() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  unit_count bigint;
  unit_payload numeric;
  unit_capacity numeric;
  planned_weight numeric;
  planned_volume numeric;
  unchecked boolean;
  over boolean;
BEGIN
  IF NEW.change <> 'CLOSED' THEN
    RETURN NEW;
  END IF;
  PERFORM 1 FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR NO KEY UPDATE;
  SELECT count(*), coalesce(sum((max_gross_kg - tare_kg) * 1000), 0), coalesce(sum(capacity_cm3), 0) INTO unit_count, unit_payload, unit_capacity
    FROM cargo_phy.planned_load_unit WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id AND status = 'PLANNED'
      AND kind = 'CONTAINER';
  SELECT coalesce(sum(cargo_phy.grams(gross_weight_unit, gross_weight)), 0), coalesce(sum(cargo_phy.cubic_cm(volume_unit, volume)), 0),
      coalesce(bool_or(cargo_phy.grams(gross_weight_unit, gross_weight) IS NULL
        OR (volume IS NOT NULL AND cargo_phy.cubic_cm(volume_unit, volume) IS NULL)), false)
    INTO planned_weight, planned_volume, unchecked
    FROM cargo_phy.membership_entry WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id AND ended_at IS NULL;
  over := unit_count > 0 AND (unchecked OR planned_weight > unit_payload OR planned_volume > unit_capacity);
  IF over <> (NEW.reason IS NOT NULL) THEN
    RAISE EXCEPTION 'cargo_phy: close of consolidation %/% %', NEW.tenant_id, NEW.consolidation_id,
      CASE WHEN over THEN 'exceeds its load units'' envelope without an overrun reason' ELSE 'gives an overrun reason within its envelope' END
      USING ERRCODE = 'check_violation', CONSTRAINT = 'consolidation_close_envelope';
  END IF;
  RETURN NEW;
END $fn$;
