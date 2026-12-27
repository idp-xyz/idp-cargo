import { createHmac } from 'node:crypto';
import { expect, test, type APIRequestContext, type Browser, type Page } from '@playwright/test';
import { Ground, axe, booked, consolidation, departs, dialog, field, forwarder, hours, signedIn } from './ground';

// V2.195 (验收标准_阶段11_界面.md 二十六): the settings of the warehouse, the tracking and the sea, the customer onboarding and the
// carriers' interface, in a tenant of its own (TENANT_SETTINGS). An onboarding proposed and withdrawn; the strict one with a
// single administrator proposed by the consultant and confirmed by the owner, FIN's and SEA's settings in force together; a
// tolerance loosened by two people, one tightened at once; the time checks in days and hours, "not set" told from 0; SEA's
// rule loosened by the single administrator for themselves and reviewed by another; a connection opened, its key shown once,
// stopped, started, its key replaced; messages truly signed and sent, one waiting for its MAWB, replayed once the movement is
// there, one dismissed; axe on every page.

const tenant = process.env.TENANT_SETTINGS ?? '';
test.skip(!tenant, 'TENANT_SETTINGS names a tenant of its own, made here');
test.describe.configure({ mode: 'serial' });
test.use({ actionTimeout: 20_000 });

const as = (browser: Browser, actor: string, role: string) => signedIn(browser, tenant, actor, role);
const submit = (page: Page, name = '提交') => dialog(page).getByRole('button', { name, exact: true }).click();
const button = (page: Page, name: string | RegExp) => page.getByRole('button', { name, exact: true });
const table = (page: Page, name: string) => page.getByRole('table', { name, exact: true });
const row = (page: Page, name: string, text: string | RegExp) => table(page, name).getByRole('row').filter({ hasText: text });
const said = (page: Page, text: string) => expect(page.getByRole('status').filter({ hasText: text }).first()).toBeVisible();
const alert = (page: Page) => dialog(page).getByRole('alert');
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true }).click();
/** The page from the side menu; pressing a group that is open closes it, so it is pressed until the page is listed. */
const fromMenu = async (page: Page, name: string, group = '设置') => {
  const item = page.getByText(name, { exact: true }).first();
  await expect(async () => { await page.getByRole('button', { name: group, exact: true }).first().click(); await expect(item).toBeVisible({ timeout: 1_000 }); }).toPass({ timeout: 15_000 });
  await item.click();
};
const closed = (page: Page) => expect(dialog(page)).toHaveCount(0);

test('the ground: the forwarder and the airline', async ({ request }) => {
  test.setTimeout(60_000);
  await forwarder(new Ground(request, tenant));
});

const risk = '客户只有两名财务，知道严格方案要三个人。\n分摊由负责人每周抽查。';

