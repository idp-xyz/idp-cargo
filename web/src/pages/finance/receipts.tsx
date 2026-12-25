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
import { refreshFinance } from './jobs';
import { DateField } from './payables';
import { NoteLink, amountOf, csvAmount, enc, moneyColumn, referenceProblem, reread, useDebtors, withValue, type DebtorInvoice, type FinMoney, type FinReceipt } from './shared';
import { AllocateDialog, AllocationsTable, CancelSettledDialog, ReverseDialog, dayProblem, settledSteps, type Allocation, type Common, type Digits, type OpenItem } from './settling';

// 收款 (验收标准_阶段11_界面.md 二十四 5): what debtors paid, from a bank line or an ERP voucher; one receipt with the debit
// notes it settles, what is still on account, an allocation taken back, the whole cancelled.

const f = zhCN.finance;
const s = zhCN.settlement;
const r = zhCN.settlement.receipts;
type Row = components['schemas']['fin.DebtorReceiptSummary'];
type Receipt = components['schemas']['fin.DebtorReceipt'];
type Name = (field: string, value?: string | null) => string;

export interface ReceiptsSearch { entity?: string; debtor?: string; show?: string; from?: string; to?: string }

export function receiptsParams(x: ReceiptsSearch, entity: string): Record<string, string> {
  return { legal_entity_id: entity, debtor_party_id: x.debtor ?? '', state: x.show === 'ON_ACCOUNT' ? '' : (x.show ?? ''), on_account: x.show === 'ON_ACCOUNT' ? 'true' : '', from: x.from ?? '', to: x.to ?? '' };
}

export const receiptsCSVHeader = [r.cols.id, r.cols.debtor, f.jobs.cols.legalEntity, r.cols.on, f.fields.currency, r.cols.amount, r.cols.charges, s.left, s.source, s.ref, r.cols.state, r.cols.recorded];
export function receiptsCSVCells(x: Row, name: Name, digits: Digits): unknown[] {
  return [x.receipt_id, x.debtor_party_id, x.legal_entity_id, x.received_on, x.amount?.currency, csvAmount(x.amount, digits), csvAmount(x.bank_charges, digits), csvAmount(x.unallocated, digits),
    name('fin.settlement.source', x.evidence_source), x.evidence_ref, name('fin.settlement.state', x.state), x.recorded_at];
}

export function ReceiptLink({ id }: { id?: string }) {
  return id ? <Link to="/receipts/$id" params={{ id }} className="text-idpxyz-accent underline">{id}</Link> : null;
}

