// Package postgres persists FUL shipments, command receipts and Outbox events in the tenant's RLS scope.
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
	app "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/application"
	ful "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// ShipmentStore loads and writes shipments. Load locks the shipment row before reading, so commands on
// one shipment run one after another; Read takes no lock.
type ShipmentStore struct{ DB *bentopg.DB }

func (s ShipmentStore) Load(ctx context.Context, tenant ful.TenantID, id ful.ShipmentID) (*ful.Shipment, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var one int
	err = q.QueryRow(ctx, `SELECT 1 FROM cargo_ful.shipment WHERE tenant_id=$1 AND shipment_id=$2 FOR NO KEY UPDATE`,
		string(tenant), string(id)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, bentorepo.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	return readShipment(ctx, q, tenant, id)
}

func (s ShipmentStore) Read(ctx context.Context, tenant ful.TenantID, id ful.ShipmentID) (*ful.Shipment, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return readShipment(ctx, q, tenant, id)
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Rows of the child tables as json_agg renders them; NULL columns read as zero values.
type obligationRow struct {
	EntryNo           int       `json:"entry_no"`
	ObligationID      string    `json:"obligation_id"`
	ObligationVersion int64     `json:"obligation_version"`
	OrderID           string    `json:"order_id"`
	CustomerPartyID   string    `json:"customer_party_id"`
	LegalEntityID     string    `json:"legal_entity_id"`
	Packs             int64     `json:"packs"`
	PackageType       string    `json:"package_type"`
	GrossWeightUnit   string    `json:"gross_weight_unit"`
	GrossWeight       int64     `json:"gross_weight"`
	VolumeUnit        string    `json:"volume_unit"`
	Volume            int64     `json:"volume"`
	PartPacks         int64     `json:"part_packs"`
	PartGrossWeight   int64     `json:"part_gross_weight"`
	PartVolume        int64     `json:"part_volume"`
	AddedBy           string    `json:"added_by"`
	AddedAt           time.Time `json:"added_at"`
	ReleasedBy        string    `json:"released_by"`
	ReleasedAt        time.Time `json:"released_at"`
	GoodsDescription  string    `json:"goods_description"`
	QuoteID           string    `json:"quote_id"`
	QuoteRevision     int64     `json:"quote_revision"`
}

type planRow struct {
	PlanNo            int       `json:"plan_no"`
	Change            string    `json:"change"`
	TransportMode     string    `json:"transport_mode"`
	ContainerMode     string    `json:"container_mode"`
	OriginScheme      string    `json:"origin_scheme"`
	OriginCode        string    `json:"origin_code"`
	DestinationScheme string    `json:"destination_scheme"`
	DestinationCode   string    `json:"destination_code"`
	DepartureFrom     time.Time `json:"departure_from"`
	DepartureUntil    time.Time `json:"departure_until"`
	ScopePacks        int64     `json:"scope_packs"`
	ScopeWeightUnit   string    `json:"scope_weight_unit"`
	ScopeWeight       int64     `json:"scope_weight"`
	ScopeVolumeUnit   string    `json:"scope_volume_unit"`
	ScopeVolume       int64     `json:"scope_volume"`
	Reason            string    `json:"reason"`
	WrittenBy         string    `json:"written_by"`
	WrittenAt         time.Time `json:"written_at"`
	OriginIATA        string    `json:"origin_iata"`
	DestinationIATA   string    `json:"destination_iata"`
	LocationEdition   string    `json:"location_edition"`
	EnteredAt         time.Time `json:"entered_at"`
}

type attachmentRow struct {
	AttachmentNo       int       `json:"attachment_no"`
	Stage              string    `json:"stage"`
	ConsolidationID    string    `json:"consolidation_id"`
	MembershipEntryNo  int       `json:"membership_entry_no"`
	MembershipRevision int64     `json:"membership_revision"`
	AttachedFrom       time.Time `json:"attached_from"`
	RecordedBy         string    `json:"recorded_by"`
	RecordedAt         time.Time `json:"recorded_at"`
	EnteredAt          time.Time `json:"entered_at"`
	EndedBy            string    `json:"ended_by"`
	EndedAt            time.Time `json:"ended_at"`
	EndReason          string    `json:"end_reason"`
	EndEnteredAt       time.Time `json:"end_entered_at"`
}

type evidenceRow struct {
	EvidenceNo         int    `json:"evidence_no"`
	Digest             string `json:"digest"`
	Lots               int    `json:"lots"`
	ReceiptComplete    bool   `json:"receipt_complete"`
	ReceivedPacks      int64  `json:"received_packs"`
	ReceivedWeightUnit string `json:"received_weight_unit"`
	ReceivedWeight     int64  `json:"received_weight"`
	ReceivedVolumeUnit string `json:"received_volume_unit"`
	ReceivedVolume     int64  `json:"received_volume"`
	ConsolidationID    string `json:"consolidation_id"`
	TenderedPacks      int64  `json:"tendered_packs"`
	TenderedWeightUnit string `json:"tendered_weight_unit"`
	TenderedWeight     int64  `json:"tendered_weight"`
	TenderedVolumeUnit string `json:"tendered_volume_unit"`
	TenderedVolume     int64  `json:"tendered_volume"`
	Departed           int64  `json:"departed"`
	Arrived            int64  `json:"arrived"`
	Offloaded          int64  `json:"offloaded"`
	Security           string `json:"security"`
	OpenDiscrepancies  int    `json:"open_discrepancies"`
	OpenULDPacks       int64  `json:"open_uld_packs"`
	Screenings         []struct {
		LotID      string    `json:"lot_id"`
		Outcome    string    `json:"outcome"`
		Screener   string    `json:"screener"`
		Method     string    `json:"method"`
		Reference  string    `json:"reference"`
		ScreenedAt time.Time `json:"screened_at"`
	} `json:"screenings"`
	Stuffings []struct {
		ExecutionID     string    `json:"execution_id"`
		LoadUnitNo      int       `json:"load_unit_no"`
		TypeCode        string    `json:"type_code"`
		Packs           int64     `json:"packs"`
		GrossWeightUnit string    `json:"gross_weight_unit"`
		GrossWeight     int64     `json:"gross_weight"`
		VolumeUnit      string    `json:"volume_unit"`
		Volume          int64     `json:"volume"`
		LineNos         []int     `json:"line_nos"`
		Seal            string    `json:"seal"`
		SealSHA256      string    `json:"seal_sha256"`
		SealedAt        time.Time `json:"sealed_at"`
	} `json:"stuffings"`
	Flights []struct {
		Transport string `json:"transport"`
		Departed  int64  `json:"departed"`
		Arrived   int64  `json:"arrived"`
		Offloaded int64  `json:"offloaded"`
	} `json:"flights"`
	ULDs []struct {
		ExecutionID      string `json:"execution_id"`
		Number           string `json:"uld_number"`
		Type             string `json:"uld_type"`
		Owner            string `json:"uld_owner"`
		TareKg           int64  `json:"tare_kg"`
		NetsKg           int64  `json:"nets_kg"`
		GrossKg          int64  `json:"gross_kg"`
		CargoKg          int64  `json:"cargo_kg"`
		ChargeableKg     int64  `json:"chargeable_kg"`
		WeightCovers     bool   `json:"weight_covers"`
		Pieces           int64  `json:"uld_pieces"`
		HousePieces      int64  `json:"house_pieces"`
		HouseWeightUnit  string `json:"house_weight_unit"`
		HouseWeightValue int64  `json:"house_weight"`
		HouseVolumeUnit  string `json:"house_volume_unit"`
		HouseVolumeValue int64  `json:"house_volume"`
		HandedOver       bool   `json:"handed_over"`
	} `json:"ulds"`
	ExecutionStatus string    `json:"execution_status"`
	DepartedFinal   int64     `json:"departed_final"`
	RecordedBy      string    `json:"recorded_by"`
	RecordedAt      time.Time `json:"recorded_at"`
	EnteredAt       time.Time `json:"entered_at"`
}

func (e evidenceRow) version() ful.EvidenceVersion {
	var screenings []ful.Screening
	for _, s := range e.Screenings {
		screenings = append(screenings, ful.Screening{LotID: s.LotID, Outcome: s.Outcome, Screener: s.Screener, Method: s.Method, Reference: s.Reference,
			ScreenedAt: utc(s.ScreenedAt)})
	}
	var stuffings []ful.Stuffing
	for _, s := range e.Stuffings {
		stuffings = append(stuffings, ful.Stuffing{ExecutionID: s.ExecutionID, LoadUnitNo: s.LoadUnitNo, TypeCode: s.TypeCode,
			Scope: ful.CargoScope{Packs: s.Packs, GrossWeight: quantity(s.GrossWeightUnit, s.GrossWeight), Volume: quantity(s.VolumeUnit, s.Volume)},
			Lines: s.LineNos, Seal: s.Seal, SealSHA256: s.SealSHA256, SealedAt: utc(s.SealedAt)})
	}
	var flights []ful.Flight
	for _, f := range e.Flights {
		flights = append(flights, ful.Flight{Transport: f.Transport, Departed: f.Departed, Arrived: f.Arrived, Offloaded: f.Offloaded})
	}
	var ulds []ful.ULDLoad
	for _, u := range e.ULDs {
		ulds = append(ulds, ful.ULDLoad{ExecutionID: u.ExecutionID, Number: u.Number, Type: u.Type, Owner: u.Owner, TareKg: u.TareKg, NetsKg: u.NetsKg,
			GrossKg: u.GrossKg, CargoKg: u.CargoKg, ChargeableKg: u.ChargeableKg, WeightCovers: u.WeightCovers, Pieces: u.Pieces, HousePieces: u.HousePieces,
			HouseWeight: quantity(u.HouseWeightUnit, u.HouseWeightValue), HouseVolume: quantity(u.HouseVolumeUnit, u.HouseVolumeValue),
			HandedOver: u.HandedOver})
	}
	return ful.EvidenceVersion{No: e.EvidenceNo, Digest: e.Digest, Execution: ful.ExecutionStatus(e.ExecutionStatus), Final: e.DepartedFinal, By: e.RecordedBy,
		At: utc(e.RecordedAt), EnteredAt: utc(e.EnteredAt), Evidence: ful.LoadEvidence{Lots: e.Lots, ReceiptComplete: e.ReceiptComplete,
			Received: ful.CargoScope{Packs: e.ReceivedPacks, GrossWeight: quantity(e.ReceivedWeightUnit, e.ReceivedWeight),
				Volume: quantity(e.ReceivedVolumeUnit, e.ReceivedVolume)},
			ConsolidationID: e.ConsolidationID,
			Tendered: ful.CargoScope{Packs: e.TenderedPacks, GrossWeight: quantity(e.TenderedWeightUnit, e.TenderedWeight),
				Volume: quantity(e.TenderedVolumeUnit, e.TenderedVolume)},
			Departed: e.Departed, Arrived: e.Arrived, Offloaded: e.Offloaded, Security: ful.Security(e.Security),
			OpenDiscrepancies: e.OpenDiscrepancies, Screenings: screenings, Stuffings: stuffings, Flights: flights, ULDs: ulds, OpenULDPacks: e.OpenULDPacks}}
}

type linkRow struct {
	LinkNo           int       `json:"link_no"`
	Stage            string    `json:"stage"`
	PlanNo           int       `json:"plan_no"`
	BookingID        string    `json:"booking_id"`
	BookingRevision  int64     `json:"booking_revision"`
	TransportMode    string    `json:"transport_mode"`
	ConsolidationID  string    `json:"consolidation_id"`
	CapacityVersion  int       `json:"capacity_version"`
	LineNo           int       `json:"line_no"`
	CarrierReference string    `json:"carrier_reference"`
	LinkedBy         string    `json:"linked_by"`
	LinkedAt         time.Time `json:"linked_at"`
	EnteredAt        time.Time `json:"entered_at"`
	Legs             []struct {
		LoadingScheme   string    `json:"loading_scheme"`
		LoadingCode     string    `json:"loading_code"`
		DischargeScheme string    `json:"discharge_scheme"`
		DischargeCode   string    `json:"discharge_code"`
		Flight          string    `json:"flight"`
		Vessel          string    `json:"vessel"`
		Voyage          string    `json:"voyage"`
		ETD             time.Time `json:"etd"`
		ETA             time.Time `json:"eta"`
	} `json:"legs"`
}

func (l linkRow) link() ful.CapacityLink {
	out := ful.CapacityLink{No: l.LinkNo, Stage: l.Stage, PlanNo: l.PlanNo, By: l.LinkedBy, At: utc(l.LinkedAt), EnteredAt: utc(l.EnteredAt),
		Capacity: ful.Capacity{BookingID: l.BookingID, BookingRevision: l.BookingRevision, Mode: ful.TransportMode(l.TransportMode),
			ConsolidationID: l.ConsolidationID, CapacityVersion: l.CapacityVersion, Line: l.LineNo, CarrierReference: l.CarrierReference}}
	for _, g := range l.Legs {
		out.Legs = append(out.Legs, ful.CapacityLeg{Loading: location(g.LoadingScheme, g.LoadingCode), Discharge: location(g.DischargeScheme, g.DischargeCode),
			Flight: g.Flight, Vessel: g.Vessel, Voyage: g.Voyage, ETD: utc(g.ETD), ETA: utc(g.ETA)})
	}
	return out
}

type answerRow struct {
	AnswerNo    int       `json:"answer_no"`
	LinkNo      int       `json:"link_no"`
	Answer      string    `json:"answer"`
	EvidenceRef string    `json:"evidence_ref"`
	WindowFrom  time.Time `json:"window_from"`
	WindowUntil time.Time `json:"window_until"`
	AnsweredBy  string    `json:"answered_by"`
	AnsweredAt  time.Time `json:"answered_at"`
	EnteredAt   time.Time `json:"entered_at"`
}

func location(scheme, code string) kernel.LocationCode {
	return kernel.LocationCode{Scheme: kernel.LocationScheme(scheme), Code: code}
}

// place returns a location's scheme and code for two nullable columns.
func place(l kernel.LocationCode) (any, any) {
	if l.IsZero() {
		return nil, nil
	}
	return string(l.Scheme), l.Code
}

type confirmationRow struct {
	PlanNo      int       `json:"plan_no"`
	ConfirmedBy string    `json:"confirmed_by"`
	ConfirmedAt time.Time `json:"confirmed_at"`
	EnteredAt   time.Time `json:"entered_at"`
}

func quantity(unit string, amount int64) kernel.Quantity {
	return kernel.Quantity{Unit: kernel.UnitCode(unit), Amount: amount}
}

// orNull returns nil for a zero value, so that the column stores NULL.
func orNull[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

func utc(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC()
}

// readShipment reads a shipment with its obligations, plan versions and confirmations in one statement,
// so all come from one snapshot even without a lock.
func readShipment(ctx context.Context, q queryRower, tenant ful.TenantID, id ful.ShipmentID) (*ful.Shipment, int64, error) {
	st := ful.ShipmentState{TenantID: tenant, ShipmentID: id}
	var status string
	var cancelledBy, cancelReason *string
	var cancelledAt *time.Time
	var revision int64
	var obligationJSON, planJSON, confirmationJSON, attachmentJSON, evidenceJSON, linkJSON, answerJSON []byte
	err := q.QueryRow(ctx, `SELECT s.customer_party_id, s.legal_entity_id, s.status, s.cancelled_by, s.cancelled_at, s.cancel_reason, s.revision,
        (SELECT coalesce(json_agg(o ORDER BY o.entry_no), '[]') FROM cargo_ful.shipment_obligation o
          WHERE o.tenant_id=s.tenant_id AND o.shipment_id=s.shipment_id),
        (SELECT coalesce(json_agg(p ORDER BY p.plan_no), '[]') FROM cargo_ful.shipment_plan_version p
          WHERE p.tenant_id=s.tenant_id AND p.shipment_id=s.shipment_id),
        (SELECT coalesce(json_agg(c ORDER BY c.plan_no), '[]') FROM cargo_ful.shipment_plan_confirmation c
          WHERE c.tenant_id=s.tenant_id AND c.shipment_id=s.shipment_id),
        (SELECT coalesce(json_agg(a ORDER BY a.attachment_no), '[]') FROM cargo_ful.shipment_consol_attachment a
          WHERE a.tenant_id=s.tenant_id AND a.shipment_id=s.shipment_id),
        (SELECT coalesce(json_agg(to_jsonb(e) || jsonb_build_object('screenings',
            (SELECT coalesce(jsonb_agg(to_jsonb(x) ORDER BY x.screening_no), '[]') FROM cargo_ful.shipment_load_evidence_screening x
              WHERE x.tenant_id=e.tenant_id AND x.shipment_id=e.shipment_id AND x.evidence_no=e.evidence_no),
            'stuffings', (SELECT coalesce(jsonb_agg(to_jsonb(x) ORDER BY x.stuffing_no), '[]') FROM cargo_ful.shipment_load_evidence_stuffing x
              WHERE x.tenant_id=e.tenant_id AND x.shipment_id=e.shipment_id AND x.evidence_no=e.evidence_no),
            'flights', (SELECT coalesce(jsonb_agg(to_jsonb(x) ORDER BY x.flight_no), '[]') FROM cargo_ful.shipment_load_evidence_flight x
              WHERE x.tenant_id=e.tenant_id AND x.shipment_id=e.shipment_id AND x.evidence_no=e.evidence_no),
            'ulds', (SELECT coalesce(jsonb_agg(to_jsonb(x) ORDER BY x.uld_no), '[]') FROM cargo_ful.shipment_load_evidence_uld x
              WHERE x.tenant_id=e.tenant_id AND x.shipment_id=e.shipment_id AND x.evidence_no=e.evidence_no)) ORDER BY e.evidence_no), '[]')
          FROM cargo_ful.shipment_load_evidence e WHERE e.tenant_id=s.tenant_id AND e.shipment_id=s.shipment_id),
        (SELECT coalesce(json_agg(to_jsonb(l) || jsonb_build_object('legs',
            (SELECT coalesce(jsonb_agg(to_jsonb(g) ORDER BY g.leg_no), '[]') FROM cargo_ful.shipment_capacity_link_leg g
              WHERE g.tenant_id=l.tenant_id AND g.shipment_id=l.shipment_id AND g.link_no=l.link_no)) ORDER BY l.link_no), '[]')
          FROM cargo_ful.shipment_capacity_link l WHERE l.tenant_id=s.tenant_id AND l.shipment_id=s.shipment_id),
        (SELECT coalesce(json_agg(d ORDER BY d.answer_no), '[]') FROM cargo_ful.shipment_date_answer d
          WHERE d.tenant_id=s.tenant_id AND d.shipment_id=s.shipment_id)
      FROM cargo_ful.shipment s WHERE s.tenant_id=$1 AND s.shipment_id=$2`, string(tenant), string(id)).Scan(
		&st.CustomerPartyID, &st.LegalEntityID, &status, &cancelledBy, &cancelledAt, &cancelReason, &revision,
		&obligationJSON, &planJSON, &confirmationJSON, &attachmentJSON, &evidenceJSON, &linkJSON, &answerJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, bentorepo.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	var obligations []obligationRow
	var plans []planRow
	var confirmations []confirmationRow
	var attachments []attachmentRow
	var evidence []evidenceRow
	var links []linkRow
	var answers []answerRow
	if err = errors.Join(json.Unmarshal(obligationJSON, &obligations), json.Unmarshal(planJSON, &plans),
		json.Unmarshal(confirmationJSON, &confirmations), json.Unmarshal(attachmentJSON, &attachments),
		json.Unmarshal(evidenceJSON, &evidence), json.Unmarshal(linkJSON, &links), json.Unmarshal(answerJSON, &answers)); err != nil {
		return nil, 0, err
	}
	for _, l := range links {
		st.Links = append(st.Links, l.link())
	}
	for _, a := range answers {
		st.Answers = append(st.Answers, ful.DateAnswer{No: a.AnswerNo, LinkNo: a.LinkNo, Answer: a.Answer, EvidenceRef: a.EvidenceRef,
			Window: kernel.ValidityInterval{From: utc(a.WindowFrom), Until: utc(a.WindowUntil)}, By: a.AnsweredBy, At: utc(a.AnsweredAt),
			EnteredAt: utc(a.EnteredAt)})
	}
	for _, e := range evidence {
		st.Evidence = append(st.Evidence, e.version())
	}
	st.Status = ful.ShipmentStatus(status)
	if cancelledAt != nil && cancelledBy != nil && cancelReason != nil {
		st.CancelledBy, st.CancelledAt, st.CancelReason = *cancelledBy, cancelledAt.UTC(), *cancelReason
	}
	for _, o := range obligations {
		st.Obligations = append(st.Obligations, ful.PlannedObligation{
			ObligationRef: ful.ObligationRef{ObligationID: ful.ObligationID(o.ObligationID), ObligationVersion: o.ObligationVersion,
				OrderID: o.OrderID, CustomerPartyID: o.CustomerPartyID, LegalEntityID: o.LegalEntityID, Packs: o.Packs,
				PackageType: o.PackageType, GrossWeight: quantity(o.GrossWeightUnit, o.GrossWeight), Volume: quantity(o.VolumeUnit, o.Volume),
				Description: o.GoodsDescription, QuoteID: o.QuoteID, QuoteRevision: o.QuoteRevision},
			Part:    ful.CargoScope{Packs: o.PartPacks, GrossWeight: quantity(o.GrossWeightUnit, o.PartGrossWeight), Volume: quantity(o.VolumeUnit, o.PartVolume)},
			AddedBy: o.AddedBy, AddedAt: utc(o.AddedAt), ReleasedBy: o.ReleasedBy, ReleasedAt: utc(o.ReleasedAt)})
	}
	for _, p := range plans {
		st.Plans = append(st.Plans, ful.PlanVersion{No: p.PlanNo, Change: ful.PlanChange(p.Change),
			Route: ful.Route{Mode: ful.TransportMode(p.TransportMode), ContainerMode: ful.ContainerMode(p.ContainerMode),
				Origin:      kernel.LocationCode{Scheme: kernel.LocationScheme(p.OriginScheme), Code: p.OriginCode},
				Destination: kernel.LocationCode{Scheme: kernel.LocationScheme(p.DestinationScheme), Code: p.DestinationCode},
				Departure:   kernel.ValidityInterval{From: utc(p.DepartureFrom), Until: utc(p.DepartureUntil)},
				OriginIATA:  p.OriginIATA, DestinationIATA: p.DestinationIATA, LocationEdition: p.LocationEdition},
			Scope:  ful.CargoScope{Packs: p.ScopePacks, GrossWeight: quantity(p.ScopeWeightUnit, p.ScopeWeight), Volume: quantity(p.ScopeVolumeUnit, p.ScopeVolume)},
			Reason: p.Reason, By: p.WrittenBy, At: utc(p.WrittenAt), EnteredAt: utc(p.EnteredAt)})
	}
	for _, c := range confirmations {
		st.Confirmations = append(st.Confirmations, ful.Confirmation{PlanNo: c.PlanNo, By: c.ConfirmedBy, At: utc(c.ConfirmedAt), EnteredAt: utc(c.EnteredAt)})
	}
	for i, a := range attachments {
		if a.AttachmentNo != i+1 {
			return nil, 0, fmt.Errorf("%w: consol attachments of shipment %s are not numbered from 1", ful.ErrInvalidShipment, id)
		}
		st.Attachments = append(st.Attachments, ful.ConsolAttachment{Stage: a.Stage, ConsolidationID: a.ConsolidationID,
			MembershipEntryNo: a.MembershipEntryNo, MembershipRevision: a.MembershipRevision, AttachedFrom: utc(a.AttachedFrom),
			RecordedBy: a.RecordedBy, RecordedAt: utc(a.RecordedAt), EnteredAt: utc(a.EnteredAt), EndedBy: a.EndedBy,
			EndedAt: utc(a.EndedAt), EndReason: ful.AttachmentEnd(a.EndReason), EndEnteredAt: utc(a.EndEnteredAt)})
	}
	shipment, err := ful.RestoreShipment(st)
	return shipment, revision, err
}

// Insert writes a new shipment at revision 1 with its first obligation and plan version.
func (s ShipmentStore) Insert(ctx context.Context, shipment *ful.Shipment) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := shipment.State()
	var revision int64
	err = q.QueryRow(ctx, `INSERT INTO cargo_ful.shipment (tenant_id,shipment_id,customer_party_id,legal_entity_id,status)
      VALUES ($1,$2,$3,$4,$5) RETURNING revision`,
		string(st.TenantID), string(st.ShipmentID), st.CustomerPartyID, st.LegalEntityID, string(st.Status)).Scan(&revision)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "shipment_pkey" {
		return 0, bentorepo.ErrAlreadyExists
	}
	if err != nil {
		return 0, err
	}
	return revision, s.writeAdded(ctx, q, shipment)
}

// Save writes the shipment's status and cancellation and what it added or released since it was loaded,
// if the stored revision is still the expected one.
func (s ShipmentStore) Save(ctx context.Context, shipment *ful.Shipment, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := shipment.State()
	var revision int64
	err = q.QueryRow(ctx, `UPDATE cargo_ful.shipment SET status=$3,cancelled_by=$5,cancelled_at=$6,cancel_reason=$7,revision=revision+1,updated_at=now()
      WHERE tenant_id=$1 AND shipment_id=$2 AND revision=$4 RETURNING revision`,
		string(st.TenantID), string(st.ShipmentID), string(st.Status), expected,
		orNull(st.CancelledBy), orNull(st.CancelledAt), orNull(st.CancelReason)).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, bentorepo.ErrConflict
	}
	if err != nil {
		return 0, err
	}
	for no, p := range shipment.ReleasedObligations() {
		tag, err := q.Exec(ctx, `UPDATE cargo_ful.shipment_obligation SET released_by=$4,released_at=$5
          WHERE tenant_id=$1 AND shipment_id=$2 AND entry_no=$3 AND released_at IS NULL`,
			string(st.TenantID), string(st.ShipmentID), no, p.ReleasedBy, p.ReleasedAt)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() != 1 {
			return 0, fmt.Errorf("%w: obligation entry %d of shipment %s", bentorepo.ErrConflict, no, st.ShipmentID)
		}
	}
	for no, a := range shipment.EndedAttachments() {
		tag, err := q.Exec(ctx, `UPDATE cargo_ful.shipment_consol_attachment SET ended_by=$4,ended_at=$5,end_reason=$6,end_entered_at=$7
          WHERE tenant_id=$1 AND shipment_id=$2 AND attachment_no=$3 AND ended_at IS NULL`,
			string(st.TenantID), string(st.ShipmentID), no, a.EndedBy, a.EndedAt, string(a.EndReason), a.EndEnteredAt)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() != 1 {
			return 0, fmt.Errorf("%w: consol attachment %d of shipment %s", bentorepo.ErrConflict, no, st.ShipmentID)
		}
	}
	return revision, s.writeAdded(ctx, q, shipment)
}

// writeAdded inserts the obligations, plan versions and confirmations added since the shipment was loaded.
func (s ShipmentStore) writeAdded(ctx context.Context, q bentopg.Executor, shipment *ful.Shipment) error {
	st := shipment.State()
	first := len(st.Obligations) - len(shipment.AddedObligations())
	for i, p := range shipment.AddedObligations() {
		_, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_obligation (tenant_id,shipment_id,entry_no,obligation_id,obligation_version,
            order_id,customer_party_id,legal_entity_id,packs,package_type,gross_weight_unit,gross_weight,volume_unit,volume,
            part_packs,part_gross_weight,part_volume,added_by,added_at,released_by,released_at,goods_description,quote_id,quote_revision)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
			string(st.TenantID), string(st.ShipmentID), first+i+1, string(p.ObligationID), p.ObligationVersion,
			p.OrderID, p.CustomerPartyID, p.LegalEntityID, p.Packs, p.PackageType, string(p.GrossWeight.Unit), p.GrossWeight.Amount,
			orNull(string(p.Volume.Unit)), orNull(p.Volume.Amount), p.Part.Packs, p.Part.GrossWeight.Amount, orNull(p.Part.Volume.Amount),
			p.AddedBy, p.AddedAt, orNull(p.ReleasedBy), orNull(p.ReleasedAt), orNull(p.Description), orNull(p.QuoteID), orNull(p.QuoteRevision))
		var pgErr *pgconn.PgError
		switch {
		case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "shipment_obligation_one_live_part":
			return fmt.Errorf("%w: %s", ful.ErrAlreadyPlanned, p.ObligationID)
		case errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "shipment_obligation_within_obligation":
			return fmt.Errorf("%w: %s", app.ErrPlannedElsewhere, p.ObligationID)
		}
		if err != nil {
			return err
		}
	}
	for _, p := range shipment.AddedPlans() {
		r := p.Route
		var originScheme, originCode, destinationScheme, destinationCode any
		if !r.Origin.IsZero() {
			originScheme, originCode = string(r.Origin.Scheme), r.Origin.Code
		}
		if !r.Destination.IsZero() {
			destinationScheme, destinationCode = string(r.Destination.Scheme), r.Destination.Code
		}
		if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_plan_version (tenant_id,shipment_id,plan_no,change,transport_mode,
            origin_scheme,origin_code,destination_scheme,destination_code,departure_from,departure_until,scope_packs,scope_weight_unit,
            scope_weight,scope_volume_unit,scope_volume,reason,written_by,written_at,origin_iata,destination_iata,location_edition,entered_at,
            container_mode) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
			string(st.TenantID), string(st.ShipmentID), p.No, string(p.Change), orNull(string(r.Mode)),
			originScheme, originCode, destinationScheme, destinationCode, orNull(r.Departure.From), orNull(r.Departure.Until),
			p.Scope.Packs, string(p.Scope.GrossWeight.Unit), p.Scope.GrossWeight.Amount, orNull(string(p.Scope.Volume.Unit)),
			orNull(p.Scope.Volume.Amount), orNull(p.Reason), p.By, p.At, orNull(r.OriginIATA), orNull(r.DestinationIATA),
			orNull(r.LocationEdition), orNull(p.EnteredAt), orNull(string(r.ContainerMode))); err != nil {
			return err
		}
	}
	for _, c := range shipment.AddedConfirmations() {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_plan_confirmation (tenant_id,shipment_id,plan_no,confirmed_by,confirmed_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6)`, string(st.TenantID), string(st.ShipmentID), c.PlanNo, c.By, c.At, orNull(c.EnteredAt)); err != nil {
			return err
		}
	}
	firstAttachment := len(st.Attachments) - len(shipment.AddedAttachments())
	for i, a := range shipment.AddedAttachments() {
		_, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_consol_attachment (tenant_id,shipment_id,attachment_no,stage,consolidation_id,
            membership_entry_no,membership_revision,attached_from,recorded_by,recorded_at,entered_at,ended_by,ended_at,end_reason,end_entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			string(st.TenantID), string(st.ShipmentID), firstAttachment+i+1, a.Stage, a.ConsolidationID, a.MembershipEntryNo,
			a.MembershipRevision, a.AttachedFrom, a.RecordedBy, a.RecordedAt, a.EnteredAt, orNull(a.EndedBy), orNull(a.EndedAt),
			orNull(string(a.EndReason)), orNull(a.EndEnteredAt))
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "shipment_consol_attachment_one_current" {
			return fmt.Errorf("%w: shipment %s has a current consol attachment on stage %s", bentorepo.ErrConflict, st.ShipmentID, a.Stage)
		}
		if err != nil {
			return err
		}
	}
	for _, v := range shipment.AddedEvidence() {
		e := v.Evidence
		if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_load_evidence (tenant_id,shipment_id,evidence_no,digest,lots,receipt_complete,
            received_packs,received_weight_unit,received_weight,received_volume_unit,received_volume,consolidation_id,tendered_packs,
            tendered_weight_unit,tendered_weight,tendered_volume_unit,tendered_volume,departed,arrived,offloaded,security,open_discrepancies,
            execution_status,recorded_by,recorded_at,entered_at,departed_final,open_uld_packs)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28)`,
			string(st.TenantID), string(st.ShipmentID), v.No, v.Digest, e.Lots, e.ReceiptComplete, e.Received.Packs,
			orNull(string(e.Received.GrossWeight.Unit)), e.Received.GrossWeight.Amount, orNull(string(e.Received.Volume.Unit)), e.Received.Volume.Amount,
			orNull(e.ConsolidationID), e.Tendered.Packs, orNull(string(e.Tendered.GrossWeight.Unit)), e.Tendered.GrossWeight.Amount,
			orNull(string(e.Tendered.Volume.Unit)), e.Tendered.Volume.Amount, e.Departed, e.Arrived, e.Offloaded, orNull(string(e.Security)),
			e.OpenDiscrepancies, string(v.Execution), v.By, v.At, v.EnteredAt, v.Final, e.OpenULDPacks); err != nil {
			return err
		}
		for i, sc := range e.Screenings {
			if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_load_evidence_screening (tenant_id,shipment_id,evidence_no,screening_no,lot_id,outcome,
                screener,method,reference,screened_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				string(st.TenantID), string(st.ShipmentID), v.No, i+1, sc.LotID, sc.Outcome, sc.Screener, sc.Method, sc.Reference, sc.ScreenedAt); err != nil {
				return err
			}
		}
		for i, sf := range e.Stuffings {
			if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_load_evidence_stuffing (tenant_id,shipment_id,evidence_no,stuffing_no,execution_id,
                load_unit_no,type_code,packs,gross_weight_unit,gross_weight,volume_unit,volume,line_nos,seal,seal_sha256,sealed_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
				string(st.TenantID), string(st.ShipmentID), v.No, i+1, sf.ExecutionID, sf.LoadUnitNo, sf.TypeCode, sf.Scope.Packs,
				orNull(string(sf.Scope.GrossWeight.Unit)), sf.Scope.GrossWeight.Amount, orNull(string(sf.Scope.Volume.Unit)), sf.Scope.Volume.Amount,
				sf.Lines, sf.Seal, orNull(sf.SealSHA256), sf.SealedAt); err != nil {
				return err
			}
		}
		for i, u := range e.ULDs { // V2.130
			if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_load_evidence_uld (tenant_id,shipment_id,evidence_no,uld_no,execution_id,uld_number,
                uld_type,uld_owner,tare_kg,nets_kg,gross_kg,cargo_kg,chargeable_kg,weight_covers,uld_pieces,house_pieces,house_weight_unit,house_weight,
                house_volume_unit,house_volume,handed_over) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
				string(st.TenantID), string(st.ShipmentID), v.No, i+1, u.ExecutionID, u.Number, orNull(u.Type), orNull(u.Owner), u.TareKg, u.NetsKg,
				u.GrossKg, u.CargoKg, u.ChargeableKg, u.WeightCovers, u.Pieces, u.HousePieces, orNull(string(u.HouseWeight.Unit)),
				u.HouseWeight.Amount, orNull(string(u.HouseVolume.Unit)), u.HouseVolume.Amount, u.HandedOver); err != nil {
				return err
			}
		}
		for i, fl := range e.Flights {
			if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_load_evidence_flight (tenant_id,shipment_id,evidence_no,flight_no,transport,departed,
                arrived,offloaded) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, string(st.TenantID), string(st.ShipmentID), v.No, i+1, fl.Transport, fl.Departed,
				fl.Arrived, fl.Offloaded); err != nil {
				return err
			}
		}
	}
	for _, l := range shipment.AddedLinks() {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_capacity_link (tenant_id,shipment_id,link_no,stage,plan_no,booking_id,booking_revision,
            transport_mode,consolidation_id,capacity_version,line_no,carrier_reference,linked_by,linked_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			string(st.TenantID), string(st.ShipmentID), l.No, l.Stage, l.PlanNo, l.BookingID, l.BookingRevision, string(l.Mode), l.ConsolidationID,
			l.CapacityVersion, l.Line, orNull(l.CarrierReference), l.By, l.At, l.EnteredAt); err != nil {
			return err
		}
		for i, g := range l.Legs {
			loadingScheme, loadingCode := place(g.Loading)
			dischargeScheme, dischargeCode := place(g.Discharge)
			if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_capacity_link_leg (tenant_id,shipment_id,link_no,leg_no,loading_scheme,loading_code,
                discharge_scheme,discharge_code,flight,vessel,voyage,etd,eta) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
				string(st.TenantID), string(st.ShipmentID), l.No, i+1, loadingScheme, loadingCode, dischargeScheme, dischargeCode,
				orNull(g.Flight), orNull(g.Vessel), orNull(g.Voyage), g.ETD, orNull(g.ETA)); err != nil {
				return err
			}
		}
	}
	for _, a := range shipment.AddedAnswers() {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_ful.shipment_date_answer (tenant_id,shipment_id,answer_no,link_no,answer,evidence_ref,
            window_from,window_until,answered_by,answered_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			string(st.TenantID), string(st.ShipmentID), a.No, a.LinkNo, a.Answer, a.EvidenceRef, orNull(a.Window.From), orNull(a.Window.Until),
			a.By, a.At, a.EnteredAt); err != nil {
			return err
		}
	}
	return nil
}

