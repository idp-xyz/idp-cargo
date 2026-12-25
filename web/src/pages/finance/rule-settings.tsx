import { useState, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, dayAfter, dayStart, localInstant, moneyText, newId, today, useCurrencyDigits } from '../../components/Lists';
import { refreshFinance } from './jobs';
import { Notice } from './periods';
import { PoolLink } from './pools';
import { JobLink, ShipmentLink, amountOf, enc, moneyColumn, policyQuery, type FinMoney, type FinReceipt } from './shared';
import { Already, type Digits } from './settling';

// The rules a tenant chooses for its finance (验收标准_阶段11_界面.md 二十五 11 to 13): those in force for the company or a legal
// entity, a change proposed, its effect, and who approves, refuses or withdraws it; the week's attributions made without a
// second person, a voucher or a statement, signed for; what is looser than the standard, and what one person approved for
// themselves. FIN's catalogue names the items and their values in Chinese, from strict to loose.

const s = zhCN.finSettings;
const r = zhCN.finSettings.rules;
type Settings = components['schemas']['fin.FinSettings'];
type Setting = components['schemas']['fin.FinSetting'];
type Catalogue = components['schemas']['fin.FinSettingsCatalogue'];
type Item = components['schemas']['fin.FinSettingItem'];
type Change = components['schemas']['fin.FinSettingsChange'];
type Entry = components['schemas']['fin.FinSettingEntryView'];
type Impact = components['schemas']['fin.FinSettingsChangeImpact'];

const catalogueQuery = {
  queryKey: ['fin-settings', 'catalogue'],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<Catalogue>('/v1/fin/settings-catalogue', signal)).data.items ?? [],
};

const whoWhen = (by?: string, at?: string | null) => (isSet(at) ? <span>{by} · <DateTime at={at} /></span> : null);

/** An item's and a value's Chinese, by the catalogue. */
export function itemTitle(items: readonly Item[], key?: string): string {
  return items.find((i) => i.key === key)?.title_zh ?? key ?? '';
}
export function valueTitle(items: readonly Item[], key?: string, value?: string): string {
  return items.find((i) => i.key === key)?.values?.find((v) => v.id === value)?.title_zh ?? value ?? '';
}

const scopeName = (kind?: string, id?: string) => (kind === 'TENANT' ? r.company : r.entityScope(id ?? ''));

/** A value with its amount, which is in the functional currency of the legal entity it is set for. */
function Value({ items, itemKey, value, entity, threshold, minor }: { items: readonly Item[]; itemKey?: string; value?: string; entity?: string; threshold?: FinMoney | null; minor?: number | null }) {
  const digits = useCurrencyDigits();
  const policy = useQuery({ ...policyQuery(entity ?? ''), enabled: !!entity && !threshold && minor !== undefined && minor !== null });
  const m = threshold ?? (minor !== undefined && minor !== null && policy.data ? { currency: policy.data.data.functional_currency, minor } : undefined);
  const title = valueTitle(items, itemKey, value);
  return <>{m?.currency ? r.valueWith(title, moneyText(m.minor ?? 0, m.currency, digits(m.currency))) : title}</>;
}

function Entries({ items, entries }: { items: readonly Item[]; entries?: readonly Entry[] }) {
  return (
    <ul className="flex flex-col gap-1">
      {(entries ?? []).map((e) => (
        <li key={`${e.scope_kind}/${e.scope_id}/${e.key}`}>{scopeName(e.scope_kind, e.scope_id)}{zhCN.colon}{itemTitle(items, e.key)} → <Value items={items} itemKey={e.key} value={e.value} entity={e.scope_id} minor={e.threshold_minor} /></li>
      ))}
    </ul>
  );
}

// --- the rules in force and their changes ---

/** Who may do what with a change, and when: FIN's rules, which decide. */
export function changeSteps(c: Change, may: { configure: boolean; approve: boolean }): { approve: boolean; cancel: boolean } {
  if (c.held_for_onboarding) return { approve: false, cancel: false };
  return { approve: c.status === 'PROPOSED' && may.approve, cancel: (c.status === 'PROPOSED' || c.status === 'APPROVED') && (may.configure || may.approve) };
}

/** Who is told what a change would do (fin's authorizeImpact): who proposes or approves one, and who sees profits. */
export const seesImpact = (allowed: (grant: string) => boolean): boolean => ['fin:ReadProfit', 'fin:ConfigureSettings', 'fin:ApproveSettings'].some(allowed);

/** The legal entities a proposal's notice names, whose own values stay looser than the company's, and how many of their
 * values it leaves out: FIN shortens a long notice and says how many more there are. */
export function looserEntities(notice = ''): { names: string[]; more: number } {
  return { names: Array.from(new Set(Array.from(notice.matchAll(/(\S+) keeps its own /g), (m) => m[1]!))), more: Number(/; and (\d+) more legal entities/.exec(notice)?.[1] ?? 0) };
}

type ChangeDialog = 'propose' | { approve: Change } | { refuse: Change } | { cancel: Change };

