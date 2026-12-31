import { useMemo, useState } from 'react';
import { useSettled } from '../../components/useSettled';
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
import { DateTimeField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { serverNow } from '../../api/clock';
import { who } from '../../api/people';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, localInstant, localValue, newId, useEntityFilter, usePaged } from '../../components/Lists';
import type { OceanMovement } from './sea';

// 箱 (验收标准_阶段11_界面.md 十四 9; F5): the container visits of the tenant, one visit's container, seals, VGM and
// events read only; a container assigned to a movement's planned load unit, released, rolled to another movement of its
// consolidation, a carrier's loading conflict accepted. Stuffing, sealing and the VGM are entered in the warehouse's
// version (V2.184).

const k = zhCN.containers;
const enc = encodeURIComponent;
type Summary = components['schemas']['sea.ContainerVisitSummary'];
type Consolidation = components['schemas']['phy.Consolidation'];

/** A container visit as SEA's GET /v1/container-visits/{visit} writes it. */
export interface Visit {
  visit_id: string;
  revision: number;
  movement_id: string;
  consolidation_id: string;
  load_unit_no: number;
  container_number: string;
  size_type: string;
  tare_kg?: number;
  max_gross_kg?: number;
  plate_source?: string;
  status: string;
  seal_number?: string;
  seal_party?: string;
  seals: { seal_no: number; number: string; party: string; applied_at: string; source: string }[];
  vgm_assertions: { version: number; mass_grams: number; method: string; responsible_party_id: string; submitted_at: string; response?: string; responded_at?: string }[];
  events: { event_no: number; kind: string; location: string; happened_at: string; source: string; reference: string }[];
  /** the corrections of the plate, latest first (V2.198); without a from when no plate was recorded before */
  plate_corrections: { correction_no: number; from_tare_kg?: number; from_max_gross_kg?: number; from_source?: string; to_tare_kg: number; to_max_gross_kg: number; to_source: string; reason: string; recorded_by: string; recorded_at: string }[];
  /** the carrier's reports of a loading found wrong, latest first: each counts as no loading (V2.202) */
  conflict_releases: { release_no: number; movement_id: string; fact_no: number; phy_seal: string; phy_sealed_at: string; reason: string; recorded_by: string; recorded_at: string }[];
  difference_reason?: string;
  stuffed_at?: string;
  release_reason?: string;
  released_at?: string;
  assigned_by: string;
  assigned_at: string;
}

export function visitTone(status?: string): 'neutral' | 'info' | 'warning' {
  return status === 'RELEASED' ? 'neutral' : status === 'LOADED' || status === 'GATED_IN' ? 'info' : 'warning';
}

/** The ISO 6346 check digit of a container number's first ten characters. */
export function containerCheckDigit(first10: string): number | null {
  if (!/^[A-Z]{3}[UJZ]\d{6}$/.test(first10)) return null;
  const letter = (c: string) => { const v = c.charCodeAt(0) - 55; return v + Math.floor((v - 1) / 10); }; // A=10, skipping 11, 22, 33
  let sum = 0;
  for (let i = 0; i < 10; i++) {
    const ch = first10[i]!;
    sum += (/\d/.test(ch) ? Number(ch) : letter(ch)) * 2 ** i;
  }
  return (sum % 11) % 10;
}
export function validContainer(number: string): boolean {
  const n = number.trim().toUpperCase();
  return n.length === 11 && containerCheckDigit(n.slice(0, 10)) === Number(n[10]);
}

export interface VisitsSearch {
  status?: string;
  entity?: string;
  movement?: string;
  container?: string;
}

export function visitsParams(q: VisitsSearch, entity: string): Record<string, string> {
  return { status: q.status ?? '', legal_entity_id: entity, movement_id: (q.movement ?? '').trim(), container_starts_with: (q.container ?? '').trim().toUpperCase() };
}

