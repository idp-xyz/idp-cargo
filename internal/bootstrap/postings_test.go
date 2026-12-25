package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// postingFIN is FIN's posting instructions as the tests stand them in: what it was asked, what it holds.
type postingFIN struct {
	generated []finapi.GeneratePostingInstructions
	held      []finapi.PostingInstruction
	periods   []finapi.AccountingPeriod
	answers   []finapi.AnswerPostingInstruction
	sends     []string
	noPeriod  bool
}

func (f *postingFIN) GeneratePostingInstructions(_ context.Context, cmd finapi.GeneratePostingInstructions) (finapi.Receipt, error) {
	f.generated = append(f.generated, cmd)
	return finapi.Receipt{}, nil
}

func (f *postingFIN) SendPostingInstruction(_ context.Context, cmd finapi.SendPostingInstruction) (finapi.PostingInstruction, error) {
	f.sends = append(f.sends, cmd.InstructionID)
	if f.noPeriod {
		return finapi.PostingInstruction{}, fmt.Errorf("%w: fin: FIN_NO_OPEN_PERIOD: none", finapi.ErrRejected)
	}
	for i, in := range f.held {
		if in.InstructionID == cmd.InstructionID {
			f.held[i].Status, f.held[i].Period = finapi.PostingSent, in.BusinessDate[:7]
			return f.held[i], nil
		}
	}
	return finapi.PostingInstruction{}, finapi.ErrNotFound
}

func (f *postingFIN) AnswerPostingInstruction(_ context.Context, cmd finapi.AnswerPostingInstruction) (finapi.Receipt, error) {
	f.answers = append(f.answers, cmd)
	for i, in := range f.held { // answered: out of SENT, as FIN records it
		if in.InstructionID == cmd.InstructionID {
			f.held[i].Status = map[bool]string{true: finapi.PostingAcknowledged, false: finapi.PostingRejected}[cmd.Acknowledged]
		}
	}
	return finapi.Receipt{}, nil
}

func (f *postingFIN) ListPostingInstructions(_ context.Context, q finapi.ListPostingInstructions) ([]finapi.PostingInstruction, error) {
	var out []finapi.PostingInstruction
	for _, in := range f.held {
		pending := in.Status == finapi.PostingPending
		if q.Status != "" && in.Status == q.Status || q.Sendable && pending && !f.noPeriod || q.WaitingForPeriod && pending && f.noPeriod ||
			q.ToReissue && in.Status == finapi.PostingRejected && !in.Reissued {
			out = append(out, in)
		}
	}
	return out, nil
}

func (f *postingFIN) ListAccountingPeriods(_ context.Context, _ finapi.ListAccountingPeriods) ([]finapi.AccountingPeriod, error) {
	return f.periods, nil
}

