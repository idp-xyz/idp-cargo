import { expect, test, type Browser, type Page } from '@playwright/test';
import { Ground, axe, cny, day, dialog, field, finSettings, flown, forwarder, hawb, hours, house, signedIn } from './ground';

// V2.193 (验收标准_阶段11_界面.md 二十四): the credit, the receipts and the payments, in a tenant of its own (TENANT_SETTLEMENT)
// the worker serves, for its automatic credit hold. The ground through the API: HS1 flown with its HAWB, its job billed to
// party-a on three notes (one in USD), the later one due first; HS2's job sold to party-b, who has no credit account; the
// airline's three invoices, one matched, one with a variance to approve, one not matched. Then through the UI: party-b's
// first terms, the worker's hold in Chinese, released by a person and not placed again; a receipt with the bank's charges
// allocated from the earliest due, one allocation taken back; what another person allocated while a dialog was open; a
// receipt recorded by mistake cancelled and its evidence free again; a payment that offers only what may be paid; the
// operator who sees no payments; axe on every page.

const tenant = process.env.TENANT_SETTLEMENT ?? '';
test.skip(!tenant, 'TENANT_SETTLEMENT names a tenant of its own, made here, that the worker serves');
test.describe.configure({ mode: 'serial' });

const le = '/v1/fin/legal-entities/LE';

test('the ground: HS1 billed to party-a on three notes, HS2 sold to party-b, three invoices of the airline', async ({ request }) => {
  test.setTimeout(150_000);
  const g = new Ground(request, tenant);
  await forwarder(g);
  await house(g, 'HS1', 'party-a', 6, 300, 42, 880_000);
  await house(g, 'HS2', 'party-b', 4, 200, 66, 420_000);
  const hs1 = { house: 'HS1', consol: 'C-S1', booking: 'BK-S1', movement: 'AM-S1', execution: 'X-S1', flight: 'MU587', mawb: '781-12345675', bill: 'SHA0000501', packs: 6, weight: 300, cubicCm: 1_800_000 };
  await flown(g, hs1);
  await finSettings(g);
  const terms = (days: number, rev: string) => g.post('finance', `${le}/debtors/party-a/credit-terms`, rev, { limit: cny(10_000_000), payment_days: days, payment_basis: 'INVOICE_DATE', occurred_at: hours(24) });
  await terms(60, '"0"');
  await g.post('admin', '/v1/parties/party-a/identifiers', '/v1/parties/party-a', { type: 'CN_USCC', country: 'CN', value: '91310115MA1K4B7C8E', evidence_ref: 'national enterprise credit system' });
  await hawb(g, hs1);
  await g.post('finance', '/v1/fin/billing-profiles/party-a', '', { expected_version: 0, buyer_kind: 'CN_ENTERPRISE', registered_address: '上海市浦东新区世纪大道100号', bank_name: '中国银行上海分行', bank_account: '4567 8901 2345', evidence_ref: 'billing details confirmed by the customer', occurred_at: hours(25) });
  // the jobs: what is sold, and what the airline will ask
  const cost = (amount: number) => ({ party_id: 'airline-mu', amount: cny(amount) });
  for (const [id, lines] of [
    ['HS1', [['AIR_FREIGHT', cny(880_000), 600_000], ['FUEL_SURCHARGE', cny(20_000), 15_000], ['DOC_FEE', { currency: 'USD', minor: 5_000 }, 0]]],
    ['HS2', [['AIR_FREIGHT', cny(420_000), 200_000]]],
  ] as const) {
    const job = `/v1/fin/jobs/JOB-${id}`;
    await g.post('finance', '/v1/fin/jobs', '', { job_id: `JOB-${id}`, shipment_id: id, occurred_at: hours(25) });
    for (const [charge_code, amount, paid] of lines)
      await g.post('finance', `${job}/charge-lines`, job, { charge_code, sell: { party_id: id === 'HS1' ? 'party-a' : 'party-b', amount }, ...(paid ? { cost: cost(paid) } : {}), reason: 'the customer’s price', occurred_at: hours(25) });
  }
  // the first note is due in 60 days, the second, issued after, in 30: the earliest due is not the first issued
  const job = '/v1/fin/jobs/JOB-HS1';
  const bill = (id: string, line: number, currency: string) => g.post('finance', `${job}/debit-notes`, job, { invoice_id: id, debtor_party_id: 'party-a', currency, line_nos: [line], invoice_date: day(0), occurred_at: hours(26) });
  await bill('N-1', 1, 'CNY');
  await terms(30, `${le}/debtors/party-a/credit`);
  await bill('N-2', 2, 'CNY');
  await bill('N-3', 3, 'USD');
  // the airline's invoices
  for (const [id, amount, target, reason] of [['CI-1', 600_000, ['JOB-HS1', 1], ''], ['CI-2', 250_000, ['JOB-HS2', 1], 'the airline charged a higher rate'], ['CI-3', 15_000, null, '']] as const) {
    const inv = `/v1/fin/creditor-invoices/${id}`;
    await g.post('finance', '/v1/fin/creditor-invoices', '', { invoice_id: id, legal_entity_id: 'LE', creditor_party_id: 'airline-mu', supplier_invoice_no: `MU-S${id.slice(-1)}`, invoice_date: day(-1), currency: 'CNY', lines: [{ charge_code: 'AIR_FREIGHT', amount }], occurred_at: hours(26) });
    if (target) await g.post('finance', `${inv}/match`, inv, { matches: [{ line_no: 1, target: { kind: 'JOB_COST', id: target[0], line_no: target[1] }, amount, final: true, ...(reason ? { reason } : {}) }], occurred_at: hours(27) });
  }
  console.log('walk: the ground laid through the API: DN000001 8,800.00 CNY due in 60 days, DN000002 200.00 CNY in 30, DN000003 50.00 USD; party-b sold 4,200.00 CNY without a credit account; MU-S1 matched, MU-S2 awaits its approval, MU-S3 not matched');
});

