import { useMemo, useState, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { zhCN } from '../../i18n/zh-CN';
import { Timeline } from '../tracking/milestones';
import { ConsolidationExceptions } from '../exceptions/exceptions';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { LocationInput } from '../../components/LocationInput';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { EntityField, EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, QtyView, dayAfter, dayStart, localInstant, localValue, newId, useEntityFilter } from '../../components/Lists';
import { whyText } from '../todos/model';
import { LoadPlans, LoadUnits } from './loadunits';
import { OperationResult, type ExecutionOperation } from './operations';
import { NewBookingDialog, bookingTone } from './bookings';
import { ConsolProfitPanel } from '../finance/consol-profit';
import { ConsolidationCustoms } from '../customs/shipment';

// 集拼 (验收标准_阶段11_界面.md 十三 6, 7; F4, F5): the list, a new consolidation, and its workbench: the overview, the
// houses (attached in one step, changed to another consolidation in one step, detached and recorded in FUL, refreshed,
// ended when cancelled), the bookings and the capacity, and the documents, the cost pool and the exceptions read only.

const c = zhCN.consolidations;
const enc = encodeURIComponent;
type Summary = components['schemas']['phy.ConsolidationSummary'];
type Consolidation = components['schemas']['phy.Consolidation'];
type Version = components['schemas']['phy.ConsolidationVersion'];
type Member = components['schemas']['phy.Member'];
type Workbench = components['schemas']['bootstrap.ConsolidationWorkbench'];
type WorkbenchHouse = components['schemas']['bootstrap.WorkbenchHouse'];
type BookingSummary = components['schemas']['book.CarrierBookingSummary'];
type ShipmentSummary = components['schemas']['ful.ShipmentSummary'];
type Location = components['schemas']['kernel.LocationCode'];

export function stateTone(state?: string): 'neutral' | 'danger' | 'warning' | 'info' {
  return state === 'OPEN' ? 'info' : state === 'CLOSED' ? 'warning' : state === 'CANCELLED' ? 'danger' : 'neutral';
}

/** A place as people read it: the IATA code of an airport, else the UN/LOCODE. */
export function place(code?: Location | null, iata?: string): string {
  return iata || code?.code || '';
}

export interface ConsolidationsSearch {
  mode?: string;
  entity?: string;
  origin?: string;
  destination?: string;
  from?: string;
  until?: string;
  closed?: string;
}

/** The query of PHY's consolidation list (open ones, by planned departure; with `closed` the closed ones too). */
export function consolidationsParams(s: ConsolidationsSearch, entity: string): Record<string, string> {
  return {
    mode: s.mode ?? '',
    operating_legal_entity_id: entity,
    origin: (s.origin ?? '').trim().toUpperCase(),
    destination: (s.destination ?? '').trim().toUpperCase(),
    departure_from: dayStart(s.from ?? '') ?? '',
    departure_until: dayAfter(s.until ?? '') ?? '',
    and_closed: s.closed === '1' ? 'true' : '',
  };
}

const PAGE = 50;

/** The consolidation list's CSV: the header in the order of the cells (V2.182's review, M7). */
export const consolidationsCSVHeader = [c.cols.id, c.cols.kind, c.cols.mode, c.cols.route, c.cols.departure, c.cols.cutOff, c.cols.houses, c.cols.legalEntity];
export function consolidationsCSVCells(r: Summary): unknown[] {
  return [r.consolidation_id, r.kind, r.mode, `${place(r.origin, r.origin_iata)} → ${place(r.destination, r.destination_iata)}`, r.planned_departure, r.house_cut_off, r.live_houses, r.operating_legal_entity_id];
}

// PHY pages its list by planned departure, then id: the next page starts at the last row's departure, after its id
function useConsolidations(params: Record<string, string>) {
  const q = useInfiniteQuery({
    queryKey: ['consolidations', params],
    initialPageParam: null as null | { from: string; after: string },
    queryFn: async ({ pageParam, signal }) => {
      const qs = new URLSearchParams({ limit: String(PAGE) });
      for (const [k, v] of Object.entries(params)) if (v) qs.set(k, v);
      if (pageParam) {
        qs.set('departure_from', pageParam.from);
        qs.set('after', pageParam.after);
      }
      return (await getJSON<{ items?: Summary[] }>(`/v1/consolidations?${qs}`, signal)).data.items ?? [];
    },
    getNextPageParam: (last) => {
      const end = last[last.length - 1];
      return last.length === PAGE && end ? { from: end.planned_departure ?? '', after: end.consolidation_id ?? '' } : undefined;
    },
  });
  const rows = useMemo(() => q.data?.pages.flat() ?? [], [q.data]);
  return { q, rows, more: q.hasNextPage ? { loading: q.isFetchingNextPage, load: () => void q.fetchNextPage() } : undefined };
}

export function ConsolidationsPage() {
  const search = useSearch({ strict: false }) as ConsolidationsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const [typed, setTyped] = useState({ origin: search.origin ?? '', destination: search.destination ?? '', from: search.from ?? '', until: search.until ?? '' });
  const type = (k: keyof typeof typed) => (v: string) => setTyped((t) => ({ ...t, [k]: v }));
  const [creating, setCreating] = useState(false);
  const list = useConsolidations(consolidationsParams(search, entity.value));
  const set = (patch: Partial<ConsolidationsSearch>) => void navigate({ to: '/consolidations', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<Summary>[]>(
    () => [
      { id: 'id', header: c.cols.id, accessorFn: (r) => r.consolidation_id ?? '', cell: (x) => <Link to="/consolidations/$id" params={{ id: x.row.original.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.consolidation_id}</Link> },
      { id: 'kind', header: c.cols.kind, accessorFn: (r) => enums.name('phy.consolidation.kind', r.kind) },
      { id: 'route', header: c.cols.route, accessorFn: (r) => `${place(r.origin, r.origin_iata)} → ${place(r.destination, r.destination_iata)}` },
      { id: 'departure', header: c.cols.departure, accessorFn: (r) => r.planned_departure ?? '', cell: (x) => <DateTime at={x.row.original.planned_departure} kind="planned" /> },
      { id: 'cutOff', header: c.cols.cutOff, accessorFn: (r) => r.house_cut_off ?? '', cell: (x) => <DateTime at={x.row.original.house_cut_off} /> },
      { id: 'houses', header: c.cols.houses, accessorFn: (r) => r.live_houses ?? 0, sortFn: 'basic' },
      { id: 'legalEntity', header: c.cols.legalEntity, accessorFn: (r) => r.operating_legal_entity_id ?? '' },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={c.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterSelect label={c.cols.mode} value={search.mode ?? ''} onChange={(v) => set({ mode: v })} options={enums.options('phy.mode')} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={c.origin} value={typed.origin} onChange={type('origin')} width="w-24" />
          <FilterText label={c.destination} value={typed.destination} onChange={type('destination')} width="w-24" />
          <FilterText label={c.departsFrom} value={typed.from} onChange={type('from')} type="date" />
          <FilterText label={c.departsUntil} value={typed.until} onChange={type('until')} type="date" />
          <label className="flex items-center gap-2 h-9"><input type="checkbox" checked={search.closed === '1'} onChange={(e) => set({ closed: e.target.checked ? '1' : '' })} />{c.andClosed}</label>
        </FilterForm>
      }
      actions={allowed('phy:CreateConsolidation') && (
        <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setCreating(true)}>{c.newConsolidation}</Button>
      )}>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{c.listNote}</p>
      <DataTable caption={c.title} columns={columns} rows={list.rows} rowKey={(r) => r.consolidation_id ?? ''} more={list.more} widthsKey="consolidations"
        csv={{ name: `${c.title}.csv`, header: consolidationsCSVHeader, cells: consolidationsCSVCells }} />
      {creating && <NewConsolidationDialog onClose={() => setCreating(false)} />}
    </ListLayout>
  );
}

/** A route's place: an IATA airport (AIR) or a UN/LOCODE (SEA), as PHY takes it. */
function locationOf(mode: string, code: string): Location | undefined {
  const v = code.trim().toUpperCase();
  if (!v) return undefined;
  return mode === 'AIR' ? { scheme: 'IATA', code: v } : { scheme: 'UNLOCODE', code: v };
}

function RouteFields({ mode, origin, destination, setOrigin, setDestination }: { mode: string; origin: string; destination: string; setOrigin: (v: string) => void; setDestination: (v: string) => void }) {
  return mode === 'AIR' ? (
    <>
      <TextField label={c.fields.originAirport} hint={c.fields.airportHint} value={origin} onChange={setOrigin} required maxLength={3} />
      <TextField label={c.fields.destinationAirport} hint={c.fields.airportHint} value={destination} onChange={setDestination} required maxLength={3} />
    </>
  ) : (
    <>
      <LocationInput label={c.origin} value={origin} onChange={setOrigin} />
      <LocationInput label={c.destination} value={destination} onChange={setDestination} />
    </>
  );
}

function NewConsolidationDialog({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const current = useLegalEntity();
  const [id, setId] = useState(() => newId('CON'));
  const [mode, setMode] = useState('AIR');
  const [kind, setKind] = useState('AIR_CONSOL');
  const [entity, setEntity] = useState(current);
  const [origin, setOrigin] = useState('');
  const [destination, setDestination] = useState('');
  const [departure, setDeparture] = useState('');
  const [cutOff, setCutOff] = useState('');
  const kinds = enums.options('phy.consolidation.kind').filter((o) => (mode === 'AIR' ? o.value === 'AIR_CONSOL' : o.value !== 'AIR_CONSOL'));
  return (
    <CommandDialog open onOpenChange={(v) => !v && onClose()} title={c.newConsolidation} path="/v1/consolidations"
      body={() => {
        const m = missing([[c.fields.id, id], [zhCN.lists.legalEntity, entity], [c.origin, origin], [c.destination, destination], [c.fields.departure, departure], [c.fields.cutOff, cutOff]]);
        if (m) return m;
        const d = localInstant(departure);
        const k = localInstant(cutOff);
        if (!d || !k) return c.notATime;
        return { consolidation_id: id.trim(), mode, kind, operating_legal_entity_id: entity, origin: locationOf(mode, origin), destination: locationOf(mode, destination), planned_departure: d, house_cut_off: k };
      }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['consolidations'] }); void navigate({ to: '/consolidations/$id', params: { id: id.trim() } }); }}>
      <TextField label={c.fields.id} value={id} onChange={setId} required maxLength={64} />
      <SelectField label={c.cols.mode} value={mode} onChange={(v) => { setMode(v); setKind(v === 'AIR' ? 'AIR_CONSOL' : 'SEA_LCL_OWN'); setOrigin(''); setDestination(''); }} options={enums.options('phy.mode')} />
      <SelectField label={c.cols.kind} value={kind} onChange={setKind} options={kinds} />
      <EntityField value={entity} onChange={setEntity} />
      <RouteFields mode={mode} origin={origin} destination={destination} setOrigin={setOrigin} setDestination={setDestination} />
      <DateTimeField label={c.fields.departure} value={departure} onChange={setDeparture} />
      <DateTimeField label={c.fields.cutOff} value={cutOff} onChange={setCutOff} />
    </CommandDialog>
  );
}

// --- the workbench ---

export const consolidationQuery = (id: string) => ({
  queryKey: ['consolidation', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(id)}`, signal),
});

type ConsolDialog =
  | null
  | 'amend'
  | 'cancel'
  | 'close'
  | 'reconcile'
  | 'reopen'
  | 'reopenReconciliation'
  | 'attach'
  | 'newBooking'
  | { detach: Member }
  | { recordDetach: string }
  | { transfer: Member }
  | { refresh: Member }
  | { endCancelled: Member };

export function ConsolidationPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const consol = useQuery(consolidationQuery(id));
  const bench = useQuery({ queryKey: ['consolidation', id, 'workbench'], queryFn: ({ signal }) => getJSON<Workbench>(`/v1/consolidations/${enc(id)}/workbench`, signal) });
  const [dialog, setDialog] = useState<ConsolDialog>(null);
  const [operation, setOperation] = useState<ExecutionOperation | null>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['consolidation', id] });
    void qc.invalidateQueries({ queryKey: ['consolidations'] });
    void qc.invalidateQueries({ queryKey: ['carrier-bookings'] });
  };
  if (consol.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (consol.isError) return <div className="p-4"><ProblemView error={consol.error} onRetry={() => void consol.refetch()} /></div>;
  const x = consol.data.data;
  const v = x.current ?? ({} as Version);
  const state = x.state ?? '';
  const action = (label: string, perm: string, d: ConsolDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  const w = bench.data?.data;
  const benchState = (render: (w: Workbench) => ReactNode): ReactNode =>
    bench.isPending ? <LoadingState title={zhCN.states.loading} /> : bench.isError ? <ProblemView error={bench.error} onRetry={() => void bench.refetch()} /> : render(bench.data.data);
  const notes = w && ((w.unavailable ?? []).length > 0 || (w.omitted ?? []).length > 0) && (
    <p role="status" className="mb-3 text-idpxyz-textMuted">{c.partial([...(w.unavailable ?? []), ...(w.omitted ?? [])].join(zhCN.sep))}</p>
  );
  const overview = () => (
    <>
      {notes}
      {operation && <OperationResult operation={operation} onClose={() => setOperation(null)} />}
      <Section title={c.tabs.overview}>
        <Facts rows={[
          [c.facts.state, <Coded key="s" code={state} name={enums.name('phy.consolidation.state', state)} />],
          [c.cols.kind, enums.name('phy.consolidation.kind', x.kind)],
          [c.cols.route, `${place(v.origin, v.origin_iata)} → ${place(v.destination, v.destination_iata)}`],
          [c.cols.departure, <DateTime key="d" at={v.planned_departure} kind="planned" />],
          [c.cols.cutOff, <DateTime key="k" at={v.house_cut_off} />],
          [c.cols.legalEntity, x.operating_legal_entity_id],
          [c.cols.houses, <Link key="h" to="/consolidations/$id" params={{ id }} search={{ tab: 'houses' } as Record<string, unknown>} replace className="text-idpxyz-accent underline">{String((x.members ?? []).length)}</Link>],
        ]} />
      </Section>
      {benchState((wb) => (
        <>
          <Section title={c.capacity}>
            <Facts rows={[
              [c.cap.booked, c.cap.figures(wb.capacity?.booked_pieces ?? 0, qtyLabel(wb.capacity?.booked_gross_weight))],
              [c.cap.planned, c.cap.figures(wb.capacity?.planned_pieces ?? 0, qtyLabel(wb.capacity?.planned_gross_weight))],
              [c.cap.short, <Link key="s" to="/consolidations/$id" params={{ id }} search={{ tab: 'bookings' } as Record<string, unknown>} replace className="text-idpxyz-accent underline">{c.cap.figures(wb.capacity?.short_pieces ?? 0, qtyLabel(wb.capacity?.short_gross_weight))}</Link>],
            ]} />
          </Section>
          <Section title={c.toDos}>
            {(wb.to_dos ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{c.noToDos}</p> : (
              <ul className="list-disc pl-6 flex flex-col gap-1">{(wb.to_dos ?? []).map((t, i) => <li key={i}>{whyText(t)}</li>)}</ul>
            )}
          </Section>
        </>
      ))}
    </>
  );
  const live = state === 'OPEN' || state === 'CLOSED';
  const tabs = [
    { id: 'overview', label: c.tabs.overview, content: overview },
    {
      id: 'houses', label: c.tabs.houses,
      content: () => (
        <>
          {operation && <OperationResult operation={operation} onClose={() => setOperation(null)} />}
          <Section title={c.tabs.houses} actions={allowed('ful:RecordConsolAttachment') ? action(c.actions.attach, 'phy:AttachHouse', 'attach', state === 'OPEN') : null}>
            <HousesTable members={x.members ?? []} houses={w?.houses ?? []} live={live} open={state === 'OPEN'} onDialog={setDialog} />
          </Section>
        </>
      ),
    },
    {
      id: 'bookings', label: c.tabs.bookings,
      content: () => (
        <Section title={c.tabs.bookings} actions={action(c.actions.newBooking, 'book:DraftCarrierBooking', 'newBooking', live)}>
          <ConsolidationBookings id={id} capacity={w?.bookings ?? []} />
          {benchState((wb) => <UldCounts wb={wb} />)}
          {/* V2.185: the units planned and a booking's load plan (十六 5) */}
          <LoadUnits consol={x} revision={consol.data.etag} done={refresh} />
          {x.mode === 'AIR' && <LoadPlans consolidation={id} />}
        </Section>
      ),
    },
    {
      id: 'documents', label: c.tabs.documents,
      content: () => benchState((wb) => (
        <>
          <Section title={c.movements}>
            <DataTable caption={c.movements} rows={wb.movements ?? []} rowKey={(m) => m.movement_id ?? ''}
              columns={[
                { id: 'movement', header: c.mvCols.movement, accessorFn: (m) => m.movement_id ?? '',
                  // the movement's own page (V2.183, 十四 10)
                  cell: (x) => <Link to={x.row.original.mode === 'AIR' ? '/air-movements/$id' : '/ocean-movements/$id'} params={{ id: x.row.original.movement_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.movement_id}</Link> },
                { id: 'mode', header: c.mvCols.mode, accessorFn: (m) => enums.name('phy.mode', m.mode) },
                { id: 'master', header: c.mvCols.master, accessorFn: (m) => m.master_bill ?? '' },
                { id: 'booking', header: c.mvCols.booking, accessorFn: (m) => m.booking_id ?? '' },
                { id: 'state', header: c.mvCols.state, accessorFn: (m) => enums.name(m.mode === 'SEA' ? 'sea.movement.state' : 'air.movement.state', m.state) },
              ]} />
          </Section>
          <Section title={c.documents}>
            <DataTable caption={c.documents} rows={wb.documents ?? []} rowKey={(d) => d.document_id ?? ''}
              columns={[
                // the document's own page (V2.186, 十七 14)
                { id: 'number', header: c.docCols.number, accessorFn: (d) => d.number || d.document_id || '',
                  cell: (x) => <Link to="/documents/$id" params={{ id: x.row.original.document_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.number || x.row.original.document_id}</Link> },
                { id: 'kind', header: c.docCols.kind, accessorFn: (d) => enums.name('doc.kind', d.kind) },
                { id: 'state', header: c.docCols.state, accessorFn: (d) => enums.name('doc.state', d.state) },
                { id: 'version', header: c.docCols.version, accessorFn: (d) => d.current_version ?? 0, sortFn: 'basic' },
              ]} />
          </Section>
          {/* V2.192: where each house's customs, manifest and release stand (二十三 16) */}
          <ConsolidationCustoms shipments={(x.members ?? []).map((m) => m.shipment_id ?? '').filter(Boolean)} />
        </>
      )),
    },
    // V2.187: the consolidation's milestones, inherited by its houses
    ...(allowed('evt:Read') ? [{ id: 'milestones', label: zhCN.menu.items.milestones, content: () => <Timeline kind="CONSOLIDATION" id={id} /> }] : []),
    {
      // V2.191: the consolidation's cost pool and profit, for those who may see costs (二十二 17)
      id: 'money', label: c.tabs.money,
      content: () => (allowed('fin:ReadProfit') ? <ConsolProfitPanel consolidation={id} live={state !== 'CANCELLED'} /> : benchState((wb) => (
        <Section title={c.tabs.money}>
          {wb.pool ? <Facts rows={[[c.pool.id, wb.pool.pool_id], [c.pool.state, enums.name('fin.pool.state', wb.pool.state)], [c.pool.pending, String(wb.pool.pending_items ?? 0)]]} /> : <p className="text-idpxyz-textMuted">{c.pool.none}</p>}
          <p className="mt-2 text-[13px] text-idpxyz-textMuted">{zhCN.finance.noCostRight}</p>
        </Section>
      ))),
    },
    {
      id: 'audit', label: c.tabs.audit,
      content: () => (
        <>
          {/* V2.188: the cases, the customers' date answers and the pieces offloaded, of this consolidation (十九 6–8) */}
          <ConsolidationExceptions id={id} toDos={bench.isPending ? undefined : !w || (w.unavailable ?? []).includes('EVT') ? null : (w.to_dos ?? [])}
            cut={(w?.truncated ?? []).includes('EVT exception cases')} />
          {benchState((wb) => (
            <Section title={c.discrepancies}>
              <DataTable caption={c.discrepancies} rows={wb.discrepancies ?? []} rowKey={(d) => `${d.lot_id || d.execution_id}-${d.discrepancy_no}`}
                columns={[
                  { id: 'shipment', header: c.dCols.shipment, accessorFn: (d) => d.shipment_id ?? '' },
                  { id: 'kind', header: c.dCols.kind, accessorFn: (d) => enums.name(d.lot_id ? 'phy.discrepancy.kind' : 'phy.loading.discrepancy', d.kind) },
                  // a lot's discrepancy opens the lot on the receiving desk (V2.184, 十五 8), a load execution's its page (V2.188)
                  { id: 'where', header: zhCN.shipments.lots.where, accessorFn: (d) => d.lot_id || d.execution_id || '',
                    cell: (r) => (r.row.original.lot_id ? <Link to="/cargo-lots/$id" params={{ id: r.row.original.lot_id }} className="text-idpxyz-accent underline">{r.row.original.lot_id}</Link>
                      : r.row.original.execution_id ? <Link to="/load-executions/$id" params={{ id: r.row.original.execution_id }} search={{ tab: 'holds' } as Record<string, unknown>} className="text-idpxyz-accent underline">{r.row.original.execution_id}</Link> : null) },
                  { id: 'figures', header: c.dCols.figures, accessorFn: (d) => c.dCols.expectedObserved(d.expected ?? 0, d.observed ?? 0, d.unit ?? '') },
                  { id: 'raised', header: c.dCols.raised, accessorFn: (d) => d.raised_at ?? '', cell: (r) => <DateTime at={r.row.original.raised_at} /> },
                ]} />
            </Section>
          ))}
          <Section title={c.history}>
            <DataTable caption={c.history} rows={[...(x.versions ?? [])].reverse()} rowKey={(r) => String(r.version)}
              columns={[
                { id: 'version', header: c.hCols.version, accessorFn: (r) => r.version ?? 0, sortFn: 'basic' },
                { id: 'change', header: c.hCols.change, accessorFn: (r) => enums.name('phy.consolidation.change', r.change) },
                { id: 'route', header: c.cols.route, accessorFn: (r) => `${place(r.origin, r.origin_iata)} → ${place(r.destination, r.destination_iata)}` },
                { id: 'departure', header: c.cols.departure, accessorFn: (r) => r.planned_departure ?? '', cell: (r) => <DateTime at={r.row.original.planned_departure} /> },
                { id: 'reason', header: c.hCols.reason, accessorFn: (r) => r.reason ?? '' },
                { id: 'at', header: c.hCols.at, accessorFn: (r) => r.entered_at ?? '', cell: (r) => <DateTime at={r.row.original.entered_at} /> },
              ]} />
          </Section>
        </>
      ),
    },
  ];
  return (
    <>
      <DetailPage back={{ to: '/consolidations', label: c.title }} title={x.consolidation_id ?? id}
        subtitle={`${enums.name('phy.consolidation.kind', x.kind)} · ${place(v.origin, v.origin_iata)} → ${place(v.destination, v.destination_iata)}`}
        status={<Tag tone={stateTone(state)}>{enums.name('phy.consolidation.state', state)}</Tag>}
        actions={[
          action(c.actions.amend, 'phy:AmendConsolidation', 'amend', live),
          action(c.actions.close, 'phy:CloseConsolidation', 'close', state === 'OPEN'),
          action(c.actions.reopen, 'phy:ReopenConsolidation', 'reopen', state === 'CLOSED'),
          action(c.actions.reconcile, 'phy:ReconcileConsolidation', 'reconcile', state === 'CLOSED'),
          action(c.actions.reopenReconciliation, 'phy:ReopenReconciliation', 'reopenReconciliation', state === 'RECONCILED'),
          action(c.actions.cancel, 'phy:CancelConsolidation', 'cancel', state === 'OPEN'),
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : tabs[0]?.id}
        onTab={(t) => void navigate({ to: '/consolidations/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true })} />
      <ConsolCommands key={JSON.stringify(dialog)} consol={x} revision={consol.data.etag} dialog={dialog} setDialog={setDialog} close={() => setDialog(null)} done={refresh}
        onOperation={(op) => { setOperation(op); refresh(); }} />
    </>
  );
}

function qtyLabel(q?: { unit?: string; amount?: number } | null): string {
  if (!q?.unit) return '';
  return q.unit === 'KGM' ? zhCN.lists.qty.kgOf(q.amount ?? 0) : `${q.amount ?? 0} ${q.unit}`;
}

function UldCounts({ wb }: { wb: Workbench }) {
  const ulds = wb.capacity?.ulds ?? [];
  if (ulds.length === 0) return null;
  return (
    <DataTable caption={c.ulds} rows={ulds} rowKey={(u) => u.type ?? ''}
      columns={[
        { id: 'type', header: c.uldCols.type, accessorFn: (u) => u.type ?? '' },
        { id: 'booked', header: c.uldCols.booked, accessorFn: (u) => u.booked ?? 0, sortFn: 'basic' },
        { id: 'planned', header: c.uldCols.planned, accessorFn: (u) => u.planned ?? 0, sortFn: 'basic' },
        { id: 'built', header: c.uldCols.built, accessorFn: (u) => u.built ?? 0, sortFn: 'basic' },
        { id: 'short', header: c.uldCols.short, accessorFn: (u) => u.short ?? 0, sortFn: 'basic' },
      ]} />
  );
}

function ConsolidationBookings({ id, capacity }: { id: string; capacity: Workbench['bookings'] }) {
  const enums = useEnums();
  const q = useQuery({
    queryKey: ['carrier-bookings', { consolidation_id: id }],
    queryFn: async ({ signal }) => (await getJSON<{ items?: BookingSummary[] }>(`/v1/carrier-bookings?consolidation_id=${enc(id)}&limit=200`, signal)).data.items ?? [],
  });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.isError) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  return (
    <DataTable caption={c.tabs.bookings} rows={q.data} rowKey={(b) => b.booking_id ?? ''}
      columns={[
        { id: 'id', header: c.bkCols.id, accessorFn: (b) => b.booking_id ?? '', cell: (r) => <Link to="/bookings/$id" params={{ id: r.row.original.booking_id ?? '' }} className="text-idpxyz-accent underline">{r.row.original.booking_id}</Link> },
        { id: 'status', header: c.bkCols.status, accessorFn: (b) => enums.name('book.status', b.status), cell: (r) => <Tag tone={bookingTone(r.row.original.status)}>{enums.name('book.status', r.row.original.status)}</Tag> },
        { id: 'carrier', header: c.bkCols.carrier, accessorFn: (b) => b.carrier_party_id ?? '' },
        { id: 'mawb', header: c.bkCols.mawb, accessorFn: (b) => b.mawb_number ?? '' },
        // the confirmed capacity's lines, each its own: they are not added up (criterion 7)
        { id: 'capacity', header: c.bkCols.capacity, enableSorting: false, accessorFn: () => '',
          cell: (r) => (capacity ?? []).find((wb) => wb.booking_id === r.row.original.booking_id)?.lines?.map((l) => c.bkCols.line(l.line ?? 0, l.pieces ?? 0, qtyLabel(l.gross_weight))).join(zhCN.sep) || <Unset /> },
      ]} />
  );
}

function HousesTable({ members, houses, live, open, onDialog }: { members: Member[]; houses: WorkbenchHouse[]; live: boolean; open: boolean; onDialog: (d: ConsolDialog) => void }) {
  const allowed = useCan();
  const enums = useEnums();
  const byShipment = new Map(houses.map((h) => [h.shipment_id ?? '', h]));
  const columns = useMemo<Column<Member>[]>(
    () => [
      { id: 'shipment', header: c.hsCols.shipment, accessorFn: (m) => m.shipment_id ?? '', cell: (r) => <Link to="/shipments/$id" params={{ id: r.row.original.shipment_id ?? '' }} className="text-idpxyz-accent underline">{r.row.original.shipment_id}</Link> },
      { id: 'packs', header: c.hsCols.packs, accessorFn: (m) => m.packs ?? 0, sortFn: 'basic' },
      { id: 'weight', header: c.hsCols.weight, enableSorting: false, accessorFn: () => '', cell: (r) => <QtyView q={r.row.original.gross_weight} /> },
      { id: 'volume', header: c.hsCols.volume, enableSorting: false, accessorFn: () => '', cell: (r) => <QtyView q={r.row.original.volume} /> },
      { id: 'plan', header: c.hsCols.plan, accessorFn: (m) => m.plan_version ?? 0, sortFn: 'basic' },
      { id: 'loaded', header: c.hsCols.loaded, enableSorting: false, accessorFn: () => '', cell: (r) => String(byShipment.get(r.row.original.shipment_id ?? '')?.loaded_packs ?? '') },
      { id: 'stage', header: c.hsCols.stage, enableSorting: false, accessorFn: () => '', cell: (r) => { const st = byShipment.get(r.row.original.shipment_id ?? '')?.execution_status; return st ? enums.name('ful.execution.status', st) : <Unset />; } },
      { id: 'bills', header: c.hsCols.bills, enableSorting: false, accessorFn: () => '', cell: (r) => (byShipment.get(r.row.original.shipment_id ?? '')?.house_bills ?? []).map((b) => b.number).join(zhCN.sep) || <Unset /> },
      { id: 'attached', header: c.hsCols.attached, accessorFn: (m) => m.attached_at ?? '', cell: (r) => <DateTime at={r.row.original.attached_at} /> },
      {
        id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
        cell: (r) => {
          const m = r.row.original;
          return (
            <div className="flex flex-wrap items-center gap-1">
              {allowed('fin:Read') && <Link to="/jobs" search={{ shipment: m.shipment_id, entity: 'ALL' } as Record<string, unknown>} className="px-1 text-[13px] text-idpxyz-accent underline">{zhCN.finance.jobs.title}</Link>}
              {/* both halves or neither: PHY's and FUL's permission (V2.182's review, M8) */}
              {live && allowed('phy:DetachHouse') && allowed('ful:RecordConsolDetachment') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ detach: m })}>{c.actions.detach}</Button>}
              {live && allowed('phy:TransferHouse') && allowed('ful:RecordConsolAttachment') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ transfer: m })}>{c.actions.transfer}</Button>}
              {open && allowed('phy:RefreshHouseIntent') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ refresh: m })}>{c.actions.refresh}</Button>}
              {live && allowed('phy:EndMembershipForCancelledShipment') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ endCancelled: m })}>{c.actions.endCancelled}</Button>}
            </div>
          );
        },
      },
    ],
    [houses, live, open, enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return <DataTable caption={c.tabs.houses} columns={columns} rows={members} rowKey={(m) => m.shipment_id ?? ''} widthsKey="consolidation-houses" />;
}

interface Common {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  revision: string | null;
  onDone: () => void;
  onReload: () => void;
}

function ConsolCommands({ consol, revision, dialog, setDialog, close, done, onOperation }: {
  consol: Consolidation; revision: string | null; dialog: ConsolDialog; setDialog: (d: ConsolDialog) => void; close: () => void; done: () => void; onOperation: (op: ExecutionOperation) => void;
}) {
  const enums = useEnums();
  const qc = useQueryClient();
  const id = consol.consolidation_id ?? '';
  const base = `/v1/consolidations/${enc(id)}`;
  const v = consol.current ?? ({} as Version);
  const mode = consol.mode ?? 'AIR';
  const [reason, setReason] = useState('');
  const [origin, setOrigin] = useState(mode === 'AIR' ? (v.origin_iata ?? '') : (v.origin?.code ?? ''));
  const [destination, setDestination] = useState(mode === 'AIR' ? (v.destination_iata ?? '') : (v.destination?.code ?? ''));
  const [departure, setDeparture] = useState(localValue(v.planned_departure));
  const [cutOff, setCutOff] = useState(localValue(v.house_cut_off));
  const [shipment, setShipment] = useState('');
  const [houseBill, setHouseBill] = useState('');
  const [membershipReason, setMembershipReason] = useState('CUSTOMER_REQUEST');
  const [reasonText, setReasonText] = useState('');
  const [target, setTarget] = useState('');
  // the shipments that may be attached: PLANNED, of the consolidation's legal entity and route, departing then
  const candidates = useQuery({
    queryKey: ['shipments', 'attachable', id],
    queryFn: async ({ signal }) => {
      const qs = new URLSearchParams({ status: 'PLANNED', legal_entity_id: consol.operating_legal_entity_id ?? '', origin: v.origin?.code ?? '', destination: v.destination?.code ?? '', limit: '200' });
      if (v.planned_departure) {
        qs.set('departs_from', v.planned_departure);
        qs.set('departs_until', new Date(Date.parse(v.planned_departure) + 60_000).toISOString());
      }
      // the consolidation's own houses are not offered again
      const members = new Set((consol.members ?? []).map((m) => m.shipment_id));
      // and only those whose latest plan is confirmed, in the consolidation's mode (V2.182's review, L4)
      return ((await getJSON<{ items?: ShipmentSummary[] }>(`/v1/shipments?${qs}`, signal)).data.items ?? []).filter((x) => !members.has(x.shipment_id) && x.confirmed && x.transport_mode === mode);
    },
    enabled: dialog === 'attach',
  });
  // the other open consolidations of the same route and legal entity, for a house to change to
  const others = useQuery({
    queryKey: ['consolidations', 'targets', id],
    queryFn: async ({ signal }) => {
      const qs = new URLSearchParams({ mode, operating_legal_entity_id: consol.operating_legal_entity_id ?? '', origin: v.origin?.code ?? '', destination: v.destination?.code ?? '', limit: '200' });
      return ((await getJSON<{ items?: Summary[] }>(`/v1/consolidations?${qs}`, signal)).data.items ?? []).filter((s) => s.consolidation_id !== id);
    },
    enabled: typeof dialog === 'object' && dialog !== null && 'transfer' in dialog,
  });
  const common: Common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  const membershipFields = (
    <>
      <SelectField label={c.fields.membershipReason} value={membershipReason} onChange={setMembershipReason} options={enums.options('phy.membership.reason').filter((o) => o.value !== 'SHIPMENT_CANCELLED')} />
      <TextField label={c.fields.reasonText} hint={c.fields.reasonTextHint} value={reasonText} onChange={setReasonText} maxLength={500} />
    </>
  );
  const membershipBody = () => (membershipReason === 'OTHER' && !reasonText.trim() ? zhCN.command.required(c.fields.reasonText) : { reason: membershipReason, reason_text: reasonText.trim() });
  // a house's membership revision as the consolidation now stands: after 重新读取 the next send takes the new one
  // (V2.182's review, M5)
  const membershipOf = (m: Member) => (consol.members ?? []).find((x) => x.shipment_id === m.shipment_id)?.membership_revision ?? m.membership_revision;
  if (dialog === 'amend')
    return (
      <CommandDialog {...common} title={c.actions.amend} path={`${base}/amend`}
        body={() => {
          const d = localInstant(departure);
          const k = localInstant(cutOff);
          if (!d || !k) return c.notATime;
          return missing([[c.origin, origin], [c.destination, destination]]) ?? reasonProblem(reason) ?? { origin: locationOf(mode, origin), destination: locationOf(mode, destination), planned_departure: d, house_cut_off: k, reason: reason.trim() };
        }}>
        <RouteFields mode={mode} origin={origin} destination={destination} setOrigin={setOrigin} setDestination={setDestination} />
        <DateTimeField label={c.fields.departure} value={departure} onChange={setDeparture} />
        <DateTimeField label={c.fields.cutOff} value={cutOff} onChange={setCutOff} />
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (dialog === 'cancel' || dialog === 'reopen' || dialog === 'reopenReconciliation') {
    const path = { cancel: 'cancel', reopen: 'reopen', reopenReconciliation: 'reopen-reconciliation' }[dialog];
    return (
      <CommandDialog {...common} title={c.actions[dialog]} path={`${base}/${path}`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <p>{c.notes[dialog]}</p>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  }
  if (dialog === 'close')
    return (
      <CommandDialog {...common} title={c.actions.close} path={`${base}/close`} body={() => ({ overrun_reason: reason.trim() })}>
        <p>{c.notes.close}</p>
        <TextField label={c.fields.overrunReason} hint={c.fields.overrunHint} value={reason} onChange={setReason} maxLength={500} />
      </CommandDialog>
    );
  if (dialog === 'reconcile')
    return (
      <CommandDialog {...common} title={c.actions.reconcile} path={`${base}/reconcile`} body={() => ({})}>
        <p>{c.notes.reconcile}</p>
      </CommandDialog>
    );
  if (dialog === 'newBooking') return <NewBookingDialog onClose={close} consolidation={{ id, mode, legalEntity: consol.operating_legal_entity_id ?? '' }} />;
  if (dialog === 'attach')
    return (
      <CommandDialog {...common} revision={undefined} subject={id} title={c.actions.attach} description={c.notes.attach} path="/v1/operations/attach-house"
        body={() => missing([[c.fields.shipment, shipment]]) ?? { consolidation_id: id, shipment_id: shipment.trim(), ...(houseBill.trim() ? { house_bill: houseBill.trim() } : {}) }}
        onDone={(a: Answer<unknown>) => { onOperation(a.data as ExecutionOperation); close(); }}>
        <SelectField label={c.fields.shipment} value={shipment} onChange={setShipment} empty="" hint={candidates.isSuccess && candidates.data.length === 0 ? c.noCandidates : undefined}
          options={(candidates.data ?? []).map((s) => ({ value: s.shipment_id ?? '', label: c.candidate(s.shipment_id ?? '', s.customer_party_id ?? '', s.packs ?? 0) }))} />
        <TextField label={c.fields.houseBill} hint={c.fields.houseBillHint} value={houseBill} onChange={setHouseBill} maxLength={32} />
      </CommandDialog>
    );
  if ('transfer' in dialog) {
    const m = dialog.transfer;
    return (
      <CommandDialog {...common} revision={undefined} subject={m.shipment_id} title={`${c.actions.transfer} ${m.shipment_id}`} description={c.notes.transfer} path="/v1/operations/change-consolidation"
        body={() => { if (!target) return zhCN.command.required(c.fields.target); const b = membershipBody(); return typeof b === 'string' ? b : { consolidation_id: id, shipment_id: m.shipment_id, to_consolidation_id: target, ...b }; }}
        onDone={(a: Answer<unknown>) => { onOperation(a.data as ExecutionOperation); close(); }}>
        <SelectField label={c.fields.target} value={target} onChange={setTarget} empty="" hint={others.isSuccess && others.data.length === 0 ? c.noTargets : undefined}
          options={(others.data ?? []).map((s) => ({ value: s.consolidation_id ?? '', label: c.target(s.consolidation_id ?? '', s.planned_departure ?? '') }))} />
        {membershipFields}
      </CommandDialog>
    );
  }
  if ('detach' in dialog) {
    const m = dialog.detach;
    return (
      <CommandDialog {...common} revision={undefined} title={`${c.actions.detach} ${m.shipment_id}`} description={c.notes.detach} path={`${base}/houses/${enc(m.shipment_id ?? '')}/detach`}
        body={() => { const b = membershipBody(); return typeof b === 'string' ? b : { expected_membership_revision: membershipOf(m), ...b }; }}
        onDone={() => { done(); setDialog({ recordDetach: m.shipment_id ?? '' }); }}>
        {membershipFields}
      </CommandDialog>
    );
  }
  if ('recordDetach' in dialog) return <RecordDetachDialog shipmentId={dialog.recordDetach} consolidationId={id} close={close} done={() => { done(); void qc.invalidateQueries({ queryKey: ['shipment', dialog.recordDetach] }); }} />;
  if ('refresh' in dialog || 'endCancelled' in dialog) {
    const m = 'refresh' in dialog ? dialog.refresh : dialog.endCancelled;
    const what = 'refresh' in dialog ? 'refresh' : 'endCancelled';
    return (
      <CommandDialog {...common} revision={undefined} title={`${c.actions[what]} ${m.shipment_id}`} path={`${base}/houses/${enc(m.shipment_id ?? '')}/${what === 'refresh' ? 'refresh' : 'end-cancelled'}`}
        body={() => ({ expected_membership_revision: membershipOf(m) })}>
        <p>{c.notes[what]}</p>
      </CommandDialog>
    );
  }
  return null;
}

// FUL records that the house left (its own read of PHY's membership decides): the second half of a detach
export function RecordDetachDialog({ shipmentId, consolidationId, close, done }: { shipmentId: string; consolidationId: string; close: () => void; done: () => void }) {
  const shipment = useQuery({ queryKey: ['shipment', shipmentId], queryFn: ({ signal }) => getJSON<unknown>(`/v1/shipments/${enc(shipmentId)}`, signal) });
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} title={c.actions.recordDetach} description={c.notes.recordDetach(shipmentId, consolidationId)}
      path={`/v1/shipments/${enc(shipmentId)}/consol-detachments`} revision={() => shipment.data?.etag ?? null} onDone={done} onReload={() => void shipment.refetch()}
      body={() => (shipment.data ? { consolidation_id: consolidationId } : zhCN.states.loading)}>
      <p>{c.notes.recordDetachWhy}</p>
    </CommandDialog>
  );
}
