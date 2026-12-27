package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"
	"go.idp.xyz/idp-cargo/internal/reference/equipment"
	"go.idp.xyz/idp-cargo/internal/reference/locations"
)

// What the web UI needs of the API beyond the contexts' routes (V2.178, 验收标准_阶段11_界面.md 三 1–6 and 九):
//   - GET /ui-config, without a token: how the UI logs in (the identity platform's issuer, audience, the UI's public
//     client and scopes) and whether the development login is open;
//   - POST /dev/sessions, only with development tokens and only from this machine: a development token for a tenant,
//     a person and roles, for the trial and the browser tests;
//   - GET /v1/me: who the token is, with the role names, the permissions, and the actions granted by name only, which
//     the wildcards do not grant, so that the UI decides as the server does which menus and buttons to show;
//   - GET /v1/enumerations: the values of the to-dos' modules, kinds, severities and statuses and the roles, in
//     Chinese and English, so that the UI does not hard-code them;
//   - GET /v1/reference/...: the current editions' locations (a typeahead), currencies, units, container and ULD types
//     and countries.
// None of these grants anything: the contexts check every command and query as before.

// UISettings is what GET /ui-config answers of the login: the identity platform's issuer and audience, the UI's
// public client and its scopes (IDP_CARGO_UI_OIDC_CLIENT_ID, IDP_CARGO_UI_OIDC_SCOPES). Without a client the UI has no
// platform login.
type UISettings struct {
	Issuer, Audience, ClientID string
	Scopes                     []string
	// Connect are other origins the login connects to (its token endpoint elsewhere than the issuer)
	Connect []string
}

