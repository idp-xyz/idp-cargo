import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateField, DateTimeField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { Already, Facts, Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { localInstant, minorOf, moneyText, today, useCurrencyDigits, useCurrencyOptions } from '../../components/Lists';
import { Exceptions, Rules } from '../settings/rules';
import { AfterTheFact, finRules } from './rule-settings';
import { EntityPage } from './entity-page';
import { useChargeCodes } from './job-commands';
import { refreshFinance } from './jobs';
import { monthAfter } from './periods';
import { amountOf, enc, moneyColumn, percent, policyQuery, rateText, reread, taxText, withValue, type FinancePolicy } from './shared';
import type { Digits } from './settling';

// 财务设置 (验收标准_阶段11_界面.md 二十五 7 to 10): what a legal entity's money rests on. Its functional currency and book, fixed
// once; the variance its invoices may have, loosened only by two people; the exchange rates; how each charge is taxed; the
// numbers of its notes. The rules a tenant chooses, their review and their exceptions are in rule-settings.tsx.

const s = zhCN.finSettings;
type Threshold = components['schemas']['fin.VarianceThreshold'];
type Rate = components['schemas']['fin.ExchangeRateEntry'];
type Tax = components['schemas']['fin.ChargeTaxTreatment'];
type Series = components['schemas']['fin.InvoiceSeries'];

export function FinSettingsPage() {
  const allowed = useCan();
  const deciding = allowed('fin:ConfigureSettings') || allowed('fin:ApproveSettings');
  if (!allowed('fin:Read') && !deciding) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return (
    <EntityPage title={s.title} to="/fin-settings" tabs={[
      { id: 'policy', label: s.tabs.policy, content: (e) => <WithPolicy entity={e} without>{(x) => <Policy {...x} />}</WithPolicy> },
      { id: 'rates', label: s.tabs.rates, content: (e) => <WithPolicy entity={e}>{(x) => <Rates {...x} />}</WithPolicy> },
      { id: 'tax', label: s.tabs.tax, content: (e) => <WithPolicy entity={e}>{(x) => <Taxes {...x} />}</WithPolicy> },
      { id: 'series', label: s.tabs.series, content: (e) => <WithPolicy entity={e}>{(x) => <Numbers {...x} />}</WithPolicy> },
      { id: 'rules', label: s.tabs.rules, whole: true, content: (e) => <Rules key={e} set={finRules} entity={e} /> },
      ...(allowed('fin:ReadProfit') ? [{ id: 'after', label: s.tabs.after, content: (e: string) => <AfterTheFact entity={e} /> }] : []),
      ...(allowed('fin:ApproveSettings') || allowed('fin:ReviewSettingsExceptions') ? [{ id: 'exceptions', label: s.tabs.exceptions, whole: true, content: () => <Exceptions set={finRules} /> }] : []),
    ]} />
  );
}

/** What a panel of the policy needs: the policy, and a command on it with the revision the person sees. */
interface Panel { entity: string; policy: FinancePolicy; command: (rest: string) => { path: string; revision: string | null; onReload: () => Promise<string | null> } }

/** The policy, read once for its panels; what needs one says so while there is none, and may open it. */
function WithPolicy({ entity, without, children }: { entity: string; without?: boolean; children: (x: Panel) => ReactNode }) {
  const allowed = useCan();
  const q = useQuery(policyQuery(entity));
  const [opening, setOpening] = useState(false);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.data === undefined) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  if (q.data === null)
    return (
      <>
        <p role="status" className="mb-4 rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">{s.noPolicy}</p>
        {without && allowed('fin:OpenFinancePolicy') && <Button variant="outline" className="text-[14px]" onClick={() => setOpening(true)}>{s.policy.open}</Button>}
        {opening && <OpenPolicyDialog entity={entity} onClose={() => setOpening(false)} />}
      </>
    );
  const { data: policy, etag } = q.data;
  return <>{children({ entity, policy, command: (rest) => ({ path: `/v1/fin/legal-entities/${enc(entity)}/${rest}`, revision: etag, onReload: () => reread(q.refetch) }) })}</>;
}

