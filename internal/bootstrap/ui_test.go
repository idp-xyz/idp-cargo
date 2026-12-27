package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// V2.178 (验收标准_阶段11_界面.md 九 9): every command that expects a revision names the GET whose ETag it takes, and
// that GET is a route of the table answering an ETag; the two that cannot are named here with their reason. No
// exception is stale.
func TestEveryIfMatchCommandNamesItsRevisionSource(t *testing.T) {
	ops := APIRoutes()
	sources := RevisionSources(ops)
	gets := map[string]httpapi.Op{}
	commands := map[string]bool{}
	for _, op := range ops {
		if op.Method == "GET" {
			gets["GET "+op.Path] = op
		}
		if op.IfMatch() {
			commands[op.Method+" "+op.Path] = true
		}
	}
	notETag := map[string]string{
		"GET /v1/container-visits/{visit}": "a hand-written SEA route: it answers the visit's revision as ETag, outside the table's schemas",
		"GET /v1/inbound-connections":      "a list: the connection's revision is its item's",
	}
	n := 0
	for cmd := range commands {
		n++
		src, ok := sources[cmd]
		if !ok {
			t.Errorf("%s names no revision source", cmd)
			continue
		}
		get, ok := gets[src]
		switch {
		case !ok:
			t.Errorf("%s: its source %s is not a route", cmd, src)
		case !get.ETag() && notETag[src] == "":
			t.Errorf("%s: its source %s answers no ETag", cmd, src)
		}
	}
	for cmd := range revisionExceptions {
		if !commands[cmd] {
			t.Errorf("the exception %s is not an If-Match command", cmd)
		}
	}
	if n < 200 {
		t.Fatalf("only %d If-Match commands", n)
	}
	doc, err := OpenAPIDocument()
	if err != nil || !strings.Contains(string(doc), `"x-revision-from": "GET /v1/documents/{document_id}"`) {
		t.Fatalf("the document does not state x-revision-from: %v", err)
	}
}

// V2.178 (九 7): the enumerations' values are the code's own: each to-do kind and unit appears in the code as a
// quoted value, the modules are the to-do list's, the severities and statuses EVT's, the roles roles.go's; each value
// has its names and appears once.
func TestTheEnumerationsAreTheCodes(t *testing.T) {
	source := sourceText(t)
	byField := map[string][]EnumValue{}
	for _, e := range enumerations().Items {
		byField[e.Field] = e.Values
		seen := map[string]bool{}
		for _, v := range e.Values {
			if v.Value == "" || v.ZH == "" || v.EN == "" || seen[v.Value] {
				t.Errorf("%s: %+v", e.Field, v)
			}
			seen[v.Value] = true
		}
	}
	values := func(field string) []string {
		var out []string
		for _, v := range byField[field] {
			out = append(out, v.Value)
		}
		return out
	}
	for _, kind := range values("to_do.kind") {
		if kind == "ONE_STEP_STOPPED" || kind == "ONE_STEP_RUNNING" { // "ONE_STEP_" + the operation's state (workbench.go)
			continue
		}
		if !strings.Contains(source, `"`+kind+`"`) {
			t.Errorf("the to-do kind %s is not in the code", kind)
		}
	}
	for _, u := range units {
		if !strings.Contains(source, `"`+u.Code+`"`) {
			t.Errorf("the unit %s is not in the code", u.Code)
		}
	}
	if !slices.Equal(values("to_do.module"), toDoModules) {
		t.Errorf("modules %v", values("to_do.module"))
	}
	if !slices.Equal(values("to_do.severity"), []string{evtapi.SeverityHigh, evtapi.SeverityMedium, evtapi.SeverityLow}) ||
		!slices.Equal(values("to_do.status"), []string{evtapi.CasePending, evtapi.CaseInProgress}) {
		t.Errorf("severities %v, statuses %v", values("to_do.severity"), values("to_do.status"))
	}
	if !slices.Equal(values("role"), slices.Sorted(maps.Keys(Roles))) {
		t.Errorf("roles %v", values("role"))
	}
	if len(namedActions(APIRoutes())) == 0 {
		t.Error("no action is granted by name only")
	}
}

