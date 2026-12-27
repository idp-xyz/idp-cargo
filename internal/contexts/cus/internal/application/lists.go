package application

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
	"go.idp.xyz/idp-cargo/internal/foundation/paging"
)

// The lists of V2.192 (验收标准_阶段11_界面.md 二十三 1). A row's status is the domain's, from the whole case or manifest, not a
// second reading of the rules in SQL: the store names the ones that may be asked for, the latest first, and what the
// domain says of each decides.

// CaseFilter and ManifestFilter are what a list asks for; an empty field does not narrow it.
type (
	CaseFilter struct {
		Status, Filer, Broker, LegalEntity string
		Shipments                          []string
		AwaitingCheck, Held, NotReleased   bool
	}
	ManifestFilter struct {
		FilingStatus, MasterNumber, LegalEntity string
		Shipments                               []string
		NeedsUpdate, AwaitingCheck              bool
	}
)

// ListStore names, the latest first, at most limit cases or manifests after the one given: every one the filter asks
// for, and perhaps others.
type ListStore interface {
	Cases(ctx context.Context, tenant string, f CaseFilter, after string, limit int) ([]string, error)
	Manifests(ctx context.Context, tenant string, f ManifestFilter, after string, limit int) ([]string, error)
}

// CaseRow is a case as a list shows it.
type CaseRow struct {
	Case                cus.CaseState
	Revision            int64
	Status              cus.CaseStatus
	Held                bool
	Released            bool // its release evidence is in force
	Issued              bool // it has release evidence, in force or taken back
	ToCheck, NotMatched int
}

// ManifestRow is a house manifest as a list shows it.
type ManifestRow struct {
	Manifest *cus.Manifest
	Revision int64
	Limit    cus.Deadline
}

// CaseSummaries answers a page of the tenant's cases, the latest opened first.
func (q Queries) CaseSummaries(ctx context.Context, tenant string, f CaseFilter, after string, limit int) (out []CaseRow, next string, err error) {
	if q.Lists == nil || q.Clearances == nil || q.Declarations == nil {
		return nil, "", ErrMissingDependency
	}
	err = q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, next, err = paging.Collect(after, limit, func(after string, limit int) ([]string, error) {
			return q.Lists.Cases(txCtx, tenant, f, after, limit)
		}, func(id string) (CaseRow, bool, error) {
			r, err := q.caseRow(txCtx, tenant, id)
			return r, err == nil && r.asked(f), err
		})
		return err
	})
	return out, next, err
}

func (r CaseRow) asked(f CaseFilter) bool {
	return (f.Status == "" || string(r.Status) == f.Status) && (!f.Held || r.Held) && (!f.AwaitingCheck || r.ToCheck > 0) &&
		(!f.NotReleased || r.Status != cus.CaseCancelled && !r.Released)
}

func (q Queries) caseRow(ctx context.Context, tenant, id string) (CaseRow, error) {
	c, revision, err := q.Cases.Get(ctx, tenant, id)
	if err != nil {
		return CaseRow{}, err
	}
	cl, err := q.clearance(ctx, tenant, c, true)
	if err != nil {
		return CaseRow{}, err
	}
	r := CaseRow{Case: c.State(), Revision: revision}
	r.Status, r.Held = cl.CaseStatus()
	for _, v := range cl.Receipts() {
		switch v.Status() {
		case cus.ReceiptPending:
			r.ToCheck++
		case cus.ReceiptNotMatched:
			r.NotMatched++
		}
	}
	// the shipment's evidence, when it is this case's: a case opened after a cancelled one starts without
	if vs := cl.Releases(); len(vs) > 0 && vs[len(vs)-1].CaseID == id {
		_, r.Released = cl.Release()
		r.Issued = true
	}
	return r, nil
}

// clearance reads a case's clearance in the query's transaction. A list leaves out the declarations of a case without a
// receipt (answered): no filing is answered then, and the case has its stored status.
func (q Queries) clearance(ctx context.Context, tenant string, c *cus.Case, answered bool) (*cus.Clearance, error) {
	st := c.State()
	receipts, err := q.Clearances.Receipts(ctx, tenant, st.CaseID)
	if err != nil {
		return nil, err
	}
	var decls []*cus.Declaration
	if !answered || len(receipts) > 0 {
		ids, err := q.Declarations.OfCase(ctx, tenant, st.CaseID)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			decl, _, err := q.Declarations.Get(ctx, tenant, id)
			if err != nil {
				return nil, err
			}
			decls = append(decls, decl)
		}
	}
	releases, err := q.Clearances.Releases(ctx, tenant, st.ShipmentID)
	if err != nil {
		return nil, err
	}
	return cus.RestoreClearance(st, decls, receipts, releases), nil
}

