package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	app "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// LotStore loads and writes cargo lots. Load locks the lot row FOR UPDATE, so lot commands and loads from one
// lot run one after another.
type LotStore struct{ DB *bentopg.DB }

var _ app.LotStore = LotStore{}

// evidenceRow is the evidence columns every fact row has, as row_to_json renders them.
type evidenceRow struct {
	EvidenceSource     string    `json:"evidence_source"`
	EvidenceReference  string    `json:"evidence_reference"`
	EvidenceSHA256     string    `json:"evidence_sha256"`
	EvidenceOccurredAt time.Time `json:"evidence_occurred_at"`
}

func (e evidenceRow) evidence() phy.Evidence {
	return phy.Evidence{Source: e.EvidenceSource, Reference: e.EvidenceReference, SHA256: e.EvidenceSHA256, OccurredAt: utc(e.EvidenceOccurredAt)}
}

type lotRow struct {
	ShipmentID          string    `json:"shipment_id"`
	FacilityLocation    string    `json:"facility_location"`
	FacilityCode        string    `json:"facility_code"`
	TransportMode       string    `json:"transport_mode"`
	State               string    `json:"state"`
	ExpectedFULRevision int64     `json:"expected_ful_revision"`
	ExpectedPlanVersion int       `json:"expected_plan_version"`
	ExpectedPacks       int64     `json:"expected_packs"`
	ExpectedWeightUnit  string    `json:"expected_weight_unit"`
	ExpectedGrossWeight int64     `json:"expected_gross_weight"`
	ExpectedVolumeUnit  string    `json:"expected_volume_unit"`
	ExpectedVolume      int64     `json:"expected_volume"`
	CompletedBy         string    `json:"completed_by"`
	CompletedAt         time.Time `json:"completed_at"`
	CompletedEnteredAt  time.Time `json:"completed_entered_at"`
	ClosedBy            string    `json:"closed_by"`
	ClosedAt            time.Time `json:"closed_at"`
	ClosedEnteredAt     time.Time `json:"closed_entered_at"`
	Revision            int64     `json:"revision"`
}

type receiptLineRow struct {
	evidenceRow
	LineNo      int       `json:"line_no"`
	Packs       int64     `json:"packs"`
	PackageType string    `json:"package_type"`
	Condition   string    `json:"condition"`
	ReceivedBy  string    `json:"received_by"`
	ReceivedAt  time.Time `json:"received_at"`
	EnteredAt   time.Time `json:"entered_at"`
	TransferLot string    `json:"transfer_lot_id"`
	TransferNo  int       `json:"transfer_no"`
	Whole       *bool     `json:"transfer_whole"` // since V2.141
}

// conditionChangeRow is a lot_condition_change row (V2.138).
type conditionChangeRow struct {
	evidenceRow
	ChangeNo        int        `json:"change_no"`
	Packs           int64      `json:"packs"`
	From            string     `json:"from_condition"`
	To              string     `json:"to_condition"`
	FoundAt         string     `json:"found_at"`
	RecordedBy      string     `json:"recorded_by"`
	RecordedAt      time.Time  `json:"recorded_at"`
	EnteredAt       time.Time  `json:"entered_at"`
	ReviewedBy      *string    `json:"reviewed_by"`
	ReviewedAt      *time.Time `json:"reviewed_at"`
	ReviewEnteredAt *time.Time `json:"review_entered_at"`
	Rejected        *bool      `json:"rejected"`
	ReviewNote      *string    `json:"review_note"`
	ClaimDecision   *string    `json:"claim_decision"`
	ClaimReference  *string    `json:"claim_reference"`
	ClaimNote       *string    `json:"claim_note"`
	ClaimBy         *string    `json:"claim_by"`
	ClaimAt         *time.Time `json:"claim_at"`
	ClaimEnteredAt  *time.Time `json:"claim_entered_at"`
	// a change of packs on board names their line (V2.140)
	ExecutionID   *string `json:"execution_id"`
	LineNo        *int    `json:"line_no"`
	AfterHandOver *bool   `json:"found_after_handover"`
}

func (x conditionChangeRow) change() phy.ConditionChange {
	return phy.ConditionChange{No: x.ChangeNo, Packs: x.Packs, From: phy.Condition(x.From), To: phy.Condition(x.To), FoundAt: x.FoundAt,
		Evidence: x.evidence(), By: x.RecordedBy, At: utc(x.RecordedAt), EnteredAt: utc(x.EnteredAt), ReviewedBy: deref(x.ReviewedBy),
		ReviewedAt: utc(deref(x.ReviewedAt)), ReviewEnteredAt: utc(deref(x.ReviewEnteredAt)), Rejected: deref(x.Rejected), ReviewNote: deref(x.ReviewNote),
		ClaimDecision: deref(x.ClaimDecision), ClaimReference: deref(x.ClaimReference), ClaimNote: deref(x.ClaimNote), ClaimBy: deref(x.ClaimBy),
		ClaimAt: utc(deref(x.ClaimAt)), ClaimEnteredAt: utc(deref(x.ClaimEnteredAt)), ExecutionID: phy.LoadExecutionID(deref(x.ExecutionID)),
		LineNo: deref(x.LineNo), AfterHandOver: deref(x.AfterHandOver)}
}

