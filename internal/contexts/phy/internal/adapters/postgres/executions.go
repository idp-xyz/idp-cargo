package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	app "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// ExecutionStore loads and writes load executions. Load locks the execution row FOR UPDATE.
type ExecutionStore struct{ DB *bentopg.DB }

var _ app.ExecutionStore = ExecutionStore{}

type executionRow struct {
	ConsolidationID         string    `json:"consolidation_id"`
	Kind                    string    `json:"kind"`
	TransportMode           string    `json:"transport_mode"`
	FacilityLocation        string    `json:"facility_location"`
	FacilityCode            string    `json:"facility_code"`
	LoadUnitNo              int       `json:"load_unit_no"`
	State                   string    `json:"state"`
	OpenedBy                string    `json:"opened_by"`
	OpenedAt                time.Time `json:"opened_at"`
	OpenedEnteredAt         time.Time `json:"opened_entered_at"`
	StartedBy               string    `json:"started_by"`
	StartedAt               time.Time `json:"started_at"`
	StartedEnteredAt        time.Time `json:"started_entered_at"`
	CancelledBy             string    `json:"cancelled_by"`
	CancelledAt             time.Time `json:"cancelled_at"`
	CancelEnteredAt         time.Time `json:"cancelled_entered_at"`
	CancelReason            string    `json:"cancel_reason"`
	ClosedBy                string    `json:"closed_by"`
	ClosedAt                time.Time `json:"closed_at"`
	ClosedEnteredAt         time.Time `json:"closed_entered_at"`
	CloseEvidenceSource     string    `json:"close_evidence_source"`
	CloseEvidenceReference  string    `json:"close_evidence_reference"`
	CloseEvidenceSHA256     string    `json:"close_evidence_sha256"`
	CloseEvidenceOccurredAt time.Time `json:"close_evidence_occurred_at"`
	Revision                int64     `json:"revision"`
	// Corrections are the corrections of what its lines hold by combination (V2.140)
	Corrections []correctionRow `json:"corrections"`
}

type correctionRow struct {
	CorrectionNo    int        `json:"correction_no"`
	LineNo          int        `json:"line_no"`
	Packs           int64      `json:"packs"`
	From            string     `json:"from_condition"`
	To              string     `json:"to_condition"`
	Reason          string     `json:"reason"`
	RecordedBy      string     `json:"recorded_by"`
	RecordedAt      time.Time  `json:"recorded_at"`
	EnteredAt       time.Time  `json:"entered_at"`
	ReviewedBy      *string    `json:"reviewed_by"`
	ReviewedAt      *time.Time `json:"reviewed_at"`
	ReviewEnteredAt *time.Time `json:"review_entered_at"`
	Rejected        *bool      `json:"rejected"`
	ReviewNote      *string    `json:"review_note"`
}

// allotmentRow is a load_line_allotment row (V2.141).
type allotmentRow struct {
	MeasurementNo   int       `json:"measurement_no"`
	Cause           string    `json:"cause"`
	GrossWeightUnit string    `json:"gross_weight_unit"`
	GrossWeight     int64     `json:"gross_weight"`
	VolumeUnit      *string   `json:"volume_unit"`
	Volume          *int64    `json:"volume"`
	ReversalsSeen   int       `json:"reversals_seen"`
	AllottedAt      time.Time `json:"allotted_at"`
	EnteredAt       time.Time `json:"entered_at"`
}

// conditionCountRow is packs of a combination, of a line on board or taken off it by a reversal (V2.140).
type conditionCountRow struct {
	Condition string `json:"condition"`
	Packs     int64  `json:"packs"`
}

func conditionCounts(rows []conditionCountRow) []phy.ConditionCount {
	var out []phy.ConditionCount
	for _, r := range rows {
		out = append(out, phy.ConditionCount{Condition: phy.Condition(r.Condition), Packs: r.Packs})
	}
	return out
}

type loadLineRow struct {
	evidenceRow
	LineNo          int     `json:"line_no"`
	ShipmentID      string  `json:"shipment_id"`
	LotID           string  `json:"lot_id"`
	EntryNo         int     `json:"entry_no"`
	Packs           int64   `json:"packs"`
	GrossWeightUnit string  `json:"gross_weight_unit"`
	GrossWeight     int64   `json:"gross_weight"`
	VolumeUnit      string  `json:"volume_unit"`
	Volume          int64   `json:"volume"`
	Basis           string  `json:"basis"`
	MeasurementNo   int     `json:"measurement_no"`
	Condition       *string `json:"condition"` // since V2.139: the combination the line was loaded in
	// Conditions are the line's packs on board by combination (V2.140; cargo_phy.load_line_conditions)
	Conditions []conditionCountRow `json:"conditions"`
	// Allotments are the line's re-apportionments, in order (V2.141)
	Allotments     []allotmentRow `json:"allotments"`
	StatedBy       *string        `json:"condition_stated_by"`
	StatedAt       *time.Time     `json:"condition_stated_at"`
	StateEnteredAt *time.Time     `json:"condition_state_entered_at"`
	StatedPacks    *int64         `json:"condition_stated_packs"`
	LoadedBy       string         `json:"loaded_by"`
	LoadedAt       time.Time      `json:"loaded_at"`
	EnteredAt      time.Time      `json:"entered_at"`
}

type reversalRow struct {
	evidenceRow
	ReversalNo  int                `json:"reversal_no"`
	LineNo      int                `json:"line_no"`
	Packs       int64              `json:"packs"`
	GrossWeight int64              `json:"gross_weight"`
	Volume      *int64             `json:"volume"`
	Weighed     *int64             `json:"weighed_weight"`
	Reason      string             `json:"reason"`
	ReversedBy  string             `json:"reversed_by"`
	ReversedAt  time.Time          `json:"reversed_at"`
	EnteredAt   time.Time          `json:"entered_at"`
	Unload      *unloadWeighingRow `json:"unload"` // the whole of a ULD's line unloaded, weighed against its weight (V2.122)
	// Conditions are the packs it took off its line by combination (V2.140)
	Conditions []conditionCountRow `json:"conditions"`
}

type unloadWeighingRow struct {
	ExpectedG       int64     `json:"expected_g"`
	WeighedG        int64     `json:"weighed_g"`
	ToleranceBP     int64     `json:"tolerance_bp"`
	FloorKg         int64     `json:"tolerance_floor_kg"`
	SettingsVersion int       `json:"settings_version"`
	ToleranceG      int64     `json:"tolerance_g"`
	Estimated       bool      `json:"estimated"`
	Variance        bool      `json:"variance"`
	AcceptedBy      string    `json:"accepted_by"`
	AcceptedAt      time.Time `json:"accepted_at"`
	AcceptEnteredAt time.Time `json:"accept_entered_at"`
	AcceptReason    string    `json:"accept_reason"`
}

type holdRow struct {
	evidenceRow
	HoldNo                    int       `json:"hold_no"`
	Reason                    string    `json:"reason"`
	LotID                     string    `json:"lot_id"`
	HoldText                  string    `json:"hold_text"`
	PlacedBy                  string    `json:"placed_by"`
	PlacedAt                  time.Time `json:"placed_at"`
	EnteredAt                 time.Time `json:"entered_at"`
	ReleaseEvidenceSource     string    `json:"release_evidence_source"`
	ReleaseEvidenceReference  string    `json:"release_evidence_reference"`
	ReleaseEvidenceSHA256     string    `json:"release_evidence_sha256"`
	ReleaseEvidenceOccurredAt time.Time `json:"release_evidence_occurred_at"`
	ReleasedBy                string    `json:"released_by"`
	ReleasedAt                time.Time `json:"released_at"`
	ReleaseEnteredAt          time.Time `json:"release_entered_at"`
}

