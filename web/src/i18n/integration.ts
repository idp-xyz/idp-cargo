// The Chinese of the customer onboarding and of the carriers' interface (V2.195; 验收标准_阶段11_界面.md 二十六 9 to 13), a part
// of the dictionary (zh-CN.ts takes it as zhCN.onboardings and zhCN.inbound).

const modules: Record<string, string> = { FIN: '财务', SEA: '海运', AIR: '空运', PHY: '仓库', EVT: '跟踪', BOOK: '订舱' };

export const onboardings = {
  title: '客户开通',
  note: '给新客户选一套规则：顾问提出，客户指定的负责人看过以后确认，财务和海运的设置就一起生效。',
  none: '还没有提出过开通。',
  cols: { id: '开通', profile: '方案', state: '状态', modules: '做到哪一步', proposed: '谁提的', confirmed: '谁确认的' },
  modules,
  moduleState: (module: string, state: string) => `${module}：${state}`, neverInForce: '没有生效',
  waiting: (id: string) => `开通 ${id} 在等确认。确认或撤回以后，才能提新的。`,
  open: (id: string) => `打开开通 ${id}`,
  profiles: { title: '三个方案', item: '规则', differs: '和标准不同', note: '没列出的规则由公司自己定，开通以后在财务设置和海运设置里提。' },
  propose: {
    button: '提出开通',
    title: '提出客户开通',
    note: '提出以后等客户的负责人确认。确认以前，财务和海运的设置不能提别的变更，也不能批。',
    profile: '方案',
    follow: (value: string) => `按方案（${value}）`,
    changedNote: '下面是方案里的每一项，只改和方案不一样的。',
    staff: '财务人数',
    staffHint: '客户自己说的人数，1 到 10000',
    staffWrong: '财务人数要写成 1 到 10000 的整数',
    single: '客户只有一个管理员，没有第二个人能复核',
    singleHint: '勾选以后，负责人确认时要写明这个管理员是谁。他以后放宽设置可以自己批，但要写明风险，并由别人复核。',
    risk: '风险说明',
    riskHint: '写明客户接受了什么，最多 2000 字。负责人确认时要照抄一遍。',
    strictStaff: '严格方案要求提交、预览和确认分摊的是三个人，财务不到三个人的做不下去。',
  },
  facts: {
    profile: '方案', staff: '财务人数', single: '单一管理员', singleYes: '是', singleNo: '不是', admin: '管理员', risk: '风险说明', proposed: '提出', confirmed: '确认', withdrawn: '撤回', reason: '撤回原因', digest: '方案的 SHA-256',
  },
  tabs: { plan: '方案', progress: '做到哪一步' },
  plan: { title: (module: string) => `${module}的规则`, item: '规则', value: '开通以后', standard: '标准', from: '从哪来', byProfile: '方案', byOverride: '单独改的', looser: '和标准不同' },
  progress: { module: '模块', state: '状态', change: '变更', changeStatus: '这个变更现在', version: '设置版本' },
  next: {
    confirm: '等客户的负责人确认。确认以前，财务和海运的设置不能提别的变更，也不能批。',
    ownWaits: '这个开通是你提的，要由客户的负责人确认。',
    half: (names: string, by: string) => `只提到一半：${names}的变更还没有提上，现在不能确认。${by} 提出时的窗口还开着的，在那里再发一次就能补上；关掉了的，撤回这个，换个编号另提。`,
    unfinished: (names: string, by: string) => `已经确认，${names}还没有生效。${by} 再确认一次就能补上；还是不行的，先在设置里撤回这个开通还挂着的变更，再另提一个开通。`,
    complete: '财务和海运的设置都已经生效。以后要改，在财务设置和海运设置里提变更。',
    withdrawn: '已经撤回，不能再确认。要开通就另提一个。',
    halfWithdrawn: (names: string, by: string) => `已经撤回，但${names}的变更还挂着，别的变更提不了。${by} 再撤回一次就能补上；找不到这个人的，在设置里把这个变更撤回也行。`,
  },
  confirm: {
    button: '确认开通', title: (id: string) => `确认开通 ${id}`,
    note: '确认以后，下面这些规则按你的名字批准，马上生效。',
    risk: '风险说明', copy: '照抄风险说明', copyHint: '一个字都不能差', copyWrong: '抄的和风险说明不一样',
    admin: '唯一的管理员', adminHint: '他登录用的用户编号，不能是提出开通的人', adminWrong: '管理员写用户编号，前后不能有空格，最长 128 个字节', adminProposer: '管理员不能是提出开通的人',
    changed: '方案在你打开以后变了：关掉这个窗口，重新看一遍再确认。',
    done: '已经确认，财务和海运的设置都生效了。',
  },
  complete: { button: '补完确认', title: (id: string) => `补完开通 ${id} 的确认`, note: '用你确认时的内容再发一次，只补没做完的，不会重复做。' },
  withdraw: { button: '撤回', title: (id: string) => `撤回开通 ${id}`, note: '撤回以后这个开通作废，不能再确认；要开通就换个编号另提。', done: '已经撤回。' },
  finish: { button: '补完撤回', title: (id: string) => `补完开通 ${id} 的撤回`, note: '用你撤回时的原因再发一次，只补没做完的。' },
};