export function Rules({ entity }: { entity: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const [own, setOwn] = useState(false); // the legal entity's rules, not the company's
  const scope = own && entity ? { kind: 'LEGAL_ENTITY', id: entity } : { kind: 'TENANT', id: '' };
  const catalogue = useQuery(catalogueQuery);
  const inForce = useQuery({ queryKey: ['fin-settings', 'scope', scope.kind, scope.id], queryFn: async ({ signal }) => (await getJSON<Settings>(`/v1/fin/settings?${new URLSearchParams({ scope_kind: scope.kind, ...(scope.id ? { scope_id: scope.id } : {}) })}`, signal)).data });
  const changes = useQuery({ queryKey: ['fin-settings', 'changes'], queryFn: async ({ signal }) => (await getJSON<{ items?: Change[] }>('/v1/fin/settings-changes', signal)).data.items ?? [] });
  const [dialog, setDialog] = useState<ChangeDialog | null>(null);
  const [shown, setShown] = useState('');
  const [notice, setNotice] = useState('');
  const failed = [catalogue, inForce, changes].find((q) => q.data === undefined && q.isError);
  if (failed) return <ProblemView error={failed.error} onRetry={() => void failed.refetch()} />;
  if (!catalogue.data || !inForce.data || !changes.data) return <LoadingState title={zhCN.states.loading} />;
  const items = catalogue.data;
  const may = { configure: allowed('fin:ConfigureSettings'), approve: allowed('fin:ApproveSettings') };
  const show = (d: ChangeDialog) => { setNotice(''); setDialog(d); };
  const done = (text: string) => { setNotice(text); setDialog(null); refreshFinance(qc); };
  const columns: Column<Setting>[] = [
    { id: 'item', header: r.cols.item, accessorFn: (x) => itemTitle(items, x.key), cell: (c) => <span className="flex flex-col"><span>{itemTitle(items, c.row.original.key)}</span><span className="text-[13px] text-idpxyz-textMuted">{r.about[c.row.original.key ?? '']}</span></span> },
    { id: 'value', header: r.cols.value, accessorFn: (x) => valueTitle(items, x.key, x.value), cell: (c) => <Value items={items} itemKey={c.row.original.key} value={c.row.original.value} threshold={c.row.original.threshold} /> },
    { id: 'from', header: r.cols.from, accessorFn: (x) => (x.default ? r.fromDefault : x.from_scope_kind === 'TENANT' ? r.fromCompany : r.fromEntity), cell: (c) => <span className="flex flex-wrap gap-1">{c.row.original.default ? r.fromDefault : c.row.original.from_scope_kind === 'TENANT' ? r.fromCompany : r.fromEntity}{c.row.original.exception && <Tag tone="warning">{r.exception}</Tag>}</span> },
    { id: 'change', header: r.cols.change, accessorFn: (x) => x.change_id ?? '' },
  ];
  const status = (c: Change) => enums.name('fin.settings.status', c.status);
  const changeColumns: Column<Change>[] = [
    { id: 'id', header: r.changeCols.id, accessorFn: (c) => c.change_id ?? '', cell: (c) => <span className="flex flex-wrap gap-1">{c.row.original.change_id}{c.row.original.loosening && <Tag tone="warning">{r.loosening}</Tag>}</span> },
    { id: 'status', header: s.state, accessorFn: status, cell: (c) => <Tag tone={c.row.original.status === 'PROPOSED' ? 'warning' : c.row.original.status === 'IN_FORCE' ? 'info' : 'neutral'}>{status(c.row.original)}</Tag> },
    { id: 'what', header: r.changeCols.what, enableSorting: false, accessorFn: () => '', cell: (c) => <Entries items={items} entries={c.row.original.entries} /> },
    { id: 'why', header: r.changeCols.why, accessorFn: (c) => c.reason ?? '' },
    { id: 'proposed', header: r.changeCols.proposed, accessorFn: (c) => c.proposed_at ?? '', cell: (c) => whoWhen(c.row.original.proposed_by, c.row.original.proposed_at) },
    { id: 'effective', header: r.changeCols.effective, accessorFn: (c) => (isSet(c.in_force_at) ? c.in_force_at : isSet(c.effective_at) ? c.effective_at : ''), cell: (c) => (isSet(c.row.original.in_force_at) ? <DateTime at={c.row.original.in_force_at} /> : isSet(c.row.original.effective_at) ? <DateTime at={c.row.original.effective_at} /> : c.row.original.status === 'PROPOSED' ? r.atOnce : null) },
    { id: 'approved', header: r.changeCols.approved, accessorFn: (c) => (isSet(c.approved_at) ? c.approved_at : ''), cell: (c) => {
      const x = c.row.original;
      return (
        <span className="flex flex-col">
          {isSet(x.approved_at) && (x.auto_approved ? r.auto : whoWhen(x.approved_by, x.approved_at))}
          {x.risk_acknowledgement && <span className="text-[13px] text-idpxyz-textMuted">{zhCN.finance.titled(r.acknowledgement, x.risk_acknowledgement)}</span>}
          {isSet(x.cancelled_at) && <span>{whoWhen(x.cancelled_by, x.cancelled_at)}{zhCN.colon}{x.cancel_reason}</span>}
        </span>
      );
    } },
    { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => {
      const x = c.row.original;
      const id = x.change_id ?? '';
      const step = changeSteps(x, may);
      const button = (label: string, name: string, onClick: () => void, extra?: object) => <Button key={label} variant="outline" className="text-[13px]" aria-label={name} onClick={onClick} {...extra}>{label}</Button>;
      return (
        <div className="flex flex-wrap gap-1">
          {(x.status === 'PROPOSED' || x.status === 'APPROVED') && seesImpact(allowed) && button(shown === id ? r.hideImpact : r.impact, r.impactOf(id), () => setShown(shown === id ? '' : id), { 'aria-expanded': shown === id })}
          {step.approve && button(r.approve, r.approveOf(id), () => show({ approve: x }))}
          {step.approve && button(r.refuse, r.refuseOf(id), () => show({ refuse: x }))}
          {step.cancel && button(r.cancel, r.cancelOf(id), () => show({ cancel: x }))}
          {x.held_for_onboarding && x.status === 'PROPOSED' && <span className="text-[13px]">{r.held(x.held_for_onboarding)}</span>}
        </div>
      );
    } },
  ];
  const current = (x: Change) => changes.data.find((c) => c.change_id === x.change_id) ?? x;
  return (
    <>
      <Notice>{notice}</Notice>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{r.note}</p>
      <div className="mb-4 flex flex-wrap items-end gap-3">
        <FilterSelect label={r.scope} value={scope.kind === 'TENANT' ? '' : 'OWN'} any={r.company} options={entity ? [{ value: 'OWN', label: r.entityScope(entity) }] : []} onChange={(v) => { setNotice(''); setOwn(v === 'OWN'); }} />
        {may.configure && <Button variant="outline" className="h-9 text-[14px]" onClick={() => show('propose')}>{r.propose}</Button>}
        {!entity && <span className="text-[13px] text-idpxyz-textMuted">{r.noEntity}</span>}
      </div>
      <Section title={zhCN.finance.titled(r.inForce, scopeName(scope.kind, scope.id))}>
        <DataTable caption={r.inForce} columns={columns} rows={inForce.data.items ?? []} rowKey={(x) => x.key ?? ''} widthsKey="fin-rules" />
      </Section>
      <Section title={r.changes}>
        {changes.data.length === 0 ? <p>{r.noChanges}</p> : <DataTable caption={r.changes} columns={changeColumns} rows={[...changes.data].reverse()} rowKey={(c) => c.change_id ?? ''} widthsKey="fin-rule-changes" />}
        {shown && <Section title={r.impactOf(shown)}><ImpactOf id={shown} items={items} /></Section>}
      </Section>
      {dialog === 'propose' && <ProposeDialog key={`${scope.kind}/${scope.id}`} items={items} now={inForce.data.items ?? []} scope={scope} onClose={() => setDialog(null)}
        onDone={(a) => { const looser = looserEntities(a.notice); done([a.version ? r.autoApproved : r.proposed, ...(looser.names.length ? [r.keepLooser(looser.names.join(zhCN.sep), looser.more)] : [])].join(' ')); }} />}
      {dialog && typeof dialog === 'object' && 'approve' in dialog && <ApproveDialog change={current(dialog.approve)} items={items} onClose={() => setDialog(null)} onDone={() => done(r.done.approve)} />}
      {dialog && typeof dialog === 'object' && 'refuse' in dialog && <EndChangeDialog change={current(dialog.refuse)} items={items} what="refuse" onClose={() => setDialog(null)} onDone={() => done(r.done.refuse)} />}
      {dialog && typeof dialog === 'object' && 'cancel' in dialog && <EndChangeDialog change={current(dialog.cancel)} items={items} what="cancel" onClose={() => setDialog(null)} onDone={() => done(r.done.cancel)} />}
    </>
  );
}

export interface ProposalForm { values: Readonly<Record<string, string>>; threshold: string; reason: string; effective: string }

/** A proposal's body as FIN takes it: the items given another value in one scope, the amount a value asks for in the
 * legal entity's functional currency. */
export function proposalBody(id: string, x: ProposalForm, items: readonly Item[], scope: { kind: string; id: string }, currency: string, digits: Digits, now = serverNow()): Record<string, unknown> | string {
  const entries: Record<string, unknown>[] = [];
  for (const item of items) {
    const value = x.values[item.key ?? ''];
    if (!value) continue;
    const entry: Record<string, unknown> = { scope_kind: scope.kind, ...(scope.id ? { scope_id: scope.id } : {}), key: item.key, value };
    if (item.values?.find((v) => v.id === value)?.parameter) {
      if (!x.threshold.trim()) return zhCN.command.required(r.threshold);
      const amount = amountOf(x.threshold, currency, digits);
      if (typeof amount === 'string') return zhCN.finance.titled(r.threshold, amount);
      entry.threshold = amount;
    }
    entries.push(entry);
  }
  if (entries.length === 0) return r.nothing;
  const at = localInstant(x.effective);
  if (at === null || (at && Date.parse(at) < Date.parse(now))) return r.past;
  return reasonProblem(x.reason) ?? { change_id: id, entries, reason: x.reason.trim(), ...(at ? { effective_at: at } : {}) };
}

function ProposeDialog({ items, now, scope, onClose, onDone }: { items: readonly Item[]; now: readonly Setting[]; scope: { kind: string; id: string }; onClose: () => void; onDone: (a: FinReceipt) => void }) {
  const digits = useCurrencyDigits();
  const policy = useQuery(policyQuery(scope.id));
  const currency = policy.data?.data.functional_currency ?? '';
  const [id] = useState(() => newId('FS'));
  const [x, setX] = useState<ProposalForm>({ values: {}, threshold: '', reason: '', effective: '' });
  const set = (patch: Partial<ProposalForm>) => setX((was) => ({ ...was, ...patch }));
  const offered = items.filter((i) => !i.scope_kinds?.length || i.scope_kinds.includes(scope.kind));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={r.proposeFor(scopeName(scope.kind, scope.id))} description={r.proposeNote} path="/v1/fin/settings-changes" subject={`${scope.kind}/${scope.id}`}
      body={() => (scope.id && policy.data === null ? s.noPolicy : proposalBody(id, x, offered, scope, currency, digits))} onDone={(a: Answer<unknown>) => onDone(a.data as FinReceipt)}>
      {offered.map((i) => {
        const key = i.key ?? '';
        const is = now.find((n) => n.key === key);
        const value = x.values[key] ?? '';
        // an amount is a legal entity's, in its own currency: the company has none to set
        const values = (i.values ?? []).filter((v) => !v.parameter || scope.id);
        return (
          <div key={key} className="flex flex-col gap-2">
            <SelectField label={i.title_zh ?? key} hint={r.about[key]} value={value} onChange={(v) => set({ values: { ...x.values, [key]: v } })} empty={r.keep(valueTitle(items, key, is?.value))} options={values.map((v) => ({ value: v.id ?? '', label: v.title_zh ?? '' }))} />
            {i.values?.find((v) => v.id === value)?.parameter && <TextField label={zhCN.withNote(r.threshold, currency)} value={x.threshold} onChange={(v) => set({ threshold: v })} required maxLength={24} />}
          </div>
        );
      })}
      <DateTimeField label={r.effective} hint={r.effectiveHint} value={x.effective} onChange={(v) => set({ effective: v })} />
      <ReasonField value={x.reason} onChange={(v) => set({ reason: v })} maxLength={2000} />
    </CommandDialog>
  );
}

