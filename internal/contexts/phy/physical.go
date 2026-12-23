package phy

import (
	"context"
	"errors"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// PHY V0.2: cargo lots and tender load executions.

func facility(f api.Facility) domain.Facility {
	return domain.Facility{Location: f.Location, Code: f.Code}
}

func evidence(e api.Evidence) domain.Evidence {
	return domain.Evidence{Source: e.Source, Reference: e.Reference, SHA256: e.SHA256, OccurredAt: stored(e.OccurredAt)}
}

func (m *Module) ReceiveCargo(ctx context.Context, cmd api.ReceiveCargo) (api.Receipt, error) {
	r, err := application.ReceiveCargo{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.ReceiveCargoCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID),
			ShipmentID: domain.ShipmentID(cmd.ShipmentID), Facility: facility(cmd.Facility), ExpectedRevision: cmd.ExpectedRevision,
			Line:       domain.ReceiptLine{Packs: cmd.Packs, PackageType: cmd.PackageType, Condition: domain.Condition(cmd.Condition), Evidence: evidence(cmd.Evidence)},
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) RecordCargoMeasurement(ctx context.Context, cmd api.RecordCargoMeasurement) (api.Receipt, error) {
	ms := domain.Measurement{GrossWeight: cmd.GrossWeight, Volume: cmd.Volume, Method: domain.Method(cmd.Method), Evidence: evidence(cmd.Evidence)}
	for _, g := range cmd.PackageGroups {
		ms.Groups = append(ms.Groups, domain.PackageGroup{Count: g.Count, PackageType: g.PackageType, LengthMM: g.LengthMM, WidthMM: g.WidthMM, HeightMM: g.HeightMM})
	}
	r, err := application.RecordCargoMeasurement{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.RecordCargoMeasurementCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID),
			ExpectedRevision: cmd.ExpectedRevision, Measurement: ms, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

// deref is the value of an optional count; 0 when absent.
func deref(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

// weighing is an API weighing as PHY's measurement; nil when none.
func weighing(w *api.Weighing) *domain.Measurement {
	if w == nil {
		return nil
	}
	m := &domain.Measurement{GrossWeight: w.GrossWeight, Volume: w.Volume, Method: domain.Method(w.Method), Evidence: evidence(w.Evidence)}
	for _, g := range w.PackageGroups {
		m.Groups = append(m.Groups, domain.PackageGroup{Count: g.Count, PackageType: g.PackageType, LengthMM: g.LengthMM, WidthMM: g.WidthMM,
			HeightMM: g.HeightMM})
	}
	return m
}

func (m *Module) TransferLotPacks(ctx context.Context, cmd api.TransferLotPacks) (api.Receipt, error) {
	h := application.TransferLotPacks{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}
	if m.operations != nil { // a nil interface, not a nil pointer in one: the handler answers the missing dependency
		h.Operations = m.operations
	}
	r, err := h.Handle(ctx,
		application.TransferLotPacksCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), FromLotID: domain.CargoLotID(cmd.LotID),
			ExpectedRevision: cmd.ExpectedRevision, ToLotID: domain.CargoLotID(cmd.ToLotID), ToShipmentID: domain.ShipmentID(cmd.ToShipmentID),
			Packs: cmd.Packs, Damaged: deref(cmd.DamagedPacks), DamagedCondition: domain.Condition(cmd.DamagedCondition),
			DamagedStated: cmd.DamagedPacks != nil, PackageType: cmd.PackageType, Weighing: weighing(cmd.Weighing),
			LabelReference: cmd.LabelReference, Evidence: evidence(cmd.Evidence), OccurredAt: stored(cmd.OccurredAt), Conditions: conditionCounts(cmd.Conditions),
			OperationID: cmd.OperationID})
	return toReceipt(r, err)
}

// conditionCountsView are the domain's counts by combination in the API's terms (V2.139).
func conditionCountsView(in []domain.ConditionCount) []api.ConditionCount {
	var out []api.ConditionCount
	for _, c := range in {
		out = append(out, api.ConditionCount{Condition: string(c.Condition), Packs: c.Packs})
	}
	return out
}

// conditionCounts are the API's counts by combination in the domain's terms (V2.139).
func conditionCounts(in []api.ConditionCount) []domain.ConditionCount {
	var out []domain.ConditionCount
	for _, c := range in {
		out = append(out, domain.ConditionCount{Condition: domain.Condition(c.Condition), Packs: c.Packs})
	}
	return out
}

func (m *Module) CheckLotTransfer(ctx context.Context, q api.CheckLotTransfer) error {
	err := m.reads(q.TenantID).CheckTransfer(ctx, m.intents, application.CheckLotTransfer{Scope: scope(q.TenantID, q.ActorID),
		FromLotID: domain.CargoLotID(q.LotID), ToLotID: domain.CargoLotID(q.ToLotID), ToShipmentID: domain.ShipmentID(q.ToShipmentID),
		ToPlanPacks: q.ToPlanPacks, SourcePlanPacks: q.SourcePlanPacks, ObligationID: q.ObligationID, Packs: q.Packs,
		Damaged: deref(q.DamagedPacks), DamagedCondition: domain.Condition(q.DamagedCondition), DamagedStated: q.DamagedPacks != nil,
		Conditions: conditionCounts(q.Conditions), PackageType: q.PackageType, Weighing: weighing(q.Weighing), LabelReference: q.LabelReference,
		Evidence: evidence(q.Evidence), OccurredAt: stored(q.OccurredAt)})
	return classify(err)
}

func (m *Module) RecordScreeningResult(ctx context.Context, cmd api.RecordScreeningResult) (api.Receipt, error) {
	r, err := application.RecordScreeningResult{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.RecordScreeningResultCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID),
			ExpectedRevision: cmd.ExpectedRevision, Screening: domain.Screening{Outcome: domain.Outcome(cmd.Outcome), Screener: cmd.Screener,
				Method: cmd.Method, Reference: cmd.Reference, Evidence: evidence(cmd.Evidence)}, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) RecordDangerousGoods(ctx context.Context, cmd api.RecordDangerousGoods) (api.Receipt, error) {
	items := make([]domain.DangerousGoodsItem, 0, len(cmd.Items))
	for _, i := range cmd.Items {
		items = append(items, domain.DangerousGoodsItem{UNNumber: i.UNNumber, Class: i.Class, Subsidiary: i.Subsidiary, PackingGroup: i.PackingGroup,
			CargoAircraftOnly: i.CargoAircraftOnly})
	}
	r, err := application.RecordDangerousGoods{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.RecordDangerousGoodsCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID),
			ExpectedRevision: cmd.ExpectedRevision, Items: items, Evidence: evidence(cmd.Evidence), OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) CompleteReceipt(ctx context.Context, cmd api.CompleteReceipt) (api.Receipt, error) {
	r, err := application.CompleteReceipt{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.CompleteReceiptCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID),
			ExpectedRevision: cmd.ExpectedRevision, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) ResolveCargoDiscrepancy(ctx context.Context, cmd api.ResolveCargoDiscrepancy) (api.Receipt, error) {
	r, err := application.ResolveCargoDiscrepancy{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.ResolveCargoDiscrepancyCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID),
			ExpectedRevision: cmd.ExpectedRevision, DiscrepancyNo: cmd.DiscrepancyNo, Resolution: domain.Resolution(cmd.Resolution),
			Reference: cmd.Reference, Reason: cmd.Reason, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

// RecordConditionChange records a change of condition of a lot's packs (V2.138).
func (m *Module) RecordConditionChange(ctx context.Context, cmd api.RecordConditionChange) (api.Receipt, error) {
	r, err := application.RecordConditionChange{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.RecordConditionChangeCommand{
		CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID), ExpectedRevision: cmd.ExpectedRevision,
		Packs: cmd.Packs, From: domain.Condition(cmd.From), To: domain.Condition(cmd.To), FoundAt: cmd.FoundAt, Evidence: evidence(cmd.Evidence),
		OccurredAt: stored(cmd.OccurredAt), ExecutionID: domain.LoadExecutionID(cmd.ExecutionID), LineNo: cmd.LineNo})
	return toReceipt(r, err)
}

// ReviewConditionChange confirms or rejects a change of condition that takes an anomaly away (V2.138).
func (m *Module) ReviewConditionChange(ctx context.Context, cmd api.ReviewConditionChange) (api.Receipt, error) {
	r, err := application.ReviewConditionChange{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.ReviewConditionChangeCommand{
		CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID), ExpectedRevision: cmd.ExpectedRevision,
		ChangeNo: cmd.ChangeNo, Confirm: cmd.Confirm, Note: cmd.Note, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

// RecordConditionClaim records the claim decision on a change of condition that adds an anomaly (V2.138).
func (m *Module) RecordConditionClaim(ctx context.Context, cmd api.RecordConditionClaim) (api.Receipt, error) {
	r, err := application.RecordConditionClaim{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.RecordConditionClaimCommand{
		CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID), ExpectedRevision: cmd.ExpectedRevision,
		ChangeNo: cmd.ChangeNo, Decision: cmd.Decision, Reference: cmd.Reference, Note: cmd.Note, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) CloseCargoLot(ctx context.Context, cmd api.CloseCargoLot) (api.Receipt, error) {
	r, err := application.CloseCargoLot{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.CloseCargoLotCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), LotID: domain.CargoLotID(cmd.LotID),
			ExpectedRevision: cmd.ExpectedRevision, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) OpenLoadExecution(ctx context.Context, cmd api.OpenLoadExecution) (api.Receipt, error) {
	r, err := application.OpenLoadExecution{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.OpenLoadExecutionCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ExecutionID: domain.LoadExecutionID(cmd.ExecutionID), ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID),
			Kind: domain.ExecutionKind(cmd.Kind), Facility: facility(cmd.Facility), LoadUnitNo: cmd.LoadUnitNo, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func executionCommand(commandID, tenant, actor, execution string, expected int64, at time.Time) application.ExecutionCommand {
	return application.ExecutionCommand{CommandID: commandID, Scope: scope(tenant, actor), ExecutionID: domain.LoadExecutionID(execution),
		ExpectedRevision: expected, OccurredAt: stored(at)}
}

func (m *Module) StartLoading(ctx context.Context, cmd api.StartLoading) (api.Receipt, error) {
	r, err := application.StartLoading{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.StartLoadingCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) RecordCargoLoaded(ctx context.Context, cmd api.RecordCargoLoaded) (api.Receipt, error) {
	r, err := application.RecordCargoLoaded{Deps: m.deps(cmd.TenantID, cmd.CommandID), Plans: m.plans}.Handle(ctx, application.RecordCargoLoadedCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		LotID:            domain.CargoLotID(cmd.LotID), Packs: cmd.Packs, GrossWeight: cmd.GrossWeight, Volume: cmd.Volume, Evidence: evidence(cmd.Evidence),
		Condition: domain.Condition(cmd.Condition)})
	return toReceipt(r, err)
}

func (m *Module) RecordCargoUnloaded(ctx context.Context, cmd api.RecordCargoUnloaded) (api.Receipt, error) {
	r, err := application.RecordCargoUnloaded{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.RecordCargoUnloadedCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		LineNo:           cmd.LineNo, Packs: cmd.Packs, Reason: domain.ReversalReason(cmd.Reason), Evidence: evidence(cmd.Evidence),
		GrossWeight: cmd.GrossWeight, Conditions: conditionCounts(cmd.Conditions)})
	return toReceipt(r, err)
}

// StateLoadLineCondition gives a line loaded before V2.139 its combination (V2.139).
func (m *Module) StateLoadLineCondition(ctx context.Context, cmd api.StateLoadLineCondition) (api.Receipt, error) {
	r, err := application.StateLoadLineCondition{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.StateLoadLineConditionCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		LineNo:           cmd.LineNo, Condition: domain.Condition(cmd.Condition), Conditions: conditionCounts(cmd.Conditions)})
	return toReceipt(r, err)
}

// CorrectLoadLineCondition records a correction of what a load line holds (V2.140).
func (m *Module) CorrectLoadLineCondition(ctx context.Context, cmd api.CorrectLoadLineCondition) (api.Receipt, error) {
	r, err := application.CorrectLoadLineCondition{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.CorrectLoadLineConditionCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		LineNo:           cmd.LineNo, Packs: cmd.Packs, From: domain.Condition(cmd.From), To: domain.Condition(cmd.To), Reason: cmd.Reason})
	return toReceipt(r, err)
}

// ReviewLoadLineCorrection confirms or rejects a correction of what a load line holds (V2.140).
func (m *Module) ReviewLoadLineCorrection(ctx context.Context, cmd api.ReviewLoadLineCorrection) (api.Receipt, error) {
	r, err := application.ReviewLoadLineCorrection{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.ReviewLoadLineCorrectionCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		CorrectionNo:     cmd.CorrectionNo, Confirm: cmd.Confirm, Note: cmd.Note})
	return toReceipt(r, err)
}

func (m *Module) PlaceLoadExecutionOnHold(ctx context.Context, cmd api.PlaceLoadExecutionOnHold) (api.Receipt, error) {
	r, err := application.PlaceLoadExecutionOnHold{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.PlaceLoadExecutionOnHoldCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Reason:           domain.HoldReason(cmd.Reason), Text: cmd.Text, Evidence: evidence(cmd.Evidence)})
	return toReceipt(r, err)
}

