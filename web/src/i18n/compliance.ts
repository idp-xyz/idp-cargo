// The Chinese of screening and of personal data (V2.196; 验收标准_阶段11_界面.md 二十七 1 to 11), a part of the dictionary
// (zh-CN.ts takes it as zhCN.screening and zhCN.privacy).

export const screening = {
  title: '合规筛查', caseTab: '筛查案',
  tabs: { held: '扣留的', lists: '名单', gate: '筛查门' },
  held: {
    note: '名单命中后被扣住、等第二人复核和已确认命中的交易方和地址。扣住的，接单、订舱、收货照常；筛查门开着时，分单、报关、分舱单和放货会被拦。',
    none: '现在没有扣留的。',
    cut: (n: number) => `只显示 ${n} 个：等决定的在前，扣得最久的最先；确认命中的排在最后。处理掉一些，后面的就补上来。`,
    cols: { subject: '筛的是谁', kind: '种类', status: '状态', level: '最高级别', list: '命中的名单', since: '从什么时候扣住', ops: '' },
    openIt: '打开', open: (what: string) => `打开 ${what} 的筛查案`,
    address: (role: string, slot: string) => `${role}的${slot}`, slots: { ADDRESS: '地址', PICKUP: '提货地址', DELIVERY: '送货地址' } as Record<string, string>, ofOrder: (order: string, what: string) => `订单 ${order} 上${what}`,
  },
  case: {
    title: (id: string) => `筛查案 ${id}`,
    tabs: { now: '现在', history: '历次筛查', decisions: '决定' },
    facts: { subject: '筛的是谁', order: '订单', name: '筛的名称', identifiers: '证件号', country: '国家', status: '状态', screened: '最近一次筛查', reason: '筛查的原因', operator: '订单的操作员' },
    matches: '命中', noMatches: '最近一次筛查没有命中。',
    matchCols: { level: '级别', list: '名单', entry: '名单上的名称', on: '按什么命中', holds: '会不会扣' },
    holds: '扣留', hints: '只提示',
    on: { name: '名称', alias: '别名', identifier: '证件号', confirmed: '以前确认过的条目' } as Record<string, string>,
    entry: (name: string, no: number) => `${name}（第 ${no} 条）`,
    listAt: (title: string, version: number) => `${title} 第 ${version} 版`,
    runCols: { no: '第几次', at: '时间', by: '谁筛的', reason: '原因', outcome: '结果', matches: '命中几条' },
    decisionCols: { no: '序号', run: '针对第几次筛查', kind: '决定', reason: '原因', basis: '依据', report: '报告', by: '谁', at: '时间' },
    noDecisions: '还没有决定。', matchesOf: (no: number, n: number) => `看第 ${no} 次筛查命中的 ${n} 条`, matchesTitle: (no: number) => `第 ${no} 次筛查的命中`,
    changed: '你打开以后，这个筛查案又筛过一次，或者别人已经决定了：关掉这个窗口，重新看一遍。',
    say: {
      HELD: '被扣住了，要合规人员决定：不是同一个人或同一家公司的，放行；确实是的，确认命中。',
      HELD_HIGH: '被扣住了，而且命中的级别是“高”：放行以后还要另一位合规人员复核，才真正放开。',
      PENDING_REVIEW: '已经放行，等另一位合规人员复核；复核以前还是扣着的。',
      CONFIRMED_HIT: '已确认命中，不能再放行。名单把这一条去掉以后，再筛一次才会解除。',
      RELEASED: '已放行。名单换了版本，或资料改了又命中别的条目，会重新扣住。',
      HINT: '只是提示，不扣留。',
      CLEAR: '没有命中。',
    } as Record<string, string>,
    ownOperator: '这张订单是你经手的，不能由你放行或复核。',
    ownRelease: '这次放行是你做的，要由另一位合规人员复核。',
    release: { button: '放行', title: '放行', note: '写明为什么不是名单上的那一个。决定不能改。', reason: '原因', basis: '依据', basisHint: '核对了什么，如营业执照上的统一社会信用代码不同', high: '命中的级别是“高”，你放行以后还要另一位合规人员复核。' },
    review: { button: '复核放行', title: '复核放行', note: '复核通过以后就放开。不同意的不要复核，找放行的人，或确认命中。', reason: '复核意见' },
    confirm: { button: '确认命中', title: '确认命中', note: '确认以后不能再放行，只有名单把这一条去掉、再筛一次才会解除。', reason: '原因', report: '向主管部门报告', detail: '报告编号或为什么不用报', detailHint: '已报告的写编号和日期；不用报的写理由' },
    rescreen: '现在再筛一次',
    done: { release: '已放行。', pending: '已放行，等另一位合规人员复核。', review: '已复核，放开了。', confirm: '已确认命中。' },
  },
  now: {
    button: '合规筛查', title: (what: string) => `筛查 ${what}`, party: '按交易方现在的名称、别名和证件号，对照在用的名单筛一次。', order: '把这张订单上的交易方和另填的地址，对照在用的名单各筛一次。',
    submit: '开始筛查', reason: '为什么现在筛', done: '已经筛过。', cases: '筛查案：', nothingNew: '已经按现在的名称和在用的名单筛过，这次没有新的结果。', heldOnes: '看扣留的',
  },
  lists: {
    note: '名单由一位合规人员导入，另一位核对以后才生效，原来的版本随即作废。没有在用的名单，筛查什么也查不出来。',
    none: '还没有名单。', cols: { title: '名单', kind: '种类', holds: '命中以后', active: '在用的版本', waiting: '等核对的版本' },
    holds: '扣留（中、高级别）', hints: '只提示', noActive: '没有', noWaiting: '没有', version: (n: number, entries: number) => `第 ${n} 版，${entries} 条`,
    import: '导入名单', importNext: '导入新版本',
    rescreen: '重筛一批', rescreenTitle: '重筛一批', rescreenNote: '名单换了版本以后，后台程序会自动把交易方和地址重筛一遍；着急的可以在这里先筛。一次最多 100 个。',
    rescreenMore: '这一批筛完了，还有没筛到的，可以接着筛。', rescreenDone: '都按在用的名单筛过了。', rescreenNext: '接着筛下一批',
  },
  list: {
    tabs: '版本', entriesTab: '条目', facts: { kind: '种类', holds: '命中以后', id: '编号' },
    cols: { version: '版本', status: '状态', entries: '条数', source: '来源', retrieved: '取得时间', sha: '文件的 SHA-256', imported: '谁导入', verified: '谁核对', ops: '' },
    verify: '核对并启用', verifyOf: (n: number) => `核对并启用第 ${n} 版`,
    verifyNote: '启用以前先核对：在“条目”里对照来源公布的名单，看条数对不对，有没有漏的、错的。启用以后原来的版本作废，后台程序按新名单重筛。',
    check: '导入用的文件', checkHint: '不是必填。SHA-256 是导入的人整理的那份文件的，不是来源网站上的。向导入的人要来选上，就在这台电脑上比对，不会上传。',
    same: (n: number) => `是同一份文件：SHA-256 和条数（${n} 条）都对得上。`, differs: '不是同一份文件：SHA-256 或条数对不上。向导入的人问清楚再启用。',
    entries: {
      note: '和来源公布的名单对照：挑几条按名称或证件号查，看写得对不对，再看总数。', version: '哪一版', versionOf: (n: number, status: string, entries: number) => `第 ${n} 版（${status}），共 ${entries} 条`, text: '名称、别名或证件号', none: '没有这样的条目。',
      see: '看条目', seeOf: (n: number) => `看条目：第 ${n} 版`, cols: { no: '序号', name: '名称', aliases: '别名', identifiers: '证件号', country: '国家', raw: '原文' },
    },
    own: '这一版是你导入的，要由另一位合规人员核对。', verified: '已启用。', waits: '有一版在等核对，核对以后才能再导入。',
  },
  import: {
    title: '导入名单', titleOf: (title: string) => `导入 ${title} 的新版本`,
    note: '导入以后先不生效，另一位合规人员核对以后才启用。',
    id: '名单编号', idHint: '字母、数字和 . _ : -，最多 64 个字，以后的版本都用它，如 cn-export-control', idWrong: '名单编号只能用字母、数字和 . _ : -，最多 64 个字，以字母或数字开头', idTaken: '已经有这个编号的名单：打开它，在那里导入新版本',
    kind: '种类', name: '名单叫什么', source: '从哪里取得', sourceHint: '发布名单的网页或文件的地址，以 http:// 或 https:// 开头', sourceWrong: '来源要写网址，以 http:// 或 https:// 开头，最多 500 个字',
    retrieved: '什么时候取得', retrievedLater: '取得时间不能晚于现在',
    file: '名单文件', fileHint: 'CSV（UTF-8 或 GB18030）。第一行是列名：别名、证件号、国家、原文、名称，次序不限，只有名称必填。名称最好放在最后一列（样表就是这样）：内容里漏了引号的逗号，这样都能查出来。一格里有几个别名或证件号的，用分号隔开。',
    columns: ['别名', '证件号', '国家', '原文', '名称'], sample: ['Example Co Ltd;示例', '91310000XXXXXXXXXX', 'CN', '名单上的原文', '示例公司（填好以后删掉这一行）'],
    template: '下载样表', templateName: '名单样表.csv',
    reading: '正在读文件…', unreadable: '这个文件读不出来：存成 CSV（UTF-8）再试',
    noName: '第一行里没有“名称”这一列', empty: '文件里没有条目', tooMany: (n: number) => `有 ${n} 条，一版最多 20,000 条`, tooLarge: '名单太大，发不出去（最多 16 MB）：去掉“原文”这一列再试',
    unknownColumn: (names: string) => `不认识的列：${names}。改成“别名、证件号、国家、原文、名称”里的，或删掉`,
    sameColumn: (name: string) => `“${name}”这一列有两个`,
    line: (n: number, what: string) => `第 ${n} 行：${what}`,
    problems: { name: '没有名称', nameLong: '名称超过 500 个字', aliasLong: '有别名超过 500 个字', aliases: '别名超过 50 个', idLong: '有证件号超过 64 个字', ids: '证件号超过 50 个', country: '国家要写两个字母的代码，如 US', rawLong: '原文超过 4000 个字', quote: '引号没有配对', cells: '格数和第一行不一样：内容里有逗号的，这一格要用英文双引号括起来；后面空着的格也要留着逗号，整列都空的可以把这一列删掉', space: '有一格以空格开头，像是前面名字里的逗号没有用英文双引号括起来，后半截成了这一格：给整个名字加上引号；只是多打了空格的，删掉空格', idNumber: '证件号被表格软件写成了科学计数（如 9.13E+17），后面的数字已经丢了：把这一列设成文本，重新填' },
    moreProblems: (n: number) => `还有 ${n} 行有错。`, wrong: (n: number) => `有 ${n} 行有错，一条也不会导入。改好文件再选一次。`,
    read: (n: number, sha: string) => `读到 ${n} 条，文件的 SHA-256 是 ${sha}`,
    preview: '头几条', previewCols: { name: '名称', aliases: '别名', identifiers: '证件号', country: '国家' },
    kept: (title: string, n: number) => `名单“${title}”，${n} 条，没有列出来`,
    submit: '导入', done: (n: number) => `已导入第 ${n} 版，等另一位合规人员核对。`,
  },
  gate: {
    note: '筛查门开着时，分单的签发和发送、交报关资料、交分舱单和放货，都要求涉及的交易方和地址没有被扣留。',
    on: '筛查门开着', off: '筛查门没有开', never: '从来没有开过。',
    enable: '打开筛查门', disable: '关闭筛查门',
    enableNote: '打开以后，没筛过的交易方和地址一律按扣留处理，直到筛过为止。后台程序会马上开始筛，每 5 分钟约 100 个，交易方多的要等很久；这段时间里单证、报关和放货可能被拦。先在“名单”里用“重筛一批”都筛过，再打开。',
    noList: '现在没有在用的名单：打开以后筛查查不出什么，但没筛过的照样会被拦。先导入并核对名单。',
    disableNote: '关闭以后，被扣留的交易方也能出单、报关和放货。写明原因，会一直留着。',
    versions: '历次变更', cols: { version: '版本', enabled: '开关', reason: '原因', by: '谁', at: '时间' }, onText: '打开', offText: '关闭',
    done: { on: '筛查门已打开。', off: '筛查门已关闭。' },
  },
};

