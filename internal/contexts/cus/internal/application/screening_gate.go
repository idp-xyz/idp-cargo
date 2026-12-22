package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// The screening gate (V2.156; 验收标准_阶段7_报关与舱单.md 二十三; the owner's thirty-sixth decision).

// ScreeningGateStore is the gate's versions; part of the screening store.
type ScreeningGateStore interface {
	Gate(ctx context.Context, tenant string) ([]cus.GateVersion, error)
	InsertGate(ctx context.Context, v cus.GateVersion) error
}

const gateSubject = "screening-gate"

// SetScreeningGate enables the tenant's gate or disables it with its reason (by name: the compliance staff).
func (d Deps) SetScreeningGate(ctx context.Context, cmd api.SetScreeningGate) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	gates, ok := d.Screening.(ScreeningGateStore)
	if !ok {
		return Receipt{}, ErrMissingDependency
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionManageScreeningGate, gateSubject, at)
	if err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		versions, err := gates.Gate(txCtx, cmd.TenantID)
		if err != nil {
			return Receipt{}, nil, err
		}
		var last *cus.GateVersion
		if n := len(versions); n > 0 {
			last = &versions[n-1]
		}
		v, events, err := cus.NextGate(cmd.TenantID, last, cmd.Enabled, cmd.Reason, cmd.ActorID, at, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		if err = gates.InsertGate(txCtx, v); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{Kind: "ScreeningGate", ScreeningID: gateSubject, Version: v.Version, Revision: int64(v.Version)}, events, nil
	})
}

// ScreeningGate reads the tenant's gate.
func (q Queries) ScreeningGate(ctx context.Context, tenant string) ([]cus.GateVersion, error) {
	gates, ok := q.Screening.(ScreeningGateStore)
	if !ok {
		return nil, ErrMissingDependency
	}
	var out []cus.GateVersion
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, err = gates.Gate(txCtx, tenant)
		return err
	})
	return out, err
}

// Clearance answers whether the gate lets the orders' work go on (二十三 2): the gate not enabled (or screening not wired)
// lets everything go; enabled, each subject (the orders' trading parties and the addresses entered on them, and the
// parties given) is judged as it stands (the thirty-sixth decision 3): never screened, held; else screened again on its
// facts and the active lists without recording, with the decisions its case holds. Read outside the caller's
// transaction; a party ORG does not know blocks.
func (d Deps) Clearance(ctx context.Context, tenant string, orders, parties []string, at time.Time) (api.ScreeningClearance, error) {
	gates, ok := d.Screening.(ScreeningGateStore)
	if d.Screening == nil || !ok || d.Tx == nil {
		return api.ScreeningClearance{}, nil
	}
	var versions []cus.GateVersion
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		versions, err = gates.Gate(txCtx, tenant)
		return err
	})
	if err != nil || len(versions) == 0 || !versions[len(versions)-1].Enabled {
		return api.ScreeningClearance{}, err
	}
	out := api.ScreeningClearance{Enabled: true, Blocked: []api.ScreeningBlock{}}
	if d.ScreeningSources == nil {
		return api.ScreeningClearance{}, ErrMissingDependency
	}
	var subjects []api.ScreeningSubjectFacts
	seen := map[string]bool{}
	add := func(f api.ScreeningSubjectFacts) {
		if k := f.Kind + "\x00" + f.ID; !seen[k] {
			seen[k] = true
			subjects = append(subjects, f)
		}
	}
	party := func(id string) error {
		if seen[cus.SubjectParty+"\x00"+id] {
			return nil
		}
		f, err := d.ScreeningSources.PartyForScreening(ctx, tenant, id)
		if errors.Is(err, api.ErrNotFound) {
			out.Blocked = append(out.Blocked, api.ScreeningBlock{SubjectKind: cus.SubjectParty, SubjectID: id, Status: api.NotScreened,
				Why: "party " + id + " is not known to ORG"})
			seen[cus.SubjectParty+"\x00"+id] = true
			return nil
		}
		if err != nil {
			return err
		}
		add(f)
		return nil
	}
	for _, o := range slices.Compact(slices.Sorted(slices.Values(orders))) {
		ids, err := d.ScreeningSources.OrderPartiesForScreening(ctx, tenant, o)
		if err != nil {
			return api.ScreeningClearance{}, err
		}
		for _, id := range ids {
			if err = party(id); err != nil {
				return api.ScreeningClearance{}, err
			}
		}
		fs, err := d.ScreeningSources.OrderAddressesForScreening(ctx, tenant, o)
		if err != nil {
			return api.ScreeningClearance{}, err
		}
		for _, f := range fs {
			add(f)
		}
	}
	for _, id := range parties {
		if err = party(strings.TrimSpace(id)); err != nil {
			return api.ScreeningClearance{}, err
		}
	}
	// the lists and the cases read in one transaction, the lists folded once (the review of V2.156, L2 and L3)
	err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		lists, err := d.Screening.ActiveLists(txCtx, tenant)
		if err != nil {
			return err
		}
		for _, f := range subjects {
			subject := cus.ScreeningSubject{Kind: f.Kind, ID: f.ID, OrderID: f.OrderID, Operator: f.Operator, Name: f.Name, Aliases: f.Aliases,
				Identifiers: f.Identifiers, Country: f.Country}
			id, found, err := d.Screening.CaseOf(txCtx, tenant, f.Kind, f.ID)
			if err != nil {
				return err
			}
			var c *cus.ScreeningCase
			if found {
				if c, _, err = d.Screening.GetCase(txCtx, tenant, id); err != nil {
					return err
				}
			}
			got, err := cus.Clear(c, subject, lists, at) // the shared lists: folded once, by the first subject that needs matching
			if err != nil {
				return err
			}
			if got.Blocked {
				out.Blocked = append(out.Blocked, api.ScreeningBlock{SubjectKind: got.Kind, SubjectID: got.ID, CaseID: got.CaseID, Status: got.Status, Why: got.Why()})
			}
		}
		return nil
	})
	if err != nil {
		return api.ScreeningClearance{}, err
	}
	return out, nil
}

