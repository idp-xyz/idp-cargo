package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// House manifests (V2.152; 验收标准_阶段7_报关与舱单.md 十五, 十六). DOC's data and the time limit are read outside CUS's
// transaction (T3); a manifest's commands lock its row.

func (d Deps) manifestsReady() error {
	if d.Manifests == nil || d.ManifestSources == nil || d.ManifestRenderer == nil {
		return ErrMissingDependency
	}
	return nil
}

// ComposeManifest writes DOC's house document as a house manifest's data: each party's code in the manifest's format,
// the shipper's organization phone alone.
func ComposeManifest(f api.HouseDocumentManifestFacts) cus.ManifestContent {
	party := func(p api.ManifestPartyFacts, phone bool) cus.ManifestParty {
		out := cus.ManifestParty{Name: strings.TrimSpace(p.Name), Address: strings.TrimSpace(p.Address), Country: p.Country,
			Code: cus.PartyCode(p.Country, p.Identifiers), ToOrder: strings.TrimSpace(p.ToOrder)}
		if phone {
			out.Phone = strings.TrimSpace(p.Phone)
		}
		if out.ToOrder != "" {
			out.Code = ""
		}
		return out
	}
	c := cus.ManifestContent{DocumentKind: f.DocumentKind, Mode: f.Mode, HouseNumber: strings.TrimSpace(f.HouseNumber),
		MasterNumber: strings.TrimSpace(f.MasterNumber), Shipper: party(f.Shipper, true), Consignee: party(f.Consignee, false), Packs: f.Packs,
		PackageType: f.PackageType, GrossGrams: f.GrossGrams, Description: strings.TrimSpace(f.Description), PortOfLoading: f.PortOfLoading,
		PortOfDischarge: f.PortOfDischarge, Conveyance: strings.TrimSpace(f.Conveyance), Voyage: strings.TrimSpace(f.Voyage),
		Document: cus.DocRef{DocumentID: f.DocumentID, Version: f.Version, SHA256: f.SHA256}}
	if f.Notify != nil {
		n := party(*f.Notify, false)
		c.Notify = &n
	}
	return c
}

// manifestID is the id of a house document's manifest under a master, its seq-th there.
func manifestID(tenant, document, master string, seq int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x1f%s\x1f%s\x1f%d", tenant, document, master, seq)))
	return "HM-" + strings.ToUpper(hex.EncodeToString(sum[:8]))
}

func (d Deps) manifestFacts(ctx context.Context, tenant, document string) (api.HouseDocumentManifestFacts, error) {
	f, err := d.ManifestSources.HouseDocumentForManifest(ctx, tenant, document)
	return f, unknown(err, "house document", document)
}

// manifestOf reads a manifest in a transaction of its own.
func (d Deps) manifestOf(ctx context.Context, tenant, id string) (cus.ManifestState, error) {
	var st cus.ManifestState
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		m, _, err := d.Manifests.Get(txCtx, tenant, id)
		if err == nil {
			st = m.State()
		}
		return err
	})
	return st, err
}

