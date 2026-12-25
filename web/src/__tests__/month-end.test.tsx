import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { closableSays } from '../i18n/month-end';
import { today } from '../components/Lists';
import { forgetUnresolved } from '../components/CommandDialog';
import { PeriodsPage, firstPeriodProblem, keyMissing, monthAfter, monthEndDay, periodSteps } from '../pages/finance/periods';
import { PostingPage, attentionOf, postingsCSVCells, postingsCSVHeader, postingsParams, sourceOf } from '../pages/finance/postings';
import { FinSettingsPage, basisPoints, numberFrom, rateBody, rateOf, rateState, seriesBody, taxBody, taxNow, templateOf, thresholdBody, type RateForm } from '../pages/finance/fin-settings';
import { changeSteps, conclusionBody, looserEntities, proposalBody, seesImpact, weekBy, weekOf, weekStart } from '../pages/finance/rule-settings';

// 验收标准_阶段11_界面.md 二十五: the months' order, what stands before a close, where an instruction came from and what it
// waits for, the bodies of the finance settings and their bounds (amounts of 0 and 3 decimals), the weeks, FIN's own words
// in Chinese, what somebody else did while a dialog was open, and what shows without the right.

let params: Record<string, string> = { id: 'X' };
let search: Record<string, unknown> = {};
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => vi.fn(), useParams: () => params, useSearch: () => search,
  Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

const digits = (c: string) => ({ JPY: 0, CNY: 2, USD: 2, KWD: 3 })[c];
const name = (field: string, value?: string | null) => (value ? `${field}=${value}` : '');
const money = (currency: string, minor: number) => ({ currency, minor });
const m = zhCN.monthEnd;
const s = zhCN.finSettings;