type lotTransferRow struct {
	evidenceRow
	TransferNo   int    `json:"transfer_no"`
	ToLotID      string `json:"to_lot_id"`
	ToShipmentID string `json:"to_shipment_id"`
	Packs        int64  `json:"packs"`
	Damaged      int64  `json:"damaged_packs"`
	DamagedAs    string `json:"damaged_condition"`
	Conditions   []struct {
		Condition string `json:"condition"`
		Packs     int64  `json:"packs"`
	} `json:"conditions"` // since V2.139
	PackageType    string    `json:"package_type"`
	ReceiptLines   int       `json:"receipt_lines"`
	MeasurementNo  int       `json:"measurement_no"`
	ScreeningNo    int       `json:"screening_no"`
	LabelReference string    `json:"label_reference"`
	OperationID    string    `json:"operation_id"` // since V2.141
	TransferredBy  string    `json:"transferred_by"`
	TransferredAt  time.Time `json:"transferred_at"`
	EnteredAt      time.Time `json:"entered_at"`
}

type measurementRow struct {
	evidenceRow
	VersionNo       int       `json:"version_no"`
	GrossWeightUnit string    `json:"gross_weight_unit"`
	GrossWeight     int64     `json:"gross_weight"`
	VolumeUnit      string    `json:"volume_unit"`
	Volume          int64     `json:"volume"`
	Method          string    `json:"method"`
	MeasuredBy      string    `json:"measured_by"`
	MeasuredAt      time.Time `json:"measured_at"`
	EnteredAt       time.Time `json:"entered_at"`
	TransferNo      int       `json:"transfer_no"`
	ReceiptLines    int       `json:"receipt_lines"` // since V2.142
}

type groupRow struct {
	VersionNo    int    `json:"version_no"`
	PackageCount int64  `json:"package_count"`
	PackageType  string `json:"package_type"`
	LengthMM     int64  `json:"length_mm"`
	WidthMM      int64  `json:"width_mm"`
	HeightMM     int64  `json:"height_mm"`
}

// dangerousGoodsRow is a record of a lot's dangerous goods (V2.175); its items are JSON in the database's own form.
type dangerousGoodsRow struct {
	evidenceRow
	RecordNo         int                      `json:"record_no"`
	Items            []dangerousGoodsItemJSON `json:"items"`
	RecordedBy       string                   `json:"recorded_by"`
	RecordedAt       time.Time                `json:"recorded_at"`
	EnteredAt        time.Time                `json:"entered_at"`
	InheritedFromLot string                   `json:"inherited_from_lot_id"`
	InheritedFromNo  int                      `json:"inherited_from_no"`
}

// dangerousGoodsItemJSON is an item as cargo_phy.dangerous_goods_valid checks it.
type dangerousGoodsItemJSON struct {
	UNNumber          string   `json:"un_number"`
	Class             string   `json:"class"`
	Subsidiary        []string `json:"subsidiary"`
	PackingGroup      string   `json:"packing_group"`
	CargoAircraftOnly bool     `json:"cargo_aircraft_only"`
}

func dangerousGoodsItemsOf(items []phy.DangerousGoodsItem) []dangerousGoodsItemJSON {
	out := []dangerousGoodsItemJSON{}
	for _, i := range items {
		out = append(out, dangerousGoodsItemJSON{UNNumber: i.UNNumber, Class: i.Class, Subsidiary: append([]string{}, i.Subsidiary...),
			PackingGroup: i.PackingGroup, CargoAircraftOnly: i.CargoAircraftOnly})
	}
	return out
}

func (r dangerousGoodsRow) items() []phy.DangerousGoodsItem {
	var out []phy.DangerousGoodsItem
	for _, i := range r.Items {
		var sub []string
		if len(i.Subsidiary) > 0 {
			sub = i.Subsidiary
		}
		out = append(out, phy.DangerousGoodsItem{UNNumber: i.UNNumber, Class: i.Class, Subsidiary: sub, PackingGroup: i.PackingGroup,
			CargoAircraftOnly: i.CargoAircraftOnly})
	}
	return out
}

type screeningRow struct {
	evidenceRow
	ResultNo           int       `json:"result_no"`
	Outcome            string    `json:"outcome"`
	Screener           string    `json:"screener"`
	Method             string    `json:"method"`
	ScreeningReference string    `json:"screening_reference"`
	RecordedBy         string    `json:"recorded_by"`
	RecordedAt         time.Time `json:"recorded_at"`
	EnteredAt          time.Time `json:"entered_at"`
	InheritedFromLot   string    `json:"inherited_from_lot_id"`
	InheritedFromNo    int       `json:"inherited_from_no"`
}

type lotReopenRow struct {
	ReopenNo          int       `json:"reopen_no"`
	ExecutionID       string    `json:"execution_id"`
	ReworkNo          int       `json:"rework_no"`
	ReversalNo        int       `json:"reversal_no"`
	ClosedBy          string    `json:"closed_by"`
	ClosedAt          time.Time `json:"closed_at"`
	ClosedEnteredAt   time.Time `json:"closed_entered_at"`
	ReopenedBy        string    `json:"reopened_by"`
	ReopenedAt        time.Time `json:"reopened_at"`
	ReopenedEnteredAt time.Time `json:"reopened_entered_at"`
}

type cargoDiscrepancyRow struct {
	DiscrepancyNo       int       `json:"discrepancy_no"`
	Kind                string    `json:"kind"`
	ExpectedAmount      int64     `json:"expected_amount"`
	ObservedAmount      int64     `json:"observed_amount"`
	Unit                string    `json:"unit"`
	RaisedAt            time.Time `json:"raised_at"`
	EnteredAt           time.Time `json:"entered_at"`
	Resolution          string    `json:"resolution"`
	ResolutionReference string    `json:"resolution_reference"`
	ResolutionText      string    `json:"resolution_text"`
	ResolvedBy          string    `json:"resolved_by"`
	ResolvedAt          time.Time `json:"resolved_at"`
	ResolutionEnteredAt time.Time `json:"resolution_entered_at"`
}

