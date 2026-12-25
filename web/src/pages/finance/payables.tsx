import { useId, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { Field, SelectField, TextField, missing } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityField, EntityFilter, FilterSelect, ListLayout, MinorMoney, newId, today, useCurrencyDigits, useCurrencyOptions, useEntityFilter, usePaged } from '../../components/Lists';
import { useChargeCodes } from './job-commands';
import { refreshFinance } from './jobs';
import { JobLink, amountOf, csvAmount, enc, moneyColumn, useCreditors, withValue, type FinMoney, type FinReceipt } from './shared';

// 应付 (验收标准_阶段11_界面.md 二十二 6, 7): the suppliers' invoices with their state, a view of those whose variance waits
// for approval and of the disputed ones, a creditor's open accruals and balance, and the recording of an invoice as it
// was received. FIN adds and converts; the total under the lines is only the sum of what was typed.

const f = zhCN.finance;
const p = zhCN.finance.payables;
type Row = components['schemas']['fin.CreditorInvoiceSummary'];
export type OpenAccrual = components['schemas']['fin.OpenAccrual'];
type Account = components['schemas']['fin.CreditorAccount'];
type OpenItem = components['schemas']['fin.CreditorOpenItem'];

export function creditorTone(state?: string): 'neutral' | 'info' | 'danger' | 'warning' {
  return state === 'MATCHED' ? 'info' : state === 'DISPUTED' ? 'warning' : state === 'CANCELLED' ? 'danger' : 'neutral';
}

export function InvoiceLink({ id, text }: { id?: string; text?: string }) {
  return id ? <Link to="/creditor-invoices/$id" params={{ id }} title={id} className="text-idpxyz-accent underline">{text || id}</Link> : null;
}

export interface PayablesSearch {
  entity?: string;
  creditor?: string;
  show?: string; // AWAITING, DISPUTED, OPEN or a state; none: all
}

export function payablesParams(s: PayablesSearch, entity: string): Record<string, string> {
  const state = s.show && s.show !== 'AWAITING' && s.show !== 'OPEN' ? s.show : '';
  return { legal_entity_id: entity, creditor_party_id: s.creditor ?? '', state, awaiting_approval: s.show === 'AWAITING' ? 'true' : '', open: s.show === 'OPEN' ? 'true' : '' };
}

export const payablesCSVHeader = [p.cols.id, p.cols.number, p.cols.creditor, f.jobs.cols.legalEntity, p.cols.date, f.fields.currency, p.cols.total, p.cols.open, p.cols.state, p.awaiting, p.cols.recorded];
export function payablesCSVCells(x: Row, name: (field: string, value?: string | null) => string, digits: (c: string) => number | undefined): unknown[] {
  return [x.invoice_id, x.supplier_invoice_no, x.creditor_party_id, x.legal_entity_id, x.invoice_date, x.total?.currency, csvAmount(x.total, digits), csvAmount(x.open, digits),
    name('fin.creditor.state', x.state), x.awaiting_approval ? p.yes : '', x.recorded_at];
}