func (m *Module) ReleaseLoadExecutionHold(ctx context.Context, cmd api.ReleaseLoadExecutionHold) (api.Receipt, error) {
	r, err := application.ReleaseLoadExecutionHold{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.ReleaseLoadExecutionHoldCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		HoldNo:           cmd.HoldNo, Evidence: evidence(cmd.Evidence)})
	return toReceipt(r, err)
}

func (m *Module) CloseLoadExecution(ctx context.Context, cmd api.CloseLoadExecution) (api.Receipt, error) {
	r, err := application.CloseLoadExecution{Deps: m.deps(cmd.TenantID, cmd.CommandID), Sources: m.plans}.Handle(ctx, application.CloseLoadExecutionCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Evidence:         evidence(cmd.Evidence)})
	return toReceipt(r, err)
}

func (m *Module) CancelLoadExecution(ctx context.Context, cmd api.CancelLoadExecution) (api.Receipt, error) {
	r, err := application.CancelLoadExecution{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.CancelLoadExecutionCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Reason:           cmd.Reason})
	return toReceipt(r, err)
}

func (m *Module) OpenStuffingForRework(ctx context.Context, cmd api.OpenStuffingForRework) (api.Receipt, error) {
	r, err := application.OpenStuffingForRework{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.OpenStuffingForReworkCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Reason:           cmd.Reason})
	return toReceipt(r, err)
}

