package bootstrap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	airmodule "go.idp.xyz/idp-cargo/internal/contexts/air"
	bookmodule "go.idp.xyz/idp-cargo/internal/contexts/book"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	commodule "go.idp.xyz/idp-cargo/internal/contexts/com"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusmodule "go.idp.xyz/idp-cargo/internal/contexts/cus"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docmodule "go.idp.xyz/idp-cargo/internal/contexts/doc"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtmodule "go.idp.xyz/idp-cargo/internal/contexts/evt"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finmodule "go.idp.xyz/idp-cargo/internal/contexts/fin"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fulmodule "go.idp.xyz/idp-cargo/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	orgmodule "go.idp.xyz/idp-cargo/internal/contexts/org"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	phymodule "go.idp.xyz/idp-cargo/internal/contexts/phy"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	ratemodule "go.idp.xyz/idp-cargo/internal/contexts/rate"
	seamodule "go.idp.xyz/idp-cargo/internal/contexts/sea"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	transport "go.idp.xyz/idp-cargo/internal/transport/http"
)

// APIConfig configures the HTTP API: how bearer tokens are verified, the logger, and RATE's margin policy until the
// legal entities' commercial policy is configurable (the floor of a quote's margin and how far an overridden line may
// sell below its rated sell, in basis points).
//
// The identity platform's tokens are verified by Platform (V2.167; 验收标准_阶段9 二): an identity.JWKSVerifier.
// Development tokens, HS256-signed with TokenKey (32 bytes or more), naming TokenIssuer and TokenAudience and living 24
// hours at most, are taken beside it only when TokenKey is given (cargo-api -dev-tokens): for development, the trial and
// tests only.
type APIConfig struct {
	Platform identity.Verifier
	// RateLimit (V2.168) limits each tenant and actor, and each tenant; zero, none (tests, the trial)
	RateLimit          transport.RateLimit
	TokenKey           []byte
	TokenIssuer        string
	TokenAudience      string
	Logger             *slog.Logger
	MarginFloorBP      int
	RateCardDiscountBP int
	// Evidence is the evidence store (V2.161): a local directory or S3; nil, the uploads and downloads answer that it is
	// not configured and BOOK records evidence references as given
	Evidence evidence.Store
	// The web UI (V2.178, 验收标准_阶段11 九): UIDir is the built UI's directory (empty, none); UI is its login for
	// GET /ui-config; Docs serves the Swagger page at /docs (development only).
	UIDir string
	UI    UISettings
	Docs  bool
}

func (c APIConfig) devVerifier() identity.HS256Verifier {
	return identity.HS256Verifier{Key: c.TokenKey, Issuer: c.TokenIssuer, Audience: c.TokenAudience, Leeway: time.Minute}
}

// verifier is the identity platform's verifier, with development tokens beside it when a development key is given.
func (c APIConfig) verifier() identity.Verifier {
	v := identity.EitherVerifier{Platform: c.Platform}
	if len(c.TokenKey) > 0 {
		v.Dev = c.devVerifier()
	}
	return v
}

// ready is /readyz: the database answering and, with an identity platform, its keys read once (V2.197).
func (c APIConfig) ready(ping func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := ping(ctx); err != nil {
			return err
		}
		if v, ok := c.Platform.(interface{ Ready() error }); ok {
			return v.Ready()
		}
		return nil
	}
}

