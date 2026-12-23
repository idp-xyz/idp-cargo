import { useEffect, useSyncExternalStore } from 'react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { RouterProvider } from '@tanstack/react-router';
import { ThemeProvider, ToastProvider } from '@idpxyz/ui-theme-runtime';
import { UIMessagesProvider, zhCN as uiZhCN } from '@idpxyz/ui-primitives';
import { configureApi } from './api/http';
import { ApiError } from './api/problem';
import { clearSession, getSession, subscribeSession } from './auth/session';
import { router } from './router';

// The UI's root: the theme (CargoPai, light), idp-ui's Chinese, the query client, the router; the session's end (its
// time or a 401) sends the person to /login with where they were (验收标准_阶段11_界面.md 十 8–9, 12).

function toLogin(expired: boolean) {
  const here = router.state.location;
  if (here.pathname === '/login' || here.pathname.startsWith('/auth/')) return;
  void router.navigate({ to: '/login', search: { return: here.href, ...(expired ? { expired: '1' } : {}) }, replace: true });
}

configureApi({
  token: () => getSession()?.token ?? null,
  onUnauthorized: () => {
    clearSession();
    toLogin(true);
  },
});

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (n, err) => !(err instanceof ApiError && err.problem.status < 500) && n < 2,
      refetchOnWindowFocus: true,
    },
  },
});

// idp-ui's ThemeProvider keeps the theme in localStorage and starts dark; CargoPai starts light.
if (typeof localStorage !== 'undefined' && !localStorage.getItem('idpxyz-theme')) localStorage.setItem('idpxyz-theme', 'light');

function SessionTimer() {
  const session = useSyncExternalStore(subscribeSession, () => getSession());
  useEffect(() => {
    if (!session) return;
    const left = session.expiresAt - Date.now();
    const t = setTimeout(() => {
      clearSession();
      queryClient.clear();
      toLogin(true);
    }, Math.max(0, Math.min(left, 2 ** 31 - 1)));
    return () => clearTimeout(t);
  }, [session]);
  return null;
}

export function App() {
  return (
    <ThemeProvider product="cargopai">
      <UIMessagesProvider messages={uiZhCN}>
        <ToastProvider>
          <QueryClientProvider client={queryClient}>
            <SessionTimer />
            <RouterProvider router={router} />
          </QueryClientProvider>
        </ToastProvider>
      </UIMessagesProvider>
    </ThemeProvider>
  );
}
