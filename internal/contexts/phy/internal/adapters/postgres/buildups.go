package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// A build-up's rows (V2.122): its ULD records, checks and weighings, its completions and their reopenings.

type buildUpULDRow struct {
	RecordNo         int       `json:"record_no"`
	ULDNumber        string    `json:"uld_number"`
	Owner            string    `json:"owner"`
	TareKg           int64     `json:"tare_kg"`
	TareIncludesNets bool      `json:"tare_includes_nets"`
	NetsKg           int64     `json:"nets_kg"`
	StrapsKg         int64     `json:"straps_kg"`
	MarkedMaxGrossKg *int64    `json:"marked_max_gross_kg"`
	RecordedBy       string    `json:"recorded_by"`
	RecordedAt       time.Time `json:"recorded_at"`
	EnteredAt        time.Time `json:"entered_at"`
}

type buildUpCheckRow struct {
	CheckNo            int       `json:"check_no"`
	ULDRecordNo        int       `json:"uld_record_no"`
	Passed             bool      `json:"passed"`
	Note               string    `json:"note"`
	EvidenceSource     string    `json:"evidence_source"`
	EvidenceReference  string    `json:"evidence_reference"`
	EvidenceSHA256     string    `json:"evidence_sha256"`
	EvidenceOccurredAt time.Time `json:"evidence_occurred_at"`
	CheckedBy          string    `json:"checked_by"`
	CheckedAt          time.Time `json:"checked_at"`
	EnteredAt          time.Time `json:"entered_at"`
}

type buildUpWeighingRow struct {
	WeighingNo       int       `json:"weighing_no"`
	LinesSeen        int       `json:"lines_seen"`
	ReversalsSeen    int       `json:"reversals_seen"`
	AllotmentsSeen   int       `json:"allotments_seen"` // (V2.141)
	ULDRecordNo      int       `json:"uld_record_no"`
	GrossKg          int64     `json:"gross_kg"`
	Scale            string    `json:"scale"`
	TicketSource     string    `json:"ticket_source"`
	TicketReference  string    `json:"ticket_reference"`
	TicketSHA256     string    `json:"ticket_sha256"`
	TicketOccurredAt time.Time `json:"ticket_occurred_at"`
	ExpectedG        int64     `json:"expected_g"`
	ToleranceBP      int64     `json:"tolerance_bp"`
	FloorKg          int64     `json:"tolerance_floor_kg"`
	SettingsVersion  int       `json:"settings_version"`
	ToleranceG       int64     `json:"tolerance_g"`
	Estimated        bool      `json:"estimated"`
	Variance         bool      `json:"variance"`
	WeighedBy        string    `json:"weighed_by"`
	WeighedAt        time.Time `json:"weighed_at"`
	EnteredAt        time.Time `json:"entered_at"`
	AcceptedBy       string    `json:"accepted_by"`
	AcceptedAt       time.Time `json:"accepted_at"`
	AcceptEnteredAt  time.Time `json:"accept_entered_at"`
	AcceptReason     string    `json:"accept_reason"`
}

type buildUpCompletionRow struct {
	CompletionNo        int       `json:"completion_no"`
	ULDRecordNo         int       `json:"uld_record_no"`
	CheckNo             int       `json:"check_no"`
	WeighingNo          int       `json:"weighing_no"`
	ContourPassed       bool      `json:"contour_passed"`
	Contour             string    `json:"contour"`
	PositionPending     bool      `json:"position_pending"`
	SecuritySeal        string    `json:"security_seal"`
	TagDestination      string    `json:"tag_destination"`
	CargoAircraftOnly   bool      `json:"cargo_aircraft_only"`
	GrossKg             int64     `json:"gross_kg"`
	CargoKg             int64     `json:"cargo_kg"`
	ChargeableKg        int64     `json:"chargeable_kg"`
	DeductedTareKg      int64     `json:"deducted_tare_kg"`
	AllowanceUnverified bool      `json:"allowance_unverified"`
	LimitKg             int64     `json:"limit_kg"`
	LimitSource         string    `json:"limit_source"`
	CompletedBy         string    `json:"completed_by"`
	CompletedAt         time.Time `json:"completed_at"`
	EnteredAt           time.Time `json:"entered_at"`
}

