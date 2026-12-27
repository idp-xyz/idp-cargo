import { readFileSync, readdirSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { configureApi } from '../api/http';
import { matchesTemplate } from '../api/paths';
import { keepPeople } from '../api/people';
import { destinationOf } from '../api/where';
import { zhCN } from '../i18n/zh-CN';
import { bookingStates, inboundReasons } from '../i18n/integration';
import { forgetUnresolved } from '../components/CommandDialog';
import { figureOf, figureText } from '../pages/settings/figures';
import { EvtSettingsPage, PhySettingsPage, evtGroups } from '../pages/settings/company';
import { MAX_REASON, changeSteps, reasonShown } from '../pages/settings/rules';
import { SeaSettingsPage } from '../pages/settings/sea';
import { OnboardingPage, OnboardingsPage, changeOfModule, compareProfiles, confirmBody, moduleStateOf, planRows, proposalBody, stepsOf, strictWithFew, type Profile } from '../pages/settings/onboardings';
import { ConnectionsPage } from '../pages/integration/connections';
import { MessagesPage, messagesParams, reasonText, targetOf } from '../pages/integration/messages';

// 验收标准_阶段11_界面.md 二十六: the figures of the settings in people's units and their bounds, what is not set and what is 0,
// the four sets' shared pages by permission, the onboarding's profiles, plan and steps, a key shown once and kept nowhere, the
// carriers' messages in Chinese, and nothing asked without the right.

let params: Record<string, string> = {};
let search: Record<string, unknown> = {};
const navigate = vi.fn();
type Leaving = { shouldBlockFn: (x: { current: { pathname: string }; next: { pathname: string }; action: string }) => boolean; enableBeforeUnload: () => boolean };
let leaving: Leaving | undefined;
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => navigate, useParams: () => params, useSearch: () => search, useBlocker: (b: Leaving) => { leaving = b; },
  Link: ({ children, to, params: p, 'aria-label': label }: { children: ReactNode; to: string; params?: Record<string, string>; 'aria-label'?: string }) => <a href={to.replace('$id', p?.id ?? '')} aria-label={label}>{children}</a>,
}));

const s = zhCN.settings;
const o = zhCN.onboardings;
const c = zhCN.inbound.connections;
const t = zhCN.inbound.messages;
const retry = /重试|Retry/; // the design system's own word, English outside the app's language provider

describe('the figures (7, 8)', () => {
  const item = { key: 'k', title_zh: '项' };
  const read = (unit: string, max: number) => (text: string) => figureOf(text, { param_unit: unit, param_max: max }, item);
  it('a per cent is typed and shown as one, and kept in basis points', () => {
    const percent = read('basis points of the planned weight', 10_000);
    expect(['5', '2.5', '0.01', '100', ' 7.25% ', '3\uff05'].map(percent)).toEqual([500, 250, 1, 10_000, 725, 300]);
    const label = s.figure.of('项', s.figure.percent);
    expect(['100.01', '0', '1.234', 'x', '', '-1'].map(percent)).toEqual([s.figure.most(label, '100%'), s.figure.least(label, '0.01%'), s.figure.wrong(label), s.figure.wrong(label), zhCN.command.required(label), s.figure.wrong(label)]);
    expect([500, 250, 1, 10_000, 1000].map((n) => figureText(n, 'basis points of the planned weight'))).toEqual(['5%', '2.5%', '0.01%', '100%', '10%']);
  });
  it('a floor in whole kilograms', () => {
    const kg = read('kilograms', 1000);
    const label = s.figure.of('项', s.figure.kilograms);
    expect(['5', '1000', '1001', '0', '2.5'].map(kg)).toEqual([5, 1000, s.figure.most(label, '1000 公斤'), s.figure.least(label, '1 公斤'), s.figure.whole(label)]);
  });
  it('a time in days, hours and minutes, kept in minutes, 30 days at most', () => {
    const time = read('minutes', 43_200);
    const label = s.figure.of('项', s.figure.minutes);
    expect(['1:1:30', '::90', '30::', ':36:'].map(time)).toEqual([1530, 90, 43_200, 2160]);
    expect(['30::1', '0:0:0', '::', '1.5::', 'x::'].map(time)).toEqual([s.figure.most(label, '30 天'), s.figure.least(label, '1 分钟'), zhCN.command.required(label), s.figure.whole(label), s.figure.whole(label)]);
    expect([1530, 90, 43_200, 60].map((n) => figureText(n, 'minutes'))).toEqual(['1 天 1 小时 30 分钟', '1 小时 30 分钟', '30 天', '1 小时']);
  });
  it('EVT’s items by what they time, none left out', () => {
    const items = ['evt.LeadVGM', 'evt.OverdueDeparture', 'evt.LimitDamage', 'evt.HouseManifestAirLimit', 'evt.SomethingNew'].map((key) => ({ key }));
    expect(evtGroups(items).map((g) => [g.title, g.items.map((i) => i.key)])).toEqual([
      [s.evt.groups.lead.title, ['evt.LeadVGM']], [s.evt.groups.overdue.title, ['evt.OverdueDeparture']], [s.evt.groups.limit.title, ['evt.LimitDamage']], [s.evt.groups.other.title, ['evt.HouseManifestAirLimit', 'evt.SomethingNew']],
    ]);
  });
});

const profile = (id: string, title: string, f7: string, s1: string): Profile => ({ id, title_zh: title, for_zh: `${title}适合`, items: [{ module: 'FIN', key: 'fin.F7', value: f7 }, { module: 'SEA', key: 'sea.S1', value: s1 }] });
const profiles = [profile('STANDARD', '标准', 'DOES_NOT_BLOCK', 'WITH_REASON'), profile('STRICT', '严格', 'BLOCKS', 'SUPERVISOR_ONLY'), profile('LEAN', '精简', 'DOES_NOT_BLOCK', 'WITH_REASON')];
const plan = { FIN: { catalogue_version: '1', entries: [{ scope_kind: 'TENANT', key: 'fin.F7', value: 'BLOCKS' }] }, SEA: { catalogue_version: '1', entries: [{ scope_kind: 'TENANT', key: 'sea.S1', value: 'WITH_REASON' }] } };
const onboarding = (state: string, fin = 'PROPOSED', sea = 'PROPOSED') => ({
  onboarding_id: 'OB-1', state, profile: 'STRICT', plan, overrides: { SEA: [{ scope_kind: 'TENANT', key: 'sea.S1', value: 'WITH_REASON' }] }, plan_sha256: 'a'.repeat(64), risk_statement: '客户接受：\n由一人复核', finance_staff: 2, single_administrator: true,
  proposed_by: 'consultant', proposed_at: '2026-12-25T00:00:00Z', confirmed_at: '0001-01-01T00:00:00Z', withdrawn_at: '0001-01-01T00:00:00Z',
  modules: [{ module: 'FIN', state: fin, change_id: 'onb-OB-1-fin' }, { module: 'SEA', state: sea, change_id: 'onb-OB-1-sea' }],
}) as unknown as Parameters<typeof stepsOf>[0];

