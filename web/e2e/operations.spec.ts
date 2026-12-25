import { expect, test, type APIRequestContext, type Browser, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// V2.189 (验收标准_阶段11_界面.md 二十 10): the one-step operations, in a tenant of its own (TENANT_OPERATIONS). The ground is
// laid through the API as the stage 4 walk lays it: a forwarder without a HAWB series, houses HA1 and HA2 flown on C-A1
// with two of HA1's cartons offloaded and taken back, C-A2 and C-A3 open. Then through the UI: HB1's attachment stops for
// want of a series, seen but not gone on with by a colleague, gone on with by the same person from another browser once the
// series is registered; HC1's stops on a HAWB number in use and a supervisor gives it up on behalf; HB1 linked to a
// booking's line, then short-shipped; HA1's cartons re-planned from the offloaded list; axe on every page.

const tenant = process.env.TENANT_OPERATIONS;
test.skip(!tenant, 'TENANT_OPERATIONS names a tenant of its own, made here');
test.describe.configure({ mode: 'serial' });

// --- the ground, through the API ---

type Body = Record<string, unknown>;
const at = Date.now() - 48 * 3_600_000;
const hours = (h: number) => new Date(at + h * 3_600_000).toISOString().replace(/\.\d+Z$/, 'Z');
const iata = (code: string) => ({ scheme: 'IATA', code });
const kg = (amount: number) => ({ unit: 'KGM', amount });
const proof = (source: string, reference: string, h: number) => ({ source, reference, occurred_at: hours(h) });

class Ground {
  private n = 0;
  private tokens = new Map<string, string>();
  constructor(private readonly http: APIRequestContext, private readonly keys = 'ground') {}
  private async token(actor: string, role: string): Promise<string> {
    const known = this.tokens.get(`${actor}/${role}`);
    if (known) return known;
    const r = await this.http.post('/dev/sessions', { data: { tenant_id: tenant, actor_id: actor, name: actor, roles: [role] } });
    expect(r.status(), 'a development session').toBe(201);
    const { token } = (await r.json()) as { token: string };
    this.tokens.set(`${actor}/${role}`, token);
    return token;
  }
  async get(path: string): Promise<{ body: Record<string, any>; etag: string }> {
    const r = await this.http.get(path, { headers: { Authorization: `Bearer ${await this.token('otto', 'ops')}` } });
    expect(r.status(), `GET ${path}`).toBe(200);
    return { body: await r.json(), etag: r.headers()['etag'] ?? '' };
  }
  /** rev: the revision sent, or a path whose ETag is read now (read again when the worker wrote meanwhile). */
  async post(role: string, path: string, rev: string, body: Body): Promise<Record<string, any>> {
    for (let i = 0; ; i++) {
      const match = rev.startsWith('/') ? (await this.get(rev)).etag : rev;
      const r = await this.http.post(path, { data: body, headers: { Authorization: `Bearer ${await this.token({ admin: 'ada', ops: 'otto', warehouse: 'walt' }[role]!, role)}`, 'Idempotency-Key': `${this.keys}-${++this.n}`, ...(match ? { 'If-Match': match } : {}) } });
      if (r.status() === 409 && rev.startsWith('/') && i < 3) continue;
      expect([200, 201], `POST ${path}: ${r.status()} ${r.ok() ? '' : await r.text()}`).toContain(r.status());
      return (await r.json()) as Record<string, any>;
    }
  }
  async mail(name: string, h: number): Promise<Body> {
    const r = await this.http.post('/v1/evidence-files?module=BOOK', { data: Buffer.from(`From: bookings@carrier.example\r\nSubject: ${name}\r\n\r\n${name} for ${tenant}\r\n`), headers: { Authorization: `Bearer ${await this.token('otto', 'ops')}`, 'Content-Type': 'message/rfc822' } });
    expect(r.status(), `the mail ${name}`).toBe(201);
    const f = (await r.json()) as Record<string, string>;
    return { sha256: f.sha256, storage_id: f.storage_id, media_type: f.media_type, captured_at: hours(h) };
  }
}

const departs = 78;
async function house(g: Ground, id: string, customer: string, packs: number, weight: number, until: number) {
  await g.post('ops', '/v1/quotes', '', { quote_id: `Q-${id}`, legal_entity_id: 'LE', customer_party_id: customer, currency: 'CNY', lines: [{ charge_code: 'AIR_FREIGHT', sell: { currency: 'CNY', minor: 900_000 }, cost: { currency: 'CNY', minor: 0 } }], valid_from: hours(0), valid_until: hours(336), occurred_at: hours(1) });
  await g.post('ops', `/v1/quotes/Q-${id}/accept`, '"1"', { evidence_kind: 'EMAIL', evidence_ref: 'mail', occurred_at: hours(1) });
  await g.post('ops', '/v1/orders', '', { order_id: `O-${id}`, quote_id: `Q-${id}`, customer_party_id: customer, transport: { mode: 'AIR' }, lines: [{ description: 'Cartons of electronics', packs, package_type: 'CT', gross_weight: kg(weight) }], occurred_at: hours(1) });
  await g.post('ops', `/v1/orders/O-${id}/obligations`, '"1"', { line_no: 1, obligation_id: `OB-${id}`, packs, gross_weight: kg(weight), occurred_at: hours(1) });
  for (const [role, party] of [['SHIPPER', 'shipper-co'], ['CONSIGNEE', 'consignee-us']]) await g.post('ops', `/v1/orders/O-${id}/parties`, `/v1/orders/O-${id}`, { party: { role, party_id: party }, occurred_at: hours(1) });
  await g.post('ops', `/v1/obligations/OB-${id}/reservations`, '', { obligation_version: 1, shipment_id: id, occurred_at: hours(1) });
  await g.post('ops', '/v1/shipments', '', { shipment_id: id, obligation_id: `OB-${id}`, obligation_version: 1, occurred_at: hours(1) });
  await g.post('ops', `/v1/shipments/${id}/plan`, '"1"', { transport_mode: 'AIR', origin: iata('PVG'), destination: iata('JFK'), departure_window: { from: hours(departs - 6), until: hours(departs + until) }, reason: 'the customer’s dates', occurred_at: hours(1) });
  await g.post('ops', `/v1/shipments/${id}/confirm`, '"2"', { occurred_at: hours(1) });
}
async function consolidation(g: Ground, id: string, h: number) {
  await g.post('ops', '/v1/consolidations', '', { consolidation_id: id, mode: 'AIR', kind: 'AIR_CONSOL', operating_legal_entity_id: 'LE', origin: iata('PVG'), destination: iata('JFK'), planned_departure: hours(h), house_cut_off: hours(h - 12), occurred_at: hours(8) });
}
async function booked(g: Ground, booking: string, consol: string, movement: string, flight: string, mawb: string, h: number, pieces: number, weight: number) {
  const evidence = await g.mail(booking, 9);
  await g.post('ops', '/v1/bookings', '', { booking_id: booking, kind: 'AIR_CONSOL', legal_entity_id: 'LE', carrier_party_id: 'airline-mu', consolidation_id: consol, request: { legs: [{ loading: iata('PVG'), discharge: iata('JFK'), flight, departure_date: hours(h).slice(0, 10) }], capacity: { pieces, gross_weight: kg(weight) } }, occurred_at: hours(9) });
  await g.post('ops', `/v1/bookings/${booking}/sent`, '"1"', { channel: 'CARRIER_PORTAL', evidence, occurred_at: hours(9) });
  await g.post('ops', `/v1/bookings/${booking}/confirmation`, '"2"', { answer: { channel: 'EMAIL', evidence, references: [{ type: 'MAWB_NUMBER', value: mawb }] }, lines: [{ capacity: { pieces, gross_weight: kg(weight) }, legs: [{ loading: iata('PVG'), discharge: iata('JFK'), flight, etd: hours(h), eta: hours(h + 14) }] }], occurred_at: hours(10) });
  await g.post('ops', '/v1/air-movements', '', { movement_id: movement, consolidation_id: consol, booking_id: booking, occurred_at: hours(10) });
}

test('the ground: HA1 and HA2 flown on C-A1, two of HA1’s cartons offloaded and taken back; C-A2 and C-A3 open; no HAWB series', async ({ request }) => {
  test.setTimeout(120_000);
  const g = new Ground(request);
  await g.post('admin', '/v1/legal-entities', '', { legal_entity_id: 'LE', registered_name: '上海货代有限公司', jurisdiction: 'CN', evidence_ref: 'licence', occurred_at: hours(0) });
  await g.post('admin', '/v1/legal-entities/LE/verify', '"1"', { occurred_at: hours(0) });
  for (const [id, name, country, role] of [['shipper-co', 'Shanghai Shipper Co', 'CN', 'SHIPPER'], ['consignee-us', 'New York Consignee Inc', 'US', 'CONSIGNEE'], ['airline-mu', 'China Eastern Airlines', 'CN', 'CARRIER'], ['party-a', 'Customer A', 'CN', 'CUSTOMER'], ['party-b', 'Customer B', 'CN', 'CUSTOMER']] as const) {
    await g.post('admin', '/v1/parties', '', { party_id: id, legal_name: name, country_code: country, occurred_at: hours(0) });
    await g.post('admin', `/v1/parties/${id}/activate`, '"1"', { evidence_ref: 'registry extract', occurred_at: hours(0) });
    if (role === 'CARRIER') {
      await g.post('admin', `/v1/parties/${id}/identifiers`, '"2"', { type: 'IATA_AIRLINE', country: 'ZZ', value: 'MU', evidence_ref: 'IATA directory' });
      await g.post('admin', `/v1/parties/${id}/identifiers`, '"3"', { type: 'IATA_AWB_PREFIX', country: 'ZZ', value: '781', evidence_ref: 'IATA directory' });
    }
    await g.post('admin', `/v1/parties/${id}/roles`, role === 'CARRIER' ? '"4"' : '"2"', { legal_entity_id: 'LE', role_code: role, valid_from: hours(-1), evidence_ref: 'contract', occurred_at: hours(0) });
    if (role === 'SHIPPER' || role === 'CONSIGNEE')
      await g.post('ops', `/v1/parties/${id}/addresses`, '"0"', { address_id: 'HQ', address: { short_code: 'HQ', purposes: ['OFFICE'], name, lines: ['1 Harbour Road'], city: country === 'CN' ? 'Shanghai' : 'New York', country_code: country }, default_for: ['OFFICE'] });
  }
  await house(g, 'HA1', 'party-a', 6, 300, 42);
  await house(g, 'HA2', 'party-b', 4, 200, 6);
  await house(g, 'HB1', 'party-a', 6, 300, 66);
  await house(g, 'HC1', 'party-b', 2, 100, 66);
  await consolidation(g, 'C-A1', departs);
  await consolidation(g, 'C-A2', departs + 24);
  await consolidation(g, 'C-A3', departs + 24);
  await booked(g, 'BK-1', 'C-A1', 'AM-1', 'MU587', '781-12345675', departs, 10, 500);
  await booked(g, 'BK-2', 'C-A2', 'AM-2', 'MU589', '781-23456786', departs + 24, 20, 1000);
  for (const [id, bill] of [['HA1', 'SHA0000101'], ['HA2', 'SHA0000102']] as const) {
    const op = await g.post('ops', '/v1/operations/attach-house', '', { consolidation_id: 'C-A1', shipment_id: id, house_bill: bill, occurred_at: hours(11) });
    expect(op.state, `${id} attached`).toBe('DONE');
  }
  const origin = (await g.get('/v1/consolidations/C-A1')).body.current.origin;
  for (const [id, packs, weight] of [['HA1', 6, 300], ['HA2', 4, 200]] as const) {
    const lot = `/v1/cargo-lots/L-${id}`;
    await g.post('warehouse', `${lot}/receipts`, '"0"', { shipment_id: id, facility: { location: origin, code: 'SHA-WH1' }, packs, package_type: 'CT', condition: 'GOOD', evidence: proof('WMS', `GRN-${id}`, 12), occurred_at: hours(12) });
    await g.post('warehouse', `${lot}/measurements`, '"1"', { gross_weight: kg(weight), method: 'SCALE', evidence: proof('SCALE-3', `W-${id}`, 12), occurred_at: hours(12) });
    await g.post('warehouse', `${lot}/screenings`, '"2"', { outcome: 'PASSED', screener: 'PVG cargo security station', method: 'XRAY', reference: `AQ-${id}`, evidence: proof('PVG-SECURITY', `AQ-${id}`, 12), occurred_at: hours(12) });
    await g.post('warehouse', `${lot}/complete`, '"3"', { occurred_at: hours(12) });
  }
  // the first day: tendered; 8 fly, 2 of HA1's are offloaded, and the forwarder takes them back
  const x = '/v1/load-executions/X-1';
  await g.post('ops', '/v1/consolidations/C-A1/close', '/v1/consolidations/C-A1', { occurred_at: hours(18) });
  await g.post('ops', '/v1/load-executions', '', { execution_id: 'X-1', consolidation_id: 'C-A1', kind: 'TENDER', facility: { location: origin, code: 'PVG-EASTERN' }, occurred_at: hours(18) });
  await g.post('ops', `${x}/start`, '"1"', { occurred_at: hours(18) });
  for (const [id, packs] of [['HA1', 6], ['HA2', 4]] as const) await g.post('ops', `${x}/loaded`, x, { lot_id: `L-${id}`, packs, evidence: proof('TRUCK-APP', `DLV-${id}`, 18), occurred_at: hours(18) });
  await g.post('ops', `${x}/close`, x, { evidence: proof('PVG-EASTERN', 'JJD-X-1', 18), occurred_at: hours(18) });
  const flown = new Date(at + departs * 3_600_000);
  const transport = `MU587/${String(flown.getUTCDate()).padStart(2, '0')}${flown.toLocaleString('en-US', { month: 'short', timeZone: 'UTC' }).toUpperCase()}`;
  for (const [fact, shipment, pieces, h] of [['ACCEPTED', '', 10, 19], ['MANIFESTED', '', 10, 19], ['DEPARTED', '', 8, 20], ['OFFLOADED', 'HA1', 2, 20]] as const)
    await g.post('ops', `${x}/carrier-evidence`, x, { fact, pieces, transport, ...(shipment ? { shipment_id: shipment } : {}), evidence: proof('MU-CARGO', `FSU-${fact}`, h), occurred_at: hours(h) });
  for (const id of ['HA1', 'HA2']) await g.post('ops', `/v1/shipments/${id}/load-evidence`, `/v1/shipments/${id}`, { occurred_at: hours(21) });
  const line = ((await g.get(x)).body.lines as Array<Record<string, any>>).find((l) => l.shipment_id === 'HA1')!.line_no;
  await g.post('ops', `${x}/unloaded`, x, { line_no: line, packs: 2, reason: 'OFFLOADED_BY_FORWARDER', evidence: proof('PVG-EASTERN', 'RELEASE-2CT', 22), occurred_at: hours(22) });
  console.log('walk: the ground laid through the API; HA1 has 2 cartons offloaded and taken back; the legal entity has no HAWB series');
});

// --- the walk, through the UI ---

async function as(browser: Browser, actor: string, role: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage();
  await page.goto('/login');
  await page.getByLabel('租户').fill(tenant!);
  await page.getByLabel('用户编号').fill(actor);
  await page.getByLabel('显示名').fill(actor);
  await page.getByLabel('角色').selectOption(role);
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
  return page;
}
async function axe(page: Page, name: string) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  const bad = r.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious');
  console.log(`axe ${name}: ${r.passes.length} rules passed, ${r.violations.length} findings, ${bad.length} critical or serious`);
  expect(bad.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`), `axe ${name}`).toEqual([]);
}
const dialog = (page: Page) => page.getByRole('dialog');
const field = (page: Page, label: string) => dialog(page).getByLabel(label, { exact: true });
const steps = (page: Page) => page.getByRole('table', { name: '步骤' });

async function attach(page: Page, shipment: string, houseBill = '') {
  await page.goto('/consolidations/C-A2?tab=houses');
  await page.getByRole('button', { name: '挂分单' }).click();
  await field(page, '货票').selectOption(shipment);
  if (houseBill) await field(page, '分单号').fill(houseBill);
  await dialog(page).getByRole('button', { name: '提交' }).click();
}

let stopped = '';
test('an attachment stops for want of a HAWB series; a colleague sees why and cannot go on with it', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await attach(o1, 'HB1');
  await expect(o1.getByRole('status').filter({ hasText: '停在第 3 步' })).toContainText('号段');
  await o1.getByRole('link', { name: '打开这个操作：续做或放弃' }).click();
  await expect(o1).toHaveURL(/\/operations\//);
  stopped = o1.url();
  await expect(o1.getByRole('heading', { name: '挂分单' })).toBeVisible();
  await expect(steps(o1).getByRole('row').filter({ hasText: '空运作业加分单' })).toContainText('被拒绝');
  await expect(steps(o1).getByRole('row').filter({ hasText: '挂进集拼' })).toContainText('已完成');
  await expect(o1.getByRole('region', { name: '要做什么' })).toContainText('HB1');
  await expect(o1.getByRole('button', { name: '续做' })).toBeVisible();
  await axe(o1, 'operation stopped');
  // nothing was put right: it stops at the same step, and says so
  await o1.getByRole('button', { name: '续做' }).click();
  await axe(o1, 'resume dialog');
  await dialog(o1).getByRole('button', { name: '续做' }).click();
  await expect(o1.getByRole('status').filter({ hasText: '续做后停在第 3 步' })).toBeVisible();
  const o2 = await as(browser, 'ops-2', 'ops');
  await o2.goto(stopped);
  await expect(o2.getByText('只有发起人 ops-1 能续做。')).toBeVisible();
  for (const name of ['续做', '放弃', '代为放弃']) await expect(o2.getByRole('button', { name, exact: true })).toHaveCount(0);
  console.log('walk: HB1’s attachment stopped at its third step for want of a HAWB series, and again when gone on with too early; ops-2 sees it and may do nothing');
});

test('the same person goes on with it from another browser, from the to-do, once the series is registered', async ({ browser }) => {
  const device = await as(browser, 'ops-1', 'ops'); // a context of its own: nothing kept from the first
  const todo = device.getByRole('row').filter({ hasText: '一步操作中途停止' }).first();
  await expect(todo).toBeVisible();
  await todo.getByRole('button').last().click();
  await expect(device).toHaveURL(stopped);
  const operation = device.url();
  await device.getByLabel('当前法人').selectOption('LE');
  await device.goto('/hawb-series');
  await device.getByRole('button', { name: '登记号段' }).click();
  await field(device, '模板').fill('SHA{seq:7}');
  await field(device, '起始号').fill('201');
  await dialog(device).getByRole('button', { name: '提交' }).click();
  await expect(dialog(device).getByRole('status').last()).toContainText('已提交');
  await device.goto(operation);
  await device.getByRole('button', { name: '续做' }).click();
  await expect(dialog(device)).toContainText('已做 2 步，从第 3/3 步“空运作业加分单”接着做');
  await dialog(device).getByRole('button', { name: '续做' }).click();
  await expect(device.getByRole('status').filter({ hasText: '续做完成：每一步都做了' })).toBeVisible();
  await expect(steps(device).getByRole('row').filter({ hasText: '已完成' })).toHaveCount(3);
  await expect(device.getByRole('button', { name: '续做' })).toHaveCount(0);
  await axe(device, 'operation done');
  console.log('walk: from another browser ops-1 opened it from the to-do, registered the series and went on: 3 of 3 steps done');
});

test('a supervisor gives another person’s operation up, with a reason; the list by state, by person, by shipment', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await attach(o1, 'HC1', 'SHA0000101'); // HA1's number
  await expect(o1.getByRole('status').filter({ hasText: '停在第 3 步' })).toBeVisible();
  const lead = await as(browser, 'lead-1', 'ops-supervisor');
  await lead.goto('/operations');
  const list = lead.getByRole('table', { name: '一步操作' });
  await expect(list.getByRole('row').filter({ hasText: 'HC1' })).toContainText('停住了');
  await expect(list.getByRole('row').filter({ hasText: 'HB1' })).toHaveCount(0); // done: not in the list of the ones not finished
  await axe(lead, 'operations');
  await list.getByRole('row').filter({ hasText: 'HC1' }).getByRole('link').first().click();
  await lead.getByRole('button', { name: '代为放弃' }).click();
  await expect(dialog(lead)).toContainText('这是代 ops-1 放弃');
  await dialog(lead).getByRole('button', { name: '提交' }).click();
  await expect(dialog(lead).getByRole('alert')).toContainText('请填写原因');
  await field(lead, '原因').fill('分单号写错了，换号重新挂');
  await axe(lead, 'abandon dialog');
  await dialog(lead).getByRole('button', { name: '提交' }).click();
  await expect(lead.getByRole('status').filter({ hasText: '已放弃。做过的步骤保留。' })).toBeVisible();
  await expect(lead.getByRole('region', { name: '概况' })).toContainText('lead-1（代 ops-1）');
  await lead.goto('/operations?state=ALL');
  await lead.getByLabel('货票', { exact: true }).fill('HB1');
  await lead.getByRole('button', { name: '筛选' }).click();
  await expect(list.getByRole('row').filter({ hasText: 'HB1' })).toContainText('3/3 步已做');
  await expect(list.getByRole('row').filter({ hasText: 'HC1' })).toHaveCount(0);
  await lead.goto('/operations?state=ABANDONED&by=ops-1');
  await expect(list.getByRole('row').filter({ hasText: 'HC1' })).toContainText('已放弃');
  console.log('walk: HC1’s attachment stopped on a HAWB number in use; lead-1 gave it up on behalf of ops-1 with a reason; the list filtered by state, person and shipment');
});

test('HB1 linked to a booking’s line, then short-shipped: four cartons stay, two go to another consolidation', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/shipments/HB1?tab=execution');
  await o1.getByRole('button', { name: '关联舱位' }).click();
  await expect(dialog(o1)).toContainText('还没有关联');
  await field(o1, '订舱和行').selectOption('BK-2|1');
  await axe(o1, 'link capacity');
  await dialog(o1).getByRole('button', { name: '提交' }).click();
  await expect(dialog(o1).getByRole('status').last()).toContainText('已提交');
  await dialog(o1).getByRole('button', { name: '关闭' }).last().click();
  await expect(o1.getByRole('table', { name: '舱位关联' })).toContainText('BK-2 · 1');
  await o1.getByRole('button', { name: '短装' }).click();
  await field(o1, '留下的件数').fill('6');
  await field(o1, '留下的毛重（公斤）').fill('200');
  await field(o1, '新货票号').fill('HB1-2');
  await field(o1, '新货票去哪个集拼').selectOption('C-A3');
  await field(o1, '原因').fill('发货人少送了两件，明天补送');
  await dialog(o1).getByRole('button', { name: '提交' }).click();
  await expect(dialog(o1).getByRole('alert')).toContainText('留下的件数写 1 到 5 的整数');
  await field(o1, '留下的件数').fill('4');
  await expect(dialog(o1).getByRole('status', { name: '走的' })).toContainText('2 件');
  await expect(dialog(o1).getByRole('status', { name: '走的' })).toContainText('100 公斤');
  await axe(o1, 'short-ship');
  await dialog(o1).getByRole('button', { name: '提交' }).click();
  await expect(o1).toHaveURL(/\/operations\//);
  await expect(o1.getByRole('heading', { name: '短装' })).toBeVisible();
  await expect(o1.getByRole('region', { name: '概况' })).toContainText('已完成');
  await expect(o1.getByRole('region', { name: '要做什么' })).toContainText('200 公斤');
  await o1.goto('/shipments/HB1-2?tab=membership');
  await expect(o1.getByText(/现在在集拼 C-A3/)).toBeVisible();
  console.log('walk: HB1 linked to BK-2 line 1, short-shipped 6 → 4 cartons in one step; HB1-2 with 2 cartons, 100 kg, on C-A3');
});

test('HA1’s offloaded cartons re-planned from the offloaded list: moved to a new lot, labelled and weighed, on C-A2’s flight', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/exceptions');
  const row = o1.getByRole('table', { name: '被拉下还没走的件' }).getByRole('row').filter({ hasText: 'HA1' });
  await row.getByRole('button', { name: '甩货改配' }).click();
  await expect(field(o1, '留下的件数')).toHaveValue('4'); // what is loaded now
  await field(o1, '留下的毛重（公斤）').fill('200');
  await field(o1, '新货票号').fill('HA1-2');
  await field(o1, '新货票去哪个集拼').selectOption('C-A2');
  await field(o1, '订舱和行').selectOption('BK-2|1');
  await expect(dialog(o1)).toContainText('走的件里至少有 2 件是已收的');
  await field(o1, '原因').fill('两件改走 C-A2 的航班');
  await dialog(o1).getByRole('button', { name: '提交' }).click(); // the received ones left out: refused, not sent
  await expect(dialog(o1).getByRole('alert')).toContainText('走的件里至少有 2 件是仓库已收的');
  await field(o1, '走的件里已收几件').fill('2');
  await field(o1, '新批次号').fill('L-HA1-2');
  await field(o1, '新标签编号').fill('LBL-HA1-2');
  await dialog(o1).getByRole('group', { name: '换标签的证据' }).getByLabel('证据编号').fill('RELABEL-HA1-2');
  await field(o1, '称得的毛重（公斤）').fill('100');
  await dialog(o1).getByRole('group', { name: '走的件称重' }).getByLabel('证据编号').fill('WEIGH-HA1-2');
  await axe(o1, 're-plan');
  await dialog(o1).getByRole('button', { name: '提交' }).click();
  await expect(o1).toHaveURL(/\/operations\//);
  await expect(o1.getByRole('heading', { name: '甩货改配' })).toBeVisible();
  await expect(o1.getByRole('region', { name: '概况' })).toContainText('已完成');
  await expect(steps(o1).getByRole('row').filter({ hasText: '已收的件转到新批次' })).toContainText('已完成');
  await o1.goto('/cargo-lots/L-HA1-2');
  await expect(o1.getByRole('heading', { name: 'L-HA1-2' })).toBeVisible();
  await o1.goto('/shipments/HA1-2?tab=execution');
  await expect(o1.getByRole('table', { name: '舱位关联' })).toContainText('BK-2 · 1');
  await o1.goto('/exceptions');
  await expect(o1.getByRole('table', { name: '被拉下还没走的件' }).getByRole('row').filter({ hasText: 'HA1' })).toHaveCount(0);
  console.log('walk: HA1 re-planned 6 → 4 from the offloaded list; HA1-2 with 2 cartons in L-HA1-2, weighed 100 kg, on C-A2 and BK-2 line 1; no piece waits any more');
});

test('a carrier’s schedule change: the operation’s page says the new times and cut-offs that were asked for', async ({ browser, request }) => {
  const g = new Ground(request, 'later');
  const evidence = await g.mail('BK-2 delayed', 25);
  const etd = hours(departs + 30);
  const op = await g.post('ops', '/v1/operations/follow-booking-change', '', { booking_id: 'BK-2', reason: 'SCHEDULE_CHANGE', answer: { channel: 'EMAIL', evidence, reason_text: 'aircraft rotation' },
    lines: [{ capacity: { pieces: 20, gross_weight: kg(1000) }, legs: [{ loading: iata('PVG'), discharge: iata('JFK'), flight: 'MU589', etd, eta: hours(departs + 44), cut_offs: [{ kind: 'CARGO_ACCEPTANCE', at: hours(departs + 24), time_zone: 'Asia/Shanghai' }] }] }], occurred_at: new Date().toISOString() });
  expect(op.state, JSON.stringify(op.steps)).toBe('DONE');
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto(`/operations/${op.operation_id}`);
  const asked = o1.getByRole('region', { name: '要做什么' });
  const china = (t: string) => `${new Date(t).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })} 北京时间`;
  await expect(asked).toContainText(`开航 ${china(etd)}`);
  await expect(asked).toContainText(`截止：`);
  await expect(asked).toContainText(china(hours(departs + 24)));
  await expect(asked).toContainText('承运人的原因 aircraft rotation');
  await axe(o1, 'booking change');
  await o1.goto('/operations?state=ALL&booking=BK-2');
  await expect(o1.getByRole('table', { name: '一步操作' }).getByRole('row').filter({ hasText: '→ BK-2' }).first()).toBeVisible();
  console.log('walk: BK-2 delayed by its carrier in one step; the page says the new departure, arrival and cut-off; the list names the booking a split went to');
});
