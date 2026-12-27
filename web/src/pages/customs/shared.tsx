import { useState, type ReactNode } from 'react';
import type { QueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { fetchEvidence, getJSON, type Answer } from '../../api/http';
import type { Problem } from '../../api/problem';
import { useEnums } from '../../api/enums';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { customsSays } from '../../i18n/customs';
import { CommandDialog } from '../../components/CommandDialog';
import { EvidenceFileField, type Evidence } from '../../components/EvidenceFile';
import { ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { ProblemView, type Tag } from '../../components/ProblemView';
import { saveBase64, saveBlob } from '../../components/Pdf';
import { reread } from '../finance/shared';

// What the customs, house manifest and cargo release pages share (验收标准_阶段11_界面.md 二十三): the evidence of a record,
// a file of the platform's store or where it is kept, and its download; the outcome of a hand-over; the links and tones.
// The pages show what CUS and DOC decide; they decide nothing.

const c = zhCN.customs;
export const enc = encodeURIComponent;
export const link = 'text-idpxyz-accent underline';
export type Tone = NonNullable<Parameters<typeof Tag>[0]['tone']>;
export { reread };

export type HandOverOutcome = components['schemas']['cus.HandOverOutcome'];

/** The dialogs' common part: the command's address, the revision it expects and what to read again. */
export type Common = { open: boolean; onOpenChange: (v: boolean) => void; path: string; revision?: string | null; onReload?: () => Promise<string | null>; onDone: (answer: Answer<unknown>, sent: Record<string, unknown>) => void; onRefused?: (problem: Problem) => void };

const refreshed = ['cus-cases', 'cus-case', 'cus-case-of', 'cus-receipts', 'cus-release', 'cus-declarations', 'cus-declaration', 'cus-version', 'cus-manifests', 'cus-manifest', 'cus-capability', 'doc-releases', 'doc-release', 'to-dos'];

/** Reads again what a customs, manifest or release command changes. */
export function refreshCustoms(qc: QueryClient): void {
  for (const key of refreshed) void qc.invalidateQueries({ queryKey: [key] });
}

/** Whether an instant is set: Go answers an unset one as year 1. */
export { isSet } from '../../components/Values';

// --- links ---

export function ShipmentLink({ id, tab }: { id?: string; tab?: string }) {
  return id ? <Link to="/shipments/$id" params={{ id }} search={(tab ? { tab } : {}) as Record<string, unknown>} className={link}>{id}</Link> : null;
}
export function CaseLink({ id, text, tab }: { id?: string; text?: string; tab?: string }) {
  return id ? <Link to="/customs-cases/$id" params={{ id }} search={(tab ? { tab } : {}) as Record<string, unknown>} className={link}>{text ?? id}</Link> : null;
}
export function DeclarationLink({ id }: { id?: string }) {
  return id ? <Link to="/export-declarations/$id" params={{ id }} className={link}>{id}</Link> : null;
}
export function ManifestLink({ id, text }: { id?: string; text?: string }) {
  return id ? <Link to="/house-manifests/$id" params={{ id }} title={id} className={link}>{text || id}</Link> : null;
}
export function ReleaseLink({ id, text }: { id?: string; text?: string }) {
  return id ? <Link to="/cargo-releases/$id" params={{ id }} title={id} className={link}>{text || id}</Link> : null;
}
export function DocumentLink({ id, text }: { id?: string; text?: string }) {
  return id ? <Link to="/documents/$id" params={{ id }} title={id} className={link}>{text || id}</Link> : null;
}

// --- tones: a state that needs somebody is amber, one that stops is red ---

export function caseTone(status?: string): Tone {
  return status === 'RELEASED' || status === 'CLEARED' ? 'info' : status === 'CANCELLED' ? 'neutral' : 'warning';
}
export function receiptTone(status?: string): Tone {
  return status === 'VERIFIED' ? 'info' : status === 'PENDING' || status === 'NOT_MATCHED' ? 'warning' : status === 'DISPUTED' ? 'danger' : 'neutral';
}
export function handOverTone(status?: string): Tone {
  return status === 'ACKNOWLEDGED' ? 'info' : status === 'SENT' ? 'neutral' : status === 'UNKNOWN' ? 'warning' : 'danger';
}
export function filingTone(status?: string): Tone {
  return status === 'FILED' ? 'info' : status === 'RETURNED' ? 'danger' : status === 'NOT_FILED' ? 'warning' : 'neutral';
}
export function phaseTone(phase?: string): Tone {
  return phase === 'AUTHORIZED' || phase === 'READY' ? 'info' : phase === 'CONDITIONS_CHANGED' ? 'danger' : phase === 'CLOSED' ? 'neutral' : 'warning';
}

// --- evidence ---

export type EvidenceModule = 'CUS' | 'DOC';

/** The evidence of a record as the form keeps it: a file just uploaded, or the words that say where it is. */
export interface EvidenceForm {
  file: Evidence | null;
  ref: string;
}
export const noEvidence: EvidenceForm = { file: null, ref: '' };

/** The evidence fields of a body: the store's id of the file and its digest; or, where the command takes it (worded),
 * the words alone. A message when what the command needs is missing. */
export function evidenceBody(e: EvidenceForm, need: 'file' | 'worded' | 'optional'): { evidence_ref?: string; evidence_sha256?: string } | string {
  if (e.file) return { evidence_ref: e.file.storage_id, evidence_sha256: e.file.sha256 };
  if (need === 'file') return c.evidence.needed;
  if (e.ref.trim()) return { evidence_ref: e.ref.trim() };
  return need === 'worded' ? c.evidence.neededOr : {};
}

export function EvidenceInput({ module = 'CUS', label, value, onChange, worded = false }: { module?: EvidenceModule; label: string; value: EvidenceForm; onChange: (v: EvidenceForm) => void; worded?: boolean }) {
  // the file field answers later than it was drawn (the upload): the words typed meanwhile stay
  const [ref, setRef] = useState(value.ref);
  return (
    <>
      <EvidenceFileField module={module} label={label} hint={c.evidence.fileHint} timeless onChange={(file) => onChange({ file, ref })} />
      {worded && !value.file && <TextField label={c.evidence.or} hint={c.evidence.orHint} value={ref} onChange={(v) => { setRef(v); onChange({ file: null, ref: v }); }} maxLength={200} />}
    </>
  );
}

const storageId = /^EV-[0-9a-f]{32}$/;

/** A record's evidence: the file to download, by its id in the store, else found there by its digest; or its words. */
export function EvidenceView({ module = 'CUS', reference, sha }: { module?: EvidenceModule; reference?: string; sha?: string }) {
  const [state, setState] = useState<'idle' | 'busy' | 'missing' | { error: unknown }>('idle');
  const stored = storageId.test(reference ?? '');
  const download = async () => {
    setState('busy');
    try {
      let id = stored ? reference! : '';
      if (!id) id = (await getJSON<{ items?: { storage_id?: string }[] }>(`/v1/evidence-files?module=${module}&sha256=${enc(sha ?? '')}`)).data.items?.[0]?.storage_id ?? '';
      if (!id) return setState('missing');
      const file = await fetchEvidence(id);
      saveBlob(file.name, file.blob);
      setState('idle');
    } catch (error) {
      setState({ error });
    }
  };
  if (!reference && !sha) return <span className="text-idpxyz-textMuted">{c.evidence.none}</span>;
  return (
    <span className="flex flex-col items-start gap-0.5">
      {!stored && reference && <span className="break-all">{reference}</span>}
      {(stored || sha) && (
        <button type="button" className={`${link} text-left`} title={sha ? c.evidence.digest(sha) : reference} disabled={state === 'busy'} onClick={() => void download()}>
          {state === 'busy' ? c.evidence.opening : c.evidence.open}
        </button>
      )}
      {state === 'missing' && <span role="status" className="text-[13px] text-idpxyz-textMuted">{c.evidence.notHere}</span>}
      {typeof state === 'object' && <ProblemView error={state.error} />}
    </span>
  );
}

/** Saves a PDF the API answers as base64; what went wrong shows where the page puts problem. */
export function usePdf(): { save: (path: string, name: string) => Promise<void>; problem: ReactNode } {
  const [error, setError] = useState<unknown>(null);
  const save = async (path: string, name: string) => {
    setError(null);
    try {
      saveBase64(name, (await getJSON<{ pdf?: string }>(path)).data.pdf ?? '');
    } catch (err) {
      setError(err);
    }
  };
  return { save, problem: error ? <ProblemView error={error} /> : null };
}

// --- dialogs ---

/** A command whose form is its reason; with: what else its body names. */
export function ReasonDialog({ common, title, description, children, maxLength = 500, with: rest = {} }: { common: Common; title: string; description: string; children?: ReactNode; maxLength?: number; with?: Record<string, unknown> }) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={title} description={description} body={() => reasonProblem(reason) ?? { ...rest, reason: reason.trim() }}>
      {children}
      <ReasonField value={reason} onChange={setReason} maxLength={maxLength} />
    </CommandDialog>
  );
}

