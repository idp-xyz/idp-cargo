// Package equipment resolves equipment codes against the current edition of Cargo's equipment reference data in
// cargo_ref (backlog PB8, the F2 pattern; MD-26). It is read-only: editions are loaded by migrations or the
// reference importer, never by contexts.
package equipment

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/reference/api"
)

var (
	sizeType = regexp.MustCompile(`^[0-9A-Z]{2}[A-Z][0-9A-Z]$`)
	uldCode  = regexp.MustCompile(`^[A-Z]{3}$`)
)

// Directory reads cargo_ref on a transaction owner of its own, outside any context's transaction.
type Directory struct{ DB *bentopg.DB }

var (
	_ api.Equipment = Directory{}
	_ api.ULDTypes  = Directory{}
)

// New returns a Directory on db.
func New(db *bentopg.DB) (Directory, error) {
	if db == nil {
		return Directory{}, errors.New("reference: equipment needs a database")
	}
	return Directory{DB: db}, nil
}

// ResolveContainerType answers an ISO 6346 size-type of the current edition.
func (d Directory) ResolveContainerType(ctx context.Context, code string) (api.ContainerType, error) {
	if !sizeType.MatchString(code) {
		return api.ContainerType{}, fmt.Errorf("%w: %q is not an ISO 6346 size-type", api.ErrUnknownEquipment, code)
	}
	var out api.ContainerType
	err := d.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		r, err := d.DB.ReadExecutor(txCtx)
		if err != nil {
			return err
		}
		var teu float64
		err = r.QueryRow(txCtx, `SELECT t.code,t.description,t.teu::float8,t.max_gross_kg,t.tare_kg,t.capacity_cm3,t.edition
            FROM cargo_ref.container_size_type t JOIN cargo_ref.equipment_edition e ON e.edition = t.edition AND e.is_current
            WHERE t.code = $1`, code).Scan(&out.Code, &out.Description, &teu, &out.MaxGrossKg, &out.TareKg, &out.CapacityCM3, &out.Edition)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: size-type %s", api.ErrUnknownEquipment, code)
		}
		out.TEUTenths = int(teu*10 + 0.5)
		return err
	})
	return out, err
}

// ResolveULDType answers an IATA ULD type of the current edition with each figure a source gives for it, and the
// sources (V2.118).
func (d Directory) ResolveULDType(ctx context.Context, code string) (api.ULDType, error) {
	if !uldCode.MatchString(code) {
		return api.ULDType{}, fmt.Errorf("%w: %q is not an IATA ULD type code", api.ErrUnknownEquipment, code)
	}
	var out api.ULDType
	err := d.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		r, err := d.DB.ReadExecutor(txCtx)
		if err != nil {
			return err
		}
		err = r.QueryRow(txCtx, `SELECT t.code,t.category,t.description,t.edition
            FROM cargo_ref.uld_type t JOIN cargo_ref.equipment_edition e ON e.edition = t.edition AND e.is_current
            WHERE t.code = $1`, code).Scan(&out.Code, &out.Category, &out.Description, &out.Edition)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: ULD type %s", api.ErrUnknownEquipment, code)
		}
		if err != nil {
			return err
		}
		rows, err := r.Query(txCtx, `SELECT figure,scope,value,source_id,verification,coalesce(note,'') FROM cargo_ref.uld_figure
            WHERE edition = $1 AND code = $2 ORDER BY figure, scope`, out.Edition, code)
		if err != nil {
			return err
		}
		for rows.Next() {
			var f api.ULDFigure
			if err := rows.Scan(&f.Figure, &f.Scope, &f.Value, &f.SourceID, &f.Verification, &f.Note); err != nil {
				rows.Close()
				return err
			}
			out.Figures = append(out.Figures, f)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		rows, err = r.Query(txCtx, `SELECT source_id,kind,publisher,title,coalesce(url,''),to_char(accessed,'YYYY-MM-DD'),coalesce(note,'')
            FROM cargo_ref.reference_source s WHERE edition = $1
              AND EXISTS (SELECT 1 FROM cargo_ref.uld_figure f WHERE f.edition = s.edition AND f.code = $2 AND f.source_id = s.source_id)
            ORDER BY source_id`, out.Edition, code)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s api.ReferenceSource
			if err := rows.Scan(&s.SourceID, &s.Kind, &s.Publisher, &s.Title, &s.URL, &s.Accessed, &s.Note); err != nil {
				return err
			}
			out.Sources = append(out.Sources, s)
		}
		return rows.Err()
	})
	return out, err
}
