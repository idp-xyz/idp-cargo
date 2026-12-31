package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	doc "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
)

// Source says what a version is built from: the kind, the movement whose AirDocFacts it freezes, the shipment of a
// HAWB or the destination agent of a MAWB, and what the person drafting entered.
type Source struct {
	Kind         doc.Kind
	MovementID   string
	ShipmentID   string
	AgentPartyID string
	Entered      doc.Entered
}

// build reads AIR's latest facts, the issuing legal entity and the parties (COM's for a HAWB, ORG's agent for a
// MAWB) before DOC's transaction (T3), and builds a version's content from them.
func (d Deps) build(ctx context.Context, s Scope, id doc.DocumentID, src Source, at time.Time) (doc.Content, error) {
	if d.Facts == nil || d.Parties == nil || d.Directory == nil {
		return doc.Content{}, ErrMissingDependency
	}
	if src.Kind.SeaHouse() {
		return d.buildHouseBill(ctx, s, id, src)
	}
	facts, err := d.Facts.Latest(ctx, s.TenantID, src.MovementID)
	if err != nil {
		return doc.Content{}, err
	}
	issuer, err := d.Directory.Issuer(ctx, s.TenantID, facts.LegalEntityID)
	if err != nil {
		return doc.Content{}, err
	}
	switch src.Kind {
	case doc.KindHAWB:
		var orderIDs []string
		for _, h := range facts.Houses {
			if h.ShipmentID != src.ShipmentID {
				continue
			}
			for _, p := range h.Parts {
				if !slices.Contains(orderIDs, p.OrderID) {
					orderIDs = append(orderIDs, p.OrderID)
				}
			}
		}
		if len(orderIDs) == 0 {
			return doc.Content{}, fmt.Errorf("%w: %s", doc.ErrMasterMismatch, src.ShipmentID)
		}
		var orders []doc.OrderParties
		for _, o := range orderIDs {
			parties, err := d.Parties.Order(ctx, s.TenantID, s.ActorID, o)
			if err != nil {
				return doc.Content{}, err
			}
			orders = append(orders, parties)
		}
		return doc.HouseContent(id, src.ShipmentID, facts, issuer, orders, src.Entered)
	case doc.KindMAWB:
		agent, err := d.Directory.Agent(ctx, s.TenantID, src.AgentPartyID, facts.LegalEntityID, at)
		if err != nil {
			return doc.Content{}, err
		}
		return doc.MasterContent(id, facts, issuer, agent, src.Entered)
	}
	return doc.Content{}, fmt.Errorf("%w: kind %q", ErrInvalidCommand, src.Kind)
}

func (d Deps) buildHouseBill(ctx context.Context, s Scope, id doc.DocumentID, src Source) (doc.Content, error) {
	if d.Ocean == nil || d.Parties == nil || d.Directory == nil {
		return doc.Content{}, ErrMissingDependency
	}
	ocean, err := d.Ocean.Latest(ctx, s.TenantID, src.MovementID)
	if err != nil {
		return doc.Content{}, err
	}
	issuer, err := d.Directory.Issuer(ctx, s.TenantID, ocean.LegalEntityID)
	if err != nil {
		return doc.Content{}, err
	}
	var orderIDs []string
	for _, h := range ocean.Houses {
		if h.ShipmentID == src.ShipmentID {
			orderIDs = append(orderIDs, h.OrderIDs...)
		}
	}
	if len(orderIDs) == 0 {
		return doc.Content{}, fmt.Errorf("%w: %s is not in SEA's latest facts of %s; refresh the draft (or open the amendment) with the movement that carries it",
			doc.ErrMasterMismatch, src.ShipmentID, src.MovementID)
	}
	var orders []doc.OrderParties
	for _, o := range orderIDs {
		parties, err := d.Parties.Order(ctx, s.TenantID, s.ActorID, o)
		if err != nil {
			return doc.Content{}, err
		}
		orders = append(orders, parties)
	}
	return doc.OceanHouseContent(src.Kind, id, src.ShipmentID, ocean, issuer, orders, src.Entered)
}

