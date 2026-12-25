import { useState } from 'react';
import { afterEach, expect, it } from 'vitest';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Outlet, RouterProvider, createMemoryHistory, createRootRoute, createRoute, createRouter } from '@tanstack/react-router';
import { router } from '../router';

// The review of V2.192, H1 (验收标准_阶段11_界面.md 二十三之三): a record's page is another page for another record, whatever it
// holds; a tab or a filter in the query, and the shell around the pages, stay as they are.

window.scrollTo = () => {}; // jsdom has none, and the router scrolls on every move
afterEach(cleanup);

function Typed({ name }: { name: string }) {
  const [text, setText] = useState('');
  return <input aria-label={name} value={text} onChange={(e) => setText(e.target.value)} />;
}

it('the pages start anew for another record and not for another tab, under the router’s own options', async () => {
  const root = createRootRoute({ component: Outlet });
  const shell = createRoute({ getParentRoute: () => root, id: 'shell', component: () => <><Typed name="shell" /><Outlet /></> });
  const page = createRoute({ getParentRoute: () => shell, path: '/records/$id', component: () => <Typed name="page" /> });
  const { defaultRemountDeps, parseSearch, stringifySearch } = router.options;
  expect(defaultRemountDeps).toBeTypeOf('function');
  const r = createRouter({ routeTree: root.addChildren([shell.addChildren([page])]), defaultRemountDeps: defaultRemountDeps as never, parseSearch, stringifySearch, history: createMemoryHistory({ initialEntries: ['/records/A'] }) });
  render(<RouterProvider router={r as never} />);
  const value = (name: string) => screen.getByLabelText<HTMLInputElement>(name).value;
  const go = (href: string) => act(async () => { await r.navigate({ href }); });
  await screen.findByLabelText('page');
  for (const name of ['shell', 'page']) fireEvent.change(screen.getByLabelText(name), { target: { value: 'typed' } });
  await go('/records/A?tab=edit');
  expect([value('shell'), value('page')]).toEqual(['typed', 'typed']);
  await go('/records/B?tab=edit');
  expect([value('shell'), value('page')]).toEqual(['typed', '']);
});
