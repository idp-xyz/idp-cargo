import { useState, type ReactNode } from 'react';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityField, EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, MinorMoney, newId, today, useCurrencyDigits, useCurrencyOptions, useEntityFilter, usePaged } from '../../components/Lists';
import { creditorInvoiceQuery } from './creditor-invoice';
import { refreshFinance } from './jobs';
import { DateField, InvoiceLink, NoRight, creditorAccountQuery } from './payables';
import { amountOf, csvAmount, enc, moneyColumn, referenceProblem, reread, useCreditors, withValue, type FinReceipt } from './shared';
import { AllocateDialog, AllocationsTable, CancelSettledDialog, ReverseDialog, dayProblem, settledSteps, type Allocation, type Common, type Digits, type OpenItem } from './settling';

// 付款 (验收标准_阶段11_界面.md 二十四 6): what was paid to creditors, as the receipts are: from a bank line or an ERP
// voucher, settling the invoices FIN lets be paid (matched, no variance waiting, not disputed); the others say why not.
// What is paid tells what things cost: without fin:ReadProfit nothing is asked and nothing shows.

const f = zhCN.finance;
const s = zhCN.settlement;
const p = zhCN.settlement.payments;
type Row = components['schemas']['fin.CreditorPaymentSummary'];
type Payment = components['schemas']['fin.CreditorPayment'];
type CreditorItem = components['schemas']['fin.CreditorOpenItem'];
type Name = (field: string, value?: string | null) => string;

export interface PaymentsSearch { entity?: string; creditor?: string; show?: string; from?: string; to?: string }

export function paymentsParams(x: PaymentsSearch, entity: string): Record<string, string> {
  return { legal_entity_id: entity, creditor_party_id: x.creditor ?? '', state: x.show === 'ON_ACCOUNT' ? '' : (x.show ?? ''), on_account: x.show === 'ON_ACCOUNT' ? 'true' : '', from: x.from ?? '', to: x.to ?? '' };
}

export const paymentsCSVHeader = [p.cols.id, p.cols.creditor, f.jobs.cols.legalEntity, p.cols.on, f.fields.currency, p.cols.amount, s.left, s.source, s.ref, p.cols.state, p.cols.recorded];
export function paymentsCSVCells(x: Row, name: Name, digits: Digits): unknown[] {
  return [x.payment_id, x.creditor_party_id, x.legal_entity_id, x.paid_on, x.amount?.currency, csvAmount(x.amount, digits), csvAmount(x.unallocated, digits),
    name('fin.settlement.source', x.evidence_source), x.evidence_ref, name('fin.settlement.state', x.state), x.recorded_at];
}

export function PaymentLink({ id }: { id?: string }) {
  return id ? <Link to="/payments/$id" params={{ id }} className="text-idpxyz-accent underline">{id}</Link> : null;
}

export function PaymentsPage() {
  const allowed = useCan();
  return allowed('fin:ReadProfit') ? <Desk /> : <NoRight title={p.title} />;
}

