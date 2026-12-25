import { expect, test, type Browser, type Page } from '@playwright/test';
import { Ground, axe, booked, cny, consolidation, departs, dialog, field, flightOf, forwarder, hours, house, proof, received, signedIn, tendered } from './ground';

// V2.190 (验收标准_阶段11_界面.md 二十一 15): the jobs and the receivables, in a tenant of its own (TENANT_FINANCE) the worker
// does not serve (its e-invoice stub would answer the fapiao before the walk records it). The ground through the API: HF1
// flown on C-F1 with its HAWB issued, HF2 confirmed, and FIN's settings, which have no screen before V2.193. Then through
// the UI, a finance person: HF1's job opened from its shipment, the quote applied, a line in USD recorded and its cost
// revised, billing refused for want of a billing profile, the profile set, the debit note, a line reversed to be billed
// again and billed in USD, the fapiao asked for and recorded, the statement and its ageing; a job opened by mistake
// cancelled; the operator who sees no cost and no profit; axe on every page.

const tenant = process.env.TENANT_FINANCE ?? '';
test.skip(!tenant, 'TENANT_FINANCE names a tenant of its own, made here, that no worker serves');
test.describe.configure({ mode: 'serial' });

const day = (offset: number) => new Date(Date.now() + offset * 86_400_000 + 8 * 3_600_000).toISOString().slice(0, 10);

