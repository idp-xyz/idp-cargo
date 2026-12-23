import { ApiError, problemOf } from './problem';
import { serverNow } from './clock';
import { recordCall } from './calls';

// Cargo's API as the UI calls it (验收标准_阶段11_界面.md 十 13–16): a bearer token on every call; a command carries an
// Idempotency-Key that is one per user action, with its body and occurred_at fixed once, so that a retry after a lost
// answer or a 503 COMMIT_UNCERTAIN resends the same key and the same body; a command that changes a resource at a
// revision carries If-Match from the ETag of the GET it names (x-revision-from). A 409 is the caller's to show, never
// retried silently.

let tokenOf: () => string | null = () => null;
let unauthorized: () => void = () => {};

/** Sets where the token comes from and what happens on a 401 (the session's). */
export function configureApi(opts: { token: () => string | null; onUnauthorized: () => void }): void {
  tokenOf = opts.token;
  unauthorized = opts.onUnauthorized;
}

export interface Answer<T> {
  data: T;
  etag: string | null;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** fetch, with the call recorded (method, path without the query, status, correlation id, time). */
async function call(path: string, init: RequestInit): Promise<Response> {
  const started = performance.now();
  const at = Date.now();
  const method = init.method ?? 'GET';
  const bare = path.split('?')[0] ?? path;
  try {
    const res = await fetch(path, init);
    recordCall({ at, method, path: bare, status: res.status, correlationId: res.headers.get('X-Correlation-ID'), ms: Math.round(performance.now() - started) });
    return res;
  } catch (err) {
    recordCall({ at, method, path: bare, status: 0, correlationId: null, ms: Math.round(performance.now() - started) });
    throw err;
  }
}

function headers(extra: Record<string, string> = {}): Headers {
  const h = new Headers(extra);
  const token = tokenOf();
  if (token) h.set('Authorization', `Bearer ${token}`);
  return h;
}

async function settle<T>(res: Response): Promise<Answer<T>> {
  if (res.status === 401) unauthorized();
  if (!res.ok) throw new ApiError(await problemOf(res));
  const data = res.status === 204 ? (undefined as T) : ((await res.json()) as T);
  return { data, etag: res.headers.get('ETag') };
}

/** GETs a path under the API; a 429 is waited out once by its Retry-After. */
export async function getJSON<T>(path: string, signal?: AbortSignal): Promise<Answer<T>> {
  let res = await call(path, { headers: headers({ Accept: 'application/json' }), signal });
  if (res.status === 429) {
    await sleep(retryAfterMs(res));
    res = await call(path, { headers: headers({ Accept: 'application/json' }), signal });
  }
  return settle<T>(res);
}

/** A command made once per user action: its key, body (with occurred_at) and If-Match stay as they are on a retry. */
export interface PreparedCommand {
  readonly path: string;
  readonly key: string;
  readonly body: Readonly<Record<string, unknown>>;
  readonly ifMatch?: string;
}

/** Prepares a command: a new key, occurred_at from the server's clock unless the body has one, the revision given. */
export function prepareCommand(path: string, body: Record<string, unknown>, revision?: string | number | null): PreparedCommand {
  const fixed = Object.freeze({ occurred_at: serverNow(), ...body });
  return Object.freeze({
    path,
    key: newKey(),
    body: fixed,
    ifMatch: revision === undefined || revision === null ? undefined : etagValue(revision),
  });
}

/** Sends a prepared command; a lost answer or a 503 COMMIT_UNCERTAIN is resent with the same key and body, 3 times at most. */
export async function sendCommand<T>(cmd: PreparedCommand): Promise<Answer<T>> {
  const init = (): RequestInit => ({
    method: 'POST',
    headers: headers({
      'Content-Type': 'application/json',
      Accept: 'application/json',
      'Idempotency-Key': cmd.key,
      ...(cmd.ifMatch ? { 'If-Match': cmd.ifMatch } : {}),
    }),
    body: JSON.stringify(cmd.body),
  });
  for (let attempt = 0; ; attempt++) {
    let res: Response;
    try {
      res = await call(cmd.path, init());
    } catch (err) {
      if (attempt >= 3) throw err;
      await sleep(500 * (attempt + 1));
      continue;
    }
    if ((res.status === 503 || res.status === 429) && attempt < 3) {
      await sleep(retryAfterMs(res));
      continue;
    }
    return settle<T>(res);
  }
}

/** An If-Match value as the API takes it, a revision in quotes ("3"): from the ETag it sent, or a bare revision. */
export function etagValue(revision: string | number): string {
  return `"${String(revision).replace(/^W\//, '').replace(/"/g, '')}"`;
}

function retryAfterMs(res: Response): number {
  const s = Number(res.headers.get('Retry-After'));
  return Number.isFinite(s) && s > 0 ? Math.min(s, 10) * 1000 : 1000;
}

/** A command id: 1–128 of [A-Za-z0-9._:-], as the API takes. */
export function newKey(): string {
  return `ui-${crypto.randomUUID()}`;
}