const changePath = (c: Change, rest: string) => `/v1/fin/settings-changes/${enc(c.change_id ?? '')}/${rest}`;

/** What to say of a change somebody else decided or withdrew, or that came into force, since the dialog was opened. */
function useMoved(c: Change, takes: readonly string[]): string | undefined {
  const enums = useEnums();
  return takes.includes(c.status ?? '') ? undefined : r.nowStatus(enums.name('fin.settings.status', c.status));
}

function ApproveDialog({ change, items, onClose, onDone }: { change: Change; items: readonly Item[]; onClose: () => void; onDone: () => void }) {
  const actor = useActor();
  const qc = useQueryClient();
  const [text, setText] = useState('');
  const own = change.proposed_by === actor;
  const already = useMoved(change, ['PROPOSED']);
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={r.approveOf(change.change_id ?? '')} description={r.approveNote} path={changePath(change, 'approve')} submitLabel={r.approve} onRefused={() => refreshFinance(qc)}
      body={() => already ?? (!own ? {} : text.trim() ? { risk_acknowledgement: text.trim() } : zhCN.command.required(r.acknowledgement))} onDone={onDone}>
      <Already text={already} />
      <Entries items={items} entries={change.entries} />
      <p>{zhCN.finance.titled(zhCN.withNote(r.changeCols.why, change.proposed_by ?? ''), change.reason ?? '')}</p>
      {own && <p className="text-amber-900">{r.ownNote}</p>}
      {own && <ReasonField label={r.acknowledgement} hint={r.acknowledgementHint} value={text} onChange={setText} maxLength={2000} />}
      <ImpactOf id={change.change_id ?? ''} items={items} />
    </CommandDialog>
  );
}

