package fin

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	bento "go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Accounting periods, posting keys and posting instructions (V2.163; 验收标准_阶段8_费用余下与后台作业.md 十一).

func (m *Module) OpenAccountingPeriod(ctx context.Context, cmd api.OpenAccountingPeriod) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).OpenPeriod(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionOpenAccountingPeriod,
		cmd.LegalEntityID, 0, cmd.OccurredAt, cmd), cmd.LegalEntityID, cmd.Period)
	return receipt(r, err)
}

func (m *Module) CloseAccountingPeriod(ctx context.Context, cmd api.CloseAccountingPeriod) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).ClosePeriod(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionCloseAccountingPeriod,
		cmd.LegalEntityID, 0, cmd.OccurredAt, cmd), cmd.LegalEntityID, cmd.Period)
	return receipt(r, err)
}

func (m *Module) SetPostingKey(ctx context.Context, cmd api.SetPostingKey) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).SetPostingKey(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionSetPostingKey,
		cmd.LegalEntityID, 0, cmd.OccurredAt, cmd), cmd.LegalEntityID, cmd.Subject, cmd.PostingKey)
	return receipt(r, err)
}

func (m *Module) GeneratePostingInstructions(ctx context.Context, cmd api.GeneratePostingInstructions) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).GeneratePostings(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID,
		api.ActionGeneratePostingInstructions, cmd.SubjectID, 0, cmd.OccurredAt, cmd),
		application.PostingEvent{Type: cmd.EventType, SubjectID: cmd.SubjectID, JobID: cmd.JobID, Version: cmd.Version})
	return receipt(r, err)
}

func (m *Module) SendPostingInstruction(ctx context.Context, cmd api.SendPostingInstruction) (api.PostingInstruction, error) {
	in, err := m.deps(cmd.TenantID, cmd.CommandID).SendPosting(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionSendPostingInstruction,
		cmd.InstructionID, 0, cmd.OccurredAt, cmd), cmd.InstructionID)
	if err != nil {
		return api.PostingInstruction{}, classify(err)
	}
	return instructionView(in), nil
}

func (m *Module) ReissuePostingInstruction(ctx context.Context, cmd api.ReissuePostingInstruction) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).ReissuePosting(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID,
		api.ActionReissuePostingInstruction, cmd.InstructionID, 0, cmd.OccurredAt, cmd), cmd.InstructionID)
	return receipt(r, err)
}

func (m *Module) AnswerPostingInstruction(ctx context.Context, cmd api.AnswerPostingInstruction) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).AnswerPosting(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionAnswerPostingInstruction,
		cmd.InstructionID, 0, cmd.OccurredAt, cmd), cmd.InstructionID, cmd.Acknowledged, cmd.ERPReference, cmd.Reason)
	return receipt(r, err)
}

// postingReads runs fn in a read transaction of the tenant with the posting store.
func (m *Module) postingReads(ctx context.Context, tenant string, fn func(context.Context, postgres.PostingStore) error) error {
	s := postgres.PostingStore{DB: m.db}
	return classify((bento.TenantTransactor{DB: m.db, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error { return fn(txCtx, s) }))
}

func (m *Module) ListAccountingPeriods(ctx context.Context, q api.ListAccountingPeriods) ([]api.AccountingPeriod, error) {
	var out []api.AccountingPeriod
	err := m.postingReads(ctx, q.TenantID, func(txCtx context.Context, s postgres.PostingStore) error {
		periods, err := s.Periods(txCtx, domain.TenantID(q.TenantID), q.LegalEntityID)
		for _, p := range periods {
			v := api.AccountingPeriod{Period: p.Period, State: p.State, OpenedBy: p.OpenedBy, OpenedAt: p.OpenedAt, ClosedBy: p.ClosedBy}
			if !p.ClosedAt.IsZero() {
				at := p.ClosedAt
				v.ClosedAt = &at
			}
			out = append(out, v)
		}
		return err
	})
	return out, err
}

func (m *Module) ListPostingKeys(ctx context.Context, q api.ListPostingKeys) ([]api.PostingKey, error) {
	var out []api.PostingKey
	err := m.postingReads(ctx, q.TenantID, func(txCtx context.Context, s postgres.PostingStore) error {
		keys, err := s.Keys(txCtx, domain.TenantID(q.TenantID), q.LegalEntityID)
		for _, k := range keys {
			out = append(out, api.PostingKey{Subject: k.Subject, Version: k.Version, PostingKey: k.Key, SetBy: k.SetBy, SetAt: k.SetAt})
		}
		return err
	})
	return out, err
}

func (m *Module) ListPostingInstructions(ctx context.Context, q api.ListPostingInstructions) ([]api.PostingInstruction, error) {
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	var out []api.PostingInstruction
	err := m.postingReads(ctx, q.TenantID, func(txCtx context.Context, s postgres.PostingStore) error {
		pending := ""
		switch {
		case q.Sendable:
			pending = postgres.PendingSendable
		case q.WaitingForPeriod:
			pending = postgres.PendingWaiting
		case q.ToReissue:
			pending = postgres.RejectedToReissue
		}
		found, err := s.Instructions(txCtx, domain.TenantID(q.TenantID), q.LegalEntityID, q.Status, pending, limit)
		for _, in := range found {
			out = append(out, instructionView(in))
		}
		return err
	})
	return out, err
}

func (m *Module) GetPostingInstruction(ctx context.Context, q api.GetPostingInstruction) (api.PostingInstruction, error) {
	var out api.PostingInstruction
	err := m.postingReads(ctx, q.TenantID, func(txCtx context.Context, s postgres.PostingStore) error {
		in, found, err := s.Instruction(txCtx, domain.TenantID(q.TenantID), q.InstructionID)
		if err == nil && !found {
			return api.ErrNotFound
		}
		out = instructionView(in)
		return err
	})
	return out, err
}

func instructionView(in domain.PostingInstruction) api.PostingInstruction {
	out := api.PostingInstruction{InstructionID: in.ID, LegalEntityID: in.LegalEntityID, Kind: in.Kind, SourceRef: in.SourceRef, BusinessDate: in.BusinessDate,
		FunctionalCurrency: in.Currency, CreatedAt: in.CreatedAt.UTC().Truncate(time.Microsecond), Status: in.Status, StatusNo: in.StatusNo,
		StatusAt: in.StatusAt.Truncate(time.Microsecond), Period: in.Period,
		ERPReference: in.ERPReference, Reason: in.Reason, Reissued: in.Reissued}
	for _, l := range in.Lines {
		out.Lines = append(out.Lines, api.PostingLine{Subject: l.Subject, PostingKey: l.Key, Side: l.Side, Amount: l.Amount,
			Functional: kernel.Money{Currency: in.Currency, Minor: l.Functional}, Reference: l.Reference})
	}
	return out
}