// API assembles the contexts the HTTP API serves, each authorized by the permissions of the request's verified
// principal (identity.Authorize), and answers the handler: RATE's catalogue, with ORG for RATE's party checks,
// SEA's ocean movements and container visits, with BOOK's bookings and FUL's plans, which SEA reads, and FIN's profit
// and cost review (V2.99), with FUL's and PHY's facts, which FIN reads; ORG's parties, legal entities, address books,
// contact transfer register and onboardings, with the platform's onboarding commands (V2.106); COM's orders and FUL's
// shipments (V2.107); PHY's consolidations, cargo lots and load executions (V2.107); BOOK's bookings and AIR's movements
// (V2.108); DOC's transport documents, carrier documents and dispatches (V2.108); FIN's policy, jobs,
// receivables, payables, credit and fapiao (V2.108); EVT's evidence and milestones, with what the other contexts hold,
// which the platform reads for it (V2.143).
func (p *Platform) API(cfg APIConfig) (http.Handler, error) {
	switch {
	case cfg.Platform == nil && len(cfg.TokenKey) == 0:
		return nil, errors.New("bootstrap: the API needs the identity platform's verifier, or development tokens' key")
	case len(cfg.TokenKey) > 0 && (len(cfg.TokenKey) < 32 || cfg.TokenIssuer == "" || cfg.TokenAudience == ""):
		return nil, errors.New("bootstrap: development tokens need a key of 32 bytes or more, an issuer and an audience")
	case cfg.MarginFloorBP < 0 || cfg.MarginFloorBP > 10_000 || cfg.RateCardDiscountBP < 0 || cfg.RateCardDiscountBP > 10_000:
		return nil, errors.New("bootstrap: the margin floor and rate card discount are 0 to 10,000 basis points")
	}
	evidenceDB, err := p.newDB()
	if err != nil {
		return nil, err
	}
	files := &EvidenceFiles{DB: evidenceDB, Store: cfg.Evidence} // V2.161
	m := margins{floor: cfg.MarginFloorBP, discount: cfg.RateCardDiscountBP}
	if cfg.Evidence != nil {
		m.evidence = files
	}
	c, err := p.contexts(m)
	if err != nil {
		return nil, err
	}
	org, rate, com, ful, phy, book, sea, air, fin, doc, evt, cases, cus := c.org, c.rate, c.com, c.ful, c.phy, c.book, c.sea, c.air, c.fin, c.doc, c.evt, c.cases, c.cus
	onboarding, err := NewOnboarding(org, fin, sea)
	if err != nil {
		return nil, err
	}
	oneStep, err := NewOneStep(phy, ful, air, sea, book, com, p.RunLocks())
	if err != nil {
		return nil, err
	}
	workbench, err := NewWorkbench(phy, ful, book, air, sea, doc, fin)
	if err != nil {
		return nil, err
	}
	workbench.WithCases(evt)
	workbench.WithCustoms(cus, com, ful)
	inboxDB, err := p.newDB()
	if err != nil {
		return nil, err
	}
	workbench.WithInbox(InboxStore{DB: inboxDB}) // the failed subscriptions (V2.158)
	workbench.WithDispatches(doc)                // the dispatches of unknown outcome (V2.159)
	workbench.WithPostings(fin)                  // the instructions waiting for an open month (V2.163)
	workbench.WithFapiao(fin)                    // the fapiao the provider refused (V2.165)
	ports, err := p.Locations()
	if err != nil {
		return nil, err
	}
	inbound := &Inbound{Store: InboundStore{DB: inboxDB}, Files: files, SEA: sea, AIR: air, PHY: phy, EVT: evt, BOOK: book, Ports: ports, Logger: cmp.Or(cfg.Logger, slog.Default())}
	workbench.WithInbound(inbound.Store) // the carriers' messages waiting (V2.170)
	people := People{DB: inboxDB}        // the names of the people who signed in (V2.199)
	personal := &PersonalData{DB: inboxDB, ORG: org, COM: com, SEA: sea, DOC: doc, People: people}
	workbench.WithPersonalData(personal, org) // the privacy staff's requests and the contacts kept of long archived parties (V2.172)
	openapi, err := OpenAPIDocument()
	if err != nil {
		return nil, err
	}
	reads := ReadLog{DB: inboxDB}
	readLog := func(ctx context.Context, tenant, actor, route string, items int) { // V2.168: the large reads (阶段9 三 3, 三之二)
		if err := reads.Record(ctx, tenant, actor, route, items); err != nil {
			cfg.Logger.ErrorContext(ctx, "the read log: a large read was not written; it is logged here only", "tenant_id", tenant, "actor_id", actor,
				"route", route, "items", items, "correlation_id", httpapi.CorrelationID(ctx), "error", err)
		}
	}
	locs, err := p.Locations()
	if err != nil {
		return nil, err
	}
	equip, err := p.Equipment()
	if err != nil {
		return nil, err
	}
	ui := uiRoutes{named: namedActions(APIRoutes()), locations: &locs, equipment: &equip, people: people, logger: cmp.Or(cfg.Logger, slog.Default())}
	open := map[string]http.Handler{"GET /ui-config": uiConfigHandler(cfg.UI, len(cfg.TokenKey) > 0)}
	if len(cfg.TokenKey) > 0 { // development sessions only where development tokens are taken
		open["POST /dev/sessions"] = devSessionsHandler(cfg)
	}
	return transport.NewHandler(transport.Config{Verifier: cfg.verifier(), Logger: cfg.Logger, Ready: cfg.ready(p.pool.Ping), OpenAPI: openapi,
		RateLimit: cfg.RateLimit, ReadLog: readLog, ReadsFrom: largeRead, ReadLogExempt: uiReadsExempt, Inbound: inbound, UIDir: cfg.UIDir,
		UIConnect: uiOrigin(cfg.UI), Docs: cfg.Docs,
		Open: open}, apiRegistrars(rate, sea, fin, org, com, ful, phy, book, air, doc, evt, cus, cases, onboarding, oneStep, workbench,
		evidenceRoutes{files: files, logger: cmp.Or(cfg.Logger, slog.Default())}, inboundRoutes{in: inbound}, personalDataRoutes{p: personal}, ui)...)
}

