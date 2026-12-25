import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { ShipmentDocuments } from '../documents/movement';
import { ShipmentJobs } from '../finance/shipment-jobs';
import { ShipmentCustoms } from '../customs/shipment';
import { Timeline } from '../tracking/milestones';
import { LinkCapacityDialog, SplitDialog, maySplit, splitKindOf, type SplitKind } from '../operations/split';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { LocationInput } from '../../components/LocationInput';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import {
  EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, QtyView, dayAfter, dayStart, localInstant, qtyText, useEntityFilter, useParties,
  usePaged, volumeOf, weightOf, type Qty,
} from '../../components/Lists';

// 货票计划 (验收标准_阶段11_界面.md 十二 7, F3): the list, and the page of one shipment: its plan (window, origin,
// destination, packs, weight and volume, its parts), the plan's confirmations, its execution (capacity, flights,
// pieces) and its consolidation membership. A shipment comes from an allocation the order reserved for it (the order's
// page); here the plan is amended, confirmed, parts added, changed or released, and the shipment cancelled.

const s = zhCN.shipments;
type ShipmentSummary = components['schemas']['ful.ShipmentSummary'];
type CargoLot = components['schemas']['phy.CargoLot'];
type OpenDiscrepancy = components['schemas']['phy.OpenDiscrepancy'];
type Shipment = components['schemas']['ful.ShipmentPlanSnapshotV2'];
type PlannedPart = components['schemas']['ful.PlannedPart'];
type Execution = components['schemas']['ful.ShipmentExecution'];
type CapacityLink = components['schemas']['ful.CapacityLink'];
type Membership = components['schemas']['phy.ConsolMembership'];
type MembershipEntry = components['schemas']['phy.MembershipEntry'];
type CustomerOrder = components['schemas']['com.CustomerOrder'];
const enc = encodeURIComponent;

export function shipmentTone(status?: string): 'neutral' | 'danger' | 'warning' | 'info' {
  return status === 'PLANNED' ? 'info' : status === 'CANCELLED' ? 'danger' : 'neutral';
}

export interface ShipmentsSearch {
  status?: string;
  customer?: string;
  entity?: string;
  id?: string;
  order?: string;
  origin?: string;
  destination?: string;
  from?: string;
  until?: string;
}

/** The query of the shipments list for a search and the legal entity it narrows by (十二 1, 9). */
export function shipmentsParams(q: ShipmentsSearch, entity: string): Record<string, string> {
  return {
    status: q.status ?? '',
    customer_party_id: q.customer ?? '',
    legal_entity_id: entity,
    id_starts_with: (q.id ?? '').trim(),
    order_id: (q.order ?? '').trim(),
    origin: (q.origin ?? '').trim().toUpperCase(),
    destination: (q.destination ?? '').trim().toUpperCase(),
    departs_from: dayStart(q.from ?? '') ?? '',
    departs_until: dayAfter(q.until ?? '') ?? '',
  };
}