const lotSelect = `SELECT row_to_json(l),
    (SELECT coalesce(json_agg(x ORDER BY x.line_no), '[]') FROM cargo_phy.receipt_line x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(x ORDER BY x.version_no), '[]') FROM cargo_phy.measurement_version x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(x ORDER BY x.version_no, x.group_no), '[]') FROM cargo_phy.measurement_package_group x
      WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(x ORDER BY x.result_no), '[]') FROM cargo_phy.screening_result x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(x ORDER BY x.discrepancy_no), '[]') FROM cargo_phy.cargo_discrepancy x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(x ORDER BY x.reopen_no), '[]') FROM cargo_phy.cargo_lot_reopen x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(jsonb_set(to_jsonb(x), '{conditions}', coalesce((SELECT jsonb_agg(jsonb_build_object('condition', tc.condition,
        'packs', tc.packs) ORDER BY array_position(ARRAY['GOOD','DAMAGED','OPENED','WET','DAMAGED+OPENED','DAMAGED+WET','OPENED+WET',
        'DAMAGED+OPENED+WET'], tc.condition)) FROM cargo_phy.lot_transfer_condition tc WHERE tc.tenant_id=x.tenant_id AND tc.lot_id=x.lot_id
        AND tc.transfer_no=x.transfer_no), '[]'::jsonb)) ORDER BY x.transfer_no), '[]')
      FROM cargo_phy.lot_transfer x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(x ORDER BY x.change_no), '[]') FROM cargo_phy.lot_condition_change x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    (SELECT coalesce(json_agg(x ORDER BY x.record_no), '[]') FROM cargo_phy.dangerous_goods_record x WHERE x.tenant_id=l.tenant_id AND x.lot_id=l.lot_id),
    cargo_phy.live_packs_of_lot(l.tenant_id, l.lot_id)
  FROM cargo_phy.cargo_lot l`

// scanLot rebuilds a lot from a lotSelect row.
func scanLot(row pgx.Row, tenant phy.TenantID, id phy.CargoLotID) (app.LotRead, error) {
	var rootJSON, lineJSON, measureJSON, groupJSON, screenJSON, discrepancyJSON, reopenJSON, transferJSON, changeJSON, dgJSON []byte
	var loaded int64
	if err := row.Scan(&rootJSON, &lineJSON, &measureJSON, &groupJSON, &screenJSON, &discrepancyJSON, &reopenJSON, &transferJSON, &changeJSON,
		&dgJSON, &loaded); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return app.LotRead{}, fmt.Errorf("%w: cargo lot %s", bentorepo.ErrNotFound, id)
		}
		return app.LotRead{}, err
	}
	var root lotRow
	var lines []receiptLineRow
	var measures []measurementRow
	var groups []groupRow
	var screens []screeningRow
	var discrepancies []cargoDiscrepancyRow
	var reopens []lotReopenRow
	var transfers []lotTransferRow
	var changes []conditionChangeRow
	var dangerous []dangerousGoodsRow
	if err := errors.Join(json.Unmarshal(dgJSON, &dangerous), json.Unmarshal(rootJSON, &root), json.Unmarshal(lineJSON, &lines), json.Unmarshal(measureJSON, &measures),
		json.Unmarshal(groupJSON, &groups), json.Unmarshal(screenJSON, &screens), json.Unmarshal(discrepancyJSON, &discrepancies),
		json.Unmarshal(reopenJSON, &reopens), json.Unmarshal(transferJSON, &transfers), json.Unmarshal(changeJSON, &changes)); err != nil {
		return app.LotRead{}, err
	}
	st := phy.CargoLotState{TenantID: tenant, LotID: id, ShipmentID: phy.ShipmentID(root.ShipmentID),
		Facility: phy.Facility{Location: unlocode(root.FacilityLocation), Code: root.FacilityCode}, Mode: phy.Mode(root.TransportMode),
		State: phy.LotState(root.State), Expected: phy.Expected{Revision: root.ExpectedFULRevision, PlanVersion: root.ExpectedPlanVersion,
			Scope: phy.CargoScope{Packs: root.ExpectedPacks, GrossWeight: quantity(root.ExpectedWeightUnit, root.ExpectedGrossWeight),
				Volume: quantity(root.ExpectedVolumeUnit, root.ExpectedVolume)}},
		CompletedBy: root.CompletedBy, CompletedAt: utc(root.CompletedAt), CompletedEnteredAt: utc(root.CompletedEnteredAt),
		ClosedBy: root.ClosedBy, ClosedAt: utc(root.ClosedAt), ClosedEnteredAt: utc(root.ClosedEnteredAt)}
	for _, x := range lines {
		st.Lines = append(st.Lines, phy.ReceiptLine{No: x.LineNo, Packs: x.Packs, PackageType: x.PackageType, Condition: phy.Condition(x.Condition),
			Evidence: x.evidence(), By: x.ReceivedBy, At: utc(x.ReceivedAt), EnteredAt: utc(x.EnteredAt), TransferFrom: phy.CargoLotID(x.TransferLot),
			TransferNo: x.TransferNo, TransferWhole: x.Whole != nil && *x.Whole})
	}
	for _, x := range transfers {
		st.Transfers = append(st.Transfers, phy.LotTransfer{No: x.TransferNo, ToLotID: phy.CargoLotID(x.ToLotID), ToShipmentID: phy.ShipmentID(x.ToShipmentID),
			Packs: x.Packs, Damaged: x.Damaged, DamagedCondition: phy.Condition(x.DamagedAs), PackageType: x.PackageType, ReceiptLines: x.ReceiptLines, MeasurementNo: x.MeasurementNo,
			ScreeningNo: x.ScreeningNo, LabelReference: x.LabelReference, Evidence: x.evidence(), By: x.TransferredBy, At: utc(x.TransferredAt),
			EnteredAt: utc(x.EnteredAt), OperationID: x.OperationID})
		for _, p := range x.Conditions {
			n := len(st.Transfers) - 1
			st.Transfers[n].Conditions = append(st.Transfers[n].Conditions, phy.ConditionCount{Condition: phy.Condition(p.Condition), Packs: p.Packs})
		}
	}
	for _, x := range changes {
		st.ConditionChanges = append(st.ConditionChanges, x.change())
	}
	for _, x := range measures {
		m := phy.Measurement{No: x.VersionNo, GrossWeight: quantity(x.GrossWeightUnit, x.GrossWeight), Volume: quantity(x.VolumeUnit, x.Volume),
			Method: phy.Method(x.Method), Evidence: x.evidence(), By: x.MeasuredBy, At: utc(x.MeasuredAt), EnteredAt: utc(x.EnteredAt), TransferNo: x.TransferNo,
			ReceiptLines: x.ReceiptLines}
		for _, g := range groups {
			if g.VersionNo == x.VersionNo {
				m.Groups = append(m.Groups, phy.PackageGroup{Count: g.PackageCount, PackageType: g.PackageType, LengthMM: g.LengthMM,
					WidthMM: g.WidthMM, HeightMM: g.HeightMM})
			}
		}
		st.Measurements = append(st.Measurements, m)
	}
	for _, x := range dangerous {
		st.DangerousGoods = append(st.DangerousGoods, phy.DangerousGoodsRecord{No: x.RecordNo, Items: x.items(), Evidence: x.evidence(), By: x.RecordedBy,
			At: utc(x.RecordedAt), EnteredAt: utc(x.EnteredAt), InheritedFromLot: phy.CargoLotID(x.InheritedFromLot), InheritedFromNo: x.InheritedFromNo})
	}
	for _, x := range screens {
		st.Screenings = append(st.Screenings, phy.Screening{No: x.ResultNo, Outcome: phy.Outcome(x.Outcome), Screener: x.Screener, Method: x.Method,
			Reference: x.ScreeningReference, Evidence: x.evidence(), By: x.RecordedBy, At: utc(x.RecordedAt), EnteredAt: utc(x.EnteredAt),
			InheritedFromLot: phy.CargoLotID(x.InheritedFromLot), InheritedFromNo: x.InheritedFromNo})
	}
	for _, x := range discrepancies {
		st.Discrepancies = append(st.Discrepancies, phy.Discrepancy{No: x.DiscrepancyNo, Kind: phy.DiscrepancyKind(x.Kind), Expected: x.ExpectedAmount,
			Observed: x.ObservedAmount, Unit: x.Unit, RaisedAt: utc(x.RaisedAt), EnteredAt: utc(x.EnteredAt), Resolution: phy.Resolution(x.Resolution),
			Reference: x.ResolutionReference, Text: x.ResolutionText, ResolvedBy: x.ResolvedBy, ResolvedAt: utc(x.ResolvedAt),
			ResolutionEnteredAt: utc(x.ResolutionEnteredAt)})
	}
	for _, x := range reopens {
		st.Reopens = append(st.Reopens, phy.LotReopen{No: x.ReopenNo, ExecutionID: phy.LoadExecutionID(x.ExecutionID), ReworkNo: x.ReworkNo,
			ReversalNo: x.ReversalNo, ClosedBy: x.ClosedBy, ClosedAt: utc(x.ClosedAt), ClosedEnteredAt: utc(x.ClosedEnteredAt), ReopenedBy: x.ReopenedBy,
			ReopenedAt: utc(x.ReopenedAt), ReopenedEnteredAt: utc(x.ReopenedEnteredAt)})
	}
	l, err := phy.RestoreCargoLot(st)
	return app.LotRead{Lot: l, Revision: root.Revision, Loaded: loaded}, err
}

