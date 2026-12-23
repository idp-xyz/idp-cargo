-- IDP-Cargo PHY (V2.175) / PostgreSQL 16. Run only as the migrator role, never at service start. Dangerous goods
-- (验收标准_阶段10_收尾余项.md 四之二): what the warehouse finds marked on a lot's packages, with the shipper's
-- declaration as evidence, a record replacing the one in force; and the checks a ULD's completion makes of the dangerous
-- goods built on it. The classes, those the forwarder does not build up and those that may not share a ULD are IATA
-- DGR's as Cargo reads them (Table 9.3.A), not checked against the current edition's text.

-- An item is a UN number, a class or division, up to three other subsidiary hazards, a packing group, cargo aircraft
-- only or not; a record holds at most 20 (none: the lot holds none).
CREATE FUNCTION cargo_phy.dangerous_goods_valid(items jsonb) RETURNS boolean LANGUAGE sql IMMUTABLE AS $fn$
  SELECT jsonb_typeof(items) = 'array' AND jsonb_array_length(items) <= 20 AND NOT EXISTS (
    SELECT 1 FROM jsonb_array_elements(items) i WHERE NOT (
      jsonb_typeof(i) = 'object'
      -- the item's own keys, nothing else (the review's L2)
      AND (SELECT array_agg(k ORDER BY k) FROM jsonb_object_keys(i) k) = ARRAY['cargo_aircraft_only','class','packing_group','subsidiary','un_number']
      AND jsonb_typeof(i->'un_number') = 'string' AND i->>'un_number' ~ '^(UN(000[1-9]|00[1-9][0-9]|0[1-9][0-9]{2}|[1-9][0-9]{3})|ID8000)$'
      AND jsonb_typeof(i->'class') = 'string'
      AND i->>'class' = ANY (ARRAY['1.1','1.2','1.3','1.4','1.4S','1.5','1.6','2.1','2.2','2.3','3','4.1','4.2','4.3','5.1','5.2','6.1','6.2','7','8','9'])
      AND jsonb_typeof(i->'packing_group') = 'string' AND i->>'packing_group' IN ('', 'I', 'II', 'III')
      AND jsonb_typeof(i->'cargo_aircraft_only') = 'boolean'
      AND jsonb_typeof(i->'subsidiary') = 'array' AND jsonb_array_length(i->'subsidiary') <= 3
      AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(i->'subsidiary') s WHERE jsonb_typeof(s) <> 'string' OR NOT (s #>> '{}') = ANY
        (ARRAY['1','1.1','1.2','1.3','1.4','1.4S','1.5','1.6','2.1','2.2','2.3','3','4.1','4.2','4.3','5.1','5.2','6.1','6.2','7','8','9'])
        OR s #>> '{}' = i->>'class')
      AND (SELECT count(*) = count(DISTINCT s #>> '{}') FROM jsonb_array_elements(i->'subsidiary') s)))
$fn$;

CREATE TABLE cargo_phy.dangerous_goods_record (
 tenant_id text NOT NULL,
 lot_id text NOT NULL,
 record_no integer NOT NULL CHECK (record_no > 0),
 items jsonb NOT NULL CONSTRAINT dangerous_goods_items CHECK (cargo_phy.dangerous_goods_valid(items)),
 evidence_source text NOT NULL CHECK (length(btrim(evidence_source)) BETWEEN 1 AND 64),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 128),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 evidence_occurred_at timestamptz NOT NULL,
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 -- a lot opened by a transfer carries the source's record in force as its first (the review's M1)
 inherited_from_lot_id text,
 inherited_from_no integer,
 PRIMARY KEY (tenant_id, lot_id, record_no),
 FOREIGN KEY (tenant_id, lot_id) REFERENCES cargo_phy.cargo_lot (tenant_id, lot_id),
 FOREIGN KEY (tenant_id, inherited_from_lot_id, inherited_from_no) REFERENCES cargo_phy.dangerous_goods_record (tenant_id, lot_id, record_no),
 CONSTRAINT dangerous_goods_evidence_time CHECK (evidence_occurred_at <= recorded_at),
 CONSTRAINT dangerous_goods_inherited CHECK ((inherited_from_lot_id IS NULL) = (inherited_from_no IS NULL)
   AND (inherited_from_lot_id IS NULL OR record_no = 1))
);
-- kept as the screening results are; added while the lot is not closed, numbered after the last
CREATE TRIGGER dangerous_goods_record_immutable BEFORE UPDATE OR DELETE ON cargo_phy.dangerous_goods_record
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change();
CREATE TRIGGER dangerous_goods_record_rules BEFORE INSERT ON cargo_phy.dangerous_goods_record
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_lot_addition();
CREATE FUNCTION cargo_phy.check_dangerous_goods_numbered() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.record_no <> 1 + coalesce((SELECT max(d.record_no) FROM cargo_phy.dangerous_goods_record d WHERE d.tenant_id = NEW.tenant_id
       AND d.lot_id = NEW.lot_id), 0) THEN
    RAISE EXCEPTION 'cargo_phy: a lot''s dangerous goods records are numbered without gaps'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dangerous_goods_record_numbered';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER dangerous_goods_record_numbered BEFORE INSERT ON cargo_phy.dangerous_goods_record
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_dangerous_goods_numbered();

-- A record with items is not taken while the lot has live packs on a ULD completed and not reopened: the completion
-- checked what it carried then (the review's M2); reopen the ULD first. A record without items is taken.
CREATE FUNCTION cargo_phy.check_dangerous_goods_on_completed() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF jsonb_array_length(NEW.items) > 0 AND EXISTS (SELECT 1 FROM cargo_phy.load_line l JOIN cargo_phy.load_execution x
       ON x.tenant_id = l.tenant_id AND x.execution_id = l.execution_id
     WHERE l.tenant_id = NEW.tenant_id AND l.lot_id = NEW.lot_id AND x.kind = 'BUILD_UP' AND cargo_phy.build_up_completed(l.tenant_id, l.execution_id)
       AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id AND r.execution_id = l.execution_id
         AND r.line_no = l.line_no), 0)) THEN
    RAISE EXCEPTION 'cargo_phy: lot %/% is on a completed ULD: reopen it before recording its dangerous goods', NEW.tenant_id, NEW.lot_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dangerous_goods_record_completed_uld';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER dangerous_goods_record_completed_uld BEFORE INSERT ON cargo_phy.dangerous_goods_record
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_dangerous_goods_on_completed();

-- At commit: a transfer whose source holds dangerous goods in force carries them to its new lot as that lot's first record,
-- naming the source's record (the review's M1); a record named inherited is the source's of that lot's transfer.
CREATE FUNCTION cargo_phy.check_dangerous_goods_transferred() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  src cargo_phy.dangerous_goods_record;
BEGIN
  IF TG_TABLE_NAME = 'lot_transfer' THEN
    SELECT * INTO src FROM cargo_phy.dangerous_goods_record d WHERE d.tenant_id = NEW.tenant_id AND d.lot_id = NEW.lot_id
      ORDER BY d.record_no DESC LIMIT 1;
    IF src.record_no IS NOT NULL AND jsonb_array_length(src.items) > 0 AND NOT EXISTS (SELECT 1 FROM cargo_phy.dangerous_goods_record d
         WHERE d.tenant_id = NEW.tenant_id AND d.lot_id = to_jsonb(NEW)->>'to_lot_id' AND d.record_no = 1
           AND d.inherited_from_lot_id = NEW.lot_id AND d.inherited_from_no = src.record_no AND d.items = src.items) THEN
      RAISE EXCEPTION 'cargo_phy: transfer %/%/% does not carry the source''s dangerous goods', NEW.tenant_id, NEW.lot_id, to_jsonb(NEW)->>'transfer_no'
        USING ERRCODE = 'check_violation', CONSTRAINT = 'lot_transfer_dangerous_goods';
    END IF;
  ELSIF to_jsonb(NEW)->>'inherited_from_lot_id' IS NOT NULL AND (NOT EXISTS (SELECT 1 FROM cargo_phy.lot_transfer t
       WHERE t.tenant_id = NEW.tenant_id AND t.lot_id = to_jsonb(NEW)->>'inherited_from_lot_id' AND t.to_lot_id = NEW.lot_id)
       -- the record it names holds dangerous goods, the same as it carries (the recheck's N2)
       OR NOT EXISTS (SELECT 1 FROM cargo_phy.dangerous_goods_record o WHERE o.tenant_id = NEW.tenant_id
         AND o.lot_id = to_jsonb(NEW)->>'inherited_from_lot_id' AND o.record_no = (to_jsonb(NEW)->>'inherited_from_no')::int
         AND jsonb_array_length(o.items) > 0 AND o.items = (to_jsonb(NEW)->'items'))) THEN
    RAISE EXCEPTION 'cargo_phy: lot %/% names a record of a lot it was not transferred from', NEW.tenant_id, NEW.lot_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dangerous_goods_inherited';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER lot_transfer_dangerous_goods AFTER INSERT ON cargo_phy.lot_transfer DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_dangerous_goods_transferred();
CREATE CONSTRAINT TRIGGER dangerous_goods_record_inherited AFTER INSERT ON cargo_phy.dangerous_goods_record DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_dangerous_goods_transferred();
ALTER TABLE cargo_phy.dangerous_goods_record ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.dangerous_goods_record FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_phy.dangerous_goods_record USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));

