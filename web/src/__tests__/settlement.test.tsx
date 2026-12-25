import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { holdSays } from '../i18n/settlement';
import { today } from '../components/Lists';
import { forgetUnresolved } from '../components/CommandDialog';
import { allocationBody, dayProblem, fillOldest, maxAllocations, settledSteps, typedSum, type OpenItem } from '../pages/finance/settling';
import { ReceiptPage, RecordReceiptDialog, openNotes, receiptBody, receiptsCSVCells, receiptsCSVHeader, receiptsParams, type ReceiptForm } from '../pages/finance/receipts';
import { PaymentPage, PaymentsPage, openInvoices, paymentBody, paymentsCSVCells, paymentsCSVHeader, paymentsParams, type PaymentForm } from '../pages/finance/payments';
import { JobCommands } from '../pages/finance/job-commands';
import { CreditAccountPage, CreditPage, creditCSVCells, creditCSVHeader, creditRows, creditSteps, termsBody } from '../pages/finance/credit';

// 验收标准_阶段11_界面.md 二十四: the lists' parameters and exports, what a receipt or a payment settles and its bounds,
// amounts of 0 and 3 decimals, the credit's order, its terms and holds with the worker's reasons in Chinese, the
// revision a first account is opened at, and what shows without fin:ReadProfit.

let params: Record<string, string> = { id: 'X' };
let search: Record<string, unknown> = {};
const went = vi.fn();
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => went, useParams: () => params, useSearch: () => search,
  Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

const digits = (c: string) => ({ JPY: 0, CNY: 2, USD: 2, KWD: 3 })[c];
const name = (field: string, value?: string | null) => (value ? `${field}=${value}` : '');
const money = (currency: string, minor: number) => ({ currency, minor });
const s = zhCN.settlement;
const by = (header: readonly string[], cells: unknown[]) => { expect(cells).toHaveLength(header.length); return Object.fromEntries(header.map((h, k) => [h, cells[k]])); };

describe('the lists (3, 5, 6)', () => {
  it('ask FIN as the filters say', () => {
    expect(receiptsParams({ debtor: 'P', show: 'ON_ACCOUNT', from: '2026-12-01' }, 'LE')).toEqual({ legal_entity_id: 'LE', debtor_party_id: 'P', state: '', on_account: 'true', from: '2026-12-01', to: '' });
    expect(receiptsParams({ show: 'CANCELLED' }, '')).toMatchObject({ state: 'CANCELLED', on_account: '' });
    expect(paymentsParams({ creditor: 'C', show: 'RECORDED', to: '2026-12-31' }, 'LE')).toEqual({ legal_entity_id: 'LE', creditor_party_id: 'C', state: 'RECORDED', on_account: '', from: '', to: '2026-12-31' });
  });
  it('export with the header in the cells’ order', () => {
    const settled = { legal_entity_id: 'LE', amount: money('KWD', 1234), unallocated: money('KWD', 0), evidence_source: 'BANK', evidence_ref: 'B-1', state: 'RECORDED', recorded_at: 'T' };
    expect(by(receiptsCSVHeader, receiptsCSVCells({ ...settled, receipt_id: 'R', debtor_party_id: 'P', received_on: 'D', bank_charges: money('KWD', 5) }, name, digits)))
      .toEqual({ 收款编号: 'R', 债务人: 'P', 法人: 'LE', 收款日: 'D', 币种: 'KWD', 到账金额: '1.234', 银行扣费: '0.005', 没核销: '0.000', 凭证来源: 'fin.settlement.source=BANK', 凭证编号: 'B-1', 状态: 'fin.settlement.state=RECORDED', 登记时间: 'T' });
    expect(by(paymentsCSVHeader, paymentsCSVCells({ ...settled, payment_id: 'Y', creditor_party_id: 'C', paid_on: 'D' }, name, digits)))
      .toEqual({ 付款编号: 'Y', 债权人: 'C', 法人: 'LE', 付款日: 'D', 币种: 'KWD', 付款金额: '1.234', 没核销: '0.000', 凭证来源: 'fin.settlement.source=BANK', 凭证编号: 'B-1', 状态: 'fin.settlement.state=RECORDED', 登记时间: 'T' });
    expect(by(creditCSVHeader, creditCSVCells({ debtor_party_id: 'P', legal_entity_id: 'LE', status: 'ON_HOLD', over_limit: true, exposure: money('CNY', 300), unbilled: money('CNY', 100), billed: money('CNY', 200), on_account: [money('USD', 5), money('JPY', 7)],
      terms: [{ version: 1, limit: money('CNY', 250), payment_days: 30, payment_basis: 'END_OF_MONTH' }], holds: [{ hold_no: 1, code: 'MANUAL', reason: '欠款太久' }] }, name, digits)))
      .toEqual({ 债务人: 'P', 法人: 'LE', 状态: 'fin.credit.status=ON_HOLD', 超额: '超额', 币种: 'CNY', 额度: '2.50', 占用: '3.00', 没开账单: '1.00', 已开未结: '2.00', 在账没核销: 'USD 0.05、JPY 7', 账期: 'fin.terms.basis=END_OF_MONTH 30 天', 冻结原因: '欠款太久' });
  });
});

