// Package postgres persists PHY consolidations, membership ledgers, command receipts and Outbox events in
// the tenant's RLS scope.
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

// ConsolidationStore loads and writes consolidations.
type ConsolidationStore struct{ DB *bentopg.DB }

var _ app.ConsolidationStore = ConsolidationStore{}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type versionRow struct {
	VersionNo        int       `json:"version_no"`
	Change           string    `json:"change"`
	State            string    `json:"state"`
	OriginCode       string    `json:"origin_code"`
	DestinationCode  string    `json:"destination_code"`
	OriginIATA       string    `json:"origin_iata"`
	DestinationIATA  string    `json:"destination_iata"`
	LocationEdition  string    `json:"location_edition"`
	PlannedDeparture time.Time `json:"planned_departure"`
	HouseCutOff      time.Time `json:"house_cut_off"`
	Reason           string    `json:"reason"`
	WrittenBy        string    `json:"written_by"`
	WrittenAt        time.Time `json:"written_at"`
	EnteredAt        time.Time `json:"entered_at"`
}

func (v versionRow) version() phy.Version {
	return phy.Version{No: v.VersionNo, Change: phy.Change(v.Change), State: phy.State(v.State),
		Route: phy.Route{Origin: unlocode(v.OriginCode), Destination: unlocode(v.DestinationCode), OriginIATA: v.OriginIATA,
			DestinationIATA: v.DestinationIATA, LocationEdition: v.LocationEdition},
		PlannedDeparture: v.PlannedDeparture.UTC(), HouseCutOff: v.HouseCutOff.UTC(), Reason: v.Reason, By: v.WrittenBy,
		At: v.WrittenAt.UTC(), EnteredAt: v.EnteredAt.UTC()}
}

// assignmentRow is a ULD's assignment to a line of its booking (V2.123).
type assignmentRow struct {
	UnitNo          int       `json:"unit_no"`
	AssignmentNo    int       `json:"assignment_no"`
	BookingID       string    `json:"booking_id"`
	CapacityVersion int       `json:"capacity_version"`
	CapacityLine    int       `json:"capacity_line"`
	AssignedBy      string    `json:"assigned_by"`
	AssignedAt      time.Time `json:"assigned_at"`
	EnteredAt       time.Time `json:"entered_at"`
}

type unitRow struct {
	UnitNo           int       `json:"unit_no"`
	Kind             string    `json:"kind"`
	TypeCode         string    `json:"type_code"`
	Edition          string    `json:"equipment_edition"`
	TEUTenths        int       `json:"teu_tenths"`
	MaxGrossKg       int64     `json:"max_gross_kg"`
	TareKg           int64     `json:"tare_kg"`
	CapacityCM3      int64     `json:"capacity_cm3"`
	Status           string    `json:"status"`
	PlannedBy        string    `json:"planned_by"`
	PlannedAt        time.Time `json:"planned_at"`
	PlannedEnteredAt time.Time `json:"planned_entered_at"`
	RemoveReason     string    `json:"remove_reason"`
	RemovedBy        string    `json:"removed_by"`
	RemovedAt        time.Time `json:"removed_at"`
	RemoveEnteredAt  time.Time `json:"remove_entered_at"`
	// a ULD's (V2.121)
	ULDEdition      string `json:"uld_edition"`
	Deck            string `json:"deck"`
	Contour         string `json:"contour"`
	BookingID       string `json:"booking_id"`
	CapacityVersion int    `json:"capacity_version"`
	CapacityLine    int    `json:"capacity_line"`
	AirlinePartyID  string `json:"airline_party_id"`
	AirlineVersion  int    `json:"airline_version"`
}

// figureRow is a ULD's figure as stored (V2.121).
type figureRow struct {
	UnitNo    int    `json:"unit_no"`
	Source    string `json:"source"`
	Figure    string `json:"figure"`
	Scope     string `json:"scope"`
	Value     int64  `json:"value"`
	Reference string `json:"reference"`
	Verified  bool   `json:"verified"`
	Basis     string `json:"basis"`
}

