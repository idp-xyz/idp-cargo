import { describe, expect, it } from 'vitest';
import type { Enumerations, ToDo } from '../api/queries';
import { figures, filterToDos, isPartial, listName, notices, rolesFor, toDosCSV } from '../pages/todos/model';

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
    expect(lines[0]).toBe('模块,种类,严重程度,状态,处理人,集拼和货票,对象,说明,去处,阻断,发生时间,截止时间,已过期');
    expect(lines[1]).toBe('实物,短少,高,,,C-1、S-1、S-2,,少 2 件,,是,,,否');
  });
});
