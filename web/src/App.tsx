import { useEffect, useSyncExternalStore } from 'react';
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { RouterProvider } from '@tanstack/react-router';
import { DensityProvider, ThemeProvider, ToastProvider } from '@idpxyz/ui-theme-runtime';
import { UIMessagesProvider, zhCN as uiZhCN } from '@idpxyz/ui-primitives';
import { configureApi } from './api/http';
import { ApiError } from './api/problem';
import { clearCalls } from './api/calls';
import { keepPeople } from './api/people';
import { clearSession, getSession, nowFor, onPersonChange, subscribeSession } from './auth/session';
import { forgetOidcUser, resumeOidc } from './auth/oidc';
import { forgetUnresolved } from './components/CommandDialog';
import { uiConfigQuery } from './auth/config';
import { router } from './router';

// The UI's root (验收标准_阶段11_界面.md 十 8–12, 十之三): the theme (CargoPai, light), idp-ui's Chinese, the query client,
// the router. What the tab holds of a person (the cached reads, the API call log) is dropped whenever the session's
// person changes or the session ends, by whatever way: signing out, a 401, its end, another person signing in. A 401 or
// the end sends the person to /login with where they were.

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (n, err) => !(err instanceof ApiError && err.problem.status < 500) && n < 2,
      refetchOnWindowFocus: true,
    },
  },
});

/** Drops what the tab holds of the person who was signed in. */
export function forgetPerson(): void {
  queryClient.clear();
  keepPeople(null);
  clearCalls();
  forgetUnresolved();
}

onPersonChange(forgetPerson);

/** Why the login page comes: the session came to its end, or the server refused a token that had not (V2.197). */
type Ended = 'expired' | 'refused';

function toLogin(why: Ended) {
  const here = router.state.location;
  if (here.pathname === '/login' || here.pathname.startsWith('/auth/')) return;
  void router.navigate({ to: '/login', search: { return: here.href, [why]: '1' }, replace: true });
}

/** The session ended without signing out: the local records go, the login page comes and says why. */
function sessionEnded(why: Ended) {
  clearSession();
  forgetOidcUser();
  toLogin(why);
}

// a 401 on the session's own token, which has not come to its end (the timer below says that), is a token the server does
// not take, such as an account's without its company: "expired" would send the person round and round (V2.197)
configureApi({ session: () => getSession(), onUnauthorized: () => sessionEnded('refused') });

// idp-ui's ThemeProvider keeps the theme in localStorage and starts dark; CargoPai starts light.
if (typeof localStorage !== 'undefined' && !localStorage.getItem('idpxyz-theme')) localStorage.setItem('idpxyz-theme', 'light');

function SessionTimer() {
  const session = useSyncExternalStore(subscribeSession, () => getSession());
  useEffect(() => {
    if (!session) return;
    const left = session.expiresAt - nowFor(session);
    const t = setTimeout(() => sessionEnded('expired'), Math.max(0, Math.min(left, 2 ** 31 - 1)));
    return () => clearTimeout(t);
  }, [session]);
  return null;
}

/** After a reload with the identity platform's session: renewal by the refresh token goes on. */
function OidcResume() {
  const cfg = useQuery(uiConfigQuery);
  const oidc = cfg.data?.oidc ?? null;
  useEffect(() => {
    if (oidc) void resumeOidc(oidc);
  }, [oidc]);
  return null;
}

export function App() {
  return (
    <ThemeProvider product="cargopai">
      <UIMessagesProvider messages={uiZhCN}>
        <DensityProvider>
        <ToastProvider>
          <QueryClientProvider client={queryClient}>
            <SessionTimer />
            <OidcResume />
            <RouterProvider router={router} />
          </QueryClientProvider>
        </ToastProvider>
        </DensityProvider>
      </UIMessagesProvider>
    </ThemeProvider>
  );
}