func (u unitRow) unit(figures []figureRow) phy.PlannedLoadUnit {
	out := phy.PlannedLoadUnit{No: u.UnitNo, Kind: phy.LoadUnitKind(u.Kind), Status: phy.UnitStatus(u.Status),
		PlannedBy: u.PlannedBy, PlannedAt: u.PlannedAt.UTC(), PlannedEnteredAt: u.PlannedEnteredAt.UTC(), RemoveReason: u.RemoveReason,
		RemovedBy: u.RemovedBy, RemovedAt: u.RemovedAt.UTC(), RemoveEnteredAt: u.RemoveEnteredAt.UTC()}
	if out.Kind != phy.UnitULD {
		out.Limits = phy.UnitLimits{TypeCode: u.TypeCode, TEUTenths: u.TEUTenths, MaxGrossKg: u.MaxGrossKg, TareKg: u.TareKg,
			CapacityCM3: u.CapacityCM3, Edition: u.Edition}
		return out
	}
	plan := &phy.ULDPlan{Type: u.TypeCode, Deck: u.Deck, Contour: u.Contour, Edition: u.ULDEdition, BookingID: u.BookingID,
		CapacityVersion: u.CapacityVersion, CapacityLine: u.CapacityLine, AirlinePartyID: u.AirlinePartyID, AirlineVersion: u.AirlineVersion}
	for _, f := range figures {
		if f.UnitNo == u.UnitNo {
			plan.Figures = append(plan.Figures, phy.ULDFigure{Source: f.Source, Figure: f.Figure, Scope: f.Scope, Value: f.Value, Reference: f.Reference,
				Verified: f.Verified, Basis: f.Basis})
		}
	}
	out.ULD = plan
	return out
}

func unlocode(code string) kernel.LocationCode {
	return kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: code}
}

func (s ConsolidationStore) Load(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) (*phy.Consolidation, int64, error) {
	return s.locked(ctx, tenant, id, "FOR UPDATE")
}

func (s ConsolidationStore) LoadShared(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) (*phy.Consolidation, int64, error) {
	return s.locked(ctx, tenant, id, "FOR SHARE")
}

func (s ConsolidationStore) locked(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID, lock string) (*phy.Consolidation, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var one int
	err = q.QueryRow(ctx, `SELECT 1 FROM cargo_phy.consolidation WHERE tenant_id=$1 AND consolidation_id=$2 `+lock,
		string(tenant), string(id)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: consolidation %s", bentorepo.ErrNotFound, id)
	}
	if err != nil {
		return nil, 0, err
	}
	return readConsolidation(ctx, q, tenant, id)
}

func (s ConsolidationStore) Read(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) (*phy.Consolidation, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return readConsolidation(ctx, q, tenant, id)
}

