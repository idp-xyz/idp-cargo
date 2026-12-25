package application

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// RecordFilingCapability records the next version of a capability, in force from now. The legal entity must be the
// tenant's own in ORG; each broker an ORG party in the CUSTOMS_BROKER role for it now, whose customs code (CN_CUSTOMS)
// the version freezes.
func (d Deps) RecordFilingCapability(ctx context.Context, cmd api.RecordFilingCapability) (Receipt, error) {
	s := Scope{TenantID: cmd.TenantID, ActorID: cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	if err = d.authorize(ctx, s, api.ActionManageFilingCapability, cmd.LegalEntityID); err != nil {
		return Receipt{}, err
	}
	kind := cus.Kind(cmd.FilingKind)
	if !cus.ValidKind(kind) {
		return Receipt{}, fmt.Errorf("%w: the filing kind is EXPORT_DECLARATION or HOUSE_MANIFEST", cus.ErrInvalidCapability)
	}
	if cus.Level(cmd.Level) == cus.L2 {
		return Receipt{}, cus.ErrL2NotOffered
	}
	now := d.now()
	if err = d.legalEntity(ctx, cmd.TenantID, cmd.LegalEntityID); err != nil {
		return Receipt{}, err
	}
	if err = d.evidenceStored(ctx, cmd.TenantID, cmd); err != nil {
		return Receipt{}, err
	}
	brokers := make([]cus.Broker, 0, len(cmd.Brokers))
	role, refusal := api.RoleCustomsBroker, "CUS_NOT_A_BROKER"
	if kind == cus.HouseManifest { // V2.152: a house manifest's parties are transmitters (the thirty-fourth decision 1)
		role, refusal = api.RoleManifestTransmitter, "CUS_NOT_A_TRANSMITTER"
	}
	for _, b := range cmd.Brokers {
		ok, err := d.Sources.HoldsRole(ctx, cmd.TenantID, b.PartyID, role, cmd.LegalEntityID, now)
		if err != nil {
			return Receipt{}, unknown(err, "party", b.PartyID)
		}
		if !ok {
			return Receipt{}, cus.Refuse(ErrRefused, refusal, "ORG does not have party %s in the %s role for legal entity %s now",
				b.PartyID, role, cmd.LegalEntityID)
		}
		p, err := d.Sources.Party(ctx, cmd.TenantID, b.PartyID)
		if err != nil {
			return Receipt{}, unknown(err, "party", b.PartyID)
		}
		brokers = append(brokers, cus.Broker{PartyID: b.PartyID, CustomsCode: p.Identifiers[api.IdentifierCNCustoms], From: b.ValidFrom.UTC(),
			Until: b.ValidUntil.UTC(), EvidenceRef: strings.TrimSpace(b.EvidenceRef), EvidenceSHA256: b.EvidenceSHA256})
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		recorded, err := d.Capabilities.Lock(txCtx, cmd.TenantID, cmd.LegalEntityID, kind, false)
		if err != nil {
			return Receipt{}, nil, err
		}
		last, found, err := d.Capabilities.Latest(txCtx, cmd.TenantID, cmd.LegalEntityID, kind)
		if err != nil {
			return Receipt{}, nil, err
		}
		v, err := cus.RecordCapability(lastOf(last, found), cus.CapabilityVersion{TenantID: cmd.TenantID, LegalEntityID: cmd.LegalEntityID, Kind: kind,
			Level: cus.Level(cmd.Level), Brokers: brokers, Reason: cmd.Reason, RecordedBy: cmd.ActorID, RecordedAt: recorded})
		if err != nil {
			return Receipt{}, nil, err
		}
		return d.writeCapability(txCtx, v)
	})
}

// SuspendFilingCapability records a version that suspends the capability in force.
func (d Deps) SuspendFilingCapability(ctx context.Context, cmd api.SuspendFilingCapability) (Receipt, error) {
	s := Scope{TenantID: cmd.TenantID, ActorID: cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	if err = d.authorize(ctx, s, api.ActionManageFilingCapability, cmd.LegalEntityID); err != nil {
		return Receipt{}, err
	}
	kind := cus.Kind(cmd.FilingKind)
	if !cus.ValidKind(kind) {
		return Receipt{}, fmt.Errorf("%w: the filing kind is EXPORT_DECLARATION or HOUSE_MANIFEST", cus.ErrInvalidCapability)
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		recorded, err := d.Capabilities.Lock(txCtx, cmd.TenantID, cmd.LegalEntityID, kind, false)
		if err != nil {
			return Receipt{}, nil, err
		}
		last, found, err := d.Capabilities.Latest(txCtx, cmd.TenantID, cmd.LegalEntityID, kind)
		if err != nil {
			return Receipt{}, nil, err
		}
		v, err := cus.Suspend(lastOf(last, found), cmd.Reason, cmd.ActorID, recorded)
		if err != nil {
			return Receipt{}, nil, err
		}
		return d.writeCapability(txCtx, v)
	})
}

