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
import { customsSays } from '../../i18n/customs';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateField, DateTimeField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset, timeText } from '../../components/Values';
import { localInstant, localValue, newId, today } from '../../components/Lists';
import { ReceiptsPanel, type ReceiptsOf } from './receipts';
import {
  CaseLink, DeclarationLink, EvidenceInput, EvidenceView, Notice, ReasonDialog, ShipmentLink, caseTone, enc, evidenceBody, isSet, link, noEvidence, refreshCustoms, reread,
  type Common, type EvidenceForm, type Tone,
} from './shared';

// 报关案页 (验收标准_阶段11_界面.md 二十三 8): one shipment's customs case: what it froze when it was opened, the exporter's
// entrustment of the broker, the supporting documents, the declarations, customs' receipts and the release evidence they
// make. Its status is the receipts', as the list shows it.

const c = zhCN.customs;
const k = zhCN.customs.cases;
type Case = components['schemas']['cus.CustomsCase'];
type Entrustment = components['schemas']['cus.Entrustment'];
type SupportingDocument = components['schemas']['cus.SupportingDocument'];
export type Declaration = components['schemas']['cus.ExportDeclaration'];
type CaseReceipts = components['schemas']['cus.CaseReceipts'];
type Release = components['schemas']['cus.CustomsRelease'];
type ReleaseVersion = components['schemas']['cus.ReleaseVersion'];
type Dialog = null | 'entrust' | 'cancel' | 'draft' | { document: SupportingDocument | null };

export const caseQuery = (id: string) => ({ queryKey: ['cus-case', id], queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Case>(`/v1/customs-cases/${enc(id)}`, signal) });
export const declarationsQuery = (id: string) => ({
  queryKey: ['cus-declarations', id],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Declaration[] }>(`/v1/customs-cases/${enc(id)}/declarations`, signal)).data.items ?? [],
});
export const receiptsQuery = (id: string) => ({ queryKey: ['cus-receipts', id], queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<CaseReceipts>(`/v1/customs-cases/${enc(id)}/receipts`, signal) });

/** What a case takes by its status, its filer and what was handed over or received (CUS decides). */
export function caseSteps(x: Pick<Case, 'status' | 'filer'>, handedOver: boolean, receipts: number): { entrust: boolean; document: boolean; draft: boolean; cancel: boolean } {
  const live = x.status !== 'CANCELLED';
  const broker = x.filer === 'BROKER';
  return { entrust: live && broker, document: live, draft: live && broker && x.status !== 'OPEN', cancel: live && !handedOver && receipts === 0 };
}

export function releaseTone(status?: string): Tone {
  return status === 'RELEASED' ? 'info' : status === 'REVOKED' ? 'danger' : 'neutral';
}

