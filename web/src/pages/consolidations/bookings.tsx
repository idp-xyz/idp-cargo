import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { EvidenceFileField, type Evidence } from '../../components/EvidenceFile';
import {
  EntityField, EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, PartyField, localInstant, localValue, newId, qtyText, today, useEntityFilter,
  useParties, usePaged, volumeOf, weightOf,
} from '../../components/Lists';
import { OperationResult, type ExecutionOperation } from './operations';

// 订舱 (验收标准_阶段11_界面.md 十三 8; F4, F5): the list, a new booking, and the page of one booking: its request and its
// versions, the capacity the carrier confirmed and its history, the carrier's references; each step of the booking with
// the carrier is its own command, a carrier's answer with its evidence file; the carrier's change followed in one step,
// a booking released from its master in one step; the cut-offs due.

const b = zhCN.bookings;
const enc = encodeURIComponent;
type BookingSummary = components['schemas']['book.CarrierBookingSummary'];
type CarrierBooking = components['schemas']['book.CarrierBooking'];
type CapacityLineView = components['schemas']['book.CapacityLineView'];
type CutOffDue = components['schemas']['book.CutOffDue'];
type ConsolidationSummary = components['schemas']['phy.ConsolidationSummary'];
type Location = components['schemas']['kernel.LocationCode'];

export function bookingTone(status?: string): 'neutral' | 'danger' | 'warning' | 'info' {
  return status === 'CONFIRMED' ? 'info' : status === 'CANCELLED' || status === 'REJECTED' || status === 'DECLINED_BY_CARRIER' ? 'danger' : status === 'DRAFT' ? 'neutral' : 'warning';
}

export interface BookingsSearch {
  status?: string;
  mode?: string;
  kind?: string;
  carrier?: string;
  entity?: string;
  consolidation?: string;
  id?: string;
}

export function bookingsParams(s: BookingsSearch, entity: string): Record<string, string> {
  return {
    status: s.status ?? '', mode: s.mode ?? '', kind: s.kind ?? '', carrier_party_id: s.carrier ?? '', legal_entity_id: entity, consolidation_id: (s.consolidation ?? '').trim(),
    id_starts_with: (s.id ?? '').trim(),
  };
}

/** Air bookings name airports by their IATA code; sea ones by UN/LOCODE. */
const isAir = (kind?: string) => kind === 'AIR_CONSOL';
function locationOf(kind: string, code: string): Location | undefined {
  const v = code.trim().toUpperCase();
  if (!v) return undefined;
  return isAir(kind) ? { scheme: 'IATA', code: v } : { scheme: 'UNLOCODE', code: v };
}

