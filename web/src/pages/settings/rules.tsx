import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, reasonProblem } from '../../components/Fields';
import { Already, Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, dayAfter, dayStart, localInstant, newId, today } from '../../components/Lists';
import { figureText } from './figures';

// The rules a tenant chooses for a context (验收标准_阶段11_界面.md 二十六 5): FIN's (V2.194), SEA's, PHY's and EVT's settings
// are one ledger's (internal/foundation/settings) and one set of pages: those in force and where each comes from, a change
// proposed, its effect, who approves, refuses or withdraws it; and, for FIN and SEA, what is looser than the standard and
// what one person approved for themselves. What differs, the figure a value asks for and what a change would do, is the
// set's own (SettingsSet).

const s = zhCN.settings;
const r = s.rules;
const enc = encodeURIComponent;

export interface ItemValue { id?: string; title_zh?: string; parameter?: string; param_unit?: string; param_max?: number }
export interface Item { key?: string; title_zh?: string; default?: string; scope_kinds?: string[]; values?: ItemValue[] }
export interface Entry { scope_kind?: string; scope_id?: string; key?: string; value?: string; param?: number | null; threshold_minor?: number | null }
export interface Setting { key?: string; value?: string; default?: boolean; exception?: boolean; from_scope_kind?: string; change_id?: string; param?: number | null; threshold?: components['schemas']['kernel.Money'] | null }
export interface Change {
  change_id?: string; status?: string; reason?: string; loosening?: boolean; entries?: Entry[];
  proposed_by?: string; proposed_at?: string; effective_at?: string; approved_by?: string; approved_at?: string | null; auto_approved?: boolean; in_force_at?: string | null;
  risk_acknowledgement?: string; held_for_onboarding?: string; cancelled_by?: string; cancelled_at?: string | null; cancel_reason?: string;
}
export interface Scope { kind: string; id: string }

/** What a value needs to be shown: the item, the value and its figure, the legal entity it is set for. */
export interface ValueProps { items: readonly Item[]; itemKey?: string; value?: string; entity?: string; param?: number | null; minor?: number | null; threshold?: Setting['threshold'] }

/** What an entry carries for the figure typed, or what is wrong with it. */
export type FigureOf = (item: Item, value: ItemValue, text: string) => Record<string, unknown> | string;

/** One context's settings: its paths, its permissions and what is its own. */
export interface SettingsSet {
  /** the first key of its queries, and the start of its tables' kept widths */
  id: string;
  widths: string;
  /** /v1/fin/settings, /v1/sea-settings...: the catalogue's, the changes' and the exceptions' paths start with it */
  base: string;
  /** the context of its permissions: fin, sea, phy, evt */
  module: string;
  /** the start of a change's id */
  prefix: string;
  /** set for a legal entity too, not for the company only */
  scoped: boolean;
  /** a single administrator may approve their own loosening, with the risk acknowledged */
  selfApproval: boolean;
  about: Readonly<Record<string, string>>;
  texts?: { note?: string; fromDefault?: string; noChanges?: string };
  Value: (p: ValueProps) => ReactNode;
  /** the values offered in a scope: an amount is a legal entity's, in its own currency */
  offers?: (v: ItemValue, scope: Scope) => boolean;
  /** the field of the figure a value asks for */
  Figure?: (p: { item: Item; value: ItemValue; scope: Scope; text: string; onChange: (text: string) => void }) => ReactNode;
  /** how a figure typed is read, and what stands in the way of any proposal in the scope */
  useFigures: (scope: Scope) => { figureOf: FigureOf; blocked?: string };
  impact?: { sees: (allowed: (grant: string) => boolean) => boolean; Of: (p: { id: string; items: readonly Item[] }) => ReactNode };
  groups?: (items: readonly Item[]) => { title: string; note?: string; items: Item[] }[];
  refresh: (qc: QueryClient) => void;
}

export const catalogueQuery = (set: SettingsSet) => ({
  queryKey: [set.id, 'catalogue'],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Item[] }>(`${set.base}-catalogue`, signal)).data.items ?? [],
});

export const changesQuery = (set: SettingsSet) => ({
  queryKey: [set.id, 'changes'],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Change[] }>(`${set.base}-changes`, signal)).data.items ?? [],
});

/** The onboardings: their own page, and the settings pages, which ask whether a change held for one can still be confirmed. */
export const onboardingsQuery = {
  queryKey: ['onboardings'],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: components['schemas']['org.Onboarding'][] }>('/v1/onboardings', signal)).data.items ?? [],
};

/** The most characters of a change's reason, or of its refusal's or withdrawal's (settings.MaxReason in Go). */
export const MAX_REASON = 500;

const whoWhen = (by?: string, at?: string | null) => (isSet(at) ? <span>{who(by)} · <DateTime at={at} /></span> : null);

