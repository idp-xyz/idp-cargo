// The Chinese of the settings a tenant chooses (V2.195; 验收标准_阶段11_界面.md 二十六 5 to 8), a part of the dictionary
// (zh-CN.ts takes it as zhCN.settings): what the four sets, FIN's, SEA's, PHY's and EVT's, say alike, and what each says of
// its own. The items and their values have their Chinese in the catalogues; what an item is for is said here, as the
// catalogues explain it in English only.

export const rules = {
    note: '收紧的变更马上生效；放宽的要由提出人以外、有权批准设置的人批准。', scope: '看哪一级', company: '整个公司', entityScope: (id: string) => `法人 ${id}`, inForce: '现在的规则', cols: { item: '规则', value: '现在', from: '从哪来', change: '哪次变更' },
    fromDefault: '标准设置', fromCompany: '公司设的', fromEntity: '这个法人自己设的', exception: '比公司宽', noEntity: '左上角选一个法人，可以看它自己的规则。',
    propose: '提出变更', proposeFor: (scope: string) => `提出变更：${scope}`, proposeNote: '只改选了新值的几项，其他不动。从严到宽排列；提交以后能看到影响。', keep: (now: string) => `不改（${now}）`, threshold: '金额限额', effective: '什么时候生效', effectiveHint: '空着就是马上（或一批准就）生效', nothing: '至少改一项',
    past: '生效时间不能早于现在', proposed: '变更已提交。', autoApproved: '变更只收紧，已经自动批准。', keepLooser: (names: string, more: number) => `这些法人自己的设置仍比公司宽，不受影响：${names}${more > 0 ? `，另有 ${more} 处没有列出` : ''}。`,
    changes: '变更记录', noChanges: '没有提出过变更：用的都是标准设置。', changeCols: { id: '变更', what: '改什么', why: '原因', proposed: '谁提的', effective: '生效', approved: '谁批的' }, loosening: '放宽', auto: '自动批准', atOnce: '批准以后马上', held: (id: string) => `属于开通 ${id}，在那里确认`, heldHalf: (id: string) => `属于开通 ${id}，已经确认，这里还没有生效：先请确认的人在那里补完确认；补不上的再撤回，撤回以后就不能再补了`, heldOver: (id: string) => `属于开通 ${id}，那边已经不等确认了，这个变更却还挂着：撤回它，别的变更才能提`, valueWith: (value: string, amount: string) => `${value}（${amount}）`,
    impact: '看影响', hideImpact: '收起影响', byOnboarding: (id: string, by: string) => `开通 ${id}：${by} 提出，等客户的负责人确认后一起生效`, withdrawnWith: (id: string, by: string) => `${by} 撤回了开通 ${id}，原因在那里`, impactFor: (label: string, id: string) => `${label}：变更 ${id}`, impactOf: (id: string) => `变更 ${id} 的影响`, approve: '批准', refuse: '驳回', cancel: '撤回', approveOf: (id: string) => `批准变更 ${id}`, refuseOf: (id: string) => `驳回变更 ${id}`, cancelOf: (id: string) => `撤回变更 ${id}`,
    approveNote: '批准以后按生效时间生效。看清楚下面的影响再批。', refuseNote: '驳回以后这个变更作废，要改得重新提出。', cancelNote: '还没生效的变更可以撤回，撤回以后作废。', ownNote: '这是你自己提的。只有开通时声明过的单一管理员才能批准自己提的放宽，并且要写风险确认；否则请另一位有权批准的人批。', acknowledgement: '风险确认',
    acknowledgementHint: '写明你知道没有第二个人复核，以及打算怎么补查', nowStatus: (status: string) => `这个变更现在是“${status}”，不能再做这一步。`, done: { approve: '变更已批准。', refuse: '变更已驳回。', cancel: '变更已撤回。' },
    status: '状态', ownWaits: '你提的，要由另一位有权批准的人批', proposeNoImpact: '只改选了新值的几项，其他不动。从严到宽排列。', proposeGroup: (group: string) => `提出变更：${group}`, approveNoImpact: '批准以后按生效时间生效。',
};

export const review = { conclusion: '结论', note_: '说明', noteNeeded: '不认可的要写说明' };

export const exceptions = {
    note: '看哪些规则比标准或比公司宽、谁提的谁批的，以及自己批准自己的变更有没有人复核。', from: '批准日期从', to: '到', wrong: '开始不能晚于结束', self: '自己批准自己的变更', selfNone: '这段时间没有。', review: '复核', reviewOf: (id: string) => `复核变更 ${id}`, reviewNote: '逐个复核。不认可的要写说明；复核不会改设置，要改回去就提出新的变更。', reviewed: (by: string, conclusion: string) => `${by}：${conclusion}`, waiting: '还没人复核', approvedBy: '谁批的', approvedAt: '批准时间', acknowledgement: '风险确认', reviewer: '谁复核的', result: '复核',
    looser: '比标准设置宽的', exceptions: '比公司宽的法人', nothing: '没有。', cols: { scope: '范围', item: '规则', value: '现在', than: '标准或公司的', proposed: '谁提的', approved: '谁批的' }, changers: '这段时间提过或批过变更的人', work: '这段时间提交过分摊的人', who: '谁', proposedN: '提出', approvedN: '批准（含自动批准）', submittedN: '提交分摊', confirmedN: '其中确认归属',
    declarations: '单一管理员的声明', declaration: (admin: string, by: string, onboarding: string) => `${admin}（开通 ${onboarding}，${by} 确认）`, done: '已复核。',
};