-- A completion states whether the ULD flies on a cargo aircraft, as the airline confirmed.
ALTER TABLE cargo_phy.build_up_completion ADD COLUMN cargo_aircraft_only boolean NOT NULL DEFAULT false;

-- A ULD completes only when the dangerous goods in force on its live lots may be built up by the forwarder, those for
-- cargo aircraft only fly on a cargo aircraft, and no two hazards that may not share a ULD are on it. Its own trigger,
-- beside cargo_phy.check_build_up_completion, which it leaves as it is.
CREATE FUNCTION cargo_phy.check_build_up_dangerous_goods() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  why text;
BEGIN
  WITH live AS (
    SELECT DISTINCT l.lot_id FROM cargo_phy.load_line l WHERE l.tenant_id = NEW.tenant_id AND l.execution_id = NEW.execution_id
      AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id = l.tenant_id AND r.execution_id = l.execution_id
        AND r.line_no = l.line_no), 0)
  ), items AS (
    SELECT live.lot_id, e.item, e.n FROM live
      CROSS JOIN LATERAL (SELECT d.items FROM cargo_phy.dangerous_goods_record d WHERE d.tenant_id = NEW.tenant_id AND d.lot_id = live.lot_id
        ORDER BY d.record_no DESC LIMIT 1) d
      CROSS JOIN LATERAL jsonb_array_elements(d.items) WITH ORDINALITY AS e(item, n)
  ), hazards AS (
    SELECT i.lot_id, i.n, h.hazard FROM items i
      CROSS JOIN LATERAL (SELECT i.item->>'class' UNION ALL SELECT jsonb_array_elements_text(i.item->'subsidiary')) AS h(hazard)
  )
  SELECT CASE
    WHEN EXISTS (SELECT 1 FROM hazards WHERE ((hazard = '1' OR hazard LIKE '1.%') AND hazard <> '1.4S') OR hazard IN ('6.2', '7'))
      THEN 'a lot on it holds dangerous goods the forwarder does not build up (explosives but 1.4S, 6.2, 7)'
    WHEN NOT NEW.cargo_aircraft_only AND EXISTS (SELECT 1 FROM items WHERE (item->>'cargo_aircraft_only')::boolean)
      THEN 'a lot on it holds dangerous goods for cargo aircraft only, and the completion does not state a cargo aircraft'
    WHEN EXISTS (SELECT 1 FROM hazards a JOIN hazards b ON (a.lot_id, a.n) <> (b.lot_id, b.n)
        WHERE (a.hazard, b.hazard) IN (('3', '5.1'), ('4.2', '5.1'), ('4.3', '8')))
      THEN 'two hazards on it may not share a ULD (IATA DGR Table 9.3.A)'
    END INTO why;
  IF why IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is not completed: %', NEW.tenant_id, NEW.execution_id, why
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_dangerous_goods';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER build_up_completion_dangerous_goods BEFORE INSERT ON cargo_phy.build_up_completion
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_build_up_dangerous_goods();
