import { expect, test, type Browser, type Page } from '@playwright/test';
import { Ground, axe, dialog, field, forwarder, house, signedIn } from './ground';

// V2.196 (验收标准_阶段11_界面.md 二十七): screening and personal data, in a tenant of its own (TENANT_COMPLIANCE) that the worker
// serves (it screens the parties again when the gate opens and when a list changes). A list's file read, one wrong row
// named, imported by one compliance person and made active by another; the gate opened; a party held at a medium level
// released, one at the highest released and then reviewed by another, a third's hit confirmed; the operator told only that a
// party is held. A person's request registered, their places found, the copy shown once and gone with the page, noted and
// closed; a consent recorded and the contact erased; who read it; the safeguard of the transfers abroad; axe on every page.

const tenant = process.env.TENANT_COMPLIANCE ?? '';
test.skip(!tenant, 'TENANT_COMPLIANCE names a tenant of its own, made here');
test.describe.configure({ mode: 'serial' });
test.use({ actionTimeout: 20_000 });

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
const submit = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true }).click();
const button = (page: Page, name: string | RegExp) => page.getByRole('button', { name, exact: true });
const table = (page: Page, name: string) => page.getByRole('table', { name, exact: true });
const row = (page: Page, name: string, text: string | RegExp) => table(page, name).getByRole('row').filter({ hasText: text });
const said = (page: Page, text: string) => expect(page.getByRole('status').filter({ hasText: text }).first()).toBeVisible();
const alert = (page: Page) => dialog(page).getByRole('alert');
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true }).click();
const closed = (page: Page) => expect(dialog(page)).toHaveCount(0);
/** The page from the side menu; pressing a group that is open closes it, so it is pressed until the page is listed. */
const fromMenu = async (page: Page, name: string, group = '合规与隐私') => {
  const item = page.getByText(name, { exact: true }).first();
  await expect(async () => { await page.getByRole('button', { name: group, exact: true }).first().click(); await expect(item).toBeVisible({ timeout: 1_000 }); }).toPass({ timeout: 15_000 });
  await item.click();
};
const file = (name: string, text: string) => ({ name, mimeType: 'text/csv', buffer: Buffer.from(text) });

test('the ground: the forwarder, an order, and the consignee’s person', async ({ request }) => {
  test.setTimeout(90_000);
  const g = new Ground(request, tenant);
  await forwarder(g);
  await house(g, 'SH-1', 'party-a', 10, 200, 12);
  await g.post('ops', '/v1/parties/consignee-us/contacts', '/v1/parties/consignee-us/contacts?purpose=DOCUMENTS', { contact_id: 'C-LEE', contact: { purposes: ['DOCUMENTS'], name: 'Morgan Lee', phone: '+1 212 555 0147', email: 'morgan.lee@consignee.example' }, default_for: ['DOCUMENTS'] });
});

