import { useState, type ReactNode } from 'react';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { MinorMoney, majorText, moneyText, today, useCurrencyDigits } from '../../components/Lists';
import { useEnums } from '../../api/enums';
import { amountOf, moneyColumn, type FinMoney } from './shared';

// What the receipts and the payments share (验收标准_阶段11_界面.md 二十四 5, 6): money recorded from a bank line or an ERP
// voucher settles notes or invoices, the oldest first unless the person says otherwise; one allocation is taken back with
// a reason; the whole is cancelled once nothing is allocated. The page adds up what was typed only to say what is left:
// FIN checks each amount again against what is open then.

const s = zhCN.settlement;
export type Digits = (c: string) => number | undefined;

/** A note or an invoice with something open: what an allocation may name. why: it cannot be paid now, and why not. */
export interface OpenItem { id: string; number: string; when: string; date: string; open?: FinMoney; why?: string }

/** The most an allocation names at once (FIN's MaxAllocations). */
export const maxAllocations = 200;

/** What to allocate to each item, by its id, in minor units: the oldest first, each in full while left lasts. */
export function fillOldest(items: readonly OpenItem[], left: number): Record<string, number> {
  const out: Record<string, number> = {};
  for (const x of items) {
    if (x.why || left <= 0 || Object.keys(out).length >= maxAllocations) continue;
    const take = Math.min(left, x.open?.minor ?? 0);
    if (take <= 0) continue;
    out[x.id] = take;
    left -= take;
  }
  return out;
}

/** The sum of what was typed, blanks apart; nothing while one of them is no amount. */
export function typedSum(items: readonly OpenItem[], typed: Readonly<Record<string, string>>, currency: string, digits: Digits): number | null {
  let sum = 0;
  for (const x of items) {
    if (x.why || !(typed[x.id] ?? '').trim()) continue;
    const a = amountOf(typed[x.id]!, currency, digits);
    if (typeof a === 'string') return null;
    sum += a.minor ?? 0;
  }
  return sum;
}

/** An allocation's body as FIN takes it: each amount above zero, within what its item has open, all within what is not
 * allocated yet; the blank ones are left out. */
export function allocationBody(items: readonly OpenItem[], typed: Readonly<Record<string, string>>, left: FinMoney | undefined, digits: Digits): Record<string, unknown> | string {
  const currency = left?.currency ?? '';
  const allocations: { invoice_id: string; amount: FinMoney }[] = [];
  let sum = 0;
  for (const x of items) {
    if (x.why || !(typed[x.id] ?? '').trim()) continue;
    const a = amountOf(typed[x.id]!, currency, digits);
    const says = (what: string) => zhCN.finance.titled(x.number, what);
    if (typeof a === 'string') return says(a);
    if ((a.minor ?? 0) <= 0) return says(s.aboveZero);
    if ((a.minor ?? 0) > (x.open?.minor ?? 0)) return says(s.exceedsOpen);
    sum += a.minor ?? 0;
    allocations.push({ invoice_id: x.id, amount: a });
  }
  if (allocations.length === 0) return s.chooseOne;
  if (allocations.length > maxAllocations) return s.tooMany(maxAllocations);
  if (sum > (left?.minor ?? 0)) return s.exceedsLeft(moneyText(left?.minor ?? 0, currency, digits(currency)));
  return { allocations, date: today() };
}

/** The day money came or went, as FIN takes it: not after today, not more than 366 days before. */
export function dayProblem(label: string, day: string, now = today()): string | null {
  if (!day) return zhCN.command.required(label);
  if (day > now) return s.future(label);
  return Date.parse(`${now}T00:00:00Z`) - Date.parse(`${day}T00:00:00Z`) > 366 * 86_400_000 ? s.tooOld(label) : null;
}

/** A receipt or a payment as the shared parts take it. */
export interface Settled {
  state?: string;
  unallocated?: FinMoney;
  allocations?: Allocation[];
}
export interface Allocation {
  allocation_no?: number; invoice_id?: string; invoice_number?: string; supplier_invoice_no?: string; amount?: FinMoney; date?: string; allocated_by?: string; allocated_at?: string; reversed_by?: string; reverse_reason?: string; reversed_on?: string; reversed_at?: string;
}

/** What an allocation settles, by the number people know: the note's, or the supplier's of the invoice. */
export const numberOf = (a: Allocation): string => a.invoice_number || a.supplier_invoice_no || (a.invoice_id ?? '');

