package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// The worker's subscriptions (V2.158; 验收标准_阶段8_费用余下与后台作业.md 六; the owner's thirty-ninth decision 10): a
// context follows another's events instead of a client asking it to refresh. Each subscriber names the commands it
// sends by its name and the event, so an event delivered again does the same once; what it handled is kept in the
// platform's inbox, and a failure makes the delivery fail so that the relay delivers it again. The manual commands stay.

// subscription is a subscriber: handled reports whether the event is one of its own.
type subscription struct {
	name   string
	handle func(ctx context.Context, e eventing.Envelope) (handled bool, err error)
}

// subscriptionInbox is the platform's inbox, as the worker uses it.
type subscriptionInbox interface {
	Done(ctx context.Context, tenant, subscriber, event string) (bool, error)
	Record(ctx context.Context, tenant, subscriber, event, source, eventType string, failure error, at time.Time) error
}

// subscribe hands the event to each subscriber that has not handled it: the outcome recorded, the failures answered.
func (w *CaseWorker) subscribe(ctx context.Context, e eventing.Envelope) error {
	if w.inbox == nil || len(w.subscriptions) == 0 {
		return nil
	}
	var failed []error
	for _, s := range w.subscriptions {
		done, err := w.inbox.Done(ctx, e.Scope, s.name, string(e.ID))
		if err != nil {
			failed = append(failed, err)
			continue
		}
		if done {
			continue
		}
		handled, err := s.handle(w.as(ctx, e.Scope), e)
		if !handled && err == nil {
			continue
		}
		if rerr := w.inbox.Record(ctx, e.Scope, s.name, string(e.ID), e.Source, string(e.Type), err, w.now()); rerr != nil {
			failed = append(failed, rerr)
		}
		if err != nil {
			w.logger.Error("subscription: an event's handling failed; the relay delivers it again", "tenant", e.Scope, "subscriber", s.name,
				"event", e.ID, "type", e.Type, "error", err)
			failed = append(failed, fmt.Errorf("%s: %w", s.name, err))
		}
	}
	return errors.Join(failed...)
}

// The contexts the subscriptions read and command.
type (
	subscriptionFUL interface {
		GetLoadIntent(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.LoadIntent, error)
	}
	subscriptionPHY interface {
		GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error)
		RefreshHouseIntent(context.Context, phyapi.RefreshHouseIntent) (phyapi.Receipt, error)
	}
	subscriptionAIR interface {
		FindAirMovementByConsolidation(context.Context, airapi.FindAirMovementByConsolidation) (airapi.AirMovement, error)
		GetAirDocFacts(context.Context, airapi.GetAirDocFacts) (airapi.AirDocFacts, error)
		RefreshHouseWaybillFacts(context.Context, airapi.RefreshHouseWaybillFacts) (airapi.Receipt, error)
	}
	subscriptionSEA interface {
		FindOceanMovementByConsolidation(context.Context, seaapi.FindOceanMovementByConsolidation) (seaapi.OceanMovement, error)
		GetOceanDocFacts(context.Context, seaapi.GetOceanDocFacts) (seaapi.OceanDocFacts, error)
		RefreshHouseBillFacts(context.Context, seaapi.RefreshHouseBillFacts) (seaapi.Receipt, error)
	}
	subscriptionDOC interface {
		ListDocumentsForShipment(context.Context, docapi.ListDocumentsForShipment) ([]docapi.DocumentSummary, error)
		GetDocumentVersion(context.Context, docapi.GetDocumentVersion) (docapi.DocumentVersion, error)
		RefreshDocumentDraft(context.Context, docapi.RefreshDocumentDraft) (docapi.Receipt, error)
	}
)

// planEvents are FUL's events of a changed plan; with the load evidence, of new measures a transport takes.
var planEvents = []string{fulapi.ShipmentPlanConfirmed, fulapi.ShipmentPlanAmended, fulapi.ShipmentPartChanged}

func subjectOf(e eventing.Envelope) string {
	var p struct {
		SubjectID string `json:"subject_id"`
	}
	_ = json.Unmarshal(e.Payload, &p)
	return p.SubjectID
}