func (s LotStore) Load(ctx context.Context, tenant phy.TenantID, id phy.CargoLotID) (*phy.CargoLot, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var one int
	err = q.QueryRow(ctx, `SELECT 1 FROM cargo_phy.cargo_lot WHERE tenant_id=$1 AND lot_id=$2 FOR UPDATE`, string(tenant), string(id)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: cargo lot %s", bentorepo.ErrNotFound, id)
	}
	if err != nil {
		return nil, 0, err
	}
	r, err := scanLot(q.QueryRow(ctx, lotSelect+` WHERE l.tenant_id=$1 AND l.lot_id=$2`, string(tenant), string(id)), tenant, id)
	return r.Lot, r.Revision, err
}

func (s LotStore) Read(ctx context.Context, tenant phy.TenantID, id phy.CargoLotID) (*phy.CargoLot, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	r, err := scanLot(q.QueryRow(ctx, lotSelect+` WHERE l.tenant_id=$1 AND l.lot_id=$2`, string(tenant), string(id)), tenant, id)
	return r.Lot, r.Revision, err
}

// ByShipment reads a shipment's lots, by lot id.
func (s LotStore) ByShipment(ctx context.Context, tenant phy.TenantID, shipment phy.ShipmentID) ([]app.LotRead, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT lot_id FROM cargo_phy.cargo_lot WHERE tenant_id=$1 AND shipment_id=$2 ORDER BY lot_id`, string(tenant), string(shipment))
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var out []app.LotRead
	for _, id := range ids {
		r, err := scanLot(q.QueryRow(ctx, lotSelect+` WHERE l.tenant_id=$1 AND l.lot_id=$2`, string(tenant), id), tenant, phy.CargoLotID(id))
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Loaded returns a lot's live load: packs, gross weight and the volume of the lines in the unit given.
func (s LotStore) Loaded(ctx context.Context, tenant phy.TenantID, id phy.CargoLotID, volumeUnit kernel.UnitCode) (phy.LotLoad, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return phy.LotLoad{}, err
	}
	load := phy.LotLoad{ByCondition: map[phy.Condition]int64{}}
	rows, err := q.Query(ctx, `SELECT condition, packs FROM cargo_phy.lot_loaded_conditions($1, $2) WHERE condition IS NOT NULL`, string(tenant), string(id))
	if err != nil {
		return phy.LotLoad{}, err
	}
	for rows.Next() { // by the combination the lines state (since V2.139)
		var c string
		var n int64
		if err = rows.Scan(&c, &n); err != nil {
			rows.Close()
			return phy.LotLoad{}, err
		}
		load.ByCondition[phy.Condition(c)] = n
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return phy.LotLoad{}, err
	}
	// by the figures the lines carry now (V2.141: cargo_phy.load_line_now), line by line, each in its own unit, those
	// measured for themselves apart from those apportioned from the lot's measure
	lines, err := q.Query(ctx, `SELECT l.basis, n.packs, n.gross_weight_unit, n.gross_weight, coalesce(n.volume_unit, ''), coalesce(n.volume, 0)
      FROM cargo_phy.load_line l, cargo_phy.load_line_now(l.tenant_id, l.execution_id, l.line_no) n
      WHERE l.tenant_id=$1 AND l.lot_id=$2 AND n.packs > 0 ORDER BY l.execution_id, l.line_no`, string(tenant), string(id))
	if err != nil {
		return phy.LotLoad{}, err
	}
	defer lines.Close()
	load.Measured, load.Apportioned = []phy.LineFigure{}, []phy.LineFigure{}
	for lines.Next() {
		var basis, weightUnit, unit string
		var packs, weight, volume int64
		if err = lines.Scan(&basis, &packs, &weightUnit, &weight, &unit, &volume); err != nil {
			return phy.LotLoad{}, err
		}
		f := phy.LineFigure{GrossWeight: quantity(weightUnit, weight), Volume: quantity(unit, volume)}
		load.Packs, load.GrossWeight = load.Packs+packs, load.GrossWeight+weight
		if unit == string(volumeUnit) {
			load.Volume += volume
		}
		if basis != string(phy.BasisApportioned) {
			load.MeasuredPacks, load.MeasuredGrossWeight, load.Measured = load.MeasuredPacks+packs, load.MeasuredGrossWeight+weight, append(load.Measured, f)
			if unit == string(volumeUnit) {
				load.MeasuredVolume += volume
			}
			continue
		}
		load.Apportioned = append(load.Apportioned, f)
	}
	return load, lines.Err()
}

// LockShipments locks the shipments' lots FOR SHARE, in lot order, so that no discrepancy opens meanwhile.
func (s LotStore) LockShipments(ctx context.Context, tenant phy.TenantID, shipments []phy.ShipmentID) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `SELECT 1 FROM cargo_phy.cargo_lot WHERE tenant_id=$1 AND shipment_id = ANY($2) ORDER BY lot_id FOR SHARE`,
		string(tenant), ids(shipments))
	return err
}

// ConditionChangesToSettle lists the changes of condition waiting for a review (one that takes an anomaly away, not
// reviewed) or a claim decision (one in effect that adds an anomaly, not decided), the earliest first (V2.138), found by
// their partial index (phy/000022).
func (s LotStore) ConditionChangesToSettle(ctx context.Context, tenant phy.TenantID, f app.ReopenedFilter) ([]app.ConditionToSettle, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT l.shipment_id, row_to_json(x), x.needs_review AND x.reviewed_at IS NULL
      FROM cargo_phy.lot_condition_change x JOIN cargo_phy.cargo_lot l ON l.tenant_id=x.tenant_id AND l.lot_id=x.lot_id
      WHERE x.tenant_id=$1 AND x.claim_at IS NULL
        AND (x.reviewed_at IS NULL OR (x.rejected IS FALSE AND cargo_phy.condition_removes(x.to_condition, x.from_condition)))
        AND ((x.needs_review AND x.reviewed_at IS NULL)
          OR (cargo_phy.condition_removes(x.to_condition, x.from_condition) AND (NOT x.needs_review OR x.rejected IS FALSE)))
        AND ($2='' OR l.shipment_id=$2)
        AND ($3='' OR EXISTS (SELECT 1 FROM cargo_phy.membership_entry e WHERE e.tenant_id=l.tenant_id AND e.consolidation_id=$3
          AND e.shipment_id=l.shipment_id AND e.ended_at IS NULL))
      ORDER BY x.recorded_at, x.lot_id, x.change_no LIMIT $4`, string(tenant), string(f.ShipmentID), string(f.ConsolidationID), f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.ConditionToSettle
	for rows.Next() {
		var shipment string
		var rowJSON []byte
		var review bool
		if err = rows.Scan(&shipment, &rowJSON, &review); err != nil {
			return nil, err
		}
		var x conditionChangeRow
		var lot struct {
			LotID string `json:"lot_id"`
		}
		if err = errors.Join(json.Unmarshal(rowJSON, &x), json.Unmarshal(rowJSON, &lot)); err != nil {
			return nil, err
		}
		c := x.change()
		if !review && !c.AwaitingClaim() { // a change not reviewed that adds nothing and needs no review is not pending
			continue
		}
		out = append(out, app.ConditionToSettle{LotID: phy.CargoLotID(lot.LotID), ShipmentID: phy.ShipmentID(shipment), Change: c, Review: review})
	}
	return out, rows.Err()
}

