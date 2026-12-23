import type { Enumerations, Me, ToDo } from '../../api/queries';
import { nameOf } from '../../api/queries';
import { toCSV } from '../../lib/csv';

// The to-dos page's rules, apart from React (验收标准_阶段11_界面.md 十 18–20).

/** The roles GET /v1/to-dos takes (internal/bootstrap/workbench.go toDoRoles). */
export const toDoRoles = ['ops', 'docs', 'finance', 'warehouse', 'privacy'] as const;

/** A supervisor's or manager's role reads the to-dos of the role it supervises. */
const roleOfToDos: Record<string, string> = { 'ops-supervisor': 'ops', 'finance-manager': 'finance' };

/** The to-do roles of the person, in their roles' order, without repeats. */
export function rolesFor(me: Pick<Me, 'roles'> | undefined): string[] {
  const out: string[] = [];
  for (const r of me?.roles ?? []) {
    const role = roleOfToDos[r] ?? r;
    if ((toDoRoles as readonly string[]).includes(role) && !out.includes(role)) out.push(role);
  }
  return out;
}

export interface ToDoFilters {
  module?: string;
  kind?: string;
  severity?: string;
  blocking?: boolean;
  due?: boolean;
}

export function filterToDos(items: readonly ToDo[], f: ToDoFilters): ToDo[] {
  return items.filter(
    (t) =>
      (!f.module || t.module === f.module) &&
      (!f.kind || t.kind === f.kind) &&
      (!f.severity || t.severity === f.severity) &&
      (!f.blocking || t.blocking === true) &&
      (!f.due || t.due_passed === true),
  );
}

export function isFiltered(f: ToDoFilters): boolean {
  return Boolean(f.module || f.kind || f.severity || f.blocking || f.due);
}

/** The figures at the top (参照 CargoWise Neo): the blocking, the overdue and the high ones. */
export function figures(items: readonly ToDo[]): { blocking: number; due: number; high: number } {
  let blocking = 0;
  let due = 0;
  let high = 0;
  for (const t of items) {
    if (t.blocking) blocking++;
    if (t.due_passed) due++;
    if (t.severity === 'HIGH') high++;
  }
  return { blocking, due, high };
}

/** The modules' names not in the to-do enumeration (the workbench also names AIR, RATE, COM). */
const moreModules: Record<string, string> = { AIR: '空运', RATE: '运价', COM: '商务' };

export function moduleName(enums: Enumerations | undefined, code: string): string {
  if (code === 'FIN:ReadProfit') return `${moduleName(enums, 'FIN')}（金额）`;
  const zh = nameOf(enums, 'to_do.module', code);
  return zh !== code ? zh : (moreModules[code] ?? code);
}

/** What the answer left out, said in Chinese (十 20): the modules not readable, failing, or cut. */
export function notices(
  list: { omitted?: string[]; unavailable?: string[]; truncated?: string[] } | undefined,
  enums: Enumerations | undefined,
): { omitted: string[]; unavailable: string[]; truncated: string[] } {
  const truncated = (list?.truncated ?? []).map((s) => {
    const [code, ...rest] = s.split(' ');
    return rest.length ? `${moduleName(enums, code ?? '')}（${rest.join(' ')}）` : moduleName(enums, s);
  });
  return {
    omitted: (list?.omitted ?? []).map((m) => moduleName(enums, m)),
    unavailable: (list?.unavailable ?? []).map((m) => moduleName(enums, m)),
    truncated,
  };
}

/** The shipments and consolidation of a to-do, as one text. */
export function subjects(t: ToDo): string {
  const parts: string[] = [];
  if (t.consolidation_id) parts.push(t.consolidation_id);
  if (t.shipment_id) parts.push(t.shipment_id);
  for (const s of t.shipments ?? []) if (!parts.includes(s)) parts.push(s);
  if (parts.length === 0 && t.subject) parts.push(t.subject);
  return parts.join('、');
}

export const csvHeader = ['模块', '种类', '严重程度', '状态', '处理人', '集拼和货票', '对象', '说明', '去处', '阻断', '发生时间', '截止时间', '已过期'];

export function toDosCSV(items: readonly ToDo[], enums: Enumerations | undefined): string {
  return toCSV(
    csvHeader,
    items.map((t) => [
      moduleName(enums, t.module ?? ''),
      nameOf(enums, 'to_do.kind', t.kind),
      nameOf(enums, 'to_do.severity', t.severity),
      nameOf(enums, 'to_do.status', t.status),
      t.assignee ?? '',
      subjects(t),
      t.subject ?? '',
      t.why ?? '',
      t.where ?? '',
      t.blocking ? '是' : '否',
      t.since ?? '',
      t.due_at ?? '',
      t.due_passed ? '是' : '否',
    ]),
  );
}
