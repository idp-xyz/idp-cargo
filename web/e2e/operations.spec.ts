import { expect, test, type Browser, type Page } from '@playwright/test';
import { Ground, axe, booked, consolidation, departs, dialog, field, flightOf, forwarder, hours, house, iata, kg, proof, received, signedIn, tendered } from './ground';

// V2.189 (验收标准_阶段11_界面.md 二十 10): the one-step operations, in a tenant of its own (TENANT_OPERATIONS). The ground is
// laid through the API as the stage 4 walk lays it: a forwarder without a HAWB series, houses HA1 and HA2 flown on C-A1
// with two of HA1's cartons offloaded and taken back, C-A2 and C-A3 open. Then through the UI: HB1's attachment stops for
// want of a series, seen but not gone on with by a colleague, gone on with by the same person from another browser once the
// series is registered; HC1's stops on a HAWB number in use and a supervisor gives it up on behalf; HB1 linked to a
// booking's line, then short-shipped; HA1's cartons re-planned from the offloaded list; axe on every page.

const tenant = process.env.TENANT_OPERATIONS ?? '';
test.skip(!tenant, 'TENANT_OPERATIONS names a tenant of its own, made here');
test.describe.configure({ mode: 'serial' });

test('the ground: HA1 and HA2 flown on C-A1, two of HA1’s cartons offloaded and taken back; C-A2 and C-A3 open; no HAWB series', async ({ request }) => {
  test.setTimeout(120_000);
  const g = new Ground(request, tenant);
  await forwarder(g);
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
  const cartons = [['HA1', 6, 300], ['HA2', 4, 200]] as const;
  await received(g, 'C-A1', cartons);
  // the first day: tendered; 8 fly, 2 of HA1's are offloaded, and the forwarder takes them back
  await tendered(g, 'C-A1', 'X-1', cartons);
  const x = '/v1/load-executions/X-1';
  const transport = flightOf('MU587', departs);
  for (const [fact, shipment, pieces, h] of [['ACCEPTED', '', 10, 19], ['MANIFESTED', '', 10, 19], ['DEPARTED', '', 8, 20], ['OFFLOADED', 'HA1', 2, 20]] as const)
    await g.post('ops', `${x}/carrier-evidence`, x, { fact, pieces, transport, ...(shipment ? { shipment_id: shipment } : {}), evidence: proof('MU-CARGO', `FSU-${fact}`, h), occurred_at: hours(h) });
  for (const id of ['HA1', 'HA2']) await g.post('ops', `/v1/shipments/${id}/load-evidence`, `/v1/shipments/${id}`, { occurred_at: hours(21) });
  const line = ((await g.get(x)).body.lines as Array<Record<string, any>>).find((l) => l.shipment_id === 'HA1')!.line_no;
  await g.post('ops', `${x}/unloaded`, x, { line_no: line, packs: 2, reason: 'OFFLOADED_BY_FORWARDER', evidence: proof('PVG-EASTERN', 'RELEASE-2CT', 22), occurred_at: hours(22) });
  console.log('walk: the ground laid through the API; HA1 has 2 cartons offloaded and taken back; the legal entity has no HAWB series');
});

// --- the walk, through the UI ---

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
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
  const g = new Ground(request, tenant, 'later');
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
