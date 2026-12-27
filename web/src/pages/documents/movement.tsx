import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { Facts, Section } from '../../components/DetailPage';
import { DataTable } from '../../components/DataTable';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { EvidenceFileField, type Evidence } from '../../components/EvidenceFile';
import { newId } from '../../components/Lists';
import { DraftDocumentDialog, isSeaKind } from './documents';

// The documents on a movement's page (验收标准_阶段11_界面.md 十七 7, 12): a house's document linked, or drafted from the
// movement's finalized facts; the MAWB of an air movement; the carrier's master bill of an ocean movement, recorded
// with its scan, verified by another person, cancelled.

const d = zhCN.docs;
const c = zhCN.carrierDocs;
const enc = encodeURIComponent;
type Row = components['schemas']['doc.DocumentRow'];
type CarrierDocument = components['schemas']['doc.CarrierDocument'];

/** A consolidation's documents not cancelled, from the documents' list (which names each one's shipment). */
export function useConsolidationDocuments(consolidationId?: string) {
  return useQuery({
    queryKey: ['documents', 'of-consolidation', consolidationId], enabled: !!consolidationId,
    queryFn: async ({ signal }) => ((await getJSON<{ items?: Row[] }>(`/v1/document-summaries?consolidation_id=${enc(consolidationId ?? '')}&limit=200`, signal)).data.items ?? [])
      .filter((r) => r.state !== 'CANCELLED'),
  });
}

/** A house's document on the movement's page: its link, or a draft when the facts are final. */
export function HouseDocumentCell({ consolidationId, shipmentId, movementId, sea, state }: { consolidationId?: string; shipmentId: string; movementId: string; sea: boolean; state?: string }) {
  const final = state === 'FINAL';
  const allowed = useCan();
  const docs = useConsolidationDocuments(consolidationId);
  const [drafting, setDrafting] = useState(false);
  const doc = (docs.data ?? []).find((r) => r.shipment_id === shipmentId && isSeaKind(r.kind) === sea);
  if (doc) return <Link to="/documents/$id" params={{ id: doc.document_id ?? '' }} className="text-idpxyz-accent underline">{d.actions.openDocument(doc.number ?? '')}</Link>;
  if (!allowed('doc:DraftTransportDocument') || docs.isPending) return null;
  // why there is no draft yet, on a movement still open (V2.186's review, M4; a cancelled one is never finalized: its recheck, N1)
  if (!final) return state === 'OPEN' ? <span className="text-[13px] text-idpxyz-textMuted">{d.notes.finalFirst}</span> : null;
  return (
    <>
      <Button variant="outline" className="text-[13px]" onClick={() => setDrafting(true)}>{sea ? d.actions.draftHBL : d.actions.draftHAWB}</Button>
      {drafting && <DraftDocumentDialog kind={sea ? 'SEA' : 'HAWB'} movement={movementId} shipment={shipmentId} onClose={() => setDrafting(false)} />}
    </>
  );
}

/** An air movement's MAWB: its link, or a draft when the facts are final. */
export function MasterDocumentAction({ consolidationId, movementId, state }: { consolidationId?: string; movementId: string; state?: string }) {
  const final = state === 'FINAL';
  const allowed = useCan();
  const docs = useConsolidationDocuments(consolidationId);
  const [drafting, setDrafting] = useState(false);
  // this movement's MAWB (V2.186's review, L4)
  const doc = (docs.data ?? []).find((r) => r.kind === 'MAWB' && r.movement_id === movementId);
  if (doc) return <Link to="/documents/$id" params={{ id: doc.document_id ?? '' }} className="min-h-11 px-4 inline-flex items-center text-[15px] text-idpxyz-accent underline">{d.actions.openDocument(doc.number ?? '')}</Link>;
  if (!allowed('doc:DraftTransportDocument') || docs.isPending) return null;
  if (!final) return state === 'OPEN' ? <span className="min-h-11 px-4 inline-flex items-center text-[13px] text-idpxyz-textMuted">{d.notes.finalFirstMaster}</span> : null;
  return (
    <>
      <Button variant="outline" className="min-h-11 px-4 text-[15px]" onClick={() => setDrafting(true)}>{d.actions.draftMAWB}</Button>
      {drafting && <DraftDocumentDialog kind="MAWB" movement={movementId} onClose={() => setDrafting(false)} />}
    </>
  );
}