export function ShipmentsPage() {
  const search = useSearch({ strict: false }) as ShipmentsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const entity = useEntityFilter(search.entity);
  const customers = useParties('CUSTOMER');
  const [typed, setTyped] = useState({ id: search.id ?? '', order: search.order ?? '', origin: search.origin ?? '', destination: search.destination ?? '', from: search.from ?? '', until: search.until ?? '' });
  const type = (k: keyof typeof typed) => (v: string) => setTyped((t) => ({ ...t, [k]: v }));
  const list = usePaged<ShipmentSummary>('shipments', '/v1/shipments', shipmentsParams(search, entity.value));
  const set = (patch: Partial<ShipmentsSearch>) => void navigate({ to: '/shipments', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<ShipmentSummary>[]>(
    () => [
      { id: 'id', header: s.cols.id, accessorFn: (r) => r.shipment_id ?? '', cell: (c) => <Link to="/shipments/$id" params={{ id: c.row.original.shipment_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.shipment_id}</Link> },
      { id: 'customer', header: s.cols.customer, accessorFn: (r) => r.customer_party_id ?? '' },
      { id: 'legalEntity', header: s.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'status', header: s.cols.status, accessorFn: (r) => enums.name('ful.shipment.status', r.status), cell: (c) => <Tag tone={shipmentTone(c.row.original.status)}>{enums.name('ful.shipment.status', c.row.original.status)}</Tag> },
      { id: 'mode', header: s.cols.mode, accessorFn: (r) => (r.transport_mode ? enums.name('transport.mode', r.transport_mode) : '') },
      { id: 'route', header: s.cols.route, accessorFn: (r) => route(r.origin, r.destination) },
      { id: 'departure', header: s.cols.departure, accessorFn: (r) => r.departure_from ?? '', cell: (c) => <Window from={c.row.original.departure_from} until={c.row.original.departure_until} /> },
      { id: 'packs', header: s.cols.packs, accessorFn: (r) => r.packs ?? 0, sortFn: 'basic' },
      { id: 'plan', header: s.cols.plan, accessorFn: (r) => r.plan_version ?? 0, sortFn: 'basic', cell: (c) => s.planVersion(c.row.original.plan_version ?? 0, !!c.row.original.confirmed) },
      { id: 'created', header: s.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (c) => <DateTime at={c.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={s.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterText label={s.search} value={typed.id} onChange={type('id')} />
          <FilterSelect label={s.cols.status} value={search.status ?? ''} onChange={(v) => set({ status: v })} options={enums.options('ful.shipment.status')} />
          <FilterText label={s.order} value={typed.order} onChange={type('order')} />
          <FilterSelect label={s.cols.customer} value={search.customer ?? ''} onChange={(v) => set({ customer: v })} options={customers} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={s.origin} value={typed.origin} onChange={type('origin')} width="w-24" />
          <FilterText label={s.destination} value={typed.destination} onChange={type('destination')} width="w-24" />
          <FilterText label={s.departsFrom} value={typed.from} onChange={type('from')} type="date" />
          <FilterText label={s.departsUntil} value={typed.until} onChange={type('until')} type="date" />
        </FilterForm>
      }>
      <DataTable caption={s.title} columns={columns} rows={list.rows} rowKey={(r) => r.shipment_id ?? ''} more={list.more} widthsKey="shipments"
        csv={{
          name: `${s.title}.csv`, header: Object.values(s.cols),
          cells: (r) => [r.shipment_id, r.customer_party_id, r.legal_entity_id, enums.name('ful.shipment.status', r.status), r.transport_mode, route(r.origin, r.destination), r.departure_from, r.packs, r.plan_version, r.created_at],
        }} />
    </ListLayout>
  );
}

function route(origin?: string, destination?: string): string {
  return origin || destination ? `${origin || '—'} → ${destination || '—'}` : '';
}

export function Window({ from, until }: { from?: string | null; until?: string | null }) {
  if (!from || from.startsWith('0001')) return <Unset />;
  return <span><DateTime at={from} /> – <DateTime at={until} /></span>;
}

// --- the page of one shipment ---

export const shipmentQuery = (id: string) => ({
  queryKey: ['shipment', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Shipment>(`/v1/shipments/${enc(id)}`, signal),
});

type ShipmentDialog = null | 'plan' | 'confirm' | 'add' | 'cancel' | { change: PlannedPart } | { release: PlannedPart };

export function ShipmentPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const shipment = useQuery(shipmentQuery(id));
  const [dialog, setDialog] = useState<ShipmentDialog>(null);
  const [splitting, setSplitting] = useState<SplitKind | null>(null);
  // where the house is says which split fits it (V2.189); a shipment never attached has no membership: PHY answers 404
  const membership = useQuery({ queryKey: ['shipment', id, 'membership'], queryFn: ({ signal }) => getJSON<Membership>(`/v1/shipments/${enc(id)}/consol-membership`, signal), retry: false, enabled: allowed('phy:Read') });
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['shipment', id] });
    void qc.invalidateQueries({ queryKey: ['shipments'] });
  };
  if (shipment.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!shipment.data) return <div className="p-4"><ProblemView error={shipment.error} onRetry={() => void shipment.refetch()} /></div>;
  const x = shipment.data.data;
  const live = x.status !== 'CANCELLED';
  const action = (label: string, perm: string, d: ShipmentDialog, show = true) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  const splits = membership.isSuccess ? splitKindOf(membership.data.data) : null;
  const confirmed = (x.confirmed_version ?? 0) > 0 && x.confirmed_version === x.plan_version;
  const plan = () => (
    <>
      <Section title={s.tabs.plan}>
        {live && !confirmed && <p role="status" className="text-idpxyz-textMuted">{s.unconfirmed}</p>}
        <Facts rows={[
          [s.facts.status, <Coded key="s" code={x.status} name={enums.name('ful.shipment.status', x.status)} />],
          [s.facts.customer, x.customer_party_id],
          [s.facts.legalEntity, x.legal_entity_id],
          [s.facts.mode, x.transport_mode ? [enums.name('transport.mode', x.transport_mode), x.container_mode ? enums.name('transport.container_mode', x.container_mode) : ''].filter(Boolean).join(zhCN.sep) : <Unset />],
          [s.facts.origin, x.origin?.code ? `${x.origin.code}${x.origin_iata ? ` (${x.origin_iata})` : ''}` : <Unset />],
          [s.facts.destination, x.destination?.code ? `${x.destination.code}${x.destination_iata ? ` (${x.destination_iata})` : ''}` : <Unset />],
          [s.facts.departure, <Window key="w" from={x.departure_window?.from} until={x.departure_window?.until} />],
          [s.facts.packs, String(x.packs ?? 0)],
          [s.facts.weight, <QtyView key="g" q={x.gross_weight} />],
          [s.facts.volume, <QtyView key="v" q={x.volume} />],
          [s.facts.plan, s.planOf(x.plan_version ?? 0, x.confirmed_version ?? 0)],
        ]} />
      </Section>
      <Section title={s.parts} actions={action(s.actions.add, 'ful:AddObligationToShipment', 'add', live)}>
        <PartsTable parts={x.parts ?? []} live={live} onDialog={setDialog} />
      </Section>
      <Section title={s.confirmations}>
        <DataTable caption={s.confirmations} rows={x.confirmations ?? []} rowKey={(r) => String(r.plan_version)}
          columns={[
            { id: 'version', header: s.confCols.version, accessorFn: (r) => r.plan_version ?? 0, sortFn: 'basic' },
            { id: 'entered', header: s.confCols.entered, accessorFn: (r) => r.entered_at ?? '', cell: (c) => <DateTime at={c.row.original.entered_at} /> },
            { id: 'confirmed', header: s.confCols.confirmed, accessorFn: (r) => r.confirmed_at ?? '', cell: (c) => <DateTime at={c.row.original.confirmed_at} /> },
          ]} />
      </Section>
    </>
  );
  const tabs = [
    { id: 'plan', label: s.tabs.plan, content: () => <>{allowed('phy:Read') && <ConsolidationRecord id={id} cancelled={x.status === 'CANCELLED'} revision={shipment.data.etag} done={refresh} />}{plan()}</> },
    { id: 'execution', label: s.tabs.execution, content: () => <><ExecutionPanel id={id} live={live} revision={shipment.data.etag} done={refresh} />{allowed('phy:Read') && <ShipmentLots id={id} />}</> },
    ...(allowed('phy:Read') ? [{ id: 'membership', label: s.tabs.membership, content: () => <MembershipPanel id={id} /> }] : []),
    ...(allowed('doc:Read') ? [{ id: 'documents', label: zhCN.menu.items.documents, content: () => <ShipmentDocuments id={id} /> }] : []), // V2.186
    // V2.192: its customs case, house manifests and release cases (二十三 16)
    ...(allowed('cus:Read') || allowed('doc:Read') ? [{ id: 'customs', label: zhCN.customs.shipment.tab, content: () => <ShipmentCustoms id={id} entity={x.legal_entity_id ?? ''} orders={[...new Set((x.parts ?? []).map((p) => p.order_id ?? '').filter(Boolean))]} live={live} /> }] : []),
    ...(allowed('evt:Read') ? [{ id: 'milestones', label: zhCN.menu.items.milestones, content: () => <Timeline kind="SHIPMENT" id={id} /> }] : []), // V2.187
    ...(allowed('fin:Read') ? [{ id: 'jobs', label: zhCN.menu.items.jobs, content: () => <ShipmentJobs id={id} entity={x.legal_entity_id ?? ''} live={live} /> }] : []), // V2.190
  ];
  return (
    <>
      <DetailPage back={{ to: '/shipments', label: s.title }} title={x.shipment_id ?? id} subtitle={zhCN.withNote(x.customer_party_id ?? '', x.legal_entity_id ?? '')}
        status={<Tag tone={shipmentTone(x.status)}>{enums.name('ful.shipment.status', x.status)}</Tag>}
        actions={[
          action(s.actions.plan, 'ful:AmendShipmentPlan', 'plan', live),
          action(s.actions.confirm, 'ful:ConfirmShipmentPlan', 'confirm', live && !confirmed),
          live && splits && maySplit(allowed, splits) && <Button key="split" variant="outline" className="text-[14px]" onClick={() => setSplitting(splits)}>{zhCN.split.titles[splits]}</Button>,
          action(s.actions.cancel, 'ful:CancelShipment', 'cancel', live),
        ]}
        tabs={tabs} initialTab={search.tab} />
      <ShipmentCommands key={JSON.stringify(dialog)} shipment={x} revision={shipment.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
      {splitting && <SplitDialog shipmentId={id} kind={splitting} onClose={() => setSplitting(null)} />}
    </>
  );
}

function PartsTable({ parts, live, onDialog }: { parts: PlannedPart[]; live: boolean; onDialog: (d: ShipmentDialog) => void }) {
  const allowed = useCan();
  const columns = useMemo<Column<PlannedPart>[]>(
    () => [
      { id: 'order', header: s.partCols.order, accessorFn: (r) => r.order_id ?? '', cell: (c) => <Link to="/orders/$id" params={{ id: c.row.original.order_id ?? '' }} search={{ tab: 'fulfilment' } as Record<string, unknown>} className="text-idpxyz-accent underline">{c.row.original.order_id}</Link> },
      { id: 'obligation', header: s.partCols.obligation, accessorFn: (r) => `${r.obligation_id ?? ''} · ${r.obligation_version ?? ''}` },
      { id: 'packs', header: s.partCols.packs, accessorFn: (r) => r.packs ?? 0, sortFn: 'basic', cell: (c) => s.ofAll(c.row.original.packs ?? 0, c.row.original.obligation_packs ?? 0) },
      { id: 'weight', header: s.partCols.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.gross_weight} /> },
      { id: 'volume', header: s.partCols.volume, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.volume} /> },
      {
        id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
        cell: (c) => live ? (
          <div className="flex gap-1">
            {allowed('ful:ChangeShipmentPart') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ change: c.row.original })}>{s.actions.change}</Button>}
            {allowed('ful:ReleaseObligationFromShipment') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ release: c.row.original })}>{s.actions.release}</Button>}
          </div>
        ) : null,
      },
    ],
    [live], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return <DataTable caption={s.parts} columns={columns} rows={parts} rowKey={(r) => `${r.obligation_id}-${r.obligation_version}`} />;
}