/** An item's and a value's Chinese, by the catalogue. */
export function itemTitle(items: readonly Item[], key?: string): string {
  return items.find((i) => i.key === key)?.title_zh ?? key ?? '';
}
export function valueTitle(items: readonly Item[], key?: string, value?: string): string {
  return items.find((i) => i.key === key)?.values?.find((v) => v.id === value)?.title_zh ?? value ?? '';
}

/** A value with its figure in its unit, where it has one. */
export function plainValue(items: readonly Item[], key?: string, value?: string, param?: number | null): string {
  const title = valueTitle(items, key, value);
  const unit = items.find((i) => i.key === key)?.values?.find((v) => v.id === value)?.param_unit;
  return param === undefined || param === null ? title : r.valueWith(title, figureText(param, unit));
}
export const PlainValue = ({ items, itemKey, value, param }: ValueProps) => <>{plainValue(items, itemKey, value, param)}</>;

export const scopeName = (kind?: string, id?: string) => (kind === 'TENANT' ? r.company : r.entityScope(id ?? ''));

export function Entries({ set, items, entries }: { set: SettingsSet; items: readonly Item[]; entries?: readonly Entry[] }) {
  return (
    <ul className="flex min-w-[15rem] flex-col gap-1">
      {(entries ?? []).map((e) => (
        <li key={`${e.scope_kind}/${e.scope_id}/${e.key}`}>{set.scoped && <>{scopeName(e.scope_kind, e.scope_id)}{zhCN.colon}</>}{itemTitle(items, e.key)} → <set.Value items={items} itemKey={e.key} value={e.value} entity={e.scope_id} minor={e.threshold_minor} param={e.param} /></li>
      ))}
    </ul>
  );
}

/** A reason as people read it: those the platform writes for an onboarding's changes (heldReason, withdrawReason in Go) in
 * Chinese, a person's own as they wrote it. */
export function reasonShown(text?: string): string {
  const held = /^onboarding (\S+): proposed by (.+) at \S+; held until the customer's owner confirms the onboarding, which approves it$/.exec(text ?? '');
  if (held) return r.byOnboarding(held[1]!, who(held[2]));
  const withdrawn = /^onboarding (\S+) withdrawn by (.+) at \S+; the reason is in the onboarding's record$/.exec(text ?? '');
  return withdrawn ? r.withdrawnWith(withdrawn[1]!, who(withdrawn[2])) : (text ?? '');
}

// --- the rules in force and their changes ---

/** Who may do what with a change, and when: the ledger's rules, which decide. over: the onboarding a change is held for no
 * longer waits for its confirmation; what it left behind blocks every other change and is withdrawn here. */
export function changeSteps(c: Change, may: { configure: boolean; approve: boolean }, over = false): { approve: boolean; cancel: boolean } {
  if (c.held_for_onboarding) return { approve: false, cancel: over && c.status === 'PROPOSED' && (may.configure || may.approve) };
  return { approve: c.status === 'PROPOSED' && may.approve, cancel: (c.status === 'PROPOSED' || c.status === 'APPROVED') && (may.configure || may.approve) };
}

/** Why a change held for an onboarding still waits, by the onboarding's state. A confirmed one is completed first: once its
 * change is withdrawn, the confirmation can no longer be completed (V2.195's recheck, R2). */
export const heldSays = (id: string, state: string): string => (state === 'PROPOSED' ? r.held(id) : state === 'CONFIRMED' ? r.heldHalf(id) : r.heldOver(id));

/** The legal entities a proposal's notice names, whose own values stay looser than the company's, and how many of their
 * values it leaves out: a long notice is shortened and says how many more there are. */
export function looserEntities(notice = ''): { names: string[]; more: number } {
  return { names: Array.from(new Set(Array.from(notice.matchAll(/(\S+) keeps its own /g), (m) => m[1]!))), more: Number(/; and (\d+) more legal entities/.exec(notice)?.[1] ?? 0) };
}

type ChangeDialog = { propose: Item[]; title: string } | { approve: Change } | { refuse: Change } | { cancel: Change };

