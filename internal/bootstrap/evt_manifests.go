package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"time"

	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// House manifests joined to tracking (V2.153; 验收标准_阶段7_报关与舱单.md 六 V2.151 5, 十七), read from CUS's queries at
// every view and refresh:
//
//   - HOUSE_MANIFEST_ACCEPTED (documents): the earliest acceptance that counts (verified, not disputed) of the shipment's
//     house manifests not ended, at customs' time on it; an L0 manifest's too, as we record its receipts. Once customs
//     deleted it, the step waits for the next manifest's acceptance.
//   - the cases (the house's scope, the documents staff's), of an L1 manifest not ended (one we hand over):
//     MANIFEST_RETURNED (MEDIUM) of a hand-over customs returned, until customs answers one handed over after it;
//     MANIFEST_DEADLINE, while customs never accepted it and its latest version is no deletion, from its time limit less the
//     lead of evt.LeadHouseManifest (MEDIUM; HIGH once the limit passed): the limit its first hand-over recorded (as CUS's
//     art. 31 rule, 十八 1; the review of V2.153, L1), else counted at the refresh (manifestLimit), by air only once the
//     tenant set evt.HouseManifestAirLimit. A change after the limit is the change application's (V2.152), not a case.

// manifestRead is what CUS holds of a shipment's house manifests.
type manifestRead struct {
	shipment  string
	manifests []cusapi.HouseManifest
}

// manifestsOf reads a shipment's house manifests, open or ended.
func (s *EVTSources) manifestsOf(ctx context.Context, tenant, shipment string) (manifestRead, error) {
	out := manifestRead{shipment: shipment}
	if s.cus == nil {
		return out, nil
	}
	var err error
	out.manifests, err = s.cus.ListHouseManifestsOfShipments(ctx, cusapi.ListHouseManifestsOfShipments{TenantID: tenant, ShipmentIDs: []string{shipment}})
	return out, err
}

// firstAcceptance is a house manifest's earliest acceptance that counts.
func firstAcceptance(m cusapi.HouseManifest) (cusapi.CustomsReceipt, bool) {
	var first cusapi.CustomsReceipt
	for _, r := range m.Receipts {
		if r.Kind == cusapi.ManifestReceiptAccepted && r.Status == cusapi.ReceiptStatusVerified && (first.ReceiptID == "" || r.CustomsAt.Before(first.CustomsAt)) {
			first = r
		}
	}
	return first, first.ReceiptID != ""
}

// counted reports whether a receipt of the hand-over counts: customs answered it.
func counted(m cusapi.HouseManifest, submission string) bool {
	return slices.ContainsFunc(m.Receipts, func(r cusapi.CustomsReceipt) bool {
		return r.SubmissionID == submission && r.Status == cusapi.ReceiptStatusVerified
	})
}

// facts are the shipment's house manifest step.
func (r manifestRead) facts() []evtapi.Fact {
	var first cusapi.CustomsReceipt
	var of string
	for _, m := range r.manifests {
		if a, ok := firstAcceptance(m); ok && m.Status == cusapi.ManifestOpen && (first.ReceiptID == "" || a.CustomsAt.Before(first.CustomsAt)) {
			first, of = a, m.ManifestID
		}
	}
	if first.ReceiptID == "" {
		return nil
	}
	return []evtapi.Fact{{Code: evtapi.HouseManifestAccepted, Classifier: evtapi.Actual, At: first.CustomsAt.UTC(), Source: sourceCUS,
		Reference: fmt.Sprintf("house manifest %s, receipt %s", of, first.ReceiptID), RecordedAt: first.ReceivedAt.UTC()}}
}

// limitOf answers a house manifest's time limit now, and where it comes from.
type limitOf func(m cusapi.HouseManifest) (time.Time, string, error)