// FUL's record of the consolidation against PHY's membership, which decides (V2.182): when a detach, an attach or a
// change was done in PHY and its second half not sent, the shipment offers to record it (FUL reads PHY again then)
function ConsolidationRecord({ id, cancelled, revision, done }: { id: string; cancelled: boolean; revision: string | null; done: () => void }) {
  const allowed = useCan();
  const [open, setOpen] = useState<null | { path: string; consolidation: string; title: string }>(null);
  const execution = useQuery({ queryKey: ['shipment', id, 'execution'], queryFn: ({ signal }) => getJSON<Execution>(`/v1/shipments/${enc(id)}/execution`, signal) });
  const membership = useQuery({ queryKey: ['shipment', id, 'membership'], queryFn: ({ signal }) => getJSON<Membership>(`/v1/shipments/${enc(id)}/consol-membership`, signal), retry: false });
  // the dialog stays after its record makes the two agree, to say it is done
  const dialog = open && (
    <CommandDialog open onOpenChange={(o) => { if (!o) setOpen(null); }} title={open.title} path={open.path} revision={revision}
      body={() => ({ consolidation_id: open.consolidation })} onDone={() => { done(); void execution.refetch(); void membership.refetch(); }} onReload={done}>
      <p>{s.recordWhy}</p>
    </CommandDialog>
  );
  // one place for the dialog whether the section shows or not: moving it would remount it and lose its state
  return <>{mismatchSection()}{dialog}</>;

  function mismatchSection() {
    if (!execution.isSuccess || membership.isPending) return null;
    const fulRecords = execution.data.data.consolidation_id ?? '';
    const missing = membership.isError && (membership.error as { problem?: { status?: number } }).problem?.status === 404;
    if (membership.isError && !missing) return null;
    const phyLive = !missing && membership.data?.data.live ? (membership.data.data.entry?.consolidation_id ?? '') : '';
    if (fulRecords === phyLive) return null;
    // a cancelled shipment's attachment ended with its cancellation in FUL; its membership ends in PHY, on the
    // consolidation (货票取消后结束): FUL refuses to record anything for it (V2.182's review, M4)
    if (cancelled && phyLive)
      return (
        <Section title={s.recordMismatch}>
          <p role="status">{s.cancelledMember(phyLive)}</p>
          <Link to="/consolidations/$id" params={{ id: phyLive }} search={{ tab: 'houses' } as Record<string, unknown>} className="self-start text-idpxyz-accent underline">{s.toConsolidation(phyLive)}</Link>
        </Section>
      );
    const record = phyLive
      ? { path: `/v1/shipments/${enc(id)}/consol-attachments`, consolidation: phyLive, title: s.recordAttach(phyLive), perm: 'ful:RecordConsolAttachment' }
      : { path: `/v1/shipments/${enc(id)}/consol-detachments`, consolidation: fulRecords, title: s.recordDetach(fulRecords), perm: 'ful:RecordConsolDetachment' };
    return (
      <Section title={s.recordMismatch}>
        <p role="status">{s.mismatch(fulRecords, phyLive)}</p>
        {allowed(record.perm) && <Button variant="outline" className="self-start text-[14px]" onClick={() => setOpen(record)}>{record.title}</Button>}
      </Section>
    );
  }
}