type carrierRow struct {
	evidenceRow
	EvidenceNo      int       `json:"evidence_no"`
	Fact            string    `json:"fact"`
	ShipmentID      string    `json:"shipment_id"`
	Pieces          int64     `json:"pieces"`
	GrossWeightUnit string    `json:"gross_weight_unit"`
	GrossWeight     int64     `json:"gross_weight"`
	TransportRef    string    `json:"transport_ref"`
	RecordedBy      string    `json:"recorded_by"`
	RecordedAt      time.Time `json:"recorded_at"`
	EnteredAt       time.Time `json:"entered_at"`
}

type reworkRow struct {
	ReworkNo         int       `json:"rework_no"`
	Reason           string    `json:"reason"`
	AskedBy          string    `json:"asked_by"`
	AskedAt          time.Time `json:"asked_at"`
	AskedEnteredAt   time.Time `json:"asked_entered_at"`
	SealSource       string    `json:"broken_seal_source"`
	SealReference    string    `json:"broken_seal_reference"`
	SealSHA256       string    `json:"broken_seal_sha256"`
	SealOccurredAt   time.Time `json:"broken_seal_occurred_at"`
	SealedBy         string    `json:"broken_sealed_by"`
	SealedAt         time.Time `json:"broken_sealed_at"`
	SealedEnteredAt  time.Time `json:"broken_sealed_entered_at"`
	EndedKind        string    `json:"ended_kind"`
	EndedBy          string    `json:"ended_by"`
	EndedAt          time.Time `json:"ended_at"`
	EndedEnteredAt   time.Time `json:"ended_entered_at"`
	NewSealReference string    `json:"new_seal_reference"`
}

type loadingDiscrepancyRow struct {
	DiscrepancyNo       int       `json:"discrepancy_no"`
	Kind                string    `json:"kind"`
	EvidenceNo          int       `json:"evidence_no"`
	ShipmentID          string    `json:"shipment_id"`
	ExpectedPieces      int64     `json:"expected_pieces"`
	ObservedPieces      int64     `json:"observed_pieces"`
	RaisedAt            time.Time `json:"raised_at"`
	EnteredAt           time.Time `json:"entered_at"`
	Resolution          string    `json:"resolution"`
	ResolutionReference string    `json:"resolution_reference"`
	ResolutionText      string    `json:"resolution_text"`
	ResolvedBy          string    `json:"resolved_by"`
	ResolvedAt          time.Time `json:"resolved_at"`
	ResolutionEnteredAt time.Time `json:"resolution_entered_at"`
}

const conditionOrder = `ARRAY['GOOD','DAMAGED','OPENED','WET','DAMAGED+OPENED','DAMAGED+WET','OPENED+WET','DAMAGED+OPENED+WET']`

// a line's statement (V2.139) is one or more rows written together since V2.140: its author and times, and the packs
// stated in all; its packs on board by combination come from cargo_phy.load_line_conditions
const executionSelect = `SELECT to_jsonb(x) || jsonb_build_object('corrections', (SELECT coalesce(json_agg(k ORDER BY k.correction_no), '[]')
      FROM cargo_phy.load_line_correction k WHERE k.tenant_id=x.tenant_id AND k.execution_id=x.execution_id)),
    (SELECT coalesce(json_agg(to_jsonb(c) || jsonb_build_object('condition_stated_by', s.stated_by, 'condition_stated_at', s.stated_at,
        'condition_state_entered_at', s.entered_at, 'condition_stated_packs', s.packs, 'conditions', (SELECT coalesce(json_agg(
          json_build_object('condition', k.condition, 'packs', k.packs) ORDER BY array_position(` + conditionOrder + `, k.condition)), '[]')
          FROM cargo_phy.load_line_conditions(c.tenant_id, c.execution_id, c.line_no) k), 'allotments', (SELECT coalesce(json_agg(a
          ORDER BY a.allotment_no), '[]') FROM cargo_phy.load_line_allotment a WHERE a.tenant_id=c.tenant_id AND a.execution_id=c.execution_id
          AND a.line_no=c.line_no)) ORDER BY c.line_no), '[]')
      FROM cargo_phy.load_line c LEFT JOIN LATERAL (SELECT min(s.stated_by) AS stated_by, min(s.stated_at) AS stated_at, min(s.entered_at) AS entered_at,
        sum(s.packs)::bigint AS packs FROM cargo_phy.load_line_condition s WHERE s.tenant_id=c.tenant_id AND s.execution_id=c.execution_id
        AND s.line_no=c.line_no) s ON true WHERE c.tenant_id=x.tenant_id AND c.execution_id=x.execution_id),
    (SELECT coalesce(json_agg(to_jsonb(c) || jsonb_build_object('unload', (SELECT to_jsonb(u) FROM cargo_phy.build_up_unload_weighing u
        WHERE u.tenant_id=c.tenant_id AND u.execution_id=c.execution_id AND u.reversal_no=c.reversal_no), 'conditions', (SELECT coalesce(json_agg(
          json_build_object('condition', k.condition, 'packs', k.packs) ORDER BY array_position(` + conditionOrder + `, k.condition)), '[]')
          FROM cargo_phy.reversal_line_condition k WHERE k.tenant_id=c.tenant_id AND k.execution_id=c.execution_id AND k.reversal_no=c.reversal_no))
        ORDER BY c.reversal_no), '[]')
      FROM cargo_phy.reversal_line c WHERE c.tenant_id=x.tenant_id AND c.execution_id=x.execution_id),
    (SELECT coalesce(json_agg(c ORDER BY c.hold_no), '[]') FROM cargo_phy.hold_entry c WHERE c.tenant_id=x.tenant_id AND c.execution_id=x.execution_id),
    (SELECT coalesce(json_agg(c ORDER BY c.evidence_no), '[]') FROM cargo_phy.carrier_load_evidence c
      WHERE c.tenant_id=x.tenant_id AND c.execution_id=x.execution_id),
    (SELECT coalesce(json_agg(c ORDER BY c.discrepancy_no), '[]') FROM cargo_phy.loading_discrepancy c
      WHERE c.tenant_id=x.tenant_id AND c.execution_id=x.execution_id),
    (SELECT coalesce(json_agg(c ORDER BY c.rework_no), '[]') FROM cargo_phy.stuffing_rework c WHERE c.tenant_id=x.tenant_id AND c.execution_id=x.execution_id)
  FROM cargo_phy.load_execution x WHERE x.tenant_id=$1 AND x.execution_id=$2`

