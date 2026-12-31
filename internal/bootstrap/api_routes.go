package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"go.idp.xyz/idp-cargo/internal/contexts/air"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	"go.idp.xyz/idp-cargo/internal/contexts/book"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/contexts/com"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus"
	"go.idp.xyz/idp-cargo/internal/contexts/doc"
	"go.idp.xyz/idp-cargo/internal/contexts/evt"
	"go.idp.xyz/idp-cargo/internal/contexts/fin"
	"go.idp.xyz/idp-cargo/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/org"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/rate"
	"go.idp.xyz/idp-cargo/internal/contexts/sea"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	transport "go.idp.xyz/idp-cargo/internal/transport/http"
)

// The API's route table (since V2.106): every context's routes and the platform's own. APIRoutes answers it without a
// database, for the OpenAPI document (cmd/cargo-openapi, contracts/openapi/cargo.json) and its test.

// apiRegistrars are the registrars the API serves, in the order they register.
func apiRegistrars(r *rate.Module, s *sea.Module, f *fin.Module, o *org.Module, c *com.Module, u *ful.Module, y *phy.Module,
	b *book.Module, a *air.Module, d *doc.Module, e *evt.Module, k *cus.Module, cases *ExceptionCases, onboarding *Onboarding, oneStep *OneStep,
	workbench *Workbench, files evidenceRoutes, inbound inboundRoutes, personal personalDataRoutes, ui uiRoutes) []transport.Registrar {
	return []transport.Registrar{r, s, f, o, c, u, y, b, a, d, e, k, platformRoutes{onboarding}, oneStepRoutes{oneStep}, workbenchRoutes{workbench},
		exceptionCaseRoutes{cases}, files, inbound, personal, ui}
}

// APIRoutes answers the API's route table.
func APIRoutes() []httpapi.Op {
	return transport.Table(apiRegistrars(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, evidenceRoutes{}, inboundRoutes{in: &Inbound{}}, personalDataRoutes{p: &PersonalData{}}, uiRoutes{})...)
}

// platformRoutes are the routes of what only the platform composes: a customer's onboarding, which ORG records and FIN
// and SEA apply (V2.102). Each checks the person's own permissions by name before it calls a module.
type platformRoutes struct{ o *Onboarding }

// onboardingCodes are the business codes of the onboarding's own refusals, and the status each is answered with.
var onboardingCodes = []struct {
	err  error
	kind error
	code string
}{
	{ErrOnboardingIncomplete, orgapi.ErrConflict, "ONBOARDING_INCOMPLETE"}, // recorded; the same command sent again completes it
	{ErrOnboardingBlocked, orgapi.ErrRejected, "ONBOARDING_BLOCKED"},
	{ErrOnboardingBuild, orgapi.ErrRejected, "ONBOARDING_BUILD_DIFFERS"},
	{ErrOnboardingHeld, orgapi.ErrRejected, "ONBOARDING_HELD_CHANGE_SET"},
	{ErrInvalidActor, orgapi.ErrRejected, "ONBOARDING_INVALID_ACTOR"},
}

// onboardingError gives an onboarding refusal its status and business code; ORG's, FIN's and SEA's own errors keep theirs.
func onboardingError(err error) error {
	for _, c := range onboardingCodes {
		if errors.Is(err, c.err) {
			return fmt.Errorf("%w: %w", c.kind, errors.New("bootstrap: "+c.code+": "+err.Error()))
		}
	}
	return err
}

func platform[C, R any](call func(context.Context, C) (R, error)) func(context.Context, C) (R, error) {
	return func(ctx context.Context, c C) (R, error) {
		out, err := call(ctx, c)
		return out, onboardingError(err)
	}
}

