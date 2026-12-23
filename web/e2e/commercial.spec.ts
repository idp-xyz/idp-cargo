import { test, expect, type Browser, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// The browser walk of V2.181 (验收标准_阶段11_界面.md 十二 11), on a real cargo-api and database, in a tenant of its own
// made here through the UI: the legal entity, the customer and the consignee (V2.180's pages), a charge code, a rate
// card published by a second person; a quote rated on it, its price approved by another person and accepted; an order
// on it, its parties set and locked (and the lock's refusal), an allocation, a shipment planned and confirmed; a version
// conflict, a reason required, the lists narrowed by the legal entity and status, the warehouse reading only, axe on
// every page, and an order made with the keyboard alone.

const tenant = process.env.TENANT_COMMERCIAL || `ui181-${Date.now().toString(36)}`;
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
  if (expectDone) await expect(dialog(page).getByRole('status')).toContainText('已提交');
}
async function closeDialog(page: Page) {
  await dialog(page).getByRole('button', { name: /关闭|取消/ }).last().click();
  await expect(dialog(page)).toHaveCount(0);
}
const day = (offset: number) => new Date(Date.now() + offset * 86_400_000 + 8 * 3_600_000).toISOString().slice(0, 10);

/** A party made through V2.180's pages: registered, an identifier (or none), activated, its roles under LE-SH approved. */
async function party(page: Page, id: string, name: string, roles: string[], uscc?: string) {
  await page.goto('/parties');
  await page.getByRole('button', { name: '新建交易方' }).click();
  await field(page, '代码').fill(id);
  await field(page, '法定名称').fill(name);
  await submit(page, false);
  await expect(page.getByRole('heading', { name })).toBeVisible();
  await page.getByRole('button', { name: '记录证件' }).click();
  if (uscc) await field(page, '号码').fill(uscc);
  else await field(page, '确认没有这种证件').check();
  await evidence(page, `营业执照 ${id}`);
  await submit(page);
  await closeDialog(page);
  await page.getByRole('button', { name: '启用' }).click();
  await evidence(page, `客户资料审核 ${id}`);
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

/** An office address in the party's address book (V2.180's page). */
async function address(page: Page, partyId: string, id: string, shortCode: string, name: string, line: string, city: string) {
  await page.goto(`/parties/${partyId}`);
  await page.getByRole('tab', { name: '地址' }).click();
  await page.getByRole('button', { name: '新增地址' }).click();
  await field(page, '地址编号').fill(id);
  await field(page, '简码').fill(shortCode);
  await field(page, '名称（单证上印的）').fill(name);
  await field(page, '地址第一行').fill(line);
  await field(page, '城市').fill(city);
  await submit(page);
  await closeDialog(page);
}

test('the master data through V2.180’s pages: the legal entity, a customer who also ships, a consignee; the charge code there', async ({ browser }) => {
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
  await party(a1, 'P-ACME', '艾克美贸易有限公司', ['CUSTOMER', 'SHIPPER'], '91310000MA1ACME016');
  await party(a1, 'P-HANS', '汉斯进口有限公司', ['CONSIGNEE']);
  const o1 = await as(browser, 'ops-1', 'ops');
  await address(o1, 'P-ACME', 'HQ', 'SHA-HQ', '艾克美国际贸易有限公司', '浦东新区世纪大道 100 号', '上海');
  await address(o1, 'P-HANS', 'HQ', 'HANS-HQ', '汉斯进口有限公司', '静安区南京西路 1 号', '上海');
  // a new tenant's catalogue holds the common codes: AIR_FREIGHT among them
  await o1.goto('/charge-codes');
  await expect(o1.getByRole('cell', { name: 'AIR_FREIGHT', exact: true })).toBeVisible();
  console.log('walk: LE-SH verified; P-ACME (customer, shipper) and P-HANS (consignee) active; AIR_FREIGHT in the catalogue');
});

test('a rate card: made, a version drafted and filled, published by the supervisor', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  await o1.goto('/rate-cards');
  await axe(o1, 'rate cards');
  await o1.getByRole('button', { name: '新建价卡' }).click();
  await field(o1, '价卡号').fill('T-AIR');
  await field(o1, '名称').fill('上海空运公司运价');
  await expect(field(o1, '法人')).toHaveValue('LE-SH'); // the title bar's legal entity starts the new card
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: '上海空运公司运价' })).toBeVisible();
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
  await field(o1, '最低收费').fill('500');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText(/条目 1：CNPVG → DEFRA/)).toBeVisible();
  await axe(o1, 'rate card');
  // a second person, who approves tariffs, publishes it
  const s1 = await as(browser, 'sup-1', 'ops-supervisor');
  await s1.goto('/rate-cards/T-AIR');
  await s1.getByRole('button', { name: '发布', exact: true }).click();
  await submit(s1);
  await closeDialog(s1);
  await expect(s1.getByText('第 1 版（已发布）')).toBeVisible();
  console.log('walk: T-AIR made by ops-1, version 1 drafted with CNPVG → DEFRA AIR_FREIGHT 30.00/kg min 500.00, published by sup-1');
});