// ReconcileHouseManifests brings a house document's manifests to DOC's data now (the thirty-fourth decision 4).
func (d Deps) ReconcileHouseManifests(ctx context.Context, cmd api.ReconcileHouseManifests) (Receipt, error) {
	if err := d.manifestsReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionReconcileHouseManifests, cmd.DocumentID, at)
	if err != nil {
		return Receipt{}, err
	}
	f, err := d.manifestFacts(ctx, cmd.TenantID, cmd.DocumentID)
	if err != nil {
		return Receipt{}, err
	}
	content := ComposeManifest(f)
	if !f.Cancelled && f.Version == 0 {
		// no version approved or issued (a draft, or one refreshed back to a draft): not cancelled, the manifests are
		// left as they are (the review of V2.152, H3); the hand-over reads DOC again and refuses old data
		return d.commit(ctx, s, cmd.CommandID, hash, func(context.Context) (Receipt, []cus.Event, error) { return Receipt{}, nil, nil })
	}
	live := !f.Cancelled
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		ids, err := d.Manifests.OfDocument(txCtx, cmd.TenantID, cmd.DocumentID)
		if err != nil {
			return Receipt{}, nil, err
		}
		var touched []string
		var events []cus.Event
		found, under := false, 0 // an open manifest under the document's master; the manifests there ever
		for _, id := range ids {
			m, revision, err := d.Manifests.Lock(txCtx, cmd.TenantID, id)
			if err != nil {
				return Receipt{}, nil, err
			}
			st := m.State()
			master := st.Versions[0].Content.MasterNumber
			if master == content.MasterNumber {
				under++
			}
			if st.Status != cus.ManifestOpen {
				continue
			}
			changed := false
			switch {
			case live && master == content.MasterNumber:
				found = true
				// another files it until the capability lets us: then ours, while never handed over nor answered (十八 2)
				takenOver := st.Level == cus.L0 && d.manifestLevel(txCtx, cmd.TenantID, st.LegalEntityID, at) == cus.L1 && m.TakeOver(at)
				changed, err = m.Draft(content, cus.PurposeFile, fmt.Sprintf("DOC's house document %s version %d", f.DocumentID, f.Version), cmd.ActorID, at, entered)
				changed = changed || takenOver
			default:
				why := "the house document is cancelled"
				if live {
					why = fmt.Sprintf("the house is under master %s now, not %s", content.MasterNumber, master)
				}
				if err = m.End(why, cmd.ActorID, at); errors.Is(err, cus.ErrInvalidManifest) { // handed over: customs deletes it
					changed, err = m.Draft(m.Latest().Content, cus.PurposeDelete, why, cmd.ActorID, at, entered)
				} else {
					changed = err == nil
				}
			}
			if err != nil {
				return Receipt{}, nil, err
			}
			if changed {
				if _, err = d.Manifests.Save(txCtx, m, revision); err != nil {
					return Receipt{}, nil, err
				}
				touched, events = append(touched, id), append(events, m.Events()...)
			}
		}
		if live && !found {
			level := d.manifestLevel(txCtx, cmd.TenantID, f.LegalEntityID, at)
			id := manifestID(cmd.TenantID, cmd.DocumentID, content.MasterNumber, under+1)
			m, err := cus.NewManifest(cmd.TenantID, id, cmd.DocumentID, f.ShipmentID, f.LegalEntityID, level, content, cmd.ActorID, at, entered)
			if err != nil {
				return Receipt{}, nil, err
			}
			if err = d.Manifests.Insert(txCtx, m); err != nil {
				return Receipt{}, nil, err
			}
			touched, events = append(touched, id), append(events, m.Events()...)
		}
		return Receipt{ManifestID: strings.Join(touched, ",")}, events, nil
	})
}

// manifestLevel is the level the house manifest capability gives the legal entity at a time: L0 with none.
func (d Deps) manifestLevel(ctx context.Context, tenant, entity string, at time.Time) cus.Level {
	v, found, err := d.Capabilities.At(ctx, tenant, entity, cus.HouseManifest, at)
	if err != nil || !found {
		return cus.L0
	}
	return v.LevelAt(at)
}

// changeManifest runs a command on a manifest at its expected revision (no check with expected < 0).
func (d Deps) changeManifest(ctx context.Context, cmd any, s Scope, commandID, action, id string, expected int64, at time.Time,
	apply func(txCtx context.Context, m *cus.Manifest, entered time.Time) (Receipt, error)) (Receipt, error) {
	if err := d.manifestsReady(); err != nil {
		return Receipt{}, err
	}
	hash, stored, replayed, err := d.begin(ctx, s, commandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	entered, err := d.entered(ctx, s, action, id, at)
	if err != nil {
		return Receipt{}, err
	}
	if err = d.evidenceStored(ctx, s.TenantID, cmd); err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		m, revision, err := d.Manifests.Lock(txCtx, s.TenantID, id)
		if err != nil {
			return Receipt{}, nil, err
		}
		if expected >= 0 && revision != expected {
			return Receipt{}, nil, fmt.Errorf("%w: house manifest %s is at revision %d, not %d", ErrRevision, id, revision, expected)
		}
		r, err := apply(txCtx, m, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		next, err := d.Manifests.Save(txCtx, m, revision)
		if err != nil {
			return Receipt{}, nil, err
		}
		r.ManifestID, r.Revision, r.Version = id, next, m.Latest().No
		return r, m.Events(), nil
	})
}

func change(c *api.ChangeApplication) *cus.ChangeApplication {
	if c == nil {
		return nil
	}
	return &cus.ChangeApplication{Situation: c.Situation, EvidenceRef: c.EvidenceRef, EvidenceSHA256: c.EvidenceSHA256}
}

