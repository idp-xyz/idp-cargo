import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { Facts, Section } from '../../components/DetailPage';
import { ProblemView } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';

// 装箱单元和打板计划 (验收标准_阶段11_界面.md 十六 5): on a consolidation's 订舱与装载 tab, the load units planned (a
// container of a sea consolidation, a ULD of an air one on a line of its booking), a ULD moved to another line, a unit
// removed with a reason; and a booking's load plan, its ULDs and houses against what the booking confirms, confirmed when
// nothing blocks it.

const u = zhCN.loadUnits;
const enc = encodeURIComponent;
type Consolidation = components['schemas']['phy.Consolidation'];
type Unit = components['schemas']['phy.PlannedLoadUnit'];
type LoadPlan = components['schemas']['phy.BookingLoadPlan'];
type BookingSummary = components['schemas']['book.CarrierBookingSummary'];

type UnitDialog = null | 'plan' | { assign: number } | { remove: number };

/** A unit planned: a container by its size type; a ULD by its type on a line of a booking, its contour and deck. */
export function planBody(kind: string, f: { typeCode: string; booking: string; line: string; contour: string; deck: string }): Record<string, unknown> | string {
  const type = f.typeCode.trim().toUpperCase();
  if (kind === 'CONTAINER') return /^[0-9A-Z]{2}[A-Z][0-9A-Z]$/.test(type) ? { kind, type_code: type } : zhCN.containers.fields.sizeTypeWrong;
  if (!/^[ADRPF][A-Z]{2}$/.test(type)) return u.fields.uldTypeWrong;
  // a ULD's booking line is optional: PHY takes it when one is named, else it is assigned later
  if (f.booking && (!/^\d{1,3}$/.test(f.line.trim()) || Number(f.line) < 1)) return u.fields.lineWrong;
  return { kind, type_code: type, ...(f.booking ? { booking_id: f.booking, capacity_line: Number(f.line) } : {}),
    ...(f.contour.trim() ? { contour: f.contour.trim().toUpperCase() } : {}), ...(f.deck ? { deck: f.deck } : {}) };
}

export function LoadUnits({ consol, revision, done }: { consol: Consolidation; revision: string | null; done: () => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const [dialog, setDialog] = useState<UnitDialog>(null);
  const open = consol.state === 'OPEN' || consol.state === 'CLOSED';
  const kind = consol.mode === 'AIR' ? 'ULD' : 'CONTAINER';
  const units = consol.load_units ?? [];
  return (
    <Section title={u.title} actions={open && allowed('phy:PlanLoadUnit') ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog('plan')}>{u.actions.plan}</Button> : null}>
      <DataTable caption={u.title} rows={units} rowKey={(x) => String(x.unit_no)}
        columns={[
          { id: 'no', header: u.cols.no, accessorFn: (x) => x.unit_no ?? 0, sortFn: 'basic' },
          { id: 'kind', header: u.cols.kind, accessorFn: (x) => enums.name('phy.unit.kind', x.kind) },
          { id: 'type', header: u.cols.type, accessorFn: (x) => x.type_code ?? '' },
          { id: 'booking', header: u.cols.booking, accessorFn: (x) => (x.uld ? `${x.uld.booking_id} · ${u.lineN(x.uld.capacity_line ?? 0)}` : '') },
          { id: 'status', header: u.cols.status, accessorFn: (x) => enums.name('phy.unit.status', x.status) },
          { id: 'execution', header: u.cols.execution, accessorFn: (x) => x.execution_id ?? '',
            cell: (r) => (r.row.original.execution_id ? <Link to="/load-executions/$id" params={{ id: r.row.original.execution_id }} className="text-idpxyz-accent underline">{r.row.original.execution_id}</Link> : <Unset />) },
          {
            id: 'actions', header: u.cols.actions, enableSorting: false, accessorFn: () => '',
            cell: (r) => (
              <span className="flex flex-wrap gap-1">
                {r.row.original.kind === 'ULD' && r.row.original.status === 'PLANNED' && allowed('phy:PlanLoadUnit') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ assign: r.row.original.unit_no ?? 0 })}>{u.actions.assign}</Button>}
                {r.row.original.status === 'PLANNED' && allowed('phy:RemovePlannedLoadUnit') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ remove: r.row.original.unit_no ?? 0 })}>{u.actions.remove}</Button>}
              </span>
            ),
          },
        ]} />
      <UnitCommands key={JSON.stringify(dialog)} consol={consol} kind={kind} revision={revision} dialog={dialog} close={() => setDialog(null)} done={done} units={units} />
    </Section>
  );
}

