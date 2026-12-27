//go:build integration

package bootstrap

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// inboundRig is an Inbound on the test database with an evidence directory, and a connection of it.
type inboundRig struct {
	t      *testing.T
	in     *Inbound
	tenant string
	admin  context.Context
	ops    context.Context
	id     string
	key    []byte
}

func newInboundRig(t *testing.T, p *Platform, tenant, format, carrier string) *inboundRig {
	t.Helper()
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ports, err := p.Locations()
	if err != nil {
		t.Fatal(err)
	}
	r := &inboundRig{t: t, tenant: tenant, in: &Inbound{Store: InboundStore{DB: db}, Files: &EvidenceFiles{DB: db, Store: evidence.Dir{Root: dir}}, Ports: ports}}
	r.admin = identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "ada", Permissions: []string{"org:*", "org:ManageInboundConnections"}})
	r.ops = identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "otto", Permissions: []string{"evt:*"}})
	k, err := r.in.CreateConnection(r.admin, CreateInboundConnection{CommandID: "conn-1", TenantID: tenant, ActorID: "ada", Name: "the line's T&T",
		Format: format, CarrierPartyID: carrier})
	if err != nil {
		t.Fatal(err)
	}
	r.id = k.ConnectionID
	if r.key, err = base64.StdEncoding.DecodeString(k.Key); err != nil || len(r.key) != 32 || k.Revision != 1 || !k.Active {
		t.Fatalf("the connection: %+v %v", k, err)
	}
	return r
}

func (r *inboundRig) send(id, body string) (InboundReceipt, error) {
	r.t.Helper()
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	out, _, err := r.in.Receive(context.Background(), r.id, id, ts, Signature(r.key, ts, id, []byte(body)), []byte(body))
	return out, err
}

func outcomes(rc InboundReceipt) string {
	var s []string
	for _, v := range rc.Events {
		s = append(s, v.Outcome)
	}
	return rc.Status + ":" + strings.Join(s, ",")
}