function EndChangeDialog({ change, items, what, onClose, onDone }: { change: Change; items: readonly Item[]; what: 'refuse' | 'cancel'; onClose: () => void; onDone: () => void }) {
  const qc = useQueryClient();
  const [reason, setReason] = useState('');
  const already = useMoved(change, what === 'refuse' ? ['PROPOSED'] : ['PROPOSED', 'APPROVED']);
  const id = change.change_id ?? '';
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={what === 'refuse' ? r.refuseOf(id) : r.cancelOf(id)} description={what === 'refuse' ? r.refuseNote : r.cancelNote} path={changePath(change, what)}
      submitLabel={what === 'refuse' ? r.refuse : r.cancel} body={() => already ?? reasonProblem(reason) ?? { reason: reason.trim() }} onDone={onDone} onRefused={() => refreshFinance(qc)}>
      <Already text={already} />
      <Entries items={items} entries={change.entries} />
      <ReasonField value={reason} onChange={setReason} maxLength={2000} />
    </CommandDialog>
  );
}

/** What a change would do if it were in force now, as FIN tells it; the profits only to who may read them. */
function ImpactOf({ id, items }: { id: string; items: readonly Item[] }) {
  const enums = useEnums();
  const q = useQuery({ queryKey: ['fin-settings', 'impact', id], queryFn: async ({ signal }) => (await getJSON<Impact>(`/v1/fin/settings-changes/${enc(id)}/impact`, signal)).data });
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const x = q.data;
  const t = s.impact;
  const say = (value?: string) => enums.name('fin.settings.impact', value);
  const jobs = x.jobs ?? [];
  const lines: ReactNode[] = [
    ...(x.stale_previews ?? []).map((p) => t.stale(p.pool_id ?? '', p.preview_no ?? 0)),
    ...(x.closes ?? []).map((c) => t.close(c.pool_id ?? '', say(c.now), say(c.after))),
    ...(x.defaults ?? []).map((d) => t.defaults(d.pool_id ?? '', d.line_no ?? 0, say(d.change))),
    ...(x.carried ?? []).map((c) => t.carried(c.pool_id ?? '', c.line_no ?? 0, say(c.now), say(c.after))),
    ...(x.one_step ?? []).map((o) => t.oneStep(o.pool_id ?? '', say(o.change))),
    ...Array.from(new Set((x.checks ?? []).map((c) => t.check(c.pool_id ?? '', c.preview_no ?? 0, itemTitle(items, `fin.${c.rule}`))))),
    ...(jobs.length === 0 && x.jobs_changed ? [t.jobs(x.jobs_changed)] : []),
    ...((x.not_assessed ?? []).length ? [t.notAssessed((x.not_assessed ?? []).join(zhCN.sep))] : []),
  ];
  return (
    <div className="flex flex-col gap-2">
      <p>{t.asOf}</p>
      {(x.entities ?? []).map((e) => (
        <div key={e.legal_entity_id}>
          <strong>{r.entityScope(e.legal_entity_id ?? '')}</strong>
          <ul className="list-disc pl-5">
            {(e.changes ?? []).map((c) => (
              <li key={c.key}>{itemTitle(items, c.key)}{zhCN.colon}<Value items={items} itemKey={c.key} value={c.from} threshold={c.from_threshold} /> → <Value items={items} itemKey={c.key} value={c.to} threshold={c.to_threshold} /></li>
            ))}
          </ul>
        </div>
      ))}
      {lines.length === 0 && jobs.length === 0 ? <p>{t.none}</p> : <ul className="list-disc pl-5">{lines.map((l, i) => <li key={i}>{l}</li>)}</ul>}
      {jobs.length > 0 && (
        <DataTable<components['schemas']['fin.FinImpactJob']> caption={t.jobsTitle} rows={jobs} rowKey={(j) => j.job_id ?? ''}
          columns={[
            { id: 'job', header: t.job, accessorFn: (j) => j.job_id ?? '', cell: (c) => <JobLink id={c.row.original.job_id} /> },
            moneyColumn('now', t.profitNow, (j) => j.profit_now),
            moneyColumn('after', t.profitAfter, (j) => j.profit_after),
          ]} />
      )}
    </div>
  );
}