/** Why the worker screened, which it writes in English (bootstrap/evt_worker.go); a person's own reason as it is. */
export function runReason(reason = ''): string {
  const whole: Record<string, string> = {
    'COM: an order party set': '订单上的交易方或地址改了',
    "a list's new version made active": '名单换了在用的版本',
    'the screening gate set': '筛查门开了或关了',
    'the screening gate set: a shipment in flight': '筛查门开了或关了：补筛在途货票的交易方和地址',
    "the sweep: not screened against the lists' active versions": '后台定期检查：还没有按在用的名单筛过',
  };
  return whole[reason] ?? (/^ORG: \w+\.v\d+$/.test(reason) ? '交易方的资料有变动' : reason);
}

/** What the platform writes itself on a request, in English (bootstrap/personal_data.go): the note of its opening, of a
 * copy, and why a place's values are not in a copy; a person's own note as it is. */
export function requestNote(note = ''): string {
  let m: RegExpExecArray | null;
  if ((m = /^(\d+) places found(?:; ([A-Z, ]+) listed only their first (\d+): .*)?$/.exec(note)))
    return `找到 ${m[1]} 处${m[2] ? `；${m[2].split(', ').map((c) => privacy.contexts[c] ?? c).join('、')}只列了前 ${m[3]} 处：缩小查找范围，另登记一个请求` : ''}`;
  if ((m = /^a copy of hits ([\d, -]+?)(?: and (\d+) more)?$/.exec(note))) return `副本包括第 ${m[1]!.replaceAll(', ', '、')} 处${m[2] ? `，还有 ${m[2]} 处没有写出来` : ''}`;
  if (/^the dispatch sent the contact/.test(note)) return '这次发送把上面找到的联系人给了收件方；发送记录里只有编号，没有联系方式。';
  if (/^nothing is kept now at this place/.test(note)) return '这里现在已经没有了：登记请求以后清除的。';
  if ((m = notRead.exec(note)) && privacy.contexts[m[1]!]) return `${privacy.contexts[m[1]!]}没能读出来。副本里没有这一处，过一会儿再生成一次。`;
  return note;
}

