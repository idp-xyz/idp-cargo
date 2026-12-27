import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { FilterPerson } from '../../components/PersonInput';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, ListLayout, usePaged } from '../../components/Lists';
import { StepsTable, commandName, refusalText, type ExecutionOperation } from '../consolidations/operations';
import { RequestView } from './request';

// 一步操作 (验收标准_阶段11_界面.md 二十 5, 6; F14): the tenant's one-step operations, the latest asked first, the ones not
// finished unless asked otherwise; and the page of one: who asked what and when, each step and where it stopped and why;
// gone on with by whoever asked for it, from any device (the platform keeps the request), or given up with a reason, for
// another person by who may.

const o = zhCN.operations;
const enc = encodeURIComponent;
type Row = components['schemas']['ful.ExecutionOperationSummary'];

export function operationTone(state?: string): 'neutral' | 'info' | 'warning' {
  return state === 'STOPPED' ? 'warning' : state === 'RUNNING' ? 'info' : 'neutral';
}

export interface OperationsSearch {
  kind?: string;
  state?: string; // one state, or ALL; none: the ones not finished
  mine?: string;
  by?: string; // another person's; not with mine
  consolidation?: string;
  booking?: string;
  shipment?: string;
}

/** The list's parameters: the operations not finished unless a state, or all of them, is chosen. */
export function operationsParams(s: OperationsSearch): Record<string, string> {
  return { kind: s.kind ?? '', state: s.state === 'ALL' ? '' : (s.state ?? ''), open: s.state ? '' : 'true', mine: s.mine === '1' ? 'true' : '',
    requested_by: s.mine === '1' ? '' : (s.by ?? '').trim(), consolidation_id: (s.consolidation ?? '').trim(), booking_id: (s.booking ?? '').trim(), shipment_id: (s.shipment ?? '').trim() };
}

/** An operation's id short enough for a list's column: the UI's own ids (ui-<uuid>) by their first part; the page, the
 * link's title and the CSV give it whole. */
export function shortID(id?: string): string {
  const own = /^(ui-[0-9a-f]{8})-[0-9a-f]{4}-/.exec(id ?? '');
  return own ? `${own[1]}…` : (id ?? '');
}

/** The step an operation waits at, in words; how many are done when it waits at none. */
export function stepText(r: Row): string {
  if (!r.step_no) return o.stepsDone(r.steps_done ?? 0, r.steps ?? 0);
  return o.stepAt(r.step_no, r.steps ?? 0, commandName(r.step_command), r.step_subject ?? '');
}

/** The consolidation and the booking an operation is about, each with the one it goes to. */
export const target = (r: { consolidation_id?: string; to_consolidation_id?: string; booking_id?: string; to_booking_id?: string }): string =>
  [[r.consolidation_id, r.to_consolidation_id], [r.booking_id, r.to_booking_id]].map(([from, to]) => (to ? `${from ?? ''} → ${to}`.trim() : (from ?? ''))).filter(Boolean).join(zhCN.sep);

export const operationsCSVHeader = [o.lCols.id, o.lCols.kind, o.lCols.state, o.lCols.step, o.lCols.refusal, o.lCols.target, o.lCols.shipments, o.lCols.by, o.lCols.at, o.lCols.changed];
export function operationsCSVCells(r: Row): unknown[] {
  return [r.operation_id, r.kind, r.state, stepText(r), r.refusal, target(r), (r.shipments ?? []).join(' '), r.requested_by, r.requested_at, r.changed_at];
}

