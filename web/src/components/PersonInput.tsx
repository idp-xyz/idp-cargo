import { useEffect, useId, useState } from 'react';
import { chosen, nobodyTyped, peopleRead, personOf, usePeople, who, type Person, type Typed } from '../api/people';
import { useEnums } from '../api/enums';
import { zhCN } from '../i18n/zh-CN';
import { Field } from './Fields';

// A colleague chosen by name (V2.199; 验收标准_阶段12_试点准备.md 六 4): the people who signed in, those seen lately first,
// with their roles; what is sent is the id. Whoever is not among them can be given by the id, which the person confirms.
// What the text was taken for is said below the field as it changes, and as the list does (the recheck's N3).

const k = zhCN.people;

function People({ id, people }: { id: string; people: readonly Person[] }) {
  const enums = useEnums();
  return (
    <datalist id={id}>
      {people.map((p) => <option key={p.actor_id} value={who(p.actor_id)}>{(p.roles ?? []).map((r) => enums.name('role', r)).join(zhCN.sep)}</option>)}
    </datalist>
  );
}

/** Somebody typed or chosen; the form asks chosen(value) for the id, or for why there is none. */
export function PersonInput({ label, note, value, onChange }: { label: string; note?: string; value: Typed; onChange: (x: Typed) => void }) {
  const id = useId();
  const people = usePeople();
  const x = chosen(value);
  const unlisted = chosen({ ...value, asID: false }); // an id ticked and found in the list since needs no tick
  const text = value.text.trim();
  return (
    <Field label={label} hint={note ? `${note} ${k.hint}` : k.hint} id={id}>
      <input id={id} list={`${id}-list`} className="h-9 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]"
        value={value.text} onChange={(e) => onChange({ text: e.target.value, asID: false })} required maxLength={128} autoComplete="off" aria-describedby={`${id}-hint`} />
      <People id={`${id}-list`} people={people} />
      <span role="status" className="text-[13px] text-idpxyz-text">{!text ? '' : 'problem' in x ? x.problem : 'id' in personOf(text) ? k.chosen(who(x.id), x.id) : ''}</span>
      {'problem' in unlisted && unlisted.mayBeID && (
        <label className="flex items-center gap-2 text-[14px] text-idpxyz-text">
          <input type="checkbox" className="h-4 w-4" checked={value.asID} onChange={(e) => onChange({ ...value, asID: e.target.checked })} />{k.asID(text, peopleRead())}
        </label>
      )}
    </Field>
  );
}

/** The same among a list's filters: a text that means nobody finds nothing, and the filter says why. */
export function FilterPerson({ label, value, onChange }: { label: string; value: string; onChange: (id: string) => void }) {
  const id = useId();
  const people = usePeople();
  const [typed, setTyped] = useState(nobodyTyped.text);
  const idOf = (t: string) => { const p = personOf(t); return 'id' in p ? p.id : t; };
  // the value set from outside (a filter cleared) is shown; what was typed for it stays
  const text = idOf(typed) === value ? typed : who(value);
  const p = personOf(text);
  // only an id finds anything: a name typed before the list was read becomes its id once it is (the second recheck's N5)
  const late = 'id' in p && p.id !== value ? p.id : '';
  useEffect(() => { if (late) onChange(late); }, [late, onChange]);
  const why = !value.trim() || 'id' in p ? '' : p.shared > 1 ? k.sharedFilter(p.shared) : peopleRead() ? k.nobodyFilter : k.unreadFilter;
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-[13px] text-idpxyz-textMuted">{label}</label>
      <input id={id} list={`${id}-list`} className="h-9 w-36 rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]"
        value={text} onChange={(e) => { setTyped(e.target.value); onChange(idOf(e.target.value)); }} maxLength={128} autoComplete="off" aria-describedby={`${id}-hint`} />
      <span id={`${id}-hint`} role="status" className="max-w-36 text-[13px] text-idpxyz-text">{why}</span>
      <People id={`${id}-list`} people={people} />
    </div>
  );
}
