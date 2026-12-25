import { expect, test, type Browser, type Page } from '@playwright/test';
import { Ground, axe, booked, cny, consolidation, departs, dialog, field, forwarder, hours, house, proof, received, signedIn } from './ground';

// V2.191 (验收标准_阶段11_界面.md 二十二 21): the cost pools, the creditors' invoices and the profit, in a tenant of its own
// (TENANT_PAYABLES) the worker serves, for the dispute's exception case. The ground through the API: C-P1 with HP1 and HP2
// on a PMC and HP3 loose, handed over; C-P2 with its freight divided over HP4 and HP5, HP5 then detached. Then through the
// UI: a pool opened from its consolidation, the master's freight and the PMC's handling recorded, previewed by one finance
// person and submitted by another; the airline's invoice recorded and matched with a variance, approved by another person,
// the freight divided again; an invoice disputed, its exception case without a cancel button closed by itself; an invoice
// recorded by mistake cancelled; the pool closed and reopened; who bears HP5's part; the losing job reviewed by another
// person; what changes while a dialog is open, by FIN's own refusals; the operator who sees no cost; axe on every page.

const tenant = process.env.TENANT_PAYABLES ?? '';
test.skip(!tenant, 'TENANT_PAYABLES names a tenant of its own, made here, that the worker serves');
test.describe.configure({ mode: 'serial' });

