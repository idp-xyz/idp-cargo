// The Chinese of the customs, house manifest and cargo release pages (V2.192; 验收标准_阶段11_界面.md 二十三), a part of the
// dictionary (zh-CN.ts takes it as zhCN.customs), with the Chinese of what CUS and DOC say in English: a declaration's
// problems, a receipt's numbers that differ, a time limit's source, a release condition's basis. A text no rule knows
// stays as it is.

/** A declaration's fields as the paper names them. */
export const declarationFields: Record<string, string> = {
  exporter_code: '境内发货人编码', exporter_name: '境内发货人', production_unit_code: '生产销售单位编码', production_unit_name: '生产销售单位',
  declaring_unit_code: '申报单位编码', declaring_unit_name: '申报单位', overseas_consignee: '境外收货人', overseas_consignee_aeo: '境外收货人 AEO 编码',
  customs_of_exit: '出境关别', transport_mode: '运输方式', conveyance: '运输工具名称', voyage: '航次号', bill_number: '提运单号',
  trade_mode: '监管方式', trade_country: '贸易国（地区）', destination_country: '运抵国（地区）', port_of_loading: '装货港', port_of_discharge: '卸货港',
  package_type: '包装种类', packs: '件数', gross_kg: '毛重（公斤）', net_kg: '净重（公斤）', incoterms: '贸易术语', transaction_mode: '成交方式',
  currency: '币制', total_amount: '总价', freight: '运费', insurance: '保费', marks: '标记唛码',
};

/** A goods line's fields. */
export const lineFields: Record<string, string> = {
  hs_code: '商品编号', name: '商品名称', elements: '申报要素', quantity: '成交数量', unit: '成交单位', legal_quantity: '法定数量', legal_unit: '法定单位',
  packs: '件数', gross_kg: '毛重（公斤）', net_kg: '净重（公斤）', unit_price: '单价', total: '总价', currency: '币制', origin: '原产国（地区）',
  destination: '最终目的国（地区）', source_of_goods: '境内货源地',
};

/** A house manifest's fields. */
export const manifestFields: Record<string, string> = {
  house_number: '分单号', master_number: '主单号', 'shipper.name': '发货人名称', 'shipper.code': '发货人企业代码', 'shipper.phone': '发货人电话',
  'shipper.address': '发货人地址', 'shipper.country': '发货人国家', 'consignee.name': '收货人名称', 'consignee.code': '收货人企业代码',
  'consignee.phone': '收货人电话', 'consignee.address': '收货人地址', 'consignee.country': '收货人国家', 'consignee.to_order': '凭指示',
  'notify.name': '通知方名称', 'notify.code': '通知方企业代码', 'notify.phone': '通知方电话', 'notify.address': '通知方地址', 'notify.country': '通知方国家',
  packs: '件数', package_type: '包装种类', gross_kg: '毛重（公斤）', description: '货物描述', port_of_loading: '装货港', port_of_discharge: '卸货港',
  conveyance: '船名或航班', voyage: '航次', document_kind: '分单种类', document_id: '分单编号', document_version: '分单版本', mode: '运输方式',
};

const field = (key: string): string => declarationFields[key] ?? manifestFields[key] ?? key;
const beijing = (at: string): string => (Number.isNaN(Date.parse(at)) ? at : `${new Date(at).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })}（北京时间）`);
const caseStates: Record<string, string> = { OPEN: '待委托', IN_PROGRESS: '办理中', RELEASED: '已放行', CLEARED: '已结关', CANCELLED: '已取消' };
const lineSays: Record<string, string> = {
  'the HS code is 10 digits': '商品编号要 10 位数字',
  'the name, declared elements, units and domestic source of goods are given': '商品名称、申报要素、成交和法定单位、境内货源地都要填',
  'the quantity is above zero, with at most 5 decimals': '成交数量要大于 0，最多 5 位小数',
  'the legal quantity is above zero, with at most 5 decimals': '法定数量要大于 0，最多 5 位小数',
  'the gross and net weights are kilograms above zero, with at most 3 decimals': '毛重和净重写公斤，要大于 0，最多 3 位小数',
  'the net weight is above the gross weight': '净重超过了毛重',
  'the packs are not below zero': '件数不能小于 0',
  'the unit price is above zero, with at most 4 decimals': '单价要大于 0，最多 4 位小数',
  'the total is above zero, with at most 2 decimals': '总价要大于 0，最多 2 位小数',
  'the currency is the header\'s': '币制要和表头一样',
  'the origin and final destination are ISO 3166 alpha-2 codes': '原产国和最终目的国写两位字母的国家代码，如 CN、US',
};

