import { queryOptions, useQuery } from '@tanstack/react-query';
import type { components } from './schema';
import { getJSON } from './http';
import { zhCN } from '../i18n/zh-CN';

// The names of the tenant's people (V2.199; 验收标准_阶段12_试点准备.md 六): the records keep who did a thing by the id the
// identity platform gives, which says nothing to a reader. The shell reads the people before it shows a page, so who(id)
// is a plain function that any column or sentence can call; a name read later shows at the page's next rendering. Nobody
// of that id among them, or the people not read: the id itself, as before.

export type Person = components['schemas']['bootstrap.Person'];

let names: ReadonlyMap<string, string> = new Map();

/** The names by id; of people with the same name, each with the first part of the id behind it. */
export function namesOf(people: readonly Person[]): Map<string, string> {
  const count = new Map<string, number>();
  for (const p of people) count.set(p.name ?? '', (count.get(p.name ?? '') ?? 0) + 1);
  return new Map(people.filter((p) => p.actor_id && p.name).map((p) => [p.actor_id!, count.get(p.name!)! > 1 ? zhCN.withNote(p.name!, p.actor_id!.slice(0, 8)) : p.name!]));
}

/** Keeps the people's names, or drops them when the person signed in changes. */
export function keepPeople(people: readonly Person[]): void {
  names = namesOf(people);
}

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

/** The id a person means by what they typed: somebody's name as it is shown, or a name only one has; otherwise what was
 * typed, as an id. */
export function personOf(people: readonly Person[], typed: string): string {
  const t = typed.trim();
  const named = people.filter((p) => p.name === t);
  return people.find((p) => p.actor_id === t || who(p.actor_id) === t)?.actor_id ?? (named.length === 1 ? named[0]?.actor_id : undefined) ?? t;
}
