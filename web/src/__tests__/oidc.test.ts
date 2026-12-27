import { beforeEach, describe, expect, it, vi } from 'vitest';

// 十之三 M2, L5, L6: renewal goes on after a reload; the callback is redeemed once; signing out revokes the refresh
// token, ends the platform's session when it can, and leaves no token behind. oidc-client-ts is replaced by a fake.

const fake = vi.hoisted(() => ({
  user: null as null | { access_token: string; refresh_token?: string; id_token?: string; expires_at: number; profile: { iss: string; sub: string }; state?: unknown },
  expiring: [] as Array<() => void>,
  calls: [] as string[],
  endSession: true,
}));

vi.mock('oidc-client-ts', () => {
  class UserManager {
    events = { addAccessTokenExpiring: (fn: () => void) => fake.expiring.push(fn) };
    metadataService = { getMetadata: async () => (fake.endSession ? { end_session_endpoint: 'https://id.example/logout' } : {}) };
    async getUser() {
      fake.calls.push('getUser');
      return fake.user;
    }
    async signinSilent() {
      fake.calls.push('signinSilent');
      return { ...fake.user!, access_token: 'renewed', expires_at: fake.user!.expires_at + 600 };
    }
    async signinRedirectCallback() {
      fake.calls.push('callback');
      return { ...fake.user!, state: { returnTo: '/raw?get=/v1/x' } };
    }
    async revokeTokens() {
      fake.calls.push('revoke');
    }
    async signoutRedirect() {
      fake.calls.push('signoutRedirect');
    }
    async removeUser() {
      fake.calls.push('removeUser');
    }
  }
  class WebStorageStateStore {}
  return { UserManager, WebStorageStateStore };
});

const cfg = { issuer: 'https://id.example', client_id: 'cargo-ui', audience: 'cargo', scopes: ['openid', 'offline_access'] };
const user = { access_token: 'at', refresh_token: 'rt', id_token: 'it', expires_at: Math.floor(Date.now() / 1000) + 300, profile: { iss: 'https://id.example', sub: 'u1' } };

beforeEach(() => {
  vi.resetModules();
  fake.user = { ...user };
  fake.expiring = [];
  fake.calls = [];
  fake.endSession = true;
  sessionStorage.clear();
});

describe('the identity platform', () => {
  it('goes on renewing after a reload, with the refresh token, for the same person', async () => {
    const session = await import('../auth/session');
    session.setSession({ token: 'at', expiresAt: user.expires_at * 1000, kind: 'oidc', principal: 'oidc:https://id.example#u1', login: 'L1' });
    const oidc = await import('../auth/oidc'); // a fresh module, as after a reload
    await oidc.resumeOidc(cfg);
    expect(fake.calls).toContain('getUser');
    expect(fake.expiring).toHaveLength(1);
    fake.expiring[0]!();
    await vi.waitFor(() => expect(session.getSession()?.token).toBe('renewed'));
    expect(session.getSession()?.principal).toBe('oidc:https://id.example#u1');
    expect(session.getSession()?.login).toBe('L1'); // a renewal keeps the sign-in
  });

  it('drops a renewal that comes back after the person has signed out: nobody is signed in by it', async () => {
    const session = await import('../auth/session');
    session.setSession({ token: 'at', expiresAt: user.expires_at * 1000, kind: 'oidc', principal: 'oidc:https://id.example#u1', login: 'L1' });
    const oidc = await import('../auth/oidc');
    let answer = () => {};
    const um = oidc.oidcManager(cfg);
    um.signinSilent = () => new Promise((done) => { answer = () => {
      sessionStorage.setItem('oidc.user:https://id.example:cargo-ui', '{"refresh_token":"rt2"}'); // as the library stores it
      done({ ...user, access_token: 'renewed' } as never);
    }; });
    const renewal = oidc.renew(um);
    await vi.waitFor(() => expect(fake.calls).toContain('getUser'));
    await Promise.resolve();
    session.clearSession();
    sessionStorage.setItem('oidc.s1', '{"code_verifier":"v"}'); // the next login, begun before the renewal answers
    answer();
    await renewal;
    expect(session.getSession()).toBeNull();
    expect(fake.calls).toContain('revoke');
    expect(Object.keys(sessionStorage)).toEqual(['oidc.s1']);
  });

  it('drops tokens a sign-out left behind once the app starts without a session, and nothing of a login under way', async () => {
    const oidc = await import('../auth/oidc');
    sessionStorage.setItem('oidc.user:https://id.example:cargo-ui', '{"refresh_token":"rt2"}');
    sessionStorage.setItem('oidc.s1', '{}');
    await oidc.resumeOidc(cfg);
    expect(Object.keys(sessionStorage)).toEqual(['oidc.s1']);
    expect(fake.calls).toEqual([]);
  });

  it('redeems the callback once, however often it is asked', async () => {
    const oidc = await import('../auth/oidc');
    const url = 'http://localhost/auth/callback?code=c&state=s';
    const [a, b] = await Promise.all([oidc.oidcFinish(cfg, url), oidc.oidcFinish(cfg, url)]);
    expect(a).toBe('/raw?get=/v1/x');
    expect(b).toBe(a);
    expect(fake.calls.filter((c) => c === 'callback')).toHaveLength(1);
  });

  it('signs out: the refresh token revoked, the platform session ended, nothing left in the tab', async () => {
    const session = await import('../auth/session');
    const oidc = await import('../auth/oidc');
    session.setSession({ token: 'at', expiresAt: user.expires_at * 1000, kind: 'oidc', principal: 'oidc:https://id.example#u1', login: 'L1' });
    sessionStorage.setItem('oidc.user:https://id.example:cargo-ui', '{"refresh_token":"rt"}');
    expect(await oidc.oidcSignOut(cfg)).toBe(true);
    expect(fake.calls).toEqual(expect.arrayContaining(['revoke', 'signoutRedirect']));
    expect(session.getSession()).toBeNull();
    fake.endSession = false;
    session.setSession({ token: 'at', expiresAt: user.expires_at * 1000, kind: 'oidc', principal: 'oidc:https://id.example#u1', login: 'L1' });
    expect(await oidc.oidcSignOut(cfg)).toBe(false);
    expect(fake.calls).toContain('removeUser');
    expect(Object.keys(sessionStorage).filter((k) => k.startsWith('oidc.') || k === 'cargopai.session')).toEqual([]);
  });

  it('leaves no refresh token behind when the session ends without signing out', async () => {
    const oidc = await import('../auth/oidc');
    sessionStorage.setItem('oidc.user:https://id.example:cargo-ui', '{"refresh_token":"rt"}');
    sessionStorage.setItem('oidc.abc', '{}');
    oidc.forgetOidcUser();
    expect(sessionStorage.length).toBe(0);
  });
});
