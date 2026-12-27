import { ApiError, problemOf } from './problem';
import { serverNow } from './clock';
import { recordCall } from './calls';
import { commandSpecs, type CommandSpec } from './commands';
import { legacyCommands } from './legacy-commands';
import { matchesTemplate } from './paths';

// Cargo's API as the UI calls it (验收标准_阶段11_界面.md 十 13–16, 十之三): a bearer token on every call, and no call
// without one; a command is made as the contract describes it (commands.ts: its method, whether its body takes
// occurred_at, whether it takes If-Match) and carries an Idempotency-Key that is one per user action, with its body
// serialized once, so that a resend after a lost answer, a 502, 503 or 504 sends the same key and the same bytes; If-Match
// comes from the ETag of the GET the contract names (x-revision-from). A 409 is the caller's to show, never retried.

/** The session a call is made in: its token, and the id of the sign-in it belongs to. */
export interface CallSession {
  token: string;
  login: string;
}

let sessionOf: () => CallSession | null = () => null;
let unauthorized: () => void = () => {};
const tokenOf = () => sessionOf()?.token ?? null;

/** Sets where the session comes from and what happens on a 401 (the session's). */
export function configureApi(opts: { session: () => CallSession | null; onUnauthorized: () => void }): void {
  sessionOf = opts.session;
  unauthorized = opts.onUnauthorized;
}

export interface Answer<T> {
  data: T;
  etag: string | null;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** fetch, with the call recorded (method, path without the query, status, correlation id, time). An answer that comes
 * after the session changed (another sign-in, a sign-out) belongs to no one here: it is dropped, neither recorded nor
 * acted on (no 401 signs the next person out), as ApiError SESSION_CHANGED (十之三 N4). */
async function call(path: string, init: RequestInit): Promise<Response> {
  const started = performance.now();
  const at = Date.now();
  const method = init.method ?? 'GET';
  const bare = path.split('?')[0] ?? path;
  const login = sessionOf()?.login;
  const token = tokenOf();
  let res: Response;
  try {
    res = await fetch(path, init);
  } catch (err) {
    if (sessionOf()?.login !== login) throw sessionChanged();
    recordCall({ at, method, path: bare, status: 0, correlationId: null, ms: Math.round(performance.now() - started) });
    throw err;
  }
  if (sessionOf()?.login !== login) throw sessionChanged();
  recordCall({ at, method, path: bare, status: res.status, correlationId: res.headers.get('X-Correlation-ID'), ms: Math.round(performance.now() - started) });
  // not of a token renewed since: the new one may well be good; nor of a call without one (V2.197)
  if (res.status === 401 && token !== null && tokenOf() === token) unauthorized();
  return res;
}

function sessionChanged(): ApiError {
  return new ApiError({ status: 0, code: 'SESSION_CHANGED', detail: 'the session changed while the call was on its way' });
}

/** The sign-in a request is made in, checked before each resend: a resend goes out in no one else's, nor in none (V2.197). */
function sameLogin(): () => void {
  const login = sessionOf()?.login;
  return () => {
    if (!tokenOf() || sessionOf()?.login !== login) throw sessionChanged();
  };
}

function headers(extra: Record<string, string> = {}): Headers {
  const h = new Headers(extra);
  const token = tokenOf();
  if (token) h.set('Authorization', `Bearer ${token}`);
  return h;
}

async function settle<T>(res: Response): Promise<Answer<T>> {
  if (!res.ok) throw new ApiError(await problemOf(res));
  const data = res.status === 204 ? (undefined as T) : ((await res.json()) as T);
  return { data, etag: res.headers.get('ETag') };
}

/** GETs a path under the API; a 429 is waited out once by its Retry-After. */
export async function getJSON<T>(path: string, signal?: AbortSignal): Promise<Answer<T>> {
  if (!tokenOf()) throw signedOut();
  const still = sameLogin();
  let res = await call(path, { headers: headers({ Accept: 'application/json' }), signal });
  if (res.status === 429) {
    await sleep(retryAfterMs(res));
    still();
    res = await call(path, { headers: headers({ Accept: 'application/json' }), signal });
  }
  return settle<T>(res);
}

/** An evidence file as the platform registered it (POST /v1/evidence-files). */
export interface EvidenceFile {
  storage_id: string;
  module: string;
  sha256: string;
  media_type: string;
  size_bytes: number;
  uploaded_by: string;
  uploaded_at: string;
}

/** The media types the evidence store takes: PDF, e-mail, PNG, JPEG. */
export const evidenceMediaTypes = ['application/pdf', 'message/rfc822', 'image/png', 'image/jpeg'];

/** Uploads a file as a module's evidence (V2.182: BOOK's carrier answers). The store keeps a file by its content: the
 * same bytes uploaded again answer the file already stored, so a resend after a lost answer is harmless. */
export async function uploadEvidence(module: string, file: Blob, mediaType: string): Promise<EvidenceFile> {
  if (!tokenOf()) throw signedOut();
  const res = await call(`/v1/evidence-files?module=${encodeURIComponent(module)}`, {
    method: 'POST',
    headers: headers({ 'Content-Type': mediaType, Accept: 'application/json' }),
    body: file,
  });
  return (await settle<EvidenceFile>(res)).data;
}

/** The bytes of a registered evidence file and its name, as whoever reads its module may have it (V2.192). */
export async function fetchEvidence(storageId: string): Promise<{ blob: Blob; name: string }> {
  if (!tokenOf()) throw signedOut();
  const res = await call(`/v1/evidence-files/${encodeURIComponent(storageId)}`, { headers: headers({}) });
  if (!res.ok) throw new ApiError(await problemOf(res));
  const named = /filename="?([^";]+)"?/.exec(res.headers.get('Content-Disposition') ?? '')?.[1];
  return { blob: await res.blob(), name: named ?? storageId };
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

