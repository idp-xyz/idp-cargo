import { useId } from 'react';
import { Link } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { ApiError } from '../../api/problem';
import { zhCN } from '../../i18n/zh-CN';
import { SelectField, TextField } from '../../components/Fields';
import type { Column } from '../../components/DataTable';
import { MinorMoney, majorText, minorOf, useCurrencyOptions, useParties } from '../../components/Lists';

// What the finance pages share (验收标准_阶段11_界面.md 二十一): the debtors and creditors FIN takes, an amount typed in
// its currency's digits, a rate as people read it, and the references FIN keeps of a paper (never free text). The pages
// show FIN's amounts, taxes, due dates and profits; they compute none.

const f = zhCN.finance;
export const enc = encodeURIComponent;

export type FinMoney = components['schemas']['kernel.Money'];
export type FreightJob = components['schemas']['fin.FreightJob'];
export type ChargeLine = components['schemas']['fin.ChargeLine'];
export type SideVersion = components['schemas']['fin.SideVersion'];
export type Fx = components['schemas']['fin.FxSnapshot'];
export type FinReceipt = components['schemas']['fin.Receipt'];
export type DebtorInvoice = components['schemas']['fin.DebtorInvoice'];
export type FapiaoRecord = components['schemas']['fin.FapiaoRecord'];
export type CreditAccount = components['schemas']['fin.CreditAccount'];
type Option = { value: string; label: string };

/** Reads a record again for a command's dialog: its revision now. Fails when it cannot be read, which the dialog says. */
export async function reread(refetch: (options: { throwOnError: true }) => Promise<{ data?: { etag: string | null } | null }>): Promise<string | null> {
  return (await refetch({ throwOnError: true })).data?.etag ?? null;
}

/** What a read answers, null when there is nothing (404): an answer, not a failed read. Any other failure fails. */
export async function orNull<T>(read: Promise<T>): Promise<T | null> {
  try {
    return await read;
  } catch (e) {
    if (e instanceof ApiError && e.problem.status === 404) return null;
    throw e;
  }
}

/** A debtor's credit account with a legal entity and its revision, null when there is none, so that reading
 * it again keeps the page and what is typed on it. The one query for every page that asks
 * (V2.193's review, M1: two shapes under one key; M3). */
export const creditAccountQuery = (entity: string, debtor: string) => ({
  queryKey: ['fin-credit', entity, debtor],
  queryFn: ({ signal }: { signal: AbortSignal }): Promise<Answer<CreditAccount> | null> => orNull(getJSON<CreditAccount>(`/v1/fin/legal-entities/${enc(entity)}/debtors/${enc(debtor)}/credit`, signal)),
  enabled: !!entity && !!debtor,
});

export type FinancePolicy = components['schemas']['fin.FinancePolicy'];

/** A legal entity's finance policy and its revision, null when it has none yet: the one query for every page that asks. */
export const policyQuery = (entity: string) => ({
  queryKey: ['fin-policy', entity],
  queryFn: ({ signal }: { signal: AbortSignal }): Promise<Answer<FinancePolicy> | null> => orNull(getJSON<FinancePolicy>(`/v1/fin/legal-entities/${enc(entity)}/policy`, signal)),
  enabled: !!entity,
});

export const latest = <T,>(versions?: readonly T[]): T | undefined => versions?.at(-1);

/** A quote's discount: its revenue is below zero, and it has no cost. */
export function isDiscount(l: ChargeLine): boolean {
  return l.source === 'QUOTE' && (l.sell?.[0]?.amount?.minor ?? 0) < 0;
}

/** A line whose revenue may still be billed: an estimate, and not zero. */
export function billable(l: ChargeLine): boolean {
  const v = latest(l.sell);
  return !!v && v.status !== 'INVOICED' && (v.amount?.minor ?? 0) !== 0;
}

const merged = (...lists: Option[][]): Option[] => {
  const by = new Map(lists.flat().map((o) => [o.value, o]));
  return [...by.values()].sort((a, b) => a.label.localeCompare(b.label, 'zh-CN'));
};

/** The parties FIN bills: customers and overseas agents. */
export function useDebtors(): Option[] {
  return merged(useParties('CUSTOMER'), useParties('OVERSEAS_AGENT'));
}

/** The parties FIN takes a cost from: carriers, co-loaders and overseas agents. */
export function useCreditors(): Option[] {
  return merged(useParties('CARRIER'), useParties('CO_LOADER'), useParties('OVERSEAS_AGENT'));
}

/** options with value among them, so that a record's own party stays chosen when it is not in the list (a role ended). */
export function withValue(options: Option[], value?: string): Option[] {
  return !value || options.some((o) => o.value === value) ? options : [...options, { value, label: value }];
}

/** An amount typed in its currency's major unit, in minor units; a message when it is not one. Below zero only when
 * signed (a quote's discount line). */
export function amountOf(text: string, currency: string, digits: (c: string) => number | undefined, signed = false): FinMoney | string {
  if (!currency) return zhCN.command.required(f.fields.currency);
  const d = digits(currency);
  if (d === undefined) return zhCN.lists.currencyUnknown(currency);
  const t = text.trim();
  const negative = signed && t.startsWith('-');
  const minor = minorOf(negative ? t.slice(1) : t, d);
  if (minor === null) return f.amountWrong(currency, d);
  return { currency, minor: negative && minor !== 0 ? -minor : minor };
}