func (p platformRoutes) RegisterHTTP(r *httpapi.Routes) {
	op := func(path, calls, action, summary string) httpapi.Op {
		return httpapi.Op{Path: path, Context: "org", Calls: calls, Action: action, Named: true, Summary: summary}
	}
	propose := op("/v1/onboardings", "ProposeOnboarding", orgapi.ActionProposeOnboarding,
		"The implementation consultant proposes a customer's onboarding: org:ProposeOnboarding, fin:ConfigureSettings and sea:ConfigureSettings by name")
	propose.Status = http.StatusCreated
	propose.Deny = []string{"plan"} // resolved here from the profile and the overrides
	httpapi.Command(r, orgKinds, propose, platform(p.o.ProposeOnboarding))
	httpapi.Command(r, orgKinds, op("/v1/onboardings/{onboarding_id}/confirm", "ConfirmOnboarding", orgapi.ActionConfirmOnboarding,
		"The customer's owner confirms the plan by its SHA-256: org:ConfirmOnboarding, fin:ApproveSettings and sea:ApproveSettings by name"), platform(p.o.ConfirmOnboarding))
	httpapi.Command(r, orgKinds, op("/v1/onboardings/{onboarding_id}/withdraw", "WithdrawOnboarding", orgapi.ActionProposeOnboarding,
		"The consultant who proposed it, or the owner, withdraws an onboarding that waits"), platform(p.o.WithdrawOnboarding))
	httpapi.Query(r, orgKinds, httpapi.Op{Method: "GET", Path: "/v1/onboarding-profiles", Context: "platform", Calls: "ListOnboardingProfiles", Action: "org:" + orgapi.ActionReadOnboarding, ContextChecks: true,
		Summary: "The profiles an onboarding is proposed with, STANDARD, STRICT and LEAN, and the value of every item in each (V2.195): org:ReadOnboarding"},
		func(ctx context.Context, _ ListOnboardingProfiles) (OnboardingProfiles, error) {
			// the platform's own answer under ORG's permission: the same as the onboardings' reads
			if p, ok := identity.PrincipalFrom(ctx); !ok || !identity.Allowed(p, "org", orgapi.ActionReadOnboarding) {
				return OnboardingProfiles{}, fmt.Errorf("%w: org:%s", orgapi.ErrUnauthorized, orgapi.ActionReadOnboarding)
			}
			return OnboardingProfiles{Items: SettingsProfiles()}, nil
		})
}

// oneStepRoutes are the platform's one-step operations (V2.114). The request's Idempotency-Key is the operation's id:
// sent again, the same request finishes it, and so does its resume, from the request FUL keeps (V2.189). The answer is the operation's record, DONE or STOPPED at a step with the
// module's refusal; FUL answers the records (GET /v1/operations) and their abandonment.
type oneStepRoutes struct{ o *OneStep }

func (p oneStepRoutes) RegisterHTTP(r *httpapi.Routes) {
	op := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Path: path, Context: "platform", Calls: calls, Summary: summary}
	}
	httpapi.Command(r, fulKinds, op("/v1/operations/attach-house", "AttachHouseInOneStep",
		"Attach a house in one step: PHY attaches it, FUL records it, AIR or SEA associates its house bill; each step needs its own permission"), oneStep(p.o, (*OneStep).AttachHouse))
	httpapi.Command(r, fulKinds, op("/v1/operations/change-consolidation", "ChangeConsolidationInOneStep",
		"Move a house to another consolidation in one step, its house bill number kept; each step needs its own permission"), oneStep(p.o, (*OneStep).ChangeConsolidation))
	httpapi.Command(r, fulKinds, op("/v1/operations/follow-booking-change", "FollowBookingChangeInOneStep",
		"Record the carrier's change of a booking and follow it: BOOK, then AIR or SEA, then FUL for every house; each step needs its own permission"), oneStep(p.o, (*OneStep).FollowBookingChange))
	httpapi.Command(r, fulKinds, op("/v1/operations/release-booking-from-master", "ReleaseBookingInOneStep",
		"Release a booking from its consolidation's master: AIR takes it off the movement, then BOOK withdraws its shared MAWB number (V2.129)"),
		oneStep(p.o, (*OneStep).ReleaseBooking))
	httpapi.Command(r, fulKinds, op("/v1/operations/short-ship", "ShortShipInOneStep",
		"Short-ship a house before the tender in one step: it keeps the pieces that stay, the rest becomes a shipment of its own attached to another consolidation"),
		oneStep(p.o, (*OneStep).ShortShip))
	httpapi.Command(r, fulKinds, op("/v1/operations/replan-offloaded", "ReplanOffloadedInOneStep",
		"Re-plan the pieces the airline offloaded on another master in one step, once taken back: the house keeps what flew, the offload is accepted"),
		oneStep(p.o, (*OneStep).ReplanOffloaded))
	httpapi.Command(r, fulKinds, op("/v1/operations/{operation_id}/resume", "ResumeOperation",
		"Go on with a one-step operation from the request it keeps (V2.189), from the step it waits at: whoever asked for it, from any device; each step needs its own permission"),
		oneStep(p.o, (*OneStep).Resume))
}

