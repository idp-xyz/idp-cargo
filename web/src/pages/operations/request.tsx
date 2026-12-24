import type { ReactNode } from 'react';
import { zhCN } from '../../i18n/zh-CN';
import { useEnums } from '../../api/enums';
import { Facts } from '../../components/DetailPage';
import { DateTime } from '../../components/Values';
import { qtyText } from '../../components/Lists';

// What a one-step operation was asked to do (验收标准_阶段11_界面.md 二十 6): the request it keeps, as JSON with the
// platform's own field names, read in Chinese, each field by its name in the dictionary; a field the dictionary does not
// know shows as it is, so that nothing asked is hidden; the JSON itself folded below.

const r = zhCN.operations.request;
type Json = Record<string, unknown>;
type Name = (field: string, value: string | undefined | null) => string;

const isObject = (v: unknown): v is Json => typeof v === 'object' && v !== null && !Array.isArray(v);

/** Whether a value says nothing: empty, zero, a zero time, or an object or list of such. */
export function blank(v: unknown): boolean {
  if (v === null || v === undefined || v === '' || v === 0 || v === false) return true;
  if (typeof v === 'string') return v.startsWith('0001-01-01T');
  if (Array.isArray(v)) return v.every(blank);
  return isObject(v) && Object.values(v).every(blank);
}

/** A quantity of the platform's ({Unit, Amount}) as people read it. */
export function quantityText(v: unknown): string {
  if (!isObject(v) || typeof v.Unit !== 'string' || typeof v.Amount !== 'number' || blank(v)) return ''; // no unit and 0: not given
  const text = qtyText({ unit: v.Unit, amount: v.Amount });
  if (!text) return `${v.Amount} ${v.Unit}`;
  return `${text} ${['DMQ', 'MTQ', 'CMQ'].includes(v.Unit) ? zhCN.lists.qty.m3 : zhCN.lists.qty.kg}`;
}

/** The enumeration a reason's code is of, by the operation's kind; a reason written in words has none. */
const reasonField: Record<string, string> = { CHANGE_CONSOLIDATION: 'phy.membership.reason', BOOKING_CHANGE: 'book.capacity_reason' };

const text = (v: unknown): string => (typeof v === 'string' || typeof v === 'number' ? String(v) : '');
const joined = (parts: string[]): string => parts.filter(Boolean).join(zhCN.sep);
const code = (v: unknown): string => (isObject(v) ? text(v.Code) : text(v));

function evidenceText(v: unknown): string {
  return isObject(v) ? joined([zhCN.receiving.evidence.sources[text(v.Source)] ?? text(v.Source), text(v.Reference)]) : '';
}

function lineText(line: unknown): string {
  if (!isObject(line)) return '';
  const cap = isObject(line.Capacity) ? line.Capacity : {};
  const legs = (Array.isArray(line.Legs) ? line.Legs : []).filter(isObject).map((g) => joined([text(g.Flight) || [text(g.Vessel), text(g.Voyage)].filter(Boolean).join(' '), `${code(g.Loading)}→${code(g.Discharge)}`]));
  return joined([blank(cap.Pieces) ? '' : `${text(cap.Pieces)} ${zhCN.lists.qty.pieces}`, quantityText(cap.GrossWeight), quantityText(cap.Volume), ...legs, text(line.CarrierReference)]);
}

/** A condition in Chinese, a combination by its parts. */
export function conditionText(name: Name, condition?: string): string {
  return (condition ?? '').split('+').filter(Boolean).map((c) => name('phy.condition', c)).join('+');
}

/** One field's value in words; null when the field has no reading of its own (it then shows as JSON). */
export function valueText(kind: string, field: string, v: unknown, name: Name): string | null {
  switch (field) {
    case 'Reason':
      return reasonField[kind] ? name(reasonField[kind]!, text(v)) : text(v);
    case 'ReceivedDamagedCondition':
      return conditionText(name, text(v));
    case 'ReceivedConditions':
      return Array.isArray(v) ? v.filter(isObject).map((c) => r.conditionPacks(conditionText(name, text(c.Condition)), Number(c.Packs))).join(zhCN.sep) : null;
    case 'LabelEvidence':
      return evidenceText(v);
    case 'Weighing':
      return isObject(v) ? joined([quantityText(v.GrossWeight), quantityText(v.Volume), name('phy.measure.method', text(v.Method)), evidenceText(v.Evidence)]) : null;
    case 'Answer':
      return isObject(v) ? joined([name('book.channel', text(v.Channel)), text(v.ReasonText)]) : null;
    case 'Lines':
      return Array.isArray(v) ? v.map(lineText).filter(Boolean).map((l, i) => r.lineN(i + 1, l)).join(zhCN.sep) : null;
    default:
      if (isObject(v)) return quantityText(v) || null;
      return typeof v === 'string' || typeof v === 'number' ? String(v) : null;
  }
}

/** Who asked, when and the request's own id, which the operation's page says already. */
const saidAlready = ['CommandID', 'TenantID', 'ActorID', 'OccurredAt'];

/** The request's fields that say something, in the dictionary's order, the ones it does not know last. */
export function requestRows(kind: string, request: string | undefined, name: Name): Array<[label: string, value: string]> {
  let asked: unknown;
  try {
    asked = JSON.parse(request ?? '');
  } catch {
    return [];
  }
  if (!isObject(asked)) return [];
  const of = asked;
  const known = Object.keys(r.fields);
  const fields = [...known.filter((k) => k in of), ...Object.keys(of).filter((k) => !known.includes(k))];
  return fields.filter((k) => !saidAlready.includes(k) && !blank(of[k])).map((k) => [r.fields[k] ?? k, valueText(kind, k, of[k], name) ?? JSON.stringify(of[k])]);
}

export function RequestView({ kind, request }: { kind: string; request?: string }) {
  const enums = useEnums();
  if (!request) return <p role="status">{r.none}</p>;
  let raw = request;
  let at: string | undefined;
  try {
    const asked = JSON.parse(request) as Json;
    raw = JSON.stringify(asked, null, 2);
    at = text(asked.OccurredAt);
  } catch {
    /* shown as it is */
  }
  const rows: Array<[string, ReactNode]> = [...requestRows(kind, request, enums.name), [r.at, <DateTime key="at" at={at} />]];
  return (
    <>
      <Facts rows={rows} />
      <details className="text-[13px] text-idpxyz-textMuted">
        <summary className="cursor-pointer select-none">{zhCN.todos.original}</summary>
        <pre className="whitespace-pre-wrap break-all font-mono text-[13px]">{raw}</pre>
      </details>
    </>
  );
}
