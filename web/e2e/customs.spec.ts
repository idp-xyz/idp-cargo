import { expect, test, type Browser, type Locator, type Page } from '@playwright/test';
import { Ground, axe, booked, consolidation, departs, dialog, field, flightOf, forwarder, hours, house, proof, received, signedIn, tendered } from './ground';

// V2.192 (验收标准_阶段11_界面.md 二十三 19): the customs cases, the house manifests and the cargo releases, in a tenant of its
// own (TENANT_CUSTOMS) the worker serves: it drafts the manifests on DOC's events and checks the releases under an
// authorization again on CUS's. The ground through the API: C-C1 with HC1 flown and its HAWB issued; C-C2 with HC2 and
// HC3 flown, HC3's HAWB approved. Then through the UI: the filing capabilities; HC1's case, its entrustment and documents, its
// declaration from what it lacks to the broker's signature; its release case stopped by customs; customs' acceptance and
// release, checked by another person; the release authorized and sent; an inspection taking the evidence back, the agent's
// report that the cargo is out, the authorization revoked late; released again and that receipt disputed; the declaration returned, its next version
// accepted; HC3's manifest filed, changed after its time limit with an application, returned; HC2, which the exporter
// files; those who only read; axe on every page.

const tenant = process.env.TENANT_CUSTOMS ?? '';
test.skip(!tenant, 'TENANT_CUSTOMS names a tenant of its own, made here, that the worker serves');
test.describe.configure({ mode: 'serial' });
test.use({ actionTimeout: 15_000 }); // a button that is not there fails here, not at the test's own limit

const docHC1 = '/v1/documents/DOC-HC1';
const docHC3 = '/v1/documents/DOC-HC3';

test('the ground: HC1 flown, its HAWB issued; HC3’s HAWB approved; a broker, a transmitter and a destination agent', async ({ request }) => {
  test.setTimeout(180_000);
  const g = new Ground(request, tenant);
  await forwarder(g);
  // the codes and the telephone a HAWB and a manifest need, before the orders take them
  await g.post('admin', '/v1/parties/shipper-co/identifiers', '/v1/parties/shipper-co', { type: 'CN_USCC', country: 'CN', value: '91350100M000100Y43', evidence_ref: 'national enterprise credit system' });
  await g.post('admin', '/v1/parties/consignee-us/identifiers', '/v1/parties/consignee-us', { type: 'REGISTRATION', country: 'US', value: 'NY-1234567', evidence_ref: 'New York registry' });
  const hq = (await g.get('/v1/parties/shipper-co/addresses/HQ')).body;
  const address: Record<string, unknown> = { phone: '+86 21 5555 0101' };
  for (const k of ['short_code', 'purposes', 'name', 'lines', 'city', 'region', 'postcode', 'country_code']) if (hq[k]) address[k] = hq[k];
  await g.post('ops', '/v1/parties/shipper-co/addresses/HQ/change', '/v1/parties/shipper-co/addresses', { address, reason: 'the office’s phone' });
  for (const [id, name, country, role, code] of [['broker-cb', '上海报关有限公司', 'CN', 'CUSTOMS_BROKER', '3101980001'], ['trans-hm', '上海舱单传输有限公司', 'CN', 'MANIFEST_TRANSMITTER', '3101980002'], ['agent-us', 'New York Forwarding Agent Inc', 'US', 'OVERSEAS_AGENT', '']] as const) {
    await g.post('admin', '/v1/parties', '', { party_id: id, legal_name: name, country_code: country, occurred_at: hours(0) });
    await g.post('admin', `/v1/parties/${id}/activate`, '"1"', { evidence_ref: 'registry extract', occurred_at: hours(0) });
    if (code) await g.post('admin', `/v1/parties/${id}/identifiers`, `/v1/parties/${id}`, { type: 'CN_CUSTOMS', country: 'CN', value: code, evidence_ref: '海关备案' });
    await g.post('admin', `/v1/parties/${id}/roles`, `/v1/parties/${id}`, { legal_entity_id: 'LE', role_code: role, valid_from: hours(-1), evidence_ref: 'agreement', occurred_at: hours(0) });
  }
  await house(g, 'HC1', 'party-a', 6, 300, 42);
  await house(g, 'HC2', 'party-b', 4, 200, 42);
  await house(g, 'HC3', 'party-b', 5, 250, 42);
  await house(g, 'HC4', 'party-b', 2, 100, 42); // on no flight yet, its case still to open
  for (const id of ['HC1', 'HC4']) await g.post('ops', `/v1/orders/O-${id}/export-customs`, `/v1/orders/O-${id}`, { arrangement: 'BROKER', broker_party_id: 'broker-cb', occurred_at: hours(2) });
  await consolidation(g, 'C-C1', departs);
  await consolidation(g, 'C-C2', departs);
  await booked(g, 'BK-C1', 'C-C1', 'AM-C1', 'MU587', '781-12345675', departs, 6, 300);
  await booked(g, 'BK-C2', 'C-C2', 'AM-C2', 'MU589', '781-23456786', departs, 9, 450);
  for (const [i, [consol, id]] of [['C-C1', 'HC1'], ['C-C2', 'HC2'], ['C-C2', 'HC3']].entries()) {
    const op = await g.post('ops', '/v1/operations/attach-house', '', { consolidation_id: consol, shipment_id: id, house_bill: `SHA000050${i + 1}`, occurred_at: hours(11) });
    expect(op.state, id).toBe('DONE');
  }
  for (const [n, flight, pieces, cartons] of [[1, 'MU587', 6, [['HC1', 6, 300, 1_800_000]]], [2, 'MU589', 9, [['HC2', 4, 200, 1_200_000], ['HC3', 5, 250, 1_500_000]]]] as const) {
    await received(g, `C-C${n}`, cartons);
    await tendered(g, `C-C${n}`, `X-C${n}`, cartons);
    await g.post('ops', `/v1/load-executions/X-C${n}/carrier-evidence`, `/v1/load-executions/X-C${n}`, { fact: 'DEPARTED', pieces, transport: flightOf(flight, departs), evidence: proof('MU-CARGO', `FSU-DEPARTED-${n}`, 20), occurred_at: hours(20) });
    for (const [id] of cartons) {
      await g.post('ops', `/v1/shipments/${id}/load-evidence`, `/v1/shipments/${id}`, { occurred_at: hours(21) });
      await g.post('ops', `/v1/air-movements/AM-C${n}/house-waybills/${id}/refresh`, `/v1/air-movements/AM-C${n}`, { occurred_at: hours(21) }, 'AIR_NOTHING_TO_REFRESH');
    }
  }
  for (const am of ['AM-C1', 'AM-C2']) await g.post('ops', `/v1/air-movements/${am}/finalize-doc-facts`, `/v1/air-movements/${am}`, { occurred_at: hours(22) });
  await g.post('docs', '/v1/issuance-authorities', '', { authority_id: 'AUTH-HAWB', legal_entity_id: 'LE', kind: 'HAWB', issue_place: 'CNPVG', qualification: 'HAWB authority', validity: { from: hours(0), until: null }, evidence_ref: 'contracts/AUTH-HAWB', occurred_at: hours(22) });
  for (const [doc, am, id] of [['DOC-HC1', 'AM-C1', 'HC1'], ['DOC-HC3', 'AM-C2', 'HC3']]) {
    await g.post('docs', '/v1/documents', '', { document_id: doc, kind: 'HAWB', movement_id: am, shipment_id: id, payment_indicator: 'PREPAID', occurred_at: hours(23) });
    await g.post('dan:docs', `/v1/documents/${doc}/approve`, `/v1/documents/${doc}`, { occurred_at: hours(23) });
  }
  await g.post('docs', '/v1/orders/O-HC1/party-locks', '/v1/orders/O-HC1', { holder_id: 'DOC-HC1', occurred_at: hours(23) });
  await g.post('lee:docs+finance-manager', `${docHC1}/issue`, docHC1, { credit_override_reason: 'the controller approved the credit', occurred_at: hours(24) });
  // an air house manifest's time limit is the tenant's own figure: four hours before the departure
  await g.post('lee:ops-supervisor', '/v1/evt-settings-changes', '', { change_id: 'HM-1', reason: 'the airline’s figure', entries: [{ scope_kind: 'TENANT', key: 'evt.HouseManifestAirLimit', value: 'AHEAD', param: 240 }] });
  console.log('walk: the ground laid through the API: HC1 flown on C-C1, HAWB SHA0000501 issued; HC2 and HC3 flown on C-C2, HC3’s HAWB SHA0000503 approved; O-HC1 and O-HC4 name broker-cb; a house manifest is due 4 h before the departure');
});

