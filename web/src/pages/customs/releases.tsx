import { useNavigate, useSearch } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { useEnums } from '../../api/enums';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityFilter, FilterSelect, ListLayout, useEntityFilter, useParties, usePaged } from '../../components/Lists';
import { withValue } from '../finance/shared';
import { DocumentLink, ReleaseLink, ShipmentLink, isSet, phaseTone, type Tone } from './shared';

// 放货台 (验收标准_阶段11_界面.md 二十三 14): the cargo release cases with their phase as DOC works it out, the conditions of the
// latest check and what waits for somebody: an authorization whose conditions changed first.

const g = zhCN.customs.releases;
export type ReleaseRow = components['schemas']['doc.CargoReleaseSummary'];
export type Condition = components['schemas']['doc.ReleaseCondition'];

export interface ReleasesSearch {
  entity?: string;
  phase?: string;
  agent?: string;
}

export function releasesParams(s: ReleasesSearch, entity: string): Record<string, string> {
  return { phase: s.phase ?? '', agent_party_id: s.agent ?? '', legal_entity_id: entity };
}

export function conditionTone(result?: string): Tone {
  return result === 'PASSED' ? 'info' : result === 'FAILED' ? 'danger' : result === 'UNKNOWN' ? 'warning' : 'neutral';
}

/** The conditions that keep a case from being authorized: those that did not pass, and those not known. */
export function stopping(conditions?: readonly Condition[]): Condition[] {
  return (conditions ?? []).filter((c) => c.result === 'FAILED' || c.result === 'UNKNOWN');
}

export const releasesCSVHeader = [g.cols.id, g.cols.document, g.cols.shipment, g.cols.phase, g.cols.conditions, g.cols.kind, g.cols.type, g.cols.agent, g.cols.until, g.cols.reported, g.cols.legalEntity, g.cols.opened];
export function releasesCSVCells(x: ReleaseRow, name: (field: string, value?: string | null) => string): unknown[] {
  return [x.case_id, x.document_number || x.document_id, x.shipment_id, name('doc.cargo_release.phase', x.phase), stopping(x.conditions).map((c) => zhCN.finance.titled(name('doc.cargo_release.condition', c.condition), name('doc.cargo_release.result', c.result))).join(zhCN.sep),
    name('doc.kind', x.kind), name('doc.release', x.release_type), x.agent_party_id, isSet(x.valid_until) ? x.valid_until : '', isSet(x.reported_at) ? x.reported_at : '', x.legal_entity_id, x.opened_at];
}

export function CargoReleasesPage() {
  const search = useSearch({ strict: false }) as ReleasesSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const entity = useEntityFilter(search.entity);
  const agents = useParties('OVERSEAS_AGENT');
  const list = usePaged<ReleaseRow>('doc-releases', '/v1/cargo-release-summaries', releasesParams(search, entity.value));
  const set = (patch: Partial<ReleasesSearch>) => void navigate({ to: '/cargo-releases', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<ReleaseRow>[] = [
    { id: 'id', header: g.cols.id, accessorFn: (x) => x.case_id ?? '', cell: (x) => <ReleaseLink id={x.row.original.case_id} /> },
    { id: 'document', header: g.cols.document, accessorFn: (x) => x.document_number || (x.document_id ?? ''), cell: (x) => <DocumentLink id={x.row.original.document_id} text={x.row.original.document_number} /> },
    { id: 'shipment', header: g.cols.shipment, accessorFn: (x) => x.shipment_id ?? '', cell: (x) => <ShipmentLink id={x.row.original.shipment_id} /> },
    { id: 'phase', header: g.cols.phase, accessorFn: (x) => enums.name('doc.cargo_release.phase', x.phase), cell: (x) => (
      <span className="flex flex-wrap gap-1">
        <Tag tone={phaseTone(x.row.original.phase)}>{enums.name('doc.cargo_release.phase', x.row.original.phase)}</Tag>
        {x.row.original.late_revocation && <Tag tone="danger">{g.late}</Tag>}
      </span>) },
    { id: 'conditions', header: g.cols.conditions, enableSorting: false, accessorFn: () => '', cell: (x) => (x.row.original.phase === 'CLOSED' ? null : (
      <span className="flex flex-wrap gap-1">
        {stopping(x.row.original.conditions).map((c) => <Tag key={c.condition} tone={conditionTone(c.result)}>{zhCN.finance.titled(enums.name('doc.cargo_release.condition', c.condition), enums.name('doc.cargo_release.result', c.result))}</Tag>)}
      </span>)) },
    { id: 'type', header: g.cols.type, accessorFn: (x) => enums.name('doc.release', x.release_type) },
    { id: 'agent', header: g.cols.agent, accessorFn: (x) => x.agent_party_id ?? '' },
    { id: 'until', header: g.cols.until, accessorFn: (x) => (isSet(x.valid_until) ? x.valid_until : ''), cell: (x) => (isSet(x.row.original.valid_until) ? <DateTime at={x.row.original.valid_until} /> : null) },
    { id: 'reported', header: g.cols.reported, accessorFn: (x) => (isSet(x.reported_at) ? x.reported_at : ''), cell: (x) => (isSet(x.row.original.reported_at) ? <DateTime at={x.row.original.reported_at} /> : null) },
    { id: 'opened', header: g.cols.opened, accessorFn: (x) => x.opened_at ?? '', cell: (x) => <DateTime at={x.row.original.opened_at} /> },
  ];
  return (
    <ListLayout title={g.title} state={list.q}
      filters={
        <div className="flex flex-wrap items-end gap-2">
          <FilterSelect label={g.cols.phase} value={search.phase ?? ''} onChange={(v) => set({ phase: v })} options={enums.options('doc.cargo_release.phase')} />
          <FilterSelect label={g.cols.agent} value={search.agent ?? ''} onChange={(v) => set({ agent: v })} options={withValue(agents, search.agent)} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </div>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{g.note}</p>
      <DataTable caption={g.title} columns={columns} rows={list.rows} rowKey={(x) => x.case_id ?? ''} more={list.more} widthsKey="doc-releases"
        csv={{ name: `${g.title}.csv`, header: releasesCSVHeader, cells: (x) => releasesCSVCells(x, enums.name) }} />
    </ListLayout>
  );
}