describe('the onboarding (9 to 11)', () => {
  it('compares the profiles with the standard, item by item', () => {
    expect(compareProfiles(profiles)).toEqual([
      { module: 'FIN', key: 'fin.F7', values: { STANDARD: 'DOES_NOT_BLOCK', STRICT: 'BLOCKS', LEAN: 'DOES_NOT_BLOCK' }, differs: { STANDARD: false, STRICT: true, LEAN: false } },
      { module: 'SEA', key: 'sea.S1', values: { STANDARD: 'WITH_REASON', STRICT: 'SUPERVISOR_ONLY', LEAN: 'WITH_REASON' }, differs: { STANDARD: false, STRICT: true, LEAN: false } },
    ]);
    expect(compareProfiles([])).toEqual([]);
  });
  it('proposes the profile and only what differs from it', () => {
    const x = { profile: 'STRICT', values: { 'fin.F7': 'BLOCKS', 'sea.S1': 'WITH_REASON' }, staff: '3', single: false, risk: ' 客户接受 ' };
    expect(proposalBody('OB-1', x, profiles)).toEqual({ onboarding_id: 'OB-1', profile: 'STRICT', overrides: { SEA: [{ scope_kind: 'TENANT', key: 'sea.S1', value: 'WITH_REASON' }] }, finance_staff: 3, single_administrator: false, risk_statement: '客户接受' });
    expect(proposalBody('OB-1', { ...x, values: {} }, profiles)).not.toHaveProperty('overrides');
    for (const staff of ['0', '10001', '2.5', '', 'x']) expect(proposalBody('OB-1', { ...x, staff }, profiles), staff).toBe(o.propose.staffWrong);
    expect(proposalBody('OB-1', { ...x, risk: ' ' }, profiles)).toBe(zhCN.command.required(o.propose.risk));
    expect([strictWithFew('STRICT', '2'), strictWithFew('STRICT', 3), strictWithFew('STRICT', ''), strictWithFew('LEAN', 1)]).toEqual([true, false, false, false]);
  });
  it('shows the plan against the standard, and what was changed apart from the profile', () => {
    expect(planRows(onboarding('PROPOSED'), 'FIN', profiles)).toMatchObject([{ key: 'fin.F7', value: 'BLOCKS', standard: 'DOES_NOT_BLOCK', own: false }]);
    expect(planRows(onboarding('PROPOSED'), 'SEA', profiles)).toMatchObject([{ key: 'sea.S1', value: 'WITH_REASON', standard: 'WITH_REASON', own: true }]);
  });
  it('is confirmed as it was read: its digest, the statement copied, the administrator named', () => {
    const seen = onboarding('PROPOSED');
    const form = { copy: '客户接受：\n由一人复核', admin: { text: 'boss', asID: true } };
    expect(confirmBody(seen, seen, form)).toEqual({ acknowledged_text: seen.risk_statement, plan_sha256: seen.plan_sha256, administrator_id: 'boss' });
    expect(confirmBody({ ...seen, single_administrator: false }, { ...seen, single_administrator: false }, form)).not.toHaveProperty('administrator_id');
    // the statement kept with Windows line ends is copied by a text field that answers \n, and sent as it was kept
    const windows = { ...seen, risk_statement: '客户接受：\r\n由一人复核' };
    expect(confirmBody(windows, windows, form)).toMatchObject({ acknowledged_text: '客户接受：\r\n由一人复核' });
    expect(confirmBody(seen, { ...seen, plan_sha256: 'b'.repeat(64) }, form)).toBe(o.confirm.changed);
    expect(confirmBody(seen, seen, { ...form, copy: '客户接受' })).toBe(o.confirm.copyWrong);
    expect([confirmBody(seen, seen, { ...form, admin: { text: '', asID: true } }), confirmBody(seen, seen, { ...form, admin: { text: 'b'.repeat(129), asID: true } }), confirmBody(seen, seen, { ...form, admin: { text: 'boss', asID: false } }), confirmBody(seen, seen, { ...form, admin: { text: 'consultant', asID: true } })])
      .toEqual([zhCN.command.required(o.confirm.admin), o.confirm.adminWrong, zhCN.people.sayIDUnread('boss'), o.confirm.adminProposer]);
    // the proposer under their own name, one of two who have it: refused before anything is sent (V2.199's review, M2)
    keepPeople([{ actor_id: 'consultant', name: '王伟' }, { actor_id: 'boss', name: '王伟' }]);
    expect(confirmBody(seen, seen, { ...form, admin: { text: '王伟', asID: false } })).toBe(zhCN.people.shared('王伟', 2));
    keepPeople([]);
  });
  it('says what can be done next, and by whom', () => {
    const all = { propose: true, confirm: true, end: true };
    const steps = (x: ReturnType<typeof onboarding>, actor: string, held: string[] = []) => Object.entries(stepsOf(x, actor, all, held)).filter(([, v]) => v === true).map(([k]) => k);
    expect(steps(onboarding('PROPOSED'), 'boss')).toEqual(['confirm', 'withdraw']);
    expect(steps(onboarding('PROPOSED'), 'consultant')).toEqual(['withdraw']);
    expect(steps(onboarding('PROPOSED', 'PROPOSED', 'NOT_STARTED'), 'boss')).toEqual(['withdraw']);
    expect(stepsOf(onboarding('PROPOSED', 'PROPOSED', 'NOT_STARTED'), 'boss', all).next).toBe(o.next.half('海运', 'consultant'));
    const confirmed = { ...onboarding('CONFIRMED', 'APPROVED', 'PROPOSED'), confirmed_by: 'boss' };
    expect([steps(confirmed, 'boss'), steps(confirmed, 'other')]).toEqual([['complete'], []]);
    expect(stepsOf(confirmed, 'other', all).next).toBe(o.next.unfinished('海运', 'boss'));
    const withdrawn = { ...onboarding('WITHDRAWN'), withdrawn_by: 'consultant' };
    expect([steps(withdrawn, 'consultant'), steps(withdrawn, 'consultant', ['SEA']), steps(withdrawn, 'boss', ['SEA'])]).toEqual([[], ['finish'], []]);
    expect(steps(onboarding('COMPLETE', 'APPROVED', 'APPROVED'), 'boss')).toEqual([]);
    expect(stepsOf(onboarding('PROPOSED'), 'x', { propose: false, confirm: false, end: false })).toMatchObject({ confirm: false, withdraw: false });
  });
  it('a withdrawn onboarding’s module waits for nobody', () => {
    const states = (state: string, fin?: string, sea?: string) => { const x = onboarding(state, fin, sea); return x!.modules!.map((m) => moduleStateOf(x, m, (_field, code) => code ?? '')); };
    expect([states('PROPOSED'), states('WITHDRAWN'), states('WITHDRAWN', 'APPROVED', 'NOT_STARTED')]).toEqual([['PROPOSED', 'PROPOSED'], [o.neverInForce, o.neverInForce], ['APPROVED', o.neverInForce]]);
  });
  it('the reasons the platform writes in a change are told in Chinese (read from the Go source)', () => {
    const go = readFileSync('../internal/bootstrap/onboarding.go', 'utf8');
    const written = [...go.matchAll(/"(onboarding %s[^"]*)"/g)].map((m) => m[1]!).filter((w) => / by %s at %s/.test(w));
    expect(written).toHaveLength(2);
    const parts = ['OB-1', '顾问 王', '2026-12-25T00:00:00Z'];
    const shown = written.map((w) => { let i = 0; return reasonShown(w.replace(/%s/g, () => parts[i++]!)); });
    expect(shown.sort()).toEqual([s.rules.byOnboarding('OB-1', '顾问 王'), s.rules.withdrawnWith('OB-1', '顾问 王')].sort());
    expect([reasonShown('旺季放宽'), reasonShown(undefined)]).toEqual(['旺季放宽', '']);
  });
});

