import { useId, useRef, useState } from 'react';
import { evidenceMediaTypes, uploadEvidence, type EvidenceFile } from '../api/http';
import { messageOf, ApiError } from '../api/problem';
import { serverNow } from '../api/clock';
import { zhCN } from '../i18n/zh-CN';
import { DateTimeField, Field } from './Fields';
import { localInstant, localValue } from './Lists';

// An evidence file (验收标准_阶段11_界面.md 十三 8): the carrier's mail, a portal page saved as PDF, a screenshot; uploaded to
// the evidence store at once (the store keeps a file by its content, so choosing it again is harmless), then named in a
// command by its SHA-256, storage id, media type and the time it was captured (when the carrier's answer came).

const e = zhCN.evidenceFile;

/** The evidence a BOOK command names (book.Evidence). */
export interface Evidence {
  sha256: string;
  storage_id: string;
  media_type: string;
  captured_at: string;
}

/** The media type of a chosen file: its own when the store takes it, else by its name (an .eml is message/rfc822). */
export function mediaTypeOf(file: { name: string; type: string }): string | null {
  if (evidenceMediaTypes.includes(file.type)) return file.type;
  const ext = file.name.toLowerCase().split('.').pop() ?? '';
  return ({ pdf: 'application/pdf', eml: 'message/rfc822', png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg' } as Record<string, string>)[ext] ?? null;
}

/** label, hint: what the file is, when it is no carrier's answer; timeless: the command keeps no time of the file (V2.192). */
export function EvidenceFileField({ module, onChange, label = e.label, hint = e.hint, timeless = false }: { module: string; onChange: (v: Evidence | null) => void; label?: string; hint?: string; timeless?: boolean }) {
  const id = useId();
  const [file, setFile] = useState<EvidenceFile | null>(null);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const [captured, setCaptured] = useState(localValue(serverNow()));
  const choice = useRef(0); // the latest choice: an earlier one's upload answering later is dropped (V2.182's review, L7)
  const emit = (f: EvidenceFile | null, at: string) => {
    const instant = localInstant(at);
    onChange(f && instant ? { sha256: f.sha256, storage_id: f.storage_id, media_type: f.media_type, captured_at: instant } : null);
  };
  const choose = async (chosen: File | undefined) => {
    setProblem(null);
    setFile(null);
    emit(null, captured);
    const mine = ++choice.current;
    setBusy(false); // an earlier upload still running is no longer this field's (V2.182's recheck, N2)
    if (!chosen) return;
    const media = mediaTypeOf(chosen);
    if (!media) return setProblem(e.wrongType);
    setName(chosen.name);
    setBusy(true);
    try {
      const stored = await uploadEvidence(module, chosen, media);
      if (mine !== choice.current) return;
      setFile(stored);
      emit(stored, captured);
    } catch (err) {
      if (mine === choice.current) setProblem(err instanceof ApiError ? messageOf(err.problem).text : e.failed);
    } finally {
      if (mine === choice.current) setBusy(false);
    }
  };
  return (
    <>
      <Field label={label} hint={hint} id={id}>
        <input id={id} type="file" accept={`${evidenceMediaTypes.join(',')},.eml`} aria-describedby={`${id}-hint`} className="text-[14px]"
          onChange={(ev) => void choose(ev.target.files?.[0])} />
        {busy && <span role="status" className="text-[13px] text-idpxyz-textMuted">{e.uploading}</span>}
        {file && <span role="status" className="text-[13px] text-idpxyz-textMuted">{e.stored(name, Math.ceil(file.size_bytes / 1024), file.sha256.slice(0, 12))}</span>}
        {problem && <span role="alert" className="text-[13px] text-red-800 dark:text-red-300">{problem}</span>}
      </Field>
      {!timeless && <DateTimeField label={e.captured} value={captured} onChange={(v) => { setCaptured(v); emit(file, v); }} />}
    </>
  );
}
