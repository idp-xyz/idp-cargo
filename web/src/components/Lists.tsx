import { useId, useMemo, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../api/schema';
import { getJSON } from '../api/http';
import { legalEntitiesQuery, useLegalEntity, verifiedOf } from '../api/entity';
import { zhCN } from '../i18n/zh-CN';
import { ProblemView } from './ProblemView';
import { SelectField } from './Fields';
import { currenciesQuery } from './Values';
import { serverNow } from '../api/clock';

// The business lists and their forms (验收标准_阶段11_界面.md 十二 4, 8): a page at a time from the API ({items, next},
// after and limit), narrowed by filters kept in the address, the legal entity the title bar's by default; weights in kg
// and volumes in m³ turned into the unit a record already uses; amounts by their currency's digits.

const l = zhCN.lists;

/** A list the API answers a page at a time: its rows so far, the query, and "加载更多" when there is a next page. */
export function usePaged<T>(name: string, path: string, params: Record<string, string>) {
  const q = useInfiniteQuery({
    queryKey: [name, params],
    initialPageParam: '',
    queryFn: async ({ pageParam, signal }) => {
      const qs = new URLSearchParams({ limit: '50' });
      for (const [k, v] of Object.entries(params)) if (v) qs.set(k, v);
      if (pageParam) qs.set('after', pageParam);
      return (await getJSON<{ items?: T[]; next?: string }>(`${path}?${qs}`, signal)).data;
    },
    getNextPageParam: (last) => last.next || undefined,
  });
  const rows = useMemo(() => q.data?.pages.flatMap((p) => p.items ?? []) ?? [], [q.data]);
  return { q, rows, more: q.hasNextPage ? { loading: q.isFetchingNextPage, load: () => void q.fetchNextPage() } : undefined };
}

/** A list page: its title, filters and operations above, the table (or its loading or problem) below. */
export function ListLayout(props: { title: string; filters: ReactNode; actions?: ReactNode; state: { isPending: boolean; isError: boolean; error: unknown; refetch: () => unknown }; children: ReactNode }) {
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 py-3 border-b border-idpxyz-border flex flex-wrap items-end gap-3">
        <h1 className="text-[18px] font-medium text-idpxyz-textBright mr-4">{props.title}</h1>
        {props.filters}
        <div className="ml-auto flex gap-2">{props.actions}</div>
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-4">
        {props.state.isPending ? <LoadingState title={zhCN.states.loading} /> : props.state.isError ? <ProblemView error={props.state.error} onRetry={() => void props.state.refetch()} /> : props.children}
      </div>
    </div>
  );
}

const box = 'h-9 rounded border border-idpxyz-border bg-idpxyz-inputBg px-2 text-[14px]';

export function FilterSelect({ label, value, onChange, options, any = l.any }: { label: string; value: string; onChange: (v: string) => void; options: { value: string; label: string }[]; /** null: one of the options is always chosen */ any?: string | null }) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-[13px] text-idpxyz-textMuted">{label}</label>
      <select id={id} className={box} value={value} onChange={(e) => onChange(e.target.value)}>
        {any !== null && <option value="">{any}</option>}
        {options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
      </select>
    </div>
  );
}

/** A text filter applied when the form is submitted (Enter or 筛选). */
export function FilterText({ label, value, onChange, width = 'w-36', type = 'text' }: { label: string; value: string; onChange: (v: string) => void; width?: string; type?: 'text' | 'date' }) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-[13px] text-idpxyz-textMuted">{label}</label>
      <input id={id} type={type} className={`${box} ${width}`} value={value} onChange={(e) => onChange(e.target.value)} />
    </div>
  );
}

/** The filter form: text fields are kept as typed and applied together on submit; selects apply at once. */
export function FilterForm({ onApply, children }: { onApply: () => void; children: ReactNode }) {
  return (
    <form className="flex flex-wrap items-end gap-2 text-[14px]" onSubmit={(e) => { e.preventDefault(); onApply(); }}>
      {children}
      <Button type="submit" variant="outline" className="h-9 text-[14px]">{l.filter}</Button>
    </form>
  );
}

/** The legal entity a list narrows by: the address's (ALL: every one), else the title bar's. */
export function useEntityFilter(param: string | undefined): { value: string; options: { value: string; label: string }[] } {
  const current = useLegalEntity();
  const les = useQuery(legalEntitiesQuery);
  const value = param === 'ALL' ? '' : (param ?? current);
  return { value, options: verifiedOf(les.data?.data.items).map((e) => ({ value: e.legal_entity_id ?? '', label: zhCN.withNote(e.registered_name ?? '', e.legal_entity_id ?? '') })) };
}

