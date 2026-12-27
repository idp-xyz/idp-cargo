import { queryOptions, useQuery } from '@tanstack/react-query';
import type { components } from './schema';
import { getJSON } from './http';
import { zhCN } from '../i18n/zh-CN';

// The names of the tenant's people (V2.199; 验收标准_阶段12_试点准备.md 六): the records keep who did a thing by the id the
// identity platform gives, which says nothing to a reader. The shell reads the people before it shows a page, so who(id)
// is a plain function that any column or sentence can call; a name read later shows at the page's next rendering. Nobody
// of that id among them, or the people not read: the id itself, as before.

export type Person = components['schemas']['bootstrap.Person'];

let known: readonly Person[] = [];
let read = false; // the list was read; an empty one is an answer too (the recheck's N3)
let names: ReadonlyMap<string, string> = new Map();

/** The names by id; behind the name of people who share it, the first part of the id, as long as it takes to tell them
 * apart (8 at least), and behind one that reads as the system's own (V2.199's review, L4). */
export function namesOf(people: readonly Person[]): Map<string, string> {
  const ids = new Map<string, string[]>();
  for (const p of people) if (p.actor_id && p.name) ids.set(p.name, [...(ids.get(p.name) ?? []), p.actor_id]);
  const labels = new Map<string, string>();
  for (const [name, of] of ids) {
    let n = 8;
    while (new Set(of.map((id) => id.slice(0, n))).size < of.length) n++;
    const apart = of.length > 1 || name === zhCN.people.worker || name.startsWith(zhCN.people.carrier('').slice(0, -1));
    for (const id of of) labels.set(id, apart ? zhCN.withNote(name, id.slice(0, n)) : name);
  }
  return labels;
}

/** Keeps the people's names, or drops them when the person signed in changes (null). */
export function keepPeople(people: readonly Person[] | null): void {
  read = people !== null;
  known = people ?? [];
  names = namesOf(known);
}

/** Whether the list of the people has been read. */
export const peopleRead = (): boolean => read;

/** Who did a thing: the person's name, the system's own parts by what they are, otherwise the id; nothing for nobody. */
export function who(id?: string | null): string {
  if (!id) return '';
  return names.get(id) ?? (id === 'cargo-worker' ? zhCN.people.worker : id.startsWith('inbound:') ? zhCN.people.carrier(id.slice('inbound:'.length)) : id);
}

export const peopleQuery = queryOptions({
  queryKey: ['people'],
  queryFn: async ({ signal }) => {
    const people = (await getJSON<{ items?: Person[] }>('/v1/people', signal)).data.items ?? [];
    keepPeople(people);
    return people;
  },
  staleTime: 5 * 60_000,
  refetchInterval: 10 * 60_000,
  retry: false, // the pages wait for the first answer: without one they show the ids
});

/** The people to choose from, those seen in the last 90 days first, then by name. */
export function usePeople(): Person[] {
  const people = useQuery(peopleQuery).data ?? [];
  return [...people].sort((a, b) => Number(b.recent ?? false) - Number(a.recent ?? false) || (a.name ?? '').localeCompare(b.name ?? '', 'zh-CN'));
}

/** Somebody typed into a field: the text, and whether the person said that it is a user id although nobody of the list
 * has it. */
export interface Typed { text: string; asID: boolean }
export const nobodyTyped: Typed = { text: '', asID: false };

/** Who is meant by a text: somebody's id, their name as it is shown, or a name only one has; how many share the name
 * otherwise (0: nobody has it). */
export function personOf(typed: string): { id: string } | { shared: number } {
  const t = typed.trim();
  const one = known.find((p) => p.actor_id === t) ?? known.find((p) => who(p.actor_id) === t);
  const named = known.filter((p) => p.name === t);
  const id = one?.actor_id ?? (named.length === 1 ? named[0]?.actor_id : undefined);
  return id ? { id } : { shared: named.length };
}

/** The id to send for somebody typed, or why there is none: a name two people have, or nobody has, is never sent as an id
 * (V2.199's review, M2). An id nobody of the list has is sent once the person says it is one; ids are printable ASCII
 * without spaces (OpenID Connect's sub). */
export function chosen(x: Typed): { id: string } | { problem: string; mayBeID: boolean } {
  const t = x.text.trim();
  const p = personOf(t);
  if (!t || 'id' in p) return { id: 'id' in p ? p.id : '' };
  if (p.shared > 1) return { problem: zhCN.people.shared(t, p.shared), mayBeID: false };
  if (!/^[\x21-\x7e]+$/.test(t)) return { problem: read ? zhCN.people.nobody(t) : zhCN.people.unread, mayBeID: false };
  return x.asID ? { id: t } : { problem: (read ? zhCN.people.sayID : zhCN.people.sayIDUnread)(t), mayBeID: true };
}