// --- the walk, through the UI ---

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
const submit = (page: Page, name = '提交') => dialog(page).getByRole('button', { name, exact: true }).click();
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const table = (page: Page, name: string) => page.getByRole('table', { name, exact: true });
const row = (page: Page, name: string, text: string | RegExp) => table(page, name).getByRole('row').filter({ hasText: text });
const fact = (page: Page, label: string) => page.locator('dt', { hasText: new RegExp(`^${label}$`) }).locator('xpath=following-sibling::dd[1]').first();
const said = (page: Page, text: string) => expect(page.getByRole('status').filter({ hasText: text }).first()).toBeVisible();
const alert = (page: Page) => dialog(page).getByRole('alert');
/** The finance group of the menu, open (its button comes before the to-dos' role of the same name), and an item of it. */
const financeMenu = (page: Page) => page.getByRole('button', { name: '财务', exact: true }).first().click();
const fromMenu = async (page: Page, name: string) => { await financeMenu(page); await page.getByText(name, { exact: true }).first().click(); };
const closed = (page: Page) => expect(dialog(page)).toHaveCount(0);

test('party-b without a credit account: what it uses, its first terms, the worker’s hold in Chinese, released once', async ({ browser }) => {
  test.setTimeout(180_000);
  const f1 = await as(browser, 'mia', 'finance-manager');
  await fromMenu(f1, '信用');
  await expect(row(f1, '信用', 'party-b')).toContainText('没有信用账户');
  await expect(row(f1, '信用', 'party-b')).toContainText('4,200.00 CNY');
  await expect(row(f1, '信用', 'party-a')).toContainText('100,000.00 CNY');
  await axe(f1, 'credit');
  await row(f1, '信用', 'party-b').getByRole('link').click();
  await expect(f1).toHaveURL(/\/credit\/party-b\?entity=LE$/);
  await said(f1, '还没有信用账户');
  await expect(fact(f1, '占用')).toContainText('4,200.00 CNY');
  await expect(button(f1, '冻结')).toHaveCount(0);
  await axe(f1, 'credit without an account');
  await button(f1, '设额度和账期').click();
  await field(f1, '额度（CNY）').fill('1,000');
  await field(f1, '账期天数').fill('366');
  await submit(f1);
  await expect(alert(f1)).toContainText('0 到 365');
  await field(f1, '账期天数').fill('30');
  await axe(f1, 'credit terms');
  await submit(f1);
  await said(f1, '额度和账期已设好。');
  await expect(f1.getByText('超额', { exact: true }).first()).toBeVisible();
  // the worker holds it at its next check
  await expect(async () => {
    await f1.reload();
    await expect(f1.getByText('后台自动冻结：占用 4,200.00 CNY 超过额度 1,000.00 CNY', { exact: false }).first()).toBeVisible({ timeout: 4_000 });
  }).toPass({ timeout: 100_000 });
  await expect(f1.getByText('by the worker', { exact: false })).toHaveCount(0);
  await axe(f1, 'credit held');
  await button(f1, '解冻').click();
  await expect(dialog(f1)).toContainText('直到下一次设额度');
  await field(f1, '原因').fill('客户答应本周付款');
  await axe(f1, 'release');
  await submit(f1, '解冻');
  await said(f1, '已解冻。');
  await expect(row(f1, '冻结记录', '客户答应本周付款')).toContainText('mia');
  await f1.waitForTimeout(35_000); // one more check of the worker
  await f1.reload();
  await expect(table(f1, '冻结记录').getByRole('row')).toHaveCount(2); // the header, the one hold
  await expect(button(f1, '解冻')).toHaveCount(0);
  await button(f1, '改额度和账期').click();
  await expect(field(f1, '额度（CNY）')).toHaveValue('1000.00');
  await expect(dialog(f1)).toContainText('后台会再冻结它');
  await field(f1, '额度（CNY）').fill('50000');
  await submit(f1);
  await said(f1, '额度和账期已设好。');
  await expect(table(f1, '历次的额度和账期').getByRole('row')).toHaveCount(3);
  console.log('walk: party-b had no credit account and used 4,200.00 CNY; 1,000.00 set, the worker held it, its reason in Chinese; released, not held again by the next check; 50,000.00 set');
});