/** The shipment's cargo lots and open discrepancies, each opening its lot on the receiving desk (V2.184, 十五 7, 8). */
function ShipmentLots({ id }: { id: string }) {
  const enums = useEnums();
  const lots = useQuery({ queryKey: ['shipment', id, 'cargo-lots'], queryFn: ({ signal }) => getJSON<{ items?: CargoLot[] }>(`/v1/shipments/${enc(id)}/cargo-lots`, signal) });
  const open = useQuery({ queryKey: ['shipment', id, 'discrepancies'], queryFn: ({ signal }) => getJSON<{ items?: OpenDiscrepancy[] }>(`/v1/discrepancies?shipment_id=${enc(id)}`, signal) });
  const lotLink = (lot?: string) => (lot ? <Link to="/cargo-lots/$id" params={{ id: lot }} className="text-idpxyz-accent underline">{lot}</Link> : <Unset />);
  return (
    <>
      <Section title={s.lots.title}>
        {lots.isError ? <ProblemView error={lots.error} onRetry={() => void lots.refetch()} /> : (
          <DataTable caption={s.lots.title} rows={lots.data?.data.items ?? []} rowKey={(l) => l.lot_id ?? ''}
            columns={[
              { id: 'lot', header: zhCN.receiving.cols.lot, accessorFn: (l) => l.lot_id ?? '', cell: (c) => lotLink(c.row.original.lot_id) },
              { id: 'state', header: zhCN.receiving.cols.state, accessorFn: (l) => enums.name('phy.lot.state', l.state) },
              { id: 'received', header: zhCN.receiving.cols.received, accessorFn: (l) => `${l.received_packs ?? 0} / ${l.expected_packs ?? 0}` },
              { id: 'screening', header: zhCN.receiving.cols.screening, accessorFn: (l) => (l.screening ? enums.name('phy.screening.outcome', l.screening) : '') },
              { id: 'facility', header: zhCN.receiving.cols.facility, accessorFn: (l) => `${l.facility?.location?.code ?? ''} ${l.facility?.code ?? ''}` },
            ]} />
        )}
      </Section>
      <Section title={s.lots.discrepancies}>
        {open.isError ? <ProblemView error={open.error} onRetry={() => void open.refetch()} /> : <DataTable caption={s.lots.discrepancies} rows={open.data?.data.items ?? []} rowKey={(d) => `${d.lot_id || d.execution_id}-${d.discrepancy_no}`}
          columns={[
            { id: 'kind', header: zhCN.receiving.dCols.kind, accessorFn: (d) => enums.name(d.lot_id ? 'phy.discrepancy.kind' : 'phy.loading.discrepancy', d.kind) },
            { id: 'figures', header: zhCN.receiving.dCols.figures, accessorFn: (d) => `${d.expected ?? 0} → ${d.observed ?? 0} ${d.unit ?? ''}` },
            { id: 'where', header: s.lots.where, accessorFn: (d) => d.lot_id || d.execution_id || '', cell: (c) => (c.row.original.lot_id ? lotLink(c.row.original.lot_id)
              : c.row.original.execution_id ? <Link to="/load-executions/$id" params={{ id: c.row.original.execution_id }} search={{ tab: 'holds' } as Record<string, unknown>} className="text-idpxyz-accent underline">{c.row.original.execution_id}</Link> : null) },
            { id: 'raised', header: zhCN.receiving.dCols.raised, accessorFn: (d) => d.raised_at ?? '', cell: (c) => <DateTime at={c.row.original.raised_at} /> },
          ]} />}
      </Section>
    </>
  );
}