test('the ground: C-P1 built on a PMC and handed over, C-P2’s freight divided and HP5 detached; the jobs with their revenue', async ({ request }) => {
  test.setTimeout(180_000);
  const g = new Ground(request, tenant);
  await forwarder(g);
  const houses = [['HP1', 'party-a', 8, 400, 900_000], ['HP2', 'party-b', 6, 300, 700_000], ['HP3', 'party-b', 3, 150, 100_000], ['HP4', 'party-a', 4, 200, 400_000], ['HP5', 'party-b', 4, 200, 400_000]] as const;
  for (const [id, customer, packs, weight, sell] of houses) await house(g, id, customer, packs, weight, 42, sell);
  await consolidation(g, 'C-P1', departs);
  await consolidation(g, 'C-P2', departs + 24);
  await booked(g, 'BK-P1', 'C-P1', 'AM-P1', 'MU587', '781-12345675', departs, 17, 850, [{ type: 'PMC', count: 1, deck: 'MAIN_DECK', max_gross_kg: 6800, max_cargo_kg: 6680, contour: 'Q7', basis: '主舱板位 B77F' }]);
  await booked(g, 'BK-P2', 'C-P2', 'AM-P2', 'MU589', '781-23456786', departs + 24, 8, 400);
  for (const [i, [id]] of houses.entries()) {
    const op = await g.post('ops', '/v1/operations/attach-house', '', { consolidation_id: i < 3 ? 'C-P1' : 'C-P2', shipment_id: id, house_bill: `SHA000040${i + 1}`, occurred_at: hours(11) });
    expect(op.state, id).toBe('DONE');
  }
  await received(g, 'C-P1', [['HP1', 8, 400, 1_200_000], ['HP2', 6, 300, 900_000], ['HP3', 3, 150, 600_000]]); // measured: divided by chargeable weight
  // the PMC built with HP1 and HP2, weighed, completed; HP3 tendered loose; both handed over
  const c1 = '/v1/consolidations/C-P1';
  const origin = (await g.get(c1)).body.current.origin;
  await g.post('ops', `${c1}/load-units`, c1, { kind: 'ULD', type_code: 'PMC', deck: 'MAIN_DECK', occurred_at: hours(12) });
  await g.post('ops', `${c1}/close`, c1, { occurred_at: hours(13) });
  const x = '/v1/load-executions/X-P1';
  await g.post('ops', '/v1/load-executions', '', { execution_id: 'X-P1', consolidation_id: 'C-P1', kind: 'BUILD_UP', facility: { location: origin, code: 'SHA-WH1' }, load_unit_no: 1, occurred_at: hours(14) });
  await g.post('ops', `${x}/start`, '"1"', { occurred_at: hours(14) });
  for (const [id, packs] of [['HP1', 8], ['HP2', 6]] as const) await g.post('ops', `${x}/loaded`, x, { lot_id: `L-${id}`, packs, evidence: proof('WMS', `BUILD-${id}`, 14), occurred_at: hours(14) });
  await g.post('ops', `${x}/build-up/uld`, x, { uld_number: 'PMC12345MU', owner: 'AIRLINE', tare_kg: 110, nets_kg: 15, marked_max_gross_kg: 6800, occurred_at: hours(14) });
  await g.post('ops', `${x}/build-up/checks`, x, { passed: true, evidence: proof('WMS', 'SVC-P1', 14), occurred_at: hours(14) });
  await g.post('ops', `${x}/build-up/weighings`, x, { gross_kg: 825, scale: 'SHA-WH1 platform scale', ticket: proof('SCALE-3', 'WT-P1', 14), occurred_at: hours(14) });
  await g.post('ops', `${x}/build-up/complete`, x, { contour_passed: true, contour: 'Q7', position_pending: true, tag_destination: 'JFK', tag: proof('PHOTO', 'TAG-P1', 14), occurred_at: hours(14) });
  const loose = '/v1/load-executions/X-P2';
  await g.post('ops', '/v1/load-executions', '', { execution_id: 'X-P2', consolidation_id: 'C-P1', kind: 'TENDER', facility: { location: origin, code: 'PVG-EASTERN' }, occurred_at: hours(15) });
  await g.post('ops', `${loose}/start`, '"1"', { occurred_at: hours(15) });
  await g.post('ops', `${loose}/loaded`, loose, { lot_id: 'L-HP3', packs: 3, evidence: proof('TRUCK-APP', 'DLV-HP3', 15), occurred_at: hours(15) });
  await g.post('ops', `${c1}/load-plans/BK-P1/confirm`, '', { occurred_at: hours(16) });
  await g.post('ops', `${x}/build-up/hand-over`, x, { evidence: proof('PVG-TERMINAL', 'ULD-RCV-P1', 17), occurred_at: hours(17) });
  await g.post('ops', `${loose}/close`, loose, { evidence: proof('PVG-TERMINAL', 'JJD-P1', 17), occurred_at: hours(17) });
  // FIN: the policy, the jobs with what the customers pay, C-P2's pool divided on the plan, then HP5 leaves
  await g.post('finance', '/v1/fin/legal-entities/LE/policy', '', { functional_currency: 'CNY', book_code: 'MAIN', occurred_at: hours(10) });
  for (const [id, customer, , , sell] of houses) {
    await g.post('finance', '/v1/fin/jobs', '', { job_id: `JOB-${id}`, shipment_id: id, occurred_at: hours(19) });
    await g.post('finance', `/v1/fin/jobs/JOB-${id}/charge-lines`, `/v1/fin/jobs/JOB-${id}`, { charge_code: 'AIR_FREIGHT', sell: { party_id: customer, amount: cny(sell) }, reason: 'the customer’s price', occurred_at: hours(19) });
  }
  const p2 = '/v1/fin/pools/P-2';
  await g.post('finance', '/v1/fin/pools', '', { pool_id: 'P-2', consolidation_id: 'C-P2', occurred_at: hours(19) });
  await g.post('finance', `${p2}/costs`, p2, { charge_code: 'AIR_FREIGHT', method: 'CHARGEABLE', cost: { party_id: 'airline-mu', amount: cny(400_000) }, reason: 'the airline’s charge', occurred_at: hours(19) });
  const preview = await g.post('finance', `${p2}/previews`, p2, { line_nos: [1], occurred_at: hours(20) });
  await g.post('mia:finance-manager', `${p2}/previews/${preview.version}/submit`, p2, { occurred_at: hours(20) });
  const member = ((await g.get('/v1/consolidations/C-P2')).body.members as Record<string, any>[]).find((m) => m.shipment_id === 'HP5')!;
  await g.post('ops', '/v1/consolidations/C-P2/houses/HP5/detach', '/v1/consolidations/C-P2', { expected_membership_revision: member.membership_revision, reason: 'CUSTOMER_REQUEST', occurred_at: hours(21) });
  console.log('walk: the ground laid through the API: C-P1 (HP1 and HP2 on PMC12345MU, HP3 loose) handed over; C-P2’s 4,000.00 CNY divided over HP4 and HP5, HP5 detached');
});

