import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { commandSpec, configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { JobPage, jobsCSVCells, jobsCSVHeader, jobsParams, lineSteps } from '../pages/finance/jobs';
import { debtorsToBill, lineBody, linesToBill, noteCurrencies, sideOf, termsText } from '../pages/finance/job-commands';
import { dueText, reversible } from '../pages/finance/notes';
import { monthStart, receivablesCSVCells, receivablesCSVHeader, receivablesParams, statementCSV } from '../pages/finance/receivables';
import { covered, fapiaoCSVCells, fapiaoCSVHeader, fapiaoParams, platformEvidence } from '../pages/finance/fapiao';
import { BillingProfilePanel, profileBody } from '../pages/finance/billing-profile';
import { amountOf, billable, csvAmount, fxText, maskedAccount, percent, rateText, referenceProblem, type ChargeLine, type FreightJob } from '../pages/finance/shared';

// 验收标准_阶段11_界面.md 二十一 14: the finance lists' parameters and exports, what the commands send, which lines may be
// billed and reversed, amounts in currencies of 0, 2 and 3 decimals, and what shows without fin:ReadProfit.

vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => () => {}, useParams: () => ({ id: 'JOB-1' }), useSearch: () => ({}),
  Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

const digits = (c: string) => ({ JPY: 0, CNY: 2, USD: 2, KWD: 3 })[c];
const name = (field: string, value?: string | null) => (value ? `${field}=${value}` : '');
const money = (currency: string, minor: number) => ({ currency, minor });
const sell = (party: string, currency: string, minor: number, status = 'ESTIMATED', more: object = {}) => ({ version: 1, party_id: party, amount: money(currency, minor), status, ...more });

describe('amounts by their currency’s decimals (12)', () => {
  it('are typed in the major unit and sent in minor units: 0, 2 and 3 decimals', () => {
    expect(amountOf('1500', 'JPY', digits)).toEqual(money('JPY', 1500));
    expect(amountOf('15.5', 'JPY', digits)).toBe(zhCN.finance.amountWrong('JPY', 0));
    expect(amountOf('1,234.5', 'CNY', digits)).toEqual(money('CNY', 123_450));
    expect(amountOf('1.234', 'CNY', digits)).toBe(zhCN.finance.amountWrong('CNY', 2));
    expect(amountOf('1.234', 'KWD', digits)).toEqual(money('KWD', 1234));
  });
  it('are never guessed for a currency whose decimals are unknown, nor below zero but on a discount', () => {
    expect(amountOf('1', 'XXX', digits)).toBe(zhCN.lists.currencyUnknown('XXX'));
    expect(amountOf('1', '', digits)).toBe(zhCN.command.required(zhCN.finance.fields.currency));
    expect(typeof amountOf('-5', 'CNY', digits)).toBe('string');
    expect(amountOf('-5', 'CNY', digits, true)).toEqual(money('CNY', -500));
  });
  it('are exported as decimals, or as marked minor units while the decimals are unknown', () => {
    expect(csvAmount(money('JPY', 1500), digits)).toBe('1500');
    expect(csvAmount(money('KWD', -1234), digits)).toBe('-1.234');
    expect(csvAmount(money('XXX', 9), digits)).toBe(zhCN.lists.minorUnits(9, 'XXX'));
    expect(csvAmount(undefined, digits)).toBe('');
  });
  it('show rates and tax rates without the zeros they do not need', () => {
    expect(rateText(71_234_000, 7)).toBe('7.1234');
    expect(rateText(7, 0)).toBe('7');
    expect(rateText(2000, 3)).toBe('2');
    expect(percent(600)).toBe('6%');
    expect(percent(650)).toBe('6.5%');
    expect(fxText({ rate: 712_345, scale: 5, rate_type: 'INVOICE', source: 'BOC' }, 'USD', 'CNY', name)).toContain('1 USD = 7.12345 CNY');
    expect(fxText(undefined, 'CNY', 'CNY', name)).toBe('');
  });
});

describe('the lists (1, 5, 10)', () => {
  it('ask FIN for the jobs, notes and fapiao as the filters say', () => {
    expect(jobsParams({ customer: 'P', shipment: ' SH-1 ', state: 'OPEN', unbilled: '1' }, 'LE')).toEqual({ legal_entity_id: 'LE', customer_party_id: 'P', shipment_id: 'SH-1', state: 'OPEN', unbilled: 'true' });
    expect(receivablesParams({}, 'LE')).toMatchObject({ open: 'true', overdue: '', kind: '' });
    expect(receivablesParams({ show: 'OVERDUE', kind: 'CREDIT_NOTE' }, 'LE')).toMatchObject({ open: '', overdue: 'true', kind: '' });
    expect(receivablesParams({ show: 'ALL', kind: 'CREDIT_NOTE', debtor: 'P', shipment: ' SH-1' }, '')).toEqual({ legal_entity_id: '', debtor_party_id: 'P', shipment_id: 'SH-1', kind: 'CREDIT_NOTE', open: '', overdue: '' });
    expect(fapiaoParams({ state: 'FAILED' }, 'LE')).toEqual({ legal_entity_id: 'LE', debtor_party_id: '', state: 'FAILED' });
  });
  it('export with the header in the cells’ order', () => {
    const by = (header: readonly string[], cells: unknown[]) => { expect(cells).toHaveLength(header.length); return Object.fromEntries(header.map((h, i) => [h, cells[i]])); };
    expect(by(jobsCSVHeader, jobsCSVCells({ job_id: 'J', shipment_id: 'S', customer_party_id: 'P', legal_entity_id: 'LE', kind: 'K', state: 'OPEN', opened_at: 'T', unbilled_lines: 2 }, name))).toEqual({
      作业单号: 'J', 货票: 'S', 客户: 'P', 法人: 'LE', 种类: 'fin.job.kind=K', 状态: 'fin.job.state=OPEN', 开立时间: 'T', 没开账单的费用行: 2,
    });
    const note = { number: 'DN1', kind: 'DEBIT_NOTE', debtor_party_id: 'P', legal_entity_id: 'LE', invoice_date: 'D', due_date: 'E', total: money('JPY', 100), open: money('JPY', 40), days_overdue: 3, state: 'ISSUED', shipment_id: 'S' };
    expect(by(receivablesCSVHeader, receivablesCSVCells(note, name, digits))).toEqual({
      号码: 'DN1', 种类: 'fin.note.kind=DEBIT_NOTE', 债务人: 'P', 法人: 'LE', 开单日: 'D', 到期日: 'E', 币种: 'JPY', 总额: '100', 未结: '40', 逾期: 3, 状态: 'fin.note.state=ISSUED', 货票: 'S',
    });
    // a credit note is due and open for nothing
    expect(by(receivablesCSVHeader, receivablesCSVCells({ ...note, kind: 'CREDIT_NOTE' }, name, digits))).toMatchObject({ 到期日: '', 未结: '' });
    expect(by(fapiaoCSVHeader, fapiaoCSVCells({ fapiao_id: 'F', number: '1', type: 'ORDINARY', debtor_party_id: 'P', buyer_title: 'T', legal_entity_id: 'LE', gross: money('CNY', 10_600), vat: money('CNY', 600), state: 'REQUESTED', requested_at: 'R', fail_reason: '' }, name, digits))).toMatchObject({
      记录号: 'F', 发票号码: '1', 抬头: 'T', 币种: 'CNY', 价税合计: '106.00', 税额: '6.00', 状态: 'fin.fapiao.state=REQUESTED', 申请: 'R',
    });
  });
});

describe('a job’s lines (6)', () => {
  it('record the side whose amount is written, one at least, a revenue with its debtor', () => {
    const form = { code: 'THC', description: '', reason: '码头操作费', sell: { party: 'P', currency: 'CNY', amount: '' }, cost: { party: '', currency: 'USD', amount: '12.5' } };
    expect(lineBody(form, digits)).toEqual({ charge_code: 'THC', cost: { amount: money('USD', 1250) }, reason: '码头操作费' });
    expect(lineBody({ ...form, cost: { ...form.cost, amount: '' } }, digits)).toBe(zhCN.finance.jobs.oneSide);
    expect(lineBody({ ...form, sell: { party: '', currency: 'CNY', amount: '5' } }, digits)).toBe(zhCN.command.required(zhCN.finance.jobs.lineCols.debtor));
    expect(typeof lineBody({ ...form, reason: '' }, digits)).toBe('string');
    expect(sideOf({ party: 'P', currency: 'JPY', amount: '300' }, 'SELL', digits)).toEqual({ party_id: 'P', amount: money('JPY', 300) });
  });
  it('may be revised or released as FIN allows: not a billed revenue, a matched or released cost, a discount’s cost', () => {
    const line = (l: object) => l as ChargeLine;
    expect(lineSteps(line({ sell: [sell('P', 'CNY', 1)], cost: [sell('C', 'CNY', 1)], cost_status: 'ACCRUED' }))).toEqual({ sell: true, cost: true, release: true });
    expect(lineSteps(line({ sell: [sell('P', 'CNY', 1, 'INVOICED')] }))).toEqual({ sell: false, cost: true, release: false });
    for (const cost_status of ['MATCHED', 'RELEASED']) expect(lineSteps(line({ cost: [sell('C', 'CNY', 1)], cost_status }))).toEqual({ sell: true, cost: false, release: false });
    expect(lineSteps(line({ source: 'QUOTE', sell: [sell('P', 'CNY', -100)] }))).toEqual({ sell: true, cost: false, release: false });
  });
});

const job: FreightJob = {
  job_id: 'JOB-1', functional_currency: 'CNY',
  lines: [
    { line_no: 1, sell: [sell('P-A', 'CNY', 100)] },
    { line_no: 2, sell: [sell('P-A', 'USD', 200)] },
    { line_no: 3, sell: [sell('P-B', 'USD', 300)] },
    { line_no: 4, sell: [sell('P-A', 'CNY', 400, 'INVOICED', { invoice_id: 'DN-1', invoice_line_no: 1 })] },
    { line_no: 5, sell: [sell('P-A', 'CNY', 0)] },
    { line_no: 6, cost: [sell('C', 'CNY', 1)] },
    { line_no: 7, sell: [sell('P-A', 'CNY', 700, 'INVOICED', { invoice_id: 'DN-1', invoice_line_no: 2 }), { ...sell('P-A', 'CNY', 700), version: 2 }] },
  ],
};

describe('a debit note’s lines (7)', () => {
  const nos = (lines: ChargeLine[]) => lines.map((l) => l.line_no);
  it('are one debtor’s, not billed yet, not zero', () => {
    expect((job.lines ?? []).filter(billable).map((l) => l.line_no)).toEqual([1, 2, 3, 7]);
    expect(debtorsToBill(job)).toEqual(['P-A', 'P-B']);
  });
  it('are any currency’s in the functional currency, one currency’s in a foreign one', () => {
    expect(noteCurrencies(job, 'P-A')).toEqual(['CNY', 'USD']);
    expect(noteCurrencies(job, 'P-B')).toEqual(['CNY', 'USD']);
    expect(nos(linesToBill(job, 'P-A', 'CNY'))).toEqual([1, 2, 7]);
    expect(nos(linesToBill(job, 'P-A', 'USD'))).toEqual([2]);
    expect(nos(linesToBill(job, 'P-B', 'CNY'))).toEqual([3]);
  });
  it('say where the due date comes from', () => {
    expect(termsText({ terms: [{ version: 1, payment_basis: 'INVOICE_DATE', payment_days: 7 }, { version: 2, payment_basis: 'MONTH_END', payment_days: 30 }] }, name)).toBe(zhCN.finance.notes.termsAre('fin.terms.basis=MONTH_END', 30, 2));
    expect(termsText(null, name)).toBe(zhCN.finance.notes.noTerms);
    expect(dueText({ terms_version: 0 }, name)).toBe(zhCN.finance.notes.dueNoTerms);
    expect(dueText({ terms_version: 3, payment_basis: 'INVOICE_DATE', payment_days: 7 }, name)).toBe(zhCN.finance.notes.dueFrom('fin.terms.basis=INVOICE_DATE', 7, 3));
  });
  it('are reversed once: those the note bills now', () => {
    expect([...reversible({ invoice_id: 'DN-1', lines: [{ line_no: 1 }, { line_no: 2 }] }, job)]).toEqual([1]);
    expect([...reversible({ invoice_id: 'DN-2', lines: [{ line_no: 1 }] }, job)]).toEqual([]);
  });
});

describe('fapiao and billing profiles (9)', () => {
  it('a note is covered by a live record, not by one failed or reversed', () => {
    expect([...covered([{ notes: [{ invoice_id: 'A' }, { invoice_id: 'B', released: true }] }, { notes: [{ invoice_id: 'C', released: false }] }])]).toEqual(['A', 'C']);
  });
  it('the platform’s answer: twenty digits, a date and a reference', () => {
    const e = { number: ' 26312000000012345678 ', date: '2026-12-24', evidence: 'EF-2026/001' };
    expect(platformEvidence(e)).toEqual({ number: '26312000000012345678', date: '2026-12-24', evidence_ref: 'EF-2026/001' });
    expect(platformEvidence({ ...e, number: '2631200000001234567' })).toBe(zhCN.finance.fapiao.numberWrong);
    expect(platformEvidence({ ...e, date: '2026-13-01' })).toBe(zhCN.command.notADate(zhCN.finance.fapiao.date));
    expect(platformEvidence({ ...e, evidence: '税务局的回执' })).toBe(zhCN.finance.referenceWrong(zhCN.finance.fapiao.evidence));
  });
  it('a reference is written, starts with a letter or digit and holds no Chinese', () => {
    expect(referenceProblem('X', '')).toBe(zhCN.command.required('X'));
    expect(referenceProblem('X', '-1')).toBe(zhCN.finance.referenceWrong('X'));
    expect(referenceProblem('X', `A${'1'.repeat(200)}`)).toBe(zhCN.finance.referenceWrong('X'));
    expect(referenceProblem('X', ' HT-2026-001 #2 ')).toBeNull();
  });
  it('a profile’s bank and account go together, on the version seen', () => {
    const form = { kind: 'CN_ENTERPRISE', address: ' 上海 ', phone: '021-12345678', bank: '工商银行', account: '6222 0000 1234', evidence: 'KP-1' };
    expect(profileBody(form, 2)).toEqual({ buyer_kind: 'CN_ENTERPRISE', registered_address: '上海', registered_phone: '021-12345678', bank_name: '工商银行', bank_account: '6222 0000 1234', evidence_ref: 'KP-1', expected_version: 2 });
    expect(profileBody({ ...form, account: '' }, 2)).toBe(zhCN.finance.billing.bankTogether);
    expect(profileBody({ ...form, bank: '' }, 2)).toBe(zhCN.finance.billing.bankTogether);
    expect(profileBody({ ...form, phone: '电话' }, 2)).toBe(zhCN.finance.billing.phoneWrong);
    expect(profileBody({ ...form, account: '工行' }, 2)).toBe(zhCN.finance.billing.accountWrong);
    expect(profileBody({ ...form, kind: '' }, 0)).toBe(zhCN.command.required(zhCN.finance.billing.kind));
  });
  it('shows a bank account’s last four to those who do not work with it', () => {
    expect(maskedAccount('6222 0000 1234')).toBe(zhCN.finance.accountEnds('1234'));
    expect(maskedAccount('')).toBe('');
  });
});

describe('a statement (10)', () => {
  it('starts at a month’s first day', () => {
    expect(monthStart('2026-12-24', 2)).toBe('2026-10-01');
    expect(monthStart('2026-01-31', 2)).toBe('2025-11-01');
  });
  it('exports FIN’s figures as they are, each row as wide as the header', () => {
    const { header, rows } = statementCSV({ from: '2026-10-01', to: '2026-12-24', currencies: [{
      currency: 'JPY', opening: money('JPY', 10), closing: money('JPY', 60),
      entries: [{ date: '2026-12-01', kind: 'DEBIT_NOTE', number: 'DN1', document_number: 'H1', amount: money('JPY', 50), balance: money('JPY', 60) }],
      open_items: [{ invoice_date: '2026-12-01', number: 'DN1', document_number: 'H1', due_date: '2026-12-08', open: money('JPY', 50) }],
      on_account: [{ received_on: '2026-12-02', evidence_ref: 'BANK:1', unallocated: money('JPY', 5) }],
      ageing: { not_due: money('JPY', 0), days1_to30: money('JPY', 50), days31_to60: money('JPY', 0), days61_to90: money('JPY', 0), over90: money('JPY', 0) },
    }] }, name, digits);
    for (const r of rows) expect(r).toHaveLength(header.length);
    const r = zhCN.finance.receivables;
    expect(rows.map((x) => x[1])).toEqual([r.opening, r.entries, r.closing, r.items, r.onAccount, ...Array<string>(5).fill(r.ageing)]);
    expect(rows[1]).toEqual(['JPY', r.entries, '2026-12-01', 'fin.statement.entry=DEBIT_NOTE', 'DN1', 'H1', '', '50', '60']);
    expect(rows[6]).toContain('50');
  });
});

describe('the commands’ revisions', () => {
  it('a job’s and a fapiao record’s commands carry If-Match; opening a job, asking for a fapiao and a profile do not', () => {
    for (const path of ['/v1/fin/jobs/J/charge-lines', '/v1/fin/jobs/J/charge-lines/1/revise', '/v1/fin/jobs/J/charge-lines/1/release-accrual', '/v1/fin/jobs/J/debit-notes', '/v1/fin/jobs/J/credit-notes', '/v1/fin/jobs/J/cancel', '/v1/fin/jobs/J/pricing-basis', '/v1/fin/jobs/J/rate', '/v1/fin/fapiao/F/issued', '/v1/fin/fapiao/F/failed', '/v1/fin/fapiao/F/red-letter'])
      expect(commandSpec('POST', path)?.ifMatch, path).toBe(true);
    for (const path of ['/v1/fin/jobs', '/v1/fin/fapiao', '/v1/fin/billing-profiles/P']) expect(commandSpec('POST', path)?.ifMatch, path).toBe(false);
  });
});

describe('what shows by permission (9, 11)', () => {
  let asked: string[];
  let permissions: string[];
  let client: QueryClient;
  beforeEach(() => {
    asked = [];
    permissions = ['fin:Read'];
    const profile = { party_id: 'P', versions: [{ version: 1, buyer_kind: 'CN_ENTERPRISE', title: 'T', bank_name: '工商银行', bank_account: '6222 0000 1234', evidence_ref: 'KP-1' }] };
    vi.stubGlobal('fetch', (url: string) => {
      asked.push(url);
      const body = url.includes('/v1/me') ? { permissions, named_actions: [] } : url.includes('/billing-profiles/') ? profile
        : url.includes('/profit') ? { revenue: money('CNY', 0) } : url.includes('/v1/fin/jobs/') ? { ...job, state: 'OPEN' } : { items: [] };
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json', ETag: '"1"' } }));
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = (ui: ReactNode) => render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);

  it('without fin:ReadProfit a job’s page says so: no amount, no zero, no request for them', async () => {
    show(<JobPage />);
    await waitFor(() => expect(asked.some((u) => u.includes('/v1/me'))).toBe(true));
    await screen.findByText(zhCN.finance.noProfitRight);
    expect(screen.queryByRole('tab', { name: zhCN.finance.jobs.tabs.profit })).toBeNull();
    expect(asked.filter((u) => u.includes('/v1/fin/'))).toEqual([]);
  });
  it('with it, the job’s lines show, and only the operations the person has', async () => {
    permissions = ['fin:Read', 'fin:ReadProfit', 'fin:IssueDebitNote'];
    show(<JobPage />);
    await screen.findByRole('tab', { name: zhCN.finance.jobs.tabs.profit });
    expect(await screen.findByRole('button', { name: zhCN.finance.jobs.actions.debit })).toBeTruthy();
    expect(screen.queryByRole('button', { name: zhCN.finance.jobs.actions.cancel })).toBeNull();
    expect(screen.queryByRole('button', { name: zhCN.finance.jobs.actions.line })).toBeNull();
  });
  it('the whole bank account shows only to who keeps profiles or asks for fapiao', async () => {
    show(<BillingProfilePanel partyId="P" country="CN" />);
    await waitFor(() => expect(screen.getByText(zhCN.finance.accountEnds('1234'))).toBeTruthy());
    expect(document.body.textContent).not.toContain('6222');
    expect(screen.queryByRole('button', { name: zhCN.finance.billing.change })).toBeNull();
    cleanup(); client.clear();
    permissions = ['fin:Read', 'fin:SetBillingProfile'];
    show(<BillingProfilePanel partyId="P" country="CN" />);
    await waitFor(() => expect(screen.getByText('6222 0000 1234')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: zhCN.finance.billing.change }));
    expect(screen.getByLabelText(zhCN.finance.billing.account, { exact: false })).toHaveProperty('value', '6222 0000 1234');
  });
});