// 验收标准_阶段8 十一 (V2.163): the subscriber has FIN write the instruction of each of its events instructions come of;
// the worker sends the instructions pending to the ERP (the stub acknowledges them) and records the answer; one without
// an open month waits, and the finance team's to-do names its legal entity and month.
func TestPostingInstructionsReachTheERP(t *testing.T) {
	fin := &postingFIN{}
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	sub := subscribePostings(fin, func() time.Time { return now })
	payload, _ := json.Marshal(finapi.EventPayload{TenantID: "T", SubjectID: "DN-1", JobID: "JOB-1", Version: 0})
	issued := eventing.Envelope{ID: "E-1", Source: finapi.Source, Type: finapi.DebtorInvoiceIssued, Scope: "T", Payload: payload}
	if !sub.wants(issued) {
		t.Fatal("a debit note issued is the subscriber's")
	}
	other := issued
	other.Type = finapi.ChargeLineRecorded
	if sub.wants(other) {
		t.Fatal("a charge line recorded is not")
	}
	if err := sub.handle(context.Background(), issued); err != nil {
		t.Fatal(err)
	}
	if g := fin.generated; len(g) != 1 || g[0].EventType != finapi.DebtorInvoiceIssued || g[0].SubjectID != "DN-1" || g[0].JobID != "JOB-1" ||
		g[0].CommandID != "sub:fin.posting:E-1" || g[0].ActorID != WorkerActor {
		t.Fatalf("generated: %+v", g)
	}

	fin.held = []finapi.PostingInstruction{{InstructionID: "PI-1", LegalEntityID: "LE", BusinessDate: "2026-12-20", Status: finapi.PostingPending, CreatedAt: now}}
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), postings: fin, erp: StubERP{}}
	w.sendPostings(context.Background(), "T")
	if a := fin.answers; len(a) != 1 || !a[0].Acknowledged || a[0].ERPReference != "STUB-PI-1" || a[0].CommandID != "posting:answer:PI-1" {
		t.Fatalf("the stub's answer: %+v", a)
	}
	// SENT, the ERP not reached: posted again in its month without the send command (十一之二 1)
	fin.held, fin.answers, fin.sends = []finapi.PostingInstruction{{InstructionID: "PI-0", LegalEntityID: "LE", BusinessDate: "2026-12-19",
		Status: finapi.PostingSent, Period: "2026-12", CreatedAt: now}}, nil, nil
	w.sendPostings(context.Background(), "T")
	if len(fin.sends) != 0 || len(fin.answers) != 1 || fin.answers[0].InstructionID != "PI-0" {
		t.Fatalf("sent again: sends %v, answers %+v", fin.sends, fin.answers)
	}

	// an account the stub refuses (V2.194): the refusal is recorded with its reason, as an ERP's is
	fin.held, fin.answers = []finapi.PostingInstruction{{InstructionID: "PI-3", LegalEntityID: "LE", BusinessDate: "2026-12-20", Status: finapi.PostingPending,
		Lines: []finapi.PostingLine{{PostingKey: "1122"}, {PostingKey: StubERPRejects}}, CreatedAt: now}}, nil
	w.sendPostings(context.Background(), "T")
	if a := fin.answers; len(a) != 1 || a[0].Acknowledged || a[0].ERPReference != "" || a[0].Reason != "the ERP has no account STUB-REJECT" {
		t.Fatalf("the stub's refusal: %+v", a)
	}

	fin.held, fin.answers, fin.noPeriod = []finapi.PostingInstruction{{InstructionID: "PI-2", LegalEntityID: "LE", BusinessDate: "2027-01-02",
		Status: finapi.PostingPending, CreatedAt: now}}, nil, true
	fin.periods = []finapi.AccountingPeriod{{Period: "2026-12", State: finapi.PeriodOpen}}
	w.sendPostings(context.Background(), "T")
	if len(fin.answers) != 0 {
		t.Fatalf("an instruction without an open month sent: %+v", fin.answers)
	}
	wb := &Workbench{postings: fin, now: func() time.Time { return now }}
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "fm-1", Permissions: []string{"fin:Read"}})
	r := wb.reading(ctx, "T", "fm-1")
	var todos []ToDo
	wb.postingToDos(r, ListToDos{TenantID: "T"}, func(d ToDo) { todos = append(todos, d) })
	if len(todos) != 1 || todos[0].Kind != ToDoNoOpenPeriod || todos[0].Role != RoleFinance || todos[0].Subject != "LE" || !strings.Contains(todos[0].Why, "2027-01") {
		t.Fatalf("the to-do: %+v", todos)
	}
	fin.held = append(fin.held, finapi.PostingInstruction{InstructionID: "PI-9", Status: finapi.PostingRejected, Reason: "cost centre closed", CreatedAt: now},
		finapi.PostingInstruction{InstructionID: "PI-8", Status: finapi.PostingRejected, Reissued: true, CreatedAt: now})
	todos = nil
	wb.postingToDos(r, ListToDos{TenantID: "T"}, func(d ToDo) { todos = append(todos, d) })
	if len(todos) != 2 || todos[0].Kind != ToDoPostingRejected || todos[0].Subject != "PI-9" || !strings.Contains(todos[0].Why, "cost centre closed") {
		t.Fatalf("a rejected instruction's to-do: %+v", todos)
	}
	fin.held = fin.held[:1]
	fin.periods, fin.noPeriod = append(fin.periods, finapi.AccountingPeriod{Period: "2027-01", State: finapi.PeriodOpen}), false
	todos = nil
	wb.postingToDos(r, ListToDos{TenantID: "T"}, func(d ToDo) { todos = append(todos, d) })
	if len(todos) != 0 {
		t.Fatalf("a month open: %+v", todos)
	}
}

// erpOdd answers PI-1 out of the contract and acknowledges the others.
type erpOdd struct{ tried int }

func (e *erpOdd) Post(_ context.Context, _ string, in finapi.PostingInstruction) (ERPAnswer, error) {
	e.tried++
	if in.InstructionID == "PI-1" {
		return ERPAnswer{}, fmt.Errorf("%w: the ERP's status is not POSTED, REJECTED or PENDING", errProviderAnswer)
	}
	return ERPAnswer{Posted: true, Reference: "V-" + in.InstructionID}, nil
}

// erpDown is an ERP the worker cannot reach: each instruction it is sent is counted.
type erpDown struct{ tried int }

func (e *erpDown) Post(context.Context, string, finapi.PostingInstruction) (ERPAnswer, error) {
	e.tried++
	return ERPAnswer{}, fmt.Errorf("%w: dial tcp: i/o timeout", errProviderDown)
}