// readConsolidation reads a consolidation with its versions and planned load units in one statement.
func readConsolidation(ctx context.Context, q queryRower, tenant phy.TenantID, id phy.ConsolidationID) (*phy.Consolidation, int64, error) {
	st := phy.ConsolidationState{TenantID: tenant, ConsolidationID: id}
	var mode, kind, state string
	var revision int64
	var versionJSON, unitJSON, figureJSON, assignmentJSON []byte
	err := q.QueryRow(ctx, `SELECT c.transport_mode, c.kind, c.operating_legal_entity_id, c.state, c.revision,
        (SELECT coalesce(json_agg(v ORDER BY v.version_no), '[]') FROM cargo_phy.consolidation_version v
          WHERE v.tenant_id=c.tenant_id AND v.consolidation_id=c.consolidation_id),
        (SELECT coalesce(json_agg(u ORDER BY u.unit_no), '[]') FROM cargo_phy.planned_load_unit u
          WHERE u.tenant_id=c.tenant_id AND u.consolidation_id=c.consolidation_id),
        (SELECT coalesce(json_agg(f ORDER BY f.unit_no, f.source, f.figure, f.scope), '[]') FROM cargo_phy.planned_load_unit_figure f
          WHERE f.tenant_id=c.tenant_id AND f.consolidation_id=c.consolidation_id),
        (SELECT coalesce(json_agg(a ORDER BY a.unit_no, a.assignment_no), '[]') FROM cargo_phy.planned_load_unit_assignment a
          WHERE a.tenant_id=c.tenant_id AND a.consolidation_id=c.consolidation_id)
      FROM cargo_phy.consolidation c WHERE c.tenant_id=$1 AND c.consolidation_id=$2`, string(tenant), string(id)).Scan(
		&mode, &kind, &st.OperatingLegalEntityID, &state, &revision, &versionJSON, &unitJSON, &figureJSON, &assignmentJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: consolidation %s", bentorepo.ErrNotFound, id)
	}
	if err != nil {
		return nil, 0, err
	}
	var versions []versionRow
	var units []unitRow
	var figures []figureRow
	var assignments []assignmentRow
	if err = errors.Join(json.Unmarshal(versionJSON, &versions), json.Unmarshal(unitJSON, &units), json.Unmarshal(figureJSON, &figures),
		json.Unmarshal(assignmentJSON, &assignments)); err != nil {
		return nil, 0, err
	}
	st.Mode, st.Kind, st.State = phy.Mode(mode), phy.Kind(kind), phy.State(state)
	for _, v := range versions {
		st.Versions = append(st.Versions, v.version())
	}
	for _, u := range units {
		st.LoadUnits = append(st.LoadUnits, u.unit(figures))
	}
	for _, a := range assignments {
		if a.UnitNo >= 1 && a.UnitNo <= len(st.LoadUnits) {
			u := &st.LoadUnits[a.UnitNo-1]
			u.Assignments = append(u.Assignments, phy.ULDAssignment{No: a.AssignmentNo, BookingID: a.BookingID, CapacityVersion: a.CapacityVersion,
				CapacityLine: a.CapacityLine, By: a.AssignedBy, At: utc(a.AssignedAt), EnteredAt: utc(a.EnteredAt)})
		}
	}
	c, err := phy.RestoreConsolidation(st)
	return c, revision, err
}

// Insert writes a new consolidation at revision 1 with its first version.
func (s ConsolidationStore) Insert(ctx context.Context, c *phy.Consolidation) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := c.State()
	var revision int64
	err = q.QueryRow(ctx, `INSERT INTO cargo_phy.consolidation (tenant_id,consolidation_id,transport_mode,kind,operating_legal_entity_id,state,current_version)
      VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING revision`, string(st.TenantID), string(st.ConsolidationID), string(st.Mode), string(st.Kind),
		st.OperatingLegalEntityID, string(st.State), len(st.Versions)).Scan(&revision)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "consolidation_pkey" {
		return 0, fmt.Errorf("%w: consolidation %s", bentorepo.ErrAlreadyExists, st.ConsolidationID)
	}
	if err != nil {
		return 0, err
	}
	if err = insertVersions(ctx, q, c); err != nil {
		return 0, err
	}
	return revision, writeUnits(ctx, q, c)
}

// Save writes the state and the versions, load units and removals added since the consolidation was loaded, if the
// stored revision is still the expected one.
func (s ConsolidationStore) Save(ctx context.Context, c *phy.Consolidation, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := c.State()
	var revision int64
	err = q.QueryRow(ctx, `UPDATE cargo_phy.consolidation SET state=$3,current_version=$4,revision=revision+1,updated_at=now()
      WHERE tenant_id=$1 AND consolidation_id=$2 AND revision=$5 RETURNING revision`,
		string(st.TenantID), string(st.ConsolidationID), string(st.State), len(st.Versions), expected).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("%w: consolidation %s", bentorepo.ErrConflict, st.ConsolidationID)
	}
	if err != nil {
		return 0, err
	}
	if err = insertVersions(ctx, q, c); err != nil {
		return 0, err
	}
	return revision, writeUnits(ctx, q, c)
}

