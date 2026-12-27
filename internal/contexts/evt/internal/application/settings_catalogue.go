package application

import (
	"fmt"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
)

// EVT's rule settings (V2.145, stage 6; the owner's twenty-sixth decision 2 and thirtieth decision in
// 验收标准_阶段6_跟踪与里程碑.md): the numbers of the time checks and the handling limits, set for the tenant. None is
// preset: each item's default is its loosest value, "not set", under which nothing is checked. Each figure is minutes,
// 1 to MaxMinutes (thirty days: a bound of the input, not a preset). The items, values and ranges are
// migrations/evt/000003's too.
// The items' keys and values are the api's (the platform reads the settings to find the time checks' triggers).
const (
	SettingLeadCargoAcceptance        = api.SettingLeadCargoAcceptance
	SettingLeadSecurityScreened       = api.SettingLeadSecurityScreening
	SettingLeadManifest               = api.SettingLeadManifest
	SettingLeadCYFullContainer        = api.SettingLeadCYFullContainer
	SettingLeadVGM                    = api.SettingLeadVGM
	SettingLeadCustomsRelease         = api.SettingLeadCustomsRelease
	SettingLeadHouseManifest          = api.SettingLeadHouseManifest
	SettingHouseManifestAirLimit      = api.SettingHouseManifestAirLimit
	SettingOverdueAirDeparted         = api.SettingOverdueAirDeparted
	SettingOverdueAirArrived          = api.SettingOverdueAirArrived
	SettingOverdueSeaDeparted         = api.SettingOverdueSeaDeparted
	SettingOverdueSeaArrived          = api.SettingOverdueSeaArrived
	SettingOverduePickedUp            = api.SettingOverduePickedUp
	SettingOverdueReceivedFromFlight  = api.SettingOverdueReceivedFromFlight
	SettingOverdueDevanned            = api.SettingOverdueDevanned
	SettingOverdueDestinationReleased = api.SettingOverdueDestinationReleased
	SettingOverdueArrivalNotified     = api.SettingOverdueArrivalNotified
	SettingOverdueCollected           = api.SettingOverdueCollected
	SettingOverdueOutForDelivery      = api.SettingOverdueOutForDelivery
	SettingOverdueDelivered           = api.SettingOverdueDelivered
	SettingBookingUnanswered          = api.SettingBookingUnanswered
	SettingLimitOffload               = api.SettingLimitOffload
	SettingLimitCapacityChange        = api.SettingLimitCapacityChange
	SettingLimitEvidenceConflict      = api.SettingLimitEvidenceConflict
	SettingLimitDeadline              = api.SettingLimitDeadline
	SettingLimitOverdue               = api.SettingLimitOverdue
	SettingLimitBookingUnanswered     = api.SettingLimitBookingUnanswered
	SettingLimitCustomsHold           = api.SettingLimitCustomsHold
	SettingLimitDeclarationRejected   = api.SettingLimitDeclarationRejected
	SettingLimitManifestReturned      = api.SettingLimitManifestReturned
	SettingLimitManifestDeadline      = api.SettingLimitManifestDeadline
	ValueAhead, ValueWhenMissed       = api.SettingAhead, api.SettingWhenMissed
	ValueNotChecked, ValueAfter       = api.SettingNotChecked, api.SettingAfter
	ValueWithin, ValueNone            = api.SettingWithin, api.SettingNone
	MaxMinutes                        = api.SettingMaxMinutes
)

// LimitSettings is the handling limit of each kind of case.
var LimitSettings = api.LimitSettings

// EvtHierarchy: EVT's settings are the tenant's only.
func EvtHierarchy(s settings.Scope) (settings.Chain, error) {
	if s == settings.TenantScope {
		return settings.Chain{settings.TenantScope}, nil
	}
	return nil, fmt.Errorf("EVT's settings are set for the company only, not for %s %s", s.Kind, s.ID)
}