type buildUpReopenRow struct {
	CompletionNo    int       `json:"completion_no"`
	Reason          string    `json:"reason"`
	ReopenedBy      string    `json:"reopened_by"`
	ReopenedAt      time.Time `json:"reopened_at"`
	EnteredAt       time.Time `json:"entered_at"`
	TagReference    string    `json:"tag_reference"`
	TagSHA256       string    `json:"tag_sha256"`
	TagOccurredAt   time.Time `json:"tag_occurred_at"`
	ClosedBy        string    `json:"closed_by"`
	ClosedAt        time.Time `json:"closed_at"`
	ClosedEnteredAt time.Time `json:"closed_entered_at"`
}

type buildUpHandOverRow struct {
	CompletionNo       int       `json:"completion_no"`
	EvidenceSource     string    `json:"evidence_source"`
	EvidenceReference  string    `json:"evidence_reference"`
	EvidenceSHA256     string    `json:"evidence_sha256"`
	EvidenceOccurredAt time.Time `json:"evidence_occurred_at"`
	HandedOverBy       string    `json:"handed_over_by"`
	HandedOverAt       time.Time `json:"handed_over_at"`
	EnteredAt          time.Time `json:"entered_at"`
}

type buildUpTakeBackRow struct {
	CompletionNo       int       `json:"completion_no"`
	Reason             string    `json:"reason"`
	EvidenceSource     string    `json:"evidence_source"`
	EvidenceReference  string    `json:"evidence_reference"`
	EvidenceSHA256     string    `json:"evidence_sha256"`
	EvidenceOccurredAt time.Time `json:"evidence_occurred_at"`
	TakenBackBy        string    `json:"taken_back_by"`
	TakenBackAt        time.Time `json:"taken_back_at"`
	EnteredAt          time.Time `json:"entered_at"`
}

type buildUpReweighingRow struct {
	ReweighingNo       int       `json:"reweighing_no"`
	CompletionNo       int       `json:"completion_no"`
	ReversalsSeen      int       `json:"reversals_seen"`
	WeighedByParty     string    `json:"weighed_by_party"`
	EvidenceSource     string    `json:"evidence_source"`
	EvidenceReference  string    `json:"evidence_reference"`
	EvidenceSHA256     string    `json:"evidence_sha256"`
	EvidenceOccurredAt time.Time `json:"evidence_occurred_at"`
	GrossKg            int64     `json:"gross_kg"`
	TareKg             int64     `json:"tare_kg"`
	NetsKg             int64     `json:"nets_kg"`
	CargoKg            int64     `json:"cargo_kg"`
	ExpectedG          int64     `json:"expected_g"`
	ToleranceBP        int64     `json:"tolerance_bp"`
	FloorKg            int64     `json:"tolerance_floor_kg"`
	SettingsVersion    int       `json:"settings_version"`
	ToleranceG         int64     `json:"tolerance_g"`
	Variance           bool      `json:"variance"`
	RecordedBy         string    `json:"recorded_by"`
	RecordedAt         time.Time `json:"recorded_at"`
	EnteredAt          time.Time `json:"entered_at"`
	AcceptedBy         string    `json:"accepted_by"`
	AcceptedAt         time.Time `json:"accepted_at"`
	AcceptEnteredAt    time.Time `json:"accept_entered_at"`
	AcceptReason       string    `json:"accept_reason"`
}

