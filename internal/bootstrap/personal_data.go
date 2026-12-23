package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// Personal data requests (V2.172; 验收标准_阶段10_收尾余项.md 二 1): a person asks to read, correct or delete what the
// tenant keeps of them; the privacy staff (org:HandlePersonalDataRequests, by name) open the request with the name,
// phone or e-mail the person gives, and the platform asks ORG, COM, SEA and then DOC where they keep the person (each
// context checking its own permission, by name). The request keeps the hits, never the values; the copy is read through
// the contexts' own reads for the person's own request, which log each read; corrections and erasures are made with the
// contexts' commands and noted on the request; closing it says what was done. Kept three years after it is closed.

// Personal data request kinds, states and permission.
const (
	ActionHandlePersonalDataRequests = "HandlePersonalDataRequests" // org, by name
	RequestAccess                    = "ACCESS"
	RequestCorrection                = "CORRECTION"
	RequestDeletion                  = "DELETION"
	RequestOpen                      = "OPEN"
	RequestAnswered                  = "ANSWERED"
	RequestClosed                    = "CLOSED"
	ToDoPersonalDataRequest          = "PERSONAL_DATA_REQUEST"
	ToDoLongArchivedContacts         = "LONG_ARCHIVED_CONTACTS"
	RolePrivacy                      = "privacy"
)

// PersonalDataRequest is a request with where the person was found and what was done.
type PersonalDataRequest struct {
	RequestID          string
	Kind               string
	RequesterReference string
	LookedFor          []string // which of name, phone, email were given; never their values
	Hits               []kernel.PersonalDataHit
	Status             string
	OpenedBy           string
	OpenedAt           time.Time
	ClosedBy           string `json:",omitempty"`
	ClosedAt           *time.Time
	Outcome            string `json:",omitempty"`
	Events             []PersonalDataRequestEvent
}

// PersonalDataRequestEvent is what was done on a request.
type PersonalDataRequestEvent struct {
	EventNo int
	Kind    string
	ActorID string
	Note    string `json:",omitempty"`
	At      time.Time
}

// The requests' commands and queries.
type (
	OpenPersonalDataRequest struct {
		CommandID          string
		TenantID           string
		ActorID            string
		Kind               string
		RequesterReference string
		Name               string
		Phone              string
		Email              string
		OccurredAt         time.Time
	}
	CopyPersonalData struct {
		CommandID  string
		TenantID   string
		ActorID    string
		RequestID  string
		OccurredAt time.Time
	}
	NotePersonalDataRequest struct {
		CommandID  string
		TenantID   string
		ActorID    string
		RequestID  string
		Note       string // what was done, such as "contact C-1 of party P erased"; no personal data
		OccurredAt time.Time
	}
	ClosePersonalDataRequest struct {
		CommandID  string
		TenantID   string
		ActorID    string
		RequestID  string
		Outcome    string
		OccurredAt time.Time
	}
	GetPersonalDataRequest   struct{ TenantID, ActorID, RequestID string }
	ListPersonalDataRequests struct {
		TenantID string
		ActorID  string
		Status   string // OPEN, ANSWERED or CLOSED; empty for all
		Limit    int
	}
	// PersonalDataCopy is the copy of what the tenant keeps of the person, read for their own request.
	PersonalDataCopy struct {
		RequestID string
		Items     []PersonalDataCopyItem
	}
	PersonalDataCopyItem struct {
		Hit    kernel.PersonalDataHit
		Values map[string]any `json:",omitempty"` // the values as the context answers them; none for a dispatch
		Note   string         `json:",omitempty"` // when a value could not be read, why
	}
)

