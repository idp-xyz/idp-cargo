-- IDP-Cargo ORG (V2.160) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- The three-year purge of the transfer register's contact keys (验收标准_阶段8_费用余下与后台作业.md 八; the owner's
-- thirty-ninth decision 8): a reservation ORG entered three years ago or more is deleted, in batches under its year's
-- register lock, and each batch leaves a purge record of its year: how many keys, when. The dispatches' markers and
-- outcomes stay; they hold no personal data.
--   * the purge record is numbered from 1 within its year, stamped on the database's clock and kept as written; at
--     commit it was written by the transaction that moved its year's register on;
--   * a reservation is deleted only if ORG entered it three years ago or more, by a transaction that wrote a purge
--     record of its year; otherwise it is only released, once (as before).
-- The tables of 000001 to 000014 are not changed; contact_transfer_release_only() is replaced.

CREATE TABLE cargo_org.contact_transfer_purge (
  tenant_id text NOT NULL,
  year integer NOT NULL,
  purge_no integer NOT NULL CHECK (purge_no > 0),
  keys integer NOT NULL CHECK (keys > 0),
  purged_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id, year, purge_no),
  FOREIGN KEY (tenant_id, year) REFERENCES cargo_org.contact_transfer_register (tenant_id, year)
);

CREATE FUNCTION cargo_org.stamp_transfer_purge() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.purge_no <> coalesce((SELECT max(p.purge_no) FROM cargo_org.contact_transfer_purge p WHERE p.tenant_id = NEW.tenant_id
       AND p.year = NEW.year), 0) + 1 THEN
    RAISE EXCEPTION 'cargo_org: purge % of %/% follows the last', NEW.purge_no, NEW.tenant_id, NEW.year
      USING ERRCODE = 'check_violation', CONSTRAINT = 'contact_transfer_purge_next';
  END IF;
  NEW.purged_at := now();
  RETURN NEW;
END $fn$;
CREATE TRIGGER contact_transfer_purge_stamped BEFORE INSERT ON cargo_org.contact_transfer_purge
  FOR EACH ROW EXECUTE FUNCTION cargo_org.stamp_transfer_purge();
CREATE TRIGGER contact_transfer_purge_immutable BEFORE UPDATE OR DELETE ON cargo_org.contact_transfer_purge
  FOR EACH ROW EXECUTE FUNCTION cargo_org.contact_transfer_immutable();

CREATE FUNCTION cargo_org.check_transfer_purge_under_lock() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_org.contact_transfer_register r WHERE r.tenant_id = NEW.tenant_id AND r.year = NEW.year
       AND r.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_org: purge % of %/% is written under its register''s lock', NEW.purge_no, NEW.tenant_id, NEW.year
      USING ERRCODE = 'check_violation', CONSTRAINT = 'contact_transfer_purge_under_lock';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER contact_transfer_purge_under_lock AFTER INSERT ON cargo_org.contact_transfer_purge
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_org.check_transfer_purge_under_lock();

CREATE OR REPLACE FUNCTION cargo_org.contact_transfer_release_only() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  releases text[] := ARRAY['released_by','released_at','release_entered_at'];
BEGIN
  IF TG_OP = 'DELETE' THEN
    IF OLD.entered_at < now() - interval '3 years' AND EXISTS (SELECT 1 FROM cargo_org.contact_transfer_purge p WHERE p.tenant_id = OLD.tenant_id
         AND p.year = OLD.year AND p.xmin = pg_current_xact_id()::xid) THEN
      RETURN OLD;
    END IF;
    RAISE EXCEPTION 'cargo_org: contact transfer reservation %/%/% is deleted only by its year''s purge, three years after ORG entered it',
      OLD.tenant_id, OLD.dispatch_id, OLD.contact_key USING ERRCODE = 'restrict_violation';
  END IF;
  IF OLD.released_at IS NOT NULL OR NEW.released_at IS NULL OR to_jsonb(OLD) - releases IS DISTINCT FROM to_jsonb(NEW) - releases THEN
    RAISE EXCEPTION 'cargo_org: contact transfer reservation %/%/% can only be released, once', OLD.tenant_id, OLD.dispatch_id, OLD.contact_key
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NEW;
END $fn$;

-- the purge reads the reservations by when ORG entered them (the review's L5)
CREATE INDEX contact_transfer_reservation_by_entry ON cargo_org.contact_transfer_reservation (tenant_id, entered_at);

ALTER TABLE cargo_org.contact_transfer_purge ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_org.contact_transfer_purge FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_org.contact_transfer_purge USING (tenant_id = current_setting('app.tenant_id',true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id',true));
