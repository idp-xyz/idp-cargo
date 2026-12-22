package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// invoicingFIN is FIN as the fapiao subscriber uses it, stood in: a note, whether exempt freight forwarding is left on it
// after its credit notes, a refusal of the request, the record and what was recorded.
type invoicingFIN struct {
	note     finapi.DebtorInvoice
	exempt   bool
	refuse   error
	issueErr error
	record   finapi.FapiaoRecord
	others   []finapi.FapiaoRecord
	asked    []finapi.RequestFapiao
	issued   []finapi.RecordFapiaoIssued
	failed   []finapi.RecordFapiaoFailed
}

func (f *invoicingFIN) GetDebtorInvoice(_ context.Context, _ finapi.GetDebtorInvoice) (finapi.DebtorInvoice, error) {
	return f.note, nil
}

func (f *invoicingFIN) RequestFapiao(_ context.Context, cmd finapi.RequestFapiao) (finapi.Receipt, error) {
	f.asked = append(f.asked, cmd)
	if f.refuse != nil {
		return finapi.Receipt{}, f.refuse
	}
	if cmd.Type == finapi.FapiaoSpecial && f.exempt {
		return finapi.Receipt{}, fmt.Errorf("%w: fin: FIN_NOT_FAPIAOABLE: not issued debit notes: FIN_FAPIAO_SPECIAL_EXEMPT: an ORDINARY fapiao only", finapi.ErrRejected)
	}
	f.record = finapi.FapiaoRecord{FapiaoID: cmd.FapiaoID, Revision: 1, State: finapi.FapiaoRecordRequested, Type: cmd.Type,
		Notes: []finapi.FapiaoCoveredNote{{InvoiceID: cmd.InvoiceIDs[0], InvoiceDate: f.note.InvoiceDate}}}
	return finapi.Receipt{}, nil
}

func (f *invoicingFIN) GetFapiaoRecord(_ context.Context, _ finapi.GetFapiaoRecord) (finapi.FapiaoRecord, error) {
	return f.record, nil
}

func (f *invoicingFIN) ListFapiaoRecords(_ context.Context, _ finapi.ListFapiaoRecords) ([]finapi.FapiaoRecord, error) {
	return f.others, nil
}

func (f *invoicingFIN) RecordFapiaoIssued(_ context.Context, cmd finapi.RecordFapiaoIssued) (finapi.Receipt, error) {
	if f.issueErr != nil {
		return finapi.Receipt{}, f.issueErr
	}
	f.issued = append(f.issued, cmd)
	return finapi.Receipt{}, nil
}

func (f *invoicingFIN) RecordFapiaoFailed(_ context.Context, cmd finapi.RecordFapiaoFailed) (finapi.Receipt, error) {
	f.failed = append(f.failed, cmd)
	return finapi.Receipt{}, nil
}

// refusingProvider refuses every record with a reason, or is not reached; it holds an issued fapiao when told.
type refusingProvider struct {
	err    error
	reason string
	holds  *EInvoiceAnswer
}

func (p refusingProvider) Issue(context.Context, string, finapi.FapiaoRecord) (EInvoiceAnswer, error) {
	if p.err != nil {
		return EInvoiceAnswer{}, p.err
	}
	return EInvoiceAnswer{Reason: p.reason}, nil
}

func (p refusingProvider) Status(context.Context, string, finapi.FapiaoRecord) (EInvoiceAnswer, bool, error) {
	if p.err != nil {
		return EInvoiceAnswer{}, false, p.err
	}
	if p.holds != nil {
		return *p.holds, true, nil
	}
	return EInvoiceAnswer{}, false, nil
}