export function ReceiptsPage() {
  const search = useSearch({ strict: false }) as ReceiptsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const allowed = useCan();
  const current = useLegalEntity();
  const entity = useEntityFilter(search.entity);
  const debtors = useDebtors();
  const [days, setDays] = useState({ from: search.from ?? '', to: search.to ?? '' });
  const [recording, setRecording] = useState(false);
  const list = usePaged<Row>('fin-receipts', '/v1/fin/debtor-receipt-summaries', receiptsParams(search, entity.value));
  const set = (patch: Partial<ReceiptsSearch>) => void navigate({ to: '/receipts', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<Row>[] = [
    { id: 'id', header: r.cols.id, accessorFn: (x) => x.receipt_id ?? '', cell: (c) => <ReceiptLink id={c.row.original.receipt_id} /> },
    { id: 'on', header: r.cols.on, accessorFn: (x) => x.received_on ?? '' },
    { id: 'debtor', header: r.cols.debtor, accessorFn: (x) => x.debtor_party_id ?? '' },
    moneyColumn('amount', r.cols.amount, (x) => x.amount),
    moneyColumn('charges', r.cols.charges, (x) => (x.bank_charges?.minor ? x.bank_charges : undefined), ''),
    moneyColumn('left', s.left, (x) => x.unallocated),
    { id: 'evidence', header: s.evidence, accessorFn: (x) => zhCN.withNote(x.evidence_ref ?? '', enums.name('fin.settlement.source', x.evidence_source)) },
    { id: 'state', header: r.cols.state, accessorFn: (x) => enums.name('fin.settlement.state', x.state), cell: (c) => <Tag tone={c.row.original.state === 'CANCELLED' ? 'danger' : 'info'}>{enums.name('fin.settlement.state', c.row.original.state)}</Tag> },
    { id: 'recorded', header: r.cols.recorded, accessorFn: (x) => x.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
  ];
  return (
    <ListLayout title={r.title} state={list.q}
      actions={allowed('fin:RecordDebtorReceipt') && <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRecording(true)}>{r.record}</Button>}
      filters={
        <FilterForm onApply={() => set(days)}>
          <FilterSelect label={s.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={s.all} options={[{ value: 'ON_ACCOUNT', label: s.onAccountOnly }, ...enums.options('fin.settlement.state')]} />
          <FilterSelect label={r.cols.debtor} value={search.debtor ?? ''} onChange={(v) => set({ debtor: v })} options={withValue(debtors, search.debtor)} />
          <FilterText label={f.titled(r.cols.on, s.from)} type="date" value={days.from} onChange={(v) => setDays((x) => ({ ...x, from: v }))} />
          <FilterText label={f.titled(r.cols.on, s.to)} type="date" value={days.to} onChange={(v) => setDays((x) => ({ ...x, to: v }))} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </FilterForm>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{r.note} {s.erp}</p>
      <DataTable caption={r.title} columns={columns} rows={list.rows} rowKey={(x) => x.receipt_id ?? ''} more={list.more} widthsKey="fin-receipts"
        csv={{ name: `${r.title}.csv`, header: receiptsCSVHeader, cells: (x) => receiptsCSVCells(x, enums.name, digits) }} />
      {recording && <RecordReceiptDialog entity={entity.value || current} debtor={search.debtor ?? ''} onClose={() => setRecording(false)} />}
    </ListLayout>
  );
}

// --- recording ---

export interface ReceiptForm { entity: string; debtor: string; currency: string; amount: string; charges: string; on: string; source: string; ref: string }

/** A receipt's body as FIN takes it: an amount above zero, what banks took of it apart and not above it. */
export function receiptBody(id: string, x: ReceiptForm, digits: Digits): Record<string, unknown> | string {
  const m = missing([[zhCN.lists.legalEntity, x.entity], [r.cols.debtor, x.debtor], [f.fields.currency, x.currency], [r.cols.amount, x.amount]]);
  if (m) return m;
  const amount = amountOf(x.amount, x.currency, digits);
  if (typeof amount === 'string') return f.titled(r.cols.amount, amount);
  if ((amount.minor ?? 0) <= 0) return f.titled(r.cols.amount, s.aboveZero);
  const charges = x.charges.trim() ? amountOf(x.charges, x.currency, digits) : null;
  if (typeof charges === 'string') return f.titled(r.cols.charges, charges);
  if ((charges?.minor ?? 0) > (amount.minor ?? 0)) return r.chargesOver;
  const wrong = dayProblem(r.cols.on, x.on) ?? (x.source ? null : zhCN.command.required(s.source)) ?? referenceProblem(s.ref, x.ref);
  return wrong ?? { receipt_id: id, legal_entity_id: x.entity, debtor_party_id: x.debtor, amount, ...(charges?.minor ? { bank_charges: charges } : {}), received_on: x.on, evidence_source: x.source, evidence_ref: x.ref.trim() };
}

export function RecordReceiptDialog({ entity, debtor, currency = 'CNY', onClose }: { entity: string; debtor: string; currency?: string; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const debtors = useDebtors();
  const currencies = useCurrencyOptions();
  const [id] = useState(() => newId('RC'));
  const [x, setX] = useState<ReceiptForm>({ entity, debtor, currency, amount: '', charges: '', on: today(), source: 'BANK', ref: '' });
  const set = (patch: Partial<ReceiptForm>) => setX((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={r.record} description={r.recordNote} path="/v1/fin/receipts" body={() => receiptBody(id, x, digits)}
      onDone={(a: Answer<unknown>, sent) => { refreshFinance(qc); onClose(); void navigate({ to: '/receipts/$id', params: { id: (a.data as FinReceipt).subject_id || String(sent.receipt_id) } }); }}>
      <EntityField value={x.entity} onChange={(v) => set({ entity: v })} />
      <SelectField label={r.cols.debtor} hint={r.debtorHint} value={x.debtor} onChange={(v) => set({ debtor: v })} empty="" options={withValue(debtors, x.debtor)} />
      <SelectField label={f.fields.currency} value={x.currency} onChange={(v) => set({ currency: v })} empty="" options={withValue(currencies, x.currency)} />
      <TextField label={r.cols.amount} hint={r.amountHint} value={x.amount} onChange={(v) => set({ amount: v })} required maxLength={24} />
      <TextField label={r.cols.charges} hint={r.chargesHint} value={x.charges} onChange={(v) => set({ charges: v })} maxLength={24} />
      <DateField label={r.cols.on} value={x.on} onChange={(v) => set({ on: v })} />
      <SelectField label={s.source} value={x.source} onChange={(v) => set({ source: v })} options={enums.options('fin.settlement.source')} />
      <TextField label={s.ref} hint={s.refHint} value={x.ref} onChange={(v) => set({ ref: v })} required maxLength={200} />
    </CommandDialog>
  );
}

// --- one receipt ---

export const openNotesQuery = (entity: string, debtor: string) => ({
  queryKey: ['fin-open-notes', entity, debtor],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: DebtorInvoice[] }>(`/v1/fin/legal-entities/${enc(entity)}/debtors/${enc(debtor)}/open-items`, signal)).data.items ?? [],
  enabled: !!entity && !!debtor,
});

/** The open debit notes a receipt of this currency may settle, the earliest due first. */
export function openNotes(notes: readonly DebtorInvoice[], currency: string | undefined, now = today()): OpenItem[] {
  return notes.filter((n) => n.currency === currency && (n.open?.minor ?? 0) > 0)
    .map((n) => ({ id: n.invoice_id ?? '', number: n.number || (n.invoice_id ?? ''), date: n.due_date ?? '', open: n.open,
      when: r.due(n.due_date ?? '', Math.max(0, Math.round((Date.parse(`${now}T00:00:00Z`) - Date.parse(`${n.due_date}T00:00:00Z`)) / 86_400_000) || 0)) }))
    .sort((a, b) => a.date.localeCompare(b.date) || a.number.localeCompare(b.number));
}

/** The numbers of the notes a receipt settles, by their ids: an allocation names the note's id only. */
function useNoteNumbers(ids: readonly string[]): (id?: string) => string {
  const each = [...new Set(ids)];
  const read = useQueries({ queries: each.map((id) => ({ queryKey: ['fin-note', id], staleTime: 300_000, queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<DebtorInvoice>(`/v1/fin/debtor-invoices/${enc(id)}`, signal) })) });
  const by = new Map(each.map((id, k) => [id, read[k]?.data?.data.number]));
  return (id) => by.get(id ?? '') || (id ?? '');
}

export function ReceiptPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['fin-receipt', id], queryFn: ({ signal }) => getJSON<Receipt>(`/v1/fin/receipts/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<null | 'allocate' | 'cancel' | Allocation>(null);
  const [notice, setNotice] = useState<keyof typeof r.done | null>(null);
  const x = q.data?.data;
  const numberOf = useNoteNumbers((x?.allocations ?? []).map((a) => a.invoice_id ?? ''));
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!x || !q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const may = settledSteps(x);
  const etag = q.data.etag;
  const open = (d: Exclude<typeof dialog, null>) => { setNotice(null); setDialog(d); };
  const common = (path: string, what: keyof typeof r.done): Common => ({
    open: true, onOpenChange: (v: boolean) => { if (!v) setDialog(null); }, path: `/v1/fin/receipts/${enc(id)}/${path}`, revision: etag, onReload: () => reread(q.refetch),
    onDone: () => { setNotice(what); setDialog(null); refreshFinance(qc); },
  });
  const content = () => (
    <>
      {notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{r.done[notice]}</p>}
      {may.allocate && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{s.left}{zhCN.colon}<MinorMoney m={x.unallocated} /></p>}
      {may.reverseFirst && allowed('fin:CancelDebtorReceipt') && <p className="mb-4 text-idpxyz-textMuted">{s.reverseFirst}</p>}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [r.cols.debtor, <Link key="d" to="/receivables/$id" params={{ id: x.debtor_party_id ?? '' }} search={{ entity: x.legal_entity_id } as Record<string, unknown>} className="text-idpxyz-accent underline">{x.debtor_party_id}</Link>],
          [f.jobs.cols.legalEntity, x.legal_entity_id],
          [r.cols.on, x.received_on],
          [r.cols.amount, <strong key="a"><MinorMoney m={x.amount} /></strong>],
          ...(x.bank_charges?.minor ? [[r.cols.charges, <MinorMoney key="c" m={x.bank_charges} />], [r.credited, <MinorMoney key="t" m={{ currency: x.amount?.currency, minor: (x.amount?.minor ?? 0) + (x.bank_charges.minor ?? 0) }} />]] as Array<[string, ReactNode]> : []),
          [s.left, <MinorMoney key="u" m={x.unallocated} />],
          [s.evidence, zhCN.withNote(x.evidence_ref ?? '', enums.name('fin.settlement.source', x.evidence_source))],
          [s.recordedBy, <span key="r">{x.recorded_by} · <DateTime at={x.recorded_at} /></span>],
          ...(x.state === 'CANCELLED' ? [[s.cancelled, <span key="x">{enums.name('fin.settlement.cancel', x.cancel_reason)} · {x.cancelled_by} · <DateTime at={x.cancelled_at} /></span>] as [string, ReactNode]] : []),
        ]} />
      </Section>
      <Section title={s.allocations}>
        <AllocationsTable x={x} numberOf={numberOf} itemLabel={r.noteName} item={(a) => <NoteLink id={a.invoice_id} number={numberOf(a.invoice_id)} />} reverse={may.reverse && allowed('fin:ReverseDebtorReceiptAllocation') ? open : undefined} />
      </Section>
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/receipts', label: r.title }} title={id} subtitle={zhCN.withNote(x.debtor_party_id ?? '', x.legal_entity_id ?? '')}
        status={<Tag tone={x.state === 'CANCELLED' ? 'danger' : 'info'}>{enums.name('fin.settlement.state', x.state)}</Tag>}
        actions={<>
          {may.allocate && allowed('fin:AllocateDebtorReceipt') && <Button variant="outline" className="text-[14px]" onClick={() => open('allocate')}>{r.allocate}</Button>}
          {may.cancel && allowed('fin:CancelDebtorReceipt') && <Button variant="outline" className="text-[14px]" onClick={() => open('cancel')}>{s.cancel}</Button>}
        </>}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {dialog === 'allocate' && <AllocateReceipt x={x} common={common('allocations', 'allocate')} />}
      {dialog === 'cancel' && <CancelSettledDialog common={common('cancel', 'cancel')} title={f.titled(s.cancel, id)} description={r.cancelNote} />}
      {dialog && typeof dialog === 'object' && <ReverseDialog common={common(`allocations/${dialog.allocation_no}/reverse`, 'reverse')} no={dialog.allocation_no ?? 0} number={numberOf(dialog.invoice_id)} amount={dialog.amount} note={r.reverseNote} />}
    </>
  );
}

function AllocateReceipt({ x, common }: { x: Receipt; common: Common }) {
  const q = useQuery({ ...openNotesQuery(x.legal_entity_id ?? '', x.debtor_party_id ?? ''), staleTime: 0, refetchOnMount: 'always' as const });
  const all = q.data ?? [];
  const currency = x.unallocated?.currency;
  return <AllocateDialog common={{ ...common, onReload: async () => (await Promise.all([common.onReload(), q.refetch({ throwOnError: true })]))[0] }}
    title={f.titled(r.allocate, x.receipt_id ?? '')} description={r.allocateNote} left={x.unallocated as FinMoney} items={openNotes(all, currency)} others={all.some((n) => n.currency !== currency && (n.open?.minor ?? 0) > 0)}
    texts={{ none: r.noItems, others: r.otherCurrency, notRead: r.notRead }} reading={q.isPending} error={q.data ? null : q.error} retry={() => void q.refetch()} />;
}
