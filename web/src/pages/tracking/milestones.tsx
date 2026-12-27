import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { serverNow } from '../../api/clock';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { localInstant, localValue, newId } from '../../components/Lists';

// 跟踪 (验收标准_阶段11_界面.md 十八 4–7, 9; F13): a shipment's or a consolidation's milestones in their template's order,
// planned, estimated and actual on one row, the pieces, what a shipment inherits from its consolidation, conflicts and
// every evidence behind each; evidence recorded for the milestones EVT lets a person enter, an operator's evidence
// corrected or retracted with a reason; the operations' facts changed where they are kept.

const t = zhCN.tracking;
const enc = encodeURIComponent;
type View = components['schemas']['evt.MilestoneView'];
type Milestone = components['schemas']['evt.Milestone'];
type Evidence = components['schemas']['evt.Evidence'];
export type SubjectKind = 'SHIPMENT' | 'CONSOLIDATION';

/** A dialog's key, so that each opens fresh. */
const dialogKey = (x: unknown): string => (x === null ? '' : typeof x === 'string' ? x : JSON.stringify(x));

export function milestoneTone(status?: string): 'neutral' | 'info' | 'warning' | 'danger' {
  return status === 'ACHIEVED' ? 'info' : status === 'PARTIALLY_ACHIEVED' || status === 'ESTIMATED' ? 'warning' : 'neutral';
}

/** The carrier's own reports among the evidence (十八 8): PHY's carrier evidence, a house's departure or arrival PHY
 * derives from it ("execution X on MU587/02DEC"; V2.187's review, L2) and SEA's carrier facts. */
export function isCarrierReport(e: { origin?: string; source?: string; reference?: string }): boolean {
  const ref = e.reference ?? '';
  return e.origin === 'CONTEXT' && ((e.source === 'PHY' && (/carrier evidence/.test(ref) || /^execution \S+ on \S+/.test(ref))) || (e.source === 'SEA' && /carrier fact/.test(ref)));
}

/** A page and its tab. */
export interface Where {
  to: string;
  search?: Record<string, string>;
}

/** Where an operation's fact is kept, read from the reference EVT's sources give it (bootstrap/evt_sources.go; V2.187's
 * review, M2): an execution, a lot's receipt or screening, a consolidation's membership, a movement's carrier fact or
 * master bill, a container's events, a booking, a shipment's plan, an issued house document; null for what no page shows
 * yet. Ids are encoded into the path. */
export function whereOf(e: { origin?: string; source?: string; reference?: string }, shipmentId = ''): Where | null {
  if (e.origin !== 'CONTEXT') return null;
  const ref = e.reference ?? '';
  let m: RegExpExecArray | null;
  switch (e.source) {
    case 'PHY':
      if ((m = /^execution (\S+)/.exec(ref))) return { to: `/load-executions/${enc(m[1]!)}`, ...(/carrier evidence/.test(ref) ? { search: { tab: 'carrier' } } : {}) };
      if ((m = /^lot (\S+)/.exec(ref))) return { to: `/cargo-lots/${enc(m[1]!)}` };
      if ((m = /^membership entry \d+ in (\S+)/.exec(ref))) return { to: `/consolidations/${enc(m[1]!)}` };
      return null;
    case 'SEA':
      if ((m = /^movement (\S+) master bill/.exec(ref))) return { to: `/ocean-movements/${enc(m[1]!)}`, search: { tab: 'bills' } };
      if ((m = /^movement (\S+)/.exec(ref))) return { to: `/ocean-movements/${enc(m[1]!)}`, search: { tab: 'facts' } };
      if ((m = /^container (\S+)/.exec(ref))) return { to: '/container-visits', search: { container: m[1] } };
      return null;
    case 'BOOK':
    case 'AIR':
      if ((m = /^booking (\S+)/.exec(ref))) return { to: `/bookings/${enc(m[1]!)}` };
      return null;
    case 'FUL':
      return /^plan \d+ confirmed/.test(ref) && shipmentId ? { to: `/shipments/${enc(shipmentId)}` } : null;
    case 'DOC':
      // the issued house document, found on the documents desk by its number (V2.187's recheck, N3)
      if ((m = /^(?:HAWB|MAWB|HBL|HOUSE_SEA_WAYBILL) (\S+) version \d+/.exec(ref))) return { to: '/documents', search: { number: m[1]! } };
      return null;
  }
  return null;
}

/** What an operator may still change: their own kind of evidence, not superseded nor retracted. */
export const correctable = (e: Evidence) => e.origin === 'OPERATOR' && !e.superseded_by && !e.retracted && !!e.evidence_id;

