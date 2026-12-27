import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { requestNote, runReason } from '../i18n/compliance';
import { toCSV } from '../lib/csv';
import { forgetUnresolved } from '../components/CommandDialog';
import { MAX_ENTRIES, entriesOf, readList, rowsOf, textOf, tooLarge } from '../pages/compliance/list-file';
import { ScreeningPage } from '../pages/compliance/screening';
import { ScreeningCasePage } from '../pages/compliance/case';
import { ScreeningListPage } from '../pages/compliance/list';
import { ScreenNow } from '../pages/compliance/now';
import { caseSteps, highest, saysOf, subjectText, type ScreeningCase } from '../pages/compliance/shared';
import { PrivacyPage, keptRequest, openBody } from '../pages/privacy/requests';
import { PersonalDataRequestPage, copyBody, copyRows, placeText } from '../pages/privacy/request';
import { abroad, safeguardBody } from '../pages/privacy/transfers';
import { ContactsPanel, consentBody } from '../pages/master/address-book';
import { OrderPage } from '../pages/commercial/orders';

// 验收标准_阶段11_界面.md 二十七: a list's file read row by row, a case's state and who may take which step, the gate, a person's
// data kept nowhere but on the page, and nothing asked without the right.

let params: Record<string, string> = {};
let search: Record<string, unknown> = {};
const navigate = vi.fn();
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => navigate, useParams: () => params, useSearch: () => search, useBlocker: () => ({ status: 'idle' }),
  Link: ({ children, to, params: p, 'aria-label': label }: { children: ReactNode; to: string; params?: Record<string, string>; 'aria-label'?: string }) => <a href={to.replace('$id', p?.id ?? '')} aria-label={label}>{children}</a>,
}));

const s = zhCN.screening;
const p = zhCN.privacy;
const t = s.import;
const head = '名称,别名,证件号,国家,原文\n';

