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
    setSession({ token: 'a', expiresAt: far, kind: 'dev', principal: 'dev:t/a', login: 'L1' });
    queryClient.setQueryData(['me'], { actor_id: 'a' });
    call();
    setSession({ token: 'b', expiresAt: far, kind: 'dev', principal: 'dev:t/b', login: 'L2' });
    expect(queryClient.getQueryData(['me'])).toBeUndefined();
    expect(recentCalls()).toHaveLength(0);
  });

  it('drops them when the session ends (a 401, its end, signing out), and keeps them on a renewal', () => {
    setSession({ token: 'a', expiresAt: far, kind: 'oidc', principal: 'oidc:i#a', login: 'L1' });
    queryClient.setQueryData(['me'], { actor_id: 'a' });
    call();
    setSession({ token: 'a2', expiresAt: far + 1, kind: 'oidc', principal: 'oidc:i#a', login: 'L1' }); // renewed: the same sign-in
    expect(queryClient.getQueryData(['me'])).toEqual({ actor_id: 'a' });
    expect(recentCalls()).toHaveLength(1);
    clearSession();
    expect(queryClient.getQueryData(['me'])).toBeUndefined();
    expect(recentCalls()).toHaveLength(0);
  });

  it('drops them when the same person signs in again, perhaps with other roles (十之三 N3)', () => {
    setSession({ token: 'a', expiresAt: far, kind: 'dev', principal: 'dev:t/a', login: 'L1' });
    queryClient.setQueryData(['me'], { roles: ['ops'] });
    setSession({ token: 'a-admin', expiresAt: far, kind: 'dev', principal: 'dev:t/a', login: 'L2' });
    expect(queryClient.getQueryData(['me'])).toBeUndefined();
  });

  it('judges an identity platform session on the browser clock, which its end is reckoned on (十之三 N2)', () => {
    syncServerClock(new Date(Date.now() + 3_600_000).toISOString()); // the browser an hour slow
    setSession({ token: 'a', expiresAt: Date.now() + 600_000, kind: 'oidc', principal: 'oidc:i#a', login: 'L1' });
    expect(getSession()).not.toBeNull();
  });

  it('judges a development session on the server clock', () => {
    const serverNow = Date.parse('2026-12-23T08:00:00Z');
    vi.useFakeTimers({ now: serverNow + 9 * 3_600_000 }); // the browser's clock 9 hours ahead
    try {
      syncServerClock('2026-12-23T08:00:00Z');
      setSession({ token: 'a', expiresAt: serverNow + 8 * 3_600_000, kind: 'dev', principal: 'dev:t/a', login: 'L1' });
      expect(getSession()).not.toBeNull(); // by the browser's clock it would have ended an hour ago
      expect(getSession(serverNow + 8 * 3_600_000 + 1)).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});
