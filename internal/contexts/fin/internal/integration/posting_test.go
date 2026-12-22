//go:build integration

package integration

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// 验收标准_阶段8_费用余下与后台作业.md 十一 (V2.163): a legal entity's months open in order and close in order, not while an
// instruction sent in them awaits the ERP's answer, never again; a posting key per subject, by version; an instruction
// per source, written of FIN's events, refused while a subject has no key, the difference only once a job's recognition
// is posted; sent in the month of its date when open, else the first open month after; answered once; a job closed in
// a closed month is not reopened; and the database refuses what FIN refuses.
func TestPostingInstructionsOnPostgres(t *testing.T) {
	a := creditorWorld(t)
	ctx, f := a.ctx, a.fixture
	first := time.Date(a.at.Year(), a.at.Month(), 1, 0, 0, 0, 0, time.UTC)
	p1, p2, p3 := first.AddDate(0, -1, 0).Format("2006-01"), first.Format("2006-01"), first.AddDate(0, 1, 0).Format("2006-01")
	openPeriod := func(p string) error {
		_, err := f.module.OpenAccountingPeriod(ctx, api.OpenAccountingPeriod{CommandID: "open-" + p, TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE",
			Period: p, OccurredAt: a.hours(1)})
		return err
	}
	closePeriod := func(command, p string) error {
		_, err := f.module.CloseAccountingPeriod(ctx, api.CloseAccountingPeriod{CommandID: command, TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE",
			Period: p, OccurredAt: a.hours(1)})
		return err
	}
	a.must(api.Receipt{}, openPeriod(p1))
	if err := openPeriod(p3); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "the next period of LE is "+p2) {
		t.Fatalf("a month skipped: %v", err)
	}
	a.must(api.Receipt{}, openPeriod(p2))
	a.must(api.Receipt{}, openPeriod(p3))
	if err := closePeriod("close-p2-early", p2); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), p1+" of LE is open") {
		t.Fatalf("a month closed before the one before it: %v", err)
	}

	// JOB-E: a trucking cost matched final by the trucker's invoice
	f.w.mu.Lock()
	f.w.drivers["SH-E"] = withShipment(f.w.drivers["SH-A"], "SH-E")
	f.w.mu.Unlock()
	a.must(f.module.OpenFreightJob(ctx, api.OpenFreightJob{CommandID: "open-e", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-E", ShipmentID: "SH-E",
		OccurredAt: a.hours(1)}))
	a.must(f.module.RecordChargeLine(ctx, api.RecordChargeLine{CommandID: "trucking-e", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-E", ExpectedRevision: 1,
		ChargeCode: "TRUCKING", Cost: &api.ChargeSide{PartyID: "trucker", Amount: cny(50_000)}, Reason: "trucking", OccurredAt: a.hours(1)}))
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-E", "trucker", "TR-E", 3, "CNY", line("TRUCKING", 50_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-E", "ap-1", 3, onJob("JOB-E", 1, 1, 50_000, true))))
	generate := func(command, event, subject string, version int) (api.Receipt, error) {
		return f.module.GeneratePostingInstructions(ctx, api.GeneratePostingInstructions{CommandID: command, TenantID: f.tenant, ActorID: "worker",
			EventType: event, SubjectID: subject, Version: version, OccurredAt: a.hours(4)})
	}
	if _, err := generate("gen-ap-1", api.CreditorInvoiceMatched, "CI-E", 1); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "FIN_POSTING_KEY_MISSING") || !strings.Contains(err.Error(), "@DEFERRED_COST, @PAYABLE") {
		t.Fatalf("no posting keys: %v", err)
	}
	setKey := func(subject, key string) api.Receipt {
		return a.must(f.module.SetPostingKey(ctx, api.SetPostingKey{CommandID: "key-" + subject + "-" + key, TenantID: f.tenant, ActorID: "fm-1",
			LegalEntityID: "LE", Subject: subject, PostingKey: key, OccurredAt: a.hours(2)}))
	}
	for subject, key := range map[string]string{"@RECEIVABLE": "1122", "@PAYABLE": "2202", "@DEFERRED_REVENUE": "2203", "@DEFERRED_COST": "1405",
		"@SUSPENSE": "1901", "REVENUE:TRUCKING": "6001.03", "COST:TRUCKING": "6401.03"} {
		setKey(subject, key)
	}
	if r := setKey("@PAYABLE", "2202.01"); r.Version != 2 {
		t.Fatalf("the payable key's second version: %+v", r)
	}
	if _, err := f.module.SetPostingKey(ctx, api.SetPostingKey{CommandID: "key-bad", TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE",
		Subject: "trucking:cost", PostingKey: "6401", OccurredAt: a.hours(2)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a subject not a charge code's: %v", err)
	}
	keys, err := f.module.ListPostingKeys(ctx, api.ListPostingKeys{TenantID: f.tenant, LegalEntityID: "LE"})
	if err != nil || len(keys) != 7 {
		t.Fatalf("the keys: %+v %v", keys, err)
	}

	ap := a.must(generate("gen-ap-2", api.CreditorInvoiceMatched, "CI-E", 1))
	if again := a.must(generate("gen-ap-3", api.CreditorInvoiceMatched, "CI-E", 1)); ap.Notice == "" || again.Notice != "" {
		t.Fatalf("the invoice's instruction once: %q then %q", ap.Notice, again.Notice)
	}
	instruction := func(id string) api.PostingInstruction {
		t.Helper()
		in, err := f.module.GetPostingInstruction(ctx, api.GetPostingInstruction{TenantID: f.tenant, InstructionID: id})
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	in := instruction(ap.Notice)
	if in.Kind != "AP_MATCH" || in.SourceRef != "ap:CI-E:matched" || in.BusinessDate != a.day(3) || in.Status != api.PostingPending || len(in.Lines) != 2 ||
		in.Lines[0].Subject != "@DEFERRED_COST" || in.Lines[0].Side != "DEBIT" || in.Lines[0].PostingKey != "1405" || in.Lines[0].Functional != cny(50_000) ||
		in.Lines[1].Subject != "@PAYABLE" || in.Lines[1].Side != "CREDIT" || in.Lines[1].PostingKey != "2202.01" || in.Lines[1].Reference != "TR-E" {
		t.Fatalf("the invoice's instruction: %+v", in)
	}

	// the recognition moves the matched cost from deferred; the close posts the difference, none here
	a.must(f.module.RecordRevenueRecognition(ctx, api.RecordRevenueRecognition{CommandID: "rec-e", TenantID: f.tenant, ActorID: "worker", JobID: "JOB-E",
		ExpectedRevision: a.job("JOB-E").Revision, RecognizedOn: a.day(4), OccurredAt: a.hours(4)}))
	rec := a.must(generate("gen-rec-e", api.RevenueRecognitionRecorded, "JOB-E", 1))
	if r := instruction(rec.Notice); r.Kind != "REVENUE_RECOGNITION" || r.BusinessDate != a.day(4) || len(r.Lines) != 2 || r.Lines[0].Subject != "@DEFERRED_COST" ||
		r.Lines[0].Side != "CREDIT" || r.Lines[1].Subject != "COST:TRUCKING" || r.Lines[1].Side != "DEBIT" || r.Lines[1].Functional != cny(50_000) {
		t.Fatalf("the recognition: %+v", r)
	}
	a.must(f.module.CloseFreightJob(ctx, api.CloseFreightJob{CommandID: "close-e", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-E",
		ExpectedRevision: a.job("JOB-E").Revision, OccurredAt: a.hours(6)}))
	if r := a.must(generate("gen-close-e", api.FreightJobClosed, "JOB-E", 1)); r.Notice != "" {
		t.Fatalf("nothing new at the close: %+v", r)
	}

	// sending: the month of the date, answered once
	send := func(id string) (api.PostingInstruction, error) {
		return f.module.SendPostingInstruction(ctx, api.SendPostingInstruction{CommandID: "send-" + id, TenantID: f.tenant, ActorID: "worker", InstructionID: id,
			OccurredAt: a.hours(7)})
	}
	answer := func(command, id string, posted bool, reference, reason string) error {
		_, err := f.module.AnswerPostingInstruction(ctx, api.AnswerPostingInstruction{CommandID: command, TenantID: f.tenant, ActorID: "worker", InstructionID: id,
			Acknowledged: posted, ERPReference: reference, Reason: reason, OccurredAt: a.hours(7)})
		return err
	}
	sent, err := send(ap.Notice)
	if err != nil || sent.Status != api.PostingSent || sent.Period != a.day(3)[:7] {
		t.Fatalf("sent: %+v %v", sent, err)
	}
	if again, err := send(ap.Notice); err != nil || again.Period != sent.Period || again.StatusNo != 2 {
		t.Fatalf("sent again: %+v %v", again, err)
	}
	if err = answer("answer-ap", ap.Notice, true, "", ""); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an acknowledgement without a reference: %v", err)
	}
	a.must(api.Receipt{}, answer("answer-ap", ap.Notice, true, "ERP-2026-0001", ""))
	a.must(api.Receipt{}, answer("answer-ap-again", ap.Notice, true, "ERP-2026-0001", ""))
	if err = answer("answer-ap-reject", ap.Notice, false, "", "late"); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an acknowledged instruction rejected: %v", err)
	}
	if in = instruction(ap.Notice); in.Status != api.PostingAcknowledged || in.ERPReference != "ERP-2026-0001" || in.StatusNo != 3 {
		t.Fatalf("acknowledged: %+v", in)
	}
	sentRec, err := send(rec.Notice)
	if err != nil {
		t.Fatal(err)
	}
	// the months up to the recognition's: one awaiting the ERP's answer is not closed; answered, it is
	for _, p := range []string{p1, p2, p3} {
		if p > sentRec.Period {
			break
		}
		if p == sentRec.Period {
			if err = closePeriod("close-"+p+"-waiting", p); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "await the ERP's answer") {
				t.Fatalf("a month with an instruction awaiting the answer closed: %v", err)
			}
			raw := func(name, want string, statement string) {
				t.Helper()
				err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
					_, err := e.Exec(ctx, statement, f.tenant)
					return err
				})
				if code, constraint := sqlState(err); code+" "+constraint != want {
					t.Errorf("%s: %v, want %q", name, err, want)
				}
			}
			raw("a month closed with an instruction awaiting the answer", "23514 accounting_period_awaiting", `UPDATE cargo_fin.accounting_period
                SET state='CLOSED', closed_by='sql', closed_at=now() WHERE tenant_id=$1 AND legal_entity_id='LE' AND period='`+p+`'`)
			a.must(api.Receipt{}, answer("answer-rec", rec.Notice, false, "", "the cost centre is closed"))
		}
		a.must(api.Receipt{}, closePeriod("close-"+p, p))
	}
	if r := instruction(rec.Notice); r.Status != api.PostingRejected || r.Reason != "the cost centre is closed" {
		t.Fatalf("rejected: %+v", r)
	}
	periods, err := f.module.ListAccountingPeriods(ctx, api.ListAccountingPeriods{TenantID: f.tenant, LegalEntityID: "LE"})
	if err != nil || len(periods) != 3 || periods[0].State != api.PeriodClosed || periods[0].ClosedBy != "fm-1" || periods[0].ClosedAt == nil {
		t.Fatalf("the periods: %+v %v", periods, err)
	}

	// a job closed in a closed month is not reopened
	closedIn := a.hours(6).In(time.FixedZone("UTC+8", 8*3600)).Format("2006-01")
	for _, p := range []string{p1, p2, p3} {
		if p <= closedIn && p > sentRec.Period {
			a.must(api.Receipt{}, closePeriod("close-"+p+"-for-reopen", p))
		}
	}
	if _, err = f.module.ReopenFreightJob(ctx, api.ReopenFreightJob{CommandID: "reopen-e", TenantID: f.tenant, ActorID: "fm-1", JobID: "JOB-E",
		ExpectedRevision: a.job("JOB-E").Revision, Reason: "a late invoice", OccurredAt: a.hours(8)}); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "FIN_PERIOD_CLOSED") {
		t.Fatalf("a job closed in a closed month reopened: %v", err)
	}

	// no open month for an instruction's date or after: it waits
	if closedIn < p3 {
		a.must(api.Receipt{}, closePeriod("close-"+p3+"-last", p3))
	}
	// JOB-F (open): its trucker's invoice matched, then disputed and cancelled: the cancellation reverses the payable
	f.w.mu.Lock()
	f.w.drivers["SH-F"] = withShipment(f.w.drivers["SH-A"], "SH-F")
	f.w.mu.Unlock()
	a.must(f.module.OpenFreightJob(ctx, api.OpenFreightJob{CommandID: "open-f", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-F", ShipmentID: "SH-F",
		OccurredAt: a.hours(1)}))
	a.must(f.module.RecordChargeLine(ctx, api.RecordChargeLine{CommandID: "trucking-f", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-F", ExpectedRevision: 1,
		ChargeCode: "TRUCKING", Cost: &api.ChargeSide{PartyID: "trucker", Amount: cny(20_000)}, Reason: "trucking", OccurredAt: a.hours(1)}))
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-F", "trucker", "TR-F", 8, "CNY", line("TRUCKING", 20_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-F", "ap-1", 8, onJob("JOB-F", 1, 1, 20_000, true))))
	a.must(f.module.DisputeCreditorInvoice(ctx, api.DisputeCreditorInvoice{CommandID: "dispute-f", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-F",
		ExpectedRevision: a.invoice("CI-F").Revision, Reason: "wrong rate", OccurredAt: a.hours(9)}))
	a.must(f.module.CancelCreditorInvoice(ctx, api.CancelCreditorInvoice{CommandID: "cancel-f", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-F",
		ExpectedRevision: a.invoice("CI-F").Revision, Reason: "entered twice", OccurredAt: a.hours(9), Kind: api.CancelDataCorrection}))
	// delivered late: the matched event after the cancellation writes nothing, as the invoice no longer posts; the
	// cancellation then reverses nothing
	if r := a.must(generate("gen-ap-f-late", api.CreditorInvoiceMatched, "CI-F", 1)); r.Notice != "" {
		t.Fatalf("a cancelled invoice's match posted: %+v", r)
	}
	if r := a.must(generate("gen-ap-f-cancel-first", api.CreditorInvoiceCancelled, "CI-F", 0)); r.Notice != "" {
		t.Fatalf("a cancellation of nothing posted: %+v", r)
	}
	// in order on JOB-G's invoice: matched, then cancelled
	f.w.mu.Lock()
	f.w.drivers["SH-G"] = withShipment(f.w.drivers["SH-A"], "SH-G")
	f.w.mu.Unlock()
	a.must(f.module.OpenFreightJob(ctx, api.OpenFreightJob{CommandID: "open-g", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-G", ShipmentID: "SH-G",
		OccurredAt: a.hours(1)}))
	a.must(f.module.RecordChargeLine(ctx, api.RecordChargeLine{CommandID: "trucking-g", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-G", ExpectedRevision: 1,
		ChargeCode: "TRUCKING", Cost: &api.ChargeSide{PartyID: "trucker", Amount: cny(20_000)}, Reason: "trucking", OccurredAt: a.hours(1)}))
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-G", "trucker", "TR-G", 8, "CNY", line("TRUCKING", 20_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-G", "ap-1", 8, onJob("JOB-G", 1, 1, 20_000, true))))
	matchedG := a.must(generate("gen-ap-g", api.CreditorInvoiceMatched, "CI-G", 1))
	a.must(f.module.DisputeCreditorInvoice(ctx, api.DisputeCreditorInvoice{CommandID: "dispute-g", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-G",
		ExpectedRevision: a.invoice("CI-G").Revision, Reason: "wrong rate", OccurredAt: a.hours(9)}))
	a.must(f.module.CancelCreditorInvoice(ctx, api.CancelCreditorInvoice{CommandID: "cancel-g", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-G",
		ExpectedRevision: a.invoice("CI-G").Revision, Reason: "entered twice", OccurredAt: a.hours(9), Kind: api.CancelDataCorrection}))
	reversal := a.must(generate("gen-ap-cancel", api.CreditorInvoiceCancelled, "CI-G", 0))
	if r := instruction(reversal.Notice); r.SourceRef != "ap:CI-G:cancelled" || len(r.Lines) != 2 || r.Lines[0].Subject != "@DEFERRED_COST" ||
		r.Lines[0].Side != "CREDIT" || r.Lines[1].Subject != "@PAYABLE" || r.Lines[1].Side != "DEBIT" {
		t.Fatalf("the cancellation's reversal: %+v", r)
	}
	if _, err = send(reversal.Notice); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "FIN_NO_OPEN_PERIOD") {
		t.Fatalf("no month open: %v", err)
	}
	// the rejected recognition, issued again under the keys now: it counts as posted, the rejected one does not
	setKey("COST:TRUCKING", "6401.09")
	reissued := a.must(f.module.ReissuePostingInstruction(ctx, api.ReissuePostingInstruction{CommandID: "reissue-rec", TenantID: f.tenant, ActorID: "fm-1",
		InstructionID: rec.Notice, OccurredAt: a.hours(10)}))
	if r := instruction(reissued.Notice); r.SourceRef != "job:JOB-E:R1:re1" || r.Status != api.PostingPending || len(r.Lines) != 2 ||
		r.Lines[1].PostingKey != "6401.09" || r.Lines[1].Side != "DEBIT" || r.Lines[1].Functional != cny(50_000) {
		t.Fatalf("issued again: %+v", r)
	}
	if r := instruction(rec.Notice); r.Status != api.PostingRejected || !r.Reissued {
		t.Fatalf("the rejected one: %+v", r)
	}
	if _, err = f.module.ReissuePostingInstruction(ctx, api.ReissuePostingInstruction{CommandID: "reissue-ap", TenantID: f.tenant, ActorID: "fm-1",
		InstructionID: ap.Notice, OccurredAt: a.hours(10)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an acknowledged instruction issued again: %v", err)
	}
	pending, err := f.module.ListPostingInstructions(ctx, api.ListPostingInstructions{TenantID: f.tenant, LegalEntityID: "LE", Status: api.PostingPending})
	if err != nil || len(pending) != 3 || pending[0].InstructionID != matchedG.Notice || pending[1].InstructionID != reversal.Notice ||
		pending[2].InstructionID != reissued.Notice {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	if ready, err := f.module.ListPostingInstructions(ctx, api.ListPostingInstructions{TenantID: f.tenant, Sendable: true}); err != nil || len(ready) != 0 {
		t.Fatalf("no month open, none sendable: %+v %v", ready, err)
	}
	if waiting, err := f.module.ListPostingInstructions(ctx, api.ListPostingInstructions{TenantID: f.tenant, WaitingForPeriod: true}); err != nil ||
		len(waiting) != 3 {
		t.Fatalf("all waiting: %+v %v", waiting, err)
	}

	raw := func(name, want string, statements ...string) {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, sql := range statements {
				if _, err := e.Exec(ctx, sql, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		if code, constraint := sqlState(err); code+" "+constraint != want {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	later := first.AddDate(0, 3, 0).Format("2006-01")
	raw("a month opened out of order", "23514 accounting_period_next", `INSERT INTO cargo_fin.accounting_period (tenant_id,legal_entity_id,period,state,opened_by,
        opened_at) VALUES ($1,'LE','`+later+`','OPEN','sql',now())`)
	raw("a closed month opened again", "23514 accounting_period_close", `UPDATE cargo_fin.accounting_period SET state='OPEN', closed_by=NULL, closed_at=NULL
        WHERE tenant_id=$1 AND period='`+p1+`'`)
	raw("a month deleted", "42501 ", `DELETE FROM cargo_fin.accounting_period WHERE tenant_id=$1`)
	raw("a status after the answer", "23514 posting_status_next", `INSERT INTO cargo_fin.posting_instruction_status (tenant_id,instruction_id,status_no,status,
        period,erp_reference,recorded_at) VALUES ($1,'`+ap.Notice+`',4,'ACKNOWLEDGED','`+sent.Period+`','x',now())`)
	raw("a job reopened when the month of its close is closed", "23514 job_closure_period", `INSERT INTO cargo_fin.job_closure (tenant_id,job_id,closure_no,
        kind,reason,recorded_by,recorded_at,entered_at) VALUES ($1,'JOB-E',2,'REOPEN','sql','sql',now(),now())`)
	raw("a line added to an instruction written before", "23514 posting_line_with_instruction", `INSERT INTO cargo_fin.posting_instruction_line (tenant_id,
        instruction_id,line_no,subject,posting_key,side,amount_minor,currency,functional_minor) VALUES ($1,'`+ap.Notice+`',3,'@PAYABLE','K1','CREDIT',1,'CNY',1)`)
	raw("a first month after the current one", "23514 accounting_period_next", `INSERT INTO cargo_fin.accounting_period (tenant_id,legal_entity_id,period,state,
        opened_by,opened_at) VALUES ($1,'LE-2','`+later+`','OPEN','sql',now())`)
	raw("an instruction rewritten", "42501 ", `UPDATE cargo_fin.posting_instruction SET business_date=business_date+1 WHERE tenant_id=$1`)
	const instr = `INSERT INTO cargo_fin.posting_instruction (tenant_id,instruction_id,legal_entity_id,kind,source_ref,business_date,functional_currency,created_at)
        VALUES ($1,'PI-00000000000000000000000000000001','LE','AP_MATCH','sql:1',current_date,'CNY',now())`
	lineSQL := func(no int, subject, side string, amount int) string {
		return `INSERT INTO cargo_fin.posting_instruction_line (tenant_id,instruction_id,line_no,subject,posting_key,side,amount_minor,currency,functional_minor)
            VALUES ($1,'PI-00000000000000000000000000000001',` + strconv.Itoa(no) + `,'` + subject + `','K1','` + side + `',` + strconv.Itoa(amount) + `,'CNY',` + strconv.Itoa(amount) + `)`
	}
	const pendingStatus = `INSERT INTO cargo_fin.posting_instruction_status (tenant_id,instruction_id,status_no,status,recorded_at)
        VALUES ($1,'PI-00000000000000000000000000000001',1,'PENDING',now())`
	raw("an instruction that does not balance", "23514 posting_instruction_consistent", instr, lineSQL(1, "@PAYABLE", "CREDIT", 100), pendingStatus)
	raw("an instruction without its status", "23514 posting_instruction_consistent", instr, lineSQL(1, "@PAYABLE", "CREDIT", 100), lineSQL(2, "@DEFERRED_COST", "DEBIT", 100))
	raw("an instruction sent in a closed month", "23514 posting_status_next", instr, lineSQL(1, "@PAYABLE", "CREDIT", 100), lineSQL(2, "@DEFERRED_COST", "DEBIT", 100),
		pendingStatus, `INSERT INTO cargo_fin.posting_instruction_status (tenant_id,instruction_id,status_no,status,period,recorded_at)
        VALUES ($1,'PI-00000000000000000000000000000001',2,'SENT','`+p1+`',now())`)
	raw("a second instruction of a source", "23505 posting_instruction_tenant_id_kind_source_ref_key", `INSERT INTO cargo_fin.posting_instruction (tenant_id,
        instruction_id,legal_entity_id,kind,source_ref,business_date,functional_currency,created_at) VALUES ($1,'PI-00000000000000000000000000000002','LE',
        'AP_MATCH','ap:CI-E:matched',current_date,'CNY',now())`)
}

// 十一之二 1, after the recheck (N1): a rejected instruction counts as posted until it is issued again, once: an AP match
// rejected and its invoice then cancelled is reversed in full and issued again, so the ERP is given the payable and its
// reversal once each; the to-do lists the rejected instructions not issued again.
func TestARejectedInstructionIsPostedOnce(t *testing.T) {
	a := creditorWorld(t)
	ctx, f := a.ctx, a.fixture
	month := a.hours(3).Format("2006-01")
	a.must(f.module.OpenAccountingPeriod(ctx, api.OpenAccountingPeriod{CommandID: "open", TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE",
		Period: month, OccurredAt: a.hours(1)}))
	if next := a.hours(9).Format("2006-01"); next != month {
		a.must(f.module.OpenAccountingPeriod(ctx, api.OpenAccountingPeriod{CommandID: "open-next", TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE",
			Period: next, OccurredAt: a.hours(1)}))
	}
	for subject, key := range map[string]string{"@PAYABLE": "2202", "@DEFERRED_COST": "1405"} {
		a.must(f.module.SetPostingKey(ctx, api.SetPostingKey{CommandID: "key-" + subject, TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE",
			Subject: subject, PostingKey: key, OccurredAt: a.hours(2)}))
	}
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-R", "trucker", "TR-R", 3, "CNY", line("DELIVERY", 30_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-R", "ap-1", 3, onJob("JOB-B", 1, 1, 30_000, true))))
	generate := func(command, event string) api.Receipt {
		return a.must(f.module.GeneratePostingInstructions(ctx, api.GeneratePostingInstructions{CommandID: command, TenantID: f.tenant, ActorID: "worker",
			EventType: event, SubjectID: "CI-R", OccurredAt: a.hours(4)}))
	}
	matched := generate("gen-matched", api.CreditorInvoiceMatched)
	if _, err := f.module.SendPostingInstruction(ctx, api.SendPostingInstruction{CommandID: "send", TenantID: f.tenant, ActorID: "worker",
		InstructionID: matched.Notice, OccurredAt: a.hours(4)}); err != nil {
		t.Fatal(err)
	}
	a.must(f.module.AnswerPostingInstruction(ctx, api.AnswerPostingInstruction{CommandID: "reject", TenantID: f.tenant, ActorID: "worker",
		InstructionID: matched.Notice, Reason: "the supplier is not set up in the ERP", OccurredAt: a.hours(4)}))
	toReissue := func() []api.PostingInstruction {
		t.Helper()
		got, err := f.module.ListPostingInstructions(ctx, api.ListPostingInstructions{TenantID: f.tenant, ToReissue: true})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := toReissue(); len(got) != 1 || got[0].InstructionID != matched.Notice {
		t.Fatalf("the rejected one to issue again: %+v", got)
	}
	a.must(f.module.DisputeCreditorInvoice(ctx, api.DisputeCreditorInvoice{CommandID: "dispute", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-R",
		ExpectedRevision: a.invoice("CI-R").Revision, Reason: "billed twice", OccurredAt: a.hours(9)}))
	a.must(f.module.CancelCreditorInvoice(ctx, api.CancelCreditorInvoice{CommandID: "cancel", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-R",
		ExpectedRevision: a.invoice("CI-R").Revision, Reason: "billed twice", OccurredAt: a.hours(9), Kind: api.CancelDataCorrection}))
	reversal := generate("gen-cancelled", api.CreditorInvoiceCancelled)
	get := func(id string) api.PostingInstruction {
		t.Helper()
		in, err := f.module.GetPostingInstruction(ctx, api.GetPostingInstruction{TenantID: f.tenant, InstructionID: id})
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	if r := get(reversal.Notice); len(r.Lines) != 2 || r.Lines[0].Subject != "@DEFERRED_COST" || r.Lines[0].Side != "CREDIT" ||
		r.Lines[0].Functional != cny(30_000) {
		t.Fatalf("the rejected match counts: the cancellation reverses it in full: %+v", r)
	}
	again := a.must(f.module.ReissuePostingInstruction(ctx, api.ReissuePostingInstruction{CommandID: "reissue", TenantID: f.tenant, ActorID: "fm-1",
		InstructionID: matched.Notice, OccurredAt: a.hours(10)}))
	if r := get(again.Notice); r.SourceRef != "ap:CI-R:matched:re1" || len(r.Lines) != 2 || r.Lines[0].Side != "DEBIT" || r.Lines[0].Functional != cny(30_000) {
		t.Fatalf("issued again: %+v", r)
	}
	if _, err := f.module.ReissuePostingInstruction(ctx, api.ReissuePostingInstruction{CommandID: "reissue-twice", TenantID: f.tenant, ActorID: "fm-1",
		InstructionID: matched.Notice, OccurredAt: a.hours(10)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("issued again twice: %v", err)
	}
	if got := toReissue(); len(got) != 0 {
		t.Fatalf("nothing left to issue again: %+v", got)
	}
	// the reissue counts in the rejected one's place: the invoice's postings net to nothing, so nothing more is written
	if r := generate("gen-cancelled-again", api.CreditorInvoiceCancelled); r.Notice != "" {
		t.Fatalf("written again: %+v", r)
	}
	// what the ERP is given of the invoice, the rejected one left out: the reversal and the reissue, netting to nothing
	net := map[string]int64{}
	for _, id := range []string{reversal.Notice, again.Notice} {
		for _, l := range get(id).Lines {
			n := l.Functional.Minor
			if l.Side == "CREDIT" {
				n = -n
			}
			net[l.Subject] += n
		}
	}
	if net["@DEFERRED_COST"] != 0 || net["@PAYABLE"] != 0 || len(net) != 2 {
		t.Fatalf("the invoice's postings net: %v", net)
	}
}
