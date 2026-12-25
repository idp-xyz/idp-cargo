import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button } from '@idpxyz/ui-primitives';
import { Download } from 'lucide-react';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useLegalEntity } from '../../api/entity';
import { download, toCSV } from '../../lib/csv';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { Facts, Section } from '../../components/DetailPage';
import { Tag } from '../../components/ProblemView';
import { EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, MinorMoney, today, useCurrencyDigits, useEntityFilter, usePaged } from '../../components/Lists';
import { changedDocumentsQuery, noteTone } from './notes';
import { NoteLink, ShipmentLink, csvAmount, enc, moneyColumn, useDebtors, type FinMoney } from './shared';

// 应收 (验收标准_阶段11_界面.md 二十一 10): the debit notes with something left to settle, the overdue ones marked, and a
// debtor's statement with a legal entity: its opening, entries, closing, what is open and how old it is. What is
// paid is recorded and allocated on the receipts' own page (V2.193).

const f = zhCN.finance;
const n = zhCN.finance.notes;
const r = zhCN.finance.receivables;
type Row = components['schemas']['fin.DebtorInvoiceSummary'];
type Statement = components['schemas']['fin.DebtorStatement'];
type CurrencyStatement = components['schemas']['fin.CurrencyStatement'];
type Item = components['schemas']['fin.StatementItem'];
type Entry = components['schemas']['fin.StatementEntry'];
type OnAccount = components['schemas']['fin.StatementReceipt'];

export interface ReceivablesSearch {
  entity?: string;
  debtor?: string;
  shipment?: string;
  kind?: string;
  show?: string; // OVERDUE or ALL; none: what is open
}

export function receivablesParams(s: ReceivablesSearch, entity: string): Record<string, string> {
  return { legal_entity_id: entity, debtor_party_id: s.debtor ?? '', shipment_id: (s.shipment ?? '').trim(), kind: s.show === 'ALL' ? (s.kind ?? '') : '',
    open: s.show === 'ALL' || s.show === 'OVERDUE' ? '' : 'true', overdue: s.show === 'OVERDUE' ? 'true' : '' };
}

export const receivablesCSVHeader = [n.cols.number, n.cols.kind, n.cols.debtor, f.jobs.cols.legalEntity, n.cols.date, n.cols.due, f.fields.currency, n.cols.total, n.cols.open, n.cols.overdue, n.cols.state, n.cols.shipment];
export function receivablesCSVCells(x: Row, name: (field: string, value?: string | null) => string, digits: (c: string) => number | undefined): unknown[] {
  return [x.number, name('fin.note.kind', x.kind), x.debtor_party_id, x.legal_entity_id, x.invoice_date, x.kind === 'DEBIT_NOTE' ? x.due_date : '', x.total?.currency, csvAmount(x.total, digits),
    x.kind === 'DEBIT_NOTE' ? csvAmount(x.open, digits) : '', x.days_overdue || '', name('fin.note.state', x.state), x.shipment_id];
}