// writeReversalConditions writes the packs a reversal took off its line by combination (V2.140). Where nothing is to be
// named (the whole line, or a line of one combination) the database has written them itself with the reversal
// (reversal_line_takes_off): those must be the domain's, or the save fails (the V2.140 review's L2); else the domain's
// are written.
func writeReversalConditions(ctx context.Context, q bentopg.Executor, tenant, id string, r phy.Reversal) error {
	rows, err := q.Query(ctx, `SELECT condition, packs FROM cargo_phy.reversal_line_condition WHERE tenant_id=$1 AND execution_id=$2 AND reversal_no=$3`,
		tenant, id, r.No)
	if err != nil {
		return err
	}
	written := map[phy.Condition]int64{}
	for rows.Next() {
		var c string
		var n int64
		if err = rows.Scan(&c, &n); err != nil {
			rows.Close()
			return err
		}
		written[phy.Condition(c)] = n
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if len(written) > 0 {
		same := len(written) == len(r.Conditions)
		for _, p := range r.Conditions {
			same = same && written[p.Condition] == p.Packs
		}
		if !same {
			return fmt.Errorf("%w: reversal %d of %s takes %v off its line, the database %v", bentorepo.ErrConflict, r.No, id, r.Conditions, written)
		}
		return nil
	}
	for _, p := range r.Conditions {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.reversal_line_condition (tenant_id,execution_id,reversal_no,condition,packs)
            VALUES ($1,$2,$3,$4,$5)`, tenant, id, r.No, string(p.Condition), p.Packs); err != nil {
			return err
		}
	}
	return nil
}

func readExecution(ctx context.Context, q queryRower, tenant phy.TenantID, id phy.LoadExecutionID) (*phy.LoadExecution, int64, error) {
	var rootJSON, lineJSON, reversalJSON, holdJSON, carrierJSON, discrepancyJSON, reworkJSON []byte
	err := q.QueryRow(ctx, executionSelect, string(tenant), string(id)).Scan(&rootJSON, &lineJSON, &reversalJSON, &holdJSON, &carrierJSON, &discrepancyJSON,
		&reworkJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: load execution %s", bentorepo.ErrNotFound, id)
	}
	if err != nil {
		return nil, 0, err
	}
	var root executionRow
	var lines []loadLineRow
	var reversals []reversalRow
	var holds []holdRow
	var carrier []carrierRow
	var discrepancies []loadingDiscrepancyRow
	var reworks []reworkRow
	if err = errors.Join(json.Unmarshal(rootJSON, &root), json.Unmarshal(lineJSON, &lines), json.Unmarshal(reversalJSON, &reversals),
		json.Unmarshal(holdJSON, &holds), json.Unmarshal(carrierJSON, &carrier), json.Unmarshal(discrepancyJSON, &discrepancies),
		json.Unmarshal(reworkJSON, &reworks)); err != nil {
		return nil, 0, err
	}
	st := phy.LoadExecutionState{TenantID: tenant, ExecutionID: id, ConsolidationID: phy.ConsolidationID(root.ConsolidationID),
		Kind: phy.ExecutionKind(root.Kind), Mode: phy.Mode(root.TransportMode),
		Facility: phy.Facility{Location: unlocode(root.FacilityLocation), Code: root.FacilityCode}, LoadUnitNo: root.LoadUnitNo,
		State:    phy.ExecutionState(root.State),
		OpenedBy: root.OpenedBy, OpenedAt: utc(root.OpenedAt), OpenedEnteredAt: utc(root.OpenedEnteredAt),
		CancelledBy: root.CancelledBy, CancelledAt: utc(root.CancelledAt), CancelEnteredAt: utc(root.CancelEnteredAt), CancelReason: root.CancelReason,
		StartedBy: root.StartedBy, StartedAt: utc(root.StartedAt), StartedEnteredAt: utc(root.StartedEnteredAt),
		ClosedBy: root.ClosedBy, ClosedAt: utc(root.ClosedAt), ClosedEnteredAt: utc(root.ClosedEnteredAt),
		CloseEvidence: phy.Evidence{Source: root.CloseEvidenceSource, Reference: root.CloseEvidenceReference, SHA256: root.CloseEvidenceSHA256,
			OccurredAt: utc(root.CloseEvidenceOccurredAt)}}
	for _, x := range reworks {
		st.Reworks = append(st.Reworks, phy.Rework{No: x.ReworkNo, Reason: x.Reason, AskedBy: x.AskedBy, AskedAt: utc(x.AskedAt),
			AskedEnteredAt: utc(x.AskedEnteredAt), BrokenSeal: phy.Evidence{Source: x.SealSource, Reference: x.SealReference, SHA256: x.SealSHA256,
				OccurredAt: utc(x.SealOccurredAt)}, BrokenSealedBy: x.SealedBy, BrokenSealedAt: utc(x.SealedAt), BrokenSealedEnteredAt: utc(x.SealedEnteredAt),
			End: phy.ReworkEnd(x.EndedKind), EndedBy: x.EndedBy, EndedAt: utc(x.EndedAt), EndedEnteredAt: utc(x.EndedEnteredAt), NewSeal: x.NewSealReference})
	}
	for _, x := range lines {
		st.Lines = append(st.Lines, phy.LoadLine{No: x.LineNo, ShipmentID: phy.ShipmentID(x.ShipmentID), LotID: phy.CargoLotID(x.LotID),
			EntryNo: x.EntryNo, Packs: x.Packs, GrossWeight: quantity(x.GrossWeightUnit, x.GrossWeight), Volume: quantity(x.VolumeUnit, x.Volume),
			Basis: phy.Basis(x.Basis), MeasurementNo: x.MeasurementNo, Evidence: x.evidence(), By: x.LoadedBy, At: utc(x.LoadedAt),
			EnteredAt: utc(x.EnteredAt), Condition: phy.Condition(deref(x.Condition)), ConditionStatedBy: deref(x.StatedBy),
			ConditionStatedAt: utc(deref(x.StatedAt)), ConditionStateEnteredAt: utc(deref(x.StateEnteredAt)), ConditionStatedPacks: deref(x.StatedPacks),
			Conditions: conditionCounts(x.Conditions)})
		// re-apportioned (V2.141): the figure in force is the last allotment's; what the line was loaded at is kept beside
		if l := &st.Lines[len(st.Lines)-1]; len(x.Allotments) > 0 {
			l.LoadedGrossWeight, l.LoadedVolume, l.LoadedMeasurementNo = l.GrossWeight, l.Volume, l.MeasurementNo
			for _, a := range x.Allotments {
				l.Allotments = append(l.Allotments, phy.LineAllotment{MeasurementNo: a.MeasurementNo, Cause: a.Cause, GrossWeight: quantity(a.GrossWeightUnit, a.GrossWeight),
					Volume: quantity(deref(a.VolumeUnit), deref(a.Volume)), ReversalsSeen: a.ReversalsSeen, At: utc(a.AllottedAt), EnteredAt: utc(a.EnteredAt)})
			}
			last := l.Allotments[len(l.Allotments)-1]
			l.GrossWeight, l.Volume, l.MeasurementNo = last.GrossWeight, last.Volume, last.MeasurementNo
		}
	}
	for _, k := range root.Corrections {
		st.Corrections = append(st.Corrections, phy.LineCorrection{No: k.CorrectionNo, LineNo: k.LineNo, Packs: k.Packs, From: phy.Condition(k.From),
			To: phy.Condition(k.To), Reason: k.Reason, By: k.RecordedBy, At: utc(k.RecordedAt), EnteredAt: utc(k.EnteredAt), ReviewedBy: deref(k.ReviewedBy),
			ReviewedAt: utc(deref(k.ReviewedAt)), ReviewEnteredAt: utc(deref(k.ReviewEnteredAt)), Rejected: deref(k.Rejected), ReviewNote: deref(k.ReviewNote)})
	}
	// a reversal's amounts are in the units its line carried when it was made (the V2.141 review's M1): those of the
	// line's last allotment that saw fewer reversals than its number, else those the line was loaded with
	unitsThen := func(lineNo, reversalNo int) (weight, volume string) {
		if lineNo < 1 || lineNo > len(st.Lines) {
			return "", ""
		}
		l := st.Lines[lineNo-1]
		w, v, _ := l.Loaded()
		for _, a := range l.Allotments {
			if a.ReversalsSeen < reversalNo {
				w, v = a.GrossWeight, a.Volume
			}
		}
		return string(w.Unit), string(v.Unit)
	}
	for _, x := range reversals {
		weightUnit, volumeUnit := unitsThen(x.LineNo, x.ReversalNo)
		weights, volumes := map[int]string{x.LineNo: weightUnit}, map[int]string{x.LineNo: volumeUnit}
		r := phy.Reversal{No: x.ReversalNo, LineNo: x.LineNo, Packs: x.Packs, GrossWeight: quantity(weights[x.LineNo], x.GrossWeight),
			Reason: phy.ReversalReason(x.Reason), Evidence: x.evidence(), By: x.ReversedBy, At: utc(x.ReversedAt), EnteredAt: utc(x.EnteredAt),
			Conditions: conditionCounts(x.Conditions)}
		if x.Volume != nil {
			r.Volume = quantity(volumes[x.LineNo], *x.Volume)
		}
		if x.Weighed != nil {
			r.Weighed = quantity(weights[x.LineNo], *x.Weighed)
		}
		if u := x.Unload; u != nil {
			r.Weighing = phy.UnloadWeighing{ExpectedGrams: u.ExpectedG, WeighedGrams: u.WeighedG, ToleranceGrams: u.ToleranceG, ToleranceBP: u.ToleranceBP,
				FloorKg: u.FloorKg, SettingsVersion: u.SettingsVersion, Estimated: u.Estimated, Variance: u.Variance, AcceptedBy: u.AcceptedBy,
				AcceptedAt: utc(u.AcceptedAt), AcceptEnteredAt: utc(u.AcceptEnteredAt), AcceptReason: u.AcceptReason}
		}
		st.Reversals = append(st.Reversals, r)
	}
	for _, x := range holds {
		st.Holds = append(st.Holds, phy.Hold{No: x.HoldNo, Reason: phy.HoldReason(x.Reason), LotID: phy.CargoLotID(x.LotID), Text: x.HoldText,
			Evidence: x.evidence(), By: x.PlacedBy, At: utc(x.PlacedAt), EnteredAt: utc(x.EnteredAt),
			ReleaseEvidence: phy.Evidence{Source: x.ReleaseEvidenceSource, Reference: x.ReleaseEvidenceReference, SHA256: x.ReleaseEvidenceSHA256,
				OccurredAt: utc(x.ReleaseEvidenceOccurredAt)},
			ReleasedBy: x.ReleasedBy, ReleasedAt: utc(x.ReleasedAt), ReleaseEnteredAt: utc(x.ReleaseEnteredAt)})
	}
	for _, x := range carrier {
		st.CarrierEvidence = append(st.CarrierEvidence, phy.CarrierEvidence{No: x.EvidenceNo, Fact: phy.CarrierFact(x.Fact),
			ShipmentID: phy.ShipmentID(x.ShipmentID), Pieces: x.Pieces, GrossWeight: quantity(x.GrossWeightUnit, x.GrossWeight),
			Transport: x.TransportRef, Evidence: x.evidence(), By: x.RecordedBy, At: utc(x.RecordedAt), EnteredAt: utc(x.EnteredAt)})
	}
	for _, x := range discrepancies {
		st.Discrepancies = append(st.Discrepancies, phy.LoadingDiscrepancy{No: x.DiscrepancyNo, Kind: phy.LoadingDiscrepancyKind(x.Kind),
			EvidenceNo: x.EvidenceNo, ShipmentID: phy.ShipmentID(x.ShipmentID), Expected: x.ExpectedPieces, Observed: x.ObservedPieces,
			RaisedAt: utc(x.RaisedAt), EnteredAt: utc(x.EnteredAt), Resolution: phy.Resolution(x.Resolution), Reference: x.ResolutionReference,
			Text: x.ResolutionText, ResolvedBy: x.ResolvedBy, ResolvedAt: utc(x.ResolvedAt), ResolutionEnteredAt: utc(x.ResolutionEnteredAt)})
	}
	if err = readBuildUp(ctx, q, &st); err != nil {
		return nil, 0, err
	}
	x, err := phy.RestoreLoadExecution(st)
	return x, root.Revision, err
}

func (s ExecutionStore) Consolidation(ctx context.Context, tenant phy.TenantID, id phy.LoadExecutionID) (phy.ConsolidationID, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return "", err
	}
	var c string
	err = q.QueryRow(ctx, `SELECT consolidation_id FROM cargo_phy.load_execution WHERE tenant_id=$1 AND execution_id=$2`, string(tenant), string(id)).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("%w: load execution %s", bentorepo.ErrNotFound, id)
	}
	return phy.ConsolidationID(c), err
}

func (s ExecutionStore) Load(ctx context.Context, tenant phy.TenantID, id phy.LoadExecutionID) (*phy.LoadExecution, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var one int
	err = q.QueryRow(ctx, `SELECT 1 FROM cargo_phy.load_execution WHERE tenant_id=$1 AND execution_id=$2 FOR UPDATE`, string(tenant), string(id)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: load execution %s", bentorepo.ErrNotFound, id)
	}
	if err != nil {
		return nil, 0, err
	}
	return readExecution(ctx, q, tenant, id)
}

func (s ExecutionStore) Read(ctx context.Context, tenant phy.TenantID, id phy.LoadExecutionID) (*phy.LoadExecution, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return readExecution(ctx, q, tenant, id)
}

// UnitUses returns, by load unit, the stuffing opened on each of a consolidation's units that is not cancelled: a
// stuffing given up leaves its unit without one.
func (s ExecutionStore) UnitUses(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) (map[int]app.UnitUse, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT load_unit_no, execution_id, state, revision FROM cargo_phy.load_execution
      WHERE tenant_id=$1 AND consolidation_id=$2 AND load_unit_no IS NOT NULL AND state <> 'CANCELLED'`, string(tenant), string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]app.UnitUse{}
	for rows.Next() {
		var no int
		var execution, state string
		var revision int64
		if err = rows.Scan(&no, &execution, &state, &revision); err != nil {
			return nil, err
		}
		out[no] = app.UnitUse{ExecutionID: phy.LoadExecutionID(execution), State: phy.ExecutionState(state), Revision: revision}
	}
	return out, rows.Err()
}

// LastCancellations returns, by load unit, the business time of the latest cancellation of a stuffing of the unit.
func (s ExecutionStore) LastCancellations(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) (map[int]time.Time, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT load_unit_no, max(cancelled_at) FROM cargo_phy.load_execution
      WHERE tenant_id=$1 AND consolidation_id=$2 AND load_unit_no IS NOT NULL AND state = 'CANCELLED' GROUP BY load_unit_no`, string(tenant), string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]time.Time{}
	for rows.Next() {
		var no int
		var at time.Time
		if err = rows.Scan(&no, &at); err != nil {
			return nil, err
		}
		out[no] = at.UTC()
	}
	return out, rows.Err()
}

// ByConsolidation reads a consolidation's executions, by execution id.
func (s ExecutionStore) ByConsolidation(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) ([]app.ExecutionRead, error) {
	return s.list(ctx, tenant, `SELECT execution_id FROM cargo_phy.load_execution WHERE tenant_id=$1 AND consolidation_id=$2 ORDER BY execution_id`, string(id))
}

// ByShipment reads the executions with load lines of a shipment, by execution id.
func (s ExecutionStore) ByShipment(ctx context.Context, tenant phy.TenantID, shipment phy.ShipmentID) ([]app.ExecutionRead, error) {
	return s.list(ctx, tenant, `SELECT DISTINCT execution_id FROM cargo_phy.load_line WHERE tenant_id=$1 AND shipment_id=$2 ORDER BY execution_id`,
		string(shipment))
}

func (s ExecutionStore) list(ctx context.Context, tenant phy.TenantID, sql string, arg string) ([]app.ExecutionRead, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, sql, string(tenant), arg)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var out []app.ExecutionRead
	for _, id := range list {
		x, revision, err := readExecution(ctx, q, tenant, phy.LoadExecutionID(id))
		if err != nil {
			return nil, err
		}
		out = append(out, app.ExecutionRead{Execution: x, Revision: revision})
	}
	return out, nil
}

// WithLiveLot returns the LOADING or ON_HOLD executions with live packs of a lot, by execution id.
func (s ExecutionStore) WithLiveLot(ctx context.Context, tenant phy.TenantID, lot phy.CargoLotID) ([]phy.LoadExecutionID, error) {
	return s.withLiveLot(ctx, tenant, lot, "")
}

// HoldingLot returns every execution with live packs of a lot, whatever its kind and state, by execution id (V2.141:
// the lines on board that take their share of the lot's new measure).
func (s ExecutionStore) HoldingLot(ctx context.Context, tenant phy.TenantID, lot phy.CargoLotID) ([]phy.LoadExecutionID, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT l.execution_id FROM cargo_phy.load_line l, cargo_phy.load_line_now(l.tenant_id, l.execution_id, l.line_no) n
      WHERE l.tenant_id=$1 AND l.lot_id=$2 GROUP BY l.execution_id HAVING sum(n.packs) > 0 ORDER BY l.execution_id`, string(tenant), string(lot))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := make([]phy.LoadExecutionID, len(list))
	for i, id := range list {
		out[i] = phy.LoadExecutionID(id)
	}
	return out, err
}