// APIServer is an http.Server for the API's handler with Cargo's timeouts; its requests run under base.
func APIServer(addr string, h http.Handler, logger *slog.Logger, base context.Context) *http.Server {
	return transport.Server(addr, h, logger, base)
}

// MintDevToken signs a development token the API configured with the same key, issuer and audience accepts, and
// checks that it does: never for production identities.
func MintDevToken(cfg APIConfig, tenant, actor string, permissions []string, ttl time.Duration) (string, error) {
	now := time.Now()
	token, err := identity.SignHS256(cfg.TokenKey, identity.Claims{Issuer: cfg.TokenIssuer, Audience: cfg.TokenAudience, Subject: actor,
		TenantID: tenant, Permissions: permissions, IssuedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix()})
	if err != nil {
		return "", err
	}
	if _, err = cfg.devVerifier().Verify(context.Background(), token); err != nil {
		return "", err
	}
	return token, nil
}

// permissions authorizes each context's actions by the principal's permissions: "<context>:<Action>".
type permissions struct{}

func (permissions) AuthorizeRoleApproval(ctx context.Context, tenant, actor, _, _ string) error {
	return identity.Authorize(ctx, "org", tenant, actor, "ApproveRole")
}

// onlyThePlatform refuses an action that the onboarding's own principal alone may take: a context without the platform's
// mark, which no token and no code outside this package can set, is refused whatever permissions its principal carries.
func onlyThePlatform(ctx context.Context, bc, action string) error {
	if ctx.Value(platformRecorder{}) == nil {
		return fmt.Errorf("%w: %s:%s is the platform's own, which no person holds: it is taken through the platform's onboarding, which no token can stand in for", identity.ErrDenied, bc, action)
	}
	return nil
}

// authorizeHeld authorizes the proposal of a change set held for an onboarding, in the consultant's own name, and its approval, in the
// owner's own name (V2.102, batch F): each needs the platform's mark, which only the onboarding's own calls carry, besides the
// person's own permission by name (the proposal's ConfigureSettings, the approval's ApproveSettings). So the onboarding alone holds a
// change set for an onboarding or approves one, and a person who holds ConfigureSettings cannot freeze a tenant's settings with a
// made-up onboarding.
func authorizeHeld(ctx context.Context, bc, tenant, actor, action, proposeAction, configure, approve string) error {
	if err := onlyThePlatform(ctx, bc, action); err != nil {
		return err
	}
	if action == proposeAction {
		return identity.AuthorizeNamed(ctx, bc, tenant, actor, configure)
	}
	return identity.AuthorizeNamed(ctx, bc, tenant, actor, approve)
}

