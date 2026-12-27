import { useId, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker } from '@tanstack/react-router';
import { Button, Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing } from '../../components/Fields';
import { Facts, Notice } from '../../components/DetailPage';
import { Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { ListLayout, PartyField } from '../../components/Lists';

// The carriers' connections (验收标准_阶段11_界面.md 二十六 12): a carrier and a format with its own key. The key is in the answer
// of the command that made it and nowhere else: it is held by the open dialog alone, shown once, and gone when the person says
// it is saved; never in the address, the browser's storage, a log or the query cache.

const t = zhCN.inbound.connections;
const k = zhCN.inbound.key;
export type Connection = components['schemas']['bootstrap.InboundConnection'];
type Keyed = components['schemas']['bootstrap.InboundConnectionKey'];

export const connectionsQuery = { queryKey: ['inbound-connections'], queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Connection[] }>('/v1/inbound-connections', signal)).data.items ?? [] };

type Doing = { create: true } | { stop: Connection } | { start: Connection } | { rotate: Connection };

export function ConnectionsPage() {
  const allowed = useCan();
  return allowed('org:Read') ? <Connections /> : <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
}

function Connections() {
  const allowed = useCan();
  const enums = useEnums();
  const qc = useQueryClient();
  const list = useQuery(connectionsQuery);
  const [doing, setDoing] = useState<Doing | null>(null);
  const [shown, setShown] = useState<{ id: string; key: string } | null>(null);
  const [notice, setNotice] = useState('');
  const manage = allowed('org:ManageInboundConnections');
  const rows = list.data ?? [];
  const refresh = () => void qc.invalidateQueries({ queryKey: connectionsQuery.queryKey });
  const start = (d: Doing) => { setNotice(''); setDoing(d); };
  const done = (text: string) => { refresh(); setNotice(text); setDoing(null); };
  // the key goes from the answer to the dialog that shows it; an answer to the same command sent again has none
  const keyed = (a: Answer<unknown>) => {
    const { connection_id: id = '', key } = (a.data ?? {}) as Keyed;
    done(key ? '' : t.noKey(id));
    if (key) setShown({ id, key });
  };
  const state = (x: Connection) => (x.active ? t.active : t.stopped);
  const columns: Column<Connection>[] = [
    { id: 'name', header: t.cols.name, accessorFn: (x) => x.name ?? '' },
    { id: 'id', header: t.cols.id, accessorFn: (x) => x.connection_id ?? '', cell: (c) => <span className="break-all font-mono text-[13px]">{c.row.original.connection_id}</span> },
    { id: 'format', header: t.cols.format, accessorFn: (x) => enums.name('inbound.format', x.format) },
    { id: 'carrier', header: t.cols.carrier, accessorFn: (x) => x.carrier_party_id ?? '', cell: (c) => <Link to="/parties/$id" params={{ id: c.row.original.carrier_party_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.carrier_party_id}</Link> },
    { id: 'state', header: t.cols.state, accessorFn: state, cell: (c) => <Tag tone={c.row.original.active ? 'info' : 'neutral'}>{state(c.row.original)}</Tag> },
    { id: 'created', header: t.cols.created, accessorFn: (x) => x.created_at ?? '', cell: (c) => <span>{who(c.row.original.created_by)} · <DateTime at={c.row.original.created_at} /></span> },
    { id: 'changed', header: t.cols.changed, accessorFn: (x) => x.changed_at ?? '', cell: (c) => <span>{who(c.row.original.changed_by)} · <DateTime at={c.row.original.changed_at} /></span> },
    { id: 'ops', header: t.cols.ops, enableSorting: false, accessorFn: () => '', cell: (c) => {
      const x = c.row.original;
      const name = x.name ?? '';
      const button = (label: string, of: string, d: Doing) => <Button variant="outline" className="text-[13px]" aria-label={of} onClick={() => start(d)}>{label}</Button>;
      return (
        <div className="flex flex-wrap items-center gap-1">
          {allowed('evt:Read') && <Link to="/inbound-messages" search={{ connection: x.connection_id, status: 'ALL' } as Record<string, unknown>} aria-label={t.messagesOf(name)} className="text-[13px] text-idpxyz-accent underline">{t.messages}</Link>}
          {manage && (x.active ? button(t.stop, t.stopOf(name), { stop: x }) : button(t.start, t.startOf(name), { start: x }))}
          {manage && button(t.rotate, t.rotateOf(name), { rotate: x })}
        </div>
      );
    } },
  ];
  const current = (x: Connection) => rows.find((r) => r.connection_id === x.connection_id) ?? x;
  const path = (x: Connection, what: string) => `/v1/inbound-connections/${encodeURIComponent(x.connection_id ?? '')}/${what}`;
  const change = (x: Connection, what: string, title: string, note: string, submit: string, onDone: (a: Answer<unknown>) => void) => (
    <CommandDialog open onOpenChange={(v) => { if (!v) { setDoing(null); refresh(); } }} title={title} description={note} path={path(x, what)} revision={current(x).revision} submitLabel={submit}
      body={() => ({})} onDone={onDone} onReload={refresh}><></></CommandDialog>
  );
  // the dialogs stand beside the list, which shows a problem in its place when its re-read fails: the key stays in sight
  return (
    <>
      <ListLayout title={t.title} state={list} filters={null} actions={manage && list.data && <Button variant="outline" className="h-9 text-[14px]" onClick={() => start({ create: true })}>{t.create}</Button>}>
        <Notice>{notice}</Notice>
        <p className="mb-2 text-[13px] text-idpxyz-textMuted">{t.note}</p>
        {rows.length === 0 ? <p>{t.none}</p> : <DataTable caption={t.title} columns={columns} rows={rows} rowKey={(x) => x.connection_id ?? ''} widthsKey="inbound-connections" />}
      </ListLayout>
      {doing && 'create' in doing && <CreateDialog onClose={() => { setDoing(null); refresh(); }} onDone={keyed} />}
      {doing && 'stop' in doing && change(doing.stop, 'stop', t.stopOf(doing.stop.name ?? ''), t.stopNote, t.stop, () => done(t.stopped_))}
      {doing && 'start' in doing && change(doing.start, 'start', t.startOf(doing.start.name ?? ''), t.startNote, t.start, () => done(t.started))}
      {doing && 'rotate' in doing && change(doing.rotate, 'rotate-key', t.rotateOf(doing.rotate.name ?? ''), t.rotateNote, t.rotate, keyed)}
      {shown && <KeyDialog id={shown.id} secret={shown.key} onClose={() => setShown(null)} />}
    </>
  );
}

function CreateDialog({ onClose, onDone }: { onClose: () => void; onDone: (a: Answer<unknown>) => void }) {
  const enums = useEnums();
  const [x, setX] = useState({ name: '', format: '', carrier: '' });
  const set = (patch: Partial<typeof x>) => setX((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={t.create} description={t.createNote} path="/v1/inbound-connections" submitLabel={t.create} onDone={onDone}
      body={() => missing([[t.name, x.name], [t.format, x.format], [t.carrier, x.carrier]]) ?? { name: x.name.trim(), format: x.format, carrier_party_id: x.carrier }}>
      <TextField label={t.name} hint={t.nameHint} value={x.name} onChange={(v) => set({ name: v })} required maxLength={100} />
      <SelectField label={t.format} value={x.format} onChange={(v) => set({ format: v })} empty="" options={enums.options('inbound.format')} />
      <PartyField label={t.carrier} role="CARRIER" value={x.carrier} onChange={(v) => set({ carrier: v })} />
    </CommandDialog>
  );
}

/** The key, once: the dialog closes, and the page is left (the browser's Back too), only after the person says it is saved;
 * the sign-in's own way out is not held back. */
function KeyDialog({ id, secret, onClose }: { id: string; secret: string; onClose: () => void }) {
  const [saved, setSaved] = useState(false);
  const [copied, setCopied] = useState('');
  const keyId = useId();
  const [held, setHeld] = useState(false); // leaving was held back
  useBlocker({
    shouldBlockFn: ({ current, next }) => {
      const hold = !saved && next.pathname !== current.pathname && next.pathname !== '/login';
      if (hold) setHeld(true);
      return hold;
    },
    enableBeforeUnload: () => !saved,
  });
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(secret);
      setCopied(k.copied);
    } catch {
      setCopied(k.copyFailed);
    }
  };
  return (
    <Dialog open onOpenChange={(v) => { if (!v && saved) onClose(); }}>
      <DialogContent size="lg" aria-describedby={undefined}>
        <DialogHeader><DialogTitle className="text-[16px]">{k.title}</DialogTitle></DialogHeader>
        <DialogBody className="flex flex-col gap-3 px-5 py-4 text-[14px] max-h-[70vh] overflow-y-auto">
          <p role="alert" className="rounded border border-amber-300 bg-amber-50 px-3 py-2 text-amber-900">{k.once}</p>
          {held && !saved && <p role="alert" className="text-red-800">{k.held}</p>}
          <Facts rows={[
            [k.id, <code key="id" className="font-mono text-[13px]">{id}</code>],
            [k.key, <code key="key" id={keyId} className="select-all font-mono text-[13px]">{secret}</code>],
            [k.address, <code key="address" className="font-mono text-[13px]">{`POST /v1/inbound/${id}/messages`}</code>],
          ]} />
          <div className="flex items-center gap-2">
            <Button variant="outline" className="text-[14px]" onClick={() => void copy()}>{k.copy}</Button>
            {copied && <span role="status">{copied}</span>}
          </div>
          <div>
            <p className="font-medium">{k.how}</p>
            <ul className="list-disc pl-5 text-[13px]">{k.headers.map((h) => <li key={h}>{h}</li>)}</ul>
          </div>
          <label className="flex items-start gap-2"><input type="checkbox" className="mt-1" checked={saved} onChange={(e) => setSaved(e.target.checked)} />{k.saved}</label>
        </DialogBody>
        <DialogFooter className="flex justify-end gap-2 px-5 py-3 border-t border-idpxyz-border">
          <Button variant="outline" className="text-[14px]" disabled={!saved} onClick={onClose}>{k.close}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