// Draft drafts a document.
func (d Deps) Draft(ctx context.Context, c Command, src Source) (Receipt, error) {
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	content, err := d.build(ctx, c.Scope, doc.DocumentID(c.Subject), src, c.OccurredAt)
	if err != nil {
		return Receipt{}, err
	}
	return d.write(ctx, c, hash, "TransportDocument", func(txCtx context.Context) (Receipt, aggregate, error) {
		m, err := doc.DraftDocument(c.Scope.TenantID, doc.DocumentID(c.Subject), content, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		st := m.State()
		subject, found, err := d.Documents.IssuedFor(txCtx, st.TenantID, st.LegalEntityID, st.Kind, st.Number)
		if err != nil {
			return Receipt{}, nil, err
		}
		if found && subject != st.Subject() {
			return Receipt{}, nil, fmt.Errorf("%w: %s %s was issued for %s", doc.ErrNumberIssued, st.Kind, st.Number, subject)
		}
		m.Stamp(entered)
		revision, err := d.Documents.Insert(txCtx, m)
		return Receipt{SubjectID: c.Subject, NewRevision: revision, Version: 1}, m, err
	})
}

// change runs a command on a stored document at the expected revision: read asks other contexts first, outside
// DOC's transaction, with the document as it stood; apply changes it in the transaction.
func (d Deps) change(ctx context.Context, c Command, read func(context.Context, *doc.Document) error,
	apply func(context.Context, *doc.Document) error) (Receipt, error) {
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	if read != nil {
		var current *doc.Document
		if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
			var revision int64
			current, revision, err = d.Documents.Read(txCtx, c.Scope.TenantID, doc.DocumentID(c.Subject))
			if err == nil && revision != c.ExpectedRevision {
				return doc.ErrConflict
			}
			return err
		}); err != nil {
			return Receipt{}, err
		}
		if err = read(ctx, current); err != nil {
			return Receipt{}, err
		}
	}
	return d.write(ctx, c, hash, "TransportDocument", func(txCtx context.Context) (Receipt, aggregate, error) {
		m, revision, err := d.Documents.Load(txCtx, c.Scope.TenantID, doc.DocumentID(c.Subject))
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, doc.ErrConflict
		}
		if err = apply(txCtx, m); err != nil {
			return Receipt{}, nil, err
		}
		m.Stamp(entered)
		if revision, err = d.Documents.Save(txCtx, m, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{SubjectID: c.Subject, NewRevision: revision, Version: m.Latest().No}, m, nil
	})
}

// sourceOf is what the latest version was built from, with the entered fields, agent and, for a HAWB whose
// shipment AIR now associates with another movement, the movement a command changes. The release and the number of
// originals are the latest version's; a release a command names replaces both (EXPRESS with none, ORIGINALS with its
// count), and a number alone replaces only the count.
// sourceOf answers what a version is rebuilt from: the latest version's entries, or for an amendment the valid issued
// version's (V2.186's review, M2: after an abandoned amendment the latest version is the discarded draft, whose entries
// a new amendment must not bring back); an entry given replaces it.
func sourceOf(m *doc.Document, amendment bool, payment, handling, agent, movement, release string, originals int) Source {
	st, latest := m.State(), m.Latest().Doc
	if current, ok := m.Current(); ok && amendment {
		latest = current.Doc
	}
	src := Source{Kind: st.Kind, MovementID: st.MovementID, ShipmentID: st.ShipmentID, AgentPartyID: latest.Consignee.PartyID,
		Entered: doc.Entered{PaymentIndicator: latest.PaymentIndicator, HandlingInformation: latest.HandlingInformation,
			Release: latest.ReleaseType, Originals: latest.OriginalCount}}
	if payment != "" {
		src.Entered.PaymentIndicator = payment
	}
	if handling != "" {
		src.Entered.HandlingInformation = handling
	}
	if agent != "" && st.Kind == doc.KindMAWB {
		src.AgentPartyID = agent
	}
	if movement != "" {
		src.MovementID = movement
	}
	if release != "" {
		src.Entered.Release, src.Entered.Originals = release, originals
	} else if originals != 0 {
		src.Entered.Originals = originals
	}
	return src
}