export function OperationsPage() {
  const search = useSearch({ strict: false }) as OperationsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const [typed, setTyped] = useState({ by: search.by ?? '', consolidation: search.consolidation ?? '', booking: search.booking ?? '', shipment: search.shipment ?? '' });
  const list = usePaged<Row>('operations', '/v1/operation-summaries', operationsParams(search));
  const set = (patch: Partial<OperationsSearch>) => void navigate({ to: '/operations', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<Row>[] = [
    { id: 'id', header: o.lCols.id, accessorFn: (r) => r.operation_id ?? '', cell: (c) => <Link to="/operations/$id" params={{ id: c.row.original.operation_id ?? '' }} title={c.row.original.operation_id} className="text-idpxyz-accent underline whitespace-nowrap">{shortID(c.row.original.operation_id)}</Link> },
    { id: 'kind', header: o.lCols.kind, accessorFn: (r) => enums.name('ful.operation.kind', r.kind) },
    { id: 'state', header: o.lCols.state, accessorFn: (r) => enums.name('ful.operation.state', r.state), cell: (c) => <Tag tone={operationTone(c.row.original.state)}>{enums.name('ful.operation.state', c.row.original.state)}</Tag> },
    { id: 'step', header: o.lCols.step, accessorFn: stepText },
    { id: 'refusal', header: o.lCols.refusal, accessorFn: (r) => refusalText(r.refusal ?? '') },
    { id: 'target', header: o.lCols.target, accessorFn: target },
    { id: 'shipments', header: o.lCols.shipments, accessorFn: (r) => (r.shipments ?? []).join(zhCN.sep) },
    { id: 'by', header: o.lCols.by, accessorFn: (r) => who(r.requested_by) },
    { id: 'at', header: o.lCols.at, accessorFn: (r) => r.requested_at ?? '', cell: (c) => <DateTime at={c.row.original.requested_at} /> },
    { id: 'changed', header: o.lCols.changed, accessorFn: (r) => r.changed_at ?? '', cell: (c) => <DateTime at={c.row.original.changed_at} /> },
  ];
  return (
    <ListLayout title={o.listTitle} state={list.q}
      filters={
        <FilterForm onApply={() => set({ ...typed, ...(typed.by.trim() ? { mine: '' } : {}) })}>
          <FilterSelect label={o.lCols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('ful.operation.kind')} />
          <FilterSelect label={o.lCols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} any={o.open} options={[...enums.options('ful.operation.state'), { value: 'ALL', label: o.all }]} />
          <FilterSelect label={o.lCols.by} value={search.mine ?? ''} onChange={(v) => { if (v) setTyped((t) => ({ ...t, by: '' })); set(v ? { mine: v, by: '' } : { mine: v }); }} options={[{ value: '1', label: o.mine }]} />
          <FilterPerson label={o.byId} value={typed.by} onChange={(v) => setTyped((t) => ({ ...t, by: v }))} />
          <FilterText label={o.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
          <FilterText label={o.booking} value={typed.booking} onChange={(v) => setTyped((t) => ({ ...t, booking: v }))} />
          <FilterText label={o.shipment} value={typed.shipment} onChange={(v) => setTyped((t) => ({ ...t, shipment: v }))} />
        </FilterForm>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{o.listNote}</p>
      <DataTable caption={o.listTitle} columns={columns} rows={list.rows} rowKey={(r) => r.operation_id ?? ''} more={list.more} widthsKey="operations"
        csv={{ name: `${o.listTitle}.csv`, header: operationsCSVHeader, cells: operationsCSVCells }} />
    </ListLayout>
  );
}

// --- one operation ---

const isOpen = (x: { state?: string }) => x.state === 'RUNNING' || x.state === 'STOPPED';

/** What the person may do to an operation: go on with it, when they asked for it and it keeps its request; give it up,
 * their own or, by name, another's. why says what stands in the way of going on, for one not finished. */
export function operationSteps(x: { state?: string; requested_by?: string; request?: string }, actor: string, allowed: (permission: string) => boolean) {
  const open = isOpen(x);
  const own = x.requested_by === actor;
  return {
    resume: open && own && !!x.request,
    abandon: open && allowed('ful:AbandonExecutionOperation') && (own || allowed('ful:AbandonOthersExecutionOperation')),
    onBehalf: !own,
    why: !open ? null : !own ? o.onlyRequester(who(x.requested_by)) : !x.request ? o.noRequest : null,
  };
}

/** What a resume's answer says: every step done, or stopped again where and why. */
export function resumed(x: ExecutionOperation): string {
  if (x.state === 'DONE') return o.resumedDone;
  const at = (x.steps ?? []).find((s) => s.state === 'REFUSED');
  if (x.state === 'STOPPED') return o.resumedStopped(at?.no ?? x.next_step ?? 0, refusalText(at?.refusal ?? ''));
  return x.state === 'ABANDONED' ? o.resumedAbandoned : o.resumedRunning;
}

export function OperationPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const qc = useQueryClient();
  const [dialog, setDialog] = useState<null | 'resume' | 'abandon'>(null);
  const [reason, setReason] = useState('');
  const [notice, setNotice] = useState<string | null>(null);
  const q = useQuery({ queryKey: ['operation', id], queryFn: ({ signal }) => getJSON<ExecutionOperation>(`/v1/operations/${enc(id)}`, signal),
    refetchInterval: (s) => (s.state.data?.data.state === 'RUNNING' ? 10_000 : false) }); // another device may be running it
  const refresh = () => void qc.invalidateQueries({ queryKey: ['operation', id] });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>; // a read again that fails keeps the page and an open dialog
  const x = q.data.data;
  const may = operationSteps(x, actor, allowed);
  const steps = x.steps ?? [];
  const waits = isOpen(x) ? steps.find((s) => s.no === x.next_step) : undefined;
  const done = steps.filter((s) => s.state === 'DONE').length;
  // what the operation changed is read again wherever it shows
  const changed = () => {
    refresh();
    for (const key of ['operations', 'shipment', 'shipments', 'consolidation', 'consolidations', 'booking', 'carrier-bookings', 'cargo-lots', 'pieces-awaiting-flight', 'to-dos']) void qc.invalidateQueries({ queryKey: [key] });
  };
  const link = (to: '/consolidations/$id' | '/bookings/$id' | '/shipments/$id', v?: string) => (v ? <Link key={v} to={to} params={{ id: v }} className="text-idpxyz-accent underline">{v}</Link> : <Unset />);
  const content = () => (
    <>
      {notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{notice}</p>}
      <Section title={o.what}>
        <Facts rows={[
          [o.lCols.state, enums.name('ful.operation.state', x.state)],
          ...(waits ? [[o.waitsAt, o.stepAt(waits.no ?? 0, steps.length, commandName(waits.command), waits.subject ?? '')] as [string, string]] : []),
          ...(waits?.refusal ? [[o.lCols.refusal, refusalText(waits.refusal)] as [string, string]] : []),
          [o.lCols.by, who(x.requested_by) || <Unset />],
          [o.lCols.at, <DateTime key="at" at={x.requested_at} />],
          [o.consolidation, link('/consolidations/$id', x.consolidation_id)],
          ...(x.to_consolidation_id ? [[o.toConsolidation, link('/consolidations/$id', x.to_consolidation_id)] as [string, React.ReactNode]] : []),
          ...(x.booking_id ? [[o.booking, link('/bookings/$id', x.booking_id)] as [string, React.ReactNode]] : []),
          ...(x.to_booking_id ? [[o.toBooking, link('/bookings/$id', x.to_booking_id)] as [string, React.ReactNode]] : []),
          [o.lCols.shipments, (x.shipments ?? []).length > 0 ? <span key="s" className="flex flex-wrap gap-x-3">{(x.shipments ?? []).map((s) => link('/shipments/$id', s))}</span> : <Unset />],
          ...(x.state === 'ABANDONED' ? [
            [o.abandonedBy, x.abandoned_on_behalf ? o.onBehalfOf(who(x.abandoned_by), who(x.requested_by)) : (who(x.abandoned_by))],
            [o.abandonedAt, <DateTime key="ab" at={x.abandoned_at} />],
            [zhCN.reason.label, x.abandon_reason ?? ''],
          ] as Array<[string, React.ReactNode]> : []),
        ]} />
        {waits?.state === 'ISSUED' && <p role="status">{o.issued(waits.no ?? 0)}</p>}
        {x.state === 'RUNNING' && <p role="status">{o.running}</p>}
        {may.why && <p role="status" className="text-idpxyz-textMuted">{may.why}</p>}
      </Section>
      <Section title={o.asked}><RequestView kind={x.kind ?? ''} request={x.request} /></Section>
      <Section title={o.steps}><StepsTable steps={steps} /></Section>
    </>
  );
  const big = 'min-h-11 px-4 text-[15px]';
  const open = (d: 'resume' | 'abandon') => () => { setNotice(null); setReason(''); setDialog(d); };
  const common = { open: true, onOpenChange: (v: boolean) => { if (!v) setDialog(null); }, onReload: refresh };
  return (
    <>
      <DetailPage back={{ to: '/operations', label: o.listTitle }} title={enums.name('ful.operation.kind', x.kind)} subtitle={x.operation_id ?? id}
        status={<Tag tone={operationTone(x.state)}>{enums.name('ful.operation.state', x.state)}</Tag>}
        actions={[
          may.resume && <Button key="resume" variant="default" className={`${big} bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90`} onClick={open('resume')}>{o.actions.resume}</Button>,
          may.abandon && <Button key="abandon" variant="outline" className={big} onClick={open('abandon')}>{may.onBehalf ? o.actions.abandonFor : o.actions.abandon}</Button>,
        ]}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {dialog === 'resume' && (
        <CommandDialog {...common} title={o.actions.resume} description={o.notes.resume} path={`/v1/operations/${enc(id)}/resume`} submitLabel={o.actions.resume} body={() => ({})}
          onDone={(a: Answer<unknown>) => { setNotice(resumed(a.data as ExecutionOperation)); setDialog(null); changed(); }}>
          {waits && <p>{waits.state === 'ISSUED' ? o.issued(waits.no ?? 0) : o.goesOn(waits.no ?? 0, steps.length, commandName(waits.command), done)}</p>}
          {x.state === 'RUNNING' && <p role="status" className="font-medium">{o.running}</p>}
          {waits?.refusal && <p>{o.lastRefusal(refusalText(waits.refusal))}</p>}
        </CommandDialog>
      )}
      {dialog === 'abandon' && (
        <CommandDialog {...common} title={may.onBehalf ? o.actions.abandonFor : o.actions.abandon} description={o.notes.abandon} path={`/v1/operations/${enc(id)}/abandon`} revision={q.data.etag}
          body={() => reasonProblem(reason) ?? { reason: reason.trim() }} onDone={() => { setNotice(o.abandoned); setDialog(null); changed(); }}>
          {may.onBehalf && <p role="status" className="font-medium">{o.forAnother(who(x.requested_by))}</p>}
          <p>{o.keeps(done, steps.length - done)}</p>
          <ReasonField value={reason} onChange={setReason} maxLength={500} />
        </CommandDialog>
      )}
    </>
  );
}