/** What the client must know of a command: whether its body takes occurred_at and whether it takes If-Match. */
export interface KnownCommand {
  method: CommandSpec['method'];
  path: string;
  occurredAt: boolean;
  ifMatch: boolean;
  upload?: boolean;
}

/** The command for a method and a concrete path: from the contract, or, for one the contract does not describe, from
 * the table read from its handler (legacy-commands.ts); undefined when the API has no such command. */
export function commandSpec(method: CommandSpec['method'], path: string): KnownCommand | undefined {
  const c = commandSpecs.find((x) => x.method === method && matchesTemplate(path, x.path));
  if (!c) return undefined;
  if (c.occurredAt !== null) return { ...c, occurredAt: c.occurredAt };
  const l = legacyCommands.find((x) => x.method === method && x.path === c.path);
  return l ? { ...l } : undefined;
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
  if (spec.upload) throw new Error(`${method} ${spec.path} takes a file, not a JSON body`);
  if (spec.ifMatch && (revision === undefined || revision === null)) throw new Error(`${method} ${spec.path} takes If-Match: give the revision`);
  const fixed = spec.occurredAt && !('occurred_at' in body) ? { occurred_at: serverNow(), ...body } : body;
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
  const still = sameLogin();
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
    } catch (err) {
      if (err instanceof ApiError) throw err; // the session changed
      if (attempt >= 3) throw unknownResult(0);
      await sleep(500 * (attempt + 1));
      still();
      continue;
    }
    if ((uncertain(res.status) || res.status === 429) && attempt < 3) {
      await sleep(retryAfterMs(res));
      still();
      continue;
    }
    if (uncertain(res.status)) throw unknownResult(res.status, (await problemOf(res)).correlationId);
    return settle<T>(res);
  }
}

function unknownResult(status: number, correlationId?: string): ApiError {
  return new ApiError({ status, code: 'RESULT_UNKNOWN', detail: 'no answer that says whether it was done, after the resends', correlationId });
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