/** What CUS and DOC say, by the text's form; the first rule that fits gives the Chinese. */
const says: ReadonlyArray<readonly [RegExp, (...m: string[]) => string]> = [
  // a declaration's and a house manifest's problems (cus domain, Problems and ManifestProblems)
  [/^line (\d+): (.+)$/, (n, what) => `第 ${n} 行：${lineSays[what!] ?? what}`],
  [/^([a-z_.]+) is missing$/, (f) => `没有填${field(f!)}`],
  // a house manifest's reminders (V2.201, ManifestReminders)
  [/^([a-z_.]+) is not given$/, (f) => `没有填${field(f!)}`],
  [/^gross weight is missing$/, () => '没有毛重'],
  [/^a consignee to order takes a notify party$/, () => '收货人是“凭指示”的，要有通知方'],
  [/^customs_of_exit is a customs district's four digits$/, () => '出境关别写 4 位的关区代码，如 2233'],
  [/^trade_mode is four digits$/, () => '监管方式写 4 位代码，如 0110'],
  [/^([a-z_]+) is an ISO 3166 alpha-2 code$/, (f) => `${field(f!)}写两位字母的国家代码，如 US`],
  [/^transaction_mode is one of (.+)$/, (of) => `成交方式是 ${of} 之一`],
  [/^currency is an ISO 4217 code$/, () => '币制写三位字母的代码，如 USD'],
  [/^([a-z_]+) is an amount with at most 2 decimals$/, (f) => `${field(f!)}写金额，最多 2 位小数`],
  [/^marks are at most 400 characters$/, () => '标记唛码最多 400 个字'],
  [/^a declaration has goods lines$/, () => '还没有商品行'],
  [/^the lines' packs \((.+)\) are not the header's \((.+)\)$/, (a, b) => `各行件数合计 ${a}，和表头的 ${b} 不一样`],
  [/^the lines' ([a-z_]+) \((.+)\) is not the header's \((.+)\)$/, (f, a, b) => `各行${field(f!)}合计 ${a}，和表头的 ${b} 不一样`],
  [/^([a-z_]+) is above zero, with at most (\d) decimals$/, (f, n) => `${field(f!)}要大于 0，最多 ${n} 位小数`],
  [/^the net weight is above the gross weight$/, () => '净重超过了毛重'],
  // a receipt's numbers that differ (mismatches)
  [/^(?:bill|house) number "([^"]*)" is not "([^"]*)", of the version handed over$/, (a, b) => `回执上的单号是 ${a}，交出去的那一版是 ${b}`],
  [/^unified number "([^"]*)" is not "([^"]*)", as receipt (\S+) states$/, (a, b, r) => `统一编号是 ${a}，回执 ${r} 上是 ${b}`],
  [/^declaration number "([^"]*)" is not "([^"]*)", as receipt (\S+) states$/, (a, b, r) => `报关单号是 ${a}，回执 ${r} 上是 ${b}`],
  // a hand-over blocked (PartyInForce)
  [/^CUS_BROKER_NOT_IN_CAPABILITY: legal entity (\S+) has no (export declaration|house manifest) capability in force at L1$/, (le, k) => `法人 ${le} 没有生效的 L1 ${kindOf(k!)}申报能力`],
  [/^CUS_BROKER_NOT_IN_CAPABILITY: (\S+) is not listed as valid by the (export declaration|house manifest) capability in force (now|at the filing's time) \(version (\d+), (\w+)\)$/,
    (p, k, w, v, l) => `${p} 不在${w === 'now' ? '现在' : '交接当时'}生效的${kindOf(k!)}申报能力里（第 ${v} 版，${l}）`],
  [/^customs (REJECTED|RETURNED)$/, () => '海关退单'],
  [/^customs WITHDRAWAL_APPROVED$/, () => '海关同意撤单'],
  // a version's reason written by the platform (ReconcileHouseManifests), and an end
  [/^DOC's house document (\S+) version (\d+)$/, (id, v) => `分单 ${id} 的第 ${v} 版`],
  [/^the house document is cancelled$/, () => '分单已取消'],
  [/^the house is under master (\S*) now, not (\S*)$/, (now, was) => `这票货现在挂在主单 ${now || '（没有）'} 下，不在 ${was} 下了`],
  [/^deleted by customs: receipt (\S+)$/, (r) => `海关已删除（回执 ${r}）`],
  // a time limit's source (manifestLimit; the departure is in one recorded before V2.201 only)
  [/^booking (\S+) line (\d+) leg 1 (ETD|ETD \(no CY cut-off\)|\S+) (\S+), less 24 hours \(.*\)$/, (b, l, w, at) => `订舱 ${b} 第 ${l} 行的${whenOf(w!)} ${beijing(at!)}，减 24 小时（海关总署令第 172 号第二十一条）`],
  [/^booking (\S+) line (\d+) leg 1 (\S+) (\S+), less (\d+) min \((\S+), (.*), not verified\)$/, (b, l, w, at, n) => `订舱 ${b} 第 ${l} 行的${whenOf(w!)} ${beijing(at!)}，减 ${n} 分钟（跟踪设置里的时限，待核对）`],
  // a release version's reason (follow)
  [/^receipt (\S+) \((\w+)\) disputed: (.+)$/, (r, k, why) => `回执 ${r}（${receiptKinds[k!] ?? k}）标了争议：${why}`],
  [/^held: receipt (\S+) \((\w+)\) at (\S+)$/, (r, k, at) => `海关${receiptKinds[k!] ?? k}：回执 ${r}，${beijing(at!)}`],
  [/^receipt (\S+) \((\w+)\) changed what the release rests on: issued again$/, (r, k) => `回执 ${r}（${receiptKinds[k!] ?? k}）改变了放行的依据，重新出了一版`],
  [/^the case is no longer released: receipt (\S+) \((\w+)\)$/, (r, k) => `因为回执 ${r}（${receiptKinds[k!] ?? k}），这个报关案不再是已放行`],
  // a release case's conditions (doc application, releaseCheck; bootstrap, CustomsRelease)
  [/^CUS: release evidence version (\d+) of case (\S+) in force$/, (v, c) => `报关案 ${c} 的放行证据第 ${v} 版有效`],
  [/^CUS: customs holds a filing of case (\S+)$/, (c) => `海关正在查验或扣留报关案 ${c} 的货：等报关行转来结果`],
  [/^CUS: case (\S+) is (\w+), customs has not released it \(DDD-030\)$/, (c, s) => `报关案 ${c} 是“${caseStates[s!] ?? s}”，海关还没放行：等放行回执并核对`],
  [/^FUL does not know the shipment$/, () => '货票那边没有这票货'],
  [/^the orders need no export declaration \((.*)\)$/, (o) => `订单写明不用报关（${o}）`],
  [/^an order needs an export declaration and the shipment has no customs case$/, () => '订单写明要报关，但货票还没有报关案：先在货票页开案'],
  [/^the shipment has no customs case and its orders do not say who files the export declaration$/, () => '货票没有报关案，订单也没写谁来报关：先在订单上写明'],
  [/^no customs source answers DOC$/, () => '没有接上报关的数据'],
  [/^the house document was issued again \(version (\d+)\) after the authorization on version (\d+): revoke it and authorize again$/, (now, was) => `授权时分单是第 ${was} 版，后来又签发了第 ${now} 版：撤销后重新授权`],
  [/^the house document is cancelled$/, () => '分单已取消'],
  [/^an amendment of the house document is open$/, () => '分单正在更正：先签发或放弃更正'],
  [/^the (\d+) originals of version (\d+) surrendered at origin \(telex release\)$/, (n, v) => `第 ${v} 版的 ${n} 份正本已在起运地收回（电放）`],
  [/^none of the (\d+) originals of version (\d+) is surrendered \(DDD-028\)$/, (n, v) => `第 ${v} 版的 ${n} 份正本一份都没收回：等代理报告收回正本，或在分单页收回`],
  [/^original (\d+) of version (\d+) surrendered at destination, as the agent reported$/, (n, v) => `代理报告在目的港收回了第 ${v} 版的第 ${n} 份正本`],
  [/^the consignee is not named: a document to order is released against originals$/, () => '收货人不是记名的：凭指示的分单要凭正本放货'],
  [/^(\w+) of version (\d+): released to the named consignee (.+) \(DDD-029\)$/, (t, v, c) => `第 ${v} 版是${releaseTypes[t!] ?? t}，放给记名收货人 ${c}`],
  [/^FIN: the credit is in order \((.*)\)$/, (d) => `财务的信用结论是正常${d ? `（${d}）` : ''}`],
  [/^FIN holds the credit \((.*)\)$/, (d) => `财务冻结了信用${d ? `（${d}）` : ''}：找财务`],
  [/^FIN has no decision; overridden by (.+?) at (\S+): (.+)$/, (by, at, why) => `财务没有结论，${by} 在 ${beijing(at!)} 写明原因放行：${why}`],
  [/^FIN has no credit decision for (.*); an override with its reason is needed$/, (who) => `财务对 ${who || '委托方'} 还没有信用结论：找财务，或由有权限的人写明原因放行`],
  [/^the tenant's screening gate is not enabled$/, () => '没有启用筛查关卡'],
  [/^held by screening: /, () => '筛查扣留：找合规'],
  [/^screening: the orders' parties and addresses are clear$/, () => '订单的当事人和地址都没有被扣留'],
];

const receiptKinds: Record<string, string> = { ACCEPTED: '受理', REJECTED: '退单', INSPECTION: '查验', HELD: '扣留', RELEASED: '放行', CLEARED: '结关', AMENDMENT_APPROVED: '同意修改', AMENDMENT_REFUSED: '不同意修改', WITHDRAWAL_APPROVED: '同意撤单' };
const releaseTypes: Record<string, string> = { CONSIGNEE_NAMED: '记名收货人', EXPRESS: '电放', SEA_WAYBILL: '海运单', ORIGINALS: '凭正本' };
function kindOf(k: string): string { return k === 'house manifest' ? '分舱单' : '出口报关'; }
function whenOf(w: string): string { return w.startsWith('ETD (') ? '预计开航时间（没有截重箱时间）' : w === 'ETD' ? '预计离港时间' : '截重箱时间'; }

/** The Chinese of a text CUS or DOC wrote; several joined by "; " one after the other. */
export function customsSays(text?: string): string {
  const t = (text ?? '').trim();
  if (!t) return '';
  for (const [form, chinese] of says) {
    const m = form.exec(t);
    if (m) return chinese(...m.slice(1).map((x) => x ?? ''));
  }
  if (t.includes('; ')) return t.split('; ').map(customsSays).join('；');
  return t;
}

const conditionNames: Record<string, string> = { CUSTOMS: '海关放行', DOCUMENT_CONTROL: '单证控制', CREDIT: '信用', SCREENING: '制裁筛查' };

/** The conditions a DOC_RELEASE_BLOCKED names ("CUSTOMS FAILED: basis; SCREENING FAILED: basis"), in Chinese; of a
 * screening hold only that compliance is asked. Empty where it names none. */
export function stoppingSays(detail: string): string {
  const from = detail.search(/\b(?:CUSTOMS|DOCUMENT_CONTROL|CREDIT|SCREENING) (?:FAILED|UNKNOWN): /);
  if (from < 0) return '';
  return detail.slice(from).split(/; (?=(?:CUSTOMS|DOCUMENT_CONTROL|CREDIT|SCREENING) (?:FAILED|UNKNOWN): )/).map((part) => {
    const [, condition = '', result, basis] = /^(\w+) (\w+): ([\s\S]*)$/.exec(part) ?? [];
    return `${conditionNames[condition] ?? condition}${result === 'UNKNOWN' ? '不知道' : '不通过'}：${condition === 'SCREENING' ? '找合规处理' : customsSays(basis)}`;
  }).join('；');
}

/** The label of a changed value: "header.net_kg.value", "line.2.hs_code", "document.version"; a manifest's own key. */
export function changedField(key: string): string {
  const line = /^line\.(\d+)\.(\w+)$/.exec(key);
  if (line) return `第 ${line[1]} 行 ${lineFields[line[2]!] ?? line[2]}`;
  const header = /^header\.(\w+)\.(value|source)$/.exec(key);
  if (header) return `${declarationFields[header[1]!] ?? header[1]}${header[2] === 'source' ? '的来源' : ''}`;
  const doc = /^document\.(\w+)$/.exec(key);
  if (doc) return ({ document_id: '依据的分单', version: '依据的分单版本', sha256: '依据的分单摘要' } as Record<string, string>)[doc[1]!] ?? key;
  return manifestFields[key] ?? key;
}

export const customs = {
  yes: '是',
  no: '否',
  none: '没有',
  noText: (n: number) => `第 ${n} 版`,
  /** the evidence of a record: a file of CUS's or DOC's store, or where it is kept */
  evidence: {
    column: '凭证', open: '下载凭证', opening: '正在下载…', none: '没有凭证',
    fileHint: '海关回执、邮件（.eml）、PDF、截图（PNG、JPEG）；选好就上传',
    or: '没有文件时，写凭证在哪里', orHint: '如 单一窗口 EDI-20261225-001；上传了文件就不用写',
    needed: '请上传凭证文件', neededOr: '请上传凭证文件，或写明凭证在哪里', digest: (sha: string) => `摘要 ${sha.slice(0, 12)}…`,
    notHere: '证据库里没有这份文件（只记了摘要）',
  },
  cases: {
    title: '报关案', show: '看哪些', all: '全部', awaitingCheck: '有回执等核对', held: '被查验或扣留', notReleased: '还没放行',
    note: '一票货一个报关案。状态按已核对的回执算，和案页一致。',
    cols: { id: '案号', shipment: '货票', filer: '谁来报', broker: '报关行', exporter: '出口人', state: '状态', release: '放行证据', receipts: '等核对的回执', opened: '开案时间', legalEntity: '法人', level: '级别', held: '查验或扣留', revision: '版本号' },
    heldTag: '海关查验或扣留', notMatched: (n: number) => `${n} 条号码对不上`, toCheck: (n: number) => `${n} 条等核对`,
    open: '开报关案', openNote: '谁来报、报关行和出口人先从订单取。订单写了的，要改就先改订单。',
    openedAs: (id: string) => `报关案 ${id} 已开`,
    fromOrder: '订单写明', undecided: '订单没有写谁来报，在这里选', brokerOnOrder: '订单上的报关行', chooseBroker: '报关行', brokerHint: '只能选申报能力里登记的报关行',
    noBrokers: '这个法人的出口报关申报能力里没有生效的报关行：找管理员在“申报能力”里登记',
    notListed: (b: string) => `报关行 ${b} 不在这个法人生效的申报能力里：找管理员在“申报能力”里登记，或改订单`,
    disagree: (what: string, values: string) => `这票货的订单对“${what}”写得不一样（${values}）：先在订单上统一`,
    noNeed: (order: string) => `订单 ${order} 写明不用报关，不能开案`,
    exporter: '出口人', exporterHint: '默认是订单的发货人；要有统一社会信用代码或海关编码', readingOrders: '正在读订单…', ordersUnread: '订单没有读到，重试后再提交',
    tabs: { overview: '概况', entrustments: '委托', documents: '随附单证', declarations: '报关单', receipts: '回执', release: '放行证据' },
    facts: { shipment: '货票', orders: '订单', legalEntity: '法人', filer: '谁来报', level: '级别', exporter: '出口人', code: '出口人编码', broker: '报关行', brokerCode: '报关行海关编码', capability: '依据的申报能力', opened: '开案', cancelled: '取消' },
    frozen: '出口人、报关行和编码是开案时的，后来在交易方里改了也不变。', capabilityVersion: (n: number) => `第 ${n} 版`,
    exporterFiles: '客户自己报：这里只记回执，没有委托和报关单。', waitEntrust: '还没有记委托：记了委托才能起草报关单。',
    entrust: '记委托', entrustNote: '记下客户给报关行的委托。已有委托再记，是换一版，要写原因。',
    entrustFields: { method: '委托方式', reference: '委托书编号', from: '有效期起', until: '有效期止', file: '委托书文件' }, untilHint: '不填就是长期', untilBefore: '有效期止要晚于有效期起',
    entrustCols: { version: '版本', method: '方式', reference: '编号', validity: '有效期', by: '记录人', at: '记录时间', reason: '原因' }, noEntrustments: '还没有委托',
    openEnded: '长期', expired: '已过期', notYet: '还没生效',
    addDocument: '加随附单证', newDocumentVersion: '换一版', documentNote: '发票、装箱单、合同、许可证等。同一份换新版要写原因。',
    documentFields: { type: '种类', reference: '单证号码', issuedOn: '出具日期', authority: '出具人或机关', id: '单证编号' },
    documentCols: { id: '编号', version: '版本', type: '种类', reference: '号码', issued: '出具', by: '记录人', at: '记录时间', reason: '原因' }, noDocuments: '还没有随附单证',
    draftDeclaration: '起草报关单', draftNote: '抬头、提运单号、件重取自报关案、组织资料、订单和已签发的分单，其余和商品行在报关单页填。',
    declarationCols: { id: '报关单', state: '状态', version: '最新版本', no: '海关编号', handOvers: '交接次数', created: '起草时间' }, noDeclarations: '还没有报关单',
    releaseCols: { version: '版本', state: '状态', numbers: '报关单号', receipts: '依据的回执', reason: '原因', by: '出具人', at: '时间' },
    noRelease: '还没有放行证据：每份报关单都有已核对的放行回执后自动出具。', releaseNote: '放行证据由回执自动出具和收回，不能手工改。放货案看的就是它。', releaseNow: (n: number) => `第 ${n} 版有效，海关已放行`, revokedNow: '放行已收回，不能放货',
    cancel: '取消报关案', cancelNote: '只有还没交给报关行、也没有回执的案能取消。取消后这票货可以重新开案。', cancelledNow: '报关案已取消',
    done: { entrust: '委托已记', document: '随附单证已记', cancel: '报关案已取消', receipt: '回执已记', verify: '回执已核对', dispute: '回执已标争议' },
    noCase: '这票货还没有报关案。',
  },
  receipts: {
    record: '记回执', recordNote: '把报关行、承运人转来的或海关文件上的内容照样填。',
    cols: { id: '回执', kind: '种类', state: '核对', source: '来源', message: '来源编号', customsAt: '海关时间', numbers: '编号', about: '对应的交接', by: '记录人', reason: '原因', evidence: '凭证' },
    fields: { handOver: '对应的交接', kind: '种类', source: '来源', message: '来源编号', customsAt: '海关时间', unified: '统一编号', declaration: '海关编号', bill: '提运单号', house: '分单号', reason: '海关写的原因', file: '回执文件' },
    customsAtHint: '照回执上写的填，精确到秒：几条回执谁先谁后按它算',
    messageHint: '邮件、报文或文件上的编号。一个编号只记一条回执；同一封邮件里有几条，从第二条起在编号后面加 -2、-3', recordedBefore: (id: string) => `这个来源编号已经记过，是回执 ${id}，没有新记`, declarationHint: '18 位数字；受理回执必填', declarationHintL0: '18 位数字；海关文件必填：说明是哪一份报关单', billHint: '照回执上写的填，系统会和交出去的那一版核对', declarationWrong: '海关编号要 18 位数字', unifiedWrong: '统一编号是 1 到 32 位大写字母或数字',
    second: '这一条要另一个人核对后才算数', atOnce: '编号和交出去的一致就马上算数，不用第二个人核对', wordOnly: '客户说的只作记录，不影响状态',
    handOverOf: (id: string, version: number, status: string) => `${id}（第 ${version} 版，${status}）`, noHandOver: '还没有交给报关行的报关单，不能记回执', noManifestHandOver: '还没有交给传输人，不能记回执',
    verify: '核对', verifyNote: '对着凭证核对种类、海关时间和编号。核对后这条回执就算数，状态和放行证据跟着变。', verifyMine: '这条是你记的，要另一个人核对', verifyAgain: '再核对一次', verifyAgainNote: '编号对不上的，等另一条回执标了争议或改正后，才能核对通过。',
    dispute: '标争议', disputeNote: '标了争议的回执不再算数，不能恢复。要用时重新记一条，来源编号照原来的写。', disputeRelease: '放行证据依据这条回执：标争议后会收回，已授权的放货也要撤销。',
    none: '还没有回执', checks: '核对记录', checkedBy: (by: string) => `${by} 核对`, disputedBy: (by: string, why: string) => `${by} 标了争议：${why}`, differs: (why: string) => `对不上：${why}`,
    unified: '统一编号', declaration: '海关编号', bill: '提运单号', returned: '这条已经退回了交接，不能再标争议',
    customsTime: (t: string) => `海关时间 ${t}`,
  },
  declaration: {
    title: '报关单', tabs: { content: '内容', edit: '填写', changes: '和上一版的差别', handOvers: '交接', versions: '各版本' },
    of: (c: string) => `报关案 ${c}`, version: '版本', source: '来源', value: '内容', header: '表头', lines: '商品行', line: (n: number) => `第 ${n} 行`,
    status: { held: '海关查验或扣留' }, filing: { no: '海关编号', unified: '统一编号', state: '海关那边', amendment: '修改申请' },
    problems: '定稿前要补的', noProblems: '没有缺项，可以定稿', problemsNote: '保存草稿后由系统重新查。',
    prepare: '定稿', prepareNote: '定稿后这一版不能再改。系统会再读一遍报关案、订单和分单，有变化就不让定稿。',
    save: '保存草稿', saveNote: '保存时会重新读取报关案、组织资料、订单和分单。', newVersion: '出新版本', newVersionNote: '在现在的内容上起草下一版，交给报关行的还是原来那版，直到新版定稿并交出。',
    unsaved: '有没保存的修改', discard: '放弃修改', changedElsewhere: '你打开之后，这份草稿被别人存过。要看别人存的，点“放弃修改”。要用你填的盖掉它：保存时会被拦下，点“重新读取”后再保存一次。', leaveNote: '离开这一页，没保存的修改就没有了。', stay: '留在这里', leave: '放弃修改并离开',
    fromSource: (v: string, s: string) => `按${s}：${v}`, noSource: '没有取到，请填写', keepSource: '不填就用取来的值', operatorOnly: '只能在这里填',
    fixed: '取来的值，不能在这里改：在来源那边改了，再保存一次草稿',
    addLine: '加一行', copyLine: '复制这一行', removeLine: '删除这一行', noLines: '还没有商品行', packsWrong: '件数写整数',
    sums: '合计核对', sumOf: (what: string, sum: string, header: string) => `${what}：各行合计 ${sum}，表头 ${header}`, sumMissing: (what: string) => `${what}：有的行还没填好，先不合计`, headerMissing: '还没有填', even: '一致', uneven: '不一致',
    changeCols: { field: '内容', from: '原来', to: '现在' }, noChanges: '和上一版没有差别', firstVersion: '这是第一版',
    pdf: '下载 PDF', pdfNote: '草稿的 PDF 带水印，不能给报关行。', files: (n: number) => `第 ${n} 版`,
    handOver: '交给报关行', handOverNote: (broker: string, v: number) => `把第 ${v} 版的 PDF 发给 ${broker}，再在这里记下已经交出。系统只记录，不会自动发送。`,
    handOverCols: { id: '交接编号', version: '版本', broker: '报关行', status: '状态', at: '交出', outcomes: '结果' }, noHandOvers: '还没有交给报关行',
    blockedNote: '交接被拦下，已记下原因。找管理员更新申报能力后，再交一次。',
    outcome: '记结果', outcomeNote: '记下报关行有没有收到。', outcomeField: '结果', unknownNote: '不知道收到没有时，不能再交同一版：先查明，再记“对方签收”或“查明没收到”。', outcomeReason: '写明怎么没交成或怎么查明的',
    answered: '海关已经回复过这次交接，不能再记没交成。', liveNote: '这一版在报关行那里：要改，等海关退单或同意撤单，或先记没交成。', returnedNote: '海关退回了这一版：出新版本，改好再交。',
    draftFirst: '最新一版还是草稿，先定稿再交。',
    versionCols: { version: '版本', state: '状态', drafted: '起草', prepared: '定稿', reason: '原因', digest: '摘要' },
    done: { save: '草稿已保存', prepare: '已定稿', handOver: '已记下交给报关行', outcome: '交接结果已记' },
    basis: '依据的分单', basisOf: (id: string, v: number) => `${id} 第 ${v} 版`,
  },
  capabilities: {
    title: '申报能力', note: '这个法人能不能把报关或分舱单的数据交给有资质的一方去报。没有登记的按 L0：客户自己报，我们只记回执。', chooseEntity: '先选一个法人', kind: '申报种类',
    now: '现在', levelNow: '现在按', noneYet: '还没有登记，按 L0', versions: '各版本', suspendedNow: '已暂停，按 L0', byLaw: '本系统不以自己的名义向海关申报。',
    cols: { version: '版本', status: '状态', level: '级别', brokers: '名单', reason: '原因', by: '登记人', at: '登记时间' },
    brokers: { EXPORT_DECLARATION: '报关行', HOUSE_MANIFEST: '舱单传输人' } as Record<string, string>,
    brokerCols: { party: '企业', code: '海关编码', validity: '有效期', inForce: '现在有效', evidence: '备案凭证' },
    record: '登记新的一版', recordNote: '新的一版马上代替现在的，名单要写全。已开的报关案不变。', level: '级别', addBroker: '再加一家', removeBroker: '去掉这一家', broker: (n: number) => `第 ${n} 家`,
    from: '有效期起', until: '有效期止', evidence: '备案凭证', keptEvidence: '沿用原来的凭证，换了再上传：', needBroker: 'L1 至少要有一家', twice: (p: string) => `${p} 写了两次`,
    noParties: (role: string) => `交易方里还没有批准过${role}角色的企业`,
    suspend: '暂停', suspendNote: '暂停后按 L0：不能再开由报关行报的案，也不能把数据交出去。已交出的不受影响。恢复要登记新的一版。', done: { record: '新的一版已生效', suspend: '已暂停' },
    onlyAdmin: '只有管理员能登记和暂停。',
  },
  manifests: {
    title: '分舱单', show: '看哪些', all: '全部', toUpdate: '待更新', returned: '被退回', note: '分单签发后自动起草；分单改了、撤了或换了主单，会自动起草下一版。',
    cols: { id: '编号', house: '分单号', master: '主单号', shipment: '货票', filing: '报送', draft: '草稿', deadline: '时限', created: '建立时间', legalEntity: '法人', level: '级别', document: '分单', version: '最新版本', receipts: '等核对的回执', revision: '版本号' },
    needsUpdate: '待更新', lacks: (n: number) => `缺 ${n} 项`, ready: '可以定稿', othersFile: '别人报送（L0）', deleting: '要删除', past: '已过时限', soon: '24 小时内到时限', noDeadline: '没有时限',
    noLimit: { NO_CY_CUT_OFF: (b: string) => `时限未知：订舱 ${b} 没有截重箱时间`, NO_BOOKING: () => '没有时限：还没有确认的订舱', NO_DEPARTURE: () => '没有时限：订舱没有起飞时间', AIR_LIMIT_NOT_SET: () => '没有设时限', AIR_LIMIT_NOT_CHECKED: () => '设为不检查时限', UNKNOWN_AT_HAND_OVER: () => '时限未知：第一次交出时订舱没有截重箱时间' } as Record<string, (bookings: string) => string>,
    noLimitDo: { NO_CY_CUT_OFF: '请操作员在订舱里用“承运人变更”补上“重箱进港截止”，时限就按它减 24 小时算；已经交出的分舱单，算出来比“最晚不会晚于”还晚的不算。订舱正在等取消答复的，先登记取消的结果。', AIR_LIMIT_NOT_SET: '空运的时限在“跟踪设置”的“空运分舱单时限”里设。', AIR_LIMIT_NOT_CHECKED: '在“跟踪设置”的“空运分舱单时限”里设成了不检查。', UNKNOWN_AT_HAND_OVER: '按第一次交出时的船期，只知道时限最晚到什么时候；以后换主单、换船期都不改。过了那个时间再改或删，要写变更申请。' } as Record<string, string>,
    latest: '最晚不会晚于', toBooking: '去订舱',
    masterStarts: '主单号',
    tabs: { content: '内容', handOvers: '交接', receipts: '回执', versions: '各版本' },
    facts: { document: '分单', shipment: '货票', legalEntity: '法人', level: '级别', filing: '报送', deadline: '时限', source: '时限怎么算', noLimit: '怎么补时限', export: '出口报关', end: '结束原因', purpose: '这一版要', version: '版本' },
    parties: { shipper: '发货人', consignee: '收货人', notify: '通知方' }, toOrder: '凭指示：',
    l0: '这个法人的分舱单按 L0：由别人报送，这里只记回执。', ended: (why: string) => `已结束：${why}`,
    problems: '定稿前要补的', problemsNote: '这些要在分单、订单或交易方里补，补好后点“按单证更新”。', noProblems: '没有缺项，可以定稿',
    reminders: '建议补的', remindersNote: '海关不再要求企业代码，没有也可以定稿和交出；知道的话填上更好。',
    export: { WITH_BROKER: '报关数据已交给报关行，还没有海关回执', DECLARED: '已经报关' } as Record<string, string>,
    differs: '和上一版的差别', noDiffers: '和上一版内容一样', deleteNote: '这一版是请海关删除：分单取消了，或货换了主单。传输人删除后，记“已删除”的回执，这份分舱单就结束。',
    reconcile: '按单证更新', reconcileNote: '读取分单现在的数据：有变化就更新草稿或起草下一版，没有变化就什么也不做。', reconciled: '已按单证现在的数据更新', prepare: '定稿', prepareNote: '定稿后这一版不能再改。系统会再读一遍分单，有变化就不让定稿。',
    handOver: '交给传输人', handOverNote: (v: number) => `把第 ${v} 版的 PDF 发给传输人，再在这里记下已经交出。系统只记录，不会自动发送。`, transmitter: '传输人', transmitterHint: '只能选申报能力里登记的传输人', noTransmitters: '这个法人的分舱单申报能力里没有生效的传输人：找管理员在“申报能力”里登记',
    // why a hand-over states its change application, and when it may
    changeWhy: {
      declared: '这票货已经报关：改动或删除已经交过的分舱单，不管时限到没到，都要写变更申请（海关总署令第 172 号第三十条、第三十一条）。',
      late: '已过时限：改动或删除已经交过的分舱单，要写变更申请（海关总署令第 172 号第三十一条）。',
      latest: '时限未知，但最晚的可能时间已经过了：改动或删除已经交过的分舱单，要写变更申请（海关总署令第 172 号第三十一条）。',
      asked: '改动或删除已经交过的分舱单，已过时限或者已经报关的，要写变更申请（海关总署令第 172 号第三十条、第三十一条）。',
    },
    withBroker: '报关数据已经交给报关行，还没有海关回执：先问清报关行报了没有。已经报了的，勾选下面一项，写变更申请。',
    stateChange: '这次要写变更申请', situation: '变更的情形', situationHint: '照变更申请上写的填', changeFile: '变更申请文件', changeColumn: '变更申请',
    handOverCols: { id: '交接编号', version: '版本', transmitter: '传输人', status: '状态', at: '交出', deadline: '当时的时限', outcomes: '结果' }, noHandOvers: '还没有交给传输人',
    pending: '上一次交接还在等传输人或海关答复，答复之前不能再交。', outcomeNote: '记下传输人有没有收到。', done: { prepare: '已定稿', handOver: '已记下交给传输人', outcome: '交接结果已记', receipt: '回执已记', verify: '回执已核对', dispute: '回执已标争议', reconcile: '已按单证现在的数据更新' },
    none: '还没有分舱单。分单签发并定下主单后自动起草。', pdfOf: (n: string, v: number) => `${n}-分舱单-v${v}.pdf`,
  },
  releases: {
    title: '放货', show: '看哪些', all: '全部', note: '授权只是让目的港代理可以放货，不等于已经交货；交货以代理的报告为准。',
    cols: { id: '案号', document: '分单', shipment: '货票', phase: '进展', conditions: '条件', agent: '目的港代理', until: '截止', reported: '代理放货', opened: '开案时间', legalEntity: '法人', type: '放货方式', kind: '分单种类', revision: '版本号' },
    late: '撤销时货已放', open: '开放货案', openNote: '开案时先查一遍四个条件：海关放行、单证控制、信用、制裁筛查。', tabs: { overview: '概况', authorizations: '授权', sendings: '指令和通知', reports: '代理的报告', checks: '检查记录' },
    conditions: '四个条件', checkedAt: (no: number) => `第 ${no} 次检查`, conditionCols: { condition: '条件', result: '结果', basis: '依据', who: '找谁' },
    who: { CUSTOMS: '报关岗：在报关案里看', DOCUMENT_CONTROL: '单证岗：在分单页看', CREDIT: '财务：定信用结论', SCREENING: '合规' } as Record<string, string>,
    check: '再查一遍', checkNote: '现在重新查四个条件，记成新的一次检查。',
    override: '写明原因放行信用', overrideNote: '只在财务没有结论时用。财务冻结了信用的，不能这样放行。记下后请单证岗点“再查一遍”，信用这一条才会通过；以后每次检查都算这条放行。',
    authorize: '授权放货', authorizeNote: '提交时再查一遍条件，都通过才授权，并生成给目的港代理的放货指令。授权不等于已经交货。', agent: '目的港代理', agentHint: '要有“海外代理”角色', noAgents: '交易方里还没有批准过海外代理角色的企业',
    releaseTo: '放给谁', holderHint: '持有正本的人；不填就写“正本的持有人”', holderOf: (v: number) => `第 ${v} 版正本的持有人`, toConsignee: '放给分单上的记名收货人', until: '授权截止', untilHint: '不填就没有截止时间', untilPast: '截止时间要晚于现在', channel: '怎么发给代理',
    revoke: '撤销授权', revokeNote: '撤销后生成给代理的撤销通知，要马上发出去并记下结果。', revokeLate: '代理已经报告放货：这是迟到的撤销，货可能已经交出去了。撤销只作记录，追货要另外处理。',
    close: '结束放货案', closeNote: '代理已放货，或不再放货时结束。还有没用过的有效授权时，先撤销。', phaseNote: { BLOCKED: '有条件没通过，现在不能授权。', READY: '条件都通过了，可以授权。', AUTHORIZED: '已授权给目的港代理。授权不等于已经交货，交货以代理的报告为准。', CONDITIONS_CHANGED: '授权之后条件变了：马上撤销，并通知代理。', REVOKED: '授权已撤销。要再授权，先再查一遍。', EXPIRED: '授权已过期。要再授权，先再查一遍。', CLOSED: '已结束。' } as Record<string, string>,
    delivered: (who: string, at: string) => `代理报告已放货给 ${who}（${at}）`, revokedLate: '这次撤销晚于代理放货，货可能已经交出去了。', unsent: '放货指令或撤销通知还没记发送结果：发给代理后，在“指令和通知”里记下。',
    authCols: { no: '序号', agent: '目的港代理', to: '放给', until: '截止', by: '授权人', at: '授权时间', revoked: '撤销', reason: '撤销原因' }, noAuthorizations: '还没有授权', expired: '已过期',
    sendingCols: { no: '序号', kind: '内容', to: '发给', channel: '方式', status: '发送', at: '生成时间', reference: '发送凭据' }, noSendings: '还没有要发的指令或通知',
    outcome: '记发送结果', outcomeNote: '发给代理后记下结果。不知道有没有发到，就记“不确定”，查明后再记。', outcomeField: '结果', reference: '发送凭据', referenceHint: '邮件编号、签收单号或门户的回执；记“已发出”时必填', pdf: '下载 PDF',
    report: '记代理的报告', reportNote: '照代理发来的邮件或回执填。', reportKind: '报告的事', authorizationNo: '按哪次授权', authorizationOf: (n: number, agent: string) => `第 ${n} 次（${agent}）`, deliveredTo: '货交给了谁', serial: '第几份正本', reportedAt: '代理说的时间', reportedAtHint: '照代理写的填，精确到秒', reportedBefore: '代理说的时间早于这次授权：核对时间，或选对是按哪次授权放的', reportedLater: '代理说的时间晚于现在：核对时间', reportFile: '代理的邮件或回执',
    reportCols: { no: '序号', kind: '报告的事', to: '交给', serial: '正本', reportedAt: '代理说的时间', by: '记录人' }, noReports: '还没有代理的报告', serialOf: (n: number) => `第 ${n} 份`, allSurrendered: '正本都报告过收回了', noAuthorization: '还没有授权，不能记放货',
    checkCols: { no: '序号', at: '检查时间', by: '检查人', version: '分单版本' }, system: '后台程序自动检查', overrides: '信用放行', overrideCols: { no: '序号', reason: '原因', by: '放行人', at: '时间' },
    done: { check: '已重新检查', override: '信用已写明原因放行：请单证岗点“再查一遍”，条件才会更新', authorize: '已授权，放货指令已生成', revoke: '已撤销，撤销通知已生成', outcome: '发送结果已记', report: '代理的报告已记', close: '放货案已结束' }, none: '这份分单还没有放货案。',
    facts: { document: '分单', shipment: '货票', legalEntity: '法人', type: '放货方式', originals: '正本份数', opened: '开案', closed: '结束原因' }, pdfOf: (id: string, no: number) => `${id}-${no}.pdf`,
  },
  document: { tab: '放货和分舱单' },
  shipment: { tab: '报关和放货', caseTitle: '报关案', manifests: '分舱单', releases: '放货案', noRelease: '还没有放货案：分单签发后，在分单页开。', issueFirst: '分单签发后才能开放货案。' },
  consolidation: { title: '报关和分舱单', cols: { shipment: '货票', customs: '报关', release: '海关放行', manifest: '分舱单', cargoRelease: '放货' }, noHouses: '还没有挂货票。', noCase: '没有报关案', noManifest: '没有分舱单', noRelease: '没有放货案' },
  errors: {
    CUS_ANSWERED_BY_CUSTOMS: '海关已经回复过这次交接，不能再记没交成或没收到',
    CUS_BROKER_NOT_IN_CAPABILITY: '这家报关行不在这个法人生效的申报能力里：找管理员在“申报能力”里登记，或换一家',
    CUS_BROKER_NO_CUSTOMS_CODE: '这家企业在交易方里没有海关编码（10 位）：先在“交易方”里登记',
    CUS_CAPABILITY_NOT_ACTIVE: '没有生效的申报能力，不用暂停',
    CUS_CASE_CANCELLED: '报关案已取消，不能再改',
    CUS_CASE_EXISTS: '这票货已经有报关案了：打开那一个，或先取消它',
    CUS_CASE_FILED: '已经交给报关行或有回执，不能取消报关案',
    CUS_CASE_ID_TAKEN: '这个案号已经用过了，换一个',
    CUS_CASE_NOT_IN_PROGRESS: '报关案还没有记委托，或已取消：先记委托，才能起草、修改和交出报关单',
    CUS_CHANGE_APPLICATION_REQUIRED: '已过时限或已经报关：改动或删除已经交过的分舱单，要写变更申请的情形，并上传申请文件',
    CUS_DECLARATION_ID_TAKEN: '这个编号已经用过了，换一个',
    CUS_DECLARATION_INCOMPLETE: '内容不全，还不能定稿：按列出的补上，保存后再定稿',
    CUS_EVIDENCE_UNKNOWN: '凭证文件不对：要先上传给报关，摘要要和上传的一致',
    CUS_EXPORTER_NOT_ACTIVE: '出口人在交易方里不是有效状态：先在“交易方”里启用',
    CUS_EXPORTER_NO_CODE: '出口人没有统一社会信用代码，也没有海关编码：先在“交易方”里登记',
    CUS_FILER_MISMATCH: '谁来报或报关行和订单写的不一样：先改订单，再开案',
    CUS_FILING_BLOCKED: '接收方不在生效的申报能力里，没有交出去，已记下这次被拦：找管理员更新“申报能力”后再交',
    CUS_HANDED_OVER: '最新一版已经在报关行那里：等海关退单或同意撤单，或先记没交成，再改',
    CUS_L2_NOT_OFFERED: '本系统不以自己的名义申报，只能选 L0 或 L1',
    CUS_LEGAL_ENTITY_UNKNOWN: '这不是已核实的本方法人：先在“法人”里核实',
    CUS_MANIFEST_ENDED: '这份分舱单已经结束',
    CUS_MANIFEST_INVALID: '分舱单的内容不对：按原文改',
    CUS_MANIFEST_L0: '这个法人的分舱单按 L0，由别人报送，这里只能记回执',
    CUS_MANIFEST_PENDING: '上一次交接还在等传输人或海关答复：先记下结果或回执',
    CUS_NOT_A_BROKER: '这家企业在这个法人下没有报关行角色：先在“交易方”里批准',
    CUS_NOT_A_TRANSMITTER: '这家企业在这个法人下没有舱单传输人角色：先在“交易方”里批准',
    CUS_INVALID_SCREENING: '筛查的这一步不成立：看原文说的是哪一项（名单的来源、摘要、条目，或原因、依据）',
    CUS_INVALID_GATE: '筛查门已经是这个状态，或关闭时没写原因：重新读取看现在的状态',
    CUS_NOT_HELD: '这个对象现在没有被筛查扣留，或已经处理过',
    CUS_NOT_PREPARED: '只能交最新的、已定稿的一版：先定稿',
    CUS_NO_BROKER: '没有写由哪家报关行报：选一家，或在订单上写明',
    CUS_NO_DECLARATION: '订单写明不用报关，不能开报关案；要报关就先改订单',
    CUS_NO_DRAFT: '最新一版已经定稿了：要改就出新版本',
    CUS_NO_ENTRUSTMENT: '客户自己报的案没有报关行，不用记委托',
    CUS_NO_EXPORTER: '订单没有写发货人：选出口人',
    CUS_NO_FILER: '订单没有写谁来报：在这里选',
    CUS_MESSAGE_RECORDED: '这个来源编号已经记过一条回执，内容和这次的不一样，没有新记。那一条写错了，先给它标争议，再用同一个编号重新记；那一条标不了争议（客户口头说的，或者已经退回了交接的），或者这次的是同一封邮件里的另一条，在编号后面加 -2',
    CUS_NUMBERS_DO_NOT_MATCH: '编号和交出去的那一版（或别的回执）对不上，不能核对通过：写错的那条标争议，再用原来的来源编号重新记',
    CUS_OPERATOR_RELEASE: '经手这张订单的人不能自己解除它的筛查扣留',
    CUS_ORDERS_DISAGREE: '这票货的几张订单写得不一样：先在订单上统一；只是发货人不同的，在这里选出口人',
    CUS_OUTCOME: '这次交接现在不能记这个结果：重新读取看现在的状态',
    CUS_OUT_OF_ORDER: '时间不对：不能早于它所依据的事（如开案、交出、上一次核对），也不能晚于收到',
    CUS_RECEIPT_ACTED_ON: '这条回执已经退回了交接，不能标争议：出新版本再交',
    CUS_RECEIPT_CHECKED: '这条回执已经核对过、标过争议，或是客户说的，不能再这样做',
    CUS_RECEIPT_ID_TAKEN: '这个回执编号已经用过了，换一个',
    CUS_RECEIPT_INVALID: '回执的内容不对：按原文改',
    CUS_RECEIPT_SOURCE: '回执要对应一次交出去的交接（不能是被拦或没交成的）；客户自己报的，只记海关文件或客户说的',
    CUS_SCREENING_HELD: '有当事人或地址被合规筛查扣留：找合规处理',
    CUS_SECOND_COMPLIANCE: '高匹配的解除要另一位合规复核',
    CUS_SECOND_PERSON_REQUIRED: '放行、查验、扣留和上传的海关文件，要由记录人以外的人核对',
    CUS_SHIPMENT_CANCELLED: '货票已取消，不能开报关案',
    CUS_SHIPMENT_NO_ORDER: '货票上没有订单，不能开报关案',
    CUS_SOURCES_CHANGED: '报关案、分单、订单或组织资料在你存草稿之后变了：报关单再存一次草稿，分舱单点“按单证更新”，再定稿',
    CUS_VERSION_RETURNED: '海关退回了这一版：出新版本，改好、定稿，再交',
  },
} as const;
