-- IDP-Cargo PHY (V2.197) / PostgreSQL 16. Run only as the migrator role, never at service start. Batteries on a ULD
-- (验收标准_阶段12_试点准备.md): lithium ion (UN3480), lithium metal (UN3090) and sodium ion (UN3551) batteries shipped by
-- themselves may not share a ULD with 2.1, 3, 4.1 or 5.1, primary or subsidiary, and fly on cargo aircraft only whatever
-- the lot's record says (ICAO Technical Instructions 2025-2026, 7;2.2.1.2 and Table 7-1; 49 CFR 175.78; IATA's battery
-- guidance for UN3551). Their class, 9, did not tell them apart, so 000027's check let them through. The check is replaced
-- whole; its trigger stays, and a ULD completed before is left as it is.
CREATE OR REPLACE FUNCTION cargo_phy.check_build_up_dangerous_goods() RETURNS trigger LANGUAGE plpgsql AS $fn$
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
    WHEN NOT NEW.cargo_aircraft_only AND EXISTS (SELECT 1 FROM items WHERE (item->>'cargo_aircraft_only')::boolean
        OR item->>'un_number' IN ('UN3090', 'UN3480', 'UN3551'))
      THEN 'a lot on it holds dangerous goods for cargo aircraft only, and the completion does not state a cargo aircraft'
    WHEN EXISTS (SELECT 1 FROM hazards a JOIN hazards b ON (a.lot_id, a.n) <> (b.lot_id, b.n)
        WHERE (a.hazard, b.hazard) IN (('3', '5.1'), ('4.2', '5.1'), ('4.3', '8')))
      THEN 'two hazards on it may not share a ULD (IATA DGR Table 9.3.A)'
    WHEN EXISTS (SELECT 1 FROM items a JOIN hazards b ON (a.lot_id, a.n) <> (b.lot_id, b.n)
        WHERE a.item->>'un_number' IN ('UN3090', 'UN3480', 'UN3551') AND b.hazard IN ('2.1', '3', '4.1', '5.1'))
      THEN 'batteries shipped alone and a hazard that may not share a ULD with them are on it (IATA DGR Table 9.3.A)'
    END INTO why;
  IF why IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_phy: build-up %/% is not completed: %', NEW.tenant_id, NEW.execution_id, why
      USING ERRCODE = 'check_violation', CONSTRAINT = 'build_up_dangerous_goods';
  END IF;
  RETURN NEW;
END $fn$;
