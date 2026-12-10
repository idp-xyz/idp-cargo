package domain

// V2.137 (the owner's seventeenth decision; 设计_费用变更类型与货物状况组合.md 二, 五): every version of a cost after the
// first names its change type, derived by FIN or stated as a DATA_CORRECTION; a creditor invoice's cancellation names its
// kind, and a carrier's correction the carrier's document, whose kind follows the invoice's tax document.

import (
	"errors"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

func TestEveryRevisionOfAPoolCostNamesItsChangeType(t *testing.T) {
	p := pool(t, airBasis())
	recordCost(t, p, "AIR_FREIGHT", cny(100_000), MethodChargeable)
	steps := []struct {
		name       string
		amount     int64
		currency   string
		correction bool
		want       string
	}{
		{"raised", 120_000, "CNY", false, ChangeAmountIncrease},
		{"lowered", 90_000, "CNY", false, ChangeAmountDecrease},
		{"the same amount, the party confirmed", 90_000, "CNY", false, ChangeAmountUnchanged},
		{"in dollars", 13_000, "USD", false, ChangeCurrency},
		{"our own entry error, lowered", 12_000, "USD", true, ChangeDataCorrection},
		{"our own entry error, in yuan", 85_000, "CNY", true, ChangeDataCorrection},
	}
	for i, s := range steps {
		in := SideInput{PartyID: "CARRIER-1", PartyRevision: 3, Amount: cny(s.amount)}
		in.Amount.Currency = kernel.CurrencyCode(s.currency)
		if err := p.ReviseCostAs(1, i+1, LineScope{}, in, s.name, "", s.correction, policy(t), "ops-1", hour(4)); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if v := p.State().Lines[0].Versions[i+1]; v.ChangeType != s.want {
			t.Fatalf("%s: %s, want %s", s.name, v.ChangeType, s.want)
		}
	}
	if v := p.State().Lines[0].Versions[0]; v.ChangeType != "" {
		t.Fatalf("a first version names a change: %s", v.ChangeType)
	}
	if err := p.releaseCost(1, len(steps)+1, "the carrier did not fly it", "acct-1", hour(5)); err != nil {
		t.Fatal(err)
	}
	if v := p.State().Lines[0].Versions[len(steps)+1]; v.ChangeType != ChangeCancellation || v.CreditVoucher != "" {
		t.Fatalf("the release: %+v", v)
	}
}

func TestEveryRevisionOfAJobsCostSideNamesItsChangeType(t *testing.T) {
	p := policy(t)
	j := job(t, p)
	if err := j.RecordLine("AIR_FREIGHT", "", nil, &SideInput{PartyID: "airline-mu", Amount: usd(95_000)}, "the airline's rate", p, "fin-1", hour(3)); err != nil {
		t.Fatal(err)
	}
	if err := j.ReviseSideAs(1, SideCost, 1, SideInput{PartyID: "airline-mu", Amount: usd(96_000)}, "the airline's surcharge", false, p, "fin-1",
		hour(4)); err != nil {
		t.Fatal(err)
	}
	if err := j.ReviseSideAs(1, SideCost, 2, SideInput{PartyID: "airline-mu", Amount: usd(69_000)}, "keyed 96,000 for 69,000", true, p, "fin-1",
		hour(4)); err != nil {
		t.Fatal(err)
	}
	if err := j.ReviseSideAs(1, SideSell, 0, SideInput{PartyID: "party-a", Amount: usd(120_000)}, "a sell side", true, p, "fin-1",
		hour(4)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a data correction stated on a sell side: %v", err)
	}
	if err := j.RecordLine("DOC_FEE", "", &SideInput{PartyID: "party-a", Amount: cny(30_000)}, nil, "the document fee", p, "fin-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	if err := j.ReviseSideAs(2, SideCost, 0, SideInput{Amount: cny(5_000)}, "courier", true, p, "fin-1", hour(4)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a data correction stated on a first cost version: %v", err)
	}
	if err := j.ReleaseCost(1, 3, "the airline waived it", "fin-1", hour(5)); err != nil {
		t.Fatal(err)
	}
	cost := j.State().Lines[0].Cost
	for i, want := range []string{"", ChangeAmountIncrease, ChangeDataCorrection, ChangeCancellation} {
		if cost[i].ChangeType != want {
			t.Fatalf("cost version %d: %q, want %q", i+1, cost[i].ChangeType, want)
		}
	}
}

