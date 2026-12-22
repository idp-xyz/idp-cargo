-- IDP-Cargo FIN (V2.163) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Accounting periods, posting keys and posting instructions (验收标准_阶段8_费用余下与后台作业.md 十一; the owner's
-- thirty-ninth decision 3 and 4):
--   * a legal entity's accounting periods, a month each: opened in order (the first any month, then the month after the
--     latest), closed in order (every earlier month closed first), never reopened; the time is the database's;
--   * posting keys: a charge code's revenue or cost key ("REVENUE:<code>", "COST:<code>", the code as FIN writes it), or
--     the legal entity's receivable, payable, suspense, deferred revenue or deferred cost key, versioned, the latest
--     counting;
--   * posting instructions: one per source (a debit note, a credit note, a creditor invoice's final match, a job's
--     revenue recognition, a pool's closing balance), with their lines, kept as written; their statuses after them,
--     forward only (PENDING, SENT with the open period it posts in, ACKNOWLEDGED or REJECTED with the ERP's answer).
-- After the review (验收标准 十一之二): a legal entity's periods, its instructions recorded SENT and its jobs' closes and
-- reopenings take one lock of the legal entity's periods; a month with an instruction SENT and not answered is not
-- closed; a job is not closed in a closed month, nor reopened when its close's month is closed; the first month is not
-- after the current one; an instruction's lines are written with it, its time stamped by the database.
-- The tables of 000001 to 000030 are not changed, apart from the kinds a command receipt names and a trigger on
-- job_closure.

-- the lock of a legal entity's periods
CREATE FUNCTION cargo_fin.lock_periods(tenant text, entity text) RETURNS void LANGUAGE sql AS $fn$
  SELECT pg_advisory_xact_lock(hashtext('cargo_fin.accounting_period:' || tenant || ':' || entity))
$fn$;

-- the month of a business time, in UTC+8 (the platform's day for now, 待会计确认)
CREATE FUNCTION cargo_fin.local_month(at timestamptz) RETURNS text LANGUAGE sql STABLE AS $fn$
  SELECT to_char(at AT TIME ZONE 'Asia/Shanghai', 'YYYY-MM')
$fn$;

CREATE TABLE cargo_fin.accounting_period (
 tenant_id text NOT NULL,
 legal_entity_id text NOT NULL CHECK (length(btrim(legal_entity_id)) BETWEEN 1 AND 128),
 period char(7) NOT NULL CHECK (period ~ '^[0-9]{4}-(0[1-9]|1[0-2])$'),
 state text NOT NULL CHECK (state IN ('OPEN','CLOSED')),
 opened_by text NOT NULL CHECK (length(btrim(opened_by)) > 0),
 opened_at timestamptz NOT NULL,
 closed_by text CHECK (length(btrim(closed_by)) > 0),
 closed_at timestamptz,
 PRIMARY KEY (tenant_id, legal_entity_id, period),
 CONSTRAINT accounting_period_closed CHECK ((state = 'CLOSED') = (closed_at IS NOT NULL) AND (closed_at IS NULL) = (closed_by IS NULL))
);

CREATE FUNCTION cargo_fin.check_accounting_period() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  latest text;
BEGIN
  IF TG_OP = 'INSERT' THEN
    PERFORM cargo_fin.lock_periods(NEW.tenant_id, NEW.legal_entity_id); -- one legal entity's periods at a time
    SELECT max(period) INTO latest FROM cargo_fin.accounting_period WHERE tenant_id = NEW.tenant_id AND legal_entity_id = NEW.legal_entity_id;
    IF NEW.state <> 'OPEN' OR (latest IS NOT NULL AND NEW.period <> to_char(to_date(latest, 'YYYY-MM') + interval '1 month', 'YYYY-MM'))
       OR (latest IS NULL AND NEW.period > cargo_fin.local_month(now())) THEN
      RAISE EXCEPTION 'cargo_fin: period % of %/% is opened after %, the month after', NEW.period, NEW.tenant_id, NEW.legal_entity_id, latest
        USING ERRCODE = 'check_violation', CONSTRAINT = 'accounting_period_next';
    END IF;
    NEW.opened_at := now();
    RETURN NEW;
  END IF;
  PERFORM cargo_fin.lock_periods(OLD.tenant_id, OLD.legal_entity_id);
  IF TG_OP = 'UPDATE' AND OLD.state = 'OPEN' AND EXISTS (SELECT 1 FROM cargo_fin.posting_instruction i
       JOIN LATERAL (SELECT x.status, x.period FROM cargo_fin.posting_instruction_status x WHERE x.tenant_id = i.tenant_id
         AND x.instruction_id = i.instruction_id ORDER BY x.status_no DESC LIMIT 1) s ON true
       WHERE i.tenant_id = OLD.tenant_id AND i.legal_entity_id = OLD.legal_entity_id AND s.status = 'SENT' AND s.period = OLD.period) THEN
    RAISE EXCEPTION 'cargo_fin: period % of %/% has instructions sent in it awaiting the ERP''s answer', OLD.period, OLD.tenant_id, OLD.legal_entity_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'accounting_period_awaiting';
  END IF;
  IF TG_OP = 'DELETE' OR OLD.state <> 'OPEN' OR NEW.state <> 'CLOSED'
     OR to_jsonb(OLD) - ARRAY['state','closed_by','closed_at'] IS DISTINCT FROM to_jsonb(NEW) - ARRAY['state','closed_by','closed_at']
     OR EXISTS (SELECT 1 FROM cargo_fin.accounting_period p WHERE p.tenant_id = OLD.tenant_id AND p.legal_entity_id = OLD.legal_entity_id
       AND p.period < OLD.period AND p.state = 'OPEN') THEN
    RAISE EXCEPTION 'cargo_fin: period % of %/% is only closed, once, after the months before it', OLD.period, OLD.tenant_id, OLD.legal_entity_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'accounting_period_close';
  END IF;
  NEW.closed_at := now();
  RETURN NEW;
END $fn$;
CREATE TRIGGER accounting_period_checked BEFORE INSERT OR UPDATE OR DELETE ON cargo_fin.accounting_period
  FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_accounting_period();

CREATE TABLE cargo_fin.posting_key (
 tenant_id text NOT NULL,
 legal_entity_id text NOT NULL CHECK (length(btrim(legal_entity_id)) BETWEEN 1 AND 128),
 subject text NOT NULL CHECK (subject ~ '^(@(RECEIVABLE|PAYABLE|SUSPENSE|DEFERRED_REVENUE|DEFERRED_COST)|(REVENUE|COST):\S(.{0,62}\S)?)$'),
 version_no integer NOT NULL CHECK (version_no > 0),
 posting_key text NOT NULL CHECK (posting_key ~ '^[A-Za-z0-9._-]{1,64}$'),
 set_by text NOT NULL CHECK (length(btrim(set_by)) > 0),
 set_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, legal_entity_id, subject, version_no)
);
CREATE TRIGGER posting_key_immutable BEFORE UPDATE OR DELETE ON cargo_fin.posting_key FOR EACH ROW EXECUTE FUNCTION cargo_fin.reject_row_change();

CREATE TABLE cargo_fin.posting_instruction (
 tenant_id text NOT NULL,
 instruction_id text NOT NULL CHECK (instruction_id ~ '^PI-[0-9a-f]{32}$'),
 legal_entity_id text NOT NULL,
 kind text NOT NULL CHECK (kind IN ('AR_INVOICE','AR_CREDIT','AP_MATCH','REVENUE_RECOGNITION','POOL_BALANCE')),
 source_ref text NOT NULL CHECK (length(btrim(source_ref)) BETWEEN 1 AND 256),
 business_date date NOT NULL,
 functional_currency char(3) NOT NULL,
 created_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, instruction_id),
 UNIQUE (tenant_id, kind, source_ref)
);
CREATE TABLE cargo_fin.posting_instruction_line (
 tenant_id text NOT NULL,
 instruction_id text NOT NULL,
 line_no integer NOT NULL CHECK (line_no > 0),
 subject text NOT NULL CHECK (subject ~ '^(@(RECEIVABLE|PAYABLE|SUSPENSE|DEFERRED_REVENUE|DEFERRED_COST)|(REVENUE|COST):\S(.{0,62}\S)?)$'),
 posting_key text NOT NULL CHECK (posting_key ~ '^[A-Za-z0-9._-]{1,64}$'),
 side text NOT NULL CHECK (side IN ('DEBIT','CREDIT')),
 amount_minor bigint NOT NULL CHECK (amount_minor > 0),
 currency char(3) NOT NULL,
 functional_minor bigint NOT NULL CHECK (functional_minor > 0),
 reference text CHECK (length(btrim(reference)) BETWEEN 1 AND 256),
 PRIMARY KEY (tenant_id, instruction_id, line_no),
 FOREIGN KEY (tenant_id, instruction_id) REFERENCES cargo_fin.posting_instruction (tenant_id, instruction_id)
);
CREATE TABLE cargo_fin.posting_instruction_status (
 tenant_id text NOT NULL,
 instruction_id text NOT NULL,
 status_no integer NOT NULL CHECK (status_no > 0),
 status text NOT NULL CHECK (status IN ('PENDING','SENT','ACKNOWLEDGED','REJECTED')),
 period char(7) CHECK (period ~ '^[0-9]{4}-(0[1-9]|1[0-2])$'),
 erp_reference text CHECK (length(btrim(erp_reference)) BETWEEN 1 AND 256),
 reason text CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
 recorded_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id, instruction_id, status_no),
 FOREIGN KEY (tenant_id, instruction_id) REFERENCES cargo_fin.posting_instruction (tenant_id, instruction_id),
 CONSTRAINT posting_status_period CHECK ((status = 'PENDING') = (period IS NULL)),
 CONSTRAINT posting_status_answer CHECK ((status = 'REJECTED') = (reason IS NOT NULL) AND (status = 'ACKNOWLEDGED') = (erp_reference IS NOT NULL))
);
-- an instruction is stamped by the database; its lines are written in the transaction that wrote it
CREATE FUNCTION cargo_fin.check_posting_written() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF TG_TABLE_NAME = 'posting_instruction' THEN
    NEW.created_at := now();
    RETURN NEW;
  END IF;
  PERFORM 1 FROM cargo_fin.posting_instruction i WHERE i.tenant_id = NEW.tenant_id AND i.instruction_id = NEW.instruction_id
    AND i.xmin = pg_current_xact_id()::xid;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'cargo_fin: line % of instruction %/% is written with the instruction', NEW.line_no, NEW.tenant_id, NEW.instruction_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'posting_line_with_instruction';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER posting_instruction_stamped BEFORE INSERT ON cargo_fin.posting_instruction FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_posting_written();
