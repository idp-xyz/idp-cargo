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

// invoicingFIN is FIN as the fapiao subscriber uses it, stood in.
type invoicingFIN struct {
	note   finapi.DebtorInvoice
	refuse error
	record finapi.FapiaoRecord
	asked  []finapi.RequestFapiao
	issued []finapi.RecordFapiaoIssued
	failed []finapi.RecordFapiaoFailed
}

func (f *invoicingFIN) GetDebtorInvoice(_ context.Context, _ finapi.GetDebtorInvoice) (finapi.DebtorInvoice, error) {
	return f.note, nil
}

func (f *invoicingFIN) RequestFapiao(_ context.Context, cmd finapi.RequestFapiao) (finapi.Receipt, error) {
	f.asked = append(f.asked, cmd)
	if f.refuse != nil {
		return finapi.Receipt{}, f.refuse
	}
	f.record = finapi.FapiaoRecord{FapiaoID: cmd.FapiaoID, Revision: 1, State: finapi.FapiaoRecordRequested, Type: cmd.Type,
		Notes: []finapi.FapiaoCoveredNote{{InvoiceID: cmd.InvoiceIDs[0], InvoiceDate: f.note.InvoiceDate}}}
	return finapi.Receipt{}, nil
}

func (f *invoicingFIN) GetFapiaoRecord(_ context.Context, _ finapi.GetFapiaoRecord) (finapi.FapiaoRecord, error) {
	return f.record, nil
}

func (f *invoicingFIN) RecordFapiaoIssued(_ context.Context, cmd finapi.RecordFapiaoIssued) (finapi.Receipt, error) {
	f.issued = append(f.issued, cmd)
	return finapi.Receipt{}, nil
}

func (f *invoicingFIN) RecordFapiaoFailed(_ context.Context, cmd finapi.RecordFapiaoFailed) (finapi.Receipt, error) {
	f.failed = append(f.failed, cmd)
	return finapi.Receipt{}, nil
}

type refusingProvider struct{ err error }

func (p refusingProvider) Issue(context.Context, string, finapi.FapiaoRecord) (EInvoiceAnswer, error) {
	if p.err != nil {
		return EInvoiceAnswer{}, p.err
	}
	return EInvoiceAnswer{Reason: "the buyer's taxpayer number is not registered"}, nil
}

// 验收标准_阶段8 十三 (V2.165): a debit note issued is invoiced, one fapiao per note: SPECIAL unless it bills exempt
// international freight forwarding; the stub issues it, a 20-digit number fixed per record, dated not before the note,
// its evidence a reference FIN takes; a note FIN puts on no fapiao is done; a provider's refusal is recorded failed; a
// provider not reached is tried again.
func TestADebitNoteIsInvoiced(t *testing.T) {
	now := time.Date(2026, 12, 22, 17, 0, 0, 0, time.UTC) // the 23rd in China
	clock := func() time.Time { return now }
	fin := &invoicingFIN{note: finapi.DebtorInvoice{InvoiceID: "DN-1", Kind: finapi.KindDebitNote, LegalEntityID: "LE", DebtorPartyID: "party-a",
		InvoiceDate: "2026-12-22", Lines: []finapi.DebtorInvoiceLine{{Treatment: finapi.TaxTaxable}, {Treatment: finapi.TaxPassThrough}}}}
	sub := subscribeFapiao(fin, StubEInvoice{Now: clock}, clock)
	payload, _ := json.Marshal(finapi.EventPayload{SubjectID: "DN-1", JobID: "JOB-1"})
	issued := eventing.Envelope{ID: "E-1", Source: finapi.Source, Type: finapi.DebtorInvoiceIssued, Scope: "T", Payload: payload}
	if !sub.wants(issued) {
		t.Fatal("a debit note issued is the subscriber's")
	}
	if err := sub.handle(context.Background(), issued); err != nil {
		t.Fatal(err)
	}
	if len(fin.asked) != 1 || fin.asked[0].Type != finapi.FapiaoSpecial || fin.asked[0].FapiaoID != "FP-DN-1" || fin.asked[0].InvoiceIDs[0] != "DN-1" ||
		fin.asked[0].ActorID != WorkerActor || len(fin.issued) != 1 {
		t.Fatalf("asked %+v, issued %+v", fin.asked, fin.issued)
	}
	got := fin.issued[0].Fapiao
	evidence := regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9 ._:/#-]{0,198}[A-Za-z0-9._:/#-])?$`) // FIN's evidence reference
	if !regexp.MustCompile(`^[0-9]{20}$`).MatchString(got.Number) || got.Date != "2026-12-23" || !evidence.MatchString(got.EvidenceRef) ||
		!strings.HasPrefix(got.EvidenceRef, "stub:") {
		t.Fatalf("the stub's fapiao: %+v", got)
	}
	again, _ := StubEInvoice{Now: clock}.Issue(context.Background(), "T", fin.record)
	if again.Number != got.Number {
		t.Fatalf("the same record, another number: %s %s", again.Number, got.Number)
	}
	fin.note.InvoiceDate, fin.record.Notes[0].InvoiceDate = "2026-12-24", "2026-12-24"
	if later, _ := (StubEInvoice{Now: clock}).Issue(context.Background(), "T", fin.record); later.Date != "2026-12-24" {
		t.Fatalf("dated before its note: %s", later.Date)
	}

	fin.note.Lines = append(fin.note.Lines, finapi.DebtorInvoiceLine{Treatment: finapi.TaxExemptIntlFreight})
	fin.asked, fin.issued = nil, nil
	if err := invoiceNote(context.Background(), fin, refusingProvider{}, "T", "DN-1", "c2", clock); err != nil {
		t.Fatal(err)
	}
	if fin.asked[0].Type != finapi.FapiaoOrdinary || len(fin.failed) != 1 || !strings.Contains(fin.failed[0].Reason, "not registered") {
		t.Fatalf("an ordinary fapiao refused: %+v %+v", fin.asked, fin.failed)
	}
	if err := invoiceNote(context.Background(), fin, refusingProvider{err: errors.New("timeout")}, "T", "DN-1", "c3", clock); err == nil {
		t.Fatal("a provider not reached is tried again")
	}
	fin.refuse = fmt.Errorf("%w: fin: FIN_NOT_FAPIAOABLE: a foreign buyer", finapi.ErrRejected)
	fin.issued = nil
	if err := invoiceNote(context.Background(), fin, StubEInvoice{Now: clock}, "T", "DN-1", "c4", clock); err != nil || len(fin.issued) != 0 {
		t.Fatalf("a note on no fapiao: %v %+v", err, fin.issued)
	}
	fin.refuse = finapi.ErrIdempotencyConflict // asked before, at another time: the record is answered as it stands
	fin.record.State, fin.issued = finapi.FapiaoRecordIssued, nil
	if err := invoiceNote(context.Background(), fin, StubEInvoice{Now: clock}, "T", "DN-1", "c4", clock); err != nil || len(fin.issued) != 0 {
		t.Fatalf("handled again: %v %+v", err, fin.issued)
	}
	fin.refuse = fmt.Errorf("%w: fin: FIN_BILLING_PROFILE_STALE", finapi.ErrRejected)
	if err := invoiceNote(context.Background(), fin, StubEInvoice{Now: clock}, "T", "DN-1", "c5", clock); err == nil {
		t.Fatal("a stale billing profile is the finance team's to set right")
	}
}
