package domain

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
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

// The review of V2.155 and the owner's thirty-seventh decision 2 (二十四 2): ordinary variants of a listed name match
// HIGH or MEDIUM; traditional Chinese reads as simplified; ordinary names make no LOW match; an identifier too short or
// a placeholder matches nothing, one behind a label matches.
func TestScreeningMatchingCorrected(t *testing.T) {
	for _, c := range []struct{ subject, entry, want string }{
		{"Thales SA", "Thales S.A.", MatchHigh},
		{"ACME N.V.", "ACME NV", MatchHigh},
		{"Leonardo S.p.A.", "Leonardo SpA", MatchHigh},
		{"ACME L.L.C.", "ACME LLC", MatchHigh},
		{"Lockheed Martin Missiles & Fire Control", "Lockheed Martin Missiles and Fire Control", MatchHigh},
		{"Société Générale", "Societe Generale", MatchHigh},
		{"華為技術有限公司", "华为技术有限公司", MatchHigh},
		{"Thales", "Thales S.A.", MatchMedium},
		{"Rosoboronexport JSC", "Rosoboronexport", MatchMedium},
		{"The Boeing Company", "Boeing Company", MatchMedium},
		{"ACME CO., LTD.", "ACME", MatchMedium},
		{"ＡＣＭＥ　ＬＩＭＩＴＥＤ", "ACME", MatchMedium},
		{"華為技術", "华为技术有限公司", MatchMedium},
		{"Raytheon Missiles & Defense", "RAYTHEON MISSILES AND DEFENSE", MatchHigh},
		{"上海远洋货运代理有限公司", "北京航天科技有限公司", ""},
		{"Shenzhen Bright Trading Co Ltd", "Shenzhen Hope Technology Co", ""},
		{"Ocean And Sky Logistics", "Bread And Butter Ltd", ""},
		{"有限公司", "某某有限公司", ""},
	} {
		level, _, ok := MatchEntry([]string{c.subject}, nil, ListEntry{No: 1, Name: c.entry})
		if level != c.want || ok != (c.want != "") {
			t.Errorf("%q vs %q: %q, want %q", c.subject, c.entry, level, c.want)
		}
	}
	for _, c := range []struct{ subject, entry, want string }{
		{"N/A", "NA", ""}, {"0", "0", ""}, {"00000000", "00000000", ""}, {"USCC: 91440300MA5ABCDE12", "91440300MA5ABCDE12", MatchHigh},
	} {
		level, _, _ := MatchEntry([]string{"Unrelated"}, []string{c.subject}, ListEntry{No: 1, Name: "Other Entity", Identifiers: []string{c.entry}})
		if level != c.want {
			t.Errorf("identifier %q vs %q: %q, want %q", c.subject, c.entry, level, c.want)
		}
	}
	var entries []ListEntry
	for i := range 1000 {
		entries = append(entries, ListEntry{Name: fmt.Sprintf("某%04d科技有限公司", i)}, ListEntry{Name: fmt.Sprintf("Shenzhen Trading %04d Co", i)})
	}
	cn := list(t, ListCNUnreliableEntity, entries...)
	c, _ := NewScreeningCase("T", "SC-9", ScreeningSubject{Kind: SubjectParty, ID: "P-9"}, hours(1))
	if _, err := c.Screen(ScreeningSubject{Kind: SubjectParty, ID: "P-9", Name: "宁波远洋运输有限公司"}, []ActiveList{active(cn)}, "x", "w", hours(1), hours(1)); err != nil {
		t.Fatal(err)
	}
	if r, _ := c.Latest(); len(r.Matches) != 0 {
		t.Fatalf("an ordinary name against 2000 ordinary entries: %d matches", len(r.Matches))
	}
	x, _ := NewScreeningCase("T", "SC-10", ScreeningSubject{Kind: SubjectParty, ID: "P-10"}, hours(1))
	if _, err := x.Screen(ScreeningSubject{Kind: SubjectParty, ID: "P-10", Name: "Bright Trading 0001 Ltd"}, []ActiveList{active(cn)}, "x", "w", hours(1), hours(1)); err != nil {
		t.Fatal(err)
	}
	if r, _ := x.Latest(); len(r.Matches) > maxLowMatches {
		t.Fatalf("LOW matches recorded: %d, at most %d", len(r.Matches), maxLowMatches)
	}
}