test('the onboarding: one withdrawn; the strict one proposed by the consultant and confirmed by the owner', async ({ browser }) => {
  test.setTimeout(150_000);
  const cora = await as(browser, 'cora', 'consultant');
  await fromMenu(cora, '客户开通');
  await expect(cora.getByText('还没有提出过开通。')).toBeVisible();
  await expect(row(cora, '三个方案', '待归因是否挡关池')).toContainText('和标准不同');
  await axe(cora, 'the onboardings');
  const propose = async (profile: string, single: boolean) => {
    await button(cora, '提出开通').click();
    await field(cora, '方案').selectOption({ label: profile });
    await field(cora, '财务人数').fill('2');
    if (single) await dialog(cora).getByRole('checkbox').check();
    await field(cora, '风险说明').fill(risk);
  };
  await propose('精简', false);
  await submit(cora);
  await expect(cora).toHaveURL(/\/onboardings\/OB-/);
  await said(cora, '这个开通是你提的');
  await expect(button(cora, '确认开通')).toHaveCount(0);
  await button(cora, '撤回').click();
  await field(cora, '原因').fill('客户改主意要严格的');
  await axe(cora, 'withdraw an onboarding');
  await submit(cora, '撤回');
  await said(cora, '已经撤回');
  await tab(cora, '做到哪一步');
  await expect(row(cora, '做到哪一步', '财务')).toContainText('已撤回');
  await axe(cora, 'an onboarding withdrawn');

  await fromMenu(cora, '客户开通');
  await propose('严格', true);
  await expect(dialog(cora)).toContainText('财务不到三个人的做不下去');
  await field(cora, '已确认的归属，费用金额变了以后').selectOption({ label: '按原比例沿用' });
  await axe(cora, 'propose an onboarding');
  await submit(cora);
  await expect(cora).toHaveURL(/\/onboardings\/OB-/);
  const id = decodeURIComponent(cora.url().split('/').pop()!);
  await fromMenu(cora, '客户开通');
  await said(cora, `开通 ${id} 在等确认`);
  await expect(button(cora, '提出开通')).toHaveCount(0);

  const ada = await as(browser, 'ada', 'admin');
  // while it waits, its changes are told in the settings and nobody approves them there
  await fromMenu(ada, '海运设置');
  await expect(row(ada, '变更记录', `onb-${id}-sea`)).toContainText(`属于开通 ${id}`);
  await expect(ada.getByRole('button', { name: /^批准变更/ })).toHaveCount(0);
  await fromMenu(ada, '客户开通');
  await ada.getByRole('link', { name: id, exact: true }).click();
  await expect(row(ada, '财务的规则', '已确认的归属')).toContainText('单独改的');
  await expect(row(ada, '海运的规则', '承运人报告与系统记录矛盾时')).toContainText('和标准不同');
  await axe(ada, 'an onboarding to confirm');
  await button(ada, '确认开通').click();
  await expect(dialog(ada)).toContainText('拦住，只有主管能放行');
  await field(ada, '照抄风险说明').fill('知道了');
  await submit(ada, '确认开通');
  await expect(alert(ada)).toContainText('抄的和风险说明不一样');
  await field(ada, '照抄风险说明').fill(risk);
  await field(ada, '唯一的管理员').fill('cora');
  await submit(ada, '确认开通');
  await expect(alert(ada)).toContainText('管理员不能是提出开通的人');
  await field(ada, '唯一的管理员').fill('ada');
  await axe(ada, 'confirm an onboarding');
  await submit(ada, '确认开通');
  await said(ada, '财务和海运的设置都生效了');
  await expect(ada.getByText('已完成', { exact: true }).first()).toBeVisible();
  await tab(ada, '做到哪一步');
  await expect(row(ada, '做到哪一步', '海运')).toContainText('已批准');
  await axe(ada, 'an onboarding complete');
  await fromMenu(ada, '海运设置');
  await expect(row(ada, '现在的规则', '承运人报告与系统记录矛盾时')).toContainText('只有主管能放行');
  await fromMenu(ada, '客户开通');
  await axe(ada, 'the onboardings, one of each');
  console.log(`walk: a lean onboarding proposed by cora and withdrawn; ${id}, strict with one item changed and a single administrator, confirmed by ada: FIN and SEA in force`);
});