export function EntityFilter({ param, onChange }: { param: string | undefined; onChange: (v: string) => void }) {
  const f = useEntityFilter(param);
  return <FilterSelect label={l.legalEntity} value={f.value} options={f.options} any={l.anyEntity} onChange={(v) => onChange(v || 'ALL')} />;
}

/** A legal entity field of a new record: the verified ones, the title bar's chosen at first. */
export function EntityField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const les = useQuery(legalEntitiesQuery);
  return (
    <SelectField label={l.legalEntity} value={value} onChange={onChange} empty=""
      options={verifiedOf(les.data?.data.items).map((e) => ({ value: e.legal_entity_id ?? '', label: zhCN.withNote(e.registered_name ?? '', e.legal_entity_id ?? '') }))} />
  );
}

type PartySummary = components['schemas']['org.PartySummary'];

/** The active parties with a role (CUSTOMER, CARRIER...; '' any), as options: 200 at most, the first page of ORG's list. */
export function useParties(role: string) {
  const q = useQuery({
    queryKey: ['parties', 'ACTIVE', role, 'options'],
    queryFn: async ({ signal }) => (await getJSON<{ parties?: PartySummary[] }>(`/v1/parties?status=ACTIVE${role ? `&role_code=${encodeURIComponent(role)}` : ''}&limit=200`, signal)).data.parties ?? [],
    staleTime: 60_000,
  });
  return (q.data ?? []).map((p) => ({ value: p.party_id ?? '', label: zhCN.withNote(p.legal_name ?? '', p.party_id ?? '') }));
}

export function PartyField({ label, role, value, onChange }: { label: string; role: string; value: string; onChange: (v: string) => void }) {
  const options = useParties(role);
  return <SelectField label={label} value={value} onChange={onChange} empty="" options={options} hint={options.length === 0 ? l.noParties : undefined} />;
}

/** A day (YYYY-MM-DD) as the instant it starts in China time; '' when empty, null when not a day. */
export function dayStart(d: string): string | null {
  const s = d.trim();
  if (!s) return '';
  if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return null;
  const t = new Date(`${s}T00:00:00+08:00`);
  return Number.isNaN(t.getTime()) ? null : t.toISOString();
}

/** The instant the day after d starts in China time: the exclusive end of a range "to d". */
export function dayAfter(d: string): string | null {
  const start = dayStart(d);
  if (!start) return start;
  return new Date(new Date(start).getTime() + 86_400_000).toISOString();
}

/** A local date and time (the datetime-local input, China time) as an instant; '' when empty, null when not one. */
export function localInstant(v: string): string | null {
  const s = v.trim();
  if (!s) return '';
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?$/.test(s)) return null;
  const t = new Date(`${s.length === 16 ? `${s}:00` : s}+08:00`);
  return Number.isNaN(t.getTime()) ? null : t.toISOString();
}

// --- quantities: kg and m³ as people type them, in the unit a record keeps ---

export type Qty = { unit?: string; amount?: number };

/** grams in one unit of weight, cm³ in one unit of volume (UN/ECE Rec 20) */
const gramsPer: Record<string, number> = { GRM: 1, KGM: 1000, TNE: 1_000_000 };
const cm3Per: Record<string, number> = { CMQ: 1, DMQ: 1000, LTR: 1000, MTQ: 1_000_000 };

/** A decimal number with at most `places` decimals as an integer of 10^-places; null when it is not one. */
function scaled(text: string, places: number): number | null {
  const m = /^(\d+)(?:\.(\d+))?$/.exec(text.trim());
  if (!m || (m[2] ?? '').length > places) return null;
  const n = Number(m[1]) * 10 ** places + Number((m[2] ?? '').padEnd(places, '0') || '0');
  return Number.isSafeInteger(n) ? n : null;
}

/** A weight typed in kg as a quantity in unit (KGM unless the record uses another); a message when it is not exact in it. */
export function weightOf(kg: string, unit = 'KGM'): Qty | string {
  const g = scaled(kg, 3);
  const per = gramsPer[unit];
  if (g === null || per === undefined) return l.qty.notKg;
  if (g % per !== 0) return l.qty.finer(unit);
  return { unit, amount: g / per };
}

/** A volume typed in m³ as a quantity in unit (DMQ unless the record uses another); none for an empty text. */
export function volumeOf(m3: string, unit = 'DMQ'): Qty | string | undefined {
  if (!m3.trim()) return undefined;
  const cm3 = scaled(m3, 6);
  const per = cm3Per[unit];
  if (cm3 === null || per === undefined) return l.qty.notM3;
  if (cm3 % per !== 0) return l.qty.finer(unit);
  return { unit, amount: cm3 / per };
}

