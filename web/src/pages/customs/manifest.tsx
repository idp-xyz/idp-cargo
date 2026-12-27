import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { customsSays, manifestFields } from '../../i18n/customs';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { newId } from '../../components/Lists';
import { capabilityQuery } from './cases';
import { ReceiptsPanel, type ReceiptsOf } from './receipts';
import { Deadline } from './manifests';
import {
  ConfirmDialog, DocumentLink, EvidenceInput, EvidenceView, Notice, OutcomeDialog, Outcomes, Problems, ShipmentLink, enc, evidenceBody, filingTone, handOverNow, handOverTone, isSet, noEvidence, outcomesFor,
  refreshCustoms, reread, usePdf, type Common, type EvidenceForm,
} from './shared';

// 分舱单页 (验收标准_阶段11_界面.md 二十三 13): one house document's manifest: what its latest version says and how it differs from
// the one before, the versions, the hand-overs to the transmitter with the time limit then, and customs' receipts. The
// drafts are CUS's, made from the house document; here they are taken again, prepared and handed over.

const m = zhCN.customs.manifests;
type Manifest = components['schemas']['cus.HouseManifest'];
type Version = components['schemas']['cus.ManifestVersion'];
type Content = components['schemas']['cus.ManifestContent'];
type Party = components['schemas']['cus.ManifestParty'];
type HandOver = components['schemas']['cus.ManifestHandOver'];
type Dialog = null | 'reconcile' | 'prepare' | 'handOver' | { outcome: HandOver };

export const manifestQuery = (id: string) => ({ queryKey: ['cus-manifest', id], queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Manifest>(`/v1/house-manifests/${enc(id)}`, signal) });

/** A party as one line of the paper. */
export function partyText(p?: Party | null): string {
  if (!p) return '';
  if (p.to_order) return `${m.toOrder}${p.to_order}`;
  return [p.name, p.code, p.address, p.country, p.phone].filter(Boolean).join(zhCN.sep);
}

/** A version's content as its paper lists it: the parties in a line each. */
export function contentRows(x?: Content): [string, string][] {
  const c = x ?? {};
  const row = (k: keyof Content, v: string): [string, string] => [manifestFields[k] ?? k, v];
  return [row('house_number', c.house_number ?? ''), row('master_number', c.master_number ?? ''), row('conveyance', c.conveyance ?? ''), row('voyage', c.voyage ?? ''),
    row('port_of_loading', c.port_of_loading ?? ''), row('port_of_discharge', c.port_of_discharge ?? ''), row('packs', c.packs ? String(c.packs) : ''), row('package_type', c.package_type ?? ''),
    row('gross_kg', c.gross_kg ?? ''), row('description', c.description ?? ''), [m.parties.shipper, partyText(c.shipper)], [m.parties.consignee, partyText(c.consignee)], [m.parties.notify, partyText(c.notify)]];
}

/** What a version's content has that the one before it has not. */
export function versionDiffers(now?: Content, before?: Content): { field: string; from: string; to: string }[] {
  const was = contentRows(before);
  return contentRows(now).map(([field, to], i) => ({ field, from: was[i]![1], to })).filter((r) => r.from !== r.to);
}

/** Whether a hand-over waits for the transmitter's or customs' answer: with them, and no receipt of it that counts. */
export function isPending(h: HandOver, receipts: readonly { submission_id?: string; status?: string }[]): boolean {
  return ['SENT', 'ACKNOWLEDGED', 'UNKNOWN'].includes(h.status ?? '') && !receipts.some((r) => r.submission_id === h.submission_id && r.status === 'VERIFIED');
}

/** What a manifest takes by its level, its latest version and its hand-overs (CUS decides). */
export function manifestSteps(x: Manifest): { reconcile: boolean; prepare: boolean; handOver: boolean; pending: boolean; receipt: boolean } {
  const open = x.status === 'OPEN';
  const last = (x.versions ?? []).at(-1);
  const pending = (x.hand_overs ?? []).some((h) => isPending(h, x.receipts ?? []));
  const returned = (x.hand_overs ?? []).some((h) => h.version === last?.version && h.status === 'RETURNED');
  // customs took this very version: handing it over again would be a second filing (V2.192's review, L4)
  const taken = (x.hand_overs ?? []).some((h) => h.version === last?.version && (x.receipts ?? []).some((r) => r.submission_id === h.submission_id && r.status === 'VERIFIED' && ['ACCEPTED', 'CHANGE_APPROVED'].includes(r.kind ?? '')));
  const l1 = x.level === 'L1';
  return { reconcile: open, prepare: open && l1 && last?.status === 'DRAFT', handOver: open && l1 && last?.status === 'PREPARED' && !pending && !returned && !taken, pending: open && pending, receipt: open };
}