func lastOf(v cus.CapabilityVersion, found bool) *cus.CapabilityVersion {
	if !found {
		return nil
	}
	return &v
}

func (d Deps) writeCapability(ctx context.Context, v cus.CapabilityVersion) (Receipt, []cus.Event, error) {
	if err := d.Capabilities.Insert(ctx, v); err != nil {
		return Receipt{}, nil, err
	}
	return Receipt{LegalEntityID: v.LegalEntityID, Kind: string(v.Kind), Version: v.Version}, []cus.Event{cus.CapabilityEvent(v)}, nil
}

func (d Deps) legalEntity(ctx context.Context, tenant, id string) error {
	ok, err := d.Sources.LegalEntity(ctx, tenant, id)
	if err != nil {
		return unknown(err, "legal entity", id)
	}
	if !ok {
		return cus.Refuse(ErrRefused, "CUS_LEGAL_ENTITY_UNKNOWN", "legal entity %s is not the tenant's own, verified, in ORG", id)
	}
	return nil
}

// OpenCustomsCase opens the case of a shipment. What the command leaves empty comes from the shipment's orders; what
// it gives must agree with them.
func (d Deps) OpenCustomsCase(ctx context.Context, cmd api.OpenCustomsCase) (Receipt, error) {
	s := Scope{TenantID: cmd.TenantID, ActorID: cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	entered, err := d.entered(ctx, s, api.ActionOpenCustomsCase, cmd.CaseID, cmd.OccurredAt)
	if err != nil {
		return Receipt{}, err
	}
	at := cmd.OccurredAt.UTC()
	draft, err := d.caseDraft(ctx, cmd, at)
	if err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		if draft.Filer == cus.FilerBroker { // the capability in force then and now, read under its lock at the database's time
			checked, err := d.Capabilities.Lock(txCtx, cmd.TenantID, draft.LegalEntityID, cus.ExportDeclaration, true)
			if err != nil {
				return Receipt{}, nil, err
			}
			draft.Checked = checked
			v, found, err := d.Capabilities.At(txCtx, cmd.TenantID, draft.LegalEntityID, cus.ExportDeclaration, cus.Then(at, checked))
			if err != nil {
				return Receipt{}, nil, err
			}
			draft.Capability = lastOf(v, found)
			if v, found, err = d.Capabilities.Latest(txCtx, cmd.TenantID, draft.LegalEntityID, cus.ExportDeclaration); err != nil {
				return Receipt{}, nil, err
			}
			draft.Current = lastOf(v, found)
		}
		c, err := cus.OpenCase(draft, at, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		if err = d.Cases.Insert(txCtx, c); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{CaseID: c.State().CaseID, Revision: 1}, c.Pending(), nil
	})
}

