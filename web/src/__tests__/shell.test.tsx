import { useState } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { UIMessagesProvider, zhCN as uiZhCN } from '@idpxyz/ui-primitives';
import { RouterProvider, createMemoryHistory, createRootRoute, createRoute, createRouter, useBlocker } from '@tanstack/react-router';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { Shell } from '../shell/Shell';
import { leavesPage, stayed } from '../shell/tabs';

// The work tabs around a page that holds the person back (验收标准_阶段11_界面.md 二十三之三, L2 and the recheck's N1): a tab closed
// goes once its page is left; one whose page kept the person stays, whatever is opened after.

window.scrollTo = () => {}; // jsdom has none of the three
Element.prototype.scrollIntoView = () => {};
globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };

function Held() {
  const [typed, setTyped] = useState(true);
  const leaving = useBlocker({ shouldBlockFn: (x) => typed && leavesPage(x), withResolver: true });
  return (
    <>
      <button type="button" onClick={() => setTyped(false)}>saved</button>
      {leaving.status === 'blocked' && (
        <>
          <button type="button" onClick={() => { leaving.reset(); stayed(); }}>stay</button>
          <button type="button" onClick={leaving.proceed}>leave</button>
        </>
      )}
    </>
  );
}

function Shipment() {
  const [note, setNote] = useState('');
  return <input aria-label="note" value={note} onChange={(e) => setNote(e.target.value)} />;
}