func TestACancellationNamesItsKindAndTheCarriersDocumentByTheTaxDocument(t *testing.T) {
	cases := []struct {
		name, tax, kind, doc, number string
		ok                           bool
	}{
		{"our entry error", TaxDocSpecialFapiao, CancelDataCorrection, "", "", true},
		{"our entry error naming a document", TaxDocForeignInvoice, CancelDataCorrection, CorrectionCreditNote, "CN 1", false},
		{"no kind", TaxDocForeignInvoice, "", "", "", false},
		{"an unknown kind", TaxDocForeignInvoice, "WITHDRAWN", "", "", false},
		{"a special fapiao by its red letter", TaxDocSpecialFapiao, CancelCarrierCorrection, CorrectionRedLetterSpecialFapiao, "25312000000098765432", true},
		{"a special fapiao by an ordinary red letter", TaxDocSpecialFapiao, CancelCarrierCorrection, CorrectionRedLetterOrdinaryFapiao, "2531200", false},
		{"a special fapiao by a credit note", TaxDocSpecialFapiao, CancelCarrierCorrection, CorrectionCreditNote, "CN 1", false},
		{"an ordinary fapiao by its red letter", TaxDocOrdinaryFapiao, CancelCarrierCorrection, CorrectionRedLetterOrdinaryFapiao, "2531200", true},
		{"an ordinary fapiao by a special red letter", TaxDocOrdinaryFapiao, CancelCarrierCorrection, CorrectionRedLetterSpecialFapiao, "2531200", false},
		{"a foreign invoice by a credit note", TaxDocForeignInvoice, CancelCarrierCorrection, CorrectionCreditNote, "MU CN-7", true},
		{"a foreign invoice by a corrected invoice", TaxDocForeignInvoice, CancelCarrierCorrection, CorrectionCorrectedInvoice, "MU-2026-0042A", true},
		{"a foreign invoice by a replacement", TaxDocForeignInvoice, CancelCarrierCorrection, CorrectionReplacementInvoice, "MU-2026-0043", true},
		{"a foreign invoice by a red letter", TaxDocForeignInvoice, CancelCarrierCorrection, CorrectionRedLetterSpecialFapiao, "2531200", false},
		{"no tax document, by a credit note", "", CancelCarrierCorrection, CorrectionCreditNote, "CN 1", true},
		{"a carrier's correction with no document", TaxDocForeignInvoice, CancelCarrierCorrection, "", "", false},
		{"a carrier's correction with no number", TaxDocForeignInvoice, CancelCarrierCorrection, CorrectionCreditNote, "", false},
		{"a number not a document's", TaxDocForeignInvoice, CancelCarrierCorrection, CorrectionCreditNote, " CN", false},
	}
	for _, tc := range cases {
		in := invoiceInput(CreditorLineInput{ChargeCode: "AIR_FREIGHT", Amount: 110_000})
		in.TaxDocumentKind, in.TaxDocumentNumber = tc.tax, ""
		if tc.tax != "" {
			in.TaxDocumentNumber = "25312000000012345678"
		}
		c, err := RecordCreditorInvoice("T", in, "ap-1", hour(4))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		c.SetPaid(0)
		doc := CorrectionDocument{Kind: tc.doc, Number: tc.number}
		err = c.Cancel("the carrier withdrew it", tc.kind, doc, []AccrualTarget{poolAccrual()}, "ap-1", hour(5))
		if tc.ok != (err == nil) || err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if st := c.State(); tc.ok && (st.State != CreditorCancelled || st.CancelKind != tc.kind || st.Correction != doc) {
			t.Errorf("%s: %+v", tc.name, st)
		}
	}
}