test('a list imported from a file by one, made active by another; the gate opened', async ({ browser }) => {
  test.setTimeout(150_000);
  const cleo = await as(browser, 'cleo', 'compliance');
  await fromMenu(cleo, '合规筛查');
  await expect(cleo.getByText('现在没有扣留的。')).toBeVisible();
  await axe(cleo, 'nobody held');
  await tab(cleo, '名单');
  await button(cleo, '导入名单').click();
  await field(cleo, '名单编号').fill('cn-ec');
  await field(cleo, '种类').selectOption({ index: 1 });
  await field(cleo, '名单叫什么').fill('出口管制管控名单');
  await field(cleo, '从哪里取得').fill('https://list.example/2026-12.csv');
  const listed = dialog(cleo).getByLabel(/^名单文件/);
  await listed.setInputFiles(file('list.csv', '名称,别名,证件号,国家,原文\nShanghai Shipper Ltd,,,CN,\n,only an alias,,CN,\nNew York Consignee Inc,NYC Inc;N.Y. Consignee,,USA,'));
  await expect(alert(cleo)).toContainText('第 3 行：没有名称');
  await expect(alert(cleo)).toContainText('第 4 行：国家要写两个字母的代码');
  await axe(cleo, 'a list with wrong rows');
  await listed.setInputFiles(file('list.csv', '名称,别名,证件号,国家,原文\nCustomer B, Ltd,,,CN,'));
  await expect(alert(cleo)).toContainText('第 2 行：格数和第一行不一样');
  const imported = '名称,别名,证件号,国家,原文\nShanghai Shipper Ltd,,,CN,\nNew York Consignee Inc,NYC Inc;N.Y. Consignee,,US,"Entry 2, as published"\nCustomer B,,,CN,';
  await listed.setInputFiles(file('list.csv', imported));
  await expect(dialog(cleo).getByText(/^读到 3 条/)).toBeVisible();
  await axe(cleo, 'a list to import');
  await submit(cleo, '导入');
  await closed(cleo);
  await said(cleo, '已导入第 1 版，等另一位合规人员核对。');
  await axe(cleo, 'the lists');
  await cleo.getByRole('link', { name: '出口管制管控名单', exact: true }).click();
  await said(cleo, '这一版是你导入的');
  await expect(cleo.getByRole('button', { name: /^核对并启用/ })).toHaveCount(0);

  const cole = await as(browser, 'cole', 'compliance');
  await fromMenu(cole, '合规筛查');
  await tab(cole, '名单');
  await cole.getByRole('link', { name: '出口管制管控名单', exact: true }).click();
  // the second person checks the entries as they are kept, and the importer's file against the version's digest
  await button(cole, '看条目：第 1 版').click();
  await expect(table(cole, '条目').getByRole('row')).toHaveCount(4);
  await cole.getByLabel('名称、别名或证件号').fill('nyc inc');
  await button(cole, '筛选').click();
  await expect(table(cole, '条目').getByRole('row')).toHaveCount(2);
  await expect(row(cole, '条目', 'New York Consignee Inc')).toContainText('Entry 2, as published');
  await axe(cole, 'the entries of a list');
  await tab(cole, '版本');
  await button(cole, '核对并启用第 1 版').click();
  const theirs = dialog(cole).getByLabel(/^导入用的文件/);
  await theirs.setInputFiles(file('list.csv', '名称\nCustomer B\n'));
  await expect(alert(cole)).toContainText('不是同一份文件');
  await theirs.setInputFiles(file('list.csv', imported));
  await expect(dialog(cole).getByText('是同一份文件：SHA-256 和条数（3 条）都对得上。')).toBeVisible();
  await axe(cole, 'a list to verify');
  await submit(cole, '核对并启用');
  await said(cole, '已启用。');
  await expect(row(cole, '版本', 'https://list.example/2026-12.csv')).toContainText('cleo');
  await axe(cole, 'a list in force');
  await fromMenu(cole, '合规筛查');
  await tab(cole, '筛查门');
  await expect(cole.getByText('从来没有开过。')).toBeVisible();
  await button(cole, '打开筛查门').click();
  await expect(dialog(cole)).toContainText('没筛过的交易方和地址一律按扣留处理');
  await submit(cole, '打开筛查门');
  await said(cole, '筛查门已打开。');
  await expect(cole.getByRole('heading', { name: '筛查门开着' })).toBeVisible();
  await axe(cole, 'the gate open');
  console.log('walk: a list of 3 entries, two wrong rows named first, imported by cleo and made active by cole; the gate open');
});

