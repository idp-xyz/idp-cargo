-- IDP-Cargo FIN V2.131 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Costs by ULD and by loose cargo (验收标准_阶段5_打板与ULD.md 八.8, 三 3):
--   pool_cost_version.loose: the version belongs to the loose cargo of an air consolidation, divided over what each house
--     has loaded in loose tenders; it names no load unit. false on every earlier row.
--   pool_cost_version.load_unit_no may now name an air consolidation's ULD (it named a sea container only, 000024).
--   An air consolidation's line apportioned once keeps its scope (the whole consolidation, its ULD or the loose cargo):
--     a ULD's cost is not moved elsewhere to close the pool (八.8 3).
--   A share says whether its house is in the scope (in_unit) exactly when its line's version names a unit or the loose
--     cargo.
--   pool_cost_version.credit_voucher: the carrier's credit note a release or a lowering names; an air pool's line of a ULD
--     or of the loose cargo released, or lowered, after its apportionment names one (八.8a 4, 八.10a 3). NULL on every
--     earlier row.
--   A line costing nothing (credited by the carrier) may be apportioned with no share, attribution or amount to allocate
--     (八.8a 2): pool_line_shares_check redefined from its latest definition (000016).
-- Two columns (no row is rewritten), three of 000024's functions redefined from their only definition (000024) and one of
-- 000016's from its latest; 000001 to 000027 are unchanged otherwise.

ALTER TABLE cargo_fin.pool_cost_version ADD COLUMN loose boolean NOT NULL DEFAULT false,
  ADD COLUMN credit_voucher text CHECK (length(btrim(credit_voucher)) BETWEEN 1 AND 500),
  ADD CONSTRAINT pool_cost_version_loose CHECK (NOT loose OR load_unit_no IS NULL);

-- A version names a container in a sea LCL pool or a ULD in an air pool, and the loose cargo in an air pool only; not on a
-- line whose default method is CONTAINER_COUNT or TEU. An air pool's line apportioned once keeps its scope.
CREATE OR REPLACE FUNCTION cargo_fin.check_cost_version_unit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  pool_mode text;
  prev cargo_fin.pool_cost_version;
BEGIN
  SELECT p.mode INTO pool_mode FROM cargo_fin.consol_cost_pool p WHERE p.tenant_id = NEW.tenant_id AND p.pool_id = NEW.pool_id;
  IF NEW.loose AND pool_mode IS DISTINCT FROM 'AIR' THEN
    RAISE EXCEPTION 'cargo_fin: version % of line % of pool %/% belongs to the loose cargo, and the pool is not an air pool', NEW.version_no, NEW.line_no,
      NEW.tenant_id, NEW.pool_id USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_cost_version_loose_air';
  END IF;
  IF (NEW.load_unit_no IS NOT NULL OR NEW.loose) AND EXISTS (SELECT 1 FROM cargo_fin.pool_cost_line l WHERE l.tenant_id = NEW.tenant_id
       AND l.pool_id = NEW.pool_id AND l.line_no = NEW.line_no AND l.method IN ('CONTAINER_COUNT','TEU')) THEN
    RAISE EXCEPTION 'cargo_fin: line % of pool %/% is divided by container count or TEU by default and cannot belong to one unit or the loose cargo', NEW.line_no,
      NEW.tenant_id, NEW.pool_id USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_cost_version_unit_method';
  END IF;
  IF pool_mode = 'AIR' AND NEW.version_no > 1 THEN
    SELECT * INTO prev FROM cargo_fin.pool_cost_version v WHERE v.tenant_id = NEW.tenant_id AND v.pool_id = NEW.pool_id AND v.line_no = NEW.line_no
      AND v.version_no = NEW.version_no - 1;
    IF (prev.load_unit_no IS DISTINCT FROM NEW.load_unit_no OR prev.loose <> NEW.loose) AND EXISTS (SELECT 1 FROM cargo_fin.pool_apportionment_line al
         WHERE al.tenant_id = NEW.tenant_id AND al.pool_id = NEW.pool_id AND al.line_no = NEW.line_no) THEN
      RAISE EXCEPTION 'cargo_fin: line % of pool %/% has been apportioned and keeps its scope', NEW.line_no, NEW.tenant_id, NEW.pool_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_cost_version_scope_kept';
    END IF;
    -- 八.8a 4, 八.10a 3: released, or lowered, once apportioned, a ULD's or the loose cargo's line names the carrier's credit note
    IF (NEW.status = 'RELEASED' OR NEW.currency <> prev.currency OR NEW.amount_minor < prev.amount_minor) AND NEW.credit_voucher IS NULL
       AND (NEW.load_unit_no IS NOT NULL OR NEW.loose) AND EXISTS (SELECT 1
         FROM cargo_fin.pool_apportionment_line al WHERE al.tenant_id = NEW.tenant_id AND al.pool_id = NEW.pool_id AND al.line_no = NEW.line_no) THEN
      RAISE EXCEPTION 'cargo_fin: line % of pool %/% is released or lowered after its apportionment without the carrier''s credit note', NEW.line_no, NEW.tenant_id,
        NEW.pool_id USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_cost_version_credit_voucher';
    END IF;
  END IF;
  RETURN NULL;
END $fn$;

