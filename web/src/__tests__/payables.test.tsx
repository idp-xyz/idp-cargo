import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { commandSpec, configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { PayablesPage, invoiceBody, linesTotal, payablesCSVCells, payablesCSVHeader, payablesParams, type InvoiceForm, type OpenAccrual } from '../pages/finance/payables';
import { CreditorInvoicePage, accrualKey, cancelBody, correctionKinds, invoiceSteps, leftOfLine, matchBody, matchable, type MatchForm } from '../pages/finance/creditor-invoice';
import { poolsCSVCells, poolsCSVHeader, poolsParams } from '../pages/finance/pools';
import { attributionRows, attributionsBody, emptyAttribution, inForce, lineMethods, manualBody, previewBody, scopeBody, scopeOf, scopeOptions, scopeText, type Pool, type PreviewForm } from '../pages/finance/pool-commands';
import { PoolPage, linesToDivide, oneStepAllowed, poolLineSteps, quantityText, shareRows } from '../pages/finance/pool';
import { ConsolProfitPanel, unexplained } from '../pages/finance/consol-profit';
import { ProfitPage, mayReview, profitCSVCells, profitCSVHeader, type ProfitRow } from '../pages/finance/profit';

// 验收标准_阶段11_界面.md 二十二 20: the lists' parameters and exports, the invoice as recorded, a match's parts and their
// sum, who bears the part of a house that left and its sum, amounts of 0 and 3 decimals, what may be done by state, and
// what shows without fin:ReadProfit.

let params: Record<string, string> = { id: 'X' };
let search: Record<string, unknown> = {};
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => () => {}, useParams: () => params, useSearch: () => search,
  Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

const digits = (c: string) => ({ JPY: 0, CNY: 2, USD: 2, KWD: 3 })[c];
const name = (field: string, value?: string | null) => (value ? `${field}=${value}` : '');
const money = (currency: string, minor: number) => ({ currency, minor });
const p = zhCN.finance.payables;
const i = zhCN.finance.creditorInvoice;
const o = zhCN.finance.pools;

describe('the lists (6, 12, 18)', () => {
  it('ask FIN as the filters say', () => {
    expect(payablesParams({ creditor: 'C' }, 'LE')).toEqual({ legal_entity_id: 'LE', creditor_party_id: 'C', state: '', awaiting_approval: '', open: '' });
    expect(payablesParams({ show: 'AWAITING' }, '')).toMatchObject({ awaiting_approval: 'true', state: '', open: '' });
    expect(payablesParams({ show: 'OPEN' }, '')).toMatchObject({ awaiting_approval: '', state: '', open: 'true' });
    expect(payablesParams({ show: 'DISPUTED' }, '')).toMatchObject({ awaiting_approval: '', state: 'DISPUTED', open: '' });
    expect(poolsParams({ consolidation: ' C-1 ', kind: 'AIR', state: 'OPEN', unapportioned: '1' }, 'LE')).toEqual({ legal_entity_id: 'LE', consolidation_id: 'C-1', mode: 'AIR', state: 'OPEN', unapportioned: 'true' });
  });
  it('export with the header in the cells’ order', () => {
    const by = (header: readonly string[], cells: unknown[]) => { expect(cells).toHaveLength(header.length); return Object.fromEntries(header.map((h, k) => [h, cells[k]])); };
    expect(by(payablesCSVHeader, payablesCSVCells({ invoice_id: 'I', supplier_invoice_no: 'S', creditor_party_id: 'C', legal_entity_id: 'LE', invoice_date: 'D', total: money('KWD', 1234), open: money('KWD', 0), state: 'MATCHED', awaiting_approval: true, recorded_at: 'T' }, name, digits)))
      .toEqual({ 记录号: 'I', 供应商发票号: 'S', 债权人: 'C', 法人: 'LE', 发票日期: 'D', 币种: 'KWD', 合计: '1.234', 未付: '0.000', 状态: 'fin.creditor.state=MATCHED', 等批准: '是', 登记时间: 'T' });
    expect(by(poolsCSVHeader, poolsCSVCells({ pool_id: 'P', consolidation_id: 'C', legal_entity_id: 'LE', mode: 'AIR', state: 'OPEN', lines: 3, lines_accrued: 2, lines_not_apportioned: 1, last_apportionment: 0, opened_at: 'T' }, name)))
      .toEqual({ 成本池: 'P', 集拼: 'C', 法人: 'LE', 种类: 'fin.pool.mode=AIR', 状态: 'fin.pool.state=OPEN', 成本行: 3, 还在等发票: 2, 没分摊过: 1, 最近一次分摊: '', 开立时间: 'T' });
    const row = { job_id: 'J', shipment_id: 'S', customer_party_id: 'P', state: 'OPEN', currency: 'JPY', revenue: money('JPY', 5), cost: money('JPY', 9), profit: money('JPY', -4) } as ProfitRow;
    expect(by(profitCSVHeader, profitCSVCells(row, name, digits))).toEqual({ 作业单号: 'J', 货票: 'S', 客户: 'P', 状态: 'fin.job.state=OPEN', 币种: 'JPY', 收入: '5', 成本: '9', 利润: '-4' });
    expect([mayReview(row), mayReview({ ...row, state: 'CLOSED' }), mayReview({ ...row, profit: money('JPY', 0) })]).toEqual([true, false, false]);
  });
});

describe('an invoice as recorded (7)', () => {
  const line = { code: 'AIR_FREIGHT', description: '', ref: ' 781-1 ', amount: '1,000' };
  const form: InvoiceForm = { entity: 'LE', creditor: 'C', number: ' MU-1 ', date: '2026-12-20', currency: 'CNY', taxKind: '', taxNumber: '', lines: [line] };
  it('sends its lines in minor units, the tax document whole or not at all', () => {
    expect(invoiceBody('CI-1', form, digits)).toEqual({ invoice_id: 'CI-1', legal_entity_id: 'LE', creditor_party_id: 'C', supplier_invoice_no: 'MU-1', invoice_date: '2026-12-20', currency: 'CNY',
      lines: [{ charge_code: 'AIR_FREIGHT', amount: 100_000, supplier_ref: '781-1' }] });
    expect(invoiceBody('CI-1', { ...form, currency: 'JPY', taxKind: 'FOREIGN_INVOICE', taxNumber: 'F1' }, digits)).toMatchObject({ tax_document_kind: 'FOREIGN_INVOICE', tax_document_number: 'F1', lines: [{ amount: 1000 }] });
    expect(invoiceBody('CI-1', { ...form, taxKind: 'FOREIGN_INVOICE' }, digits)).toBe(p.taxTogether);
    expect(invoiceBody('CI-1', { ...form, taxNumber: 'F1' }, digits)).toBe(p.taxTogether);
    expect(invoiceBody('CI-1', { ...form, creditor: '' }, digits)).toBe(zhCN.command.required(p.cols.creditor));
  });
  it('names the line that is wrong, and takes none at zero', () => {
    expect(invoiceBody('CI-1', { ...form, lines: [line, { ...line, code: '' }] }, digits)).toBe(p.lineNeeds(2, zhCN.finance.jobs.lineCols.code));
    expect(invoiceBody('CI-1', { ...form, lines: [line, { ...line, amount: '1.234' }] }, digits)).toBe(p.lineSays(2, zhCN.finance.amountWrong('CNY', 2)));
    expect(invoiceBody('CI-1', { ...form, lines: [{ ...line, amount: '0' }] }, digits)).toBe(p.lineSays(1, p.aboveZero));
    expect(invoiceBody('CI-1', { ...form, lines: [] }, digits)).toBe(p.oneLine);
  });
  it('adds up what was typed, and says nothing while a line is no amount', () => {
    expect(linesTotal([line, { ...line, amount: '0.005' }], 'KWD', digits)).toEqual(money('KWD', 1_000_005));
    expect(linesTotal([line, { ...line, amount: '' }], 'CNY', digits)).toBeNull();
  });
});

describe('matching (9)', () => {
  const accrual = (id: string, no: number, code: string, open: number, currency = 'CNY'): OpenAccrual => ({ target: { kind: 'POOL_COST', id, line_no: no }, charge_code: code, amount: money(currency, open), open: money(currency, open) });
  const a = accrual('P1', 1, 'AIR_FREIGHT', 10_000);
  const b = accrual('P1', 2, 'FUEL', 5_000);
  const lines = [{ no: 1, charge_code: 'AIR_FREIGHT', amount: 12_000 }];
  const take = (amount: string, final: boolean, reason = '', line = 1): MatchForm => ({ line, amount, final, reason });
  it('divides a line over accruals and comes to its amount', () => {
    const chosen = { [accrualKey(a)]: take('100', true), [accrualKey(b)]: take('20', false, '燃油并在运费里') };
    expect(leftOfLine(lines[0]!, chosen, 'CNY', digits)).toBe(0);
    expect(matchBody(lines, [a, b], chosen, 'CNY', digits)).toEqual({ matches: [
      { line_no: 1, target: a.target, amount: 10_000, final: true }, { line_no: 1, target: b.target, amount: 2_000, final: false, reason: '燃油并在运费里' },
    ] });
    expect(leftOfLine(lines[0]!, { [accrualKey(a)]: take('130', true) }, 'CNY', digits)).toBe(-1_000);
    expect(leftOfLine(lines[0]!, { [accrualKey(a)]: take('x', true) }, 'CNY', digits)).toBeNull();
  });
  it('is refused short, over, beyond what is open, or on another charge code without a reason', () => {
    const at = (x: OpenAccrual) => i.toOf(1, x.target!.id!, x.target!.line_no!);
    expect(matchBody(lines, [a, b], {}, 'CNY', digits)).toBe(i.lineUnmatched(1));
    expect(matchBody(lines, [a, b], { [accrualKey(a)]: take('100', true) }, 'CNY', digits)).toBe(i.lineNotEven(1));
    expect(matchBody(lines, [a, b], { [accrualKey(a)]: take('120', false) }, 'CNY', digits)).toBe(zhCN.finance.titled(at(a), i.exceeds));
    expect(matchBody(lines, [a, b], { [accrualKey(a)]: take('120', true) }, 'CNY', digits)).toMatchObject({ matches: [{ amount: 12_000, final: true }] }); // final: the excess is the variance
    expect(matchBody(lines, [a, b], { [accrualKey(b)]: take('120', true) }, 'CNY', digits)).toBe(zhCN.finance.titled(at(b), i.codeReason('AIR_FREIGHT', 'FUEL')));
    expect(matchBody(lines, [a, b], { [accrualKey(a)]: take('0', true) }, 'CNY', digits)).toBe(zhCN.finance.titled(at(a), p.aboveZero));
  });
  it('takes accruals in the invoice’s currency only', () => {
    expect([matchable(a, 'CNY'), matchable(a, 'USD'), matchable({}, undefined)]).toEqual([true, false, false]);
  });
});

describe('an invoice’s steps and its cancellation (8, 10, 11)', () => {
  it('follow its state: a matched one is disputed before it is cancelled, a paid one is not', () => {
    expect(invoiceSteps({ state: 'RECORDED' })).toEqual({ match: true, approve: false, dispute: true, resolve: false, cancel: true });
    expect(invoiceSteps({ state: 'MATCHED', awaiting_approval: true })).toEqual({ match: false, approve: true, dispute: true, resolve: false, cancel: false });
    expect(invoiceSteps({ state: 'DISPUTED' })).toEqual({ match: false, approve: false, dispute: false, resolve: true, cancel: true });
    expect(invoiceSteps({ state: 'DISPUTED', paid: money('CNY', 1) }).cancel).toBe(false);
    expect(Object.values(invoiceSteps({ state: 'CANCELLED' }))).toEqual([false, false, false, false, false]);
  });
  it('a supplier’s correction names its document, by the tax document’s kind; our own error names none', () => {
    expect(correctionKinds('SPECIAL_FAPIAO')).toEqual(['RED_LETTER_SPECIAL_FAPIAO']);
    expect(correctionKinds('ORDINARY_FAPIAO')).toEqual(['RED_LETTER_ORDINARY_FAPIAO']);
    expect(correctionKinds(undefined)).toEqual(['CREDIT_NOTE', 'CORRECTED_INVOICE', 'REPLACEMENT_INVOICE']);
    expect(cancelBody('DATA_CORRECTION', { kind: 'CREDIT_NOTE', number: 'CN-1' }, '金额录错了')).toEqual({ kind: 'DATA_CORRECTION', reason: '金额录错了' });
    expect(cancelBody('CARRIER_CORRECTION', { kind: 'CREDIT_NOTE', number: ' CN-1 ' }, '航司冲回')).toEqual({ kind: 'CARRIER_CORRECTION', reason: '航司冲回', correction: { kind: 'CREDIT_NOTE', number: 'CN-1' } });
    expect(cancelBody('CARRIER_CORRECTION', { kind: 'CREDIT_NOTE', number: '' }, '航司冲回')).toBe(zhCN.command.required(i.correctionNumber));
    expect(cancelBody('', { kind: '', number: '' }, '航司冲回')).toBe(zhCN.command.required(i.cancelKind));
  });
});

const cost = (no: number, minor: number, more: object = {}) => ({ line_no: no, charge_code: 'AIR_FREIGHT', cost: money('CNY', minor), status: 'ACCRUED', versions: [{ version: 1, amount: money('CNY', minor) }], ...more });
const pool: Pool = {
  pool_id: 'P', consolidation_id: 'C', legal_entity_id: 'LE', mode: 'AIR', state: 'OPEN', functional_currency: 'CNY', revision: 7,
  lines: [cost(1, 10_000), cost(2, 5_000, { load_unit_no: 1 }), cost(3, 0, { status: 'RELEASED' })],
  apportionments: [
    { apportionment_no: 1, lines: [{ line_no: 1, shares: [{ shipment_id: 'A', amount: money('CNY', 10_000) }] }, { line_no: 2, shares: [] }] },
    { apportionment_no: 2, lines: [{ line_no: 1, method: 'CHARGEABLE', shares: [{ share_no: 1, shipment_id: 'A', quantity: 300_000, unit: 'GRM', amount: money('CNY', 6_000) }], attributions: [{ shipment_id: 'B', loss: money('CNY', 1_000), exception: money('CNY', 3_000), party: 'CARRIER', voucher: 'V1' }] }] },
  ],
  attributions: [{ line_no: 1, former_shares: [{ shipment_id: 'D', amount: money('CNY', 2_000), end: 'DETACHED' }] }],
};

describe('a pool’s lines and shares (13)', () => {
  it('a line’s scope: all of it, a load unit, or the loose cargo', () => {
    expect([scopeText({}, 'AIR'), scopeText({ load_unit_no: 2 }, 'AIR'), scopeText({ load_unit_no: 2 }, 'SEA_LCL'), scopeText({ loose: true }, 'AIR')]).toEqual([o.whole, o.uld(2), o.container(2), o.loose]);
    expect(['', 'LOOSE', '3'].map(scopeBody)).toEqual([{}, { loose: true }, { load_unit_no: 3 }]);
    expect([scopeOf({}), scopeOf({ loose: true }), scopeOf({ load_unit_no: 4 })]).toEqual(['', 'LOOSE', '4']);
    // removed_at comes as the zero time on every unit: the status says which are removed
    const never = '0001-01-01T00:00:00Z';
    expect(scopeOptions([{ unit_no: 1, type_code: 'PMC', status: 'CLOSED', removed_at: never }, { unit_no: 2, status: 'REMOVED', removed_at: '2026-12-24T00:00:00Z' }], 'AIR').map((x) => x.value)).toEqual(['', '1', 'LOOSE']);
    expect(scopeOptions([{ unit_no: 1, status: 'PLANNED', removed_at: never }], 'SEA_LCL').map((x) => x.value)).toEqual(['', '1']);
    const all = ['CHARGEABLE', 'TEU', 'CONTAINER_COUNT', 'MANUAL', 'RETAINED'].map((value) => ({ value, label: value }));
    expect(lineMethods('SEA_LCL', '', all).map((x) => x.value)).toEqual(['CHARGEABLE', 'TEU', 'CONTAINER_COUNT', 'MANUAL']);
    expect(lineMethods('SEA_LCL', '1', all).map((x) => x.value)).toEqual(['CHARGEABLE', 'MANUAL']);
    expect(lineMethods('AIR', '', all).map((x) => x.value)).toEqual(['CHARGEABLE', 'MANUAL']);
  });
  it('is revised and released while open; an air load unit’s line apportioned once may need two people', () => {
    expect(poolLineSteps(pool, pool.lines![0]!)).toEqual({ revise: true, release: true, ask: false });
    expect(poolLineSteps(pool, pool.lines![1]!)).toEqual({ revise: true, release: true, ask: true });
    expect(poolLineSteps(pool, pool.lines![2]!)).toEqual({ revise: false, release: false, ask: false });
    expect(poolLineSteps({ ...pool, state: 'CLOSED' }, pool.lines![0]!)).toEqual({ revise: false, release: false, ask: false });
    expect(linesToDivide(pool)).toEqual([1, 2]);
  });
  it('is borne as its latest apportionment says: shares, a loss, the exception cost by party', () => {
    expect(inForce(pool, 1)?.a.apportionment_no).toBe(2);
    expect(inForce(pool, 2)?.a.apportionment_no).toBe(1);
    expect(inForce(pool, 3)).toBeUndefined();
    const rows = shareRows(1, inForce(pool, 1)!.line, name);
    expect(rows.map((r) => [r.shipment, r.what, r.amount?.minor])).toEqual([['A', o.share, 6_000], ['B', o.loss, 1_000], ['B', `${o.exception} · fin.pool.party=CARRIER`, 3_000]]);
    expect(shareRows(2, { shares: [{ share_no: 1, shipment_id: 'A', not_used: true, in_unit: false }, { share_no: 2, shipment_id: 'B', not_used: true, in_unit: null }] }, name).map((r) => r.what)).toEqual([o.notInUnit, o.leftOut]); // not on the ULD, or left out by finance
    expect(rows.reduce((t, r) => t + (r.amount?.minor ?? 0), 0)).toBe(10_000);
    expect(shareRows(9, { method: 'RETAINED', reason: '集拼取消', amount: money('CNY', 5) }, name).map((r) => [r.what, r.note])).toEqual([[o.retained, '集拼取消']]);
    expect([quantityText(1_300_500, 'GRM'), quantityText(1_800_000, 'CMQ'), quantityText(2_345, 'MWM'), quantityText(25, 'DTE'), quantityText(3, 'SHP'), quantityText(5, 'REV', 'CNY'), quantityText(0, undefined)]).toEqual(['1,300.5 kg', '1.8 m³', '2.345 计费吨', '2.5 TEU', '3 票', o.revenueQuantity(5, 'CNY'), '']);
  });
  it('is divided in one step only where the setting says so', () => {
    expect(oneStepAllowed({ items: [{ key: 'fin.F4', value: 'ONE_STEP_WITHOUT_OPENED_OR_LEFT' }] })).toBe(true);
    expect(oneStepAllowed({ items: [{ key: 'fin.F4', value: 'ALL_PREVIEWED' }] })).toBe(false);
    expect(oneStepAllowed(undefined)).toBe(false);
  });
});

describe('a preview (14, 15)', () => {
  const form: PreviewForm = { lines: [2], method: '', houses: 'SAME', notUsed: [], manual: {}, reason: '' };
  const live = ['A', 'E'];
  const body = (x: Partial<PreviewForm>, oneStep = false) => previewBody(pool, { ...form, ...x }, live, [], {}, digits, oneStep);
  it('names its lines, and the method and the houses only when chosen', () => {
    expect(body({})).toEqual({ line_nos: [2] });
    expect(body({ lines: [] })).toBe(o.chooseLine);
    expect(body({ method: 'VOLUME', houses: 'ALL' })).toEqual({ line_nos: [2], method: 'VOLUME', all_houses: true });
    expect(body({ houses: 'SOME', notUsed: ['E'] })).toEqual({ line_nos: [2], not_used: ['E'] });
    expect(body({ houses: 'SOME' })).toBe(o.chooseHouse);
    expect(body({ houses: 'SOME', notUsed: ['A', 'E'] })).toBe(o.oneHouseLeft);
    expect(body({ houses: 'SOME', notUsed: ['E', 'GONE'] })).toEqual({ line_nos: [2], not_used: ['E'] }); // a house that left meanwhile
    expect(body({ houses: 'SOME', notUsed: ['GONE'] })).toBe(o.chooseHouse);
  });
  it('by hand: one line, every house that takes part, a reason; retained: a reason and no house', () => {
    expect(body({ method: 'MANUAL', manual: { A: '30', E: '20' }, reason: '客户谈好的' })).toEqual({ line_nos: [2], method: 'MANUAL', manual: [{ shipment_id: 'A', amount: 3_000 }, { shipment_id: 'E', amount: 2_000 }], reason: '客户谈好的' });
    expect(body({ method: 'MANUAL', lines: [1, 2] })).toBe(o.manualOneLine);
    expect(body({ method: 'MANUAL', manual: { A: '30' }, reason: 'x' })).toBe(zhCN.finance.titled('E', o.zeroToo));
    expect(typeof body({ method: 'MANUAL', manual: { A: '30', E: '0' } })).toBe('string'); // no reason
    expect(body({ method: 'RETAINED', houses: 'SOME', notUsed: ['E'], reason: '集拼取消了' })).toEqual({ line_nos: [2], method: 'RETAINED', reason: '集拼取消了' });
    expect(manualBody(['A'], { A: '1.5' }, 'JPY', digits)).toBe(zhCN.finance.titled('A', zhCN.finance.amountWrong('JPY', 0)));
  });
  it('states who bears the part of a house that left; one in force is corrected with a reason', () => {
    const rows = attributionRows(pool, [1, 2]);
    expect(rows.map((r) => [r.key, !!r.pending, !!r.now])).toEqual([['1|B', false, true], ['1|D', true, false]]);
    const d = { ...emptyAttribution, loss: '10', exception: '5', party: 'WAREHOUSE', voucher: 'V2' };
    expect(attributionsBody(pool, rows, { '1|D': d }, digits)).toEqual([{ line_no: 1, shipment_id: 'D', loss: 1_000, exception: 500, party: 'WAREHOUSE', voucher: 'V2' }]);
    const at = o.houseOnLine('D', 1);
    expect(attributionsBody(pool, rows, {}, digits)).toBe(zhCN.finance.titled(`${at} ${o.loss}`, o.zeroToo));
    expect(attributionsBody(pool, rows, { '1|D': { ...d, party: '' } }, digits)).toBe(zhCN.finance.titled(at, zhCN.command.required(o.party)));
    expect(attributionsBody(pool, rows, { '1|D': { ...d, voucher: '' } }, digits)).toBe(zhCN.finance.titled(at, zhCN.command.required(o.voucher)));
    expect(attributionsBody(pool, rows, { '1|D': { ...emptyAttribution, loss: '0', exception: '0' } }, digits)).toEqual([{ line_no: 1, shipment_id: 'D', loss: 0, exception: 0 }]); // all of it to the cargo that remains
    const b = { ...d, on: true, loss: '0', exception: '40', voucher: 'V3' };
    expect(attributionsBody(pool, rows, { '1|D': d, '1|B': b }, digits)).toBe(zhCN.finance.titled(o.houseOnLine('B', 1), o.correctionReason));
    expect(attributionsBody(pool, rows, { '1|D': d, '1|B': { ...b, reason: '查明是仓库' } }, digits)).toHaveLength(2);
  });
  it('never gives out more than a line costs, those in force counted', () => {
    const rows = attributionRows(pool, [1]);
    const d = (loss: string) => ({ '1|D': { ...emptyAttribution, loss, exception: '0', voucher: 'V2' } });
    expect(attributionsBody(pool, rows, d('60'), digits)).toHaveLength(1); // 60 of 100, 40 in force
    expect(attributionsBody(pool, rows, d('60.01'), digits)).toBe(o.beyondCost(1));
    expect(attributionsBody(pool, rows, d('100.01'), digits)).toBe(zhCN.finance.titled(o.houseOnLine('D', 1), o.beyondCost(1)));
  });
  it('in one step states no attribution', () => {
    expect(previewBody(pool, { ...form, lines: [1] }, live, attributionRows(pool, [1]), {}, digits, true)).toEqual({ line_nos: [1] });
  });
});

describe('a consolidation’s profit (17)', () => {
  const whole = { pooled: money('CNY', 100), apportioned: money('CNY', 40), retained: money('CNY', 5), losses: money('CNY', 10), exceptions: money('CNY', 15), to_allocated: money('CNY', 3), former_shares_pending: money('CNY', 7), unapportioned: money('CNY', 20) };
  it('comes to the whole, or says by how much it does not', () => {
    expect(unexplained(whole)).toBe(0);
    expect(unexplained({ ...whole, losses: money('CNY', 9) })).toBe(1);
  });
});

describe('the commands’ revisions', () => {
  it('an invoice’s and a pool’s commands carry If-Match; recording one, opening one and asking for a review do not', () => {
    for (const path of ['creditor-invoices/I/match', 'creditor-invoices/I/approve-variance', 'creditor-invoices/I/dispute', 'creditor-invoices/I/resolve-dispute', 'creditor-invoices/I/cancel', 'pools/P/costs', 'pools/P/costs/1/revise', 'pools/P/costs/1/release-accrual',
      'pools/P/costs/1/release-requests', 'pools/P/release-requests/1/confirm', 'pools/P/rate', 'pools/P/previews', 'pools/P/previews/1/submit', 'pools/P/apportion-in-one-step', 'pools/P/close', 'pools/P/reopen'])
      expect(commandSpec('POST', `/v1/fin/${path}`)?.ifMatch, path).toBe(true);
    for (const path of ['creditor-invoices', 'pools', 'cost-review-requests', 'cost-review-requests/R/resolution']) expect(commandSpec('POST', `/v1/fin/${path}`)?.ifMatch, path).toBe(false);
  });
});

describe('what shows by permission and by person (10, 14, 18, 19)', () => {
  let asked: string[];
  let permissions: string[];
  let answers: Record<string, unknown>;
  let sent: Record<string, unknown>[];
  let revision: number;
  let refused: boolean; // the next command finds the record changed meanwhile
  let client: QueryClient;
  beforeEach(() => {
    asked = [];
    permissions = ['fin:Read', 'fin:ReadProfit', 'fin:*'];
    answers = {};
    sent = [];
    revision = 1;
    refused = false;
    params = { id: 'X' };
    search = {};
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      asked.push(url);
      if (init?.method === 'POST') {
        sent.push(JSON.parse(String(init.body)) as Record<string, unknown>);
        if (refused) return Promise.resolve(new Response(JSON.stringify({ status: 412, code: 'VERSION_CONFLICT' }), { status: 412, headers: { 'Content-Type': 'application/problem+json' } }));
        return Promise.resolve(new Response('{"version":1}', { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      const path = url.split('?')[0]!;
      const body = path.endsWith('/v1/me') ? { actor_id: 'me', permissions, named_actions: ['fin:ApproveOwnCostVariance'] } : (Object.entries(answers).find(([k]) => path.endsWith(k))?.[1] ?? (path.includes('currencies') ? { items: [{ code: 'CNY', minor_digits: 2 }] } : { items: [] }));
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json', ETag: `"${revision}"` } }));
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = (ui: ReactNode) => render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);

  it('without fin:ReadProfit no page asks FIN for a cost, and each says why', async () => {
    permissions = ['fin:Read'];
    for (const Page of [PayablesPage, CreditorInvoicePage, PoolPage, ProfitPage]) {
      show(<Page />);
      await screen.findByText(zhCN.finance.noCostRight);
      cleanup();
    }
    expect(asked.filter((u) => u.includes('/v1/fin/'))).toEqual([]);
  });
  const submit = (label: string = zhCN.command.submit) => fireEvent.click(screen.getAllByRole('button', { name: label }).at(-1)!);
  /** Somebody else changed the record: the command is refused, and the record read again as next says. */
  const meanwhile = async (next: Record<string, unknown>, label?: string) => {
    refused = true;
    submit(label);
    await screen.findByRole('button', { name: zhCN.command.reload });
    refused = false;
    revision++;
    answers = { ...answers, ...next };
    fireEvent.click(screen.getByRole('button', { name: zhCN.command.reload }));
    await screen.findByText(zhCN.command.reloaded);
  };
  it('an accrual somebody else matched meanwhile is no longer counted in the line being matched', async () => {
    const accrual = (no: number) => ({ target: { kind: 'POOL_COST', id: 'P1', line_no: no }, reference: 'C-1', charge_code: 'THC', amount: money('CNY', 10_000), open: money('CNY', 10_000) });
    answers = { '/creditor-invoices/X': { invoice_id: 'X', supplier_invoice_no: 'MU-1', legal_entity_id: 'LE', creditor_party_id: 'C', state: 'RECORDED', currency: 'CNY', total: money('CNY', 10_000), lines: [{ charge_code: 'THC', amount: 10_000 }], matches: [] }, '/creditors/C/accruals': { items: [accrual(1), accrual(2)] } };
    show(<CreditorInvoicePage />);
    fireEvent.click(await screen.findByRole('button', { name: i.actions.match }));
    const box = (no: number) => screen.findByRole('checkbox', { name: new RegExp(`P1 ${p.lineNo(no)}`) });
    fireEvent.click(await box(1));
    await screen.findByText(i.even);
    await meanwhile({ '/creditors/C/accruals': { items: [accrual(2)] } });
    await waitFor(() => expect(screen.queryByText(i.even)).toBeNull()); // nothing chosen is left
    submit();
    await screen.findByText(i.lineUnmatched(1));
    fireEvent.click(await box(2));
    await screen.findByText(i.even);
    submit();
    await waitFor(() => expect(sent).toHaveLength(2)); // the refused one and this one
    expect(sent[1]).toMatchObject({ matches: [{ line_no: 1, target: { id: 'P1', line_no: 2 }, amount: 10_000, final: true }] });
  });
  it('a house that left while its pool’s preview was open must be stated before the preview is made', async () => {
    const whole = { ...pool, attributions: [], lines: [cost(1, 10_000)], apportionments: [pool.apportionments![0]!] };
    answers = { '/pools/X': whole, '/consolidations/C': { members: [{ shipment_id: 'A' }, { shipment_id: 'D' }] } };
    show(<PoolPage />);
    fireEvent.click(await screen.findByRole('button', { name: o.actions.preview }));
    await screen.findByRole('checkbox', { checked: true });
    await waitFor(() => expect(asked.some((u) => u.endsWith('/consolidations/C'))).toBe(true));
    await screen.findAllByText(o.previewNote);
    await meanwhile({ '/pools/X': { ...whole, attributions: pool.attributions }, '/consolidations/C': { members: [{ shipment_id: 'A' }] } }, o.actions.preview);
    await screen.findByRole('group', { name: o.houseOnLine('D', 1) });
    submit(o.actions.preview);
    await waitFor(() => expect(screen.getAllByRole('alert').at(-1)!.textContent).toContain(o.zeroToo));
    expect(sent).toHaveLength(1); // the refused one alone
    for (const label of [o.loss, o.exception]) fireEvent.change(screen.getByLabelText(label, { exact: false, selector: 'input' }), { target: { value: '0' } });
    submit(o.actions.preview);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual(expect.objectContaining({ line_nos: [1], attributions: [{ line_no: 1, shipment_id: 'D', loss: 0, exception: 0 }] }));
  });
  const waiting = { invoice_id: 'X', supplier_invoice_no: 'MU-1', creditor_party_id: 'C', state: 'MATCHED', currency: 'CNY', total: money('CNY', 100), awaiting_approval: true, approval_required: true, matched_by: 'me', lines: [], matches: [] };
  it('who matched an invoice does not approve its variance, unless named for it', async () => {
    answers = { '/creditor-invoices/X': waiting };
    show(<CreditorInvoicePage />);
    await screen.findByText(i.awaitingOther('me'));
    expect(screen.queryByRole('button', { name: i.actions.approve })).toBeNull();
    expect(screen.queryByRole('button', { name: i.actions.cancel })).toBeNull(); // disputed first
    cleanup(); client.clear();
    permissions = [...permissions, 'fin:ApproveOwnCostVariance']; // fin:* does not grant it
    show(<CreditorInvoicePage />);
    fireEvent.click(await screen.findByRole('button', { name: i.actions.approve }));
    await screen.findByText(i.approveOwnNote);
    cleanup(); client.clear();
    permissions = ['fin:Read', 'fin:ReadProfit', 'fin:*'];
    answers = { '/creditor-invoices/X': { ...waiting, matched_by: 'other' } };
    show(<CreditorInvoicePage />);
    expect(await screen.findByRole('button', { name: i.actions.approve })).toBeTruthy();
  });
  it('a pool lists what FIN says is left, with whom; its asker does not confirm a release', async () => {
    answers = { '/pools/X': { ...pool, release_requests: [{ request_no: 1, line_no: 2, requested_by: 'me', reason: '货拉走了' }] }, '/pools/X/pending': { items: [{ kind: 'LINE_NOT_APPORTIONED', line_no: 1, actor: 'FINANCE', message: 'preview the line again' }] } };
    show(<PoolPage />);
    await screen.findByText(o.next.LINE_NOT_APPORTIONED);
    expect(screen.queryByRole('button', { name: o.actions.confirmRelease })).toBeNull();
    expect(screen.getByText(o.otherConfirms)).toBeTruthy();
    expect(screen.queryByRole('button', { name: o.actions.oneStep })).toBeNull(); // F4 is not set
    cleanup(); client.clear();
    answers = { ...answers, '/pools/X': { ...pool, release_requests: [{ request_no: 1, line_no: 2, requested_by: 'other', reason: '货拉走了' }, { request_no: 2, line_no: 2, requested_by: 'me', confirmed_by: 'other', reason: 'x' }] }, '/settings': { items: [{ key: 'fin.F4', value: 'ONE_STEP_WITHOUT_OPENED_OR_LEFT' }] } };
    show(<PoolPage />);
    await waitFor(() => expect(screen.getAllByRole('button', { name: o.actions.confirmRelease })).toHaveLength(1));
    await screen.findByRole('button', { name: o.actions.oneStep });
  });
  it('a preview may be submitted while its facts stand, not once they changed', async () => {
    params = { id: 'X' };
    search = { tab: 'shares', preview: 1 };
    const effect = { preview_no: 1, current: true, lines: [{ line_no: 1, conserved: true }], houses: [], house_totals: [] };
    answers = { '/pools/X': { ...pool, previews: [{ preview_no: 1, lines: [] }] }, '/previews/1/effect': effect };
    show(<PoolPage />);
    await screen.findByText(o.stillGood);
    expect(screen.getByRole('button', { name: o.actions.submit })).toBeTruthy();
    cleanup(); client.clear();
    answers = { ...answers, '/previews/1/effect': { ...effect, current: false, changes: ['cost line 1 is at version 2'], lines: [{ line_no: 1, conserved: false }] } };
    show(<PoolPage />);
    await screen.findByText(o.stale);
    expect(screen.queryByRole('button', { name: o.actions.submit })).toBeNull();
    expect(screen.getByRole('alert').textContent).toBe(o.notConserved('1'));
  });
  it('a consolidation’s costs that do not come to the whole are marked', async () => {
    answers = { '/consolidations/C/profit': { pool_id: 'P', state: 'OPEN', pooled: money('CNY', 100), apportioned: money('CNY', 90) } };
    show(<ConsolProfitPanel consolidation="C" />);
    expect((await screen.findByRole('alert')).textContent).toContain(zhCN.finance.consolProfit.notWhole);
  });
  it('who asked for a review does not answer it', async () => {
    const review = (request_id: string, requested_by: string) => ({ request_id, requested_by, job_id: 'J', shipment_id: 'S', state: 'OPEN', reason: '贵了', profit: money('CNY', -1), resolution: null });
    answers = { '/cost-review-requests': { requests: [review('R1', 'me'), review('R2', 'other')], next_after: '' } };
    show(<ProfitPage />);
    await waitFor(() => expect(screen.getAllByRole('button', { name: zhCN.finance.profitDesk.answer })).toHaveLength(1));
    expect(screen.getByText(zhCN.finance.profitDesk.otherAnswers)).toBeTruthy();
    expect(screen.getByText(zhCN.finance.profitDesk.chooseEntity)).toBeTruthy(); // no legal entity chosen: no profits asked for
    expect(asked.some((u) => u.includes('/job-profits'))).toBe(false);
  });
});