test('a quote: rated on the card, its low margin approved by another person, accepted on evidence', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  await o1.goto('/quotes');
  await axe(o1, 'quotes');
  await o1.getByRole('button', { name: '新建报价' }).click();
  await field(o1, '客户').selectOption('P-ACME');
  await field(o1, '起运地').fill('CNPVG');
  await field(o1, '目的地').fill('DEFRA');
  await field(o1, '件数').fill('10');
  await field(o1, '毛重（公斤）').fill('500');
  await field(o1, '体积（立方米）').fill('2');
  await axe(o1, 'rating a quote');
  await dialog(o1).getByRole('button', { name: '计价' }).click();
  await expect(dialog(o1).getByRole('heading', { name: '新建报价：建报价' })).toBeVisible();
  await expect(dialog(o1)).toContainText('15,000.00 CNY'); // 500 kg at 30.00
  await field(o1, 'AIR_FREIGHT 的成本（CNY）').fill('14000'); // a margin of 6.67%, below the floor
  await field(o1, '报价号').fill('Q-1');
  await field(o1, '有效期到').fill(day(30));
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'Q-1' })).toBeVisible();
  await expect(o1.getByRole('status').first()).toContainText('价格要另一个人批准');
  await expect(o1.getByText('价卡 T-AIR 第 1 版 条目 1')).toBeVisible(); // the version that priced it (四 13)
  await axe(o1, 'quote');
  // the author does not approve their own price; the supervisor does
  await expect(o1.getByRole('button', { name: '批准价格' })).toHaveCount(0);
  const s1 = await as(browser, 'sup-1', 'ops-supervisor');
  await s1.goto('/quotes/Q-1');
  await s1.getByRole('button', { name: '批准价格' }).click();
  await field(s1, '批准依据').fill('审批单 SP-2026-118');
  await submit(s1);
  await closeDialog(s1);
  await o1.reload();
  await o1.getByRole('button', { name: '客户接受' }).click();
  await evidence(o1, '客户签回的报价单 2026-12-23');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText('已接受').first()).toBeVisible();
  // a second quote, its margin above the floor: priced at once, accepted (the keyboard's order goes on it)
  await o1.goto('/quotes');
  await o1.getByRole('button', { name: '新建报价' }).click();
  await field(o1, '客户').selectOption('P-ACME');
  await field(o1, '起运地').fill('CNPVG');
  await field(o1, '目的地').fill('DEFRA');
  await field(o1, '件数').fill('3');
  await field(o1, '毛重（公斤）').fill('60');
  await dialog(o1).getByRole('button', { name: '计价' }).click();
  await expect(dialog(o1)).toContainText('1,800.00 CNY'); // 60 kg at 30.00, above the 500.00 minimum
  await field(o1, 'AIR_FREIGHT 的成本（CNY）').fill('900');
  await field(o1, '报价号').fill('Q-2');
  await field(o1, '有效期到').fill(day(30));
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'Q-2' })).toBeVisible();
  await expect(o1.getByText('已定价').first()).toBeVisible();
  await o1.getByRole('button', { name: '客户接受' }).click();
  await evidence(o1, '客户邮件确认 2026-12-23');
  await submit(o1);
  await closeDialog(o1);
  console.log('walk: Q-1 rated at 15,000.00 CNY from T-AIR v1, awaiting approval, approved by sup-1, accepted by ops-1; Q-2 priced at 1,800.00 CNY and accepted');
});

