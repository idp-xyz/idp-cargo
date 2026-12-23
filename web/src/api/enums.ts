import { useQuery } from '@tanstack/react-query';
import { enumerationsQuery, nameOf } from './queries';

// The enumerations' Chinese names, as a hook: name('org.party.status', 'ACTIVE') is 有效; an unknown value is itself.

export function useEnums() {
  const q = useQuery(enumerationsQuery);
  const values = (field: string) => q.data?.items?.find((e) => e.field === field)?.values ?? [];
  return {
    ready: q.isSuccess,
    name: (field: string, value: string | undefined | null) => nameOf(q.data, field, value ?? undefined),
    values,
    options: (field: string) => values(field).map((v) => ({ value: v.value ?? '', label: v.zh ?? v.value ?? '' })),
  };
}
