-- IDP-Cargo FIN (V2.162) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A job's revenue recognition date, its closing and its reopening (验收标准_阶段8_费用余下与后台作业.md 十; the owner's
-- thirty-ninth decision 1 and 2):
--   * the recognition date: the departure's, recorded once by the worker (DEPARTURE), or changed by the finance manager
--     with a reason (MANUAL); numbered from 1, the departure's only first, not dated before the one before;
--   * the closures: CLOSE and REOPEN in turn from CLOSE, a reopening with its reason, numbered, not dated before;
--   * a job is CLOSED by the transaction that writes its CLOSE, and OPEN again by the one that writes its REOPEN; it is
--     closed only with a recognition date, every sell side's latest version INVOICED, and every cost side's latest
--     version RELEASED or its accrual matched by a final match of an invoice not cancelled;
--   * a CLOSED job does not change, but to reopen; it is not cancelled.
-- The tables of 000001 to 000029 are not changed; freight_job's state check is widened.

ALTER TABLE cargo_fin.freight_job DROP CONSTRAINT freight_job_state_check,
  ADD CONSTRAINT freight_job_state_check CHECK (state IN ('OPEN','CANCELLED','CLOSED'));

CREATE TABLE cargo_fin.job_recognition (
 tenant_id text NOT NULL,
 job_id text NOT NULL,
 recognition_no integer NOT NULL CHECK (recognition_no > 0),
 recognized_on date NOT NULL,
 source text NOT NULL CHECK (source IN ('DEPARTURE','MANUAL')),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, job_id, recognition_no),
 FOREIGN KEY (tenant_id, job_id) REFERENCES cargo_fin.freight_job (tenant_id, job_id),
 CONSTRAINT job_recognition_reason CHECK ((source = 'MANUAL') = (reason IS NOT NULL))
);

CREATE TABLE cargo_fin.job_closure (
 tenant_id text NOT NULL,
 job_id text NOT NULL,
 closure_no integer NOT NULL CHECK (closure_no > 0),
 kind text NOT NULL CHECK (kind IN ('CLOSE','REOPEN')),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 recorded_by text NOT NULL CHECK (length(btrim(recorded_by)) > 0),
 recorded_at timestamptz NOT NULL,
 entered_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, job_id, closure_no),
 FOREIGN KEY (tenant_id, job_id) REFERENCES cargo_fin.freight_job (tenant_id, job_id),
 CONSTRAINT job_closure_reason CHECK ((kind = 'REOPEN') = (reason IS NOT NULL))
);

CREATE TRIGGER job_recognition_immutable BEFORE UPDATE OR DELETE ON cargo_fin.job_recognition FOR EACH ROW EXECUTE FUNCTION cargo_fin.reject_row_change();
CREATE TRIGGER job_closure_immutable BEFORE UPDATE OR DELETE ON cargo_fin.job_closure FOR EACH ROW EXECUTE FUNCTION cargo_fin.reject_row_change();

-- each in order after the last of its job, under the job's row lock
CREATE FUNCTION cargo_fin.check_job_history() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  n integer;
  last_at timestamptz;
  last_kind text;
BEGIN
  PERFORM 1 FROM cargo_fin.freight_job j WHERE j.tenant_id = NEW.tenant_id AND j.job_id = NEW.job_id FOR NO KEY UPDATE;
  IF TG_TABLE_NAME = 'job_recognition' THEN
    -- 十之二 6 (L1): a closed job's recognition date is changed only after reopening it
    PERFORM 1 FROM cargo_fin.freight_job j WHERE j.tenant_id = NEW.tenant_id AND j.job_id = NEW.job_id AND j.state = 'CLOSED';
    IF FOUND THEN
      RAISE EXCEPTION 'cargo_fin: job %/% is closed: its recognition date is changed after reopening it', NEW.tenant_id, NEW.job_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'job_recognition_open';
    END IF;
    SELECT max(recognition_no), max(recorded_at) INTO n, last_at FROM cargo_fin.job_recognition WHERE tenant_id = NEW.tenant_id AND job_id = NEW.job_id;
    IF NEW.recognition_no <> coalesce(n, 0) + 1 OR NEW.recorded_at < last_at OR (NEW.source = 'DEPARTURE' AND NEW.recognition_no <> 1) THEN
      RAISE EXCEPTION 'cargo_fin: recognition % of job %/% follows the last (the departure''s only first)', NEW.recognition_no, NEW.tenant_id, NEW.job_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'job_recognition_next';
    END IF;
  ELSE
    SELECT c.closure_no, c.recorded_at, c.kind INTO n, last_at, last_kind FROM cargo_fin.job_closure c
      WHERE c.tenant_id = NEW.tenant_id AND c.job_id = NEW.job_id ORDER BY c.closure_no DESC LIMIT 1;
    IF NEW.closure_no <> coalesce(n, 0) + 1 OR NEW.recorded_at < last_at OR NEW.kind = coalesce(last_kind, 'REOPEN') THEN
      RAISE EXCEPTION 'cargo_fin: closure % of job %/% follows the last, CLOSE and REOPEN in turn', NEW.closure_no, NEW.tenant_id, NEW.job_id
        USING ERRCODE = 'check_violation', CONSTRAINT = 'job_closure_next';
    END IF;
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER job_recognition_checked BEFORE INSERT ON cargo_fin.job_recognition FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_job_history();
CREATE TRIGGER job_closure_checked BEFORE INSERT ON cargo_fin.job_closure FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_job_history();