// --- the walk, through the UI ---

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
const submit = (page: Page, name = '提交') => dialog(page).getByRole('button', { name, exact: true }).click();
const fact = (page: Page, label: string) => page.locator('dt', { hasText: new RegExp(`^${label}$`) }).locator('xpath=following-sibling::dd[1]').first();
const table = (page: Page, name: string) => page.getByRole('table', { name, exact: true });
const row = (page: Page, name: string, text: string | RegExp) => table(page, name).getByRole('row').filter({ hasText: text });
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const said = (page: Page, text: string) => expect(page.getByRole('status').filter({ hasText: text }).first()).toBeVisible();

test('a pool opened from its consolidation; the master’s freight and the PMC’s handling recorded; previewed by one person, submitted by another', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto('/consolidations/C-P1?tab=money');
  await expect(f1.getByText('这个集拼还没有成本池。')).toBeVisible();
  await axe(f1, 'consolidation without a pool');
  await button(f1, '开成本池').click();
  await field(f1, '成本池').fill('P-1');
  await axe(f1, 'open pool');
  await submit(f1);
  await expect(f1).toHaveURL(/\/pools\/P-1/);
  await expect(f1.getByText('没有等处理的事项', { exact: false })).toBeVisible();
  for (const [code, scope, amount, reason] of [['AIR_FREIGHT', '', '8500', '航空公司的主单运费'], ['HANDLING', '1', '700', '航空公司的打板费']] as const) {
    await button(f1, '录入成本').click();
    await field(f1, '费用代码').selectOption(code);
    await field(f1, '范围').selectOption(scope);
    await field(f1, '付给谁').selectOption('airline-mu');
    await field(f1, '金额').fill(amount);
    if (scope) await expect(dialog(f1)).toContainText('只分给装在里面的货票');
    await submit(f1);
    await expect(dialog(f1).getByRole('alert')).toContainText('原因');
    await field(f1, '原因').fill(reason);
    if (scope) await axe(f1, 'record a pool’s cost');
    await submit(f1);
    await said(f1, '成本已录入。');
    await expect(row(f1, '成本行', code)).toBeVisible(); // the pool read again: the next command is on its new revision
  }
  await expect(row(f1, '成本行', 'AIR_FREIGHT')).toContainText('8,500.00 CNY');
  await expect(row(f1, '成本行', 'HANDLING')).toContainText('第 1 个集装器');
  await expect(row(f1, '等处理的事项', '第 1 行').first()).toContainText('还没分摊，或分摊以后成本变了');
  await axe(f1, 'pool');
  await button(f1, '预览分摊').click();
  await expect(dialog(f1).getByRole('checkbox', { checked: true })).toHaveCount(2);
  await axe(f1, 'preview an apportionment');
  await submit(f1, '预览分摊');
  await said(f1, '已算出第 1 次预览');
  await expect(f1).toHaveURL(/tab=shares&preview=1/);
  await expect(f1.getByText('预览以后数据没有变，可以提交。')).toBeVisible();
  await expect(row(f1, '各票货的利润变化', 'HP3')).toContainText('-1,500.00 CNY');
  await expect(row(f1, '各行', 'AIR_FREIGHT')).toHaveCount(0); // the lines by their number
  await expect(table(f1, '各行').getByRole('row').filter({ hasText: '是' })).toHaveCount(2); // both come out even
  await axe(f1, 'what a preview changes');
  const f2 = await as(browser, 'fin-2', 'finance');
  await f2.goto('/pools/P-1?tab=shares&preview=1');
  await button(f2, '提交分摊').click();
  await expect(dialog(f2)).toContainText('不能提交跟它有关的分摊');
  await axe(f2, 'submit an apportionment');
  await submit(f2, '提交分摊');
  await said(f2, '分摊已提交');
  const now = table(f2, '现在的分摊');
  for (const [text, amount] of [['HP1', '4,000.00 CNY'], ['HP2', '3,000.00 CNY'], ['HP3', '1,500.00 CNY'], ['HP1', '400.00 CNY'], ['HP2', '300.00 CNY']] as const) await expect(now.getByRole('row').filter({ hasText: text }).filter({ hasText: amount }).first()).toBeVisible();
  await expect(now.getByRole('row').filter({ hasText: 'HP3' }).filter({ hasText: '没装在这里' })).toContainText('0.00 CNY'); // the PMC's handling is not HP3's
  await expect(now).toContainText('400 kg');
  await axe(f2, 'the shares in force');
  console.log('walk: P-1 opened from C-P1; 8,500.00 for the whole and 700.00 for the PMC; previewed by fin-1, submitted by fin-2: 4,000.00 / 3,000.00 / 1,500.00 and 400.00 / 300.00');
});