// StuffingsWithLiveLot returns the LOADING or ON_HOLD stuffings with live packs of a lot, by execution id.
func (s ExecutionStore) StuffingsWithLiveLot(ctx context.Context, tenant phy.TenantID, lot phy.CargoLotID) ([]phy.LoadExecutionID, error) {
	return s.withLiveLot(ctx, tenant, lot, string(phy.ExecutionStuffing))
}

// WithLiveLots returns the executions, in any state, with live packs of any of the lots, by execution id.
func (s ExecutionStore) WithLiveLots(ctx context.Context, tenant phy.TenantID, lots []phy.CargoLotID) ([]phy.LoadExecutionID, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(lots))
	for i, id := range lots {
		ids[i] = string(id)
	}
	rows, err := q.Query(ctx, `WITH reversed AS (SELECT execution_id, line_no, sum(packs) AS packs FROM cargo_phy.reversal_line
          WHERE tenant_id=$1 GROUP BY execution_id, line_no)
      SELECT l.execution_id FROM cargo_phy.load_line l
        LEFT JOIN reversed r ON r.execution_id=l.execution_id AND r.line_no=l.line_no
      WHERE l.tenant_id=$1 AND l.lot_id = ANY($2)
      GROUP BY l.execution_id HAVING sum(l.packs - coalesce(r.packs, 0)) > 0 ORDER BY l.execution_id`, string(tenant), ids)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := make([]phy.LoadExecutionID, len(list))
	for i, id := range list {
		out[i] = phy.LoadExecutionID(id)
	}
	return out, err
}