// The owner's nineteenth decision, M1 (V2.137): a carried attribution follows the carrier's final invoice by its ratio,
// whatever F9 says, from where it was stated. H03's loss 200.00 and exception cost 300.00 are stated at the accrual of
// CNY 3,000.00; the final invoice is 2,700.00 (both scaled by 0.9 under KEEP_AMOUNT); restated at that final cost as 170.00
// and 270.00, the invoice is cancelled and another closes the line at 2,400.00: the attribution follows 2,400 / 2,700 (it
// was stated at a final cost already: 151.11 and 240.00), not 2,400 / 3,000 (136.00 and 216.00).
func TestACarriedAttributionFollowsTheFinalInvoiceByItsRatio(t *testing.T) {
	p := stated(t, cny(300_000), 20_000, 30_000)
	final := func(amount int64) { p.Matched(map[int]Consumption{1: {Amount: amount, Local: amount, Final: true}}) }
	carried := func(name string, h int, loss, exception int64) {
		t.Helper()
		b := boxAAfter()
		if err := p.Preview(ApportionInput{Jobs: boxAJobs()}, b, "ops-2", hour(h)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		x := p.State().Previews[lastPreview(p)-1].Lines[0].Attributions[0]
		e, err := p.PreviewEffect(lastPreview(p), SubmitInput{Basis: b, Jobs: boxAJobs()})
		if err != nil {
			t.Fatal(err)
		}
		var said string
		for _, r := range e.Reasons {
			if r.ShipmentID == "H03" {
				said = r.Says
			}
		}
		if !x.Carried || !x.ByRatio || x.Loss != loss || x.Exception != exception || !strings.Contains(said, "the carrier's final invoice by its ratio") {
			t.Fatalf("%s: %+v %q", name, x, said)
		}
		if err := p.Submit(lastPreview(p), SubmitInput{Basis: b, Jobs: boxAJobs()}, "fin-1", hour(h)); err != nil {
			t.Fatal(err)
		}
	}
	final(270_000)
	carried("the final invoice at 2,700.00 under KEEP_AMOUNT", 40, 18_000, 27_000)
	carried("once more, not scaled twice", 41, 18_000, 27_000)
	restated := attribution(1, "H03", 17_000, 27_000, PartyWarehouse)
	restated.Reason = "confirmed at the carrier's invoice"
	if err := attributedUnder(RuleSettings{}, p, "ops-2", "fin-1", 42, restated); err != nil {
		t.Fatal(err)
	}
	final(240_000)
	carried("another final invoice, at 2,400.00", 43, 15_111, 24_000)
}

// The review's re-check, N1: a line in another currency partly matched at an accounting rate other than its accrual's
// (so its local cost is not the version's) when H03's loss of USD 100.00 is stated, then raised by hand from USD 1,000.00
// to 1,200.00, then closed by the final invoice at 1,100.00. The attribution was not stated at a final cost: F9 takes the
// change by hand and the ratio the carrier's part. KEEP_AMOUNT 100.00 x 1,100 / 1,200 = 91.67; KEEP_RATIO 100.00 x 1,100 /
// 1,000 = 110.00; RECONFIRM asks for it again.
func TestAPartlyMatchedForeignLineFollowsTheFinalInvoiceFromItsAccrual(t *testing.T) {
	for _, c := range []struct {
		rules RuleSettings
		loss  int64
	}{{RuleSettings{}, 9_167}, {RuleSettings{F9: F9KeepRatio}, 11_000}, {RuleSettings{F9: F9Reconfirm}, 0}} {
		p := pool(t, boxA())
		recordCost(t, p, "OCEAN_FREIGHT", usd(100_000), MethodChargeable)
		if err := apportion(p, ApportionInput{Jobs: boxAJobs()}, boxA(), "fin-1", hour(4)); err != nil {
			t.Fatal(err)
		}
		v1 := p.State().Lines[0].Versions[0]
		p.Matched(map[int]Consumption{1: {Amount: 60_000, Local: v1.Local*6/10 + 5_000}}) // partly matched at another rate
		if err := attributedUnder(c.rules, p, "ops-2", "fin-1", 30, attribution(1, "H03", 10_000, 0, "")); err != nil {
			t.Fatal(err)
		}
		if _, la := latest(t, p, 1); la.Amount != 100_000 || la.Local == v1.Local {
			t.Fatalf("stated at %d (%d local), the version's local %d", la.Amount, la.Local, v1.Local)
		}
		if err := p.ReviseCost(1, 1, SideInput{Amount: usd(120_000)}, "the carrier's surcharge, by hand", policy(t), "fin-1", hour(31)); err != nil {
			t.Fatal(err)
		}
		v2 := p.State().Lines[0].Versions[1]
		p.Matched(map[int]Consumption{1: {Amount: 110_000, Local: v2.Local * 11 / 12, Final: true}})
		err := attributedUnder(c.rules, p, "ops-2", "fin-1", 32)
		if c.rules.F9 == F9Reconfirm {
			if !errors.Is(err, ErrAttributionReconfirm) {
				t.Fatalf("RECONFIRM: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.rules.F9, err)
		}
		if _, la := latest(t, p, 1); la.Attributions[0].Loss != c.loss || !la.Attributions[0].ByRatio {
			t.Fatalf("%q: %+v", c.rules.F9, la.Attributions[0])
		}
	}
}
