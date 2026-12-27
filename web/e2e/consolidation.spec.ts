import { test, expect, type Browser, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import { person } from './ground';

// The browser walk of V2.182 (验收标准_阶段11_界面.md 十三 12), on a real cargo-api and database, in a tenant of its own made
// here through the UI: the legal entity, a customer, an airline with its IATA codes, a rate card, a quote, an order, two
// shipments planned and confirmed (V2.180's and V2.181's pages); then a consolidation, its houses attached in one step, a
// booking sent and confirmed with the carrier's mail, the carrier's change followed in one step, a house changed to
// another consolidation, another detached and recorded in FUL, the consolidation amended; refusals, a version conflict,
// a reason required, the lists by legal entity, the warehouse reading only, axe on every page, a house attached by
// keyboard alone.

const tenant = process.env.TENANT_CONSOL || `ui182-${Date.now().toString(36)}`;
test.describe.configure({ mode: 'serial' });

async function axe(page: Page, name: string) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  const bad = r.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious');
  console.log(`axe ${name}: ${r.passes.length} rules passed, ${r.violations.length} findings, ${bad.length} critical or serious`);
  for (const v of r.violations) console.log(`  ${v.impact} ${v.id}: ${v.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(' | ')}`);
  expect(bad.map((v) => v.id), `axe ${name}`).toEqual([]);
}

async function signIn(page: Page, actor: string, role: string) {
  await page.goto('/login');
  await page.getByLabel('租户').fill(tenant);
  await page.getByLabel('用户编号').fill(actor);
  await page.getByLabel('显示名').fill(actor);
  await page.getByLabel('角色').selectOption(role);
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
}

async function as(browser: Browser, actor: string, role: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage();
  await signIn(page, actor, role);
  return page;
}

const dialog = (page: Page) => page.getByRole('dialog');
const field = (page: Page, label: string) => dialog(page).getByLabel(label, { exact: true });
const evidence = (page: Page, text: string) => field(page, '编号或说明').fill(text);
async function submit(page: Page, expectDone = true) {
  await dialog(page).getByRole('button', { name: '提交' }).click();
  if (expectDone) await expect(dialog(page).getByRole('status').last()).toContainText('已提交');
}
/** Submits, and when the record moved meanwhile (the worker refreshing it, another person) re-reads and submits again,
 * as a person would; a refusal is accepted as an answer when refusals are allowed. */
async function submitFresh(page: Page, refusalAllowed = false) {
  const done = dialog(page).getByRole('status').filter({ hasText: '已提交' });
  const conflict = dialog(page).getByRole('alert').filter({ hasText: '被改过' });
  const refused = dialog(page).getByRole('alert');
  for (let i = 0; i < 3; i++) {
    await dialog(page).getByRole('button', { name: '提交' }).click();
    await expect(refusalAllowed ? done.or(refused) : done.or(conflict)).toBeVisible();
    if ((await conflict.count()) === 0) break;
    await dialog(page).getByRole('button', { name: '重新读取' }).click();
  }
  if (!refusalAllowed) await expect(done).toBeVisible();
}
async function closeDialog(page: Page) {
  await dialog(page).getByRole('button', { name: /关闭|取消/ }).last().click();
  await expect(dialog(page)).toHaveCount(0);
}
const day = (offset: number) => new Date(Date.now() + offset * 86_400_000 + 8 * 3_600_000).toISOString().slice(0, 10);
const mail = (name: string) => ({ name: `${name}.eml`, mimeType: 'message/rfc822', buffer: Buffer.from(`From: booking@airline.example\r\nSubject: ${name}\r\n\r\n${name} ${tenant}\r\n`) });
async function attachMail(page: Page, name: string) {
  await field(page, '证据文件').setInputFiles(mail(name));
  await expect(dialog(page).getByText(/已存：/)).toBeVisible();
}

async function party(page: Page, id: string, name: string, roles: string[], ids: Array<[type: string, country: string, value: string]>) {
  await page.goto('/parties');
  await page.getByRole('button', { name: '新建交易方' }).click();
  await field(page, '代码').fill(id);
  await field(page, '法定名称').fill(name);
  await submit(page, false);
  await expect(page.getByRole('heading', { name })).toBeVisible();
  if (ids.length === 0) {
    await page.getByRole('button', { name: '记录证件' }).click();
    await field(page, '确认没有这种证件').check();
    await evidence(page, `${id} 没有统一社会信用代码`);
    await submit(page);
    await closeDialog(page);
  }
  for (const [type, country, value] of ids) {
    await page.getByRole('button', { name: '记录证件' }).click();
    await field(page, '证件种类').selectOption(type);
    await field(page, '签发国家或地区').fill(country);
    await field(page, '号码').fill(value);
    await evidence(page, `${id} ${type}`);
    await submit(page);
    await closeDialog(page);
  }
  await page.getByRole('button', { name: '启用' }).click();
  await evidence(page, `资料审核 ${id}`);
  await submit(page);
  await closeDialog(page);
  for (const role of roles) {
    await page.getByRole('button', { name: '批准角色' }).click();
    await field(page, '法人').selectOption('LE-SH');
    await field(page, '角色').selectOption(role);
    await evidence(page, `合同 ${id}-${role}`);
    await submit(page);
    await closeDialog(page);
  }
}

test('the ground through the earlier pages: a customer, an airline, a quote, an order, two shipments planned and confirmed', async ({ browser }) => {
  test.setTimeout(180_000);
  const a1 = await as(browser, 'admin-1', 'admin');
  await a1.goto('/legal-entities');
  await a1.getByRole('button', { name: '登记法人' }).click();
  await field(a1, '代码').fill('LE-SH');
  await field(a1, '登记名称').fill('上海测试货运代理有限公司');
  await evidence(a1, '营业执照 91310000MA1TEST');
  await submit(a1);
  await closeDialog(a1);
  await a1.getByRole('link', { name: 'LE-SH' }).click();
  await a1.getByRole('button', { name: '核实' }).click();
  await submit(a1);
  await closeDialog(a1);
  await party(a1, 'P-ACME', '艾克美贸易有限公司', ['CUSTOMER'], [['CN_USCC', 'CN', '91310000MA1ACME016']]);
  await party(a1, 'P-MU', '中国东方航空', ['CARRIER'], [['IATA_AIRLINE', 'ZZ', 'MU'], ['IATA_AWB_PREFIX', 'ZZ', '781']]);
  await party(a1, 'P-COSCO', '中远海运集装箱运输', ['CARRIER'], []);
  // a rate card and a quote (V2.181)
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  await o1.goto('/rate-cards');
  await o1.getByRole('button', { name: '新建价卡' }).click();
  await field(o1, '价卡号').fill('T-AIR');
  await field(o1, '名称').fill('上海空运运价');
  await submit(o1, false);
  await o1.getByRole('button', { name: '起草版本' }).click();
  await field(o1, '币种').selectOption('CNY');
  await field(o1, '来源').fill('2026 年 12 月运价表');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '加条目' }).click();
  await field(o1, '起运地').fill('CNPVG');
  await field(o1, '目的地').fill('DEFRA');
  await field(o1, '费用代码').selectOption('AIR_FREIGHT');
  await field(o1, '单价').fill('30');
  await submit(o1);
  await closeDialog(o1);
  const s1 = await as(browser, 'sup-1', 'ops-supervisor');
  await s1.goto('/rate-cards/T-AIR');
  await s1.getByRole('button', { name: '发布', exact: true }).click();
  await submit(s1);
  await closeDialog(s1);
  await o1.goto('/quotes');
  await o1.getByRole('button', { name: '新建报价' }).click();
  await field(o1, '客户').selectOption('P-ACME');
  await field(o1, '起运地').fill('CNPVG');
  await field(o1, '目的地').fill('DEFRA');
  await field(o1, '件数').fill('10');
  await field(o1, '毛重（公斤）').fill('500');
  await dialog(o1).getByRole('button', { name: '计价' }).click();
  await field(o1, 'AIR_FREIGHT 的成本（CNY）').fill('9000');
  await field(o1, '报价号').fill('Q-1');
  await field(o1, '有效期到').fill(day(30));
  await submit(o1, false);
  await o1.getByRole('button', { name: '客户接受' }).click();
  await evidence(o1, '客户签回 2026-12-23');
  await submit(o1);
  await closeDialog(o1);
  // an order of two lines, an allocation of each, a shipment of each, planned and confirmed
  await o1.getByRole('button', { name: '建订单' }).click();
  await field(o1, '订单号').fill('O-1');
  await field(o1, '货物描述').fill('机器零件');
  await field(o1, '件数').fill('6');
  await field(o1, '毛重（公斤）').fill('300');
  await field(o1, '运输方式').selectOption('AIR');
  await field(o1, '装箱方式').selectOption('LOOSE');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'O-1' })).toBeVisible();
  await o1.getByRole('tab', { name: '货物行' }).click();
  await o1.getByRole('button', { name: '加货物行' }).click();
  await field(o1, '货物描述').fill('备件');
  await field(o1, '件数').fill('4');
  await field(o1, '毛重（公斤）').fill('200');
  await field(o1, '原因').fill('客户追加备件');
  await submit(o1);
  await closeDialog(o1);
  for (const [line, ob, sh, packs, kg] of [['1', 'O-1-1', 'SH-1', '6', '300'], ['2', 'O-1-2', 'SH-2', '4', '200']] as const) {
    await o1.goto('/orders/O-1?tab=fulfilment');
    await o1.getByRole('button', { name: '分配', exact: true }).click();
    await field(o1, '货物行').selectOption(line);
    await field(o1, '分配号').fill(ob);
    await field(o1, '件数').fill(packs);
    await field(o1, '毛重（公斤）').fill(kg);
    await submit(o1);
    await closeDialog(o1);
    await o1.getByRole('table', { name: '履约分配' }).getByRole('row').filter({ hasText: ob }).getByRole('button', { name: '预留给货票' }).click();
    await field(o1, '货票号').fill(sh);
    await submit(o1);
    await closeDialog(o1);
    await o1.getByRole('table', { name: '货票预留' }).getByRole('row').filter({ hasText: sh }).getByRole('button', { name: '建货票' }).click();
    await submit(o1);
    await closeDialog(o1);
    await o1.goto(`/shipments/${sh}`);
    await o1.getByRole('button', { name: '改计划' }).click();
    await field(o1, '运输方式').selectOption('AIR');
    await field(o1, '装箱方式').selectOption('LOOSE');
    await field(o1, '起运地').fill('CNPVG');
    await field(o1, '目的地').fill('DEFRA');
    await field(o1, '出发窗口从').fill(`${day(3)}T08:00`);
    await field(o1, '出发窗口到').fill(`${day(6)}T08:00`);
    await field(o1, '原因').fill('按客户要求的出发时间');
    await submit(o1);
    await closeDialog(o1);
    await o1.getByRole('button', { name: '确认计划' }).click();
    await submit(o1);
    await closeDialog(o1);
  }
  console.log('walk: LE-SH, P-ACME (customer), P-MU (carrier, MU 781); T-AIR published; Q-1 accepted; O-1 with SH-1 (6 pk) and SH-2 (4 pk) planned and confirmed CNPVG → DEFRA');
});

test('a consolidation: made, both houses attached in one step', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  for (const id of ['C-1', 'C-2']) {
    await o1.goto('/consolidations');
    await o1.getByRole('button', { name: '新建集拼' }).click();
    await field(o1, '集拼号').fill(id);
    await field(o1, '起运机场').fill('PVG');
    await field(o1, '目的机场').fill('FRA');
    await field(o1, '计划出发').fill(`${day(4)}T10:00`);
    await field(o1, '截单时间').fill(`${day(3)}T20:00`);
    await submit(o1, false);
    await expect(o1.getByRole('heading', { name: id })).toBeVisible();
  }
  await axe(o1, 'consolidation');
  await o1.goto('/consolidations/C-1?tab=houses');
  for (const sh of ['SH-1', 'SH-2']) {
    await o1.getByRole('button', { name: '挂分单' }).click();
    await field(o1, '货票').selectOption(sh);
    await submit(o1, false);
    await expect(o1.getByRole('status').filter({ hasText: '已完成：每一步都做了' })).toBeVisible();
    await o1.getByRole('button', { name: '收起' }).click();
  }
  await expect(o1.getByRole('table', { name: '分单与货物' })).toContainText('SH-2');
  await axe(o1, 'consolidation houses');
  await o1.goto('/consolidations');
  await expect(o1.getByRole('link', { name: 'C-1', exact: true })).toBeVisible();
  await axe(o1, 'consolidations');
  console.log('walk: C-1 and C-2 PVG → FRA made; SH-1 and SH-2 attached to C-1 in one step each (DONE)');
});

