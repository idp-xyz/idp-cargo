import { useMemo, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useBlocker, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { changedField, declarationFields, lineFields } from '../../i18n/customs';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { newId, useCurrencyOptions } from '../../components/Lists';
import { stayed } from '../../shell/tabs';
import { withValue } from '../finance/shared';
import { caseQuery, receiptsQuery, type Declaration } from './case';
import { CaseLink, ConfirmDialog, DocumentLink, Notice, OutcomeDialog, Outcomes, Problems, ShipmentLink, enc, handOverNow, handOverTone, outcomesFor, refreshCustoms, reread, usePdf, type Common, type Tone } from './shared';

// 报关单页 (验收标准_阶段11_界面.md 二十三 9): the declaration data prepared for the broker: each header value with where it came
// from, the fields only the operator fills, the goods lines with their sums against the header, what is missing, the
// versions and their differences, the PDF, and the hand-overs to the broker. CUS reads the facts and decides what is
// complete; the sums here only show a difference while it is typed.

const c = zhCN.customs;
const d = zhCN.customs.declaration;
type Version = components['schemas']['cus.DeclarationVersion'];
type Header = components['schemas']['cus.DeclarationHeader'];
type HeaderKey = keyof Header;
type GoodsLine = components['schemas']['cus.GoodsLine'];
type HandOver = components['schemas']['cus.HandOver'];
type VersionRow = components['schemas']['cus.VersionRow'];
type Dialog = null | 'save' | 'prepare' | 'handOver' | { outcome: HandOver };

/** The header as the paper lists it. */
export const headerOrder: HeaderKey[] = ['exporter_code', 'exporter_name', 'production_unit_code', 'production_unit_name', 'declaring_unit_code', 'declaring_unit_name', 'overseas_consignee', 'overseas_consignee_aeo',
  'customs_of_exit', 'transport_mode', 'conveyance', 'voyage', 'bill_number', 'trade_mode', 'trade_country', 'destination_country', 'port_of_loading', 'port_of_discharge', 'package_type', 'packs', 'gross_kg', 'net_kg',
  'incoterms', 'transaction_mode', 'currency', 'total_amount', 'freight', 'insurance', 'marks'];

/** What only the operator fills, and what they may fill instead of what was read (CUS's DeclarationData). */
export const operatorOnly = ['customs_of_exit', 'trade_mode', 'trade_country', 'destination_country', 'net_kg', 'currency', 'total_amount', 'freight', 'insurance'] as const;
export const overrides = ['production_unit_code', 'production_unit_name', 'overseas_consignee', 'overseas_consignee_aeo', 'transaction_mode', 'package_type', 'marks'] as const;
type EditKey = (typeof operatorOnly)[number] | (typeof overrides)[number];
const editKeys: readonly EditKey[] = [...operatorOnly, ...overrides];
const transactionModes = ['FOB', 'CIF', 'C&F', 'C&I', 'EXW'];

export const lineKeys = ['hs_code', 'name', 'elements', 'quantity', 'unit', 'legal_quantity', 'legal_unit', 'packs', 'gross_kg', 'net_kg', 'unit_price', 'total', 'origin', 'destination', 'source_of_goods'] as const;
export type LineForm = Record<(typeof lineKeys)[number], string>;
export interface DeclarationForm {
  header: Record<EditKey, string>;
  lines: LineForm[];
}

const emptyLine: LineForm = Object.fromEntries(lineKeys.map((k) => [k, ''])) as LineForm;

/** The operator's part of a version: a value read from elsewhere is not the operator's and stays empty. */
export function formOf(v: Pick<Version, 'header' | 'lines'>): DeclarationForm {
  const own = (k: EditKey) => (v.header?.[k]?.source === 'OPERATOR' ? (v.header[k]?.value ?? '') : '');
  return {
    header: Object.fromEntries(editKeys.map((k) => [k, own(k)])) as DeclarationForm['header'],
    lines: (v.lines ?? []).map((l) => Object.fromEntries(lineKeys.map((k) => [k, k === 'packs' ? String(l.packs ?? 0) : String(l[k] ?? '')])) as LineForm),
  };
}

/** The draft's data as CUS takes it: codes in capitals, a line's currency the header's. A message when a line's packs
 * are no whole number; everything else is CUS's to say, so that a draft may be kept unfinished. */
export function dataOf(f: DeclarationForm): Record<string, unknown> | string {
  const upper = new Set<string>(['currency', 'trade_country', 'destination_country', 'origin', 'destination']);
  const tidy = (k: string, v: string) => (upper.has(k) ? v.trim().toUpperCase() : v.trim());
  const header = Object.fromEntries(editKeys.map((k) => [k, tidy(k, f.header[k])]).filter(([, v]) => v !== ''));
  const lines: GoodsLine[] = [];
  for (const [i, l] of f.lines.entries()) {
    const packs = l.packs.trim() || '0';
    if (!/^\d{1,9}$/.test(packs)) return zhCN.finance.titled(d.line(i + 1), d.packsWrong);
    const texts = Object.fromEntries(lineKeys.filter((k) => k !== 'packs').map((k) => [k, tidy(k, l[k])]));
    lines.push({ ...texts, line_no: i + 1, packs: Number(packs), currency: tidy('currency', f.header.currency) });
  }
  return { ...header, lines };
}

/** A decimal with at most places decimals as a whole number of 10^-places; null when it is none. */
export function scaledDecimal(text: string, places: number): bigint | null {
  const m = /^(\d+)(?:\.(\d+))?$/.exec(text.trim());
  if (!m || (m[2] ?? '').length > places) return null;
  return BigInt(m[1]! + (m[2] ?? '').padEnd(places, '0'));
}

function decimalText(n: bigint, places: number): string {
  if (places === 0) return String(n);
  const s = String(n).padStart(places + 1, '0');
  return `${s.slice(0, -places)}.${s.slice(-places)}`.replace(/\.?0+$/, '');
}

export interface Sum {
  what: string;
  /** what the lines come to; null while one of them is no number */
  sum: string | null;
  header: string;
  even: boolean;
}

/** The lines' sums against the header, as CUS compares them when the version is prepared. */
export function sumsOf(f: DeclarationForm, header?: Header): Sum[] {
  const one = (what: keyof LineForm, label: string, places: number, against: string): Sum => {
    let sum: bigint | null = 0n;
    for (const l of f.lines) {
      const n = scaledDecimal(what === 'packs' ? l[what] || '0' : l[what], places);
      sum = n === null || sum === null ? null : sum + n;
    }
    const target = scaledDecimal(against, places);
    return { what: label, sum: sum === null ? null : decimalText(sum, places), header: against, even: sum !== null && target !== null && sum === target };
  };
  return [one('packs', lineFields.packs!, 0, header?.packs?.value ?? ''), one('gross_kg', lineFields.gross_kg!, 3, header?.gross_kg?.value ?? ''),
    one('net_kg', lineFields.net_kg!, 3, f.header.net_kg), one('total', lineFields.total!, 2, f.header.total_amount)];
}

/** What a declaration takes by its latest version and its hand-overs (CUS decides): a version with the broker is not
 * revised, one customs returned is not handed over again. */
export function declarationSteps(x: Pick<Declaration, 'versions' | 'hand_overs'>): { draft: boolean; edit: boolean; prepare: boolean; handOver: boolean; live: boolean; returned: boolean } {
  const last = (x.versions ?? []).at(-1);
  const live = (x.hand_overs ?? []).some((h) => ['SENT', 'ACKNOWLEDGED', 'UNKNOWN'].includes(h.status ?? ''));
  const returned = (x.hand_overs ?? []).some((h) => h.status === 'RETURNED' && h.version === last?.version);
  const draft = last?.status === 'DRAFT';
  return { draft, edit: draft || !live, prepare: draft, handOver: !draft && !live && !returned, live, returned: returned && !draft };
}

export function declarationTone(status?: string): Tone {
  return status === 'RELEASED' || status === 'CLEARED' ? 'info' : status === 'REJECTED' || status === 'WITHDRAWN' ? 'danger' : status === 'DRAFT' ? 'warning' : 'neutral';
}

export const declarationQuery = (id: string) => ({ queryKey: ['cus-declaration', id], queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Declaration>(`/v1/export-declarations/${enc(id)}`, signal) });
const versionQuery = (id: string, version: number, revision: string | null | undefined) => ({
  // a draft changes under its number: it is read again with the declaration's revision
  queryKey: ['cus-version', id, version, revision],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<Version>(`/v1/export-declarations/${enc(id)}/versions/${version}`, signal)).data,
  enabled: version > 0,
});

