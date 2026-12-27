import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, MinorMoney, useEntityFilter, usePaged } from '../../components/Lists';
import { JobCommands, type JobDialog } from './job-commands';
import { JobLink, NoteLink, ShipmentLink, billable, enc, fxText, isDiscount, latest, moneyColumn, reread, useDebtors, type ChargeLine, type FinReceipt, type FreightJob, type SideVersion } from './shared';

// 作业单 (验收标准_阶段11_界面.md 二十一 5, 6): the tenant's jobs, without amounts (they need fin:ReadProfit), and the page
// of one: its charge lines with what is sold and what it costs side by side, their versions with their reasons, the
// profit as FIN tells it, and its bills; priced by an accepted quote or the rate cards, lines recorded and revised,
// accruals released, billed, and cancelled when it was opened by mistake.

const f = zhCN.finance;
const j = zhCN.finance.jobs;
const cl = zhCN.monthEnd.closing;
type Row = components['schemas']['fin.FreightJobSummary'];

export function jobTone(state?: string): 'neutral' | 'info' | 'danger' {
  return state === 'OPEN' ? 'info' : state === 'CANCELLED' ? 'danger' : 'neutral';
}

export interface JobsSearch {
  entity?: string;
  customer?: string;
  shipment?: string;
  state?: string;
  unbilled?: string;
}

export function jobsParams(s: JobsSearch, entity: string): Record<string, string> {
  return { legal_entity_id: entity, customer_party_id: s.customer ?? '', shipment_id: (s.shipment ?? '').trim(), state: s.state ?? '', unbilled: s.unbilled === '1' ? 'true' : '' };
}

export const jobsCSVHeader = Object.values(j.cols);
export function jobsCSVCells(r: Row, name: (field: string, value?: string | null) => string): unknown[] {
  return [r.job_id, r.shipment_id, r.customer_party_id, r.legal_entity_id, name('fin.job.kind', r.kind), name('fin.job.state', r.state), r.opened_at, r.unbilled_lines];
}

