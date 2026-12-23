import { useId, type ReactNode } from 'react';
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

export function SelectField(props: { label: string; value: string; onChange: (v: string) => void; options: { value: string; label: string }[]; hint?: string; empty?: string }) {
  const id = useId();
  return (
    <Field label={props.label} hint={props.hint} id={id}>
      <select id={id} className={input} value={props.value} onChange={(e) => props.onChange(e.target.value)} aria-describedby={props.hint ? `${id}-hint` : undefined}>
        {props.empty !== undefined && <option value="">{props.empty}</option>}
        {props.options.map((o) => (
          <option key={o.value} value={o.value}>{o.label}</option>
        ))}
      </select>
    </Field>
  );
}

export function ReasonField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const id = useId();
  return (
    <Field label={zhCN.reason.label} hint={zhCN.reason.hint} id={id}>
      <textarea id={id} className="min-h-[72px] w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 py-1.5 text-[14px]"
        value={value} onChange={(e) => onChange(e.target.value)} required aria-describedby={`${id}-hint`} />
    </Field>
  );
}

export function EvidenceField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return <TextField label={zhCN.evidence.label} hint={zhCN.evidence.hint} value={value} onChange={onChange} required maxLength={200} />;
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
