import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { serverNow } from '../../api/clock';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { ApiError } from '../../api/problem';
import { Coded, DateTime, Unset } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, ListLayout, QtyView, localInstant, newId, usePaged, volumeOf, weightOf } from '../../components/Lists';
import { dialogKey } from '../movements/air';

// 收货台 (验收标准_阶段11_界面.md 十五 5–8; F6): the tenant's cargo lots and a scan box, a new receipt, and the page of one
// lot: its receipt lines, measurements, screenings, dangerous goods, changes of condition (reviewed by another person,
// then a claim decision), discrepancies and transfers; each step its own command at the lot's revision. Usable at a
// tablet's width: the actions wrap, never fold away. Transfers are a step of the re-plan operation (十五之二 2).

const w = zhCN.receiving;
const enc = encodeURIComponent;
type Summary = components['schemas']['phy.CargoLotSummary'];
type Lot = components['schemas']['phy.CargoLot'];

export function lotTone(state?: string): 'neutral' | 'info' | 'warning' {
  return state === 'CLOSED' ? 'neutral' : state === 'RECEIVED' ? 'info' : 'warning';
}

/** A condition: GOOD, or its anomalies in PHY's order joined by "+" (十五之二 3). */
export const anomalies = ['DAMAGED', 'OPENED', 'WET'] as const;
export function conditionOf(chosen: readonly string[]): string {
  const parts = anomalies.filter((x) => chosen.includes(x));
  return parts.length ? parts.join('+') : 'GOOD';
}

/** PHY's evidence: its source, reference and when (not after now) (十五之二 4). */
export interface EvidenceForm {
  source: string;
  reference: string;
  at: string;
}
// the time left empty is now, the server's exact instant at the send: a minute typed in would fall up to 59 seconds
// before a step just done, which PHY refuses for a hand-over's receipt (V2.185's walk)
export const newEvidence = (): EvidenceForm => ({ source: 'SCAN', reference: '', at: '' });
export function evidenceBody(e: EvidenceForm): Record<string, unknown> | string {
  if (!e.reference.trim()) return zhCN.command.required(w.evidence.reference);
  const at = e.at.trim() === '' ? serverNow() : localInstant(e.at);
  if (!at) return w.evidence.timeWrong;
  if (Date.parse(at) > Date.parse(serverNow()) + 60_000) return w.evidence.notAhead;
  return { source: e.source, reference: e.reference.trim(), occurred_at: at };
}

export function EvidenceFields({ value, onChange }: { value: EvidenceForm; onChange: (v: EvidenceForm) => void }) {
  return (
    <>
      <SelectField label={w.evidence.source} value={value.source} onChange={(v) => onChange({ ...value, source: v })}
        options={Object.entries(w.evidence.sources).map(([v, label]) => ({ value: v, label }))} />
      <TextField label={w.evidence.reference} hint={w.evidence.referenceHint} value={value.reference} onChange={(v) => onChange({ ...value, reference: v })} required maxLength={128} />
      <DateTimeField label={w.evidence.at} value={value.at} onChange={(v) => onChange({ ...value, at: v })} />
    </>
  );
}