// UnstatedLoadLines lists the live load lines that state no combination (loaded before V2.139, no statement) on lots
// holding packs in two or more combinations, by execution and line (V2.139).
func (s LotStore) UnstatedLoadLines(ctx context.Context, tenant phy.TenantID, f app.ReopenedFilter) ([]app.UnstatedLoadLine, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT l.execution_id, l.line_no, l.consolidation_id, l.lot_id, l.shipment_id,
        l.packs - coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id=l.tenant_id AND r.execution_id=l.execution_id
          AND r.line_no=l.line_no), 0),
        (SELECT array_agg(p.condition ORDER BY array_position(ARRAY['GOOD','DAMAGED','OPENED','WET','DAMAGED+OPENED','DAMAGED+WET','OPENED+WET',
          'DAMAGED+OPENED+WET'], p.condition)) FROM cargo_phy.lot_condition_packs(l.tenant_id, l.lot_id) p WHERE p.packs > 0)
      FROM cargo_phy.load_line l
      WHERE l.tenant_id=$1 AND l.condition IS NULL
        AND NOT EXISTS (SELECT 1 FROM cargo_phy.load_line_condition s WHERE s.tenant_id=l.tenant_id AND s.execution_id=l.execution_id AND s.line_no=l.line_no)
        AND ($2='' OR l.shipment_id=$2) AND ($3='' OR l.consolidation_id=$3)
        AND l.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id=l.tenant_id AND r.execution_id=l.execution_id
          AND r.line_no=l.line_no), 0)
        AND (SELECT count(*) FROM cargo_phy.lot_condition_packs(l.tenant_id, l.lot_id) p WHERE p.packs > 0) > 1
        -- a closed lot takes no transfer: its old lines are not to be stated
        AND EXISTS (SELECT 1 FROM cargo_phy.cargo_lot c WHERE c.tenant_id=l.tenant_id AND c.lot_id=l.lot_id AND c.state <> 'CLOSED')
      ORDER BY l.execution_id, l.line_no LIMIT $4`, string(tenant), string(f.ShipmentID), string(f.ConsolidationID), f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.UnstatedLoadLine
	for rows.Next() {
		var x app.UnstatedLoadLine
		var execution, consolidation, lot, shipment string
		var conditions []string
		if err = rows.Scan(&execution, &x.LineNo, &consolidation, &lot, &shipment, &x.LivePacks, &conditions); err != nil {
			return nil, err
		}
		x.ExecutionID, x.ConsolidationID, x.LotID, x.ShipmentID = phy.LoadExecutionID(execution), phy.ConsolidationID(consolidation), phy.CargoLotID(lot),
			phy.ShipmentID(shipment)
		for _, c := range conditions {
			x.Conditions = append(x.Conditions, phy.Condition(c))
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// onBoardOnly is whether a change of packs on board was found after its execution left our hands; NULL for a change that
// names no line.
func onBoardOnly(x phy.ConditionChange) any {
	if !x.OnBoard() {
		return nil
	}
	return x.AfterHandOver
}

// LineCorrectionsToReview lists the corrections of load lines waiting for another person's review (V2.140), of one
// consolidation, else of one shipment, else of the tenant, the oldest first.
func (s LotStore) LineCorrectionsToReview(ctx context.Context, tenant phy.TenantID, f app.ReopenedFilter) ([]app.LineCorrectionToReview, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT k.execution_id, k.correction_no, k.line_no, l.consolidation_id, l.lot_id, l.shipment_id, k.packs, k.from_condition,
        k.to_condition, k.reason, k.recorded_by, k.recorded_at
      FROM cargo_phy.load_line_correction k JOIN cargo_phy.load_line l ON l.tenant_id=k.tenant_id AND l.execution_id=k.execution_id AND l.line_no=k.line_no
      WHERE k.tenant_id=$1 AND k.reviewed_at IS NULL AND ($2='' OR l.shipment_id=$2) AND ($3='' OR l.consolidation_id=$3)
      ORDER BY k.recorded_at, k.execution_id, k.correction_no LIMIT $4`, string(tenant), string(f.ShipmentID), string(f.ConsolidationID), f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.LineCorrectionToReview
	for rows.Next() {
		var x app.LineCorrectionToReview
		var execution, consolidation, lot, shipment, from, to string
		if err = rows.Scan(&execution, &x.CorrectionNo, &x.LineNo, &consolidation, &lot, &shipment, &x.Packs, &from, &to, &x.Reason, &x.RecordedBy,
			&x.RecordedAt); err != nil {
			return nil, err
		}
		x.ExecutionID, x.ConsolidationID, x.LotID, x.ShipmentID = phy.LoadExecutionID(execution), phy.ConsolidationID(consolidation), phy.CargoLotID(lot),
			phy.ShipmentID(shipment)
		x.From, x.To, x.RecordedAt = phy.Condition(from), phy.Condition(to), utc(x.RecordedAt)
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s LotStore) OpenDiscrepancies(ctx context.Context, tenant phy.TenantID, shipments []phy.ShipmentID) (int, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return 0, err
	}
	var n int
	err = q.QueryRow(ctx, `SELECT count(*) FROM cargo_phy.cargo_discrepancy d JOIN cargo_phy.cargo_lot l ON l.tenant_id=d.tenant_id AND l.lot_id=d.lot_id
      WHERE d.tenant_id=$1 AND l.shipment_id = ANY($2) AND d.resolved_at IS NULL`, string(tenant), ids(shipments)).Scan(&n)
	return n, err
}

