package domain

import (
	"errors"
	"strings"
	"testing"
)

// 二十一 4: the levels of a match.
func TestScreeningMatchLevels(t *testing.T) {
	e := ListEntry{No: 1, Name: "Huawei Technologies Co., Ltd.", Aliases: []string{"華為技術"}, Identifiers: []string{"91440300-192203821X"}}
	for _, c := range []struct {
		name  string
		names []string
		ids   []string
		level string
	}{
		{"the same name", []string{"HUAWEI TECHNOLOGIES CO., LTD."}, nil, MatchHigh},
		{"full width and spaces", []string{"ＨＵＡＷＥＩ  Technologies Co., Ltd."}, nil, MatchHigh},
		{"an identifier", []string{"someone else"}, []string{"91440300192203821x"}, MatchHigh},
		{"an alias", []string{"華為技術"}, nil, MatchHigh},
		{"without the suffix and punctuation", []string{"Huawei Technologies Limited"}, nil, MatchMedium},
		{"a word in common", []string{"Huawei Device Trading"}, nil, MatchLow},
		{"nothing in common", []string{"Hamburg Import GmbH"}, nil, ""},
	} {
		level, _, ok := MatchEntry(c.names, c.ids, e)
		if level != c.level || ok != (c.level != "") {
			t.Errorf("%s: %q %v", c.name, level, ok)
		}
	}
	chinese := ListEntry{No: 2, Name: "深圳市某某电子科技有限公司"}
	if level, _, _ := MatchEntry([]string{"深圳市某某电子科技股份有限公司"}, nil, chinese); level != MatchMedium {
		t.Errorf("a Chinese suffix: %s", level)
	}
	if level, _, _ := MatchEntry([]string{"某某电子科技贸易"}, nil, chinese); level != MatchLow {
		t.Errorf("four Chinese characters in common: %s", level)
	}
}

func list(t *testing.T, kind ListKind, entries ...ListEntry) *ScreeningList {
	t.Helper()
	l, err := NewScreeningList("T", "L-"+string(kind), kind, "a list", "comp-1", hours(1))
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Import(ListVersion{SourceURL: "https://www.mofcom.gov.cn/list", RetrievedAt: hours(1), SHA256: strings.Repeat("ab", 32), Entries: entries},
		"comp-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if err = l.Verify(1, "comp-1", hours(3)); !errors.Is(err, ErrSecondPerson) {
		t.Fatalf("verified by who imported it: %v", err)
	}
	if err = l.Verify(1, "comp-2", hours(3)); err != nil {
		t.Fatal(err)
	}
	return l
}

func active(l *ScreeningList) ActiveList {
	v, _ := l.Active()
	return ActiveList{ListID: l.State().ListID, Kind: l.State().Kind, Version: v}
}