// caseDraft resolves who exports and who files from the command and the shipment's orders, asked of the other contexts.
func (d Deps) caseDraft(ctx context.Context, cmd api.OpenCustomsCase, at time.Time) (cus.CaseDraft, error) {
	sh, err := d.Sources.Shipment(ctx, cmd.TenantID, cmd.ShipmentID)
	if err != nil {
		return cus.CaseDraft{}, unknown(err, "shipment", cmd.ShipmentID)
	}
	if sh.Cancelled {
		return cus.CaseDraft{}, cus.Refuse(ErrRefused, "CUS_SHIPMENT_CANCELLED", "shipment %s is cancelled", cmd.ShipmentID)
	}
	var arrangements, brokers, shippers []string
	undecided := false // an order of the shipment records no arrangement
	for _, id := range sh.OrderIDs {
		o, err := d.Sources.Order(ctx, cmd.TenantID, id)
		if err != nil {
			return cus.CaseDraft{}, unknown(err, "order", id)
		}
		if o.Arrangement == api.ArrangementNone {
			return cus.CaseDraft{}, cus.Refuse(ErrRefused, "CUS_NO_DECLARATION", "order %s records that no export declaration is needed", id)
		}
		arrangements, brokers, shippers = appendSet(arrangements, o.Arrangement), appendSet(brokers, o.BrokerPartyID), appendSet(shippers, o.ShipperPartyID)
		undecided = undecided || o.Arrangement == ""
	}
	draft := cus.CaseDraft{TenantID: cmd.TenantID, CaseID: cmd.CaseID, ShipmentID: cmd.ShipmentID, LegalEntityID: sh.LegalEntityID, OrderIDs: sh.OrderIDs,
		Filer: cus.Filer(cmd.Filer), BrokerPartyID: cmd.BrokerPartyID, OpenedBy: cmd.ActorID}
	filer, err := agreed("filer", cmd.Filer, arrangements, undecided, "an order of the shipment records no export customs arrangement; name the filer")
	if err != nil {
		return cus.CaseDraft{}, err
	}
	draft.Filer = cus.Filer(filer)
	if draft.Filer == cus.FilerBroker {
		if draft.BrokerPartyID, err = agreed("broker", draft.BrokerPartyID, brokers, false, "name the broker who files"); err != nil {
			return cus.CaseDraft{}, err
		}
		ok, err := d.Sources.HoldsRole(ctx, cmd.TenantID, draft.BrokerPartyID, api.RoleCustomsBroker, sh.LegalEntityID, at)
		if err != nil {
			return cus.CaseDraft{}, unknown(err, "party", draft.BrokerPartyID)
		}
		if !ok {
			return cus.CaseDraft{}, cus.Refuse(ErrRefused, "CUS_NOT_A_BROKER", "ORG does not have party %s in the CUSTOMS_BROKER role for legal entity %s then", draft.BrokerPartyID, sh.LegalEntityID)
		}
	}
	exporter, err := agreedID("exporter", cmd.ExporterPartyID, shippers, "the orders name no shipper; name the exporter")
	if err != nil {
		return cus.CaseDraft{}, err
	}
	p, err := d.Sources.Party(ctx, cmd.TenantID, exporter)
	if err != nil {
		return cus.CaseDraft{}, unknown(err, "party", exporter)
	}
	if !p.Active {
		return cus.CaseDraft{}, cus.Refuse(ErrRefused, "CUS_EXPORTER_NOT_ACTIVE", "exporter %s is not active in ORG", exporter)
	}
	kind, value, ok := cus.ExporterIdentifier(p.Identifiers)
	if !ok {
		return cus.CaseDraft{}, cus.Refuse(ErrRefused, "CUS_EXPORTER_NO_CODE", "exporter %s has no unified social credit code or customs code in ORG", exporter)
	}
	draft.Exporter = cus.Exporter{PartyID: exporter, PartyRevision: p.Revision, IdentifierType: kind, Identifier: value}
	return draft, nil
}

func appendSet(set []string, v string) []string {
	if v == "" || slices.Contains(set, v) {
		return set
	}
	return append(set, v)
}

// agreed answers what the command gives, or what the orders record; both, they must be the same. When undecided (an
// order records nothing), the command must give it.
func agreed(what, given string, recorded []string, undecided bool, none string) (string, error) {
	switch {
	case len(recorded) > 1:
		return "", cus.Refuse(ErrRefused, "CUS_ORDERS_DISAGREE", "the shipment's orders record different %ss: %s", what, strings.Join(recorded, ", "))
	case given == "" && (len(recorded) == 0 || undecided):
		return "", cus.Refuse(ErrRefused, "CUS_NO_"+strings.ToUpper(what), "%s", none)
	case given != "" && len(recorded) == 1 && recorded[0] != given:
		return "", cus.Refuse(ErrRefused, "CUS_FILER_MISMATCH", "the %s given is %s, the orders record %s; change the order first", what, given, recorded[0])
	case given != "":
		return given, nil
	}
	return recorded[0], nil
}

// agreedID answers the party the command gives, or the one the orders name when they name one; a given one may differ.
func agreedID(what, given string, recorded []string, none string) (string, error) {
	switch {
	case given != "":
		return given, nil
	case len(recorded) == 1:
		return recorded[0], nil
	case len(recorded) > 1:
		return "", cus.Refuse(ErrRefused, "CUS_ORDERS_DISAGREE", "the shipment's orders name different %ss: %s; name it", what, strings.Join(recorded, ", "))
	}
	return "", cus.Refuse(ErrRefused, "CUS_NO_"+strings.ToUpper(what), "%s", none)
}

