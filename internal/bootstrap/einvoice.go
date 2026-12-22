package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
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
// again answers the same) or refuses it with the reason. An error is a failure to reach it: the event is tried again.
type EInvoiceProvider interface {
	Issue(ctx context.Context, tenant string, record finapi.FapiaoRecord) (EInvoiceAnswer, error)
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
	RecordFapiaoIssued(ctx context.Context, cmd finapi.RecordFapiaoIssued) (finapi.Receipt, error)
	RecordFapiaoFailed(ctx context.Context, cmd finapi.RecordFapiaoFailed) (finapi.Receipt, error)
}

// fapiaoType is the fapiao a debit note asks for (十三 3, 待税务顾问确认): SPECIAL, which the buyer deducts its input VAT
// with, unless the note bills exempt international freight forwarding, which a SPECIAL fapiao does not take.
func fapiaoType(note finapi.DebtorInvoice) string {
	for _, l := range note.Lines {
		if l.Treatment == finapi.TaxExemptIntlFreight {
			return finapi.FapiaoOrdinary
		}
	}
	return finapi.FapiaoSpecial
}

// fapiaoIDOf is the fapiao record a debit note asks for: one per note.
func fapiaoIDOf(note string) string { return "FP-" + note }

// subscribeFapiao: a debit note issued is invoiced, one fapiao per note (十三 3).
func subscribeFapiao(fin fapiaoFIN, provider EInvoiceProvider, now func() time.Time) subscription {
	const name = "fin.fapiao"
	return subscription{name: name, wants: func(e eventing.Envelope) bool {
		return e.Source == finapi.Source && e.Type == finapi.DebtorInvoiceIssued && subjectOf(e) != ""
	}, handle: func(ctx context.Context, e eventing.Envelope) error {
		return invoiceNote(ctx, fin, provider, e.Scope, subjectOf(e), commandOf(name, e), now)
	}}
}

// invoiceNote asks for a debit note's fapiao, has the provider issue it and records the answer. A note FIN puts on no
// fapiao (not a Chinese enterprise buyer, nothing but disbursements) or that another record covers (asked by hand) is
// done; a record answered already is left as it is.
func invoiceNote(ctx context.Context, fin fapiaoFIN, provider EInvoiceProvider, tenant, noteID, command string, now func() time.Time) error {
	note, err := fin.GetDebtorInvoice(ctx, finapi.GetDebtorInvoice{TenantID: tenant, InvoiceID: noteID})
	if err != nil {
		return err
	}
	if note.Kind != finapi.KindDebitNote {
		return nil
	}
	id := fapiaoIDOf(noteID)
	_, err = fin.RequestFapiao(ctx, finapi.RequestFapiao{CommandID: command + ":request", TenantID: tenant, ActorID: WorkerActor, FapiaoID: id,
		LegalEntityID: note.LegalEntityID, DebtorPartyID: note.DebtorPartyID, Type: fapiaoType(note), InvoiceIDs: []string{noteID}, OccurredAt: now()})
	if errors.Is(err, finapi.ErrRejected) && (strings.Contains(err.Error(), "FIN_NOT_FAPIAOABLE") || strings.Contains(err.Error(), "FIN_FAPIAO_COVERS")) {
		return nil
	}
	// asked already, by this subscriber handling the event before at another time (as the other subscribers do, 六之二)
	if err = ignore(err, finapi.ErrIdempotencyConflict); err != nil {
		return err
	}
	record, err := fin.GetFapiaoRecord(ctx, finapi.GetFapiaoRecord{TenantID: tenant, FapiaoID: id})
	if err != nil || record.State != finapi.FapiaoRecordRequested {
		return err
	}
	answer, err := provider.Issue(ctx, tenant, record)
	if err != nil {
		return fmt.Errorf("the e-invoice provider: %w", err)
	}
	if !answer.Issued {
		_, err = fin.RecordFapiaoFailed(ctx, finapi.RecordFapiaoFailed{CommandID: command + ":failed", TenantID: tenant, ActorID: WorkerActor, FapiaoID: id,
			ExpectedRevision: record.Revision, Reason: "the e-invoice provider refused it: " + answer.Reason, OccurredAt: now()})
		return ignore(err, finapi.ErrIdempotencyConflict)
	}
	_, err = fin.RecordFapiaoIssued(ctx, finapi.RecordFapiaoIssued{CommandID: command + ":issued", TenantID: tenant, ActorID: WorkerActor, FapiaoID: id,
		ExpectedRevision: record.Revision, Fapiao: finapi.FapiaoEvidence{Number: answer.Number, Date: answer.Date, EvidenceRef: answer.EvidenceRef},
		OccurredAt: now()})
	return ignore(err, finapi.ErrIdempotencyConflict)
}
