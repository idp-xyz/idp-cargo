import { expect, test, type Browser, type Page } from '@playwright/test';
import { Ground, axe, cny, day, dialog, field, flown, forwarder, hawb, hours, house, signedIn } from './ground';

// V2.194 (验收标准_阶段11_界面.md 二十五): the finance settings and the month end, in a tenant of its own (TENANT_MONTH) the
// worker serves with its stub ERP, which refuses the posting key STUB-REJECT. The ground through the API: HS1 flown. Then
// through the UI: LE's currency and book, a threshold proposed by one person and approved by another, a rate, the tax and
// the numbers of its notes; through the API again its note and the airline's invoice, matched; then the month opened, the
// keys its instructions lack set, one refused by the ERP and issued again, the job closed from the list, opened again and
// closed; the month closed, with what stood before it; a rule loosened by the consultant and approved by the
// administrator, one tightened at once, one withdrawn; the week signed for; the exceptions; axe on every page.

const tenant = process.env.TENANT_MONTH ?? '';
test.skip(!tenant, 'TENANT_MONTH names a tenant of its own, made here, that the worker serves');
test.describe.configure({ mode: 'serial' });
test.use({ actionTimeout: 20_000 });

const le = '/v1/fin/legal-entities/LE';
const hs1 = { house: 'HS1', consol: 'C-S1', booking: 'BK-S1', movement: 'AM-S1', execution: 'X-S1', flight: 'MU587', mawb: '781-12345675', bill: 'SHA0000601', packs: 6, weight: 300, cubicCm: 1_800_000 };
const month = day(0).slice(0, 7);
const monthAfter = (p: string) => { const [y = 0, m = 0] = p.split('-').map(Number); return new Date(Date.UTC(y, m, 1)).toISOString().slice(0, 7); };

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
const submit = (page: Page, name = '提交') => dialog(page).getByRole('button', { name, exact: true }).click();
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const table = (page: Page, name: string) => page.getByRole('table', { name, exact: true });
const row = (page: Page, name: string, text: string | RegExp) => table(page, name).getByRole('row').filter({ hasText: text });
const fact = (page: Page, label: string) => page.locator('dt', { hasText: new RegExp(`^${label}$`) }).locator('xpath=following-sibling::dd[1]').first();
const said = (page: Page, text: string) => expect(page.getByRole('status').filter({ hasText: text }).first()).toBeVisible();
const alert = (page: Page) => dialog(page).getByRole('alert');
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true }).click();
const fromMenu = async (page: Page, name: string, group = '财务') => { await page.getByRole('button', { name: group, exact: true }).first().click(); await page.getByText(name, { exact: true }).first().click(); };
/** The worker's part, waited for on a page read again. */
const until = (page: Page, seen: () => Promise<void>, timeout = 100_000) => expect(async () => { await page.reload(); await seen(); }).toPass({ timeout });

test('the ground: HS1 flown, LE without any finance setting', async ({ request }) => {
  test.setTimeout(150_000);
  const g = new Ground(request, tenant);
  await forwarder(g);
  await house(g, 'HS1', 'party-a', 6, 300, 42, 880_000);
  await flown(g, hs1);
});