/** A carrier document's body: the facts give its number and carrier; the person gives the release, place, date and scan. */
export function carrierBody(f: { id: string; release: string; originals: string; place: string; on: string }, movementId: string, file: Evidence | null): Record<string, unknown> | string {
  const m = missing([[c.fields.id, f.id], [c.fields.place, f.place], [c.fields.on, f.on]]);
  if (m) return m;
  if (!file) return zhCN.command.required(zhCN.evidenceFile.label);
  const place = f.place.trim().toUpperCase();
  if (!/^[A-Z]{2}[A-Z2-9]{3}$/.test(place)) return zhCN.authorities.fields.placeWrong;
  if (f.release === 'ORIGINALS' ? !/^[1-9]$/.test(f.originals.trim()) : false) return d.fields.originalsWrong;
  return { document_id: f.id.trim(), movement_id: movementId, release: f.release, originals: f.release === 'ORIGINALS' ? Number(f.originals) : 0, issue_place: place,
    issued_on: f.on, evidence: file };
}

type CarrierDialog = null | 'record' | 'verify' | 'cancel';

/** An ocean movement's carrier master bill: recorded with its scan, verified by someone other than its recorder,
 * cancelled (never amended). Each dialog is mounted per opening, with its own empty form and file (V2.186's review, M1). */
export function CarrierDocumentSection({ movementId, state }: { movementId: string; state?: string }) {
  const final = state === 'FINAL';
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['carrier-document', movementId], retry: false,
    queryFn: ({ signal }) => getJSON<CarrierDocument>(`/v1/movements/${enc(movementId)}/carrier-document`, signal) });
  const [dialog, setDialog] = useState<CarrierDialog>(null);
  const none = q.isError && (q.error as { problem?: { status?: number } })?.problem?.status === 404;
  const done = () => { void qc.invalidateQueries({ queryKey: ['carrier-document', movementId] }); };
  const x = q.data?.data;
  const issued = x?.state === 'ISSUED';
  // none in force: the movement's read skips a cancelled document, which is recorded again (DOC: never amended)
  const recordable = none;
  const big = 'min-h-11 px-4 text-[15px]';
  const actions = (
    <>
      {recordable && final && allowed('doc:RecordCarrierDocument') && <Button variant="outline" className={big} onClick={() => setDialog('record')}>{c.actions.record}</Button>}
      {/* the recorder is not offered the verification (DOC: DOC_SELF_VERIFICATION; V2.186's review, L7) */}
      {issued && !x?.verified && x?.recorded_by !== actor && allowed('doc:VerifyCarrierDocument') && <Button variant="outline" className={big} onClick={() => setDialog('verify')}>{c.actions.verify}</Button>}
      {issued && allowed('doc:CancelCarrierDocument') && <Button variant="outline" className={big} onClick={() => setDialog('cancel')}>{c.actions.cancel}</Button>}
    </>
  );
  const close = () => setDialog(null);
  return (
    <Section title={c.title} actions={actions}>
      {recordable && state === 'OPEN' && allowed('doc:RecordCarrierDocument') && <p className="text-[13px] text-idpxyz-textMuted">{d.notes.finalFirst}</p>}
      {q.isPending ? <LoadingState title={zhCN.states.loading} /> : none ? <p className="text-idpxyz-textMuted">{c.none}</p> : q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : x && (
        <Facts rows={[
          [c.facts.number, x.number ?? ''],
          [c.facts.kind, `${enums.name('doc.carrier.kind', x.kind)} · ${enums.name('doc.carrier.capacity', x.issuer_capacity)}`],
          [c.facts.carrier, x.carrier_party_id ?? ''],
          [c.facts.release, `${enums.name('doc.release', x.release)}${x.originals ? ` · ${c.facts.originals} ${x.originals}` : ''}`],
          [c.facts.place, x.issue_place ?? ''],
          [c.facts.on, x.issued_on ?? ''],
          [c.facts.state, <Tag key="s" tone={issued ? 'info' : 'neutral'}>{enums.name('doc.carrier.state', x.state)}</Tag>],
          [c.facts.verified, x.verified ? <span key="v">{who(x.verified_by)} · <DateTime at={x.verified_at} /></span> : c.notVerified],
          [c.facts.recorded, <span key="r">{who(x.recorded_by)} · <DateTime at={x.recorded_at} /></span>],
          ...(x.state === 'CANCELLED' ? [[c.facts.cancelled, x.cancel_reason ?? <Unset />] as [string, React.ReactNode]] : []),
        ]} />
      )}
      {dialog === 'record' && <RecordCarrierDialog movementId={movementId} close={close} done={done} />}
      {dialog === 'verify' && x && (
        <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} onDone={done} onReload={done} revision={q.data?.etag} title={c.actions.verify} description={c.notes.verify}
          path={`/v1/carrier-documents/${enc(x.document_id ?? '')}/verify`} body={() => ({})}>
          <p className="text-[14px]">{c.facts.number}: {x.number}</p>
        </CommandDialog>
      )}
      {dialog === 'cancel' && x && <CancelCarrierDialog document={x} revision={q.data?.etag ?? null} close={close} done={done} />}
    </Section>
  );
}