// --- the week's attributions, signed for ---

const DAY = 86_400_000;

/** The Monday a week (YYYY-Www, ISO 8601) starts on, at 00:00 UTC as FIN counts it; null when it is no week. */
export function weekStart(week: string): number | null {
  const m = /^(\d{4})-W(\d{2})$/.exec(week);
  if (!m) return null;
  const jan4 = Date.UTC(Number(m[1]), 0, 4);
  const at = jan4 - ((new Date(jan4).getUTCDay() + 6) % 7) * DAY + (Number(m[2]) - 1) * 7 * DAY;
  return weekOf(at) === week ? at : null;
}

/** The ISO week of an instant. */
export function weekOf(at: number): string {
  const d = new Date(at);
  const thursday = Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()) + (3 - ((d.getUTCDay() + 6) % 7)) * DAY;
  const year = new Date(thursday).getUTCFullYear();
  return `${year}-W${String(Math.floor((thursday - Date.UTC(year, 0, 1)) / (7 * DAY)) + 1).padStart(2, '0')}`;
}

export const weekBy = (week: string, n: number): string => weekOf((weekStart(week) ?? 0) + n * 7 * DAY);

const WEEKS_BACK = 12;

type FactPage = components['schemas']['fin.AfterTheFactPage'];
type Fact = components['schemas']['fin.AfterTheFactLine'];
type FactPending = components['schemas']['fin.AfterTheFactPending'];

export function AfterTheFact({ entity }: { entity: string }) {
  const search = useSearch({ strict: false }) as { week?: string };
  const navigate = useNavigate();
  const allowed = useCan();
  const last = weekBy(weekOf(Date.parse(serverNow())), -1); // the last week that has ended
  const asked = search.week ?? '';
  const week = weekStart(asked) !== null ? asked : last;
  const go = (w: string) => void navigate({ to: '/fin-settings', search: { ...search, entity, tab: 'after', week: w } as Record<string, unknown>, replace: true });
  const [typed, setTyped] = useState(week);
  const [shown, setShown] = useState(week);
  if (shown !== week) { setShown(week); setTyped(week); } // the week of a link followed while the page is open
  return (
    <>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{s.after.note}</p>
      <div className="mb-4 flex flex-wrap items-end gap-2">
        <FilterForm onApply={() => { if (weekStart(typed.trim()) !== null) go(typed.trim()); }}>
          <FilterText label={zhCN.withNote(s.after.week, s.after.weekHint)} width="w-44" value={typed} onChange={setTyped} />
        </FilterForm>
        <Button variant="outline" className="h-9 text-[14px]" onClick={() => go(weekBy(week, -1))}>{s.after.previous}</Button>
        <Button variant="outline" className="h-9 text-[14px]" disabled={week >= weekBy(last, 1)} onClick={() => go(weekBy(week, 1))}>{s.after.next}</Button>
        {weekStart(typed.trim()) === null && <span role="alert" className="text-[13px] text-amber-900">{s.after.weekWrong}</span>}
      </div>
      {allowed('fin:ReviewAfterTheFact') && <Waiting entity={entity} last={last} open={go} />}
      <Week key={week} entity={entity} week={week} ended={week <= last} />
    </>
  );
}