// buildUpSelect reads a build-up's rows as eight JSON arrays.
const buildUpSelect = `SELECT
    (SELECT coalesce(json_agg(c ORDER BY c.record_no), '[]') FROM cargo_phy.build_up_uld c WHERE c.tenant_id=$1 AND c.execution_id=$2),
    (SELECT coalesce(json_agg(c ORDER BY c.check_no), '[]') FROM cargo_phy.build_up_check c WHERE c.tenant_id=$1 AND c.execution_id=$2),
    (SELECT coalesce(json_agg(c ORDER BY c.weighing_no), '[]') FROM cargo_phy.build_up_weighing c WHERE c.tenant_id=$1 AND c.execution_id=$2),
    (SELECT coalesce(json_agg(c ORDER BY c.completion_no), '[]') FROM cargo_phy.build_up_completion c WHERE c.tenant_id=$1 AND c.execution_id=$2),
    (SELECT coalesce(json_agg(c ORDER BY c.completion_no), '[]') FROM cargo_phy.build_up_reopen c WHERE c.tenant_id=$1 AND c.execution_id=$2),
    (SELECT coalesce(json_agg(c ORDER BY c.completion_no), '[]') FROM cargo_phy.build_up_handover c WHERE c.tenant_id=$1 AND c.execution_id=$2),
    (SELECT coalesce(json_agg(c ORDER BY c.completion_no), '[]') FROM cargo_phy.build_up_takeback c WHERE c.tenant_id=$1 AND c.execution_id=$2),
    (SELECT coalesce(json_agg(c ORDER BY c.reweighing_no), '[]') FROM cargo_phy.build_up_reweighing c WHERE c.tenant_id=$1 AND c.execution_id=$2)`