/** A command with nothing to fill in: what it does, and its button. */
export function ConfirmDialog({ common, title, description, children }: { common: Common; title: string; description: string; children?: ReactNode }) {
  return <CommandDialog {...common} title={title} description={description} submitLabel={title} body={() => ({})}>{children}</CommandDialog>;
}

/** The outcomes a hand-over takes by its state (CUS's rules, which decide). */
export function outcomesFor(status?: string, answered = false): string[] {
  if (status === 'SENT') return answered ? ['ACKNOWLEDGED'] : ['ACKNOWLEDGED', 'FAILED', 'UNKNOWN'];
  if (status === 'UNKNOWN') return answered ? ['ACKNOWLEDGED'] : ['ACKNOWLEDGED', 'FAILED', 'NOT_RECEIVED'];
  return [];
}

/** A hand-over as the record read last has it: a dialog opened on its row is told what became of it since. */
export function handOverNow<T extends { submission_id?: string }>(list: readonly T[] | null | undefined, was: T): T {
  return (list ?? []).find((h) => h.submission_id === was.submission_id) ?? was;
}

/** An outcome's body: evidence for all but "not known", a reason for what was not received. */
export function outcomeBody(outcome: string, evidence: EvidenceForm, reason: string): Record<string, unknown> | string {
  if (!outcome) return zhCN.command.required(c.declaration.outcomeField);
  if (outcome === 'UNKNOWN') return { outcome, ...(reason.trim() ? { reason: reason.trim() } : {}) };
  const ev = evidenceBody(evidence, 'worded');
  if (typeof ev === 'string') return ev;
  if (outcome === 'ACKNOWLEDGED') return { outcome, ...ev };
  return reasonProblem(reason) ?? { outcome, ...ev, reason: reason.trim() };
}