// --- the walk, through the UI ---

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
const submit = (page: Page, name = '提交') => dialog(page).getByRole('button', { name, exact: true }).click();
const table = (page: Page, name: string) => page.getByRole('table', { name, exact: true });
const row = (page: Page, name: string, text: string | RegExp) => table(page, name).getByRole('row').filter({ hasText: text });
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const said = (page: Page, text: string) => expect(page.getByRole('status').filter({ hasText: text }).first()).toBeVisible();
const alert = (page: Page, text: string) => expect(dialog(page).getByRole('alert').filter({ hasText: text })).toBeVisible();
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true }).click();
/** The page's own title and its states. */
const heading = (page: Page, text: string) => expect(page.getByRole('heading', { level: 1 })).toContainText(text);
const badge = (page: Page, text: string) => expect(page.getByText(text, { exact: true }).first()).toBeVisible();

const paper = (name: string) => ({ name: `${name}.pdf`, mimeType: 'application/pdf', buffer: Buffer.from(`%PDF-1.4 ${name} ${tenant}`) });
/** A file chosen for a command, stored before it is sent. */
async function attach(page: Page, label: string, name: string) {
  await field(page, label).setInputFiles(paper(name));
  await expect(dialog(page).getByText(/已存：/)).toBeVisible();
}
/** China time to the second, as a paper of customs states it: later than all this walk did before. */
async function customsTime(page: Page): Promise<string> {
  await page.waitForTimeout(1100);
  return new Date(Date.now() + 8 * 3_600_000).toISOString().slice(0, 19);
}
interface ReceiptOf {
  kind: string;
  message: string;
  number: string;
  numberLabel?: string;
  declaration?: string;
  reason?: string;
  source?: string;
  /** the version handed over it answers, where several were */
  version?: number;
  at?: string;
}
async function receipt(page: Page, r: ReceiptOf) {
  await button(page, '记回执').click();
  if (r.version) await field(page, '对应的交接').selectOption({ value: (await field(page, '对应的交接').getByRole('option').filter({ hasText: `第 ${r.version} 版` }).getAttribute('value'))! });
  if (r.source) await field(page, '来源').selectOption(r.source);
  await field(page, '种类').selectOption(r.kind);
  await field(page, '来源编号').fill(r.message);
  await field(page, '海关时间').fill(r.at ?? await customsTime(page));
  await field(page, r.numberLabel ?? '提运单号').fill(r.number);
  if (r.declaration) await field(page, '海关编号').fill(r.declaration);
  if (r.reason) await field(page, '海关写的原因').fill(r.reason);
  await attach(page, '回执文件', r.message);
}
/** The receipt of one message, among those of a page. */
const receiptRow = (page: Page, message: string) => row(page, '回执', message);
async function verify(page: Page, message: string) {
  await receiptRow(page, message).getByRole('button', { name: /^核对 / }).click();
  await submit(page, '核对');
  await said(page, '回执已核对');
}
async function downloads(page: Page, from: Locator, name: RegExp) {
  const [file] = await Promise.all([page.waitForEvent('download'), from.click()]);
  expect(file.suggestedFilename()).toMatch(name);
}

const HAWB = 'SHA0000501';
let caseHC1 = '';
let declaration = '';
let billNo = '';
let releaseHC1 = '';
const idOf = (page: Page) => decodeURIComponent(new URL(page.url()).pathname.split('/').pop()!);