test('the finance settings: the book, the threshold by two people, a rate, the tax, the notes’ numbers', async ({ browser }) => {
  test.setTimeout(150_000);
  const f1 = await as(browser, 'mia', 'finance-manager');
  await fromMenu(f1, '期间与记账');
  await said(f1, '这个法人还没有财务设置');
  await expect(button(f1, '打开月份')).toHaveCount(0);
  await axe(f1, 'periods without a policy');
  await f1.getByRole('link', { name: '去财务设置' }).click();
  await expect(f1).toHaveURL(/\/fin-settings\?entity=LE/);
  await said(f1, '先定本位币和账套');
  await tab(f1, '汇率');
  await expect(button(f1, '登记汇率')).toHaveCount(0);
  await tab(f1, '本位币与差异限额');
  await button(f1, '定本位币和账套').click();
  await expect(field(f1, '本位币')).toHaveValue('CNY');
  await field(f1, '账套代码').fill('MAIN');
  await axe(f1, 'open the policy');
  await submit(f1, '定本位币和账套');
  await expect(fact(f1, '账套代码')).toHaveText('MAIN');
  await expect(fact(f1, '成本差异限额')).toHaveText('还没有限额：任何差异都要批。');

  await button(f1, '改限额').click();
  await field(f1, '金额（CNY）').fill('500');
  await field(f1, '预提的百分之几').fill('101');
  await submit(f1);
  await expect(alert(f1)).toContainText('0 到 100');
  await field(f1, '预提的百分之几').fill('2.5');
  await axe(f1, 'propose a threshold');
  await submit(f1);
  await said(f1, '限额已提交。');
  await said(f1, '第 1 版在等批准');
  await expect(button(f1, '改限额')).toHaveCount(0);
  await expect(button(f1, '批准第 1 版限额')).toHaveCount(0);
  const admin = await as(browser, 'ada', 'admin');
  await fromMenu(admin, '财务设置', '设置');
  await expect(row(admin, '成本差异限额', '500.00')).toContainText('2.5');
  await button(admin, '批准第 1 版限额').click();
  await axe(admin, 'approve a threshold');
  await submit(admin, '批准');
  await said(admin, '限额已批准，现在生效。');
  await expect(row(admin, '成本差异限额', '500.00')).toContainText('在用');
  await axe(admin, 'the policy');

  await f1.reload();
  await expect(fact(f1, '成本差异限额')).toContainText('500.00 CNY，或预提的 2.5');
  await tab(f1, '汇率');
  await button(f1, '登记汇率').click();
  await field(f1, '外币').selectOption('USD');
  await field(f1, '汇率').fill('7,1');
  await field(f1, '出处').fill('中国银行中间价');
  await submit(f1);
  await expect(alert(f1)).toContainText('最多 12 位小数');
  await field(f1, '汇率').fill('7.1234');
  await expect(dialog(f1)).toContainText('1 USD = 7.1234 CNY');
  await axe(f1, 'record a rate');
  await submit(f1);
  await said(f1, '汇率已登记。');
  await expect(row(f1, '汇率', '1 USD = 7.1234 CNY')).toContainText('在用');
  await axe(f1, 'the rates');

  await tab(f1, '税务处理');
  await button(f1, '设税务处理').click();
  await field(f1, '费用代码').selectOption('AIR_FREIGHT');
  await field(f1, '税务处理').selectOption('EXEMPT_INTL_FREIGHT_FORWARDING');
  await axe(f1, 'set a tax treatment');
  await submit(f1);
  await said(f1, '税务处理已设好。');
  await button(f1, '设税务处理').click();
  await field(f1, '费用代码').selectOption('AIR_FREIGHT');
  await expect(dialog(f1)).toContainText(`从 ${day(0)} 起`);
  await field(f1, '税务处理').selectOption('TAXABLE');
  await field(f1, '税率').fill('6');
  await submit(f1);
  await expect(alert(f1)).toContainText(`要晚于上一版的开始日期 ${day(0)}`);
  await submit(f1, '取消');
  await axe(f1, 'the tax treatments');

  await tab(f1, '账单号段');
  await button(f1, '定号段').click();
  await field(f1, '格式').fill('DN{yyyy}{seq:5}');
  await expect(dialog(f1)).toContainText(`第一张账单的号码：DN${day(0).slice(0, 4)}00001`);
  await axe(f1, 'register a series');
  await submit(f1, '定号段');
  await said(f1, '号段已定。');
  await button(f1, '定号段').click();
  await field(f1, '格式').fill('D{seq:6}');
  await submit(f1, '定号段');
  await expect(alert(f1)).toContainText('互相包含');
  await field(f1, '格式').fill('CN{seq:6}');
  await submit(f1, '定号段');
  await expect(row(f1, '账单号段', 'CN{seq:6}')).toContainText('CN000001');
  await expect(button(f1, '定号段')).toHaveCount(0);
  await axe(f1, 'the series');
  console.log('walk: LE in CNY, book MAIN; its first threshold 500.00 or 2.5 % proposed by mia and approved by ada; 1 USD = 7.1234 CNY; the air freight exempt; DN{yyyy}{seq:5} and CN{seq:6}');
});