func (m *Module) UnloadHouseForRework(ctx context.Context, cmd api.UnloadHouseForRework) (api.Receipt, error) {
	r, err := application.UnloadHouseForRework{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.UnloadHouseForReworkCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		ShipmentID:       domain.ShipmentID(cmd.ShipmentID), Evidence: evidence(cmd.Evidence)})
	return toReceipt(r, err)
}

func (m *Module) RecordCarrierLoadEvidence(ctx context.Context, cmd api.RecordCarrierLoadEvidence) (api.Receipt, error) {
	r, err := application.RecordCarrierLoadEvidence{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.RecordCarrierLoadEvidenceCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Evidence: domain.CarrierEvidence{Fact: domain.CarrierFact(cmd.Fact), ShipmentID: domain.ShipmentID(cmd.ShipmentID), Pieces: cmd.Pieces,
			GrossWeight: cmd.GrossWeight, Transport: cmd.Transport, Evidence: evidence(cmd.Evidence)}})
	return toReceipt(r, err)
}

func (m *Module) ResolveLoadingDiscrepancy(ctx context.Context, cmd api.ResolveLoadingDiscrepancy) (api.Receipt, error) {
	r, err := application.ResolveLoadingDiscrepancy{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.ResolveLoadingDiscrepancyCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		DiscrepancyNo:    cmd.DiscrepancyNo, Resolution: domain.Resolution(cmd.Resolution), Reference: cmd.Reference, Reason: cmd.Reason})
	return toReceipt(r, err)
}

