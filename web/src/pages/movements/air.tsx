import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { HouseDocumentCell, MasterDocumentAction } from '../documents/movement';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { EntityField, EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, QtyView, newId, useEntityFilter, usePaged } from '../../components/Lists';

// 空运作业 (验收标准_阶段11_界面.md 十四 5, 6; F4): the list, a movement opened on a consolidation and its confirmed
// booking, and the page of one movement: its flights, its houses with their HAWB numbers, its MAWB and its doc facts;
// each change is its own command at the movement's revision. 分单号段: each legal entity's series, registered here.

const a = zhCN.airMovements;
const enc = encodeURIComponent;
type Summary = components['schemas']['air.AirMovementSummary'];
type Movement = components['schemas']['air.AirMovement'];
type HawbSeries = components['schemas']['air.HawbSeries'];
type DocFacts = components['schemas']['air.AirDocFacts'];
type BookingSummary = components['schemas']['book.CarrierBookingSummary'];
type Consolidation = components['schemas']['phy.Consolidation'];

/** A dialog's key: a new one opens with a new form. */
export function dialogKey(d: unknown): string {
  return d === null ? '' : typeof d === 'string' ? d : JSON.stringify(d);
}

export function movementTone(state?: string): 'neutral' | 'danger' | 'info' {
  return state === 'CANCELLED' ? 'danger' : state === 'FINAL' ? 'info' : 'neutral';
}

export interface AirMovementsSearch {
  state?: string;
  entity?: string;
  consolidation?: string;
  id?: string;
  origin?: string;
  destination?: string;
}

/** The list's query: the search box takes a movement id, or a MAWB number when it starts with three digits. */
export function airMovementsParams(s: AirMovementsSearch, entity: string): Record<string, string> {
  const id = (s.id ?? '').trim();
  const mawb = /^\d{3}(-\d{0,8})?$/.test(id) || /^\d{4,11}$/.test(id); // 781, 781-1234, 78112345675 (V2.183's review, L6)
  // AIR keeps a MAWB number with its dash: typed without it, the dash goes in after the prefix (V2.183's recheck, N1)
  const prefix = /^\d{4,11}$/.test(id) ? `${id.slice(0, 3)}-${id.slice(3)}` : id;
  return {
    state: s.state ?? '', legal_entity_id: entity, consolidation_id: (s.consolidation ?? '').trim(), id_starts_with: mawb ? '' : id,
    mawb_starts_with: mawb ? prefix : '', origin: (s.origin ?? '').trim().toUpperCase(), destination: (s.destination ?? '').trim().toUpperCase(),
  };
}