// The contexts a request asks.
type (
	personalORG interface {
		FindPersonalData(ctx context.Context, q orgapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
		GetPartyContacts(ctx context.Context, q orgapi.GetPartyContacts) (orgapi.PartyContacts, error)
	}
	personalCOM interface {
		FindPersonalData(ctx context.Context, q comapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
		GetOrderParties(ctx context.Context, q comapi.GetOrderParties) (comapi.OrderParties, error)
	}
	personalSEA interface {
		FindPersonalData(ctx context.Context, q seaapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
		ReadVgmSignatory(ctx context.Context, q seaapi.ReadVgmSignatory) (seaapi.VgmSignatory, error)
	}
	personalDOC interface {
		FindPersonalData(ctx context.Context, q docapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
	}
)

// PersonalData handles personal data requests.
type PersonalData struct {
	DB  *bentopg.DB
	ORG personalORG
	COM personalCOM
	SEA personalSEA
	DOC personalDOC
}

var errNotPrivacy = errors.New("bootstrap: personal data requests are handled by org:HandlePersonalDataRequests, by name")

func (p *PersonalData) allowed(ctx context.Context, tenant, actor string) error {
	if err := identity.AuthorizeNamed(ctx, "org", tenant, actor, ActionHandlePersonalDataRequests); err != nil {
		return fmt.Errorf("%w: %v", orgapi.ErrUnauthorized, errNotPrivacy)
	}
	return nil
}

func (p *PersonalData) tx(ctx context.Context, tenant string, do func(context.Context, bentopg.Executor) error) error {
	return bento.TenantTransactor{DB: p.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := p.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return do(txCtx, e)
	})
}

// Open opens a request and finds the person: ORG's contacts, COM's order contacts, SEA's signatories, then DOC's
// dispatches of the contacts found. The same command again answers the request it opened.
func (p *PersonalData) Open(ctx context.Context, cmd OpenPersonalDataRequest) (PersonalDataRequest, error) {
	if err := p.allowed(ctx, cmd.TenantID, cmd.ActorID); err != nil {
		return PersonalDataRequest{}, err
	}
	ref := strings.TrimSpace(cmd.RequesterReference)
	switch {
	case cmd.CommandID == "" || len(cmd.CommandID) > 200:
		return PersonalDataRequest{}, fmt.Errorf("%w: an Idempotency-Key", orgapi.ErrRejected)
	case cmd.Kind != RequestAccess && cmd.Kind != RequestCorrection && cmd.Kind != RequestDeletion:
		return PersonalDataRequest{}, fmt.Errorf("%w: the kind is ACCESS, CORRECTION or DELETION", orgapi.ErrRejected)
	case ref == "" || len(ref) > 100:
		return PersonalDataRequest{}, fmt.Errorf("%w: the requester's reference, 1 to 100 characters (a ticket, not the person's details)", orgapi.ErrRejected)
	}
	values := kernel.NewPersonalDataValues(nonEmpty(cmd.Name), nonEmpty(cmd.Phone), nonEmpty(cmd.Email))
	if values.Empty() {
		return PersonalDataRequest{}, fmt.Errorf("%w: a name, a phone of five digits or more, or an e-mail", orgapi.ErrRejected)
	}
	var lookedFor []string
	for _, f := range []struct {
		name string
		v    []string
	}{{"name", values.Names}, {"phone", values.Phones}, {"email", values.Emails}} {
		if len(f.v) > 0 {
			lookedFor = append(lookedFor, f.name)
		}
	}
	sum := sha256.Sum256([]byte(cmd.TenantID + "\x00" + cmd.CommandID))
	id := "PDR-" + hex.EncodeToString(sum[:16])
	if r, found, err := p.get(ctx, cmd.TenantID, id); err != nil || found {
		if err == nil && (r.Kind != cmd.Kind || r.RequesterReference != ref || r.OpenedBy != cmd.ActorID) {
			err = fmt.Errorf("%w: the Idempotency-Key opened another request", orgapi.ErrIdempotencyConflict)
		}
		return r, err
	}
	hits, err := p.find(ctx, cmd.TenantID, cmd.ActorID, values)
	if err != nil {
		return PersonalDataRequest{}, err
	}
	raw, err := json.Marshal(hits)
	if err != nil {
		return PersonalDataRequest{}, err
	}
	err = p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `INSERT INTO cargo_platform.personal_data_request (tenant_id,request_id,kind,requester_reference,looked_for,hits,status,opened_by,opened_at)
            VALUES ($1,$2,$3,$4,$5,$6,'OPEN',$7,now()) ON CONFLICT DO NOTHING`, cmd.TenantID, id, cmd.Kind, ref, lookedFor, raw, cmd.ActorID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return p.event(ctx, e, cmd.TenantID, id, "OPENED", cmd.ActorID, fmt.Sprintf("%d places found", len(hits)))
	})
	if err != nil {
		return PersonalDataRequest{}, err
	}
	r, _, err := p.get(ctx, cmd.TenantID, id)
	return r, err
}

func nonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{s}
}

