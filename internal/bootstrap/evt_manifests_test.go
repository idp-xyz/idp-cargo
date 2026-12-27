package bootstrap

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

func changed(s evtapi.EvtSetting, id string) evtapi.EvtSetting { s.ChangeID = id; return s }

func setting(value string, minutes int64) evtapi.EvtSetting {
	s := evtapi.EvtSetting{Value: value}
	if minutes > 0 {
		s.Param = &minutes
	}
	return s
}

// V2.153 (十七 1): the house manifest step is the earliest acceptance that counts of the shipment's manifests not
// ended, an L0 manifest's too.
func TestHouseManifestFacts(t *testing.T) {
	at := func(h int) time.Time { return evtHour(h) }
	rec := func(id, sub, kind, status string, h int) cusapi.CustomsReceipt {
		return cusapi.CustomsReceipt{ReceiptID: id, SubmissionID: sub, Kind: kind, Status: status, CustomsAt: at(h), ReceivedAt: at(h + 1)}
	}
	r := manifestRead{shipment: "SH-1", manifests: []cusapi.HouseManifest{
		{ManifestID: "HM-OLD", Status: cusapi.ManifestEnded, Level: cusapi.LevelL1, Receipts: []cusapi.CustomsReceipt{
			rec("R-0", "S-0", cusapi.ManifestReceiptAccepted, cusapi.ReceiptStatusVerified, 1)}}, // deleted by customs since
		{ManifestID: "HM-1", Status: cusapi.ManifestOpen, Level: cusapi.LevelL0, Receipts: []cusapi.CustomsReceipt{
			rec("R-1", "", cusapi.ManifestReceiptAccepted, cusapi.ReceiptStatusDisputed, 2),
			rec("R-2", "", cusapi.ManifestReceiptAccepted, cusapi.ReceiptStatusVerified, 4),
			rec("R-3", "", cusapi.ManifestReceiptAccepted, cusapi.ReceiptStatusVerified, 3)}},
	}}
	f := r.facts()
	if len(f) != 1 || f[0].Code != evtapi.HouseManifestAccepted || !f[0].At.Equal(at(3)) || !f[0].RecordedAt.Equal(at(4)) || f[0].Source != sourceCUS ||
		!strings.Contains(f[0].Reference, "HM-1, receipt R-3") {
		t.Fatalf("facts: %+v", f)
	}
	r.manifests = r.manifests[:1]
	if f = r.facts(); len(f) != 0 {
		t.Fatalf("only a deleted manifest accepted: %+v", f)
	}
}