// EvtSettingsCatalogue is the catalogue of EVT's settings.
func EvtSettingsCatalogue() *settings.Catalogue {
	minutes := func(name, zh, en string, looserWhenHigher bool) *settings.Param {
		return &settings.Param{Name: name, TitleZH: zh, TitleEN: en, Kinds: []string{settings.KindTenant}, LooserWhenHigher: looserWhenHigher,
			LooserWhenLower: !looserWhenHigher, Unit: "minutes", Max: MaxMinutes}
	}
	item := func(key, zh, en, explanation string, values ...settings.Value) settings.Item {
		return settings.Item{Key: key, TitleZH: zh, TitleEN: en, Kinds: []string{settings.KindTenant}, Explanation: explanation,
			Default: values[len(values)-1].ID, Values: values}
	}
	notChecked := settings.Value{ID: ValueNotChecked, TitleZH: "不检查（未设）", TitleEN: "not checked (not set)"}
	lead := func(key, zh, en, milestone string) settings.Item {
		return item(key, zh+"的提前量", en+" cut-off lead",
			"How long before the carrier's "+en+" cut-off a case is opened when "+milestone+" is not recorded yet; the same case is raised to HIGH "+
				"once the cut-off passes (the owner's thirtieth decision 1). Not set: the cut-off is not checked.",
			settings.Value{ID: ValueAhead, TitleZH: "截止前提前开案", TitleEN: "ahead of the cut-off",
				Param: minutes("lead", "提前量（分钟）", "lead (minutes)", false)},
			settings.Value{ID: ValueWhenMissed, TitleZH: "错过时才开案", TitleEN: "only once missed"},
			notChecked)
	}
	overdue := func(key, zh, en string) settings.Item {
		return item(key, zh+"的超期容忍时间", en+" overdue tolerance",
			"How long after "+en+"'s time (the carrier's or the operator's estimate, else the plan) a case is opened while nothing of it is "+
				"recorded; a milestone partly achieved is not overdue (the owner's thirtieth decision 3). Not set: not checked.",
			settings.Value{ID: ValueAfter, TitleZH: "超过容忍时间开案", TitleEN: "after a tolerance",
				Param: minutes("tolerance", "容忍时间（分钟）", "tolerance (minutes)", true)},
			notChecked)
	}
	limit := func(key, zh, en string) settings.Item {
		return item(key, zh+"的处理时限", en+" handling limit",
			"How long a "+en+" case may stay open before it is marked overdue: fixed when the case is opened, by the setting in force then "+
				"(the owner's thirtieth decision 4). Not set: no limit.",
			settings.Value{ID: ValueWithin, TitleZH: "按时限处理", TitleEN: "within a limit",
				Param: minutes("limit", "时限（分钟）", "limit (minutes)", true)},
			settings.Value{ID: ValueNone, TitleZH: "不设时限", TitleEN: "no limit"})
	}
	return &settings.Catalogue{Context: "evt", Hierarchy: EvtHierarchy, Items: []settings.Item{
		lead(SettingLeadCargoAcceptance, "收货截止", "cargo acceptance", "the hand-over to the airline"),
		lead(SettingLeadSecurityScreened, "安检截止", "security screening", "the security screening"),
		lead(SettingLeadManifest, "舱单截止", "manifest", "the airline's manifest"),
		lead(SettingLeadCYFullContainer, "截重箱", "CY full container", "the gate-in"),
		lead(SettingLeadVGM, "VGM 截止", "VGM", "the VGM submission"),
		lead(SettingLeadCustomsRelease, "截关", "customs release", "the customs release (V2.151)"),
		item(SettingLeadHouseManifest, "分舱单时限的提前量", "house manifest time limit lead",
			"How long before a house manifest's time limit a case is opened while customs has not accepted it; the same case is raised to "+
				"HIGH once the limit passes (V2.153). By sea the limit is the first leg's CY cut-off less 24 hours (Order 172 article 21); "+
				"a booking without its CY cut-off opens the case at once, for the cut-off to be entered (V2.201). By air, the air time "+
				"limit below. Not set: not checked.",
			settings.Value{ID: ValueAhead, TitleZH: "时限前提前开案", TitleEN: "ahead of the limit",
				Param: minutes("lead", "提前量（分钟）", "lead (minutes)", false)},
			settings.Value{ID: ValueWhenMissed, TitleZH: "过了时限才开案", TitleEN: "only once passed"},
			notChecked),
		item(SettingHouseManifestAirLimit, "空运分舱单时限（未核实）", "air house manifest time limit (not verified)",
			"How long before its first flight's departure an air house manifest must be filed: the tenant's own figure, none preset, as the "+
				"rule (Order 172 article 21, its air part) is not verified (the owner's thirty-third decision 6, V2.153). Not set: an air "+
				"house manifest has no time limit, which its page and the list say, no case, and no change application after it.",
			settings.Value{ID: ValueAhead, TitleZH: "起飞前多少分钟", TitleEN: "before the departure",
				Param: minutes("before", "起飞前（分钟）", "before departure (minutes)", false)},
			settings.Value{ID: ValueNotChecked, TitleZH: "不设（未设）", TitleEN: "none (not set)"}),
		overdue(SettingOverdueAirDeparted, "空运起飞", "air departure"),
		overdue(SettingOverdueAirArrived, "空运到达", "air arrival"),
		overdue(SettingOverdueSeaDeparted, "海运开航", "ocean departure"),
		overdue(SettingOverdueSeaArrived, "海运到港", "ocean arrival"),
		overdue(SettingOverduePickedUp, "上门提货", "pick-up"),
		overdue(SettingOverdueReceivedFromFlight, "目的站收货", "receipt from the flight"),
		overdue(SettingOverdueDevanned, "目的港拆箱", "devanning"),
		overdue(SettingOverdueDestinationReleased, "目的港放行", "destination release"),
		overdue(SettingOverdueArrivalNotified, "到货通知", "arrival notice"),
		overdue(SettingOverdueCollected, "提货", "collection"),
		overdue(SettingOverdueOutForDelivery, "派送", "out for delivery"),
		overdue(SettingOverdueDelivered, "签收", "delivery"),
		item(SettingBookingUnanswered, "订舱久未答复", "Booking unanswered",
			"How long a booking may wait for the carrier's answer before a case is opened (the owner's twenty-eighth decision 2). Not set: no "+
				"case, and the workbench lists every booking awaiting an answer as before.",
			settings.Value{ID: ValueAfter, TitleZH: "超过时长开案", TitleEN: "after a wait", Param: minutes("wait", "时长（分钟）", "wait (minutes)", true)},
			notChecked),
		limit(SettingLimitOffload, "甩货或短装案", "offload"),
		limit(SettingLimitCapacityChange, "改期或改配案", "capacity change"),
		limit(SettingLimitEvidenceConflict, "证据冲突案", "evidence conflict"),
		limit(SettingLimitDeadline, "截止案", "cut-off"),
		limit(SettingLimitOverdue, "里程碑超期案", "overdue milestone"),
		limit(SettingLimitBookingUnanswered, "订舱久未答复案", "booking unanswered"),
		limit(SettingLimitCustomsHold, "查验或扣货案", "customs inspection or hold"),
		limit(SettingLimitDeclarationRejected, "报关退单案", "declaration rejected"),
		limit(SettingLimitManifestReturned, "分舱单退回案", "house manifest returned"),
		limit(SettingLimitManifestDeadline, "分舱单时限案", "house manifest time limit"),
	}}
}

// Minutes answers an item's figure as a duration and whether the item is set to a value that takes one.
func Minutes(cfg settings.Config, key string) (time.Duration, string, bool) {
	s, ok := cfg[key]
	if !ok {
		return 0, "", false
	}
	if s.Param == nil {
		return 0, s.Value, false
	}
	return time.Duration(*s.Param) * time.Minute, s.Value, true
}