test('a booking: drafted from the workbench, sent with the mail, confirmed with the MAWB; the carrier’s change followed in one step', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/consolidations/C-1?tab=bookings');
  await o1.getByRole('button', { name: '新建订舱' }).click();
  await field(o1, '订舱号').fill('BK-1');
  await field(o1, '承运人').selectOption('P-MU');
  await field(o1, '起飞机场').fill('PVG');
  await field(o1, '到达机场').fill('FRA');
  await field(o1, '航班').fill('MU219');
  await field(o1, '出发日期').fill(day(4));
  await field(o1, '件数').fill('10');
  await field(o1, '毛重（公斤）').fill('500');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'BK-1' })).toBeVisible();
  await axe(o1, 'booking');
  await o1.getByRole('button', { name: '记已发送' }).click();
  await attachMail(o1, 'request-BK-1');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '承运人确认' }).click();
  await attachMail(o1, 'confirmation-BK-1');
  await field(o1, '编号').fill('781-12345675');
  await field(o1, '开航时间').fill(`${day(4)}T10:00`);
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText('781-12345675').first()).toBeVisible();
  await o1.getByRole('tab', { name: '舱位' }).click();
  await expect(o1.getByText(/第 1 行：10 件/)).toBeVisible();
  await axe(o1, 'booking capacity');
  // the carrier moves it to the next day's flight: followed in one step (BOOK, then AIR or SEA, then FUL for each house)
  await o1.getByRole('button', { name: '承运人变更' }).click();
  await field(o1, '变更的原因').selectOption('SCHEDULE_CHANGE');
  await attachMail(o1, 'change-BK-1');
  await field(o1, '承运人说的原因').fill('航司换到第二天的航班');
  await field(o1, '航班').fill('MU221');
  await field(o1, '开航时间').fill(`${day(5)}T10:00`);
  await submit(o1, false);
  // every step done, the new flight in force (the review's M1: a STOPPED record shows the same region)
  await expect(o1.getByRole('region', { name: /一步操作：跟订舱变更/ }).getByRole('status')).toContainText('已完成：每一步都做了');
  await expect(o1.getByText(/MU221/).first()).toBeVisible();
  await axe(o1, 'booking change followed');
  // the cancellation asked for, which the carrier declines: the booking is confirmed as it was, its flight too (V2.201)
  await o1.getByRole('button', { name: '要求取消' }).click();
  await attachMail(o1, 'cancel-BK-1');
  await field(o1, '原因').fill('客户想改期');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('button', { name: '承运人变更' })).toHaveCount(0);
  await o1.getByRole('button', { name: '取消被拒' }).click();
  await expect(dialog(o1)).toContainText('订舱回到要求取消以前的状态，舱位不变');
  await attachMail(o1, 'cancel-refused-BK-1');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('承运人说的原因'); // asked before sending
  await field(o1, '承运人说的原因').fill('货已进站，不能取消');
  await axe(o1, 'a cancellation refused');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('button', { name: '承运人变更' })).toBeVisible();
  await expect(o1.getByRole('button', { name: '取消被拒' })).toHaveCount(0);
  await expect(o1.getByText(/MU221/).first()).toBeVisible();
  // a sea booking of equipment only, from a sea consolidation (the review's M2)
  await o1.goto('/consolidations');
  await o1.getByRole('button', { name: '新建集拼' }).click();
  await field(o1, '集拼号').fill('C-S');
  await field(o1, '运输方式').selectOption('SEA');
  await field(o1, '法人').selectOption('LE-SH'); // this sign-in has chosen none in the title bar
  await field(o1, '起运地').fill('CNSHA');
  await field(o1, '目的地').fill('DEHAM');
  await field(o1, '计划出发').fill(`${day(10)}T18:00`);
  await field(o1, '截单时间').fill(`${day(8)}T12:00`);
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'C-S' })).toBeVisible();
  await o1.goto('/consolidations/C-S?tab=bookings');
  await o1.getByRole('button', { name: '新建订舱' }).click();
  await field(o1, '订舱号').fill('BK-S');
  await field(o1, '承运人').selectOption('P-COSCO');
  await field(o1, '装货港').fill('CNSHA');
  await field(o1, '卸货港').fill('DEHAM');
  await field(o1, '船名').fill('COSCO SHIPPING ARIES');
  await field(o1, '航次').fill('041W');
  await field(o1, '出发日期').fill(day(10));
  await expect(field(o1, '件数')).toHaveCount(0); // an equipment booking takes the equipment only
  await field(o1, '箱').fill('45G1 x1');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'BK-S' })).toBeVisible();
  await o1.goto('/bookings');
  await expect(o1.getByRole('link', { name: 'BK-1', exact: true })).toBeVisible();
  await axe(o1, 'bookings');
  console.log('walk: BK-1 drafted from C-1, sent and confirmed (MAWB 781-12345675) with the carrier’s mail uploaded; the schedule change to MU221 followed in one step (DONE); its cancellation asked for and declined by the carrier: confirmed as it was; BK-S, a sea equipment booking, drafted from C-S');
});

test('houses: one changed to another consolidation in one step, one detached and recorded in FUL; the consolidation amended', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/consolidations/C-1?tab=houses');
  const row = (sh: string) => o1.getByRole('table', { name: '分单与货物' }).getByRole('row').filter({ hasText: sh });
  await row('SH-2').getByRole('button', { name: '换集拼' }).click();
  await field(o1, '换到的集拼').selectOption('C-2');
  await submit(o1, false);
  await expect(o1.getByRole('region', { name: /一步操作：换集拼/ })).toBeVisible();
  await o1.getByRole('button', { name: '收起' }).click();
  await row('SH-1').getByRole('button', { name: '移出' }).click();
  await field(o1, '原因').selectOption('OTHER');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('说明'); // OTHER needs its text, asked before sending
  await field(o1, '说明').fill('客户改走海运');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('heading', { name: '在货票上记下移出' })).toBeVisible(); // the second half opens
  await closeDialog(o1); // left for later: the shipment's page offers it
  await expect(row('SH-1')).toHaveCount(0);
  await o1.goto('/shipments/SH-1');
  await expect(o1.getByRole('region', { name: '集拼的记录' })).toContainText('集拼那边已经不在了');
  await o1.getByRole('button', { name: '记下离开 C-1' }).click();
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('region', { name: '集拼的记录' })).toHaveCount(0);
  await o1.goto('/consolidations/C-1?tab=houses');
  await o1.getByRole('button', { name: '修改' }).click();
  await field(o1, '截单时间').fill(`${day(3)}T18:00`);
  await field(o1, '原因').fill('航司提前截单');
  await submit(o1);
  await closeDialog(o1);
  console.log('walk: SH-2 changed to C-2 in one step; SH-1 detached (OTHER with its text), its FUL record left, then recorded from the shipment page; C-1 amended');
});

test('refusals, a version conflict, a reason; the lists; the warehouse reads only; a house attached by keyboard alone', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  const o2 = await as(browser, 'ops-2', 'ops');
  // refused: a consolidation with a house attached is not cancelled, in Chinese by its code
  await o1.goto('/consolidations/C-2');
  await o1.getByRole('button', { name: '取消集拼' }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('原因'); // asked first
  await field(o1, '原因').fill('航线取消');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('集拼上还挂着分单');
  await closeDialog(o1);
  // two people amend C-2 at once: the second is told and re-reads
  await o2.goto('/consolidations/C-2');
  await o1.getByRole('button', { name: '修改' }).click();
  await o2.getByRole('button', { name: '修改' }).click();
  await field(o1, '截单时间').fill(`${day(3)}T19:00`);
  await field(o2, '计划出发').fill(`${day(4)}T11:00`);
  for (const [p, why] of [[o1, '航司通知改截单时间'], [o2, '客户要求晚一点出发']] as const) await field(p, '原因').fill(why);
  await submit(o1);
  await closeDialog(o1);
  await submit(o2, false);
  await expect(dialog(o2).getByRole('alert')).toContainText('被改过');
  await dialog(o2).getByRole('button', { name: '重新读取' }).click();
  await expect(dialog(o2)).toContainText('已重新读取');
  await closeDialog(o2);
  // the lists under the title bar's legal entity
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  await o1.goto('/consolidations');
  await expect(o1.getByLabel('法人', { exact: true })).toHaveValue('LE-SH');
  await expect(o1.getByRole('link', { name: 'C-2', exact: true })).toBeVisible();
  // finance reads consolidations and bookings only: no button (the warehouse holds phy:* and may change a consolidation,
  // but reads bookings only)
  const f = await as(browser, 'fin-1', 'finance');
  await f.goto('/consolidations/C-2');
  await expect(f.getByRole('heading', { name: 'C-2' })).toBeVisible();
  for (const name of ['修改', '关闭', '取消集拼', '挂分单']) await expect(f.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(f, 'consolidation (finance)');
  const w = await as(browser, 'wh-1', 'warehouse');
  await w.goto('/bookings/BK-1');
  for (const name of ['承运人变更', '要求变更', '要求取消']) await expect(w.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(w, 'booking (warehouse)');
  // the keyboard alone: SH-1 attached to C-2
  await o1.goto('/consolidations/C-2?tab=houses');
  await o1.getByRole('button', { name: '挂分单' }).focus();
  await o1.keyboard.press('Enter');
  await expect(dialog(o1)).toBeVisible();
  await o1.keyboard.press('Tab'); // the shipment
  for (let i = 0; i < 6 && (await o1.evaluate(() => (document.activeElement as HTMLSelectElement | null)?.tagName)) !== 'SELECT'; i++) await o1.keyboard.press('Tab');
  await o1.keyboard.press('ArrowDown');
  for (let i = 0; i < 12; i++) {
    if ((await o1.evaluate(() => document.activeElement?.textContent ?? '')) === '提交') break;
    await o1.keyboard.press('Tab');
  }
  await o1.keyboard.press('Enter');
  await expect(o1.getByRole('status').filter({ hasText: '已完成：每一步都做了' })).toBeVisible();
  console.log('walk: cancelling C-2 asked why, then was refused (houses attached); a concurrent amendment was told and re-read; finance saw no consolidation button, the warehouse no booking button; SH-1 attached to C-2 by keyboard alone');
});

// --- V2.183 (验收标准_阶段11_界面.md 十四 13): the air movement of C-1 and the ocean movement of C-S, on the pages above ---

/** Tries to finalize an air movement's doc facts: AIR first answers that FUL's evidence of the moved house is behind
 * PHY's; FUL takes it (取装载证据) and the house is refreshed (or AIR says nothing changed); AIR then refuses the
 * house's planned quantities, which only the warehouse's receipt replaces (V2.184). */
async function finalizeRefused(page: Page, shipment: string) {
  const row = () => page.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: shipment });
  const answer = () => dialog(page).getByRole('status').filter({ hasText: '已提交' }).or(dialog(page).getByRole('alert'));
  await page.getByRole('button', { name: '定稿单证事实' }).click();
  await submit(page, false);
  await expect(dialog(page).getByRole('alert')).toContainText('EVIDENCE_NOT_IN_STEP');
  await closeDialog(page);
  await row().getByRole('button', { name: '取装载证据' }).click();
  await submit(page);
  await closeDialog(page);
  await row().getByRole('button', { name: '刷新' }).click();
  await submit(page, false);
  await expect(answer()).toBeVisible();
  await closeDialog(page);
  await page.getByRole('button', { name: '定稿单证事实' }).click();
  await submit(page, false);
  await expect(dialog(page).getByRole('alert')).toContainText('planned quantities');
  await closeDialog(page);
}

test('an air movement: the houses back on C-1, the HAWB series, AM-1 opened on BK-1, a HAWB drawn by keyboard alone; a reason asked, refused, a conflict told; the evidence taken', async ({ browser }) => {
  test.setTimeout(120_000);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  // SH-1 and SH-2 back to C-1 in one step each (V2.182's page): the movement's houses
  for (const sh of ['SH-1', 'SH-2']) {
    await o1.goto('/consolidations/C-2?tab=houses');
    await o1.getByRole('table', { name: '分单与货物' }).getByRole('row').filter({ hasText: sh }).getByRole('button', { name: '换集拼' }).click();
    await field(o1, '换到的集拼').selectOption('C-1');
    await submit(o1, false);
    await expect(o1.getByRole('region', { name: /一步操作：换集拼/ }).getByRole('status')).toContainText('已完成');
  }
  // LE-SH's HAWB series
  await o1.goto('/hawb-series');
  await expect(o1.getByText(/这个法人还没有分单号段/)).toBeVisible();
  await o1.getByRole('button', { name: '登记号段' }).click();
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText('SHA{seq:7}')).toBeVisible();
  await axe(o1, 'HAWB series');
  // AM-1 on C-1 and its confirmed booking BK-1: the MAWB and the flight from the booking
  await o1.goto('/air-movements');
  await o1.getByRole('button', { name: '开空运作业' }).click();
  await field(o1, '作业编号').fill('AM-1');
  await field(o1, '集拼').selectOption('C-1');
  await field(o1, '订舱').selectOption('BK-1');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'AM-1' })).toBeVisible();
  await expect(o1.getByText(/781-12345675/).first()).toBeVisible();
  await axe(o1, 'air movement');
  await o1.getByRole('tab', { name: '航班' }).click();
  await expect(o1.getByRole('table', { name: '航班' }).getByText('MU221')).toBeVisible();
  await axe(o1, 'air movement flights');
  // a reason asked before sending
  await o1.getByRole('button', { name: '取消作业' }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toBeVisible();
  await closeDialog(o1);
  // refused by AIR: the booking it holds linked again, with no newer capacity
  await o1.getByRole('button', { name: '关联订舱' }).click();
  await field(o1, '订舱').selectOption('BK-1');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toBeVisible();
  await closeDialog(o1);
  // the keyboard alone: SH-1 takes the series' first HAWB
  await o1.getByRole('tab', { name: '分单' }).click();
  await o1.getByRole('button', { name: '挂分单号' }).focus();
  await o1.keyboard.press('Enter');
  await expect(dialog(o1)).toBeVisible();
  await o1.keyboard.press('Tab');
  for (let i = 0; i < 6 && (await o1.evaluate(() => (document.activeElement as HTMLSelectElement | null)?.tagName)) !== 'SELECT'; i++) await o1.keyboard.press('Tab');
  await o1.keyboard.press('ArrowDown');
  for (let i = 0; i < 12; i++) {
    if ((await o1.evaluate(() => document.activeElement?.textContent ?? '')) === '提交') break;
    await o1.keyboard.press('Tab');
  }
  await o1.keyboard.press('Enter');
  await expect(dialog(o1).getByRole('status').last()).toContainText('已提交');
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '分单' }).getByText('SHA0000001')).toBeVisible();
  await axe(o1, 'air movement houses');
  // refused by AIR: the house's end while FUL still has it on C-1
  await o1.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: 'SH-1' }).getByRole('button', { name: '结束' }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('先在集拼里移出');
  await closeDialog(o1);
  // a conflict: another person gives SH-2 its HAWB while this page holds the movement's earlier revision
  const o2 = await as(browser, 'ops-2', 'ops');
  await o2.goto('/air-movements/AM-1?tab=houses');
  await o2.getByRole('button', { name: '挂分单号' }).click();
  await field(o2, '货票').selectOption('SH-2');
  await submit(o2);
  await closeDialog(o2);
  await o1.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: 'SH-1' }).getByRole('button', { name: '刷新' }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('被改过');
  await dialog(o1).getByRole('button', { name: '重新读取' }).click();
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '分单' }).getByText('SHA0000002')).toBeVisible();
  // the doc facts: FUL takes PHY's evidence of the moved house first; AIR then finalizes only on the warehouse's measures,
  // which receiving brings (V2.184): refused on planned quantities (十四之二 7)
  await finalizeRefused(o1, 'SH-1');
  await o1.getByRole('tab', { name: '单证事实' }).click();
  await expect(o1.getByText('还没有定稿过。')).toBeVisible();
  await axe(o1, 'air doc facts');
  await o1.goto('/air-movements');
  await expect(o1.getByRole('link', { name: 'AM-1', exact: true })).toBeVisible();
  await axe(o1, 'air movements');
  console.log('walk: SH-1, SH-2 back on C-1; LE-SH SHA{seq:7}; AM-1 on BK-1 (781-12345675, MU221); a cancel asked why, a second link refused; SH-1 took SHA0000001 by keyboard alone; its end refused (still on C-1); ops-2 gave SH-2 SHA0000002 meanwhile, ops-1 told and re-read; finalizing: FUL took the evidence, then refused on planned quantities (receipt, V2.184)');
});

