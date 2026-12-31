import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, ListLayout, newId, usePaged } from '../../components/Lists';
import { useSettled } from '../../components/useSettled';
import { saveBase64 } from '../../components/Pdf';
import { DocumentCustoms } from '../customs/shipment';

// 单证台 (验收标准_阶段11_界面.md 十七 6–11; F9): the tenant's HAWBs, MAWBs, HBLs and house sea waybills, and the page of
// one: its versions and their content, the PDF of each, the steps DOC takes (refresh, approval by another person, the
// orders' party locks, issue, amendments, cancellation), the originals of an HBL, the dispatches and a sea bill's
// pending items. A draft starts on the air or ocean movement's page (DraftDocumentDialog).

/** A dialog's key, so that each opens fresh (as movements/air's dialogKey; imported from there it would make a cycle). */
const dialogKey = (x: unknown): string => (x === null ? '' : typeof x === 'string' ? x : JSON.stringify(x));
const d = zhCN.docs;
const enc = encodeURIComponent;
type Row = components['schemas']['doc.DocumentRow'];
type Doc = components['schemas']['doc.TransportDocument'];
type Version = components['schemas']['doc.DocumentVersion'];
type Content = components['schemas']['doc.DocumentContent'];
type Original = components['schemas']['doc.Original'];
type Dispatch = components['schemas']['doc.DocumentDispatch'];
type Pending = components['schemas']['doc.PendingItem'];
type Party = components['schemas']['doc.Party'];

export const isSeaKind = (kind?: string) => kind === 'HBL' || kind === 'HOUSE_SEA_WAYBILL';

export function docTone(state?: string): 'neutral' | 'info' | 'warning' | 'danger' {
  return state === 'ISSUED' || state === 'SURRENDERED' ? 'info' : state === 'CANCELLED' ? 'neutral' : 'warning';
}

export interface DocumentsSearch {
  kind?: string;
  state?: string;
  consolidation?: string;
  shipment?: string;
  number?: string;
  entity?: string;
}

export function documentsParams(s: DocumentsSearch): Record<string, string> {
  return { kind: s.kind ?? '', state: s.state ?? '', consolidation_id: (s.consolidation ?? '').trim(), shipment_id: (s.shipment ?? '').trim(),
    number_starts_with: (s.number ?? '').trim().toUpperCase(), legal_entity_id: (s.entity ?? '').trim() };
}

export const documentsCSVHeader = [d.cols.number, d.cols.kind, d.cols.state, d.cols.latest, d.cols.shipment, d.cols.consolidation, d.cols.movement, d.cols.legalEntity, d.cols.versions, d.cols.created, d.cols.id];
export function documentsCSVCells(r: Row): unknown[] {
  return [r.number, r.kind, r.state, r.latest_status, r.shipment_id ?? '', r.consolidation_id, r.movement_id, r.legal_entity_id, `${r.current_version ?? 0}/${r.latest_version ?? 0}`,
    r.created_at, r.document_id];
}

/** What a document's state says, with an amendment told awaiting its approval or approved. */
export function stateText(name: (field: string, v?: string) => string, state?: string, latest?: string): string {
  if (state === 'AMENDING') return `${name('doc.state', state)} · ${latest === 'APPROVED' ? d.amendingApproved : d.amendingUnapproved}`;
  return name('doc.state', state);
}

