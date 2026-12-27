import { useState } from 'react';
import { Button } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { customsSays } from '../../i18n/customs';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, SelectField, TextField, missing } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { localInstant, newId } from '../../components/Lists';
import { ConfirmDialog, EvidenceInput, EvidenceView, ReasonDialog, enc, evidenceBody, noEvidence, receiptTone, type Common, type EvidenceForm } from './shared';

// 回执 (验收标准_阶段11_界面.md 二十三 10, 13): customs' answers as they reached the forwarder, of a customs case and of a house
// manifest: recorded with the file, checked by another person where CUS asks for one, disputed with a reason. Which
// counts, and what it moves, is CUS's.

const r = zhCN.customs.receipts;
export type Receipt = components['schemas']['cus.CustomsReceipt'];

/** What a receipt is of: the hand-overs it may answer, with the bill or house number handed over. */
export interface Answerable {
  id: string;
  label: string;
}

export interface ReceiptsOf {
  about: 'case' | 'manifest';
  /** a case the exporter files, or a manifest somebody else files: its receipts name no hand-over */
  l0: boolean;
  /** where receipts are recorded */
  path: string;
  /** the address of a receipt's check: /v1/customs-receipts/{id} or /v1/house-manifests/{id}/receipts/{rid} */
  receiptPath: (id: string) => string;
  handOvers: Answerable[];
  /** the hand-overs a receipt returned (CUS refuses a dispute of it) */
  returnedBy: readonly string[];
  /** the receipts the release evidence in force rests on */
  releasing?: readonly string[];
  permissions: { record: string; verify: string; dispute: string };
  /** a manifest's receipts are checked at the manifest's revision, a case's at their own */
  revision?: string | null;
  /** reads again and answers the revision the receipt's check expects then; none given: the record's */
  onReload: (receipt?: string) => Promise<string | null>;
  onDone: () => void;
  /** no more receipts: a cancelled case, an ended manifest */
  closed: boolean;
}

const kindFieldOf = (about: ReceiptsOf['about']) => (about === 'manifest' ? 'cus.manifest.receipt' : 'cus.receipt.kind');

/** Whether another person than its recorder has to check a receipt (CUS's rule, which decides). */
export function needsSecond(about: 'case' | 'manifest', kind: string, source: string): boolean {
  return source === 'OFFICIAL_UPLOAD' || (about === 'case' && ['RELEASED', 'INSPECTION', 'HELD'].includes(kind));
}

/** The sources a receipt may have: an exporter's own case takes customs' document or the customer's word. */
export function sourcesFor(about: 'case' | 'manifest', l0: boolean): string[] {
  if (about === 'manifest') return ['TRANSMITTER', 'CARRIER', 'OFFICIAL_UPLOAD'];
  return l0 ? ['OFFICIAL_UPLOAD', 'CUSTOMER'] : ['BROKER', 'CARRIER', 'OFFICIAL_UPLOAD', 'CUSTOMER'];
}

export interface ReceiptForm {
  id: string;
  handOver: string;
  kind: string;
  source: string;
  message: string;
  customsAt: string;
  unified: string;
  declaration: string;
  bill: string;
  reason: string;
  evidence: EvidenceForm;
}

const refusing = ['REJECTED', 'AMENDMENT_REFUSED', 'RETURNED', 'CHANGE_REFUSED'];

