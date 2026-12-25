package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

func (d Deps) declarationsReady() error {
	if d.Declarations == nil || d.DeclSources == nil || d.Renderer == nil {
		return ErrMissingDependency
	}
	return nil
}

// facts reads, outside CUS's transaction (T3), what a declaration of the case takes from the others: ORG's names of the
// exporter and the broker, the shipment's house document, the Incoterms rule its orders agree on ("" when they do not).
func (d Deps) facts(ctx context.Context, tenant string, c cus.CaseState) (cus.Facts, error) {
	f := cus.Facts{ExporterCode: c.Exporter.Identifier, DeclaringUnitCode: c.BrokerCustomsCode}
	var err error
	if f.ExporterName, err = d.DeclSources.PartyName(ctx, tenant, c.Exporter.PartyID); err != nil {
		return cus.Facts{}, unknown(err, "party", c.Exporter.PartyID)
	}
	if c.BrokerPartyID != "" {
		if f.DeclaringUnitName, err = d.DeclSources.PartyName(ctx, tenant, c.BrokerPartyID); err != nil {
			return cus.Facts{}, unknown(err, "party", c.BrokerPartyID)
		}
	}
	h, err := d.DeclSources.HouseDocument(ctx, tenant, c.ShipmentID)
	switch {
	case errors.Is(err, api.ErrNotFound): // none yet: the DOC values stay empty until it is drafted
	case err != nil:
		return cus.Facts{}, err
	default:
		f.Mode, f.Conveyance, f.Voyage, f.BillNumber = h.Mode, h.Conveyance, h.Voyage, cus.BillNumber(h.Mode, h.MasterNumber, h.HouseNumber)
		f.PortOfLoading, f.PortOfDischarge, f.Packs, f.PackageType, f.GrossGrams = h.PortOfLoading, h.PortOfDischarge, h.Packs, h.PackageType, h.GrossGrams
		f.Consignee, f.ConsigneeAEO = h.Consignee, h.ConsigneeAEO
		f.Document = cus.DocRef{DocumentID: h.DocumentID, Version: h.Version, SHA256: h.SHA256}
	}
	rules := map[string]bool{}
	for _, o := range c.OrderIDs {
		rule, err := d.DeclSources.Incoterms(ctx, tenant, o)
		if err != nil {
			return cus.Facts{}, unknown(err, "order", o)
		}
		rules[rule] = true
	}
	if len(rules) == 1 {
		for r := range rules {
			f.Incoterms = r
		}
	}
	return f, nil
}

func input(data api.DeclarationData) cus.Input {
	in := cus.Input{CustomsOfExit: data.CustomsOfExit, TradeMode: data.TradeMode, TradeCountry: data.TradeCountry, DestinationCountry: data.DestinationCountry,
		NetKg: data.NetKg, Currency: data.Currency, TotalAmount: data.TotalAmount, Freight: data.Freight, Insurance: data.Insurance, Marks: data.Marks,
		ProductionUnitCode: data.ProductionUnitCode, ProductionUnitName: data.ProductionUnitName, OverseasConsignee: data.OverseasConsignee,
		OverseasConsigneeAEO: data.OverseasConsigneeAEO, TransactionMode: data.TransactionMode, PackageType: data.PackageType}
	for _, l := range data.Lines {
		in.Lines = append(in.Lines, cus.Line{HSCode: l.HSCode, Name: l.Name, Elements: l.Elements, Quantity: l.Quantity, Unit: l.Unit,
			LegalQuantity: l.LegalQuantity, LegalUnit: l.LegalUnit, Packs: l.Packs, GrossKg: l.GrossKg, NetKg: l.NetKg, UnitPrice: l.UnitPrice,
			Total: l.Total, Currency: l.Currency, Origin: l.Origin, Destination: l.Destination, SourceOfGoods: l.SourceOfGoods})
	}
	return in
}

// caseOf reads a case in a transaction of its own.
func (d Deps) caseOf(ctx context.Context, tenant, id string) (cus.CaseState, error) {
	var st cus.CaseState
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		c, _, err := d.Cases.Get(txCtx, tenant, id)
		if err == nil {
			st = c.State()
		}
		return err
	})
	return st, err
}