export function BookingsPage() {
  const search = useSearch({ strict: false }) as BookingsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const carriers = useParties('CARRIER');
  const [typed, setTyped] = useState({ id: search.id ?? '', consolidation: search.consolidation ?? '' });
  const [creating, setCreating] = useState(false);
  const list = usePaged<BookingSummary>('carrier-bookings', '/v1/carrier-bookings', bookingsParams(search, entity.value));
  const set = (patch: Partial<BookingsSearch>) => void navigate({ to: '/bookings', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<BookingSummary>[]>(
    () => [
      { id: 'id', header: b.cols.id, accessorFn: (r) => r.booking_id ?? '', cell: (x) => <Link to="/bookings/$id" params={{ id: x.row.original.booking_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.booking_id}</Link> },
      { id: 'kind', header: b.cols.kind, accessorFn: (r) => enums.name('book.kind', r.kind) },
      { id: 'status', header: b.cols.status, accessorFn: (r) => enums.name('book.status', r.status), cell: (x) => <Tag tone={bookingTone(x.row.original.status)}>{enums.name('book.status', x.row.original.status)}</Tag> },
      { id: 'carrier', header: b.cols.carrier, accessorFn: (r) => r.carrier_party_id ?? '' },
      { id: 'consolidation', header: b.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '', cell: (x) => <Link to="/consolidations/$id" params={{ id: x.row.original.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.consolidation_id}</Link> },
      { id: 'mawb', header: b.cols.mawb, accessorFn: (r) => r.mawb_number ?? '' },
      { id: 'legalEntity', header: b.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'created', header: b.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={b.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterText label={b.search} value={typed.id} onChange={(v) => setTyped((t) => ({ ...t, id: v }))} />
          <FilterSelect label={b.cols.status} value={search.status ?? ''} onChange={(v) => set({ status: v })} options={enums.options('book.status')} />
          <FilterSelect label={b.mode} value={search.mode ?? ''} onChange={(v) => set({ mode: v })} options={enums.options('phy.mode')} />
          <FilterSelect label={b.cols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('book.kind')} />
          <FilterSelect label={b.cols.carrier} value={search.carrier ?? ''} onChange={(v) => set({ carrier: v })} options={carriers} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={b.cols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
        </FilterForm>
      }
      actions={
        <>
          <Link to="/cut-offs" className="h-9 inline-flex items-center px-3 rounded border border-idpxyz-border text-[14px]">{b.cutOffs}</Link>
          {allowed('book:DraftCarrierBooking') && (
            <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setCreating(true)}>{b.newBooking}</Button>
          )}
        </>
      }>
      <DataTable caption={b.title} columns={columns} rows={list.rows} rowKey={(r) => r.booking_id ?? ''} more={list.more} widthsKey="bookings"
        csv={{ name: `${b.title}.csv`, header: Object.values(b.cols), cells: (r) => [r.booking_id, r.kind, enums.name('book.status', r.status), r.carrier_party_id, r.consolidation_id, r.mawb_number, r.legal_entity_id, r.created_at] }} />
      {creating && <NewBookingDialog onClose={() => setCreating(false)} />}
    </ListLayout>
  );
}

// --- the request: legs and capacity ---

export interface LegForm {
  loading: string;
  discharge: string;
  flight: string;
  vessel: string;
  voyage: string;
  date: string;
}
export interface RequestForm {
  legs: LegForm[];
  pieces: string;
  weight: string;
  volume: string;
  equipment: string; // "22G1 x2, 45G1 x1"
  ulds?: UldForm[]; // an air request's ULDs
  handling: string;
  reference: string;
}
const emptyLeg = (): LegForm => ({ loading: '', discharge: '', flight: '', vessel: '', voyage: '', date: today(3) });
const emptyRequest = (): RequestForm => ({ legs: [emptyLeg()], pieces: '', weight: '', volume: '', equipment: '', handling: '', reference: '' });

/** A ULD an airline confirms on a line, as the form holds it (V2.185's review, M1): every field BOOK keeps, so that a line
 * sent back unchanged keeps its limits and contour; whole kilograms. */
export interface UldForm { type: string; count: string; deck: string; contour: string; maxGross: string; basis: string; maxCargo: string }
type UldRecord = { type?: string; count?: number; deck?: string; contour?: string; max_gross_kg?: number; max_cargo_kg?: number; basis?: string };
export const uldFormsOf = (us?: UldRecord[]): UldForm[] => (us ?? []).map((x) => ({
  type: x.type ?? '', count: String(x.count ?? ''), deck: x.deck ?? '', contour: x.contour ?? '', maxGross: x.max_gross_kg ? String(x.max_gross_kg) : '',
  basis: x.basis ?? '', maxCargo: x.max_cargo_kg ? String(x.max_cargo_kg) : '',
}));
export const uldsText = (us?: UldRecord[], deckName: (d: string) => string = (d) => d) =>
  (us ?? []).map((x) => `${x.type} ×${x.count}${x.deck ? ` ${deckName(x.deck)}` : ''}${x.contour ? ` ${x.contour}` : ''}${x.max_gross_kg ? ` ≤${x.max_gross_kg}kg` : ''}`).join(', ');

/** The ULDs as BOOK takes them (its ULD.valid and ulds): a type, 1 to 99 of it, a deck or none, a contour or none, the
 * maximum gross with its basis, the maximum cargo not above it; one entry per type, deck and contour. */
export function uldsBody(forms: UldForm[]): UldRecord[] | string {
  const out: UldRecord[] = [];
  const seen = new Set<string>();
  const kg = (v: string) => (v.trim() === '' ? 0 : /^\d{1,6}$/.test(v.trim()) && Number(v) <= 100_000 ? Number(v) : NaN);
  for (const f of forms) {
    const type = f.type.trim().toUpperCase();
    const contour = f.contour.trim().toUpperCase();
    const [maxGross, maxCargo] = [kg(f.maxGross), kg(f.maxCargo)];
    if (!/^[ADRPF][A-Z]{2}$/.test(type)) return b.uldTypeWrong;
    if (!/^\d{1,2}$/.test(f.count.trim()) || Number(f.count) < 1) return b.uldCountWrong;
    if (contour && !/^[A-Z0-9]{1,8}$/.test(contour)) return b.uldContourWrong;
    if (Number.isNaN(maxGross) || Number.isNaN(maxCargo) || (maxGross > 0 && maxCargo > maxGross)) return b.uldKgWrong;
    if ((maxGross > 0) !== (f.basis.trim() !== '')) return b.uldBasisWrong;
    const key = `${type}|${f.deck}|${contour}`;
    if (seen.has(key)) return b.uldDuplicate;
    seen.add(key);
    out.push({ type, count: Number(f.count), ...(f.deck ? { deck: f.deck } : {}), ...(contour ? { contour } : {}), ...(maxGross ? { max_gross_kg: maxGross, basis: f.basis.trim() } : {}),
      ...(maxCargo ? { max_cargo_kg: maxCargo } : {}) });
  }
  return out;
}

function UldRows({ value, onChange }: { value: UldForm[]; onChange: (v: UldForm[]) => void }) {
  const enums = useEnums();
  const set = (n: number, patch: Partial<UldForm>) => onChange(value.map((x, i) => (i === n ? { ...x, ...patch } : x)));
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="text-[14px]">{b.fields.ulds}</legend>
      <p className="text-[13px] text-idpxyz-textMuted">{b.fields.uldsHint}</p>
      {value.map((f, n) => (
        <div key={n} className="flex flex-col gap-2 border border-idpxyz-border rounded px-3 py-2">
          <TextField label={b.uld.type} hint={b.uld.typeHint} value={f.type} onChange={(v) => set(n, { type: v })} required maxLength={3} />
          <TextField label={b.uld.count} value={f.count} onChange={(v) => set(n, { count: v })} required maxLength={2} />
          <SelectField label={b.uld.deck} value={f.deck} onChange={(v) => set(n, { deck: v })} empty={b.uld.anyDeck} options={enums.options('phy.deck')} />
          <TextField label={b.uld.contour} value={f.contour} onChange={(v) => set(n, { contour: v })} maxLength={8} />
          <TextField label={b.uld.maxGross} value={f.maxGross} onChange={(v) => set(n, v.trim() === '' ? { maxGross: v, basis: '' } : { maxGross: v })} maxLength={6} />
          {f.maxGross.trim() !== '' && <TextField label={b.uld.basis} hint={b.uld.basisHint} value={f.basis} onChange={(v) => set(n, { basis: v })} required maxLength={200} />}
          <TextField label={b.uld.maxCargo} value={f.maxCargo} onChange={(v) => set(n, { maxCargo: v })} maxLength={6} />
          <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => onChange(value.filter((_, i) => i !== n))}>{b.uld.remove}</Button>
        </div>
      ))}
      <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => onChange([...value, { type: '', count: '1', deck: '', contour: '', maxGross: '', basis: '', maxCargo: '' }])}>{b.uld.add}</Button>
    </fieldset>
  );
}

/** The equipment typed as "22G1 x2, 45G1 x1": its size types and counts; null when it is not written so. */
export function equipmentOf(text: string): { size_type: string; count: number }[] | null {
  const parts = text.split(/[,\uFF0C]/).map((p) => p.trim()).filter(Boolean);
  const out: { size_type: string; count: number }[] = [];
  for (const p of parts) {
    const m = /^([0-9A-Z]{4})\s*[xX×*]\s*(\d{1,3})$/.exec(p.toUpperCase());
    if (!m || Number(m[2]) < 1) return null;
    out.push({ size_type: m[1]!, count: Number(m[2]) });
  }
  return out;
}

/** The capacity as BOOK takes it; a message when a field is wrong. */
/** The units a booking's quantities are in: its request's (a new one: KGM and DMQ), so that BOOK compares like with like
 * (V2.182's review, M3). */
export interface Units {
  weight: string;
  volume: string;
}
export const newUnits: Units = { weight: 'KGM', volume: 'DMQ' };
export function unitsOf(x: CarrierBooking): Units {
  const c = (x.request_in_force ?? x.request)?.capacity;
  return { weight: c?.gross_weight?.unit || newUnits.weight, volume: c?.volume?.unit || newUnits.volume };
}

/** What a kind's capacity holds (BOOK's rule, V2.182's review M2): air pieces, weight and maybe volume; a sea co-load
 * weight and volume; sea equipment the equipment only. */
export function takes(kind: string): { pieces: boolean; weight: boolean; volume: boolean; equipment: boolean } {
  if (kind === 'SEA_LCL_CONSOL_EQUIPMENT') return { pieces: false, weight: false, volume: false, equipment: true };
  if (kind === 'SEA_LCL_CO_LOAD') return { pieces: false, weight: true, volume: true, equipment: false };
  return { pieces: true, weight: true, volume: true, equipment: false };
}

/** The capacity as BOOK takes it, by kind and in the booking's units; a message when a field is wrong. */
export function capacityOf(f: { pieces: string; weight: string; volume: string; equipment?: string }, kind: string, units: Units = newUnits, hasUlds = false): Record<string, unknown> | string {
  const t = takes(kind);
  if (t.equipment) {
    const eq = equipmentOf(f.equipment ?? '');
    return eq === null || eq.length === 0 ? b.equipmentWrong : { pieces: 0, equipment: eq };
  }
  // an air capacity of ULDs alone may name no pieces (BOOK: pieces or ULDs; V2.185's review, L4)
  const noPieces = hasUlds && (f.pieces.trim() === '' || /^0+$/.test(f.pieces.trim())); // BOOK keeps a ULD-only line's pieces as 0 (V2.185's recheck, N1)
  if (t.pieces && !noPieces && (!/^\d{1,9}$/.test(f.pieces.trim()) || Number(f.pieces) < 1)) return zhCN.orders.packsWhole;
  const w = weightOf(f.weight, units.weight);
  if (typeof w === 'string') return w;
  const v = volumeOf(f.volume, units.volume);
  if (typeof v === 'string') return v;
  if (kind === 'SEA_LCL_CO_LOAD' && !v) return zhCN.command.required(zhCN.orders.fields.volume);
  return { pieces: t.pieces && !noPieces ? Number(f.pieces) : 0, gross_weight: w, ...(v ? { volume: v } : {}) };
}

export function requestBody(f: RequestForm, kind: string, units: Units = newUnits): Record<string, unknown> | string {
  if (f.legs.length === 0) return b.legsWrong;
  const legs = [];
  for (const l of f.legs) {
    const m = missing([[b.fields.loading, l.loading], [b.fields.discharge, l.discharge], [b.fields.date, l.date]]);
    if (m) return m;
    if (isAir(kind) && !l.flight.trim()) return zhCN.command.required(b.fields.flight);
    legs.push({
      loading: locationOf(kind, l.loading), discharge: locationOf(kind, l.discharge), departure_date: l.date.trim(),
      ...(isAir(kind) ? { flight: l.flight.trim().toUpperCase() } : { vessel: l.vessel.trim(), voyage: l.voyage.trim() }),
    });
  }
  const base = capacityOf(f, kind, units, isAir(kind) && (f.ulds ?? []).length > 0);
  if (typeof base === 'string') return base;
  const ulds = isAir(kind) ? uldsBody(f.ulds ?? []) : [];
  if (typeof ulds === 'string') return ulds;
  const capacity = ulds.length ? { ...base, ulds } : base;
  const handling = f.handling.split(/[,\uFF0C\s]+/).map((h) => h.trim().toUpperCase()).filter(Boolean);
  return { legs, capacity, ...(handling.length ? { handling_codes: handling } : {}), ...(f.reference.trim() ? { forwarder_reference: f.reference.trim() } : {}) };
}

function RequestFields({ kind, value, onChange }: { kind: string; value: RequestForm; onChange: (v: RequestForm) => void }) {
  const setLeg = (i: number, patch: Partial<LegForm>) => onChange({ ...value, legs: value.legs.map((l, j) => (j === i ? { ...l, ...patch } : l)) });
  const air = isAir(kind);
  return (
    <>
      {value.legs.map((l, i) => (
        <fieldset key={i} className="border border-idpxyz-border rounded p-2 flex flex-col gap-2">
          <legend className="px-1 text-[13px] text-idpxyz-textMuted">{b.legN(i + 1)}</legend>
          <TextField label={air ? b.fields.loadingAirport : b.fields.loading} hint={air ? b.fields.airportHint : b.fields.locodeHint} value={l.loading} onChange={(v) => setLeg(i, { loading: v })} required maxLength={5} />
          <TextField label={air ? b.fields.dischargeAirport : b.fields.discharge} hint={air ? b.fields.airportHint : b.fields.locodeHint} value={l.discharge} onChange={(v) => setLeg(i, { discharge: v })} required maxLength={5} />
          {air ? (
            <TextField label={b.fields.flight} value={l.flight} onChange={(v) => setLeg(i, { flight: v })} required maxLength={8} />
          ) : (
            <>
              <TextField label={b.fields.vessel} value={l.vessel} onChange={(v) => setLeg(i, { vessel: v })} maxLength={64} />
              <TextField label={b.fields.voyage} value={l.voyage} onChange={(v) => setLeg(i, { voyage: v })} maxLength={16} />
            </>
          )}
          <TextField label={b.fields.date} hint="YYYY-MM-DD" value={l.date} onChange={(v) => setLeg(i, { date: v })} required maxLength={10} />
          {value.legs.length > 1 && <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => onChange({ ...value, legs: value.legs.filter((_, j) => j !== i) })}>{b.actions.removeLeg}</Button>}
        </fieldset>
      ))}
      <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => onChange({ ...value, legs: [...value.legs, emptyLeg()] })}>{b.actions.addLeg}</Button>
      {takes(kind).pieces && <TextField label={b.fields.pieces} value={value.pieces} onChange={(v) => onChange({ ...value, pieces: v })} required maxLength={9} />}
      {takes(kind).weight && <TextField label={zhCN.orders.fields.weight} value={value.weight} onChange={(v) => onChange({ ...value, weight: v })} required maxLength={16} />}
      {takes(kind).volume && <TextField label={zhCN.orders.fields.volume} value={value.volume} onChange={(v) => onChange({ ...value, volume: v })} required={kind === 'SEA_LCL_CO_LOAD'} maxLength={16} />}
      {takes(kind).equipment && <TextField label={b.fields.equipment} hint={b.fields.equipmentHint} value={value.equipment} onChange={(v) => onChange({ ...value, equipment: v })} required maxLength={200} />}
      {isAir(kind) && <UldRows value={value.ulds ?? []} onChange={(v) => onChange({ ...value, ulds: v })} />}
      <TextField label={b.fields.handling} hint={b.fields.handlingHint} value={value.handling} onChange={(v) => onChange({ ...value, handling: v })} maxLength={100} />
      <TextField label={b.fields.reference} value={value.reference} onChange={(v) => onChange({ ...value, reference: v })} maxLength={35} />
    </>
  );
}

/** A new booking (十三 8): from the list, or from a consolidation's workbench (its consolidation, mode and legal entity set). */
export function NewBookingDialog({ onClose, consolidation }: { onClose: () => void; consolidation?: { id: string; mode: string; legalEntity: string } }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const current = useLegalEntity();
  const [id, setId] = useState(() => newId('BK'));
  const [kind, setKind] = useState(consolidation?.mode === 'SEA' ? 'SEA_LCL_CONSOL_EQUIPMENT' : 'AIR_CONSOL');
  const [entity, setEntity] = useState(consolidation?.legalEntity ?? current);
  const [carrier, setCarrier] = useState('');
  const [consol, setConsol] = useState(consolidation?.id ?? '');
  const [request, setRequest] = useState<RequestForm>(emptyRequest);
  const mode = isAir(kind) ? 'AIR' : 'SEA';
  const open = useQuery({
    queryKey: ['consolidations', 'for-booking', mode, entity],
    queryFn: async ({ signal }) => (await getJSON<{ items?: ConsolidationSummary[] }>(`/v1/consolidations?mode=${mode}&operating_legal_entity_id=${enc(entity)}&and_closed=true&limit=200`, signal)).data.items ?? [],
    enabled: !consolidation && !!entity,
  });
  const kinds = enums.options('book.kind').filter((o) => (consolidation ? (consolidation.mode === 'AIR' ? o.value === 'AIR_CONSOL' : o.value !== 'AIR_CONSOL') : true));
  return (
    <CommandDialog open onOpenChange={(v) => !v && onClose()} title={b.newBooking} path="/v1/bookings"
      body={() => {
        const m = missing([[b.fields.id, id], [zhCN.lists.legalEntity, entity], [b.fields.carrier, carrier], [b.cols.consolidation, consol]]);
        if (m) return m;
        const r = requestBody(request, kind);
        return typeof r === 'string' ? r : { booking_id: id.trim(), kind, legal_entity_id: entity, carrier_party_id: carrier, consolidation_id: consol, request: r };
      }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['carrier-bookings'] }); void navigate({ to: '/bookings/$id', params: { id: id.trim() } }); }}>
      <TextField label={b.fields.id} value={id} onChange={setId} required maxLength={64} />
      <SelectField label={b.cols.kind} value={kind} onChange={setKind} options={kinds} />
      {consolidation ? <p>{b.forConsolidation(consolidation.id)}</p> : (
        <>
          <EntityField value={entity} onChange={setEntity} />
          <SelectField label={b.cols.consolidation} value={consol} onChange={setConsol} empty="" options={(open.data ?? []).map((s) => ({ value: s.consolidation_id ?? '', label: s.consolidation_id ?? '' }))} />
        </>
      )}
      <PartyField label={b.fields.carrier} role={kind === 'SEA_LCL_CO_LOAD' ? 'CO_LOADER' : 'CARRIER'} value={carrier} onChange={setCarrier} />
      <RequestFields kind={kind} value={request} onChange={setRequest} />
    </CommandDialog>
  );
}

