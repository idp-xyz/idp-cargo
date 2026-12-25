// The Chinese of the credit, receipt and payment pages (V2.193; 验收标准_阶段11_界面.md 二十四), a part of the dictionary
// (zh-CN.ts takes it as zhCN.settlement), with the Chinese of the reasons the worker writes when it holds a debtor's
// credit (internal/bootstrap/credit_holds.go). A reason a person wrote stays as it is.

/** The worker's amounts, "CNY 4200.00", as the pages write them: "4,200.00 CNY". */
const amountSays = (t: string) => t.replace(/^([A-Z]{3}) (-?\d+)(\.\d+)?$/, (_, c: string, whole: string, cents = '') => `${whole.replace(/\B(?=(\d{3})+$)/g, ',')}${cents} ${c}`);

/** Why a debtor is held: the worker's reason in Chinese, a person's as written, also when it repeats the worker's words. */
export function holdSays(reason: string | undefined, byWorker: boolean): string {
  const t = (reason ?? '').trim();
  if (!byWorker || !t.startsWith('automatic, by the worker: ')) return t;
  const over = /the exposure (.+?) is over the limit (.+?)(?: \(setting|;|$)/.exec(t);
  const late = /debit note (\S+) was due (\d{4}-\d{2}-\d{2}), (\d+) days ago \(more than (\d+)/.exec(t);
  const says = [
    ...(over ? [`占用 ${amountSays(over[1]!)} 超过额度 ${amountSays(over[2]!)}`] : []),
    ...(late ? [`账单 ${late[1]} 在 ${late[2]} 到期，已经过了 ${late[3]} 天（超过 ${late[4]} 天就冻结）`] : []),
  ];
  return says.length ? `后台自动冻结：${says.join('；')}` : t;
}

/** What receipts and payments share: allocating, taking an allocation back, cancelling. */
const settling = {
  evidence: '凭证', source: '凭证来源', ref: '凭证编号', refHint: '银行流水号或 ERP 凭证号，不写说明；用字母、数字、空格和 . _ : / # -。同一个凭证只能登记一次',
  recordedBy: '登记', cancelled: '作废', from: '从', to: '到', show: '看哪些', all: '全部', onAccountOnly: '还有没核销的',
  future: (what: string) => `${what}不能晚于今天`, tooOld: (what: string) => `${what}不能早于 366 天以前`, aboveZero: '金额要大于零',
  allocated: '核销到', allocations: '核销记录', none: '还没有核销过。', left: '没核销', leftNote: (what: string) => `没核销的留在账上：${what}`,
  cols: { no: '序号', amount: '金额', date: '日期', by: '谁核销的', state: '状态', reversed: '撤回' },
  live: '有效', undone: '已撤回', undoneWhy: (by: string, why: string) => `${by}：${why}`,
  reverse: '撤回核销', reverseOf: (no: number, number: string) => `撤回核销：第 ${no} 笔，${number}`,
  cancel: '作废', cancelReason: '为什么作废', reverseFirst: '还有核销没撤回，不能作废：先逐笔撤回。',
  itemOpen: '未结', amountFor: (number: string) => `核销到 ${number} 的金额`, fill: '从最早的开始填满', clear: '全部清空', blank: '不核销的留空。',
  sum: '合计', over: '超过没核销的：', stays: '还留在账上：', sumLater: '金额写对以后算',
  // said also while one's own command is of unknown result, and may have done it: so not that the amount was not allocated
  gone: (number: string, amount: string, why: string) => `${number}（填过 ${amount}）：${why}`, settledMeanwhile: '现在没有未结金额了，可能已经核销，或者被冲回。',
  alreadyReversed: (by: string) => `${by} 已经撤回了这笔核销，不用再撤。`, alreadyCancelled: (by: string) => `${by} 已经作废了，不用再作废。`,
  exceedsOpen: '超过这张的未结金额', exceedsLeft: (left: string) => `合计超过没核销的 ${left}`, chooseOne: '至少写一笔要核销的金额', tooMany: (n: number) => `一次最多核销 ${n} 张：分几次做`,
  erp: '出纳账、银行对账、付款批次和汇兑损益都在 ERP 里做，这里只记核销。',
};

export const settlement = {
  ...settling,
  receipts: {
    title: '收款', note: '收到的钱照银行流水或 ERP 凭证登记，再核销到未结的账单。没核销的留在账上，不减少信用占用。',
    record: '登记收款', recordNote: '照银行流水登记，不要改金额。付的币种和账单不同时，按它结清账单币种的金额登记。登记以后再核销到账单。',
    cols: { id: '收款编号', debtor: '债务人', on: '收款日', amount: '到账金额', charges: '银行扣费', recorded: '登记时间', state: '状态' },
    debtorHint: '只列客户和海外代理', amountHint: '实际到账的金额，不含银行扣掉的', chargesHint: '银行在路上扣掉、由我们承担的，和到账金额一起算作已付；没有就留空', chargesOver: '银行扣费不能超过到账金额',
    credited: '算作已付', allocate: '核销到账单', allocateNote: '默认从最早到期的账单开始填，可以改。金额不能超过账单的未结和这笔收款没核销的。',
    noteName: '账单', due: (day: string, days: number) => (days > 0 ? `${day} 到期，逾期 ${days} 天` : `${day} 到期`),
    cancelNote: '录错了，或银行退回了这笔钱，才作废。作废以后凭证编号可以再登记。',
    done: { allocate: '已核销。', reverse: '核销已撤回，金额回到账上。', cancel: '收款已作废。' },
    reverseNote: '撤回以后，这笔金额回到账上，账单重新变成未结。撤回了不能恢复，要再核销一次。',
    notRead: '未结的账单没读出来：先重试', noItems: (currency: string) => `没有 ${currency} 的未结账单，先留在账上。`, otherCurrency: (currency: string) => `还有别的币种的未结账单，不能用这笔 ${currency} 核销。`,
    toList: '看收款', toCredit: '看信用',
  },
  payments: {
    title: '付款', note: '付给供应商的钱照银行流水或 ERP 凭证登记，再核销到已匹配的供应商发票。没核销的是预付。',
    record: '登记付款', recordNote: '照银行流水登记，不要改金额。付的币种和发票不同时，按它结清发票币种的金额登记。登记以后再核销到发票。',
    cols: { id: '付款编号', creditor: '债权人', on: '付款日', amount: '付款金额', recorded: '登记时间', state: '状态' },
    creditorHint: '只列承运人、同行和海外代理', allocate: '核销到发票', allocateNote: '只能付已匹配、差异不用批或已批、没有争议的发票。默认从最早的发票开始填，可以改。',
    invoice: '供应商发票', dated: (day: string, days: number) => `${day} 开票，${days} 天前`,
    notPayable: { awaiting: '差异还在等批准，不能付', RECORDED: '还没匹配到预提，不能付', DISPUTED: '争议中，不能付', other: '现在不能付' } as Record<string, string>,
    cancelNote: '录错了，或银行退回了这笔钱，才作废。作废以后凭证编号可以再登记。',
    done: { allocate: '已核销。', reverse: '核销已撤回，金额回到预付。', cancel: '付款已作废。' },
    reverseNote: '撤回以后，这笔金额回到预付，发票重新变成未付。撤回了不能恢复，要再核销一次。',
    notRead: '未付的发票没读出来：先重试', noItems: (currency: string) => `没有能用 ${currency} 付的发票，先留作预付。`, otherCurrency: (currency: string) => `还有别的币种的未付发票，不能用这笔 ${currency} 核销。`,
    toList: '看付款',
  },
  credit: {
    title: '信用', note: '占用是没关的作业单上还没开账单的收入，加上开了账单还没结的（关了的作业单也算）。在账的收款不减少占用，核销以后才减少。',
    chooseEntity: '信用按法人看：先选一个法人。', none: '这个法人还没有信用账户，也没有占用。',
    show: '看哪些', all: '全部', heldOnly: '已冻结的', overOnly: '超额的', noAccountOnly: '没有信用账户的',
    cols: { debtor: '债务人', state: '状态', limit: '额度', exposure: '占用', unbilled: '没开账单', billed: '已开未结', onAccount: '在账没核销', terms: '账期', hold: '冻结原因' },
    over: '超额', of: (debtor: string) => `信用：${debtor}`,
    noAccount: '这个债务人在这个法人下还没有信用账户：没有信用结论，签发分单和放货时会停下来，要财务经理写明原因才能放行。设了额度和账期就有了。',
    noPolicy: '这个法人还没有财务设置（本位币），先由财务主管开立。',
    terms: '额度和账期', versions: '历次的额度和账期', holds: '冻结记录', noHolds: '没有冻结过。', version: '版本', setBy: '谁设的', setAt: '什么时候',
    termsText: (basis: string, days: number) => `${basis} ${days} 天`,
    held: (code: string, why: string) => `已冻结（${code}）：${why}`,
    heldEffect: '冻结期间不能签发这个债务人的分单，放货的“信用”这一关也不通过；报价、接单、录费用不受影响。',
    after: {
      OVER_LIMIT: '冻结以后没有再设过额度的，解冻以后后台不会再因为超额冻结它，直到下一次设额度；逾期的账单还是会让它再冻结。占用要靠核销收款，或者冲回账单时选“不再收”，才会降下来。',
      OVERDUE: '调高额度没有用：逾期的账单核销收款或开贷项以后，原因才消掉。不等原因消掉就解冻的，只管解冻时逾期天数已经超过冻结天数的账单；逾期了但还没超过的，以后超过了会再冻结。占用超过额度的，后台也会按超额冻结。',
      MANUAL: '人工冻结的，解冻不影响后台按超额和逾期自动冻结。',
    } as Record<string, string>,
    set: '设额度和账期', change: '改额度和账期', setNote: '额度按本位币写。新的账期只管以后开的账单，已开出的到期日不变。',
    resetNote: '重新设额度以后，如果占用还是超过额度，后台会再冻结它。',
    inForceNow: '现在的', versionBy: (no: number, by: string) => `第 ${no} 版，${by} 设的`, byWorker: '后台',
    alreadyHeld: (by: string) => `${by} 已经冻结了这个债务人，不用再冻。`, alreadyReleased: (by: string) => `${by} 已经解冻了，不用再解。`,
    heldAgain: (by: string) => `您打开时的那次冻结，${by} 已经解了；现在是另一次冻结。请关掉这个窗口，看过新的原因再解。`,
    limit: '额度', days: '账期天数', daysHint: '0 到 365 天', daysWrong: '账期天数写 0 到 365 的整数', basis: '从哪天起算',
    hold: '冻结', holdNote: '冻结以后不能签发这个债务人的分单，也过不了放货的信用这一关。写明原因，解冻的人要看。',
    release: '解冻', releaseNote: '写明为什么可以解冻。',
    holdCols: { no: '序号', code: '种类', reason: '原因', placed: '谁冻结的', released: '谁解冻的', releaseReason: '解冻原因' }, inForce: '冻结中',
    done: { terms: '额度和账期已设好。', hold: '已冻结。', release: '已解冻。' }, toStatement: '看对账单', toReceipts: '看收款',
  },
};
