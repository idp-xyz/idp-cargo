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
	{"ONE_STEP_STOPPED", "一步操作中断", "One-step operation stopped"}, {"ONE_STEP_RUNNING", "一步操作进行中", "One-step operation running"},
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
	{"CUSTOMS_RECEIPT_TO_CHECK", "回执待核对", "Customs receipt to check"}, {"MANIFEST_TO_UPDATE", "分舱单待更新", "Manifest to update"},
	{"RELEASE_TO_REVOKE", "放货待撤销", "Release to revoke"},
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

// masterData are the values of ORG's and RATE's master data the UI names (V2.180, 验收标准_阶段11_界面.md 十一 1), each
// field's values in the order the UI shows them; a test holds every field to the constants of its context's domain.
var masterData = []Enumeration{
	{Field: "org.party.status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"ACTIVE", "有效", "Active"}, {"SUSPENDED", "暂停", "Suspended"},
		{"ARCHIVED", "已归档", "Archived"}}},
	{Field: "org.party.role", Values: []EnumValue{{"CUSTOMER", "客户", "Customer"}, {"SHIPPER", "发货人", "Shipper"},
		{"CONSIGNEE", "收货人", "Consignee"}, {"CARRIER", "承运人", "Carrier"}, {"CO_LOADER", "同行（拼货、拼箱）", "Co-loader"},
		{"OVERSEAS_AGENT", "海外代理", "Overseas agent"}, {"SUPPLIER", "供应商", "Supplier"}, {"CUSTOMS_BROKER", "报关企业", "Customs broker"},
		{"MANIFEST_TRANSMITTER", "舱单传输人", "Manifest transmitter"}}},
	{Field: "org.identifier.type", Values: []EnumValue{{"CN_USCC", "统一社会信用代码", "Unified social credit code"},
		{"CN_CUSTOMS", "海关编码", "China customs code"}, {"AEO", "AEO 编码", "AEO code"}, {"EU_EORI", "欧盟 EORI 号", "EU EORI number"},
		{"US_EIN", "美国 EIN", "US EIN"}, {"REGISTRATION", "其他注册号", "Other registration"}, {"IATA_AIRLINE", "航司两字代码", "IATA airline designator"},
		{"IATA_AWB_PREFIX", "航司运单前缀", "IATA AWB prefix"}, {"SCAC", "SCAC 代码", "SCAC"}}},
	{Field: "org.address.purpose", Values: []EnumValue{{"OFFICE", "办公", "Office"}, {"PICKUP", "提货", "Pickup"}, {"DELIVERY", "送货", "Delivery"},
		{"BILLING", "账单", "Billing"}}},
	{Field: "org.contact.purpose", Values: []EnumValue{{"BOOKING", "订舱", "Booking"}, {"DOCUMENTS", "单证", "Documents"}, {"ACCOUNTS", "账务", "Accounts"}}},
	{Field: "org.entry.status", Values: []EnumValue{{"ACTIVE", "有效", "Active"}, {"INACTIVE", "已停用", "Inactive"}, {"ERASED", "已删除", "Erased"}}},
	{Field: "org.contact.consent", Values: []EnumValue{{"CUSTOMER_UNDERTAKING", "客户已承诺告知并取得同意", "The customer undertook it"},
		{"SUBJECT_CONFIRMED", "本人确认", "The person confirmed it"}}},
	{Field: "org.legal_entity.status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"VERIFIED", "已核实", "Verified"}, {"SUSPENDED", "暂停", "Suspended"}}},
	{Field: "org.uld_spec.decision", Values: []EnumValue{{"VERIFIED", "已核实", "Verified"}, {"REJECTED", "已驳回", "Rejected"}}},
	{Field: "org.uld_spec.figure", Values: []EnumValue{{"MAX_GROSS_KG", "最大毛重（公斤）", "Maximum gross (kg)"}, {"TARE_KG", "自重（公斤）", "Tare (kg)"},
		{"VOLUME_CM3", "容积（立方厘米）", "Volume (cm³)"}, {"HEIGHT_MM", "高度（毫米）", "Height (mm)"}}},
	{Field: "org.uld_spec.scope", Values: []EnumValue{{"ANY", "不分舱位", "Any deck"}, {"MAIN_DECK", "主舱", "Main deck"}, {"LOWER_DECK", "下舱", "Lower deck"}}},
	{Field: "rate.charge_code.group", Values: []EnumValue{{"FREIGHT", "运费", "Freight"}, {"ORIGIN", "起运港费用", "Origin"},
		{"DESTINATION", "目的港费用", "Destination"}, {"DOCUMENTATION", "单证费", "Documentation"}, {"CUSTOMS", "报关费", "Customs"},
		{"SURCHARGE", "附加费", "Surcharge"}, {"DISBURSEMENT", "代垫费用", "Disbursement"}, {"DISCOUNT", "折扣", "Discount"}}},
	{Field: "rate.charge_code.calculator", Values: []EnumValue{{"FLAT", "固定金额", "Flat"}, {"PER_UNIT", "按单位", "Per unit"},
		{"PERCENT_OF", "按百分比", "Percent of"}}},
	{Field: "rate.charge_code.unit", Values: []EnumValue{{"KG_CHARGEABLE", "计费重（公斤）", "Chargeable kg"}, {"KG_GROSS", "毛重（公斤）", "Gross kg"},
		{"CBM", "立方米", "CBM"}, {"FREIGHT_TONNE", "运费吨（重量或体积取大）", "Freight tonne (W/M)"}, {"PIECE", "件", "Piece"},
		{"DOCUMENT", "份（单证）", "Document"}}},
	{Field: "rate.mode", Values: []EnumValue{{"AIR", "空运", "Air"}, {"SEA", "海运", "Sea"}}},
}