CREATE TRIGGER posting_instruction_line_written BEFORE INSERT ON cargo_fin.posting_instruction_line FOR EACH ROW
  EXECUTE FUNCTION cargo_fin.check_posting_written();

DO $immutable$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['posting_instruction','posting_instruction_line','posting_instruction_status'] LOOP
    EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON cargo_fin.%I FOR EACH ROW EXECUTE FUNCTION cargo_fin.reject_row_change()', tbl || '_immutable', tbl);
  END LOOP;
END $immutable$;

-- the statuses: PENDING first, then SENT in an open period of the instruction's legal entity, then ACKNOWLEDGED or
-- REJECTED in that period; stamped by the database
CREATE FUNCTION cargo_fin.check_posting_status() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  last cargo_fin.posting_instruction_status;
  entity text;
BEGIN
  -- one instruction's statuses at a time (an advisory lock: the application role updates no instruction, so it cannot
  -- lock its row)
  PERFORM pg_advisory_xact_lock(hashtext('cargo_fin.posting_instruction:' || NEW.tenant_id || ':' || NEW.instruction_id));
  SELECT legal_entity_id INTO entity FROM cargo_fin.posting_instruction WHERE tenant_id = NEW.tenant_id AND instruction_id = NEW.instruction_id;
  PERFORM cargo_fin.lock_periods(NEW.tenant_id, entity); -- a month is not closed while an instruction is sent in it
  SELECT * INTO last FROM cargo_fin.posting_instruction_status WHERE tenant_id = NEW.tenant_id AND instruction_id = NEW.instruction_id
    ORDER BY status_no DESC LIMIT 1;
  IF NEW.status_no <> coalesce(last.status_no, 0) + 1
     OR (last.status IS NULL AND NEW.status <> 'PENDING')
     OR (last.status = 'PENDING' AND NEW.status <> 'SENT')
     OR (last.status = 'SENT' AND (NEW.status NOT IN ('ACKNOWLEDGED','REJECTED') OR NEW.period IS DISTINCT FROM last.period))
     OR last.status IN ('ACKNOWLEDGED','REJECTED')
     OR (NEW.status = 'SENT' AND NOT EXISTS (SELECT 1 FROM cargo_fin.accounting_period p WHERE p.tenant_id = NEW.tenant_id AND p.legal_entity_id = entity
       AND p.period = NEW.period AND p.state = 'OPEN')) THEN
    RAISE EXCEPTION 'cargo_fin: status % of instruction %/% follows the last, sent in an open period', NEW.status, NEW.tenant_id, NEW.instruction_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'posting_status_next';
  END IF;
  NEW.recorded_at := now();
  RETURN NEW;