export function ContainerVisitsPage() {
  const search = useSearch({ strict: false }) as VisitsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const entity = useEntityFilter(search.entity);
  const [typed, setTyped] = useState({ movement: search.movement ?? '', container: search.container ?? '' });
  const list = usePaged<Summary>('container-visits', '/v1/container-visit-summaries', visitsParams(search, entity.value));
  const set = (patch: Partial<VisitsSearch>) => void navigate({ to: '/container-visits', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<Summary>[]>(
    () => [
      { id: 'container', header: k.cols.container, accessorFn: (r) => r.container_number ?? '', cell: (x) => <Link to="/container-visits/$id" params={{ id: x.row.original.visit_id ?? '' }} className="text-idpxyz-accent underline font-mono">{x.row.original.container_number}</Link> },
      { id: 'sizeType', header: k.cols.sizeType, accessorFn: (r) => r.size_type ?? '' },
      { id: 'status', header: k.cols.status, accessorFn: (r) => enums.name('sea.visit.status', r.status), cell: (x) => <Tag tone={visitTone(x.row.original.status)}>{enums.name('sea.visit.status', x.row.original.status)}</Tag> },
      { id: 'movement', header: k.cols.movement, accessorFn: (r) => r.movement_id ?? '', cell: (x) => <Link to="/ocean-movements/$id" params={{ id: x.row.original.movement_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.movement_id}</Link> },
      { id: 'unit', header: k.cols.unit, accessorFn: (r) => r.load_unit_no ?? 0, sortFn: 'basic' },
      { id: 'consolidation', header: k.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '' },
      { id: 'stuffed', header: k.cols.stuffed, accessorFn: (r) => r.stuffed_at ?? '', cell: (x) => (x.row.original.stuffed_at ? <DateTime at={x.row.original.stuffed_at} /> : <Unset />) },
      { id: 'visit', header: k.cols.visit, accessorFn: (r) => r.visit_id ?? '' },
      { id: 'created', header: k.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={k.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterText label={k.cols.container} value={typed.container} onChange={(v) => setTyped((t) => ({ ...t, container: v }))} />
          <FilterSelect label={k.cols.status} value={search.status ?? ''} onChange={(v) => set({ status: v })} options={enums.options('sea.visit.status')} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={k.cols.movement} value={typed.movement} onChange={(v) => setTyped((t) => ({ ...t, movement: v }))} />
        </FilterForm>
      }>
      <p className="text-[13px] text-idpxyz-textMuted">{k.listNote}</p>
      <DataTable caption={k.title} columns={columns} rows={list.rows} rowKey={(r) => r.visit_id ?? ''} more={list.more} widthsKey="container-visits"
        csv={{ name: `${k.title}.csv`, header: visitsCSVHeader, cells: visitsCSVCells }} />
    </ListLayout>
  );
}

export const visitsCSVHeader = [k.cols.container, k.cols.sizeType, k.cols.status, k.cols.movement, k.cols.unit, k.cols.consolidation, k.cols.stuffed, k.cols.visit, k.cols.created];
export function visitsCSVCells(r: Summary): unknown[] {
  return [r.container_number, r.size_type, r.status, r.movement_id, r.load_unit_no, r.consolidation_id, r.stuffed_at, r.visit_id, r.created_at];
}

/** A movement's containers, as its page shows them. */
export function VisitsTable({ visits }: { visits: Visit[] }) {
  const enums = useEnums();
  return (
    <DataTable caption={k.title} rows={visits} rowKey={(v) => v.visit_id}
      columns={[
        { id: 'container', header: k.cols.container, accessorFn: (v) => v.container_number, cell: (c) => <Link to="/container-visits/$id" params={{ id: c.row.original.visit_id }} className="text-idpxyz-accent underline font-mono">{c.row.original.container_number}</Link> },
        { id: 'sizeType', header: k.cols.sizeType, accessorFn: (v) => v.size_type },
        { id: 'unit', header: k.cols.unit, accessorFn: (v) => v.load_unit_no, sortFn: 'basic' },
        { id: 'status', header: k.cols.status, accessorFn: (v) => enums.name('sea.visit.status', v.status) },
        { id: 'seal', header: k.cols.seal, accessorFn: (v) => v.seal_number ?? '', cell: (c) => c.row.original.seal_number || <Unset /> },
      ]} />
  );
}

const plateSources = [{ value: 'CSC_PLATE', label: k.fields.cscPlate }, { value: 'CARRIER', label: k.fields.carrierPlate }];
function plateText(tare?: number, maxGross?: number, source?: string): string {
  return source ? k.plateText(tare ?? 0, maxGross ?? 0, plateSources.find((s) => s.value === source)?.label ?? source) : '';
}
/** The plate's three values right: whole kilograms, the maximum gross over the tare. */
function plateRight(f: { tare: string; maxGross: string }): boolean {
  return /^\d{1,6}$/.test(f.tare.trim()) && /^\d{1,6}$/.test(f.maxGross.trim()) && Number(f.tare) > 0 && Number(f.maxGross) > Number(f.tare);
}

/** A container's plate corrected, or recorded when it was not (V2.198): all three values and a reason; not what is recorded already. */
export function plateBody(f: { tare: string; maxGross: string; plate: string; reason: string }, now: Pick<Visit, 'tare_kg' | 'max_gross_kg' | 'plate_source'>): Record<string, unknown> | string {
  const m = missing([[k.fields.tare, f.tare], [k.fields.maxGross, f.maxGross], [k.fields.plate, f.plate]]);
  if (m) return m;
  if (!plateRight(f)) return k.fields.plateWrong;
  if (Number(f.tare) === now.tare_kg && Number(f.maxGross) === now.max_gross_kg && f.plate === now.plate_source) return k.fields.plateSame;
  return reasonProblem(f.reason) ?? { tare_kg: Number(f.tare), max_gross_kg: Number(f.maxGross), plate_source: f.plate, reason: f.reason.trim() };
}

/** Whether the latest VGM does not fit the plate: below the tare or over the maximum gross, unless the carrier rejected it. */
export function vgmOutsidePlate(v: Pick<Visit, 'tare_kg' | 'max_gross_kg' | 'vgm_assertions'>): boolean {
  const last = v.vgm_assertions[0];
  if (!last || last.response === 'REJECTED') return false;
  return (!!v.tare_kg && last.mass_grams < v.tare_kg * 1000) || (!!v.max_gross_kg && last.mass_grams > v.max_gross_kg * 1000);
}

/** A container assigned to a movement: its number (ISO 6346), size type and planned load unit; the plate's tare and
 * maximum gross with their source, all three or none. */
export function assignBody(f: { visit: string; unit: string; number: string; sizeType: string; tare: string; maxGross: string; plate: string }, movement: string): Record<string, unknown> | string {
  const m = missing([[k.fields.visit, f.visit], [k.cols.unit, f.unit], [k.cols.container, f.number], [k.cols.sizeType, f.sizeType]]);
  if (m) return m;
  if (!validContainer(f.number)) return zhCN.errors.SEA_INVALID_CONTAINER;
  if (!/^[0-9A-Z]{2}[A-Z][0-9A-Z]$/.test(f.sizeType.trim().toUpperCase())) return k.fields.sizeTypeWrong;
  const plate = [f.tare.trim(), f.maxGross.trim(), f.plate].filter(Boolean).length;
  if (plate !== 0 && plate !== 3) return k.fields.plateAllOrNone;
  if (plate === 3 && !plateRight(f)) return k.fields.plateWrong;
  return {
    visit_id: f.visit.trim(), movement_id: movement, load_unit_no: Number(f.unit), container_number: f.number.trim().toUpperCase(), size_type: f.sizeType.trim().toUpperCase(),
    ...(plate === 3 ? { tare_kg: Number(f.tare), max_gross_kg: Number(f.maxGross), plate_source: f.plate } : {}),
  };
}

export function AssignContainerDialog({ movement, onClose, onDone }: { movement: OceanMovement; onClose: () => void; onDone: () => void }) {
  const consol = useQuery({ queryKey: ['consolidation', movement.consolidation_id],
    queryFn: ({ signal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(movement.consolidation_id)}`, signal) });
  const units = (consol.data?.data.load_units ?? []).filter((u) => u.status === 'PLANNED'); // removed_at comes as the zero time: the status says it
  const [f, setF] = useState({ visit: newId('CV'), unit: '', number: '', sizeType: '', tare: '', maxGross: '', plate: '' });
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={k.actions.assign} description={k.notes.assign} path="/v1/container-visits" subject={movement.movement_id}
      body={() => assignBody(f, movement.movement_id)} onDone={onDone}>
      <TextField label={k.fields.visit} value={f.visit} onChange={(v) => setF({ ...f, visit: v })} required maxLength={128} />
      <SelectField label={k.cols.unit} value={f.unit} onChange={(v) => setF({ ...f, unit: v, sizeType: units.find((u) => String(u.unit_no) === v)?.type_code ?? f.sizeType })}
        none={k.fields.noUnit} options={units.map((u) => ({ value: String(u.unit_no), label: `${u.unit_no} · ${u.type_code ?? ''}` }))} />
      <TextField label={k.cols.container} hint={k.fields.containerHint} value={f.number} onChange={(v) => setF({ ...f, number: v.toUpperCase() })} required maxLength={11} />
      <TextField label={k.cols.sizeType} hint={k.fields.sizeTypeHint} value={f.sizeType} onChange={(v) => setF({ ...f, sizeType: v.toUpperCase() })} required maxLength={4} />
      <TextField label={k.fields.tare} value={f.tare} onChange={(v) => setF({ ...f, tare: v })} maxLength={6} />
      <TextField label={k.fields.maxGross} value={f.maxGross} onChange={(v) => setF({ ...f, maxGross: v })} maxLength={6} />
      <SelectField label={k.fields.plate} value={f.plate} onChange={(v) => setF({ ...f, plate: v })} empty={k.fields.noPlate}
        options={plateSources} />
    </CommandDialog>
  );
}

// --- one visit ---

type VisitDialog = null | 'release' | 'roll' | 'conflict' | 'plate' | 'seal' | 'stuffed' | 'vgm' | 'vgmResponse' | 'event';

export function ContainerVisitPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const visit = useQuery({ queryKey: ['container-visit', id], queryFn: ({ signal }) => getJSON<Visit>(`/v1/container-visits/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<VisitDialog>(null);
  const [reason, setReason] = useState('');
  const [to, setTo] = useState('');
  const others = useQuery({
    queryKey: ['consolidation', visit.data?.data.consolidation_id ?? '', 'ocean-movements'], enabled: dialog === 'roll' && !!visit.data,
    queryFn: ({ signal }) => getJSON<{ items?: { movement_id?: string; state?: string }[] } | { movement_id?: string; state?: string }[]>(
      `/v1/consolidations/${enc(visit.data?.data.consolidation_id ?? '')}/ocean-movements`, signal),
  });
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['container-visit', id] });
    void qc.invalidateQueries({ queryKey: ['container-visits'] });
    void qc.invalidateQueries({ queryKey: ['ocean-movement'] });
  };
  if (visit.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (visit.isError) return <div className="p-4"><ProblemView error={visit.error} onRetry={() => void visit.refetch()} /></div>;
  const v = visit.data.data;
  const released = v.status === 'RELEASED';
  const action = (label: string, perm: string, d: VisitDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => { setReason(''); setTo(''); setDialog(d); }}>{label}</Button> : null;
  const otherMovements = (() => {
    const d = others.data?.data;
    const items = Array.isArray(d) ? d : d?.items ?? [];
    return items.filter((m) => m.movement_id !== v.movement_id && m.state === 'OPEN').map((m) => m.movement_id ?? '');
  })();
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) setDialog(null); }, revision: visit.data.etag, onDone: refresh, onReload: refresh };
  const tabs = [
    {
      id: 'overview', label: k.tabs.overview,
      content: () => (
        <Section title={k.tabs.overview}>
          <Facts rows={[
            [k.cols.status, <Coded key="s" code={v.status} name={enums.name('sea.visit.status', v.status)} />],
            [k.cols.sizeType, v.size_type],
            [k.cols.movement, <Link key="m" to="/ocean-movements/$id" params={{ id: v.movement_id }} className="text-idpxyz-accent underline">{v.movement_id}</Link>],
            [k.cols.consolidation, <Link key="c" to="/consolidations/$id" params={{ id: v.consolidation_id }} className="text-idpxyz-accent underline">{v.consolidation_id}</Link>],
            [k.cols.unit, String(v.load_unit_no)],
            [k.fields.plateNow, plateText(v.tare_kg, v.max_gross_kg, v.plate_source) || <Unset />],
            [k.cols.seal, v.seal_number ? `${v.seal_number} · ${enums.name('sea.seal.kind', v.seal_party)}` : <Unset />],
            [k.facts.vgm, v.vgm_assertions.length ? (() => { const last = v.vgm_assertions[0]!; /* SEA lists them newest first (V2.183's review, M2) */ return `${last.mass_grams / 1000} kg · ${enums.name('sea.vgm.method', last.method)}${last.response ? ` · ${enums.name('sea.vgm.response', last.response)}` : ''}${vgmOutsidePlate(v) ? ` · ${k.facts.vgmOutside}` : ''}`; })() : <Unset />],
            [k.cols.stuffed, v.stuffed_at ? <DateTime key="st" at={v.stuffed_at} /> : <Unset />],
            [k.facts.difference, v.difference_reason || <Unset />],
            [k.facts.released, v.released_at ? <span key="r"><DateTime at={v.released_at} /> · {v.release_reason}</span> : <Unset />],
            [k.facts.assigned, <span key="a"><DateTime at={v.assigned_at} /> · {who(v.assigned_by)}</span>],
          ]} />
        </Section>
      ),
    },
    {
      id: 'events', label: k.tabs.events,
      content: () => (
        <>
          <Section title={k.tabs.events}>
            <DataTable caption={k.tabs.events} rows={v.events} rowKey={(e) => String(e.event_no)}
              columns={[
                { id: 'kind', header: k.evCols.kind, accessorFn: (e) => enums.name('sea.container_event', e.kind) },
                { id: 'location', header: k.evCols.location, accessorFn: (e) => e.location },
                { id: 'happened', header: k.evCols.happened, accessorFn: (e) => e.happened_at, cell: (c) => <DateTime at={c.row.original.happened_at} /> },
                { id: 'source', header: k.evCols.source, accessorFn: (e) => `${e.source} · ${e.reference}` },
              ]} />
          </Section>
          <Section title={k.seals}>
            <DataTable caption={k.seals} rows={v.seals} rowKey={(x) => String(x.seal_no)}
              columns={[
                { id: 'number', header: k.cols.seal, accessorFn: (x) => x.number },
                { id: 'party', header: k.sealCols.party, accessorFn: (x) => enums.name('sea.seal.kind', x.party) },
                { id: 'applied', header: k.sealCols.applied, accessorFn: (x) => x.applied_at, cell: (c) => <DateTime at={c.row.original.applied_at} /> },
              ]} />
          </Section>
          {v.plate_corrections.length > 0 && (
            <Section title={k.plates}>
              <DataTable caption={k.plates} rows={v.plate_corrections} rowKey={(x) => String(x.correction_no)}
                columns={[
                  { id: 'from', header: k.plateCols.from, accessorFn: (x) => plateText(x.from_tare_kg, x.from_max_gross_kg, x.from_source), cell: (c) => plateText(c.row.original.from_tare_kg, c.row.original.from_max_gross_kg, c.row.original.from_source) || <Unset /> },
                  { id: 'to', header: k.plateCols.to, accessorFn: (x) => plateText(x.to_tare_kg, x.to_max_gross_kg, x.to_source) },
                  { id: 'reason', header: k.plateCols.reason, accessorFn: (x) => x.reason },
                  { id: 'by', header: k.plateCols.by, accessorFn: (x) => who(x.recorded_by) },
                  { id: 'at', header: k.plateCols.at, accessorFn: (x) => x.recorded_at, cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
                ]} />
            </Section>
          )}
          {v.conflict_releases.length > 0 && (
            <Section title={k.notLoaded}>
              <DataTable caption={k.notLoaded} rows={v.conflict_releases} rowKey={(x) => String(x.release_no)}
                columns={[
                  { id: 'report', header: k.notLoadedCols.report, accessorFn: (x) => `${x.movement_id} ${x.fact_no}`,
                    cell: (c) => <Link to="/ocean-movements/$id" params={{ id: c.row.original.movement_id }} search={{ tab: 'facts' } as Record<string, unknown>} className="text-idpxyz-accent underline">{k.notLoadedReport(c.row.original.movement_id, c.row.original.fact_no)}</Link> },
                  { id: 'seal', header: k.notLoadedCols.seal, accessorFn: (x) => x.phy_seal },
                  { id: 'sealed', header: k.notLoadedCols.sealed, accessorFn: (x) => x.phy_sealed_at, cell: (c) => <DateTime at={c.row.original.phy_sealed_at} /> },
                  { id: 'reason', header: k.notLoadedCols.reason, accessorFn: (x) => x.reason },
                  { id: 'by', header: k.notLoadedCols.by, accessorFn: (x) => who(x.recorded_by) },
                  { id: 'at', header: k.notLoadedCols.at, accessorFn: (x) => x.recorded_at, cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
                ]} />
            </Section>
          )}
        </>
      ),
    },
  ];
  return (
    <>
      <DetailPage back={{ to: '/container-visits', label: k.title }} title={v.container_number} subtitle={`${v.size_type} · ${v.movement_id}`}
        status={<Tag tone={visitTone(v.status)}>{enums.name('sea.visit.status', v.status)}</Tag>}
        actions={[
          // SEA releases an empty container only, and rolls a sealed one not yet on board
          action(k.actions.release, 'sea:ReleaseContainer', 'release', v.status === 'ASSIGNED'),
          action(k.actions.roll, 'sea:RollContainerToMovement', 'roll', ['STUFFED', 'VGM_SUBMITTED', 'GATED_IN'].includes(v.status)),
          action(k.actions.conflict, 'sea:AcceptCarrierLoadingConflict', 'conflict', !released),
          action(v.plate_source ? k.actions.plate : k.actions.plateAdd, 'sea:CorrectContainerPlate', 'plate', !released), // V2.198
          // V2.185: the container's own steps (十六 8)
          action(k.actions.seal, 'sea:RecordContainerSeal', 'seal', !released), // a customs seal after gate-in too (V2.185's review, L6)
          action(k.actions.stuffed, 'sea:RecordStuffingDone', 'stuffed', v.status === 'ASSIGNED'),
          action(k.actions.vgm, 'sea:AssertVgm', 'vgm', v.status === 'STUFFED' || v.status === 'VGM_SUBMITTED'),
          action(k.actions.vgmResponse, 'sea:RecordVgmResponse', 'vgmResponse', v.vgm_assertions.length > 0 && !v.vgm_assertions[0]?.response),
          action(k.actions.event, 'sea:RecordContainerEvent', 'event', !released),
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : tabs[0]?.id}
        onTab={(t) => void navigate({ to: '/container-visits/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true })} />
      {dialog === 'release' && (
        <CommandDialog {...common} title={k.actions.release} description={k.notes.release} path={`/v1/container-visits/${enc(id)}/release`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      )}
      {dialog === 'roll' && (
        <CommandDialog {...common} title={k.actions.roll} description={k.notes.roll} path={`/v1/container-visits/${enc(id)}/roll`}
          body={() => missing([[k.fields.toMovement, to]]) ?? reasonProblem(reason) ?? { to_movement_id: to, reason: reason.trim() }}>
          <SelectField label={k.fields.toMovement} value={to} onChange={setTo} none={k.fields.noOtherMovement} options={otherMovements.map((m) => ({ value: m, label: m }))} />
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      )}
      {dialog === 'plate' && <PlateDialog visit={v} {...common} />}
      {(dialog === 'seal' || dialog === 'stuffed' || dialog === 'vgm' || dialog === 'vgmResponse' || dialog === 'event') && (
        <VisitSteps key={dialog} visit={v} revision={visit.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
      )}
      {dialog === 'conflict' && (
        <CommandDialog {...common} title={k.actions.conflict} description={k.notes.conflict} path={`/v1/container-visits/${enc(id)}/accept-carrier-conflict`}
          body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
      )}
    </>
  );
}

/** The plate corrected, or recorded (V2.198). */
export function PlateDialog({ visit, ...common }: { visit: Visit; open: boolean; onOpenChange: (o: boolean) => void; revision: string | null; onDone: () => void; onReload: () => void }) {
  // only what the person changed is kept: after "重新读取" the other fields follow the plate now recorded, which somebody
  // else may have corrected meanwhile
  const [edits, setEdits] = useState<{ tare?: string; maxGross?: string; plate?: string }>({});
  const [reason, setReason] = useState('');
  const recorded = { tare: visit.tare_kg ? String(visit.tare_kg) : '', maxGross: visit.max_gross_kg ? String(visit.max_gross_kg) : '', plate: visit.plate_source ?? '' };
  const f = { ...recorded, ...edits, reason };
  const now = plateText(visit.tare_kg, visit.max_gross_kg, visit.plate_source);
  return (
    <CommandDialog {...common} title={now ? k.actions.plate : k.actions.plateAdd} description={now ? `${k.notes.plateNow(now)}${k.notes.plate}` : k.notes.plate}
      path={`/v1/container-visits/${enc(visit.visit_id)}/correct-plate`} body={() => plateBody(f, visit)}>
      <TextField label={k.fields.tare} value={f.tare} onChange={(v) => setEdits({ ...edits, tare: v })} required maxLength={6} />
      <TextField label={k.fields.maxGross} value={f.maxGross} onChange={(v) => setEdits({ ...edits, maxGross: v })} required maxLength={6} />
      <SelectField label={k.fields.plate} value={f.plate} onChange={(v) => setEdits({ ...edits, plate: v })} empty={now ? undefined : zhCN.choose} options={plateSources} />
      <ReasonField value={reason} onChange={setReason} />
    </CommandDialog>
  );
}

/** A seal applied: its number, the party that applied it, when, and the source of the record. */
export function sealBody(f: { number: string; party: string; at: string; source: string }): Record<string, unknown> | string {
  const m = missing([[k.cols.seal, f.number], [k.steps.source, f.source]]);
  if (m) return m;
  const at = localInstant(f.at);
  if (!at) return k.steps.timeWrong;
  return { number: f.number.trim().toUpperCase(), party: f.party, applied_at: at, source: f.source.trim() };
}

/** A VGM asserted: the mass in kilograms, the method, the responsible party at its revision, when it was determined, the
 * signatory, a late reason when after the cut-off. */
export function vgmBody(f: { kg: string; method: string; party: string; at: string; signatory: string; late: string }, revisionOf: (party: string) => number | undefined): Record<string, unknown> | string {
  if (!/^\d{1,6}$/.test(f.kg.trim()) || Number(f.kg) < 1) return k.steps.kgWrong;
  const m = missing([[k.steps.party, f.party], [k.steps.signatory, f.signatory]]);
  if (m) return m;
  const revision = revisionOf(f.party);
  if (!revision) return k.steps.partyUnknown;
  const at = localInstant(f.at);
  if (!at) return k.steps.timeWrong;
  return { mass: { unit: 'KGM', amount: Number(f.kg) }, method: f.method, responsible_party_id: f.party, responsible_party_revision: revision, determined_at: at,
    signatory: f.signatory.trim(), ...(f.late.trim() ? { late_reason: f.late.trim() } : {}) };
}

/** A container event: its kind, where (a UN/LOCODE), when, its source and reference. */
export function eventBody(f: { kind: string; location: string; at: string; source: string; reference: string }): Record<string, unknown> | string {
  const m = missing([[k.evCols.kind, f.kind], [k.steps.source, f.source], [k.steps.reference, f.reference]]);
  if (m) return m;
  if (!/^[A-Z]{2}[A-Z2-9]{3}$/.test(f.location.trim().toUpperCase())) return zhCN.receiving.fields.locationWrong;
  const at = localInstant(f.at);
  if (!at) return k.steps.timeWrong;
  return { kind: f.kind, location: f.location.trim().toUpperCase(), happened_at: at, source: f.source.trim(), reference: f.reference.trim() };
}

function VisitSteps({ visit, revision, dialog, close, done }: { visit: Visit; revision: string | null; dialog: 'seal' | 'stuffed' | 'vgm' | 'vgmResponse' | 'event'; close: () => void; done: () => void }) {
  const enums = useEnums();
  const base = `/v1/container-visits/${enc(visit.visit_id)}`;
  const now = localValue(serverNow());
  const [seal, setSeal] = useState({ number: '', party: 'SHIPPER', at: now, source: '' });
  const [diff, setDiff] = useState('');
  const [vgm, setVgm] = useState({ kg: '', method: 'METHOD_1', party: '', at: now, signatory: '', late: '' });
  const [resp, setResp] = useState({ response: 'ACCEPTED', source: '' });
  const [ev, setEv] = useState({ kind: 'GATE_IN_TERMINAL', location: '', at: now, source: '', reference: '' });
  // the responsible party typed and read for its revision, among all the tenant's parties (V2.185's review, L6)
  // asked once the id settles, not at each keystroke (V2.185's recheck, N5)
  const partyId = useSettled(vgm.party.trim());
  const party = useQuery({ queryKey: ['party', partyId, 'revision'], enabled: dialog === 'vgm' && partyId.length > 1, retry: false,
    queryFn: ({ signal }) => getJSON<{ party_id?: string; legal_name?: string; revision?: number }>(`/v1/parties/${enc(partyId)}`, signal) });
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  switch (dialog) {
    case 'seal':
      return (
        <CommandDialog {...common} title={k.actions.seal} description={k.notes.seal} path={`${base}/seals`} body={() => sealBody(seal)}>
          <TextField label={k.cols.seal} value={seal.number} onChange={(v) => setSeal({ ...seal, number: v })} required maxLength={35} />
          <SelectField label={k.sealCols.party} value={seal.party} onChange={(v) => setSeal({ ...seal, party: v })} options={enums.options('sea.seal.kind')} />
          <DateTimeField label={k.sealCols.applied} value={seal.at} onChange={(v) => setSeal({ ...seal, at: v })} />
          <TextField label={k.steps.source} hint={k.steps.sourceHint} value={seal.source} onChange={(v) => setSeal({ ...seal, source: v })} required maxLength={64} />
        </CommandDialog>
      );
    case 'stuffed':
      return (
        <CommandDialog {...common} title={k.actions.stuffed} description={k.notes.stuffed} path={`${base}/stuffing-done`} body={() => ({ difference_reason: diff.trim() })}>
          <TextField label={k.steps.difference} hint={k.steps.differenceHint} value={diff} onChange={setDiff} maxLength={500} />
        </CommandDialog>
      );
    case 'vgm':
      return (
        <CommandDialog {...common} title={k.actions.vgm} description={k.notes.vgm} path={`${base}/vgm-assertions`}
          // the party still being looked up is said so, not called unknown (V2.185's recheck, N6)
          body={() => (partyId !== vgm.party.trim() || party.isFetching ? k.steps.partyLooking
            : vgmBody({ ...vgm, party: vgm.party.trim() }, (id) => (party.data?.data.party_id === id ? party.data?.data.revision : undefined)))}>
          <TextField label={k.steps.kg} value={vgm.kg} onChange={(v) => setVgm({ ...vgm, kg: v })} required maxLength={6} />
          <SelectField label={k.steps.method} value={vgm.method} onChange={(v) => setVgm({ ...vgm, method: v })} options={enums.options('sea.vgm.method')} />
          <TextField label={k.steps.party} hint={party.data ? zhCN.withNote(party.data.data.legal_name ?? '', party.data.data.party_id ?? '') : k.steps.partyHint} value={vgm.party} onChange={(v) => setVgm({ ...vgm, party: v })} required maxLength={128} />
          <DateTimeField label={k.steps.determined} value={vgm.at} onChange={(v) => setVgm({ ...vgm, at: v })} />
          <TextField label={k.steps.signatory} hint={k.steps.signatoryHint} value={vgm.signatory} onChange={(v) => setVgm({ ...vgm, signatory: v })} required maxLength={128} />
          <TextField label={k.steps.late} hint={k.steps.lateHint} value={vgm.late} onChange={(v) => setVgm({ ...vgm, late: v })} maxLength={500} />
        </CommandDialog>
      );
    case 'vgmResponse':
      return (
        <CommandDialog {...common} title={k.actions.vgmResponse} description={k.notes.vgmResponse} path={`${base}/vgm-response`}
          body={() => missing([[k.steps.source, resp.source]]) ?? { response: resp.response, source: resp.source.trim() }}>
          <SelectField label={k.steps.response} value={resp.response} onChange={(v) => setResp({ ...resp, response: v })} options={enums.options('sea.vgm.response')} />
          <TextField label={k.steps.source} hint={k.steps.sourceHint} value={resp.source} onChange={(v) => setResp({ ...resp, source: v })} required maxLength={64} />
        </CommandDialog>
      );
    case 'event':
      return (
        <CommandDialog {...common} title={k.actions.event} description={k.notes.event} path={`${base}/events`} body={() => eventBody(ev)}>
          <SelectField label={k.evCols.kind} value={ev.kind} onChange={(v) => setEv({ ...ev, kind: v })} options={enums.options('sea.container_event').filter((o) => o.value !== 'STUFFED' && o.value !== 'ROLLED')} />
          <TextField label={k.evCols.location} hint={zhCN.receiving.fields.locationHint} value={ev.location} onChange={(v) => setEv({ ...ev, location: v })} required maxLength={5} />
          <DateTimeField label={k.evCols.happened} value={ev.at} onChange={(v) => setEv({ ...ev, at: v })} />
          <TextField label={k.steps.source} hint={k.steps.sourceHint} value={ev.source} onChange={(v) => setEv({ ...ev, source: v })} required maxLength={64} />
          <TextField label={k.steps.reference} value={ev.reference} onChange={(v) => setEv({ ...ev, reference: v })} required maxLength={128} />
        </CommandDialog>
      );
  }
}
