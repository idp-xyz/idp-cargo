-- IDP-Cargo SEA (V2.172) / PostgreSQL 16. Run only as the migrator role, never at service start. Where a person signed
-- verified gross mass assertions, for a personal data request (验收标准_阶段10_收尾余项.md 二 1): by the signatory's name,
-- compared in lower case with its blanks collapsed, as every context compares names (kernel.NormalizeName). The
-- application cannot select a signatory's name; this function answers only where the names are, and logs each of them
-- as a read for the person's own request, in the same transaction, as the reads of a name do.
CREATE FUNCTION cargo_sea.find_vgm_signatories(names text[], actor text) RETURNS TABLE (found_visit text, found_version integer)
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, cargo_sea AS $fn$
DECLARE
  tenant text := current_setting('app.tenant_id', true);
BEGIN
  IF tenant IS NULL OR btrim(tenant) = '' OR actor IS NULL OR length(btrim(actor)) = 0 OR names IS NULL OR cardinality(names) NOT BETWEEN 1 AND 20 THEN
    RAISE EXCEPTION 'cargo_sea: signatories are found by 1 to 20 names, for a person''s own request, by an actor'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'vgm_signatory_search';
  END IF;
  RETURN QUERY
    WITH hit AS (
      SELECT s.visit_id AS v, s.version AS n FROM cargo_sea.vgm_signatory s
        WHERE s.tenant_id = tenant AND lower(regexp_replace(btrim(s.name), '\s+', ' ', 'g')) = ANY (names)
        ORDER BY s.visit_id, s.version LIMIT 500
    ), logged AS (
      INSERT INTO cargo_sea.vgm_signatory_access (tenant_id, visit_id, version, actor_id, purpose)
        SELECT tenant, hit.v, hit.n, actor, 'DATA_SUBJECT_REQUEST' FROM hit
        RETURNING visit_id, version
    )
    SELECT logged.visit_id, logged.version FROM logged ORDER BY 1, 2;
END $fn$;
REVOKE ALL ON FUNCTION cargo_sea.find_vgm_signatories(text[], text) FROM PUBLIC;
