import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing } from '../../components/Fields';
import { DetailPage } from '../../components/DetailPage';
import { FilterSelect } from '../../components/Lists';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { DueContacts } from './due';
import { Transfers } from './transfers';
import { link, refreshPrivacy, type DataRequest } from './shared';

// 个人信息 (验收标准_阶段11_界面.md 二十七 7, 9, 11): the requests of persons, the orders whose contacts are kept long enough, and
// the contacts given abroad. The privacy staff's, each part under its own permission by name.

const p = zhCN.privacy;
const LISTED = 200;

export const requestTone = (status?: string) => (status === 'OPEN' ? 'warning' : status === 'ANSWERED' ? 'info' : 'neutral') as 'warning' | 'info' | 'neutral';

export function PrivacyPage() {
  const allowed = useCan();
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const tabs = [
    ...(allowed('org:HandlePersonalDataRequests') ? [{ id: 'requests', label: p.tabs.requests, content: () => <Requests /> }] : []),
    ...(allowed('com:EraseOrderContacts') ? [{ id: 'due', label: p.tabs.due, content: () => <DueContacts /> }] : []),
    ...(allowed('org:RecordTransferSafeguard') || allowed('doc:ReadProvisionRecords') ? [{ id: 'transfers', label: p.tabs.transfers, content: () => <Transfers /> }] : []),
  ];
  if (tabs.length === 0) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <DetailPage title={p.title} tabs={tabs} tab={search.tab ?? tabs[0]!.id} onTab={(tab) => void navigate({ to: '/personal-data-requests', search: (tab === tabs[0]!.id ? {} : { tab }) as Record<string, unknown>, replace: true })} />;
}

function Requests() {
  const enums = useEnums();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as { status?: string };
  const r = p.requests;
  const status = search.status ?? '';
  const [open, setOpen] = useState(false);
  const q = useQuery({ queryKey: ['personal-data', 'requests', status], queryFn: async ({ signal }) => (await getJSON<{ items?: DataRequest[] }>(`/v1/personal-data-requests?${new URLSearchParams({ limit: String(LISTED), ...(status ? { status } : {}) })}`, signal)).data.items ?? [] });
  const columns: Column<DataRequest>[] = [
    { id: 'reference', header: r.cols.reference, accessorFn: (x) => x.requester_reference ?? '', cell: (c) => <Link to="/personal-data-requests/$id" params={{ id: c.row.original.request_id ?? '' }} className={link}>{c.row.original.requester_reference}</Link> },
    { id: 'kind', header: r.cols.kind, accessorFn: (x) => enums.name('privacy.request.kind', x.kind) },
    { id: 'status', header: r.cols.status, accessorFn: (x) => enums.name('privacy.request.status', x.status), cell: (c) => <Tag tone={requestTone(c.row.original.status)}>{enums.name('privacy.request.status', c.row.original.status)}</Tag> },
    { id: 'places', header: r.cols.places, accessorFn: (x) => (x.hits ?? []).length, sortFn: 'basic' },
    { id: 'opened', header: r.cols.opened, accessorFn: (x) => x.opened_at ?? '', cell: (c) => <span>{who(c.row.original.opened_by)} · <DateTime at={c.row.original.opened_at} /></span> },
    { id: 'closed', header: r.cols.closed, accessorFn: (x) => (isSet(x.closed_at) ? x.closed_at : ''), cell: (c) => (isSet(c.row.original.closed_at) ? <span>{who(c.row.original.closed_by)} · <DateTime at={c.row.original.closed_at} /></span> : null) },
  ];
  return (
    <>
      <p className="mb-3 text-[13px] text-idpxyz-textMuted">{r.note}</p>
      <div className="mb-3 flex flex-wrap items-end gap-2">
        <FilterSelect label={r.status} value={status} onChange={(v) => void navigate({ to: '/personal-data-requests', search: (v ? { status: v } : {}) as Record<string, unknown>, replace: true })} options={enums.options('privacy.request.status')} />
        <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setOpen(true)}>{r.open.button}</Button>
      </div>
      {q.isPending ? <LoadingState title={zhCN.states.loading} /> : q.data === undefined ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : (
        <>
          {q.data.length >= LISTED && <p role="status" className="mb-2">{r.cut(LISTED)}</p>}
          {q.data.length === 0 ? <p>{r.none}</p> : <DataTable caption={p.tabs.requests} columns={columns} rows={q.data} rowKey={(x) => x.request_id ?? ''} widthsKey="personal-data-requests" />}
        </>
      )}
      {open && <OpenDialog onClose={() => setOpen(false)} onDone={(id) => { setOpen(false); refreshPrivacy(qc); if (id) void navigate({ to: '/personal-data-requests/$id', params: { id } }); }} />}
    </>
  );
}

export interface OpenForm { kind: string; reference: string; name: string; phone: string; email: string }

/** The request's body: a reference that names no person, and at least one of what the person gave. */
export function openBody(x: OpenForm): Record<string, unknown> | string {
  const o = p.requests.open;
  const m = missing([[o.kind, x.kind], [o.reference, x.reference]]);
  if (m) return m;
  const [name, phone, email] = [x.name.trim(), x.phone.trim(), x.email.trim()];
  if (!name && !phone && !email) return o.least;
  if (phone && phone.replace(/\D/g, '').length < 7) return o.phoneShort;
  return { kind: x.kind, requester_reference: x.reference.trim(), ...(name ? { name } : {}), ...(phone ? { phone } : {}), ...(email ? { email } : {}) };
}

/** A request kept to resend, in words: its reference and what it looks for, never the person's details, which the next
 * request's dialog would show (V2.196's review, L4). */
export const keptRequest = (b: Record<string, unknown>): string =>
  p.requests.open.kept(String(b.requester_reference ?? ''), ['name', 'phone', 'email'].filter((f) => b[f]).map((f) => p.request.values[f]).join(zhCN.sep));

function OpenDialog({ onClose, onDone }: { onClose: () => void; onDone: (id: string) => void }) {
  const enums = useEnums();
  const [x, setX] = useState<OpenForm>({ kind: 'ACCESS', reference: '', name: '', phone: '', email: '' });
  const set = (patch: Partial<OpenForm>) => setX((was) => ({ ...was, ...patch }));
  const o = p.requests.open;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={o.title} description={o.note} path="/v1/personal-data-requests" submitLabel={o.button} body={() => openBody(x)} keptAs={keptRequest}
      onDone={(a) => onDone((a.data as DataRequest | undefined)?.request_id ?? '')}>
      <SelectField label={o.kind} value={x.kind} onChange={(v) => set({ kind: v })} options={enums.options('privacy.request.kind')} />
      <TextField label={o.reference} hint={o.referenceHint} value={x.reference} onChange={(v) => set({ reference: v })} required maxLength={100} />
      <TextField label={o.name} value={x.name} onChange={(v) => set({ name: v })} maxLength={200} />
      <TextField label={o.phone} hint={o.phoneHint} value={x.phone} onChange={(v) => set({ phone: v })} maxLength={40} />
      <TextField label={o.email} value={x.email} onChange={(v) => set({ email: v })} maxLength={200} />
    </CommandDialog>
  );
}
