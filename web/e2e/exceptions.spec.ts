import { expect, test, type Browser, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// V2.188 (验收标准_阶段11_界面.md 十九 9, 11; 十九之三 L8): a role's own cases. TENANT_DOCS names the stage 7 API walk's
// house manifests, whose returned manifest and time limit are the documents desk's cases: it takes, notes and hands on its
// own; finance only reads them.

const tenant = process.env.TENANT_DOCS;
test.skip(!tenant, 'TENANT_DOCS names the stage 7 walk’s house manifests');

async function as(browser: Browser, actor: string, role: string, name = actor): Promise<Page> {
  const page = await (await browser.newContext()).newPage();
  await page.goto('/login');
  await page.getByLabel('租户').fill(tenant!);
  await page.getByLabel('用户编号').fill(actor);
  await page.getByLabel('显示名').fill(name);
  await page.getByLabel('角色').selectOption(role);
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
  return page;
}
async function axe(page: Page, name: string) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  const bad = r.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious');
  console.log(`axe ${name}: ${r.passes.length} rules passed, ${r.violations.length} findings, ${bad.length} critical or serious`);
  expect(bad.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`)).toEqual([]);
}
const dialog = (page: Page) => page.getByRole('dialog');
async function submit(page: Page) {
  await dialog(page).getByRole('button', { name: '提交' }).click();
  await expect(dialog(page).getByRole('status').last()).toContainText('已提交');
  await dialog(page).getByRole('button', { name: '关闭' }).last().click();
  await expect(dialog(page)).toHaveCount(0);
}

test('the documents desk handles the cases of its own role: taken, noted, handed on; finance reads them only', async ({ browser }) => {
  // people by their names (V2.199): the colleague signed in once before, so the server knows whose id doc-2 is
  await (await as(browser, 'doc-2', 'docs', '李青')).context().close();
  const d1 = await as(browser, 'doc-1', 'docs', '张岚');
  await d1.goto('/exceptions?role=docs');
  const rows = d1.getByRole('table', { name: '异常台' }).getByRole('row').filter({ hasText: '单证' });
  await expect(rows.first()).toBeVisible();
  await rows.filter({ hasText: '没人接手' }).first().getByRole('link', { name: /^EC-/ }).click();
  await expect(d1).toHaveURL(/\/exception-cases\/EC-/);
  const url = d1.url();
  await d1.getByRole('button', { name: '接手', exact: true }).click();
  await submit(d1);
  await d1.getByRole('button', { name: '备注', exact: true }).click();
  await dialog(d1).getByLabel('备注', { exact: true }).fill('已经找代理要更正后的舱单');
  await submit(d1);
  await axe(d1, 'exception case of the documents desk');
  await d1.getByRole('button', { name: '转交', exact: true }).click();
  await dialog(d1).getByLabel('转交给', { exact: true }).fill('没登录过的人');
  await expect(dialog(d1).getByRole('status')).toContainText('名单里没有“没登录过的人”'); // no name is taken for an id
  await expect(dialog(d1).getByRole('checkbox')).toHaveCount(0);
  await dialog(d1).getByLabel('转交给', { exact: true }).fill('李青');
  await expect(dialog(d1).getByText('doc-2', { exact: false })).toBeVisible();
  await dialog(d1).getByLabel('原因', { exact: true }).fill('我明天不在，请接着跟');
  await submit(d1);
  await expect(d1.getByRole('table', { name: '经过' })).toContainText('张岚');
  await expect(d1.getByRole('table', { name: '经过' })).not.toContainText('doc-1');
  // by its holder's name, as a supervisor looks for a colleague's
  await d1.goto('/exceptions');
  await d1.getByLabel('处理人（姓名或编号）', { exact: true }).fill('李青');
  await d1.getByRole('button', { name: '筛选' }).click();
  await expect(d1).toHaveURL(/doc-2/); // the address keeps the id
  await expect(d1.getByRole('table', { name: '异常台' }).getByRole('row').filter({ hasText: '李青' }).first()).toBeVisible();
  await expect(d1.getByRole('table', { name: '异常台' }).getByRole('row').filter({ hasText: '没人接手' })).toHaveCount(0);
  const f1 = await as(browser, 'fin-1', 'finance');
  await f1.goto(url);
  await expect(f1.getByRole('table', { name: '经过' })).toContainText('我明天不在，请接着跟');
  for (const name of ['接手', '转交', '备注', '取消']) await expect(f1.getByRole('button', { name, exact: true })).toHaveCount(0);
  console.log('walk: the documents desk took its own case, noted it, handed it to a colleague by name and found it by its holder; finance read it only');
});
