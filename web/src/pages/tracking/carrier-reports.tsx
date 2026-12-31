import { useMemo, useState } from 'react';
import { Link, useNavigate, useSearch } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { useEnums } from '../../api/enums';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { FilterForm, FilterSelect, FilterText, ListLayout, QtyView, usePaged } from '../../components/Lists';
import { DateTime } from '../../components/Values';

// 承运人报告 (验收标准_阶段11_界面.md 十八 8): what the carriers reported, in two lists: the airline's evidence recorded on the
// load executions (PHY) and the shipping line's facts recorded on the ocean movements (SEA), the latest first; each row
// opens where it was recorded.

const r = zhCN.carrierReports;
type AirRow = components['schemas']['phy.CarrierEvidenceSummary'];
type SeaRow = components['schemas']['sea.CarrierFactSummary'];

export interface CarrierReportsSearch {
  tab?: string;
  fact?: string;
  consolidation?: string;
  shipment?: string;
  transport?: string;
  movement?: string;
  vessel?: string;
  since?: string;
}

export function airParams(s: CarrierReportsSearch): Record<string, string> {
  return { fact: s.fact ?? '', consolidation_id: (s.consolidation ?? '').trim(), shipment_id: (s.shipment ?? '').trim(), transport_starts_with: (s.transport ?? '').trim(),
    recorded_since: s.since ?? '' };
}

export function seaParams(s: CarrierReportsSearch): Record<string, string> {
  return { kind: s.fact ?? '', movement_id: (s.movement ?? '').trim(), consolidation_id: (s.consolidation ?? '').trim(), vessel_starts_with: (s.vessel ?? '').trim(),
    recorded_since: s.since ?? '' };
}

export const airCSVHeader = [r.airCols.recorded, r.airCols.fact, r.airCols.execution, r.airCols.consolidation, r.airCols.shipment, r.airCols.pieces, r.airCols.weight, r.airCols.transport, r.airCols.source, r.airCols.reference, r.airCols.by];
export function airCSVCells(x: AirRow): unknown[] {
  return [x.recorded_at, x.fact, x.execution_id, x.consolidation_id, x.shipment_id || r.wholeMaster, x.pieces, x.gross_weight?.unit ? `${x.gross_weight.amount} ${x.gross_weight.unit}` : '',
    x.transport, x.evidence?.source, x.evidence?.reference, x.recorded_by];
}
export const seaCSVHeader = [r.seaCols.recorded, r.seaCols.kind, r.seaCols.movement, r.seaCols.consolidation, r.seaCols.container, r.seaCols.bill, r.seaCols.vessel, r.seaCols.at, r.seaCols.source, r.seaCols.reference, r.seaCols.by, r.seaCols.counts];
export function seaCSVCells(x: SeaRow): unknown[] {
  return [x.recorded_at, x.kind, x.movement_id, x.consolidation_id, x.container_number, x.bill_number, `${x.vessel} ${x.voyage}`, x.occurred_at, x.source, x.reference, x.recorded_by, x.released ? r.seaReleased : ''];
}