// find asks each context, under the caller's principal (each context checks its own permission).
func (p *PersonalData) find(ctx context.Context, tenant, actor string, v kernel.PersonalDataValues) ([]kernel.PersonalDataHit, error) {
	var hits []kernel.PersonalDataHit
	org, err := p.ORG.FindPersonalData(ctx, orgapi.FindPersonalData{TenantID: tenant, ActorID: actor, Values: v})
	if err != nil {
		return nil, err
	}
	com, err := p.COM.FindPersonalData(ctx, comapi.FindPersonalData{TenantID: tenant, ActorID: actor, Values: v})
	if err != nil {
		return nil, err
	}
	sea, err := p.SEA.FindPersonalData(ctx, seaapi.FindPersonalData{TenantID: tenant, ActorID: actor, Values: v})
	if err != nil {
		return nil, err
	}
	hits = append(append(append(hits, org...), com...), sea...)
	var keys []string
	for _, h := range org {
		keys = append(keys, kernel.ORGContactKey(h.Subject, h.Item))
	}
	for _, h := range com {
		for _, version := range h.Versions {
			keys = append(keys, kernel.OrderContactKey(h.Subject, h.Item, version))
		}
	}
	if len(keys) > 0 {
		doc, err := p.DOC.FindPersonalData(ctx, docapi.FindPersonalData{TenantID: tenant, ActorID: actor, ContactKeys: keys})
		if err != nil {
			return nil, err
		}
		hits = append(hits, doc...)
	}
	if hits == nil {
		hits = []kernel.PersonalDataHit{}
	}
	return hits, nil
}

func (p *PersonalData) event(ctx context.Context, e bentopg.Executor, tenant, id, kind, actor, note string) error {
	var n int
	if err := e.QueryRow(ctx, `SELECT coalesce(max(event_no),0)+1 FROM cargo_platform.personal_data_request_event WHERE tenant_id=$1 AND request_id=$2`,
		tenant, id).Scan(&n); err != nil {
		return err
	}
	var noteArg any
	if note = strings.TrimSpace(note); note != "" {
		noteArg = cut(note, 500)
	}
	_, err := e.Exec(ctx, `INSERT INTO cargo_platform.personal_data_request_event (tenant_id,request_id,event_no,kind,actor_id,note,at) VALUES ($1,$2,$3,$4,$5,$6,now())`,
		tenant, id, n, kind, actor, noteArg)
	return err
}

const personalDataColumns = `request_id,kind,requester_reference,looked_for,hits,status,opened_by,opened_at,coalesce(closed_by,''),closed_at,coalesce(outcome,'')`

func (p *PersonalData) scan(row pgx.Row) (PersonalDataRequest, error) {
	var r PersonalDataRequest
	var raw []byte
	err := row.Scan(&r.RequestID, &r.Kind, &r.RequesterReference, &r.LookedFor, &raw, &r.Status, &r.OpenedBy, &r.OpenedAt, &r.ClosedBy, &r.ClosedAt, &r.Outcome)
	if err == nil {
		err = json.Unmarshal(raw, &r.Hits)
	}
	r.OpenedAt = r.OpenedAt.UTC()
	if r.ClosedAt != nil {
		t := r.ClosedAt.UTC()
		r.ClosedAt = &t
	}
	return r, err
}

func (p *PersonalData) get(ctx context.Context, tenant, id string) (PersonalDataRequest, bool, error) {
	var r PersonalDataRequest
	err := p.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		var err error
		if r, err = p.scan(e.QueryRow(ctx, `SELECT `+personalDataColumns+` FROM cargo_platform.personal_data_request WHERE tenant_id=$1 AND request_id=$2`, tenant, id)); err != nil {
			return err
		}
		rows, err := e.Query(ctx, `SELECT event_no,kind,actor_id,coalesce(note,''),at FROM cargo_platform.personal_data_request_event
            WHERE tenant_id=$1 AND request_id=$2 ORDER BY event_no`, tenant, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v PersonalDataRequestEvent
			if err = rows.Scan(&v.EventNo, &v.Kind, &v.ActorID, &v.Note, &v.At); err != nil {
				return err
			}
			v.At = v.At.UTC()
			r.Events = append(r.Events, v)
		}
		return rows.Err()
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalDataRequest{}, false, nil
	}
	return r, err == nil, err
}

func (p *PersonalData) existing(ctx context.Context, tenant, id string) (PersonalDataRequest, error) {
	r, found, err := p.get(ctx, tenant, id)
	if err == nil && !found {
		err = fmt.Errorf("%w: no such personal data request", orgapi.ErrNotFound)
	}
	return r, err
}