// oneStep calls a one-step operation and answers its refusals with FUL's kinds: its own, and those of the modules it
// read while it planned the steps (a consolidation or booking not found, a read refused).
func oneStep[C any](o *OneStep, call func(*OneStep, context.Context, C) (fulapi.ExecutionOperation, error)) func(context.Context, C) (fulapi.ExecutionOperation, error) {
	return func(ctx context.Context, c C) (fulapi.ExecutionOperation, error) {
		out, err := call(o, ctx, c)
		return out, asFULKind(err)
	}
}

// asFULKind gives an error FUL's kind: one of FUL's stays, another module's kind becomes FUL's of the same name, and a
// one-step refusal of the request is a rejection.
func asFULKind(err error) error {
	if err == nil {
		return nil
	}
	for _, k := range []error{fulapi.ErrNotFound, fulapi.ErrRejected, fulapi.ErrConflict, fulapi.ErrIdempotencyConflict, fulapi.ErrUnauthorized, fulapi.ErrUnauthenticated} {
		if errors.Is(err, k) {
			return err
		}
	}
	for _, m := range []struct {
		to   error
		from []error
	}{
		{fulapi.ErrNotFound, []error{phyapi.ErrNotFound, airapi.ErrNotFound, seaapi.ErrNotFound, bookapi.ErrNotFound, comapi.ErrNotFound}},
		{fulapi.ErrRejected, []error{phyapi.ErrRejected, airapi.ErrRejected, seaapi.ErrRejected, bookapi.ErrRejected, comapi.ErrRejected, ErrOneStepRequest, ErrOneStepNoRequest}},
		{fulapi.ErrConflict, []error{phyapi.ErrConflict, airapi.ErrConflict, seaapi.ErrConflict, bookapi.ErrConflict, comapi.ErrConflict}},
		{fulapi.ErrUnauthorized, []error{phyapi.ErrUnauthorized, airapi.ErrUnauthorized, seaapi.ErrUnauthorized, bookapi.ErrUnauthorized, comapi.ErrUnauthorized}},
		{fulapi.ErrUnauthenticated, []error{phyapi.ErrUnauthenticated, airapi.ErrUnauthenticated, seaapi.ErrUnauthenticated, bookapi.ErrUnauthenticated, comapi.ErrUnauthenticated}},
	} {
		for _, k := range m.from {
			if errors.Is(err, k) {
				return fmt.Errorf("%w: %w", m.to, err)
			}
		}
	}
	return err
}

// workbenchRoutes are the consolidation workbench and the cross-module to-do list (V2.116): read-only, composed by the
// platform from the modules' own queries; each checks the person's Read of every module it shows and leaves out the
// parts the person may not read.
type workbenchRoutes struct{ w *Workbench }

