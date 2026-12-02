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
	app "go.idp.xyz/idp-cargo/internal/contexts/org/internal/application"
	org "go.idp.xyz/idp-cargo/internal/contexts/org/internal/domain"
)

// CarrierULDSpecStore keeps the tenant's airline ULD data (V2.119): one row per airline and type with its revision,
// and the versions, their figures and their decisions, only inserted.
type CarrierULDSpecStore struct{ DB *bentopg.DB }

var _ app.CarrierULDSpecStore = CarrierULDSpecStore{}

type (
	uldVersionRow struct {
		VersionNo   int       `json:"version_no"`
		EvidenceRef string    `json:"evidence_ref"`
		Note        *string   `json:"note"`
		ProposedBy  string    `json:"proposed_by"`
		ProposedAt  time.Time `json:"proposed_at"`
		EnteredAt   time.Time `json:"entered_at"`
	}
	uldFigureRow struct {
		VersionNo int    `json:"version_no"`
		Figure    string `json:"figure"`
		Scope     string `json:"scope"`
		Value     int64  `json:"value"`
	}
	uldDecisionRow struct {
		VersionNo int       `json:"version_no"`
		Decision  string    `json:"decision"`
		Reason    *string   `json:"reason"`
		DecidedBy string    `json:"decided_by"`
		DecidedAt time.Time `json:"decided_at"`
		EnteredAt time.Time `json:"entered_at"`
	}
)

func uldChild(table, order string) string {
	return `(SELECT coalesce(json_agg(x ORDER BY ` + order + `), '[]') FROM cargo_org.` + table + ` x WHERE x.tenant_id=s.tenant_id AND x.party_id=s.party_id
      AND x.uld_type=s.uld_type)`
}

var uldSelect = `SELECT s.party_id, s.uld_type, s.revision, ` + uldChild("carrier_uld_spec_version", "x.version_no") + `, ` +
	uldChild("carrier_uld_spec_figure", "x.version_no, x.figure, x.scope") + `, ` + uldChild("carrier_uld_spec_decision", "x.version_no") +
	` FROM cargo_org.carrier_uld_spec s`

func scanULDSpec(row pgx.Row, tenant org.TenantID) (*org.CarrierULDSpec, int64, error) {
	var party, uldType string
	var revision int64
	var versions, figures, decisions []byte
	if err := row.Scan(&party, &uldType, &revision, &versions, &figures, &decisions); err != nil {
		return nil, 0, err
	}
	var vr []uldVersionRow
	var fr []uldFigureRow
	var dr []uldDecisionRow
	if err := errors.Join(json.Unmarshal(versions, &vr), json.Unmarshal(figures, &fr), json.Unmarshal(decisions, &dr)); err != nil {
		return nil, 0, err
	}
	var out []org.ULDSpecVersion
	for _, v := range vr {
		version := org.ULDSpecVersion{No: v.VersionNo, EvidenceRef: v.EvidenceRef, ProposedBy: v.ProposedBy, ProposedAt: v.ProposedAt.UTC(),
			EnteredAt: v.EnteredAt.UTC()}
		if v.Note != nil {
			version.Note = *v.Note
		}
		for _, f := range fr {
			if f.VersionNo == v.VersionNo {
				version.Figures = append(version.Figures, org.ULDFigure{Figure: f.Figure, Scope: f.Scope, Value: f.Value})
			}
		}
		for _, d := range dr {
			if d.VersionNo == v.VersionNo {
				version.Decision, version.DecidedBy, version.DecidedAt, version.DecidedIn = d.Decision, d.DecidedBy, d.DecidedAt.UTC(), d.EnteredAt.UTC()
				if d.Reason != nil {
					version.Reason = *d.Reason
				}
			}
		}
		out = append(out, version)
	}
	s, err := org.RestoreCarrierULDSpec(tenant, org.PartyID(party), uldType, out)
	return s, revision, err
}

func (s CarrierULDSpecStore) one(ctx context.Context, q bentopg.Querier, tenant org.TenantID, party org.PartyID, uldType string) (*org.CarrierULDSpec, int64, error) {
	spec, revision, err := scanULDSpec(q.QueryRow(ctx, uldSelect+` WHERE s.tenant_id=$1 AND s.party_id=$2 AND s.uld_type=$3`, string(tenant), string(party),
		uldType), tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, nil
	}
	return spec, revision, err
}

// Load locks the airline's data for the type, then reads it in a statement of its own, which sees what was committed
// before the lock was granted (one statement that waited for the lock would read the versions as they were before);
// none yet answers nil and revision 0, and the first proposal's insert of the row then takes its place (a concurrent
// first proposal fails on the primary key).
func (s CarrierULDSpecStore) Load(ctx context.Context, tenant org.TenantID, party org.PartyID, uldType string) (*org.CarrierULDSpec, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var revision int64
	err = q.QueryRow(ctx, `SELECT revision FROM cargo_org.carrier_uld_spec WHERE tenant_id=$1 AND party_id=$2 AND uld_type=$3 FOR UPDATE`, string(tenant),
		string(party), uldType).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	return s.one(ctx, q, tenant, party, uldType)
}

