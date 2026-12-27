import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DetailPage, Facts, Notice } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { ImportDialog } from './import';
import { enc, link, listQuery, refreshScreening, type ScreeningList } from './shared';
import { versionIn } from './screening';

// One screening list (验收标准_阶段11_界面.md 二十七 3): its versions with where each was taken from and its file's SHA-256, the
// next version imported, and the one waiting made active by another compliance person than who imported it.

const l = zhCN.screening.list;
type Version = NonNullable<ScreeningList['versions']>[number];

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
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data;
  const waiting = versionIn(x, 'IMPORTED');
  const show = (d: 'import' | Version) => { setNotice(''); setDoing(d); };
  const done = (text: string) => { setDoing(null); setNotice(text); refreshScreening(qc); };
  const web = (url?: string) => (/^https?:\/\//.test(url ?? '') ? <a href={url} target="_blank" rel="noreferrer noopener" className={`${link} break-all`}>{url}</a> : url);
  const who = (by?: string, at?: string) => (isSet(at) ? <span>{by} · <DateTime at={at} /></span> : null);
  return (
    <>
      <DetailPage back={{ to: '/screening', label: zhCN.screening.title }} title={x.title ?? id}
        actions={allowed('cus:ImportScreeningList') && !waiting && <Button variant="outline" className="text-[14px]" onClick={() => show('import')}>{zhCN.screening.lists.importNext}</Button>}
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
                { id: 'imported', header: l.cols.imported, accessorFn: (v) => v.imported_at ?? '', cell: (c) => who(c.row.original.imported_by, c.row.original.imported_at) },
                { id: 'verified', header: l.cols.verified, accessorFn: (v) => (isSet(v.verified_at) ? (v.verified_at ?? '') : ''), cell: (c) => who(c.row.original.verified_by, c.row.original.verified_at) },
                { id: 'ops', header: l.cols.ops, enableSorting: false, accessorFn: () => '', cell: (c) => {
                  const v = c.row.original;
                  return v.status === 'IMPORTED' && v.imported_by !== me && allowed('cus:VerifyScreeningList') ? <Button variant="outline" className="text-[13px]" aria-label={l.verifyOf(v.version ?? 0)} onClick={() => show(v)}>{l.verify}</Button> : null;
                } },
              ]} />
          </>
        ) }]} />
      {doing === 'import' && <ImportDialog list={x} onClose={() => setDoing(null)} onDone={(version) => done(zhCN.screening.import.done(version))} />}
      {doing && doing !== 'import' && (
        <CommandDialog open onOpenChange={(v) => { if (!v) setDoing(null); }} title={l.verifyOf(doing.version ?? 0)} description={l.verifyNote} path={`/v1/screening-lists/${enc(id)}/versions/${doing.version}/verify`} submitLabel={l.verify}
          body={() => ({})} onDone={() => done(l.verified)}>
          <Facts rows={[[l.cols.source, web(doing.source_url)], [l.cols.sha, <span key="sha" className="font-mono text-[13px]">{doing.sha256}</span>], [l.cols.entries, doing.entries]]} />
        </CommandDialog>
      )}
    </>
  );
}