// 验收标准_阶段8 十三 and 十三之二 (V2.165): a debit note issued is invoiced, one fapiao per note: SPECIAL, ORDINARY when FIN
// says exempt freight forwarding is left on it after its credit notes; the stub issues it, a 20-digit number fixed per
// record, dated not before the note, its evidence a reference FIN takes; a note FIN puts on no fapiao is done, one it
// cannot build is not; a provider's refusal is recorded failed, its reason cut to what FIN takes; a fapiao issued that
// FIN does not hold fails the delivery naming its number, on a later try too; no provider, no fapiao asked for.
func TestADebitNoteIsInvoiced(t *testing.T) {
	now := time.Date(2026, 12, 22, 17, 0, 0, 0, time.UTC) // the 23rd in China
	clock := func() time.Time { return now }
	fin := &invoicingFIN{note: finapi.DebtorInvoice{InvoiceID: "DN-1", Kind: finapi.KindDebitNote, LegalEntityID: "LE", DebtorPartyID: "party-a",
		InvoiceDate: "2026-12-22"}}
	var provider EInvoiceProvider
	sub := subscribeFapiao(fin, func() EInvoiceProvider { return provider }, clock)
	payload, _ := json.Marshal(finapi.EventPayload{SubjectID: "DN-1", JobID: "JOB-1"})
	issuedEvent := eventing.Envelope{ID: "E-1", Source: finapi.Source, Type: finapi.DebtorInvoiceIssued, Scope: "T", Payload: payload}
	if sub.wants(issuedEvent) {
		t.Fatal("without a provider, no fapiao is asked for")
	}
	if err := sub.handle(context.Background(), issuedEvent); err == nil {
		t.Fatal("a retry on the schedule without a provider keeps the row")
	}
	provider = StubEInvoice{Now: clock}
	if !sub.wants(issuedEvent) {
		t.Fatal("a debit note issued is the subscriber's")
	}
	if err := sub.handle(context.Background(), issuedEvent); err != nil {
		t.Fatal(err)
	}
	if len(fin.asked) != 1 || fin.asked[0].Type != finapi.FapiaoSpecial || fin.asked[0].FapiaoID != "FP-DN-1" || fin.asked[0].ActorID != WorkerActor ||
		len(fin.issued) != 1 {
		t.Fatalf("asked %+v, issued %+v", fin.asked, fin.issued)
	}
	got := fin.issued[0].Fapiao
	evidence := regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9 ._:/#-]{0,198}[A-Za-z0-9._:/#-])?$`) // FIN's evidence reference
	if !regexp.MustCompile(`^[0-9]{20}$`).MatchString(got.Number) || got.Date != "2026-12-23" || !evidence.MatchString(got.EvidenceRef) {
		t.Fatalf("the stub's fapiao: %+v", got)
	}
	if again, _ := (StubEInvoice{Now: clock}).Issue(context.Background(), "T", fin.record); again.Number != got.Number {
		t.Fatalf("the same record, another number: %s %s", again.Number, got.Number)
	}
	fin.record.Notes[0].InvoiceDate = "2026-12-24"
	if later, _ := (StubEInvoice{Now: clock}).Issue(context.Background(), "T", fin.record); later.Date != "2026-12-24" {
		t.Fatalf("dated before its note: %s", later.Date)
	}

	// exempt freight forwarding left after the credit notes: ORDINARY; the provider refuses, its long reason cut
	fin.exempt, fin.asked, fin.issued = true, nil, nil
	if err := invoiceNote(context.Background(), fin, refusingProvider{reason: strings.Repeat("理由", 400)}, "T", "DN-1", "c2", clock); err != nil {
		t.Fatal(err)
	}
	if len(fin.asked) != 2 || fin.asked[1].Type != finapi.FapiaoOrdinary || len(fin.failed) != 1 || len([]rune(fin.failed[0].Reason)) > 450 {
		t.Fatalf("an ordinary fapiao refused: %+v %d", fin.asked, len([]rune(fin.failed[0].Reason)))
	}
	if err := invoiceNote(context.Background(), fin, refusingProvider{err: errors.New("timeout")}, "T", "DN-1", "c3", clock); err == nil {
		t.Fatal("a provider not reached is tried again")
	}

	// issued, but FIN does not take it (recorded FAILED by hand meanwhile): the number is named, on a later try too
	fin.exempt, fin.issueErr = false, fmt.Errorf("%w: fapiao record FP-DN-1 is FAILED", finapi.ErrRejected)
	err := invoiceNote(context.Background(), fin, StubEInvoice{Now: clock}, "T", "DN-1", "c4", clock)
	if err == nil || !strings.Contains(err.Error(), got.Number) {
		t.Fatalf("an issued fapiao FIN refused: %v", err)
	}
	fin.refuse, fin.record.State = finapi.ErrIdempotencyConflict, finapi.FapiaoRecordFailed
	holds := refusingProvider{holds: &EInvoiceAnswer{Issued: true, Number: got.Number, Date: got.Date}}
	if err = invoiceNote(context.Background(), fin, holds, "T", "DN-1", "c4", clock); err == nil || !strings.Contains(err.Error(), got.Number) {
		t.Fatalf("tried again, the number still named: %v", err)
	}
	fin.others = []finapi.FapiaoRecord{{FapiaoID: "FP-HAND", State: finapi.FapiaoRecordIssued, Issued: &finapi.FapiaoRecordEvidence{Number: got.Number}}}
	if err = invoiceNote(context.Background(), fin, holds, "T", "DN-1", "c4", clock); err != nil {
		t.Fatalf("the number recorded by hand on a new record: %v", err)
	}
	fin.others = nil
	for _, p := range []EInvoiceProvider{refusingProvider{}, StubEInvoice{Now: clock}} { // the stub holds nothing it issued
		if err = invoiceNote(context.Background(), fin, p, "T", "DN-1", "c4", clock); err != nil {
			t.Fatalf("a record failed that the provider never issued: %v", err)
		}
	}
	fin.record.Notes = []finapi.FapiaoCoveredNote{{InvoiceID: "DN-OTHER"}}
	if err = invoiceNote(context.Background(), fin, StubEInvoice{Now: clock}, "T", "DN-1", "c4", clock); err == nil {
		t.Fatal("a record of the name written otherwise, of another note")
	}
	fin.record.Notes = []finapi.FapiaoCoveredNote{{InvoiceID: "DN-1"}}

	for refusal, due := range map[string]bool{ // FIN's own texts (domain/fapiao.go)
		"FIN_NOT_FAPIAOABLE: FIN_FAPIAO_NOT_DUE: debit note DN000003 puts nothing on a fapiao (pass-through disbursements stay off it)": false,
		"FIN_NOT_FAPIAOABLE: FIN_FAPIAO_NOT_DUE: DN-1 is not an issued debit note of LE to party-a":                                     false,
		"FIN_NOT_FAPIAOABLE: FIN_FAPIAO_NOT_DUE: a fapiao goes to a Chinese enterprise buyer with a billing profile":                    false,
		"FIN_FAPIAO_COVERS: a fapiao record requested or issued covers the debit note":                                                  false,
		"FIN_NOT_FAPIAOABLE: the EXEMPT_INTL_FREIGHT_FORWARDING amounts come to -100, below zero":                                       true,
		"FIN_BILLING_PROFILE_STALE": true,
	} {
		fin.refuse = fmt.Errorf("%w: fin: %s", finapi.ErrRejected, refusal)
		if err := invoiceNote(context.Background(), fin, StubEInvoice{Now: clock}, "T", "DN-1", "c5", clock); (err != nil) != due {
			t.Errorf("%s: %v", refusal, err)
		}
	}
}
