package application

import (
	"context"
	"fmt"
	"slices"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	evt "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
)

// Queries are EVT's reads: a view is worked out, at every read, from what the other contexts hold now and the evidence
// recorded here that stands.
type Queries struct {
	Tx       TxRunner
	Evidence EvidenceStore
	Sources  api.Sources
	Settings SettingsStore // EVT's settings (V2.145)
	Clock    Clock
}

func (q Queries) check(ctx context.Context, tenant, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if q.Tx == nil || q.Evidence == nil || q.Sources == nil {
		return ErrMissingDependency
	}
	if tenant == "" {
		return ErrUnauthenticated
	}
	if id == "" {
		return ErrInvalidQuery
	}
	return nil
}

// standing is the evidence recorded of a subject that was not corrected or retracted, as items.
func (q Queries) standing(ctx context.Context, tenant, kind, subject string) ([]evt.Item, error) {
	var recorded []evt.Recorded
	if err := q.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		recorded, err = q.Evidence.OfSubject(txCtx, tenant, kind, subject)
		return err
	}); err != nil {
		return nil, err
	}
	var out []evt.Item
	for _, r := range recorded {
		if r.Stands() {
			out = append(out, evt.FromRecorded(r))
		}
	}
	return out, nil
}

// items makes the projection's items of the contexts' facts.
func items(facts []api.Fact) []evt.Item {
	out := make([]evt.Item, len(facts))
	for i, f := range facts {
		out[i] = evt.Item{Origin: evt.OriginContext, Source: f.Source, Reference: f.Reference, Code: f.Code, Classifier: f.Classifier, EventAt: f.At.UTC(),
			RecordedAt: f.RecordedAt.UTC(), Transport: f.Transport, Location: f.Location, Pieces: f.Pieces, TotalPieces: f.TotalPieces, Part: f.Part}
	}
	return out
}

// Milestones are the domain's milestones in the api's words.
func Milestones(ms []evt.Milestone) []api.Milestone {
	out := make([]api.Milestone, len(ms))
	for i, m := range ms {
		out[i] = api.Milestone{Code: m.Code, Sequence: m.Sequence, Group: m.Group, Level: m.Level, Status: m.Status, Derivation: m.Derivation,
			Enterable: m.Enterable, Planned: m.Planned, Estimated: m.Estimated, Actual: m.Actual, Pieces: m.Pieces, TotalPieces: m.TotalPieces, Conflict: m.Conflict,
			Disagreements: m.Disagreements}
		for _, e := range m.Evidence {
			out[i].Evidence = append(out[i].Evidence, api.Evidence(e))
		}
	}
	return out
}

// ShipmentMilestones is a shipment's view.
func (q Queries) ShipmentMilestones(ctx context.Context, tenant, id string) (api.MilestoneView, error) {
	if err := q.check(ctx, tenant, id); err != nil {
		return api.MilestoneView{}, err
	}
	f, err := q.Sources.ShipmentFacts(ctx, tenant, id)
	if err != nil {
		return api.MilestoneView{}, unknown(err, api.SubjectShipment, id)
	}
	t, ok := evt.TemplateOf(f.Mode)
	if !ok {
		return api.MilestoneView{}, fmt.Errorf("%w: shipment %s is %q", ErrNoTemplate, id, f.Mode)
	}
	own, err := q.standing(ctx, tenant, api.SubjectShipment, id)
	if err != nil {
		return api.MilestoneView{}, err
	}
	own = append(own, items(f.Facts)...)
	var consols []evt.InConsolidation
	facts := map[string][]evt.Item{}
	for _, a := range f.Attachments {
		if _, read := facts[a.ConsolidationID]; !read {
			c, err := q.Sources.ConsolidationFacts(ctx, tenant, a.ConsolidationID)
			if err != nil {
				return api.MilestoneView{}, unknown(err, api.SubjectConsolidation, a.ConsolidationID)
			}
			rec, err := q.standing(ctx, tenant, api.SubjectConsolidation, a.ConsolidationID)
			if err != nil {
				return api.MilestoneView{}, err
			}
			facts[a.ConsolidationID] = append(rec, items(c.Facts)...)
		}
		consols = append(consols, evt.InConsolidation{ID: a.ConsolidationID, From: a.From.UTC(), Until: a.Until.UTC(), Loaded: a.Loaded,
			Items: facts[a.ConsolidationID]})
	}
	return api.MilestoneView{TenantID: tenant, SubjectKind: api.SubjectShipment, SubjectID: id, Template: t.ID, Mode: f.Mode, ServiceScope: f.ServiceScope,
		CoLoad:     f.CoLoad,
		Milestones: Milestones(evt.ProjectShipment(t, evt.Of{Scope: f.ServiceScope, CoLoad: f.CoLoad, Counted: f.Counted, Customs: f.ExportCustoms}, own, consols))}, nil
}

// ConsolidationMilestones is a consolidation's view.
func (q Queries) ConsolidationMilestones(ctx context.Context, tenant, id string) (api.MilestoneView, error) {
	if err := q.check(ctx, tenant, id); err != nil {
		return api.MilestoneView{}, err
	}
	f, err := q.Sources.ConsolidationFacts(ctx, tenant, id)
	if err != nil {
		return api.MilestoneView{}, unknown(err, api.SubjectConsolidation, id)
	}
	t, ok := evt.TemplateOf(f.Mode)
	if !ok {
		return api.MilestoneView{}, fmt.Errorf("%w: consolidation %s is %q", ErrNoTemplate, id, f.Mode)
	}
	own, err := q.standing(ctx, tenant, api.SubjectConsolidation, id)
	if err != nil {
		return api.MilestoneView{}, err
	}
	return api.MilestoneView{TenantID: tenant, SubjectKind: api.SubjectConsolidation, SubjectID: id, Template: t.ID, Mode: f.Mode,
		CoLoad:     f.CoLoad,
		Milestones: Milestones(evt.ProjectConsolidation(t, f.CoLoad, append(own, items(f.Facts)...)))}, nil
}

// EvidenceOf lists everything recorded here of a subject, superseded evidence included, in the order it was recorded.
func (q Queries) EvidenceOf(ctx context.Context, tenant, kind, subject string) ([]api.Evidence, error) {
	if err := q.check(ctx, tenant, subject); err != nil {
		return nil, err
	}
	if kind != api.SubjectShipment && kind != api.SubjectConsolidation {
		return nil, fmt.Errorf("%w: subject kind %q", ErrInvalidQuery, kind)
	}
	var recorded []evt.Recorded
	if err := q.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		recorded, err = q.Evidence.OfSubject(txCtx, tenant, kind, subject)
		return err
	}); err != nil {
		return nil, err
	}
	slices.SortFunc(recorded, func(a, b evt.Recorded) int {
		if c := a.EnteredAt.Compare(b.EnteredAt); c != 0 {
			return c
		}
		return compare(a.ID, b.ID)
	})
	out := make([]api.Evidence, len(recorded))
	for i, r := range recorded {
		out[i] = api.Evidence{Code: r.Code, Origin: api.OriginOperator, Source: r.Document.Source, Reference: r.Document.Reference, Classifier: r.Classifier, EventAt: r.EventAt,
			RecordedAt: r.At, Transport: r.Transport, Location: r.Location, Pieces: r.Pieces, TotalPieces: r.TotalPieces, EvidenceID: r.ID, By: r.By,
			DocumentSHA: r.Document.SHA256, Note: r.Note, SupersededBy: r.SupersededBy, SupersedeReason: r.SupersedeReason, Retracted: r.Retracted}
	}
	return out, nil
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