export interface EvidenceForm {
  id: string;
  classifier: string;
  at: string; // China time, datetime-local
  source: string;
  reference: string;
  transport: string;
  location: string;
  pieces: string;
  total: string;
  note: string;
}

export const newEvidenceForm = (): EvidenceForm => ({ id: newId('EV'), classifier: 'ACTUAL', at: localValue(serverNow()), source: '', reference: '', transport: '', location: '', pieces: '', total: '', note: '' });

/** The fields both a new evidence and a correction carry (EVT: a document's source and reference, pieces and total both
 * or neither, 0 < pieces <= total). */
function factOf(f: EvidenceForm): Record<string, unknown> | string {
  const m = missing([[t.fields.at, f.at], [t.fields.source, f.source], [t.fields.reference, f.reference]]);
  if (m) return m;
  const at = localInstant(f.at);
  if (!at) return zhCN.command.notADate(t.fields.at);
  const p = f.pieces.trim();
  const total = f.total.trim();
  if ((p === '') !== (total === '') || (p !== '' && (!/^\d{1,9}$/.test(p) || !/^\d{1,9}$/.test(total) || Number(p) < 1 || Number(p) > Number(total)))) return t.fields.piecesWrong;
  if ([...f.note].length > 1000) return zhCN.command.tooLong(t.fields.note, 1000);
  return {
    event_at: at, document: { source: f.source.trim(), reference: f.reference.trim() },
    ...(f.transport.trim() ? { transport: f.transport.trim() } : {}), ...(f.location.trim() ? { location: f.location.trim() } : {}),
    ...(p ? { pieces: Number(p), total_pieces: Number(total) } : {}), ...(f.note.trim() ? { note: f.note.trim() } : {}),
  };
}

/** A new evidence of a milestone of a subject. */
export function evidenceBody(kind: SubjectKind, id: string, code: string, f: EvidenceForm): Record<string, unknown> | string {
  if (!f.id.trim()) return zhCN.command.required(t.fields.id);
  const fact = factOf(f);
  if (typeof fact === 'string') return fact;
  return { evidence_id: f.id.trim(), subject_kind: kind, subject_id: id, code, classifier: f.classifier, ...fact };
}

/** A correction (a new evidence in its place, its own id) or, with no form, a retraction; both with a reason. */
export function supersessionBody(reason: string, f: EvidenceForm | null): Record<string, unknown> | string {
  const r = reasonProblem(reason);
  if (r) return r;
  if (!f) return { correction: null, reason: reason.trim() };
  const fact = factOf(f);
  if (typeof fact === 'string') return fact;
  return { new_id: f.id.trim(), correction: fact, reason: reason.trim() };
}

/** The correction's form, from the evidence it replaces. */
export function correctionForm(e: Evidence): EvidenceForm {
  return { id: newId('EV'), classifier: e.classifier ?? 'ACTUAL', at: localValue(e.event_at), source: e.source ?? '', reference: e.reference ?? '', transport: e.transport ?? '',
    location: e.location ?? '', pieces: e.pieces ? String(e.pieces) : '', total: e.total_pieces ? String(e.total_pieces) : '', note: e.note ?? '' };
}

export function milestonesPath(kind: SubjectKind, id: string): string {
  return kind === 'SHIPMENT' ? `/v1/shipments/${enc(id)}/milestones` : `/v1/consolidations/${enc(id)}/milestones`;
}

// --- the desk ---