function OpenPolicyDialog({ entity, onClose }: { entity: string; onClose: () => void }) {
  const qc = useQueryClient();
  const currencies = useCurrencyOptions();
  const [currency, setCurrency] = useState('CNY');
  const [book, setBook] = useState('');
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={s.policy.open} description={s.policy.openNote} path={`/v1/fin/legal-entities/${enc(entity)}/policy`} submitLabel={s.policy.open}
      body={() => missing([[s.policy.currency, currency], [s.policy.book, book]]) ?? { functional_currency: currency, book_code: book.trim() }} onDone={() => { refreshFinance(qc); onClose(); }} onRefused={() => refreshFinance(qc)}>
      <SelectField label={s.policy.currency} value={currency} onChange={setCurrency} options={withValue(currencies, currency)} />
      <TextField label={s.policy.book} hint={s.policy.bookHint} value={book} onChange={setBook} required maxLength={32} />
    </CommandDialog>
  );
}

/** What a panel's dialogs share: which is open, what was done, and reading again after it. */
function useDialogs<T>() {
  const qc = useQueryClient();
  const [dialog, setDialog] = useState<T | null>(null);
  const [notice, setNotice] = useState('');
  const close = () => setDialog(null);
  return {
    dialog, notice,
    show: (d: T) => { setNotice(''); setDialog(d); },
    common: (done: string) => ({ open: true, onOpenChange: (v: boolean) => { if (!v) close(); }, onDone: () => { setNotice(done); close(); refreshFinance(qc); } }),
  };
}

const whoWhen = (by?: string, at?: string | null) => (isSet(at) ? <span>{who(by)} · <DateTime at={at} /></span> : null);

// --- the currency, the book and the variance threshold ---

/** A percentage typed with at most two decimals, in basis points; null when it is not one or above max. */
export function basisPoints(text: string, max: number): number | null {
  const t = text.trim();
  const bp = /^\d{1,3}(\.\d{1,2})?$/.test(t) ? minorOf(t, 2) : null;
  return bp !== null && bp <= max ? bp : null;
}

/** A threshold's body as FIN takes it: an amount of zero or more in the functional currency, and a part of the accrual. */
export function thresholdBody(amount: string, rate: string, currency: string, digits: Digits): Record<string, unknown> | string {
  const m = missing([[s.threshold.cols.amount, amount], [s.threshold.cols.rate, rate]]);
  if (m) return m;
  const a = amountOf(amount, currency, digits);
  if (typeof a === 'string') return zhCN.finance.titled(s.threshold.cols.amount, a);
  const bp = basisPoints(rate, 10_000);
  return bp === null ? s.threshold.percentWrong : { amount: a.minor, rate_bp: bp };
}

type ThresholdDialog = 'propose' | { approve: number } | { refuse: number };