describe('what money settles (5, 6)', () => {
  const item = (id: string, minor: number, why?: string): OpenItem => ({ id, number: `N-${id}`, when: '', date: '', open: money('CNY', minor), ...(why ? { why } : {}) });
  const items = [item('a', 1000), item('b', 500, '争议中'), item('c', 700)];
  it('fills the oldest first, in full while it lasts, never what cannot be paid', () => {
    expect(fillOldest(items, 1200)).toEqual({ a: 1000, c: 200 });
    expect(fillOldest(items, 9000)).toEqual({ a: 1000, c: 700 });
    expect(fillOldest(items, 0)).toEqual({});
    expect(Object.keys(fillOldest(Array.from({ length: maxAllocations + 5 }, (_, k) => item(String(k), 1)), 9000))).toHaveLength(maxAllocations);
  });
  it('sends each amount within what is open and all within what is left', () => {
    const left = money('CNY', 1200);
    expect(allocationBody(items, { a: '10.00', c: ' 2 ' }, left, digits)).toEqual({ allocations: [{ invoice_id: 'a', amount: money('CNY', 1000) }, { invoice_id: 'c', amount: money('CNY', 200) }], date: today() });
    expect(allocationBody(items, { a: '10.01' }, left, digits)).toBe(zhCN.finance.titled('N-a', s.exceedsOpen));
    expect(allocationBody(items, { a: '0' }, left, digits)).toBe(zhCN.finance.titled('N-a', s.aboveZero));
    expect(allocationBody(items, { a: '1.234' }, left, digits)).toBe(zhCN.finance.titled('N-a', zhCN.finance.amountWrong('CNY', 2)));
    expect(allocationBody(items, { a: '10', c: '7' }, left, digits)).toBe(s.exceedsLeft('12.00 CNY'));
    // one that cannot be paid is never sent, whatever was typed before it became so
    expect(allocationBody(items, { b: '5' }, left, digits)).toBe(s.chooseOne);
    expect(allocationBody([{ ...item('k', 5000), open: money('KWD', 5000) }], { k: '4.999' }, money('KWD', 5000), digits)).toMatchObject({ allocations: [{ amount: money('KWD', 4999) }] });
  });
  it('adds up what was typed, and nothing while one is no amount', () => {
    expect(typedSum(items, { a: '1', b: '9', c: '2.5' }, 'CNY', digits)).toBe(350);
    expect(typedSum(items, { a: 'x' }, 'CNY', digits)).toBeNull();
    expect(typedSum(items, {}, 'CNY', digits)).toBe(0);
  });
  it('takes a day not after today and not more than 366 days before', () => {
    expect([dayProblem('收款日', '2026-12-25', '2026-12-25'), dayProblem('收款日', '2025-12-24', '2026-12-25')]).toEqual([null, null]);
    expect(dayProblem('收款日', '2026-12-26', '2026-12-25')).toBe(s.future('收款日'));
    expect(dayProblem('收款日', '2025-12-23', '2026-12-25')).toBe(s.tooOld('收款日'));
    expect(dayProblem('收款日', '', '2026-12-25')).toBe(zhCN.command.required('收款日'));
  });
  it('offers the steps of its state: cancelled only once nothing is allocated', () => {
    const live = { allocation_no: 1, reversed_at: '0001-01-01T00:00:00Z' };
    expect(settledSteps({ state: 'RECORDED', unallocated: money('CNY', 1), allocations: [] })).toEqual({ allocate: true, reverse: true, cancel: true, reverseFirst: false });
    expect(settledSteps({ state: 'RECORDED', unallocated: money('CNY', 0), allocations: [live] })).toEqual({ allocate: false, reverse: true, cancel: false, reverseFirst: true });
    expect(settledSteps({ state: 'RECORDED', unallocated: money('CNY', 1), allocations: [{ ...live, reversed_at: '2026-12-25T00:00:00Z' }] })).toMatchObject({ cancel: true, reverseFirst: false });
    expect(settledSteps({ state: 'CANCELLED', unallocated: money('CNY', 0) })).toEqual({ allocate: false, reverse: false, cancel: false, reverseFirst: false });
  });
  it('lists the notes of its currency, the earliest due first, with how late they are', () => {
    const note = (invoice_id: string, due_date: string, currency = 'CNY', minor = 100) => ({ invoice_id, number: `DN-${invoice_id}`, currency, due_date, open: money(currency, minor) });
    expect(openNotes([note('2', '2026-12-30'), note('1', '2026-12-20'), note('3', '2026-12-01', 'USD'), note('4', '2026-12-01', 'CNY', 0)], 'CNY', '2026-12-25').map((n) => [n.id, n.number, n.when]))
      .toEqual([['1', 'DN-1', '2026-12-20 到期，逾期 5 天'], ['2', 'DN-2', '2026-12-30 到期']]);
  });
  it('lists the invoices with why one cannot be paid now', () => {
    const inv = (invoice_id: string, x: object) => ({ invoice_id, supplier_invoice_no: `S-${invoice_id}`, invoice_date: `2026-12-0${invoice_id}`, days_since_invoice: 3, open: money('CNY', 100), state: 'MATCHED', payable: false, ...x });
    expect(openInvoices([inv('3', { awaiting_approval: true }), inv('1', { payable: true }), inv('2', { state: 'DISPUTED' }), inv('4', { state: 'RECORDED' }), inv('5', {}), inv('6', { open: money('USD', 1) })], 'CNY').map((x) => [x.number, x.why]))
      .toEqual([['S-1', undefined], ['S-2', s.payments.notPayable.DISPUTED], ['S-3', s.payments.notPayable.awaiting], ['S-4', s.payments.notPayable.RECORDED], ['S-5', s.payments.notPayable.other]]);
  });
});