export function MilestonesPage() {
  const navigate = useNavigate();
  const [shipment, setShipment] = useState('');
  const [consolidation, setConsolidation] = useState('');
  const shipments = useQuery({ queryKey: ['shipments', 'recent'], staleTime: 30_000,
    queryFn: async ({ signal }) => (await getJSON<{ items?: { shipment_id?: string; status?: string; created_at?: string }[] }>('/v1/shipments?limit=10', signal)).data.items ?? [] });
  const consolidations = useQuery({ queryKey: ['consolidations', 'recent'], staleTime: 30_000,
    queryFn: async ({ signal }) => (await getJSON<{ items?: { consolidation_id?: string; mode?: string; state?: string }[] }>('/v1/consolidations?and_closed=true&limit=10', signal)).data.items ?? [] });
  const enums = useEnums();
  const go = (kind: 'shipment' | 'consolidation', id: string) => { if (id.trim()) void navigate({ to: '/milestones/$kind/$id', params: { kind, id: id.trim() } }); };
  return (
    <div className="p-4 flex flex-col gap-4 max-w-4xl">
      <h1 className="text-[20px]">{t.title}</h1>
      <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); go('shipment', shipment); }}>
        <TextField label={t.shipmentNo} value={shipment} onChange={setShipment} maxLength={128} />
        <Button type="submit" variant="outline" className="min-h-11 px-4 text-[15px]">{t.open}</Button>
      </form>
      <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); go('consolidation', consolidation); }}>
        <TextField label={t.consolidationNo} value={consolidation} onChange={setConsolidation} maxLength={128} />
        <Button type="submit" variant="outline" className="min-h-11 px-4 text-[15px]">{t.open}</Button>
      </form>
      <Section title={t.recentShipments}>
        <DataTable caption={t.recentShipments} rows={shipments.data ?? []} rowKey={(r) => r.shipment_id ?? ''}
          columns={[
            { id: 'id', header: t.shipmentNo, accessorFn: (r) => r.shipment_id ?? '', cell: (c) => <Link to="/milestones/$kind/$id" params={{ kind: 'shipment', id: c.row.original.shipment_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.shipment_id}</Link> },
            { id: 'status', header: t.cols.status, accessorFn: (r) => enums.name('ful.shipment.status', r.status) },
          ]} />
      </Section>
      <Section title={t.recentConsolidations}>
        <DataTable caption={t.recentConsolidations} rows={consolidations.data ?? []} rowKey={(r) => r.consolidation_id ?? ''}
          columns={[
            { id: 'id', header: t.consolidationNo, accessorFn: (r) => r.consolidation_id ?? '', cell: (c) => <Link to="/milestones/$kind/$id" params={{ kind: 'consolidation', id: c.row.original.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.consolidation_id}</Link> },
            { id: 'mode', header: zhCN.consolidations.cols.mode, accessorFn: (r) => enums.name('phy.mode', r.mode) },
          ]} />
      </Section>
    </div>
  );
}

export function TimelinePage() {
  const { kind = 'shipment', id = '' } = useParams({ strict: false }) as { kind?: string; id?: string };
  const subject: SubjectKind = kind === 'consolidation' ? 'CONSOLIDATION' : 'SHIPMENT';
  const enums = useEnums();
  const label = enums.name('evt.subject', subject);
  return (
    <DetailPage back={{ to: '/milestones', label: t.title }} title={t.timeline(label, id)}
      tabs={[{ id: 'timeline', label: zhCN.menu.items.milestones, content: () => <Timeline kind={subject} id={id} /> }]} />
  );
}

// a correction or retraction holds the evidence it was opened on: once it succeeds the view drops that evidence, and
// the dialog must still show its answer
type TimelineDialog = null | { record: string } | { correct: Evidence } | { retract: Evidence };