/** The booking's line a shipment's main carriage is linked to now: its latest link in the consolidation it is in; a link
 * of the consolidation it left says nothing of this one (V2.189's review, L3). */
export function currentLink(e: Pick<Execution, 'consolidation_id' | 'links'>): CapacityLink | undefined {
  return (e.links ?? []).filter((l) => !!e.consolidation_id && l.consolidation_id === e.consolidation_id).at(-1);
}

function ExecutionPanel({ id, live, revision, done }: { id: string; live: boolean; revision: string | null; done: () => void }) {
  const allowed = useCan();
  const enums = useEnums();
  const [linking, setLinking] = useState(false);
  const q = useQuery({ queryKey: ['shipment', id, 'execution'], queryFn: ({ signal }) => getJSON<Execution>(`/v1/shipments/${enc(id)}/execution`, signal) });
  const columns = useMemo<Column<CapacityLink>[]>(
    () => [
      { id: 'link', header: s.linkCols.link, accessorFn: (r) => r.link_no ?? 0, sortFn: 'basic' },
      { id: 'booking', header: s.linkCols.booking, accessorFn: (r) => `${r.booking_id ?? ''} · ${r.line ?? ''}` },
      { id: 'carrier', header: s.linkCols.carrier, accessorFn: (r) => r.carrier_reference ?? '' },
      { id: 'legs', header: s.linkCols.legs, enableSorting: false, accessorFn: (r) => (r.legs ?? []).map((g) => `${g.flight || [g.vessel, g.voyage].filter(Boolean).join(' ')} ${g.loading?.code ?? ''}→${g.discharge?.code ?? ''}`).join(zhCN.sep) },
      { id: 'outside', header: s.linkCols.outside, accessorFn: (r) => (r.outside_window ? s.yes : '') },
      { id: 'linked', header: s.linkCols.linked, accessorFn: (r) => r.linked_at ?? '', cell: (c) => <DateTime at={c.row.original.linked_at} /> },
    ],
    [],
  );
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const e = q.data.data;
  const now = currentLink(e);
  return (
    <>
      <Section title={s.tabs.execution}>
        <Facts rows={[
          [s.exec.status, e.execution_status ? <Coded key="x" code={e.execution_status} name={enums.name('ful.execution.status', e.execution_status)} /> : <Unset />],
          [s.exec.packs, s.exec.counts(e.planned_packs ?? 0, e.departed_packs ?? 0, e.arrived_packs ?? 0, e.offloaded_packs ?? 0)],
          [s.exec.window, <Window key="w" from={e.departure_window?.from} until={e.departure_window?.until} />],
          [s.exec.agreed, <Window key="a" from={e.agreed_window?.from} until={e.agreed_window?.until} />],
          [s.exec.awaiting, e.awaiting_customer ? s.yes : s.no],
          [s.exec.consolidation, e.consolidation_id || <Unset />],
        ]} />
      </Section>
      <Section title={s.links} actions={live && e.consolidation_id && allowed('ful:LinkCarrierCapacity') && allowed('book:Read') ? <Button variant="outline" className="text-[14px]" onClick={() => setLinking(true)}>{zhCN.split.link.title}</Button> : undefined}>
        <DataTable caption={s.links} columns={columns} rows={e.links ?? []} rowKey={(r) => String(r.link_no)} />
      </Section>
      {linking && <LinkCapacityDialog shipmentId={id} consolidation={e.consolidation_id ?? ''} current={now && { booking_id: now.booking_id, line: now.line, departure: now.legs?.[0]?.etd }} revision={revision} onClose={() => setLinking(false)} done={done} />}
      {(e.flights ?? []).length > 0 && (
        <Section title={s.flights}>
          <DataTable caption={s.flights} rows={e.flights ?? []} rowKey={(r) => r.transport ?? ''}
            columns={[
              { id: 'transport', header: s.flightCols.transport, accessorFn: (r) => r.transport ?? '' },
              { id: 'departed', header: s.flightCols.departed, accessorFn: (r) => r.departed ?? 0, sortFn: 'basic' },
              { id: 'arrived', header: s.flightCols.arrived, accessorFn: (r) => r.arrived ?? 0, sortFn: 'basic' },
              { id: 'offloaded', header: s.flightCols.offloaded, accessorFn: (r) => r.offloaded ?? 0, sortFn: 'basic' },
            ]} />
        </Section>
      )}
    </>
  );
}