test('the capabilities: LE’s export declarations through broker-cb, its house manifests through trans-hm; the documents staff only read them', async ({ browser }) => {
  const admin = await as(browser, 'ada-1', 'admin');
  await admin.goto('/filing-capabilities');
  await expect(admin.getByText('还没有登记，按 L0')).toBeVisible();
  await axe(admin, 'filing capabilities, none');
  await button(admin, '登记新的一版').click();
  await submit(admin);
  await alert(admin, '报关行');
  const first = dialog(admin).getByRole('group', { name: '第 1 家' });
  await first.getByLabel('报关行', { exact: true }).selectOption('broker-cb');
  await first.getByLabel('有效期起', { exact: true }).fill('2026-01-01T00:00');
  await submit(admin);
  await alert(admin, '凭证'); // a registration's evidence is asked before sending
  await attach(admin, '备案凭证', 'broker-cb-registration');
  await field(admin, '原因').fill('与报关行签了代理协议');
  await axe(admin, 'record a capability');
  await submit(admin);
  await said(admin, '新的一版已生效');
  await expect(row(admin, '报关行', 'broker-cb')).toContainText('3101980001');
  await axe(admin, 'filing capabilities');
  await downloads(admin, row(admin, '报关行', 'broker-cb').getByRole('button', { name: '下载凭证' }), /\.pdf$/);
  await admin.getByLabel('申报种类').selectOption('HOUSE_MANIFEST');
  await expect(admin.getByText('还没有登记，按 L0')).toBeVisible();
  await button(admin, '登记新的一版').click();
  await dialog(admin).getByRole('group', { name: '第 1 家' }).getByLabel('舱单传输人', { exact: true }).selectOption('trans-hm');
  await field(admin, '有效期起').fill('2026-01-01T00:00');
  await field(admin, '没有文件时，写凭证在哪里').fill('舱单传输人备案 2026-001');
  await field(admin, '原因').fill('与舱单传输人签了协议');
  await submit(admin);
  await said(admin, '新的一版已生效');
  await expect(row(admin, '舱单传输人', 'trans-hm')).toContainText('舱单传输人备案 2026-001');
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/filing-capabilities');
  await expect(row(d1, '报关行', 'broker-cb')).toBeVisible();
  await expect(d1.getByText('只有管理员能登记和暂停。', { exact: false })).toBeVisible();
  for (const name of ['登记新的一版', '暂停']) await expect(button(d1, name)).toHaveCount(0);
  console.log('walk: LE’s export declarations L1 through broker-cb (its registration a file), its house manifests L1 through trans-hm; the documents staff see them, no buttons');
});

test('HC1’s case from its to-do: who files read from the order; the entrustment and the documents with their files', async ({ browser }) => {
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/shipments/HC1?tab=customs');
  await expect(d1.getByText('这票货还没有报关案。')).toBeVisible();
  await axe(d1, 'shipment customs, no case');
  await button(d1, '开报关案').click();
  await expect(dialog(d1)).toContainText('我们安排报关行报');
  await expect(dialog(d1)).toContainText('上海报关有限公司');
  await expect(field(d1, '出口人')).toHaveValue('shipper-co');
  await axe(d1, 'open a customs case');
  await submit(d1);
  await expect(d1).toHaveURL(/\/customs-cases\/CC/);
  caseHC1 = idOf(d1);
  await heading(d1, caseHC1);
  await badge(d1, '待委托');
  await expect(d1.getByText('统一社会信用代码 91350100M000100Y43')).toBeVisible();
  await expect(d1.getByText('还没有记委托：记了委托才能起草报关单。').first()).toBeVisible();
  await axe(d1, 'customs case');
  await tab(d1, '委托');
  await button(d1, '记委托').click();
  await submit(d1);
  await alert(d1, '委托书编号');
  await field(d1, '委托书编号').fill('单一窗口电子委托 E-1');
  await attach(d1, '委托书文件', 'entrustment-HC1');
  await axe(d1, 'record an entrustment');
  await submit(d1);
  await said(d1, '委托已记');
  await badge(d1, '办理中');
  // the entrustment keeps the file's digest: the file is found in the store by it
  await downloads(d1, row(d1, '委托', 'E-1').getByRole('button', { name: '下载凭证' }), /\.pdf$/);
  await tab(d1, '随附单证');
  for (const [type, no] of [['COMMERCIAL_INVOICE', 'INV-HC1'], ['PACKING_LIST', 'PL-HC1']] as const) {
    await button(d1, '加随附单证').click();
    await field(d1, '种类').selectOption(type);
    await field(d1, '单证号码').fill(no);
    await attach(d1, '凭证', no);
    await submit(d1);
    await expect(row(d1, '随附单证', no)).toBeVisible();
  }
  await row(d1, '随附单证', 'INV-HC1').getByRole('button', { name: /^换一版/ }).click();
  await attach(d1, '凭证', 'INV-HC1-v2');
  await field(d1, '原因').fill('客户改了发票单价');
  await submit(d1);
  await expect(row(d1, '随附单证', 'INV-HC1')).toHaveCount(2);
  await axe(d1, 'supporting documents');
  console.log(`walk: ${caseHC1} opened for HC1 with broker-cb and the shipper from O-HC1; the entrustment E-1 with its file; the invoice in two versions, the packing list`);
});