// AuthorizePartyAction covers ORG's party actions. The actions of customer onboarding (V2.102), "org:ProposeOnboarding"
// (the implementation consultant's proposal), "org:ConfirmOnboarding" (the customer's owner's confirmation) and
// "org:RecordOnboardingModule" (the platform's record of what each module made of it), are granted by name only: "org:*"
// and "*" grant none, so that a general grant never lets a person choose how a customer's controls are set, confirm that
// choice or write its progress. ORG's commands for them run only under the platform's mark (V2.102, batch E): the only way
// in is the bootstrap's onboarding, which checks the plan and the consultant, and which checks the person's permission by
// name before it calls ORG. The record of a module's progress is held only by the principal the onboarding builds, which
// carries a mark no token can carry, so no person's role holds it.
func (permissions) AuthorizePartyAction(ctx context.Context, tenant, actor, action, _ string) error {
	switch action {
	case orgapi.ActionRecordContactTransferOutcome:
		// DOC's outcome of a dispatch (V2.159): the worker's alone, by name
		return identity.AuthorizeNamed(ctx, "org", tenant, actor, action)
	case orgapi.ActionReadPartyContacts, orgapi.ActionErasePartyContact, orgapi.ActionReadContactAccessLog, orgapi.ActionFindPersonalData:
		// a person's contact details, their erasure and the log of who read them (since V2.106): by name only, as a VGM
		// signatory's name, so that "org:*" and "*" include no one's personal data
		return identity.AuthorizeNamed(ctx, "org", tenant, actor, action)
	case orgapi.ActionRecordOnboardingModule, orgapi.ActionProposeOnboarding, orgapi.ActionConfirmOnboarding:
		if err := onlyThePlatform(ctx, "org", action); err != nil { // the principal the onboarding builds, not a person's token that carries the permission
			return err
		}
		return identity.AuthorizeNamed(ctx, "org", tenant, actor, action)
	}
	return identity.Authorize(ctx, "org", tenant, actor, action)
}

func (permissions) AuthorizeQuoteAction(ctx context.Context, tenant, actor, action, _ string) error {
	return identity.Authorize(ctx, "rate", tenant, actor, action)
}

func (permissions) AuthorizeOrderAction(ctx context.Context, tenant, actor, action, _ string) error {
	switch action {
	case comapi.ActionReadOrderContacts, comapi.ActionReadRestrictedOrderContacts, comapi.ActionEraseOrderContacts, comapi.ActionReadContactAccessLog,
		comapi.ActionFindPersonalData: // V2.172: where a person's details are, for a personal data request
		// an order's contacts, their erasure and the log of who read them (since V2.107): by name only, as ORG's
		return identity.AuthorizeNamed(ctx, "com", tenant, actor, action)
	}
	return identity.Authorize(ctx, "com", tenant, actor, action)
}

// AuthorizeShipmentAction covers FUL's actions. The record of one-step operations (V2.114), "ful:RecordExecutionOperation",
// is the platform's own, as the onboarding's record is ORG's: granted by name only, and only with the platform's mark,
// which the principal the one-step operations build for it carries and no token does.
func (permissions) AuthorizeShipmentAction(ctx context.Context, tenant, actor, action, _ string) error {
	switch action {
	case fulapi.ActionRecordExecutionOperation:
		if err := onlyThePlatform(ctx, "ful", action); err != nil {
			return err
		}
		return identity.AuthorizeNamed(ctx, "ful", tenant, actor, action)
	case fulapi.ActionAbandonOthersExecutionOperation: // a supervisor's, by name only (V2.116)
		return identity.AuthorizeNamed(ctx, "ful", tenant, actor, action)
	}
	return identity.Authorize(ctx, "ful", tenant, actor, action)
}

// AuthorizeConsolidationAction covers PHY's commands. PHY's settings (V2.120), "phy:ConfigureSettings" (propose and
// cancel a change of its tolerances) and "phy:ApproveSettings" (approve or refuse one), are granted by name only, as
// SEA's: a general grant ("phy:*", held by the warehouse staff) never lets a person change how PHY's checks weigh.
func (permissions) AuthorizeConsolidationAction(ctx context.Context, tenant, actor, action, _ string) error {
	switch action {
	case phyapi.ActionConfigureSettings, phyapi.ActionApproveSettings, phyapi.ActionRecordDangerousGoods: // V2.175: the dangerous goods acceptance
		return identity.AuthorizeNamed(ctx, "phy", tenant, actor, action)
	}
	return identity.Authorize(ctx, "phy", tenant, actor, action)
}

// AuthorizeDocAction covers DOC's commands and the two reads DOC authorizes itself (since V2.108, when DOC is first
// served). Approving one's own draft ("doc:ApproveOwnTransportDocument"), issuing over a credit hold
// ("doc:OverrideCreditCheck") and reading the records of contacts provided abroad ("doc:ReadProvisionRecords") are
// granted by name only: a general grant never lets a person relax a control or read whose contacts went abroad.
func (permissions) AuthorizeDocAction(ctx context.Context, tenant, actor, action, _ string) error {
	switch action {
	case docapi.ActionApproveOwnTransportDocument, docapi.ActionOverrideCreditCheck, docapi.ActionReadProvisionRecords, docapi.ActionFindPersonalData:
		return identity.AuthorizeNamed(ctx, "doc", tenant, actor, action)
	}
	return identity.Authorize(ctx, "doc", tenant, actor, action)
}