// LockWithoutWaiting locks the executions' rows FOR UPDATE, skipping a row another transaction holds instead of
// waiting for it, and answers phy.ErrConflict naming the executions it could not lock. The rows it did lock stay
// locked until the transaction ends, which the caller's error ends. A row is locked first and its state read after.
func (s ExecutionStore) LockWithoutWaiting(ctx context.Context, tenant phy.TenantID, ids []phy.LoadExecutionID) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	want := make([]string, len(ids))
	for i, id := range ids {
		want[i] = string(id)
	}
	rows, err := q.Query(ctx, `SELECT execution_id FROM cargo_phy.load_execution WHERE tenant_id=$1 AND execution_id = ANY($2)
      ORDER BY execution_id FOR UPDATE SKIP LOCKED`, string(tenant), want)
	if err != nil {
		return err
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var busy []string
	for _, id := range want {
		if !slices.Contains(got, id) {
			busy = append(busy, id)
		}
	}
	if len(busy) > 0 {
		return fmt.Errorf("%w: load execution %s is busy with another command; try again", phy.ErrRetryable, strings.Join(busy, ", "))
	}
	return nil
}

func (s ExecutionStore) withLiveLot(ctx context.Context, tenant phy.TenantID, lot phy.CargoLotID, kind string) ([]phy.LoadExecutionID, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `WITH reversed AS (SELECT execution_id, line_no, sum(packs) AS packs FROM cargo_phy.reversal_line
          WHERE tenant_id=$1 GROUP BY execution_id, line_no)
      SELECT l.execution_id FROM cargo_phy.load_line l
        JOIN cargo_phy.load_execution x ON x.tenant_id=l.tenant_id AND x.execution_id=l.execution_id
        LEFT JOIN reversed r ON r.execution_id=l.execution_id AND r.line_no=l.line_no
      WHERE l.tenant_id=$1 AND l.lot_id=$2 AND x.state IN ('LOADING','ON_HOLD') AND ($3='' OR x.kind=$3)
      GROUP BY l.execution_id HAVING sum(l.packs - coalesce(r.packs, 0)) > 0 ORDER BY l.execution_id`, string(tenant), string(lot), kind)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := make([]phy.LoadExecutionID, len(list))
	for i, id := range list {
		out[i] = phy.LoadExecutionID(id)
	}
	return out, err
}

func (s ExecutionStore) HouseLoaded(ctx context.Context, tenant phy.TenantID, c phy.ConsolidationID, shipment phy.ShipmentID) (int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return 0, err
	}
	var n int64
	err = q.QueryRow(ctx, `SELECT cargo_phy.live_packs_of_house($1,$2,$3)`, string(tenant), string(c), string(shipment)).Scan(&n)
	return n, err
}

// HouseTakenBack returns the house's packs taken back from the carrier (OFFLOADED_BY_FORWARDER) in the consolidation's
// closed load executions, as the database's rule counts them (cargo_phy.packs_taken_back, V2.112).
func (s ExecutionStore) HouseTakenBack(ctx context.Context, tenant phy.TenantID, c phy.ConsolidationID, shipment phy.ShipmentID) (int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return 0, err
	}
	var n int64
	err = q.QueryRow(ctx, `SELECT cargo_phy.packs_taken_back($1,$2,$3)`, string(tenant), string(c), string(shipment)).Scan(&n)
	return n, err
}

// HouseOffULDWeighingOpen returns whether a weighing of the house's packs unloaded from the consolidation's ULDs is a
// discrepancy not accepted (cargo_phy.off_uld_weighing_open, V2.126).
func (s ExecutionStore) HouseOffULDWeighingOpen(ctx context.Context, tenant phy.TenantID, c phy.ConsolidationID, shipment phy.ShipmentID) (bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return false, err
	}
	var open bool
	err = q.QueryRow(ctx, `SELECT cargo_phy.off_uld_weighing_open($1,$2,$3)`, string(tenant), string(c), string(shipment)).Scan(&open)
	return open, err
}

