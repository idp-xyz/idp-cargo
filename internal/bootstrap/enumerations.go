package bootstrap

import (
	"maps"
	"slices"
)

// The values the UI shows by name (V2.178, 验收标准_阶段11_界面.md 九 7): each field's values with Chinese and English
// names, so that the UI does not hard-code them. This version gives what V2.179's to-do list needs: the to-dos'
// modules, kinds, severities and statuses, and the roles; later versions add the fields their screens show. A test
// checks that each value is one the code uses. A to-do kind the list does not name is shown by its code.

// EnumValue is one value of a field.
type EnumValue struct {
	Value  string
	ZH, EN string
}

// Enumeration is a field's values: Field names it, as "to_do.kind".
type Enumeration struct {
	Field  string
	Values []EnumValue
}

// Enumerations is the answer of GET /v1/enumerations.
type Enumerations struct {
	Items []Enumeration
}

// roleNames are the roles' names in the UI.
var roleNames = map[string][2]string{
	"ops": {"操作", "Operations"}, "ops-supervisor": {"操作主管", "Operations supervisor"}, "warehouse": {"仓库", "Warehouse"},
	"docs": {"单证", "Documentation"}, "finance": {"财务", "Finance"}, "finance-manager": {"财务经理", "Finance manager"},
	"privacy": {"隐私", "Privacy"}, "admin": {"管理员", "Administrator"}, "compliance": {"合规", "Compliance"},
	"consultant": {"实施顾问", "Implementation consultant"},
}

// toDoKinds are the to-dos' kinds in the UI, by the module that raises them.
var toDoKinds = []EnumValue{
	// PHY: the discrepancies found at receipt or loading, the conditions, the reconciliation
	{"SHORT", "短少", "Short"}, {"OVER", "多出", "Over"}, {"DAMAGED", "破损", "Damaged"},
	{"WEIGHT_VARIANCE", "重量差异", "Weight variance"}, {"VOLUME_VARIANCE", "体积差异", "Volume variance"},
	{"LOAD_CONFLICT", "装载冲突", "Load conflict"}, {"OFFLOADED", "被拉下", "Offloaded"},
	{"CONDITION_REVIEW", "货况好转待复核", "Condition change to review"}, {"CONDITION_CLAIM", "货况变差待定是否索赔", "Condition change: claim or not"},
	{"LOAD_CONDITION_MISSING", "装载行缺货况组合", "Load line without condition"}, {"LOAD_CONDITION_CORRECTION", "装载行货况待更正", "Load line condition to correct"},
	{"RECONCILIATION_REOPENED", "对账已重开", "Reconciliation reopened"},
	// FUL: the pieces, the customer's dates, the one-step operations
	{"PIECES_AWAITING_FLIGHT", "件数待后续航班", "Pieces awaiting a flight"}, {"DATE_CHANGE_AWAITING_CUSTOMER", "日期变更待客户答复", "Date change awaiting the customer"},
	{"ONE_STEP_STOPPED", "一步操作中断", "One-step operation stopped"},
	// BOOK: the carrier, the cut-offs, the capacity
	{"AWAITING_CARRIER", "等承运人答复", "Awaiting the carrier"}, {"CUT_OFF_DUE", "截止时间将到", "Cut-off due"},
	{"CAPACITY_SHORT", "舱位不足", "Capacity short"}, {"ULDS_SHORT", "板位不足", "ULDs short"},
	// SEA: what the ocean movement waits for
	{"HOUSE_PLAN_NOT_READ", "分单计划未读到", "House plan not read"}, {"HOUSE_NOT_REPORTED", "分单未报告", "House not reported"},
	{"FUL_BEHIND_PHY", "履约落后于实物", "Fulfilment behind the cargo"}, {"HOUSE_STALE", "分单资料过期", "House data stale"},
	{"CONTAINER_NO_SEAL", "箱没有铅封", "Container without seal"}, {"HOUSES_DISAGREE_ON_SEAL", "分单的铅封不一致", "Houses disagree on the seal"},
	{"PHY_SEAL_NOT_ON_CONTAINER", "实物铅封不在箱上", "Seal not on the container"}, {"LATER_SHIPPER_SEAL", "发货人后加铅封", "Later shipper's seal"},
	{"GATED_IN_BEFORE_RESEAL", "重封前已进港", "Gated in before reseal"}, {"NO_VGM_BY_CUTOFF", "截止前没有 VGM", "No VGM by the cut-off"},
	{"VGM_BEFORE_RESEAL", "VGM 早于重封", "VGM before reseal"}, {"HOUSE_NOT_STUFFED", "分单未装箱", "House not stuffed"},
	{"HOUSE_NAMES_UNKNOWN_CONTAINER", "分单写了未知的箱", "House names an unknown container"}, {"HOUSE_PACKS_NOT_STUFFED", "分单件数未装完", "House packs not stuffed"},
	// DOC: what a document waits for
	{"HOUSE_NOT_ALL_LOADED", "分单未全部装载", "House not all loaded"}, {"SOURCE_SUPERSEDED", "来源已被取代", "Source superseded"},
	{"ISSUED_CONTENT_CHANGED", "已签发内容有变", "Issued content changed"}, {"HOUSE_LEFT_MOVEMENT", "分单已离开该运输", "House left the movement"},
	{"SOURCE_NOT_FINAL", "来源未定稿", "Source not final"}, {"DISPATCH_OUTCOME_UNKNOWN", "发送结果不明", "Dispatch outcome unknown"},
	// FIN: the pool's open items, the postings, the fapiao
	{"IN_WORK", "处理中", "In work"}, {"FORMER_SHARE_PENDING", "前分摊待归属", "Former share pending"}, {"TO_BE_ALLOCATED", "待分配", "To be allocated"},
	{"EXCEPTION_CAUSE_PENDING", "异常原因待定", "Exception cause pending"}, {"REOPEN_TO_ATTRIBUTE", "待重开后归属", "Reopen to attribute"},
	{"LINE_NOT_APPORTIONED", "费用行未分摊", "Line not apportioned"}, {"LINE_NOT_ON_CURRENT_BASIS", "费用行不在现行分摊基础上", "Line not on the current basis"},
	{"RELEASE_TO_CONFIRM", "释放待确认", "Release to confirm"}, {"COST_NOT_FINAL", "成本未定", "Cost not final"}, {"INVOICE_HELD", "发票挂起", "Invoice held"},
	{"POSTING_KEY_MISSING", "缺记账键", "Posting key missing"}, {"POSTING_NO_OPEN_PERIOD", "没有开放的会计期间", "No open period"},
	{"POSTING_REJECTED", "记账被拒", "Posting rejected"}, {"POSTING_UNANSWERED", "记账未回复", "Posting unanswered"}, {"FAPIAO_FAILED", "开票失败", "Fapiao failed"},
	// EVT: the exception cases
	{"OFFLOAD", "甩货", "Offload"}, {"CAPACITY_CHANGE", "舱位变化", "Capacity change"}, {"EVIDENCE_CONFLICT", "证据冲突", "Evidence conflict"},
	{"DEADLINE", "时限将到", "Deadline"}, {"OVERDUE", "逾期未到", "Overdue"}, {"BOOKING_UNANSWERED", "订舱未回复", "Booking unanswered"},
	{"CUSTOMS_HOLD", "海关扣留", "Customs hold"}, {"DECLARATION_REJECTED", "报关单被退回", "Declaration rejected"},
	{"MANIFEST_RETURNED", "分舱单被退回", "Manifest returned"}, {"MANIFEST_DEADLINE", "分舱单时限将到", "Manifest deadline"}, {"COST_DISPUTE", "费用争议", "Cost dispute"},
	// CUS: customs, manifests, releases, screening
	{"MISSING_CUSTOMS_CASE", "缺报关案", "Customs case missing"}, {"CUSTOMS_ORDERS_DISAGREE", "报关与订单不一致", "Customs and order disagree"},
	{"MANIFEST_TO_UPDATE", "分舱单待更新", "Manifest to update"}, {"RELEASE_TO_REVOKE", "放货待撤销", "Release to revoke"},
	{"SCREENING_HOLD", "筛查扣留", "Screening hold"}, {"SCREENING_HOLD_HINT", "筛查提示", "Screening hint"},
	// PLATFORM and ORG
	{"INBOUND_MESSAGE", "入站消息待处理", "Inbound message"}, {"SUBSCRIPTION_FAILED", "事件订阅失败", "Subscription failed"},
	{"PERSONAL_DATA_REQUEST", "个人信息请求", "Personal data request"}, {"LONG_ARCHIVED_CONTACTS", "长期归档的联系人", "Contacts of long archived parties"},
}