// declarationOf reads a declaration and its case in a transaction of their own.
func (d Deps) declarationOf(ctx context.Context, tenant, id string) (cus.DeclarationState, cus.CaseState, error) {
	var ds cus.DeclarationState
	var cs cus.CaseState
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		decl, _, err := d.Declarations.Get(txCtx, tenant, id)
		if err != nil {
			return err
		}
		ds = decl.State()
		c, _, err := d.Cases.Get(txCtx, tenant, ds.CaseID)
		if err == nil {
			cs = c.State()
		}
		return err
	})
	return ds, cs, err
}

func declarationReceipt(decl *cus.Declaration, revision int64, submission string) Receipt {
	st := decl.State()
	r := Receipt{DeclarationID: st.DeclarationID, Version: decl.Latest().No, SubmissionID: submission, Revision: revision}
	for _, sub := range st.Submissions {
		if sub.SubmissionID == submission && sub.Status == cus.SubmissionBlocked {
			r.Blocked = true
		}
	}
	return r
}

// DraftExportDeclaration starts a declaration of a case in progress.
func (d Deps) DraftExportDeclaration(ctx context.Context, cmd api.DraftExportDeclaration) (Receipt, error) {
	s := Scope{TenantID: cmd.TenantID, ActorID: cmd.ActorID}
	if err := d.declarationsReady(); err != nil {
		return Receipt{}, err
	}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	entered, err := d.entered(ctx, s, api.ActionDraftExportDeclaration, cmd.CaseID, cmd.OccurredAt)
	if err != nil {
		return Receipt{}, err
	}
	cs, err := d.caseOf(ctx, cmd.TenantID, cmd.CaseID)
	if err != nil {
		return Receipt{}, err
	}
	f, err := d.facts(ctx, cmd.TenantID, cs)
	if err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		c, _, err := d.Cases.Lock(txCtx, cmd.TenantID, cmd.CaseID)
		if err != nil {
			return Receipt{}, nil, err
		}
		decl, err := cus.DraftDeclaration(c, cmd.DeclarationID, cus.Compose(f, input(cmd.Data)), cmd.ActorID, cmd.OccurredAt.UTC(), entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		if err = d.Declarations.Insert(txCtx, decl); err != nil {
			return Receipt{}, nil, err
		}
		return declarationReceipt(decl, 1, ""), decl.Pending(), nil
	})
}

// changeDeclaration runs a command on a declaration at its expected revision, with the facts read before; inCase
// requires its case in progress, read in the command's transaction; then, when given, runs once the declaration is
// written (V2.150: the release evidence follows a hand-over sent or failed).
func (d Deps) changeDeclaration(ctx context.Context, cmd any, s Scope, commandID, action, id string, expected int64, at time.Time, withFacts, inCase bool,
	apply func(txCtx context.Context, decl *cus.Declaration, f cus.Facts, entered time.Time) (string, error),
	then func(txCtx context.Context, decl *cus.Declaration, submission string, entered time.Time) ([]cus.Event, error)) (Receipt, error) {
	if err := d.declarationsReady(); err != nil {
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
	if err = d.evidenceStored(ctx, s.TenantID, cmd); err != nil {
		return Receipt{}, err
	}
	var f cus.Facts
	if withFacts {
		_, cs, err := d.declarationOf(ctx, s.TenantID, id)
		if err != nil {
			return Receipt{}, err
		}
		if f, err = d.facts(ctx, s.TenantID, cs); err != nil {
			return Receipt{}, err
		}
	}
	return d.commit(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		decl, revision, err := d.Declarations.Lock(txCtx, s.TenantID, id)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != expected {
			return Receipt{}, nil, fmt.Errorf("%w: declaration %s is at revision %d, not %d", ErrRevision, id, revision, expected)
		}
		if inCase {
			c, _, err := d.Cases.Get(txCtx, s.TenantID, decl.State().CaseID)
			if err != nil {
				return Receipt{}, nil, err
			}
			if err = decl.InCase(c); err != nil {
				return Receipt{}, nil, err
			}
		}
		submission, err := apply(txCtx, decl, f, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		next, err := d.Declarations.Save(txCtx, decl, revision)
		if err != nil {
			return Receipt{}, nil, err
		}
		events := decl.Pending()
		if then != nil {
			more, err := then(txCtx, decl, submission, entered)
			if err != nil {
				return Receipt{}, nil, err
			}
			events = append(events, more...)
		}
		return declarationReceipt(decl, next, submission), events, nil
	})
}

// SaveDeclarationDraft saves the draft, or starts the next version, with the facts read again.
func (d Deps) SaveDeclarationDraft(ctx context.Context, cmd api.SaveDeclarationDraft) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeDeclaration(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionSaveDeclarationDraft, cmd.DeclarationID,
		cmd.ExpectedRevision, at, true, true, func(_ context.Context, decl *cus.Declaration, f cus.Facts, entered time.Time) (string, error) {
			return "", decl.SaveDraft(cus.Compose(f, input(cmd.Data)), cmd.Reason, cmd.ActorID, at, entered)
		}, nil)
}