export function Rules({ set, entity = '' }: { set: SettingsSet; entity?: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const qc = useQueryClient();
  const [own, setOwn] = useState(false); // the legal entity's rules, not the company's
  const scope: Scope = own && entity ? { kind: 'LEGAL_ENTITY', id: entity } : { kind: 'TENANT', id: '' };
  const catalogue = useQuery(catalogueQuery(set));
  const inForce = useQuery({ queryKey: [set.id, 'scope', scope.kind, scope.id], queryFn: async ({ signal }) => (await getJSON<{ items?: Setting[] }>(set.scoped ? `${set.base}?${new URLSearchParams({ scope_kind: scope.kind, ...(scope.id ? { scope_id: scope.id } : {}) })}` : set.base, signal)).data });
  const changes = useQuery(changesQuery(set));
  const held = (changes.data ?? []).some((c) => c.held_for_onboarding && c.status === 'PROPOSED');
  const onboardings = useQuery({ ...onboardingsQuery, enabled: held && allowed('org:ReadOnboarding') });
  const onboardingState = (c: Change) => (onboardings.data ?? []).find((x) => x.onboarding_id === c.held_for_onboarding)?.state ?? 'PROPOSED';
  const over = (c: Change) => onboardingState(c) !== 'PROPOSED';
  const [dialog, setDialog] = useState<ChangeDialog | null>(null);
  const [shown, setShown] = useState('');
  const [notice, setNotice] = useState('');
  const failed = [catalogue, inForce, changes].find((q) => q.data === undefined && q.isError);
  if (failed) return <ProblemView error={failed.error} onRetry={() => void failed.refetch()} />;
  if (!catalogue.data || !inForce.data || !changes.data) return <LoadingState title={zhCN.states.loading} />;
  const items = catalogue.data;
  const now = inForce.data.items ?? [];
  const may = { configure: allowed(`${set.module}:ConfigureSettings`), approve: allowed(`${set.module}:ApproveSettings`) };
  const show = (d: ChangeDialog) => { setNotice(''); setDialog(d); };
  const done = (text: string) => { setNotice(text); setDialog(null); set.refresh(qc); };
  const from = (x: Setting) => (x.default ? (set.texts?.fromDefault ?? r.fromDefault) : !set.scoped || x.from_scope_kind === 'TENANT' ? r.fromCompany : r.fromEntity);
  const columns: Column<Setting>[] = [
    { id: 'item', header: r.cols.item, accessorFn: (x) => itemTitle(items, x.key), cell: (c) => <span className="flex flex-col"><span>{itemTitle(items, c.row.original.key)}</span><span className="text-[13px] text-idpxyz-textMuted">{set.about[c.row.original.key ?? '']}</span></span> },
    { id: 'value', header: r.cols.value, accessorFn: (x) => valueTitle(items, x.key, x.value), cell: (c) => <set.Value items={items} itemKey={c.row.original.key} value={c.row.original.value} threshold={c.row.original.threshold} param={c.row.original.param} /> },
    { id: 'from', header: r.cols.from, accessorFn: from, cell: (c) => <span className="flex flex-wrap gap-1">{from(c.row.original)}{c.row.original.exception && <Tag tone="warning">{r.exception}</Tag>}</span> },
    { id: 'change', header: r.cols.change, accessorFn: (x) => x.change_id ?? '' },
  ];
  const status = (c: Change) => enums.name('fin.settings.status', c.status);
  const changeColumns: Column<Change>[] = [
    { id: 'id', header: r.changeCols.id, accessorFn: (c) => c.change_id ?? '', cell: (c) => <span className="flex flex-wrap gap-1">{c.row.original.change_id}{c.row.original.loosening && <Tag tone="warning">{r.loosening}</Tag>}</span> },
    { id: 'status', header: r.status, accessorFn: status, cell: (c) => <Tag tone={c.row.original.status === 'PROPOSED' ? 'warning' : c.row.original.status === 'IN_FORCE' ? 'info' : 'neutral'}>{status(c.row.original)}</Tag> },
    { id: 'what', header: r.changeCols.what, enableSorting: false, accessorFn: () => '', cell: (c) => <Entries set={set} items={items} entries={c.row.original.entries} /> },
    { id: 'why', header: r.changeCols.why, accessorFn: (c) => reasonShown(c.reason) },
    { id: 'proposed', header: r.changeCols.proposed, accessorFn: (c) => c.proposed_at ?? '', cell: (c) => whoWhen(c.row.original.proposed_by, c.row.original.proposed_at) },
    { id: 'effective', header: r.changeCols.effective, accessorFn: (c) => (isSet(c.in_force_at) ? c.in_force_at : isSet(c.effective_at) ? c.effective_at : ''), cell: (c) => (isSet(c.row.original.in_force_at) ? <DateTime at={c.row.original.in_force_at} /> : isSet(c.row.original.effective_at) ? <DateTime at={c.row.original.effective_at} /> : c.row.original.status === 'PROPOSED' ? r.atOnce : null) },
    { id: 'approved', header: r.changeCols.approved, accessorFn: (c) => (isSet(c.approved_at) ? c.approved_at : ''), cell: (c) => {
      const x = c.row.original;
      return (
        <span className="flex flex-col">
          {isSet(x.approved_at) && (x.auto_approved ? r.auto : whoWhen(x.approved_by, x.approved_at))}
          {x.risk_acknowledgement && <span className="text-[13px] text-idpxyz-textMuted">{zhCN.finance.titled(r.acknowledgement, x.risk_acknowledgement)}</span>}
          {isSet(x.cancelled_at) && <span>{whoWhen(x.cancelled_by, x.cancelled_at)}{zhCN.colon}{reasonShown(x.cancel_reason)}</span>}
        </span>
      );
    } },
    { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => {
      const x = c.row.original;
      const id = x.change_id ?? '';
      const step = changeSteps(x, may, over(x));
      const waits = step.approve && !set.selfApproval && x.proposed_by === actor; // another person's to decide
      const button = (label: string, name: string, onClick: () => void, extra?: object) => <Button key={label} variant="outline" className="text-[13px]" aria-label={name} onClick={onClick} {...extra}>{label}</Button>;
      return (
        <div className="flex flex-wrap gap-1">
          {(x.status === 'PROPOSED' || x.status === 'APPROVED') && set.impact?.sees(allowed) && button(shown === id ? r.hideImpact : r.impact, r.impactFor(shown === id ? r.hideImpact : r.impact, id), () => setShown(shown === id ? '' : id), { 'aria-expanded': shown === id })}
          {step.approve && !waits && button(r.approve, r.approveOf(id), () => show({ approve: x }))}
          {step.approve && !waits && button(r.refuse, r.refuseOf(id), () => show({ refuse: x }))}
          {step.cancel && button(r.cancel, r.cancelOf(id), () => show({ cancel: x }))}
          {waits && <span className="text-[13px]">{r.ownWaits}</span>}
          {x.held_for_onboarding && x.status === 'PROPOSED' && <span className="text-[13px]">{heldSays(x.held_for_onboarding, onboardingState(x))}</span>}
        </div>
      );
    } },
  ];
  const current = (x: Change) => changes.data.find((c) => c.change_id === x.change_id) ?? x;
  const groups = set.groups?.(items);
  const table = (title: string, rows: readonly Setting[]) => <DataTable caption={title} columns={columns} rows={[...rows]} rowKey={(x) => x.key ?? ''} widthsKey={`${set.widths}s`} />;
  return (
    <>
      <Notice>{notice}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{set.texts?.note ?? r.note}</p>
      {(set.scoped || !groups) && (
        <div className="mb-4 flex flex-wrap items-end gap-3">
          {set.scoped && <FilterSelect label={r.scope} value={scope.kind === 'TENANT' ? '' : 'OWN'} any={r.company} options={entity ? [{ value: 'OWN', label: r.entityScope(entity) }] : []} onChange={(v) => { setNotice(''); setOwn(v === 'OWN'); }} />}
          {may.configure && !groups && <Button variant="outline" className="h-9 text-[14px]" onClick={() => show({ propose: items, title: r.proposeFor(scopeName(scope.kind, scope.id)) })}>{r.propose}</Button>}
          {set.scoped && !entity && <span className="text-[13px] text-idpxyz-textMuted">{r.noEntity}</span>}
        </div>
      )}
      {groups ? groups.map((g) => (
        <Section key={g.title} title={g.title} actions={may.configure && <Button variant="outline" className="text-[13px]" aria-label={r.proposeGroup(g.title)} onClick={() => show({ propose: g.items, title: r.proposeGroup(g.title) })}>{r.propose}</Button>}>
          {g.note && <p className="text-[13px] text-idpxyz-textMuted">{g.note}</p>}
          {table(g.title, now.filter((x) => g.items.some((i) => i.key === x.key)))}
        </Section>
      )) : (
        <Section title={set.scoped ? zhCN.finance.titled(r.inForce, scopeName(scope.kind, scope.id)) : r.inForce}>{table(r.inForce, now)}</Section>
      )}
      <Section title={r.changes}>
        {changes.data.length === 0 ? <p>{set.texts?.noChanges ?? r.noChanges}</p> : <DataTable caption={r.changes} columns={changeColumns} rows={[...changes.data].reverse()} rowKey={(c) => c.change_id ?? ''} widthsKey={`${set.widths}-changes`} />}
        {shown && set.impact && <Section title={r.impactOf(shown)}><set.impact.Of id={shown} items={items} /></Section>}
      </Section>
      {dialog && 'propose' in dialog && <ProposeDialog key={`${scope.kind}/${scope.id}`} set={set} title={dialog.title} items={dialog.propose} now={now} scope={scope} onClose={() => setDialog(null)}
        onDone={(a) => { const looser = looserEntities(a.notice); done([a.version ? r.autoApproved : r.proposed, ...(looser.names.length ? [r.keepLooser(looser.names.join(zhCN.sep), looser.more)] : [])].join(' ')); }} />}
      {dialog && 'approve' in dialog && <ApproveDialog set={set} change={current(dialog.approve)} items={items} onClose={() => setDialog(null)} onDone={() => done(r.done.approve)} />}
      {dialog && 'refuse' in dialog && <EndChangeDialog set={set} change={current(dialog.refuse)} items={items} what="refuse" onClose={() => setDialog(null)} onDone={() => done(r.done.refuse)} />}
      {dialog && 'cancel' in dialog && <EndChangeDialog set={set} change={current(dialog.cancel)} items={items} what="cancel" onClose={() => setDialog(null)} onDone={() => done(r.done.cancel)} />}
    </>
  );
}

/** What a proposal's form holds: a value for each item changed, the figures as typed, by item. */
export interface ChangeForm { values: Readonly<Record<string, string>>; figures: Readonly<Record<string, string>>; reason: string; effective: string }

/** Whether a value asks for a figure: FIN names its parameter, PHY and EVT its unit. */
export const asksFigure = (v?: ItemValue): boolean => !!(v?.parameter || v?.param_unit);

/** A proposal's body as the ledger takes it: the items given another value in one scope, each with its figure. */
export function changeBody(id: string, x: ChangeForm, items: readonly Item[], scope: Scope, figureOf: FigureOf, now = serverNow()): Record<string, unknown> | string {
  const entries: Record<string, unknown>[] = [];
  for (const item of items) {
    const key = item.key ?? '';
    const value = x.values[key];
    if (!value) continue;
    const entry: Record<string, unknown> = { scope_kind: scope.kind, ...(scope.id ? { scope_id: scope.id } : {}), key: item.key, value };
    const chosen = item.values?.find((v) => v.id === value);
    if (chosen && asksFigure(chosen)) {
      const figure = figureOf(item, chosen, x.figures[key] ?? '');
      if (typeof figure === 'string') return figure;
      Object.assign(entry, figure);
    }
    entries.push(entry);
  }
  if (entries.length === 0) return r.nothing;
  const at = localInstant(x.effective);
  if (at === null || (at && Date.parse(at) < Date.parse(now))) return r.past;
  return reasonProblem(x.reason) ?? { change_id: id, entries, reason: x.reason.trim(), ...(at ? { effective_at: at } : {}) };
}

/** What a proposal is answered with: the version it made when it only tightens (FIN and SEA name it differently). */
interface Proposed { notice?: string; version?: number }
const proposedOf = (a: Answer<unknown>): Proposed => {
  const d = a.data as { notice?: string; version?: number; settings_version?: number } | undefined;
  return { notice: d?.notice, version: d?.version || d?.settings_version };
};

function ProposeDialog({ set, title, items, now, scope, onClose, onDone }: { set: SettingsSet; title: string; items: readonly Item[]; now: readonly Setting[]; scope: Scope; onClose: () => void; onDone: (a: Proposed) => void }) {
  const { figureOf, blocked } = set.useFigures(scope);
  const [id] = useState(() => newId(set.prefix));
  const [x, setX] = useState<ChangeForm>({ values: {}, figures: {}, reason: '', effective: '' });
  const change = (patch: Partial<ChangeForm>) => setX((was) => ({ ...was, ...patch }));
  const offered = items.filter((i) => !i.scope_kinds?.length || i.scope_kinds.includes(scope.kind));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={title} description={set.impact ? r.proposeNote : r.proposeNoImpact} path={`${set.base}-changes`} subject={`${scope.kind}/${scope.id}/${items[0]?.key ?? ''}`}
      body={() => blocked ?? changeBody(id, x, offered, scope, figureOf)} onDone={(a) => onDone(proposedOf(a))}>
      {offered.map((i) => {
        const key = i.key ?? '';
        const is = now.find((n) => n.key === key);
        const chosen = i.values?.find((v) => v.id === x.values[key]);
        const values = (i.values ?? []).filter((v) => set.offers?.(v, scope) ?? true);
        return (
          <div key={key} className="flex flex-col gap-2">
            <SelectField label={i.title_zh ?? key} hint={set.about[key]} value={x.values[key] ?? ''} onChange={(v) => change({ values: { ...x.values, [key]: v } })} empty={r.keep(plainValue(items, is?.key, is?.value, is?.param))} options={values.map((v) => ({ value: v.id ?? '', label: v.title_zh ?? '' }))} />
            {chosen && asksFigure(chosen) && set.Figure && <set.Figure item={i} value={chosen} scope={scope} text={x.figures[key] ?? ''} onChange={(v) => change({ figures: { ...x.figures, [key]: v } })} />}
          </div>
        );
      })}
      <DateTimeField label={r.effective} hint={r.effectiveHint} value={x.effective} onChange={(v) => change({ effective: v })} />
      <ReasonField value={x.reason} onChange={(v) => change({ reason: v })} maxLength={MAX_REASON} />
    </CommandDialog>
  );
}

