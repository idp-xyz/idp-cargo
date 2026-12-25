import { useState, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { today } from '../../components/Lists';
import { EntityPage } from './entity-page';
import { JobCommands, useChargeCodes } from './job-commands';
import { jobQuery, refreshFinance } from './jobs';
import { NoRight } from './payables';
import { JobLink, ShipmentLink, enc, policyQuery, reread } from './shared';
import { Already } from './settling';

// 期间与记账 (验收标准_阶段11_界面.md 二十五 2 to 5): a legal entity's months, opened one after the other and closed in order,
// with what stands before the next close; its jobs that may be closed; the ERP's keys its instructions are written with,
// the missing ones first. FIN decides what may be opened and closed; the pages say what it will ask for.

const m = zhCN.monthEnd;
type Period = components['schemas']['fin.AccountingPeriod'];
type Subject = components['schemas']['fin.PostingSubject'];
type Postings = components['schemas']['fin.PostingInstructionList'];
type Closable = components['schemas']['fin.ClosableJobs'];

const of = (entity: string, rest: string) => `/v1/fin/legal-entities/${enc(entity)}/${rest}`;

export const periodsQuery = (entity: string) => ({
  queryKey: ['fin-periods', entity],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Period[] }>(of(entity, 'accounting-periods'), signal)).data.items ?? [],
  enabled: !!entity,
});

const subjectsQuery = (entity: string) => ({
  queryKey: ['fin-subjects', entity],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Subject[] }>(of(entity, 'posting-subjects'), signal)).data.items ?? [],
  enabled: !!entity,
});

/** How many instructions there are of a kind asked for: one page is counted, and whether there are more. */
const countQuery = (entity: string, params: Record<string, string>) => ({
  queryKey: ['fin-postings', 'count', entity, params],
  queryFn: async ({ signal }: { signal: AbortSignal }) => {
    const page = (await getJSON<Postings>(`/v1/fin/posting-instruction-summaries?${new URLSearchParams({ legal_entity_id: entity, limit: '200', ...params })}`, signal)).data;
    return { n: (page.items ?? []).length, more: !!page.next };
  },
});

// --- the months ---

/** The month after one (YYYY-MM). */
export function monthAfter(period: string): string {
  const [y = 0, mo = 1] = period.split('-').map(Number);
  return new Date(Date.UTC(y, mo, 1)).toISOString().slice(0, 7);
}

/** The last day of a month. */
export function monthEndDay(period: string): string {
  const [y = 0, mo = 1] = period.split('-').map(Number);
  return new Date(Date.UTC(y, mo, 0)).toISOString().slice(0, 10);
}

/** What may be done with the months: open the one after the latest (any not ahead when there is none), and close the
 * earliest open one. */
export function periodSteps(periods: readonly Period[]): { open: string; close: string } {
  const months = [...periods].sort((a, b) => (a.period ?? '').localeCompare(b.period ?? ''));
  const last = months.at(-1)?.period;
  return { open: last ? monthAfter(last) : '', close: months.find((x) => x.state === 'OPEN')?.period ?? '' };
}

/** The first month typed: a month, not after this one. */
export function firstPeriodProblem(typed: string, now = today()): string | null {
  return /^\d{4}-(0[1-9]|1[0-2])$/.test(typed) && typed <= now.slice(0, 7) ? null : m.periods.firstWrong;
}

/** The own accounts, and what a line of a job uses, need a key; a code nobody uses does not. */
export const keyMissing = (s: Subject): boolean => !s.version && ((s.lines ?? 0) > 0 || !!s.subject?.startsWith('@'));

export function PeriodsPage() {
  const allowed = useCan();
  if (!allowed('fin:ReadProfit')) return <NoRight title={m.periods.title} />;
  return (
    <EntityPage title={m.periods.title} to="/periods" tabs={[
      { id: 'months', label: m.periods.tabs.months, content: (e) => <Months entity={e} /> },
      { id: 'jobs', label: m.periods.tabs.jobs, content: (e) => <ClosableJobsTab entity={e} /> },
      { id: 'keys', label: m.periods.tabs.keys, content: (e) => <Keys entity={e} /> },
    ]} />
  );
}

/** Said instead of what needs a finance policy, which is the first step for a legal entity. */
function NoPolicy({ entity }: { entity: string }) {
  return <p role="status" className="mb-4 rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">{m.noPolicy} <Link to="/fin-settings" search={{ entity } as Record<string, unknown>} className="underline">{m.toPolicy}</Link></p>;
}

