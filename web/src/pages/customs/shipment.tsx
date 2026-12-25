import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { getJSON } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { OpenCaseDialog, waiting, type CaseRow } from './cases';
import { Deadline, deadlineState, draftSays, type ManifestRow } from './manifests';
import { ReconcileDialog } from './manifest';
import { OpenReleaseDialog } from './release';
import type { ReleaseRow } from './releases';
import { CaseLink, DocumentLink, ManifestLink, Notice, ReleaseLink, ShipmentLink, caseTone, filingTone, phaseTone, refreshCustoms } from './shared';

// 报关和放货 on the pages of a shipment, a house document and a consolidation (验收标准_阶段11_界面.md 二十三 16): where the
// customs case, the house manifests and the release cases stand, by the same lists as their desks, and the way to them.

const c = zhCN.customs;

/** The shipments in the lists' own portions: a list takes at most 100 at a time. */
export function portions(ids: readonly string[], size = 100): string[][] {
  const out: string[][] = [];
  for (let i = 0; i < ids.length; i += size) out.push(ids.slice(i, i + size));
  return out;
}

/** Everything a list says of the shipments, page after page: what these pages show is complete, or a problem. */
async function allOf<T>(path: string, shipments: readonly string[], signal: AbortSignal): Promise<T[]> {
  const out: T[] = [];
  for (const ids of portions(shipments)) {
    let after = '';
    do {
      const qs = new URLSearchParams({ limit: '200', shipment_ids: ids.join(',') });
      if (after) qs.set('after', after);
      const page = (await getJSON<{ items?: T[]; next?: string }>(`${path}?${qs}`, signal)).data;
      out.push(...(page.items ?? []));
      after = page.next ?? '';
    } while (after);
  }
  return out;
}

const casesOf = (ids: readonly string[]) => ({ queryKey: ['cus-cases', 'of', ids], queryFn: ({ signal }: { signal: AbortSignal }) => allOf<CaseRow>('/v1/customs-case-summaries', ids, signal) });
const manifestsOf = (ids: readonly string[]) => ({ queryKey: ['cus-manifests', 'of', ids], queryFn: ({ signal }: { signal: AbortSignal }) => allOf<ManifestRow>('/v1/house-manifest-summaries', ids, signal) });
const releasesOf = (ids: readonly string[]) => ({ queryKey: ['doc-releases', 'of', ids], queryFn: ({ signal }: { signal: AbortSignal }) => allOf<ReleaseRow>('/v1/cargo-release-summaries', ids, signal) });

/** The case that counts of a shipment's: the one not cancelled. */
export function liveCase(rows: readonly CaseRow[]): CaseRow | undefined {
  return rows.find((r) => r.status !== 'CANCELLED');
}
/** The release cases that count of a shipment's: each still open (a shipment's documents have one each), else the closed. */
export function releasesShown(rows: readonly ReleaseRow[]): readonly ReleaseRow[] {
  const open = rows.filter((r) => r.phase !== 'CLOSED');
  return open.length > 0 ? open : rows;
}

function ManifestsTable({ rows, caption }: { rows: ManifestRow[]; caption: string }) {
  const enums = useEnums();
  const m = c.manifests;
  return (
    <DataTable<ManifestRow> caption={caption} rows={rows} rowKey={(x) => x.manifest_id ?? ''}
      columns={[
        { id: 'house', header: m.cols.house, accessorFn: (x) => x.house_number ?? '', cell: (v) => <ManifestLink id={v.row.original.manifest_id} text={v.row.original.house_number} /> },
        { id: 'master', header: m.cols.master, accessorFn: (x) => x.master_number ?? '' },
        { id: 'filing', header: m.cols.filing, accessorFn: (x) => enums.name('cus.manifest.filing', x.filing_status), cell: (v) => <Tag tone={filingTone(v.row.original.filing_status)}>{enums.name('cus.manifest.filing', v.row.original.filing_status)}</Tag> },
        { id: 'draft', header: m.cols.draft, accessorFn: (x) => draftSays(x).join(zhCN.sep) },
        { id: 'deadline', header: m.cols.deadline, accessorFn: (x) => x.deadline_at ?? '', cell: (v) => <Deadline x={v.row.original} /> },
      ]} />
  );
}

function ReleasesTable({ rows, caption }: { rows: ReleaseRow[]; caption: string }) {
  const enums = useEnums();
  const g = c.releases;
  return (
    <DataTable<ReleaseRow> caption={caption} rows={rows} rowKey={(x) => x.case_id ?? ''}
      columns={[
        { id: 'id', header: g.cols.id, accessorFn: (x) => x.case_id ?? '', cell: (v) => <ReleaseLink id={v.row.original.case_id} /> },
        { id: 'document', header: g.cols.document, accessorFn: (x) => x.document_number || (x.document_id ?? ''), cell: (v) => <DocumentLink id={v.row.original.document_id} text={v.row.original.document_number} /> },
        { id: 'phase', header: g.cols.phase, accessorFn: (x) => enums.name('doc.cargo_release.phase', x.phase), cell: (v) => <Tag tone={phaseTone(v.row.original.phase)}>{enums.name('doc.cargo_release.phase', v.row.original.phase)}</Tag> },
        { id: 'agent', header: g.cols.agent, accessorFn: (x) => x.agent_party_id ?? '' },
      ]} />
  );
}

