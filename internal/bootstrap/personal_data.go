package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
	ToCheck            []int    `json:",omitempty"` // the hits matched on a name alone or a phone alone: check it is the person before the copy
	Incomplete         []string `json:",omitempty"` // the contexts that had more places than they list: narrow the search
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
		Hits       []int // the hits the privacy staff confirmed as the person, by number (五之一 修正一); only these are read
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
		Hit      kernel.PersonalDataHit
		Versions []kernel.PersonalDataItem `json:",omitempty"` // the values of each version found, as the context reads them; none for a dispatch
		Note     string                    `json:",omitempty"` // when a value could not be read, why
	}
)

// The contexts a request asks.
type (
	personalORG interface {
		FindPersonalData(ctx context.Context, q orgapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
		ReadPersonalData(ctx context.Context, q orgapi.ReadPersonalData) ([]kernel.PersonalDataItem, error)
	}
	personalCOM interface {
		FindPersonalData(ctx context.Context, q comapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
		ReadPersonalData(ctx context.Context, q comapi.ReadPersonalData) ([]kernel.PersonalDataItem, error)
	}
	personalSEA interface {
		FindPersonalData(ctx context.Context, q seaapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
		ReadVgmSignatory(ctx context.Context, q seaapi.ReadVgmSignatory) (seaapi.VgmSignatory, error)
	}
	personalDOC interface {
		FindPersonalData(ctx context.Context, q docapi.FindPersonalData) ([]kernel.PersonalDataHit, error)
	}
	personalPeopleStore interface {
		FindPersonalData(ctx context.Context, tenant string, v kernel.PersonalDataValues) ([]kernel.PersonalDataHit, error)
		ReadPersonalData(ctx context.Context, tenant, id string) ([]kernel.PersonalDataItem, error)
	}
)

// PersonalData handles personal data requests.
type PersonalData struct {
	DB  *bentopg.DB
	ORG personalORG
	COM personalCOM
	SEA personalSEA
	DOC personalDOC
	// People are those who signed in, by their names (V2.199)
	People personalPeopleStore
}

// The refusals a person meets on a request, by their codes (V2.196).
var (
	errRequestClosed   = errors.New("privacy: PRIVACY_REQUEST_CLOSED: the request is closed")
	errRequestValues   = errors.New("privacy: PRIVACY_REQUEST_VALUES: a name, a phone of seven digits or more, or an e-mail")
	errRequestText     = errors.New("privacy: PRIVACY_REQUEST_TEXT: a reference of 1 to 100 characters, a note or an outcome of 1 to 500, without personal data")
	errRequestUnchosen = errors.New("privacy: PRIVACY_REQUEST_UNCHOSEN: the hits confirmed as the person, by number, each once (check the hits to_check first)")
)

// textWithin reports whether a trimmed text has 1 to n characters, as the database counts them: not bytes, which made
// a Chinese note a third as long (V2.196).
func textWithin(s string, n int) bool { return s != "" && utf8.RuneCountInString(s) <= n }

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
// dispatches of the contacts found, and the people who signed in (V2.199). The same command again answers the request it opened.
func (p *PersonalData) Open(ctx context.Context, cmd OpenPersonalDataRequest) (PersonalDataRequest, error) {
	if err := p.allowed(ctx, cmd.TenantID, cmd.ActorID); err != nil {
		return PersonalDataRequest{}, err
	}
	ref := strings.TrimSpace(cmd.RequesterReference)
	switch {
	case commandGiven(cmd.CommandID) != nil:
		return PersonalDataRequest{}, commandGiven(cmd.CommandID)
	case cmd.Kind != RequestAccess && cmd.Kind != RequestCorrection && cmd.Kind != RequestDeletion:
		return PersonalDataRequest{}, fmt.Errorf("%w: the kind is ACCESS, CORRECTION or DELETION", orgapi.ErrRejected)
	case !textWithin(ref, 100):
		return PersonalDataRequest{}, fmt.Errorf("%w: %w: the requester's reference is a ticket, not the person's details", orgapi.ErrRejected, errRequestText)
	}
	values := kernel.NewPersonalDataValues(nonEmpty(cmd.Name), nonEmpty(cmd.Phone), nonEmpty(cmd.Email))
	if values.Empty() {
		return PersonalDataRequest{}, fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestValues)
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
		if err == nil {
			err = p.same(ctx, r, cmd, ref, lookedFor, values)
		}
		return r, err
	}
	hits, incomplete, err := p.find(ctx, cmd.TenantID, cmd.ActorID, values)
	if err != nil {
		return PersonalDataRequest{}, err
	}
	raw, err := json.Marshal(hits)
	if err != nil {
		return PersonalDataRequest{}, err
	}
	note := fmt.Sprintf("%d places found", len(hits))
	if len(incomplete) > 0 {
		note += fmt.Sprintf("; %s listed only their first %d: narrow the search and open another request", strings.Join(incomplete, ", "), kernel.PersonalDataLimit)
	}
	inserted := false
	err = p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `INSERT INTO cargo_platform.personal_data_request (tenant_id,request_id,kind,requester_reference,looked_for,hits,incomplete,status,opened_by,opened_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,'OPEN',$8,now()) ON CONFLICT DO NOTHING`, cmd.TenantID, id, cmd.Kind, ref, lookedFor, raw, incomplete, cmd.ActorID)
		if inserted = err == nil && tag.RowsAffected() == 1; !inserted {
			return err
		}
		return p.event(ctx, e, cmd.TenantID, id, "OPENED", cmd.ActorID, note, "")
	})
	if err != nil {
		return PersonalDataRequest{}, err
	}
	r, _, err := p.get(ctx, cmd.TenantID, id)
	if err == nil && !inserted {
		err = p.same(ctx, r, cmd, ref, lookedFor, values) // a concurrent open of the same key won the insert
	}
	return r, err
}