test('the declaration: drafted with what the case, the order and the HAWB say; what it lacks; filled in, its sums; prepared, handed over, signed for', async ({ browser }) => {
  test.setTimeout(120_000);
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto(`/customs-cases/${caseHC1}?tab=declarations`);
  await button(d1, '起草报关单').click();
  await submit(d1, '起草报关单');
  await expect(d1).toHaveURL(/\/export-declarations\/ED.*tab=edit/);
  declaration = idOf(d1);
  await axe(d1, 'declaration, filling in');
  await tab(d1, '内容');
  const header = (name: string) => table(d1, '表头').getByRole('row').filter({ has: d1.getByRole('cell', { name, exact: true }) });
  await expect(header('境内发货人编码')).toContainText('报关案');
  await expect(header('提运单号')).toContainText('分单');
  await expect(header('件数')).toContainText('6');
  billNo = (await header('提运单号').getByRole('cell').nth(1).textContent())!.trim();
  expect(billNo).toContain(HAWB);
  await expect(d1.getByText('还没有商品行').first()).toBeVisible();
  await expect(d1.getByText('没有填总价', { exact: false }).or(d1.getByText('总价要大于 0', { exact: false })).first()).toBeVisible();
  await axe(d1, 'declaration, what it lacks');
  await tab(d1, '填写');
  const top = (label: string) => d1.getByLabel(label, { exact: true }).first();
  for (const [label, value] of [['出境关别', '2233'], ['监管方式', '0110'], ['贸易国（地区）', 'US'], ['运抵国（地区）', 'US'], ['净重（公斤）', '270'], ['总价', '2000']] as const) await top(label).fill(value);
  await top('成交方式').selectOption('FOB');
  await top('币制').selectOption('USD');
  await expect(d1.getByText('有没保存的修改').first()).toBeVisible();
  await expect(button(d1, '定稿')).toHaveCount(0); // what is typed is saved first
  const line = async (n: number, v: readonly string[]) => {
    const names = ['商品编号', '商品名称', '申报要素', '成交数量', '成交单位', '法定数量', '法定单位', '件数', '毛重（公斤）', '净重（公斤）', '单价', '总价', '原产国（地区）', '最终目的国（地区）', '境内货源地'];
    const group = d1.getByRole('group', { name: `第 ${n} 行`, exact: true });
    for (const [i, name] of names.entries()) await group.getByLabel(name, { exact: true }).fill(v[i]!);
  };
  await button(d1, '加一行').click();
  await line(1, ['8504401400', '电源适配器', '1|0|稳压电源|无品牌', '100', '个', '180', '千克', '4', '200', '180', '12.5', '1250', 'CN', 'US', '31159']);
  const sums = d1.getByRole('status', { name: '合计核对' });
  await expect(sums).toContainText('件数：各行合计 4，表头 6');
  await expect(sums).toContainText('不一致');
  await button(d1, '复制这一行 1').click();
  await line(2, ['8544421100', '连接线', '1|0|带接头|无品牌', '2000', '条', '90', '千克', '2', '100', '90', '0.375', '750', 'CN', 'US', '31159']);
  await expect(sums).not.toContainText('不一致');
  await axe(d1, 'declaration, its lines');
  await button(d1, '保存草稿').click();
  await submit(d1, '保存草稿');
  await said(d1, '草稿已保存');
  await tab(d1, '内容');
  await expect(d1.getByText('没有缺项，可以定稿')).toBeVisible();
  await expect(table(d1, '商品行')).toContainText('0.375');
  await downloads(d1, button(d1, '下载 PDF'), /-v1\.pdf$/);
  const d2 = await as(browser, 'doc-2', 'docs');
  await d2.goto(`/export-declarations/${declaration}`);
  await button(d2, '定稿').click();
  await axe(d2, 'prepare a declaration');
  await submit(d2, '定稿');
  await said(d2, '已定稿');
  await badge(d2, '已定稿');
  // the first one still has the page as it was: the command is refused, reads again, and the next one is on the new state
  await d1.reload();
  await button(d1, '交给报关行').first().click();
  await expect(dialog(d1)).toContainText('broker-cb');
  await axe(d1, 'hand a declaration over');
  await submit(d1, '交给报关行');
  await said(d1, '已记下交给报关行');
  await tab(d1, '交接');
  await expect(row(d1, '交接', '3101980001')).toContainText('已交出，等签收');
  await button(d1, '记结果').click();
  await field(d1, '结果').selectOption('UNKNOWN');
  await expect(dialog(d1)).toContainText('不能再交同一版');
  await submit(d1);
  await said(d1, '交接结果已记');
  await expect(row(d1, '交接', '3101980001')).toContainText('不知道收到没有');
  await expect(button(d1, '交给报关行')).toHaveCount(0);
  await button(d1, '记结果').click();
  await field(d1, '结果').selectOption('ACKNOWLEDGED');
  await attach(d1, '凭证', 'broker-signed-HC1');
  await submit(d1);
  await expect(row(d1, '交接', '3101980001')).toContainText('对方已签收');
  await axe(d1, 'declaration hand-overs');
  await badge(d1, '已交报关行');
  console.log(`walk: ${declaration} drafted from the case, ORG, O-HC1 and SHA0000501 (bill number ${billNo}); two lines, sums even; prepared by doc-2, handed to broker-cb, not known, then signed for`);
});

test('HC1’s release case: stopped by customs and by the credit; the credit’s override by the finance manager only', async ({ browser }) => {
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/documents/DOC-HC1?tab=release');
  await expect(d1.getByText('这份分单还没有放货案。')).toBeVisible();
  await axe(d1, 'document release and manifests');
  await button(d1, '开放货案').click();
  await axe(d1, 'open a release case');
  await submit(d1, '开放货案');
  await expect(d1).toHaveURL(/\/cargo-releases\/RL/);
  releaseHC1 = idOf(d1);
  await badge(d1, '受阻');
  await expect(row(d1, '四个条件', '海关放行')).toContainText('等放行回执并核对');
  await expect(row(d1, '四个条件', '海关放行')).toContainText('报关岗');
  await expect(row(d1, '四个条件', '单证控制')).toContainText('通过');
  await expect(row(d1, '四个条件', '信用')).toContainText('还没有信用结论');
  await axe(d1, 'release case, blocked');
  // the documents staff's general grant does not reach the credit
  for (const name of ['写明原因放行信用', '授权放货', '撤销授权']) await expect(button(d1, name)).toHaveCount(0);
  const fm = await as(browser, 'fm-1', 'finance-manager');
  await fm.goto(`/cargo-releases/${releaseHC1}`);
  for (const name of ['再查一遍', '授权放货', '结束放货案']) await expect(button(fm, name)).toHaveCount(0);
  await button(fm, '写明原因放行信用').click();
  await field(fm, '原因').fill('财务总监批准：客户月结，账期内');
  await axe(fm, 'override the credit');
  await submit(fm);
  await said(fm, '信用已写明原因放行');
  await d1.reload();
  await button(d1, '再查一遍').click();
  await submit(d1, '再查一遍');
  await said(d1, '已重新检查');
  await expect(row(d1, '四个条件', '信用')).toContainText('fm-1');
  await expect(row(d1, '四个条件', '信用')).toContainText('通过');
  await badge(d1, '受阻');
  await tab(d1, '检查记录');
  await expect(d1.getByText('第 2 次检查', { exact: false }).first()).toBeVisible();
  await axe(d1, 'release checks');
  console.log(`walk: ${releaseHC1} opened for SHA0000501: customs has not released, FIN has no decision; the credit overridden by the finance manager (no button for the documents staff); still blocked by customs`);
});

