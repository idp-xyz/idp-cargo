package domain

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var (
	uldAt      = time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	pmcFigures = []ULDFigure{{ULDFigureMaxGrossKg, ULDScopeMainDeck, 6804}, {ULDFigureMaxGrossKg, ULDScopeLowerDeck, 5035}, {ULDFigureTareKg, ULDScopeAny, 120},
		{ULDFigureVolumeCM3, "CONTOUR_Q7", 17500000}, {ULDFigureHeightMM, "CONTOUR_Q7", 2997}}
)

func newPMC(t *testing.T) *CarrierULDSpec {
	t.Helper()
	s, err := NewCarrierULDSpec("T", "MU-PARTY", "PMC")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCarrierULDSpecVersions(t *testing.T) {
	s := newPMC(t)
	if _, ok := s.InForce(); ok {
		t.Fatal("nothing in force before a verification")
	}
	no, err := s.Propose(pmcFigures, "MU ULD manual rev 12, p. 4", "", "ops-1", uldAt)
	if err != nil || no != 1 {
		t.Fatalf("propose: %d %v", no, err)
	}
	if _, err = s.Propose(pmcFigures, "MU ULD manual rev 12", "", "ops-2", uldAt); !errors.Is(err, ErrULDSpecPending) {
		t.Fatalf("a second version while the first waits: %v", err)
	}
	if err = s.Verify(1, "ops-1", uldAt.Add(time.Hour)); !errors.Is(err, ErrULDSpecDecider) {
		t.Fatalf("the proposer verifies: %v", err)
	}
	if err = s.Verify(2, "sup-1", uldAt.Add(time.Hour)); !errors.Is(err, ErrConflict) {
		t.Fatalf("a version that does not wait: %v", err)
	}
	if err = s.Verify(1, "sup-1", uldAt.Add(-time.Hour)); !errors.Is(err, ErrULDSpec) {
		t.Fatalf("a decision before its proposal: %v", err)
	}
	if err = s.Verify(1, "sup-1", uldAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if v, ok := s.InForce(); !ok || v.No != 1 || v.DecidedBy != "sup-1" {
		t.Fatalf("in force: %+v %v", v, ok)
	}
	if err = s.Reject(1, "late", "sup-2", uldAt.Add(2*time.Hour)); !errors.Is(err, ErrConflict) {
		t.Fatalf("a decided version decided again: %v", err)
	}
	changed := append([]ULDFigure(nil), pmcFigures...)
	changed[0].Value = 6033
	if no, err = s.Propose(changed, "MU notice 2026-12", "lower main-deck limit on the B738F", "ops-2", uldAt.Add(3*time.Hour)); err != nil || no != 2 {
		t.Fatalf("second proposal: %d %v", no, err)
	}
	if err = s.Reject(2, "", "sup-1", uldAt.Add(4*time.Hour)); !errors.Is(err, ErrULDSpec) {
		t.Fatalf("a rejection without its reason: %v", err)
	}
	if err = s.Reject(2, "the notice is for another aircraft", "sup-1", uldAt.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if v, ok := s.InForce(); !ok || v.No != 1 || v.Figures[0].Value != 6804 {
		t.Fatalf("a rejected version leaves the one in force: %+v", v)
	}
	versions, decisions := s.New()
	if len(versions) != 2 || len(decisions) != 2 {
		t.Fatalf("new: %d versions, %d decisions", len(versions), len(decisions))
	}
	restored, err := RestoreCarrierULDSpec("T", "MU-PARTY", "PMC", s.Versions())
	if err != nil {
		t.Fatal(err)
	}
	if versions, decisions = restored.New(); len(versions)+len(decisions) != 0 {
		t.Fatalf("nothing new once restored: %d %d", len(versions), len(decisions))
	}
	if no, err = restored.Propose(pmcFigures, "MU ULD manual rev 13", "", "ops-1", uldAt.Add(5*time.Hour)); err != nil || no != 3 {
		t.Fatal(no, err)
	}
	if err = restored.Verify(3, "sup-2", uldAt.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if versions, decisions = restored.New(); len(versions) != 1 || len(decisions) != 1 || decisions[0].No != 3 {
		t.Fatalf("only the third version and its decision are new: %+v %+v", versions, decisions)
	}
}

func TestCarrierULDSpecRules(t *testing.T) {
	for _, bad := range []string{"", "PM", "pmc", "XMC", "PMCX"} {
		if _, err := NewCarrierULDSpec("T", "MU-PARTY", bad); !errors.Is(err, ErrULDSpec) {
			t.Errorf("type %q: %v", bad, err)
		}
	}
	with := func(f ULDFigure) []ULDFigure { return []ULDFigure{f} }
	for name, tc := range map[string]struct {
		figures            []ULDFigure
		evidence, note, by string
	}{
		"no figure":                   {figures: nil},
		"a figure of 0":               {figures: with(ULDFigure{ULDFigureTareKg, ULDScopeAny, 0})},
		"an unknown figure":           {figures: with(ULDFigure{"MAX_CARGO_KG", ULDScopeAny, 100})},
		"a gross limit for a contour": {figures: with(ULDFigure{ULDFigureMaxGrossKg, "CONTOUR_Q7", 100})},
		"a tare for a deck":           {figures: with(ULDFigure{ULDFigureTareKg, ULDScopeMainDeck, 100})},
		"a volume for a deck":         {figures: with(ULDFigure{ULDFigureVolumeCM3, ULDScopeLowerDeck, 100})},
		"a contour in lower case":     {figures: with(ULDFigure{ULDFigureHeightMM, "CONTOUR_q7", 100})},
		"the same figure twice":       {figures: append(with(pmcFigures[2]), pmcFigures[2])},
		"no document":                 {figures: pmcFigures, evidence: "-"},
		"a padded document":           {figures: pmcFigures, evidence: " manual"},
		"a note too long":             {figures: pmcFigures, note: strings.Repeat("注", 1001)},
		"no proposer":                 {figures: pmcFigures, by: "-"},
	} {
		evidence, by := "MU ULD manual", "ops-1"
		if tc.evidence == "-" {
			evidence = ""
		} else if tc.evidence != "" {
			evidence = tc.evidence
		}
		if tc.by == "-" {
			by = ""
		}
		if _, err := newPMC(t).Propose(tc.figures, evidence, tc.note, by, uldAt); !errors.Is(err, ErrULDSpec) {
			t.Errorf("%s: %v", name, err)
		}
	}
	thirtyTwo := make([]ULDFigure, 0, 33)
	for i := range 33 {
		thirtyTwo = append(thirtyTwo, ULDFigure{ULDFigureHeightMM, fmt.Sprintf("CONTOUR_C%02d", i), 100})
	}
	if _, err := newPMC(t).Propose(thirtyTwo[:32], "manual", "", "ops-1", uldAt); err != nil {
		t.Errorf("32 figures: %v", err)
	}
	if _, err := newPMC(t).Propose(thirtyTwo, "manual", "", "ops-1", uldAt); !errors.Is(err, ErrULDSpec) {
		t.Errorf("33 figures: %v", err)
	}
}
