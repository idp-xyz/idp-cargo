package bootstrap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Roles are the default permission sets of a forwarder's jobs (the owner's decision of 2026-11-26 for stage 3), by
// which development tokens are minted for internal acceptance (cargo-api -mint-token -role). Each version of stage 3
// adds its context's permissions. The identity platform will hold the real roles; these are its starting point, and
// they can be changed. A permission granted by name only is listed by name: the wildcards never include it.
//
//   - ops: the operator: parties' address books and contacts, quotes, ocean movements and containers.
//   - warehouse: the warehouse (CFS) staff: receiving, stuffing and sealing in PHY, and the stuffing and seal in SEA.
//   - docs: the documentation staff: contacts for a dispatch, the contact transfer register's reservations.
//   - finance: the finance staff: jobs, receivables, payables, credit, fapiao, the profit and cost reviews.
//   - finance-manager: the finance manager: as the staff, and by name the approval of one's own variance, the
//     after-the-fact review, the review of settings exceptions and the credit override of a document.
//   - privacy: the privacy officer: who read a contact, erasures, consents, transfer safeguards.
//   - admin: the customer's administrator: master data (parties, roles, legal entities), and the owner's confirmation
//     of an onboarding.
//   - consultant: the implementation consultant who proposes an onboarding.
//   - ops-supervisor (since V2.116): the operator's supervisor: as the operator, and by name the abandonment of a one-step
//     operation someone else asked for, not done and not being sent, when that person is away (the owner's decision of 2026-12-02).
//     Since V2.195 also by name: the release of a carrier's contradiction where only a supervisor may (SEA's S1, the
//     strict profile's value, which no role could release before), and the review of a SEA settings change that its own
//     proposer approved (no role could before).
//   - PHY's settings (since V2.120), the tolerances of its weighing checks: the supervisor and the consultant propose a
//     change ("phy:ConfigureSettings"), the administrator approves it ("phy:ApproveSettings"), both by name only.
//   - Tracking (since V2.143): the operator and the supervisor record, correct and retract evidence, and (since V2.144)
//     refresh, take, assign, note and cancel exception cases ("evt:*"); the warehouse, the documentation and the finance
//     staff read the milestones and the cases ("evt:Read"); the documentation staff also take, assign, note and cancel
//     their own cases, the customs ones ("evt:TakeCaseOfDocs" and the like: the owner's decision of 2026-12-22). EVT's settings (since V2.145), the leads, tolerances and
//     handling limits of the time checks: the supervisor alone proposes a change ("evt:ConfigureSettings", the owner's
//     thirtieth decision 4), the administrator approves one that loosens ("evt:ApproveSettings"), both by name only.
//   - Customs (since V2.148): the operator, the supervisor and the documentation staff open customs cases and record
//     their entrustments and documents ("cus:*"); the warehouse and the finance staff read them ("cus:Read"). Which
//     brokers a legal entity's data may go to, its filing capability, is the administrator's ("cus:ManageFilingCapability",
//     by name only), with the file that shows each broker's qualification (since V2.192).
//   - Screening (since V2.155, the owner's thirty-fifth decision 4): the compliance staff alone import and verify the
//     lists, release a hold, review a release and confirm a hit ("cus:ImportScreeningList", "cus:VerifyScreeningList",
//     "cus:ReleaseScreeningHold", "cus:ReviewScreeningRelease", "cus:ConfirmScreeningHit", by name only), and read
//     what they decide on ("cus:ReadScreening", by name only: the lists and the cases are theirs alone, the owner's
//     thirty-seventh decision 4); since V2.156 they alone enable or disable the screening gate ("cus:ManageScreeningGate",
//     by name only, the thirty-sixth decision 1).
//   - The airline ULD data (since V2.119): the operator and the supervisor propose a version of an airline's figures,
//     the supervisor and the administrator verify or reject it, never the one who proposed it.
var Roles = map[string][]string{
	"ops": {"org:Read", "org:AddPartyAddress", "org:ChangePartyAddress", "org:DeactivatePartyAddress", "org:SetDefaultPartyAddress",
		"org:AddPartyContact", "org:ChangePartyContact", "org:DeactivatePartyContact", "org:SetDefaultPartyContact", "org:ReadPartyContacts",
		"rate:*", "sea:*", "com:*", "com:ReadOrderContacts", "ful:*", "phy:*", "book:*", "air:*", "doc:Read", "fin:Read", "evt:*", "cus:*",
		"org:ProposeCarrierULDSpec"},
	"ops-supervisor": {"org:Read", "org:AddPartyAddress", "org:ChangePartyAddress", "org:DeactivatePartyAddress", "org:SetDefaultPartyAddress",
		"org:AddPartyContact", "org:ChangePartyContact", "org:DeactivatePartyContact", "org:SetDefaultPartyContact", "org:ReadPartyContacts",
		"rate:*", "sea:*", "com:*", "com:ReadOrderContacts", "ful:*", "phy:*", "book:*", "air:*", "doc:Read", "fin:Read", "evt:*", "cus:*",
		"ful:AbandonOthersExecutionOperation", "org:ProposeCarrierULDSpec", "org:VerifyCarrierULDSpec", "phy:ConfigureSettings", "evt:ConfigureSettings",
		"sea:SuperviseCarrierConflicts", "sea:ReviewSettingsExceptions"}, // V2.195, by name
	"warehouse": {"org:Read", "sea:Read", "sea:RecordStuffingDone", "sea:RecordContainerSeal", "com:Read", "ful:Read", "phy:*", "phy:RecordDangerousGoods", "book:Read", "air:Read", "doc:Read", "evt:Read", "cus:Read"},
	"docs": {"org:Read", "org:ReadPartyContacts", "org:ReserveContactTransfers", "org:ReleaseContactTransfers", "org:RecordContactTransferOutcome", "sea:Read",
		"com:Read", "com:ReadOrderContacts", "com:LockOrderParties", "com:ReleaseOrderPartyLock", "ful:Read", "phy:Read", "book:Read", "air:Read", "doc:*", "evt:Read",
		"evt:TakeCaseOfDocs", "evt:AssignCaseOfDocs", "evt:NoteCaseOfDocs", "evt:CancelCaseOfDocs", "cus:*"},
	"finance": {"org:Read", "rate:Read", "sea:Read", "com:Read", "ful:Read", "phy:Read", "book:Read", "air:Read", "doc:Read", "fin:*", "evt:Read", "cus:Read",
		"evt:TakeCaseOfFinance", "evt:AssignCaseOfFinance", "evt:NoteCaseOfFinance"}, // V2.164: the cost disputes, never cancelled by hand
	"finance-manager": {"org:Read", "rate:Read", "sea:Read", "com:Read", "ful:Read", "phy:Read", "book:Read", "air:Read", "doc:Read", "doc:OverrideCreditCheck", "fin:*", "evt:Read", "cus:Read",
		"fin:ApproveOwnCostVariance", "fin:ReviewAfterTheFact", "fin:ReviewSettingsExceptions",
		"fin:ChangeRevenueRecognition", "fin:ReopenFreightJob", // V2.162, by name
		"fin:OpenAccountingPeriod", "fin:CloseAccountingPeriod", "fin:SetPostingKey", "fin:ReissuePostingInstruction", // V2.163, by name
		"evt:TakeCaseOfFinance", "evt:AssignCaseOfFinance", "evt:NoteCaseOfFinance"}, // V2.164: the cost disputes
	"privacy": {"org:Read", "org:ReadContactAccessLog", "org:ErasePartyContact", "org:RecordContactConsent", "org:RecordTransferSafeguard",
		"org:ReadPartyContacts", "com:Read", "com:ReadContactAccessLog", "com:EraseOrderContacts", "com:ReadRestrictedOrderContacts", "doc:Read", "doc:ReadProvisionRecords",
		// personal data requests (V2.172): where a person is, by name in each context, and the reads of the copy
		"org:HandlePersonalDataRequests", "org:FindPersonalData", "com:FindPersonalData", "sea:FindPersonalData", "doc:FindPersonalData",
		"com:ReadOrderContacts", "sea:Read", "sea:ReadVgmSignatory"},
	"admin": {"org:*", "org:ConfirmOnboarding", "org:ManageInboundConnections", "fin:ApproveSettings", "sea:ApproveSettings", "phy:ApproveSettings", "phy:Read", "com:Read", "com:SetOrderPolicy",
		"evt:ApproveSettings", "evt:Read", "cus:ManageFilingCapability", "cus:UploadEvidence", "cus:Read"},
	"compliance": {"org:Read", "com:Read", "ful:Read", "doc:Read", "cus:Read", "cus:ScreenSubjects", "cus:ReadScreening", "cus:ManageScreeningGate", "cus:ImportScreeningList", "cus:VerifyScreeningList",
		"cus:ReleaseScreeningHold", "cus:ReviewScreeningRelease", "cus:ConfirmScreeningHit"},
	"consultant": {"org:Read", "org:ReadOnboarding", "org:ProposeOnboarding", "fin:ConfigureSettings", "sea:ConfigureSettings", "phy:ConfigureSettings", "phy:Read"},
}