// sourceText answers the non-test Go source under internal/.
func sourceText(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "enumerations.go") {
			return err
		}
		body, err := os.ReadFile(path)
		b.Write(body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// V2.178 (九 4, 6): GET /ui-config states the platform's login only with the UI's client, and the development login;
// POST /dev/sessions opens a session only from this machine, for roles of roles.go, with their permissions, the role
// names and the name in the token.
func TestTheUIConfigAndTheDevelopmentSessions(t *testing.T) {
	read := func(h http.Handler) UIConfig {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/ui-config", nil))
		var c UIConfig
		if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return c
	}
	if c := read(uiConfigHandler(UISettings{Issuer: "https://id.example.com/realms/cargo"}, false)); c.OIDC != nil || c.DevLogin || c.APIVersion != APIVersion {
		t.Errorf("without a client: %+v", c)
	}
	if _, err := UISettingsFromEnv(func(k string) string {
		return map[string]string{"IDP_CARGO_UI_CONNECT_SRC": "https://token.example.com https://x; frame-src *"}[k]
	}); err == nil {
		t.Error("a connect source that is not an origin was taken")
	}
	s, err := UISettingsFromEnv(func(k string) string {
		return map[string]string{"IDP_CARGO_OIDC_ISSUER": "https://id.example.com/realms/cargo", "IDP_CARGO_OIDC_AUDIENCE": "idp-cargo-api",
			"IDP_CARGO_UI_OIDC_CLIENT_ID": "cargo-web", "IDP_CARGO_UI_CONNECT_SRC": "https://token.example.com:8443"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	c := read(uiConfigHandler(s, true))
	if c.OIDC == nil || c.OIDC.ClientID != "cargo-web" || !slices.Equal(c.OIDC.Scopes, []string{"openid", "profile"}) || !c.DevLogin {
		t.Errorf("with a client: %+v", c)
	}
	if o := uiOrigin(s); !slices.Equal(o, []string{"https://id.example.com", "https://token.example.com:8443"}) {
		t.Errorf("the platform's origin: %v", o)
	}

	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h := devSessionsHandler(cfg)
	post := func(remote, body string, headers ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/dev/sessions", strings.NewReader(body))
		r.RemoteAddr, r.Host = remote, "127.0.0.1:8097"
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			if headers[i] == "Host" {
				r.Host = headers[i+1]
			} else {
				r.Header.Set(headers[i], headers[i+1])
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	ok := `{"tenant_id":"trial","actor_id":"ops-1","name":"王操作","roles":["ops","docs","ops"]}`
	if w := post("192.168.1.9:5000", ok); w.Code != 403 {
		t.Errorf("from another machine: %d", w.Code)
	}
	// the review's M2: through a proxy, to another host name (DNS rebinding), from another page or site
	for name, headers := range map[string][]string{
		"forwarded":        {"X-Forwarded-For", "203.0.113.9"},
		"forwarded (RFC)":  {"Forwarded", "for=203.0.113.9"},
		"via a proxy":      {"Via", "1.1 proxy"},
		"rebinding":        {"Host", "attacker.example:8097"},
		"another origin":   {"Origin", "https://attacker.example"},
		"a cross-site one": {"Sec-Fetch-Site", "cross-site"},
	} {
		if w := post("127.0.0.1:5000", ok, headers...); w.Code != 403 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if w := post("127.0.0.1:5000", ok, "Content-Type", "text/plain"); w.Code != 415 {
		t.Errorf("text/plain: %d", w.Code)
	}
	if w := post("127.0.0.1:5000", ok+`{"tenant_id":"x"}`); w.Code != 400 {
		t.Errorf("data after the object: %d", w.Code)
	}
	if w := post("127.0.0.1:5000", ok, "Origin", "http://localhost:5173", "Host", "localhost:5173"); w.Code != 201 {
		t.Errorf("from a page of this machine (the Vite proxy): %d %s", w.Code, w.Body)
	}
	for body, want := range map[string]int{`{"tenant_id":"trial","actor_id":"ops-1","roles":[]}`: 422, `{"tenant_id":"trial","actor_id":"ops-1","roles":["captain"]}`: 422,
		`{"tenant_id":"trial","actor_id":"ops-1","roles":["ops"],"admin":true}`: 400, `not json`: 400} {
		if w := post("127.0.0.1:5000", body); w.Code != want {
			t.Errorf("%s: %d, want %d", body, w.Code, want)
		}
	}
	w := post("[::1]:5000", ok)
	var got DevSessionToken
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p, err := cfg.devVerifier().Verify(context.Background(), got.Token)
	want, _ := RolePermissions([]string{"ops", "docs"}, nil)
	if err != nil || p.TenantID != "trial" || p.ActorID != "ops-1" || p.Name != "王操作" || !slices.Equal(p.Roles, []string{"ops", "docs"}) ||
		!slices.Equal(p.Permissions, want) || !got.ExpiresAt.Equal(p.ExpiresAt.Truncate(1e9)) {
		t.Fatalf("the session's token: %+v, %v", p, err)
	}
}

// V2.180 (验收标准_阶段11_界面.md 十一 1), V2.181 (十二 3): the enumerations of the master data and of quotes, orders and
// shipments are exactly the constants of ORG's, RATE's, COM's and FUL's
// domains, read from their source: a value the domain gains or drops fails here until the UI names it.
func TestTheMasterDataEnumerationsAreTheDomainsValues(t *testing.T) {
	source := func(files ...string) string {
		var b strings.Builder
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(raw)
		}
		return b.String()
	}
	org := func(f string) string { return "../contexts/org/internal/domain/" + f }
	rate := func(f string) string { return "../contexts/rate/internal/domain/" + f }
	com := func(f string) string { return "../contexts/com/internal/domain/" + f }
	ful := func(f string) string { return "../contexts/ful/internal/domain/" + f }
	phy := func(f string) string { return "../contexts/phy/internal/domain/" + f }
	book := func(f string) string { return "../contexts/book/internal/domain/" + f }
	air := func(f string) string { return "../contexts/air/internal/domain/" + f }
	sea := func(f string) string { return "../contexts/sea/internal/domain/" + f }
	fin := func(f string) string { return "../contexts/fin/internal/domain/" + f }
	finAPI := func(f string) string { return "../contexts/fin/api/" + f }
	typed := func(typ string, files ...string) []string {
		var out []string
		for _, m := range regexp.MustCompile(`(?m)^\s*[A-Z][A-Za-z]*\s+`+typ+`\s*=\s*"([A-Z0-9_]+)"`).FindAllStringSubmatch(source(files...), -1) {
			out = append(out, m[1])
		}
		return out
	}
	named := func(name string, files ...string) []string {
		var out []string
		for _, m := range regexp.MustCompile(`(?m)^\s*`+name+`\s*=\s*"([A-Z0-9_]+)"`).FindAllStringSubmatch(source(files...), -1) {
			out = append(out, m[1])
		}
		return out
	}
	// the upper-case strings quoted in the source a pattern matches (a validity switch of string literals)
	quoted := func(pattern string, files ...string) []string {
		var out []string
		for _, m := range regexp.MustCompile(`"([A-Z][A-Z0-9_]+)"`).FindAllStringSubmatch(regexp.MustCompile(pattern).FindString(source(files...)), -1) {
			out = append(out, m[1])
		}
		return out
	}
	// the first groups of a pattern in a text (the dangerous goods' classes, which are no upper-case codes)
	regexpAll := func(pattern, text string) []string {
		var out []string
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
			out = append(out, m[1])
		}
		return out
	}
	incoterms := func(pattern string) []string {
		seen := map[string]bool{}
		var out []string
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(source("../kernel/incoterms.go"), -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
		return out
	}
	// the roles the platform's triggers give their cases (V2.188): each Role of a Trigger in evt_*.go, by its constant
	caseRoles := func() []string {
		constants := map[string]string{"caseRole": caseRole, "RoleOps": RoleOps, "RoleDocs": RoleDocs, "RoleFinance": RoleFinance, "RoleWarehouse": RoleWarehouse, "RoleCompliance": RoleCompliance}
		seen := map[string]bool{}
		var out []string
		for _, name := range regexpAll(`\bRole:\s*(\w+)`, source("evt_cases.go", "evt_checks.go", "evt_customs.go", "evt_manifests.go", "evt_fin.go")) {
			role, known := constants[name]
			if !known {
				t.Errorf("a trigger's role %s is no role the test knows", name)
			}
			if !seen[role] {
				seen[role] = true
				out = append(out, role)
			}
		}
		return out
	}
	want := map[string][]string{
		"org.party.status":            typed("PartyStatus", org("org.go")),
		"org.party.role":              typed("RoleCode", org("org.go")),
		"org.identifier.type":         typed("IdentifierType", org("identity.go")),
		"org.address.purpose":         typed("AddressPurpose", org("address_book.go")),
		"org.contact.purpose":         typed("ContactPurpose", org("address_book.go")),
		"org.entry.status":            typed("EntryStatus", org("address_book.go")),
		"org.contact.consent":         typed("ConsentBasis", org("contact_consent.go")),
		"org.legal_entity.status":     typed("LegalEntityStatus", org("legal_entity.go")),
		"org.uld_spec.decision":       named("ULD(?:Verified|Rejected)", org("carrier_uld.go")),
		"org.uld_spec.figure":         named("ULDFigure[A-Za-z0-9]+", org("carrier_uld.go")),
		"org.uld_spec.scope":          named("ULDScope[A-Za-z]+", org("carrier_uld.go")),
		"rate.charge_code.group":      typed("ChargeGroup", rate("chargecode.go")),
		"rate.charge_code.calculator": typed("Calculator", rate("chargecode.go")),
		"rate.charge_code.unit":       typed("RateUnit", rate("chargecode.go")),
		"rate.mode":                   typed("Mode", rate("chargecode.go")),
		// V2.181 (十二 3)
		"rate.quote.status":        typed("QuoteStatus", rate("quote.go")),
		"rate.quote.kind":          typed("QuoteKind", rate("agreement.go")),
		"rate.quote.evidence":      typed("EvidenceKind", rate("quote.go")),
		"rate.card.version_status": typed("VersionStatus", rate("ratecard.go")),
		"rate.card.side":           typed("Side", rate("ratecard.go")),
		"rate.card.scope":          typed("CardScope", rate("ratecard.go")),
		"rate.container_mode":      typed("ContainerMode", rate("ratecard.go")),
		"com.order.status":         typed("OrderStatus", com("order.go")),
		"com.movement":             typed("MovementType", com("parties.go")),
		"com.party.role":           named("Party(?:Shipper|Consignee|Notify)", com("parties.go")),
		"com.party.kind":           typed("PartyKind", com("parties.go")),
		"com.customs":              typed("CustomsArrangement", com("customs.go")),
		"com.incoterms.edition":    incoterms(`"(\d{4})": \{`),
		"com.incoterms.rule":       incoterms(`"([A-Z]{3})": true`),
		"transport.mode":           typed("TransportMode", com("parties.go")),
		"transport.container_mode": typed("ContainerMode", com("parties.go")),
		"ful.shipment.status":      typed("ShipmentStatus", ful("shipment.go")),
		"access.purpose":           typed("AccessPurpose", "../kernel/access.go"),
		// V2.182 (十三 4)
		"phy.mode":                    typed("Mode", phy("model.go")),
		"phy.consolidation.kind":      typed("Kind", phy("model.go")),
		"phy.consolidation.state":     typed("State", phy("model.go")),
		"phy.consolidation.change":    typed("Change", phy("consolidation.go")),
		"phy.membership.reason":       typed("Reason", phy("membership.go")),
		"phy.membership.start":        typed("StartKind", phy("membership.go")),
		"phy.membership.end":          typed("EndKind", phy("membership.go")),
		"book.kind":                   typed("Kind", book("model.go")),
		"book.status":                 typed("Status", book("booking.go")),
		"book.channel":                typed("Channel", book("model.go")),
		"book.submission":             typed("SubmissionKind", book("booking.go")),
		"book.response":               typed("ResponseKind", book("booking.go")),
		"book.reference_type":         typed("ReferenceType", book("model.go")),
		"book.capacity_reason":        typed("CapacityReason", book("booking.go")),
		"air.movement.state":          typed("State", air("movement.go")),
		"phy.lot.state":               typed("LotState", phy("lot.go")),
		"phy.execution.kind":          named("Execution(?:Tender|Stuffing|BuildUp)", "../contexts/phy/api/physical.go"),
		"evt.case.kind":               named("Case(?:Offload|CapacityChange|EvidenceConflict|Deadline|Overdue|BookingUnanswered|CustomsHold|DeclarationRejected|ManifestReturned|ManifestDeadline|CostDispute)", "../contexts/evt/api/cases.go"),
		"evt.case.severity":           named("Severity(?:Low|Medium|High)", "../contexts/evt/api/cases.go"),
		"evt.case.status":             named("Case(?:Pending|InProgress|Resolved|Cancelled)", "../contexts/evt/api/cases.go"),
		"evt.case.role":               caseRoles(),
		"evt.case.event":              named("Event(?:Opened|Taken|Assigned|Noted|SeverityRaised|Resolved|Cancelled|DuePassed)", "../contexts/evt/api/cases.go"),
		"evt.milestone":               quoted(`(?s)// Milestone codes\..*?\n\)`, "../contexts/evt/api/evt.go"),
		"evt.status":                  named("Status(?:Pending|Estimated|Achieved|PartiallyAchieved|NotApplicable)", "../contexts/evt/api/evt.go"),
		"evt.classifier":              named("(?:Planned|Estimated|Actual)", "../contexts/evt/api/evt.go"),
		"evt.group":                   named("Group(?:Timeline|Documents|Finance)", "../contexts/evt/api/evt.go"),
		"evt.level":                   named("Level(?:Shipment|Consolidation)", "../contexts/evt/api/evt.go"),
		"evt.derivation":              named("(?:Direct|Inherited)", "../contexts/evt/api/evt.go"),
		"evt.origin":                  named("Origin(?:Context|Operator)", "../contexts/evt/api/evt.go"),
		"evt.subject":                 named("Subject(?:Shipment|Consolidation)", "../contexts/evt/api/evt.go"),
		"evt.template":                named("Template(?:AirExportConsol|OceanLCLExport)", "../contexts/evt/api/evt.go"),
		"doc.kind":                    named("Kind(?:HAWB|MAWB|HBL|HouseSeaWaybill)", "../contexts/doc/api/commands.go"),
		"doc.state":                   named("State(?:Draft|Approved|Issued|Amending|Surrendered|Cancelled)", "../contexts/doc/api/queries.go"),
		"doc.version.status":          named("Version(?:Draft|Approved|Issued|Superseded|Cancelled|Discarded)", "../contexts/doc/api/queries.go"),
		"doc.release":                 named("Release(?:ConsigneeNamed|Express|Originals|SeaWaybill)", "../contexts/doc/api/queries.go"),
		"doc.payment":                 named("Payment(?:Prepaid|Collect)", "../contexts/doc/api/commands.go"),
		"doc.issuer_capacity":         quoted(`(?s)func \(k Kind\) Capacity\(\) string \{.*?\n\}`, "../contexts/doc/internal/domain/model.go"),
		"doc.credit_basis":            named("Credit(?:OK|Override|NotRequired)", "../contexts/doc/api/queries.go"),
		"doc.original.status":         named("Original(?:Issued|Returned|Surrendered)", "../contexts/doc/api/queries.go"),
		"doc.pending.kind":            named("Pending(?:HouseNotAllLoaded|SourceSuperseded|IssuedContentChanged|HouseLeft|SourceNotFinal)", "../contexts/doc/api/pending.go"),
		"doc.dispatch.role":           named("Recipient(?:OrderingParty|Shipper|Consignee|NotifyParty|DestinationAgent|Carrier|CustomsBroker)", "../contexts/doc/api/dispatch.go"),
		"doc.dispatch.channel":        named("Channel(?:EmailPDF|PrintHandover|Portal)", "../contexts/doc/api/dispatch.go"),
		"doc.dispatch.state":          named("Dispatch(?:Prepared|Sent|Failed|Unknown)", "../contexts/doc/api/dispatch.go"),
		"doc.contact.classification":  named("Contact(?:NotProvided|Provision|CrossBorder)", "../contexts/doc/api/dispatch.go"),
		"doc.contact.legal_path":      named("Path(?:None|Consent|ThresholdExempt|StandardContract|Certification)", "../contexts/doc/api/dispatch.go"),
		"doc.contact.status":          named("Contact(?:Included|Omitted)", "../contexts/doc/api/dispatch.go"),
		"doc.contact.omit_reason":     named("Omit(?:NoConsent|NoProvideConsent|NoTransferConsent|Erased)", "../contexts/doc/api/dispatch.go"),
		"org.transfer_register.state": named("Transfer(?:OK|Warning|Blocked)", "../contexts/org/api/transfer_register.go"),
		"doc.carrier.kind":            named("Kind(?:MBL|MasterSeaWaybill)", "../contexts/doc/api/carrier.go"),
		"doc.carrier.capacity":        named("Capacity(?:Carrier|CoLoader)", "../contexts/doc/api/carrier.go"),
		"doc.carrier.state":           named("Carrier(?:Issued|Cancelled)", "../contexts/doc/api/carrier.go"),
		"phy.unit.kind":               named("LoadUnit(?:Container|ULD)", "../contexts/phy/api/commands.go"),
		"phy.unit.status":             named("UnitStatus(?:Planned|InUse|Closed|Removed)", "../contexts/phy/api/commands.go"),
		"phy.deck":                    named("Deck(?:Main|Lower)", phy("uld.go")),
		"phy.uld.owner":               named("ULDOwner(?:Airline|Forwarder|Other)", "../contexts/phy/api/buildup.go"),
		"phy.reweighed_by":            named("ReweighedBy(?:Airline|GroundHandler)", "../contexts/phy/api/buildup.go"),
		"phy.execution.state":         named("Execution(?:Open|Loading|OnHold|Closed|Rework|Cancelled)", "../contexts/phy/api/physical.go"),
		"phy.hold.reason":             named("Hold(?:ScreeningFailed|DGQuery|Customs|Overweight|Damage)", "../contexts/phy/api/physical.go"),
		"phy.reversal.reason":         named("Reversal(?:Unstuffed|OffloadedByForwarder|Misloaded)", "../contexts/phy/api/physical.go"),
		"phy.carrier.fact":            named("Carrier(?:Accepted|Manifested|Departed|Offloaded|Arrived|LoadedOnBoard)", "../contexts/phy/api/physical.go"),
		"phy.loading.discrepancy":     named("Load(?:Conflict|Offloaded)", "../contexts/phy/api/physical.go"),
		"phy.condition":               typed("Condition", phy("lot.go")),
		"phy.measure.method":          typed("Method", phy("lot.go")),
		"phy.screening.outcome":       typed("Outcome", phy("lot.go")),
		"phy.discrepancy.kind":        typed("DiscrepancyKind", phy("lot.go")),
		"phy.discrepancy.resolution":  typed("Resolution", phy("lot.go")),
		"phy.condition_change.state":  named("ConditionChange(?:InEffect|AwaitingReview|Rejected)", "../contexts/phy/api/physical.go"),
		"phy.dg.class":                regexpAll(`"([0-9][0-9.S]*)"`, regexp.MustCompile(`(?m)^var DangerousGoodsClasses = .*\n.*`).FindString(source(phy("dangerous_goods.go")))),
		"phy.dg.packing_group":        regexpAll(`"(I{1,3})"`, regexp.MustCompile(`slices\.Contains\(\[\]string\{"", "I", "II", "III"\}`).FindString(source(phy("dangerous_goods.go")))),
		"phy.claim.decision":          named("ClaimDecision(?:Claim|NoClaim)", phy("condition_change.go")),
		"air.security":                named("Security(?:Pending|Cleared|Failed)", air("model.go")),
		"movement.basis":              named("Basis[A-Za-z]+", air("model.go")),
		"sea.movement.state":          typed("State", sea("movement.go")),
		"sea.movement.kind":           typed("Kind", sea("model.go")),
		"sea.carrier_role":            quoted(`(?s)func \(k Kind\) Role\(\) string \{.*?\n\}`, sea("model.go")),
		"sea.master_bill.kind":        named("Bill(?:CarrierMBL|CarrierSeaWaybill|CoLoad)", sea("movement.go")),
		"sea.master_bill.status":      named("Bill(?:Current|Superseded|Voided)", sea("movement.go")),
		"sea.visit.status":            typed("VisitStatus", sea("visit.go")),
		"sea.container_event":         named("(?:Event[A-Za-z]+|ContainerStuffedEvent)", sea("visit.go")),
		"sea.vgm.method":              named("VgmMethod[12]", sea("visit.go")),
		"sea.vgm.response":            named("Vgm(?:Accepted|Rejected)", sea("visit.go")),
		"sea.carrier_fact.kind":       named("Carrier(?:Loaded|Departed|Rolled|Discharged)", sea("movement.go")),
		"sea.seal.kind":               named("Seal(?:Carrier|Shipper|Customs)", sea("visit.go")),
		"ful.execution.status":        named("Execution(?:NotStarted|PartiallyDeparted|Departed|PartiallyArrived|Arrived)", "../contexts/ful/api/queries.go"),
		"book.confirmation_level":     quoted(`const VerificationOperatorEntered = "[A-Z_]+"`, "../contexts/book/api/queries.go"),
		"ful.operation.kind":          typed("OperationKind", ful("operation.go")),
		"ful.operation.state":         typed("OperationState", ful("operation.go")),
		"ful.operation.step_state":    typed("StepState", ful("operation.go")),
		// V2.190 (二十一 2)
		"fin.job.kind":        named("Kind(?:AirExportHouse|SeaExportLCLHouse)", finAPI("queries.go")),
		"fin.job.state":       named("Job(?:Open|Cancelled|Closed)", finAPI("queries.go")),
		"fin.job.recognition": named("Recognition(?:Departure|Manual)", fin("job.go")),
		"fin.job.closure":     named("Closure(?:Close|Reopen)", fin("job.go")),
		"fin.line.source":     named("Source(?:Quote|Rated|Manual)", finAPI("queries.go")),
		"fin.line.side":       named("Side(?:Sell|Cost)", finAPI("commands.go")),
		"fin.sell.status":     named("Status(?:Estimated|Invoiced)", finAPI("queries.go")),
		"fin.cost.status":     named("Status(?:Accrued|PartlyMatched|Matched|Released)", finAPI("queries.go"), finAPI("creditor.go")),
		"fin.cost.change":     named("Change[A-Z][A-Za-z]+", finAPI("queries.go")),
		"fin.note.kind":       named("Kind(?:DebitNote|CreditNote)", finAPI("commands.go")),
		"fin.note.state":      named("Note(?:Issued|Cancelled)", finAPI("commands.go")),
		"fin.tax.treatment":   named("Tax(?:ExemptIntlFreight|Taxable|PassThrough)", finAPI("commands.go")),
		"fin.terms.basis":     named("TermsFrom(?:InvoiceDate|MonthEnd)", finAPI("commands.go")),
		"fin.buyer.kind":      named("Buyer(?:CNEnterprise|Foreign)", finAPI("commands.go")),
		"fin.fapiao.type":     named("Fapiao(?:Ordinary|Special)", finAPI("fapiao.go")),
		"fin.fapiao.state":    named("FapiaoRecord[A-Z][A-Za-z]+", finAPI("fapiao.go")),
		"fin.rate.type":       named("Rate(?:Estimate|Invoice|Accounting)", finAPI("commands.go")),
		"fin.statement.entry": named("Entry[A-Z][A-Za-z]+", finAPI("queries.go")),
		"fin.document.change": named("Document(?:Cancelled|Replaced|Amended)", finAPI("queries.go")),
		// V2.191 (二十二 3)
		"fin.creditor.state":        named("Creditor(?:Recorded|Matched|Disputed|Cancelled)", finAPI("creditor.go")),
		"fin.creditor.tax_document": named("TaxDoc[A-Z][A-Za-z]+", finAPI("creditor.go")),
		"fin.creditor.cancel":       named("Cancel(?:DataCorrection|CarrierCorrection)", finAPI("creditor.go")),
		"fin.creditor.correction":   named("Correction[A-Z][A-Za-z]+", finAPI("creditor.go")),
		"fin.accrual.kind":          named("Target(?:JobCost|PoolCost)", finAPI("creditor.go")),
		"fin.pool.state":            named("Pool(?:Open|Closed)", finAPI("creditor.go")),
		"fin.pool.mode":             named("PoolMode(?:Air|SeaLCL)", fin("pool.go")),
		"fin.pool.method":           named("Method[A-Z][A-Za-z]+", finAPI("commands.go")),
		"fin.pool.stage":            named("Basis(?:Actual|Planned)", finAPI("commands.go")),
		"fin.pool.party":            named("Party(?:Carrier|Warehouse|OwnOperations|Pending)", finAPI("commands.go")),
		"fin.pool.end":              append(named("End(?:Detached|Transferred|ShipmentCancelled)\\s+EndKind", phy("membership.go")), named("const EndTakenBack", fin("attribution.go"))...),
		"fin.pool.bearing":          named("Bears[A-Z][A-Za-z]+", fin("effect.go")),
		"fin.pool.pending":          named("Pending[A-Z][A-Za-z]+", finAPI("queries.go")),
		"fin.pool.actor":            named("Actor(?:Finance|Operations)", finAPI("queries.go")),
		"fin.review.state":          named("Review(?:Open|Resolved)", finAPI("queries.go")),
		"fin.review.outcome":        named("Review(?:CostCorrected|NoChange)", finAPI("commands.go")),
		// V2.193 (二十四 2)
		"fin.credit.status":     named("Credit(?:OK|OnHold|NoAccount)", finAPI("credit_status.go")),
		"fin.credit.hold":       named("Hold(?:Manual|OverLimit|Overdue)", finAPI("commands.go")),
		"fin.settlement.state":  named("Receipt(?:Recorded|Cancelled)", finAPI("queries.go")),
		"fin.settlement.source": named("Evidence(?:Bank|ERP)", finAPI("commands.go")),
		"fin.settlement.cancel": named("Receipt(?:EnteredInError|Returned)", finAPI("commands.go")),
		// V2.194 (二十五)
		"fin.period.state":            named("Period(?:Open|Closed)", finAPI("queries.go")),
		"fin.posting.kind":            named("Posting(?:ARInvoice|ARCredit|APMatch|Recognition|PoolBalance)", fin("posting.go")),
		"fin.posting.status":          named("Posting(?:Pending|Sent|Acknowledged|Rejected)", finAPI("queries.go")),
		"fin.posting.attention":       named("Posting(?:ToReissue|WaitingForPeriod|Unanswered)", finAPI("posting_list.go")),
		"fin.posting.side":            named("(?:Debit|Credit)", fin("posting.go")),
		"fin.posting.subject":         regexpAll(`"(@[A-Z_]+)"`, source(fin("posting.go"))),
		"fin.threshold.status":        named("Threshold(?:Proposed|Approved|Refused)", fin("accrual.go")),
		"fin.settings.status":         named("Settings(?:Proposed|Approved|InForce|Cancelled|Refused)", finAPI("queries.go")),
		"fin.settings.scope":          named("Kind(?:Tenant|LegalEntity)", "../foundation/settings/catalogue.go"),
		"fin.settings.cancelled_role": named("Role(?:Configurer|Approver)", "../foundation/settings/ledger.go"),
		"fin.settings.impact": slices.Compact(slices.Sorted(slices.Values(append(
			regexpAll(`"([A-Z_]+)"`, regexp.MustCompile(`(?s)func carryKind\(.*?\n\}`).FindString(source(fin("../application/settings_impact.go")))),
			regexpAll(`"(ALLOWED|REFUSED|BECOMES_[A-Z]+|WOULD_[A-Z_]+)"`, source("../contexts/fin/settings_impact.go"))...)))),
		"fin.after_the_fact.reason":     named("ReviewReason[A-Z][A-Za-z]+", finAPI("queries.go")),
		"fin.after_the_fact.conclusion": named("Conclusion(?:Accepted|NotAccepted)", fin("afterthefact.go")),
		// V2.195 (二十六 4)
		"org.onboarding.state":   named("OnboardingState[A-Z][A-Za-z]+", "../contexts/org/api/onboarding.go"),
		"org.onboarding.module":  named("Module(?:NotStarted|Proposed|Approved)", "../contexts/org/api/onboarding.go"),
		"inbound.format":         append(named("Format(?:DCSA|AirStatus)", "inbound_formats.go"), named("const FormatDCSABooking", "inbound_booking.go")...),
		"inbound.message.status": named("Inbound(?:ToDo|Done|Dismissed)", "inbound.go"),
		"inbound.event.outcome":  named("Inbound(?:Applied|Recorded|ToDo)", "inbound.go"),
		// V2.192 (二十三 3)
		"cus.filing_kind":             named("Kind(?:ExportDeclaration|HouseManifest)", "../contexts/cus/api/cus.go"),
		"cus.level":                   named("LevelL[01]", "../contexts/cus/api/cus.go"),
		"cus.capability.status":       named("Capability(?:Active|Suspended)", "../contexts/cus/api/cus.go"),
		"cus.case.filer":              named("Filer(?:Exporter|Broker)", "../contexts/cus/api/cus.go"),
		"cus.case.status":             named("Case(?:Open|InProgress|Cancelled|Released|Cleared)", "../contexts/cus/api/cus.go", "../contexts/cus/api/receipts.go"),
		"cus.entrustment.method":      named("Entrustment(?:Electronic|Paper)", "../contexts/cus/api/cus.go"),
		"cus.document.type":           named("Doc[A-Z][A-Za-z]+", "../contexts/cus/api/cus.go"),
		"cus.declaration.status":      named("DeclarationStatus[A-Z][A-Za-z]+", "../contexts/cus/api/declarations.go", "../contexts/cus/api/receipts.go"),
		"cus.version.status":          named("Version(?:Draft|Prepared|Superseded)", "../contexts/cus/api/declarations.go"),
		"cus.hand_over.status":        named("Submission[A-Z][A-Za-z]+", "../contexts/cus/api/declarations.go", "../contexts/cus/api/receipts.go"),
		"cus.hand_over.outcome":       named("Outcome[A-Z][A-Za-z]+", "../contexts/cus/api/declarations.go", "../contexts/cus/api/receipts.go"),
		"cus.value.source":            named("Source(?:Case|ORG|COM|DOC|Operator|Default)", "../contexts/cus/api/declarations.go"),
		"cus.receipt.kind":            named("Receipt(?:Accepted|Rejected|Inspection|Held|Released|Cleared|AmendmentApproved|AmendmentRefused|WithdrawalApproved)", "../contexts/cus/api/receipts.go"),
		"cus.receipt.source":          named("ReceiptSource[A-Z][A-Za-z]+", "../contexts/cus/api/receipts.go", "../contexts/cus/api/manifests.go"),
		"cus.receipt.status":          named("ReceiptStatus[A-Z][A-Za-z]+", "../contexts/cus/api/receipts.go"),
		"cus.filing.status":           named("FilingStatus[A-Z][A-Za-z]+", "../contexts/cus/api/receipts.go"),
		"cus.release.status":          named("Release(?:Released|Revoked|None)", "../contexts/cus/api/receipts.go"),
		"cus.manifest.purpose":        named("ManifestPurpose[A-Z][A-Za-z]+", "../contexts/cus/api/manifests.go"),
		"cus.manifest.status":         named("Manifest(?:Open|Ended)", "../contexts/cus/api/manifests.go"),
		"cus.manifest.filing":         named("Manifest(?:NotFiled|Submitted|Filed|Returned|Deleted)", "../contexts/cus/api/manifests.go"),
		"cus.manifest.no_deadline":    named("NoLimit[A-Z][A-Za-z]+", "../contexts/cus/api/manifests.go"),
		"cus.manifest.export":         named("Export(?:WithBroker|Declared)", "../contexts/cus/api/manifests.go"),
		"cus.manifest.receipt":        named("ManifestReceipt(?:Accepted|Returned|ChangeApproved|ChangeRefused|Deleted)", "../contexts/cus/api/manifests.go"),
		"doc.cargo_release.phase":     named("ReleasePhase[A-Z][A-Za-z]+", "../contexts/doc/api/release.go"),
		"doc.cargo_release.condition": named("Condition(?:Customs|DocumentControl|Credit|Screening)", "../contexts/doc/api/release.go"),
		"doc.cargo_release.result":    named("Result(?:Passed|Failed|Unknown|NotEnabled)", "../contexts/doc/api/release.go"),
		"doc.cargo_release.sending":   named("Sending(?:Instruction|Revocation)", "../contexts/doc/api/release.go"),
		"doc.cargo_release.report":    named("Report(?:Released|OriginalSurrendered)", "../contexts/doc/api/release.go"),
		// V2.196 (二十七)
		"cus.screening.list_kind":   named("List(?:CN[A-Za-z]+|US|EU)", "../contexts/cus/api/screening.go"),
		"cus.screening.list_status": named("List(?:Imported|Active|Superseded)", "../contexts/cus/api/screening.go"),
		"cus.screening.level":       named("Match(?:High|Medium|Low)", "../contexts/cus/api/screening.go"),
		"cus.screening.status":      named("Screening(?:Clear|Hint|Held|PendingReview|Released|Confirmed)", "../contexts/cus/api/screening.go"),
		"cus.screening.subject":     named("Subject(?:Party|OrderAddress)", "../contexts/cus/api/screening.go"),
		"cus.screening.decision":    named("Decision(?:Release|Review|Confirm)", "../contexts/cus/api/screening.go"),
		"cus.screening.report":      named("Report(?:Made|NotRequired)", "../contexts/cus/api/screening.go"),
		"privacy.request.kind":      named("Request(?:Access|Correction|Deletion)", "personal_data.go"),
		"privacy.request.status":    named("Request(?:Open|Answered|Closed)", "personal_data.go"),
		"privacy.request.event":     regexpAll(`p\.event\(.*?, "([A-Z]+)", cmd\.ActorID, `, source("personal_data.go")),
		"org.transfer.safeguard":    named("Safeguard(?:StandardContract|Certification)", "../contexts/org/api/transfer_register.go"),
		"book.cut_off_kind":         quoted(`(?s)func \(c CutOffKind\) valid.*?return false`, book("model.go")),
		"com.obligation.status":     typed("ObligationStatus", com("obligation.go")),
		"com.contacts.state":        named("Contacts(?:InUse|Restricted|Erased)", "../contexts/com/api/retention.go"),
	}
	// FUL plans in COM's modes: the same constants on both sides.
	for _, typ := range []string{"TransportMode", "ContainerMode"} {
		if a, b := slices.Sorted(slices.Values(typed(typ, com("parties.go")))), slices.Sorted(slices.Values(typed(typ, ful("plan.go")))); !slices.Equal(a, b) {
			t.Errorf("%s: COM has %v, FUL %v", typ, a, b)
		}
	}
	got := map[string][]string{}
	for _, e := range enumerations().Items {
		for _, v := range e.Values {
			got[e.Field] = append(got[e.Field], v.Value)
			if v.ZH == "" || v.EN == "" {
				t.Errorf("%s %s: no name", e.Field, v.Value)
			}
		}
	}
	for field, values := range want {
		if len(values) == 0 {
			t.Errorf("%s: no constants found in the domain's source", field)
		}
		if a, b := slices.Sorted(slices.Values(values)), slices.Sorted(slices.Values(got[field])); !slices.Equal(a, b) {
			t.Errorf("%s: the domain has %v, the enumeration %v", field, a, b)
		}
	}
}

// peopleDown is a store of people that does not answer.
type peopleDown struct{ asked int }

func (p *peopleDown) Seen(context.Context, identity.Principal) error {
	p.asked++
	return errors.New("the database is down")
}
func (*peopleDown) List(context.Context, string) ([]Person, error) {
	return nil, errors.New("the database is down")
}

// theCaller is the principal of the request's context, allowed everything.
type theCaller struct{}

func (theCaller) Who(ctx context.Context) (string, string, bool) {
	p, ok := identity.PrincipalFrom(ctx)
	return p.TenantID, p.ActorID, ok
}
func (theCaller) Allowed(context.Context, string, string, bool) bool { return true }

// 验收标准_阶段12 六 1 (V2.199): a person who cannot be recorded signs in all the same, and the log says so without the name.
func TestAPersonNotRecordedSignsInAllTheSame(t *testing.T) {
	var log bytes.Buffer
	store := &peopleDown{}
	mux := http.NewServeMux()
	uiRoutes{people: store, logger: slog.New(slog.NewTextHandler(&log, nil))}.RegisterHTTP(httpapi.NewRoutes(mux, theCaller{}))
	req := httptest.NewRequest("GET", "/v1/me", nil)
	req = req.WithContext(identity.WithPrincipal(req.Context(), identity.Principal{TenantID: "t-1", ActorID: "a-1", Name: "李朵", Roles: []string{"ops"}}))
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"actor_id":"a-1"`) || store.asked != 1 {
		t.Fatalf("/v1/me: %d %s, asked %d", res.Code, res.Body, store.asked)
	}
	if !strings.Contains(log.String(), "was not recorded") || !strings.Contains(log.String(), "a-1") || strings.Contains(log.String(), "李朵") {
		t.Fatalf("the log: %s", log.String())
	}
}