describe('the months (2, 3)', () => {
  it('open one after the other, and close from the earliest', () => {
    expect([monthAfter('2026-12'), monthAfter('2027-01'), monthEndDay('2026-02'), monthEndDay('2028-02')]).toEqual(['2027-01', '2027-02', '2026-02-28', '2028-02-29']);
    const is = (period: string, state: string) => ({ period, state });
    expect(periodSteps([])).toEqual({ open: '', close: '' });
    expect(periodSteps([is('2026-12', 'OPEN'), is('2026-11', 'OPEN'), is('2026-10', 'CLOSED')])).toEqual({ open: '2027-01', close: '2026-11' });
    expect(periodSteps([is('2026-12', 'CLOSED')])).toEqual({ open: '2027-01', close: '' });
  });
  it('the first is a month, not after this one', () => {
    expect([firstPeriodProblem('2026-12', '2026-12-25'), firstPeriodProblem('2025-01', '2026-12-25')]).toEqual([null, null]);
    for (const x of ['2027-01', '2026-13', '2026-1', '202612', '']) expect(firstPeriodProblem(x, '2026-12-25'), x).toBe(m.periods.firstWrong);
  });
  it('a key is missing where an instruction would need it', () => {
    expect([{ subject: '@PAYABLE', lines: 0 }, { subject: 'COST:X', lines: 2 }, { subject: 'COST:X', lines: 0 }, { subject: '@PAYABLE', version: 1 }].map(keyMissing)).toEqual([true, true, false, false]);
  });
  it('says what keeps a job open by the very words FIN writes', () => {
    const go = readFileSync('../internal/contexts/fin/internal/domain/job.go', 'utf8');
    const why = [...go.slice(go.indexOf('why = append(why, "no revenue recognition date"')).matchAll(/why = append\(why, (?:fmt\.Sprintf\()?"([^"]+)"(?:\+p\+"([^"]+)")?/g)].slice(0, 5).map((x) => x[1]! + (x[2] !== undefined ? `POOL-1${x[2]}` : ''));
    expect(why).toHaveLength(5);
    const said = closableSays(why.map((w) => w.replace('%d', '2').replace('%s', 'ACCRUED')).join('; '));
    expect(said.split('；')).toEqual([m.closing.noRecognition, m.closing.sell(2), m.closing.cost(2, '还没匹配供应商发票'), m.closing.held(2), m.closing.pool('POOL-1')]);
    expect(closableSays('something else')).toBe('');
  });
});

describe('the instructions (5, 6)', () => {
  it('ask for what waits for a person unless something else is asked for', () => {
    expect(postingsParams({}, 'LE')).toEqual({ legal_entity_id: 'LE', attention: 'ANY', kind: '', status: '', period: '', source: '', from: '', to: '' });
    expect(postingsParams({ show: 'ALL', source: ' ap:CI ', period: '2026-12' }, '')).toMatchObject({ attention: '', source: 'ap:CI', period: '2026-12' });
  });
  it('tell where they came from, and how often they were issued again', () => {
    expect(sourceOf('note:N-1:issued')).toEqual({ kind: 'note', id: 'N-1', base: 'note:N-1:issued', again: 0 });
    expect(sourceOf('ap:CI:1:matched:re1:re1')).toEqual({ kind: 'ap', id: 'CI:1', base: 'ap:CI:1:matched', again: 2 });
    expect([sourceOf('job:J:R2')?.id, sourceOf('pool:P:C1')?.kind, sourceOf('else'), sourceOf(undefined)]).toEqual(['J', 'pool', undefined, undefined]);
  });
  it('wait for a person as the list tells it', () => {
    const now = '2026-12-25T12:00:00Z';
    const open = [{ period: '2026-11', state: 'CLOSED' }, { period: '2026-12', state: 'OPEN' }];
    expect(attentionOf({ status: 'REJECTED' }, undefined, now)).toBe('TO_REISSUE');
    expect(attentionOf({ status: 'REJECTED', reissued: true }, undefined, now)).toBe('');
    expect([attentionOf({ status: 'SENT', status_at: '2026-12-25T07:59:00Z' }, undefined, now), attentionOf({ status: 'SENT', status_at: '2026-12-25T08:00:00Z' }, undefined, now)]).toEqual(['UNANSWERED', '']);
    expect([attentionOf({ status: 'PENDING', business_date: '2026-11-30' }, open, now), attentionOf({ status: 'PENDING', business_date: '2027-01-01' }, open, now), attentionOf({ status: 'PENDING', business_date: '2027-01-01' }, undefined, now)]).toEqual(['', 'WAITING_FOR_PERIOD', '']);
  });
  it('export with the header in the cells’ order', () => {
    const cells = postingsCSVCells({ instruction_id: 'PI', legal_entity_id: 'LE', kind: 'AP_MATCH', source_ref: 'ap:C:matched', business_date: 'D', total: money('KWD', 1234), status: 'REJECTED', reason: 'why', created_at: 'T', attention: 'TO_REISSUE' }, name, digits);
    expect(cells).toHaveLength(postingsCSVHeader.length);
    expect(Object.fromEntries(postingsCSVHeader.map((h, k) => [h, cells[k]]))).toMatchObject({ 指令: 'PI', 日期: 'D', 法人: 'LE', 借贷各合计: '1.234', 要处理: 'fin.posting.attention=TO_REISSUE', 'ERP 说的原因': 'why' });
  });
});

describe('the finance settings (7 to 10)', () => {
  it('a threshold in the functional currency and a part of the accrual', () => {
    expect(['0', '2.5', '100', '100.01', '1.234', '', '-1'].map((x) => basisPoints(x, 10_000))).toEqual([0, 250, 10_000, null, null, null, null]);
    expect(thresholdBody('500', '2.5', 'CNY', digits)).toEqual({ amount: 50_000, rate_bp: 250 });
    expect(thresholdBody('500', '0', 'JPY', digits)).toEqual({ amount: 500, rate_bp: 0 });
    expect(thresholdBody('5', '101', 'CNY', digits)).toBe(s.threshold.percentWrong);
    expect(thresholdBody('', '1', 'CNY', digits)).toBe(zhCN.command.required(s.threshold.cols.amount));
  });
  it('a rate as an integer and its decimals, a period of a year at most', () => {
    expect([rateOf('7.1234'), rateOf('0.05'), rateOf('7'), rateOf(' 7.10 ')]).toEqual([{ rate: 71_234, scale: 4 }, { rate: 5, scale: 2 }, { rate: 7, scale: 0 }, { rate: 710, scale: 2 }]);
    for (const x of ['0', '0.000', '7,1', '-1', '1.1234567890123', '123456789.1234567', '']) expect(rateOf(x), x).toBeNull();
    const x: RateForm = { type: 'ESTIMATE', from: 'JPY', rate: '0.0471', validFrom: '2026-12-01T00:00', validUntil: '2027-01-01T00:00', source: ' BOC ' };
    expect(rateBody(x, 'CNY', digits)).toEqual({ rate_type: 'ESTIMATE', from: 'JPY', rate: 471, scale: 4, from_digits: 0, to_digits: 2, valid_from: '2026-11-30T16:00:00.000Z', valid_until: '2026-12-31T16:00:00.000Z', source: 'BOC' });
    expect(rateBody({ ...x, validUntil: '2026-12-01T00:00' }, 'CNY', digits)).toBe(s.rates.periodWrong);
    expect(rateBody({ ...x, validUntil: '2027-12-02T00:01' }, 'CNY', digits)).toBe(s.rates.periodWrong);
    expect(rateBody({ ...x, from: 'XXX' }, 'CNY', digits)).toBe(zhCN.states.loading); // its digits are not known: never sent
    expect(rateBody({ ...x, source: ' ' }, 'CNY', digits)).toBe(zhCN.command.required(s.rates.source));
    const r = { valid_from: '2026-12-01T00:00:00Z', valid_until: '2027-01-01T00:00:00Z' };
    expect(['2026-11-30T23:59:59Z', '2026-12-01T00:00:00Z', '2027-01-01T00:00:00Z'].map((at) => rateState(r, at))).toEqual(['LATER', 'NOW', 'PAST']);
  });
  it('a charge’s tax from a day after its latest', () => {
    const all = [{ version: 1, charge_code: 'A', effective_from: '2026-01-01' }, { version: 3, charge_code: 'A', effective_from: '2027-01-01' }, { version: 2, charge_code: 'B', effective_from: '2026-06-01' }];
    expect([taxNow(all, 'A', '2026-12-25')?.version, taxNow(all, 'A', '2027-01-01')?.version, taxNow(all, 'B', '2026-05-31')]).toEqual([1, 3, undefined]);
    const x = { code: 'A', treatment: 'TAXABLE', rate: '6', from: '2027-01-02' };
    expect(taxBody(x, all)).toEqual({ charge_code: 'A', treatment: 'TAXABLE', rate_bp: 600, effective_from: '2027-01-02' });
    expect(taxBody({ ...x, from: '2027-01-01' }, all)).toBe(s.tax.fromWrong('2027-01-01'));
    expect([taxBody({ ...x, rate: '0' }, all), taxBody({ ...x, rate: '30.01' }, all), taxBody({ ...x, rate: '' }, all)]).toEqual([s.tax.rateWrong, s.tax.rateWrong, s.tax.rateWrong]);
    expect(taxBody({ ...x, treatment: 'ZERO_RATED', rate: '6' }, all)).toEqual({ charge_code: 'A', treatment: 'ZERO_RATED', effective_from: '2027-01-02' }); // a rate typed before is not sent
  });
  it('a series by the numbering’s rules', () => {
    expect(templateOf('DN-{yy}{mm}{seq:5}')).toEqual({ prefix: 'DN-', width: 5, resets: true });
    expect(templateOf('CN{seq:10}')).toEqual({ prefix: 'CN', width: 10, resets: false });
    for (const x of ['{seq:5}', 'dn{seq:5}', 'DN{seq:3}', 'DN{seq:11}', 'DN{seq:05}', 'DN{seq}', 'DN{seq:5}{seq:5}', 'DN{mm}{seq:5}', 'DN{q}{seq:5}', 'DN{rand:4}{seq:5}', 'DN{yyyy:4}{seq:5}', 'DN{seq:5}}', 'ABCDEFGHIJK{seq:5}', 'DN']) expect(templateOf(x), x).toBeNull();
    expect([numberFrom('DN{yyyy}Q{q}{seq:5}', 12, '2026-12-25'), numberFrom('D{yy}{mm}-{seq:4}', 1, '2026-03-01')]).toEqual(['DN2026Q400012', 'D2603-0001']);
    const x = { kind: 'DEBIT_NOTE', template: ' DN{yyyy}{seq:5} ', first: '1', firstDate: '2026-12-25' };
    expect(seriesBody(x, [])).toEqual({ kind: 'DEBIT_NOTE', template: 'DN{yyyy}{seq:5}', first_number: 1 });
    expect(seriesBody({ ...x, first: '120' }, [])).toMatchObject({ first_number: 120, first_period_date: '2026-12-25' });
    expect(seriesBody({ ...x, first: '120', firstDate: '' }, [])).toBe(zhCN.command.required(s.series.firstDate));
    expect(seriesBody({ ...x, template: 'DN{seq:5}', first: '120', firstDate: '' }, [])).toEqual({ kind: 'DEBIT_NOTE', template: 'DN{seq:5}', first_number: 120 }); // never starts again
    expect([seriesBody({ ...x, first: '0' }, []), seriesBody({ ...x, first: '123456' }, [])]).toEqual([s.series.firstWrong, s.series.firstWrong]);
    expect(seriesBody({ ...x, template: 'ABCDEFGHIJ{yyyy}{seq:10}' }, [])).toBe(s.series.lengthWrong);
    for (const template of ['DN{yyyy}/{seq:5}', 'DN{yyyy}a{seq:5}', 'DN{yyyy} {seq:5}', 'DN{yyyy}号{seq:5}']) expect(seriesBody({ ...x, template }, []), template).toBe(s.series.lengthWrong);
    expect(seriesBody({ ...x, template: 'DN{yyyy}-{seq:5}' }, [])).toMatchObject({ template: 'DN{yyyy}-{seq:5}' });
    expect(seriesBody(x, [{ kind: 'CREDIT_NOTE', template: 'D{seq:5}' }])).toBe(s.series.prefixClash('D'));
    expect(seriesBody(x, [{ kind: 'CREDIT_NOTE', template: 'DNC{seq:5}' }])).toBe(s.series.prefixClash('DNC'));
  });
});

describe('the rules (11 to 13)', () => {
  const items = [{ key: 'fin.F1', title_zh: '职责', values: [{ id: 'STRICT' }, { id: 'UP_TO', parameter: 'threshold' }] }, { key: 'fin.F7', title_zh: '关池', values: [{ id: 'BLOCKS' }, { id: 'DOES_NOT_BLOCK' }] }];
  const le = { kind: 'LEGAL_ENTITY', id: 'LE' };
  const x = { values: { 'fin.F1': 'UP_TO', 'fin.F7': '' }, threshold: '500', reason: '小票太多了', effective: '' };
  const now = '2026-12-25T00:00:00Z';
  it('a change of the items given another value, an amount in the legal entity’s currency', () => {
    expect(proposalBody('FS-1', x, items, le, 'JPY', digits, now)).toEqual({ change_id: 'FS-1', entries: [{ scope_kind: 'LEGAL_ENTITY', scope_id: 'LE', key: 'fin.F1', value: 'UP_TO', threshold: money('JPY', 500) }], reason: '小票太多了' });
    expect(proposalBody('FS-1', { ...x, values: { 'fin.F7': 'DOES_NOT_BLOCK' }, effective: '2027-01-01T00:00' }, items, { kind: 'TENANT', id: '' }, '', digits, now))
      .toEqual({ change_id: 'FS-1', entries: [{ scope_kind: 'TENANT', key: 'fin.F7', value: 'DOES_NOT_BLOCK' }], reason: '小票太多了', effective_at: '2026-12-31T16:00:00.000Z' });
    expect(proposalBody('FS-1', { ...x, values: {} }, items, le, 'CNY', digits, now)).toBe(s.rules.nothing);
    expect(proposalBody('FS-1', { ...x, threshold: '' }, items, le, 'CNY', digits, now)).toBe(zhCN.command.required(s.rules.threshold));
    expect(proposalBody('FS-1', { ...x, effective: '2026-12-01T00:00' }, items, le, 'CNY', digits, now)).toBe(s.rules.past);
    expect(proposalBody('FS-1', { ...x, reason: '短' }, items, le, 'CNY', digits, now)).toBeTypeOf('string');
  });
  it('is decided by who may, and one of an onboarding there', () => {
    const both = { configure: true, approve: true };
    expect(changeSteps({ status: 'PROPOSED' }, both)).toEqual({ approve: true, cancel: true });
    expect(changeSteps({ status: 'PROPOSED' }, { configure: true, approve: false })).toEqual({ approve: false, cancel: true });
    expect(changeSteps({ status: 'APPROVED' }, both)).toEqual({ approve: false, cancel: true });
    expect([changeSteps({ status: 'IN_FORCE' }, both), changeSteps({ status: 'PROPOSED', held_for_onboarding: 'OB' }, both)]).toEqual([{ approve: false, cancel: false }, { approve: false, cancel: false }]);
  });
  it('names the legal entities that stay looser, by the very words FIN writes', () => {
    const go = readFileSync('../internal/contexts/fin/internal/application/settings.go', 'utf8');
    const written = /"(%s keeps its own [^"]+)"/.exec(go)?.[1] ?? '';
    const put = (values: string[]) => values.reduce((t, v) => t.replace('%s', v), written);
    expect(looserEntities([put(['LE-1', 'fin.F7', 'A', 'c', 'B']), put(['LE-1', 'fin.F2', 'A', 'c', 'B']), put(['LE-2', 'fin.F7', 'A', 'c', 'B'])].join('; '))).toEqual({ names: ['LE-1', 'LE-2'], more: 0 });
    const cut = /"(; and %d more legal entities[^"]*)"/.exec(go)?.[1] ?? '';
    expect(looserEntities(put(['LE-1', 'fin.F7', 'A', 'c', 'B']) + cut.replace('%d', '12').replace('%s', 'GetFinSettings'))).toEqual({ names: ['LE-1'], more: 12 });
    expect(looserEntities(undefined)).toEqual({ names: [], more: 0 });
    expect([s.rules.keepLooser('LE-1', 0), s.rules.keepLooser('LE-1', 12)].map((x) => x.includes('另有'))).toEqual([false, true]);
  });
  it('tells what a change would do to whom FIN tells it', () => {
    const go = readFileSync('../internal/contexts/fin/settings_impact.go', 'utf8');
    const names = [.../\{(api\.Action[^}]+)\}/.exec(go)![1]!.matchAll(/api\.Action(\w+)/g)].map((x) => `fin:${x[1]!}`);
    expect(names).toHaveLength(3);
    for (const one of names) expect(seesImpact((g) => g === one), one).toBe(true);
    expect(seesImpact((g) => !names.includes(g))).toBe(false);
  });
  it('counts the weeks as ISO 8601 does, from Monday 00:00 UTC', () => {
    expect(['2026-12-27T23:59:59Z', '2026-12-28T00:00:00Z', '2027-01-03T23:59:59Z', '2027-01-04T00:00:00Z', '2024-12-30T00:00:00Z'].map((at) => weekOf(Date.parse(at)))).toEqual(['2026-W52', '2026-W53', '2026-W53', '2027-W01', '2025-W01']);
    expect(new Date(weekStart('2027-W01')!).toISOString()).toBe('2027-01-04T00:00:00.000Z');
    expect([weekStart('2027-W53'), weekStart('2026-W00'), weekStart('2026-W1'), weekStart('')]).toEqual([null, null, null, null]);
    expect([weekBy('2027-W01', -1), weekBy('2026-W53', 1), weekBy('2026-W52', -11)]).toEqual(['2026-W53', '2027-W01', '2026-W41']);
  });
  it('what is not accepted is explained', () => {
    expect(conclusionBody('NOT_ACCEPTED', ' ')).toBe(s.after.noteNeeded);
    expect(conclusionBody('', 'x')).toBe(zhCN.command.required(s.after.conclusion));
    expect([conclusionBody('ACCEPTED', ''), conclusionBody('NOT_ACCEPTED', ' 要补凭证 ')]).toEqual([{ conclusion: 'ACCEPTED' }, { conclusion: 'NOT_ACCEPTED', note: '要补凭证' }]);
  });
});

