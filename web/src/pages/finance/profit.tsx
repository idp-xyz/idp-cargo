import { useMemo, useState } from 'react';
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityFilter, FilterSelect, ListLayout, MinorMoney, useCurrencyDigits } from '../../components/Lists';
import { jobTone, refreshFinance } from './jobs';
import { NoRight } from './payables';
import { JobLink, ShipmentLink, csvAmount, enc, moneyColumn, type FinMoney } from './shared';

// 利润 (验收标准_阶段11_界面.md 二十二 18): a legal entity's jobs with what they earn, the losing ones on their own, and
// the reviews of a losing job's costs: asked for by one person, answered by another. FIN computes the profit; a review
// names the profit it was asked on, so that one asked on figures that moved is refused.

const f = zhCN.finance;
const r = zhCN.finance.profitDesk;

// routes written before the contract gives bodies: their answers as fin's adapter writes them (http.go)
export interface ProfitRow { job_id: string; shipment_id: string; customer_party_id: string; state: string; currency: string; revenue: FinMoney; cost: FinMoney; profit: FinMoney; profit_basis: string; profit_version: string }
export interface Review {
  request_id: string; job_id: string; shipment_id: string; legal_entity_id: string; state: string; requested_by: string; requested_at: string; reason: string; revenue: FinMoney; cost: FinMoney; profit: FinMoney;
  resolution: { resolved_by: string; resolved_at: string; outcome: string; note: string } | null;
}

/** A list the older routes answer: rows under their own name and next_after. */
function useAfter<T>(name: string, path: string, params: Record<string, string>, rows: 'rows' | 'requests', enabled = true) {
  const q = useInfiniteQuery({
    queryKey: [name, params], initialPageParam: '', enabled,
    queryFn: async ({ pageParam, signal }) => {
      const qs = new URLSearchParams({ limit: '100' });
      for (const [k, v] of Object.entries(params)) if (v) qs.set(k, v);
      if (pageParam) qs.set('after', pageParam);
      return (await getJSON<{ rows?: T[]; requests?: T[]; next_after?: string }>(`${path}?${qs}`, signal)).data;
    },
    getNextPageParam: (last) => last.next_after || undefined,
  });
  const all = useMemo(() => q.data?.pages.flatMap((p) => p[rows] ?? []) ?? [], [q.data, rows]);
  return { q, rows: all, more: q.hasNextPage ? { loading: q.isFetchingNextPage, load: () => void q.fetchNextPage() } : undefined };
}

export const profitCSVHeader = [f.jobs.cols.id, f.jobs.cols.shipment, f.jobs.cols.customer, f.jobs.cols.state, f.fields.currency, r.revenue, r.cost, r.profit];
export function profitCSVCells(x: ProfitRow, name: (field: string, value?: string | null) => string, digits: (c: string) => number | undefined): unknown[] {
  return [x.job_id, x.shipment_id, x.customer_party_id, name('fin.job.state', x.state), x.currency, csvAmount(x.revenue, digits), csvAmount(x.cost, digits), csvAmount(x.profit, digits)];
}

interface Search { entity?: string; loss?: string; reviews?: string }

export function ProfitPage() {
  const allowed = useCan();
  return allowed('fin:ReadProfit') ? <Desk /> : <NoRight title={r.title} />;
}

