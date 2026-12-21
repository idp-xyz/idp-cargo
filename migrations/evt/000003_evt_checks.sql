-- IDP-Cargo EVT V2.145 / PostgreSQL 16. Run only as the migrator role, never at service start. EVT's rule settings and
-- the time checks' cases (stage 6; the owner's twenty-sixth decision 2 and thirtieth decision in
-- 验收标准_阶段6_跟踪与里程碑.md). 000001 and 000002 are unchanged; what this changes of them is redefined here.
--
-- EVT's settings: the mechanism of phy/000011 (itself sea/000012's and fin/000017's), copied into EVT's schema, so that
-- EVT's settings stand apart: its own ledger, versions and lock. The tenant is the only scope. The items (24), each with
-- its loosest value, "not set", as its default and no preset figure; each figure is minutes, 1 to 43,200:
--   evt.Lead<cut-off> (5): AHEAD (a lead before the cut-off; a shorter lead loosens), WHEN_MISSED, NOT_CHECKED;
--   evt.Overdue<milestone> (12) and evt.BookingUnanswered: AFTER (a tolerance or a wait; a longer one loosens), NOT_CHECKED;
--   evt.Limit<kind of case> (6): WITHIN (a handling limit; a longer one loosens), NONE.
-- Added: four tables (settings_change, settings_change_entry, settings_approval, settings_cancellation), each immutable,
-- with row security enabled and forced and written at READ COMMITTED; command_receipt gains result_settings_version and
-- its result check (000002's command_receipt_result) admits a settings receipt. What the database refuses is phy/000011's,
-- the loosening flag judged with each value's direction (settings_param_direction).
--
-- The cases of the time checks: exception_case's kinds gain DEADLINE, OVERDUE and BOOKING_UNANSWERED, and the table gains
-- due_at (the handling limit's due time, fixed at the opening; NULL: none); case_event's kinds gain DUE_PASSED. A case's
-- occurrence (the owner's thirty-first decision 1, after the review): a key's next case only after one resolved
-- (exception_case_follows; exception_case_once and exception_case_id redefined with the occurrence).
-- check_case_event (000002's, redefined whole here) adds: an opening is dated before the case's due time; DUE_PASSED is
-- of a case with a due time, not dated before it, once, assigning no one (constraint case_event_due).
--
-- What only the domain keeps: that the approver holds evt:ApproveSettings and is another person; that versions take
-- effect in their order; that a case's due time is its opening plus the limit in force at the opening.

CREATE FUNCTION cargo_evt.require_read_committed() RETURNS void LANGUAGE plpgsql AS $fn$
BEGIN
  IF current_setting('transaction_isolation') <> 'read committed' THEN
    RAISE EXCEPTION 'cargo_evt: EVT''s settings checks run at READ COMMITTED, not %', current_setting('transaction_isolation')
      USING ERRCODE = 'check_violation', CONSTRAINT = 'evt_read_committed';
  END IF;
END $fn$;

CREATE FUNCTION cargo_evt.writes_read_committed() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_evt.require_read_committed();
  RETURN NULL;
END $fn$;

CREATE FUNCTION cargo_evt.settings_rank(item text, value text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES
    ('evt.LeadCargoAcceptance', 'AHEAD', 0), ('evt.LeadCargoAcceptance', 'WHEN_MISSED', 1), ('evt.LeadCargoAcceptance', 'NOT_CHECKED', 2),
    ('evt.LeadSecurityScreening', 'AHEAD', 0), ('evt.LeadSecurityScreening', 'WHEN_MISSED', 1), ('evt.LeadSecurityScreening', 'NOT_CHECKED', 2),
    ('evt.LeadManifest', 'AHEAD', 0), ('evt.LeadManifest', 'WHEN_MISSED', 1), ('evt.LeadManifest', 'NOT_CHECKED', 2),
    ('evt.LeadCYFullContainer', 'AHEAD', 0), ('evt.LeadCYFullContainer', 'WHEN_MISSED', 1), ('evt.LeadCYFullContainer', 'NOT_CHECKED', 2),
    ('evt.LeadVGM', 'AHEAD', 0), ('evt.LeadVGM', 'WHEN_MISSED', 1), ('evt.LeadVGM', 'NOT_CHECKED', 2),
    ('evt.OverdueAirDeparted', 'AFTER', 0), ('evt.OverdueAirDeparted', 'NOT_CHECKED', 1), ('evt.OverdueAirArrived', 'AFTER', 0),
    ('evt.OverdueAirArrived', 'NOT_CHECKED', 1), ('evt.OverdueSeaDeparted', 'AFTER', 0), ('evt.OverdueSeaDeparted', 'NOT_CHECKED', 1),
    ('evt.OverdueSeaArrived', 'AFTER', 0), ('evt.OverdueSeaArrived', 'NOT_CHECKED', 1), ('evt.OverduePickedUp', 'AFTER', 0),
    ('evt.OverduePickedUp', 'NOT_CHECKED', 1), ('evt.OverdueReceivedFromFlight', 'AFTER', 0), ('evt.OverdueReceivedFromFlight', 'NOT_CHECKED', 1),
    ('evt.OverdueDevanned', 'AFTER', 0), ('evt.OverdueDevanned', 'NOT_CHECKED', 1), ('evt.OverdueDestinationReleased', 'AFTER', 0),
    ('evt.OverdueDestinationReleased', 'NOT_CHECKED', 1), ('evt.OverdueArrivalNotified', 'AFTER', 0), ('evt.OverdueArrivalNotified', 'NOT_CHECKED', 1),
    ('evt.OverdueCollected', 'AFTER', 0), ('evt.OverdueCollected', 'NOT_CHECKED', 1), ('evt.OverdueOutForDelivery', 'AFTER', 0),
    ('evt.OverdueOutForDelivery', 'NOT_CHECKED', 1), ('evt.OverdueDelivered', 'AFTER', 0), ('evt.OverdueDelivered', 'NOT_CHECKED', 1),
    ('evt.BookingUnanswered', 'AFTER', 0), ('evt.BookingUnanswered', 'NOT_CHECKED', 1), ('evt.LimitOffload', 'WITHIN', 0),
    ('evt.LimitOffload', 'NONE', 1), ('evt.LimitCapacityChange', 'WITHIN', 0), ('evt.LimitCapacityChange', 'NONE', 1),
    ('evt.LimitEvidenceConflict', 'WITHIN', 0), ('evt.LimitEvidenceConflict', 'NONE', 1), ('evt.LimitDeadline', 'WITHIN', 0),
    ('evt.LimitDeadline', 'NONE', 1), ('evt.LimitOverdue', 'WITHIN', 0), ('evt.LimitOverdue', 'NONE', 1),
    ('evt.LimitBookingUnanswered', 'WITHIN', 0), ('evt.LimitBookingUnanswered', 'NONE', 1)) AS v(i, x, r)
  WHERE v.i = item AND v.x = value
$fn$;

CREATE FUNCTION cargo_evt.settings_default_rank(item text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES
    ('evt.LeadCargoAcceptance', 2), ('evt.LeadSecurityScreening', 2), ('evt.LeadManifest', 2), ('evt.LeadCYFullContainer', 2),
    ('evt.LeadVGM', 2), ('evt.OverdueAirDeparted', 1), ('evt.OverdueAirArrived', 1), ('evt.OverdueSeaDeparted', 1),
    ('evt.OverdueSeaArrived', 1), ('evt.OverduePickedUp', 1), ('evt.OverdueReceivedFromFlight', 1), ('evt.OverdueDevanned', 1),
    ('evt.OverdueDestinationReleased', 1), ('evt.OverdueArrivalNotified', 1), ('evt.OverdueCollected', 1), ('evt.OverdueOutForDelivery', 1),
    ('evt.OverdueDelivered', 1), ('evt.BookingUnanswered', 1), ('evt.LimitOffload', 1), ('evt.LimitCapacityChange', 1),
    ('evt.LimitEvidenceConflict', 1), ('evt.LimitDeadline', 1), ('evt.LimitOverdue', 1), ('evt.LimitBookingUnanswered', 1)) AS v(i, r) WHERE v.i = item
$fn$;

-- The default value's parameter: no default takes one (nothing is preset).
CREATE FUNCTION cargo_evt.settings_default_param(item text) RETURNS bigint LANGUAGE sql IMMUTABLE AS $fn$
  SELECT NULL::bigint WHERE item IS NOT NULL
$fn$;

-- The largest parameter of a value that takes one; NULL for a value that takes none.
CREATE FUNCTION cargo_evt.settings_param_max(item text, value text) RETURNS bigint LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.m FROM (VALUES
    ('evt.LeadCargoAcceptance', 'AHEAD', 43200::bigint), ('evt.LeadSecurityScreening', 'AHEAD', 43200::bigint), ('evt.LeadManifest', 'AHEAD', 43200::bigint),
    ('evt.LeadCYFullContainer', 'AHEAD', 43200::bigint), ('evt.LeadVGM', 'AHEAD', 43200::bigint), ('evt.OverdueAirDeparted', 'AFTER', 43200::bigint),
    ('evt.OverdueAirArrived', 'AFTER', 43200::bigint), ('evt.OverdueSeaDeparted', 'AFTER', 43200::bigint), ('evt.OverdueSeaArrived', 'AFTER', 43200::bigint),
    ('evt.OverduePickedUp', 'AFTER', 43200::bigint), ('evt.OverdueReceivedFromFlight', 'AFTER', 43200::bigint), ('evt.OverdueDevanned', 'AFTER', 43200::bigint),
    ('evt.OverdueDestinationReleased', 'AFTER', 43200::bigint), ('evt.OverdueArrivalNotified', 'AFTER', 43200::bigint), ('evt.OverdueCollected', 'AFTER', 43200::bigint),
    ('evt.OverdueOutForDelivery', 'AFTER', 43200::bigint), ('evt.OverdueDelivered', 'AFTER', 43200::bigint), ('evt.BookingUnanswered', 'AFTER', 43200::bigint),
    ('evt.LimitOffload', 'WITHIN', 43200::bigint), ('evt.LimitCapacityChange', 'WITHIN', 43200::bigint), ('evt.LimitEvidenceConflict', 'WITHIN', 43200::bigint),
    ('evt.LimitDeadline', 'WITHIN', 43200::bigint), ('evt.LimitOverdue', 'WITHIN', 43200::bigint), ('evt.LimitBookingUnanswered', 'WITHIN', 43200::bigint)) AS v(i, x, m)
  WHERE v.i = item AND v.x = value
$fn$;

-- Which way a value's parameter loosens: 1 when a higher figure lets more through (a tolerance, a wait, a limit), -1 when
-- a lower one does (a lead before a cut-off warns later when shorter).
CREATE FUNCTION cargo_evt.settings_param_direction(item text, value text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.d FROM (VALUES
    ('evt.LeadCargoAcceptance', 'AHEAD', -1), ('evt.LeadSecurityScreening', 'AHEAD', -1), ('evt.LeadManifest', 'AHEAD', -1),
    ('evt.LeadCYFullContainer', 'AHEAD', -1), ('evt.LeadVGM', 'AHEAD', -1), ('evt.OverdueAirDeparted', 'AFTER', 1),
    ('evt.OverdueAirArrived', 'AFTER', 1), ('evt.OverdueSeaDeparted', 'AFTER', 1), ('evt.OverdueSeaArrived', 'AFTER', 1),
    ('evt.OverduePickedUp', 'AFTER', 1), ('evt.OverdueReceivedFromFlight', 'AFTER', 1), ('evt.OverdueDevanned', 'AFTER', 1),
    ('evt.OverdueDestinationReleased', 'AFTER', 1), ('evt.OverdueArrivalNotified', 'AFTER', 1), ('evt.OverdueCollected', 'AFTER', 1),
    ('evt.OverdueOutForDelivery', 'AFTER', 1), ('evt.OverdueDelivered', 'AFTER', 1), ('evt.BookingUnanswered', 'AFTER', 1),
    ('evt.LimitOffload', 'WITHIN', 1), ('evt.LimitCapacityChange', 'WITHIN', 1), ('evt.LimitEvidenceConflict', 'WITHIN', 1),
    ('evt.LimitDeadline', 'WITHIN', 1), ('evt.LimitOverdue', 'WITHIN', 1), ('evt.LimitBookingUnanswered', 'WITHIN', 1)) AS v(i, x, d)
  WHERE v.i = item AND v.x = value
$fn$;

CREATE TABLE cargo_evt.settings_change (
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

CREATE TABLE cargo_evt.settings_change_entry (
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
 FOREIGN KEY (tenant_id, change_id) REFERENCES cargo_evt.settings_change (tenant_id, change_id),
 CONSTRAINT settings_entry_scope CHECK (scope_kind = 'TENANT' AND scope_id = ''),
 CONSTRAINT settings_entry_value_known CHECK (cargo_evt.settings_rank(item_key, value_id) IS NOT NULL),
 CONSTRAINT settings_entry_param CHECK ((param IS NULL) = (cargo_evt.settings_param_max(item_key, value_id) IS NULL)
   AND (param IS NULL OR param BETWEEN 1 AND cargo_evt.settings_param_max(item_key, value_id)))
);

CREATE TABLE cargo_evt.settings_approval (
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
   REFERENCES cargo_evt.settings_change (tenant_id, change_id, proposed_by, proposed_at, effective_at, loosening),
 CONSTRAINT settings_approval_other_actor CHECK (auto = (approved_by = proposed_by)),
 CONSTRAINT settings_approval_tightening_only CHECK (NOT (auto AND loosening)),
 CONSTRAINT settings_approval_automatic_at_proposal CHECK (NOT auto OR approved_at = proposed_at),
 CONSTRAINT settings_approval_after_proposal CHECK (approved_at >= proposed_at),
 CONSTRAINT settings_approval_in_force CHECK (in_force_at = greatest(effective_at, approved_at))
);

CREATE TABLE cargo_evt.settings_cancellation (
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
 FOREIGN KEY (tenant_id, change_id) REFERENCES cargo_evt.settings_change (tenant_id, change_id)
);

-- A settings command's receipt: its change set, its records (1 to 3) and the version an approval made (NULL: none).
ALTER TABLE cargo_evt.command_receipt DROP CONSTRAINT command_receipt_result,
  ADD COLUMN result_settings_version integer CONSTRAINT command_receipt_settings_version CHECK (result_settings_version > 0),
  ADD CONSTRAINT command_receipt_result CHECK (
    (result_type = 'Evidence' AND result_revision IS NULL AND result_settings_version IS NULL)
    OR (result_type = 'Case' AND result_revision IS NOT NULL AND result_revision >= 2 AND result_settings_version IS NULL)
    OR (result_type = 'EvtSettings' AND result_revision IS NOT NULL AND result_revision BETWEEN 1 AND 3));

DO $tables$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['settings_change','settings_change_entry','settings_approval','settings_cancellation'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_evt.%I FOR EACH ROW EXECUTE FUNCTION cargo_evt.refuse_change()',
      tbl || '_immutable', tbl);
    EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE OR DELETE ON cargo_evt.%I FOR EACH STATEMENT EXECUTE FUNCTION cargo_evt.writes_read_committed()',
      tbl || '_read_committed', tbl);
    EXECUTE format('ALTER TABLE cargo_evt.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_evt.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON cargo_evt.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl
    );
  END LOOP;
END $tables$;

-- The tenant's entry of an item in force at a time: the latest, by the time in force and then the version, of the
-- entries of approved change sets that are not cancelled and in force by then, leaving out one change set (the one
-- asked about).
CREATE FUNCTION cargo_evt.settings_entry_in_force(t text, at timestamptz, except_id text, key text,
    OUT value_id text, OUT param bigint) LANGUAGE sql STABLE AS $fn$
  SELECT e.value_id, e.param FROM cargo_evt.settings_change_entry e
    JOIN cargo_evt.settings_approval a ON a.tenant_id = e.tenant_id AND a.change_id = e.change_id
    WHERE e.tenant_id = t AND e.change_id <> except_id AND e.item_key = key
      AND a.in_force_at <= at
      AND NOT EXISTS (SELECT 1 FROM cargo_evt.settings_cancellation x WHERE x.tenant_id = e.tenant_id AND x.change_id = e.change_id)
    ORDER BY a.in_force_at DESC, a.version_no DESC LIMIT 1
$fn$;

-- Whether a change set loosens, as the domain decides it: some entry's value is further along than the value in force
-- at the effective time (else the default), or the same value with a parameter moved the way that lets more through.
CREATE FUNCTION cargo_evt.settings_loosening(t text, cid text) RETURNS boolean LANGUAGE plpgsql STABLE AS $fn$
DECLARE
  c cargo_evt.settings_change;
  e cargo_evt.settings_change_entry;
  cur_value text;
  cur_param bigint;
  new_rank integer;
  cur_rank integer;
BEGIN
  SELECT * INTO c FROM cargo_evt.settings_change WHERE tenant_id = t AND change_id = cid;
  FOR e IN SELECT * FROM cargo_evt.settings_change_entry WHERE tenant_id = t AND change_id = cid LOOP
    new_rank := cargo_evt.settings_rank(e.item_key, e.value_id);
    cur_value := NULL;
    cur_param := NULL;
    SELECT f.value_id, f.param INTO cur_value, cur_param FROM cargo_evt.settings_entry_in_force(t, c.effective_at, cid, e.item_key) f;
    IF cur_value IS NULL THEN
      cur_rank := cargo_evt.settings_default_rank(e.item_key);
      cur_param := cargo_evt.settings_default_param(e.item_key);
    ELSE
      cur_rank := cargo_evt.settings_rank(e.item_key, cur_value);
    END IF;
    IF new_rank > cur_rank OR (new_rank = cur_rank AND e.param IS NOT NULL AND cur_param IS NOT NULL
        AND sign(e.param - cur_param) = cargo_evt.settings_param_direction(e.item_key, e.value_id)) THEN
      RETURN true;
    END IF;
  END LOOP;
  RETURN false;
END $fn$;

-- At commit, a change set has 1 to 64 entries numbered from 1 without a gap, and an entry is written with its change set.
CREATE FUNCTION cargo_evt.check_settings_change_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (SELECT count(*) < 1 OR count(*) <> max(e.entry_no) FROM cargo_evt.settings_change_entry e
        WHERE e.tenant_id = NEW.tenant_id AND e.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% has no entries or skips an entry number', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_entries';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_change_entries AFTER INSERT ON cargo_evt.settings_change
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_change_at_commit();

-- At commit, the stored loosening flag is the database's own answer.
CREATE FUNCTION cargo_evt.check_settings_flag_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.loosening IS DISTINCT FROM cargo_evt.settings_loosening(NEW.tenant_id, NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% is stored as %loosening, and the values in force say otherwise', NEW.tenant_id, NEW.change_id,
      CASE WHEN NEW.loosening THEN '' ELSE 'not ' END USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_loosening_flag';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_change_loosening_flag AFTER INSERT ON cargo_evt.settings_change
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_flag_at_commit();

CREATE FUNCTION cargo_evt.check_settings_entry_with_change() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_evt.settings_change c WHERE c.tenant_id = NEW.tenant_id AND c.change_id = NEW.change_id
       AND c.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_evt: settings entries are written with their change set' USING ERRCODE = 'check_violation',
      CONSTRAINT = 'settings_entry_with_change';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_entry_with_change AFTER INSERT ON cargo_evt.settings_change_entry
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_entry_with_change();

-- Every entry checks its change set again: the numbering and the stored loosening flag, at commit or, if a SET
-- CONSTRAINTS made it immediate, at once; the last entry written sees them all. And an entry comes before the change set's
-- approval, whatever is deferred: an automatic approval is checked against every entry.
CREATE FUNCTION cargo_evt.check_settings_entry_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  c cargo_evt.settings_change;
BEGIN
  SELECT * INTO c FROM cargo_evt.settings_change WHERE tenant_id = NEW.tenant_id AND change_id = NEW.change_id;
  IF (SELECT count(*) <> max(e.entry_no) FROM cargo_evt.settings_change_entry e WHERE e.tenant_id = NEW.tenant_id AND e.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% skips an entry number', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_entries';
  END IF;
  IF c.loosening IS DISTINCT FROM cargo_evt.settings_loosening(NEW.tenant_id, NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% is stored as %loosening, and its entries say otherwise', NEW.tenant_id, NEW.change_id,
      CASE WHEN c.loosening THEN '' ELSE 'not ' END USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_change_loosening_flag';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_entry_checks AFTER INSERT ON cargo_evt.settings_change_entry
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_entry_at_commit();

CREATE FUNCTION cargo_evt.check_settings_entry_before_approval() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF EXISTS (SELECT 1 FROM cargo_evt.settings_approval a WHERE a.tenant_id = NEW.tenant_id AND a.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% is approved; its entries were written before', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_entry_before_approval';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_entry_before_approval BEFORE INSERT ON cargo_evt.settings_change_entry
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_entry_before_approval();

-- A proposal takes the tenant's lock.
CREATE FUNCTION cargo_evt.lock_settings() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_evt.require_read_committed();
  PERFORM pg_advisory_xact_lock(hashtextextended('cargo_evt.settings/' || NEW.tenant_id, 0));
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_change_lock BEFORE INSERT ON cargo_evt.settings_change
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.lock_settings();

-- An approval: the tenant is locked (so that an approval and a cancellation of one change set take turns), the change
-- set is not cancelled, an automatic approval is written with its change set, and the database does not find that
-- change set loosening.
CREATE FUNCTION cargo_evt.check_settings_approval() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_evt.require_read_committed();
  PERFORM pg_advisory_xact_lock(hashtextextended('cargo_evt.settings/' || NEW.tenant_id, 0));
  IF EXISTS (SELECT 1 FROM cargo_evt.settings_cancellation x WHERE x.tenant_id = NEW.tenant_id AND x.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% was cancelled; it is not approved', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_approval_cancelled';
  END IF;
  IF NEW.auto AND NOT EXISTS (SELECT 1 FROM cargo_evt.settings_change c WHERE c.tenant_id = NEW.tenant_id AND c.change_id = NEW.change_id
       AND c.xmin = pg_current_xact_id()::xid) THEN
    RAISE EXCEPTION 'cargo_evt: an automatic approval is written with its change set' USING ERRCODE = 'check_violation',
      CONSTRAINT = 'settings_approval_with_change';
  END IF;
  IF NEW.auto AND cargo_evt.settings_loosening(NEW.tenant_id, NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% loosens a value; another person approves it', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_approval_loosening';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_approval_check BEFORE INSERT ON cargo_evt.settings_approval
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_approval();

-- A cancellation: the tenant is locked as an approval locks it, the cancellation is not before the proposal, a refusal is
-- of a change set not approved, and a cancellation is of a change set not in force (an approval takes effect at its
-- in_force_at).
CREATE FUNCTION cargo_evt.check_settings_cancellation() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  PERFORM cargo_evt.require_read_committed();
  PERFORM pg_advisory_xact_lock(hashtextextended('cargo_evt.settings/' || NEW.tenant_id, 0));
  IF EXISTS (SELECT 1 FROM cargo_evt.settings_change c WHERE c.tenant_id = NEW.tenant_id AND c.change_id = NEW.change_id
       AND c.proposed_at > NEW.cancelled_at) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% is cancelled before it was proposed', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_cancellation_after_proposal';
  END IF;
  IF NEW.kind = 'REFUSED' AND EXISTS (SELECT 1 FROM cargo_evt.settings_approval a WHERE a.tenant_id = NEW.tenant_id AND a.change_id = NEW.change_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% is approved; it is cancelled, not refused', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_refusal_approved';
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_evt.settings_approval a WHERE a.tenant_id = NEW.tenant_id AND a.change_id = NEW.change_id
       AND a.in_force_at <= NEW.cancelled_at) THEN
    RAISE EXCEPTION 'cargo_evt: settings change set %/% is in force; a rollback is a new change set', NEW.tenant_id, NEW.change_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_cancellation_in_force';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER settings_cancellation_check BEFORE INSERT ON cargo_evt.settings_cancellation
  FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_cancellation();

-- After each insert, the time written is within a minute of the database's clock and not before the latest time
-- recorded for the tenant in the three tables (the row itself counts, which only equals it).
CREATE FUNCTION cargo_evt.check_settings_time() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  at timestamptz;
  latest timestamptz;
BEGIN
  at := (to_jsonb(NEW) ->> CASE TG_TABLE_NAME WHEN 'settings_change' THEN 'proposed_at' WHEN 'settings_approval' THEN 'approved_at' ELSE 'cancelled_at' END)::timestamptz;
  IF at < clock_timestamp() - interval '1 minute' OR at > clock_timestamp() + interval '1 minute' THEN
    RAISE EXCEPTION 'cargo_evt: settings time % is not within a minute of the database''s clock', at
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_time_window';
  END IF;
  SELECT max(x.t) INTO latest FROM (
    SELECT proposed_at AS t FROM cargo_evt.settings_change WHERE tenant_id = NEW.tenant_id
    UNION ALL SELECT approved_at FROM cargo_evt.settings_approval WHERE tenant_id = NEW.tenant_id
    UNION ALL SELECT cancelled_at FROM cargo_evt.settings_cancellation WHERE tenant_id = NEW.tenant_id) x;
  IF at < latest THEN
    RAISE EXCEPTION 'cargo_evt: settings time % is before the latest recorded for tenant % (%)', at, NEW.tenant_id, latest
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_time_monotone';
  END IF;
  RETURN NULL;
END $fn$;
CREATE TRIGGER settings_change_time AFTER INSERT ON cargo_evt.settings_change FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_time();
CREATE TRIGGER settings_approval_time AFTER INSERT ON cargo_evt.settings_approval FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_time();
CREATE TRIGGER settings_cancellation_time AFTER INSERT ON cargo_evt.settings_cancellation FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_time();

-- At commit, a tenant's approvals are numbered from 1 without a gap.
CREATE FUNCTION cargo_evt.check_settings_versions_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF (SELECT count(*) <> max(a.version_no) FROM cargo_evt.settings_approval a WHERE a.tenant_id = NEW.tenant_id) THEN
    RAISE EXCEPTION 'cargo_evt: settings versions of tenant % skip a number', NEW.tenant_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'settings_versions_consistent';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER settings_versions_consistent AFTER INSERT ON cargo_evt.settings_approval
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_settings_versions_at_commit();

-- The time checks' cases (V2.145).
ALTER TABLE cargo_evt.exception_case DROP CONSTRAINT exception_case_kind_check,
  ADD CONSTRAINT exception_case_kind_check
    CHECK (kind IN ('OFFLOAD','CAPACITY_CHANGE','EVIDENCE_CONFLICT','DEADLINE','OVERDUE','BOOKING_UNANSWERED')),
  ADD COLUMN due_at timestamptz;
ALTER TABLE cargo_evt.case_event DROP CONSTRAINT case_event_kind_check,
  ADD CONSTRAINT case_event_kind_check
    CHECK (kind IN ('OPENED','TAKEN','ASSIGNED','NOTED','SEVERITY_RAISED','RESOLVED','CANCELLED','DUE_PASSED'));

-- A case's occurrence (the owner's thirty-first decision 1): a key's cases are numbered from 1; the next is opened only
-- after the one before was resolved (by the platform: the thing waited for happened), never after one cancelled (raised
-- in error) nor while one is open. The first occurrence's id is 000002's; a later one's hashes its number too. The cases
-- written before have occurrence 1.
ALTER TABLE cargo_evt.exception_case ADD COLUMN occurrence integer NOT NULL DEFAULT 1 CONSTRAINT exception_case_occurrence CHECK (occurrence >= 1);
ALTER TABLE cargo_evt.exception_case ALTER COLUMN occurrence DROP DEFAULT;
ALTER TABLE cargo_evt.exception_case DROP CONSTRAINT exception_case_once,
  ADD CONSTRAINT exception_case_once UNIQUE (tenant_id, trigger_key, occurrence),
  DROP CONSTRAINT exception_case_id,
  ADD CONSTRAINT exception_case_id CHECK (case_id = 'EC-' || upper(substr(encode(sha256(convert_to(
    CASE WHEN occurrence = 1 THEN tenant_id || chr(31) || trigger_key ELSE tenant_id || chr(31) || trigger_key || chr(31) || occurrence::text END,
    'UTF8')), 'hex'), 1, 16)));

CREATE FUNCTION cargo_evt.check_case_follows() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NEW.occurrence > 1 AND NOT EXISTS (
       SELECT 1 FROM cargo_evt.exception_case p
         JOIN LATERAL (SELECT e.kind FROM cargo_evt.case_event e WHERE e.tenant_id = p.tenant_id AND e.case_id = p.case_id
                       ORDER BY e.event_no DESC LIMIT 1) last ON true
        WHERE p.tenant_id = NEW.tenant_id AND p.trigger_key = NEW.trigger_key AND p.occurrence = NEW.occurrence - 1 AND last.kind = 'RESOLVED') THEN
    RAISE EXCEPTION 'cargo_evt: case %/% is occurrence % of its key: the one before is not resolved', NEW.tenant_id, NEW.case_id, NEW.occurrence
      USING ERRCODE = 'check_violation', CONSTRAINT = 'exception_case_follows';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER exception_case_follows BEFORE INSERT ON cargo_evt.exception_case FOR EACH ROW EXECUTE FUNCTION cargo_evt.check_case_follows();

-- 000002's check of an event, whole, with the due time's two rules.
CREATE OR REPLACE FUNCTION cargo_evt.check_case_event() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  prev cargo_evt.case_event;
  holder text;
  rank_now integer;
  ranks constant jsonb := '{"LOW":1,"MEDIUM":2,"HIGH":3}';
  why text;
  con text;
  due timestamptz;
BEGIN
  SELECT c.due_at INTO due FROM cargo_evt.exception_case c WHERE c.tenant_id = NEW.tenant_id AND c.case_id = NEW.case_id;
  IF NEW.event_no = 1 THEN
    IF NEW.kind <> 'OPENED' OR NEW.assignee IS NOT NULL THEN
      RAISE EXCEPTION 'cargo_evt: case %/% is opened first, with its severity', NEW.tenant_id, NEW.case_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_first';
    END IF;
    IF due IS NOT NULL AND due <= NEW.at THEN
      RAISE EXCEPTION 'cargo_evt: case %/% is due after its opening', NEW.tenant_id, NEW.case_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_due';
    END IF;
    RETURN NEW;
  END IF;
  SELECT * INTO prev FROM cargo_evt.case_event WHERE tenant_id = NEW.tenant_id AND case_id = NEW.case_id AND event_no = NEW.event_no - 1;
  IF prev.event_no IS NULL THEN
    RAISE EXCEPTION 'cargo_evt: event % of case %/% follows no event %', NEW.event_no, NEW.tenant_id, NEW.case_id, NEW.event_no - 1
      USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_sequence';
  END IF;
  IF prev.kind IN ('RESOLVED','CANCELLED') THEN
    RAISE EXCEPTION 'cargo_evt: case %/% is %', NEW.tenant_id, NEW.case_id, lower(prev.kind)
      USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_closed';
  END IF;
  IF NEW.at < prev.at THEN
    RAISE EXCEPTION 'cargo_evt: event % of case %/% is dated before the event before it', NEW.event_no, NEW.tenant_id, NEW.case_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'case_event_time';
  END IF;
  SELECT e.assignee INTO holder FROM cargo_evt.case_event e
   WHERE e.tenant_id = NEW.tenant_id AND e.case_id = NEW.case_id AND e.event_no < NEW.event_no AND e.kind IN ('TAKEN','ASSIGNED') ORDER BY e.event_no DESC LIMIT 1;
  SELECT (ranks ->> e.severity)::integer INTO rank_now FROM cargo_evt.case_event e
   WHERE e.tenant_id = NEW.tenant_id AND e.case_id = NEW.case_id AND e.event_no < NEW.event_no AND e.kind IN ('OPENED','SEVERITY_RAISED') ORDER BY e.event_no DESC LIMIT 1;
  CASE NEW.kind
    WHEN 'OPENED' THEN
      why := 'a case is opened once, first'; con := 'case_event_first';
    WHEN 'TAKEN' THEN
      IF NEW.assignee IS DISTINCT FROM NEW.actor OR NEW.assignee IS NOT DISTINCT FROM holder OR (holder IS NOT NULL AND NEW.reason IS NULL) THEN
        why := 'a person takes a case for themselves, not held by them, stating why when another holds it'; con := 'case_event_take';
      END IF;
    WHEN 'ASSIGNED' THEN
      IF NEW.assignee IS NULL OR NEW.assignee IS NOT DISTINCT FROM holder OR NEW.reason IS NULL THEN
        why := 'a case is assigned to another than who holds it, with the reason'; con := 'case_event_assign';
      END IF;
    WHEN 'SEVERITY_RAISED' THEN
      IF (ranks ->> NEW.severity)::integer <= coalesce(rank_now, 0) OR NEW.assignee IS NOT NULL THEN
        why := 'a severity is only raised'; con := 'case_event_raise';
      END IF;
    WHEN 'DUE_PASSED' THEN
      IF due IS NULL OR NEW.at < due OR NEW.assignee IS NOT NULL OR EXISTS (SELECT 1 FROM cargo_evt.case_event e
           WHERE e.tenant_id = NEW.tenant_id AND e.case_id = NEW.case_id AND e.event_no < NEW.event_no AND e.kind = 'DUE_PASSED') THEN
        why := 'a case with a handling limit is marked once, not before it is due'; con := 'case_event_due';
      END IF;
    ELSE -- NOTED, RESOLVED, CANCELLED
      IF NEW.reason IS NULL OR NEW.assignee IS NOT NULL THEN
        why := 'it states its text and assigns no one'; con := 'case_event_text';
      END IF;
  END CASE;
  IF con IS NOT NULL THEN
    RAISE EXCEPTION 'cargo_evt: event % (%) of case %/%: %', NEW.event_no, NEW.kind, NEW.tenant_id, NEW.case_id, why
      USING ERRCODE = 'check_violation', CONSTRAINT = con;
  END IF;
  RETURN NEW;
END $fn$;
