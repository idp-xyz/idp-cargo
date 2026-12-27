import { UserManager, WebStorageStateStore, type User, type UserManagerSettings } from 'oidc-client-ts';
import type { OIDCConfig } from './config';
import { clearSession, getSession, newLogin, safeReturn, setSession } from './session';

// The identity platform's login (验收标准_阶段11_界面.md 十 11, 十之三): the authorization code with PKCE for the UI's
// public client; the tokens in memory and this tab's sessionStorage; renewal with the refresh token only (no silent
// renew by iframe, no session monitor), armed at sign-in and again after a reload (resumeOidc); the callback at
// /auth/callback, redeemed once; signing out revokes the refresh token, ends the platform's session when it has an
// end-session endpoint, and clears the local tokens. A refresh token usually needs the scope offline_access.

let manager: UserManager | null = null;
let managerFor = '';

export function oidcSettings(cfg: OIDCConfig, origin: string = window.location.origin): UserManagerSettings {
  return {
    authority: cfg.issuer,
    client_id: cfg.client_id,
    redirect_uri: `${origin}/auth/callback`,
    post_logout_redirect_uri: `${origin}/login`,
    response_type: 'code',
    scope: cfg.scopes.join(' '),
    automaticSilentRenew: false,
    monitorSession: false,
    requestTimeoutInSeconds: 15, // an identity platform that does not answer is said, not waited for (V2.197)
    loadUserInfo: false,
    userStore: new WebStorageStateStore({ store: window.sessionStorage }),
    stateStore: new WebStorageStateStore({ store: window.sessionStorage }),
    extraQueryParams: cfg.audience ? { audience: cfg.audience } : undefined,
  };
}

export function oidcManager(cfg: OIDCConfig): UserManager {
  const key = `${cfg.issuer}|${cfg.client_id}`;
  if (!manager || managerFor !== key) {
    manager = new UserManager(oidcSettings(cfg));
    managerFor = key;
    const um = manager;
    um.events.addAccessTokenExpiring(() => void renew(um));
  }
  return manager;
}

export function principalOf(user: Pick<User, 'profile'>): string {
  return `oidc:${user.profile.iss ?? ''}#${user.profile.sub}`;
}

/** Keeps the user's token as the session of the sign-in it belongs to: a new one, or the one renewed. */
function keep(user: User, login: string): void {
  setSession({ token: user.access_token, expiresAt: (user.expires_at ?? 0) * 1000, kind: 'oidc', principal: principalOf(user), login });
}

/** Renews the access token with the refresh token; none, or refused: the session ends at its time. An answer that comes
 * after the sign-in it renews is over (signed out, refused) is dropped with what the library kept of it: it would bring
 * the person who left back to this tab (V2.197). */
export async function renew(um: UserManager): Promise<void> {
  const session = getSession();
  if (session?.kind !== 'oidc') return;
  const user = await um.getUser();
  if (!user?.refresh_token) return;
  try {
    const next = await um.signinSilent(); // with a refresh token, a token request: no iframe
    if (getSession()?.login === session.login) {
      if (next) keep(next, session.login);
      return;
    }
    if (next?.refresh_token) await um.revokeTokens(['refresh_token']).catch(() => undefined);
    forget('oidc.user:'); // not the state of a login begun meanwhile (the recheck's R3)
  } catch {
    // refused: the session ends at its time
  }
}

/** After a reload: loads the stored user into the manager, which arms the expiring event, so renewal goes on. Without a
 * session, tokens a sign-out left behind (it had gone to the platform before a late renewal was revoked) go. */
export async function resumeOidc(cfg: OIDCConfig): Promise<void> {
  if (getSession()?.kind !== 'oidc') {
    if (!finishing) forget('oidc.user:');
    return;
  }
  const user = await oidcManager(cfg).getUser();
  if (!user) clearSession();
}

/** Starts the login: off to the identity platform, back at /auth/callback, then to returnTo. askAgain has the platform
 * ask who it is although it still knows the last person: after the server refused their account, the same one would come
 * straight back (V2.197). */
export async function oidcSignIn(cfg: OIDCConfig, returnTo: string, askAgain = false): Promise<void> {
  await oidcManager(cfg).signinRedirect({ state: { returnTo: safeReturn(returnTo) }, ...(askAgain ? { prompt: 'login' } : {}) });
}

let finishing: { url: string; done: Promise<string> } | null = null;

/** Ends the login at /auth/callback, once per callback address (a second call gets the first's result); returns where
 * to go. */
export function oidcFinish(cfg: OIDCConfig, url: string = window.location.href): Promise<string> {
  if (finishing?.url === url) return finishing.done;
  const done = oidcManager(cfg)
    .signinRedirectCallback(url)
    .then((user) => {
      keep(user, newLogin());
      return safeReturn((user.state as { returnTo?: unknown } | undefined)?.returnTo);
    });
  finishing = { url, done };
  return done;
}

/** Why a login with the identity platform did not succeed, for the person and for whoever they ask (V2.197): the platform
 * cannot be reached, it refused (its error code, an OAuth word of a few letters: nothing else of its answer is shown),
 * the login is no longer this tab's, or something else. */
export type OidcFailure = { kind: 'unreachable' | 'stale' | 'other' } | { kind: 'refused'; code: string };

export function oidcFailure(err: unknown): OidcFailure {
  const code = (err as { error?: unknown } | null)?.error;
  if (typeof code === 'string' && /^[A-Za-z0-9_.-]{1,64}$/.test(code)) return { kind: 'refused', code };
  if (err instanceof TypeError || (err instanceof Error && err.name === 'ErrorTimeout')) return { kind: 'unreachable' };
  if (err instanceof Error && /^no (matching )?state /i.test(err.message)) return { kind: 'stale' };
  return { kind: 'other' };
}

/** The identity platform's records this tab keeps (the user with its refresh token, the login's state). */
export function forgetOidcUser(): void {
  forget('oidc.');
}

function forget(prefix: string): void {
  for (let i = sessionStorage.length - 1; i >= 0; i--) {
    const k = sessionStorage.key(i);
    if (k?.startsWith(prefix)) sessionStorage.removeItem(k);
  }
}

/** Signs out: the local session and tokens go; with the identity platform, the refresh token is revoked and, when the
 * platform has an end-session endpoint, its session ends too (the browser goes there and comes back to /login).
 * Returns whether the browser is on its way to the platform. */
export async function oidcSignOut(cfg: OIDCConfig | null): Promise<boolean> {
  const wasOidc = getSession()?.kind === 'oidc';
  clearSession();
  if (!cfg || !wasOidc) {
    forgetOidcUser();
    return false;
  }
  const um = oidcManager(cfg);
  const user = await um.getUser().catch(() => null);
  if (user?.refresh_token) await um.revokeTokens(['refresh_token']).catch(() => undefined);
  const meta = await um.metadataService.getMetadata().catch(() => null);
  if (user && meta?.end_session_endpoint) {
    try {
      await um.signoutRedirect({ id_token_hint: user.id_token });
      return true;
    } catch {
      // fall through: the local records go
    }
  }
  await um.removeUser().catch(() => undefined);
  forgetOidcUser();
  return false;
}