test('customs accepts and releases HC1; the release checked by another person; authorized, the instruction sent', async ({ browser }) => {
  test.setTimeout(120_000);
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto(`/customs-cases/${caseHC1}?tab=receipts`);
  await button(d1, '记回执').click();
  await field(d1, '种类').selectOption('ACCEPTED');
  await submit(d1);
  await alert(d1, '来源编号');
  await field(d1, '来源编号').fill('x');
  await submit(d1);
  await alert(d1, '海关时间'); // read off the paper, never supposed to be now
  await axe(d1, 'record a receipt');
  await d1.keyboard.press('Escape');
  await receipt(d1, { kind: 'ACCEPTED', message: 'SW-1', number: billNo, declaration: '223320261000012345' });
  await submit(d1);
  await said(d1, '回执已记');
  await expect(receiptRow(d1, 'SW-1')).toContainText('已核对');
  await receipt(d1, { kind: 'RELEASED', message: 'SW-2', number: billNo, declaration: '223320261000012345' });
  await expect(dialog(d1)).toContainText('这一条要另一个人核对后才算数');
  await submit(d1);
  await expect(receiptRow(d1, 'SW-2')).toContainText('等核对');
  await expect(receiptRow(d1, 'SW-2')).toContainText('这条是你记的，要另一个人核对');
  await expect(receiptRow(d1, 'SW-2').getByRole('button', { name: /^核对 / })).toHaveCount(0);
  await axe(d1, 'receipts');
  const d2 = await as(browser, 'doc-2', 'docs');
  // the second person's own to-do leads to the case's receipts
  await d2.goto('/?module=CUS');
  await d2.getByRole('row').filter({ hasText: 'HC1' }).filter({ hasText: '回执待核对' }).getByRole('button', { name: /^去处理/ }).click();
  await expect(d2).toHaveURL(new RegExp(`/customs-cases/${caseHC1}\\?.*tab=receipts`));
  await expect(receiptRow(d2, 'SW-2')).toContainText('等核对');
  await d2.goto('/customs-cases');
  await d2.getByLabel('看哪些').selectOption({ label: '有回执等核对' });
  await expect(row(d2, '报关案', caseHC1)).toContainText('1 条等核对');
  await axe(d2, 'customs cases');
  await row(d2, '报关案', caseHC1).getByRole('link', { name: caseHC1 }).click();
  await tab(d2, '回执');
  await receiptRow(d2, 'SW-2').getByRole('button', { name: /^核对 / }).click();
  await expect(dialog(d2)).toContainText('223320261000012345');
  await downloads(d2, dialog(d2).getByRole('button', { name: '下载凭证' }), /\.pdf$/);
  await axe(d2, 'check a receipt');
  await submit(d2, '核对');
  await said(d2, '回执已核对');
  await badge(d2, '已放行');
  await tab(d2, '放行证据');
  await said(d2, '第 1 版有效，海关已放行');
  await expect(row(d2, '放行证据', '223320261000012345')).toBeVisible();
  await axe(d2, 'customs release evidence');
  // the release case
  await d1.goto(`/cargo-releases/${releaseHC1}`);
  await button(d1, '再查一遍').click();
  await submit(d1, '再查一遍');
  await badge(d1, '可以授权');
  await expect(row(d1, '四个条件', '海关放行')).toContainText(`报关案 ${caseHC1} 的放行证据第 1 版有效`);
  await button(d1, '授权放货').click();
  await submit(d1, '授权放货');
  await alert(d1, '目的港代理');
  await field(d1, '目的港代理').selectOption('agent-us');
  await expect(dialog(d1)).toContainText('授权不等于已经交货');
  await axe(d1, 'authorize a release');
  await submit(d1, '授权放货');
  await said(d1, '已授权，放货指令已生成');
  await badge(d1, '已授权放货');
  await expect(d1.getByText('放货指令或撤销通知还没记发送结果', { exact: false })).toBeVisible();
  await tab(d1, '指令和通知');
  await downloads(d1, row(d1, '指令和通知', '放货指令').getByRole('button', { name: /^下载 PDF/ }), /-1\.pdf$/);
  await button(d1, '记发送结果').click();
  await submit(d1);
  await alert(d1, '发送凭据');
  await field(d1, '发送凭据').fill('邮件 2026-12-25-01');
  await submit(d1);
  await said(d1, '发送结果已记');
  await axe(d1, 'release instructions');
  await tab(d1, '概况');
  await axe(d1, 'release case, authorized');
  console.log(`walk: accepted (counts at once) and released (checked by doc-2, not by doc-1): evidence version 1; ${releaseHC1} authorized to agent-us, the instruction sent`);
});

test('an inspection takes the release back: the authorization is to be revoked, the agent released already; released again, and that receipt disputed', async ({ browser }) => {
  test.setTimeout(150_000);
  const d1 = await as(browser, 'doc-1', 'docs');
  const d2 = await as(browser, 'doc-2', 'docs');
  await d1.goto(`/customs-cases/${caseHC1}?tab=receipts`);
  await receipt(d1, { kind: 'INSPECTION', message: 'SW-3', number: billNo });
  await submit(d1);
  await expect(receiptRow(d1, 'SW-3')).toContainText('等核对');
  await d2.goto(`/customs-cases/${caseHC1}?tab=receipts`);
  await verify(d2, 'SW-3');
  await badge(d2, '海关查验或扣留');
  await tab(d2, '放行证据');
  await said(d2, '放行已收回，不能放货');
  await expect(row(d2, '放行证据', '海关查验：回执')).toBeVisible();
  await axe(d2, 'release evidence taken back');
  // the worker has DOC check the release under its authorization again
  await expect(async () => {
    await d1.goto(`/cargo-releases/${releaseHC1}`);
    await expect(d1.getByText('授权之后条件变了：马上撤销，并通知代理。')).toBeVisible({ timeout: 2000 });
  }).toPass({ timeout: 60_000 });
  await expect(row(d1, '四个条件', '海关放行')).toContainText('海关正在查验或扣留');
  await axe(d1, 'release case, its conditions changed');
  await d1.goto('/cargo-releases');
  await expect(row(d1, '放货', releaseHC1)).toContainText('条件变了，要撤销');
  await axe(d1, 'cargo releases');
  await row(d1, '放货', releaseHC1).getByRole('link', { name: releaseHC1 }).click();
  // the agent's answer comes meanwhile: the cargo is out, so the revocation is a late one
  await tab(d1, '代理的报告');
  await button(d1, '记代理的报告').first().click();
  await field(d1, '货交给了谁').fill('New York Consignee Inc');
  await field(d1, '代理说的时间').fill('2026-12-01T10:00:00');
  await attach(d1, '代理的邮件或回执', 'agent-release-HC1');
  await submit(d1);
  await alert(d1, '早于这次授权');
  await field(d1, '代理说的时间').fill(await customsTime(d1));
  await axe(d1, 'record the agent’s report');
  await submit(d1);
  await said(d1, '代理的报告已记');
  await expect(row(d1, '代理的报告', 'New York Consignee Inc')).toContainText('代理已放货');
  await tab(d1, '概况');
  await expect(d1.getByText('代理报告已放货给 New York Consignee Inc', { exact: false })).toBeVisible();
  await button(d1, '撤销授权').click();
  await expect(dialog(d1)).toContainText('这是迟到的撤销');
  await field(d1, '原因').fill('海关查验，货不能放');
  await axe(d1, 'revoke a release');
  await submit(d1, '撤销授权');
  await said(d1, '已撤销，撤销通知已生成');
  await expect(d1.getByText('这次撤销晚于代理放货', { exact: false })).toBeVisible();
  await tab(d1, '授权');
  await expect(row(d1, '授权', 'agent-us')).toContainText('撤销时货已放');
  await tab(d1, '指令和通知');
  await row(d1, '指令和通知', '撤销通知').getByRole('button', { name: '记发送结果' }).click();
  await field(d1, '发送凭据').fill('邮件 2026-12-25-02');
  await submit(d1);
  await said(d1, '发送结果已记');
  // released again after the inspection, then that receipt disputed
  await d1.goto(`/customs-cases/${caseHC1}?tab=receipts`);
  await receipt(d1, { kind: 'RELEASED', message: 'SW-4', number: billNo });
  await submit(d1);
  await expect(receiptRow(d1, 'SW-4')).toContainText('等核对');
  await d2.goto(`/customs-cases/${caseHC1}?tab=receipts`);
  await verify(d2, 'SW-4');
  await badge(d2, '已放行');
  await receiptRow(d2, 'SW-4').getByRole('button', { name: /^标争议 / }).click();
  await expect(dialog(d2)).toContainText('标争议后会收回');
  await field(d2, '原因').fill('报关行说这条发错了');
  await axe(d2, 'dispute a receipt');
  await submit(d2);
  await said(d2, '回执已标争议');
  await expect(receiptRow(d2, 'SW-4')).toContainText('doc-2 标了争议：报关行说这条发错了');
  await tab(d2, '放行证据');
  await said(d2, '放行已收回，不能放货');
  await expect(row(d2, '放行证据', '标了争议')).toBeVisible();
  await expect(table(d2, '放行证据').getByRole('row')).toHaveCount(5);
  console.log('walk: an inspection: evidence version 2 takes the release back; the worker has the authorization to be revoked, the agent has released the cargo already: revoked late, the notice sent; released again (3), that receipt disputed (4: taken back)');
});

