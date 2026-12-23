package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// Fully digital e-invoices (数电票, V2.165; 验收标准_阶段8_费用余下与后台作业.md 十三; the owner's thirty-ninth decision 6): one
// fapiao per debit note. When FIN issues a debit note, a subscriber asks FIN for a fapiao record on it, hands the record
// to the e-invoice provider and records the provider's answer in FIN: the fapiao issued, with its number, date and
// evidence, or refused, with the reason. The provider is a port of the platform, after a third-party service (the one
// CargoWise uses in China, not verified); a stub issues every fapiao until the provider is chosen before the pilot. The
// operator's commands to record a fapiao by hand stay, as the remedy.

// EInvoiceProvider is the platform's port to the e-invoice provider: it issues a fapiao of a record (the same record
// again answers the same) or refuses it with the reason, and answers what it holds of a record it was asked for (found
// false when it was never asked). An error is a failure to reach it: the event is tried again.
type EInvoiceProvider interface {
	Issue(ctx context.Context, tenant string, record finapi.FapiaoRecord) (EInvoiceAnswer, error)
	Status(ctx context.Context, tenant string, record finapi.FapiaoRecord) (EInvoiceAnswer, bool, error)
}

// EInvoiceAnswer is the provider's answer to a fapiao record.
type EInvoiceAnswer struct {
	Issued      bool
	Number      string // 20 digits
	Date        string // YYYY-MM-DD
	EvidenceRef string
	Reason      string
}

// StubEInvoice issues every fapiao (十三 2): its number 20 digits drawn from the record's id, the same for the same
// record; its date the day in UTC+8 it is asked on, not before the latest debit note it covers; its evidence "stub:"
// and a digest of the record.
type StubEInvoice struct {
	Now func() time.Time
}

// Status answers that the stub holds nothing: it keeps no record of what it issued (the recheck's R2), so a record FIN
// holds FAILED is taken as never issued.
func (s StubEInvoice) Status(context.Context, string, finapi.FapiaoRecord) (EInvoiceAnswer, bool, error) {
	return EInvoiceAnswer{}, false, nil
}

func (s StubEInvoice) Issue(_ context.Context, tenant string, record finapi.FapiaoRecord) (EInvoiceAnswer, error) {
	sum := sha256.Sum256([]byte(tenant + "\x00" + record.FapiaoID))
	n := new(big.Int).SetBytes(sum[:])
	number := fmt.Sprintf("%020s", new(big.Int).Mod(n, new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)).String())
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	date := now().In(time.FixedZone("UTC+8", 8*3600)).Format(time.DateOnly)
	for _, n := range record.Notes {
		if n.InvoiceDate > date {
			date = n.InvoiceDate
		}
	}
	blob, err := json.Marshal(record)
	if err != nil {
		return EInvoiceAnswer{}, err
	}
	digest := sha256.Sum256(blob)
	return EInvoiceAnswer{Issued: true, Number: number, Date: date, EvidenceRef: "stub:" + hex.EncodeToString(digest[:16])}, nil
}

// fapiaoFIN is FIN as the fapiao subscriber uses it.
type fapiaoFIN interface {
	GetDebtorInvoice(ctx context.Context, q finapi.GetDebtorInvoice) (finapi.DebtorInvoice, error)
	RequestFapiao(ctx context.Context, cmd finapi.RequestFapiao) (finapi.Receipt, error)
	GetFapiaoRecord(ctx context.Context, q finapi.GetFapiaoRecord) (finapi.FapiaoRecord, error)
	ListFapiaoRecords(ctx context.Context, q finapi.ListFapiaoRecords) ([]finapi.FapiaoRecord, error)
	RecordFapiaoIssued(ctx context.Context, cmd finapi.RecordFapiaoIssued) (finapi.Receipt, error)
	RecordFapiaoFailed(ctx context.Context, cmd finapi.RecordFapiaoFailed) (finapi.Receipt, error)
}

// fapiaoIDOf is the fapiao record a debit note asks for: one per note.
func fapiaoIDOf(note string) string { return "FP-" + note }

// maxFailureReason is what of the provider's reason a failure records: FIN takes 500 characters, with its prefix.
const maxFailureReason = 400

