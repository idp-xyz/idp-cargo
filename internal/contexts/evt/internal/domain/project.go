package domain

import (
	"cmp"
	"slices"
	"time"
)

// Item is one piece of evidence the projection weighs: a fact read from a context, or evidence recorded here.
type Item struct {
	Origin      string // OriginContext or OriginOperator
	Source      string
	Reference   string
	Code        string
	Classifier  string
	EventAt     time.Time
	RecordedAt  time.Time
	Transport   string
	Location    string
	Pieces      int64
	TotalPieces int64
	Part        string // the part of the whole the pieces are of; see parts
	Inherited   bool   // a consolidation's evidence a shipment's entry lists
	EvidenceID  string
	By          string
	DocumentSHA string
	Note        string
}

// InConsolidation is a consolidation a shipment was in, with the evidence of that consolidation. Loaded says the
// shipment has pieces in a load of it now.
type InConsolidation struct {
	ID     string
	From   time.Time
	Until  time.Time // zero: the shipment is in it
	Loaded bool
	Items  []Item
}

// FromRecorded makes an item of recorded evidence.
// A record that states pieces is a part of its own (a delivery of 4 of 6, another of 2): two records add up, also
// when they are dated the same instant or name the same truck. A part entered twice from two documents counts twice
// until one is retracted.
func FromRecorded(r Recorded) Item {
	i := Item{Origin: OriginOperator, Source: r.Document.Source, Reference: r.Document.Reference, Code: r.Code, Classifier: r.Classifier,
		EventAt: r.EventAt.UTC(), RecordedAt: r.At.UTC(), Transport: r.Transport, Location: r.Location, Pieces: r.Pieces, TotalPieces: r.TotalPieces,
		EvidenceID: r.ID, By: r.By, DocumentSHA: r.Document.SHA256, Note: r.Note}
	if r.TotalPieces > 0 {
		i.Part = "evidence " + r.ID
	}
	return i
}

// order sorts evidence in the one order every view lists it in, whatever order it came in: by event time, then by
// what tells it apart.
func order(a, b Item) int {
	return cmp.Or(a.EventAt.Compare(b.EventAt), cmp.Compare(a.Origin, b.Origin), cmp.Compare(a.Source, b.Source), cmp.Compare(a.Reference, b.Reference),
		cmp.Compare(a.EvidenceID, b.EvidenceID), cmp.Compare(a.Classifier, b.Classifier), cmp.Compare(a.Transport, b.Transport),
		a.RecordedAt.Compare(b.RecordedAt), cmp.Compare(a.Pieces, b.Pieces), cmp.Compare(a.TotalPieces, b.TotalPieces), cmp.Compare(a.Part, b.Part))
}

// latest is the item of the classifier recorded last (the plan or the estimate in force): by the time it was recorded,
// then by the order above.
func latest(items []Item, classifier string) (Item, bool) {
	var out Item
	found := false
	for _, i := range items {
		if i.Classifier != classifier {
			continue
		}
		if !found || cmp.Or(i.RecordedAt.Compare(out.RecordedAt), order(i, out)) > 0 {
			out, found = i, true
		}
	}
	return out, found
}

// event is what several pieces of evidence can be of at once: for evidence that states pieces, its part on its flight
// or voyage (where it names no part: the flight or voyage; where it names neither: the time it happened); for evidence
// that states none, the flight or voyage, or the milestone itself.
type event struct {
	whole     bool
	part      string
	transport string
	at        time.Time
}

func eventOf(i Item) event {
	switch {
	case i.TotalPieces == 0:
		return event{whole: true, transport: i.Transport}
	case i.Part != "":
		return event{part: i.Part, transport: i.Transport}
	case i.Transport != "":
		return event{transport: i.Transport}
	}
	return event{at: i.EventAt}
}

// source is who says it: a context, or the source an operator's document names.
type source struct{ origin, name string }

// label names an event in a disagreement.
func (k event) label() string {
	switch {
	case k.whole && k.transport == "":
		return "the milestone"
	case k.part != "" && k.transport != "":
		return "part " + k.part + " on " + k.transport
	case k.part != "":
		return "part " + k.part
	case k.transport != "":
		return "on " + k.transport
	}
	return "at " + k.at.UTC().Format(time.RFC3339Nano)
}