func (p workbenchRoutes) RegisterHTTP(r *httpapi.Routes) {
	op := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "GET", Path: path, Context: "platform", Calls: calls, Summary: summary, ContextChecks: true}
	}
	httpapi.Query(r, fulKinds, op("/v1/consolidations/{consolidation_id}/workbench", "GetConsolidationWorkbench",
		"A consolidation's workbench: each house's pieces planned, loaded, departed, offloaded; bookings and capacity; discrepancies; movement and documents; cost pool; to-dos"),
		func(ctx context.Context, q GetConsolidationWorkbench) (ConsolidationWorkbench, error) {
			out, err := p.w.GetConsolidationWorkbench(ctx, q)
			return out, asFULKind(err)
		})
	httpapi.Query(r, fulKinds, op("/v1/to-dos", "ListToDos",
		"What waits on someone, across modules: of a consolidation, shipment, module or role; each with why and where it is handled"),
		func(ctx context.Context, q ListToDos) (ToDoList, error) {
			out, err := p.w.ListToDos(ctx, q)
			return out, asFULKind(err)
		})
}

var fulKinds = httpapi.Errors{Unauthenticated: fulapi.ErrUnauthenticated, Unauthorized: fulapi.ErrUnauthorized, NotFound: fulapi.ErrNotFound,
	Conflict: fulapi.ErrConflict, IdempotencyConflict: fulapi.ErrIdempotencyConflict, Rejected: fulapi.ErrRejected}

var orgKinds = httpapi.Errors{Unauthenticated: orgapi.ErrUnauthenticated, Unauthorized: orgapi.ErrUnauthorized, NotFound: orgapi.ErrNotFound,
	Conflict: orgapi.ErrConflict, IdempotencyConflict: orgapi.ErrIdempotencyConflict, Rejected: orgapi.ErrRejected}

// APIVersion is the version the OpenAPI document states: the archive version that last changed the routes or what they
// answer.
const APIVersion = "2.202" // V2.163 added routes without raising it; V2.170 raises it with its own; V2.178 the UI's routes; V2.180 the party with its roles; V2.181 the order, quote and shipment lists; V2.182 the booking list; V2.183 the air, ocean and container lists; V2.184 the cargo lot list; V2.185 the load execution list; V2.186 the document and issuance authority lists; V2.187 the carrier evidence and carrier fact lists; V2.188 the exception case list; V2.189 the one-step operation list and the resume; V2.190 the job, debtor invoice and fapiao lists; V2.191 the creditor invoice, cost pool and cost review lists; V2.192 the customs case, house manifest and cargo release lists; V2.193 the debtor receipt and creditor payment lists; V2.195 the onboarding profiles; V2.196 the permissions the settings' commands check, and the entry a screening match names; V2.198 the correction of a container's plate; V2.199 the people's names; V2.201 the refusal of a cancellation, and why a house manifest has no time limit; V2.202 the carrier's loading reports an operator released

// OpenAPIDocument answers the API's OpenAPI document.
func OpenAPIDocument() ([]byte, error) {
	ops := APIRoutes()
	return httpapi.OpenAPIWith("IDP Cargo API", APIVersion, ops, RevisionSources(ops))
}