function Policy({ entity, policy, command }: Panel) {
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const digits = useCurrencyDigits();
  const d = useDialogs<ThresholdDialog>();
  const currency = policy.functional_currency ?? '';
  const versions = policy.variance_thresholds ?? [];
  const waiting = versions.find((v) => v.version === policy.proposed_threshold);
  const inForce = versions.find((v) => v.version === policy.in_force_threshold);
  const text = (v?: Threshold) => (v ? s.threshold.is(moneyText(v.amount?.minor ?? 0, currency, digits(currency)), percent(v.rate_bp)) : s.threshold.none);
  const columns: Column<Threshold>[] = [
    { id: 'version', header: s.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
    moneyColumn('amount', s.threshold.cols.amount, (v) => v.amount),
    { id: 'rate', header: s.threshold.cols.rate, accessorFn: (v) => v.rate_bp ?? 0, sortFn: 'basic', cell: (c) => percent(c.row.original.rate_bp) },
    { id: 'status', header: s.state, accessorFn: (v) => enums.name('fin.threshold.status', v.status), cell: (c) => {
      const v = c.row.original;
      return v.version === policy.in_force_threshold ? <Tag tone="info">{s.threshold.inForce}</Tag> : <Tag tone={v.status === 'PROPOSED' ? 'warning' : 'neutral'}>{enums.name('fin.threshold.status', v.status)}</Tag>;
    } },
    { id: 'by', header: s.by, accessorFn: (v) => v.set_at ?? '', cell: (c) => whoWhen(c.row.original.set_by, c.row.original.set_at) },
    { id: 'decided', header: s.threshold.cols.decided, accessorFn: (v) => (isSet(v.decided_at) ? v.decided_at : ''), cell: (c) => (c.row.original.automatic ? s.threshold.automatic : whoWhen(c.row.original.decided_by, c.row.original.decided_at)) },
    { id: 'why', header: zhCN.reason.label, accessorFn: (v) => v.refuse_reason ?? '' },
  ];
  return (
    <>
      <Notice>{d.notice}</Notice>
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[[zhCN.lists.legalEntity, entity], [s.policy.currency, currency], [s.policy.book, policy.book_code], [s.threshold.title, text(inForce)]]} />
      </Section>
      <Section title={s.threshold.title} actions={!waiting && allowed('fin:SetCostVarianceThreshold') && <Button variant="outline" className="text-[14px]" onClick={() => d.show('propose')}>{s.threshold.propose}</Button>}>
        <p className="text-[13px] text-idpxyz-textMuted">{s.threshold.note}</p>
        {waiting && (
          <div role="status" className="rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2 flex flex-wrap items-center gap-2">
            <span>{s.threshold.waiting(waiting.version ?? 0)}{text(waiting)}</span>
            {allowed('fin:ApproveSettings') && (waiting.set_by === actor ? <span>{s.threshold.own}</span> : (
              <>
                <Button variant="outline" className="text-[13px]" aria-label={s.threshold.approveOf(waiting.version ?? 0)} onClick={() => d.show({ approve: waiting.version ?? 0 })}>{s.threshold.approve}</Button>
                <Button variant="outline" className="text-[13px]" aria-label={s.threshold.refuseOf(waiting.version ?? 0)} onClick={() => d.show({ refuse: waiting.version ?? 0 })}>{s.threshold.refuse}</Button>
              </>
            ))}
          </div>
        )}
        {versions.length > 0 && <DataTable caption={s.threshold.title} columns={columns} rows={[...versions].reverse()} rowKey={(v) => String(v.version)} />}
      </Section>
      {d.dialog === 'propose' && <ProposeThreshold {...d.common(s.threshold.done.propose)} {...command('variance-thresholds')} currency={currency} now={text(inForce)} />}
      {d.dialog && typeof d.dialog === 'object' && <DecideThreshold key={JSON.stringify(d.dialog)} what={d.dialog} versions={versions} text={text} common={(done) => d.common(done)} command={command} />}
    </>
  );
}

type Open = { open: boolean; onOpenChange: (v: boolean) => void; onDone: () => void };
type Command = ReturnType<Panel['command']>;

function ProposeThreshold({ currency, now, ...common }: Open & Command & { currency: string; now: string }) {
  const digits = useCurrencyDigits();
  const [amount, setAmount] = useState('');
  const [rate, setRate] = useState('');
  return (
    <CommandDialog {...common} title={s.threshold.propose} description={s.threshold.proposeNote} body={() => thresholdBody(amount, rate, currency, digits)}>
      <p>{zhCN.finance.titled(s.threshold.inForce, now)}</p>
      <TextField label={zhCN.withNote(s.threshold.cols.amount, currency)} value={amount} onChange={setAmount} required maxLength={24} />
      <TextField label={s.threshold.cols.rate} hint={s.threshold.percentHint} value={rate} onChange={setRate} required maxLength={6} />
    </CommandDialog>
  );
}