export function Notice({ children }: { children?: ReactNode }) {
  return children ? <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{children}</p> : null;
}

const whoWhen = (by?: string, at?: string | null) => (isSet(at) ? <span>{by} · <DateTime at={at} /></span> : null);

function Months({ entity }: { entity: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(periodsQuery(entity));
  const policy = useQuery(policyQuery(entity));
  const [dialog, setDialog] = useState<null | { open: string } | { close: string }>(null);
  const [notice, setNotice] = useState('');
  const failed = [q, policy].find((x) => x.data === undefined && x.isError);
  if (failed) return <ProblemView error={failed.error} onRetry={() => void failed.refetch()} />;
  if (q.data === undefined || policy.data === undefined) return <LoadingState title={zhCN.states.loading} />;
  const periods = q.data;
  const next = periodSteps(periods);
  const show = (d: { open: string } | { close: string }) => { setNotice(''); setDialog(d); };
  const done = (what: string) => () => { setNotice(what); setDialog(null); refreshFinance(qc); };
  const columns: Column<Period>[] = [
    { id: 'period', header: m.periods.cols.period, accessorFn: (x) => x.period ?? '' },
    { id: 'state', header: m.periods.cols.state, accessorFn: (x) => enums.name('fin.period.state', x.state), cell: (c) => <Tag tone={c.row.original.state === 'OPEN' ? 'info' : 'neutral'}>{enums.name('fin.period.state', c.row.original.state)}</Tag> },
    { id: 'opened', header: m.periods.cols.opened, accessorFn: (x) => x.opened_at ?? '', cell: (c) => whoWhen(c.row.original.opened_by, c.row.original.opened_at) },
    { id: 'closed', header: m.periods.cols.closed, accessorFn: (x) => (isSet(x.closed_at) ? x.closed_at : ''), cell: (c) => whoWhen(c.row.original.closed_by, c.row.original.closed_at) },
  ];
  return (
    <>
      <Notice>{notice}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{m.periods.note} <Link to="/posting-instructions" search={{ entity, show: 'ALL' } as Record<string, unknown>} className="text-idpxyz-accent underline">{m.periods.toPostings}</Link></p>
      {policy.data === null && <NoPolicy entity={entity} />}
      {next.close && (
        <Section title={m.periods.todo(next.close)} actions={allowed('fin:CloseAccountingPeriod') && <Button variant="outline" className="text-[14px]" onClick={() => show({ close: next.close })}>{m.periods.close(next.close)}</Button>}>
          <BeforeClosing entity={entity} period={next.close} periods={periods} />
        </Section>
      )}
      <Section title={m.periods.tabs.months} actions={policy.data !== null && allowed('fin:OpenAccountingPeriod') && <Button variant="outline" className="text-[14px]" onClick={() => show({ open: next.open })}>{next.open ? m.periods.openNext(next.open) : m.periods.open}</Button>}>
        {periods.length === 0 ? <p>{m.periods.none}</p> : <DataTable caption={m.periods.tabs.months} columns={columns} rows={[...periods].reverse()} rowKey={(x) => x.period ?? ''} />}
      </Section>
      {dialog && 'open' in dialog && <OpenDialog entity={entity} next={dialog.open} periods={periods} onClose={() => setDialog(null)} onDone={done(m.periods.done.open)} />}
      {dialog && 'close' in dialog && <CloseDialog entity={entity} period={dialog.close} periods={periods} onClose={() => setDialog(null)} onDone={done(m.periods.done.close)} />}
    </>
  );
}

const JOBS_READ = 100;
const waitingParams = (period: string) => ({ status: 'SENT', period });

/** What stands before a month's close: what stops it, and what a person should know before. */
function BeforeClosing({ entity, period, periods }: { entity: string; period: string; periods: readonly Period[] }) {
  const until = monthEndDay(period);
  const waiting = useQuery(countQuery(entity, waitingParams(period)));
  const rejected = useQuery(countQuery(entity, { attention: 'TO_REISSUE', to: until }));
  const pending = useQuery(countQuery(entity, { status: 'PENDING', to: until }));
  const subjects = useQuery(subjectsQuery(entity));
  // FIN reads this many open jobs and answers those that may be closed: none among them is not none at all
  const jobs = useQuery({ queryKey: ['fin-closable', entity, 'any'], queryFn: async ({ signal }) => { const a = (await getJSON<Closable>(`${of(entity, 'closable-jobs')}?limit=${JOBS_READ}`, signal)).data; return (a.jobs ?? []).length ? 'some' : a.next ? 'unread' : 'none'; } });
  const all = [waiting, rejected, pending, subjects, jobs];
  const failed = all.find((x) => x.data === undefined && x.isError);
  if (failed) return <ProblemView error={failed.error} onRetry={() => void failed.refetch()} />;
  if (!waiting.data || !rejected.data || !pending.data || !subjects.data || jobs.data === undefined) return <p role="status">{zhCN.states.loading}</p>;
  const openLater = periods.some((x) => x.state === 'OPEN' && (x.period ?? '') > period);
  const missing = subjects.data.filter(keyMissing).length;
  const count = (c: { n: number; more: boolean }) => m.periods.count(c.n, c.more);
  const to = (search: Record<string, string>) => ({ to: '/posting-instructions', search: { entity, ...search } });
  const ended = period < today().slice(0, 7);
  const rows: { stops: boolean; text: string; to: string; search: Record<string, string> }[] = [
    ...(waiting.data.n ? [{ stops: true, text: m.periods.waiting(count(waiting.data)), ...to({ show: 'ALL', status: 'SENT', period }) }] : []),
    ...(rejected.data.n ? [{ stops: false, text: m.periods.reissue(count(rejected.data)), ...to({ show: 'TO_REISSUE', to: until }) }] : []),
    ...(pending.data.n ? [{ stops: false, text: (openLater ? m.periods.later : m.periods.laterNone)(count(pending.data)), ...to({ show: 'ALL', status: 'PENDING', to: until }) }] : []),
    ...(missing ? [{ stops: false, text: m.periods.keys(missing), to: '/periods', search: { entity, tab: 'keys' } }] : []),
    ...(jobs.data !== 'none' ? [{ stops: false, text: jobs.data === 'some' ? m.periods.jobs : m.periods.jobsUnread(JOBS_READ), to: '/periods', search: { entity, tab: 'jobs' } }] : []),
  ];
  if (rows.length === 0 && ended) return <p>{m.periods.clear}</p>;
  return (
    <ul className="flex flex-col gap-2">
      {!ended && <li className="flex flex-wrap items-center gap-2"><Tag tone="warning">{m.periods.minds}</Tag>{m.periods.notEnded(period, monthAfter(period))}</li>}
      {rows.map((r) => (
        <li key={r.text} className="flex flex-wrap items-center gap-2">
          <Tag tone={r.stops ? 'danger' : 'warning'}>{r.stops ? m.periods.blocks : m.periods.minds}</Tag>
          <Link to={r.to} search={r.search as Record<string, unknown>} className="text-idpxyz-accent underline">{r.text}</Link>
        </li>
      ))}
    </ul>
  );
}

function OpenDialog({ entity, next, periods, onClose, onDone }: { entity: string; next: string; periods: readonly Period[]; onClose: () => void; onDone: () => void }) {
  const qc = useQueryClient();
  const [typed, setTyped] = useState(() => today().slice(0, 7));
  const period = next || typed.trim();
  const already = periods.some((x) => x.period === period) ? m.periods.alreadyOpen(period) : undefined;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={next ? m.periods.openNext(next) : m.periods.open} description={m.periods.openNote} path={of(entity, 'accounting-periods')} subject={next}
      submitLabel={m.periods.open} body={() => already ?? (next ? null : firstPeriodProblem(period)) ?? { period }} onDone={onDone} onRefused={() => refreshFinance(qc)}>
      <Already text={already} />
      {next ? <p>{m.periods.openNext(next)}</p> : <TextField label={m.periods.first} hint={m.periods.firstHint} value={typed} onChange={setTyped} required maxLength={7} />}
    </CommandDialog>
  );
}

