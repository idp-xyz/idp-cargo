-- IDP-Cargo PHY V2.120 / PostgreSQL 16. Run only as the migrator role, never at service start. PHY's settings (stage 5;
-- the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md: the build-up's weighing tolerance lives in PHY's
-- configurable rule settings, proposed, approved, by version; receiving's weight and volume tolerances move into them,
-- their figures unchanged). The mechanism is sea/000012's (itself fin/000017's), copied into PHY's schema, so that PHY's
-- settings stand apart: PHY has its own ledger, its own versions and its own lock. Not copied: sea/000013 (a single
-- administrator, change sets held for an onboarding, the review of self-approval): PHY is not part of the onboarding.
-- The tenant is the only scope. 000001 through 000010 are unchanged.
--
-- The items, each a strict value without a parameter and a looser one with a parameter, the parameter's default and
-- range here once (settings_rank, settings_default_rank, settings_default_param, settings_param_max):
--   phy.P1 receiving weight tolerance: EXACT, or PERCENT with basis points of the planned weight (1 to 10,000), default
--          PERCENT 500 (5%, PHY V0.2's figure);
--   phy.P2 receiving volume tolerance: EXACT, or PERCENT with basis points of the planned volume, default PERCENT 1,000 (10%);
--   phy.P3 build-up weighing tolerance: EXACT, or PERCENT with basis points of the expected gross, default PERCENT 200 (2%);
--   phy.P4 the build-up tolerance's floor: NO_FLOOR, or KILOGRAMS (1 to 1,000), default KILOGRAMS 5.
-- A higher parameter lets more through: raising it loosens.
--
-- Added: four tables, each immutable (rows are only inserted), with row security enabled and forced and written at READ
-- COMMITTED: settings_change (a proposal), settings_change_entry (its values, with a parameter), settings_approval (at
-- most one; numbered per tenant from 1 without a gap: the settings version) and settings_cancellation (at most one, of
-- kind CANCELLED or REFUSED). Changed: command_receipt's result types gain 'PhySettings' and the table gains
-- result_settings_version (the version an approval made, for a replay). No row changes; no column has a default.
--
-- What the database refuses (as SEA's): an approval by the proposer other than the automatic one of a change set that
-- does not loosen, written with it; an automatic approval of a change set the database finds loosening, and a stored
-- loosening flag that is not the database's answer (an entry loosens when its value is further along than the value in
-- force at the effective time, or the same value with a higher parameter; the value in force is the latest entry of an
-- approved change set not cancelled in force by then, else the default with its parameter); an approval before the
-- proposal or in force at another time than the later of its time and the effective time; an effective time before the
-- proposal or more than 366 days after; a second approval or cancellation, an approval after a cancellation, a
-- cancellation of a change set in force, a refusal of one approved; an entry of another scope than the tenant, of an
-- unknown item or value, with a parameter where its value takes none, without one where it does, or out of its range;
-- 1 to 64 entries numbered without a gap and written with their change set, before its approval; settings times more
-- than a minute from the database's clock or before the tenant's latest; versions skipping a number. The numbering and
-- the loosening flag are checked again for every entry (at commit), and an entry is refused once its change set is
-- approved, so that SET CONSTRAINTS ... IMMEDIATE, which runs a deferred check before the entries are written, does not
-- let a change set's entries escape them (the review of V2.120; sea/000012 and fin/000017 check once, on the change set).
--
-- What only the domain keeps: that the approver holds phy:ApproveSettings and is another person (the database compares
-- two strings); that versions take effect in their order; that nothing approved alone comes to loosen when an earlier
-- change set is cancelled; that receiving reads the tolerances in force at its time.

CREATE FUNCTION cargo_phy.require_read_committed() RETURNS void LANGUAGE plpgsql AS $fn$
BEGIN
  IF current_setting('transaction_isolation') <> 'read committed' THEN
    RAISE EXCEPTION 'cargo_phy: PHY''s settings checks run at READ COMMITTED, not %', current_setting('transaction_isolation')
      USING ERRCODE = 'check_violation', CONSTRAINT = 'phy_read_committed';
  END IF;
END $fn$;

CREATE FUNCTION cargo_phy.writes_read_committed() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_phy.require_read_committed();
  RETURN NULL;
END $fn$;

CREATE FUNCTION cargo_phy.settings_rank(item text, value text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES
    ('phy.P1', 'EXACT', 0), ('phy.P1', 'PERCENT', 1),
    ('phy.P2', 'EXACT', 0), ('phy.P2', 'PERCENT', 1),
    ('phy.P3', 'EXACT', 0), ('phy.P3', 'PERCENT', 1),
    ('phy.P4', 'NO_FLOOR', 0), ('phy.P4', 'KILOGRAMS', 1)) AS v(i, x, r)
  WHERE v.i = item AND v.x = value
$fn$;

CREATE FUNCTION cargo_phy.settings_default_rank(item text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES ('phy.P1', 1), ('phy.P2', 1), ('phy.P3', 1), ('phy.P4', 1)) AS v(i, r) WHERE v.i = item
$fn$;

-- The default value's parameter.
CREATE FUNCTION cargo_phy.settings_default_param(item text) RETURNS bigint LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.p FROM (VALUES ('phy.P1', 500::bigint), ('phy.P2', 1000), ('phy.P3', 200), ('phy.P4', 5)) AS v(i, p) WHERE v.i = item
$fn$;

-- The largest parameter of a value that takes one; NULL for a value that takes none.
CREATE FUNCTION cargo_phy.settings_param_max(item text, value text) RETURNS bigint LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.m FROM (VALUES ('phy.P1', 'PERCENT', 10000::bigint), ('phy.P2', 'PERCENT', 10000), ('phy.P3', 'PERCENT', 10000),
    ('phy.P4', 'KILOGRAMS', 1000)) AS v(i, x, m)
  WHERE v.i = item AND v.x = value
$fn$;

CREATE TABLE cargo_phy.settings_change (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 128),
 change_id text NOT NULL CHECK (change_id ~ '^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$'),
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 proposed_by text NOT NULL CHECK (length(btrim(proposed_by)) BETWEEN 1 AND 128),
 proposed_at timestamptz NOT NULL,
 effective_at timestamptz NOT NULL,
 loosening boolean NOT NULL,
 PRIMARY KEY (tenant_id, change_id),
 UNIQUE (tenant_id, change_id, proposed_by, proposed_at, effective_at, loosening),
 CONSTRAINT settings_change_effective CHECK (effective_at >= proposed_at),
 CONSTRAINT settings_change_effective_limit CHECK (effective_at <= proposed_at + interval '366 days')
);

