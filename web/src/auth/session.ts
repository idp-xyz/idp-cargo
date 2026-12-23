// The signed-in session (验收标准_阶段11_界面.md 十 10–12): the bearer token and when it ends, kept in this tab's
// sessionStorage only (a new tab signs in again; nothing in localStorage or cookies). An expired session is no session.

export type SessionKind = 'dev' | 'oidc';

export interface Session {
  token: string;
  expiresAt: number; // ms since the epoch
  kind: SessionKind;
}

const KEY = 'cargopai.session';
const listeners = new Set<() => void>();
let current: Session | null = read();

function read(): Session | null {
  try {
    const raw = sessionStorage.getItem(KEY);
    if (!raw) return null;
    const s = JSON.parse(raw) as Partial<Session>;
    if (typeof s.token !== 'string' || typeof s.expiresAt !== 'number' || (s.kind !== 'dev' && s.kind !== 'oidc')) return null;
    return { token: s.token, expiresAt: s.expiresAt, kind: s.kind };
  } catch {
    return null;
  }
}

function emit() {
  for (const l of listeners) l();
}

/** The session, or null when there is none or it has ended. */
export function getSession(now: number = Date.now()): Session | null {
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

/** A path to return to after signing in: only a path of this origin ("/x", not "//host" or "https://..."). */
export function safeReturn(p: unknown): string {
  if (typeof p !== 'string' || !p.startsWith('/') || p.startsWith('//') || p.includes('\\') || p.startsWith('/login') || p.startsWith('/auth/')) return '/';
  return p;
}
