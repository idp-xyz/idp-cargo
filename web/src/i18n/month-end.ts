// The Chinese of the month end's pages (V2.194; 验收标准_阶段11_界面.md 二十五), a part of the dictionary (zh-CN.ts takes it
// as zhCN.monthEnd), with the Chinese of what FIN says keeps a job from closing (FreightJob.Closable).

/** What keeps a job from closing, from the detail of FIN_JOB_NOT_CLOSABLE; nothing when none of it is known. */
export function closableSays(detail: string): string {
  const cost: Record<string, string> = { ACCRUED: '还没匹配供应商发票', PARTLY_MATCHED: '只匹配了一部分' };
  const says = detail.split('; ').flatMap((part) => {
    if (part.includes('no revenue recognition date')) return [monthEnd.closing.noRecognition];
    const line = /line (\d+)'s (sell side not invoiced|cost side ([A-Z_]+)|cost held)/.exec(part);
    if (line) return [line[2] === 'cost held' ? monthEnd.closing.held(Number(line[1])) : line[3] ? monthEnd.closing.cost(Number(line[1]), cost[line[3]] ?? line[3]) : monthEnd.closing.sell(Number(line[1]))];
    const pool = /pool (\S+) open$/.exec(part);
    return pool ? [monthEnd.closing.pool(pool[1]!)] : [];
  });
  return says.join('；');
}

