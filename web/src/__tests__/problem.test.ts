import { readdirSync, readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { messageOf, problemOf } from '../api/problem';
import { zhCN } from '../i18n/zh-CN';

// 十 16, 23: a refusal reads in Chinese by its code; an unknown code reads "操作被拒绝" with its original kept.
describe('problems', () => {
  it('read in Chinese by code, 403 as no permission, an unknown code as refused', () => {
    expect(messageOf({ status: 409, code: 'VERSION_CONFLICT' })).toEqual({ text: zhCN.errors.VERSION_CONFLICT, known: true });
    expect(messageOf({ status: 403, code: 'SOMETHING_NEW' }).text).toBe(zhCN.errors.FORBIDDEN);
    expect(messageOf({ status: 422, code: 'SOMETHING_NEW' })).toEqual({ text: '操作被拒绝', known: false });
  });

  it('names what exactly stands in a fapiao’s way, from the detail of FIN_NOT_FAPIAOABLE (V2.190)', () => {
    const refused = (detail?: string) => messageOf({ status: 422, code: 'FIN_NOT_FAPIAOABLE', detail }).text;
    expect(refused('fin: FIN_NOT_FAPIAOABLE: note DN-1: FIN_FAPIAO_SPECIAL_EXEMPT: an exempt line')).toBe(zhCN.errors.FIN_FAPIAO_SPECIAL_EXEMPT);
    expect(refused('fin: FIN_NOT_FAPIAOABLE: FIN_FAPIAO_SOMETHING_NEW')).toBe(zhCN.errors.FIN_NOT_FAPIAOABLE);
    expect(refused()).toBe(zhCN.errors.FIN_NOT_FAPIAOABLE);
  });

  it('names the rate that is missing, from the detail of FIN_RATE_MISSING (V2.190’s review, L5)', () => {
    const refused = (detail?: string) => messageOf({ status: 422, code: 'FIN_RATE_MISSING', detail }).text;
    expect(refused('fin: FIN_RATE_MISSING: no exchange rate: INVOICE USD to CNY at 2026-12-24')).toBe('没有生效的开单汇率能把 USD 折成 CNY：先由财务登记这一种汇率');
    expect(refused('fin: FIN_RATE_MISSING: no exchange rate')).toBe(zhCN.errors.FIN_RATE_MISSING);
    expect(refused()).toBe(zhCN.errors.FIN_RATE_MISSING);
  });

  it('keep the code, the detail and the correlation id of the answer', async () => {
    const res = new Response(JSON.stringify({ code: 'NOT_FOUND', status: 404, detail: 'no shipment S-1', correlation_id: 'c-1' }), { status: 404 });
    expect(await problemOf(res)).toEqual({ status: 404, code: 'NOT_FOUND', title: undefined, detail: 'no shipment S-1', correlationId: 'c-1' });
    const bare = new Response('oops', { status: 502, headers: { 'X-Correlation-ID': 'c-2' } });
    expect(await problemOf(bare)).toMatchObject({ status: 502, code: 'HTTP_502', correlationId: 'c-2' });
  });

  it('have Chinese for every code the API answers with (read from the Go source)', () => {
    const codes = new Set<string>();
    const files = readdirSync('../internal', { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'));
    for (const f of files) {
      const src = readFileSync(`../internal/${f}`, 'utf8');
      for (const m of src.matchAll(/WriteProblem\([\s\S]{0,160}?"([A-Z][A-Z_]{2,})"/g)) codes.add(m[1]!);
      // the bearer check's refusals (transport/http/server.go: failed("NO_BEARER_TOKEN", ...))
      if (f.endsWith('transport/http/server.go')) for (const m of src.matchAll(/\bfailed\("([A-Z][A-Z_]{2,})"/g)) codes.add(m[1]!);
    }
    expect(codes.size).toBeGreaterThan(20);
    const missing = [...codes].filter((c) => !(c in zhCN.errors));
    expect(missing).toEqual([]);
  });

  // V2.180 brings ORG's and RATE's screens (十一 3), V2.181 COM's and FUL's (十二 2), V2.182 PHY's and BOOK's (十三 3), V2.183
  // AIR's and SEA's (十四 2); a code
  // is a sentinel's, after "<context>: " or "<context> application: " (httpapi.businessCode).
  it('have Chinese for every code of ORG, RATE, COM, FUL, PHY, BOOK, AIR, SEA, DOC (V2.186), EVT (V2.187), FIN (V2.190), CUS (V2.192) and the persons’ requests (V2.196)', () => {
    const codes = new Set<string>();
    for (const dir of ['../internal/contexts/org', '../internal/contexts/rate', '../internal/contexts/com', '../internal/contexts/ful', '../internal/contexts/phy', '../internal/contexts/book', '../internal/contexts/air', '../internal/contexts/sea', '../internal/contexts/doc', '../internal/contexts/evt', '../internal/contexts/fin', '../internal/contexts/cus']) {
      const files = readdirSync(dir, { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'));
      for (const f of files) {
        for (const m of readFileSync(`${dir}/${f}`, 'utf8').matchAll(/(?:errors\.New|fmt\.Errorf)\("(?:org|rate|com|ful|phy|book|air|sea|doc|evt|fin|cus)(?: application)?: ([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+): /g)) codes.add(m[1]!);
        // CUS names a refusal's own code apart from its kind (domain.Refuse, V2.192); CUS_NO_ is completed with what is missing
        for (const m of readFileSync(`${dir}/${f}`, 'utf8').matchAll(/Refuse\([^"]*"(CUS_[A-Z0-9_]+)"/g)) for (const code of m[1] === 'CUS_NO_' ? ['CUS_NO_FILER', 'CUS_NO_BROKER', 'CUS_NO_EXPORTER'] : [m[1]!]) codes.add(code);
      }
    }
    // the persons' requests, which no context owns (bootstrap, V2.196)
    for (const m of readFileSync('../internal/bootstrap/personal_data.go', 'utf8').matchAll(/errors\.New\("privacy: ([A-Z][A-Z0-9_]+): /g)) codes.add(m[1]!);
    expect(codes.has('PRIVACY_REQUEST_UNCHOSEN')).toBe(true);
    // the settings ledgers' kinds, each a sentinel whose text is the code (V2.194)
    for (const f of ['ledger.go', 'review.go']) for (const m of readFileSync(`../internal/foundation/settings/${f}`, 'utf8').matchAll(/kind = "(SETTINGS_[A-Z_]+)"/g)) codes.add(m[1]!);
    expect(codes.has('SETTINGS_SAME_ACTOR') && codes.has('SETTINGS_ALREADY_REVIEWED')).toBe(true);
    expect(codes.has('CUS_NO_DRAFT') && codes.has('CUS_NO_EXPORTER')).toBe(true);
    expect(codes.size).toBeGreaterThan(300);
    expect([...codes].filter((c) => !(c in zhCN.errors))).toEqual([]);
  });
});
