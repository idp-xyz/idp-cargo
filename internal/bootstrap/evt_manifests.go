package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"strings"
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
//     tenant set evt.HouseManifestAirLimit. A change after the limit is the change application's (V2.152), not a case. By sea a
//     booking without its CY cut-off leaves the limit unknown: a case at once, for the cut-off to be entered, HIGH once the
//     limit passed whatever it is (V2.201; 验收标准_阶段12_试点准备.md 九 2); another case follows by the limit once it is known. A
//     hand-over made meanwhile recorded the latest the limit could be: with no cut-off left to enter, or one later than that,
//     the case is by that time, as by a limit.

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

// limitOf answers a house manifest's time limit now, and where it comes from, or why there is none.
type limitOf func(m cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error)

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
		filing, err := filingLimit(m, limit)
		if err != nil {
			return nil, err
		}
		if filing.Unknown == cusapi.NoLimitCYCutOff {
			out = append(out, r.unknownLimit(m, filing, value, at, where))
			continue
		}
		due, source := filing.At, filing.Source
		if filing.Unknown == cusapi.NoLimitAtHandOver { // nothing to enter any more (the recheck of V2.201, L2)
			due, source = filing.NoLaterThan, "the latest its limit could be when it was handed over, not known then"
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

// unknownLimit is the case of a house manifest whose time limit is not known, its bookings lacking their CY cut-off
// (V2.201). Its key has the latest the limit can be, as a known limit's has the limit: a booking
// that sails at another time is judged afresh (its review, L2). The bookings named are those of the time it was written;
// the manifest's page names the ones that lack it now.
func (r manifestRead) unknownLimit(m cusapi.HouseManifest, limit cusapi.ManifestTimeLimit, setting string, at time.Time, where string) evtapi.Trigger {
	t := evtapi.Trigger{Key: "CUS:" + m.ManifestID + ":DEADLINE:UNKNOWN", Kind: evtapi.CaseManifestDeadline, Severity: evtapi.SeverityMedium,
		Role: RoleDocs, SubjectKind: evtapi.SubjectShipment, SubjectID: r.shipment, Since: at.UTC(), Where: where}
	passed := !limit.NoLaterThan.IsZero() && !at.Before(limit.NoLaterThan)
	if !limit.NoLaterThan.IsZero() {
		t.Key += ":" + stamp(limit.NoLaterThan)
	}
	t.Why = fmt.Sprintf("the time limit of house manifest %s is not known: booking %s has no CY cut-off; enter it on the booking", m.ManifestID,
		firstOf(limit.Bookings, 3))
	switch {
	case passed:
		t.Severity = evtapi.SeverityHigh
		t.Why += fmt.Sprintf("; the limit passed by %s at the latest, and customs has not accepted the manifest", stamp(limit.NoLaterThan))
	case !limit.NoLaterThan.IsZero():
		t.Why += fmt.Sprintf("; the limit is %s at the latest", stamp(limit.NoLaterThan))
	}
	accepted, ok := firstAcceptance(m)
	switch {
	case ok:
		t.Resolution = fmt.Sprintf("customs accepted it (receipt %s)", accepted.ReceiptID)
	case setting == evtapi.SettingWhenMissed && !passed: // the tenant asks for a case only once the limit passed
		t.Resolution = "the time limit has not passed for sure"
	default:
		t.Active = true
	}
	return t
}

// firstOf names the first n of a list and how many more there are: a case's text has a length (the review of V2.201, L3).
func firstOf(list []string, n int) string {
	if len(list) <= n {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(list[:n], ", "), len(list)-n)
}

// filingLimit is the time limit of a house manifest's filing as CUS judges a late change by it (its FilingLimit; 十八 1): the
// one its first hand-over recorded (neither blocked nor failed), else now's; not later than the latest it could be at a
// hand-over made while it was not known (the review of V2.201, M1).
func filingLimit(m cusapi.HouseManifest, limit limitOf) (cusapi.ManifestTimeLimit, error) {
	var latest time.Time
	for _, h := range m.HandOvers {
		switch {
		case h.Status == cusapi.SubmissionBlocked || h.Status == cusapi.SubmissionFailed:
		case !h.DeadlineAt.IsZero():
			if latest.IsZero() || !h.DeadlineAt.After(latest) {
				return cusapi.ManifestTimeLimit{At: h.DeadlineAt.UTC(), Source: fmt.Sprintf("recorded with hand-over %s: %s", h.SubmissionID, h.DeadlineSource)}, nil
			}
		case !h.DeadlineNoLaterThan.IsZero() && (latest.IsZero() || h.DeadlineNoLaterThan.Before(latest)):
			latest = h.DeadlineNoLaterThan.UTC()
		}
	}
	now, err := limit(m)
	if err != nil || latest.IsZero() || !now.At.IsZero() && !now.At.After(latest) {
		return now, err
	}
	if !now.NoLaterThan.IsZero() && now.NoLaterThan.Before(latest) {
		latest = now.NoLaterThan
	}
	if now.Unknown == cusapi.NoLimitCYCutOff { // still for people to enter
		now.NoLaterThan = latest
		return now, nil
	}
	return cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitAtHandOver, NoLaterThan: latest}, nil
}

// manifestMode is a house manifest's transport mode, as its first version's data states it.
func manifestMode(m cusapi.HouseManifest) string {
	if len(m.Versions) == 0 {
		return ""
	}
	return m.Versions[0].Content.Mode
}
