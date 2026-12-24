import { useState, type ReactNode } from 'react';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { Button, Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { zhCN } from '../../i18n/zh-CN';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { Facts } from '../../components/DetailPage';
import { ProblemView } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { QtyView, newId, qtyText, volumeOf, weightOf, type Qty } from '../../components/Lists';
import { EvidenceFields, evidenceBody, measureBody, newEvidence, type EvidenceForm } from '../warehouse/receiving';
import type { ExecutionOperation } from '../consolidations/operations';
import { conditionText } from './request';

// A house split in one step (验收标准_阶段11_界面.md 二十 7): 短装, before the tender while its consolidation is open, and
// 甩货改配, after the airline offloaded pieces (or, with ULDs planned, of what is not loaded). The person says what stays;
// what moves is the part less that, so the two always add up. The rest becomes a new shipment, attached to another open
// consolidation, or staying in this one on another booking under the same master; the received cartons that move are taken
// from a lot under new labels. And 单独关联舱位 (二十 8): a shipment's main carriage linked to a booking's line.

const p = zhCN.split;
const enc = encodeURIComponent;
type Shipment = components['schemas']['ful.ShipmentPlanSnapshotV2'];
export type Part = components['schemas']['ful.PlannedPart'];
type Lot = components['schemas']['phy.CargoLot'];
type Membership = components['schemas']['phy.ConsolMembership'];
type Consolidation = components['schemas']['phy.Consolidation'];
type ConsolidationSummary = components['schemas']['phy.ConsolidationSummary'];
type BookingSummary = components['schemas']['book.CarrierBookingSummary'];
type Booking = components['schemas']['book.CarrierBooking'];

export type SplitKind = 'SHORT_SHIP' | 'REPLAN_OFFLOADED';
const paths: Record<SplitKind, string> = { SHORT_SHIP: '/v1/operations/short-ship', REPLAN_OFFLOADED: '/v1/operations/replan-offloaded' };

/** The steps every split takes, each with its own permission; accepting the airline's offloads too after an offload. */
const permissions = ['ful:ChangeShipmentPart', 'ful:ConfirmShipmentPlan', 'com:ReserveObligationForFulfillment', 'ful:CreateShipmentFromObligation', 'ful:AmendShipmentPlan', 'phy:RefreshHouseIntent', 'ful:RecordConsolAttachment'];
export const maySplit = (allowed: (permission: string) => boolean, kind: SplitKind): boolean =>
  [...permissions, ...(kind === 'REPLAN_OFFLOADED' ? ['phy:ResolveLoadingDiscrepancy'] : [])].every(allowed);

/** Which split fits a house where it is: short-shipped while its consolidation is open, re-planned once an air one is closed. */
export function splitKindOf(m?: Membership | null): SplitKind | null {
  if (!m?.live) return null;
  if (m.consolidation?.state === 'OPEN') return 'SHORT_SHIP';
  return m.consolidation?.state === 'CLOSED' && m.consolidation.kind === 'AIR_CONSOL' ? 'REPLAN_OFFLOADED' : null;
}

export interface SplitForm {
  packs: string;
  weight: string;
  volume: string;
  shipment: string; // the new shipment's id
  target: string; // the consolidation the rest goes to; '' none yet
  booking: string; // "BK-1|2": a booking's line; '' none yet
  received: string; // how many of the pieces that move are received
  lot: string;
  newLot: string;
  label: string;
  conditions: Record<string, string>;
  packageType: string;
  weigh: { weight: string; volume: string; method: string; groups: string };
  reason: string;
}

const whole = (v: string): number | null => (/^\d{1,9}$/.test(v.trim()) ? Number(v) : null);

/** What moves: the part less what stays; a message when what stays is not some of it, and less than all. */
export function restOf(part: Part, f: Pick<SplitForm, 'packs' | 'weight' | 'volume'>): { keeps: { packs: number; gross_weight: Qty; volume?: Qty }; moves: { packs: number; gross_weight: Qty; volume?: Qty } } | string {
  const of = part.packs ?? 0;
  const packs = whole(f.packs);
  if (packs === null || packs < 1 || packs >= of) return p.keepsSome(of);
  const all = { weight: part.gross_weight as Qty | undefined, volume: part.volume as Qty | undefined };
  const w = weightOf(f.weight, all.weight?.unit || 'KGM');
  if (typeof w === 'string') return w;
  if ((w.amount ?? 0) < 1 || (w.amount ?? 0) >= (all.weight?.amount ?? 0)) return p.keepsWeight(qtyText(all.weight));
  const less = (a: Qty | undefined, b: Qty): Qty => ({ unit: b.unit, amount: (a?.amount ?? 0) - (b.amount ?? 0) });
  const out = { keeps: { packs, gross_weight: w }, moves: { packs: of - packs, gross_weight: less(all.weight, w) } };
  if (!all.volume?.amount) return f.volume.trim() ? p.noVolume : out;
  const v = volumeOf(f.volume, all.volume.unit || 'DMQ');
  if (typeof v === 'string') return v;
  if (!v || (v.amount ?? 0) < 1 || (v.amount ?? 0) >= all.volume.amount) return p.keepsVolume(qtyText(all.volume));
  return { keeps: { ...out.keeps, volume: v }, moves: { ...out.moves, volume: less(all.volume, v) } };
}

/** The part the person chose, as the shipment plans it now: by its obligation and version, never its place in a list that
 * is read again; none once it is gone or its figures changed, so that what was typed for it is not sent for another
 * (V2.189's review, M2). */
export function stillPlanned(chosen: Part | null, planned: readonly Part[]): Part | undefined {
  if (!chosen) return undefined;
  const figures = (x: Part) => JSON.stringify([x.packs, x.obligation_packs, ...[x.gross_weight as Qty | undefined, x.volume as Qty | undefined].map((q) => [q?.amount ?? 0, q?.amount ? q.unit : ''])]);
  return planned.find((x) => x.obligation_id === chosen.obligation_id && x.obligation_version === chosen.obligation_version && figures(x) === figures(chosen));
}
const partKey = (x: Part): string => `${x.obligation_id}|${x.obligation_version}`;

/** How many of the packs that move are received for certain: what the warehouse holds of the house beyond what the
 * house keeps, of whichever obligation (V2.189's review, L2). */
export function receivedAtLeast(lots: readonly Lot[], planned: readonly Part[], moving: number): number {
  const held = lots.reduce((n, l) => n + (l.held_packs ?? 0), 0);
  const keeps = planned.reduce((n, x) => n + (x.packs ?? 0), 0) - moving;
  return Math.min(moving, Math.max(0, held - keeps));
}

/** The packs a lot holds that are not loaded: they alone may move. */
export const freeIn = (l: Lot): number => (l.held_packs ?? 0) - (l.loaded_packs ?? 0);

/** Whether the received packs that move may stay in the old house's lots: an operation moves packs of one lot, and none
 * holds them all free. The platform then takes the split only with none of them named, and not at all in a consolidation
 * that plans ULDs (V2.189's recheck, N2). */
export function mayStayBehind(lots: readonly Lot[], atLeast: number, ulds: boolean): boolean {
  return !ulds && atLeast > 0 && !lots.some((l) => l.state !== 'CLOSED' && freeIn(l) >= atLeast);
}

/** The received cartons that move: from which lot, to which new one, in which condition, their labels and weighing. */
function movedBody(f: SplitForm, moving: number, atLeast: number, ulds: boolean, lots: readonly Lot[], label: EvidenceForm, weighed: EvidenceForm): Record<string, unknown> | string {
  const n = f.received.trim() === '' ? 0 : whole(f.received);
  if (n === null || n > moving) return p.receivedAtMost(moving);
  if (n < atLeast && !(n === 0 && mayStayBehind(lots, atLeast, ulds))) return p.receivedAtLeast(atLeast); // left out, the cartons stay in the old house's lot, and no later command moves them
  if (n === 0) return {};
  const lot = lots.find((l) => l.lot_id === f.lot);
  if (!lot) return zhCN.command.required(p.fields.lot);
  if (n > freeIn(lot)) return p.lotHolds(f.lot, freeIn(lot));
  const m = missing([[p.fields.newLot, f.newLot], [p.fields.label, f.label]]);
  if (m) return m;
  const evidence = evidenceBody(label);
  if (typeof evidence === 'string') return evidence;
  const held = lot.conditions ?? [];
  const conditions = [];
  if (held.some((c) => c.condition !== 'GOOD')) { // each combination that moves is stated once the lot holds packs not good
    for (const c of held) {
      const packs = held.length === 1 ? n : (f.conditions[c.condition ?? ''] ?? '').trim() === '' ? 0 : whole(f.conditions[c.condition ?? '']!);
      if (packs === null) return zhCN.orders.packsWhole;
      if (packs > 0) conditions.push({ condition: c.condition, packs });
    }
    if (conditions.reduce((sum, c) => sum + c.packs, 0) !== n) return p.conditionsAdd(n);
  }
  let weighing: Record<string, unknown> | undefined;
  if (n < (lot.held_packs ?? 0) || [f.weigh.weight, f.weigh.volume, f.weigh.groups].some((v) => v.trim())) {
    const body = measureBody(f.weigh, { weight: lot.expected_gross_weight?.unit || 'KGM', volume: lot.expected_volume?.unit || 'DMQ' }, weighed);
    if (typeof body === 'string') return body;
    weighing = body;
  }
  return { received_packs_moving: n, from_lot_id: f.lot, new_lot_id: f.newLot.trim(), label_reference: f.label.trim(), label_evidence: evidence,
    ...(conditions.length ? { received_conditions: conditions } : {}), ...(f.packageType.trim() ? { received_package_type: f.packageType.trim().toUpperCase() } : {}), ...(weighing ? { weighing } : {}) };
}

/** The split as the platform takes it; a message when something is missing or does not add up. planned: every part of the
 * house. from: its own consolidation, in which the rest stays only on another booking's line; ulds: it plans ULDs. */
export function splitBody(shipment: string, part: Part | undefined, f: SplitForm, lots: readonly Lot[], planned: readonly Part[], from: string, ulds: boolean, label: EvidenceForm, weighed: EvidenceForm): Record<string, unknown> | string {
  if (!part) return zhCN.command.required(zhCN.shipments.obligation);
  const rest = restOf(part, f);
  if (typeof rest === 'string') return rest;
  if (!f.shipment.trim()) return zhCN.command.required(p.fields.shipment);
  if (f.shipment.trim() === shipment) return p.anotherId;
  const [booking = '', line = ''] = f.booking.split('|');
  if (f.target === from && !booking) return p.staysOnAnotherBooking;
  const moved = movedBody(f, rest.moves.packs, receivedAtLeast(lots, planned, rest.moves.packs), ulds, lots, label, weighed);
  if (typeof moved === 'string') return moved;
  return reasonProblem(f.reason) ?? {
    shipment_id: shipment, obligation_id: part.obligation_id, obligation_version: part.obligation_version, ...rest.keeps, new_shipment_id: f.shipment.trim(),
    // the house plans part of a larger obligation: what moves is stated; the whole of it: all that is left moves
    ...(part.packs !== part.obligation_packs ? { rest_packs: rest.moves.packs, rest_gross_weight: rest.moves.gross_weight, ...(rest.moves.volume ? { rest_volume: rest.moves.volume } : {}) } : {}),
    ...(f.target ? { to_consolidation_id: f.target } : {}), ...(booking ? { to_booking_id: booking, to_capacity_line: Number(line) } : {}), ...moved, reason: f.reason.trim(),
  };
}

/** A consolidation's bookings a shipment may be linked to (confirmed, or a change of it asked), a line each. */
export function useBookingLines(consolidation: string, enabled = true) {
  const list = useQuery({ queryKey: ['carrier-bookings', { consolidation_id: consolidation }], enabled: enabled && consolidation !== '',
    queryFn: async ({ signal }) => (await getJSON<{ items?: BookingSummary[] }>(`/v1/carrier-bookings?consolidation_id=${enc(consolidation)}&limit=200`, signal)).data.items ?? [] });
  const usable = (list.data ?? []).filter((b) => b.status === 'CONFIRMED' || b.status === 'CHANGE_REQUESTED');
  const bookings = useQueries({ queries: usable.map((b) => ({ queryKey: ['booking', b.booking_id], enabled,
    queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Booking>(`/v1/bookings/${enc(b.booking_id ?? '')}`, signal) })) });
  return {
    read: !!list.data && bookings.every((b) => !!b.data),
    // what was not read, with nothing of an earlier read to go by
    error: (!list.data ? list.error : null) ?? bookings.find((b) => b.isError && !b.data)?.error ?? null,
    retry: () => { for (const q of [list, ...bookings]) if (q.isError) void q.refetch(); },
    options: bookings.flatMap((b) => (b.data?.data.capacity?.lines ?? []).map((l) => ({
      value: `${b.data!.data.booking_id}|${l.line}`, booking: b.data!.data.booking_id ?? '',
      label: p.bookingLine(b.data!.data.booking_id ?? '', l.line ?? 0, l.capacity?.pieces ?? 0, (l.legs ?? []).map((g) => `${g.flight || [g.vessel, g.voyage].filter(Boolean).join(' ')} ${g.loading?.code ?? ''}→${g.discharge?.code ?? ''}`).join(zhCN.sep)),
    }))),
  };
}

const membershipOf = (id: string) => ({ queryKey: ['shipment', id, 'membership'], retry: false,
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Membership>(`/v1/shipments/${enc(id)}/consol-membership`, signal) });

/** The split's dialog, once what it needs of the house is read. */
export function SplitDialog({ shipmentId, kind, onClose }: { shipmentId: string; kind: SplitKind; onClose: () => void }) {
  const shipment = useQuery({ queryKey: ['shipment', shipmentId], queryFn: ({ signal }) => getJSON<Shipment>(`/v1/shipments/${enc(shipmentId)}`, signal) });
  const membership = useQuery(membershipOf(shipmentId));
  const lots = useQuery({ queryKey: ['shipment', shipmentId, 'cargo-lots'], queryFn: ({ signal }) => getJSON<{ items?: Lot[] }>(`/v1/shipments/${enc(shipmentId)}/cargo-lots`, signal) });
  const from = membership.data?.data.live ? (membership.data.data.consolidation?.consolidation_id ?? '') : '';
  const consol = useQuery({ queryKey: ['consolidation', from], enabled: from !== '', queryFn: ({ signal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(from)}`, signal) });
  // a read again that fails keeps the form: only what was never read stops it (V2.189's review, L1)
  if (shipment.data && lots.data && consol.data) {
    return <SplitFields shipment={shipment.data.data} consol={consol.data.data} lots={lots.data.data.items ?? []} kind={kind} onClose={onClose}
      reload={() => { void shipment.refetch(); void membership.refetch(); void lots.refetch(); void consol.refetch(); }} />;
  }
  const failed = [shipment, membership, lots, consol].filter((q) => q.isError && !q.data);
  return (
    <Waiting title={`${p.titles[kind]} ${shipmentId}`} onClose={onClose}>
      {failed[0] ? <ProblemView error={failed[0].error} onRetry={() => { for (const q of failed) void q.refetch(); }} /> : membership.data && !from ? <p role="status">{zhCN.shipments.memberNone}</p> : <LoadingState title={zhCN.states.loading} />}
    </Waiting>
  );
}

/** The dialog while there is no form to fill yet: being read, not read, or nothing to split. */
function Waiting({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  return (
    <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
      <DialogContent size="lg" aria-describedby={undefined}>
        <DialogHeader><DialogTitle className="text-[16px]">{title}</DialogTitle></DialogHeader>
        <DialogBody className="px-5 py-4 text-[14px]">{children}</DialogBody>
        <DialogFooter className="flex justify-end px-5 py-3 border-t border-idpxyz-border">
          <Button variant="outline" className="text-[14px]" onClick={onClose}>{zhCN.command.close}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function SplitFields({ shipment, consol, lots, kind, onClose, reload }: { shipment: Shipment; consol: Consolidation; lots: Lot[]; kind: SplitKind; onClose: () => void; reload: () => void }) {
  const enums = useEnums();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const id = shipment.shipment_id ?? '';
  const from = consol.consolidation_id ?? '';
  const planned = shipment.parts ?? [];
  const loaded = lots.reduce((n, l) => n + (l.loaded_packs ?? 0), 0);
  const held = lots.reduce((n, l) => n + (l.held_packs ?? 0), 0);
  const [chosen, setChosen] = useState<Part | null>(planned.length === 1 ? planned[0]! : null);
  const open = lots.filter((l) => l.state !== 'CLOSED'); // a closed lot gives nothing, but what it holds counts
  const [f, setF] = useState<SplitForm>(() => ({ packs: kind === 'REPLAN_OFFLOADED' && loaded > 0 ? String(loaded) : '', weight: '', volume: '', shipment: newId('SH'), target: '', booking: '', received: '',
    lot: open.length === 1 ? (open[0]!.lot_id ?? '') : '', newLot: newId('L'), label: '', conditions: {}, packageType: '', weigh: { weight: '', volume: '', method: 'SCALE', groups: '' }, reason: '' }));
  const [label, setLabel] = useState(newEvidence());
  const [weighed, setWeighed] = useState<EvidenceForm>({ ...newEvidence(), source: 'SCALE_TICKET' });
  const set = (patch: Partial<SplitForm>) => setF((was) => ({ ...was, ...patch }));
  const v = consol.current;
  // the other open consolidations of the same mode, legal entity and route
  const others = useQuery({
    queryKey: ['consolidations', 'targets', from],
    queryFn: async ({ signal }) => {
      const qs = new URLSearchParams({ mode: consol.mode ?? '', operating_legal_entity_id: consol.operating_legal_entity_id ?? '', origin: v?.origin?.code ?? '', destination: v?.destination?.code ?? '', limit: '200' });
      return ((await getJSON<{ items?: ConsolidationSummary[] }>(`/v1/consolidations?${qs}`, signal)).data.items ?? []).filter((s) => s.consolidation_id !== from);
    },
  });
  const lines = useBookingLines(f.target);
  const ulds = (consol.load_units ?? []).some((u) => u.kind === 'ULD');
  const part = stillPlanned(chosen, planned);
  const rest = part ? restOf(part, f) : null;
  const moving = rest && typeof rest !== 'string' ? rest.moves : null;
  const lot = open.find((l) => l.lot_id === f.lot);
  const received = whole(f.received) ?? 0;
  const mixed = (lot?.conditions ?? []).length > 1 && (lot?.conditions ?? []).some((c) => c.condition !== 'GOOD');
  const types = Array.from(new Set((lot?.lines ?? []).map((l) => l.package_type ?? '')));
  const over = moving ? receivedAtLeast(lots, planned, moving.packs) : 0;
  const here = kind === 'REPLAN_OFFLOADED' && ulds ? [{ value: from, label: p.staysHere(from) }] : [];
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={`${p.titles[kind]} ${id}`} description={p.notes[kind]} path={paths[kind]} subject={id} onReload={reload}
      body={() => (chosen && !part ? p.planChanged : splitBody(id, part, f, lots, planned, from, ulds, label, weighed))}
      onDone={(a: Answer<unknown>) => {
        for (const key of ['operations', 'shipment', 'shipments', 'consolidation', 'consolidations', 'cargo-lots', 'pieces-awaiting-flight']) void qc.invalidateQueries({ queryKey: [key] });
        onClose();
        void navigate({ to: '/operations/$id', params: { id: (a.data as ExecutionOperation).operation_id ?? '' } });
      }}>
      {chosen && !part && <p role="alert" className="text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2">{p.planChanged}</p>}
      <SelectField label={zhCN.shipments.obligation} value={part ? partKey(part) : ''} onChange={(v) => setChosen(planned.find((x) => partKey(x) === v) ?? null)} empty="" options={planned.map((x) => ({ value: partKey(x), label: p.part(x.obligation_id ?? '', x.packs ?? 0, qtyText(x.gross_weight as Qty | undefined), qtyText(x.volume as Qty | undefined)) }))} />
      <TextField label={p.fields.packs} hint={loaded > 0 ? p.loadedNow(loaded) : undefined} value={f.packs} onChange={(x) => set({ packs: x })} required maxLength={9} />
      <TextField label={p.fields.weight} value={f.weight} onChange={(x) => set({ weight: x })} required maxLength={16} />
      {!!part?.volume?.amount && <TextField label={p.fields.volume} value={f.volume} onChange={(x) => set({ volume: x })} required maxLength={16} />}
      <div role="status" aria-label={p.moves} className="rounded border border-idpxyz-border px-3 py-2">
        {moving ? <Facts rows={[[p.moves, `${moving.packs} ${zhCN.lists.qty.pieces}`], [zhCN.shipments.facts.weight, <QtyView key="w" q={moving.gross_weight} />], ...(moving.volume ? [[zhCN.shipments.facts.volume, <QtyView key="v" q={moving.volume} />] as [string, React.ReactNode]] : [])]} /> : <span className="text-idpxyz-textMuted">{p.movesLater}</span>}
      </div>
      <TextField label={p.fields.shipment} hint={p.fields.shipmentHint} value={f.shipment} onChange={(x) => set({ shipment: x })} required maxLength={64} />
      <SelectField label={p.fields.target} value={f.target} onChange={(x) => set({ target: x, booking: '' })} empty={p.noTarget}
        hint={others.data?.length === 0 ? zhCN.consolidations.noTargets : undefined}
        options={[...here, ...(others.data ?? []).map((s) => ({ value: s.consolidation_id ?? '', label: zhCN.consolidations.target(s.consolidation_id ?? '', s.planned_departure ?? '') }))]} />
      {others.isError && !others.data && <ProblemView error={others.error} onRetry={() => void others.refetch()} />}
      {f.target !== '' && lines.error && <ProblemView error={lines.error} onRetry={lines.retry} />}
      {f.target !== '' && !lines.error && <SelectField label={p.fields.booking} value={f.booking} onChange={(x) => set({ booking: x })} empty={p.noBooking} options={lines.options}
        hint={lines.read && lines.options.length === 0 ? p.noLines(f.target) : undefined} />}
      {held > 0 && (
        <fieldset className="flex flex-col gap-3 rounded border border-idpxyz-border p-3">
          <legend className="px-1 text-[13px] text-idpxyz-textMuted">{p.receivedTitle}</legend>
          <p className="text-[13px] text-idpxyz-textMuted">{p.receivedNote(held)}</p>
          {over > received && <p role="status">{mayStayBehind(lots, over, ulds) ? p.receivedStay(over) : p.receivedOver(over)}</p>}
          <TextField label={p.fields.received} hint={p.fields.receivedHint} value={f.received} onChange={(x) => set({ received: x })} maxLength={9} />
          {received > 0 && (
            <>
              <SelectField label={p.fields.lot} value={f.lot} onChange={(x) => set({ lot: x, conditions: {}, packageType: '' })} empty="" options={open.map((l) => ({ value: l.lot_id ?? '', label: p.lotFree(l.lot_id ?? '', freeIn(l)) }))} />
              {mixed && (lot?.conditions ?? []).map((c) => (
                <TextField key={c.condition} label={p.ofCondition(conditionText(enums.name, c.condition), c.packs ?? 0)} value={f.conditions[c.condition ?? ''] ?? ''} onChange={(x) => set({ conditions: { ...f.conditions, [c.condition ?? '']: x } })} maxLength={9} />
              ))}
              {types.length > 1 && <SelectField label={zhCN.receiving.fields.packageType} value={f.packageType} onChange={(x) => set({ packageType: x })} empty={types[0]} options={types.slice(1).map((t) => ({ value: t, label: t }))} />}
              <TextField label={p.fields.newLot} value={f.newLot} onChange={(x) => set({ newLot: x })} required maxLength={128} />
              <TextField label={p.fields.label} hint={p.fields.labelHint} value={f.label} onChange={(x) => set({ label: x })} required maxLength={128} />
              <fieldset aria-label={p.labelEvidence} className="flex flex-col gap-3"><legend className="text-[13px] text-idpxyz-textMuted">{p.labelEvidence}</legend><EvidenceFields value={label} onChange={setLabel} /></fieldset>
              <fieldset aria-label={p.weighing} className="flex flex-col gap-3">
                <legend className="text-[13px] text-idpxyz-textMuted">{p.weighing}</legend>
                <p className="text-[13px] text-idpxyz-textMuted">{lot && received === (lot.held_packs ?? 0) ? p.weighOptional : p.weighNote}</p>
                <TextField label={p.fields.weighed} value={f.weigh.weight} onChange={(x) => set({ weigh: { ...f.weigh, weight: x } })} maxLength={16} />
                <TextField label={p.fields.weighedVolume} value={f.weigh.volume} onChange={(x) => set({ weigh: { ...f.weigh, volume: x } })} maxLength={16} />
                <SelectField label={zhCN.receiving.fields.method} value={f.weigh.method} onChange={(x) => set({ weigh: { ...f.weigh, method: x } })} options={enums.options('phy.measure.method').filter((o) => o.value !== 'DERIVED' && o.value !== 'CARRIED')} />
                <TextField label={zhCN.receiving.fields.groups} hint={zhCN.receiving.fields.groupsHint} value={f.weigh.groups} onChange={(x) => set({ weigh: { ...f.weigh, groups: x } })} maxLength={400} />
                <EvidenceFields value={weighed} onChange={setWeighed} />
              </fieldset>
            </>
          )}
        </fieldset>
      )}
      <ReasonField value={f.reason} onChange={(x) => set({ reason: x })} maxLength={500} />
    </CommandDialog>
  );
}

// --- a shipment's main carriage linked to a booking's line ---

export function LinkCapacityDialog({ shipmentId, consolidation, current, revision, onClose, done }: { shipmentId: string; consolidation: string; current?: { booking_id?: string; line?: number; departure?: string }; revision: string | null; onClose: () => void; done: () => void }) {
  const [chosen, setChosen] = useState('');
  const lines = useBookingLines(consolidation);
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={`${p.link.title} ${shipmentId}`} description={p.link.note} path={`/v1/shipments/${enc(shipmentId)}/capacity-links`} revision={revision}
      onDone={done} onReload={done}
      body={() => {
        const [booking = '', line = ''] = chosen.split('|');
        return booking ? { booking_id: booking, line: Number(line) } : zhCN.command.required(p.fields.booking);
      }}>
      <Facts rows={[[zhCN.shipments.exec.consolidation, consolidation], [p.link.now, current?.booking_id ? <span key="n">{`${current.booking_id} · ${current.line ?? ''} `}{current.departure && <DateTime at={current.departure} kind="estimated" />}</span> : p.link.none]]} />
      {lines.error ? <ProblemView error={lines.error} onRetry={lines.retry} /> : (
        <SelectField label={p.fields.booking} value={chosen} onChange={setChosen} empty="" options={lines.options} hint={lines.read && lines.options.length === 0 ? p.noLines(consolidation) : undefined} />
      )}
    </CommandDialog>
  );
}
