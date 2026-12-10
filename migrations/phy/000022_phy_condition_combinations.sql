-- IDP-Cargo PHY, stage 5's closing (V2.138) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- 验收标准_阶段5收尾_状况组合.md 二; the owner's seventeenth decision D and twentieth decision (2026-12-10):
--   * a condition is GOOD or a combination of DAMAGED, OPENED and WET, written in that order joined by '+'; receipt lines
--     and transfers take combinations (the single conditions recorded before are combinations of one anomaly: no row
--     changes);
--   * a lot holds its packs by combination: its receipt lines, less its transfers out (the good packs from GOOD, the
--     others from their combination), moved by its condition changes in effect (cargo_phy.lot_condition_packs); no
--     combination goes below zero (checked at commit when a change or a transfer is written);
--   * a change of condition (cargo_phy.lot_condition_change) names its packs, two different combinations, where they were
--     found and its evidence; one that takes an anomaly away is in effect once another person confirmed it; one in effect
--     that adds an anomaly takes one claim decision (CLAIM with the claim's reference, or NO_CLAIM with the reason).
-- 000001 through 000021 are unchanged.

-- Before anything: a transfer written before V2.138 named one condition for all the packs it moved that were not good
-- (DAMAGED when none was given), whatever the lot held. Counted by combination, such a lot could hold fewer than no packs
-- of one. No row is changed to guess the true combination: the migration stops, naming the lots, for a person to decide
-- (the V2.138 review, H1). The guard reads bound to each tenant in turn, the two tables not forced for their owner while
-- their tenants are listed, so that a migrator that does not bypass row-level security sees every row (the re-check, N1;
-- as 000021); the ALTER TABLEs lock both tables until the migration commits, so nothing is written after the guard (N2).
ALTER TABLE cargo_phy.receipt_line NO FORCE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.lot_transfer NO FORCE ROW LEVEL SECURITY;
DO $guard$
DECLARE
  t text;
  bound text := current_setting('app.tenant_id', true);
  found text;
  short text := '';
BEGIN
  FOR t IN SELECT DISTINCT tenant_id FROM cargo_phy.receipt_line ORDER BY 1 LOOP
    PERFORM set_config('app.tenant_id', t, true);
    SELECT string_agg(DISTINCT s.tenant_id || '/' || s.lot_id || ' ' || s.c || ' ' || s.n, '; ') INTO found
    FROM (SELECT tenant_id, lot_id, c, sum(n) AS n FROM (
            SELECT l.tenant_id, l.lot_id, l.condition AS c, l.packs AS n FROM cargo_phy.receipt_line l WHERE l.tenant_id = t
            UNION ALL SELECT x.tenant_id, x.lot_id, 'GOOD', -(x.packs - x.damaged_packs) FROM cargo_phy.lot_transfer x WHERE x.tenant_id = t
            UNION ALL SELECT x.tenant_id, x.lot_id, x.damaged_condition, -x.damaged_packs FROM cargo_phy.lot_transfer x
              WHERE x.tenant_id = t AND x.damaged_packs > 0) u
          GROUP BY tenant_id, lot_id, c HAVING sum(n) < 0) s;
    IF found IS NOT NULL THEN
      short := short || CASE WHEN short = '' THEN '' ELSE '; ' END || found;
    END IF;
  END LOOP;
  PERFORM set_config('app.tenant_id', coalesce(bound, ''), true);
  IF short <> '' THEN
    RAISE EXCEPTION 'cargo_phy: lots whose transfers moved packs in a condition they did not hold, to be decided before 000022: %', short
      USING ERRCODE = 'check_violation';
  END IF;
END $guard$;
ALTER TABLE cargo_phy.receipt_line FORCE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.lot_transfer FORCE ROW LEVEL SECURITY;

CREATE FUNCTION cargo_phy.condition_valid(c text) RETURNS boolean LANGUAGE sql IMMUTABLE AS $fn$
  SELECT c IN ('GOOD','DAMAGED','OPENED','WET','DAMAGED+OPENED','DAMAGED+WET','OPENED+WET','DAMAGED+OPENED+WET')
$fn$;
-- whether a change from p_from to p_to takes any anomaly of p_from away
CREATE FUNCTION cargo_phy.condition_removes(p_from text, p_to text) RETURNS boolean LANGUAGE sql IMMUTABLE AS $fn$
  SELECT EXISTS (SELECT 1 FROM unnest(string_to_array(p_from, '+')) a WHERE a <> 'GOOD' AND NOT a = ANY (string_to_array(p_to, '+')))
$fn$;

ALTER TABLE cargo_phy.receipt_line DROP CONSTRAINT receipt_line_condition_check,
  ADD CONSTRAINT receipt_line_condition_check CHECK (cargo_phy.condition_valid(condition));
ALTER TABLE cargo_phy.lot_transfer DROP CONSTRAINT lot_transfer_damaged_condition_check,
  ADD CONSTRAINT lot_transfer_damaged_condition_check CHECK (cargo_phy.condition_valid(damaged_condition) AND damaged_condition <> 'GOOD');

CREATE TABLE cargo_phy.lot_condition_change (
 tenant_id text NOT NULL,
 lot_id text NOT NULL,
 change_no integer NOT NULL CHECK (change_no > 0),
 packs bigint NOT NULL CHECK (packs > 0),
 from_condition text NOT NULL CHECK (cargo_phy.condition_valid(from_condition)),
 to_condition text NOT NULL CHECK (cargo_phy.condition_valid(to_condition)),
 needs_review boolean GENERATED ALWAYS AS (cargo_phy.condition_removes(from_condition, to_condition)) STORED,
 found_at text NOT NULL CHECK (length(btrim(found_at)) BETWEEN 1 AND 200),
 evidence_source text NOT NULL CHECK (length(btrim(evidence_source)) BETWEEN 1 AND 64),
 evidence_reference text NOT NULL CHECK (length(btrim(evidence_reference)) BETWEEN 1 AND 128),
 evidence_sha256 char(64) CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 evidence_occurred_at timestamptz NOT NULL,
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) BETWEEN 1 AND 128),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 reviewed_by text CHECK (length(btrim(reviewed_by)) BETWEEN 1 AND 128),
 reviewed_at timestamptz,
 review_entered_at timestamptz,
 rejected boolean,
 review_note text CHECK (length(btrim(review_note)) BETWEEN 1 AND 500),
 claim_decision text CHECK (claim_decision IN ('CLAIM','NO_CLAIM')),
 claim_reference text CHECK (length(btrim(claim_reference)) BETWEEN 1 AND 128),
 claim_note text CHECK (length(btrim(claim_note)) BETWEEN 1 AND 500),
 claim_by text CHECK (length(btrim(claim_by)) BETWEEN 1 AND 128),
 claim_at timestamptz,
 claim_entered_at timestamptz,
 PRIMARY KEY (tenant_id, lot_id, change_no),
 FOREIGN KEY (tenant_id, lot_id) REFERENCES cargo_phy.cargo_lot (tenant_id, lot_id),
 CONSTRAINT lot_condition_change_conditions CHECK (from_condition <> to_condition),
 CONSTRAINT lot_condition_change_evidence_time CHECK (evidence_occurred_at <= recorded_at),
 -- a review: of a change that needs one, by another person, not before it; a rejection says why
 CONSTRAINT lot_condition_change_review CHECK ((reviewed_at IS NULL) = (reviewed_by IS NULL) AND (reviewed_at IS NULL) = (review_entered_at IS NULL)
   AND (reviewed_at IS NULL) = (rejected IS NULL) AND (reviewed_at IS NULL OR (needs_review AND reviewed_at >= recorded_at))
   AND (rejected IS NOT TRUE OR review_note IS NOT NULL) AND (review_note IS NULL OR reviewed_at IS NOT NULL)),
 CONSTRAINT lot_condition_change_reviewer CHECK (btrim(reviewed_by) IS DISTINCT FROM btrim(recorded_by)),
 -- a claim decision: on a change in effect that adds an anomaly; CLAIM with its reference, NO_CLAIM with the reason
 CONSTRAINT lot_condition_change_claim CHECK ((claim_at IS NULL) = (claim_decision IS NULL) AND (claim_at IS NULL) = (claim_by IS NULL)
   AND (claim_at IS NULL) = (claim_entered_at IS NULL)
   AND (claim_decision IS NULL OR (cargo_phy.condition_removes(to_condition, from_condition)
     AND (NOT needs_review OR rejected IS FALSE) AND claim_at >= recorded_at AND (NOT needs_review OR claim_at >= reviewed_at)))
   AND (claim_decision IS DISTINCT FROM 'CLAIM' OR claim_reference IS NOT NULL)
   AND (claim_decision IS DISTINCT FROM 'NO_CLAIM' OR (claim_reference IS NULL AND claim_note IS NOT NULL))
   AND (claim_decision IS NOT NULL OR (claim_reference IS NULL AND claim_note IS NULL)))
);
ALTER TABLE cargo_phy.lot_condition_change ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_phy.lot_condition_change FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_phy.lot_condition_change USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));