// PrepareDeclarationVersion freezes the draft, if the facts read now compose the same content and it is complete.
func (d Deps) PrepareDeclarationVersion(ctx context.Context, cmd api.PrepareDeclarationVersion) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeDeclaration(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionPrepareDeclarationVersion, cmd.DeclarationID,
		cmd.ExpectedRevision, at, true, true, func(_ context.Context, decl *cus.Declaration, f cus.Facts, entered time.Time) (string, error) {
			changes, problems, err := decl.Prepare(cus.Compose(f, cus.InputOf(decl.Latest().Content)), cmd.ActorID, at, entered)
			switch {
			case len(changes) > 0:
				var list []string
				for _, c := range changes {
					list = append(list, fmt.Sprintf("%s: %q -> %q", c.Field, c.From, c.To))
				}
				return "", fmt.Errorf("%w: %s", err, strings.Join(list, "; "))
			case len(problems) > 0:
				return "", fmt.Errorf("%w: %s", err, strings.Join(problems, "; "))
			}
			return "", err
		}, nil)
}

// HandOverDeclaration records the latest version handed over to the case's broker, checked against the capability as a
// case is (re-checked at every hand-over), with the digest of the PDF rendered from the version the transaction holds;
// refused and recorded BLOCKED when the capability does not allow the broker then.
func (d Deps) HandOverDeclaration(ctx context.Context, cmd api.HandOverDeclaration) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	s := Scope{cmd.TenantID, cmd.ActorID}
	if err := d.declarationsReady(); err != nil {
		return Receipt{}, err
	}
	// authorized before anything is read: no screening's status to whom may not hand it over (the review of V2.156, M1)
	if err := d.authorize(ctx, s, api.ActionHandOverDeclaration, cmd.DeclarationID); err != nil {
		return Receipt{}, err
	}
	// the screening gate (V2.156, 二十三 3), when enabled: the shipment's orders, before the hand-over's transaction; a
	// replay answers what it recorded (a hand-over recorded blocked as its refusal)
	on, err := d.gateEnabled(ctx, s.TenantID)
	if err != nil {
		return Receipt{}, err
	}
	if on {
		if _, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd); err != nil {
			return Receipt{}, err
		} else if replayed {
			return blocked(stored)
		}
	}
	_, cs, err := d.declarationOf(ctx, s.TenantID, cmd.DeclarationID)
	if err != nil {
		return Receipt{}, err
	}
	if on && cs.ShipmentID != "" {
		sh, err := d.Sources.Shipment(ctx, s.TenantID, cs.ShipmentID)
		if err != nil {
			return Receipt{}, err
		}
		if err = d.gate(ctx, s.TenantID, cs.ShipmentID, sh.OrderIDs, "declaration "+cmd.DeclarationID+" is not handed over", at); err != nil {
			return Receipt{}, err
		}
	}
	r, err := d.changeDeclaration(ctx, cmd, s, cmd.CommandID, api.ActionHandOverDeclaration, cmd.DeclarationID, cmd.ExpectedRevision, at, false, true,
		func(txCtx context.Context, decl *cus.Declaration, _ cus.Facts, entered time.Time) (string, error) {
			c, _, err := d.Cases.Lock(txCtx, cmd.TenantID, decl.State().CaseID) // the case before the capability (V2.150)
			if err != nil {
				return "", err
			}
			cs := c.State()
			checked, err := d.Capabilities.Lock(txCtx, cmd.TenantID, cs.LegalEntityID, cus.ExportDeclaration, true)
			if err != nil {
				return "", err
			}
			then, found, err := d.Capabilities.At(txCtx, cmd.TenantID, cs.LegalEntityID, cus.ExportDeclaration, cus.Then(at, checked))
			if err != nil {
				return "", err
			}
			current, foundNow, err := d.Capabilities.Latest(txCtx, cmd.TenantID, cs.LegalEntityID, cus.ExportDeclaration)
			if err != nil {
				return "", err
			}
			b, refused := cus.BrokerInForce(lastOf(then, found), lastOf(current, foundNow), cs.LegalEntityID, cs.BrokerPartyID, at, checked)
			if refused != nil {
				return cmd.SubmissionID, decl.Block(cmd.SubmissionID, cs.BrokerPartyID, refused.Error(), cmd.ActorID, at, entered)
			}
			pdf, _, err := d.Renderer.Render(decl.State(), decl.Latest().No)
			if err != nil {
				return "", err
			}
			sum := sha256.Sum256(pdf)
			return cmd.SubmissionID, decl.HandOver(cmd.SubmissionID, b, then.Version, hex.EncodeToString(sum[:]), cmd.ActorID, at, entered)
		}, func(txCtx context.Context, decl *cus.Declaration, submission string, entered time.Time) ([]cus.Event, error) {
			return d.followHandOver(txCtx, decl, submission, cus.SubmissionSent, fmt.Sprintf("declaration %s handed over (hand-over %s): customs' answer awaited",
				decl.State().DeclarationID, submission), cmd.ActorID, at, entered)
		})
	if err != nil {
		return Receipt{}, err
	}
	return blocked(r)
}

