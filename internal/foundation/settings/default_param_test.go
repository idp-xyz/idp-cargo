package settings

import (
	"errors"
	"strings"
	"testing"
)

// tolerance is a catalogue like PHY's (V2.120): one item whose default value takes a parameter with a default, a unit
// and a range, set for the company only.
func tolerance() *Catalogue {
	bp := &Param{Name: "tolerance", TitleZH: "容差", TitleEN: "tolerance", Kinds: []string{KindTenant}, LooserWhenHigher: true, Unit: "basis points", Max: 10_000}
	return &Catalogue{Context: "tol", Hierarchy: func(s Scope) (Chain, error) {
		if s == TenantScope {
			return Chain{s}, nil
		}
		return nil, errors.New("the company only")
	}, Items: []Item{{Key: "tol.T", TitleZH: "容差", TitleEN: "T", Default: "PERCENT", DefaultParam: amount(500), Kinds: []string{KindTenant},
		Control: true, Explanation: "a tolerance", Values: []Value{{ID: "EXACT", TitleZH: "严", TitleEN: "exact"}, {ID: "PERCENT", TitleZH: "百分比",
			TitleEN: "percent", Param: bp}}}}}
}

func percent(n int64) Entry {
	return Entry{Scope: TenantScope, Key: "tol.T", Value: "PERCENT", Param: amount(n)}
}

func TestADefaultParameterIsInForceAndLoosenedAgainst(t *testing.T) {
	cat := tolerance()
	if err := cat.Check(); err != nil {
		t.Fatal(err)
	}
	cfg, version, err := NewLedger(nil).ConfigAt(cat, TenantScope, hours(1))
	if err != nil || version != 0 || cfg["tol.T"].Value != "PERCENT" || cfg["tol.T"].Param == nil || *cfg["tol.T"].Param != 500 || cfg["tol.T"].Set {
		t.Fatalf("the default in force: %+v %d %v", cfg["tol.T"], version, err)
	}
	propose := func(l *Ledger, id string, h int, e Entry) (ChangeSet, error) {
		return l.Propose(cat, Proposal{ID: id, Entries: []Entry{e}, Reason: "why", By: "sup", At: hours(h)})
	}
	for name, tc := range map[string]struct {
		entry     Entry
		loosening bool
	}{
		"lower than the default tightens": {percent(300), false},
		"the default's figure keeps":      {percent(500), false},
		"exact tightens":                  {Entry{Scope: TenantScope, Key: "tol.T", Value: "EXACT"}, false},
		"higher than the default loosens": {percent(501), true},
		"the largest figure loosens":      {percent(10_000), true},
	} {
		cs, err := propose(NewLedger(nil), "C-1", 1, tc.entry)
		if err != nil || cs.Loosening != tc.loosening || (cs.Approval == nil) != tc.loosening {
			t.Errorf("%s: loosening %v, approval %v, %v", name, cs.Loosening, cs.Approval, err)
		}
	}
	// against a value set: 300 in force, 400 loosens it, though it is below the default
	cs, err := propose(NewLedger(nil), "C-1", 1, percent(300))
	if err != nil {
		t.Fatal(err)
	}
	l := NewLedger([]ChangeSet{cs})
	if next, err := propose(l, "C-2", 2, percent(400)); err != nil || !next.Loosening {
		t.Fatalf("400 against 300 in force: %+v %v", next, err)
	}
	for name, tc := range map[string]struct {
		entry Entry
		says  string
	}{
		"no figure":         {Entry{Scope: TenantScope, Key: "tol.T", Value: "PERCENT"}, "needs its tolerance, basis points"},
		"above the largest": {percent(10_001), "the tolerance is 1 to 10000 basis points"},
		"zero":              {percent(0), "the tolerance is 1 to 10000 basis points"},
		"a figure on EXACT": {Entry{Scope: TenantScope, Key: "tol.T", Value: "EXACT", Param: amount(1)}, "takes no parameter"},
		"a legal entity's":  {Entry{Scope: le("LE"), Key: "tol.T", Value: "PERCENT", Param: amount(100)}, ""},
	} {
		if _, err := propose(NewLedger(nil), "C-9", 1, tc.entry); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// the exception report counts a figure above the default as looser than the standard profile
	loose, err := propose(NewLedger(nil), "C-L", 1, percent(800))
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewLedger([]ChangeSet{loose}).Approve(cat, "C-L", "admin", hours(2))
	if err != nil {
		t.Fatal(err)
	}
	loose.Approval = &a
	r := NewLedger([]ChangeSet{loose}).ExceptionReport(cat, hours(3), hours(0), hours(3))
	if len(r.Looser) != 1 || r.Looser[0].Param == nil || *r.Looser[0].Param != 800 {
		t.Fatalf("looser than the standard: %+v", r.Looser)
	}
	tight := cs
	if r = NewLedger([]ChangeSet{tight}).ExceptionReport(cat, hours(3), hours(0), hours(3)); len(r.Looser) != 0 {
		t.Fatalf("a figure below the default is not looser: %+v", r.Looser)
	}
}

func TestACatalogueChecksItsDefaultParameter(t *testing.T) {
	for name, change := range map[string]func(*Catalogue){
		"a default value with a parameter and none":    func(c *Catalogue) { c.Items[0].DefaultParam = nil },
		"a default parameter above its range":          func(c *Catalogue) { c.Items[0].DefaultParam = amount(10_001) },
		"a default parameter of 0":                     func(c *Catalogue) { c.Items[0].DefaultParam = amount(0) },
		"a default value without one and a parameter":  func(c *Catalogue) { c.Items[0].Default = "EXACT" },
		"a range beyond the largest a parameter takes": func(c *Catalogue) { c.Items[0].Values[1].Param.Max = MaxParam + 1 },
	} {
		cat := tolerance()
		change(cat)
		if err := cat.Check(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// the default parameter, the unit and the range are part of the catalogue's version
	other, unit := tolerance(), tolerance()
	other.Items[0].DefaultParam = amount(600)
	unit.Items[0].Values[1].Param.Unit = "kilograms"
	if v := tolerance().Version(); v == other.Version() || v == unit.Version() {
		t.Fatal("a catalogue's version does not name its default parameter or its unit")
	}
}

// Two values a later catalogue no longer lists compare by rank only, as before V2.120: neither is looser, and nothing
// is read from the catalogue for them (the re-check of V2.120's review).
func TestValuesNoLongerListedCompareByRankOnly(t *testing.T) {
	it := tolerance().Items[0]
	if looser(it, "GONE", amount(9), Setting{Value: "GONE", Param: amount(1)}) || looser(it, "GONE", nil, Setting{Value: "ALSO_GONE"}) {
		t.Fatal("an unlisted value is looser than another")
	}
	if !looser(it, "EXACT", nil, Setting{Value: "GONE"}) || looser(it, "GONE", nil, Setting{Value: "EXACT"}) {
		t.Fatal("a listed value against an unlisted one: by rank, as before")
	}
}