// writeUnits inserts the load units planned since the consolidation was loaded, as planned, then writes the removals
// made since, a unit planned in the same transaction included.
func writeUnits(ctx context.Context, q bentopg.Executor, c *phy.Consolidation) error {
	st := c.State()
	for _, u := range c.AddedLoadUnits() {
		if u.ULD != nil {
			if err := writeULD(ctx, q, st, u); err != nil {
				return err
			}
			continue
		}
		l := u.Limits
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.planned_load_unit (tenant_id,consolidation_id,unit_no,kind,type_code,equipment_edition,
            teu_tenths,max_gross_kg,tare_kg,capacity_cm3,status,planned_by,planned_at,planned_entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'PLANNED',$11,$12,$13)`,
			string(st.TenantID), string(st.ConsolidationID), u.No, string(u.Kind), l.TypeCode, l.Edition, l.TEUTenths, l.MaxGrossKg, l.TareKg,
			l.CapacityCM3, u.PlannedBy, u.PlannedAt, u.PlannedEnteredAt); err != nil {
			return err
		}
	}
	for _, a := range c.AddedAssignments() {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.planned_load_unit_assignment (tenant_id,consolidation_id,unit_no,assignment_no,booking_id,
            capacity_version,capacity_line,assigned_by,assigned_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			string(st.TenantID), string(st.ConsolidationID), a.UnitNo, a.No, a.BookingID, a.CapacityVersion, a.CapacityLine, a.By, a.At,
			a.EnteredAt); err != nil {
			return err
		}
	}
	for _, u := range c.RemovedLoadUnits() {
		tag, err := q.Exec(ctx, `UPDATE cargo_phy.planned_load_unit SET status=$4,remove_reason=$5,removed_by=$6,removed_at=$7,remove_entered_at=$8
          WHERE tenant_id=$1 AND consolidation_id=$2 AND unit_no=$3 AND status='PLANNED'`,
			string(st.TenantID), string(st.ConsolidationID), u.No, string(u.Status), u.RemoveReason, u.RemovedBy, u.RemovedAt, u.RemoveEnteredAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: load unit %d of consolidation %s", bentorepo.ErrConflict, u.No, st.ConsolidationID)
		}
	}
	return nil
}

// writeULD inserts a ULD as planned, then its figures (V2.121).
func writeULD(ctx context.Context, q bentopg.Executor, st phy.ConsolidationState, u phy.PlannedLoadUnit) error {
	p := u.ULD
	if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.planned_load_unit (tenant_id,consolidation_id,unit_no,kind,type_code,uld_edition,deck,contour,
        booking_id,capacity_version,capacity_line,airline_party_id,airline_version,status,planned_by,planned_at,planned_entered_at)
        VALUES ($1,$2,$3,'ULD',$4,$5,$6,$7,$8,$9,$10,$11,$12,'PLANNED',$13,$14,$15)`,
		string(st.TenantID), string(st.ConsolidationID), u.No, p.Type, p.Edition, orNull(p.Deck), orNull(p.Contour), orNull(p.BookingID),
		orNull(p.CapacityVersion), orNull(p.CapacityLine), orNull(p.AirlinePartyID), orNull(p.AirlineVersion), u.PlannedBy, u.PlannedAt,
		u.PlannedEnteredAt); err != nil {
		return err
	}
	for _, f := range p.Figures {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.planned_load_unit_figure (tenant_id,consolidation_id,unit_no,source,figure,scope,value,reference,
            verified,basis) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, string(st.TenantID), string(st.ConsolidationID), u.No, f.Source, f.Figure, f.Scope,
			f.Value, f.Reference, f.Verified, orNull(f.Basis)); err != nil {
			return err
		}
	}
	return nil
}