CREATE TABLE cargo_phy.settings_change_entry (
 tenant_id text NOT NULL,
 change_id text NOT NULL,
 entry_no integer NOT NULL CHECK (entry_no BETWEEN 1 AND 64),
 scope_kind text NOT NULL,
 scope_id text NOT NULL,
 item_key text NOT NULL,
 value_id text NOT NULL,
 param bigint,
 PRIMARY KEY (tenant_id, change_id, entry_no),
 CONSTRAINT settings_entry_once UNIQUE (tenant_id, change_id, scope_kind, scope_id, item_key),
 FOREIGN KEY (tenant_id, change_id) REFERENCES cargo_phy.settings_change (tenant_id, change_id),
 CONSTRAINT settings_entry_scope CHECK (scope_kind = 'TENANT' AND scope_id = ''),
 CONSTRAINT settings_entry_value_known CHECK (cargo_phy.settings_rank(item_key, value_id) IS NOT NULL),
 CONSTRAINT settings_entry_param CHECK ((param IS NULL) = (cargo_phy.settings_param_max(item_key, value_id) IS NULL)
   AND (param IS NULL OR param BETWEEN 1 AND cargo_phy.settings_param_max(item_key, value_id)))
);

CREATE TABLE cargo_phy.settings_approval (
 tenant_id text NOT NULL,
 change_id text NOT NULL,
 -- the proposal's own columns, so that the rules about the pair of rows hold here as checks
 proposed_by text NOT NULL,
 proposed_at timestamptz NOT NULL,
 effective_at timestamptz NOT NULL,
 loosening boolean NOT NULL,
 approved_by text NOT NULL CHECK (length(btrim(approved_by)) BETWEEN 1 AND 128),
 approved_at timestamptz NOT NULL,
 -- the settings version this approval makes
 version_no integer NOT NULL CHECK (version_no > 0),
 in_force_at timestamptz NOT NULL,
 auto boolean NOT NULL,
 PRIMARY KEY (tenant_id, change_id),
 CONSTRAINT settings_approval_version_once UNIQUE (tenant_id, version_no),
 CONSTRAINT settings_approval_matches_change FOREIGN KEY (tenant_id, change_id, proposed_by, proposed_at, effective_at, loosening)
   REFERENCES cargo_phy.settings_change (tenant_id, change_id, proposed_by, proposed_at, effective_at, loosening),
 CONSTRAINT settings_approval_other_actor CHECK (auto = (approved_by = proposed_by)),
 CONSTRAINT settings_approval_tightening_only CHECK (NOT (auto AND loosening)),
 CONSTRAINT settings_approval_automatic_at_proposal CHECK (NOT auto OR approved_at = proposed_at),
 CONSTRAINT settings_approval_after_proposal CHECK (approved_at >= proposed_at),
 CONSTRAINT settings_approval_in_force CHECK (in_force_at = greatest(effective_at, approved_at))
);