/** A query's rows shown, or that it is being read, or its problem. */
function Read<T>({ q, children }: { q: { isPending: boolean; isError: boolean; error: unknown; data?: T; refetch: () => unknown }; children: (data: T) => ReactNode }) {
  if (q.isError) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  if (q.isPending || q.data === undefined) return <LoadingState title={zhCN.states.loading} />;
  return <>{children(q.data)}</>;
}

export function ShipmentCustoms({ id, entity, orders, live }: { id: string; entity: string; orders: string[]; live: boolean }) {
  const enums = useEnums();
  const allowed = useCan();
  const [opening, setOpening] = useState(false);
  const customs = allowed('cus:Read');
  const documents = allowed('doc:Read');
  const cases = useQuery({ ...casesOf([id]), enabled: customs });
  const manifests = useQuery({ ...manifestsOf([id]), enabled: customs });
  const releases = useQuery({ ...releasesOf([id]), enabled: documents });
  const k = c.cases;
  const mine = liveCase(cases.data ?? []);
  return (
    <>
      {customs && (
        <Section title={c.shipment.caseTitle} actions={live && cases.isSuccess && !mine && allowed('cus:OpenCustomsCase') && <Button variant="outline" className="text-[14px]" onClick={() => setOpening(true)}>{k.open}</Button>}>
          <Read q={cases}>{() => (mine ? (
            <Facts rows={[
              [k.cols.id, <CaseLink key="c" id={mine.case_id} />],
              [k.cols.state, <span key="s" className="flex flex-wrap gap-1"><Tag tone={caseTone(mine.status)}>{enums.name('cus.case.status', mine.status)}</Tag>{mine.held && <Tag tone="danger">{k.heldTag}</Tag>}{waiting(mine).map((w) => <Tag key={w} tone="warning">{w}</Tag>)}</span>],
              [k.cols.release, enums.name('cus.release.status', mine.release_status)],
              [k.cols.filer, enums.name('cus.case.filer', mine.filer)],
              ...(mine.broker_party_id ? [[k.cols.broker, mine.broker_party_id] as [string, string]] : []),
            ]} />
          ) : <p className="text-idpxyz-textMuted">{k.noCase}</p>)}</Read>
        </Section>
      )}
      {customs && <Section title={c.shipment.manifests}><Read q={manifests}>{(rows) => (rows.length > 0 ? <ManifestsTable caption={c.shipment.manifests} rows={rows} /> : <p className="text-idpxyz-textMuted">{c.manifests.none}</p>)}</Read></Section>}
      {documents && <Section title={c.shipment.releases}><Read q={releases}>{(rows) => (rows.length > 0 ? <ReleasesTable caption={c.shipment.releases} rows={rows} /> : <p className="text-idpxyz-textMuted">{c.shipment.noRelease}</p>)}</Read></Section>}
      {opening && <OpenCaseDialog shipment={id} entity={entity} orders={orders} onClose={() => setOpening(false)} />}
    </>
  );
}

/** A house document's manifests and release case, on its page: a case is opened once the document is issued. */
export function DocumentCustoms({ document, shipment, issued }: { document: string; shipment: string; issued: boolean }) {
  const allowed = useCan();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [dialog, setDialog] = useState<null | 'open' | 'reconcile'>(null);
  const [notice, setNotice] = useState(false);
  const customs = allowed('cus:Read');
  const manifests = useQuery({ ...manifestsOf([shipment]), enabled: customs && !!shipment });
  const releases = useQuery({ ...releasesOf([shipment]), enabled: !!shipment });
  const ofThis = (releases.data ?? []).filter((r) => r.document_id === document);
  return (
    <>
      <Section title={c.shipment.releases} actions={issued && releases.isSuccess && !ofThis.some((r) => r.phase !== 'CLOSED') && allowed('doc:OpenCargoRelease') && <Button variant="outline" className="text-[14px]" onClick={() => setDialog('open')}>{c.releases.open}</Button>}>
        <Read q={releases}>{() => (ofThis.length > 0 ? <ReleasesTable caption={c.shipment.releases} rows={ofThis} /> : <p className="text-idpxyz-textMuted">{issued ? c.releases.none : c.shipment.issueFirst}</p>)}</Read>
      </Section>
      {customs && (
        <Section title={c.shipment.manifests} actions={issued && allowed('cus:ReconcileHouseManifests') && <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(false); setDialog('reconcile'); }}>{c.manifests.reconcile}</Button>}>
          {notice && <Notice>{c.manifests.reconciled}</Notice>}
          <Read q={manifests}>{(rows) => {
            const mine = rows.filter((r) => r.document_id === document);
            return mine.length > 0 ? <ManifestsTable caption={c.shipment.manifests} rows={mine} /> : <p className="text-idpxyz-textMuted">{c.manifests.none}</p>;
          }}</Read>
        </Section>
      )}
      {dialog === 'open' && <OpenReleaseDialog document={document} onClose={() => setDialog(null)} onDone={(id) => { refreshCustoms(qc); void navigate({ to: '/cargo-releases/$id', params: { id } }); }} />}
      {dialog === 'reconcile' && <ReconcileDialog document={document} onClose={() => setDialog(null)} onDone={() => { setDialog(null); setNotice(true); refreshCustoms(qc); }} />}
    </>
  );
}