describe('recording money (5, 6)', () => {
  const receipt: ReceiptForm = { entity: 'LE', debtor: 'P', currency: 'JPY', amount: '1,000', charges: '', on: today(), source: 'BANK', ref: ' BK-1 ' };
  it('a receipt with what banks took of it apart, not above it', () => {
    const sent = { receipt_id: 'RC', legal_entity_id: 'LE', debtor_party_id: 'P', amount: money('JPY', 1000), received_on: today(), evidence_source: 'BANK', evidence_ref: 'BK-1' };
    expect(receiptBody('RC', receipt, digits)).toEqual(sent);
    expect(receiptBody('RC', { ...receipt, charges: '0' }, digits)).toEqual(sent);
    expect(receiptBody('RC', { ...receipt, charges: '30' }, digits)).toEqual({ ...sent, bank_charges: money('JPY', 30) });
    expect(receiptBody('RC', { ...receipt, charges: '1001' }, digits)).toBe(s.receipts.chargesOver);
    expect(receiptBody('RC', { ...receipt, amount: '0' }, digits)).toBe(zhCN.finance.titled(s.receipts.cols.amount, s.aboveZero));
    expect(receiptBody('RC', { ...receipt, debtor: '' }, digits)).toBe(zhCN.command.required(s.receipts.cols.debtor));
    expect(receiptBody('RC', { ...receipt, ref: '12月货款' }, digits)).toBe(zhCN.finance.referenceWrong(s.ref));
    expect(receiptBody('RC', { ...receipt, on: '2030-01-01' }, digits)).toBe(s.future(s.receipts.cols.on));
  });
  it('a payment by the same rules', () => {
    const pay: PaymentForm = { entity: 'LE', creditor: 'C', currency: 'KWD', amount: '1.5', on: today(), source: 'ERP', ref: 'V-1' };
    expect(paymentBody('PY', pay, digits)).toEqual({ payment_id: 'PY', legal_entity_id: 'LE', creditor_party_id: 'C', amount: money('KWD', 1500), paid_on: today(), evidence_source: 'ERP', evidence_ref: 'V-1' });
    expect(paymentBody('PY', { ...pay, amount: '0' }, digits)).toBe(zhCN.finance.titled(s.payments.cols.amount, s.aboveZero));
    expect(paymentBody('PY', { ...pay, source: '' }, digits)).toBe(zhCN.command.required(s.source));
  });
});

