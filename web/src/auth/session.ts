import { serverOffsetMs } from '../api/clock';

// The signed-in session (验收标准_阶段11_界面.md 十 10–12, 十之三): the bearer token, when it ends (on the clock its end
// is reckoned on, see nowFor), whose it is and which sign-in it came from, kept in this tab's sessionStorage only (a new
// tab signs in again; nothing in localStorage or cookies). An ended session is no session. Whoever listens (App) clears
// what the tab holds of a person when another sign-in takes the tab or the session ends.

export type SessionKind = 'dev' | 'oidc';

export interface Session {
  token: string;
  /** ms since the epoch: on the server's clock for a development session, the browser's for the identity platform's (nowFor) */
  expiresAt: number;
  kind: SessionKind;
  /** whose session it is: "dev:<tenant>/<actor>" or "oidc:<issuer>#<subject>"; a renewal keeps it */
  principal: string;
  /** the sign-in this session came from: a new one at every sign-in (even the same person's), kept by a renewal */
  login: string;
}

const KEY = 'cargopai.session';
const listeners = new Set<() => void>();
let current: Session | null = read();

function read(): Session | null {
  try {
    const raw = sessionStorage.getItem(KEY);
    if (!raw) return null;
    const s = JSON.parse(raw) as Partial<Session>;
    if (typeof s.token !== 'string' || typeof s.expiresAt !== 'number' || typeof s.principal !== 'string' || typeof s.login !== 'string' ||
      (s.kind !== 'dev' && s.kind !== 'oidc')) return null;
    return { token: s.token, expiresAt: s.expiresAt, kind: s.kind, principal: s.principal, login: s.login };
  } catch {
    return null;
  }
}

function emit() {
  for (const l of listeners) l();
}

/** The server's time now, as this tab knows it (the offset comes from /v1/me and the login's answer). */
export function serverClockNow(): number {
  return Date.now() + serverOffsetMs();
}

/** The clock a session's end is on: the server's for a development session (its expires_at is the server's), the
 * browser's for the identity platform's (oidc-client-ts reckons expires_at on the browser's clock) (十之三 N2). */
export function nowFor(s: Pick<Session, 'kind'>): number {
  return s.kind === 'oidc' ? Date.now() : serverClockNow();
}

/** The session, or null when there is none or it has ended. */
export function getSession(now?: number): Session | null {
  return current && current.expiresAt > (now ?? nowFor(current)) ? current : null;
}

/** A new sign-in's id. */
export function newLogin(): string {
  return crypto.randomUUID();
}

export function setSession(s: Session): void {
  current = s;
  sessionStorage.setItem(KEY, JSON.stringify(s));
  emit();
}

export function clearSession(): void {
  current = null;
  sessionStorage.removeItem(KEY);
  emit();
}

export function subscribeSession(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

/** Calls onChange whenever another sign-in takes the tab (another person, or the same one signing in again, perhaps
 * with other roles) or the session ends; not on a renewal, which keeps the sign-in. */
export function onPersonChange(onChange: () => void): () => void {
  let login = getSession()?.login ?? null;
  return subscribeSession(() => {
    const next = getSession()?.login ?? null;
    if (next !== login) {
      login = next;
      onChange();
    }
  });
}

/** A path to return to after signing in: only a path of this origin ("/x", not "//host" or "https://..."). */
export function safeReturn(p: unknown): string {
  if (typeof p !== 'string' || !p.startsWith('/') || p.startsWith('//') || p.includes('\\') || p.startsWith('/login') || p.startsWith('/auth/')) return '/';
  return p;
}