test('the warehouse’s tolerances in per cent, by two people; the time checks in days and hours', async ({ browser }) => {
  test.setTimeout(150_000);
  const cora = await as(browser, 'cora', 'consultant');
  await fromMenu(cora, '仓库设置');
  await expect(row(cora, '现在的规则', '收货重量容差')).toContainText('按百分比容差（5%）');
  await expect(row(cora, '现在的规则', '打板过磅容差下限')).toContainText('5 公斤');
  await axe(cora, 'the warehouse settings');
  await button(cora, '提出变更').click();
  await field(cora, '收货重量容差').selectOption({ label: '按百分比容差' });
  await field(cora, '收货重量容差：百分比').fill('150');
  await field(cora, '原因').fill('旺季毛重都偏大');
  await submit(cora);
  await expect(alert(cora)).toContainText('不能超过 100%');
  await field(cora, '收货重量容差：百分比').fill('7.5');
  await axe(cora, 'propose a tolerance');
  await submit(cora);
  await said(cora, '变更已提交。');
  await expect(row(cora, '变更记录', '旺季')).toContainText('按百分比容差（7.5%）');
  await expect(cora.getByRole('button', { name: /^批准变更/ })).toHaveCount(0);
  const ada = await as(browser, 'ada', 'admin');
  await fromMenu(ada, '仓库设置');
  await row(ada, '变更记录', '旺季').getByRole('button', { name: /^批准变更/ }).click();
  await axe(ada, 'approve a tolerance');
  await submit(ada, '批准');
  await said(ada, '变更已批准。');
  await expect(row(ada, '现在的规则', '收货重量容差')).toContainText('7.5%');
  await expect(row(ada, '现在的规则', '收货重量容差')).toContainText('公司设的');
  await cora.reload();
  await button(cora, '提出变更').click();
  await field(cora, '收货体积容差').selectOption({ label: '不容差，有差就记' });
  await field(cora, '原因').fill('体积按尺子量，不该差');
  await submit(cora);
  await said(cora, '变更只收紧，已经自动批准。');

  const sue = await as(browser, 'sue', 'ops-supervisor');
  await fromMenu(sue, '跟踪设置');
  await expect(row(sue, '截止前的提前量', '收货截止的提前量')).toContainText('不检查（未设）');
  await expect(row(sue, '截止前的提前量', '收货截止的提前量')).toContainText('没有设过');
  await expect(row(sue, '其他', '空运分舱单时限（未核实）')).toBeVisible();
  await axe(sue, 'the tracking settings');
  await button(sue, '提出变更：截止前的提前量').click();
  await field(sue, '收货截止的提前量').selectOption({ label: '截止前提前开案' });
  await field(sue, '原因').fill('提前一天半提醒仓库');
  await submit(sue);
  await expect(alert(sue)).toContainText('收货截止的提前量：多长时间');
  await field(sue, '天').fill('1');
  await field(sue, '小时').fill('12');
  await axe(sue, 'propose a lead');
  await submit(sue);
  await said(sue, '变更只收紧，已经自动批准。');
  await expect(row(sue, '截止前的提前量', '收货截止的提前量')).toContainText('1 天 12 小时');
  await button(sue, '提出变更：截止前的提前量').click();
  await field(sue, '收货截止的提前量').selectOption({ label: '不检查（未设）' });
  await field(sue, '原因').fill('提醒太多，先停掉');
  await submit(sue);
  await said(sue, '变更已提交。');
  await fromMenu(ada, '跟踪设置');
  await row(ada, '变更记录', '提醒太多').getByRole('button', { name: /^驳回变更/ }).click();
  await field(ada, '原因').fill('先改成提前半天试试');
  await axe(ada, 'refuse a change of the tracking');
  await submit(ada, '驳回');
  await said(ada, '变更已驳回。');
  await expect(row(ada, '截止前的提前量', '收货截止的提前量')).toContainText('1 天 12 小时');
  await button(sue, '提出变更：截止前的提前量').click();
  await field(sue, '收货截止的提前量').selectOption({ label: '截止前提前开案' });
  await field(sue, '小时').fill('12');
  await field(sue, '原因').fill('改成提前半天');
  await submit(sue);
  await said(sue, '变更已提交。');
  await expect(sue.getByRole('button', { name: /^批准变更/ })).toHaveCount(0);
  await ada.reload();
  await row(ada, '变更记录', '改成提前半天').getByRole('button', { name: /^批准变更/ }).click();
  await axe(ada, 'approve a change of the tracking');
  await submit(ada, '批准');
  await said(ada, '变更已批准。');
  await expect(row(ada, '截止前的提前量', '收货截止的提前量')).toContainText('12 小时');
  await expect(row(ada, '截止前的提前量', '收货截止的提前量')).not.toContainText('1 天');
  console.log('walk: the receiving weight tolerance 5 % to 7.5 % proposed by cora, approved by ada, the volume tightened at once; the cargo acceptance lead 1 day 12 hours by sue, its removal refused by ada, 12 hours proposed by sue and approved by ada');
});