// AuthorizeAirAction covers AIR's commands (since V2.108, when AIR is first served).
func (permissions) AuthorizeAirAction(ctx context.Context, tenant, actor, action, _ string) error {
	return identity.Authorize(ctx, "air", tenant, actor, action)
}

func (permissions) AuthorizeBookingAction(ctx context.Context, tenant, actor, action, _ string) error {
	return identity.Authorize(ctx, "book", tenant, actor, action)
}

// AuthorizeCustomsAction covers CUS's commands (V2.148): "cus:OpenCustomsCase" and the case's, and recording or
// suspending a filing capability, "cus:ManageFilingCapability", granted by name only: the operator's "cus:*" never
// decides which brokers the tenant's data goes to.
func (permissions) AuthorizeCustomsAction(ctx context.Context, tenant, actor, action, _ string) error {
	switch action {
	case cusapi.ActionManageFilingCapability,
		// screening's compliance actions (V2.155, the owner's thirty-fifth decision 4): the compliance staff's alone
		cusapi.ActionImportScreeningList, cusapi.ActionVerifyScreeningList, cusapi.ActionReleaseScreeningHold, cusapi.ActionReviewScreeningHold,
		cusapi.ActionConfirmScreeningHit,
		// the screening gate (V2.156, the thirty-sixth decision 1): the compliance staff's alone
		cusapi.ActionManageScreeningGate:
		return identity.AuthorizeNamed(ctx, "cus", tenant, actor, action)
	}
	return identity.Authorize(ctx, "cus", tenant, actor, action)
}

// AuthorizeEvidenceAction covers EVT's commands (V2.143): "evt:RecordEvidence" and "evt:SupersedeEvidence", the cases'
// (V2.144), and EVT's settings (V2.145), "evt:ConfigureSettings" and "evt:ApproveSettings", granted by name only: the
// operator's "evt:*" never lets them change what the time checks warn of.
func (permissions) AuthorizeEvidenceAction(ctx context.Context, tenant, actor, action, _, _ string) error {
	switch action {
	case evtapi.ActionConfigureSettings, evtapi.ActionApproveSettings: // EVT's settings (V2.145): by name only, as PHY's
		return identity.AuthorizeNamed(ctx, "evt", tenant, actor, action)
	}
	return identity.Authorize(ctx, "evt", tenant, actor, action)
}

// AuthorizeSeaAction covers SEA's commands and the two reads SEA itself authorizes: a VGM signatory's name
// ("sea:ReadVgmSignatory") and the log of those reads ("sea:ReadVgmSignatoryAccess"). Those two are granted by name
// only: "sea:Read", "sea:*" and "*" grant neither, so that a general grant never includes a person's name kept
// apart (the owner's decision of 2026-11-18, with P4, P6 and P7). So are the three of SEA's settings (V2.100):
// "sea:ConfigureSettings" (propose and cancel a change), "sea:ApproveSettings" (approve one) and
// "sea:SuperviseCarrierConflicts" (release a carrier's contradiction under S1 SUPERVISOR_ONLY), so that a general grant
// never lets a person change how SEA's controls work, approve the change or release as a supervisor. That the approver
// is not the proposer is SEA's own rule, not a permission.
func (permissions) AuthorizeSeaAction(ctx context.Context, tenant, actor, action, _ string) error {
	switch action {
	case seaapi.ActionReadVgmSignatory, seaapi.ActionReadVgmSignatoryLog, seaapi.ActionConfigureSettings, seaapi.ActionApproveSettings, seaapi.ActionFindPersonalData,
		seaapi.ActionSuperviseCarrierConflicts, seaapi.ActionReviewSettingsExceptions: // the review of a self-approval (V2.102, batch F) is by name too
		return identity.AuthorizeNamed(ctx, "sea", tenant, actor, action)
	case seaapi.ActionProposeHeldSettings, seaapi.ActionApproveHeldSettings: // a change set held for an onboarding (V2.102, batch F)
		return authorizeHeld(ctx, "sea", tenant, actor, action, seaapi.ActionProposeHeldSettings, seaapi.ActionConfigureSettings, seaapi.ActionApproveSettings)
	case seaapi.ActionDeclareSingleAdministrator: // the platform's own (V2.102, batch E): by name, and only with the platform's mark
		if err := onlyThePlatform(ctx, "sea", action); err != nil {
			return err
		}
		return identity.AuthorizeNamed(ctx, "sea", tenant, actor, action)
	}
	return identity.Authorize(ctx, "sea", tenant, actor, action)
}

