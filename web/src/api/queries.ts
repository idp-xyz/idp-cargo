import { queryOptions } from '@tanstack/react-query';
import type { components } from './schema';
import { getJSON } from './http';
import { syncServerClock } from './clock';

// The reads the shell and the to-dos page make, as TanStack Query options (验收标准_阶段11_界面.md 十 17).

export type Me = components['schemas']['bootstrap.Me'];
export type ToDo = components['schemas']['bootstrap.ToDo'];
export type ToDoList = components['schemas']['bootstrap.ToDoList'];
export type Enumerations = components['schemas']['bootstrap.Enumerations'];

export const meQuery = queryOptions({
  queryKey: ['me'],
  queryFn: async ({ signal }) => {
    const local = Date.now();
    const { data } = await getJSON<Me>('/v1/me', signal);
    if (data.server_time) syncServerClock(data.server_time, local);
    return data;
  },
  staleTime: 5 * 60_000,
});

export const enumerationsQuery = queryOptions({
  queryKey: ['enumerations'],
  queryFn: async ({ signal }) => (await getJSON<Enumerations>('/v1/enumerations', signal)).data,
  staleTime: Infinity,
});

/** The to-dos of a role (or all the person may read), every 30 s while the page is in front. */
export const toDosQuery = (role: string) =>
  queryOptions({
    queryKey: ['to-dos', role],
    queryFn: async ({ signal }) => (await getJSON<ToDoList>(`/v1/to-dos${role ? `?role=${encodeURIComponent(role)}` : ''}`, signal)).data,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });

/** A GET's answer as it is, for the raw view. */
export const rawQuery = (path: string) =>
  queryOptions({
    queryKey: ['raw', path],
    queryFn: async ({ signal }) => (await getJSON<unknown>(path, signal)).data,
  });

/** The Chinese name of a value in an enumeration field, or the value itself. */
export function nameOf(enums: Enumerations | undefined, field: string, value: string | undefined): string {
  if (!value) return '';
  const f = enums?.items?.find((e) => e.field === field);
  return f?.values?.find((v) => v.value === value)?.zh || value;
}
