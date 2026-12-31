import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { RouterProvider, createMemoryHistory, createRootRoute, createRoute, createRouter } from '@tanstack/react-router';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { ContainerVisitPage } from '../pages/movements/containers';

// V2.202 (验收标准_阶段12_试点准备.md 十): the carrier's report of a loading somebody found wrong, on the container's page.

window.scrollTo = () => {}; // jsdom has none, and the router scrolls on every move

const release = { release_no: 1, movement_id: 'OM-1', fact_no: 3, phy_seal: 'S2', phy_sealed_at: '2026-12-30T03:00:00Z', reason: '船公司确认箱还在仓库', recorded_by: 'ops-9', recorded_at: '2026-12-30T05:00:00Z' };
const visit = (releases: unknown[]) => ({ visit_id: 'CV-1', revision: 7, movement_id: 'OM-2', consolidation_id: 'C-1', load_unit_no: 1, container_number: 'CSQU3054383', size_type: '22G1',
  status: 'VGM_SUBMITTED', seals: [], vgm_assertions: [], events: [], plate_corrections: [], conflict_releases: releases, assigned_by: 'ops-1', assigned_at: '2026-12-30T01:00:00Z' });

let sent: Array<{ url: string; match: string | null; body: unknown }>;
let releases: unknown[];
beforeEach(() => {
  sent = [];
  releases = [];
  configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    if (init?.method === 'POST') sent.push({ url, match: new Headers(init.headers).get('If-Match'), body: JSON.parse(String(init.body)) });
    const body = url.includes('/v1/me') ? { actor_id: 'ops-9', permissions: ['sea:AcceptCarrierLoadingConflict'], named_actions: ['sea:AcceptCarrierLoadingConflict'] }
      : url.includes('/v1/container-visits/CV-1') ? visit(releases) : { items: [] };
    return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json', ETag: '"7"' } }));
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function show(at: string) {
  const root = createRootRoute();
  const page = createRoute({ getParentRoute: () => root, path: '/container-visits/$id', component: ContainerVisitPage });
  const r = createRouter({ routeTree: root.addChildren([page]), history: createMemoryHistory({ initialEntries: [at] }) });
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><RouterProvider router={r as never} /></QueryClientProvider>);
}

const k = zhCN.containers;

describe('a carrier’s report of a loading found wrong (V2.202)', () => {
  it('is listed on the container’s page, each with its report, why, by whom and when', async () => {
    releases = [release];
    show('/container-visits/CV-1?tab=events');
    const table = await screen.findByRole('table', { name: k.notLoaded });
    const link = within(table).getByRole('link', { name: 'OM-1 第 3 条' });
    expect(link.getAttribute('href')).toBe('/ocean-movements/OM-1?tab=facts'); // the movement the report is on, which the container left
    for (const text of ['S2', '船公司确认箱还在仓库', 'ops-9']) expect(within(table).getByText(text)).toBeTruthy();
  });
  it('is not mentioned when there is none', async () => {
    show('/container-visits/CV-1?tab=events');
    await screen.findByRole('table', { name: k.seals });
    expect(screen.queryByRole('table', { name: k.notLoaded })).toBeNull();
  });
  it('is stated with a reason, the dialog saying what follows from it', async () => {
    show('/container-visits/CV-1');
    fireEvent.click(await screen.findByRole('button', { name: '核实没有装船' }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('以后这份报告不算装船');
    expect(dialog.textContent).toContain('箱当时真的装了的，不要用这一步');
    fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: ' 船公司确认箱还在仓库 ' } });
    fireEvent.click(within(dialog).getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ match: '"7"', body: { reason: '船公司确认箱还在仓库' } });
    expect(sent[0]!.url).toContain('/v1/container-visits/CV-1/accept-carrier-conflict');
  });
});