export function PayablesPage() {
  const search = useSearch({ strict: false }) as PayablesSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const allowed = useCan();
  const current = useLegalEntity();
  const entity = useEntityFilter(search.entity);
  const creditors = useCreditors();
  const [recording, setRecording] = useState(false);
  const may = allowed('fin:ReadProfit');
  const set = (patch: Partial<PayablesSearch>) => void navigate({ to: '/payables', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const filters = (
    <div className="flex flex-wrap items-end gap-2">
      <FilterSelect label={p.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={p.all}
        options={[{ value: 'AWAITING', label: p.awaitingOnly }, { value: 'OPEN', label: p.openOnly }, ...enums.options('fin.creditor.state')]} />
      <FilterSelect label={p.cols.creditor} value={search.creditor ?? ''} onChange={(v) => set({ creditor: v })} options={creditors} />
      <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
    </div>
  );
  if (!may) return <NoRight title={p.title} />;
  return (
    <PayablesList search={search} entity={entity.value} filters={filters} csv={{ name: enums.name, digits }}
      actions={allowed('fin:RecordCreditorInvoice') && <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRecording(true)}>{p.record}</Button>}>
      {search.creditor && (entity.value ? <CreditorPart entity={entity.value} creditor={search.creditor} /> : <p role="status" className="text-idpxyz-textMuted">{p.chooseEntity}</p>)}
      {recording && <RecordInvoiceDialog entity={entity.value || current} creditor={search.creditor ?? ''} onClose={() => setRecording(false)} />}
    </PayablesList>
  );
}

/** A finance page of a person without fin:ReadProfit: nothing is asked and nothing reads as zero (二十二 19). */
export function NoRight({ title }: { title: string }) {
  return <ListLayout title={title} filters={null} state={{ isPending: false, isError: false, error: null, refetch: () => undefined }}><p role="status">{f.noCostRight}</p></ListLayout>;
}

function PayablesList({ search, entity, filters, actions, csv, children }: {
  search: PayablesSearch; entity: string; filters: ReactNode; actions: ReactNode; csv: { name: (field: string, value?: string | null) => string; digits: (c: string) => number | undefined }; children: ReactNode;
}) {
  const list = usePaged<Row>('fin-creditor-invoices', '/v1/fin/creditor-invoice-summaries', payablesParams(search, entity));
  const columns: Column<Row>[] = [
    { id: 'number', header: p.cols.number, accessorFn: (x) => x.supplier_invoice_no ?? '', cell: (c) => <InvoiceLink id={c.row.original.invoice_id} text={c.row.original.supplier_invoice_no} /> },
    { id: 'creditor', header: p.cols.creditor, accessorFn: (x) => x.creditor_party_id ?? '' },
    { id: 'date', header: p.cols.date, accessorFn: (x) => x.invoice_date ?? '' },
    moneyColumn('total', p.cols.total, (x) => x.total),
    moneyColumn('open', p.cols.open, (x) => x.open),
    { id: 'state', header: p.cols.state, accessorFn: (x) => csv.name('fin.creditor.state', x.state), cell: (c) => (
      <span className="flex flex-wrap gap-1">
        <Tag tone={creditorTone(c.row.original.state)}>{csv.name('fin.creditor.state', c.row.original.state)}</Tag>
        {c.row.original.awaiting_approval && <Tag tone="warning">{p.awaiting}</Tag>}
      </span>) },
    { id: 'recorded', header: p.cols.recorded, accessorFn: (x) => x.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
    { id: 'id', header: p.cols.id, accessorFn: (x) => x.invoice_id ?? '' },
  ];
  return (
    <ListLayout title={p.title} state={list.q} filters={filters} actions={actions}>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{p.note}</p>
      <DataTable caption={p.title} columns={columns} rows={list.rows} rowKey={(x) => x.invoice_id ?? ''} more={list.more} widthsKey="fin-creditor-invoices"
        csv={{ name: `${p.title}.csv`, header: payablesCSVHeader, cells: (x) => payablesCSVCells(x, csv.name, csv.digits) }} />
      <div className="mt-6">{children}</div>
    </ListLayout>
  );
}

// --- a creditor's accruals and balance ---

export const accrualsQuery = (entity: string, creditor: string) => ({
  queryKey: ['fin-accruals', entity, creditor],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: OpenAccrual[] }>(`/v1/fin/legal-entities/${enc(entity)}/creditors/${enc(creditor)}/accruals`, signal)).data.items ?? [],
  enabled: !!entity && !!creditor,
});

/** Where an accrual is: the job's or the pool's page. */
export function AccrualWhere({ a }: { a: { target?: { kind?: string; id?: string; line_no?: number } } }) {
  const enums = useEnums();
  const t = a.target;
  return (
    <span>{enums.name('fin.accrual.kind', t?.kind)}{' '}
      {t?.kind === 'POOL_COST' ? <Link to="/pools/$id" params={{ id: t.id ?? '' }} className="text-idpxyz-accent underline">{t.id}</Link> : <JobLink id={t?.id} />}{' '}
      {p.lineNo(t?.line_no ?? 0)}</span>
  );
}

export const creditorAccountQuery = (entity: string, creditor: string) => ({
  queryKey: ['fin-creditor-account', entity, creditor],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Account>(`/v1/fin/legal-entities/${enc(entity)}/creditors/${enc(creditor)}/account`, signal),
});

function CreditorPart({ entity, creditor }: { entity: string; creditor: string }) {
  const enums = useEnums();
  const accruals = useQuery(accrualsQuery(entity, creditor));
  const account = useQuery(creditorAccountQuery(entity, creditor));
  const money = (list?: FinMoney[] | null) => ((list ?? []).length === 0 ? p.nothingOwed : (list ?? []).map((m, i) => <span key={m.currency} className="mr-3">{i > 0 && zhCN.sep}<MinorMoney m={m} /></span>));
  return (
    <>
      <Section title={f.titled(p.accruals, creditor)}>
        <p className="text-[13px] text-idpxyz-textMuted">{p.accrualsNote}</p>
        {accruals.isPending ? <LoadingState title={zhCN.states.loading} /> : accruals.isError ? <ProblemView error={accruals.error} onRetry={() => void accruals.refetch()} /> : (
          <DataTable<OpenAccrual> caption={f.titled(p.accruals, creditor)} rows={accruals.data} rowKey={(a) => `${a.target?.kind}-${a.target?.id}-${a.target?.line_no}`}
            columns={[
              { id: 'where', header: p.accCols.where, accessorFn: (a) => a.target?.id ?? '', cell: (c) => <AccrualWhere a={c.row.original} /> },
              { id: 'reference', header: p.accCols.reference, accessorFn: (a) => a.reference ?? '' },
              { id: 'supplier', header: p.accCols.supplierRef, accessorFn: (a) => a.supplier_ref ?? '' },
              { id: 'code', header: f.jobs.lineCols.code, accessorFn: (a) => a.charge_code ?? '' },
              { id: 'creditor', header: p.cols.creditor, accessorFn: (a) => a.creditor_party_id ?? '', cell: (c) => c.row.original.creditor_party_id || <span className="text-idpxyz-textMuted">{f.jobs.noCreditor}</span> },
              moneyColumn('amount', p.accCols.amount, (a) => a.amount),
              moneyColumn('matched', f.jobs.lineCols.matched, (a) => a.matched),
              moneyColumn('open', p.accCols.open, (a) => a.open),
              { id: 'status', header: p.cols.state, accessorFn: (a) => enums.name('fin.cost.status', a.status) },
            ]} />
        )}
      </Section>
      <Section title={f.titled(p.account, creditor)}>
        {account.isPending ? <LoadingState title={zhCN.states.loading} /> : account.isError ? <ProblemView error={account.error} onRetry={() => void account.refetch()} /> : (
          <>
            <p>{p.owed}{zhCN.colon}{money(account.data.data.open)}</p>
            {(account.data.data.on_account ?? []).length > 0 && <p>{p.onAccount}{zhCN.colon}{money(account.data.data.on_account)}</p>}
            <p><Link to="/payments" search={{ creditor, entity } as Record<string, unknown>} className="text-idpxyz-accent underline">{zhCN.settlement.payments.toList}</Link></p>
            <DataTable<OpenItem> caption={f.titled(p.account, creditor)} rows={account.data.data.open_items ?? []} rowKey={(i) => i.invoice_id ?? ''}
              columns={[
                { id: 'number', header: p.cols.number, accessorFn: (i) => i.supplier_invoice_no ?? '', cell: (c) => <InvoiceLink id={c.row.original.invoice_id} text={c.row.original.supplier_invoice_no} /> },
                { id: 'date', header: p.cols.date, accessorFn: (i) => i.invoice_date ?? '' },
                { id: 'days', header: p.days, accessorFn: (i) => i.days_since_invoice ?? 0, sortFn: 'basic' },
                moneyColumn('total', p.cols.total, (i) => i.total), moneyColumn('paid', p.paid, (i) => i.paid), moneyColumn('open', p.cols.open, (i) => i.open),
                { id: 'payable', header: p.payable, accessorFn: (i) => (i.payable ? p.yes : i.awaiting_approval ? p.awaiting : enums.name('fin.creditor.state', i.state)) },
              ]} />
          </>
        )}
      </Section>
    </>
  );
}

// --- recording an invoice ---

export interface InvoiceLineForm { code: string; description: string; ref: string; amount: string }
export interface InvoiceForm { entity: string; creditor: string; number: string; date: string; currency: string; taxKind: string; taxNumber: string; lines: InvoiceLineForm[] }

/** What the lines typed come to, or nothing while one of them is no amount. */
export function linesTotal(lines: readonly InvoiceLineForm[], currency: string, digits: (c: string) => number | undefined): FinMoney | null {
  let sum = 0;
  for (const l of lines) {
    const a = amountOf(l.amount, currency, digits);
    if (typeof a === 'string') return null;
    sum += a.minor ?? 0;
  }
  return { currency, minor: sum };
}

/** An invoice's body as FIN takes it: every line with a charge code and an amount above zero, the tax document whole or
 * not at all. */
export function invoiceBody(id: string, x: InvoiceForm, digits: (c: string) => number | undefined): Record<string, unknown> | string {
  const m = missing([[zhCN.lists.legalEntity, x.entity], [p.cols.creditor, x.creditor], [p.cols.number, x.number], [p.cols.date, x.date], [f.fields.currency, x.currency]]);
  if (m) return m;
  if (!!x.taxKind !== !!x.taxNumber.trim()) return p.taxTogether;
  const lines: Record<string, unknown>[] = [];
  for (const [i, l] of x.lines.entries()) {
    if (!l.code) return p.lineNeeds(i + 1, f.jobs.lineCols.code);
    const a = amountOf(l.amount, x.currency, digits);
    if (typeof a === 'string') return p.lineSays(i + 1, a);
    if ((a.minor ?? 0) <= 0) return p.lineSays(i + 1, p.aboveZero);
    lines.push({ charge_code: l.code, amount: a.minor, ...(l.description.trim() ? { description: l.description.trim() } : {}), ...(l.ref.trim() ? { supplier_ref: l.ref.trim() } : {}) });
  }
  if (lines.length === 0) return p.oneLine;
  return { invoice_id: id, legal_entity_id: x.entity, creditor_party_id: x.creditor, supplier_invoice_no: x.number.trim(), invoice_date: x.date, currency: x.currency,
    ...(x.taxKind ? { tax_document_kind: x.taxKind, tax_document_number: x.taxNumber.trim() } : {}), lines };
}

const emptyLine: InvoiceLineForm = { code: '', description: '', ref: '', amount: '' };

function RecordInvoiceDialog({ entity, creditor, onClose }: { entity: string; creditor: string; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const creditors = useCreditors();
  const currencies = useCurrencyOptions();
  const codes = useChargeCodes();
  const [id] = useState(() => newId('CI'));
  const [x, setX] = useState<InvoiceForm>({ entity, creditor, number: '', date: today(), currency: 'CNY', taxKind: '', taxNumber: '', lines: [emptyLine] });
  const set = (patch: Partial<InvoiceForm>) => setX((was) => ({ ...was, ...patch }));
  const line = (i: number, patch: Partial<InvoiceLineForm>) => set({ lines: x.lines.map((l, k) => (k === i ? { ...l, ...patch } : l)) });
  const total = linesTotal(x.lines, x.currency, digits);
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={p.record} description={p.recordNote} path="/v1/fin/creditor-invoices" body={() => invoiceBody(id, x, digits)}
      onDone={(a: Answer<unknown>) => { refreshFinance(qc); onClose(); void navigate({ to: '/creditor-invoices/$id', params: { id: (a.data as FinReceipt).subject_id || id } }); }}>
      <EntityField value={x.entity} onChange={(v) => set({ entity: v })} />
      <SelectField label={p.cols.creditor} hint={p.creditorHint} value={x.creditor} onChange={(v) => set({ creditor: v })} empty="" options={withValue(creditors, x.creditor)} />
      <TextField label={p.cols.number} value={x.number} onChange={(v) => set({ number: v })} required maxLength={64} />
      <DateField label={p.cols.date} value={x.date} onChange={(v) => set({ date: v })} />
      <SelectField label={f.fields.currency} value={x.currency} onChange={(v) => set({ currency: v })} empty="" options={withValue(currencies, x.currency)} />
      <SelectField label={p.taxKind} value={x.taxKind} onChange={(v) => set({ taxKind: v })} empty={p.noTaxDocument} options={enums.options('fin.creditor.tax_document')} />
      {x.taxKind && <TextField label={p.taxNumber} value={x.taxNumber} onChange={(v) => set({ taxNumber: v })} required maxLength={64} />}
      {x.lines.map((l, i) => (
        <fieldset key={i} className="border border-idpxyz-border rounded px-3 pb-3 flex flex-col gap-2" aria-label={p.lineNo(i + 1)}>
          <legend className="text-[14px] px-1">{p.lineNo(i + 1)}</legend>
          <SelectField label={f.jobs.lineCols.code} value={l.code} onChange={(v) => line(i, { code: v })} empty="" options={codes} />
          <TextField label={p.lineAmount} value={l.amount} onChange={(v) => line(i, { amount: v })} required maxLength={24} />
          <TextField label={p.lineRef} hint={p.lineRefHint} value={l.ref} onChange={(v) => line(i, { ref: v })} maxLength={64} />
          <TextField label={f.jobs.fields.description} value={l.description} onChange={(v) => line(i, { description: v })} maxLength={200} />
          {x.lines.length > 1 && <Button variant="outline" className="self-start text-[13px]" onClick={() => set({ lines: x.lines.filter((_, k) => k !== i) })}>{p.removeLine(i + 1)}</Button>}
        </fieldset>
      ))}
      <Button variant="outline" className="self-start text-[14px]" onClick={() => set({ lines: [...x.lines, { ...emptyLine, code: x.lines.at(-1)?.code ?? '' }] })}>{p.addLine}</Button>
      <p>{p.sum}{zhCN.colon}{total ? <strong><MinorMoney m={total} /></strong> : <span className="text-idpxyz-textMuted">{p.sumLater}</span>}</p>
    </CommandDialog>
  );
}

/** A day (YYYY-MM-DD), by the browser's date input. */
export function DateField({ label, value, onChange, hint }: { label: string; value: string; onChange: (v: string) => void; hint?: string }) {
  const id = useId();
  return (
    <Field label={label} hint={hint} id={id}>
      <input id={id} type="date" className="h-9 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]" value={value} onChange={(e) => onChange(e.target.value)} required
        aria-describedby={hint ? `${id}-hint` : undefined} />
    </Field>
  );
}