/** Whether a filing was handed over before: a hand-over now changes it, or deletes it. */
export function filedBefore(x: Manifest): boolean {
  const purpose = (v?: number) => (x.versions ?? []).find((r) => r.version === v)?.purpose;
  return (x.hand_overs ?? []).some((h) => h.status !== 'BLOCKED' && h.status !== 'FAILED' && purpose(h.version) === 'FILE');
}

/** Why a hand-over now states a change application, "" when it need not: one of a filing handed over before, of goods
 * customs has the declaration of (V2.201), or after its time limit, or, that not known, after the latest it can be. */
export function needsChange(x: Manifest, now: Date): keyof typeof m.changeWhy | '' {
  const past = (at?: string) => isSet(at) && now.getTime() > new Date(at).getTime();
  if (!filedBefore(x)) return '';
  if (x.export_declaration === 'DECLARED') return 'declared';
  if (isSet(x.deadline_at)) return past(x.deadline_at) ? 'late' : '';
  return past(x.deadline_no_later_than) ? 'latest' : '';
}

export interface HandOverForm {
  id: string;
  transmitter: string;
  situation: string;
  evidence: EvidenceForm;
}

export function handOverBody(f: HandOverForm, change: boolean): Record<string, unknown> | string {
  if (!f.transmitter) return zhCN.command.required(m.transmitter);
  const body = { submission_id: f.id, transmitter_party_id: f.transmitter };
  if (!change) return body;
  if (!f.situation.trim()) return zhCN.command.required(m.situation);
  const evidence = evidenceBody(f.evidence, 'file');
  if (typeof evidence === 'string') return zhCN.finance.titled(m.changeFile, evidence);
  return { ...body, change: { situation: f.situation.trim(), ...evidence } };
}

