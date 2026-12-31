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
import { CarrierDocumentSection, HouseDocumentCell } from '../documents/movement';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { EvidenceFileField, type Evidence } from '../../components/EvidenceFile';
import { EntityField, EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, QtyView, localInstant, newId, useEntityFilter, usePaged, type Qty } from '../../components/Lists';
import { LoadEvidenceDialog, RegisterSeriesDialog, dialogKey, movementTone, useOpenConsolidations } from './air';
import { AssignContainerDialog, VisitsTable, type Visit } from './containers';

// 海运作业 (验收标准_阶段11_界面.md 十四 7, 8; F5): the list, a movement opened on a consolidation and its confirmed
// booking, and the page of one movement: its voyage and cut-offs, its master bills (each with the carrier's file), its
// house bills, its containers, the carrier's reports and its doc facts. SEA's movement routes are hand-written: their
// answers are typed here as SEA's handlers write them, their permissions are "sea:" and SEA's action (十四之二 4).
// 分提单号段: each legal entity's series.

const s = zhCN.oceanMovements;
const enc = encodeURIComponent;
type Summary = components['schemas']['sea.OceanMovementSummary'];
type BookingSummary = components['schemas']['book.CarrierBookingSummary'];
type Consolidation = components['schemas']['phy.Consolidation'];

/** An ocean movement as SEA's GET /v1/ocean-movements/{movement} writes it. */
export interface OceanMovement {
  movement_id: string;
  revision: number;
  state: string;
  doc_facts_version: number;
  kind: string;
  consolidation_id: string;
  operating_legal_entity_id: string;
  carrier_party_id: string;
  carrier_role: string;
  origin: string;
  destination: string;
  booking_id: string;
  capacity_version: number;
  legs: { leg: number; vessel: string; vessel_imo?: string; voyage: string; from: string; to: string; etd: string; eta?: string; current: boolean; booking_id: string; capacity_version: number;
    cut_offs: { kind: string; at: string; time_zone: string; location?: string }[] }[];
  master_bill_number?: string;
  master_bill_kind?: string;
  master_bills: { bill_no: number; number: string; kind: string; status: string; recorded_by: string; recorded_at: string; evidence: { sha256: string } }[];
  houses: { entry_no: number; shipment_id: string; hbl: string; plan_version: number; packs: number; gross_weight?: Qty; volume?: Qty; basis: string; associated_at: string; window_drift: boolean;
    containers: { load_unit_no: number; type_code: string; seal: string; packs: number }[] }[];
  packs: number;
  gross_weight?: Qty;
  volume?: Qty;
}
interface CarrierFact { fact_no: number; kind: string; container_number?: string; bill_number?: string; vessel: string; voyage: string; source: string; reference: string; happened_at: string; recorded_by: string; released?: boolean }
interface DocFactsHead { version: number; status: string; sha256: string; finalized_by: string; finalized_at: string }
interface HblSeries { legal_entity_id: string; template: string; first_number: number; last: { period: string; last: number }[] }

export interface OceanMovementsSearch {
  state?: string;
  kind?: string;
  entity?: string;
  consolidation?: string;
  id?: string;
  master?: string;
  origin?: string;
  destination?: string;
}

export function oceanMovementsParams(q: OceanMovementsSearch, entity: string): Record<string, string> {
  return {
    state: q.state ?? '', kind: q.kind ?? '', legal_entity_id: entity, consolidation_id: (q.consolidation ?? '').trim(), id_starts_with: (q.id ?? '').trim(),
    master_starts_with: (q.master ?? '').trim().toUpperCase(), origin: (q.origin ?? '').trim().toUpperCase(), destination: (q.destination ?? '').trim().toUpperCase(),
  };
}

export const oceanCSVHeader = [s.cols.id, s.cols.state, s.cols.kind, s.cols.master, s.cols.consolidation, s.cols.route, s.cols.vessel, s.cols.etd, s.cols.houses, s.cols.containers, s.cols.legalEntity, s.cols.created];
export function oceanCSVCells(r: Summary): unknown[] {
  return [r.movement_id, r.state, r.kind, r.master_bill_number, r.consolidation_id, `${r.origin?.code ?? ''} → ${r.destination?.code ?? ''}`, [r.vessel, r.voyage].filter(Boolean).join(' '),
    r.etd, r.live_houses, r.live_containers, r.legal_entity_id, r.created_at];
}

