package ful

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	app "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

type recorded struct {
	fulapi.ExecutionOperationQueries
	operation fulapi.ExecutionOperation
}

func (r recorded) GetExecutionOperation(context.Context, fulapi.GetExecutionOperation) (fulapi.ExecutionOperation, error) {
	return r.operation, nil
}

// What the operation cut is read from the payload of its change of the part, as FUL accepted it: from which revision, of
// which obligation and to how many packs (V2.189's recheck, N1 and R1).
func TestTheCutIsReadFromTheStepFULAccepted(t *testing.T) {
	cut, err := json.Marshal(fulapi.ChangeShipmentPart{CommandID: "OP-1/1", ShipmentID: "SH-B", ExpectedRevision: 5, ObligationID: "OB-B", ObligationVersion: 1, Packs: 4})
	if err != nil {
		t.Fatal(err)
	}
	o := fulapi.ExecutionOperation{TenantID: "T", OperationID: "OP-1", Kind: fulapi.OperationShortShip, State: fulapi.OperationStopped, Steps: []fulapi.ExecutionOperationStep{
		{No: 1, Module: "FUL", Command: "ChangeShipmentPart", Subject: "SH-B", State: fulapi.StepDone, Payload: string(cut)},
		{No: 2, Module: "FUL", Command: "CreateShipmentFromObligation", Subject: "SH-B2", State: fulapi.StepDone, Payload: "{}"},
		{No: 3, Module: "PHY", Command: "TransferLotPacks", Subject: "L-B", State: fulapi.StepIssued, CommandID: "OP-1/3", Payload: "{}"},
	}}
	read := func() (phy.TransferOperation, error) {
		return TransferOperations{FUL: recorded{operation: o}}.TransferOperation(t.Context(), "T", "OP-1", "OP-1/3", "L-B")
	}
	want := phy.TransferOperation{ID: "OP-1", Shipment: "SH-B", NewShipment: "SH-B2", Lot: "L-B", CutFrom: 5, CutObligation: "OB-B", CutTo: 4}
	if got, err := read(); err != nil || got != want {
		t.Fatalf("the operation: %+v %v", got, err)
	}
	o.Steps[0].State = fulapi.StepIssued
	if _, err := read(); !errors.Is(err, app.ErrUnknownOperation) {
		t.Fatalf("the cut is not done: %v", err)
	}
}
