import { describe, expect, it } from 'vitest';
import type { Enumerations, ToDo } from '../api/queries';
import { handledAt, figures, filterToDos, isPartial, listName, notices, rolesFor, toDosCSV } from '../pages/todos/model';

const enums: Enumerations = {
  items: [
    { field: 'to_do.module', values: [{ value: 'PHY', zh: '实物' }, { value: 'FIN', zh: '财务' }] },
    { field: 'to_do.kind', values: [{ value: 'SHORT', zh: '短少' }] },
    { field: 'to_do.severity', values: [{ value: 'HIGH', zh: '高' }] },
  ],
};
const items: ToDo[] = [
  { module: 'PHY', kind: 'SHORT', severity: 'HIGH', blocking: true, due_passed: false, consolidation_id: 'C-1', shipments: ['S-1', 'S-2'], why: '少 2 件' },
  { module: 'FIN', kind: 'CREDIT_HOLD', severity: 'MEDIUM', blocking: false, due_passed: true, shipment_id: 'S-3' },
];

describe('to-dos (十 18–20)', () => {
  it('switch among the person’s to-do roles', () => {
    expect(rolesFor({ roles: ['finance-manager', 'ops', 'admin', 'finance'] })).toEqual(['finance', 'ops']);
    expect(rolesFor({ roles: ['admin'] })).toEqual([]);
  });
  it('count the blocking, the overdue and the high, and filter by them', () => {
    expect(figures(items)).toEqual({ blocking: 1, due: 1, high: 1 });
    expect(filterToDos(items, { blocking: true }).map((t) => t.shipment_id ?? t.consolidation_id)).toEqual(['C-1']);
    expect(filterToDos(items, { due: true, module: 'FIN' })).toHaveLength(1);
    expect(filterToDos(items, { severity: 'HIGH', module: 'FIN' })).toHaveLength(0);
  });
  it('say in Chinese what was left out, failed or cut', () => {
    const n = notices({ omitted: ['FIN', 'FIN:ReadProfit', 'AIR'], unavailable: ['PHY'], truncated: ['PHY discrepancies'] }, enums);
    expect(n).toEqual({ omitted: ['财务', '财务（金额）', '空运'], unavailable: ['实物'], truncated: ['差异'] });
  });
  it('take an answer with a module unanswered or a list cut as partial, and name the cut lists in Chinese (十之三 M4, L3)', () => {
    expect(isPartial({ unavailable: ['BOOK'] })).toBe(true);
    expect(isPartial({ truncated: ['PHY discrepancies'] })).toBe(true);
    expect(isPartial({ omitted: ['FIN'] } as never)).toBe(false);
    expect(isPartial(undefined)).toBe(false);
    expect(listName('failed fapiao')).toBe('开票失败的发票');
    expect(listName('FUL operations PENDING')).toBe('一步操作（PENDING）');
    expect(listName('something new')).toBe('something new');
  });
  it('export as CSV with Chinese names', () => {
    const csv = toDosCSV(items, enums);
    const lines = csv.slice(1).split('\r\n');
    expect(lines[0]).toBe('模块,种类,严重程度,状态,处理人,集拼和货票,对象,说明,原文,去处,阻断,发生时间,截止时间,已过期');
    expect(lines[1]).toBe('实物,短少,高,,,C-1、S-1、S-2,,C-1、S-1、S-2：件数比计划少（收货或装载时发现）：核对实物后处理差异,少 2 件,,是,,,否');
  });
});

describe('the to-dos in Chinese (十一 16)', () => {
  it('have a sentence for every kind the server raises', async () => {
    const { readFileSync } = await import('node:fs');
    const { zhCN } = await import('../i18n/zh-CN');
    const go = readFileSync('../internal/bootstrap/enumerations.go', 'utf8');
    const block = go.slice(go.indexOf('var toDoKinds = []EnumValue{'), go.indexOf('\n}\n', go.indexOf('var toDoKinds = []EnumValue{')));
    const kinds = [...block.matchAll(/\{"([A-Z_]+)", "/g)].map((m) => m[1]!);
    expect(kinds.length).toBeGreaterThan(60);
    expect(kinds.filter((k) => !zhCN.todos.why[k])).toEqual([]);
  });
  it('give the API’s own words, but of a release to revoke only its conditions: they name whom screening holds (V2.192, N4)', async () => {
    const { originalText } = await import('../pages/todos/model');
    const why = 'release case RL-1 of HBL-1 is authorized and its conditions changed: CUSTOMS FAILED: something new; SCREENING FAILED: held by screening: party ACME on list SDN';
    const release = { module: 'DOC', kind: 'RELEASE_TO_REVOKE', shipment_id: 'SH-1', subject: 'RL-1', why };
    expect(originalText(release)).toContain('制裁筛查不通过：找合规处理');
    for (const text of [originalText(release), toDosCSV([release], undefined)]) expect(text).not.toMatch(/ACME|SDN/);
    expect(originalText({ kind: 'SHORTAGE', why: '少 2 件' })).toBe('少 2 件');
  });
  it('say the object, what to do and the due time', async () => {
    const { whyText } = await import('../pages/todos/model');
    expect(whyText({ kind: 'CUT_OFF_DUE', consolidation_id: 'C-1', due_at: '2026-12-24T02:00:00Z' })).toBe('C-1：订舱的截止时间将到：在截止前完成这项截止要求的事（期限 2026/12/24 10:00:00）');
    expect(whyText({ kind: 'SOMETHING_NEW', subject: 'X-1' })).toBe('X-1：（暂无中文说明）');
  });
});

describe('where a to-do is handled', () => {
  it('a shipment without its customs case, or whose orders disagree on it, on its customs tab (V2.192)', () => {
    for (const kind of ['MISSING_CUSTOMS_CASE', 'CUSTOMS_ORDERS_DISAGREE']) expect(handledAt({ module: 'CUS', kind, shipment_id: 'S 1', where: 'POST /v1/customs-cases' })).toBe('GET /v1/shipments/S%201/customs-case');
    expect(handledAt({ module: 'CUS', kind: 'MANIFEST_TO_UPDATE', shipment_id: 'S1', where: 'GET /v1/house-manifests/HM-1' })).toBe('GET /v1/house-manifests/HM-1');
    expect(handledAt({ module: 'EVT', kind: 'CUSTOMS_HOLD', subject: 'K-1' })).toBe('GET /v1/exception-cases/K-1');
  });
});