test('through the API: HS1’s note issued, the airline’s invoice matched', async ({ request }) => {
  test.setTimeout(60_000);
  const g = new Ground(request, tenant, 'billing');
  await g.post('finance', `${le}/debtors/party-a/credit-terms`, '"0"', { limit: cny(10_000_000), payment_days: 30, payment_basis: 'INVOICE_DATE', occurred_at: hours(24) });
  await g.post('admin', '/v1/parties/party-a/identifiers', '/v1/parties/party-a', { type: 'CN_USCC', country: 'CN', value: '91310115MA1K4B7C8E', evidence_ref: 'national enterprise credit system' });
  await hawb(g, hs1);
  await g.post('finance', '/v1/fin/billing-profiles/party-a', '', { expected_version: 0, buyer_kind: 'CN_ENTERPRISE', registered_address: '上海市浦东新区世纪大道100号', bank_name: '中国银行上海分行', bank_account: '4567 8901 2345', evidence_ref: 'billing details confirmed by the customer', occurred_at: hours(25) });
  const job = '/v1/fin/jobs/JOB-HS1';
  await g.post('finance', '/v1/fin/jobs', '', { job_id: 'JOB-HS1', shipment_id: 'HS1', occurred_at: hours(25) });
  await g.post('finance', `${job}/charge-lines`, job, { charge_code: 'AIR_FREIGHT', sell: { party_id: 'party-a', amount: cny(880_000) }, cost: { party_id: 'airline-mu', amount: cny(600_000) }, reason: 'the customer’s price', occurred_at: hours(25) });
  await g.post('finance', `${job}/debit-notes`, job, { invoice_id: 'N-1', debtor_party_id: 'party-a', currency: 'CNY', line_nos: [1], invoice_date: day(0), occurred_at: hours(47) });
  const inv = '/v1/fin/creditor-invoices/CI-1';
  await g.post('finance', '/v1/fin/creditor-invoices', '', { invoice_id: 'CI-1', legal_entity_id: 'LE', creditor_party_id: 'airline-mu', supplier_invoice_no: 'MU-S1', invoice_date: day(-1), currency: 'CNY', lines: [{ charge_code: 'AIR_FREIGHT', description: 'freight', amount: 600_000 }], occurred_at: hours(47) });
  await g.post('finance', `${inv}/match`, inv, { matches: [{ line_no: 1, target: { kind: 'JOB_COST', id: 'JOB-HS1', line_no: 1 }, amount: 600_000, final: true }], occurred_at: hours(47) });
});