func ids[T ~string](list []T) []string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = string(v)
	}
	return out
}

// Insert writes a new lot at revision 1 with its first receipt line. A lot of the shipment in force at the
// facility refuses it.
func (s LotStore) Insert(ctx context.Context, l *phy.CargoLot) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := l.State()
	e := st.Expected.Scope
	var revision int64
	err = q.QueryRow(ctx, `INSERT INTO cargo_phy.cargo_lot (tenant_id,lot_id,shipment_id,facility_location,facility_code,transport_mode,state,
        expected_ful_revision,expected_plan_version,expected_packs,expected_weight_unit,expected_gross_weight,expected_volume_unit,expected_volume)
      VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING revision`,
		string(st.TenantID), string(st.LotID), string(st.ShipmentID), st.Facility.Location.Code, st.Facility.Code, string(st.Mode), string(st.State),
		st.Expected.Revision, st.Expected.PlanVersion, e.Packs, string(e.GrossWeight.Unit), e.GrossWeight.Amount, orNull(string(e.Volume.Unit)),
		orNull(e.Volume.Amount)).Scan(&revision)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "cargo_lot_pkey":
			return 0, fmt.Errorf("%w: cargo lot %s", bentorepo.ErrAlreadyExists, st.LotID)
		case "cargo_lot_one_live":
			return 0, fmt.Errorf("%w: %s at %s %s", phy.ErrLotInForce, st.ShipmentID, st.Facility.Location.Code, st.Facility.Code)
		}
	}
	if err != nil {
		return 0, err
	}
	return revision, insertLotFacts(ctx, q, l)
}