let receipt = '';
test('a receipt with the bank’s charges, allocated from the earliest due; one allocation taken back', async ({ browser }) => {
  test.setTimeout(90_000);
  const f1 = await as(browser, 'fin-1', 'finance');
  await fromMenu(f1, '收款');
  await expect(f1.getByRole('heading', { name: '收款', exact: true })).toBeVisible();
  await button(f1, '登记收款').click();
  await field(f1, '法人').selectOption('LE');
  await field(f1, '债务人').selectOption('party-a');
  await expect(field(f1, '债务人').locator('option')).not.toContainText(['airline-mu']); // a debtor is a customer or an agent
  await field(f1, '到账金额').fill('4,990');
  await field(f1, '银行扣费').fill('10');
  await field(f1, '收款日').fill(day(1));
  await field(f1, '凭证编号').fill('BK-20261225-01');
  await submit(f1);
  await expect(alert(f1)).toContainText('收款日不能晚于今天');
  await field(f1, '收款日').fill(day(0));
  await axe(f1, 'record receipt');
  await submit(f1);
  await expect(f1).toHaveURL(/\/receipts\/RC-/);
  receipt = f1.url();
  await expect(fact(f1, '算作已付')).toHaveText('5,000.00 CNY');
  await expect(fact(f1, '没核销')).toHaveText('5,000.00 CNY');
  await button(f1, '核销到账单').click();
  // the one issued later is due first: it is filled first, in full
  await expect(field(f1, '核销到 DN000002 的金额')).toHaveValue('200.00');
  await expect(field(f1, '核销到 DN000001 的金额')).toHaveValue('4800.00');
  await expect(dialog(f1).getByRole('group').first()).toContainText('DN000002');
  await expect(dialog(f1)).toContainText('还有别的币种的未结账单');
  await field(f1, '核销到 DN000001 的金额').fill('4900');
  await expect(dialog(f1)).toContainText('超过没核销的：100.00 CNY');
  await submit(f1);
  await expect(alert(f1)).toContainText('合计超过没核销的 5,000.00 CNY');
  await field(f1, '核销到 DN000001 的金额').fill('4000');
  await expect(dialog(f1)).toContainText('还留在账上：800.00 CNY');
  await axe(f1, 'allocate receipt');
  await submit(f1);
  await said(f1, '已核销。');
  await expect(fact(f1, '没核销')).toHaveText('800.00 CNY');
  await expect(row(f1, '核销记录', 'DN000002')).toContainText('200.00 CNY');
  await expect(f1.getByText('先逐笔撤回', { exact: false })).toBeVisible();
  await expect(button(f1, '作废')).toHaveCount(0);
  await axe(f1, 'receipt');
  await row(f1, '核销记录', 'DN000002').getByRole('button', { name: /撤回/ }).click();
  await submit(f1);
  await expect(alert(f1)).toContainText('原因');
  await field(f1, '原因').fill('客户说这笔不含燃油费');
  await axe(f1, 'reverse allocation');
  await submit(f1);
  await said(f1, '核销已撤回');
  await expect(fact(f1, '没核销')).toHaveText('1,000.00 CNY');
  await expect(row(f1, '核销记录', 'DN000002')).toContainText('客户说这笔不含燃油费');
  // the note says what it was paid with, and leads back
  await row(f1, '核销记录', 'DN000001').getByRole('link').click();
  await expect(f1.getByRole('heading', { name: 'DN000001' })).toBeVisible();
  await expect(fact(f1, '未结')).toHaveText('4,800.00 CNY');
  await f1.getByRole('link', { name: /^RC-/ }).first().click();
  await expect(f1).toHaveURL(receipt);
  console.log('walk: 4,990.00 CNY received, 10.00 taken by the bank, 5,000.00 credited; the note due first filled first; 200.00 taken back; DN000001 open 4,800.00');
});