describe('a change held for an onboarding (V2.195’s review, L3, L5)', () => {
  const held = { change_id: 'onb-OB-1-sea', status: 'PROPOSED', held_for_onboarding: 'OB-1' };
  const may = { configure: true, approve: false };
  it('is withdrawn in the settings only once its onboarding waits no longer', () => {
    expect([changeSteps(held, may), changeSteps(held, may, true), changeSteps(held, { configure: false, approve: false }, true), changeSteps({ ...held, status: 'CANCELLED' }, may, true)])
      .toEqual([{ approve: false, cancel: false }, { approve: false, cancel: true }, { approve: false, cancel: false }, { approve: false, cancel: false }]);
  });
  it('is found by what it is held for when the onboarding does not name it', () => {
    expect(changeOfModule([held], 'OB-1', { module: 'SEA', state: 'NOT_STARTED' })).toBe(held);
    expect(changeOfModule([held], 'OB-1', { module: 'SEA', change_id: 'other' })).toBeUndefined();
    expect(changeOfModule([held], 'OB-2', { module: 'SEA' })).toBeUndefined();
  });
  it('a reason is as long as the ledger takes', () => {
    expect(readFileSync('../internal/foundation/settings/ledger.go', 'utf8')).toMatch(new RegExp(`MaxReason\\s*=\\s*${MAX_REASON}\\b`));
  });
});