/** Records an invoice of one line and opens its page. */
async function recorded(page: Page, number: string, code: string, amount: string) {
  await page.goto('/payables');
  await button(page, '登记发票').click();
  await field(page, '法人').selectOption('LE');
  await field(page, '债权人').selectOption('airline-mu');
  await field(page, '供应商发票号').fill(number);
  await field(page, '费用代码').selectOption(code);
  await field(page, '金额').fill(amount);
}
const accrual = (page: Page, text: string) => dialog(page).getByRole('checkbox', { name: new RegExp(text) });
let freight = ''; // the first invoice's address

test('the airline’s invoice recorded and matched with a variance; another person approves it; the freight divided again', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await recorded(f1, 'MU-2026-001', 'AIR_FREIGHT', '8,670');
  await expect(dialog(f1)).toContainText('8,670.00 CNY');
  await field(f1, '税票种类').selectOption('FOREIGN_INVOICE');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('税票种类和号码要一起写');
  await field(f1, '税票种类').selectOption('');
  await axe(f1, 'record an invoice');
  await submit(f1);
  await expect(f1.getByRole('heading', { name: 'MU-2026-001' })).toBeVisible();
  freight = f1.url();
  await expect(f1.getByText('还没有匹配到预提。')).toBeVisible();
  await button(f1, '匹配').click();
  await accrual(f1, 'P-1 第 1 行').check();
  await expect(dialog(f1)).toContainText('正好分完。');
  await field(f1, '匹配金额').fill('8000');
  await expect(dialog(f1)).toContainText('还没分完：');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('不等于这一行的金额');
  await field(f1, '匹配金额').fill('8670');
  await expect(field(f1, '这张发票以后')).toHaveValue('FINAL');
  await axe(f1, 'match an invoice');
  await submit(f1);
  await said(f1, '已匹配，差异超过界限：等另一个人批准。');
  await expect(row(f1, '匹配', 'P-1')).toContainText('170.00 CNY');
  await expect(f1.getByText('你（fin-1）是匹配人，不能批准自己的匹配。', { exact: false })).toBeVisible();
  await expect(button(f1, '批准差异')).toHaveCount(0);
  await expect(button(f1, '作废')).toHaveCount(0); // a matched invoice is disputed first
  await axe(f1, 'invoice awaiting approval');
  const f2 = await as(browser, 'fin-2', 'finance');
  await f2.goto('/payables?show=AWAITING');
  await expect(table(f2, '应付与核对').getByRole('row')).toHaveCount(2);
  await axe(f2, 'payables awaiting approval');
  await f2.getByRole('link', { name: 'MU-2026-001' }).click();
  await button(f2, '批准差异').click();
  await field(f2, '原因').fill('燃油涨价，已和航空公司核对');
  await axe(f2, 'approve a variance');
  await submit(f2);
  await said(f2, '差异已批准。');
  await expect(fact(f2, '差异批准')).toContainText('fin-2');
  // the freight now costs what was invoiced: divided again
  await f1.goto('/pools/P-1');
  await expect(row(f1, '成本行', 'AIR_FREIGHT')).toContainText('8,670.00 CNY');
  await expect(row(f1, '成本行', 'AIR_FREIGHT')).toContainText('和预提的差');
  await expect(table(f1, '等处理的事项')).toContainText('没按现在的成本分摊');
  await button(f1, '预览分摊').click();
  await submit(f1, '预览分摊');
  await said(f1, '已算出第 2 次预览');
  await expect(row(f1, '各票货的利润变化', 'HP1')).toContainText('-80.00 CNY');
  await f2.goto('/pools/P-1?tab=shares&preview=2');
  await button(f2, '提交分摊').click();
  await submit(f2, '提交分摊');
  await said(f2, '分摊已提交');
  await expect(table(f2, '现在的分摊').getByRole('row').filter({ hasText: 'HP1' }).first()).toContainText('4,080.00 CNY');
  console.log('walk: MU-2026-001 8,670.00 matched to 8,500.00 for good, 170.00 over: not its matcher but fin-2 approves; divided again 4,080.00 / 3,060.00 / 1,530.00');
});