-- the changes waiting for a review or a claim decision, which the to-do list reads
CREATE INDEX lot_condition_change_to_settle ON cargo_phy.lot_condition_change (tenant_id, recorded_at) WHERE claim_at IS NULL
  AND (reviewed_at IS NULL OR (rejected IS FALSE AND cargo_phy.condition_removes(to_condition, from_condition)));

-- The packs a lot holds by combination (only those it has packs of, or below zero).
CREATE FUNCTION cargo_phy.lot_condition_packs(p_tenant text, p_lot text) RETURNS TABLE (condition text, packs bigint) LANGUAGE sql STABLE AS $fn$
  SELECT c, sum(n)::bigint FROM (
    SELECT l.condition AS c, l.packs AS n FROM cargo_phy.receipt_line l WHERE l.tenant_id = p_tenant AND l.lot_id = p_lot
    UNION ALL SELECT 'GOOD', -(x.packs - x.damaged_packs) FROM cargo_phy.lot_transfer x WHERE x.tenant_id = p_tenant AND x.lot_id = p_lot
    UNION ALL SELECT x.damaged_condition, -x.damaged_packs FROM cargo_phy.lot_transfer x WHERE x.tenant_id = p_tenant AND x.lot_id = p_lot
      AND x.damaged_packs > 0
    UNION ALL SELECT ch.from_condition, -ch.packs FROM cargo_phy.lot_condition_change ch WHERE ch.tenant_id = p_tenant AND ch.lot_id = p_lot
      AND (NOT ch.needs_review OR ch.rejected IS FALSE)
    UNION ALL SELECT ch.to_condition, ch.packs FROM cargo_phy.lot_condition_change ch WHERE ch.tenant_id = p_tenant AND ch.lot_id = p_lot
      AND (NOT ch.needs_review OR ch.rejected IS FALSE)) s
  GROUP BY c HAVING sum(n) <> 0
