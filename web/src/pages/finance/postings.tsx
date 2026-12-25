import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, MinorMoney, useCurrencyDigits, useEntityFilter, usePaged } from '../../components/Lists';
import { refreshFinance } from './jobs';
import { InvoiceLink, NoRight } from './payables';
import { Notice, periodsQuery, useSubjectName } from './periods';
import { PoolLink } from './pools';
import { JobLink, NoteLink, csvAmount, enc, moneyColumn, type FinMoney, type FinReceipt } from './shared';
import { Already, type Digits } from './settling';

// 记账指令 (验收标准_阶段11_界面.md 二十五 5, 6): what FIN wrote for the ERP to post, the ones a person has to see to first;
// one with its two sides, where it came from and what the ERP said, and a rejected one issued again.

const p = zhCN.monthEnd.postings;
type Row = components['schemas']['fin.PostingInstructionSummary'];
type Instruction = components['schemas']['fin.PostingInstruction'];
type Line = components['schemas']['fin.PostingLine'];
type Period = components['schemas']['fin.AccountingPeriod'];
type Name = (field: string, value?: string | null) => string;

export interface PostingsSearch { entity?: string; show?: string; kind?: string; status?: string; period?: string; source?: string; from?: string; to?: string }

/** The list's filters as the API takes them: what waits for a person unless something else is asked for. */
export function postingsParams(x: PostingsSearch, entity: string): Record<string, string> {
  const show = x.show || 'ANY';
  return { legal_entity_id: entity, attention: show === 'ALL' ? '' : show, kind: x.kind ?? '', status: x.status ?? '', period: (x.period ?? '').trim(), source: (x.source ?? '').trim(), from: x.from ?? '', to: x.to ?? '' };
}

export interface PostingSource { kind: string; id: string; base: string; again: number }

/** Where an instruction came from, by its reference ("ap:CI-1:matched", "job:FJ-1:R1", ":re1" for each time it was issued
 * again); nothing when it reads otherwise. */
export function sourceOf(ref = ''): PostingSource | undefined {
  const base = ref.replace(/(?::re\d+)+$/, '');
  const at = /^(note|ap|job|pool):(.+):(?:issued|matched|cancelled|[RC]\d+)$/s.exec(base);
  return at ? { kind: at[1]!, id: at[2]!, base, again: (ref.slice(base.length).match(/:re/g) ?? []).length } : undefined;
}

function Source({ refText }: { refText?: string }) {
  const s = sourceOf(refText);
  if (!s) return <>{refText}</>;
  const link = { note: <NoteLink id={s.id} />, ap: <InvoiceLink id={s.id} />, job: <JobLink id={s.id} />, pool: <PoolLink id={s.id} /> }[s.kind];
  return <span title={refText}>{p.sources[s.kind]} {link}{s.again > 0 && <> · {p.again(s.again)}</>}</span>;
}

const statusTone = (status?: string) => (status === 'REJECTED' ? 'danger' : status === 'ACKNOWLEDGED' ? 'info' : 'neutral');

export const postingsCSVHeader = [p.cols.id, p.cols.date, zhCN.lists.legalEntity, p.cols.kind, p.cols.source, zhCN.finance.fields.currency, p.cols.total, p.cols.status, p.cols.period, p.cols.attention, p.cols.reason, p.cols.reference, p.cols.created];
export function postingsCSVCells(x: Row, name: Name, digits: Digits): unknown[] {
  return [x.instruction_id, x.business_date, x.legal_entity_id, name('fin.posting.kind', x.kind), x.source_ref, x.total?.currency, csvAmount(x.total, digits), name('fin.posting.status', x.status), x.period,
    x.attention ? name('fin.posting.attention', x.attention) : '', x.reason, x.erp_reference, x.created_at];
}

function PostingLink({ id }: { id?: string }) {
  return id ? <Link to="/posting-instructions/$id" params={{ id }} title={id} className="inline-block max-w-[11rem] truncate align-bottom text-idpxyz-accent underline">{id}</Link> : null;
}

export function PostingsPage() {
  const allowed = useCan();
  return allowed('fin:ReadProfit') ? <PostingList /> : <NoRight title={p.title} />;
}

