-- IDP-Cargo FIN V2.121 / PostgreSQL 16. Run only as the migrator role, never at service start. The settings' checks of a
-- change set run again for every entry (the owner's decision of 2026-12-02, after V2.120's review found the gap in PHY's
-- copy of this mechanism). 000017 checks a change set's entry numbering and its loosening flag once, when the change set
-- is inserted, deferred to the commit; SET CONSTRAINTS ... IMMEDIATE runs those checks at once, before the entries are
-- written, and an automatic approval is checked against the entries written so far. So the application role could
-- store a loosening as a tightening its proposer approved alone: the change set, its automatic approval, then the
-- entry. Added, as phy/000011 has them: every entry checks the numbering and the stored loosening flag again (deferred
-- to the commit, or at once if a SET CONSTRAINTS made it immediate; the last entry written sees them all), and an entry
-- is refused once its change set is approved (not deferrable). The refusals keep 000017's constraint names
-- (settings_change_entries, settings_change_loosening_flag) and add settings_entry_before_approval. FIN's commands
-- write a change set, its entries, then its approval, in one transaction: none of them is refused. No row changes;
-- 000017 is unchanged.

CREATE FUNCTION cargo_fin.check_settings_entry_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_fin.settings_change;
BEGIN
  SELECT * INTO c FROM cargo_fin.settings_change WHERE tenant_id = NEW.tenant_id AND change_id = NEW.change_id;
  IF (SELECT count(*) <> max(e.entry_no) FROM cargo_fin.settings_change_entry e WHERE e.tenant_id = NEW.tenant_id AND e.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_fin: settings change set %/% skips an entry number', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_entries';
  END IF;
  IF c.loosening IS DISTINCT FROM cargo_fin.settings_loosening(NEW.tenant_id, NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_fin: settings change set %/% is stored as %loosening, and its entries say otherwise', NEW.tenant_id, NEW.change_id,
      CASE WHEN c.loosening THEN '' ELSE 'not ' END USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_loosening_flag';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_entry_checks AFTER INSERT ON cargo_fin.settings_change_entry
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_settings_entry_at_commit();

CREATE FUNCTION cargo_fin.check_settings_entry_before_approval() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF EXISTS (SELECT 1 FROM cargo_fin.settings_approval a WHERE a.tenant_id = NEW.tenant_id AND a.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_fin: settings change set %/% is approved; its entries were written before', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_entry_before_approval';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_entry_before_approval BEFORE INSERT ON cargo_fin.settings_change_entry
  FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_settings_entry_before_approval();