test('customs returns the declaration: its next version, what changed, handed over and accepted', async ({ browser }) => {
  test.setTimeout(120_000);
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto(`/customs-cases/${caseHC1}?tab=receipts`);
  await receipt(d1, { kind: 'REJECTED', message: 'SW-5', number: 'WRONG-1', reason: '商品编号与申报要素不符' });
  await submit(d1);
  await expect(receiptRow(d1, 'SW-5')).toContainText('号码对不上');
  await expect(receiptRow(d1, 'SW-5')).toContainText(`回执上的单号是 WRONG-1，交出去的那一版是 ${billNo}`);
  // the mail has one number: the right content under it is refused while the wrong one stands, not taken for recorded
  const right: ReceiptOf = { kind: 'REJECTED', message: 'SW-5', number: billNo, reason: '商品编号与申报要素不符', at: await customsTime(d1) };
  await receipt(d1, right);
  await submit(d1);
  await alert(d1, '内容和这次的不一样，没有新记');
  await axe(d1, 'a message recorded before');
  await dialog(d1).getByRole('button', { name: '取消', exact: true }).click();
  await expect(receiptRow(d1, 'SW-5')).toHaveCount(1);
  await receiptRow(d1, 'SW-5').getByRole('button', { name: /^标争议 / }).click();
  await field(d1, '原因').fill('单号录错了，重新记');
  await submit(d1);
  await said(d1, '回执已标争议');
  await receipt(d1, right);
  await submit(d1);
  await said(d1, '回执已记');
  await expect(receiptRow(d1, 'SW-5').filter({ hasText: billNo }).filter({ hasText: '已核对' })).toHaveCount(1);
  await receipt(d1, right);
  await submit(d1);
  await said(d1, '这个来源编号已经记过，是回执 CR');
  await expect(receiptRow(d1, 'SW-5')).toHaveCount(2);
  await expect(d1.getByText('这条已经退回了交接，不能再标争议')).toBeVisible();
  await d1.goto(`/export-declarations/${declaration}`);
  await badge(d1, '被退单');
  await expect(d1.getByText('海关退回了这一版：出新版本，改好再交。')).toBeVisible();
  await axe(d1, 'declaration returned');
  await tab(d1, '出新版本');
  const code = d1.getByRole('group', { name: '第 2 行', exact: true }).getByLabel('商品编号', { exact: true });
  const workTabs = d1.getByRole('button', { name: `关闭 报关单 ${declaration}` });
  await code.fill('1111111111');
  await d1.getByRole('link', { name: `报关案 ${caseHC1}` }).click();
  await expect(dialog(d1)).toContainText('离开这一页，没保存的修改就没有了。');
  await axe(d1, 'leave with what is typed');
  await dialog(d1).getByRole('button', { name: '留在这里' }).click();
  await expect(code).toHaveValue('1111111111');
  // the page's own tabs keep what is typed; closing the last work tab of the page asks, and stays with it
  while (await workTabs.count() > 1) await workTabs.last().click();
  await expect(d1.getByText('有没保存的修改').first()).toBeVisible();
  await workTabs.click();
  await dialog(d1).getByRole('button', { name: '留在这里' }).click();
  await expect(workTabs).toHaveCount(1);
  await d1.getByRole('link', { name: `报关案 ${caseHC1}` }).click();
  await dialog(d1).getByRole('button', { name: '放弃修改并离开' }).click();
  await expect(d1).toHaveURL(new RegExp(`/customs-cases/${caseHC1}`));
  await expect(workTabs).toHaveCount(1); // a tab kept once is not taken by the next page opened
  await d1.goto(`/export-declarations/${declaration}`);
  await tab(d1, '出新版本');
  await expect(code).toHaveValue('8544421100');
  await code.fill('8544422100');
  await d1.getByLabel('标记唛码', { exact: true }).fill('HC1 / JFK');
  await button(d1, '出新版本').click();
  await submit(d1, '出新版本');
  await alert(d1, '原因');
  await field(d1, '原因').fill('按退单原因改第 2 行的商品编号');
  await submit(d1, '出新版本');
  await said(d1, '草稿已保存');
  await tab(d1, '和上一版的差别');
  await expect(row(d1, '和上一版的差别', '第 2 行 商品编号')).toContainText('8544422100');
  await expect(row(d1, '和上一版的差别', 'HC1 / JFK')).toContainText('标记唛码');
  await axe(d1, 'what a version changes');
  await button(d1, '定稿').click();
  await submit(d1, '定稿');
  await badge(d1, '已定稿');
  await button(d1, '交给报关行').first().click();
  await submit(d1, '交给报关行');
  await badge(d1, '已交报关行');
  await tab(d1, '各版本');
  await expect(table(d1, '各版本').getByRole('row')).toHaveCount(3);
  await axe(d1, 'declaration versions');
  await d1.goto(`/customs-cases/${caseHC1}?tab=receipts`);
  await receipt(d1, { kind: 'ACCEPTED', message: 'SW-7', number: billNo, declaration: '223320261000012399', version: 2 });
  await submit(d1);
  await expect(receiptRow(d1, 'SW-7')).toContainText('已核对');
  await d1.goto(`/export-declarations/${declaration}`);
  await badge(d1, '海关已受理');
  await expect(d1.getByText('海关编号 223320261000012399')).toBeVisible();
  console.log('walk: a rejection with a wrong number: the right one under the same mail’s number refused until it is disputed, then recorded, once, and returns the hand-over; what is typed is not left without asking; version 2 states why and what changed, handed over, accepted as 223320261000012399');
});

