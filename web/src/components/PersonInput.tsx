import { useId, useState } from 'react';
import { personOf, usePeople, who } from '../api/people';
import { useEnums } from '../api/enums';
import { zhCN } from '../i18n/zh-CN';
import { Field } from './Fields';

// A colleague chosen by name (V2.199; 验收标准_阶段12_试点准备.md 六 4): the people who signed in, those seen lately first,
// with their roles; what is kept is the id. Whoever is not among them can be given by the id, which the hint says.

const k = zhCN.people;

function usePerson(value: string, onChange: (id: string) => void) {
  const people = usePeople();
  const enums = useEnums();
  const [text, setText] = useState(who(value));
  // the value set from outside (a filter cleared) is shown; what was typed for it stays
  const shown = personOf(people, text) === value ? text : who(value);
  const known = people.some((p) => p.actor_id === value);
  return {
    text: shown,
    type: (t: string) => { setText(t); onChange(personOf(people, t)); },
    hint: !value ? k.hint : known ? k.chosen(who(value), value) : k.asID(value),
    options: people.map((p) => <option key={p.actor_id} value={who(p.actor_id)}>{(p.roles ?? []).map((r) => enums.name('role', r)).join(zhCN.sep)}</option>),
  };
}

export function PersonInput({ label, note, value, onChange }: { label: string; note?: string; value: string; onChange: (id: string) => void }) {
  const id = useId();
  const p = usePerson(value, onChange);
  return (
    <Field label={label} hint={note ? `${note} ${p.hint}` : p.hint} id={id}>
      <input id={id} list={`${id}-list`} className="h-9 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]"
        value={p.text} onChange={(e) => p.type(e.target.value)} required maxLength={128} autoComplete="off" aria-describedby={`${id}-hint`} />
      <datalist id={`${id}-list`}>{p.options}</datalist>
    </Field>
  );
}

/** The same among a list's filters. */
export function FilterPerson({ label, value, onChange }: { label: string; value: string; onChange: (id: string) => void }) {
  const id = useId();
  const p = usePerson(value, onChange);
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-[13px] text-idpxyz-textMuted">{label}</label>
      <input id={id} list={`${id}-list`} title={p.hint} className="h-9 w-36 rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]"
        value={p.text} onChange={(e) => p.type(e.target.value)} maxLength={128} autoComplete="off" />
      <datalist id={`${id}-list`}>{p.options}</datalist>
    </div>
  );
}
