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
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, newId, useEntityFilter, usePaged } from '../../components/Lists';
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

/** A container assigned to a movement: its number (ISO 6346), size type and planned load unit; the plate's tare and
 * maximum gross with their source, all three or none. */
export function assignBody(f: { visit: string; unit: string; number: string; sizeType: string; tare: string; maxGross: string; plate: string }, movement: string): Record<string, unknown> | string {
  const m = missing([[k.fields.visit, f.visit], [k.cols.unit, f.unit], [k.cols.container, f.number], [k.cols.sizeType, f.sizeType]]);
  if (m) return m;
  if (!validContainer(f.number)) return zhCN.errors.SEA_INVALID_CONTAINER;
  if (!/^[0-9A-Z]{2}[A-Z][0-9A-Z]$/.test(f.sizeType.trim().toUpperCase())) return k.fields.sizeTypeWrong;
  const plate = [f.tare.trim(), f.maxGross.trim(), f.plate].filter(Boolean).length;
  if (plate !== 0 && plate !== 3) return k.fields.plateAllOrNone;
  if (plate === 3 && (!/^\d{1,6}$/.test(f.tare.trim()) || !/^\d{1,6}$/.test(f.maxGross.trim()) || Number(f.maxGross) <= Number(f.tare) || Number(f.tare) < 1)) return k.fields.plateWrong;
  return {
    visit_id: f.visit.trim(), movement_id: movement, load_unit_no: Number(f.unit), container_number: f.number.trim().toUpperCase(), size_type: f.sizeType.trim().toUpperCase(),
    ...(plate === 3 ? { tare_kg: Number(f.tare), max_gross_kg: Number(f.maxGross), plate_source: f.plate } : {}),
  };
}

export function AssignContainerDialog({ movement, onClose, onDone }: { movement: OceanMovement; onClose: () => void; onDone: () => void }) {
  const consol = useQuery({ queryKey: ['consolidation', movement.consolidation_id],
    queryFn: ({ signal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(movement.consolidation_id)}`, signal) });
  const units = (consol.data?.data.load_units ?? []).filter((u) => !u.removed_at);
  const [f, setF] = useState({ visit: newId('CV'), unit: '', number: '', sizeType: '', tare: '', maxGross: '', plate: '' });
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={k.actions.assign} description={k.notes.assign} path="/v1/container-visits" subject={movement.movement_id}
      body={() => assignBody(f, movement.movement_id)} onDone={onDone}>
      <TextField label={k.fields.visit} value={f.visit} onChange={(v) => setF({ ...f, visit: v })} required maxLength={128} />
      <SelectField label={k.cols.unit} value={f.unit} onChange={(v) => setF({ ...f, unit: v, sizeType: units.find((u) => String(u.unit_no) === v)?.type_code ?? f.sizeType })}
        empty={k.fields.noUnit} options={units.map((u) => ({ value: String(u.unit_no), label: `${u.unit_no} · ${u.type_code ?? ''}` }))} />
      <TextField label={k.cols.container} hint={k.fields.containerHint} value={f.number} onChange={(v) => setF({ ...f, number: v.toUpperCase() })} required maxLength={11} />
      <TextField label={k.cols.sizeType} hint={k.fields.sizeTypeHint} value={f.sizeType} onChange={(v) => setF({ ...f, sizeType: v.toUpperCase() })} required maxLength={4} />
      <TextField label={k.fields.tare} value={f.tare} onChange={(v) => setF({ ...f, tare: v })} maxLength={6} />
      <TextField label={k.fields.maxGross} value={f.maxGross} onChange={(v) => setF({ ...f, maxGross: v })} maxLength={6} />
      <SelectField label={k.fields.plate} value={f.plate} onChange={(v) => setF({ ...f, plate: v })} empty={k.fields.noPlate}
        options={[{ value: 'CSC_PLATE', label: k.fields.cscPlate }, { value: 'CARRIER', label: k.fields.carrierPlate }]} />
    </CommandDialog>
  );
}

// --- one visit ---

type VisitDialog = null | 'release' | 'roll' | 'conflict';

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
            [k.fields.plate, v.plate_source ? `${v.tare_kg} / ${v.max_gross_kg} kg · ${v.plate_source}` : <Unset />],
            [k.cols.seal, v.seal_number ? `${v.seal_number} · ${enums.name('sea.seal.kind', v.seal_party)}` : <Unset />],
            [k.facts.vgm, v.vgm_assertions.length ? (() => { const last = v.vgm_assertions[0]!; /* SEA lists them newest first (V2.183's review, M2) */ return `${last.mass_grams / 1000} kg · ${enums.name('sea.vgm.method', last.method)}${last.response ? ` · ${enums.name('sea.vgm.response', last.response)}` : ''}`; })() : <Unset />],
            [k.cols.stuffed, v.stuffed_at ? <DateTime key="st" at={v.stuffed_at} /> : <Unset />],
            [k.facts.difference, v.difference_reason || <Unset />],
            [k.facts.released, v.released_at ? <span key="r"><DateTime at={v.released_at} /> · {v.release_reason}</span> : <Unset />],
            [k.facts.assigned, <span key="a"><DateTime at={v.assigned_at} /> · {v.assigned_by}</span>],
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
          <SelectField label={k.fields.toMovement} value={to} onChange={setTo} empty={k.fields.noOtherMovement} options={otherMovements.map((m) => ({ value: m, label: m }))} />
          <ReasonField value={reason} onChange={setReason} />
        </CommandDialog>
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
