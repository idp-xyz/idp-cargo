package locations

import (
	"context"
	"strings"

	"go.idp.xyz/idp-cargo/internal/reference/api"
)

// The UI's typeahead over the current edition (V2.178, 验收标准_阶段11_界面.md 九 8): codes first (an IATA airport code
// or a UN/LOCODE equal to the text, then UN/LOCODEs and airport codes starting with it), then names starting with it,
// case ignored. A code prefix reads the primary key; a name prefix reads the edition's rows, about 120,000 at most,
// which is fast enough for a person typing (no index is added for it).

// likePrefix escapes LIKE's own characters in s and adds the trailing wildcard.
func likePrefix(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

// SearchLocations answers at most limit locations of the current edition matching text, best first.
func (d Directory) SearchLocations(ctx context.Context, text string, limit int) ([]api.Location, error) {
	upper, lower := strings.ToUpper(text), strings.ToLower(text)
	var out []api.Location
	err := d.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		r, err := d.DB.ReadExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := r.Query(txCtx, `SELECT l.unlocode, l.name, l.country_code, l.functions, coalesce(a.iata, ''), l.edition
            FROM cargo_ref.location l JOIN cargo_ref.location_edition e ON e.edition = l.edition AND e.is_current
            LEFT JOIN cargo_ref.airport_code a ON a.edition = l.edition AND a.unlocode = l.unlocode
            WHERE l.unlocode LIKE $1 OR a.iata LIKE $1 OR lower(l.name) LIKE $2
            ORDER BY coalesce(a.iata = $3, false) DESC, (l.unlocode = $3) DESC, (l.unlocode LIKE $1 OR coalesce(a.iata LIKE $1, false)) DESC, l.name, l.unlocode
            LIMIT $4`, likePrefix(upper), likePrefix(lower), upper, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l api.Location
			if err := rows.Scan(&l.UNLocode, &l.Name, &l.CountryCode, &l.Functions, &l.IATAAirport, &l.Edition); err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	return out, err
}

// Countries answers the ISO 3166 country codes of the current edition's locations, in order.
func (d Directory) Countries(ctx context.Context) ([]string, error) {
	var out []string
	err := d.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		r, err := d.DB.ReadExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := r.Query(txCtx, `SELECT DISTINCT l.country_code FROM cargo_ref.location l
            JOIN cargo_ref.location_edition e ON e.edition = l.edition AND e.is_current ORDER BY 1`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}
