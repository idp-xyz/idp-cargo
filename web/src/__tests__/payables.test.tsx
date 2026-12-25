import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { commandSpec, configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { PayablesPage, invoiceBody, linesTotal, payablesCSVCells, payablesCSVHeader, payablesParams, type InvoiceForm, type OpenAccrual } from '../pages/finance/payables';
import { CreditorInvoicePage, accrualKey, cancelBody, correctionKinds, invoiceSteps, leftOfLine, matchBody, matchable, type MatchForm } from '../pages/finance/creditor-invoice';
import { poolsCSVCells, poolsCSVHeader, poolsParams } from '../pages/finance/pools';
import { attributionRows, attributionsBody, effectSays, emptyAttribution, formOf, housesInScope, inForce, lineMethods, manualBody, previewBody, previewMethods, scopeBody, scopeFixed, scopeOf, scopeOptions, scopeText, statingRules, takingPart, type Pool, type PreviewForm } from '../pages/finance/pool-commands';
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
  line_houses: [{ line_no: 1, in_scope: ['A', 'C', 'E'], left_out: ['C'] }, { line_no: 2, in_scope: ['A', 'E'] }, { line_no: 3, in_scope: ['A', 'C', 'E'] }],
};
/** FIN's defaults (F3: every statement has a voucher; F8: an unstated part is refused), and the other values of both. */
const byDefault = statingRules(undefined);
const loose = statingRules({ items: [{ key: 'fin.F3', value: 'ONLY_WHEN_AMOUNT_MOVES' }, { key: 'fin.F8', value: 'DEFAULT_TO_REMAINING' }] });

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
    const sea: Pool = { ...pool, mode: 'SEA_LCL' };
    expect(previewMethods(sea, [1], all).map((x) => x.value)).toEqual(['CHARGEABLE', 'TEU', 'CONTAINER_COUNT', 'MANUAL', 'RETAINED']);
    for (const [of, lines] of [[sea, [1, 2]], [pool, [1]]] as const) expect(previewMethods(of, lines, all).map((x) => x.value)).toEqual(['CHARGEABLE', 'MANUAL', 'RETAINED']); // a container's line among them, or by air
    // an air line apportioned once, and one divided by containers, keep their scope
    expect([scopeFixed(pool, pool.lines![1]!), scopeFixed(pool, pool.lines![2]!), scopeFixed(sea, pool.lines![1]!), scopeFixed(sea, { ...pool.lines![0]!, method: 'TEU' })]).toEqual([o.scopeKept, '', '', o.scopeByContainer]);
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
    // what is kept on the consolidation is the cost less what the houses that left bear or cost it, in both currencies
    const kept = shareRows(9, { method: 'RETAINED', amount: money('USD', 10_000), local: money('CNY', 70_000), attributions: [{ shipment_id: 'B', loss: money('USD', 1_000), loss_local: money('CNY', 7_000), exception: money('USD', 3_000), exception_local: money('CNY', 21_000), party: 'CARRIER' }] }, name);
    expect(kept.map((r) => [r.amount?.minor, r.local?.minor])).toEqual([[1_000, 7_000], [3_000, 21_000], [6_000, 42_000]]);
    expect([quantityText(1_300_500, 'GRM'), quantityText(1_800_000, 'CMQ'), quantityText(2_345, 'MWM'), quantityText(25, 'DTE'), quantityText(3, 'SHP'), quantityText(1_234_500, 'REV', 'CNY', digits), quantityText(1_500, 'REV', 'JPY', digits), quantityText(0, undefined)]).toEqual(['1,300.5 kg', '1.8 m³', '2.345 计费吨', '2.5 TEU', '3 票', '收入 12,345.00 CNY', '收入 1,500 JPY', '']);
  });
  it('is divided in one step only where the setting says so', () => {
    expect(oneStepAllowed({ items: [{ key: 'fin.F4', value: 'ONE_STEP_WITHOUT_OPENED_OR_LEFT' }] })).toBe(true);
    expect(oneStepAllowed({ items: [{ key: 'fin.F4', value: 'ALL_PREVIEWED' }] })).toBe(false);
    expect(oneStepAllowed(undefined)).toBe(false);
  });
});

