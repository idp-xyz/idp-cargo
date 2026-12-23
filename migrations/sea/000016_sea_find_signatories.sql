-- IDP-Cargo SEA (V2.172) / PostgreSQL 16. Run only as the migrator role, never at service start. Where a person signed
-- verified gross mass assertions, for a personal data request (验收标准_阶段10_收尾余项.md 二 1, 五之一 修正三): by the
-- signatory's name, compared as every context compares names (kernel.NormalizedNameSQL: full-width letters and the
-- ideographic and no-break spaces folded, lower case, blanks collapsed).
-- The application cannot select a signatory's name. A search is two steps, as a read of a name is (000009): the first
-- logs each signature found as a read for the person's own request, under one search id, in its own transaction; the
-- second answers the signatures of a search only from entries another transaction committed, so a search rolled back
-- answers nothing and one answered is logged. At most 1001 entries a search (the caller lists 1000 and says the rest
-- was cut). A search that finds nothing leaves no entry here; the platform's request records every search.
ALTER TABLE cargo_sea.vgm_signatory_access ADD COLUMN search_id uuid; -- null on the reads of a name
CREATE INDEX vgm_signatory_access_by_search ON cargo_sea.vgm_signatory_access (tenant_id, search_id) WHERE search_id IS NOT NULL;

CREATE FUNCTION cargo_sea.log_vgm_signatory_search(names text[], actor text) RETURNS uuid
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, cargo_sea AS $fn$
DECLARE
  tenant text := current_setting('app.tenant_id', true);
  search uuid := gen_random_uuid();
BEGIN
  IF tenant IS NULL OR btrim(tenant) = '' OR actor IS NULL OR length(btrim(actor)) = 0 OR names IS NULL OR cardinality(names) NOT BETWEEN 1 AND 20 THEN
    RAISE EXCEPTION 'cargo_sea: signatories are found by 1 to 20 names, for a person''s own request, by an actor'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_signatory_search';
  END IF;
  INSERT INTO cargo_sea.vgm_signatory_access (tenant_id, visit_id, version, actor_id, purpose, search_id)
    SELECT tenant, s.visit_id, s.version, actor, 'DATA_SUBJECT_REQUEST', search FROM cargo_sea.vgm_signatory s
      WHERE s.tenant_id = tenant
        AND lower(regexp_replace(regexp_replace(translate(s.name, '！＂＃＄％＆＇（）＊＋，－．／０１２３４５６７８９：；＜＝＞？＠ＡＢＣＤＥＦＧＨＩＪＫＬＭＮＯＰＱＲＳＴＵＶＷＸＹＺ［＼］＾＿｀ａｂｃｄｅｆｇｈｉｊｋｌｍｎｏｐｑｒｓｔｕｖｗｘｙｚ｛｜｝～　   ', '!"#$%&''()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\]^_`abcdefghijklmnopqrstuvwxyz{|}~    '), '\s+', ' ', 'g'), '^ | $', '', 'g')) = ANY (names)
      ORDER BY s.visit_id, s.version LIMIT 1001;
  RETURN search;
END $fn$;
REVOKE ALL ON FUNCTION cargo_sea.log_vgm_signatory_search(text[], text) FROM PUBLIC;

CREATE FUNCTION cargo_sea.found_vgm_signatories(search uuid) RETURNS TABLE (found_visit text, found_version integer)
  LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, cargo_sea AS $fn$
  SELECT a.visit_id, a.version FROM cargo_sea.vgm_signatory_access a
    WHERE a.tenant_id = current_setting('app.tenant_id', true) AND a.search_id = search
      AND a.written_xact IS NOT NULL AND a.written_xact <> pg_current_xact_id()
    ORDER BY 1, 2
$fn$;
REVOKE ALL ON FUNCTION cargo_sea.found_vgm_signatories(uuid) FROM PUBLIC;

-- The application no longer reads the log nor deletes from it but through these functions (the review's second recheck
-- of M1: with SELECT on the table, EXPLAIN ANALYZE counted the entries its own transaction wrote): the log of a
-- signature's reads, without the entries the caller's own transaction wrote, so that a search cannot be answered from
-- them and rolled back; and the purge of the entries three years old. The grants revoke SELECT and DELETE on the table.
CREATE FUNCTION cargo_sea.list_vgm_signatory_access(visit text, version integer)
  RETURNS TABLE (access_id uuid, actor_id text, purpose text, recorded_at timestamptz)
  LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, cargo_sea AS $fn$
  SELECT a.access_id, a.actor_id, a.purpose, a.recorded_at FROM cargo_sea.vgm_signatory_access a
    WHERE a.tenant_id = current_setting('app.tenant_id', true) AND a.visit_id = list_vgm_signatory_access.visit
      AND a.version = list_vgm_signatory_access.version
      AND (a.written_xact IS NULL OR a.written_xact IS DISTINCT FROM pg_current_xact_id_if_assigned())
    ORDER BY a.recorded_at DESC, a.access_id
$fn$;
REVOKE ALL ON FUNCTION cargo_sea.list_vgm_signatory_access(text, integer) FROM PUBLIC;

CREATE FUNCTION cargo_sea.purge_vgm_signatory_access(most integer) RETURNS integer
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, cargo_sea AS $fn$
DECLARE
  tenant text := current_setting('app.tenant_id', true);
  n integer;
BEGIN
  IF tenant IS NULL OR btrim(tenant) = '' OR most IS NULL OR most NOT BETWEEN 1 AND 500 THEN
    RAISE EXCEPTION 'cargo_sea: the reads of signatories are purged for a tenant, 1 to 500 at a time'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_signatory_access_purge';
  END IF;
  DELETE FROM cargo_sea.vgm_signatory_access WHERE tenant_id = tenant AND access_id IN (SELECT a.access_id FROM cargo_sea.vgm_signatory_access a
    WHERE a.tenant_id = tenant AND a.recorded_at < now() - interval '3 years' ORDER BY a.recorded_at LIMIT most);
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN n;
END $fn$;
REVOKE ALL ON FUNCTION cargo_sea.purge_vgm_signatory_access(integer) FROM PUBLIC;
