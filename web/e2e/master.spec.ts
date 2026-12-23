import { test, expect, type Browser, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// The browser walk of V2.180 (验收标准_阶段11_界面.md 十一 18), on a real cargo-api and database, in a tenant of its own
// made here through the UI: two administrators (one registers, the other verifies), operations, the warehouse.

const tenant = process.env.TENANT_MASTER || `ui180-${Date.now().toString(36)}`;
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

const field = (page: Page, label: string) => page.getByRole('dialog').getByLabel(label, { exact: true });
const evidence = (page: Page, text: string) => field(page, '编号或说明').fill(text);
async function submit(page: Page, expectDone = true) {
  await page.getByRole('dialog').getByRole('button', { name: '提交' }).click();
  if (expectDone) await expect(page.getByRole('dialog').getByRole('status')).toContainText('已提交');
}
async function closeDialog(page: Page) {
  await page.getByRole('dialog').getByRole('button', { name: /关闭|取消/ }).last().click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
}

test('legal entity: registered, then verified', async ({ browser }) => {
  const a1 = await as(browser, 'admin-1', 'admin');
  await a1.goto('/legal-entities');
  await a1.getByRole('button', { name: '登记法人' }).click();
  await field(a1, '代码').fill('LE-SH');
  await field(a1, '登记名称').fill('上海测试货运代理有限公司');
  await evidence(a1, '营业执照 91310000MA1TEST');
  await submit(a1);
  await closeDialog(a1);
  await a1.getByRole('link', { name: 'LE-SH' }).click();
  await expect(a1.getByText('草稿').first()).toBeVisible();
  await axe(a1, 'legal entity');
  await a1.getByRole('button', { name: '核实' }).click();
  await submit(a1);
  await closeDialog(a1);
  await expect(a1.getByText('已核实').first()).toBeVisible();
  await a1.goto('/legal-entities');
  await axe(a1, 'legal entities');
  console.log('walk: LE-SH registered and verified');
});

test('a new party in four steps, then its legal name corrected', async ({ browser }) => {
  const a1 = await as(browser, 'admin-1', 'admin');
  await a1.goto('/parties');
  await axe(a1, 'parties');
  await a1.getByRole('button', { name: '新建交易方' }).click();
  await field(a1, '代码').fill('P-ACME');
  await field(a1, '法定名称').fill('艾克美贸易有限公司');
  await submit(a1, false);
  await expect(a1.getByRole('heading', { name: '艾克美贸易有限公司' })).toBeVisible();
  await expect(a1.getByRole('region', { name: '接下来' })).toBeVisible();
  // 1 the identifier
  await a1.getByRole('button', { name: '记录证件' }).click();
  await field(a1, '号码').fill('91310000MA1ACME016'); // a valid unified social credit code (GB 32100 check character)
  await evidence(a1, '营业执照扫描件 2026-12-23');
  await submit(a1);
  await closeDialog(a1);
  // 2 activate
  await a1.getByRole('button', { name: '启用' }).click();
  await evidence(a1, '开户审批单 KH-001');
  await submit(a1);
  await closeDialog(a1);
  await expect(a1.getByText('有效').first()).toBeVisible();
  // 3 the role under the legal entity
  await a1.getByRole('button', { name: '批准角色' }).click();
  await field(a1, '法人').selectOption('LE-SH');
  await field(a1, '角色').selectOption('CUSTOMER');
  await evidence(a1, '客户合同 HT-2026-001');
  await submit(a1);
  await closeDialog(a1);
  await expect(a1.getByRole('region', { name: '接下来' })).toHaveCount(0);
  await expect(a1.getByRole('table', { name: '角色' })).toContainText('客户');
  // the same form cannot be sent twice: once done, the dialog only closes
  await a1.getByRole('button', { name: '更正法定名称' }).click();
  await field(a1, '法定名称').fill('艾克美国际贸易有限公司');
  await evidence(a1, '工商变更通知书 BG-2026-07');
  await submit(a1);
  await expect(a1.getByRole('dialog').getByRole('button', { name: '提交' })).toHaveCount(0);
  await closeDialog(a1);
  await expect(a1.getByRole('heading', { name: '艾克美国际贸易有限公司' })).toBeVisible();
  await axe(a1, 'party');
  console.log('walk: P-ACME registered, identifier recorded, activated, CUSTOMER under LE-SH approved; legal name corrected; the done dialog cannot send again');
});

test('addresses: added and changed; a change at a stale version is refused and re-read', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/parties/P-ACME');
  await o1.getByRole('tab', { name: '地址' }).click();
  await o1.getByRole('button', { name: '新增地址' }).click();
  await field(o1, '地址编号').fill('HQ');
  await field(o1, '简码').fill('SHA-HQ');
  await field(o1, '名称（单证上印的）').fill('艾克美国际贸易有限公司');
  await field(o1, '地址第一行').fill('浦东新区世纪大道 100 号');
  await field(o1, '城市').fill('上海');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByRole('table', { name: '地址' })).toContainText('世纪大道 100 号');
  // two people open the same address; the second one's change comes after the first's
  const o2 = await as(browser, 'ops-2', 'ops');
  await o2.goto('/parties/P-ACME');
  await o2.getByRole('tab', { name: '地址' }).click();
  await o1.getByRole('button', { name: '修改' }).click();
  await o2.getByRole('button', { name: '修改' }).click();
  await field(o1, '地址第二行').fill('18 楼');
  await field(o1, '原因').fill('客户通知搬到 18 楼');
  await submit(o1);
  await closeDialog(o1);
  await field(o2, '地址第二行').fill('20 楼');
  await field(o2, '原因').fill('按旧资料改成 20 楼');
  await o2.getByRole('dialog').getByRole('button', { name: '提交' }).click();
  await expect(o2.getByRole('dialog').getByRole('alert')).toContainText('被改过');
  await expect(field(o2, '原因')).toHaveValue('按旧资料改成 20 楼');
  await o2.getByRole('dialog').getByRole('button', { name: '重新读取' }).click();
  await expect(o2.getByRole('dialog').getByRole('status')).toContainText('已重新读取');
  await expect(field(o2, '原因')).toHaveValue('按旧资料改成 20 楼');
  await closeDialog(o2);
  await expect(o2.getByRole('table', { name: '地址' })).toContainText('18 楼');
  await axe(o2, 'addresses');
  console.log('walk: the address added and changed (18 楼); the second change at the old version was refused (409), the form kept, re-read');
});

