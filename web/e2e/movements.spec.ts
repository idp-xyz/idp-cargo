import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// The browser walk of V2.183 on data the stage 6 API walk leaves (验收标准_阶段11_界面.md 十四 13, 十四之二 7): the sea milestones'
// ocean movement, its doc facts finalized, read through the screens: the list, every tab of a movement (its master
// bill, house bills, containers, the carrier's reports, the doc facts it finalized), a container's events and seals, the
// container list; the air line's movement and its doc facts; axe on every page. The commands are walked in
// consolidation.spec.ts, on a tenant made through the UI.

const sea = process.env.TENANT_SEA; // the stage 6 walk's sea milestones: OM-1 finalized
const air = process.env.TENANT_AIR; // the stage 6 walk's air line
test.describe.configure({ mode: 'serial' });

async function axe(page: Page, name: string) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  const bad = r.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious');
  console.log(`axe ${name}: ${r.passes.length} rules passed, ${r.violations.length} findings, ${bad.length} critical or serious`);
  for (const v of r.violations) console.log(`  ${v.impact} ${v.id}: ${v.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(' | ')}`);
  expect(bad.map((v) => v.id), `axe ${name}`).toEqual([]);
}

async function signIn(page: Page, tenant: string, actor: string, role: string) {
  await page.goto('/login');
  await page.getByLabel('租户').fill(tenant);
  await page.getByLabel('用户编号').fill(actor);
  await page.getByLabel('显示名').fill(actor);
  await page.getByLabel('角色').selectOption(role);
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
}

test('the sea milestones: the movements, every tab of OM-1, a container, the container list; the warehouse reads', async ({ page }) => {
  test.skip(!sea, 'TENANT_SEA names the stage 6 walk’s sea milestones');
  await signIn(page, sea!, 'otto', 'ops');
  await page.goto('/ocean-movements');
  await expect(page.getByRole('link', { name: 'OM-1', exact: true })).toBeVisible();
  await axe(page, 'ocean movements (stage 6)');
  await page.getByRole('link', { name: 'OM-1', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'OM-1' })).toBeVisible();
  for (const [tab, check] of [['概况', '承运人'], ['航次和截止', '截止时间'], ['提单', '主提单'], ['箱', '装箱单元'], ['承运人的事实', '发生时间'], ['单证事实', '内容摘要']] as const) {
    await page.getByRole('tab', { name: tab }).click();
    await expect(page.getByRole('tabpanel').getByText(check).first()).toBeVisible();
    await axe(page, `ocean movement ${tab}`);
  }
  await page.getByRole('tab', { name: '箱' }).click();
  await page.getByRole('tabpanel').getByRole('link').first().click();
  await expect(page.getByRole('tab', { name: '事件和铅封' })).toBeVisible();
  await axe(page, 'container visit');
  await page.getByRole('tab', { name: '事件和铅封' }).click();
  await expect(page.getByRole('table', { name: '铅封', exact: true })).toBeVisible();
  await axe(page, 'container events and seals');
  await expect(page.getByRole('button', { name: '放行' })).toHaveCount(0); // loaded: SEA releases an empty container only
  await page.goto('/container-visits');
  await expect(page.getByRole('table', { name: '箱' }).getByRole('row')).not.toHaveCount(1);
  await axe(page, 'container visits (stage 6)');
  // the warehouse reads the movement, no command on it
  const w = await (await page.context().browser()!.newContext()).newPage();
  await signIn(w, sea!, 'wh-1', 'warehouse');
  await w.goto('/ocean-movements/OM-1?tab=bills');
  await expect(w.getByRole('heading', { name: 'OM-1' })).toBeVisible();
  for (const name of ['记主提单', '挂分提单', '取消作业', '取订舱更新的舱位']) await expect(w.getByRole('button', { name, exact: true })).toHaveCount(0);
  await axe(w, 'ocean movement (warehouse)');
  console.log('walk: the stage 6 sea milestones read: OM-1 listed, its six tabs with its finalized doc facts; a loaded container, no release; the warehouse saw no command on OM-1');
});

test('the air line: its movement and the doc facts it finalized', async ({ page }) => {
  test.skip(!air, 'TENANT_AIR names the stage 6 walk’s air line');
  await signIn(page, air!, 'otto', 'ops');
  await page.goto('/air-movements');
  const first = page.getByRole('table', { name: '空运作业' }).getByRole('link').first();
  await expect(first).toBeVisible();
  await axe(page, 'air movements (air line)');
  await first.click();
  for (const tab of ['概况', '航班', '分单', '单证事实']) {
    await page.getByRole('tab', { name: tab }).click();
    await axe(page, `air movement ${tab} (air line)`);
  }
  console.log('walk: the air line read: its movement, four tabs');
});
