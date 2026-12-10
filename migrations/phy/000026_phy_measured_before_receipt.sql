-- IDP-Cargo PHY, stage 5's closing (V2.142) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- 000001 through 000025 are unchanged. 验收标准_阶段5收尾_状况组合.md 十 (the owner's twenty-fourth decision; the review of
-- V2.141, L2): a measurement is of the packs the lot had received when it was made.
--   * a measurement records how many receipt lines its lot had then (measurement_version.receipt_lines): the database
--     fills it when it is not given and refuses another number;
--   * a load line apportioned from its lot's measure is refused while the lot has more receipt lines than its latest
--     measurement is of (load_line_share_measured_before_receipt): the lot is measured again, or the packs are loaded
--     weighed for themselves. By the order the rows were recorded in, not by the business times they state.
-- Rows changed: measurement_version.receipt_lines of the measurements written before, the lot's receipt lines entered
-- no later than the measurement (at least 1: a lot is opened by a receipt).

ALTER TABLE cargo_phy.measurement_version ADD COLUMN receipt_lines integer CHECK (receipt_lines > 0);
ALTER TABLE cargo_phy.measurement_version NO FORCE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.receipt_line NO FORCE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.measurement_version DISABLE TRIGGER measurement_version_immutable;
UPDATE cargo_phy.measurement_version v SET receipt_lines = greatest(1, (SELECT count(*) FROM cargo_phy.receipt_line l
  WHERE l.tenant_id = v.tenant_id AND l.lot_id = v.lot_id AND l.entered_at <= v.entered_at));
ALTER TABLE cargo_phy.measurement_version ENABLE TRIGGER measurement_version_immutable;
ALTER TABLE cargo_phy.measurement_version FORCE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.receipt_line FORCE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.measurement_version ALTER COLUMN receipt_lines SET NOT NULL;

-- A measurement is of the receipt lines its lot has when it is written, under the lot's lock: the number is filled when
-- not given, and another number is refused. (The trigger's name puts it after the older rules of a measurement.)
CREATE FUNCTION cargo_phy.check_measurement_receipt_lines() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  n integer;
BEGIN
  PERFORM 1 FROM cargo_phy.cargo_lot WHERE tenant_id = NEW.tenant_id AND lot_id = NEW.lot_id FOR NO KEY UPDATE;
  n := (SELECT count(*) FROM cargo_phy.receipt_line l WHERE l.tenant_id = NEW.tenant_id AND l.lot_id = NEW.lot_id);
  IF NEW.receipt_lines IS NULL THEN
    NEW.receipt_lines := n;
  ELSIF NEW.receipt_lines <> n THEN
    RAISE EXCEPTION 'cargo_phy: measurement %/%/% says it is of % receipt lines; the lot has %', NEW.tenant_id, NEW.lot_id, NEW.version_no,
      NEW.receipt_lines, n USING ERRCODE = 'check_violation', CONSTRAINT = 'measurement_version_receipt_lines';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER measurement_version_zz_receipt_lines BEFORE INSERT ON cargo_phy.measurement_version FOR EACH ROW
  EXECUTE FUNCTION cargo_phy.check_measurement_receipt_lines();

-- A line apportioned from its lot's measure is not loaded while the lot has received packs after its latest
-- measurement, under the lot's lock. A lot never measured is the older rules' to refuse.
CREATE FUNCTION cargo_phy.check_load_line_share_measured() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  covered integer;
  n integer;
BEGIN
  PERFORM 1 FROM cargo_phy.cargo_lot WHERE tenant_id = NEW.tenant_id AND lot_id = NEW.lot_id FOR NO KEY UPDATE;
  covered := (SELECT v.receipt_lines FROM cargo_phy.measurement_version v WHERE v.tenant_id = NEW.tenant_id AND v.lot_id = NEW.lot_id
    ORDER BY v.version_no DESC LIMIT 1);
  n := (SELECT count(*) FROM cargo_phy.receipt_line l WHERE l.tenant_id = NEW.tenant_id AND l.lot_id = NEW.lot_id);
  IF covered < n THEN
    RAISE EXCEPTION 'cargo_phy: load line %/%/% takes a share of the measure of lot %, which is of % of its % receipt lines: the lot is measured '
      'again, or the packs are loaded weighed for themselves', NEW.tenant_id, NEW.execution_id, NEW.line_no, NEW.lot_id, covered, n
      USING ERRCODE = 'check_violation', CONSTRAINT = 'load_line_share_measured_before_receipt';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER load_line_zz_share_measured BEFORE INSERT ON cargo_phy.load_line FOR EACH ROW WHEN (NEW.basis = 'APPORTIONED')
  EXECUTE FUNCTION cargo_phy.check_load_line_share_measured();