export function JobsPage() {
  const search = useSearch({ strict: false }) as JobsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const entity = useEntityFilter(search.entity);
  const customers = useDebtors();
  const [shipment, setShipment] = useState(search.shipment ?? '');
  const list = usePaged<Row>('fin-jobs', '/v1/fin/job-summaries', jobsParams(search, entity.value));
  const set = (patch: Partial<JobsSearch>) => void navigate({ to: '/jobs', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  return (
    <ListLayout title={j.title} state={list.q}
      filters={
        <FilterForm onApply={() => set({ shipment })}>
          <FilterText label={j.cols.shipment} value={shipment} onChange={setShipment} />
          <FilterSelect label={j.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('fin.job.state')} />
          <FilterSelect label={j.cols.customer} value={search.customer ?? ''} onChange={(v) => set({ customer: v })} options={customers} />
          <FilterSelect label={j.cols.unbilled} value={search.unbilled ?? ''} onChange={(v) => set({ unbilled: v })} options={[{ value: '1', label: j.withUnbilled }]} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </FilterForm>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{j.listNote}</p>
      <JobsTable caption={j.title} rows={list.rows} more={list.more} csv />
    </ListLayout>
  );
}

/** Jobs without their amounts, for the list and a shipment's page. */
export function JobsTable({ caption, rows, more, csv }: { caption: string; rows: Row[]; more?: { loading: boolean; load: () => void }; csv?: boolean }) {
  const enums = useEnums();
  const columns: Column<Row>[] = [
    { id: 'id', header: j.cols.id, accessorFn: (r) => r.job_id ?? '', cell: (c) => <JobLink id={c.row.original.job_id} /> },
    { id: 'shipment', header: j.cols.shipment, accessorFn: (r) => r.shipment_id ?? '', cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
    { id: 'customer', header: j.cols.customer, accessorFn: (r) => r.customer_party_id ?? '' },
    { id: 'legalEntity', header: j.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
    { id: 'kind', header: j.cols.kind, accessorFn: (r) => enums.name('fin.job.kind', r.kind) },
    { id: 'state', header: j.cols.state, accessorFn: (r) => enums.name('fin.job.state', r.state), cell: (c) => <Tag tone={jobTone(c.row.original.state)}>{enums.name('fin.job.state', c.row.original.state)}</Tag> },
    { id: 'opened', header: j.cols.opened, accessorFn: (r) => r.opened_at ?? '', cell: (c) => <DateTime at={c.row.original.opened_at} /> },
    { id: 'unbilled', header: j.cols.unbilled, accessorFn: (r) => r.unbilled_lines ?? 0, sortFn: 'basic' },
  ];
  return (
    <DataTable caption={caption} columns={columns} rows={rows} rowKey={(r) => r.job_id ?? ''} more={more} widthsKey={csv ? 'fin-jobs' : undefined}
      csv={csv ? { name: `${caption}.csv`, header: jobsCSVHeader, cells: (r) => jobsCSVCells(r, enums.name) } : undefined} />
  );
}

// --- one job ---

export const jobQuery = (id: string) => ({
  queryKey: ['fin-job', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<FreightJob>(`/v1/fin/jobs/${enc(id)}`, signal),
});

/** Reads again what a command on a job changes: the job, the lists of jobs and notes, a note, and a debtor's account. */
export function refreshFinance(qc: QueryClient): void {
  for (const key of ['fin-job', 'fin-jobs', 'fin-notes', 'fin-note', 'fin-statement', 'fin-fapiao', 'fin-fapiao-list', 'fin-creditor-invoices', 'fin-creditor-invoice', 'fin-accruals', 'fin-creditor-account', 'fin-pools', 'fin-pool', 'fin-consol-profit', 'fin-profits', 'fin-reviews', 'fin-receipts', 'fin-receipt', 'fin-open-notes', 'fin-payments', 'fin-payment', 'fin-credit', 'fin-credit-exposure',
    'fin-policy', 'fin-periods', 'fin-subjects', 'fin-closable', 'fin-postings', 'fin-posting', 'fin-settings', 'fin-after', 'to-dos']) void qc.invalidateQueries({ queryKey: [key] });
}

/** What a person may do with a line of an open job: a billed revenue goes back by a credit note first; a cost matched
 * or released stays as it is; a quote's discount has no cost (FIN's rules, which decide). */
export function lineSteps(l: ChargeLine): { sell: boolean; cost: boolean; release: boolean } {
  const settled = l.cost_status === 'MATCHED' || l.cost_status === 'RELEASED';
  return { sell: latest(l.sell)?.status !== 'INVOICED', cost: !settled && !isDiscount(l), release: (l.cost ?? []).length > 0 && !settled };
}

export function JobPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const allowed = useCan();
  // without fin:ReadProfit nothing of the job's money shows, and nothing reads as zero (二十一 11)
  if (!allowed('fin:ReadProfit'))
    return <DetailPage back={{ to: '/jobs', label: j.title }} title={id} tabs={[{ id: 'none', label: zhCN.docs.tabs.overview, content: () => <p role="status">{f.noProfitRight}</p> }]} />;
  return <Job id={id} />;
}

function Job({ id }: { id: string }) {
  const search = useSearch({ strict: false }) as { tab?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(jobQuery(id));
  const [dialog, setDialog] = useState<JobDialog>(null);
  const [notice, setNotice] = useState<{ what: string; receipt: FinReceipt } | null>(null);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>; // a read again that fails keeps the page and an open dialog
  const x = q.data.data;
  const open = x.state === 'OPEN';
  const lines = x.lines ?? [];
  const recognized = latest(x.recognitions);
  const show = (d: JobDialog) => () => { setNotice(null); setDialog(d); };
  const action = (label: string, perm: string, d: JobDialog, when = true) =>
    open && when && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={show(d)}>{label}</Button> : null;
  const priced = (x.bases ?? []).length > 0;
  const overview = () => (
    <>
      {notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{doneNotice(notice.what, notice.receipt, x)}</p>}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [j.cols.shipment, <ShipmentLink key="s" id={x.shipment_id} />],
          [j.cols.customer, x.customer_party_id],
          [j.cols.legalEntity, x.legal_entity_id],
          [j.cols.kind, enums.name('fin.job.kind', x.kind)],
          [j.functionalCurrency, x.functional_currency],
          [j.cols.opened, <DateTime key="o" at={x.opened_at} />],
          [j.recognition, recognized ? f.withWhy(recognized.on ?? '', enums.name('fin.job.recognition', recognized.source)) : <span key="r" className="text-idpxyz-textMuted">{j.notRecognized}</span>],
          ...(x.state === 'CANCELLED' ? [[j.cancelled, <span key="c">{x.cancel_reason} · <DateTime at={x.cancelled_at} /></span>] as [string, ReactNode]] : []),
        ]} />
      </Section>
      <Section title={j.lines} actions={<>
        {action(j.actions.basis, 'fin:ApplyPricingBasis', 'basis')}
        {action(j.actions.rate, 'fin:RateFreightJob', 'rate', !priced)}
        {action(j.actions.line, 'fin:RecordChargeLine', 'line')}
      </>}>
        {open && lines.length === 0 && <p role="status" className="text-idpxyz-textMuted">{j.noLines}</p>}
        <LinesTable job={x} open={open} onDialog={(d) => show(d)()} />
      </Section>
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/jobs', label: j.title }} title={x.job_id ?? id} subtitle={zhCN.withNote(x.customer_party_id ?? '', x.shipment_id ?? '')}
        status={<Tag tone={jobTone(x.state)}>{enums.name('fin.job.state', x.state)}</Tag>}
        actions={[
          action(j.actions.debit, 'fin:IssueDebitNote', 'debit', lines.some(billable)),
          action(j.actions.cancel, 'fin:CancelFreightJob', 'cancel'),
          action(cl.recognition, 'fin:ChangeRevenueRecognition', 'recognition'),
          action(cl.close, 'fin:CloseFreightJob', 'close'), // one without lines too: FIN decides, and says what keeps it open
          x.state === 'CLOSED' && allowed('fin:ReopenFreightJob') && <Button key="reopen" variant="outline" className="text-[14px]" onClick={show('reopen')}>{cl.reopen}</Button>,
        ]}
        tabs={[
          { id: 'overview', label: j.tabs.lines, content: overview },
          { id: 'profit', label: j.tabs.profit, content: () => <ProfitPanel id={id} /> },
          { id: 'notes', label: j.tabs.notes, content: () => <JobNotes job={x} actions={action(j.actions.debit, 'fin:IssueDebitNote', 'debit', lines.some(billable))} /> },
          { id: 'history', label: j.tabs.history, content: () => <JobHistory job={x} /> },
        ]} initialTab={search.tab} />
      <JobCommands key={JSON.stringify(dialog)} job={x} revision={q.data.etag} dialog={dialog} close={() => setDialog(null)} reload={() => reread(q.refetch)}
        done={(what, answer: Answer<unknown>) => { setNotice({ what, receipt: answer.data as FinReceipt }); setDialog(null); refreshFinance(qc); }} />
    </>
  );
}

/** How many lines the job has of the quote or estimate applied as its no-th. */
export function linesOfBasis(job: FreightJob | undefined, no: number): number {
  return (job?.lines ?? []).filter((l) => l.basis_no === no).length;
}

/** What a command came to, in words: the note's number with its page, the lines a pricing added, or what was done. */
function doneNotice(what: string, r: FinReceipt, job: FreightJob): ReactNode {
  if (what === 'debit') return <IssuedNote number={r.number} job={job} />;
  if (what === 'rate') return j.linesAdded(r.version ?? 0);
  // a quote's receipt numbers the quotes applied, not the lines (the review, M2): counted once the job is read again
  if (what === 'basis') return j.linesAdded(linesOfBasis(job, r.version ?? 0));
  return j.done[what as keyof typeof j.done] ?? cl.done[what as keyof typeof cl.done] ?? zhCN.command.done;
}

/** A note just issued: the receipt is the job's and names its number; the job, read again, says which note that is. */
export function IssuedNote({ number, job }: { number?: string; job?: FreightJob }) {
  const note = (job?.notes ?? []).find((n) => n.number === number);
  return <span>{f.notes.issued} {note ? <NoteLink id={note.invoice_id} number={number} /> : number}</span>;
}

function LinesTable({ job, open, onDialog }: { job: FreightJob; open: boolean; onDialog: (d: JobDialog) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const [shown, setShown] = useState<number | null>(null);
  const line = (job.lines ?? []).find((l) => l.line_no === shown);
  const side = (v: SideVersion | undefined, status: string | undefined, field: string) => (v ? (
    <span className="flex flex-col">
      <MinorMoney m={v.amount} />
      {v.amount?.currency !== job.functional_currency && <span className="text-[13px] text-idpxyz-textMuted">{j.local} <MinorMoney m={v.local} /></span>}
      <span className="text-[13px] text-idpxyz-textMuted">{enums.name(field, status)}</span>
    </span>
  ) : <Unset />);
  const columns: Column<ChargeLine>[] = [
    { id: 'no', header: j.lineCols.no, accessorFn: (l) => l.line_no ?? 0, sortFn: 'basic' },
    { id: 'code', header: j.lineCols.code, accessorFn: (l) => l.charge_code ?? '', cell: (c) => <span className="flex flex-col"><span>{c.row.original.charge_code}</span>{c.row.original.description && <span className="text-[13px] text-idpxyz-textMuted">{c.row.original.description}</span>}</span> },
    { id: 'source', header: j.lineCols.source, accessorFn: (l) => enums.name('fin.line.source', l.source) },
    { id: 'debtor', header: j.lineCols.debtor, accessorFn: (l) => latest(l.sell)?.party_id ?? '' },
    { id: 'sell', header: j.lineCols.sell, enableSorting: false, accessorFn: () => '', cell: (c) => { const v = latest(c.row.original.sell); return side(v, v?.status, 'fin.sell.status'); } },
    { id: 'creditor', header: j.lineCols.creditor, accessorFn: (l) => latest(l.cost)?.party_id ?? '', cell: (c) => { const v = latest(c.row.original.cost); return v ? v.party_id || <span className="text-idpxyz-textMuted">{j.noCreditor}</span> : <Unset />; } },
    { id: 'cost', header: j.lineCols.cost, enableSorting: false, accessorFn: () => '', cell: (c) => side(latest(c.row.original.cost), c.row.original.cost_status, 'fin.cost.status') },
    { id: 'matched', header: j.lineCols.matched, enableSorting: false, accessorFn: () => '', cell: (c) => (c.row.original.cost_matched?.minor ? <MinorMoney m={c.row.original.cost_matched} /> : null) },
    {
      id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
      cell: (c) => {
        const l = c.row.original;
        const no = l.line_no ?? 0;
        const may = lineSteps(l);
        const button = (label: string, d: JobDialog) => <Button key={label} variant="outline" className="text-[13px]" onClick={() => onDialog(d)}>{label}</Button>;
        return (
          <div className="flex flex-wrap gap-1">
            <Button variant="outline" className="text-[13px]" aria-expanded={shown === no} onClick={() => setShown(shown === no ? null : no)}>{shown === no ? j.hideVersions : j.showVersions(no)}</Button>
            {open && may.sell && allowed('fin:ReviseChargeSide') && button((l.sell ?? []).length ? j.actions.reviseSell : j.actions.addSell, { revise: no, side: 'SELL' })}
            {open && may.cost && allowed('fin:ReviseChargeSide') && button((l.cost ?? []).length ? j.actions.reviseCost : j.actions.addCost, { revise: no, side: 'COST' })}
            {open && may.release && allowed('fin:ReleaseJobAccrual') && button(j.actions.release, { release: no })}
          </div>
        );
      },
    },
  ];
  return (
    <>
      <DataTable caption={j.lines} columns={columns} rows={job.lines ?? []} rowKey={(l) => String(l.line_no)} />
      {line && <LineVersions line={line} currency={job.functional_currency ?? ''} />}
    </>
  );
}

type VersionRow = SideVersion & { side: 'SELL' | 'COST' };

/** Every version of a line's revenue and cost: what changed, why, by whom, and the rate it was converted at. */
function LineVersions({ line, currency }: { line: ChargeLine; currency: string }) {
  const enums = useEnums();
  const rows: VersionRow[] = [...(line.sell ?? []).map((v) => ({ ...v, side: 'SELL' as const })), ...(line.cost ?? []).map((v) => ({ ...v, side: 'COST' as const }))];
  const columns: Column<VersionRow>[] = [
    { id: 'side', header: j.verCols.side, accessorFn: (v) => enums.name('fin.line.side', v.side) },
    { id: 'version', header: j.verCols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
    { id: 'party', header: j.verCols.party, accessorFn: (v) => v.party_id ?? '' },
    moneyColumn('amount', j.verCols.amount, (v) => v.amount),
    moneyColumn('local', j.local, (v) => v.local),
    { id: 'fx', header: j.verCols.fx, enableSorting: false, accessorFn: (v) => fxText(v.fx, v.amount?.currency, currency, enums.name) },
    { id: 'status', header: j.verCols.status, accessorFn: (v) => enums.name(v.side === 'SELL' ? 'fin.sell.status' : 'fin.cost.status', v.status), cell: (c) => (
      <span>{enums.name(c.row.original.side === 'SELL' ? 'fin.sell.status' : 'fin.cost.status', c.row.original.status)}{c.row.original.invoice_id && <> · <NoteLink id={c.row.original.invoice_id} /></>}</span>) },
    { id: 'change', header: j.verCols.change, accessorFn: (v) => (v.change_type ? enums.name('fin.cost.change', v.change_type) : '') },
    { id: 'reason', header: zhCN.reason.label, accessorFn: (v) => v.reason ?? '' },
    { id: 'by', header: j.verCols.by, accessorFn: (v) => who(v.recorded_by) },
    { id: 'at', header: j.verCols.at, accessorFn: (v) => v.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
  ];
  return (
    <Section title={j.versionsOf(line.line_no ?? 0, line.charge_code ?? '')}>
      {line.reason && <p>{j.recordedFor(line.reason)}</p>}
      <DataTable caption={j.versionsOf(line.line_no ?? 0, line.charge_code ?? '')} columns={columns} rows={rows} rowKey={(v) => `${v.side}-${v.version}`} />
    </Section>
  );
}

// a route written before the contract gives bodies (V2.106): its answer as fin's adapter writes it (getJobProfit)
interface CodeProfit { charge_code: string; revenue: Money; cost: Money; profit: Money }
interface PoolShare { pool_id: string; line_no: number; charge_code: string; method: string; local: Money; pending: boolean }
type Money = components['schemas']['kernel.Money'];
export interface JobProfit {
  revenue: Money; invoiced: Money; cost: Money; cost_matched: Money; cost_accrued: Money; pool_cost: Money; profit: Money; profit_basis: string; pending_in_profit: Money;
  former_shares_pending: Money; rerouting_loss: Money; by_charge_code: CodeProfit[];
  pool_shares: PoolShare[];
}

function ProfitPanel({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['fin-job', id, 'profit'], queryFn: ({ signal }) => getJSON<JobProfit>(`/v1/fin/jobs/${enc(id)}/profit`, signal) });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const p = q.data.data;
  const money = (k: 'revenue' | 'cost' | 'profit') => moneyColumn<CodeProfit>(k, j.profit[k], (c) => c[k]);
  return (
    <>
      <Section title={j.profit.total}>
        <Facts rows={[
          [j.profit.revenue, <MinorMoney key="r" m={p.revenue} />],
          [j.profit.invoiced, <MinorMoney key="i" m={p.invoiced} />],
          [j.profit.cost, <MinorMoney key="c" m={p.cost} />],
          [j.profit.matched, <MinorMoney key="m" m={p.cost_matched} />],
          [j.profit.accrued, <MinorMoney key="a" m={p.cost_accrued} />],
          [j.profit.pool, <MinorMoney key="p" m={p.pool_cost} />],
          [j.profit.profit, <strong key="f"><MinorMoney m={p.profit} /></strong>],
          ...(p.rerouting_loss?.minor ? [[j.profit.loss, <MinorMoney key="l" m={p.rerouting_loss} />] as [string, ReactNode]] : []),
          ...(p.former_shares_pending?.minor ? [[j.profit.pending, <span key="s"><MinorMoney m={p.former_shares_pending} /> {p.profit_basis === 'INCLUDED_MARKED' ? j.profit.pendingIn : j.profit.pendingOut}</span>] as [string, ReactNode]] : []),
        ]} />
        <p className="text-[13px] text-idpxyz-textMuted">{j.profit.note}</p>
      </Section>
      <Section title={j.profit.byCode}>
        <DataTable caption={j.profit.byCode} rows={p.by_charge_code ?? []} rowKey={(c) => c.charge_code}
          columns={[{ id: 'code', header: j.lineCols.code, accessorFn: (c) => c.charge_code }, money('revenue'), money('cost'), money('profit')]} />
      </Section>
      {(p.pool_shares ?? []).length > 0 && (
        <Section title={j.profit.shares}>
          <DataTable<PoolShare> caption={j.profit.shares} rows={p.pool_shares} rowKey={(s) => `${s.pool_id}-${s.line_no}-${s.pending}`}
            columns={[
              { id: 'pool', header: j.profit.poolCol, accessorFn: (s) => `${s.pool_id} · ${s.line_no}` },
              { id: 'code', header: j.lineCols.code, accessorFn: (s) => s.charge_code },
              moneyColumn('local', j.local, (s) => s.local),
              { id: 'pending', header: j.profit.pendingCol, accessorFn: (s) => (s.pending ? j.profit.pendingYes : '') },
            ]} />
        </Section>
      )}
    </>
  );
}

function JobNotes({ job, actions }: { job: FreightJob; actions: ReactNode }) {
  const enums = useEnums();
  return (
    <Section title={j.tabs.notes} actions={actions}>
      <DataTable<components['schemas']['fin.NoteSummary']> caption={j.tabs.notes} rows={job.notes ?? []} rowKey={(n) => n.invoice_id ?? ''}
        columns={[
          { id: 'number', header: f.notes.cols.number, accessorFn: (n) => n.number ?? '', cell: (c) => <NoteLink id={c.row.original.invoice_id} number={c.row.original.number} /> },
          { id: 'kind', header: f.notes.cols.kind, accessorFn: (n) => enums.name('fin.note.kind', n.kind) },
          { id: 'debtor', header: f.notes.cols.debtor, accessorFn: (n) => n.debtor_party_id ?? '' },
          moneyColumn('total', f.notes.cols.total, (n) => n.total),
          { id: 'state', header: f.notes.cols.state, accessorFn: (n) => enums.name('fin.note.state', n.state) },
        ]} />
    </Section>
  );
}

function JobHistory({ job }: { job: FreightJob }) {
  const enums = useEnums();
  const h = j.history;
  return (
    <>
      <Section title={h.bases}>
        <DataTable caption={h.bases} rows={job.bases ?? []} rowKey={(b) => String(b.basis_no)}
          columns={[
            { id: 'no', header: h.no, accessorFn: (b) => b.basis_no ?? 0, sortFn: 'basic' },
            { id: 'purpose', header: h.purpose, accessorFn: (b) => j.basis[b.purpose as keyof typeof j.basis] ?? b.purpose ?? '' },
            { id: 'quote', header: h.quote, accessorFn: (b) => (b.quote_id ? h.quoteRevision(b.quote_id, b.quote_revision ?? 0) : '') },
            { id: 'order', header: h.order, accessorFn: (b) => b.order_id ?? '' },
            { id: 'plan', header: h.plan, accessorFn: (b) => (b.plan_version ? String(b.plan_version) : '') },
            { id: 'by', header: j.verCols.by, accessorFn: (b) => who(b.applied_by) },
            { id: 'at', header: j.verCols.at, accessorFn: (b) => b.applied_at ?? '', cell: (c) => <DateTime at={c.row.original.applied_at} /> },
          ]} />
      </Section>
      <Section title={j.recognition}>
        <DataTable caption={j.recognition} rows={job.recognitions ?? []} rowKey={(r) => String(r.no)}
          columns={[
            { id: 'no', header: h.no, accessorFn: (r) => r.no ?? 0, sortFn: 'basic' },
            { id: 'on', header: h.on, accessorFn: (r) => r.on ?? '' },
            { id: 'source', header: h.source, accessorFn: (r) => enums.name('fin.job.recognition', r.source) },
            { id: 'reason', header: zhCN.reason.label, accessorFn: (r) => r.reason ?? '' },
            { id: 'by', header: j.verCols.by, accessorFn: (r) => who(r.recorded_by) },
            { id: 'at', header: j.verCols.at, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
          ]} />
      </Section>
      <Section title={h.closures}>
        <DataTable caption={h.closures} rows={job.closures ?? []} rowKey={(r) => String(r.no)}
          columns={[
            { id: 'no', header: h.no, accessorFn: (r) => r.no ?? 0, sortFn: 'basic' },
            { id: 'kind', header: h.kind, accessorFn: (r) => enums.name('fin.job.closure', r.kind) },
            { id: 'reason', header: zhCN.reason.label, accessorFn: (r) => r.reason ?? '' },
            { id: 'by', header: j.verCols.by, accessorFn: (r) => who(r.recorded_by) },
            { id: 'at', header: j.verCols.at, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
          ]} />
      </Section>
    </>
  );
}