describe('a preview (14, 15)', () => {
  const form: PreviewForm = { lines: [2], method: '', houses: 'SAME', notUsed: [], manual: {}, reason: '' };
  const body = (x: Partial<PreviewForm>, oneStep = false) => previewBody(pool, { ...form, ...x }, [], {}, digits, byDefault, oneStep);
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
  it('divides over the houses FIN says are in a line’s scope, less those left out now or the last time', () => {
    expect(housesInScope(pool, [1, 2])).toEqual(['A', 'C', 'E']);
    const taking = (no: number, houses: PreviewForm['houses'], notUsed: string[] = []) => takingPart(pool, no, { houses, notUsed });
    expect([taking(1, 'SAME'), taking(1, 'ALL'), taking(1, 'SOME', ['A'])]).toEqual([['A', 'E'], ['A', 'C', 'E'], ['C', 'E']]);
    expect([taking(2, 'SAME'), taking(2, 'ALL')]).toEqual([['A', 'E'], ['A', 'E']]); // C is not on the ULD
    // by hand, exactly these: for the ULD's line not C, for the whole line not the house the last apportionment left out
    const hand = (x: Partial<PreviewForm>) => body({ method: 'MANUAL', reason: '客户谈好的', manual: { A: '60', C: '1', E: '40' }, ...x });
    const names = (b: Record<string, unknown> | string) => (typeof b === 'string' ? b : (b.manual as { shipment_id: string }[]).map((m) => m.shipment_id));
    expect([names(hand({ lines: [2] })), names(hand({ lines: [1] })), names(hand({ lines: [1], houses: 'ALL' })), names(hand({ lines: [1], houses: 'SOME', notUsed: ['E'] }))]).toEqual([['A', 'E'], ['A', 'E'], ['A', 'C', 'E'], ['A', 'C']]);
    // nobody left of those who took part the last time; each line named divides over somebody
    const gone: Pool = { ...pool, line_houses: [{ line_no: 1, in_scope: ['C'], left_out: ['C'] }, { line_no: 2, in_scope: ['A', 'E'] }] };
    const of = (x: Partial<PreviewForm>) => previewBody(gone, { ...form, lines: [1, 2], ...x }, [], {}, digits, byDefault);
    expect([of({}), of({ houses: 'SOME', notUsed: ['C'] })]).toEqual([o.sameHousesGone, o.oneHouseLeft]);
    expect(of({ houses: 'ALL' })).toEqual({ line_nos: [1, 2], all_houses: true });
    expect(of({ method: 'RETAINED', reason: '集拼取消了' })).toEqual({ line_nos: [1, 2], method: 'RETAINED', reason: '集拼取消了' });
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
    const said = (forms: Parameters<typeof attributionsBody>[2], rules = byDefault) => attributionsBody(pool, rows, forms, digits, rules);
    expect(said({ '1|D': d })).toEqual([{ line_no: 1, shipment_id: 'D', loss: 1_000, exception: 500, party: 'WAREHOUSE', voucher: 'V2' }]);
    const at = o.houseOnLine('D', 1);
    expect(said({})).toBe(zhCN.finance.titled(`${at} ${o.loss}`, o.zeroToo));
    expect(said({ '1|D': { ...d, party: '' } })).toBe(zhCN.finance.titled(at, zhCN.command.required(o.party)));
    for (const rules of [byDefault, loose]) expect(said({ '1|D': { ...d, voucher: '' } }, rules)).toBe(zhCN.finance.titled(at, zhCN.command.required(o.voucher)));
    // all of it to the cargo that remains: a voucher too under FIN's default (F3), none when only an amount that moves needs one
    const nothing = { '1|D': { ...emptyAttribution, loss: '0', exception: '0' } };
    expect(said(nothing)).toBe(zhCN.finance.titled(at, zhCN.command.required(o.voucher)));
    expect(said({ '1|D': { ...nothing['1|D'], voucher: 'V2' } })).toEqual([{ line_no: 1, shipment_id: 'D', loss: 0, exception: 0, voucher: 'V2' }]);
    expect(said(nothing, loose)).toEqual([{ line_no: 1, shipment_id: 'D', loss: 0, exception: 0 }]);
    expect(said({}, loose)).toEqual([]); // F8: nobody states it, it goes to the cargo that remains
    const b = { ...d, on: true, loss: '0', exception: '40', voucher: 'V3' };
    expect(said({ '1|D': d, '1|B': b })).toBe(zhCN.finance.titled(o.houseOnLine('B', 1), o.correctionReason));
    expect(said({ '1|D': d, '1|B': { ...b, reason: '查明是仓库' } })).toHaveLength(2);
    // stated again as it is (F9: the cost changed): a confirmation, with no reason
    const again = { ...emptyAttribution, on: true, ...formOf(rows[0]!.now, digits) };
    expect(again).toMatchObject({ loss: '10.00', exception: '30.00', party: 'CARRIER', voucher: 'V1' });
    expect(said({ '1|D': d, '1|B': again })).toEqual([{ line_no: 1, shipment_id: 'B', loss: 1_000, exception: 3_000, party: 'CARRIER', voucher: 'V1' }, expect.objectContaining({ shipment_id: 'D' })]);
  });
  it('a further part taken back is stated with all before it: only more is no correction', () => {
    const more: Pool = { ...pool, attributions: [{ line_no: 1, former_shares: [{ shipment_id: 'B', amount: money('CNY', 500), end: 'TAKEN_BACK' }] }] };
    const rows = attributionRows(more, [1]);
    expect(rows.map((r) => [r.key, !!r.pending, !!r.now])).toEqual([['1|B', true, true]]);
    const said = (x: object, rules = byDefault) => attributionsBody(more, rows, { '1|B': { ...emptyAttribution, loss: '15', exception: '30', party: 'CARRIER', voucher: 'V4', ...x } }, digits, rules);
    expect(said({})).toEqual([{ line_no: 1, shipment_id: 'B', loss: 1_500, exception: 3_000, party: 'CARRIER', voucher: 'V4' }]);
    for (const x of [{ loss: '5' }, { party: 'WAREHOUSE' }]) expect(said(x)).toBe(zhCN.finance.titled(o.houseOnLine('B', 1), o.correctionReason));
    // the rest of a house that left altogether since is no further part taken back: FIN takes more as a correction (N1)
    const gone: Pool = { ...pool, attributions: [{ line_no: 1, former_shares: [{ shipment_id: 'B', amount: money('CNY', 500), end: 'DETACHED' }] }] };
    const after = (x: object) => attributionsBody(gone, attributionRows(gone, [1]), { '1|B': { ...emptyAttribution, loss: '15', exception: '30', party: 'CARRIER', voucher: 'V4', ...x } }, digits, byDefault);
    expect(after({})).toBe(zhCN.finance.titled(o.houseOnLine('B', 1), o.correctionReason));
    expect(after({ reason: '整票退关' })).toEqual([{ line_no: 1, shipment_id: 'B', loss: 1_500, exception: 3_000, party: 'CARRIER', voucher: 'V4', reason: '整票退关' }]);
    expect(after({ loss: '10', voucher: 'V1' })).toHaveLength(1); // as it is in force: FIN carries it
    // amounts are in force: only a person adds to them, whatever F8 says
    expect(attributionsBody(more, rows, {}, digits, loose)).toBe(zhCN.finance.titled(`${o.houseOnLine('B', 1)} ${o.loss}`, o.zeroToo));
  });
  it('names who was on a ULD emptied before its line was divided, and who only left it', () => {
    const emptied: Pool = { ...pool, attributions: [], line_houses: [{ line_no: 2, in_scope: [], taken_back: [{ shipment_id: 'G', amount: money('CNY', 5_000), end: 'TAKEN_BACK' }], moved: [{ shipment_id: 'M', amount: money('CNY', 700), end: '' }] }] };
    const rows = attributionRows(emptied, [2]);
    expect(rows.map((r) => [r.key, !!r.pending, !!r.reference, !!r.moved])).toEqual([['2|G', true, true, false], ['2|M', false, false, true]]);
    const x = { ...emptyAttribution, loss: '7', exception: '0', voucher: 'V5' };
    const said = (forms: Parameters<typeof attributionsBody>[2]) => attributionsBody(emptied, rows, forms, digits, byDefault);
    expect(said({})).toBe(zhCN.finance.titled(`${o.houseOnLine('G', 2)} ${o.loss}`, o.zeroToo));
    expect(said({ '2|G': x })).toHaveLength(1); // M's part goes with the cargo that stayed
    expect(said({ '2|G': x, '2|M': { ...x, on: true } })).toEqual(['G', 'M'].map((shipment_id) => ({ line_no: 2, shipment_id, loss: 700, exception: 0, voucher: 'V5' })));
  });
  it('states no more on a line than it costs; what is in force is FIN’s to count', () => {
    const rows = attributionRows(pool, [1]);
    const d = (loss: string) => attributionsBody(pool, rows, { '1|D': { ...emptyAttribution, loss, exception: '0', voucher: 'V2' } }, digits, byDefault);
    expect([d('60.01'), d('100')].map((x) => x.length)).toEqual([1, 1]); // 40 in force, which FIN carries by its rules once the cost changed
    expect(d('100.01')).toBe(zhCN.finance.titled(o.houseOnLine('D', 1), o.beyondCost(1)));
  });
  it('is submitted while it stands and divides every line whole', () => {
    const e = { current: true, lines: [{ line_no: 1, conserved: true }] };
    expect(effectSays(e)).toEqual({ may: true, text: o.stillGood });
    for (const [x, text] of [[{ current: false }, o.stale], [{ in_work: true }, o.effectInWork], [{ pool_closed: true }, o.poolClosed], [{ submitted_as: 2 }, o.wasSubmitted(2)], [{ lines: [{ line_no: 1, conserved: false }] }, o.notConserved('1')]] as const)
      expect(effectSays({ ...e, ...x } as Parameters<typeof effectSays>[0])).toEqual({ may: false, text });
  });
  it('in one step states no attribution', () => {
    expect(previewBody(pool, { ...form, lines: [1] }, attributionRows(pool, [1]), {}, digits, byDefault, true)).toEqual({ line_nos: [1] });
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
  let refused: string; // FIN's code refusing the next command, whose record did not change itself
  let client: QueryClient;
  beforeEach(() => {
    asked = [];
    permissions = ['fin:Read', 'fin:ReadProfit', 'fin:*'];
    answers = {};
    sent = [];
    revision = 1;
    refused = '';
    params = { id: 'X' };
    search = {};
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      asked.push(url);
      if (init?.method === 'POST') {
        sent.push(JSON.parse(String(init.body)) as Record<string, unknown>);
        if (refused) return Promise.resolve(new Response(JSON.stringify({ status: 422, code: refused }), { status: 422, headers: { 'Content-Type': 'application/problem+json' } }));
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
  /** Something the form rests on changed while the record's own revision stayed: FIN refuses with its code, the reason
   * shows, and everything is read again as next says. */
  const meanwhile = async (code: keyof typeof zhCN.errors, next: Record<string, unknown>, label?: string) => {
    refused = code;
    submit(label);
    const again = await screen.findByRole('button', { name: zhCN.command.reload });
    expect(screen.getAllByRole('alert').some((a) => a.textContent?.includes(zhCN.errors[code]))).toBe(true);
    refused = '';
    answers = { ...answers, ...next };
    fireEvent.click(again);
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
    await meanwhile('FIN_ACCRUAL_CLOSED', { '/creditors/C/accruals': { items: [accrual(2)] } });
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
    const whole = { ...pool, attributions: [], lines: [cost(1, 10_000)], apportionments: [pool.apportionments![0]!], line_houses: [{ line_no: 1, in_scope: ['A', 'D'] }] };
    answers = { '/pools/X': whole };
    show(<PoolPage />);
    fireEvent.click(await screen.findByRole('button', { name: o.actions.preview }));
    await screen.findByRole('checkbox', { checked: true });
    await waitFor(() => expect(asked.some((u) => u.includes('/v1/fin/settings'))).toBe(true)); // F3 and F8 say what a statement needs
    await screen.findAllByText(o.previewNote);
    await meanwhile('FIN_ATTRIBUTION_MISSING', { '/pools/X': { ...whole, attributions: pool.attributions, line_houses: [{ line_no: 1, in_scope: ['A'] }] } }, o.actions.preview);
    await screen.findByRole('group', { name: o.houseOnLine('D', 1) });
    submit(o.actions.preview);
    await waitFor(() => expect(screen.getAllByRole('alert').at(-1)!.textContent).toContain(o.zeroToo));
    expect(sent).toHaveLength(1); // the refused one alone
    for (const label of [o.loss, o.exception]) fireEvent.change(screen.getByLabelText(label, { exact: false, selector: 'input' }), { target: { value: '0' } });
    fireEvent.change(screen.getByLabelText(o.voucher, { exact: false, selector: 'input' }), { target: { value: 'V9' } }); // FIN's default asks one of every statement
    submit(o.actions.preview);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual(expect.objectContaining({ line_nos: [1], attributions: [{ line_no: 1, shipment_id: 'D', loss: 0, exception: 0, voucher: 'V9' }] }));
  });
  it('a house ticked out of a preview that left meanwhile is gone from the choice once read again', async () => {
    const three = { ...pool, attributions: [], lines: [cost(1, 10_000)], apportionments: [], line_houses: [{ line_no: 1, in_scope: ['A', 'B', 'D'] }] };
    answers = { '/pools/X': three };
    show(<PoolPage />);
    fireEvent.click(await screen.findByRole('button', { name: o.actions.preview }));
    fireEvent.change(await screen.findByLabelText(o.houses, { exact: false, selector: 'select' }), { target: { value: 'SOME' } });
    for (const h of ['B', 'D']) fireEvent.click(await screen.findByRole('checkbox', { name: h }));
    await meanwhile('FIN_NOT_USED_HOUSES', { '/pools/X': { ...three, line_houses: [{ line_no: 1, in_scope: ['A', 'B'] }] } }, o.actions.preview);
    await waitFor(() => expect(screen.queryByRole('checkbox', { name: 'D' })).toBeNull());
    submit(o.actions.preview);
    await waitFor(() => expect(sent.map((x) => x.not_used)).toEqual([['B', 'D'], ['B']]));
  });
  it('a preview whose facts changed while it was being submitted says so, and is not sent again', async () => {
    search = { tab: 'shares', preview: 1 };
    const effect = { preview_no: 1, current: true, lines: [{ line_no: 1, conserved: true }], houses: [], house_totals: [] };
    answers = { '/pools/X': { ...pool, previews: [{ preview_no: 1, lines: [] }] }, '/previews/1/effect': effect };
    show(<PoolPage />);
    fireEvent.click(await screen.findByRole('button', { name: o.actions.submit }));
    await screen.findByText(o.submitWho);
    await meanwhile('FIN_PREVIEW_STALE', { '/previews/1/effect': { ...effect, current: false } }, o.actions.submit);
    await waitFor(() => expect(screen.getAllByText(o.stale)).toHaveLength(2)); // the dialog, and the panel behind it
    expect(screen.queryByText(o.stillGood)).toBeNull();
    submit(o.actions.submit);
    await waitFor(() => expect(screen.getAllByText(o.stale)).toHaveLength(3));
    expect(sent).toHaveLength(1);
  });
  it('a review is asked for on the figures read last, and not on a job that no longer loses', async () => {
    const r = zhCN.finance.profitDesk;
    const job = (profit: number, profit_version: string) => ({ rows: [{ job_id: 'J1', shipment_id: 'S1', customer_party_id: 'C', state: 'OPEN', currency: 'CNY', revenue: money('CNY', 0), cost: money('CNY', -profit), profit: money('CNY', profit), profit_version }], next_after: '' });
    search = { entity: 'LE' };
    answers = { '/job-profits': job(-500, 'v1') };
    show(<ProfitPage />);
    fireEvent.click(await screen.findByRole('button', { name: r.ask }));
    fireEvent.change(screen.getByLabelText(zhCN.reason.label, { exact: false, selector: 'textarea, input' }), { target: { value: '运费录重了' } });
    await meanwhile('FIN_REVIEW_STALE', { '/job-profits': job(-900, 'v2') });
    submit();
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent.map((x) => x.profit_version)).toEqual(['v1', 'v2']);
    cleanup(); client.clear(); sent = [];
    // one without a loss by then FIN refuses as such; one that lost its loss only by the time it is read says so itself
    answers = { '/job-profits': job(-500, 'v1') };
    show(<ProfitPage />);
    fireEvent.click(await screen.findByRole('button', { name: r.ask }));
    fireEvent.change(screen.getByLabelText(zhCN.reason.label, { exact: false, selector: 'textarea, input' }), { target: { value: '运费录重了' } });
    refused = 'FIN_REVIEW_NOT_A_LOSS';
    submit();
    await waitFor(() => expect(screen.getAllByRole('alert').some((a) => a.textContent?.includes(zhCN.errors.FIN_REVIEW_NOT_A_LOSS))).toBe(true));
    expect(screen.queryByRole('button', { name: zhCN.command.reload })).toBeNull();
    cleanup(); client.clear(); sent = []; refused = '';
    answers = { '/job-profits': job(-500, 'v1') };
    show(<ProfitPage />);
    fireEvent.click(await screen.findByRole('button', { name: r.ask }));
    fireEvent.change(screen.getByLabelText(zhCN.reason.label, { exact: false, selector: 'textarea, input' }), { target: { value: '运费录重了' } });
    await meanwhile('FIN_REVIEW_STALE', { '/job-profits': job(100, 'v3') });
    submit();
    await waitFor(() => expect(screen.getAllByText(r.noLongerLoss).length).toBeGreaterThan(0));
    expect(sent).toHaveLength(1);
  });
  it('a list that could not be read again keeps the dialog over it, with what was typed, and the reviews', async () => {
    const r = zhCN.finance.profitDesk;
    const job = (profit_version: string) => ({ rows: [{ job_id: 'J1', shipment_id: 'S1', customer_party_id: 'C', state: 'OPEN', currency: 'CNY', revenue: money('CNY', 0), cost: money('CNY', 500), profit: money('CNY', -500), profit_version }], next_after: '' });
    let down = false;
    const stubbed = globalThis.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => (down && url.includes('/job-profits')
      ? Promise.resolve(new Response(JSON.stringify({ status: 500, code: 'INTERNAL' }), { status: 500, headers: { 'Content-Type': 'application/problem+json' } })) : stubbed(url, init)));
    search = { entity: 'LE' };
    answers = { '/job-profits': job('v1') };
    show(<ProfitPage />);
    fireEvent.click(await screen.findByRole('button', { name: r.ask }));
    const reason = () => screen.getByLabelText<HTMLInputElement>(zhCN.reason.label, { exact: false, selector: 'textarea, input' });
    fireEvent.change(reason(), { target: { value: '运费录重了' } });
    refused = 'FIN_REVIEW_STALE';
    submit();
    const again = await screen.findByRole('button', { name: zhCN.command.reload });
    refused = ''; down = true;
    fireEvent.click(again);
    await screen.findByText(zhCN.command.reloadFailed);
    expect(reason().value).toBe('运费录重了');
    expect(screen.getAllByText(r.reviews).length).toBeGreaterThan(0);
    down = false; answers = { '/job-profits': job('v2') };
    fireEvent.click(screen.getByRole('button', { name: zhCN.command.reload }));
    await screen.findByText(zhCN.command.reloaded);
    submit();
    await waitFor(() => expect(sent.map((x) => [x.profit_version, x.reason])).toEqual([['v1', '运费录重了'], ['v2', '运费录重了']]));
  });
  it('a pool somebody else opened meanwhile is shown in place of the dialog to open one', async () => {
    let open = false;
    const stubbed = globalThis.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => (url.includes('/consolidations/C/profit') && !open
      ? Promise.resolve(new Response(JSON.stringify({ status: 404, code: 'NOT_FOUND' }), { status: 404, headers: { 'Content-Type': 'application/problem+json' } })) : stubbed(url, init)));
    show(<ConsolProfitPanel consolidation="C" live />);
    fireEvent.click(await screen.findByRole('button', { name: o.open }));
    refused = 'FIN_POOL_OPENED';
    submit();
    const again = await screen.findByRole('button', { name: zhCN.command.reload });
    open = true;
    answers = { '/consolidations/C/profit': { pool_id: 'POOL-9', state: 'OPEN', pooled: money('CNY', 0) } };
    fireEvent.click(again);
    await screen.findByText('POOL-9');
    expect(screen.queryByRole('dialog')).toBeNull();
  });
  it('an invoice cancelled in its dispute is no longer in dispute; one paid in part says why it is not cancelled', async () => {
    const disputed = { invoice_id: 'X', supplier_invoice_no: 'MU-1', creditor_party_id: 'C', state: 'DISPUTED', currency: 'CNY', total: money('CNY', 100), paid: money('CNY', 40), lines: [], matches: [], disputes: [{ dispute_no: 1, reason: '重复收费', by: 'x', at: '2026-12-20T00:00:00Z' }] };
    answers = { '/creditor-invoices/X': disputed };
    show(<CreditorInvoicePage />);
    await screen.findByText(i.disputedFor('重复收费'));
    expect(screen.getByText(i.stillOpen)).toBeTruthy();
    expect(screen.getByText(i.paidFirst)).toBeTruthy();
    expect(screen.queryByRole('button', { name: i.actions.cancel })).toBeNull();
    cleanup(); client.clear();
    answers = { '/creditor-invoices/X': { ...disputed, paid: money('CNY', 0), state: 'CANCELLED', cancelled_by: 'y', cancelled_at: '2026-12-21T00:00:00Z', cancel_reason: '对方开错了' } };
    show(<CreditorInvoicePage />);
    await screen.findByText(i.endedByCancel);
    for (const text of [i.disputedFor('重复收费'), i.stillOpen, i.paidFirst]) expect(screen.queryByText(text)).toBeNull();
  });
  it('a closed pool with nothing left is not told it may be closed', async () => {
    answers = { '/pools/X': { ...pool, state: 'CLOSED' }, '/pools/X/pending': { items: [] } };
    show(<PoolPage />);
    await screen.findByText(o.nothingPendingClosed);
    expect(screen.queryByText(o.nothingPending)).toBeNull();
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