func commandOf(subscriber string, e eventing.Envelope, more ...string) string {
	return strings.Join(append([]string{"sub", subscriber, string(e.ID)}, more...), ":")
}

// subscribeHouseIntent: PHY takes FUL's changed plan into the membership of an OPEN consolidation, when the plan version is not
// the one PHY verified (六 3).
func subscribeHouseIntent(ful subscriptionFUL, phy subscriptionPHY, now func() time.Time) subscription {
	const name = "phy.house-intent"
	return subscription{name: name, handle: func(ctx context.Context, e eventing.Envelope) (bool, error) {
		shipment := subjectOf(e)
		if e.Source != fulapi.Source || !slices.Contains(planEvents, string(e.Type)) || shipment == "" {
			return false, nil
		}
		intent, err := ful.GetLoadIntent(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: e.Scope, ShipmentID: shipment})
		if err != nil || intent.ConsolidationID == "" {
			return true, ignoreNotFound(err, fulapi.ErrNotFound)
		}
		c, err := phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: e.Scope, ConsolidationID: intent.ConsolidationID})
		if err != nil || c.State != phyapi.StateOpen {
			return true, ignoreNotFound(err, phyapi.ErrNotFound)
		}
		i := slices.IndexFunc(c.Members, func(m phyapi.Member) bool { return m.ShipmentID == shipment })
		if i < 0 || c.Members[i].PlanVersion == intent.PlanVersion {
			return true, nil
		}
		_, err = phy.RefreshHouseIntent(ctx, phyapi.RefreshHouseIntent{CommandID: commandOf(name, e), TenantID: e.Scope, ActorID: WorkerActor,
			ConsolidationID: c.ConsolidationID, ShipmentID: shipment, ExpectedMembershipRevision: c.Members[i].MembershipRevision,
			OccurredAt: now().UTC().Truncate(time.Microsecond)})
		return true, ignore(err, phyapi.ErrIdempotencyConflict)
	}}
}

// subscribeHouseFacts: AIR or SEA takes FUL's changed plan, or the measures FUL newly relays, into the house of a movement not
// yet final; a movement with nothing to refresh answers so, which is handled (六 3).
func subscribeHouseFacts(ful subscriptionFUL, air subscriptionAIR, sea subscriptionSEA, now func() time.Time) subscription {
	const name = "transport.house-facts"
	return subscription{name: name, handle: func(ctx context.Context, e eventing.Envelope) (bool, error) {
		shipment := subjectOf(e)
		if e.Source != fulapi.Source || shipment == "" ||
			!slices.Contains(append(slices.Clone(planEvents), fulapi.ShipmentLoadEvidenceRecorded), string(e.Type)) {
			return false, nil
		}
		intent, err := ful.GetLoadIntent(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: e.Scope, ShipmentID: shipment})
		if err != nil || intent.ConsolidationID == "" {
			return true, ignoreNotFound(err, fulapi.ErrNotFound)
		}
		at := now().UTC().Truncate(time.Microsecond)
		switch intent.TransportMode {
		case "AIR":
			m, err := air.FindAirMovementByConsolidation(ctx, airapi.FindAirMovementByConsolidation{TenantID: e.Scope, ConsolidationID: intent.ConsolidationID})
			if err != nil || m.State != airapi.StateOpen || !slices.ContainsFunc(m.Houses, func(h airapi.House) bool { return h.ShipmentID == shipment }) {
				return true, ignoreNotFound(err, airapi.ErrNotFound)
			}
			_, err = air.RefreshHouseWaybillFacts(ctx, airapi.RefreshHouseWaybillFacts{CommandID: commandOf(name, e), TenantID: e.Scope, ActorID: WorkerActor,
				MovementID: m.MovementID, ExpectedRevision: m.Revision, ShipmentID: shipment, OccurredAt: at})
			return true, ignore(err, airapi.ErrIdempotencyConflict, airapi.ErrNothingToRefresh)
		case "SEA":
			m, err := sea.FindOceanMovementByConsolidation(ctx, seaapi.FindOceanMovementByConsolidation{TenantID: e.Scope, ConsolidationID: intent.ConsolidationID})
			if err != nil || m.State != seaapi.StateOpen || !slices.ContainsFunc(m.Houses, func(h seaapi.House) bool { return h.ShipmentID == shipment }) {
				return true, ignoreNotFound(err, seaapi.ErrNotFound)
			}
			_, err = sea.RefreshHouseBillFacts(ctx, seaapi.RefreshHouseBillFacts{CommandID: commandOf(name, e), TenantID: e.Scope, ActorID: WorkerActor,
				MovementID: m.MovementID, ExpectedRevision: m.Revision, ShipmentID: shipment, OccurredAt: at})
			return true, ignore(err, seaapi.ErrIdempotencyConflict, seaapi.ErrNothingToRefresh)
		}
		return true, nil
	}}
}

