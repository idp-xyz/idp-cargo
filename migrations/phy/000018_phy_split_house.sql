-- IDP-Cargo PHY V2.127 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A house split within its consolidation (V2.127, stage 5; 验收标准_阶段5_打板与ULD.md 八.7a: cargo leaving its booking for
-- another booking of the same consolidation): in a CLOSED air consolidation that plans ULDs, the packs a refresh of a
-- house gave up (V2.126) stay in the consolidation as a shipment of their own, whose ATTACHED entry names the house's
-- ended entry; one shipment per refresh. This migration redefines check_live_entry_open of 000017 (nothing else
-- changes); 000001 through 000017 are otherwise unchanged.

ALTER TABLE cargo_phy.membership_entry ADD COLUMN split_from_shipment_id text, ADD COLUMN split_from_entry_no integer,
  ADD COLUMN refreshed_after_close boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT membership_entry_refreshed_after_close CHECK (NOT refreshed_after_close OR start_kind = 'REFRESHED'),
  ADD CONSTRAINT membership_entry_split CHECK ((split_from_shipment_id IS NULL) = (split_from_entry_no IS NULL)
    AND (split_from_entry_no IS NULL OR (start_kind = 'ATTACHED' AND split_from_shipment_id <> shipment_id))),
  ADD CONSTRAINT membership_entry_split_from FOREIGN KEY (tenant_id, split_from_shipment_id, stage, split_from_entry_no)
    REFERENCES cargo_phy.membership_entry (tenant_id, shipment_id, stage, entry_no);
CREATE UNIQUE INDEX membership_entry_one_split ON cargo_phy.membership_entry (tenant_id, split_from_shipment_id, stage, split_from_entry_no)
  WHERE split_from_entry_no IS NOT NULL;

-- 000017's, but that an entry of a CLOSED air consolidation that plans ULDs may be live as a shipment split from a house
-- of it, for exactly what the house's refresh there gave up: its packs, and its parts obligation by obligation; the
-- refresh made after the consolidation was last closed, the split dated not before it.
CREATE OR REPLACE FUNCTION cargo_phy.check_live_entry_open() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  e cargo_phy.membership_entry;
  prev cargo_phy.membership_entry;
  src cargo_phy.membership_entry;
  kept cargo_phy.membership_entry;
  parts_differ boolean;
  s text;
  k text;
