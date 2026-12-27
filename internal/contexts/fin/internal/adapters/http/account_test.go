package http

import (
	"context"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 二十七 12: only who keeps the billing profiles or asks for fapiao reads a bank account whole.
func TestABankAccountIsWholeForWhoWorksWithItOnly(t *testing.T) {
	const account = "6222 0000 1234 5678"
	profile := profileAsRead(func(context.Context, api.GetBillingProfile) (api.BillingProfile, error) {
		return api.BillingProfile{Versions: []api.BillingProfileVersion{{Version: 1, BankAccount: account}, {Version: 2}}}, nil
	})
	record := fapiaoAsRead(func(context.Context, api.GetFapiaoRecord) (api.FapiaoRecord, error) {
		return api.FapiaoRecord{BankAccount: account}, nil
	})
	records := fapiaosAsRead(func(context.Context, api.ListFapiaoRecords) ([]api.FapiaoRecord, error) {
		return []api.FapiaoRecord{{BankAccount: account}, {}}, nil
	})
	for name, c := range map[string]struct {
		permissions []string
		want        string
	}{
		"who keeps the profiles":  {[]string{"fin:Read", "fin:SetBillingProfile"}, account},
		"who asks for fapiao":     {[]string{"fin:Read", "fin:RequestFapiao"}, account},
		"finance":                 {[]string{"fin:*"}, account},
		"a reader":                {[]string{"fin:Read"}, "****5678"},
		"another context's right": {[]string{"fin:Read", "org:*"}, "****5678"},
	} {
		ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "p", Permissions: c.permissions})
		p, err := profile(ctx, api.GetBillingProfile{})
		if err != nil || p.Versions[0].BankAccount != c.want || p.Versions[1].BankAccount != "" {
			t.Errorf("%s: the profile: %+v %v", name, p.Versions, err)
		}
		r, err := record(ctx, api.GetFapiaoRecord{})
		if err != nil || r.BankAccount != c.want {
			t.Errorf("%s: the fapiao: %q %v", name, r.BankAccount, err)
		}
		l, err := records(ctx, api.ListFapiaoRecords{})
		if err != nil || l[0].BankAccount != c.want || l[1].BankAccount != "" {
			t.Errorf("%s: the list: %+v %v", name, l, err)
		}
	}
	if got := maskedAccount("123 4567"); got != "****" {
		t.Errorf("a short account shows %q", got)
	}
}