export function CarrierReportsPage() {
  const search = useSearch({ strict: false }) as CarrierReportsSearch;
  const navigate = useNavigate();
  const tab = search.tab === 'sea' ? 'sea' : 'air';
  const set = (patch: Partial<CarrierReportsSearch>) => void navigate({ to: '/carrier-reports', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  return (
    <div className="flex flex-col h-full min-h-0">
      <div role="tablist" aria-label={r.title} className="flex gap-2 px-4 pt-3">
        {(['air', 'sea'] as const).map((k) => (
          <button key={k} role="tab" aria-selected={tab === k} className={`min-h-11 px-4 text-[15px] border-b-2 ${tab === k ? 'border-idpxyz-accent' : 'border-transparent'}`}
            onClick={() => set({ tab: k, fact: '', since: search.since })}>{r.tabs[k]}</button>
        ))}
      </div>
      {tab === 'air' ? <AirReports search={search} set={set} /> : <SeaReports search={search} set={set} />}
    </div>
  );
}

function AirReports({ search, set }: { search: CarrierReportsSearch; set: (p: Partial<CarrierReportsSearch>) => void }) {
  const enums = useEnums();
  const [typed, setTyped] = useState({ consolidation: search.consolidation ?? '', shipment: search.shipment ?? '', transport: search.transport ?? '', since: search.since ?? '' });
  const list = usePaged<AirRow>('carrier-evidence', '/v1/carrier-evidence-summaries', airParams(search));
  const link = 'text-idpxyz-accent underline';
  const columns = useMemo<Column<AirRow>[]>(
    () => [
      { id: 'recorded', header: r.airCols.recorded, accessorFn: (x) => x.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
      { id: 'fact', header: r.airCols.fact, accessorFn: (x) => enums.name('phy.carrier.fact', x.fact) },
      { id: 'execution', header: r.airCols.execution, accessorFn: (x) => x.execution_id ?? '',
        cell: (c) => <Link to="/load-executions/$id" params={{ id: c.row.original.execution_id ?? '' }} search={{ tab: 'carrier' } as Record<string, unknown>} className={link}>{c.row.original.execution_id}</Link> },
      { id: 'consolidation', header: r.airCols.consolidation, accessorFn: (x) => x.consolidation_id ?? '' },
      { id: 'shipment', header: r.airCols.shipment, accessorFn: (x) => x.shipment_id || r.wholeMaster },
      { id: 'pieces', header: r.airCols.pieces, accessorFn: (x) => x.pieces ?? 0, sortFn: 'basic' },
      { id: 'weight', header: r.airCols.weight, enableSorting: false, accessorFn: () => '', cell: (c) => (c.row.original.gross_weight?.unit ? <QtyView q={c.row.original.gross_weight} /> : null) },
      { id: 'transport', header: r.airCols.transport, accessorFn: (x) => x.transport ?? '' },
      { id: 'source', header: r.airCols.source, accessorFn: (x) => `${x.evidence?.source ?? ''} ${x.evidence?.reference ?? ''}` },
      { id: 'by', header: r.airCols.by, accessorFn: (x) => who(x.recorded_by) },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={r.tabs.air} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterSelect label={r.airCols.fact} value={search.fact ?? ''} onChange={(v) => set({ fact: v })} options={enums.options('phy.carrier.fact')} />
          <FilterText label={r.airCols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((x) => ({ ...x, consolidation: v }))} />
          <FilterText label={r.airCols.shipment} value={typed.shipment} onChange={(v) => setTyped((x) => ({ ...x, shipment: v }))} />
          <FilterText label={r.airCols.transport} value={typed.transport} onChange={(v) => setTyped((x) => ({ ...x, transport: v }))} />
          <FilterText label={r.since} type="date" value={typed.since} onChange={(v) => setTyped((x) => ({ ...x, since: v }))} />
        </FilterForm>
      }>
      <DataTable caption={r.tabs.air} columns={columns} rows={list.rows} rowKey={(x) => `${x.execution_id}#${x.evidence_no}`} more={list.more} widthsKey="carrier-evidence"
        csv={{ name: `${r.tabs.air}.csv`, header: airCSVHeader, cells: airCSVCells }} />
    </ListLayout>
  );
}

function SeaReports({ search, set }: { search: CarrierReportsSearch; set: (p: Partial<CarrierReportsSearch>) => void }) {
  const enums = useEnums();
  const [typed, setTyped] = useState({ movement: search.movement ?? '', consolidation: search.consolidation ?? '', vessel: search.vessel ?? '', since: search.since ?? '' });
  const list = usePaged<SeaRow>('carrier-facts', '/v1/carrier-fact-summaries', seaParams(search));
  const link = 'text-idpxyz-accent underline';
  const columns = useMemo<Column<SeaRow>[]>(
    () => [
      { id: 'recorded', header: r.seaCols.recorded, accessorFn: (x) => x.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
      { id: 'kind', header: r.seaCols.kind, accessorFn: (x) => enums.name('sea.carrier_fact.kind', x.kind) },
      { id: 'movement', header: r.seaCols.movement, accessorFn: (x) => x.movement_id ?? '',
        cell: (c) => <Link to="/ocean-movements/$id" params={{ id: c.row.original.movement_id ?? '' }} search={{ tab: 'facts' } as Record<string, unknown>} className={link}>{c.row.original.movement_id}</Link> },
      { id: 'consolidation', header: r.seaCols.consolidation, accessorFn: (x) => x.consolidation_id ?? '' },
      { id: 'container', header: r.seaCols.container, accessorFn: (x) => x.container_number ?? '' },
      { id: 'bill', header: r.seaCols.bill, accessorFn: (x) => x.bill_number ?? '' },
      { id: 'vessel', header: r.seaCols.vessel, accessorFn: (x) => `${x.vessel ?? ''} ${x.voyage ?? ''}` },
      { id: 'at', header: r.seaCols.at, accessorFn: (x) => x.occurred_at ?? '', cell: (c) => <DateTime at={c.row.original.occurred_at} /> },
      { id: 'source', header: r.seaCols.source, accessorFn: (x) => `${x.source ?? ''} ${x.reference ?? ''}` },
      { id: 'by', header: r.seaCols.by, accessorFn: (x) => who(x.recorded_by) },
      { id: 'counts', header: r.seaCols.counts, accessorFn: (x) => (x.released ? r.seaReleased : '') }, // V2.202
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={r.tabs.sea} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterSelect label={r.seaCols.kind} value={search.fact ?? ''} onChange={(v) => set({ fact: v })} options={enums.options('sea.carrier_fact.kind')} />
          <FilterText label={r.seaCols.movement} value={typed.movement} onChange={(v) => setTyped((x) => ({ ...x, movement: v }))} />
          <FilterText label={r.seaCols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((x) => ({ ...x, consolidation: v }))} />
          <FilterText label={r.seaCols.vessel} value={typed.vessel} onChange={(v) => setTyped((x) => ({ ...x, vessel: v }))} />
          <FilterText label={r.since} type="date" value={typed.since} onChange={(v) => setTyped((x) => ({ ...x, since: v }))} />
        </FilterForm>
      }>
      <DataTable caption={r.tabs.sea} columns={columns} rows={list.rows} rowKey={(x) => `${x.movement_id}#${x.fact_no}`} more={list.more} widthsKey="carrier-facts"
        csv={{ name: `${r.tabs.sea}.csv`, header: seaCSVHeader, cells: seaCSVCells }} />
    </ListLayout>
  );
}