// ManifestSummaries answers a page of the tenant's house manifests, the latest opened first, with the time limit their
// first hand-over recorded.
func (q Queries) ManifestSummaries(ctx context.Context, tenant string, f ManifestFilter, after string, limit int) (out []ManifestRow, next string, err error) {
	if q.Lists == nil || q.Manifests == nil {
		return nil, "", ErrMissingDependency
	}
	err = q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, next, err = paging.Collect(after, limit, func(after string, limit int) ([]string, error) {
			return q.Lists.Manifests(txCtx, tenant, f, after, limit)
		}, func(id string) (ManifestRow, bool, error) {
			m, revision, err := q.Manifests.Get(txCtx, tenant, id)
			if err != nil {
				return ManifestRow{}, false, err
			}
			return ManifestRow{Manifest: m, Revision: revision, Limit: m.FilingLimit(cus.Deadline{})},
				(f.FilingStatus == "" || m.FilingStatus() == f.FilingStatus) && (!f.NeedsUpdate || m.NeedsUpdate()) && (!f.AwaitingCheck || m.ToCheck() > 0), nil
		})
		return err
	})
	return out, next, err
}

// ManifestLimit is the time limit of a house manifest's filing: the one its first hand-over recorded, else, of an open one
// we file, with the transmitter or not (the review of V2.201, M2), the one in force now or why there is none (V2.201), asked
// outside any CUS transaction (rule T3). What a hand-over recorded as the latest it could be bounds both (FilingLimit).
func ManifestLimit(ctx context.Context, sources api.ManifestSources, m *cus.Manifest) (api.ManifestTimeLimit, error) {
	limit, st := m.FilingLimit(cus.Deadline{}), m.State()
	var now api.ManifestTimeLimit
	if limit.At.IsZero() && st.Status == cus.ManifestOpen && st.Level == cus.L1 && sources != nil {
		var err error
		if now, err = sources.ManifestDeadline(ctx, st.TenantID, st.ShipmentID, m.Latest().Content.Mode); err != nil {
			return api.ManifestTimeLimit{}, err
		}
		limit = m.FilingLimit(cus.Deadline{At: now.At, Source: now.Source, NoLaterThan: now.NoLaterThan})
	}
	switch {
	case !limit.At.IsZero():
		return api.ManifestTimeLimit{At: limit.At, Source: limit.Source}, nil
	case now.Unknown == api.NoLimitCYCutOff: // still for people to enter
		now.NoLaterThan = limit.NoLaterThan
		return now, nil
	case !limit.NoLaterThan.IsZero():
		return api.ManifestTimeLimit{Unknown: api.NoLimitAtHandOver, NoLaterThan: limit.NoLaterThan}, nil
	}
	return now, nil
}

// evidenceOf answers the evidence a command names: each file's reference and SHA-256.
func evidenceOf(cmd any) [][2]string {
	change := func(c *api.ChangeApplication) [][2]string {
		if c == nil {
			return nil
		}
		return [][2]string{{c.EvidenceRef, c.EvidenceSHA256}}
	}
	switch c := cmd.(type) {
	case api.RecordFilingCapability:
		var out [][2]string
		for _, b := range c.Brokers {
			out = append(out, [2]string{b.EvidenceRef, b.EvidenceSHA256})
		}
		return out
	case api.AddSupportingDocument:
		return [][2]string{{c.EvidenceRef, c.EvidenceSHA256}}
	case api.RecordHandOverOutcome:
		return [][2]string{{c.EvidenceRef, c.EvidenceSHA256}}
	case api.RecordCustomsReceipt:
		return [][2]string{{c.EvidenceRef, c.EvidenceSHA256}}
	case api.HandOverHouseManifest:
		return change(c.Change)
	case api.RecordManifestOutcome:
		return [][2]string{{c.EvidenceRef, c.EvidenceSHA256}}
	case api.RecordManifestReceipt:
		return [][2]string{{c.EvidenceRef, c.EvidenceSHA256}}
	}
	return nil
}

// evidenceStored refuses a command whose evidence names a file of the platform's evidence store (EV-…) that the store does
// not hold for CUS with that SHA-256 (V2.192, 二十三 5; as V2.186 has DOC do). Another reference, a broker's mail or a
// number, is recorded as given. Asked after the authorization, outside CUS's transaction (rule T3).
func (d Deps) evidenceStored(ctx context.Context, tenant string, cmd any) error {
	if d.Evidence == nil {
		return nil
	}
	for _, e := range evidenceOf(cmd) {
		ref := strings.TrimSpace(e[0])
		if !evidence.IsStorageID(ref) {
			continue
		}
		sha, _, module, found, err := d.Evidence.EvidenceFile(ctx, tenant, ref)
		if err != nil {
			return err
		}
		if !found || module != "CUS" || sha != e[1] {
			return fmt.Errorf("%w: evidence %s", api.ErrEvidenceUnknown, ref)
		}
	}
	return nil
}

// ShipmentsOf splits a list's shipment ids (at most 100, separated by commas); refused is an empty or too long one.
func ShipmentsOf(ids string) (out []string, ok bool) {
	if ids == "" {
		return nil, true
	}
	out = strings.Split(ids, ",")
	return out, len(out) <= 100 && !slices.ContainsFunc(out, func(id string) bool { return id == "" || len(id) > 128 })
}
