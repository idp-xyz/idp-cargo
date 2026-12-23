import { beforeEach, describe, expect, it, vi } from 'vitest';
import { queryClient } from '../App';
import { recentCalls, recordCall } from '../api/calls';
import { syncServerClock } from '../api/clock';
import { clearSession, getSession, setSession } from '../auth/session';

// 十之三 H1, L8: what the tab holds of a person goes when the session's person changes or the session ends; a renewal
// of the same person's session keeps it; the session's end is judged on the server's clock.

const call = () => recordCall({ at: 1, method: 'GET', path: '/v1/consolidations/C-1/workbench', status: 200, correlationId: 'c', ms: 3 });
const far = Date.now() + 3_600_000;

describe('the session and what the tab holds', () => {
  beforeEach(() => {
    syncServerClock(new Date().toISOString());
    clearSession();
  });

  it('drops the cached reads and the call log when another person signs in', () => {
    setSession({ token: 'a', expiresAt: far, kind: 'dev', principal: 'dev:t/a' });
    queryClient.setQueryData(['me'], { actor_id: 'a' });
    call();
    setSession({ token: 'b', expiresAt: far, kind: 'dev', principal: 'dev:t/b' });
    expect(queryClient.getQueryData(['me'])).toBeUndefined();
    expect(recentCalls()).toHaveLength(0);
  });

  it('drops them when the session ends (a 401, its end, signing out), and keeps them on a renewal', () => {
    setSession({ token: 'a', expiresAt: far, kind: 'oidc', principal: 'oidc:i#a' });
    queryClient.setQueryData(['me'], { actor_id: 'a' });
    call();
    setSession({ token: 'a2', expiresAt: far + 1, kind: 'oidc', principal: 'oidc:i#a' }); // renewed: the same person
    expect(queryClient.getQueryData(['me'])).toEqual({ actor_id: 'a' });
    expect(recentCalls()).toHaveLength(1);
    clearSession();
    expect(queryClient.getQueryData(['me'])).toBeUndefined();
    expect(recentCalls()).toHaveLength(0);
  });

  it('judges the end on the server clock', () => {
    const serverNow = Date.parse('2026-12-23T08:00:00Z');
    vi.useFakeTimers({ now: serverNow + 9 * 3_600_000 }); // the browser's clock 9 hours ahead
    try {
      syncServerClock('2026-12-23T08:00:00Z');
      setSession({ token: 'a', expiresAt: serverNow + 8 * 3_600_000, kind: 'dev', principal: 'dev:t/a' });
      expect(getSession()).not.toBeNull(); // by the browser's clock it would have ended an hour ago
      expect(getSession(serverNow + 8 * 3_600_000 + 1)).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});