// PrepareHouseManifest freezes the draft against DOC's data now.
func (d Deps) PrepareHouseManifest(ctx context.Context, cmd api.PrepareHouseManifest) (Receipt, error) {
	if err := d.manifestsReady(); err != nil {
		return Receipt{}, err
	}
	st, err := d.manifestOf(ctx, cmd.TenantID, cmd.ManifestID)
	if err != nil {
		return Receipt{}, err
	}
	f, err := d.manifestFacts(ctx, cmd.TenantID, st.DocumentID)
	if err != nil {
		return Receipt{}, err
	}
	at := cmd.OccurredAt.UTC()
	return d.changeManifest(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionPrepareHouseManifest, cmd.ManifestID, cmd.ExpectedRevision, at,
		func(_ context.Context, m *cus.Manifest, entered time.Time) (Receipt, error) {
			fresh := ComposeManifest(f)
			if m.Latest().Purpose == cus.PurposeDelete { // a deletion carries what it deletes, not DOC's data now
				fresh = m.Latest().Content
			}
			changes, problems, err := m.Prepare(fresh, cmd.ActorID, at, entered)
			switch {
			case len(changes) > 0:
				return Receipt{}, fmt.Errorf("%w: %s", err, strings.Join(changes, "; "))
			case len(problems) > 0:
				return Receipt{}, fmt.Errorf("%w: %s", err, strings.Join(problems, "; "))
			}
			return Receipt{}, err
		})
}

// HandOverHouseManifest records the latest version handed over to a transmitter the house manifest capability lists
// then and now, after DOC's data is read again (the thirty-fourth decision 4); refused and recorded BLOCKED otherwise.
func (d Deps) HandOverHouseManifest(ctx context.Context, cmd api.HandOverHouseManifest) (Receipt, error) {
	if err := d.manifestsReady(); err != nil {
		return Receipt{}, err
	}
	st, err := d.manifestOf(ctx, cmd.TenantID, cmd.ManifestID)
	if err != nil {
		return Receipt{}, err
	}
	f, err := d.manifestFacts(ctx, cmd.TenantID, st.DocumentID)
	if err != nil {
		return Receipt{}, err
	}
	// authorized before anything is read (the review of V2.156, M1)
	if err := d.authorize(ctx, Scope{cmd.TenantID, cmd.ActorID}, api.ActionHandOverHouseManifest, cmd.ManifestID); err != nil {
		return Receipt{}, err
	}
	// the screening gate (V2.156, 二十三 3), when enabled: the shipment's orders, unless the version asks customs to delete
	// the manifest; a replay answers what it recorded
	on, err := d.gateEnabled(ctx, cmd.TenantID)
	if err != nil {
		return Receipt{}, err
	}
	if n := len(st.Versions); on && n > 0 && st.Versions[n-1].Purpose != cus.PurposeDelete && st.ShipmentID != "" {
		if _, stored, replayed, err := d.begin(ctx, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, cmd); err != nil {
			return Receipt{}, err
		} else if replayed {
			if stored.Blocked {
				return stored, fmt.Errorf("%w: hand-over %s of house manifest %s", ErrFilingBlocked, stored.SubmissionID, stored.ManifestID)
			}
			return stored, nil
		}
		sh, err := d.Sources.Shipment(ctx, cmd.TenantID, st.ShipmentID)
		if err != nil {
			return Receipt{}, err
		}
		if err = d.gate(ctx, cmd.TenantID, st.ShipmentID, sh.OrderIDs, "house manifest "+cmd.ManifestID+" is not handed over", cmd.OccurredAt.UTC()); err != nil {
			return Receipt{}, err
		}
	}
	due, err := d.ManifestSources.ManifestDeadline(ctx, cmd.TenantID, st.ShipmentID, f.Mode)
	if err != nil {
		return Receipt{}, err
	}
	at := cmd.OccurredAt.UTC()
	limit := cus.Deadline{At: due.At, Source: due.Source, NoLaterThan: due.NoLaterThan}
	r, err := d.changeManifest(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionHandOverHouseManifest, cmd.ManifestID, cmd.ExpectedRevision,
		at, func(txCtx context.Context, m *cus.Manifest, entered time.Time) (Receipt, error) {
			v := m.Latest()
			if fresh := ComposeManifest(f); v.Purpose == cus.PurposeFile && fresh.Digest() != v.Content.Digest() {
				return Receipt{}, fmt.Errorf("%w: DOC's house document %s is at version %d now; reconcile and prepare again", cus.ErrSourcesChanged,
					f.DocumentID, f.Version)
			}
			entity := m.State().LegalEntityID
			checked, err := d.Capabilities.Lock(txCtx, cmd.TenantID, entity, cus.HouseManifest, true)
			if err != nil {
				return Receipt{}, err
			}
			then, found, err := d.Capabilities.At(txCtx, cmd.TenantID, entity, cus.HouseManifest, cus.Then(at, checked))
			if err != nil {
				return Receipt{}, err
			}
			current, foundNow, err := d.Capabilities.Latest(txCtx, cmd.TenantID, entity, cus.HouseManifest)
			if err != nil {
				return Receipt{}, err
			}
			out := Receipt{SubmissionID: cmd.SubmissionID}
			t, refused := cus.PartyInForce(cus.HouseManifest, lastOf(then, found), lastOf(current, foundNow), entity, cmd.TransmitterPartyID, at, checked)
			if refused != nil {
				out.Blocked = true
				return out, m.Block(cmd.SubmissionID, cmd.TransmitterPartyID, refused.Error(), limit, cmd.ActorID, at, entered)
			}
			pdf, _, err := d.ManifestRenderer.RenderManifest(m.State(), v.No)
			if err != nil {
				return Receipt{}, err
			}
			declared := false
			if m.FilingHandedOver() { // V2.201: once customs has the export declaration, a change goes by application
				if declared, err = d.declared(txCtx, cmd.TenantID, m.State().ShipmentID); err != nil {
					return Receipt{}, err
				}
			}
			sum := sha256.Sum256(pdf)
			return out, m.HandOver(cmd.SubmissionID, t, then.Version, hex.EncodeToString(sum[:]), limit, declared, change(cmd.Change), cmd.ActorID, at, entered)
		})
	if err == nil && r.Blocked {
		return r, fmt.Errorf("%w: hand-over %s of house manifest %s", ErrFilingBlocked, r.SubmissionID, r.ManifestID)
	}
	return r, err
}