// Copy reads what the tenant keeps of the person at each hit, for their own request (each context logs its reads),
// and notes the copy on the request, which is then ANSWERED.
func (p *PersonalData) Copy(ctx context.Context, cmd CopyPersonalData) (PersonalDataCopy, error) {
	if err := p.allowed(ctx, cmd.TenantID, cmd.ActorID); err != nil {
		return PersonalDataCopy{}, err
	}
	r, err := p.existing(ctx, cmd.TenantID, cmd.RequestID)
	if err != nil {
		return PersonalDataCopy{}, err
	}
	if r.Status == RequestClosed {
		return PersonalDataCopy{}, fmt.Errorf("%w: the request is closed", orgapi.ErrRejected)
	}
	out := PersonalDataCopy{RequestID: r.RequestID, Items: []PersonalDataCopyItem{}}
	purpose := kernel.PurposeDataSubjectRequest
	parties := map[string]orgapi.PartyContacts{}
	orders := map[string]comapi.OrderParties{}
	for _, h := range r.Hits {
		item := PersonalDataCopyItem{Hit: h}
		switch h.Context {
		case "ORG":
			pc, ok := parties[h.Subject]
			if !ok {
				if pc, err = p.ORG.GetPartyContacts(ctx, orgapi.GetPartyContacts{TenantID: cmd.TenantID, ActorID: cmd.ActorID, PartyID: h.Subject, Purpose: purpose}); err != nil {
					item.Note = "ORG: " + err.Error()
				}
				parties[h.Subject] = pc
			}
			for _, c := range pc.Contacts {
				if c.ContactID == h.Item {
					item.Values = map[string]any{"name": c.Name, "phone": c.Phone, "mobile": c.Mobile, "email": c.Email, "purposes": c.Purposes, "status": c.Status, "version": c.Version}
				}
			}
		case "COM":
			op, ok := orders[h.Subject]
			if !ok {
				if op, err = p.COM.GetOrderParties(ctx, comapi.GetOrderParties{TenantID: cmd.TenantID, ActorID: cmd.ActorID, OrderID: h.Subject, WithContacts: true, Purpose: purpose}); err != nil {
					item.Note = "COM: " + err.Error()
				}
				orders[h.Subject] = op
			}
			for _, v := range op.Parties {
				if v.Role == h.Item && v.Contact != nil {
					c := v.Contact.Contact
					item.Values = map[string]any{"name": c.Name, "phone": c.Phone, "mobile": c.Mobile, "email": c.Email, "role": v.Role, "version": v.Version}
				}
			}
		case "SEA":
			names := map[string]any{}
			for _, version := range h.Versions {
				s, err := p.SEA.ReadVgmSignatory(ctx, seaapi.ReadVgmSignatory{TenantID: cmd.TenantID, ActorID: cmd.ActorID, VisitID: h.Subject, Version: int(version),
					Purpose: string(purpose)})
				if err != nil {
					item.Note = "SEA: " + err.Error()
					continue
				}
				names[fmt.Sprintf("version %d", version)] = s.Name
			}
			if len(names) > 0 {
				item.Values = names
			}
		}
		out.Items = append(out.Items, item)
	}
	err = p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		if r.Status == RequestOpen {
			if _, err := e.Exec(ctx, `UPDATE cargo_platform.personal_data_request SET status='ANSWERED' WHERE tenant_id=$1 AND request_id=$2 AND status='OPEN'`,
				cmd.TenantID, r.RequestID); err != nil {
				return err
			}
		}
		return p.event(ctx, e, cmd.TenantID, r.RequestID, "COPIED", cmd.ActorID, fmt.Sprintf("a copy of %d places", len(out.Items)))
	})
	return out, err
}

