import { readFileSync } from 'node:fs';
import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// The browser walk of V2.179 (验收标准_阶段11_界面.md 十 24), on a real cargo-api and database: the tenants come from the
// API walks of stages 6 and 8 (e2e/README.md): TENANT_OPS has operations' to-dos (a cut-off, a deadline, a booking
// unanswered), TENANT_WH the warehouse's (weight variances), TENANT_FIN finance's (a posting key missing).

const OPS = process.env.TENANT_OPS ?? '';
const WH = process.env.TENANT_WH ?? '';
const FIN = process.env.TENANT_FIN ?? '';
test.skip(!OPS || !WH || !FIN, 'TENANT_OPS, TENANT_WH and TENANT_FIN name the walks’ tenants');

/** axe on the page: no critical or serious finding (WCAG 2.1 A and AA). */
async function axe(page: Page, name: string) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  const bad = r.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious');
  console.log(`axe ${name}: ${r.passes.length} rules passed, ${r.violations.length} findings, ${bad.length} critical or serious`);
  for (const v of r.violations) {
    const nodes = v.nodes.slice(0, 4).map((n) => {
      const d = (n.any[0]?.data ?? {}) as { fgColor?: string; bgColor?: string; contrastRatio?: number };
      return `${n.target.join(' ')}${d.contrastRatio ? ` (${d.fgColor} on ${d.bgColor}: ${d.contrastRatio})` : ''}`;
    });
    console.log(`  ${v.impact} ${v.id}: ${nodes.join(' | ')}`);
  }
  expect(bad.map((v) => v.id), `axe ${name}`).toEqual([]);
}

async function signIn(page: Page, tenant: string, actor: string, role: string) {
  await page.getByLabel('租户').fill(tenant);
  await page.getByLabel('用户编号').fill(actor);
  await page.getByLabel('显示名').fill(`${actor} 测试`);
  await page.getByLabel('角色').selectOption(role);
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
}

const roleButton = (page: Page, name: string) => page.getByRole('group', { name: '角色' }).getByRole('button', { name, exact: true });

test('a person not signed in goes to the login page and comes back to where they were going', async ({ page }) => {
  await page.goto('/?due=1');
  await expect(page).toHaveURL(/\/login\?return=%2F%3Fdue%3D1/);
  await expect(page.getByRole('img', { name: 'CargoPai' })).toBeVisible();
  await axe(page, 'login');
  await signIn(page, OPS, 'ops-1', 'ops');
  await expect(page).toHaveURL(/\/\?.*due=1/);
  await expect(page.getByRole('group', { name: '数字入口' }).getByRole('button', { name: /已逾期/ })).toHaveAttribute('aria-pressed', 'true');
  console.log('walk: the login came back to /?due=1 with the overdue filter on');
});