export const inbound = {
  connections: {
    title: '承运人接口',
    note: '承运人把箱货跟踪、空运状态或订舱答复直接发到系统里。每个承运人的每种格式开一个连接，各有自己的密钥。',
    none: '还没有开过连接。',
    cols: { name: '名称', id: '连接编号', format: '格式', carrier: '承运人', state: '状态', created: '谁开的', changed: '最近改动', ops: '操作' },
    active: '在用', stopped: '已停用',
    create: '新开连接',
    createNote: '开好以后会显示连接编号和密钥，密钥只显示这一次，要马上交给承运人。没有等到结果的，密钥拿不回来：先看列表里有没有这个连接，有就换一次密钥。',
    name: '名称', nameHint: '给自己人看的，最多 100 字', format: '格式', carrier: '承运人',
    stop: '停用', stopOf: (name: string) => `停用连接 ${name}`, stopNote: '马上生效：停用以后，承运人发来的消息一律拒收，直到重新启用。', stopped_: '连接已停用。',
    start: '启用', startOf: (name: string) => `启用连接 ${name}`, startNote: '马上生效：承运人用原来的密钥就能接着发。', started: '连接已启用。',
    rotate: '换密钥', rotateOf: (name: string) => `换密钥：连接 ${name}`,
    rotateNote: '马上生效：旧密钥立刻作废，承运人换上新密钥以前发来的消息都会被拒收。新密钥只显示这一次。没有等到结果的，密钥拿不回来，再换一次。',
    noKey: (id: string) => `连接 ${id} 已经改好，但是密钥只随第一次的回答给出，现在拿不回来了：请再换一次密钥。`,
    messages: '看消息', messagesOf: (name: string) => `看消息：连接 ${name}`,
  },
  key: {
    title: '保存密钥', once: '密钥只显示这一次。关掉这个窗口以后，谁也看不到它，只能换新的。',
    id: '连接编号', key: '密钥（Base64）', address: '发送地址', copy: '复制密钥', copied: '已经复制。', copyFailed: '没能复制，请手工选中再复制。',
    how: '承运人怎么签名',
    headers: [
      'X-Cargo-Message-Id：消息编号，同一条消息重发时不变',
      'X-Cargo-Timestamp：发送时间，Unix 秒',
      'X-Cargo-Signature：sha256= 后面接十六进制的 HMAC-SHA256。密钥先按 Base64 解码；签名的内容是时间、换行、消息编号、换行、正文原文',
    ],
    saved: '我已经把密钥保存好了', close: '关闭', held: '密钥还没有保存，离开这一页就再也看不到了。保存好以后勾选“我已经把密钥保存好了”，关掉这个窗口再走。',
  },
  messages: {
    title: '入站消息',
    none: '没有这样的消息。',
    status: '状态', connection: '连接', all: '全部',
    cols: { received: '收到', connection: '连接', id: '消息编号', status: '状态', attempts: '处理次数', why: '为什么等着' },
    one: (id: string) => `消息 ${id}`,
    noConnection: '链接里没有写是哪个连接的消息。',
    facts: { connection: '连接', format: '格式', id: '消息编号', received: '收到', attempts: '处理次数', digest: '原文的 SHA-256', body: '原文', replayed: '谁重放的', dismissed: '谁关闭的', reason: '关闭原因' },
    notKept: '没有留底：发来的不是 JSON',
    events: '里面的事件', eventCols: { no: '第几个', what: '内容', outcome: '结果', target: '记到哪里', why: '原因', at: '处理时间' },
    original: '原文',
    replay: '重放', replayOf: (id: string) => `重放消息 ${id}`, replayNote: '把原因处理好以后再重放：只重新处理还在等的事件，已经记入的不会再记一遍。',
    dismiss: '关闭', dismissOf: (id: string) => `关闭消息 ${id}`, dismissNote: '关闭以后不再处理，也不能重放。里面还在等的事件要记的，先到对应的单据上手工记。',
    replayed: (done: number, waits: number) => (waits === 0 ? `重放过了，${done} 个事件都处理好了。` : `重放过了，还有 ${waits} 个事件在等，原因见下面。`),
    already: '这条消息已经处理完了，没有再重放。', alreadyClosed: '这条消息已经被别人关闭，没有重放。', dismissed: '消息已关闭。',
    moved: (status: string) => `这条消息现在是“${status}”，不能再做这一步。`,
    unreachable: '这条消息的编号里有不能用在地址里的写法，这里处理不了，请管理员直接调接口处理。',
    tooLong: (max: number) => `原因最多 ${max} 字`,
    targets: { visit: '箱子', movement: '海运运程', execution: '装载执行', consolidation: '集拼', booking: '订舱' },
  },
};