test('what another person allocated while the dialog was open; a receipt recorded by mistake cancelled', async ({ browser, request }) => {
  test.setTimeout(90_000);
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto(receipt);
  await button(f1, '核销到账单').click();
  await field(f1, '核销到 DN000002 的金额').fill('200');
  await field(f1, '核销到 DN000001 的金额').fill('');
  // another person pays DN000002 from another receipt meanwhile
  const g = new Ground(request, tenant, 'other');
  await g.post('finance', '/v1/fin/receipts', '', { receipt_id: 'RC-OTHER', legal_entity_id: 'LE', debtor_party_id: 'party-a', amount: cny(20_000), received_on: day(0), evidence_source: 'BANK', evidence_ref: 'BK-20261225-02', occurred_at: new Date().toISOString() });
  await g.post('finance', '/v1/fin/receipts/RC-OTHER/allocations', '/v1/fin/receipts/RC-OTHER', { allocations: [{ invoice_id: 'N-2', amount: cny(20_000) }], date: day(0), occurred_at: new Date().toISOString() });
  await submit(f1);
  await expect(alert(f1)).toContainText('超过账单未结的部分');
  await axe(f1, 'allocation refused');
  await dialog(f1).getByRole('button', { name: '重新读取' }).click();
  await expect(field(f1, '核销到 DN000002 的金额')).toHaveCount(0);
  await field(f1, '核销到 DN000001 的金额').fill('1000');
  await submit(f1);
  await said(f1, '已核销。');
  await expect(fact(f1, '没核销')).toHaveText('0.00 CNY');
  // the same bank line twice is refused; the one recorded by mistake is cancelled, and its line is free again
  await f1.goto('/receipts');
  const record = async (ref: string, amount: string) => {
    await button(f1, '登记收款').click();
    await field(f1, '法人').selectOption('LE');
    await field(f1, '债务人').selectOption('party-a');
    await field(f1, '到账金额').fill(amount);
    await field(f1, '凭证编号').fill(ref);
    await submit(f1);
  };
  await record('BK-20261225-01', '88');
  await expect(alert(f1)).toContainText('这个凭证编号已经记过一笔收款或付款');
  await field(f1, '凭证编号').fill('BK-20261225-03');
  await submit(f1);
  await expect(f1).toHaveURL(/\/receipts\/RC-/);
  await button(f1, '作废').click();
  await submit(f1);
  await expect(alert(f1)).toContainText('为什么作废');
  await field(f1, '为什么作废').selectOption('ENTERED_IN_ERROR');
  await axe(f1, 'cancel receipt');
  await submit(f1);
  await said(f1, '收款已作废。');
  await expect(fact(f1, '作废')).toContainText('录错了');
  await expect(button(f1, '核销到账单')).toHaveCount(0);
  await f1.goto('/receipts');
  await record('BK-20261225-03', '100');
  await expect(f1).toHaveURL(/\/receipts\/RC-/);
  // from a note: its debtor, legal entity and currency are filled in
  await f1.goto('/debtor-invoices/N-3');
  await button(f1, '登记收款').click();
  await expect(field(f1, '法人')).toHaveValue('LE');
  await expect(field(f1, '债务人')).toHaveValue('party-a');
  await expect(field(f1, '币种')).toHaveValue('USD');
  await field(f1, '到账金额').fill('50');
  await field(f1, '凭证编号').fill('BK-20261225-04');
  await submit(f1);
  await expect(f1).toHaveURL(/\/receipts\/RC-/);
  await button(f1, '核销到账单').click();
  await expect(field(f1, '核销到 DN000003 的金额')).toHaveValue('50.00');
  await expect(dialog(f1)).toContainText('还有别的币种的未结账单，不能用这笔 USD 核销');
  await submit(f1);
  await said(f1, '已核销。');
  // the list by what is left on account, and the debtor's statement
  await f1.goto('/receipts');
  await f1.getByLabel('看哪些').selectOption('ON_ACCOUNT');
  await expect(table(f1, '收款').getByRole('row')).toHaveCount(2);
  await expect(row(f1, '收款', 'BK-20261225-03')).toContainText('100.00 CNY');
  await f1.getByLabel('看哪些').selectOption('CANCELLED');
  await expect(row(f1, '收款', '88.00 CNY')).toContainText('已作废');
  await axe(f1, 'receipts');
  await f1.goto('/receivables/party-a?entity=LE');
  await button(f1, '看信用').click();
  await expect(f1.getByRole('heading', { name: '信用：party-a' })).toBeVisible();
  await expect(fact(f1, '已开未结')).toContainText('CNY');
  await expect(fact(f1, '在账没核销')).toContainText('100.00 CNY');
  await axe(f1, 'credit of party-a');
  console.log('walk: DN000002 paid by another person while the dialog was open, refused in Chinese and read again; one bank line recorded once; a receipt cancelled and its line recorded again');
});