test('an order on the quote: a line added, the shipper set and locked; a change under the lock refused', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/quotes/Q-1');
  await o1.getByRole('button', { name: '建订单' }).click();
  await field(o1, '订单号').fill('O-1');
  await field(o1, '货物描述').fill('机器零件');
  await field(o1, '件数').fill('10');
  await field(o1, '毛重（公斤）').fill('500');
  await field(o1, '体积（立方米）').fill('2');
  await field(o1, '运输方式').selectOption('AIR');
  await field(o1, '装箱方式').selectOption('LOOSE');
  await field(o1, '服务范围').selectOption('PORT_TO_PORT');
  await submit(o1, false);
  await expect(o1.getByRole('heading', { name: 'O-1' })).toBeVisible();
  await axe(o1, 'order');
  await o1.getByRole('tab', { name: '货物行' }).click();
  await o1.getByRole('button', { name: '加货物行' }).click();
  await field(o1, '货物描述').fill('备件');
  await field(o1, '件数').fill('2');
  await field(o1, '毛重（公斤）').fill('40');
  await field(o1, '原因').fill('客户追加两箱备件');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '货物行' })).toContainText('备件');
  await o1.getByRole('tab', { name: '当事人' }).click();
  await o1.getByRole('button', { name: '设当事人' }).click();
  await field(o1, '交易方').selectOption('P-ACME');
  await field(o1, '地址').selectOption('HQ');
  await field(o1, '原因').fill('发货人即客户本人');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '当事人' })).toContainText('艾克美贸易有限公司');
  await axe(o1, 'order parties');
  await o1.getByRole('button', { name: '锁定当事人' }).click();
  await field(o1, '锁定方（单证号）').fill('HAWB-001');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText('当事人已锁定：HAWB-001')).toBeVisible();
  // refused: the consignee set while a document holds the parties, in Chinese by its code
  await o1.getByRole('button', { name: '设当事人' }).click();
  await field(o1, '角色').selectOption('CONSIGNEE');
  await field(o1, '交易方').selectOption('P-HANS');
  await field(o1, '地址').selectOption('HQ');
  await field(o1, '原因').fill('收货人为德国进口商');
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('运输单证锁定了订单的当事人');
  await expect(field(o1, '原因')).toHaveValue('收货人为德国进口商'); // the form stays as filled
  await closeDialog(o1);
  await o1.getByRole('button', { name: '解锁' }).click();
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '设当事人' }).click();
  await field(o1, '角色').selectOption('CONSIGNEE');
  await field(o1, '交易方').selectOption('P-HANS');
  await field(o1, '地址').selectOption('HQ');
  await field(o1, '原因').fill('收货人为德国进口商');
  await submit(o1);
  await closeDialog(o1);
  console.log('walk: O-1 on Q-1, line 2 added, P-ACME shipper, locked by HAWB-001; the consignee refused (ORDER_PARTIES_LOCKED) until released, then set');
});