describe('the credit (3, 4)', () => {
  const a = (debtor_party_id: string, x: object) => ({ debtor_party_id, status: 'OK', exposure: money('CNY', 0), ...x });
  const all = [a('small', { exposure: money('CNY', 5) }), a('big', { exposure: money('CNY', 50) }), a('over', { over_limit: true }), a('held', { status: 'ON_HOLD', holds: [{ hold_no: 1, code: 'MANUAL', reason: 'x' }] }), a('new', { status: 'NO_ACCOUNT', exposure: money('CNY', 9) })];
  it('shows the held first, then the exceeded, then who uses the most', () => {
    expect(creditRows(all, {}).map((x) => x.debtor_party_id)).toEqual(['held', 'over', 'big', 'new', 'small']);
    expect([{ show: 'HELD' }, { show: 'OVER' }, { show: 'NO_ACCOUNT' }, { debtor: 'big' }].map((x) => creditRows(all, x).map((y) => y.debtor_party_id))).toEqual([['held'], ['over'], ['new'], ['big']]);
  });
  it('holds an account only, and releases what is held', () => {
    expect(creditSteps({ status: 'OK' })).toEqual({ terms: true, hold: true, release: false });
    expect(creditSteps({ status: 'ON_HOLD' })).toEqual({ terms: true, hold: false, release: true });
    expect(creditSteps({ status: 'NO_ACCOUNT' })).toEqual({ terms: true, hold: false, release: false });
  });
  it('sets a limit of zero or more and 0 to 365 days', () => {
    const t = { limit: '10,000', days: '30', basis: 'END_OF_MONTH' };
    expect(termsBody(t, 'CNY', digits)).toEqual({ limit: money('CNY', 1_000_000), payment_days: 30, payment_basis: 'END_OF_MONTH' });
    expect(termsBody({ ...t, limit: '0', days: '0' }, 'CNY', digits)).toMatchObject({ limit: money('CNY', 0), payment_days: 0 });
    for (const days of ['', '366', '-1', '1.5']) expect(termsBody({ ...t, days }, 'CNY', digits), days).toBe(s.credit.daysWrong);
    expect(termsBody({ ...t, limit: '' }, 'CNY', digits)).toBe(zhCN.command.required(s.credit.limit));
  });
  it('says the worker’s reasons in Chinese, by the very words the worker writes', () => {
    const go = readFileSync('../internal/bootstrap/credit_holds.go', 'utf8');
    const written = (start: string) => { const at = go.indexOf(`"${start}`); expect(at, start).toBeGreaterThan(0); return go.slice(at + 1, go.indexOf('"', at + 1)); };
    const put = (format: string, values: string[]) => values.reduce((t, v) => t.replace(/%[sd]/, v), format);
    const late = put(written('debit note %s was due'), ['DN-1', '2026-11-01', '45', '30', 'fin.F11', 'DAYS_30']);
    const over = put(written('automatic, by the worker: the exposure'), ['CNY 1234567.80', 'JPY 100', 'fin.F10', 'HOLD']);
    const tail = "; a person's release of this hold stands until the limit is set again";
    expect(holdSays(over + tail, true)).toBe('后台自动冻结：占用 1,234,567.80 CNY 超过额度 100 JPY');
    expect(holdSays(`${over}; and ${late}${tail}`, true)).toBe('后台自动冻结：占用 1,234,567.80 CNY 超过额度 100 JPY；账单 DN-1 在 2026-11-01 到期，已经过了 45 天（超过 30 天就冻结）');
    expect(go).toContain('"automatic, by the worker: "+lateText+"; ');
    expect(holdSays(`automatic, by the worker: ${late}; allocating a receipt`, true)).toBe('后台自动冻结：账单 DN-1 在 2026-11-01 到期，已经过了 45 天（超过 30 天就冻结）');
    expect([holdSays('客户换了老板', false), holdSays(undefined, true)]).toEqual(['客户换了老板', '']);
    // a person's words stay theirs, also when they repeat the worker's (the review, L3)
    expect(holdSays(`${over}${tail}, 但客户说马上付`, false)).toBe(`${over}${tail}, 但客户说马上付`);
  });
});