// AuthorizeFinAction covers FIN's commands. The two actions of the settings, "fin:ConfigureSettings" (propose and
// cancel a change) and "fin:ApproveSettings" (approve one), are granted by name only: "fin:*" and "*" grant neither, so
// that a general grant never lets a person change how FIN's controls work or approve the change, as with a VGM
// signatory's name above; so is "fin:DeclareSingleAdministrator" (V2.102), which only the platform's onboarding holds
// (it is granted only with the platform's mark, as "org:RecordOnboardingModule" is), and "fin:ReviewAfterTheFact" (V2.102, batch B), which marks a week of the after-the-fact review list reviewed, so
// that a general grant never lets a person sign off the weekly compensation of the LEAN profile. That the approver is
// not the proposer, and that the reviewer is neither the submitter nor the previewer of a line of the week, are FIN's
// own rules, not permissions.
func (permissions) AuthorizeFinAction(ctx context.Context, tenant, actor, action, _ string) error {
	if action == finapi.ActionProposeHeldSettings || action == finapi.ActionApproveHeldSettings { // a change set held for an onboarding (V2.102, batch F)
		return authorizeHeld(ctx, "fin", tenant, actor, action, finapi.ActionProposeHeldSettings, finapi.ActionConfigureSettings, finapi.ActionApproveSettings)
	}
	if action == finapi.ActionDeclareSingleAdministrator { // the platform's own (V2.102, batch E): by name, and only with the platform's mark
		if err := onlyThePlatform(ctx, "fin", action); err != nil {
			return err
		}
		return identity.AuthorizeNamed(ctx, "fin", tenant, actor, action)
	}
	if action == finapi.ActionOpenAccountingPeriod || action == finapi.ActionCloseAccountingPeriod || action == finapi.ActionSetPostingKey ||
		action == finapi.ActionGeneratePostingInstructions || action == finapi.ActionSendPostingInstruction || action == finapi.ActionAnswerPostingInstruction ||
		action == finapi.ActionReissuePostingInstruction {
		// V2.163 (验收标准_阶段8 十一): the finance manager's periods and keys, the worker's instructions; by name
		return identity.AuthorizeNamed(ctx, "fin", tenant, actor, action)
	}
	if action == finapi.ActionChangeRevenueRecognition || action == finapi.ActionReopenFreightJob || action == finapi.ActionRecordRevenueRecognition {
		// V2.162 (验收标准_阶段8 十): the finance manager's changes, and the departure's date the worker records; by name
		return identity.AuthorizeNamed(ctx, "fin", tenant, actor, action)
	}
	if action == finapi.ActionConfigureSettings || action == finapi.ActionApproveSettings || action == finapi.ActionReviewAfterTheFact ||
		action == finapi.ActionReviewSettingsExceptions || action == finapi.ActionApproveOwnCostVariance { // approving one's own variance (since V2.108)
		return identity.AuthorizeNamed(ctx, "fin", tenant, actor, action)
	}
	return identity.Authorize(ctx, "fin", tenant, actor, action)
}

// margins is RATE's margin and discount policy, one for every legal entity.
// margins are RATE's margin settings, and what else the contexts are assembled with: BOOK's evidence check (V2.161;
// nil, none).
type margins struct {
	floor, discount int
	evidence        bookapi.EvidenceStore
}

func (m margins) MarginFloorBP(context.Context, string, string) (int, error) { return m.floor, nil }
func (m margins) RateCardDiscountBP(context.Context, string, string) (int, error) {
	return m.discount, nil
}

// contexts are the contexts the API serves and the worker refreshes the exception cases with (since V2.146), each
// authorized by the principal of its caller's context (identity.Authorize), with the platform's sources of EVT and its
// exception cases.
type contexts struct {
	org     *orgmodule.Module
	rate    *ratemodule.Module
	com     *commodule.Module
	ful     *fulmodule.Module
	phy     *phymodule.Module
	book    *bookmodule.Module
	sea     *seamodule.Module
	air     *airmodule.Module
	fin     *finmodule.Module
	doc     *docmodule.Module
	evt     *evtmodule.Module
	sources *EVTSources
	cases   *ExceptionCases
	cus     *cusmodule.Module
}

