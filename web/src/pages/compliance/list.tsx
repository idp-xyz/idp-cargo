import { useId, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DetailPage, Facts, Notice } from '../../components/DetailPage';
import { Field } from '../../components/Fields';
import { FilterForm, FilterSelect, FilterText, usePaged } from '../../components/Lists';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { ImportDialog } from './import';
import { readList } from './list-file';
import { enc, link, listQuery, refreshScreening, type ScreeningList } from './shared';
import { versionIn } from './screening';

// One screening list (验收标准_阶段11_界面.md 二十七 3): its versions with where each was taken from and its file's SHA-256, the
// next version imported, and the one waiting made active by another compliance person than who imported it: they check its
// entries, as CUS keeps them, against the source, and the file against the version's digest (V2.196's review, M3).

const l = zhCN.screening.list;
type Version = NonNullable<ScreeningList['versions']>[number];
type Entry = NonNullable<components['schemas']['cus.ScreeningListEntries']['items']>[number];

export function ScreeningListPage() {
  const { id } = useParams({ strict: false }) as { id: string };
  const allowed = useCan();
  if (!allowed('cus:ReadScreening')) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <OneList key={id} id={id} />;
}

function OneList({ id }: { id: string }) {
  const allowed = useCan();
  const me = useActor();
  const enums = useEnums();
  const qc = useQueryClient();
  const q = useQuery(listQuery(id));
  const [doing, setDoing] = useState<null | 'import' | Version>(null);
  const [notice, setNotice] = useState('');
  const [tab, setTab] = useState('versions');
  const [seen, setSeen] = useState<number>();
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data;
  const waiting = versionIn(x, 'IMPORTED');
  const show = (d: 'import' | Version) => { setNotice(''); setDoing(d); };
  const done = (text: string) => { setDoing(null); setNotice(text); refreshScreening(qc); };
  const web = (url?: string) => (/^https?:\/\//.test(url ?? '') ? <a href={url} target="_blank" rel="noreferrer noopener" className={`${link} break-all`}>{url}</a> : url);
  const whoWhen = (by?: string, at?: string) => (isSet(at) ? <span>{who(by)} · <DateTime at={at} /></span> : null);
  return (
    <>
      <DetailPage back={{ to: '/screening', label: zhCN.screening.title }} title={x.title ?? id}
        actions={allowed('cus:ImportScreeningList') && !waiting && <Button variant="outline" className="text-[14px]" onClick={() => show('import')}>{zhCN.screening.lists.importNext}</Button>}
        tab={tab} onTab={setTab}
        tabs={[{ id: 'versions', label: l.tabs, content: () => (
          <>
            <Notice>{notice}</Notice>
            <div className="mb-4">
              <Facts rows={[[l.facts.id, x.list_id], [l.facts.kind, enums.name('cus.screening.list_kind', x.kind)], [l.facts.holds, x.holds ? zhCN.screening.lists.holds : zhCN.screening.lists.hints]]} />
            </div>
            {waiting && <p role="status" className="mb-3">{waiting.imported_by === me && allowed('cus:VerifyScreeningList') ? l.own : l.waits}</p>}
            <DataTable<Version> caption={l.tabs} rows={[...(x.versions ?? [])].reverse()} rowKey={(v) => String(v.version)}
              columns={[
                { id: 'version', header: l.cols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
                { id: 'status', header: l.cols.status, accessorFn: (v) => enums.name('cus.screening.list_status', v.status), cell: (c) => <Tag tone={c.row.original.status === 'ACTIVE' ? 'info' : c.row.original.status === 'IMPORTED' ? 'warning' : 'neutral'}>{enums.name('cus.screening.list_status', c.row.original.status)}</Tag> },
                { id: 'entries', header: l.cols.entries, accessorFn: (v) => v.entries ?? 0, sortFn: 'basic' },
                { id: 'source', header: l.cols.source, accessorFn: (v) => v.source_url ?? '', cell: (c) => web(c.row.original.source_url) },
                { id: 'retrieved', header: l.cols.retrieved, accessorFn: (v) => v.retrieved_at ?? '', cell: (c) => <DateTime at={c.row.original.retrieved_at} /> },
                { id: 'sha', header: l.cols.sha, accessorFn: (v) => v.sha256 ?? '', cell: (c) => <span className="break-all font-mono text-[13px]">{c.row.original.sha256}</span> },
                { id: 'imported', header: l.cols.imported, accessorFn: (v) => v.imported_at ?? '', cell: (c) => whoWhen(c.row.original.imported_by, c.row.original.imported_at) },
                { id: 'verified', header: l.cols.verified, accessorFn: (v) => (isSet(v.verified_at) ? (v.verified_at ?? '') : ''), cell: (c) => whoWhen(c.row.original.verified_by, c.row.original.verified_at) },
                { id: 'ops', header: l.cols.ops, enableSorting: false, accessorFn: () => '', cell: (c) => {
                  const v = c.row.original;
                  return (
                    <span className="flex gap-2">
                      <Button variant="outline" className="text-[13px]" aria-label={l.entries.seeOf(v.version ?? 0)} onClick={() => { setSeen(v.version); setTab('entries'); }}>{l.entries.see}</Button>
                      {v.status === 'IMPORTED' && v.imported_by !== me && allowed('cus:VerifyScreeningList') && <Button variant="outline" className="text-[13px]" aria-label={l.verifyOf(v.version ?? 0)} onClick={() => show(v)}>{l.verify}</Button>}
                    </span>
                  );
                } },
              ]} />
          </>
        ) }, { id: 'entries', label: l.entriesTab, content: () => <Entries list={x} version={seen ?? (waiting ?? versionIn(x, 'ACTIVE') ?? (x.versions ?? []).at(-1))?.version ?? 0} onVersion={setSeen} /> }]} />
      {doing === 'import' && <ImportDialog list={x} onClose={() => setDoing(null)} onDone={(version) => done(zhCN.screening.import.done(version))} />}
      {doing && doing !== 'import' && <VerifyDialog id={id} v={doing} source={web(doing.source_url)} onClose={() => setDoing(null)} onDone={() => done(l.verified)} />}
    </>
  );
}

/** Makes a version active. The file it was imported from, when the person has it, is compared here: its digest and its
 * count; another file stops the dialog. */
function VerifyDialog({ id, v, source, onClose, onDone }: { id: string; v: Version; source: ReactNode; onClose: () => void; onDone: () => void }) {
  const fileId = useId();
  const choice = useRef(0);
  const [file, setFile] = useState<'reading' | 'same' | 'differs' | null>(null);
  const choose = async (chosen: File | undefined) => {
    const mine = ++choice.current;
    setFile(chosen ? 'reading' : null);
    if (!chosen) return;
    const read = await readList(chosen).catch(() => null);
    if (mine === choice.current) setFile(read && read.sha256 === v.sha256 && read.entries.length === v.entries ? 'same' : 'differs');
  };
  return (
    <CommandDialog open onOpenChange={(open) => { if (!open) onClose(); }} title={l.verifyOf(v.version ?? 0)} description={l.verifyNote} path={`/v1/screening-lists/${enc(id)}/versions/${v.version}/verify`} submitLabel={l.verify}
      body={() => (file === 'reading' ? zhCN.screening.import.reading : file === 'differs' ? l.differs : {})} onDone={onDone}>
      <Facts rows={[[l.cols.source, source], [l.cols.sha, <span key="sha" className="break-all font-mono text-[13px]">{v.sha256}</span>], [l.cols.entries, v.entries]]} />
      <Field label={l.check} hint={l.checkHint} id={fileId}>
        <input id={fileId} type="file" accept=".csv,text/csv" className="text-[14px]" aria-describedby={`${fileId}-hint`} onChange={(e) => void choose(e.target.files?.[0])} />
      </Field>
      {file === 'reading' && <p role="status">{zhCN.screening.import.reading}</p>}
      {file === 'same' && <p role="status" className="text-green-800">{l.same(v.entries ?? 0)}</p>}
      {file === 'differs' && <p role="alert" className="text-red-800">{l.differs}</p>}
    </CommandDialog>
  );
}

/** The entries of a version as CUS keeps them, a page at a time, narrowed to those that say a text. */
function Entries({ list, version, onVersion }: { list: ScreeningList; version: number; onVersion: (v: number) => void }) {
  const enums = useEnums();
  const [typed, setTyped] = useState('');
  const [text, setText] = useState('');
  const e = l.entries;
  const { q, rows, more } = usePaged<Entry>(`screening-entries ${list.list_id}/${version}`, `/v1/screening-lists/${enc(list.list_id ?? '')}/versions/${version}/entries`, { text });
  const joined = (xs?: readonly string[] | null) => (xs ?? []).join(zhCN.sep);
  return (
    <>
      <p className="mb-3 text-[13px] text-idpxyz-textMuted">{e.note}</p>
      <div className="mb-3 flex flex-wrap items-end gap-2">
        <FilterSelect label={e.version} value={String(version)} onChange={(v) => onVersion(Number(v))} any={null}
          options={[...(list.versions ?? [])].reverse().map((v) => ({ value: String(v.version), label: e.versionOf(v.version ?? 0, enums.name('cus.screening.list_status', v.status), v.entries ?? 0) }))} />
        <FilterForm onApply={() => setText(typed.trim())}><FilterText label={e.text} value={typed} onChange={setTyped} width="w-56" /></FilterForm>
      </div>
      {q.isPending ? <LoadingState title={zhCN.states.loading} /> : q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : rows.length === 0 ? <p>{e.none}</p> : (
        <DataTable<Entry> caption={l.entriesTab} rows={rows} rowKey={(r) => String(r.entry_no)} more={more} widthsKey="screening-entries"
          columns={[
            { id: 'no', header: e.cols.no, accessorFn: (r) => r.entry_no ?? 0, sortFn: 'basic' },
            { id: 'name', header: e.cols.name, accessorFn: (r) => r.name ?? '' },
            { id: 'aliases', header: e.cols.aliases, accessorFn: (r) => joined(r.aliases) },
            { id: 'identifiers', header: e.cols.identifiers, accessorFn: (r) => joined(r.identifiers) },
            { id: 'country', header: e.cols.country, accessorFn: (r) => r.country ?? '' },
            { id: 'raw', header: e.cols.raw, accessorFn: (r) => r.raw ?? '' },
          ]} />
      )}
    </>
  );
}