// Save writes the lot's state and what was added or resolved since it was loaded, if the stored revision is
// still the expected one.
func (s LotStore) Save(ctx context.Context, l *phy.CargoLot, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := l.State()
	e := st.Expected.Scope
	// A reopen is written before the change of the lot it records, which the database checks against it.
	for _, x := range l.AddedReopens() {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.cargo_lot_reopen (tenant_id,lot_id,reopen_no,execution_id,rework_no,reversal_no,closed_by,closed_at,
            closed_entered_at,reopened_by,reopened_at,reopened_entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			string(st.TenantID), string(st.LotID), x.No, string(x.ExecutionID), x.ReworkNo, x.ReversalNo, x.ClosedBy, x.ClosedAt, x.ClosedEnteredAt,
			x.ReopenedBy, x.ReopenedAt, x.ReopenedEnteredAt); err != nil {
			return 0, err
		}
	}
	var revision int64
	err = q.QueryRow(ctx, `UPDATE cargo_phy.cargo_lot SET state=$3,expected_ful_revision=$4,expected_plan_version=$5,expected_packs=$6,
        expected_weight_unit=$7,expected_gross_weight=$8,expected_volume_unit=$9,expected_volume=$10,completed_by=$11,completed_at=$12,
        completed_entered_at=$13,closed_by=$14,closed_at=$15,closed_entered_at=$16,revision=revision+1,updated_at=now()
      WHERE tenant_id=$1 AND lot_id=$2 AND revision=$17 RETURNING revision`,
		string(st.TenantID), string(st.LotID), string(st.State), st.Expected.Revision, st.Expected.PlanVersion, e.Packs, string(e.GrossWeight.Unit),
		e.GrossWeight.Amount, orNull(string(e.Volume.Unit)), orNull(e.Volume.Amount), orNull(st.CompletedBy), orNull(st.CompletedAt),
		orNull(st.CompletedEnteredAt), orNull(st.ClosedBy), orNull(st.ClosedAt), orNull(st.ClosedEnteredAt), expected).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("%w: cargo lot %s", bentorepo.ErrConflict, st.LotID)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "cargo_lot_one_live" {
		// a closed lot opened again meets the lot the shipment has in force at the facility, received since
		return 0, fmt.Errorf("%w: %s at %s %s", phy.ErrLotInForce, st.ShipmentID, st.Facility.Location.Code, st.Facility.Code)
	}
	if err != nil {
		return 0, err
	}
	return revision, insertLotFacts(ctx, q, l)
}

