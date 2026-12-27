package bootstrap

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"

	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// The carriers' inbound messages (V2.170; 验收标准_阶段9_试点前.md 五 and 五之二). A connection is a carrier and a format with
// its own key. A message comes to POST /v1/inbound/{connection_id}/messages, signed with that key; it is received once,
// its body kept as an evidence file, and each of its events converted into a context's existing command under the
// connection's own principal, which holds only those commands. An event no command takes is recorded only; one whose
// object is not found, or whose command is refused, waits as an inbound to-do for an operator, who replays it once its
// cause is put right, or dismisses it with a reason.

// Permissions.
const (
	ActionManageInboundConnections = "ManageInboundConnections" // org, by name
	ActionResolveInboundMessages   = "ResolveInboundMessages"   // evt
)

// Inbound outcomes and message states.
const (
	InboundApplied   = "APPLIED"
	InboundRecorded  = "RECORDED"
	InboundToDo      = "TO_DO"
	InboundDone      = "DONE"
	InboundDismissed = "DISMISSED"
	ToDoInbound      = "INBOUND_MESSAGE"
)

var (
	errInboundUnauthenticated = errors.New("inbound: not a message of an active connection, signed with its key within five minutes")
	errInboundConflict        = errors.New("inbound: the message id was received with another body")
	errInboundMalformed       = errors.New("inbound: the request")
	messageIDForm             = regexp.MustCompile(`^[!-~]{1,100}$`)
	connectionIDForm          = regexp.MustCompile(`^IC-[0-9a-f]{32}$`)
)

// InboundConnection is a connection as its readers see it: never its key.
type InboundConnection struct {
	ConnectionID   string
	Name           string
	Format         string
	CarrierPartyID string
	Active         bool
	Revision       int64
	CreatedBy      string
	CreatedAt      time.Time
	ChangedBy      string
	ChangedAt      time.Time
}

type inboundConnectionRow struct {
	InboundConnection
	secret        []byte
	secretCommand string
}

// InboundEvent is what became of an event of a message.
type InboundEvent struct {
	EventNo   int
	Summary   string
	Outcome   string
	Target    string `json:",omitempty"`
	Reason    string `json:",omitempty"`
	ChangedAt time.Time
}

// InboundMessage is a message received, with its events.
type InboundMessage struct {
	ConnectionID  string
	MessageID     string
	SHA256        string
	StorageID     string // the raw message, an evidence file (GET /v1/evidence-files/{storage_id})
	ReceivedAt    time.Time
	Status        string
	Attempts      int
	DismissedBy   string `json:",omitempty"`
	DismissReason string `json:",omitempty"`
	ReplayedBy    string `json:",omitempty"` // who replayed it last
	Events        []InboundEvent
}

// InboundStore is the platform's inbound tables.
type InboundStore struct{ DB *bentopg.DB }

func (s InboundStore) tx(ctx context.Context, tenant string, do func(context.Context, bentopg.Executor) error) error {
	return bento.TenantTransactor{DB: s.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := s.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return do(txCtx, e)
	})
}

// tenantOf reads a connection's tenant from its route, which has no row security.
func (s InboundStore) tenantOf(ctx context.Context, connection string) (string, bool, error) {
	var tenant string
	err := s.DB.Transactor().WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := s.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return e.QueryRow(txCtx, `SELECT tenant_id FROM cargo_platform.inbound_route WHERE connection_id=$1`, connection).Scan(&tenant)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return tenant, err == nil, err
}

const inboundConnectionColumns = `connection_id,name,format,carrier_party_id,active,revision,created_by,created_at,changed_by,changed_at,secret,secret_command`

func scanConnection(row pgx.Row) (inboundConnectionRow, error) {
	var c inboundConnectionRow
	err := row.Scan(&c.ConnectionID, &c.Name, &c.Format, &c.CarrierPartyID, &c.Active, &c.Revision, &c.CreatedBy, &c.CreatedAt, &c.ChangedBy, &c.ChangedAt,
		&c.secret, &c.secretCommand)
	c.CreatedAt, c.ChangedAt = c.CreatedAt.UTC(), c.ChangedAt.UTC()
	return c, err
}

func (s InboundStore) connection(ctx context.Context, tenant, id string) (inboundConnectionRow, bool, error) {
	var c inboundConnectionRow
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		var err error
		c, err = scanConnection(e.QueryRow(ctx, `SELECT `+inboundConnectionColumns+` FROM cargo_platform.inbound_connection WHERE tenant_id=$1 AND connection_id=$2`,
			tenant, id))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return inboundConnectionRow{}, false, nil
	}
	return c, err == nil, err
}