// triggers are the shipment's house manifest cases; cfg nil: the time limit is not checked (a refresh of a past time).
func (r manifestRead) triggers(cfg evtSettings, at time.Time, limit limitOf) ([]evtapi.Trigger, error) {
	var out []evtapi.Trigger
	for _, m := range r.manifests {
		if m.Level != cusapi.LevelL1 || m.Status != cusapi.ManifestOpen {
			continue
		}
		where := "GET /v1/house-manifests/" + m.ManifestID
		receipt := func(id string) (cusapi.CustomsReceipt, bool) {
			i := slices.IndexFunc(m.Receipts, func(x cusapi.CustomsReceipt) bool { return x.ReceiptID == id })
			if i < 0 {
				return cusapi.CustomsReceipt{}, false
			}
			return m.Receipts[i], true
		}
		for i, h := range m.HandOvers {
			if h.Status != cusapi.SubmissionReturned {
				continue
			}
			var returned cusapi.CustomsReceipt
			for _, o := range h.Outcomes {
				if x, ok := receipt(o.EvidenceRef); o.Outcome == cusapi.OutcomeReturned && ok {
					returned = x
				}
			}
			if returned.ReceiptID == "" {
				continue
			}
			t := evtapi.Trigger{Key: "CUS:" + m.ManifestID + ":RETURNED:" + h.SubmissionID, Kind: evtapi.CaseManifestReturned, Severity: evtapi.SeverityMedium,
				Role: RoleDocs, SubjectKind: evtapi.SubjectShipment, SubjectID: r.shipment, Since: returned.ReceivedAt.UTC(), Where: where,
				Why: fmt.Sprintf("customs returned house manifest %s version %d (hand-over %s, receipt %s): %s", m.ManifestID, h.Version, h.SubmissionID,
					returned.ReceiptID, returned.Reason), Active: true}
			for _, later := range m.HandOvers[i+1:] {
				if counted(m, later.SubmissionID) {
					t.Active, t.Resolution = false, fmt.Sprintf("customs answered house manifest %s handed over again (hand-over %s)", m.ManifestID,
						later.SubmissionID)
				}
			}
			out = append(out, t)
		}
		// a manifest whose house is gone is deleted, not filed (the review of V2.153, M1); filed again when it came back (N2)
		deleting := len(m.Versions) > 0 && m.Versions[len(m.Versions)-1].Purpose == cusapi.ManifestPurposeDelete
		if cfg == nil || deleting {
			continue
		}
		value, lead := cfg.minutes(evtapi.SettingLeadHouseManifest)
		if value != evtapi.SettingAhead && value != evtapi.SettingWhenMissed {
			continue
		}
		due, source := recordedLimit(m)
		if due.IsZero() {
			var err error
			if due, source, err = limit(m); err != nil {
				return nil, err
			}
		}
		if due.IsZero() {
			continue
		}
		from := due.Add(-lead)
		t := evtapi.Trigger{Key: "CUS:" + m.ManifestID + ":DEADLINE:" + stamp(due), Kind: evtapi.CaseManifestDeadline, Severity: evtapi.SeverityMedium,
			Role: RoleDocs, SubjectKind: evtapi.SubjectShipment, SubjectID: r.shipment, Since: from, Where: where,
			Why: fmt.Sprintf("house manifest %s is due by %s (%s) and customs has not accepted it", m.ManifestID, stamp(due), source)}
		accepted, ok := firstAcceptance(m)
		switch {
		case ok:
			t.Resolution = fmt.Sprintf("customs accepted it (receipt %s)", accepted.ReceiptID)
		case at.Before(from):
			t.Resolution = "the time limit is no longer near: it is " + stamp(due)
		default:
			t.Active = true
			if !at.Before(due) {
				t.Severity = evtapi.SeverityHigh
				t.Why = fmt.Sprintf("house manifest %s was due by %s (%s) and customs has not accepted it", m.ManifestID, stamp(due), source)
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// recordedLimit is the time limit a house manifest's first hand-over recorded (neither blocked nor failed), as CUS
// judges a late change by it (十八 1); zero with none.
func recordedLimit(m cusapi.HouseManifest) (time.Time, string) {
	for _, h := range m.HandOvers {
		if h.Status != cusapi.SubmissionBlocked && h.Status != cusapi.SubmissionFailed && !h.DeadlineAt.IsZero() {
			return h.DeadlineAt.UTC(), fmt.Sprintf("recorded with hand-over %s: %s", h.SubmissionID, h.DeadlineSource)
		}
	}
	return time.Time{}, ""
}

// manifestMode is a house manifest's transport mode, as its first version's data states it.
func manifestMode(m cusapi.HouseManifest) string {
	if len(m.Versions) == 0 {
		return ""
	}
	return m.Versions[0].Content.Mode
}