/** A booking's states as the bookings' pages name them (enumerations.go, book.status), for the reasons that name one. */
export const bookingStates: Readonly<Record<string, string>> = {
  DRAFT: '草稿', REQUESTED: '已发送', ACKNOWLEDGED: '承运人已收到', CONFIRMED: '已确认', CHANGE_REQUESTED: '要求变更中', CANCELLATION_REQUESTED: '要求取消中', REJECTED: '被拒绝', DECLINED_BY_CARRIER: '承运人婉拒', CANCELLED: '已取消',
};
const bookingState = (code = '') => bookingStates[code] ?? code;
/** The port an event counts at, a movement by something else than the ocean vessel, and what follows a refusal or an answer. */
const portOf = (side = '') => ({ loading: '起运港', discharge: '目的港' })[side] ?? side;
const carriedBy = (mode = '') => ({ BARGE: '驳船', RAIL: '铁路', TRUCK: '卡车' })[mode.toUpperCase()] ?? mode;
const why = (words = '') => (words ? `（${words}）` : '');
const settled = (text: string) => `是同一个港的，在${text.includes('on the container') ? '这个箱' : '海运作业'}上手工登记；登记以后，或不是同一个港的，关闭这条消息`;
/** The carrier's own words, in parentheses after what it says: they end before what the converter adds, and may hold
 * parentheses and semicolons themselves, or be cut short (V2.200's recheck, N5). "BOOK has no step" and "BOOK records
 * nothing" are of the messages recorded before V2.201. */
const reply = (start: string) => new RegExp(`^${start}(?: \\((.*?)\\)?)?(?=$|: the carrier confirms|; (?:record|the notification|what it confirms|settle the cancellation|BOOK has no step|BOOK records nothing|the carrier may)).*$`, 's');
/** What is said along with a carrier's answer to a change or a cancellation: that it may be an earlier one's, that the
 * content moved as well, that the carrier asks for more. */
const along = (text: string) => [
  /; the notification is of \S+, before the request was sent/.test(text) ? '这条通知比申请发出的时间早，可能答的是更早的一次，先核对时间' : '',
  /; what it confirms differs from capacity version/.test(text) ? '它确认的内容和现在的舱位也不一样，对照原文一并处理' : '',
  /may be the same port under another code/.test(text) ? '港口的代码不同，可能是同一个港，是的话不用管' : '',
  /; the carrier also asks for an update/.test(text) ? '承运人还要求改订舱申请，按承运人的渠道改好再发' : '',
].filter(Boolean).map((x) => `。${x}`).join('');