var toDoModuleNames = map[string][2]string{
	"PHY": {"实物", "Physical"}, "FUL": {"履约", "Fulfilment"}, "BOOK": {"订舱", "Booking"}, "SEA": {"海运", "Ocean"},
	"DOC": {"单证", "Documents"}, "FIN": {"财务", "Finance"}, "EVT": {"跟踪与异常", "Tracking and exceptions"}, "CUS": {"报关与合规", "Customs and compliance"},
	"PLATFORM": {"平台", "Platform"}, "ORG": {"主数据与隐私", "Master data and privacy"},
}

// enumerations answers the enumerations, each field's values in a fixed order.
func enumerations() Enumerations {
	named := func(field string, order []string, names map[string][2]string) Enumeration {
		e := Enumeration{Field: field}
		for _, v := range order {
			e.Values = append(e.Values, EnumValue{Value: v, ZH: names[v][0], EN: names[v][1]})
		}
		return e
	}
	return Enumerations{Items: []Enumeration{
		named("to_do.module", toDoModules, toDoModuleNames),
		{Field: "to_do.kind", Values: slices.Clone(toDoKinds)},
		{Field: "to_do.severity", Values: []EnumValue{{"HIGH", "高", "High"}, {"MEDIUM", "中", "Medium"}, {"LOW", "低", "Low"}}},
		{Field: "to_do.status", Values: []EnumValue{{"PENDING", "待处理", "Pending"}, {"IN_PROGRESS", "处理中", "In progress"}}},
		named("role", slices.Sorted(maps.Keys(Roles)), roleNames),
	}}
}