function DecideThreshold({ what, versions, text, common, command }: { what: { approve: number } | { refuse: number }; versions: readonly Threshold[]; text: (v?: Threshold) => string; common: (done: string) => Open; command: Panel['command'] }) {
  const [reason, setReason] = useState('');
  const approving = 'approve' in what;
  const no = approving ? what.approve : what.refuse;
  const v = versions.find((x) => x.version === no);
  const already = v && v.status !== 'PROPOSED' ? s.threshold.decidedAlready(who(v.decided_by)) : undefined;
  return (
    <CommandDialog {...common(approving ? s.threshold.done.approve : s.threshold.done.refuse)} {...command(`variance-thresholds/${no}/${approving ? 'approve' : 'refuse'}`)} title={approving ? s.threshold.approveOf(no) : s.threshold.refuseOf(no)}
      description={s.threshold.note} submitLabel={approving ? s.threshold.approve : s.threshold.refuse} body={() => already ?? (approving ? {} : (reasonProblem(reason) ?? { reason: reason.trim() }))}>
      <Already text={already} />
      <p>{text(v)}</p>
      {!approving && <ReasonField value={reason} onChange={setReason} maxLength={500} />}
    </CommandDialog>
  );
}

// --- the exchange rates ---

/** Whether a rate is in force, still to come or over. */
export function rateState(r: Rate, now: string): 'NOW' | 'LATER' | 'PAST' {
  const at = Date.parse(now);
  return Date.parse(r.valid_until ?? '') <= at ? 'PAST' : Date.parse(r.valid_from ?? '') > at ? 'LATER' : 'NOW';
}

/** A rate typed as a decimal, as FIN keeps it: an integer and how many of its digits are decimals. */
export function rateOf(text: string): { rate: number; scale: number } | null {
  const m = /^(\d{1,9})(?:\.(\d{1,12}))?$/.exec(text.trim());
  const typed = m ? `${m[1]}${m[2] ?? ''}` : '';
  const rate = Number(typed);
  return m && typed.replace(/^0+/, '').length <= 15 && rate > 0 ? { rate, scale: (m[2] ?? '').length } : null;
}

export interface RateForm { type: string; from: string; rate: string; validFrom: string; validUntil: string; source: string }

/** A rate's body as FIN takes it: both currencies' digits, and a period of at most a year, its end not included. */
export function rateBody(x: RateForm, functional: string, digits: Digits): Record<string, unknown> | string {
  const m = missing([[s.rates.from, x.from], [s.rates.rate, x.rate], [s.rates.validFrom, x.validFrom], [s.rates.validUntil, x.validUntil], [s.rates.source, x.source]]);
  if (m) return m;
  const rate = rateOf(x.rate);
  if (!rate) return s.rates.rateWrong;
  const [from, until] = [localInstant(x.validFrom), localInstant(x.validUntil)];
  const days = (Date.parse(until ?? '') - Date.parse(from ?? '')) / 86_400_000;
  if (!from || !until || !(days > 0 && days <= 366)) return s.rates.periodWrong;
  const [fromDigits, toDigits] = [digits(x.from), digits(functional)];
  if (fromDigits === undefined || toDigits === undefined) return zhCN.states.loading;
  return { rate_type: x.type, from: x.from, ...rate, from_digits: fromDigits, to_digits: toDigits, valid_from: from, valid_until: until, source: x.source.trim() };
}