func (m *Module) GetCargoLot(ctx context.Context, q api.GetCargoLot) (api.CargoLot, error) {
	r, err := m.reads(q.TenantID).Lot(ctx, domain.TenantID(q.TenantID), domain.CargoLotID(q.LotID))
	if err != nil {
		return api.CargoLot{}, classify(err)
	}
	return lotView(r), nil
}

func (m *Module) ListShipmentCargoLots(ctx context.Context, q api.ListShipmentCargoLots) ([]api.CargoLot, error) {
	list, err := m.reads(q.TenantID).ShipmentLots(ctx, domain.TenantID(q.TenantID), domain.ShipmentID(q.ShipmentID))
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.CargoLot, 0, len(list))
	for _, r := range list {
		out = append(out, lotView(r))
	}
	return out, nil
}

func (m *Module) GetLoadExecution(ctx context.Context, q api.GetLoadExecution) (api.LoadExecution, error) {
	r, err := m.reads(q.TenantID).Execution(ctx, domain.TenantID(q.TenantID), domain.LoadExecutionID(q.ExecutionID))
	if err != nil {
		return api.LoadExecution{}, classify(err)
	}
	return executionView(r), nil
}

// ListLoadExecutions answers a consolidation's load executions, by execution id (V2.143).
func (m *Module) ListLoadExecutions(ctx context.Context, q api.ListLoadExecutions) ([]api.LoadExecution, error) {
	list, err := m.reads(q.TenantID).ExecutionsOf(ctx, domain.TenantID(q.TenantID), domain.ConsolidationID(q.ConsolidationID))
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.LoadExecution, 0, len(list))
	for _, r := range list {
		out = append(out, executionView(r))
	}
	return out, nil
}

func (m *Module) ListOpenDiscrepancies(ctx context.Context, q api.ListOpenDiscrepancies) ([]api.OpenDiscrepancy, error) {
	list, err := m.reads(q.TenantID).OpenDiscrepancies(ctx, domain.TenantID(q.TenantID), application.DiscrepancyFilter{
		ConsolidationID: domain.ConsolidationID(q.ConsolidationID), ShipmentID: domain.ShipmentID(q.ShipmentID), Limit: q.Limit})
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.OpenDiscrepancy, 0, len(list))
	for _, d := range list {
		out = append(out, api.OpenDiscrepancy{LotID: string(d.LotID), ExecutionID: string(d.ExecutionID), ConsolidationID: string(d.ConsolidationID),
			ShipmentID: string(d.ShipmentID), DiscrepancyNo: d.No, Kind: d.Kind, Expected: d.Expected, Observed: d.Observed, Unit: d.Unit, RaisedAt: d.RaisedAt})
	}
	return out, nil
}