func insertLotFacts(ctx context.Context, q bentopg.Executor, l *phy.CargoLot) error {
	st := l.State()
	tenant, lot := string(st.TenantID), string(st.LotID)
	lines, measurements, screenings, discrepancies, resolved := l.Added()
	// a transfer out is written before the DERIVED measurement naming it (and before the new lot's line, which the
	// caller inserts after this lot is saved)
	for _, x := range l.AddedTransfers() {
		ev := x.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.lot_transfer (tenant_id,lot_id,transfer_no,to_lot_id,to_shipment_id,packs,label_reference,
            evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,transferred_by,transferred_at,entered_at,damaged_packs,damaged_condition,package_type,
            receipt_lines,measurement_no,screening_no,operation_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
			tenant, lot, x.No, string(x.ToLotID), string(x.ToShipmentID), x.Packs, x.LabelReference, ev.Source, ev.Reference, orNull(ev.SHA256),
			ev.OccurredAt, x.By, x.At, x.EnteredAt, x.Damaged, orNull(string(x.DamagedCondition)), x.PackageType, x.ReceiptLines, orNull(x.MeasurementNo),
			orNull(x.ScreeningNo), orNull(x.OperationID)); err != nil {
			return err
		}
		for _, p := range x.Conditions { // since V2.139, by combination
			if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.lot_transfer_condition (tenant_id,lot_id,transfer_no,condition,packs) VALUES ($1,$2,$3,$4,$5)`,
				tenant, lot, x.No, string(p.Condition), p.Packs); err != nil {
				return err
			}
		}
	}
	for _, x := range lines {
		ev := x.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.receipt_line (tenant_id,lot_id,line_no,packs,package_type,condition,evidence_source,
            evidence_reference,evidence_sha256,evidence_occurred_at,received_by,received_at,entered_at,transfer_lot_id,transfer_no,transfer_whole)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			tenant, lot, x.No, x.Packs, x.PackageType, string(x.Condition), ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, x.By, x.At,
			x.EnteredAt, orNull(string(x.TransferFrom)), orNull(x.TransferNo), wholeOrNull(x)); err != nil {
			return err
		}
	}
	for _, x := range measurements {
		ev := x.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,volume_unit,
            volume,method,evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,measured_by,measured_at,entered_at,transfer_no,
            receipt_lines) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
			tenant, lot, x.No, string(x.GrossWeight.Unit), x.GrossWeight.Amount, orNull(string(x.Volume.Unit)), orNull(x.Volume.Amount), string(x.Method),
			ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, x.By, x.At, x.EnteredAt, orNull(x.TransferNo), x.ReceiptLines); err != nil {
			return err
		}
		for i, g := range x.Groups {
			if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.measurement_package_group (tenant_id,lot_id,version_no,group_no,package_count,package_type,
                length_mm,width_mm,height_mm) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				tenant, lot, x.No, i+1, g.Count, g.PackageType, g.LengthMM, g.WidthMM, g.HeightMM); err != nil {
				return err
			}
		}
	}
	for _, x := range screenings {
		ev := x.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.screening_result (tenant_id,lot_id,result_no,outcome,screener,method,screening_reference,
            evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,recorded_by,recorded_at,entered_at,inherited_from_lot_id,
            inherited_from_no) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			tenant, lot, x.No, string(x.Outcome), x.Screener, x.Method, x.Reference, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt,
			x.By, x.At, x.EnteredAt, orNull(string(x.InheritedFromLot)), orNull(x.InheritedFromNo)); err != nil {
			return err
		}
	}
	for _, x := range l.AddedDangerousGoods() { // V2.175
		ev := x.Evidence
		items, err := json.Marshal(dangerousGoodsItemsOf(x.Items))
		if err != nil {
			return err
		}
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.dangerous_goods_record (tenant_id,lot_id,record_no,items,evidence_source,evidence_reference,
            evidence_sha256,evidence_occurred_at,recorded_by,recorded_at,entered_at,inherited_from_lot_id,inherited_from_no)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			tenant, lot, x.No, items, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, x.By, x.At, x.EnteredAt, orNull(string(x.InheritedFromLot)),
			orNull(x.InheritedFromNo)); err != nil {
			return err
		}
	}
	for _, x := range discrepancies {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.cargo_discrepancy (tenant_id,lot_id,discrepancy_no,kind,expected_amount,observed_amount,unit,
            raised_at,entered_at,resolution,resolution_reference,resolution_text,resolved_by,resolved_at,resolution_entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			tenant, lot, x.No, string(x.Kind), x.Expected, x.Observed, x.Unit, x.RaisedAt, x.EnteredAt, orNull(string(x.Resolution)),
			orNull(x.Reference), orNull(x.Text), orNull(x.ResolvedBy), orNull(x.ResolvedAt), orNull(x.ResolutionEnteredAt)); err != nil {
			return err
		}
	}
	for _, x := range resolved {
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.cargo_discrepancy SET resolution=$4,resolution_reference=$5,resolution_text=$6,resolved_by=$7,
            resolved_at=$8,resolution_entered_at=$9 WHERE tenant_id=$1 AND lot_id=$2 AND discrepancy_no=$3 AND resolved_at IS NULL`,
			tenant, lot, x.No, string(x.Resolution), orNull(x.Reference), orNull(x.Text), x.ResolvedBy, x.ResolvedAt, x.ResolutionEnteredAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: discrepancy %d of lot %s", bentorepo.ErrConflict, x.No, lot)
		}
	}
	// changes of condition (V2.138): new ones, then the review or claim decision of stored ones
	added, settled := l.AddedConditionChanges()
	for _, x := range added {
		ev := x.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,
            evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,recorded_by,recorded_at,entered_at,execution_id,line_no,
            found_after_handover) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
			tenant, lot, x.No, x.Packs, string(x.From), string(x.To), x.FoundAt, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, x.By, x.At,
			x.EnteredAt, orNull(string(x.ExecutionID)), orNull(x.LineNo), onBoardOnly(x)); err != nil {
			return err
		}
		settled = append(settled, x) // a change reviewed or decided in the command that recorded it (none does now) is written as settled
	}
	for _, x := range settled {
		if x.ReviewedAt.IsZero() && x.ClaimAt.IsZero() {
			continue
		}
		var reviewedBy, reviewedAt, reviewEntered, rejected, note any
		if !x.ReviewedAt.IsZero() {
			reviewedBy, reviewedAt, reviewEntered, rejected, note = x.ReviewedBy, x.ReviewedAt, x.ReviewEnteredAt, x.Rejected, orNull(x.ReviewNote)
		}
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.lot_condition_change SET reviewed_by=coalesce(reviewed_by,$4),reviewed_at=coalesce(reviewed_at,$5),
            review_entered_at=coalesce(review_entered_at,$6),rejected=coalesce(rejected,$7),review_note=coalesce(review_note,$8),
            claim_decision=$9,claim_reference=$10,claim_note=$11,claim_by=$12,claim_at=$13,claim_entered_at=$14
            WHERE tenant_id=$1 AND lot_id=$2 AND change_no=$3`, tenant, lot, x.No, reviewedBy, reviewedAt, reviewEntered, rejected, note,
			orNull(x.ClaimDecision), orNull(x.ClaimReference), orNull(x.ClaimNote), orNull(x.ClaimBy), orNull(x.ClaimAt), orNull(x.ClaimEnteredAt))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: change of condition %d of lot %s", bentorepo.ErrConflict, x.No, lot)
		}
	}
	return nil
}

// wholeOrNull is a transfer line's transfer_whole, NULL for a physical receipt.
func wholeOrNull(x phy.ReceiptLine) any {
	if !x.Transferred() {
		return nil
	}
	return x.TransferWhole
}