function RecordCarrierDialog({ movementId, close, done }: { movementId: string; close: () => void; done: () => void }) {
  const enums = useEnums();
  const [f, setF] = useState({ id: newId('CD'), release: 'ORIGINALS', originals: '3', place: '', on: '' });
  const [file, setFile] = useState<Evidence | null>(null);
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} onDone={done} onReload={done} title={c.actions.record} description={c.notes.record}
      path="/v1/carrier-documents" subject={f.id.trim()} body={() => carrierBody(f, movementId, file)}>
      <TextField label={c.fields.id} value={f.id} onChange={(v) => setF({ ...f, id: v })} required maxLength={128} />
      <SelectField label={c.fields.release} value={f.release} onChange={(v) => setF({ ...f, release: v })}
        options={enums.options('doc.release').filter((o) => o.value !== 'CONSIGNEE_NAMED')} />
      {f.release === 'ORIGINALS' && <TextField label={c.fields.originals} value={f.originals} onChange={(v) => setF({ ...f, originals: v })} required maxLength={1} />}
      <TextField label={c.fields.place} value={f.place} onChange={(v) => setF({ ...f, place: v.toUpperCase() })} required maxLength={5} />
      <div className="flex flex-col gap-1">
        <label htmlFor="carrier-issued-on" className="text-[14px]">{c.fields.on}</label>
        <input id="carrier-issued-on" type="date" value={f.on} onChange={(e) => setF({ ...f, on: e.target.value })} className="min-h-11 border border-idpxyz-border rounded px-2 text-[15px] bg-idpxyz-editor" />
      </div>
      <EvidenceFileField module="DOC" onChange={setFile} />
    </CommandDialog>
  );
}

function CancelCarrierDialog({ document, revision, close, done }: { document: CarrierDocument; revision: string | null; close: () => void; done: () => void }) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} onDone={done} onReload={done} revision={revision} title={c.actions.cancel} description={c.notes.cancel}
      path={`/v1/carrier-documents/${enc(document.document_id ?? '')}/cancel`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
      <TextField label={c.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
    </CommandDialog>
  );
}

type Summary = components['schemas']['doc.DocumentSummary'];

/** A shipment's documents on its page (V2.186, 十七 14), each linked. */
export function ShipmentDocuments({ id }: { id: string }) {
  const enums = useEnums();
  const q = useQuery({ queryKey: ['documents', 'of-shipment', id], queryFn: async ({ signal }) => (await getJSON<{ items?: Summary[] }>(`/v1/shipments/${enc(id)}/documents`, signal)).data.items ?? [] });
  return (
    <Section title={zhCN.menu.items.documents}>
      {q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : (
        <DataTable caption={zhCN.menu.items.documents} rows={q.data ?? []} rowKey={(r) => r.document_id ?? ''}
          columns={[
            { id: 'number', header: d.cols.number, accessorFn: (r) => r.number ?? '', cell: (x) => <Link to="/documents/$id" params={{ id: x.row.original.document_id ?? '' }} className="text-idpxyz-accent underline">{x.row.original.number || x.row.original.document_id}</Link> },
            { id: 'kind', header: d.cols.kind, accessorFn: (r) => enums.name('doc.kind', r.kind) },
            { id: 'state', header: d.cols.state, accessorFn: (r) => enums.name('doc.state', r.state) },
            { id: 'versions', header: d.cols.versions, accessorFn: (r) => r.latest_version ?? 0, cell: (x) => `${x.row.original.current_version || '-'} / ${x.row.original.latest_version ?? 0}` },
          ]} />
      )}
    </Section>
  );
}