test('an invoice in dispute: an exception case the system handles, without a cancel button, closed when the dispute ends', async ({ browser }) => {
  test.setTimeout(150_000);
  const f1 = await as(browser, 'fin-1', 'finance');
  await recorded(f1, 'MU-2026-002', 'HANDLING', '700');
  await submit(f1);
  await expect(f1.getByRole('heading', { name: 'MU-2026-002' })).toBeVisible();
  const invoice = f1.url();
  await button(f1, '匹配').click();
  await accrual(f1, 'P-1 第 2 行').check();
  await submit(f1);
  await said(f1, '已匹配。'); // no variance, nothing to approve
  await button(f1, '提出争议').click();
  await field(f1, '原因').fill('打板费按两块板收了');
  await axe(f1, 'dispute an invoice');
  await submit(f1);
  await said(f1, '已提出争议。');
  await expect(f1.getByText('争议中：打板费按两块板收了', { exact: false })).toBeVisible();
  await axe(f1, 'invoice in dispute');
  await f1.goto('/pools/P-1');
  await expect(table(f1, '等处理的事项')).toContainText('结束发票的争议，或批准它的差异。');
  await button(f1, '关闭成本池').click();
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toBeVisible(); // FIN's reason, in Chinese
  await expect(dialog(f1).getByRole('alert')).toContainText(/[一-鿿]{4}/);
  // the case, by the worker
  const cases = row(f1, '异常台', '费用争议');
  await expect(async () => {
    await f1.goto('/exceptions?role=finance');
    await expect(cases).toHaveCount(1, { timeout: 4_000 });
  }).toPass({ timeout: 90_000 });
  await axe(f1, 'exceptions with a cost dispute');
  await cases.getByRole('link').first().click();
  await expect(f1).toHaveURL(/\/exception-cases\/EC-/);
  const kase = f1.url();
  await expect(button(f1, '接手')).toBeVisible();
  await expect(button(f1, '取消')).toHaveCount(0);
  await expect(f1.getByText('取消开错的案')).toHaveCount(0);
  await axe(f1, 'cost dispute case');
  await f1.goto(invoice);
  await button(f1, '结束争议').click();
  await field(f1, '原因').fill('航空公司确认只有一块板');
  await submit(f1);
  await said(f1, '争议已结束。');
  await expect(row(f1, '争议', '打板费按两块板收了')).toContainText('航空公司确认只有一块板');
  await expect(async () => {
    await f1.goto(kase);
    await expect(f1.getByText('已解决').first()).toBeVisible({ timeout: 4_000 });
  }).toPass({ timeout: 60_000 });
  console.log('walk: MU-2026-002 disputed: the pool may not close, one exception case 费用争议 for finance without a cancel button; the dispute resolved, the case closed by itself');
});