export function DocumentsPage() {
  const search = useSearch({ strict: false }) as DocumentsSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const [typed, setTyped] = useState({ consolidation: search.consolidation ?? '', shipment: search.shipment ?? '', number: search.number ?? '', entity: search.entity ?? '' });
  const list = usePaged<Row>('documents', '/v1/document-summaries', documentsParams(search));
  const set = (patch: Partial<DocumentsSearch>) => void navigate({ to: '/documents', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const link = 'text-idpxyz-accent underline';
  const columns = useMemo<Column<Row>[]>(
    () => [
      { id: 'number', header: d.cols.number, accessorFn: (r) => r.number ?? '', cell: (x) => <Link to="/documents/$id" params={{ id: x.row.original.document_id ?? '' }} className={link}>{x.row.original.number}</Link> },
      { id: 'kind', header: d.cols.kind, accessorFn: (r) => enums.name('doc.kind', r.kind) },
      { id: 'state', header: d.cols.state, accessorFn: (r) => stateText(enums.name, r.state, r.latest_status),
        cell: (x) => <Tag tone={docTone(x.row.original.state)}>{stateText(enums.name, x.row.original.state, x.row.original.latest_status)}</Tag> },
      { id: 'shipment', header: d.cols.shipment, accessorFn: (r) => r.shipment_id ?? '', cell: (x) => (x.row.original.shipment_id ? <Link to="/shipments/$id" params={{ id: x.row.original.shipment_id }} className={link}>{x.row.original.shipment_id}</Link> : <Unset />) },
      { id: 'consolidation', header: d.cols.consolidation, accessorFn: (r) => r.consolidation_id ?? '', cell: (x) => <Link to="/consolidations/$id" params={{ id: x.row.original.consolidation_id ?? '' }} className={link}>{x.row.original.consolidation_id}</Link> },
      { id: 'legalEntity', header: d.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'versions', header: d.cols.versions, accessorFn: (r) => r.latest_version ?? 0, cell: (x) => `${x.row.original.current_version || '-'} / ${x.row.original.latest_version ?? 0}` },
      { id: 'created', header: d.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (x) => <DateTime at={x.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={d.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterSelect label={d.cols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('doc.kind')} />
          <FilterSelect label={d.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('doc.state')} />
          <FilterText label={d.cols.number} value={typed.number} onChange={(v) => setTyped((t) => ({ ...t, number: v }))} />
          <FilterText label={d.cols.shipment} value={typed.shipment} onChange={(v) => setTyped((t) => ({ ...t, shipment: v }))} />
          <FilterText label={d.cols.consolidation} value={typed.consolidation} onChange={(v) => setTyped((t) => ({ ...t, consolidation: v }))} />
          <FilterText label={d.cols.legalEntity} value={typed.entity} onChange={(v) => setTyped((t) => ({ ...t, entity: v }))} />
        </FilterForm>
      }
      actions={<Link to="/issuance-authorities" className="min-h-11 px-4 inline-flex items-center text-[15px] text-idpxyz-accent underline">{d.actions.authorities}</Link>}>
      <DataTable caption={d.title} columns={columns} rows={list.rows} rowKey={(r) => r.document_id ?? ''} more={list.more} widthsKey="documents"
        csv={{ name: `${d.title}.csv`, header: documentsCSVHeader, cells: documentsCSVCells }} />
    </ListLayout>
  );
}

// --- the release a sea house bill is drawn, refreshed or amended with ---

export interface ReleaseForm {
  release: string; // EXPRESS or ORIGINALS for an HBL; a house sea waybill is SEA_WAYBILL, an air document none
  originals: string;
}

/** The release fields of a body: an HBL's EXPRESS with no originals or ORIGINALS with 1 to 9; a house sea waybill's
 * SEA_WAYBILL with none; none for an air document (DOC: CONSIGNEE_NAMED by itself). */
export function releaseBody(kind: string, f: ReleaseForm): Record<string, unknown> | string {
  if (kind === 'HOUSE_SEA_WAYBILL') return { release: 'SEA_WAYBILL', originals: 0 };
  if (kind !== 'HBL') return {};
  if (f.release === 'ORIGINALS') {
    if (!/^[1-9]$/.test(f.originals.trim())) return d.fields.originalsWrong;
    return { release: 'ORIGINALS', originals: Number(f.originals) };
  }
  return { release: 'EXPRESS', originals: 0 };
}

function ReleaseFields({ kind, value, onChange }: { kind: string; value: ReleaseForm; onChange: (v: ReleaseForm) => void }) {
  const enums = useEnums();
  if (kind !== 'HBL') return null;
  return (
    <>
      <SelectField label={d.fields.release} value={value.release} onChange={(v) => onChange({ ...value, release: v })}
        options={enums.options('doc.release').filter((o) => o.value === 'EXPRESS' || o.value === 'ORIGINALS')} />
      {value.release === 'ORIGINALS' && <TextField label={d.fields.originals} value={value.originals} onChange={(v) => onChange({ ...value, originals: v })} required maxLength={1} />}
    </>
  );
}

/** A draft's body: the movement's facts and the orders' parties give the rest. */
export function draftBody(f: { id: string; kind: string; movement: string; shipment: string; payment: string; handling: string; agent: string } & ReleaseForm): Record<string, unknown> | string {
  const m = missing([[d.fields.id, f.id], [d.fields.payment, f.payment], ...(f.kind === 'MAWB' ? [[d.fields.agent, f.agent] as [string, string]] : [])]);
  if (m) return m;
  if ([...f.handling].length > 500) return zhCN.command.tooLong(d.fields.handling, 500);
  const release = releaseBody(f.kind, f);
  if (typeof release === 'string') return release;
  return { document_id: f.id.trim(), kind: f.kind, movement_id: f.movement, ...(f.kind !== 'MAWB' ? { shipment_id: f.shipment } : { agent_party_id: f.agent.trim() }),
    payment_indicator: f.payment, ...(f.handling.trim() ? { handling_information: f.handling.trim() } : {}), ...release };
}

/** Drafts a HAWB or MAWB on an air movement, an HBL or house sea waybill on an ocean movement ('SEA'), then opens it. */
export function DraftDocumentDialog({ kind, movement, shipment = '', onClose }: { kind: 'HAWB' | 'MAWB' | 'SEA'; movement: string; shipment?: string; onClose: () => void }) {
  const enums = useEnums();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [f, setF] = useState({ id: newId('D'), kind: kind === 'SEA' ? 'HBL' : kind, movement, shipment, payment: 'PREPAID', handling: '', agent: '', release: 'EXPRESS', originals: '3' });
  const title = kind === 'MAWB' ? d.actions.draftMAWB : kind === 'HAWB' ? d.actions.draftHAWB : d.actions.draftHBL;
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={title} description={d.notes.draft} path="/v1/documents" subject={f.id.trim()}
      body={() => draftBody(f)}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['documents'] }); void navigate({ to: '/documents/$id', params: { id: f.id.trim() } }); }}>
      <TextField label={d.fields.id} value={f.id} onChange={(v) => setF({ ...f, id: v })} required maxLength={128} />
      {kind === 'SEA' && (
        <SelectField label={d.fields.seaKind} value={f.kind} onChange={(v) => setF({ ...f, kind: v })} options={enums.options('doc.kind').filter((o) => isSeaKind(o.value))} />
      )}
      {f.kind !== 'MAWB' && <p className="text-[14px]">{d.cols.shipment}: {f.shipment}</p>}
      {f.kind === 'MAWB' && <TextField label={d.fields.agent} hint={d.fields.agentHint} value={f.agent} onChange={(v) => setF({ ...f, agent: v })} required maxLength={128} />}
      <SelectField label={d.fields.payment} value={f.payment} onChange={(v) => setF({ ...f, payment: v })} options={enums.options('doc.payment')} />
      <ReleaseFields kind={f.kind} value={f} onChange={(v) => setF({ ...f, ...v })} />
      <TextField label={d.fields.handling} hint={d.fields.handlingHint} value={f.handling} onChange={(v) => setF({ ...f, handling: v })} maxLength={500} />
    </CommandDialog>
  );
}