// changeCase runs a command on a case at its expected revision.
func (d Deps) changeCase(ctx context.Context, s Scope, commandID string, payload any, action, caseID string, expected int64, at time.Time,
	apply func(txCtx context.Context, c *cus.Case, entered time.Time) error) (Receipt, error) {
	hash, stored, replayed, err := d.begin(ctx, s, commandID, payload)
	if err != nil || replayed {
		return stored, err
	}
	entered, err := d.entered(ctx, s, action, caseID, at)
	if err != nil {
		return Receipt{}, err
	}
	if err = d.evidenceStored(ctx, s.TenantID, payload); err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		c, revision, err := d.Cases.Lock(txCtx, s.TenantID, caseID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != expected {
			return Receipt{}, nil, fmt.Errorf("%w: case %s is at revision %d, not %d", ErrRevision, caseID, revision, expected)
		}
		if err = apply(txCtx, c, entered); err != nil {
			return Receipt{}, nil, err
		}
		next, err := d.Cases.Save(txCtx, c, revision)
		if err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{CaseID: caseID, Revision: next}, c.Pending(), nil
	})
}

func (d Deps) RecordEntrustment(ctx context.Context, cmd api.RecordEntrustment) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeCase(ctx, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, cmd, api.ActionRecordEntrustment, cmd.CaseID, cmd.ExpectedRevision, at,
		func(_ context.Context, c *cus.Case, entered time.Time) error {
			return c.RecordEntrustment(cus.Entrustment{Method: cmd.Method, Reference: cmd.Reference, EvidenceSHA256: cmd.EvidenceSHA256, From: cmd.ValidFrom,
				Until: cmd.ValidUntil, Reason: cmd.Reason}, cmd.ActorID, at, entered)
		})
}

func (d Deps) AddSupportingDocument(ctx context.Context, cmd api.AddSupportingDocument) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeCase(ctx, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, cmd, api.ActionAddSupportingDocument, cmd.CaseID, cmd.ExpectedRevision, at,
		func(_ context.Context, c *cus.Case, entered time.Time) error {
			return c.AddDocument(cus.Document{DocumentID: cmd.DocumentID, Type: cmd.DocumentType, Reference: cmd.Reference, IssuedOn: cmd.IssuedOn,
				Authority: cmd.IssuingAuthority, EvidenceRef: cmd.EvidenceRef, EvidenceSHA256: cmd.EvidenceSHA256, Reason: cmd.Reason}, cmd.ActorID, at, entered)
		})
}

func (d Deps) CancelCustomsCase(ctx context.Context, cmd api.CancelCustomsCase) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeCase(ctx, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, cmd, api.ActionCancelCustomsCase, cmd.CaseID, cmd.ExpectedRevision, at,
		func(txCtx context.Context, c *cus.Case, _ time.Time) error {
			// a case handed over or with receipts is not cancelled (V2.150)
			if filed, err := d.filed(txCtx, cmd.TenantID, cmd.CaseID); err != nil || filed {
				return cmp.Or(err, cus.ErrCaseFiled)
			}
			return c.Cancel(cmd.Reason, cmd.ActorID, at)
		})
}

// Queries are CUS's reads, each in one snapshot transaction.
type Queries struct {
	Tx           TxRunner
	Capabilities CapabilityStore
	Cases        CaseStore
	Clock        Clock
	Declarations DeclarationStore // V2.149
	Clearances   ClearanceStore   // V2.150
	Manifests    ManifestStore    // V2.152
	Screening    ScreeningStore   // V2.155
	Lists        ListStore        // V2.192
}

func (q Queries) read(ctx context.Context, tenant string, f func(context.Context) error) error {
	if tenant == "" {
		return ErrUnauthenticated
	}
	if q.Tx == nil || q.Capabilities == nil || q.Cases == nil || q.Clock == nil {
		return ErrMissingDependency
	}
	return q.Tx.WithinTransaction(ctx, f)
}