BEGIN
  SELECT * INTO e FROM cargo_phy.membership_entry
    WHERE tenant_id = NEW.tenant_id AND shipment_id = NEW.shipment_id AND stage = NEW.stage AND entry_no = NEW.entry_no;
  IF e.ended_at IS NOT NULL THEN
    RETURN NULL;
  END IF;
  SELECT state, kind INTO s, k FROM cargo_phy.consolidation WHERE tenant_id = NEW.tenant_id AND consolidation_id = NEW.consolidation_id FOR SHARE;
  -- V2.127: an entry marked as written by a refresh while the consolidation was CLOSED is one: the consolidation is CLOSED
  -- at commit, read under its share lock (not a comparison of the application's stamps, which a close committed meanwhile
  -- may follow; the check of C1-C3)
  IF e.refreshed_after_close AND s IS DISTINCT FROM 'CLOSED' THEN
    RAISE EXCEPTION 'cargo_phy: entry %/%/% was not written by a refresh after % closed', e.tenant_id, e.shipment_id, e.entry_no, e.consolidation_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_after_close';
  END IF;
  IF s = 'OPEN' THEN
    RETURN NULL;
  END IF;
  -- V2.127: a shipment split from a house of a CLOSED air consolidation that plans ULDs, for exactly what the house's
  -- refresh there gave up (the entry it ended less its successor): the packs, and the parts obligation by obligation; the
  -- refresh made after the consolidation was last closed, the split not before it (验收标准 八.6b 1)
  IF s = 'CLOSED' AND e.start_kind = 'ATTACHED' AND e.split_from_entry_no IS NOT NULL THEN
    SELECT * INTO src FROM cargo_phy.membership_entry WHERE tenant_id = e.tenant_id AND shipment_id = e.split_from_shipment_id AND stage = e.stage
      AND entry_no = e.split_from_entry_no;
    SELECT * INTO kept FROM cargo_phy.membership_entry WHERE tenant_id = e.tenant_id AND shipment_id = e.split_from_shipment_id AND stage = e.stage
      AND entry_no = src.successor_no;
    WITH gave AS (SELECT p.obligation_id, p.obligation_version, p.order_id, sum(p.packs) - coalesce((SELECT sum(q.packs)
          FROM cargo_phy.membership_entry_part q WHERE q.tenant_id = kept.tenant_id AND q.shipment_id = kept.shipment_id AND q.stage = kept.stage
            AND q.entry_no = kept.entry_no AND q.obligation_id = p.obligation_id AND q.obligation_version = p.obligation_version
            AND q.order_id = p.order_id), 0) AS packs
        FROM cargo_phy.membership_entry_part p WHERE p.tenant_id = src.tenant_id AND p.shipment_id = src.shipment_id AND p.stage = src.stage
          AND p.entry_no = src.entry_no GROUP BY p.obligation_id, p.obligation_version, p.order_id),
      took AS (SELECT p.obligation_id, p.obligation_version, p.order_id, sum(p.packs) AS packs FROM cargo_phy.membership_entry_part p
        WHERE p.tenant_id = e.tenant_id AND p.shipment_id = e.shipment_id AND p.stage = e.stage AND p.entry_no = e.entry_no
        GROUP BY p.obligation_id, p.obligation_version, p.order_id)
    SELECT EXISTS ((SELECT * FROM gave WHERE packs > 0) EXCEPT (SELECT * FROM took))
        OR EXISTS ((SELECT * FROM took) EXCEPT (SELECT * FROM gave WHERE packs > 0)) INTO parts_differ;
    IF k IS DISTINCT FROM 'AIR_CONSOL' OR NOT cargo_phy.plans_ulds(e.tenant_id, e.consolidation_id)
       OR src.consolidation_id IS DISTINCT FROM e.consolidation_id OR src.end_kind IS DISTINCT FROM 'REFRESHED'
       OR kept.consolidation_id IS DISTINCT FROM e.consolidation_id OR e.packs <> src.packs - kept.packs OR parts_differ
       OR NOT kept.refreshed_after_close
       OR e.attached_at < kept.attached_at THEN
      RAISE EXCEPTION 'cargo_phy: shipment %/% joins the closed consolidation % only as the packs a refresh of a house there gave up', e.tenant_id,
        e.shipment_id, e.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_closed_split';
    END IF;
    RETURN NULL;
  END IF;
  IF s = 'CLOSED' AND e.start_kind = 'REFRESHED' THEN
    SELECT * INTO prev FROM cargo_phy.membership_entry
      WHERE tenant_id = e.tenant_id AND shipment_id = e.shipment_id AND stage = e.stage AND entry_no = e.predecessor_no;
    IF k IS DISTINCT FROM 'AIR_CONSOL' OR prev.consolidation_id IS DISTINCT FROM e.consolidation_id OR prev.end_kind IS DISTINCT FROM 'REFRESHED'
       OR prev.successor_no IS DISTINCT FROM e.entry_no OR (cargo_phy.packs_taken_back(e.tenant_id, e.consolidation_id, e.shipment_id) = 0
         AND NOT cargo_phy.plans_ulds(e.tenant_id, e.consolidation_id))
       OR cargo_phy.off_uld_weighing_open(e.tenant_id, e.consolidation_id, e.shipment_id)
       OR e.packs < cargo_phy.live_packs_of_house(e.tenant_id, e.consolidation_id, e.shipment_id)
       OR (e.packs > cargo_phy.live_packs_of_house(e.tenant_id, e.consolidation_id, e.shipment_id)
         AND NOT cargo_phy.plans_ulds(e.tenant_id, e.consolidation_id))
       OR e.packs >= prev.packs
       OR (cargo_phy.plans_ulds(e.tenant_id, e.consolidation_id) AND e.attached_at < coalesce((SELECT max(r.reversed_at) FROM cargo_phy.reversal_line r
         JOIN cargo_phy.load_line l ON l.tenant_id = r.tenant_id AND l.execution_id = r.execution_id AND l.line_no = r.line_no
         WHERE r.tenant_id = e.tenant_id AND l.consolidation_id = e.consolidation_id AND l.shipment_id = e.shipment_id), e.attached_at)) THEN
      RAISE EXCEPTION 'cargo_phy: house %/% is refreshed in the closed consolidation % only to the packs still loaded after packs were taken back from the carrier, or when it plans ULDs',
        e.tenant_id, e.shipment_id, e.consolidation_id USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_closed_refresh';
    END IF;
    RETURN NULL;
  END IF;
  RAISE EXCEPTION 'cargo_phy: house %/% cannot join consolidation % while it is %', NEW.tenant_id, NEW.shipment_id, NEW.consolidation_id, s
    USING ERRCODE = 'check_violation', CONSTRAINT = 'membership_entry_consolidation_open';
END $fn$;
