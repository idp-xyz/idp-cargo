package equipment

import (
	"context"

	"go.idp.xyz/idp-cargo/internal/reference/api"
)

// The current edition's container size-types and ULD types, for the UI's choices (V2.178, 验收标准_阶段11_界面.md 九 8).
// A ULD type is listed without its figures; ResolveULDType answers them for one type.

// ListContainerTypes answers the current edition's ISO 6346 size-types, by code.
func (d Directory) ListContainerTypes(ctx context.Context) ([]api.ContainerType, error) {
	var out []api.ContainerType
	err := d.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		r, err := d.DB.ReadExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := r.Query(txCtx, `SELECT t.code, t.description, t.teu::float8, t.max_gross_kg, t.tare_kg, t.capacity_cm3, t.edition
            FROM cargo_ref.container_size_type t JOIN cargo_ref.equipment_edition e ON e.edition = t.edition AND e.is_current ORDER BY t.code`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c api.ContainerType
			var teu float64
			if err := rows.Scan(&c.Code, &c.Description, &teu, &c.MaxGrossKg, &c.TareKg, &c.CapacityCM3, &c.Edition); err != nil {
				return err
			}
			c.TEUTenths = int(teu*10 + 0.5)
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

// ListULDTypes answers the current edition's IATA ULD types, by code, without their figures.
func (d Directory) ListULDTypes(ctx context.Context) ([]api.ULDType, error) {
	var out []api.ULDType
	err := d.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		r, err := d.DB.ReadExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := r.Query(txCtx, `SELECT t.code, t.category, t.description, t.edition
            FROM cargo_ref.uld_type t JOIN cargo_ref.equipment_edition e ON e.edition = t.edition AND e.is_current ORDER BY t.code`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var u api.ULDType
			if err := rows.Scan(&u.Code, &u.Category, &u.Description, &u.Edition); err != nil {
				return err
			}
			out = append(out, u)
		}
		return rows.Err()
	})
	return out, err
}