// 二十一 1, 5: a version made active by a second person supersedes the last; a held subject released (a HIGH match
// reviewed by another compliance person) or its hit confirmed; the same matches screened again stay released; the
// order's operator does not release it; a foreign list only hints.
func TestScreeningCases(t *testing.T) {
	cn := list(t, ListCNUnreliableEntity, ListEntry{Name: "Example Defense Ltd", Identifiers: []string{"X-1"}}, ListEntry{Name: "Other Trading Co"})
	if err := cn.Import(ListVersion{SourceURL: "https://x.gov.cn/2", RetrievedAt: hours(4), SHA256: strings.Repeat("cd", 32), Entries: []ListEntry{{Name: "Example Defense Ltd"}}},
		"comp-1", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	if err := cn.Verify(2, "comp-2", hours(5)); err != nil {
		t.Fatal(err)
	}
	if st := cn.State(); st.Versions[0].Status != ListSuperseded || st.Versions[1].Status != ListActive || len(cn.Changed().Changed) != 0 {
		t.Fatalf("superseded: %+v", st.Versions)
	}
	us := list(t, ListUS, ListEntry{Name: "Example Defense Limited"})
	subject := ScreeningSubject{Kind: SubjectOrderAddress, ID: "O-1:CONSIGNEE", OrderID: "O-1", Operator: "otto", Name: "EXAMPLE DEFENSE LTD"}
	c, err := NewScreeningCase("T", "SC-1", subject, hours(6))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := c.Screen(subject, []ActiveList{active(cn), active(us)}, "the order's consignee set", "worker", hours(6), hours(6)); !ok || err != nil {
		t.Fatalf("screened: %v %v", ok, err)
	}
	r, _ := c.Latest()
	if r.Outcome != OutcomeHeld || len(r.Matches) != 2 || c.Status() != ScreeningHeld || !c.Holds() {
		t.Fatalf("held by the Chinese list, hinted by the foreign one: %+v %s", r.Matches, c.Status())
	}
	if ok, _ := c.Screen(subject, []ActiveList{active(cn), active(us)}, "again", "worker", hours(7), hours(7)); ok {
		t.Fatal("the same subject and lists screened again recorded a run")
	}
	if err = c.Release("a namesake", "the registry extract", "otto", hours(7), hours(7)); !errors.Is(err, ErrOwnOperator) {
		t.Fatalf("released by the order's operator: %v", err)
	}
	if err = c.Release("a namesake: another registration", "the registry extract", "comp-1", hours(7), hours(7)); err != nil {
		t.Fatal(err)
	}
	if c.Status() != ScreeningPendingReview || !c.Holds() {
		t.Fatalf("a HIGH match waits for its review: %s", c.Status())
	}
	if err = c.Review("agreed", "comp-1", hours(8), hours(8)); !errors.Is(err, ErrSameCompliance) {
		t.Fatalf("reviewed by who released it: %v", err)
	}
	if err = c.Review("agreed", "comp-2", hours(8), hours(8)); err != nil || c.Status() != ScreeningReleased || c.Holds() {
		t.Fatalf("released: %s %v", c.Status(), err)
	}
	// the address changed, the same entry matched again: still released; another subject's hit confirmed
	subject.Aliases = []string{"EXAMPLE DEFENCE LTD"}
	if ok, _ := c.Screen(subject, []ActiveList{active(cn), active(us)}, "the order's consignee changed", "worker", hours(9), hours(9)); !ok || c.Status() != ScreeningReleased {
		t.Fatalf("the same matches screened again: %s", c.Status())
	}
	// another person entered the same address: a run of its own names them, the release carries over
	subject.Operator = "olga"
	if ok, _ := c.Screen(subject, []ActiveList{active(cn), active(us)}, "the address entered again", "worker", hours(10), hours(10)); !ok {
		t.Fatal("another operator records a run")
	}
	if r, _ := c.Latest(); r.Operator != "olga" || c.State().Subject.Operator != "olga" || c.Status() != ScreeningReleased {
		t.Fatalf("the run names its operator: %q %s", r.Operator, c.Status())
	}
	p := ScreeningSubject{Kind: SubjectParty, ID: "party-x", Name: "Other Trading Co., Ltd."}
	x, _ := NewScreeningCase("T", "SC-2", p, hours(6))
	if _, err = x.Screen(p, []ActiveList{active(cn)}, "the party changed", "worker", hours(6), hours(6)); err != nil {
		t.Fatal(err)
	}
	if x.Status() != ScreeningClear { // version 2 no longer lists it
		t.Fatalf("not on the active version: %s", x.Status())
	}
	p.Name = "Example Defense Co"
	if _, err = x.Screen(p, []ActiveList{active(cn)}, "the party renamed", "worker", hours(7), hours(7)); err != nil || x.Status() != ScreeningHeld {
		t.Fatalf("a MEDIUM match holds: %s %v", x.Status(), err)
	}
	if err = x.Confirm("the listed entity", "INVALID", "x", "comp-1", hours(8), hours(8)); !errors.Is(err, ErrInvalidScreening) {
		t.Fatalf("a confirmation without its report: %v", err)
	}
	if err = x.Confirm("the listed entity", ReportMade, "MOFCOM report 2026-118", "comp-1", hours(8), hours(8)); err != nil || x.Status() != ScreeningConfirmed || !x.Holds() {
		t.Fatalf("confirmed: %s %v", x.Status(), err)
	}
	if err = x.Release("x", "y", "comp-2", hours(9), hours(9)); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("a confirmed hit released: %v", err)
	}
}