END $fn$;
CREATE TRIGGER posting_instruction_status_checked BEFORE INSERT ON cargo_fin.posting_instruction_status
  FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_posting_status();

-- at commit: an instruction balances (its debits and credits equal in the functional currency) and starts PENDING
CREATE FUNCTION cargo_fin.check_posting_instruction_at_commit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  debits bigint;
  credits bigint;
BEGIN
  -- summed apart, not with a CASE inside the IF (plpgsql reads an IF's condition up to the first THEN)
  SELECT coalesce(sum(l.functional_minor) FILTER (WHERE l.side = 'DEBIT'), 0), coalesce(sum(l.functional_minor) FILTER (WHERE l.side = 'CREDIT'), 0)
    INTO debits, credits FROM cargo_fin.posting_instruction_line l WHERE l.tenant_id = NEW.tenant_id AND l.instruction_id = NEW.instruction_id;
  IF debits = 0 OR debits <> credits
     OR NOT EXISTS (SELECT 1 FROM cargo_fin.posting_instruction_status s WHERE s.tenant_id = NEW.tenant_id AND s.instruction_id = NEW.instruction_id
       AND s.status_no = 1) THEN
    RAISE EXCEPTION 'cargo_fin: instruction %/% balances and starts PENDING', NEW.tenant_id, NEW.instruction_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'posting_instruction_consistent';
  END IF;
  RETURN NULL;
END $fn$;
CREATE CONSTRAINT TRIGGER posting_instruction_consistent AFTER INSERT ON cargo_fin.posting_instruction
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_posting_instruction_at_commit();

-- a job is not closed in a closed month of its legal entity, nor reopened when the month of its last close is closed
CREATE FUNCTION cargo_fin.check_job_closure_period() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  entity text;
  month text;
BEGIN
  SELECT legal_entity_id INTO entity FROM cargo_fin.freight_job WHERE tenant_id = NEW.tenant_id AND job_id = NEW.job_id;
  PERFORM cargo_fin.lock_periods(NEW.tenant_id, entity);
  IF NEW.kind = 'CLOSE' THEN
    month := cargo_fin.local_month(NEW.recorded_at);
  ELSE
    SELECT cargo_fin.local_month(c.recorded_at) INTO month FROM cargo_fin.job_closure c WHERE c.tenant_id = NEW.tenant_id AND c.job_id = NEW.job_id
      AND c.kind = 'CLOSE' ORDER BY c.closure_no DESC LIMIT 1;
  END IF;
  IF EXISTS (SELECT 1 FROM cargo_fin.accounting_period p WHERE p.tenant_id = NEW.tenant_id AND p.legal_entity_id = entity AND p.period = month
       AND p.state = 'CLOSED') THEN
    RAISE EXCEPTION 'cargo_fin: job %/% is not closed or reopened in %, a closed month', NEW.tenant_id, NEW.job_id, month
      USING ERRCODE = 'check_violation', CONSTRAINT = 'job_closure_period';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER job_closure_period_checked BEFORE INSERT ON cargo_fin.job_closure FOR EACH ROW EXECUTE FUNCTION cargo_fin.check_job_closure_period();

-- the commands' receipts name the new subjects
ALTER TABLE cargo_fin.command_receipt DROP CONSTRAINT command_receipt_result_type_check,
  ADD CONSTRAINT command_receipt_result_type_check
    CHECK (result_type IN ('FinancePolicy','FreightJob','CreditAccount','BillingProfile','DebtorReceipt','ConsolCostPool','CreditorInvoice',
      'CreditorPayment','FapiaoRecord','FinSettings','CostReviewRequest','CostReviewResolution','AfterTheFactReview',
      'AccountingPeriod','PostingKey','PostingInstruction'));

CREATE INDEX posting_instruction_status_latest ON cargo_fin.posting_instruction_status (tenant_id, instruction_id, status_no DESC);

DO $rls$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['accounting_period','posting_key','posting_instruction','posting_instruction_line','posting_instruction_status'] LOOP
    EXECUTE format('ALTER TABLE cargo_fin.%I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE cargo_fin.%I FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format('CREATE POLICY tenant_isolation ON cargo_fin.%I USING (tenant_id = current_setting(''app.tenant_id'',true)) WITH CHECK (tenant_id = current_setting(''app.tenant_id'',true))', tbl);
  END LOOP;
END $rls$;