// Read reads the airline's data for the type, nil when none.
func (s CarrierULDSpecStore) Read(ctx context.Context, tenant org.TenantID, party org.PartyID, uldType string) (*org.CarrierULDSpec, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.one(ctx, q, tenant, party, uldType)
}

// raced maps the refusals a write that lost a race meets to a conflict: a version or a decision written meanwhile
// (their keys), a version proposed meanwhile (the version triggers).
func raced(err error, spec *org.CarrierULDSpec) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "23505" && (pgErr.ConstraintName == "carrier_uld_spec_version_pkey" ||
		pgErr.ConstraintName == "carrier_uld_spec_decision_pkey") || pgErr.Code == "23514" && (pgErr.ConstraintName == "carrier_uld_spec_version_next" ||
		pgErr.ConstraintName == "carrier_uld_spec_version_pending")) {
		return fmt.Errorf("%w: the ULD data of %s for %s changed meanwhile (%s)", org.ErrConflict, spec.ULDType(), spec.Party(), pgErr.ConstraintName)
	}
	return err
}

// List reads the airline's data for every type, by type.
func (s CarrierULDSpecStore) List(ctx context.Context, tenant org.TenantID, party org.PartyID) ([]*org.CarrierULDSpec, []int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.Query(ctx, uldSelect+` WHERE s.tenant_id=$1 AND s.party_id=$2 ORDER BY s.uld_type`, string(tenant), string(party))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var specs []*org.CarrierULDSpec
	var revisions []int64
	for rows.Next() {
		spec, revision, err := scanULDSpec(rows, tenant)
		if err != nil {
			return nil, nil, err
		}
		specs, revisions = append(specs, spec), append(revisions, revision)
	}
	return specs, revisions, rows.Err()
}

// Save writes the new versions with their figures and the new decisions, and the data's next revision.
func (s CarrierULDSpecStore) Save(ctx context.Context, spec *org.CarrierULDSpec, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	key := []any{string(spec.Tenant()), string(spec.Party()), spec.ULDType()}
	exec := func(sql string, args ...any) error {
		_, err := q.Exec(ctx, sql, append(append([]any{}, key...), args...)...)
		return err
	}
	if expected == 0 {
		err = exec(`INSERT INTO cargo_org.carrier_uld_spec (tenant_id,party_id,uld_type,revision) VALUES ($1,$2,$3,1)`)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "carrier_uld_spec_pkey" {
			err = fmt.Errorf("%w: the ULD data of %s for %s was started meanwhile", org.ErrConflict, spec.ULDType(), spec.Party())
		}
	} else {
		var tag pgconn.CommandTag
		tag, err = q.Exec(ctx, `UPDATE cargo_org.carrier_uld_spec SET revision=revision+1 WHERE tenant_id=$1 AND party_id=$2 AND uld_type=$3 AND revision=$4`,
			append(key, expected)...)
		if err == nil && tag.RowsAffected() != 1 {
			err = fmt.Errorf("%w: the ULD data of %s for %s changed meanwhile", org.ErrConflict, spec.ULDType(), spec.Party())
		}
	}
	if err != nil {
		return 0, err
	}
	versions, decisions := spec.New()
	for _, v := range versions {
		var note any
		if v.Note != "" {
			note = v.Note
		}
		if err := exec(`INSERT INTO cargo_org.carrier_uld_spec_version (tenant_id,party_id,uld_type,version_no,evidence_ref,note,proposed_by,proposed_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, v.No, v.EvidenceRef, note, v.ProposedBy, v.ProposedAt); err != nil {
			return 0, raced(err, spec)
		}
		for _, f := range v.Figures {
			if err := exec(`INSERT INTO cargo_org.carrier_uld_spec_figure (tenant_id,party_id,uld_type,version_no,figure,scope,value) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
				v.No, f.Figure, f.Scope, f.Value); err != nil {
				return 0, err
			}
		}
	}
	for _, d := range decisions {
		var reason any
		if d.Reason != "" {
			reason = d.Reason
		}
		if err := exec(`INSERT INTO cargo_org.carrier_uld_spec_decision (tenant_id,party_id,uld_type,version_no,proposed_by,proposed_at,decision,reason,
            decided_by,decided_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, d.No, d.ProposedBy, d.ProposedAt, d.Decision, reason, d.DecidedBy, d.DecidedAt); err != nil {
			return 0, raced(err, spec)
		}
	}
	return expected + 1, nil
}