// readBuildUp reads a build-up's records into st; another kind has none.
func readBuildUp(ctx context.Context, q queryRower, st *phy.LoadExecutionState) error {
	if st.Kind != phy.ExecutionBuildUp {
		return nil
	}
	var uldJSON, checkJSON, weighingJSON, completionJSON, reopenJSON, handOverJSON, takeBackJSON, reweighingJSON []byte
	if err := q.QueryRow(ctx, buildUpSelect, string(st.TenantID), string(st.ExecutionID)).Scan(&uldJSON, &checkJSON, &weighingJSON,
		&completionJSON, &reopenJSON, &handOverJSON, &takeBackJSON, &reweighingJSON); err != nil {
		return err
	}
	var ulds []buildUpULDRow
	var checks []buildUpCheckRow
	var weighings []buildUpWeighingRow
	var completions []buildUpCompletionRow
	var reopens []buildUpReopenRow
	var handOvers []buildUpHandOverRow
	var takeBacks []buildUpTakeBackRow
	var reweighings []buildUpReweighingRow
	if err := errors.Join(json.Unmarshal(uldJSON, &ulds), json.Unmarshal(checkJSON, &checks), json.Unmarshal(weighingJSON, &weighings),
		json.Unmarshal(completionJSON, &completions), json.Unmarshal(reopenJSON, &reopens), json.Unmarshal(handOverJSON, &handOvers),
		json.Unmarshal(takeBackJSON, &takeBacks), json.Unmarshal(reweighingJSON, &reweighings)); err != nil {
		return err
	}
	b := &st.BuildUp
	for _, r := range ulds {
		u := phy.BuildUpULD{No: r.RecordNo, Number: r.ULDNumber, Owner: r.Owner, TareKg: r.TareKg, TareIncludesNets: r.TareIncludesNets,
			NetsKg: r.NetsKg, StrapsKg: r.StrapsKg, By: r.RecordedBy, At: utc(r.RecordedAt), EnteredAt: utc(r.EnteredAt)}
		if r.MarkedMaxGrossKg != nil {
			u.MarkedMaxGrossKg = *r.MarkedMaxGrossKg
		}
		b.ULDs = append(b.ULDs, u)
	}
	for _, r := range checks {
		b.Checks = append(b.Checks, phy.ServiceabilityCheck{No: r.CheckNo, ULDNo: r.ULDRecordNo, Passed: r.Passed, Note: r.Note, Evidence: phy.Evidence{Source: r.EvidenceSource,
			Reference: r.EvidenceReference, SHA256: r.EvidenceSHA256, OccurredAt: utc(r.EvidenceOccurredAt)}, By: r.CheckedBy, At: utc(r.CheckedAt),
			EnteredAt: utc(r.EnteredAt)})
	}
	for _, r := range weighings {
		b.Weighings = append(b.Weighings, phy.BuildUpWeighing{No: r.WeighingNo, LinesSeen: r.LinesSeen, ReversalsSeen: r.ReversalsSeen, AllotmentsSeen: r.AllotmentsSeen, ULDNo: r.ULDRecordNo,
			GrossKg: r.GrossKg, Scale: r.Scale, Ticket: phy.Evidence{Source: r.TicketSource, Reference: r.TicketReference, SHA256: r.TicketSHA256,
				OccurredAt: utc(r.TicketOccurredAt)}, ExpectedKg: (r.ExpectedG + 999) / 1000, ToleranceKg: r.ToleranceG / 1000, ExpectedGrams: r.ExpectedG,
			ToleranceGrams: r.ToleranceG, ToleranceBP: r.ToleranceBP, FloorKg: r.FloorKg, Estimated: r.Estimated, Variance: r.Variance,
			SettingsVersion: r.SettingsVersion, By: r.WeighedBy, At: utc(r.WeighedAt), EnteredAt: utc(r.EnteredAt), AcceptedBy: r.AcceptedBy,
			AcceptedAt: utc(r.AcceptedAt), AcceptEnteredAt: utc(r.AcceptEnteredAt), AcceptReason: r.AcceptReason})
	}
	for _, r := range completions {
		b.Completions = append(b.Completions, phy.BuildUpCompletion{No: r.CompletionNo, ULDNo: r.ULDRecordNo, CheckNo: r.CheckNo, WeighingNo: r.WeighingNo, ContourPassed: r.ContourPassed, Contour: r.Contour, PositionPending: r.PositionPending,
			SecuritySeal: r.SecuritySeal, TagDestination: r.TagDestination, CargoAircraftOnly: r.CargoAircraftOnly, GrossKg: r.GrossKg, CargoKg: r.CargoKg,
			ChargeableKg:   r.ChargeableKg,
			DeductedTareKg: r.DeductedTareKg, AllowanceUnverified: r.AllowanceUnverified, LimitKg: r.LimitKg, LimitSource: r.LimitSource,
			By: r.CompletedBy, At: utc(r.CompletedAt), EnteredAt: utc(r.EnteredAt)})
	}
	for _, r := range reopens {
		b.Reopens = append(b.Reopens, phy.BuildUpReopen{No: r.CompletionNo, Reason: r.Reason, By: r.ReopenedBy, At: utc(r.ReopenedAt),
			EnteredAt: utc(r.EnteredAt), Tag: phy.Evidence{Source: phy.EvidenceULDTag, Reference: r.TagReference, SHA256: r.TagSHA256,
				OccurredAt: utc(r.TagOccurredAt)}, ClosedBy: r.ClosedBy, ClosedAt: utc(r.ClosedAt), ClosedEnteredAt: utc(r.ClosedEnteredAt)})
	}
	for _, r := range handOvers {
		b.HandOvers = append(b.HandOvers, phy.ULDHandOver{CompletionNo: r.CompletionNo, Evidence: phy.Evidence{Source: r.EvidenceSource,
			Reference: r.EvidenceReference, SHA256: r.EvidenceSHA256, OccurredAt: utc(r.EvidenceOccurredAt)}, By: r.HandedOverBy, At: utc(r.HandedOverAt),
			EnteredAt: utc(r.EnteredAt)})
	}
	for _, r := range takeBacks {
		b.TakeBacks = append(b.TakeBacks, phy.ULDTakeBack{CompletionNo: r.CompletionNo, Reason: r.Reason, Evidence: phy.Evidence{Source: r.EvidenceSource,
			Reference: r.EvidenceReference, SHA256: r.EvidenceSHA256, OccurredAt: utc(r.EvidenceOccurredAt)}, By: r.TakenBackBy, At: utc(r.TakenBackAt),
			EnteredAt: utc(r.EnteredAt)})
	}
	for _, r := range reweighings {
		b.Reweighings = append(b.Reweighings, phy.ULDReweighing{No: r.ReweighingNo, CompletionNo: r.CompletionNo, ReversalsSeen: r.ReversalsSeen,
			WeighedBy: r.WeighedByParty, Evidence: phy.Evidence{Source: r.EvidenceSource, Reference: r.EvidenceReference, SHA256: r.EvidenceSHA256,
				OccurredAt: utc(r.EvidenceOccurredAt)}, GrossKg: r.GrossKg, TareKg: r.TareKg, NetsKg: r.NetsKg, CargoKg: r.CargoKg, ExpectedGrams: r.ExpectedG,
			ToleranceGrams: r.ToleranceG, ToleranceBP: r.ToleranceBP, FloorKg: r.FloorKg, SettingsVersion: r.SettingsVersion, Variance: r.Variance,
			By: r.RecordedBy, At: utc(r.RecordedAt), EnteredAt: utc(r.EnteredAt), AcceptedBy: r.AcceptedBy, AcceptedAt: utc(r.AcceptedAt),
			AcceptEnteredAt: utc(r.AcceptEnteredAt), AcceptReason: r.AcceptReason})
	}
	return nil
}