CREATE TABLE cargo_phy.settings_cancellation (
 tenant_id text NOT NULL,
 change_id text NOT NULL,
 cancelled_by text NOT NULL CHECK (length(btrim(cancelled_by)) BETWEEN 1 AND 128),
 cancelled_at timestamptz NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 kind text NOT NULL DEFAULT 'CANCELLED' CHECK (kind IN ('CANCELLED','REFUSED')),
 -- the permission the canceller acted under: an approver may cancel a change set approved but not yet in force, and
 -- only an approver refuses
 cancelled_role text NOT NULL DEFAULT 'CONFIGURER' CONSTRAINT settings_cancellation_role CHECK (cancelled_role IN ('CONFIGURER','APPROVER')),
 CONSTRAINT settings_refusal_by_approver CHECK (kind <> 'REFUSED' OR cancelled_role = 'APPROVER'),
 PRIMARY KEY (tenant_id, change_id),
 FOREIGN KEY (tenant_id, change_id) REFERENCES cargo_phy.settings_change (tenant_id, change_id)
);

ALTER TABLE cargo_phy.command_receipt DROP CONSTRAINT command_receipt_result_type_check,
  ADD CONSTRAINT command_receipt_result_type_check
    CHECK (result_type IN ('Consolidation','ConsolMembership','CargoLot','LoadExecution','PhySettings')),
  ADD COLUMN result_settings_version integer CONSTRAINT command_receipt_settings_version CHECK (result_settings_version > 0),
  ADD CONSTRAINT command_receipt_settings_of_settings CHECK (result_settings_version IS NULL OR result_type = 'PhySettings');