// same checks that a command opening a request already opened by its key asks the same (the review's L5): the kind,
// the reference, the actor, the fields given and, since the values are not kept, ORG's and COM's places found again
// (their searches log nothing; SEA's is not run again, it logs each signature found).
func (p *PersonalData) same(ctx context.Context, r PersonalDataRequest, cmd OpenPersonalDataRequest, ref string, lookedFor []string, values kernel.PersonalDataValues) error {
	conflict := fmt.Errorf("%w: the Idempotency-Key opened another request", orgapi.ErrIdempotencyConflict)
	if r.Kind != cmd.Kind || r.RequesterReference != ref || r.OpenedBy != cmd.ActorID || strings.Join(r.LookedFor, ",") != strings.Join(lookedFor, ",") {
		return conflict
	}
	org, err := p.ORG.FindPersonalData(ctx, orgapi.FindPersonalData{TenantID: cmd.TenantID, ActorID: cmd.ActorID, Values: values})
	if err != nil {
		return err
	}
	com, err := p.COM.FindPersonalData(ctx, comapi.FindPersonalData{TenantID: cmd.TenantID, ActorID: cmd.ActorID, Values: values})
	if err != nil {
		return err
	}
	org, _ = kernel.CutHits(org)
	com, _ = kernel.CutHits(com)
	place := func(h kernel.PersonalDataHit) string { return fmt.Sprint(h.Context, h.Subject, h.Item, h.Versions) }
	var was, now []string
	for _, h := range r.Hits {
		if h.Context == "ORG" || h.Context == "COM" {
			was = append(was, place(h))
		}
	}
	for _, h := range append(org, com...) {
		now = append(now, place(h))
	}
	if strings.Join(was, "|") != strings.Join(now, "|") {
		return conflict
	}
	return nil
}

func nonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{s}
}

