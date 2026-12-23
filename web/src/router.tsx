import { createRootRoute, createRoute, createRouter, Outlet, redirect } from '@tanstack/react-router';
import { getSession } from './auth/session';
import { Shell } from './shell/Shell';
import { ToDosPage } from './pages/todos/ToDosPage';
import { RawPage } from './pages/raw/RawPage';
import { LaterPage, NotFoundPage } from './pages/LaterPage';
import { CallbackPage, LoginPage } from './pages/LoginPage';

// The UI's routes (验收标准_阶段11_界面.md 十): /login and /auth/callback are open; everything else is inside the shell
// and needs a session, else /login?return=<where the person was going>.

const root = createRootRoute({ component: () => <Outlet />, notFoundComponent: NotFoundPage });

const login = createRoute({ getParentRoute: () => root, path: '/login', component: LoginPage });
const callback = createRoute({ getParentRoute: () => root, path: '/auth/callback', component: CallbackPage });

const shell = createRoute({
  getParentRoute: () => root,
  id: 'shell',
  component: Shell,
  beforeLoad: ({ location }) => {
    if (!getSession()) throw redirect({ to: '/login', search: { return: location.href }, replace: true });
  },
});

const todos = createRoute({ getParentRoute: () => shell, path: '/', component: ToDosPage });
const raw = createRoute({ getParentRoute: () => shell, path: '/raw', component: RawPage });
const later = createRoute({ getParentRoute: () => shell, path: '/later/$item', component: LaterPage });

// The address's query as plain text (?due=1&role=ops), not TanStack's JSON values (?due=%221%22): links stay readable and
// what the pages read is a string they check themselves.
export function parseSearch(q: string): Record<string, string> {
  return Object.fromEntries(new URLSearchParams(q.startsWith('?') ? q.slice(1) : q));
}

export function stringifySearch(o: Record<string, unknown>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(o)) if (v !== undefined && v !== null && v !== '' && v !== false) p.set(k, v === true ? '1' : String(v));
  const q = p.toString();
  return q ? `?${q}` : '';
}

export const router = createRouter({
  routeTree: root.addChildren([login, callback, shell.addChildren([todos, raw, later])]),
  defaultNotFoundComponent: NotFoundPage,
  parseSearch,
  stringifySearch,
});