test('the ground: HF1 flown with its HAWB issued, HF2 confirmed; FIN’s policy, rates, tax treatments, series and terms', async ({ request }) => {
  test.setTimeout(120_000);
  const g = new Ground(request, tenant);
  await forwarder(g);
  await house(g, 'HF1', 'party-a', 6, 300, 42, 880_000, [['FUEL_SURCHARGE', 20_000]]);
  await house(g, 'HF2', 'party-b', 4, 200, 66);
  await consolidation(g, 'C-F1', departs);
  await booked(g, 'BK-F1', 'C-F1', 'AM-F1', 'MU587', '781-12345675', departs, 6, 300);
  const op = await g.post('ops', '/v1/operations/attach-house', '', { consolidation_id: 'C-F1', shipment_id: 'HF1', house_bill: 'SHA0000301', occurred_at: hours(11) });
  expect(op.state).toBe('DONE');
  // the shipper's and consignee's codes and telephone, which a HAWB needs (stage 7's way), taken again by the order
  await g.post('admin', '/v1/parties/shipper-co/identifiers', '/v1/parties/shipper-co', { type: 'CN_USCC', country: 'CN', value: '91350100M000100Y43', evidence_ref: 'national enterprise credit system' });
  await g.post('admin', '/v1/parties/consignee-us/identifiers', '/v1/parties/consignee-us', { type: 'REGISTRATION', country: 'US', value: 'NY-1234567', evidence_ref: 'New York registry' });
  const hq = (await g.get('/v1/parties/shipper-co/addresses/HQ')).body;
  const address: Record<string, unknown> = { phone: '+86 21 5555 0101' };
  for (const k of ['short_code', 'purposes', 'name', 'lines', 'city', 'region', 'postcode', 'country_code']) if (hq[k]) address[k] = hq[k];
  await g.post('ops', '/v1/parties/shipper-co/addresses/HQ/change', '/v1/parties/shipper-co/addresses', { address, reason: 'the office’s phone' });
  for (const [role, party] of [['SHIPPER', 'shipper-co'], ['CONSIGNEE', 'consignee-us']]) await g.post('ops', '/v1/orders/O-HF1/parties', '/v1/orders/O-HF1', { party: { role, party_id: party }, reason: 'the codes the HAWB needs', occurred_at: hours(12) });
  const cartons = [['HF1', 6, 300]] as const;
  await received(g, 'C-F1', cartons);
  await tendered(g, 'C-F1', 'X-F1', cartons);
  await g.post('ops', '/v1/cargo-lots/L-HF1/measurements', '/v1/cargo-lots/L-HF1', { gross_weight: { unit: 'KGM', amount: 300 }, volume: { unit: 'CMQ', amount: 1_800_000 }, method: 'TERMINAL_WEIGHT', evidence: proof('PVG-EASTERN', 'WGT-HF1', 19), occurred_at: hours(19) });
  await g.post('ops', '/v1/load-executions/X-F1/carrier-evidence', '/v1/load-executions/X-F1', { fact: 'DEPARTED', pieces: 6, transport: flightOf('MU587', departs), evidence: proof('MU-CARGO', 'FSU-DEPARTED', 20), occurred_at: hours(20) });
  await g.post('ops', '/v1/shipments/HF1/load-evidence', '/v1/shipments/HF1', { occurred_at: hours(21) });
  const am = '/v1/air-movements/AM-F1';
  await g.post('ops', `${am}/house-waybills/HF1/refresh`, am, { occurred_at: hours(21) });
  await g.post('ops', `${am}/finalize-doc-facts`, am, { occurred_at: hours(22) });
  await g.post('docs', '/v1/issuance-authorities', '', { authority_id: 'AUTH-HAWB', legal_entity_id: 'LE', kind: 'HAWB', issue_place: 'CNPVG', qualification: 'HAWB authority', validity: { from: hours(0), until: null }, evidence_ref: 'contracts/AUTH-HAWB', occurred_at: hours(22) });
  // FIN's settings, by a finance person
  const le = '/v1/fin/legal-entities/LE';
  await g.post('finance', `${le}/policy`, '', { functional_currency: 'CNY', book_code: 'MAIN', occurred_at: hours(10) });
  for (const [rate_type, rate] of [['ESTIMATE', 71_234], ['INVOICE', 71_300], ['ACCOUNTING', 71_250]] as const)
    await g.post('finance', `${le}/exchange-rates`, `${le}/policy`, { rate_type, from: 'USD', rate, scale: 4, from_digits: 2, to_digits: 2, valid_from: hours(0), valid_until: hours(720), source: 'CFETS central parity', occurred_at: hours(10) });
  for (const [charge_code, treatment, rate_bp] of [['AIR_FREIGHT', 'EXEMPT_INTL_FREIGHT_FORWARDING', 0], ['FUEL_SURCHARGE', 'EXEMPT_INTL_FREIGHT_FORWARDING', 0], ['DOC_FEE', 'TAXABLE', 600]] as const)
    await g.post('finance', `${le}/tax-treatments`, `${le}/policy`, { charge_code, treatment, rate_bp, effective_from: day(-3), occurred_at: hours(24) });
  for (const [kind, template] of [['DEBIT_NOTE', 'DN{seq:6}'], ['CREDIT_NOTE', 'CN{seq:6}']]) await g.post('finance', `${le}/invoice-series`, `${le}/policy`, { kind, template, first_number: 1, occurred_at: hours(24) });
  await g.post('finance', `${le}/debtors/party-a/credit-terms`, '"0"', { limit: cny(10_000_000), payment_days: 30, payment_basis: 'INVOICE_DATE', occurred_at: hours(10) });
  await g.post('admin', '/v1/parties/party-a/identifiers', '/v1/parties/party-a', { type: 'CN_USCC', country: 'CN', value: '91310115MA1K4B7C8E', evidence_ref: 'national enterprise credit system' });
  // the HAWB: made, approved and its parties locked, issued by a lead over the credit check
  const doc = '/v1/documents/DOC-HF1';
  await g.post('docs', '/v1/documents', '', { document_id: 'DOC-HF1', kind: 'HAWB', movement_id: 'AM-F1', shipment_id: 'HF1', payment_indicator: 'PREPAID', occurred_at: hours(23) });
  await g.post('dan:docs', `${doc}/approve`, doc, { occurred_at: hours(23) });
  await g.post('docs', '/v1/orders/O-HF1/party-locks', '/v1/orders/O-HF1', { holder_id: 'DOC-HF1', occurred_at: hours(23) });
  await g.post('lee:docs+finance-manager', `${doc}/issue`, doc, { credit_override_reason: 'the controller approved the credit', occurred_at: hours(24) });
  console.log('walk: the ground laid through the API: HF1 flown on C-F1, HAWB SHA0000301 issued; HF2 confirmed; LE in CNY, USD rates, DN and CN series, party-a due 30 days after the invoice date');
});