// GetPhysicalLoadEvidence answers PhysicalLoadEvidence v1: the shipment's lots and, of every load execution
// with lines of it, its own lines, the master's and its carrier evidence and their open discrepancies.
func (m *Module) GetPhysicalLoadEvidence(ctx context.Context, q api.GetPhysicalLoadEvidence) (api.PhysicalLoadEvidence, error) {
	shipment := domain.ShipmentID(q.ShipmentID)
	lots, executions, units, err := m.reads(q.TenantID).Evidence(ctx, domain.TenantID(q.TenantID), shipment)
	if err != nil {
		return api.PhysicalLoadEvidence{}, classify(err)
	}
	out := api.PhysicalLoadEvidence{TenantID: q.TenantID, ShipmentID: q.ShipmentID, Lots: []api.LotEvidence{}, Tenders: []api.TenderEvidence{}}
	byID := map[domain.CargoLotID]*domain.CargoLot{}
	for _, r := range lots {
		byID[r.Lot.ID()] = r.Lot
		v := lotView(r)
		// what the lot holds now: received less transferred out, its measure of that, none when it holds nothing (八.7d 1)
		e := api.LotEvidence{LotID: v.LotID, Revision: v.Revision, Facility: v.Facility, State: v.State, Completed: r.Lot.Completed(),
			ReceivedPacks: v.HeldPacks, LoadedPacks: v.LoadedPacks}
		if latest, ok := r.Lot.Measured(); ok && v.HeldPacks > 0 {
			e.Measurement = v.Measurements[latest.No-1]
		}
		if n := len(v.Screenings); n > 0 {
			e.Screening = v.Screenings[n-1]
		}
		for _, d := range v.Discrepancies {
			if d.Resolution == "" {
				e.OpenDiscrepancies = append(e.OpenDiscrepancies, d)
			}
		}
		out.ReceivedPacks += v.HeldPacks
		out.Lots = append(out.Lots, e)
	}
	// The executions with lines of the shipment are every execution that can hold live packs of its lots: the lot's
	// measure is divided over them as the cost basis divides it, so both answer the same figure for an execution.
	all := make([]*domain.LoadExecution, len(executions))
	for i, r := range executions {
		all[i] = r.Execution
	}
	allotment := domain.AllotLots(all, byID)
	for _, r := range executions {
		v := executionView(r)
		t := api.TenderEvidence{ExecutionID: v.ExecutionID, Revision: v.Revision, ConsolidationID: v.ConsolidationID, Kind: v.Kind, State: v.State,
			Facility: v.Facility, LoadUnitNo: v.LoadUnitNo, LoadUnitType: units[r.Execution.ID()].TypeCode, ClosedAt: v.ClosedAt,
			CloseEvidence: v.CloseEvidence, Reworks: v.Reworks}
		for _, l := range v.Lines {
			if l.ShipmentID == q.ShipmentID {
				t.Lines = append(t.Lines, l)
			}
		}
		t.LoadedPacks, t.GrossWeight, t.Volume = r.Execution.HouseMeasureAllotted(shipment, byID, allotment)
		pieces := r.Execution.HousePieces(shipment)
		t.Departed, t.Arrived, t.Offloaded = pieces.Departed, pieces.Arrived, pieces.Offloaded
		for _, f := range r.Execution.HouseFlights(shipment) {
			t.Flights = append(t.Flights, api.FlightPieces{Transport: f.Transport, Departed: f.Departed, Arrived: f.Arrived, Offloaded: f.Offloaded})
		}
		for _, e := range v.CarrierEvidence {
			if e.ShipmentID == "" || e.ShipmentID == q.ShipmentID {
				t.CarrierEvidence = append(t.CarrierEvidence, e)
			}
		}
		for _, d := range v.Discrepancies {
			if d.Resolution == "" && (d.ShipmentID == "" || d.ShipmentID == q.ShipmentID) {
				t.OpenDiscrepancies = append(t.OpenDiscrepancies, d)
			}
		}
		if h, ok := r.Execution.State().BuildUp.HandedOver(); ok {
			t.HandedOverAt = h.At
		}
		if u, ok := r.Execution.CompletedULD(); ok { // the ULD as the master takes it, once completed (V2.130; 八.6e 2)
			t.ULD = &api.TenderULD{Number: u.Number, Type: units[r.Execution.ID()].TypeCode, Owner: u.Owner, TareKg: u.TareKg, NetsKg: u.NetsKg,
				GrossKg: u.GrossKg, CargoKg: u.CargoKg, ChargeableKg: u.ChargeableKg, WeightCovers: u.WeightCovers, Pieces: u.Pieces,
				CompletionNo: u.CompletionNo, ReweighingNo: u.ReweighingNo}
		}
		out.LoadedPacks += t.LoadedPacks
		out.Tenders = append(out.Tenders, t)
	}
	return out, nil
}

func evidenceView(e domain.Evidence) api.Evidence {
	return api.Evidence{Source: e.Source, Reference: e.Reference, SHA256: e.SHA256, OccurredAt: e.OccurredAt}
}