test('the sea’s rule loosened by the single administrator for themselves, reviewed by the supervisor; and by two people', async ({ browser, request }) => {
  test.setTimeout(150_000);
  const g = new Ground(request, tenant, 'sea');
  // ada holds both parts, as the single administrator the onboarding declared
  await g.post('ada:consultant', '/v1/sea-settings-changes', '', { change_id: 'SS-OWN', entries: [{ scope_kind: 'TENANT', key: 'sea.S1', value: 'WITH_REASON' }], reason: '主管休假，箱子放不出来' });
  const ada = await as(browser, 'ada', 'admin');
  await fromMenu(ada, '海运设置');
  await button(ada, '看影响：变更 SS-OWN').click();
  await expect(ada.getByText('没有哪个法人的规则会变。').or(ada.getByText('按现在的情况，最早生效：')).first()).toBeVisible();
  await axe(ada, 'the sea settings');
  await button(ada, '批准变更 SS-OWN').click();
  await submit(ada, '批准');
  await expect(alert(ada)).toContainText('风险确认');
  await field(ada, '风险确认').fill('没有第二个人，月底由主管补查放行过的箱子');
  await axe(ada, 'approve one’s own loosening');
  await submit(ada, '批准');
  await said(ada, '变更已批准。');
  await expect(row(ada, '现在的规则', '承运人报告与系统记录矛盾时')).toContainText('写明原因后放行');
  await tab(ada, '例外和自批');
  await expect(ada.getByText('ada（开通', { exact: false })).toBeVisible();
  await axe(ada, 'the sea exceptions, the administrator');

  const sue = await as(browser, 'sue', 'ops-supervisor');
  await fromMenu(sue, '海运设置');
  await expect(button(sue, '提出变更')).toHaveCount(0);
  await tab(sue, '例外和自批');
  await button(sue, '复核变更 SS-OWN').click();
  await field(sue, '结论').selectOption({ label: '不认可' });
  await submit(sue, '复核');
  await expect(alert(sue)).toContainText('不认可的要写说明');
  await field(sue, '说明').fill('主管休假有代理人，不用放宽');
  await axe(sue, 'review a self-approval');
  await submit(sue, '复核');
  await said(sue, '已复核。');
  await expect(row(sue, '自己批准自己的变更', 'SS-OWN')).toContainText('sue');
  await axe(sue, 'the sea exceptions, the reviewer');

  const cora = await as(browser, 'cora', 'consultant');
  await fromMenu(cora, '海运设置');
  const propose = async (value: string, why: string) => {
    await button(cora, '提出变更').click();
    await field(cora, '承运人报告与系统记录矛盾时').selectOption({ label: value });
    await field(cora, '原因').fill(why);
    await submit(cora);
    await closed(cora);
  };
  await propose('拦住，只有主管能放行', '按主管的意见改回');
  await said(cora, '变更只收紧，已经自动批准。');
  await propose('拦住，写明原因后放行', '旺季再放宽一次');
  await said(cora, '变更已提交。');
  await expect(row(cora, '变更记录', '旺季再放宽')).toContainText('待批准');
  await expect(cora.getByRole('button', { name: /^批准变更/ })).toHaveCount(0);
  await ada.reload();
  await tab(ada, '规则');
  await row(ada, '变更记录', '旺季再放宽').getByRole('button', { name: /^批准变更/ }).click();
  await expect(dialog(ada).getByLabel('风险确认', { exact: true })).toHaveCount(0);
  await submit(ada, '批准');
  await said(ada, '变更已批准。');
  console.log('walk: SEA’s S1 loosened by ada for ada with the risk acknowledged, not accepted by sue; tightened at once by cora, loosened again by cora and ada');
});

