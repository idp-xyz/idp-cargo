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
)

// LoadPlanStore keeps the bookings' load plan confirmations (V2.123): a header and its ULD and house rows, written in
// one transaction.
type LoadPlanStore struct{ DB *bentopg.DB }

var _ app.LoadPlanStore = LoadPlanStore{}

type loadPlanLineRow struct {
	LineNo     int   `json:"line_no"`
	AllowanceG int64 `json:"allowance_g"`
	ULDG       int64 `json:"uld_g"`
	LooseG     int64 `json:"loose_g"`
}

type loadPlanULDRow struct {
	ExecutionID  string `json:"execution_id"`
	LineNo       int    `json:"line_no"`
	CompletionNo int    `json:"completion_no"`
	ReweighingNo *int   `json:"reweighing_no"`
	CargoKg      int64  `json:"cargo_kg"`
}

type loadPlanHouseRow struct {
	ShipmentID   string `json:"shipment_id"`
	EntryNo      int    `json:"entry_no"`
	LinkNo       int    `json:"link_no"`
	LineNo       int    `json:"line_no"`
	PlannedPacks int64  `json:"planned_packs"`
	ULDPacks     int64  `json:"uld_packs"`
	LoosePacks   int64  `json:"loose_packs"`
	LooseG       int64  `json:"loose_g"`
}

func (s LoadPlanStore) Latest(ctx context.Context, tenant phy.TenantID, consolidation phy.ConsolidationID, booking string) (*phy.LoadPlanConfirmation, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, err
	}
	p := &phy.LoadPlanConfirmation{TenantID: tenant, ConsolidationID: consolidation, BookingID: booking}
	var lines, ulds, houses []byte
	var at, entered time.Time
	err = q.QueryRow(ctx, `SELECT p.confirmation_no, p.capacity_version, p.allowance_g, p.uld_g, p.loose_g, p.pieces, p.basis, p.confirmed_by,
          p.confirmed_at, p.entered_at,
          (SELECT coalesce(json_agg(l ORDER BY l.line_no), '[]') FROM cargo_phy.load_plan_confirmation_line l WHERE l.tenant_id = p.tenant_id
            AND l.consolidation_id = p.consolidation_id AND l.booking_id = p.booking_id AND l.confirmation_no = p.confirmation_no),
          (SELECT coalesce(json_agg(u ORDER BY u.execution_id), '[]') FROM cargo_phy.load_plan_confirmation_uld u WHERE u.tenant_id = p.tenant_id
            AND u.consolidation_id = p.consolidation_id AND u.booking_id = p.booking_id AND u.confirmation_no = p.confirmation_no),
          (SELECT coalesce(json_agg(h ORDER BY h.shipment_id), '[]') FROM cargo_phy.load_plan_confirmation_house h WHERE h.tenant_id = p.tenant_id
            AND h.consolidation_id = p.consolidation_id AND h.booking_id = p.booking_id AND h.confirmation_no = p.confirmation_no)
        FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id=$1 AND p.consolidation_id=$2 AND p.booking_id=$3
        ORDER BY p.confirmation_no DESC LIMIT 1`, string(tenant), string(consolidation), booking).Scan(&p.No, &p.CapacityVersion, &p.AllowanceGrams,
		&p.ULDGrams, &p.LooseGrams, &p.Pieces, &p.Basis, &p.By, &at, &entered, &lines, &ulds, &houses)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.At, p.EnteredAt = utc(at), utc(entered)
	var ls []loadPlanLineRow
	var us []loadPlanULDRow
	var hs []loadPlanHouseRow
	if err = errors.Join(json.Unmarshal(lines, &ls), json.Unmarshal(ulds, &us), json.Unmarshal(houses, &hs)); err != nil {
		return nil, err
	}
	for _, l := range ls {
		p.Lines = append(p.Lines, phy.ConfirmedLine{Line: l.LineNo, AllowanceGrams: l.AllowanceG, ULDGrams: l.ULDG, LooseGrams: l.LooseG})
	}
	for _, u := range us {
		c := phy.ConfirmedULD{ExecutionID: phy.LoadExecutionID(u.ExecutionID), Line: u.LineNo, CompletionNo: u.CompletionNo, CargoKg: u.CargoKg}
		if u.ReweighingNo != nil {
			c.ReweighingNo = *u.ReweighingNo
		}
		p.ULDs = append(p.ULDs, c)
	}
	for _, h := range hs {
		p.Houses = append(p.Houses, phy.ConfirmedHouse{ShipmentID: phy.ShipmentID(h.ShipmentID), EntryNo: h.EntryNo, LinkNo: h.LinkNo, Line: h.LineNo,
			PlannedPacks: h.PlannedPacks, ULDPacks: h.ULDPacks, LoosePacks: h.LoosePacks, LooseGrams: h.LooseG})
	}
	return p, nil
}

// Insert writes the header first, then its lines, ULDs and houses; the database checks the rows against PHY's facts as
// they come, and the set at commit.
func (s LoadPlanStore) Insert(ctx context.Context, p *phy.LoadPlanConfirmation) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	tenant, consolidation := string(p.TenantID), string(p.ConsolidationID)
	if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.load_plan_confirmation (tenant_id,consolidation_id,booking_id,confirmation_no,capacity_version,
          allowance_g,uld_g,loose_g,pieces,basis,confirmed_by,confirmed_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		tenant, consolidation, p.BookingID, p.No, p.CapacityVersion, p.AllowanceGrams, p.ULDGrams, p.LooseGrams, p.Pieces, p.Basis, p.By, p.At,
		p.EnteredAt); err != nil {
		return err
	}
	for _, l := range p.Lines {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.load_plan_confirmation_line (tenant_id,consolidation_id,booking_id,confirmation_no,line_no,
              allowance_g,uld_g,loose_g) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, tenant, consolidation, p.BookingID, p.No, l.Line, l.AllowanceGrams, l.ULDGrams,
			l.LooseGrams); err != nil {
			return err
		}
	}
	for _, u := range p.ULDs {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.load_plan_confirmation_uld (tenant_id,consolidation_id,booking_id,confirmation_no,execution_id,
              completion_no,cargo_kg,line_no,reweighing_no) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, tenant, consolidation, p.BookingID, p.No,
			string(u.ExecutionID), u.CompletionNo, u.CargoKg, u.Line, orNull(int64(u.ReweighingNo))); err != nil {
			return err
		}
	}
	for _, h := range p.Houses {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.load_plan_confirmation_house (tenant_id,consolidation_id,booking_id,confirmation_no,shipment_id,
              entry_no,link_no,planned_packs,uld_packs,loose_packs,loose_g,line_no) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, tenant, consolidation,
			p.BookingID, p.No, string(h.ShipmentID), h.EntryNo, h.LinkNo, h.PlannedPacks, h.ULDPacks, h.LoosePacks, h.LooseGrams, h.Line); err != nil {
			return err
		}
	}
	for _, l := range p.Lots { // V2.135 (HO-N1): each loose lot's measurement, which the database's gates compare
		if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.load_plan_confirmation_lot (tenant_id,consolidation_id,booking_id,confirmation_no,lot_id,
              measurement_no) VALUES ($1,$2,$3,$4,$5,$6)`, tenant, consolidation, p.BookingID, p.No, string(l.LotID), l.MeasurementNo); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "load_plan_confirmation_lot_rules" {
				// a re-measure committed since the plan was checked (the review of V2.135, L4): check it again
				return fmt.Errorf("%w: lot %s was measured again while the plan was confirmed", bentorepo.ErrConflict, l.LotID)
			}
			return err
		}
	}
	return nil
}