export const monthEnd = {
  chooseEntity: '按法人看：先选一个法人。', noPolicy: '这个法人还没有财务设置：先在“财务设置”里定本位币和账套，才能开月份、设记账键。', toPolicy: '去财务设置',
  periods: {
    title: '期间与记账', tabs: { months: '月份', jobs: '可以关的作业单', keys: '记账键' },
    note: '记账指令只能发到开着的月份。月份按先后关，关了不能再开。',
    cols: { period: '月份', state: '状态', opened: '谁打开的', closed: '谁关的' }, none: '还没有打开过月份：记账指令都在等。',
    open: '打开月份', openNext: (p: string) => `打开 ${p}`, openNote: '打开以后，日期在这个月、或更早而没有开着的月份可记的指令，会发到这个月。', first: '第一个月份',
    firstHint: '写成 2026-12。不能晚于这个月；以后只能一个月一个月往后开，前面的月份补不了', firstWrong: '月份写成 2026-12 这样，不能晚于这个月',
    close: (p: string) => `关 ${p}`, closeNote: (p: string) => `关了 ${p} 就不能再开。日期在这个月、还没发出的指令会记到后面第一个开着的月份；在这个月关单的作业单，以后不能重开。`,
    alreadyOpen: (p: string) => `${p} 已经打开了。`, alreadyClosed: (p: string, by: string) => `${by} 已经关了 ${p}。`,
    done: { open: '月份已打开。', close: '月份已关。' },
    todo: (p: string) => `关 ${p} 以前`, blocks: '要先处理', minds: '留意', clear: '没有要处理的，可以关了。', notEnded: (p: string, next: string) => `${p} 还没过完：现在关，日期在这个月、以后才写的指令会记到后面的月份，而且到 ${next} 以前，这个法人的作业单都不能关单`, toPostings: '看全部记账指令',
    waiting: (n: string) => `${n} 条指令已发给 ERP，还没有答复：答复以后才能关`, reissue: (n: string) => `${n} 条指令被 ERP 退回，还没重新出`,
    later: (n: string) => `${n} 条指令还没发出：现在关，它们会记到后面的月份`, laterNone: (n: string) => `${n} 条指令还没发出，后面又没有开着的月份：关了以后它们会一直等，先打开下个月`,
    keys: (n: number) => `${n} 个科目没有记账键：用到它们的指令写不出来`, jobs: '有作业单可以关单', jobsUnread: (n: number) => `前 ${n} 张还开着的作业单里没有可以关单的，后面的还没查：到“可以关的作业单”里接着看`,
    count: (n: number, more: boolean) => (more ? `至少 ${n}` : String(n)),
  },
  jobs: {
    note: '这些作业单的收入都开了账单，成本都匹配或释放了，成本池也关了。逐张关；关了以后要改，只能由财务经理重开。',
    cols: { job: '作业单', shipment: '货票' }, close: '关单', closeOf: (id: string) => `关单：${id}`, none: '没有可以关的作业单。', noneSoFar: '查过的里面没有可以关的，后面还有没查的。', toOpen: '看进行中的作业单', closed: (id: string) => `${id} 已关单。`,
  },
  keys: {
    note: '记账键是 ERP 里对应的科目编号。科目没有记账键，用到它的指令就写不出来。改了只管以后写的指令，已经写好的不变。',
    cols: { subject: '记账科目', lines: '在用的费用行', key: '记账键', version: '版本', set: '谁设的' }, missing: '没有', revenue: (code: string) => `${code}的收入`, cost: (code: string) => `${code}的成本`,
    set: '设记账键', setOf: (what: string) => `设记账键：${what}`, change: '改', other: '给别的费用代码设', code: '费用代码', side: '收入还是成本',
    keyHint: '字母、数字、点、横线和下划线，最多 64 个', keyWrong: '记账键只能用字母、数字、点、横线和下划线，最多 64 个', same: '和现在的一样，不用改',
    nowIs: (key: string, version: number, by: string) => `现在是 ${key}（第 ${version} 版，${by} 设的）`, setNote: '照 ERP 里的科目编号填。设好以后，等着它的指令会自动补写，不用再点什么。', done: '记账键已设好。',
  },
  postings: {
    title: '记账指令', note: '指令由系统按账单、发票匹配、收入确认和关池自动写好，发给 ERP 记账。金额在这里不能改：不对的，去改它的来源。',
    show: '看哪些', attention: '要人处理的', all: '全部', kind: '种类', source: '来源', sourceHint: '来源编号的开头，如 ap:CI-1', period: '记到的月份', from: '日期从', to: '日期到', nothing: '没有要人处理的指令。',
    cols: { id: '指令', date: '日期', kind: '种类', source: '来源', total: '借贷各合计', status: '状态', period: '记到', created: '写好的时间', attention: '要处理', reason: 'ERP 说的原因', reference: 'ERP 凭证号' },
    sources: { note: '账单', ap: '供应商发票', job: '作业单', pool: '成本池' } as Record<string, string>, again: (n: number) => `第 ${n} 次重新出`,
    lines: '借贷各行', lineCols: { subject: '记账科目', key: '记账键', side: '借贷', amount: '原币金额', functional: '本位币金额', reference: '号码' }, debit: '借方合计', credit: '贷方合计',
    notSent: '还没发出',
    why: {
      TO_REISSUE: 'ERP 退回了这条指令。按退回的原因改好记账键或 ERP 里的资料，再重新出一条；不重新出，这笔账就不会记到 ERP。',
      WAITING_FOR_PERIOD: '这条指令的日期没有开着的月份可以记，要先打开月份，才会发给 ERP。',
      UNANSWERED: '发给 ERP 超过 4 小时没有答复。请跟进 ERP；没有答复，这个月就关不了。',
    } as Record<string, string>,
    reissue: '重新出', reissueNote: '按同样的借贷金额再写一条，用现在的记账键。退回的这条保留，不会再发。', reissued: '已经重新出过', reissuedDone: '已重新出，新的指令是', seeAgain: '看它的历次指令', alreadyReissued: '别人已经重新出过了，不用再出。',
    toPeriods: '去打开月份', toKeys: '看记账键',
  },
  closing: {
    close: '关单', closeNote: '收入都开了账单、成本都匹配或释放、成本池都关了，才能关单；缺什么，提交时会逐条列出来。关单以后不能再加、改费用，也不能开账单。', reopen: '重开', reopenNote: '重开以后可以再改费用和账单。关单所在的月份已经关了的，不能重开。',
    recognition: '改收入确认日', recognitionNote: '默认是货离开的日期，由系统记下。改了以后，收入和成本按新的日期记账。', on: '收入确认日', same: '和现在的一样，不用改',
    nowOn: (on: string, how: string) => `现在是 ${on}（${how}）`,
    noRecognition: '没有收入确认日：货离开以后系统会记下，也可以由财务经理填', sell: (n: number) => `第 ${n} 行的收入没开账单`, cost: (n: number, how: string) => `第 ${n} 行的成本${how}`,
    held: (n: number) => `第 ${n} 行的成本匹配了有争议或等批准的发票`, pool: (id: string) => `成本池 ${id} 还没关`,
    notOpen: (state: string) => `这张作业单现在是“${state}”，不能再做这一步。`, done: { close: '作业单已关。', reopen: '作业单已重开。', recognition: '收入确认日已改。' },
  },
};
