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

// a value is {"id": ..., "at": ms}; a plain id (V2.181 before its review) reads as one
function read(raw: string | null): { id: string; at: number } {
  if (!raw) return { id: '', at: 0 };
  try {
    const v: unknown = JSON.parse(raw);
    if (v && typeof v === 'object' && typeof (v as { id?: unknown }).id === 'string') return { id: (v as { id: string }).id, at: Number((v as { at?: unknown }).at) || 0 };
  } catch {
    /* a plain id */
  }
  return { id: raw, at: 0 };
}

export function currentLegalEntity(): string {
  const k = storageKey();
  if (!k) return '';
  try {
    return read(localStorage.getItem(k)).id;
  } catch {
    return '';
  }
}

/** A sign-in's choice is kept 30 days after it was last made; older ones (sign-ins long gone) are removed (L2). */
const KEEP_MS = 30 * 86_400_000;

export function setLegalEntity(id: string): void {
  const k = storageKey();
  if (!k || id === currentLegalEntity()) return;
  try {
    if (id) localStorage.setItem(k, JSON.stringify({ id, at: Date.now() }));
    else localStorage.removeItem(k);
    for (let i = localStorage.length - 1; i >= 0; i--) {
      const other = localStorage.key(i);
      if (other?.startsWith(prefix) && other !== k && Date.now() - read(localStorage.getItem(other)).at > KEEP_MS) localStorage.removeItem(other);
    }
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
    // only this sign-in's choice, changed in another tab of the same sign-in (another sign-in's is not this tab's, L2)
    if (e.key !== null && e.key === storageKey()) for (const l of listeners) l();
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
