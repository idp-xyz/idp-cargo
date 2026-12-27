import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { notRead, requestNote } from '../../i18n/compliance';
import { download, toCSV } from '../../lib/csv';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, missing } from '../../components/Fields';
import { DetailPage, Facts, Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { requestTone } from './requests';
import { enc, link, refreshPrivacy, type DataRequest, type Hit } from './shared';

// One personal data request (验收标准_阶段11_界面.md 二十七 8): where the person was found, by place and never by value; the
// copy of the places checked as theirs, shown once from this page's own state and kept nowhere (not in the address, the
// storage or the query cache); what was done, noted; and its end.

const r = zhCN.privacy.request;
type Copy = components['schemas']['bootstrap.PersonalDataCopy'];
type Doing = 'copy' | 'note' | 'close';

export function PersonalDataRequestPage() {
  const { id } = useParams({ strict: false }) as { id: string };
  const allowed = useCan();
  if (!allowed('org:HandlePersonalDataRequests')) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <OneRequest key={id} id={id} />;
}

function OneRequest({ id }: { id: string }) {
  const enums = useEnums();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['personal-data', 'request', id], queryFn: async ({ signal }) => (await getJSON<DataRequest>(`/v1/personal-data-requests/${enc(id)}`, signal)).data });
  const [doing, setDoing] = useState<Doing | null>(null);
  const [notice, setNotice] = useState('');
  const [chosen, setChosen] = useState<readonly number[]>([]);
  const [copy, setCopy] = useState<Copy | null>(null);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data;
  const closed = x.status === 'CLOSED';
  const start = (d: Doing) => { setNotice(''); setDoing(d); };
  const done = (what: Doing) => { setDoing(null); setNotice(r.done[what]); refreshPrivacy(qc); };
  const button = (d: Doing, label: string) => <Button variant="outline" className="text-[14px]" onClick={() => start(d)}>{label}</Button>;
  const choose = (no: number, yes: boolean) => setChosen((was) => (yes ? [...was, no].sort((a, b) => a - b) : was.filter((n) => n !== no)));
  const places = () => (
    <>
      <Notice>{notice}</Notice>
      <p role="status" className="mb-3">{r.next[closed ? 'CLOSED' : (x.kind ?? '')]}</p>
      {(x.incomplete ?? []).length > 0 && <p role="alert" className="mb-3 rounded border border-amber-300 bg-amber-50 px-3 py-2 text-amber-900">{r.incomplete((x.incomplete ?? []).map((c) => zhCN.privacy.contexts[c] ?? c).join(zhCN.sep))}</p>}
      {copy && <CopyView id={id} copy={copy} onClose={() => { setCopy(null); setNotice(''); }} />}
      <div className="mb-6">
        <Facts rows={[
          [r.facts.kind, enums.name('privacy.request.kind', x.kind)],
          [r.facts.reference, x.requester_reference],
          [r.facts.lookedFor, (x.looked_for ?? []).map((f) => r.values[f] ?? f).join(zhCN.sep)],
          [r.facts.opened, <span key="opened">{who(x.opened_by)} · <DateTime at={x.opened_at} /></span>],
          ...(isSet(x.closed_at) ? [[r.facts.closed, <span key="closed">{who(x.closed_by)} · <DateTime at={x.closed_at} /></span>], [r.facts.outcome, x.outcome]] as Array<[string, string | undefined]> : []),
        ]} />
      </div>
      <Section title={r.placesTitle}>{(x.hits ?? []).length === 0 ? <p>{r.nothing}</p> : <Places x={x} chosen={chosen} onChoose={closed ? undefined : choose} />}</Section>
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/personal-data-requests', label: zhCN.privacy.title }} title={r.title(x.requester_reference ?? id)} subtitle={id}
        status={<Tag tone={requestTone(x.status)}>{enums.name('privacy.request.status', x.status)}</Tag>}
        actions={!closed && <>
          {(x.hits ?? []).length > 0 && button('copy', r.copy.button)}
          {button('note', r.notes.button)}
          {button('close', r.close.button)}
        </>}
        tabs={[{ id: 'places', label: r.tabs.places, content: places }, { id: 'log', label: r.tabs.log, content: () => <Log x={x} /> }]} />
      {doing === 'copy' && <CopyDialog x={x} chosen={chosen} onClose={() => setDoing(null)} onDone={(c) => { setCopy(c); done('copy'); }} />}
      {doing === 'note' && <TextDialog key="note" id={id} what="note" onClose={() => setDoing(null)} onDone={() => done('note')} />}
      {doing === 'close' && <TextDialog key="close" id={id} what="close" warn={x.kind === 'ACCESS' && x.status === 'OPEN' && (x.hits ?? []).length > 0 ? r.close.unanswered : ''} onClose={() => setDoing(null)} onDone={() => { setCopy(null); done('close'); }} />}
    </>
  );
}