/** The note of a place a context could not read: its name and its own error, which is for whoever looks into it and never
 * in the copy (V2.196's review, L3). */
export const notRead = /^([A-Z]+): /;

export const privacy = {
  title: '个人信息',
  contexts: { ORG: '交易方资料', COM: '订单', SEA: '箱子的 VGM', DOC: '单证发送', PLATFORM: '登录过的用户' } as Record<string, string>,
  tabs: { requests: '本人的请求', due: '到期的订单联系人', transfers: '出境登记' },
  requests: {
    note: '有人要求查阅、更正或删除自己的个人信息时，在这里登记。平台找出保存了这个人信息的地方；登记的内容里不留姓名和联系方式。',
    status: '状态', none: '没有请求。', cut: (n: number) => `只列出 ${n} 个，按状态筛选看其余的。`,
    cols: { id: '请求', kind: '要求', reference: '工单号', status: '状态', places: '找到几处', opened: '登记', closed: '结案' },
    open: {
      button: '登记请求', title: '登记个人信息请求', note: '填本人给的姓名、电话或邮箱，至少一样。只用来查找，不保存。',
      kind: '要求', reference: '工单号', referenceHint: '邮件或工单的编号，不要写姓名和联系方式，最多 100 个字', name: '姓名', phone: '电话', phoneHint: '至少 7 位数字', email: '邮箱', least: '姓名、电话、邮箱至少填一样', phoneShort: '电话至少 7 位数字',
      kept: (reference: string, fields: string) => `工单号 ${reference}，按${fields}找。填的内容这里不显示。`,
    },
  },
  request: {
    title: (id: string) => `请求 ${id}`, tabs: { places: '找到的地方', log: '处理记录' },
    facts: { kind: '要求', reference: '工单号', lookedFor: '按什么找', opened: '登记', closed: '结案', outcome: '处理结果' },
    values: { name: '姓名', phone: '电话', mobile: '手机', email: '邮箱', contact: '找到的联系人', purposes: '用途', status: '状态', role: '在订单上是', roles: '角色', source: '从哪来' } as Record<string, string>,
    sources: { ORG: '交易方的通讯录', ORDER: '只登记在这张订单上' } as Record<string, string>,
    incomplete: (names: string) => `${names}里的地方太多，没有列全：用更完整的姓名、电话或邮箱另登记一个请求。`,
    nothing: '哪里都没有找到这个人的信息。', placesTitle: '找到的地方',
    cols: { choose: '是本人', no: '序号', where: '在哪里', matched: '按什么对上', versions: '第几版', check: '核对', act: '' },
    toCheck: '只有姓名或电话对上，可能是别人：先核对', choose: (no: number) => `第 ${no} 处是本人`,
    places: { PARTY_CONTACT: (s: string, i: string) => `交易方 ${s} 的联系人（${i}）`, ORDER_CONTACT: (s: string, i: string) => `订单 ${s} 上${i}的联系人`, VGM_SIGNATORY: (s: string) => `箱子 ${s} 的 VGM 签字人`, DISPATCH_CONTACT: (s: string) => `单证发送 ${s}`, PERSON: (s: string) => `登录过的用户 ${s} 的姓名（要更正，在身份平台改；登录后跟着改）` } as Record<string, (subject: string, item: string) => string>,
    next: {
      ACCESS: '核对后勾选确实是本人的，生成副本交给本人；本人确认以后结案。', CORRECTION: '核对后到相应的页面更正，在这里备注做了什么，再结案。',
      DELETION: '核对后到相应的页面清除。订单的联系人在保留期内不能清除，向本人说明；在这里备注做了什么，再结案。', CLOSED: '已经结案，不能再改。',
    } as Record<string, string>,
    copy: {
      button: '生成副本', title: '生成副本', note: '读出勾选的几处现在保存的内容，每一处都会记下是谁为本人的请求读的。副本只显示这一次，不留在平台上。', none: '先勾选确实是本人的', chosen: (n: number) => `已勾选 ${n} 处。`, unchecked: (nos: string) => `第 ${nos} 处只有姓名或电话对上。确认是本人的才放进副本，不然会把别人的信息给出去。`, sure: '这几处我都核对过，是本人的',
      sureNeeded: '先核对，再勾选“这几处我都核对过，是本人的”',
      shown: '本人的个人信息副本', once: '离开这一页就没有了。下载以后只交给本人，不要另存到别处。', download: '下载副本', file: (id: string) => `个人信息副本-${id}.csv`, close: '收起副本', version: (n: number) => `第 ${n} 版`,
      columns: ['在哪里', '第几版', '项目', '内容', '说明'],
    },
    notes: { button: '备注', title: '备注做了什么', note: '写做了什么，不要写姓名和联系方式。', field: '做了什么', hint: '如“联系人已清除”，最多 500 个字' },
    close: { button: '结案', title: '结案', note: '结案以后不能再生成副本、不能再备注。记录保留三年。', field: '处理结果', hint: '怎么答复本人的，最多 500 个字，不要写姓名和联系方式', unanswered: '要求查阅的，还没有生成过副本。' },
    done: { open: '已登记。', copy: '副本在下面。', note: '已备注。', close: '已结案。' },
    logCols: { no: '序号', kind: '做了什么', note: '说明', by: '谁', at: '时间' },
  },
  due: {
    note: '订单关闭或取消以后，联系人为海关备查保留；保留期满就可以清除。清除以后不能恢复，订单的其他内容不变。', none: '现在没有到期的。', cut: (n: number) => `只列出最早到期的 ${n} 张，清除以后再看后面的。`, cols: { order: '订单', until: '保留到', ops: '' },
    erase: '清除联系人', eraseOf: (id: string) => `清除订单 ${id} 的联系人`, eraseNote: '所有版本的联系人一起清除，不能恢复。订单的其他内容不变。', done: (id: string) => `订单 ${id} 的联系人已清除。`,
  },
  transfers: {
    year: '年份', note: '一年里给到境外的个人（同一个人只算一次）。接近十万人时提醒；到十万人，没有标准合同备案或认证就不能再给。',
    facts: { persons: '人数', state: '状态', purged: '满三年已清除的登记', safeguard: '在用的保障', none: '没有登记' },
    record: '登记保障', recordNote: '登记已备案的标准合同，或已取得的认证。登记以后不能改，换了新的就再登记一条。', kind: '种类', reference: '备案号或证书编号', from: '生效', until: '失效', untilHint: '没有期限的空着', untilBefore: '失效要晚于生效', done: '已登记。', open: '长期',
    provisions: '这段时间给到境外的联系人', since: '从', through: '到', wrong: '开始不能晚于结束', noProvisions: '这段时间没有。', cols: { dispatch: '发送', document: '单证', recipient: '收件方', country: '国家', contacts: '联系人', path: '法律依据', prepared: '准备', state: '状态' },
  },
  access: {
    title: '谁看过联系人', show: '看谁看过', hide: '收起', note: '最近的 200 次。', none: '还没有人看过。', cols: { at: '时间', who: '谁', action: '看了什么', purpose: '用途', which: '哪几个联系人', count: '几个联系人', restricted: '关闭以后看的' }, restricted: '是',
  },
  party: {
    consent: '登记同意', consentOf: (name: string) => `登记同意：${name}`, consentNote: '告知本人以后取得的同意。没有同意的，单证发给委托方以外的任何人都不带这个联系人；发到境外的，还要同意出境。再登记一次就换成新的。', basis: '同意从哪来', notice: '告知书版本', noticeHint: '字母、数字和 . _ -，如 2026-01', noticeWrong: '告知书版本只能用字母、数字和 . _ -，最多 64 个字，以字母或数字开头',
    provide: '同意提供给收货人、代理等其他人', abroad: '同意提供到境外',
    consentSays: (basis: string, provide: boolean, abroad: boolean) => `${basis}：${provide ? '可以提供' : '不提供给别人'}、${abroad ? '可以出境' : '不出境'}`,
    erase: '清除', eraseOf: (name: string) => `清除 ${name}`, eraseNote: '这个联系人所有版本的姓名、电话、手机和邮箱都会清除，不能恢复。只是不再用的，停用就行。', order: '订单上带着的同一个联系人不会跟着清除：保留期满以后在“到期的订单联系人”里清除。',
    consented: '同意', done: { consent: '同意已登记。', erase: '已清除。' },
  },
  order: { erase: '清除联系人', until: (at: string) => `联系人保留到 ${at}，到期以后才能清除。` },
};
