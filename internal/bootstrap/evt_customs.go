package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"time"

	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// Export customs joined to tracking (V2.151; 验收标准_阶段7_报关与舱单.md 六 V2.150 7, 十三), read from CUS's queries at
// every view and refresh, as the other contexts' facts are:
//
//   - CUSTOMS_ACCEPTED: the first acceptance, release or clearance that counts (verified, not disputed), at customs' time
//     on it: customs releases and clears only a declaration it accepted, and an exporter's case is often released on
//     customs' document alone (the review of V2.151, M3; the recheck, N1: across the case's filings, the earliest);
//   - CUSTOMS_RELEASED: the shipment's release evidence in force, at the latest customs' time of the receipts it rests
//     on, recorded when it was issued; revoked, the step is pending again;
//   - the cases (the house's scope, the documents staff's): CUSTOMS_HOLD (HIGH) while a filing is held, one key per
//     filing (a hand-over, or an exporter's case's declaration number); DECLARATION_REJECTED (MEDIUM) of a broker case's
//     declaration whose hand-over customs rejected, until customs answers the declaration filed again. An exporter's
//     case raises no rejection case: the customer files it, and the cut-off check still watches its release.
//
// The customs steps apply only to a shipment whose orders say who files its export declaration, or that has a case.

// customsRead is what CUS holds of a shipment's export customs: nothing when it has no case.
type customsRead struct {
	shipment string
	caseID   string
	receipts []cusapi.CustomsReceipt
	release  cusapi.CustomsRelease
	filings  []cusapi.Filing // an exporter's case's, one per declaration number
	decls    []cusapi.ExportDeclaration
}

// customsOf reads a shipment's case (not cancelled), its receipts and release evidence, and its declarations.
func (s *EVTSources) customsOf(ctx context.Context, tenant, shipment string) (customsRead, error) {
	out := customsRead{shipment: shipment}
	cases, err := s.cus.ListCustomsCasesOfShipments(ctx, cusapi.ListCustomsCasesOfShipments{TenantID: tenant, ShipmentIDs: []string{shipment}})
	if err != nil || len(cases) == 0 {
		return out, err
	}
	c := cases[0]
	out.caseID = c.CaseID
	rec, err := s.cus.ListCustomsReceipts(ctx, cusapi.ListCustomsReceipts{TenantID: tenant, CaseID: c.CaseID})
	if err != nil {
		return out, err
	}
	out.receipts, out.release, out.filings = rec.Receipts, rec.ReleaseNow, rec.Filings
	if out.decls, err = s.cus.ListDeclarationsOfCase(ctx, cusapi.ListDeclarationsOfCase{TenantID: tenant, CaseID: c.CaseID}); err != nil {
		return out, err
	}
	return out, nil
}

func (c customsRead) receipt(id string) (cusapi.CustomsReceipt, bool) {
	i := slices.IndexFunc(c.receipts, func(r cusapi.CustomsReceipt) bool { return r.ReceiptID == id })
	if i < 0 {
		return cusapi.CustomsReceipt{}, false
	}
	return c.receipts[i], true
}

// facts are the shipment's customs steps.
func (c customsRead) facts() []evtapi.Fact {
	var out []evtapi.Fact
	pick := func(kinds ...string) *cusapi.CustomsReceipt {
		var f *cusapi.CustomsReceipt
		for i, r := range c.receipts {
			if slices.Contains(kinds, r.Kind) && r.Status == cusapi.ReceiptStatusVerified && (f == nil || r.CustomsAt.Before(f.CustomsAt)) {
				f = &c.receipts[i]
			}
		}
		return f
	}
	first := pick(cusapi.ReceiptAccepted, cusapi.ReceiptReleased, cusapi.ReceiptCleared) // the recheck of V2.151, N1
	if first != nil {
		out = append(out, evtapi.Fact{Code: evtapi.CustomsAccepted, Classifier: evtapi.Actual, At: first.CustomsAt.UTC(), Source: sourceCUS,
			Reference: fmt.Sprintf("receipt %s (%s), declaration %s", first.ReceiptID, first.Kind, first.DeclarationNo), RecordedAt: first.ReceivedAt.UTC()})
	}
	if c.release.Status == cusapi.ReleaseReleased && len(c.release.Versions) > 0 {
		v := c.release.Versions[len(c.release.Versions)-1]
		var at time.Time
		for _, id := range v.ReceiptIDs {
			if r, ok := c.receipt(id); ok && r.CustomsAt.After(at) {
				at = r.CustomsAt
			}
		}
		if !at.IsZero() {
			out = append(out, evtapi.Fact{Code: evtapi.CustomsReleased, Classifier: evtapi.Actual, At: at.UTC(), Source: sourceCUS,
				Reference: fmt.Sprintf("release evidence %s version %d", c.shipment, v.Version), RecordedAt: v.IssuedAt.UTC()})
		}
	}
	return out
}

