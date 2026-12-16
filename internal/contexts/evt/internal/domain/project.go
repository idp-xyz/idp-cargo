package domain

import (
	"cmp"
	"slices"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// Item is one piece of evidence the projection weighs: a fact read from a context, or evidence recorded here.
type Item struct {
	Origin      string // api.OriginContext or api.OriginOperator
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

// FromFact and FromRecorded make items of a context's fact and of recorded evidence.
func FromFact(f api.Fact) Item {
	return Item{Origin: api.OriginContext, Source: f.Source, Reference: f.Reference, Code: f.Code, Classifier: f.Classifier, EventAt: f.At.UTC(),
		RecordedAt: f.RecordedAt.UTC(), Transport: f.Transport, Location: f.Location, Pieces: f.Pieces, TotalPieces: f.TotalPieces}
}

func FromRecorded(r Recorded) Item {
	return Item{Origin: api.OriginOperator, Source: r.Document.Source, Reference: r.Document.Reference, Code: r.Code, Classifier: r.Classifier,
		EventAt: r.EventAt.UTC(), RecordedAt: r.At.UTC(), Transport: r.Transport, Location: r.Location, Pieces: r.Pieces, TotalPieces: r.TotalPieces,
		EvidenceID: r.ID, By: r.By, DocumentSHA: r.Document.SHA256, Note: r.Note}
}

// order sorts evidence in the one order every view lists it in, whatever order it came in: by event time, then by
// what tells it apart.
func order(a, b Item) int {
	return cmp.Or(a.EventAt.Compare(b.EventAt), cmp.Compare(a.Origin, b.Origin), cmp.Compare(a.Source, b.Source), cmp.Compare(a.Reference, b.Reference),
		cmp.Compare(a.EvidenceID, b.EvidenceID), cmp.Compare(a.Classifier, b.Classifier), cmp.Compare(a.Transport, b.Transport),
		a.RecordedAt.Compare(b.RecordedAt), cmp.Compare(a.Pieces, b.Pieces), cmp.Compare(a.TotalPieces, b.TotalPieces))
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

// pieces adds up what actual evidence says of pieces: by event, the most any evidence states for it; the total is the
// largest stated. stated is false when no evidence states pieces: the milestone is then whole. disagree
// says two different sources state different pieces of the same total for one flight or voyage.
func pieces(actual []Item) (got, total int64, stated, disagree bool) {
	// one event is one flight or voyage, whoever reports it; evidence that names none (a delivery in two parts) is one
	// event per time it happened
	type key struct {
		transport string
		at        time.Time
	}
	most := map[key]Item{}
	for _, i := range actual {
		if i.TotalPieces == 0 {
			continue
		}
		stated = true
		total = max(total, i.TotalPieces)
		k := key{transport: i.Transport}
		if i.Transport == "" {
			k.at = i.EventAt
		}
		if m, ok := most[k]; ok {
			if m.TotalPieces == i.TotalPieces && m.Pieces != i.Pieces && (m.Origin != i.Origin || m.Source != i.Source) {
				disagree = true
			}
			if i.Pieces <= m.Pieces {
				continue
			}
		}
		most[k] = i
	}
	for _, m := range most {
		got += m.Pieces
	}
	return min(got, total), total, stated, disagree
}

// timesDisagree reports whether two different sources state different times for one event that each says happened
// whole: the same flight or voyage, or, of evidence that names none, the milestone itself. Evidence that states pieces
// is of a part, and parts happen at their own times.
func timesDisagree(actual []Item) bool {
	for n, a := range actual {
		for _, b := range actual[n+1:] {
			if a.TotalPieces == 0 && b.TotalPieces == 0 && a.Transport == b.Transport && (a.Origin != b.Origin || a.Source != b.Source) &&
				!a.EventAt.Equal(b.EventAt) {
				return true
			}
		}
	}
	return false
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

func view(i Item, consolidation string) api.Evidence {
	return api.Evidence{Code: i.Code, Origin: i.Origin, Source: i.Source, Reference: i.Reference, Classifier: i.Classifier, EventAt: i.EventAt, RecordedAt: i.RecordedAt,
		Transport: i.Transport, Location: i.Location, Pieces: i.Pieces, TotalPieces: i.TotalPieces, EvidenceID: i.EvidenceID, By: i.By,
		DocumentSHA: i.DocumentSHA, Note: i.Note, ConsolidationID: consolidation}
}

func at(i Item, ok bool) *time.Time {
	if !ok {
		return nil
	}
	t := i.EventAt
	return &t
}

// entry fills a milestone from the evidence in force for it (own) and the evidence listed with it.
func entry(m api.Milestone, own []Item) api.Milestone {
	m.Planned, m.Estimated = at(latest(own, api.Planned)), at(latest(own, api.Estimated))
	actual := only(own, api.Actual)
	if len(actual) == 0 {
		m.Status = api.StatusPending
		if m.Estimated != nil {
			m.Status = api.StatusEstimated
		}
		return m
	}
	first := actual[0].EventAt // own is in order: the earliest evidence that it happened
	m.Actual = &first
	got, total, stated, disagree := pieces(actual)
	m.Status, m.Conflict = api.StatusAchieved, m.Conflict || disagree || timesDisagree(actual)
	if stated {
		m.Pieces, m.TotalPieces = got, total
		if got < total {
			m.Status = api.StatusPartiallyAchieved
		}
	}
	return m
}

// ProjectConsolidation is a consolidation's milestones: the entries of its level, from its own evidence.
func ProjectConsolidation(t Template, items []Item) []api.Milestone {
	var out []api.Milestone
	for n, e := range t.Entries {
		if e.Level != api.LevelConsolidation {
			continue
		}
		own := of(items, e.Code)
		m := api.Milestone{Code: e.Code, Sequence: n + 1, Group: e.Group, Level: e.Level, Enterable: e.Enterable}
		for _, i := range own {
			m.Evidence = append(m.Evidence, view(i, ""))
		}
		out = append(out, entry(m, own))
	}
	return out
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
//   - of a milestone counted for the shipment itself (counted), nothing that says it happened: the shipment's own
//     facts say how far it is, also when they say nothing yet.
//
// The evidence used is listed, the consolidation's beside the shipment's own. Two different sources that state
// different pieces, or different times, for one event disagree: Conflict.
//
// An entry that does not apply to the shipment's service scope is NOT_APPLICABLE and lists nothing.
func ProjectShipment(t Template, scope string, counted []string, own []Item, consols []InConsolidation) []api.Milestone {
	consols = slices.Clone(consols)
	slices.SortFunc(consols, func(a, b InConsolidation) int { return cmp.Or(a.From.Compare(b.From), cmp.Compare(a.ID, b.ID)) })
	var out []api.Milestone
	for n, e := range t.Entries {
		m := api.Milestone{Code: e.Code, Sequence: n + 1, Group: e.Group, Level: e.Level, Enterable: e.Enterable, Derivation: api.Direct}
		if !e.Applies(scope) {
			m.Status, m.Derivation, m.Enterable = api.StatusNotApplicable, "", false
			out = append(out, m)
			continue
		}
		mine := of(own, e.Code)
		for _, i := range mine {
			m.Evidence = append(m.Evidence, view(i, ""))
		}
		if e.Level != api.LevelConsolidation {
			out = append(out, entry(m, mine))
			continue
		}
		var inherited []Item
		for _, c := range consols {
			for _, i := range of(c.Items, e.Code) {
				now := c.Until.IsZero()
				take := now
				if i.Classifier == api.Actual && e.Physical {
					during := !i.EventAt.Before(c.From) && i.EventAt.Before(c.Until)
					take = (now || during) && c.Loaded && !slices.Contains(counted, e.Code)
				}
				if take {
					inherited = append(inherited, i)
					m.Evidence = append(m.Evidence, view(i, c.ID))
				}
			}
		}
		slices.SortFunc(inherited, order)
		if len(only(mine, api.Actual)) == 0 {
			// nothing of the shipment's own says it happened: the consolidation's evidence stands, and the shipment's
			// own plan or estimate, where it has one, is kept beside it
			m.Derivation = api.Inherited
			m = entry(m, append(slices.Clone(inherited), only(mine, api.Planned)...))
			if est, ok := latest(mine, api.Estimated); ok && m.Actual == nil {
				m.Estimated = at(est, true)
				m.Status = api.StatusEstimated
			}
			if (len(inherited) == 0 && len(mine) > 0) || slices.Contains(counted, e.Code) {
				m.Derivation = api.Direct
			}
			out = append(out, m)
			continue
		}
		m = entry(m, mine)
		if p, ok := latest(inherited, api.Planned); ok && m.Planned == nil {
			m.Planned = at(p, true)
		}
		if est, ok := latest(inherited, api.Estimated); ok && m.Estimated == nil {
			m.Estimated = at(est, true)
		}
		// the shipment's own evidence and the consolidation's, of one event, from two sources, at two times
		m.Conflict = m.Conflict || timesDisagree(append(only(inherited, api.Actual), only(mine, api.Actual)...))
		out = append(out, m)
	}
	return out
}