// gateEnabled reports whether the tenant's gate is enabled; screening not wired: not.
func (d Deps) gateEnabled(ctx context.Context, tenant string) (bool, error) {
	gates, ok := d.Screening.(ScreeningGateStore)
	if d.Screening == nil || !ok || d.Tx == nil {
		return false, nil
	}
	var versions []cus.GateVersion
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		versions, err = gates.Gate(txCtx, tenant)
		return err
	})
	return len(versions) > 0 && versions[len(versions)-1].Enabled, err
}

// gate refuses what the gate blocks for the shipment's orders and the parties its house documents print (二十三 3; the
// review of V2.156, M4): ErrScreeningHeld naming each subject and its case.
func (d Deps) gate(ctx context.Context, tenant, shipment string, orders []string, what string, at time.Time) error {
	var parties []string
	if dp, ok := d.ScreeningSources.(api.ScreeningDocumentParties); ok && shipment != "" {
		got, err := dp.DocumentPartiesForScreening(ctx, tenant, shipment)
		if err != nil && !errors.Is(err, api.ErrNotFound) {
			return err
		}
		parties = got
	}
	c, err := d.Clearance(ctx, tenant, orders, parties, at)
	if err != nil {
		return err
	}
	if !c.Clear() {
		return fmt.Errorf("%w: %s: %s", cus.ErrScreeningHeld, what, c.Why())
	}
	return nil
}

// ScreenShipment screens the parties and the addresses of a shipment's orders, in one command (the platform's: the
// worker screens the shipments in flight once the gate is set, the review of V2.156 M5).
func (d Deps) ScreenShipment(ctx context.Context, cmd api.ScreenShipment) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionScreenSubjects, cmd.ShipmentID, at)
	if err != nil {
		return Receipt{}, err
	}
	sh, err := d.Sources.Shipment(ctx, cmd.TenantID, cmd.ShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	var fs []api.ScreeningSubjectFacts
	seen := map[string]bool{}
	for _, o := range sh.OrderIDs {
		addresses, err := d.ScreeningSources.OrderAddressesForScreening(ctx, cmd.TenantID, o)
		if err != nil && !errors.Is(err, api.ErrNotFound) {
			return Receipt{}, err
		}
		fs = append(fs, addresses...)
		parties, err := d.ScreeningSources.OrderPartiesForScreening(ctx, cmd.TenantID, o)
		if err != nil && !errors.Is(err, api.ErrNotFound) {
			return Receipt{}, err
		}
		for _, id := range parties {
			if seen[id] {
				continue
			}
			seen[id] = true
			f, err := d.ScreeningSources.PartyForScreening(ctx, cmd.TenantID, id)
			if errors.Is(err, api.ErrNotFound) {
				continue
			}
			if err != nil {
				return Receipt{}, err
			}
			fs = append(fs, f)
		}
	}
	return d.screen(ctx, s, cmd.CommandID, hash, cmd.Reason, at, entered, fs, nil)
}