/** What became of a hand-over with the broker or the transmitter. */
export function OutcomeDialog({ common, status, answered, note }: { common: Common; status?: string; answered: boolean; note: string }) {
  const enums = useEnums();
  const options = outcomesFor(status, answered);
  const [chosen, setOutcome] = useState(options[0] ?? '');
  // one no longer taken since the record was read again gives way
  const outcome = options.includes(chosen) ? chosen : (options[0] ?? '');
  const [evidence, setEvidence] = useState(noEvidence);
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={c.declaration.outcome} description={note} body={() => outcomeBody(outcome, evidence, reason)}>
      <SelectField label={c.declaration.outcomeField} value={outcome} onChange={setOutcome} hint={outcome === 'UNKNOWN' ? c.declaration.unknownNote : answered ? c.declaration.answered : undefined}
        options={options.map((o) => ({ value: o, label: enums.name('cus.hand_over.outcome', o) }))} />
      {outcome !== 'UNKNOWN' && <EvidenceInput label={c.evidence.column} value={evidence} onChange={setEvidence} worded />}
      {(outcome === 'FAILED' || outcome === 'NOT_RECEIVED') && <ReasonField value={reason} onChange={setReason} maxLength={500} />}
    </CommandDialog>
  );
}

/** A hand-over's outcomes, one a line. */
export function Outcomes({ list, block }: { list?: HandOverOutcome[]; block?: string }) {
  const enums = useEnums();
  return (
    <span className="flex flex-col gap-1">
      {block && <span>{customsSays(block)}</span>}
      {(list ?? []).map((o) => (
        <span key={o.no} className="flex flex-col items-start">
          <span>{enums.name('cus.hand_over.outcome', o.outcome)}{o.reason && zhCN.colon}{customsSays(o.reason)} · {who(o.recorded_by)}</span>
          {/* customs' own answer returned it: its evidence is the receipt */}
          {o.outcome !== 'RETURNED' && (o.evidence_ref || o.evidence_sha256) && <EvidenceView reference={o.evidence_ref} sha={o.evidence_sha256} />}
        </span>
      ))}
    </span>
  );
}

/** What keeps a draft from being prepared, in Chinese. */
export function Problems({ list, none }: { list?: string[]; none: string }) {
  if ((list ?? []).length === 0) return <p role="status">{none}</p>;
  return <ul className="list-disc pl-6 text-amber-900">{(list ?? []).map((p) => <li key={p}>{customsSays(p)}</li>)}</ul>;
}

export function Notice({ children, tone = 'plain' }: { children: ReactNode; tone?: 'plain' | 'warning' | 'danger' }) {
  const cls = { plain: 'border-idpxyz-border', warning: 'border-amber-300 bg-amber-50 text-amber-900', danger: 'border-red-300 bg-red-50 text-red-800' }[tone];
  return <p role="status" className={`mb-4 rounded border px-3 py-2 ${cls}`}>{children}</p>;
}