// HouseRework returns the latest rework in which the house was unloaded from a container of the consolidation: the
// latest by the time PHY entered the reversals, then their business time, then the rework's number and the execution.
func (s ExecutionStore) HouseRework(ctx context.Context, tenant phy.TenantID, c phy.ConsolidationID, shipment phy.ShipmentID) (phy.ReworkRef, bool, error) {
	return s.HouseReworkSince(ctx, tenant, c, shipment, time.Time{})
}

// HouseReworkSince is HouseRework over the reversals PHY entered at or after since (the zero time: all of them), for a
// former house: the reversals of an earlier stay of the house in the consolidation do not count for its latest entry.
func (s ExecutionStore) HouseReworkSince(ctx context.Context, tenant phy.TenantID, c phy.ConsolidationID, shipment phy.ShipmentID, since time.Time) (phy.ReworkRef, bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return phy.ReworkRef{}, false, err
	}
	var execution string
	var no int
	var at time.Time
	err = q.QueryRow(ctx, `SELECT r.execution_id, r.rework_no, max(r.reversed_at)
      FROM cargo_phy.reversal_line r JOIN cargo_phy.load_line l ON l.tenant_id=r.tenant_id AND l.execution_id=r.execution_id AND l.line_no=r.line_no
      WHERE l.tenant_id=$1 AND l.consolidation_id=$2 AND l.shipment_id=$3 AND r.rework_no IS NOT NULL AND r.entered_at >= $4
      GROUP BY r.execution_id, r.rework_no
      ORDER BY max(r.entered_at) DESC, max(r.reversed_at) DESC, r.rework_no DESC, r.execution_id DESC LIMIT 1`,
		string(tenant), string(c), string(shipment), since).Scan(&execution, &no, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return phy.ReworkRef{}, false, nil
	}
	if err != nil {
		return phy.ReworkRef{}, false, err
	}
	return phy.ReworkRef{ExecutionID: phy.LoadExecutionID(execution), No: no, UnloadedAt: at.UTC()}, true, nil
}

// HouseLastReversal returns the business time of the latest reversal of any of the house's lines in the consolidation.
func (s ExecutionStore) HouseLastReversal(ctx context.Context, tenant phy.TenantID, c phy.ConsolidationID, shipment phy.ShipmentID) (time.Time, bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return time.Time{}, false, err
	}
	var at *time.Time
	err = q.QueryRow(ctx, `SELECT max(r.reversed_at)
      FROM cargo_phy.reversal_line r JOIN cargo_phy.load_line l ON l.tenant_id=r.tenant_id AND l.execution_id=r.execution_id AND l.line_no=r.line_no
      WHERE l.tenant_id=$1 AND l.consolidation_id=$2 AND l.shipment_id=$3`, string(tenant), string(c), string(shipment)).Scan(&at)
	if err != nil || at == nil {
		return time.Time{}, false, err
	}
	return at.UTC(), true, nil
}

// Insert writes a new execution at revision 1.
func (s ExecutionStore) Insert(ctx context.Context, x *phy.LoadExecution) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := x.State()
	var revision int64
	err = q.QueryRow(ctx, `INSERT INTO cargo_phy.load_execution (tenant_id,execution_id,consolidation_id,kind,transport_mode,facility_location,
        facility_code,load_unit_no,state,opened_by,opened_at,opened_entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING revision`,
		string(st.TenantID), string(st.ExecutionID), string(st.ConsolidationID), string(st.Kind), string(st.Mode), st.Facility.Location.Code,
		st.Facility.Code, orNull(st.LoadUnitNo), string(st.State), st.OpenedBy, st.OpenedAt, st.OpenedEnteredAt).Scan(&revision)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "load_execution_pkey" {
		return 0, fmt.Errorf("%w: load execution %s", bentorepo.ErrAlreadyExists, st.ExecutionID)
	}
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "load_execution_one_per_unit" {
		return 0, fmt.Errorf("%w: unit %d of consolidation %s", phy.ErrLoadUnitInUse, st.LoadUnitNo, st.ConsolidationID)
	}
	if err != nil {
		return 0, err
	}
	return revision, insertExecutionFacts(ctx, q, x)
}

// Save writes the execution's state and what was added, released or resolved since it was loaded, if the
// stored revision is still the expected one.
func (s ExecutionStore) Save(ctx context.Context, x *phy.LoadExecution, expected int64) (int64, error) {
	revision, err := s.save(ctx, x, expected)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23514" && (pgErr.ConstraintName == "build_up_handover_load_plan" ||
		pgErr.ConstraintName == "load_execution_tender_load_plan") {
		// the database's gate of a delivery (V2.124; the review of V2.124, L1): as PHY's own refusal
		return 0, fmt.Errorf("%w: %s", phy.ErrLoadPlanNotConfirmed, pgErr.Message)
	}
	return revision, err
}

func (s ExecutionStore) save(ctx context.Context, x *phy.LoadExecution, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := x.State()
	ev := st.CloseEvidence
	// A rework is opened before the execution's change that opens it, which the database checks against it
	// (check_load_execution_change); its ending is written after the change that ends it, which it is checked against
	// at commit (check_stuffing_rework_agrees).
	if err = insertReworks(ctx, q, x); err != nil {
		return 0, err
	}
	// a build-up's records and its completion likewise come before the change (check_build_up_execution)
	if err = writeBuildUp(ctx, q, x); err != nil {
		return 0, err
	}
	var revision int64
	err = q.QueryRow(ctx, `UPDATE cargo_phy.load_execution SET state=$3,started_by=$4,started_at=$5,started_entered_at=$6,closed_by=$7,closed_at=$8,
        closed_entered_at=$9,close_evidence_source=$10,close_evidence_reference=$11,close_evidence_sha256=$12,close_evidence_occurred_at=$13,
        cancelled_by=$15,cancelled_at=$16,cancelled_entered_at=$17,cancel_reason=$18,
        revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND execution_id=$2 AND revision=$14 RETURNING revision`,
		string(st.TenantID), string(st.ExecutionID), string(st.State), orNull(st.StartedBy), orNull(st.StartedAt), orNull(st.StartedEnteredAt),
		orNull(st.ClosedBy), orNull(st.ClosedAt), orNull(st.ClosedEnteredAt), orNull(ev.Source), orNull(ev.Reference), orNull(ev.SHA256),
		orNull(ev.OccurredAt), expected, orNull(st.CancelledBy), orNull(st.CancelledAt), orNull(st.CancelEnteredAt), orNull(st.CancelReason)).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("%w: load execution %s", bentorepo.ErrConflict, st.ExecutionID)
	}
	if err != nil {
		return 0, err
	}
	if err = endReworks(ctx, q, x); err != nil {
		return 0, err
	}
	return revision, insertExecutionFacts(ctx, q, x)
}

// insertReworks writes the reworks opened since the execution was loaded.
func insertReworks(ctx context.Context, q bentopg.Executor, x *phy.LoadExecution) error {
	st := x.State()
	for _, r := range x.Added().Reworks {
		ev := r.BrokenSeal
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.stuffing_rework (tenant_id,execution_id,rework_no,reason,asked_by,asked_at,asked_entered_at,
            broken_seal_source,broken_seal_reference,broken_seal_sha256,broken_seal_occurred_at,broken_sealed_by,broken_sealed_at,broken_sealed_entered_at,
            ended_kind,ended_by,ended_at,ended_entered_at,new_seal_reference) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			string(st.TenantID), string(st.ExecutionID), r.No, r.Reason, r.AskedBy, r.AskedAt, r.AskedEnteredAt, ev.Source, ev.Reference, orNull(ev.SHA256),
			ev.OccurredAt, r.BrokenSealedBy, r.BrokenSealedAt, r.BrokenSealedEnteredAt, orNull(string(r.End)), orNull(r.EndedBy), orNull(r.EndedAt),
			orNull(r.EndedEnteredAt), orNull(r.NewSeal)); err != nil {
			return err
		}
	}
	return nil
}