// sameContent reports whether the content rebuilt from the latest facts and the current parties is the latest version's
// apart from the facts' version; a content that cannot be built is not the same.
func (d Deps) sameContent(ctx context.Context, c Command, m *doc.Document) (bool, error) {
	content, err := d.build(ctx, c.Scope, m.ID(), sourceOf(m, false, "", "", "", "", "", 0), c.OccurredAt)
	if errors.Is(err, doc.ErrMasterMismatch) || errors.Is(err, doc.ErrSourceNotFinal) || errors.Is(err, doc.ErrPartiesDiverge) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return doc.SameApartFromSourceVersion(content, m.Latest().Doc), nil
}

// Revise is a refresh of a draft or the opening of an amendment: the next version from the current sources.
type Revise struct {
	Reason       string
	Payment      string
	Handling     string
	AgentPartyID string
	MovementID   string
	Release      string
	Originals    int
	Amendment    bool
	// OnlyIfChanged writes no version when the content is the same apart from the facts' version (V2.158's review, M2):
	// doc.ErrNothingToRefresh
	OnlyIfChanged bool
}

func (d Deps) Revise(ctx context.Context, c Command, r Revise) (Receipt, error) {
	var content doc.Content
	return d.change(ctx, c, func(ctx context.Context, m *doc.Document) (err error) {
		src := sourceOf(m, r.Amendment, r.Payment, r.Handling, r.AgentPartyID, r.MovementID, r.Release, r.Originals)
		content, err = d.build(ctx, c.Scope, m.ID(), src, c.OccurredAt)
		// the movement's facts no longer hold the house, or it is open: also when its only container rolled away, and then
		// nobody finalizes it again (V2.202)
		if !errors.Is(err, doc.ErrMasterMismatch) && !errors.Is(err, doc.ErrSourceNotFinal) || r.MovementID != "" || !src.Kind.SeaHouse() {
			return err
		}
		moved, ok, ferr := d.rolledTo(ctx, c.Scope.TenantID, m.State())
		if ferr != nil {
			return ferr
		}
		if !ok {
			return err
		}
		src.MovementID = moved
		content, err = d.build(ctx, c.Scope, m.ID(), src, c.OccurredAt)
		return err
	}, func(_ context.Context, m *doc.Document) error {
		if r.Amendment {
			return m.OpenAmendment(content, r.Reason, c.Scope.ActorID, c.OccurredAt)
		}
		if r.OnlyIfChanged && doc.SameApartFromSourceVersion(content, m.Latest().Doc) {
			return doc.ErrNothingToRefresh
		}
		return m.Refresh(content, r.Reason, c.Scope.ActorID, c.OccurredAt)
	})
}

// rolledTo is the movement a sea house bill follows when its container was rolled (V2.105; the owner's decision of
// 2026-11-26: a bill not issued moves to the new voyage by itself): SEA associates the same number with the same
// shipment in another movement of the same consolidation. A house transferred to another consolidation is not followed:
// the command has to name the movement then, which the refusal says.
func (d Deps) rolledTo(ctx context.Context, tenant doc.TenantID, st doc.DocumentState) (string, bool, error) {
	movement, shipment, found, err := d.Ocean.Carrying(ctx, tenant, st.LegalEntityID, st.Number)
	if err != nil || !found || shipment != st.ShipmentID || movement == st.MovementID {
		return "", false, err
	}
	facts, err := d.Ocean.Latest(ctx, tenant, movement)
	if errors.Is(err, ErrUnknownSource) {
		return "", false, fmt.Errorf("%w: house bill %s sails in %s now, not in %s (its container was rolled there, or the house was transferred); refresh or amend the bill once SEA finalizes %s's facts, "+
			"naming %s when it is of another consolidation", doc.ErrSourceNotFinal, st.Number, movement, st.MovementID, movement, movement)
	}
	if err != nil {
		return "", false, err
	}
	if facts.ConsolidationID != st.ConsolidationID {
		return "", false, fmt.Errorf("%w: house bill %s of %s sails in %s of consolidation %s now, not in %s of %s: refresh the draft (or open the amendment) naming %s",
			doc.ErrMasterMismatch, st.Number, st.ShipmentID, movement, facts.ConsolidationID, st.MovementID, st.ConsolidationID, movement)
	}
	return movement, true, nil
}