describe('the pages', () => {
  let client: QueryClient;
  let permissions: string[];
  let answers: Record<string, unknown>;
  let sent: { url: string; body: Record<string, unknown>; ifMatch: string | null }[];
  let asked: string[];
  let refused: string;
  beforeEach(() => {
    permissions = ['fin:*', 'fin:CloseAccountingPeriod', 'fin:OpenAccountingPeriod', 'fin:SetPostingKey', 'fin:ReissuePostingInstruction'];
    answers = {
      '/v1/reference/currencies': { items: [{ code: 'CNY', minor_digits: 2 }] },
      '/v1/fin/legal-entities/LE/policy': { legal_entity_id: 'LE', functional_currency: 'CNY', book_code: 'MAIN' },
    };
    sent = [];
    asked = [];
    refused = '';
    params = { id: 'X' };
    search = { entity: 'LE' };
    forgetUnresolved();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      const [path = '', query = ''] = url.split('?');
      const answer = (status: number, body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json', ETag: '"3"' } }));
      if (init?.method === 'POST') {
        sent.push({ url: path, body: JSON.parse(String(init.body)) as Record<string, unknown>, ifMatch: new Headers(init.headers).get('If-Match') });
        return refused ? answer(422, { status: 422, code: refused }) : answer(200, { subject_id: 'X', notice: 'PI-2' });
      }
      asked.push(`${path}?${query}`);
      if (path.endsWith('/v1/me')) return answer(200, { actor_id: 'me', permissions, named_actions: ['fin:CloseAccountingPeriod', 'fin:OpenAccountingPeriod', 'fin:SetPostingKey', 'fin:ReissuePostingInstruction', 'fin:ApproveSettings', 'fin:ConfigureSettings'] });
      const found = Object.entries(answers).find(([k]) => (k.includes('?') ? path.endsWith(k.split('?')[0]!) && query.includes(k.split('?')[1]!) : path.endsWith(k)));
      return found?.[1] === null ? answer(404, { status: 404, code: 'NOT_FOUND' }) : answer(200, found?.[1] ?? { items: [] });
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = (ui: ReactNode) => render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
  const open = async (button: string) => { fireEvent.click(await screen.findByRole('button', { name: button })); return within(await screen.findByRole('dialog')); };
  const press = (dialog: ReturnType<typeof within>, button: string) => fireEvent.click(dialog.getByRole('button', { name: button }));
  const periods = (state: string) => ({ items: [{ period: '2026-11', state, opened_by: 'mia', opened_at: '2026-11-01T00:00:00Z', closed_by: state === 'CLOSED' ? 'wang' : '', closed_at: state === 'CLOSED' ? '2026-12-25T00:00:00Z' : '0001-01-01T00:00:00Z' }] });

  it('a month is not closed while the ERP has an instruction of it to answer', async () => {
    answers['/accounting-periods'] = periods('OPEN');
    answers['/posting-instruction-summaries?status=SENT'] = { items: [{ instruction_id: 'PI-1' }], next: 'more' };
    show(<PeriodsPage />);
    await screen.findByText(m.periods.waiting(m.periods.count(1, true)));
    const dialog = await open(m.periods.close('2026-11'));
    await waitFor(() => { press(dialog, m.periods.close('2026-11')); expect(dialog.getAllByText(m.periods.waiting(m.periods.count(1, true))).length).toBeGreaterThan(1); });
    expect(sent).toEqual([]);
    answers['/posting-instruction-summaries?status=SENT'] = { items: [] };
    await client.refetchQueries({ queryKey: ['fin-postings', 'count'] });
    await dialog.findByText(m.periods.clear);
    press(dialog, m.periods.close('2026-11'));
    await waitFor(() => expect(sent).toMatchObject([{ url: expect.stringContaining('/accounting-periods/2026-11/close') as string, body: {} }]));
    await screen.findByText(m.periods.done.close);
  });

  it('a month somebody else closed meanwhile is said, with who, and not sent', async () => {
    answers['/accounting-periods'] = periods('OPEN');
    show(<PeriodsPage />);
    const dialog = await open(m.periods.close('2026-11'));
    answers['/accounting-periods'] = periods('CLOSED');
    await client.refetchQueries({ queryKey: ['fin-periods', 'LE'] });
    await dialog.findByText(m.periods.alreadyClosed('2026-11', 'wang'));
    press(dialog, m.periods.close('2026-11'));
    await waitFor(() => expect(dialog.getAllByText(m.periods.alreadyClosed('2026-11', 'wang'))).toHaveLength(2));
    expect(sent).toEqual([]);
  });

  it('a month still running says that closing it now moves what is dated in it', async () => {
    const running = today().slice(0, 7);
    answers['/accounting-periods'] = { items: [{ period: running, state: 'OPEN' }] };
    show(<PeriodsPage />);
    await screen.findByText(m.periods.notEnded(running, monthAfter(running)));
    expect(screen.queryByText(m.periods.clear)).toBeNull();
    // the running month closed early, and the one after it open: no job is closed before the month after that
    const coming = monthAfter(running);
    answers['/accounting-periods'] = { items: [{ period: running, state: 'CLOSED' }, { period: coming, state: 'OPEN' }] };
    await client.refetchQueries({ queryKey: ['fin-periods', 'LE'] });
    expect((await screen.findByText(m.periods.notEnded(coming, monthAfter(coming)))).textContent).toContain(`到 ${monthAfter(coming)} 以前`);
  });

  it('none closable among the first jobs read is not said to be none at all', async () => {
    answers['/accounting-periods'] = periods('OPEN');
    answers['/closable-jobs?limit=100'] = { jobs: [], next: 'FJ-100' };
    show(<PeriodsPage />);
    await screen.findByRole('link', { name: m.periods.jobsUnread(100) });
    expect(screen.queryByText(m.periods.clear)).toBeNull();
    answers['/closable-jobs?limit=100'] = { jobs: [{ job_id: 'FJ-101' }], next: 'FJ-200' };
    await client.refetchQueries({ queryKey: ['fin-closable', 'LE'] });
    await screen.findByRole('link', { name: m.periods.jobs });
  });

  it('a week is signed for by who had no part in its lines', async () => {
    permissions = ['fin:Read', 'fin:ReadProfit', 'fin:ReviewAfterTheFact'];
    search = { entity: 'LE', tab: 'after', week: '2026-W50' };
    const line = (n: number, submitted_by: string, previewed_by: string) => ({ pool_id: 'P', apportionment_no: 1, line_no: n, shipment_id: 'S', submitted_by, previewed_by });
    answers['/after-the-fact/2026-W50'] = { lines: [line(1, 'mia', 'wang'), line(2, 'mia', 'me')] };
    show(<FinSettingsPage />);
    await screen.findByText(s.after.ownLines);
    expect(screen.queryByRole('button', { name: s.after.review })).toBeNull();
    answers['/after-the-fact/2026-W50'] = { lines: [line(1, 'mia', 'wang')] };
    await client.refetchQueries({ queryKey: ['fin-after', 'week'] });
    await screen.findByRole('button', { name: s.after.review });
    expect(screen.queryByText(s.after.ownLines)).toBeNull();
  });

  it('a week with lines is signed for once every page of it is read', async () => {
    permissions = ['fin:Read', 'fin:ReadProfit', 'fin:ReviewAfterTheFact'];
    search = { entity: 'LE', tab: 'after', week: '2026-W50' };
    const line = (n: number) => ({ pool_id: 'P', apportionment_no: 1, line_no: n, shipment_id: 'S', submitted_by: 'mia', previewed_by: 'wang' });
    answers['/v1/enumerations'] = { items: [{ field: 'fin.after_the_fact.conclusion', values: [{ value: 'ACCEPTED', zh: '认可' }, { value: 'NOT_ACCEPTED', zh: '不认可' }] }] };
    answers['/after-the-fact/2026-W50?after=P2'] = { lines: [line(2)] };
    answers['/after-the-fact/2026-W50'] = { lines: [line(1)], next_after: 'P2' };
    show(<FinSettingsPage />);
    await screen.findByText(s.after.more);
    expect(screen.queryByRole('button', { name: s.after.review })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: zhCN.table.loadMore }));
    const dialog = await open(s.after.review);
    expect(dialog.getByText(s.after.weekLines(2), { exact: false })).toBeTruthy();
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.after.conclusion}`)), { target: { value: 'ACCEPTED' } });
    press(dialog, s.after.review);
    await waitFor(() => expect(sent).toMatchObject([{ url: expect.stringContaining('/after-the-fact/2026-W50/reviewed') as string, body: { conclusion: 'ACCEPTED' } }]));
  });

  it('the tax tab asks for the charge codes only with the right to read them', async () => {
    permissions = ['fin:ConfigureSettings'];
    search = { entity: 'LE', tab: 'tax' };
    answers['/v1/fin/legal-entities/LE/policy'] = { legal_entity_id: 'LE', functional_currency: 'CNY', book_code: 'MAIN', tax_treatments: [{ version: 1, charge_code: 'AIR_FREIGHT', treatment: 'EXEMPT', effective_from: '2026-01-01' }] };
    show(<FinSettingsPage />);
    await screen.findByText('AIR_FREIGHT');
    expect(asked.filter((x) => x.startsWith('/v1/charge-codes'))).toEqual([]);
  });

  it('who may only read is not offered what a change would do', async () => {
    permissions = ['fin:Read'];
    search = { entity: 'LE', tab: 'rules' };
    answers['/v1/fin/settings-changes'] = { items: [{ change_id: 'FS-1', status: 'PROPOSED', proposed_by: 'mia', proposed_at: '2026-12-25T00:00:00Z', reason: '临时', entries: [] }] };
    show(<FinSettingsPage />);
    await screen.findByText('FS-1');
    expect(screen.queryByRole('button', { name: s.rules.impactOf('FS-1') })).toBeNull();
  });

  it('without a finance policy no month opens and the way to the settings is shown', async () => {
    answers['/v1/fin/legal-entities/LE/policy'] = null;
    show(<PeriodsPage />);
    await screen.findByText(m.noPolicy);
    expect(screen.getByRole('link', { name: m.toPolicy }).getAttribute('href')).toBe('/fin-settings');
    expect(screen.queryByRole('button', { name: m.periods.open })).toBeNull();
  });

  it('a refused instruction is issued again, once', async () => {
    const x = { instruction_id: 'X', legal_entity_id: 'LE', kind: 'AP_MATCH', status: 'REJECTED', reason: 'no account 6401', source_ref: 'ap:CI-1:matched', functional_currency: 'CNY', lines: [{ side: 'DEBIT', subject: 'COST:A', functional: money('CNY', 100) }, { side: 'CREDIT', subject: '@PAYABLE', functional: money('CNY', 100) }] };
    answers['/posting-instructions/X'] = x;
    show(<PostingPage />);
    await screen.findByText(m.postings.why.TO_REISSUE!, { exact: false });
    let dialog = await open(m.postings.reissue);
    answers['/posting-instructions/X'] = { ...x, reissued: true };
    await client.refetchQueries({ queryKey: ['fin-posting', 'X'] });
    await dialog.findByText(m.postings.alreadyReissued);
    press(dialog, m.postings.reissue);
    expect(sent).toEqual([]);
    cleanup();
    client.clear();
    answers['/posting-instructions/X'] = x;
    show(<PostingPage />);
    dialog = await open(m.postings.reissue);
    press(dialog, m.postings.reissue);
    await screen.findByText(m.postings.reissuedDone, { exact: false });
    expect(sent).toHaveLength(1);
    expect(screen.getByRole('link', { name: 'PI-2' })).toBeTruthy();
  });

  it('a threshold is not approved by who proposed it, and not twice', async () => {
    permissions = ['fin:Read', 'fin:ApproveSettings'];
    const policy = (by: string, status = 'PROPOSED') => ({ legal_entity_id: 'LE', functional_currency: 'CNY', book_code: 'MAIN', proposed_threshold: status === 'PROPOSED' ? 1 : 0, variance_thresholds: [{ version: 1, amount: money('CNY', 50_000), rate_bp: 250, status, set_by: by, set_at: '2026-12-25T00:00:00Z', decided_by: status === 'PROPOSED' ? '' : 'wang' }] });
    answers['/v1/fin/legal-entities/LE/policy'] = policy('me');
    show(<FinSettingsPage />);
    await screen.findByText(s.threshold.own);
    expect(screen.queryByRole('button', { name: s.threshold.approveOf(1) })).toBeNull();
    answers['/v1/fin/legal-entities/LE/policy'] = policy('mia');
    await client.refetchQueries({ queryKey: ['fin-policy', 'LE'] });
    const dialog = await open(s.threshold.approveOf(1));
    answers['/v1/fin/legal-entities/LE/policy'] = policy('mia', 'APPROVED');
    await client.refetchQueries({ queryKey: ['fin-policy', 'LE'] });
    await dialog.findByText(s.threshold.decidedAlready('wang'));
    press(dialog, s.threshold.approve);
    await waitFor(() => expect(dialog.getAllByText(s.threshold.decidedAlready('wang'))).toHaveLength(2));
    expect(sent).toEqual([]);
  });

  it('one’s own loosening is approved only with the risk acknowledged', async () => {
    permissions = ['fin:Read', 'fin:ApproveSettings'];
    search = { entity: 'LE', tab: 'rules' };
    answers['/v1/fin/settings-catalogue'] = { items: [{ key: 'fin.F7', title_zh: '关池', values: [{ id: 'BLOCKS', title_zh: '挡' }, { id: 'DOES_NOT_BLOCK', title_zh: '不挡' }] }] };
    answers['/v1/fin/settings'] = { items: [{ key: 'fin.F7', value: 'BLOCKS', default: true }] };
    answers['/v1/fin/settings-changes'] = { items: [{ change_id: 'FS-1', status: 'PROPOSED', loosening: true, proposed_by: 'me', proposed_at: '2026-12-25T00:00:00Z', reason: '临时', entries: [{ scope_kind: 'TENANT', key: 'fin.F7', value: 'DOES_NOT_BLOCK' }] }] };
    answers['/settings-changes/FS-1/impact'] = { change_id: 'FS-1' };
    show(<FinSettingsPage />);
    const dialog = await open(s.rules.approveOf('FS-1'));
    await dialog.findByText(s.impact.none);
    press(dialog, s.rules.approve);
    await dialog.findByText(zhCN.command.required(s.rules.acknowledgement));
    expect(sent).toEqual([]);
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.rules.acknowledgement}`)), { target: { value: '只有我一个管理员，月底补查' } });
    press(dialog, s.rules.approve);
    await waitFor(() => expect(sent).toMatchObject([{ body: { risk_acknowledgement: '只有我一个管理员，月底补查' } }]));
    expect(screen.queryByRole('button', { name: s.rules.propose })).toBeNull(); // proposing is another right
  });

  it('without the right nothing is asked of FIN', async () => {
    permissions = ['phy:Read'];
    show(<><PeriodsPage /><PostingPage /><FinSettingsPage /></>);
    await waitFor(() => expect(asked.some((x) => x.includes('/v1/me'))).toBe(true));
    await screen.findByText(zhCN.errors.FORBIDDEN);
    expect(screen.getAllByText(zhCN.finance.noCostRight)).toHaveLength(2);
    expect(asked.filter((x) => x.includes('/v1/fin/'))).toEqual([]);
  });
});