test('an ocean movement: a sea LCL shipment on C-S, BK-S confirmed, the HBL series, OM-1 opened, its master bill with the carrier’s file, an HBL drawn, a carrier’s report; the warehouse reads only', async ({ browser }) => {
  test.setTimeout(180_000);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  // the sea ground through V2.181's pages: a sea LCL rate card, a quote, an order, SH-S planned and confirmed
  await o1.goto('/rate-cards');
  await o1.getByRole('button', { name: '新建价卡' }).click();
  await field(o1, '价卡号').fill('T-SEA');
  await field(o1, '名称').fill('上海海运拼箱运价');
  await submit(o1, false);
  await o1.getByRole('button', { name: '起草版本' }).click();
  await field(o1, '币种').selectOption('CNY');
  await field(o1, '来源').fill('2026 年 12 月拼箱运价表');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '加条目' }).click();
  await field(o1, '运输方式').selectOption('SEA');
  await field(o1, '起运地').fill('CNSHA');
  await field(o1, '目的地').fill('DEHAM');
  await field(o1, '费用代码').selectOption('OCEAN_FREIGHT');
  await field(o1, '单价').fill('300');
  await submit(o1);
  await closeDialog(o1);
  const s1 = await as(browser, 'sup-1', 'ops-supervisor');
  await s1.goto('/rate-cards/T-SEA');
  await s1.getByRole('button', { name: '发布', exact: true }).click();
  await submit(s1);
  await closeDialog(s1);
  await o1.goto('/quotes');
  await o1.getByRole('button', { name: '新建报价' }).click();
  await field(o1, '客户').selectOption('P-ACME');
  await field(o1, '运输方式').selectOption('SEA');
  await field(o1, '起运地').fill('CNSHA');
  await field(o1, '目的地').fill('DEHAM');
  await field(o1, '件数').fill('8');
  await field(o1, '毛重（公斤）').fill('1200');
  await field(o1, '体积（立方米）').fill('3');
  await dialog(o1).getByRole('button', { name: '计价' }).click();
  await field(o1, 'OCEAN_FREIGHT 的成本（CNY）').fill('700');
  await field(o1, '报价号').fill('Q-S');
  await field(o1, '有效期到').fill(day(30));
  await submit(o1, false);
  await o1.getByRole('button', { name: '客户接受' }).click();
  await evidence(o1, '客户签回 2026-12-24');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '建订单' }).click();
  await field(o1, '订单号').fill('O-S');
  await field(o1, '货物描述').fill('纺织品');
  await field(o1, '件数').fill('8');
  await field(o1, '毛重（公斤）').fill('1200');
  await field(o1, '体积（立方米）').fill('3');
  await field(o1, '运输方式').selectOption('SEA');
  await field(o1, '装箱方式').selectOption('LCL');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'O-S' })).toBeVisible();
  await o1.goto('/orders/O-S?tab=fulfilment');
  await o1.getByRole('button', { name: '分配', exact: true }).click();
  await field(o1, '货物行').selectOption('1');
  await field(o1, '分配号').fill('O-S-1');
  await field(o1, '件数').fill('8');
  await field(o1, '毛重（公斤）').fill('1200');
  await field(o1, '体积（立方米）').fill('3'); // the line's volume too: COM compares like with like
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('table', { name: '履约分配' }).getByRole('row').filter({ hasText: 'O-S-1' }).getByRole('button', { name: '预留给货票' }).click();
  await field(o1, '货票号').fill('SH-S');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('table', { name: '货票预留' }).getByRole('row').filter({ hasText: 'SH-S' }).getByRole('button', { name: '建货票' }).click();
  await submit(o1);
  await closeDialog(o1);
  await o1.goto('/shipments/SH-S');
  await o1.getByRole('button', { name: '改计划' }).click();
  await field(o1, '运输方式').selectOption('SEA');
  await field(o1, '装箱方式').selectOption('LCL');
  await field(o1, '起运地').fill('CNSHA');
  await field(o1, '目的地').fill('DEHAM');
  await field(o1, '出发窗口从').fill(`${day(9)}T08:00`);
  await field(o1, '出发窗口到').fill(`${day(12)}T08:00`);
  await field(o1, '原因').fill('按客户要求的船期');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '确认计划' }).click();
  await submit(o1);
  await closeDialog(o1);
  // SH-S attached to C-S in one step (V2.182's page)
  await o1.goto('/consolidations/C-S?tab=houses');
  await o1.getByRole('button', { name: '挂分单' }).click();
  await field(o1, '货票').selectOption('SH-S');
  await submit(o1, false);
  await expect(o1.getByRole('status').filter({ hasText: '已完成：每一步都做了' })).toBeVisible();
  await o1.goto('/bookings/BK-S');
  await o1.getByRole('button', { name: '记已发送' }).click();
  await attachMail(o1, 'request-BK-S');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '承运人确认' }).click();
  await attachMail(o1, 'confirmation-BK-S');
  await dialog(o1).getByRole('button', { name: '加编号' }).click(); // a sea booking's references start empty
  await field(o1, '编号').fill('COSU7100000001');
  await field(o1, '开航时间').fill(`${day(10)}T18:00`);
  await submit(o1);
  await closeDialog(o1);
  // LE-SH's HBL series
  await o1.goto('/hbl-series');
  await o1.getByRole('button', { name: '登记号段' }).click();
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText('SHAHBL{seq:6}')).toBeVisible();
  await axe(o1, 'HBL series');
  // OM-1 on C-S and BK-S
  await o1.goto('/ocean-movements');
  await o1.getByRole('button', { name: '开海运作业' }).click();
  await field(o1, '作业编号').fill('OM-1');
  await field(o1, '集拼').selectOption('C-S');
  await field(o1, '订舱').selectOption('BK-S');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'OM-1' })).toBeVisible();
  await expect(o1.getByText(/COSCO SHIPPING ARIES/).first()).toBeVisible();
  await axe(o1, 'ocean movement');
  await o1.getByRole('tab', { name: '航次和截止' }).click();
  await axe(o1, 'ocean movement voyage');
  // the master bill, with the carrier's file
  await o1.getByRole('tab', { name: '提单' }).click();
  await o1.getByRole('button', { name: '记主提单' }).click();
  await field(o1, '编号').fill('COSU6400123450');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('证据文件'); // the file is asked before sending
  await attachMail(o1, 'mbl-COSU6400123450');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '主提单' }).getByText('COSU6400123450')).toBeVisible();
  // SH-S's house bill, its number drawn from LE-SH's series
  await o1.getByRole('button', { name: '挂分提单' }).click();
  await field(o1, '货票').selectOption('SH-S');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '分提单' }).getByText('SHAHBL000001')).toBeVisible();
  await axe(o1, 'ocean movement bills');
  // the carrier reports the vessel sailed, by the master bill
  await o1.getByRole('tab', { name: '承运人的事实' }).click();
  await o1.getByRole('button', { name: '记承运人的事实' }).click();
  await field(o1, '种类').selectOption('DEPARTED');
  await field(o1, '提单号').fill('COSU6400123450');
  await field(o1, '来源').fill('EDI');
  await field(o1, '承运人的编号').fill('IFTSTA-0001');
  await field(o1, '发生时间').fill(chinaMinutesAgo(20)); // a report of what happened: not ahead of now, also soon after midnight (V2.190)
  await attachMail(o1, 'iftsta-0001');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '承运人的事实' }).getByText('IFTSTA-0001', { exact: false })).toBeVisible();
  await axe(o1, 'ocean carrier facts');
  // a container: assigned to a planned load unit (none planned yet: the warehouse plans them, V2.184)
  await o1.getByRole('tab', { name: '箱' }).click();
  await o1.getByRole('button', { name: '分配箱' }).click();
  await expect(field(o1, '装箱单元')).toContainText('集拼没有计划的装箱单元');
  await closeDialog(o1);
  await axe(o1, 'ocean movement containers');
  await o1.goto('/container-visits');
  await axe(o1, 'container visits');
  // the warehouse reads only
  const w = await as(browser, 'wh-1', 'warehouse');
  await w.goto('/ocean-movements/OM-1?tab=bills');
  await expect(w.getByRole('table', { name: '主提单' }).getByText('COSU6400123450')).toBeVisible();
  for (const name of ['记主提单', '挂分提单', '取消作业', '定稿单证事实']) await expect(w.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(w, 'ocean movement (warehouse)');
  console.log('walk: T-SEA, Q-S, O-S, SH-S (8 pk LCL CNSHA → DEHAM) planned, confirmed and attached to C-S; BK-S confirmed (COSU7100000001); LE-SH SHAHBL{seq:6}; OM-1 on C-S (COSCO SHIPPING ARIES 041W); master bill COSU6400123450 with its file, asked first; SH-S took SHAHBL000001; DEPARTED reported by IFTSTA-0001; no load unit to assign yet (V2.184); the warehouse saw no command');
});

// --- V2.184 (验收标准_阶段11_界面.md 十五 11): the receiving desk, at a tablet's width ---

/** Presses Tab until the field labelled label has the focus: the keyboard alone, as a person without a pointer. */
async function tabTo(page: Page, label: string) {
  for (let i = 0; i < 40; i++) {
    const at = await page.evaluate(() => {
      const el = document.activeElement as HTMLInputElement | null;
      return el?.labels?.[0]?.textContent?.trim() ?? el?.getAttribute('aria-label') ?? '';
    });
    if (at.startsWith(label)) return;
    await page.keyboard.press('Tab');
  }
  throw new Error(`no field ${label} by Tab`);
}