describe('the carriers’ messages (13)', () => {
  it('every reason the converter writes has its Chinese (read from the Go source)', () => {
    const files = readdirSync('../internal/bootstrap').filter((f) => /^inbound.*\.go$/.test(f) && !f.endsWith('_test.go'));
    const written = new Set<string>();
    for (const f of files) {
      const src = readFileSync(`../internal/bootstrap/${f}`, 'utf8');
      // a reason with what a person has to do kept whole, one of the booking replies' own, and those functions put together
      for (const m of src.matchAll(/(?:Inbound(?:ToDo|Recorded), (?:"", )?|"", false, )(?:cutWithin\(|cut\()?(?:fmt\.Sprintf\()?"((?:[^"\\]|\\.)+)"/g)) written.add(m[1]!);
      for (const name of ['notByVessel', 'missing', 'elsewhere', 'asksForUpdate']) {
        const at = src.search(new RegExp(`^func .*\\b${name}\\(`, 'm'));
        const body = at < 0 ? '' : src.slice(at, src.indexOf('\n}\n', at));
        for (const m of body.matchAll(/return (?:cutWithin\(|cut\()?(?:fmt\.Sprintf\()?"((?:[^"\\]|\\.)+)"/g)) written.add(m[1]!);
      }
      for (const m of src.matchAll(/(?:waits\(|Invalid(?:, it\.\w+)?(?::| =)\s*(?:"", )?(?:cut\()?(?:fmt\.Sprintf\()?|Recorded(?::| =)\s*(?:"", )?(?:fmt\.Sprintf\()?|Invalid = "", (?:"", )?(?:fmt\.Sprintf\()?|InboundToDo, "", (?:cut\()?(?:fmt\.Sprintf\()?|InboundRecorded, "", (?:fmt\.Sprintf\()?|"", fmt\.Sprintf\()"((?:[^"\\]|\\.)+)"/g)) written.add(m[1]!);
    }
    written.delete('%s'); // a reason passed on: collected where it is written
    const sample = (w: string) => w.replace(/\\"/g, '"').replace(/%q/g, '"X"').replace(/%d/g, '2').replace(/%[sv]/g, 'X-1');
    // a sentence built of parts is told by its beginning or its end
    const whole: Record<string, string> = { '%s refused it: %v': 'SEA refused it: why', "the carrier's ": "the carrier's PENDING_UPDATE changes nothing in BOOK: recorded only", 'the carrier asks for an update of the booking request: ': "the carrier asks for an update of the booking request: HS code; send it through the carrier's channel" };
    // and what a message holds until its events are converted, written by the SQL itself
    const waiting = /'TO_DO','([^']+)',now\(\)\)/.exec(readFileSync('../internal/bootstrap/inbound.go', 'utf8'))?.[1];
    expect(waiting).toBe('not converted yet');
    const samples = [waiting!, ...[...written].map((w) => whole[w] ?? sample(w))];
    expect(samples.length).toBeGreaterThan(58);
    expect(samples.filter((w) => reasonText(w) === null)).toEqual([]);
    expect(reasonText('no carrier booking number; the carrier confirms booking number X, equipment 1x22G1, legs ; record the confirmation by hand (POST /v1/bookings/BK-1/confirmation)')).toContain('在订舱 BK-1 上手工登记确认');
    expect(reasonText('something new')).toBeNull();
    // V2.200: the times alone missing is not a confirmation that does not match; what became of a change is said with its reason
    const dates = 'the carrier confirms booking number L-1, equipment 2x22G1, legs CNSHA-DEHAM EVER GIVEN 0123W ETD 2026-12-30; record the confirmation by hand (POST /v1/bookings/BK-1/confirmation)';
    expect(reasonText(`leg CNSHA-DEHAM has dates without times: enter the times by hand; ${dates}`)).toBe('承运人确认了订舱 BK-1，只写了日期，没有钟点：系统不编时间，问清以后在这个订舱上手工登记确认');
    expect(reasonText(`leg CNSHA-DEHAM has no departure date; ${dates}`)).toContain('没有写开航日期');
    expect(reasonText(`the equipment confirmed is not the equipment asked for; leg CNSHA-DEHAM has dates without times: enter the times by hand; ${dates}`)).toContain('对不上');
    const hand = '; record the refusal by hand (POST /v1/bookings/BK-3/change-refused)';
    expect(reasonText(`the carrier declines the change asked for on booking BK-3 (X no 45G1 (HC) left)${hand}`)).toMatch(/^承运人不同意订舱 BK-3 要求的变更（X no 45G1 \(HC\) left）：在这个订舱上登记“变更被拒”$/);
    expect(reasonText(`the carrier declines the change asked for on booking BK-3${hand}`)).toBe('承运人不同意订舱 BK-3 要求的变更：在这个订舱上登记“变更被拒”');
    // V2.201: a cancellation refused has its step; what came with it is said along
    const refused = '; record the refusal by hand (POST /v1/bookings/BK-3/cancellation-refused)';
    expect(reasonText(`the carrier declines the cancellation asked for on booking BK-3 (X gated in (2); ask later)${refused}`)).toBe('承运人不同意取消订舱 BK-3（X gated in (2); ask later）：在这个订舱上登记“取消被拒”，订舱回到要求取消以前的状态，舱位不变');
    expect(reasonText(`the carrier declines the cancellation asked for on booking BK-3${refused}, then replay the message: it confirms the booking`)).toContain('这条通知还确认了订舱，登记以后重放它');
    expect(reasonText('booking BK-3 waits for its cancellation, and the carrier confirms it (X rolled); settle the cancellation with the carrier and record what became of it first (POST /v1/bookings/BK-3/cancellation-confirmed or /cancellation-refused), then replay the message'))
      .toBe('订舱 BK-3 要求取消中，承运人又来了确认（X rolled）：先和承运人谈妥取消，在这个订舱上登记“取消确认”或“取消被拒”，再重放这条消息');
    expect(reasonText(`the carrier declines the change asked for on booking BK-3; the notification is of T1, before the request was sent (T2): it may answer an earlier one; what it confirms differs from capacity version 1 (leg 1: X)${hand}, and what differs (POST /v1/bookings/BK-3/carrier-change); the carrier also asks for an update: send it through the carrier's channel`))
      .toBe('承运人不同意订舱 BK-3 要求的变更：在这个订舱上登记“变更被拒”。这条通知比申请发出的时间早，可能答的是更早的一次，先核对时间。它确认的内容和现在的舱位也不一样，对照原文一并处理。承运人还要求改订舱申请，按承运人的渠道改好再发');
    expect(reasonText("the carrier asks for an update of the booking request: the HS code; send it through the carrier's channel; BOOK has no booking of carrier P-1 under booking number \"L\"")).toBe('承运人要求改订舱申请：the HS code。按承运人的渠道改好再发。订舱里找不到这一票');
    expect(reasonText("an event at CNSGH, another port in the country of the movement's port of loading CNSHG: if it is the same port, record it by hand on the movement; then dismiss the message")).toContain('事件写的港口 CNSGH 和这个作业的起运港 CNSHG 在同一个国家，代码不同');
    // the recheck's N5: what the carrier says may hold parentheses and semicolons, or be cut short
    expect(reasonText(`the carrier declines the change asked for on booking BK-3 (A no 45G1 (HC); B HS code missing)${hand}`)).toBe('承运人不同意订舱 BK-3 要求的变更（A no 45G1 (HC); B HS code missing）：在这个订舱上登记“变更被拒”');
    expect(reasonText(`the carrier declines the change asked for on booking BK-3 (A no 45G1 (HC); B HS code mis${hand}`)).toContain('（A no 45G1 (HC); B HS code mis）：在这个订舱上登记“变更被拒”');
    expect(reasonText("the carrier asks for an update of the booking request: X; send it through the carrier's channel; booking BK-9 is carrier line-2's, not this connection's carrier line-1")).toContain('这票订舱是别的承运人的');
    expect(reasonText(`cut-off LCO, which BOOK has no kind for; leg CNSHA-DEHAM's "30 Dec" is neither a date nor a date and time with its offset; ${dates}`)).toBe('承运人确认了订舱 BK-1，有的时间或截止种类系统认不了：对照原文，在这个订舱上手工登记确认');
    expect(reasonText("booking BK-3 waits for its cancellation, and the carrier states it RECEIVED (gated in already); the carrier may have declined the cancellation: compare what the carrier shows")).toBe('订舱 BK-3 要求取消中，承运人又说“已收到”（gated in already），可能是不同意取消：看承运人那边现在是什么状态，是的话在这个订舱上登记“取消被拒”');
    expect(reasonText(`booking BK-3 holds capacity version 1, and the carrier's confirmation differs (leg 1: CNSGH-DEHAM, in force CNSHG-DEHAM, which may be the same port under another code: if it is, dismiss the message): the carrier confirms booking number X; record it by hand as the carrier's change (POST /v1/bookings/BK-3/carrier-change)`)).toContain('是的话关闭这条消息');
    expect(reasonText("the port CNSHA is not looked up, the location data does not answer (reference: no such location in the current edition: no current edition of the location reference data): replay the message once it does")).toContain('过一会儿重放');
    expect(reasonText("an event at CNTSN, which is no port in the location data, and the movement's port of loading is CNTXG: if it is the same port, record it by hand on the container; then dismiss the message")).toContain('在这个箱上手工登记');
    // the second recheck's N8: a colon in the carrier's words; a confirmation without the booking while its cancellation waits
    expect(reasonText(`the carrier declines the change asked for on booking BK-3 (HS code: missing; vessel full)${hand}`)).toBe('承运人不同意订舱 BK-3 要求的变更（HS code: missing; vessel full）：在这个订舱上登记“变更被拒”');
    const waits = 'booking BK-3 waits for its cancellation, and the carrier confirms it';
    // recorded before V2.201, when BOOK had no refusal of a cancellation: what to do is told as it is done now
    const settle = '; BOOK records nothing of it until the cancellation is settled: settle it with the carrier, then dismiss the message';
    expect(reasonText(`${waits}${settle}`)).toBe('订舱 BK-3 要求取消中，承运人又来了确认：先和承运人谈妥取消，在这个订舱上登记“取消确认”或“取消被拒”，再重放这条消息');
    expect(reasonText('the carrier declines the cancellation asked for on booking BK-3 (loaded); BOOK has no step for a refused cancellation')).toBe('承运人不同意取消订舱 BK-3（loaded）：在这个订舱上登记“取消被拒”，订舱回到要求取消以前的状态，舱位不变');
    expect(reasonText(`${waits} (note: a (b); c)${settle}`)).toContain('承运人又来了确认（note: a (b); c）：');
    expect(reasonText(`${waits} (note: a): the carrier confirms booking number L, equipment 2x22G1, legs CNSHA-DEHAM${settle}`)).toContain('承运人又来了确认（note: a）：');
    expect(reasonText('the port CN SHA: reference: invalid location query: UNLOCODE code "CN SHA"')).toBe('港口代码 CN SHA 不对：问清是哪个港，手工登记，再关闭这条消息');
    expect(reasonText('a movement by BARGE, not by the ocean vessel: recorded only')).toBe('驳船运的一段，不是海船：只留底');
    // what a person is told to do is what the converter found, not only some sentence (V2.195's review, M1, L2)
    const confirms = 'the carrier confirms booking number LINU-3, equipment 2x22G1, legs CNSHA-DEHAM EVER GLORY 0123W ETD 2027-01-06T10:00:00Z';
    const differs = `booking BK-3 holds capacity version 1, and the carrier's confirmation differs (leg 1 departs): ${confirms}; record it by hand as `;
    const answer = reasonText(`${differs}the requested change's confirmation (POST /v1/bookings/BK-3/change-confirmed), or the carrier's change`);
    expect([answer?.includes('要求过变更'), answer?.includes('登记变更确认'), answer?.includes('不是的话登记承运人的变更')]).toEqual([true, true, true]);
    const own = reasonText(`${differs}the carrier's change (POST /v1/bookings/BK-3/carrier-change)`);
    expect([own?.includes('登记承运人的变更'), own?.includes('变更确认')]).toEqual([true, false]);
    expect(reasonText(`BOOK refused it on booking BK-2: book: BOOK_X_Y: line 1; ${confirms}; record the confirmation by hand (POST /v1/bookings/BK-2/confirmation)`)).toBe('承运人的确认没有记入订舱 BK-2：book: BOOK_X_Y: line 1。对照原文，在这个订舱上手工登记确认');
    expect(reasonText('BOOK refused it on booking BK-2: book: BOOK_X_Y: line 1')).toBe('订舱 BK-2 没有记入：book: BOOK_X_Y: line 1');
    expect(reasonText("booking BK-1 is CANCELLED already: the carrier's RECEIVED is recorded only")).toContain('现在是“已取消”');
    const closed = (n: number) => reasonText(`consolidation C-1 has ${n} closed air executions in PHY: the carrier's status is recorded by hand on the right one`);
    expect([closed(0)?.includes('关闭以后再重放'), closed(0)?.includes('分不清'), closed(2)?.includes('分不清')]).toEqual([true, false, true]);
    expect(reasonText('not a DCSA_TNT message: more than 200 events')).toContain('超过 200 个');
    // the bookings' states, as the enumerations name them
    const states = /\{Field: "book\.status", Values: \[\]EnumValue\{(.*?)\}\}\},/s.exec(readFileSync('../internal/bootstrap/enumerations.go', 'utf8'))![1]!;
    expect(Object.fromEntries([...`${states}}`.matchAll(/\{"([A-Z_]+)", "([^"]+)", "[^"]+"\}/g)].map((m) => [m[1], m[2]]))).toEqual(bookingStates);
    expect(inboundReasons.length).toBeGreaterThan(40);
  });
  it('a context’s refusal is told in its own Chinese', () => {
    expect(reasonText('SEA refused it: sea: SEA_INVALID_TRANSITION: container event')).toBe(`海运没有记入：${zhCN.errors.SEA_INVALID_TRANSITION}`);
    expect(reasonText('PHY refused it: something unnamed')).toBe('仓库没有记入：something unnamed');
  });
  it('names the record an event reached, with its page', () => {
    expect(targetOf('SEA container visit CV-1')).toMatchObject({ id: 'CV-1', to: '/container-visits/$id', grant: 'sea:Read' });
    expect(targetOf('EVT consolidation C-1')).toMatchObject({ params: { kind: 'consolidation', id: 'C-1' } });
    expect([targetOf('BOOK booking BK-1')?.label, targetOf('something else'), targetOf(undefined)]).toEqual([t.targets.booking, undefined, undefined]);
    // the words the converter writes
    const go = readdirSync('../internal/bootstrap').filter((f) => /^inbound.*\.go$/.test(f) && !f.endsWith('_test.go')).map((f) => readFileSync(`../internal/bootstrap/${f}`, 'utf8')).join('\n');
    const reached = [...go.matchAll(/(?:InboundApplied, |target = )"([^"]+ )" \+/g)].map((m) => m[1]!);
    expect(reached).toHaveLength(5);
    expect(reached.filter((r) => !targetOf(`${r}X`))).toEqual([]);
  });
  it('lists what waits for a person unless something else is asked for', () => {
    expect([messagesParams({}), messagesParams({ status: 'ALL' }), messagesParams({ status: 'DONE', connection: 'IC-1' })]).toEqual([{ status: 'TO_DO' }, {}, { status: 'DONE', connection_id: 'IC-1' }]);
  });
  it('a message number holds any printable characters, and never another path', () => {
    const replay = '/v1/inbound-messages/{connection_id}/{message_id}/replay';
    const at = (id: string) => `/v1/inbound-messages/IC-1/${encodeURIComponent(id)}/replay`;
    for (const id of ['M-1', 'EVT/2026/001', 'a:b&c+d=e', 'x%2Fy', '#1?', 'a\\b']) expect(matchesTemplate(at(id), replay), id).toBe(true);
    for (const id of ['../x', 'a/../b', '..', '/a', 'a//b', 'a/b c', 'a/中']) expect(matchesTemplate(at(id), replay), id).toBe(false);
    expect(matchesTemplate(`/v1/shipments/${encodeURIComponent('a/b')}/milestones`, '/v1/shipments/{shipment_id}/milestones')).toBe(false); // any other id stays without a slash
    // the to-do's address, as Go's url.PathEscape writes it
    expect(destinationOf('GET /v1/inbound-messages/IC-1/EVT%2F1&2+3')).toMatchObject({ kind: 'screen', href: '/inbound-messages?connection=IC-1&message=EVT%2F1%262%2B3' });
  });
});

describe('the pages', () => {
  let client: QueryClient;
  let permissions: string[];
  let answers: Record<string, unknown>;
  let sent: { url: string; body: Record<string, unknown>; ifMatch: string | null }[];
  let asked: string[];
  let reply: { status: number; body: unknown };
  let failing: string[];
  const named = ['org:ManageInboundConnections', 'org:ProposeOnboarding', 'org:ConfirmOnboarding', ...['fin', 'sea', 'phy', 'evt'].flatMap((m) => [`${m}:ConfigureSettings`, `${m}:ApproveSettings`]), 'sea:ReviewSettingsExceptions'];
  beforeEach(() => {
    permissions = [];
    answers = {
      '/v1/enumerations': { items: [
        { field: 'org.onboarding.state', values: [{ value: 'PROPOSED', zh: '等确认' }] }, { field: 'inbound.message.status', values: [{ value: 'TO_DO', zh: '等人处理' }, { value: 'DONE', zh: '已处理' }] },
        { field: 'inbound.format', values: [{ value: 'AIR_STATUS', zh: '空运状态' }] }, { field: 'inbound.event.outcome', values: [{ value: 'TO_DO', zh: '等人处理' }] }, { field: 'fin.settings.status', values: [{ value: 'PROPOSED', zh: '等批准' }] },
      ] },
      '/v1/onboarding-profiles': { items: profiles },
    };
    sent = [];
    asked = [];
    failing = [];
    leaving = undefined;
    reply = { status: 200, body: {} };
    params = {};
    search = {};
    navigate.mockClear();
    forgetUnresolved();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      const [path = '', query = ''] = url.split('?');
      const answer = (status: number, body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } }));
      if (init?.method === 'POST') {
        sent.push({ url: path, body: JSON.parse(String(init.body)) as Record<string, unknown>, ifMatch: new Headers(init.headers).get('If-Match') });
        return answer(reply.status, reply.body);
      }
      asked.push(`${path}?${query}`);
      if (path.endsWith('/v1/me')) return answer(200, { actor_id: 'me', permissions, named_actions: named });
      if (failing.some((f) => path.endsWith(f))) return answer(503, { status: 503, code: 'UNAVAILABLE' });
      const found = Object.entries(answers).find(([k]) => path.endsWith(k));
      return answer(200, found?.[1] ?? { items: [] });
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = (ui: ReactNode) => render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
  const open = async (button: string) => { fireEvent.click(await screen.findByRole('button', { name: button })); return within(await screen.findByRole('dialog')); };
  const press = (dialog: ReturnType<typeof within>, button: string) => fireEvent.click(dialog.getByRole('button', { name: button }));
  const type = (dialog: ReturnType<typeof within>, label: string, value: string) => fireEvent.change(dialog.getByLabelText(new RegExp(`^${label.replace(/[()（）]/g, '.')}`)), { target: { value } });

  const phy = {
    '/v1/phy-settings-catalogue': { items: [{ key: 'phy.P1', title_zh: '收货重量容差', scope_kinds: ['TENANT'], values: [{ id: 'STRICT', title_zh: '不许差' }, { id: 'TOLERANCE', title_zh: '允许差', param_unit: 'basis points of the planned weight', param_max: 10_000 }] }] },
    '/v1/phy-settings': { items: [{ key: 'phy.P1', value: 'TOLERANCE', param: 500, default: true }] },
    '/v1/phy-settings-changes': { items: [{ change_id: 'PS-1', status: 'PROPOSED', loosening: true, proposed_by: 'me', proposed_at: '2026-12-25T00:00:00Z', reason: '旺季', entries: [{ scope_kind: 'TENANT', key: 'phy.P1', value: 'TOLERANCE', param: 1000 }] }] },
  };

  it('PHY’s tolerance is proposed in per cent, and one’s own change is another person’s to approve', async () => {
    permissions = ['phy:Read', 'phy:ConfigureSettings', 'phy:ApproveSettings'];
    Object.assign(answers, phy);
    show(<PhySettingsPage />);
    await screen.findByText(s.rules.valueWith('允许差', '5%'));
    expect(screen.getByText(s.rules.ownWaits)).toBeTruthy();
    expect(screen.queryByRole('button', { name: s.rules.approveOf('PS-1') })).toBeNull();
    const dialog = await open(s.rules.propose);
    type(dialog, '收货重量容差', 'TOLERANCE');
    type(dialog, s.figure.of('收货重量容差', s.figure.percent), '2.5');
    type(dialog, zhCN.reason.label, '称不准要早发现');
    press(dialog, zhCN.command.submit);
    await waitFor(() => expect(sent).toMatchObject([{ url: expect.stringContaining('/v1/phy-settings-changes') as string, body: { entries: [{ scope_kind: 'TENANT', key: 'phy.P1', value: 'TOLERANCE', param: 250 }], reason: '称不准要早发现' } }]));
    expect(asked.some((x) => x.includes('impact') || x.includes('exceptions'))).toBe(false);
  });

  it('another person approves without a risk acknowledged, PHY keeps none', async () => {
    permissions = ['phy:Read', 'phy:ApproveSettings'];
    Object.assign(answers, phy, { '/v1/phy-settings-changes': { items: [{ ...phy['/v1/phy-settings-changes'].items[0], proposed_by: 'mia' }] } });
    show(<PhySettingsPage />);
    const dialog = await open(s.rules.approveOf('PS-1'));
    press(dialog, s.rules.approve);
    await waitFor(() => expect(sent).toMatchObject([{ url: expect.stringContaining('/PS-1/approve') as string, body: {} }]));
    expect(screen.queryByRole('button', { name: s.rules.propose })).toBeNull();
  });

  it('a time nobody set reads as not checked, never as 0', async () => {
    permissions = ['evt:Read'];
    Object.assign(answers, {
      '/v1/evt-settings-catalogue': { items: [{ key: 'evt.LeadVGM', title_zh: 'VGM 提前量', scope_kinds: ['TENANT'], values: [{ id: 'WITHIN', title_zh: '提前这么久检查', param_unit: 'minutes', param_max: 43_200 }, { id: 'OFF', title_zh: '不检查' }] }] },
      '/v1/evt-settings': { items: [{ key: 'evt.LeadVGM', value: 'OFF', param: null, default: true }] },
    });
    show(<EvtSettingsPage />);
    await screen.findByText('不检查');
    expect(screen.getByText(s.evt.fromDefault)).toBeTruthy();
    expect(screen.queryByText(/0 分钟/)).toBeNull();
    expect(screen.queryByRole('button', { name: s.rules.proposeGroup(s.evt.groups.lead.title) })).toBeNull();
  });

  it('SEA’s reviewer by name alone sees the self-approvals and nothing else', async () => {
    permissions = ['sea:ReviewSettingsExceptions'];
    show(<SeaSettingsPage />);
    await screen.findByText(s.exceptions.selfNone);
    const sea = asked.filter((x) => x.includes('/v1/sea-settings'));
    expect(sea.length).toBeGreaterThan(0);
    expect(sea.every((x) => x.includes('/v1/sea-settings-self-approvals'))).toBe(true);
    expect(screen.queryByRole('tab', { name: s.sea.tabs.rules })).toBeNull();
  });

  const consultant = ['org:ReadOnboarding', 'org:ProposeOnboarding', 'fin:ConfigureSettings', 'sea:ConfigureSettings'];
  const owner = ['org:ReadOnboarding', 'org:ConfirmOnboarding', 'fin:ApproveSettings', 'sea:ApproveSettings'];

  it('while an onboarding waits none is proposed, and it is a link', async () => {
    permissions = consultant;
    answers['/v1/onboardings'] = { items: [onboarding('PROPOSED')] };
    show(<OnboardingsPage />);
    await screen.findByText(o.waiting('OB-1'), { exact: false });
    expect(screen.getByRole('link', { name: o.open('OB-1') }).getAttribute('href')).toBe('/onboardings/OB-1');
    expect(screen.queryByRole('button', { name: o.propose.button })).toBeNull();
  });

  it('a proposal that reached only one module keeps the very command to send again', async () => {
    permissions = consultant;
    show(<OnboardingsPage />);
    const dialog = await open(o.propose.button);
    type(dialog, o.propose.profile, 'STRICT');
    type(dialog, o.propose.staff, '2');
    expect(dialog.getByText(o.propose.strictStaff)).toBeTruthy();
    type(dialog, o.propose.risk, '客户接受');
    reply = { status: 409, body: { status: 409, code: 'ONBOARDING_INCOMPLETE' } };
    press(dialog, zhCN.command.submit);
    await dialog.findByText(zhCN.errors.ONBOARDING_INCOMPLETE);
    reply = { status: 201, body: { onboarding_id: 'OB', state: 'PROPOSED' } };
    press(dialog, zhCN.command.resend);
    await waitFor(() => expect(navigate).toHaveBeenCalled());
    expect(sent).toHaveLength(2);
    expect(sent[1]).toEqual(sent[0]);
    expect(navigate).toHaveBeenCalledWith({ to: '/onboardings/$id', params: { id: sent[0]!.body.onboarding_id } });
  });

  it('a half done proposal kept to send again does not come back once its onboarding is withdrawn (L4)', async () => {
    permissions = consultant;
    show(<OnboardingsPage />);
    let dialog = await open(o.propose.button);
    type(dialog, o.propose.staff, '2');
    type(dialog, o.propose.risk, '客户接受');
    reply = { status: 409, body: { status: 409, code: 'ONBOARDING_INCOMPLETE' } };
    press(dialog, zhCN.command.submit);
    await dialog.findByText(zhCN.errors.ONBOARDING_INCOMPLETE);
    press(dialog, zhCN.command.cancel);
    // not in the list yet: the very command is offered again
    dialog = await open(o.propose.button);
    dialog.getByRole('button', { name: zhCN.command.resend });
    press(dialog, zhCN.command.cancel);
    answers['/v1/onboardings'] = { items: [{ ...onboarding('WITHDRAWN'), onboarding_id: sent[0]!.body.onboarding_id }] };
    await client.refetchQueries({ queryKey: ['onboardings'] });
    dialog = await open(o.propose.button);
    expect(dialog.queryByRole('button', { name: zhCN.command.resend })).toBeNull();
    dialog.getByRole('button', { name: zhCN.command.submit });
  });

  it('nothing is proposed or confirmed until the rules’ names are there, and a failure says so (L6)', async () => {
    permissions = consultant;
    failing = ['/v1/sea-settings-catalogue'];
    show(<OnboardingsPage />);
    const again = await screen.findByRole('button', { name: retry });
    expect(screen.queryByRole('button', { name: o.propose.button })).toBeNull();
    failing = [];
    fireEvent.click(again);
    await screen.findByRole('button', { name: o.propose.button });
    cleanup();
    client.clear();
    permissions = owner;
    params = { id: 'OB-1' };
    answers['/v1/onboardings/OB-1'] = onboarding('PROPOSED');
    failing = ['/v1/fin/settings-catalogue'];
    show(<OnboardingPage />);
    await screen.findByRole('button', { name: retry });
    expect(screen.queryByRole('button', { name: o.confirm.button })).toBeNull();
  });

  it('a change left by a withdrawn onboarding is withdrawn in the settings (L5)', async () => {
    permissions = ['sea:Read', 'sea:ConfigureSettings', 'org:ReadOnboarding'];
    const change = { change_id: 'onb-OB-1-sea', status: 'PROPOSED', held_for_onboarding: 'OB-1', proposed_by: 'mia', proposed_at: '2026-12-25T00:00:00Z', entries: [] };
    Object.assign(answers, { '/v1/sea-settings-changes': { items: [change] }, '/v1/onboardings': { items: [onboarding('PROPOSED')] } });
    show(<SeaSettingsPage />);
    await screen.findByText(s.rules.held('OB-1'));
    expect(screen.queryByRole('button', { name: s.rules.cancelOf('onb-OB-1-sea') })).toBeNull();
    // confirmed by half: completed there first, and withdrawn here only when that fails (the recheck's R2)
    answers['/v1/onboardings'] = { items: [onboarding('CONFIRMED', 'APPROVED', 'PROPOSED')] };
    await client.refetchQueries({ queryKey: ['onboardings'] });
    await screen.findByText(s.rules.heldHalf('OB-1'));
    expect(screen.queryByText(s.rules.heldOver('OB-1'))).toBeNull();
    answers['/v1/onboardings'] = { items: [onboarding('WITHDRAWN', 'APPROVED', 'PROPOSED')] };
    await client.refetchQueries({ queryKey: ['onboardings'] });
    await screen.findByText(s.rules.heldOver('OB-1'));
    const dialog = await open(s.rules.cancelOf('onb-OB-1-sea'));
    type(dialog, zhCN.reason.label, '开通已经撤回');
    press(dialog, s.rules.cancel);
    await waitFor(() => expect(sent).toMatchObject([{ url: expect.stringContaining('/v1/sea-settings-changes/onb-OB-1-sea/cancel') as string, body: { reason: '开通已经撤回' } }]));
  });

  it('a change’s effect names each container held now and who could release it, before and after (L9)', async () => {
    permissions = ['sea:Read'];
    Object.assign(answers, {
      '/v1/sea-settings-catalogue': { items: [{ key: 'sea.S1', title_zh: '矛盾时', scope_kinds: ['TENANT'], values: [{ id: 'WITH_REASON', title_zh: '写明原因' }, { id: 'SUPERVISOR_ONLY', title_zh: '只有主管' }] }] },
      '/v1/sea-settings-changes': { items: [{ change_id: 'SS-1', status: 'PROPOSED', proposed_by: 'mia', proposed_at: '2026-12-25T00:00:00Z', entries: [{ scope_kind: 'TENANT', key: 'sea.S1', value: 'WITH_REASON' }] }] },
      '/v1/sea-settings-changes/SS-1/impact': { change_id: 'SS-1', takes_effect: '2026-12-26T00:00:00Z', entities: [{ legal_entity_id: 'LE', from: 'SUPERVISOR_ONLY', to: 'WITH_REASON', conflicts: [{ movement_id: 'OM-1', visit_id: 'CV-1', container_number: 'CSQU3054383', fact_no: 2, release_before: 'SUPERVISOR', release_after: 'ANY_OPERATOR' }] }] },
    });
    show(<SeaSettingsPage />);
    fireEvent.click(await screen.findByRole('button', { name: s.rules.impactFor(s.rules.impact, 'SS-1') }));
    const table = within(await screen.findByRole('table', { name: s.sea.impact.conflicts('LE') }));
    const cells = table.getAllByRole('cell').map((x) => x.textContent);
    expect(cells).toEqual(['OM-1', 'CSQU3054383', s.sea.impact.fact(2), s.sea.impact.who.SUPERVISOR, s.sea.impact.who.ANY_OPERATOR]);
    expect(table.getByRole('link', { name: 'CSQU3054383' }).getAttribute('href')).toBe('/container-visits/CV-1');
    expect(screen.getByText('只有主管 → 写明原因')).toBeTruthy();
  });

  it('a plan that changed after the dialog opened is not confirmed', async () => {
    permissions = owner;
    params = { id: 'OB-1' };
    answers['/v1/onboardings/OB-1'] = onboarding('PROPOSED');
    show(<OnboardingPage />);
    const dialog = await open(o.confirm.button);
    type(dialog, o.confirm.copy, '客户接受：\n由一人复核');
    type(dialog, o.confirm.admin, 'boss');
    answers['/v1/onboardings/OB-1'] = { ...onboarding('PROPOSED'), plan_sha256: 'b'.repeat(64) };
    await client.refetchQueries({ queryKey: ['onboardings', 'OB-1'] });
    await dialog.findByText(o.confirm.changed);
    press(dialog, o.confirm.button);
    await waitFor(() => expect(dialog.getAllByText(o.confirm.changed)).toHaveLength(2));
    expect(sent).toEqual([]);
  });

  it('who confirmed completes a half done confirmation with what was recorded', async () => {
    permissions = owner;
    params = { id: 'OB-1' };
    answers['/v1/onboardings/OB-1'] = { ...onboarding('CONFIRMED', 'APPROVED', 'PROPOSED'), confirmed_by: 'me', confirmed_at: '2026-12-25T01:00:00Z', acknowledged_text: '客户接受：\n由一人复核', administrator_id: 'boss' };
    show(<OnboardingPage />);
    const dialog = await open(o.complete.button);
    press(dialog, o.complete.button);
    await waitFor(() => expect(sent).toMatchObject([{ url: expect.stringContaining('/v1/onboardings/OB-1/confirm') as string, body: { acknowledged_text: '客户接受：\n由一人复核', plan_sha256: 'a'.repeat(64), administrator_id: 'boss' } }]));
  });

  const connection = { connection_id: 'IC-1', name: '南航', format: 'AIR_STATUS', carrier_party_id: 'P-CZ', active: true, revision: 3, created_by: 'me', created_at: '2026-12-25T00:00:00Z', changed_by: 'me', changed_at: '2026-12-25T00:00:00Z' };

  it('a key is shown once, closes only when saved, and stays nowhere', async () => {
    permissions = ['org:Read', 'org:ManageInboundConnections'];
    answers['/v1/inbound-connections'] = { items: [connection] };
    const kept = vi.spyOn(Storage.prototype, 'setItem');
    const logged = [vi.spyOn(console, 'log'), vi.spyOn(console, 'error'), vi.spyOn(console, 'warn')];
    show(<ConnectionsPage />);
    const dialog = await open(c.rotateOf('南航'));
    reply = { status: 200, body: { ...connection, revision: 4, key: 'c2VjcmV0LWtleQ==' } };
    press(dialog, c.rotate);
    await screen.findByText('c2VjcmV0LWtleQ==');
    expect(sent).toMatchObject([{ url: expect.stringContaining('/v1/inbound-connections/IC-1/rotate-key') as string, ifMatch: '"3"' }]);
    const key = within(screen.getByRole('dialog'));
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(screen.getByText('c2VjcmV0LWtleQ==')).toBeTruthy();
    expect((key.getByRole('button', { name: zhCN.inbound.key.close }) as HTMLButtonElement).disabled).toBe(true);
    // neither the query cache, the storage, the address nor a log has it
    const cached = JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data)) + JSON.stringify(client.getMutationCache().getAll().map((x) => x.state));
    expect(cached).not.toContain('c2VjcmV0LWtleQ');
    expect(JSON.stringify([...kept.mock.calls, ...logged.flatMap((l) => l.mock.calls)]) + window.location.href + JSON.stringify(asked)).not.toContain('c2VjcmV0LWtleQ');
    // the browser's Back is held back too, and says why; the sign-in's own way out is not (V2.195's review, M2)
    const away = (pathname: string) => leaving!.shouldBlockFn({ current: { pathname: '/inbound-connections' }, next: { pathname }, action: 'REPLACE' });
    expect(key.queryByText(zhCN.inbound.key.held)).toBeNull();
    expect([away('/login'), away('/inbound-connections'), away('/parties/P-CZ'), leaving!.enableBeforeUnload()]).toEqual([false, false, true, true]);
    await key.findByText(zhCN.inbound.key.held);
    // and a list that cannot be read again does not hide it
    failing = ['/v1/inbound-connections'];
    await client.refetchQueries({ queryKey: ['inbound-connections'] });
    expect(screen.getByText('c2VjcmV0LWtleQ==')).toBeTruthy();
    failing = [];
    fireEvent.click(key.getByLabelText(zhCN.inbound.key.saved));
    expect([away('/parties/P-CZ'), leaving!.enableBeforeUnload()]).toEqual([false, false]);
    expect(key.queryByText(zhCN.inbound.key.held)).toBeNull();
    press(key, zhCN.inbound.key.close);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(document.body.innerHTML).not.toContain('c2VjcmV0LWtleQ');
    vi.restoreAllMocks();
  });

  it('an answer without its key says that the key has to be replaced', async () => {
    permissions = ['org:Read', 'org:ManageInboundConnections'];
    answers['/v1/inbound-connections'] = { items: [connection] };
    show(<ConnectionsPage />);
    const dialog = await open(c.rotateOf('南航'));
    reply = { status: 200, body: { ...connection, revision: 4 } };
    press(dialog, c.rotate);
    await screen.findByText(c.noKey('IC-1'));
    expect(screen.queryByText(zhCN.inbound.key.title)).toBeNull();
  });

  it('who may only read the connections and the messages changes neither', async () => {
    permissions = ['org:Read', 'evt:Read'];
    answers['/v1/inbound-connections'] = { items: [connection] };
    show(<ConnectionsPage />);
    await screen.findByText('南航');
    expect(screen.queryAllByRole('button').map((b) => b.textContent)).not.toContain(c.stop);
    expect(screen.queryByRole('button', { name: c.create })).toBeNull();
    cleanup();
    search = { connection: 'IC-1', message: 'M/1' };
    answers['/v1/inbound-messages/IC-1/M%2F1'] = { connection_id: 'IC-1', message_id: 'M/1', status: 'TO_DO', attempts: 1, storage_id: 'not-stored:abc', events: [{ event_no: 1, summary: '#1 DEP', outcome: 'TO_DO', reason: 'AIR has no movement under MAWB 784-1' }] };
    show(<MessagesPage />);
    await screen.findByText(t.notKept);
    expect(screen.getByText('空运里没有主运单 784-1：先登记主运单，再重放')).toBeTruthy();
    expect(screen.queryByRole('button', { name: t.replay })).toBeNull();
  });

  it('a message is replayed and dismissed, and one somebody else finished is neither', async () => {
    permissions = ['evt:Read', 'evt:ResolveInboundMessages'];
    search = { connection: 'IC-1', message: 'M/1' };
    const message = (status: string) => ({ connection_id: 'IC-1', message_id: 'M/1', status, attempts: 1, storage_id: 'not-stored:abc', events: [{ event_no: 1, outcome: status, reason: '' }] });
    answers['/v1/inbound-messages/IC-1/M%2F1'] = message('TO_DO');
    show(<MessagesPage />);
    let dialog = await open(t.replay);
    reply = { status: 200, body: { events: [{ event_no: 1, outcome: 'TO_DO' }, { event_no: 2, outcome: 'APPLIED' }] } };
    press(dialog, t.replay);
    await screen.findByText(t.replayed(2, 1));
    // one that no longer waits is not replayed: finished, or closed by somebody (L7)
    for (const [status, says] of [['DONE', t.already], ['DISMISSED', t.alreadyClosed]] as const) {
      dialog = await open(t.replay);
      reply = { status: 200, body: { duplicate: true, status, events: [{ event_no: 1, outcome: 'TO_DO' }] } };
      press(dialog, t.replay);
      await screen.findByText(says);
    }
    sent.splice(1);
    expect(sent).toMatchObject([{ url: expect.stringContaining('/v1/inbound-messages/IC-1/M%2F1/replay') as string }]);
    dialog = await open(t.dismiss);
    type(dialog, zhCN.reason.label, '字'.repeat(501));
    press(dialog, t.dismiss);
    await dialog.findByText(t.tooLong(500));
    answers['/v1/inbound-messages/IC-1/M%2F1'] = message('DONE');
    await client.refetchQueries({ queryKey: ['inbound-messages'] });
    await dialog.findByText(t.moved('已处理'));
    press(dialog, t.dismiss);
    expect(sent).toHaveLength(1);
    expect(asked.some((x) => x.includes('/v1/inbound-connections'))).toBe(false); // the names are ORG's to read
  });

  it('the messages come by pages (L8)', async () => {
    permissions = ['evt:Read'];
    const of = (id: string) => ({ connection_id: 'IC-1', message_id: id, status: 'TO_DO', attempts: 1, events: [] });
    answers['/v1/inbound-messages'] = { items: [of('M/2')], next: 'IC-1/M/2' };
    show(<MessagesPage />);
    await screen.findByText('M/2');
    answers['/v1/inbound-messages'] = { items: [of('M-1')] };
    fireEvent.click(screen.getByRole('button', { name: zhCN.table.loadMore }));
    await screen.findByText('M-1');
    expect(screen.getByText('M/2')).toBeTruthy();
    expect(asked.filter((x) => x.includes('/v1/inbound-messages')).at(-1)).toContain('limit=50&status=TO_DO&after=IC-1%2FM%2F2');
    expect(screen.queryByRole('button', { name: zhCN.table.loadMore })).toBeNull();
  });

  it('without the right nothing is asked', async () => {
    permissions = ['com:Read'];
    params = { id: 'OB-1' };
    show(<><PhySettingsPage /><EvtSettingsPage /><SeaSettingsPage /><OnboardingsPage /><OnboardingPage /><ConnectionsPage /><MessagesPage /></>);
    await waitFor(() => expect(screen.getAllByText(zhCN.errors.FORBIDDEN)).toHaveLength(7));
    expect(asked.filter((x) => /settings|onboarding|inbound/.test(x))).toEqual([]);
  });
});
