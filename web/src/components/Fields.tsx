import { useId, useState, type ReactNode } from 'react';
import { zhCN } from '../i18n/zh-CN';

// Form fields at the body size, each labelled (WCAG): text, select, the reason (四 4: one component for every
// operation that asks why) and the evidence (its source and number; files come with the documents' version).

export function Field({ label, hint, children, id }: { label: string; hint?: string; id: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[120px_1fr] items-start gap-x-3 gap-y-1">
      <label htmlFor={id} className="text-[14px] text-idpxyz-text pt-1.5">{label}</label>
      <div className="flex flex-col gap-1">
        {children}
        {hint && <span id={`${id}-hint`} className="text-[13px] text-idpxyz-textMuted">{hint}</span>}
      </div>
    </div>
  );
}

const input = 'h-9 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]';

export function TextField(props: { label: string; value: string; onChange: (v: string) => void; hint?: string; required?: boolean; maxLength?: number; autoFocus?: boolean }) {
  const id = useId();
  return (
    <Field label={props.label} hint={props.hint} id={id}>
      <input id={id} className={input} value={props.value} onChange={(e) => props.onChange(e.target.value)} required={props.required}
        maxLength={props.maxLength} aria-describedby={props.hint ? `${id}-hint` : undefined} autoFocus={props.autoFocus} />
    </Field>
  );
}

/** A choice from a list. empty is what choosing nothing means; none says why there is nothing to choose, when there is not. */
export function SelectField(props: { label: string; value: string; onChange: (v: string) => void; options: { value: string; label: string }[]; hint?: string; empty?: string; none?: string }) {
  const id = useId();
  const blank = props.none !== undefined ? (props.options.length > 0 ? zhCN.choose : props.none) : props.empty;
  return (
    <Field label={props.label} hint={props.hint} id={id}>
      <select id={id} className={input} value={props.value} onChange={(e) => props.onChange(e.target.value)} aria-describedby={props.hint ? `${id}-hint` : undefined}>
        {blank !== undefined && <option value="">{blank}</option>}
        {props.options.map((o) => (
          <option key={o.value} value={o.value}>{o.label}</option>
        ))}
      </select>
    </Field>
  );
}

/** A reason, or another text of some length under its own label (V2.194: a note, a risk acknowledgement). */
export function ReasonField({ value, onChange, maxLength, label = zhCN.reason.label, hint = zhCN.reason.hint, optional = false }: { value: string; onChange: (v: string) => void; maxLength?: number; label?: string; hint?: string; optional?: boolean }) {
  const id = useId();
  return (
    <Field label={label} hint={hint} id={id}>
      <textarea id={id} className="min-h-[72px] w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 py-1.5 text-[14px]"
        value={value} onChange={(e) => onChange(e.target.value)} required={!optional} maxLength={maxLength} aria-describedby={hint ? `${id}-hint` : undefined} />
    </Field>
  );
}

/** Evidence (四 4, 十一 8): its source, its number or description, and when, composed into the evidence_ref the
 * commands take; files come with the documents' version. The value is the composed text ('' until source and number). */
export function EvidenceField({ value, onChange, first = 'CONTRACT' }: { value: string; onChange: (v: string) => void; first?: string }) {
  const [source, setSource] = useState(first);
  const [number, setNumber] = useState(value);
  const [time, setTime] = useState('');
  const e = zhCN.evidence;
  const compose = (s: string, n: string, t: string) => onChange(n.trim() ? e.line(e.sources[s] ?? s, n.trim(), t.trim()) : '');
  return (
    <>
      <SelectField label={e.source} value={source} onChange={(s) => { setSource(s); compose(s, number, time); }}
        options={Object.entries(e.sources).map(([v, label]) => ({ value: v, label }))} />
      <TextField label={e.number} hint={e.hint} value={number} onChange={(n) => { setNumber(n); compose(source, n, time); }} required maxLength={160} />
      <TextField label={e.time} hint="YYYY-MM-DD" value={time} onChange={(t) => { setTime(t); compose(source, number, t); }} maxLength={10} />
    </>
  );
}

/** The reason's rule: at least four characters after trimming. */
export function reasonProblem(reason: string): string | null {
  const r = reason.trim();
  if (!r) return zhCN.command.required(zhCN.reason.label);
  if ([...r].length < 4) return zhCN.command.tooShort(zhCN.reason.label, 4);
  return null;
}

/** The first missing required field's message, or null. */
export function missing(fields: Array<[label: string, value: string]>): string | null {
  const m = fields.find(([, v]) => !v.trim());
  return m ? zhCN.command.required(m[0]) : null;
}

/** A date and time in China time (the datetime-local input), with the zone said. */
/** seconds: a time read off a paper that states them, and whose order against another counts (V2.192). */
export function DateTimeField({ label, value, onChange, hint, seconds = false }: { label: string; value: string; onChange: (v: string) => void; hint?: string; seconds?: boolean }) {
  const id = useId();
  return (
    <div className="grid grid-cols-[120px_1fr] items-start gap-x-3 gap-y-1">
      <label htmlFor={id} className="text-[14px] text-idpxyz-text pt-1.5">{label}</label>
      <div className="flex flex-col gap-1">
        <input id={id} type="datetime-local" step={seconds ? 1 : undefined} className="h-9 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]" value={value} onChange={(e) => onChange(e.target.value)} aria-describedby={`${id}-hint`} />
        <span id={`${id}-hint`} className="text-[13px] text-idpxyz-textMuted">{zhCN.values.chinaTime}{hint && `${zhCN.sep}${hint}`}</span>
      </div>
    </div>
  );
}

/** A day (YYYY-MM-DD), by the browser's date input. */
export function DateField({ label, value, onChange, hint }: { label: string; value: string; onChange: (v: string) => void; hint?: string }) {
  const id = useId();
  return (
    <Field label={label} hint={hint} id={id}>
      <input id={id} type="date" className="h-9 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]" value={value} onChange={(e) => onChange(e.target.value)} required
        aria-describedby={hint ? `${id}-hint` : undefined} />
    </Field>
  );
}
