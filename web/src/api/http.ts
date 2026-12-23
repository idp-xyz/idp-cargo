import { ApiError, problemOf } from './problem';
import { serverNow } from './clock';
import { recordCall } from './calls';
import { commandSpecs, type CommandSpec } from './commands';
import { matchesTemplate } from './paths';

// Cargo's API as the UI calls it (验收标准_阶段11_界面.md 十 13–16, 十之三): a bearer token on every call, and no call
// without one; a command is made as the contract describes it (commands.ts: its method, whether its body takes
// occurred_at, whether it takes If-Match) and carries an Idempotency-Key that is one per user action, with its body
// serialized once, so that a resend after a lost answer, a 502, 503 or 504 sends the same key and the same bytes; If-Match
// comes from the ETag of the GET the contract names (x-revision-from). A 409 is the caller's to show, never retried.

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
  if (!tokenOf()) throw signedOut();
  let res = await call(path, { headers: headers({ Accept: 'application/json' }), signal });
  if (res.status === 429) {
    await sleep(retryAfterMs(res));
    res = await call(path, { headers: headers({ Accept: 'application/json' }), signal });
  }
  return settle<T>(res);
}

/** A command made once per user action: its key, body (serialized once, with occurred_at where the command takes it)
 * and If-Match stay as they are on every resend. Keep it to resend the same command after an unknown result. */
export interface PreparedCommand {
  readonly method: CommandSpec['method'];
  readonly path: string;
  readonly key: string;
  readonly body: string;
  readonly ifMatch?: string;
}

/** The contract's command for a method and a concrete path. */
export function commandSpec(method: CommandSpec['method'], path: string): CommandSpec | undefined {
  return commandSpecs.find((c) => c.method === method && matchesTemplate(path, c.path));
}

/** Prepares a command as the contract describes it: a new key; occurred_at from the server's clock when the command
 * takes it and the body has none; If-Match when the command takes it (then the revision is required). */
export function prepareCommand(
  method: CommandSpec['method'],
  path: string,
  body: Record<string, unknown>,
  revision?: string | number | null,
): PreparedCommand {
  const spec = commandSpec(method, path);
  if (!spec) throw new Error(`${method} ${path} is not a command of the API`);
  if (spec.ifMatch && (revision === undefined || revision === null)) throw new Error(`${method} ${spec.path} takes If-Match: give the revision`);
  const fixed = spec.occurredAt === true && !('occurred_at' in body) ? { occurred_at: serverNow(), ...body } : body;
  return Object.freeze({
    method,
    path,
    key: newKey(),
    body: JSON.stringify(fixed),
    ifMatch: spec.ifMatch ? etagValue(revision!) : undefined,
  });
}

/** The answers after which a command may or may not have been done: no answer, a gateway's 502 or 504, a 503. They
 * are resent with the same key and body (the server answers a done command again from its receipt). */
const uncertain = (status: number) => status === 502 || status === 503 || status === 504;

/** Sends a prepared command; a lost answer, a 502/503/504 or a 429 is resent as it is, 3 times at most. Still not
 * answered: ApiError RESULT_UNKNOWN (resend the same PreparedCommand after looking); a 409 is the caller's to show. */
export async function sendCommand<T>(cmd: PreparedCommand): Promise<Answer<T>> {
  if (!tokenOf()) throw signedOut();
  const init = (): RequestInit => ({
    method: cmd.method,
    headers: headers({
      'Content-Type': 'application/json',
      Accept: 'application/json',
      'Idempotency-Key': cmd.key,
      ...(cmd.ifMatch ? { 'If-Match': cmd.ifMatch } : {}),
    }),
    body: cmd.body,
  });
  for (let attempt = 0; ; attempt++) {
    let res: Response;
    try {
      res = await call(cmd.path, init());
    } catch {
      if (attempt >= 3) throw unknownResult(0);
      await sleep(500 * (attempt + 1));
      continue;
    }
    if ((uncertain(res.status) || res.status === 429) && attempt < 3) {
      await sleep(retryAfterMs(res));
      continue;
    }
    if ((res.status === 502 || res.status === 504) && attempt >= 3) throw unknownResult(res.status);
    return settle<T>(res);
  }
}

function unknownResult(status: number): ApiError {
  return new ApiError({ status, code: 'RESULT_UNKNOWN', detail: 'no answer from the server after the retries' });
}

/** A call with no session is not sent: the person was signed out (a 401, the end, signing out). */
function signedOut(): ApiError {
  return new ApiError({ status: 401, code: 'UNAUTHENTICATED', detail: 'signed out' });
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