function Rates({ policy, command }: Panel) {
  const enums = useEnums();
  const allowed = useCan();
  const d = useDialogs<'record' | { end: number }>();
  const [all, setAll] = useState(false);
  const now = serverNow();
  const functional = policy.functional_currency ?? '';
  const reads = (r: Rate) => s.rates.reads(r.from ?? '', rateText(r.rate, r.scale), functional);
  const rows = [...(policy.rates ?? [])].reverse().filter((r) => all || rateState(r, now) !== 'PAST');
  const columns: Column<Rate>[] = [
    { id: 'no', header: s.rates.cols.no, accessorFn: (r) => r.entry_no ?? 0, sortFn: 'basic' },
    { id: 'type', header: s.rates.cols.type, accessorFn: (r) => enums.name('fin.rate.type', r.rate_type) },
    { id: 'rate', header: s.rates.cols.rate, accessorFn: reads },
    { id: 'from', header: s.from, accessorFn: (r) => r.valid_from ?? '', cell: (c) => <DateTime at={c.row.original.valid_from} /> },
    { id: 'until', header: s.until, accessorFn: (r) => r.valid_until ?? '', cell: (c) => <DateTime at={c.row.original.valid_until} /> },
    { id: 'state', header: s.state, accessorFn: (r) => s.rates.states[rateState(r, now)] ?? '', cell: (c) => <Tag tone={rateState(c.row.original, now) === 'NOW' ? 'info' : 'neutral'}>{s.rates.states[rateState(c.row.original, now)]}</Tag> },
    { id: 'source', header: s.rates.cols.source, accessorFn: (r) => r.source ?? '', cell: (c) => <span className="flex flex-col"><span>{c.row.original.source}</span>{c.row.original.ended_by && <span className="text-[13px] text-idpxyz-textMuted">{s.rates.endedWhy(who(c.row.original.ended_by), c.row.original.end_reason ?? '')}</span>}</span> },
    { id: 'by', header: s.by, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => whoWhen(c.row.original.recorded_by, c.row.original.recorded_at) },
    { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => {
      const r = c.row.original;
      return !r.ended_by && rateState(r, now) !== 'PAST' && allowed('fin:EndExchangeRate') ? <Button variant="outline" className="text-[13px]" aria-label={s.rates.endOf(r.entry_no ?? 0)} onClick={() => d.show({ end: r.entry_no ?? 0 })}>{s.rates.end}</Button> : null;
    } },
  ];
  return (
    <>
      <Notice>{d.notice}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{s.rates.note}</p>
      <div className="mb-2 flex gap-2">
        {allowed('fin:RecordExchangeRate') && <Button variant="outline" className="text-[14px]" onClick={() => d.show('record')}>{s.rates.record}</Button>}
        <Button variant="outline" className="text-[14px]" aria-pressed={all} onClick={() => setAll(!all)}>{all ? s.rates.current : s.rates.all}</Button>
      </div>
      {rows.length === 0 ? <p role="status">{s.rates.none}</p> : <DataTable caption={s.tabs.rates} columns={columns} rows={rows} rowKey={(r) => String(r.entry_no)} widthsKey="fin-rates" />}
      {d.dialog === 'record' && <RecordRate {...d.common(s.rates.done.record)} {...command('exchange-rates')} functional={functional} />}
      {d.dialog && typeof d.dialog === 'object' && <EndRate {...d.common(s.rates.done.end)} {...command(`exchange-rates/${d.dialog.end}/end`)} rate={(policy.rates ?? []).find((r) => r.entry_no === (d.dialog as { end: number }).end)} reads={reads} />}
    </>
  );
}

function RecordRate({ functional, ...common }: Open & Command & { functional: string }) {
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const currencies = useCurrencyOptions().filter((c) => c.value !== functional);
  const [x, setX] = useState<RateForm>(() => ({ type: 'ESTIMATE', from: '', rate: '', validFrom: `${today()}T00:00`, validUntil: `${monthAfter(today().slice(0, 7))}-01T00:00`, source: '' }));
  const set = (patch: Partial<RateForm>) => setX((was) => ({ ...was, ...patch }));
  const rate = rateOf(x.rate);
  return (
    <CommandDialog {...common} title={s.rates.record} description={s.rates.recordNote} body={() => rateBody(x, functional, digits)}>
      <SelectField label={s.rates.cols.type} value={x.type} onChange={(v) => set({ type: v })} options={enums.options('fin.rate.type')} />
      <SelectField label={s.rates.from} value={x.from} onChange={(v) => set({ from: v })} empty="" options={currencies} />
      <TextField label={s.rates.rate} hint={s.rates.rateHint(x.from, functional)} value={x.rate} onChange={(v) => set({ rate: v })} required maxLength={22} />
      {x.from && rate && <p><strong>{s.rates.reads(x.from, rateText(rate.rate, rate.scale), functional)}</strong></p>}
      <DateTimeField label={s.rates.validFrom} value={x.validFrom} onChange={(v) => set({ validFrom: v })} />
      <DateTimeField label={s.rates.validUntil} hint={s.rates.untilHint} value={x.validUntil} onChange={(v) => set({ validUntil: v })} />
      <TextField label={s.rates.source} hint={s.rates.sourceHint} value={x.source} onChange={(v) => set({ source: v })} required maxLength={200} />
    </CommandDialog>
  );
}