test('an airline’s ULD data: proposed by one person, verified by another', async ({ browser }) => {
  const a1 = await as(browser, 'admin-1', 'admin');
  await a1.goto('/parties');
  await a1.getByRole('button', { name: '新建交易方' }).click();
  await field(a1, '代码').fill('P-MU');
  await field(a1, '法定名称').fill('东方航空测试');
  await submit(a1, false);
  await expect(a1.getByRole('heading', { name: '东方航空测试' })).toBeVisible();
  await a1.getByRole('button', { name: '记录证件' }).click();
  await field(a1, '证件种类').selectOption('IATA_AIRLINE');
  await field(a1, '签发国家或地区').fill('ZZ');
  await field(a1, '号码').fill('MU');
  await evidence(a1, 'IATA 航司代码表');
  await submit(a1);
  await closeDialog(a1);
  await a1.getByRole('button', { name: '启用' }).click();
  await evidence(a1, '合作协议 HZ-001');
  await submit(a1);
  await closeDialog(a1);
  await a1.getByRole('button', { name: '批准角色' }).click();
  await field(a1, '法人').selectOption('LE-SH');
  await field(a1, '角色').selectOption('CARRIER');
  await evidence(a1, '合作协议 HZ-001');
  await submit(a1);
  await closeDialog(a1);
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/uld-specs');
  await axe(o1, 'ULD carriers');
  await o1.goto('/parties/P-MU?tab=uld');
  await o1.getByRole('button', { name: '提出新版本' }).click();
  await evidence(o1, '航司板型手册 2026 版');
  await submit(o1);
  await closeDialog(o1);
  await expect(o1.getByText('这是你提出的，要由另一人复核')).toBeVisible();
  await expect(o1.getByRole('button', { name: '核实' })).toHaveCount(0);
  const a2 = await as(browser, 'admin-2', 'admin');
  await a2.goto('/parties/P-MU?tab=uld');
  await a2.getByRole('button', { name: '核实' }).click();
  await submit(a2);
  await closeDialog(a2);
  await expect(a2.getByText('已核实').first()).toBeVisible();
  await axe(a2, 'ULD data');
  console.log('walk: P-MU (MU) a carrier; PMC proposed by ops-1, who sees it waits for another; verified by admin-2');
});

test('charge codes: defined, revised, deactivated', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  await o1.goto('/charge-codes');
  await o1.getByRole('button', { name: '新建费用代码' }).click();
  await field(o1, '代码').fill('AFT');
  await field(o1, '中文名').fill('空运费');
  await field(o1, '英文名').fill('Air freight');
  await submit(o1);
  await closeDialog(o1);
  const table = o1.getByRole('table', { name: '费用代码' });
  await expect(table).toContainText('空运费');
  await table.getByRole('button', { name: '修订' }).first().click();
  await field(o1, '中文名').fill('空运运费');
  await submit(o1);
  await closeDialog(o1);
  await expect(table).toContainText('空运运费');
  await table.getByRole('button', { name: '停用' }).first().click();
  await submit(o1);
  await closeDialog(o1);
  await expect(table).not.toContainText('空运运费');
  await o1.getByLabel('包括已停用的').check();
  await expect(table).toContainText('已停用');
  await axe(o1, 'charge codes');
  console.log('walk: AFT defined, revised (空运运费), deactivated, shown again with 已停用');
});

test('the warehouse sees no button for what it may not do', async ({ browser }) => {
  const w = await as(browser, 'warehouse-1', 'warehouse');
  await w.goto('/parties');
  await expect(w.getByRole('table', { name: '交易方' })).toContainText('P-ACME');
  await expect(w.getByRole('button', { name: '新建交易方' })).toHaveCount(0);
  await w.goto('/parties/P-ACME');
  await expect(w.getByRole('heading', { name: '艾克美国际贸易有限公司' })).toBeVisible();
  for (const name of ['启用', '暂停', '归档', '改英文名', '更正法定名称', '记录证件', '批准角色']) {
    await expect(w.getByRole('button', { name, exact: true })).toHaveCount(0);
  }
  console.log('walk: the warehouse reads the parties and sees none of the ORG write buttons');
});

test('the keyboard alone: a new party', async ({ page }) => {
  await signIn(page, 'admin-1', 'admin');
  await page.goto('/parties');
  await page.getByRole('button', { name: '新建交易方' }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('dialog')).toBeVisible();
  await page.keyboard.type('P-KEY');
  await page.keyboard.press('Tab');
  await page.keyboard.type('键盘测试有限公司');
  for (let i = 0; i < 6; i++) {
    const label = await page.evaluate(() => document.activeElement?.textContent ?? '');
    if (label === '提交') break;
    await page.keyboard.press('Tab');
  }
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: '键盘测试有限公司' })).toBeVisible();
  console.log('walk: with the keyboard alone: 新建交易方, the fields, 提交; the party page opened');
});