// --- the page of one booking ---

type BookingDialog =
  | null
  | 'request'
  | 'sent'
  | 'acknowledgement'
  | 'confirmation'
  | 'rejection'
  | 'decline'
  | 'changeRequest'
  | 'changeConfirmed'
  | 'changeRefused'
  | 'carrierChange'
  | 'cancellationRequest'
  | 'cancellationConfirmed'
  | 'cancellationRefused'
  | 'withdraw'
  | 'reassign'
  | 'release';

export function BookingPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const booking = useQuery({ queryKey: ['booking', id], queryFn: ({ signal }) => getJSON<CarrierBooking>(`/v1/bookings/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<BookingDialog>(null);
  const [operation, setOperation] = useState<ExecutionOperation | null>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['booking', id] });
    void qc.invalidateQueries({ queryKey: ['carrier-bookings'] });
  };
  if (booking.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (booking.isError) return <div className="p-4"><ProblemView error={booking.error} onRetry={() => void booking.refetch()} /></div>;
  const x = booking.data.data;
  const st = x.status ?? '';
  const action = (label: string, perm: string, d: BookingDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  const awaiting = st === 'REQUESTED' || st === 'ACKNOWLEDGED';
  const r = x.request_in_force ?? x.request;
  // a one-step operation's record shows on whichever tab the person is on
  const op = operation && <OperationResult operation={operation} onClose={() => setOperation(null)} />;
  const overview = () => (
    <>
      {op}
      <Section title={b.tabs.overview}>
        <Facts rows={[
          [b.cols.status, <Coded key="s" code={st} name={enums.name('book.status', st)} />],
          [b.cols.kind, enums.name('book.kind', x.kind)],
          [b.cols.carrier, x.carrier_party_id],
          [b.cols.consolidation, <Link key="c" to="/consolidations/$id" params={{ id: x.consumer_id ?? '' }} className="text-idpxyz-accent underline">{x.consumer_id}</Link>],
          [b.cols.mawb, x.mawb_number || <Unset />],
          [b.facts.level, x.confirmation_level ? enums.name('book.confirmation_level', x.confirmation_level) : <Unset />],
          [b.facts.awaiting, x.awaiting_carrier_since && !x.awaiting_carrier_since.startsWith('0001') ? <DateTime key="a" at={x.awaiting_carrier_since} /> : <Unset />],
          [b.facts.rebooks, x.rebooks || <Unset />],
          [b.facts.changed, <DateTime key="l" at={x.last_changed_at} />],
        ]} />
      </Section>
      <Section title={b.request}>
        <Facts rows={[
          [b.facts.legs, (r?.legs ?? []).map((l) => `${l.loading?.iata || l.loading?.code?.code} → ${l.discharge?.iata || l.discharge?.code?.code} ${l.flight || [l.vessel, l.voyage].filter(Boolean).join(' ')} ${l.departure_date ?? ''}`).join(zhCN.sep) || <Unset />],
          [b.facts.capacity, `${r?.capacity?.pieces ?? 0} ${zhCN.lists.qty.pieces} · ${qtyText(r?.capacity?.gross_weight as { unit?: string; amount?: number })} ${zhCN.lists.qty.kg}`],
          [b.facts.equipment, (r?.capacity?.equipment ?? []).map((e) => `${e.size_type} ×${e.count}`).join(zhCN.sep) || <Unset />],
          [b.facts.requestVersion, b.versionN(r?.version ?? 0)],
        ]} />
      </Section>
      <Section title={b.references}>
        <DataTable caption={b.references} rows={x.references ?? []} rowKey={(ref) => `${ref.type}-${ref.value}`}
          columns={[
            { id: 'type', header: b.refCols.type, accessorFn: (ref) => enums.name('book.reference_type', ref.type) },
            { id: 'value', header: b.refCols.value, accessorFn: (ref) => ref.value ?? '' },
            { id: 'stated', header: b.refCols.stated, accessorFn: (ref) => ref.stated_at ?? '', cell: (c) => <DateTime at={c.row.original.stated_at} /> },
          ]} />
      </Section>
    </>
  );
  const capacity = () => (
    <>
      {op}
      <Section title={b.capacityInForce(x.capacity?.version ?? 0)}>
        <CapacityLines lines={x.capacity?.lines ?? []} />
      </Section>
      <Section title={b.capacityHistory}>
        <DataTable caption={b.capacityHistory} rows={[...(x.capacity_history ?? [])].reverse()} rowKey={(v) => String(v.version)}
          columns={[
            { id: 'version', header: b.histCols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
            { id: 'lines', header: b.histCols.lines, accessorFn: (v) => (v.lines ?? []).length, sortFn: 'basic' },
            { id: 'confirmed', header: b.histCols.confirmed, accessorFn: (v) => v.confirmed_at ?? '', cell: (c) => <DateTime at={c.row.original.confirmed_at} /> },
            { id: 'reason', header: b.histCols.reason, accessorFn: (v) => enums.name('book.capacity_reason', v.reason) },
          ]} />
      </Section>
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/bookings', label: b.title }} title={x.booking_id ?? id} subtitle={`${enums.name('book.kind', x.kind)} · ${x.carrier_party_id ?? ''}`}
        status={<Tag tone={bookingTone(st)}>{enums.name('book.status', st)}</Tag>}
        actions={[
          action(b.actions.request, 'book:AmendBookingRequest', 'request', st === 'DRAFT'),
          action(b.actions.sent, 'book:RecordBookingRequestSent', 'sent', st === 'DRAFT'),
          action(b.actions.withdraw, 'book:WithdrawDraftBooking', 'withdraw', st === 'DRAFT'),
          action(b.actions.acknowledgement, 'book:RecordCarrierAcknowledgement', 'acknowledgement', st === 'REQUESTED'),
          action(b.actions.confirmation, 'book:RecordCarrierConfirmation', 'confirmation', awaiting),
          action(b.actions.rejection, 'book:RecordCarrierRejection', 'rejection', awaiting),
          action(b.actions.decline, 'book:RecordCarrierDecline', 'decline', st === 'CONFIRMED' || st === 'CHANGE_REQUESTED'),
          action(b.actions.changeRequest, 'book:RequestBookingChange', 'changeRequest', st === 'CONFIRMED'),
          action(b.actions.changeConfirmed, 'book:RecordChangeConfirmed', 'changeConfirmed', st === 'CHANGE_REQUESTED'),
          action(b.actions.changeRefused, 'book:RecordChangeRefused', 'changeRefused', st === 'CHANGE_REQUESTED'),
          action(b.actions.carrierChange, 'book:RecordCarrierChange', 'carrierChange', st === 'CONFIRMED' || st === 'CHANGE_REQUESTED'),
          action(b.actions.cancellationRequest, 'book:RequestBookingCancellation', 'cancellationRequest', st === 'CONFIRMED' || st === 'REQUESTED' || st === 'ACKNOWLEDGED' || st === 'CHANGE_REQUESTED'),
          action(b.actions.cancellationConfirmed, 'book:RecordCancellationConfirmed', 'cancellationConfirmed', st === 'CANCELLATION_REQUESTED'),
          action(b.actions.cancellationRefused, 'book:RecordCancellationRefused', 'cancellationRefused', st === 'CANCELLATION_REQUESTED'),
          action(b.actions.reassign, 'book:ReassignBookingCapacity', 'reassign', st === 'CONFIRMED' || st === 'CHANGE_REQUESTED'),
          // the release's first step is AIR's (the booking taken off the movement), then BOOK withdraws the shared MAWB
          action(b.actions.release, 'air:UnlinkCarrierBooking', 'release', (st === 'CONFIRMED' || st === 'CHANGE_REQUESTED') && isAir(x.kind) && (x.mawb_shared_with ?? []).length > 0),
        ]}
        tabs={[{ id: 'overview', label: b.tabs.overview, content: overview }, { id: 'capacity', label: b.tabs.capacity, content: capacity }]} initialTab={search.tab} />
      <BookingCommands key={dialog ?? 'none'} booking={x} revision={booking.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh}
        onOperation={(op) => { setOperation(op); refresh(); }} />
    </>
  );
}

function CapacityLines({ lines }: { lines: CapacityLineView[] }) {
  const enums = useEnums();
  if (lines.length === 0) return <p className="text-idpxyz-textMuted">{b.noCapacity}</p>;
  return (
    <div className="flex flex-col gap-3">
      {lines.map((l) => (
        <div key={l.line} className="border border-idpxyz-border rounded p-3 flex flex-col gap-1">
          <strong>{b.lineTitle(l.line ?? 0, l.capacity?.pieces ?? 0, qtyText(l.capacity?.gross_weight as { unit?: string; amount?: number }), l.carrier_reference ?? '')}</strong>
          {(l.capacity?.equipment ?? []).length > 0 && <span>{(l.capacity?.equipment ?? []).map((e) => `${e.size_type} ×${e.count}`).join(zhCN.sep)}</span>}
          {(l.capacity?.ulds ?? []).length > 0 && <span>{uldsText(l.capacity?.ulds, (d) => enums.name('phy.deck', d))}</span>}
          <ul className="flex flex-col gap-1">
            {(l.legs ?? []).map((g, i) => (
              <li key={i}>
                {`${g.loading?.iata || g.loading?.code?.code} → ${g.discharge?.iata || g.discharge?.code?.code} ${g.flight || [g.vessel, g.voyage, g.vessel_imo && `(IMO ${g.vessel_imo})`].filter(Boolean).join(' ')} `}
                <DateTime at={g.etd} kind="planned" />
                {(g.cut_offs ?? []).map((k, n) => (
                  <span key={n} className="text-idpxyz-textMuted">{' · '}{enums.name('book.cut_off_kind', k.kind)} <DateTime at={k.at} />{k.time_zone && k.time_zone !== 'Asia/Shanghai' ? ` (${k.time_zone})` : ''}</span>
                ))}
              </li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  );
}

// --- a carrier's answer and the capacity it confirms ---

interface RefForm {
  type: string;
  value: string;
}
export interface ConfirmedLegForm {
  loading: string;
  discharge: string;
  flight: string;
  vessel: string;
  imo?: string; // a vessel's number: a line's event may name the vessel by it alone (V2.200)
  voyage: string;
  etd: string;
  eta: string;
  cutOffs: { kind: string; at: string; zone: string }[];
}
export interface LineForm {
  pieces: string;
  weight: string;
  volume: string;
  equipment: string;
  ulds?: UldForm[]; // an air line's ULDs, every field kept
  reference: string;
  legs: ConfirmedLegForm[];
}

/** The lines first offered: the request in force, its legs departing on their dates. */
function linesFrom(x: CarrierBooking): LineForm[] {
  const r = x.request_in_force ?? x.request;
  const from = (x.capacity?.lines ?? []).length > 0;
  if (from) {
    return (x.capacity?.lines ?? []).map((l) => ({
      pieces: String(l.capacity?.pieces ?? ''), weight: qtyText(l.capacity?.gross_weight as { unit?: string; amount?: number }), volume: qtyText(l.capacity?.volume as { unit?: string; amount?: number }),
      equipment: (l.capacity?.equipment ?? []).map((e) => `${e.size_type} x${e.count}`).join(', '), ulds: uldFormsOf(l.capacity?.ulds), reference: l.carrier_reference ?? '',
      legs: (l.legs ?? []).map((g) => ({ loading: g.loading?.iata || g.loading?.code?.code || '', discharge: g.discharge?.iata || g.discharge?.code?.code || '', flight: g.flight ?? '', vessel: g.vessel ?? '', imo: g.vessel_imo ?? '', voyage: g.voyage ?? '',
        etd: localValue(g.etd), eta: localValue(g.eta), cutOffs: (g.cut_offs ?? []).map((k) => ({ kind: k.kind ?? '', at: localValue(k.at), zone: k.time_zone ?? '' })) })),
    }));
  }
  return [{
    pieces: String(r?.capacity?.pieces ?? ''), weight: qtyText(r?.capacity?.gross_weight as { unit?: string; amount?: number }), volume: qtyText(r?.capacity?.volume as { unit?: string; amount?: number }),
    equipment: (r?.capacity?.equipment ?? []).map((e) => `${e.size_type} x${e.count}`).join(', '), reference: '',
    legs: (r?.legs ?? []).map((g) => ({ loading: g.loading?.iata || g.loading?.code?.code || '', discharge: g.discharge?.iata || g.discharge?.code?.code || '', flight: g.flight ?? '', vessel: g.vessel ?? '', voyage: g.voyage ?? '',
      etd: g.departure_date ? `${g.departure_date}T08:00` : '', eta: '', cutOffs: [] })),
  }];
}

export function linesBody(lines: LineForm[], kind: string, units: Units = newUnits): Record<string, unknown>[] | string {
  const out = [];
  for (const l of lines) {
    const base = capacityOf(l, kind, units, isAir(kind) && (l.ulds ?? []).length > 0);
    if (typeof base === 'string') return base;
    const ulds = isAir(kind) ? uldsBody(l.ulds ?? []) : [];
    if (typeof ulds === 'string') return ulds;
    const capacity = ulds.length ? { ...base, ulds } : base;
    const legs = [];
    for (const g of l.legs) {
      const etd = localInstant(g.etd);
      const eta = localInstant(g.eta);
      if (!etd || eta === null) return b.etdWrong;
      const imo = isAir(kind) ? '' : (g.imo ?? '').trim();
      if (imo && !/^\d{7}$/.test(imo)) return b.imoWrong;
      const cutOffs = [];
      for (const k of g.cutOffs) {
        const at = localInstant(k.at);
        if (!k.kind || !at || !/^[A-Za-z_]+\/[A-Za-z_\-/]+$/.test(k.zone.trim())) return b.cutOffWrong;
        cutOffs.push({ kind: k.kind, at, time_zone: k.zone.trim() }); // the place's zone, as the person states it (M6)
      }
      legs.push({
        loading: locationOf(kind, g.loading), discharge: locationOf(kind, g.discharge), etd, ...(eta ? { eta } : {}),
        ...(isAir(kind) ? { flight: g.flight.trim().toUpperCase() } : { vessel: g.vessel.trim(), voyage: g.voyage.trim(), ...(imo ? { vessel_imo: imo } : {}) }),
        ...(cutOffs.length ? { cut_offs: cutOffs } : {}),
      });
    }
    if (legs.length === 0) return b.legsWrong;
    out.push({ capacity, legs, ...(l.reference.trim() ? { carrier_reference: l.reference.trim() } : {}) });
  }
  return out.length ? out : b.legsWrong;
}

/** A place's IANA zone when the UI can tell it (a Chinese port or airport); else '' for the person to state (M6). */
const chineseAirports = new Set(['PVG', 'SHA', 'PEK', 'PKX', 'CAN', 'SZX', 'CTU', 'TFU', 'XMN', 'NGB', 'HGH', 'TAO', 'NKG', 'WUH', 'CSX', 'KMG', 'XIY', 'CKG', 'TSN', 'DLC', 'CGO', 'FOC', 'SHE', 'HRB']);
export function zoneOf(code: string): string {
  const v = code.trim().toUpperCase();
  return (v.length === 5 && v.startsWith('CN')) || chineseAirports.has(v) ? 'Asia/Shanghai' : ''; // CNX is Chiang Mai
}

function LinesFields({ kind, value, onChange }: { kind: string; value: LineForm[]; onChange: (v: LineForm[]) => void }) {
  const enums = useEnums();
  const air = isAir(kind);
  const setLine = (i: number, patch: Partial<LineForm>) => onChange(value.map((l, j) => (j === i ? { ...l, ...patch } : l)));
  const setLeg = (i: number, g: number, patch: Partial<ConfirmedLegForm>) => setLine(i, { legs: value[i]!.legs.map((x, k) => (k === g ? { ...x, ...patch } : x)) });
  const kinds = enums.options('book.cut_off_kind').filter((o) => (air ? !['CY_FULL_CONTAINER', 'SHIPPING_INSTRUCTIONS_DOCUMENTS', 'VGM', 'CUSTOMS_RELEASE', 'HAZARDOUS', 'RECEIVING_COMMENCES'].includes(o.value) : !['CARGO_ACCEPTANCE', 'SECURITY_SCREENING'].includes(o.value)));
  return (
    <>
      {value.map((l, i) => (
        <fieldset key={i} className="border border-idpxyz-border rounded p-2 flex flex-col gap-2">
          <legend className="px-1 text-[13px] text-idpxyz-textMuted">{b.capacityLineN(i + 1)}</legend>
          {takes(kind).pieces && <TextField label={b.fields.pieces} value={l.pieces} onChange={(v) => setLine(i, { pieces: v })} required maxLength={9} />}
          {takes(kind).weight && <TextField label={zhCN.orders.fields.weight} value={l.weight} onChange={(v) => setLine(i, { weight: v })} required maxLength={16} />}
          {takes(kind).volume && <TextField label={zhCN.orders.fields.volume} value={l.volume} onChange={(v) => setLine(i, { volume: v })} required={kind === 'SEA_LCL_CO_LOAD'} maxLength={16} />}
          {takes(kind).equipment && <TextField label={b.fields.equipment} hint={b.fields.equipmentHint} value={l.equipment} onChange={(v) => setLine(i, { equipment: v })} required maxLength={200} />}
          {isAir(kind) && <UldRows value={l.ulds ?? []} onChange={(v) => setLine(i, { ulds: v })} />}
          <TextField label={b.fields.carrierReference} value={l.reference} onChange={(v) => setLine(i, { reference: v })} maxLength={35} />
          {l.legs.map((g, k) => (
            <fieldset key={k} className="border border-idpxyz-border rounded p-2 flex flex-col gap-2">
              <legend className="px-1 text-[13px] text-idpxyz-textMuted">{b.legN(k + 1)}</legend>
              <TextField label={air ? b.fields.loadingAirport : b.fields.loading} value={g.loading} onChange={(v) => setLeg(i, k, { loading: v })} required maxLength={5} />
              <TextField label={air ? b.fields.dischargeAirport : b.fields.discharge} value={g.discharge} onChange={(v) => setLeg(i, k, { discharge: v })} required maxLength={5} />
              {air ? <TextField label={b.fields.flight} value={g.flight} onChange={(v) => setLeg(i, k, { flight: v })} required maxLength={8} /> : (
                <>
                  <TextField label={b.fields.vessel} value={g.vessel} onChange={(v) => setLeg(i, k, { vessel: v })} maxLength={64} />
                  <TextField label={b.fields.imo} hint={b.fields.imoHint} value={g.imo ?? ''} onChange={(v) => setLeg(i, k, { imo: v })} maxLength={7} />
                  <TextField label={b.fields.voyage} value={g.voyage} onChange={(v) => setLeg(i, k, { voyage: v })} maxLength={16} />
                </>
              )}
              <DateTimeField label={b.fields.etd} value={g.etd} onChange={(v) => setLeg(i, k, { etd: v })} />
              <DateTimeField label={b.fields.eta} value={g.eta} onChange={(v) => setLeg(i, k, { eta: v })} />
              {g.cutOffs.map((co, n) => (
                <div key={n} className="flex flex-col gap-2 border-l-2 border-idpxyz-border pl-2">
                  <SelectField label={b.fields.cutOffKind} value={co.kind} empty="" onChange={(v) => setLeg(i, k, { cutOffs: g.cutOffs.map((x, m) => (m === n ? { ...x, kind: v } : x)) })} options={kinds} />
                  <DateTimeField label={b.fields.cutOffAt} value={co.at} onChange={(v) => setLeg(i, k, { cutOffs: g.cutOffs.map((x, m) => (m === n ? { ...x, at: v } : x)) })} />
                  <TextField label={b.fields.cutOffZone} hint={b.fields.cutOffZoneHint} value={co.zone} onChange={(v) => setLeg(i, k, { cutOffs: g.cutOffs.map((x, m) => (m === n ? { ...x, zone: v } : x)) })} required maxLength={40} />
                </div>
              ))}
              <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => setLeg(i, k, { cutOffs: [...g.cutOffs, { kind: '', at: '', zone: zoneOf(g.loading) }] })}>{b.actions.addCutOff}</Button>
            </fieldset>
          ))}
          {value.length > 1 && <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => onChange(value.filter((_, j) => j !== i))}>{b.actions.removeLine}</Button>}
        </fieldset>
      ))}
    </>
  );
}

function AnswerFields({ channel, setChannel, onEvidence, refs, setRefs, reason, setReason, carrierTime, setCarrierTime, withRefs, withReason, reasonRequired }: {
  channel: string; setChannel: (v: string) => void; onEvidence: (e: Evidence | null) => void; refs: RefForm[]; setRefs: (r: RefForm[]) => void;
  reason: string; setReason: (v: string) => void; carrierTime: string; setCarrierTime: (v: string) => void; withRefs: boolean; withReason: boolean; reasonRequired?: boolean;
}) {
  const enums = useEnums();
  return (
    <>
      <SelectField label={b.fields.channel} value={channel} onChange={setChannel} options={enums.options('book.channel')} />
      <EvidenceFileField module="BOOK" onChange={onEvidence} />
      <DateTimeField label={b.fields.carrierTime} value={carrierTime} onChange={setCarrierTime} />
      {withRefs && refs.map((ref, i) => (
        <div key={i} className="flex flex-col gap-2 border-l-2 border-idpxyz-border pl-2">
          <SelectField label={b.refCols.type} value={ref.type} onChange={(v) => setRefs(refs.map((x, j) => (j === i ? { ...x, type: v } : x)))} options={enums.options('book.reference_type')} />
          <TextField label={b.refCols.value} hint={ref.type === 'MAWB_NUMBER' ? b.fields.mawbHint : undefined} value={ref.value} onChange={(v) => setRefs(refs.map((x, j) => (j === i ? { ...x, value: v } : x)))} maxLength={35} />
        </div>
      ))}
      {withRefs && <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => setRefs([...refs, { type: 'BOOKING_NUMBER', value: '' }])}>{b.actions.addReference}</Button>}
      {withReason && <TextField label={b.fields.carrierReason} value={reason} onChange={setReason} required={reasonRequired} maxLength={500} />}
    </>
  );
}

function BookingCommands({ booking, revision, dialog, close, done, onOperation }: {
  booking: CarrierBooking; revision: string | null; dialog: BookingDialog; close: () => void; done: () => void; onOperation: (op: ExecutionOperation) => void;
}) {
  const enums = useEnums();
  const kind = booking.kind ?? '';
  const units = unitsOf(booking);
  const base = `/v1/bookings/${enc(booking.booking_id ?? '')}`;
  const r = booking.request_in_force ?? booking.request;
  const [request, setRequest] = useState<RequestForm>(() => ({
    legs: (r?.legs ?? []).map((l) => ({ loading: l.loading?.iata || l.loading?.code?.code || '', discharge: l.discharge?.iata || l.discharge?.code?.code || '', flight: l.flight ?? '', vessel: l.vessel ?? '', voyage: l.voyage ?? '', date: l.departure_date ?? '' })),
    pieces: String(r?.capacity?.pieces ?? ''), weight: qtyText(r?.capacity?.gross_weight as { unit?: string; amount?: number }), volume: qtyText(r?.capacity?.volume as { unit?: string; amount?: number }),
    equipment: (r?.capacity?.equipment ?? []).map((e) => `${e.size_type} x${e.count}`).join(', '), ulds: uldFormsOf(r?.capacity?.ulds), handling: (r?.handling_codes ?? []).join(' '), reference: r?.forwarder_reference ?? '',
  }));
  const [lines, setLines] = useState<LineForm[]>(() => linesFrom(booking));
  const [channel, setChannel] = useState('EMAIL');
  const [evidence, setEvidence] = useState<Evidence | null>(null);
  const [carrierTime, setCarrierTime] = useState('');
  const [refs, setRefs] = useState<RefForm[]>(() => (isAir(kind) && !booking.mawb_number ? [{ type: 'MAWB_NUMBER', value: '' }] : []));
  const [carrierReason, setCarrierReason] = useState('');
  const [capacityReason, setCapacityReason] = useState('SCHEDULE_CHANGE');
  const [reason, setReason] = useState('');
  const [target, setTarget] = useState('');
  const others = useQuery({
    queryKey: ['consolidations', 'reassign', booking.booking_id],
    queryFn: async ({ signal }) => ((await getJSON<{ items?: ConsolidationSummary[] }>(`/v1/consolidations?mode=${isAir(kind) ? 'AIR' : 'SEA'}&operating_legal_entity_id=${enc(booking.legal_entity_id ?? '')}&limit=200`, signal)).data.items ?? []).filter((s) => s.consolidation_id !== booking.consumer_id),
    enabled: dialog === 'reassign',
  });
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  // an answer: its evidence and time, its references (the MAWB number required where the carrier's confirmation of an
  // air booking states it, L1), the carrier's reason (required on a refusal or a decline, L3)
  const answer = (withRefs: boolean, withReason: boolean, needMawb = false, reasonRequired = false): Record<string, unknown> | string => {
    if (!evidence) return zhCN.command.required(zhCN.evidenceFile.label);
    const at = localInstant(carrierTime);
    if (at === null) return b.timeWrong;
    if (reasonRequired && !carrierReason.trim()) return zhCN.command.required(b.fields.carrierReason);
    const references = withRefs ? refs.filter((x) => x.value.trim()).map((x) => ({ type: x.type, value: x.value.trim() })) : [];
    if (needMawb && isAir(kind) && !booking.mawb_number && !references.some((x) => x.type === 'MAWB_NUMBER')) return zhCN.command.required(b.fields.mawb);
    return { channel, evidence, ...(at ? { carrier_time: at } : {}), ...(references.length ? { references } : {}), ...(withReason && carrierReason.trim() ? { reason_text: carrierReason.trim() } : {}) };
  };
  const answerFields = (withRefs: boolean, withReason: boolean, reasonRequired = false) => (
    <AnswerFields channel={channel} setChannel={setChannel} onEvidence={setEvidence} refs={refs} setRefs={setRefs} reason={carrierReason} setReason={setCarrierReason}
      carrierTime={carrierTime} setCarrierTime={setCarrierTime} withRefs={withRefs} withReason={withReason} reasonRequired={reasonRequired} />
  );
  const title = b.actions[dialog];
  switch (dialog) {
    case 'request':
      return (
        <CommandDialog {...common} title={title} path={`${base}/request`} body={() => { const q = requestBody(request, kind, units); return typeof q === 'string' ? q : (reasonProblem(reason) ?? { request: q, reason: reason.trim() }); }}>
          <RequestFields kind={kind} value={request} onChange={setRequest} />
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      );
    case 'sent':
      return (
        <CommandDialog {...common} title={title} description={b.notes.sent} path={`${base}/sent`} body={() => (evidence ? { channel, evidence } : zhCN.command.required(zhCN.evidenceFile.label))}>
          <SelectField label={b.fields.channel} value={channel} onChange={setChannel} options={enums.options('book.channel')} />
          <EvidenceFileField module="BOOK" onChange={setEvidence} />
        </CommandDialog>
      );
    case 'acknowledgement':
    case 'rejection':
    case 'decline':
    case 'changeRefused':
    case 'cancellationConfirmed':
    case 'cancellationRefused': {
      const path = { acknowledgement: 'acknowledgement', rejection: 'rejection', decline: 'decline', changeRefused: 'change-refused', cancellationConfirmed: 'cancellation-confirmed', cancellationRefused: 'cancellation-refused' }[dialog];
      const withReason = dialog !== 'acknowledgement' && dialog !== 'cancellationConfirmed';
      const reasonRequired = dialog === 'rejection' || dialog === 'decline' || dialog === 'cancellationRefused';
      return (
        <CommandDialog {...common} title={title} description={b.notes[dialog]} path={`${base}/${path}`} body={() => { const a = answer(dialog === 'acknowledgement', withReason, false, reasonRequired); return typeof a === 'string' ? a : { answer: a }; }}>
          {answerFields(dialog === 'acknowledgement', withReason, reasonRequired)}
        </CommandDialog>
      );
    }
    case 'confirmation':
    case 'changeConfirmed': {
      const path = dialog === 'confirmation' ? 'confirmation' : 'change-confirmed';
      return (
        <CommandDialog {...common} title={title} description={b.notes[dialog]} path={`${base}/${path}`}
          body={() => { const a = answer(true, false, dialog === 'confirmation'); if (typeof a === 'string') return a; const l = linesBody(lines, kind, units); return typeof l === 'string' ? l : { answer: a, lines: l }; }}>
          {answerFields(true, false)}
          <LinesFields kind={kind} value={lines} onChange={setLines} />
        </CommandDialog>
      );
    }
    case 'carrierChange':
      // the carrier's change followed in one step: BOOK records it, AIR or SEA and FUL follow it for every house
      return (
        <CommandDialog {...common} revision={undefined} subject={booking.booking_id} title={title} description={b.notes.carrierChange} path="/v1/operations/follow-booking-change"
          body={() => { const a = answer(true, true); if (typeof a === 'string') return a; const l = linesBody(lines, kind, units); if (typeof l === 'string') return l; return { booking_id: booking.booking_id, answer: a, lines: l, reason: capacityReason }; }}
          onDone={(ans: Answer<unknown>) => { onOperation(ans.data as ExecutionOperation); close(); }}>
          {/* BOOK takes a carrier's change for one of four reasons (V2.182's review, M1); the carrier's words go in the answer */}
          <SelectField label={b.fields.capacityReason} value={capacityReason} onChange={setCapacityReason}
            options={enums.options('book.capacity_reason').filter((o) => ['SCHEDULE_CHANGE', 'ROLLOVER', 'CARRIER_REDUCED', 'SPLIT'].includes(o.value))} />
          {answerFields(true, true)}
          <LinesFields kind={kind} value={lines} onChange={setLines} />
        </CommandDialog>
      );
    case 'changeRequest':
      return (
        <CommandDialog {...common} title={title} description={b.notes.changeRequest} path={`${base}/change-request`}
          body={() => { if (!evidence) return zhCN.command.required(zhCN.evidenceFile.label); const q = requestBody(request, kind, units); return typeof q === 'string' ? q : (reasonProblem(reason) ?? { channel, evidence, request: q, reason: reason.trim() }); }}>
          <SelectField label={b.fields.channel} value={channel} onChange={setChannel} options={enums.options('book.channel')} />
          <EvidenceFileField module="BOOK" onChange={setEvidence} />
          <RequestFields kind={kind} value={request} onChange={setRequest} />
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      );
    case 'cancellationRequest':
      return (
        <CommandDialog {...common} title={title} description={b.notes.cancellationRequest} path={`${base}/cancellation-request`}
          body={() => (!evidence ? zhCN.command.required(zhCN.evidenceFile.label) : (reasonProblem(reason) ?? { channel, evidence, reason: reason.trim() }))}>
          <SelectField label={b.fields.channel} value={channel} onChange={setChannel} options={enums.options('book.channel')} />
          <EvidenceFileField module="BOOK" onChange={setEvidence} />
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      );
    case 'withdraw':
      return (
        <CommandDialog {...common} title={title} path={`${base}/withdraw`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      );
    case 'reassign':
      return (
        <CommandDialog {...common} title={title} description={b.notes.reassign} path={`${base}/reassign`} body={() => (!target ? zhCN.command.required(b.cols.consolidation) : (reasonProblem(reason) ?? { consolidation_id: target, reason: reason.trim() }))}>
          <SelectField label={b.cols.consolidation} value={target} onChange={setTarget} empty="" options={(others.data ?? []).map((s) => ({ value: s.consolidation_id ?? '', label: s.consolidation_id ?? '' }))} />
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      );
    case 'release':
      return (
        <CommandDialog {...common} revision={undefined} subject={booking.booking_id} title={title} description={b.notes.release} path="/v1/operations/release-booking-from-master"
          body={() => reasonProblem(reason) ?? { booking_id: booking.booking_id, reason: reason.trim() }}
          onDone={(ans: Answer<unknown>) => { onOperation(ans.data as ExecutionOperation); close(); }}>
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      );
  }
  return null;
}

// --- the cut-offs due ---

export function CutOffsPage() {
  const enums = useEnums();
  const [days, setDays] = useState('7');
  const from = new Date(Date.parse(`${today()}T00:00:00+08:00`)).toISOString();
  const until = new Date(Date.parse(from) + Number(days) * 86_400_000).toISOString();
  const q = useQuery({
    queryKey: ['cut-offs', from, days],
    queryFn: async ({ signal }) => (await getJSON<{ items?: CutOffDue[] }>(`/v1/cut-offs?from=${enc(from)}&until=${enc(until)}&limit=200`, signal)).data.items ?? [],
  });
  return (
    <ListLayout title={b.cutOffs} state={q}
      filters={<FilterSelect label={b.withinDays} value={days} any={b.days(7)} onChange={(v) => setDays(v || '7')} options={[{ value: '1', label: b.days(1) }, { value: '3', label: b.days(3) }, { value: '14', label: b.days(14) }]} />}>
      <DataTable caption={b.cutOffs} rows={q.data ?? []} rowKey={(r) => `${r.booking_id}-${r.line}-${r.leg}-${r.cut_off?.kind}`} widthsKey="cut-offs"
        columns={[
          { id: 'at', header: b.coCols.at, accessorFn: (r) => r.cut_off?.at ?? '', cell: (c) => <DateTime at={c.row.original.cut_off?.at} /> },
          { id: 'kind', header: b.coCols.kind, accessorFn: (r) => enums.name('book.cut_off_kind', r.cut_off?.kind) },
          { id: 'booking', header: b.coCols.booking, accessorFn: (r) => r.booking_id ?? '', cell: (c) => <Link to="/bookings/$id" params={{ id: c.row.original.booking_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.booking_id}</Link> },
          { id: 'consolidation', header: b.coCols.consolidation, accessorFn: (r) => r.consumer_id ?? '' },
          { id: 'transport', header: b.coCols.transport, accessorFn: (r) => r.flight || r.voyage || '' },
        ]}
        csv={{ name: `${b.cutOffs}.csv`, header: Object.values(b.coCols), cells: (r) => [r.cut_off?.at, r.cut_off?.kind, r.booking_id, r.consumer_id, r.flight || r.voyage] }} />
    </ListLayout>
  );
}