function MembershipPanel({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['shipment', id, 'membership'], queryFn: ({ signal }) => getJSON<Membership>(`/v1/shipments/${enc(id)}/consol-membership`, signal) });
  const columns = useMemo<Column<MembershipEntry>[]>(
    () => [
      { id: 'no', header: s.memberCols.no, accessorFn: (r) => r.entry_no ?? 0, sortFn: 'basic' },
      { id: 'consolidation', header: s.memberCols.consolidation, accessorFn: (r) => r.consolidation_id ?? '' },
      { id: 'packs', header: s.memberCols.packs, accessorFn: (r) => r.packs ?? 0, sortFn: 'basic' },
      { id: 'weight', header: s.memberCols.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.gross_weight} /> },
      { id: 'attached', header: s.memberCols.attached, accessorFn: (r) => r.attached_at ?? '', cell: (c) => <DateTime at={c.row.original.attached_at} /> },
      { id: 'ended', header: s.memberCols.ended, accessorFn: (r) => r.ended_at ?? '', cell: (c) => <span title={c.row.original.reason}>{c.row.original.end || ''} <DateTime at={c.row.original.ended_at} /></span> },
    ],
    [],
  );
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  // a shipment never attached has no membership: PHY answers 404, which reads as "none yet"
  if (q.isError) return (q.error as { problem?: { status?: number } }).problem?.status === 404 ? <p className="text-idpxyz-textMuted">{s.noMembership}</p> : <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const m = q.data.data;
  return (
    <Section title={s.tabs.membership}>
      <p>{m.live ? s.memberNow(m.entry?.consolidation_id ?? '', m.stage ?? '') : s.memberNone}</p>
      <DataTable caption={s.tabs.membership} columns={columns} rows={m.history ?? []} rowKey={(r) => String(r.entry_no)} />
    </Section>
  );
}