// blocked answers a hand-over recorded BLOCKED as the refusal it is, after it committed.
func blocked(r Receipt) (Receipt, error) {
	if r.Blocked {
		return r, fmt.Errorf("%w: hand-over %s of declaration %s", ErrFilingBlocked, r.SubmissionID, r.DeclarationID)
	}
	return r, nil
}

// RecordHandOverOutcome records what became of a hand-over.
func (d Deps) RecordHandOverOutcome(ctx context.Context, cmd api.RecordHandOverOutcome) (Receipt, error) {
	if err := d.declarationsReady(); err != nil {
		return Receipt{}, err
	}
	var id string
	if err := d.check(ctx, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID); err != nil {
		return Receipt{}, err
	}
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		id, err = d.Declarations.OfSubmission(txCtx, cmd.TenantID, cmd.SubmissionID)
		return err
	})
	if err != nil {
		return Receipt{}, err
	}
	at := cmd.OccurredAt.UTC()
	return d.changeDeclaration(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionRecordHandOverOutcome, id, cmd.ExpectedRevision, at,
		false, false, func(txCtx context.Context, decl *cus.Declaration, _ cus.Facts, entered time.Time) (string, error) {
			if o := cus.Outcome(cmd.Outcome); (o == cus.OutcomeFailed || o == cus.OutcomeNotReceived) && d.Clearances != nil {
				receipts, err := d.Clearances.Receipts(txCtx, cmd.TenantID, decl.State().CaseID)
				if err != nil {
					return "", err
				}
				for _, r := range receipts {
					if r.SubmissionID == cmd.SubmissionID { // customs answered it (the review of V2.150, 1)
						return "", cus.ErrAnswered
					}
				}
			}
			return cmd.SubmissionID, decl.RecordOutcome(cmd.SubmissionID, cus.Outcome(cmd.Outcome), cmd.EvidenceRef, cmd.EvidenceSHA256, cmd.Reason,
				cmd.ActorID, at, entered)
		}, func(txCtx context.Context, decl *cus.Declaration, submission string, entered time.Time) ([]cus.Event, error) {
			return d.followHandOver(txCtx, decl, submission, cus.SubmissionFailed, fmt.Sprintf("hand-over %s failed", submission), cmd.ActorID, at, entered)
		})
}

// Declaration reads a declaration.
func (q Queries) Declaration(ctx context.Context, tenant, id string) (*cus.Declaration, int64, error) {
	if q.Declarations == nil {
		return nil, 0, ErrMissingDependency
	}
	var decl *cus.Declaration
	var revision int64
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		decl, revision, err = q.Declarations.Get(txCtx, tenant, id)
		return err
	})
	return decl, revision, err
}

// DeclarationsOfCase reads a case's declarations.
func (q Queries) DeclarationsOfCase(ctx context.Context, tenant, caseID string) ([]*cus.Declaration, []int64, error) {
	if q.Declarations == nil {
		return nil, nil, ErrMissingDependency
	}
	var out []*cus.Declaration
	var revisions []int64
	err := q.read(ctx, tenant, func(txCtx context.Context) error {
		ids, err := q.Declarations.OfCase(txCtx, tenant, caseID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			decl, revision, err := q.Declarations.Get(txCtx, tenant, id)
			if err != nil {
				return err
			}
			out, revisions = append(out, decl), append(revisions, revision)
		}
		return nil
	})
	return out, revisions, err
}
