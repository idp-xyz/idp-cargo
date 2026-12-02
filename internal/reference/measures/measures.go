// Package measures answers the rules a mode measures cargo by (V2.118, backlog PB8) from the measure reference data in
// cargo_ref. It is read-only: editions are loaded by migrations or the reference importer, never by contexts.
package measures

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/reference/api"
)

// Directory reads cargo_ref on a transaction owner of its own, outside any context's transaction.
type Directory struct{ DB *bentopg.DB }

var _ api.Measures = Directory{}

// New returns a Directory on db.
func New(db *bentopg.DB) (Directory, error) {
	if db == nil {
		return Directory{}, errors.New("reference: measures needs a database")
	}
	return Directory{DB: db}, nil
}

// RuleInForce answers the rule in force for a mode in the current measure edition.
func (d Directory) RuleInForce(ctx context.Context, mode string) (api.MeasureRule, error) {
	return d.one(ctx, `SELECT r.code,r.mode,r.kind,r.volume_cm3,r.mass_g,r.rounding_g,e.edition
        FROM cargo_ref.measure_edition e JOIN cargo_ref.measure_rule_in_force f ON f.edition = e.edition
        JOIN cargo_ref.measure_rule r ON r.code = f.code WHERE e.is_current AND f.mode = $1`, mode, "mode "+mode)
}

// Rule answers a rule by its code; Edition is empty, a rule meaning the same in every edition.
func (d Directory) Rule(ctx context.Context, code string) (api.MeasureRule, error) {
	return d.one(ctx, `SELECT code,mode,kind,volume_cm3,mass_g,rounding_g,'' FROM cargo_ref.measure_rule WHERE code = $1`, code, "rule "+code)
}

func (d Directory) one(ctx context.Context, sql, arg, what string) (api.MeasureRule, error) {
	var out api.MeasureRule
	err := d.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		r, err := d.DB.ReadExecutor(txCtx)
		if err != nil {
			return err
		}
		err = r.QueryRow(txCtx, sql, arg).Scan(&out.Code, &out.Mode, &out.Kind, &out.VolumeCM3, &out.MassG, &out.RoundingG, &out.Edition)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: %s", api.ErrUnknownMeasure, what)
		}
		return err
	})
	return out, err
}
