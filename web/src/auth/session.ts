import { serverOffsetMs } from '../api/clock';

// The signed-in session (验收标准_阶段11_界面.md 十 10–12, 十之三): the bearer token, when it ends (on the server's
// clock) and whose it is, kept in this tab's sessionStorage only (a new tab signs in again; nothing in localStorage or
// cookies). An ended session is no session. Whoever listens (App) clears what the tab holds of a person when the
// session's person changes or the session ends.

export type SessionKind = 'dev' | 'oidc';

export interface Session {
  token: string;
  /** ms since the epoch, on the server's clock */
  expiresAt: number;
  kind: SessionKind;
  /** whose session it is: "dev:<tenant>/<actor>" or "oidc:<issuer>#<subject>"; a renewal keeps it */
  principal: string;
}

const KEY = 'cargopai.session';
const listeners = new Set<() => void>();
let current: Session | null = read();

function read(): Session | null {
  try {
    const raw = sessionStorage.getItem(KEY);
    if (!raw) return null;
    const s = JSON.parse(raw) as Partial<Session>;
    if (typeof s.token !== 'string' || typeof s.expiresAt !== 'number' || typeof s.principal !== 'string' || (s.kind !== 'dev' && s.kind !== 'oidc')) return null;
    return { token: s.token, expiresAt: s.expiresAt, kind: s.kind, principal: s.principal };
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

/** The session, or null when there is none or it has ended. */
export function getSession(now: number = serverClockNow()): Session | null {
  return current && current.expiresAt > now ? current : null;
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

/** Calls onChange whenever the session's person changes or the session ends (not on a renewal of the same person's). */
export function onPersonChange(onChange: () => void): () => void {
  let person = getSession()?.principal ?? null;
  return subscribeSession(() => {
    const next = getSession()?.principal ?? null;
    if (next !== person) {
      person = next;
      onChange();
    }
  });
}

/** A path to return to after signing in: only a path of this origin ("/x", not "//host" or "https://..."). */
export function safeReturn(p: unknown): string {
  if (typeof p !== 'string' || !p.startsWith('/') || p.startsWith('//') || p.includes('\\') || p.startsWith('/login') || p.startsWith('/auth/')) return '/';
  return p;
}
