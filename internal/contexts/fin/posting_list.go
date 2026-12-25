package fin

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	bento "go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var _ api.PostingListQueries = (*Module)(nil)

// ListPostingInstructionSummaries answers a page of the tenant's posting instructions, the latest written first (V2.194);
// the route authorizes "fin:ReadProfit".
func (m *Module) ListPostingInstructionSummaries(ctx context.Context, q api.ListPostingInstructionSummaries) (out api.PostingInstructionList, err error) {
	if err := civilDates(q.From, q.To); err != nil {
		return out, err
	}
	if q.Period != "" && !domain.ValidPeriod(q.Period) {
		return out, classify(fmt.Errorf("%w: the period %q (YYYY-MM)", domain.ErrInvalid, q.Period))
	}
	known := map[string][]string{q.Status: {domain.PostingPending, domain.PostingSent, domain.PostingAcknowledged, domain.PostingRejected}}
	if q.Kind != "" {
		known[q.Kind] = []string{domain.PostingARInvoice, domain.PostingARCredit, domain.PostingAPMatch, domain.PostingRecognition, domain.PostingPoolBalance}
	}
	if q.Attention != "" {
		known[q.Attention] = []string{api.PostingToReissue, api.PostingWaitingForPeriod, api.PostingUnanswered, api.PostingAnyAttention}
	}
	since := m.clock.Now().Add(-api.PostingUnansweredAfter)
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.Source, q.After}, known,
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.PostingInstructionSummary, error) {
			return l.Postings(ctx, q, since, limit)
		}, func(p api.PostingInstructionSummary) string { return p.InstructionID })
	return out, err
}

// ListPostingSubjects answers what a legal entity posts to, the ones without a posting key first (V2.194); the route
// authorizes "fin:Read".
func (m *Module) ListPostingSubjects(ctx context.Context, q api.ListPostingSubjects) (out []api.PostingSubject, err error) {
	if q.TenantID == "" {
		return nil, api.ErrUnauthenticated
	}
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID, Snapshot: true}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		out, err = postgres.ReceivableLists{DB: m.db}.Subjects(txCtx, q.TenantID, q.LegalEntityID)
		return err
	})
	return out, classify(err)
}