/** A place in words: the party's contact, the order's by its role, the container's signatory, the dispatch. */
export function placeText(h: Hit, roleName: (role: string) => string): string {
  const place = r.places[h.kind ?? ''];
  return place ? place(h.subject ?? '', h.kind === 'ORDER_CONTACT' ? roleName(h.item ?? '') : (h.item ?? '')) : [h.kind, h.subject, h.item].filter(Boolean).join(' ');
}

const pageOf: Record<string, { to: string; tab?: string; perm: string }> = {
  PARTY_CONTACT: { to: '/parties/$id', tab: 'contacts', perm: 'org:Read' }, ORDER_CONTACT: { to: '/orders/$id', tab: 'parties', perm: 'com:Read' },
  VGM_SIGNATORY: { to: '/container-visits/$id', perm: 'sea:Read' }, DISPATCH_CONTACT: { to: '/dispatches/$id', perm: 'doc:Read' },
};

function Places({ x, chosen, onChoose }: { x: DataRequest; chosen: readonly number[]; onChoose?: (no: number, yes: boolean) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const text = (h: Hit) => placeText(h, (role) => enums.name('com.party.role', role));
  const toCheck = (h: Hit) => (x.to_check ?? []).includes(h.no ?? 0);
  return (
    <DataTable<Hit> caption={r.placesTitle} rows={x.hits ?? []} rowKey={(h) => String(h.no)}
      columns={[
        ...(onChoose ? [{ id: 'choose', header: r.cols.choose, enableSorting: false, accessorFn: () => '', cell: (c: { row: { original: Hit } }) => {
          const no = c.row.original.no ?? 0;
          return <input type="checkbox" aria-label={r.choose(no)} checked={chosen.includes(no)} onChange={(e) => onChoose(no, e.target.checked)} />;
        } }] : []),
        { id: 'no', header: r.cols.no, accessorFn: (h) => h.no ?? 0, sortFn: 'basic' },
        { id: 'where', header: r.cols.where, accessorFn: text, cell: (c) => {
          const h = c.row.original;
          const page = pageOf[h.kind ?? ''];
          return page && allowed(page.perm) ? <Link to={page.to} params={{ id: h.subject ?? '' }} search={(page.tab ? { tab: page.tab } : {}) as Record<string, unknown>} className={link}>{text(h)}</Link> : text(h);
        } },
        { id: 'matched', header: r.cols.matched, accessorFn: (h) => (h.matched ?? []).map((m) => r.values[m] ?? m).join(zhCN.sep) },
        { id: 'versions', header: r.cols.versions, accessorFn: (h) => (h.versions ?? []).join(zhCN.sep) },
        { id: 'check', header: r.cols.check, accessorFn: (h) => (toCheck(h) ? r.toCheck : ''), cell: (c) => (toCheck(c.row.original) ? <Tag tone="warning">{r.toCheck}</Tag> : null) },
      ]} />
  );
}

function Log({ x }: { x: DataRequest }) {
  const enums = useEnums();
  type Event = NonNullable<DataRequest['events']>[number];
  return (
    <DataTable<Event> caption={r.tabs.log} rows={x.events ?? []} rowKey={(e) => String(e.event_no)}
      columns={[
        { id: 'no', header: r.logCols.no, accessorFn: (e) => e.event_no ?? 0, sortFn: 'basic' },
        { id: 'kind', header: r.logCols.kind, accessorFn: (e) => enums.name('privacy.request.event', e.kind) },
        { id: 'note', header: r.logCols.note, accessorFn: (e) => (e.kind === 'OPENED' || e.kind === 'COPIED' ? requestNote(e.note) : (e.note ?? '')) },
        { id: 'by', header: r.logCols.by, accessorFn: (e) => who(e.actor_id) },
        { id: 'at', header: r.logCols.at, accessorFn: (e) => e.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
      ]} />
  );
}

/** The copy's body: the places the person was checked to be, those matched by a name or a phone alone said to be checked. */
export function copyBody(chosen: readonly number[], unchecked: readonly number[], sure: boolean): Record<string, unknown> | string {
  if (chosen.length === 0) return r.copy.none;
  return unchecked.length > 0 && !sure ? r.copy.sureNeeded : { hits: [...chosen] };
}

function CopyDialog({ x, chosen, onClose, onDone }: { x: DataRequest; chosen: readonly number[]; onClose: () => void; onDone: (c: Copy) => void }) {
  const [sure, setSure] = useState(false);
  const unchecked = chosen.filter((n) => (x.to_check ?? []).includes(n));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={r.copy.title} description={r.copy.note} path={`/v1/personal-data-requests/${enc(x.request_id ?? '')}/copy`} submitLabel={r.copy.button}
      body={() => copyBody(chosen, unchecked, sure)} onDone={(a) => onDone(a.data as Copy)}>
      <p role="status">{chosen.length ? r.copy.chosen(chosen.length) : r.copy.none}</p>
      {unchecked.length > 0 && (
        <>
          <p role="alert" className="text-amber-900">{r.copy.unchecked(unchecked.join(zhCN.sep))}</p>
          <label className="flex items-start gap-2"><input type="checkbox" className="mt-1" checked={sure} onChange={(e) => setSure(e.target.checked)} />{r.copy.sure}</label>
        </>
      )}
    </CommandDialog>
  );
}

/** A copy as rows: the place, the version, the item, its value; a place without values says why. */
export function copyRows(copy: Copy, where: (h: Hit) => string, valueOf: (item: string, v: unknown) => string): string[][] {
  return (copy.items ?? []).flatMap((i) => {
    const place = where(i.hit ?? {});
    const values = (i.versions ?? []).flatMap((v) => Object.entries(v.values ?? {}).map(([item, value]) => [place, r.copy.version(v.version ?? 0), r.values[item] ?? item, valueOf(item, value), ''])).filter((row) => row[3] !== '');
    return i.note ? [...values, [place, '', '', '', requestNote(i.note)]] : values;
  });
}

function CopyView({ id, copy, onClose }: { id: string; copy: Copy; onClose: () => void }) {
  const enums = useEnums();
  const text = (item: string, v: unknown): string => {
    if (Array.isArray(v)) return v.map((e) => enums.name('org.contact.purpose', String(e))).join(zhCN.sep);
    const word = String(v ?? '');
    if (item === 'status') return enums.name('org.entry.status', word);
    if (item === 'role') return enums.name('com.party.role', word);
    return item === 'source' ? (r.sources[word] ?? word) : word;
  };
  const errors = (copy.items ?? []).flatMap((i) => (notRead.test(i.note ?? '') ? [i.note!] : []));
  const rows = copyRows(copy, (h) => placeText(h, (role) => enums.name('com.party.role', role)), text);
  return (
    <Section title={r.copy.shown} actions={<>
      <Button variant="outline" className="text-[14px]" onClick={() => download(r.copy.file(id), toCSV(r.copy.columns, rows))}>{r.copy.download}</Button>
      <Button variant="outline" className="text-[14px]" onClick={onClose}>{r.copy.close}</Button>
    </>}>
      <p role="alert" className="rounded border border-amber-300 bg-amber-50 px-3 py-2 text-amber-900">{r.copy.once}</p>
      <DataTable<string[]> caption={r.copy.shown} rows={rows} rowKey={(_, i) => String(i)} columns={r.copy.columns.map((header, i) => ({ id: String(i), header, enableSorting: false, accessorFn: (row: string[]) => row[i] ?? '' }))} />
      {errors.length > 0 && (
        <details className="mt-2 text-[13px] text-idpxyz-textMuted">
          <summary className="cursor-pointer select-none">{zhCN.states.details}</summary>
          <ul className="font-mono break-all">{errors.map((e, i) => <li key={i}>{e}</li>)}</ul>
        </details>
      )}
    </Section>
  );
}

function TextDialog({ id, what, warn = '', onClose, onDone }: { id: string; what: 'note' | 'close'; warn?: string; onClose: () => void; onDone: () => void }) {
  const [text, setText] = useState('');
  const t = what === 'note' ? r.notes : r.close;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={t.title} description={t.note} path={`/v1/personal-data-requests/${enc(id)}/${what === 'note' ? 'notes' : 'close'}`} submitLabel={t.button}
      body={() => missing([[t.field, text]]) ?? (what === 'note' ? { note: text.trim() } : { outcome: text.trim() })} onDone={onDone}>
      {warn && <p role="alert" className="text-amber-900">{warn}</p>}
      <ReasonField label={t.field} hint={t.hint} value={text} onChange={setText} maxLength={500} />
    </CommandDialog>
  );
}