// The owner's thirty-seventh decision 1 and the review of V2.155 (H2, M1): a release follows the entry by what it says,
// not its place in the file; a confirmed hit is final while its entry matches, released by no one, even when an
// identifier is retired; it ends only when the entry leaves the list.
func TestScreeningDecisionsFollowTheEntry(t *testing.T) {
	versioned := func(no int, entries ...ListEntry) []ActiveList {
		for i := range entries {
			entries[i].No = i + 1
		}
		return []ActiveList{{ListID: "CN-UEL", Kind: ListCNUnreliableEntity, Version: ListVersion{No: no, Entries: entries}}}
	}
	// M1: v2 lists another entity at the place of the released one
	s := ScreeningSubject{Kind: SubjectParty, ID: "P3", Name: "Nova Systems Ltd"}
	c, _ := NewScreeningCase("T", "SC-3", s, hours(1))
	c.Screen(s, versioned(1, ListEntry{Name: "Alpha"}, ListEntry{Name: "Nova Systems Inc"}), "r", "w", hours(1), hours(1))
	if err := c.Release("a US firm, ours is in HK", "registry extract", "comp-1", hours(2), hours(2)); err != nil || c.Status() != ScreeningReleased {
		t.Fatalf("released: %s %v", c.Status(), err)
	}
	c.Screen(s, versioned(2, ListEntry{Name: "Alpha"}, ListEntry{Name: "Nova Systems Inc"}), "the same entry in v2", "w", hours(3), hours(3))
	if c.Status() != ScreeningReleased {
		t.Fatalf("the same entry in the next version: %s", c.Status())
	}
	c.Screen(s, versioned(3, ListEntry{Name: "Alpha"}, ListEntry{Name: "NOVA SYSTEMS LIMITED"}), "another entity at entry 2", "w", hours(4), hours(4))
	if c.Status() != ScreeningHeld {
		t.Fatalf("another entity at the released one's place: %s", c.Status())
	}
	// H2 (a): confirmed, then the next version lists the same entry
	p := ScreeningSubject{Kind: SubjectParty, ID: "P1", Name: "ACME Trading Ltd"}
	x, _ := NewScreeningCase("T", "SC-1", p, hours(1))
	x.Screen(p, versioned(1, ListEntry{Name: "ACME Trading Limited"}), "r", "w", hours(1), hours(1))
	if err := x.Confirm("it is them", ReportMade, "MOFCOM ref 1", "comp-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	x.Screen(p, versioned(2, ListEntry{Name: "Other"}, ListEntry{Name: "ACME Trading Limited"}), "v2", "w", hours(3), hours(3))
	if x.Status() != ScreeningConfirmed || !x.Holds() {
		t.Fatalf("the confirmed entry in the next version: %s", x.Status())
	}
	if err := x.Release("not them", "y", "comp-2", hours(4), hours(4)); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("a confirmed hit released: %v", err)
	}
	x.Screen(p, versioned(3, ListEntry{Name: "Other"}), "delisted", "w", hours(5), hours(5))
	if x.Status() != ScreeningClear {
		t.Fatalf("the entry delisted: %s", x.Status())
	}
	// H2 (b): released at MEDIUM, confirmed at HIGH on an identifier, the identifier retired: still confirmed
	q := ScreeningSubject{Kind: SubjectParty, ID: "P2", Name: "ACME Ltd"}
	l := versioned(1, ListEntry{Name: "ACME Corp", Identifiers: []string{"91440300MA5ABCDE12"}})
	y, _ := NewScreeningCase("T", "SC-2", q, hours(1))
	y.Screen(q, l, "r", "w", hours(1), hours(1))
	if err := y.Release("a different ACME", "basis", "comp-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	q2 := q
	q2.Identifiers = []string{"91440300MA5ABCDE12"}
	y.Screen(q2, l, "ORG: identifier recorded", "w", hours(3), hours(3))
	if err := y.Confirm("it is them", ReportMade, "MOFCOM ref 2", "comp-2", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	y.Screen(q, l, "ORG: identifier retired", "w", hours(5), hours(5))
	if y.Status() != ScreeningConfirmed || !y.Holds() {
		t.Fatalf("the identifier retired after the confirmation: %s", y.Status())
	}
	// the recheck of V2.155 (C1): renamed so that it no longer matches, the confirmed entry still listed holds it
	f := ScreeningSubject{Kind: SubjectParty, ID: "P4", Name: "Falcon Dynamics Ltd"}
	z, _ := NewScreeningCase("T", "SC-4", f, hours(1))
	fl := versioned(1, ListEntry{Name: "Falcon Dynamics Limited"})
	z.Screen(f, fl, "r", "w", hours(1), hours(1))
	if err := z.Confirm("it is them", ReportMade, "MOFCOM ref 4", "comp-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	renamed := f
	renamed.Name = "Falkon Dynamix Trading"
	z.Screen(renamed, fl, "ORG: legal name corrected", "w", hours(3), hours(3))
	if r, _ := z.Latest(); z.Status() != ScreeningConfirmed || !z.Holds() || r.Matches[0].On != "confirmed" || r.Matches[0].Level != MatchMedium {
		t.Fatalf("renamed after the confirmation: %s %+v", z.Status(), r.Matches)
	}
	// the recheck of V2.155 (C2): delisted, then another entity listed that the party matches: released by compliance
	o := ScreeningSubject{Kind: SubjectParty, ID: "P5", Name: "Orion Tech Ltd"}
	v, _ := NewScreeningCase("T", "SC-5", o, hours(1))
	v.Screen(o, versioned(1, ListEntry{Name: "Orion Tech Limited"}), "r", "w", hours(1), hours(1))
	if err := v.Confirm("it is them", ReportMade, "MOFCOM ref 5", "comp-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	v.Screen(o, versioned(2, ListEntry{Name: "Other"}), "delisted", "w", hours(3), hours(3))
	v.Screen(o, versioned(3, ListEntry{Name: "Other"}, ListEntry{Name: "ORION TECH CO"}), "another entity", "w", hours(4), hours(4))
	if v.Status() != ScreeningHeld {
		t.Fatalf("another entity after the delisting: %s", v.Status())
	}
	if err := v.Release("not the entity listed now", "registry extract", "comp-2", hours(5), hours(5)); err != nil || v.Status() != ScreeningReleased {
		t.Fatalf("released: %s %v", v.Status(), err)
	}
}

// 二十七 1 (V2.196): a hold began at the first run of the stretch that never let go: a list's new version does not start it
// again, a release or a clear run does. Those to decide come before the confirmed, the longest held first.
func TestTheLongestHeldFirst(t *testing.T) {
	run := func(no, hour int, matches ...ScreenedMatch) ScreeningRun {
		r := ScreeningRun{No: no, At: hours(hour), Outcome: OutcomeClear, Matches: matches}
		for _, m := range matches {
			if m.Holds {
				r.Outcome = OutcomeHeld
			}
		}
		return r
	}
	medium := func(entity string) ScreenedMatch {
		return ScreenedMatch{Entity: entity, Level: MatchMedium, Holds: true}
	}
	high := func(entity string) ScreenedMatch { return ScreenedMatch{Entity: entity, Level: MatchHigh, Holds: true} }
	decided := func(run int, kind, by string) ScreeningDecision {
		return ScreeningDecision{RunNo: run, Kind: kind, By: by}
	}
	stored := func(id string, runs []ScreeningRun, ds ...ScreeningDecision) *ScreeningCase {
		return RestoreScreeningCase(ScreeningCaseState{TenantID: "T", CaseID: id, Runs: runs, Decisions: ds})
	}
	cases := map[string]struct {
		c     *ScreeningCase
		since int // the hour, 0 for not held
	}{
		"A held through two new versions":           {stored("A", []ScreeningRun{run(1, 1), run(2, 5, medium("x")), run(3, 30, medium("x")), run(4, 40, high("x"))}), 5},
		"B held once":                               {stored("B", []ScreeningRun{run(1, 20, medium("x"))}), 20},
		"C clear between":                           {stored("C", []ScreeningRun{run(1, 2, medium("x")), run(2, 3), run(3, 25, medium("x"))}), 25},
		"D released, then another entry":            {stored("D", []ScreeningRun{run(1, 2, medium("x")), run(2, 28, medium("y"))}, decided(1, DecisionRelease, "c1")), 28},
		"E released, the same entry again":          {stored("E", []ScreeningRun{run(1, 2, medium("x")), run(2, 28, medium("x"))}, decided(1, DecisionRelease, "c1")), 0},
		"F waits for its review since the hold":     {stored("F", []ScreeningRun{run(1, 10, high("x"))}, decided(1, DecisionRelease, "c1")), 10},
		"G confirmed, listed again":                 {stored("G", []ScreeningRun{run(1, 1, high("x")), run(2, 26, high("x"))}, decided(1, DecisionConfirm, "c1")), 1},
		"H confirmed, then delisted":                {stored("H", []ScreeningRun{run(1, 1, high("x")), run(2, 26)}, decided(1, DecisionConfirm, "c1")), 0},
		"I released, reviewed, then confirmed anew": {stored("I", []ScreeningRun{run(1, 4, high("x")), run(2, 9, high("y"))}, decided(1, DecisionRelease, "c1"), decided(1, DecisionReview, "c2"), decided(2, DecisionConfirm, "c1")), 9},
		"J never screened":                          {stored("J", nil), 0},
	}
	var all []*ScreeningCase
	for name, x := range cases {
		all = append(all, x.c)
		if got := x.c.HeldSince(); (x.since == 0) != got.IsZero() || (x.since > 0 && !got.Equal(hours(x.since))) || x.c.Holds() == got.IsZero() {
			t.Errorf("%s: held since %v (%s), want hour %d", name, got, x.c.Status(), x.since)
		}
	}
	if got := strings.Join(LongestHeld(all, 10), " "); got != "A F B C D G I" {
		t.Errorf("the held: %s", got)
	}
	if got := strings.Join(LongestHeld(all, 2), " "); got != "A F" {
		t.Errorf("the two longest held: %s", got)
	}
}

// The recheck of V2.196, N1: a case screened again by every new version of the lists answers at once, however many runs
// it has; and what is released is what asking every earlier run in its turn, which took 2^runs steps, says.
func TestManyRunsAreReadAtOnce(t *testing.T) {
	entity := func(i int) string { return string(rune('u' + i)) }
	runOf := func(no int, keys []string, level string) ScreeningRun {
		r := ScreeningRun{No: no, At: hours(no), Outcome: OutcomeClear}
		for _, k := range keys {
			r.Matches, r.Outcome = append(r.Matches, ScreenedMatch{Entity: k, Level: level, Holds: true}), OutcomeHeld
		}
		return r
	}
	for name, first := range map[string]int{"held all along": 1, "clear until the last": 200, "clear, then held": 90} {
		var runs []ScreeningRun
		for no := 1; no <= 200; no++ {
			var keys []string
			if no >= first {
				keys = []string{"x"}
			}
			runs = append(runs, runOf(no, keys, MatchMedium))
		}
		c := RestoreScreeningCase(ScreeningCaseState{TenantID: "T", CaseID: "C", Runs: runs})
		if got := c.HeldSince(); c.Status() != ScreeningHeld || !got.Equal(hours(first)) {
			t.Errorf("%s: %s since %v, want hour %d", name, c.Status(), got, first)
		}
	}

	var inTurn func(c *ScreeningCase, r ScreeningRun, after int) (bool, bool)
	inTurn = func(c *ScreeningCase, r ScreeningRun, after int) (bool, bool) {
		if ok, pending, own := c.ownRelease(r); own {
			return ok, pending
		}
		keys, _ := holding(r)
		for _, earlier := range c.state.Runs[after : r.No-1] {
			if ok, _ := inTurn(c, earlier, after); ok && earlier.Outcome == OutcomeHeld {
				was, _ := holding(earlier)
				if !slices.ContainsFunc(keys, func(k string) bool { return !slices.Contains(was, k) }) {
					return true, false
				}
			}
		}
		return false, false
	}
	rnd := rand.New(rand.NewPCG(2, 196))
	seen := map[string]int{}
	for range 5000 {
		var s ScreeningCaseState
		for no, n := 1, 1+rnd.IntN(8); no <= n; no++ {
			var keys []string
			for i := range 3 {
				if rnd.IntN(2) == 0 {
					keys = append(keys, entity(i))
				}
			}
			r := runOf(no, keys, []string{MatchMedium, MatchHigh}[rnd.IntN(2)])
			s.Runs = append(s.Runs, r)
			if r.Outcome == OutcomeHeld && rnd.IntN(3) == 0 {
				s.Decisions = append(s.Decisions, ScreeningDecision{RunNo: no, Kind: DecisionRelease, By: "c1"})
				if rnd.IntN(2) == 0 {
					s.Decisions = append(s.Decisions, ScreeningDecision{RunNo: no, Kind: DecisionReview, By: []string{"c1", "c2"}[rnd.IntN(2)]})
				}
			}
		}
		c := RestoreScreeningCase(s)
		last, after := s.Runs[len(s.Runs)-1], rnd.IntN(len(s.Runs))
		ok, pending := c.released(last, after)
		if wantOK, wantPending := inTurn(c, last, after); ok != wantOK || pending != wantPending {
			t.Fatalf("released %v pending %v, want %v %v: after %d, %+v", ok, pending, wantOK, wantPending, after, s)
		}
		_, _, own := c.ownRelease(last)
		seen[fmt.Sprint(ok, pending, own)]++
	}
	for _, k := range []string{"true false true", "false true true", "true false false", "false false false"} {
		if seen[k] < 100 {
			t.Errorf("released, pending, by its own decision = %s: only %d cases of %v", k, seen[k], seen)
		}
	}
}