test('HC3’s house manifest: drafted by the worker, filed; changed after its time limit with a change application; returned', async ({ browser, request }) => {
  test.setTimeout(180_000);
  const d1 = await as(browser, 'doc-1', 'docs');
  await expect(async () => {
    await d1.goto('/house-manifests');
    await expect(row(d1, '分舱单', 'SHA0000503')).toBeVisible({ timeout: 2000 });
  }).toPass({ timeout: 60_000 });
  await axe(d1, 'house manifests');
  await row(d1, '分舱单', 'SHA0000503').getByRole('link', { name: 'SHA0000503' }).click();
  await heading(d1, 'SHA0000503');
  // drafted before LE had its capability: somebody else files; taken again it is ours
  await expect(d1.getByText('这个法人的分舱单按 L0', { exact: false })).toBeVisible();
  await button(d1, '按单证更新').click();
  await submit(d1, '按单证更新');
  await said(d1, '已按单证现在的数据更新');
  await expect(d1.getByText('没有缺项，可以定稿')).toBeVisible();
  await expect(d1.getByText('减 240 分钟', { exact: false })).toBeVisible();
  await axe(d1, 'house manifest');
  // the limit moved to 40 h before the departure, which is past: a first filing is late, and says so
  const g = new Ground(request, tenant, 'manifest');
  await g.post('lee:ops-supervisor', '/v1/evt-settings-changes', '', { change_id: 'HM-2', reason: 'the airline moved it', entries: [{ scope_kind: 'TENANT', key: 'evt.HouseManifestAirLimit', value: 'AHEAD', param: 2400 }] });
  await d1.reload();
  await expect(d1.getByText('已过时限', { exact: true }).first()).toBeVisible();
  await button(d1, '定稿').click();
  await submit(d1, '定稿');
  await said(d1, '已定稿');
  await expect(d1.getByText('已过时限', { exact: true }).first()).toBeVisible(); // prepared, and still not with the transmitter
  await button(d1, '交给传输人').first().click();
  await expect(field(d1, '传输人')).toHaveValue('trans-hm');
  await expect(field(d1, '变更的情形')).toHaveCount(0); // a first filing takes no change application
  await axe(d1, 'hand a manifest over');
  await submit(d1, '交给传输人');
  await said(d1, '已记下交给传输人');
  await badge(d1, '已交传输人，等海关回执');
  await tab(d1, '回执');
  await receipt(d1, { kind: 'ACCEPTED', message: 'HM-SW-1', number: 'SHA0000503', numberLabel: '分单号' });
  await submit(d1);
  await expect(receiptRow(d1, 'HM-SW-1')).toContainText('已核对');
  await badge(d1, '海关已受理');
  await expect(button(d1, '交给传输人')).toHaveCount(0); // customs has this version
  await axe(d1, 'manifest receipts');
  // the consignee's address corrected: the order's party, the HAWB drafted and approved again; the worker drafts version 2
  const hq = (await g.get('/v1/parties/consignee-us/addresses/HQ')).body;
  const address: Record<string, unknown> = { lines: ['200 Harbour Road'] };
  for (const k of ['short_code', 'purposes', 'name', 'city', 'region', 'postcode', 'country_code']) if (hq[k]) address[k] = hq[k];
  await g.post('ops', '/v1/parties/consignee-us/addresses/HQ/change', '/v1/parties/consignee-us/addresses', { address, reason: 'the street number was wrong' });
  await g.post('ops', '/v1/orders/O-HC3/parties', '/v1/orders/O-HC3', { party: { role: 'CONSIGNEE', party_id: 'consignee-us' }, reason: 'the corrected address', occurred_at: new Date().toISOString() });
  await g.post('docs', `${docHC3}/refresh`, docHC3, { reason: 'the corrected address', occurred_at: new Date().toISOString() });
  await g.post('dan:docs', `${docHC3}/approve`, docHC3, { occurred_at: new Date().toISOString() });
  await expect(async () => {
    await d1.goto('/house-manifests');
    await d1.getByLabel('看哪些').selectOption({ label: '待更新' });
    await expect(row(d1, '分舱单', 'SHA0000503')).toContainText('可以定稿', { timeout: 2000 });
  }).toPass({ timeout: 60_000 });
  await row(d1, '分舱单', 'SHA0000503').getByRole('link', { name: 'SHA0000503' }).click();
  await badge(d1, '待更新');
  await expect(row(d1, '和上一版的差别', '收货人')).toContainText('200 Harbour Road');
  await axe(d1, 'manifest to update');
  await button(d1, '定稿').click();
  await submit(d1, '定稿');
  await said(d1, '已定稿');
  await button(d1, '交给传输人').first().click();
  await expect(dialog(d1)).toContainText('要写变更申请');
  await submit(d1, '交给传输人');
  await alert(d1, '变更的情形');
  await field(d1, '变更的情形').fill('第三十一条：收货人地址更正');
  await submit(d1, '交给传输人');
  await alert(d1, '变更申请文件');
  await attach(d1, '变更申请文件', 'change-application-HC3');
  await axe(d1, 'a change application');
  await submit(d1, '交给传输人');
  await said(d1, '已记下交给传输人');
  await tab(d1, '交接');
  await expect(row(d1, '交接', '第三十一条：收货人地址更正')).toBeVisible();
  await axe(d1, 'manifest hand-overs');
  await tab(d1, '回执');
  await receipt(d1, { kind: 'RETURNED', message: 'HM-SW-2', number: 'SHA0000503', numberLabel: '分单号', reason: '变更申请缺盖章', version: 2 });
  await submit(d1);
  await badge(d1, '被退回');
  await d1.goto('/house-manifests');
  await d1.getByLabel('看哪些').selectOption({ label: '被退回' });
  await expect(row(d1, '分舱单', 'SHA0000503')).toBeVisible();
  // HC1's goods are declared through broker-cb: its manifest, once ours, says so (V2.201)
  await d1.goto('/house-manifests');
  await row(d1, '分舱单', 'SHA0000501').getByRole('link', { name: 'SHA0000501' }).click();
  await button(d1, '按单证更新').click();
  await submit(d1, '按单证更新');
  await said(d1, '已按单证现在的数据更新');
  await expect(d1.getByText('已经报关', { exact: true })).toBeVisible();
  await axe(d1, 'a manifest of declared goods');
  console.log('walk: HC3’s manifest drafted by the worker at L0, ours once taken again; filed late, accepted; the HAWB corrected: version 2 drafted by the worker, refused without a change application, handed over with it, returned; HC1’s says that its goods are declared');
});