// Note notes what was done on a request (a correction or an erasure made with the contexts' commands).
func (p *PersonalData) Note(ctx context.Context, cmd NotePersonalDataRequest) (PersonalDataRequest, error) {
	if err := p.allowed(ctx, cmd.TenantID, cmd.ActorID); err != nil {
		return PersonalDataRequest{}, err
	}
	note := strings.TrimSpace(cmd.Note)
	if note == "" || len(note) > 500 {
		return PersonalDataRequest{}, fmt.Errorf("%w: a note of 1 to 500 characters, without personal data", orgapi.ErrRejected)
	}
	r, err := p.existing(ctx, cmd.TenantID, cmd.RequestID)
	if err != nil {
		return PersonalDataRequest{}, err
	}
	if r.Status == RequestClosed {
		return PersonalDataRequest{}, fmt.Errorf("%w: the request is closed", orgapi.ErrRejected)
	}
	if err = p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		return p.event(ctx, e, cmd.TenantID, r.RequestID, "NOTED", cmd.ActorID, note)
	}); err != nil {
		return PersonalDataRequest{}, err
	}
	return p.existing(ctx, cmd.TenantID, cmd.RequestID)
}

// Close closes a request with its outcome.
func (p *PersonalData) Close(ctx context.Context, cmd ClosePersonalDataRequest) (PersonalDataRequest, error) {
	if err := p.allowed(ctx, cmd.TenantID, cmd.ActorID); err != nil {
		return PersonalDataRequest{}, err
	}
	outcome := strings.TrimSpace(cmd.Outcome)
	if outcome == "" || len(outcome) > 500 {
		return PersonalDataRequest{}, fmt.Errorf("%w: an outcome of 1 to 500 characters, without personal data", orgapi.ErrRejected)
	}
	r, err := p.existing(ctx, cmd.TenantID, cmd.RequestID)
	switch {
	case err != nil:
		return PersonalDataRequest{}, err
	case r.Status == RequestClosed && r.Outcome == outcome:
		return r, nil
	case r.Status == RequestClosed:
		return PersonalDataRequest{}, fmt.Errorf("%w: the request is closed", orgapi.ErrRejected)
	}
	if err = p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		if _, err := e.Exec(ctx, `UPDATE cargo_platform.personal_data_request SET status='CLOSED', closed_by=$3, closed_at=now(), outcome=$4
            WHERE tenant_id=$1 AND request_id=$2 AND status<>'CLOSED'`, cmd.TenantID, r.RequestID, cmd.ActorID, outcome); err != nil {
			return err
		}
		return p.event(ctx, e, cmd.TenantID, r.RequestID, "CLOSED", cmd.ActorID, outcome)
	}); err != nil {
		return PersonalDataRequest{}, err
	}
	return p.existing(ctx, cmd.TenantID, cmd.RequestID)
}

// Get answers a request with its events.
func (p *PersonalData) Get(ctx context.Context, q GetPersonalDataRequest) (PersonalDataRequest, error) {
	if err := p.allowed(ctx, q.TenantID, q.ActorID); err != nil {
		return PersonalDataRequest{}, err
	}
	return p.existing(ctx, q.TenantID, q.RequestID)
}

// List answers the tenant's requests, oldest open first.
func (p *PersonalData) List(ctx context.Context, q ListPersonalDataRequests) ([]PersonalDataRequest, error) {
	if err := p.allowed(ctx, q.TenantID, q.ActorID); err != nil {
		return nil, err
	}
	return p.requests(ctx, q.TenantID, q.Status, q.Limit)
}