/** Each house of a consolidation: its customs case, its manifests and its release, read only. */
export function ConsolidationCustoms({ shipments }: { shipments: string[] }) {
  const enums = useEnums();
  const allowed = useCan();
  const customs = allowed('cus:Read');
  const documents = allowed('doc:Read');
  const some = shipments.length > 0;
  const cases = useQuery({ ...casesOf(shipments), enabled: customs && some });
  const manifests = useQuery({ ...manifestsOf(shipments), enabled: customs && some });
  const releases = useQuery({ ...releasesOf(shipments), enabled: documents && some });
  const k = c.consolidation;
  if (!customs && !documents) return null;
  const failed = [cases, manifests, releases].find((q) => q.isError);
  const reading = some && ((customs && (cases.isPending || manifests.isPending)) || (documents && releases.isPending));
  const now = new Date(serverNow());
  const muted = (text: string) => <span className="text-idpxyz-textMuted">{text}</span>;
  return (
    <Section title={k.title}>
      {failed ? <ProblemView error={failed.error} onRetry={() => void failed.refetch()} /> : reading ? <LoadingState title={zhCN.states.loading} /> : !some ? <p className="text-idpxyz-textMuted">{k.noHouses}</p> : (
        <DataTable<{ id: string }> caption={k.title} rows={shipments.map((id) => ({ id }))} rowKey={(r) => r.id}
          columns={[
            { id: 'shipment', header: k.cols.shipment, accessorFn: (r) => r.id, cell: (v) => <ShipmentLink id={v.row.original.id} tab="customs" /> },
            ...(customs ? [
              { id: 'customs', header: k.cols.customs, enableSorting: false, accessorFn: () => '', cell: (v: { row: { original: { id: string } } }) => {
                const x = liveCase((cases.data ?? []).filter((r) => r.shipment_id === v.row.original.id));
                return x ? <span className="flex flex-wrap gap-1"><CaseLink id={x.case_id} text={enums.name('cus.case.status', x.status)} />{x.held && <Tag tone="danger">{c.cases.heldTag}</Tag>}{waiting(x).map((w) => <Tag key={w} tone="warning">{w}</Tag>)}</span> : muted(k.noCase);
              } },
              { id: 'manifest', header: k.cols.manifest, enableSorting: false, accessorFn: () => '', cell: (v: { row: { original: { id: string } } }) => {
                const mine = (manifests.data ?? []).filter((r) => r.shipment_id === v.row.original.id && r.status !== 'ENDED');
                return mine.length === 0 ? muted(k.noManifest) : <span className="flex flex-col items-start gap-1">{mine.map((x) => {
                  const due = deadlineState(x, now);
                  return <span key={x.manifest_id} className="flex flex-wrap gap-1"><ManifestLink id={x.manifest_id} text={`${x.house_number} ${enums.name('cus.manifest.filing', x.filing_status)}`} />{x.needs_update && <Tag tone="warning">{c.manifests.needsUpdate}</Tag>}{due && <Tag tone={due === 'past' ? 'danger' : 'warning'}>{c.manifests[due]}</Tag>}</span>;
                })}</span>;
              } },
            ] : []),
            ...(documents ? [{ id: 'release', header: k.cols.cargoRelease, enableSorting: false, accessorFn: () => '', cell: (v: { row: { original: { id: string } } }) => {
              const mine = releasesShown((releases.data ?? []).filter((r) => r.shipment_id === v.row.original.id));
              return mine.length === 0 ? muted(k.noRelease) : <span className="flex flex-col items-start gap-1">{mine.map((x) => <ReleaseLink key={x.case_id} id={x.case_id} text={[x.document_number, enums.name('doc.cargo_release.phase', x.phase)].filter(Boolean).join(' ')} />)}</span>;
            } }] : []),
          ]} />
      )}
    </Section>
  );
}