-- a CLOSED job changes only by reopening, and is not cancelled
CREATE FUNCTION cargo_fin.check_job_closed() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF OLD.state = 'CLOSED' AND NEW.state <> 'OPEN' THEN
    RAISE EXCEPTION 'cargo_fin: freight job %/% is closed: it is reopened before anything else', OLD.tenant_id, OLD.job_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'freight_job_closed';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER freight_job_closed BEFORE UPDATE ON cargo_fin.freight_job FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_job_closed();

-- at commit: a job turned CLOSED or OPEN again by the transaction that wrote its closure of that kind; a closed job meets
-- the conditions; a closure written with its job's state
CREATE FUNCTION cargo_fin.check_job_closure_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  j cargo_fin.freight_job;
  last cargo_fin.job_closure;
  turned boolean := false;
BEGIN
  IF TG_TABLE_NAME = 'freight_job' THEN -- OLD is a job's row only here
    turned := OLD.state IS DISTINCT FROM NEW.state AND (OLD.state = 'CLOSED' OR NEW.state = 'CLOSED');
  END IF;
  SELECT * INTO j FROM cargo_fin.freight_job WHERE tenant_id = NEW.tenant_id AND job_id = NEW.job_id;
  SELECT * INTO last FROM cargo_fin.job_closure c WHERE c.tenant_id = j.tenant_id AND c.job_id = j.job_id ORDER BY c.closure_no DESC LIMIT 1;
  IF (j.state = 'CLOSED') <> (last.kind IS NOT DISTINCT FROM 'CLOSE')
     OR (turned AND NOT EXISTS (SELECT 1 FROM cargo_fin.job_closure c WHERE c.tenant_id = j.tenant_id AND c.job_id = j.job_id
         AND c.closure_no = last.closure_no AND c.xmin = pg_current_xact_id()::xid)) THEN
    RAISE EXCEPTION 'cargo_fin: freight job %/% is % but its last closure is %', j.tenant_id, j.job_id, j.state, coalesce(last.kind, 'none')
      USING ERRCODE = 'check_violation', CONSTRAINT = 'freight_job_closure_state';
  END IF;
  IF j.state = 'CLOSED' AND (
       NOT EXISTS (SELECT 1 FROM cargo_fin.job_recognition r WHERE r.tenant_id = j.tenant_id AND r.job_id = j.job_id)
       OR EXISTS (SELECT 1 FROM cargo_fin.charge_side_version v WHERE v.tenant_id = j.tenant_id AND v.job_id = j.job_id AND v.side = 'SELL'
         AND v.status <> 'INVOICED' AND v.amount_minor <> 0 AND v.version_no = (SELECT max(w.version_no) FROM cargo_fin.charge_side_version w WHERE w.tenant_id = v.tenant_id
           AND w.job_id = v.job_id AND w.line_no = v.line_no AND w.side = 'SELL'))
       OR EXISTS (SELECT 1 FROM cargo_fin.charge_side_version v WHERE v.tenant_id = j.tenant_id AND v.job_id = j.job_id AND v.side = 'COST'
         AND v.status <> 'RELEASED' AND v.version_no = (SELECT max(w.version_no) FROM cargo_fin.charge_side_version w WHERE w.tenant_id = v.tenant_id
           AND w.job_id = v.job_id AND w.line_no = v.line_no AND w.side = 'COST')
         AND NOT EXISTS (SELECT 1 FROM cargo_fin.creditor_invoice_match m JOIN cargo_fin.creditor_invoice i ON i.tenant_id = m.tenant_id AND i.invoice_id = m.invoice_id
           WHERE m.tenant_id = v.tenant_id AND m.target_kind = 'JOB_COST' AND m.job_id = v.job_id AND m.target_line = v.line_no AND m.final
             AND i.state <> 'CANCELLED'))
       -- 十之二 2: no invoice matched to its costs disputed or awaiting a variance approval
       OR EXISTS (SELECT 1 FROM cargo_fin.creditor_invoice_match m JOIN cargo_fin.creditor_invoice i ON i.tenant_id = m.tenant_id AND i.invoice_id = m.invoice_id
         WHERE m.tenant_id = j.tenant_id AND m.target_kind = 'JOB_COST' AND m.job_id = j.job_id
           AND (i.state = 'DISPUTED' OR (i.state <> 'CANCELLED' AND i.approval_required AND i.approved_at IS NULL)))
       -- 十之二 4: no share of the job, used or not, in a pool still open
       OR EXISTS (SELECT 1 FROM cargo_fin.pool_apportionment_share sh JOIN cargo_fin.consol_cost_pool p ON p.tenant_id = sh.tenant_id AND p.pool_id = sh.pool_id
         WHERE sh.tenant_id = j.tenant_id AND sh.job_id = j.job_id AND p.state <> 'CLOSED')) THEN
    RAISE EXCEPTION 'cargo_fin: freight job %/% is closed without its recognition date, a sell side invoiced, a cost side settled or its pools closed', j.tenant_id, j.job_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'freight_job_closable';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER freight_job_closure_consistent AFTER UPDATE ON cargo_fin.freight_job
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_job_closure_at_commit();
CREATE CONSTRAINT TRIGGER job_closure_consistent AFTER INSERT ON cargo_fin.job_closure
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_job_closure_at_commit();

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['job_recognition','job_closure'] LOOP
    EXECUTE format('ALTER TABLE cargo_fin.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_fin.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format('CREATE POLICY tenant_isolation ON cargo_fin.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl);
  END LOOP;
END $rls$;