func insertVersions(ctx context.Context, q bentopg.Executor, c *phy.Consolidation) error {
	st := c.State()
	for _, v := range c.AddedVersions() {
		r := v.Route
		if _, err := q.Exec(ctx, `INSERT INTO cargo_phy.consolidation_version (tenant_id,consolidation_id,version_no,change,state,
            origin_code,destination_code,origin_iata,destination_iata,location_edition,planned_departure,house_cut_off,reason,
            written_by,written_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			string(st.TenantID), string(st.ConsolidationID), v.No, string(v.Change), string(v.State), r.Origin.Code, r.Destination.Code,
			orNull(r.OriginIATA), orNull(r.DestinationIATA), r.LocationEdition, v.PlannedDeparture, v.HouseCutOff, orNull(v.Reason),
			v.By, v.At, v.EnteredAt); err != nil {
			return err
		}
	}
	return nil
}

// LiveHouses returns the live houses of a consolidation, by shipment.
func (s ConsolidationStore) LiveHouses(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) ([]app.House, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT m.revision, row_to_json(e),
        (SELECT coalesce(json_agg(p ORDER BY p.part_no), '[]') FROM cargo_phy.membership_entry_part p
          WHERE p.tenant_id=e.tenant_id AND p.shipment_id=e.shipment_id AND p.stage=e.stage AND p.entry_no=e.entry_no)
      FROM cargo_phy.membership_entry e JOIN cargo_phy.consol_membership m
        ON m.tenant_id=e.tenant_id AND m.shipment_id=e.shipment_id AND m.stage=e.stage
      WHERE e.tenant_id=$1 AND e.consolidation_id=$2 AND e.ended_at IS NULL ORDER BY e.shipment_id`, string(tenant), string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var houses []app.House
	for rows.Next() {
		var revision int64
		var entryJSON, partJSON []byte
		if err = rows.Scan(&revision, &entryJSON, &partJSON); err != nil {
			return nil, err
		}
		var e entryRow
		var parts []partRow
		if err = errors.Join(json.Unmarshal(entryJSON, &e), json.Unmarshal(partJSON, &parts)); err != nil {
			return nil, err
		}
		houses = append(houses, app.House{ShipmentID: phy.ShipmentID(e.ShipmentID), MembershipRevision: revision, Entry: e.entry(parts)})
	}
	return houses, rows.Err()
}

// FormerHouses returns the houses whose latest entry in a consolidation ended by a detach, a transfer or the shipment's
// cancellation, by shipment, each with the consolidation its transfer went to (the next entry of its ledger). The
// latest entry of the house in the consolidation decides: a live one means the house is in it, and a refresh always has
// a successor in the same consolidation, so it is never the latest that ended. An earlier departure that was undone
// (the house was attached again) is not listed in place of what ended the house's last entry.
func (s ConsolidationStore) FormerHouses(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) ([]app.FormerHouse, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT row_to_json(e), coalesce(n.consolidation_id, '')
      FROM (SELECT DISTINCT ON (shipment_id) * FROM cargo_phy.membership_entry
             WHERE tenant_id=$1 AND consolidation_id=$2
             ORDER BY shipment_id, entry_no DESC) e
      LEFT JOIN cargo_phy.membership_entry n
        ON n.tenant_id=e.tenant_id AND n.shipment_id=e.shipment_id AND n.stage=e.stage AND n.entry_no=e.successor_no
      WHERE e.end_kind IN ('DETACHED','TRANSFERRED','SHIPMENT_CANCELLED')
      ORDER BY e.shipment_id`, string(tenant), string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.FormerHouse
	for rows.Next() {
		var entryJSON []byte
		var to string
		if err = rows.Scan(&entryJSON, &to); err != nil {
			return nil, err
		}
		var e entryRow
		if err = json.Unmarshal(entryJSON, &e); err != nil {
			return nil, err
		}
		out = append(out, app.FormerHouse{ShipmentID: phy.ShipmentID(e.ShipmentID), Entry: e.entry(nil), To: phy.ConsolidationID(to)})
	}
	return out, rows.Err()
}

// ListOpen lists OPEN consolidations (and CLOSED ones with f.AndClosed, V2.176) by planned departure, with their number of
// live houses.
func (s ConsolidationStore) ListOpen(ctx context.Context, tenant phy.TenantID, f app.ListFilter) ([]app.Summary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT c.consolidation_id, c.transport_mode, c.kind, c.operating_legal_entity_id, c.state, c.revision, row_to_json(v),
        (SELECT count(*) FROM cargo_phy.membership_entry e WHERE e.tenant_id=c.tenant_id AND e.consolidation_id=c.consolidation_id AND e.ended_at IS NULL)
      FROM cargo_phy.consolidation c JOIN cargo_phy.consolidation_version v
        ON v.tenant_id=c.tenant_id AND v.consolidation_id=c.consolidation_id AND v.version_no=c.current_version
      WHERE c.tenant_id=$1 AND (c.state='OPEN' OR $9 AND c.state='CLOSED') AND ($2='' OR c.transport_mode=$2) AND ($3='' OR v.origin_code=$3)
        AND ($4='' OR v.destination_code=$4) AND ($5='' OR c.operating_legal_entity_id=$5)
        AND ($6::timestamptz IS NULL OR v.planned_departure > $6 OR (v.planned_departure = $6 AND ($10 = '' OR c.consolidation_id > $10)))
        AND ($7::timestamptz IS NULL OR v.planned_departure < $7)
      ORDER BY v.planned_departure, c.consolidation_id LIMIT $8`,
		string(tenant), string(f.Mode), f.Origin.Code, f.Destination.Code, f.Operator, orNull(f.DepartureFrom), orNull(f.DepartureUntil), f.Limit, f.AndClosed, f.After)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.Summary
	for rows.Next() {
		var id, mode, kind, operator, state string
		var revision int64
		var versionJSON []byte
		var houses int
		if err = rows.Scan(&id, &mode, &kind, &operator, &state, &revision, &versionJSON, &houses); err != nil {
			return nil, err
		}
		var v versionRow
		if err = json.Unmarshal(versionJSON, &v); err != nil {
			return nil, err
		}
		out = append(out, app.Summary{Revision: revision, LiveHouses: houses, State: phy.ConsolidationState{TenantID: tenant,
			ConsolidationID: phy.ConsolidationID(id), Mode: phy.Mode(mode), Kind: phy.Kind(kind), OperatingLegalEntityID: operator,
			State: phy.State(state), Versions: []phy.Version{v.version()}}})
	}
	return out, rows.Err()
}

// ListReopenedReconciliations lists the OPEN or CLOSED consolidations with a version RECONCILIATION_REOPENED, each with
// its latest one, the earliest reopen first (V2.133). Such a version follows a RECONCILED one only, and a consolidation
// reconciled again is RECONCILED, so a consolidation listed is not reconciled since. The search starts from the
// reopens, found by their partial index (phy/000020).
func (s ConsolidationStore) ListReopenedReconciliations(ctx context.Context, tenant phy.TenantID, f app.ReopenedFilter) ([]app.ReopenedReconciliation, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT r.consolidation_id, r.state, r.version FROM (
        SELECT DISTINCT ON (v.consolidation_id) v.consolidation_id, c.state, row_to_json(v) AS version, v.written_at
          FROM cargo_phy.consolidation_version v JOIN cargo_phy.consolidation c
            ON c.tenant_id=v.tenant_id AND c.consolidation_id=v.consolidation_id
          WHERE v.tenant_id=$1 AND v.change='RECONCILIATION_REOPENED' AND c.state IN ('OPEN','CLOSED')
            AND ($2='' OR v.consolidation_id=$2)
            AND ($3='' OR EXISTS (SELECT 1 FROM cargo_phy.membership_entry e WHERE e.tenant_id=v.tenant_id
              AND e.consolidation_id=v.consolidation_id AND e.shipment_id=$3 AND e.ended_at IS NULL))
          ORDER BY v.consolidation_id, v.version_no DESC) r
      ORDER BY r.written_at, r.consolidation_id LIMIT $4`,
		string(tenant), string(f.ConsolidationID), string(f.ShipmentID), f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.ReopenedReconciliation
	for rows.Next() {
		var id, state string
		var versionJSON []byte
		if err = rows.Scan(&id, &state, &versionJSON); err != nil {
			return nil, err
		}
		var v versionRow
		if err = json.Unmarshal(versionJSON, &v); err != nil {
			return nil, err
		}
		out = append(out, app.ReopenedReconciliation{ConsolidationID: phy.ConsolidationID(id), State: phy.State(state), Version: v.version()})
	}
	return out, rows.Err()
}

// orNull returns nil for a zero value, so that the column stores NULL.
func orNull[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

// deref is the value p points at, or the zero value for nil (V2.138).
func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
