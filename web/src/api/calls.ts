// The last API calls of this tab, for the bottom panel (technical details for support): method, path, status, the
// correlation id and how long it took. Bodies and tokens are never kept.

export interface Call {
  at: number;
  method: string;
  path: string;
  status: number; // 0: no answer
  correlationId: string | null;
  ms: number;
}

const max = 50;
let calls: Call[] = [];
const listeners = new Set<() => void>();

export function recordCall(c: Call): void {
  calls = [c, ...calls].slice(0, max);
  for (const l of listeners) l();
}

export function recentCalls(): readonly Call[] {
  return calls;
}

/** Forgets the calls: they were another person's (the session's person changed or it ended). */
export function clearCalls(): void {
  calls = [];
  for (const l of listeners) l();
}

export function subscribeCalls(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}
