package cus

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	domain "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// CUS V2.155: screening (验收标准_阶段7_报关与舱单.md 二十一).

var (
	_ api.ScreeningCommands = (*Module)(nil)
	_ api.ScreeningQueries  = (*Module)(nil)
)

func screeningResult(r application.Receipt, err error) (api.ScreeningResult, error) {
	if err != nil {
		return api.ScreeningResult{}, wrap(err)
	}
	out := api.ScreeningResult{CommandID: r.CommandID, Version: r.Version, Revision: r.Revision}
	switch r.Kind {
	case "ScreeningList":
		out.ListID = r.ScreeningID
	default:
		if r.ScreeningID != "" {
			out.Cases = strings.Split(r.ScreeningID, ",")
			if len(out.Cases) == 1 {
				out.CaseID = out.Cases[0]
			}
		}
	}
	return out, nil
}

func (m *Module) ImportScreeningList(ctx context.Context, cmd api.ImportScreeningList) (api.ScreeningResult, error) {
	return screeningResult(m.deps(cmd.TenantID, cmd.CommandID).ImportScreeningList(ctx, cmd))
}

func (m *Module) VerifyScreeningList(ctx context.Context, cmd api.VerifyScreeningList) (api.ScreeningResult, error) {
	return screeningResult(m.deps(cmd.TenantID, cmd.CommandID).VerifyScreeningList(ctx, cmd))
}

func (m *Module) ScreenParty(ctx context.Context, cmd api.ScreenParty) (api.ScreeningResult, error) {
	return screeningResult(m.deps(cmd.TenantID, cmd.CommandID).ScreenParty(ctx, cmd))
}

func (m *Module) ScreenOrder(ctx context.Context, cmd api.ScreenOrder) (api.ScreeningResult, error) {
	return screeningResult(m.deps(cmd.TenantID, cmd.CommandID).ScreenOrder(ctx, cmd))
}

// RescreenAll screens a batch (二十四 1): what it screened, ORG's next page and whether more is to screen; a subject
// that failed is answered as the error, the others screened.
func (m *Module) RescreenAll(ctx context.Context, cmd api.RescreenAll) (api.ScreeningResult, error) {
	r, next, more, err := m.deps(cmd.TenantID, cmd.CommandID).RescreenAll(ctx, cmd)
	out, _ := screeningResult(r, nil)
	out.CommandID, out.Next, out.More = cmd.CommandID, next, more
	if err != nil {
		return out, wrap(err)
	}
	return out, nil
}

func (m *Module) ReleaseScreeningHold(ctx context.Context, cmd api.ReleaseScreeningHold) (api.ScreeningResult, error) {
	r, err := screeningResult(m.deps(cmd.TenantID, cmd.CommandID).ReleaseScreeningHold(ctx, cmd))
	return m.withStatus(ctx, cmd.TenantID, r, err)
}

func (m *Module) ReviewScreeningRelease(ctx context.Context, cmd api.ReviewScreeningRelease) (api.ScreeningResult, error) {
	r, err := screeningResult(m.deps(cmd.TenantID, cmd.CommandID).ReviewScreeningRelease(ctx, cmd))
	return m.withStatus(ctx, cmd.TenantID, r, err)
}

func (m *Module) ConfirmScreeningHit(ctx context.Context, cmd api.ConfirmScreeningHit) (api.ScreeningResult, error) {
	r, err := screeningResult(m.deps(cmd.TenantID, cmd.CommandID).ConfirmScreeningHit(ctx, cmd))
	return m.withStatus(ctx, cmd.TenantID, r, err)
}

func (m *Module) withStatus(ctx context.Context, tenant string, r api.ScreeningResult, err error) (api.ScreeningResult, error) {
	if err != nil || r.CaseID == "" {
		return r, err
	}
	if c, err := m.GetScreeningCase(ctx, api.GetScreeningCase{TenantID: tenant, CaseID: r.CaseID}); err == nil {
		r.Status = c.Status
	}
	return r, nil
}

func listView(l *domain.ScreeningList, revision int64) api.ScreeningList {
	st := l.State()
	out := api.ScreeningList{ListID: st.ListID, Kind: string(st.Kind), Title: st.Title, Holds: st.Kind.Holds(), Revision: revision,
		Versions: []api.ScreeningListVersionView{}}
	for _, v := range st.Versions {
		out.Versions = append(out.Versions, api.ScreeningListVersionView{Version: v.No, SourceURL: v.SourceURL, RetrievedAt: v.RetrievedAt, SHA256: v.SHA256,
			Status: v.Status, Entries: len(v.Entries), ImportedBy: v.ImportedBy, ImportedAt: v.ImportedAt, VerifiedBy: v.VerifiedBy, VerifiedAt: v.VerifiedAt})
	}
	return out
}

