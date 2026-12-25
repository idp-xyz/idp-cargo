package ful

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	app "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// TransferOperations reads FUL's record of the one-step operation a transfer of a lot's packs names (V2.141; LT-5).
// Call it outside PHY's transactions.
type TransferOperations struct {
	FUL fulapi.ExecutionOperationQueries
}

var _ app.TransferOperations = TransferOperations{}

// TransferOperation answers the operation when it is a re-plan whose transfer step, of the lot, is issued for the
// command: the house it cut is the subject of its ChangeShipmentPart step, which is done, and the shipment it created
// that of its CreateShipmentFromObligation step, done too. The revision of the house it cut is the one its change of the
// part was sent for, as FUL accepted it, and so are the obligation and the packs left of it. Anything else is ErrUnknownOperation, with what is missing.
func (o TransferOperations) TransferOperation(ctx context.Context, tenant phy.TenantID, operationID, commandID string, lot phy.CargoLotID) (phy.TransferOperation, error) {
	no := func(why string) (phy.TransferOperation, error) {
		return phy.TransferOperation{}, fmt.Errorf("%w: operation %s: %s", app.ErrUnknownOperation, operationID, why)
	}
	got, err := o.FUL.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: string(tenant), OperationID: operationID})
	if errors.Is(err, fulapi.ErrNotFound) {
		return no("FUL does not know it")
	}
	if err != nil {
		return phy.TransferOperation{}, err
	}
	if got.TenantID != string(tenant) || got.OperationID != operationID {
		return no("FUL answered for another operation")
	}
	// an abandoned operation's issued step stays issued in FUL's record: it moves nothing (the review's L3)
	if got.State != fulapi.OperationRunning && got.State != fulapi.OperationStopped {
		return no(fmt.Sprintf("it is %s", got.State))
	}
	if got.Kind != fulapi.OperationShortShip && got.Kind != fulapi.OperationReplanOffloaded {
		return no(fmt.Sprintf("it is a %s, not a re-plan that splits a house", got.Kind))
	}
	out := phy.TransferOperation{ID: operationID}
	issued := false
	for _, s := range got.Steps {
		switch {
		case s.Module == "FUL" && s.Command == "ChangeShipmentPart" && s.State == fulapi.StepDone && out.Shipment == "":
			var cut fulapi.ChangeShipmentPart
			if err := json.Unmarshal([]byte(s.Payload), &cut); err != nil {
				return phy.TransferOperation{}, fmt.Errorf("operation %s: the command of step %d: %w", operationID, s.No, err)
			}
			out.Shipment, out.CutFrom = phy.ShipmentID(s.Subject), cut.ExpectedRevision
			out.CutObligation, out.CutTo = cut.ObligationID, cut.Packs
		case s.Module == "FUL" && s.Command == "CreateShipmentFromObligation" && s.State == fulapi.StepDone && out.NewShipment == "":
			out.NewShipment = phy.ShipmentID(s.Subject)
		case s.Module == "PHY" && s.Command == "TransferLotPacks" && s.Subject == string(lot) && s.State == fulapi.StepIssued && s.CommandID == commandID:
			out.Lot, issued = lot, true
		}
	}
	switch {
	case !issued:
		return no(fmt.Sprintf("it has no transfer of lot %s issued as command %s", lot, commandID))
	case out.Shipment == "" || out.NewShipment == "":
		return no("its cut of the house and its new shipment are not both done")
	}
	return out, nil
}