const changePath = (set: SettingsSet, c: Change, rest: string) => `${set.base}-changes/${enc(c.change_id ?? '')}/${rest}`;

/** What to say of a change somebody else decided or withdrew, or that came into force, since the dialog was opened. */
function useMoved(c: Change, takes: readonly string[]): string | undefined {
  const enums = useEnums();
  return takes.includes(c.status ?? '') ? undefined : r.nowStatus(enums.name('fin.settings.status', c.status));
}

function ApproveDialog({ set, change, items, onClose, onDone }: { set: SettingsSet; change: Change; items: readonly Item[]; onClose: () => void; onDone: () => void }) {
  const actor = useActor();
  const qc = useQueryClient();
  const [text, setText] = useState('');
  const own = change.proposed_by === actor;
  const already = useMoved(change, ['PROPOSED']);
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={r.approveOf(change.change_id ?? '')} description={set.impact ? r.approveNote : r.approveNoImpact} path={changePath(set, change, 'approve')} submitLabel={r.approve} onRefused={() => set.refresh(qc)}
      body={() => already ?? (!own ? {} : text.trim() ? { risk_acknowledgement: text.trim() } : zhCN.command.required(r.acknowledgement))} onDone={onDone}>
      <Already text={already} />
      <Entries set={set} items={items} entries={change.entries} />
      <p>{zhCN.finance.titled(zhCN.withNote(r.changeCols.why, who(change.proposed_by)), change.reason ?? '')}</p>
      {own && <p className="text-amber-900">{r.ownNote}</p>}
      {own && <ReasonField label={r.acknowledgement} hint={r.acknowledgementHint} value={text} onChange={setText} maxLength={2000} />}
      {set.impact && <set.impact.Of id={change.change_id ?? ''} items={items} />}
    </CommandDialog>
  );
}