export function ConditionFields({ value, onChange, label }: { value: string[]; onChange: (v: string[]) => void; label: string }) {
  const enums = useEnums();
  return (
    <fieldset className="flex flex-col gap-1">
      <legend className="text-[14px]">{label}</legend>
      <p className="text-[13px] text-idpxyz-textMuted">{w.fields.conditionHint}</p>
      <div className="flex flex-wrap gap-4">
        {anomalies.map((x) => (
          <label key={x} className="inline-flex items-center gap-2 min-h-11 text-[15px]">
            <input type="checkbox" className="h-5 w-5" checked={value.includes(x)} onChange={(e) => onChange(e.target.checked ? [...value, x] : value.filter((y) => y !== x))} />
            {enums.name('phy.condition', x)}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

export interface ReceivingSearch {
  state?: string;
  facility?: string;
  shipment?: string;
  consolidation?: string;
  id?: string;
}

export function receivingParams(s: ReceivingSearch): Record<string, string> {
  return { state: s.state ?? '', shipment_id: (s.shipment ?? '').trim(), consolidation_id: (s.consolidation ?? '').trim(), id_starts_with: (s.id ?? '').trim(),
    facility_location: (s.facility ?? '').trim().toUpperCase() };
}

export const lotsCSVHeader = [w.cols.lot, w.cols.shipment, w.cols.consolidation, w.cols.facility, w.cols.state, w.cols.received, w.cols.screening, w.cols.discrepancies, w.cols.created];
export function lotsCSVCells(r: Summary): unknown[] {
  return [r.lot_id, r.shipment_id, r.consolidation_id, `${r.facility?.location?.code ?? ''} ${r.facility?.code ?? ''}`, r.state, `${r.received_packs ?? 0}/${r.expected_packs ?? 0}`,
    r.screening, r.open_discrepancies, r.created_at];
}

export function ReceivingPage() {
  const search = useSearch({ strict: false }) as ReceivingSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const [typed, setTyped] = useState({ shipment: search.shipment ?? '', consolidation: search.consolidation ?? '', id: search.id ?? '', facility: search.facility ?? '' });
  const [scan, setScan] = useState('');
  const [scanProblem, setScanProblem] = useState<unknown>(null);
  const [receiving, setReceiving] = useState<string | null>(null);
  const list = usePaged<Summary>('cargo-lots', '/v1/cargo-lot-summaries', receivingParams(search));
  const set = (patch: Partial<ReceivingSearch>) => void navigate({ to: '/receiving', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  // the scan box: a lot's number opens it; anything else is taken as a shipment's number
  const onScan = async () => {
    const v = scan.trim();
    if (!v) return;
    setScanProblem(null);
    try {
      await getJSON<Lot>(`/v1/cargo-lots/${enc(v)}`);
      void navigate({ to: '/cargo-lots/$id', params: { id: v } });
    } catch (err) {
      // only a lot that does not exist is taken as a shipment's number (V2.184's review, L3)
      if (!(err instanceof ApiError) || err.problem.status !== 404) return setScanProblem(err);
      set({ shipment: v, id: '' });
      setTyped((t) => ({ ...t, shipment: v }));
    }
    setScan('');
  };
  const columns = useMemo<Column<Summary>[]>(
    () => [
      { id: 'lot', header: w.cols.lot, accessorFn: (r) => r.lot_id ?? '', cell: (x) => <Link to="/cargo-lots/$id" params={{ id: x.row.original.lot_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.lot_id}</Link> },
      { id: 'shipment', header: w.cols.shipment, accessorFn: (r) => r.shipment_id ?? '', cell: (x) => <Link to="/shipments/$id" params={{ id: x.row.original.shipment_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.shipment_id}</Link> },
      { id: 'consolidation', header: w.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '', cell: (x) => x.row.original.consolidation_id || <Unset /> },
      { id: 'facility', header: w.cols.facility, accessorFn: (r) => `${r.facility?.location?.code ?? ''} ${r.facility?.code ?? ''}` },
      { id: 'state', header: w.cols.state, accessorFn: (r) => enums.name('phy.lot.state', r.state), cell: (x) => <Tag tone={lotTone(x.row.original.state)}>{enums.name('phy.lot.state', x.row.original.state)}</Tag> },
      { id: 'received', header: w.cols.received, accessorFn: (r) => r.received_packs ?? 0, cell: (x) => `${x.row.original.received_packs ?? 0} / ${x.row.original.expected_packs ?? 0}` },
      { id: 'screening', header: w.cols.screening, accessorFn: (r) => r.screening ?? '', cell: (x) => (x.row.original.screening ? enums.name('phy.screening.outcome', x.row.original.screening) : <Unset />) },
      { id: 'discrepancies', header: w.cols.discrepancies, accessorFn: (r) => r.open_discrepancies ?? 0, sortFn: 'basic' },
      { id: 'created', header: w.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={w.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterSelect label={w.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('phy.lot.state')} />
          <FilterText label={w.cols.shipment} value={typed.shipment} onChange={(v) => setTyped((t) => ({ ...t, shipment: v }))} />
          <FilterText label={w.cols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
          <FilterText label={w.cols.lot} value={typed.id} onChange={(v) => setTyped((t) => ({ ...t, id: v }))} />
          <FilterText label={w.fields.location} value={typed.facility} width="w-24" onChange={(v) => setTyped((t) => ({ ...t, facility: v }))} />
        </FilterForm>
      }
      actions={allowed('phy:ReceiveCargo') ? (
        <Button variant="default" className="min-h-11 px-4 text-[15px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setReceiving(search.shipment ?? '')}>{w.receive}</Button>
      ) : undefined}>
      <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); void onScan(); }}>
        <label className="flex flex-col gap-1 text-[14px]">
          {w.scan}
          <input value={scan} onChange={(e) => setScan(e.target.value)} placeholder={w.scanHint} autoComplete="off"
            className="min-h-11 w-72 rounded border border-idpxyz-border px-3 text-[16px]" />
        </label>
        <Button type="submit" variant="outline" className="min-h-11 px-4 text-[15px]">{w.scanGo}</Button>
      </form>
      {scanProblem !== null && <ProblemView error={scanProblem} />}
      <DataTable caption={w.title} columns={columns} rows={list.rows} rowKey={(r) => r.lot_id ?? ''} more={list.more} widthsKey="cargo-lots"
        csv={{ name: `${w.title}.csv`, header: lotsCSVHeader, cells: lotsCSVCells }} />
      {receiving !== null && <ReceiveDialog shipment={receiving} onClose={() => setReceiving(null)} />}
    </ListLayout>
  );
}

/** A receipt: into a new lot (If-Match "0") or more packs into the lot at its revision. */
export function receiptBody(f: { shipment: string; packs: string; packageType: string; condition: string[]; location: string; facility: string }, e: EvidenceForm): Record<string, unknown> | string {
  const m = missing([[w.cols.shipment, f.shipment], [w.fields.packs, f.packs], [w.fields.packageType, f.packageType], [w.fields.location, f.location], [w.fields.facility, f.facility]]);
  if (m) return m;
  if (!/^\d{1,9}$/.test(f.packs.trim()) || Number(f.packs) < 1) return zhCN.orders.packsWhole;
  if (!/^[A-Z]{2}[A-Z2-9]{3}$/.test(f.location.trim().toUpperCase())) return w.fields.locationWrong;
  const ev = evidenceBody(e);
  if (typeof ev === 'string') return ev;
  return {
    shipment_id: f.shipment.trim(), packs: Number(f.packs), package_type: f.packageType.trim().toUpperCase(), condition: conditionOf(f.condition),
    facility: { location: { scheme: 'UNLOCODE', code: f.location.trim().toUpperCase() }, code: f.facility.trim().toUpperCase() }, evidence: ev,
  };
}

function ReceiptFields({ f, setF, withShipment }: { f: ReceiptForm; setF: (v: ReceiptForm) => void; withShipment: boolean }) {
  return (
    <>
      {withShipment && <TextField label={w.cols.shipment} hint={w.fields.shipmentHint} value={f.shipment} onChange={(v) => setF({ ...f, shipment: v })} required maxLength={128} />}
      <TextField label={w.fields.packs} value={f.packs} onChange={(v) => setF({ ...f, packs: v })} required maxLength={9} />
      <TextField label={w.fields.packageType} hint={w.fields.packageTypeHint} value={f.packageType} onChange={(v) => setF({ ...f, packageType: v })} required maxLength={2} />
      <ConditionFields label={w.fields.condition} value={f.condition} onChange={(v) => setF({ ...f, condition: v })} />
      <TextField label={w.fields.location} hint={w.fields.locationHint} value={f.location} onChange={(v) => setF({ ...f, location: v })} required maxLength={5} />
      <TextField label={w.fields.facility} hint={w.fields.facilityHint} value={f.facility} onChange={(v) => setF({ ...f, facility: v })} required maxLength={20} />
    </>
  );
}
interface ReceiptForm { shipment: string; packs: string; packageType: string; condition: string[]; location: string; facility: string }

function ReceiveDialog({ shipment, onClose }: { shipment: string; onClose: () => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [lot, setLot] = useState(newId('L'));
  // a lot number already used is said so before sending (V2.184's review, L4): asked once the number settles, not at
  // each keystroke, and only a 404 counts as free (V2.184's recheck, N1)
  const [probe, setProbe] = useState(lot.trim());
  useEffect(() => {
    const t = setTimeout(() => setProbe(lot.trim()), 600);
    return () => clearTimeout(t);
  }, [lot]);
  const existing = useQuery({ queryKey: ['cargo-lot', probe, 'exists'], enabled: probe.length > 0, retry: false,
    queryFn: async ({ signal }) => {
      try {
        await getJSON<Lot>(`/v1/cargo-lots/${enc(probe)}`, signal);
        return 'used';
      } catch (err) {
        return err instanceof ApiError && err.problem.status === 404 ? 'free' : 'unknown';
      }
    } });
  const [f, setF] = useState<ReceiptForm>({ shipment, packs: '', packageType: 'CT', condition: [], location: '', facility: '' });
  const [ev, setEv] = useState(newEvidence());
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={w.receive} description={w.notes.receive} path={`/v1/cargo-lots/${enc(lot.trim())}/receipts`}
      revision={0} subject={lot.trim()} body={() => missing([[w.cols.lot, lot]]) ?? (existing.data === 'used' && probe === lot.trim() ? w.fields.lotExists(lot.trim()) : receiptBody(f, ev))}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['cargo-lots'] }); void navigate({ to: '/cargo-lots/$id', params: { id: lot.trim() } }); }}>
      <TextField label={w.cols.lot} hint={w.fields.lotHint} value={lot} onChange={setLot} required maxLength={128} />
      <ReceiptFields f={f} setF={setF} withShipment />
      <EvidenceFields value={ev} onChange={setEv} />
    </CommandDialog>
  );
}

// --- one lot ---

type LotDialog = null | 'receipt' | 'measure' | 'screen' | 'dangerous' | 'change' | 'complete' | 'close' | { review: number } | { claim: number } | { resolve: number };

export function CargoLotPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const lot = useQuery({ queryKey: ['cargo-lot', id], queryFn: ({ signal }) => getJSON<Lot>(`/v1/cargo-lots/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<LotDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['cargo-lot', id] });
    void qc.invalidateQueries({ queryKey: ['cargo-lots'] });
  };
  if (lot.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (lot.isError) return <div className="p-4"><ProblemView error={lot.error} onRetry={() => void lot.refetch()} /></div>;
  const x = lot.data.data;
  const st = x.state ?? '';
  const open = st !== 'CLOSED';
  const big = 'min-h-11 px-4 text-[15px]';
  const action = (label: string, perm: string, d: LotDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className={big} onClick={() => setDialog(d)}>{label}</Button> : null;
  const condition = (c?: string) => (c ?? '').split('+').map((p) => enums.name('phy.condition', p)).join('+');
  const evidenceText = (e?: { source?: string; reference?: string }) => (e ? `${w.evidence.sources[e.source ?? ''] ?? e.source} ${e.reference}` : '');
  const tabs = [
    {
      id: 'overview', label: w.tabs.overview,
      content: () => (
        <Section title={w.tabs.overview}>
          <Facts rows={[
            [w.cols.state, <Coded key="s" code={st} name={enums.name('phy.lot.state', st)} />],
            [w.cols.shipment, <Link key="sh" to="/shipments/$id" params={{ id: x.shipment_id ?? '' }} className="text-idpxyz-accent underline">{x.shipment_id}</Link>],
            [w.cols.facility, `${x.facility?.location?.code ?? ''} ${x.facility?.code ?? ''}`],
            [w.facts.expected, `${x.expected_packs ?? 0} ${zhCN.lists.qty.pieces}`],
            [w.facts.expectedWeight, <QtyView key="ew" q={x.expected_gross_weight} />],
            [w.cols.received, `${x.received_packs ?? 0} ${zhCN.lists.qty.pieces}`],
            [w.facts.held, String(x.held_packs ?? 0)],
            [w.facts.loaded, String(x.loaded_packs ?? 0)],
            [w.facts.conditions, (x.conditions ?? []).map((c) => `${condition(c.condition)} ${c.packs}`).join(zhCN.sep) || <Unset />],
            [w.cols.screening, x.screening ? enums.name('phy.screening.outcome', x.screening) : <Unset />],
            [w.facts.dangerous, (x.dangerous_goods ?? []).map((d) => `${d.un_number} ${w.dg.classN(d.class ?? '')}`).join(zhCN.sep) || <Unset />],
            [w.facts.completed, x.completed_at && !x.completed_at.startsWith('0001') ? <DateTime key="c" at={x.completed_at} /> : <Unset />],
          ]} />
        </Section>
      ),
    },
    {
      id: 'receipts', label: w.tabs.receipts,
      content: () => (
        <Section title={w.tabs.receipts} actions={action(w.actions.receipt, 'phy:ReceiveCargo', 'receipt', st === 'RECEIVING')}>
          <DataTable caption={w.tabs.receipts} rows={x.lines ?? []} rowKey={(l) => String(l.line_no)}
            columns={[
              { id: 'no', header: w.lineCols.no, accessorFn: (l) => l.line_no ?? 0, sortFn: 'basic' },
              { id: 'packs', header: w.fields.packs, accessorFn: (l) => l.packs ?? 0, sortFn: 'basic' },
              { id: 'type', header: w.fields.packageType, accessorFn: (l) => l.package_type ?? '' },
              { id: 'condition', header: w.fields.condition, accessorFn: (l) => condition(l.condition) },
              { id: 'evidence', header: w.evidence.label, accessorFn: (l) => evidenceText(l.evidence) },
              { id: 'at', header: w.lineCols.at, accessorFn: (l) => l.received_at ?? '', cell: (c) => <DateTime at={c.row.original.received_at} /> },
              { id: 'from', header: w.lineCols.from, accessorFn: (l) => l.transfer_from_lot_id ?? '', cell: (c) => c.row.original.transfer_from_lot_id || <Unset /> },
            ]} />
        </Section>
      ),
    },
    {
      id: 'measurements', label: w.tabs.measurements,
      content: () => (
        <Section title={w.tabs.measurements} actions={action(w.actions.measure, 'phy:RecordCargoMeasurement', 'measure', open)}>
          <DataTable caption={w.tabs.measurements} rows={x.measurements ?? []} rowKey={(m) => String(m.version)}
            columns={[
              { id: 'version', header: w.mCols.version, accessorFn: (m) => m.version ?? 0, sortFn: 'basic' },
              { id: 'weight', header: w.fields.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.gross_weight} /> },
              { id: 'volume', header: w.fields.volume, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.volume} /> },
              { id: 'method', header: w.fields.method, accessorFn: (m) => enums.name('phy.measure.method', m.method) },
              { id: 'groups', header: w.mCols.groups, accessorFn: (m) => (m.package_groups ?? []).map((g) => `${g.count}×${g.package_type} ${g.length_mm}×${g.width_mm}×${g.height_mm}`).join(zhCN.sep) },
              { id: 'at', header: w.mCols.at, accessorFn: (m) => m.measured_at ?? '', cell: (c) => <DateTime at={c.row.original.measured_at} /> },
            ]} />
        </Section>
      ),
    },
    {
      id: 'screenings', label: w.tabs.screenings,
      content: () => (
        <Section title={w.tabs.screenings} actions={action(w.actions.screen, 'phy:RecordScreeningResult', 'screen', open && x.mode === 'AIR')}>
          <DataTable caption={w.tabs.screenings} rows={x.screenings ?? []} rowKey={(s) => String(s.result_no)}
            columns={[
              { id: 'outcome', header: w.fields.outcome, accessorFn: (s) => enums.name('phy.screening.outcome', s.outcome) },
              { id: 'method', header: w.fields.screeningMethod, accessorFn: (s) => s.method ?? '' },
              { id: 'screener', header: w.fields.screener, accessorFn: (s) => s.screener ?? '' },
              { id: 'reference', header: w.fields.screeningRef, accessorFn: (s) => s.reference ?? '' },
              { id: 'at', header: w.mCols.at, accessorFn: (s) => s.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
            ]} />
        </Section>
      ),
    },
    {
      id: 'dangerous', label: w.tabs.dangerous,
      content: () => (
        <Section title={w.tabs.dangerous} actions={action(w.actions.dangerous, 'phy:RecordDangerousGoods', 'dangerous', open)}>
          <DataTable caption={w.tabs.dangerous} rows={x.dangerous_goods_records ?? []} rowKey={(r) => String(r.record_no)}
            columns={[
              { id: 'no', header: w.dg.record, accessorFn: (r) => r.record_no ?? 0, sortFn: 'basic' },
              { id: 'items', header: w.dg.items, accessorFn: (r) => (r.items ?? []).length ? (r.items ?? []).map((i) => `${i.un_number} ${w.dg.classN(i.class ?? '')}${i.packing_group ? ` ${w.dg.groupN(i.packing_group)}` : ''}${i.cargo_aircraft_only || batteryAlone(i.un_number ?? '') ? ` ${w.dg.cao}` : ''}`).join(zhCN.sep) : w.dg.none },
              { id: 'evidence', header: w.evidence.label, accessorFn: (r) => evidenceText(r.evidence) },
              { id: 'at', header: w.mCols.at, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
            ]} />
        </Section>
      ),
    },
    {
      id: 'changes', label: w.tabs.changes,
      content: () => (
        <Section title={w.tabs.changes} actions={action(w.actions.change, 'phy:RecordConditionChange', 'change', open && (x.received_packs ?? 0) > 0)}>
          <DataTable caption={w.tabs.changes} rows={x.condition_changes ?? []} rowKey={(c) => String(c.change_no)}
            columns={[
              { id: 'change', header: w.cCols.change, accessorFn: (c) => `${condition(c.from)} → ${condition(c.to)}` },
              { id: 'packs', header: w.fields.packs, accessorFn: (c) => c.packs ?? 0, sortFn: 'basic' },
              { id: 'state', header: w.cCols.state, accessorFn: (c) => enums.name('phy.condition_change.state', c.state) },
              { id: 'claim', header: w.cCols.claim, accessorFn: (c) => (c.claim_decision ? enums.name('phy.claim.decision', c.claim_decision) : c.awaiting_claim ? w.cCols.awaiting : '') },
              { id: 'found', header: w.cCols.found, accessorFn: (c) => c.found_at ?? '' },
              { id: 'recorded', header: w.mCols.at, accessorFn: (c) => c.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
              {
                id: 'actions', header: w.cCols.actions, enableSorting: false, accessorFn: () => '',
                cell: (c) => (
                  <span className="flex flex-wrap gap-1">
                    {c.row.original.state === 'AWAITING_REVIEW' && allowed('phy:ReviewConditionChange') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ review: c.row.original.change_no ?? 0 })}>{w.actions.review}</Button>}
                    {c.row.original.awaiting_claim && allowed('phy:RecordConditionClaim') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ claim: c.row.original.change_no ?? 0 })}>{w.actions.claim}</Button>}
                  </span>
                ),
              },
            ]} />
        </Section>
      ),
    },
    {
      id: 'discrepancies', label: w.tabs.discrepancies,
      content: () => (
        <>
          <Section title={w.tabs.discrepancies}>
            <DataTable caption={w.tabs.discrepancies} rows={x.discrepancies ?? []} rowKey={(d) => String(d.discrepancy_no)}
              columns={[
                { id: 'kind', header: w.dCols.kind, accessorFn: (d) => enums.name('phy.discrepancy.kind', d.kind) },
                { id: 'figures', header: w.dCols.figures, accessorFn: (d) => `${d.expected ?? 0} → ${d.observed ?? 0} ${d.unit ?? ''}` },
                { id: 'resolution', header: w.dCols.resolution, accessorFn: (d) => (d.resolution ? `${enums.name('phy.discrepancy.resolution', d.resolution)} ${d.reference ?? ''}` : '') },
                { id: 'raised', header: w.dCols.raised, accessorFn: (d) => d.raised_at ?? '', cell: (c) => <DateTime at={c.row.original.raised_at} /> },
                {
                  id: 'actions', header: w.cCols.actions, enableSorting: false, accessorFn: () => '',
                  cell: (c) => (!c.row.original.resolution && allowed('phy:ResolveCargoDiscrepancy')
                    ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ resolve: c.row.original.discrepancy_no ?? 0 })}>{w.actions.resolve}</Button> : null),
                },
              ]} />
          </Section>
          <Section title={w.transfers}>
            <p className="text-[13px] text-idpxyz-textMuted">{w.transfersNote}</p>
            <DataTable caption={w.transfers} rows={x.transfers ?? []} rowKey={(t) => String(t.transfer_no)}
              columns={[
                { id: 'packs', header: w.fields.packs, accessorFn: (t) => t.packs ?? 0, sortFn: 'basic' },
                { id: 'to', header: w.tCols.to, accessorFn: (t) => `${t.to_lot_id} · ${t.to_shipment_id}` },
                { id: 'at', header: w.mCols.at, accessorFn: (t) => t.transferred_at ?? '', cell: (c) => <DateTime at={c.row.original.transferred_at} /> },
              ]} />
          </Section>
        </>
      ),
    },
  ];
  return (
    <>
      <DetailPage back={{ to: '/receiving', label: w.title }} title={x.lot_id ?? id} subtitle={`${x.shipment_id ?? ''} · ${x.received_packs ?? 0} / ${x.expected_packs ?? 0} ${zhCN.lists.qty.pieces}`}
        status={<Tag tone={lotTone(st)}>{enums.name('phy.lot.state', st)}</Tag>}
        actions={[
          action(w.actions.complete, 'phy:CompleteReceipt', 'complete', st === 'RECEIVING' && (x.received_packs ?? 0) > 0),
          action(w.actions.close, 'phy:CloseCargoLot', 'close', st === 'RECEIVED'),
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : tabs[0]?.id}
        onTab={(t) => void navigate({ to: '/cargo-lots/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true })} />
      <LotCommands key={dialogKey(dialog)} lot={x} revision={lot.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

/** A measurement: weight and volume in the plan's units, the method, the package groups ("6 CT 600x400x400", one a line). */
export function measureBody(f: { weight: string; volume: string; method: string; groups: string }, units: { weight: string; volume: string }, e: EvidenceForm): Record<string, unknown> | string {
  const wq = weightOf(f.weight, units.weight);
  if (typeof wq === 'string') return wq;
  const vq = volumeOf(f.volume, units.volume);
  if (typeof vq === 'string') return vq;
  const groups = [];
  for (const line of f.groups.split(/[\n,;]/).map((s) => s.trim()).filter(Boolean)) {
    const m = /^(\d{1,6})\s*([A-Z0-9]{2})\s+(\d{1,5})\s*[xX×*]\s*(\d{1,5})\s*[xX×*]\s*(\d{1,5})$/.exec(line.toUpperCase());
    if (!m) return w.fields.groupsWrong;
    groups.push({ count: Number(m[1]), package_type: m[2], length_mm: Number(m[3]), width_mm: Number(m[4]), height_mm: Number(m[5]) });
  }
  const ev = evidenceBody(e);
  if (typeof ev === 'string') return ev;
  return { gross_weight: wq, ...(vq ? { volume: vq } : {}), method: f.method, package_groups: groups, evidence: ev };
}

/** A dangerous-goods article as the form holds it (V2.184's review, M2): its UN or ID number, class or division,
 * subsidiary hazards ("5.1, 8"), packing group and whether it flies on cargo aircraft only. */
export interface DgForm { un: string; cls: string; subsidiary: string; group: string; cao: boolean }
export const dgClasses = ['1.1', '1.2', '1.3', '1.4', '1.4S', '1.5', '1.6', '2.1', '2.2', '2.3', '3', '4.1', '4.2', '4.3', '5.1', '5.2', '6.1', '6.2', '7', '8', '9'];
/** Batteries shipped by themselves (lithium ion, lithium metal, sodium ion): on cargo aircraft only, always (V2.197). */
export const batteryAlone = (un: string): boolean => ['UN3090', 'UN3480', 'UN3551'].includes(un.trim().toUpperCase());
type DgItem = { un_number?: string; class?: string; subsidiary?: string[]; packing_group?: string; cargo_aircraft_only?: boolean };
export const dgFormOf = (i: DgItem): DgForm => ({ un: i.un_number ?? '', cls: i.class ?? '', subsidiary: (i.subsidiary ?? []).join(', '), group: i.packing_group ?? '', cao: !!i.cargo_aircraft_only });

/** The record PHY keeps in place of the one in force (V2.184's review, M2, M3): each article as PHY takes it; an empty
 * record only when "none" is stated; articles of the record in force left out only when their removal is confirmed. */
export function dangerousBody(items: DgForm[], none: boolean, removalConfirmed: boolean, inForce: DgItem[], e: EvidenceForm): Record<string, unknown> | string {
  const out = [];
  for (const f of items) {
    const un = f.un.trim().toUpperCase();
    if (!/^(UN(?!0000)\d{4}|ID8000)$/.test(un)) return w.dg.unWrong;
    if (!dgClasses.includes(f.cls)) return w.dg.classWrong;
    const subsidiary = f.subsidiary.split(/[,\uFF0C\s]+/).map((x) => x.trim().toUpperCase()).filter(Boolean);
    if (subsidiary.length > 3 || subsidiary.some((x, n) => !(x === '1' || dgClasses.includes(x)) || x === f.cls || subsidiary.indexOf(x) !== n)) return w.dg.subsidiaryWrong;
    out.push({ un_number: un, class: f.cls, ...(subsidiary.length ? { subsidiary } : {}), ...(f.group ? { packing_group: f.group } : {}), cargo_aircraft_only: f.cao || batteryAlone(un) });
  }
  if (out.length === 0 && !none) return w.dg.noneAsked;
  if (out.length > 0 && none) return w.dg.noneWithItems;
  if (out.length > 20) return w.dg.tooMany;
  if (removed(inForce, out).length > 0 && !removalConfirmed) return w.dg.removalAsked;
  const ev = evidenceBody(e);
  if (typeof ev === 'string') return ev;
  return { items: out, evidence: ev };
}

/** The articles of the record in force a new record leaves out, by their UN number and class. */
export function removed(inForce: DgItem[], next: DgItem[]): string[] {
  return inForce.filter((i) => !next.some((n) => n.un_number === i.un_number && n.class === i.class)).map((i) => `${i.un_number} ${i.class}`);
}

function DangerousFields({ items, setItems, none, setNone, confirmed, setConfirmed, inForce }: {
  items: DgForm[]; setItems: (v: DgForm[]) => void; none: boolean; setNone: (v: boolean) => void; confirmed: boolean; setConfirmed: (v: boolean) => void; inForce: DgItem[];
}) {
  const enums = useEnums();
  const set = (n: number, patch: Partial<DgForm>) => setItems(items.map((x, i) => (i === n ? { ...x, ...patch } : x)));
  const gone = removed(inForce, items.map((f) => ({ un_number: f.un.trim().toUpperCase(), class: f.cls })));
  return (
    <>
      {items.map((f, n) => (
        <fieldset key={n} className="flex flex-col gap-2 border border-idpxyz-border rounded px-3 py-2">
          <legend className="text-[14px]">{w.dg.itemN(n + 1)}</legend>
          <TextField label={w.dg.un} hint={w.dg.unHint} value={f.un} onChange={(v) => set(n, { un: v })} required maxLength={6} />
          <SelectField label={w.dg.cls} value={f.cls} onChange={(v) => set(n, { cls: v })} empty="" options={enums.options('phy.dg.class')} />
          <TextField label={w.dg.subsidiary} hint={w.dg.subsidiaryHint} value={f.subsidiary} onChange={(v) => set(n, { subsidiary: v })} maxLength={20} />
          <SelectField label={w.dg.group} value={f.group} onChange={(v) => set(n, { group: v })} empty={w.dg.noGroup} options={enums.options('phy.dg.packing_group')} />
          <label className="inline-flex items-center gap-2 min-h-11 text-[15px]"><input type="checkbox" className="h-5 w-5" checked={f.cao || batteryAlone(f.un)} disabled={batteryAlone(f.un)} onChange={(e) => set(n, { cao: e.target.checked })} />{batteryAlone(f.un) ? w.dg.caoBattery : w.dg.cao}</label>
          <Button type="button" variant="outline" className="self-start min-h-11 text-[14px]" onClick={() => setItems(items.filter((_, i) => i !== n))}>{w.dg.removeItem}</Button>
        </fieldset>
      ))}
      <Button type="button" variant="outline" className="self-start min-h-11 text-[14px]" onClick={() => { setItems([...items, { un: '', cls: '', subsidiary: '', group: '', cao: false }]); setNone(false); }}>{w.dg.addItem}</Button>
      {items.length === 0 && (
        <label className="inline-flex items-center gap-2 min-h-11 text-[15px]"><input type="checkbox" className="h-5 w-5" checked={none} onChange={(e) => setNone(e.target.checked)} />{w.dg.none}</label>
      )}
      {gone.length > 0 && (
        <label className="inline-flex items-center gap-2 min-h-11 text-[15px] text-amber-900"><input type="checkbox" className="h-5 w-5" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} />{w.dg.confirmRemoval(gone.join(zhCN.sep))}</label>
      )}
    </>
  );
}

/** A change of condition: from and to, whole packs, where they were found (a place, at most 200 characters: V2.184's
 * review, M1), the load line when found on loading, the evidence. */
export function changeBody(f: { from: string[]; to: string[]; packs: string; where: string; execution: string; line: string }, e: EvidenceForm): Record<string, unknown> | string {
  if (!/^\d{1,9}$/.test(f.packs.trim()) || Number(f.packs) < 1) return zhCN.orders.packsWhole;
  if (conditionOf(f.from) === conditionOf(f.to)) return w.fields.sameCondition;
  if (!f.where.trim()) return zhCN.command.required(w.fields.found);
  if (f.execution.trim() && !/^\d{1,4}$/.test(f.line.trim())) return zhCN.command.required(w.fields.lineNo);
  const ev = evidenceBody(e);
  if (typeof ev === 'string') return ev;
  return { from: conditionOf(f.from), to: conditionOf(f.to), packs: Number(f.packs), found_at: f.where.trim(), evidence: ev,
    ...(f.execution.trim() ? { execution_id: f.execution.trim(), line_no: Number(f.line) } : {}) };
}

/** A review: confirmed, or rejected with its note. A claim decision: a claim with its reference, or none with a note (no
 * reference sent: V2.184's review, L2). A discrepancy's resolution: a claim names its reference; each states why. */
export function reviewBody(confirm: boolean, note: string): Record<string, unknown> | string {
  return (!confirm ? reasonProblem(note) : null) ?? { confirm, note: note.trim() };
}
export function claimBody(decision: string, reference: string, note: string): Record<string, unknown> | string {
  if (decision === 'CLAIM') return reference.trim() ? { decision, reference: reference.trim(), note: note.trim() } : zhCN.command.required(w.fields.claimRef);
  return reasonProblem(note) ?? { decision, reference: '', note: note.trim() };
}
export function resolveBody(resolution: string, reference: string, reason: string): Record<string, unknown> | string {
  if (resolution === 'CLAIM_OPENED' && !reference.trim()) return zhCN.command.required(w.fields.claimRef);
  return reasonProblem(reason) ?? { resolution, reference: resolution === 'CLAIM_OPENED' ? reference.trim() : '', reason: reason.trim() };
}

function LotCommands({ lot, revision, dialog, close, done }: { lot: Lot; revision: string | null; dialog: LotDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const id = lot.lot_id ?? '';
  const base = `/v1/cargo-lots/${enc(id)}`;
  const [ev, setEv] = useState(newEvidence());
  const [rcpt, setRcpt] = useState<ReceiptForm>({ shipment: lot.shipment_id ?? '', packs: '', packageType: lot.lines?.[0]?.package_type ?? 'CT', condition: [],
    location: lot.facility?.location?.code ?? '', facility: lot.facility?.code ?? '' });
  const [m, setM] = useState({ weight: '', volume: '', method: 'SCALE', groups: '' });
  const [s, setS] = useState({ outcome: 'PASSED', method: 'XRAY', screener: '', reference: '' });
  const inForce = lot.dangerous_goods ?? [];
  const [dg, setDg] = useState<DgForm[]>(inForce.map(dgFormOf));
  const [none, setNone] = useState(false);
  const [removalConfirmed, setRemovalConfirmed] = useState(false);
  const [ch, setCh] = useState({ from: [] as string[], to: ['DAMAGED'] as string[], packs: '', where: '', execution: '', line: '' });
  const [confirm, setConfirm] = useState('true');
  const [note, setNote] = useState('');
  const [decision, setDecision] = useState('CLAIM');
  const [reference, setReference] = useState('');
  const [resolution, setResolution] = useState('ACCEPTED');
  const [reason, setReason] = useState('');
  const units = { weight: lot.expected_gross_weight?.unit || 'KGM', volume: lot.expected_volume?.unit || 'DMQ' };
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  if (dialog === 'receipt')
    return (
      <CommandDialog {...common} title={w.actions.receipt} description={w.notes.more} path={`${base}/receipts`} body={() => receiptBody(rcpt, ev)}>
        <ReceiptFields f={rcpt} setF={setRcpt} withShipment={false} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'measure')
    return (
      <CommandDialog {...common} title={w.actions.measure} description={w.notes.measure(units.weight, units.volume)} path={`${base}/measurements`} body={() => measureBody(m, units, ev)}>
        <TextField label={w.fields.weight} value={m.weight} onChange={(v) => setM({ ...m, weight: v })} required maxLength={16} />
        <TextField label={w.fields.volume} value={m.volume} onChange={(v) => setM({ ...m, volume: v })} maxLength={16} />
        <SelectField label={w.fields.method} value={m.method} onChange={(v) => setM({ ...m, method: v })} options={enums.options('phy.measure.method').filter((o) => o.value !== 'DERIVED' && o.value !== 'CARRIED')} />
        <TextField label={w.fields.groups} hint={w.fields.groupsHint} value={m.groups} onChange={(v) => setM({ ...m, groups: v })} maxLength={400} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'screen')
    return (
      <CommandDialog {...common} title={w.actions.screen} description={w.notes.screen} path={`${base}/screenings`}
        body={() => { const mm = missing([[w.fields.screener, s.screener], [w.fields.screeningRef, s.reference]]); if (mm) return mm; const e = evidenceBody(ev); return typeof e === 'string' ? e : { ...s, method: s.method.trim().toUpperCase(), screener: s.screener.trim(), reference: s.reference.trim(), evidence: e }; }}>
        <SelectField label={w.fields.outcome} value={s.outcome} onChange={(v) => setS({ ...s, outcome: v })} options={enums.options('phy.screening.outcome')} />
        <TextField label={w.fields.screeningMethod} hint={w.fields.screeningMethodHint} value={s.method} onChange={(v) => setS({ ...s, method: v })} required maxLength={32} />
        <TextField label={w.fields.screener} value={s.screener} onChange={(v) => setS({ ...s, screener: v })} required maxLength={128} />
        <TextField label={w.fields.screeningRef} value={s.reference} onChange={(v) => setS({ ...s, reference: v })} required maxLength={128} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'dangerous')
    return (
      <CommandDialog {...common} title={w.actions.dangerous} description={w.notes.dangerous} path={`${base}/dangerous-goods`}
        body={() => dangerousBody(dg, none, removalConfirmed, inForce, ev)}>
        <DangerousFields items={dg} setItems={setDg} none={none} setNone={setNone} confirmed={removalConfirmed} setConfirmed={setRemovalConfirmed} inForce={inForce} />
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'change')
    return (
      <CommandDialog {...common} title={w.actions.change} description={w.notes.change} path={`${base}/condition-changes`} body={() => changeBody(ch, ev)}>
        <ConditionFields label={w.fields.from} value={ch.from} onChange={(v) => setCh({ ...ch, from: v })} />
        <ConditionFields label={w.fields.to} value={ch.to} onChange={(v) => setCh({ ...ch, to: v })} />
        <TextField label={w.fields.packs} value={ch.packs} onChange={(v) => setCh({ ...ch, packs: v })} required maxLength={9} />
        <TextField label={w.fields.found} hint={w.fields.foundHint} value={ch.where} onChange={(v) => setCh({ ...ch, where: v })} required maxLength={200} />
        <TextField label={w.fields.execution} hint={w.fields.executionHint} value={ch.execution} onChange={(v) => setCh({ ...ch, execution: v })} maxLength={128} />
        {ch.execution.trim() && <TextField label={w.fields.lineNo} value={ch.line} onChange={(v) => setCh({ ...ch, line: v })} required maxLength={4} />}
        <EvidenceFields value={ev} onChange={setEv} />
      </CommandDialog>
    );
  if (dialog === 'complete')
    return (
      <CommandDialog {...common} title={w.actions.complete} description={w.notes.complete} path={`${base}/complete`} body={() => ({})}>
        <p>{w.notes.completeWhat(lot.received_packs ?? 0, lot.expected_packs ?? 0)}</p>
      </CommandDialog>
    );
  if (dialog === 'close')
    return (
      <CommandDialog {...common} title={w.actions.close} description={w.notes.close} path={`${base}/close`} body={() => ({})}>
        <p>{w.notes.closeWhat}</p>
      </CommandDialog>
    );
  if ('review' in dialog)
    return (
      <CommandDialog {...common} title={w.actions.review} description={w.notes.review} path={`${base}/condition-changes/${dialog.review}/review`}
        body={() => reviewBody(confirm === 'true', note)}>
        <SelectField label={w.fields.decision} value={confirm} onChange={setConfirm} options={[{ value: 'true', label: w.fields.confirm }, { value: 'false', label: w.fields.reject }]} />
        <TextField label={w.fields.note} value={note} onChange={setNote} required={confirm === 'false'} maxLength={500} />
      </CommandDialog>
    );
  if ('claim' in dialog)
    return (
      <CommandDialog {...common} title={w.actions.claim} description={w.notes.claim} path={`${base}/condition-changes/${dialog.claim}/claim`}
        body={() => claimBody(decision, reference, note)}>
        <SelectField label={w.fields.decision} value={decision} onChange={setDecision} options={enums.options('phy.claim.decision')} />
        {decision === 'CLAIM' && <TextField label={w.fields.claimRef} value={reference} onChange={setReference} required maxLength={128} />}
        <TextField label={w.fields.note} value={note} onChange={setNote} required={decision === 'NO_CLAIM'} maxLength={500} />
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={w.actions.resolve} description={w.notes.resolve} path={`${base}/discrepancies/${dialog.resolve}/resolve`}
      body={() => resolveBody(resolution, reference, reason)}>
      <SelectField label={w.dCols.resolution} value={resolution} onChange={setResolution} options={enums.options('phy.discrepancy.resolution')} />
      {resolution === 'CLAIM_OPENED' && <TextField label={w.fields.claimRef} value={reference} onChange={setReference} required maxLength={128} />}
      <TextField label={w.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
    </CommandDialog>
  );
}