// declared reports whether customs has a shipment's export declaration (cus.Clearance.Declared), in the command's
// transaction: the case is locked, so that no receipt of it is recorded meanwhile.
func (d Deps) declared(ctx context.Context, tenant, shipment string) (bool, error) {
	if d.Clearances == nil || d.Declarations == nil || shipment == "" {
		return false, nil
	}
	c, _, err := d.Cases.OfShipment(ctx, tenant, shipment)
	if errors.Is(err, ErrUnknownCase) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	cl, _, err := d.clearance(ctx, tenant, c.State().CaseID, "")
	if err != nil {
		return false, err
	}
	return cl.Declared(), nil
}

// ExportDeclaration answers what is known of a shipment's export declaration: DECLARED once customs has it, WITH_BROKER
// while a hand-over has no answer of customs; "" with neither (V2.201).
func (q Queries) ExportDeclaration(ctx context.Context, tenant, shipment string) (out string, err error) {
	if q.Clearances == nil || q.Declarations == nil || shipment == "" {
		return "", nil
	}
	err = q.read(ctx, tenant, func(txCtx context.Context) error {
		c, _, err := q.Cases.OfShipment(txCtx, tenant, shipment)
		if errors.Is(err, ErrUnknownCase) {
			return nil
		}
		if err != nil {
			return err
		}
		cl, err := q.clearance(txCtx, tenant, c, false)
		if err != nil {
			return err
		}
		switch {
		case cl.Declared():
			out = api.ExportDeclared
		case cl.WithBroker():
			out = api.ExportWithBroker
		}
		return nil
	})
	return out, err
}

// RecordManifestOutcome records what became of a hand-over with the transmitter.
func (d Deps) RecordManifestOutcome(ctx context.Context, cmd api.RecordManifestOutcome) (Receipt, error) {
	if err := d.manifestsReady(); err != nil {
		return Receipt{}, err
	}
	var id string
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		id, err = d.Manifests.OfSubmission(txCtx, cmd.TenantID, cmd.SubmissionID)
		return err
	})
	if err != nil {
		return Receipt{}, err
	}
	at := cmd.OccurredAt.UTC()
	return d.changeManifest(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionRecordManifestOutcome, id, cmd.ExpectedRevision, at,
		func(_ context.Context, m *cus.Manifest, entered time.Time) (Receipt, error) {
			return Receipt{SubmissionID: cmd.SubmissionID}, m.RecordOutcome(cmd.SubmissionID, cus.Outcome(cmd.Outcome), cmd.EvidenceRef, cmd.EvidenceSHA256,
				cmd.Reason, cmd.ActorID, at, entered)
		})
}