// RoleNames answers the roles' names in order.
func RoleNames() []string {
	out := make([]string, 0, len(Roles))
	for k := range Roles {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RolePermissions answers the permissions of the roles named, with extra ones, each once.
func RolePermissions(roles []string, extra []string) ([]string, error) {
	var out []string
	for _, r := range roles {
		perms, ok := Roles[r]
		if !ok {
			return nil, fmt.Errorf("bootstrap: no role %q; the roles are %v", r, RoleNames())
		}
		out = append(out, perms...)
	}
	out = append(out, extra...)
	slices.Sort(out)
	return slices.Compact(out), nil
}

// policyPermission reports whether a policy's permission is "<context>:<Action>" or "<context>:*" of the form a
// principal may hold and of a context the platform's roles name (V2.167's review, L3).
func policyPermission(p string) bool {
	module, _, ok := strings.Cut(p, ":")
	if !ok || !identity.ValidPermission(p) {
		return false
	}
	for _, perms := range Roles {
		for _, q := range perms {
			if strings.HasPrefix(q, module+":") {
				return true
			}
		}
	}
	return false
}

// RolePolicy turns roles into permissions (V2.167; 验收标准_阶段9 二 3): the platform's roles, or those of a policy file,
// until the identity platform's policy service is connected.
type RolePolicy struct {
	roles map[string][]string
}

// DefaultRolePolicy is the platform's roles.
func DefaultRolePolicy() RolePolicy { return RolePolicy{roles: Roles} }

// WriteDefaultRolePolicy writes the platform's roles as a policy file (V2.197): what a deployment starts its own from,
// so that no by-name action is lost in copying.
func WriteDefaultRolePolicy(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]map[string][]string{"roles": Roles})
}