func held(kind string) bool { return kind == cusapi.ReceiptInspection || kind == cusapi.ReceiptHeld }

func answered(status string) bool {
	return status != "" && status != cusapi.FilingStatusSubmitted
}

// triggers are the shipment's customs cases.
func (c customsRead) triggers() []evtapi.Trigger {
	if c.caseID == "" {
		return nil
	}
	var out []evtapi.Trigger
	// the filings now, by their key: a hand-over, or a declaration number
	now := map[string]cusapi.Filing{}
	for _, d := range c.decls {
		if d.Filing != nil {
			now[d.Filing.SubmissionID] = *d.Filing
		}
	}
	for _, f := range c.filings {
		now[f.DeclarationNo] = f
	}
	// a hold or an inspection that counts names its filing; the filing's case waits while the filing is held
	var keys []string
	since := map[string]time.Time{}
	for _, r := range c.receipts {
		if !held(r.Kind) || r.Status != cusapi.ReceiptStatusVerified {
			continue
		}
		key := r.SubmissionID
		if key == "" {
			key = r.DeclarationNo
		}
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
		if f, ok := now[key]; ok && f.Held && f.HeldBy == r.ReceiptID || since[key].IsZero() {
			since[key] = r.ReceivedAt.UTC()
		}
	}
	where := "GET /v1/customs-cases/" + c.caseID + "/receipts"
	for _, key := range keys {
		f, ok := now[key]
		t := evtapi.Trigger{Key: "CUS:" + c.caseID + ":HOLD:" + key, Kind: evtapi.CaseCustomsHold, Severity: evtapi.SeverityHigh, Role: RoleDocs,
			SubjectKind: evtapi.SubjectShipment, SubjectID: c.shipment, Since: since[key], Where: where,
			Why: fmt.Sprintf("customs holds filing %s of case %s: receipt %s", key, c.caseID, f.HeldBy), Active: ok && f.Held}
		if !t.Active {
			t.Why = fmt.Sprintf("customs held filing %s of case %s", key, c.caseID)
			t.Resolution = "no longer held: released after the hold, or the filing returned or withdrawn"
		}
		out = append(out, t)
	}
	// a broker case's declaration whose hand-over customs rejected waits until customs answers it filed again
	for _, d := range c.decls {
		for _, h := range d.HandOvers {
			if h.Status != cusapi.SubmissionReturned {
				continue
			}
			var rejection cusapi.CustomsReceipt
			for _, o := range h.Outcomes {
				if r, ok := c.receipt(o.EvidenceRef); o.Outcome == cusapi.OutcomeReturned && ok && r.Kind == cusapi.ReceiptRejected {
					rejection = r
				}
			}
			if rejection.ReceiptID == "" {
				continue
			}
			t := evtapi.Trigger{Key: "CUS:" + d.DeclarationID + ":REJECTED:" + h.SubmissionID, Kind: evtapi.CaseDeclarationRejected,
				Severity: evtapi.SeverityMedium, Role: RoleDocs, SubjectKind: evtapi.SubjectShipment, SubjectID: c.shipment,
				Since: rejection.ReceivedAt.UTC(), Where: "GET /v1/export-declarations/" + d.DeclarationID,
				Why: fmt.Sprintf("customs rejected declaration %s (hand-over %s, receipt %s): %s", d.DeclarationID, h.SubmissionID, rejection.ReceiptID,
					rejection.Reason), Active: true}
			if f := d.Filing; f != nil && f.SubmissionID != h.SubmissionID && answered(f.Status) {
				t.Active, t.Resolution = false, fmt.Sprintf("customs answered declaration %s filed again (hand-over %s: %s)", d.DeclarationID,
					f.SubmissionID, f.Status)
			}
			out = append(out, t)
		}
	}
	return out
}