/** The weeks still to be signed for, or with lines since they were. */
function Waiting({ entity, last, open }: { entity: string; last: string; open: (week: string) => void }) {
  const q = useQuery({ queryKey: ['fin-after', 'pending', entity, last], queryFn: async ({ signal }) => (await getJSON<FactPending>(`/v1/fin/legal-entities/${enc(entity)}/after-the-fact-pending?${new URLSearchParams({ from_week: weekBy(last, 1 - WEEKS_BACK), to_week: last })}`, signal)).data });
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const weeks = new Map<string, number>((q.data.weeks_without_review ?? []).map((w) => [w.week ?? '', w.listed_lines ?? 0]));
  for (const l of q.data.lines ?? []) if (l.week && !(q.data.weeks_without_review ?? []).some((w) => w.week === l.week)) weeks.set(l.week, (weeks.get(l.week) ?? 0) + 1);
  const listed = [...weeks].filter(([, n]) => n > 0); // a week with nothing on its list is signed for too, but hides none that has
  return (
    <Section title={zhCN.withNote(s.after.pending, s.after.pendingWeeks(WEEKS_BACK))}>
      {weeks.size === 0 && <p>{s.after.pendingNone}</p>}
      {listed.length > 0 && (
        <ul className="flex flex-wrap gap-2">
          {listed.sort(([a], [b]) => b.localeCompare(a)).map(([w, n]) => <li key={w}><Button variant="outline" className="text-[13px]" onClick={() => open(w)}>{zhCN.withNote(w, s.after.weekLines(n))}</Button></li>)}
        </ul>
      )}
      {weeks.size > listed.length && <p>{s.after.pendingEmpty(weeks.size - listed.length)}</p>}
    </Section>
  );
}

function Week({ entity, week, ended }: { entity: string; week: string; ended: boolean }) {
  const enums = useEnums();
  const allowed = useCan();
  const me = useActor();
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [notice, setNotice] = useState('');
  const q = useInfiniteQuery({
    queryKey: ['fin-after', 'week', entity, week], initialPageParam: '', getNextPageParam: (p: FactPage) => p.next_after || undefined,
    queryFn: async ({ pageParam, signal }) => (await getJSON<FactPage>(`/v1/fin/legal-entities/${enc(entity)}/after-the-fact/${enc(week)}?${new URLSearchParams({ limit: '200', ...(pageParam ? { after: pageParam } : {}) })}`, signal)).data,
  });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const lines = q.data.pages.flatMap((p) => p.lines ?? []);
  const mark = q.data.pages[0]?.review;
  const conclusion = (c?: string) => enums.name('fin.after_the_fact.conclusion', c);
  const toSign = ended && allowed('fin:ReviewAfterTheFact') && !(mark?.reviewed && mark.matches);
  const own = toSign && me !== '' && lines.some((l) => l.submitted_by === me || l.previewed_by === me); // FIN refuses who had a part in a line
  const columns: Column<Fact>[] = [
    { id: 'pool', header: s.after.cols.pool, accessorFn: (l) => l.pool_id ?? '', cell: (c) => <span><PoolLink id={c.row.original.pool_id} /> · {c.row.original.line_no}</span> },
    { id: 'shipment', header: s.after.cols.shipment, accessorFn: (l) => l.shipment_id ?? '', cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
    { id: 'reasons', header: s.after.cols.reasons, accessorFn: (l) => (l.reasons ?? []).map((x) => enums.name('fin.after_the_fact.reason', x)).join(zhCN.sep) },
    moneyColumn('loss', s.after.cols.loss, (l) => l.loss),
    moneyColumn('exception', s.after.cols.exception, (l) => l.exception),
    { id: 'party', header: s.after.cols.party, accessorFn: (l) => l.party || s.after.noParty },
    { id: 'voucher', header: s.after.cols.voucher, accessorFn: (l) => l.voucher || s.after.noVoucher },
    { id: 'people', header: s.after.cols.people, accessorFn: (l) => `${l.submitted_by ?? ''} / ${l.previewed_by ?? ''}` },
    { id: 'at', header: s.after.cols.at, accessorFn: (l) => l.entered_at ?? '', cell: (c) => <DateTime at={c.row.original.entered_at} /> },
    { id: 'covered', header: s.after.cols.covered, accessorFn: (l) => (l.covered ? s.after.coveredBy(l.covered_by ?? '', conclusion(l.covered_conclusion)) : s.after.notCovered), cell: (c) => (c.row.original.covered ? s.after.coveredBy(c.row.original.covered_by ?? '', conclusion(c.row.original.covered_conclusion)) : <Tag tone="warning">{s.after.notCovered}</Tag>) },
  ];
  return (
    <Section title={s.after.list(week)} actions={toSign && !own && !q.hasNextPage && <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(''); setOpen(true); }}>{s.after.review}</Button>}>
      <Notice>{notice}</Notice>
      {mark?.reviewed && <p>{s.after.reviewed(mark.reviewed_by ?? '', conclusion(mark.conclusion), mark.list_size ?? 0)} · <DateTime at={mark.reviewed_at} />{mark.note && zhCN.colon}{mark.note}</p>}
      {mark?.reviewed && !mark.matches && <p role="status" className="text-amber-900">{s.after.changed}</p>}
      {!ended && <p role="status">{s.after.notEnded}</p>}
      {own ? <p role="status">{s.after.ownLines}</p> : toSign && q.hasNextPage && <p role="status">{s.after.more}</p>}
      {lines.length === 0 ? <p>{s.after.none}</p> : (
        <DataTable caption={s.after.list(week)} columns={columns} rows={lines} rowKey={(l) => `${l.pool_id}/${l.apportionment_no}/${l.line_no}/${l.shipment_id}`} widthsKey="fin-after"
          more={q.hasNextPage ? { loading: q.isFetchingNextPage, load: () => void q.fetchNextPage() } : undefined} />
      )}
      {open && <ConcludeDialog title={s.after.reviewOf(week)} description={s.after.reviewNote} path={`/v1/fin/legal-entities/${enc(entity)}/after-the-fact/${enc(week)}/reviewed`} submit={s.after.review} onClose={() => setOpen(false)}
        onDone={() => { setNotice(s.after.done); setOpen(false); refreshFinance(qc); }}><p>{zhCN.withNote(s.after.list(week), s.after.weekLines(lines.length))}</p></ConcludeDialog>}
    </Section>
  );
}