// find asks each context, under the caller's principal (each context checks its own permission), then DOC for the
// dispatches that named the contacts found (修正一: by the keys the hits carry, an ORG contact's even when only the
// order keeps it). Each context's list is cut at kernel.PersonalDataLimit; the contexts cut are answered. The hits are
// numbered for the copy.
func (p *PersonalData) find(ctx context.Context, tenant, actor string, v kernel.PersonalDataValues) ([]kernel.PersonalDataHit, []string, error) {
	hits, incomplete := []kernel.PersonalDataHit{}, []string{}
	add := func(context string, h []kernel.PersonalDataHit, err error) error {
		if err != nil {
			return err
		}
		h, cut := kernel.CutHits(h)
		if cut {
			incomplete = append(incomplete, context)
		}
		hits = append(hits, h...)
		return nil
	}
	org, err := p.ORG.FindPersonalData(ctx, orgapi.FindPersonalData{TenantID: tenant, ActorID: actor, Values: v})
	if err = add("ORG", org, err); err != nil {
		return nil, nil, err
	}
	com, err := p.COM.FindPersonalData(ctx, comapi.FindPersonalData{TenantID: tenant, ActorID: actor, Values: v})
	if err = add("COM", com, err); err != nil {
		return nil, nil, err
	}
	sea, err := p.SEA.FindPersonalData(ctx, seaapi.FindPersonalData{TenantID: tenant, ActorID: actor, Values: v})
	if err = add("SEA", sea, err); err != nil {
		return nil, nil, err
	}
	var keys []string
	for _, h := range hits {
		for _, k := range h.Keys {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	if len(keys) > 0 {
		doc, err := p.DOC.FindPersonalData(ctx, docapi.FindPersonalData{TenantID: tenant, ActorID: actor, ContactKeys: keys})
		if err = add("DOC", doc, err); err != nil {
			return nil, nil, err
		}
	}
	if p.People != nil { // V2.199: the tenant's own people, by the name their account gave
		people, err := p.People.FindPersonalData(ctx, tenant, v)
		if err = add(personalPeople, people, err); err != nil {
			return nil, nil, err
		}
	}
	for i := range hits {
		hits[i].No = i + 1
	}
	return hits, incomplete, nil
}

// recorded reports whether a command's event is on the request already: the same command again adds nothing (the review of
// V2.196, M1: the UI resends a command whose answer was lost), and the same key for something else is refused.
func (p *PersonalData) recorded(ctx context.Context, e bentopg.Executor, tenant, id, command, kind, actor, note string) (bool, error) {
	var was struct{ kind, actor, note string }
	err := e.QueryRow(ctx, `SELECT kind,actor_id,coalesce(note,'') FROM cargo_platform.personal_data_request_event WHERE tenant_id=$1 AND request_id=$2 AND command_id=$3`,
		tenant, id, command).Scan(&was.kind, &was.actor, &was.note)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	case was.kind != kind || was.actor != actor || was.note != note:
		return false, fmt.Errorf("%w: the command noted something else on this request", orgapi.ErrIdempotencyConflict)
	}
	return true, nil
}

// event adds what was done to the request's record; command is the command it is recorded once for, empty for the opening
// and the closing, which happen once by themselves.
func (p *PersonalData) event(ctx context.Context, e bentopg.Executor, tenant, id, kind, actor, note, command string) error {
	var n int
	if err := e.QueryRow(ctx, `SELECT coalesce(max(event_no),0)+1 FROM cargo_platform.personal_data_request_event WHERE tenant_id=$1 AND request_id=$2`,
		tenant, id).Scan(&n); err != nil {
		return err
	}
	_, err := e.Exec(ctx, `INSERT INTO cargo_platform.personal_data_request_event (tenant_id,request_id,event_no,kind,actor_id,note,command_id,at)
        VALUES ($1,$2,$3,$4,$5,nullif($6,''),nullif($7,''),now())`, tenant, id, n, kind, actor, note, command)
	return err
}

// hitRanges says which hits a copy has, in 400 characters at most: "1-140, 152"; past them, how many follow (the review of
// V2.196, L6: a long list was cut without a word).
func hitRanges(hits []int) string {
	ns := slices.Sorted(slices.Values(hits))
	out, said := "", 0
	for i := 0; i < len(ns); {
		j := i
		for j+1 < len(ns) && ns[j+1] == ns[j]+1 {
			j++
		}
		part := strconv.Itoa(ns[i])
		if j > i {
			part += "-" + strconv.Itoa(ns[j])
		}
		if out != "" {
			part = ", " + part
		}
		if len(out)+len(part) > 400 {
			return fmt.Sprintf("%s and %d more", out, len(ns)-said)
		}
		out, said, i = out+part, said+j-i+1, j+1
	}
	return out
}

const personalDataColumns = `request_id,kind,requester_reference,looked_for,hits,incomplete,status,opened_by,opened_at,coalesce(closed_by,''),closed_at,coalesce(outcome,'')`

func (p *PersonalData) scan(row pgx.Row) (PersonalDataRequest, error) {
	var r PersonalDataRequest
	var raw []byte
	err := row.Scan(&r.RequestID, &r.Kind, &r.RequesterReference, &r.LookedFor, &raw, &r.Incomplete, &r.Status, &r.OpenedBy, &r.OpenedAt, &r.ClosedBy, &r.ClosedAt, &r.Outcome)
	if err == nil {
		err = json.Unmarshal(raw, &r.Hits)
	}
	for _, h := range r.Hits {
		if h.ToCheck() {
			r.ToCheck = append(r.ToCheck, h.No)
		}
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

// lock locks a request for a change and answers its status (the review's L1: two notes, a note and a close, two closes).
func (p *PersonalData) lock(ctx context.Context, e bentopg.Executor, tenant, id string) (string, error) {
	var status string
	err := e.QueryRow(ctx, `SELECT status FROM cargo_platform.personal_data_request WHERE tenant_id=$1 AND request_id=$2 FOR UPDATE`, tenant, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("%w: no such personal data request", orgapi.ErrNotFound)
	}
	return status, err
}

// Copy reads what the tenant keeps of the person at the hits the privacy staff confirmed, exactly the versions each hit
// found, through each context's read for the person's own request, which logs it (五之一 修正一); a dispatch answers no
// values, only that it named the contact. The copy is noted on the request, which is then ANSWERED.
func (p *PersonalData) Copy(ctx context.Context, cmd CopyPersonalData) (PersonalDataCopy, error) {
	if err := p.allowed(ctx, cmd.TenantID, cmd.ActorID); err != nil {
		return PersonalDataCopy{}, err
	}
	r, err := p.existing(ctx, cmd.TenantID, cmd.RequestID)
	if err != nil {
		return PersonalDataCopy{}, err
	}
	if r.Status == RequestClosed {
		return PersonalDataCopy{}, fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestClosed)
	}
	if err = commandGiven(cmd.CommandID); err != nil {
		return PersonalDataCopy{}, err
	}
	if len(cmd.Hits) == 0 {
		return PersonalDataCopy{}, fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestUnchosen)
	}
	var chosen []kernel.PersonalDataHit
	for _, n := range cmd.Hits {
		i := slices.IndexFunc(r.Hits, func(h kernel.PersonalDataHit) bool { return h.No == n })
		if i < 0 || slices.ContainsFunc(chosen, func(h kernel.PersonalDataHit) bool { return h.No == n }) {
			return PersonalDataCopy{}, fmt.Errorf("%w: %w: %d is not one of the request's, or is named twice", orgapi.ErrRejected, errRequestUnchosen, n)
		}
		chosen = append(chosen, r.Hits[i])
	}
	out := PersonalDataCopy{RequestID: r.RequestID, Items: []PersonalDataCopyItem{}}
	for _, h := range chosen {
		item := PersonalDataCopyItem{Hit: h}
		var got []kernel.PersonalDataItem
		var err error
		switch h.Context {
		case "ORG":
			got, err = p.ORG.ReadPersonalData(ctx, orgapi.ReadPersonalData{TenantID: cmd.TenantID, ActorID: cmd.ActorID, PartyID: h.Subject, ContactKey: h.Item, Versions: h.Versions})
		case "COM":
			got, err = p.COM.ReadPersonalData(ctx, comapi.ReadPersonalData{TenantID: cmd.TenantID, ActorID: cmd.ActorID, OrderID: h.Subject, Role: h.Item, Versions: h.Versions})
		case "SEA":
			for _, version := range h.Versions {
				s, err := p.SEA.ReadVgmSignatory(ctx, seaapi.ReadVgmSignatory{TenantID: cmd.TenantID, ActorID: cmd.ActorID, VisitID: h.Subject, Version: int(version),
					Purpose: string(kernel.PurposeDataSubjectRequest)})
				if err != nil {
					item.Note = "SEA: " + err.Error()
					continue
				}
				got = append(got, kernel.PersonalDataItem{Version: version, Values: map[string]any{"name": s.Name}})
			}
		case personalPeople:
			if p.People != nil {
				got, err = p.People.ReadPersonalData(ctx, cmd.TenantID, h.Subject)
			}
		case "DOC":
			item.Note = "the dispatch sent the contact found to its recipients; DOC keeps the contact's key, not its values"
		}
		if err != nil {
			item.Note = h.Context + ": " + err.Error()
		} else if len(got) == 0 && item.Note == "" {
			item.Note = "nothing is kept now at this place: erased since the request was opened"
		}
		item.Versions = got
		out.Items = append(out.Items, item)
	}
	err = p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		status, err := p.lock(ctx, e, cmd.TenantID, r.RequestID)
		switch {
		case err != nil:
			return err
		case status == RequestClosed:
			return fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestClosed)
		case status == RequestOpen:
			if _, err := e.Exec(ctx, `UPDATE cargo_platform.personal_data_request SET status='ANSWERED' WHERE tenant_id=$1 AND request_id=$2 AND status='OPEN'`,
				cmd.TenantID, r.RequestID); err != nil {
				return err
			}
		}
		note := "a copy of hits " + hitRanges(cmd.Hits)
		if again, err := p.recorded(ctx, e, cmd.TenantID, r.RequestID, cmd.CommandID, "COPIED", cmd.ActorID, note); again || err != nil {
			return err // the same copy sent again: read again, which each context logged, and noted once
		}
		return p.event(ctx, e, cmd.TenantID, r.RequestID, "COPIED", cmd.ActorID, note, cmd.CommandID)
	})
	return out, err
}