test('the month opened, the keys set, one refused by the ERP and issued again', async ({ browser }) => {
  test.setTimeout(400_000);
  const f1 = await as(browser, 'mia', 'finance-manager');
  await fromMenu(f1, '期间与记账');
  await expect(f1.getByText('还没有打开过月份')).toBeVisible();
  await button(f1, '打开月份').click();
  const first = day(-3).slice(0, 7);
  await field(f1, '第一个月份').fill(monthAfter(month));
  await submit(f1, '打开月份');
  await expect(alert(f1)).toContainText('不能晚于这个月');
  await field(f1, '第一个月份').fill(first);
  await axe(f1, 'open the first month');
  await submit(f1, '打开月份');
  await said(f1, '月份已打开。');
  await expect(row(f1, '月份', first)).toContainText('mia');
  if (first !== month) { await button(f1, `打开 ${month}`).click(); await submit(f1, '打开月份'); await said(f1, '月份已打开。'); }
  // what stands before its close: the keys no instruction can do without
  await expect(f1.getByRole('link', { name: '7 个科目没有记账键' })).toBeVisible();
  await axe(f1, 'the months');
  await f1.getByRole('link', { name: '7 个科目没有记账键' }).click();
  await expect(f1).toHaveURL(/tab=keys/);
  await expect(table(f1, '记账键').getByRole('row').nth(1)).toContainText('没有');
  await axe(f1, 'the posting keys');
  const set = async (what: string, key: string) => {
    await button(f1, `设记账键：${what}`).click();
    await field(f1, '记账键').fill(key);
    await submit(f1);
    await expect(row(f1, '记账键', what)).toContainText(key);
  };
  await button(f1, '设记账键：应收账款').click();
  await field(f1, '记账键').fill('应收 1122');
  await submit(f1);
  await expect(alert(f1)).toContainText('只能用字母、数字');
  await axe(f1, 'set a posting key');
  await field(f1, '记账键').fill('1122');
  await submit(f1);
  await said(f1, '记账键已设好。');
  const names = await table(f1, '记账键').getByRole('row').allInnerTexts();
  console.log(`walk: the subjects: ${names.slice(1).map((x) => x.replace(/\s+/g, ' ')).join(' | ')}`);
  for (const [what, key] of [['应付账款', '2202'], ['递延收入', '2203'], ['递延成本', '1405'], ['成本池暂挂', '1901']] as const) await set(what, key);
  const revenue = names.find((x) => x.includes('的收入'))!.split('\t')[0]!.trim();
  await set(revenue, '6001.01');
  await set(revenue.replace('的收入', '的成本'), 'STUB-REJECT'); // the account the ERP does not have

  await f1.goto('/posting-instructions');
  await until(f1, async () => { await expect(row(f1, '记账指令', 'STUB-REJECT')).toContainText('作业单 JOB-HS1', { timeout: 4_000 }); }, 200_000);
  await axe(f1, 'the postings to see to');
  await row(f1, '记账指令', 'STUB-REJECT').getByRole('link').first().click();
  await said(f1, 'ERP 退回了这条指令');
  await expect(fact(f1, 'ERP 说的原因')).toContainText('STUB-REJECT');
  await axe(f1, 'a rejected posting');
  await f1.getByRole('link', { name: '看记账键' }).click();
  await set(revenue.replace('的收入', '的成本'), '6401.01');
  await f1.goBack();
  await button(f1, '重新出').click();
  await axe(f1, 'issue again');
  await submit(f1, '重新出');
  await said(f1, '已重新出，新的指令是');
  await expect(button(f1, '重新出')).toHaveCount(0);
  await f1.getByRole('link', { name: '看它的历次指令' }).click();
  await expect(table(f1, '记账指令').getByRole('row')).toHaveCount(3); // the header, the refused one and its successor
  await expect(row(f1, '记账指令', '第 1 次重新出')).toHaveCount(1);
  await until(f1, () => expect(row(f1, '记账指令', '第 1 次重新出')).toContainText('ERP 已入账', { timeout: 4_000 }));
  await f1.goto('/posting-instructions');
  await said(f1, '没有要人处理的指令。');
  console.log('walk: seven keys missing, set; the revenue recognition refused by the ERP for its cost account, issued again with the right one and posted');
});

test('the job closed from the list, opened again, closed; then the month', async ({ browser }) => {
  test.setTimeout(150_000);
  const f1 = await as(browser, 'mia', 'finance-manager');
  await fromMenu(f1, '期间与记账');
  await tab(f1, '可以关的作业单');
  await axe(f1, 'the jobs to close');
  await button(f1, '关单：JOB-HS1').click();
  await axe(f1, 'close a job');
  await submit(f1, '关单');
  await said(f1, 'JOB-HS1 已关单。');
  await expect(f1.getByText('没有可以关的作业单。')).toBeVisible();
  await f1.goto('/jobs/JOB-HS1');
  await button(f1, '重开').click();
  await field(f1, '原因').fill('供应商补了一张发票');
  await axe(f1, 'reopen a job');
  await submit(f1, '重开');
  await said(f1, '作业单已重开。');
  await button(f1, '改收入确认日').click();
  await axe(f1, 'change the recognition date');
  await submit(f1, '取消');
  await button(f1, '关单').click();
  await submit(f1, '关单');
  await said(f1, '作业单已关。');

  await fromMenu(f1, '期间与记账');
  const closing = day(-3).slice(0, 7);
  const next = monthAfter(month);
  await expect(f1.getByText(closing < month ? '没有要处理的，可以关了。' : `${closing} 还没过完`)).toBeVisible();
  await button(f1, `打开 ${next}`).click();
  await submit(f1, '打开月份');
  await expect(row(f1, '月份', next)).toContainText('可以记账');
  await button(f1, `关 ${closing}`).click();
  await expect(dialog(f1)).toContainText('就不能再开');
  await axe(f1, 'close the month');
  await submit(f1, `关 ${closing}`);
  await said(f1, '月份已关。');
  await expect(row(f1, '月份', closing)).toContainText('已关账');
  console.log(`walk: JOB-HS1 closed from the list, opened again, closed; ${next} opened, ${closing} closed`);
});

