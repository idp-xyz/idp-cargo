import { UserManager, WebStorageStateStore, type User, type UserManagerSettings } from 'oidc-client-ts';
import type { OIDCConfig } from './config';
import { clearSession, safeReturn, setSession } from './session';

// The identity platform's login (验收标准_阶段11_界面.md 十 11): the authorization code with PKCE for the UI's public
// client; the tokens in memory and this tab's sessionStorage; renewal with the refresh token only (no iframe: no silent
// renew by iframe, no session monitor); the callback at /auth/callback; signing out clears the local tokens.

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

function keep(user: User): void {
  setSession({ token: user.access_token, expiresAt: (user.expires_at ?? 0) * 1000, kind: 'oidc' });
}

async function renew(um: UserManager): Promise<void> {
  const user = await um.getUser();
  if (!user?.refresh_token) return; // no refresh token: the session ends and the login page comes back
  try {
    const next = await um.signinSilent(); // with a refresh token, a token request: no iframe
    if (next) keep(next);
  } catch {
    // the refresh was refused: the session ends at its time
  }
}

/** Starts the login: off to the identity platform, back at /auth/callback, then to returnTo. */
export async function oidcSignIn(cfg: OIDCConfig, returnTo: string): Promise<void> {
  await oidcManager(cfg).signinRedirect({ state: { returnTo: safeReturn(returnTo) } });
}

/** Ends the login at /auth/callback; returns where to go. */
export async function oidcFinish(cfg: OIDCConfig): Promise<string> {
  const user = await oidcManager(cfg).signinRedirectCallback();
  keep(user);
  return safeReturn((user.state as { returnTo?: unknown } | undefined)?.returnTo);
}

export async function oidcSignOut(cfg: OIDCConfig | null): Promise<void> {
  clearSession();
  if (cfg) await oidcManager(cfg).removeUser();
}