export function AirMovementsPage() {
  const search = useSearch({ strict: false }) as AirMovementsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const [typed, setTyped] = useState({ id: search.id ?? '', consolidation: search.consolidation ?? '', origin: search.origin ?? '', destination: search.destination ?? '' });
  const [opening, setOpening] = useState(false);
  const list = usePaged<Summary>('air-movements', '/v1/air-movement-summaries', airMovementsParams(search, entity.value));
  const set = (patch: Partial<AirMovementsSearch>) => void navigate({ to: '/air-movements', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<Summary>[]>(
    () => [
      { id: 'id', header: a.cols.id, accessorFn: (r) => r.movement_id ?? '', cell: (x) => <Link to="/air-movements/$id" params={{ id: x.row.original.movement_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.movement_id}</Link> },
      { id: 'state', header: a.cols.state, accessorFn: (r) => enums.name('air.movement.state', r.state), cell: (x) => <Tag tone={movementTone(x.row.original.state)}>{enums.name('air.movement.state', x.row.original.state)}</Tag> },
      { id: 'mawb', header: a.cols.mawb, accessorFn: (r) => r.mawb ?? '' },
      { id: 'consolidation', header: a.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '', cell: (x) => <Link to="/consolidations/$id" params={{ id: x.row.original.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.consolidation_id}</Link> },
      { id: 'route', header: a.cols.route, accessorFn: (r) => `${r.origin?.iata ?? ''} → ${r.destination?.iata ?? ''}` },
      { id: 'flight', header: a.cols.flight, accessorFn: (r) => r.flight_etd ?? '', cell: (x) => (x.row.original.flight ? <span>{x.row.original.flight} <DateTime at={x.row.original.flight_etd} /></span> : <Unset />) },
      { id: 'houses', header: a.cols.houses, accessorFn: (r) => r.live_houses ?? 0, sortFn: 'basic' },
      { id: 'docFacts', header: a.cols.docFacts, accessorFn: (r) => r.doc_facts_version ?? 0, cell: (x) => (x.row.original.doc_facts_version ? a.versionN(x.row.original.doc_facts_version) : <Unset />) },
      { id: 'legalEntity', header: a.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'created', header: a.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={a.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterText label={a.search} value={typed.id} onChange={(v) => setTyped((t) => ({ ...t, id: v }))} />
          <FilterSelect label={a.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('air.movement.state')} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={a.cols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
          <FilterText label={a.origin} value={typed.origin} width="w-24" onChange={(v) => setTyped((t) => ({ ...t, origin: v }))} />
          <FilterText label={a.destination} value={typed.destination} width="w-24" onChange={(v) => setTyped((t) => ({ ...t, destination: v }))} />
        </FilterForm>
      }
      actions={
        <>
          <Link to="/hawb-series" className="h-9 inline-flex items-center px-3 rounded border border-idpxyz-border text-[14px]">{a.series.title}</Link>
          {allowed('air:OpenAirMovement') && (
            <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setOpening(true)}>{a.open}</Button>
          )}
        </>
      }>
      <p className="text-[13px] text-idpxyz-textMuted">{a.listNote}</p>
      <DataTable caption={a.title} columns={columns} rows={list.rows} rowKey={(r) => r.movement_id ?? ''} more={list.more} widthsKey="air-movements"
        csv={{ name: `${a.title}.csv`, header: airCSVHeader, cells: airCSVCells }} />
      {opening && <OpenAirMovementDialog onClose={() => setOpening(false)} />}
    </ListLayout>
  );
}

/** The list's CSV: the header in the order of the cells. */
export const airCSVHeader = [a.cols.id, a.cols.state, a.cols.mawb, a.cols.consolidation, a.cols.route, a.cols.flight, a.cols.houses, a.cols.docFacts, a.cols.legalEntity, a.cols.created];
export function airCSVCells(r: Summary): unknown[] {
  return [r.movement_id, r.state, r.mawb, r.consolidation_id, `${r.origin?.iata ?? ''} → ${r.destination?.iata ?? ''}`, [r.flight, r.flight_etd].filter(Boolean).join(' '),
    r.live_houses, r.doc_facts_version, r.legal_entity_id, r.created_at];
}

/** The open and closed consolidations of a mode, to open a movement on (V2.183's review, L4). */
export function useOpenConsolidations(mode: 'AIR' | 'SEA') {
  return useQuery({
    queryKey: ['consolidations', 'open', mode],
    // closed ones too: AIR and SEA open a movement after the house cut-off as well (V2.183's recheck, N2)
    queryFn: async ({ signal }) => (await getJSON<{ items?: { consolidation_id?: string; origin?: { code?: string }; destination?: { code?: string } }[] }>(`/v1/consolidations?mode=${mode}&and_closed=true&limit=200`, signal)).data.items ?? [],
  });
}

/** The confirmed air bookings of a consolidation: what a movement is opened on or linked to. */
function useConfirmedBookings(consolidation: string) {
  return useQuery({
    queryKey: ['carrier-bookings', 'confirmed-air', consolidation],
    enabled: consolidation.trim() !== '',
    queryFn: async ({ signal }) => {
      const qs = new URLSearchParams({ consolidation_id: consolidation.trim(), status: 'CONFIRMED', mode: 'AIR', limit: '50' });
      return (await getJSON<{ items?: BookingSummary[] }>(`/v1/carrier-bookings?${qs}`, signal)).data.items ?? [];
    },
  });
}

function OpenAirMovementDialog({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [id, setId] = useState(newId('AM'));
  const [consolidation, setConsolidation] = useState('');
  const [booking, setBooking] = useState('');
  const bookings = useConfirmedBookings(consolidation);
  const consolidations = useOpenConsolidations('AIR');
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={a.open} description={a.notes.open} path="/v1/air-movements"
      body={() => missing([[a.cols.id, id], [a.cols.consolidation, consolidation], [a.fields.booking, booking]]) ?? { movement_id: id.trim(), consolidation_id: consolidation.trim(), booking_id: booking }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['air-movements'] }); void navigate({ to: '/air-movements/$id', params: { id: id.trim() } }); }}>
      <TextField label={a.cols.id} value={id} onChange={setId} required maxLength={128} />
      <SelectField label={a.cols.consolidation} hint={a.fields.consolidationHint} value={consolidation} onChange={(v) => { setConsolidation(v); setBooking(''); }} empty={a.fields.noConsolidation}
        options={(consolidations.data ?? []).map((c) => ({ value: c.consolidation_id ?? '', label: `${c.consolidation_id} · ${c.origin?.code ?? ''} → ${c.destination?.code ?? ''}` }))} />
      <SelectField label={a.fields.booking} value={booking} onChange={setBooking} empty={consolidation.trim() ? a.fields.noBooking : a.fields.consolidationFirst}
        options={(bookings.data ?? []).map((x) => ({ value: x.booking_id ?? '', label: `${x.booking_id} · ${x.mawb_number || a.fields.noMawb}` }))} />
    </CommandDialog>
  );
}

// --- one movement ---

type AirDialog = null | 'link' | 'unlink' | 'associate' | 'finalize' | 'cancel' | { refresh: string } | { end: string } | { evidence: string };

export function AirMovementPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const movement = useQuery({ queryKey: ['air-movement', id], queryFn: ({ signal }) => getJSON<Movement>(`/v1/air-movements/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<AirDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['air-movement', id] });
    void qc.invalidateQueries({ queryKey: ['air-movements'] });
  };
  if (movement.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (movement.isError) return <div className="p-4"><ProblemView error={movement.error} onRetry={() => void movement.refetch()} /></div>;
  const x = movement.data.data;
  const st = x.state ?? '';
  const live = st !== 'CANCELLED';
  const action = (label: string, perm: string, d: AirDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  const houses = x.houses ?? [];
  const tabs = [
    {
      id: 'overview', label: a.tabs.overview,
      content: () => (
        <Section title={a.tabs.overview}>
          <Facts rows={[
            [a.cols.state, <Coded key="s" code={st} name={enums.name('air.movement.state', st)} />],
            [a.cols.mawb, x.mawb ? `${x.mawb}${x.mawb_status === 'VOIDED' ? ` (${a.voided})` : ''}` : <Unset />],
            [a.facts.airline, `${x.airline_designator ?? ''} · ${x.airline_party_id ?? ''}`],
            [a.cols.consolidation, <Link key="c" to="/consolidations/$id" params={{ id: x.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.consolidation_id}</Link>],
            [a.facts.bookings, (x.bookings ?? [x.booking_id ?? '']).map((bk, i) => (
              <span key={bk}>{i > 0 && zhCN.sep}<Link to="/bookings/$id" params={{ id: bk }} className="text-idpxyz-accent underline">{bk}</Link>{bk === x.booking_id ? ` (${a.facts.mawbBooking})` : ''}</span>
            ))],
            [a.cols.route, `${x.origin?.iata ?? ''} (${x.origin?.code?.code ?? ''}) → ${x.destination?.iata ?? ''} (${x.destination?.code?.code ?? ''})`],
            [a.facts.pieces, String(x.pieces ?? 0)],
            [a.facts.weight, <QtyView key="w" q={x.gross_weight} />],
            [a.facts.volume, <QtyView key="v" q={x.volume} />],
            [a.facts.chargeable, <QtyView key="cw" q={x.chargeable_weight} />],
            [a.facts.weightsHeld, x.weights_held || <Unset />],
            [a.cols.legalEntity, x.operating_legal_entity_id],
            [a.cols.docFacts, x.doc_facts_version ? a.versionN(x.doc_facts_version) : <Unset />],
          ]} />
        </Section>
      ),
    },
    {
      id: 'flights', label: a.tabs.flights,
      content: () => (
        <Section title={a.tabs.flights}>
          <DataTable caption={a.tabs.flights} rows={x.flights ?? []} rowKey={(f) => `${f.booking_id}-${f.capacity_version}-${f.line}-${f.segment}`}
            columns={[
              { id: 'flight', header: a.flCols.flight, accessorFn: (f) => f.flight ?? '' },
              { id: 'route', header: a.cols.route, accessorFn: (f) => `${f.from?.iata ?? ''} → ${f.to?.iata ?? ''}` },
              { id: 'etd', header: a.flCols.etd, accessorFn: (f) => f.etd ?? '', cell: (c) => <DateTime at={c.row.original.etd} /> },
              { id: 'eta', header: a.flCols.eta, accessorFn: (f) => f.eta ?? '', cell: (c) => (c.row.original.eta ? <DateTime at={c.row.original.eta} /> : <Unset />) },
              { id: 'booking', header: a.flCols.booking, accessorFn: (f) => `${f.booking_id ?? ''} · ${a.versionN(f.capacity_version ?? 0)}` },
              { id: 'current', header: a.flCols.current, accessorFn: (f) => (f.current ? a.flCols.inForce : a.flCols.superseded) },
            ]} />
        </Section>
      ),
    },
    {
      id: 'houses', label: a.tabs.houses,
      content: () => (
        <Section title={a.tabs.houses} actions={action(a.actions.associate, 'air:AssociateHouseWaybill', 'associate', live)}>
          <DataTable caption={a.tabs.houses} rows={houses} rowKey={(h) => h.shipment_id ?? ''}
            columns={[
              { id: 'shipment', header: a.hCols.shipment, accessorFn: (h) => h.shipment_id ?? '', cell: (c) => <Link to="/shipments/$id" params={{ id: c.row.original.shipment_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.shipment_id}</Link> },
              { id: 'hawb', header: a.hCols.hawb, accessorFn: (h) => h.hawb ?? '' },
              { id: 'pieces', header: a.facts.pieces, accessorFn: (h) => h.pieces ?? 0, sortFn: 'basic' },
              { id: 'weight', header: a.facts.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.gross_weight} /> },
              { id: 'chargeable', header: a.facts.chargeable, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.chargeable_weight} /> },
              { id: 'basis', header: a.hCols.basis, accessorFn: (h) => enums.name('movement.basis', h.basis) },
              { id: 'security', header: a.hCols.security, accessorFn: (h) => enums.name('air.security', h.security_status) },
              { id: 'plan', header: a.hCols.plan, accessorFn: (h) => h.plan_version ?? 0, cell: (c) => `${a.versionN(c.row.original.plan_version ?? 0)}${c.row.original.window_drift ? ` · ${a.hCols.drift}` : ''}` },
              { id: 'associated', header: a.hCols.associated, accessorFn: (h) => h.associated_at ?? '', cell: (c) => <DateTime at={c.row.original.associated_at} /> },
              // V2.186: the house's HAWB, linked, or drafted once the facts are final
              { id: 'document', header: zhCN.menu.items.documents, enableSorting: false, accessorFn: () => '',
                cell: (c) => <HouseDocumentCell consolidationId={x.consolidation_id} shipmentId={c.row.original.shipment_id ?? ''} movementId={x.movement_id ?? id} sea={false} state={st} /> },
              {
                id: 'actions', header: a.hCols.actions, enableSorting: false, accessorFn: () => '',
                cell: (c) => (
                  <span className="flex gap-1">
                    {live && allowed('ful:RecordVerifiedLoadEvidence') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ evidence: c.row.original.shipment_id ?? '' })}>{a.actions.evidence}</Button>}
                    {live && allowed('air:RefreshHouseWaybillFacts') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ refresh: c.row.original.shipment_id ?? '' })}>{a.actions.refresh}</Button>}
                    {live && allowed('air:EndHouseWaybillAssociation') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ end: c.row.original.shipment_id ?? '' })}>{a.actions.end}</Button>}
                  </span>
                ),
              },
            ]} />
        </Section>
      ),
    },
    { id: 'docFacts', label: a.tabs.docFacts, content: () => <AirDocFactsView id={id} version={x.doc_facts_version ?? 0} /> },
  ];
  return (
    <>
      <DetailPage back={{ to: '/air-movements', label: a.title }} title={x.movement_id ?? id}
        subtitle={`${x.mawb ?? ''} · ${x.origin?.iata ?? ''} → ${x.destination?.iata ?? ''}`}
        status={<Tag tone={movementTone(st)}>{enums.name('air.movement.state', st)}</Tag>}
        actions={[
          action(a.actions.link, 'air:LinkCarrierBooking', 'link', live),
          action(a.actions.unlink, 'air:UnlinkCarrierBooking', 'unlink', live && (x.bookings ?? []).length > 1),
          action(a.actions.finalize, 'air:FinalizeAirDocFacts', 'finalize', st === 'OPEN' && houses.length > 0),
          action(a.actions.cancel, 'air:CancelAirMovement', 'cancel', live && houses.length === 0),
          <MasterDocumentAction key="mawb" consolidationId={x.consolidation_id} movementId={x.movement_id ?? id} state={st} />,
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : tabs[0]?.id}
        onTab={(t) => void navigate({ to: '/air-movements/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true })} />
      {/* keyed by the dialog: each opens with its own empty form (V2.183's review, M1) */}
      <AirCommands key={dialogKey(dialog)} movement={x} revision={movement.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

function AirDocFactsView({ id, version }: { id: string; version: number }) {
  const facts = useQuery({ queryKey: ['air-movement', id, 'doc-facts', version], enabled: version > 0,
    queryFn: ({ signal }) => getJSON<DocFacts>(`/v1/air-movements/${enc(id)}/doc-facts/${version}`, signal) });
  if (version === 0) return <Section title={a.tabs.docFacts}><p role="status">{a.docFacts.none}</p></Section>;
  if (facts.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (facts.isError) return <ProblemView error={facts.error} onRetry={() => void facts.refetch()} />;
  const f = facts.data.data;
  return (
    <Section title={a.versionN(f.version ?? version)}>
      <Facts rows={[
        [a.docFacts.status, f.status ?? ''],
        [a.cols.mawb, f.mawb ?? ''],
        [a.docFacts.finalized, <span key="f"><DateTime at={f.finalized_at} /> · {who(f.finalized_by)}</span>],
        [a.facts.pieces, String(f.pieces ?? 0)],
        [a.facts.weight, <QtyView key="w" q={f.gross_weight} />],
        [a.facts.chargeable, <QtyView key="c" q={f.chargeable_weight} />],
        [a.docFacts.houses, (f.houses ?? []).map((h) => `${h.hawb} (${h.shipment_id})`).join(zhCN.sep) || <Unset />],
        [a.docFacts.flights, (f.flights ?? []).map((fl) => `${fl.flight} ${fl.from?.iata}→${fl.to?.iata}`).join(zhCN.sep) || <Unset />],
        [a.docFacts.sha256, <span key="h" className="font-mono text-[12px] break-all">{f.sha256}</span>],
      ]} />
    </Section>
  );
}

/** The houses of the consolidation that may take a HAWB on the movement: live members not yet on it. */
function useHouseCandidates(consolidation: string, on: string[]) {
  return useQuery({
    queryKey: ['consolidation', consolidation],
    queryFn: ({ signal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(consolidation)}`, signal),
    select: (r) => (r.data.members ?? []).filter((m) => !on.includes(m.shipment_id ?? '')).map((m) => m.shipment_id ?? ''), // members are the live ones
  });
}

function AirCommands({ movement, revision, dialog, close, done }: { movement: Movement; revision: string | null; dialog: AirDialog; close: () => void; done: () => void }) {
  const id = movement.movement_id ?? '';
  const base = `/v1/air-movements/${enc(id)}`;
  const [booking, setBooking] = useState('');
  const [reason, setReason] = useState('');
  const [shipment, setShipment] = useState('');
  const [hawb, setHawb] = useState('');
  const bookings = useConfirmedBookings(dialog === 'link' ? movement.consolidation_id ?? '' : '');
  const candidates = useHouseCandidates(movement.consolidation_id ?? '', (movement.houses ?? []).map((h) => h.shipment_id ?? ''));
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  if (dialog === 'link')
    return (
      <CommandDialog {...common} title={a.actions.link} description={a.notes.link} path={`${base}/link-carrier-booking`}
        body={() => missing([[a.fields.booking, booking]]) ?? { booking_id: booking }}>
        <SelectField label={a.fields.booking} value={booking} onChange={setBooking} empty={a.fields.noBooking}
          options={(bookings.data ?? []).map((x) => ({ value: x.booking_id ?? '', label: `${x.booking_id}${x.booking_id === movement.booking_id ? ` (${a.fields.newerCapacity})` : ''}` }))} />
      </CommandDialog>
    );
  if (dialog === 'unlink')
    return (
      <CommandDialog {...common} title={a.actions.unlink} description={a.notes.unlink} path={`${base}/unlink-carrier-booking`}
        body={() => missing([[a.fields.booking, booking]]) ?? reasonProblem(reason) ?? { booking_id: booking, reason: reason.trim() }}>
        <SelectField label={a.fields.booking} value={booking} onChange={setBooking}
          options={(movement.bookings ?? []).filter((bk) => bk !== movement.booking_id).map((bk) => ({ value: bk, label: bk }))} />
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (dialog === 'associate')
    return (
      <CommandDialog {...common} title={a.actions.associate} description={a.notes.associate} path={`${base}/house-waybills`}
        body={() => missing([[a.hCols.shipment, shipment]]) ?? (hawb.trim() && !/^[0-9A-Z]{1,12}$/.test(hawb.trim()) ? zhCN.errors.AIR_INVALID_HAWB : { shipment_id: shipment, hawb: hawb.trim() })}>
        <SelectField label={a.hCols.shipment} value={shipment} onChange={setShipment} empty={a.fields.noHouse}
          options={(candidates.data ?? []).map((s) => ({ value: s, label: s }))} />
        <TextField label={a.hCols.hawb} hint={a.fields.hawbHint} value={hawb} onChange={(v) => setHawb(v.toUpperCase())} maxLength={12} />
      </CommandDialog>
    );
  if (dialog === 'finalize')
    return (
      <CommandDialog {...common} title={a.actions.finalize} description={a.notes.finalize} path={`${base}/finalize-doc-facts`} body={() => ({})}>
        <p>{a.notes.finalizeWhat(movement.houses?.length ?? 0)}</p>
      </CommandDialog>
    );
  if (dialog === 'cancel')
    return (
      <CommandDialog {...common} title={a.actions.cancel} description={a.notes.cancel} path={`${base}/cancel`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if ('evidence' in dialog) return <LoadEvidenceDialog shipment={dialog.evidence} onClose={close} onDone={done} />;
  if ('refresh' in dialog)
    return (
      <CommandDialog {...common} title={`${a.actions.refresh} ${dialog.refresh}`} description={a.notes.refresh} path={`${base}/house-waybills/${enc(dialog.refresh)}/refresh`} body={() => ({})}>
        <p>{a.notes.refreshWhat}</p>
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={`${a.actions.end} ${dialog.end}`} description={a.notes.end} path={`${base}/house-waybills/${enc(dialog.end)}/end`} body={() => ({})}>
      <p>{a.notes.endWhat}</p>
    </CommandDialog>
  );
}

// --- the HAWB series ---

export function HawbSeriesPage() {
  const chosen = useLegalEntity();
  const [entity, setEntity] = useState(chosen);
  const allowed = useCan();
  const qc = useQueryClient();
  const [registering, setRegistering] = useState(false);
  const series = useQuery({
    queryKey: ['hawb-series', entity], enabled: entity !== '', retry: false,
    queryFn: ({ signal }) => getJSON<HawbSeries>(`/v1/hawb-series/${enc(entity)}`, signal),
  });
  const notFound = series.isError && (series.error as { problem?: { status?: number } })?.problem?.status === 404;
  return (
    <ListLayout title={a.series.title} state={{ isPending: false, isError: false, error: null, refetch: () => series.refetch() }}
      filters={<div className="w-72"><EntityField value={entity} onChange={setEntity} /></div>}
      actions={entity && notFound && allowed('air:RegisterHawbSeries') ? ( /* a series is registered once (V2.183's review, L1) */
        <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRegistering(true)}>{a.series.register}</Button>
      ) : undefined}>
      <p className="text-[13px] text-idpxyz-textMuted">{a.series.note}</p>
      {!entity ? <p role="status">{a.series.chooseEntity}</p>
        : series.isPending ? <LoadingState title={zhCN.states.loading} />
        : notFound ? <p role="status">{a.series.none}</p>
        : series.isError ? <ProblemView error={series.error} onRetry={() => void series.refetch()} />
        : (
          <Section title={entity}>
            <Facts rows={[
              [a.series.template, <span key="t" className="font-mono">{series.data.data.template}</span>],
              [a.series.first, String(series.data.data.first_number ?? '')],
              [a.series.used, (series.data.data.last ?? []).map((p) => `${p.period || a.series.allTime}: ${p.last}`).join(zhCN.sep) || a.series.unused],
            ]} />
          </Section>
        )}
      {registering && (
        <RegisterSeriesDialog title={a.series.register} description={a.series.registerNote} path={`/v1/hawb-series/${enc(entity)}`} entityInPath
          entity={entity} onClose={() => setRegistering(false)} onDone={() => void qc.invalidateQueries({ queryKey: ['hawb-series', entity] })} example="SHA{seq:7}" />
      )}
    </ListLayout>
  );
}

/** A HAWB or HBL series registered for a legal entity: a template with one {seq:N} and the first number. */
export function seriesBody(template: string, first: string, entity: string, entityInPath: boolean): Record<string, unknown> | string {
  const t = template.trim();
  if ((t.match(/\{seq:(?:[4-9]|10)\}/g) ?? []).length !== 1) return a.series.templateWrong; // the server takes 4 to 10 digits
  if (!/^\d{1,12}$/.test(first.trim()) || Number(first) < 1) return a.series.firstWrong;
  return entityInPath ? { template: t, first_number: Number(first) } : { legal_entity_id: entity, template: t, first_number: Number(first) };
}

/** A series registered; the HBL series' path names no legal entity, so a command kept to resend is kept per entity. */
export function RegisterSeriesDialog({ title, description, path, entity, entityInPath, onClose, onDone, example }: {
  title: string; description: string; path: string; entity: string; entityInPath: boolean; onClose: () => void; onDone: () => void; example: string;
}) {
  const [template, setTemplate] = useState(example);
  const [first, setFirst] = useState('1');
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={title} description={description} path={path} subject={entityInPath ? undefined : entity}
      body={() => seriesBody(template, first, entity, entityInPath)} onDone={onDone}>
      <TextField label={a.series.template} hint={a.series.templateHint} value={template} onChange={setTemplate} required maxLength={40} />
      <TextField label={a.series.first} value={first} onChange={setFirst} required maxLength={12} />
    </CommandDialog>
  );
}

/** FUL takes PHY's latest verified load evidence of a house (ful:RecordVerifiedLoadEvidence): AIR and SEA finalize a
 * movement's doc facts only on FUL's current evidence, refreshing the house after it (十四之二 7). The shipment's
 * revision is read when the dialog opens. */
export function LoadEvidenceDialog({ shipment, onClose, onDone }: { shipment: string; onClose: () => void; onDone: () => void }) {
  const qc = useQueryClient();
  const current = useQuery({ queryKey: ['shipment', shipment, 'revision'], queryFn: ({ signal }) => getJSON<unknown>(`/v1/shipments/${enc(shipment)}`, signal), gcTime: 0 });
  if (current.isPending) return null;
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={`${a.actions.evidence} ${shipment}`} description={a.notes.evidence}
      path={`/v1/shipments/${enc(shipment)}/load-evidence`} revision={current.data?.etag ?? null} body={() => ({})}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['shipment', shipment] }); onDone(); }} onReload={() => void current.refetch()}>
      <p>{a.notes.evidenceWhat}</p>
    </CommandDialog>
  );
}