function useConfirmedBookings(consolidation: string) {
  return useQuery({
    queryKey: ['carrier-bookings', 'confirmed', consolidation],
    queryFn: async ({ signal }) => (await getJSON<{ items?: BookingSummary[] }>(`/v1/carrier-bookings?${new URLSearchParams({ consolidation_id: consolidation, status: 'CONFIRMED', limit: '50' })}`, signal)).data.items ?? [],
  });
}

function UnitCommands({ consol, kind, revision, dialog, close, done, units }: { consol: Consolidation; kind: string; revision: string | null; dialog: UnitDialog; close: () => void; done: () => void; units: Unit[] }) {
  const enums = useEnums();
  const id = consol.consolidation_id ?? '';
  const base = `/v1/consolidations/${enc(id)}/load-units`;
  const bookings = useConfirmedBookings(id);
  const [f, setF] = useState({ typeCode: kind === 'ULD' ? 'PMC' : '22G1', booking: '', line: '1', contour: '', deck: '' });
  const [reason, setReason] = useState('');
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  const bookingField = (
    <>
      <SelectField label={u.fields.booking} value={f.booking} onChange={(v) => setF({ ...f, booking: v })} {...(dialog === 'plan' ? { empty: u.fields.laterBooking } : { none: u.fields.noBooking })} options={(bookings.data ?? []).map((x) => ({ value: x.booking_id ?? '', label: x.booking_id ?? '' }))} />
      {(f.booking || dialog !== 'plan') && <TextField label={u.fields.line} value={f.line} onChange={(v) => setF({ ...f, line: v })} required maxLength={3} />}
    </>
  );
  if (dialog === 'plan')
    return (
      <CommandDialog {...common} title={u.actions.plan} description={kind === 'ULD' ? u.notes.planUld : u.notes.planContainer} path={base} body={() => planBody(kind, f)}>
        <TextField label={u.cols.type} hint={kind === 'ULD' ? u.fields.uldTypeHint : zhCN.containers.fields.sizeTypeHint} value={f.typeCode} onChange={(v) => setF({ ...f, typeCode: v })} required maxLength={4} />
        {kind === 'ULD' && (
          <>
            {bookingField}
            <TextField label={u.fields.contour} hint={zhCN.buildUp.fields.contourHint} value={f.contour} onChange={(v) => setF({ ...f, contour: v })} maxLength={8} />
            <SelectField label={u.fields.deck} value={f.deck} onChange={(v) => setF({ ...f, deck: v })} empty={u.fields.anyDeck} options={enums.options('phy.deck')} />
          </>
        )}
      </CommandDialog>
    );
  if ('assign' in dialog)
    return (
      <CommandDialog {...common} title={`${u.actions.assign} ${dialog.assign}`} description={u.notes.assign} path={`${base}/${dialog.assign}/assign`}
        body={() => missing([[u.fields.booking, f.booking]]) ?? (/^\d{1,3}$/.test(f.line.trim()) && Number(f.line) > 0 ? { booking_id: f.booking, capacity_line: Number(f.line) } : u.fields.lineWrong)}>
        <p>{u.notes.assignNow(units.find((x) => x.unit_no === dialog.assign)?.uld?.booking_id ?? '')}</p>
        {bookingField}
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={`${u.actions.remove} ${dialog.remove}`} description={u.notes.remove} path={`${base}/${dialog.remove}/remove`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
      <TextField label={zhCN.receiving.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
    </CommandDialog>
  );
}

/** A booking's load plan: its ULDs and houses against what the booking confirms, what blocks its confirmation. */
export function LoadPlans({ consolidation }: { consolidation: string }) {
  const allowed = useCan();
  const qc = useQueryClient();
  const bookings = useConfirmedBookings(consolidation);
  const [booking, setBooking] = useState('');
  const [confirming, setConfirming] = useState(false);
  const chosen = booking || bookings.data?.[0]?.booking_id || '';
  const plan = useQuery({ queryKey: ['load-plan', consolidation, chosen], enabled: chosen !== '',
    queryFn: ({ signal }) => getJSON<LoadPlan>(`/v1/consolidations/${enc(consolidation)}/load-plans/${enc(chosen)}`, signal) });
  const p = plan.data?.data;
  const kg = (grams?: number) => `${Math.round((grams ?? 0) / 1000)} ${zhCN.lists.qty.kg}`;
  return (
    <Section title={u.plan.title}
      actions={p?.confirmable && allowed('phy:ConfirmLoadPlan') ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setConfirming(true)}>{u.plan.confirm}</Button> : null}>
      <SelectField label={u.fields.booking} value={chosen} onChange={setBooking} empty={(bookings.data ?? []).length === 0 ? u.fields.noBooking : undefined} options={(bookings.data ?? []).map((x) => ({ value: x.booking_id ?? '', label: x.booking_id ?? '' }))} />
      {plan.isError ? <ProblemView error={plan.error} onRetry={() => void plan.refetch()} /> : p && (
        <>
          <Facts rows={[
            [u.plan.occupancy, `${kg(p.occupancy_grams)} / ${kg(p.allowance_grams)}`],
            [u.plan.pieces, `${p.pieces ?? 0} / ${p.booked_pieces ?? 0}`],
            [u.plan.uldGrams, kg(p.uld_grams)],
            [u.plan.loose, kg(p.loose_grams)],
            [u.plan.pending, kg(p.pending_grams)],
            [u.plan.blocks, (p.blocks ?? []).length ? (p.blocks ?? []).join(zhCN.sep) : u.plan.none],
            [u.plan.latest, p.latest ? <span key="l"><DateTime at={p.latest.at} /> · {who(p.latest.by)}</span> : <Unset />],
          ]} />
          <DataTable caption={u.plan.houses} rows={p.houses ?? []} rowKey={(h) => `${h.shipment_id}-${h.line}`}
            columns={[
              { id: 'shipment', header: zhCN.receiving.cols.shipment, accessorFn: (h) => h.shipment_id ?? '' },
              { id: 'planned', header: u.plan.planned, accessorFn: (h) => h.planned_packs ?? 0, sortFn: 'basic' },
              { id: 'uld', header: u.plan.onUlds, accessorFn: (h) => h.uld_packs ?? 0, sortFn: 'basic' },
              { id: 'loose', header: u.plan.loosePacks, accessorFn: (h) => h.loose_packs ?? 0, sortFn: 'basic' },
              { id: 'pending', header: u.plan.pendingPacks, accessorFn: (h) => h.pending_packs ?? 0, sortFn: 'basic' },
            ]} />
        </>
      )}
      {confirming && (
        <CommandDialog open onOpenChange={(o) => { if (!o) setConfirming(false); }} title={u.plan.confirm} description={u.plan.confirmNote}
          path={`/v1/consolidations/${enc(consolidation)}/load-plans/${enc(chosen)}/confirm`} revision={plan.data?.etag ?? null} body={() => ({})}
          onDone={() => void qc.invalidateQueries({ queryKey: ['load-plan', consolidation, chosen] })} onReload={() => void plan.refetch()}>
          <p>{u.plan.confirmWhat(chosen)}</p>
        </CommandDialog>
      )}
    </Section>
  );
}
