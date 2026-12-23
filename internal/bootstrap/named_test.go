package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// namedByProbe answers the actions the contexts' authorizers grant by name only: each action constant of each
// context's api package, tried with a principal holding "<context>:*" (refused) and one holding the action itself
// (granted). An action neither grants (one only the platform performs) is no person's, and is left out.
func namedByProbe(t *testing.T) []string {
	t.Helper()
	type authorize func(ctx context.Context, tenant, actor, action string) error
	p := permissions{}
	authorizers := map[string]authorize{
		"org":  func(ctx context.Context, tn, a, act string) error { return p.AuthorizePartyAction(ctx, tn, a, act, "") },
		"rate": func(ctx context.Context, tn, a, act string) error { return p.AuthorizeQuoteAction(ctx, tn, a, act, "") },
		"com":  func(ctx context.Context, tn, a, act string) error { return p.AuthorizeOrderAction(ctx, tn, a, act, "") },
		"ful": func(ctx context.Context, tn, a, act string) error {
			return p.AuthorizeShipmentAction(ctx, tn, a, act, "")
		},
		"phy": func(ctx context.Context, tn, a, act string) error {
			return p.AuthorizeConsolidationAction(ctx, tn, a, act, "")
		},
		"doc": func(ctx context.Context, tn, a, act string) error { return p.AuthorizeDocAction(ctx, tn, a, act, "") },
		"air": func(ctx context.Context, tn, a, act string) error { return p.AuthorizeAirAction(ctx, tn, a, act, "") },
		"book": func(ctx context.Context, tn, a, act string) error {
			return p.AuthorizeBookingAction(ctx, tn, a, act, "")
		},
		"cus": func(ctx context.Context, tn, a, act string) error {
			return p.AuthorizeCustomsAction(ctx, tn, a, act, "")
		},
		"evt": func(ctx context.Context, tn, a, act string) error {
			return p.AuthorizeEvidenceAction(ctx, tn, a, act, "", "")
		},
		"sea": func(ctx context.Context, tn, a, act string) error { return p.AuthorizeSeaAction(ctx, tn, a, act, "") },
		"fin": func(ctx context.Context, tn, a, act string) error { return p.AuthorizeFinAction(ctx, tn, a, act, "") },
	}
	constant := regexp.MustCompile(`(?m)^\s*(?:const\s+)?Action[A-Za-z0-9]*\s*=\s*"([A-Za-z0-9]+)"`) // in a block or alone (the recheck's N1)
	var out []string
	for bc, auth := range authorizers {
		files, _ := filepath.Glob(filepath.Join("..", "contexts", bc, "api", "*.go"))
		seen := map[string]bool{}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			body, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range constant.FindAllStringSubmatch(string(body), -1) {
				action := m[1]
				if seen[action] {
					continue
				}
				seen[action] = true
				as := func(perms ...string) error {
					ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "t", ActorID: "a", Permissions: perms})
					return auth(ctx, "t", "a", action)
				}
				if as(bc+":*") != nil && as(bc+":"+action) == nil {
					out = append(out, bc+":"+action)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// V2.178's review, M1: /v1/me's actions granted by name only are the authorizers' own, probed, together with the
// route table's by-name routes, each "<context>:<Action>" once.
func TestTheNamedActionsAreTheAuthorizers(t *testing.T) {
	probed := namedByProbe(t)
	if !slices.Equal(probed, namedOnlyActions) {
		t.Errorf("namedOnlyActions is not the authorizers' by-name actions:\n list %v\n probe %v", namedOnlyActions, probed)
	}
	got := namedActions(APIRoutes())
	for _, a := range probed {
		if !slices.Contains(got, a) {
			t.Errorf("%s is granted by name only and /v1/me does not say so", a)
		}
	}
	for _, a := range got {
		if strings.Count(a, ":") != 1 {
			t.Errorf("malformed: %s", a)
		}
	}
	if len(probed) < 25 {
		t.Fatalf("only %d probed: %v", len(probed), probed)
	}
	for _, a := range []string{"org:ManageInboundConnections", "org:HandlePersonalDataRequests"} { // the platform's by-name routes
		if !slices.Contains(got, a) {
			t.Errorf("%s missing", a)
		}
	}
}