function EndChangeDialog({ set, change, items, what, onClose, onDone }: { set: SettingsSet; change: Change; items: readonly Item[]; what: 'refuse' | 'cancel'; onClose: () => void; onDone: () => void }) {
  const qc = useQueryClient();
  const [reason, setReason] = useState('');
  const already = useMoved(change, what === 'refuse' ? ['PROPOSED'] : ['PROPOSED', 'APPROVED']);
  const id = change.change_id ?? '';
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={what === 'refuse' ? r.refuseOf(id) : r.cancelOf(id)} description={what === 'refuse' ? r.refuseNote : r.cancelNote} path={changePath(set, change, what)}
      submitLabel={what === 'refuse' ? r.refuse : r.cancel} body={() => already ?? reasonProblem(reason) ?? { reason: reason.trim() }} onDone={onDone} onRefused={() => set.refresh(qc)}>
      <Already text={already} />
      <Entries set={set} items={items} entries={change.entries} />
      <ReasonField value={reason} onChange={setReason} maxLength={MAX_REASON} />
    </CommandDialog>
  );
}

// --- a review and its conclusion ---

/** A review's conclusion: accepted or not, and what is not accepted is explained. */
export function conclusionBody(conclusion: string, note: string): Record<string, unknown> | string {
  if (!conclusion) return zhCN.command.required(s.review.conclusion);
  if (conclusion === 'NOT_ACCEPTED' && !note.trim()) return s.review.noteNeeded;
  return { conclusion, ...(note.trim() ? { note: note.trim() } : {}) };
}

