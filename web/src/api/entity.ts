import { useSyncExternalStore } from 'react';
import { getSession } from '../auth/session';
import type { components } from './schema';
import { getJSON } from './http';

// The current legal entity (验收标准_阶段11_界面.md 十二 4): chosen in the title bar among the verified legal entities and
// kept on this machine for the sign-in; the lists of quotes, orders and shipments narrow by it and a new one takes it.
// Changing it, here or in another tab of this browser, closes the dialogs not yet sent (CommandDialog).

const prefix = 'cargopai.legal-entity:';
const listeners = new Set<() => void>();

function storageKey(): string | null {
  const s = getSession();
  return s ? prefix + s.login : null;
}

export function currentLegalEntity(): string {
  const k = storageKey();
  if (!k) return '';
  try {
    return localStorage.getItem(k) ?? '';
  } catch {
    return '';
  }
}

export function setLegalEntity(id: string): void {
  const k = storageKey();
  if (!k || id === currentLegalEntity()) return;
  try {
    if (id) localStorage.setItem(k, id);
    else localStorage.removeItem(k);
  } catch {
    /* storage refused: the choice lasts this page only */
  }
  for (const l of listeners) l();
}

/** Calls l when the current legal entity changes, in this tab or another; returns the unsubscription. */
export function onLegalEntityChange(l: () => void): () => void {
  listeners.add(l);
  return () => void listeners.delete(l);
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (e) => {
    if (e.key?.startsWith(prefix)) for (const l of listeners) l();
  });
}

export function useLegalEntity(): string {
  return useSyncExternalStore(onLegalEntityChange, currentLegalEntity, () => '');
}

export type LegalEntityRef = components['schemas']['org.LegalEntityRef'];

/** The tenant's legal entities (ORG), as the title bar and the master data read them. */
export const legalEntitiesQuery = {
  queryKey: ['legal-entities'],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<{ items?: LegalEntityRef[] }>('/v1/legal-entities', signal),
};

/** The legal entities a business record may be made under: the verified ones. */
export function verifiedOf(items: LegalEntityRef[] | undefined): LegalEntityRef[] {
  return (items ?? []).filter((e) => e.status === 'VERIFIED');
}
