package bootstrap

import (
	"bytes"
	"os"
	"reflect"
	"slices"
	"sort"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/air"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	"go.idp.xyz/idp-cargo/internal/contexts/book"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/contexts/com"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/contexts/evt"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/contexts/fin"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/org"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/rate"
	rateapi "go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	"go.idp.xyz/idp-cargo/internal/contexts/sea"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

// The published OpenAPI document is the routes' (stage 3, acceptance 1): regenerate it with
// go run ./cmd/cargo-openapi > contracts/openapi/cargo.json.
func TestThePublishedOpenAPIDocumentIsTheRoutes(t *testing.T) {
	doc, err := OpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	published, err := os.ReadFile("../../contracts/openapi/cargo.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(doc, published) {
		t.Fatal("contracts/openapi/cargo.json is not the routes' document: go run ./cmd/cargo-openapi > contracts/openapi/cargo.json")
	}
}

// coverage is a context's public api: the interfaces its module implements, and the methods that stay in process
// (another context's reads, the platform's own).
type coverage struct {
	context    string
	module     any
	interfaces []reflect.Type
	internal   map[string]string // method -> why it has no route
	later      map[string]string // method -> the version of stage 3 that routes it
	legacy     map[string]string // a hand-written route ("GET /v1/...") -> the method it calls
}

// The contexts whose routes are done, each with every public method routed once and the internal ones not at all
// (stage 3, acceptance 1). A context joins this list in the version that routes it.
var covered = []coverage{
	{context: "org", module: (*org.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[orgapi.Commands](), reflect.TypeFor[orgapi.MasterDataCommands](), reflect.TypeFor[orgapi.MasterDataQueries](),
		reflect.TypeFor[orgapi.PartyIdentityCommands](), reflect.TypeFor[orgapi.PartyIdentityQueries](), reflect.TypeFor[orgapi.AddressBookCommands](),
		reflect.TypeFor[orgapi.AddressBookQueries](), reflect.TypeFor[orgapi.ContactAccessQueries](), reflect.TypeFor[orgapi.Queries](),
		reflect.TypeFor[orgapi.LegalEntityQueries](), reflect.TypeFor[orgapi.ContactTransferRegisterCommands](),
		reflect.TypeFor[orgapi.ContactTransferRegisterQueries](), reflect.TypeFor[orgapi.OnboardingCommands](), reflect.TypeFor[orgapi.OnboardingQueries](),
		reflect.TypeFor[orgapi.CarrierULDSpecCommands](), reflect.TypeFor[orgapi.CarrierULDSpecQueries](),
	}, internal: map[string]string{
		"ResolvePartyRole":       "the other contexts' check of a party's role, with the particulars they freeze",
		"RecordOnboardingModule": "the platform's own record of a module's progress, which no person holds",
	}},
	{context: "com", module: (*com.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[comapi.Commands](), reflect.TypeFor[comapi.OrderQueries](), reflect.TypeFor[comapi.OrderPolicies](),
		reflect.TypeFor[comapi.ObligationReservations](), reflect.TypeFor[comapi.OrderPartyCommands](), reflect.TypeFor[comapi.OrderPartyQueries](),
		reflect.TypeFor[comapi.OrderContactRetention](), reflect.TypeFor[comapi.ContactAccessQueries](), reflect.TypeFor[comapi.Queries](),
		reflect.TypeFor[comapi.ExportCustomsCommands](),
	}, internal: map[string]string{
		"GetObligationSnapshot":   "FUL's read of an obligation version, v1",
		"GetObligationSnapshotV2": "FUL's read, v2",
		"GetObligationSnapshotV3": "FUL's read, v3; a person reads the order (GetCustomerOrder)",
	}},
	{context: "ful", module: (*ful.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[fulapi.Commands](), reflect.TypeFor[fulapi.ConsolAttachmentCommands](), reflect.TypeFor[fulapi.LoadEvidenceCommands](),
		reflect.TypeFor[fulapi.Queries](), reflect.TypeFor[fulapi.OceanOperationQueries](), reflect.TypeFor[fulapi.AirOperationPlanQueries](),
		reflect.TypeFor[fulapi.LoadIntentQueries](), reflect.TypeFor[fulapi.CostDriverQueries](), reflect.TypeFor[fulapi.CapacityCommands](),
		reflect.TypeFor[fulapi.ExecutionQueries](), reflect.TypeFor[fulapi.ExecutionOperationCommands](), reflect.TypeFor[fulapi.ExecutionOperationQueries](),
		reflect.TypeFor[fulapi.DepartureQueries](), reflect.TypeFor[fulapi.ShipmentListQueries](), reflect.TypeFor[fulapi.ExecutionOperationListQueries](),
	}, internal: map[string]string{
		"ListShipmentsToDepart":      "the workbench's to-dos: the shipments a customs case may wait for (V2.148)",
		"StartExecutionOperation":    "the platform's own record of a one-step operation, which no person holds",
		"IssueOperationStep":         "the platform's own record of a one-step operation, which no person holds",
		"RecordOperationStepOutcome": "the platform's own record of a one-step operation, which no person holds",
		"GetShipmentPlanSnapshot":    "the first plan snapshot; a person reads v2",
		"GetOceanOperationPlan":      "SEA's read of a house's plan and evidence",
		"GetOceanEvidenceCurrency":   "SEA's check that FUL has PHY's latest facts",
		"GetAirEvidenceCurrency":     "AIR's check that FUL has PHY's latest facts before a master is finalized (V2.130)",
		"GetAirOperationPlan":        "AIR's read of a house's plan",
		"GetLoadIntent":              "PHY's read of what a shipment intends to load",
		"GetShipmentCostDriver":      "FIN's read of a shipment's cost drivers",
	}},
	{context: "phy", module: (*phy.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[phyapi.Commands](), reflect.TypeFor[phyapi.PhysicalCommands](), reflect.TypeFor[phyapi.BuildUpCommands](), reflect.TypeFor[phyapi.LoadPlans](), reflect.TypeFor[phyapi.Queries](), reflect.TypeFor[phyapi.LotListQueries](), reflect.TypeFor[phyapi.ExecutionListQueries](), reflect.TypeFor[phyapi.SettingsCommands](), reflect.TypeFor[phyapi.SettingsQueries](),
	}, internal: map[string]string{
		"GetPhysicalLoadEvidence":      "FUL's read of the verified load evidence",
		"GetPhysicalCostBasis":         "FIN's read of the actuals it apportions by",
		"CheckLotTransfer":             "the one-step's check of a transfer before it starts (V2.128)",
		"ListReopenedReconciliations":  "the workbench's to-dos: a consolidation whose reconciliation was reopened (V2.133)",
		"ListConditionChangesToSettle": "the workbench's to-dos: a change of condition waiting for a review or a claim decision (V2.138)",
		"ListUnstatedLoadLines":        "the workbench's to-dos: a line loaded before V2.139 that states no combination (V2.139)",
		"ListLineCorrectionsToReview":  "the workbench's to-dos: a correction of a load line waiting for its review (V2.140)",
	}},
	{context: "book", module: (*book.Module)(nil), interfaces: []reflect.Type{reflect.TypeFor[bookapi.Commands](), reflect.TypeFor[bookapi.Queries](), reflect.TypeFor[bookapi.BookingListQueries]()},
		internal: map[string]string{"WithdrawMAWB": "the release of a booking from its master reaches it only (V2.129; 八.6d 1)"}},
	{context: "evt", module: (*evt.Module)(nil), interfaces: []reflect.Type{reflect.TypeFor[evtapi.Commands](), reflect.TypeFor[evtapi.Queries](),
		reflect.TypeFor[evtapi.CaseCommands](), reflect.TypeFor[evtapi.CaseQueries](), reflect.TypeFor[evtapi.CaseListQueries](),
		reflect.TypeFor[evtapi.SettingsCommands](), reflect.TypeFor[evtapi.SettingsQueries]()}},
	{context: "cus", module: (*cus.Module)(nil), interfaces: []reflect.Type{reflect.TypeFor[cusapi.Commands](), reflect.TypeFor[cusapi.Queries](),
		reflect.TypeFor[cusapi.DeclarationCommands](), reflect.TypeFor[cusapi.DeclarationQueries](), reflect.TypeFor[cusapi.ReceiptCommands](),
		reflect.TypeFor[cusapi.ReceiptQueries](), reflect.TypeFor[cusapi.ManifestCommands](), reflect.TypeFor[cusapi.ManifestQueries](),
		reflect.TypeFor[cusapi.ScreeningCommands](), reflect.TypeFor[cusapi.ScreeningQueries](),
		reflect.TypeFor[cusapi.ScreeningGateCommands](), reflect.TypeFor[cusapi.ScreeningGateQueries](),
		reflect.TypeFor[cusapi.ScreeningShipmentCommands](), reflect.TypeFor[cusapi.ListQueries]()},
		internal: map[string]string{"ListCustomsCasesOfShipments": "the workbench's to-dos: a shipment waiting for its customs case (V2.148)",
			"ListHouseManifestsOfShipments": "tracking's house manifest step and cases (V2.153)",
			"ListScreeningOfSubjects":       "the screening gate's read of parties and orders (V2.155, V2.156)",
			"GetScreeningClearance":         "the screening gate's clearance, DOC's through the platform (V2.156)",
			"ScreenShipment":                "the worker's screening of the shipments in flight once the gate is set (V2.156)"}},
	{context: "air", module: (*air.Module)(nil), interfaces: []reflect.Type{reflect.TypeFor[airapi.Commands](), reflect.TypeFor[airapi.Queries](),
		reflect.TypeFor[airapi.ConsolidationMovementQueries](), reflect.TypeFor[airapi.MovementListQueries](),
		reflect.TypeFor[airapi.AirDocFactsQueries]()}},
	{context: "doc", module: (*doc.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[docapi.Commands](), reflect.TypeFor[docapi.Queries](), reflect.TypeFor[docapi.PendingQueries](), reflect.TypeFor[docapi.CarrierCommands](),
		reflect.TypeFor[docapi.CarrierQueries](), reflect.TypeFor[docapi.DispatchCommands](), reflect.TypeFor[docapi.DispatchQueries](),
		reflect.TypeFor[docapi.TransportDocumentSnapshotQueries](), reflect.TypeFor[docapi.ReleaseCommands](), reflect.TypeFor[docapi.ReleaseQueries](), reflect.TypeFor[docapi.ListQueries](),
	}, internal: map[string]string{"GetHouseDocumentSnapshot": "FIN's read of the house bill a debit note is on",
		"ReviewCargoReleases":          "the worker's review of a shipment's release cases on its events (V2.154)",
		"ListCargoReleasesOfShipments": "the platform's read of a shipment's release cases (V2.154)"}},
	{context: "fin", module: (*fin.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[finapi.Commands](), reflect.TypeFor[finapi.Queries](), reflect.TypeFor[finapi.CreditStatusQueries](), reflect.TypeFor[finapi.ReceivableListQueries](), reflect.TypeFor[finapi.PayableListQueries](), reflect.TypeFor[finapi.SettlementListQueries](), reflect.TypeFor[finapi.PostingListQueries](),
	}, internal: map[string]string{
		"DeclareFinSingleAdministrator": "the platform's own declaration at an onboarding",
		"GetCreditStatus":               "DOC's check of a customer's credit before it issues",
		"ListDisputedCreditorInvoices":  "tracking's cost dispute cases (V2.164)",
		"GetCreditorInvoiceScopes":      "the worker's refresh of a creditor invoice's dispute case (V2.164)",
	}, legacy: map[string]string{
		"GET /v1/fin/legal-entities/{legalEntityId}/job-profits": "ListJobProfits", "GET /v1/fin/jobs/{jobId}/profit": "GetJobProfit",
		"POST /v1/fin/cost-review-requests": "RequestCostReview", "GET /v1/fin/cost-review-requests": "ListCostReviewRequests", "GET /v1/fin/cost-review-requests/{requestId}": "GetCostReviewRequest",
		"GET /v1/fin/jobs/{jobId}/cost-review-requests": "ListCostReviewRequests", "POST /v1/fin/cost-review-requests/{requestId}/resolution": "ResolveCostReview",
	}},
	{context: "sea", module: (*sea.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[seaapi.Commands](), reflect.TypeFor[seaapi.Queries](), reflect.TypeFor[seaapi.VgmQueries](), reflect.TypeFor[seaapi.PendingQueries](),
		reflect.TypeFor[seaapi.SettingsCommands](), reflect.TypeFor[seaapi.SettingsQueries](), reflect.TypeFor[seaapi.ConsolidationMovementQueries](), reflect.TypeFor[seaapi.ListQueries](),
	}, internal: map[string]string{"DeclareSeaSingleAdministrator": "the platform's own declaration at an onboarding"}, legacy: map[string]string{
		"POST /v1/ocean-movements": "OpenOceanMovement", "GET /v1/ocean-movements": "FindOceanMovementByMasterBill",
		"GET /v1/ocean-movements/{movement}": "GetOceanMovement", "POST /v1/ocean-movements/{movement}/link-carrier-booking": "LinkCarrierBooking",
		"POST /v1/ocean-movements/{movement}/master-bills": "RecordMasterBill", "POST /v1/ocean-movements/{movement}/house-bills": "AssociateHouseBill",
		"POST /v1/ocean-movements/{movement}/house-bills/{shipment}/refresh": "RefreshHouseBillFacts",
		"POST /v1/ocean-movements/{movement}/house-bills/{shipment}/end":     "EndHouseBillAssociation",
		"POST /v1/ocean-movements/{movement}/finalize-doc-facts":             "FinalizeOceanDocFacts", "GET /v1/ocean-movements/{movement}/doc-facts": "GetOceanDocFacts",
		"GET /v1/ocean-movements/{movement}/doc-facts/{version}": "GetOceanDocFacts", "POST /v1/ocean-movements/{movement}/carrier-facts": "RecordOceanCarrierFact",
		"GET /v1/ocean-movements/{movement}/carrier-facts": "GetOceanMovement", "GET /v1/ocean-movements/{movement}/container-visits": "ListContainerVisits",
		"POST /v1/ocean-movements/{movement}/cancel": "CancelOceanMovement", "POST /v1/hbl-series": "RegisterHblSeries",
		"GET /v1/hbl-series/{legal_entity}": "GetHblSeries", "GET /v1/house-bills/{legal_entity}/{hbl}": "FindHouseBill",
		"POST /v1/container-visits": "AssignContainer", "GET /v1/container-visits": "FindLiveContainerVisit", "GET /v1/container-visits/{visit}": "GetContainerVisit",
		"POST /v1/container-visits/{visit}/seals": "RecordContainerSeal", "POST /v1/container-visits/{visit}/stuffing-done": "RecordStuffingDone",
		"POST /v1/container-visits/{visit}/release": "ReleaseContainer", "POST /v1/container-visits/{visit}/vgm-assertions": "AssertVgm",
		"POST /v1/container-visits/{visit}/vgm-response": "RecordVgmResponse", "POST /v1/container-visits/{visit}/events": "RecordContainerEvent",
		"POST /v1/container-visits/{visit}/vgm-assertions/{version}/signatory-reads": "ReadVgmSignatory",
		"GET /v1/container-visits/{visit}/vgm-assertions/{version}/signatory-reads":  "ReadVgmSignatoryAccess",
	}},
	{context: "rate", module: (*rate.Module)(nil), interfaces: []reflect.Type{
		reflect.TypeFor[rateapi.Commands](), reflect.TypeFor[rateapi.QuoteQueries](), reflect.TypeFor[rateapi.QuoteSnapshotV3Queries](), reflect.TypeFor[rateapi.Queries](),
		reflect.TypeFor[rateapi.RateCardCommands](), reflect.TypeFor[rateapi.RateCardQueries](), reflect.TypeFor[rateapi.PricingBasisQueries](),
		reflect.TypeFor[rateapi.PricingBasisCommands](), reflect.TypeFor[rateapi.QuoteListQueries](),
	}, internal: map[string]string{
		"GetQuoteSnapshot":     "COM's read of an accepted quote, v1",
		"GetQuoteSnapshotV2":   "the quote snapshot v2, kept published; people read v3",
		"GetServiceLevel":      "COM's check of a service level",
		"GetPricingBasis":      "FIN's read of a job's pricing basis",
		"RateShipmentEstimate": "FIN's rating of a job",
		"RateConsolCost":       "FIN's rating of a cost pool",
	}, legacy: map[string]string{
		"GET /v1/rate-cards": "ListRateCards", "POST /v1/rate-cards": "CreateRateCard", "GET /v1/rate-cards/{card}": "GetRateCard",
		"POST /v1/rate-cards/{card}/versions": "DraftRateCardVersion", "GET /v1/rate-cards/{card}/versions/{version}": "GetRateCardVersion",
		"PUT /v1/rate-cards/{card}/versions/{version}/entries": "SetRateCardEntries", "POST /v1/rate-cards/{card}/versions/{version}/publish": "PublishRateCardVersion",
		"POST /v1/rate-cards/{card}/versions/{version}/withdraw": "WithdrawRateCardVersion", "POST /v1/rate-evaluations": "EvaluateRates",
		"GET /v1/rate-snapshots/{snapshot}": "GetRateSnapshot", "GET /v1/charge-codes": "ListChargeCodes", "POST /v1/charge-codes": "DefineChargeCode",
		"GET /v1/charge-codes/{code}": "GetChargeCode", "POST /v1/charge-codes/{code}/revise": "ReviseChargeCode",
		"POST /v1/charge-codes/{code}/deactivate": "DeactivateChargeCode", "POST /v1/charge-codes/{code}/reactivate": "ReactivateChargeCode",
		"GET /v1/service-levels": "ListServiceLevels", "POST /v1/quotes": "CreateQuote", "GET /v1/quotes/{quote}": "GetQuote",
		"GET /v1/quotes/{quote}/snapshot": "GetQuoteSnapshotV3", "POST /v1/quotes/{quote}/approve-price": "ApproveQuotePrice",
		"POST /v1/quotes/{quote}/accept": "AcceptQuote", "POST /v1/quotes/{quote}/expire": "ExpireQuote",
	}},
}

// generic counts the routes that are not hand-written.
func generic(ops []httpapi.Op) int {
	n := 0
	for _, op := range ops {
		if !op.Legacy {
			n++
		}
	}
	return n
}

func TestEveryPublicMethodOfARoutedContextHasOneRoute(t *testing.T) {
	routes := map[string][]httpapi.Op{}
	legacy := map[string]string{}
	for _, c := range covered {
		for pattern, method := range c.legacy {
			legacy[c.context+" "+pattern] = method
		}
	}
	for _, op := range APIRoutes() {
		if op.Legacy && op.Calls == "" {
			op.Calls = legacy[op.Context+" "+op.Method+" "+op.Path]
		}
		routes[op.Context+"."+op.Calls] = append(routes[op.Context+"."+op.Calls], op)
	}
	for _, c := range covered {
		seen := map[string]bool{}
		for _, i := range c.interfaces {
			if !reflect.TypeOf(c.module).Implements(i) {
				t.Errorf("%s: the module does not implement %s", c.context, i)
			}
			for m := range i.NumMethod() {
				name := i.Method(m).Name
				if seen[name] {
					continue
				}
				seen[name] = true
				got := routes[c.context+"."+name]
				_, internal := c.internal[name]
				if version, later := c.later[name]; later {
					if len(got) > 0 {
						t.Errorf("%s.%s is listed for %s but has a route", c.context, name, version)
					}
					continue
				}
				switch {
				case internal && len(got) > 0:
					t.Errorf("%s.%s stays in process (%s) but has a route: %s %s", c.context, name, c.internal[name], got[0].Method, got[0].Path)
				case !internal && len(got) == 0:
					t.Errorf("%s.%s has no route", c.context, name)
				case !internal && generic(got) > 1:
					t.Errorf("%s.%s has %d generic routes, not 1", c.context, name, generic(got))
				}
			}
		}
		for name := range c.internal {
			if !seen[name] {
				t.Errorf("%s: %s is listed as internal but is no method of its interfaces", c.context, name)
			}
		}
		var stray []string
		for key, ops := range routes {
			if ops[0].Context == c.context && !seen[ops[0].Calls] {
				stray = append(stray, key)
			}
		}
		sort.Strings(stray)
		if len(stray) > 0 {
			t.Errorf("%s: routes call methods outside its listed interfaces: %v", c.context, stray)
		}
	}
}

// The roles name only permissions of the form "<context>:<Action>", "<context>:*".
func TestTheRolesAreWellFormed(t *testing.T) {
	for role, perms := range Roles {
		for _, p := range perms {
			if !policyPermission(p) {
				t.Errorf("%s: %q", role, p)
			}
		}
	}
	if _, err := RolePermissions([]string{"ops", "nobody"}, nil); err == nil {
		t.Fatal("an unknown role")
	}
	got, err := RolePermissions([]string{"docs", "privacy"}, []string{"org:Read"})
	if err != nil || !slices.Contains(got, "org:ErasePartyContact") || !slices.Contains(got, "org:ReserveContactTransfers") || !slices.IsSorted(got) ||
		len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Fatalf("docs and privacy: %v %v", got, err)
	}
}