function PostingList() {
  const search = useSearch({ strict: false }) as PostingsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const entity = useEntityFilter(search.entity);
  const [typed, setTyped] = useState({ source: search.source ?? '', period: search.period ?? '', from: search.from ?? '', to: search.to ?? '' });
  const type = (patch: Partial<typeof typed>) => setTyped((x) => ({ ...x, ...patch }));
  const list = usePaged<Row>('fin-postings', '/v1/fin/posting-instruction-summaries', postingsParams(search, entity.value));
  const set = (patch: Partial<PostingsSearch>) => void navigate({ to: '/posting-instructions', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<Row>[] = [
    { id: 'id', header: p.cols.id, accessorFn: (x) => x.instruction_id ?? '', cell: (c) => <PostingLink id={c.row.original.instruction_id} /> },
    { id: 'attention', header: p.cols.attention, accessorFn: (x) => (x.attention ? enums.name('fin.posting.attention', x.attention) : ''), cell: (c) => (c.row.original.attention ? <Tag tone={c.row.original.attention === 'TO_REISSUE' ? 'danger' : 'warning'}>{enums.name('fin.posting.attention', c.row.original.attention)}</Tag> : null) },
    { id: 'date', header: p.cols.date, accessorFn: (x) => x.business_date ?? '', cell: (c) => <span className="whitespace-nowrap">{c.row.original.business_date}</span> },
    { id: 'kind', header: p.cols.kind, accessorFn: (x) => enums.name('fin.posting.kind', x.kind) },
    { id: 'source', header: p.cols.source, accessorFn: (x) => x.source_ref ?? '', cell: (c) => <Source refText={c.row.original.source_ref} /> },
    moneyColumn('total', p.cols.total, (x) => x.total),
    { id: 'status', header: p.cols.status, accessorFn: (x) => enums.name('fin.posting.status', x.status), cell: (c) => <Tag tone={statusTone(c.row.original.status)}>{enums.name('fin.posting.status', c.row.original.status)}</Tag> },
    { id: 'period', header: p.cols.period, accessorFn: (x) => x.period ?? '', cell: (c) => <span className="whitespace-nowrap">{c.row.original.period}</span> },
    { id: 'reason', header: p.cols.reason, accessorFn: (x) => x.reason ?? '' },
    { id: 'created', header: p.cols.created, accessorFn: (x) => x.created_at ?? '', cell: (c) => <DateTime at={c.row.original.created_at} /> },
  ];
  return (
    <ListLayout title={p.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterSelect label={p.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={p.attention} options={[...enums.options('fin.posting.attention'), { value: 'ALL', label: p.all }]} />
          <FilterSelect label={p.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('fin.posting.kind')} />
          <FilterSelect label={p.cols.status} value={search.status ?? ''} onChange={(v) => set({ status: v })} options={enums.options('fin.posting.status')} />
          <FilterText label={zhCN.withNote(p.source, p.sourceHint)} width="w-56" value={typed.source} onChange={(v) => type({ source: v })} />
          <FilterText label={p.period} value={typed.period} onChange={(v) => type({ period: v })} />
          <FilterText label={p.from} type="date" value={typed.from} onChange={(v) => type({ from: v })} />
          <FilterText label={p.to} type="date" value={typed.to} onChange={(v) => type({ to: v })} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </FilterForm>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{p.note}</p>
      {list.rows.length === 0 && !search.show && <p role="status" className="mb-2">{p.nothing}</p>}
      <DataTable caption={p.title} columns={columns} rows={list.rows} rowKey={(x) => x.instruction_id ?? ''} more={list.more} widthsKey="fin-postings"
        csv={{ name: `${p.title}.csv`, header: postingsCSVHeader, cells: (x) => postingsCSVCells(x, enums.name, digits) }} />
    </ListLayout>
  );
}

// --- one instruction ---

const FOUR_HOURS = 4 * 3_600_000; // finapi.PostingUnansweredAfter

/** What an instruction waits for a person to do, as the list tells it. */
export function attentionOf(x: Instruction, periods: readonly Period[] | undefined, now = serverNow()): string {
  if (x.status === 'REJECTED') return x.reissued ? '' : 'TO_REISSUE';
  if (x.status === 'SENT') return Date.parse(now) - Date.parse(x.status_at ?? '') > FOUR_HOURS ? 'UNANSWERED' : '';
  if (x.status !== 'PENDING' || !periods) return '';
  return periods.some((q) => q.state === 'OPEN' && (q.period ?? '') >= (x.business_date ?? '').slice(0, 7)) ? '' : 'WAITING_FOR_PERIOD';
}

/** What a side comes to, in the functional currency: the instruction's own lines. */
const sideTotal = (x: Instruction, side: string): FinMoney => ({ currency: x.functional_currency, minor: (x.lines ?? []).filter((l) => l.side === side).reduce((n, l) => n + (l.functional?.minor ?? 0), 0) });

export function PostingPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const allowed = useCan();
  return allowed('fin:ReadProfit') ? <Posting id={id} /> : <NoRight title={p.title} />;
}

function Posting({ id }: { id: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const subject = useSubjectName();
  const q = useQuery({ queryKey: ['fin-posting', id], queryFn: ({ signal }) => getJSON<Instruction>(`/v1/fin/posting-instructions/${enc(id)}`, signal) });
  const x = q.data?.data;
  const periods = useQuery({ ...periodsQuery(x?.legal_entity_id ?? ''), enabled: x?.status === 'PENDING' });
  const [open, setOpen] = useState(false);
  const [made, setMade] = useState<string | null>(null);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!x) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const entity = x.legal_entity_id ?? '';
  const why = attentionOf(x, periods.data);
  const source = sourceOf(x.source_ref);
  const more: Record<string, ReactNode> = {
    WAITING_FOR_PERIOD: <Link to="/periods" search={{ entity } as Record<string, unknown>} className="underline">{p.toPeriods}</Link>,
    TO_REISSUE: <Link to="/periods" search={{ entity, tab: 'keys' } as Record<string, unknown>} className="underline">{p.toKeys}</Link>,
  };
  const content = () => (
    <>
      <Notice>{made !== null && <>{p.reissuedDone} <PostingLink id={made} /></>}</Notice>
      {why && <p role="status" className="mb-4 rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">{p.why[why]} {more[why]}</p>}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [zhCN.lists.legalEntity, entity],
          [p.cols.kind, enums.name('fin.posting.kind', x.kind)],
          [p.cols.source, <Source key="s" refText={x.source_ref} />],
          [p.cols.date, x.business_date],
          [p.cols.period, x.period || <span key="p" className="text-idpxyz-textMuted">{p.notSent}</span>],
          [p.cols.status, <span key="t">{enums.name('fin.posting.status', x.status)} · <DateTime at={x.status_at} /></span>],
          ...(x.reason ? [[p.cols.reason, x.reason] as [string, ReactNode]] : []),
          ...(x.erp_reference ? [[p.cols.reference, x.erp_reference] as [string, ReactNode]] : []),
          ...(x.reissued ? [[p.reissue, <Link key="r" to="/posting-instructions" search={{ entity, show: 'ALL', source: source?.base ?? x.source_ref } as Record<string, unknown>} className="text-idpxyz-accent underline">{zhCN.withNote(p.reissued, p.seeAgain)}</Link>] as [string, ReactNode]] : []),
          [p.cols.created, <DateTime key="c" at={x.created_at} />],
        ]} />
      </Section>
      <Section title={p.lines}>
        <DataTable<Line> caption={p.lines} rows={x.lines ?? []} rowKey={(l) => `${l.side}-${l.subject}`}
          columns={[
            { id: 'side', header: p.lineCols.side, accessorFn: (l) => enums.name('fin.posting.side', l.side) },
            { id: 'subject', header: p.lineCols.subject, accessorFn: (l) => subject(l.subject) },
            { id: 'key', header: p.lineCols.key, accessorFn: (l) => l.posting_key ?? '' },
            // two currencies in one subject leave only the functional amount
            { id: 'amount', header: p.lineCols.amount, enableSorting: false, accessorFn: () => '', cell: (c) => (c.row.original.amount?.currency ? <MinorMoney m={c.row.original.amount} /> : <Unset />) },
            moneyColumn('functional', p.lineCols.functional, (l) => l.functional),
            { id: 'reference', header: p.lineCols.reference, accessorFn: (l) => l.reference ?? '' },
          ]} />
        <Facts rows={[[p.debit, <MinorMoney key="d" m={sideTotal(x, 'DEBIT')} />], [p.credit, <MinorMoney key="c" m={sideTotal(x, 'CREDIT')} />]]} />
      </Section>
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/posting-instructions', label: p.title }} title={x.instruction_id ?? id} subtitle={zhCN.withNote(enums.name('fin.posting.kind', x.kind), entity)}
        status={<Tag tone={statusTone(x.status)}>{enums.name('fin.posting.status', x.status)}</Tag>}
        actions={why === 'TO_REISSUE' && allowed('fin:ReissuePostingInstruction') && <Button variant="outline" className="text-[14px]" onClick={() => { setMade(null); setOpen(true); }}>{p.reissue}</Button>}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {open && (
        <CommandDialog open onOpenChange={(v) => { if (!v) setOpen(false); }} title={p.reissue} description={p.reissueNote} path={`/v1/fin/posting-instructions/${enc(id)}/reissue`} submitLabel={p.reissue}
          body={() => (x.reissued ? p.alreadyReissued : {})} onRefused={() => refreshFinance(qc)} onDone={(a: Answer<unknown>) => { setMade((a.data as FinReceipt).notice ?? ''); setOpen(false); refreshFinance(qc); }}>
          <Already text={x.reissued ? p.alreadyReissued : undefined} />
          {x.reason && <p>{p.cols.reason}{zhCN.colon}{x.reason}</p>}
        </CommandDialog>
      )}
    </>
  );
}