// contexts assembles them; m is RATE's margin policy (none for the worker, which prices nothing).
func (p *Platform) contexts(m margins) (contexts, error) {
	org, err := p.ORG(permissions{})
	if err != nil {
		return contexts{}, err
	}
	rate, err := p.RATE(org, permissions{}, m)
	if err != nil {
		return contexts{}, err
	}
	com, err := p.COM(org, rate, permissions{})
	if err != nil {
		return contexts{}, err
	}
	ful, phy, err := p.FULAndPHY(com, permissions{}, permissions{})
	if err != nil {
		return contexts{}, err
	}
	var bookOpts []bookmodule.Option
	if m.evidence != nil {
		bookOpts = append(bookOpts, bookmodule.WithEvidence(m.evidence))
	}
	book, err := p.BOOK(org, permissions{}, bookOpts...)
	if err != nil {
		return contexts{}, err
	}
	var seaOpts []seamodule.Option
	if m.evidence != nil {
		seaOpts = append(seaOpts, seamodule.WithEvidence(m.evidence)) // V2.183's review, M3
	}
	sea, err := p.SEA(book, ful, permissions{}, seaOpts...)
	if err != nil {
		return contexts{}, err
	}
	air, err := p.AIR(book, ful, permissions{})
	if err != nil {
		return contexts{}, err
	}
	// FIN asks DOC for the house bill a debit note is on; DOC asks FIN for a customer's credit status before issuing.
	// FIN is made with DOC's snapshots unbound and they are bound once DOC is made (since V2.108).
	snapshots := &DocumentSnapshots{}
	fin, err := p.FIN(org, rate, ful, snapshots, phy, permissions{})
	if err != nil {
		return contexts{}, err
	}
	var docOpts []docmodule.Option
	if m.evidence != nil {
		docOpts = append(docOpts, docmodule.WithEvidence(m.evidence)) // V2.186, 十七 3
	}
	doc, err := p.DOC(air, sea, com, org, fin, permissions{}, docOpts...)
	if err != nil {
		return contexts{}, err
	}
	snapshots.Bind(doc)
	// CUS reads the shipment, its orders and the parties through the platform (V2.148)
	cusSources, err := NewCUSSources(ful, com, org, doc)
	if err != nil {
		return contexts{}, err
	}
	var cusOpts []cusmodule.Option
	if m.evidence != nil {
		cusOpts = append(cusOpts, cusmodule.WithEvidence(m.evidence)) // V2.192, 二十三 5
	}
	cus, err := p.CUS(cusSources.WithManifests(doc, org, phy, book), permissions{}, cusOpts...)
	if err != nil {
		return contexts{}, err
	}
	doc.WithReleaseSources(DOCReleaseSources{CUS: cus, FUL: ful, COM: com}) // the customs condition of a release case (V2.154)
	doc.WithScreeningGate(DOCScreeningGate{CUS: cus})                       // CUS's screening gate (V2.156)
	// EVT reads what the other contexts hold of a shipment or a consolidation through the platform (V2.143; CUS's, V2.151)
	sources, err := NewEVTSources(phy, ful, com, book, sea, doc, cus)
	if err != nil {
		return contexts{}, err
	}
	sources.WithFIN(fin) // FIN's charges settled and cost disputes (V2.164)
	evt, err := p.EVT(sources, permissions{})
	if err != nil {
		return contexts{}, err
	}
	cusSources.WithSettings(evt) // an air house manifest's time limit is EVT's setting (V2.153)
	cases, err := NewExceptionCases(sources, ful, evt, book)
	if err != nil {
		return contexts{}, err
	}
	return contexts{org: org, rate: rate, com: com, ful: ful, phy: phy, book: book, sea: sea, air: air, fin: fin, doc: doc, evt: evt, sources: sources,
		cases: cases, cus: cus}, nil
}