test('an invoice recorded by mistake is cancelled; the pool closed, its consolidation’s profit whole, and reopened with a reason', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await recorded(f1, 'MU-2026-003', 'DOC_FEE', '55');
  await submit(f1);
  await expect(f1.getByRole('heading', { name: 'MU-2026-003' })).toBeVisible();
  await button(f1, '作废').click();
  await field(f1, '原因').fill('录错了供应商');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('为什么作废');
  await field(f1, '为什么作废').selectOption('CARRIER_CORRECTION');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('更正单据');
  await field(f1, '为什么作废').selectOption('DATA_CORRECTION');
  await axe(f1, 'cancel an invoice');
  await submit(f1);
  await said(f1, '发票已作废');
  await expect(fact(f1, '作废')).toContainText('录错了供应商');
  await expect(button(f1, '匹配')).toHaveCount(0);
  await f1.goto('/payables?entity=LE&creditor=airline-mu');
  await expect(table(f1, '应付与核对').getByRole('row')).toHaveCount(4);
  await expect(table(f1, '未结的预提：airline-mu')).toContainText('P-2'); // C-P2's freight, not invoiced yet
  await expect(f1.getByText('未付合计', { exact: false })).toContainText('9,370.00 CNY');
  await axe(f1, 'payables of a creditor');
  await f1.goto('/pools/P-1');
  await expect(f1.getByText('没有等处理的事项：可以关闭。')).toBeVisible();
  await button(f1, '关闭成本池').click();
  await axe(f1, 'close a pool');
  await submit(f1);
  await said(f1, '成本池已关闭。');
  await expect(button(f1, '录入成本')).toHaveCount(0);
  await f1.goto('/consolidations/C-P1?tab=money');
  await expect(fact(f1, '总成本')).toHaveText('9,370.00 CNY');
  await expect(fact(f1, '已分给各票货')).toHaveText('9,370.00 CNY');
  await expect(f1.getByText('各部分加起来等于总成本。')).toBeVisible();
  await expect(row(f1, '各票货的利润', 'HP3')).toContainText('-530.00 CNY');
  await axe(f1, 'consolidation profit');
  await f1.getByRole('link', { name: 'P-1' }).click();
  await button(f1, '重开').click();
  await field(f1, '原因').fill('航空公司补了一张发票');
  await axe(f1, 'reopen a pool');
  await submit(f1);
  await said(f1, '成本池已重开。');
  await f1.getByRole('tab', { name: '记录' }).click();
  await expect(row(f1, '关闭和重开', '航空公司补了一张发票')).toHaveCount(1);
  await axe(f1, 'pool history');
  console.log('walk: MU-2026-003 cancelled as our own mistake; P-1 closed, 9,370.00 all on the houses, HP3 530.00 in the red; reopened with a reason');
});

test('a house that left its consolidation: who bears its part, a loss and an exception cost', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto('/pools?unapportioned=');
  await expect(table(f1, '成本池与分摊').getByRole('row')).toHaveCount(3);
  await axe(f1, 'pools');
  await f1.getByRole('link', { name: 'P-2', exact: true }).click();
  await expect(table(f1, '等处理的事项')).toContainText('写明这票货离开前的份额由谁承担');
  await expect(row(f1, '等处理的事项', 'HP5').first()).toContainText('2,000.00 CNY');
  await button(f1, '预览分摊').click();
  await expect(dialog(f1)).toContainText('HP5，第 1 行');
  await submit(f1, '预览分摊');
  await expect(dialog(f1).getByRole('alert')).toContainText('不承担就写 0');
  await field(f1, '损失').fill('500');
  await field(f1, '例外成本').fill('3500.01');
  await field(f1, '责任方').selectOption('OWN_OPERATIONS');
  await field(f1, '凭证').fill('EML-2026-018');
  await submit(f1, '预览分摊');
  await expect(dialog(f1).getByRole('alert')).toContainText('超过了这一行的成本');
  await field(f1, '例外成本').fill('1500');
  await field(f1, '原因').fill('客户临时取消，舱位来不及退');
  await axe(f1, 'who bears the part of a house that left');
  await submit(f1, '预览分摊');
  await said(f1, '已算出第 2 次预览');
  await expect(row(f1, '例外成本按责任方', '1,500.00 CNY')).toHaveCount(1);
  await expect(row(f1, '为什么变', 'HP5')).toContainText('EML-2026-018');
  await axe(f1, 'what stating a part changes');
  const f2 = await as(browser, 'fin-2', 'finance');
  await f2.goto('/pools/P-2?tab=shares&preview=2');
  await button(f2, '提交分摊').click();
  await submit(f2, '提交分摊');
  await said(f2, '分摊已提交');
  await f2.getByRole('tab', { name: '集拼利润' }).click();
  await expect(fact(f2, '已分给各票货')).toHaveText('2,000.00 CNY');
  await expect(fact(f2, '离开货物的损失')).toHaveText('500.00 CNY');
  await expect(fact(f2, '例外成本')).toContainText('1,500.00 CNY');
  await expect(f2.getByText('各部分加起来等于总成本。')).toBeVisible();
  await axe(f2, 'pool profit');
  console.log('walk: HP5’s 2,000.00 of C-P2: 500.00 its own loss, 1,500.00 an exception cost of our operations with its voucher; HP4 bears 2,000.00; the whole 4,000.00');
});