test('the allocation, a shipment from it, its plan amended and confirmed', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/orders/O-1?tab=fulfilment');
  await o1.getByRole('button', { name: '分配', exact: true }).click();
  await field(o1, '分配号').fill('O-1-1');
  await field(o1, '件数').fill('10');
  await field(o1, '毛重（公斤）').fill('500');
  await field(o1, '体积（立方米）').fill('2');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '预留给货票' }).click();
  await field(o1, '货票号').fill('SH-1');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '建货票' }).click();
  await submit(o1);
  await closeDialog(o1);
  await axe(o1, 'order fulfilment');
  await o1.getByRole('link', { name: 'SH-1' }).click();
  await expect(o1.getByRole('heading', { name: 'SH-1' })).toBeVisible();
  await expect(o1.getByRole('status').first()).toContainText('还没有确认');
  await axe(o1, 'shipment');
  await o1.getByRole('button', { name: '改计划' }).click();
  await field(o1, '运输方式').selectOption('AIR');
  await field(o1, '装箱方式').selectOption('LOOSE');
  await field(o1, '起运地').fill('CNPVG');
  await field(o1, '目的地').fill('DEFRA');
  await field(o1, '出发窗口从').fill(`${day(3)}T08:00`);
  await field(o1, '出发窗口到').fill(`${day(4)}T08:00`);
  await field(o1, '原因').fill('航班 CA931 已订舱');
  await submit(o1);
  await closeDialog(o1);
  await o1.getByRole('button', { name: '确认计划' }).click();
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText('计划已确认').first()).toBeVisible();
  await o1.getByRole('tab', { name: '执行' }).click();
  await axe(o1, 'shipment execution');
  console.log('walk: O-1-1 allocated (10 pk, 500 kg), reserved for SH-1, SH-1 made, its plan CNPVG → DEFRA amended and confirmed');
});

test('a version conflict, and a cancellation that needs its reason', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  const o2 = await as(browser, 'ops-2', 'ops');
  await o1.goto('/orders/O-1?tab=lines');
  await o2.goto('/orders/O-1?tab=lines');
  await o1.getByRole('button', { name: '加货物行' }).click();
  await o2.getByRole('button', { name: '加货物行' }).click();
  for (const [p, what] of [[o1, '说明书'], [o2, '包装材料']] as const) {
    await field(p, '货物描述').fill(what);
    await field(p, '件数').fill('1');
    await field(p, '毛重（公斤）').fill('5');
    await field(p, '原因').fill(`客户追加${what}`);
  }
  await submit(o1);
  await closeDialog(o1);
  await submit(o2, false);
  await expect(dialog(o2).getByRole('alert')).toContainText('被改过');
  await expect(field(o2, '货物描述')).toHaveValue('包装材料'); // what was filled stays
  await dialog(o2).getByRole('button', { name: '重新读取' }).click();
  await expect(dialog(o2)).toContainText('已重新读取');
  await submit(o2);
  await closeDialog(o2);
  await expect(o2.getByRole('table', { name: '货物行' })).toContainText('包装材料');
  // a second allocation, its shipment made, then cancelled: it asks why first; the order then releases the reservation
  // (FUL leaves COM's to the order) and the allocation can be revoked (V2.181's review, M1)
  await o1.goto('/orders/O-1?tab=fulfilment');
  await o1.getByRole('button', { name: '分配', exact: true }).click();
  await field(o1, '货物行').selectOption('2');
  await field(o1, '分配号').fill('O-1-2');
  await field(o1, '件数').fill('2');
  await field(o1, '毛重（公斤）').fill('40');
  await submit(o1);
  await closeDialog(o1);
  const row = (id: string) => o1.getByRole('table', { name: '履约分配' }).getByRole('row').filter({ hasText: id });
  await row('O-1-2').getByRole('button', { name: '预留给货票' }).click();
  await field(o1, '货票号').fill('SH-2');
  await submit(o1);
  await closeDialog(o1);
  const reservation = (sh: string) => o1.getByRole('table', { name: '货票预留' }).getByRole('row').filter({ hasText: sh });
  await reservation('SH-2').getByRole('button', { name: '建货票' }).click();
  await submit(o1);
  await closeDialog(o1);
  await expect(reservation('SH-2')).toContainText('货票在计划它');
  await o1.goto('/shipments/SH-2');
  await o1.getByRole('button', { name: '取消货票' }).click();
  await submit(o1, false);
  await expect(dialog(o1).getByRole('alert')).toContainText('原因');
  await field(o1, '原因').fill('客户把备件改走海运');
  await submit(o1);
  await dialog(o1).getByRole('link', { name: 'O-1' }).click();
  await expect(reservation('SH-2')).toContainText('货票已不再计划它');
  await reservation('SH-2').getByRole('button', { name: '释放预留' }).click();
  await submit(o1);
  await closeDialog(o1);
  await row('O-1-2').getByRole('button', { name: '撤销' }).click();
  await submit(o1);
  await closeDialog(o1);
  await expect(row('O-1-2')).toContainText('已撤销');
  await axe(o1, 'order fulfilment after a cancellation');
  console.log('walk: two people added a line to O-1 at once: the second was told, re-read and sent it again; SH-2 cancelled with its reason, the order released its reservation and revoked O-1-2');
});

