package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// Customs' receipts (V2.150). Every receipt command locks the declaration of the hand-over it is of first (as the
// declaration's own commands do), then the case: a case's receipts, checks and release evidence are written one
// command at a time.

func (d Deps) receiptsReady() error {
	if d.Clearances == nil || d.Declarations == nil {
		return ErrMissingDependency
	}
	return nil
}

// clearance loads a case's clearance in the command's transaction: the declaration named (locked), then the case
// (locked), its other declarations, its receipts and its shipment's release evidence. It answers the declarations'
// revisions.
func (d Deps) clearance(ctx context.Context, tenant, caseID, lockDecl string) (*cus.Clearance, map[string]int64, error) {
	revisions := map[string]int64{}
	var locked *cus.Declaration
	if lockDecl != "" {
		decl, revision, err := d.Declarations.Lock(ctx, tenant, lockDecl)
		if err != nil {
			return nil, nil, err
		}
		locked, revisions[lockDecl] = decl, revision
	}
	c, _, err := d.Cases.Lock(ctx, tenant, caseID)
	if err != nil {
		return nil, nil, err
	}
	ids, err := d.Declarations.OfCase(ctx, tenant, caseID)
	if err != nil {
		return nil, nil, err
	}
	var decls []*cus.Declaration
	for _, id := range ids {
		if id == lockDecl {
			decls = append(decls, locked)
			continue
		}
		decl, revision, err := d.Declarations.Get(ctx, tenant, id)
		if err != nil {
			return nil, nil, err
		}
		decls, revisions[id] = append(decls, decl), revision
	}
	receipts, err := d.Clearances.Receipts(ctx, tenant, caseID)
	if err != nil {
		return nil, nil, err
	}
	releases, err := d.Clearances.Releases(ctx, tenant, c.State().ShipmentID)
	if err != nil {
		return nil, nil, err
	}
	return cus.RestoreClearance(c.State(), decls, receipts, releases), revisions, nil
}

// followHandOver makes the release evidence follow a hand-over just written, when it is now in the status given (sent,
// or failed): 十二 1. The declaration and the case are locked already.
func (d Deps) followHandOver(ctx context.Context, decl *cus.Declaration, submission string, status cus.SubmissionStatus, why, by string,
	at, entered time.Time) ([]cus.Event, error) {
	if d.Clearances == nil {
		return nil, nil
	}
	st := decl.State()
	written := false
	for _, s := range st.Submissions {
		written = written || (s.SubmissionID == submission && s.Status == status)
	}
	if !written {
		return nil, nil
	}
	cl, _, err := d.clearance(ctx, st.TenantID, st.CaseID, st.DeclarationID)
	if err != nil {
		return nil, err
	}
	if err = cl.AfterHandOver(submission, why, by, at, entered); err != nil {
		return nil, err
	}
	_, _, releases, _ := cl.Changed()
	if err = d.Clearances.SaveReleases(ctx, st.TenantID, st.ShipmentID, releases); err != nil {
		return nil, err
	}
	return cl.Pending(), nil
}

// filed reports whether a case was handed over or has receipts, read in the command's transaction.
func (d Deps) filed(ctx context.Context, tenant, caseID string) (bool, error) {
	if d.Clearances == nil || d.Declarations == nil {
		return false, nil
	}
	cl, _, err := d.clearance(ctx, tenant, caseID, "")
	if err != nil {
		return false, err
	}
	return cl.Filed(), nil
}

// saveClearance writes what a clearance changed: the receipts and checks, the declarations whose hand-overs were
// returned (their checks see the receipts), then the release evidence (its checks see them too).
func (d Deps) saveClearance(ctx context.Context, cl *cus.Clearance, revisions map[string]int64, receiptID string) (Receipt, []cus.Event, error) {
	c := cl.Case()
	receipts, checks, releases, decls := cl.Changed()
	if err := d.Clearances.SaveReceipts(ctx, c.TenantID, receipts, checks); err != nil {
		return Receipt{}, nil, err
	}
	for _, decl := range decls {
		if _, err := d.Declarations.Save(ctx, decl, revisions[decl.State().DeclarationID]); err != nil {
			return Receipt{}, nil, err
		}
	}
	if err := d.Clearances.SaveReleases(ctx, c.TenantID, c.ShipmentID, releases); err != nil {
		return Receipt{}, nil, err
	}
	r, _ := cl.Receipt(receiptID)
	return Receipt{CaseID: c.CaseID, ReceiptID: receiptID, Revision: r.Revision()}, cl.Pending(), nil
}

// declarationOfSubmission answers the declaration of a hand-over, "" when there is none (the domain then refuses the
// receipt as of no hand-over of the case).
func (d Deps) declarationOfSubmission(ctx context.Context, tenant, submission string) (string, error) {
	if submission == "" {
		return "", nil
	}
	var id string
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		id, err = d.Declarations.OfSubmission(txCtx, tenant, submission)
		return err
	})
	if errors.Is(err, ErrUnknownDeclaration) {
		return "", nil
	}
	return id, err
}