function ShipmentCommands({ shipment, revision, dialog, close, done }: { shipment: Shipment; revision: string | null; dialog: ShipmentDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const base = `/v1/shipments/${enc(shipment.shipment_id ?? '')}`;
  const [reason, setReason] = useState('');
  const [mode, setMode] = useState(shipment.transport_mode ?? '');
  const [container, setContainer] = useState(shipment.container_mode ?? '');
  const [origin, setOrigin] = useState(shipment.origin?.code ?? '');
  const [destination, setDestination] = useState(shipment.destination?.code ?? '');
  const local = (t?: string) => (t && !t.startsWith('0001') ? new Date(new Date(t).getTime() + 8 * 3_600_000).toISOString().slice(0, 16) : '');
  const [from, setFrom] = useState(local(shipment.departure_window?.from));
  const [until, setUntil] = useState(local(shipment.departure_window?.until));
  const part = typeof dialog === 'object' && dialog && 'change' in dialog ? dialog.change : undefined;
  const [packs, setPacks] = useState(part ? String(part.packs ?? '') : '');
  const [weight, setWeight] = useState(part ? qtyText(part.gross_weight as Qty | undefined) : '');
  const [volume, setVolume] = useState(part ? qtyText(part.volume as Qty | undefined) : '');
  const [orderId, setOrderId] = useState('');
  const [chosen, setChosen] = useState('');
  // the orders the shipment plans, as the dialog opened: a cancellation leaves the shipment without parts
  const [partOrders] = useState(() => (shipment.parts ?? []).map((p) => p.order_id ?? ''));
  const order = useQuery({
    queryKey: ['order', orderId.trim()],
    queryFn: ({ signal }) => getJSON<CustomerOrder>(`/v1/orders/${enc(orderId.trim())}`, signal),
    enabled: dialog === 'add' && orderId.trim().length > 0,
    retry: false,
  });
  const common = { open: true, onOpenChange: (v: boolean) => { if (!v) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  const quantities = (weightUnit: string, volumeUnit: string): Record<string, unknown> | string => {
    if (!/^\d{1,9}$/.test(packs.trim()) || Number(packs) < 1) return zhCN.orders.packsWhole;
    const w = weightOf(weight, weightUnit);
    if (typeof w === 'string') return w;
    const v = volumeOf(volume, volumeUnit);
    if (typeof v === 'string') return v;
    return { packs: Number(packs), gross_weight: w, ...(v ? { volume: v } : {}) };
  };
  const qtyFields = (
    <>
      <TextField label={zhCN.orders.fields.packs} value={packs} onChange={setPacks} required maxLength={9} />
      <TextField label={zhCN.orders.fields.weight} value={weight} onChange={setWeight} required maxLength={16} />
      <TextField label={zhCN.orders.fields.volume} value={volume} onChange={setVolume} maxLength={16} />
    </>
  );
  if (dialog === 'plan')
    return (
      <CommandDialog {...common} title={s.actions.plan} description={s.planNote} path={`${base}/plan`}
        body={() => {
          const f = localInstant(from);
          const u = localInstant(until);
          if (f === null || u === null) return s.notATime;
          if (f && u && f >= u) return s.windowOrder;
          const loc = (code: string) => (code.trim() ? { scheme: 'UNLOCODE', code: code.trim().toUpperCase() } : undefined);
          return missing([[s.facts.mode, mode]]) ?? reasonProblem(reason) ?? {
            transport_mode: mode, container_mode: container, ...(loc(origin) ? { origin: loc(origin) } : {}), ...(loc(destination) ? { destination: loc(destination) } : {}),
            ...(f && u ? { departure_window: { from: f, until: u } } : {}), reason: reason.trim(),
          };
        }}>
        <SelectField label={s.facts.mode} value={mode} onChange={setMode} empty="" options={enums.options('transport.mode')} />
        <SelectField label={zhCN.orders.fields.containerMode} value={container} onChange={setContainer} empty="" options={enums.options('transport.container_mode')} />
        <LocationInput label={s.facts.origin} value={origin} onChange={setOrigin} />
        <LocationInput label={s.facts.destination} value={destination} onChange={setDestination} />
        <DateTimeField label={s.windowFrom} value={from} onChange={setFrom} />
        <DateTimeField label={s.windowUntil} value={until} onChange={setUntil} />
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (dialog === 'confirm')
    return (
      <CommandDialog {...common} title={s.actions.confirm} path={`${base}/confirm`} body={() => ({})}>
        <p>{s.confirmNote(shipment.plan_version ?? 0)}</p>
      </CommandDialog>
    );
  if (dialog === 'cancel')
    return (
      <CommandDialog {...common} title={s.actions.cancel} path={`${base}/cancel`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <p>{s.cancelNote}</p>
        <OrdersToRelease orders={partOrders} />
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (typeof dialog === 'object' && 'change' in dialog) {
    const p = dialog.change;
    return (
      <CommandDialog {...common} title={`${s.actions.change} ${p.obligation_id}`} path={`${base}/parts`}
        body={() => { const qd = quantities(p.gross_weight?.unit || 'KGM', p.volume?.unit || 'DMQ'); return typeof qd === 'string' ? qd : (reasonProblem(reason) ?? { obligation_id: p.obligation_id, obligation_version: p.obligation_version, ...qd, reason: reason.trim() }); }}>
        <p>{s.ofAll(p.packs ?? 0, p.obligation_packs ?? 0)}</p>
        {qtyFields}
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  }
  if (typeof dialog === 'object' && 'release' in dialog)
    return (
      <CommandDialog {...common} title={`${s.actions.release} ${dialog.release.obligation_id}`} path={`${base}/obligations/release`}
        body={() => ({ obligation_id: dialog.release.obligation_id, obligation_version: dialog.release.obligation_version })}>
        <p>{s.releaseNote}</p>
        <OrdersToRelease orders={[dialog.release.order_id ?? '']} />
      </CommandDialog>
    );
  if (dialog === 'add') {
    // the allocations the order reserved for this shipment and that it does not plan yet
    const planned = new Set((shipment.parts ?? []).map((p) => `${p.obligation_id}|${p.obligation_version}`));
    const reserved = (order.data?.data.reservations ?? []).filter((r) => r.shipment_id === shipment.shipment_id && (!r.released_at || r.released_at.startsWith('0001')) && !planned.has(`${r.obligation_id}|${r.obligation_version}`));
    const ob = order.data?.data.obligations?.find((b) => `${b.obligation_id}|${b.version}` === chosen);
    return (
      <CommandDialog {...common} title={s.actions.add} description={s.addNote} path={`${base}/obligations`}
        body={() => {
          if (!ob) return zhCN.command.required(s.obligation);
          const qd = quantities(ob.gross_weight?.unit || 'KGM', ob.volume?.unit || 'DMQ');
          return typeof qd === 'string' ? qd : { obligation_id: ob.obligation_id, obligation_version: ob.version, ...qd };
        }}>
        <TextField label={s.order} value={orderId} onChange={(v) => { setOrderId(v); setChosen(''); }} required maxLength={64} autoFocus />
        <SelectField label={s.obligation} value={chosen} empty="" hint={order.isSuccess && reserved.length === 0 ? s.noReserved : undefined}
          onChange={(v) => {
            setChosen(v);
            const b = order.data?.data.obligations?.find((x) => `${x.obligation_id}|${x.version}` === v);
            if (b) { setPacks(String(b.packs ?? '')); setWeight(qtyText(b.gross_weight as Qty | undefined)); setVolume(qtyText(b.volume as Qty | undefined)); }
          }}
          options={reserved.map((r) => ({ value: `${r.obligation_id}|${r.obligation_version}`, label: `${r.obligation_id} · ${r.obligation_version}` }))} />
        {qtyFields}
      </CommandDialog>
    );
  }
  return null;
}

// FUL releasing a part, or cancelling, leaves COM's reservation to the order (V2.181's review, M1): where to release it
function OrdersToRelease({ orders }: { orders: string[] }) {
  const ids = Array.from(new Set(orders.filter(Boolean)));
  return (
    <p>
      {s.ordersToRelease}
      {ids.map((id, i) => (
        <span key={id}>
          {i > 0 && zhCN.sep}
          <Link to="/orders/$id" params={{ id }} search={{ tab: 'fulfilment' } as Record<string, unknown>} className="text-idpxyz-accent underline">{id}</Link>
        </span>
      ))}
    </p>
  );
}