test('HC2, which the exporter files: customs’ document checked by another person, the customer’s word only recorded', async ({ browser }) => {
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/shipments/HC2?tab=customs');
  await button(d1, '开报关案').click();
  await submit(d1);
  await alert(d1, '谁来报');
  await field(d1, '谁来报').selectOption('EXPORTER');
  await submit(d1);
  await expect(d1).toHaveURL(/\/customs-cases\/CC/);
  const id = idOf(d1);
  await expect(d1.getByText('客户自己报：这里只记回执，没有委托和报关单。')).toBeVisible();
  for (const name of ['委托', '报关单']) await expect(d1.getByRole('tab', { name, exact: true })).toHaveCount(0);
  await axe(d1, 'an exporter’s case');
  await tab(d1, '回执');
  await button(d1, '记回执').click();
  await field(d1, '来源').selectOption('CUSTOMER');
  await field(d1, '种类').selectOption('RELEASED');
  await expect(dialog(d1)).toContainText('客户说的只作记录，不影响状态');
  await field(d1, '来源编号').fill('微信 12-25');
  await field(d1, '海关时间').fill(await customsTime(d1));
  await submit(d1);
  await expect(receiptRow(d1, '微信 12-25')).toContainText('只作记录');
  await receipt(d1, { kind: 'RELEASED', source: 'OFFICIAL_UPLOAD', message: 'TX-HC2', number: 'SHA0000502', declaration: '223320261000054321' });
  await submit(d1);
  await expect(receiptRow(d1, 'TX-HC2')).toContainText('等核对');
  const d2 = await as(browser, 'doc-2', 'docs');
  await d2.goto(`/customs-cases/${id}?tab=receipts`);
  await verify(d2, 'TX-HC2');
  await badge(d2, '已放行');
  console.log(`walk: ${id} for HC2, filed by the exporter: the customer’s word moves nothing, customs’ own document checked by doc-2 releases it`);
});

test('a case taken back; the missing case’s to-do; the consolidation’s customs; those who only read', async ({ browser }) => {
  test.setTimeout(120_000);
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/?module=CUS');
  const todo = d1.getByRole('row').filter({ hasText: 'HC4' }).filter({ hasText: '缺报关案' });
  await expect(todo).toBeVisible();
  await todo.getByRole('button', { name: /^去处理/ }).click();
  await expect(d1).toHaveURL(/\/shipments\/HC4\?.*tab=customs/);
  await button(d1, '开报关案').click();
  await submit(d1);
  await expect(d1).toHaveURL(/\/customs-cases\/CC/);
  await button(d1, '取消报关案').click();
  await field(d1, '原因').fill('客户改由自己报');
  await axe(d1, 'cancel a customs case');
  await submit(d1);
  await badge(d1, '已取消');
  for (const name of ['取消报关案', '记委托']) await expect(button(d1, name)).toHaveCount(0);
  await d1.goto('/consolidations/C-C1?tab=documents');
  await expect(row(d1, '报关和分舱单', 'HC1')).toContainText('SHA0000501');
  await axe(d1, 'consolidation customs');
  // the lists' export: what is shown, no more
  await d1.goto('/customs-cases');
  await downloads(d1, d1.getByRole('button', { name: /导出/ }), /报关案.*\.csv$/);
  for (const [actor, role] of [['wh-1', 'warehouse'], ['fin-1', 'finance']] as const) {
    const p = await as(browser, actor, role);
    const none = async (names: readonly string[]) => { for (const name of names) await expect(p.getByRole('button', { name, exact: true }), `${role}: ${name}`).toHaveCount(0); };
    await p.goto(`/customs-cases/${caseHC1}?tab=receipts`);
    await expect(receiptRow(p, 'SW-7')).toBeVisible();
    await none(['记回执', '取消报关案']);
    await expect(p.getByRole('button', { name: /^(核对|标争议) / })).toHaveCount(0);
    await p.goto(`/export-declarations/${declaration}`);
    await expect(p.getByRole('tab', { name: '内容', exact: true })).toBeVisible();
    await none(['定稿', '交给报关行']);
    await expect(p.getByRole('tab', { name: /填写|出新版本/ })).toHaveCount(0);
    await p.goto('/house-manifests');
    await row(p, '分舱单', 'SHA0000503').getByRole('link', { name: 'SHA0000503' }).click();
    await heading(p, 'SHA0000503');
    await none(['定稿', '交给传输人', '按单证更新']);
    await p.goto(`/cargo-releases/${releaseHC1}`);
    await expect(table(p, '四个条件')).toBeVisible();
    await none(['再查一遍', '授权放货', '撤销授权', '记代理的报告', '结束放货案', '写明原因放行信用']);
    await p.goto('/shipments/HC4?tab=customs');
    await expect(p.getByText('这票货还没有报关案。')).toBeVisible();
    await none(['开报关案']);
  }
  console.log('walk: HC4’s to-do opens its shipment’s customs, its case cancelled with its reason; C-C1 shows HC1’s customs; the warehouse and finance read all of it and may do none');
});
