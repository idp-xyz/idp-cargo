import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, ListLayout, QtyView, newId, usePaged, volumeOf, weightOf } from '../../components/Lists';
import { dialogKey } from '../movements/air';
import { ConditionFields, EvidenceFields, conditionOf, evidenceBody, newEvidence, type EvidenceForm } from './receiving';
import { BuildUpCommands, BuildUpPanel, buildUpStage, type BuildUpDialog } from './buildup';

// 装载台 (验收标准_阶段11_界面.md 十六 6, 7; F7, F8): the tenant's tenders, stuffings and build-ups, a new one opened on a
// consolidation, and the page of one: start, packs loaded from a lot, unloaded with a reason, a line's combination
// corrected (another person reviews it), holds, discrepancies, the carrier's evidence, close, cancel, a sealed
// container reworked; a build-up's steps on its own tab. Usable at a tablet's width.

const g = zhCN.loading;
const enc = encodeURIComponent;
type Summary = components['schemas']['phy.LoadExecutionSummary'];
type Execution = components['schemas']['phy.LoadExecution'];
type Consolidation = components['schemas']['phy.Consolidation'];
type LotSummary = components['schemas']['phy.CargoLotSummary'];

/** Whether PHY takes the carrier's evidence now (V2.185's review, M2): a closed execution, and a build-up (closed by its
 * completion) only while handed over, not before nor after a take-back (V2.185's recheck, N3); never one in rework. */
export function carrierTakes(x: { state?: string; kind?: string; build_up?: unknown }): boolean {
  if (x.state !== 'CLOSED') return false;
  return x.kind !== 'BUILD_UP' || buildUpStage(x as Execution).handedOver;
}

export function executionTone(state?: string): 'neutral' | 'info' | 'warning' | 'danger' {
  return state === 'CLOSED' ? 'info' : state === 'CANCELLED' ? 'neutral' : state === 'ON_HOLD' || state === 'REWORK' ? 'danger' : 'warning';
}

export interface LoadingSearch {
  kind?: string;
  state?: string;
  consolidation?: string;
  id?: string;
}

export function loadingParams(s: LoadingSearch): Record<string, string> {
  return { kind: s.kind ?? '', state: s.state ?? '', consolidation_id: (s.consolidation ?? '').trim(), id_starts_with: (s.id ?? '').trim() };
}

export const executionsCSVHeader = [g.cols.id, g.cols.kind, g.cols.state, g.cols.consolidation, g.cols.unit, g.cols.facility, g.cols.packs, g.cols.hold, g.cols.discrepancies, g.cols.created];
export function executionsCSVCells(r: Summary): unknown[] {
  return [r.execution_id, r.kind, r.state, r.consolidation_id, r.load_unit_no || '', `${r.facility?.location?.code ?? ''} ${r.facility?.code ?? ''}`, r.loaded_packs,
    r.on_hold ? 'Y' : '', r.open_discrepancies, r.created_at];
}