-- An apportionment line of a version of one unit or of the loose cargo is not divided by CONTAINER_COUNT or TEU.
CREATE OR REPLACE FUNCTION cargo_fin.check_apportionment_line_unit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.method IN ('CONTAINER_COUNT','TEU') AND EXISTS (SELECT 1 FROM cargo_fin.pool_cost_version v WHERE v.tenant_id = NEW.tenant_id AND v.pool_id = NEW.pool_id
       AND v.line_no = NEW.line_no AND v.version_no = NEW.line_version AND (v.load_unit_no IS NOT NULL OR v.loose)) THEN
    RAISE EXCEPTION 'cargo_fin: line % of pool %/% apportionment % belongs to one unit or the loose cargo and is divided by %', NEW.line_no, NEW.tenant_id,
      NEW.pool_id, NEW.apportionment_no, NEW.method USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_apportionment_line_unit_method';
  END IF;
  RETURN NULL;
END $fn$;

CREATE OR REPLACE FUNCTION cargo_fin.check_share_in_unit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  unit_no integer;
  is_loose boolean;
BEGIN
  SELECT v.load_unit_no, v.loose INTO unit_no, is_loose FROM cargo_fin.pool_apportionment_line al JOIN cargo_fin.pool_cost_version v
      ON v.tenant_id = al.tenant_id AND v.pool_id = al.pool_id AND v.line_no = al.line_no AND v.version_no = al.line_version
    WHERE al.tenant_id = NEW.tenant_id AND al.pool_id = NEW.pool_id AND al.apportionment_no = NEW.apportionment_no AND al.line_no = NEW.line_no;
  IF (unit_no IS NULL AND NOT coalesce(is_loose, false)) <> (NEW.in_unit IS NULL) THEN
    RAISE EXCEPTION 'cargo_fin: share % of line % of pool %/% apportionment % says whether its house is in the scope exactly when the line belongs to a unit or the loose cargo',
      NEW.share_no, NEW.line_no, NEW.tenant_id, NEW.pool_id, NEW.apportionment_no USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_share_in_unit_of_line';
  END IF;
  RETURN NULL;
END $fn$;

-- 000016's pool_line_shares_check, every rule kept, and a line costing nothing with no share, attribution or amount to be
-- allocated once an earlier apportionment divided an amount of it (the carrier credited it all since, 八.8a 2): that
-- apportionment is replaced; a line that never cost anything still needs none.
CREATE OR REPLACE FUNCTION cargo_fin.pool_line_shares_check(t text, pool text, ano integer, line integer) RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
  al cargo_fin.pool_apportionment_line;
  v cargo_fin.pool_cost_version;
  att record;
  ok boolean;
BEGIN
  SELECT * INTO al FROM cargo_fin.pool_apportionment_line WHERE tenant_id = t AND pool_id = pool AND apportionment_no = ano AND line_no = line;
  SELECT * INTO v FROM cargo_fin.pool_cost_version
    WHERE tenant_id = t AND pool_id = pool AND line_no = al.line_no AND version_no = al.line_version;
  SELECT count(*) AS n, coalesce(sum(a.loss_minor + a.exception_minor), 0) AS taken, coalesce(sum(a.loss_local_minor + a.exception_local_minor), 0) AS taken_local
    INTO att FROM cargo_fin.pool_apportionment_attribution a
    WHERE a.tenant_id = t AND a.pool_id = pool AND a.apportionment_no = ano AND a.line_no = line;
  SELECT CASE WHEN al.method = 'RETAINED' THEN count(*) = 0 AND al.amount_minor IS NOT NULL AND al.to_allocate_minor = 0 AND al.to_allocate_local_minor = 0
        AND att.taken <= al.amount_minor AND att.taken_local <= al.local_minor
      ELSE count(*) = coalesce(max(s.share_no), 0)
        AND ((count(*) >= 1 AND count(*) FILTER (WHERE s.used) >= 1 AND al.to_allocate_minor = 0 AND al.to_allocate_local_minor = 0)
          OR (count(*) = 0 AND (al.to_allocate_minor > 0 OR att.n > 0))
          OR (count(*) = 0 AND att.n = 0 AND al.to_allocate_minor = 0 AND al.to_allocate_local_minor = 0
            AND coalesce(al.amount_minor, v.amount_minor) = 0 AND coalesce(al.local_minor, v.local_minor) = 0
            AND EXISTS (SELECT 1 FROM cargo_fin.pool_apportionment_line p JOIN cargo_fin.pool_cost_version pv ON pv.tenant_id = p.tenant_id
              AND pv.pool_id = p.pool_id AND pv.line_no = p.line_no AND pv.version_no = p.line_version
              WHERE p.tenant_id = t AND p.pool_id = pool AND p.line_no = line AND p.apportionment_no < ano
                AND coalesce(p.amount_minor, pv.amount_minor) <> 0)))
        AND coalesce(sum(s.amount_minor), 0) + att.taken + al.to_allocate_minor = coalesce(al.amount_minor, v.amount_minor)
        AND coalesce(sum(s.local_minor), 0) + att.taken_local + al.to_allocate_local_minor = coalesce(al.local_minor, v.local_minor) END
    INTO ok FROM cargo_fin.pool_apportionment_share s
    WHERE s.tenant_id = t AND s.pool_id = pool AND s.apportionment_no = ano AND s.line_no = line;
  IF ok IS DISTINCT FROM true THEN
    RAISE EXCEPTION 'cargo_fin: shares, losses, exception costs and the amount to be allocated of pool %/% apportionment % line % do not conserve its amount, or none takes part',
      t, pool, ano, line USING ERRCODE = 'check_violation', CONSTRAINT = 'pool_apportionment_conserves';
  END IF;
END $fn$;