// --- one document ---

/** The latest record of each original (a history of records, the highest number standing), by version then serial. */
export function originalsNow(items: Original[]): Original[] {
  const latest = new Map<string, Original>();
  for (const o of items) {
    const k = `${o.version}|${o.serial}`;
    const seen = latest.get(k);
    if (!seen || (o.record ?? 0) > (seen.record ?? 0)) latest.set(k, o);
  }
  return [...latest.values()].sort((a, b) => (a.version ?? 0) - (b.version ?? 0) || (a.serial ?? 0) - (b.serial ?? 0));
}

/** The steps DOC takes in a document's state (its latest version's status telling an amendment approved or not). */
export function docSteps(x: { state?: string; kind?: string }, latest?: { status?: string; drafted_by?: string }, actor = '', ownApproval = false) {
  const st = x.state ?? '';
  const unapproved = st === 'DRAFT' || (st === 'AMENDING' && latest?.status === 'DRAFT');
  return {
    refresh: st === 'DRAFT' || st === 'APPROVED' || st === 'AMENDING',
    approve: unapproved && (latest?.drafted_by !== actor || ownApproval),
    issue: st === 'APPROVED',
    amend: st === 'ISSUED',
    issueAmendment: st === 'AMENDING' && latest?.status === 'APPROVED',
    abandon: st === 'AMENDING',
    cancel: st !== 'CANCELLED' && st !== '',
    dispatch: st !== 'CANCELLED' && st !== '',
  };
}

type DocDialog = null | 'refresh' | 'approve' | 'issue' | 'amend' | 'issueAmendment' | 'abandon' | 'cancel' | 'surrender' | 'dispatch' | { returnSerial: number };

const kg = (grams?: number) => (grams ? `${(grams / 1000).toLocaleString('zh-CN', { maximumFractionDigits: 3 })} kg` : '');
const cbm = (cm3?: number) => (cm3 ? `${(cm3 / 1_000_000).toLocaleString('zh-CN', { maximumFractionDigits: 3 })} m³` : '');

