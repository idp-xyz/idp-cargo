-- IDP-Cargo DOC (V2.160) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The three-year purge of a dispatch's contacts (验收标准_阶段8_费用余下与后台作业.md 八; the owner's thirty-ninth decision
-- 8): three years after DOC entered a dispatch, its contact rows (the persons' keys, roles and consents) are deleted, all
-- together, and a purge record says how many and when. The dispatch itself, its outcomes and its copy's digest stay.
--   * the purge record is stamped and counted by the database, of a dispatch entered three years ago or more on the
--     database's clock, and kept as written;
--   * a contact row is deleted only by the transaction that wrote its dispatch's purge record, and at commit none of the
--     dispatch's contacts is left;
--   * a contact row is never updated (as before), and once a dispatch is purged no contact or outcome is added to it.
-- The tables of 000001 to 000008 are not changed; the immutability trigger of dispatch_contact is replaced.

CREATE TABLE cargo_doc.dispatch_contacts_purge (
 tenant_id text NOT NULL,
 dispatch_id text NOT NULL,
 contacts integer NOT NULL CHECK (contacts >= 0),
 purged_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, dispatch_id),
 FOREIGN KEY (tenant_id, dispatch_id) REFERENCES cargo_doc.document_dispatch (tenant_id, dispatch_id)
);

CREATE FUNCTION cargo_doc.stamp_dispatch_contacts_purge() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_doc.document_dispatch x WHERE x.tenant_id = NEW.tenant_id AND x.dispatch_id = NEW.dispatch_id
       AND x.entered_at < now() - interval '3 years') THEN
    RAISE EXCEPTION 'cargo_doc: dispatch %/% was not entered three years ago', NEW.tenant_id, NEW.dispatch_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dispatch_contacts_purge_due';
  END IF;
  NEW.purged_at := now();
  NEW.contacts := (SELECT count(*) FROM cargo_doc.dispatch_contact c WHERE c.tenant_id = NEW.tenant_id AND c.dispatch_id = NEW.dispatch_id);
  RETURN NEW;
END $fn$;
CREATE TRIGGER dispatch_contacts_purge_stamped BEFORE INSERT ON cargo_doc.dispatch_contacts_purge
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.stamp_dispatch_contacts_purge();
CREATE TRIGGER dispatch_contacts_purge_immutable BEFORE UPDATE OR DELETE ON cargo_doc.dispatch_contacts_purge
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.reject_row_change();

CREATE FUNCTION cargo_doc.check_dispatch_contacts_purged() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF EXISTS (SELECT 1 FROM cargo_doc.dispatch_contact c WHERE c.tenant_id = NEW.tenant_id AND c.dispatch_id = NEW.dispatch_id) THEN
    RAISE EXCEPTION 'cargo_doc: the contacts of dispatch %/% are purged all together', NEW.tenant_id, NEW.dispatch_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dispatch_contacts_purged';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER dispatch_contacts_purged AFTER INSERT ON cargo_doc.dispatch_contacts_purge
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_doc.check_dispatch_contacts_purged();

CREATE FUNCTION cargo_doc.dispatch_contact_purge_only() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_OP = 'UPDATE' OR NOT EXISTS (SELECT 1 FROM cargo_doc.dispatch_contacts_purge p WHERE p.tenant_id = OLD.tenant_id
       AND p.dispatch_id = OLD.dispatch_id AND p.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_doc: a contact of dispatch %/% is only deleted by its purge', OLD.tenant_id, OLD.dispatch_id
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN OLD;
END $fn$;
DROP TRIGGER dispatch_contact_immutable ON cargo_doc.dispatch_contact;
CREATE TRIGGER dispatch_contact_purge_only BEFORE UPDATE OR DELETE ON cargo_doc.dispatch_contact
  FOR EACH ROW EXECUTE FUNCTION cargo_doc.dispatch_contact_purge_only();

-- nothing is added to a dispatch once purged: no contact, no outcome (the review's L4)
CREATE FUNCTION cargo_doc.refuse_after_purge() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF EXISTS (SELECT 1 FROM cargo_doc.dispatch_contacts_purge p WHERE p.tenant_id = NEW.tenant_id AND p.dispatch_id = NEW.dispatch_id) THEN
    RAISE EXCEPTION 'cargo_doc: dispatch %/% was purged: nothing is added to it', NEW.tenant_id, NEW.dispatch_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dispatch_purged_kept';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER dispatch_contact_after_purge BEFORE INSERT ON cargo_doc.dispatch_contact FOR EACH ROW EXECUTE FUNCTION cargo_doc.refuse_after_purge();
CREATE TRIGGER dispatch_outcome_after_purge BEFORE INSERT ON cargo_doc.dispatch_outcome FOR EACH ROW EXECUTE FUNCTION cargo_doc.refuse_after_purge();

-- the purge reads the dispatches by when DOC entered them (the review's L5)
CREATE INDEX document_dispatch_by_entry ON cargo_doc.document_dispatch (tenant_id, entered_at);

ALTER TABLE cargo_doc.dispatch_contacts_purge ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_doc.dispatch_contacts_purge FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_doc.dispatch_contacts_purge USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
