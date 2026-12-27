import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { RouterProvider, createMemoryHistory, createRootRoute, createRoute, createRouter } from '@tanstack/react-router';
import { UIMessagesProvider, zhCN as uiZhCN } from '@idpxyz/ui-primitives';
import { getJSON } from '../api/http';
import '../App'; // what a 401 and the session's end do
import { oidcFailure } from '../auth/oidc';
import { setSession } from '../auth/session';
import { zhCN } from '../i18n/zh-CN';
import { CallbackPage, LoginPage, goingAtMostMs } from '../pages/LoginPage';
import { router } from '../router';

// The pilot rehearsal's findings (验收标准_阶段12_试点准备.md, V2.197): the identity platform unreachable, its refusal, a login
// gone stale and an account the server does not take are each said, never a button that does nothing.

const platform = vi.hoisted(() => ({ signIn: (async () => {}) as (args?: unknown) => Promise<void>, callback: async () => ({}) as unknown }));
vi.mock('oidc-client-ts', () => ({
  UserManager: class {
    events = { addAccessTokenExpiring: () => {} };
    signinRedirect = (args: unknown) => platform.signIn(args);
    signinRedirectCallback = () => platform.callback();
  },
  WebStorageStateStore: class {},
}));

const said = zhCN.login.oidcFailed;
const refusal = Object.assign(new Error('User <b>denied</b>'), { name: 'ErrorResponse', error: 'access_denied' });
const config = { oidc: { issuer: 'https://id.example', client_id: 'cargo-ui', audience: 'cargo', scopes: ['openid'] }, dev_login: false, api_version: '2.197' };

window.scrollTo = () => {};
beforeEach(() => vi.stubGlobal('fetch', async () => new Response(JSON.stringify(config), { status: 200, headers: { 'Content-Type': 'application/json' } })));
afterEach(() => { cleanup(); vi.unstubAllGlobals(); sessionStorage.clear(); });

const open = (at: string) => {
  const root = createRootRoute();
  const login = createRoute({ getParentRoute: () => root, path: '/login', component: LoginPage });
  const callback = createRoute({ getParentRoute: () => root, path: '/auth/callback', component: CallbackPage });
  const r = createRouter({ routeTree: root.addChildren([login, callback]), history: createMemoryHistory({ initialEntries: [at] }) });
  render(
    <UIMessagesProvider messages={uiZhCN}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><RouterProvider router={r as never} /></QueryClientProvider>
    </UIMessagesProvider>,
  );
};

describe('the login page', () => {
  it('says that the identity platform cannot be reached, and lets the person try again', async () => {
    let tries = 0;
    platform.signIn = async () => { tries++; throw new TypeError('Failed to fetch'); };
    open('/login');
    const button = await screen.findByRole('button', { name: zhCN.login.oidc });
    fireEvent.click(button);
    expect((await screen.findByRole('alert')).textContent).toBe(said.unreachable);
    fireEvent.click(await screen.findByRole('button', { name: zhCN.login.oidc }));
    await waitFor(() => expect(tries).toBe(2));
  });

  it('says that it is on its way, and goes there once however often it is pressed', async () => {
    let tries = 0;
    platform.signIn = () => { tries++; return new Promise<void>(() => {}); };
    open('/login');
    fireEvent.click(await screen.findByRole('button', { name: zhCN.login.oidc }));
    fireEvent.click(await screen.findByRole('button', { name: zhCN.login.toOidc }));
    expect(tries).toBe(1);
  });

  it('may be pressed again when the way took too long: the browser was stopped', async () => {
    let tries = 0;
    platform.signIn = () => { tries++; return new Promise<void>(() => {}); };
    open('/login');
    const button = await screen.findByRole('button', { name: zhCN.login.oidc });
    vi.useFakeTimers();
    try {
      fireEvent.click(button);
      act(() => { vi.advanceTimersByTime(goingAtMostMs); });
      fireEvent.click(screen.getByRole('button', { name: zhCN.login.oidc }));
    } finally {
      vi.useRealTimers();
    }
    expect(tries).toBe(2);
  });

  it('has the platform ask who it is after the server refused the account, and not otherwise', async () => {
    const asked: unknown[] = [];
    platform.signIn = async (args) => { asked.push((args as { prompt?: string }).prompt); };
    for (const at of ['/login?refused=1', '/login?expired=1', '/login']) {
      open(at);
      fireEvent.click(await screen.findByRole('button', { name: zhCN.login.oidc }));
      cleanup();
    }
    expect(asked).toEqual(['login', undefined, undefined]);
  });

  it('tells a token the server did not take from a session that ended', async () => {
    open('/login?refused=1');
    expect((await screen.findByRole('status')).textContent).toBe(zhCN.login.refused);
    cleanup();
    open('/login?expired=1');
    expect((await screen.findByRole('status')).textContent).toBe(zhCN.login.expired);
  });
});

describe('the way back from the identity platform', () => {
  it('says the platform refused, with its code and nothing else of its answer', async () => {
    platform.callback = async () => { throw refusal; };
    open('/auth/callback?error=access_denied&state=a');
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toBe(said.refused('access_denied'));
    expect(alert.textContent).not.toContain('denied</b>');
    expect(screen.getByRole('link', { name: zhCN.login.title }).getAttribute('href')).toBe('/login');
  });

  it('tells the failures apart', () => {
    expect(oidcFailure(new TypeError('Failed to fetch'))).toEqual({ kind: 'unreachable' });
    expect(oidcFailure(Object.assign(new Error('Network timed out'), { name: 'ErrorTimeout' }))).toEqual({ kind: 'unreachable' });
    expect(oidcFailure(new Error('No matching state found in storage'))).toEqual({ kind: 'stale' });
    expect(oidcFailure(new Error('No state in response'))).toEqual({ kind: 'stale' });
    expect(oidcFailure(refusal)).toEqual({ kind: 'refused', code: 'access_denied' });
    expect(oidcFailure({ error: 'call 400-000-000 now' })).toEqual({ kind: 'other' }); // no code: not shown
    expect(oidcFailure(null)).toEqual({ kind: 'other' });
  });
});

it('a 401 on the token of the session says the server did not take it; one on a token renewed since ends nothing', async () => {
  vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ status: 401, code: 'UNAUTHENTICATED' }), { status: 401, headers: { 'Content-Type': 'application/problem+json' } }));
  const far = Date.now() + 3_600_000;
  setSession({ token: 'old', expiresAt: far, kind: 'oidc', principal: 'oidc:i#a', login: 'L1' });
  await router.navigate({ to: '/orders' });
  const late = getJSON('/v1/me');
  setSession({ token: 'renewed', expiresAt: far, kind: 'oidc', principal: 'oidc:i#a', login: 'L1' });
  await expect(late).rejects.toMatchObject({ problem: { status: 401 } });
  expect(router.state.location.pathname).toBe('/orders');
  setSession({ token: 'a', expiresAt: far, kind: 'oidc', principal: 'oidc:i#a', login: 'L1' });
  await expect(getJSON('/v1/me')).rejects.toMatchObject({ problem: { status: 401 } });
  await waitFor(() => expect(router.state.location.href).toMatch(/^\/login\?return=%2Forders&refused=1$/));
});