// LinkedShipments lists the shipments that are not cancelled and hold a capacity link, by id after after: those
// attached on the main carriage to the consolidation, or all of the tenant when it is empty; at most limit.
func (s ShipmentStore) LinkedShipments(ctx context.Context, tenant ful.TenantID, consolidation string, after ful.ShipmentID, limit int) ([]ful.ShipmentID, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT s.shipment_id FROM cargo_ful.shipment s
      WHERE s.tenant_id=$1 AND s.status <> 'CANCELLED' AND s.shipment_id > $4
        AND EXISTS (SELECT 1 FROM cargo_ful.shipment_capacity_link l WHERE l.tenant_id=s.tenant_id AND l.shipment_id=s.shipment_id)
        AND ($2 = '' OR EXISTS (SELECT 1 FROM cargo_ful.shipment_consol_attachment a WHERE a.tenant_id=s.tenant_id AND a.shipment_id=s.shipment_id
          AND a.stage='MAIN' AND a.ended_at IS NULL AND a.consolidation_id=$2))
      ORDER BY s.shipment_id LIMIT $3`, string(tenant), consolidation, limit, string(after))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ful.ShipmentID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, ful.ShipmentID(id))
	}
	return out, rows.Err()
}

// OffloadedShipments lists the shipments that are not cancelled and whose latest load evidence shows offloaded pieces
// with tendered and planned pieces neither departed nor arrived, by id after after: those attached on the main carriage to the consolidation, or all of the tenant when it is empty;
// at most limit.
func (s ShipmentStore) OffloadedShipments(ctx context.Context, tenant ful.TenantID, consolidation string, after ful.ShipmentID, limit int) ([]ful.ShipmentID, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT s.shipment_id FROM cargo_ful.shipment s
      WHERE s.tenant_id=$1 AND s.status <> 'CANCELLED' AND s.shipment_id > $4
        AND EXISTS (SELECT 1 FROM (SELECT e.offloaded, e.departed, e.arrived, e.tendered_packs FROM cargo_ful.shipment_load_evidence e
            WHERE e.tenant_id=s.tenant_id AND e.shipment_id=s.shipment_id ORDER BY e.evidence_no DESC LIMIT 1) l
          WHERE l.offloaded > 0 AND greatest(l.departed, l.arrived) < least(l.tendered_packs, (SELECT p.scope_packs FROM cargo_ful.shipment_plan_version p
            WHERE p.tenant_id=s.tenant_id AND p.shipment_id=s.shipment_id ORDER BY p.plan_no DESC LIMIT 1)))
        AND ($2 = '' OR EXISTS (SELECT 1 FROM cargo_ful.shipment_consol_attachment a WHERE a.tenant_id=s.tenant_id AND a.shipment_id=s.shipment_id
          AND a.stage='MAIN' AND a.ended_at IS NULL AND a.consolidation_id=$2))
      ORDER BY s.shipment_id LIMIT $3`, string(tenant), consolidation, limit, string(after))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ful.ShipmentID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, ful.ShipmentID(id))
	}
	return out, rows.Err()
}