func commandGiven(id string) error {
	if id == "" || len(id) > 200 {
		return fmt.Errorf("%w: an Idempotency-Key", orgapi.ErrRejected)
	}
	return nil
}

// Note notes what was done on a request (a correction or an erasure made with the contexts' commands): once for a command,
// which answers the request as it is when it comes again, closed meanwhile or not.
func (p *PersonalData) Note(ctx context.Context, cmd NotePersonalDataRequest) (PersonalDataRequest, error) {
	if err := p.allowed(ctx, cmd.TenantID, cmd.ActorID); err != nil {
		return PersonalDataRequest{}, err
	}
	if err := commandGiven(cmd.CommandID); err != nil {
		return PersonalDataRequest{}, err
	}
	note := strings.TrimSpace(cmd.Note)
	if !textWithin(note, 500) {
		return PersonalDataRequest{}, fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestText)
	}
	if err := p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		status, err := p.lock(ctx, e, cmd.TenantID, cmd.RequestID)
		if err != nil {
			return err
		}
		if again, err := p.recorded(ctx, e, cmd.TenantID, cmd.RequestID, cmd.CommandID, "NOTED", cmd.ActorID, note); again || err != nil {
			return err
		}
		if status == RequestClosed {
			return fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestClosed)
		}
		return p.event(ctx, e, cmd.TenantID, cmd.RequestID, "NOTED", cmd.ActorID, note, cmd.CommandID)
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
	if !textWithin(outcome, 500) {
		return PersonalDataRequest{}, fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestText)
	}
	already := false
	if err := p.tx(ctx, cmd.TenantID, func(ctx context.Context, e bentopg.Executor) error {
		status, err := p.lock(ctx, e, cmd.TenantID, cmd.RequestID)
		if err != nil {
			return err
		}
		if status == RequestClosed {
			var was, by string
			if err = e.QueryRow(ctx, `SELECT outcome, closed_by FROM cargo_platform.personal_data_request WHERE tenant_id=$1 AND request_id=$2`, cmd.TenantID, cmd.RequestID).
				Scan(&was, &by); err != nil {
				return err
			}
			if already = was == outcome && by == cmd.ActorID; already {
				return nil // the same close again
			}
			return fmt.Errorf("%w: %w", orgapi.ErrRejected, errRequestClosed)
		}
		tag, err := e.Exec(ctx, `UPDATE cargo_platform.personal_data_request SET status='CLOSED', closed_by=$3, closed_at=now(), outcome=$4
            WHERE tenant_id=$1 AND request_id=$2 AND status<>'CLOSED'`, cmd.TenantID, cmd.RequestID, cmd.ActorID, outcome)
		if err == nil && tag.RowsAffected() != 1 {
			err = fmt.Errorf("%w: the request changed meanwhile", orgapi.ErrConflict)
		}
		if err != nil {
			return err
		}
		return p.event(ctx, e, cmd.TenantID, cmd.RequestID, "CLOSED", cmd.ActorID, outcome, "")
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

// List answers the tenant's requests, those not closed first, the longest open first; then the closed, the latest closed
// first (V2.196: closed ones no longer crowd out the open).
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
            ORDER BY (status='CLOSED'), CASE WHEN status<>'CLOSED' THEN opened_at END, closed_at DESC, request_id LIMIT $3`, tenant, status, limit)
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
		r.limit("personal data requests "+status, len(rs), 50)
		for _, x := range rs {
			if now.Sub(x.OpenedAt) < 10*24*time.Hour {
				continue
			}
			add(ToDo{Module: "PLATFORM", Kind: ToDoPersonalDataRequest, Role: RolePrivacy, Subject: x.RequestID, Since: x.OpenedAt,
				Why: fmt.Sprintf("a personal data request (%s, %s) is %s for %d days: answer it and close it%s", x.Kind, x.RequesterReference, x.Status,
					int(now.Sub(x.OpenedAt).Hours()/24), map[bool]string{true: "; " + strings.Join(x.Incomplete, ", ") + " listed only part of the places: narrow the search and open another request"}[len(x.Incomplete) > 0]),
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
	r.limit("long archived parties", len(parties), 50)
	for _, a := range parties {
		add(ToDo{Module: "ORG", Kind: ToDoLongArchivedContacts, Role: RolePrivacy, Subject: a.PartyID, Since: a.ArchivedAt,
			Why:   fmt.Sprintf("party %s was archived on %s and ORG still keeps %d of its contacts: erase them (privacy assessment D6)", a.PartyID, a.ArchivedAt.Format(time.DateOnly), a.Contacts),
			Where: "POST /v1/parties/" + a.PartyID + "/contacts/{contact_id}/erase"})
	}
}