// CapabilityAt answers the version in force at the instant (now when zero) and the level it gives then.
func (q Queries) CapabilityAt(ctx context.Context, tenant, entity, kind string, at time.Time) (cus.CapabilityVersion, bool, time.Time, error) {
	if !cus.ValidKind(cus.Kind(kind)) || entity == "" {
		return cus.CapabilityVersion{}, false, time.Time{}, fmt.Errorf("%w: a legal entity and a filing kind (EXPORT_DECLARATION or HOUSE_MANIFEST)", ErrInvalidQuery)
	}
	if at.IsZero() {
		at = q.Clock.Now()
	}
	at = at.UTC()
	var v cus.CapabilityVersion
	var found bool
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		v, found, err = q.Capabilities.At(txCtx, tenant, entity, cus.Kind(kind), at)
		return err
	})
	return v, found, at, err
}

func (q Queries) CapabilityVersions(ctx context.Context, tenant, entity, kind string) ([]cus.CapabilityVersion, error) {
	if !cus.ValidKind(cus.Kind(kind)) || entity == "" {
		return nil, fmt.Errorf("%w: a legal entity and a filing kind (EXPORT_DECLARATION or HOUSE_MANIFEST)", ErrInvalidQuery)
	}
	var out []cus.CapabilityVersion
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, err = q.Capabilities.List(txCtx, tenant, entity, cus.Kind(kind))
		return err
	})
	return out, err
}

func (q Queries) Case(ctx context.Context, tenant, id string) (*cus.Case, int64, error) {
	var c *cus.Case
	var revision int64
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		c, revision, err = q.Cases.Get(txCtx, tenant, id)
		return err
	})
	return c, revision, err
}

func (q Queries) CaseOfShipment(ctx context.Context, tenant, shipment string) (*cus.Case, int64, error) {
	var c *cus.Case
	var revision int64
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		c, revision, err = q.Cases.OfShipment(txCtx, tenant, shipment)
		return err
	})
	return c, revision, err
}

func (q Queries) CasesOfShipments(ctx context.Context, tenant string, shipments []string) ([]CaseOfShipment, error) {
	if len(shipments) > 100 || slices.Contains(shipments, "") {
		return nil, fmt.Errorf("%w: 1 to 100 shipment ids", ErrInvalidQuery)
	}
	var out []CaseOfShipment
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, err = q.Cases.OfShipments(txCtx, tenant, shipments)
		return err
	})
	return out, err
}

// IsRefusal reports whether err is a refusal of the command's content (not a conflict, not a fault).
func IsRefusal(err error) bool {
	return errors.Is(err, ErrRefused) || errors.Is(err, cus.ErrInvalidCapability) || errors.Is(err, cus.ErrL2NotOffered) ||
		errors.Is(err, cus.ErrInvalidCase) || errors.Is(err, cus.ErrCaseClosed) || errors.Is(err, cus.ErrNoEntrustment) || errors.Is(err, ErrInvalidQuery) ||
		errors.Is(err, cus.ErrInvalidDeclaration) || errors.Is(err, cus.ErrSourcesChanged) || errors.Is(err, cus.ErrIncomplete) ||
		errors.Is(err, cus.ErrHandedOver) || errors.Is(err, cus.ErrNotPrepared) || errors.Is(err, cus.ErrOutcome) ||
		errors.Is(err, cus.ErrCaseNotInProgress) || errors.Is(err, ErrFilingBlocked) || errors.Is(err, cus.ErrOutOfOrder) ||
		errors.Is(err, cus.ErrInvalidReceipt) || errors.Is(err, cus.ErrReceiptSource) || errors.Is(err, cus.ErrNumbersDoNotMatch) ||
		errors.Is(err, cus.ErrSecondPerson) || errors.Is(err, cus.ErrReceiptChecked) || errors.Is(err, cus.ErrReceiptActedOn) || errors.Is(err, cus.ErrMessageRecorded) ||
		errors.Is(err, cus.ErrCaseFiled) || errors.Is(err, cus.ErrAnswered) || errors.Is(err, cus.ErrVersionReturned) ||
		errors.Is(err, cus.ErrInvalidManifest) || errors.Is(err, cus.ErrManifestEnded) || errors.Is(err, cus.ErrChangeApplication) ||
		errors.Is(err, cus.ErrManifestPending) || errors.Is(err, cus.ErrManifestL0) || errors.Is(err, cus.ErrInvalidScreening) ||
		errors.Is(err, cus.ErrNotHeld) || errors.Is(err, cus.ErrSameCompliance) || errors.Is(err, cus.ErrOwnOperator) ||
		errors.Is(err, cus.ErrScreeningHeld) || errors.Is(err, cus.ErrInvalidGate)
}
