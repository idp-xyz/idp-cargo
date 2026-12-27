package bootstrap

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The people who signed in (V2.199; 验收标准_阶段12_试点准备.md 六): the name of each, as the token gave it, which the UI
// shows for the ids the records keep, and the roles by which a colleague is chosen for a case. Kept three years after the
// last sign-in and purged with the personal data.

// personalPeople is the context a personal data request's hit names for a person who signed in.
const personalPeople = "PLATFORM"

// People keeps the people who signed in.
type People struct{ DB *bentopg.DB }

// Person is a colleague: Recent when seen in the last 90 days. When exactly is not answered: colleagues have no use for it.
type Person struct {
	ActorID string
	Name    string
	Roles   []string
	Recent  bool
}

// ListPeople is the query of GET /v1/people.
type ListPeople struct {
	TenantID string
	ActorID  string
}

// peopleLimit bounds the list: past it, those not seen for longest are left out, and show as their ids.
const peopleLimit = 5000

func (p People) tx(ctx context.Context, tenant string, do func(context.Context, bentopg.Executor) error) error {
	return bento.TenantTransactor{DB: p.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := p.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return do(txCtx, e)
	})
}

// Seen records that a person signed in, when the token has a name: written once a day at most, unless the name or the roles
// are others now.
func (p People) Seen(ctx context.Context, who identity.Principal) error {
	if who.TenantID == "" || who.ActorID == "" || who.Name == "" {
		return nil
	}
	roles := slices.Clone(who.Roles)
	slices.Sort(roles)
	roles = slices.Compact(roles)
	if roles = roles[:min(len(roles), 50)]; roles == nil {
		roles = []string{}
	}
	return p.tx(ctx, who.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_platform.person AS p (tenant_id,actor_id,name,roles,first_seen_at,last_seen_at) VALUES ($1,$2,$3,$4,now(),now())
          ON CONFLICT (tenant_id,actor_id) DO UPDATE SET name=excluded.name, roles=excluded.roles, last_seen_at=now()
          WHERE (p.name,p.roles) IS DISTINCT FROM (excluded.name,excluded.roles) OR p.last_seen_at < now() - interval '1 day'`,
			who.TenantID, who.ActorID, who.Name, roles)
		return err
	})
}

// List answers the tenant's people, those seen last first.
func (p People) List(ctx context.Context, tenant string) ([]Person, error) {
	out := []Person{}
	err := p.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT actor_id,name,roles,last_seen_at > now() - interval '90 days' FROM cargo_platform.person
          WHERE tenant_id=$1 ORDER BY last_seen_at DESC, actor_id LIMIT $2`, tenant, peopleLimit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Person, error) {
			var x Person
			err := r.Scan(&x.ActorID, &x.Name, &x.Roles, &x.Recent)
			return x, err
		})
		return err
	})
	if out == nil {
		out = []Person{}
	}
	return out, err
}

// FindPersonalData finds the people who signed in under one of the names a personal data request gives, one more than the
// limit at most. The caller has checked the permission to handle requests.
func (p People) FindPersonalData(ctx context.Context, tenant string, v kernel.PersonalDataValues) ([]kernel.PersonalDataHit, error) {
	hits := []kernel.PersonalDataHit{}
	if len(v.Names) == 0 {
		return hits, nil
	}
	err := p.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT actor_id,name FROM cargo_platform.person WHERE tenant_id=$1 ORDER BY actor_id`, tenant)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if err = rows.Scan(&id, &name); err != nil {
				return err
			}
			if slices.Contains(v.Names, kernel.NormalizeName(name)) && len(hits) <= kernel.PersonalDataLimit {
				hits = append(hits, kernel.PersonalDataHit{Context: personalPeople, Kind: "PERSON", Subject: id, Matched: []string{"name"}})
			}
		}
		return rows.Err()
	})
	return hits, err
}

// ReadPersonalData answers what is kept of a person who signed in, for the person's own request.
func (p People) ReadPersonalData(ctx context.Context, tenant, id string) ([]kernel.PersonalDataItem, error) {
	var name string
	var roles []string
	err := p.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT name,roles FROM cargo_platform.person WHERE tenant_id=$1 AND actor_id=$2`, tenant, id).Scan(&name, &roles)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []kernel.PersonalDataItem{{Version: 1, Values: map[string]any{"name": name, "roles": strings.Join(roles, ", ")}}}, nil
}

// Purge deletes a batch of the tenant's people not seen for three years, answering how many.
func (p People) Purge(ctx context.Context, tenant string, limit int) (int, error) {
	var n int
	err := p.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `DELETE FROM cargo_platform.person WHERE tenant_id=$1 AND actor_id IN (SELECT actor_id FROM cargo_platform.person
          WHERE tenant_id=$1 AND last_seen_at < now() - interval '3 years' ORDER BY last_seen_at LIMIT $2)`, tenant, limit)
		n = int(tag.RowsAffected())
		return err
	})
	return n, err
}