// subscribeFapiao: a debit note issued is invoiced, one fapiao per note (十三 3), when the worker has a provider.
func subscribeFapiao(fin fapiaoFIN, provider func() EInvoiceProvider, now func() time.Time) subscription {
	const name = "fin.fapiao"
	return subscription{name: name, wants: func(e eventing.Envelope) bool {
		return provider() != nil && e.Source == finapi.Source && e.Type == finapi.DebtorInvoiceIssued && subjectOf(e) != ""
	}, handle: func(ctx context.Context, e eventing.Envelope) error {
		p := provider()
		if p == nil { // a retry on the schedule, the worker started without a provider: the row waits (the recheck's R3)
			return errors.New("no e-invoice provider: the worker runs without -einvoice")
		}
		return invoiceNote(ctx, fin, p, e.Scope, subjectOf(e), commandOf(name, e), now)
	}}
}

// noFapiaoDue reports whether FIN's refusal says no fapiao is due for the note (十三之二 4, by FIN's code
// FIN_FAPIAO_NOT_DUE: not a Chinese enterprise buyer, nothing but disbursements, not an issued note, not in CNY), or
// another record covers it (asked by hand). A fapiao due that FIN cannot build (amounts below zero, above the limit) is
// not: it fails the delivery, which the finance team's to-do shows.
func noFapiaoDue(err error) bool {
	if !errors.Is(err, finapi.ErrRejected) {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "FIN_FAPIAO_COVERS") || strings.Contains(msg, "FIN_FAPIAO_NOT_DUE")
}

// invoiceNote asks for a debit note's fapiao, has the provider issue it and records the answer (十三 3, 十三之二):
// SPECIAL first, ORDINARY when exempt freight forwarding is left on the note after its credit notes; a note FIN puts on
// no fapiao is done. A provider's refusal is recorded FAILED (the finance team's to-do lists it). A fapiao the provider
// issued that FIN does not hold, now or on a later try, fails the delivery naming its number, so that it is not lost.
func invoiceNote(ctx context.Context, fin fapiaoFIN, provider EInvoiceProvider, tenant, noteID, command string, now func() time.Time) error {
	if provider == nil {
		return nil
	}
	note, err := fin.GetDebtorInvoice(ctx, finapi.GetDebtorInvoice{TenantID: tenant, InvoiceID: noteID})
	if err != nil {
		return err
	}
	if note.Kind != finapi.KindDebitNote {
		return nil
	}
	id := fapiaoIDOf(noteID)
	ask := func(suffix, kind string) error {
		_, err := fin.RequestFapiao(ctx, finapi.RequestFapiao{CommandID: command + suffix, TenantID: tenant, ActorID: WorkerActor, FapiaoID: id,
			LegalEntityID: note.LegalEntityID, DebtorPartyID: note.DebtorPartyID, Type: kind, InvoiceIDs: []string{noteID}, OccurredAt: now()})
		// asked already, by this subscriber handling the event before at another time (as the other subscribers do, 六之二),
		// or a record of the id written otherwise (read below)
		return ignore(err, finapi.ErrIdempotencyConflict, finapi.ErrConflict)
	}
	err = ask(":request", finapi.FapiaoSpecial)
	if errors.Is(err, finapi.ErrRejected) && strings.Contains(err.Error(), "FIN_FAPIAO_SPECIAL_EXEMPT") {
		err = ask(":request-ordinary", finapi.FapiaoOrdinary)
	}
	if noFapiaoDue(err) {
		return nil
	}
	if err != nil {
		return err
	}
	record, err := fin.GetFapiaoRecord(ctx, finapi.GetFapiaoRecord{TenantID: tenant, FapiaoID: id})
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(record.Notes, func(n finapi.FapiaoCoveredNote) bool { return n.InvoiceID == noteID }) {
		return fmt.Errorf("fapiao record %s, written otherwise, does not cover debit note %s: the finance team asks for its fapiao by hand", id, noteID)
	}
	switch record.State {
	case finapi.FapiaoRecordRequested:
	case finapi.FapiaoRecordFailed:
		held, found, err := provider.Status(ctx, tenant, record)
		if err != nil {
			return fmt.Errorf("the e-invoice provider: %w", err)
		}
		if !found || !held.Issued {
			return nil
		}
		// done once FIN holds that number on a record of the note (recorded by hand, the recheck's R1)
		records, err := fin.ListFapiaoRecords(ctx, finapi.ListFapiaoRecords{TenantID: tenant, LegalEntityID: note.LegalEntityID, DebtorPartyID: note.DebtorPartyID})
		if err != nil {
			return err
		}
		for _, r := range records {
			if r.Issued != nil && r.Issued.Number == held.Number {
				return nil
			}
		}
		return fmt.Errorf("the e-invoice provider issued fapiao %s (%s) on record %s, which FIN holds FAILED: record it on a new record or red-letter it",
			held.Number, held.Date, id)
	default:
		return nil // ISSUED, or red-lettered by hand
	}
	answer, err := provider.Issue(ctx, tenant, record)
	if err != nil {
		return fmt.Errorf("the e-invoice provider: %w", err)
	}
	if !answer.Issued {
		reason := strings.TrimSpace(answer.Reason)
		if reason == "" {
			reason = "no reason given"
		}
		if r := []rune(reason); len(r) > maxFailureReason {
			reason = string(r[:maxFailureReason]) + "…"
		}
		_, err = fin.RecordFapiaoFailed(ctx, finapi.RecordFapiaoFailed{CommandID: command + ":failed", TenantID: tenant, ActorID: WorkerActor, FapiaoID: id,
			ExpectedRevision: record.Revision, Reason: "the e-invoice provider refused it: " + reason, OccurredAt: now()})
		return ignore(err, finapi.ErrIdempotencyConflict)
	}
	_, err = fin.RecordFapiaoIssued(ctx, finapi.RecordFapiaoIssued{CommandID: command + ":issued", TenantID: tenant, ActorID: WorkerActor, FapiaoID: id,
		ExpectedRevision: record.Revision, Fapiao: finapi.FapiaoEvidence{Number: answer.Number, Date: answer.Date, EvidenceRef: answer.EvidenceRef},
		OccurredAt: now()})
	if err = ignore(err, finapi.ErrIdempotencyConflict); err != nil {
		return fmt.Errorf("the e-invoice provider issued fapiao %s (%s) on record %s, which FIN did not take: %w; record it or red-letter it by hand",
			answer.Number, answer.Date, id, err)
	}
	return nil
}