// --- the walk, through the UI ---

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
const submit = (page: Page, name = '提交') => dialog(page).getByRole('button', { name, exact: true }).click();
const lines = (page: Page) => page.getByRole('table', { name: '费用行' });
const line = (page: Page, no: number) => lines(page).getByRole('row').nth(no);
const fact = (page: Page, label: string) => page.locator('dt', { hasText: new RegExp(`^${label}$`) }).locator('xpath=following-sibling::dd[1]').first();
let job = '';
let first = ''; // the first debit note's address
let second = '';

test('a job opened from the shipment; the accepted quote applied; a line in USD recorded, its cost revised with a reason', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto('/shipments/HF1?tab=jobs');
  await expect(f1.getByText('这票货在它的法人下还没有作业单。')).toBeVisible();
  await axe(f1, 'shipment jobs');
  await f1.getByRole('button', { name: '开作业单' }).click();
  await expect(field(f1, '作业单号')).toHaveValue(/^JOB-\d{8}-/);
  await field(f1, '作业单号').fill('JOB-HF1');
  await axe(f1, 'open job');
  await submit(f1);
  await expect(f1).toHaveURL(/\/jobs\/JOB-HF1$/);
  job = f1.url();
  await expect(f1.getByText('还没有费用行', { exact: false })).toBeVisible();
  await f1.getByRole('button', { name: '应用报价' }).click();
  await expect(field(f1, '报价号')).toHaveValue('Q-HF1'); // the order's own, found by the shipment
  await axe(f1, 'apply quote');
  await submit(f1);
  await expect(f1.getByRole('status').filter({ hasText: '已计价：加了 2 行费用。' })).toBeVisible();
  await expect(line(f1, 1)).toContainText('8,800.00 CNY');
  await expect(line(f1, 2)).toContainText('200.00 CNY');
  await expect(f1.getByRole('button', { name: '按价卡计价' })).toHaveCount(0); // a job priced by a quote is not rated
  await f1.getByRole('button', { name: '录入费用行' }).click();
  await field(f1, '费用代码').selectOption('DOC_FEE');
  await field(f1, '说明（可空）').fill('改单费');
  await expect(field(f1, '向谁收')).toHaveValue('party-a');
  await field(f1, '收入的币种').selectOption('USD');
  await field(f1, '收入').fill('50.005');
  await field(f1, '付给谁').selectOption('airline-mu');
  await field(f1, '成本的币种').selectOption('USD');
  await field(f1, '成本').fill('20');
  await field(f1, '原因').fill('客户要求改单');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('USD 的金额写数字，最多 2 位小数');
  await field(f1, '收入').fill('50');
  await field(f1, '成本').fill('2,0'); // a comma is no decimal point: never taken as 20
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('逗号只用来分千位');
  await field(f1, '成本').fill('20');
  await axe(f1, 'record line');
  await submit(f1);
  await expect(line(f1, 3)).toContainText('50.00 USD');
  await expect(line(f1, 3)).toContainText('356.17 CNY'); // at FIN's ESTIMATE rate, 7.1234
  await line(f1, 3).getByRole('button', { name: '修订成本' }).click();
  await expect(dialog(f1)).toContainText('现在是第 1 版：');
  await expect(field(f1, '成本')).toHaveValue('20.00');
  await field(f1, '成本').fill('25');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('原因');
  await field(f1, '原因').fill('航空公司改单费涨了');
  await axe(f1, 'revise cost');
  await submit(f1);
  await expect(line(f1, 3)).toContainText('25.00 USD');
  await line(f1, 3).getByRole('button', { name: '看第 3 行各版本' }).click();
  const versions = f1.getByRole('table', { name: '第 3 行 DOC_FEE 的各版本' });
  await expect(versions.getByRole('row')).toHaveCount(4); // the header, a revenue, two costs
  await expect(versions).toContainText('航空公司改单费涨了');
  await expect(versions).toContainText('1 USD = 7.1234 CNY');
  await axe(f1, 'job');
  await f1.getByRole('tab', { name: '利润' }).click();
  await expect(fact(f1, '收入')).toHaveText('9,356.17 CNY');
  await expect(fact(f1, '利润')).toHaveText('9,178.08 CNY'); // less 25 USD, 178.09
  await axe(f1, 'job profit');
  await f1.getByRole('tab', { name: '记录' }).click();
  await expect(f1.getByRole('table', { name: '计价依据' })).toContainText('Q-HF1');
  await axe(f1, 'job history');
  console.log('walk: JOB-HF1 opened from the shipment HF1; Q-HF1 applied, two lines (8,800.00 and 200.00 CNY); DOC_FEE 50.00 USD recorded, its cost 20 → 25 USD with a reason; profit 9,178.08 CNY as FIN computed it');
});