/** A review's conclusion: accepted or not, and what is not accepted is explained. */
export function conclusionBody(conclusion: string, note: string): Record<string, unknown> | string {
  if (!conclusion) return zhCN.command.required(s.after.conclusion);
  if (conclusion === 'NOT_ACCEPTED' && !note.trim()) return s.after.noteNeeded;
  return { conclusion, ...(note.trim() ? { note: note.trim() } : {}) };
}

function ConcludeDialog({ title, description, path, submit, onClose, onDone, children }: { title: string; description: string; path: string; submit: string; onClose: () => void; onDone: () => void; children?: ReactNode }) {
  const enums = useEnums();
  const qc = useQueryClient();
  const [conclusion, setConclusion] = useState('');
  const [note, setNote] = useState('');
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={title} description={description} path={path} submitLabel={submit} body={() => conclusionBody(conclusion, note)} onDone={onDone} onRefused={() => refreshFinance(qc)}>
      {children}
      <SelectField label={s.after.conclusion} value={conclusion} onChange={setConclusion} empty="" options={enums.options('fin.after_the_fact.conclusion')} />
      <ReasonField label={s.after.note_} hint={s.after.noteNeeded} value={note} onChange={setNote} maxLength={2000} optional={conclusion !== 'NOT_ACCEPTED'} />
    </CommandDialog>
  );
}

// --- what is looser than the standard, and what one person approved for themselves ---

type Report = components['schemas']['fin.FinExceptionReport'];
type ExceptionLine = components['schemas']['fin.FinExceptionLine'];
type Reviews = components['schemas']['fin.FinSelfApprovalReviews'];
type Reviewed = components['schemas']['fin.FinSelfApprovalReview'];

export function Exceptions() {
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
      {allowed('fin:ReviewSettingsExceptions') && <SelfApprovals period={period} />}
      {allowed('fin:ApproveSettings') && <Looser period={period} />}
    </>
  );
}

/** An exception's cells in the export: words, not codes; an amount is told by its change, in its legal entity's currency. */
export function exceptionCells(items: readonly Item[], e: ExceptionLine): unknown[] {
  return [scopeName(e.scope_kind, e.scope_id), itemTitle(items, e.key), valueTitle(items, e.key, e.value), valueTitle(items, e.key, e.than_value), e.proposed_by, e.approved_by, e.change_id];
}