/** A receipt's body, or what it still lacks: CUS's own rules, said before sending. */
export function receiptBody(f: ReceiptForm, of: Pick<ReceiptsOf, 'about' | 'l0'>): Record<string, unknown> | string {
  const manifest = of.about === 'manifest';
  const customer = f.source === 'CUSTOMER';
  const m = missing([...(of.l0 ? [] : [[r.fields.handOver, f.handOver] as [string, string]]), [r.fields.kind, f.kind], [r.fields.source, f.source], [r.fields.message, f.message]]);
  if (m) return m;
  const at = localInstant(f.customsAt);
  if (!at) return zhCN.command.required(r.fields.customsAt);
  const declaration = f.declaration.trim();
  const unified = f.unified.trim().toUpperCase();
  if (!manifest) {
    // an exporter's own case has no hand-over: customs' document says which declaration it is of
    if ((f.kind === 'ACCEPTED' || (of.l0 && !customer)) && !declaration) return zhCN.command.required(r.fields.declaration);
    if (declaration && !/^\d{18}$/.test(declaration)) return r.declarationWrong;
    if (unified && !/^[0-9A-Z]{1,32}$/.test(unified)) return r.unifiedWrong;
  }
  if ((manifest || f.source === 'BROKER' || f.source === 'CARRIER') && !f.bill.trim()) return zhCN.command.required(manifest ? r.fields.house : r.fields.bill);
  if (refusing.includes(f.kind) && !f.reason.trim()) return zhCN.command.required(r.fields.reason);
  const evidence = evidenceBody(f.evidence, customer ? 'optional' : 'file');
  if (typeof evidence === 'string') return evidence;
  return {
    receipt_id: f.id, kind: f.kind, source: f.source, message_id: f.message.trim(), customs_at: at, ...(of.l0 ? {} : { submission_id: f.handOver }),
    ...(manifest ? { house_number: f.bill.trim() } : { ...(f.bill.trim() ? { bill_no: f.bill.trim() } : {}), ...(unified ? { unified_no: unified } : {}), ...(declaration ? { declaration_no: declaration } : {}) }),
    ...(f.reason.trim() ? { reason: f.reason.trim() } : {}), ...evidence,
  };
}

function RecordDialog({ of, common }: { of: ReceiptsOf; common: Common }) {
  const enums = useEnums();
  const manifest = of.about === 'manifest';
  const sources = sourcesFor(of.about, of.l0);
  const only = of.handOvers.length === 1 ? of.handOvers[0]!.id : ''; // of several the person says which
  const [f, setF] = useState<ReceiptForm>({ id: newId('CR'), handOver: only, kind: '', source: sources[0]!, message: '', customsAt: '', unified: '', declaration: '', bill: '', reason: '', evidence: noEvidence });
  // from what is there now: the file's upload answers later than the fields typed meanwhile
  const set = (patch: Partial<ReceiptForm>) => setF((was) => ({ ...was, ...patch }));
  const hint = f.source === 'CUSTOMER' ? r.wordOnly : f.kind && (needsSecond(of.about, f.kind, f.source) ? r.second : r.atOnce);
  return (
    <CommandDialog {...common} title={r.record} description={r.recordNote} body={() => receiptBody(f, of)}>
      {!of.l0 && <SelectField label={r.fields.handOver} value={f.handOver} onChange={(v) => set({ handOver: v })} empty={only ? undefined : ''} options={of.handOvers.map((h) => ({ value: h.id, label: h.label }))} />}
      <SelectField label={r.fields.source} value={f.source} onChange={(v) => set({ source: v })} options={sources.map((s) => ({ value: s, label: enums.name('cus.receipt.source', s) }))} />
      <SelectField label={r.fields.kind} value={f.kind} onChange={(v) => set({ kind: v })} empty="" hint={hint || undefined} options={enums.options(kindFieldOf(of.about))} />
      <TextField label={r.fields.message} hint={r.messageHint} value={f.message} onChange={(v) => set({ message: v })} required maxLength={128} />
      <DateTimeField label={r.fields.customsAt} hint={r.customsAtHint} value={f.customsAt} onChange={(v) => set({ customsAt: v })} seconds />
      <TextField label={manifest ? r.fields.house : r.fields.bill} hint={r.billHint} value={f.bill} onChange={(v) => set({ bill: v })} maxLength={64} />
      {!manifest && <TextField label={r.fields.declaration} hint={of.l0 ? r.declarationHintL0 : r.declarationHint} value={f.declaration} onChange={(v) => set({ declaration: v })} maxLength={18} />}
      {!manifest && <TextField label={r.fields.unified} value={f.unified} onChange={(v) => set({ unified: v })} maxLength={32} />}
      {refusing.includes(f.kind) && <TextField label={r.fields.reason} value={f.reason} onChange={(v) => set({ reason: v })} required maxLength={500} />}
      <EvidenceInput label={r.fields.file} value={f.evidence} onChange={(v) => set({ evidence: v })} worded={f.source === 'CUSTOMER'} />
    </CommandDialog>
  );
}