export function ConcludeDialog({ title, description, path, submit, onClose, onDone, refresh, children }: { title: string; description: string; path: string; submit: string; onClose: () => void; onDone: () => void; refresh: (qc: QueryClient) => void; children?: ReactNode }) {
  const enums = useEnums();
  const qc = useQueryClient();
  const [conclusion, setConclusion] = useState('');
  const [note, setNote] = useState('');
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={title} description={description} path={path} submitLabel={submit} body={() => conclusionBody(conclusion, note)} onDone={onDone} onRefused={() => refresh(qc)}>
      {children}
      <SelectField label={s.review.conclusion} value={conclusion} onChange={setConclusion} empty="" options={enums.options('fin.after_the_fact.conclusion')} />
      <ReasonField label={s.review.note_} hint={s.review.noteNeeded} value={note} onChange={setNote} maxLength={2000} optional={conclusion !== 'NOT_ACCEPTED'} />
    </CommandDialog>
  );
}

// --- what is looser than the standard, and what one person approved for themselves ---

export interface ExceptionLine extends Entry { than_value?: string; proposed_by?: string; approved_by?: string; change_id?: string }
interface Reviewed { change_id?: string; approved_by?: string; approved_at?: string; acknowledgement?: string; entries?: Entry[]; reviewed_by?: string; conclusion?: string; note?: string }
/** The exceptions of a period; work is FIN's alone (who submitted and confirmed shares). */
interface Report {
  looser_than_standard?: ExceptionLine[]; exceptions?: ExceptionLine[]; changers?: { actor_id?: string; proposed?: number; approved?: number }[];
  work?: { actor_id?: string; submitted?: number; confirmed?: number }[] | null; declarations?: { onboarding_id?: string; administrator_id?: string; confirmed_by?: string; declared_at?: string }[];
}

