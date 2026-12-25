import { useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useSearch } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import type { Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { TextField, missing } from '../../components/Fields';
import { Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, newId, useEntityFilter, usePaged } from '../../components/Lists';
import { refreshFinance } from './jobs';
import { NoRight } from './payables';
import type { FinReceipt } from './shared';

// 成本池 (验收标准_阶段11_界面.md 二十二 12): the consolidations' cost pools with what is left to do on their lines, without
// amounts (those are read with the loading, on the pool's page and in the consolidation's profit).

const f = zhCN.finance;
const o = zhCN.finance.pools;
type Row = components['schemas']['fin.ConsolCostPoolSummary'];

export function poolTone(state?: string): 'neutral' | 'info' {
  return state === 'OPEN' ? 'info' : 'neutral';
}

export interface PoolsSearch {
  entity?: string;
  consolidation?: string;
  kind?: string;
  state?: string;
  unapportioned?: string;
}

export function poolsParams(s: PoolsSearch, entity: string): Record<string, string> {
  return { legal_entity_id: entity, consolidation_id: (s.consolidation ?? '').trim(), mode: s.kind ?? '', state: s.state ?? '', unapportioned: s.unapportioned === '1' ? 'true' : '' };
}

export const poolsCSVHeader = Object.values(o.cols);
export function poolsCSVCells(x: Row, name: (field: string, value?: string | null) => string): unknown[] {
  return [x.pool_id, x.consolidation_id, x.legal_entity_id, name('fin.pool.mode', x.mode), name('fin.pool.state', x.state), x.lines, x.lines_accrued, x.lines_not_apportioned, x.last_apportionment || '', x.opened_at];
}

export function PoolLink({ id }: { id?: string }) {
  return id ? <Link to="/pools/$id" params={{ id }} className="text-idpxyz-accent underline">{id}</Link> : null;
}

export function ConsolidationLink({ id }: { id?: string }) {
  return id ? <Link to="/consolidations/$id" params={{ id }} search={{ tab: 'money' } as Record<string, unknown>} className="text-idpxyz-accent underline">{id}</Link> : null;
}

export function PoolsPage() {
  const search = useSearch({ strict: false }) as PoolsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const [consolidation, setConsolidation] = useState(search.consolidation ?? '');
  const set = (patch: Partial<PoolsSearch>) => void navigate({ to: '/pools', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  if (!allowed('fin:ReadProfit')) return <NoRight title={o.title} />;
  return (
    <PoolsList search={search} entity={entity.value}
      filters={
        <FilterForm onApply={() => set({ consolidation })}>
          <FilterText label={o.cols.consolidation} value={consolidation} onChange={setConsolidation} />
          <FilterSelect label={o.cols.mode} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('fin.pool.mode')} />
          <FilterSelect label={o.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('fin.pool.state')} />
          <FilterSelect label={o.cols.unapportioned} value={search.unapportioned ?? ''} onChange={(v) => set({ unapportioned: v })} options={[{ value: '1', label: o.withUnapportioned }]} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </FilterForm>
      } />
  );
}

function PoolsList({ search, entity, filters }: { search: PoolsSearch; entity: string; filters: ReactNode }) {
  const enums = useEnums();
  const list = usePaged<Row>('fin-pools', '/v1/fin/pool-summaries', poolsParams(search, entity));
  const columns: Column<Row>[] = [
    { id: 'id', header: o.cols.id, accessorFn: (x) => x.pool_id ?? '', cell: (c) => <PoolLink id={c.row.original.pool_id} /> },
    { id: 'consolidation', header: o.cols.consolidation, accessorFn: (x) => x.consolidation_id ?? '', cell: (c) => <ConsolidationLink id={c.row.original.consolidation_id} /> },
    { id: 'entity', header: o.cols.legalEntity, accessorFn: (x) => x.legal_entity_id ?? '' },
    { id: 'mode', header: o.cols.mode, accessorFn: (x) => enums.name('fin.pool.mode', x.mode) },
    { id: 'state', header: o.cols.state, accessorFn: (x) => enums.name('fin.pool.state', x.state), cell: (c) => <Tag tone={poolTone(c.row.original.state)}>{enums.name('fin.pool.state', c.row.original.state)}</Tag> },
    { id: 'lines', header: o.cols.lines, accessorFn: (x) => x.lines ?? 0, sortFn: 'basic' },
    { id: 'accrued', header: o.cols.accrued, accessorFn: (x) => x.lines_accrued ?? 0, sortFn: 'basic' },
    { id: 'unapportioned', header: o.cols.unapportioned, accessorFn: (x) => x.lines_not_apportioned ?? 0, sortFn: 'basic', cell: (c) => (c.row.original.lines_not_apportioned ? <Tag tone="warning">{String(c.row.original.lines_not_apportioned)}</Tag> : '0') },
    { id: 'last', header: o.cols.last, accessorFn: (x) => x.last_apportionment ?? 0, sortFn: 'basic', cell: (c) => (c.row.original.last_apportionment ? String(c.row.original.last_apportionment) : <span className="text-idpxyz-textMuted">{o.never}</span>) },
    { id: 'opened', header: o.cols.opened, accessorFn: (x) => x.opened_at ?? '', cell: (c) => <DateTime at={c.row.original.opened_at} /> },
  ];
  return (
    <ListLayout title={o.title} state={list.q} filters={filters}>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{o.note}</p>
      <DataTable caption={o.title} columns={columns} rows={list.rows} rowKey={(x) => x.pool_id ?? ''} more={list.more} widthsKey="fin-pools"
        csv={{ name: `${o.title}.csv`, header: poolsCSVHeader, cells: (x) => poolsCSVCells(x, enums.name) }} />
    </ListLayout>
  );
}

/** Opens a consolidation's pool, from its workbench; one somebody else opened meanwhile shows there once read again. */
export function OpenPoolDialog({ consolidation, onClose, onReload }: { consolidation: string; onClose: () => void; onReload: () => Promise<void> }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [pool, setPool] = useState(() => newId('POOL'));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={o.open} description={o.openNote} path="/v1/fin/pools" subject={consolidation} onReload={onReload}
      body={() => missing([[o.cols.id, pool]]) ?? { pool_id: pool.trim(), consolidation_id: consolidation }}
      onDone={(a: Answer<unknown>) => { refreshFinance(qc); onClose(); void navigate({ to: '/pools/$id', params: { id: (a.data as FinReceipt).subject_id || pool.trim() } }); }}>
      <TextField label={o.cols.id} hint={f.jobs.idHint} value={pool} onChange={setPool} required maxLength={64} />
    </CommandDialog>
  );
}