test('billing refused without a billing profile; the profile set on the party; the debit note issued, its due date explained', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto(job);
  await f1.getByRole('button', { name: '开账单' }).click();
  await expect(field(f1, '债务人')).toHaveValue('party-a');
  await expect(field(f1, '账单币种')).toHaveValue('CNY'); // the only currency that bills all of them
  await expect(dialog(f1)).toContainText('用记账本位币 CNY：其他币种的行按开单汇率折算');
  await expect(dialog(f1)).toContainText('从开单日起算 30 天（第 1 版）');
  await expect(dialog(f1).getByRole('checkbox', { checked: true })).toHaveCount(3);
  await axe(f1, 'debit note');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('债务人没有开票资料');
  await f1.goto('/parties/party-a?tab=billing');
  await expect(f1.getByText('还没有开票资料', { exact: false })).toBeVisible();
  await f1.getByRole('button', { name: '设置开票资料' }).click();
  await expect(field(f1, '买方种类')).toHaveValue('CN_ENTERPRISE');
  await field(f1, '注册地址').fill('上海市浦东新区世纪大道 100 号');
  await field(f1, '注册电话').fill('021-55550101');
  await field(f1, '开户行').fill('中国银行上海分行');
  await field(f1, '凭证编号').fill('KP-2026-001');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('开户行和银行账号要一起写');
  await field(f1, '银行账号').fill('4567 8901 2345');
  await axe(f1, 'billing profile dialog');
  await submit(f1);
  await expect(fact(f1, '税号')).toHaveText('91310115MA1K4B7C8E'); // ORG's, not typed
  await expect(fact(f1, '银行账号')).toHaveText('4567 8901 2345');
  await axe(f1, 'billing profile');
  await f1.goto(job);
  await f1.getByRole('button', { name: '开账单' }).click();
  await submit(f1);
  const issued = f1.getByRole('status').filter({ hasText: '已开出账单' });
  await expect(issued).toContainText('DN000001');
  await expect(f1.getByRole('button', { name: '开账单' })).toHaveCount(0); // nothing left to bill
  await expect(line(f1, 1).getByRole('button', { name: '修订收入' })).toHaveCount(0); // billed: reversed first
  await issued.getByRole('link').click();
  await expect(f1.getByRole('heading', { name: 'DN000001' })).toBeVisible();
  first = f1.url();
  await expect(fact(f1, '到期日')).toContainText(`${day(30)}`);
  await expect(fact(f1, '到期日')).toContainText('从开单日起算 30 天（付款条件第 1 版）');
  await expect(fact(f1, '总额')).toHaveText('9,356.50 CNY'); // the USD line at the INVOICE rate, 7.1300
  await expect(fact(f1, '依据的运输单证')).toContainText('SHA0000301');
  await expect(f1.getByRole('table', { name: '按税务处理合计' })).toContainText('6%');
  await axe(f1, 'debit note page');
  console.log('walk: billing refused without a billing profile (its reason in Chinese); the profile set, title and tax number from ORG; DN000001 9,356.50 CNY due in 30 days by the payment terms, billed on SHA0000301');
});