export function CasePage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(caseQuery(id));
  const broker = q.data?.data.filer === 'BROKER';
  const declarations = useQuery({ ...declarationsQuery(id), enabled: broker });
  const receipts = useQuery(receiptsQuery(id));
  const [dialog, setDialog] = useState<Dialog>(null);
  const [notice, setNotice] = useState<keyof typeof k.done | null>(null);
  const [draftId] = useState(() => newId('ED'));
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const rows = declarations.data ?? [];
  const handOvers = rows.flatMap((d) => (d.hand_overs ?? []).map((h) => ({ ...h, declaration: d.declaration_id ?? '' })));
  const known = receipts.isSuccess && (!broker || declarations.isSuccess);
  const may = caseSteps(x, handOvers.some((h) => h.status !== 'BLOCKED'), receipts.data?.data.receipts?.length ?? 0);
  const done = () => refreshCustoms(qc);
  const act = (label: string, perm: string, d: Dialog, when: boolean) =>
    when && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setDialog(d); }}>{label}</Button> : null;
  const release = receipts.data?.data.release_now;
  const entrusted = (x.entrustments ?? []).at(-1);
  const says = notice && <Notice>{k.done[notice]}</Notice>;

  const overview = () => (
    <>
      {says}
      {x.status === 'CANCELLED' && <Notice tone="warning">{k.cancelledNow}{zhCN.colon}{x.cancel_reason}</Notice>}
      {x.held && <Notice tone="danger">{k.heldTag}</Notice>}
      {!broker && <Notice>{k.exporterFiles}</Notice>}
      {broker && x.status === 'OPEN' && <Notice tone="warning">{k.waitEntrust}</Notice>}
      <Section title={k.tabs.overview}>
        <Facts rows={[
          [k.facts.shipment, <ShipmentLink key="s" id={x.shipment_id} />],
          [k.facts.orders, <span key="o" className="flex flex-wrap gap-x-3">{(x.order_ids ?? []).map((o) => <Link key={o} to="/orders/$id" params={{ id: o }} className={link}>{o}</Link>)}</span>],
          [k.facts.legalEntity, x.legal_entity_id],
          [k.facts.filer, enums.name('cus.case.filer', x.filer)],
          [k.facts.level, enums.name('cus.level', x.level)],
          [k.facts.exporter, <Link key="e" to="/parties/$id" params={{ id: x.exporter?.party_id ?? '' }} className={link}>{x.exporter?.party_id}</Link>],
          [k.facts.code, x.exporter?.identifier ? `${enums.name('org.identifier.type', x.exporter.identifier_type)} ${x.exporter.identifier}` : <Unset />],
          ...(broker ? [
            [k.facts.broker, <Link key="b" to="/parties/$id" params={{ id: x.broker_party_id ?? '' }} className={link}>{x.broker_party_id}</Link>],
            [k.facts.brokerCode, x.broker_customs_code || <Unset />],
            [k.facts.capability, <Link key="c" to="/filing-capabilities" search={{ entity: x.legal_entity_id } as Record<string, unknown>} className={link}>{k.capabilityVersion(x.capability_version ?? 0)}</Link>],
          ] as [string, ReactNode][] : []),
          [k.facts.opened, <span key="at">{who(x.opened_by)} · <DateTime at={x.opened_at} /></span>],
          ...(x.status === 'CANCELLED' ? [[k.facts.cancelled, <span key="ca">{who(x.cancelled_by)} · <DateTime at={x.cancelled_at} /> · {x.cancel_reason}</span>] as [string, ReactNode]] : []),
        ]} />
        <p className="text-[13px] text-idpxyz-textMuted">{k.frozen}</p>
      </Section>
    </>
  );

  const entrustments = () => (
    <Section title={k.tabs.entrustments} actions={act(k.entrust, 'cus:RecordEntrustment', 'entrust', may.entrust)}>
      {says}
      {(x.entrustments ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{x.status === 'OPEN' ? k.waitEntrust : k.noEntrustments}</p> : (
        <DataTable<Entrustment> caption={k.tabs.entrustments} rows={x.entrustments ?? []} rowKey={(e) => String(e.version)}
          columns={[
            { id: 'version', header: k.entrustCols.version, accessorFn: (e) => e.version ?? 0, sortFn: 'basic' },
            { id: 'method', header: k.entrustCols.method, accessorFn: (e) => enums.name('cus.entrustment.method', e.method) },
            { id: 'reference', header: k.entrustCols.reference, accessorFn: (e) => e.reference ?? '' },
            { id: 'validity', header: k.entrustCols.validity, accessorFn: (e) => e.valid_from ?? '', cell: (v) => <Validity from={v.row.original.valid_from} until={v.row.original.valid_until} now={v.row.original.version === entrusted?.version} /> },
            { id: 'evidence', header: c.evidence.column, enableSorting: false, accessorFn: () => '', cell: (v) => <EvidenceView sha={v.row.original.evidence_sha256} /> },
            { id: 'by', header: k.entrustCols.by, accessorFn: (e) => who(e.recorded_by) },
            { id: 'at', header: k.entrustCols.at, accessorFn: (e) => e.recorded_at ?? '', cell: (v) => <DateTime at={v.row.original.recorded_at} /> },
            { id: 'reason', header: k.entrustCols.reason, accessorFn: (e) => e.reason ?? '' },
          ]} />
      )}
    </Section>
  );

  const documents = () => (
    <Section title={k.tabs.documents} actions={act(k.addDocument, 'cus:AddSupportingDocument', { document: null }, may.document)}>
      {says}
      {(x.documents ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{k.noDocuments}</p> : (
        <DataTable<SupportingDocument> caption={k.tabs.documents} rows={x.documents ?? []} rowKey={(d) => `${d.document_id}|${d.version}`}
          columns={[
            { id: 'type', header: k.documentCols.type, accessorFn: (d) => enums.name('cus.document.type', d.document_type) },
            { id: 'reference', header: k.documentCols.reference, accessorFn: (d) => d.reference ?? '' },
            { id: 'version', header: k.documentCols.version, accessorFn: (d) => d.version ?? 0, sortFn: 'basic' },
            { id: 'issued', header: k.documentCols.issued, accessorFn: (d) => [d.issued_on, d.issuing_authority].filter(Boolean).join(' · ') },
            { id: 'evidence', header: c.evidence.column, enableSorting: false, accessorFn: () => '', cell: (v) => <EvidenceView reference={v.row.original.evidence_ref} sha={v.row.original.evidence_sha256} /> },
            { id: 'by', header: k.documentCols.by, accessorFn: (d) => who(d.recorded_by) },
            { id: 'at', header: k.documentCols.at, accessorFn: (d) => d.recorded_at ?? '', cell: (v) => <DateTime at={v.row.original.recorded_at} /> },
            { id: 'reason', header: k.documentCols.reason, accessorFn: (d) => d.reason ?? '' },
            { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (v) => {
              const d = v.row.original;
              const last = !(x.documents ?? []).some((o) => o.document_id === d.document_id && (o.version ?? 0) > (d.version ?? 0));
              return last && may.document && allowed('cus:AddSupportingDocument')
                ? <Button variant="outline" className="text-[13px]" aria-label={`${k.newDocumentVersion} ${d.reference}`} onClick={() => { setNotice(null); setDialog({ document: d }); }}>{k.newDocumentVersion}</Button> : null;
            } },
          ]} />
      )}
    </Section>
  );

  const declarationsTab = () => (
    <Section title={k.tabs.declarations}
      actions={act(k.draftDeclaration, 'cus:DraftExportDeclaration', 'draft', may.draft)}>
      <p className="text-[13px] text-idpxyz-textMuted">{x.status === 'OPEN' ? k.waitEntrust : k.draftNote}</p>
      {declarations.isPending ? <LoadingState title={zhCN.states.loading} /> : declarations.isError ? <ProblemView error={declarations.error} onRetry={() => void declarations.refetch()} />
        : rows.length === 0 ? <p className="text-idpxyz-textMuted">{k.noDeclarations}</p> : (
          <DataTable<Declaration> caption={k.tabs.declarations} rows={rows} rowKey={(d) => d.declaration_id ?? ''}
            columns={[
              { id: 'id', header: k.declarationCols.id, accessorFn: (d) => d.declaration_id ?? '', cell: (v) => <DeclarationLink id={v.row.original.declaration_id} /> },
              { id: 'state', header: k.declarationCols.state, accessorFn: (d) => enums.name('cus.declaration.status', d.status), cell: (v) => (
                <span className="flex flex-wrap gap-1"><Tag>{enums.name('cus.declaration.status', v.row.original.status)}</Tag>{v.row.original.filing?.held && <Tag tone="danger">{k.heldTag}</Tag>}</span>) },
              { id: 'version', header: k.declarationCols.version, accessorFn: (d) => (d.versions ?? []).at(-1)?.version ?? 0, sortFn: 'basic' },
              { id: 'no', header: k.declarationCols.no, accessorFn: (d) => d.filing?.declaration_no ?? '' },
              { id: 'handOvers', header: k.declarationCols.handOvers, accessorFn: (d) => (d.hand_overs ?? []).filter((h) => h.status !== 'BLOCKED').length, sortFn: 'basic' },
              { id: 'created', header: k.declarationCols.created, accessorFn: (d) => d.created_at ?? '', cell: (v) => <DateTime at={v.row.original.created_at} /> },
            ]} />
        )}
    </Section>
  );

  const of: ReceiptsOf = {
    about: 'case', l0: !broker, path: `/v1/customs-cases/${enc(id)}/receipts`, receiptPath: (r) => `/v1/customs-receipts/${r}`,
    handOvers: handOvers.filter((h) => h.status !== 'BLOCKED' && h.status !== 'FAILED').map((h) => ({ id: h.submission_id ?? '', label: `${h.declaration} · ${c.receipts.handOverOf(h.submission_id ?? '', h.version ?? 0, enums.name('cus.hand_over.status', h.status))}` })),
    returnedBy: handOvers.flatMap((h) => (h.outcomes ?? []).filter((o) => o.outcome === 'RETURNED').map((o) => o.evidence_ref ?? '')),
    releasing: release?.status === 'RELEASED' ? (release.versions ?? []).at(-1)?.receipt_ids : [],
    permissions: { record: 'cus:RecordCustomsReceipt', verify: 'cus:VerifyCustomsReceipt', dispute: 'cus:DisputeCustomsReceipt' },
    onReload: async (r) => String((await receipts.refetch({ throwOnError: true })).data?.data.receipts?.find((y) => y.receipt_id === r)?.revision ?? 1),
    onDone: done, closed: x.status === 'CANCELLED',
  };
  const receiptsTab = () => (receipts.isPending || (broker && declarations.isPending) ? <LoadingState title={zhCN.states.loading} /> : receipts.isError ? <ProblemView error={receipts.error} onRetry={() => void receipts.refetch()} />
    : declarations.isError ? <ProblemView error={declarations.error} onRetry={() => void declarations.refetch()} /> : <ReceiptsPanel of={of} receipts={receipts.data.data.receipts ?? []} />);

  const releaseTab = () => (receipts.isPending ? <LoadingState title={zhCN.states.loading} /> : receipts.isError ? <ProblemView error={receipts.error} onRetry={() => void receipts.refetch()} />
    : <ReleaseEvidence release={release} />);

  const tabs = [
    { id: 'overview', label: k.tabs.overview, content: overview },
    ...(broker ? [{ id: 'entrustments', label: k.tabs.entrustments, content: entrustments }] : []),
    { id: 'documents', label: k.tabs.documents, content: documents },
    ...(broker ? [{ id: 'declarations', label: k.tabs.declarations, content: declarationsTab }] : []),
    { id: 'receipts', label: k.tabs.receipts, content: receiptsTab },
    { id: 'release', label: k.tabs.release, content: releaseTab },
  ];
  const common = (path: string, what: keyof typeof k.done): Common => ({
    open: true, onOpenChange: (v) => { if (!v) setDialog(null); }, path: `/v1/customs-cases/${enc(id)}/${path}`, revision: q.data.etag, onReload: () => reread(q.refetch),
    onDone: () => { setNotice(what); setDialog(null); done(); },
  });
  return (
    <>
      <DetailPage back={{ to: '/customs-cases', label: k.title }} title={x.case_id ?? id} subtitle={zhCN.withNote(x.shipment_id ?? '', enums.name('cus.case.filer', x.filer))}
        status={<><Tag tone={caseTone(x.status)}>{enums.name('cus.case.status', x.status)}</Tag>{x.held && <Tag tone="danger">{k.heldTag}</Tag>}</>}
        actions={act(k.cancel, 'cus:CancelCustomsCase', 'cancel', known && may.cancel)}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : 'overview'}
        onTab={(t) => { setNotice(null); void navigate({ to: '/customs-cases/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true }); }} />
      {dialog === 'entrust' && <EntrustDialog common={common('entrustments', 'entrust')} again={(x.entrustments ?? []).length > 0} />}
      {dialog === 'cancel' && <ReasonDialog common={common('cancel', 'cancel')} title={k.cancel} description={k.cancelNote} />}
      {dialog === 'draft' && (
        // the facts are read by CUS; the rest and the goods lines are filled in on the declaration's page
        <CommandDialog open onOpenChange={(o) => { if (!o) setDialog(null); }} title={k.draftDeclaration} description={k.draftNote} submitLabel={k.draftDeclaration} path={`/v1/customs-cases/${enc(id)}/declarations`}
          body={() => ({ declaration_id: draftId, data: { lines: [] } })} onDone={(_, sent) => { done(); void navigate({ to: '/export-declarations/$id', params: { id: String(sent.declaration_id) }, search: { tab: 'edit' } as Record<string, unknown> }); }}>
          {null}
        </CommandDialog>
      )}
      {dialog && typeof dialog === 'object' && <DocumentDialog common={common('documents', 'document')} of={dialog.document} />}
    </>
  );
}

/** A validity in China time, open-ended when it has no end; the one in force said to be past or not begun. */
function Validity({ from, until, now }: { from?: string; until?: string; now: boolean }) {
  const at = Date.parse(serverNow());
  return (
    <span className="flex flex-col items-start">
      <span><DateTime at={from} /> – {isSet(until) ? <DateTime at={until} /> : k.openEnded}</span>
      {now && isSet(until) && Date.parse(until) <= at && <Tag tone="danger">{k.expired}</Tag>}
      {now && isSet(from) && Date.parse(from) > at && <Tag tone="warning">{k.notYet}</Tag>}
    </span>
  );
}

/** A shipment's customs release evidence, every version. */
export function ReleaseEvidence({ release }: { release?: Release }) {
  const enums = useEnums();
  const versions = release?.versions ?? [];
  return (
    <Section title={k.tabs.release}>
      <p className="text-[13px] text-idpxyz-textMuted">{k.releaseNote}</p>
      {versions.length === 0 ? <p role="status">{k.noRelease}</p> : (
        <>
          <p role="status">{release?.status === 'RELEASED' ? k.releaseNow(release.version ?? 0) : k.revokedNow}</p>
          <DataTable<ReleaseVersion> caption={k.tabs.release} rows={versions} rowKey={(v) => String(v.version)}
            columns={[
              { id: 'version', header: k.releaseCols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
              { id: 'state', header: k.releaseCols.state, accessorFn: (v) => enums.name('cus.release.status', v.status), cell: (v) => <Tag tone={releaseTone(v.row.original.status)}>{enums.name('cus.release.status', v.row.original.status)}</Tag> },
              { id: 'numbers', header: k.releaseCols.numbers, accessorFn: (v) => (v.declaration_numbers ?? []).join(zhCN.sep) },
              { id: 'receipts', header: k.releaseCols.receipts, accessorFn: (v) => (v.receipt_ids ?? []).join(zhCN.sep) },
              { id: 'reason', header: k.releaseCols.reason, accessorFn: (v) => customsSays(v.reason) },
              { id: 'by', header: k.releaseCols.by, accessorFn: (v) => who(v.issued_by) },
              { id: 'at', header: k.releaseCols.at, accessorFn: (v) => v.issued_at ?? '', cell: (v) => <DateTime at={v.row.original.issued_at} /> },
            ]} />
        </>
      )}
    </Section>
  );
}

// --- the entrustment and the supporting documents ---

export interface EntrustForm {
  method: string;
  reference: string;
  from: string;
  until: string;
  evidence: EvidenceForm;
  reason: string;
}

/** An entrustment's body: CUS keeps the file's digest; a second one states why. */
export function entrustBody(f: EntrustForm, again: boolean): Record<string, unknown> | string {
  const m = missing([[k.entrustFields.method, f.method], [k.entrustFields.reference, f.reference]]);
  if (m) return m;
  const from = localInstant(f.from);
  if (!from) return zhCN.command.required(k.entrustFields.from);
  const until = localInstant(f.until);
  if (until === null) return zhCN.command.required(k.entrustFields.until);
  if (until && until <= from) return k.untilBefore;
  const why = again ? reasonProblem(f.reason) : null;
  return why ?? { method: f.method, reference: f.reference.trim(), valid_from: from, ...(until ? { valid_until: until } : {}), ...(f.evidence.file ? { evidence_sha256: f.evidence.file.sha256 } : {}), ...(again ? { reason: f.reason.trim() } : {}) };
}

function EntrustDialog({ common, again }: { common: Common; again: boolean }) {
  const enums = useEnums();
  const [f, setF] = useState<EntrustForm>({ method: 'ELECTRONIC', reference: '', from: localValue(serverNow()), until: '', evidence: noEvidence, reason: '' });
  const set = (patch: Partial<EntrustForm>) => setF((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog {...common} title={k.entrust} description={k.entrustNote} body={() => entrustBody(f, again)}>
      <SelectField label={k.entrustFields.method} value={f.method} onChange={(v) => set({ method: v })} options={enums.options('cus.entrustment.method')} />
      <TextField label={k.entrustFields.reference} value={f.reference} onChange={(v) => set({ reference: v })} required maxLength={200} />
      <DateTimeField label={k.entrustFields.from} value={f.from} onChange={(v) => set({ from: v })} />
      <DateTimeField label={k.entrustFields.until} value={f.until} onChange={(v) => set({ until: v })} />
      <p className="text-[13px] text-idpxyz-textMuted">{k.untilHint}</p>
      <EvidenceInput label={k.entrustFields.file} value={f.evidence} onChange={(v) => set({ evidence: v })} />
      {again && <ReasonField value={f.reason} onChange={(v) => set({ reason: v })} maxLength={500} />}
    </CommandDialog>
  );
}

export interface DocumentForm {
  id: string;
  type: string;
  reference: string;
  issuedOn: string;
  authority: string;
  evidence: EvidenceForm;
  reason: string;
}

/** A supporting document's body: the file or where it is kept; a next version states why. */
export function documentBody(f: DocumentForm, again: boolean): Record<string, unknown> | string {
  const m = missing([[k.documentFields.type, f.type], [k.documentFields.reference, f.reference]]);
  if (m) return m;
  const evidence = evidenceBody(f.evidence, 'worded');
  if (typeof evidence === 'string') return evidence;
  const why = again ? reasonProblem(f.reason) : null;
  return why ?? { document_id: f.id, document_type: f.type, reference: f.reference.trim(), ...(f.issuedOn ? { issued_on: f.issuedOn } : {}), ...(f.authority.trim() ? { issuing_authority: f.authority.trim() } : {}), ...evidence, ...(again ? { reason: f.reason.trim() } : {}) };
}

function DocumentDialog({ common, of }: { common: Common; of: SupportingDocument | null }) {
  const enums = useEnums();
  const [f, setF] = useState<DocumentForm>({ id: of?.document_id ?? newId('SD'), type: of?.document_type ?? 'COMMERCIAL_INVOICE', reference: of?.reference ?? '', issuedOn: of?.issued_on ?? '', authority: of?.issuing_authority ?? '', evidence: noEvidence, reason: '' });
  const set = (patch: Partial<DocumentForm>) => setF((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog {...common} title={of ? k.newDocumentVersion : k.addDocument} description={k.documentNote} subject={of?.document_id ?? 'new'} body={() => documentBody(f, !!of)}>
      {of ? <p>{enums.name('cus.document.type', of.document_type)} {of.reference} · {c.noText(of.version ?? 0)}</p>
        : <SelectField label={k.documentFields.type} value={f.type} onChange={(v) => set({ type: v })} options={enums.options('cus.document.type')} />}
      <TextField label={k.documentFields.reference} value={f.reference} onChange={(v) => set({ reference: v })} required maxLength={200} />
      <DateField label={k.documentFields.issuedOn} value={f.issuedOn} onChange={(v) => set({ issuedOn: v })} hint={today()} />
      <TextField label={k.documentFields.authority} value={f.authority} onChange={(v) => set({ authority: v })} maxLength={200} />
      <EvidenceInput label={c.evidence.column} value={f.evidence} onChange={(v) => set({ evidence: v })} worded />
      {of && <ReasonField value={f.reason} onChange={(v) => set({ reason: v })} maxLength={500} />}
    </CommandDialog>
  );
}

/** A case of a shipment in a few words, for the shipment's own page. */
export function CaseLine({ x }: { x: Case }) {
  const enums = useEnums();
  return (
    <span className="flex flex-wrap items-center gap-2">
      <CaseLink id={x.case_id} />
      <Tag tone={caseTone(x.status)}>{enums.name('cus.case.status', x.status)}</Tag>
      {x.held && <Tag tone="danger">{k.heldTag}</Tag>}
      <span>{enums.name('cus.case.filer', x.filer)}{x.broker_party_id ? ` · ${x.broker_party_id}` : ''}</span>
      <span className="text-idpxyz-textMuted">{timeText(x.opened_at)}</span>
    </span>
  );
}