test('operations: their to-dos, the figures filter, 去处理 opens where it is handled', async ({ page }) => {
  await page.goto('/');
  await signIn(page, OPS, 'ops-1', 'ops');
  const table = page.getByRole('table', { name: '我的待办' });
  await expect(table.locator('tbody tr')).toHaveCount(3);
  await expect(page.getByText('共 3 项')).toBeVisible();
  await expect(roleButton(page, '操作')).toHaveAttribute('aria-pressed', 'true');
  await axe(page, 'to-dos (operations)');
  // the figures: the first one with a count filters the list to that count (which is 0 depends on the time of the run)
  let tried = '';
  for (const [name, param] of [['已逾期', 'due=1'], ['阻断', 'blocking=1'], ['高', 'severity=HIGH']] as const) {
    const figure = page.getByRole('group', { name: '数字入口' }).getByRole('button', { name: new RegExp(`^${name}`) });
    const n = Number((await figure.innerText()).replace(/\D/g, ''));
    if (n === 0) continue;
    await figure.click();
    await expect(page).toHaveURL(new RegExp(param));
    await expect(table.locator('tbody tr')).toHaveCount(n);
    await figure.click();
    await expect(table.locator('tbody tr')).toHaveCount(3);
    tried = `${name} ${n}`;
    break;
  }
  console.log(`walk: operations see 3 to-dos; ${tried ? `the figure ${tried} filters the list to it` : 'every figure is 0 at this hour'}`);
  await page.getByLabel('事项').selectOption({ label: '订舱未回复' });
  await expect(table.locator('tbody tr')).toHaveCount(1);
  await page.getByLabel('事项').selectOption('');
  // since V2.182 a booking's to-do opens the booking's own page
  const go = table.getByRole('button', { name: /^去处理：GET \/v1\/bookings\// }).first();
  const where = (await go.getAttribute('aria-label'))!.replace('去处理：', '');
  const booking = /\/v1\/bookings\/([^/\s]+)/.exec(where)![1]!;
  await go.click();
  await expect(page.getByRole('heading', { name: booking })).toBeVisible();
  await expect(page.getByRole('tab', { name: '舱位' })).toBeVisible();
  await axe(page, 'booking from a to-do');
  console.log(`walk: 去处理 of "${where}" opened the booking's page (V2.182)`);
  // the home tab cannot be closed; the booking's tab can, and closing it shows the home tab
  await expect(page.getByRole('button', { name: /^关闭 我的待办/ })).toHaveCount(0);
  await page.getByRole('button', { name: new RegExp(`^关闭 .*${booking}`) }).click();
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
});

test('finance: their to-do; the menu as their permissions allow', async ({ page }) => {
  await page.goto('/');
  await signIn(page, FIN, 'finance-1', 'finance');
  const table = page.getByRole('table', { name: '我的待办' });
  await expect(table).toContainText('缺记账键');
  await expect(roleButton(page, '财务')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: '财务', exact: true })).toHaveCount(2); // the role and the menu group
  await axe(page, 'to-dos (finance)');
  console.log('walk: finance see the posting key missing (缺记账键) in their role');
});

test('warehouse: no finance to-do, and told finance was not listed; their own to-dos', async ({ page }) => {
  await page.goto('/');
  await signIn(page, FIN, 'warehouse-1', 'warehouse');
  await roleButton(page, '全部').click();
  await expect(page).toHaveURL(/role=all/);
  await expect(page.getByText('没有权限查看的模块：财务', { exact: false }).first()).toBeVisible();
  await expect(page.getByText('缺记账键')).toHaveCount(0);
  await axe(page, 'to-dos (warehouse, nothing to do)');
  console.log('walk: the warehouse do not see finance’s to-do, and are told 没有权限查看的模块：财务');
  // the menu: no finance group for the warehouse
  await expect(page.getByRole('button', { name: '财务' })).toHaveCount(0);
  await page.getByTitle('用户菜单').click();
  await page.getByRole('button', { name: '退出登录' }).click();
  await expect(page).toHaveURL(/\/login/);
  await signIn(page, WH, 'warehouse-1', 'warehouse');
  const table = page.getByRole('table', { name: '我的待办' });
  await expect(table.locator('tbody tr')).toHaveCount(2);
  await expect(table).toContainText('重量差异');
  // the figures as filters, on to-dos whose figure is known: PHY's discrepancies are blocking
  const figures = page.getByRole('group', { name: '数字入口' });
  await expect(figures.getByRole('button', { name: /^阻断/ })).toHaveText(/阻断\s*2/);
  await expect(figures.getByRole('button', { name: /^已逾期/ })).toHaveText(/已逾期\s*0/);
  await figures.getByRole('button', { name: /^已逾期/ }).click();
  await expect(page).toHaveURL(/due=1/);
  await expect(page.getByRole('table', { name: '我的待办' })).toHaveCount(0);
  await figures.getByRole('button', { name: /^已逾期/ }).click();
  await figures.getByRole('button', { name: /^阻断/ }).click();
  await expect(page).toHaveURL(/blocking=1/);
  await expect(table.locator('tbody tr')).toHaveCount(2);
  console.log('walk: the warehouse see their 2 weight variances (重量差异); the figure 阻断 2 filters to 2, 已逾期 0 to none');
});