test('the receiving desk: SH-1 received in two batches at a tablet’s width, measured, screened, its dangerous goods, a change of condition reviewed by another; SH-2 by keyboard alone, short, its discrepancy resolved; refused, a conflict, a reason; finance reads', async ({ browser }) => {
  test.setTimeout(180_000);
  const tablet = await (await browser.newContext({ viewport: { width: 820, height: 1180 } })).newPage();
  await signIn(tablet, 'wh-1', 'warehouse');
  await tablet.goto('/receiving');
  await expect(tablet.getByRole('button', { name: '收货', exact: true })).toBeVisible(); // not folded away at a tablet's width
  await axe(tablet, 'receiving desk (tablet)');
  // SH-1: four good cartons, then two damaged
  await tablet.getByRole('button', { name: '收货', exact: true }).click();
  await field(tablet, '批次').fill('L-1');
  await field(tablet, '货票').fill('SH-1');
  await field(tablet, '件数').fill('4');
  await field(tablet, '收货地点代码').fill('CNPVG');
  await field(tablet, '仓库').fill('WH-1');
  await field(tablet, '证据编号').fill('SCAN-0001');
  await submit(tablet, false);
  await expect(tablet.getByRole('heading', { name: 'L-1' })).toBeVisible();
  await axe(tablet, 'cargo lot (tablet)');
  for (const name of ['完成收货']) await expect(tablet.getByRole('button', { name })).toBeVisible();
  await tablet.getByRole('tab', { name: '收货记录' }).click();
  await tablet.getByRole('button', { name: '继续收货' }).click();
  await field(tablet, '件数').fill('2');
  await dialog(tablet).getByLabel('破损').check();
  await field(tablet, '证据编号').fill('SCAN-0002');
  await submit(tablet);
  await closeDialog(tablet);
  await expect(tablet.getByRole('table', { name: '收货记录' }).getByRole('row')).toHaveCount(3);
  // measured and screened
  await tablet.getByRole('tab', { name: '量方称重' }).click();
  await tablet.getByRole('button', { name: '量方称重' }).click();
  await field(tablet, '毛重（公斤）').fill('302');
  await field(tablet, '体积（立方米）').fill('0.6');
  await field(tablet, '包装分组').fill('6 CT 600x400x400');
  await field(tablet, '证据来源').selectOption('SCALE_TICKET');
  await field(tablet, '证据编号').fill('WT-0001');
  await submit(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('tab', { name: '安检' }).click();
  await tablet.getByRole('button', { name: '记安检' }).click();
  await field(tablet, '安检员或安检站').fill('PVG 安检站');
  await field(tablet, '安检编号').fill('SC-0001');
  await field(tablet, '证据编号').fill('SC-0001');
  await submit(tablet);
  await closeDialog(tablet);
  await axe(tablet, 'cargo lot screenings');
  // the dangerous goods found, with the shipper's declaration
  await tablet.getByRole('tab', { name: '危险品' }).click();
  await tablet.getByRole('button', { name: '记危险品' }).click();
  await submit(tablet, false);
  await expect(dialog(tablet).getByRole('alert')).toContainText('这批没有危险品'); // none must be stated, never assumed
  await dialog(tablet).getByRole('button', { name: '加一项' }).click();
  await field(tablet, '联合国编号').fill('UN3481');
  await field(tablet, '类别或项别').selectOption('9');
  await field(tablet, '包装等级').selectOption('II');
  await field(tablet, '证据来源').selectOption('DGD');
  await field(tablet, '证据编号').fill('DGD-0001');
  await submit(tablet);
  await closeDialog(tablet);
  await expect(tablet.getByRole('table', { name: '危险品' }).getByText(/UN3481/)).toBeVisible();
  // two damaged cartons found good after all: taking the anomaly away needs another person
  await tablet.getByRole('tab', { name: '货况变化' }).click();
  await tablet.getByRole('button', { name: '记货况变化' }).click();
  await dialog(tablet).getByRole('group', { name: '原来的货况' }).getByLabel('破损').check();
  await dialog(tablet).getByRole('group', { name: '现在的货况' }).getByLabel('破损').uncheck();
  await field(tablet, '件数').fill('2');
  await field(tablet, '在哪里发现').fill('PVG 仓库 WH-1 复称时');
  await field(tablet, '证据来源').selectOption('PHOTO');
  await field(tablet, '证据编号').fill('IMG-0001');
  await submit(tablet);
  await closeDialog(tablet);
  await expect(tablet.getByRole('table', { name: '货况变化' }).getByText('待另一人复核')).toBeVisible();
  // refused: the same person reviews their own change
  await tablet.getByRole('button', { name: '复核' }).click();
  await submit(tablet, false);
  await expect(dialog(tablet).getByRole('alert')).toBeVisible();
  await closeDialog(tablet);
  const wh2 = await as(browser, 'wh-2', 'warehouse');
  await wh2.goto('/cargo-lots/L-1?tab=changes');
  await wh2.getByRole('button', { name: '复核' }).click();
  await submit(wh2);
  await closeDialog(wh2);
  await expect(wh2.getByRole('table', { name: '货况变化' }).getByText('已生效')).toBeVisible();
  await axe(wh2, 'cargo lot changes');
  // a conflict: wh-2 completes the receipt while the tablet holds the lot's earlier revision
  await wh2.getByRole('button', { name: '完成收货' }).click();
  await submit(wh2);
  await closeDialog(wh2);
  await tablet.getByRole('tab', { name: '安检' }).click();
  await tablet.getByRole('button', { name: '记安检' }).click();
  await field(tablet, '安检员或安检站').fill('PVG 安检站');
  await field(tablet, '安检编号').fill('SC-0002');
  await field(tablet, '证据编号').fill('SC-0002');
  await submit(tablet, false);
  await expect(dialog(tablet).getByRole('alert')).toContainText('被改过');
  await dialog(tablet).getByRole('button', { name: '重新读取' }).click();
  await closeDialog(tablet);
  await expect(tablet.getByText('已收完').first()).toBeVisible();
  // SH-2 by the keyboard alone: three of its four cartons
  await tablet.goto('/receiving');
  await tablet.getByRole('button', { name: '收货', exact: true }).focus();
  await tablet.keyboard.press('Enter');
  await expect(dialog(tablet)).toBeVisible();
  await tabTo(tablet, '批次');
  await tablet.keyboard.press('Control+a');
  await tablet.keyboard.type('L-2');
  await tabTo(tablet, '货票');
  await tablet.keyboard.type('SH-2');
  await tabTo(tablet, '件数');
  await tablet.keyboard.type('3');
  await tabTo(tablet, '收货地点代码');
  await tablet.keyboard.type('CNPVG');
  await tabTo(tablet, '仓库');
  await tablet.keyboard.type('WH-1');
  await tabTo(tablet, '证据编号');
  await tablet.keyboard.type('SCAN-0003');
  for (let i = 0; i < 12; i++) {
    if ((await tablet.evaluate(() => document.activeElement?.textContent ?? '')) === '提交') break;
    await tablet.keyboard.press('Tab');
  }
  await tablet.keyboard.press('Enter');
  await expect(tablet.getByRole('heading', { name: 'L-2' })).toBeVisible();
  await tablet.getByRole('tab', { name: '量方称重' }).click();
  await tablet.getByRole('button', { name: '量方称重' }).click();
  await field(tablet, '毛重（公斤）').fill('150');
  await field(tablet, '体积（立方米）').fill('0.4'); // AIR's chargeable weight needs it
  await field(tablet, '证据编号').fill('WT-0002');
  await submit(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('tab', { name: '安检' }).click();
  await tablet.getByRole('button', { name: '记安检' }).click();
  await field(tablet, '安检员或安检站').fill('PVG 安检站');
  await field(tablet, '安检编号').fill('SC-0003');
  await field(tablet, '证据编号').fill('SC-0003');
  await submit(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('button', { name: '完成收货' }).click();
  await submit(tablet);
  await closeDialog(tablet);
  // the shortage, resolved: a reason asked first
  await tablet.getByRole('tab', { name: '差异和转出' }).click();
  await expect(tablet.getByRole('table', { name: '差异和转出' }).getByText('短少')).toBeVisible();
  await tablet.getByRole('table', { name: '差异和转出' }).getByRole('row').filter({ hasText: '短少' }).getByRole('button', { name: '处理差异' }).click();
  await submit(tablet, false);
  await expect(dialog(tablet).getByRole('alert')).toContainText('原因');
  await field(tablet, '原因').fill('客户确认只发三箱');
  await submit(tablet);
  await closeDialog(tablet);
  await axe(tablet, 'cargo lot discrepancies');
  // the lots on the desk and on the shipment's page; finance reads only
  await tablet.goto('/receiving');
  await expect(tablet.getByRole('link', { name: 'L-2', exact: true })).toBeVisible();
  const f = await as(browser, 'fin-1', 'finance');
  await f.goto('/cargo-lots/L-1');
  await expect(f.getByRole('heading', { name: 'L-1' })).toBeVisible();
  for (const name of ['完成收货', '关闭批次', '继续收货', '量方称重']) await expect(f.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(f, 'cargo lot (finance)');
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/shipments/SH-1?tab=execution');
  await expect(o1.getByRole('table', { name: '批次' }).getByRole('link', { name: 'L-1' })).toBeVisible();
  await axe(o1, 'shipment execution with its lots');
  console.log('walk: at 820 px wide, wh-1 received SH-1 in L-1 (4 good, 2 damaged), measured 302 kg, screened, UN3481 recorded, two cartons found good; its own review refused, wh-2 confirmed and completed the receipt meanwhile, wh-1 told and re-read; SH-2 in L-2 by keyboard alone (3 of 4), measured, completed short, the shortage accepted with a reason; finance saw no command');
});

test('AM-1 after the receipts: FUL takes the warehouse’s evidence of both houses, they are refreshed, the doc facts finalized on measured cargo', async ({ browser }) => {
  test.setTimeout(120_000);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/air-movements/AM-1?tab=houses');
  const answer = () => dialog(o1).getByRole('status').filter({ hasText: '已提交' }).or(dialog(o1).getByRole('alert'));
  for (const sh of ['SH-1', 'SH-2']) {
    for (const name of ['取装载证据', '刷新']) {
      await o1.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: sh }).getByRole('button', { name }).click();
      await submitFresh(o1, true); // a refresh with nothing to refresh is refused, and that is fine
      await expect(answer()).toBeVisible();
      await closeDialog(o1);
    }
  }
  await o1.getByRole('button', { name: '定稿单证事实' }).click();
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.getByRole('tab', { name: '单证事实' }).click();
  await expect(o1.getByText('SHA0000001 (SH-1)', { exact: false })).toBeVisible();
  await axe(o1, 'air doc facts finalized');
  console.log('walk: AM-1 after the receipts: FUL took the warehouse’s evidence of SH-1 and SH-2, both refreshed, the doc facts finalized (version 1) on measured, screened cargo');
});

// --- V2.185 (验收标准_阶段11_界面.md 十六 11): loading, at a tablet's width ---

test('an air build-up: C-1 closed, a PMC planned, built from L-1 and L-2 by the keyboard and the pointer, checked, recorded, weighed, completed; the load plan confirmed; handed over', async ({ browser }) => {
  test.setTimeout(180_000);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  // BK-1 by the ULD: a change requested (a PMC on the main deck, 600 kg), confirmed by the carrier, taken by AM-1
  await o1.goto('/bookings/BK-1');
  await o1.getByRole('button', { name: '要求变更' }).click();
  await attachMail(o1, 'change-request-BK-1-uld');
  await field(o1, '毛重（公斤）').fill('600');
  await dialog(o1).getByRole('button', { name: '加一种板' }).click();
  await field(o1, '板型').fill('PMC');
  await field(o1, '舱位').selectOption('MAIN_DECK');
  await field(o1, '原因').fill('改按整板订舱');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '变更确认' }).click();
  await attachMail(o1, 'change-confirmed-BK-1-uld');
  await field(o1, '毛重（公斤）').fill('600');
  // the airline's line confirms the PMC with its maximum gross and the basis of it
  await dialog(o1).getByRole('button', { name: '加一种板' }).click();
  await field(o1, '板型').fill('PMC');
  await field(o1, '舱位').selectOption('MAIN_DECK');
  await field(o1, '最大总重（千克）').fill('6800');
  await field(o1, '最大总重的依据').fill('B77F');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('tab', { name: '舱位' }).click();
  await expect(o1.getByText(/PMC ×1 主舱 ≤6800kg/).first()).toBeVisible();
  await o1.goto('/air-movements/AM-1');
  await o1.getByRole('button', { name: '关联订舱' }).click();
  await field(o1, '订舱').selectOption('BK-1');
  await submit(o1);
  await closeDialog(o1);
  // SH-2's fourth carton arrives late: received as L-3, measured, screened
  const wh = await as(browser, 'wh-1', 'warehouse');
  await wh.goto('/receiving');
  await wh.getByRole('button', { name: '收货', exact: true }).click();
  await field(wh, '批次').fill('L-3');
  await field(wh, '货票').fill('SH-2');
  await field(wh, '件数').fill('1');
  await field(wh, '收货地点代码').fill('CNPVG');
  await field(wh, '仓库').fill('WH-2'); // L-2 is still in force at WH-1: PHY takes one lot of a shipment at a facility
  await field(wh, '证据编号').fill('SCAN-0004');
  await submit(wh, false);
  await expect(wh.getByRole('heading', { name: 'L-3' })).toBeVisible();
  await wh.getByRole('tab', { name: '量方称重' }).click();
  await wh.getByRole('button', { name: '量方称重' }).click();
  await field(wh, '毛重（公斤）').fill('50');
  await field(wh, '体积（立方米）').fill('0.1');
  await field(wh, '证据编号').fill('WT-0004');
  await submit(wh);
  await closeDialog(wh);
  await wh.getByRole('tab', { name: '安检' }).click();
  await wh.getByRole('button', { name: '记安检' }).click();
  await field(wh, '安检员或安检站').fill('PVG 安检站');
  await field(wh, '安检编号').fill('SC-0004');
  await field(wh, '证据编号').fill('SC-0004');
  await submit(wh);
  await closeDialog(wh);
  await wh.getByRole('button', { name: '完成收货' }).click();
  await submit(wh);
  await closeDialog(wh);
  // a PMC planned on C-1, which then closes to new houses
  await o1.goto('/consolidations/C-1?tab=bookings');
  await o1.getByRole('button', { name: '计划单元' }).click();
  await field(o1, '箱型或板型').fill('PMC');
  await field(o1, '舱位').selectOption('MAIN_DECK');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '装箱单元' }).getByText('PMC')).toBeVisible();
  await axe(o1, 'consolidation load units');
  await o1.getByRole('button', { name: '关闭', exact: true }).click();
  await submit(o1);
  await closeDialog(o1);
  // the build-up, at a tablet's width
  const tablet = await (await browser.newContext({ viewport: { width: 820, height: 1180 } })).newPage();
  await signIn(tablet, 'wh-1', 'warehouse');
  await tablet.goto('/loading');
  await axe(tablet, 'loading desk (tablet)');
  await tablet.getByRole('button', { name: '开装载' }).click();
  await field(tablet, '执行号').fill('X-B1');
  await field(tablet, '集拼').selectOption('C-1');
  await field(tablet, '种类').selectOption('BUILD_UP');
  await field(tablet, '装箱单元').selectOption('1');
  await field(tablet, '收货地点代码').fill('CNPVG');
  await field(tablet, '仓库').fill('WH-1');
  await submit(tablet, false);
  await expect(tablet.getByRole('heading', { name: 'X-B1' })).toBeVisible();
  await axe(tablet, 'load execution (tablet)');
  await tablet.getByRole('button', { name: '开始装货' }).click();
  await submit(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('tab', { name: '装载行' }).click();
  // L-3 (the newest, first in the list) by the keyboard alone
  await tablet.getByRole('button', { name: '装货', exact: true }).focus();
  await tablet.keyboard.press('Enter');
  await expect(dialog(tablet)).toBeVisible();
  await tabTo(tablet, '批次');
  await expect(field(tablet, '批次').getByRole('option', { name: /^L-3 / })).toBeAttached(); // the lots are read as the dialog opens
  await tablet.keyboard.press('ArrowDown');
  await tabTo(tablet, '件数');
  await tablet.keyboard.type('1');
  await tabTo(tablet, '证据编号');
  await tablet.keyboard.type('BUILD-L3');
  for (let i = 0; i < 12; i++) {
    if ((await tablet.evaluate(() => document.activeElement?.textContent ?? '')) === '提交') break;
    await tablet.keyboard.press('Tab');
  }
  await tablet.keyboard.press('Enter');
  await expect(dialog(tablet).getByRole('status').last()).toContainText('已提交');
  await closeDialog(tablet);
  for (const [lot, packs] of [['L-2', '3'], ['L-1', '6']] as const) {
    await tablet.getByRole('button', { name: '装货', exact: true }).click();
    await field(tablet, '批次').selectOption(lot);
    await field(tablet, '件数').fill(packs);
    await field(tablet, '证据编号').fill(`BUILD-${lot}`);
    await submit(tablet);
    await closeDialog(tablet);
  }
  await expect(tablet.getByRole('table', { name: '装载行' }).getByRole('row')).toHaveCount(4);
  // the ULD: recorded, checked, weighed, completed
  await tablet.getByRole('tab', { name: '打板' }).click();
  await tablet.getByRole('button', { name: '记板' }).click();
  await field(tablet, '板号').fill('PMC12345MU');
  await field(tablet, '皮重（千克）').fill('110');
  await field(tablet, '网（千克）').fill('15');
  await field(tablet, '标注的最大总重（千克）').fill('6800');
  await submit(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('button', { name: '检查板' }).click();
  await field(tablet, '证据编号').fill('SVC-1');
  await submit(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('button', { name: '称重' }).click();
  await field(tablet, '总重（千克）').fill('627'); // 110 tare, 15 nets, 302 + 150 + 50 cargo
  await field(tablet, '磅秤').fill('WH-1 platform scale');
  await field(tablet, '证据来源').selectOption('SCALE_TICKET');
  await field(tablet, '证据编号').fill('WT-B1');
  await submit(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('button', { name: '完成打板' }).click();
  await field(tablet, '轮廓').fill('Q7');
  await dialog(tablet).getByLabel('舱位待定').check();
  await field(tablet, '标签的目的地').fill('FRA');
  await field(tablet, '证据来源').selectOption('PHOTO');
  await field(tablet, '证据编号').fill('TAG-B1');
  await submit(tablet);
  await closeDialog(tablet);
  await axe(tablet, 'build-up');
  // the load plan confirmed, the ULD handed to the airline
  await o1.goto('/consolidations/C-1?tab=bookings');
  await expect(o1.getByRole('region', { name: '订舱的装载计划' })).toBeVisible();
  await axe(o1, 'load plan');
  await expect(o1.getByRole('region', { name: '订舱的装载计划' }).getByText('没有', { exact: true })).toBeVisible(); // nothing blocks it
  await o1.getByRole('button', { name: '确认装载计划' }).click();
  await submit(o1);
  await closeDialog(o1);
  await tablet.reload();
  await tablet.getByRole('tab', { name: '打板' }).click();
  await tablet.getByRole('button', { name: '交给航司' }).click();
  await field(tablet, '证据编号').fill('ULD-RCV-B1');
  await submit(tablet);
  await closeDialog(tablet);
  await expect(tablet.getByRole('button', { name: '记航司复称' })).toBeVisible();
  // the airline's acceptance of the whole master once the ULD is handed over (V2.185's review, M2)
  await tablet.getByRole('tab', { name: '承运人的证据' }).click();
  await tablet.getByRole('button', { name: '记承运人的证据' }).click();
  await expect(field(tablet, '货票')).toHaveValue('');
  await field(tablet, '件数').fill('10');
  await field(tablet, '航班或航次').fill('MU5101/02DEC');
  await field(tablet, '证据编号').fill('FSU-RCS-1');
  await submitFresh(tablet); // accepted, not merely answered (V2.185's recheck, N4)
  await closeDialog(tablet);
  await expect(tablet.getByRole('tabpanel').getByText('MU5101/02DEC')).toBeVisible();
  console.log('walk: BK-1 changed to a PMC on the main deck (6,800 kg on a B77F), 600 kg (requested, confirmed, taken by AM-1); SH-2’s fourth carton received as L-3; PMC planned on C-1, C-1 closed; X-B1 built at 820 px from L-3 (keyboard alone), L-2 and L-1, PMC12345MU recorded, checked, weighed 627 kg, completed (Q7, FRA); nothing blocked BK-1’s load plan, confirmed; handed over');
});

test('a sea stuffing: SH-S received, two containers planned on C-S, one assigned and stuffed, sealed, stuffing done, its VGM, gate-in and loading; the other assigned and released empty', async ({ browser }) => {
  test.setTimeout(180_000);
  const wh = await as(browser, 'wh-1', 'warehouse');
  // SH-S received at the CFS
  await wh.goto('/receiving');
  await wh.getByRole('button', { name: '收货', exact: true }).click();
  await field(wh, '批次').fill('L-S');
  await field(wh, '货票').fill('SH-S');
  await field(wh, '件数').fill('8');
  await field(wh, '收货地点代码').fill('CNSHG'); // Shanghai as the reference data names it (C-S departs CNSHG)
  await field(wh, '仓库').fill('CFS-1');
  await field(wh, '证据编号').fill('SCAN-S1');
  await submit(wh, false); // the dialog opens the new lot
  await expect(wh.getByRole('heading', { name: 'L-S' })).toBeVisible();
  await wh.getByRole('tab', { name: '量方称重' }).click();
  await wh.getByRole('button', { name: '量方称重' }).click();
  await field(wh, '毛重（公斤）').fill('1200');
  await field(wh, '体积（立方米）').fill('3');
  await field(wh, '证据编号').fill('WT-S1');
  await submitFresh(wh);
  await closeDialog(wh);
  await wh.getByRole('button', { name: '完成收货' }).click();
  await submitFresh(wh);
  await closeDialog(wh);
  // two containers planned on C-S, which closes to new houses
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  await o1.goto('/consolidations/C-S?tab=bookings');
  for (const type of ['45G1', '22G1']) {
    await o1.getByRole('button', { name: '计划单元' }).click();
    await field(o1, '箱型或板型').fill(type);
    await submitFresh(o1);
    await closeDialog(o1);
  }
  await o1.getByRole('button', { name: '关闭', exact: true }).click();
  await submitFresh(o1);
  await closeDialog(o1);
  // the containers assigned to OM-1's units (V2.183's deferral)
  for (const [unit, number, type] of [['1', 'TEMU1234565', '45G1'], ['2', 'CSQU3054383', '22G1']] as const) {
    await o1.goto('/ocean-movements/OM-1?tab=containers');
    await o1.getByRole('button', { name: '分配箱' }).click();
    await field(o1, '到场记录编号').fill(`CV-${unit}`);
    await field(o1, '装箱单元').selectOption(unit);
    await field(o1, '箱号').fill(number);
    await field(o1, '箱型').fill(type);
    await submitFresh(o1);
    await closeDialog(o1);
  }
  await expect(o1.getByRole('tabpanel').getByRole('link', { name: 'TEMU1234565' })).toBeVisible();
  // the empty 20' released
  await o1.goto('/container-visits/CV-2');
  await o1.getByRole('button', { name: '放行' }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('原因');
  await field(o1, '原因').fill('货少，不用这个箱');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(o1.getByText('已放行').first()).toBeVisible();
  // the stuffing of unit 1 at a tablet's width
  const tablet = await (await browser.newContext({ viewport: { width: 820, height: 1180 } })).newPage();
  await signIn(tablet, 'wh-1', 'warehouse');
  await tablet.goto('/loading');
  await tablet.getByRole('button', { name: '开装载' }).click();
  await field(tablet, '执行号').fill('X-S1');
  await field(tablet, '集拼').selectOption('C-S');
  await field(tablet, '种类').selectOption('STUFFING');
  await field(tablet, '装箱单元').selectOption('1');
  await field(tablet, '收货地点代码').fill('CNSHG');
  await field(tablet, '仓库').fill('CFS-1');
  await submit(tablet, false); // the dialog opens the new execution
  await expect(tablet.getByRole('heading', { name: 'X-S1' })).toBeVisible();
  await tablet.getByRole('button', { name: '开始装货' }).click();
  await submitFresh(tablet);
  await closeDialog(tablet);
  await tablet.getByRole('tab', { name: '装载行' }).click();
  await tablet.getByRole('button', { name: '装货', exact: true }).click();
  await field(tablet, '批次').selectOption('L-S');
  await field(tablet, '件数').fill('9');
  await field(tablet, '证据编号').fill('STUFF-S1');
  await submit(tablet, false);
  await expect(dialog(tablet).getByRole('alert')).toContainText('超过'); // refused: more than the lot received
  await field(tablet, '件数').fill('8');
  await submitFresh(tablet);
  await closeDialog(tablet);
  await axe(tablet, 'stuffing (tablet)');
  // sealed, then the stuffing closed
  await tablet.goto('/container-visits/CV-1');
  await tablet.getByRole('button', { name: '施封' }).click();
  await field(tablet, '铅封').fill('CN-SEAL-1');
  await field(tablet, '记录来源').fill('CFS scan');
  await submitFresh(tablet);
  await closeDialog(tablet);
  await tablet.goto('/load-executions/X-S1');
  await tablet.getByRole('button', { name: '关闭', exact: true }).click();
  await expect(field(tablet, '证据来源')).toHaveValue('SEAL'); // a stuffing closes on its seal
  await field(tablet, '证据编号').fill('CN-SEAL-1');
  await submitFresh(tablet);
  await closeDialog(tablet);
  // SEA takes the stuffing once FUL has PHY's evidence of SH-S and the house is refreshed
  await o1.goto('/ocean-movements/OM-1?tab=bills');
  for (const name of ['取装载证据', '刷新']) {
    await o1.getByRole('table', { name: '分提单' }).getByRole('row').filter({ hasText: 'SH-S' }).getByRole('button', { name }).click();
    await submitFresh(o1, name === '刷新'); // the worker may have refreshed the house first: nothing to refresh is refused, and that is fine
    await closeDialog(o1);
  }
  await tablet.goto('/container-visits/CV-1');
  await tablet.getByRole('button', { name: '装箱完成' }).click();
  await submitFresh(tablet);
  await closeDialog(tablet);
  // the VGM, the carrier's answer, gate-in and loading
  await o1.goto('/container-visits/CV-1');
  await o1.getByRole('button', { name: '报 VGM' }).click();
  await field(o1, 'VGM（千克）').fill('5100');
  await field(o1, '责任方').fill('P-ACME');
  await expect(dialog(o1).getByText('（P-ACME）', { exact: false })).toBeVisible(); // the party read by its id
  await field(o1, '签字人').fill('张三');
  await submitFresh(o1);
  await closeDialog(o1);
  // the plate, not known at the assignment, recorded with a digit too many: the VGM no longer fits; corrected, it does (V2.198)
  const plate = async (button: string, tare: string, maxGross: string, reason: string) => {
    await o1.getByRole('button', { name: button }).click();
    await field(o1, '箱皮重（千克）').fill(tare);
    await field(o1, '最大总重（千克）').fill(maxGross);
    await field(o1, '铭牌来源').selectOption('CSC_PLATE');
    await field(o1, '原因').fill(reason);
    await submitFresh(o1);
    await closeDialog(o1);
  };
  await plate('补记铭牌', '22000', '30480', '分配时还没有铭牌资料');
  await expect(o1.getByText('和铭牌对不上', { exact: false }).first()).toBeVisible();
  await plate('更正铭牌', '2200', '30480', '皮重多写了一个零');
  await expect(o1.getByText('和铭牌对不上', { exact: false })).toHaveCount(0);
  await o1.getByRole('tab', { name: '事件和铅封' }).click();
  await expect(o1.getByRole('table', { name: '铭牌更正' }).getByRole('row').filter({ hasText: '皮重多写了一个零' })).toContainText('22000');
  await expect(o1.getByRole('button', { name: /^关闭 .*CV-1$/ })).toHaveCount(1); // another part of the record is no other work tab (V2.199)
  await axe(o1, 'container plate corrections');
  // a conflict: another person's page holds the visit from before the carrier's answer
  const o2 = await as(browser, 'ops-2', 'ops');
  await o2.goto('/container-visits/CV-1');
  await expect(o2.getByRole('heading', { name: 'TEMU1234565' })).toBeVisible();
  await o1.getByRole('button', { name: '记 VGM 回复' }).click();
  await field(o1, '记录来源').fill('carrier portal');
  await submitFresh(o1);
  await closeDialog(o1);
  await o2.getByRole('button', { name: '记箱事件' }).click();
  await field(o2, '地点').fill('CNSHG');
  await field(o2, '记录来源').fill('terminal EDI');
  await field(o2, '编号').fill('GATE-IN-1');
  await submit(o2, false);
  await expect(dialog(o2).getByRole('alert')).toContainText('被改过');
  await dialog(o2).getByRole('button', { name: '重新读取' }).click();
  await submitFresh(o2);
  await closeDialog(o2);
  await o2.getByRole('button', { name: '记箱事件' }).click();
  await field(o2, '事件').selectOption('LOADED_ON_BOARD');
  await field(o2, '地点').fill('CNSHG');
  await field(o2, '记录来源').fill('terminal EDI');
  await field(o2, '编号').fill('LOAD-1');
  await submitFresh(o2);
  await closeDialog(o2);
  await o2.getByRole('tab', { name: '事件和铅封' }).click();
  await expect(o2.getByRole('table', { name: '事件和铅封' }).getByText('已装船')).toBeVisible();
  await axe(o2, 'container loaded');
  // the warehouse may seal and stuff, not record the terminal's events
  await tablet.reload();
  await expect(tablet.getByRole('button', { name: '记箱事件' })).toHaveCount(0);
  // finance reads only
  const f = await as(browser, 'fin-1', 'finance');
  await f.goto('/load-executions/X-S1');
  await expect(f.getByRole('heading', { name: 'X-S1' })).toBeVisible();
  for (const name of ['开始装货', '关闭', '取消', '开箱返工']) await expect(f.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(f, 'load execution (finance)');
  console.log('walk: SH-S received at CNSHG CFS-1; 45G1 and 22G1 planned on C-S, C-S closed; TEMU1234565 and CSQU3054383 assigned; the empty 22G1 released (a reason asked); X-S1 stuffed with 8 (9 refused), sealed CN-SEAL-1, closed on the seal; FUL took SH-S’s evidence, the house refreshed; stuffing done; VGM 5,100 kg accepted; gate-in after a conflict told, loaded on board; finance saw no command');
});

// --- V2.186 (验收标准_阶段11_界面.md 十七 17): the documents ---

/** The value next to a label in a page's facts (a dl's dt and dd). */
async function factOf(page: Page, label: string): Promise<string> {
  return ((await page.locator('dt', { hasText: label }).first().locator('xpath=following-sibling::dd[1]').textContent()) ?? '').trim();
}

test('a HAWB: drafted on AM-1, approved by another person, its orders locked, refused without an authority, issued, its PDF, an amendment abandoned, sent to the consignee', async ({ browser, request }) => {
  test.setTimeout(420_000);
  // the ground the documents need: P-ACME also ships, P-FRA receives in Germany, both on O-1 with their addresses
  const a1 = await as(browser, 'admin-1', 'admin');
  await a1.goto('/parties/P-ACME');
  await a1.getByRole('button', { name: '批准角色' }).click();
  await field(a1, '法人').selectOption('LE-SH');
  await field(a1, '角色').selectOption('SHIPPER');
  await evidence(a1, '合同 P-ACME-SHIPPER');
  await submit(a1);
  await closeDialog(a1);
  await a1.goto('/parties');
  await a1.getByRole('button', { name: '新建交易方' }).click();
  await field(a1, '代码').fill('P-FRA');
  await field(a1, '法定名称').fill('Frankfurt Maschinen GmbH');
  await field(a1, '国家或地区代码').fill('DE');
  await submit(a1, false);
  await expect(a1.getByRole('heading', { name: 'Frankfurt Maschinen GmbH' })).toBeVisible();
  await a1.getByRole('button', { name: '记录证件' }).click();
  await field(a1, '证件种类').selectOption('EU_EORI');
  await field(a1, '签发国家或地区').fill('DE');
  await field(a1, '号码').fill('DE123456789012345');
  await evidence(a1, 'P-FRA EORI');
  await submit(a1);
  await closeDialog(a1);
  await a1.getByRole('button', { name: '启用' }).click();
  await evidence(a1, '资料审核 P-FRA');
  await submit(a1);
  await closeDialog(a1);
  await a1.getByRole('button', { name: '批准角色' }).click();
  await field(a1, '法人').selectOption('LE-SH');
  await field(a1, '角色').selectOption('CONSIGNEE');
  await evidence(a1, '合同 P-FRA-CONSIGNEE');
  await submit(a1);
  await closeDialog(a1);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  for (const [p, country, line, city] of [['P-ACME', 'CN', '浦东新区世纪大道 100 号', '上海'], ['P-FRA', 'DE', 'Hanauer Landstrasse 1', 'Frankfurt']] as const) {
    await o1.goto(`/parties/${p}`);
    await o1.getByRole('tab', { name: '地址' }).click();
    await o1.getByRole('button', { name: '新增地址' }).click();
    await field(o1, '地址编号').fill('HQ');
    await field(o1, '简码').fill(`${p}-HQ`);
    await field(o1, '名称（单证上印的）').fill(p === 'P-ACME' ? '艾克美贸易有限公司' : 'Frankfurt Maschinen GmbH');
    await field(o1, '地址第一行').fill(line);
    await field(o1, '城市').fill(city);
    await field(o1, '国家或地区代码').fill(country);
    await submit(o1);
    await closeDialog(o1);
  }
  // P-FRA's documents contact (the address book's page) and her consent to be provided abroad (recorded through the API
  // as the privacy desk would: its screens come in V2.194), so that a dispatch to P-FRA transfers a contact abroad
  await o1.goto('/parties/P-FRA');
  await o1.getByRole('tab', { name: '联系人' }).click();
  await o1.getByLabel('查看用途（每次查看都按用途记录）').selectOption('DOCUMENTS');
  await o1.getByRole('button', { name: '新增联系人' }).click();
  await field(o1, '联系人编号').fill('C-FRA');
  await field(o1, '姓名').fill('Anna Weber');
  await field(o1, '邮箱').fill('anna.weber@example.de');
  await field(o1, '用途').selectOption('DOCUMENTS');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('table', { name: '联系人' }).getByRole('row').filter({ hasText: 'Anna Weber' }).getByRole('button', { name: '设为默认' }).click();
  await field(o1, '设为哪个用途的默认').selectOption('DOCUMENTS');
  await submit(o1);
  await closeDialog(o1);
  const sessionOf = async (actor: string, role: string) =>
    (await (await request.post('/dev/sessions', { data: { tenant_id: tenant, actor_id: actor, name: actor, roles: [role] } })).json()).token as string;
  const opsToken = await sessionOf('ops-api', 'ops');
  const book = await request.get('/v1/parties/P-FRA/contacts?purpose=DOCUMENTS', { headers: { Authorization: `Bearer ${opsToken}` } });
  const consent = await request.post('/v1/parties/P-FRA/contacts/C-FRA/consents', {
    headers: { Authorization: `Bearer ${await sessionOf('privacy-1', 'privacy')}`, 'Idempotency-Key': `consent-${tenant}`, 'If-Match': book.headers().etag ?? '' },
    data: { consent: { notice_version: '2026-12', provide_to_others: true, cross_border: true, basis: 'SUBJECT_CONFIRMED', evidence_ref: 'P-FRA consent form 2026-12' } } });
  expect(consent.status(), await consent.text()).toBeLessThan(300);
  await o1.goto('/orders/O-1');
  await o1.getByRole('tab', { name: '当事人' }).click();
  for (const [role, p, reason] of [['SHIPPER', 'P-ACME', '发货人即客户本人'], ['CONSIGNEE', 'P-FRA', '收货人为德国进口商']] as const) {
    await o1.getByRole('button', { name: '设当事人' }).click();
    await field(o1, '角色').selectOption(role);
    await field(o1, '交易方').selectOption(p);
    await field(o1, '地址').selectOption('HQ');
    await field(o1, '原因').fill(reason);
    await submitFresh(o1);
    await closeDialog(o1);
  }
  // LE-SH's finance policy and P-ACME's credit terms (FIN's settings and credit screens come in V2.193): set through the
  // API as finance would
  const session = await (await request.post('/dev/sessions', { data: { tenant_id: tenant, actor_id: 'fin-mgr-1', name: 'fin-mgr-1', roles: ['finance-manager'] } })).json();
  const policy = await request.post('/v1/fin/legal-entities/LE-SH/policy', {
    headers: { Authorization: `Bearer ${session.token}`, 'Idempotency-Key': `policy-${tenant}` },
    data: { functional_currency: 'CNY', book_code: 'MAIN', occurred_at: new Date().toISOString() } });
  expect(policy.status(), await policy.text()).toBeLessThan(300);
  const terms = await request.post('/v1/fin/legal-entities/LE-SH/debtors/P-ACME/credit-terms', {
    headers: { Authorization: `Bearer ${session.token}`, 'Idempotency-Key': `terms-${tenant}`, 'If-Match': '"0"' },
    data: { limit: { currency: 'CNY', minor: 100_000_000 }, payment_days: 30, payment_basis: 'INVOICE_DATE', occurred_at: new Date().toISOString() } });
  expect(terms.status(), await terms.text()).toBeLessThan(300);
  // AM-1's facts final again on FUL's latest evidence (the build-up moved SH-2)
  await o1.goto('/air-movements/AM-1?tab=houses');
  await expect(o1.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: 'SH-1' })).toBeVisible(); // the page read before its buttons are counted
  if ((await o1.getByRole('button', { name: '定稿单证事实' }).count()) > 0) {
    for (const sh of ['SH-1', 'SH-2']) {
      for (const name of ['取装载证据', '刷新']) {
        await o1.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: sh }).getByRole('button', { name }).click();
        await submitFresh(o1, true);
        await closeDialog(o1);
      }
    }
    await o1.getByRole('button', { name: '定稿单证事实' }).click();
    await submitFresh(o1);
    await closeDialog(o1);
  }
  // doc-1 drafts SH-1's HAWB on AM-1
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/air-movements/AM-1?tab=houses');
  await d1.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: 'SH-1' }).getByRole('button', { name: '起草分单' }).click();
  await field(d1, '单证号').fill('D-H1');
  await submit(d1, false); // the dialog opens the document
  await expect(d1.getByRole('heading', { name: /SHA/ })).toBeVisible();
  await expect(d1.getByRole('button', { name: '复核' })).toHaveCount(0); // not the drafter's to approve
  await axe(d1, 'document (draft)');
  await d1.getByRole('tab', { name: '版本内容' }).click();
  await expect(d1.getByText('Frankfurt Maschinen GmbH').first()).toBeVisible();
  await axe(d1, 'document content');
  // doc-2 approves
  const d2 = await as(browser, 'doc-2', 'docs');
  await d2.goto('/documents/D-H1');
  await d2.getByRole('button', { name: '复核' }).click();
  await submitFresh(d2);
  await closeDialog(d2);
  // doc-1 locks O-1's parties for D-H1, then is refused without an issuance authority
  await d1.goto('/documents/D-H1?tab=orders');
  await d1.getByRole('button', { name: '锁定当事人' }).click();
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByRole('status').filter({ hasText: '已由这份单证锁定' })).toBeVisible();
  await d1.getByRole('button', { name: '签发', exact: true }).click();
  await submit(d1, false);
  await expect(dialog(d1).getByRole('alert')).toContainText('签发授权');
  await closeDialog(d1);
  // the authority LE-SH issues HAWBs at PVG by, then the issue
  await d1.goto('/issuance-authorities');
  await d1.getByRole('button', { name: '记一条授权' }).click();
  await field(d1, '授权号').fill('AUTH-H');
  await field(d1, '法人').fill('LE-SH');
  await field(d1, '签发地（UN/LOCODE，如 CNPVG）').fill('CNPVG');
  await field(d1, '资格说明').fill('集运人：自有分单');
  await field(d1, '生效日期').fill(day(-1));
  await field(d1, '依据（证书编号、协议编号）').fill('NVOCC-2026-001');
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByRole('table', { name: '签发授权' })).toContainText('AUTH-H');
  await axe(d1, 'issuance authorities');
  await d1.goto('/documents/D-H1');
  await d1.getByRole('button', { name: '签发', exact: true }).click();
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByText('已签发').first()).toBeVisible();
  // the issued version's PDF
  await d1.getByRole('tab', { name: '版本内容' }).click();
  const download = d1.waitForEvent('download');
  await d1.getByRole('button', { name: '看 PDF' }).click();
  expect((await download).suggestedFilename()).toMatch(/^SHA.*-v1\.pdf$/);
  // an amendment opened, a reason asked for its abandonment, then abandoned: version 1 stays issued
  await d1.getByRole('button', { name: '开更改' }).click();
  await field(d1, '原因').fill('客户要改操作说明');
  await field(d1, '操作说明').fill('KEEP DRY');
  await submitFresh(d1);
  await closeDialog(d1);
  await d1.getByRole('button', { name: '放弃更改' }).click();
  await submit(d1, false);
  await expect(dialog(d1).getByRole('alert')).toContainText('原因');
  await field(d1, '原因').fill('客户撤回了更改');
  await submitFresh(d1);
  await closeDialog(d1);
  await d1.getByRole('tab', { name: '版本', exact: true }).click();
  await expect(d1.getByRole('table', { name: '版本' })).toContainText('已放弃');
  await axe(d1, 'document versions');
  // sent to the consignee in Germany: the dispatch's contacts, the copy, the outcome
  await d1.getByRole('tab', { name: '发送' }).click();
  await d1.getByRole('button', { name: '发送', exact: true }).click();
  await field(d1, '发送号').fill('DS-1');
  await field(d1, '收件方（交易方编号）').fill('P-FRA');
  await expect(dialog(d1).getByText('Frankfurt Maschinen GmbH')).toBeVisible();
  await submit(d1, false); // the dialog opens the dispatch
  await expect(d1.getByRole('heading', { name: 'DS-1' })).toBeVisible();
  await axe(d1, 'dispatch');
  // Anna Weber goes abroad: the copy waits for the reservation (V2.186's review, M3, L1)
  await expect(d1.getByRole('status').filter({ hasText: '要出境' })).toBeVisible();
  await expect(d1.getByRole('button', { name: '下载副本' })).toHaveCount(0);
  await d1.getByRole('button', { name: '预留出境额度' }).click();
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByRole('status').filter({ hasText: '已预留' })).toBeVisible();
  await expect(d1.getByRole('button', { name: '预留出境额度' })).toHaveCount(0);
  const copy = d1.waitForEvent('download');
  await d1.getByRole('button', { name: '下载副本' }).click();
  expect((await copy).suggestedFilename()).toMatch(/DS-1\.pdf$/);
  await d1.getByRole('button', { name: '记结果' }).click();
  await submit(d1, false);
  await expect(dialog(d1).getByRole('alert')).toContainText('编号');
  await field(d1, '编号').fill('MAIL-20261224-1');
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByText('已发出').first()).toBeVisible();
  await expect(d1.getByRole('button', { name: '释放预留' })).toHaveCount(0); // never after SENT
  // DS-2 fails to go: its reservation released with the failure
  await d1.goto('/documents/D-H1?tab=dispatches');
  await d1.getByRole('button', { name: '发送', exact: true }).click();
  await field(d1, '发送号').fill('DS-2');
  await field(d1, '收件方（交易方编号）').fill('P-FRA');
  await submit(d1, false);
  await expect(d1.getByRole('heading', { name: 'DS-2' })).toBeVisible();
  await d1.getByRole('button', { name: '预留出境额度' }).click();
  await submitFresh(d1);
  await closeDialog(d1);
  await d1.getByRole('button', { name: '记结果' }).click();
  await field(d1, '结果').selectOption('FAILED');
  await field(d1, '编号').fill('BOUNCE-20261224-1');
  await submitFresh(d1);
  await closeDialog(d1);
  // ORG releases the reservation itself when the failure is recorded: nothing left to release
  await expect(d1.getByRole('status').filter({ hasText: '已随之释放' })).toBeVisible();
  await expect(d1.getByRole('button', { name: '释放预留' })).toHaveCount(0);
  // a conflict: doc-2's page holds D-H1 from before the cancellation doc-1 starts
  await d2.goto('/documents/D-H1');
  await expect(d2.getByRole('button', { name: '开更改' })).toBeVisible();
  await d1.goto('/documents/D-H1');
  await d1.getByRole('button', { name: '开更改' }).click();
  await field(d1, '原因').fill('收货人改了门牌号');
  await submitFresh(d1);
  await closeDialog(d1);
  await d2.getByRole('button', { name: '开更改' }).click();
  await field(d2, '原因').fill('同时另一人也想改');
  await submit(d2, false);
  await expect(dialog(d2).getByRole('alert')).toContainText('被改过');
  await closeDialog(d2);
  await d1.getByRole('button', { name: '放弃更改' }).click();
  await field(d1, '原因').fill('门牌号没有变');
  await submitFresh(d1);
  await closeDialog(d1);
  // operations read the document and its desk, no command
  await o1.goto('/documents/D-H1');
  await expect(o1.getByRole('heading', { name: /SHA/ })).toBeVisible();
  for (const name of ['刷新', '复核', '签发', '开更改', '取消']) await expect(o1.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(o1, 'document (operations)');
  await o1.goto('/documents');
  await expect(o1.getByRole('table', { name: '单证台' })).toContainText('已签发');
  await axe(o1, 'documents desk');
  console.log('walk: P-ACME shipper, P-FRA (DE) consignee on O-1; P-ACME credit terms; D-H1 (SH-1 HAWB) drafted by doc-1, approved by doc-2 (not the drafter), O-1 locked, refused without an authority, AUTH-H recorded, issued; its PDF; an amendment refused without a reason then abandoned; Anna Weber (P-FRA) consenting abroad; DS-1 to P-FRA reserved before its copy, refused without a reference, sent; DS-2 reserved, failed, its reservation released by ORG; a conflict told; operations read only');
});