export function DocumentPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const qc = useQueryClient();
  const doc = useQuery({ queryKey: ['document', id], queryFn: ({ signal }) => getJSON<Doc>(`/v1/documents/${enc(id)}`, signal) });
  const latestNo = doc.data?.data.latest_version ?? 0;
  const latest = useQuery({ queryKey: ['document-version', id, latestNo], enabled: latestNo > 0,
    queryFn: ({ signal }) => getJSON<Version>(`/v1/documents/${enc(id)}/versions/${latestNo}`, signal) });
  // an amendment starts from the valid issued version, not a discarded draft (V2.186's review, M2)
  const currentNo = doc.data?.data.current_version ?? 0;
  const current = useQuery({ queryKey: ['document-version', id, currentNo], enabled: currentNo > 0,
    queryFn: ({ signal }) => getJSON<Version>(`/v1/documents/${enc(id)}/versions/${currentNo}`, signal) });
  const [dialog, setDialog] = useState<DocDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['document', id] });
    void qc.invalidateQueries({ queryKey: ['document-version', id] });
    void qc.invalidateQueries({ queryKey: ['document-originals', id] });
    void qc.invalidateQueries({ queryKey: ['document-dispatches', id] });
    void qc.invalidateQueries({ queryKey: ['document-pending', id] });
    void qc.invalidateQueries({ queryKey: ['documents'] });
  };
  if (doc.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (doc.isError) return <div className="p-4"><ProblemView error={doc.error} onRetry={() => void doc.refetch()} /></div>;
  const x = doc.data.data;
  const st = x.state ?? '';
  const versions = x.versions ?? [];
  const last = versions.at(-1);
  const steps = docSteps(x, last, actor, allowed('doc:ApproveOwnTransportDocument'));
  const big = 'min-h-11 px-4 text-[15px]';
  const action = (label: string, perm: string, dlg: DocDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className={big} onClick={() => setDialog(dlg)}>{label}</Button> : null;
  const content = latest.data?.data.doc;
  const house = x.kind !== 'MAWB';
  const originalsRelease = isSeaKind(x.kind) && x.current_version ? true : false;
  const movementLink = isSeaKind(x.kind)
    ? <Link key="m" to="/ocean-movements/$id" params={{ id: x.movement_id ?? '' }} className="text-idpxyz-accent underline">{x.movement_id}</Link>
    : <Link key="m" to="/air-movements/$id" params={{ id: x.movement_id ?? '' }} className="text-idpxyz-accent underline">{x.movement_id}</Link>;
  const tabs = [
    {
      id: 'overview', label: d.tabs.overview,
      content: () => (
        <Section title={d.tabs.overview}>
          <Facts rows={[
            [d.cols.state, <Coded key="s" code={st} name={stateText(enums.name, st, last?.status)} />],
            [d.cols.kind, enums.name('doc.kind', x.kind)],
            [d.cols.number, x.number ?? <Unset />],
            [d.cols.movement, movementLink],
            [d.cols.consolidation, <Link key="c" to="/consolidations/$id" params={{ id: x.consolidation_id ?? '' }} className="text-idpxyz-accent underline">{x.consolidation_id}</Link>],
            [d.cols.shipment, x.shipment_id ? <Link key="sh" to="/shipments/$id" params={{ id: x.shipment_id }} className="text-idpxyz-accent underline">{x.shipment_id}</Link> : <Unset />],
            [d.cols.legalEntity, x.legal_entity_id ?? ''],
            [d.facts.current, x.current_version ? String(x.current_version) : <Unset />],
            [d.facts.latest, `${latestNo} · ${enums.name('doc.version.status', last?.status)}`],
            ...(st === 'CANCELLED' ? [[d.facts.cancelReason, x.cancel_reason ?? ''] as [string, string]] : []),
          ]} />
        </Section>
      ),
    },
    { id: 'content', label: d.tabs.content, content: () => <VersionContent id={id} doc={x} /> },
    {
      id: 'versions', label: d.tabs.versions,
      content: () => (
        <Section title={d.tabs.versions}>
          <DataTable caption={d.tabs.versions} rows={versions} rowKey={(v) => String(v.version)}
            columns={[
              { id: 'version', header: d.verCols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
              { id: 'status', header: d.verCols.status, accessorFn: (v) => enums.name('doc.version.status', v.status) },
              { id: 'drafted', header: d.verCols.drafted, accessorFn: (v) => v.drafted_at ?? '', cell: (c) => <span>{who(c.row.original.drafted_by)} · <DateTime at={c.row.original.drafted_at} /></span> },
              { id: 'approved', header: d.verCols.approved, accessorFn: (v) => v.approved_at ?? '',
                cell: (c) => (c.row.original.approved_by ? <span>{who(c.row.original.approved_by)}{c.row.original.self_approved ? d.verCols.self : ''} · <DateTime at={c.row.original.approved_at} /></span> : <Unset />) },
              { id: 'issued', header: d.verCols.issued, accessorFn: (v) => v.issued_at ?? '',
                cell: (c) => (c.row.original.issued_by ? <span>{who(c.row.original.issued_by)} · <DateTime at={c.row.original.issued_at} /></span> : <Unset />) },
              { id: 'credit', header: d.verCols.credit, accessorFn: (v) => (v.credit_basis ? `${enums.name('doc.credit_basis', v.credit_basis)}${v.credit_override_reason ? ` · ${v.credit_override_reason}` : ''}` : '') },
              { id: 'reason', header: d.verCols.reason, accessorFn: (v) => [v.reason, v.discard_reason].filter(Boolean).join(zhCN.sep) },
            ]} />
        </Section>
      ),
    },
    ...(house ? [{ id: 'orders', label: d.tabs.orders, content: () => <OrderLocks document={x} orders={content?.orders ?? []} onDone={refresh} /> }] : []),
    ...(originalsRelease ? [{ id: 'originals', label: d.tabs.originals, content: () => <Originals document={x} onDialog={setDialog} /> }] : []),
    // V2.192: a house document's release case and manifests (二十三 14, 16)
    ...(house && x.shipment_id ? [{ id: 'release', label: zhCN.customs.document.tab, content: () => <DocumentCustoms document={id} shipment={x.shipment_id ?? ''} issued={st === 'ISSUED' || st === 'SURRENDERED'} /> }] : []),
    { id: 'dispatches', label: d.tabs.dispatches, content: () => <Dispatches document={x} action={action(d.actions.dispatch, 'doc:PrepareDocumentDispatch', 'dispatch', steps.dispatch)} /> },
    ...(isSeaKind(x.kind) ? [{ id: 'pending', label: d.tabs.pending, content: () => <PendingItems id={id} /> }] : []),
  ];
  return (
    <>
      <DetailPage back={{ to: '/documents', label: d.title }} title={x.number || id}
        subtitle={`${enums.name('doc.kind', x.kind)} · ${x.shipment_id || x.consolidation_id || ''}`}
        status={<Tag tone={docTone(st)}>{stateText(enums.name, st, last?.status)}</Tag>}
        actions={[
          // offered once the version they start from is read, so that its entries are what the form sends (V2.186's review, L3)
          action(d.actions.refresh, 'doc:RefreshDocumentDraft', 'refresh', steps.refresh && !!content),
          action(d.actions.approve, 'doc:ApproveTransportDocument', 'approve', steps.approve),
          action(d.actions.issue, 'doc:IssueTransportDocument', 'issue', steps.issue),
          action(d.actions.amend, 'doc:OpenDocumentAmendment', 'amend', steps.amend && !!current.data),
          action(d.actions.issueAmendment, 'doc:IssueDocumentAmendment', 'issueAmendment', steps.issueAmendment),
          action(d.actions.abandon, 'doc:AbandonDocumentAmendment', 'abandon', steps.abandon),
          action(d.actions.cancel, 'doc:CancelTransportDocument', 'cancel', steps.cancel),
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : tabs[0]?.id}
        onTab={(t) => void navigate({ to: '/documents/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true })} />
      <DocCommands key={dialogKey(dialog)} document={x} content={dialog === 'amend' ? current.data?.data.doc : content} revision={doc.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

function PartyView({ p }: { p?: Party | null }) {
  if (!p) return <Unset />;
  if (p.to_order) return <span>{d.content.toOrder} {p.to_order}</span>;
  const a = p.address;
  const ids = (p.identifiers ?? []).map((i) => (i.none ? `${i.type} ${d.content.noIdentifier}` : `${i.type} ${i.value}`)).join(zhCN.sep);
  return (
    <span className="flex flex-col">
      <span>{zhCN.withNote(p.legal_name ?? '', p.party_id ?? '')}</span>
      {p.english_name && <span>{p.english_name}</span>}
      {a && <span className="text-idpxyz-textMuted">{[...(a.lines ?? []), a.city, a.postcode, a.country_code].filter(Boolean).join(zhCN.sep)}</span>}
      {ids && <span className="text-idpxyz-textMuted">{d.content.identifiers}: {ids}</span>}
    </span>
  );
}

/** A version's content as DOC wrote it, any version chosen; its PDF (watermarked unless issued). */
function VersionContent({ id, doc }: { id: string; doc: Doc }) {
  const enums = useEnums();
  const versions = doc.versions ?? [];
  const [ver, setVer] = useState(String(doc.current_version || doc.latest_version || 0));
  const v = useQuery({ queryKey: ['document-version', id, Number(ver)], queryFn: ({ signal }) => getJSON<Version>(`/v1/documents/${enc(id)}/versions/${enc(ver)}`, signal) });
  const [pdfError, setPdfError] = useState<unknown>(null);
  const pdf = async () => {
    setPdfError(null);
    try {
      const r = await getJSON<{ pdf?: string; version?: number; status?: string }>(`/v1/documents/${enc(id)}/versions/${enc(ver)}/pdf`);
      saveBase64(`${doc.number || id}-v${r.data.version ?? ver}.pdf`, r.data.pdf ?? '');
    } catch (err) {
      setPdfError(err);
    }
  };
  const c: Content | undefined = v.data?.data.doc;
  return (
    <>
      <Section title={d.tabs.content} actions={<Button variant="outline" className="min-h-11 px-4 text-[15px]" onClick={() => void pdf()}>{d.content.pdf}</Button>}>
        <SelectField label={d.content.version} value={ver} onChange={setVer}
          options={versions.map((s) => ({ value: String(s.version), label: `${s.version} · ${enums.name('doc.version.status', s.status)}` }))} />
        <p className="text-[13px] text-idpxyz-textMuted">{d.content.pdfNote}</p>
        {pdfError ? <ProblemView error={pdfError} /> : null}
        {v.isPending ? <LoadingState title={zhCN.states.loading} /> : v.isError ? <ProblemView error={v.error} onRetry={() => void v.refetch()} /> : c && (
          <Facts rows={[
            [d.facts.issuer, `${c.issuer?.name ?? ''} · ${enums.name('doc.issuer_capacity', c.issuer_capacity)}`],
            [d.facts.issuePlace, c.issue_place?.iata || c.issue_place?.code || ''],
            [d.facts.payment, enums.name('doc.payment', c.payment_indicator)],
            [d.facts.release, c.release_type ? `${enums.name('doc.release', c.release_type)}${c.originals ? ` · ${d.facts.originals} ${c.originals}` : ''}` : <Unset />],
            ...(c.mawb ? [[d.facts.master, c.mawb] as [string, string]] : c.master_bill_number ? [[d.facts.master, c.master_bill_number] as [string, string]] : []),
            [d.facts.source, `${c.source?.movement_id ?? ''} · ${c.source?.version ?? ''}`],
            ...(c.handling_information ? [[d.facts.handling, c.handling_information] as [string, string]] : []),
          ]} />
        )}
      </Section>
      {c && (
        <>
          <Section title={d.content.parties}>
            <Facts rows={[
              [d.content.shipper, <PartyView key="s" p={c.shipper} />],
              [d.content.consignee, <PartyView key="c" p={c.consignee} />],
              [d.content.notify, <PartyView key="n" p={c.notify_party} />],
            ]} />
          </Section>
          <Section title={d.content.routing}>
            <Facts rows={isSeaKind(c.kind) ? [
              [d.content.vessel, c.vessel ?? ''], [d.content.voyage, c.voyage ?? ''],
              [d.content.receipt, c.place_of_receipt ?? ''], [d.content.pol, c.port_of_loading ?? ''], [d.content.pod, c.port_of_discharge ?? ''],
              [d.content.onBoard, c.on_board_at ? <DateTime key="ob" at={c.on_board_at} /> : <Unset />],
            ] : [
              [d.content.origin, c.origin?.iata || c.origin?.code || ''], [d.content.destination, c.destination?.iata || c.destination?.code || ''],
              [d.content.flights, (c.flights ?? []).map((f) => `${f.flight} ${f.from?.iata ?? ''}-${f.to?.iata ?? ''}`).join(zhCN.sep)],
            ]} />
          </Section>
          <Section title={d.content.cargo}>
            <Facts rows={[
              [d.content.pieces, String(c.cargo?.pieces ?? 0)], [d.content.gross, kg(c.cargo?.gross_weight_grams)], [d.content.volume, cbm(c.cargo?.volume_cubic_centimetres)],
              ...(c.cargo?.chargeable_weight_grams ? [[d.content.chargeable, kg(c.cargo.chargeable_weight_grams)] as [string, string]] : []),
            ]} />
            <DataTable caption={d.content.lines} rows={c.cargo?.lines ?? []} rowKey={(l) => `${l.order_id}|${l.hawb}|${l.goods_description}`}
              columns={[
                { id: 'goods', header: d.content.goods, accessorFn: (l) => l.goods_description ?? '' },
                { id: 'pieces', header: d.content.pieces, accessorFn: (l) => l.pieces ?? 0, sortFn: 'basic' },
                { id: 'package', header: d.content.packageType, accessorFn: (l) => l.package_type ?? '' },
                { id: 'gross', header: d.content.gross, accessorFn: (l) => kg(l.gross_weight_grams) },
              ]} />
            {(c.containers ?? []).length > 0 && (
              <DataTable caption={d.content.containers} rows={c.containers ?? []} rowKey={(k) => k.number ?? ''}
                columns={[
                  { id: 'number', header: d.content.containers, accessorFn: (k) => `${k.number} ${k.size_type ?? ''}` },
                  { id: 'seal', header: d.content.seal, accessorFn: (k) => k.seal_number ?? '' },
                  { id: 'packs', header: d.content.pieces, accessorFn: (k) => k.packs ?? 0, sortFn: 'basic' },
                  { id: 'gross', header: d.content.gross, accessorFn: (k) => kg(k.gross_weight_grams) },
                ]} />
            )}
          </Section>
        </>
      )}
    </>
  );
}

type OrderParties = components['schemas']['com.OrderParties'];

/** The house's orders (from the latest version) and their party locks: a document is issued only with every order
 * locked by it; a lock is the order's (If-Match: the order's revision). */
function OrderLocks({ document, orders, onDone }: { document: Doc; orders: { order_id?: string }[]; onDone: () => void }) {
  return (
    <Section title={d.tabs.orders}>
      <p className="text-[13px] text-idpxyz-textMuted">{d.notes.lock}</p>
      <ul className="flex flex-col gap-2">
        {orders.map((o) => <OrderLock key={o.order_id} document={document} orderId={o.order_id ?? ''} onDone={onDone} />)}
      </ul>
    </Section>
  );
}

function OrderLock({ document, orderId, onDone }: { document: Doc; orderId: string; onDone: () => void }) {
  const allowed = useCan();
  const qc = useQueryClient();
  const order = useQuery({ queryKey: ['order', orderId], queryFn: ({ signal }) => getJSON<{ order_id?: string; revision?: number }>(`/v1/orders/${enc(orderId)}`, signal) });
  const parties = useQuery({ queryKey: ['order-parties', orderId], queryFn: ({ signal }) => getJSON<OrderParties>(`/v1/orders/${enc(orderId)}/parties`, signal) });
  const [open, setOpen] = useState<null | 'lock' | 'unlock'>(null);
  const locks = parties.data?.data.locks ?? [];
  const mine = locks.some((k) => k.holder_id === document.document_id);
  const others = locks.filter((k) => k.holder_id !== document.document_id).map((k) => k.holder_id ?? '');
  const done = () => {
    void qc.invalidateQueries({ queryKey: ['order', orderId] });
    void qc.invalidateQueries({ queryKey: ['order-parties', orderId] });
    onDone();
  };
  const live = document.state !== 'CANCELLED';
  return (
    <li className="flex flex-wrap items-center gap-3 border border-idpxyz-border rounded px-3 py-2">
      <Link to="/orders/$id" params={{ id: orderId }} className="text-idpxyz-accent underline">{orderId}</Link>
      <span role="status">{mine ? d.orderCols.mine : others.length ? d.orderCols.other(others.join(zhCN.sep)) : d.orderCols.none}</span>
      {live && !mine && allowed('com:LockOrderParties') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setOpen('lock')}>{d.actions.lock}</Button>}
      {mine && allowed('com:ReleaseOrderPartyLock') && <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setOpen('unlock')}>{d.actions.unlock}</Button>}
      {open && (
        <CommandDialog key={open} open onOpenChange={(o) => { if (!o) setOpen(null); }} revision={order.data?.etag} onDone={done} onReload={done}
          title={`${open === 'lock' ? d.actions.lock : d.actions.unlock} ${orderId}`} description={open === 'lock' ? d.notes.lock : d.notes.unlock}
          path={`/v1/orders/${enc(orderId)}/party-locks${open === 'unlock' ? '/release' : ''}`} body={() => ({ holder_id: document.document_id })}>
          <p className="text-[14px]">{d.cols.number}: {document.number}</p>
        </CommandDialog>
      )}
    </li>
  );
}

function Originals({ document, onDialog }: { document: Doc; onDialog: (d: DocDialog) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const id = document.document_id ?? '';
  const q = useQuery({ queryKey: ['document-originals', id], queryFn: async ({ signal }) => (await getJSON<{ items?: Original[] }>(`/v1/documents/${enc(id)}/originals`, signal)).data.items ?? [] });
  const now = originalsNow(q.data ?? []).filter((o) => o.version === document.current_version);
  const issued = document.state === 'ISSUED';
  return (
    <Section title={d.tabs.originals} actions={issued && now.length > 0 && allowed('doc:SurrenderOriginals')
      ? <Button variant="outline" className="min-h-11 px-4 text-[15px]" onClick={() => onDialog('surrender')}>{d.actions.surrender}</Button> : undefined}>
      {q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : (
        <DataTable caption={d.tabs.originals} rows={now} rowKey={(o) => `${o.version}|${o.serial}`}
          columns={[
            { id: 'version', header: d.origCols.version, accessorFn: (o) => o.version ?? 0, sortFn: 'basic' },
            { id: 'serial', header: d.origCols.serial, accessorFn: (o) => o.serial ?? 0, sortFn: 'basic' },
            { id: 'status', header: d.origCols.status, accessorFn: (o) => enums.name('doc.original.status', o.status) },
            { id: 'by', header: d.origCols.by, accessorFn: (o) => who(o.by) },
            { id: 'at', header: d.origCols.at, accessorFn: (o) => o.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
            { id: 'evidence', header: d.origCols.evidence, accessorFn: (o) => o.evidence ?? '' },
            {
              id: 'actions', header: d.orderCols.actions, enableSorting: false, accessorFn: () => '',
              cell: (c) => (issued && c.row.original.status === 'ISSUED' && allowed('doc:ReturnOriginal')
                ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => onDialog({ returnSerial: c.row.original.serial ?? 0 })}>{d.actions.returnOriginal}</Button> : null),
            },
          ]} />
      )}
    </Section>
  );
}

function Dispatches({ document, action }: { document: Doc; action: React.ReactNode }) {
  const enums = useEnums();
  const id = document.document_id ?? '';
  const q = useQuery({ queryKey: ['document-dispatches', id], queryFn: async ({ signal }) => (await getJSON<{ items?: Dispatch[] }>(`/v1/documents/${enc(id)}/dispatches`, signal)).data.items ?? [] });
  return (
    <Section title={d.tabs.dispatches} actions={action}>
      {q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : (
        <DataTable caption={d.tabs.dispatches} rows={q.data ?? []} rowKey={(x) => x.dispatch_id ?? ''}
          columns={[
            { id: 'id', header: d.dispCols.id, accessorFn: (x) => x.dispatch_id ?? '', cell: (c) => <Link to="/dispatches/$id" params={{ id: c.row.original.dispatch_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.dispatch_id}</Link> },
            { id: 'version', header: d.dispCols.version, accessorFn: (x) => x.version ?? 0, cell: (c) => `${c.row.original.version} · ${enums.name('doc.version.status', c.row.original.version_status)}` },
            { id: 'recipient', header: d.dispCols.recipient, accessorFn: (x) => `${x.recipient?.party_id ?? ''} ${x.recipient?.country ?? ''}` },
            { id: 'role', header: d.dispCols.role, accessorFn: (x) => enums.name('doc.dispatch.role', x.recipient?.role) },
            { id: 'channel', header: d.dispCols.channel, accessorFn: (x) => enums.name('doc.dispatch.channel', x.channel) },
            { id: 'state', header: d.dispCols.state, accessorFn: (x) => enums.name('doc.dispatch.state', x.state) },
            { id: 'prepared', header: d.dispCols.prepared, accessorFn: (x) => x.prepared_at ?? '', cell: (c) => <DateTime at={c.row.original.prepared_at} /> },
          ]} />
      )}
    </Section>
  );
}

function PendingItems({ id }: { id: string }) {
  const enums = useEnums();
  const q = useQuery({ queryKey: ['document-pending', id], queryFn: async ({ signal }) => (await getJSON<{ items?: Pending[] }>(`/v1/documents/${enc(id)}/pending`, signal)).data.items ?? [] });
  return (
    <Section title={d.tabs.pending}>
      {q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : (
        <DataTable caption={d.tabs.pending} rows={q.data ?? []} rowKey={(p) => `${p.kind}`}
          columns={[
            { id: 'kind', header: d.pendCols.kind, accessorFn: (p) => enums.name('doc.pending.kind', p.kind) },
            { id: 'message', header: d.pendCols.message, accessorFn: (p) => p.message ?? '' },
            { id: 'blocking', header: d.pendCols.blocking, accessorFn: (p) => (p.blocking ? '✓' : '') },
          ]} />
      )}
    </Section>
  );
}

/** A reason with the fields a refresh or an amendment may change (empty: as the latest version). */
export function changeBody(kind: string, f: { reason: string; payment: string; handling: string; agent: string; movement?: string } & ReleaseForm, reasonRequired = true): Record<string, unknown> | string {
  const r = reasonRequired ? reasonProblem(f.reason) : null;
  if (r) return r;
  if ([...f.handling].length > 500) return zhCN.command.tooLong(d.fields.handling, 500);
  const release = releaseBody(kind, f);
  if (typeof release === 'string') return release;
  return { reason: f.reason.trim(), ...(f.payment ? { payment_indicator: f.payment } : {}), ...(f.handling.trim() ? { handling_information: f.handling.trim() } : {}),
    ...(kind === 'MAWB' && f.agent.trim() ? { agent_party_id: f.agent.trim() } : {}), ...(isSeaKind(kind) && f.movement?.trim() ? { movement_id: f.movement.trim() } : {}), ...release };
}

function DocCommands({ document, content, revision, dialog, close, done }: { document: Doc; content?: Content; revision: string | null; dialog: DocDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const navigate = useNavigate();
  const id = document.document_id ?? '';
  const kind = document.kind ?? '';
  const base = `/v1/documents/${enc(id)}`;
  const [f, setF] = useState({ reason: '', payment: content?.payment_indicator ?? '', handling: content?.handling_information ?? '', agent: '', movement: '',
    release: content?.release_type === 'ORIGINALS' ? 'ORIGINALS' : 'EXPRESS', originals: String(content?.originals || 3) });
  const [override, setOverride] = useState('');
  const [evidence, setEvidence] = useState('');
  // version 0 is the valid issued one, or the latest when none is issued; only an issued version goes to anyone, a draft
  // or approved one only to the ordering party (DOC; V2.186's review, L6)
  const [send, setSend] = useState({ id: newId('DS'), version: '0', party: '', role: document.current_version ? 'CONSIGNEE' : 'ORDERING_PARTY', channel: 'EMAIL_PDF' });
  const sentStatus = send.version === '0' ? (document.current_version ? 'ISSUED' : (document.versions ?? []).at(-1)?.status) : (document.versions ?? []).find((v) => String(v.version) === send.version)?.status;
  const roles = enums.options('doc.dispatch.role').filter((o) => sentStatus === 'ISSUED' || o.value === 'ORDERING_PARTY');
  const party = useSettled(send.party.trim());
  const recipient = useQuery({ queryKey: ['party', party], enabled: dialog === 'dispatch' && party.length > 1, retry: false,
    queryFn: ({ signal }) => getJSON<{ party_id?: string; legal_name?: string; country_code?: string }>(`/v1/parties/${enc(party)}`, signal) });
  if (dialog === null) return null;
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  const changeFields = (
    <>
      <TextField label={d.fields.reason} value={f.reason} onChange={(v) => setF({ ...f, reason: v })} required maxLength={500} />
      <SelectField label={d.fields.payment} value={f.payment} onChange={(v) => setF({ ...f, payment: v })} options={enums.options('doc.payment')} />
      <ReleaseFields kind={kind} value={f} onChange={(v) => setF({ ...f, ...v })} />
      {kind === 'MAWB' && <TextField label={d.fields.agent} hint={d.fields.agentHint} value={f.agent} onChange={(v) => setF({ ...f, agent: v })} maxLength={128} />}
      {isSeaKind(kind) && <TextField label={d.fields.otherMovement} hint={d.fields.otherMovementHint} value={f.movement} onChange={(v) => setF({ ...f, movement: v })} maxLength={128} />}
      <TextField label={d.fields.handling} hint={d.fields.handlingHint} value={f.handling} onChange={(v) => setF({ ...f, handling: v })} maxLength={500} />
    </>
  );
  // the credit's override, offered only to whom DOC grants it by name (doc:OverrideCreditCheck)
  const overrideField = allowed('doc:OverrideCreditCheck')
    ? <TextField label={d.fields.override} hint={d.fields.overrideHint} value={override} onChange={setOverride} maxLength={500} /> : null;
  const issueBody = () => (override.trim() ? { credit_override_reason: override.trim() } : {});
  switch (dialog) {
    case 'refresh':
      return <CommandDialog {...common} title={d.actions.refresh} description={d.notes.refresh} path={`${base}/refresh`} body={() => changeBody(kind, f)}>{changeFields}</CommandDialog>;
    case 'amend':
      return <CommandDialog {...common} title={d.actions.amend} description={d.notes.amend} path={`${base}/amendments`} body={() => changeBody(kind, f)}>{changeFields}</CommandDialog>;
    case 'approve':
      return (
        <CommandDialog {...common} title={d.actions.approve} description={d.notes.approve} path={`${base}/approve`} body={() => ({})}>
          <p className="text-[14px]">{d.verCols.version} {document.latest_version}</p>
        </CommandDialog>
      );
    case 'issue':
      return <CommandDialog {...common} title={d.actions.issue} description={d.notes.issue} path={`${base}/issue`} body={issueBody}>{overrideField ?? <></>}</CommandDialog>;
    case 'issueAmendment':
      return <CommandDialog {...common} title={d.actions.issueAmendment} description={d.notes.issueAmendment} path={`${base}/amendments/issue`} body={issueBody}>{overrideField ?? <></>}</CommandDialog>;
    case 'abandon':
      return (
        <CommandDialog {...common} title={d.actions.abandon} description={d.notes.abandon} path={`${base}/amendments/abandon`} body={() => reasonProblem(f.reason) ?? { reason: f.reason.trim() }}>
          <TextField label={d.fields.reason} value={f.reason} onChange={(v) => setF({ ...f, reason: v })} required maxLength={500} />
        </CommandDialog>
      );
    case 'cancel':
      return (
        <CommandDialog {...common} title={d.actions.cancel} description={d.notes.cancel} path={`${base}/cancel`} body={() => reasonProblem(f.reason) ?? { reason: f.reason.trim() }}>
          <TextField label={d.fields.reason} value={f.reason} onChange={(v) => setF({ ...f, reason: v })} required maxLength={500} />
        </CommandDialog>
      );
    case 'surrender':
      return (
        <CommandDialog {...common} title={d.actions.surrender} description={d.notes.surrender} path={`${base}/originals/surrender`}
          body={() => missing([[d.fields.evidence, evidence]]) ?? { evidence: evidence.trim() }}>
          <TextField label={d.fields.evidence} hint={d.fields.evidenceHint} value={evidence} onChange={setEvidence} required maxLength={500} />
        </CommandDialog>
      );
    case 'dispatch':
      return (
        <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} title={d.actions.dispatch} description={d.notes.dispatch} path="/v1/dispatches" subject={send.id.trim()}
          body={() => missing([[d.dispCols.id, send.id], [d.fields.recipient, send.party]]) ?? { dispatch_id: send.id.trim(), document_id: id, version: Number(send.version),
            recipient_party: send.party.trim(), recipient_role: send.role, channel: send.channel }}
          onDone={() => { done(); void navigate({ to: '/dispatches/$id', params: { id: send.id.trim() } }); }}>
          <TextField label={d.dispCols.id} value={send.id} onChange={(v) => setSend({ ...send, id: v })} required maxLength={128} />
          <SelectField label={d.fields.version} value={send.version}
            onChange={(v) => { const status = v === '0' ? (document.current_version ? 'ISSUED' : (document.versions ?? []).at(-1)?.status) : (document.versions ?? []).find((x) => String(x.version) === v)?.status;
              setSend({ ...send, version: v, role: status === 'ISSUED' ? send.role : 'ORDERING_PARTY' }); }}
            options={[{ value: '0', label: d.fields.validVersion }, ...(document.versions ?? []).filter((v) => ['ISSUED', 'DRAFT', 'APPROVED'].includes(v.status ?? ''))
              .map((v) => ({ value: String(v.version), label: `${v.version} · ${enums.name('doc.version.status', v.status)}` }))]} />
          <TextField label={d.fields.recipient} value={send.party} onChange={(v) => setSend({ ...send, party: v })} required maxLength={128}
            hint={recipient.data ? zhCN.withNote(recipient.data.data.legal_name ?? '', recipient.data.data.country_code ?? '') : recipient.isError ? d.fields.recipientUnknown : undefined} />
          <SelectField label={d.fields.role} value={send.role} onChange={(v) => setSend({ ...send, role: v })} options={roles} />
          <SelectField label={d.fields.channel} value={send.channel} onChange={(v) => setSend({ ...send, channel: v })} options={enums.options('doc.dispatch.channel')} />
        </CommandDialog>
      );
    default:
      return (
        <CommandDialog {...common} title={`${d.actions.returnOriginal} ${dialog.returnSerial}`} description={d.notes.returnOriginal} path={`${base}/originals/return`}
          body={() => missing([[d.fields.evidence, evidence]]) ?? { serial: dialog.returnSerial, evidence: evidence.trim() }}>
          <TextField label={d.fields.evidence} hint={d.fields.evidenceHint} value={evidence} onChange={setEvidence} required maxLength={500} />
        </CommandDialog>
      );
  }
}