test('the losing job reviewed: asked for by one person, answered by another', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto('/profit?entity=LE&loss=1');
  const jobs = table(f1, '作业单利润');
  await expect(jobs.getByRole('row').filter({ hasText: 'JOB-HP3' })).toContainText('-530.00 CNY');
  await expect(jobs.getByRole('row').filter({ hasText: 'JOB-HP1' })).toHaveCount(0);
  await axe(f1, 'losing jobs');
  await jobs.getByRole('row').filter({ hasText: 'JOB-HP3' }).getByRole('button', { name: '请财务复核成本' }).click();
  await field(f1, '原因').fill('散货的计费重好像按整板算了');
  await axe(f1, 'ask for a cost review');
  await submit(f1);
  await expect(row(f1, '成本复核', 'JOB-HP3')).toContainText('由另一个人写结论');
  await expect(button(f1, '写结论')).toHaveCount(0);
  const f2 = await as(browser, 'fin-2', 'finance');
  await f2.goto('/profit?entity=LE');
  await expect(table(f2, '作业单利润').getByRole('row')).toHaveCount(6);
  await row(f2, '成本复核', 'JOB-HP3').getByRole('button', { name: '写结论' }).click();
  await field(f2, '结论').selectOption({ index: 1 });
  await field(f2, '说明').fill('按计费重 150 kg 分的，没有算错');
  await axe(f2, 'answer a cost review');
  await submit(f2);
  await expect(row(f2, '成本复核', 'JOB-HP3')).toHaveCount(0); // no longer open
  await f2.getByLabel('看哪些复核').selectOption('RESOLVED');
  await expect(row(f2, '成本复核', 'JOB-HP3')).toContainText('没有算错');
  await axe(f2, 'profit');
  console.log('walk: JOB-HP3, 530.00 in the red, reviewed: asked for by fin-1, who may not answer it, answered by fin-2');
});

