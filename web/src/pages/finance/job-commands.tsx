import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { CommandDialog } from '../../components/CommandDialog';
import { DateField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { LocationInput } from '../../components/LocationInput';
import { ProblemView } from '../../components/ProblemView';
import { MinorMoney, majorText, newId, today, useCurrencyDigits } from '../../components/Lists';
import { AmountFields, ChooseLines, amountOf, billable, creditAccountQuery, enc, isDiscount, latest, useCreditors, useDebtors, withValue, type ChargeLine, type CreditAccount, type FreightJob } from './shared';
import { Already } from '../../components/DetailPage';

// What a person does to a job (验收标准_阶段11_界面.md 二十一 6, 7): an accepted quote or the rate cards price it, a line is
// recorded by hand, a side revised or an accrual released with a reason, its revenue billed to one debtor, and the job
// cancelled. FIN converts, taxes, numbers and dates; the dialogs only say what it will do.

const f = zhCN.finance;
const j = zhCN.finance.jobs;
const cl = zhCN.monthEnd.closing;

export type JobDialog = null | 'basis' | 'rate' | 'line' | 'debit' | 'cancel' | 'close' | 'reopen' | 'recognition' | { revise: number; side: 'SELL' | 'COST' } | { release: number };

interface Props {
  job: FreightJob;
  revision: string | null;
  dialog: JobDialog;
  close: () => void;
  reload: () => Promise<string | null>;
  done: (what: string, answer: Answer<unknown>) => void;
}

export function JobCommands(p: Props) {
  const { dialog } = p;
  if (dialog === null) return null;
  if (dialog === 'basis') return <BasisDialog {...p} />;
  if (dialog === 'rate') return <RateDialog {...p} />;
  if (dialog === 'line') return <LineDialog {...p} />;
  if (dialog === 'debit') return <DebitNoteDialog {...p} />;
  if (dialog === 'cancel') return <CancelDialog {...p} />;
  if (dialog === 'close') return <CloseDialog {...p} />;
  if (dialog === 'reopen') return <ReopenDialog {...p} />;
  if (dialog === 'recognition') return <RecognitionDialog {...p} />;
  if ('release' in dialog) return <ReleaseDialog {...p} no={dialog.release} />;
  return <ReviseDialog {...p} no={dialog.revise} side={dialog.side} />;
}

const path = (job: FreightJob, rest: string) => `/v1/fin/jobs/${enc(job.job_id ?? '')}/${rest}`;
const common = (p: Props, what: string) => ({
  open: true, revision: p.revision, onReload: p.reload, onOpenChange: (v: boolean) => { if (!v) p.close(); }, onDone: (a: Answer<unknown>) => p.done(what, a),
});

type Shipment = components['schemas']['ful.ShipmentPlanSnapshotV2'];
type Order = components['schemas']['com.CustomerOrder'];

function BasisDialog(p: Props) {
  const [order, setOrder] = useState('');
  const [typed, setTyped] = useState<string | null>(null);
  const shipment = useQuery({ queryKey: ['shipment', p.job.shipment_id], queryFn: ({ signal }) => getJSON<Shipment>(`/v1/shipments/${enc(p.job.shipment_id ?? '')}`, signal) });
  const orders = Array.from(new Set((shipment.data?.data.parts ?? []).map((x) => x.order_id ?? '').filter(Boolean)));
  const chosen = order || (orders.length === 1 ? orders[0]! : '');
  const read = useQuery({ queryKey: ['order', chosen], queryFn: ({ signal }) => getJSON<Order>(`/v1/orders/${enc(chosen)}`, signal), enabled: !!chosen });
  const quote = typed ?? read.data?.data.quote_id ?? '';
  return (
    <CommandDialog {...common(p, 'basis')} title={j.actions.basis} description={j.basisNote} path={path(p.job, 'pricing-basis')}
      body={() => missing([[j.fields.order, chosen], [j.fields.quote, quote]]) ?? { order_id: chosen, quote_id: quote.trim() }}>
      {shipment.isError && <ProblemView error={shipment.error} onRetry={() => void shipment.refetch()} />}
      {read.isError && <ProblemView error={read.error} onRetry={() => void read.refetch()} />}
      <SelectField label={j.fields.order} value={chosen} onChange={(v) => { setOrder(v); setTyped(null); }} empty="" options={orders.map((o) => ({ value: o, label: o }))} />
      <TextField label={j.fields.quote} hint={read.data && !read.data.data.quote_id ? j.orderWithoutQuote : undefined} value={quote} onChange={setTyped} required maxLength={64} />
    </CommandDialog>
  );
}

function RateDialog(p: Props) {
  const levels = useQuery({
    queryKey: ['service-levels'],
    queryFn: async ({ signal }) => (await getJSON<{ service_levels?: { code: string; name: string }[] }>('/v1/service-levels', signal)).data.service_levels ?? [],
    staleTime: Infinity,
  });
  const carriers = useCreditors();
  const [level, setLevel] = useState('STANDARD');
  const [via, setVia] = useState('');
  const [carrier, setCarrier] = useState('');
  return (
    <CommandDialog {...common(p, 'rate')} title={j.actions.rate} description={j.rateNote} path={path(p.job, 'rate')} submitLabel={j.actions.rate}
      body={() => missing([[j.fields.level, level]]) ?? { service_level: level, ...(via.trim() ? { via: via.trim().toUpperCase() } : {}), ...(carrier ? { carrier } : {}) }}>
      <SelectField label={j.fields.level} value={level} onChange={setLevel} options={withValue((levels.data ?? []).map((l) => ({ value: l.code, label: zhCN.withNote(l.name, l.code) })), level)} />
      <LocationInput label={j.fields.via} value={via} onChange={setVia} />
      <SelectField label={j.fields.carrier} hint={j.carrierHint} value={carrier} onChange={setCarrier} empty={j.anyCarrier} options={carriers} />
    </CommandDialog>
  );
}

interface ChargeCode { code: string; name_zh?: string; name_en?: string }

/** The charge codes in use, as options. */
export function useChargeCodes() {
  const allowed = useCan();
  const q = useQuery({
    queryKey: ['charge-codes', false], enabled: allowed('rate:Read'), // who only sets the finance settings sees the codes themselves
    queryFn: async ({ signal }) => (await getJSON<{ charge_codes?: ChargeCode[] }>('/v1/charge-codes', signal)).data.charge_codes ?? [],
    staleTime: 60_000,
  });
  return (q.data ?? []).map((c) => ({ value: c.code, label: c.name_zh ? zhCN.withNote(c.name_zh, c.code) : c.code }));
}

/** A side as typed, or none when neither its amount nor its party is written: then the line has no such side. */
export interface SideForm { party: string; currency: string; amount: string }

/** A line's side as FIN takes it: a revenue names its debtor; a cost may leave its creditor for later. */
export function sideOf(form: SideForm, side: 'SELL' | 'COST', digits: (c: string) => number | undefined, signed = false): { party_id?: string; amount: { currency?: string; minor?: number } } | string {
  if (side === 'SELL' && !form.party) return zhCN.command.required(j.lineCols.debtor);
  const amount = amountOf(form.amount, form.currency, digits, signed);
  if (typeof amount === 'string') return amount;
  return { ...(form.party ? { party_id: form.party } : {}), amount };
}

/** A new line's body: the side whose amount is written, one at least. */
export function lineBody(form: { code: string; description: string; reason: string; sell: SideForm; cost: SideForm }, digits: (c: string) => number | undefined): Record<string, unknown> | string {
  const m = missing([[j.lineCols.code, form.code]]);
  if (m) return m;
  if (!form.sell.amount.trim() && !form.cost.amount.trim()) return j.oneSide;
  const body: Record<string, unknown> = { charge_code: form.code, ...(form.description.trim() ? { description: form.description.trim() } : {}) };
  for (const [key, side] of [['sell', 'SELL'], ['cost', 'COST']] as const) {
    if (!form[key].amount.trim()) continue;
    const v = sideOf(form[key], side, digits);
    if (typeof v === 'string') return v;
    body[key] = v;
  }
  return reasonProblem(form.reason) ?? { ...body, reason: form.reason.trim() };
}

function LineDialog(p: Props) {
  const codes = useChargeCodes();
  const digits = useCurrencyDigits();
  const debtors = withValue(useDebtors(), p.job.customer_party_id);
  const creditors = useCreditors();
  const functional = p.job.functional_currency ?? '';
  const [code, setCode] = useState('');
  const [description, setDescription] = useState('');
  const [reason, setReason] = useState('');
  const [sell, setSell] = useState<SideForm>({ party: p.job.customer_party_id ?? '', currency: functional, amount: '' });
  const [cost, setCost] = useState<SideForm>({ party: '', currency: functional, amount: '' });
  return (
    <CommandDialog {...common(p, 'line')} title={j.actions.line} description={j.lineNote} path={path(p.job, 'charge-lines')} body={() => lineBody({ code, description, reason, sell, cost }, digits)}>
      <SelectField label={j.lineCols.code} value={code} onChange={setCode} empty="" options={codes} />
      <TextField label={j.fields.description} value={description} onChange={setDescription} maxLength={200} />
      <SideFields side="SELL" form={sell} set={setSell} parties={debtors} />
      <SideFields side="COST" form={cost} set={setCost} parties={creditors} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

/** named: the cost has its creditor already, which FIN keeps when none is sent; it may be changed, not taken off. */
function SideFields({ side, form, set, parties, named = false }: { side: 'SELL' | 'COST'; form: SideForm; set: (v: SideForm) => void; parties: { value: string; label: string }[]; named?: boolean }) {
  return (
    <>
      <SelectField label={side === 'SELL' ? j.lineCols.debtor : j.lineCols.creditor} value={form.party} onChange={(party) => set({ ...form, party })} empty={side === 'SELL' ? '' : named ? undefined : j.noCreditor} options={parties} />
      <AmountFields label={side === 'SELL' ? j.lineCols.sell : j.lineCols.cost} currency={form.currency} onCurrency={(currency) => set({ ...form, currency })} amount={form.amount} onAmount={(amount) => set({ ...form, amount })} />
    </>
  );
}

function ReviseDialog(p: Props & { no: number; side: 'SELL' | 'COST' }) {
  const digits = useCurrencyDigits();
  const debtors = useDebtors();
  const creditors = useCreditors();
  // the line as the job shows it now: after a conflict's re-read its new version is shown, what was typed stays; the
  // revision pinned at opening refuses a line changed since (CommandDialog)
  const line: ChargeLine | undefined = (p.job.lines ?? []).find((l) => l.line_no === p.no);
  const versions = (p.side === 'SELL' ? line?.sell : line?.cost) ?? [];
  const now = latest(versions);
  const signed = p.side === 'SELL' && !!line && isDiscount(line);
  const [form, setForm] = useState<SideForm | null>(null);
  const d = now?.amount?.currency ? digits(now.amount.currency) : undefined;
  const filled = form ?? {
    party: now?.party_id ?? (p.side === 'SELL' ? (p.job.customer_party_id ?? '') : ''), currency: now?.amount?.currency ?? p.job.functional_currency ?? '',
    amount: now && d !== undefined ? majorText(now.amount?.minor ?? 0, d) : '',
  };
  // a creditor somebody else named since the opening shows as the one FIN keeps, never as the list's first (the recheck, N2)
  const typed = p.side === 'COST' && !filled.party && now?.party_id ? { ...filled, party: now.party_id } : filled;
  const [reason, setReason] = useState('');
  const [correction, setCorrection] = useState(false);
  const title = p.side === 'SELL' ? (now ? j.actions.reviseSell : j.actions.addSell) : now ? j.actions.reviseCost : j.actions.addCost;
  return (
    <CommandDialog {...common(p, 'revise')} title={f.titled(title, j.lineOf(p.no, line?.charge_code ?? ''))} description={j.reviseNote} path={path(p.job, `charge-lines/${p.no}/revise`)} subject={p.side}
      body={() => {
        const value = sideOf(typed, p.side, digits, signed);
        if (typeof value === 'string') return value;
        return reasonProblem(reason) ?? { side: p.side, expected_side_version: versions.length, value, reason: reason.trim(), data_correction: p.side === 'COST' && versions.length > 0 && correction };
      }}>
      {now && <p>{j.nowIs(now.version ?? 0)} <MinorMoney m={now.amount} /></p>}
      <SideFields side={p.side} form={typed} set={setForm} parties={withValue(p.side === 'SELL' ? debtors : creditors, now?.party_id)} named={!!now?.party_id} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
      {p.side === 'COST' && now && (
        <label className="flex items-start gap-2 text-[14px]">
          <input type="checkbox" className="mt-1" checked={correction} onChange={(e) => setCorrection(e.target.checked)} />{j.fields.correction}
        </label>
      )}
    </CommandDialog>
  );
}

function ReleaseDialog(p: Props & { no: number }) {
  const [reason, setReason] = useState('');
  const line = (p.job.lines ?? []).find((l) => l.line_no === p.no);
  const now = latest(line?.cost);
  return (
    <CommandDialog {...common(p, 'release')} title={f.titled(j.actions.release, j.lineOf(p.no, line?.charge_code ?? ''))} description={j.releaseNote} path={path(p.job, `charge-lines/${p.no}/release-accrual`)}
      body={() => reasonProblem(reason) ?? { expected_side_version: (line?.cost ?? []).length, reason: reason.trim() }}>
      {now && <p>{j.nowIs(now.version ?? 0)} <MinorMoney m={now.amount} /></p>}
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

function CancelDialog(p: Props) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common(p, 'cancel')} title={j.actions.cancel} description={j.cancelNote} path={path(p.job, 'cancel')} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

// --- the month end (V2.194) ---

/** What to say of a step the job's state no longer takes: somebody else closed, reopened or cancelled it meanwhile. */
function useNotIn(job: FreightJob, state: string): string | undefined {
  const enums = useEnums();
  return job.state === state ? undefined : cl.notOpen(enums.name('fin.job.state', job.state));
}

/** FIN closes a job once nothing of it is open; what is, it lists, and the dialog shows (closableSays). */
function CloseDialog(p: Props) {
  const already = useNotIn(p.job, 'OPEN');
  return (
    <CommandDialog {...common(p, 'close')} title={f.titled(cl.close, p.job.job_id ?? '')} description={cl.closeNote} path={path(p.job, 'close')} submitLabel={cl.close} body={() => already ?? {}}>
      <Already text={already} />
      <p>{zhCN.withNote(p.job.customer_party_id ?? '', p.job.shipment_id ?? '')}</p>
    </CommandDialog>
  );
}

function ReopenDialog(p: Props) {
  const [reason, setReason] = useState('');
  const already = useNotIn(p.job, 'CLOSED');
  return (
    <CommandDialog {...common(p, 'reopen')} title={f.titled(cl.reopen, p.job.job_id ?? '')} description={cl.reopenNote} path={path(p.job, 'reopen')} submitLabel={cl.reopen} body={() => already ?? reasonProblem(reason) ?? { reason: reason.trim() }}>
      <Already text={already} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

function RecognitionDialog(p: Props) {
  const enums = useEnums();
  const [on, setOn] = useState('');
  const [reason, setReason] = useState('');
  const already = useNotIn(p.job, 'OPEN');
  const now = latest(p.job.recognitions);
  return (
    <CommandDialog {...common(p, 'recognition')} title={f.titled(cl.recognition, p.job.job_id ?? '')} description={cl.recognitionNote} path={path(p.job, 'revenue-recognition')}
      body={() => already ?? missing([[cl.on, on]]) ?? (now?.on === on ? cl.same : null) ?? reasonProblem(reason) ?? { recognized_on: on, reason: reason.trim() }}>
      <Already text={already} />
      {now && <p>{cl.nowOn(now.on ?? '', enums.name('fin.job.recognition', now.source))}</p>}
      <DateField label={cl.on} value={on} onChange={setOn} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

// --- a debit note ---

const sellOf = (l: ChargeLine) => latest(l.sell);

/** The debtors with revenue still to bill, in the lines' order. */
export function debtorsToBill(job: FreightJob): string[] {
  return Array.from(new Set((job.lines ?? []).filter(billable).map((l) => sellOf(l)?.party_id ?? '')));
}

/** The currencies a note to a debtor may be in: the job's functional one, which converts any line, or a line's own. */
export function noteCurrencies(job: FreightJob, debtor: string): string[] {
  const own = (job.lines ?? []).filter((l) => billable(l) && sellOf(l)?.party_id === debtor).map((l) => sellOf(l)?.amount?.currency ?? '');
  return Array.from(new Set([job.functional_currency ?? '', ...own])).filter(Boolean);
}

/** The lines one note may bill: the debtor's not billed yet, in the note's currency, or any when it is the job's
 * functional currency (FIN converts them at its invoice rate). */
export function linesToBill(job: FreightJob, debtor: string, currency: string): ChargeLine[] {
  return (job.lines ?? []).filter((l) => billable(l) && sellOf(l)?.party_id === debtor && (currency === job.functional_currency || sellOf(l)?.amount?.currency === currency));
}


/** How FIN dates what is due: the debtor's latest payment terms, or the invoice date without a credit account. */
export function termsText(account: CreditAccount | null | undefined, name: (field: string, value?: string | null) => string): string {
  const t = latest(account?.terms);
  return t ? f.notes.termsAre(name('fin.terms.basis', t.payment_basis), t.payment_days ?? 0, t.version ?? 0) : f.notes.noTerms;
}

/** The currency a note to a debtor starts in: its lines' one currency when they share it, else the job's functional
 * currency, which bills them together. */
export function firstCurrency(job: FreightJob, debtor: string): string {
  const functional = job.functional_currency ?? '';
  const all = linesToBill(job, debtor, functional).length;
  return noteCurrencies(job, debtor).find((c) => c !== functional && linesToBill(job, debtor, c).length === all) ?? functional;
}

/** A line as it stands: its number and its revenue's version, so that one revised since is another. */
export const lineAsSeen = (l: ChargeLine) => `${l.line_no}@${sellOf(l)?.version ?? 0}`;

/** The debtor and the currency are the person's (or the first, at opening) and stay when the job is read again after a
 * conflict, also with nothing left to bill there; a line added or revised since the opening is not ticked for them (the
 * review, M3). */
function DebitNoteDialog(p: Props) {
  const enums = useEnums();
  const [invoice] = useState(() => newId('DN'));
  const debtors = debtorsToBill(p.job);
  const [debtor, setDebtor] = useState(debtors[0] ?? '');
  const [currency, setCurrency] = useState(() => firstCurrency(p.job, debtor));
  const [seen] = useState<ReadonlySet<string>>(() => new Set((p.job.lines ?? []).map(lineAsSeen)));
  const [said, setSaid] = useState<Readonly<Record<string, boolean>>>({}); // the lines the person ticked or unticked
  const lines = linesToBill(p.job, debtor, currency);
  const ticked = new Set(lines.map(lineAsSeen).filter((k) => said[k] ?? seen.has(k)));
  const account = useQuery(creditAccountQuery(p.job.legal_entity_id ?? '', debtor)); // null: no credit account, due on the invoice date
  return (
    <CommandDialog {...common(p, 'debit')} title={j.actions.debit} description={f.notes.debitNote} path={path(p.job, 'debit-notes')}
      body={() => (lines.length === 0 ? f.notes.nothingLeft(debtor, currency) : ticked.size === 0 ? f.notes.chooseLines : {
        invoice_id: invoice, debtor_party_id: debtor, currency, invoice_date: today(), line_nos: lines.filter((l) => ticked.has(lineAsSeen(l))).map((l) => l.line_no ?? 0),
      })}>
      <SelectField label={f.notes.cols.debtor} value={debtor} onChange={(v) => { setDebtor(v); setCurrency(firstCurrency(p.job, v)); setSaid({}); }} options={withValue(debtors.map((d) => ({ value: d, label: d })), debtor)} />
      <SelectField label={f.notes.currency} hint={currency === p.job.functional_currency ? f.notes.functionalHint(currency) : f.notes.foreignHint(currency)} value={currency} onChange={(v) => { setCurrency(v); setSaid({}); }}
        options={withValue(noteCurrencies(p.job, debtor).map((c) => ({ value: c, label: c })), currency)} />
      {lines.length === 0 ? <p role="alert" className="text-amber-900">{f.notes.nothingLeft(debtor, currency)}</p> : (
        <ChooseLines label={f.notes.linesToBill} lines={lines} keyOf={lineAsSeen} chosen={ticked}
          onChange={(next) => setSaid(Object.fromEntries(lines.map((l) => [lineAsSeen(l), next.has(lineAsSeen(l))])))}
          text={(l) => <><span>{j.lineOf(l.line_no ?? 0, l.charge_code ?? '')}</span>{l.description && <span>{l.description}</span>}<MinorMoney m={sellOf(l)?.amount} />{!seen.has(lineAsSeen(l)) && <span className="text-amber-900">{f.notes.sinceOpened}</span>}</>} />
      )}
      <p>{f.notes.datedToday(today())}</p>
      <p>{account.isPending ? zhCN.states.loading : account.isError ? f.notes.termsUnread : termsText(account.data?.data, enums.name)}</p>
    </CommandDialog>
  );
}