// 验收标准_阶段10 五之二 M3, M4 (V2.173's review) and its recheck's N1: an ERP not reached stops the tenant's round at the
// first instruction, instead of waiting out every one; one answer out of the contract holds up that instruction alone;
// an instruction sent four hours ago and unanswered is the finance team's to-do.
func TestAnERPNotReachedStopsTheRoundAndShowsOnTheToDos(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	fin := &postingFIN{held: []finapi.PostingInstruction{
		{InstructionID: "PI-1", LegalEntityID: "LE", BusinessDate: "2026-12-20", Status: finapi.PostingSent, Period: "2026-12", StatusAt: now.Add(-5 * time.Hour), CreatedAt: now},
		{InstructionID: "PI-2", LegalEntityID: "LE", BusinessDate: "2026-12-21", Status: finapi.PostingSent, Period: "2026-12", StatusAt: now.Add(-time.Hour), CreatedAt: now},
		{InstructionID: "PI-3", LegalEntityID: "LE", BusinessDate: "2026-12-22", Status: finapi.PostingPending, CreatedAt: now},
	}}
	erp := &erpDown{}
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), postings: fin, erp: erp}
	w.sendPostings(context.Background(), "T")
	if erp.tried != 1 || len(fin.answers) != 0 {
		t.Fatalf("an ERP not reached: tried %d, answers %+v", erp.tried, fin.answers)
	}
	odd := &erpOdd{}
	w.erp = odd
	w.sendPostings(context.Background(), "T")
	if odd.tried != 3 || len(fin.answers) != 2 { // PI-1 out of the contract; PI-2 and PI-3 answered
		t.Fatalf("an answer out of the contract: tried %d, answers %+v", odd.tried, fin.answers)
	}
	fin.answers = nil
	wb := &Workbench{postings: fin, now: func() time.Time { return now }}
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "fm-1", Permissions: []string{"fin:Read"}})
	var todos []ToDo
	wb.postingToDos(wb.reading(ctx, "T", "fm-1"), ListToDos{TenantID: "T"}, func(d ToDo) { todos = append(todos, d) })
	if len(todos) != 1 || todos[0].Kind != ToDoPostingUnanswered || todos[0].Subject != "PI-1" || todos[0].Role != RoleFinance || !todos[0].Since.Equal(now.Add(-5*time.Hour)) {
		t.Fatalf("the unanswered instruction's to-do: %+v", todos)
	}
}

// 十一之二 3 (the review of V2.163, H3): the posting instructions tell the jobs' costs: reading them takes fin:ReadProfit,
// as FIN's costs do; issuing a rejected one again is the finance manager's, by name.
func TestThePostingRoutesPermissions(t *testing.T) {
	want := map[string]string{"GET /v1/fin/posting-instructions": finapi.ActionReadProfit,
		"GET /v1/fin/posting-instructions/{instruction_id}":          finapi.ActionReadProfit,
		"POST /v1/fin/posting-instructions/{instruction_id}/reissue": finapi.ActionReissuePostingInstruction}
	for _, op := range APIRoutes() {
		if action, ok := want[op.Method+" "+op.Path]; ok {
			if op.Action != action || op.Method == "POST" && !op.Named {
				t.Errorf("%s %s: %s (named %v)", op.Method, op.Path, op.Action, op.Named)
			}
			delete(want, op.Method+" "+op.Path)
		}
	}
	if len(want) > 0 {
		t.Errorf("not routed: %v", want)
	}
}

// V2.179 (验收标准_阶段11_界面.md 十 20, 十之三 L2): the tenant-wide to-dos name a module the person may not read instead
// of leaving its to-dos out silently, each of the three on its own: the postings and the fapiao name FIN, the dispatches
// DOC; a person who reads them is told nothing.
func TestTheTenantToDosNameTheModulesNotRead(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	wb := &Workbench{postings: &postingFIN{}, fapiao: fapiaoNone{}, dispatches: dispatchesNone{}, now: func() time.Time { return now }}
	q := ListToDos{TenantID: "T"}
	each := map[string]func(*reading){
		"postings":   func(r *reading) { wb.postingToDos(r, q, func(ToDo) {}) },
		"fapiao":     func(r *reading) { wb.fapiaoToDos(r, q, func(ToDo) {}) },
		"dispatches": func(r *reading) { wb.dispatchToDos(r, q, now, func(ToDo) {}) },
	}
	want := map[string]string{"postings": "[FIN]", "fapiao": "[FIN]", "dispatches": "[DOC]"}
	for name, list := range each {
		for _, c := range []struct {
			who   string
			perms []string
			want  string
		}{{"a warehouse person", []string{"phy:*", "evt:Read"}, want[name]}, {"a person who reads FIN and DOC", []string{"fin:Read", "doc:Read"}, "[]"}} {
			ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "a-1", Permissions: c.perms})
			r := wb.reading(ctx, "T", "a-1")
			list(r)
			if got := fmt.Sprint(r.omitted); got != c.want {
				t.Errorf("%s, %s: omitted %s, want %s", name, c.who, got, c.want)
			}
		}
	}
}

type fapiaoNone struct{}

func (fapiaoNone) ListFailedFapiaoRecords(context.Context, finapi.ListFailedFapiaoRecords) ([]finapi.FapiaoRecord, error) {
	return nil, nil
}

type dispatchesNone struct{}

func (dispatchesNone) ListDispatchesOutcomeUnknown(context.Context, docapi.ListDispatchesOutcomeUnknown) ([]docapi.DocumentDispatch, error) {
	return nil, nil
}