test('the USD line reversed to be billed again, then billed in USD', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto(first);
  await f1.getByRole('button', { name: '冲回', exact: true }).click();
  await dialog(f1).getByRole('checkbox', { name: /第 3 行 DOC_FEE/ }).check();
  await field(f1, '原因').fill('客户要求这笔用美元单开');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('冲回以后'); // which of the two effects is chosen, never assumed
  await field(f1, '冲回以后').selectOption('REBILL');
  await expect(dialog(f1)).toContainText('冲回的行回到“未开账单”');
  await axe(f1, 'credit note');
  await submit(f1);
  await expect(f1.getByRole('status').filter({ hasText: '已开出账单' })).toContainText('CN000001');
  await expect(fact(f1, '未结')).toHaveText('9,000.00 CNY');
  await f1.getByRole('button', { name: '冲回', exact: true }).click();
  await expect(dialog(f1).getByRole('checkbox', { name: /第 3 行 DOC_FEE/ })).toBeDisabled();
  await expect(dialog(f1)).toContainText('已经冲回过');
  await submitClose(f1);
  await f1.goto(job);
  await f1.getByRole('button', { name: '开账单' }).click();
  await expect(field(f1, '账单币种')).toHaveValue('USD'); // the one line left is in USD
  await submit(f1);
  const issued = f1.getByRole('status').filter({ hasText: '已开出账单' });
  await expect(issued).toContainText('DN000002');
  await issued.getByRole('link').click();
  await expect(f1.getByRole('heading', { name: 'DN000002' })).toBeVisible();
  second = f1.url();
  await expect(fact(f1, '总额')).toHaveText('50.00 USD');
  await f1.goto(`${job}?tab=notes`);
  await expect(f1.getByRole('table', { name: '账单' }).getByRole('row')).toHaveCount(4); // two debit notes, one credit note
  await axe(f1, 'job notes');
  console.log('walk: DOC_FEE reversed by CN000001 to be billed again (its effect asked), never twice; DN000002 50.00 USD');
});

async function submitClose(page: Page) {
  await dialog(page).getByRole('button', { name: /关闭|取消/ }).last().click();
  await expect(dialog(page)).toHaveCount(0);
}