describe('a list’s file (3)', () => {
  it('reads quoted cells with commas, quotes and line breaks, and names the line a row starts on', () => {
    expect(rowsOf('a,"b,""c""\nd",e\r\n\r\nf,g').rows).toEqual([{ line: 1, cells: ['a', 'b,"c"\nd', 'e'] }, { line: 4, cells: ['f', 'g'] }]);
    expect(rowsOf('a\n"b,c\nd').unclosed).toBe(2);
    expect(entriesOf(`${head}"甲`).error).toBe(t.line(2, t.problems.quote));
  });
  it('takes the columns in any order, by their Chinese or English names, several values apart by a semicolon', () => {
    expect(entriesOf('\uFEFFcountry,NAME,别名\nus,Acme ,A;B；A;\n,乙,')).toEqual({ entries: [{ name: 'Acme', aliases: ['A', 'B'], country: 'US' }, { name: '乙' }], problems: [] });
  });
  it('names every wrong row by its line and what is wrong', () => {
    const wrong = `${head},x,,,\n${'长'.repeat(501)}\n甲,,,USA,\n乙,,,CN,\n丙,${'a;'.repeat(3)}${'b'.repeat(501)},,,\n丁,,${'9'.repeat(65)},,\n戊,,,,原文,多出来的\n己,${Array.from({ length: 51 }, (_, i) => `n${i}`).join(';')},,,`;
    const { entries, problems } = entriesOf(wrong);
    expect(entries.map((e) => e.name)).toEqual(['乙']);
    // V2.196's review, M4: a comma that should be in quotes has moved the rest, whether the last cell is blank or not
    expect(entriesOf(`${head}SMITH, JOHN,,,US,\n"SMITH, JOHN",,,US,`)).toEqual({ entries: [{ name: 'SMITH, JOHN', country: 'US' }], problems: [{ line: 2, what: t.problems.cells }] });
    // its recheck, N2: nor when the blank cells after it are left out, which hides that; a name alone has no comma to move it
    expect(entriesOf(`${head}SMITH, JOHN,,US\nSMITH, JOHN\nSMITH\n"SMITH, JOHN"`)).toEqual({ entries: [{ name: 'SMITH' }, { name: 'SMITH, JOHN' }], problems: [2, 3].map((line) => ({ line, what: t.problems.cells })) });
    // with one left out there are as many as in the head: the blank after the comma tells, unless the whole file is written so
    expect(entriesOf(`${head}SMITH, JOHN,,,US\n"SMITH, JOHN", ,,US,`)).toEqual({ entries: [{ name: 'SMITH, JOHN', country: 'US' }], problems: [{ line: 2, what: t.problems.space }] });
    expect(entriesOf('名称, 国家\nSMITH, US')).toEqual({ entries: [{ name: 'SMITH', country: 'US' }], problems: [] });
    // the second recheck, R1 and R2: one stray blank in the head does not turn that off; a text that begins with a blank is right
    expect(entriesOf('名称,别名, 国家\nSMITH, JOHN,').problems).toEqual([{ line: 2, what: t.problems.space }]);
    expect(entriesOf(`${head}甲,,,CN,"\u3000\u3000原文"`)).toEqual({ entries: [{ name: '甲', country: 'CN', raw: '原文' }], problems: [] });
    // L12: a spreadsheet's scientific notation has lost the number's end
    expect(entriesOf(`${head}甲,,9.13101E+17,,\n乙,,91310000X;1E+5,,\n丙,,E12-34,,`)).toEqual({ entries: [{ name: '丙', identifiers: ['E12-34'] }], problems: [2, 3].map((line) => ({ line, what: t.problems.idNumber })) });
    expect(problems).toEqual([[2, 'name'], [3, 'nameLong'], [4, 'country'], [6, 'aliasLong'], [7, 'idLong'], [8, 'cells'], [9, 'aliases']].map(([line, k]) => ({ line, what: t.problems[k as keyof typeof t.problems] })));
  });
  it('the sample reads as an entry; its name is last, so no comma out of quotes passes, and no blank cell is left out', () => {
    const sample = toCSV(t.columns, [t.sample]);
    expect(entriesOf(sample)).toEqual({ entries: [{ name: t.sample[4], aliases: ['Example Co Ltd', '示例'], identifiers: ['91310000XXXXXXXXXX'], country: 'CN', raw: '名单上的原文' }], problems: [] });
    expect(t.columns.at(-1)).toBe('名称');
    expect(entriesOf(`${t.columns.join(',')}\n,,CN,,SMITH,JOHN\nA,B,,CN,,甲\n,,CN,x,y,甲\n,,,,乙`)).toEqual({ entries: [{ name: '乙' }], problems: [2, 3, 4].map((line) => ({ line, what: t.problems.cells })) });
  });
  it('refuses a head without the name, an unknown or a double column, no rows, too many', () => {
    expect(entriesOf('别名\nx').error).toBe(t.noName);
    expect(entriesOf('名称,地址\nx,y').error).toBe(t.unknownColumn('地址'));
    expect(entriesOf('名称,name\nx,y').error).toBe(t.sameColumn('name'));
    expect([entriesOf('').error, entriesOf(head).error]).toEqual([t.empty, t.empty]);
    expect(entriesOf(`名称\n${'甲\n'.repeat(MAX_ENTRIES + 1)}`).error).toBe(t.tooMany(MAX_ENTRIES + 1));
    expect(entriesOf(`名称\n${'甲\n'.repeat(MAX_ENTRIES)}`).entries).toHaveLength(MAX_ENTRIES);
  });
  it('reads UTF-8 and GB18030, and no file that is not text; the digest is of the bytes as they are', async () => {
    expect(textOf(new Uint8Array([0xc3, 0xfb, 0xb3, 0xc6]))).toBe('名称');
    expect(textOf(new TextEncoder().encode('名称'))).toBe('名称');
    expect(textOf(new Uint8Array([0x50, 0x4b, 0x03, 0x04, 0x00, 0x00]))).toBeNull(); // an .xlsx
    const read = await readList({ arrayBuffer: () => Promise.resolve(new TextEncoder().encode('abc').buffer) } as unknown as Blob);
    expect(read).toMatchObject({ sha256: 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad', error: t.noName });
  });
  it('counts the body in bytes, as the API does', () => {
    expect([tooLarge({ raw: 'x'.repeat(8 << 20) }), tooLarge({ raw: '名'.repeat(6 << 20) })]).toEqual([false, true]);
  });
});

const run = (no: number, more: object = {}) => ({ no, at: `2026-12-2${no}T00:00:00Z`, name: 'ACME', by: 'worker', matches: [{ list_id: 'L-1', version: 1, entry_no: 7, entry_name: 'Acme Ltd', level: 'MEDIUM', on: 'name', holds: true }], ...more });
const held = (more: object = {}) => ({ case_id: 'SC-1', subject_kind: 'PARTY', subject_id: 'P-1', status: 'HELD', revision: 3, runs: [run(1)], decisions: [], ...more }) as unknown as ScreeningCase;
const high = [{ list_id: 'L-1', version: 1, entry_no: 7, level: 'HIGH', on: 'identifier', holds: true }];
const all = () => true;

describe('a case (1, 2)', () => {
  it('is released, reviewed by another, confirmed: each by its state and its person', () => {
    expect(caseSteps(held(), 'me', all)).toEqual({ release: true, review: false, confirm: true, why: '' });
    expect(caseSteps(held(), 'me', (x) => x === 'cus:ReadScreening')).toEqual({ release: false, review: false, confirm: false, why: '' });
    // the order's own operator neither releases nor reviews
    expect(caseSteps(held({ runs: [run(1, { operator: 'me' })] }), 'me', all)).toEqual({ release: false, review: false, confirm: true, why: s.case.ownOperator });
    const pending = held({ status: 'PENDING_REVIEW', decisions: [{ no: 1, run_no: 1, kind: 'RELEASE', by: 'cleo' }] });
    expect([caseSteps(pending, 'me', all), caseSteps(pending, 'cleo', all)]).toEqual([{ release: false, review: true, confirm: true, why: '' }, { release: false, review: false, confirm: true, why: s.case.ownRelease }]);
    for (const status of ['CONFIRMED_HIT', 'RELEASED', 'CLEAR', 'HINT']) expect(caseSteps(held({ status }), 'me', all), status).toEqual({ release: false, review: false, confirm: false, why: '' });
  });
  it('says what holds it, at which level', () => {
    expect([highest(held().runs![0]), highest(run(1, { matches: [...high, { level: 'LOW', holds: false }] }) as never), highest(undefined)]).toEqual(['MEDIUM', 'HIGH', '']);
    expect([saysOf(held()), saysOf(held({ runs: [run(1, { matches: high })] })), saysOf(held({ status: 'RELEASED' }))]).toEqual([s.case.say.HELD, s.case.say.HELD_HIGH, s.case.say.RELEASED]);
  });
  it('names an order’s own address by the order, the role and which address', () => {
    const name = (role: string) => (role === 'CONSIGNEE' ? '收货人' : role);
    expect(subjectText(held({ subject_kind: 'ORDER_ADDRESS', order_id: 'O-1', subject_id: 'O-1:CONSIGNEE:DELIVERY' }), name)).toBe('订单 O-1 上收货人的送货地址');
    expect(subjectText(held({ subject_kind: 'ORDER_ADDRESS', order_id: 'O-1', subject_id: 'strange' }), name)).toBe('strange');
  });
  it('the worker’s own reasons read in Chinese, a person’s as it is', () => {
    const own = [...readFileSync('../internal/bootstrap/evt_worker.go', 'utf8').matchAll(/w\.screens\.[^\n]*\n?[^\n]*?Reason: +"([^"]+)"/g)].map((m) => (m[1] === 'ORG: ' ? 'ORG: PartyLegalNameCorrected.v1' : m[1]!));
    expect(own).toHaveLength(6);
    expect(own.map(runReason).filter((x) => /[A-Za-z]/.test(x))).toEqual([]);
    expect(runReason('ORG 改了名称')).toBe('ORG 改了名称');
  });
});

describe('a person’s data (7 to 11)', () => {
  const x = { kind: 'ACCESS', reference: ' T-1 ', name: '', phone: '', email: '' };
  it('a request needs one of the name, the phone and the e-mail', () => {
    expect(openBody(x)).toBe(p.requests.open.least);
    expect(openBody({ ...x, phone: '123-456' })).toBe(p.requests.open.phoneShort);
    expect(openBody({ ...x, email: ' a@b.cn ' })).toEqual({ kind: 'ACCESS', requester_reference: 'T-1', email: 'a@b.cn' });
    // one whose result is unknown is kept without the person's details (V2.196's review, L4)
    const kept = keptRequest(openBody({ ...x, name: '王小明', phone: '13800001111' }) as Record<string, unknown>);
    expect(kept).toBe(p.requests.open.kept('T-1', '姓名、电话'));
    expect(kept).not.toMatch(/王小明|1380/);
    expect(openBody({ ...x, reference: '', name: 'x' })).toBe(zhCN.command.required(p.requests.open.reference));
  });
  it('a copy takes the places checked; one matched by a name alone only once said to be checked', () => {
    expect([copyBody([], [], false), copyBody([1, 2], [2], false), copyBody([1, 2], [2], true), copyBody([1], [], false)]).toEqual([p.request.copy.none, p.request.copy.sureNeeded, { hits: [1, 2] }, { hits: [1] }]);
    const hit = { no: 1, kind: 'ORDER_CONTACT', subject: 'O-1', item: 'SHIPPER' };
    const rows = copyRows({ items: [{ hit, versions: [{ version: 2, values: { name: '王', phone: '', purposes: ['BOOKING'] } }], note: 'nothing is kept now at this place: x' }] } as never, (h) => placeText(h, (r) => `<${r}>`), (_, v) => String(v));
    expect(rows).toEqual([[`订单 O-1 上<SHIPPER>的联系人`, '第 2 版', '姓名', '王', ''], [`订单 O-1 上<SHIPPER>的联系人`, '第 2 版', '用途', 'BOOKING', ''], [`订单 O-1 上<SHIPPER>的联系人`, '', '', '', requestNote('nothing is kept now at this place')]]);
  });
  it('every value a context gives for a copy has its Chinese name', () => {
    const items = ['../internal/contexts/com/personal_data.go', '../internal/contexts/org/personal_data.go', '../internal/bootstrap/personal_data.go']
      .flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/Values(?: =|:) map\[string\]any\{([^}]*)\}/g)].flatMap((m) => [...m[1]!.matchAll(/"([a-z_]+)":/g)].map((k) => k[1]!)));
    expect(items).toContain('source');
    expect(items.filter((k) => !(k in p.request.values))).toEqual([]);
  });
  it('the platform’s own notes read in Chinese, a person’s own as it is', () => {
    expect([requestNote('3 places found'), requestNote('300 places found; ORG, COM listed only their first 200: x'), requestNote('a copy of hits 1, 3'), requestNote('a copy of hits 1-140, 152 and 9 more'), requestNote('ORG: org: x failed'), requestNote('联系人已清除')])
      .toEqual(['找到 3 处', '找到 300 处；交易方资料、订单只列了前 200 处：缩小查找范围，另登记一个请求', '副本包括第 1、3 处', '副本包括第 1-140、152 处，还有 9 处没有写出来', '交易方资料没能读出来。副本里没有这一处，过一会儿再生成一次。', '联系人已清除']);
  });
  it('a consent names its notice and its evidence; a safeguard runs to the end of its last day, in China time', () => {
    const c = { basis: 'CUSTOMER', notice: ' 2026-01 ', provide: true, abroad: false, evidence: 'mail-1' };
    expect(consentBody(c)).toEqual({ consent: { basis: 'CUSTOMER', notice_version: '2026-01', provide_to_others: true, cross_border: false, evidence_ref: 'mail-1' } });
    expect(consentBody({ ...c, notice: '第一版' })).toBe(p.party.noticeWrong);
    expect(consentBody({ ...c, evidence: '' })).toBe(zhCN.command.required(zhCN.evidence.number));
    const g = { kind: 'CERTIFICATION', reference: 'R', from: '2026-01-01', until: '2026-12-31', evidence: 'DOC-1' };
    expect(safeguardBody('TS-1', g)).toEqual({ safeguard_id: 'TS-1', kind: 'CERTIFICATION', reference: 'R', validity: { from: '2025-12-31T16:00:00.000Z', until: '2026-12-31T16:00:00.000Z' }, evidence_ref: 'DOC-1' });
    expect(safeguardBody('TS-1', { ...g, until: '2025-12-31' })).toBe(p.transfers.untilBefore);
    expect(safeguardBody('TS-1', { ...g, until: '' })).toMatchObject({ validity: { from: '2025-12-31T16:00:00.000Z' } });
  });
  it('only the contacts given abroad count as given abroad', () => {
    expect(abroad({ contacts: [{ classification: 'CROSS_BORDER', status: 'INCLUDED' }, { classification: 'DOMESTIC', status: 'INCLUDED' }, { classification: 'CROSS_BORDER', status: 'OMITTED' }] } as never)).toHaveLength(1);
  });
});