$fn$;

-- A change is recorded on a lot that is not closed (locked first), numbered in order, with no review or claim yet.
CREATE FUNCTION cargo_phy.lot_condition_change_rules() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  s cargo_phy.cargo_lot;
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'cargo_phy: % rows are never deleted', TG_TABLE_NAME USING ERRCODE = 'restrict_violation';
  END IF;
  SELECT * INTO s FROM cargo_phy.cargo_lot WHERE tenant_id = NEW.tenant_id AND lot_id = NEW.lot_id FOR NO KEY UPDATE;
  IF TG_OP = 'INSERT' THEN
    IF s.lot_id IS NULL OR s.state = 'CLOSED' THEN
      RAISE EXCEPTION 'cargo_phy: cargo lot %/% takes no change of condition (closed)', NEW.tenant_id, NEW.lot_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'lot_condition_change_open_lot';
    END IF;
    IF NEW.change_no IS DISTINCT FROM (SELECT coalesce(max(x.change_no), 0) + 1 FROM cargo_phy.lot_condition_change x
         WHERE x.tenant_id = NEW.tenant_id AND x.lot_id = NEW.lot_id) OR NEW.reviewed_at IS NOT NULL OR NEW.claim_at IS NOT NULL THEN
      RAISE EXCEPTION 'cargo_phy: changes of condition of cargo lot %/% are numbered in order and recorded before their review or claim',
        NEW.tenant_id, NEW.lot_id USING ERRCODE = 'check_violation', CONSTRAINT = 'lot_condition_change_order';
    END IF;
    RETURN NEW;
  END IF;
  -- an update writes the review, once, or the claim decision, once; nothing else changes
  IF (NEW.tenant_id, NEW.lot_id, NEW.change_no, NEW.packs, NEW.from_condition, NEW.to_condition, NEW.found_at, NEW.evidence_source,
       NEW.evidence_reference, NEW.evidence_sha256, NEW.evidence_occurred_at, NEW.recorded_by, NEW.recorded_at, NEW.entered_at)
     IS DISTINCT FROM (OLD.tenant_id, OLD.lot_id, OLD.change_no, OLD.packs, OLD.from_condition, OLD.to_condition, OLD.found_at, OLD.evidence_source,
       OLD.evidence_reference, OLD.evidence_sha256, OLD.evidence_occurred_at, OLD.recorded_by, OLD.recorded_at, OLD.entered_at)
     OR (OLD.reviewed_at IS NOT NULL AND (NEW.reviewed_by, NEW.reviewed_at, NEW.review_entered_at, NEW.rejected, NEW.review_note)
       IS DISTINCT FROM (OLD.reviewed_by, OLD.reviewed_at, OLD.review_entered_at, OLD.rejected, OLD.review_note))
     OR (OLD.claim_at IS NOT NULL AND (NEW.claim_decision, NEW.claim_reference, NEW.claim_note, NEW.claim_by, NEW.claim_at, NEW.claim_entered_at)
       IS DISTINCT FROM (OLD.claim_decision, OLD.claim_reference, OLD.claim_note, OLD.claim_by, OLD.claim_at, OLD.claim_entered_at)) THEN
    RAISE EXCEPTION 'cargo_phy: change of condition %/%/% takes its review once and its claim decision once; nothing else of it changes',
      OLD.tenant_id, OLD.lot_id, OLD.change_no USING ERRCODE = 'restrict_violation', CONSTRAINT = 'lot_condition_change_settled_once';
  END IF;
  IF NEW.reviewed_at IS NOT NULL AND OLD.reviewed_at IS NULL AND NOT NEW.rejected AND s.state = 'CLOSED' THEN
    RAISE EXCEPTION 'cargo_phy: cargo lot %/% is closed; change of condition % is not confirmed', NEW.tenant_id, NEW.lot_id, NEW.change_no
      USING ERRCODE = 'check_violation', CONSTRAINT = 'lot_condition_change_open_lot';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER lot_condition_change_rules BEFORE INSERT OR UPDATE OR DELETE ON cargo_phy.lot_condition_change
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.lot_condition_change_rules();

-- At commit, a lot whose changes or transfers were written holds no combination below zero. A lot that holds fewer than
-- no packs at all breaks its conservation, which 000019's rules name (lot_transfer_conservation); this check names a
-- combination short while the lot's packs are whole.
CREATE FUNCTION cargo_phy.check_lot_condition_packs() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  bad record;
BEGIN
  IF cargo_phy.lot_held_packs(NEW.tenant_id, NEW.lot_id) < 0 THEN
    RETURN NULL;
  END IF;
  SELECT * INTO bad FROM cargo_phy.lot_condition_packs(NEW.tenant_id, NEW.lot_id) p WHERE p.packs < 0 LIMIT 1;
  IF FOUND THEN
    RAISE EXCEPTION 'cargo_phy: cargo lot %/% would hold % packs %', NEW.tenant_id, NEW.lot_id, bad.packs, bad.condition
      USING ERRCODE = 'check_violation', CONSTRAINT = 'lot_condition_packs';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER lot_condition_change_packs AFTER INSERT OR UPDATE ON cargo_phy.lot_condition_change DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_lot_condition_packs();
CREATE CONSTRAINT TRIGGER lot_transfer_condition_packs AFTER INSERT ON cargo_phy.lot_transfer DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_lot_condition_packs();