function Desk() {
  const search = useSearch({ strict: false }) as Search;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const digits = useCurrencyDigits();
  const current = useLegalEntity();
  // the profits are one legal entity's: the address's, else the title bar's
  const entity = search.entity && search.entity !== 'ALL' ? search.entity : current;
  const set = (patch: Partial<Search>) => void navigate({ to: '/profit', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const list = useAfter<ProfitRow>('fin-profits', `/v1/fin/legal-entities/${enc(entity)}/job-profits`, { loss_only: search.loss === '1' ? 'true' : '' }, 'rows', !!entity);
  const [asking, setAsking] = useState<ProfitRow | null>(null);
  const columns: Column<ProfitRow>[] = [
    { id: 'id', header: f.jobs.cols.id, accessorFn: (x) => x.job_id, cell: (c) => <JobLink id={c.row.original.job_id} /> },
    { id: 'shipment', header: f.jobs.cols.shipment, accessorFn: (x) => x.shipment_id, cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
    { id: 'customer', header: f.jobs.cols.customer, accessorFn: (x) => x.customer_party_id },
    { id: 'state', header: f.jobs.cols.state, accessorFn: (x) => enums.name('fin.job.state', x.state), cell: (c) => <Tag tone={jobTone(c.row.original.state)}>{enums.name('fin.job.state', c.row.original.state)}</Tag> },
    moneyColumn('revenue', r.revenue, (x) => x.revenue),
    moneyColumn('cost', r.cost, (x) => x.cost),
    // every row is in the legal entity's functional currency, so the profit may be sorted
    { id: 'profit', header: r.profit, accessorFn: (x) => x.profit?.minor ?? 0, sortFn: 'basic', cell: (c) => <span className={(c.row.original.profit?.minor ?? 0) < 0 ? 'text-red-800' : ''}><MinorMoney m={c.row.original.profit} /></span> },
    { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => (mayReview(c.row.original) && allowed('fin:RequestCostReview') ? <Button variant="outline" className="text-[13px]" onClick={() => setAsking(c.row.original)}>{r.ask}</Button> : null) },
  ];
  return (
    // the profits' own waiting and problem show in their section: the reviews and an open dialog stay (V2.191's recheck, N3)
    <ListLayout title={r.title} state={{ isPending: false, isError: false, error: null, refetch: () => undefined }}
      filters={
        <div className="flex flex-wrap items-end gap-2">
          <FilterSelect label={r.show} value={search.loss ?? ''} onChange={(v) => set({ loss: v })} any={r.all} options={[{ value: '1', label: r.lossOnly }]} />
          <EntityFilter param={entity || 'ALL'} onChange={(v) => set({ entity: v === 'ALL' ? '' : v })} />
        </div>
      }>
      {!entity ? <p role="status">{r.chooseEntity}</p> : (
        <Section title={r.jobs}>
          <p className="text-[13px] text-idpxyz-textMuted">{r.note}</p>
          {list.q.isPending ? <LoadingState title={zhCN.states.loading} /> : list.q.isError ? <ProblemView error={list.q.error} onRetry={() => void list.q.refetch()} /> : (
            <DataTable caption={r.jobs} columns={columns} rows={list.rows} rowKey={(x) => x.job_id} more={list.more} widthsKey="fin-profits"
              csv={{ name: `${r.title}.csv`, header: profitCSVHeader, cells: (x) => profitCSVCells(x, enums.name, digits) }} />
          )}
        </Section>
      )}
      <Reviews show={search.reviews ?? ''} onShow={(v) => set({ reviews: v })} />
      {asking && <AskDialog id={asking.job_id} job={list.rows.find((x) => x.job_id === asking.job_id)} onClose={() => setAsking(null)} onReload={() => list.q.refetch({ throwOnError: true }).then(() => undefined)} />}
    </ListLayout>
  );
}

/** A review is asked for on an open job that loses money (FIN's rule). */
export function mayReview(x: ProfitRow): boolean {
  return x.state === 'OPEN' && (x.profit?.minor ?? 0) < 0;
}

/** The job is the list's own row, so that the figures shown and the profit_version sent are the ones last read; one that
 * is no longer in it, or no longer loses, needs no review. */
function AskDialog({ id, job, onClose, onReload }: { id: string; job?: ProfitRow; onClose: () => void; onReload: () => Promise<void> }) {
  const qc = useQueryClient();
  const [reason, setReason] = useState('');
  const losing = !!job && mayReview(job);
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={f.titled(r.ask, id)} description={r.askNote} path="/v1/fin/cost-review-requests" subject={id} onReload={onReload}
      body={() => (!losing ? r.noLongerLoss : (reasonProblem(reason) ?? { job_id: id, profit_version: job.profit_version, reason: reason.trim() }))} onDone={() => { refreshFinance(qc); onClose(); }}>
      {losing ? <p>{r.profit} <MinorMoney m={job.profit} /></p> : <p role="status" className="text-amber-900">{r.noLongerLoss}</p>}
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

function Reviews({ show, onShow }: { show: string; onShow: (v: string) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const me = useActor();
  const list = useAfter<Review>('fin-reviews', '/v1/fin/cost-review-requests', { state: show === 'ALL' ? '' : show || 'OPEN' }, 'requests');
  const [answering, setAnswering] = useState<Review | null>(null);
  const columns: Column<Review>[] = [
    { id: 'job', header: f.jobs.cols.id, accessorFn: (x) => x.job_id, cell: (c) => <JobLink id={c.row.original.job_id} /> },
    { id: 'shipment', header: f.jobs.cols.shipment, accessorFn: (x) => x.shipment_id, cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
    { id: 'state', header: f.jobs.cols.state, accessorFn: (x) => enums.name('fin.review.state', x.state), cell: (c) => <Tag tone={c.row.original.state === 'OPEN' ? 'warning' : 'neutral'}>{enums.name('fin.review.state', c.row.original.state)}</Tag> },
    moneyColumn('profit', r.profitThen, (x) => x.profit),
    { id: 'reason', header: zhCN.reason.label, accessorFn: (x) => x.reason },
    { id: 'by', header: r.askedBy, accessorFn: (x) => who(x.requested_by) },
    { id: 'at', header: r.askedAt, accessorFn: (x) => x.requested_at, cell: (c) => <DateTime at={c.row.original.requested_at} /> },
    { id: 'outcome', header: r.outcome, accessorFn: (x) => (x.resolution ? enums.name('fin.review.outcome', x.resolution.outcome) : ''), cell: (c) => {
      const a = c.row.original.resolution;
      return a ? <span className="flex flex-col"><span>{enums.name('fin.review.outcome', a.outcome)}</span><span className="text-[13px] text-idpxyz-textMuted">{a.note} · {who(a.resolved_by)} · <DateTime at={a.resolved_at} /></span></span> : null;
    } },
    { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => {
      const x = c.row.original;
      if (x.state !== 'OPEN' || !allowed('fin:ResolveCostReview')) return null;
      return x.requested_by === me ? <span className="text-[13px] text-idpxyz-textMuted">{r.otherAnswers}</span> : <Button variant="outline" className="text-[13px]" onClick={() => setAnswering(x)}>{r.answer}</Button>;
    } },
  ];
  return (
    <Section title={r.reviews} actions={<FilterSelect label={r.reviewState} value={show} onChange={onShow} any={r.openReviews} options={[{ value: 'RESOLVED', label: enums.name('fin.review.state', 'RESOLVED') }, { value: 'ALL', label: r.allReviews }]} />}>
      {list.q.isPending ? <LoadingState title={zhCN.states.loading} /> : list.q.isError ? <ProblemView error={list.q.error} onRetry={() => void list.q.refetch()} />
        : <DataTable caption={r.reviews} columns={columns} rows={list.rows} rowKey={(x) => x.request_id} more={list.more} />}
      {answering && <AnswerDialog review={answering} onClose={() => setAnswering(null)} onReload={() => list.q.refetch({ throwOnError: true }).then(() => undefined)} />}
    </Section>
  );
}

function AnswerDialog({ review, onClose, onReload }: { review: Review; onClose: () => void; onReload: () => Promise<void> }) {
  const qc = useQueryClient();
  const enums = useEnums();
  const [outcome, setOutcome] = useState('');
  const [note, setNote] = useState('');
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={f.titled(r.answer, review.job_id)} description={r.answerNote} path={`/v1/fin/cost-review-requests/${enc(review.request_id)}/resolution`} onReload={onReload}
      body={() => (!outcome ? zhCN.command.required(r.outcome) : !note.trim() ? zhCN.command.required(r.noteField) : { outcome, note: note.trim() })} onDone={() => { refreshFinance(qc); onClose(); }}>
      <p>{r.askedFor(who(review.requested_by), review.reason)}</p>
      <SelectField label={r.outcome} value={outcome} onChange={setOutcome} empty="" options={enums.options('fin.review.outcome')} />
      <TextField label={r.noteField} value={note} onChange={setNote} required maxLength={500} />
    </CommandDialog>
  );
}