// writeBuildUp writes what a command recorded on a build-up since it was loaded: ULD records, checks, weighings, the
// acceptance of a stored weighing, a reopening and a completion. It runs before the execution's row is updated, so that
// the close finds its completion (check_build_up_execution) and the completion finds the build-up still LOADING, and the
// reopening finds it still CLOSED and the change to LOADING finds the reopening.
func writeBuildUp(ctx context.Context, q bentopg.Executor, x *phy.LoadExecution) error {
	st := x.State()
	if st.Kind != phy.ExecutionBuildUp {
		return nil
	}
	tenant, id := string(st.TenantID), string(st.ExecutionID)
	c := x.Added()
	for _, u := range c.BuildUpULDs {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_uld (tenant_id,execution_id,record_no,uld_number,owner,tare_kg,tare_includes_nets,
            nets_kg,straps_kg,marked_max_gross_kg,recorded_by,recorded_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			tenant, id, u.No, u.Number, u.Owner, u.TareKg, u.TareIncludesNets, u.NetsKg, u.StrapsKg, orNull(u.MarkedMaxGrossKg), u.By, u.At,
			u.EnteredAt); err != nil {
			return err
		}
	}
	for _, k := range c.Checks {
		ev := k.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_check (tenant_id,execution_id,check_no,passed,note,evidence_source,evidence_reference,
            evidence_sha256,evidence_occurred_at,checked_by,checked_at,entered_at,uld_record_no) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			tenant, id, k.No, k.Passed, orNull(k.Note), ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, k.By, k.At, k.EnteredAt,
			k.ULDNo); err != nil {
			return err
		}
	}
	for _, w := range c.Weighings {
		ev := w.Ticket
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_weighing (tenant_id,execution_id,weighing_no,lines_seen,reversals_seen,uld_record_no,
            gross_kg,scale,ticket_source,ticket_reference,ticket_sha256,ticket_occurred_at,expected_g,tolerance_bp,tolerance_floor_kg,settings_version,
            tolerance_g,estimated,variance,weighed_by,weighed_at,entered_at,accepted_by,accepted_at,accept_entered_at,accept_reason,allotments_seen)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27)`,
			tenant, id, w.No, w.LinesSeen, w.ReversalsSeen, w.ULDNo, w.GrossKg, w.Scale, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt,
			w.ExpectedGrams, w.ToleranceBP, w.FloorKg, w.SettingsVersion, w.ToleranceGrams, w.Estimated, w.Variance, w.By, w.At, w.EnteredAt,
			orNull(w.AcceptedBy), orNull(w.AcceptedAt), orNull(w.AcceptEnteredAt), orNull(w.AcceptReason), w.AllotmentsSeen); err != nil {
			return err
		}
	}
	for _, w := range c.Accepted {
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.build_up_weighing SET accepted_by=$4,accepted_at=$5,accept_entered_at=$6,accept_reason=$7
            WHERE tenant_id=$1 AND execution_id=$2 AND weighing_no=$3 AND accepted_at IS NULL`,
			tenant, id, w.No, w.AcceptedBy, w.AcceptedAt, w.AcceptEnteredAt, w.AcceptReason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: weighing %d of %s", bentorepo.ErrConflict, w.No, id)
		}
	}
	for _, t := range c.TakeBacks { // before its reopening (check_build_up_reopen)
		ev := t.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_takeback (tenant_id,execution_id,completion_no,reason,evidence_source,evidence_reference,
            evidence_sha256,evidence_occurred_at,taken_back_by,taken_back_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			tenant, id, t.CompletionNo, t.Reason, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, t.By, t.At, t.EnteredAt); err != nil {
			return err
		}
	}
	for _, w := range c.Reweighings {
		ev := w.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_reweighing (tenant_id,execution_id,reweighing_no,completion_no,reversals_seen,
            weighed_by_party,evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,gross_kg,tare_kg,nets_kg,cargo_kg,expected_g,
            tolerance_bp,tolerance_floor_kg,settings_version,tolerance_g,variance,recorded_by,recorded_at,entered_at,accepted_by,accepted_at,
            accept_entered_at,accept_reason) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27)`,
			tenant, id, w.No, w.CompletionNo, w.ReversalsSeen, w.WeighedBy, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, w.GrossKg, w.TareKg,
			w.NetsKg, w.CargoKg, w.ExpectedGrams, w.ToleranceBP, w.FloorKg, w.SettingsVersion, w.ToleranceGrams, w.Variance, w.By, w.At, w.EnteredAt,
			orNull(w.AcceptedBy), orNull(w.AcceptedAt), orNull(w.AcceptEnteredAt), orNull(w.AcceptReason)); err != nil {
			return err
		}
	}
	for _, w := range c.AcceptedReweighings {
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.build_up_reweighing SET accepted_by=$4,accepted_at=$5,accept_entered_at=$6,accept_reason=$7
            WHERE tenant_id=$1 AND execution_id=$2 AND reweighing_no=$3 AND accepted_at IS NULL`,
			tenant, id, w.No, w.AcceptedBy, w.AcceptedAt, w.AcceptEnteredAt, w.AcceptReason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: re-weighing %d of %s", bentorepo.ErrConflict, w.No, id)
		}
	}
	for _, r := range c.Reopens {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_reopen (tenant_id,execution_id,completion_no,reason,reopened_by,reopened_at,entered_at,
            tag_reference,tag_sha256,tag_occurred_at,closed_by,closed_at,closed_entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			tenant, id, r.No, r.Reason, r.By, r.At, r.EnteredAt, r.Tag.Reference, orNull(r.Tag.SHA256), r.Tag.OccurredAt, r.ClosedBy, r.ClosedAt,
			r.ClosedEnteredAt); err != nil {
			return err
		}
	}
	for _, h := range c.HandOvers {
		ev := h.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_handover (tenant_id,execution_id,completion_no,evidence_source,evidence_reference,
            evidence_sha256,evidence_occurred_at,handed_over_by,handed_over_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			tenant, id, h.CompletionNo, ev.Source, ev.Reference, orNull(ev.SHA256), ev.OccurredAt, h.By, h.At, h.EnteredAt); err != nil {
			return err
		}
	}
	for _, d := range c.Completions {
		var limit any
		if d.LimitKg > 0 {
			limit = d.LimitKg
		}
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.build_up_completion (tenant_id,execution_id,uld_record_no,check_no,weighing_no,contour_passed,
            contour,position_pending,security_seal,tag_destination,gross_kg,cargo_kg,chargeable_kg,deducted_tare_kg,allowance_unverified,limit_kg,
            limit_source,completed_by,completed_at,entered_at,completion_no,cargo_aircraft_only)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
			tenant, id, d.ULDNo, d.CheckNo, d.WeighingNo, d.ContourPassed, orNull(d.Contour), d.PositionPending, orNull(d.SecuritySeal),
			d.TagDestination, d.GrossKg, d.CargoKg, d.ChargeableKg, d.DeductedTareKg, d.AllowanceUnverified, limit, orNull(d.LimitSource),
			d.By, d.At, d.EnteredAt, d.No, d.CargoAircraftOnly); err != nil {
			return err
		}
	}
	return nil
}