// connectOrigin is an origin IDP_CARGO_UI_CONNECT_SRC may name: a scheme, a host and a port, nothing more (the recheck's
// N4: the value goes into the pages' CSP).
var connectOrigin = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?$`)

// UISettingsFromEnv reads the UI's login: the platform's issuer and audience as the API reads them, the UI's client and
// scopes ("openid profile" unless set), and the other origins its login connects to, each scheme://host[:port].
func UISettingsFromEnv(getenv func(string) string) (UISettings, error) {
	s := UISettings{Issuer: getenv("IDP_CARGO_OIDC_ISSUER"), Audience: getenv("IDP_CARGO_OIDC_AUDIENCE"), ClientID: getenv("IDP_CARGO_UI_OIDC_CLIENT_ID"),
		Connect: strings.Fields(getenv("IDP_CARGO_UI_CONNECT_SRC"))}
	s.Scopes = strings.Fields(getenv("IDP_CARGO_UI_OIDC_SCOPES"))
	if len(s.Scopes) == 0 {
		s.Scopes = []string{"openid", "profile"}
	}
	for _, o := range s.Connect {
		if !connectOrigin.MatchString(o) {
			return UISettings{}, fmt.Errorf("IDP_CARGO_UI_CONNECT_SRC: %q is not an origin scheme://host[:port]", o)
		}
	}
	return s, nil
}

// UIConfig is the answer of GET /ui-config.
type UIConfig struct {
	OIDC       *UIOIDC `json:"oidc"`
	DevLogin   bool    `json:"dev_login"`
	APIVersion string  `json:"api_version"`
}

// UIOIDC is the identity platform's login for the UI's public client (authorization code with PKCE).
type UIOIDC struct {
	Issuer   string   `json:"issuer"`
	ClientID string   `json:"client_id"`
	Audience string   `json:"audience"`
	Scopes   []string `json:"scopes"`
}

func uiConfigHandler(s UISettings, devLogin bool) http.Handler {
	out := UIConfig{DevLogin: devLogin, APIVersion: APIVersion}
	if s.Issuer != "" && s.ClientID != "" {
		out.OIDC = &UIOIDC{Issuer: s.Issuer, ClientID: s.ClientID, Audience: s.Audience, Scopes: s.Scopes}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpapi.WriteJSON(w, http.StatusOK, out)
	})
}

// uiOrigin answers the origins the UI's pages connect to for the login: the identity platform's issuer's, and any
// other its endpoints use (IDP_CARGO_UI_CONNECT_SRC, V2.178's review, L1).
func uiOrigin(s UISettings) []string {
	if s.Issuer == "" || s.ClientID == "" {
		return nil
	}
	return append(issuerOrigin(s), s.Connect...)
}

func issuerOrigin(s UISettings) []string {
	scheme, rest, ok := strings.Cut(s.Issuer, "://")
	if !ok {
		return nil
	}
	host, _, _ := strings.Cut(rest, "/")
	return []string{scheme + "://" + host}
}

// devSessionTTL is how long a development session's token lives.
const devSessionTTL = 8 * time.Hour

// DevSession is the request of POST /dev/sessions: a tenant, a person and roles of roles.go.
type DevSession struct {
	TenantID string   `json:"tenant_id"`
	ActorID  string   `json:"actor_id"`
	Name     string   `json:"name"`
	Roles    []string `json:"roles"`
}

// DevSessionToken is its answer.
type DevSessionToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// devSessionsHandler mints development tokens for a person with roles: only when the API takes development tokens,
// and only for a request from this machine (the trial serves 127.0.0.1); each session is logged.
func devSessionsHandler(cfg APIConfig) http.Handler {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if why := devSessionRefused(r); why != "" {
			httpapi.WriteProblem(w, r, http.StatusForbidden, "FORBIDDEN", "development sessions are opened from this machine only: "+why)
			return
		}
		if ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || ct != "application/json" {
			httpapi.WriteProblem(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "application/json")
			return
		}
		var in DevSession
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || dec.Decode(&struct{}{}) != io.EOF {
			httpapi.WriteProblem(w, r, http.StatusBadRequest, "MALFORMED_REQUEST", "one JSON object: tenant_id, actor_id, roles, name")
			return
		}
		var roles []string // each once, in the order given
		for _, role := range in.Roles {
			if !slices.Contains(roles, role) {
				roles = append(roles, role)
			}
		}
		in.Roles = roles
		if len(in.Roles) == 0 {
			httpapi.WriteProblem(w, r, http.StatusUnprocessableEntity, "DEV_SESSION_ROLES", fmt.Sprintf("name at least one role of %v", RoleNames()))
			return
		}
		perms, err := RolePermissions(in.Roles, nil)
		if err != nil {
			httpapi.WriteProblem(w, r, http.StatusUnprocessableEntity, "DEV_SESSION_ROLES", err.Error())
			return
		}
		token, exp, err := mintDevSession(cfg, in, perms, devSessionTTL)
		if err != nil {
			httpapi.WriteProblem(w, r, http.StatusUnprocessableEntity, "DEV_SESSION", err.Error())
			return
		}
		logger.WarnContext(r.Context(), "development session opened", "tenant_id", in.TenantID, "actor_id", in.ActorID, "roles", in.Roles)
		httpapi.WriteJSON(w, http.StatusCreated, DevSessionToken{Token: token, ExpiresAt: exp})
	})
}

// MintDevSession signs a development token for a person with roles (their permissions, the role names and the name
// for the UI), and checks it verifies: cargo-api -mint-token -role and POST /dev/sessions.
func MintDevSession(cfg APIConfig, tenant, actor, name string, roles []string, ttl time.Duration) (string, time.Time, error) {
	perms, err := RolePermissions(roles, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	return mintDevSession(cfg, DevSession{TenantID: tenant, ActorID: actor, Name: name, Roles: roles}, perms, ttl)
}

// devSessionRefused answers why a request may not open a development session, or "" (V2.178's review, M2): it comes
// from this machine's own address, not through a proxy (no forwarding header), to a loopback host name (no DNS
// rebinding), and, from a browser, from a page of this machine (Origin, Sec-Fetch-Site).
func devSessionRefused(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return "the address"
	}
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Via"} {
		if r.Header.Get(h) != "" {
			return "a forwarded request"
		}
	}
	if !loopbackHost(r.Host) {
		return "the host"
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || !loopbackHost(u.Host) {
			return "the origin"
		}
	}
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
		return "a cross-site request"
	}
	return ""
}

// loopbackHost reports whether a host (with or without a port) names this machine.
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// mintDevSession signs a development token carrying the roles and the name, and checks it verifies.
func mintDevSession(cfg APIConfig, s DevSession, perms []string, ttl time.Duration) (string, time.Time, error) {
	now := time.Now()
	exp := now.Add(ttl)
	token, err := identity.SignHS256(cfg.TokenKey, identity.Claims{Issuer: cfg.TokenIssuer, Audience: cfg.TokenAudience, Subject: s.ActorID,
		TenantID: s.TenantID, Permissions: perms, IssuedAt: now.Unix(), ExpiresAt: exp.Unix(), Roles: s.Roles, Name: s.Name})
	if err != nil {
		return "", time.Time{}, err
	}
	if _, err = cfg.devVerifier().Verify(context.Background(), token); err != nil {
		return "", time.Time{}, err
	}
	return token, exp.UTC().Truncate(time.Second), nil
}

// Me is the answer of GET /v1/me.
type Me struct {
	TenantID    string
	ActorID     string
	Name        string
	Roles       []string
	Permissions []string
	// NamedActions are the actions granted by name only: "<context>:<Action>" itself grants one, "<context>:*" and
	// "*" do not.
	NamedActions []string
	ExpiresAt    time.Time
	ServerTime   time.Time
}

// GetMe is the query of GET /v1/me.
type GetMe struct {
	TenantID string
	ActorID  string
}

// uiReadsExempt are the UI's reads the large-read log leaves out (V2.178's review, M3): they answer no one's personal
// data, only the caller's own token (/v1/me), the enumerations and the reference data.
var uiReadsExempt = []string{"/v1/me", "/v1/people", "/v1/enumerations", "/v1/reference/"}

// namedOnlyActions are the actions the contexts' authorizers (api.go) grant by name only: "<context>:*" and "*" do
// not grant them (V2.178's review, M1). A test probes the authorizers with every action constant and keeps this list
// exactly theirs.
var namedOnlyActions = []string{
	"com:EraseOrderContacts", "com:FindPersonalData", "com:ReadContactAccessLog", "com:ReadOrderContacts", "com:ReadRestrictedOrderContacts",
	"cus:ConfirmScreeningHit", "cus:ImportScreeningList", "cus:ManageFilingCapability", "cus:ManageScreeningGate", "cus:ReleaseScreeningHold",
	"cus:ReviewScreeningRelease", "cus:VerifyScreeningList",
	"doc:ApproveOwnTransportDocument", "doc:FindPersonalData", "doc:OverrideCreditCheck", "doc:ReadProvisionRecords",
	"evt:ApproveSettings", "evt:ConfigureSettings",
	"fin:AnswerPostingInstruction", "fin:ApproveOwnCostVariance", "fin:ApproveSettings", "fin:ChangeRevenueRecognition", "fin:CloseAccountingPeriod",
	"fin:ConfigureSettings", "fin:GeneratePostingInstructions", "fin:OpenAccountingPeriod", "fin:RecordRevenueRecognition", "fin:ReissuePostingInstruction",
	"fin:ReopenFreightJob", "fin:ReviewAfterTheFact", "fin:ReviewSettingsExceptions", "fin:SendPostingInstruction", "fin:SetPostingKey",
	"ful:AbandonOthersExecutionOperation",
	"org:ErasePartyContact", "org:FindPersonalData", "org:ReadContactAccessLog", "org:ReadPartyContacts", "org:RecordContactTransferOutcome",
	"phy:ApproveSettings", "phy:ConfigureSettings", "phy:RecordDangerousGoods",
	"sea:ApproveSettings", "sea:ConfigureSettings", "sea:FindPersonalData", "sea:ReadVgmSignatory", "sea:ReadVgmSignatoryAccess",
	"sea:ReviewSettingsExceptions", "sea:SuperviseCarrierConflicts",
}

// namedActions answers the actions granted by name only: the authorizers' (namedOnlyActions) and the route table's
// by-name routes, each "<context>:<Action>" once, sorted. A platform route names its action with its context already
// ("org:ManageInboundConnections").
func namedActions(ops []httpapi.Op) []string {
	out := slices.Clone(namedOnlyActions)
	for _, op := range ops {
		if !op.Named || op.Action == "" {
			continue
		}
		if strings.Contains(op.Action, ":") {
			out = append(out, op.Action)
		} else {
			out = append(out, op.Context+":"+op.Action)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// uiRoutes are the UI's routes under /v1: who am I, the enumerations and the reference data.
type uiRoutes struct {
	named     []string
	locations *locations.Directory
	equipment *equipment.Directory
	people    peopleStore // V2.199
	logger    *slog.Logger
	now       func() time.Time
}

// peopleStore keeps the people who signed in, by their names.
type peopleStore interface {
	Seen(ctx context.Context, who identity.Principal) error
	List(ctx context.Context, tenant string) ([]Person, error)
}

// seen records who asks who it is; a failure is logged and keeps nobody out.
func (u uiRoutes) seen(ctx context.Context, p identity.Principal) {
	if u.people == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := u.people.Seen(ctx, p); err != nil && u.logger != nil {
		u.logger.ErrorContext(ctx, "the person who signed in was not recorded: others see the id for the name", "tenant_id", p.TenantID,
			"actor_id", p.ActorID, "correlation_id", httpapi.CorrelationID(ctx), "error", err)
	}
}

// errReferenceQuery is a reference query out of bounds.
var errReferenceQuery = errors.New("reference: REFERENCE_QUERY: the text is 1 to 64 characters and the limit 1 to 50")

var uiKinds = httpapi.Errors{Rejected: errReferenceQuery}

// SearchLocations is the query of GET /v1/reference/locations.
type SearchLocations struct {
	TenantID string
	ActorID  string
	Q        string
	Limit    int
}

// ReferenceList is a list of codes, such as the countries.
type ReferenceList struct{ Items []string }

// Currency is a currency the kernel knows, with its ISO 4217 minor digits.
type Currency struct {
	Code        string
	MinorDigits int
}

// Unit is a unit of measure the contexts use (UN/ECE Recommendation 20), with what it measures.
type Unit struct {
	Code     string
	Measures string
	ZH, EN   string
}

// units are the units of measure the contexts use; a test checks each is in the code.
var units = []Unit{
	{"GRM", "WEIGHT", "克", "gram"}, {"KGM", "WEIGHT", "千克", "kilogram"}, {"TNE", "WEIGHT", "吨", "tonne"}, {"LBR", "WEIGHT", "磅", "pound"},
	{"ONZ", "WEIGHT", "盎司", "ounce"}, {"CMQ", "VOLUME", "立方厘米", "cubic centimetre"}, {"DMQ", "VOLUME", "立方分米", "cubic decimetre"},
	{"MTQ", "VOLUME", "立方米", "cubic metre"}, {"FTQ", "VOLUME", "立方英尺", "cubic foot"}, {"LTR", "VOLUME", "升", "litre"},
	{"PCS", "COUNT", "件", "piece"},
}

func (u uiRoutes) RegisterHTTP(r *httpapi.Routes) {
	op := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "GET", Path: path, Context: "platform", Calls: calls, Summary: summary, ContextChecks: true}
	}
	httpapi.Query(r, uiKinds, op("/v1/me", "GetMe", "Who the token is: tenant, person, role names, permissions and the actions granted by name only (the UI's menus and buttons; the server still checks each call)"),
		func(ctx context.Context, _ GetMe) (Me, error) {
			p, _ := identity.PrincipalFrom(ctx)
			u.seen(ctx, p)
			now := time.Now
			if u.now != nil {
				now = u.now
			}
			return Me{TenantID: p.TenantID, ActorID: p.ActorID, Name: p.Name, Roles: slices.Clone(p.Roles), Permissions: slices.Clone(p.Permissions),
				NamedActions: u.named, ExpiresAt: p.ExpiresAt, ServerTime: now().UTC()}, nil
		})
	httpapi.Query(r, uiKinds, op("/v1/people", "ListPeople", "The tenant's people who signed in: the name to show for an actor_id, the roles, and whether seen in the last 90 days; those seen last first"),
		func(ctx context.Context, q ListPeople) ([]Person, error) { return u.people.List(ctx, q.TenantID) })
	httpapi.Query(r, uiKinds, op("/v1/enumerations", "ListEnumerations", "The values of the to-dos' modules, kinds, severities and statuses and the roles, in Chinese and English"),
		func(context.Context, GetMe) (Enumerations, error) { return enumerations(), nil })
	httpapi.Query(r, uiKinds, op("/v1/reference/locations", "SearchLocations", "Locations of the current edition whose UN/LOCODE or IATA airport code or name starts with q (1-64 characters), best first; limit 1-50, 20 by default"),
		func(ctx context.Context, q SearchLocations) ([]refapi.Location, error) {
			q.Q = strings.TrimSpace(q.Q)
			if q.Limit == 0 {
				q.Limit = 20
			}
			if n := len([]rune(q.Q)); n < 1 || n > 64 || q.Limit < 1 || q.Limit > 50 {
				return nil, errReferenceQuery
			}
			return u.locations.SearchLocations(ctx, q.Q, q.Limit)
		})
	httpapi.Query(r, uiKinds, op("/v1/reference/countries", "ListCountries", "The country codes of the current edition's locations"),
		func(ctx context.Context, _ GetMe) (ReferenceList, error) {
			c, err := u.locations.Countries(ctx)
			return ReferenceList{Items: c}, err
		})
	httpapi.Query(r, uiKinds, op("/v1/reference/currencies", "ListCurrencies", "The currencies the kernel knows, with their ISO 4217 minor digits"),
		func(context.Context, GetMe) ([]Currency, error) {
			var out []Currency
			for _, c := range kernel.Currencies() {
				d, _ := kernel.MinorDigits(c)
				out = append(out, Currency{Code: string(c), MinorDigits: d})
			}
			return out, nil
		})
	httpapi.Query(r, uiKinds, op("/v1/reference/units", "ListUnits", "The units of measure the contexts use (UN/ECE Recommendation 20)"),
		func(context.Context, GetMe) ([]Unit, error) { return slices.Clone(units), nil })
	httpapi.Query(r, uiKinds, op("/v1/reference/container-types", "ListContainerTypes", "The current edition's ISO 6346 container size-types"),
		func(ctx context.Context, _ GetMe) ([]refapi.ContainerType, error) {
			return u.equipment.ListContainerTypes(ctx)
		})
	httpapi.Query(r, uiKinds, op("/v1/reference/uld-types", "ListULDTypes", "The current edition's IATA ULD types, without their figures"),
		func(ctx context.Context, _ GetMe) ([]refapi.ULDType, error) { return u.equipment.ListULDTypes(ctx) })
}