// LoadRolePolicy reads a policy file, {"roles": {"<role>": ["<context>:<Action>", "<context>:*", ...]}}: each role named
// with letters, digits and dashes, each permission well formed. A by-name action is granted only where a role names it,
// as with the platform's roles.
func LoadRolePolicy(path string) (RolePolicy, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return RolePolicy{}, err
	}
	var file struct {
		Roles map[string][]string `json:"roles"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&file); err != nil {
		return RolePolicy{}, fmt.Errorf("bootstrap: the role policy %s: %w", path, err)
	}
	if role, twice := roleNamedTwice(body); twice { // json keeps the last of two keys silently (L3)
		return RolePolicy{}, fmt.Errorf("bootstrap: the role policy %s names role %q twice", path, role)
	}
	if len(file.Roles) == 0 {
		return RolePolicy{}, fmt.Errorf("bootstrap: the role policy %s names no role", path)
	}
	for role, perms := range file.Roles {
		if !roleName.MatchString(role) || len(perms) == 0 {
			return RolePolicy{}, fmt.Errorf("bootstrap: the role policy %s: role %q is a name with its permissions", path, role)
		}
		for _, p := range perms {
			if !policyPermission(p) {
				return RolePolicy{}, fmt.Errorf("bootstrap: the role policy %s: role %s's permission %q is not <context>:<Action> or <context>:* of a Cargo context", path, role, p)
			}
		}
	}
	return RolePolicy{roles: file.Roles}, nil
}

// roleName is a role as identity platforms name them: letters, digits, dashes, dots and underscores (Entra's
// "Cargo.Finance", Keycloak's "cargo_ops"; the review's L6).
var roleName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)

// roleNamedTwice answers a role the file's "roles" object names twice, or "roles" when the file names its key twice in
// any letter case (encoding/json would merge the objects; the recheck's L3).
func roleNamedTwice(body []byte) (string, bool) {
	top := json.NewDecoder(bytes.NewReader(body))
	if t, err := top.Token(); err != nil || t != json.Delim('{') {
		return "", false
	}
	var roles json.RawMessage
	keys := map[string]bool{}
	for top.More() {
		t, err := top.Token()
		if err != nil {
			return "", false
		}
		key, _ := t.(string)
		if keys[strings.ToLower(key)] {
			return key, true
		}
		keys[strings.ToLower(key)] = true
		var value json.RawMessage
		if top.Decode(&value) != nil {
			return "", false
		}
		if strings.EqualFold(key, "roles") {
			roles = value
		}
	}
	if roles == nil {
		return "", false
	}
	dec := json.NewDecoder(bytes.NewReader(roles))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return "", false
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return "", false
		}
		role, _ := t.(string)
		if seen[role] {
			return role, true
		}
		seen[role] = true
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return "", false
		}
	}
	return "", false
}

// Permissions answers the roles' permissions and the roles the policy does not know (they give none).
func (p RolePolicy) Permissions(roles []string) (permissions, unknown []string) {
	for _, r := range roles {
		perms, ok := p.roles[r]
		if !ok {
			unknown = append(unknown, r)
			continue
		}
		permissions = append(permissions, perms...)
	}
	slices.Sort(permissions)
	return slices.Compact(permissions), unknown
}