// Approve approves the draft; an actor approving a draft they wrote must also be allowed ApproveOwnTransportDocument.
func (d Deps) Approve(ctx context.Context, c Command) (Receipt, error) {
	return d.change(ctx, c, func(ctx context.Context, m *doc.Document) error {
		if m.SelfApproval(c.Scope.ActorID) {
			return d.authorize(ctx, c.Scope, ActionApproveOwn, c.Subject)
		}
		return nil
	}, func(_ context.Context, m *doc.Document) error {
		return m.Approve(c.Scope.ActorID, c.OccurredAt)
	})
}

// orders reads COM's parties of every order of a version.
func (d Deps) orders(ctx context.Context, s Scope, v doc.Version) ([]doc.OrderParties, error) {
	var out []doc.OrderParties
	for _, ref := range v.Doc.Orders {
		o, err := d.Parties.Order(ctx, s.TenantID, s.ActorID, ref.OrderID)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// Issue issues the approved version, or the amendment's approved draft: it reads AIR's latest facts, ORG's issuing
// legal entity and, for a HAWB, COM's parties and FIN's credit decision first (T3); an override of a missing
// decision needs OverrideCreditCheck. The issuance authority in force is looked up in the transaction.
func (d Deps) Issue(ctx context.Context, c Command, overrideReason string, amendment bool) (Receipt, error) {
	if d.Facts == nil || d.Parties == nil || d.Credit == nil || d.Directory == nil {
		return Receipt{}, ErrMissingDependency
	}
	var gate doc.IssueGate
	return d.change(ctx, c, func(ctx context.Context, m *doc.Document) (err error) {
		latest := m.Latest()
		if m.State().Kind.SeaHouse() {
			if d.Ocean == nil {
				return ErrMissingDependency
			}
			if gate.Ocean, err = d.Ocean.Latest(ctx, c.Scope.TenantID, latest.Doc.Source.MovementID); err != nil {
				return err
			}
		} else if gate.Facts, err = d.Facts.Latest(ctx, c.Scope.TenantID, latest.Doc.Source.MovementID); err != nil {
			return err
		}
		// a version built on an older version of the facts is issued as approved when the latest give the same content
		// (V2.158's review, M2)
		factsVersion := gate.Facts.Version
		if m.State().Kind.SeaHouse() {
			factsVersion = gate.Ocean.Version
		}
		if factsVersion != latest.Doc.Source.Version {
			if gate.SameContent, err = d.sameContent(ctx, c, m); err != nil {
				return err
			}
		}
		issuer, err := d.Directory.Issuer(ctx, c.Scope.TenantID, m.State().LegalEntityID)
		if err != nil {
			return err
		}
		gate.IssuerVerified = issuer.Verified
		if !m.State().Kind.House() {
			return nil
		}
		if gate.Orders, err = d.orders(ctx, c.Scope, latest); err != nil {
			return err
		}
		// CUS's screening gate (V2.156, the thirty-sixth decision 2): a house document is not issued while a party of its
		// orders is held
		if err = d.screenedVersion(ctx, c.Scope.TenantID, latest, c.OccurredAt, "the house document is not issued"); err != nil {
			return err
		}
		var debtors []string
		for _, o := range gate.Orders {
			if o.Customer != "" && !slices.Contains(debtors, o.Customer) {
				debtors = append(debtors, o.Customer)
			}
		}
		if gate.Credit, err = d.Credit.Decision(ctx, c.Scope.TenantID, m.State().LegalEntityID, debtors); err != nil {
			return err
		}
		if gate.Credit.Status != "OK" && gate.Credit.Status != "HOLD" && overrideReason != "" { // a hold is never overridden
			gate.OverrideReason = overrideReason
			return d.authorize(ctx, c.Scope, ActionOverrideCredit, c.Subject)
		}
		return nil
	}, func(txCtx context.Context, m *doc.Document) error {
		st, latest := m.State(), m.Latest().Doc
		airline := ""
		if st.Kind == doc.KindMAWB {
			airline = latest.Airline.PartyID
		}
		a, found, err := d.Authorities.InForce(txCtx, st.TenantID, st.LegalEntityID, st.Kind, latest.IssuePlace.Code, airline, c.OccurredAt)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: %s %s at %s", doc.ErrIssuanceBlocked, st.LegalEntityID, st.Kind, latest.IssuePlace.Code)
		}
		gate.AuthorityID, gate.AuthorityVersion = a.AuthorityID, a.Version
		if amendment {
			return m.IssueAmendment(gate, c.Scope.ActorID, c.OccurredAt)
		}
		return m.Issue(gate, c.Scope.ActorID, c.OccurredAt)
	})
}

// Abandon discards an amendment's draft; a HAWB's order parties are read first (T3) to check the lock is held again.
func (d Deps) Abandon(ctx context.Context, c Command, reason string) (Receipt, error) {
	var orders []doc.OrderParties
	return d.change(ctx, c, func(ctx context.Context, m *doc.Document) (err error) {
		if current, ok := m.Current(); ok && m.State().Kind.House() {
			orders, err = d.orders(ctx, c.Scope, current)
		}
		return err
	}, func(_ context.Context, m *doc.Document) error {
		return m.AbandonAmendment(orders, reason, c.Scope.ActorID, c.OccurredAt)
	})
}

// ReturnOriginal records one original of the current version returned to the issuer.
func (d Deps) ReturnOriginal(ctx context.Context, c Command, serial int, evidence string) (Receipt, error) {
	return d.change(ctx, c, nil, func(_ context.Context, m *doc.Document) error {
		return m.ReturnOriginal(serial, evidence, c.Scope.ActorID, c.OccurredAt)
	})
}

// SurrenderOriginals records every original of the current version surrendered at origin.
func (d Deps) SurrenderOriginals(ctx context.Context, c Command, evidence string) (Receipt, error) {
	return d.change(ctx, c, nil, func(_ context.Context, m *doc.Document) error {
		return m.SurrenderOriginals(evidence, c.Scope.ActorID, c.OccurredAt)
	})
}

// Cancel cancels a document.
func (d Deps) Cancel(ctx context.Context, c Command, reason string) (Receipt, error) {
	return d.change(ctx, c, nil, func(_ context.Context, m *doc.Document) error {
		return m.Cancel(reason, c.Scope.ActorID, c.OccurredAt)
	})
}

// RecordAuthority records an issuance authority.
func (d Deps) RecordAuthority(ctx context.Context, c Command, a doc.IssuanceAuthority) (Receipt, error) {
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.write(ctx, c, hash, "IssuanceAuthority", func(txCtx context.Context) (Receipt, aggregate, error) {
		a.TenantID, a.AuthorityID = c.Scope.TenantID, c.Subject
		recorded, err := doc.RecordIssuanceAuthority(a, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		recorded.Stamp(entered)
		revision, err := d.Authorities.Insert(txCtx, recorded)
		return Receipt{SubjectID: c.Subject, NewRevision: revision, Version: 1}, recorded, err
	})
}

// WithdrawAuthority withdraws an issuance authority.
func (d Deps) WithdrawAuthority(ctx context.Context, c Command, reason string) (Receipt, error) {
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.write(ctx, c, hash, "IssuanceAuthority", func(txCtx context.Context) (Receipt, aggregate, error) {
		a, revision, err := d.Authorities.Load(txCtx, c.Scope.TenantID, c.Subject)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, doc.ErrConflict
		}
		if err = a.Withdraw(reason, c.Scope.ActorID, c.OccurredAt); err != nil {
			return Receipt{}, nil, err
		}
		a.Stamp(entered)
		if revision, err = d.Authorities.Save(txCtx, a, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{SubjectID: c.Subject, NewRevision: revision, Version: int(a.Version)}, a, nil
	})
}

// Reads answers DOC's queries without locks, each in one snapshot.
type Reads struct {
	Tx          TxRunner
	Documents   DocumentStore
	Authorities AuthorityStore
	Ocean       Ocean
	// Same compares a bill's content with the one the latest facts give (V2.158's review, N1); nil: never the same
	Same func(ctx context.Context, tenant doc.TenantID, m *doc.Document) (bool, error)
}

// pendingItems answers a bill's pending items against the facts, its content compared when it reads older ones.
func (r Reads) pendingItems(ctx context.Context, tenant doc.TenantID, m *doc.Document, facts doc.OceanFacts) ([]doc.PendingItem, error) {
	if m.AskWhereItSails(facts) {
		st := m.State()
		movement, shipment, found, err := r.Ocean.Carrying(ctx, tenant, st.LegalEntityID, st.Number)
		if err != nil {
			return nil, err
		}
		if found && shipment == st.ShipmentID && movement != facts.MovementID {
			return m.SailsElsewhere(facts, movement), nil
		}
	}
	same := false
	if r.Same != nil && m.SupersededInProgress(facts) {
		// a content that cannot be rebuilt now (COM or ORG not answering) is not the same: the bill stays superseded, and
		// the list of the movement's other bills is answered (the second recheck, R1)
		same, _ = r.Same(ctx, tenant, m)
	}
	return m.PendingItems(facts, same), nil
}

// SameContent reports whether the content rebuilt from the latest facts and the current parties is a document's latest
// version apart from the facts' version (V2.158's review, N1): the pending items' reading of what Issue compares.
func (d Deps) SameContent(ctx context.Context, tenant doc.TenantID, m *doc.Document) (bool, error) {
	return d.sameContent(ctx, Command{Scope: Scope{TenantID: tenant}, OccurredAt: time.Now().UTC()}, m)
}

// PendingOfDocument lists the pending items of a sea house bill: the document is read in one snapshot and SEA's latest
// facts of its movement after it, outside any transaction. A document that has none by definition answers none.
func (r Reads) PendingOfDocument(ctx context.Context, tenant doc.TenantID, id doc.DocumentID) ([]doc.PendingItem, error) {
	if r.Ocean == nil {
		return nil, ErrMissingDependency
	}
	m, _, err := r.Document(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	movement, ok := m.PendingMovement()
	if !ok {
		return nil, nil
	}
	facts, err := r.Ocean.Latest(ctx, tenant, movement)
	if err != nil {
		return nil, err
	}
	return r.pendingItems(ctx, tenant, m, facts)
}

// PendingOfMovement lists the pending items of the sea house bills whose document names the movement, in the order of
// their ids. SEA's latest facts are read first (they give the movement's consolidation, which the store's index
// serves), then each document in its own snapshot.
func (r Reads) PendingOfMovement(ctx context.Context, tenant doc.TenantID, movement string) ([]doc.PendingItem, error) {
	if tenant == "" || movement == "" {
		return nil, ErrInvalidQuery
	}
	if r.Ocean == nil {
		return nil, ErrMissingDependency
	}
	facts, err := r.Ocean.Latest(ctx, tenant, movement)
	if errors.Is(err, ErrUnknownSource) {
		return nil, nil // SEA has published no facts of it (unknown, or never finalized): no bill was built on any
	}
	if err != nil {
		return nil, err
	}
	var ids []doc.DocumentID
	if err = r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		ids, err = r.Documents.ListOfMovement(txCtx, tenant, movement, facts.ConsolidationID)
		return err
	}); err != nil {
		return nil, err
	}
	var out []doc.PendingItem
	for _, id := range ids {
		m, _, err := r.Document(ctx, tenant, id)
		if err != nil {
			return nil, err
		}
		if at, ok := m.PendingMovement(); ok && at == movement {
			items, err := r.pendingItems(ctx, tenant, m, facts)
			if err != nil {
				return nil, err
			}
			out = append(out, items...)
		}
	}
	return out, nil
}

func (r Reads) Document(ctx context.Context, tenant doc.TenantID, id doc.DocumentID) (*doc.Document, int64, error) {
	if tenant == "" || id == "" {
		return nil, 0, ErrInvalidQuery
	}
	var m *doc.Document
	var revision int64
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		m, revision, err = r.Documents.Read(txCtx, tenant, id)
		return err
	})
	return m, revision, err
}

func (r Reads) List(ctx context.Context, tenant doc.TenantID, shipment, consolidation string) ([]Summary, error) {
	if tenant == "" || (shipment == "") == (consolidation == "") {
		return nil, ErrInvalidQuery
	}
	var out []Summary
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		out, err = r.Documents.List(txCtx, tenant, shipment, consolidation)
		return err
	})
	return out, err
}

func (r Reads) Authority(ctx context.Context, tenant doc.TenantID, id string) (*doc.IssuanceAuthority, int64, error) {
	if tenant == "" || id == "" {
		return nil, 0, ErrInvalidQuery
	}
	var a *doc.IssuanceAuthority
	var revision int64
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		a, revision, err = r.Authorities.Read(txCtx, tenant, id)
		return err
	})
	return a, revision, err
}