export function Exceptions({ set }: { set: SettingsSet }) {
  const allowed = useCan();
  const [days, setDays] = useState(() => ({ from: today(-90), to: today() }));
  const [asked, setAsked] = useState(days);
  const wrong = !days.from || !days.to || days.from > days.to;
  const period = `${new URLSearchParams({ from: dayStart(asked.from) ?? '', to: dayAfter(asked.to) ?? '' })}`;
  return (
    <>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{s.exceptions.note}</p>
      <div className="mb-4 flex flex-wrap items-end gap-2">
        <FilterForm onApply={() => { if (!wrong) setAsked(days); }}>
          <FilterText label={s.exceptions.from} type="date" value={days.from} onChange={(v) => setDays((x) => ({ ...x, from: v }))} />
          <FilterText label={s.exceptions.to} type="date" value={days.to} onChange={(v) => setDays((x) => ({ ...x, to: v }))} />
        </FilterForm>
        {wrong && <span role="alert" className="text-[13px] text-amber-900">{s.exceptions.wrong}</span>}
      </div>
      {allowed(`${set.module}:ReviewSettingsExceptions`) && <SelfApprovals set={set} period={period} />}
      {allowed(`${set.module}:ApproveSettings`) && <Looser set={set} period={period} />}
    </>
  );
}

/** An exception's cells in the export: words, not codes; an amount is told by its change, in its legal entity's currency. */
export function exceptionCells(items: readonly Item[], e: ExceptionLine): unknown[] {
  return [scopeName(e.scope_kind, e.scope_id), itemTitle(items, e.key), valueTitle(items, e.key, e.value), valueTitle(items, e.key, e.than_value), e.proposed_by, e.approved_by, e.change_id];
}

function SelfApprovals({ set, period }: { set: SettingsSet; period: string }) {
  const enums = useEnums();
  const actor = useActor();
  const allowed = useCan();
  const qc = useQueryClient();
  const [open, setOpen] = useState('');
  const [notice, setNotice] = useState('');
  // who reviews may hold the review's name alone, and then reads no catalogue: the codes stand for the names
  const reads = allowed(`${set.module}:Read`) || allowed(`${set.module}:ConfigureSettings`) || allowed(`${set.module}:ApproveSettings`);
  const catalogue = useQuery({ ...catalogueQuery(set), enabled: reads });
  const q = useQuery({ queryKey: [set.id, 'self', period], queryFn: async ({ signal }) => (await getJSON<{ pending?: Reviewed[]; reviewed?: Reviewed[] }>(`${set.base}-self-approvals?${period}`, signal)).data });
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const items = catalogue.data ?? [];
  const rows: Reviewed[] = [...(q.data.pending ?? []), ...(q.data.reviewed ?? [])];
  const columns: Column<Reviewed>[] = [
    { id: 'id', header: r.changeCols.id, accessorFn: (x) => x.change_id ?? '' },
    { id: 'what', header: r.changeCols.what, enableSorting: false, accessorFn: () => '', cell: (c) => <Entries set={set} items={items} entries={c.row.original.entries} /> },
    { id: 'by', header: s.exceptions.approvedBy, accessorFn: (x) => x.approved_at ?? '', cell: (c) => whoWhen(c.row.original.approved_by, c.row.original.approved_at) },
    { id: 'risk', header: s.exceptions.acknowledgement, accessorFn: (x) => x.acknowledgement ?? '' },
    { id: 'result', header: s.exceptions.result, accessorFn: (x) => (x.reviewed_by ? s.exceptions.reviewed(who(x.reviewed_by), enums.name('fin.after_the_fact.conclusion', x.conclusion)) : s.exceptions.waiting), cell: (c) => {
      const x = c.row.original;
      if (x.reviewed_by) return <span className="flex flex-col"><span>{s.exceptions.reviewed(who(x.reviewed_by), enums.name('fin.after_the_fact.conclusion', x.conclusion))}</span>{x.note && <span className="text-[13px] text-idpxyz-textMuted">{x.note}</span>}</span>;
      // the one who approved it does not review it: another person's to do
      return <span className="flex flex-wrap items-center gap-1"><Tag tone="warning">{s.exceptions.waiting}</Tag>{x.approved_by !== actor && <Button variant="outline" className="text-[13px]" aria-label={s.exceptions.reviewOf(x.change_id ?? '')} onClick={() => { setNotice(''); setOpen(x.change_id ?? ''); }}>{s.exceptions.review}</Button>}</span>;
    } },
  ];
  return (
    <Section title={s.exceptions.self}>
      <Notice>{notice}</Notice>
      {rows.length === 0 ? <p>{s.exceptions.selfNone}</p> : <DataTable caption={s.exceptions.self} columns={columns} rows={rows} rowKey={(x) => x.change_id ?? ''}
        csv={{ name: `${s.exceptions.self}.csv`, header: [r.changeCols.id, r.changeCols.what, s.exceptions.approvedBy, s.exceptions.approvedAt, s.exceptions.acknowledgement, s.exceptions.reviewer, s.review.conclusion, s.review.note_],
          cells: (x) => [x.change_id, (x.entries ?? []).map((e) => `${scopeName(e.scope_kind, e.scope_id)}${zhCN.colon}${itemTitle(items, e.key)} → ${valueTitle(items, e.key, e.value)}`).join(zhCN.sep), x.approved_by, x.approved_at, x.acknowledgement, x.reviewed_by, enums.name('fin.after_the_fact.conclusion', x.conclusion), x.note] }} />}
      {open && <ConcludeDialog title={s.exceptions.reviewOf(open)} description={s.exceptions.reviewNote} path={`${set.base}-changes/${enc(open)}/review-self-approval`} submit={s.exceptions.review} refresh={set.refresh} onClose={() => setOpen('')} onDone={() => { setNotice(s.exceptions.done); setOpen(''); set.refresh(qc); }}>
        <Entries set={set} items={items} entries={rows.find((x) => x.change_id === open)?.entries} />
      </ConcludeDialog>}
    </Section>
  );
}