test('the lists, narrowed by the legal entity and status; the warehouse reads only', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.getByLabel('当前法人').selectOption('LE-SH');
  for (const [path, id, name] of [['/orders', 'O-1', 'orders'], ['/shipments', 'SH-1', 'shipments'], ['/quotes', 'Q-1', 'quotes']] as const) {
    await o1.goto(path);
    await expect(o1.getByRole('link', { name: id, exact: true })).toBeVisible();
    await expect(o1.getByLabel('法人', { exact: true })).toHaveValue('LE-SH');
    await axe(o1, name);
  }
  await o1.goto('/orders');
  await o1.getByLabel('状态', { exact: true }).selectOption('CANCELLED');
  await expect(o1.getByText('没有记录')).toBeVisible();
  await o1.getByLabel('状态', { exact: true }).selectOption('');
  await expect(o1.getByRole('link', { name: 'O-1', exact: true })).toBeVisible();
  const w = await as(browser, 'wh-1', 'warehouse');
  await w.goto('/orders/O-1');
  await expect(w.getByRole('heading', { name: 'O-1' })).toBeVisible();
  for (const name of ['改运输', '报关安排', '关闭订单', '取消订单']) await expect(w.getByRole('button', { name, exact: true })).toHaveCount(0);
  await w.goto('/shipments/SH-1');
  for (const name of ['改计划', '确认计划', '取消货票']) await expect(w.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(w, 'shipment (warehouse)');
  console.log('walk: the three lists show LE-SH’s records under the title bar’s choice; CANCELLED shows none; the warehouse sees no order or shipment buttons');
});

test('the keyboard alone: an order on the accepted quote', async ({ page }) => {
  await signIn(page, 'ops-1', 'ops');
  await page.goto('/quotes/Q-2');
  await page.getByRole('button', { name: '建订单' }).focus();
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toBeVisible();
  await page.keyboard.type('O-KEY'); // the order id has the focus
  const tabTo = async (label: string) => {
    for (let i = 0; i < 12; i++) {
      await page.keyboard.press('Tab');
      const id = await page.evaluate(() => document.activeElement?.id ?? '');
      if (id && (await page.locator(`label[for="${id}"]`).textContent()) === label) return;
    }
    throw new Error(`no field ${label}`);
  };
  await tabTo('货物描述');
  await page.keyboard.type('键盘录入的货物');
  await tabTo('件数');
  await page.keyboard.type('3');
  await tabTo('毛重（公斤）');
  await page.keyboard.type('60');
  for (let i = 0; i < 12; i++) {
    if ((await page.evaluate(() => document.activeElement?.textContent ?? '')) === '提交') break;
    await page.keyboard.press('Tab');
  }
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'O-KEY' })).toBeVisible();
  console.log('walk: with the keyboard alone: 建订单, the fields, 提交; the order page opened');
});
