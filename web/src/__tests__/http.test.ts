import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { configureApi, etagValue, getJSON, prepareCommand, sendCommand } from '../api/http';
import { syncServerClock } from '../api/clock';
import { ApiError } from '../api/problem';

// 十 13–16, 23: one key per user action, the same key and body on every retry; If-Match from the ETag; a 409 is not
// retried; a 429 waits for Retry-After.

type Sent = { url: string; init: RequestInit };
let sent: Sent[] = [];
let answers: Array<() => Response | Promise<Response>> = [];

function json(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });
}

beforeEach(() => {
  vi.useFakeTimers();
  sent = [];
  answers = [];
  vi.stubGlobal('fetch', (url: string, init: RequestInit) => {
    sent.push({ url, init });
    const next = answers.shift();
    if (!next) throw new Error('no answer left');
    return Promise.resolve(next());
  });
  configureApi({ token: () => 'tok', onUnauthorized: () => {} });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const header = (s: Sent, name: string) => new Headers(s.init.headers).get(name);

describe('commands', () => {
  it('fix the key, the body and occurred_at once, and resend them as they are after a 503 and a lost answer', async () => {
    syncServerClock('2026-12-23T10:00:00Z', Date.parse('2026-12-23T10:00:30Z')); // the browser 30 s ahead
    vi.setSystemTime(Date.parse('2026-12-23T10:00:30Z'));
    const cmd = prepareCommand('/v1/things', { note: 'x' }, 3);
    expect(cmd.body.occurred_at).toBe('2026-12-23T10:00:00.000Z');
    answers = [
      () => json(503, { code: 'COMMIT_UNCERTAIN', status: 503 }, { 'Retry-After': '1' }),
      () => Promise.reject(new TypeError('network')),
      () => json(201, { ok: true }, { ETag: '"4"' }),
    ];
    const p = sendCommand<{ ok: boolean }>(cmd);
    await vi.runAllTimersAsync();
    const r = await p;
    expect(r.data.ok).toBe(true);
    expect(r.etag).toBe('"4"');
    expect(sent).toHaveLength(3);
    const keys = sent.map((s) => header(s, 'Idempotency-Key'));
    expect(new Set(keys).size).toBe(1);
    expect(keys[0]).toMatch(/^[A-Za-z0-9._:-]{1,128}$/);
    expect(new Set(sent.map((s) => s.init.body)).size).toBe(1);
    expect(sent.every((s) => header(s, 'If-Match') === '"3"')).toBe(true);
    expect(sent.every((s) => header(s, 'Authorization') === 'Bearer tok')).toBe(true);
  });

  it('give two user actions two keys', () => {
    expect(prepareCommand('/v1/x', {}).key).not.toBe(prepareCommand('/v1/x', {}).key);
  });

  it('do not retry a 409, and hand back its problem', async () => {
    answers = [() => json(409, { code: 'VERSION_CONFLICT', status: 409, detail: 'revision 3 is not 4' })];
    const err = await sendCommand(prepareCommand('/v1/x', {}, '"3"')).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).problem.code).toBe('VERSION_CONFLICT');
    expect(sent).toHaveLength(1);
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