function Looser({ set, period }: { set: SettingsSet; period: string }) {
  const catalogue = useQuery(catalogueQuery(set));
  const q = useQuery({ queryKey: [set.id, 'exceptions', period], queryFn: async ({ signal }) => (await getJSON<Report>(`${set.base}-exceptions?${period}`, signal)).data });
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const x = q.data;
  const items = catalogue.data ?? [];
  const t = s.exceptions;
  const columns: Column<ExceptionLine>[] = [
    { id: 'scope', header: t.cols.scope, accessorFn: (e) => scopeName(e.scope_kind, e.scope_id) },
    { id: 'item', header: t.cols.item, accessorFn: (e) => itemTitle(items, e.key) },
    { id: 'value', header: t.cols.value, accessorFn: (e) => valueTitle(items, e.key, e.value), cell: (c) => <set.Value items={items} itemKey={c.row.original.key} value={c.row.original.value} entity={c.row.original.scope_id} minor={c.row.original.threshold_minor} /> },
    { id: 'than', header: t.cols.than, accessorFn: (e) => valueTitle(items, e.key, e.than_value) },
    { id: 'proposed', header: t.cols.proposed, accessorFn: (e) => who(e.proposed_by) },
    { id: 'approved', header: t.cols.approved, accessorFn: (e) => who(e.approved_by) },
    { id: 'change', header: r.changeCols.id, accessorFn: (e) => e.change_id ?? '' },
  ];
  const table = (title: string, rows: readonly ExceptionLine[]) => (
    <Section title={title}>{rows.length === 0 ? <p>{t.nothing}</p> : <DataTable caption={title} columns={columns} rows={[...rows]} rowKey={(e) => `${e.scope_kind}/${e.scope_id}/${e.key}`}
      csv={{ name: `${title}.csv`, header: [t.cols.scope, t.cols.item, t.cols.value, t.cols.than, t.cols.proposed, t.cols.approved, r.changeCols.id], cells: (e) => exceptionCells(items, e) }} />}</Section>
  );
  return (
    <>
      {table(t.looser, x.looser_than_standard ?? [])}
      {table(t.exceptions, x.exceptions ?? [])}
      <Section title={t.changers}>
        {(x.changers ?? []).length === 0 ? <p>{t.nothing}</p> : <DataTable caption={t.changers} rows={x.changers ?? []} rowKey={(a) => a.actor_id ?? ''}
          columns={[{ id: 'who', header: t.who, accessorFn: (a) => who(a.actor_id) }, { id: 'proposed', header: t.proposedN, accessorFn: (a) => a.proposed ?? 0, sortFn: 'basic' }, { id: 'approved', header: t.approvedN, accessorFn: (a) => a.approved ?? 0, sortFn: 'basic' }]} />}
      </Section>
      {'work' in x && (
        <Section title={t.work}>
          {(x.work ?? []).length === 0 ? <p>{t.nothing}</p> : <DataTable caption={t.work} rows={x.work ?? []} rowKey={(a) => a.actor_id ?? ''}
            columns={[{ id: 'who', header: t.who, accessorFn: (a) => who(a.actor_id) }, { id: 'submitted', header: t.submittedN, accessorFn: (a) => a.submitted ?? 0, sortFn: 'basic' }, { id: 'confirmed', header: t.confirmedN, accessorFn: (a) => a.confirmed ?? 0, sortFn: 'basic' }]} />}
        </Section>
      )}
      {(x.declarations ?? []).length > 0 && (
        <Section title={t.declarations}><ul>{(x.declarations ?? []).map((d) => <li key={d.onboarding_id}>{t.declaration(who(d.administrator_id), who(d.confirmed_by), d.onboarding_id ?? '')} · <DateTime at={d.declared_at} /></li>)}</ul></Section>
      )}
    </>
  );
}