test('what changes while a dialog is open: FIN’s refusal, read again in place, the form kept', async ({ browser, request }) => {
  test.setTimeout(120_000);
  const again = async (page: Page, why: string) => {
    await expect(dialog(page).getByRole('alert')).toContainText(why);
    await dialog(page).getByRole('button', { name: '重新读取', exact: true }).click();
    await expect(dialog(page)).toContainText('已重新读取最新的内容');
  };
  const f1 = await as(browser, 'fin-1', 'finance');
  const f2 = await as(browser, 'fin-2', 'finance');
  // by hand: the PMC's line lists the houses on the PMC, not the loose HP3
  await f1.goto('/pools/P-1');
  await button(f1, '预览分摊').click();
  await dialog(f1).getByRole('checkbox', { name: /第 1 行/ }).uncheck();
  await field(f1, '分摊方法').selectOption('MANUAL');
  const hand = dialog(f1).getByRole('group', { name: '手工金额' });
  await expect(hand.getByRole('textbox')).toHaveCount(2);
  await hand.getByLabel('HP1').fill('500');
  await hand.getByLabel('HP2').fill('200');
  await field(f1, '原因').fill('两位客户谈好的打板费');
  await axe(f1, 'a line divided by hand');
  await submit(f1, '预览分摊');
  await said(f1, '已算出第 3 次预览');
  // C-P2's last house leaves while one person is about to submit a preview and another is making the next
  await f1.goto('/pools/P-2');
  await button(f1, '预览分摊').click();
  await submit(f1, '预览分摊');
  await said(f1, '已算出第 3 次预览');
  await f2.goto('/pools/P-2?tab=shares&preview=3');
  await button(f2, '提交分摊').click();
  await button(f1, '预览分摊').click();
  await expect(dialog(f1).getByRole('group', { name: 'HP5，第 1 行' })).toContainText('现在的归属');
  const g = new Ground(request, tenant, 'meanwhile');
  const member = ((await g.get('/v1/consolidations/C-P2')).body.members as Record<string, any>[]).find((m) => m.shipment_id === 'HP4')!;
  await g.post('ops', '/v1/consolidations/C-P2/houses/HP4/detach', '/v1/consolidations/C-P2', { expected_membership_revision: member.membership_revision, reason: 'CUSTOMER_REQUEST', occurred_at: hours(22) });
  await submit(f2, '提交分摊');
  await again(f2, '预览之后数据变了');
  await expect(dialog(f2)).toContainText('预览以后数据变了，不能提交：重新预览。');
  await axe(f2, 'a preview gone stale');
  await submit(f2, '取消');
  await expect(f2.getByText('预览以后数据变了，不能提交：重新预览。')).toBeVisible();
  await expect(button(f2, '提交分摊')).toHaveCount(0);
  await submit(f1, '预览分摊');
  await again(f1, '还没写明由谁承担');
  await expect(dialog(f1).getByRole('group', { name: 'HP4，第 1 行' })).toContainText('2,000.00 CNY');
  await field(f1, '损失').fill('2000');
  await field(f1, '例外成本').fill('0');
  await submit(f1, '预览分摊');
  await expect(dialog(f1).getByRole('alert')).toContainText('凭证'); // every statement has one, by FIN's default
  await field(f1, '凭证').fill('EML-2026-021');
  await axe(f1, 'a house that left while its preview was made');
  await submit(f1, '预览分摊');
  await said(f1, '已算出第 4 次预览');
  // two invoices for one accrual: the second to come finds it closed
  for (const [page, number] of [[f1, 'MU-2026-004'], [f2, 'MU-2026-005']] as const) {
    await recorded(page, number, 'AIR_FREIGHT', '4000');
    await submit(page);
    await expect(page.getByRole('heading', { name: number })).toBeVisible();
    await button(page, '匹配').click();
    await accrual(page, 'P-2 第 1 行').check();
  }
  await submit(f2);
  await said(f2, '已匹配。');
  await submit(f1);
  await again(f1, '这笔预提已经最终匹配或释放');
  await expect(accrual(f1, 'P-2 第 1 行')).toHaveCount(0);
  await submit(f1, '取消');
  // the one matched is cancelled in its dispute: cancelled, and no longer in dispute
  await button(f2, '提出争议').click();
  await field(f2, '原因').fill('这张和上一张重复');
  await submit(f2);
  await said(f2, '已提出争议。');
  await button(f2, '作废').click();
  await field(f2, '为什么作废').selectOption('DATA_CORRECTION');
  await field(f2, '原因').fill('重复登记了');
  await submit(f2);
  await said(f2, '发票已作废');
  await expect(row(f2, '争议', '这张和上一张重复')).toContainText('发票作废，争议随之结束');
  await expect(f2.getByText('争议中：', { exact: false })).toHaveCount(0);
  await axe(f2, 'an invoice cancelled in its dispute');
  console.log('walk: read again in place after FIN_PREVIEW_STALE, FIN_ATTRIBUTION_MISSING (HP4 left, 2,000.00 its own loss) and FIN_ACCRUAL_CLOSED; the PMC’s 700.00 by hand over HP1 and HP2 alone; a matched invoice cancelled in its dispute');
});

test('the operator sees no cost and no profit: not in the menu, on no page, in no request', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  const asked: string[] = [];
  o1.on('request', (r) => asked.push(new URL(r.url()).pathname));
  await button(o1, '财务').click();
  await expect(o1.getByText('应收', { exact: true })).toBeVisible();
  for (const name of ['成本池与分摊', '应付与核对', '利润']) await expect(o1.getByText(name, { exact: true })).toHaveCount(0);
  for (const path of ['/payables', '/pools', '/pools/P-1', '/profit', new URL(freight).pathname]) {
    await o1.goto(path);
    await expect(o1.getByText('没有权限：成本和利润要有“看利润”的权限才能看。')).toBeVisible();
    await expect(o1.locator('body')).not.toContainText('CNY');
  }
  await axe(o1, 'finance page without the right');
  await o1.goto('/consolidations/C-P1?tab=money');
  await expect(fact(o1, '成本池')).toHaveText('P-1');
  await expect(o1.getByText('没有权限：成本和利润要有“看利润”的权限才能看。')).toBeVisible();
  await expect(button(o1, '开成本池')).toHaveCount(0);
  await axe(o1, 'consolidation money without the right');
  expect(asked.filter((u) => /\/v1\/fin\/(pools|pool-summaries|creditor|cost-review|consolidations|legal-entities\/[^/]+\/(job-profits|creditors))/.test(u)), 'the operator’s pages ask for no cost').toEqual([]);
  console.log('walk: the operator finds no payables, pools or profit in the menu; each page says why; the consolidation names its pool without amounts; no request for a cost was made');
});