export function ReceivablesPage() {
  const search = useSearch({ strict: false }) as ReceivablesSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const entity = useEntityFilter(search.entity);
  const debtors = useDebtors();
  const [shipment, setShipment] = useState(search.shipment ?? '');
  const list = usePaged<Row>('fin-notes', '/v1/fin/debtor-invoice-summaries', receivablesParams(search, entity.value));
  const set = (patch: Partial<ReceivablesSearch>) => void navigate({ to: '/receivables', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  return (
    <ListLayout title={r.title} state={list.q}
      filters={
        <FilterForm onApply={() => set({ shipment })}>
          <FilterSelect label={r.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={r.open} options={[{ value: 'OVERDUE', label: r.overdue }, { value: 'ALL', label: r.all }]} />
          {search.show === 'ALL' && <FilterSelect label={n.cols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('fin.note.kind')} />}
          <FilterSelect label={n.cols.debtor} value={search.debtor ?? ''} onChange={(v) => set({ debtor: v })} options={debtors} />
          <FilterText label={n.cols.shipment} value={shipment} onChange={setShipment} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </FilterForm>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{r.note}</p>
      <NotesTable caption={r.title} rows={list.rows} more={list.more} entity={entity.value} widthsKey="fin-notes"
        csv={{ name: `${r.title}.csv`, header: receivablesCSVHeader, cells: (x) => receivablesCSVCells(x, enums.name, digits) }} />
    </ListLayout>
  );
}

/** Debit and credit notes, for the receivables and a shipment's page; the notes of entity billed on a document that
 * changed since are marked. */
export function NotesTable({ caption, rows, more, entity, csv, widthsKey }: {
  caption: string; rows: Row[]; more?: { loading: boolean; load: () => void }; entity: string; csv?: { name: string; header: readonly string[]; cells: (r: Row) => readonly unknown[] }; widthsKey?: string;
}) {
  const enums = useEnums();
  const changed = useQuery(changedDocumentsQuery(entity));
  const change = new Map((changed.data ?? []).map((c) => [c.invoice_id ?? '', c.change ?? '']));
  const columns: Column<Row>[] = [
    { id: 'number', header: n.cols.number, accessorFn: (x) => x.number ?? '', cell: (c) => <NoteLink id={c.row.original.invoice_id} number={c.row.original.number} /> },
    { id: 'kind', header: n.cols.kind, accessorFn: (x) => enums.name('fin.note.kind', x.kind) },
    { id: 'debtor', header: n.cols.debtor, accessorFn: (x) => x.debtor_party_id ?? '', cell: (c) => <Link to="/receivables/$id" params={{ id: c.row.original.debtor_party_id ?? '' }} search={{ entity: c.row.original.legal_entity_id } as Record<string, unknown>} title={r.statement} className="text-idpxyz-accent underline">{c.row.original.debtor_party_id}</Link> },
    { id: 'shipment', header: n.cols.shipment, accessorFn: (x) => x.shipment_id ?? '', cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
    { id: 'date', header: n.cols.date, accessorFn: (x) => x.invoice_date ?? '' },
    { id: 'due', header: n.cols.due, accessorFn: (x) => (x.kind === 'DEBIT_NOTE' ? (x.due_date ?? '') : '') },
    { id: 'total', header: n.cols.total, enableSorting: false, accessorFn: () => '', cell: (c) => <MinorMoney m={c.row.original.total} /> },
    { id: 'open', header: n.cols.open, enableSorting: false, accessorFn: () => '', cell: (c) => (c.row.original.kind === 'DEBIT_NOTE' ? <MinorMoney m={c.row.original.open} /> : null) },
    { id: 'overdue', header: n.cols.overdue, accessorFn: (x) => x.days_overdue ?? 0, sortFn: 'basic', cell: (c) => (c.row.original.days_overdue ? <Tag tone="danger">{r.overdueBy(c.row.original.days_overdue)}</Tag> : null) },
    { id: 'state', header: n.cols.state, accessorFn: (x) => enums.name('fin.note.state', x.state), cell: (c) => <Tag tone={noteTone(c.row.original.state)}>{enums.name('fin.note.state', c.row.original.state)}</Tag> },
    { id: 'document', header: n.document, accessorFn: (x) => x.document_number ?? '', cell: (c) => {
      const what = change.get(c.row.original.invoice_id ?? '');
      return <span className="flex flex-wrap gap-1">{c.row.original.document_number}{what && <Tag tone="warning">{enums.name('fin.document.change', what)}</Tag>}</span>;
    } },
  ];
  return <DataTable caption={caption} columns={columns} rows={rows} rowKey={(x) => x.invoice_id ?? ''} more={more} widthsKey={widthsKey} csv={csv} />;
}

// --- a debtor's statement ---

/** Whether FIN states an account from one day to another: at most 366 days apart. */
export function statementDays(from: string, to: string): boolean {
  const days = (Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) / 86_400_000;
  return days >= 0 && days <= 366;
}

/** The first day of the month `months` before a day (YYYY-MM-DD). */
export function monthStart(day: string, months: number): string {
  const d = new Date(`${day}T00:00:00Z`);
  return new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() - months, 1)).toISOString().slice(0, 10);
}

const ages = ['not_due', 'days1_to30', 'days31_to60', 'days61_to90', 'over90'] as const;

/** A statement as a CSV: per currency its opening, entries, closing, open items and ageing, as FIN gave them. */
export function statementCSV(s: Statement, name: (field: string, value?: string | null) => string, digits: (c: string) => number | undefined): { header: string[]; rows: unknown[][] } {
  const amount = (m?: FinMoney) => csvAmount(m, digits);
  const rows: unknown[][] = [];
  for (const c of s.currencies ?? []) {
    const at = (part: string, ...cells: unknown[]) => rows.push([c.currency, part, ...cells]);
    at(r.opening, s.from, '', '', '', '', '', amount(c.opening));
    for (const e of c.entries ?? []) at(r.entries, e.date, name('fin.statement.entry', e.kind), e.number, e.document_number, '', amount(e.amount), amount(e.balance));
    at(r.closing, s.to, '', '', '', '', '', amount(c.closing));
    for (const i of c.open_items ?? []) at(r.items, i.invoice_date, name('fin.statement.entry', 'DEBIT_NOTE'), i.number, i.document_number, i.due_date, amount(i.open), '');
    for (const o of c.on_account ?? []) at(r.onAccount, o.received_on, name('fin.statement.entry', 'RECEIPT'), o.evidence_ref, '', '', amount(o.unallocated), '');
    for (const a of ages) at(r.ageing, '', r.ages[a], '', '', '', amount(c.ageing?.[a]), '');
  }
  return { header: Object.values(r.csv), rows };
}

export function StatementPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { entity?: string; from?: string; to?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const current = useLegalEntity();
  // a statement is one legal entity's: the address's, else the title bar's
  const entity = search.entity && search.entity !== 'ALL' ? search.entity : current;
  const from = search.from || monthStart(today(), 2);
  const to = search.to || today();
  const fits = statementDays(from, to);
  const [typed, setTyped] = useState({ from, to });
  const set = (patch: Record<string, string>) => void navigate({ to: '/receivables/$id', params: { id }, search: { ...search, entity, from, to, ...patch } as Record<string, unknown>, replace: true });
  const q = useQuery({
    queryKey: ['fin-statement', entity, id, from, to],
    queryFn: ({ signal }) => getJSON<Statement>(`/v1/fin/legal-entities/${enc(entity)}/debtors/${enc(id)}/statement?from=${enc(from)}&to=${enc(to)}`, signal),
    enabled: !!entity && fits,
  });
  const s = q.data?.data;
  const save = () => { if (!s) return; const { header, rows } = statementCSV(s, enums.name, digits); download(r.fileName(id, from, to), toCSV(header, rows)); };
  const filters = (
    <FilterForm onApply={() => set(typed)}>
      <FilterText label={r.from} type="date" value={typed.from} onChange={(v) => setTyped((t) => ({ ...t, from: v }))} />
      <FilterText label={r.to} type="date" value={typed.to} onChange={(v) => setTyped((t) => ({ ...t, to: v }))} />
      <EntityFilter param={entity || 'ALL'} onChange={(v) => set({ entity: v === 'ALL' ? '' : v })} />
    </FilterForm>
  );
  return (
    <ListLayout title={r.statementOf(id)} state={entity && fits ? q : { isPending: false, isError: false, error: null, refetch: () => undefined }} filters={filters}
      actions={<>
        <Button variant="outline" className="h-9 text-[14px]" onClick={() => void navigate({ to: '/receivables', search: { debtor: id, entity } as Record<string, unknown> })}>{r.toList}</Button>
        <Button variant="outline" className="h-9 text-[14px]" onClick={() => void navigate({ to: '/receipts', search: { debtor: id, entity } as Record<string, unknown> })}>{zhCN.settlement.receipts.toList}</Button>
        <Button variant="outline" className="h-9 text-[14px]" onClick={() => void navigate({ to: '/credit/$id', params: { id }, search: { entity } as Record<string, unknown> })}>{zhCN.settlement.receipts.toCredit}</Button>
        <Button variant="outline" className="h-9 text-[14px]" disabled={!s} onClick={save}><Download size={14} aria-hidden /> {zhCN.table.csv}</Button>
      </>}>
      {!entity ? <p role="status">{r.chooseEntity}</p>
        : !fits ? <p role="alert">{r.tooLong}</p>
        : (s?.currencies ?? []).length === 0 ? <p role="status">{r.nothing}</p>
          : (s?.currencies ?? []).map((c) => <CurrencyPart key={c.currency} c={c} from={s?.from ?? from} to={s?.to ?? to} />)}
    </ListLayout>
  );
}

function CurrencyPart({ c, from, to }: { c: CurrencyStatement; from: string; to: string }) {
  const enums = useEnums();
  return (
    <div className="mb-8">
      <Section title={r.inCurrency(c.currency ?? '')}>
        <Facts rows={[
          [r.openingBalance, <span key="o"><MinorMoney m={c.opening} /> <span className="text-idpxyz-textMuted">{r.before(from)}</span></span>],
          [r.closingBalance, <span key="c"><strong><MinorMoney m={c.closing} /></strong> <span className="text-idpxyz-textMuted">{r.asOf(to)}</span></span>],
          ...ages.map((a) => [f.titled(r.ageing, r.ages[a]), <MinorMoney key={a} m={c.ageing?.[a]} />] as [string, ReactNode]),
        ]} />
      </Section>
      <Section title={r.entries}>
        <DataTable<Entry> caption={r.entries} rows={c.entries ?? []} rowKey={(e, i) => `${e.kind}-${e.id}-${i}`}
          columns={[
            { id: 'date', header: r.date, accessorFn: (e) => e.date ?? '' },
            { id: 'kind', header: n.cols.kind, accessorFn: (e) => enums.name('fin.statement.entry', e.kind) },
            { id: 'number', header: n.cols.number, accessorFn: (e) => e.number ?? '', cell: (x) => (x.row.original.kind === 'DEBIT_NOTE' || x.row.original.kind === 'CREDIT_NOTE' ? <NoteLink id={x.row.original.id} number={x.row.original.number} /> : x.row.original.number) },
            { id: 'document', header: n.document, accessorFn: (e) => e.document_number ?? '' },
            moneyColumn('amount', r.amount, (e) => e.amount),
            moneyColumn('balance', r.balance, (e) => e.balance),
          ]} />
      </Section>
      <Section title={r.items}>
        <DataTable<Item> caption={r.items} rows={c.open_items ?? []} rowKey={(i) => i.invoice_id ?? ''}
          columns={[
            { id: 'number', header: n.cols.number, accessorFn: (i) => i.number ?? '', cell: (x) => <NoteLink id={x.row.original.invoice_id} number={x.row.original.number} /> },
            { id: 'date', header: n.cols.date, accessorFn: (i) => i.invoice_date ?? '' },
            { id: 'due', header: n.cols.due, accessorFn: (i) => i.due_date ?? '' },
            moneyColumn('total', n.cols.total, (i) => i.total), moneyColumn('credited', r.credited, (i) => i.credited), moneyColumn('settled', n.settled, (i) => i.settled), moneyColumn('open', n.cols.open, (i) => i.open),
            { id: 'overdue', header: n.cols.overdue, accessorFn: (i) => i.days_overdue ?? 0, sortFn: 'basic', cell: (x) => ((x.row.original.days_overdue ?? 0) > 0 ? <Tag tone="danger">{r.overdueBy(x.row.original.days_overdue ?? 0)}</Tag> : null) },
          ]} />
      </Section>
      {(c.on_account ?? []).length > 0 && (
        <Section title={r.onAccount}>
          <DataTable<OnAccount> caption={r.onAccount} rows={c.on_account ?? []} rowKey={(o) => o.receipt_id ?? ''}
            columns={[
              { id: 'receipt', header: n.receipt, accessorFn: (o) => o.receipt_id ?? '', cell: (x) => <Link to="/receipts/$id" params={{ id: x.row.original.receipt_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.receipt_id}</Link> },
              { id: 'on', header: r.receivedOn, accessorFn: (o) => o.received_on ?? '' },
              moneyColumn('credited', r.amount, (o) => o.credited),
              moneyColumn('left', r.unallocated, (o) => o.unallocated),
            ]} />
        </Section>
      )}
    </div>
  );
}
