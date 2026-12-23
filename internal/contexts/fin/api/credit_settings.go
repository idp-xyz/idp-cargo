package api

// The settings of the automatic credit hold (V2.177, 验收标准_阶段10_收尾余项.md 七): fin.F10 says whether a debtor over its
// limit is held, fin.F11 after how many days past due a debit note holds its debtor. Both are FIN's settings, set for
// the company or a legal entity, and answered by GetFinSettings; the worker that places the holds reads them.
const (
	SettingAutoHoldOverLimit = "fin.F10"
	SettingAutoHoldOverdue   = "fin.F11"

	AutoHold       = "HOLD"
	AutoDoNotHold  = "DO_NOT_HOLD"
	AfterSevenDays = "AFTER_7_DAYS"
	AfterFifteen   = "AFTER_15_DAYS"
	AfterThirty    = "AFTER_30_DAYS"
	AfterFortyFive = "AFTER_45_DAYS"
	AfterSixty     = "AFTER_60_DAYS"
	AfterNinety    = "AFTER_90_DAYS"
)

// OverdueDays answers the days of a value of fin.F11, and false for DO_NOT_HOLD or a value it does not have.
func OverdueDays(value string) (int, bool) {
	switch value {
	case AfterSevenDays:
		return 7, true
	case AfterFifteen:
		return 15, true
	case AfterThirty:
		return 30, true
	case AfterFortyFive:
		return 45, true
	case AfterSixty:
		return 60, true
	case AfterNinety:
		return 90, true
	}
	return 0, false
}