// subscribeDraftRefresh: DOC refreshes the drafts of the house documents of a movement whose facts were finalized again, those
// not issued whose version reads an older version of the movement's facts; an approved draft needs approval again (六 3).
func subscribeDraftRefresh(air subscriptionAIR, sea subscriptionSEA, doc subscriptionDOC, now func() time.Time) subscription {
	const name = "doc.draft"
	return subscription{name: name, handle: func(ctx context.Context, e eventing.Envelope) (bool, error) {
		movement := subjectOf(e)
		var version int
		var shipments []string
		switch {
		case e.Source == airapi.Source && e.Type == airapi.AirDocFactsFinalized && movement != "":
			f, err := air.GetAirDocFacts(ctx, airapi.GetAirDocFacts{TenantID: e.Scope, MovementID: movement})
			if err != nil {
				return true, ignoreNotFound(err, airapi.ErrNotFound)
			}
			version = f.Version
			for _, h := range f.Houses {
				shipments = append(shipments, h.ShipmentID)
			}
		case e.Source == seaapi.Source && e.Type == seaapi.OceanDocFactsFinalized && movement != "":
			f, err := sea.GetOceanDocFacts(ctx, seaapi.GetOceanDocFacts{TenantID: e.Scope, MovementID: movement})
			if err != nil {
				return true, ignoreNotFound(err, seaapi.ErrNotFound)
			}
			version = f.Version
			for _, h := range f.Houses {
				shipments = append(shipments, h.ShipmentID)
			}
		default:
			return false, nil
		}
		var failed []error
		for _, shipment := range shipments {
			docs, err := doc.ListDocumentsForShipment(ctx, docapi.ListDocumentsForShipment{TenantID: e.Scope, ShipmentID: shipment})
			if err != nil {
				failed = append(failed, err)
				continue
			}
			for _, d := range docs {
				if (d.Kind != docapi.KindHAWB && d.Kind != docapi.KindHBL && d.Kind != docapi.KindHouseSeaWaybill) ||
					(d.State != docapi.StateDraft && d.State != docapi.StateApproved && d.State != docapi.StateAmending) {
					continue
				}
				v, err := doc.GetDocumentVersion(ctx, docapi.GetDocumentVersion{TenantID: e.Scope, DocumentID: d.DocumentID, Version: d.LatestVersion})
				if err != nil {
					failed = append(failed, err)
					continue
				}
				if v.Doc.Source.MovementID != movement || v.Doc.Source.Version >= version {
					continue
				}
				_, err = doc.RefreshDocumentDraft(ctx, docapi.RefreshDocumentDraft{CommandID: commandOf(name, e, d.DocumentID), TenantID: e.Scope,
					ActorID: WorkerActor, DocumentID: d.DocumentID, ExpectedRevision: d.Revision,
					Reason: fmt.Sprintf("movement %s's facts finalized again (version %d)", movement, version), OccurredAt: now().UTC().Truncate(time.Microsecond)})
				if err = ignore(err, docapi.ErrIdempotencyConflict); err != nil {
					failed = append(failed, fmt.Errorf("document %s: %w", d.DocumentID, err))
				}
			}
		}
		return true, errors.Join(failed...)
	}}
}

// ignore answers nil for the errors a subscriber treats as handled.
func ignore(err error, kinds ...error) error {
	for _, k := range kinds {
		if errors.Is(err, k) {
			return nil
		}
	}
	return err
}

func ignoreNotFound(err error, notFound error) error { return ignore(err, notFound) }