func (m *Module) GetScreeningList(ctx context.Context, q api.GetScreeningList) (api.ScreeningList, error) {
	l, revision, err := m.queries(q.TenantID).ScreeningList(ctx, q.TenantID, q.ListID)
	if err != nil {
		return api.ScreeningList{}, wrap(err)
	}
	return listView(l, revision), nil
}

func (m *Module) ListScreeningLists(ctx context.Context, q api.ListScreeningLists) ([]api.ScreeningList, error) {
	ls, revisions, err := m.queries(q.TenantID).ScreeningLists(ctx, q.TenantID)
	if err != nil {
		return nil, wrap(err)
	}
	out := []api.ScreeningList{}
	for i, l := range ls {
		out = append(out, listView(l, revisions[i]))
	}
	return out, nil
}

// ListScreeningEntries reads a page of a version's entries.
func (m *Module) ListScreeningEntries(ctx context.Context, q api.ListScreeningEntries) (api.ScreeningListEntries, error) {
	limit, text := q.Limit, strings.TrimSpace(q.Text)
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	after, err := strconv.Atoi(cmp.Or(q.After, "0"))
	if q.Version < 1 || err != nil || after < 0 || utf8.RuneCountInString(text) > 100 {
		return api.ScreeningListEntries{}, wrap(application.ErrInvalidQuery)
	}
	es, err := m.queries(q.TenantID).ScreeningEntries(ctx, q.TenantID, q.ListID, q.Version, after, text, limit+1)
	if err != nil {
		return api.ScreeningListEntries{}, wrap(err)
	}
	out := api.ScreeningListEntries{Items: []api.ScreeningListEntryView{}}
	if len(es) > limit {
		es = es[:limit]
		out.Next = strconv.Itoa(es[limit-1].No)
	}
	for _, e := range es {
		out.Items = append(out.Items, api.ScreeningListEntryView{EntryNo: e.No, Name: e.Name, Aliases: e.Aliases, Identifiers: e.Identifiers, Country: e.Country, Raw: e.Raw})
	}
	return out, nil
}

func caseOfScreening(c *domain.ScreeningCase, revision int64) api.ScreeningCase {
	st := c.State()
	out := api.ScreeningCase{CaseID: st.CaseID, Revision: revision, SubjectKind: st.Subject.Kind, SubjectID: st.Subject.ID, OrderID: st.Subject.OrderID,
		Status: c.Status(), Holds: c.Holds(), HeldSince: c.HeldSince(), Runs: []api.ScreeningRunView{}, Decisions: []api.ScreeningDecisionView{}}
	for _, r := range st.Runs {
		v := api.ScreeningRunView{No: r.No, Reason: r.Reason, Name: r.Name, Identifiers: r.Identifiers, Country: r.Country, Operator: r.Operator, Outcome: r.Outcome, By: r.By, At: r.At,
			Matches: []api.ScreeningMatch{}}
		for _, x := range r.Matches {
			v.Matches = append(v.Matches, api.ScreeningMatch{ListID: x.ListID, Kind: string(x.Kind), Version: x.Version, EntryNo: x.EntryNo, Level: x.Level,
				Holds: x.Holds, On: x.On})
		}
		out.Runs = append(out.Runs, v)
	}
	for _, d := range st.Decisions {
		out.Decisions = append(out.Decisions, api.ScreeningDecisionView{No: d.No, RunNo: d.RunNo, Kind: d.Kind, Reason: d.Reason, Basis: d.Basis,
			Report: d.Report, ReportDetail: d.ReportDetail, By: d.By, At: d.At})
	}
	return out
}

func (m *Module) screeningCases(ctx context.Context, tenant string, list func(context.Context, application.ScreeningStore) ([]string, error)) ([]api.ScreeningCase, error) {
	cs, revisions, err := m.queries(tenant).ScreeningCases(ctx, tenant, list)
	if err != nil {
		return nil, wrap(err)
	}
	out := []api.ScreeningCase{}
	for i, c := range cs {
		out = append(out, caseOfScreening(c, revisions[i]))
	}
	return out, nil
}

func (m *Module) GetScreeningCase(ctx context.Context, q api.GetScreeningCase) (api.ScreeningCase, error) {
	cs, err := m.screeningCases(ctx, q.TenantID, func(context.Context, application.ScreeningStore) ([]string, error) { return []string{q.CaseID}, nil })
	if err != nil {
		return api.ScreeningCase{}, err
	}
	if err = m.nameEntries(ctx, q.TenantID, cs); err != nil {
		return api.ScreeningCase{}, err
	}
	return cs[0], nil
}

