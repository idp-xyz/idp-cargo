import { useQuery } from '@tanstack/react-query';
import { meQuery } from './queries';
import { can } from './permissions';

// What the signed-in person may do, as /v1/me says (the server's rule; the UI hides what it may not, the server still
// checks every call): useCan()('org:RegisterParty').

export function useCan(): (permission: string) => boolean {
  const me = useQuery(meQuery);
  const grants = { permissions: me.data?.permissions ?? [], namedActions: me.data?.named_actions ?? [] };
  return (permission: string) => can(grants, permission);
}

/** The signed-in person's id, to tell their own proposals from others' (两人复核). */
export function useActor(): string {
  return useQuery(meQuery).data?.actor_id ?? '';
}
