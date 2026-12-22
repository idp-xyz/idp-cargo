package bootstrap

import (
	"context"
	"time"

	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
)

// DOCScreeningGate answers DOC CUS's screening gate (V2.156; 验收标准_阶段7_报关与舱单.md 二十三): the house documents'
// issue and sending and a release's screening condition and agent. CUS judges each party and address as it stands.
type DOCScreeningGate struct {
	CUS interface {
		GetScreeningClearance(context.Context, cusapi.GetScreeningClearance) (cusapi.ScreeningClearance, error)
	}
}

var _ docapi.ScreeningGateSource = DOCScreeningGate{}

func (g DOCScreeningGate) ScreeningClearance(ctx context.Context, tenant string, orders, parties []string, at time.Time) (bool, []string, error) {
	c, err := g.CUS.GetScreeningClearance(ctx, cusapi.GetScreeningClearance{TenantID: tenant, OrderIDs: orders, PartyIDs: parties, At: at})
	if err != nil {
		return false, nil, err
	}
	var blocked []string
	for _, b := range c.Blocked {
		blocked = append(blocked, b.Why)
	}
	return c.Enabled, blocked, nil
}