test('held parties: released, released and reviewed by another, a hit confirmed; the operator sees no list', async ({ browser }) => {
  test.setTimeout(180_000);
  const cleo = await as(browser, 'cleo', 'compliance');
  // the worker screens the parties by itself; one screened by hand meanwhile makes the same case
  await cleo.goto('/parties/party-b');
  await button(cleo, '合规筛查').click();
  await field(cleo, '为什么现在筛').fill('名单刚启用，先筛这一家');
  await axe(cleo, 'screen a party now');
  await submit(cleo, '开始筛查');
  // the worker may have screened party-b already: then nothing new, and the held ones a press away
  await expect(dialog(cleo)).toContainText(/已经筛过。|这次没有新的结果/);
  await dialog(cleo).getByRole('link').click();
  await expect(cleo).toHaveURL(/\/screening(-cases\/.+)?$/);
  if (cleo.url().endsWith('/screening')) await cleo.getByRole('link', { name: '打开 party-b 的筛查案', exact: true }).click();
  await said(cleo, '命中的级别是“高”');
  await expect(row(cleo, '命中', 'Customer B')).toContainText('出口管制管控名单 第 1 版');
  await axe(cleo, 'a case held');
  await button(cleo, '确认命中').click();
  await field(cleo, '原因').fill('营业执照和名单上的登记号一致');
  await field(cleo, '向主管部门报告').selectOption({ index: 1 });
  await field(cleo, '报告编号或为什么不用报').fill('已报告，编号 2026-778，12 月 27 日');
  await axe(cleo, 'confirm a hit');
  await submit(cleo, '确认命中');
  await said(cleo, '已确认命中。');
  await expect(button(cleo, '放行')).toHaveCount(0);

  const heldOnes = '扣留的';
  await fromMenu(cleo, '合规筛查');
  await expect(async () => {
    await cleo.reload();
    await expect(row(cleo, heldOnes, 'shipper-co')).toHaveCount(1, { timeout: 2_000 });
    await expect(row(cleo, heldOnes, 'consignee-us')).toHaveCount(1, { timeout: 2_000 });
  }).toPass({ timeout: 90_000 });
  await axe(cleo, 'the parties held');
  await cleo.getByRole('link', { name: '打开 shipper-co 的筛查案', exact: true }).click();
  await said(cleo, '被扣住了，要合规人员决定');
  await button(cleo, '放行').click();
  await field(cleo, '原因').fill('名称相近，不是同一家公司');
  await submit(cleo, '放行');
  await expect(alert(cleo)).toContainText('请填写依据');
  await field(cleo, '依据').fill('营业执照上的统一社会信用代码不同');
  await axe(cleo, 'release a hold');
  await submit(cleo, '放行');
  await said(cleo, '已放行。');
  await tab(cleo, '决定');
  await expect(row(cleo, '决定', '统一社会信用代码')).toContainText('cleo');
  await axe(cleo, 'the decisions of a case');

  await fromMenu(cleo, '合规筛查');
  await cleo.getByRole('link', { name: '打开 consignee-us 的筛查案', exact: true }).click();
  await button(cleo, '放行').click();
  await expect(dialog(cleo)).toContainText('还要另一位合规人员复核');
  await field(cleo, '原因').fill('同名，但地址和负责人都不同');
  await field(cleo, '依据').fill('纽约州公司登记 DOS ID 不同');
  await submit(cleo, '放行');
  await said(cleo, '已放行，等另一位合规人员复核。');
  await said(cleo, '这次放行是你做的');
  const waiting = cleo.url().split('/').pop() ?? '';
  await expect(button(cleo, '复核放行')).toHaveCount(0);
  const cole = await as(browser, 'cole', 'compliance');
  // the to-do of a case waiting for its review leads there
  await cole.getByRole('button', { name: `去处理：GET /v1/screening-cases/${waiting}`, exact: true }).click();
  await expect(cole).toHaveURL(new RegExp(`/screening-cases/${waiting}$`));
  await expect(cole.getByText('纽约州公司登记 DOS ID 不同')).toBeVisible();
  await button(cole, '复核放行').click();
  await field(cole, '复核意见').fill('核对过登记，同意');
  await axe(cole, 'review a release');
  await submit(cole, '复核放行');
  await said(cole, '已复核，放开了。');
  await tab(cole, '历次筛查');
  await axe(cole, 'the runs of a case');

  // the operator is told that the party is held and that the gate is on, and nothing of the list
  const otto = await as(browser, 'otto', 'ops');
  await otto.goto('/screening?tab=gate');
  await expect(otto.getByRole('heading', { name: '筛查门开着' })).toBeVisible();
  await expect(otto.getByRole('tab', { name: heldOnes, exact: true })).toHaveCount(0);
  await expect(otto.getByText('出口管制管控名单')).toHaveCount(0);
  await axe(otto, 'the gate, read only');
  await otto.goto('/orders/O-SH-1');
  await expect(button(otto, '合规筛查')).toHaveCount(1); // CUS takes a screening from whoever works with it
  console.log('walk: party-b confirmed with its report, shipper-co released, consignee-us released by cleo and reviewed by cole; the operator sees the gate and no list');
});

