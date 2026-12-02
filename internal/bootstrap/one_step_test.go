package bootstrap

import (
	"context"
	"testing"

	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// FUL's record of one-step operations is the platform's own (V2.114): no person's grant writes it, "*", "ful:*" and the
// permission by name included, nor the platform's mark on a person who lacks the permission by name; the principal the
// operations build for it does. Abandoning an operation is a person's.
func TestOnlyThePlatformRecordsOneStepOperations(t *testing.T) {
	ctx := context.Background()
	record := fulapi.ActionRecordExecutionOperation
	for _, grant := range []string{"*", "ful:*", "ful:" + record} {
		person := identity.WithPrincipal(ctx, identity.Principal{TenantID: "T", ActorID: "ops-1", Permissions: []string{grant}})
		if err := (permissions{}).AuthorizeShipmentAction(person, "T", "ops-1", record, ""); err == nil {
			t.Errorf("a person with %s records an operation", grant)
		}
	}
	marked := asPlatform(identity.WithPrincipal(ctx, identity.Principal{TenantID: "T", ActorID: "ops-1", Permissions: []string{"ful:*"}}))
	if err := (permissions{}).AuthorizeShipmentAction(marked, "T", "ops-1", record, ""); err == nil {
		t.Error("the mark stands for the permission by name")
	}
	if err := (permissions{}).AuthorizeShipmentAction(platformPrincipal(ctx, "T", "ops-1", "ful:"+record), "T", "ops-1", record, ""); err != nil {
		t.Errorf("the platform's principal: %v", err)
	}
	person := identity.WithPrincipal(ctx, identity.Principal{TenantID: "T", ActorID: "ops-1", Permissions: []string{"ful:*"}})
	if err := (permissions{}).AuthorizeShipmentAction(person, "T", "ops-1", fulapi.ActionAbandonExecutionOperation, ""); err != nil {
		t.Errorf("abandoning: %v", err)
	}
}