/** What may be done with a receipt by its state and who recorded it (CUS decides). */
export function receiptSteps(x: Receipt, of: Pick<ReceiptsOf, 'about' | 'returnedBy' | 'closed'>, actor: string): { verify: boolean; mine: boolean; dispute: boolean; returned: boolean } {
  const checkable = x.status === 'PENDING' || x.status === 'NOT_MATCHED';
  const mine = checkable && x.recorded_by === actor && needsSecond(of.about, x.kind ?? '', x.source ?? '');
  const returned = of.returnedBy.includes(x.receipt_id ?? '');
  return { verify: checkable && !mine && !of.closed, mine: mine && !of.closed, dispute: x.status !== 'DISPUTED' && x.status !== 'UNVERIFIABLE' && !returned && !of.closed, returned };
}

function Checks({ x }: { x: Receipt }) {
  return (
    <span className="flex flex-col">
      {(x.checks ?? []).map((k) => (
        <span key={k.no}>{k.outcome === 'NOT_MATCHED' ? r.differs(customsSays(k.reason)) : k.outcome === 'DISPUTED' ? r.disputedBy(who(k.by), k.reason ?? '') : r.checkedBy(who(k.by))}</span>
      ))}
    </span>
  );
}

export function ReceiptsPanel({ of, receipts }: { of: ReceiptsOf; receipts: Receipt[] }) {
  const enums = useEnums();
  const allowed = useCan();
  const me = useActor();
  const [dialog, setDialog] = useState<null | 'record' | { verify: Receipt } | { dispute: Receipt }>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const kindField = kindFieldOf(of.about);
  const canRecord = !of.closed && allowed(of.permissions.record);
  const nothingToAnswer = !of.l0 && of.handOvers.length === 0;
  // what a receipt says never changes, only its checks: the dialog stays open on it after a re-read
  const common = (path: string, what: keyof typeof zhCN.customs.cases.done, receipt?: Receipt): Common => ({
    open: true, onOpenChange: (v) => { if (!v) setDialog(null); }, path,
    ...(receipt ? { revision: of.revision ?? String(receipt.revision ?? 1), onReload: () => of.onReload(receipt.receipt_id) } : {}),
    onDone: () => { setNotice(zhCN.customs.cases.done[what]); setDialog(null); of.onDone(); },
  });
  // a source's message recorded before answers its first receipt: said so, not taken for a new one (V2.192's review, H2)
  const recording: Common = {
    ...common(of.path, 'receipt'),
    onDone: (answer, sent) => {
      const { receipt_id: id } = (answer.data ?? {}) as { receipt_id?: string };
      setNotice(id && id !== sent.receipt_id ? r.recordedBefore(id) : zhCN.customs.cases.done.receipt);
      setDialog(null);
      of.onDone();
    },
    onRefused: (p) => { if (p.code === 'CUS_MESSAGE_RECORDED') of.onDone(); }, // the receipt it names shows behind the form
  };
  const columns: Column<Receipt>[] = [
    { id: 'kind', header: r.cols.kind, accessorFn: (x) => enums.name(kindField, x.kind), cell: (x) => <strong className="whitespace-nowrap">{enums.name(kindField, x.row.original.kind)}</strong> },
    { id: 'state', header: r.cols.state, accessorFn: (x) => enums.name('cus.receipt.status', x.status), cell: (x) => (
      <span className="flex flex-col items-start gap-1">
        <Tag tone={receiptTone(x.row.original.status)}>{enums.name('cus.receipt.status', x.row.original.status)}</Tag>
        <Checks x={x.row.original} />
      </span>) },
    { id: 'at', header: r.cols.customsAt, accessorFn: (x) => x.customs_at ?? '', cell: (x) => <DateTime at={x.row.original.customs_at} /> },
    { id: 'numbers', header: r.cols.numbers, enableSorting: false, accessorFn: (x) => x.bill_no ?? '', cell: (x) => {
      const o = x.row.original;
      return (
        <span className="flex flex-col">
          {o.bill_no && <span>{of.about === 'manifest' ? r.fields.house : r.bill} {o.bill_no}</span>}
          {o.declaration_no && <span>{r.declaration} {o.declaration_no}</span>}
          {o.unified_no && <span>{r.unified} {o.unified_no}</span>}
        </span>
      );
    } },
    { id: 'source', header: r.cols.source, accessorFn: (x) => enums.name('cus.receipt.source', x.source), cell: (x) => <span className="flex flex-col"><span>{enums.name('cus.receipt.source', x.row.original.source)}</span><span className="text-idpxyz-textMuted break-all">{x.row.original.message_id}</span></span> },
    ...(of.l0 ? [] : [{ id: 'about', header: r.cols.about, accessorFn: (x: Receipt) => x.submission_id ?? '' } as Column<Receipt>]),
    { id: 'reason', header: r.cols.reason, accessorFn: (x) => x.reason ?? '' },
    { id: 'evidence', header: r.cols.evidence, enableSorting: false, accessorFn: () => '', cell: (x) => <EvidenceView reference={x.row.original.evidence_ref} sha={x.row.original.evidence_sha256} /> },
    { id: 'by', header: r.cols.by, accessorFn: (x) => who(x.recorded_by) },
    { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (x) => {
      const o = x.row.original;
      const may = receiptSteps(o, of, me);
      return (
        <span className="flex flex-col items-start gap-1">
          {may.verify && allowed(of.permissions.verify) && <Button variant="outline" className="text-[13px]" aria-label={`${r.verify} ${o.receipt_id}`} onClick={() => { setNotice(null); setDialog({ verify: o }); }}>{o.status === 'NOT_MATCHED' ? r.verifyAgain : r.verify}</Button>}
          {may.mine && allowed(of.permissions.verify) && <span className="text-[13px] text-idpxyz-textMuted">{r.verifyMine}</span>}
          {may.dispute && allowed(of.permissions.dispute) && <Button variant="outline" className="text-[13px]" aria-label={`${r.dispute} ${o.receipt_id}`} onClick={() => { setNotice(null); setDialog({ dispute: o }); }}>{r.dispute}</Button>}
          {may.returned && !of.closed && allowed(of.permissions.dispute) && <span className="text-[13px] text-idpxyz-textMuted">{r.returned}</span>}
        </span>
      );
    } },
  ];
  const title = zhCN.customs.cases.tabs.receipts;
  return (
    <Section title={title} actions={canRecord && !nothingToAnswer && <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setDialog('record'); }}>{r.record}</Button>}>
      {notice && <p role="status" className="rounded border border-idpxyz-border px-3 py-2">{notice}</p>}
      {canRecord && nothingToAnswer && <p role="status" className="text-idpxyz-textMuted">{of.about === 'manifest' ? r.noManifestHandOver : r.noHandOver}</p>}
      {receipts.length === 0 ? <p className="text-idpxyz-textMuted">{r.none}</p> : <DataTable caption={title} columns={columns} rows={receipts} rowKey={(x) => x.receipt_id ?? ''} />}
      {dialog === 'record' && <RecordDialog of={of} common={recording} />}
      {dialog && typeof dialog === 'object' && 'verify' in dialog && (
        <ConfirmDialog common={common(`${of.receiptPath(enc(dialog.verify.receipt_id ?? ''))}/verification`, 'verify', dialog.verify)} title={r.verify} description={r.verifyNote}>
          <DetailOf x={dialog.verify} about={of.about} />
          {dialog.verify.status === 'NOT_MATCHED' && <p className="text-amber-900">{r.verifyAgainNote}</p>}
        </ConfirmDialog>
      )}
      {dialog && typeof dialog === 'object' && 'dispute' in dialog && (
        <ReasonDialog common={common(`${of.receiptPath(enc(dialog.dispute.receipt_id ?? ''))}/dispute`, 'dispute', dialog.dispute)} title={r.dispute} description={r.disputeNote}>
          <DetailOf x={dialog.dispute} about={of.about} />
          {of.releasing?.includes(dialog.dispute.receipt_id ?? '') && <p className="text-amber-900">{r.disputeRelease}</p>}
        </ReasonDialog>
      )}
    </Section>
  );
}

/** What the person checks against the file: the receipt as recorded, and the file itself. */
function DetailOf({ x, about }: { x: Receipt; about: ReceiptsOf['about'] }) {
  const enums = useEnums();
  return (
    <div className="flex flex-col gap-1 rounded border border-idpxyz-border px-3 py-2">
      <strong>{enums.name(kindFieldOf(about), x.kind)}</strong>
      <span>{r.customsTime('')}<DateTime at={x.customs_at} /></span>
      {x.bill_no && <span>{about === 'manifest' ? r.fields.house : r.bill} {x.bill_no}</span>}
      {x.declaration_no && <span>{r.declaration} {x.declaration_no}</span>}
      {x.unified_no && <span>{r.unified} {x.unified_no}</span>}
      {x.reason && <span>{r.cols.reason}{zhCN.colon}{x.reason}</span>}
      <EvidenceView reference={x.evidence_ref} sha={x.evidence_sha256} />
    </div>
  );
}