export function LoadingPage() {
  const search = useSearch({ strict: false }) as LoadingSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const [typed, setTyped] = useState({ consolidation: search.consolidation ?? '', id: search.id ?? '' });
  const [opening, setOpening] = useState(false);
  const list = usePaged<Summary>('load-executions', '/v1/load-execution-summaries', loadingParams(search));
  const set = (patch: Partial<LoadingSearch>) => void navigate({ to: '/loading', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<Summary>[]>(
    () => [
      { id: 'id', header: g.cols.id, accessorFn: (r) => r.execution_id ?? '', cell: (x) => <Link to="/load-executions/$id" params={{ id: x.row.original.execution_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.execution_id}</Link> },
      { id: 'kind', header: g.cols.kind, accessorFn: (r) => enums.name('phy.execution.kind', r.kind) },
      { id: 'state', header: g.cols.state, accessorFn: (r) => enums.name('phy.execution.state', r.state), cell: (x) => <Tag tone={executionTone(x.row.original.state)}>{enums.name('phy.execution.state', x.row.original.state)}</Tag> },
      { id: 'consolidation', header: g.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '', cell: (x) => <Link to="/consolidations/$id" params={{ id: x.row.original.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.consolidation_id}</Link> },
      { id: 'unit', header: g.cols.unit, accessorFn: (r) => r.load_unit_no ?? 0, cell: (x) => x.row.original.load_unit_no || <Unset /> },
      { id: 'facility', header: g.cols.facility, accessorFn: (r) => `${r.facility?.location?.code ?? ''} ${r.facility?.code ?? ''}` },
      { id: 'packs', header: g.cols.packs, accessorFn: (r) => r.loaded_packs ?? 0, sortFn: 'basic' },
      { id: 'hold', header: g.cols.hold, accessorFn: (r) => (r.on_hold ? g.onHold : '') },
      { id: 'discrepancies', header: g.cols.discrepancies, accessorFn: (r) => r.open_discrepancies ?? 0, sortFn: 'basic' },
      { id: 'created', header: g.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={g.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterSelect label={g.cols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('phy.execution.kind')} />
          <FilterSelect label={g.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('phy.execution.state')} />
          <FilterText label={g.cols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
          <FilterText label={g.cols.id} value={typed.id} onChange={(v) => setTyped((t) => ({ ...t, id: v }))} />
        </FilterForm>
      }
      actions={allowed('phy:OpenLoadExecution') ? (
        <Button variant="default" className="min-h-11 px-4 text-[15px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setOpening(true)}>{g.open}</Button>
      ) : undefined}>
      <DataTable caption={g.title} columns={columns} rows={list.rows} rowKey={(r) => r.execution_id ?? ''} more={list.more} widthsKey="load-executions"
        csv={{ name: `${g.title}.csv`, header: executionsCSVHeader, cells: executionsCSVCells }} />
      {opening && <OpenExecutionDialog onClose={() => setOpening(false)} />}
    </ListLayout>
  );
}

/** A new execution: a stuffing or build-up names its planned unit; a tender names none. */
export function openBody(f: { id: string; consolidation: string; kind: string; unit: string; location: string; facility: string }): Record<string, unknown> | string {
  const m = missing([[g.cols.id, f.id], [g.cols.consolidation, f.consolidation], [g.cols.kind, f.kind], [zhCN.receiving.fields.location, f.location], [zhCN.receiving.fields.facility, f.facility]]);
  if (m) return m;
  if (f.kind !== 'TENDER' && !f.unit) return zhCN.command.required(g.cols.unit);
  if (!/^[A-Z]{2}[A-Z2-9]{3}$/.test(f.location.trim().toUpperCase())) return zhCN.receiving.fields.locationWrong;
  return {
    execution_id: f.id.trim(), consolidation_id: f.consolidation.trim(), kind: f.kind,
    facility: { location: { scheme: 'UNLOCODE', code: f.location.trim().toUpperCase() }, code: f.facility.trim().toUpperCase() },
    ...(f.kind !== 'TENDER' ? { load_unit_no: Number(f.unit) } : {}),
  };
}

function OpenExecutionDialog({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const enums = useEnums();
  const [f, setF] = useState({ id: newId('X'), consolidation: '', kind: 'STUFFING', unit: '', location: '', facility: '' });
  const consol = useQuery({ queryKey: ['consolidation', f.consolidation.trim()], enabled: f.consolidation.trim() !== '', retry: false,
    queryFn: ({ signal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(f.consolidation.trim())}`, signal) });
  const units = (consol.data?.data.load_units ?? []).filter((u) => u.status === 'PLANNED' && (f.kind === 'BUILD_UP' ? u.kind === 'ULD' : u.kind === 'CONTAINER'));
  const consolidations = useQuery({ queryKey: ['consolidations', 'open-closed'], staleTime: 60_000,
    queryFn: async ({ signal }) => (await getJSON<{ items?: { consolidation_id?: string; mode?: string }[] }>('/v1/consolidations?and_closed=true&limit=200', signal)).data.items ?? [] });
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={g.open} description={g.notes.open} path="/v1/load-executions" subject={f.id.trim()}
      body={() => openBody(f)} onDone={() => { void qc.invalidateQueries({ queryKey: ['load-executions'] }); void navigate({ to: '/load-executions/$id', params: { id: f.id.trim() } }); }}>
      <TextField label={g.cols.id} value={f.id} onChange={(v) => setF({ ...f, id: v })} required maxLength={128} />
      <SelectField label={g.cols.consolidation} value={f.consolidation} onChange={(v) => setF({ ...f, consolidation: v, unit: '' })} empty=""
        options={(consolidations.data ?? []).map((c) => ({ value: c.consolidation_id ?? '', label: `${c.consolidation_id} · ${enums.name('phy.mode', c.mode)}` }))} />
      <SelectField label={g.cols.kind} value={f.kind} onChange={(v) => setF({ ...f, kind: v, unit: '' })} options={enums.options('phy.execution.kind')} />
      {f.kind !== 'TENDER' && (
        <SelectField label={g.cols.unit} value={f.unit} onChange={(v) => setF({ ...f, unit: v })} empty={g.fields.noUnit}
          options={units.map((u) => ({ value: String(u.unit_no), label: `${u.unit_no} · ${u.type_code ?? ''} · ${enums.name('phy.unit.status', u.status)}` }))} />
      )}
      <TextField label={zhCN.receiving.fields.location} hint={zhCN.receiving.fields.locationHint} value={f.location} onChange={(v) => setF({ ...f, location: v })} required maxLength={5} />
      <TextField label={zhCN.receiving.fields.facility} hint={g.fields.facilityHint} value={f.facility} onChange={(v) => setF({ ...f, facility: v })} required maxLength={20} />
    </CommandDialog>
  );
}

// --- one execution ---

type ExecDialog = null | 'start' | 'load' | 'hold' | 'close' | 'cancel' | 'carrier' | 'rework' | { unload: number } | { correct: number } | { review: number }
  | { release: number } | { resolve: number } | { unloadHouse: string } | BuildUpDialog;

export function LoadExecutionPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const ex = useQuery({ queryKey: ['load-execution', id], queryFn: ({ signal }) => getJSON<Execution>(`/v1/load-executions/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<ExecDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['load-execution', id] });
    void qc.invalidateQueries({ queryKey: ['load-executions'] });
  };
  if (ex.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (ex.isError) return <div className="p-4"><ProblemView error={ex.error} onRetry={() => void ex.refetch()} /></div>;
  const x = ex.data.data;
  const st = x.state ?? '';
  const live = st === 'OPEN' || st === 'LOADING' || st === 'ON_HOLD' || st === 'REWORK';
  const big = 'min-h-11 px-4 text-[15px]';
  const action = (label: string, perm: string, d: ExecDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className={big} onClick={() => setDialog(d)}>{label}</Button> : null;
  const condition = (c?: string) => (c ?? '').split('+').filter(Boolean).map((p) => enums.name('phy.condition', p)).join('+');
  const holds = (x.holds ?? []).filter((h) => !h.released);
  const tabs = [
    {
      id: 'overview', label: g.tabs.overview,
      content: () => (
        <Section title={g.tabs.overview}>
          <Facts rows={[
            [g.cols.state, <Coded key="s" code={st} name={enums.name('phy.execution.state', st)} />],
            [g.cols.kind, enums.name('phy.execution.kind', x.kind)],
            [g.cols.consolidation, <Link key="c" to="/consolidations/$id" params={{ id: x.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.consolidation_id}</Link>],
            [g.cols.unit, x.load_unit_no ? String(x.load_unit_no) : <Unset />],
            [g.cols.facility, `${x.facility?.location?.code ?? ''} ${x.facility?.code ?? ''}`],
            [g.cols.packs, String(x.tendered_packs ?? 0)],
            [g.facts.started, x.started_at && !x.started_at.startsWith('0001') ? <DateTime key="st" at={x.started_at} /> : <Unset />],
            [g.facts.closed, x.closed_at && !x.closed_at.startsWith('0001') ? <DateTime key="cl" at={x.closed_at} /> : <Unset />],
            [g.cols.hold, holds.length ? holds.map((h) => enums.name('phy.hold.reason', h.reason)).join(zhCN.sep) : <Unset />],
          ]} />
        </Section>
      ),
    },
    {
      id: 'lines', label: g.tabs.lines,
      content: () => (
        <Section title={g.tabs.lines} actions={action(g.actions.load, 'phy:RecordCargoLoaded', 'load', st === 'LOADING')}>
          <DataTable caption={g.tabs.lines} rows={x.lines ?? []} rowKey={(l) => String(l.line_no)}
            columns={[
              { id: 'no', header: g.lineCols.no, accessorFn: (l) => l.line_no ?? 0, sortFn: 'basic' },
              { id: 'shipment', header: g.lineCols.shipment, accessorFn: (l) => l.shipment_id ?? '' },
              { id: 'lot', header: g.lineCols.lot, accessorFn: (l) => l.lot_id ?? '', cell: (c) => <Link to="/cargo-lots/$id" params={{ id: c.row.original.lot_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.lot_id}</Link> },
              { id: 'packs', header: g.lineCols.packs, accessorFn: (l) => l.live_packs ?? 0, cell: (c) => `${c.row.original.live_packs ?? 0} / ${c.row.original.packs ?? 0}` },
              { id: 'weight', header: g.lineCols.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.live_gross_weight} /> },
              { id: 'condition', header: g.lineCols.condition, accessorFn: (l) => (l.conditions ?? []).map((k) => `${condition(k.condition)} ${k.packs}`).join(zhCN.sep) || condition(l.condition) },
              { id: 'at', header: g.lineCols.at, accessorFn: (l) => l.loaded_at ?? '', cell: (c) => <DateTime at={c.row.original.loaded_at} /> },
              {
                id: 'actions', header: g.lineCols.actions, enableSorting: false, accessorFn: () => '',
                cell: (c) => (
                  <span className="flex flex-wrap gap-1">
                    {(live || (x.kind === 'TENDER' && st === 'CLOSED')) && (c.row.original.live_packs ?? 0) > 0 && allowed('phy:RecordCargoUnloaded') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ unload: c.row.original.line_no ?? 0 })}>{g.actions.unload}</Button>}
                    {live && allowed('phy:CorrectLoadLineCondition') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ correct: c.row.original.line_no ?? 0 })}>{g.actions.correct}</Button>}
                    {st === 'REWORK' && allowed('phy:UnloadHouseForRework') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ unloadHouse: c.row.original.shipment_id ?? '' })}>{g.actions.unloadHouse}</Button>}
                  </span>
                ),
              },
            ]} />
          {(x.corrections ?? []).length > 0 && (
            <DataTable caption={g.corrections} rows={x.corrections ?? []} rowKey={(k) => String(k.correction_no)}
              columns={[
                { id: 'line', header: g.lineCols.no, accessorFn: (k) => k.line_no ?? 0, sortFn: 'basic' },
                { id: 'change', header: g.corrCols.change, accessorFn: (k) => `${condition(k.from)} → ${condition(k.to)} · ${k.packs}` },
                { id: 'state', header: g.corrCols.state, accessorFn: (k) => enums.name('phy.condition_change.state', k.state) },
                {
                  id: 'actions', header: g.lineCols.actions, enableSorting: false, accessorFn: () => '',
                  cell: (c) => (c.row.original.state === 'AWAITING_REVIEW' && allowed('phy:ReviewLoadLineCorrection')
                    ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ review: c.row.original.correction_no ?? 0 })}>{zhCN.receiving.actions.review}</Button> : null),
                },
              ]} />
          )}
        </Section>
      ),
    },
    {
      id: 'holds', label: g.tabs.holds,
      content: () => (
        <>
          <Section title={g.holds} actions={action(g.actions.hold, 'phy:PlaceLoadExecutionOnHold', 'hold', st === 'LOADING' || st === 'ON_HOLD')}>
            <DataTable caption={g.holds} rows={x.holds ?? []} rowKey={(h) => String(h.hold_no)}
              columns={[
                { id: 'reason', header: g.holdCols.reason, accessorFn: (h) => `${enums.name('phy.hold.reason', h.reason)}${h.text ? ` · ${h.text}` : ''}` },
                { id: 'placed', header: g.holdCols.placed, accessorFn: (h) => h.placed_at ?? '', cell: (c) => <DateTime at={c.row.original.placed_at} /> },
                { id: 'released', header: g.holdCols.released, accessorFn: (h) => h.released_at ?? '', cell: (c) => (c.row.original.released ? <DateTime at={c.row.original.released_at} /> : <Unset />) },
                {
                  id: 'actions', header: g.lineCols.actions, enableSorting: false, accessorFn: () => '',
                  cell: (c) => (!c.row.original.released && allowed('phy:ReleaseLoadExecutionHold')
                    ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ release: c.row.original.hold_no ?? 0 })}>{g.actions.release}</Button> : null),
                },
              ]} />
          </Section>
          <Section title={g.discrepancies}>
            <DataTable caption={g.discrepancies} rows={x.discrepancies ?? []} rowKey={(d) => String(d.discrepancy_no)}
              columns={[
                { id: 'kind', header: g.discCols.kind, accessorFn: (d) => enums.name('phy.loading.discrepancy', d.kind) },
                { id: 'shipment', header: g.lineCols.shipment, accessorFn: (d) => d.shipment_id ?? '' },
                { id: 'figures', header: g.discCols.figures, accessorFn: (d) => `${d.expected ?? 0} → ${d.observed ?? 0}` },
                { id: 'resolution', header: g.discCols.resolution, accessorFn: (d) => (d.resolution ? enums.name('phy.discrepancy.resolution', d.resolution) : '') },
                {
                  id: 'actions', header: g.lineCols.actions, enableSorting: false, accessorFn: () => '',
                  cell: (c) => (!c.row.original.resolution && allowed('phy:ResolveLoadingDiscrepancy')
                    ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ resolve: c.row.original.discrepancy_no ?? 0 })}>{zhCN.receiving.actions.resolve}</Button> : null),
                },
              ]} />
          </Section>
        </>
      ),
    },
    {
      id: 'carrier', label: g.tabs.carrier,
      content: () => (
        <Section title={g.tabs.carrier} actions={action(g.actions.carrier, 'phy:RecordCarrierLoadEvidence', 'carrier', carrierTakes(x))}>
          <DataTable caption={g.tabs.carrier} rows={x.carrier_evidence ?? []} rowKey={(e) => String(e.evidence_no)}
            columns={[
              { id: 'fact', header: g.carrierCols.fact, accessorFn: (e) => enums.name('phy.carrier.fact', e.fact) },
              { id: 'shipment', header: g.lineCols.shipment, accessorFn: (e) => e.shipment_id ?? '' },
              { id: 'pieces', header: g.lineCols.packs, accessorFn: (e) => e.pieces ?? 0, sortFn: 'basic' },
              { id: 'transport', header: g.carrierCols.transport, accessorFn: (e) => e.transport ?? '' },
              { id: 'at', header: g.lineCols.at, accessorFn: (e) => e.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
            ]} />
        </Section>
      ),
    },
    ...(x.kind === 'BUILD_UP' ? [{ id: 'buildup', label: g.tabs.buildup, content: () => <BuildUpPanel execution={x} onDialog={(d) => setDialog(d)} /> }] : []),
  ];
  return (
    <>
      <DetailPage back={{ to: '/loading', label: g.title }} title={x.execution_id ?? id}
        subtitle={`${enums.name('phy.execution.kind', x.kind)} · ${x.consolidation_id ?? ''}${x.load_unit_no ? ` · ${g.cols.unit} ${x.load_unit_no}` : ''}`}
        status={<Tag tone={executionTone(st)}>{enums.name('phy.execution.state', st)}</Tag>}
        actions={[
          action(g.actions.start, 'phy:StartLoading', 'start', st === 'OPEN'),
          action(g.actions.close, 'phy:CloseLoadExecution', 'close', (st === 'LOADING' || st === 'REWORK') && x.kind !== 'BUILD_UP'),
          action(g.actions.rework, 'phy:OpenStuffingForRework', 'rework', x.kind === 'STUFFING' && st === 'CLOSED'),
          // PHY gives up a stuffing or a build-up, never a tender (V2.185's review, L1)
          action(g.actions.cancel, 'phy:CancelLoadExecution', 'cancel', x.kind !== 'TENDER' && (st === 'OPEN' || st === 'LOADING' || st === 'ON_HOLD' || (x.kind === 'STUFFING' && st === 'REWORK')) && (x.tendered_packs ?? 0) === 0),
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : tabs[0]?.id}
        onTab={(t) => void navigate({ to: '/load-executions/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true })} />
      {dialog !== null && typeof dialog === 'object' && 'buildUp' in dialog
        ? <BuildUpCommands key={dialogKey(dialog)} execution={x} revision={ex.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
        : <ExecCommands key={dialogKey(dialog)} execution={x} revision={ex.data.etag} dialog={dialog as Exclude<ExecDialog, BuildUpDialog>} close={() => setDialog(null)} done={refresh} />}
    </>
  );
}

/** Packs loaded from a lot: whole packs, the condition, the weight and volume in the lot's units, the evidence. */
export function loadedBody(f: { lot: string; packs: string; condition: string[]; weight: string; volume: string }, units: { weight: string; volume: string }, e: EvidenceForm): Record<string, unknown> | string {
  if (!f.lot) return zhCN.command.required(g.lineCols.lot);
  if (!/^\d{1,9}$/.test(f.packs.trim()) || Number(f.packs) < 1) return zhCN.orders.packsWhole;
  if (f.volume.trim() && !f.weight.trim()) return g.fields.volumeWithWeight;
  const wq = f.weight.trim() ? weightOf(f.weight, units.weight) : undefined;
  if (typeof wq === 'string') return wq;
  const vq = f.volume.trim() ? volumeOf(f.volume, units.volume) : undefined;
  if (typeof vq === 'string') return vq;
  const ev = evidenceBody(e);
  if (typeof ev === 'string') return ev;
  return { lot_id: f.lot, packs: Number(f.packs), condition: conditionOf(f.condition), ...(wq ? { gross_weight: wq } : {}), ...(vq ? { volume: vq } : {}), evidence: ev };
}

/** Packs unloaded from a line: whole packs, why, the weighing when known, the evidence. */
export function unloadedBody(line: number, f: { packs: string; reason: string; weight: string }, unit: string, e: EvidenceForm): Record<string, unknown> | string {
  if (!/^\d{1,9}$/.test(f.packs.trim()) || Number(f.packs) < 1) return zhCN.orders.packsWhole;
  if (!f.reason) return zhCN.command.required(g.fields.reversalReason);
  const wq = f.weight.trim() ? weightOf(f.weight, unit) : undefined;
  if (typeof wq === 'string') return wq;
  const ev = evidenceBody(e);
  if (typeof ev === 'string') return ev;
  return { line_no: line, packs: Number(f.packs), reason: f.reason, ...(wq ? { gross_weight: wq } : {}), evidence: ev };
}

function ExecCommands({ execution, revision, dialog, close, done }: { execution: Execution; revision: string | null; dialog: Exclude<ExecDialog, BuildUpDialog>; close: () => void; done: () => void }) {
  const enums = useEnums();
  const id = execution.execution_id ?? '';
  const base = `/v1/load-executions/${enc(id)}`;
  // a stuffing closes on the container's seal (PHY: source SEAL, the seal's number)
  const [ev, setEv] = useState(dialog === 'close' && execution.kind === 'STUFFING' ? { ...newEvidence(), source: 'SEAL' } : newEvidence());
  const [ld, setLd] = useState({ lot: '', packs: '', condition: [] as string[], weight: '', volume: '' });
  const [un, setUn] = useState({ packs: '', reason: 'OFFLOADED_BY_FORWARDER', weight: '' });
  const [corr, setCorr] = useState({ from: [] as string[], to: [] as string[], packs: '', reason: '' });
  const [hold, setHold] = useState({ reason: 'CUSTOMS_HOLD', text: '' });
  const [reason, setReason] = useState('');
  const [confirm, setConfirm] = useState('true');
  const [resolution, setResolution] = useState('ACCEPTED');
  const [reference, setReference] = useState('');
  const [cf, setCf] = useState({ fact: 'ACCEPTED', shipment: '', pieces: '', weight: '', transport: '' });
  // the lot chosen, for the units its plan is in (V2.185's review, L3)
  const lot = useQuery({ queryKey: ['cargo-lot', ld.lot], enabled: dialog === 'load' && ld.lot !== '',
    queryFn: ({ signal }) => getJSON<components['schemas']['phy.CargoLot']>(`/v1/cargo-lots/${enc(ld.lot)}`, signal) });
  const lots = useQuery({ queryKey: ['cargo-lots', 'for', execution.consolidation_id], enabled: dialog === 'load',
    queryFn: async ({ signal }) => (await getJSON<{ items?: LotSummary[] }>(`/v1/cargo-lot-summaries?consolidation_id=${enc(execution.consolidation_id ?? '')}&limit=200`, signal)).data.items ?? [] });
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  if (dialog === 'start')
    return (
      <CommandDialog {...common} title={g.actions.start} description={g.notes.start} path={`${base}/start`} body={() => ({})}>
        <p>{g.notes.startWhat}</p>
      </CommandDialog>
    );
  if (dialog === 'load')
    return (
      <CommandDialog {...common} title={g.actions.load} description={g.notes.load} path={`${base}/loaded`}
        body={() => loadedBody(ld, { weight: lot.data?.data.expected_gross_weight?.unit || 'KGM', volume: lot.data?.data.expected_volume?.unit || 'DMQ' }, ev)}>
        <SelectField label={g.lineCols.lot} value={ld.lot} onChange={(v) => setLd({ ...ld, lot: v })} empty={g.fields.noLot}
          options={(lots.data ?? []).filter((l) => l.state !== 'CLOSED').map((l) => ({ value: l.lot_id ?? '', label: `${l.lot_id} · ${l.shipment_id} · ${l.received_packs ?? 0}` }))} />
        <TextField label={g.lineCols.packs} value={ld.packs} onChange={(v) => setLd({ ...ld, packs: v })} required maxLength={9} />
        <ConditionFields label={g.lineCols.condition} value={ld.condition} onChange={(v) => setLd({ ...ld, condition: v })} />
        <TextField label={zhCN.receiving.fields.weight} hint={g.fields.weightHint} value={ld.weight} onChange={(v) => setLd({ ...ld, weight: v })} maxLength={16} />
        <TextField label={zhCN.receiving.fields.volume} value={ld.volume} onChange={(v) => setLd({ ...ld, volume: v })} maxLength={16} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'hold')
    return (
      <CommandDialog {...common} title={g.actions.hold} description={g.notes.hold} path={`${base}/holds`}
        body={() => { const e = evidenceBody(ev); return typeof e === 'string' ? e : { reason: hold.reason, text: hold.text.trim(), evidence: e }; }}>
        <SelectField label={g.holdCols.reason} value={hold.reason} onChange={(v) => setHold({ ...hold, reason: v })} options={enums.options('phy.hold.reason').filter((o) => o.value !== 'SECURITY_SCREENING_FAILED')} />
        <TextField label={zhCN.receiving.fields.note} value={hold.text} onChange={(v) => setHold({ ...hold, text: v })} maxLength={500} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'close')
    return (
      <CommandDialog {...common} title={g.actions.close} description={g.notes.close} path={`${base}/close`}
        body={() => { const e = evidenceBody(ev); return typeof e === 'string' ? e : { evidence: e }; }}>
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'cancel')
    return (
      <CommandDialog {...common} title={g.actions.cancel} description={g.notes.cancel} path={`${base}/cancel`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <TextField label={zhCN.receiving.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
      </CommandDialog>
    );
  if (dialog === 'rework')
    return (
      <CommandDialog {...common} title={g.actions.rework} description={g.notes.rework} path={`${base}/rework`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <TextField label={zhCN.receiving.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
      </CommandDialog>
    );
  if (dialog === 'carrier')
    return (
      <CommandDialog {...common} title={g.actions.carrier} description={g.notes.carrier} path={`${base}/carrier-evidence`}
        body={() => {
          const m = missing([[g.carrierCols.transport, cf.transport]]); // no shipment: the whole master
          if (m) return m;
          if (!/^\d{1,9}$/.test(cf.pieces.trim())) return zhCN.orders.packsWhole;
          const wq = cf.weight.trim() ? weightOf(cf.weight, 'KGM') : undefined;
          if (typeof wq === 'string') return wq;
          const e = evidenceBody(ev);
          if (typeof e === 'string') return e;
          return { fact: cf.fact, ...(cf.shipment ? { shipment_id: cf.shipment } : {}), pieces: Number(cf.pieces), transport: cf.transport.trim().toUpperCase(), ...(wq ? { gross_weight: wq } : {}), evidence: e };
        }}>
        <SelectField label={g.carrierCols.fact} value={cf.fact} onChange={(v) => setCf({ ...cf, fact: v })} options={enums.options('phy.carrier.fact')} />
        <SelectField label={g.lineCols.shipment} value={cf.shipment} onChange={(v) => setCf({ ...cf, shipment: v })} empty={g.fields.wholeMaster}
          options={[...new Set((execution.lines ?? []).map((l) => l.shipment_id ?? ''))].map((s) => ({ value: s, label: s }))} />
        <TextField label={g.lineCols.packs} value={cf.pieces} onChange={(v) => setCf({ ...cf, pieces: v })} required maxLength={9} />
        <TextField label={zhCN.receiving.fields.weight} value={cf.weight} onChange={(v) => setCf({ ...cf, weight: v })} maxLength={16} />
        <TextField label={g.carrierCols.transport} hint={g.fields.transportHint} value={cf.transport} onChange={(v) => setCf({ ...cf, transport: v })} required maxLength={32} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if ('unload' in dialog)
    return (
      <CommandDialog {...common} title={`${g.actions.unload} ${g.lineCols.no} ${dialog.unload}`} description={g.notes.unload} path={`${base}/unloaded`}
        body={() => unloadedBody(dialog.unload, un, 'KGM', ev)}>
        <TextField label={g.lineCols.packs} value={un.packs} onChange={(v) => setUn({ ...un, packs: v })} required maxLength={9} />
        <SelectField label={g.fields.reversalReason} value={un.reason} onChange={(v) => setUn({ ...un, reason: v })} options={enums.options('phy.reversal.reason')} />
        <TextField label={zhCN.receiving.fields.weight} hint={g.fields.unloadWeightHint} value={un.weight} onChange={(v) => setUn({ ...un, weight: v })} maxLength={16} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if ('correct' in dialog)
    return (
      <CommandDialog {...common} title={`${g.actions.correct} ${g.lineCols.no} ${dialog.correct}`} description={g.notes.correct} path={`${base}/lines/${dialog.correct}/corrections`}
        body={() => {
          if (!/^\d{1,9}$/.test(corr.packs.trim()) || Number(corr.packs) < 1) return zhCN.orders.packsWhole;
          if (conditionOf(corr.from) === conditionOf(corr.to)) return zhCN.receiving.fields.sameCondition;
          return reasonProblem(corr.reason) ?? { from: conditionOf(corr.from), to: conditionOf(corr.to), packs: Number(corr.packs), reason: corr.reason.trim() };
        }}>
        <ConditionFields label={zhCN.receiving.fields.from} value={corr.from} onChange={(v) => setCorr({ ...corr, from: v })} />
        <ConditionFields label={zhCN.receiving.fields.to} value={corr.to} onChange={(v) => setCorr({ ...corr, to: v })} />
        <TextField label={g.lineCols.packs} value={corr.packs} onChange={(v) => setCorr({ ...corr, packs: v })} required maxLength={9} />
        <TextField label={zhCN.receiving.fields.reason} value={corr.reason} onChange={(v) => setCorr({ ...corr, reason: v })} required maxLength={500} />
      </CommandDialog>
    );
  if ('review' in dialog)
    return (
      <CommandDialog {...common} title={zhCN.receiving.actions.review} description={g.notes.review} path={`${base}/corrections/${dialog.review}/review`}
        body={() => (confirm === 'false' ? reasonProblem(reason) : null) ?? { confirm: confirm === 'true', note: reason.trim() }}>
        <SelectField label={zhCN.receiving.fields.decision} value={confirm} onChange={setConfirm} options={[{ value: 'true', label: zhCN.receiving.fields.confirm }, { value: 'false', label: zhCN.receiving.fields.reject }]} />
        <TextField label={zhCN.receiving.fields.note} value={reason} onChange={setReason} required={confirm === 'false'} maxLength={500} />
      </CommandDialog>
    );
  if ('release' in dialog)
    return (
      <CommandDialog {...common} title={g.actions.release} description={g.notes.release} path={`${base}/holds/${dialog.release}/release`}
        body={() => { const e = evidenceBody(ev); return typeof e === 'string' ? e : { evidence: e }; }}>
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if ('resolve' in dialog)
    return (
      <CommandDialog {...common} title={zhCN.receiving.actions.resolve} description={g.notes.resolve} path={`${base}/discrepancies/${dialog.resolve}/resolve`}
        body={() => (resolution === 'CLAIM_OPENED' && !reference.trim() ? zhCN.command.required(zhCN.receiving.fields.claimRef) : null) ?? reasonProblem(reason)
          ?? { resolution, reference: resolution === 'CLAIM_OPENED' ? reference.trim() : '', reason: reason.trim() }}>
        <SelectField label={g.discCols.resolution} value={resolution} onChange={setResolution} options={enums.options('phy.discrepancy.resolution').filter((o) => o.value !== 'FUL_REPLANNED')} />
        {resolution === 'CLAIM_OPENED' && <TextField label={zhCN.receiving.fields.claimRef} value={reference} onChange={setReference} required maxLength={128} />}
        <TextField label={zhCN.receiving.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={`${g.actions.unloadHouse} ${dialog.unloadHouse}`} description={g.notes.unloadHouse} path={`${base}/rework/unload`}
      body={() => { const e = evidenceBody(ev); return typeof e === 'string' ? e : { shipment_id: dialog.unloadHouse, evidence: e }; }}>
      <EvidenceFields value={ev} onChange={setEv} />
    </CommandDialog>
  );
}