// ToDoFapiaoFailed is the finance team's to-do of a fapiao the provider refused, its notes covered by no later record
// (十三之二 2): set right what the provider says and ask for it again.
const ToDoFapiaoFailed = "FAPIAO_FAILED"

// WorkbenchFapiao is FIN's fapiao records, as the to-dos read them.
type WorkbenchFapiao interface {
	ListFailedFapiaoRecords(ctx context.Context, q finapi.ListFailedFapiaoRecords) ([]finapi.FapiaoRecord, error)
}

// WithFapiao has the to-do lists show the fapiao records that failed and were not asked for again (V2.165).
func (w *Workbench) WithFapiao(f WorkbenchFapiao) *Workbench {
	w.fapiao = f
	return w
}

const fapiaoToDos = 100

// A person who may not read FIN is told FIN was left out (V2.179: the list names what it could not show).
func (w *Workbench) fapiaoToDos(r *reading, q ListToDos, add func(ToDo)) {
	if w.fapiao == nil || !r.can("FIN") {
		return
	}
	failed, err := w.fapiao.ListFailedFapiaoRecords(r.ctx, finapi.ListFailedFapiaoRecords{TenantID: q.TenantID, Limit: fapiaoToDos})
	if err != nil {
		r.failed("FIN", err)
		return
	}
	r.limit("failed fapiao", len(failed), fapiaoToDos)
	for _, f := range failed {
		var notes []string
		for _, n := range f.Notes {
			notes = append(notes, n.InvoiceID)
		}
		add(ToDo{Module: "FIN", Kind: ToDoFapiaoFailed, Role: RoleFinance, Subject: f.FapiaoID, Since: f.RequestedAt,
			Why:   fmt.Sprintf("fapiao record %s of %s failed: %s; set it right and ask for a fapiao again", f.FapiaoID, strings.Join(notes, ", "), f.FailReason),
			Where: "GET /v1/fin/fapiao/" + f.FapiaoID})
	}
}