func lotView(r application.LotRead) api.CargoLot {
	st := r.Lot.State()
	out := api.CargoLot{TenantID: string(st.TenantID), LotID: string(st.LotID), Revision: r.Revision, ShipmentID: string(st.ShipmentID),
		Facility: api.Facility{Location: st.Facility.Location, Code: st.Facility.Code}, Mode: string(st.Mode), State: string(st.State),
		ExpectedFULRevision: st.Expected.Revision, ExpectedPlanVersion: st.Expected.PlanVersion, ExpectedPacks: st.Expected.Scope.Packs,
		ExpectedGrossWeight: st.Expected.Scope.GrossWeight, ExpectedVolume: st.Expected.Scope.Volume, ReceivedPacks: r.Lot.Received(), HeldPacks: r.Lot.Holds(),
		LoadedPacks: r.Loaded, Screening: string(r.Lot.Screened()), CompletedAt: st.CompletedAt, ClosedAt: st.ClosedAt,
		MeasuredBeforeReceipt: r.Lot.ReceivedSinceMeasured()}
	for _, x := range st.Lines {
		line := api.ReceiptLine{LineNo: x.No, Packs: x.Packs, PackageType: x.PackageType, Condition: string(x.Condition),
			Evidence: evidenceView(x.Evidence), ReceivedAt: x.At, EnteredAt: x.EnteredAt, TransferFromLotID: string(x.TransferFrom), TransferNo: x.TransferNo}
		if x.Transferred() {
			whole := x.TransferWhole
			line.TransferWhole = &whole
		}
		out.Lines = append(out.Lines, line)
	}
	for _, x := range st.Measurements {
		ms := api.Measurement{Version: x.No, GrossWeight: x.GrossWeight, Volume: x.Volume, Method: string(x.Method), Evidence: evidenceView(x.Evidence), ReceiptLines: x.ReceiptLines,
			MeasuredAt: x.At, EnteredAt: x.EnteredAt, TransferNo: x.TransferNo}
		for _, g := range x.Groups {
			ms.PackageGroups = append(ms.PackageGroups, api.PackageGroup{Count: g.Count, PackageType: g.PackageType, LengthMM: g.LengthMM,
				WidthMM: g.WidthMM, HeightMM: g.HeightMM})
		}
		out.Measurements = append(out.Measurements, ms)
	}
	dgItems := func(items []domain.DangerousGoodsItem) []api.DangerousGoodsItem {
		var out []api.DangerousGoodsItem
		for _, i := range items {
			out = append(out, api.DangerousGoodsItem{UNNumber: i.UNNumber, Class: i.Class, Subsidiary: i.Subsidiary, PackingGroup: i.PackingGroup,
				CargoAircraftOnly: i.CargoAircraftOnly})
		}
		return out
	}
	for _, x := range st.DangerousGoods { // V2.175
		out.DangerousGoodsRecords = append(out.DangerousGoodsRecords, api.DangerousGoodsRecord{RecordNo: x.No, Items: dgItems(x.Items),
			Evidence:   api.Evidence{Source: x.Evidence.Source, Reference: x.Evidence.Reference, SHA256: x.Evidence.SHA256, OccurredAt: x.Evidence.OccurredAt},
			RecordedBy: x.By, RecordedAt: x.At})
	}
	if n := len(st.DangerousGoods); n > 0 {
		out.DangerousGoods = dgItems(st.DangerousGoods[n-1].Items)
	}
	for _, x := range st.Screenings {
		out.Screenings = append(out.Screenings, api.Screening{ResultNo: x.No, Outcome: string(x.Outcome), Screener: x.Screener, Method: x.Method,
			Reference: x.Reference, Evidence: evidenceView(x.Evidence), RecordedAt: x.At, EnteredAt: x.EnteredAt,
			InheritedFromLotID: string(x.InheritedFromLot), InheritedFromNo: x.InheritedFromNo})
	}
	for _, x := range st.Transfers {
		out.Transfers = append(out.Transfers, api.LotTransfer{TransferNo: x.No, ToLotID: string(x.ToLotID), ToShipmentID: string(x.ToShipmentID),
			Packs: x.Packs, DamagedPacks: x.Damaged, DamagedCondition: string(x.DamagedCondition), PackageType: x.PackageType, LabelReference: x.LabelReference, Evidence: evidenceView(x.Evidence),
			TransferredAt: x.At, EnteredAt: x.EnteredAt, Conditions: conditionCountsView(x.Conditions), OperationID: x.OperationID})
	}
	for _, c := range r.Lot.ConditionCounts() {
		out.Conditions = append(out.Conditions, api.ConditionCount{Condition: string(c.Condition), Packs: c.Packs})
	}
	for _, x := range st.ConditionChanges {
		state := api.ConditionChangeInEffect
		switch {
		case x.AwaitingReview():
			state = api.ConditionChangeAwaitingReview
		case x.Rejected:
			state = api.ConditionChangeRejected
		}
		out.ConditionChanges = append(out.ConditionChanges, api.ConditionChange{ChangeNo: x.No, Packs: x.Packs, From: string(x.From), To: string(x.To),
			FoundAt: x.FoundAt, Evidence: evidenceView(x.Evidence), RecordedBy: x.By, RecordedAt: x.At, State: state, ReviewedBy: x.ReviewedBy,
			ReviewedAt: x.ReviewedAt, ReviewNote: x.ReviewNote, AwaitingClaim: x.AwaitingClaim(), ClaimDecision: x.ClaimDecision,
			ClaimReference: x.ClaimReference, ClaimNote: x.ClaimNote, ClaimBy: x.ClaimBy, ClaimAt: x.ClaimAt})
		if x.OnBoard() { // of packs on a load line (V2.140)
			after := x.AfterHandOver
			c := &out.ConditionChanges[len(out.ConditionChanges)-1]
			c.ExecutionID, c.LineNo, c.FoundAfterHandOver = string(x.ExecutionID), x.LineNo, &after
		}
	}
	for _, x := range st.Reopens {
		out.Reopens = append(out.Reopens, api.LotReopen{ReopenNo: x.No, ExecutionID: string(x.ExecutionID), ReworkNo: x.ReworkNo, ReversalNo: x.ReversalNo,
			ClosedBy: x.ClosedBy, ClosedAt: x.ClosedAt, ReopenedBy: x.ReopenedBy, ReopenedAt: x.ReopenedAt, EnteredAt: x.ReopenedEnteredAt})
	}
	for _, x := range st.Discrepancies {
		out.Discrepancies = append(out.Discrepancies, api.Discrepancy{DiscrepancyNo: x.No, Kind: string(x.Kind), Expected: x.Expected, Observed: x.Observed,
			Unit: x.Unit, RaisedAt: x.RaisedAt, Resolution: string(x.Resolution), Reference: x.Reference, Reason: x.Text, ResolvedAt: x.ResolvedAt})
	}
	return out
}