test('an HBL on OM-1 against three originals: approved, issued, one original returned, all surrendered; the carrier master bill recorded and verified by another person', async ({ browser }) => {
  test.setTimeout(420_000);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  await o1.goto('/orders/O-S');
  await o1.getByRole('tab', { name: '当事人' }).click();
  for (const [role, p, reason] of [['SHIPPER', 'P-ACME', '发货人即客户本人'], ['CONSIGNEE', 'P-FRA', '收货人为德国进口商']] as const) {
    await o1.getByRole('button', { name: '设当事人' }).click();
    await field(o1, '角色').selectOption(role);
    await field(o1, '交易方').selectOption(p);
    await field(o1, '地址').selectOption('HQ');
    await field(o1, '原因').fill(reason);
    await submitFresh(o1);
    await closeDialog(o1);
  }
  // OM-1's facts final on FUL's latest evidence of SH-S
  await o1.goto('/ocean-movements/OM-1?tab=bills');
  await expect(o1.getByRole('table', { name: '分提单' }).getByRole('row').filter({ hasText: 'SH-S' })).toBeVisible(); // the page read before its buttons are counted
  if ((await o1.getByRole('button', { name: '定稿单证事实' }).count()) > 0) {
    for (const name of ['取装载证据', '刷新']) {
      await o1.getByRole('table', { name: '分提单' }).getByRole('row').filter({ hasText: 'SH-S' }).getByRole('button', { name }).click();
      await submitFresh(o1, true);
      await closeDialog(o1);
    }
    await o1.getByRole('button', { name: '定稿单证事实' }).click();
    await submitFresh(o1);
    await closeDialog(o1);
  }
  // doc-1 drafts SH-S's HBL against three originals
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/ocean-movements/OM-1?tab=bills');
  await d1.getByRole('table', { name: '分提单' }).getByRole('row').filter({ hasText: 'SH-S' }).getByRole('button', { name: '起草分提单' }).click();
  await field(d1, '单证号').fill('D-S1');
  await field(d1, '放货方式').selectOption('ORIGINALS');
  await field(d1, '正本份数（1–9）').fill('3');
  await submit(d1, false);
  await expect(d1.getByRole('heading', { name: /SHAHBL/ })).toBeVisible();
  await d1.getByRole('tab', { name: '版本内容' }).click();
  const pol = await factOf(d1, '装货港');
  await d1.getByRole('tab', { name: '待办事项' }).click();
  await axe(d1, 'document pending items');
  const d2 = await as(browser, 'doc-2', 'docs');
  await d2.goto('/documents/D-S1');
  await d2.getByRole('button', { name: '复核' }).click();
  await submitFresh(d2);
  await closeDialog(d2);
  await d1.goto('/documents/D-S1?tab=orders');
  await d1.getByRole('button', { name: '锁定当事人' }).click();
  await submitFresh(d1);
  await closeDialog(d1);
  await d1.goto('/issuance-authorities');
  await d1.getByRole('button', { name: '记一条授权' }).click();
  await field(d1, '授权号').fill('AUTH-S');
  await field(d1, '法人').fill('LE-SH');
  await field(d1, '单证种类').selectOption('HBL');
  await field(d1, '签发地（UN/LOCODE，如 CNPVG）').fill(pol);
  await field(d1, '资格说明').fill('无船承运人登记');
  await field(d1, '生效日期').fill(day(-1));
  await field(d1, '依据（证书编号、协议编号）').fill('MOC-NVOCC-001');
  await submitFresh(d1);
  await closeDialog(d1);
  await d1.goto('/documents/D-S1');
  await d1.getByRole('button', { name: '签发', exact: true }).click();
  await submitFresh(d1);
  await closeDialog(d1);
  // the originals: one returned, then the whole set surrendered
  await d1.getByRole('tab', { name: '正本' }).click();
  await expect(d1.getByRole('table', { name: '正本' }).getByRole('row')).toHaveCount(4);
  await d1.getByRole('table', { name: '正本' }).getByRole('row').filter({ hasText: /^1/ }).getByRole('button', { name: '收回' }).first().click();
  await field(d1, '证据').fill('SF1234567890');
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByRole('table', { name: '正本' })).toContainText('已收回');
  await axe(d1, 'document originals');
  await d1.getByRole('button', { name: '电放（交回全部正本）' }).click();
  await field(d1, '证据').fill('TELEX-RELEASE-001');
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByText('已电放').first()).toBeVisible();
  // the carrier's master bill: recorded with its scan; its recorder refused, another person verifies
  await d1.goto('/ocean-movements/OM-1?tab=bills');
  await d1.getByRole('button', { name: '记承运人提单' }).click();
  await field(d1, '签发地（UN/LOCODE）').fill(pol);
  await field(d1, '签发日期').fill(day(0));
  await field(d1, '证据文件').setInputFiles({ name: 'mbl.pdf', mimeType: 'application/pdf', buffer: Buffer.from(`%PDF-1.4 carrier master bill ${tenant}`) });
  await expect(dialog(d1).getByText(/已存：/)).toBeVisible();
  await submitFresh(d1);
  await closeDialog(d1);
  await expect(d1.getByText('待另一人核对')).toBeVisible();
  await expect(d1.getByRole('button', { name: '核对', exact: true })).toHaveCount(0); // not its recorder's to verify (V2.186's review, L7)
  await d2.goto('/ocean-movements/OM-1?tab=bills');
  await d2.getByRole('button', { name: '核对', exact: true }).click();
  await submitFresh(d2);
  await closeDialog(d2);
  await expect(d2.getByText('待另一人核对')).toHaveCount(0);
  await axe(d2, 'ocean movement with its carrier bill');
  console.log(`walk: O-S's parties set; D-S1 (SH-S HBL, three originals) drafted, approved by doc-2, O-S locked, AUTH-S at ${pol}, issued; original 1 returned, the set surrendered; the carrier's master bill recorded with its scan, not offered to its recorder to verify, verified by doc-2`);
});