function SelfApprovals({ period }: { period: string }) {
  const enums = useEnums();
  const actor = useActor();
  const qc = useQueryClient();
  const [open, setOpen] = useState('');
  const [notice, setNotice] = useState('');
  const catalogue = useQuery(catalogueQuery);
  const q = useQuery({ queryKey: ['fin-settings', 'self', period], queryFn: async ({ signal }) => (await getJSON<Reviews>(`/v1/fin/settings-self-approvals?${period}`, signal)).data });
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const items = catalogue.data ?? [];
  const rows: Reviewed[] = [...(q.data.pending ?? []), ...(q.data.reviewed ?? [])];
  const columns: Column<Reviewed>[] = [
    { id: 'id', header: r.changeCols.id, accessorFn: (x) => x.change_id ?? '' },
    { id: 'what', header: r.changeCols.what, enableSorting: false, accessorFn: () => '', cell: (c) => <Entries items={items} entries={c.row.original.entries} /> },
    { id: 'by', header: s.exceptions.approvedBy, accessorFn: (x) => x.approved_at ?? '', cell: (c) => whoWhen(c.row.original.approved_by, c.row.original.approved_at) },
    { id: 'risk', header: s.exceptions.acknowledgement, accessorFn: (x) => x.acknowledgement ?? '' },
    { id: 'result', header: s.exceptions.result, accessorFn: (x) => (x.reviewed_by ? s.exceptions.reviewed(x.reviewed_by, enums.name('fin.after_the_fact.conclusion', x.conclusion)) : s.exceptions.waiting), cell: (c) => {
      const x = c.row.original;
      if (x.reviewed_by) return <span className="flex flex-col"><span>{s.exceptions.reviewed(x.reviewed_by, enums.name('fin.after_the_fact.conclusion', x.conclusion))}</span>{x.note && <span className="text-[13px] text-idpxyz-textMuted">{x.note}</span>}</span>;
      // the one who approved it does not review it: another person's to do
      return <span className="flex flex-wrap items-center gap-1"><Tag tone="warning">{s.exceptions.waiting}</Tag>{x.approved_by !== actor && <Button variant="outline" className="text-[13px]" aria-label={s.exceptions.reviewOf(x.change_id ?? '')} onClick={() => { setNotice(''); setOpen(x.change_id ?? ''); }}>{s.exceptions.review}</Button>}</span>;
    } },
  ];
  return (
    <Section title={s.exceptions.self}>
      <Notice>{notice}</Notice>
      {rows.length === 0 ? <p>{s.exceptions.selfNone}</p> : <DataTable caption={s.exceptions.self} columns={columns} rows={rows} rowKey={(x) => x.change_id ?? ''}
        csv={{ name: `${s.exceptions.self}.csv`, header: [r.changeCols.id, r.changeCols.what, s.exceptions.approvedBy, s.exceptions.approvedAt, s.exceptions.acknowledgement, s.exceptions.reviewer, s.after.conclusion, s.after.note_],
          cells: (x) => [x.change_id, (x.entries ?? []).map((e) => `${scopeName(e.scope_kind, e.scope_id)}${zhCN.colon}${itemTitle(items, e.key)} → ${valueTitle(items, e.key, e.value)}`).join(zhCN.sep), x.approved_by, x.approved_at, x.acknowledgement, x.reviewed_by, enums.name('fin.after_the_fact.conclusion', x.conclusion), x.note] }} />}
      {open && <ConcludeDialog title={s.exceptions.reviewOf(open)} description={s.exceptions.reviewNote} path={`/v1/fin/settings-changes/${enc(open)}/review-self-approval`} submit={s.exceptions.review} onClose={() => setOpen('')} onDone={() => { setNotice(s.exceptions.done); setOpen(''); refreshFinance(qc); }}>
        <Entries items={items} entries={rows.find((x) => x.change_id === open)?.entries} />
      </ConcludeDialog>}
    </Section>
  );
}

function Looser({ period }: { period: string }) {
  const catalogue = useQuery(catalogueQuery);
  const q = useQuery({ queryKey: ['fin-settings', 'exceptions', period], queryFn: async ({ signal }) => (await getJSON<Report>(`/v1/fin/settings-exceptions?${period}`, signal)).data });
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const x = q.data;
  const items = catalogue.data ?? [];
  const t = s.exceptions;
  const columns: Column<ExceptionLine>[] = [
    { id: 'scope', header: t.cols.scope, accessorFn: (e) => scopeName(e.scope_kind, e.scope_id) },
    { id: 'item', header: t.cols.item, accessorFn: (e) => itemTitle(items, e.key) },
    { id: 'value', header: t.cols.value, accessorFn: (e) => valueTitle(items, e.key, e.value), cell: (c) => <Value items={items} itemKey={c.row.original.key} value={c.row.original.value} entity={c.row.original.scope_id} minor={c.row.original.threshold_minor} /> },
    { id: 'than', header: t.cols.than, accessorFn: (e) => valueTitle(items, e.key, e.than_value) },
    { id: 'proposed', header: t.cols.proposed, accessorFn: (e) => e.proposed_by ?? '' },
    { id: 'approved', header: t.cols.approved, accessorFn: (e) => e.approved_by ?? '' },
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
          columns={[{ id: 'who', header: t.who, accessorFn: (a) => a.actor_id ?? '' }, { id: 'proposed', header: t.proposedN, accessorFn: (a) => a.proposed ?? 0, sortFn: 'basic' }, { id: 'approved', header: t.approvedN, accessorFn: (a) => a.approved ?? 0, sortFn: 'basic' }]} />}
      </Section>
      <Section title={t.work}>
        {(x.work ?? []).length === 0 ? <p>{t.nothing}</p> : <DataTable caption={t.work} rows={x.work ?? []} rowKey={(a) => a.actor_id ?? ''}
          columns={[{ id: 'who', header: t.who, accessorFn: (a) => a.actor_id ?? '' }, { id: 'submitted', header: t.submittedN, accessorFn: (a) => a.submitted ?? 0, sortFn: 'basic' }, { id: 'confirmed', header: t.confirmedN, accessorFn: (a) => a.confirmed ?? 0, sortFn: 'basic' }]} />}
      </Section>
      {(x.declarations ?? []).length > 0 && (
        <Section title={t.declarations}><ul>{(x.declarations ?? []).map((d) => <li key={d.onboarding_id}>{t.declaration(d.administrator_id ?? '', d.confirmed_by ?? '', d.onboarding_id ?? '')} · <DateTime at={d.declared_at} /></li>)}</ul></Section>
      )}
    </>
  );
}