/** A carrier's message, signed as the key's page says. */
async function send(request: APIRequestContext, connection: string, key: string, id: string, body: unknown): Promise<{ status: number; body: Record<string, any> }> {
  const text = JSON.stringify(body);
  const at = String(Math.floor(Date.now() / 1000));
  const signature = `sha256=${createHmac('sha256', Buffer.from(key, 'base64')).update(`${at}\n${id}\n${text}`).digest('hex')}`;
  const r = await request.post(`/v1/inbound/${connection}/messages`, { data: Buffer.from(text), headers: { 'Content-Type': 'application/json', 'X-Cargo-Message-Id': id, 'X-Cargo-Timestamp': at, 'X-Cargo-Signature': signature } });
  return { status: r.status(), body: (await r.json().catch(() => ({}))) as Record<string, any> };
}

test('the carrier’s connection: its key once, stopped, started, replaced; its messages waiting, replayed, dismissed', async ({ browser, request }) => {
  test.setTimeout(180_000);
  const ada = await as(browser, 'ada', 'admin');
  await fromMenu(ada, '承运人接口');
  await expect(ada.getByText('还没有开过连接。')).toBeVisible();
  await button(ada, '新开连接').click();
  await field(ada, '名称').fill('东航空运状态');
  await field(ada, '格式').selectOption({ label: '空运状态' });
  await field(ada, '承运人').selectOption('airline-mu');
  await axe(ada, 'open a connection');
  await submit(ada, '新开连接');
  const shownKey = async () => {
    await expect(dialog(ada)).toContainText('密钥只显示这一次');
    const text = async (label: string) => (await dialog(ada).locator('dt', { hasText: label }).locator('xpath=following-sibling::dd[1]').first().innerText()).trim();
    return { id: await text('连接编号'), key: await text('密钥（Base64）') };
  };
  const keyed = async () => {
    const got = await shownKey();
    await ada.keyboard.press('Escape');
    await expect(dialog(ada)).toBeVisible();
    await expect(dialog(ada).getByRole('button', { name: '关闭', exact: true })).toBeDisabled();
    // the browser's Back does not lose it
    await ada.goBack();
    await expect(dialog(ada)).toContainText('离开这一页就再也看不到了');
    await expect(ada).toHaveURL(/\/inbound-connections$/);
    expect((await shownKey()).key).toBe(got.key);
    // the key is on this dialog alone: not in the address nor in the browser's storage
    const kept = await ada.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }) + document.cookie + location.href);
    expect(kept).not.toContain(got.key.slice(0, 20));
    await axe(ada, 'the key, once');
    await dialog(ada).getByRole('checkbox').check();
    await submit(ada, '关闭');
    await closed(ada);
    expect(await ada.content()).not.toContain(got.key.slice(0, 20));
    return got;
  };
  const first = await keyed();
  expect(Buffer.from(first.key, 'base64')).toHaveLength(32);
  await axe(ada, 'the connections');

  const rcf = (awb: string) => ({ awb, status: 'RCF', at: hours(40), airport: 'JFK', flight: 'MU587', pieces: 6, weight_kg: 300 });
  // a message whose MAWB nobody registered waits; what no command takes is recorded only
  const waits = await send(request, first.id, first.key, 'MU/2026/0001', [rcf('781-12345675'), { ...rcf('781-12345675'), status: 'BKD' }]);
  expect([waits.status, waits.body.status], JSON.stringify(waits.body)).toEqual([200, 'TO_DO']);
  await button(ada, '停用连接 东航空运状态').click();
  await expect(dialog(ada)).toContainText('马上生效');
  await submit(ada, '停用');
  await said(ada, '连接已停用。');
  expect((await send(request, first.id, first.key, 'MU/2026/0002', rcf('781-12345675'))).status).toBe(401);
  await button(ada, '启用连接 东航空运状态').click();
  await submit(ada, '启用');
  await said(ada, '连接已启用。');
  await button(ada, '换密钥：连接 东航空运状态').click();
  await expect(dialog(ada)).toContainText('旧密钥立刻作废');
  await submit(ada, '换密钥');
  const second = await keyed();
  expect([second.id === first.id, second.key === first.key]).toEqual([true, false]);
  expect((await send(request, first.id, first.key, 'MU/2026/0002', rcf('781-12345675'))).status).toBe(401);
  const wrong = await send(request, first.id, second.key, 'MU-3', rcf('781-12345676'));
  expect([wrong.status, wrong.body.status]).toEqual([200, 'TO_DO']);

  const otto = await as(browser, 'otto', 'ops');
  // the to-do of the message whose id holds slashes opens that very message
  await table(otto, '我的待办').getByRole('button', { name: /^去处理：.*MU%2F2026%2F0001$/ }).click();
  await expect(otto).toHaveURL(/\/inbound-messages\?/);
  await expect(table(otto, '里面的事件')).toContainText('781-12345675');
  await fromMenu(otto, '入站消息', '跟踪');
  await expect(row(otto, '入站消息', 'MU/2026/0001')).toContainText('空运里没有主运单 781-12345675');
  await expect(row(otto, '入站消息', 'MU-3')).toContainText('校验位');
  await axe(otto, 'the messages');
  await otto.getByRole('link', { name: 'MU/2026/0001', exact: true }).click();
  await expect(row(otto, '里面的事件', 'BKD')).toContainText('只留底');
  await button(otto, '重放').click();
  await axe(otto, 'replay a message');
  await submit(otto, '重放');
  await said(otto, '还有 1 个事件在等');
  const [file] = await Promise.all([otto.waitForEvent('download'), button(otto, '下载凭证').click()]);
  expect(file.suggestedFilename()).not.toBe('');

  const g = new Ground(request, tenant, 'air');
  await consolidation(g, 'C-IN', departs);
  await booked(g, 'BK-IN', 'C-IN', 'AM-IN', 'MU587', '781-12345675', departs, 6, 300);
  await button(otto, '重放').click();
  await submit(otto, '重放');
  await said(otto, '个事件都处理好了');
  await expect(row(otto, '里面的事件', 'RCF')).toContainText('已记入');
  await axe(otto, 'a message done');
  await expect(button(otto, '重放')).toHaveCount(0);
  await otto.getByRole('link', { name: 'C-IN', exact: true }).click();
  await expect(otto).toHaveURL(/\/milestones\/consolidation\/C-IN/);

  await fromMenu(otto, '入站消息', '跟踪');
  await otto.getByRole('link', { name: 'MU-3', exact: true }).click();
  await button(otto, '关闭').click();
  await field(otto, '原因').fill('主运单号是错的，已请东航重发');
  await axe(otto, 'dismiss a message');
  await submit(otto, '关闭');
  await said(otto, '消息已关闭。');
  await expect(otto.getByText('主运单号是错的，已请东航重发')).toBeVisible();
  await fromMenu(otto, '入站消息', '跟踪');
  await expect(otto.getByText('没有这样的消息。')).toBeVisible();
  await otto.getByLabel('状态', { exact: true }).selectOption({ label: '全部' });
  await expect(table(otto, '入站消息').getByRole('row')).toHaveCount(3);
  await fromMenu(otto, '承运人接口');
  await expect(button(otto, '新开连接')).toHaveCount(0);
  await axe(otto, 'the connections, read only');
  console.log('walk: a connection for airline-mu, its key once, stopped, started and replaced (the old key refused); MU/2026/0001 waited for its MAWB, replayed once the movement was there; MU-3 dismissed');
});

test('without the rights the pages say so', async ({ browser }) => {
  // the compliance staff have none of these; the privacy staff read SEA, and were refused only while their rights were read
  const walt = await as(browser, 'walt', 'compliance');
  for (const page of ['/sea-settings', '/phy-settings', '/evt-settings', '/onboardings', '/onboardings/OB-X', '/inbound-messages']) {
    await walt.goto(page);
    await expect(walt.getByText('你没有执行这个操作的权限').first()).toBeVisible();
  }
  await axe(walt, 'a page without the right');
});