test('a rule loosened by two people, one tightened at once, one withdrawn; the week signed for; the exceptions', async ({ browser }) => {
  test.setTimeout(150_000);
  const c1 = await as(browser, 'cora', 'consultant');
  await fromMenu(c1, '财务设置', '设置');
  await tab(c1, '规则');
  await expect(table(c1, '现在的规则')).toContainText('标准设置');
  await axe(c1, 'the rules');
  const propose = async (label: string, value: number, why: string) => {
    await button(c1, '提出变更').click();
    await field(c1, label).selectOption({ index: value });
    await field(c1, '原因').fill(why);
    await axe(c1, 'propose a rule');
    await submit(c1);
    await expect(dialog(c1)).toHaveCount(0);
  };
  await button(c1, '提出变更').click();
  await submit(c1);
  await expect(alert(c1)).toContainText('至少改一项');
  const labels = await dialog(c1).locator('label').allInnerTexts();
  console.log(`walk: the rules: ${labels.join(' | ')}`);
  await submit(c1, '取消');
  const rule = labels.find((x) => x.includes('凭证'))!.trim();
  await propose(rule, 2, '小件多，逐条附凭证做不过来');
  await said(c1, '变更已提交。');
  await expect(row(c1, '变更记录', '小件多')).toContainText('放宽');
  const admin = await as(browser, 'ada', 'admin');
  await fromMenu(admin, '财务设置', '设置');
  await tab(admin, '规则');
  await row(admin, '变更记录', '小件多').getByRole('button', { name: /^批准变更/ }).click();
  await expect(dialog(admin)).toContainText('如果现在就生效');
  await axe(admin, 'approve a rule');
  await submit(admin, '批准');
  await said(admin, '变更已批准。');
  await until(admin, () => expect(row(admin, '现在的规则', rule)).toContainText('公司设的', { timeout: 4_000 }));
  await c1.reload();
  await propose(rule, 1, '改回标准');
  await said(c1, '变更只收紧，已经自动批准。');
  await propose(rule, 2, '再放宽一次');
  await row(c1, '变更记录', '再放宽一次').getByRole('button', { name: /^看影响/ }).click();
  await expect(c1.getByText('如果现在就生效')).toBeVisible();
  await row(c1, '变更记录', '再放宽一次').getByRole('button', { name: /^撤回变更/ }).click();
  await field(c1, '原因').fill('先不改这一条');
  await axe(c1, 'withdraw a rule');
  await submit(c1, '撤回');
  await said(c1, '变更已撤回。');
  await tab(admin, '例外和自批');
  await expect(row(admin, '这段时间提过或批过变更的人', 'ada')).toBeVisible();
  await axe(admin, 'the exceptions');

  const f1 = await as(browser, 'mia', 'finance-manager');
  await fromMenu(f1, '财务设置', '设置');
  await tab(f1, '事后复核');
  await axe(f1, 'after the fact');
  await button(f1, '复核签字').click();
  await field(f1, '结论').selectOption('NOT_ACCEPTED');
  await submit(f1, '复核签字');
  await expect(alert(f1)).toContainText('不认可的要写说明');
  await field(f1, '结论').selectOption('ACCEPTED');
  await axe(f1, 'sign for a week');
  await submit(f1, '复核签字');
  await said(f1, '已签字。');
  await expect(f1.getByText(/mia 复核过，认可/)).toBeVisible();
  await expect(button(f1, '复核签字')).toHaveCount(0);
  await tab(f1, '例外和自批');
  await expect(f1.getByRole('heading', { name: '自己批准自己的变更', exact: true })).toBeVisible();
  // the operator reads the settings and changes nothing; the months are finance's
  const o1 = await as(browser, 'otto', 'ops');
  await fromMenu(o1, '财务设置', '设置');
  await expect(fact(o1, '账套代码')).toHaveText('MAIN');
  await expect(button(o1, '改限额')).toHaveCount(0);
  await expect(o1.getByRole('tab', { name: '事后复核' })).toHaveCount(0);
  await o1.goto('/periods');
  await said(o1, '没有权限');
  console.log('walk: the voucher’s rule loosened by cora and approved by ada, tightened again at once, loosened and withdrawn; the last week signed for by mia; otto reads the settings only');
});