// PlannedElsewhere returns the sum of the live parts other shipments plan of an obligation, in their units.
// It first takes the obligation's transaction lock, the one the shipment_obligation trigger takes, so that
// commands planning parts of one obligation run one after another and each sees what the others committed
// (read committed). A live part of another version or COM commitment is reported as planned elsewhere.
func (s ShipmentStore) PlannedElsewhere(ctx context.Context, tenant ful.TenantID, id ful.ObligationID, version int64, except ful.ShipmentID) (ful.CargoScope, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return ful.CargoScope{}, err
	}
	if _, err = q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('cargo_ful.obligation:' || $1 || '/' || $2, 0))`,
		string(tenant), string(id)); err != nil {
		return ful.CargoScope{}, err
	}
	var versions, packs, weight, volume int64
	var weightUnit, volumeUnit *string
	err = q.QueryRow(ctx, `SELECT count(DISTINCT obligation_version) FILTER (WHERE obligation_version <> $3),
        coalesce(sum(part_packs), 0), coalesce(sum(part_gross_weight), 0), coalesce(sum(part_volume), 0),
        min(gross_weight_unit), min(volume_unit)
      FROM cargo_ful.shipment_obligation
      WHERE tenant_id=$1 AND obligation_id=$2 AND released_at IS NULL AND shipment_id <> $4`,
		string(tenant), string(id), version, string(except)).Scan(&versions, &packs, &weight, &volume, &weightUnit, &volumeUnit)
	if err != nil {
		return ful.CargoScope{}, err
	}
	if versions > 0 {
		return ful.CargoScope{}, fmt.Errorf("%w: another shipment plans another version of %s", app.ErrPlannedElsewhere, id)
	}
	if packs == 0 {
		return ful.CargoScope{}, nil
	}
	var elsewhere ful.CargoScope
	elsewhere.Packs = packs
	elsewhere.GrossWeight = quantity(deref(weightUnit), weight)
	elsewhere.Volume = quantity(deref(volumeUnit), volume)
	return elsewhere, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// CommandReceipts stores the result of every committed FUL command for replays.
type CommandReceipts struct{ DB *bentopg.DB }

func (s CommandReceipts) Find(ctx context.Context, tenant ful.TenantID, id string) (app.Receipt, bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return app.Receipt{}, false, err
	}
	r := app.Receipt{CommandID: id}
	var kind, shipment string
	err = q.QueryRow(ctx, `SELECT request_sha256,result_type,result_id,result_revision FROM cargo_ful.command_receipt
      WHERE tenant_id=$1 AND command_id=$2`, string(tenant), id).Scan(&r.RequestHash, &kind, &shipment, &r.NewRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.Receipt{}, false, nil
	}
	if err != nil {
		return app.Receipt{}, false, err
	}
	if kind == receiptOfOperation {
		r.OperationID = ful.OperationID(shipment)
	} else {
		r.ShipmentID = ful.ShipmentID(shipment)
	}
	return r, true, nil
}

func (s CommandReceipts) Save(ctx context.Context, tenant ful.TenantID, r app.Receipt) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	kind, id := "Shipment", string(r.ShipmentID)
	if r.OperationID != "" {
		kind, id = receiptOfOperation, string(r.OperationID)
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_ful.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_revision)
      VALUES ($1,$2,$3,$4,$5,$6)`, string(tenant), r.CommandID, r.RequestHash, kind, id, r.NewRevision)
	return err
}

