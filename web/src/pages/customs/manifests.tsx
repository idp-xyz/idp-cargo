import { useState } from 'react';
import { useNavigate, useSearch } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityFilter, FilterSelect, FilterText, ListLayout, useEntityFilter, usePaged } from '../../components/Lists';
import { DocumentLink, ManifestLink, ShipmentLink, filingTone, isSet } from './shared';

// 分舱单台 (验收标准_阶段11_界面.md 二十三 12): the house manifests drafted from the house documents, what waits to be prepared and
// handed over first, with the time limit of each filing.

const m = zhCN.customs.manifests;
export type ManifestRow = components['schemas']['cus.HouseManifestSummary'];

export interface ManifestsSearch {
  entity?: string;
  filing?: string;
  show?: string; // UPDATE: what waits for the documents staff; RETURNED: what customs or the transmitter returned
  master?: string;
}

export function manifestsParams(s: ManifestsSearch, entity: string): Record<string, string> {
  return { filing_status: s.show === 'RETURNED' ? 'RETURNED' : (s.filing ?? ''), needs_update: s.show === 'UPDATE' ? 'true' : '', master_number: (s.master ?? '').trim(), legal_entity_id: entity };
}

type Limit = Pick<ManifestRow, 'deadline_at' | 'to_hand_over' | 'status' | 'filing_status' | 'no_deadline' | 'no_deadline_bookings' | 'deadline_no_later_than'>;

/** Whether the time limit of what is still to hand over has passed, or passes within a day: a filed manifest with a
 * change prepared too (V2.192's recheck, N5). One not known has passed once the latest it can be has (V2.201). */
export function deadlineState(x: Limit, now: Date): 'past' | 'soon' | '' {
  if (x.status === 'ENDED' || !x.to_hand_over) return '';
  if (!isSet(x.deadline_at)) return isSet(x.deadline_no_later_than) && new Date(x.deadline_no_later_than).getTime() < now.getTime() ? 'past' : '';
  const left = new Date(x.deadline_at).getTime() - now.getTime();
  return left < 0 ? 'past' : left < 24 * 3600_000 ? 'soon' : '';
}

/** Why there is no time limit (V2.201): the bookings without their CY cut-off, or the tenant's air figure not set. */
export function noDeadlineSays(x: Limit): string {
  return m.noLimit[x.no_deadline ?? '']?.((x.no_deadline_bookings ?? []).join(zhCN.sep)) ?? m.noDeadline;
}

/** The time limit as a cell of the list and of its file: its time, or why there is none. */
export function deadlineCell(x: Limit): string {
  return isSet(x.deadline_at) ? x.deadline_at : x.no_deadline ? noDeadlineSays(x) : '';
}

/** What the latest draft waits for: what it lacks, or to be prepared; at L0 nothing, somebody else files it. */
export function draftSays(x: Pick<ManifestRow, 'needs_update' | 'problems' | 'purpose' | 'level' | 'status'>): string[] {
  if (x.level === 'L0' && x.status !== 'ENDED') return [m.othersFile];
  if (!x.needs_update) return [];
  if (x.purpose === 'DELETE') return [m.deleting];
  return [(x.problems ?? 0) > 0 ? m.lacks(x.problems ?? 0) : m.ready];
}

export const manifestsCSVHeader = [m.cols.id, m.cols.house, m.cols.master, m.cols.shipment, m.cols.filing, m.cols.draft, m.cols.deadline, m.cols.receipts, m.cols.version, m.cols.level, m.cols.legalEntity, m.cols.created];
export function manifestsCSVCells(x: ManifestRow, name: (field: string, value?: string | null) => string): unknown[] {
  return [x.manifest_id, x.house_number, x.master_number, x.shipment_id, name('cus.manifest.filing', x.filing_status), draftSays(x).join(zhCN.sep), deadlineCell(x), x.receipts_to_check ?? 0, x.version, x.level, x.legal_entity_id, x.created_at];
}

