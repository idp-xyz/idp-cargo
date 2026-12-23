package bootstrap

import (
	"fmt"
	"io"
	"time"
)

// Stage4Walk is one of the owner's scenarios of stage 4 (验收标准_阶段4_执行中的异常.md) as a walk of a tenant of its
// own: the scenarios, and the four ways of scenario 2, start from the same consolidations and part there.
type Stage4Walk struct {
	Name string
	run  func(*Walk)
}

// Stage4 are the scenarios of stage 4, in the owner's order.
var Stage4 = []Stage4Walk{
	{"s1", (*Walk).scenario1},
	{"s2-airline-corrects", func(w *Walk) { w.scenario2(AirlineCorrects) }},
	{"s2-ha1-loss", func(w *Walk) { w.scenario2(HA1sLoss) }},
	{"s2-exception-cost", func(w *Walk) { w.scenario2(ExceptionCost) }},
	{"s2-cargo-remaining", func(w *Walk) { w.scenario2(TheCargoRemaining) }},
	{"s3", (*Walk).scenario3},
	{"s4", (*Walk).scenario4},
}

// Run walks the scenario as the tenant through the API at base, each person's token minted with cfg (development
// tokens of a day, with their roles' default permissions), its business time starting two days ago; it tells the
// owner's acceptance points on out as they hold or not, and answers the first failed request or the points that did not
// hold.
func (s Stage4Walk) Run(base, tenant string, cfg APIConfig, out io.Writer) error {
	return s.RunSettled(base, tenant, cfg, out, nil)
}

// RunSettled runs the walk with a Settle of the worker's (V2.166): nil, the walk waits for a worker serving its tenant.
func (s Stage4Walk) RunSettled(base, tenant string, cfg APIConfig, out io.Writer, settle func()) error {
	w := &Walk{Base: base, Tenant: tenant, At: time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second), Out: out, Keys: "walk-", Settle: settle,
		Mint: func(person string, roles []string) (string, error) {
			perms, err := RolePermissions(roles, nil)
			if err != nil {
				return "", err
			}
			return MintDevToken(cfg, tenant, person, perms, 24*time.Hour)
		}}
	s.run(w)
	if err := w.Done(); err != nil {
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	return nil
}