function Desk() {
  const search = useSearch({ strict: false }) as PaymentsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const allowed = useCan();
  const current = useLegalEntity();
  const entity = useEntityFilter(search.entity);
  const creditors = useCreditors();
  const [days, setDays] = useState({ from: search.from ?? '', to: search.to ?? '' });
  const [recording, setRecording] = useState(false);
  const list = usePaged<Row>('fin-payments', '/v1/fin/creditor-payment-summaries', paymentsParams(search, entity.value));
  const set = (patch: Partial<PaymentsSearch>) => void navigate({ to: '/payments', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<Row>[] = [
    { id: 'id', header: p.cols.id, accessorFn: (x) => x.payment_id ?? '', cell: (c) => <PaymentLink id={c.row.original.payment_id} /> },
    { id: 'on', header: p.cols.on, accessorFn: (x) => x.paid_on ?? '' },
    { id: 'creditor', header: p.cols.creditor, accessorFn: (x) => x.creditor_party_id ?? '' },
    moneyColumn('amount', p.cols.amount, (x) => x.amount),
    moneyColumn('left', s.left, (x) => x.unallocated),
    { id: 'evidence', header: s.evidence, accessorFn: (x) => zhCN.withNote(x.evidence_ref ?? '', enums.name('fin.settlement.source', x.evidence_source)) },
    { id: 'state', header: p.cols.state, accessorFn: (x) => enums.name('fin.settlement.state', x.state), cell: (c) => <Tag tone={c.row.original.state === 'CANCELLED' ? 'danger' : 'info'}>{enums.name('fin.settlement.state', c.row.original.state)}</Tag> },
    { id: 'recorded', header: p.cols.recorded, accessorFn: (x) => x.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
  ];
  return (
    <ListLayout title={p.title} state={list.q}
      actions={allowed('fin:RecordCreditorPayment') && <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRecording(true)}>{p.record}</Button>}
      filters={
        <FilterForm onApply={() => set(days)}>
          <FilterSelect label={s.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={s.all} options={[{ value: 'ON_ACCOUNT', label: s.onAccountOnly }, ...enums.options('fin.settlement.state')]} />
          <FilterSelect label={p.cols.creditor} value={search.creditor ?? ''} onChange={(v) => set({ creditor: v })} options={withValue(creditors, search.creditor)} />
          <FilterText label={f.titled(p.cols.on, s.from)} type="date" value={days.from} onChange={(v) => setDays((x) => ({ ...x, from: v }))} />
          <FilterText label={f.titled(p.cols.on, s.to)} type="date" value={days.to} onChange={(v) => setDays((x) => ({ ...x, to: v }))} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </FilterForm>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{p.note} {s.erp}</p>
      <DataTable caption={p.title} columns={columns} rows={list.rows} rowKey={(x) => x.payment_id ?? ''} more={list.more} widthsKey="fin-payments"
        csv={{ name: `${p.title}.csv`, header: paymentsCSVHeader, cells: (x) => paymentsCSVCells(x, enums.name, digits) }} />
      {recording && <RecordPaymentDialog entity={entity.value || current} creditor={search.creditor ?? ''} onClose={() => setRecording(false)} />}
    </ListLayout>
  );
}

// --- recording ---

export interface PaymentForm { entity: string; creditor: string; currency: string; amount: string; on: string; source: string; ref: string }

/** A payment's body as FIN takes it: an amount above zero, the day it left, and the bank line or voucher it is from. */
export function paymentBody(id: string, x: PaymentForm, digits: Digits): Record<string, unknown> | string {
  const m = missing([[zhCN.lists.legalEntity, x.entity], [p.cols.creditor, x.creditor], [f.fields.currency, x.currency], [p.cols.amount, x.amount]]);
  if (m) return m;
  const amount = amountOf(x.amount, x.currency, digits);
  if (typeof amount === 'string') return f.titled(p.cols.amount, amount);
  if ((amount.minor ?? 0) <= 0) return f.titled(p.cols.amount, s.aboveZero);
  const wrong = dayProblem(p.cols.on, x.on) ?? (x.source ? null : zhCN.command.required(s.source)) ?? referenceProblem(s.ref, x.ref);
  return wrong ?? { payment_id: id, legal_entity_id: x.entity, creditor_party_id: x.creditor, amount, paid_on: x.on, evidence_source: x.source, evidence_ref: x.ref.trim() };
}

export function RecordPaymentDialog({ entity, creditor, currency = 'CNY', onClose }: { entity: string; creditor: string; currency?: string; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const creditors = useCreditors();
  const currencies = useCurrencyOptions();
  const [id] = useState(() => newId('PY'));
  const [x, setX] = useState<PaymentForm>({ entity, creditor, currency, amount: '', on: today(), source: 'BANK', ref: '' });
  const set = (patch: Partial<PaymentForm>) => setX((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={p.record} description={p.recordNote} path="/v1/fin/creditor-payments" body={() => paymentBody(id, x, digits)}
      onDone={(a: Answer<unknown>, sent) => { refreshFinance(qc); onClose(); void navigate({ to: '/payments/$id', params: { id: (a.data as FinReceipt).subject_id || String(sent.payment_id) } }); }}>
      <EntityField value={x.entity} onChange={(v) => set({ entity: v })} />
      <SelectField label={p.cols.creditor} hint={p.creditorHint} value={x.creditor} onChange={(v) => set({ creditor: v })} empty="" options={withValue(creditors, x.creditor)} />
      <SelectField label={f.fields.currency} value={x.currency} onChange={(v) => set({ currency: v })} empty="" options={withValue(currencies, x.currency)} />
      <TextField label={p.cols.amount} value={x.amount} onChange={(v) => set({ amount: v })} required maxLength={24} />
      <DateField label={p.cols.on} value={x.on} onChange={(v) => set({ on: v })} />
      <SelectField label={s.source} value={x.source} onChange={(v) => set({ source: v })} options={enums.options('fin.settlement.source')} />
      <TextField label={s.ref} hint={s.refHint} value={x.ref} onChange={(v) => set({ ref: v })} required maxLength={200} />
    </CommandDialog>
  );
}

// --- one payment ---

/** The open invoices a payment of this currency may settle, the earliest first; one FIN does not let be paid says why. */
export function openInvoices(items: readonly CreditorItem[], currency: string | undefined): OpenItem[] {
  return items.filter((i) => i.open?.currency === currency && (i.open?.minor ?? 0) > 0)
    .map((i): OpenItem => ({ id: i.invoice_id ?? '', number: i.supplier_invoice_no || (i.invoice_id ?? ''), date: i.invoice_date ?? '', open: i.open, when: p.dated(i.invoice_date ?? '', i.days_since_invoice ?? 0),
      ...(i.payable ? {} : { why: i.awaiting_approval ? p.notPayable.awaiting! : (p.notPayable[i.state ?? ''] ?? p.notPayable.other!) }) }))
    .sort((a, b) => a.date.localeCompare(b.date) || a.number.localeCompare(b.number));
}

/** The suppliers' numbers of the invoices a payment settles, by their ids: an allocation names the invoice's id only. */
function useInvoiceNumbers(ids: readonly string[]): (id?: string) => string {
  const each = [...new Set(ids)];
  const read = useQueries({ queries: each.map((id) => ({ ...creditorInvoiceQuery(id), staleTime: 300_000 })) });
  const by = new Map(each.map((id, k) => [id, read[k]?.data?.data.supplier_invoice_no]));
  return (id) => by.get(id ?? '') || (id ?? '');
}

export function PaymentPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const allowed = useCan();
  return allowed('fin:ReadProfit') ? <PaymentDetail id={id} /> : <NoRight title={id} />;
}

function PaymentDetail({ id }: { id: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['fin-payment', id], queryFn: ({ signal }) => getJSON<Payment>(`/v1/fin/creditor-payments/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<null | 'allocate' | 'cancel' | Allocation>(null);
  const [notice, setNotice] = useState<keyof typeof p.done | null>(null);
  const x = q.data?.data;
  const numberOf = useInvoiceNumbers((x?.allocations ?? []).map((a) => a.invoice_id ?? ''));
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!x || !q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const may = settledSteps(x);
  const etag = q.data.etag;
  const open = (d: Exclude<typeof dialog, null>) => { setNotice(null); setDialog(d); };
  const common = (path: string, what: keyof typeof p.done): Common => ({
    open: true, onOpenChange: (v: boolean) => { if (!v) setDialog(null); }, path: `/v1/fin/creditor-payments/${enc(id)}/${path}`, revision: etag, onReload: () => reread(q.refetch),
    onDone: () => { setNotice(what); setDialog(null); refreshFinance(qc); },
  });
  const content = () => (
    <>
      {notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{p.done[notice]}</p>}
      {may.allocate && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{s.left}{zhCN.colon}<MinorMoney m={x.unallocated} /></p>}
      {may.reverseFirst && allowed('fin:CancelCreditorPayment') && <p className="mb-4 text-idpxyz-textMuted">{s.reverseFirst}</p>}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [p.cols.creditor, <Link key="c" to="/payables" search={{ creditor: x.creditor_party_id, entity: x.legal_entity_id } as Record<string, unknown>} className="text-idpxyz-accent underline">{x.creditor_party_id}</Link>],
          [f.jobs.cols.legalEntity, x.legal_entity_id],
          [p.cols.on, x.paid_on],
          [p.cols.amount, <strong key="a"><MinorMoney m={x.amount} /></strong>],
          [s.left, <MinorMoney key="u" m={x.unallocated} />],
          [s.evidence, zhCN.withNote(x.evidence_ref ?? '', enums.name('fin.settlement.source', x.evidence_source))],
          [s.recordedBy, <span key="r">{x.recorded_by} · <DateTime at={x.recorded_at} /></span>],
          ...(x.state === 'CANCELLED' ? [[s.cancelled, <span key="x">{enums.name('fin.settlement.cancel', x.cancel_reason)} · {x.cancelled_by} · <DateTime at={x.cancelled_at} /></span>] as [string, ReactNode]] : []),
        ]} />
      </Section>
      <Section title={s.allocations}>
        <AllocationsTable x={x} numberOf={numberOf} itemLabel={p.invoice} item={(a) => <InvoiceLink id={a.invoice_id} text={numberOf(a.invoice_id)} />} reverse={may.reverse && allowed('fin:ReverseCreditorPaymentAllocation') ? open : undefined} />
      </Section>
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/payments', label: p.title }} title={id} subtitle={zhCN.withNote(x.creditor_party_id ?? '', x.legal_entity_id ?? '')}
        status={<Tag tone={x.state === 'CANCELLED' ? 'danger' : 'info'}>{enums.name('fin.settlement.state', x.state)}</Tag>}
        actions={<>
          {may.allocate && allowed('fin:AllocateCreditorPayment') && <Button variant="outline" className="text-[14px]" onClick={() => open('allocate')}>{p.allocate}</Button>}
          {may.cancel && allowed('fin:CancelCreditorPayment') && <Button variant="outline" className="text-[14px]" onClick={() => open('cancel')}>{s.cancel}</Button>}
        </>}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {dialog === 'allocate' && <AllocatePayment x={x} common={common('allocations', 'allocate')} />}
      {dialog === 'cancel' && <CancelSettledDialog common={common('cancel', 'cancel')} title={f.titled(s.cancel, id)} description={p.cancelNote} />}
      {dialog && typeof dialog === 'object' && <ReverseDialog common={common(`allocations/${dialog.allocation_no}/reverse`, 'reverse')} no={dialog.allocation_no ?? 0} number={numberOf(dialog.invoice_id)} amount={dialog.amount} note={p.reverseNote} />}
    </>
  );
}

function AllocatePayment({ x, common }: { x: Payment; common: Common }) {
  const q = useQuery({ ...creditorAccountQuery(x.legal_entity_id ?? '', x.creditor_party_id ?? ''), staleTime: 0, refetchOnMount: 'always' as const });
  const all = q.data?.data.open_items ?? [];
  const currency = x.unallocated?.currency;
  return <AllocateDialog common={{ ...common, onReload: async () => (await Promise.all([common.onReload(), q.refetch({ throwOnError: true })]))[0] }}
    title={f.titled(p.allocate, x.payment_id ?? '')} description={p.allocateNote} left={x.unallocated} items={openInvoices(all, currency)} others={all.some((i) => i.open?.currency !== currency && (i.open?.minor ?? 0) > 0)}
    texts={{ none: p.noItems, others: p.otherCurrency, notRead: p.notRead }} reading={q.isPending} error={q.data ? null : q.error} retry={() => void q.refetch()} />;
}