// IdentityPlatformFromEnv is the identity platform's verifier (V2.167; 验收标准_阶段9 二) when IDP_CARGO_OIDC_ISSUER is set: its
// tokens from that issuer for IDP_CARGO_OIDC_AUDIENCE, verified by the JWK set at IDP_CARGO_OIDC_JWKS_URL (https), the
// tenant and the roles from the claims IDP_CARGO_OIDC_TENANT_CLAIM and IDP_CARGO_OIDC_ROLES_CLAIM (tenant_id and roles by
// default), the roles' permissions from the policy file IDP_CARGO_POLICY_FILE or the platform's roles. Nil without one. The
// JWK set is read by readKeys, which reads it at once and then in the background until its ctx ends (验收标准_阶段9 二之二):
// the server runs it when it serves, nothing else.
func IdentityPlatformFromEnv(getenv func(string) string, logger *slog.Logger) (v identity.Verifier, readKeys func(context.Context), err error) {
	issuer := getenv("IDP_CARGO_OIDC_ISSUER")
	if issuer == "" {
		return nil, nil, nil
	}
	audience, jwks := getenv("IDP_CARGO_OIDC_AUDIENCE"), getenv("IDP_CARGO_OIDC_JWKS_URL")
	if audience == "" || !strings.HasPrefix(jwks, "https://") {
		return nil, nil, errors.New("the identity platform needs IDP_CARGO_OIDC_AUDIENCE and an https IDP_CARGO_OIDC_JWKS_URL")
	}
	policy := DefaultRolePolicy()
	if path := getenv("IDP_CARGO_POLICY_FILE"); path != "" {
		var err error
		if policy, err = LoadRolePolicy(path); err != nil {
			return nil, nil, err
		}
	}
	keys := &identity.HTTPJWKS{URL: jwks, Logger: logger}
	var mu sync.Mutex
	warned := map[string]time.Time{}
	return identity.JWKSVerifier{Issuer: issuer, Audience: audience, Keys: keys,
		TenantClaim: getenv("IDP_CARGO_OIDC_TENANT_CLAIM"), RolesClaim: getenv("IDP_CARGO_OIDC_ROLES_CLAIM"), Permissions: policy.Permissions,
		Unknown: func(actor string, roles []string) { // each role once an hour: platforms add their own roles to every token (L6)
			mu.Lock()
			defer mu.Unlock()
			now := time.Now()
			var fresh []string
			for _, r := range roles {
				if now.Sub(warned[r]) >= time.Hour {
					warned[r] = now
					fresh = append(fresh, r)
				}
			}
			if len(warned) > 1000 {
				clear(warned)
			}
			if len(fresh) > 0 {
				logger.Warn("a token named roles the role policy does not know; they give no permission (each logged once an hour)", "actor", actor, "roles", fresh)
			}
		}}, keys.Run, nil
}

// RateLimitFromEnv is the API's limits (V2.168; 验收标准_阶段9 三 1): IDP_CARGO_RATE_PER_ACTOR and IDP_CARGO_RATE_PER_TENANT,
// each "<per second>,<burst>", "0" for none; unset, 20 a second with bursts of 40 per tenant and actor, 200 with bursts of
// 400 per tenant.
func RateLimitFromEnv(getenv func(string) string) (transport.RateLimit, error) {
	parse := func(name string, def transport.Rate) (transport.Rate, error) {
		v := strings.TrimSpace(getenv(name))
		switch v {
		case "":
			return def, nil
		case "0":
			return transport.Rate{}, nil
		}
		rate, burst, ok := strings.Cut(v, ",")
		r, err1 := strconv.ParseFloat(strings.TrimSpace(rate), 64)
		b, err2 := strconv.Atoi(strings.TrimSpace(burst))
		// a finite rate from 0.01 to a million a second (the review's L1: NaN, Inf or 1e-12 would turn the limit off)
		if !ok || err1 != nil || err2 != nil || !(r >= 0.01 && r <= 1e6) || b < 1 || b > 1e6 {
			return transport.Rate{}, fmt.Errorf("%s is \"<per second>,<burst>\" or \"0\", not %q", name, v)
		}
		return transport.Rate{PerSecond: r, Burst: b}, nil
	}
	actor, err := parse("IDP_CARGO_RATE_PER_ACTOR", transport.Rate{PerSecond: 20, Burst: 40})
	if err != nil {
		return transport.RateLimit{}, err
	}
	tenant, err := parse("IDP_CARGO_RATE_PER_TENANT", transport.Rate{PerSecond: 200, Burst: 400})
	return transport.RateLimit{PerActor: actor, PerTenant: tenant}, err
}