describe('the pages', () => {
  let client: QueryClient;
  let permissions: string[];
  let answers: Record<string, unknown>;
  let asked: string[];
  let sent: { url: string; body: Record<string, unknown>; ifMatch: string | null }[];
  let refused: string;
  let etag: string;
  let slow: number; // ms before an answer: a page shows what a read under way does to it
  beforeEach(() => {
    permissions = ['fin:*'];
    answers = { '/v1/reference/currencies': { items: [{ code: 'CNY', minor_digits: 2 }] } };
    asked = [];
    sent = [];
    refused = '';
    etag = '"3"';
    slow = 0;
    params = { id: 'X' };
    search = {};
    went.mockClear();
    forgetUnresolved();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      const path = url.split('?')[0]!;
      const answer = (status: number, body: unknown) => new Promise<Response>((done) => setTimeout(done, slow)).then(() => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json', ETag: etag } }));
      if (init?.method === 'POST') {
        sent.push({ url: path, body: JSON.parse(String(init.body)) as Record<string, unknown>, ifMatch: new Headers(init.headers).get('If-Match') });
        return refused === 'VERSION_CONFLICT' ? answer(409, { status: 409, code: refused }) : refused ? answer(422, { status: 422, code: refused }) : answer(200, { subject_id: 'X' });
      }
      asked.push(path);
      if (path.endsWith('/v1/me')) return answer(200, { actor_id: 'me', permissions, named_actions: [] });
      const found = Object.entries(answers).find(([k]) => path.endsWith(k));
      return found?.[1] === null ? answer(404, { status: 404, code: 'NOT_FOUND' }) : answer(200, found?.[1] ?? { items: [] });
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = (ui: ReactNode) => render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
  const amount = async (dialog: ReturnType<typeof within>, number: string) => (await dialog.findByLabelText(new RegExp(`^${s.amountFor(number)}`))) as HTMLInputElement;

  it('a receipt settles the notes: filled from the oldest, changed by the person, read again when they changed', async () => {
    answers['/receipts/X'] = { receipt_id: 'X', legal_entity_id: 'LE', debtor_party_id: 'P', state: 'RECORDED', amount: money('CNY', 1200), unallocated: money('CNY', 1200), allocations: [] };
    const note = (id: string, due_date: string, minor: number, currency = 'CNY') => ({ invoice_id: id, number: `DN-${id}`, currency, due_date, open: money(currency, minor) });
    answers['/debtors/P/open-items'] = { items: [note('b', '2026-12-20', 700), note('a', '2026-12-01', 1000), note('u', '2026-12-01', 5, 'USD')] };
    show(<ReceiptPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.receipts.allocate }));
    const dialog = within(await screen.findByRole('dialog'));
    await waitFor(async () => expect((await amount(dialog, 'DN-a')).value).toBe('10.00'));
    expect((await amount(dialog, 'DN-b')).value).toBe('2.00');
    await dialog.findByText(s.receipts.otherCurrency('CNY'));
    fireEvent.change(await amount(dialog, 'DN-b'), { target: { value: '' } });
    refused = 'FIN_OVER_ALLOCATED';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await dialog.findByText(zhCN.errors.FIN_OVER_ALLOCATED);
    // a credit note took half of the first meanwhile
    answers['/debtors/P/open-items'] = { items: [note('a', '2026-12-01', 500)] };
    fireEvent.click(await dialog.findByRole('button', { name: zhCN.command.reload }));
    await waitFor(() => expect(dialog.queryByLabelText(new RegExp(s.amountFor('DN-b')))).toBeNull());
    refused = '';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await dialog.findByText(zhCN.finance.titled('DN-a', s.exceedsOpen));
    fireEvent.click(dialog.getByRole('button', { name: s.fill }));
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toMatchObject({ ifMatch: '"3"', body: { allocations: [{ invoice_id: 'a', amount: money('CNY', 500) }], date: today() } });
    expect(sent[1]!.url).toContain('/v1/fin/receipts/X/allocations');
    await screen.findByText(s.receipts.done.allocate);
  });

  it('a receipt with an allocation in force says to take it back before it is cancelled', async () => {
    answers['/receipts/X'] = { receipt_id: 'X', legal_entity_id: 'LE', debtor_party_id: 'P', state: 'RECORDED', amount: money('CNY', 1000), unallocated: money('CNY', 0), allocations: [{ allocation_no: 1, invoice_id: 'a', invoice_number: 'DN-a', amount: money('CNY', 1000), reversed_at: '0001-01-01T00:00:00Z' }] };
    show(<ReceiptPage />);
    await screen.findByText(s.reverseFirst);
    expect([s.cancel, s.receipts.allocate].map((label) => screen.queryByRole('button', { name: label }))).toEqual([null, null]);
    fireEvent.click(await screen.findByRole('button', { name: s.reverseOf(1, 'DN-a') }));
    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.change(dialog.getByLabelText(new RegExp(zhCN.reason.label)), { target: { value: '核销错了账单' } });
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ body: { reason: '核销错了账单', date: today() } });
    expect(sent[0]!.url).toContain('/receipts/X/allocations/1/reverse');
    expect(asked.filter((p) => p.includes('debtor-invoices'))).toEqual([]); // the receipt names its notes (the review, L6)
  });

  it('an amount typed for a note somebody else settled is said not to count', async () => {
    answers['/receipts/X'] = { receipt_id: 'X', legal_entity_id: 'LE', debtor_party_id: 'P', state: 'RECORDED', amount: money('CNY', 1200), unallocated: money('CNY', 1200), allocations: [] };
    const note = (id: string, minor: number) => ({ invoice_id: id, number: `DN-${id}`, currency: 'CNY', due_date: '2026-12-01', open: money('CNY', minor) });
    answers['/debtors/P/open-items'] = { items: [note('a', 1000), note('b', 700)] };
    show(<ReceiptPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.receipts.allocate }));
    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.change(await amount(dialog, 'DN-b'), { target: { value: '1.5' } });
    refused = 'VERSION_CONFLICT';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    answers['/debtors/P/open-items'] = { items: [note('a', 1000)] };
    fireEvent.click(await dialog.findByRole('button', { name: zhCN.command.reload }));
    await dialog.findByText(s.gone('DN-b', '1.5', s.settledMeanwhile));
    fireEvent.click(dialog.getByRole('button', { name: s.fill }));
    await waitFor(() => expect(dialog.queryByText(s.gone('DN-b', '1.5', s.settledMeanwhile))).toBeNull());
  });

  it('a receipt of unknown result is offered again for the debtor it was opened for, and for no other (the review, L4)', async () => {
    const dialogFor = (debtor: string) => show(<RecordReceiptDialog entity="LE" debtor={debtor} onClose={() => {}} />);
    const first = dialogFor('P');
    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.receipts.cols.amount}`)), { target: { value: '100' } });
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.ref}`)), { target: { value: 'BK-1' } });
    refused = 'COMMIT_UNCERTAIN';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await dialog.findByRole('button', { name: zhCN.command.resend });
    first.unmount();
    const other = dialogFor('Q');
    await screen.findByRole('dialog');
    expect(screen.queryByRole('button', { name: zhCN.command.resend })).toBeNull();
    other.unmount();
    dialogFor('P');
    await screen.findByRole('button', { name: zhCN.command.resend });
  });

  it('a step somebody else took meanwhile is said, with who, and not sent', async () => {
    const live = { allocation_no: 1, invoice_id: 'a', invoice_number: 'DN-a', amount: money('CNY', 1000), reversed_at: '0001-01-01T00:00:00Z' };
    const receipt = { receipt_id: 'X', legal_entity_id: 'LE', debtor_party_id: 'P', state: 'RECORDED', amount: money('CNY', 1000), unallocated: money('CNY', 0), allocations: [live] };
    answers['/receipts/X'] = receipt;
    show(<ReceiptPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.reverseOf(1, 'DN-a') }));
    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.change(dialog.getByLabelText(new RegExp(zhCN.reason.label)), { target: { value: '核销错了账单' } });
    refused = 'VERSION_CONFLICT';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    const reload = await dialog.findByRole('button', { name: zhCN.command.reload });
    answers['/receipts/X'] = { ...receipt, allocations: [{ ...live, reversed_by: 'wang', reverse_reason: 'x', reversed_at: '2026-12-25T00:00:00Z' }] };
    etag = '"4"';
    refused = '';
    fireEvent.click(reload);
    await dialog.findByText(s.alreadyReversed('wang'));
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(dialog.getAllByText(s.alreadyReversed('wang'))).toHaveLength(2)); // said, and why it was not sent
    expect(sent).toHaveLength(1);
  });

  it('a receipt somebody else cancelled meanwhile says so and is not sent again', async () => {
    answers['/reference/enumerations'] = { items: [] };
    const receipt = { receipt_id: 'X', legal_entity_id: 'LE', debtor_party_id: 'P', state: 'RECORDED', amount: money('CNY', 1000), unallocated: money('CNY', 1000), allocations: [] };
    answers['/receipts/X'] = receipt;
    show(<ReceiptPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.cancel }));
    const dialog = within(await screen.findByRole('dialog'));
    answers['/receipts/X'] = { ...receipt, state: 'CANCELLED', cancelled_by: 'wang', unallocated: money('CNY', 0) };
    await client.refetchQueries({ queryKey: ['fin-receipt', 'X'] }); // as when the window is looked at again
    await dialog.findByText(s.alreadyCancelled('wang'));
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(dialog.getAllByText(s.alreadyCancelled('wang'))).toHaveLength(2));
    expect(sent).toEqual([]);
  });

  it('a payment offers only what may be paid, and says why of the rest', async () => {
    answers['/creditor-payments/X'] = { payment_id: 'X', legal_entity_id: 'LE', creditor_party_id: 'C', state: 'RECORDED', amount: money('CNY', 900), unallocated: money('CNY', 900), allocations: [] };
    answers['/creditors/C/account'] = { open_items: [{ invoice_id: 'd', supplier_invoice_no: 'MU-D', invoice_date: '2026-11-01', open: money('CNY', 500), state: 'DISPUTED', payable: false }, { invoice_id: 'm', supplier_invoice_no: 'MU-M', invoice_date: '2026-12-01', open: money('CNY', 600), state: 'MATCHED', payable: true }] };
    show(<PaymentPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.payments.allocate }));
    const dialog = within(await screen.findByRole('dialog'));
    await waitFor(async () => expect((await amount(dialog, 'MU-M')).value).toBe('6.00'));
    expect(dialog.queryByLabelText(new RegExp(s.amountFor('MU-D')))).toBeNull();
    expect(dialog.getByRole('list').textContent).toContain(s.payments.notPayable.DISPUTED);
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.body).toMatchObject({ allocations: [{ invoice_id: 'm', amount: money('CNY', 600) }] });
  });

  it('without fin:ReadProfit the payments show nothing and ask nothing', async () => {
    permissions = ['fin:Read'];
    show(<><PaymentsPage /><PaymentPage /></>);
    await waitFor(() => expect(asked.some((p) => p.endsWith('/v1/me'))).toBe(true));
    await waitFor(() => expect(screen.getAllByText(zhCN.finance.noCostRight)).toHaveLength(2));
    expect(asked.filter((p) => p.includes('creditor'))).toEqual([]);
  });

  it('a debtor without an account shows what it uses, and its first terms open the account', async () => {
    search = { entity: 'LE' };
    answers['/debtors/X/credit'] = null;
    answers['/credit-exposure'] = { items: [{ debtor_party_id: 'X', status: 'NO_ACCOUNT', exposure: money('CNY', 4200), unbilled: money('CNY', 4200), billed: money('CNY', 0) }] };
    answers['/legal-entities/LE/policy'] = { functional_currency: 'CNY' };
    show(<CreditAccountPage />);
    await screen.findByText(s.credit.noAccount);
    expect((await screen.findAllByText(/42\.00/)).length).toBeGreaterThan(0);
    expect(screen.queryByRole('button', { name: s.credit.hold })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: s.credit.set }));
    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.credit.limit}`)), { target: { value: '5000' } });
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.credit.days}`)), { target: { value: '30' } });
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ ifMatch: '"0"', body: { limit: money('CNY', 500_000), payment_days: 30, payment_basis: 'INVOICE_DATE' } });
  });

  it('a debtor held by the worker says why in Chinese, and what a release means to it', async () => {
    search = { entity: 'LE' };
    answers['/debtors/X/credit'] = { debtor_party_id: 'X', status: 'ON_HOLD', over_limit: true, exposure: money('CNY', 12000), terms: [{ version: 1, limit: money('CNY', 10000), payment_days: 30, payment_basis: 'INVOICE_DATE' }],
      holds: [{ hold_no: 1, code: 'OVER_LIMIT', reason: 'automatic, by the worker: the exposure CNY 120.00 is over the limit CNY 100.00 (setting fin.F10 HOLD); a person', placed_by: 'cargo-worker', placed_at: '2026-12-25T00:00:00Z', released_at: '0001-01-01T00:00:00Z' }] };
    show(<CreditAccountPage />);
    await screen.findByText(s.credit.heldEffect);
    expect(document.body.textContent).toContain('占用 120.00 CNY 超过额度 100.00 CNY');
    expect(document.body.textContent).not.toContain('by the worker');
    fireEvent.click(screen.getByRole('button', { name: s.credit.release }));
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.getByText(s.credit.after.OVER_LIMIT!)).toBeTruthy();
    fireEvent.change(dialog.getByLabelText(new RegExp(zhCN.reason.label)), { target: { value: '客户答应明天付款' } });
    fireEvent.click(dialog.getByRole('button', { name: s.credit.release }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ ifMatch: '"3"', body: { reason: '客户答应明天付款' } });
    expect(sent[0]!.url).toContain('/debtors/X/credit-holds/release');
  });

  // V2.193's review, M1: the debit note's dialog and this page read the account under one key, in either order
  const job = { job_id: 'J', legal_entity_id: 'LE', functional_currency: 'CNY', state: 'OPEN', lines: [{ line_no: 1, charge_code: 'AIR', sell: [{ version: 1, party_id: 'X', status: 'ESTIMATED', amount: money('CNY', 100) }] }] };
  const noteDialog = () => <JobCommands job={job as never} revision={'"1"'} dialog="debit" close={() => {}} reload={() => Promise.resolve(null)} done={() => {}} />;
  const account = (version: number, days: number, x: object = {}) => ({ debtor_party_id: 'X', status: 'OK', exposure: money('CNY', 0), holds: [],
    terms: Array.from({ length: version }, (_, k) => ({ version: k + 1, limit: money('CNY', 100_000 * (k + 1)), payment_days: days, payment_basis: 'INVOICE_DATE', set_by: `p${k + 1}` })), ...x });
  it('the credit and the debit note’s terms share what was read, whichever is opened first', async () => {
    search = { entity: 'LE' };
    client.setDefaultOptions({ queries: { retry: false, staleTime: 60_000 } }); // what the other page read is shown, not read again
    answers['/debtors/X/credit'] = account(1, 45);
    const page = show(<CreditAccountPage />);
    await screen.findByText(s.credit.noHolds);
    page.unmount();
    const note = show(noteDialog());
    await within(await screen.findByRole('dialog')).findByText(/45 天/);
    note.unmount();
    client.clear();
    const first = show(noteDialog());
    await within(await screen.findByRole('dialog')).findByText(/45 天/);
    first.unmount();
    show(<CreditAccountPage />);
    await screen.findByText(s.credit.noHolds);
    expect(screen.getAllByText(/45 天/).length).toBeGreaterThan(0);
  });
  it('without an account both say so, and what is typed for the first terms outlives a re-read', async () => {
    search = { entity: 'LE' };
    answers['/debtors/X/credit'] = null;
    answers['/legal-entities/LE/policy'] = { functional_currency: 'CNY' };
    const note = show(noteDialog());
    await within(await screen.findByRole('dialog')).findByText(zhCN.finance.notes.noTerms);
    note.unmount();
    client.clear(); // and the page on its own
    show(<CreditAccountPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.credit.set }));
    const dialog = within(await screen.findByRole('dialog'));
    const limit = () => dialog.getByLabelText(new RegExp(`^${s.credit.limit}`)) as HTMLInputElement;
    fireEvent.change(limit(), { target: { value: '5000' } });
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.credit.days}`)), { target: { value: '30' } });
    slow = 20;
    await client.refetchQueries({ queryKey: ['fin-credit', 'LE', 'X'] }); // the window looked at again: still no account
    slow = 0;
    expect(limit().isConnected).toBe(true); // the same form, not another one opened empty
    expect(limit().value).toBe('5000');
    refused = 'VERSION_CONFLICT';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    const reload = await dialog.findByRole('button', { name: zhCN.command.reload });
    // somebody else opened it meanwhile, with other terms
    answers['/debtors/X/credit'] = account(1, 60);
    etag = '"1"';
    refused = '';
    fireEvent.click(reload);
    await dialog.findByText(zhCN.command.reloaded);
    expect(limit().value).toBe('5000');
    expect(dialog.getByText(/p1 设的/).textContent).toContain('60 天');
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toMatchObject({ ifMatch: '"1"', body: { limit: money('CNY', 500_000), payment_days: 30 } });
  });
  it('terms changed by somebody else are shown, and what was not typed follows them (the review, M2)', async () => {
    search = { entity: 'LE' };
    answers['/debtors/X/credit'] = account(1, 30);
    show(<CreditAccountPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.credit.change }));
    const dialog = within(await screen.findByRole('dialog'));
    const field = (label: string) => dialog.getByLabelText(new RegExp(`^${label}`)) as HTMLInputElement;
    await waitFor(() => expect(field(s.credit.limit).value).toBe('1000.00'));
    fireEvent.change(field(s.credit.limit), { target: { value: '3000' } });
    refused = 'VERSION_CONFLICT';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    const reload = await dialog.findByRole('button', { name: zhCN.command.reload });
    answers['/debtors/X/credit'] = account(2, 7);
    etag = '"4"';
    refused = '';
    fireEvent.click(reload);
    await dialog.findByText(zhCN.command.reloaded);
    expect([field(s.credit.limit).value, field(s.credit.days).value]).toEqual(['3000', '7']);
    expect(dialog.getByText(/第 2 版，p2 设的/).textContent).toContain('2,000.00');
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toMatchObject({ ifMatch: '"4"', body: { limit: money('CNY', 300_000), payment_days: 7 } });
  });
  it('a hold or a release somebody else did meanwhile is said, with who, and not sent (the review, L5)', async () => {
    search = { entity: 'LE' };
    const hold = { hold_no: 1, code: 'MANUAL', reason: '欠款太久', placed_by: 'wang', placed_at: '2026-12-24T00:00:00Z' };
    const open = async (label: string) => {
      fireEvent.click(await screen.findByRole('button', { name: label }));
      const dialog = within(await screen.findByRole('dialog'));
      fireEvent.change(dialog.getByLabelText(new RegExp(zhCN.reason.label)), { target: { value: '客户答应明天付款' } });
      return dialog;
    };
    const refuses = async (dialog: ReturnType<typeof within>, says: string, button: string) => {
      await client.refetchQueries({ queryKey: ['fin-credit', 'LE', 'X'] });
      await dialog.findByText(says);
      fireEvent.click(dialog.getByRole('button', { name: button }));
      await waitFor(() => expect(dialog.getAllByText(says)).toHaveLength(2));
      expect(sent).toEqual([]);
    };
    answers['/debtors/X/credit'] = account(1, 30, { status: 'ON_HOLD', holds: [hold] });
    const page = show(<CreditAccountPage />);
    const release = await open(s.credit.release);
    answers['/debtors/X/credit'] = account(1, 30, { holds: [{ ...hold, released_by: 'li', released_at: '2026-12-25T00:00:00Z', release_reason: 'x' }] });
    await refuses(release, s.credit.alreadyReleased('li'), s.credit.release);
    expect(release.getByText(new RegExp('欠款太久'))).toBeTruthy(); // what it was opened for still shows
    // and another hold placed since is not released with the reason typed for the first (the recheck, N2)
    answers['/debtors/X/credit'] = account(1, 30, { status: 'ON_HOLD', holds: [{ ...hold, released_by: 'li', released_at: '2026-12-25T00:00:00Z', release_reason: 'x' }, { ...hold, hold_no: 2, placed_by: 'cargo-worker', reason: '另一个原因' }] });
    await refuses(release, s.credit.heldAgain('li'), s.credit.release);
    page.unmount();
    answers['/debtors/X/credit'] = account(1, 30, { holds: [] });
    show(<CreditAccountPage />);
    const place = await open(s.credit.hold);
    answers['/debtors/X/credit'] = account(1, 30, { status: 'ON_HOLD', holds: [{ ...hold, placed_by: 'cargo-worker' }] });
    await refuses(place, s.credit.alreadyHeld(s.credit.byWorker), s.credit.hold);
  });

  it('the credit asks for a legal entity first, and a reader sees no button', async () => {
    permissions = ['fin:Read'];
    const page = show(<CreditPage />);
    await screen.findByText(s.credit.chooseEntity);
    expect(asked.filter((p) => p.includes('credit'))).toEqual([]);
    page.unmount();
    search = { entity: 'LE' };
    answers['/debtors/X/credit'] = { debtor_party_id: 'X', status: 'OK', exposure: money('CNY', 0), terms: [], holds: [] };
    show(<CreditAccountPage />);
    await screen.findByText(s.credit.noHolds);
    for (const label of [s.credit.set, s.credit.hold, s.credit.release]) expect(screen.queryByRole('button', { name: label })).toBeNull();
  });
});