func (p *PersonalData) requests(ctx context.Context, tenant, status string, limit int) ([]PersonalDataRequest, error) {
	switch status {
	case "", RequestOpen, RequestAnswered, RequestClosed:
	default:
		return nil, fmt.Errorf("%w: status is OPEN, ANSWERED or CLOSED", orgapi.ErrRejected)
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := []PersonalDataRequest{}
	err := p.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT `+personalDataColumns+` FROM cargo_platform.personal_data_request WHERE tenant_id=$1 AND ($2='' OR status=$2)
            ORDER BY opened_at, request_id LIMIT $3`, tenant, status, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := p.scan(rows)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// Purge deletes a batch of the tenant's requests closed more than three years ago, with their events.
func (p *PersonalData) Purge(ctx context.Context, tenant string, limit int) (int, error) {
	var n int
	err := p.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `DELETE FROM cargo_platform.personal_data_request WHERE tenant_id=$1 AND request_id IN (SELECT request_id
            FROM cargo_platform.personal_data_request WHERE tenant_id=$1 AND status='CLOSED' AND closed_at < now() - interval '3 years' ORDER BY closed_at LIMIT $2)`, tenant, limit)
		n = int(tag.RowsAffected())
		return err
	})
	return n, err
}

// personalDataRoutes are the requests' routes.
type personalDataRoutes struct{ p *PersonalData }

func (r personalDataRoutes) RegisterHTTP(rt *httpapi.Routes) {
	op := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Path: path, Context: "platform", Calls: calls, Summary: summary, Action: "org:" + ActionHandlePersonalDataRequests, Named: true}
	}
	httpapi.Command(rt, orgKinds, op("/v1/personal-data-requests", "OpenPersonalDataRequest",
		"Open a person's request (ACCESS, CORRECTION, DELETION) by the name, phone or e-mail they give: where ORG, COM, SEA and DOC keep them; the values are not kept"), r.p.Open)
	httpapi.Command(rt, orgKinds, op("/v1/personal-data-requests/{request_id}/copy", "CopyPersonalData",
		"The copy of what is kept of the person, read for their own request (each read logged by its context)"), r.p.Copy)
	httpapi.Command(rt, orgKinds, op("/v1/personal-data-requests/{request_id}/notes", "NotePersonalDataRequest",
		"Note what was done on the request (a correction, an erasure), without personal data"), r.p.Note)
	httpapi.Command(rt, orgKinds, op("/v1/personal-data-requests/{request_id}/close", "ClosePersonalDataRequest",
		"Close the request with its outcome"), r.p.Close)
	q := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "GET", Path: path, Context: "platform", Calls: calls, Summary: summary, ContextChecks: true}
	}
	httpapi.Query(rt, orgKinds, q("/v1/personal-data-requests", "ListPersonalDataRequests", "The tenant's personal data requests: org:HandlePersonalDataRequests by name"), r.p.List)
	httpapi.Query(rt, orgKinds, q("/v1/personal-data-requests/{request_id}", "GetPersonalDataRequest", "A personal data request with where the person was found and what was done"), r.p.Get)
}

// WithPersonalData adds the privacy staff's to-dos (V2.172): requests open ten days or more, and the contacts of parties
// archived 36 months ago that ORG still keeps.
func (w *Workbench) WithPersonalData(p *PersonalData, org interface {
	ListLongArchivedContacts(ctx context.Context, q orgapi.ListLongArchivedContacts) ([]orgapi.ArchivedPartyContacts, error)
}) *Workbench {
	w.privacy, w.archived = p, org
	return w
}

func (w *Workbench) privacyToDos(r *reading, q ListToDos, add func(ToDo)) {
	if w.privacy == nil {
		return
	}
	p, ok := identity.PrincipalFrom(r.ctx)
	if !ok || !identity.AllowedNamed(p, "org", ActionHandlePersonalDataRequests) {
		return
	}
	now := time.Now()
	for _, status := range []string{RequestOpen, RequestAnswered} {
		rs, err := w.privacy.requests(r.ctx, q.TenantID, status, 50)
		if err != nil {
			r.failed("PLATFORM", err)
			return
		}
		for _, x := range rs {
			if now.Sub(x.OpenedAt) < 10*24*time.Hour {
				continue
			}
			add(ToDo{Module: "PLATFORM", Kind: ToDoPersonalDataRequest, Role: RolePrivacy, Subject: x.RequestID, Since: x.OpenedAt,
				Why:   fmt.Sprintf("a personal data request (%s, %s) is %s for %d days: answer it and close it", x.Kind, x.RequesterReference, x.Status, int(now.Sub(x.OpenedAt).Hours()/24)),
				Where: "GET /v1/personal-data-requests/" + x.RequestID})
		}
	}
	if w.archived == nil {
		return
	}
	parties, err := w.archived.ListLongArchivedContacts(r.ctx, orgapi.ListLongArchivedContacts{TenantID: q.TenantID, ActorID: q.ActorID, Before: now.AddDate(-3, 0, 0), Limit: 50})
	if err != nil {
		if !errors.Is(err, orgapi.ErrUnauthorized) {
			r.failed("ORG", err)
		}
		return
	}
	for _, a := range parties {
		add(ToDo{Module: "ORG", Kind: ToDoLongArchivedContacts, Role: RolePrivacy, Subject: a.PartyID, Since: a.ArchivedAt,
			Why:   fmt.Sprintf("party %s was archived on %s and ORG still keeps %d of its contacts: erase them (privacy assessment D6)", a.PartyID, a.ArchivedAt.Format(time.DateOnly), a.Contacts),
			Where: "POST /v1/parties/" + a.PartyID + "/contacts/{contact_id}/erase"})
	}
}