function CloseDialog({ entity, period, periods, onClose, onDone }: { entity: string; period: string; periods: readonly Period[]; onClose: () => void; onDone: () => void }) {
  const qc = useQueryClient();
  // the ERP answers by itself: what is waited for is asked again while the dialog is open
  const waiting = useQuery({ ...countQuery(entity, waitingParams(period)), refetchInterval: 15_000 });
  const now = periods.find((x) => x.period === period);
  const already = now && now.state !== 'OPEN' ? m.periods.alreadyClosed(period, now.closed_by ?? '') : undefined;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={m.periods.close(period)} description={m.periods.closeNote(period)} path={of(entity, `accounting-periods/${enc(period)}/close`)}
      submitLabel={m.periods.close(period)} body={() => already ?? (waiting.data?.n ? m.periods.waiting(m.periods.count(waiting.data.n, waiting.data.more)) : {})} onDone={onDone} onRefused={() => refreshFinance(qc)}>
      <Already text={already} />
      {!already && <BeforeClosing entity={entity} period={period} periods={periods} />}
    </CommandDialog>
  );
}

// --- the jobs that may be closed ---

function ClosableJobsTab({ entity }: { entity: string }) {
  const allowed = useCan();
  const [closing, setClosing] = useState('');
  const [notice, setNotice] = useState('');
  const q = useInfiniteQuery({
    queryKey: ['fin-closable', entity], initialPageParam: '', getNextPageParam: (last: Closable) => last.next || undefined,
    queryFn: async ({ pageParam, signal }) => (await getJSON<Closable>(`${of(entity, 'closable-jobs')}?${new URLSearchParams({ limit: '50', ...(pageParam ? { after: pageParam } : {}) })}`, signal)).data,
  });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const rows = q.data.pages.flatMap((x) => x.jobs ?? []);
  return (
    <>
      <Notice>{notice}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{m.jobs.note} <Link to="/jobs" search={{ entity, state: 'OPEN' } as Record<string, unknown>} className="text-idpxyz-accent underline">{m.jobs.toOpen}</Link></p>
      {rows.length === 0 && <p role="status" className="mb-2">{q.hasNextPage ? m.jobs.noneSoFar : m.jobs.none}</p>}
      {(rows.length > 0 || q.hasNextPage) && (
        <DataTable caption={m.periods.tabs.jobs} rows={rows} rowKey={(x) => x.job_id ?? ''} more={q.hasNextPage ? { loading: q.isFetchingNextPage, load: () => void q.fetchNextPage() } : undefined}
          columns={[
            { id: 'job', header: m.jobs.cols.job, accessorFn: (x) => x.job_id ?? '', cell: (c) => <JobLink id={c.row.original.job_id} /> },
            { id: 'shipment', header: m.jobs.cols.shipment, accessorFn: (x) => x.shipment_id ?? '', cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
            { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => (allowed('fin:CloseFreightJob') ? <Button variant="outline" className="text-[13px]" aria-label={m.jobs.closeOf(c.row.original.job_id ?? '')} onClick={() => { setNotice(''); setClosing(c.row.original.job_id ?? ''); }}>{m.jobs.close}</Button> : null) },
          ]} />
      )}
      {closing && <CloseListedJob key={closing} id={closing} onClose={() => setClosing('')} onDone={() => { setNotice(m.jobs.closed(closing)); setClosing(''); }} />}
    </>
  );
}

/** The job's own dialog, once the job is read: the list keeps no revision to rest on. */
function CloseListedJob({ id, onClose, onDone }: { id: string; onClose: () => void; onDone: () => void }) {
  const qc = useQueryClient();
  const q = useQuery(jobQuery(id));
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  return <JobCommands job={q.data.data} revision={q.data.etag} dialog="close" close={onClose} reload={() => reread(q.refetch)} done={() => { onDone(); refreshFinance(qc); }} />;
}

// --- the ERP's keys ---

/** What a posting subject is, in words: one of the legal entity's accounts, or a charge code's revenue or cost. */
export function useSubjectName(): (subject?: string) => string {
  const enums = useEnums();
  const codes = useChargeCodes();
  return (subject = '') => {
    const [, side, code = ''] = /^(REVENUE|COST):(.+)$/.exec(subject) ?? [];
    if (!side) return enums.name('fin.posting.subject', subject);
    const name = codes.find((x) => x.value === code)?.label ?? code;
    return side === 'REVENUE' ? m.keys.revenue(name) : m.keys.cost(name);
  };
}

function Keys({ entity }: { entity: string }) {
  const allowed = useCan();
  const qc = useQueryClient();
  const name = useSubjectName();
  const q = useQuery(subjectsQuery(entity));
  const policy = useQuery(policyQuery(entity));
  const [dialog, setDialog] = useState<string | null>(null); // the subject; '' one to choose
  const [notice, setNotice] = useState(false);
  const failed = [q, policy].find((x) => x.data === undefined && x.isError);
  if (failed) return <ProblemView error={failed.error} onRetry={() => void failed.refetch()} />;
  if (!q.data || policy.data === undefined) return <LoadingState title={zhCN.states.loading} />;
  const may = policy.data !== null && allowed('fin:SetPostingKey');
  const show = (subject: string) => { setNotice(false); setDialog(subject); };
  return (
    <>
      <Notice>{notice && m.keys.done}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{m.keys.note}</p>
      {policy.data === null && <NoPolicy entity={entity} />}
      {may && <Button variant="outline" className="mb-2 text-[14px]" onClick={() => show('')}>{m.keys.other}</Button>}
      <DataTable<Subject> caption={m.periods.tabs.keys} rows={q.data} rowKey={(x) => x.subject ?? ''} widthsKey="fin-posting-keys"
        csv={{ name: `${m.periods.tabs.keys}.csv`, header: [m.keys.cols.subject, m.keys.cols.lines, m.keys.cols.key, m.keys.cols.version, m.keys.cols.set], cells: (x) => [name(x.subject), x.lines, x.posting_key, x.version || '', x.set_by] }}
        columns={[
          { id: 'subject', header: m.keys.cols.subject, accessorFn: (x) => name(x.subject) },
          { id: 'lines', header: m.keys.cols.lines, accessorFn: (x) => x.lines ?? 0, sortFn: 'basic' },
          { id: 'key', header: m.keys.cols.key, accessorFn: (x) => x.posting_key ?? '', cell: (c) => (c.row.original.version ? c.row.original.posting_key : <Tag tone={keyMissing(c.row.original) ? 'danger' : 'neutral'}>{m.keys.missing}</Tag>) },
          { id: 'version', header: m.keys.cols.version, accessorFn: (x) => x.version ?? 0, sortFn: 'basic', cell: (c) => c.row.original.version || null },
          { id: 'set', header: m.keys.cols.set, accessorFn: (x) => (isSet(x.set_at) ? x.set_at : ''), cell: (c) => whoWhen(c.row.original.set_by, c.row.original.set_at) },
          { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => (may ? <Button variant="outline" className="text-[13px]" aria-label={m.keys.setOf(name(c.row.original.subject))} onClick={() => show(c.row.original.subject ?? '')}>{c.row.original.version ? m.keys.change : m.keys.set}</Button> : null) },
        ]} />
      {dialog !== null && <KeyDialog key={dialog} entity={entity} subject={dialog} subjects={q.data} name={name} onClose={() => setDialog(null)} onDone={() => { setNotice(true); setDialog(null); refreshFinance(qc); }} />}
    </>
  );
}

function KeyDialog({ entity, subject, subjects, name, onClose, onDone }: { entity: string; subject: string; subjects: readonly Subject[]; name: (s?: string) => string; onClose: () => void; onDone: () => void }) {
  const enums = useEnums();
  const codes = useChargeCodes();
  const [code, setCode] = useState('');
  const [side, setSide] = useState('SELL');
  const [key, setKey] = useState('');
  const of_ = subject || (code ? `${side === 'SELL' ? 'REVENUE' : 'COST'}:${code}` : '');
  const now = subjects.find((x) => x.subject === of_);
  const typed = key.trim();
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={subject ? m.keys.setOf(name(subject)) : m.keys.other} description={m.keys.setNote} path={of(entity, 'posting-keys')} subject={subject}
      body={() => (!of_ ? zhCN.command.required(m.keys.code) : !/^[A-Za-z0-9._-]{1,64}$/.test(typed) ? m.keys.keyWrong : now?.version && now.posting_key === typed ? m.keys.same : { subject: of_, posting_key: typed })} onDone={onDone}>
      {!subject && <SelectField label={m.keys.code} value={code} onChange={setCode} empty="" options={codes} />}
      {!subject && <SelectField label={m.keys.side} value={side} onChange={setSide} options={enums.options('fin.line.side')} />}
      {now?.version ? <p>{m.keys.nowIs(now.posting_key ?? '', now.version, now.set_by ?? '')}</p> : null}
      <TextField label={m.keys.cols.key} hint={m.keys.keyHint} value={key} onChange={setKey} required maxLength={64} />
    </CommandDialog>
  );
}