// receiptOfOperation is the result type of a command on a one-step operation's record (V2.114).
const receiptOfOperation = "ExecutionOperation"

// ToDepart is a shipment ShipmentsToDepart lists.
type ToDepart struct {
	ShipmentID    string
	LegalEntityID string
	OrderIDs      []string
}

// ShipmentsToDepart lists the PLANNED shipments whose latest load evidence, if any, shows nothing departed, by id after
// after, at most limit, with the orders of the obligations they plan now; of ids only, when it names any (V2.148).
func (s ShipmentStore) ShipmentsToDepart(ctx context.Context, tenant ful.TenantID, ids []string, after string, limit int) ([]ToDepart, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT s.shipment_id, s.legal_entity_id,
        coalesce((SELECT array_agg(DISTINCT o.order_id ORDER BY o.order_id) FROM cargo_ful.shipment_obligation o
          WHERE o.tenant_id=s.tenant_id AND o.shipment_id=s.shipment_id AND o.released_at IS NULL), '{}')
      FROM cargo_ful.shipment s
      WHERE s.tenant_id=$1 AND s.status='PLANNED' AND s.shipment_id > $2 AND (cardinality($4::text[]) = 0 OR s.shipment_id = ANY($4))
        AND coalesce((SELECT e.departed FROM cargo_ful.shipment_load_evidence e WHERE e.tenant_id=s.tenant_id AND e.shipment_id=s.shipment_id
          ORDER BY e.evidence_no DESC LIMIT 1), 0) = 0
      ORDER BY s.shipment_id LIMIT $3`, string(tenant), after, limit, append([]string{}, ids...))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ToDepart
	for rows.Next() {
		var r ToDepart
		if err := rows.Scan(&r.ShipmentID, &r.LegalEntityID, &r.OrderIDs); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