// commercial are the values of quotes, rate cards, orders and shipments the UI names (V2.181, 验收标准_阶段11_界面.md
// 十二 3), held to the domains' constants as masterData is.
var commercial = []Enumeration{
	{Field: "rate.quote.status", Values: []EnumValue{{"AWAITING_APPROVAL", "待批准价格", "Awaiting approval"}, {"PRICED", "已定价", "Priced"},
		{"ACCEPTED", "已接受", "Accepted"}, {"EXPIRED", "已过期", "Expired"}}},
	{Field: "rate.quote.kind", Values: []EnumValue{{"ONE_OFF", "单次报价", "One-off"}, {"AGREEMENT", "协议报价", "Agreement"}}},
	{Field: "rate.quote.evidence", Values: []EnumValue{{"SIGNED_DOCUMENT", "签字文件", "Signed document"}, {"EMAIL", "邮件", "Email"},
		{"CUSTOMER_PORTAL", "客户门户", "Customer portal"}, {"UNRECORDED", "未留存", "Unrecorded"}}},
	{Field: "rate.card.version_status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"PUBLISHED", "已发布", "Published"},
		{"WITHDRAWN", "已撤回", "Withdrawn"}}},
	{Field: "rate.card.side", Values: []EnumValue{{"SELL", "卖价", "Sell"}, {"BUY", "买价（成本）", "Buy"}}},
	{Field: "rate.card.scope", Values: []EnumValue{{"TARIFF", "公司运价", "Tariff"}, {"CUSTOMER", "客户协议价", "Customer"},
		{"SUPPLIER", "供应商价", "Supplier"}}},
	{Field: "rate.container_mode", Values: []EnumValue{{"LOOSE", "散货（空运）", "Loose (air)"}, {"LCL", "拼箱", "LCL"}}},
	{Field: "com.order.status", Values: []EnumValue{{"RECORDED", "已登记", "Recorded"}, {"PARTIALLY_ALLOCATED", "部分分配", "Partly allocated"},
		{"ALLOCATED", "已分配", "Allocated"}, {"CANCELLED", "已取消", "Cancelled"}, {"CLOSED", "已关闭", "Closed"}}},
	{Field: "com.movement", Values: []EnumValue{{"DOOR_TO_DOOR", "门到门", "Door to door"}, {"DOOR_TO_PORT", "门到港", "Door to port"},
		{"PORT_TO_DOOR", "港到门", "Port to door"}, {"PORT_TO_PORT", "港到港", "Port to port"}}},
	{Field: "com.party.role", Values: []EnumValue{{"SHIPPER", "发货人", "Shipper"}, {"CONSIGNEE", "收货人", "Consignee"},
		{"NOTIFY_PARTY", "通知人", "Notify party"}}},
	{Field: "com.party.kind", Values: []EnumValue{{"PARTY", "交易方", "Party"}, {"TO_ORDER", "凭指示", "To order"}}},
	{Field: "com.customs", Values: []EnumValue{{"BROKER", "报关企业代理", "By a broker"}, {"EXPORTER", "发货人自理", "By the exporter"},
		{"NONE", "不需要报关", "None"}}},
	{Field: "com.incoterms.edition", Values: []EnumValue{{"2020", "2020 版", "Incoterms 2020"}, {"2010", "2010 版", "Incoterms 2010"}}},
	{Field: "com.incoterms.rule", Values: []EnumValue{{"EXW", "EXW 工厂交货", "Ex works"}, {"FCA", "FCA 货交承运人", "Free carrier"},
		{"CPT", "CPT 运费付至", "Carriage paid to"}, {"CIP", "CIP 运费和保险费付至", "Carriage and insurance paid to"},
		{"DAP", "DAP 目的地交货", "Delivered at place"}, {"DPU", "DPU 卸货地交货（2020）", "Delivered at place unloaded (2020)"},
		{"DAT", "DAT 运输终端交货（2010）", "Delivered at terminal (2010)"}, {"DDP", "DDP 完税后交货", "Delivered duty paid"},
		{"FAS", "FAS 船边交货", "Free alongside ship"}, {"FOB", "FOB 船上交货", "Free on board"}, {"CFR", "CFR 成本加运费", "Cost and freight"},
		{"CIF", "CIF 成本、保险费加运费", "Cost, insurance and freight"}}},
	{Field: "transport.mode", Values: []EnumValue{{"AIR", "空运", "Air"}, {"SEA", "海运", "Sea"}, {"ROAD", "公路", "Road"}, {"RAIL", "铁路", "Rail"}}},
	{Field: "transport.container_mode", Values: []EnumValue{{"LCL", "拼箱", "LCL"}, {"FCL", "整箱", "FCL"}, {"LOOSE", "散货（空运）", "Loose (air)"}}},
	{Field: "ful.shipment.status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"PLANNED", "计划已确认", "Planned"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "com.obligation.status", Values: []EnumValue{{"ACTIVE", "有效", "Active"}, {"REVOKED", "已撤销", "Revoked"}}},
	{Field: "com.contacts.state", Values: []EnumValue{{"IN_USE", "使用中", "In use"}, {"RESTRICTED", "受限（订单已结束，保留中）", "Restricted"},
		{"ERASED", "已删除", "Erased"}}},
	// V2.182 (十三 4): consolidations and bookings
	{Field: "phy.mode", Values: []EnumValue{{"AIR", "空运", "Air"}, {"SEA", "海运", "Sea"}}},
	{Field: "phy.consolidation.kind", Values: []EnumValue{{"AIR_CONSOL", "空运集拼", "Air consolidation"}, {"SEA_LCL_OWN", "海运自拼箱", "Own LCL"},
		{"SEA_LCL_COLOAD", "海运同行拼箱", "LCL co-load"}}},
	{Field: "phy.consolidation.state", Values: []EnumValue{{"OPEN", "开放", "Open"}, {"CLOSED", "已关闭", "Closed"}, {"RECONCILED", "已对账", "Reconciled"},
		{"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "phy.consolidation.change", Values: []EnumValue{{"CREATED", "新建", "Created"}, {"AMENDED", "修改", "Amended"}, {"CLOSED", "关闭", "Closed"},
		{"REOPENED", "重开", "Reopened"}, {"CANCELLED", "取消", "Cancelled"}, {"RECONCILED", "对账", "Reconciled"},
		{"RECONCILIATION_REOPENED", "重开对账", "Reconciliation reopened"}}},
	{Field: "phy.membership.reason", Values: []EnumValue{{"ROLLOVER", "顺延", "Rollover"}, {"FLIGHT_OR_VESSEL_CHANGE", "换航班或船", "Flight or vessel change"},
		{"CARRIER_CHANGE", "换承运人", "Carrier change"}, {"SHUT_OUT", "被甩", "Shut out"}, {"SPACE_SHORTAGE", "舱位不够", "Space shortage"},
		{"CUSTOMER_REQUEST", "客户要求", "Customer request"}, {"WRONG_CONSOL", "挂错集拼", "Wrong consolidation"},
		{"SHIPMENT_CANCELLED", "货票取消", "Shipment cancelled"}, {"OTHER", "其他", "Other"}}},
	{Field: "phy.membership.start", Values: []EnumValue{{"ATTACHED", "挂上", "Attached"}, {"TRANSFERRED", "从别的集拼换来", "Transferred in"},
		{"REFRESHED", "刷新", "Refreshed"}}},
	{Field: "phy.membership.end", Values: []EnumValue{{"DETACHED", "移出", "Detached"}, {"TRANSFERRED", "换到别的集拼", "Transferred out"},
		{"REFRESHED", "刷新", "Refreshed"}, {"SHIPMENT_CANCELLED", "货票取消", "Shipment cancelled"}}},
	{Field: "book.kind", Values: []EnumValue{{"AIR_CONSOL", "空运集拼", "Air consolidation"}, {"SEA_LCL_CONSOL_EQUIPMENT", "海运订箱（自拼箱）", "Sea LCL equipment"},
		{"SEA_LCL_CO_LOAD", "海运同行拼箱", "Sea LCL co-load"}}},
	{Field: "book.status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"REQUESTED", "已发送", "Requested"}, {"ACKNOWLEDGED", "承运人已收到", "Acknowledged"},
		{"CONFIRMED", "已确认", "Confirmed"}, {"CHANGE_REQUESTED", "要求变更中", "Change requested"}, {"CANCELLATION_REQUESTED", "要求取消中", "Cancellation requested"},
		{"REJECTED", "被拒绝", "Rejected"}, {"DECLINED_BY_CARRIER", "承运人婉拒", "Declined by carrier"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "book.channel", Values: []EnumValue{{"CARRIER_PORTAL", "承运人网站", "Carrier portal"}, {"EMAIL", "邮件", "Email"}, {"PHONE", "电话", "Phone"},
		{"CO_LOADER_PORTAL", "同行网站", "Co-loader portal"}}},
	{Field: "book.submission", Values: []EnumValue{{"REQUEST", "订舱申请", "Request"}, {"CHANGE_REQUEST", "变更申请", "Change request"},
		{"CANCELLATION_REQUEST", "取消申请", "Cancellation request"}}},
	{Field: "book.response", Values: []EnumValue{{"ACKNOWLEDGED", "已收到", "Acknowledged"}, {"CONFIRMED", "确认", "Confirmed"}, {"REJECTED", "拒绝", "Rejected"},
		{"CARRIER_CHANGED", "承运人变更", "Carrier changed"}, {"CARRIER_DECLINED", "承运人婉拒", "Carrier declined"}, {"CHANGE_CONFIRMED", "变更确认", "Change confirmed"},
		{"CHANGE_REFUSED", "变更被拒", "Change refused"}, {"CANCELLATION_CONFIRMED", "取消确认", "Cancellation confirmed"}}},
	{Field: "ful.execution.status", Values: []EnumValue{{"NOT_STARTED", "未出发", "Not started"}, {"PARTIALLY_DEPARTED", "部分出发", "Partly departed"},
		{"DEPARTED", "已出发", "Departed"}, {"PARTIALLY_ARRIVED", "部分到达", "Partly arrived"}, {"ARRIVED", "已到达", "Arrived"}}},
	// V2.185: loading (验收标准_阶段11_界面.md 十六 3)
	{Field: "phy.unit.kind", Values: []EnumValue{{"CONTAINER", "箱", "Container"}, {"ULD", "集装器（板或箱）", "ULD"}}},
	{Field: "phy.unit.status", Values: []EnumValue{{"PLANNED", "已计划", "Planned"}, {"IN_USE", "装货中", "In use"}, {"CLOSED", "已封装", "Closed"}, {"REMOVED", "已去掉", "Removed"}}},
	{Field: "phy.uld.owner", Values: []EnumValue{{"AIRLINE", "航司的板", "Airline"}, {"FORWARDER", "货代的板", "Forwarder"}, {"OTHER", "其他", "Other"}}},
	{Field: "phy.reweighed_by", Values: []EnumValue{{"AIRLINE", "航司", "Airline"}, {"GROUND_HANDLER", "地面代理", "Ground handler"}}},
	{Field: "phy.deck", Values: []EnumValue{{"MAIN_DECK", "主舱", "Main deck"}, {"LOWER_DECK", "下舱", "Lower deck"}}},
	// EVT's exception cases (V2.188, 验收标准_阶段11_界面.md 十九 2)
	{Field: "evt.case.kind", Values: []EnumValue{{"OFFLOAD", "甩货或短装", "Offload"}, {"CAPACITY_CHANGE", "改期或改配", "Capacity change"},
		{"EVIDENCE_CONFLICT", "证据冲突", "Evidence conflict"}, {"DEADLINE", "截止临近", "Deadline"}, {"OVERDUE", "已逾期", "Overdue"},
		{"BOOKING_UNANSWERED", "订舱未回复", "Booking unanswered"}, {"CUSTOMS_HOLD", "海关查验或扣留", "Customs hold"},
		{"DECLARATION_REJECTED", "报关单被退", "Declaration rejected"}, {"MANIFEST_RETURNED", "舱单被退", "Manifest returned"},
		{"MANIFEST_DEADLINE", "舱单截止临近", "Manifest deadline"}, {"COST_DISPUTE", "费用争议", "Cost dispute"}}},
	{Field: "evt.case.severity", Values: []EnumValue{{"LOW", "低", "Low"}, {"MEDIUM", "中", "Medium"}, {"HIGH", "高", "High"}}},
	{Field: "evt.case.status", Values: []EnumValue{{"PENDING", "待接手", "Pending"}, {"IN_PROGRESS", "处理中", "In progress"}, {"RESOLVED", "已解决", "Resolved"},
		{"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "evt.case.role", Values: []EnumValue{{"ops", "操作", "Operations"}, {"docs", "单证", "Documentation"}, {"finance", "财务", "Finance"}}},
	{Field: "evt.case.event", Values: []EnumValue{{"OPENED", "开案", "Opened"}, {"TAKEN", "接手", "Taken"}, {"ASSIGNED", "转交", "Assigned"}, {"NOTED", "备注", "Noted"},
		{"SEVERITY_RAISED", "升级", "Severity raised"}, {"RESOLVED", "解决", "Resolved"}, {"CANCELLED", "取消", "Cancelled"}, {"DUE_PASSED", "逾期", "Due passed"}}},
	// EVT (V2.187, 验收标准_阶段11_界面.md 十八 2)
	{Field: "evt.milestone", Values: []EnumValue{{"PICKED_UP", "已上门提货", "Picked up"}, {"PLAN_CONFIRMED", "计划已确认", "Plan confirmed"},
		{"BOOKING_CONFIRMED", "订舱已确认", "Booking confirmed"}, {"RECEIVED", "已收货", "Received"}, {"SCREENED", "已安检", "Screened"},
		{"ATTACHED", "已挂集拼", "Attached"}, {"CUSTOMS_ACCEPTED", "报关已受理", "Customs accepted"}, {"CUSTOMS_RELEASED", "海关已放行", "Customs released"},
		{"BUILT_UP", "已打板", "Built up"}, {"HANDED_OVER", "已交货", "Handed over"}, {"ACCEPTED", "航司已收货", "Accepted"}, {"MANIFESTED", "已上舱单", "Manifested"},
		{"EMPTY_PICKED_UP", "已提空箱", "Empty picked up"}, {"STUFFED", "已装箱", "Stuffed"}, {"SEALED", "已施封", "Sealed"}, {"VGM_SUBMITTED", "已报 VGM", "VGM submitted"},
		{"GATED_IN", "已进港", "Gated in"}, {"LOADED_ON_BOARD", "已装船", "Loaded on board"}, {"DEPARTED", "已出发", "Departed"}, {"ARRIVED", "已到达", "Arrived"},
		{"RECEIVED_FROM_FLIGHT", "目的站已从航班收货", "Received from flight"}, {"DEVANNED", "目的港已拆箱", "Devanned"},
		{"DESTINATION_RELEASED", "目的地已放行", "Destination released"}, {"ARRIVAL_NOTIFIED", "已发到货通知", "Arrival notified"},
		{"COLLECTED", "收货人已提货", "Collected"}, {"OUT_FOR_DELIVERY", "派送中", "Out for delivery"}, {"DELIVERED", "已送达", "Delivered"},
		{"HOUSE_DOCUMENT_ISSUED", "分单已签发", "House document issued"}, {"HOUSE_MANIFEST_ACCEPTED", "分舱单已接受", "House manifest accepted"},
		{"MASTER_NUMBER_ASSIGNED", "主单号已分配", "Master number assigned"}, {"CHARGES_SETTLED", "费用已结清", "Charges settled"}}},
	{Field: "evt.status", Values: []EnumValue{{"PENDING", "未到", "Pending"}, {"ESTIMATED", "有预计", "Estimated"}, {"ACHIEVED", "已完成", "Achieved"},
		{"PARTIALLY_ACHIEVED", "部分完成", "Partially achieved"}, {"NOT_APPLICABLE", "不适用", "Not applicable"}}},
	{Field: "evt.classifier", Values: []EnumValue{{"PLANNED", "计划", "Planned"}, {"ESTIMATED", "预计", "Estimated"}, {"ACTUAL", "实际", "Actual"}}},
	{Field: "evt.group", Values: []EnumValue{{"TIMELINE", "时间线", "Timeline"}, {"DOCUMENTS", "单证", "Documents"}, {"FINANCE", "费用", "Finance"}}},
	{Field: "evt.level", Values: []EnumValue{{"SHIPMENT", "货票", "Shipment"}, {"CONSOLIDATION", "集拼", "Consolidation"}}},
	{Field: "evt.derivation", Values: []EnumValue{{"DIRECT", "本身的", "Direct"}, {"INHERITED_FROM_CONSOLIDATION", "从集拼继承", "Inherited from the consolidation"}}},
	{Field: "evt.origin", Values: []EnumValue{{"CONTEXT", "作业事实", "From the operation"}, {"OPERATOR", "人工录入", "Recorded by a person"}}},
	{Field: "evt.subject", Values: []EnumValue{{"SHIPMENT", "货票", "Shipment"}, {"CONSOLIDATION", "集拼", "Consolidation"}}},
	{Field: "evt.template", Values: []EnumValue{{"AIR_EXPORT_CONSOL", "空运出口集拼", "Air export consolidation"}, {"OCEAN_LCL_EXPORT", "海运拼箱出口", "Ocean LCL export"}}},
	// DOC (V2.186, 验收标准_阶段11_界面.md 十七 4)
	{Field: "doc.kind", Values: []EnumValue{{"HAWB", "分单（空运）", "House air waybill"}, {"MAWB", "主单（空运）", "Master air waybill"}, {"HBL", "分提单", "House bill of lading"}, {"HOUSE_SEA_WAYBILL", "分海运单", "House sea waybill"}}},
	{Field: "doc.state", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"APPROVED", "已复核", "Approved"}, {"ISSUED", "已签发", "Issued"}, {"AMENDING", "更改中", "Amending"}, {"SURRENDERED", "已电放", "Surrendered"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "doc.version.status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"APPROVED", "已复核", "Approved"}, {"ISSUED", "已签发", "Issued"}, {"SUPERSEDED", "已被更改", "Superseded"}, {"CANCELLED", "已取消", "Cancelled"}, {"DISCARDED", "已放弃", "Discarded"}}},
	{Field: "doc.release", Values: []EnumValue{{"CONSIGNEE_NAMED", "记名收货人", "Consignee named"}, {"EXPRESS", "电放", "Express release"}, {"ORIGINALS", "凭正本", "Against originals"}, {"SEA_WAYBILL", "海运单", "Sea waybill"}}},
	{Field: "doc.payment", Values: []EnumValue{{"PREPAID", "预付", "Prepaid"}, {"COLLECT", "到付", "Collect"}}},
	{Field: "doc.issuer_capacity", Values: []EnumValue{{"CONSOLIDATOR", "集运人", "Consolidator"}, {"AGENT_OF_CARRIER", "航司的代理", "Agent of the carrier"}, {"NVOCC_CARRIER", "无船承运人", "NVOCC"}}},
	{Field: "doc.credit_basis", Values: []EnumValue{{"FIN_OK", "信用通过", "Credit OK"}, {"OVERRIDE", "放行原因签发", "Override"}, {"NOT_REQUIRED", "不用查信用", "Not required"}}},
	{Field: "doc.original.status", Values: []EnumValue{{"ISSUED", "在外", "Out"}, {"RETURNED", "已收回", "Returned"}, {"SURRENDERED_AT_ORIGIN", "已在起运地交回", "Surrendered at origin"}}},
	{Field: "doc.pending.kind", Values: []EnumValue{{"HOUSE_NOT_ALL_LOADED", "货还没全部装船", "Not all loaded"}, {"SOURCE_SUPERSEDED", "海运事实有了新版本", "Facts superseded"}, {"ISSUED_CONTENT_CHANGED", "签发后事实变了", "Issued content changed"}, {"HOUSE_LEFT_MOVEMENT", "分单离开了这个作业", "House left the movement"}, {"SOURCE_NOT_FINAL", "海运事实未定稿", "Facts not final"}}},
	{Field: "doc.dispatch.role", Values: []EnumValue{{"ORDERING_PARTY", "委托方", "Ordering party"}, {"SHIPPER", "发货人", "Shipper"}, {"CONSIGNEE", "收货人", "Consignee"}, {"NOTIFY_PARTY", "通知方", "Notify party"}, {"DESTINATION_AGENT", "目的港代理", "Destination agent"}, {"CARRIER", "承运人", "Carrier"}, {"CUSTOMS_BROKER", "报关行", "Customs broker"}}},
	{Field: "doc.dispatch.channel", Values: []EnumValue{{"EMAIL_PDF", "邮件 PDF", "E-mail PDF"}, {"PRINT_HANDOVER", "打印交接", "Print and hand over"}, {"PORTAL", "门户", "Portal"}}},
	{Field: "doc.dispatch.state", Values: []EnumValue{{"PREPARED", "已准备", "Prepared"}, {"SENT", "已发出", "Sent"}, {"FAILED", "失败", "Failed"}, {"UNKNOWN", "不确定", "Unknown"}}},
	{Field: "doc.contact.classification", Values: []EnumValue{{"NOT_PROVIDED", "不算提供（委托方自己的）", "Not provided"}, {"PROVISION", "境内提供", "Provision"}, {"CROSS_BORDER", "出境", "Cross-border"}}},
	{Field: "doc.contact.legal_path", Values: []EnumValue{{"NONE", "不需要", "None"}, {"CONSENT", "个人同意", "Consent"}, {"CONSENT_WITH_THRESHOLD_EXEMPTION", "个人同意（数量豁免）", "Consent, threshold exemption"}, {"STANDARD_CONTRACT", "标准合同", "Standard contract"}, {"CERTIFICATION", "认证", "Certification"}}},
	{Field: "doc.contact.status", Values: []EnumValue{{"INCLUDED", "给", "Included"}, {"OMITTED", "不给", "Omitted"}}},
	{Field: "doc.contact.omit_reason", Values: []EnumValue{{"NO_CONSENT_RECORDED", "没有同意记录", "No consent recorded"}, {"NO_CONSENT_TO_PROVIDE", "没同意提供", "No consent to provide"}, {"NO_CONSENT_TO_TRANSFER", "没同意出境", "No consent to transfer"}, {"ERASED", "已删除", "Erased"}}},
	{Field: "org.transfer_register.state", Values: []EnumValue{{"OK", "正常", "OK"}, {"WARNING", "接近上限", "Warning"}, {"BLOCKED", "已停止出境", "Blocked"}}},
	{Field: "doc.carrier.kind", Values: []EnumValue{{"MBL", "承运人提单", "Master bill of lading"}, {"MASTER_SEA_WAYBILL", "承运人海运单", "Master sea waybill"}}},
	{Field: "doc.carrier.capacity", Values: []EnumValue{{"CARRIER", "承运人", "Carrier"}, {"CO_LOADER", "同行拼箱", "Co-loader"}}},
	{Field: "doc.carrier.state", Values: []EnumValue{{"ISSUED", "已签发", "Issued"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "phy.execution.kind", Values: []EnumValue{{"TENDER", "交货", "Tender"}, {"STUFFING", "装箱", "Stuffing"}, {"BUILD_UP", "打板", "Build-up"}}},
	{Field: "phy.execution.state", Values: []EnumValue{{"OPEN", "已开", "Open"}, {"LOADING", "装货中", "Loading"}, {"ON_HOLD", "暂停", "On hold"},
		{"CLOSED", "已关闭", "Closed"}, {"REWORK", "返工中", "Rework"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "phy.hold.reason", Values: []EnumValue{{"SECURITY_SCREENING_FAILED", "安检未通过", "Security screening failed"}, {"DG_QUERY", "危险品待核实", "DG query"},
		{"CUSTOMS_HOLD", "海关扣留", "Customs hold"}, {"OVERWEIGHT", "超重", "Overweight"}, {"DAMAGE", "破损", "Damage"}}},
	{Field: "phy.reversal.reason", Values: []EnumValue{{"UNSTUFFED", "拆箱卸下", "Unstuffed"}, {"OFFLOADED_BY_FORWARDER", "货代卸下", "Offloaded by the forwarder"},
		{"MISLOADED", "装错", "Misloaded"}}},
	{Field: "phy.carrier.fact", Values: []EnumValue{{"ACCEPTED", "航司已收货", "Accepted"}, {"MANIFESTED", "已上舱单", "Manifested"}, {"DEPARTED", "已起飞或开航", "Departed"},
		{"OFFLOADED", "被拉下", "Offloaded"}, {"ARRIVED", "已到达", "Arrived"}, {"LOADED_ON_BOARD", "已装上", "Loaded on board"}}},
	{Field: "phy.loading.discrepancy", Values: []EnumValue{{"LOAD_CONFLICT", "件数多于交货", "Load conflict"}, {"OFFLOADED", "承运人拉下", "Offloaded"}}},
	// V2.184: receiving (验收标准_阶段11_界面.md 十五 3)
	{Field: "phy.lot.state", Values: []EnumValue{{"RECEIVING", "收货中", "Receiving"}, {"RECEIVED", "已收完", "Received"}, {"CLOSED", "已关闭", "Closed"}}},
	{Field: "phy.condition", Values: []EnumValue{{"GOOD", "完好", "Good"}, {"DAMAGED", "破损", "Damaged"}, {"WET", "受潮", "Wet"}, {"OPENED", "开箱", "Opened"}}},
	{Field: "phy.measure.method", Values: []EnumValue{{"SCALE", "过磅", "Scale"}, {"DIMENSIONER", "量方仪", "Dimensioner"}, {"CFS_TALLY", "货站理货", "CFS tally"},
		{"TERMINAL_WEIGHT", "货站称重", "Terminal weight"}, {"DERIVED", "转批后推算", "Derived"}, {"CARRIED", "整批转入", "Carried"}}},
	{Field: "phy.screening.outcome", Values: []EnumValue{{"PASSED", "通过", "Passed"}, {"FAILED", "未通过", "Failed"}, {"PENDING", "待定", "Pending"},
		{"NOT_REQUIRED", "不需安检", "Not required"}}},
	{Field: "phy.discrepancy.kind", Values: []EnumValue{{"SHORT", "短少", "Short"}, {"OVER", "多出", "Over"}, {"DAMAGED", "破损", "Damaged"},
		{"WEIGHT_VARIANCE", "重量差异", "Weight variance"}, {"VOLUME_VARIANCE", "体积差异", "Volume variance"}}},
	{Field: "phy.discrepancy.resolution", Values: []EnumValue{{"FUL_REPLANNED", "货票已按实收改计划", "Re-planned"}, {"ACCEPTED", "客服接受", "Accepted"},
		{"CLAIM_OPENED", "已立索赔", "Claim opened"}}},
	{Field: "phy.condition_change.state", Values: []EnumValue{{"IN_EFFECT", "已生效", "In effect"}, {"AWAITING_REVIEW", "待另一人复核", "Awaiting review"},
		{"REJECTED", "已驳回", "Rejected"}}},
	{Field: "phy.dg.class", Values: []EnumValue{{"1.1", "1.1 爆炸品（整体爆炸）", "1.1 Explosive, mass explosion"}, {"1.2", "1.2 爆炸品（抛射）", "1.2 Explosive, projection"},
		{"1.3", "1.3 爆炸品（燃烧）", "1.3 Explosive, fire"}, {"1.4", "1.4 爆炸品（危险较小）", "1.4 Explosive, minor"}, {"1.4S", "1.4S 爆炸品（S 配装组）", "1.4S Explosive, group S"},
		{"1.5", "1.5 爆炸品（很不敏感）", "1.5 Very insensitive"}, {"1.6", "1.6 爆炸品（极不敏感）", "1.6 Extremely insensitive"}, {"2.1", "2.1 易燃气体", "2.1 Flammable gas"},
		{"2.2", "2.2 非易燃无毒气体", "2.2 Non-flammable gas"}, {"2.3", "2.3 毒性气体", "2.3 Toxic gas"}, {"3", "3 易燃液体", "3 Flammable liquid"},
		{"4.1", "4.1 易燃固体", "4.1 Flammable solid"}, {"4.2", "4.2 易自燃物质", "4.2 Spontaneously combustible"}, {"4.3", "4.3 遇水放出易燃气体", "4.3 Dangerous when wet"},
		{"5.1", "5.1 氧化剂", "5.1 Oxidizer"}, {"5.2", "5.2 有机过氧化物", "5.2 Organic peroxide"}, {"6.1", "6.1 毒性物质", "6.1 Toxic"}, {"6.2", "6.2 感染性物质", "6.2 Infectious"},
		{"7", "7 放射性物质", "7 Radioactive"}, {"8", "8 腐蚀性物质", "8 Corrosive"}, {"9", "9 杂项危险品", "9 Miscellaneous"}}},
	{Field: "phy.dg.packing_group", Values: []EnumValue{{"I", "I 类包装（危险性大）", "I (great danger)"}, {"II", "II 类包装（危险性中等）", "II (medium danger)"},
		{"III", "III 类包装（危险性小）", "III (minor danger)"}}},
	{Field: "phy.claim.decision", Values: []EnumValue{{"CLAIM", "索赔", "Claim"}, {"NO_CLAIM", "不索赔", "No claim"}}},
	// V2.183: air and ocean movements, master bills, container visits (验收标准_阶段11_界面.md 十四 3)
	{Field: "air.movement.state", Values: []EnumValue{{"OPEN", "进行中", "Open"}, {"FINAL", "单证事实已定稿", "Final"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "air.security", Values: []EnumValue{{"PENDING", "待安检", "Pending"}, {"CLEARED", "已通过", "Cleared"}, {"FAILED", "未通过", "Failed"}}},
	{Field: "movement.basis", Values: []EnumValue{{"PLANNED", "按计划", "Planned"}, {"RECEIVED", "按收货", "Received"}, {"TENDERED", "按交货", "Tendered"}}},
	{Field: "sea.movement.state", Values: []EnumValue{{"OPEN", "进行中", "Open"}, {"FINAL", "单证事实已定稿", "Final"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "sea.movement.kind", Values: []EnumValue{{"SEA_LCL_OWN", "自拼箱", "Own LCL container"}, {"SEA_LCL_COLOAD", "同行拼箱", "Co-load LCL"}}},
	{Field: "sea.carrier_role", Values: []EnumValue{{"CARRIER", "船公司", "Carrier"}, {"CO_LOADER", "同行", "Co-loader"}}},
	{Field: "sea.master_bill.kind", Values: []EnumValue{{"CARRIER_MBL", "船公司提单", "Carrier MBL"}, {"CARRIER_SEA_WAYBILL", "船公司海运单", "Carrier sea waybill"},
		{"COLOAD_BILL", "同行提单", "Co-load bill"}}},
	{Field: "sea.master_bill.status", Values: []EnumValue{{"CURRENT", "现行", "Current"}, {"SUPERSEDED", "已被替换", "Superseded"}, {"VOIDED", "已作废", "Voided"}}},
	{Field: "sea.visit.status", Values: []EnumValue{{"ASSIGNED", "已分配", "Assigned"}, {"STUFFED", "已装箱", "Stuffed"}, {"VGM_SUBMITTED", "已报 VGM", "VGM submitted"},
		{"GATED_IN", "已进港", "Gated in"}, {"LOADED", "已装船", "Loaded"}, {"RELEASED", "已放行", "Released"}}},
	{Field: "sea.container_event", Values: []EnumValue{{"EMPTY_RELEASED", "放空箱", "Empty released"}, {"EMPTY_PICKED_UP", "提空箱", "Empty picked up"},
		{"ARRIVED_AT_CFS", "到集装箱货运站", "Arrived at the CFS"}, {"STUFFED", "装箱完成", "Stuffed"}, {"GATE_IN_TERMINAL", "进码头", "Gate in"},
		{"GATE_OUT_TERMINAL", "出码头", "Gate out"}, {"LOADED_ON_BOARD", "已装船", "Loaded on board"}, {"ROLLED", "甩箱", "Rolled"}}},
	{Field: "sea.vgm.method", Values: []EnumValue{{"METHOD_1", "方法一：整箱过磅", "Method 1: the packed container weighed"},
		{"METHOD_2", "方法二：货物、包装和箱皮重相加", "Method 2: cargo, packing and tare added"}}},
	{Field: "sea.vgm.response", Values: []EnumValue{{"ACCEPTED", "已接受", "Accepted"}, {"REJECTED", "被拒", "Rejected"}}},
	{Field: "sea.carrier_fact.kind", Values: []EnumValue{{"LOADED_ON_BOARD", "已装船", "Loaded on board"}, {"DEPARTED", "已开航", "Departed"},
		{"ROLLED", "甩柜", "Rolled"}, {"DISCHARGED", "已卸船", "Discharged"}}},
	{Field: "sea.seal.kind", Values: []EnumValue{{"CARRIER", "船公司封", "Carrier"}, {"SHIPPER", "发货人封", "Shipper"}, {"CUSTOMS", "海关封", "Customs"}}},
	{Field: "book.capacity_reason", Values: []EnumValue{{"INITIAL", "首次确认", "Initial"}, {"PARTIAL_CONFIRMATION", "部分确认", "Partial confirmation"},
		{"SCHEDULE_CHANGE", "班期变更", "Schedule change"}, {"ROLLOVER", "顺延到下一班", "Rollover"}, {"CARRIER_REDUCED", "承运人减少舱位", "Carrier reduced"},
		{"SPLIT", "拆分", "Split"}, {"REQUESTED_CHANGE", "按我方要求变更", "Requested change"}}},
	{Field: "book.confirmation_level", Values: []EnumValue{{"OPERATOR_ENTERED_WITH_EVIDENCE", "操作员按证据录入", "Entered by an operator with evidence"}}},
	{Field: "book.reference_type", Values: []EnumValue{{"BOOKING_NUMBER", "订舱号", "Booking number"}, {"MAWB_NUMBER", "主单号", "MAWB number"},
		{"CO_LOAD_REFERENCE", "同行编号", "Co-load reference"}, {"CARRIER_REQUEST_ACK", "承运人受理编号", "Request acknowledgement"}}},
	{Field: "book.cut_off_kind", Values: []EnumValue{{"CARGO_ACCEPTANCE", "收货截止", "Cargo acceptance"}, {"SECURITY_SCREENING", "安检截止", "Security screening"},
		{"DOCUMENTS", "截单（单证）", "Documents"}, {"MANIFEST", "舱单截止", "Manifest"}, {"CY_FULL_CONTAINER", "重箱进港截止", "CY full container"},
		{"SHIPPING_INSTRUCTIONS_DOCUMENTS", "截补料", "Shipping instructions"}, {"VGM", "VGM 截止", "VGM"}, {"CUSTOMS_RELEASE", "截关（放行）", "Customs release"},
		{"HAZARDOUS", "危险品申报截止", "Hazardous"}, {"RECEIVING_COMMENCES", "开港（开始收箱）", "Receiving commences"}}},
	{Field: "ful.operation.kind", Values: []EnumValue{{"ATTACH", "挂分单", "Attach a house"}, {"CHANGE_CONSOLIDATION", "换集拼", "Change consolidation"},
		{"BOOKING_CHANGE", "跟订舱变更", "Follow a booking change"}, {"SHORT_SHIP", "短装", "Short-ship"}, {"REPLAN_OFFLOADED", "甩货改配", "Re-plan offloaded pieces"},
		{"RELEASE_BOOKING", "从主单释放订舱", "Release a booking from the master"}}},
	{Field: "ful.operation.state", Values: []EnumValue{{"RUNNING", "进行中", "Running"}, {"STOPPED", "停住了", "Stopped"}, {"DONE", "已完成", "Done"},
		{"ABANDONED", "已放弃", "Abandoned"}}},
	{Field: "ful.operation.step_state", Values: []EnumValue{{"PLANNED", "待发出", "Planned"}, {"ISSUED", "已发出，结果未记", "Issued"}, {"DONE", "已完成", "Done"},
		{"REFUSED", "被拒绝", "Refused"}}},
	// FIN's receivables (V2.190, 验收标准_阶段11_界面.md 二十一 2)
	{Field: "fin.job.kind", Values: []EnumValue{{"AIR_EXPORT_HOUSE", "空运出口分单", "Air export house"}, {"SEA_EXPORT_LCL_HOUSE", "海运拼箱出口分单", "Sea export LCL house"}}},
	{Field: "fin.job.state", Values: []EnumValue{{"OPEN", "进行中", "Open"}, {"CLOSED", "已关单", "Closed"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "fin.job.recognition", Values: []EnumValue{{"DEPARTURE", "按出发日", "At departure"}, {"MANUAL", "人工修改", "Changed by hand"}}},
	{Field: "fin.job.closure", Values: []EnumValue{{"CLOSE", "关单", "Closed"}, {"REOPEN", "重开", "Reopened"}}},
	{Field: "fin.line.source", Values: []EnumValue{{"QUOTE", "客户报价", "Quote"}, {"RATED", "价卡计价", "Rated"}, {"MANUAL", "手工录入", "Manual"}}},
	{Field: "fin.line.side", Values: []EnumValue{{"SELL", "收入", "Sell"}, {"COST", "成本", "Cost"}}},
	{Field: "fin.sell.status", Values: []EnumValue{{"ESTIMATED", "未开账单", "Not billed"}, {"INVOICED", "已开账单", "Billed"}}},
	{Field: "fin.cost.status", Values: []EnumValue{{"ACCRUED", "已预提", "Accrued"}, {"PARTLY_MATCHED", "部分匹配", "Partly matched"}, {"MATCHED", "已匹配", "Matched"},
		{"RELEASED", "已释放", "Released"}}},
	{Field: "fin.cost.change", Values: []EnumValue{{"AMOUNT_INCREASE", "金额增加", "Amount increased"}, {"AMOUNT_DECREASE", "金额减少", "Amount decreased"}, {"AMOUNT_UNCHANGED", "金额不变", "Amount unchanged"},
		{"CURRENCY_CHANGE", "换了币种", "Currency changed"}, {"DATA_CORRECTION", "更正录入", "Data correction"}, {"CHARGE_CANCELLATION", "费用取消", "Charge cancelled"},
		{"ACCRUAL_TO_ACTUAL_ADJUSTMENT", "预提调成实际", "Accrual to actual"}}},
	{Field: "fin.note.kind", Values: []EnumValue{{"DEBIT_NOTE", "借项账单", "Debit note"}, {"CREDIT_NOTE", "贷项账单", "Credit note"}}},
	{Field: "fin.note.state", Values: []EnumValue{{"ISSUED", "已开出", "Issued"}, {"CANCELLED_BY_CREDIT_NOTE", "已全部冲回", "Cancelled by credit note"}}},
	{Field: "fin.tax.treatment", Values: []EnumValue{{"EXEMPT_INTL_FREIGHT_FORWARDING", "国际货代免税", "Exempt international forwarding"}, {"TAXABLE", "应税", "Taxable"}, {"PASS_THROUGH_DISBURSEMENT", "代收代付（不开票）", "Pass-through disbursement"}}},
	{Field: "fin.terms.basis", Values: []EnumValue{{"INVOICE_DATE", "从开单日起算", "From the invoice date"}, {"END_OF_MONTH", "从月底起算", "From the end of the month"}}},
	{Field: "fin.buyer.kind", Values: []EnumValue{{"CN_ENTERPRISE", "境内企业", "Chinese enterprise"}, {"FOREIGN", "境外买方", "Foreign buyer"}}},
	{Field: "fin.fapiao.type", Values: []EnumValue{{"ORDINARY", "普通发票", "Ordinary fapiao"}, {"SPECIAL", "增值税专用发票", "Special VAT fapiao"}}},
	{Field: "fin.fapiao.state", Values: []EnumValue{{"REQUESTED", "已申请", "Requested"}, {"ISSUED", "已开出", "Issued"}, {"FAILED", "未开成", "Failed"},
		{"RED_LETTERED", "已红冲", "Red-lettered"}}},
	{Field: "fin.rate.type", Values: []EnumValue{{"ESTIMATE", "估算汇率", "Estimate rate"}, {"INVOICE", "开单汇率", "Invoice rate"}, {"ACCOUNTING", "记账汇率", "Accounting rate"}}},
	{Field: "fin.statement.entry", Values: []EnumValue{{"DEBIT_NOTE", "借项账单", "Debit note"}, {"CREDIT_NOTE", "贷项账单", "Credit note"}, {"RECEIPT", "收款", "Receipt"},
		{"RECEIPT_CANCELLED", "收款取消", "Receipt cancelled"}}},
	{Field: "fin.document.change", Values: []EnumValue{{"DOCUMENT_CANCELLED", "单证已取消", "Document cancelled"}, {"DOCUMENT_REPLACED", "换了一份单证", "Document replaced"}, {"DOCUMENT_AMENDED", "单证已更改", "Document amended"}}},
	// FIN's payables and cost pools (V2.191, 验收标准_阶段11_界面.md 二十二 3)
	{Field: "fin.creditor.state", Values: []EnumValue{{"RECORDED", "已登记", "Recorded"}, {"MATCHED", "已匹配", "Matched"}, {"DISPUTED", "争议中", "Disputed"}, {"CANCELLED", "已作废", "Cancelled"}}},
	{Field: "fin.creditor.tax_document", Values: []EnumValue{{"SPECIAL_FAPIAO", "增值税专用发票", "Special VAT fapiao"}, {"ORDINARY_FAPIAO", "普通发票", "Ordinary fapiao"}, {"FOREIGN_INVOICE", "境外发票", "Foreign invoice"}}},
	{Field: "fin.creditor.cancel", Values: []EnumValue{{"DATA_CORRECTION", "自己录错", "Data correction"}, {"CARRIER_CORRECTION", "对方更正或取消", "Corrected by the supplier"}}},
	{Field: "fin.creditor.correction", Values: []EnumValue{{"RED_LETTER_SPECIAL_FAPIAO", "红字专用发票", "Red-letter special fapiao"}, {"RED_LETTER_ORDINARY_FAPIAO", "红字普通发票", "Red-letter ordinary fapiao"},
		{"CREDIT_NOTE", "贷项通知", "Credit note"}, {"CORRECTED_INVOICE", "更正后的发票", "Corrected invoice"}, {"REPLACEMENT_INVOICE", "替换的发票", "Replacement invoice"}}},
	{Field: "fin.accrual.kind", Values: []EnumValue{{"JOB_COST", "作业单的成本", "Job cost"}, {"POOL_COST", "成本池的成本", "Pool cost"}}},
	{Field: "fin.pool.state", Values: []EnumValue{{"OPEN", "进行中", "Open"}, {"CLOSED", "已关闭", "Closed"}}},
	{Field: "fin.pool.mode", Values: []EnumValue{{"AIR", "空运集拼", "Air consolidation"}, {"SEA_LCL", "海运拼箱", "Sea LCL"}}},
	{Field: "fin.pool.method", Values: []EnumValue{{"CHARGEABLE", "计费重量", "Chargeable weight"}, {"GROSS_WEIGHT", "毛重", "Gross weight"}, {"VOLUME", "体积", "Volume"}, {"PIECES", "件数", "Pieces"},
		{"SHIPMENT", "按票平均", "Equally per shipment"}, {"CONTAINER_COUNT", "箱数", "Container count"}, {"TEU", "标准箱（TEU）", "TEU"}, {"REVENUE", "同代码收入", "Revenue of the code"},
		{"MANUAL", "手工分摊", "By hand"}, {"RETAINED", "留在集拼", "Retained on the consolidation"}}},
	{Field: "fin.pool.stage", Values: []EnumValue{{"ACTUAL", "实际装载", "Actual loading"}, {"PLANNED", "计划", "Planned"}}},
	{Field: "fin.pool.party", Values: []EnumValue{{"CARRIER", "承运人", "Carrier"}, {"WAREHOUSE", "仓库", "Warehouse"}, {"OWN_OPERATIONS", "自己的操作", "Own operations"}, {"PENDING", "还没查明", "Not established"}}},
	{Field: "fin.pool.end", Values: []EnumValue{{"DETACHED", "移出集拼", "Detached"}, {"TRANSFERRED", "换到别的集拼", "Transferred out"}, {"SHIPMENT_CANCELLED", "货票取消", "Shipment cancelled"},
		{"TAKEN_BACK", "部分件取回", "Pieces taken back"}}},
	{Field: "fin.pool.bearing", Values: []EnumValue{{"SHARE", "分摊", "Share"}, {"FORMER_SHARE_PENDING", "离开前的份额，待确认", "Former share, pending"}, {"LOSS", "损失", "Loss"}, {"NONE", "不承担", "None"}}},
	{Field: "fin.pool.pending", Values: []EnumValue{{"IN_WORK", "有箱在返工", "A container in rework"}, {"FORMER_SHARE_PENDING", "离开的货物，待归属", "Former share to attribute"}, {"TO_BE_ALLOCATED", "有待分摊的金额", "Amount to allocate"},
		{"EXCEPTION_CAUSE_PENDING", "例外成本的责任方没查明", "Exception's cause not established"}, {"REOPEN_TO_ATTRIBUTE", "要先重开才能归属", "Reopen to attribute"}, {"LINE_NOT_APPORTIONED", "没按现在的成本分摊", "Not apportioned at its cost now"},
		{"LINE_NOT_ON_CURRENT_BASIS", "成本行要按现在的装载重新分摊", "Line not on the current basis"}, {"RELEASE_TO_CONFIRM", "释放待另一人确认", "Release to confirm"}, {"COST_NOT_FINAL", "成本还没定", "Cost not final"},
		{"INVOICE_HELD", "发票有争议或等批准", "Invoice disputed or awaiting approval"}}},
	{Field: "fin.pool.actor", Values: []EnumValue{{"FINANCE", "财务", "Finance"}, {"OPERATIONS", "操作", "Operations"}}},
	{Field: "fin.review.state", Values: []EnumValue{{"OPEN", "待复核", "Open"}, {"RESOLVED", "已复核", "Resolved"}}},
	{Field: "fin.review.outcome", Values: []EnumValue{{"COST_CORRECTED", "成本已更正", "Cost corrected"}, {"NO_CHANGE", "成本没有错", "No change"}}},
	// FIN's credit, receipts and payments (V2.193, 二十四 2)
	{Field: "fin.credit.status", Values: []EnumValue{{"OK", "正常", "OK"}, {"ON_HOLD", "已冻结", "On hold"}, {"NO_ACCOUNT", "没有信用账户", "No account"}}},
	{Field: "fin.credit.hold", Values: []EnumValue{{"MANUAL", "人工冻结", "By hand"}, {"OVER_LIMIT", "超过额度", "Over the limit"}, {"OVERDUE", "逾期未付", "Overdue"}}},
	{Field: "fin.settlement.state", Values: []EnumValue{{"RECORDED", "已登记", "Recorded"}, {"CANCELLED", "已作废", "Cancelled"}}},
	{Field: "fin.settlement.source", Values: []EnumValue{{"BANK", "银行流水", "Bank"}, {"ERP", "ERP 凭证", "ERP"}}},
	{Field: "fin.settlement.cancel", Values: []EnumValue{{"ENTERED_IN_ERROR", "录错了", "Entered in error"}, {"PAYMENT_RETURNED", "银行退回", "Returned by the bank"}}},
	// FIN's month end and settings (V2.194, 二十五)
	{Field: "fin.period.state", Values: []EnumValue{{"OPEN", "可以记账", "Open"}, {"CLOSED", "已关账", "Closed"}}},
	{Field: "fin.posting.kind", Values: []EnumValue{{"AR_INVOICE", "开出借项账单", "Debit note issued"}, {"AR_CREDIT", "开出贷项账单", "Credit note issued"}, {"AP_MATCH", "供应商发票匹配", "Creditor invoice matched"},
		{"REVENUE_RECOGNITION", "确认收入和成本", "Revenue recognition"}, {"POOL_BALANCE", "成本池结转", "Cost pool balance"}}},
	{Field: "fin.posting.status", Values: []EnumValue{{"PENDING", "待发送", "Pending"}, {"SENT", "已发给 ERP", "Sent"}, {"ACKNOWLEDGED", "ERP 已入账", "Acknowledged"}, {"REJECTED", "ERP 退回", "Rejected"}}},
	{Field: "fin.posting.attention", Values: []EnumValue{{"TO_REISSUE", "退回了，要重新出", "To issue again"}, {"WAITING_FOR_PERIOD", "没有可以记账的月份", "No open period"}, {"UNANSWERED", "ERP 超过 4 小时没答复", "Unanswered by the ERP"}}},
	{Field: "fin.posting.side", Values: []EnumValue{{"DEBIT", "借", "Debit"}, {"CREDIT", "贷", "Credit"}}},
	{Field: "fin.posting.subject", Values: []EnumValue{{"@RECEIVABLE", "应收账款", "Receivable"}, {"@PAYABLE", "应付账款", "Payable"}, {"@SUSPENSE", "成本池暂挂", "Suspense"},
		{"@DEFERRED_REVENUE", "递延收入", "Deferred revenue"}, {"@DEFERRED_COST", "递延成本", "Deferred cost"}}},
	{Field: "fin.threshold.status", Values: []EnumValue{{"PROPOSED", "待批准", "Proposed"}, {"APPROVED", "已批准", "Approved"}, {"REFUSED", "未批准", "Refused"}}},
	{Field: "fin.settings.status", Values: []EnumValue{{"PROPOSED", "待批准", "Proposed"}, {"APPROVED", "已批准，还没生效", "Approved"}, {"IN_FORCE", "已生效", "In force"}, {"CANCELLED", "已撤回", "Cancelled"},
		{"REFUSED", "未批准", "Refused"}}},
	{Field: "fin.settings.scope", Values: []EnumValue{{"TENANT", "整个公司", "The company"}, {"LEGAL_ENTITY", "一个法人", "A legal entity"}}},
	{Field: "fin.settings.cancelled_role", Values: []EnumValue{{"CONFIGURER", "提出的一方", "Configurer"}, {"APPROVER", "批准的一方", "Approver"}}},
	{Field: "fin.settings.impact", Values: []EnumValue{{"ALLOWED", "可以", "Allowed"}, {"REFUSED", "不可以", "Refused"}, {"BECOMES_POSSIBLE", "变成可以", "Becomes possible"}, {"BECOMES_REFUSED", "变成不可以", "Becomes refused"},
		{"WOULD_BE_DEFAULTED", "会按默认归到剩下的货", "Would be defaulted"}, {"WOULD_STOP_BEING_DEFAULTED", "不再按默认归属，要有人写明", "Would stop being defaulted"},
		{"KEPT", "金额照旧", "Kept"}, {"RESCALED", "按比例重算", "Rescaled"}, {"STATE_AGAIN", "要重新写明", "To be stated again"}}},
	{Field: "fin.after_the_fact.reason", Values: []EnumValue{{"NO_SECOND_PERSON", "预览和提交是同一个人", "No second person"}, {"NO_VOUCHER", "没附凭证", "No voucher"}, {"MADE_BY_DEFAULT", "按默认归属，没人写明", "Made by default"}}},
	{Field: "fin.after_the_fact.conclusion", Values: []EnumValue{{"ACCEPTED", "认可", "Accepted"}, {"NOT_ACCEPTED", "不认可", "Not accepted"}}},
	// The onboarding and the carriers' inbound messages (V2.195, 二十六 4)
	{Field: "org.onboarding.state", Values: []EnumValue{{"PROPOSED", "等管理员确认", "Proposed"}, {"CONFIRMED", "已确认，还没全部生效", "Confirmed"}, {"COMPLETE", "已完成", "Complete"}, {"WITHDRAWN", "已撤回", "Withdrawn"}}},
	{Field: "org.onboarding.module", Values: []EnumValue{{"NOT_STARTED", "还没提出", "Not started"}, {"PROPOSED", "已提出，等确认", "Proposed"}, {"APPROVED", "已批准", "Approved"}}},
	{Field: "inbound.format", Values: []EnumValue{{"DCSA_TNT", "海运箱货跟踪（DCSA T&T 2.2）", "DCSA Track and Trace 2.2"}, {"AIR_STATUS", "空运状态", "Air status"},
		{"DCSA_BOOKING", "海运订舱通知（DCSA Booking 2.0）", "DCSA Booking 2.0 notifications"}}},
	{Field: "inbound.message.status", Values: []EnumValue{{"TO_DO", "等人处理", "To do"}, {"DONE", "已处理", "Done"}, {"DISMISSED", "已关闭", "Dismissed"}}},
	{Field: "inbound.event.outcome", Values: []EnumValue{{"APPLIED", "已记入", "Applied"}, {"RECORDED", "只留底，不改业务", "Recorded only"}, {"TO_DO", "等人处理", "To do"}}},
	// CUS and DOC's cargo release cases (V2.192, 验收标准_阶段11_界面.md 二十三 3)
	{Field: "cus.filing_kind", Values: []EnumValue{{"EXPORT_DECLARATION", "出口报关", "Export declaration"}, {"HOUSE_MANIFEST", "分舱单", "House manifest"}}},
	{Field: "cus.level", Values: []EnumValue{{"L0", "客户自己报，我们只记回执", "The customer files"}, {"L1", "我们备数据，交给有资质的一方报", "We prepare, a licensed party files"}}},
	{Field: "cus.capability.status", Values: []EnumValue{{"ACTIVE", "生效", "Active"}, {"SUSPENDED", "已暂停", "Suspended"}}},
	{Field: "cus.case.filer", Values: []EnumValue{{"EXPORTER", "客户自己报", "The exporter"}, {"BROKER", "我们安排报关行报", "A broker we arrange"}}},
	{Field: "cus.case.status", Values: []EnumValue{{"OPEN", "待委托", "Open"}, {"IN_PROGRESS", "办理中", "In progress"}, {"RELEASED", "已放行", "Released"}, {"CLEARED", "已结关", "Cleared"}, {"CANCELLED", "已取消", "Cancelled"}}},
	{Field: "cus.entrustment.method", Values: []EnumValue{{"ELECTRONIC", "电子委托", "Electronic"}, {"PAPER", "纸质委托书", "Paper"}}},
	{Field: "cus.document.type", Values: []EnumValue{{"COMMERCIAL_INVOICE", "商业发票", "Commercial invoice"}, {"PACKING_LIST", "装箱单", "Packing list"}, {"SALES_CONTRACT", "销售合同", "Sales contract"}, {"EXPORT_LICENCE", "出口许可证", "Export licence"}, {"CERTIFICATE", "证明文件", "Certificate"}, {"OTHER", "其他", "Other"}}},
	{Field: "cus.declaration.status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"PREPARED", "已定稿", "Prepared"}, {"SUBMITTED", "已交报关行", "With the broker"}, {"ACCEPTED", "海关已受理", "Accepted"}, {"RELEASED", "已放行", "Released"}, {"CLEARED", "已结关", "Cleared"}, {"REJECTED", "被退单", "Rejected"}, {"WITHDRAWN", "已撤单", "Withdrawn"}}},
	{Field: "cus.version.status", Values: []EnumValue{{"DRAFT", "草稿", "Draft"}, {"PREPARED", "已定稿", "Prepared"}, {"SUPERSEDED", "已被新版代替", "Superseded"}}},
	{Field: "cus.hand_over.status", Values: []EnumValue{{"SENT", "已交出，等签收", "Sent"}, {"ACKNOWLEDGED", "对方已签收", "Received"}, {"FAILED", "没交成", "Failed"}, {"UNKNOWN", "不知道收到没有", "Unknown"}, {"BLOCKED", "不能交给这一方", "Blocked"}, {"RETURNED", "海关退回或撤单", "Returned"}}},
	{Field: "cus.hand_over.outcome", Values: []EnumValue{{"ACKNOWLEDGED", "对方签收", "Received"}, {"FAILED", "没交成", "Failed"}, {"UNKNOWN", "不知道收到没有", "Unknown"}, {"NOT_RECEIVED", "查明没收到", "Not received"}, {"RETURNED", "海关退回或撤单", "Returned"}}},
	{Field: "cus.value.source", Values: []EnumValue{{"CASE", "报关案", "The case"}, {"ORG", "组织资料", "Organizations"}, {"COM", "订单", "The order"}, {"DOC", "分单", "The house document"}, {"OPERATOR", "操作员填写", "The operator"}, {"DEFAULT", "默认值", "Default"}}},
	{Field: "cus.receipt.kind", Values: []EnumValue{{"ACCEPTED", "受理", "Accepted"}, {"REJECTED", "退单", "Rejected"}, {"INSPECTION", "查验", "Inspection"}, {"HELD", "扣留", "Held"}, {"RELEASED", "放行", "Released"}, {"CLEARED", "结关", "Cleared"}, {"AMENDMENT_APPROVED", "同意修改", "Amendment approved"}, {"AMENDMENT_REFUSED", "不同意修改", "Amendment refused"}, {"WITHDRAWAL_APPROVED", "同意撤单", "Withdrawal approved"}}},
	{Field: "cus.receipt.source", Values: []EnumValue{{"BROKER", "报关行转来", "The broker"}, {"CARRIER", "承运人转来", "The carrier"}, {"OFFICIAL_UPLOAD", "上传的海关文件", "Customs' own document"}, {"CUSTOMER", "客户说的", "The customer's word"}, {"TRANSMITTER", "舱单传输人转来", "The transmitter"}}},
	{Field: "cus.receipt.status", Values: []EnumValue{{"PENDING", "等核对", "To check"}, {"VERIFIED", "已核对", "Verified"}, {"NOT_MATCHED", "号码对不上", "Not matched"}, {"DISPUTED", "有争议", "Disputed"}, {"UNVERIFIABLE", "只作记录", "Recorded only"}}},
	{Field: "cus.filing.status", Values: []EnumValue{{"SUBMITTED", "已交出", "Submitted"}, {"ACCEPTED", "海关已受理", "Accepted"}, {"RELEASED", "已放行", "Released"}, {"CLEARED", "已结关", "Cleared"}, {"REJECTED", "被退单", "Rejected"}, {"WITHDRAWN", "已撤单", "Withdrawn"}}},
	{Field: "cus.release.status", Values: []EnumValue{{"RELEASED", "海关已放行", "Released"}, {"REVOKED", "放行已收回", "Taken back"}, {"NONE", "还没有放行", "None"}}},
	{Field: "cus.manifest.purpose", Values: []EnumValue{{"FILE", "申报", "File"}, {"DELETE", "删除", "Delete"}}},
	{Field: "cus.manifest.status", Values: []EnumValue{{"OPEN", "进行中", "Open"}, {"ENDED", "已结束", "Ended"}}},
	{Field: "cus.manifest.filing", Values: []EnumValue{{"NOT_FILED", "还没交", "Not filed"}, {"SUBMITTED", "已交传输人，等海关回执", "Submitted"}, {"FILED", "海关已受理", "Filed"}, {"RETURNED", "被退回", "Returned"}, {"DELETED", "海关已删除", "Deleted"}}},
	{Field: "cus.manifest.receipt", Values: []EnumValue{{"ACCEPTED", "受理", "Accepted"}, {"RETURNED", "退回", "Returned"}, {"CHANGE_APPROVED", "同意变更", "Change approved"}, {"CHANGE_REFUSED", "不同意变更", "Change refused"}, {"DELETED", "已删除", "Deleted"}}},
	{Field: "doc.cargo_release.phase", Values: []EnumValue{{"BLOCKED", "受阻", "Blocked"}, {"READY", "可以授权", "Ready"}, {"AUTHORIZED", "已授权放货", "Authorized"}, {"CONDITIONS_CHANGED", "条件变了，要撤销", "Conditions changed"}, {"REVOKED", "已撤销", "Revoked"}, {"EXPIRED", "授权已过期", "Expired"}, {"CLOSED", "已结束", "Closed"}}},
	{Field: "doc.cargo_release.condition", Values: []EnumValue{{"CUSTOMS", "海关放行", "Customs"}, {"DOCUMENT_CONTROL", "单证控制", "Document control"}, {"CREDIT", "信用", "Credit"}, {"SCREENING", "制裁筛查", "Screening"}}},
	{Field: "doc.cargo_release.result", Values: []EnumValue{{"PASSED", "通过", "Passed"}, {"FAILED", "不通过", "Failed"}, {"UNKNOWN", "不知道", "Unknown"}, {"NOT_ENABLED", "没有启用", "Not enabled"}}},
	{Field: "doc.cargo_release.sending", Values: []EnumValue{{"INSTRUCTION", "放货指令", "Release instruction"}, {"REVOCATION", "撤销通知", "Revocation notice"}}},
	{Field: "doc.cargo_release.report", Values: []EnumValue{{"RELEASED", "代理已放货", "Released"}, {"ORIGINAL_SURRENDERED", "正本已在目的港交回", "Original surrendered"}}},
	// why contacts are read (COM logs each read with it; a closed order's only for the last three)
	{Field: "access.purpose", Values: []EnumValue{{"DOCUMENTS", "出运输单证", "Documents"}, {"BOOKING", "向承运人订舱", "Booking"},
		{"OPERATIONS", "提货、送货和异常", "Operations"}, {"ACCOUNTS", "账单和收款", "Accounts"}, {"ORDER_PARTY", "带到订单当事人上", "Order party"},
		{"CUSTOMS_AUDIT", "应对海关稽查", "Customs audit"}, {"LEGAL_CLAIM", "法律主张", "Legal claim"},
		{"DATA_SUBJECT_REQUEST", "本人的个人信息请求", "Data subject request"}}},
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
	return Enumerations{Items: append([]Enumeration{
		named("to_do.module", toDoModules, toDoModuleNames),
		{Field: "to_do.kind", Values: slices.Clone(toDoKinds)},
		{Field: "to_do.severity", Values: []EnumValue{{"HIGH", "高", "High"}, {"MEDIUM", "中", "Medium"}, {"LOW", "低", "Low"}}},
		{Field: "to_do.status", Values: []EnumValue{{"PENDING", "待处理", "Pending"}, {"IN_PROGRESS", "处理中", "In progress"}}},
		named("role", slices.Sorted(maps.Keys(Roles)), roleNames),
	}, append(cloneEnumerations(masterData), cloneEnumerations(commercial)...)...)}
}

func cloneEnumerations(es []Enumeration) []Enumeration {
	out := make([]Enumeration, len(es))
	for i, e := range es {
		out[i] = Enumeration{Field: e.Field, Values: slices.Clone(e.Values)}
	}
	return out
}