func executionView(r application.ExecutionRead) api.LoadExecution {
	x := r.Execution
	st := x.State()
	out := api.LoadExecution{TenantID: string(st.TenantID), ExecutionID: string(st.ExecutionID), Revision: r.Revision,
		ConsolidationID: string(st.ConsolidationID), Kind: string(st.Kind), Mode: string(st.Mode),
		Facility: api.Facility{Location: st.Facility.Location, Code: st.Facility.Code}, LoadUnitNo: st.LoadUnitNo, State: string(st.State),
		TenderedPacks: x.Tendered(),
		OpenedAt:      st.OpenedAt, StartedAt: st.StartedAt, ClosedAt: st.ClosedAt, CancelledBy: st.CancelledBy, CancelledAt: st.CancelledAt,
		CancelReason: st.CancelReason, Reworks: reworkViews(st.Reworks), BuildUp: buildUpView(st)}
	if st.Kind == domain.ExecutionBuildUp {
		out.TenderedPacks = 0 // staged on the ULD, not tendered (the review of V2.122)
	}
	if !st.ClosedAt.IsZero() {
		out.CloseEvidence = evidenceView(st.CloseEvidence)
	}
	for _, l := range st.Lines {
		packs, weight, volume := x.LineLive(l.No)
		loadedWeight, loadedVolume, loadedNo := l.Loaded()
		line := api.LoadLine{LineNo: l.No, ShipmentID: string(l.ShipmentID), LotID: string(l.LotID), EntryNo: l.EntryNo, Packs: l.Packs,
			GrossWeight: loadedWeight, Volume: loadedVolume, Basis: string(l.Basis), MeasurementNo: loadedNo, Conditions: conditionCountsView(l.Conditions), LivePacks: packs,
			LiveGrossWeight: kernel.Quantity{Unit: l.GrossWeight.Unit, Amount: weight}, Evidence: evidenceView(l.Evidence), LoadedAt: l.At,
			EnteredAt: l.EnteredAt, ConditionStatedBy: l.ConditionStatedBy}
		for i, a := range l.Allotments {
			line.Allotments = append(line.Allotments, api.LineAllotment{AllotmentNo: i + 1, MeasurementNo: a.MeasurementNo, Cause: a.Cause,
				GrossWeight: a.GrossWeight, Volume: a.Volume, AllottedAt: a.At, EnteredAt: a.EnteredAt})
		}
		if len(l.Conditions) == 1 {
			line.Condition = string(l.Conditions[0].Condition)
		}
		if !l.ConditionStatedAt.IsZero() {
			at := l.ConditionStatedAt
			line.ConditionStatedAt = &at
		}
		if l.Volume.Unit != "" {
			line.LiveVolume = kernel.Quantity{Unit: l.Volume.Unit, Amount: volume}
		}
		out.Lines = append(out.Lines, line)
	}
	for _, v := range st.Reversals {
		r := api.Reversal{ReversalNo: v.No, LineNo: v.LineNo, Packs: v.Packs, GrossWeight: v.GrossWeight, Volume: v.Volume, Weighed: v.Weighed,
			Reason: string(v.Reason), Evidence: evidenceView(v.Evidence), ReversedAt: v.At, EnteredAt: v.EnteredAt,
			Conditions: conditionCountsView(v.Conditions)}
		if w := v.Weighing; w.Recorded() {
			r.Weighing = &api.UnloadWeighing{ExpectedGrams: w.ExpectedGrams, WeighedGrams: w.WeighedGrams, ToleranceGrams: w.ToleranceGrams,
				SettingsVersion: w.SettingsVersion, Estimated: w.Estimated, Variance: w.Variance, AcceptedBy: w.AcceptedBy, AcceptedAt: w.AcceptedAt,
				AcceptReason: w.AcceptReason}
		}
		out.Reversals = append(out.Reversals, r)
	}
	for _, k := range st.Corrections { // corrections of what its lines hold (V2.140)
		state := api.ConditionChangeAwaitingReview
		switch {
		case k.InEffect():
			state = api.ConditionChangeInEffect
		case k.Rejected:
			state = api.ConditionChangeRejected
		}
		out.Corrections = append(out.Corrections, api.LineCorrection{CorrectionNo: k.No, LineNo: k.LineNo, Packs: k.Packs, From: string(k.From),
			To: string(k.To), Reason: k.Reason, RecordedBy: k.By, RecordedAt: k.At, State: state, ReviewedBy: k.ReviewedBy, ReviewedAt: k.ReviewedAt,
			ReviewNote: k.ReviewNote})
	}
	for _, h := range st.Holds {
		hold := api.Hold{HoldNo: h.No, Reason: string(h.Reason), LotID: string(h.LotID), Text: h.Text, Evidence: evidenceView(h.Evidence),
			PlacedAt: h.At, Released: !h.Placed(), ReleasedAt: h.ReleasedAt}
		if !h.Placed() {
			hold.ReleaseEvidence = evidenceView(h.ReleaseEvidence)
		}
		out.Holds = append(out.Holds, hold)
	}
	for _, e := range st.CarrierEvidence {
		out.CarrierEvidence = append(out.CarrierEvidence, api.CarrierEvidence{EvidenceNo: e.No, Fact: string(e.Fact), ShipmentID: string(e.ShipmentID),
			Pieces: e.Pieces, GrossWeight: e.GrossWeight, Transport: e.Transport, Evidence: evidenceView(e.Evidence), RecordedAt: e.At, EnteredAt: e.EnteredAt})
	}
	for _, d := range st.Discrepancies {
		out.Discrepancies = append(out.Discrepancies, api.LoadingDiscrepancy{DiscrepancyNo: d.No, Kind: string(d.Kind), EvidenceNo: d.EvidenceNo,
			ShipmentID: string(d.ShipmentID), Expected: d.Expected, Observed: d.Observed, RaisedAt: d.RaisedAt, Resolution: string(d.Resolution),
			Reference: d.Reference, Reason: d.Text, ResolvedAt: d.ResolvedAt})
	}
	return out
}