DO $tables$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['settings_change','settings_change_entry','settings_approval','settings_cancellation'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_phy.%I FOR EACH ROW EXECUTE FUNCTION cargo_phy.reject_row_change()',
      tbl || '_immutable', tbl);
    EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE OR DELETE ON cargo_phy.%I FOR EACH STATEMENT EXECUTE FUNCTION cargo_phy.writes_read_committed()',
      tbl || '_read_committed', tbl);
    EXECUTE format('ALTER TABLE cargo_phy.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_phy.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_phy.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $tables$;

-- The tenant's entry of an item in force at a time: the latest, by the time in force and then the version, of the
-- entries of approved change sets that are not cancelled and in force by then, leaving out one change set (the one
-- asked about).
CREATE FUNCTION cargo_phy.settings_entry_in_force(t text, at timestamptz, except_id text, key text,
    OUT value_id text, OUT param bigint) LANGUAGE sql STABLE AS $fn$
  SELECT e.value_id, e.param FROM cargo_phy.settings_change_entry e
    JOIN cargo_phy.settings_approval a ON a.tenant_id = e.tenant_id AND a.change_id = e.change_id
    WHERE e.tenant_id = t AND e.change_id <> except_id AND e.item_key = key
      AND a.in_force_at <= at
      AND NOT EXISTS (SELECT 1 FROM cargo_phy.settings_cancellation x WHERE x.tenant_id = e.tenant_id AND x.change_id = e.change_id)
    ORDER BY a.in_force_at DESC, a.version_no DESC LIMIT 1
$fn$;

-- Whether a change set loosens, as the domain decides it: some entry's value is further along than the value in force
-- at the effective time (else the default), or the same value with a higher parameter (each item's parameter lets more
-- through when higher).
CREATE FUNCTION cargo_phy.settings_loosening(t text, cid text) RETURNS boolean LANGUAGE plpgsql STABLE AS $fn$
DECLARE
  c cargo_phy.settings_change;
  e cargo_phy.settings_change_entry;
  cur_value text;
  cur_param bigint;
  new_rank integer;
  cur_rank integer;
BEGIN
  SELECT * INTO c FROM cargo_phy.settings_change WHERE tenant_id = t AND change_id = cid;
  FOR e IN SELECT * FROM cargo_phy.settings_change_entry WHERE tenant_id = t AND change_id = cid LOOP
    new_rank := cargo_phy.settings_rank(e.item_key, e.value_id);
    cur_value := NULL;
    cur_param := NULL;
    SELECT f.value_id, f.param INTO cur_value, cur_param FROM cargo_phy.settings_entry_in_force(t, c.effective_at, cid, e.item_key) f;
    IF cur_value IS NULL THEN
      cur_rank := cargo_phy.settings_default_rank(e.item_key);
      cur_param := cargo_phy.settings_default_param(e.item_key);
    ELSE
      cur_rank := cargo_phy.settings_rank(e.item_key, cur_value);
    END IF;
    IF new_rank > cur_rank OR (new_rank = cur_rank AND e.param IS NOT NULL AND cur_param IS NOT NULL AND e.param > cur_param) THEN
      RETURN true;
    END IF;
  END LOOP;
  RETURN false;
END $fn$;

-- At commit, a change set has 1 to 64 entries numbered from 1 without a gap, and an entry is written with its change set.
CREATE FUNCTION cargo_phy.check_settings_change_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (SELECT count(*) < 1 OR count(*) <> max(e.entry_no) FROM cargo_phy.settings_change_entry e
        WHERE e.tenant_id = NEW.tenant_id AND e.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% has no entries or skips an entry number', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_entries';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_change_entries AFTER INSERT ON cargo_phy.settings_change
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_change_at_commit();

-- At commit, the stored loosening flag is the database's own answer.
CREATE FUNCTION cargo_phy.check_settings_flag_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.loosening IS DISTINCT FROM cargo_phy.settings_loosening(NEW.tenant_id, NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% is stored as %loosening, and the values in force say otherwise', NEW.tenant_id, NEW.change_id,
      CASE WHEN NEW.loosening THEN '' ELSE 'not ' END USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_loosening_flag';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_change_loosening_flag AFTER INSERT ON cargo_phy.settings_change
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_flag_at_commit();

CREATE FUNCTION cargo_phy.check_settings_entry_with_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_phy.settings_change c WHERE c.tenant_id = NEW.tenant_id AND c.change_id = NEW.change_id
       AND c.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_phy: settings entries are written with their change set' USING ERRCODE = 'check_violation',
      CONSTRAINT = 'settings_entry_with_change';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_entry_with_change AFTER INSERT ON cargo_phy.settings_change_entry
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_entry_with_change();

-- Every entry checks its change set again: the numbering and the stored loosening flag, at commit or, if a SET
-- CONSTRAINTS made it immediate, at once; the last entry written sees them all. And an entry comes before the change set's
-- approval, whatever is deferred: an automatic approval is checked against every entry.
CREATE FUNCTION cargo_phy.check_settings_entry_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_phy.settings_change;
BEGIN
  SELECT * INTO c FROM cargo_phy.settings_change WHERE tenant_id = NEW.tenant_id AND change_id = NEW.change_id;
  IF (SELECT count(*) <> max(e.entry_no) FROM cargo_phy.settings_change_entry e WHERE e.tenant_id = NEW.tenant_id AND e.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% skips an entry number', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_entries';
  END IF;
  IF c.loosening IS DISTINCT FROM cargo_phy.settings_loosening(NEW.tenant_id, NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% is stored as %loosening, and its entries say otherwise', NEW.tenant_id, NEW.change_id,
      CASE WHEN c.loosening THEN '' ELSE 'not ' END USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_loosening_flag';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_entry_checks AFTER INSERT ON cargo_phy.settings_change_entry
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_entry_at_commit();

CREATE FUNCTION cargo_phy.check_settings_entry_before_approval() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF EXISTS (SELECT 1 FROM cargo_phy.settings_approval a WHERE a.tenant_id = NEW.tenant_id AND a.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% is approved; its entries were written before', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_entry_before_approval';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_entry_before_approval BEFORE INSERT ON cargo_phy.settings_change_entry
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_entry_before_approval();

-- A proposal takes the tenant's lock.
CREATE FUNCTION cargo_phy.lock_settings() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_phy.require_read_committed();
  PERFORM pg_advisory_xact_lock(hashtextextended('cargo_phy.settings/' || NEW.tenant_id, 0));
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_change_lock BEFORE INSERT ON cargo_phy.settings_change
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.lock_settings();

-- An approval: the tenant is locked (so that an approval and a cancellation of one change set take turns), the change
-- set is not cancelled, an automatic approval is written with its change set, and the database does not find that
-- change set loosening.
CREATE FUNCTION cargo_phy.check_settings_approval() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_phy.require_read_committed();
  PERFORM pg_advisory_xact_lock(hashtextextended('cargo_phy.settings/' || NEW.tenant_id, 0));
  IF EXISTS (SELECT 1 FROM cargo_phy.settings_cancellation x WHERE x.tenant_id = NEW.tenant_id AND x.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% was cancelled; it is not approved', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_approval_cancelled';
  END IF;
  IF NEW.auto AND NOT EXISTS (SELECT 1 FROM cargo_phy.settings_change c WHERE c.tenant_id = NEW.tenant_id AND c.change_id = NEW.change_id
       AND c.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_phy: an automatic approval is written with its change set' USING ERRCODE = 'check_violation',
      CONSTRAINT = 'settings_approval_with_change';
  END IF;
  IF NEW.auto AND cargo_phy.settings_loosening(NEW.tenant_id, NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% loosens a value; another person approves it', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_approval_loosening';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_approval_check BEFORE INSERT ON cargo_phy.settings_approval
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_approval();

-- A cancellation: the tenant is locked as an approval locks it, the cancellation is not before the proposal, a refusal is
-- of a change set not approved, and a cancellation is of a change set not in force (an approval takes effect at its
-- in_force_at).
CREATE FUNCTION cargo_phy.check_settings_cancellation() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_phy.require_read_committed();
  PERFORM pg_advisory_xact_lock(hashtextextended('cargo_phy.settings/' || NEW.tenant_id, 0));
  IF EXISTS (SELECT 1 FROM cargo_phy.settings_change c WHERE c.tenant_id = NEW.tenant_id AND c.change_id = NEW.change_id
       AND c.proposed_at > NEW.cancelled_at) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% is cancelled before it was proposed', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_cancellation_after_proposal';
  END IF;
  IF NEW.kind = 'REFUSED' AND EXISTS (SELECT 1 FROM cargo_phy.settings_approval a WHERE a.tenant_id = NEW.tenant_id AND a.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% is approved; it is cancelled, not refused', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_refusal_approved';
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_phy.settings_approval a WHERE a.tenant_id = NEW.tenant_id AND a.change_id = NEW.change_id
       AND a.in_force_at <= NEW.cancelled_at) THEN
    RAISE EXCEPTION 'cargo_phy: settings change set %/% is in force; a rollback is a new change set', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_cancellation_in_force';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_cancellation_check BEFORE INSERT ON cargo_phy.settings_cancellation
  FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_cancellation();

-- After each insert, the time written is within a minute of the database's clock and not before the latest time
-- recorded for the tenant in the three tables (the row itself counts, which only equals it).
CREATE FUNCTION cargo_phy.check_settings_time() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  at timestamptz;
  latest timestamptz;
BEGIN
  at := (to_jsonb(NEW) ->> CASE TG_TABLE_NAME WHEN 'settings_change' THEN 'proposed_at' WHEN 'settings_approval' THEN 'approved_at' ELSE 'cancelled_at' END)::timestamptz;
  IF at < clock_timestamp() - interval '1 minute' OR at > clock_timestamp() + interval '1 minute' THEN
    RAISE EXCEPTION 'cargo_phy: settings time % is not within a minute of the database''s clock', at
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_time_window';
  END IF;
  SELECT max(x.t) INTO latest FROM (
    SELECT proposed_at AS t FROM cargo_phy.settings_change WHERE tenant_id = NEW.tenant_id
    UNION ALL SELECT approved_at FROM cargo_phy.settings_approval WHERE tenant_id = NEW.tenant_id
    UNION ALL SELECT cancelled_at FROM cargo_phy.settings_cancellation WHERE tenant_id = NEW.tenant_id) x;
  IF at < latest THEN
    RAISE EXCEPTION 'cargo_phy: settings time % is before the latest recorded for tenant % (%)', at, NEW.tenant_id, latest
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_time_monotone';
  END IF;
  RETURN NULL;
END $fn$;
CREATE TRIGGER settings_change_time AFTER INSERT ON cargo_phy.settings_change FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_time();
CREATE TRIGGER settings_approval_time AFTER INSERT ON cargo_phy.settings_approval FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_time();
CREATE TRIGGER settings_cancellation_time AFTER INSERT ON cargo_phy.settings_cancellation FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_time();

-- At commit, a tenant's approvals are numbered from 1 without a gap.
CREATE FUNCTION cargo_phy.check_settings_versions_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (SELECT count(*) <> max(a.version_no) FROM cargo_phy.settings_approval a WHERE a.tenant_id = NEW.tenant_id) THEN
    RAISE EXCEPTION 'cargo_phy: settings versions of tenant % skip a number', NEW.tenant_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_versions_consistent';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_versions_consistent AFTER INSERT ON cargo_phy.settings_approval
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_phy.check_settings_versions_at_commit();