// endReworks writes the ending of a stored rework that ended since the execution was loaded, once.
func endReworks(ctx context.Context, q bentopg.Executor, x *phy.LoadExecution) error {
	st := x.State()
	for _, r := range x.Added().EndedReworks {
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.stuffing_rework SET ended_kind=$4,ended_by=$5,ended_at=$6,ended_entered_at=$7,new_seal_reference=$8
            WHERE tenant_id=$1 AND execution_id=$2 AND rework_no=$3 AND ended_kind IS NULL`,
			string(st.TenantID), string(st.ExecutionID), r.No, string(r.End), r.EndedBy, r.EndedAt, r.EndedEnteredAt, orNull(r.NewSeal))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: rework %d of %s", bentorepo.ErrConflict, r.No, st.ExecutionID)
		}
	}
	return nil
}

func insertExecutionFacts(ctx context.Context, q bentopg.Executor, x *phy.LoadExecution) error {
	st := x.State()
	tenant, id := string(st.TenantID), string(st.ExecutionID)
	c := x.Added()
	for _, l := range c.Lines {
		ev := l.Evidence
		var volume any
		if l.Volume.Unit != "" {
			volume = l.Volume.Amount
		}
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,
            gross_weight_unit,gross_weight,volume_unit,volume,basis,measurement_no,evidence_source,evidence_reference,evidence_sha256,
            evidence_occurred_at,loaded_by,loaded_at,entered_at,condition) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,
            $21,$22)`,
			tenant, id, l.No, string(st.ConsolidationID), string(l.ShipmentID), string(l.LotID), l.EntryNo, l.Packs, string(l.GrossWeight.Unit),
			l.GrossWeight.Amount, orNull(string(l.Volume.Unit)), volume, string(l.Basis), orNull(l.MeasurementNo), ev.Source, ev.Reference,
			orNull(ev.SHA256), ev.OccurredAt, l.By, l.At, l.EnteredAt, orNull(string(l.Condition))); err != nil {
			return err
		}
	}
	for _, l := range c.Stated { // a line loaded before V2.139 given its combinations (V2.139; by combination since V2.140)
		for _, p := range l.Conditions {
			if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.load_line_condition (tenant_id,execution_id,line_no,condition,packs,stated_by,stated_at,
                entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, tenant, id, l.No, string(p.Condition), p.Packs, l.ConditionStatedBy, l.ConditionStatedAt,
				l.ConditionStateEnteredAt); err != nil {
				return err
			}
		}
	}
	for _, l := range c.Allotted { // lines re-apportioned at their lot's new measure (V2.141): each one's last allotment is the new one
		a := l.Allotments[len(l.Allotments)-1]
		var volume, unit any
		if a.Volume.Unit != "" {
			volume, unit = a.Volume.Amount, string(a.Volume.Unit)
		}
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.load_line_allotment (tenant_id,execution_id,line_no,allotment_no,measurement_no,cause,
            gross_weight_unit,gross_weight,volume_unit,volume,reversals_seen,allotted_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			tenant, id, l.No, len(l.Allotments), a.MeasurementNo, a.Cause, string(a.GrossWeight.Unit), a.GrossWeight.Amount, unit, volume, a.ReversalsSeen,
			a.At, a.EnteredAt); err != nil {
			return err
		}
	}
	for _, k := range c.Corrections { // corrections of what its lines hold, and the reviews of stored ones (V2.140)
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.load_line_correction (tenant_id,execution_id,correction_no,line_no,packs,from_condition,
            to_condition,reason,recorded_by,recorded_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, tenant, id, k.No, k.LineNo, k.Packs,
			string(k.From), string(k.To), k.Reason, k.By, k.At, k.EnteredAt); err != nil {
			return err
		}
	}
	for _, k := range append(append([]phy.LineCorrection(nil), c.ReviewedCorrections...), c.Corrections...) {
		if k.ReviewedAt.IsZero() {
			continue
		}
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.load_line_correction SET reviewed_by=$4,reviewed_at=$5,review_entered_at=$6,rejected=$7,review_note=$8
            WHERE tenant_id=$1 AND execution_id=$2 AND correction_no=$3 AND reviewed_at IS NULL`, tenant, id, k.No, k.ReviewedBy, k.ReviewedAt,
			k.ReviewEnteredAt, k.Rejected, orNull(k.ReviewNote))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: the review of correction %d of %s", bentorepo.ErrConflict, k.No, id)
		}
	}
	for _, r := range c.Reversals {
		ev := r.Evidence
		var volume any
		if r.Volume.Unit != "" {
			volume = r.Volume.Amount
		}
		var weighed any // a ULD's packs as weighed (V2.122); NULL for every other reversal
		if r.Weighed != (kernel.Quantity{}) {
			weighed = r.Weighed.Amount
		}
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,volume,reason,
            evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			tenant, id, r.No, r.LineNo, r.Packs, r.GrossWeight.Amount, volume, string(r.Reason), ev.Source, ev.Reference, orNull(ev.SHA256),
			ev.OccurredAt, r.By, r.At, r.EnteredAt, weighed); err != nil {
			return err
		}
		if err := insertUnloadWeighing(ctx, q, tenant, id, r); err != nil {
			return err
		}
		if err := writeReversalConditions(ctx, q, tenant, id, r); err != nil {
			return err
		}
	}
	for _, r := range c.AcceptedUnloads {
		w := r.Weighing
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.build_up_unload_weighing SET accepted_by=$4,accepted_at=$5,accept_entered_at=$6,accept_reason=$7
            WHERE tenant_id=$1 AND execution_id=$2 AND reversal_no=$3 AND accepted_at IS NULL`, tenant, id, r.No, w.AcceptedBy, w.AcceptedAt,
			w.AcceptEnteredAt, w.AcceptReason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: the unload weighing of reversal %d of %s", bentorepo.ErrConflict, r.No, id)
		}
	}
	for _, h := range c.Holds {
		ev, rel := h.Evidence, h.ReleaseEvidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.hold_entry (tenant_id,execution_id,hold_no,reason,lot_id,hold_text,evidence_source,
            evidence_reference,evidence_sha256,evidence_occurred_at,placed_by,placed_at,entered_at,release_evidence_source,release_evidence_reference,
            release_evidence_sha256,release_evidence_occurred_at,released_by,released_at,release_entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
			tenant, id, h.No, string(h.Reason), orNull(string(h.LotID)), orNull(h.Text), ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt,
			h.By, h.At, h.EnteredAt, orNull(rel.Source), orNull(rel.Reference), orNull(rel.SHA256), orNull(rel.OccurredAt), orNull(h.ReleasedBy),
			orNull(h.ReleasedAt), orNull(h.ReleaseEnteredAt)); err != nil {
			return err
		}
	}
	for _, h := range c.Released {
		rel := h.ReleaseEvidence
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.hold_entry SET release_evidence_source=$4,release_evidence_reference=$5,release_evidence_sha256=$6,
            release_evidence_occurred_at=$7,released_by=$8,released_at=$9,release_entered_at=$10
            WHERE tenant_id=$1 AND execution_id=$2 AND hold_no=$3 AND released_at IS NULL`,
			tenant, id, h.No, rel.Source, rel.Reference, orNull(rel.SHA256), rel.OccurredAt, h.ReleasedBy, h.ReleasedAt, h.ReleaseEnteredAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: hold %d of %s", bentorepo.ErrConflict, h.No, id)
		}
	}
	for _, e := range c.Evidence {
		ev := e.Evidence
		_, err := q.Exec(ctx, `INSERT INTO cargo_phy.carrier_load_evidence (tenant_id,execution_id,evidence_no,fact,shipment_id,pieces,gross_weight_unit,
            gross_weight,transport_ref,evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,recorded_by,recorded_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			tenant, id, e.No, string(e.Fact), orNull(string(e.ShipmentID)), e.Pieces, orNull(string(e.GrossWeight.Unit)), orNull(e.GrossWeight.Amount),
			e.Transport, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, e.By, e.At, e.EnteredAt)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "carrier_load_evidence_source_reference" {
			return fmt.Errorf("%w: %s %s is recorded on another execution", phy.ErrEvidenceReused, ev.Source, ev.Reference)
		}
		if err != nil {
			return err
		}
	}
	for _, d := range c.Discrepancies {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.loading_discrepancy (tenant_id,execution_id,discrepancy_no,kind,evidence_no,shipment_id,
            expected_pieces,observed_pieces,raised_at,entered_at,resolution,resolution_reference,resolution_text,resolved_by,resolved_at,
            resolution_entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			tenant, id, d.No, string(d.Kind), d.EvidenceNo, orNull(string(d.ShipmentID)), d.Expected, d.Observed, d.RaisedAt, d.EnteredAt,
			orNull(string(d.Resolution)), orNull(d.Reference), orNull(d.Text), orNull(d.ResolvedBy), orNull(d.ResolvedAt),
			orNull(d.ResolutionEnteredAt)); err != nil {
			return err
		}
	}
	for _, d := range c.Resolved {
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.loading_discrepancy SET resolution=$4,resolution_reference=$5,resolution_text=$6,resolved_by=$7,
            resolved_at=$8,resolution_entered_at=$9 WHERE tenant_id=$1 AND execution_id=$2 AND discrepancy_no=$3 AND resolved_at IS NULL`,
			tenant, id, d.No, string(d.Resolution), orNull(d.Reference), orNull(d.Text), d.ResolvedBy, d.ResolvedAt, d.ResolutionEnteredAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: loading discrepancy %d of %s", bentorepo.ErrConflict, d.No, id)
		}
	}
	return nil
}

// Discrepancies lists open discrepancies of cargo lots and load executions.
type Discrepancies struct{ DB *bentopg.DB }

var _ app.DiscrepancyList = Discrepancies{}

// ListOpen lists open discrepancies by the time they were raised. A lot's discrepancy belongs to the
// consolidation its shipment is live in.
func (s Discrepancies) ListOpen(ctx context.Context, tenant phy.TenantID, f app.DiscrepancyFilter) ([]app.OpenDiscrepancy, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT o.lot_id, o.execution_id, o.consolidation_id, o.shipment_id, o.discrepancy_no, o.kind, o.expected, o.observed,
        o.unit, o.raised_at FROM (
        SELECT l.lot_id, '' AS execution_id, coalesce(e.consolidation_id, '') AS consolidation_id, l.shipment_id, d.discrepancy_no, d.kind,
          d.expected_amount AS expected, d.observed_amount AS observed, d.unit, d.raised_at
        FROM cargo_phy.cargo_discrepancy d JOIN cargo_phy.cargo_lot l ON l.tenant_id=d.tenant_id AND l.lot_id=d.lot_id
          LEFT JOIN cargo_phy.membership_entry e ON e.tenant_id=l.tenant_id AND e.shipment_id=l.shipment_id AND e.stage='MAIN' AND e.ended_at IS NULL
        WHERE d.tenant_id=$1 AND d.resolved_at IS NULL
        UNION ALL
        SELECT '', x.execution_id, x.consolidation_id, coalesce(d.shipment_id, ''), d.discrepancy_no, d.kind, d.expected_pieces, d.observed_pieces,
          'PCS', d.raised_at
        FROM cargo_phy.loading_discrepancy d JOIN cargo_phy.load_execution x ON x.tenant_id=d.tenant_id AND x.execution_id=d.execution_id
        WHERE d.tenant_id=$1 AND d.resolved_at IS NULL) o
      WHERE ($2='' OR o.consolidation_id=$2) AND ($3='' OR o.shipment_id=$3
        -- an offload the airline reported for the master names no house: it is each house's on that execution (V2.132), on
        -- a ULD each house's that was on it when it was last handed over before the offload, not one unloaded before that
        -- (V2.134; the review of V2.132, L2)
        OR o.shipment_id='' AND o.kind='OFFLOADED' AND o.execution_id<>'' AND EXISTS (SELECT 1 FROM cargo_phy.load_line ln
          LEFT JOIN LATERAL (SELECT max(h.handed_over_at) AS at FROM cargo_phy.build_up_handover h WHERE h.tenant_id=ln.tenant_id
            AND h.execution_id=ln.execution_id AND h.handed_over_at <= o.raised_at) h ON true
          WHERE ln.tenant_id=$1 AND ln.execution_id=o.execution_id AND ln.shipment_id=$3
            AND (h.at IS NULL OR ln.loaded_at <= h.at AND ln.packs > coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r
              WHERE r.tenant_id=ln.tenant_id AND r.execution_id=ln.execution_id AND r.line_no=ln.line_no AND r.reversed_at <= h.at), 0))))
      ORDER BY o.raised_at, o.lot_id, o.execution_id, o.discrepancy_no LIMIT $4`,
		string(tenant), string(f.ConsolidationID), string(f.ShipmentID), f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.OpenDiscrepancy
	for rows.Next() {
		var d app.OpenDiscrepancy
		var lot, execution, consolidation, shipment string
		if err = rows.Scan(&lot, &execution, &consolidation, &shipment, &d.No, &d.Kind, &d.Expected, &d.Observed, &d.Unit, &d.RaisedAt); err != nil {
			return nil, err
		}
		d.LotID, d.ExecutionID, d.ConsolidationID, d.ShipmentID = phy.CargoLotID(lot), phy.LoadExecutionID(execution), phy.ConsolidationID(consolidation),
			phy.ShipmentID(shipment)
		d.RaisedAt = d.RaisedAt.UTC()
		out = append(out, d)
	}
	return out, rows.Err()
}

// insertUnloadWeighing writes the weighing of the whole of a ULD's line unloaded against the weight it carried, when
// there is one (V2.122), after its reversal.
func insertUnloadWeighing(ctx context.Context, q bentopg.Executor, tenant, id string, r phy.Reversal) error {
	w := r.Weighing
	if !w.Recorded() {
		return nil
	}
	_, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_unload_weighing (tenant_id,execution_id,reversal_no,expected_g,weighed_g,tolerance_bp,
        tolerance_floor_kg,settings_version,tolerance_g,estimated,variance,accepted_by,accepted_at,accept_entered_at,accept_reason)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, tenant, id, r.No, w.ExpectedGrams, w.WeighedGrams, w.ToleranceBP, w.FloorKg,
		w.SettingsVersion, w.ToleranceGrams, w.Estimated, w.Variance, orNull(w.AcceptedBy), orNull(w.AcceptedAt), orNull(w.AcceptEnteredAt),
		orNull(w.AcceptReason))
	return err
}
