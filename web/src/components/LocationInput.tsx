import { useId, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { components } from '../api/schema';
import { getJSON } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { Field } from './Fields';

// The location input (验收标准_阶段11_界面.md 十一 6): a typeahead over the reference data's locations (UN/LOCODE, IATA
// airport codes, names), the choice shown with its code and name; what is typed is the UN/LOCODE kept.

type Location = components['schemas']['api.Location'];

export function LocationInput(props: { label: string; value: string; onChange: (code: string) => void; hint?: string }) {
  const id = useId();
  const listId = `${id}-list`;
  const [text, setText] = useState(props.value);
  const q = text.trim();
  const found = useQuery({
    queryKey: ['reference', 'locations', q],
    queryFn: async ({ signal }) => (await getJSON<{ items?: Location[] }>(`/v1/reference/locations?q=${encodeURIComponent(q)}&limit=10`, signal)).data.items ?? [],
    enabled: q.length >= 2 && q.length <= 64,
    staleTime: 60_000,
  });
  const chosen = found.data?.find((l) => l.un_locode === props.value);
  return (
    <Field label={props.label} hint={chosen ? zhCN.location.chosen(chosen.un_locode ?? '', chosen.name ?? '', chosen.country_code ?? '') : (props.hint ?? zhCN.location.hint)} id={id}>
      <input id={id} list={listId} className="h-9 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]"
        value={text} aria-describedby={`${id}-hint`} autoComplete="off"
        onChange={(e) => {
          setText(e.target.value);
          props.onChange(e.target.value.trim().toUpperCase());
        }} />
      <datalist id={listId}>
        {(found.data ?? []).map((l) => (
          <option key={l.un_locode} value={l.un_locode}>{`${l.name ?? ''} ${l.country_code ?? ''}${l.iata_airport ? ` ${l.iata_airport}` : ''}`}</option>
        ))}
      </datalist>
    </Field>
  );
}