export const settings = {
  rules, review, exceptions,
  figure: {
    percent: '百分比', kilograms: '公斤', minutes: '多长时间', other: (unit: string) => `数值（${unit}）`, of: (item: string, what: string) => `${item}：${what}`, percentHint: (max: string) => `如 5 或 2.5，最多两位小数，不超过 ${max}`, wholeHint: (max: string) => `整数，不超过 ${max}`,
    durationHint: (max: string) => `可以只填一格，合起来不超过 ${max}`, days: '天', hours: '小时', minute: '分钟', wrong: (label: string) => `${label}要写成数字`, whole: (label: string) => `${label}要写成整数`, least: (label: string, least: string) => `${label}至少 ${least}；不需要的话，选另一个值`, most: (label: string, most: string) => `${label}不能超过 ${most}`,
    kg: (n: number) => `${n} 公斤`, days_: (n: number) => `${n} 天`, hours_: (n: number) => `${n} 小时`, minutes_: (n: number) => `${n} 分钟`, raw: (n: number, unit: string) => `${n} ${unit}`,
  },
  sea: {
    title: '海运设置', tabs: { rules: '规则', exceptions: '例外和自批' },
    about: { 'sea.S1': '承运人报的装船情况和系统里的记录对不上时，箱子会被拦住，不能定稿。这一项定谁能放行：只有主管，还是有放行权的人写明原因就行。已经放行的不受影响。' } as Record<string, string>,
    impact: {
      takes: '按现在的情况，最早生效：', none: '没有哪个法人的规则会变。', conflicts: (entity: string) => `法人 ${entity} 现在拦着的箱子`, noConflicts: '现在没有拦着的箱子。', cols: { movement: '海运航次', container: '箱', fact: '承运人报告', now: '现在谁能放行', after: '改后谁能放行' }, fact: (no: number) => `第 ${no} 条`,
      who: { ANY_OPERATOR: '有放行权的人，写明原因', SUPERVISOR: '只有主管' } as Record<string, string>,
    },
  },
  phy: {
    title: '仓库设置',
    about: {
      'phy.P1': '收货量出的重量和计划差多少以内不算差异。超过了就记一条重量差异，要有人处理。', 'phy.P2': '收货量出的体积和计划差多少以内不算差异。超过了就记一条体积差异，要有人处理。',
      'phy.P3': '打好的板过磅，和应有的毛重（货、板箱自重、网、绑带、垫料）差多少以内不算差异。和下面的下限比，取大的一个。', 'phy.P4': '打板过磅的容差至少有多少公斤，不管百分比算出来是多少。',
    } as Record<string, string>,
  },
  evt: {
    title: '跟踪设置', note: '这些时间都由公司自己定，系统不给默认值：没有设的就不检查、不开案。要求更严的变更马上生效；放宽的要由提出人以外、有权批准设置的人批准。', fromDefault: '没有设过', noChanges: '没有提出过变更：每一项都还没设，什么都不检查。',
    groups: {
      lead: { title: '截止前的提前量', note: '离截止还有这么久，该登记的还没登记，就开异常案；过了截止，这个案升为高。' },
      overdue: { title: '超期容忍时间', note: '过了预计时间（没有预计就按计划）这么久还没登记，就开异常案。登记了一部分的不算超期。' },
      limit: { title: '异常案的处理时限', note: '开案时按当时的设置定下时限，过了还没关的标为超期。以后改设置，不影响已经开的案。' },
      other: { title: '其他', note: '' },
    },
    about: {
      'evt.LeadHouseManifest': '离分舱单的报送时限还有这么久、海关还没接受，就开案。海运的时限按第一程的截重箱减 24 小时算；订舱没有截重箱时间的，马上开案，提醒去订舱里补。空运的在“其他”里设。',
      'evt.HouseManifestAirLimit': '空运分舱单最晚要在第一程起飞前多久报出。这条规定的空运部分还没核实，所以系统不给默认值。不设就没有时限，也不开案；分舱单上会写“没有设时限”。',
      'evt.BookingUnanswered': '订舱发出以后，承运人这么久没答复，就开异常案。不设就不开案，工作台照旧列出等答复的订舱。',
    } as Record<string, string>,
  },
};