// nameEntries writes the names of the entries matched, for the compliance staff alone, whose reads these are: whom a gate
// refuses is told the party and its case, never an entry (V2.196: the names were never answered).
func (m *Module) nameEntries(ctx context.Context, tenant string, cs []api.ScreeningCase) error {
	if len(cs) == 0 {
		return nil
	}
	ids := make([]string, len(cs))
	for i, c := range cs {
		ids[i] = c.CaseID
	}
	names, err := m.queries(tenant).ScreeningEntryNames(ctx, tenant, ids)
	if err != nil {
		return wrap(err)
	}
	for _, c := range cs {
		for _, r := range c.Runs {
			for i, x := range r.Matches {
				r.Matches[i].EntryName = names[application.EntryRef{ListID: x.ListID, Version: x.Version, No: x.EntryNo}]
			}
		}
	}
	return nil
}

// ListScreeningHolds lists the cases held, pending review or confirmed: those to decide first, the longest held first, cut
// to the limit only then (the review of V2.196, M2).
func (m *Module) ListScreeningHolds(ctx context.Context, q api.ListScreeningHolds) ([]api.ScreeningCase, error) {
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	out, err := m.screeningCases(ctx, q.TenantID, func(ctx context.Context, s application.ScreeningStore) ([]string, error) {
		cases, err := s.HeldCases(ctx, q.TenantID)
		return domain.LongestHeld(cases, limit), err
	})
	if err != nil {
		return nil, err
	}
	return out, m.nameEntries(ctx, q.TenantID, out)
}

// ListScreeningOfSubjects answers the cases of parties and of orders' addresses.
func (m *Module) ListScreeningOfSubjects(ctx context.Context, q api.ListScreeningOfSubjects) ([]api.ScreeningCase, error) {
	if len(q.PartyIDs)+len(q.OrderIDs) == 0 || len(q.PartyIDs) > 100 || len(q.OrderIDs) > 100 {
		return nil, wrap(application.ErrInvalidQuery)
	}
	parties, orders := q.PartyIDs, q.OrderIDs
	if parties == nil {
		parties = []string{}
	}
	if orders == nil {
		orders = []string{}
	}
	return m.screeningCases(ctx, q.TenantID, func(ctx context.Context, s application.ScreeningStore) ([]string, error) {
		return s.CasesOf(ctx, q.TenantID, parties, orders)
	})
}

// The screening gate (V2.156).
var (
	_ api.ScreeningGateCommands = (*Module)(nil)
	_ api.ScreeningGateQueries  = (*Module)(nil)
)

func (m *Module) SetScreeningGate(ctx context.Context, cmd api.SetScreeningGate) (api.ScreeningResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).SetScreeningGate(ctx, cmd)
	if err != nil {
		return api.ScreeningResult{}, wrap(err)
	}
	return api.ScreeningResult{CommandID: r.CommandID, Version: r.Version, Revision: r.Revision, Status: map[bool]string{true: "ENABLED", false: "DISABLED"}[cmd.Enabled]}, nil
}

func (m *Module) GetScreeningGate(ctx context.Context, q api.GetScreeningGate) (api.ScreeningGate, error) {
	vs, err := m.queries(q.TenantID).ScreeningGate(ctx, q.TenantID)
	if err != nil {
		return api.ScreeningGate{}, wrap(err)
	}
	out := api.ScreeningGate{Versions: []api.ScreeningGateVersion{}}
	for _, v := range vs {
		out.Versions = append(out.Versions, api.ScreeningGateVersion{Version: v.Version, Enabled: v.Enabled, Reason: v.Reason, By: v.By, At: v.At})
		out.Enabled = v.Enabled
	}
	return out, nil
}

// GetScreeningClearance is the platform's (not a route): whether the gate lets the orders' work go on, for DOC's house
// documents and release; it names the subjects and cases that block, never their names.
func (m *Module) GetScreeningClearance(ctx context.Context, q api.GetScreeningClearance) (api.ScreeningClearance, error) {
	if len(q.OrderIDs) > 100 || len(q.PartyIDs) > 100 {
		return api.ScreeningClearance{}, wrap(application.ErrInvalidQuery)
	}
	at := q.At
	if at.IsZero() {
		at = m.clock.Now()
	}
	c, err := m.deps(q.TenantID, "").Clearance(ctx, q.TenantID, q.OrderIDs, q.PartyIDs, at.UTC())
	if err != nil {
		return api.ScreeningClearance{}, wrap(err)
	}
	return c, nil
}

var _ api.ScreeningShipmentCommands = (*Module)(nil)

// ScreenShipment is the platform's (not a route): the worker screens the shipments in flight once the gate is set.
func (m *Module) ScreenShipment(ctx context.Context, cmd api.ScreenShipment) (api.ScreeningResult, error) {
	return screeningResult(m.deps(cmd.TenantID, cmd.CommandID).ScreenShipment(ctx, cmd))
}