export const inForce = (a: Allocation): boolean => !isSet(a.reversed_at);

/** What to say of an allocation a dialog was opened for once somebody else took it back. */
export function reversedBy(x: Settled, a: Allocation): string | undefined {
  const now = (x.allocations ?? []).find((y) => y.allocation_no === a.allocation_no);
  return now && !inForce(now) ? s.alreadyReversed(now.reversed_by ?? '') : undefined;
}

/** What may be done with a receipt or a payment by its state: FIN's rules, which decide. */
export function settledSteps(x: Settled): { allocate: boolean; reverse: boolean; cancel: boolean; reverseFirst: boolean } {
  const recorded = x.state === 'RECORDED';
  const live = (x.allocations ?? []).some(inForce);
  return { allocate: recorded && (x.unallocated?.minor ?? 0) > 0, reverse: recorded, cancel: recorded && !live, reverseFirst: recorded && live };
}

export type Common = { open: boolean; onOpenChange: (v: boolean) => void; path: string; revision: string | null; onReload: () => Promise<string | null>; onDone: () => void };

/** The allocations of a receipt or a payment, those taken back with who and why. */
export function AllocationsTable({ x, item, itemLabel, reverse }: { x: Settled; item: (a: Allocation) => ReactNode; itemLabel: string; reverse?: (a: Allocation) => void }) {
  const columns: Column<Allocation>[] = [
    { id: 'no', header: s.cols.no, accessorFn: (a) => a.allocation_no ?? 0, sortFn: 'basic' },
    { id: 'item', header: itemLabel, accessorFn: (a) => numberOf(a), cell: (c) => item(c.row.original) },
    moneyColumn('amount', s.cols.amount, (a) => a.amount),
    { id: 'date', header: s.cols.date, accessorFn: (a) => a.date ?? '' },
    { id: 'by', header: s.cols.by, accessorFn: (a) => a.allocated_by ?? '', cell: (c) => <>{c.row.original.allocated_by} · <DateTime at={c.row.original.allocated_at} /></> },
    { id: 'state', header: s.cols.state, accessorFn: (a) => (inForce(a) ? s.live : s.undone), cell: (c) => <Tag tone={inForce(c.row.original) ? 'info' : 'neutral'}>{inForce(c.row.original) ? s.live : s.undone}</Tag> },
    { id: 'undone', header: s.cols.reversed, enableSorting: false, accessorFn: (a) => a.reverse_reason ?? '', cell: (c) => {
      const a = c.row.original;
      if (!inForce(a)) return <>{s.undoneWhy(a.reversed_by ?? '', a.reverse_reason ?? '')} · <DateTime at={a.reversed_at} /></>;
      return reverse ? <Button variant="outline" className="text-[13px]" aria-label={s.reverseOf(a.allocation_no ?? 0, numberOf(a))} onClick={() => reverse(a)}>{s.reverse}</Button> : null;
    } },
  ];
  return (x.allocations ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{s.none}</p>
    : <DataTable caption={s.allocations} columns={columns} rows={x.allocations ?? []} rowKey={(a) => String(a.allocation_no)} />;
}

/** Money allocated to what is open: filled from the oldest at first, then as the person types. items: the open ones of
 * the same currency, those that cannot be paid with why; others: there are open ones in another currency. */
export function AllocateDialog({ common, title, description, left, items, others, texts, reading, error, retry }: {
  common: Common; title: string; description: string; left?: FinMoney; items: readonly OpenItem[]; others: boolean; reading: boolean; error: unknown; retry: () => void;
  texts: { none: (currency: string) => string; others: (currency: string) => string; notRead: string };
}) {
  const digits = useCurrencyDigits();
  const currency = left?.currency ?? '';
  const d = digits(currency);
  const [own, setOwn] = useState<Readonly<Record<string, string>> | null>(null); // as typed; none: filled from the oldest
  const [numbers, setNumbers] = useState<Readonly<Record<string, string>>>({}); // of what was typed for, to name it when it is gone
  const filled = d === undefined ? {} : Object.fromEntries(Object.entries(fillOldest(items, left?.minor ?? 0)).map(([k, v]) => [k, majorText(v, d)]));
  const typed: Readonly<Record<string, string>> = own ?? filled;
  const sum = typedSum(items, typed, currency, digits);
  const rest = sum === null ? null : (left?.minor ?? 0) - sum;
  const payable = items.filter((x) => !x.why);
  const blocked = items.filter((x) => x.why);
  // what was typed for one that somebody else settled, or that may not be paid any more, is not dropped without a word
  const gone = Object.entries(own ?? {}).filter(([id, v]) => v.trim() && !payable.some((x) => x.id === id))
    .map(([id, v]) => s.gone(numbers[id] ?? id, v.trim(), items.find((x) => x.id === id)?.why ?? s.settledMeanwhile));
  const type = (id: string, v: string) => {
    setNumbers({ ...numbers, ...Object.fromEntries(items.map((x) => [x.id, x.number])) });
    setOwn({ ...typed, [id]: v });
  };
  return (
    <CommandDialog {...common} title={title} description={description} body={() => (reading ? zhCN.states.loading : error ? texts.notRead : allocationBody(items, typed, left, digits))}>
      <p>{s.left}{zhCN.colon}<strong><MinorMoney m={left} /></strong></p>
      {reading ? <LoadingState title={zhCN.states.loading} /> : error ? <ProblemView error={error} onRetry={retry} /> : (
        <>
          {gone.length > 0 && <div role="status" className="text-amber-900">{gone.map((g) => <p key={g}>{g}</p>)}</div>}
          {payable.length === 0 ? <p role="status">{texts.none(currency)}</p> : (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <Button variant="outline" className="text-[13px]" onClick={() => setOwn(null)}>{s.fill}</Button>
                <Button variant="outline" className="text-[13px]" onClick={() => setOwn({})}>{s.clear}</Button>
                <span className="text-[13px] text-idpxyz-textMuted">{s.blank}</span>
              </div>
              {payable.map((x) => (
                <div key={x.id} role="group" aria-label={x.number} className="border border-idpxyz-border rounded px-3 py-2 flex flex-col gap-2">
                  <span className="flex flex-wrap gap-x-3 text-[14px]"><strong>{x.number}</strong><span>{x.when}</span><span>{s.itemOpen} <MinorMoney m={x.open} /></span></span>
                  <TextField label={s.amountFor(x.number)} value={typed[x.id] ?? ''} onChange={(v) => type(x.id, v)} maxLength={24} />
                </div>
              ))}
              <p role="status" className={rest !== null && rest < 0 ? 'text-red-800' : ''}>
                {s.sum}{zhCN.colon}{sum === null ? <span className="text-idpxyz-textMuted">{s.sumLater}</span> : <strong><MinorMoney m={{ currency, minor: sum }} /></strong>}
                {rest !== null && <span className="ml-3">{rest < 0 ? s.over : s.stays}<MinorMoney m={{ currency, minor: Math.abs(rest) }} /></span>}
              </p>
            </>
          )}
          {blocked.length > 0 && <ul className="list-disc pl-6 text-idpxyz-textMuted">{blocked.map((x) => <li key={x.id}>{x.number} · {x.when} · <MinorMoney m={x.open} /> · {x.why}</li>)}</ul>}
          {others && <p className="text-[13px] text-idpxyz-textMuted">{texts.others(currency)}</p>}
        </>
      )}
    </CommandDialog>
  );
}

/** Said in a dialog, and instead of sending, once somebody else did the same meanwhile. */
export function Already({ text }: { text?: string }) {
  return text ? <p role="status" className="text-amber-900">{text}</p> : null;
}

/** One allocation taken back, with a reason. already: somebody else took it back meanwhile. */
export function ReverseDialog({ common, no, number, amount, note, already }: { common: Common; no: number; number: string; amount?: FinMoney; note: string; already?: string }) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={s.reverseOf(no, number)} description={note} body={() => already ?? reasonProblem(reason) ?? { reason: reason.trim(), date: today() }}>
      <Already text={already} />
      <p>{s.cols.amount}{zhCN.colon}<MinorMoney m={amount} /></p>
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

/** The whole cancelled: entered in error, or returned by the bank. already: somebody else cancelled it meanwhile. */
export function CancelSettledDialog({ common, title, description, already }: { common: Common; title: string; description: string; already?: string }) {
  const enums = useEnums();
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={title} description={description} body={() => already ?? (reason ? { reason, date: today() } : zhCN.command.required(s.cancelReason))}>
      <Already text={already} />
      <SelectField label={s.cancelReason} value={reason} onChange={setReason} empty="" options={enums.options('fin.settlement.cancel')} />
    </CommandDialog>
  );
}