// V2.153 (十七 2): an L1 manifest not ended raises a return case until customs answers one handed over after it, and a
// time limit case from the limit less the lead while customs never accepted it, HIGH once the limit passed.
func TestHouseManifestTriggers(t *testing.T) {
	at := func(h int) time.Time { return evtHour(h) }
	returned := cusapi.HouseManifest{ManifestID: "HM-1", Status: cusapi.ManifestOpen, Level: cusapi.LevelL1,
		HandOvers: []cusapi.ManifestHandOver{
			{SubmissionID: "S-1", Version: 1, Status: cusapi.SubmissionReturned, Outcomes: []cusapi.HandOverOutcome{
				{Outcome: cusapi.OutcomeAcknowledged}, {Outcome: cusapi.OutcomeReturned, EvidenceRef: "R-1"}}},
			{SubmissionID: "S-2", Version: 2, Status: cusapi.SubmissionSent}},
		Receipts: []cusapi.CustomsReceipt{{ReceiptID: "R-1", SubmissionID: "S-1", Kind: cusapi.ManifestReceiptReturned, Status: cusapi.ReceiptStatusVerified,
			Reason: "收货人代码有误", CustomsAt: at(1), ReceivedAt: at(2)}}}
	none := func(cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) { return cusapi.ManifestTimeLimit{}, nil }
	r := manifestRead{shipment: "SH-1", manifests: []cusapi.HouseManifest{returned}}
	got, err := r.triggers(nil, at(3), none)
	if err != nil || len(got) != 1 || !got[0].Active || got[0].Kind != evtapi.CaseManifestReturned || got[0].Severity != evtapi.SeverityMedium ||
		got[0].Role != RoleDocs || got[0].Key != "CUS:HM-1:RETURNED:S-1" || !got[0].Since.Equal(at(2)) || !strings.Contains(got[0].Why, "收货人代码有误") {
		t.Fatalf("returned: %+v %v", got, err)
	}
	answered := returned
	answered.Receipts = append(answered.Receipts[:1:1], cusapi.CustomsReceipt{ReceiptID: "R-2", SubmissionID: "S-2", Kind: cusapi.ManifestReceiptAccepted,
		Status: cusapi.ReceiptStatusVerified, CustomsAt: at(4), ReceivedAt: at(4)})
	r.manifests = []cusapi.HouseManifest{answered}
	if got, _ = r.triggers(nil, at(5), none); len(got) != 1 || got[0].Active || !strings.Contains(got[0].Resolution, "hand-over S-2") {
		t.Fatalf("answered again: %+v", got)
	}
	for _, m := range []cusapi.HouseManifest{{ManifestID: "L0", Status: cusapi.ManifestOpen, Level: cusapi.LevelL0, HandOvers: returned.HandOvers,
		Receipts: returned.Receipts}, {ManifestID: "ENDED", Status: cusapi.ManifestEnded, Level: cusapi.LevelL1, HandOvers: returned.HandOvers,
		Receipts: returned.Receipts}} {
		r.manifests = []cusapi.HouseManifest{m}
		if got, _ = r.triggers(evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingWhenMissed, 0)}, at(100), func(cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) {
			return cusapi.ManifestTimeLimit{At: at(10), Source: "x"}, nil
		}); len(got) != 0 {
			t.Fatalf("%s: %+v", m.ManifestID, got)
		}
	}

	// the time limit: at hour 10, a lead of 60 minutes
	fresh := cusapi.HouseManifest{ManifestID: "HM-2", Status: cusapi.ManifestOpen, Level: cusapi.LevelL1}
	r.manifests = []cusapi.HouseManifest{fresh}
	due := func(cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) {
		return cusapi.ManifestTimeLimit{At: at(10), Source: "booking B-1 line 1 leg 1 CY_FULL_CONTAINER"}, nil
	}
	ahead := evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingAhead, 60)}
	for _, c := range []struct {
		name     string
		cfg      evtSettings
		hour     int
		n        int
		active   bool
		severity string
	}{
		{"not set", evtSettings{}, 11, 0, false, ""},
		{"not checked", evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingNotChecked, 0)}, 11, 0, false, ""},
		{"a past refresh", nil, 11, 0, false, ""},
		{"before the lead", ahead, 8, 1, false, evtapi.SeverityMedium},
		{"within the lead", ahead, 9, 1, true, evtapi.SeverityMedium},
		{"passed", ahead, 10, 1, true, evtapi.SeverityHigh},
		{"only once passed, not yet", evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingWhenMissed, 0)}, 9, 1, false, evtapi.SeverityMedium},
		{"only once passed", evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingWhenMissed, 0)}, 10, 1, true, evtapi.SeverityHigh},
	} {
		got, err := r.triggers(c.cfg, at(c.hour), due)
		if err != nil || len(got) != c.n || c.n == 1 && (got[0].Active != c.active || got[0].Severity != c.severity || got[0].Kind != evtapi.CaseManifestDeadline ||
			got[0].Role != RoleDocs || !strings.HasPrefix(got[0].Key, "CUS:HM-2:DEADLINE:") || !strings.Contains(got[0].Why, "CY_FULL_CONTAINER")) {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	if got, _ = r.triggers(ahead, at(11), none); len(got) != 0 {
		t.Fatalf("no limit: %+v", got)
	}
	// handed over: the limit its first hand-over recorded, not the one counted now (十八 1; the review of V2.153, L1)
	sent := fresh
	sent.HandOvers = []cusapi.ManifestHandOver{{SubmissionID: "S-B", Status: cusapi.SubmissionBlocked, DeadlineAt: at(20)},
		{SubmissionID: "S-1", Status: cusapi.SubmissionSent, DeadlineAt: at(10), DeadlineSource: "booking B-1 line 1 leg 1 ETD"}}
	r.manifests = []cusapi.HouseManifest{sent}
	later := func(cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) {
		return cusapi.ManifestTimeLimit{At: at(30), Source: "the house's limit now"}, nil
	}
	if got, _ = r.triggers(ahead, at(10), later); len(got) != 1 || !got[0].Active || got[0].Severity != evtapi.SeverityHigh ||
		!strings.Contains(got[0].Why, "recorded with hand-over S-1") {
		t.Fatalf("the recorded limit: %+v", got)
	}
	// its house gone, a deletion drafted: deleted, not filed: no time limit case (the review of V2.153, M1)
	sent.Versions = []cusapi.ManifestVersion{{Version: 1, Purpose: cusapi.ManifestPurposeFile}, {Version: 2, Purpose: cusapi.ManifestPurposeDelete}}
	r.manifests = []cusapi.HouseManifest{sent}
	if got, _ = r.triggers(ahead, at(10), later); len(got) != 0 {
		t.Fatalf("a deletion drafted: %+v", got)
	}
	sent.Versions = append(sent.Versions, cusapi.ManifestVersion{Version: 3, Purpose: cusapi.ManifestPurposeFile}) // the house back under its master
	r.manifests = []cusapi.HouseManifest{sent}
	if got, _ = r.triggers(ahead, at(10), later); len(got) != 1 || !got[0].Active {
		t.Fatalf("filed again after a deletion drafted: %+v", got)
	}
	fresh.Receipts = []cusapi.CustomsReceipt{{ReceiptID: "R-9", Kind: cusapi.ManifestReceiptAccepted, Status: cusapi.ReceiptStatusVerified, CustomsAt: at(11)}}
	r.manifests = []cusapi.HouseManifest{fresh}
	if got, _ = r.triggers(ahead, at(12), due); len(got) != 1 || got[0].Active || !strings.Contains(got[0].Resolution, "R-9") {
		t.Fatalf("accepted after the limit: %+v", got)
	}
}

// V2.153 (十七 3, 4): an air manifest's time limit is its first legs' earliest departure less the tenant's figure; none
// while it is not set.
func TestAirManifestLimit(t *testing.T) {
	ctx := context.Background()
	etd := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	r := manifestReads{live: true, bookings: []bookapi.CarrierBooking{capacityBooking("B-1", leg(etd.Add(3*time.Hour))), capacityBooking("B-2", leg(etd))}}
	for _, c := range []struct {
		name string
		cfg  evtSettings
		want time.Time
		why  string
	}{
		{"not set", evtSettings{evtapi.SettingHouseManifestAirLimit: setting(evtapi.SettingNotChecked, 0)}, time.Time{}, cusapi.NoLimitAirNotSet}, // the default
		{"set to none", evtSettings{evtapi.SettingHouseManifestAirLimit: changed(setting(evtapi.SettingNotChecked, 0), "C-AIR")}, time.Time{}, cusapi.NoLimitAirNotChecked},
		{"four hours before", evtSettings{evtapi.SettingHouseManifestAirLimit: changed(setting(evtapi.SettingAhead, 240), "C-AIR")}, etd.Add(-4 * time.Hour), ""},
	} {
		got, err := manifestLimit(ctx, r, r, "T", "SH-1", "AIR", c.cfg, 7)
		source := got.Source
		if err != nil || !got.At.Equal(c.want) || got.Unknown != c.why || (!c.want.IsZero() && (!strings.Contains(source, "booking B-2 line 1 leg 1 ETD") || !strings.Contains(source, "not verified") ||
			!strings.Contains(source, "change C-AIR, settings version 7"))) {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	r.bookings = []bookapi.CarrierBooking{capacityBooking("B-1", leg(time.Time{}))}
	if got, err := manifestLimit(ctx, r, r, "T", "SH-1", "AIR", evtSettings{evtapi.SettingHouseManifestAirLimit: setting(evtapi.SettingAhead, 240)}, 7); err != nil ||
		got.Unknown != cusapi.NoLimitDeparture || !got.At.IsZero() {
		t.Errorf("no departure: %+v %v", got, err)
	}
}

// V2.201 (验收标准_阶段12_试点准备.md 九 2): a manifest whose bookings lack their CY cut-off raises one case at once, for the cut-off to
// be entered, HIGH once the limit passed whatever it is; only then when the tenant asks for a case once passed; none
// when nothing is checked, or for another reason of no limit; closed by customs' acceptance.
func TestUnknownManifestLimit(t *testing.T) {
	at := func(h int) time.Time { return evtHour(h) }
	fresh := cusapi.HouseManifest{ManifestID: "HM-3", Status: cusapi.ManifestOpen, Level: cusapi.LevelL1}
	unknown := func(latest time.Time) limitOf {
		return func(cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) {
			return cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitCYCutOff, Bookings: []string{"B-1", "B-2"}, NoLaterThan: latest}, nil
		}
	}
	ahead := evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingAhead, 60)}
	missed := evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingWhenMissed, 0)}
	for _, c := range []struct {
		name     string
		cfg      evtSettings
		latest   time.Time
		hour     int
		n        int
		active   bool
		severity string
	}{
		{"at once", ahead, at(10), 1, 1, true, evtapi.SeverityMedium},
		{"passed whatever it is", ahead, at(10), 10, 1, true, evtapi.SeverityHigh},
		{"no departure either", ahead, time.Time{}, 90, 1, true, evtapi.SeverityMedium},
		{"only once passed, not yet", missed, at(10), 9, 1, false, evtapi.SeverityMedium},
		{"only once passed", missed, at(10), 10, 1, true, evtapi.SeverityHigh},
		{"not checked", evtSettings{evtapi.SettingLeadHouseManifest: setting(evtapi.SettingNotChecked, 0)}, at(10), 11, 0, false, ""},
		{"not set", evtSettings{}, at(10), 11, 0, false, ""},
	} {
		key := "CUS:HM-3:DEADLINE:UNKNOWN"
		if !c.latest.IsZero() { // another sailing is judged afresh (its review, L2)
			key += ":" + stamp(c.latest)
		}
		r := manifestRead{shipment: "SH-1", manifests: []cusapi.HouseManifest{fresh}}
		got, err := r.triggers(c.cfg, at(c.hour), unknown(c.latest))
		if err != nil || len(got) != c.n || c.n == 1 && (got[0].Active != c.active || got[0].Severity != c.severity || got[0].Kind != evtapi.CaseManifestDeadline ||
			got[0].Role != RoleDocs || got[0].Key != key || !strings.Contains(got[0].Why, "booking B-1, B-2 has no CY cut-off")) {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	accepted := fresh
	accepted.Receipts = []cusapi.CustomsReceipt{{ReceiptID: "R-9", Kind: cusapi.ManifestReceiptAccepted, Status: cusapi.ReceiptStatusVerified, CustomsAt: at(1)}}
	r := manifestRead{shipment: "SH-1", manifests: []cusapi.HouseManifest{accepted}}
	if got, _ := r.triggers(ahead, at(11), unknown(at(10))); len(got) != 1 || got[0].Active || !strings.Contains(got[0].Resolution, "R-9") {
		t.Fatalf("accepted: %+v", got)
	}
	r.manifests = []cusapi.HouseManifest{fresh}
	if got, _ := r.triggers(ahead, at(11), func(cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) {
		return cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitBooking}, nil
	}); len(got) != 0 {
		t.Fatalf("no booking yet: %+v", got)
	}
	// handed over while it was not known: not later than what it could be then, whatever the house's bookings say now (M1)
	sent := fresh
	sent.HandOvers = []cusapi.ManifestHandOver{{SubmissionID: "S-B", Status: cusapi.SubmissionBlocked, DeadlineNoLaterThan: at(2)},
		{SubmissionID: "S-1", Status: cusapi.SubmissionSent, DeadlineNoLaterThan: at(10)}}
	r.manifests = []cusapi.HouseManifest{sent}
	now := func(x cusapi.ManifestTimeLimit) limitOf {
		return func(cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) { return x, nil }
	}
	for _, c := range []struct {
		name      string
		now       cusapi.ManifestTimeLimit
		key, says string
	}{
		{"another master's limit", cusapi.ManifestTimeLimit{At: at(30), Source: "another's"}, stamp(at(10)), "the latest its limit could be when it was handed over"},
		{"no booking any more", cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitBooking}, stamp(at(10)), "the latest its limit could be when it was handed over"},
		{"a later sailing without it", cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitCYCutOff, Bookings: []string{"B-1"}, NoLaterThan: at(30)}, "UNKNOWN:" + stamp(at(10)), "booking B-1 has no CY cut-off"},
		{"the cut-off entered", cusapi.ManifestTimeLimit{At: at(8), Source: "its CY cut-off"}, stamp(at(8)), "its CY cut-off"},
	} {
		if got, err := r.triggers(ahead, at(11), now(c.now)); err != nil || len(got) != 1 || !got[0].Active || got[0].Severity != evtapi.SeverityHigh ||
			got[0].Key != "CUS:HM-3:DEADLINE:"+c.key || !strings.Contains(got[0].Why, c.says) {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	// many bookings are named by the first of them: a case's text has a length (L3)
	r.manifests = []cusapi.HouseManifest{fresh}
	many := cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitCYCutOff}
	for i := range 40 {
		many.Bookings = append(many.Bookings, fmt.Sprintf("%s-%d", strings.Repeat("B", 120), i))
	}
	if got, _ := r.triggers(ahead, at(11), now(many)); len(got) != 1 || len(got[0].Why) > 1000 || !strings.Contains(got[0].Why, "and 37 more") {
		t.Fatalf("many bookings: %+v", got)
	}
}