export function Deadline({ x }: { x: Limit }) {
  const state = deadlineState(x, new Date(serverNow()));
  // what people can mend is told apart from what only waits; once customs accepted the filing nothing is due
  const mend = (x.no_deadline === 'NO_CY_CUT_OFF' || x.no_deadline === 'AIR_LIMIT_NOT_SET') && (x.to_hand_over || x.filing_status !== 'FILED');
  return (
    <span className="flex flex-wrap items-center gap-1">
      {isSet(x.deadline_at) ? <DateTime at={x.deadline_at} /> : mend ? <Tag tone="warning">{noDeadlineSays(x)}</Tag> : <span className="text-idpxyz-textMuted">{noDeadlineSays(x)}</span>}
      {state && <Tag tone={state === 'past' ? 'danger' : 'warning'}>{m[state]}</Tag>}
    </span>
  );
}

export function HouseManifestsPage() {
  const search = useSearch({ strict: false }) as ManifestsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const entity = useEntityFilter(search.entity);
  const [master, setMaster] = useState(search.master ?? '');
  const list = usePaged<ManifestRow>('cus-manifests', '/v1/house-manifest-summaries', manifestsParams(search, entity.value));
  const set = (patch: Partial<ManifestsSearch>) => void navigate({ to: '/house-manifests', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<ManifestRow>[] = [
    { id: 'house', header: m.cols.house, accessorFn: (x) => x.house_number ?? '', cell: (x) => <ManifestLink id={x.row.original.manifest_id} text={x.row.original.house_number} /> },
    { id: 'master', header: m.cols.master, accessorFn: (x) => x.master_number ?? '' },
    { id: 'shipment', header: m.cols.shipment, accessorFn: (x) => x.shipment_id ?? '', cell: (x) => <ShipmentLink id={x.row.original.shipment_id} /> },
    { id: 'filing', header: m.cols.filing, accessorFn: (x) => enums.name('cus.manifest.filing', x.filing_status), cell: (x) => <Tag tone={filingTone(x.row.original.filing_status)}>{enums.name('cus.manifest.filing', x.row.original.filing_status)}</Tag> },
    { id: 'draft', header: m.cols.draft, accessorFn: (x) => draftSays(x).join(zhCN.sep), cell: (x) => <span className="flex flex-wrap gap-1">{draftSays(x.row.original).map((s) => <Tag key={s} tone={s === m.othersFile ? 'neutral' : s === m.ready ? 'info' : 'warning'}>{s}</Tag>)}</span> },
    { id: 'deadline', header: m.cols.deadline, accessorFn: deadlineCell, cell: (x) => <Deadline x={x.row.original} /> },
    { id: 'receipts', header: m.cols.receipts, accessorFn: (x) => x.receipts_to_check ?? 0, sortFn: 'basic', cell: (x) => ((x.row.original.receipts_to_check ?? 0) > 0 ? <Tag tone="warning">{zhCN.customs.cases.toCheck(x.row.original.receipts_to_check ?? 0)}</Tag> : null) },
    { id: 'document', header: m.cols.document, accessorFn: (x) => x.document_id ?? '', cell: (x) => <DocumentLink id={x.row.original.document_id} /> },
    { id: 'created', header: m.cols.created, accessorFn: (x) => x.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
  ];
  return (
    <ListLayout title={m.title} state={list.q}
      filters={
        <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); set({ master: master.trim() }); }}>
          <FilterSelect label={m.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={m.all} options={[{ value: 'UPDATE', label: m.toUpdate }, { value: 'RETURNED', label: m.returned }]} />
          <FilterSelect label={m.cols.filing} value={search.filing ?? ''} onChange={(v) => set({ filing: v })} options={enums.options('cus.manifest.filing')} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={m.cols.master} value={master} onChange={setMaster} />
          <button type="submit" className="h-9 rounded border border-idpxyz-border bg-idpxyz-editor px-3">{zhCN.lists.filter}</button>
        </form>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{m.note}</p>
      <DataTable caption={m.title} columns={columns} rows={list.rows} rowKey={(x) => x.manifest_id ?? ''} more={list.more} widthsKey="cus-manifests"
        csv={{ name: `${m.title}.csv`, header: manifestsCSVHeader, cells: (x) => manifestsCSVCells(x, enums.name) }} />
    </ListLayout>
  );
}
