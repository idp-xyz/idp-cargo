import type { Enumerations, Me, ToDo } from '../../api/queries';
import { nameOf } from '../../api/queries';
import { toCSV } from '../../lib/csv';
import { stoppingSays } from '../../i18n/customs';
import { zhCN } from '../../i18n/zh-CN';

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

export function moduleName(enums: Enumerations | undefined, code: string): string {
  if (code === 'FIN:ReadProfit') return zhCN.todos.finProfit(moduleName(enums, 'FIN'));
  const zh = nameOf(enums, 'to_do.module', code);
  return zh !== code ? zh : (zhCN.todos.moreModules[code] ?? code);
}

/** Whether the answer is short of what the person may read: a module did not answer, or a list was cut at its limit.
 * Its counts are then lower bounds, and an empty list is not "no to-dos" (四 11, 十 20). */
export function isPartial(list: { unavailable?: string[]; truncated?: string[] } | undefined): boolean {
  return Boolean(list?.unavailable?.length || list?.truncated?.length);
}

/** A list the server cut, in Chinese: by its label, or the start of it ("FUL operations PENDING"), else as it is. */
export function listName(label: string): string {
  const lists = zhCN.todos.lists;
  if (lists[label]) return lists[label]!;
  const start = Object.keys(lists).find((k) => k.endsWith(' ') && label.startsWith(k));
  return start ? zhCN.withNote(lists[start]!, label.slice(start.length)) : label;
}

/** What the answer left out, said in Chinese (十 20): the modules not readable, failing, or cut. */
export function notices(
  list: { omitted?: string[]; unavailable?: string[]; truncated?: string[] } | undefined,
  enums: Enumerations | undefined,
): { omitted: string[]; unavailable: string[]; truncated: string[] } {
  const truncated = (list?.truncated ?? []).map(listName);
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
  return parts.join(zhCN.sep);
}

/** Where a to-do is handled: an exception case's page (V2.188, 十九 8), which says where its matter is; a shipment without
 * its customs case, or whose orders disagree on it, on the shipment's customs tab (V2.192, 二十三 16); else its own where. */
export function handledAt(t: ToDo): string {
  if ((t.kind === 'MISSING_CUSTOMS_CASE' || t.kind === 'CUSTOMS_ORDERS_DISAGREE') && t.shipment_id) return `GET /v1/shipments/${encodeURIComponent(t.shipment_id)}/customs-case`;
  return t.module === 'EVT' && t.subject ? `GET /v1/exception-cases/${encodeURIComponent(t.subject)}` : (t.where ?? '');
}

/** The to-do's Chinese sentence (十一 16): its object, what is wrong and what to do by its kind, and its due time. */
export function whyText(t: ToDo): string {
  const sentence = zhCN.todos.why[t.kind ?? ''] ?? zhCN.todos.noWhy;
  const due = t.due_at && !t.due_at.startsWith('0001') ? new Date(t.due_at).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false }) : '';
  return zhCN.todos.whyLine(subjects(t), sentence, due);
}

/** The API's own words of a to-do; of a release to revoke only its conditions, in Chinese: they name whom screening
 * holds, which compliance alone reads (V2.192's recheck, N4). */
export function originalText(t: ToDo): string {
  return t.kind === 'RELEASE_TO_REVOKE' ? stoppingSays(t.why ?? '') : (t.why ?? '');
}

export function toDosCSV(items: readonly ToDo[], enums: Enumerations | undefined): string {
  return toCSV(
    zhCN.todos.csvHeader,
    items.map((t) => [
      moduleName(enums, t.module ?? ''),
      nameOf(enums, 'to_do.kind', t.kind),
      nameOf(enums, 'to_do.severity', t.severity),
      nameOf(enums, 'to_do.status', t.status),
      t.assignee ?? '',
      subjects(t),
      t.subject ?? '',
      whyText(t),
      originalText(t),
      t.where ?? '',
      t.blocking ? zhCN.todos.yes : zhCN.todos.no,
      t.since ?? '',
      t.due_at ?? '',
      t.due_passed ? zhCN.todos.yes : zhCN.todos.no,
    ]),
  );
}
