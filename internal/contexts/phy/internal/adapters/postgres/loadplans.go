package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	app "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// LoadPlanStore keeps the bookings' load plan confirmations (V2.123): a header and its ULD and house rows, written in
// one transaction.
type LoadPlanStore struct{ DB *bentopg.DB }

var _ app.LoadPlanStore = LoadPlanStore{}

type loadPlanULDRow struct {
	ExecutionID  string `json:"execution_id"`
	CompletionNo int    `json:"completion_no"`
	CargoKg      int64  `json:"cargo_kg"`
}

type loadPlanHouseRow struct {
	ShipmentID   string `json:"shipment_id"`
	EntryNo      int    `json:"entry_no"`
	LinkNo       int    `json:"link_no"`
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
	var ulds, houses []byte
	var at, entered time.Time
	err = q.QueryRow(ctx, `SELECT p.confirmation_no, p.capacity_version, p.allowance_g, p.uld_g, p.loose_g, p.pieces, p.basis, p.confirmed_by,
          p.confirmed_at, p.entered_at,
          (SELECT coalesce(json_agg(u ORDER BY u.execution_id), '[]') FROM cargo_phy.load_plan_confirmation_uld u WHERE u.tenant_id = p.tenant_id
            AND u.consolidation_id = p.consolidation_id AND u.booking_id = p.booking_id AND u.confirmation_no = p.confirmation_no),
          (SELECT coalesce(json_agg(h ORDER BY h.shipment_id), '[]') FROM cargo_phy.load_plan_confirmation_house h WHERE h.tenant_id = p.tenant_id
            AND h.consolidation_id = p.consolidation_id AND h.booking_id = p.booking_id AND h.confirmation_no = p.confirmation_no)
        FROM cargo_phy.load_plan_confirmation p WHERE p.tenant_id=$1 AND p.consolidation_id=$2 AND p.booking_id=$3
        ORDER BY p.confirmation_no DESC LIMIT 1`, string(tenant), string(consolidation), booking).Scan(&p.No, &p.CapacityVersion, &p.AllowanceGrams,
		&p.ULDGrams, &p.LooseGrams, &p.Pieces, &p.Basis, &p.By, &at, &entered, &ulds, &houses)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.At, p.EnteredAt = utc(at), utc(entered)
	var us []loadPlanULDRow
	var hs []loadPlanHouseRow
	if err = errors.Join(json.Unmarshal(ulds, &us), json.Unmarshal(houses, &hs)); err != nil {
		return nil, err
	}
	for _, u := range us {
		p.ULDs = append(p.ULDs, phy.ConfirmedULD{ExecutionID: phy.LoadExecutionID(u.ExecutionID), CompletionNo: u.CompletionNo, CargoKg: u.CargoKg})
	}
	for _, h := range hs {
		p.Houses = append(p.Houses, phy.ConfirmedHouse{ShipmentID: phy.ShipmentID(h.ShipmentID), EntryNo: h.EntryNo, LinkNo: h.LinkNo,
			PlannedPacks: h.PlannedPacks, ULDPacks: h.ULDPacks, LoosePacks: h.LoosePacks, LooseGrams: h.LooseG})
	}
	return p, nil
}

// Insert writes the header first and then its rows; the database checks the rows against the header and PHY's facts
// at commit.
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
	for _, u := range p.ULDs {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.load_plan_confirmation_uld (tenant_id,consolidation_id,booking_id,confirmation_no,execution_id,
              completion_no,cargo_kg) VALUES ($1,$2,$3,$4,$5,$6,$7)`, tenant, consolidation, p.BookingID, p.No, string(u.ExecutionID), u.CompletionNo,
			u.CargoKg); err != nil {
			return err
		}
	}
	for _, h := range p.Houses {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_phy.load_plan_confirmation_house (tenant_id,consolidation_id,booking_id,confirmation_no,shipment_id,
              entry_no,link_no,planned_packs,uld_packs,loose_packs,loose_g) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, tenant, consolidation,
			p.BookingID, p.No, string(h.ShipmentID), h.EntryNo, h.LinkNo, h.PlannedPacks, h.ULDPacks, h.LoosePacks, h.LooseGrams); err != nil {
			return err
		}
	}
	return nil
}