test('the keyboard alone: sign in, the command palette, 去处理', async ({ page }) => {
  await page.goto('/login');
  await page.getByLabel('租户').focus();
  await page.keyboard.press('Control+A');
  await page.keyboard.type(OPS);
  await page.keyboard.press('Tab');
  await page.keyboard.press('Control+A');
  await page.keyboard.type('ops-1');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
  // Tab until a 去处理 button has the focus, then Enter
  let found = false;
  for (let i = 0; i < 80 && !found; i++) {
    await page.keyboard.press('Tab');
    found = ((await page.evaluate(() => document.activeElement?.getAttribute('aria-label') ?? '')) || '').startsWith('去处理');
  }
  expect(found, 'a 去处理 button is reachable by Tab').toBe(true);
  await page.keyboard.press('Enter');
  // a to-do opens its screen when it is built (since V2.182 a booking's; since V2.188 an exception case's own page), else
  // the read-only view of its GET
  await expect(page).toHaveURL(/\/(raw|bookings|consolidations|exception-cases)[/?]/);
  await page.keyboard.press('Control+k');
  await page.keyboard.type('我的待办');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
  console.log('walk: with the keyboard alone: signed in, Tab to 去处理 and Enter, Ctrl K to 我的待办');
});

test('a token the server refuses sends the person to the login page, keeping where they were', async ({ page }) => {
  await page.goto('/');
  await signIn(page, OPS, 'ops-1', 'ops');
  await page.evaluate(() => {
    const s = JSON.parse(sessionStorage.getItem('cargopai.session')!);
    sessionStorage.setItem('cargopai.session', JSON.stringify({ ...s, token: 'x.y.z' }));
  });
  await page.goto('/?due=1');
  await expect(page).toHaveURL(/\/login\?return=%2F%3Fdue%3D1&refused=1$/);
  await expect(page.getByRole('status')).toContainText('系统没有接受这次登录'); // V2.197: not "expired"
  console.log('walk: a refused token (401) after a reload went back to /login?return=/?due=1 saying the server did not take the login');
});

test('after a 401 in the tab, the next person sees nothing of the first one (十之三 H1, N5)', async ({ page }) => {
  await page.goto('/');
  await signIn(page, OPS, 'ops-1', 'ops');
  const table = page.getByRole('table', { name: '我的待办' });
  await table.getByRole('button', { name: /^去处理：GET \/v1\/bookings\// }).first().click();
  await expect(page.getByRole('tab', { name: '舱位' })).toBeVisible(); // the booking's page (V2.182)
  await page.getByRole('tab', { name: /我的待办/ }).or(page.getByText('我的待办', { exact: true }).first()).first().click();
  await page.getByTitle('显示或隐藏底部面板').click();
  await expect(page.getByRole('region', { name: /接口请求/ })).toContainText('/v1/bookings');
  // the server refuses the token now, without a reload: the app's memory is the first person's
  await page.route('**/v1/to-dos**', (route) =>
    route.fulfill({ status: 401, contentType: 'application/problem+json', body: JSON.stringify({ status: 401, code: 'INVALID_TOKEN' }) }),
  );
  await page.getByRole('button', { name: '刷新' }).click();
  await expect(page).toHaveURL(/\/login\?.*refused=1/);
  await page.unroute('**/v1/to-dos**');
  await signIn(page, WH, 'warehouse-1', 'warehouse');
  await expect(page.getByTitle('用户菜单')).toContainText('warehouse-1');
  await expect(page.getByRole('table', { name: '我的待办' })).toContainText('重量差异');
  await expect(page.getByText('订舱未回复')).toHaveCount(0);
  await expect(page.getByRole('region', { name: /接口请求/ })).toBeVisible().catch(async () => page.getByTitle('显示或隐藏底部面板').click());
  await expect(page.getByRole('region', { name: /接口请求/ })).not.toContainText('/v1/bookings');
  console.log('walk: after a 401 in the tab, the next person sees their own name, to-dos and API calls, none of the first person’s');
});

test('the CSV export has a BOM and the Chinese header', async ({ page }) => {
  await page.goto('/');
  await signIn(page, OPS, 'ops-1', 'ops');
  const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: /CSV/ }).click()]);
  const text = readFileSync((await download.path())!, 'utf8');
  expect(text.charCodeAt(0)).toBe(0xfeff);
  expect(text.slice(1).split('\r\n')[0]).toBe('模块,种类,严重程度,状态,处理人,集拼和货票,对象,说明,原文,去处,阻断,发生时间,截止时间,已过期');
  expect(text.trim().split('\r\n')).toHaveLength(4);
  console.log(`walk: the CSV ${download.suggestedFilename()} has the BOM, the header and 3 rows`);
});