export function HouseManifestPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(manifestQuery(id));
  const pdf = usePdf();
  const [shown, setShown] = useState('');
  const [dialog, setDialog] = useState<Dialog>(null);
  const [submission, setSubmission] = useState('');
  const [notice, setNotice] = useState<keyof typeof m.done | null>(null);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const etag = q.data.etag;
  const versions = x.versions ?? [];
  const last = versions.at(-1);
  const chosen = versions.find((v) => String(v.version) === shown) ?? last;
  const before = versions.find((v) => v.version === (chosen?.version ?? 0) - 1);
  const may = manifestSteps(x);
  const l0 = x.level !== 'L1';
  const house = last?.content?.house_number || id;
  const setTab = (t: string) => { setNotice(null); void navigate({ to: '/house-manifests/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true }); };
  const act = (label: string, perm: string, dlg: Dialog, when: boolean) =>
    when && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => { setNotice(null); if (dlg === 'handOver') setSubmission(newId('MH')); setDialog(dlg); }}>{label}</Button> : null;
  const done = (what: keyof typeof m.done) => () => { setNotice(what); setDialog(null); refreshCustoms(qc); };
  // a hand-over CUS blocked is recorded under its id: the next one takes another
  const refused: Common['onRefused'] = (p) => { if (p.code === 'CUS_FILING_BLOCKED') { setSubmission(newId('MH')); refreshCustoms(qc); } };
  const common = (path: string, what: keyof typeof m.done): Common => ({ open: true, onOpenChange: (v) => { if (!v) setDialog(null); }, path, revision: etag, onReload: () => reread(q.refetch), onDone: done(what) });
  const says = notice && <Notice>{m.done[notice]}</Notice>;
  // any receipt of it, checked or not, disputed too: CUS then refuses that it failed or never came
  const answered = (s?: string) => (x.receipts ?? []).some((r) => r.submission_id === s);
  const savePDF = (v?: number) => void pdf.save(`/v1/house-manifests/${enc(id)}/versions/${v ?? 0}/pdf`, m.pdfOf(house, v ?? 0));

  const content = () => (
    <>
      {says}
      {x.status === 'ENDED' && <Notice>{m.ended(customsSays(x.end_reason))}</Notice>}
      {l0 && x.status !== 'ENDED' && <Notice>{m.l0}</Notice>}
      {may.pending && <Notice>{m.pending}</Notice>}
      {last?.purpose === 'DELETE' && x.status !== 'ENDED' && <Notice tone="warning">{m.deleteNote}</Notice>}
      <Section title={m.tabs.content} actions={chosen && !l0 && <Button variant="outline" className="text-[14px]" onClick={() => savePDF(chosen.version)}>{zhCN.customs.declaration.pdf}</Button>}>
        <Facts rows={[
          [m.facts.document, <DocumentLink key="d" id={x.document_id} />],
          [m.facts.shipment, <ShipmentLink key="s" id={x.shipment_id} tab="customs" />],
          [m.facts.legalEntity, x.legal_entity_id ?? ''],
          [m.facts.level, enums.name('cus.level', x.level)],
          [m.facts.deadline, <Deadline key="t" x={x} />],
          ...(x.deadline_source ? [[m.facts.source, customsSays(x.deadline_source)] as [string, string]] : []),
          ...(m.noLimitDo[x.no_deadline ?? ''] ? [[x.no_deadline === 'UNKNOWN_AT_HAND_OVER' ? m.facts.source : m.facts.noLimit, <NoLimitHelp key="n" x={x} />] as [string, ReactNode]] : []),
          ...(x.export_declaration ? [[m.facts.export, m.export[x.export_declaration] ?? x.export_declaration] as [string, string]] : []),
        ]} />
        {pdf.problem}
        {versions.length > 1 && <SelectField label={m.facts.version} value={String(chosen?.version ?? '')} onChange={setShown} options={versions.slice().reverse().map((v) => ({ value: String(v.version), label: versionLabel(v, enums.name) }))} />}
        {chosen?.status === 'DRAFT' && chosen.purpose === 'FILE' && !l0 && (
          <div className="flex flex-col gap-1">
            <h3 className="text-[15px] font-medium">{m.problems}</h3>
            {(chosen.problems ?? []).length > 0 && <p className="text-[13px] text-idpxyz-textMuted">{m.problemsNote}</p>}
            <Problems list={chosen.problems} none={m.noProblems} />
            <Reminders list={chosen.reminders} />
          </div>
        )}
        <Facts rows={contentRows(chosen?.content).map(([label, v]) => [label, v || <Unset key={label} />])} />
        {before && <Differs now={chosen?.content} before={before.content} />}
      </Section>
    </>
  );

  const handOvers = () => (
    <Section title={m.tabs.handOvers} actions={act(m.handOver, 'cus:HandOverHouseManifest', 'handOver', may.handOver)}>
      {says}
      {may.pending && <p>{m.pending}</p>}
      {(x.hand_overs ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{m.noHandOvers}</p> : (
        <DataTable<HandOver> caption={m.tabs.handOvers} rows={x.hand_overs ?? []} rowKey={(h) => h.submission_id ?? ''}
          columns={[
            { id: 'id', header: m.handOverCols.id, accessorFn: (h) => h.submission_id ?? '' },
            { id: 'version', header: m.handOverCols.version, accessorFn: (h) => h.version ?? 0, sortFn: 'basic' },
            { id: 'transmitter', header: m.handOverCols.transmitter, accessorFn: (h) => (h.transmitter_code ? zhCN.withNote(h.transmitter_party_id ?? '', h.transmitter_code) : (h.transmitter_party_id ?? '')) },
            { id: 'status', header: m.handOverCols.status, accessorFn: (h) => enums.name('cus.hand_over.status', h.status), cell: (v) => <Tag tone={handOverTone(v.row.original.status)}>{enums.name('cus.hand_over.status', v.row.original.status)}</Tag> },
            { id: 'at', header: m.handOverCols.at, accessorFn: (h) => h.sent_at ?? '', cell: (v) => <span>{who(v.row.original.sent_by)} · <DateTime at={v.row.original.sent_at} /></span> },
            { id: 'deadline', header: m.handOverCols.deadline, accessorFn: (h) => (isSet(h.deadline_at) ? h.deadline_at : isSet(h.deadline_no_later_than) ? h.deadline_no_later_than : ''),
              cell: (v) => (isSet(v.row.original.deadline_at) ? <DateTime at={v.row.original.deadline_at} /> : isSet(v.row.original.deadline_no_later_than) ? <span>{m.latest} <DateTime at={v.row.original.deadline_no_later_than} /></span> : <Unset />) },
            { id: 'change', header: m.changeColumn, enableSorting: false, accessorFn: (h) => h.change?.situation ?? '', cell: (v) => (v.row.original.change ? <span className="flex flex-col items-start"><span>{v.row.original.change.situation}</span><EvidenceView reference={v.row.original.change.evidence_ref} sha={v.row.original.change.evidence_sha256} /></span> : null) },
            { id: 'outcomes', header: m.handOverCols.outcomes, enableSorting: false, accessorFn: () => '', cell: (v) => <Outcomes list={v.row.original.outcomes} block={v.row.original.block_reason} /> },
            { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (v) => (outcomesFor(v.row.original.status, answered(v.row.original.submission_id)).length > 0 ? act(zhCN.customs.declaration.outcome, 'cus:RecordManifestOutcome', { outcome: v.row.original }, x.status === 'OPEN') : null) },
          ]} />
      )}
    </Section>
  );

  const of: ReceiptsOf = {
    about: 'manifest', l0, path: `/v1/house-manifests/${enc(id)}/receipts`, receiptPath: (r) => `/v1/house-manifests/${enc(id)}/receipts/${r}`,
    handOvers: (x.hand_overs ?? []).filter((h) => h.status !== 'BLOCKED' && h.status !== 'FAILED').map((h) => ({ id: h.submission_id ?? '', label: zhCN.customs.receipts.handOverOf(h.submission_id ?? '', h.version ?? 0, enums.name('cus.hand_over.status', h.status)) })),
    returnedBy: (x.hand_overs ?? []).flatMap((h) => (h.outcomes ?? []).filter((o) => o.outcome === 'RETURNED').map((o) => o.evidence_ref ?? '')),
    permissions: { record: 'cus:RecordManifestReceipt', verify: 'cus:VerifyManifestReceipt', dispute: 'cus:DisputeManifestReceipt' },
    revision: etag, onReload: () => reread(q.refetch), onDone: () => refreshCustoms(qc), closed: !may.receipt,
  };

  const versionsTab = () => (
    <Section title={m.tabs.versions}>
      <DataTable<Version> caption={m.tabs.versions} rows={versions} rowKey={(v) => String(v.version)}
        columns={[
          { id: 'version', header: zhCN.customs.declaration.versionCols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
          { id: 'purpose', header: m.facts.purpose, accessorFn: (v) => enums.name('cus.manifest.purpose', v.purpose) },
          { id: 'state', header: zhCN.customs.declaration.versionCols.state, accessorFn: (v) => enums.name('cus.version.status', v.status) },
          { id: 'drafted', header: zhCN.customs.declaration.versionCols.drafted, accessorFn: (v) => v.drafted_at ?? '', cell: (v) => <span>{who(v.row.original.drafted_by)} · <DateTime at={v.row.original.drafted_at} /></span> },
          { id: 'prepared', header: zhCN.customs.declaration.versionCols.prepared, accessorFn: (v) => v.prepared_at ?? '', cell: (v) => (v.row.original.prepared_by ? <span>{who(v.row.original.prepared_by)} · <DateTime at={v.row.original.prepared_at} /></span> : <Unset />) },
          { id: 'reason', header: zhCN.customs.declaration.versionCols.reason, accessorFn: (v) => customsSays(v.reason) },
          { id: 'digest', header: zhCN.customs.declaration.versionCols.digest, accessorFn: (v) => (v.sha256 ?? '').slice(0, 12) },
        ]} />
    </Section>
  );

  const tabs = [
    { id: 'content', label: m.tabs.content, content },
    ...(l0 ? [] : [{ id: 'handOvers', label: m.tabs.handOvers, content: handOvers }]),
    { id: 'receipts', label: m.tabs.receipts, content: () => <ReceiptsPanel of={of} receipts={x.receipts ?? []} /> },
    { id: 'versions', label: m.tabs.versions, content: versionsTab },
  ];
  const tab = search.tab;
  return (
    <>
      <DetailPage back={{ to: '/house-manifests', label: m.title }} title={house}
        subtitle={<span className="flex flex-wrap gap-x-3">{x.master_number && <span>{m.cols.master} {x.master_number}</span>}<ShipmentLink id={x.shipment_id} tab="customs" /></span>}
        status={<><Tag tone={filingTone(x.filing_status)}>{enums.name('cus.manifest.filing', x.filing_status)}</Tag>{x.needs_update && <Tag tone="warning">{m.needsUpdate}</Tag>}{x.status === 'ENDED' && <Tag tone="neutral">{enums.name('cus.manifest.status', x.status)}</Tag>}</>}
        actions={[act(m.prepare, 'cus:PrepareHouseManifest', 'prepare', may.prepare), act(m.handOver, 'cus:HandOverHouseManifest', 'handOver', may.handOver), act(m.reconcile, 'cus:ReconcileHouseManifests', 'reconcile', may.reconcile)]}
        tabs={tabs} tab={tabs.some((t) => t.id === tab) ? tab : 'content'} onTab={setTab} />
      {dialog === 'reconcile' && <ReconcileDialog document={x.document_id ?? ''} onClose={() => setDialog(null)} onDone={done('reconcile')} />}
      {dialog === 'prepare' && <ConfirmDialog common={common(`/v1/house-manifests/${enc(id)}/prepare`, 'prepare')} title={m.prepare} description={m.prepareNote}>{last?.purpose === 'FILE' && <><Problems list={last.problems} none={m.noProblems} /><Reminders list={last.reminders} /></>}</ConfirmDialog>}
      {dialog === 'handOver' && (
        <HandOverDialog x={x} id={submission} common={{ ...common(`/v1/house-manifests/${enc(id)}/hand-overs`, 'handOver'), onRefused: refused }} pdf={<><Button variant="outline" className="self-start text-[14px]" onClick={() => savePDF(last?.version)}>{zhCN.customs.declaration.pdf}</Button>{pdf.problem}</>} />
      )}
      {dialog && typeof dialog === 'object' && <OutcomeDialog common={common(`/v1/manifest-hand-overs/${enc(dialog.outcome.submission_id ?? '')}/outcomes`, 'outcome')} status={handOverNow(x.hand_overs, dialog.outcome).status} answered={answered(dialog.outcome.submission_id)} note={m.outcomeNote} />}
    </>
  );
}

/** What a draft is better with and may be without (V2.201): it keeps nothing from being prepared. */
function Reminders({ list }: { list?: string[] }) {
  if ((list ?? []).length === 0) return null;
  return (
    <div className="flex flex-col gap-1">
      <h3 className="text-[15px] font-medium">{m.reminders}</h3>
      <p className="text-[13px] text-idpxyz-textMuted">{m.remindersNote}</p>
      <ul className="list-disc pl-6">{(list ?? []).map((r) => <li key={r}>{customsSays(r)}</li>)}</ul>
    </div>
  );
}

/** What gives a manifest its time limit (V2.201), with the way to the bookings that lack their CY cut-off. */
function NoLimitHelp({ x }: { x: Manifest }) {
  return (
    <span className="flex flex-col items-start gap-1">
      <span>{m.noLimitDo[x.no_deadline ?? '']}</span>
      {(x.no_deadline_bookings ?? []).map((b) => <Link key={b} to="/bookings/$id" params={{ id: b }} className="text-idpxyz-accent underline">{m.toBooking} {b}</Link>)}
      {isSet(x.deadline_no_later_than) && <span>{m.latest} <DateTime at={x.deadline_no_later_than} /></span>}
    </span>
  );
}

function versionLabel(v: Version, name: (f: string, value?: string | null) => string): string {
  return zhCN.withNote(zhCN.customs.noText(v.version ?? 0), [name('cus.version.status', v.status), ...(v.purpose === 'DELETE' ? [name('cus.manifest.purpose', v.purpose)] : [])].join(zhCN.sep));
}

function Differs({ now, before }: { now?: Content; before?: Content }) {
  const rows = versionDiffers(now, before);
  const cols = zhCN.customs.declaration.changeCols;
  return (
    <div className="flex flex-col gap-1">
      <h3 className="text-[15px] font-medium">{m.differs}</h3>
      {rows.length === 0 ? <p>{m.noDiffers}</p> : (
        <DataTable caption={m.differs} rows={rows} rowKey={(r) => r.field}
          columns={[
            { id: 'field', header: cols.field, accessorFn: (r) => r.field },
            { id: 'from', header: cols.from, accessorFn: (r) => r.from },
            { id: 'to', header: cols.to, accessorFn: (r) => r.to },
          ]} />
      )}
    </div>
  );
}

/** Takes the house document's data as it is now into its manifests: the command is of the document, not of a revision. */
export function ReconcileDialog({ document, onClose, onDone }: { document: string; onClose: () => void; onDone: () => void }) {
  return <ConfirmDialog common={{ open: true, onOpenChange: (o) => { if (!o) onClose(); }, path: `/v1/documents/${enc(document)}/house-manifests/reconcile`, onDone }} title={m.reconcile} description={m.reconcileNote} />;
}

function HandOverDialog({ x, id, common, pdf }: { x: Manifest; id: string; common: Common; pdf: ReactNode }) {
  const capability = useQuery(capabilityQuery(x.legal_entity_id ?? '', 'HOUSE_MANIFEST'));
  const listed = (capability.data?.data.brokers ?? []).filter((b) => b.in_force);
  const [f, setF] = useState<Omit<HandOverForm, 'id'>>({ transmitter: '', situation: '', evidence: noEvidence });
  const [asked, setAsked] = useState(false);
  const [stated, setStated] = useState(false);
  const set = (patch: Partial<HandOverForm>) => setF((was) => ({ ...was, ...patch }));
  const form = { ...f, id, transmitter: f.transmitter || (listed.length === 1 ? (listed[0]!.party_id ?? '') : '') };
  // CUS judges the time limit and the declaration at the hand-over; known here, or once CUS asked, the form asks for what
  // CUS will; else a change may state its application all the same (V2.201)
  const why = needsChange(x, new Date(serverNow())) || (asked ? 'asked' : '');
  const change = why !== '' || stated;
  const last = (x.versions ?? []).at(-1);
  return (
    <CommandDialog {...common} title={m.handOver} submitLabel={m.handOver} description={m.handOverNote(last?.version ?? 0)}
      onRefused={(p) => { if (p.code === 'CUS_CHANGE_APPLICATION_REQUIRED') setAsked(true); common.onRefused?.(p); }} body={() => handOverBody(form, change)}>
      {pdf}
      {capability.isError && <ProblemView error={capability.error} onRetry={() => void capability.refetch()} />}
      {capability.isSuccess && listed.length === 0 && <p role="alert" className="text-amber-900">{m.noTransmitters}</p>}
      <SelectField label={m.transmitter} value={form.transmitter} onChange={(v) => set({ transmitter: v })} empty="" hint={m.transmitterHint} options={listed.map((b) => ({ value: b.party_id ?? '', label: zhCN.withNote(b.party_id ?? '', b.customs_code ?? '') }))} />
      <p className="flex flex-wrap items-center gap-2"><span className="text-idpxyz-textMuted">{m.facts.deadline}</span><Deadline x={x} /></p>
      {m.noLimitDo[x.no_deadline ?? ''] && <p className="text-[13px] text-idpxyz-textMuted">{m.noLimitDo[x.no_deadline ?? '']}{isSet(x.deadline_no_later_than) && <> {m.latest} <DateTime at={x.deadline_no_later_than} /></>}</p>}
      {why === '' && filedBefore(x) && (
        <>
          {x.export_declaration === 'WITH_BROKER' && <p className="text-amber-900">{m.withBroker}</p>}
          <label className="flex items-center gap-2"><input type="checkbox" checked={stated} onChange={(e) => setStated(e.target.checked)} />{m.stateChange}</label>
        </>
      )}
      {change && (
        <>
          {why && <p className="text-amber-900">{m.changeWhy[why]}</p>}
          <TextField label={m.situation} hint={m.situationHint} value={f.situation} onChange={(v) => set({ situation: v })} required maxLength={500} />
          <EvidenceInput label={m.changeFile} value={f.evidence} onChange={(v) => set({ evidence: v })} />
        </>
      )}
    </CommandDialog>
  );
}