describe('the pages', () => {
  let client: QueryClient;
  let permissions: string[];
  let answers: Record<string, unknown>;
  let etags: Record<string, string>;
  let sent: Array<{ url: string; body: Record<string, unknown>; ifMatch: string | null }>;
  let asked: string[];
  let reply: { status: number; body: unknown } | 'lost';
  const named = ['cus:ReadScreening', 'org:HandlePersonalDataRequests', 'com:EraseOrderContacts', 'org:RecordTransferSafeguard', 'doc:ReadProvisionRecords', 'org:ReadPartyContacts', 'org:ErasePartyContact', 'org:ReadContactAccessLog', 'com:ReadOrderContacts', 'com:ReadContactAccessLog'];
  beforeEach(() => {
    permissions = [];
    etags = {};
    answers = { '/v1/enumerations': { items: [{ field: 'com.contacts.state', values: [{ value: 'RESTRICTED', zh: '限制查看' }] }, { field: 'org.contact.consent', values: [{ value: 'CUSTOMER', zh: '客户承诺已取得' }] }, { field: 'org.contact.purpose', values: [{ value: 'BOOKING', zh: '订舱' }] }] } };
    sent = [];
    asked = [];
    reply = { status: 200, body: {} };
    params = {};
    search = {};
    navigate.mockClear();
    forgetUnresolved();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      const [path = '', query = ''] = url.split('?');
      const answer = (status: number, body: unknown, etag?: string) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json', ...(etag ? { ETag: etag } : {}) } }));
      if (init?.method === 'POST') {
        sent.push({ url: path.slice(path.indexOf('/v1/')), body: JSON.parse(String(init.body)) as Record<string, unknown>, ifMatch: new Headers(init.headers).get('If-Match') });
        return reply === 'lost' ? Promise.reject(new TypeError('network')) : answer(reply.status, reply.body);
      }
      asked.push(`${path.slice(path.indexOf('/v1/'))}?${query}`);
      if (path.endsWith('/v1/me')) return answer(200, { actor_id: 'me', permissions, named_actions: named });
      const found = Object.entries(answers).find(([k]) => path.endsWith(k));
      return answer(200, found?.[1] ?? { items: [] }, found && etags[found[0]]);
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = (ui: ReactNode) => render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
  const open = async (button: string) => { fireEvent.click(await screen.findByRole('button', { name: button })); return within(await screen.findByRole('dialog')); };
  const press = (dialog: ReturnType<typeof within>, button: string) => fireEvent.click(dialog.getByRole('button', { name: button }));
  const type = (dialog: ReturnType<typeof within>, label: string, value: string) => fireEvent.change(dialog.getByLabelText(new RegExp(`^${label}`)), { target: { value } });
  const reads = (prefix: string) => asked.filter((x) => x.startsWith(prefix));

  it('without the right nothing is asked; whom CUS serves sees whether the gate is on, not who is held', async () => {
    permissions = ['org:*', 'com:*', 'doc:*', 'cus:*'];
    show(<PrivacyPage />);
    await screen.findByText(zhCN.errors.FORBIDDEN);
    params = { id: 'X' };
    show(<ScreeningCasePage />);
    show(<ScreeningListPage />);
    show(<PersonalDataRequestPage />);
    await waitFor(() => expect(screen.getAllByText(zhCN.errors.FORBIDDEN)).toHaveLength(4));
    show(<ScreeningPage />);
    await screen.findByText(s.gate.never);
    expect(screen.queryByRole('tab', { name: s.tabs.held })).toBeNull();
    expect(reads('/v1/screening').map((x) => x.split('?')[0])).toEqual(['/v1/screening-gate']);
    expect([...reads('/v1/personal'), ...reads('/v1/contact'), ...reads('/v1/order')]).toEqual([]);
  });

  it('the gate opens without a reason and closes only with one', async () => {
    permissions = ['cus:ReadScreening', 'cus:Read', 'cus:ManageScreeningGate'];
    search = { tab: 'gate' };
    show(<ScreeningPage />);
    let dialog = await open(s.gate.enable);
    expect(dialog.getByRole('alert').textContent).toBe(s.gate.noList); // no list in force: nothing would be found
    press(dialog, s.gate.enable);
    await waitFor(() => expect(sent).toMatchObject([{ url: '/v1/screening-gate', body: { enabled: true } }]));
    cleanup();
    client.clear();
    answers['/v1/screening-gate'] = { enabled: true, versions: [{ version: 1, enabled: true, by: 'cleo', at: '2026-12-25T00:00:00Z' }] };
    show(<ScreeningPage />);
    dialog = await open(s.gate.disable);
    press(dialog, s.gate.disable);
    await dialog.findByText(zhCN.command.required(zhCN.reason.label));
    expect(sent).toHaveLength(1);
    type(dialog, zhCN.reason.label, '名单有误，先停一天');
    press(dialog, s.gate.disable);
    await waitFor(() => expect(sent[1]).toMatchObject({ body: { enabled: false, reason: '名单有误，先停一天' } }));
  });

  const officer = ['cus:Read', 'cus:ReadScreening', 'cus:ReleaseScreeningHold', 'cus:ReviewScreeningRelease', 'cus:ConfirmScreeningHit'];
  it('a hold is released at the revision seen; one screened again meanwhile is not', async () => {
    permissions = officer;
    params = { id: 'SC-1' };
    answers['/v1/screening-cases/SC-1'] = held({ runs: [run(1, { matches: high })] });
    etags['/v1/screening-cases/SC-1'] = '"3"';
    show(<ScreeningCasePage />);
    let dialog = await open(s.case.release.button);
    expect(dialog.getByText(s.case.release.high)).toBeTruthy();
    type(dialog, s.case.release.reason, '只是同名，不是一家');
    press(dialog, s.case.release.button);
    await dialog.findByText(zhCN.command.required(s.case.release.basis));
    type(dialog, s.case.release.basis, '信用代码不同');
    reply = { status: 200, body: { status: 'PENDING_REVIEW' } };
    press(dialog, s.case.release.button);
    await waitFor(() => expect(sent).toMatchObject([{ url: '/v1/screening-cases/SC-1/release', body: { reason: '只是同名，不是一家', basis: '信用代码不同' }, ifMatch: '"3"' }]));
    await screen.findByText(s.case.done.pending);

    dialog = await open(s.case.confirm.button);
    answers['/v1/screening-cases/SC-1'] = held({ revision: 4, runs: [run(1), run(2)] });
    await client.invalidateQueries({ queryKey: ['screening'] });
    await waitFor(() => expect(dialog.getAllByText(s.case.changed).length).toBeGreaterThan(0));
    type(dialog, s.case.confirm.reason, '就是名单上的');
    press(dialog, s.case.confirm.button);
    expect(sent).toHaveLength(1);
  });

  it('screened now: the cases it made, or that nothing changed since the last run', async () => {
    permissions = ['cus:ScreenSubjects', 'cus:ReadScreening'];
    show(<ScreenNow kind="party" id="P-1" />);
    let dialog = await open(s.now.button);
    type(dialog, s.now.reason, '刚改了名称');
    reply = { status: 200, body: { command_id: 'c', case_id: 'SC-9', cases: ['SC-9'] } };
    press(dialog, s.now.submit);
    expect((await screen.findByRole('link', { name: 'SC-9' })).getAttribute('href')).toBe('/screening-cases/SC-9');
    expect(sent).toMatchObject([{ url: '/v1/parties/P-1/screening', body: { reason: '刚改了名称' } }]);
    press(within(screen.getByRole('dialog')), zhCN.command.close);
    dialog = await open(s.now.button);
    type(dialog, s.now.reason, '再筛一次看看');
    reply = { status: 200, body: { command_id: 'd' } };
    press(dialog, s.now.submit);
    await screen.findByText(s.now.nothingNew);
    expect(screen.getByRole('link', { name: s.now.heldOnes }).getAttribute('href')).toBe('/screening');
  });

  it('those held as the API orders them, each with when its hold began', async () => {
    permissions = ['cus:ReadScreening', 'cus:Read'];
    answers['/v1/screening-cases/held'] = { items: [held({ subject_id: 'P-9', held_since: '2026-03-01T00:00:00Z', runs: [run(1), run(5)] }), held({ case_id: 'SC-2', subject_id: 'P-8', held_since: '2026-03-20T00:00:00Z', runs: [run(4)] })] };
    show(<ScreeningPage />);
    const rows = within(await screen.findByRole('table', { name: s.tabs.held })).getAllByRole('row');
    expect(rows.slice(1).map((r) => [within(r).getByText(/^P-/).textContent, r.querySelector('time')?.dateTime])).toEqual([['P-9', '2026-03-01T00:00:00Z'], ['P-8', '2026-03-20T00:00:00Z']]);
  });

  it('the importer does not make their own version active', async () => {
    permissions = ['cus:ReadScreening', 'cus:ImportScreeningList', 'cus:VerifyScreeningList'];
    params = { id: 'L-1' };
    const theirs = `${head}甲公司,Jia,,CN,\n乙公司\n`;
    const { sha256 } = await readList({ arrayBuffer: () => Promise.resolve(new TextEncoder().encode(theirs).buffer) } as unknown as Blob);
    const version = (by: string) => ({ list_id: 'L-1', title: '管控名单', kind: 'EXPORT_CONTROL', holds: true, versions: [{ version: 1, status: 'IMPORTED', entries: 2, source_url: 'https://x.example/a', sha256, imported_by: by, imported_at: '2026-12-25T00:00:00Z' }] });
    answers['/v1/screening-lists/L-1'] = version('me');
    show(<ScreeningListPage />);
    await screen.findByText(s.list.own);
    expect(screen.queryByRole('button', { name: s.list.verifyOf(1) })).toBeNull();
    cleanup();
    client.clear();
    answers['/v1/screening-lists/L-1'] = version('ivy');
    show(<ScreeningListPage />);
    // the entries as CUS keeps them, to check against the source, a page at a time and by a text
    answers['/v1/screening-lists/L-1/versions/1/entries'] = { items: [{ entry_no: 1, name: '甲公司', aliases: ['Jia'], country: 'CN' }], next: '1' };
    fireEvent.click(await screen.findByRole('button', { name: s.list.entries.seeOf(1) }));
    await screen.findByText('甲公司');
    fireEvent.change(screen.getByLabelText(s.list.entries.text), { target: { value: ' jia ' } });
    fireEvent.click(screen.getByRole('button', { name: zhCN.lists.filter }));
    await waitFor(() => expect(reads('/v1/screening-lists/L-1/versions/1/entries').map((x) => x.split('?')[1])).toEqual(['limit=50', 'limit=50&text=jia']));
    fireEvent.click(screen.getByRole('tab', { name: s.list.tabs }));
    const dialog = await open(s.list.verifyOf(1));
    // another file than the importer's stops the dialog; theirs does not
    const choose = (text: string) => fireEvent.change(dialog.getByLabelText(new RegExp(`^${s.list.check}`)), { target: { files: [{ arrayBuffer: () => Promise.resolve(new TextEncoder().encode(text).buffer) }] } });
    choose(`${head}甲公司\n`);
    await dialog.findByText(s.list.differs);
    press(dialog, s.list.verify);
    expect(sent).toEqual([]);
    choose(theirs);
    await dialog.findByText(s.list.same(2));
    press(dialog, s.list.verify);
    await waitFor(() => expect(sent).toMatchObject([{ url: '/v1/screening-lists/L-1/versions/1/verify', body: {} }]));
  });

  it('a list with a wrong row is not sent; a right one is, with its digest; one of unknown result is kept without its entries shown', async () => {
    permissions = ['cus:ReadScreening', 'cus:ImportScreeningList'];
    search = { tab: 'lists' };
    answers['/v1/enumerations'] = { items: [{ field: 'cus.screening.list_kind', values: [{ value: 'EXPORT_CONTROL', zh: '出口管制' }] }] };
    show(<ScreeningPage />);
    const dialog = await open(s.lists.import);
    const file = (text: string) => ({ name: 'l.csv', arrayBuffer: () => Promise.resolve(new TextEncoder().encode(text).buffer) });
    const choose = (text: string) => fireEvent.change(dialog.getByLabelText(new RegExp(`^${t.file}`)), { target: { files: [file(text)] } });
    type(dialog, t.id, 'cn-ec');
    type(dialog, t.kind, 'EXPORT_CONTROL');
    type(dialog, t.name, '出口管制管控名单');
    type(dialog, t.source, 'https://x.example/list');
    choose(`${head}甲\n,没有名称,,,\n`);
    await dialog.findByText(t.line(3, t.problems.name));
    press(dialog, t.submit);
    expect(sent).toEqual([]);
    choose(`${head}甲公司,Jia,,CN,\n`);
    await dialog.findByText('甲公司');
    reply = 'lost';
    press(dialog, t.submit);
    await waitFor(() => expect(sent).toMatchObject([{ url: '/v1/screening-lists/cn-ec/versions', body: { kind: 'EXPORT_CONTROL', title: '出口管制管控名单', source_url: 'https://x.example/list', entries: [{ name: '甲公司', aliases: ['Jia'], country: 'CN' }] } }]));
    expect(sent[0]!.body.sha256).toMatch(/^[0-9a-f]{64}$/);
    await screen.findByText(t.kept('出口管制管控名单', 1), {}, { timeout: 15_000 }); // after the resends
    expect(screen.queryByText(/jia/i, { selector: 'pre' })).toBeNull();
    // left and opened again, with no number typed yet: the same command is offered (V2.196's review, L5)
    press(dialog, zhCN.command.cancel);
    reply = { status: 200, body: { version: 1 } };
    const again = await open(s.lists.import);
    expect(again.getByText(t.kept('出口管制管控名单', 1))).toBeTruthy();
    press(again, zhCN.command.resend);
    await screen.findByText(t.done(1));
    expect(sent.at(-1)).toEqual(sent[0]);
  }, 20_000);

  const request = { request_id: 'PR-1', kind: 'ACCESS', status: 'OPEN', requester_reference: 'T-9', looked_for: ['name'], opened_by: 'pia', opened_at: '2026-12-25T00:00:00Z', to_check: [2], events: [],
    hits: [{ no: 1, kind: 'PARTY_CONTACT', subject: 'P-1', item: 'C-1', matched: ['email'], versions: [1] }, { no: 2, kind: 'ORDER_CONTACT', subject: 'O-1', item: 'SHIPPER', matched: ['name'], versions: [1] }] };
  it('a copy is on the page only: not in the query cache, the storage or the address, and gone with the page', async () => {
    permissions = ['org:HandlePersonalDataRequests'];
    params = { id: 'PR-1' };
    answers['/v1/personal-data-requests/PR-1'] = request;
    const page = show(<PersonalDataRequestPage />);
    fireEvent.click(await screen.findByRole('checkbox', { name: p.request.choose(1) }));
    fireEvent.click(screen.getByRole('checkbox', { name: p.request.choose(2) }));
    const dialog = await open(p.request.copy.button);
    press(dialog, p.request.copy.button);
    expect((await dialog.findAllByText(p.request.copy.sureNeeded)).length).toBeGreaterThan(0);
    expect(sent).toEqual([]);
    fireEvent.click(dialog.getByRole('checkbox', { name: p.request.copy.sure }));
    reply = { status: 200, body: { request_id: 'PR-1', items: [{ hit: request.hits[0], versions: [{ version: 1, values: { name: '王小明', phone: '13800001111', source: 'ORG' } }] }, { hit: request.hits[1], versions: [], note: 'COM: com: connection refused' }] } };
    press(dialog, p.request.copy.button);
    await screen.findByText('王小明');
    // the error of a place not read is under 技术细节, never in the copy's table (which is what the file is made of)
    expect(within(screen.getByRole('table', { name: p.request.copy.shown })).queryByText(/connection/)).toBeNull();
    expect(screen.getByText('COM: com: connection refused').closest('details')).toBeTruthy();
    expect(sent).toMatchObject([{ url: '/v1/personal-data-requests/PR-1/copy', body: { hits: [1, 2] } }]);
    expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data))).not.toContain('王小明');
    expect(JSON.stringify([{ ...localStorage }, { ...sessionStorage }, window.location.href])).not.toContain('王小明');
    page.unmount();
    show(<PersonalDataRequestPage />);
    await screen.findByRole('checkbox', { name: p.request.choose(1) });
    expect(screen.queryByText('王小明')).toBeNull();
  });

  it('a closed request is only read', async () => {
    permissions = ['org:HandlePersonalDataRequests'];
    params = { id: 'PR-1' };
    answers['/v1/personal-data-requests/PR-1'] = { ...request, status: 'CLOSED', closed_by: 'pia', closed_at: '2026-12-26T00:00:00Z', outcome: 'COM: 联系人已清除，已答复',
      events: [{ event_no: 1, kind: 'OPENED', note: '3 places found', actor_id: 'pia' }, { event_no: 2, kind: 'CLOSED', note: 'COM: 联系人已清除，已答复', actor_id: 'pia' }] };
    show(<PersonalDataRequestPage />);
    await screen.findByText('COM: 联系人已清除，已答复');
    expect(screen.queryAllByRole('checkbox')).toEqual([]);
    for (const b of [p.request.copy.button, p.request.notes.button, p.request.close.button]) expect(screen.queryByRole('button', { name: b })).toBeNull();
    // the outcome is a person's own words, though it begins as the platform's note of a failure does (the recheck of V2.196, N3)
    fireEvent.click(screen.getByRole('tab', { name: p.request.tabs.log }));
    const log = within(await screen.findByRole('table', { name: p.request.tabs.log }));
    expect(log.getByText('COM: 联系人已清除，已答复')).toBeTruthy();
    expect(log.getByText(requestNote('3 places found'))).toBeTruthy();
  });

  it('a contact no longer used still takes a consent and is erased; an erased one has no buttons', async () => {
    permissions = ['org:Read', 'org:ReadPartyContacts', 'org:RecordContactConsent', 'org:ErasePartyContact', 'org:DeactivatePartyContact'];
    const contact = (id: string, name: string, status: string) => ({ contact_id: id, name, status, revision: 1, purposes: [], versions: [] });
    answers['/contacts'] = { party_id: 'P-1', revision: 5, contacts: [contact('C-1', '甲', 'ACTIVE'), contact('C-2', '乙', 'INACTIVE'), contact('C-3', '', 'ERASED')] };
    etags['/contacts'] = '"5"';
    show(<ContactsPanel partyId="P-1" />);
    await screen.findByRole('option', { name: '订舱' });
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'BOOKING' } });
    const dialog = await open(p.party.eraseOf('乙'));
    expect(screen.queryAllByRole('button', { name: zhCN.contacts.deactivate, hidden: true })).toHaveLength(1);
    expect(screen.queryAllByRole('button', { name: /^清除/, hidden: true }).length).toBe(3); // the two and the dialog's
    type(dialog, zhCN.reason.label, '本人要求');
    press(dialog, p.party.erase);
    await waitFor(() => expect(sent).toMatchObject([{ url: '/v1/parties/P-1/contacts/C-2/erase', body: { reason: '本人要求' }, ifMatch: '"5"' }]));
  });

  it('an order’s contacts are erased only once they were kept long enough', async () => {
    permissions = ['com:Read', 'com:EraseOrderContacts'];
    params = { id: 'O-1' };
    search = { tab: 'parties' };
    const parties = (until: string) => ({ order_id: 'O-1', revision: 2, parties: [], contacts: { state: 'RESTRICTED', retained_until: until } });
    answers['/v1/orders/O-1/parties'] = parties('2099-01-01T00:00:00Z');
    answers['/v1/orders/O-1'] = { order_id: 'O-1', status: 'CLOSED', revision: 2 };
    show(<OrderPage />);
    await screen.findByText(/限制查看/);
    expect(screen.queryByRole('button', { name: p.order.erase })).toBeNull();
    cleanup();
    client.clear();
    answers['/v1/orders/O-1/parties'] = parties('2026-01-01T00:00:00Z');
    show(<OrderPage />);
    const dialog = await open(p.order.erase);
    press(dialog, p.due.erase);
    await waitFor(() => expect(sent).toMatchObject([{ url: '/v1/orders/O-1/erase-contacts', body: {} }]));
  });
});