export function OceanMovementsPage() {
  const search = useSearch({ strict: false }) as OceanMovementsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const [typed, setTyped] = useState({ id: search.id ?? '', master: search.master ?? '', consolidation: search.consolidation ?? '', origin: search.origin ?? '', destination: search.destination ?? '' });
  const [opening, setOpening] = useState(false);
  const list = usePaged<Summary>('ocean-movements', '/v1/ocean-movement-summaries', oceanMovementsParams(search, entity.value));
  const set = (patch: Partial<OceanMovementsSearch>) => void navigate({ to: '/ocean-movements', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<Summary>[]>(
    () => [
      { id: 'id', header: s.cols.id, accessorFn: (r) => r.movement_id ?? '', cell: (x) => <Link to="/ocean-movements/$id" params={{ id: x.row.original.movement_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.movement_id}</Link> },
      { id: 'state', header: s.cols.state, accessorFn: (r) => enums.name('sea.movement.state', r.state), cell: (x) => <Tag tone={movementTone(x.row.original.state)}>{enums.name('sea.movement.state', x.row.original.state)}</Tag> },
      { id: 'kind', header: s.cols.kind, accessorFn: (r) => enums.name('sea.movement.kind', r.kind) },
      { id: 'master', header: s.cols.master, accessorFn: (r) => r.master_bill_number ?? '', cell: (x) => x.row.original.master_bill_number || <Unset /> },
      { id: 'consolidation', header: s.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '', cell: (x) => <Link to="/consolidations/$id" params={{ id: x.row.original.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.consolidation_id}</Link> },
      { id: 'route', header: s.cols.route, accessorFn: (r) => `${r.origin?.code ?? ''} → ${r.destination?.code ?? ''}` },
      { id: 'vessel', header: s.cols.vessel, accessorFn: (r) => [r.vessel, r.voyage].filter(Boolean).join(' ') },
      { id: 'etd', header: s.cols.etd, accessorFn: (r) => r.etd ?? '', cell: (x) => (x.row.original.etd ? <DateTime at={x.row.original.etd} /> : <Unset />) },
      { id: 'houses', header: s.cols.houses, accessorFn: (r) => r.live_houses ?? 0, sortFn: 'basic' },
      { id: 'containers', header: s.cols.containers, accessorFn: (r) => r.live_containers ?? 0, sortFn: 'basic' },
      { id: 'legalEntity', header: s.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'created', header: s.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={s.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterText label={s.cols.id} value={typed.id} onChange={(v) => setTyped((t) => ({ ...t, id: v }))} />
          <FilterText label={s.cols.master} value={typed.master} onChange={(v) => setTyped((t) => ({ ...t, master: v }))} />
          <FilterSelect label={s.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('sea.movement.state')} />
          <FilterSelect label={s.cols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('sea.movement.kind')} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={s.cols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
          <FilterText label={s.origin} value={typed.origin} width="w-24" onChange={(v) => setTyped((t) => ({ ...t, origin: v }))} />
          <FilterText label={s.destination} value={typed.destination} width="w-24" onChange={(v) => setTyped((t) => ({ ...t, destination: v }))} />
        </FilterForm>
      }
      actions={
        <>
          <Link to="/hbl-series" className="h-9 inline-flex items-center px-3 rounded border border-idpxyz-border text-[14px]">{s.series.title}</Link>
          <Link to="/container-visits" className="h-9 inline-flex items-center px-3 rounded border border-idpxyz-border text-[14px]">{zhCN.containers.title}</Link>
          {allowed('sea:OpenOceanMovement') && (
            <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setOpening(true)}>{s.open}</Button>
          )}
        </>
      }>
      <p className="text-[13px] text-idpxyz-textMuted">{s.listNote}</p>
      <DataTable caption={s.title} columns={columns} rows={list.rows} rowKey={(r) => r.movement_id ?? ''} more={list.more} widthsKey="ocean-movements"
        csv={{ name: `${s.title}.csv`, header: oceanCSVHeader, cells: oceanCSVCells }} />
      {opening && <OpenOceanMovementDialog onClose={() => setOpening(false)} />}
    </ListLayout>
  );
}

function useConfirmedSeaBookings(consolidation: string) {
  return useQuery({
    queryKey: ['carrier-bookings', 'confirmed-sea', consolidation],
    enabled: consolidation.trim() !== '',
    queryFn: async ({ signal }) => {
      const qs = new URLSearchParams({ consolidation_id: consolidation.trim(), status: 'CONFIRMED', mode: 'SEA', limit: '50' });
      return (await getJSON<{ items?: BookingSummary[] }>(`/v1/carrier-bookings?${qs}`, signal)).data.items ?? [];
    },
  });
}

function OpenOceanMovementDialog({ onClose }: { onClose: () => void }) {
  const enums = useEnums();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [id, setId] = useState(newId('OM'));
  const [consolidation, setConsolidation] = useState('');
  const [booking, setBooking] = useState('');
  const bookings = useConfirmedSeaBookings(consolidation);
  const consolidations = useOpenConsolidations('SEA');
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={s.open} description={s.notes.open} path="/v1/ocean-movements"
      body={() => missing([[s.cols.id, id], [s.cols.consolidation, consolidation], [s.fields.booking, booking]]) ?? { movement_id: id.trim(), consolidation_id: consolidation.trim(), booking_id: booking }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['ocean-movements'] }); void navigate({ to: '/ocean-movements/$id', params: { id: id.trim() } }); }}>
      <TextField label={s.cols.id} value={id} onChange={setId} required maxLength={128} />
      <SelectField label={s.cols.consolidation} hint={s.fields.consolidationHint} value={consolidation} onChange={(v) => { setConsolidation(v); setBooking(''); }} none={zhCN.airMovements.fields.noConsolidation}
        options={(consolidations.data ?? []).map((c) => ({ value: c.consolidation_id ?? '', label: `${c.consolidation_id} · ${c.origin?.code ?? ''} → ${c.destination?.code ?? ''}` }))} />
      <SelectField label={s.fields.booking} value={booking} onChange={setBooking} none={consolidation.trim() ? s.fields.noBooking : s.fields.consolidationFirst}
        options={(bookings.data ?? []).map((x) => ({ value: x.booking_id ?? '', label: `${x.booking_id} · ${enums.name('book.kind', x.kind)}` }))} />
    </CommandDialog>
  );
}

// --- one movement ---

type SeaDialog = null | 'link' | 'master' | 'associate' | 'finalize' | 'fact' | 'cancel' | 'assign' | { refresh: string } | { end: string } | { evidence: string };

export function OceanMovementPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const movement = useQuery({ queryKey: ['ocean-movement', id], queryFn: ({ signal }) => getJSON<OceanMovement>(`/v1/ocean-movements/${enc(id)}`, signal) });
  const visits = useQuery({ queryKey: ['ocean-movement', id, 'visits'], queryFn: ({ signal }) => getJSON<{ container_visits?: Visit[] }>(`/v1/ocean-movements/${enc(id)}/container-visits`, signal) });
  const facts = useQuery({ queryKey: ['ocean-movement', id, 'facts'], queryFn: ({ signal }) => getJSON<{ carrier_facts?: CarrierFact[] }>(`/v1/ocean-movements/${enc(id)}/carrier-facts`, signal) });
  const [dialog, setDialog] = useState<SeaDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['ocean-movement', id] });
    void qc.invalidateQueries({ queryKey: ['ocean-movements'] });
    void qc.invalidateQueries({ queryKey: ['container-visits'] });
  };
  if (movement.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (movement.isError) return <div className="p-4"><ProblemView error={movement.error} onRetry={() => void movement.refetch()} /></div>;
  const x = movement.data.data;
  const st = x.state;
  const live = st !== 'CANCELLED';
  const action = (label: string, perm: string, d: SeaDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  const current = x.legs.filter((l) => l.current);
  const tabs = [
    {
      id: 'overview', label: s.tabs.overview,
      content: () => (
        <Section title={s.tabs.overview}>
          <Facts rows={[
            [s.cols.state, <Coded key="s" code={st} name={enums.name('sea.movement.state', st)} />],
            [s.cols.kind, enums.name('sea.movement.kind', x.kind)],
            [s.cols.master, x.master_bill_number ? `${x.master_bill_number} · ${enums.name('sea.master_bill.kind', x.master_bill_kind)}` : <Unset />],
            [s.facts.carrier, `${x.carrier_party_id} · ${enums.name('sea.carrier_role', x.carrier_role)}`],
            [s.cols.consolidation, <Link key="c" to="/consolidations/$id" params={{ id: x.consolidation_id }} className="text-idpxyz-accent underline">{x.consolidation_id}</Link>],
            [s.facts.booking, <Link key="b" to="/bookings/$id" params={{ id: x.booking_id }} className="text-idpxyz-accent underline">{x.booking_id}</Link>],
            [s.cols.route, `${x.origin} → ${x.destination}`],
            [s.cols.vessel, current.map((l) => `${l.vessel} ${l.voyage}`).join(zhCN.sep) || <Unset />],
            [s.facts.packs, String(x.packs)],
            [s.facts.weight, <QtyView key="w" q={x.gross_weight} />],
            [s.facts.volume, <QtyView key="v" q={x.volume} />],
            [s.cols.legalEntity, x.operating_legal_entity_id],
            [s.facts.docFacts, x.doc_facts_version ? zhCN.airMovements.versionN(x.doc_facts_version) : <Unset />],
          ]} />
        </Section>
      ),
    },
    {
      id: 'voyage', label: s.tabs.voyage,
      content: () => (
        <Section title={s.tabs.voyage}>
          <DataTable caption={s.tabs.voyage} rows={x.legs} rowKey={(l) => `${l.booking_id}-${l.capacity_version}-${l.leg}`}
            columns={[
              { id: 'leg', header: s.legCols.leg, accessorFn: (l) => l.leg, sortFn: 'basic' },
              { id: 'vessel', header: s.cols.vessel, accessorFn: (l) => `${l.vessel} ${l.voyage}${l.vessel_imo ? ` (IMO ${l.vessel_imo})` : ''}` },
              { id: 'route', header: s.cols.route, accessorFn: (l) => `${l.from} → ${l.to}` },
              { id: 'etd', header: s.cols.etd, accessorFn: (l) => l.etd, cell: (c) => <DateTime at={c.row.original.etd} /> },
              { id: 'cutOffs', header: s.legCols.cutOffs, enableSorting: false, accessorFn: () => '',
                cell: (c) => (c.row.original.cut_offs.length ? c.row.original.cut_offs.map((k, n) => (
                  <span key={n}>{n > 0 && zhCN.sep}{enums.name('book.cut_off_kind', k.kind)} <DateTime at={k.at} />{k.time_zone !== 'Asia/Shanghai' ? ` (${k.time_zone})` : ''}</span>
                )) : <Unset />) },
              { id: 'current', header: s.legCols.current, accessorFn: (l) => (l.current ? s.legCols.inForce : s.legCols.superseded) },
            ]} />
        </Section>
      ),
    },
    {
      id: 'bills', label: s.tabs.bills,
      content: () => (
        <>
          <Section title={s.masterBills} actions={action(s.actions.master, 'sea:RecordMasterBill', 'master', live)}>
            <DataTable caption={s.masterBills} rows={x.master_bills} rowKey={(m) => String(m.bill_no)}
              columns={[
                { id: 'number', header: s.billCols.number, accessorFn: (m) => m.number },
                { id: 'kind', header: s.billCols.kind, accessorFn: (m) => enums.name('sea.master_bill.kind', m.kind) },
                { id: 'status', header: s.billCols.status, accessorFn: (m) => enums.name('sea.master_bill.status', m.status) },
                { id: 'recorded', header: s.billCols.recorded, accessorFn: (m) => m.recorded_at, cell: (c) => <span><DateTime at={c.row.original.recorded_at} /> · {who(c.row.original.recorded_by)}</span> },
              ]} />
          </Section>
          <Section title={s.houseBills} actions={action(s.actions.associate, 'sea:AssociateHouseBill', 'associate', live)}>
            <DataTable caption={s.houseBills} rows={x.houses} rowKey={(h) => h.shipment_id}
              columns={[
                { id: 'shipment', header: s.hCols.shipment, accessorFn: (h) => h.shipment_id, cell: (c) => <Link to="/shipments/$id" params={{ id: c.row.original.shipment_id }} className="text-idpxyz-accent underline">{c.row.original.shipment_id}</Link> },
                { id: 'hbl', header: s.hCols.hbl, accessorFn: (h) => h.hbl },
                { id: 'packs', header: s.facts.packs, accessorFn: (h) => h.packs, sortFn: 'basic' },
                { id: 'weight', header: s.facts.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.gross_weight} /> },
                { id: 'volume', header: s.facts.volume, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.volume} /> },
                { id: 'basis', header: s.hCols.basis, accessorFn: (h) => enums.name('movement.basis', h.basis) },
                { id: 'containers', header: s.hCols.containers, accessorFn: (h) => h.containers.map((k) => `${k.load_unit_no}/${k.type_code} ${k.seal}`).join(zhCN.sep) },
                { id: 'plan', header: s.hCols.plan, accessorFn: (h) => h.plan_version, cell: (c) => `${zhCN.airMovements.versionN(c.row.original.plan_version)}${c.row.original.window_drift ? ` · ${zhCN.airMovements.hCols.drift}` : ''}` },
                // V2.186: the house's HBL or house sea waybill, linked, or drafted once the facts are final
                { id: 'document', header: zhCN.menu.items.documents, enableSorting: false, accessorFn: () => '',
                  cell: (c) => <HouseDocumentCell consolidationId={x.consolidation_id} shipmentId={c.row.original.shipment_id} movementId={id} sea state={x.state} /> },
                {
                  id: 'actions', header: s.hCols.actions, enableSorting: false, accessorFn: () => '',
                  cell: (c) => (
                    <span className="flex gap-1">
                      {live && allowed('ful:RecordVerifiedLoadEvidence') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ evidence: c.row.original.shipment_id })}>{zhCN.airMovements.actions.evidence}</Button>}
                      {live && allowed('sea:RefreshHouseBillFacts') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ refresh: c.row.original.shipment_id })}>{s.actions.refresh}</Button>}
                      {live && allowed('sea:EndHouseBillAssociation') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ end: c.row.original.shipment_id })}>{s.actions.end}</Button>}
                    </span>
                  ),
                },
              ]} />
          </Section>
          <CarrierDocumentSection movementId={id} state={x.state} />
        </>
      ),
    },
    {
      id: 'containers', label: s.tabs.containers,
      content: () => (
        <Section title={s.tabs.containers} actions={action(s.actions.assign, 'sea:AssignContainer', 'assign', live && x.kind === 'SEA_LCL_OWN')}>
          {visits.isError ? <ProblemView error={visits.error} onRetry={() => void visits.refetch()} />
            : <VisitsTable visits={visits.data?.data.container_visits ?? []} />}
        </Section>
      ),
    },
    {
      id: 'facts', label: s.tabs.facts,
      content: () => (
        <Section title={s.tabs.facts} actions={action(s.actions.fact, 'sea:RecordOceanCarrierFact', 'fact', live)}>
          <DataTable caption={s.tabs.facts} rows={facts.data?.data.carrier_facts ?? []} rowKey={(f) => String(f.fact_no)}
            columns={[
              { id: 'no', header: s.factCols.no, accessorFn: (f) => f.fact_no, sortFn: 'basic' }, // what a release names (V2.202)
              { id: 'kind', header: s.factCols.kind, accessorFn: (f) => enums.name('sea.carrier_fact.kind', f.kind) },
              { id: 'what', header: s.factCols.what, accessorFn: (f) => f.container_number || f.bill_number || '' },
              { id: 'vessel', header: s.cols.vessel, accessorFn: (f) => `${f.vessel} ${f.voyage}` },
              { id: 'happened', header: s.factCols.happened, accessorFn: (f) => f.happened_at, cell: (c) => <DateTime at={c.row.original.happened_at} /> },
              { id: 'source', header: s.factCols.source, accessorFn: (f) => `${f.source} · ${f.reference}` },
              { id: 'counts', header: s.factCols.counts, accessorFn: (f) => (f.released ? s.factReleased : '') }, // V2.202
            ]} />
        </Section>
      ),
    },
    { id: 'docFacts', label: s.tabs.docFacts, content: () => <OceanDocFactsView id={id} version={x.doc_facts_version} /> },
  ];
  return (
    <>
      <DetailPage back={{ to: '/ocean-movements', label: s.title }} title={x.movement_id}
        subtitle={`${x.master_bill_number ?? ''} · ${x.origin} → ${x.destination}`}
        status={<Tag tone={movementTone(st)}>{enums.name('sea.movement.state', st)}</Tag>}
        actions={[
          action(s.actions.link, 'sea:LinkCarrierBooking', 'link', live),
          action(s.actions.finalize, 'sea:FinalizeOceanDocFacts', 'finalize', st === 'OPEN' && x.houses.length > 0),
          action(s.actions.cancel, 'sea:CancelOceanMovement', 'cancel', live && x.houses.length === 0),
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : tabs[0]?.id}
        onTab={(t) => void navigate({ to: '/ocean-movements/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true })} />
      <SeaCommands key={dialogKey(dialog)} movement={x} revision={movement.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

function OceanDocFactsView({ id, version }: { id: string; version: number }) {
  const facts = useQuery({ queryKey: ['ocean-movement', id, 'doc-facts', version], enabled: version > 0,
    queryFn: ({ signal }) => getJSON<DocFactsHead>(`/v1/ocean-movements/${enc(id)}/doc-facts/${version}`, signal) });
  if (version === 0) return <Section title={s.tabs.docFacts}><p role="status">{zhCN.airMovements.docFacts.none}</p></Section>;
  if (facts.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (facts.isError) return <ProblemView error={facts.error} onRetry={() => void facts.refetch()} />;
  const f = facts.data.data;
  return (
    <Section title={zhCN.airMovements.versionN(f.version)}>
      <Facts rows={[
        [zhCN.airMovements.docFacts.status, f.status],
        [zhCN.airMovements.docFacts.finalized, <span key="f"><DateTime at={f.finalized_at} /> · {who(f.finalized_by)}</span>],
        [zhCN.airMovements.docFacts.sha256, <span key="h" className="font-mono text-[12px] break-all">{f.sha256}</span>],
      ]} />
    </Section>
  );
}

/** The consolidation's live members not yet on the movement. */
function useHouseCandidates(consolidation: string, on: string[]) {
  return useQuery({
    queryKey: ['consolidation', consolidation],
    queryFn: ({ signal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(consolidation)}`, signal),
    select: (r) => (r.data.members ?? []).filter((m) => !on.includes(m.shipment_id ?? '')).map((m) => m.shipment_id ?? ''),
  });
}

/** A carrier's report: its kind, what it names (a container or a bill, never both), the vessel and voyage, its source
 * and reference, the file's SHA-256 and when it happened. */
export function factBody(f: { kind: string; container: string; bill: string; vessel: string; voyage: string; source: string; reference: string; happened: string }, file: Evidence | null): Record<string, unknown> | string {
  const m = missing([[s.factCols.kind, f.kind], [s.cols.vessel, f.vessel], [s.fields.voyage, f.voyage], [s.factCols.source, f.source], [s.fields.reference, f.reference]]);
  if (m) return m;
  if (!!f.container.trim() === !!f.bill.trim()) return s.fields.oneTarget;
  if (!file) return zhCN.command.required(zhCN.evidenceFile.label);
  const at = localInstant(f.happened);
  if (!at) return s.fields.happenedWrong;
  return {
    kind: f.kind, ...(f.container.trim() ? { container_number: f.container.trim().toUpperCase() } : { bill_number: f.bill.trim().toUpperCase() }),
    vessel: f.vessel.trim(), voyage: f.voyage.trim().toUpperCase(), source: f.source.trim(), reference: f.reference.trim(), sha256: file.sha256, happened_at: at,
  };
}

function SeaCommands({ movement, revision, dialog, close, done }: { movement: OceanMovement; revision: string | null; dialog: SeaDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const id = movement.movement_id;
  const base = `/v1/ocean-movements/${enc(id)}`;
  const leg = movement.legs.find((l) => l.current);
  const [number, setNumber] = useState('');
  const [kind, setKind] = useState(movement.kind === 'SEA_LCL_COLOAD' ? 'COLOAD_BILL' : 'CARRIER_MBL');
  const [file, setFile] = useState<Evidence | null>(null);
  const [shipment, setShipment] = useState('');
  const [hbl, setHbl] = useState('');
  const [reason, setReason] = useState('');
  const [fact, setFact] = useState({ kind: 'LOADED_ON_BOARD', container: '', bill: '', vessel: leg?.vessel ?? '', voyage: leg?.voyage ?? '', source: '', reference: '', happened: '' });
  const candidates = useHouseCandidates(movement.consolidation_id, movement.houses.map((h) => h.shipment_id));
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  if (dialog === 'assign') return <AssignContainerDialog movement={movement} onClose={close} onDone={done} />;
  if (dialog === 'link')
    return (
      <CommandDialog {...common} title={s.actions.link} description={s.notes.link} path={`${base}/link-carrier-booking`} body={() => ({})}>
        <p>{s.notes.linkWhat(movement.booking_id)}</p>
      </CommandDialog>
    );
  if (dialog === 'master')
    return (
      <CommandDialog {...common} title={s.actions.master} description={s.notes.master} path={`${base}/master-bills`}
        body={() => missing([[s.billCols.number, number]]) ?? (!/^[0-9A-Z]+([/-][0-9A-Z]+)*$/.test(number.trim().toUpperCase()) || number.trim().length > 35 ? zhCN.errors.SEA_INVALID_MASTER_BILL
          : !file ? zhCN.command.required(zhCN.evidenceFile.label) : { number: number.trim().toUpperCase(), kind, evidence: file })}>
        <TextField label={s.billCols.number} hint={s.fields.numberHint} value={number} onChange={setNumber} required maxLength={35} />
        <SelectField label={s.billCols.kind} value={kind} onChange={setKind}
          options={enums.options('sea.master_bill.kind').filter((o) => (movement.kind === 'SEA_LCL_COLOAD' ? o.value === 'COLOAD_BILL' : o.value !== 'COLOAD_BILL'))} />
        <EvidenceFileField module="SEA" onChange={setFile} />
      </CommandDialog>
    );
  if (dialog === 'associate')
    return (
      <CommandDialog {...common} title={s.actions.associate} description={s.notes.associate} path={`${base}/house-bills`}
        body={() => missing([[s.hCols.shipment, shipment]]) ?? (hbl.trim() && !/^[0-9A-Z]{1,16}$/.test(hbl.trim()) ? zhCN.errors.SEA_INVALID_HBL : { shipment_id: shipment, hbl: hbl.trim() })}>
        <SelectField label={s.hCols.shipment} value={shipment} onChange={setShipment} none={zhCN.airMovements.fields.noHouse}
          options={(candidates.data ?? []).map((v) => ({ value: v, label: v }))} />
        <TextField label={s.hCols.hbl} hint={s.fields.hblHint} value={hbl} onChange={(v) => setHbl(v.toUpperCase())} maxLength={16} />
      </CommandDialog>
    );
  if (dialog === 'finalize')
    return (
      <CommandDialog {...common} title={s.actions.finalize} description={s.notes.finalize} path={`${base}/finalize-doc-facts`} body={() => ({})}>
        <p>{zhCN.airMovements.notes.finalizeWhat(movement.houses.length)}</p>
      </CommandDialog>
    );
  if (dialog === 'fact')
    return (
      <CommandDialog {...common} title={s.actions.fact} description={s.notes.fact} path={`${base}/carrier-facts`} body={() => factBody(fact, file)}>
        <SelectField label={s.factCols.kind} value={fact.kind} onChange={(v) => setFact({ ...fact, kind: v })} options={enums.options('sea.carrier_fact.kind')} />
        <TextField label={s.fields.container} hint={s.fields.oneTarget} value={fact.container} onChange={(v) => setFact({ ...fact, container: v })} maxLength={11} />
        <TextField label={s.fields.bill} value={fact.bill} onChange={(v) => setFact({ ...fact, bill: v })} maxLength={35} />
        <TextField label={s.cols.vessel} value={fact.vessel} onChange={(v) => setFact({ ...fact, vessel: v })} required maxLength={35} />
        <TextField label={s.fields.voyage} value={fact.voyage} onChange={(v) => setFact({ ...fact, voyage: v })} required maxLength={17} />
        <TextField label={s.factCols.source} hint={s.fields.sourceHint} value={fact.source} onChange={(v) => setFact({ ...fact, source: v })} required maxLength={64} />
        <TextField label={s.fields.reference} value={fact.reference} onChange={(v) => setFact({ ...fact, reference: v })} required maxLength={128} />
        <DateTimeField label={s.factCols.happened} value={fact.happened} onChange={(v) => setFact({ ...fact, happened: v })} />
        <EvidenceFileField module="SEA" onChange={setFile} />
      </CommandDialog>
    );
  if (dialog === 'cancel')
    return (
      <CommandDialog {...common} title={s.actions.cancel} description={s.notes.cancel} path={`${base}/cancel`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if ('evidence' in dialog) return <LoadEvidenceDialog shipment={dialog.evidence} onClose={close} onDone={done} />;
  if ('refresh' in dialog)
    return (
      <CommandDialog {...common} title={`${s.actions.refresh} ${dialog.refresh}`} description={s.notes.refresh} path={`${base}/house-bills/${enc(dialog.refresh)}/refresh`} body={() => ({})}>
        <p>{zhCN.airMovements.notes.refreshWhat}</p>
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={`${s.actions.end} ${dialog.end}`} description={s.notes.end} path={`${base}/house-bills/${enc(dialog.end)}/end`} body={() => ({})}>
      <p>{s.notes.endWhat}</p>
    </CommandDialog>
  );
}

// --- the HBL series ---

export function HblSeriesPage() {
  const chosen = useLegalEntity();
  const [entity, setEntity] = useState(chosen);
  const allowed = useCan();
  const qc = useQueryClient();
  const [registering, setRegistering] = useState(false);
  const series = useQuery({
    queryKey: ['hbl-series', entity], enabled: entity !== '', retry: false,
    queryFn: ({ signal }) => getJSON<HblSeries>(`/v1/hbl-series/${enc(entity)}`, signal),
  });
  const notFound = series.isError && (series.error as { problem?: { status?: number } })?.problem?.status === 404;
  return (
    <ListLayout title={s.series.title} state={{ isPending: false, isError: false, error: null, refetch: () => series.refetch() }}
      filters={<div className="w-72"><EntityField value={entity} onChange={setEntity} /></div>}
      actions={entity && notFound && allowed('sea:RegisterHblSeries') ? (
        <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRegistering(true)}>{zhCN.airMovements.series.register}</Button>
      ) : undefined}>
      <p className="text-[13px] text-idpxyz-textMuted">{s.series.note}</p>
      {!entity ? <p role="status">{zhCN.airMovements.series.chooseEntity}</p>
        : series.isPending ? <LoadingState title={zhCN.states.loading} />
        : notFound ? <p role="status">{s.series.none}</p>
        : series.isError ? <ProblemView error={series.error} onRetry={() => void series.refetch()} />
        : (
          <Section title={entity}>
            <Facts rows={[
              [zhCN.airMovements.series.template, <span key="t" className="font-mono">{series.data.data.template}</span>],
              [zhCN.airMovements.series.first, String(series.data.data.first_number)],
              [zhCN.airMovements.series.used, series.data.data.last.map((p) => `${p.period || zhCN.airMovements.series.allTime}: ${p.last}`).join(zhCN.sep) || zhCN.airMovements.series.unused],
            ]} />
          </Section>
        )}
      {registering && (
        <RegisterSeriesDialog title={zhCN.airMovements.series.register} description={s.series.registerNote} path="/v1/hbl-series" entityInPath={false}
          entity={entity} onClose={() => setRegistering(false)} onDone={() => void qc.invalidateQueries({ queryKey: ['hbl-series', entity] })} example="SHAHBL{seq:6}" />
      )}
    </ListLayout>
  );
}