// --- V2.187 (验收标准_阶段11_界面.md 十八 12): tracking ---

/** A China-time datetime-local value some minutes before now. */
const chinaMinutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000 + 8 * 3_600_000).toISOString().slice(0, 16);

test('tracking: SH-1’s timeline, its operations’ facts and the carrier’s; evidence recorded, a repeat refused, corrected, retracted; a conflict; C-1’s timeline; the carrier reports', async ({ browser }) => {
  test.setTimeout(300_000);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/milestones');
  await axe(o1, 'tracking desk');
  await o1.getByLabel('货票号').fill('SH-1');
  await o1.getByRole('button', { name: '打开时间线' }).first().click();
  await expect(o1.getByRole('heading', { name: /SH-1 的里程碑/ })).toBeVisible();
  const timeline = o1.getByRole('table', { name: '时间线' });
  // a milestone's row by its exact name (已收货 is not 航司已收货)
  const row = (table: typeof timeline, name: string) => table.getByRole('row').filter({ has: o1.getByRole('cell', { name, exact: true }) });
  await expect(row(timeline, '已收货')).toContainText('已完成');
  await row(timeline, '已收货').getByRole('button', { name: /^证据/ }).click();
  await expect(o1.getByRole('table', { name: /已收货 证据/ })).toContainText('作业事实');
  await axe(o1, 'timeline with its evidence');
  // more of SH-1's journey (V2.187's review, M3): screened, built up and handed over (counted by its own pieces); the
  // airline's acceptance, the carrier's own report
  for (const code of ['已安检', '已交货', '已打板']) await expect(row(timeline, code)).toContainText('已完成');
  await row(timeline, '航司已收货').getByRole('button', { name: /^证据/ }).click();
  await expect(o1.getByRole('table', { name: /航司已收货 证据/ })).toContainText('承运人报告');
  // an operation's fact is changed where it is kept: the receipt's link opens its lot
  await row(timeline, '已收货').getByRole('button', { name: /^证据/ }).click();
  await o1.getByRole('table', { name: /已收货 证据/ }).getByRole('link', { name: '在作业页看' }).first().click();
  await expect(o1.getByRole('heading', { name: /^L-/ })).toBeVisible();
  await o1.goBack();
  await expect(o1.getByRole('heading', { name: /SH-1 的里程碑/ })).toBeVisible();
  // the destination's release, recorded from the agent's mail
  const at = chinaMinutesAgo(60);
  const record = async (code: string, source: string, reference: string, when: string, location: string) => {
    await timeline.getByRole('row').filter({ hasText: code }).getByRole('button', { name: '录入' }).click();
    await field(o1, '事件时间（北京时间）').fill(when);
    await field(o1, '文件来源').fill(source);
    await field(o1, '文件编号').fill(reference);
    await field(o1, '地点').fill(location);
  };
  await record('目的地已放行', 'FRA agent mail', 'FRA-REL-001', at, 'DEFRA');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(row(timeline, '目的地已放行')).toContainText('已完成');
  // the same mail at the same time recorded again, saying another place: refused
  await record('目的地已放行', 'FRA agent mail', 'FRA-REL-001', at, 'DEHAM');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('已经录入过');
  await closeDialog(o1);
  // corrected (the place), then retracted
  await row(timeline, '目的地已放行').getByRole('button', { name: /^证据/ }).click();
  const released = o1.getByRole('table', { name: /目的地已放行 证据/ });
  await released.getByRole('button', { name: '更正' }).click();
  await field(o1, '地点').fill('DEFRA CARGO CITY SOUTH');
  await field(o1, '原因').fill('地点写得不够准');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(released).toContainText('DEFRA CARGO CITY SOUTH');
  await released.getByRole('button', { name: '撤回' }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('原因');
  await field(o1, '原因').fill('放行邮件发错了货票');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(row(timeline, '目的地已放行')).toContainText('未到');
  // two sources that disagree on the arrival notice's time: a conflict
  await record('已发到货通知', 'FRA agent mail', 'NFD-1', chinaMinutesAgo(90), 'DEFRA');
  await submitFresh(o1);
  await closeDialog(o1);
  await record('已发到货通知', 'FRA agent portal', 'NFD-P-1', chinaMinutesAgo(30), 'DEFRA');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(row(timeline, '已发到货通知')).toContainText('各方说法不同');
  // the shipment's page shows the same timeline; C-1's own timeline, which SH-1 inherits from
  await o1.goto('/shipments/SH-1?tab=milestones');
  await expect(o1.getByRole('table', { name: '时间线' })).toContainText('从集拼继承'); // a consolidation-level milestone it inherits
  await o1.goto('/milestones/consolidation/C-1');
  await expect(o1.getByRole('heading', { name: /C-1 的里程碑/ })).toBeVisible();
  await expect(row(o1.getByRole('table', { name: '时间线' }), '已打板')).toBeVisible();
  await axe(o1, 'consolidation timeline');
  // the carrier reports: the airline's acceptance of AM-1's ULD, the shipping line's departure of OM-1
  await o1.goto('/carrier-reports');
  await expect(o1.getByRole('table', { name: '空运（航司的证据）' })).toContainText('MU5101/02DEC');
  await axe(o1, 'carrier reports (air)');
  await o1.getByRole('tab', { name: '海运（船公司的事实）' }).click();
  await expect(o1.getByRole('table', { name: '海运（船公司的事实）' })).toContainText('OM-1');
  await axe(o1, 'carrier reports (sea)');
  // the documents desk reads the timeline, records nothing
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto('/milestones/shipment/SH-1');
  await expect(d1.getByRole('table', { name: '时间线' })).toBeVisible();
  await expect(d1.getByRole('button', { name: '录入' })).toHaveCount(0);
  console.log('walk: SH-1’s timeline (received from PHY), DESTINATION_RELEASED recorded, the same mail refused at another place, corrected, retracted; ARRIVAL_NOTIFIED from two sources in conflict; SH-1 inherits C-1’s consolidation milestones; C-1’s timeline; the carrier reports of AM-1 and OM-1; the documents desk reads only');
});

// --- V2.188 (验收标准_阶段11_界面.md 十九 11): exception cases ---

/** The page read again until what the worker does in its own time (a case opened, resolved) shows. */
async function readUntil(page: Page, shown: () => ReturnType<Page['locator']>, what: string) {
  await expect(async () => {
    await page.reload();
    await expect(shown()).toBeVisible({ timeout: 3_000 });
  }, what).toPass({ timeout: 120_000, intervals: [1_000, 3_000, 5_000] });
}

test('exception cases: SH-1’s conflict taken, noted, assigned, taken back with a reason, cancelled; BK-2 moved past SH-3’s window, the customer refuses, then accepts a second change, which resolves its case; 2 cartons offloaded; the documents desk reads only', async ({ browser }) => {
  test.setTimeout(480_000);
  const o1 = await as(browser, 'ops-1', 'ops');
  const o2 = await as(browser, 'ops-2', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  const cases = (page: Page) => page.getByRole('table', { name: '异常台' });
  const rowOf = (page: Page, ...texts: string[]) => texts.reduce((r, hasText) => r.filter({ hasText }), cases(page).getByRole('row')).first();

  // the conflict the tracking walk left on SH-1: from the to-dos to the case's page, from there to its matter
  await o1.goto('/exceptions');
  await readUntil(o1, () => rowOf(o1, '证据冲突', 'SH-1'), 'the conflict’s case');
  await expect(rowOf(o1, '证据冲突', 'SH-1')).toContainText('没人接手');
  await expect(rowOf(o1, '证据冲突', 'SH-1')).toContainText('证据相互矛盾'); // in Chinese, EVT's words folded
  await axe(o1, 'exceptions desk');
  await o1.goto('/?role=ops&module=EVT');
  await o1.getByRole('table', { name: '我的待办' }).getByRole('row').filter({ hasText: 'SH-1' }).filter({ hasText: '证据' }).getByRole('button', { name: /^去处理/ }).first().click();
  await expect(o1).toHaveURL(/\/exception-cases\/EC-/);
  const conflict = o1.url();
  await expect(o1.getByRole('heading', { level: 1 })).toContainText('EC-');
  await axe(o1, 'exception case');
  await o1.getByRole('button', { name: /^去处理/ }).click();
  await expect(o1).toHaveURL(/\/milestones\/shipment\/SH-1/);

  // taken by ops-1 (no reason asked), noted; a note at a stale revision told and re-read; assigned to ops-2 with a reason
  await o1.goto(conflict);
  await o1.getByRole('button', { name: '接手', exact: true }).click();
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('button', { name: '接手', exact: true })).toHaveCount(0); // held already
  await o2.goto(conflict);
  await o2.getByRole('button', { name: '备注', exact: true }).click();
  await field(o2, '备注').fill('代理说以邮件的时间为准');
  await o1.getByRole('button', { name: '备注', exact: true }).click();
  await field(o1, '备注').fill('已经问了目的港代理');
  await submitFresh(o1);
  await closeDialog(o1);
  await submit(o2, false);
  await expect(dialog(o2).getByRole('alert')).toContainText('被改过');
  await dialog(o2).getByRole('button', { name: '重新读取' }).click();
  await expect(dialog(o2)).toContainText('已重新读取');
  await expect(field(o2, '备注')).toHaveValue('代理说以邮件的时间为准');
  await submitFresh(o2);
  await closeDialog(o2);
  await o1.reload();
  await o1.getByRole('button', { name: '转交', exact: true }).click();
  await person(o1, '转交给', 'ops-1');
  await field(o1, '原因').fill('换班，请接着跟');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('现在就由这个人处理'); // to another than the holder
  await person(o1, '转交给', 'ops-2');
  await submitFresh(o1);
  await closeDialog(o1);
  // ops-2 finds it under 只看我的; ops-1 takes it back only with a reason
  await o2.goto('/exceptions?mine=1');
  await expect(rowOf(o2, '证据冲突', 'SH-1')).toContainText('处理中');
  await o1.reload();
  await o1.getByRole('button', { name: '接手', exact: true }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('原因');
  await field(o1, '原因').fill('代理刚回了我，我来处理');
  await submitFresh(o1);
  await closeDialog(o1);
  // the documents desk reads the case of operations, no button
  const d1 = await as(browser, 'doc-1', 'docs');
  await d1.goto(conflict);
  await expect(d1.getByRole('table', { name: '经过' })).toContainText('换班，请接着跟');
  for (const name of ['接手', '转交', '备注', '取消']) await expect(d1.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(d1, 'exception case (documents)');
  // cancelled as raised in error, with a reason; closed: nothing more may be done, and it leaves the open list
  await o1.getByRole('button', { name: '取消', exact: true }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('原因');
  await field(o1, '原因').fill('两份通知说的是同一件事，不是冲突');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '经过' })).toContainText('两份通知说的是同一件事');
  for (const name of ['接手', '转交', '备注', '取消']) await expect(o1.getByRole('button', { name, exact: true })).toHaveCount(0);
  await o1.goto('/exceptions?shipment=SH-1');
  await expect(cases(o1)).toBeVisible(); // the list is read: an empty one says so
  await expect(cases(o1).getByRole('row').filter({ hasText: '证据冲突' })).toHaveCount(0);
  await o1.getByLabel('状态', { exact: true }).selectOption('ALL');
  await expect(rowOf(o1, '证据冲突', 'SH-1')).toContainText('已取消');

  // SH-3 on C-2, its booking BK-2 confirmed within the customer's window (day 3 to 6), then moved to day 8
  await o1.goto('/orders/O-1?tab=lines');
  await o1.getByRole('tab', { name: '货物行' }).click();
  await o1.getByRole('button', { name: '加货物行' }).click();
  await field(o1, '货物描述').fill('急件');
  await field(o1, '件数').fill('2');
  await field(o1, '毛重（公斤）').fill('100');
  await field(o1, '原因').fill('客户又追加两件');
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.goto('/orders/O-1?tab=fulfilment');
  await o1.getByRole('button', { name: '分配', exact: true }).click();
  await field(o1, '货物行').selectOption('3');
  await field(o1, '分配号').fill('O-1-3');
  await field(o1, '件数').fill('2');
  await field(o1, '毛重（公斤）').fill('100');
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.getByRole('table', { name: '履约分配' }).getByRole('row').filter({ hasText: 'O-1-3' }).getByRole('button', { name: '预留给货票' }).click();
  await field(o1, '货票号').fill('SH-3');
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.getByRole('table', { name: '货票预留' }).getByRole('row').filter({ hasText: 'SH-3' }).getByRole('button', { name: '建货票' }).click();
  await submit(o1);
  await closeDialog(o1);
  await o1.goto('/shipments/SH-3');
  await o1.getByRole('button', { name: '改计划' }).click();
  await field(o1, '运输方式').selectOption('AIR');
  await field(o1, '装箱方式').selectOption('LOOSE');
  await field(o1, '起运地').fill('CNPVG');
  await field(o1, '目的地').fill('DEFRA');
  await field(o1, '出发窗口从').fill(`${day(3)}T08:00`);
  await field(o1, '出发窗口到').fill(`${day(6)}T08:00`);
  await field(o1, '原因').fill('按客户要求的出发时间');
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '确认计划' }).click();
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.goto('/consolidations/C-2?tab=houses');
  await o1.getByRole('button', { name: '挂分单' }).click();
  await field(o1, '货票').selectOption('SH-3');
  await submit(o1, false);
  await expect(o1.getByRole('status').filter({ hasText: '已完成：每一步都做了' })).toBeVisible();
  await o1.goto('/consolidations/C-2?tab=bookings');
  await o1.getByRole('button', { name: '新建订舱' }).click();
  await field(o1, '订舱号').fill('BK-2');
  await field(o1, '承运人').selectOption('P-MU');
  await field(o1, '起飞机场').fill('PVG');
  await field(o1, '到达机场').fill('FRA');
  await field(o1, '航班').fill('MU219');
  await field(o1, '出发日期').fill(day(4));
  await field(o1, '件数').fill('2');
  await field(o1, '毛重（公斤）').fill('100');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'BK-2' })).toBeVisible();
  await o1.getByRole('button', { name: '记已发送' }).click();
  await attachMail(o1, 'request-BK-2');
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '承运人确认' }).click();
  await attachMail(o1, 'confirmation-BK-2');
  await field(o1, '编号').fill('781-12345686');
  await field(o1, '开航时间').fill(`${day(4)}T10:00`);
  await submitFresh(o1);
  await closeDialog(o1);
  // its air movement with SH-3 on it: the change below then links the house to the booking (one on no movement is linked by
  // hand, V2.189)
  await o1.goto('/air-movements');
  await o1.getByRole('button', { name: '开空运作业' }).click();
  await field(o1, '作业编号').fill('AM-2');
  await field(o1, '集拼').selectOption('C-2');
  await field(o1, '订舱').selectOption('BK-2');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'AM-2' })).toBeVisible();
  await o1.getByRole('tab', { name: '分单' }).click();
  await o1.getByRole('button', { name: '挂分单号' }).click();
  await field(o1, '货票').selectOption('SH-3');
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.goto('/bookings/BK-2');
  await o1.getByRole('button', { name: '承运人变更' }).click();
  await field(o1, '变更的原因').selectOption('SCHEDULE_CHANGE');
  await attachMail(o1, 'change-BK-2');
  await field(o1, '承运人说的原因').fill('航班取消，改到四天后');
  await field(o1, '航班').fill('MU223');
  await field(o1, '开航时间').fill(`${day(8)}T10:00`);
  await submit(o1, false);
  await expect(o1.getByRole('region', { name: /一步操作：跟订舱变更/ }).getByRole('status')).toContainText('已完成：每一步都做了');

  // the workbench's audit tab: the date awaiting the customer, the case the worker opens (HIGH: outside the window)
  await o1.goto('/consolidations/C-2?tab=audit');
  await expect(o1.getByRole('table', { name: '出发超出客户同意窗口的货票' }).getByRole('row').filter({ hasText: 'SH-3' })).toContainText('BK-2');
  await readUntil(o1, () => o1.getByRole('table', { name: '异常案' }).getByRole('row').filter({ hasText: '改期或改配' }).filter({ hasText: '高' }), 'the capacity change’s case');
  await axe(o1, 'consolidation audit tab');
  // its case's 去处理 comes back to this tab, where the answer is recorded
  await o1.getByRole('table', { name: '异常案' }).getByRole('row').filter({ hasText: '改期或改配' }).getByRole('link', { name: /^EC-/ }).click();
  await expect(o1).toHaveURL(/\/exception-cases\/EC-/);
  const changeId = new URL(o1.url()).pathname.split('/').pop() ?? '';
  await o1.getByRole('button', { name: /^去处理/ }).click();
  await expect(o1).toHaveURL(/\/consolidations\/C-2\?tab=audit/);
  // the customer refuses: the answer's evidence first; the row stays, refused
  const awaiting = (page: Page) => page.getByRole('table', { name: '出发超出客户同意窗口的货票' }).getByRole('row').filter({ hasText: 'SH-3' });
  const answer = (page: Page) => awaiting(page).getByRole('button', { name: '记客户答复' }).click();
  await answer(o1);
  await expect(dialog(o1)).toContainText('BK-2');
  await axe(o1, 'date answer');
  await field(o1, '客户的答复').selectOption('REFUSED');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('编号或说明');
  await evidence(o1, '客户邮件 12-24：不能晚于 30 日');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(awaiting(o1)).toContainText('是'); // 客户已拒绝
  // ops-2 answers while the carrier moves the booking again: told, shown the new departure, asked afresh
  await o2.goto('/exceptions?shipment=SH-3');
  await answer(o2);
  await evidence(o2, '电话 12-24');
  await o1.goto('/bookings/BK-2');
  await o1.getByRole('button', { name: '承运人变更' }).click();
  await field(o1, '变更的原因').selectOption('SCHEDULE_CHANGE');
  await attachMail(o1, 'change-BK-2-again');
  await field(o1, '承运人说的原因').fill('提前一天');
  await field(o1, '航班').fill('MU225');
  await field(o1, '开航时间').fill(`${day(7)}T10:00`);
  await submit(o1, false);
  await expect(o1.getByRole('region', { name: /一步操作：跟订舱变更/ }).getByRole('status')).toContainText('已完成：每一步都做了');
  await submit(o2, false);
  await expect(dialog(o2).getByRole('alert')).toContainText('被改过');
  await dialog(o2).getByRole('button', { name: '重新读取' }).click();
  await expect(dialog(o2)).toContainText('订舱在这期间又变了');
  await expect(dialog(o2)).toContainText(day(7).replaceAll('-', '/').replace(/\/0/g, '/'));
  await expect(field(o2, '编号或说明')).toHaveValue('');
  await axe(o2, 'date answer asked afresh');
  // ops-1 records the acceptance meanwhile: ops-2 is told there is nothing left to answer
  await evidence(o2, '电话 12-24，客户同意');
  await o1.goto('/consolidations/C-2?tab=audit');
  await answer(o1);
  await evidence(o1, '客户邮件 12-24 同意新日期');
  await submitFresh(o1);
  await closeDialog(o1);
  await expect(o1.getByText('已记下 SH-3 的客户答复')).toBeVisible();
  await expect(awaiting(o1)).toHaveCount(0);
  await submit(o2, false);
  await expect(dialog(o2).getByRole('alert')).toContainText('被改过');
  await dialog(o2).getByRole('button', { name: '重新读取' }).click();
  await expect(o2.getByText('SH-3 现在没有要客户答复的日期了')).toBeVisible();
  await expect(dialog(o2)).toHaveCount(0);
  // the platform closes the case by itself, its reason in Chinese
  await o1.goto(`/exception-cases/${changeId}`);
  await readUntil(o1, () => o1.getByRole('table', { name: '经过' }).getByRole('row').filter({ hasText: '解决' }), 'the capacity change’s case resolved');
  await expect(o1.getByRole('table', { name: '经过' })).toContainText('平台核对：这件事不用再处理了');

  // the airline leaves 2 of SH-1's cartons behind: recorded on X-B1, taken by FUL; the desk lists them, a HIGH case
  const wh = await as(browser, 'wh-1', 'warehouse');
  await wh.goto('/load-executions/X-B1?tab=carrier');
  await wh.getByRole('tab', { name: '承运人的证据' }).click();
  for (const [fact, shipment, pieces, ref] of [['DEPARTED', '', '8', 'FSU-DEP-1'], ['OFFLOADED', 'SH-1', '2', 'FSU-OFLD-1']] as const) {
    await wh.getByRole('button', { name: '记承运人的证据' }).click();
    await field(wh, '承运人的事实').selectOption(fact);
    if (shipment) await field(wh, '货票').selectOption(shipment);
    await field(wh, '件数').fill(pieces);
    await field(wh, '航班或航次').fill('MU5101/02DEC');
    await field(wh, '证据编号').fill(ref);
    await submitFresh(wh);
    await closeDialog(wh);
  }
  await o1.goto('/air-movements/AM-1?tab=houses');
  await o1.getByRole('table', { name: '分单' }).getByRole('row').filter({ hasText: 'SH-1' }).getByRole('button', { name: '取装载证据' }).click();
  await submitFresh(o1);
  await closeDialog(o1);
  await o1.goto('/exceptions');
  const offloaded = () => o1.getByRole('table', { name: '被拉下还没走的件' }).getByRole('row').filter({ hasText: 'SH-1' });
  await readUntil(o1, offloaded, 'the pieces offloaded');
  await expect(offloaded()).toContainText('MU5101/02DEC 走 4 件、拉下 2 件');
  await expect(offloaded().getByRole('cell').nth(2)).toHaveText('2'); // 待走
  await readUntil(o1, () => rowOf(o1, '甩货或短装', 'C-1'), 'the offload’s case');
  await o1.getByLabel('严重程度', { exact: true }).selectOption('HIGH');
  await expect(rowOf(o1, '甩货或短装', 'C-1')).toContainText('高');
  await axe(o1, 'exceptions desk with offloaded pieces');
  // the consolidation's open differences: the carrier's offload in Chinese, linked to its load execution
  await o1.goto('/consolidations/C-1?tab=audit');
  const difference = o1.getByRole('table', { name: '未结的差异' }).getByRole('row').filter({ hasText: 'X-B1' });
  await expect(difference).toContainText('承运人拉下');
  await difference.getByRole('link', { name: 'X-B1' }).click();
  await expect(o1.getByRole('table', { name: '差异' }).getByRole('row').filter({ hasText: '承运人拉下' })).toBeVisible();
  console.log('walk: the conflict on SH-1 opened from the to-dos, taken by ops-1, noted by two (a stale note told, re-read), assigned to ops-2, taken back with a reason, cancelled with one; the documents desk read it only; BK-2 moved to day 8 past SH-3’s window: a HIGH capacity change on C-2, the customer’s refusal recorded; moved again to day 7 while ops-2 answered: told, asked afresh, then told ops-1 had answered; the acceptance recorded, the case resolved by the platform; 2 of SH-1’s cartons offloaded: listed, a HIGH case on C-1');
});