/** A subject's milestones, by group; the evidence of the milestone chosen; record, correct, retract. */
export function Timeline({ kind, id }: { kind: SubjectKind; id: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['milestones', kind, id], queryFn: ({ signal }) => getJSON<View>(milestonesPath(kind, id), signal) });
  const [chosen, setChosen] = useState<string | null>(null);
  const [dialog, setDialog] = useState<TimelineDialog>(null);
  const refresh = () => void qc.invalidateQueries({ queryKey: ['milestones', kind, id] });
  const columns = useMemo<Column<Milestone>[]>(
    () => [
      { id: 'code', header: t.cols.code, accessorFn: (m) => enums.name('evt.milestone', m.code) },
      { id: 'status', header: t.cols.status, accessorFn: (m) => enums.name('evt.status', m.status), cell: (c) => <Tag tone={milestoneTone(c.row.original.status)}>{enums.name('evt.status', c.row.original.status)}</Tag> },
      { id: 'planned', header: t.cols.planned, accessorFn: (m) => m.planned ?? '', cell: (c) => (c.row.original.planned ? <DateTime at={c.row.original.planned} /> : <Unset />) },
      { id: 'estimated', header: t.cols.estimated, accessorFn: (m) => m.estimated ?? '', cell: (c) => (c.row.original.estimated ? <DateTime at={c.row.original.estimated} /> : <Unset />) },
      { id: 'actual', header: t.cols.actual, accessorFn: (m) => m.actual ?? '', cell: (c) => (c.row.original.actual ? <DateTime at={c.row.original.actual} /> : <Unset />) },
      { id: 'pieces', header: t.cols.pieces, accessorFn: (m) => m.pieces ?? 0, cell: (c) => (c.row.original.total_pieces ? t.piecesOf(c.row.original.pieces ?? 0, c.row.original.total_pieces) : '') },
      { id: 'derivation', header: t.cols.derivation, accessorFn: (m) => enums.name('evt.derivation', m.derivation) },
      { id: 'conflict', header: t.cols.conflict, accessorFn: (m) => (m.conflict ? t.conflictYes : ''),
        cell: (c) => (c.row.original.conflict ? <Tag tone="danger">{t.conflictOn(c.row.original.disagreements ?? [])}</Tag> : null) },
      {
        id: 'actions', header: t.cols.actions, enableSorting: false, accessorFn: () => '',
        cell: (c) => (
          <span className="flex flex-wrap gap-1">
            {(c.row.original.evidence ?? []).length > 0 && <Button variant="outline" className="min-h-11 text-[14px]" aria-pressed={chosen === c.row.original.code} onClick={() => setChosen(chosen === c.row.original.code ? null : c.row.original.code ?? null)}>{`${zhCN.evidence.label} ${(c.row.original.evidence ?? []).length}`}</Button>}
            {c.row.original.enterable && allowed('evt:RecordEvidence') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ record: c.row.original.code ?? '' })}>{t.actions.record}</Button>}
          </span>
        ),
      },
    ],
    [enums.ready, chosen, allowed], // eslint-disable-line react-hooks/exhaustive-deps
  );
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.isError) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const v = q.data.data;
  const milestones = v.milestones ?? [];
  const groups = ['TIMELINE', 'DOCUMENTS', 'FINANCE'].filter((g) => milestones.some((m) => m.group === g));
  const picked = milestones.find((m) => m.code === chosen);
  return (
    <>
      <Facts rows={[
        [t.template, enums.name('evt.template', v.template)],
        [t.scope, v.service_scope ? enums.name('com.movement', v.service_scope) : <Unset />],
        ...(v.co_load ? [[t.coLoad, '✓'] as [string, string]] : []),
      ]} />
      {groups.map((g) => (
        <Section key={g} title={enums.name('evt.group', g)}>
          <DataTable caption={enums.name('evt.group', g)} columns={columns} rows={milestones.filter((m) => m.group === g)} rowKey={(m) => m.code ?? ''} />
        </Section>
      ))}
      {picked && (
        <Section title={`${enums.name('evt.milestone', picked.code)} · ${zhCN.evidence.label}`}>
          <DataTable caption={`${enums.name('evt.milestone', picked.code)} ${zhCN.evidence.label}`} rows={picked.evidence ?? []} rowKey={(e) => e.evidence_id || `${e.source}|${e.reference}|${e.event_at}`}
            columns={[
              { id: 'origin', header: t.evCols.origin, accessorFn: (e) => enums.name('evt.origin', e.origin),
                cell: (c) => <span>{enums.name('evt.origin', c.row.original.origin)}{isCarrierReport(c.row.original) ? ` · ${t.carrierReport}` : ''}{c.row.original.consolidation_id ? ` · ${t.inheritedFrom(c.row.original.consolidation_id)}` : ''}</span> },
              { id: 'source', header: t.evCols.source, accessorFn: (e) => e.source ?? '' },
              { id: 'reference', header: t.evCols.reference, accessorFn: (e) => e.reference ?? '' },
              { id: 'classifier', header: t.evCols.classifier, accessorFn: (e) => enums.name('evt.classifier', e.classifier) },
              { id: 'at', header: t.evCols.at, accessorFn: (e) => e.event_at ?? '', cell: (c) => <DateTime at={c.row.original.event_at} /> },
              { id: 'transport', header: t.evCols.transport, accessorFn: (e) => e.transport ?? '' },
              { id: 'location', header: t.evCols.location, accessorFn: (e) => e.location ?? '' },
              { id: 'pieces', header: t.evCols.pieces, accessorFn: (e) => e.pieces ?? 0, cell: (c) => (c.row.original.total_pieces ? t.piecesOf(c.row.original.pieces ?? 0, c.row.original.total_pieces) : '') },
              { id: 'by', header: t.evCols.by, accessorFn: (e) => who(e.by) },
              { id: 'note', header: t.evCols.note, accessorFn: (e) => e.note ?? '' },
              {
                id: 'actions', header: t.evCols.actions, enableSorting: false, accessorFn: () => '',
                cell: (c) => {
                  const e = c.row.original;
                  const where = whereOf(e, kind === 'SHIPMENT' ? id : '');
                  // what a house inherits is the consolidation's: changed there, for every house in it (V2.187's review, L3)
                  // an operator's evidence (V2.187's recheck, N1: the operations' facts keep their own page's link)
                  const inherited = kind === 'SHIPMENT' && !!e.consolidation_id && correctable(e);
                  if (correctable(e) && !inherited && allowed('evt:SupersedeEvidence'))
                    return (
                      <span className="flex flex-wrap gap-1">
                        <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ correct: e })}>{t.actions.correct}</Button>
                        <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setDialog({ retract: e })}>{t.actions.retract}</Button>
                      </span>
                    );
                  if (inherited && e.consolidation_id) return <Link to="/milestones/$kind/$id" params={{ kind: 'consolidation', id: e.consolidation_id }} className="text-idpxyz-accent underline">{t.atConsolidation}</Link>;
                  return where ? <Link to={where.to} search={where.search as Record<string, unknown>} className="text-idpxyz-accent underline" title={t.contextual}>{t.seeWhere}</Link> : null;
                },
              },
            ]} />
        </Section>
      )}
      {dialog && 'record' in dialog && <RecordEvidenceDialog key={dialogKey(dialog)} kind={kind} id={id} code={dialog.record} close={() => setDialog(null)} done={refresh} />}
      {dialog && !('record' in dialog) && (
        <SupersedeDialog key={`${'retract' in dialog ? 'retract' : 'correct'}|${('retract' in dialog ? dialog.retract : dialog.correct).evidence_id}`}
          evidence={'retract' in dialog ? dialog.retract : dialog.correct} retract={'retract' in dialog} close={() => setDialog(null)} done={refresh} />
      )}
    </>
  );
}