test('a fapiao on the USD note, in CNY, recorded as failed; one on the CNY note, its number recorded', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto(second);
  await f1.getByRole('button', { name: '申请发票' }).click();
  await expect(dialog(f1).getByRole('checkbox', { name: /DN000002/ })).toBeChecked();
  await field(f1, '种类').selectOption('SPECIAL');
  await submit(f1);
  await expect(f1).toHaveURL(/\/fapiao\/FP-/);
  await expect(fact(f1, '价税合计')).toHaveText('356.25 CNY'); // 50 USD at the ACCOUNTING rate, 7.1250
  await expect(fact(f1, '税额')).toHaveText('20.17 CNY'); // 6%, inside the price
  await f1.getByRole('button', { name: '记录没开成' }).click();
  await field(f1, '原因').fill('平台拒开：购买方信息待核对');
  await submit(f1);
  await expect(fact(f1, '失败原因')).toContainText('平台拒开');
  await expect(f1.getByRole('table', { name: '开哪些账单' })).toContainText('已放开，可以再开');
  await axe(f1, 'fapiao failed');
  await f1.goto('/fapiao');
  await f1.getByRole('button', { name: '申请发票' }).click();
  await field(f1, '法人').selectOption('LE'); // this sign-in has chosen none in the title bar
  await field(f1, '债务人').selectOption('party-a');
  await dialog(f1).getByRole('checkbox', { name: /DN000001/ }).check();
  await field(f1, '种类').selectOption('SPECIAL');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('只能开普通发票'); // the air freight is exempt
  await field(f1, '种类').selectOption('ORDINARY');
  await axe(f1, 'request fapiao');
  await submit(f1);
  await expect(f1).toHaveURL(/\/fapiao\/FP-/);
  const fapiao = f1.url();
  await expect(f1.getByRole('region', { name: '购买方' })).toContainText('4567 8901 2345');
  await axe(f1, 'fapiao requested');
  // covered: neither asked for again nor reversed
  await f1.goto(first);
  await f1.getByRole('button', { name: '申请发票' }).click();
  await expect(dialog(f1)).toContainText('已经申请或开了发票');
  await submitClose(f1);
  await f1.getByRole('button', { name: '冲回', exact: true }).click();
  await dialog(f1).getByRole('checkbox', { name: /第 1 行 AIR_FREIGHT/ }).check();
  await field(f1, '冲回以后').selectOption('WRITE_OFF');
  await expect(dialog(f1)).toContainText('利润会减少');
  await field(f1, '原因').fill('客户说这笔不付了');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('先记发票没开成，或记红字发票');
  await submitClose(f1);
  await f1.goto(fapiao);
  await f1.getByRole('button', { name: '记录已开出' }).click();
  await field(f1, '发票号码').fill('123');
  await field(f1, '凭证编号').fill('EF-2026-0001');
  await submit(f1);
  await expect(dialog(f1).getByRole('alert')).toContainText('发票号码是 20 位数字');
  await field(f1, '发票号码').fill('26312000000012345678');
  await axe(f1, 'record fapiao');
  await submit(f1);
  await expect(f1.getByRole('heading', { name: '26312000000012345678' })).toBeVisible();
  await expect(f1.getByRole('button', { name: '记录红字发票' })).toBeVisible();
  await expect(f1.getByRole('button', { name: '记录已开出' })).toHaveCount(0);
  await axe(f1, 'fapiao issued');
  await f1.goto('/fapiao?state=ISSUED');
  await expect(f1.getByRole('table', { name: '发票' })).toContainText('26312000000012345678');
  await axe(f1, 'fapiao list');
  console.log('walk: a SPECIAL fapiao on DN000002, 356.25 CNY with 20.17 VAT, recorded as failed and the note free again; SPECIAL refused on exempt freight, ORDINARY asked for DN000001; covered, the note is neither asked for again nor reversed; number 26312000000012345678 recorded');
});

test('the receivables, and the debtor’s statement with its ageing', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto('/receivables');
  const list = f1.getByRole('table', { name: '应收' });
  await expect(list.getByRole('row')).toHaveCount(3); // DN000001 and DN000002, open
  await expect(list.getByRole('row').filter({ hasText: 'DN000001' })).toContainText('9,000.00 CNY');
  await axe(f1, 'receivables');
  await f1.getByLabel('看哪些').selectOption('OVERDUE');
  await expect(list.getByRole('row').filter({ hasText: 'DN00' })).toHaveCount(0);
  await f1.getByLabel('看哪些').selectOption('ALL');
  await expect(list.getByRole('row').filter({ hasText: 'CN000001' })).toBeVisible();
  await list.getByRole('row').filter({ hasText: 'DN000001' }).getByRole('link', { name: 'party-a' }).click();
  await expect(f1.getByRole('heading', { name: '对账单：party-a' })).toBeVisible();
  const inCNY = f1.getByRole('region', { name: 'CNY 账' });
  await expect(inCNY.locator('dt', { hasText: '期初余额' }).locator('xpath=following-sibling::dd[1]')).toHaveText(/^0\.00 CNY /);
  await expect(inCNY.locator('dt', { hasText: '期末余额' }).locator('xpath=following-sibling::dd[1]')).toHaveText(/^9,000\.00 CNY /);
  await expect(inCNY.locator('dt', { hasText: '没到期' }).locator('xpath=following-sibling::dd[1]')).toHaveText('9,000.00 CNY');
  await expect(f1.getByRole('region', { name: 'USD 账' })).toContainText('50.00 USD');
  await expect(f1.getByRole('table', { name: '本期各笔' }).first()).toContainText('CN000001');
  const saved = f1.waitForEvent('download');
  await f1.getByRole('button', { name: /导出/ }).first().click();
  expect((await saved).suggestedFilename()).toContain('对账单-party-a');
  await axe(f1, 'statement');
  console.log('walk: DN000001 and DN000002 open, none overdue; party-a’s statement: 9,000.00 CNY and 50.00 USD at the close, not due; exported');
});

