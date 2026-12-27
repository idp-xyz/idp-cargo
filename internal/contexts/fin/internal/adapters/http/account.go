package http

import (
	"context"
	"strings"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// A debtor's bank account (V2.196; 验收标准_阶段11_界面.md 二十七 12): whoever keeps the billing profiles or asks for
// fapiao reads it whole; anybody else with fin:Read gets its last four characters, from the API itself (before, only
// the screen hid it). The worker and FIN's own code read it in process, not through these routes.

// wholeAccount reports whether the caller reads a bank account whole.
func wholeAccount(ctx context.Context) bool {
	p, ok := identity.PrincipalFrom(ctx)
	return ok && (identity.Allowed(p, bc, api.ActionSetBillingProfile) || identity.Allowed(p, bc, api.ActionRequestFapiao))
}

// maskedAccount is an account as others read it: four stars and its last four characters, spaces aside; a short one,
// the stars only.
func maskedAccount(account string) string {
	a := []rune(strings.Join(strings.Fields(account), ""))
	switch {
	case len(a) == 0:
		return ""
	case len(a) < 8:
		return "****"
	}
	return "****" + string(a[len(a)-4:])
}

func profileAsRead(read func(context.Context, api.GetBillingProfile) (api.BillingProfile, error)) func(context.Context, api.GetBillingProfile) (api.BillingProfile, error) {
	return func(ctx context.Context, q api.GetBillingProfile) (api.BillingProfile, error) {
		out, err := read(ctx, q)
		if err == nil && !wholeAccount(ctx) {
			for i := range out.Versions {
				out.Versions[i].BankAccount = maskedAccount(out.Versions[i].BankAccount)
			}
		}
		return out, err
	}
}

func fapiaoAsRead(read func(context.Context, api.GetFapiaoRecord) (api.FapiaoRecord, error)) func(context.Context, api.GetFapiaoRecord) (api.FapiaoRecord, error) {
	return func(ctx context.Context, q api.GetFapiaoRecord) (api.FapiaoRecord, error) {
		out, err := read(ctx, q)
		if err == nil && !wholeAccount(ctx) {
			out.BankAccount = maskedAccount(out.BankAccount)
		}
		return out, err
	}
}

func fapiaosAsRead(read func(context.Context, api.ListFapiaoRecords) ([]api.FapiaoRecord, error)) func(context.Context, api.ListFapiaoRecords) ([]api.FapiaoRecord, error) {
	return func(ctx context.Context, q api.ListFapiaoRecords) ([]api.FapiaoRecord, error) {
		out, err := read(ctx, q)
		if err == nil && !wholeAccount(ctx) {
			for i := range out {
				out[i].BankAccount = maskedAccount(out[i].BankAccount)
			}
		}
		return out, err
	}
}
