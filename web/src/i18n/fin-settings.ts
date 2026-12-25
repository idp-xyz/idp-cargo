// The Chinese of the finance settings' pages (V2.194; 验收标准_阶段11_界面.md 二十五), a part of the dictionary (zh-CN.ts takes
// it as zhCN.finSettings). The items and their values have their Chinese in FIN's catalogue; what an item is for is said
// here, as the catalogue explains it in English only.

export const finSettings = {
  title: '财务设置',
  tabs: { policy: '本位币与差异限额', rates: '汇率', tax: '税务处理', series: '账单号段', rules: '规则', after: '事后复核', exceptions: '例外和自批' },
  noPolicy: '这个法人还没有财务设置。先定本位币和账套，其他几项才能设。', by: '谁设的', state: '状态', version: '版本', from: '从', until: '到',
  policy: {
    open: '定本位币和账套', openNote: '一个法人只定一次，定了不能改：它的作业单、账单和记账指令都用这个本位币和账套。', currency: '本位币', book: '账套代码', bookHint: 'ERP 里的账套编号，最多 32 个字',
  },
  threshold: {
    title: '成本差异限额', note: '供应商发票和预提的差异，超过“金额”和“预提的百分之几”两者中较大的一个，就要匹配人以外的人批准。没有限额时，任何差异都要批。',
    cols: { amount: '金额', rate: '预提的百分之几', decided: '谁批的' }, inForce: '在用', none: '还没有限额：任何差异都要批。', propose: '改限额', automatic: '收紧，自动生效',
    proposeNote: '比现在严的马上生效；比现在宽的（包括第一次设），要由另一位有权批准设置的人批准以后才生效。', percentHint: '0 到 100，最多两位小数', percentWrong: '百分比写 0 到 100，最多两位小数',
    waiting: (v: number) => `第 ${v} 版在等批准：批准或驳回以前，不能再提新的。`, own: '自己提的不能自己批。', approve: '批准', refuse: '驳回', approveOf: (v: number) => `批准第 ${v} 版限额`, refuseOf: (v: number) => `驳回第 ${v} 版限额`,
    decidedAlready: (by: string) => `${by} 已经处理了这一版。`, is: (amount: string, percent: string) => `${amount}，或预提的 ${percent}，取大的`, done: { propose: '限额已提交。', approve: '限额已批准，现在生效。', refuse: '限额已驳回。' },
  },
  rates: {
    note: '一种汇率在同一段时间只能有一条。估算汇率用于预提，开单汇率用于开账单，记账汇率用于匹配供应商发票。', cols: { no: '序号', type: '种类', rate: '汇率', source: '出处' },
    all: '看过期的', current: '只看在用和以后的', states: { NOW: '在用', LATER: '还没开始', PAST: '已过期' } as Record<string, string>, none: '没有在用的汇率：其他币种的费用折不成本位币。',
    record: '登记汇率', recordNote: '写一个外币等于多少本位币。登记以后不能改；错了，提前结束它，再登记对的。', from: '外币', rate: '汇率', rateHint: (from: string, to: string) => `${from ? `1 ${from} ` : '1 个外币'}等于多少 ${to}，如 7.1300`, rateWrong: '汇率写成大于零的数，最多 12 位小数、15 位数字',
    reads: (from: string, rate: string, to: string) => `1 ${from} = ${rate} ${to}`, validFrom: '开始', validUntil: '结束', untilHint: '到这一刻为止，这一刻起用下一条', periodWrong: '结束要晚于开始，最长一年', source: '出处', sourceHint: '如：中国银行 12 月 1 日中间价',
    end: '提前结束', endOf: (no: number) => `提前结束第 ${no} 条`, endNote: '只能结束一次，时间要在它的有效期内。这一刻以后已经用它折算过费用的，不能结束。', endWrong: '时间要在这条汇率的开始和结束之间', endedWhy: (by: string, why: string) => `${by} 提前结束：${why}`,
    endedAlready: (by: string) => `${by} 已经提前结束了这条汇率。`, done: { record: '汇率已登记。', end: '汇率已提前结束。' },
  },
  tax: {
    note: '开账单时，按开单日在用的税务处理算税。没有税务处理的费用代码开不了账单。', cols: { code: '费用代码', treatment: '税务处理', from: '从哪天起' }, now: '在用', later: '还没到', past: '已换', none: '还没有税务处理：账单开不出来。',
    set: '设税务处理', setNote: '从写的日期起用新的，以前开的账单不变。日期要晚于这个费用代码上一版的开始日期。', rate: '税率', rateHint: '如 6，最多两位小数，不超过 30', rateWrong: '应税的税率大于 0、不超过 30，最多两位小数', nowIs: (text: string, from: string) => `现在这一版：${text}，从 ${from} 起`,
    fromWrong: (from: string) => `要晚于上一版的开始日期 ${from}`, done: '税务处理已设好。',
  },
  series: {
    note: '账单号由系统按号段连着发，不跳号、不重号。借项和贷项各一个号段，定了不能改。', cols: { kind: '哪种账单', template: '格式', first: '第一个号', last: '已用到', sample: '样子' }, none: '还没有号段：账单开不出来。', notUsed: '还没用过',
    register: '定号段', registerNote: '定了不能改，也不能重定，请先看清楚下面的样子。', template: '格式', templateHint: '开头 1 到 10 个大写字母、数字或横线，后面可以用 {yyyy} 或 {yy} 年、{mm} 月、{q} 季，和一个 {seq:5}（5 位流水号）',
    templateWrong: '格式要以 1 到 10 个大写字母、数字或横线开头，恰好有一个 {seq:N}（N 为 4 到 10），用了月或季就要有年', lengthWrong: '整个号码只能有大写字母、数字和横线，5 到 20 个字', first: '第一个号', firstHint: '接着旧系统的号往下发，就写下一个号；否则写 1', firstWrong: '第一个号写正整数，位数不超过流水号的位数',
    firstDate: '第一个号用在哪天的账单', firstDateHint: '流水号按年、季或月重新从 1 开始：说明第一个号属于哪一段', sample: (number: string) => `第一张账单的号码：${number}`, prefixClash: (prefix: string) => `开头不能和另一个号段的 ${prefix} 互相包含`, last: (period: string, n: number) => (period ? `${period}：${n}` : String(n)), done: '号段已定。',
  },
  rules: {
    note: '收紧的变更马上生效；放宽的要由提出人以外、有权批准设置的人批准。', scope: '看哪一级', company: '整个公司', entityScope: (id: string) => `法人 ${id}`, inForce: '现在的规则', cols: { item: '规则', value: '现在', from: '从哪来', change: '哪次变更' },
    fromDefault: '标准设置', fromCompany: '公司设的', fromEntity: '这个法人自己设的', exception: '比公司宽', noEntity: '左上角选一个法人，可以看它自己的规则。',
    propose: '提出变更', proposeFor: (scope: string) => `提出变更：${scope}`, proposeNote: '只改选了新值的几项，其他不动。从严到宽排列；提交以后能看到影响。', keep: (now: string) => `不改（${now}）`, threshold: '金额限额', effective: '什么时候生效', effectiveHint: '空着就是马上（或一批准就）生效', nothing: '至少改一项',
    past: '生效时间不能早于现在', proposed: '变更已提交。', autoApproved: '变更只收紧，已经自动批准。', keepLooser: (names: string, more: number) => `这些法人自己的设置仍比公司宽，不受影响：${names}${more > 0 ? `，另有 ${more} 处没有列出` : ''}。`,
    changes: '变更记录', noChanges: '没有提出过变更：用的都是标准设置。', changeCols: { id: '变更', what: '改什么', why: '原因', proposed: '谁提的', effective: '生效', approved: '谁批的' }, loosening: '放宽', auto: '自动批准', atOnce: '批准以后马上', held: (id: string) => `属于开通 ${id}，在那里确认`, valueWith: (value: string, amount: string) => `${value}（${amount}）`,
    impact: '看影响', hideImpact: '收起影响', impactOf: (id: string) => `变更 ${id} 的影响`, approve: '批准', refuse: '驳回', cancel: '撤回', approveOf: (id: string) => `批准变更 ${id}`, refuseOf: (id: string) => `驳回变更 ${id}`, cancelOf: (id: string) => `撤回变更 ${id}`,
    approveNote: '批准以后按生效时间生效。看清楚下面的影响再批。', refuseNote: '驳回以后这个变更作废，要改得重新提出。', cancelNote: '还没生效的变更可以撤回，撤回以后作废。', ownNote: '这是你自己提的。只有开通时声明过的单一管理员才能批准自己提的放宽，并且要写风险确认；否则请另一位有权批准的人批。', acknowledgement: '风险确认',
    acknowledgementHint: '写明你知道没有第二个人复核，以及打算怎么补查', nowStatus: (status: string) => `这个变更现在是“${status}”，不能再做这一步。`, done: { approve: '变更已批准。', refuse: '变更已驳回。', cancel: '变更已撤回。' },
    about: {
      'fin.F1': '提出开封的人、把票移出或转走的人，能不能自己确认它以前那份成本归谁；要求返工的人，能不能提交返工后的第一次分摊。',
      'fin.F2': '查“谁不能确认”时，只查提交分摊的人，还是连预览的人一起查。', 'fin.F3': '确认归属时，每条都要附凭证，还是只在有金额落到这票货或原集拼时才要。',
      'fin.F4': '分摊是不是都要先预览再提交；还是没有开封、没有票离开时可以一步做完。', 'fin.F6': '还没确认归属的以前那份成本，要不要算进这票货的利润。', 'fin.F7': '异常费用还没定由谁承担时，能不能关成本池。',
      'fin.F8': '提交分摊时没写归属：是退回并给出默认值，还是默认由剩下的货重摊。', 'fin.F9': '归属确认以后费用金额又变了：要重新确认，还是按原比例或原金额沿用。', 'fin.F10': '客户用的信用超过额度时，系统要不要自动冻结它的信用。',
      'fin.F11': '账单逾期多少天以后，系统自动冻结客户的信用。',
    } as Record<string, string>,
  },
  impact: {
    asOf: '如果现在就生效，和现在相比：', none: '没有会变的：现有的成本池、预览和利润都一样。',
    stale: (pool: string, no: number) => `成本池 ${pool} 的第 ${no} 次预览要重新做`, close: (pool: string, now: string, after: string) => `成本池 ${pool} 关池：现在${now}，改后${after}`, defaults: (pool: string, line: number, change: string) => `成本池 ${pool} 第 ${line} 行：${change}`,
    carried: (pool: string, line: number, now: string, after: string) => `成本池 ${pool} 第 ${line} 行已确认的归属：现在${now}，改后${after}`, oneStep: (pool: string, change: string) => `成本池 ${pool} 一步分摊：${change}`, check: (pool: string, no: number, item: string) => `成本池 ${pool} 的第 ${no} 次预览，提交时“${item}”的检查会变`,
    jobs: (n: number) => `${n} 张作业单的利润会变（你没有看利润的权限，不列金额）`, job: '作业单', profitNow: '现在的利润', profitAfter: '改后的利润', jobsTitle: '利润会变的作业单', notAssessed: (n: string) => `这些成本池刚打开，没算进来，请再看一次：${n}`,
  },
  after: {
    note: '每周列出确认过的归属里没有第二个人、没附凭证，或按默认归属的，由财务经理逐周看过并签字。一周从周一 8:00 到下周一 8:00（北京时间）。', week: '哪一周', weekHint: '写成 2026-W52', weekWrong: '写成 2026-W52 这样', previous: '上一周', next: '下一周', list: (week: string) => `${week} 要复核的`, none: '这一周没有要复核的。', notEnded: '这一周还没结束，结束以后才能签字。',
    cols: { pool: '成本池 · 行', shipment: '货票', loss: '落到这票货', exception: '落到原集拼', party: '责任方', voucher: '凭证', people: '提交人 / 预览人', at: '确认时间', reasons: '为什么列出', covered: '复核' }, noVoucher: '没有', noParty: '没写', coveredBy: (by: string, conclusion: string) => `${by}：${conclusion}`, notCovered: '还没复核',
    reviewed: (by: string, conclusion: string, n: number) => `${by} 复核过，${conclusion}，当时 ${n} 条`, changed: '复核以后又多了新的，要再复核一次。', review: '复核签字', reviewOf: (week: string) => `复核 ${week}`, reviewNote: '签字表示这一周列出的都看过了。不认可的要写说明；要改的，用成本池上的操作去改。',
    conclusion: '结论', note_: '说明', noteNeeded: '不认可的要写说明', more: '后面还有：看完全部再签字', ownLines: '这一周有你提交或预览过的，要由另一个人复核签字。', done: '已签字。', pending: '还没复核的周', pendingWeeks: (n: number) => `最近 ${n} 周`, pendingNone: '最近几周都复核过了。', pendingEmpty: (n: number) => `另有 ${n} 周没有要复核的，也还没签过字。`, weekLines: (n: number) => (n > 0 ? `${n} 条` : '没有要看的，也要签字'),
  },
  exceptions: {
    note: '看哪些规则比标准或比公司宽、谁提的谁批的，以及自己批准自己的变更有没有人复核。', from: '批准日期从', to: '到', wrong: '开始不能晚于结束', self: '自己批准自己的变更', selfNone: '这段时间没有。', review: '复核', reviewOf: (id: string) => `复核变更 ${id}`, reviewNote: '逐个复核。不认可的要写说明；复核不会改设置，要改回去就提出新的变更。', reviewed: (by: string, conclusion: string) => `${by}：${conclusion}`, waiting: '还没人复核', approvedBy: '谁批的', approvedAt: '批准时间', acknowledgement: '风险确认', reviewer: '谁复核的', result: '复核',
    looser: '比标准设置宽的', exceptions: '比公司宽的法人', nothing: '没有。', cols: { scope: '范围', item: '规则', value: '现在', than: '标准或公司的', proposed: '谁提的', approved: '谁批的' }, changers: '这段时间提过或批过变更的人', work: '这段时间提交过分摊的人', who: '谁', proposedN: '提出', approvedN: '批准', submittedN: '提交分摊', confirmedN: '其中确认归属',
    declarations: '单一管理员的声明', declaration: (admin: string, by: string, onboarding: string) => `${admin}（开通 ${onboarding}，${by} 确认）`, done: '已复核。',
  },
};
