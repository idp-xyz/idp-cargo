import { useEffect, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { serverNow } from '../../api/clock';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { EvidenceField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, ListLayout, usePaged } from '../../components/Lists';
import { Window } from '../commercial/shipments';
import type { ToDo } from '../../api/queries';
import { chosen, nobodyTyped, who, type Typed } from '../../api/people';
import { FilterPerson, PersonInput } from '../../components/PersonInput';
import { GoTo } from '../todos/ToDosPage';
import { SplitDialog, maySplit } from '../operations/split';
import { whyText } from '../todos/model';

// 异常台 (验收标准_阶段11_界面.md 十九 3–8; F14): the tenant's exception cases, the latest opened first, and the page of one:
// what it is of, why, where it is handled, who holds it, its limit and its history; taken (from another holder with a
// reason), assigned, noted, cancelled when raised in error. The shipments whose departure left the window their customer
// agreed, with the customer's answer recorded; the pieces offloaded and not departed since.

const x = zhCN.exceptions;
const enc = encodeURIComponent;
type Row = components['schemas']['evt.ExceptionCaseSummary'];
type Case = components['schemas']['evt.ExceptionCase'];
type DateChange = components['schemas']['ful.DateChangeAwaitingCustomer'];
type Offloaded = components['schemas']['ful.PiecesAwaitingFlight'];

/** A dialog's key, so that each opens fresh. */
const dialogKey = (d: unknown): string => (d === null ? '' : typeof d === 'string' ? d : JSON.stringify(d));

export function severityTone(severity?: string): 'neutral' | 'info' | 'warning' | 'danger' {
  return severity === 'HIGH' ? 'danger' : severity === 'MEDIUM' ? 'warning' : 'neutral';
}

/** A list sorts its severities by weight (the worst first), and the cases without a limit after the ones with one, as the
 * to-dos do (十九之三 L7). */
export const severityRank = (severity?: string): number => ({ HIGH: 0, MEDIUM: 1, LOW: 2 })[severity ?? ''] ?? 9;
export const dueRank = (due?: string | null): string => due || '9999';

export interface ExceptionsSearch {
  kind?: string;
  status?: string; // one status, or ALL: closed cases too; none: the open ones
  severity?: string;
  role?: string;
  mine?: string;
  assignee?: string; // another person's cases; not with mine
  overdue?: string;
  consolidation?: string;
  shipment?: string;
}

/** The list's parameters: the open cases unless a status, or all of them, is chosen. */
export function exceptionsParams(s: ExceptionsSearch): Record<string, string> {
  return { kind: s.kind ?? '', status: s.status === 'ALL' ? '' : (s.status ?? ''), open: s.status ? '' : 'true', severity: s.severity ?? '', role: s.role ?? '',
    mine: s.mine === '1' ? 'true' : '', assignee: s.mine === '1' ? '' : (s.assignee ?? '').trim(), overdue: s.overdue === '1' ? 'true' : '', consolidation_id: (s.consolidation ?? '').trim(), shipment_id: (s.shipment ?? '').trim() };
}

export const exceptionsCSVHeader = [x.cols.id, x.cols.kind, x.cols.severity, x.cols.status, x.cols.subject, x.cols.consolidation, x.cols.role, x.cols.assignee, x.cols.opened, x.cols.due, x.overdueTag, x.cols.why, zhCN.todos.original];
export function exceptionsCSVCells(r: Row): unknown[] {
  return [r.case_id, r.kind, r.severity, r.status, `${r.subject_kind} ${r.subject_id}`, r.consolidation_id, r.role, r.assignee, r.opened_at, r.due_at ?? '',
    r.overdue ? zhCN.todos.yes : zhCN.todos.no, caseWhy(r), r.why];
}

/** What a case says in Chinese: its kind's sentence, as its to-do says it (十一 16); EVT's own words are English. */
export function caseWhy(k: { kind?: string; consolidation_id?: string; subject_kind?: string; subject_id?: string }): string {
  return whyText({ kind: k.kind, consolidation_id: k.consolidation_id, shipment_id: k.subject_kind === 'SHIPMENT' ? k.subject_id : undefined } as ToDo);
}

/** Whether a case is open and past its limit now: marked so by a refresh, or its limit gone by since. */
export function pastDue(k: { status?: string; due_at?: string | null; due_passed?: boolean }, now: string): boolean {
  return isOpen(k) && (!!k.due_passed || (!!k.due_at && Date.parse(k.due_at) < Date.parse(now)));
}

const isOpen = (k: { status?: string }) => k.status === 'PENDING' || k.status === 'IN_PROGRESS';

/** The page of a case's subject: a shipment's or a consolidation's. */
export function subjectHref(kind?: string, id?: string): { to: string; params: { id: string } } | null {
  if (!id) return null;
  return kind === 'SHIPMENT' ? { to: '/shipments/$id', params: { id } } : { to: '/consolidations/$id', params: { id } };
}

const link = 'text-idpxyz-accent underline';

function Why({ kase }: { kase: { kind?: string; consolidation_id?: string; subject_kind?: string; subject_id?: string; why?: string } }) {
  return (
    <div className="flex flex-col gap-0.5">
      <span>{caseWhy(kase)}</span>
      {kase.why && (
        <details className="text-[13px] text-idpxyz-textMuted">
          <summary className="cursor-pointer select-none">{zhCN.todos.original}</summary>
          <span className="break-all">{kase.why}</span>
        </details>
      )}
    </div>
  );
}

function caseColumns(enums: ReturnType<typeof useEnums>): Column<Row>[] {
  return [
    { id: 'id', header: x.cols.id, accessorFn: (r) => r.case_id ?? '', cell: (c) => <Link to="/exception-cases/$id" params={{ id: c.row.original.case_id ?? '' }} className={link}>{c.row.original.case_id}</Link> },
    { id: 'kind', header: x.cols.kind, accessorFn: (r) => enums.name('evt.case.kind', r.kind) },
    { id: 'severity', header: x.cols.severity, accessorFn: (r) => severityRank(r.severity), sortFn: 'basic', cell: (c) => <Tag tone={severityTone(c.row.original.severity)}>{enums.name('evt.case.severity', c.row.original.severity)}</Tag> },
    { id: 'status', header: x.cols.status, accessorFn: (r) => enums.name('evt.case.status', r.status),
      cell: (c) => <span>{enums.name('evt.case.status', c.row.original.status)}{c.row.original.overdue ? <> <Tag tone="danger">{x.overdueTag}</Tag></> : null}</span> },
    { id: 'subject', header: x.cols.subject, accessorFn: (r) => r.subject_id ?? '', cell: (c) => {
      const h = subjectHref(c.row.original.subject_kind, c.row.original.subject_id);
      return h ? <Link to={h.to} params={h.params} className={link}>{`${enums.name('evt.subject', c.row.original.subject_kind)} ${c.row.original.subject_id}`}</Link> : <Unset />;
    } },
    { id: 'consolidation', header: x.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '' },
    { id: 'role', header: x.cols.role, accessorFn: (r) => enums.name('evt.case.role', r.role) },
    { id: 'assignee', header: x.cols.assignee, accessorFn: (r) => who(r.assignee) || x.nobody },
    { id: 'opened', header: x.cols.opened, accessorFn: (r) => r.opened_at ?? '', cell: (c) => <DateTime at={c.row.original.opened_at} /> },
    { id: 'due', header: x.cols.due, accessorFn: (r) => dueRank(r.due_at), sortFn: 'basic', cell: (c) => <DateTime at={c.row.original.due_at} /> },
    { id: 'why', header: x.cols.why, accessorFn: (r) => caseWhy(r), cell: (c) => <Why kase={c.row.original} /> },
  ];
}

export function ExceptionsPage() {
  const search = useSearch({ strict: false }) as ExceptionsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const [typed, setTyped] = useState({ assignee: search.assignee ?? '', consolidation: search.consolidation ?? '', shipment: search.shipment ?? '' });
  const list = usePaged<Row>('exception-cases', '/v1/exception-case-summaries', exceptionsParams(search));
  const set = (patch: Partial<ExceptionsSearch>) => void navigate({ to: '/exceptions', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  return (
    // the case list's own loading and failure stand in its place: the two FUL lists show whatever becomes of it (十九之三 L4)
    <ListLayout title={x.title} state={{ isPending: false, isError: false, error: null, refetch: list.q.refetch }}
      filters={
        <FilterForm onApply={() => set({ ...typed, ...(typed.assignee.trim() ? { mine: '' } : {}) })}>
          <FilterSelect label={x.cols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('evt.case.kind')} />
          <FilterSelect label={x.cols.status} value={search.status ?? ''} onChange={(v) => set({ status: v })} any={x.open} options={[...enums.options('evt.case.status'), { value: 'ALL', label: x.all }]} />
          <FilterSelect label={x.cols.severity} value={search.severity ?? ''} onChange={(v) => set({ severity: v })} options={enums.options('evt.case.severity')} />
          <FilterSelect label={x.cols.role} value={search.role ?? ''} onChange={(v) => set({ role: v })} options={enums.options('evt.case.role')} />
          <FilterSelect label={x.cols.assignee} value={search.mine ?? ''} onChange={(v) => { if (v) setTyped((t) => ({ ...t, assignee: '' })); set(v ? { mine: v, assignee: '' } : { mine: v }); }} options={[{ value: '1', label: x.mine }]} />
          <FilterPerson label={x.holderId} value={typed.assignee} onChange={(v) => setTyped((t) => ({ ...t, assignee: v }))} />
          <FilterSelect label={x.cols.due} value={search.overdue ?? ''} onChange={(v) => set({ overdue: v })} options={[{ value: '1', label: x.overdue }]} />
          <FilterText label={x.cols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
          <FilterText label={x.dates.shipment} value={typed.shipment} onChange={(v) => setTyped((t) => ({ ...t, shipment: v }))} />
        </FilterForm>
      }>
      <Listed q={list.q}>
        <DataTable caption={x.title} columns={caseColumns(enums)} rows={list.rows} rowKey={(r) => r.case_id ?? ''} more={list.more} widthsKey="exception-cases"
          csv={{ name: `${x.title}.csv`, header: exceptionsCSVHeader, cells: exceptionsCSVCells }} />
      </Listed>
      {allowed('ful:Read') && (
        <div className="mt-6">
          <DateChanges consolidationId={(search.consolidation ?? '').trim()} shipmentId={(search.shipment ?? '').trim()} />
          <OffloadedPieces consolidationId={(search.consolidation ?? '').trim()} shipmentId={(search.shipment ?? '').trim()} />
        </div>
      )}
    </ListLayout>
  );
}

/** A list, or that it is being read, or why it could not be: never an empty table that reads as "none". */
function Listed({ q, children }: { q: { isPending: boolean; isError: boolean; error: unknown; refetch: () => unknown }; children: ReactNode }) {
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.isError) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  return children;
}

/** FUL lists at most this many shipments (api.ListDateChangesAwaitingCustomer, ListPiecesAwaitingFlight). */
const FUL_ROWS = 200;
function CutNote({ rows }: { rows: number }) {
  return rows >= FUL_ROWS ? <p role="status" className="text-[13px] text-idpxyz-textMuted">{x.cut(FUL_ROWS)}</p> : null;
}

/** A consolidation's cases, closed ones too: EVT's of the consolidation, and those of its houses' own (a conflict on a
 * shipment names no consolidation), which only the workbench's to-dos tell. */
export function consolidationCases(listed: readonly Row[], toDos: readonly ToDo[]): Row[] {
  const known = new Set(listed.map((r) => r.case_id));
  const houses = toDos.filter((t) => t.module === 'EVT' && t.subject && !known.has(t.subject));
  return [...listed, ...houses.map((t): Row => ({ case_id: t.subject, kind: t.kind, severity: t.severity, status: t.status, role: t.role, assignee: t.assignee, consolidation_id: t.consolidation_id,
    subject_kind: t.shipment_id ? 'SHIPMENT' : 'CONSOLIDATION', subject_id: t.shipment_id || t.consolidation_id, due_at: t.due_at, overdue: t.due_passed, why: t.why }))];
}

/** toDos: the workbench's; undefined while it is being read, null when it, or EVT's part of it, could not be; cut: it
 * holds no more than the first of the cases. */
export function ConsolidationExceptions({ id, toDos, cut = false }: { id: string; toDos: readonly ToDo[] | null | undefined; cut?: boolean }) {
  const enums = useEnums();
  const allowed = useCan();
  const list = usePaged<Row>('exception-cases', '/v1/exception-case-summaries', { consolidation_id: id });
  return (
    <>
      {allowed('evt:Read') && (
        <Section title={x.ofConsolidation}>
          {toDos === null && <p role="status" className="mb-2 text-[13px] text-idpxyz-textMuted">{x.housesUnread}</p>}
          {cut && <p role="status" className="mb-2 text-[13px] text-idpxyz-textMuted">{x.housesCut}</p>}
          <Listed q={toDos === undefined ? { ...list.q, isPending: true } : list.q}>
            <DataTable caption={x.ofConsolidation} columns={caseColumns(enums)} rows={consolidationCases(list.rows, toDos ?? [])} rowKey={(r) => r.case_id ?? ''} more={list.more} />
          </Listed>
        </Section>
      )}
      {allowed('ful:Read') && <><DateChanges consolidationId={id} /><OffloadedPieces consolidationId={id} /></>}
    </>
  );
}

// --- one case ---

/** What may be done to a case: take (from another holder with a reason), assign, note while open; cancel while open,
 * but not a cost dispute, which only FIN ends (EVT: EVT_CASE_PLATFORM_ONLY). */
export function caseSteps(k: { status?: string; kind?: string; assignee?: string }, actor: string) {
  const open = isOpen(k);
  return { take: open && k.assignee !== actor, assign: open, note: open, cancel: open && k.kind !== 'COST_DISPUTE', fromAnother: !!k.assignee && k.assignee !== actor };
}

/** Whether the person may do an action to a case of a role: by the action's permission on every case, or by the one for
 * the cases of its role ("evt:TakeCaseOfDocs"), as EVT decides it (api.ActionOfRole). */
export function mayDo(allowed: (permission: string) => boolean, action: string, role?: string): boolean {
  return allowed(`evt:${action}`) || (!!role && allowed(`evt:${action}Of${role[0]!.toUpperCase()}${role.slice(1)}`));
}

type CaseDialog = null | 'take' | 'assign' | 'note' | 'cancel';

export function CasePage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['exception-case', id], queryFn: ({ signal }) => getJSON<Case>(`/v1/exception-cases/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<CaseDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['exception-case', id] });
    void qc.invalidateQueries({ queryKey: ['exception-cases'] });
  };
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.isError) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const k = q.data.data;
  const steps = caseSteps(k, actor);
  const big = 'min-h-11 px-4 text-[15px]';
  const action = (label: string, command: string, d: CaseDialog, show: boolean) =>
    show && mayDo(allowed, command, k.role) ? <Button key={label} variant="outline" className={big} onClick={() => setDialog(d)}>{label}</Button> : null;
  const subject = subjectHref(k.subject_kind, k.subject_id);
  const tabs = [{
    id: 'overview', label: zhCN.docs.tabs.overview,
    content: () => (
      <>
        <Section title={zhCN.docs.tabs.overview}>
          <Facts rows={[
            [x.cols.kind, enums.name('evt.case.kind', k.kind)],
            [x.cols.severity, <Tag key="sv" tone={severityTone(k.severity)}>{enums.name('evt.case.severity', k.severity)}</Tag>],
            [x.cols.status, `${enums.name('evt.case.status', k.status)}${pastDue(k, serverNow()) ? ` · ${x.overdueTag}` : ''}`],
            [x.facts.subject, subject ? <Link key="s" to={subject.to} params={subject.params} className="text-idpxyz-accent underline">{`${enums.name('evt.subject', k.subject_kind)} ${k.subject_id}`}</Link> : <Unset />],
            [x.facts.consolidation, k.consolidation_id ? <Link key="c" to="/consolidations/$id" params={{ id: k.consolidation_id }} className="text-idpxyz-accent underline">{k.consolidation_id}</Link> : <Unset />],
            [x.facts.shipments, (k.shipments ?? []).length > 0
              ? <span key="sh" className="flex flex-wrap gap-x-3">{(k.shipments ?? []).map((sh) => <Link key={sh} to="/shipments/$id" params={{ id: sh }} className="text-idpxyz-accent underline">{sh}</Link>)}</span> : <Unset />],
            [x.facts.why, <Why key="y" kase={k} />],
            [x.facts.where, k.where ? <GoTo key="w" where={k.where} /> : <Unset />],
            [x.facts.holder, who(k.assignee) || x.nobody],
            [x.cols.role, enums.name('evt.case.role', k.role)],
            [x.facts.due, k.due_at ? <DateTime key="d" at={k.due_at} /> : <Unset />],
            [x.facts.opened, <DateTime key="o" at={k.opened_at} />],
            ...(k.closed_at ? [[x.facts.closed, <DateTime key="cl" at={k.closed_at} />] as [string, React.ReactNode]] : []),
            ...((k.occurrence ?? 1) > 1 ? [[x.facts.occurrence, String(k.occurrence)] as [string, string]] : []),
          ]} />
        </Section>
        <Section title={x.history}>
          <DataTable caption={x.history} rows={k.events ?? []} rowKey={(e) => String(e.no)}
            columns={[
              { id: 'no', header: x.evCols.no, accessorFn: (e) => e.no ?? 0, sortFn: 'basic' },
              { id: 'kind', header: x.evCols.kind, accessorFn: (e) => enums.name('evt.case.event', e.kind) },
              { id: 'actor', header: x.evCols.actor, accessorFn: (e) => who(e.actor) },
              { id: 'assignee', header: x.evCols.assignee, accessorFn: (e) => who(e.assignee) },
              { id: 'severity', header: x.evCols.severity, accessorFn: (e) => (e.severity ? enums.name('evt.case.severity', e.severity) : '') },
              { id: 'reason', header: x.evCols.reason, accessorFn: (e) => x.platformReason[e.kind ?? ''] ?? e.reason ?? '', cell: (c) => <EventReason event={c.row.original} /> },
              { id: 'at', header: x.evCols.at, accessorFn: (e) => e.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
            ]} />
        </Section>
      </>
    ),
  }];
  return (
    <>
      <DetailPage back={{ to: '/exceptions', label: x.title }} title={k.case_id ?? id} subtitle={`${enums.name('evt.case.kind', k.kind)} · ${k.subject_id ?? ''}`}
        status={<Tag tone={isOpen(k) ? severityTone(k.severity) : 'neutral'}>{enums.name('evt.case.status', k.status)}</Tag>}
        actions={[
          action(x.actions.take, 'TakeCase', 'take', steps.take),
          action(x.actions.assign, 'AssignCase', 'assign', steps.assign),
          action(x.actions.note, 'NoteCase', 'note', steps.note),
          action(x.actions.cancel, 'CancelCase', 'cancel', steps.cancel),
        ]}
        tabs={tabs} />
      <CaseCommands key={dialogKey(dialog)} kase={k} fromAnother={steps.fromAnother} revision={q.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

/** An event's reason: a person's as written; the platform's (EVT writes it in English) in Chinese, its words folded. */
function EventReason({ event }: { event: { kind?: string; reason?: string } }) {
  const said = x.platformReason[event.kind ?? ''];
  if (!said || !event.reason) return <>{event.reason ?? ''}</>;
  return (
    <div className="flex flex-col gap-0.5">
      <span>{said}</span>
      <details className="text-[13px] text-idpxyz-textMuted">
        <summary className="cursor-pointer select-none">{zhCN.todos.original}</summary>
        <span className="break-all">{event.reason}</span>
      </details>
    </div>
  );
}

/** A take's body: a reason only when it is taken from another holder. */
export function takeBody(fromAnother: boolean, reason: string): Record<string, unknown> | string {
  if (!fromAnother) return reason.trim() ? { reason: reason.trim() } : {};
  return reasonProblem(reason) ?? { reason: reason.trim() };
}

/** An assignment's body: to another than who holds the case, with a reason (EVT's rule). */
export function assignBody(holder: string | undefined, assignee: Typed, reason: string): Record<string, unknown> | string {
  const to = chosen(assignee);
  const m = missing([[x.fields.assignee, assignee.text]]);
  if (m) return m;
  if ('problem' in to) return to.problem;
  if (to.id === holder) return x.sameHolder;
  return reasonProblem(reason) ?? { assignee: to.id, reason: reason.trim() };
}

function CaseCommands({ kase, fromAnother, revision, dialog, close, done }: { kase: Case; fromAnother: boolean; revision: string | null; dialog: CaseDialog; close: () => void; done: () => void }) {
  const [reason, setReason] = useState('');
  const [assignee, setAssignee] = useState(nobodyTyped);
  if (dialog === null) return null;
  const base = `/v1/exception-cases/${enc(kase.case_id ?? '')}`;
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  const reasonField = dialog === 'take' && !fromAnother ? <TextField label={x.fields.optionalReason} value={reason} onChange={setReason} maxLength={500} /> : <ReasonField value={reason} onChange={setReason} maxLength={1000} />;
  switch (dialog) {
    case 'take':
      return <CommandDialog {...common} title={x.actions.take} description={x.notes.take} path={`${base}/take`} body={() => takeBody(fromAnother, reason)}>{reasonField}</CommandDialog>;
    case 'assign':
      return (
        <CommandDialog {...common} title={x.actions.assign} description={x.notes.assign} path={`${base}/assign`}
          body={() => assignBody(kase.assignee, assignee, reason)}>
          <PersonInput label={x.fields.assignee} value={assignee} onChange={setAssignee} />
          {reasonField}
        </CommandDialog>
      );
    case 'note':
      return (
        <CommandDialog {...common} title={x.actions.note} description={x.notes.note} path={`${base}/notes`} body={() => missing([[x.fields.note, reason]]) ?? { note: reason.trim() }}>
          <TextField label={x.fields.note} value={reason} onChange={setReason} required maxLength={1000} />
        </CommandDialog>
      );
    default:
      return <CommandDialog {...common} title={x.actions.cancel} description={x.notes.cancel} path={`${base}/cancel`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>{reasonField}</CommandDialog>;
  }
}

// --- the customer's date answers, the offloaded pieces ---

/** A date answer's body: the customer's answer, its evidence, for the booking link FUL names. */
export function dateAnswerBody(d: { link_no?: number }, f: { answer: string; evidence: string }): Record<string, unknown> | string {
  return missing([[zhCN.evidence.number, f.evidence]]) ?? { answer: f.answer, evidence_ref: f.evidence.trim(), link_no: d.link_no ?? 0 };
}

/** What the list says, read again, of the answer being given: the same booking link (at its new revision), another link
 * (the booking changed again: another departure, to be asked about afresh), or that no answer is awaited any more. */
export function answerNow(held: DateChange, rows: readonly DateChange[]): { still: 'same' | 'relinked'; change: DateChange } | { still: 'gone' } {
  const now = rows.find((d) => d.shipment_id === held.shipment_id);
  if (!now) return { still: 'gone' };
  return { still: now.link_no === held.link_no ? 'same' : 'relinked', change: now };
}

const readDates = async (consolidationId: string, signal?: AbortSignal) =>
  (await getJSON<{ items?: DateChange[] }>(`/v1/date-changes-awaiting-customer${consolidationId ? `?consolidation_id=${enc(consolidationId)}` : ''}`, signal)).data.items ?? [];

/** The answer being given, read again: in the consolidation's list, and when it is not there in every one's, for the
 * house may have moved to another consolidation (十九之三 N1). null: it cannot be told (a read failed, or the list is cut). */
export async function readAnswer(held: DateChange, read: (everywhere: boolean) => Promise<readonly DateChange[]>, filtered: boolean): Promise<ReturnType<typeof answerNow> | null> {
  try {
    for (const everywhere of filtered ? [false, true] : [true]) {
      const rows = await read(everywhere);
      const now = answerNow(held, rows);
      if (now.still !== 'gone') return now;
      if (everywhere) return rows.length >= FUL_ROWS ? null : now;
    }
  } catch {
    /* told as unread */
  }
  return null;
}

/** How long after an answer the cases are read again: the platform looks at them on its own round. */
const CASES_AGAIN = { every: 15_000, times: 12 };

export function DateChanges({ consolidationId = '', shipmentId = '' }: { consolidationId?: string; shipmentId?: string }) {
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['date-changes', consolidationId], queryFn: ({ signal }) => readDates(consolidationId, signal) });
  // the row being answered, as it was when the dialog opened or was read again: the list moving on behind it changes
  // nothing the person sees until they ask (an answer sent keeps its row, which has left the list)
  const [held, setHeld] = useState<{ change: DateChange; relinked: boolean; unread: boolean } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [answered, setAnswered] = useState(0);
  useEffect(() => {
    if (!answered) return;
    let n = 0;
    const timer = setInterval(() => {
      void qc.invalidateQueries({ queryKey: ['exception-cases'] });
      if (++n >= CASES_AGAIN.times) clearInterval(timer);
    }, CASES_AGAIN.every);
    return () => clearInterval(timer);
  }, [answered, qc]);
  const done = (was: DateChange) => {
    void qc.invalidateQueries({ queryKey: ['date-changes'] });
    void qc.invalidateQueries({ queryKey: ['shipment', was.shipment_id] });
    void qc.invalidateQueries({ queryKey: ['consolidation', was.consolidation_id] }); // its workbench's to-dos held this one
    setNotice(x.answered(was.shipment_id ?? ''));
    setAnswered((n) => n + 1);
  };
  const reload = async (was: DateChange) => {
    const now = await readAnswer(was, (everywhere) => readDates(everywhere ? '' : consolidationId), consolidationId !== '');
    void qc.invalidateQueries({ queryKey: ['date-changes'] });
    if (now?.still === 'gone') setNotice(x.answerGone(was.shipment_id ?? ''));
    setHeld((h) => {
      if (h?.change !== was) return h; // closed, or another row's, meanwhile
      if (now === null) return { ...h, unread: true };
      return now.still === 'gone' ? null : { change: now.change, relinked: h.relinked || now.still === 'relinked', unread: false };
    });
  };
  const keyOf = (d: DateChange) => `${d.shipment_id}|${d.link_no}`;
  const rows = (q.data ?? []).filter((d) => !shipmentId || d.shipment_id === shipmentId);
  return (
    <Section title={x.dates.title}>
      {notice && <p role="status" className="mb-2 text-[14px]">{notice}</p>}
      <Listed q={q}>
        <CutNote rows={(q.data ?? []).length} />
        <DataTable caption={x.dates.title} rows={rows} rowKey={keyOf}
          columns={[
            { id: 'shipment', header: x.dates.shipment, accessorFn: (d) => d.shipment_id ?? '', cell: (c) => <Link to="/shipments/$id" params={{ id: c.row.original.shipment_id ?? '' }} className={link}>{c.row.original.shipment_id}</Link> },
            { id: 'consolidation', header: x.dates.consolidation, accessorFn: (d) => d.consolidation_id ?? '' },
            { id: 'booking', header: x.dates.booking, accessorFn: (d) => d.booking_id ?? '' },
            { id: 'departure', header: x.dates.departure, accessorFn: (d) => d.departure ?? '', cell: (c) => <DateTime at={c.row.original.departure} kind="estimated" /> },
            { id: 'window', header: x.dates.window, accessorFn: (d) => d.agreed_window?.from ?? '', cell: (c) => <Window from={c.row.original.agreed_window?.from} until={c.row.original.agreed_window?.until} /> },
            { id: 'refused', header: x.dates.refused, accessorFn: (d) => (d.refused ? zhCN.todos.yes : zhCN.todos.no) },
            {
              id: 'actions', header: x.dates.actions, enableSorting: false, accessorFn: () => '',
              cell: (c) => (allowed('ful:RecordCustomerDateAnswer') ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => { setNotice(null); setHeld({ change: c.row.original, relinked: false, unread: false }); }}>{x.dates.answer}</Button> : null),
            },
          ]} />
      </Listed>
      {held && <DateAnswerDialog key={keyOf(held.change)} {...held} close={() => setHeld(null)} done={() => done(held.change)} reload={() => void reload(held.change)} />}
    </Section>
  );
}

function DateAnswerDialog({ change, relinked, unread, close, done, reload }: { change: DateChange; relinked: boolean; unread: boolean; close: () => void; done: () => void; reload: () => void }) {
  const [f, setF] = useState({ answer: 'ACCEPTED', evidence: '' });
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} onDone={done} onReload={reload} revision={change.revision}
      title={`${x.dates.answer} · ${change.shipment_id}`} description={x.dateNotes} path={`/v1/shipments/${enc(change.shipment_id ?? '')}/date-answers`}
      subject={`link ${change.link_no ?? 0}`} body={() => dateAnswerBody(change, f)}>
      {relinked && <p role="status" className="text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2">{x.relinked}</p>}
      {unread && <p role="status" className="text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2">{x.unread}</p>}
      <Facts rows={[
        [x.dates.booking, change.booking_id || <Unset />],
        [x.dates.departure, <DateTime key="d" at={change.departure} kind="estimated" />],
        [x.dates.window, <Window key="w" from={change.agreed_window?.from} until={change.agreed_window?.until} />],
      ]} />
      <SelectField label={x.dateFields.answer} value={f.answer} onChange={(v) => setF({ ...f, answer: v })} options={Object.entries(x.answers).map(([value, label]) => ({ value, label }))} />
      <EvidenceField value={f.evidence} onChange={(v) => setF((was) => ({ ...was, evidence: v }))} first="EMAIL" />
    </CommandDialog>
  );
}

/** The flights of a shipment's pieces: each with what departed on it and what it offloaded. */
export function flightsText(flights?: components['schemas']['ful.FlightPieces'][]): string {
  return (flights ?? []).map((f) => x.offloaded.flight(f.transport ?? '', f.departed ?? 0, f.offloaded ?? 0)).join(zhCN.sep);
}

export function OffloadedPieces({ consolidationId = '', shipmentId = '' }: { consolidationId?: string; shipmentId?: string }) {
  const allowed = useCan();
  const [splitting, setSplitting] = useState<string | null>(null);
  const q = useQuery({ queryKey: ['pieces-awaiting-flight', consolidationId],
    queryFn: async ({ signal }) => (await getJSON<{ items?: Offloaded[] }>(`/v1/pieces-awaiting-flight${consolidationId ? `?consolidation_id=${enc(consolidationId)}` : ''}`, signal)).data.items ?? [] });
  return (
    <Section title={x.offloaded.title}>
      <p className="text-[13px] text-idpxyz-textMuted">{x.offloaded.later}</p>
      <Listed q={q}>
        <CutNote rows={(q.data ?? []).length} />
        <DataTable caption={x.offloaded.title} rows={(q.data ?? []).filter((o) => !shipmentId || o.shipment_id === shipmentId)} rowKey={(o) => o.shipment_id ?? ''}
          columns={maySplit(allowed, 'REPLAN_OFFLOADED') ? [...offloadedColumns, { id: 'actions', header: x.dates.actions, enableSorting: false, accessorFn: () => '',
            cell: (c) => <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setSplitting(c.row.original.shipment_id ?? '')}>{zhCN.split.titles.REPLAN_OFFLOADED}</Button> }] : offloadedColumns} />
      </Listed>
      {splitting && <SplitDialog shipmentId={splitting} kind="REPLAN_OFFLOADED" onClose={() => setSplitting(null)} />}
    </Section>
  );
}

/** What waits first: the pieces offloaded and not departed since; the pieces ever offloaded count a piece each time. */
export const offloadedColumns: Column<Offloaded>[] = [
  { id: 'shipment', header: x.offloaded.shipment, accessorFn: (o) => o.shipment_id ?? '', cell: (c) => <Link to="/shipments/$id" params={{ id: c.row.original.shipment_id ?? '' }} className={link}>{c.row.original.shipment_id}</Link> },
  { id: 'consolidation', header: x.offloaded.consolidation, accessorFn: (o) => o.consolidation_id ?? '' },
  { id: 'waiting', header: x.offloaded.waiting, accessorFn: (o) => o.pieces ?? 0, sortFn: 'basic' },
  { id: 'offloaded', header: x.offloaded.offloaded, accessorFn: (o) => o.offloaded_packs ?? 0, sortFn: 'basic' },
  { id: 'departed', header: x.offloaded.departed, accessorFn: (o) => o.departed_packs ?? 0, sortFn: 'basic' },
  { id: 'planned', header: x.offloaded.planned, accessorFn: (o) => o.planned_packs ?? 0, sortFn: 'basic' },
  { id: 'flights', header: x.offloaded.flights, accessorFn: (o) => flightsText(o.flights) },
];
