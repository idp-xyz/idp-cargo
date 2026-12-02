-- IDP-Cargo FIN V2.118 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The rule a CHARGEABLE apportionment line was measured by (stage 5; backlog PB8: the volumetric factors and rounding
-- per mode moved from FIN's constants to the reference data's measure rules, cargo_ref.measure_rule, ref/000006).
--   pool_apportionment_line.measure_rule: the reference data's rule the line's CHARGEABLE quantities were measured by,
--     the rule in force for the pool's mode when it was apportioned. NULL on lines of other methods, and on every line
--     written before this migration, which were measured by the rule of their pool's mode then (AIR-VOLUMETRIC-6000-
--     HALF-KG-V1 for AIR, SEA-LCL-WM-1000-V1 for SEA_LCL, both in MEASURE-2026-12-S1).
-- One nullable column with no default (no row is rewritten), its check, its foreign key to the rule, and a rule on new
-- lines: a CHARGEABLE line names a rule of its pool's mode, and one written naming none records the rule in force for
-- that mode then (FIN names it; it measured by it).
--
-- Locks: ALTER TABLE takes ACCESS EXCLUSIVE on cargo_fin.pool_apportionment_line while it checks the existing rows
-- against the check (each NULL) and the foreign key (none to check).

ALTER TABLE cargo_fin.pool_apportionment_line ADD COLUMN measure_rule text
    REFERENCES cargo_ref.measure_rule (code),
  ADD CONSTRAINT pool_apportionment_line_measure_method CHECK (measure_rule IS NULL OR method = 'CHARGEABLE');

-- A CHARGEABLE line written from here names the rule it was measured by, a rule of its pool's mode; written naming
-- none, it records the rule in force for that mode in the current measure edition.
CREATE FUNCTION cargo_fin.check_apportionment_line_measure() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  pool_mode text;
  rule_mode text;
BEGIN
  IF NEW.method <> 'CHARGEABLE' THEN
    RETURN NEW;
  END IF;
  SELECT p.mode INTO pool_mode FROM cargo_fin.consol_cost_pool p WHERE p.tenant_id = NEW.tenant_id AND p.pool_id = NEW.pool_id;
  IF NEW.measure_rule IS NULL THEN
    SELECT f.code INTO NEW.measure_rule FROM cargo_ref.measure_edition e JOIN cargo_ref.measure_rule_in_force f ON f.edition = e.edition
      WHERE e.is_current AND f.mode = pool_mode;
  END IF;
  SELECT r.mode INTO rule_mode FROM cargo_ref.measure_rule r WHERE r.code = NEW.measure_rule;
  IF NEW.measure_rule IS NULL OR rule_mode IS DISTINCT FROM pool_mode THEN
    RAISE EXCEPTION 'cargo_fin: CHARGEABLE line % of pool %/% apportionment % names no measure rule of its % pool (%)', NEW.line_no, NEW.tenant_id,
      NEW.pool_id, NEW.apportionment_no, pool_mode, coalesce(NEW.measure_rule, 'none')
      USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_apportionment_line_measure';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER pool_apportionment_line_measure BEFORE INSERT ON cargo_fin.pool_apportionment_line FOR EACH ROW
  EXECUTE FUNCTION cargo_fin.check_apportionment_line_measure();