// RecordManifestReceipt records customs' answer of a house manifest; a source's message recorded before and not disputed
// answers its first receipt.
func (d Deps) RecordManifestReceipt(ctx context.Context, cmd api.RecordManifestReceipt) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeManifest(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionRecordManifestReceipt, cmd.ManifestID, -1, at,
		func(_ context.Context, m *cus.Manifest, entered time.Time) (Receipt, error) {
			said := cus.CustomsReceipt{ReceiptID: cmd.ReceiptID, SubmissionID: cmd.SubmissionID, Kind: cus.ReceiptKind(cmd.Kind),
				Source: cus.ReceiptSource(cmd.Source), MessageID: cmd.MessageID, CustomsAt: cmd.CustomsAt, BillNo: cmd.HouseNumber,
				EvidenceRef: cmd.EvidenceRef, EvidenceSHA256: cmd.EvidenceSHA256, Reason: cmd.Reason, RecordedBy: cmd.ActorID}
			prior, ok, err := m.Recorded(said)
			if err != nil || ok {
				return Receipt{ReceiptID: prior.ReceiptID}, err
			}
			return Receipt{ReceiptID: cmd.ReceiptID}, m.RecordReceipt(said, at, entered)
		})
}

// VerifyManifestReceipt verifies a receipt of a house manifest.
func (d Deps) VerifyManifestReceipt(ctx context.Context, cmd api.VerifyManifestReceipt) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeManifest(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionVerifyManifestReceipt, cmd.ManifestID, cmd.ExpectedRevision,
		at, func(_ context.Context, m *cus.Manifest, entered time.Time) (Receipt, error) {
			return Receipt{ReceiptID: cmd.ReceiptID}, m.VerifyReceipt(cmd.ReceiptID, cmd.ActorID, at, entered)
		})
}

// DisputeManifestReceipt marks a receipt of a house manifest disputed.
func (d Deps) DisputeManifestReceipt(ctx context.Context, cmd api.DisputeManifestReceipt) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.changeManifest(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionDisputeManifestReceipt, cmd.ManifestID, cmd.ExpectedRevision,
		at, func(_ context.Context, m *cus.Manifest, entered time.Time) (Receipt, error) {
			return Receipt{ReceiptID: cmd.ReceiptID}, m.DisputeReceipt(cmd.ReceiptID, cmd.Reason, cmd.ActorID, at, entered)
		})
}

// Manifest reads a house manifest.
func (q Queries) Manifest(ctx context.Context, tenant, id string) (*cus.Manifest, int64, error) {
	if q.Manifests == nil {
		return nil, 0, ErrMissingDependency
	}
	var m *cus.Manifest
	var revision int64
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		m, revision, err = q.Manifests.Get(txCtx, tenant, id)
		return err
	})
	return m, revision, err
}

// ManifestsOf reads the house manifests a document has, or those waiting for an update (toUpdate > 0, at most that
// many), or the shipments' (at most 100).
func (q Queries) ManifestsOf(ctx context.Context, tenant, document string, toUpdate int, shipments []string) ([]*cus.Manifest, []int64, error) {
	if q.Manifests == nil {
		return nil, nil, ErrMissingDependency
	}
	if shipments != nil && (len(shipments) == 0 || len(shipments) > 100 || slices.Contains(shipments, "")) {
		return nil, nil, fmt.Errorf("%w: 1 to 100 shipment ids", ErrInvalidQuery)
	}
	var out []*cus.Manifest
	var revisions []int64
	err := q.read(ctx, tenant, func(txCtx context.Context) error {
		var ids []string
		var err error
		switch {
		case shipments != nil:
			ids, err = q.Manifests.OfShipments(txCtx, tenant, shipments)
		case toUpdate > 0:
			ids, err = q.Manifests.ToUpdate(txCtx, tenant, toUpdate)
		default:
			ids, err = q.Manifests.OfDocument(txCtx, tenant, document)
		}
		if err != nil {
			return err
		}
		for _, id := range ids {
			m, revision, err := q.Manifests.Get(txCtx, tenant, id)
			if err != nil {
				return err
			}
			out, revisions = append(out, m), append(revisions, revision)
		}
		return nil
	})
	return out, revisions, err
}
