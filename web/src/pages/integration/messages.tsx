import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { commandSpec, getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { inboundReasons } from '../../i18n/integration';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, reasonProblem } from '../../components/Fields';
import { Already, Facts, Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { FilterForm, FilterSelect, ListLayout } from '../../components/Lists';
import { EvidenceView } from '../customs/shared';
import { connectionsQuery } from './connections';

// The carriers' messages (验收标准_阶段11_界面.md 二十六 13): those a person has to see to first; one with what each of its events
// did, why it waits and the record it reached; converted again once the cause is put right, or closed with a reason. A message
// is named by its connection and the carrier's own number, which may hold any printable character, so it is opened by the
// query and not by the path.

const t = zhCN.inbound.messages;
export type Message = components['schemas']['bootstrap.InboundMessage'];
type Event = components['schemas']['bootstrap.InboundEvent'];
type Receipt = components['schemas']['bootstrap.InboundReceipt'];

export const LIMIT = 200;
const link = 'text-idpxyz-accent underline';
const enc = encodeURIComponent;

export interface MessagesSearch { status?: string; connection?: string; message?: string }

/** The address of a message on this page. */
export const messageHref = (connection: string, message: string) => `/inbound-messages?${new URLSearchParams({ connection, message })}`;

/** Why an event waits or is recorded only, in Chinese; null when the reason is one the dictionary does not know. */
export function reasonText(reason = ''): string | null {
  // a context's refusal carries its code: its own Chinese, else what it said
  const said = (text: string) => {
    for (const m of text.matchAll(/\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b/g)) {
      const known = (zhCN.errors as Record<string, string>)[m[0]];
      if (known) return known;
    }
    return text;
  };
  for (const [pattern, text] of inboundReasons) {
    const m = pattern.exec(reason);
    if (m) return text(m, said);
  }
  return null;
}

/** The first event that waits, and why. */
export const waitsFor = (m: Message): string => {
  const why = (m.events ?? []).find((e) => e.outcome === 'TO_DO')?.reason ?? '';
  return reasonText(why) ?? why;
};

/** The record an event reached, as the converter names it ("SEA container visit CV-1"): its page and who may open it. */
export function targetOf(target = ''): { label: string; id: string; to: string; params: Record<string, string>; grant: string } | undefined {
  const known = [
    ['SEA container visit ', t.targets.visit, '/container-visits/$id', 'sea:Read'],
    ['SEA ocean movement ', t.targets.movement, '/ocean-movements/$id', 'sea:Read'],
    ['PHY load execution ', t.targets.execution, '/load-executions/$id', 'phy:Read'],
    ['EVT consolidation ', t.targets.consolidation, '/milestones/$kind/$id', 'evt:Read'],
    ['BOOK booking ', t.targets.booking, '/bookings/$id', 'book:Read'],
  ] as const;
  const hit = known.find(([start]) => target.startsWith(start));
  if (!hit) return undefined;
  const id = target.slice(hit[0].length);
  return { label: hit[1], id, to: hit[2], params: hit[2].includes('$kind') ? { kind: 'consolidation', id } : { id }, grant: hit[3] };
}

function Target({ target }: { target?: string }) {
  const allowed = useCan();
  const x = targetOf(target);
  if (!x) return <>{target}</>;
  return <span>{x.label} {allowed(x.grant) ? <Link to={x.to} params={x.params} className={link}>{x.id}</Link> : x.id}</span>;
}

function Why({ reason }: { reason?: string }) {
  const text = reasonText(reason);
  if (!reason) return null;
  if (!text) return <>{reason}</>;
  return (
    <span className="flex flex-col">
      <span>{text}</span>
      <details className="text-[13px] text-idpxyz-textMuted"><summary className="cursor-pointer select-none">{t.original}</summary><span className="break-all">{reason}</span></details>
    </span>
  );
}

const toneOf = (status?: string) => (status === 'TO_DO' ? 'warning' : status === 'DONE' || status === 'APPLIED' ? 'info' : 'neutral');

/** The connections' names, for whom may read them; else their ids. */
function useConnections() {
  const allowed = useCan();
  const q = useQuery({ ...connectionsQuery, enabled: allowed('org:Read') });
  return { list: q.data ?? [], name: (id?: string) => (q.data ?? []).find((c) => c.connection_id === id)?.name ?? id ?? '' };
}

export function MessagesPage() {
  const allowed = useCan();
  const search = useSearch({ strict: false }) as MessagesSearch;
  if (!allowed('evt:Read')) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  // another message is another page: what was typed for one is never sent for the next
  return search.message ? <OneMessage key={`${search.connection}/${search.message}`} connection={search.connection ?? ''} id={search.message} /> : <Messages search={search} />;
}

/** The list's filters as the API takes them: what waits for a person unless something else is asked for. */
export const messagesParams = (x: MessagesSearch): string => `${new URLSearchParams({ ...(x.status === 'ALL' ? {} : { status: x.status || 'TO_DO' }), ...(x.connection ? { connection_id: x.connection } : {}), limit: String(LIMIT) })}`;

function Messages({ search }: { search: MessagesSearch }) {
  const enums = useEnums();
  const navigate = useNavigate();
  const connections = useConnections();
  const params = messagesParams(search);
  const list = useQuery({ queryKey: ['inbound-messages', 'list', params], queryFn: async ({ signal }) => (await getJSON<{ items?: Message[] }>(`/v1/inbound-messages?${params}`, signal)).data.items ?? [] });
  const rows = list.data ?? [];
  const set = (patch: MessagesSearch) => void navigate({ to: '/inbound-messages', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const status = (m: Message) => enums.name('inbound.message.status', m.status);
  const columns: Column<Message>[] = [
    { id: 'received', header: t.cols.received, accessorFn: (m) => m.received_at ?? '', cell: (c) => <DateTime at={c.row.original.received_at} /> },
    { id: 'connection', header: t.cols.connection, accessorFn: (m) => connections.name(m.connection_id) },
    { id: 'id', header: t.cols.id, accessorFn: (m) => m.message_id ?? '', cell: (c) => <Link to="/inbound-messages" search={{ connection: c.row.original.connection_id, message: c.row.original.message_id } as Record<string, unknown>} className={`${link} break-all`}>{c.row.original.message_id}</Link> },
    { id: 'status', header: t.cols.status, accessorFn: status, cell: (c) => <Tag tone={toneOf(c.row.original.status)}>{status(c.row.original)}</Tag> },
    { id: 'attempts', header: t.cols.attempts, accessorFn: (m) => m.attempts ?? 0, sortFn: 'basic' },
    { id: 'why', header: t.cols.why, accessorFn: waitsFor },
  ];
  const known = connections.list.map((c) => ({ value: c.connection_id ?? '', label: c.name ?? '' }));
  const options = search.connection && !known.some((o) => o.value === search.connection) ? [...known, { value: search.connection, label: search.connection }] : known;
  return (
    <ListLayout title={t.title} state={list}
      filters={
        <FilterForm onApply={() => void list.refetch()}>
          <FilterSelect label={t.status} value={search.status === 'TO_DO' ? '' : (search.status ?? '')} onChange={(v) => set({ status: v })} any={enums.name('inbound.message.status', 'TO_DO')}
            options={[...enums.options('inbound.message.status').filter((o) => o.value !== 'TO_DO'), { value: 'ALL', label: t.all }]} />
          {options.length > 0 && <FilterSelect label={t.connection} value={search.connection ?? ''} onChange={(v) => set({ connection: v })} options={options} />}
        </FilterForm>
      }>
      {rows.length === 0 ? <p>{t.none}</p> : <DataTable caption={t.title} columns={columns} rows={rows} rowKey={(m) => `${m.connection_id}/${m.message_id}`} widthsKey="inbound-messages" />}
      {rows.length >= LIMIT && <p role="status" className="mt-2 text-[13px]">{t.limited(LIMIT)}</p>}
    </ListLayout>
  );
}

const notStored = /^not-stored:/;

function OneMessage({ connection, id }: { connection: string; id: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const connections = useConnections();
  const path = `/v1/inbound-messages/${enc(connection)}/${enc(id)}`;
  const q = useQuery({ queryKey: ['inbound-messages', connection, id], queryFn: async ({ signal }) => (await getJSON<Message>(path, signal)).data, enabled: connection !== '' });
  const [doing, setDoing] = useState<'replay' | 'dismiss' | null>(null);
  const [reason, setReason] = useState('');
  const [notice, setNotice] = useState('');
  if (!connection) return <p role="alert" className="p-4">{t.noConnection}</p>;
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const m = q.data;
  const of = connections.list.find((c) => c.connection_id === connection);
  const refresh = () => { for (const key of ['inbound-messages', 'to-dos']) void qc.invalidateQueries({ queryKey: [key] }); };
  const status = enums.name('inbound.message.status', m.status);
  const waits = m.status === 'TO_DO';
  const reachable = commandSpec('POST', `${path}/replay`) !== undefined;
  const may = allowed('evt:ResolveInboundMessages') && waits;
  const moved = waits ? undefined : t.moved(status);
  const close = () => setDoing(null);
  const done = (text: string) => { refresh(); setNotice(text); close(); };
  const replayed = (a: Answer<unknown>) => {
    const r = (a.data ?? {}) as Receipt;
    const left = (r.events ?? []).filter((e) => e.outcome === 'TO_DO').length;
    done(r.duplicate ? t.already : t.replayed((r.events ?? []).length, left));
  };
  const f = t.facts;
  const columns: Column<Event>[] = [
    { id: 'no', header: t.eventCols.no, accessorFn: (e) => e.event_no ?? 0, sortFn: 'basic' },
    { id: 'what', header: t.eventCols.what, accessorFn: (e) => e.summary ?? '' },
    { id: 'outcome', header: t.eventCols.outcome, accessorFn: (e) => enums.name('inbound.event.outcome', e.outcome), cell: (c) => <Tag tone={toneOf(c.row.original.outcome)}>{enums.name('inbound.event.outcome', c.row.original.outcome)}</Tag> },
    { id: 'target', header: t.eventCols.target, accessorFn: (e) => e.target ?? '', cell: (c) => <Target target={c.row.original.target} /> },
    { id: 'why', header: t.eventCols.why, accessorFn: (e) => reasonText(e.reason) ?? e.reason ?? '', cell: (c) => <Why reason={c.row.original.reason} /> },
    { id: 'at', header: t.eventCols.at, accessorFn: (e) => e.changed_at ?? '', cell: (c) => <DateTime at={c.row.original.changed_at} /> },
  ];
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 pt-3 pb-2 border-b border-idpxyz-border flex flex-col gap-1">
        <nav aria-label={zhCN.detail.back} className="text-[13px]"><Link to="/inbound-messages" className={link}>{t.title}</Link></nav>
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-[18px] font-medium text-idpxyz-textBright break-all">{t.one(id)}</h1>
          <Tag tone={toneOf(m.status)}>{status}</Tag>
          {may && reachable && (
            <div className="ml-auto flex flex-wrap gap-2">
              <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(''); setDoing('replay'); }}>{t.replay}</Button>
              <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(''); setReason(''); setDoing('dismiss'); }}>{t.dismiss}</Button>
            </div>
          )}
        </div>
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-4 text-[14px]">
        <Notice>{notice}</Notice>
        {may && !reachable && <p role="status" className="mb-4 text-amber-900">{t.unreachable}</p>}
        <div className="mb-6">
          <Facts rows={[
            [f.connection, zhCN.withNote(connections.name(connection), connection)],
            ...(of ? [[f.format, enums.name('inbound.format', of.format)] as [string, ReactNode]] : []),
            [f.id, m.message_id],
            [f.received, <DateTime key="received" at={m.received_at} />],
            [f.attempts, m.attempts],
            [f.digest, <span key="digest" className="font-mono text-[13px]">{m.sha256}</span>],
            [f.body, notStored.test(m.storage_id ?? '') ? t.notKept : <EvidenceView key="body" reference={m.storage_id} />],
            ...(m.replayed_by ? [[f.replayed, m.replayed_by] as [string, ReactNode]] : []),
            ...(m.dismissed_by ? [[f.dismissed, m.dismissed_by] as [string, ReactNode], [f.reason, m.dismiss_reason] as [string, ReactNode]] : []),
          ]} />
        </div>
        <Section title={t.events}><DataTable caption={t.events} columns={columns} rows={m.events ?? []} rowKey={(e) => String(e.event_no)} widthsKey="inbound-events" /></Section>
      </div>
      {doing === 'replay' && <CommandDialog open onOpenChange={(v) => { if (!v) close(); }} title={t.replayOf(id)} description={t.replayNote} path={`${path}/replay`} submitLabel={t.replay} body={() => moved ?? {}} onDone={replayed} onRefused={refresh}><Already text={moved} /></CommandDialog>}
      {doing === 'dismiss' && (
        <CommandDialog open onOpenChange={(v) => { if (!v) close(); }} title={t.dismissOf(id)} description={t.dismissNote} path={`${path}/dismiss`} submitLabel={t.dismiss} onDone={() => done(t.dismissed)} onRefused={refresh}
          body={() => moved ?? reasonProblem(reason) ?? ([...reason.trim()].length > 500 ? t.tooLong(500) : { reason: reason.trim() })}>
          <Already text={moved} />
          <ReasonField value={reason} onChange={setReason} maxLength={500} />
        </CommandDialog>
      )}
    </div>
  );
}
