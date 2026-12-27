import type { QueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useCan } from '../../api/grants';
import { useEnums } from '../../api/enums';
import { zhCN } from '../../i18n/zh-CN';
import { Tag } from '../../components/ProblemView';

// What the screening pages share (验收标准_阶段11_界面.md 二十七 1 to 6): the reads, what a case comes down to, and its tones.
// CUS judges and decides who may decide; the pages say what it will ask for.

const s = zhCN.screening;
export type ScreeningCase = components['schemas']['cus.ScreeningCase'];
export type ScreeningRun = components['schemas']['cus.ScreeningRunView'];
export type ScreeningMatch = components['schemas']['cus.ScreeningMatch'];
export type ScreeningList = components['schemas']['cus.ScreeningList'];
export type ScreeningGate = components['schemas']['cus.ScreeningGate'];
export const enc = encodeURIComponent;
export const link = 'text-idpxyz-accent underline';
export const HELD_LIMIT = 200;

export const heldQuery = {
  queryKey: ['screening', 'held'],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: ScreeningCase[] }>(`/v1/screening-cases/held?limit=${HELD_LIMIT}`, signal)).data.items ?? [],
};
export const caseQuery = (id: string) => ({ queryKey: ['screening', 'case', id], queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<ScreeningCase>(`/v1/screening-cases/${enc(id)}`, signal) });
export const listsQuery = {
  queryKey: ['screening', 'lists'],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: ScreeningList[] }>('/v1/screening-lists', signal)).data.items ?? [],
};
export const listQuery = (id: string) => ({ queryKey: ['screening', 'list', id], queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<ScreeningList>(`/v1/screening-lists/${enc(id)}`, signal)).data });
export const gateQuery = { queryKey: ['screening', 'gate'], queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<ScreeningGate>('/v1/screening-gate', signal)).data };

/** After a screening command: every read of screening, and the to-dos it makes or ends. */
export function refreshScreening(qc: QueryClient): void {
  for (const key of ['screening', 'to-dos']) void qc.invalidateQueries({ queryKey: [key] });
}

/** A case's latest run. */
export const latestRun = (c: ScreeningCase): ScreeningRun | undefined => (c.runs ?? []).at(-1);

const rank: Record<string, number> = { LOW: 1, MEDIUM: 2, HIGH: 3 };
/** The highest level among a run's matches (of those that hold, when there are any), and '' for none. */
export function highest(run: ScreeningRun | undefined): string {
  const all = run?.matches ?? [];
  const holding = all.filter((m) => m.holds);
  return (holding.length ? holding : all).reduce((best, m) => ((rank[m.level ?? ''] ?? 0) > (rank[best] ?? 0) ? (m.level ?? '') : best), '');
}

/** What a compliance person may do with a case, and why not what they might expect to: CUS refuses the same (the order's
 * operator releases or reviews nothing; a HIGH match's release is reviewed by another; a confirmed hit is final). */
export function caseSteps(c: ScreeningCase, me: string, allowed: (p: string) => boolean): { release: boolean; review: boolean; confirm: boolean; why: string } {
  const run = latestRun(c);
  const operator = !!run?.operator && run.operator === me;
  const releasedBy = (c.decisions ?? []).filter((d) => d.run_no === run?.no && d.kind === 'RELEASE').at(-1)?.by;
  const held = c.status === 'HELD';
  const pending = c.status === 'PENDING_REVIEW';
  const release = held && allowed('cus:ReleaseScreeningHold');
  const review = pending && allowed('cus:ReviewScreeningRelease');
  const why = operator && (release || review) ? s.case.ownOperator : review && releasedBy === me ? s.case.ownRelease : '';
  return { release: release && !operator, review: review && !operator && releasedBy !== me, confirm: (held || pending) && allowed('cus:ConfirmScreeningHit'), why };
}

/** What the case's status means for whoever decides it. */
export function saysOf(c: ScreeningCase): string {
  return s.case.say[c.status === 'HELD' && highest(latestRun(c)) === 'HIGH' ? 'HELD_HIGH' : (c.status ?? '')] ?? '';
}

export const caseTone = (status?: string) => (status === 'HELD' || status === 'CONFIRMED_HIT' ? 'danger' : status === 'PENDING_REVIEW' ? 'warning' : status === 'HINT' ? 'info' : 'neutral') as 'danger' | 'warning' | 'info' | 'neutral';

export function CaseStatus({ status }: { status?: string }) {
  const enums = useEnums();
  return <Tag tone={caseTone(status)}>{enums.name('cus.screening.status', status)}</Tag>;
}

export function Level({ level }: { level?: string }) {
  const enums = useEnums();
  return level ? <Tag tone={level === 'HIGH' ? 'danger' : level === 'MEDIUM' ? 'warning' : 'neutral'}>{enums.name('cus.screening.level', level)}</Tag> : null;
}

/** A case's subject in words: the party, or which address of which order (its id is "order:role:slot"). */
export function subjectText(c: ScreeningCase, roleName: (role: string) => string): string {
  const id = c.subject_id ?? '';
  if (c.subject_kind !== 'ORDER_ADDRESS') return id;
  const [slot = '', role = ''] = id.split(':').reverse();
  const known = s.held.slots[slot];
  return known && c.order_id ? s.held.ofOrder(c.order_id, s.held.address(roleName(role), known)) : id;
}

/** Whom a case screens; a link for whom that page is. */
export function Subject({ c }: { c: ScreeningCase }) {
  const allowed = useCan();
  const enums = useEnums();
  const text = subjectText(c, (r) => enums.name('com.party.role', r));
  if (c.subject_kind === 'ORDER_ADDRESS')
    return allowed('com:Read') && c.order_id ? <Link to="/orders/$id" params={{ id: c.order_id }} className={link}>{text}</Link> : <span>{text}</span>;
  return allowed('org:Read') ? <Link to="/parties/$id" params={{ id: c.subject_id ?? '' }} className={link}>{text}</Link> : <span>{text}</span>;
}