test('a job opened by mistake is cancelled with a reason, and the shipment may have another', async ({ browser }) => {
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto('/shipments/HF2?tab=jobs');
  await f1.getByRole('button', { name: '开作业单' }).click();
  await field(f1, '作业单号').fill('JOB-WRONG');
  await submit(f1);
  await expect(f1).toHaveURL(/\/jobs\/JOB-WRONG$/);
  await f1.getByRole('button', { name: '取消作业单' }).click();
  await field(f1, '原因').fill('开错了货票');
  await axe(f1, 'cancel job');
  await submit(f1);
  await expect(f1.getByRole('status').filter({ hasText: '作业单已取消。' })).toBeVisible();
  await expect(fact(f1, '取消')).toContainText('开错了货票');
  await expect(f1.getByRole('button', { name: '录入费用行' })).toHaveCount(0);
  await f1.goto('/shipments/HF2?tab=jobs');
  await expect(f1.getByRole('table', { name: '作业单' })).toContainText('JOB-WRONG');
  await expect(f1.getByRole('button', { name: '开作业单' })).toBeVisible();
  await f1.goto('/jobs');
  const list = f1.getByRole('table', { name: '作业单' });
  await expect(list.getByRole('row')).toHaveCount(3);
  await expect(f1.getByText('没有这个页面')).toHaveCount(0); // the work tab has the page's name
  await axe(f1, 'jobs');
  await f1.getByLabel('状态', { exact: true }).selectOption('OPEN');
  await expect(list.getByRole('row').filter({ hasText: 'JOB-WRONG' })).toHaveCount(0);
  console.log('walk: JOB-WRONG opened on HF2 and cancelled with a reason; HF2 may have another job; the list by state');
});

test('the operator sees the jobs and the notes, no cost and no profit', async ({ browser }) => {
  const o1 = await as(browser, 'ops-1', 'ops');
  const asked: string[] = [];
  o1.on('request', (r) => asked.push(r.url()));
  await o1.goto('/jobs');
  await expect(o1.getByRole('link', { name: 'JOB-HF1' })).toBeVisible();
  await o1.getByRole('link', { name: 'JOB-HF1' }).click();
  await expect(o1.getByText('没有权限：作业单的费用和利润要有“看利润”的权限才能看。')).toBeVisible();
  await expect(o1.locator('body')).not.toContainText('CNY');
  await axe(o1, 'job without the right');
  await o1.goto(first);
  await expect(o1.getByRole('heading', { name: 'DN000001' })).toBeVisible();
  for (const name of ['冲回', '申请发票']) await expect(o1.getByRole('button', { name, exact: true })).toHaveCount(0);
  await o1.goto('/parties/party-a?tab=billing');
  await expect(fact(o1, '银行账号')).toHaveText('尾号 2345');
  await o1.goto('/consolidations/C-F1?tab=houses');
  await o1.getByRole('table', { name: '分单与货物' }).getByRole('link', { name: '作业单' }).click();
  await expect(o1.getByRole('table', { name: '作业单' })).toContainText('JOB-HF1');
  expect(asked.filter((u) => /\/v1\/fin\/jobs\//.test(u)), 'the operator’s pages ask for no job’s amounts').toEqual([]);
  console.log('walk: the operator reads the jobs without amounts, a note, the account’s last four; no request for a job’s costs or profit was made');
});