beforeEach(() => {
  vi.stubGlobal('fetch', (url: string) => Promise.resolve(new Response(JSON.stringify(url.includes('/v1/me') ? { actor_id: 'me', permissions: [], named_actions: [], roles: [] } : { items: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })));
  configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const open = async (client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) => {
  const root = createRootRoute();
  const shell = createRoute({ getParentRoute: () => root, id: 'shell', component: Shell });
  const orders = createRoute({ getParentRoute: () => shell, path: '/orders', component: () => <p>orders</p> });
  const held = createRoute({ getParentRoute: () => shell, path: '/export-declarations/$id', component: Held });
  const shipment = createRoute({ getParentRoute: () => shell, path: '/shipments/$id', component: Shipment });
  const r = createRouter({ routeTree: root.addChildren([shell.addChildren([orders, held, shipment])]), history: createMemoryHistory({ initialEntries: ['/orders'] }) });
  render(
    <UIMessagesProvider messages={uiZhCN}>
      <QueryClientProvider client={client}><RouterProvider router={r as never} /></QueryClientProvider>
    </UIMessagesProvider>,
  );
  await screen.findByText('orders');
  await r.navigate({ href: '/export-declarations/X' });
  await screen.findByText('saved');
  return r;
};
const tabs = () => screen.queryAllByRole('button', { name: /^关闭 报关单 X/ }).length;

it('a tab closed goes when its page is left', async () => {
  const r = await open();
  fireEvent.click(screen.getByRole('button', { name: /^关闭 报关单 X/ }));
  fireEvent.click(await screen.findByText('leave'));
  await screen.findByText('orders');
  expect([r.state.location.pathname, tabs()]).toEqual(['/orders', 0]);
});

it('a tab whose page kept the person stays, also when the tab beside it is opened after (N1)', async () => {
  const r = await open();
  fireEvent.click(screen.getByRole('button', { name: /^关闭 报关单 X/ }));
  fireEvent.click(await screen.findByText('stay'));
  await waitFor(() => expect(screen.queryByText('stay')).toBeNull());
  expect(tabs()).toBe(1);
  fireEvent.click(screen.getByText('saved'));
  await r.navigate({ href: '/orders' });
  await screen.findByText('orders');
  expect(tabs()).toBe(1);
});

it('another part of the page shown takes its tab along; opened anew it has its own (V2.199)', async () => {
  const r = await open();
  fireEvent.click(screen.getByText('saved'));
  await r.navigate({ href: '/shipments/S-1' });
  fireEvent.change(await screen.findByLabelText('note'), { target: { value: 'typed' } });
  const own = () => screen.queryAllByRole('button', { name: /^关闭 .*S-1/ }).length;
  expect([own(), tabs()]).toEqual([1, 1]);
  await r.navigate({ href: '/shipments/S-1?tab=lots', replace: true });
  await waitFor(() => expect(r.state.location.search).toEqual({ tab: 'lots' }));
  await waitFor(() => expect([own(), tabs()]).toEqual([1, 1]));
  expect(screen.getByLabelText<HTMLInputElement>('note').value).toBe('typed'); // the page stays as it is
  await r.navigate({ href: '/shipments/S-1?tab=cost' });
  await waitFor(() => expect(own()).toBe(2));
  // opened at another address the page starts anew, back and forth as well; within one address it keeps what is typed (M5)
  const note = () => screen.getByLabelText<HTMLInputElement>('note');
  await waitFor(() => expect(note().value).toBe(''));
  fireEvent.change(note(), { target: { value: 'again' } });
  await r.navigate({ href: '/shipments/S-1?tab=lots', replace: true });
  await waitFor(() => expect(own()).toBe(1));
  expect(note().value).toBe('again');
  await r.navigate({ href: '/shipments/S-1' });
  await waitFor(() => expect(note().value).toBe(''));
});

it('a page with something typed asks before it is opened at another address, not at its own tab (the recheck’s N1)', async () => {
  const r = await open();
  await r.navigate({ href: '/export-declarations/X?tab=edit', replace: true });
  await waitFor(() => expect(r.state.location.search).toEqual({ tab: 'edit' }));
  expect(screen.queryByText('stay')).toBeNull();
  void r.navigate({ href: '/export-declarations/X' });
  fireEvent.click(await screen.findByText('stay'));
  await waitFor(() => expect(screen.queryByText('stay')).toBeNull());
  expect(r.state.location.search).toEqual({ tab: 'edit' });
});

it('gone back to a place of the same address, the next filter keeps the page (the recheck’s N4)', async () => {
  const r = await open();
  fireEvent.click(screen.getByText('saved'));
  await r.navigate({ href: '/shipments/S-1?tab=lots' });
  await screen.findByLabelText('note');
  await r.navigate({ href: '/shipments/S-1' });
  await waitFor(() => expect(r.state.location.search).toEqual({}));
  await r.navigate({ href: '/shipments/S-1?tab=lots', replace: true });
  await waitFor(() => expect(r.state.location.search).toEqual({ tab: 'lots' }));
  const index = r.state.location.state.__TSR_index;
  act(() => r.history.back());
  await waitFor(() => expect(r.state.location.state.__TSR_index).toBe(index - 1));
  fireEvent.change(screen.getByLabelText('note'), { target: { value: 'typed' } });
  await r.navigate({ href: '/shipments/S-1?tab=cost', replace: true });
  await waitFor(() => expect(r.state.location.search).toEqual({ tab: 'cost' }));
  await act(() => new Promise((done) => { setTimeout(done, 20); }));
  expect(screen.getByLabelText<HTMLInputElement>('note').value).toBe('typed');
});

it('the people not read, then or later: the page is shown with the ids and stays as it is (V2.199’s review, M1)', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const down = () => new Response('{}', { status: 500, headers: { 'Content-Type': 'application/json' } });
  let asked = 0;
  let answer: (r: Response) => void = () => {};
  vi.stubGlobal('fetch', (url: string) => {
    if (!url.includes('/v1/people')) return Promise.resolve(new Response(JSON.stringify(url.includes('/v1/me') ? { actor_id: 'me', permissions: [], named_actions: [], roles: [] } : { items: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    return ++asked === 1 ? Promise.resolve(down()) : new Promise<Response>((done) => { answer = done; });
  });
  const r = await open(client);
  fireEvent.click(screen.getByText('saved'));
  await r.navigate({ href: '/shipments/S-1' });
  fireEvent.change(await screen.findByLabelText('note'), { target: { value: 'typed' } });
  // read again, as when the window has the focus again: the page is there while the answer is awaited, and after it
  act(() => void client.refetchQueries({ queryKey: ['people'] }));
  await waitFor(() => expect(asked).toBe(2));
  await act(() => new Promise((r) => { setTimeout(r, 20); }));
  expect(screen.getByLabelText<HTMLInputElement>('note').value).toBe('typed');
  await act(async () => { answer(down()); await new Promise((r) => { setTimeout(r, 20); }); });
  expect(screen.getByLabelText<HTMLInputElement>('note').value).toBe('typed');
});

it('no page before the person’s rights are read: it would say they have none; a failure says so and is tried again (V2.196)', async () => {
  let answer: (r: Response) => void = () => {};
  const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
  vi.stubGlobal('fetch', (url: string) => (url.includes('/v1/me') ? new Promise<Response>((done) => { answer = done; }) : Promise.resolve(json(200, { items: [] }))));
  const opened = open();
  const main = await screen.findByRole('main');
  await within(main).findByText(zhCN.states.loading);
  expect(screen.queryByText('orders')).toBeNull();
  answer(json(502, {}));
  const retry = await within(main).findByRole('button', { name: uiZhCN.retry });
  expect(screen.queryByText('orders')).toBeNull();
  fireEvent.click(retry);
  await within(main).findByText(zhCN.states.loading);
  answer(json(200, { actor_id: 'me', permissions: [], named_actions: [], roles: [] }));
  await opened;
});