test('a person’s request: found, copied once, noted, closed; a consent; the contact erased', async ({ browser }) => {
  test.setTimeout(150_000);
  const pia = await as(browser, 'pia', 'privacy');
  await fromMenu(pia, '个人信息');
  await expect(pia.getByText('没有请求。')).toBeVisible();
  await button(pia, '登记请求').click();
  await field(pia, '工单号').fill('T-2026-31');
  await submit(pia, '登记请求');
  await expect(alert(pia)).toContainText('姓名、电话、邮箱至少填一样');
  await field(pia, '邮箱').fill('morgan.lee@consignee.example');
  await axe(pia, 'register a request');
  await submit(pia, '登记请求');
  await expect(pia).toHaveURL(/\/personal-data-requests\/.+/);
  await expect(row(pia, '找到的地方', '交易方 consignee-us 的联系人')).toContainText('邮箱');
  await axe(pia, 'where the person is');
  await button(pia, '生成副本').click();
  await submit(pia, '生成副本');
  await expect(alert(pia)).toContainText('先勾选确实是本人的');
  await submit(pia, '取消');
  await pia.getByRole('checkbox', { name: '第 1 处是本人', exact: true }).check();
  await button(pia, '生成副本').click();
  await submit(pia, '生成副本');
  await expect(row(pia, '本人的个人信息副本', '电话')).toContainText('+1 212 555 0147');
  await axe(pia, 'a copy');
  const [download] = await Promise.all([pia.waitForEvent('download'), button(pia, '下载副本').click()]);
  expect(download.suggestedFilename()).toMatch(/^个人信息副本-.+\.csv$/);
  expect(await pia.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href]))).not.toContain('555 0147');
  await pia.reload();
  await expect(row(pia, '找到的地方', '交易方 consignee-us 的联系人')).toBeVisible();
  await expect(pia.getByText('+1 212 555 0147')).toHaveCount(0);

  await pia.getByRole('link', { name: /^交易方 consignee-us 的联系人/ }).click();
  await pia.getByLabel(/^查看用途/).selectOption('DOCUMENTS');
  const person = row(pia, '联系人', 'Morgan Lee');
  await expect(person).toContainText('未记录');
  await person.getByRole('button', { name: '登记同意：Morgan Lee', exact: true }).click();
  await field(pia, '同意从哪来').selectOption({ index: 1 });
  await field(pia, '告知书版本').fill('2026-12');
  await dialog(pia).getByLabel('同意提供给收货人、代理等其他人').check();
  await field(pia, '编号或说明').fill('consent form 2026-12');
  await axe(pia, 'record a consent');
  await submit(pia, '登记同意');
  await submit(pia, '关闭');
  await expect(person).toContainText('可以提供、不出境');
  await button(pia, '看谁看过').click();
  await expect(row(pia, '谁看过联系人', 'pia').first()).toBeVisible();
  await axe(pia, 'who read the contacts');
  await person.getByRole('button', { name: '清除 Morgan Lee', exact: true }).click();
  await field(pia, '原因').fill('本人要求删除，工单 T-2026-31');
  await axe(pia, 'erase a contact');
  await submit(pia, '清除');
  await submit(pia, '关闭');
  await expect(pia.getByText('Morgan Lee')).toHaveCount(0);

  await fromMenu(pia, '个人信息');
  await pia.getByRole('link', { name: 'T-2026-31', exact: true }).click();
  await button(pia, '备注').click();
  await field(pia, '做了什么').fill('通讯录里的联系人已清除');
  await submit(pia, '备注');
  await said(pia, '已备注。');
  await button(pia, '结案').click();
  await field(pia, '处理结果').fill('副本已交本人，联系人已清除');
  await axe(pia, 'close a request');
  await submit(pia, '结案');
  await said(pia, '已结案。');
  await expect(button(pia, '生成副本')).toHaveCount(0);
  await tab(pia, '处理记录');
  await expect(row(pia, '处理记录', '通讯录里的联系人已清除')).toBeVisible();
  await expect(row(pia, '处理记录', '副本包括第 1 处')).toBeVisible();
  await axe(pia, 'a request closed');
  await fromMenu(pia, '个人信息');
  await expect(row(pia, '本人的请求', 'T-2026-31')).toContainText('已结案');
  await axe(pia, 'the requests');

  await tab(pia, '到期的订单联系人');
  await expect(pia.getByText('现在没有到期的。')).toBeVisible();
  await axe(pia, 'no contacts due');
  await tab(pia, '出境登记');
  await button(pia, '登记保障').click();
  await field(pia, '种类').selectOption({ index: 1 });
  await field(pia, '备案号或证书编号').fill('SCC-2026-0091');
  await field(pia, '生效').fill('2026-01-01');
  await field(pia, '编号或说明').fill('SCC-2026-0091.pdf');
  await axe(pia, 'record a safeguard');
  await submit(pia, '登记保障');
  await said(pia, '已登记。');
  await expect(pia.getByText('SCC-2026-0091')).toBeVisible();
  await axe(pia, 'the transfers abroad');
  console.log('walk: T-2026-31 found by an e-mail alone, copied once and gone after a reload, noted, closed; a consent, then the contact erased; a safeguard of the transfers abroad');
});

test('the keyboard goes past the menus to the page itself', async ({ browser }) => {
  const otto = await as(browser, 'otto', 'ops');
  await otto.goto('/orders');
  await expect(otto.getByRole('main')).toBeVisible();
  await otto.locator('body').press('Tab');
  const skip = otto.getByRole('link', { name: '跳到正文', exact: true });
  await expect(skip).toBeFocused();
  await axe(otto, 'the way past the menus');
  await skip.press('Enter');
  await expect(otto.getByRole('main')).toBeFocused();
  console.log('walk: the first Tab offers the page itself');
});

test('the refusal of a hidden address reads as one', async ({ browser }) => {
  const walt = await as(browser, 'walt', 'warehouse');
  for (const path of ['/screening-lists/cn-ec', '/personal-data-requests', '/screening-cases/x']) {
    await walt.goto(path);
    await expect(walt.getByRole('main').getByRole('status').first()).toHaveText('你没有执行这个操作的权限');
  }
});