// reworkViews is a stuffing's reworks as the published language has them, in order.
func reworkViews(list []domain.Rework) []api.Rework {
	var out []api.Rework
	for _, r := range list {
		out = append(out, api.Rework{ReworkNo: r.No, Reason: r.Reason, AskedBy: r.AskedBy, AskedAt: r.AskedAt, AskedEnteredAt: r.AskedEnteredAt,
			BrokenSeal: evidenceView(r.BrokenSeal), BrokenSealedBy: r.BrokenSealedBy, BrokenSealedAt: r.BrokenSealedAt, End: string(r.End),
			EndedBy: r.EndedBy, EndedAt: r.EndedAt, NewSealReference: r.NewSeal})
	}
	return out
}

// physicalRejection reports whether err is a business rule of cargo lots or load executions.
func physicalRejection(err error) bool {
	for _, kind := range []error{domain.ErrConditionReviewer, domain.ErrConditionPacks, domain.ErrConditionUnstated, domain.ErrKindNotStuffed, domain.ErrNotFrozen, domain.ErrLoadUnitInUse, domain.ErrInvalidLot, domain.ErrInvalidTransfer, domain.ErrLotInForce, domain.ErrInvalidEvidence, domain.ErrInvalidReceipt, domain.ErrNoMeasurement, domain.ErrMeasuredBeforeReceipt,
		domain.ErrOpenDiscrepancy, domain.ErrUnaccounted, domain.ErrScreeningForAir, domain.ErrNotResolvable, domain.ErrLiveLoadLines,
		domain.ErrConservation, domain.ErrExecutionsClosed, domain.ErrNotReconciled, domain.ErrInvalidExecution, domain.ErrKindNotTendered,
		domain.ErrNotLoading, domain.ErrInvalidLoad, domain.ErrOnHold, domain.ErrHoldNotReleasable, domain.ErrInvalidCarrier,
		domain.ErrEvidenceReused, domain.ErrNotTakenBack, domain.ErrLotTenderPending, domain.ErrInvalidBuildUp, domain.ErrBuildUpIncomplete,
		domain.ErrKindNotBuiltUp, domain.ErrLoadPlanBlocked, domain.ErrULDBooking, domain.ErrLoadPlanNotConfirmed, domain.ErrInvalidDangerousGoods,
		domain.ErrDangerousGoodsOnCompletedULD} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}