type Said = (text: string) => string;
type Reason = readonly [pattern: RegExp, text: (m: RegExpExecArray, said: Said) => string];

/** Why an event waits or is recorded only (internal/bootstrap/inbound*.go), in Chinese; said puts a context's refusal in
 * its Chinese. settings.test.tsx reads the Go source and fails on a reason that is not here. */
export const inboundReasons: readonly Reason[] = [
  [/^not converted yet$/, () => '收到了，还没有处理完：重放一次'],
  // what the contexts answered
  [/^BOOK refused it on booking (\S+): (.*?)(?:; the carrier confirms booking number .*)?; record the confirmation by hand /s, (m, said) => `承运人的确认没有记入订舱 ${m[1]}：${said(m[2]!)}。对照原文，在这个订舱上手工登记确认`],
  [/^BOOK refused it on booking (\S+): (.*)$/s, (m, said) => `订舱 ${m[1]} 没有记入：${said(m[2]!)}`],
  [/^(\w+) refused it: (.*)$/s, (m, said) => `${modules[m[1]!] ?? m[1]}没有记入：${said(m[2]!)}`],
  [/^(\w+) is not composed here$/, (m) => `这个系统没有装${modules[m[1]!] ?? m[1]}模块`],
  [/^SEA has no live visit of container (.*)$/, (m) => `海运里没有在用的箱子 ${m[1]}：先登记这个箱子，再重放`],
  [/^SEA has no movement under master bill (.*) of carrier (.*)$/, (m) => `海运里没有承运人 ${m[2]} 的主提单 ${m[1]}：先登记主提单，再重放`],
  [/^AIR has no movement under MAWB (.*)$/, (m) => `空运里没有主运单 ${m[1]}：先登记主运单，再重放`],
  [/^movement (.*) is carrier (.*)'s, not this connection's carrier (.*)$/, (m) => `海运运程 ${m[1]} 的承运人是 ${m[2]}，不是这个连接的承运人 ${m[3]}`],
  [/^MAWB (.*)'s movement is airline (.*)'s, not this connection's carrier (.*)$/, (m) => `主运单 ${m[1]} 的航司是 ${m[2]}，不是这个连接的承运人 ${m[3]}`],
  [/^consolidation (.*) has 0 closed air executions in PHY/, (m) => `集拼 ${m[1]} 的空运装载执行还没有关闭：仓库关闭以后再重放`],
  [/^consolidation (.*) has (\d+) closed air executions in PHY/, (m) => `集拼 ${m[1]} 有 ${m[2]} 个已关闭的空运装载执行，分不清该记到哪一个：到对的那一个上手工登记，再关闭这条消息`],
  [/^a gate event at (.*), not at the movement's port of loading (.*): recorded only$/, (m) => `进出闸的地点是 ${m[1]}，不是起运港 ${m[2]}：只留底`],
  [/^nothing converts it$/, () => '系统不处理这种事件'],
  [/^an event at (.*), which is no port in the location data, and the movement's port of (\S+) is ([^:]*)/, (m) => `事件写的地点 ${m[1]} 在地点数据里不是港口，这个作业的${portOf(m[2])}是 ${m[3]}：${settled(m.input)}`],
  [/^an event at (.*), another port in the country of the movement's port of (\S+) ([^:]*)/, (m) => `事件写的港口 ${m[1]} 和这个作业的${portOf(m[2])} ${m[3]} 在同一个国家，代码不同：${settled(m.input)}`],
  [/^an event at (.*), not at the movement's port of (\S+) (.*): recorded only$/, (m) => `事件的地点是 ${m[1]}，不是这个作业的${portOf(m[2])} ${m[3]}：只留底`],
  [/^the port (.+?) is not looked up, /, (m) => `港口 ${m[1]} 没有查成，地点数据读不到：过一会儿重放`],
  [/^the port (.+?): .*no such location/, (m) => `地点数据里没有港口 ${m[1]}：问清是哪个港，手工登记，再关闭这条消息`],
  [/^the port (.+?): /, (m) => `港口代码 ${m[1]} 不对：问清是哪个港，手工登记，再关闭这条消息`],
  [/^the event names the vessel by its IMO number (.*) alone, and no leg of movement (.*) has that number$/, (m) => `事件只写了船的 IMO 编号 ${m[1]}，海运作业 ${m[2]} 的航段里没有这条船：核对船名以后手工登记，再关闭这条消息`],
  [/^a movement by (.*), not by the ocean vessel: recorded only$/, (m) => `${carriedBy(m[1])}运的一段，不是海船：只留底`],
  // the message itself
  [/^not a (?:\S+) message: more than (\d+) events$/, (m) => `一条消息里的事件超过 ${m[1]} 个：请承运人分成几条再发`],
  [/^not a (\S+) message: /, () => '内容不是这个连接的格式：请承运人改好再发'],
  [/^the message's body was not kept: it is not JSON$/, () => '发来的不是 JSON，没有留底：请承运人改好再发'],
  [/^not a DCSA event: /, () => '内容不是 DCSA 的事件：请承运人改好再发'],
  [/^not an air status: /, () => '内容不是空运状态：请承运人改好再发'],
  [/^not a DCSA booking notification: /, () => '内容不是 DCSA 的订舱通知：请承运人改好再发'],
  // DCSA Track and Trace
  [/^eventType (.*) is not EQUIPMENT, TRANSPORT or SHIPMENT$/, (m) => `事件类型 ${m[1]} 不认识`],
  [/^a planned or estimated event \((.*)\): only actual events \(ACT\) are applied$/, (m) => `计划或预计的事件（${m[1]}）：只有实际发生的才记入业务`],
  [/^eventClassifierCode (.*) is not ACT, PLN or EST$/, (m) => `没有写明是实际、计划还是预计（${m[1]}）`],
  [/^the event has no eventDateTime$/, () => '事件没有时间'],
  [/^emptyIndicatorCode (.*) is not EMPTY or LADEN$/, (m) => `没有写明是空箱还是重箱（${m[1]}）`],
  [/^an empty container's gate event \(emptyIndicatorCode (.*)\): recorded only$/, () => '空箱进出闸：只留底'],
  [/^a laden container picked up: no command in Cargo takes it$/, () => '提走重箱：系统没有对应的业务，只留底'],
  [/^(?:equipment|transport) event (.*): no command in Cargo takes it$/, (m) => `事件 ${m[1]}：系统没有对应的业务，只留底`],
  [/^the equipment reference (.*) is not a container number of ISO 6346$/, (m) => `箱号 ${m[1]} 不对（校验位或格式）`],
  [/^the event names no vessel or voyage \(transportCall\)$/, () => '事件没有写船名或航次'],
  [/^the departure names no transport document \(documentReferenceType TRD\)$/, () => '开航事件没有写提单号'],
  [/^shipment events are recorded only: the carrier's booking replies come through the booking channel$/, () => '单证类事件只留底：订舱答复走订舱格式的连接'],
  [/^the event names no UN\/LOCODE/, () => '事件没有写地点的 UN/LOCODE'],
  // the air status
  [/^weight_kg is a number of kilograms above 0$/, () => '重量要大于 0 公斤'],
  [/^awb (.*) is not a master air waybill number with its check digit$/, (m) => `主运单号 ${m[1]} 不对（校验位或格式）`],
  [/^the status has no time \(at\)$/, () => '状态没有时间'],
  [/^airport (.*) is not an IATA airport code$/, (m) => `机场 ${m[1]} 不是 IATA 三字代码`],
  [/^status (.*): no command in Cargo takes it$/, (m) => `状态 ${m[1]}：系统没有对应的业务，只留底`],
  [/^status (.*) is not an FSU status code Cargo knows$/, (m) => `状态代码 ${m[1]} 不认识`],
  [/^the status names its pieces and the flight \(the booked flight for RCS\)$/, () => '状态没有写件数或航班（收货状态写订的航班）'],
  // the booking replies
  [/^the carrier asks for an update of the booking request: (.*?)(; what it confirms differs from capacity version .*)?; send it through the carrier's channel(; (?:BOOK has no booking|booking) .*)?$/s, (m) => `承运人要求改订舱申请：${m[1] === 'no reason given' ? '没有写原因' : m[1]}。按承运人的渠道改好再发${along(m[2] ?? '')}${!m[3] ? '' : m[3].startsWith('; BOOK') ? '。订舱里找不到这一票' : '。这票订舱是别的承运人的'}`],
  [/^the carrier states the booking cancelled: /, () => '承运人说订舱取消了：到订舱上手工登记取消确认，或承运人拒载'],
  [/^the carrier's (.*) changes nothing in BOOK: recorded only$/, (m) => `承运人的答复 ${m[1]} 不改订舱：只留底`],
  [/^the booking status (.*) is not DCSA Booking 2\.0's$/, (m) => `订舱状态 ${m[1]} 不认识`],
  [/^the amended booking status (.*) is not DCSA Booking 2\.0's$/, (m) => `变更的状态 ${m[1]} 不认识`],
  [/^the booking cancellation status (.*) is not DCSA Booking 2\.0's$/, (m) => `取消的状态 ${m[1]} 不认识`],
  // what became of a change or a cancellation asked for (V2.200)
  [reply('the carrier declines the change asked for on booking (\\S+?)'), (m) => `承运人不同意订舱 ${m[1]} 要求的变更${why(m[2])}：在这个订舱上登记“变更被拒”${along(m[0])}`],
  [reply('the carrier states the change asked for on booking (\\S+) cancelled'), (m) => `承运人说订舱 ${m[1]} 要求的变更已经撤销${why(m[2])}：在这个订舱上登记“变更被拒”，原来的舱位不变${along(m[0])}`],
  [reply('the carrier confirms the change asked for on booking (\\S+?)'), (m) => `承运人同意了订舱 ${m[1]} 要求的变更${why(m[2])}：${m[0].includes('does not carry the booking') ? '通知里没有订舱内容，照承运人那边显示的' : m[0].includes('compares the same') ? '确认的箱、船期和现在一样，改的是别的内容，对照原文' : '对照原文'}，在这个订舱上登记“变更确认”${along(m[0].replace(/; what it confirms differs.*/s, ''))}`],
  [reply('the carrier declines the cancellation asked for on booking (\\S+?)'), (m) => `承运人不同意取消订舱 ${m[1]}${why(m[2])}：在这个订舱上登记“取消被拒”，订舱回到要求取消以前的状态，舱位不变${m[0].includes('then replay the message') ? '；这条通知还确认了订舱，登记以后重放它' : ''}${along(m[0])}`],
  [/^the carrier has received what was asked for on booking (\S+) and has not answered yet: recorded only$/, (m) => `承运人收到了订舱 ${m[1]} 的变更或取消要求，还没有答复：只留底`],
  [/^the carrier confirms booking (\S+) in a notification without the booking's content.*(record the confirmation by hand|compare what the carrier shows with capacity version)?/s, (m) => (m[0].includes('record the confirmation by hand') ? `承运人确认了订舱 ${m[1]}，通知里没有写确认的内容：到承运人那边看，在这个订舱上手工登记确认` : `承运人发来订舱 ${m[1]} 的确认，没有写内容：拿承运人那边显示的和现在的舱位比，不一样就登记承运人的变更`)],
  [reply('the carrier confirms the cancellation of booking (\\S+?)'), (m) => `承运人确认取消订舱 ${m[1]}${why(m[2])}：在这个订舱上登记“取消确认”`],
  [reply('the carrier states booking (\\S+) cancelled, and BOOK has no cancellation asked for'), (m) => `承运人说订舱 ${m[1]} 取消了，这边没有要求过取消${why(m[2])}：在这个订舱上登记${m[0].includes('/rejection') ? '“承运人拒绝”' : '“承运人婉拒”'}；要是在系统外要求过取消的，先补登记取消`],
  [reply('booking (\\S+) waits for its cancellation, and the carrier states it \\S+?'), (m) => `订舱 ${m[1]} 要求取消中，承运人又说“已收到”${why(m[2])}，可能是不同意取消：看承运人那边现在是什么状态，是的话在这个订舱上登记“取消被拒”`],
  [reply('booking (\\S+) waits for its cancellation, and the carrier confirms it'), (m) => `订舱 ${m[1]} 要求取消中，承运人又来了确认${why(m[2])}：先和承运人谈妥取消，在这个订舱上登记“取消确认”或“取消被拒”，再重放这条消息`],
  [/^the carrier confirms booking (\S+) again as it was, after the (\S+) was asked for/, (m) => `承运人又照原样确认了订舱 ${m[1]}，没提我们要求的${m[2] === 'cancellation' ? '取消' : '变更'}，可能没有按要求办：看承运人那边现在是什么状态`],
  [/^BOOK has no booking of carrier (.*) under booking number (.*), request reference (.*) or (?:customer|forwarder)'s reference (.*)$/, (m) => `订舱里找不到承运人 ${m[1]} 的这票订舱（订舱号 ${m[2]}，申请号 ${m[3]}，我方编号 ${m[4]}）`],
  [/^booking (\S+) is carrier (.*)'s, not this connection's carrier (.*)$/, (m) => `订舱 ${m[1]} 的承运人是 ${m[2]}，不是这个连接的承运人 ${m[3]}`],
  [/^booking (\S+) is (\S+) already: the carrier's (.*) is recorded only$/, (m) => `订舱 ${m[1]} 现在是“${bookingState(m[2])}”，承运人的 ${m[3]} 不改它：只留底`],
  [/^booking (\S+) holds this confirmation already /, (m) => `订舱 ${m[1]} 已经有同样的确认：只留底`],
  [/^booking (\S+) is (\S+), and the carrier confirms it: /, (m) => `订舱 ${m[1]} 已经结束，承运人又来了确认：要用这个舱位就新建订舱，不用就关闭这条消息`],
  // a change was asked for: this is most likely its answer, not a change of the carrier's own
  [/^booking (\S+) holds capacity version (\d+), and the carrier's confirmation differs .*; record it by hand as the requested change's confirmation /s, (m) => `订舱 ${m[1]} 要求过变更，承运人这次的确认和第 ${m[2]} 版舱位不一样，多半是对变更的答复：对照原文，是的话在订舱上手工登记变更确认，不是的话登记承运人的变更`],
  [/^booking (\S+) holds capacity version (\d+), and the carrier's confirmation differs .*may be the same port under another code/s, (m) => `订舱 ${m[1]} 的确认里港口代码和第 ${m[2]} 版舱位不一样，别的都一样，可能是同一个港的另一种写法：是的话关闭这条消息，不是的话登记承运人的变更`],
  [/^booking (\S+) holds capacity version (\d+), and the carrier's confirmation differs /, (m) => `订舱 ${m[1]} 已经有第 ${m[2]} 版舱位，承运人这次的确认和它不一样：对照原文，在订舱上手工登记承运人的变更`],
  // nothing but the times is missing: DCSA Booking 2.0.4 states dates alone (V2.200)
  [/^(?:leg \S+ has (?:dates without times: enter the times by hand|no departure date); )+the carrier confirms booking number .*\(POST \/v1\/bookings\/(.+)\/confirmation\)$/s, (m) => `承运人确认了订舱 ${m[1]}，${m[0].includes('has no departure date') ? '没有写开航日期' : '只写了日期，没有钟点'}：系统不编时间，问清以后在这个订舱上手工登记确认`],
  // something of it cannot be read; nothing is found to differ
  [/^(?:(?:leg \S+ has (?:dates without times: enter the times by hand|no departure date)|leg \S+'s .*? is neither a date nor a date and time with its offset|cut-off \S+(?: given twice|, which BOOK has no kind for| is not a date and time at a whole-hour offset)); )+the carrier confirms booking number .*\(POST \/v1\/bookings\/(.+)\/confirmation\)$/s, (m) => `承运人确认了订舱 ${m[1]}，有的时间或截止种类系统认不了：对照原文，在这个订舱上手工登记确认`],
  [/record the confirmation by hand \(POST \/v1\/bookings\/(.+)\/confirmation\)$/s, (m) => `承运人确认的内容和订舱要求的对不上，系统没有自动记入：对照原文，在订舱 ${m[1]} 上手工登记确认`],
];
