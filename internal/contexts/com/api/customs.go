package api

import (
	"context"
	"time"
)

// Export customs arrangements (the owner's thirty-third decision 1, V2.148): who files the export declaration of an
// order's shipments. An order that records none has not decided. CUS opens a customs case for a shipment of an order
// whose arrangement is BROKER or EXPORTER, and refuses one where it is NONE.
const (
	CustomsByBroker   = "BROKER"   // the forwarder arranges a customs broker (L1)
	CustomsByExporter = "EXPORTER" // the customer files it (L0)
	CustomsNone       = "NONE"     // no export declaration

	ActionSetOrderExportCustoms = "SetOrderExportCustoms"

	// RoleCustomsBroker is the ORG role a broker an order names must hold for the order's legal entity (as ORG's
	// api.RoleCustomsBroker).
	RoleCustomsBroker = "CUSTOMS_BROKER"
)

// SetOrderExportCustoms records the order's next export customs arrangement, with a reason when it replaces one, until
// the order is cancelled or closed; a transport document's lock on the parties does not hold it. BrokerPartyID, with
// BROKER only, names the broker we arrange, which ORG must confirm in the CUSTOMS_BROKER role for the order's legal
// entity at OccurredAt; it may stay empty until it is known.
type SetOrderExportCustoms struct {
	CommandID        string
	TenantID         string
	ActorID          string
	OrderID          string
	ExpectedRevision int64
	Arrangement      string
	BrokerPartyID    string
	Reason           string
	OccurredAt       time.Time
}

// ExportCustoms is the order's current export customs arrangement, with its version.
type ExportCustoms struct {
	Arrangement   string
	BrokerPartyID string `json:",omitzero"`
	Version       int64
	ChangedBy     string
	ChangedAt     time.Time
}

// ExportCustomsCommands is COM's entry point for the export customs arrangement (V2.148). Errors: ErrRejected for an
// arrangement it does not know, a broker named with another arrangement or not confirmed by ORG, a change without a
// reason or that changes nothing, a cancelled or closed order; ErrConflict for a stale revision.
type ExportCustomsCommands interface {
	SetOrderExportCustoms(ctx context.Context, cmd SetOrderExportCustoms) (Receipt, error)
}
