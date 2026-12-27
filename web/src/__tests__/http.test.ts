import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { commandSpec, configureApi, etagValue, getJSON, prepareCommand, sendCommand } from '../api/http';
import { syncServerClock } from '../api/clock';
import { ApiError } from '../api/problem';

// 十 13–16, 23 and 十之三 M1: commands as the contract describes them (method, occurred_at, If-Match); one key per user
// action, the same key and the same bytes on every resend after a lost answer, a 502, 503 or 504; then RESULT_UNKNOWN;
// a 409 is not retried; no call without a session.

type Sent = { url: string; init: RequestInit };
let unauthorized = 0;
let sent: Sent[] = [];
let answers: Array<() => Response | Promise<Response>> = [];
let token: string | null = 'tok';
let login = 'L1';

function json(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });
}

beforeEach(() => {
  vi.useFakeTimers();
  sent = [];
  answers = [];
  token = 'tok';
  login = 'L1';
  vi.stubGlobal('fetch', (url: string, init: RequestInit) => {
    sent.push({ url, init });
    const next = answers.shift();
    if (!next) throw new Error('no answer left');
    return Promise.resolve(next());
  });
  configureApi({ session: () => (token ? { token, login } : null), onUnauthorized: () => unauthorized++ });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const header = (s: Sent, name: string) => new Headers(s.init.headers).get(name);

describe('commands as the contract describes them', () => {
  it('give occurred_at on the server clock to a command that takes it, and resend the same bytes and key', async () => {
    syncServerClock('2026-12-23T10:00:00Z', Date.parse('2026-12-23T10:00:30Z')); // the browser 30 s ahead
    vi.setSystemTime(Date.parse('2026-12-23T10:00:30Z'));
    const cmd = prepareCommand('POST', '/v1/consolidations', { consolidation_id: 'C-1' });
    expect(JSON.parse(cmd.body).occurred_at).toBe('2026-12-23T10:00:00.000Z');
    expect(cmd.ifMatch).toBeUndefined();
    answers = [
      () => json(503, { code: 'COMMIT_UNCERTAIN', status: 503 }, { 'Retry-After': '1' }),
      () => Promise.reject(new TypeError('network')),
      () => json(504, {}),
      () => json(201, { ok: true }, { ETag: '"1"' }),
    ];
    const p = sendCommand<{ ok: boolean }>(cmd);
    await vi.runAllTimersAsync();
    const r = await p;
    expect(r.data.ok).toBe(true);
    expect(sent).toHaveLength(4);
    expect(new Set(sent.map((s) => header(s, 'Idempotency-Key'))).size).toBe(1);
    expect(header(sent[0]!, 'Idempotency-Key')).toMatch(/^[A-Za-z0-9._:-]{1,128}$/);
    expect(new Set(sent.map((s) => s.init.body)).size).toBe(1);
    expect(sent.every((s) => s.init.method === 'POST' && header(s, 'Authorization') === 'Bearer tok')).toBe(true);
  });

  it('give no occurred_at to a command whose body does not take it, and require the revision it takes', () => {
    expect(commandSpec('POST', '/v1/parties/P-1/addresses')).toMatchObject({ occurredAt: false, ifMatch: true });
    expect(() => prepareCommand('POST', '/v1/parties/P-1/addresses', { address_id: 'A' })).toThrow(/If-Match/);
    const cmd = prepareCommand('POST', '/v1/parties/P-1/addresses', { address_id: 'A' }, '"4"');
    expect(JSON.parse(cmd.body)).toEqual({ address_id: 'A' });
    expect(cmd.ifMatch).toBe('"4"');
  });

  it('make the commands the contract does not describe as their handlers take them (十之三 N1), a PUT as a PUT', async () => {
    expect(() => prepareCommand('PUT', '/v1/rate-cards/RC-1/versions/2/entries', { entries: [] })).toThrow(/If-Match/);
    const cmd = prepareCommand('PUT', '/v1/rate-cards/RC-1/versions/2/entries', { entries: [] }, 7);
    expect(Object.keys(JSON.parse(cmd.body)).sort()).toEqual(['entries', 'occurred_at']);
    answers = [() => json(200, {})];
    await sendCommand(cmd);
    expect(sent[0]!.init.method).toBe('PUT');
    expect(header(sent[0]!, 'If-Match')).toBe('"7"');
    // FIN's cost review takes neither occurred_at nor If-Match; the evidence upload is no JSON command
    expect(JSON.parse(prepareCommand('POST', '/v1/fin/cost-review-requests', { job_id: 'J' }, 3).body)).toEqual({ job_id: 'J' });
    expect(prepareCommand('POST', '/v1/fin/cost-review-requests', {}, 3).ifMatch).toBeUndefined();
    expect(() => prepareCommand('POST', '/v1/evidence-files', {})).toThrow(/file/);
    expect(() => prepareCommand('POST', '/v1/nothing', {})).toThrow(/not a command/);
    expect(() => prepareCommand('PUT', '/v1/consolidations', {})).toThrow(/not a command/);
  });

  it('keep the body as it was prepared, whatever the caller does to its object later', () => {
    const lines = [{ n: 1 }];
    const cmd = prepareCommand('POST', '/v1/consolidations', { lines });
    lines.push({ n: 2 });
    expect(JSON.parse(cmd.body).lines).toEqual([{ n: 1 }]);
  });

  it('end as RESULT_UNKNOWN when a 502, 503, 504 or a lost answer outlasts the resends, never as refused', async () => {
    for (const answer of [() => json(504, {}), () => json(503, { code: 'UNAVAILABLE' }), () => json(502, {}), () => Promise.reject(new TypeError('network'))]) {
      sent = [];
      answers = [answer, answer, answer, answer];
      const p = sendCommand(prepareCommand('POST', '/v1/consolidations', {})).catch((e: unknown) => e);
      await vi.runAllTimersAsync();
      const err = (await p) as ApiError;
      expect(err).toBeInstanceOf(ApiError);
      expect(err.problem.code).toBe('RESULT_UNKNOWN');
      expect(sent).toHaveLength(4);
    }
  });

  it('do not retry a 409, and hand back its problem', async () => {
    answers = [() => json(409, { code: 'VERSION_CONFLICT', status: 409, detail: 'revision 3 is not 4' })];
    const err = await sendCommand(prepareCommand('POST', '/v1/parties/P-1/addresses', {}, 3)).catch((e: unknown) => e);
    expect((err as ApiError).problem.code).toBe('VERSION_CONFLICT');
    expect(sent).toHaveLength(1);
  });

  it('drop an answer that comes after the session changed: not recorded, no 401 for the next person (十之三 N4)', async () => {
    answers = [
      () => {
        login = 'L2'; // another sign-in while the call was on its way
        return json(401, { code: 'INVALID_TOKEN' });
      },
    ];
    const err = (await getJSON('/v1/me').catch((e: unknown) => e)) as ApiError;
    expect(err.problem.code).toBe('SESSION_CHANGED');
    expect(unauthorized).toBe(0);
  });

  it('are not sent again once the session is over or another person has signed in (V2.197)', async () => {
    for (const change of [() => { token = null; }, () => { login = 'L2'; }]) {
      for (const send of [() => sendCommand(prepareCommand('POST', '/v1/consolidations', {})), () => getJSON('/v1/a')]) {
        token = 'tok';
        login = 'L1';
        sent = [];
        unauthorized = 0;
        answers = [() => json(429, {}), () => json(401, {})];
        const p = send().catch((e: unknown) => e);
        await vi.advanceTimersByTimeAsync(500); // waiting before the resend
        change();
        await vi.runAllTimersAsync();
        expect(((await p) as ApiError).problem.code).toBe('SESSION_CHANGED');
        expect(sent).toHaveLength(1);
        expect(unauthorized).toBe(0);
      }
    }
  });

  it('are not sent without a session', async () => {
    token = null;
    const err = await sendCommand(prepareCommand('POST', '/v1/consolidations', {})).catch((e: unknown) => e);
    expect((err as ApiError).problem.status).toBe(401);
    expect(await getJSON('/v1/me').catch((e: unknown) => (e as ApiError).problem.status)).toBe(401);
    expect(sent).toHaveLength(0);
  });
});

describe('reads', () => {
  it('wait for Retry-After once on a 429', async () => {
    answers = [() => json(429, { code: 'RATE_LIMITED' }, { 'Retry-After': '2' }), () => json(200, { a: 1 }, { ETag: '"7"' })];
    const p = getJSON<{ a: number }>('/v1/a');
    await vi.advanceTimersByTimeAsync(1999);
    expect(sent).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    const r = await p;
    expect(r.data.a).toBe(1);
    expect(r.etag).toBe('"7"');
  });
});

describe('etagValue', () => {
  it('is a revision in quotes, as the API takes it (httpapi.go: If-Match "n")', () => {
    expect(etagValue('"5"')).toBe('"5"');
    expect(etagValue(5)).toBe('"5"');
    expect(etagValue('W/"5"')).toBe('"5"');
  });
});