// RecordCustomsReceipt records a receipt of a case; a message recorded before is answered with its first receipt.
func (d Deps) RecordCustomsReceipt(ctx context.Context, cmd api.RecordCustomsReceipt) (Receipt, error) {
	if err := d.receiptsReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionRecordCustomsReceipt, cmd.CaseID, at)
	if err != nil {
		return Receipt{}, err
	}
	declID, err := d.declarationOfSubmission(ctx, cmd.TenantID, cmd.SubmissionID)
	if err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		cl, revisions, err := d.clearance(txCtx, cmd.TenantID, cmd.CaseID, declID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if prior, ok := cl.OfMessage(cus.ReceiptSource(cmd.Source), cmd.MessageID); ok {
			return Receipt{CaseID: cmd.CaseID, ReceiptID: prior.ReceiptID, Revision: prior.Revision()}, nil, nil
		}
		err = cl.Record(cus.CustomsReceipt{ReceiptID: cmd.ReceiptID, SubmissionID: cmd.SubmissionID, Kind: cus.ReceiptKind(cmd.Kind),
			Source: cus.ReceiptSource(cmd.Source), MessageID: cmd.MessageID, CustomsAt: cmd.CustomsAt, UnifiedNo: cmd.UnifiedNo,
			DeclarationNo: cmd.DeclarationNo, BillNo: cmd.BillNo, EvidenceRef: cmd.EvidenceRef, EvidenceSHA256: cmd.EvidenceSHA256, Reason: cmd.Reason,
			RecordedBy: cmd.ActorID}, at, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		return d.saveClearance(txCtx, cl, revisions, cmd.ReceiptID)
	})
}

// checkReceipt runs a check on a receipt at its expected revision.
func (d Deps) checkReceipt(ctx context.Context, cmd any, s Scope, commandID, action, id string, expected int64, at time.Time,
	apply func(cl *cus.Clearance, entered time.Time) error) (Receipt, error) {
	if err := d.receiptsReady(); err != nil {
		return Receipt{}, err
	}
	hash, stored, replayed, err := d.begin(ctx, s, commandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	entered, err := d.entered(ctx, s, action, id, at)
	if err != nil {
		return Receipt{}, err
	}
	var caseID, submission string
	err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		caseID, submission, err = d.Clearances.Of(txCtx, s.TenantID, id)
		return err
	})
	if err != nil {
		return Receipt{}, err
	}
	declID, err := d.declarationOfSubmission(ctx, s.TenantID, submission)
	if err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		cl, revisions, err := d.clearance(txCtx, s.TenantID, caseID, declID)
		if err != nil {
			return Receipt{}, nil, err
		}
		r, ok := cl.Receipt(id)
		if !ok {
			return Receipt{}, nil, fmt.Errorf("%w: %s", ErrUnknownReceipt, id)
		}
		if r.Revision() != expected {
			return Receipt{}, nil, fmt.Errorf("%w: receipt %s is at revision %d, not %d", ErrRevision, id, r.Revision(), expected)
		}
		if err = apply(cl, entered); err != nil {
			return Receipt{}, nil, err
		}
		return d.saveClearance(txCtx, cl, revisions, id)
	})
}

// VerifyCustomsReceipt verifies a receipt.
func (d Deps) VerifyCustomsReceipt(ctx context.Context, cmd api.VerifyCustomsReceipt) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.checkReceipt(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionVerifyCustomsReceipt, cmd.ReceiptID, cmd.ExpectedRevision, at,
		func(cl *cus.Clearance, entered time.Time) error {
			return cl.Verify(cmd.ReceiptID, cmd.ActorID, at, entered)
		})
}

// DisputeCustomsReceipt marks a receipt disputed.
func (d Deps) DisputeCustomsReceipt(ctx context.Context, cmd api.DisputeCustomsReceipt) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.checkReceipt(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionDisputeCustomsReceipt, cmd.ReceiptID, cmd.ExpectedRevision, at,
		func(cl *cus.Clearance, entered time.Time) error {
			return cl.Dispute(cmd.ReceiptID, cmd.Reason, cmd.ActorID, at, entered)
		})
}

// Clearance reads a case's clearance.
func (q Queries) Clearance(ctx context.Context, tenant, caseID string) (*cus.Clearance, error) {
	if q.Clearances == nil || q.Declarations == nil {
		return nil, ErrMissingDependency
	}
	var cl *cus.Clearance
	err := q.read(ctx, tenant, func(txCtx context.Context) error {
		c, _, err := q.Cases.Get(txCtx, tenant, caseID)
		if err != nil {
			return err
		}
		ids, err := q.Declarations.OfCase(txCtx, tenant, caseID)
		if err != nil {
			return err
		}
		var decls []*cus.Declaration
		for _, id := range ids {
			decl, _, err := q.Declarations.Get(txCtx, tenant, id)
			if err != nil {
				return err
			}
			decls = append(decls, decl)
		}
		receipts, err := q.Clearances.Receipts(txCtx, tenant, caseID)
		if err != nil {
			return err
		}
		releases, err := q.Clearances.Releases(txCtx, tenant, c.State().ShipmentID)
		if err != nil {
			return err
		}
		cl = cus.RestoreClearance(c.State(), decls, receipts, releases)
		return nil
	})
	return cl, err
}

// ReceiptCase answers a receipt's case.
func (q Queries) ReceiptCase(ctx context.Context, tenant, receiptID string) (string, error) {
	if q.Clearances == nil {
		return "", ErrMissingDependency
	}
	var caseID string
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		caseID, _, err = q.Clearances.Of(txCtx, tenant, receiptID)
		return err
	})
	return caseID, err
}

// Releases reads a shipment's release evidence.
func (q Queries) Releases(ctx context.Context, tenant, shipmentID string) ([]cus.ReleaseEvidence, error) {
	if q.Clearances == nil {
		return nil, ErrMissingDependency
	}
	var out []cus.ReleaseEvidence
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, err = q.Clearances.Releases(txCtx, tenant, shipmentID)
		return err
	})
	return out, err
}