test('a payment offers only what may be paid; held by hand and released; the operator who sees no payments', async ({ browser }) => {
  test.setTimeout(90_000);
  const f1 = await as(browser, 'fin-1', 'finance');
  await fromMenu(f1, '付款');
  await button(f1, '登记付款').click();
  await field(f1, '法人').selectOption('LE');
  await field(f1, '债权人').selectOption('airline-mu');
  await field(f1, '付款金额').fill('6,500');
  await field(f1, '凭证来源').selectOption('ERP');
  await field(f1, '凭证编号').fill('AP-2026-0091');
  await axe(f1, 'record payment');
  await submit(f1);
  await expect(f1).toHaveURL(/\/payments\/PY-/);
  await button(f1, '核销到发票').click();
  await expect(field(f1, '核销到 MU-S1 的金额')).toHaveValue('6000.00');
  for (const [no, why] of [['MU-S2', '差异还在等批准，不能付'], ['MU-S3', '还没匹配到预提，不能付']] as const) {
    await expect(dialog(f1).getByRole('listitem').filter({ hasText: no })).toContainText(why);
    await expect(field(f1, `核销到 ${no} 的金额`)).toHaveCount(0);
  }
  await expect(dialog(f1)).toContainText('还留在账上：500.00 CNY');
  await axe(f1, 'allocate payment');
  await submit(f1);
  await said(f1, '已核销。');
  await expect(fact(f1, '没核销')).toHaveText('500.00 CNY');
  await axe(f1, 'payment');
  await row(f1, '核销记录', 'MU-S1').getByRole('link').click();
  await expect(f1).toHaveURL(/\/creditor-invoices\/CI-1$/);
  await f1.getByRole('link', { name: /^PY-/ }).first().click();
  await expect(f1).toHaveURL(/\/payments\/PY-/);
  await f1.goto('/payments');
  await expect(row(f1, '付款', 'AP-2026-0091')).toContainText('ERP 凭证');
  await axe(f1, 'payments');
  // a hold by hand, and its release
  await f1.goto('/credit/party-a?entity=LE');
  await button(f1, '冻结').click();
  await field(f1, '原因').fill('客户要求核对账目');
  await axe(f1, 'hold');
  await submit(f1, '冻结');
  await said(f1, '已冻结。');
  await expect(f1.getByRole('status').filter({ hasText: '已冻结（人工冻结）：客户要求核对账目' })).toBeVisible();
  await button(f1, '解冻').click();
  await field(f1, '原因').fill('账目核对完了');
  await submit(f1, '解冻');
  await said(f1, '已解冻。');
  await closed(f1);
  // the operator reads what customers paid, and nothing of what is paid to the creditors
  const o1 = await as(browser, 'ops-1', 'ops');
  await financeMenu(o1);
  await expect(o1.getByText('收款', { exact: true })).toBeVisible();
  await expect(o1.getByText('付款', { exact: true })).toHaveCount(0);
  await o1.goto('/payments');
  await expect(o1.getByText('没有权限：成本和利润要有“看利润”的权限才能看。')).toBeVisible();
  await axe(o1, 'payments without the right');
  await o1.goto(receipt);
  await expect(fact(o1, '到账金额')).toHaveText('4,990.00 CNY');
  await expect(o1.getByRole('button', { name: /撤回|核销到账单|作废/ })).toHaveCount(0);
  await o1.goto('/credit/party-b?entity=LE');
  await expect(o1.getByRole('heading', { name: '信用：party-b' })).toBeVisible();
  for (const label of ['改额度和账期', '冻结', '解冻']) await expect(button(o1, label)).toHaveCount(0);
  console.log('walk: 6,500.00 CNY paid, 6,000.00 on MU-S1, 500.00 prepaid; MU-S2 and MU-S3 not offered, each with why; party-a held by hand and released; the operator sees receipts and credit without a button, and no payments');
});