function EvidenceFields({ value, onChange, classifier = true }: { value: EvidenceForm; onChange: (v: EvidenceForm) => void; classifier?: boolean }) {
  const enums = useEnums();
  return (
    <>
      {classifier && <SelectField label={t.fields.classifier} value={value.classifier} onChange={(v) => onChange({ ...value, classifier: v })}
        options={enums.options('evt.classifier').filter((o) => o.value !== 'PLANNED')} />}
      <DateTimeField label={t.fields.at} value={value.at} onChange={(v) => onChange({ ...value, at: v })} />
      <TextField label={t.fields.source} hint={t.fields.sourceHint} value={value.source} onChange={(v) => onChange({ ...value, source: v })} required maxLength={200} />
      <TextField label={t.fields.reference} value={value.reference} onChange={(v) => onChange({ ...value, reference: v })} required maxLength={200} />
      <TextField label={t.fields.transport} value={value.transport} onChange={(v) => onChange({ ...value, transport: v })} maxLength={200} />
      <TextField label={t.fields.location} value={value.location} onChange={(v) => onChange({ ...value, location: v })} maxLength={200} />
      <TextField label={t.fields.pieces} value={value.pieces} onChange={(v) => onChange({ ...value, pieces: v })} maxLength={9} />
      <TextField label={t.fields.total} value={value.total} onChange={(v) => onChange({ ...value, total: v })} maxLength={9} />
      <TextField label={t.fields.note} value={value.note} onChange={(v) => onChange({ ...value, note: v })} maxLength={1000} />
    </>
  );
}

function RecordEvidenceDialog({ kind, id, code, close, done }: { kind: SubjectKind; id: string; code: string; close: () => void; done: () => void }) {
  const enums = useEnums();
  const [f, setF] = useState(newEvidenceForm());
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} onDone={done} onReload={done} title={`${t.actions.record} · ${enums.name('evt.milestone', code)}`}
      description={t.notes.record} path="/v1/evidence" subject={f.id.trim()} body={() => evidenceBody(kind, id, code, f)}>
      <TextField label={t.fields.id} value={f.id} onChange={(v) => setF({ ...f, id: v })} required maxLength={128} />
      <EvidenceFields value={f} onChange={setF} />
    </CommandDialog>
  );
}

function SupersedeDialog({ evidence, retract, close, done }: { evidence: Evidence; retract: boolean; close: () => void; done: () => void }) {
  const [f, setF] = useState<EvidenceForm>(correctionForm(evidence));
  const [reason, setReason] = useState('');
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} onDone={done} onReload={done} title={retract ? t.actions.retract : t.actions.correct}
      description={retract ? t.notes.retract : t.notes.correct} path={`/v1/evidence/${enc(evidence.evidence_id ?? '')}/supersession`} subject={evidence.evidence_id}
      body={() => supersessionBody(reason, retract ? null : f)}>
      {!retract && <EvidenceFields value={f} onChange={setF} classifier={false} />}
      <TextField label={t.fields.reason} value={reason} onChange={setReason} required maxLength={1000} />
    </CommandDialog>
  );
}