// disagreements are the events sources disagree on, each with whether the subject's own evidence is part of it.
type disagreements map[string]bool

func (d disagreements) add(label string, own bool) { d[label] = d[label] || own }

func (d disagreements) merge(o disagreements) disagreements {
	for l, own := range o {
		d.add(l, own)
	}
	return d
}

// owned are the labels of the disagreements the subject's own evidence is part of, sorted.
func (d disagreements) owned() []string {
	var out []string
	for l, own := range d {
		if own {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

// pieces adds up what actual evidence says of pieces. Evidence that names its part (a load, a recorded delivery) is
// of that part: a source's counts of it on its flights or voyages add up (8 of a tender on one flight, 2 on the next),
// and the part counts the most any source says of it. Evidence that names no part is of its flight or voyage, or of
// the time it happened, each source once with the most it states. Parts add up, to the total at most, which is the
// largest stated. Evidence that states no pieces, dated not before the last part, says the milestone whole (a final
// proof of delivery after one of 4 of 6); dated before a part it contradicts that part. stated is false when no
// evidence states pieces: the milestone is then whole. The disagreements: two sources that state different pieces of
// the same total for one part, and evidence that said the milestone whole before a part of it happened.
func pieces(actual []Item) (got, total int64, stated bool, disagree disagreements) {
	type count struct {
		on    map[string]int64 // by flight or voyage
		total int64
	}
	disagree = disagreements{}
	said := map[event]map[source]*count{}
	ownOf := map[event]bool{}
	var whole, part time.Time // the latest of each
	anyOwn := false
	for _, i := range actual {
		anyOwn = anyOwn || !i.Inherited
		if i.TotalPieces == 0 {
			if i.EventAt.After(whole) {
				whole = i.EventAt
			}
			continue
		}
		if i.EventAt.After(part) {
			part = i.EventAt
		}
		stated = true
		total = max(total, i.TotalPieces)
		k, s := eventOf(i), source{i.Origin, i.Source}
		if i.Part != "" {
			k.transport = ""
		}
		ownOf[k] = ownOf[k] || !i.Inherited
		if said[k] == nil {
			said[k] = map[source]*count{}
		}
		c := said[k][s]
		if c == nil {
			c = &count{on: map[string]int64{}}
			said[k][s] = c
		}
		c.on[i.Transport], c.total = max(c.on[i.Transport], i.Pieces), max(c.total, i.TotalPieces)
	}
	for k, sources := range said {
		var most int64
		sums := map[source]int64{}
		for s, c := range sources {
			for _, n := range c.on {
				sums[s] += n
			}
			most = max(most, sums[s])
		}
		for s, c := range sources {
			for o, d := range sources {
				if s != o && c.total == d.total && sums[s] != sums[o] {
					disagree.add(k.label(), ownOf[k])
				}
			}
		}
		got += most
	}
	switch {
	case !stated || whole.IsZero():
	case whole.Before(part) && got < total:
		disagree.add("whole before parts", anyOwn)
	case !whole.Before(part):
		got = total
	}
	return min(got, total), total, stated, disagree
}

// timesDisagree are the events two different sources state different times for. A source that reports twice does not
// disagree with itself: its earliest time is taken. Parts that are not one event (two deliveries, two loads) happen at
// their own times.
func timesDisagree(actual []Item) disagreements {
	out := disagreements{}
	first := map[event]map[source]time.Time{}
	ownOf := map[event]bool{}
	for _, i := range actual {
		k, s := eventOf(i), source{i.Origin, i.Source}
		ownOf[k] = ownOf[k] || !i.Inherited
		if first[k] == nil {
			first[k] = map[source]time.Time{}
		}
		if t, seen := first[k][s]; !seen || i.EventAt.Before(t) {
			first[k][s] = i.EventAt
		}
	}
	for k, sources := range first {
		var at time.Time
		n := 0
		for _, t := range sources {
			if n > 0 && !t.Equal(at) {
				out.add(k.label(), ownOf[k])
				break
			}
			at, n = t, n+1
		}
	}
	return out
}

func only(items []Item, classifier string) []Item {
	var out []Item
	for _, i := range items {
		if i.Classifier == classifier {
			out = append(out, i)
		}
	}
	return out
}

func of(items []Item, code string) []Item {
	var out []Item
	for _, i := range items {
		if i.Code == code {
			out = append(out, i)
		}
	}
	slices.SortFunc(out, order)
	return slices.CompactFunc(out, func(a, b Item) bool { return order(a, b) == 0 })
}

func view(i Item, consolidation string) Evidence {
	return Evidence{Code: i.Code, Origin: i.Origin, Source: i.Source, Reference: i.Reference, Classifier: i.Classifier, EventAt: i.EventAt, RecordedAt: i.RecordedAt,
		Transport: i.Transport, Location: i.Location, Pieces: i.Pieces, TotalPieces: i.TotalPieces, Part: i.Part, EvidenceID: i.EvidenceID, By: i.By,
		DocumentSHA: i.DocumentSHA, Note: i.Note, ConsolidationID: consolidation}
}

func at(i Item, ok bool) *time.Time {
	if !ok {
		return nil
	}
	t := i.EventAt
	return &t
}

func mergeLabels(a, b []string) []string {
	out := append(slices.Clone(a), b...)
	slices.Sort(out)
	return slices.Compact(out)
}

// entry fills a milestone from the evidence in force for it (own) and the evidence listed with it.
func entry(m Milestone, own []Item) Milestone {
	m.Planned, m.Estimated = at(latest(own, Planned)), at(latest(own, Estimated))
	actual := only(own, Actual)
	if len(actual) == 0 {
		m.Status = StatusPending
		if m.Estimated != nil {
			m.Status = StatusEstimated
		}
		return m
	}
	first := actual[0].EventAt // own is in order: the earliest evidence that it happened
	m.Actual = &first
	got, total, stated, disagree := pieces(actual)
	disagree.merge(timesDisagree(actual))
	m.Status, m.Conflict = StatusAchieved, m.Conflict || len(disagree) > 0
	m.Disagreements = mergeLabels(m.Disagreements, disagree.owned())
	if stated {
		m.Pieces, m.TotalPieces = got, total
		if got < total {
			m.Status = StatusPartiallyAchieved
		}
	}
	return m
}

// ProjectConsolidation is a consolidation's milestones: the entries of its level, from its own evidence. An entry
// that does not apply to a consolidation of its kind (coLoad: a co-loader's) is NOT_APPLICABLE and lists nothing.
func ProjectConsolidation(t Template, coLoad bool, items []Item) []Milestone {
	var out []Milestone
	for n, e := range t.Entries {
		if e.Level != LevelConsolidation {
			continue
		}
		m := Milestone{Code: e.Code, Sequence: n + 1, Group: e.Group, Level: e.Level, Enterable: e.Enterable}
		if !e.OfKind(coLoad) {
			m.Status, m.Enterable = StatusNotApplicable, false
			out = append(out, m)
			continue
		}
		own := of(items, e.Code)
		for _, i := range own {
			m.Evidence = append(m.Evidence, view(i, ""))
		}
		out = append(out, entry(m, own))
	}
	return out
}

// Of is the shipment a view is of: its service scope, whether its consolidation is a co-loader's, and the milestones
// counted for the shipment itself.
type Of struct {
	Scope   string
	CoLoad  bool
	Counted []string
	Customs bool // its orders say who files its export declaration (V2.151)
}

// ProjectShipment is a shipment's milestones: every entry of the template, in its order.
//
// A shipment's own entry comes of its own evidence. A consolidation's entry comes of the shipment's own evidence of it
// when it has any that says it happened (the house's own count of what departed, a receipt at the destination
// recorded for the house): DIRECT. Otherwise it is inherited from the consolidations it was in:
//
//   - a plan or an estimate, from the consolidation the shipment is in now;
//   - that a milestone of the consolidation's arrangements happened (its booking, its master number), from the
//     consolidation the shipment is in now, whenever it happened: the booking confirmed before the house joined is the
//     house's booking now, and that of a consolidation it left is not;
//   - that a milestone of the consolidation's loads happened (Physical), from a consolidation the shipment has pieces
//     loaded in: the one it is in now, and one it has left for what happened while it was in it. A house left in the
//     warehouse did not depart with the flight;
//   - of a milestone counted for the shipment itself (Counted), nothing that says it happened: the shipment's own
//     facts say how far it is, also when they say nothing yet.
//
// Inherited evidence that states pieces (18 of the consolidation's 30 received from the flight) is of the
// consolidation's pieces: nobody says whose they are, so the shipment's entry waits until they add up to the whole,
// and is then achieved, without pieces of its own.
//
// The evidence used is listed, the consolidation's beside the shipment's own. Two different sources that state
// different pieces, or different times, for one event disagree: Conflict.
//
// An entry that does not apply to the shipment's service scope, or to a consolidation of its kind, is NOT_APPLICABLE
// and lists nothing.
func ProjectShipment(t Template, s Of, own []Item, consols []InConsolidation) []Milestone {
	consols = slices.Clone(consols)
	slices.SortFunc(consols, func(a, b InConsolidation) int { return cmp.Or(a.From.Compare(b.From), cmp.Compare(a.ID, b.ID)) })
	var out []Milestone
	for n, e := range t.Entries {
		m := Milestone{Code: e.Code, Sequence: n + 1, Group: e.Group, Level: e.Level, Enterable: e.Enterable, Derivation: Direct}
		if !e.Applies(s.Scope, s.CoLoad, s.Customs) {
			m.Status, m.Derivation, m.Enterable = StatusNotApplicable, "", false
			out = append(out, m)
			continue
		}
		mine := of(own, e.Code)
		for _, i := range mine {
			m.Evidence = append(m.Evidence, view(i, ""))
		}
		if e.Level != LevelConsolidation {
			out = append(out, entry(m, mine))
			continue
		}
		counted := slices.Contains(s.Counted, e.Code)
		var inherited []Item
		for _, c := range consols {
			for _, i := range of(c.Items, e.Code) {
				now := c.Until.IsZero()
				take := now
				if i.Classifier == Actual && e.Physical {
					during := !i.EventAt.Before(c.From) && i.EventAt.Before(c.Until)
					take = (now || during) && c.Loaded && !counted
				}
				if take {
					i.Inherited = true
					inherited = append(inherited, i)
					m.Evidence = append(m.Evidence, view(i, c.ID))
				}
			}
		}
		slices.SortFunc(inherited, order)
		if len(only(mine, Actual)) == 0 {
			// nothing of the shipment's own says it happened: the consolidation's evidence stands, and the shipment's
			// own plan or estimate, where it has one, is kept beside it
			m.Derivation = Inherited
			m = entry(m, append(slices.Clone(inherited), only(mine, Planned)...))
			if m.TotalPieces > 0 { // the consolidation's pieces, not the shipment's
				if m.Pieces < m.TotalPieces {
					m.Status, m.Actual = StatusPending, nil
					if m.Estimated != nil {
						m.Status = StatusEstimated
					}
				}
				m.Pieces, m.TotalPieces = 0, 0
			}
			if est, ok := latest(mine, Estimated); ok && m.Actual == nil {
				m.Estimated = at(est, true)
				m.Status = StatusEstimated
			}
			if (len(inherited) == 0 && len(mine) > 0) || counted {
				m.Derivation = Direct
			}
			out = append(out, m)
			continue
		}
		m = entry(m, mine)
		if p, ok := latest(inherited, Planned); ok && m.Planned == nil {
			m.Planned = at(p, true)
		}
		if est, ok := latest(inherited, Estimated); ok && m.Estimated == nil {
			m.Estimated = at(est, true)
		}
		// the shipment's own evidence and the consolidation's, of one event, from two sources, at two times
		if both := timesDisagree(append(only(inherited, Actual), only(mine, Actual)...)); len(both) > 0 {
			m.Conflict, m.Disagreements = true, mergeLabels(m.Disagreements, both.owned())
		}
		out = append(out, m)
	}
	return out
}