/** A currency and an amount in it. */
export function AmountFields({ label, currency, onCurrency, amount, onAmount, currencies }: {
  label: string; currency: string; onCurrency: (v: string) => void; amount: string; onAmount: (v: string) => void; currencies?: string[];
}) {
  const all = useCurrencyOptions();
  return (
    <>
      <SelectField label={f.currencyOf(label)} value={currency} onChange={onCurrency} empty="" options={currencies ? currencies.map((c) => ({ value: c, label: c })) : withValue(all, currency)} />
      <TextField label={label} value={amount} onChange={onAmount} required maxLength={24} />
    </>
  );
}

/** A column of amounts, by their currencies' digits; not sorted: they may be of several currencies. none: what stands
 * where there is no amount to have, else it reads as not recorded. */
export function moneyColumn<T extends object>(id: string, header: string, of: (row: T) => FinMoney | null | undefined, none?: string): Column<T> {
  return { id, header, enableSorting: false, accessorFn: () => '', cell: (c: { row: { original: T } }) => { const m = of(c.row.original); return !m && none !== undefined ? none : <MinorMoney m={m} />; } } as Column<T>;
}

/** A rate kept as an integer and its scale, as a decimal without the zeros it does not need. */
export function rateText(rate = 0, scale = 0): string {
  return majorText(rate, scale).replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '');
}

/** The rate an amount was converted at: one unit of from in to, its kind and its source; nothing for no conversion. */
export function fxText(fx: Fx | null | undefined, from: string | undefined, to: string | undefined, name: (field: string, value?: string | null) => string): string {
  if (!fx?.rate) return '';
  return f.fx(from ?? '', rateText(fx.rate, fx.scale), to ?? '', name('fin.rate.type', fx.rate_type), fx.source ?? '');
}

/** A tax rate in basis points as a percentage: 600 is 6%. */
export function percent(bp = 0): string {
  return `${rateText(bp, 2)}%`;
}

/** A line's tax as FIN froze it: the treatment, and its rate when it is taxed. */
export function taxText(t: { treatment?: string; rate_bp?: number }, name: (field: string, value?: string | null) => string): string {
  return t.treatment ? `${name('fin.tax.treatment', t.treatment)}${t.rate_bp ? ` ${percent(t.rate_bp)}` : ''}` : '';
}

/** The debtor's fapiao records with a legal entity, the latest first. */
export const debtorFapiaoQuery = (entity: string, debtor: string) => ({
  queryKey: ['fin-fapiao-list', 'debtor', entity, debtor],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: FapiaoRecord[] }>(`/v1/fin/legal-entities/${enc(entity)}/debtors/${enc(debtor)}/fapiao`, signal)).data.items ?? [],
  enabled: !!entity && !!debtor,
});

/** An amount as a CSV has it: a decimal of the major unit, or its minor units, so marked, while the digits are unknown. */
export function csvAmount(m: FinMoney | undefined | null, digits: (c: string) => number | undefined): string {
  if (!m?.currency) return '';
  const d = digits(m.currency);
  return d === undefined ? zhCN.lists.minorUnits(m.minor ?? 0, m.currency) : majorText(m.minor ?? 0, d);
}

/** The references FIN keeps of a paper: letters, digits, space and . _ : / # -, 200 characters at most. */
export function referenceProblem(label: string, value: string): string | null {
  const v = value.trim();
  if (!v) return zhCN.command.required(label);
  return /^[A-Za-z0-9][A-Za-z0-9 ._:/#-]{0,199}$/.test(v) ? null : f.referenceWrong(label);
}

/** A bank account as those who do not work with it see it: its last four characters. */
export function maskedAccount(account?: string): string {
  const a = (account ?? '').replace(/\s/g, '');
  return a ? f.accountEnds(a.slice(-4)) : '';
}

export function JobLink({ id }: { id?: string }) {
  return id ? <Link to="/jobs/$id" params={{ id }} className="text-idpxyz-accent underline">{id}</Link> : null;
}

/** A note by its number, opening its page. */
export function NoteLink({ id, number }: { id?: string; number?: string }) {
  return id ? <Link to="/debtor-invoices/$id" params={{ id }} title={id} className="text-idpxyz-accent underline whitespace-nowrap">{number || id}</Link> : null;
}

export function ShipmentLink({ id }: { id?: string }) {
  return id ? <Link to="/shipments/$id" params={{ id }} className="text-idpxyz-accent underline">{id}</Link> : null;
}

/** Lines to choose, each a checkbox with what it is; a line that cannot be chosen says why. */
export function ChooseLines<T>({ label, lines, keyOf, chosen, onChange, text, why }: {
  label: string; lines: T[]; keyOf: (l: T) => string; chosen: ReadonlySet<string>; onChange: (next: Set<string>) => void; text: (l: T) => React.ReactNode; why?: (l: T) => string | null;
}) {
  const id = useId();
  return (
    <fieldset className="flex flex-col gap-1" aria-labelledby={id}>
      <legend id={id} className="text-[14px] mb-1">{label}</legend>
      {lines.map((l) => {
        const k = keyOf(l);
        const no = why?.(l) ?? null;
        return (
          <label key={k} className={`flex items-start gap-2 text-[14px] ${no ? 'text-idpxyz-textMuted' : ''}`}>
            <input type="checkbox" className="mt-1" checked={!no && chosen.has(k)} disabled={!!no}
              onChange={(e) => { const next = new Set(chosen); if (e.target.checked) next.add(k); else next.delete(k); onChange(next); }} />
            <span className="flex flex-wrap gap-x-3">{text(l)}{no && <span>{no}</span>}</span>
          </label>
        );
      })}
    </fieldset>
  );
}