// 验收标准_阶段9 五 (V2.170), the sea: a carrier's DCSA events taken on SEA's container visit and movement by the
// connection's own principal, the raw message an evidence file, a duplicate answered as received, another body under
// its id refused; a container SEA does not know waits, is replayed, then dismissed; the signature, the time and the
// connection's state checked; its key replaced.
func TestTheCarriersDCSAEventsWithEveryContext(t *testing.T) {
	d := newReworkDay(t, "inbound-sea-")
	d.stuffedWithTheFirstSeal()
	r := newInboundRig(t, d.platform, d.tenant, FormatDCSA, "line-1")
	r.in.SEA = d.sea
	at := func(h int) string { return d.hours(h).Format(time.RFC3339) }
	call := `"transportCall":{"UNLocationCode":"CNSHG","carrierExportVoyageNumber":"0123W","vessel":{"vesselName":"EVER GIVEN"}}`
	body := fmt.Sprintf(`[
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":%q,"equipmentEventTypeCode":"GTIN","equipmentReference":"CSQU3054383","emptyIndicatorCode":"LADEN","eventLocation":{"UNLocationCode":"CNSHA"}},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":%q,"equipmentEventTypeCode":"LOAD","equipmentReference":"CSQU3054383",%s},
	 {"eventType":"TRANSPORT","eventClassifierCode":"ACT","eventDateTime":%q,"transportEventTypeCode":"DEPA",%s,"documentReferences":[{"documentReferenceType":"TRD","documentReferenceValue":"LINU2611000457"}]},
	 {"eventType":"TRANSPORT","eventClassifierCode":"EST","eventDateTime":%q,"transportEventTypeCode":"ARRI",%s},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":%q,"equipmentEventTypeCode":"GTIN","equipmentReference":"MSKU9070323","emptyIndicatorCode":"LADEN","eventLocation":{"UNLocationCode":"CNSHG"}}]`,
		at(20), at(21), call, at(22), call, at(40), call, at(20))
	rc, err := r.send("M-1", body)
	if err != nil || outcomes(rc) != "TO_DO:APPLIED,APPLIED,APPLIED,RECORDED,TO_DO" || rc.Events[4].Reason != "SEA has no live visit of container MSKU9070323" ||
		rc.Events[0].Target != "SEA container visit CV-1" || rc.Events[2].Target != "SEA ocean movement OM-1" {
		t.Fatalf("the message: %+v %v", rc, err)
	}
	actor := "inbound:" + r.id
	// the line writes CNSHA, its code of the port of Shanghai (V2.200): the event is at the movement's port, CNSHG
	if ev := d.cv().Events[0]; ev.Kind != seaapi.EventGateIn || ev.Location.Code != "CNSHG" || ev.Source != actor || ev.Reference != "M-1#1" || ev.RecordedBy != actor || !ev.HappenedAt.Equal(d.hours(20).Truncate(time.Second)) {
		t.Fatalf("SEA's gate-in: %+v", ev)
	}
	facts := d.movement().CarrierFacts
	if len(facts) != 2 || facts[0].Kind != seaapi.CarrierLoaded || facts[0].ContainerNumber != "CSQU3054383" || facts[0].Vessel != "EVER GIVEN" ||
		facts[1].Kind != seaapi.CarrierDeparted || facts[1].BillNumber != "LINU2611000457" || facts[1].Reference != "M-1#3" || facts[1].SHA256 == "" {
		t.Fatalf("SEA's carrier facts: %+v", facts)
	}
	m, err := r.in.GetMessage(r.ops, GetInboundMessage{TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "M-1"})
	if err != nil || m.Status != InboundToDo || m.Attempts != 1 || m.SHA256 != facts[1].SHA256 {
		t.Fatalf("the message read: %+v %v", m, err)
	}
	x, found, err := r.in.Files.Find(context.Background(), d.tenant, m.StorageID)
	if err != nil || !found || x.Module != "SEA" || x.MediaType != evidence.MediaJSON || x.SHA256 != m.SHA256 {
		t.Fatalf("the raw message kept: %+v %v %v", x, found, err)
	}

	// received once: the same body answers as received; another body under the id is refused
	if again, err := r.send("M-1", body); err != nil || !again.Duplicate || outcomes(again) != outcomes(rc) {
		t.Fatalf("the same message again: %+v %v", again, err)
	}
	if _, err = r.send("M-1", body+" "); !errors.Is(err, errInboundConflict) {
		t.Fatalf("another body under the id: %v", err)
	}
	if len(d.movement().CarrierFacts) != 2 {
		t.Fatal("a duplicate applied again")
	}

	// the signature, the time, an unknown or stopped connection
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	old := strconv.FormatInt(time.Now().Add(-6*time.Minute).Unix(), 10)
	for name, c := range map[string]struct{ conn, ts, sig, cause string }{
		"a wrong signature":   {r.id, ts, Signature([]byte(strings.Repeat("x", 32)), ts, "M-2", []byte("{}")), "the signature"},
		"six minutes old":     {r.id, old, Signature(r.key, old, "M-2", []byte("{}")), "five minutes"},
		"no such connection":  {"IC-" + strings.Repeat("0", 32), ts, Signature(r.key, ts, "M-2", []byte("{}")), "no such connection"},
		"not a connection id": {"x", ts, "", "the connection id's form"},
	} {
		if _, cause, err := r.in.Receive(context.Background(), c.conn, "M-2", c.ts, c.sig, []byte("{}")); !errors.Is(err, errInboundUnauthenticated) || !strings.Contains(cause, c.cause) {
			t.Errorf("%s: %q %v", name, cause, err)
		}
	}

	// the operator: a replay while the container is still unknown, then a dismissal
	replayed, err := r.in.Replay(r.ops, ReplayInboundMessage{CommandID: "replay-1", TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "M-1"})
	if err != nil || outcomes(replayed) != "TO_DO:APPLIED,APPLIED,APPLIED,RECORDED,TO_DO" || len(d.movement().CarrierFacts) != 2 {
		t.Fatalf("the replay: %+v %v", replayed, err)
	}
	if m, _ = r.in.GetMessage(r.ops, GetInboundMessage{TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "M-1"}); m.Attempts != 2 {
		t.Fatalf("attempts after the replay: %d", m.Attempts)
	}
	waiting, err := r.in.ListMessages(r.ops, ListInboundMessages{TenantID: d.tenant, ActorID: "otto", Status: InboundToDo})
	if err != nil || len(waiting.Items) != 1 || waiting.Items[0].MessageID != "M-1" || waiting.Next != "" {
		t.Fatalf("the messages waiting: %+v %v", waiting, err)
	}
	if _, err = r.in.Dismiss(r.ops, DismissInboundMessage{CommandID: "dismiss-0", TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "M-1"}); err == nil {
		t.Fatal("a dismissal without a reason")
	}
	gone, err := r.in.Dismiss(r.ops, DismissInboundMessage{CommandID: "dismiss-1", TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "M-1",
		Reason: "MSKU9070323 is another forwarder's container"})
	if err != nil || gone.Status != InboundDismissed {
		t.Fatalf("the dismissal: %+v %v", gone, err)
	}
	if _, err = r.in.Replay(r.ops, ReplayInboundMessage{CommandID: "replay-2", TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "M-1"}); err != nil {
		t.Fatalf("a replay of a dismissed message answers it: %v", err)
	}
	reader := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: d.tenant, ActorID: "rita", Permissions: []string{"evt:Read"}})
	if _, err = r.in.Replay(reader, ReplayInboundMessage{CommandID: "replay-3", TenantID: d.tenant, ActorID: "rita", ConnectionID: r.id, MessageID: "M-1"}); err == nil {
		t.Fatal("a replay by a reader")
	}

	// the connection: org:* is not enough; stopped, its messages are refused; its key replaced, the old one is
	before, _, _ := r.in.Store.connection(context.Background(), d.tenant, r.id)
	wild := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: d.tenant, ActorID: "ada", Permissions: []string{"org:*"}})
	if _, err = r.in.StopConnection(wild, ChangeInboundConnection{CommandID: "stop-0", TenantID: d.tenant, ActorID: "ada", ConnectionID: r.id, ExpectedRevision: 1}); err == nil {
		t.Fatal("a stop with org:*")
	}
	if c, err := r.in.StopConnection(r.admin, ChangeInboundConnection{CommandID: "stop-1", TenantID: d.tenant, ActorID: "ada", ConnectionID: r.id, ExpectedRevision: 1}); err != nil ||
		c.Active || c.Revision != 2 || c.Key != "" {
		t.Fatalf("the stop: %+v %v", c, err)
	}
	if _, err = r.send("M-3", `{}`); !errors.Is(err, errInboundUnauthenticated) {
		t.Fatalf("a stopped connection: %v", err)
	}
	if _, err = r.in.StartConnection(r.admin, ChangeInboundConnection{CommandID: "start-1", TenantID: d.tenant, ActorID: "ada", ConnectionID: r.id, ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	k, err := r.in.RotateKey(r.admin, ChangeInboundConnection{CommandID: "rotate-1", TenantID: d.tenant, ActorID: "ada", ConnectionID: r.id, ExpectedRevision: 3})
	if err != nil || k.Key == "" || k.Revision != 4 {
		t.Fatalf("the key replaced: %+v %v", k, err)
	}
	if same, err := r.in.RotateKey(r.admin, ChangeInboundConnection{CommandID: "rotate-1", TenantID: d.tenant, ActorID: "ada", ConnectionID: r.id, ExpectedRevision: 3}); err != nil ||
		same.Key != "" || same.Revision != 4 { // done, its key not shown again (五之三 6)
		t.Fatalf("the same rotation again: %+v %v", same, err)
	}
	if _, err = r.send("M-3", `{}`); !errors.Is(err, errInboundUnauthenticated) {
		t.Fatalf("the old key: %v", err)
	}
	r.key, _ = base64.StdEncoding.DecodeString(k.Key)
	if rc, err = r.send("M-3", `{"eventType":"SHIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-01T00:00:00Z","shipmentEventTypeCode":"RECE"}`); err != nil ||
		outcomes(rc) != "DONE:RECORDED" {
		t.Fatalf("the new key: %+v %v", rc, err)
	}
	if again, err := r.in.CreateConnection(r.admin, CreateInboundConnection{CommandID: "conn-1", TenantID: d.tenant, ActorID: "ada", Name: "the line's T&T",
		Format: FormatDCSA, CarrierPartyID: "line-1"}); err != nil || again.ConnectionID != r.id || again.Key != "" || again.Revision != 4 {
		t.Fatalf("the connection's command again, its key since replaced: %+v %v", again, err)
	}
	list, err := r.in.ListConnections(r.ops, ListInboundConnections{TenantID: d.tenant, ActorID: "otto"})
	if err == nil {
		t.Fatalf("the connections to one who does not read ORG: %+v", list)
	}
	if list, err = r.in.ListConnections(r.admin, ListInboundConnections{TenantID: d.tenant, ActorID: "ada"}); err != nil || len(list) != 1 || list[0].Revision != 4 {
		t.Fatalf("the connections: %+v %v", list, err)
	}
	_ = before

	// 五之三 1: another line's connection reaches nothing of line-1's
	other, err := r.in.CreateConnection(r.admin, CreateInboundConnection{CommandID: "conn-2", TenantID: d.tenant, ActorID: "ada", Name: "another line",
		Format: FormatDCSA, CarrierPartyID: "line-2"})
	if err != nil {
		t.Fatal(err)
	}
	r2 := *r
	r2.id = other.ConnectionID
	r2.key, _ = base64.StdEncoding.DecodeString(other.Key)
	factCount := len(d.movement().CarrierFacts)
	if rc, err = r2.send("X-1", fmt.Sprintf(`{"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":%q,"equipmentEventTypeCode":"LOAD","equipmentReference":"CSQU3054383",%s}`,
		at(23), call)); err != nil || outcomes(rc) != "TO_DO:TO_DO" || !strings.Contains(rc.Events[0].Reason, "not this connection's carrier line-2") ||
		len(d.movement().CarrierFacts) != factCount {
		t.Fatalf("another line's message: %+v %v", rc, err)
	}

	// V2.200's review, L6: a departure of two bills typed as the enumeration writes them was one event before that version;
	// such a message is not replayed, and stays to be dismissed
	two := fmt.Sprintf(`{"eventType":"TRANSPORT","eventClassifierCode":"ACT","eventDateTime":%q,"transportEventTypeCode":"DEPA",%s,"documentReferences":[
	  {"documentReferenceType":"TRD (Transport Document)","documentReferenceValue":"LINU404A"},{"documentReferenceType":"TRD (Transport Document)","documentReferenceValue":"LINU404B"}]}`, at(23), call)
	if rc, err = r.send("M-4", two); err != nil || outcomes(rc) != "TO_DO:TO_DO,TO_DO" {
		t.Fatalf("a departure of two bills: %+v %v", rc, err)
	}
	if m, err = r.in.GetMessage(r.ops, GetInboundMessage{TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "M-4"}); err != nil {
		t.Fatal(err)
	}
	if fresh, err := r.in.Store.insertMessage(context.Background(), d.tenant, InboundMessage{ConnectionID: r.id, MessageID: "OLD-4", SHA256: m.SHA256, StorageID: m.StorageID},
		[]string{"TRANSPORT ACT DEPA"}); err != nil || !fresh {
		t.Fatalf("the message as an older version kept it: %v %v", fresh, err)
	}
	if _, err = r.in.Replay(r.ops, ReplayInboundMessage{CommandID: "replay-4", TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "OLD-4"}); !errors.Is(err, evtapi.ErrRejected) ||
		!strings.Contains(err.Error(), "reads as 2 events now, 1 when received") {
		t.Fatalf("an older message replayed: %v", err)
	}
	if gone, err := r.in.Dismiss(r.ops, DismissInboundMessage{CommandID: "dismiss-4", TenantID: d.tenant, ActorID: "otto", ConnectionID: r.id, MessageID: "OLD-4", Reason: "entered by hand"}); err != nil ||
		gone.Status != InboundDismissed {
		t.Fatalf("an older message dismissed: %+v %v", gone, err)
	}

	inboundRawWrites(t, d.platform, d.tenant, r.id)
}

// inboundRawWrites are 五之二 7's rules past the application: as the migrator (no row security, every privilege) the
// triggers hold; as the application, another tenant sees nothing.
func inboundRawWrites(t *testing.T, p *Platform, tenant, connection string) {
	t.Helper()
	dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_MIGRATOR_DSN required in CI")
		}
		t.Log("IDP_CARGO_MIGRATOR_DSN not set: the raw writes are not tried")
		return
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	q := func(s string) string {
		return strings.NewReplacer("$T", "'"+tenant+"'", "$C", "'"+connection+"'").Replace(s)
	}
	for _, c := range []struct{ name, sql, constraint string }{
		{"a connection renamed", `UPDATE cargo_platform.inbound_connection SET name='x', revision=revision+1 WHERE tenant_id=$T`, "inbound_connection_kept"},
		{"a key replaced without its command", `UPDATE cargo_platform.inbound_connection SET secret=decode(repeat('ab',32),'hex'), revision=revision+1 WHERE tenant_id=$T`,
			"inbound_connection_kept"},
		{"a state changed in place", `UPDATE cargo_platform.inbound_connection SET active=NOT active WHERE tenant_id=$T`, "inbound_connection_kept"},
		{"a connection deleted", `DELETE FROM cargo_platform.inbound_connection WHERE tenant_id=$T`, "inbound_connection_kept"},
		{"a connection starting stopped", `INSERT INTO cargo_platform.inbound_connection (tenant_id,connection_id,name,format,carrier_party_id,active,secret,secret_command,
            revision,created_by,created_at,changed_by,changed_at) VALUES ($T,'IC-` + strings.Repeat("1", 32) + `','n','DCSA_TNT','c',false,decode(repeat('ab',32),'hex'),'k',1,'a',now(),'a',now())`,
			"inbound_connection_starts"},
		{"a route moved", `UPDATE cargo_platform.inbound_route SET tenant_id='other' WHERE connection_id=$C`, "inbound_route_kept"},
		{"a route removed", `DELETE FROM cargo_platform.inbound_route WHERE connection_id=$C`, "inbound_route_kept"},
		{"a message deleted", `DELETE FROM cargo_platform.inbound_message WHERE tenant_id=$T`, "inbound_message_kept"},
		{"a dismissed message reopened", `UPDATE cargo_platform.inbound_message SET status='TO_DO', dismissed_by=NULL, dismiss_reason=NULL WHERE tenant_id=$T AND message_id='M-1'`,
			"inbound_message_kept"},
		{"a message written done", `INSERT INTO cargo_platform.inbound_message (tenant_id,connection_id,message_id,sha256,storage_id,received_at,events,status,attempts,changed_at)
            VALUES ($T,$C,'M-9',repeat('a',64),'s',now(),0,'DONE',1,now())`, "inbound_message_starts"},
		{"an applied event changed", `UPDATE cargo_platform.inbound_event SET reason='x' WHERE tenant_id=$T AND message_id='M-3'`, "inbound_event_kept"},
		{"an event of a dismissed message changed", `UPDATE cargo_platform.inbound_event SET outcome='RECORDED', reason='x' WHERE tenant_id=$T AND message_id='M-1' AND event_no=5`,
			"inbound_event_kept"},
		{"an event deleted", `DELETE FROM cargo_platform.inbound_event WHERE tenant_id=$T`, "inbound_event_kept"},
		{"an event written applied", `INSERT INTO cargo_platform.inbound_event (tenant_id,connection_id,message_id,event_no,summary,outcome,target,changed_at)
            VALUES ($T,$C,'M-3',2,'s','APPLIED','t',now())`, "inbound_event_starts"},
		{"an event added to a message done", `INSERT INTO cargo_platform.inbound_event (tenant_id,connection_id,message_id,event_no,summary,outcome,reason,changed_at)
            VALUES ($T,$C,'M-3',2,'s','TO_DO','w',now())`, "inbound_event_starts"},
	} {
		_, err := conn.Exec(ctx, q(c.sql))
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != c.constraint {
			t.Errorf("%s: %v, want %s", c.name, err, c.constraint)
		}
	}
	// a message done while one of its events waits: written as the migrator, on a message of its own
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, s := range []string{
		`INSERT INTO cargo_platform.inbound_message (tenant_id,connection_id,message_id,sha256,storage_id,received_at,events,status,attempts,changed_at)
            VALUES ($T,$C,'M-8',repeat('a',64),'s',now(),1,'TO_DO',1,now())`,
		`INSERT INTO cargo_platform.inbound_event (tenant_id,connection_id,message_id,event_no,summary,outcome,reason,changed_at) VALUES ($T,$C,'M-8',1,'s','TO_DO','w',now())`,
	} {
		if _, err = tx.Exec(ctx, q(s)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = tx.Exec(ctx, q(`SAVEPOINT beyond`))
	if err == nil {
		_, err = tx.Exec(ctx, q(`INSERT INTO cargo_platform.inbound_event (tenant_id,connection_id,message_id,event_no,summary,outcome,reason,changed_at)
            VALUES ($T,$C,'M-8',2,'s','TO_DO','w',now())`))
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "inbound_event_starts" {
		t.Errorf("an event beyond its message's count: %v", err)
	}
	if _, err = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT beyond`); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, q(`UPDATE cargo_platform.inbound_message SET status='DONE' WHERE tenant_id=$T AND message_id='M-8'`))
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "inbound_message_outcome" {
		t.Errorf("a message done while an event waits: %v", err)
	}

	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	err = bento.TenantTransactor{DB: db, Tenant: tenant + "-other"}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return e.QueryRow(txCtx, `SELECT (SELECT count(*) FROM cargo_platform.inbound_connection) + (SELECT count(*) FROM cargo_platform.inbound_message)
            + (SELECT count(*) FROM cargo_platform.inbound_event)`).Scan(&n)
	})
	if err != nil || n != 0 {
		t.Fatalf("another tenant's reading: %d %v", n, err)
	}
}

// 五 (V2.170), the air: Cargo's air statuses of a master taken on PHY's closed execution, the others recorded or
// waiting.
func TestTheAirlinesStatusesWithEveryContext(t *testing.T) {
	d := newOffloadDay(t, "inbound-air-")
	r := newInboundRig(t, d.platform, d.tenant, FormatAirStatus, "airline-mu")
	r.in.AIR, r.in.PHY = d.air, d.phy
	at := func(h int) string { return d.hours(h).Format(time.RFC3339) }
	before := len(d.execution("X-1").CarrierEvidence)
	rc, err := r.send("FSU-1", fmt.Sprintf(`[
	 {"awb":"781-12345675","status":"ARR","at":%q,"airport":"LAX","flight":"MU587/01DEC","pieces":10,"weight_kg":99.6},
	 {"awb":"781-12345675","status":"DLV","at":%q,"airport":"LAX","flight":"MU587/01DEC","pieces":10},
	 {"awb":"781-00000011","status":"DEP","at":%q,"airport":"PVG","flight":"MU587/01DEC","pieces":3}]`, at(30), at(31), at(30)))
	if err != nil || outcomes(rc) != "TO_DO:APPLIED,RECORDED,TO_DO" || rc.Events[0].Target != "PHY load execution X-1" ||
		rc.Events[2].Reason != "AIR has no movement under MAWB 781-00000011" {
		t.Fatalf("the statuses: %+v %v", rc, err)
	}
	ev := d.execution("X-1").CarrierEvidence
	got := ev[len(ev)-1]
	if len(ev) != before+1 || got.Fact != phyapi.CarrierArrived || got.Pieces != 10 || got.GrossWeight.Amount != 100 || got.Transport != "MU587/01DEC" ||
		got.Evidence.Source != "inbound:"+r.id || got.Evidence.Reference != "FSU-1#1" {
		t.Fatalf("PHY's evidence: %+v", got)
	}
	m, _, _ := r.in.Store.message(context.Background(), d.tenant, r.id, "FSU-1")
	if x, found, err := r.in.Files.Find(context.Background(), d.tenant, m.StorageID); err != nil || !found || x.Module != "AIR" {
		t.Fatalf("the raw status kept: %+v %v %v", x, found, err)
	}
	// a body that is no JSON waits with why, and is not kept as a file
	if rc, err = r.send("FSU-2", "FSU/14\n781-12345675LAXPVG/T10K100"); err != nil || outcomes(rc) != "TO_DO:TO_DO" || !strings.Contains(rc.Events[0].Reason, "not a AIR_STATUS message") {
		t.Fatalf("an FSU text: %+v %v", rc, err)
	}
	// 五之三 1: another airline's connection reaches nothing of MU's master
	cx, err := r.in.CreateConnection(r.admin, CreateInboundConnection{CommandID: "conn-cx", TenantID: d.tenant, ActorID: "ada", Name: "another airline",
		Format: FormatAirStatus, CarrierPartyID: "airline-cx"})
	if err != nil {
		t.Fatal(err)
	}
	r2 := *r
	r2.id = cx.ConnectionID
	r2.key, _ = base64.StdEncoding.DecodeString(cx.Key)
	if rc, err = r2.send("CX-1", fmt.Sprintf(`{"awb":"781-12345675","status":"ARR","at":%q,"airport":"LAX","flight":"MU587/01DEC","pieces":10}`, at(32))); err != nil ||
		outcomes(rc) != "TO_DO:TO_DO" || !strings.Contains(rc.Events[0].Reason, "not this connection's carrier airline-cx") || len(d.execution("X-1").CarrierEvidence) != before+1 {
		t.Fatalf("another airline's status: %+v %v", rc, err)
	}
}

// 五 and 五之二 (V2.170) through the API: the admin opens a connection by name; its messages come to the receiving end
// without a bearer token, the signature instead; what waits is on the to-do list of whoever reads EVT.
func TestTheInboundThroughTheAPI(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, Evidence: evidence.Dir{Root: t.TempDir()}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	tenant := uniqueTenant("inbound-api-")
	token := func(actor string, roles ...string) string {
		perms, err := RolePermissions(roles, nil)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := MintDevToken(cfg, tenant, actor, perms, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	admin, ops := token("ada", "admin"), token("otto", "ops")
	occurred := fmt.Sprintf(`"occurred_at":%q`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339))
	open := `{"name":"the line","format":"DCSA_TNT","carrier_party_id":"line-1",` + occurred + `}`
	if r := c.do("POST", "/v1/inbound-connections", ops, open, "Idempotency-Key", "conn-1"); r.status != http.StatusForbidden {
		t.Fatalf("ops opens a connection: %d %v", r.status, r.body)
	}
	r := c.do("POST", "/v1/inbound-connections", admin, open, "Idempotency-Key", "conn-1")
	id, _ := r.body["connection_id"].(string)
	key, _ := base64.StdEncoding.DecodeString(fmt.Sprint(r.body["key"]))
	if r.status != http.StatusOK || id == "" || len(key) != 32 {
		t.Fatalf("the admin opens a connection: %d %v", r.status, r.body)
	}
	body := fmt.Sprintf(`{"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":%q,"equipmentEventTypeCode":"GTIN","equipmentReference":"MSKU9070323","emptyIndicatorCode":"LADEN","eventLocation":{"UNLocationCode":"CNSHG"}}`,
		time.Now().UTC().Add(-time.Hour).Format(time.RFC3339))
	as := func(message, sig string) (int, map[string]any) {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		if sig == "" {
			sig = Signature(key, ts, message, []byte(body))
		}
		req, _ := http.NewRequest("POST", srv.URL+"/v1/inbound/"+id+"/messages", strings.NewReader(body))
		req.Header.Set("X-Cargo-Message-Id", message)
		req.Header.Set("X-Cargo-Timestamp", ts)
		req.Header.Set("X-Cargo-Signature", sig)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out := map[string]any{}
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	post := func(sig string) (int, map[string]any) { return as("E-1", sig) }
	if status, _ := post("sha256=" + strings.Repeat("0", 64)); status != http.StatusUnauthorized {
		t.Fatalf("a wrong signature: %d", status)
	}
	// 五之三 2: the carrier is told each event's outcome alone, in the API's field names
	status, answer := post("")
	events, _ := answer["events"].([]any)
	if status != http.StatusOK || answer["status"] != InboundToDo || answer["message_id"] != "E-1" || len(events) != 1 ||
		fmt.Sprint(events[0]) != "map[event_no:1 outcome:TO_DO]" {
		t.Fatalf("the message's answer: %d %v", status, answer)
	}
	if r = c.do("GET", "/v1/inbound-messages/"+id+"/E-1", ops, ""); r.status != http.StatusOK || r.body["status"] != InboundToDo {
		t.Fatalf("the message read: %d %v", r.status, r.body)
	}
	if r = c.do("GET", "/v1/to-dos?module=PLATFORM", ops, ""); r.status != http.StatusOK || !strings.Contains(fmt.Sprint(r.body["items"]), ToDoInbound) ||
		!strings.Contains(fmt.Sprint(r.body["items"]), "SEA has no live visit of container MSKU9070323") {
		t.Fatalf("the to-do list: %d %v", r.status, r.body)
	}
	if r = c.do("POST", "/v1/inbound-messages/"+id+"/E-1/dismiss", ops, `{"reason":"not ours",`+occurred+`}`, "Idempotency-Key", "d-1"); r.status != http.StatusOK ||
		r.body["status"] != InboundDismissed {
		t.Fatalf("the dismissal: %d %v", r.status, r.body)
	}
	// the messages by pages, newest first, each once, whatever their numbers hold; a page after no message is refused (V2.195's review, L8)
	for _, m := range []string{"E/2", "E-3", "E&4=x"} {
		if status, _ = as(m, ""); status != http.StatusOK {
			t.Fatalf("message %s: %d", m, status)
		}
	}
	var seen []string
	for after, pages := "", 0; pages == 0 || after != ""; pages++ {
		r = c.do("GET", "/v1/inbound-messages?limit=2&connection_id="+id+"&after="+url.QueryEscape(after), ops, "")
		if r.status != http.StatusOK || pages > 1 {
			t.Fatalf("page %d after %q: %d %v", pages+1, after, r.status, r.body)
		}
		items, _ := r.body["items"].([]any)
		for _, x := range items {
			seen = append(seen, fmt.Sprint(x.(map[string]any)["message_id"]))
		}
		after, _ = r.body["next"].(string)
	}
	if fmt.Sprint(seen) != "[E&4=x E-3 E/2 E-1]" {
		t.Fatalf("the pages: %v", seen)
	}
	if r = c.do("GET", "/v1/inbound-messages?after="+id+"/E-404", ops, ""); r.status != http.StatusUnprocessableEntity {
		t.Fatalf("a page after a message nobody sent: %d %v", r.status, r.body)
	}
}