/** A quantity as kg or m³ text, for a form's first value; '' for none or an unknown unit. */
export function qtyText(q: Qty | null | undefined): string {
  if (!q?.unit || q.amount === undefined) return '';
  if (gramsPer[q.unit] !== undefined) return String((q.amount * gramsPer[q.unit]!) / 1000);
  if (cm3Per[q.unit] !== undefined) return String((q.amount * cm3Per[q.unit]!) / 1_000_000);
  return '';
}

/** A quantity as people read it: kg or m³, else its amount and unit; 未登记 for none. */
export function QtyView({ q }: { q?: Qty | null }) {
  if (!q?.unit || q.amount === undefined || q.amount === null) return <span className="text-idpxyz-textMuted">{zhCN.values.unset}</span>;
  const t = qtyText(q);
  return <span className="tabular-nums whitespace-nowrap">{t ? `${t} ${gramsPer[q.unit] !== undefined ? l.qty.kg : l.qty.m3}` : `${q.amount} ${q.unit}`}</span>;
}

// --- money: amounts typed in their currency's major unit ---

/** A currency's minor digits from the reference data; undefined while it is not read or for a currency it does not
 * list: a form never guesses them (V2.181's review, M4: 2 for JPY would record its amounts 100 times too large). */
export function useCurrencyDigits(): (currency: string) => number | undefined {
  const q = useQuery(currenciesQuery);
  return (currency: string) => q.data?.items?.find((c) => c.code === currency)?.minor_digits;
}

/** The reference data's currencies, as options. */
export function useCurrencyOptions(): { value: string; label: string }[] {
  const q = useQuery(currenciesQuery);
  return (q.data?.items ?? []).map((c) => ({ value: c.code ?? '', label: c.code ?? '' }));
}

/** Today's date (YYYY-MM-DD) in China time on the server's clock. */
export function today(offsetDays = 0): string {
  return new Date(Date.parse(serverNow()) + offsetDays * 86_400_000 + 8 * 3_600_000).toISOString().slice(0, 10);
}

/** The last day of a half-open validity ending at `until` (exclusive): the instant just before it. */
export function lastDay(until?: string | null): string | undefined {
  if (!until || until.startsWith('0001')) return undefined;
  const t = Date.parse(until);
  return Number.isNaN(t) ? until : new Date(t - 1).toISOString();
}

/** An amount typed as a decimal (at most `digits` decimals) in minor units; null when it is not one. Commas are taken
 * between thousands only: "12,50" is no amount, never 1250 (V2.190's review, M4). */
export function minorOf(text: string, digits: number): number | null {
  const t = text.trim();
  return !t.includes(',') || /^\d{1,3}(,\d{3})+(\.\d+)?$/.test(t) ? scaled(t.replace(/,/g, ''), digits) : null;
}

/** Minor units as the decimal text of the major unit. */
export function majorText(minor: number, digits: number): string {
  if (digits === 0) return String(minor);
  const neg = minor < 0;
  const s = String(Math.abs(minor)).padStart(digits + 1, '0');
  return `${neg ? '-' : ''}${s.slice(0, -digits)}.${s.slice(-digits)}`;
}

/** An amount as people read it, "12,345.00 CNY"; its minor units, so marked, while the currency's digits are unknown. */
export function moneyText(minor: number, currency: string, d: number | undefined): string {
  if (d === undefined) return l.minorUnits(minor, currency);
  return `${majorText(minor, d).replace(/^(-?)(\d+)/, (_, s: string, i: string) => s + i.replace(/\B(?=(\d{3})+(?!\d))/g, ','))} ${currency}`;
}

/** {currency, minor} as people read it, by the currency's digits (its minor units, so marked, while they are unknown). */
export function MinorMoney({ m }: { m?: { currency?: string; minor?: number } | null }) {
  const digits = useCurrencyDigits();
  if (!m?.currency || m.minor === undefined || m.minor === null) return <span className="text-idpxyz-textMuted">{zhCN.values.unset}</span>;
  return <span className="tabular-nums whitespace-nowrap">{moneyText(m.minor, m.currency, digits(m.currency))}</span>;
}

/** A new record's id as the client names it (验收标准_阶段11_界面.md 四: "前缀-日期-随机码", such as CON-20261223-7KQ2M). */
export function newId(prefix: string): string {
  const alphabet = '23456789ABCDEFGHJKLMNPQRSTUVWXYZ';
  const bytes = new Uint8Array(5);
  crypto.getRandomValues(bytes);
  return `${prefix}-${today().replace(/-/g, '')}-${Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('')}`;
}

/** A local date-time input's value (China time) for an instant; '' for none. */
export function localValue(at?: string | null): string {
  if (!at || at.startsWith('0001')) return '';
  const t = Date.parse(at);
  return Number.isNaN(t) ? '' : new Date(t + 8 * 3_600_000).toISOString().slice(0, 16);
}