// revisionExceptions are the If-Match commands whose source GET is not the nearest GET up their path (V2.178,
// 验收标准_阶段11 九 9), as the walks read them: FIN's credit and policy, SEA's container visits (a hand-written
// route), DOC's originals (the document's revision), an address (the party's address book), a hand-over's outcome
// (the declaration or manifest it hands over, whose id is not in the path) and an inbound connection (its revision
// in the list).
var revisionExceptions = map[string]string{
	"POST /v1/container-visits/{visit_id}/accept-carrier-conflict":                                 "GET /v1/container-visits/{visit}",
	"POST /v1/container-visits/{visit_id}/correct-plate":                                           "GET /v1/container-visits/{visit}",
	"POST /v1/container-visits/{visit_id}/roll":                                                    "GET /v1/container-visits/{visit}",
	"POST /v1/documents/{document_id}/originals/return":                                            "GET /v1/documents/{document_id}",
	"POST /v1/documents/{document_id}/originals/surrender":                                         "GET /v1/documents/{document_id}",
	"POST /v1/fin/legal-entities/{legal_entity_id}/debtors/{debtor_party_id}/credit-holds":         "GET /v1/fin/legal-entities/{legal_entity_id}/debtors/{debtor_party_id}/credit",
	"POST /v1/fin/legal-entities/{legal_entity_id}/debtors/{debtor_party_id}/credit-holds/release": "GET /v1/fin/legal-entities/{legal_entity_id}/debtors/{debtor_party_id}/credit",
	"POST /v1/fin/legal-entities/{legal_entity_id}/debtors/{debtor_party_id}/credit-terms":         "GET /v1/fin/legal-entities/{legal_entity_id}/debtors/{debtor_party_id}/credit",
	"POST /v1/fin/legal-entities/{legal_entity_id}/exchange-rates":                                 "GET /v1/fin/legal-entities/{legal_entity_id}/policy",
	"POST /v1/fin/legal-entities/{legal_entity_id}/exchange-rates/{entry_no}/end":                  "GET /v1/fin/legal-entities/{legal_entity_id}/policy",
	"POST /v1/fin/legal-entities/{legal_entity_id}/invoice-series":                                 "GET /v1/fin/legal-entities/{legal_entity_id}/policy",
	"POST /v1/fin/legal-entities/{legal_entity_id}/tax-treatments":                                 "GET /v1/fin/legal-entities/{legal_entity_id}/policy",
	"POST /v1/fin/legal-entities/{legal_entity_id}/variance-thresholds":                            "GET /v1/fin/legal-entities/{legal_entity_id}/policy",
	"POST /v1/fin/legal-entities/{legal_entity_id}/variance-thresholds/{version}/approve":          "GET /v1/fin/legal-entities/{legal_entity_id}/policy",
	"POST /v1/fin/legal-entities/{legal_entity_id}/variance-thresholds/{version}/refuse":           "GET /v1/fin/legal-entities/{legal_entity_id}/policy",
	"POST /v1/hand-overs/{submission_id}/outcomes":                                                 "GET /v1/export-declarations/{declaration_id}",
	"POST /v1/manifest-hand-overs/{submission_id}/outcomes":                                        "GET /v1/house-manifests/{manifest_id}",
	"POST /v1/inbound-connections/{connection_id}/rotate-key":                                      "GET /v1/inbound-connections",
	"POST /v1/inbound-connections/{connection_id}/start":                                           "GET /v1/inbound-connections",
	"POST /v1/inbound-connections/{connection_id}/stop":                                            "GET /v1/inbound-connections",
	// V2.180: adding an address or a contact names the address book's revision, and proposing a ULD type that type's
	// (0 when it has none), not the party's, which the walk up the path would give (found by V2.180's browser walk)
	"POST /v1/parties/{party_id}/addresses":                         "GET /v1/parties/{party_id}/addresses",
	"POST /v1/parties/{party_id}/contacts":                          "GET /v1/parties/{party_id}/contacts",
	"POST /v1/parties/{party_id}/uld-specs":                         "GET /v1/parties/{party_id}/uld-specs/{uld_type}",
	"POST /v1/parties/{party_id}/addresses/{address_id}/change":     "GET /v1/parties/{party_id}/addresses",
	"POST /v1/parties/{party_id}/addresses/{address_id}/deactivate": "GET /v1/parties/{party_id}/addresses",
	"POST /v1/parties/{party_id}/addresses/{address_id}/default":    "GET /v1/parties/{party_id}/addresses",
}

// RevisionSources answers each If-Match command's source GET: the nearest GET up its path, or its exception.
func RevisionSources(ops []httpapi.Op) map[string]string {
	out := httpapi.RevisionFrom(ops)
	for cmd, get := range revisionExceptions {
		out[cmd] = get
	}
	return out
}