function EndRate({ rate, reads, ...common }: Open & Command & { rate?: Rate; reads: (r: Rate) => string }) {
  const [until, setUntil] = useState('');
  const [reason, setReason] = useState('');
  const already = rate?.ended_by ? s.rates.endedAlready(who(rate.ended_by)) : undefined;
  const body = () => {
    const at = localInstant(until);
    if (already) return already;
    if (!at || !rate || Date.parse(at) <= Date.parse(rate.valid_from ?? '') || Date.parse(at) >= Date.parse(rate.valid_until ?? '')) return s.rates.endWrong;
    return reasonProblem(reason) ?? { valid_until: at, reason: reason.trim() };
  };
  return (
    <CommandDialog {...common} title={s.rates.endOf(rate?.entry_no ?? 0)} description={s.rates.endNote} submitLabel={s.rates.end} body={body}>
      <Already text={already} />
      {rate && <p>{reads(rate)}{zhCN.sep}<DateTime at={rate.valid_from} />{zhCN.sep}<DateTime at={rate.valid_until} /></p>}
      <DateTimeField label={s.rates.validUntil} hint={s.rates.untilHint} value={until} onChange={setUntil} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

// --- how the charges are taxed ---

/** The version of a code's treatment in force on a day: the latest that has begun. */
export function taxNow(all: readonly Tax[], code: string | undefined, day: string): Tax | undefined {
  return all.filter((t) => t.charge_code === code && (t.effective_from ?? '') <= day).sort((a, b) => (a.effective_from ?? '').localeCompare(b.effective_from ?? '')).at(-1);
}

/** The latest version of a code's treatment, begun or not: the next one starts after it. */
export const taxLatest = (all: readonly Tax[], code: string) => taxNow(all, code, '9999-12-31');

export function taxBody(x: { code: string; treatment: string; rate: string; from: string }, all: readonly Tax[]): Record<string, unknown> | string {
  const m = missing([[s.tax.cols.code, x.code], [s.tax.cols.treatment, x.treatment], [s.tax.cols.from, x.from]]);
  if (m) return m;
  const bp = x.treatment === 'TAXABLE' ? basisPoints(x.rate, 3000) : 0;
  if (bp === null || (x.treatment === 'TAXABLE' && bp < 1)) return s.tax.rateWrong;
  const last = taxLatest(all, x.code);
  if (last && x.from <= (last.effective_from ?? '')) return s.tax.fromWrong(last.effective_from ?? '');
  return { charge_code: x.code, treatment: x.treatment, ...(bp ? { rate_bp: bp } : {}), effective_from: x.from };
}

function Taxes({ policy, command }: Panel) {
  const enums = useEnums();
  const allowed = useCan();
  const codes = useChargeCodes();
  const d = useDialogs<'set'>();
  const all = policy.tax_treatments ?? [];
  const day = today();
  const state = (t: Tax) => ((t.effective_from ?? '') > day ? s.tax.later : taxNow(all, t.charge_code, day)?.version === t.version ? s.tax.now : s.tax.past);
  const label = (code?: string) => codes.find((c) => c.value === code)?.label ?? code ?? '';
  const rows = [...all].sort((a, b) => (a.charge_code ?? '').localeCompare(b.charge_code ?? '') || (b.effective_from ?? '').localeCompare(a.effective_from ?? ''));
  const columns: Column<Tax>[] = [
    { id: 'code', header: s.tax.cols.code, accessorFn: (t) => label(t.charge_code) },
    { id: 'treatment', header: s.tax.cols.treatment, accessorFn: (t) => taxText(t, enums.name) },
    { id: 'from', header: s.tax.cols.from, accessorFn: (t) => t.effective_from ?? '' },
    { id: 'state', header: s.state, accessorFn: state, cell: (c) => <Tag tone={state(c.row.original) === s.tax.now ? 'info' : 'neutral'}>{state(c.row.original)}</Tag> },
    { id: 'by', header: s.by, accessorFn: (t) => t.set_at ?? '', cell: (c) => whoWhen(c.row.original.set_by, c.row.original.set_at) },
  ];
  return (
    <>
      <Notice>{d.notice}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{s.tax.note}</p>
      {allowed('fin:SetChargeTaxTreatment') && <Button variant="outline" className="mb-2 text-[14px]" onClick={() => d.show('set')}>{s.tax.set}</Button>}
      {rows.length === 0 ? <p role="status">{s.tax.none}</p> : <DataTable caption={s.tabs.tax} columns={columns} rows={rows} rowKey={(t) => String(t.version)} widthsKey="fin-tax" />}
      {d.dialog && <SetTax {...d.common(s.tax.done)} {...command('tax-treatments')} all={all} codes={codes} />}
    </>
  );
}

function SetTax({ all, codes, ...common }: Open & Command & { all: readonly Tax[]; codes: { value: string; label: string }[] }) {
  const enums = useEnums();
  const [x, setX] = useState({ code: '', treatment: '', rate: '', from: today() });
  const set = (patch: Partial<typeof x>) => setX((was) => ({ ...was, ...patch }));
  const last = taxLatest(all, x.code);
  return (
    <CommandDialog {...common} title={s.tax.set} description={s.tax.setNote} body={() => taxBody(x, all)}>
      <SelectField label={s.tax.cols.code} value={x.code} onChange={(v) => set({ code: v })} empty="" options={withValue(codes, x.code)} />
      {last && <p>{s.tax.nowIs(taxText(last, enums.name), last.effective_from ?? '')}</p>}
      <SelectField label={s.tax.cols.treatment} value={x.treatment} onChange={(v) => set({ treatment: v })} empty="" options={enums.options('fin.tax.treatment')} />
      {x.treatment === 'TAXABLE' && <TextField label={s.tax.rate} hint={s.tax.rateHint} value={x.rate} onChange={(v) => set({ rate: v })} required maxLength={5} />}
      <DateField label={s.tax.cols.from} value={x.from} onChange={(v) => set({ from: v })} />
    </CommandDialog>
  );
}

// --- the notes' numbers ---

export interface NumberTemplate { prefix: string; width: number; resets: boolean }

/** A numbering template as FIN takes it (foundation/numbering): a literal prefix, date parts, one {seq:N}; null when not one. */
export function templateOf(text: string): NumberTemplate | null {
  const prefix = /^([A-Z0-9][A-Z0-9-]{0,9})\{/.exec(text)?.[1];
  const tokens = Array.from(text.matchAll(/\{([^{}]*)\}/g), (m) => m[1]!);
  const seqs = tokens.filter((t) => t.startsWith('seq'));
  const width = /^seq:([4-9]|10)$/.exec(seqs[0] ?? '')?.[1];
  const dates = tokens.filter((t) => !t.startsWith('seq'));
  const known = dates.every((t) => ['yyyy', 'yy', 'mm', 'q'].includes(t));
  const year = dates.includes('yyyy') || dates.includes('yy');
  if (!prefix || seqs.length !== 1 || !width || !known || (dates.length > 0 && !year) || text.length > 60 || /[{}]/.test(text.replace(/\{[^{}]*\}/g, ''))) return null;
  return { prefix, width: Number(width), resets: dates.length > 0 };
}

/** The number a template gives a sequence value on a day. */
export function numberFrom(text: string, value: number, day: string): string {
  const [y = '', m = ''] = day.split('-');
  return text.replace(/\{([^{}]*)\}/g, (_, t: string) => (t === 'yyyy' ? y : t === 'yy' ? y.slice(2) : t === 'mm' ? m : t === 'q' ? String(Math.ceil(Number(m) / 3)) : String(value).padStart(Number(t.slice(4)), '0')));
}

/** Whether its longest number is one FIN takes (usecases.go's notePattern): what stands between the parts counts too. */
const numbersFit = (text: string, t: NumberTemplate): boolean => /^[0-9A-Z-]{5,20}$/.test(numberFrom(text, 10 ** t.width - 1, '2099-12-31'));

export function seriesBody(x: { kind: string; template: string; first: string; firstDate: string }, others: readonly Series[]): Record<string, unknown> | string {
  const template = x.template.trim();
  const t = templateOf(template);
  if (!x.kind) return zhCN.command.required(s.series.cols.kind);
  if (!t) return s.series.templateWrong;
  if (!numbersFit(template, t)) return s.series.lengthWrong;
  const clash = others.map((o) => templateOf(o.template ?? '')?.prefix ?? '').find((p) => p && (p.startsWith(t.prefix) || t.prefix.startsWith(p)));
  if (clash) return s.series.prefixClash(clash);
  if (!/^[1-9]\d*$/.test(x.first.trim()) || x.first.trim().length > t.width) return s.series.firstWrong;
  const first = Number(x.first.trim());
  const dated = t.resets && first > 1;
  if (dated && !x.firstDate) return zhCN.command.required(s.series.firstDate);
  return { kind: x.kind, template, first_number: first, ...(dated ? { first_period_date: x.firstDate } : {}) };
}

function Numbers({ policy, command }: Panel) {
  const enums = useEnums();
  const allowed = useCan();
  const d = useDialogs<'register'>();
  const rows = policy.series ?? [];
  const left = enums.options('fin.note.kind').filter((k) => !rows.some((r) => r.kind === k.value));
  const columns: Column<Series>[] = [
    { id: 'kind', header: s.series.cols.kind, accessorFn: (r) => enums.name('fin.note.kind', r.kind) },
    { id: 'template', header: s.series.cols.template, accessorFn: (r) => r.template ?? '' },
    { id: 'first', header: s.series.cols.first, accessorFn: (r) => r.first_number ?? 0, sortFn: 'basic' },
    { id: 'last', header: s.series.cols.last, enableSorting: false, accessorFn: () => '', cell: (c) => ((c.row.original.last ?? []).length ? <ul>{(c.row.original.last ?? []).map((p) => <li key={p.period}>{s.series.last(p.period ?? '', p.last ?? 0)}</li>)}</ul> : s.series.notUsed) },
    { id: 'sample', header: s.series.cols.sample, enableSorting: false, accessorFn: (r) => numberFrom(r.template ?? '', r.first_number ?? 1, today()) },
  ];
  return (
    <>
      <Notice>{d.notice}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{s.series.note}</p>
      {left.length > 0 && allowed('fin:RegisterInvoiceSeries') && <Button variant="outline" className="mb-2 text-[14px]" onClick={() => d.show('register')}>{s.series.register}</Button>}
      {rows.length === 0 ? <p role="status">{s.series.none}</p> : <DataTable caption={s.tabs.series} columns={columns} rows={rows} rowKey={(r) => r.kind ?? ''} />}
      {d.dialog && <RegisterSeries {...d.common(s.series.done)} {...command('invoice-series')} kinds={left} others={rows} />}
    </>
  );
}

function RegisterSeries({ kinds, others, ...common }: Open & Command & { kinds: { value: string; label: string }[]; others: readonly Series[] }) {
  const [x, setX] = useState({ kind: kinds[0]?.value ?? '', template: '', first: '1', firstDate: today() });
  const set = (patch: Partial<typeof x>) => setX((was) => ({ ...was, ...patch }));
  const t = templateOf(x.template.trim());
  const first = Number(x.first.trim());
  const dated = !!t?.resets && first > 1;
  return (
    <CommandDialog {...common} title={s.series.register} description={s.series.registerNote} submitLabel={s.series.register} body={() => seriesBody(x, others)}>
      <SelectField label={s.series.cols.kind} value={x.kind} onChange={(v) => set({ kind: v })} options={withValue(kinds, x.kind)} />
      <TextField label={s.series.template} hint={s.series.templateHint} value={x.template} onChange={(v) => set({ template: v })} required maxLength={60} />
      <TextField label={s.series.first} hint={s.series.firstHint} value={x.first} onChange={(v) => set({ first: v })} required maxLength={10} />
      {dated && <DateField label={s.series.firstDate} hint={s.series.firstDateHint} value={x.firstDate} onChange={(v) => set({ firstDate: v })} />}
      {t && numbersFit(x.template.trim(), t) && first >= 1 && <p><strong>{s.series.sample(numberFrom(x.template.trim(), first, dated && x.firstDate ? x.firstDate : today()))}</strong></p>}
    </CommandDialog>
  );
}
