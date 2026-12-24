import type { ReactNode } from 'react';
import { zhCN } from '../../i18n/zh-CN';
import { useEnums } from '../../api/enums';
import { Facts } from '../../components/DetailPage';
import { DateTime, timeText } from '../../components/Values';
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
const code = (v: unknown): string => (isObject(v) ? text(v.Code) : text(v));
const joined = (parts: string[]): string => parts.filter(Boolean).join(zhCN.sep);
const each = (v: unknown, read: (x: unknown, i: number) => string, by: string = zhCN.sep): string => (Array.isArray(v) ? v : [v]).map(read).filter(Boolean).join(by);

/** How one field of an object reads; of is the whole object, for a field read with another. */
type Reader = (v: unknown, of: Json) => string;
/** The field is read with another one of the object. */
const elsewhere: Reader = () => '';
const said = (label: string, read: Reader = text): Reader => (v, of) => r.labelled(label, read(v, of));
const time: Reader = (v) => timeText(text(v));

/** An object's fields in words, in the readers' order; one that has no reader by its own name and as it is, so that
 * nothing asked is hidden (V2.189's review, M1). */
function parts(v: unknown, readers: Record<string, Reader>): string[] {
  if (!isObject(v)) return [text(v)];
  return [...Object.keys(readers).filter((k) => !blank(v[k])).map((k) => readers[k]!(v[k], v)),
    ...Object.keys(v).filter((k) => !(k in readers) && !blank(v[k])).map((k) => r.labelled(k, JSON.stringify(v[k])))].filter(Boolean);
}

/** The readers of the objects a request nests, by the platform's types (book/api, phy/api). */
export function nested(name: Name) {
  const measured = { GrossWeight: quantityText, Volume: quantityText } as Record<string, Reader>;
  const phyEvidence: Record<string, Reader> = {
    Source: (v) => zhCN.receiving.evidence.sources[text(v)] ?? text(v), Reference: text, OccurredAt: said(r.evidenceAt, time), SHA256: said(r.sha256),
  };
  const bookEvidence: Record<string, Reader> = { StorageID: text, MediaType: text, CapturedAt: said(r.evidenceAt, time), SHA256: said(r.sha256) };
  const reference: Record<string, Reader> = { Type: (v) => name('book.reference_type', text(v)), Value: text };
  const equipment: Record<string, Reader> = { SizeType: (v, of) => `${text(v)} ×${text(of.Count)}`, Count: elsewhere };
  const uld: Record<string, Reader> = {
    Type: (v, of) => `${text(v)} ×${text(of.Count)}`, Count: elsewhere, Deck: (v) => name('phy.deck', text(v)), Contour: text,
    MaxGrossKg: said(zhCN.bookings.uld.maxGross), Basis: said(zhCN.bookings.uld.basis), MaxCargoKg: said(zhCN.bookings.uld.maxCargo),
  };
  const capacity: Record<string, Reader> = {
    Pieces: (v) => `${text(v)} ${zhCN.lists.qty.pieces}`, ...measured, Equipment: (v) => each(v, (x) => parts(x, equipment).join(' ')), ULDs: (v) => each(v, (x) => parts(x, uld).join(' ')),
  };
  const cutOff: Record<string, Reader> = {
    Kind: (v) => name('book.cut_off_kind', text(v)), At: time, TimeZone: (v) => (text(v) === 'Asia/Shanghai' ? '' : r.zone(text(v))), Location: code,
  };
  const leg: Record<string, Reader> = {
    Flight: text, Vessel: text, Voyage: text, VesselIMO: said(r.imo), Loading: (v, of) => `${code(v)}→${code(of.Discharge)}`, Discharge: elsewhere,
    ETD: said(r.etd, time), ETA: said(r.eta, time), CutOffs: elsewhere, // below the leg (lineText)
  };
  const line: Record<string, Reader> = {
    Capacity: (v) => joined(parts(v, capacity)), CarrierReference: said(zhCN.bookings.fields.carrierReference), Legs: elsewhere, // below the line (lineText)
  };
  const answer: Record<string, Reader> = {
    Channel: (v) => name('book.channel', text(v)), CarrierTime: said(r.carrierTime, time), ReasonCode: text, ReasonText: said(r.carrierReason),
    References: (v) => each(v, (x) => parts(x, reference).join(' ')), Evidence: (v) => r.labelled(zhCN.receiving.evidence.label, joined(parts(v, bookEvidence))),
  };
  const group: Record<string, Reader> = {
    Count: (v, of) => `${text(v)} ${text(of.PackageType)} ${text(of.LengthMM)}×${text(of.WidthMM)}×${text(of.HeightMM)} ${r.mm}`,
    PackageType: elsewhere, LengthMM: elsewhere, WidthMM: elsewhere, HeightMM: elsewhere,
  };
  const weighing: Record<string, Reader> = {
    ...measured, PackageGroups: (v) => each(v, (x) => parts(x, group).join(' ')), Method: (v) => name('phy.measure.method', text(v)),
    Evidence: (v) => r.labelled(zhCN.receiving.evidence.label, joined(parts(v, phyEvidence))),
  };
  const condition: Record<string, Reader> = { Condition: (v, of) => r.conditionPacks(conditionText(name, text(v)), Number(of.Packs)), Packs: elsewhere };
  return { phyEvidence, bookEvidence, reference, equipment, uld, capacity, cutOff, leg, line, answer, group, weighing, condition };
}

/** A new capacity line: what it holds, then each leg and the leg's cut-offs on lines of their own. */
function lineText(name: Name, l: unknown, i: number): string {
  const of = nested(name);
  const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
  const legs = isObject(l) ? list(l.Legs) : [];
  return [r.lineN(i + 1, joined(parts(l, of.line))), ...legs.flatMap((g) => [r.leg(joined(parts(g, of.leg))),
    ...(isObject(g) ? list(g.CutOffs) : []).map((c) => r.cutOff(parts(c, of.cutOff).join(' ')))])].join('\n');
}

/** A condition in Chinese, a combination by its parts. */
export function conditionText(name: Name, condition?: string): string {
  return (condition ?? '').split('+').filter(Boolean).map((c) => name('phy.condition', c)).join('+');
}

/** One field's value in words, on several lines where it has several parts; null when the field has no reading of its own
 * (it then shows as JSON). */
export function valueText(kind: string, field: string, v: unknown, name: Name): string | null {
  const of = nested(name);
  switch (field) {
    case 'Reason':
      return reasonField[kind] ? name(reasonField[kind]!, text(v)) : text(v);
    case 'ReceivedDamagedCondition':
      return conditionText(name, text(v));
    case 'ReceivedConditions':
      return each(v, (c) => joined(parts(c, of.condition)));
    case 'LabelEvidence':
      return joined(parts(v, of.phyEvidence));
    case 'Weighing':
      return joined(parts(v, of.weighing));
    case 'Answer':
      return joined(parts(v, of.answer));
    case 'Lines':
      return each(v, (l, i) => lineText(name, l, i), '\n');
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
  const rows: Array<[string, ReactNode]> = [...requestRows(kind, request, enums.name).map(([k, v]): [string, ReactNode] => [k, <span key={k} className="whitespace-pre-line">{v}</span>]), [r.at, <DateTime key="at" at={at} />]];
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