func (s InboundStore) connections(ctx context.Context, tenant string) ([]InboundConnection, error) {
	out := []InboundConnection{}
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT `+inboundConnectionColumns+` FROM cargo_platform.inbound_connection WHERE tenant_id=$1 ORDER BY name, connection_id`, tenant)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanConnection(rows)
			if err != nil {
				return err
			}
			out = append(out, c.InboundConnection)
		}
		return rows.Err()
	})
	return out, err
}

// createConnection writes a connection and its route; inserted is false when its id was taken meanwhile.
func (s InboundStore) createConnection(ctx context.Context, tenant string, c inboundConnectionRow) (bool, error) {
	inserted := false
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `INSERT INTO cargo_platform.inbound_connection (tenant_id,connection_id,name,format,carrier_party_id,active,secret,secret_command,
            revision,created_by,created_at,changed_by,changed_at) VALUES ($1,$2,$3,$4,$5,true,$6,$7,1,$8,now(),$8,now()) ON CONFLICT DO NOTHING`,
			tenant, c.ConnectionID, c.Name, c.Format, c.CarrierPartyID, c.secret, c.secretCommand, c.CreatedBy)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		inserted = true
		_, err = e.Exec(ctx, `INSERT INTO cargo_platform.inbound_route (connection_id,tenant_id) VALUES ($1,$2)`, c.ConnectionID, tenant)
		return err
	})
	return inserted, err
}

// changeConnection writes a connection's state or key at the revision read; changed is false when another came first.
func (s InboundStore) changeConnection(ctx context.Context, tenant string, c inboundConnectionRow, expected int64) (bool, error) {
	changed := false
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `UPDATE cargo_platform.inbound_connection SET active=$3, secret=$4, secret_command=$5, revision=revision+1, changed_by=$6, changed_at=now()
            WHERE tenant_id=$1 AND connection_id=$2 AND revision=$7`, tenant, c.ConnectionID, c.Active, c.secret, c.secretCommand, c.ChangedBy, expected)
		changed = err == nil && tag.RowsAffected() == 1
		return err
	})
	return changed, err
}

const inboundMessageColumns = `connection_id,message_id,sha256,storage_id,received_at,status,attempts,coalesce(dismissed_by,''),coalesce(dismiss_reason,''),
coalesce(replayed_by,'')`

func (s InboundStore) readMessages(ctx context.Context, e bentopg.Executor, tenant, where string, args ...any) ([]InboundMessage, error) {
	rows, err := e.Query(ctx, `SELECT `+inboundMessageColumns+` FROM cargo_platform.inbound_message WHERE tenant_id=$1 `+where, append([]any{tenant}, args...)...)
	if err != nil {
		return nil, err
	}
	var out []InboundMessage
	for rows.Next() {
		var m InboundMessage
		if err = rows.Scan(&m.ConnectionID, &m.MessageID, &m.SHA256, &m.StorageID, &m.ReceivedAt, &m.Status, &m.Attempts, &m.DismissedBy, &m.DismissReason, &m.ReplayedBy); err != nil {
			rows.Close()
			return nil, err
		}
		m.ReceivedAt = m.ReceivedAt.UTC()
		out = append(out, m)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		evs, err := e.Query(ctx, `SELECT event_no,summary,outcome,coalesce(target,''),coalesce(reason,''),changed_at FROM cargo_platform.inbound_event
            WHERE tenant_id=$1 AND connection_id=$2 AND message_id=$3 ORDER BY event_no`, tenant, out[i].ConnectionID, out[i].MessageID)
		if err != nil {
			return nil, err
		}
		out[i].Events = []InboundEvent{}
		for evs.Next() {
			var v InboundEvent
			if err = evs.Scan(&v.EventNo, &v.Summary, &v.Outcome, &v.Target, &v.Reason, &v.ChangedAt); err != nil {
				evs.Close()
				return nil, err
			}
			v.ChangedAt = v.ChangedAt.UTC()
			out[i].Events = append(out[i].Events, v)
		}
		evs.Close()
		if err = evs.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s InboundStore) message(ctx context.Context, tenant, connection, id string) (InboundMessage, bool, error) {
	var out []InboundMessage
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		var err error
		out, err = s.readMessages(ctx, e, tenant, `AND connection_id=$2 AND message_id=$3`, connection, id)
		return err
	})
	if err != nil || len(out) == 0 {
		return InboundMessage{}, false, err
	}
	return out[0], true, nil
}

// messages answers the tenant's messages, newest first: of a status and a connection when given.
func (s InboundStore) messages(ctx context.Context, tenant, status, connection string, limit int) ([]InboundMessage, error) {
	return s.messagesAfter(ctx, tenant, status, connection, InboundMessage{}, limit)
}

// messagesAfter answers those that follow last, the last message of the page before (its zero: the first page).
func (s InboundStore) messagesAfter(ctx context.Context, tenant, status, connection string, last InboundMessage, limit int) ([]InboundMessage, error) {
	var out []InboundMessage
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		var err error
		out, err = s.readMessages(ctx, e, tenant, `AND ($2='' OR status=$2) AND ($3='' OR connection_id=$3)
            AND ($5='' OR received_at<$7 OR received_at=$7 AND (connection_id,message_id)>($5,$6)) ORDER BY received_at DESC, connection_id, message_id LIMIT $4`,
			status, connection, limit, last.ConnectionID, last.MessageID, last.ReceivedAt)
		return err
	})
	if out == nil {
		out = []InboundMessage{}
	}
	return out, err
}

// insertMessage writes a message waiting, with its events waiting; inserted is false when it was received meanwhile.
func (s InboundStore) insertMessage(ctx context.Context, tenant string, m InboundMessage, summaries []string) (bool, error) {
	inserted := false
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `INSERT INTO cargo_platform.inbound_message (tenant_id,connection_id,message_id,sha256,storage_id,received_at,events,status,attempts,changed_at)
            VALUES ($1,$2,$3,$4,$5,now(),$6,'TO_DO',1,now()) ON CONFLICT DO NOTHING`, tenant, m.ConnectionID, m.MessageID, m.SHA256, m.StorageID, len(summaries))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		inserted = true
		for i, summary := range summaries {
			if _, err = e.Exec(ctx, `INSERT INTO cargo_platform.inbound_event (tenant_id,connection_id,message_id,event_no,summary,outcome,reason,changed_at)
                VALUES ($1,$2,$3,$4,$5,'TO_DO','not converted yet',now())`, tenant, m.ConnectionID, m.MessageID, i+1, cut(summary, 300)); err != nil {
				return err
			}
		}
		return nil
	})
	return inserted, err
}

// finish writes the events' outcomes and the message's state at an attempt, the message read at attempts before it.
func (s InboundStore) finish(ctx context.Context, tenant, connection, id string, before, attempt int, by string, events []InboundEvent) (bool, error) {
	status := InboundDone
	for _, v := range events {
		if v.Outcome == InboundToDo {
			status = InboundToDo
		}
	}
	done := false
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		// the message first, at the attempts read: a replay running beside this one finds it changed
		var replayer any // a replay names who ran it (the review's L6)
		if attempt > 1 {
			replayer = by
		}
		tag, err := e.Exec(ctx, `UPDATE cargo_platform.inbound_message SET attempts=$5, replayed_by=coalesce($6,replayed_by), changed_at=now()
            WHERE tenant_id=$1 AND connection_id=$2 AND message_id=$3 AND status='TO_DO' AND attempts=$4`, tenant, connection, id, before, attempt, replayer)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		for _, v := range events {
			var target, reason any
			if v.Target != "" {
				target = cut(v.Target, 200)
			}
			if v.Reason != "" {
				reason = cut(v.Reason, 1000)
			}
			if _, err = e.Exec(ctx, `UPDATE cargo_platform.inbound_event SET outcome=$5, target=$6, reason=$7, changed_at=now()
                WHERE tenant_id=$1 AND connection_id=$2 AND message_id=$3 AND event_no=$4 AND outcome='TO_DO'`,
				tenant, connection, id, v.EventNo, v.Outcome, target, reason); err != nil {
				return err
			}
		}
		if status == InboundDone {
			if _, err = e.Exec(ctx, `UPDATE cargo_platform.inbound_message SET status='DONE', changed_at=now() WHERE tenant_id=$1 AND connection_id=$2 AND message_id=$3`,
				tenant, connection, id); err != nil {
				return err
			}
		}
		done = true
		return nil
	})
	return done, err
}

func (s InboundStore) dismiss(ctx context.Context, tenant, connection, id, by, reason string) (bool, error) {
	done := false
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		tag, err := e.Exec(ctx, `UPDATE cargo_platform.inbound_message SET status='DISMISSED', dismissed_by=$4, dismiss_reason=$5, changed_at=now()
            WHERE tenant_id=$1 AND connection_id=$2 AND message_id=$3 AND status='TO_DO'`, tenant, connection, id, by, reason)
		done = err == nil && tag.RowsAffected() == 1
		return err
	})
	return done, err
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cutWithin shortens a reason in its middle alone: what it is about and what a person has to do stay whole, however long
// the carrier's own words are (V2.195's review, L2).
func cutWithin(about, words, todo string, n int) string {
	return about + cut(words, max(0, n-len(about)-len(todo))) + todo
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// The contexts the inbound messages reach, as the API composes them.
type (
	inboundSEA interface {
		FindLiveContainerVisit(ctx context.Context, q seaapi.FindLiveContainerVisit) (seaapi.ContainerVisit, error)
		GetOceanMovement(ctx context.Context, q seaapi.GetOceanMovement) (seaapi.OceanMovement, error)
		FindOceanMovementByMasterBill(ctx context.Context, q seaapi.FindOceanMovementByMasterBill) (seaapi.OceanMovement, error)
		RecordContainerEvent(ctx context.Context, cmd seaapi.RecordContainerEvent) (seaapi.Receipt, error)
		RecordOceanCarrierFact(ctx context.Context, cmd seaapi.RecordOceanCarrierFact) (seaapi.Receipt, error)
	}
	inboundAIR interface {
		FindAirMovementByMAWB(ctx context.Context, q airapi.FindAirMovementByMAWB) (airapi.AirMovement, error)
	}
	inboundPHY interface {
		ListLoadExecutions(ctx context.Context, q phyapi.ListLoadExecutions) ([]phyapi.LoadExecution, error)
		RecordCarrierLoadEvidence(ctx context.Context, cmd phyapi.RecordCarrierLoadEvidence) (phyapi.Receipt, error)
	}
	inboundEVT interface {
		RecordEvidence(ctx context.Context, cmd evtapi.RecordEvidence) (evtapi.Receipt, error)
	}
)

// Inbound receives the carriers' messages and runs their to-dos.
type Inbound struct {
	Store  InboundStore
	Files  *EvidenceFiles
	SEA    inboundSEA
	AIR    inboundAIR
	PHY    inboundPHY
	EVT    inboundEVT
	BOOK   inboundBOOK      // V2.174: the carriers' booking replies; nil: they wait
	Ports  refapi.Locations // V2.200: the ports by the codes carriers use; nil: a code is compared as it is written
	Now    func() time.Time
	Logger *slog.Logger

	limits inboundLimits // per connection, charged once its signature holds (五之三 L5, 五之四 1); floods are the entrance's (五之五)
}

// inboundLimited is a message over its connection's rate.
type inboundLimited struct{ wait time.Duration }

func (e inboundLimited) Error() string { return "inbound: the connection's rate" }

func (in *Inbound) now() time.Time {
	if in.Now != nil {
		return in.Now().UTC()
	}
	return time.Now().UTC()
}

// InboundReceipt is the answer to a message received or replayed.
type InboundReceipt struct {
	ConnectionID string
	MessageID    string
	Status       string
	Duplicate    bool `json:",omitempty"`
	Events       []InboundEvent
}

func receiptOf(m InboundMessage, duplicate bool) InboundReceipt {
	return InboundReceipt{ConnectionID: m.ConnectionID, MessageID: m.MessageID, Status: m.Status, Duplicate: duplicate, Events: m.Events}
}

// Signature is a message's signature: HMAC-SHA256 with the connection's key of "<timestamp>\n<message id>\n<body>", in
// hexadecimal after "sha256=". A header holds no line break, so the parts cannot be read another way (五之三 L8).
func Signature(key []byte, timestamp, messageID string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(timestamp + "\n" + messageID + "\n"))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Receive checks a message's signature and takes it once: its body kept, its events converted. The error is
// errInboundUnauthenticated (the cause beside it, for the log), errInboundConflict or errInboundMalformed.
func (in *Inbound) Receive(ctx context.Context, connection, messageID, timestamp, signature string, body []byte) (InboundReceipt, string, error) {
	if !connectionIDForm.MatchString(connection) {
		return InboundReceipt{}, "the connection id's form", errInboundUnauthenticated
	}
	if !messageIDForm.MatchString(messageID) {
		return InboundReceipt{}, "", fmt.Errorf("%w: X-Cargo-Message-Id is 1 to 100 printable characters", errInboundMalformed)
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return InboundReceipt{}, "", fmt.Errorf("%w: X-Cargo-Timestamp is the Unix time in seconds", errInboundMalformed)
	}
	tenant, found, err := in.Store.tenantOf(ctx, connection)
	if err != nil {
		return InboundReceipt{}, "", err
	}
	if !found {
		return InboundReceipt{}, "no such connection", errInboundUnauthenticated
	}
	c, found, err := in.Store.connection(ctx, tenant, connection)
	switch {
	case err != nil:
		return InboundReceipt{}, "", err
	case !found:
		return InboundReceipt{}, "no such connection", errInboundUnauthenticated
	case !c.Active:
		return InboundReceipt{}, "the connection is stopped", errInboundUnauthenticated
	case !hmac.Equal([]byte(Signature(c.secret, timestamp, messageID, body)), []byte(signature)):
		return InboundReceipt{}, "the signature", errInboundUnauthenticated
	}
	if d := in.now().Sub(time.Unix(ts, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return InboundReceipt{}, "the timestamp is more than five minutes off", errInboundUnauthenticated
	}
	// the connection's rate is charged only now that the message is its own (五之四 1)
	if wait := in.limits.take(connection, in.now(), 20, 100, 0); wait > 0 {
		return InboundReceipt{}, "", inboundLimited{wait}
	}
	sum := sha256.Sum256(body)
	sha := hex.EncodeToString(sum[:])
	if m, found, err := in.Store.message(ctx, tenant, connection, messageID); err != nil || found {
		switch {
		case err != nil:
			return InboundReceipt{}, "", err
		case m.SHA256 != sha:
			return InboundReceipt{}, "", errInboundConflict
		}
		return receiptOf(m, true), "", nil
	}
	if in.Files == nil || in.Files.Store == nil {
		return InboundReceipt{}, "", ErrEvidenceNotConfigured
	}
	module := map[string]string{FormatDCSA: "SEA", FormatAirStatus: "AIR", FormatDCSABooking: "BOOK"}[c.Format]
	if !json.Valid(body) {
		module = "" // the body is no JSON: it is not kept as a file, the message waits with why
	}
	storage := "not-stored:" + sha[:16]
	if module != "" {
		x, err := in.Files.Upload(ctx, tenant, "inbound:"+connection, module, evidence.MediaJSON, body)
		if err != nil {
			return InboundReceipt{}, "", err
		}
		storage = x.StorageID
	}
	items, perr := parseInbound(c.Format, body)
	if perr != nil {
		items = []inboundItem{{Summary: "the message", Invalid: fmt.Sprintf("not a %s message: %v", c.Format, perr)}}
	}
	summaries := make([]string, len(items))
	for i, it := range items {
		summaries[i] = it.Summary
	}
	m := InboundMessage{ConnectionID: connection, MessageID: messageID, SHA256: sha, StorageID: storage}
	inserted, err := in.Store.insertMessage(ctx, tenant, m, summaries)
	if err != nil {
		return InboundReceipt{}, "", err
	}
	if inserted {
		// on its own time: a carrier that hangs up does not leave the message half converted (the review's L4)
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		events := in.convert(work, tenant, c, messageID, sha, storage, in.now(), 1, items, nil)
		cancel()
		// the outcomes on a time of their own: a slow conversion does not leave them unwritten (五之四 2)
		closing, closed := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		done, err := in.Store.finish(closing, tenant, connection, messageID, 1, 1, "inbound:"+connection, events)
		closed()
		if err == nil && !done {
			err = errors.New("the message changed while it was converted")
		}
		if err != nil {
			if in.Logger != nil {
				in.Logger.ErrorContext(ctx, "inbound: a message's outcomes were not written; it waits for a replay", "connection_id", connection,
					"message_id", messageID, "error", err)
			}
			return InboundReceipt{}, "", err
		}
	}
	m, _, err = in.Store.message(ctx, tenant, connection, messageID)
	if err == nil && m.SHA256 != sha {
		err = errInboundConflict
	}
	return receiptOf(m, !inserted), "", err
}

// inboundPermissions are what the connection's principal holds: the commands it converts events into, and the reads
// that find their objects.
var inboundPermissions = []string{"sea:Read", "sea:" + seaapi.ActionRecordContainerEvent, "sea:" + seaapi.ActionRecordOceanCarrierFact,
	"air:Read", "phy:Read", "phy:" + phyapi.ActionRecordCarrierLoadEvidence, "evt:Read", "evt:" + evtapi.ActionRecordEvidence,
	"book:Read", "book:" + bookapi.ActionRecordCarrierAcknowledgement, "book:" + bookapi.ActionRecordCarrierConfirmation, // V2.174
	"book:" + bookapi.ActionRecordCarrierRejection, "book:" + bookapi.ActionRecordCarrierDecline}

// convert converts the items still waiting (all of them when waiting is nil) at an attempt.
func (in *Inbound) convert(ctx context.Context, tenant string, c inboundConnectionRow, messageID, sha, storage string, received time.Time, attempt int,
	items []inboundItem, waiting map[int]bool) []InboundEvent {
	actor := "inbound:" + c.ConnectionID
	ctx = identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: actor, Permissions: inboundPermissions, ExpiresAt: in.now().Add(time.Hour)})
	var out []InboundEvent
	for i, it := range items {
		no := i + 1
		if waiting != nil && !waiting[no] {
			continue
		}
		v := InboundEvent{EventNo: no}
		switch {
		case it.Invalid != "":
			v.Outcome, v.Reason = InboundToDo, it.Invalid
		case it.Do == "":
			v.Outcome, v.Reason = InboundRecorded, it.Recorded
		default:
			v.Outcome, v.Target, v.Reason = in.apply(ctx, tenant, c, actor, messageID, sha, storage, received, attempt, no, it)
		}
		v.Target, v.Reason = clean(v.Target), clean(v.Reason)
		out = append(out, v)
	}
	return out
}

// port is the code Cargo's movements have for a port as a carrier writes it: CNSHA is the airport now and, for a line, the
// port of Shanghai, CNSHG (V2.200; compared as written, a laden box gated in at CNSHA was recorded only, and nobody
// told). A code that serves no port answers itself. The error says that the data does not know the code, or cannot be read
// (unread).
func (in *Inbound) port(ctx context.Context, code string) (statedPort, error) {
	if in.Ports == nil {
		return statedPort{Code: code, Port: true}, nil
	}
	l, err := in.Ports.ResolveLocation(ctx, refapi.ResolveLocation{Scheme: refapi.SchemeUNLOCODE, Code: code, Mode: refapi.ModeSea})
	switch {
	case err == nil:
		return statedPort{Code: l.UNLocode, Port: true}, nil
	case errors.Is(err, refapi.ErrNotForMode):
		// every place serves the road mode: read for its functions, the second a rail terminal, the third a road one, the
		// sixth an inland clearance depot
		at, err := in.Ports.ResolveLocation(ctx, refapi.ResolveLocation{Scheme: refapi.SchemeUNLOCODE, Code: code, Mode: refapi.ModeRoad})
		if err != nil {
			return statedPort{}, err
		}
		f := at.Functions
		return statedPort{Code: code, Inland: len(f) != 8 || f[1] == '2' || f[2] == '3' || f[5] == '6'}, nil
	}
	return statedPort{}, err
}

// statedPort is what the location data has for a code a carrier writes for a port.
type statedPort struct {
	Code   string // as Cargo's movements have it
	Port   bool   // it serves a port
	Inland bool   // it serves none, and may be an inland terminal's or depot's
}

// unread says that the location data does not answer, for want of a current edition or of its database, rather than that it
// does not know the code or that the code has not a code's form: the message is replayed, not looked into.
func unread(err error) bool {
	return !errors.Is(err, refapi.ErrUnknownLocation) && !errors.Is(err, refapi.ErrInvalidQuery) || strings.Contains(err.Error(), "no current edition")
}

// elsewhere says why an event that is not at the movement's port waits for a person; "" when it is of another place, and
// recorded only. A line may write a port under a code the location data has no alias for (Shanghai as CNSGH, Tianjin as its
// airport's CNTSN): recorded only, the loading or the departure would be lost and nobody told (V2.200's review, H1). So a
// vessel's call at a code that serves no port waits, and any event at another port of the same country, unless the
// movement's own voyage calls there. A gate at an inland place is an inland depot's; one at an airport is not.
func elsewhere(it inboundItem, port statedPort, at string, m seaapi.OceanMovement) string {
	settle := ": if it is the same port, record it by hand on the movement; then dismiss the message"
	if it.Do == itemVisitEvent {
		settle = ": if it is the same port, record it by hand on the container; then dismiss the message"
	}
	switch {
	case !port.Port && (it.Do == itemCarrierFact || !port.Inland):
		return fmt.Sprintf("an event at %s, which is no port in the location data, and the movement's port of %s is %s%s", it.Location, it.Port, at, settle)
	case !port.Port || len(at) < 2 || !strings.HasPrefix(port.Code, at[:2]):
		return ""
	case slices.ContainsFunc(m.Legs, func(l seaapi.VoyageLeg) bool {
		return l.Current && (l.From.Code == port.Code || l.To.Code == port.Code)
	}):
		return ""
	}
	return fmt.Sprintf("an event at %s, another port in the country of the movement's port of %s %s%s", it.Location, it.Port, at, settle)
}

// apply runs an item's command on an object of the connection's carrier (五之三 1): it answers the outcome, the object
// it reached, and why when it did not.
func (in *Inbound) apply(ctx context.Context, tenant string, c inboundConnectionRow, actor, messageID, sha, storage string, received time.Time,
	attempt, no int, it inboundItem) (outcome, target, reason string) {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d\x00%d", c.ConnectionID, messageID, no, attempt))
	command := "inbound-" + hex.EncodeToString(sum[:20])
	reference := fmt.Sprintf("%s#%d", messageID, no)
	now := in.now()
	waits := func(format string, a ...any) (string, string, string) {
		return InboundToDo, "", fmt.Sprintf(format, a...)
	}
	refused := func(module string, err error) (string, string, string) {
		return waits("%s refused it: %v", module, err)
	}
	switch it.Do {
	case itemBookingReply: // V2.174: the message, kept as BOOK's evidence, is the answer's
		return in.applyBookingReply(ctx, tenant, c.CarrierPartyID, actor, command,
			bookapi.Evidence{SHA256: sha, StorageID: storage, MediaType: evidence.MediaJSON, CapturedAt: received}, it.Booking, now)
	case itemVisitEvent, itemCarrierFact:
		var movement seaapi.OceanMovement
		var visit seaapi.ContainerVisit
		var err error
		if it.Container != "" {
			if visit, err = in.SEA.FindLiveContainerVisit(ctx, seaapi.FindLiveContainerVisit{TenantID: tenant, ContainerNumber: it.Container}); err != nil {
				if errors.Is(err, seaapi.ErrNotFound) {
					return waits("SEA has no live visit of container %s", it.Container)
				}
				return refused("SEA", err)
			}
			movement, err = in.SEA.GetOceanMovement(ctx, seaapi.GetOceanMovement{TenantID: tenant, MovementID: visit.MovementID})
		} else {
			movement, err = in.SEA.FindOceanMovementByMasterBill(ctx, seaapi.FindOceanMovementByMasterBill{TenantID: tenant, IssuerPartyID: c.CarrierPartyID, Number: it.Bill})
			if errors.Is(err, seaapi.ErrNotFound) {
				return waits("SEA has no movement under master bill %s of carrier %s", it.Bill, c.CarrierPartyID)
			}
		}
		switch {
		case err != nil:
			return refused("SEA", err)
		case movement.CarrierPartyID != c.CarrierPartyID:
			return waits("movement %s is carrier %s's, not this connection's carrier %s", movement.MovementID, movement.CarrierPartyID, c.CarrierPartyID)
		}
		if it.Port != "" {
			port, err := in.port(ctx, it.Location)
			switch {
			case err != nil && unread(err):
				return waits("the port %s is not looked up, the location data does not answer (%v): replay the message once it does", it.Location, err)
			case err != nil:
				return waits("the port %s: %v", it.Location, err)
			}
			at := movement.Origin.Code
			if it.Port == portDischarge {
				at = movement.Destination.Code
			}
			if port.Code != at {
				if why := elsewhere(it, port, at, movement); why != "" {
					return waits("%s", why)
				}
				return InboundRecorded, "", fmt.Sprintf("an event at %s, not at the movement's port of %s %s: recorded only", it.Location, it.Port, at)
			}
			it.Location = port.Code
		}
		if it.Do == itemVisitEvent {
			if _, err := in.SEA.RecordContainerEvent(ctx, seaapi.RecordContainerEvent{CommandID: command, TenantID: tenant, ActorID: actor, VisitID: visit.VisitID,
				ExpectedRevision: visit.Revision, Kind: it.Kind, Location: kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: it.Location},
				HappenedAt: it.HappenedAt, Source: actor, Reference: reference, OccurredAt: now}); err != nil {
				return refused("SEA", err)
			}
			return InboundApplied, "SEA container visit " + visit.VisitID, ""
		}
		vessel := it.Vessel
		if vessel == "" { // named by its IMO number alone, as the standard allows (V2.200)
			leg := slices.IndexFunc(movement.Legs, func(l seaapi.VoyageLeg) bool { return l.VesselIMO != "" && l.VesselIMO == it.IMO })
			if leg < 0 {
				return waits("the event names the vessel by its IMO number %s alone, and no leg of movement %s has that number", it.IMO, movement.MovementID)
			}
			vessel = movement.Legs[leg].Vessel
		}
		if _, err = in.SEA.RecordOceanCarrierFact(ctx, seaapi.RecordOceanCarrierFact{CommandID: command, TenantID: tenant, ActorID: actor, MovementID: movement.MovementID,
			ExpectedRevision: movement.Revision, Kind: it.Kind, ContainerNumber: it.Container, BillNumber: it.Bill, Vessel: vessel, Voyage: it.Voyage,
			Source: actor, Reference: reference, SHA256: sha, HappenedAt: it.HappenedAt, OccurredAt: now}); err != nil {
			return refused("SEA", err)
		}
		return InboundApplied, "SEA ocean movement " + movement.MovementID, ""
	case itemAirEvidence, itemEVTEvidence:
		m, err := in.AIR.FindAirMovementByMAWB(ctx, airapi.FindAirMovementByMAWB{TenantID: tenant, MAWB: it.AWB})
		switch {
		case errors.Is(err, airapi.ErrNotFound):
			return waits("AIR has no movement under MAWB %s", it.AWB)
		case err != nil:
			return refused("AIR", err)
		case m.AirlinePartyID != c.CarrierPartyID:
			return waits("MAWB %s's movement is airline %s's, not this connection's carrier %s", it.AWB, m.AirlinePartyID, c.CarrierPartyID)
		}
		if it.Do == itemEVTEvidence {
			if in.EVT == nil {
				return waits("EVT is not composed here")
			}
			if _, err = in.EVT.RecordEvidence(ctx, evtapi.RecordEvidence{CommandID: command, TenantID: tenant, ActorID: actor, EvidenceID: command,
				SubjectKind: evtapi.SubjectConsolidation, SubjectID: m.ConsolidationID, Code: it.Kind, EventAt: it.HappenedAt,
				Document: evtapi.Document{Source: actor, Reference: reference, SHA256: sha}, Transport: it.Flight, Location: it.Location, OccurredAt: now}); err != nil {
				return refused("EVT", err)
			}
			return InboundApplied, "EVT consolidation " + m.ConsolidationID, ""
		}
		xs, err := in.PHY.ListLoadExecutions(ctx, phyapi.ListLoadExecutions{TenantID: tenant, ConsolidationID: m.ConsolidationID})
		if err != nil {
			return refused("PHY", err)
		}
		var closed []phyapi.LoadExecution
		for _, x := range xs {
			if x.Mode == phyapi.ModeAir && x.State == phyapi.ExecutionClosed {
				closed = append(closed, x)
			}
		}
		if len(closed) != 1 {
			return waits("consolidation %s has %d closed air executions in PHY: the carrier's status is recorded by hand on the right one", m.ConsolidationID, len(closed))
		}
		x := closed[0]
		var weight kernel.Quantity
		if it.WeightKg > 0 {
			weight = kernel.Quantity{Unit: "KGM", Amount: it.WeightKg}
		}
		if _, err = in.PHY.RecordCarrierLoadEvidence(ctx, phyapi.RecordCarrierLoadEvidence{CommandID: command, TenantID: tenant, ActorID: actor, ExecutionID: x.ExecutionID,
			ExpectedRevision: x.Revision, Fact: it.Kind, Pieces: it.Pieces, GrossWeight: weight, Transport: it.Flight,
			Evidence: phyapi.Evidence{Source: actor, Reference: reference, SHA256: sha, OccurredAt: it.HappenedAt}, OccurredAt: now}); err != nil {
			return refused("PHY", err)
		}
		return InboundApplied, "PHY load execution " + x.ExecutionID, ""
	}
	return waits("nothing converts it")
}

// Replay converts again the events of a waiting message that still wait, from its kept body, at its next attempt.
func (in *Inbound) Replay(ctx context.Context, cmd ReplayInboundMessage) (InboundReceipt, error) {
	if err := allowedInbound(ctx, cmd.TenantID, cmd.ActorID, "evt", ActionResolveInboundMessages, false); err != nil {
		return InboundReceipt{}, err
	}
	m, found, err := in.Store.message(ctx, cmd.TenantID, cmd.ConnectionID, cmd.MessageID)
	switch {
	case err != nil:
		return InboundReceipt{}, err
	case !found:
		return InboundReceipt{}, fmt.Errorf("%w: no such inbound message", evtapi.ErrNotFound)
	case m.Status != InboundToDo:
		return receiptOf(m, true), nil // done or dismissed already: nothing to replay
	}
	c, _, err := in.Store.connection(ctx, cmd.TenantID, cmd.ConnectionID)
	if err != nil {
		return InboundReceipt{}, err
	}
	var items []inboundItem
	if x, found, err := in.Files.Find(ctx, cmd.TenantID, m.StorageID); err != nil || !found {
		if err != nil {
			return InboundReceipt{}, err
		}
		items = []inboundItem{{Summary: "the message", Invalid: "the message's body was not kept: it is not JSON"}}
	} else {
		body, err := in.Files.Read(ctx, cmd.TenantID, x)
		if err != nil {
			return InboundReceipt{}, err
		}
		var perr error
		if items, perr = parseInbound(c.Format, body); perr != nil {
			items = []inboundItem{{Summary: "the message", Invalid: fmt.Sprintf("not a %s message: %v", c.Format, perr)}}
		}
	}
	waiting := map[int]bool{}
	for _, v := range m.Events {
		if v.Outcome == InboundToDo {
			waiting[v.EventNo] = true
		}
	}
	if len(items) != len(m.Events) {
		return InboundReceipt{}, fmt.Errorf("%w: the message reads as %d events now, %d when received", evtapi.ErrRejected, len(items), len(m.Events))
	}
	events := in.convert(ctx, cmd.TenantID, c, m.MessageID, m.SHA256, m.StorageID, m.ReceivedAt, m.Attempts+1, items, waiting)
	done, err := in.Store.finish(ctx, cmd.TenantID, cmd.ConnectionID, cmd.MessageID, m.Attempts, m.Attempts+1, cmd.ActorID, events)
	if err != nil {
		return InboundReceipt{}, err
	}
	if !done {
		return InboundReceipt{}, fmt.Errorf("%w: the message changed meanwhile; read it again", evtapi.ErrConflict)
	}
	m, _, err = in.Store.message(ctx, cmd.TenantID, cmd.ConnectionID, cmd.MessageID)
	return receiptOf(m, false), err
}

// Dismiss closes a waiting message with a reason: its events stay as they are.
func (in *Inbound) Dismiss(ctx context.Context, cmd DismissInboundMessage) (InboundReceipt, error) {
	if err := allowedInbound(ctx, cmd.TenantID, cmd.ActorID, "evt", ActionResolveInboundMessages, false); err != nil {
		return InboundReceipt{}, err
	}
	reason := strings.TrimSpace(cmd.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 500 {
		return InboundReceipt{}, fmt.Errorf("%w: a reason of 1 to 500 characters", evtapi.ErrRejected)
	}
	m, found, err := in.Store.message(ctx, cmd.TenantID, cmd.ConnectionID, cmd.MessageID)
	switch {
	case err != nil:
		return InboundReceipt{}, err
	case !found:
		return InboundReceipt{}, fmt.Errorf("%w: no such inbound message", evtapi.ErrNotFound)
	case m.Status == InboundDismissed && m.DismissedBy == cmd.ActorID && m.DismissReason == reason:
		return receiptOf(m, true), nil
	case m.Status != InboundToDo:
		return InboundReceipt{}, fmt.Errorf("%w: the message is %s", evtapi.ErrRejected, m.Status)
	}
	if done, err := in.Store.dismiss(ctx, cmd.TenantID, cmd.ConnectionID, cmd.MessageID, cmd.ActorID, reason); err != nil || !done {
		if err == nil {
			err = fmt.Errorf("%w: the message changed meanwhile; read it again", evtapi.ErrConflict)
		}
		return InboundReceipt{}, err
	}
	m, _, err = in.Store.message(ctx, cmd.TenantID, cmd.ConnectionID, cmd.MessageID)
	return receiptOf(m, false), err
}

// allowedInbound checks the principal on ctx: the tenant and actor of the request, holding the permission (by name when
// asked).
func allowedInbound(ctx context.Context, tenant, actor, module, action string, named bool) error {
	unauthorized := map[string]error{"org": orgapi.ErrUnauthorized, "evt": evtapi.ErrUnauthorized}[module]
	p, ok := identity.PrincipalFrom(ctx)
	if !ok || p.TenantID != tenant || p.ActorID != actor {
		return fmt.Errorf("%w: a verified principal of the tenant", unauthorized)
	}
	if named && !identity.AllowedNamed(p, module, action) || !named && !identity.Allowed(p, module, action) {
		return fmt.Errorf("%w: %s:%s", unauthorized, module, action)
	}
	return nil
}

// The connections' commands and queries.
type (
	CreateInboundConnection struct {
		CommandID      string
		TenantID       string
		ActorID        string
		Name           string
		Format         string
		CarrierPartyID string
		OccurredAt     time.Time
	}
	// ChangeInboundConnection stops or starts a connection, or replaces its key.
	ChangeInboundConnection struct {
		CommandID        string
		TenantID         string
		ActorID          string
		ConnectionID     string
		ExpectedRevision int64
		OccurredAt       time.Time
	}
	// InboundConnectionKey is a connection with its key, shown when it is made and when its key is replaced, never
	// otherwise: base64 of 32 bytes.
	InboundConnectionKey struct {
		InboundConnection
		Key string `json:",omitempty"`
	}
	ListInboundConnections struct{ TenantID, ActorID string }
	ListInboundMessages    struct {
		TenantID     string
		ActorID      string
		Status       string // DONE, TO_DO or DISMISSED; empty for all
		ConnectionID string
		After        string // the next of the page before: empty for the first
		Limit        int    // 1 to 200; 0 is 50
	}
	// InboundMessages is a page of the messages; Next, when more follow, is the After of the next page.
	InboundMessages struct {
		Items []InboundMessage
		Next  string `json:",omitempty"`
	}
	GetInboundMessage    struct{ TenantID, ActorID, ConnectionID, MessageID string }
	ReplayInboundMessage struct {
		CommandID    string
		TenantID     string
		ActorID      string
		ConnectionID string
		MessageID    string
		OccurredAt   time.Time
	}
	DismissInboundMessage struct {
		CommandID    string
		TenantID     string
		ActorID      string
		ConnectionID string
		MessageID    string
		Reason       string
		OccurredAt   time.Time
	}
)

// CreateConnection opens a connection; the same command again answers it with its key.
func (in *Inbound) CreateConnection(ctx context.Context, cmd CreateInboundConnection) (InboundConnectionKey, error) {
	if err := allowedInbound(ctx, cmd.TenantID, cmd.ActorID, "org", ActionManageInboundConnections, true); err != nil {
		return InboundConnectionKey{}, err
	}
	name, carrier := strings.TrimSpace(cmd.Name), strings.TrimSpace(cmd.CarrierPartyID)
	switch {
	case cmd.CommandID == "" || len(cmd.CommandID) > 200:
		return InboundConnectionKey{}, fmt.Errorf("%w: an Idempotency-Key", orgapi.ErrRejected)
	case name == "" || utf8.RuneCountInString(name) > 100 || carrier == "" || len(carrier) > 128:
		return InboundConnectionKey{}, fmt.Errorf("%w: a name of 1 to 100 characters and the carrier's party id", orgapi.ErrRejected)
	case cmd.Format != FormatDCSA && cmd.Format != FormatAirStatus && cmd.Format != FormatDCSABooking:
		return InboundConnectionKey{}, fmt.Errorf("%w: the format is %s, %s or %s", orgapi.ErrRejected, FormatDCSA, FormatAirStatus, FormatDCSABooking)
	}
	sum := sha256.Sum256([]byte(cmd.TenantID + "\x00" + cmd.CommandID))
	id := "IC-" + hex.EncodeToString(sum[:16])
	answer := func() (InboundConnectionKey, error) {
		c, found, err := in.Store.connection(ctx, cmd.TenantID, id)
		switch {
		case err != nil:
			return InboundConnectionKey{}, err
		case !found:
			return InboundConnectionKey{}, fmt.Errorf("%w: the connection was not written", orgapi.ErrConflict)
		case c.Name != name || c.Format != cmd.Format || c.CarrierPartyID != carrier || c.CreatedBy != cmd.ActorID:
			return InboundConnectionKey{}, fmt.Errorf("%w: the Idempotency-Key opened another connection", orgapi.ErrIdempotencyConflict)
		}
		return InboundConnectionKey{InboundConnection: c.InboundConnection}, nil
	}
	if _, found, err := in.Store.connection(ctx, cmd.TenantID, id); err != nil || found {
		if err != nil {
			return InboundConnectionKey{}, err
		}
		return answer()
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return InboundConnectionKey{}, err
	}
	inserted, err := in.Store.createConnection(ctx, cmd.TenantID, inboundConnectionRow{InboundConnection: InboundConnection{ConnectionID: id, Name: name,
		Format: cmd.Format, CarrierPartyID: carrier, CreatedBy: cmd.ActorID}, secret: secret, secretCommand: cmd.CommandID})
	if err != nil {
		return InboundConnectionKey{}, err
	}
	out, err := answer()
	if err == nil && inserted { // the key is shown to the call that made it, once (五之三 6)
		out.Key = base64.StdEncoding.EncodeToString(secret)
	}
	return out, err
}

// changeConnection stops or starts a connection (active), or replaces its key (rotate).
func (in *Inbound) changeConnection(ctx context.Context, cmd ChangeInboundConnection, active *bool, rotate bool) (InboundConnectionKey, error) {
	if err := allowedInbound(ctx, cmd.TenantID, cmd.ActorID, "org", ActionManageInboundConnections, true); err != nil {
		return InboundConnectionKey{}, err
	}
	if cmd.CommandID == "" || len(cmd.CommandID) > 200 {
		return InboundConnectionKey{}, fmt.Errorf("%w: an Idempotency-Key", orgapi.ErrRejected)
	}
	c, found, err := in.Store.connection(ctx, cmd.TenantID, cmd.ConnectionID)
	switch {
	case err != nil:
		return InboundConnectionKey{}, err
	case !found:
		return InboundConnectionKey{}, fmt.Errorf("%w: no such connection", orgapi.ErrNotFound)
	case rotate && c.secretCommand == cmd.CommandID: // the same rotation again: done, its key not shown again (五之三 6)
		return InboundConnectionKey{InboundConnection: c.InboundConnection}, nil
	case active != nil && c.Active == *active:
		return InboundConnectionKey{InboundConnection: c.InboundConnection}, nil
	case c.Revision != cmd.ExpectedRevision:
		return InboundConnectionKey{}, fmt.Errorf("%w: the connection is at revision %d", orgapi.ErrConflict, c.Revision)
	}
	next := c
	next.ChangedBy = cmd.ActorID
	if active != nil {
		next.Active = *active
	}
	if rotate {
		next.secret = make([]byte, 32)
		if _, err = rand.Read(next.secret); err != nil {
			return InboundConnectionKey{}, err
		}
		next.secretCommand = cmd.CommandID
	}
	changed, err := in.Store.changeConnection(ctx, cmd.TenantID, next, c.Revision)
	if err != nil {
		return InboundConnectionKey{}, err
	}
	if !changed {
		return InboundConnectionKey{}, fmt.Errorf("%w: the connection changed meanwhile", orgapi.ErrConflict)
	}
	c, _, err = in.Store.connection(ctx, cmd.TenantID, cmd.ConnectionID)
	out := InboundConnectionKey{InboundConnection: c.InboundConnection}
	if rotate { // the key this call made, not one another call made since (五之四 2)
		out.Key = base64.StdEncoding.EncodeToString(next.secret)
	}
	return out, err
}

func (in *Inbound) StopConnection(ctx context.Context, cmd ChangeInboundConnection) (InboundConnectionKey, error) {
	off := false
	return in.changeConnection(ctx, cmd, &off, false)
}

func (in *Inbound) StartConnection(ctx context.Context, cmd ChangeInboundConnection) (InboundConnectionKey, error) {
	on := true
	return in.changeConnection(ctx, cmd, &on, false)
}

func (in *Inbound) RotateKey(ctx context.Context, cmd ChangeInboundConnection) (InboundConnectionKey, error) {
	return in.changeConnection(ctx, cmd, nil, true)
}

// ListConnections answers the tenant's connections, without their keys, to whoever reads ORG.
func (in *Inbound) ListConnections(ctx context.Context, q ListInboundConnections) ([]InboundConnection, error) {
	if err := allowedInbound(ctx, q.TenantID, q.ActorID, "org", identity.ActionRead, false); err != nil {
		return nil, err
	}
	return in.Store.connections(ctx, q.TenantID)
}

// ListMessages answers the tenant's messages to whoever reads EVT, newest first.
func (in *Inbound) ListMessages(ctx context.Context, q ListInboundMessages) (InboundMessages, error) {
	if err := allowedInbound(ctx, q.TenantID, q.ActorID, "evt", identity.ActionRead, false); err != nil {
		return InboundMessages{}, err
	}
	switch q.Status {
	case "", InboundDone, InboundToDo, InboundDismissed:
	default:
		return InboundMessages{}, fmt.Errorf("%w: status is DONE, TO_DO or DISMISSED", evtapi.ErrRejected)
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Limit < 1 || q.Limit > 200 {
		return InboundMessages{}, fmt.Errorf("%w: limit is 1 to 200", evtapi.ErrRejected)
	}
	var last InboundMessage // the message After names, a connection's id and the carrier's own number, which may hold a slash
	if q.After != "" {
		connection, message, _ := strings.Cut(q.After, "/")
		m, found, err := in.Store.message(ctx, q.TenantID, connection, message)
		if err != nil {
			return InboundMessages{}, err
		}
		if !found {
			return InboundMessages{}, fmt.Errorf("%w: after is the next of the page before", evtapi.ErrRejected)
		}
		last = m
	}
	ms, err := in.Store.messagesAfter(ctx, q.TenantID, q.Status, q.ConnectionID, last, q.Limit+1)
	if err != nil || len(ms) <= q.Limit {
		return InboundMessages{Items: ms}, err
	}
	ms = ms[:q.Limit]
	return InboundMessages{Items: ms, Next: ms[q.Limit-1].ConnectionID + "/" + ms[q.Limit-1].MessageID}, nil
}

// GetMessage answers a message to whoever reads EVT.
func (in *Inbound) GetMessage(ctx context.Context, q GetInboundMessage) (InboundMessage, error) {
	if err := allowedInbound(ctx, q.TenantID, q.ActorID, "evt", identity.ActionRead, false); err != nil {
		return InboundMessage{}, err
	}
	m, found, err := in.Store.message(ctx, q.TenantID, q.ConnectionID, q.MessageID)
	if err == nil && !found {
		err = fmt.Errorf("%w: no such inbound message", evtapi.ErrNotFound)
	}
	return m, err
}

// ServeHTTP is the receiving end, POST /v1/inbound/{connection_id}/messages: no bearer token, the signature instead.
func (in *Inbound) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	connection := r.PathValue("connection_id")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		httpapi.WriteProblem(w, r, http.StatusRequestEntityTooLarge, "TOO_LARGE", "a message is 1 MiB at most")
		return
	}
	out, cause, err := in.Receive(r.Context(), connection, r.Header.Get("X-Cargo-Message-Id"), r.Header.Get("X-Cargo-Timestamp"),
		r.Header.Get("X-Cargo-Signature"), body)
	var over inboundLimited
	switch {
	case errors.As(err, &over):
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(over.wait.Seconds()))))
		httpapi.WriteProblem(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many messages on this connection: try again after Retry-After seconds")
	case errors.Is(err, errInboundUnauthenticated):
		if in.Logger != nil { // V2.167's authentication log: a fixed category, the cause, never the key or the body
			in.Logger.WarnContext(r.Context(), "authentication failed", "category", "INBOUND_SIGNATURE", "cause", cause, "connection_id", cut(connection, 64),
				"path", r.URL.Path, "remote", r.RemoteAddr, "correlation_id", httpapi.CorrelationID(r.Context()))
		}
		httpapi.WriteProblem(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "not a message of an active connection, signed with its key within five minutes")
	case errors.Is(err, errInboundMalformed):
		httpapi.WriteProblem(w, r, http.StatusBadRequest, "MALFORMED_REQUEST", err.Error())
	case errors.Is(err, errInboundConflict):
		httpapi.WriteProblem(w, r, http.StatusConflict, "IDEMPOTENCY_CONFLICT", "the message id was received with another body")
	case errors.Is(err, ErrEvidenceNotConfigured):
		httpapi.WriteProblem(w, r, http.StatusServiceUnavailable, "EVIDENCE_STORE_NOT_CONFIGURED", "the evidence store is not configured")
	case err != nil:
		if in.Logger != nil {
			in.Logger.ErrorContext(r.Context(), "inbound: a message was not taken", "connection_id", connection, "error", err,
				"correlation_id", httpapi.CorrelationID(r.Context()))
		}
		httpapi.WriteProblem(w, r, http.StatusInternalServerError, "INTERNAL", "the message was not taken; send it again")
	default: // the carrier is told the outcomes only, never what they reached or why (五之三 2), in the API's own field names
		answer := InboundAnswer{ConnectionID: out.ConnectionID, MessageID: out.MessageID, Status: out.Status, Duplicate: out.Duplicate, Events: []InboundOutcome{}}
		for _, v := range out.Events {
			answer.Events = append(answer.Events, InboundOutcome{EventNo: v.EventNo, Outcome: v.Outcome})
		}
		raw, err := httpapi.Encode(answer)
		if err != nil {
			httpapi.WriteProblem(w, r, http.StatusInternalServerError, "INTERNAL", "")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(append(raw, '\n'))
	}
}

// InboundAnswer is what the receiving end tells the carrier: each event's outcome, nothing of the objects it reached.
type InboundAnswer struct {
	ConnectionID string
	MessageID    string
	Status       string
	Duplicate    bool `json:",omitempty"`
	Events       []InboundOutcome
}

// InboundOutcome is an event's outcome, as the carrier is told it.
type InboundOutcome struct {
	EventNo int
	Outcome string
}

// inboundLimits are token buckets by key, refilled at rate a second up to burst; past max keys (0: no cap), the new ones
// share one bucket.
type inboundLimits struct {
	mu      sync.Mutex
	buckets map[string]*bucketState
	swept   time.Time
}

type bucketState struct {
	tokens float64
	at     time.Time
}

// bucket answers the key's bucket refilled to now, under l.mu.
func (l *inboundLimits) bucket(key string, now time.Time, rate, burst float64, max int) *bucketState {
	if l.buckets == nil {
		l.buckets = map[string]*bucketState{}
	}
	if now.Sub(l.swept) > time.Minute { // the buckets refilled whole are dropped
		l.swept = now
		for k, b := range l.buckets {
			if now.Sub(b.at).Seconds()*rate+b.tokens >= burst {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[key]
	if !ok {
		if max > 0 && len(l.buckets) >= max {
			key = "\x00overflow"
			if b, ok = l.buckets[key]; ok {
				goto refill
			}
		}
		b = &bucketState{tokens: burst, at: now}
		l.buckets[key] = b
	}
refill:
	b.tokens = math.Min(burst, b.tokens+now.Sub(b.at).Seconds()*rate)
	b.at = now
	return b
}

// take takes a token, answering how long until one is there when none is.
func (l *inboundLimits) take(key string, now time.Time, rate, burst float64, max int) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.bucket(key, now, rate, burst, max)
	if b.tokens >= 1 {
		b.tokens--
		return 0
	}
	return time.Duration((1 - b.tokens) / rate * float64(time.Second))
}

// inboundRoutes are the connections' and the inbound messages' routes (the receiving end is the transport's own).
type inboundRoutes struct{ in *Inbound }

func (p inboundRoutes) RegisterHTTP(r *httpapi.Routes) {
	conn := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Path: path, Context: "platform", Calls: calls, Summary: summary, Action: "org:" + ActionManageInboundConnections, Named: true}
	}
	httpapi.Command(r, orgKinds, conn("/v1/inbound-connections", "CreateInboundConnection",
		"Open a carrier's inbound connection (DCSA_TNT, AIR_STATUS or DCSA_BOOKING): its id and key, shown this once; org:ManageInboundConnections by name"), p.in.CreateConnection)
	httpapi.Command(r, orgKinds, conn("/v1/inbound-connections/{connection_id}/stop", "StopInboundConnection",
		"Stop a connection: its messages are refused"), p.in.StopConnection)
	httpapi.Command(r, orgKinds, conn("/v1/inbound-connections/{connection_id}/start", "StartInboundConnection",
		"Start a stopped connection again"), p.in.StartConnection)
	httpapi.Command(r, orgKinds, conn("/v1/inbound-connections/{connection_id}/rotate-key", "RotateInboundConnectionKey",
		"Replace a connection's key: the old one is refused at once; the new one is shown this once"), p.in.RotateKey)
	httpapi.Query(r, orgKinds, httpapi.Op{Method: "GET", Path: "/v1/inbound-connections", Context: "platform", Calls: "ListInboundConnections",
		Summary: "The tenant's inbound connections, never their keys: org:Read", ContextChecks: true}, p.in.ListConnections)
	msg := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Path: path, Context: "platform", Calls: calls, Summary: summary, Action: "evt:" + ActionResolveInboundMessages}
	}
	httpapi.Query(r, evtKinds, httpapi.Op{Method: "GET", Path: "/v1/inbound-messages", Context: "platform", Calls: "ListInboundMessages",
		Summary: "The carriers' messages received, newest first, each event's outcome, by pages: evt:Read", ContextChecks: true}, p.in.ListMessages)
	httpapi.Query(r, evtKinds, httpapi.Op{Method: "GET", Path: "/v1/inbound-messages/{connection_id}/{message_id}", Context: "platform",
		Calls: "GetInboundMessage", Summary: "A message received and each event's outcome: evt:Read", ContextChecks: true}, p.in.GetMessage)
	httpapi.Command(r, evtKinds, msg("/v1/inbound-messages/{connection_id}/{message_id}/replay", "ReplayInboundMessage",
		"Convert again the events of a message that still wait, once their cause is put right"), p.in.Replay)
	httpapi.Command(r, evtKinds, msg("/v1/inbound-messages/{connection_id}/{message_id}/dismiss", "DismissInboundMessage",
		"Close a waiting message with a reason"), p.in.Dismiss)
}

// WorkbenchInbound is the inbound messages, as the to-do list reads them.
type WorkbenchInbound interface {
	messages(ctx context.Context, tenant, status, connection string, limit int) ([]InboundMessage, error)
}

// WithInbound adds the inbound messages waiting to the to-do list (V2.170).
func (w *Workbench) WithInbound(s WorkbenchInbound) *Workbench {
	w.inbound = s
	return w
}

func (w *Workbench) inboundToDos(r *reading, q ListToDos, add func(ToDo)) {
	if w.inbound == nil || !r.allowed("EVT", identity.ActionRead) {
		return
	}
	const limit = 50
	ms, err := w.inbound.messages(r.ctx, q.TenantID, InboundToDo, "", limit)
	if err != nil {
		r.failed("PLATFORM", err)
		return
	}
	r.limit("inbound messages", len(ms), limit)
	for _, m := range ms {
		why := ""
		for _, v := range m.Events {
			if v.Outcome == InboundToDo {
				why = fmt.Sprintf("event %d (%s): %s", v.EventNo, v.Summary, v.Reason)
				break
			}
		}
		add(ToDo{Module: "PLATFORM", Kind: ToDoInbound, Role: RoleOps, Subject: m.ConnectionID + "/" + m.MessageID, Since: m.ReceivedAt,
			Why:   "a carrier's message waits: " + why + "; replay it once the cause is put right, or dismiss it with a reason",
			Where: "GET /v1/inbound-messages/" + m.ConnectionID + "/" + url.PathEscape(m.MessageID)})
	}
}