export function DeclarationPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(declarationQuery(id));
  const x = q.data?.data;
  const last = (x?.versions ?? []).at(-1);
  const latest = useQuery(versionQuery(id, last?.version ?? 0, q.data?.etag));
  const kase = useQuery({ ...caseQuery(x?.case_id ?? ''), enabled: !!x?.case_id });
  const receipts = useQuery({ ...receiptsQuery(x?.case_id ?? ''), enabled: !!x?.case_id });
  const pdf = usePdf();
  const [shown, setShown] = useState('');
  const chosen = Number(shown) || last?.version || 0;
  const other = useQuery(versionQuery(id, chosen, q.data?.etag));
  const [dialog, setDialog] = useState<Dialog>(null);
  const [notice, setNotice] = useState<keyof typeof d.done | null>(null);
  const [submission, setSubmission] = useState('');
  // the form is the operator's until it is saved or put aside; the declaration and the revision it was read at go with it:
  // one typed for another declaration is not this one's (V2.192's review, H1)
  const [typed, setForm] = useState<{ id: string; form: DeclarationForm; revision: string | null } | null>(null);
  const form = typed?.id === id ? typed : null;
  const read = useMemo(() => (latest.data ? formOf(latest.data) : null), [latest.data]);
  const dirty = !!form && !!read && JSON.stringify(form.form) !== JSON.stringify(read);
  // leaving with what is typed asks first, within the UI and out of it; the sign-in's own way out is not held back
  const leaving = useBlocker({
    shouldBlockFn: ({ current, next }) => dirty && next.pathname !== current.pathname && next.pathname !== '/login',
    enableBeforeUnload: () => dirty,
    withResolver: true,
  });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data || !x) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const etag = q.data.etag;

  const may = declarationSteps(x);
  const cancelled = kase.data?.data.status === 'CANCELLED';
  const broker = kase.data?.data.broker_party_id ?? '';
  const versionLabel = (v?: VersionRow) => zhCN.withNote(c.noText(v?.version ?? 0), enums.name('cus.version.status', v?.status));
  const tab = search.tab;
  const setTab = (t: string) => { setNotice(null); void navigate({ to: '/export-declarations/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true }); };
  const act = (label: string, perm: string, dlg: Dialog, when: boolean) =>
    when && !cancelled && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => { setNotice(null); if (dlg === 'handOver') setSubmission(newId('HO')); setDialog(dlg); }}>{label}</Button> : null;
  // a hand-over CUS blocked is recorded under its id: the next one takes another
  const refused: Common['onRefused'] = (p) => { if (p.code === 'CUS_FILING_BLOCKED') { setSubmission(newId('HO')); refreshCustoms(qc); } };
  const common = (path: string, what: keyof typeof d.done, revision: string | null = etag): Common => ({
    open: true, onOpenChange: (v) => { if (!v) setDialog(null); }, path, revision, onReload: () => reread(q.refetch),
    onDone: () => { setNotice(what); setDialog(null); if (what === 'save') setForm(null); refreshCustoms(qc); },
  });
  const says = notice && <Notice>{d.done[notice]}</Notice>;

  const versionPicker = (
    <SelectField label={d.version} value={String(chosen)} onChange={setShown} options={(x.versions ?? []).slice().reverse().map((v) => ({ value: String(v.version), label: versionLabel(v) }))} />
  );
  const shownVersion = (body: (v: Version) => ReactNode) =>
    other.isPending ? <LoadingState title={zhCN.states.loading} /> : other.isError ? <ProblemView error={other.error} onRetry={() => void other.refetch()} /> : body(other.data);

  const content = () => (
    <>
      {says}
      {may.live && <Notice>{d.liveNote}</Notice>}
      {may.returned && <Notice tone="warning">{d.returnedNote}</Notice>}
      <Section title={d.tabs.content} actions={<Button variant="outline" className="text-[14px]" onClick={() => void pdf.save(`/v1/export-declarations/${enc(id)}/versions/${chosen}/pdf`, `${id}-v${chosen}.pdf`)}>{d.pdf}</Button>}>
        {versionPicker}
        <p className="text-[13px] text-idpxyz-textMuted">{d.pdfNote}</p>
        {pdf.problem}
        {shownVersion((v) => (
          <>
            {v.status === 'DRAFT' && (
              <div className="flex flex-col gap-1">
                <h3 className="text-[15px] font-medium">{d.problems}</h3>
                <Problems list={v.problems} none={d.noProblems} />
              </div>
            )}
            {v.document?.document_id && <p>{d.basis}{zhCN.colon}<DocumentLink id={v.document.document_id} text={d.basisOf(v.document.document_id, v.document.version ?? 0)} /></p>}
            <DataTable<{ key: HeaderKey }> caption={d.header} rows={headerOrder.map((key) => ({ key }))} rowKey={(r) => r.key}
              columns={[
                { id: 'field', header: d.changeCols.field, enableSorting: false, accessorFn: (r) => declarationFields[r.key] ?? r.key },
                { id: 'value', header: d.value, enableSorting: false, accessorFn: (r) => headerText(r.key, v.header?.[r.key]?.value, enums.name), cell: (r) => headerText(r.row.original.key, v.header?.[r.row.original.key]?.value, enums.name) || <Unset /> },
                { id: 'source', header: d.source, enableSorting: false, accessorFn: (r) => (v.header?.[r.key]?.value ? enums.name('cus.value.source', v.header[r.key]?.source) : '') },
              ]} />
            <LinesTable lines={v.lines ?? []} />
          </>
        ))}
      </Section>
    </>
  );

  const edit = () => (latest.isPending ? <LoadingState title={zhCN.states.loading} /> : latest.isError ? <ProblemView error={latest.error} onRetry={() => void latest.refetch()} /> : (
    <>
      {says}
      {!may.draft && <Notice>{d.newVersionNote}</Notice>}
      {dirty && form?.revision !== etag && <Notice tone="warning">{d.changedElsewhere}</Notice>}
      <EditForm version={latest.data} value={form?.form ?? read!} onChange={(f) => setForm({ id, form: f, revision: form?.revision ?? etag })} />
      <div className="sticky bottom-0 -mx-4 px-4 py-3 border-t border-idpxyz-border bg-idpxyz-editor flex items-center gap-3">
        <Button variant="default" className="text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => { setNotice(null); setDialog('save'); }}>{may.draft ? d.save : d.newVersion}</Button>
        {dirty && <Button variant="outline" className="text-[14px]" onClick={() => setForm(null)}>{d.discard}</Button>}
        {dirty && <span role="status" className="text-amber-900">{d.unsaved}</span>}
      </div>
    </>
  ));

  const changes = () => (
    <Section title={d.tabs.changes}>
      {versionPicker}
      {shownVersion((v) => ((v.version ?? 1) <= 1 ? <p>{d.firstVersion}</p> : (v.changes ?? []).length === 0 ? <p>{d.noChanges}</p> : (
        <DataTable caption={d.tabs.changes} rows={v.changes ?? []} rowKey={(g) => g.field ?? ''}
          columns={[
            { id: 'field', header: d.changeCols.field, accessorFn: (g) => changedField(g.field ?? '') },
            { id: 'from', header: d.changeCols.from, accessorFn: (g) => changeText(g.field, g.from, enums.name) },
            { id: 'to', header: d.changeCols.to, accessorFn: (g) => changeText(g.field, g.to, enums.name) },
          ]} />
      )))}
    </Section>
  );

  const stay = () => { leaving.reset?.(); stayed(); };
  const answeredBy = (s?: string) => (receipts.data?.data.receipts ?? []).some((r) => r.submission_id === s);
  const handOvers = () => (
    <Section title={d.tabs.handOvers} actions={act(d.handOver, 'cus:HandOverDeclaration', 'handOver', may.handOver)}>
      {says}
      {may.draft && <p className="text-idpxyz-textMuted">{d.draftFirst}</p>}
      {may.returned && <p className="text-amber-900">{d.returnedNote}</p>}
      {(x.hand_overs ?? []).at(-1)?.status === 'BLOCKED' && <Notice tone="danger">{d.blockedNote}</Notice>}
      {(x.hand_overs ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{d.noHandOvers}</p> : (
        <DataTable<HandOver> caption={d.tabs.handOvers} rows={x.hand_overs ?? []} rowKey={(h) => h.submission_id ?? ''}
          columns={[
            { id: 'id', header: d.handOverCols.id, accessorFn: (h) => h.submission_id ?? '' },
            { id: 'version', header: d.handOverCols.version, accessorFn: (h) => h.version ?? 0, sortFn: 'basic' },
            { id: 'broker', header: d.handOverCols.broker, accessorFn: (h) => zhCN.withNote(h.broker_party_id ?? '', h.broker_customs_code ?? '') },
            { id: 'status', header: d.handOverCols.status, accessorFn: (h) => enums.name('cus.hand_over.status', h.status), cell: (v) => <Tag tone={handOverTone(v.row.original.status)}>{enums.name('cus.hand_over.status', v.row.original.status)}</Tag> },
            { id: 'at', header: d.handOverCols.at, accessorFn: (h) => h.sent_at ?? '', cell: (v) => <span>{who(v.row.original.sent_by)} · <DateTime at={v.row.original.sent_at} /></span> },
            { id: 'outcomes', header: d.handOverCols.outcomes, enableSorting: false, accessorFn: () => '', cell: (v) => <Outcomes list={v.row.original.outcomes} block={v.row.original.block_reason} /> },
            { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (v) => (outcomesFor(v.row.original.status, answeredBy(v.row.original.submission_id)).length > 0 ? act(d.outcome, 'cus:RecordHandOverOutcome', { outcome: v.row.original }, receipts.isSuccess) : null) },
          ]} />
      )}
    </Section>
  );

  const versions = () => (
    <Section title={d.tabs.versions}>
      <DataTable<VersionRow> caption={d.tabs.versions} rows={x.versions ?? []} rowKey={(v) => String(v.version)}
        columns={[
          { id: 'version', header: d.versionCols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
          { id: 'state', header: d.versionCols.state, accessorFn: (v) => enums.name('cus.version.status', v.status) },
          { id: 'drafted', header: d.versionCols.drafted, accessorFn: (v) => v.drafted_at ?? '', cell: (v) => <span>{who(v.row.original.drafted_by)} · <DateTime at={v.row.original.drafted_at} /></span> },
          { id: 'prepared', header: d.versionCols.prepared, accessorFn: (v) => v.prepared_at ?? '', cell: (v) => (v.row.original.prepared_by ? <span>{who(v.row.original.prepared_by)} · <DateTime at={v.row.original.prepared_at} /></span> : <Unset />) },
          { id: 'reason', header: d.versionCols.reason, accessorFn: (v) => v.reason ?? '' },
          { id: 'digest', header: d.versionCols.digest, accessorFn: (v) => (v.sha256 ?? '').slice(0, 12) },
        ]} />
    </Section>
  );

  const filing = x.filing;
  const canEdit = may.edit && !cancelled && allowed('cus:SaveDeclarationDraft');
  const tabs = [
    { id: 'content', label: d.tabs.content, content },
    ...(canEdit ? [{ id: 'edit', label: may.draft ? d.tabs.edit : d.newVersion, content: edit }] : []),
    { id: 'changes', label: d.tabs.changes, content: changes },
    { id: 'handOvers', label: d.tabs.handOvers, content: handOvers },
    { id: 'versions', label: d.tabs.versions, content: versions },
  ];
  return (
    <>
      <DetailPage back={{ to: `/customs-cases/${enc(x.case_id ?? '')}`, label: d.of(x.case_id ?? '') }} title={x.declaration_id ?? id}
        subtitle={<span className="flex flex-wrap gap-x-3"><ShipmentLink id={x.shipment_id} /><CaseLink id={x.case_id} tab="receipts" text={zhCN.customs.cases.tabs.receipts} />{filing?.declaration_no && <span>{d.filing.no} {filing.declaration_no}</span>}{filing?.unified_no && <span>{d.filing.unified} {filing.unified_no}</span>}</span>}
        status={<><Tag tone={declarationTone(x.status)}>{enums.name('cus.declaration.status', x.status)}</Tag>{filing?.held && <Tag tone="danger">{d.status.held}</Tag>}{dirty && <Tag tone="warning">{d.unsaved}</Tag>}</>}
        // what is typed and not saved is saved first: a version is prepared as the server has it
        actions={[act(d.prepare, 'cus:PrepareDeclarationVersion', 'prepare', may.prepare && !dirty), act(d.handOver, 'cus:HandOverDeclaration', 'handOver', may.handOver && !dirty)]}
        tabs={tabs} tab={tabs.some((t) => t.id === tab) ? tab : 'content'} onTab={setTab} />
      {dialog === 'save' && read && (
        <SaveDialog common={common(`/v1/export-declarations/${enc(id)}/draft`, 'save', form?.revision ?? etag)} form={form?.form ?? read} next={!may.draft} />
      )}
      {dialog === 'prepare' && <ConfirmDialog common={common(`/v1/export-declarations/${enc(id)}/prepare`, 'prepare')} title={d.prepare} description={d.prepareNote}>{latest.data && <Problems list={latest.data.problems} none={d.noProblems} />}</ConfirmDialog>}
      {dialog === 'handOver' && (
        <CommandDialog {...common(`/v1/export-declarations/${enc(id)}/hand-overs`, 'handOver')} title={d.handOver} submitLabel={d.handOver} description={d.handOverNote(broker, last?.version ?? 0)} onRefused={refused} body={() => ({ submission_id: submission })}>
          <Button variant="outline" className="self-start text-[14px]" onClick={() => void pdf.save(`/v1/export-declarations/${enc(id)}/versions/${last?.version ?? 0}/pdf`, `${id}-v${last?.version ?? 0}.pdf`)}>{d.pdf}</Button>
          {pdf.problem}
        </CommandDialog>
      )}
      {dialog && typeof dialog === 'object' && <OutcomeDialog common={{ ...common(`/v1/hand-overs/${enc(dialog.outcome.submission_id ?? '')}/outcomes`, 'outcome'), onReload: async () => (await Promise.all([reread(q.refetch), receipts.refetch({ throwOnError: true })]))[0] }}
        status={handOverNow(x.hand_overs, dialog.outcome).status} answered={answeredBy(dialog.outcome.submission_id)} note={d.outcomeNote} />}
      {leaving.status === 'blocked' && (
        <Dialog open onOpenChange={(o) => { if (!o) stay(); }}>
          <DialogContent size="sm">
            <DialogHeader><DialogTitle className="text-[16px]">{d.unsaved}</DialogTitle></DialogHeader>
            <DialogBody className="px-5 py-4 text-[14px]"><DialogDescription className="text-[14px]">{d.leaveNote}</DialogDescription></DialogBody>
            <DialogFooter className="flex justify-end gap-2 px-5 py-3 border-t border-idpxyz-border">
              <Button variant="outline" className="text-[14px]" onClick={leaving.proceed}>{d.leave}</Button>
              <Button variant="default" className="text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={stay}>{d.stay}</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

/** A changed value as people read it: a source by its name. */
type Name = (f: string, v?: string | null) => string;

/** A header field's value as shown: the transport mode is a code, the others are what customs reads. */
function headerText(key: string, value: string | undefined, name: Name): string {
  return value && key === 'transport_mode' ? name('transport.mode', value) : (value ?? '');
}

export function changeText(field: string | undefined, value: string | undefined, name: Name): string {
  if (value && field?.endsWith('.source')) return name('cus.value.source', value);
  return headerText(field === 'header.transport_mode.value' ? 'transport_mode' : '', value, name);
}

function SaveDialog({ common, form, next }: { common: Common; form: DeclarationForm; next: boolean }) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={next ? d.newVersion : d.save} description={next ? d.newVersionNote : d.saveNote} submitLabel={next ? d.newVersion : d.save}
      body={() => {
        const data = dataOf(form);
        if (typeof data === 'string') return data;
        return (next ? reasonProblem(reason) : null) ?? { data, ...(next ? { reason: reason.trim() } : {}) };
      }}>
      {next && <ReasonField value={reason} onChange={setReason} maxLength={500} />}
    </CommandDialog>
  );
}

function LinesTable({ lines }: { lines: GoodsLine[] }) {
  if (lines.length === 0) return <p className="text-idpxyz-textMuted">{d.noLines}</p>;
  return (
    <DataTable<GoodsLine> caption={d.lines} rows={lines} rowKey={(l) => String(l.line_no)}
      columns={[
        { id: 'no', header: zhCN.finance.jobs.lineCols.no, accessorFn: (l) => l.line_no ?? 0, sortFn: 'basic' },
        ...[...lineKeys, 'currency' as const].map((k) => ({ id: k, header: lineFields[k] ?? k, enableSorting: false, accessorFn: (l: GoodsLine) => String(l[k] ?? '') })),
      ]} />
  );
}

// --- the form ---

function EditForm({ version, value, onChange }: { version: Version; value: DeclarationForm; onChange: (f: DeclarationForm) => void }) {
  const enums = useEnums();
  const currencies = useCurrencyOptions();
  const h = version.header;
  const setHeader = (k: EditKey, v: string) => onChange({ ...value, header: { ...value.header, [k]: v } });
  const setLine = (i: number, k: keyof LineForm, v: string) => onChange({ ...value, lines: value.lines.map((l, n) => (n === i ? { ...l, [k]: v } : l)) });
  const fixed = headerOrder.filter((k) => !(editKeys as readonly string[]).includes(k));
  /** what stands when the operator leaves it empty */
  const hint = (k: EditKey) => {
    if ((operatorOnly as readonly string[]).includes(k)) return undefined;
    const f = h?.[k];
    if (f?.value && f.source !== 'OPERATOR') return d.fromSource(f.value, enums.name('cus.value.source', f.source));
    return f?.value ? d.keepSource : k === 'overseas_consignee_aeo' ? undefined : d.noSource;
  };
  return (
    <>
      <Section title={d.header}>
        <div className="grid gap-3 max-w-5xl lg:grid-cols-2">
          {editKeys.map((k) => {
            const label = declarationFields[k]!;
            if (k === 'currency') return <SelectField key={k} label={label} value={value.header[k]} onChange={(v) => setHeader(k, v)} empty="" options={withValue(currencies, value.header[k])} />;
            if (k === 'transaction_mode') return <SelectField key={k} label={label} value={value.header[k]} onChange={(v) => setHeader(k, v)} empty="" hint={hint(k)} options={transactionModes.map((m) => ({ value: m, label: m }))} />;
            return <TextField key={k} label={label} value={value.header[k]} onChange={(v) => setHeader(k, v)} hint={hint(k)} maxLength={k === 'marks' ? 400 : 200} />;
          })}
        </div>
        <details className="mt-2">
          <summary className="cursor-pointer select-none">{d.fixed}</summary>
          <div className="mt-2"><Facts rows={fixed.map((k) => [declarationFields[k]!, h?.[k]?.value ? zhCN.withNote(headerText(k, h[k]!.value, enums.name), enums.name('cus.value.source', h[k]?.source)) : <Unset key={k} />])} /></div>
        </details>
      </Section>
      <Section title={d.lines} actions={<Button variant="outline" className="text-[14px]" onClick={() => onChange({ ...value, lines: [...value.lines, { ...emptyLine, origin: 'CN', destination: value.header.destination_country.toUpperCase() }] })}>{d.addLine}</Button>}>
        {value.lines.length === 0 && <p className="text-idpxyz-textMuted">{d.noLines}</p>}
        {value.lines.map((l, i) => (
          <fieldset key={i} aria-label={d.line(i + 1)} className="border border-idpxyz-border rounded px-3 pb-3">
            <legend className="px-1 text-[14px]">{d.line(i + 1)}</legend>
            <div className="grid gap-3 max-w-5xl lg:grid-cols-2">
              {lineKeys.map((k) => <TextField key={k} label={lineFields[k]!} value={l[k]} onChange={(v) => setLine(i, k, v)} maxLength={k === 'elements' ? 500 : k === 'hs_code' ? 10 : 200} />)}
            </div>
            <div className="mt-3 flex gap-2">
              <Button variant="outline" className="text-[13px]" aria-label={`${d.copyLine} ${i + 1}`} onClick={() => onChange({ ...value, lines: [...value.lines.slice(0, i + 1), { ...l }, ...value.lines.slice(i + 1)] })}>{d.copyLine}</Button>
              <Button variant="outline" className="text-[13px]" aria-label={`${d.removeLine} ${i + 1}`} onClick={() => onChange({ ...value, lines: value.lines.filter((_, n) => n !== i) })}>{d.removeLine}</Button>
            </div>
          </fieldset>
        ))}
        {value.lines.length > 0 && (
          <div role="status" aria-label={d.sums} className="flex flex-col gap-1">
            <h3 className="text-[15px] font-medium">{d.sums}</h3>
            {sumsOf(value, h).map((s) => (
              <span key={s.what} className={s.even ? '' : 'text-amber-900'}>{s.sum === null ? d.sumMissing(s.what) : `${d.sumOf(s.what, s.sum, s.header || d.headerMissing)}${zhCN.sep}${s.even ? d.even : d.uneven}`}</span>
            ))}
          </div>
        )}
      </Section>
    </>
  );
}
