import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { chosen, nobodyTyped, who, type Typed } from '../../api/people';
import { PersonInput } from '../../components/PersonInput';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog, dropKept } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { Already, DetailPage, Facts, Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { ListLayout, MinorMoney, newId } from '../../components/Lists';
import { catalogueQuery, changesQuery, itemTitle, onboardingsQuery, scopeName, valueTitle, type Change, type Item, type SettingsSet } from './rules';
import { finRules } from '../finance/rule-settings';
import { seaRules } from './sea';

// The customer onboarding (验收标准_阶段11_界面.md 二十六 9 to 11): the consultant proposes a profile, with what differs from it;
// the customer's owner reads the whole plan and confirms the very plan they read (its SHA-256); FIN's and SEA's settings then
// take effect together. One that reached only one of the two is completed by the same person sending the same again.

const o = zhCN.onboardings;
type Onboarding = components['schemas']['org.Onboarding'];
type Module = components['schemas']['org.OnboardingModule'];
type Entry = components['schemas']['org.OnboardingEntry'];
export type Profile = components['schemas']['bootstrap.Profile'];

const enc = encodeURIComponent;
const link = 'text-idpxyz-accent underline';
const sets: Readonly<Record<string, SettingsSet>> = { FIN: finRules, SEA: seaRules };
const moduleName = (id?: string) => o.modules[id ?? ''] ?? id ?? '';
/** A module's state, in Chinese; ORG leaves it as it was when the onboarding is withdrawn, so that is said here: not
 * "waiting for the confirmation" but never in force. */
export const moduleStateOf = (x: Onboarding, m: Module, name: (field: string, code?: string) => string) => (x.state === 'WITHDRAWN' && m.state !== 'APPROVED' ? o.neverInForce : name('org.onboarding.module', m.state));

const profilesQuery = { queryKey: ['onboarding-profiles'], queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Profile[] }>('/v1/onboarding-profiles', signal)).data.items ?? [] };

function refresh(qc: QueryClient) {
  for (const key of ['onboardings', finRules.id, seaRules.id, 'to-dos']) void qc.invalidateQueries({ queryKey: [key] });
}

/** What a person may do with an onboarding: each step's permissions, all by name, as the platform checks them. */
export function useMay(): { propose: boolean; confirm: boolean; end: boolean; reads: (module: string) => boolean } {
  const allowed = useCan();
  const all = (...names: string[]) => names.every(allowed);
  const reads = (module: string) => ['Read', 'ConfigureSettings', 'ApproveSettings'].some((a) => allowed(`${module.toLowerCase()}:${a}`));
  const changes = ['fin', 'sea'].every((m) => allowed(`${m}:ConfigureSettings`) || allowed(`${m}:ApproveSettings`));
  return {
    propose: all('org:ProposeOnboarding', 'fin:ConfigureSettings', 'sea:ConfigureSettings'),
    confirm: all('org:ConfirmOnboarding', 'fin:ApproveSettings', 'sea:ApproveSettings'),
    end: changes, // a withdrawal cancels each module's change in the person's own name
    reads,
  };
}

interface Names { items: (module?: string) => readonly Item[]; ready: boolean; wait: ReactNode }

/** The catalogues' items by module: who reads neither module's settings sees the codes. Until the names a person may read
 * are there nothing is proposed or confirmed, and wait says that they load or why they failed (V2.195's review, L6). */
function useNames(): Names {
  const { reads } = useMay();
  const fin = useQuery({ ...catalogueQuery(finRules), enabled: reads('FIN') });
  const sea = useQuery({ ...catalogueQuery(seaRules), enabled: reads('SEA') });
  const failed = [fin, sea].find((q) => q.data === undefined && q.isError);
  const loading = fin.isLoading || sea.isLoading;
  return {
    items: (module) => (module === 'FIN' ? fin.data : sea.data) ?? [], ready: !failed && !loading,
    wait: failed ? <ProblemView error={failed.error} onRetry={() => void failed.refetch()} /> : loading ? <LoadingState title={zhCN.states.loading} /> : null,
  };
}

// --- the profiles ---

export interface ProfileRow { module: string; key: string; values: Record<string, string>; differs: Record<string, boolean> }

/** The profiles side by side: each item's value in each, and which differ from the standard's. */
export function compareProfiles(profiles: readonly Profile[]): ProfileRow[] {
  const standard = profiles.find((p) => p.id === 'STANDARD') ?? profiles[0];
  const valueIn = (p: Profile, module?: string, key?: string) => (p.items ?? []).find((i) => i.module === module && i.key === key)?.value ?? '';
  return (standard?.items ?? []).map((i) => {
    const values = Object.fromEntries(profiles.map((p) => [p.id ?? '', valueIn(p, i.module, i.key)]));
    return { module: i.module ?? '', key: i.key ?? '', values, differs: Object.fromEntries(Object.entries(values).map(([id, v]) => [id, v !== i.value])) };
  });
}

const profileName = (profiles: readonly Profile[], id?: string) => profiles.find((p) => p.id === id)?.title_zh ?? id ?? '';

function Profiles({ profiles, names }: { profiles: readonly Profile[]; names: Names }) {
  const items = names.items;
  const columns: Column<ProfileRow>[] = [
    { id: 'item', header: o.profiles.item, accessorFn: (r) => itemTitle(items(r.module), r.key), cell: (c) => <span className="flex flex-col"><span>{itemTitle(items(c.row.original.module), c.row.original.key)}</span><span className="text-[13px] text-idpxyz-textMuted">{moduleName(c.row.original.module)}</span></span> },
    ...profiles.map((p): Column<ProfileRow> => {
      const id = p.id ?? '';
      const text = (r: ProfileRow) => valueTitle(items(r.module), r.key, r.values[id]);
      return { id, header: p.title_zh ?? id, accessorFn: text, cell: (c) => <span className="flex flex-wrap gap-1">{text(c.row.original)}{c.row.original.differs[id] && <Tag tone="info">{o.profiles.differs}</Tag>}</span> };
    }),
  ];
  return (
    <Section title={o.profiles.title}>
      <ul className="flex flex-col gap-1">{profiles.map((p) => <li key={p.id}><span className="font-medium">{p.title_zh}</span>{zhCN.colon}{p.for_zh}</li>)}</ul>
      {names.ready ? <DataTable caption={o.profiles.title} columns={columns} rows={compareProfiles(profiles)} rowKey={(r) => `${r.module}/${r.key}`} widthsKey="onboarding-profiles" /> : names.wait}
      <p className="text-[13px] text-idpxyz-textMuted">{o.profiles.note}</p>
    </Section>
  );
}

// --- the list ---

export function OnboardingsPage() {
  const allowed = useCan();
  if (!allowed('org:ReadOnboarding')) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <OnboardingList />;
}

function OnboardingList() {
  const enums = useEnums();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const may = useMay();
  const list = useQuery(onboardingsQuery);
  const profiles = useQuery(profilesQuery);
  const names = useNames();
  const [proposing, setProposing] = useState(false);
  const rows = list.data ?? [];
  const waiting = rows.find((x) => x.state === 'PROPOSED');
  const state = (x: Onboarding) => enums.name('org.onboarding.state', x.state);
  const columns: Column<Onboarding>[] = [
    { id: 'id', header: o.cols.id, accessorFn: (x) => x.onboarding_id ?? '', cell: (c) => <Link to="/onboardings/$id" params={{ id: c.row.original.onboarding_id ?? '' }} className={link}>{c.row.original.onboarding_id}</Link> },
    { id: 'profile', header: o.cols.profile, accessorFn: (x) => profileName(profiles.data ?? [], x.profile) },
    { id: 'state', header: o.cols.state, accessorFn: state, cell: (c) => <Tag tone={toneOf(c.row.original.state)}>{state(c.row.original)}</Tag> },
    { id: 'modules', header: o.cols.modules, enableSorting: false, accessorFn: () => '', cell: (c) => <span className="flex flex-col">{(c.row.original.modules ?? []).map((m) => <span key={m.module}>{o.moduleState(moduleName(m.module), moduleStateOf(c.row.original, m, enums.name))}</span>)}</span> },
    { id: 'proposed', header: o.cols.proposed, accessorFn: (x) => x.proposed_at ?? '', cell: (c) => <Who by={c.row.original.proposed_by} at={c.row.original.proposed_at} /> },
    { id: 'confirmed', header: o.cols.confirmed, accessorFn: (x) => (isSet(x.confirmed_at) ? x.confirmed_at : ''), cell: (c) => <Who by={c.row.original.confirmed_by} at={c.row.original.confirmed_at} /> },
  ];
  // one kept to send again that has reached the list is withdrawn, or was confirmed: this is for another
  const propose = () => { dropKept('/v1/onboardings', (body) => rows.some((x) => x.onboarding_id === body.onboarding_id)); setProposing(true); };
  return (
    <>
      <ListLayout title={o.title} state={list} filters={null}
        actions={may.propose && list.data && !waiting && profiles.data && names.ready && <Button variant="outline" className="h-9 text-[14px]" onClick={propose}>{o.propose.button}</Button>}>
        <p className="mb-2 text-[13px] text-idpxyz-textMuted">{o.note}</p>
        {may.propose && waiting && <p role="status" className="mb-4">{o.waiting(waiting.onboarding_id ?? '')}<Link to="/onboardings/$id" params={{ id: waiting.onboarding_id ?? '' }} className={link}>{o.open(waiting.onboarding_id ?? '')}</Link></p>}
        {rows.length === 0 ? <p className="mb-6">{o.none}</p> : <div className="mb-6"><DataTable caption={o.title} columns={columns} rows={[...rows].sort((a, b) => (b.proposed_at ?? '').localeCompare(a.proposed_at ?? ''))} rowKey={(x) => x.onboarding_id ?? ''} widthsKey="onboardings" /></div>}
        {profiles.data ? <Profiles profiles={profiles.data} names={names} /> : profiles.isError ? <ProblemView error={profiles.error} onRetry={() => void profiles.refetch()} /> : <LoadingState title={zhCN.states.loading} />}
      </ListLayout>
      {proposing && profiles.data && <ProposeDialog profiles={profiles.data} items={names.items} onClose={() => setProposing(false)} onRefused={() => refresh(qc)}
        onDone={(id) => { refresh(qc); setProposing(false); void navigate({ to: '/onboardings/$id', params: { id } }); }} />}
    </>
  );
}

const toneOf = (state?: string) => (state === 'PROPOSED' || state === 'CONFIRMED' ? 'warning' : state === 'COMPLETE' ? 'info' : 'neutral');

function Who({ by, at }: { by?: string; at?: string | null }) {
  return isSet(at) ? <span>{who(by)} · <DateTime at={at} /></span> : null;
}

// --- the proposal ---

export interface ProposalForm { profile: string; values: Readonly<Record<string, string>>; staff: string; single: boolean; risk: string }

/** The proposal's body: the profile, only what differs from it, and what the customer says of itself. */
export function proposalBody(id: string, x: ProposalForm, profiles: readonly Profile[]): Record<string, unknown> | string {
  const profile = profiles.find((p) => p.id === x.profile);
  if (!profile) return zhCN.command.required(o.propose.profile);
  const staff = Number(x.staff.trim());
  if (!/^\d+$/.test(x.staff.trim()) || staff < 1 || staff > 10_000) return o.propose.staffWrong;
  const no = missing([[o.propose.risk, x.risk]]);
  if (no) return no;
  const overrides: Record<string, unknown[]> = {};
  for (const i of profile.items ?? []) {
    const value = x.values[i.key ?? ''];
    if (value && value !== i.value) (overrides[i.module ?? ''] ??= []).push({ scope_kind: 'TENANT', key: i.key, value });
  }
  return { onboarding_id: id, profile: profile.id, ...(Object.keys(overrides).length ? { overrides } : {}), finance_staff: staff, single_administrator: x.single, risk_statement: x.risk.trim() };
}

/** STRICT asks for three people in finance (the submitter, the previewer and the confirmer of an apportionment). */
export const strictWithFew = (profile?: string, staff?: number | string) => profile === 'STRICT' && String(staff ?? '').trim() !== '' && Number(staff) >= 1 && Number(staff) < 3;

function ProposeDialog({ profiles, items, onClose, onDone, onRefused }: { profiles: readonly Profile[]; items: Names['items']; onClose: () => void; onDone: (id: string) => void; onRefused: () => void }) {
  const [id] = useState(() => newId('OB'));
  const [x, setX] = useState<ProposalForm>({ profile: 'STANDARD', values: {}, staff: '', single: false, risk: '' });
  const set = (patch: Partial<ProposalForm>) => setX((was) => ({ ...was, ...patch }));
  const p = o.propose;
  const profile = profiles.find((q) => q.id === x.profile);
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={p.title} description={p.note} path="/v1/onboardings" body={() => proposalBody(id, x, profiles)}
      onDone={(_, sent) => onDone(String(sent.onboarding_id))} onRefused={onRefused}>
      <SelectField label={p.profile} value={x.profile} onChange={(v) => set({ profile: v, values: {} })} hint={profile?.for_zh} options={profiles.map((q) => ({ value: q.id ?? '', label: q.title_zh ?? '' }))} />
      <TextField label={p.staff} hint={p.staffHint} value={x.staff} onChange={(v) => set({ staff: v })} required maxLength={5} />
      {strictWithFew(x.profile, x.staff) && <p role="status" className="text-amber-900">{p.strictStaff}</p>}
      <Check label={p.single} hint={p.singleHint} checked={x.single} onChange={(v) => set({ single: v })} />
      <ReasonField label={p.risk} hint={p.riskHint} value={x.risk} onChange={(v) => set({ risk: v })} maxLength={2000} />
      <p className="text-[13px] text-idpxyz-textMuted">{p.changedNote}</p>
      {(profile?.items ?? []).map((i) => {
        const module = items(i.module);
        // an amount is a legal entity's, in its own currency: such a value is set after the onboarding
        const values = (module.find((m) => m.key === i.key)?.values ?? []).filter((v) => !v.parameter && v.id !== i.value);
        return <SelectField key={`${x.profile}/${i.key}`} label={itemTitle(module, i.key)} value={x.values[i.key ?? ''] ?? ''} onChange={(v) => set({ values: { ...x.values, [i.key ?? '']: v } })}
          empty={p.follow(valueTitle(module, i.key, i.value))} options={values.map((v) => ({ value: v.id ?? '', label: v.title_zh ?? v.id ?? '' }))} />;
      })}
    </CommandDialog>
  );
}

function Check({ label, hint, checked, onChange }: { label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <div className="flex flex-col gap-1">
      <label className="flex items-start gap-2 text-[14px]"><input type="checkbox" className="mt-1" checked={checked} onChange={(e) => onChange(e.target.checked)} />{label}</label>
      {hint && <span className="text-[13px] text-idpxyz-textMuted">{hint}</span>}
    </div>
  );
}

// --- one onboarding ---

export interface Steps { confirm: boolean; complete: boolean; withdraw: boolean; finish: boolean; next: string }

/** What can be done with an onboarding now, by whom, and the sentence that says so. held: the modules whose change still
 * waits in its ledger, as far as the person reads it. */
export function stepsOf(x: Onboarding, actor: string | undefined, may: { propose: boolean; confirm: boolean; end: boolean }, held: readonly string[] = []): Steps {
  const none = { confirm: false, complete: false, withdraw: false, finish: false };
  const modules = x.modules ?? [];
  const names = (of: readonly string[]) => of.map((m) => moduleName(m)).join(zhCN.sep);
  if (x.state === 'PROPOSED') {
    const own = x.proposed_by === actor;
    const missing = modules.filter((m) => m.state === 'NOT_STARTED').map((m) => m.module ?? '');
    return {
      ...none, confirm: may.confirm && !own && missing.length === 0, withdraw: may.end && (own ? may.propose : may.confirm),
      next: missing.length ? o.next.half(names(missing), who(x.proposed_by)) : own ? `${o.next.ownWaits}${o.next.confirm}` : o.next.confirm,
    };
  }
  if (x.state === 'CONFIRMED') {
    const left = modules.filter((m) => m.state !== 'APPROVED').map((m) => m.module ?? '');
    return { ...none, complete: may.confirm && x.confirmed_by === actor, next: o.next.unfinished(names(left), who(x.confirmed_by)) };
  }
  if (x.state === 'WITHDRAWN') return { ...none, finish: held.length > 0 && may.end && x.withdrawn_by === actor, next: held.length ? o.next.halfWithdrawn(names(held), who(x.withdrawn_by)) : o.next.withdrawn };
  return { ...none, next: x.state === 'COMPLETE' ? o.next.complete : '' };
}

/** The change a module holds for an onboarding: ORG names it once its own record is written; a module that took the change
 * while ORG's record failed is found by what the change is held for (V2.195's review, L5). */
export const changeOfModule = (changes: readonly Change[], onboarding: string, m: Module): Change | undefined => changes.find((c) => (m.change_id ? c.change_id === m.change_id : c.held_for_onboarding === onboarding));

export interface ConfirmForm { copy: string; admin: Typed }

const planChanged = (seen: Onboarding, now: Onboarding) => now.plan_sha256 !== seen.plan_sha256 || now.risk_statement !== seen.risk_statement || now.single_administrator !== seen.single_administrator;

/** The confirmation's body, of the plan the person was shown: its digest as it was when they opened the dialog. */
export function confirmBody(seen: Onboarding, now: Onboarding, x: ConfirmForm): Record<string, unknown> | string {
  const c = o.confirm;
  const admin = chosen(x.admin);
  if (planChanged(seen, now)) return c.changed;
  if (!x.copy.trim()) return zhCN.command.required(c.copy);
  // the browser's text field answers a line's end as \n, whatever the statement was written with
  const plain = (t = '') => t.replace(/\r\n?/g, '\n').trim();
  if (plain(x.copy) !== plain(seen.risk_statement)) return c.copyWrong;
  if (seen.single_administrator) {
    if (!x.admin.text.trim()) return zhCN.command.required(c.admin);
    if ('problem' in admin) return admin.problem;
    if (new TextEncoder().encode(admin.id).length > 128) return c.adminWrong;
    if (admin.id === seen.proposed_by) return c.adminProposer;
  }
  return { acknowledged_text: seen.risk_statement, plan_sha256: seen.plan_sha256, ...(seen.single_administrator && 'id' in admin ? { administrator_id: admin.id } : {}) };
}

export function OnboardingPage() {
  const { id } = useParams({ strict: false }) as { id: string };
  const allowed = useCan();
  if (!allowed('org:ReadOnboarding')) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <OneOnboarding id={id} />;
}

type Doing = 'confirm' | 'complete' | 'withdraw' | 'finish';

function OneOnboarding({ id }: { id: string }) {
  const enums = useEnums();
  const actor = useActor();
  const may = useMay();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['onboardings', id], queryFn: async ({ signal }) => (await getJSON<Onboarding>(`/v1/onboardings/${enc(id)}`, signal)).data });
  const profiles = useQuery(profilesQuery);
  const fin = useQuery({ ...changesQuery(finRules), enabled: may.reads('FIN') });
  const sea = useQuery({ ...changesQuery(seaRules), enabled: may.reads('SEA') });
  const names = useNames();
  const [doing, setDoing] = useState<Doing | null>(null);
  const [notice, setNotice] = useState('');
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data;
  const changeOf = (m: Module) => changeOfModule((m.module === 'FIN' ? fin.data : sea.data) ?? [], id, m);
  const steps = stepsOf(x, actor, may, (x.modules ?? []).filter((m) => changeOf(m)?.status === 'PROPOSED').map((m) => m.module ?? ''));
  const start = (what: Doing) => { setNotice(''); setDoing(what); };
  const props = { x, onClose: () => setDoing(null), onRefused: () => refresh(qc), onDone: (text: string) => { refresh(qc); setNotice(text); setDoing(null); } };
  const button = (what: Doing, label: string) => <Button variant="outline" className="text-[14px]" onClick={() => start(what)}>{label}</Button>;
  const top = <><Notice>{notice}</Notice><p role="status" className="mb-4">{steps.next}</p></>;
  return (
    <>
      <DetailPage back={{ to: '/onboardings', label: o.title }} title={id} status={<Tag tone={toneOf(x.state)}>{enums.name('org.onboarding.state', x.state)}</Tag>}
        actions={<>
          {steps.confirm && names.ready && button('confirm', o.confirm.button)}
          {steps.complete && button('complete', o.complete.button)}
          {steps.withdraw && button('withdraw', o.withdraw.button)}
          {steps.finish && button('finish', o.finish.button)}
        </>}
        tabs={[
          { id: 'plan', label: o.tabs.plan, content: () => <>{top}<About x={x} profiles={profiles.data ?? []} /><Plan x={x} profiles={profiles.data ?? []} names={names} /></> },
          { id: 'progress', label: o.tabs.progress, content: () => <>{top}<Progress x={x} changeOf={changeOf} /></> },
        ]} />
      {doing === 'confirm' && <ConfirmDialog {...props} profiles={profiles.data ?? []} names={names} />}
      {doing === 'complete' && <AgainDialog {...props} what="confirm" title={o.complete.title(id)} note={o.complete.note} submit={o.complete.button} done={o.confirm.done}
        body={{ acknowledged_text: x.acknowledged_text, plan_sha256: x.plan_sha256, ...(x.administrator_id ? { administrator_id: x.administrator_id } : {}) }} />}
      {doing === 'withdraw' && <WithdrawDialog {...props} />}
      {doing === 'finish' && <AgainDialog {...props} what="withdraw" title={o.finish.title(id)} note={o.finish.note} submit={o.finish.button} done={o.withdraw.done} body={{ reason: x.withdraw_reason }} />}
    </>
  );
}

function About({ x, profiles }: { x: Onboarding; profiles: readonly Profile[] }) {
  const f = o.facts;
  return (
    <div className="mb-6">
      <Facts rows={[
        [f.profile, profileName(profiles, x.profile)],
        [f.staff, x.finance_staff],
        [f.single, x.single_administrator ? f.singleYes : f.singleNo],
        ...(x.administrator_id ? [[f.admin, who(x.administrator_id)] as [string, ReactNode]] : []),
        [f.risk, <span key="risk" className="whitespace-pre-wrap">{x.risk_statement}</span>],
        [f.proposed, <Who key="proposed" by={x.proposed_by} at={x.proposed_at} />],
        ...(isSet(x.confirmed_at) ? [[f.confirmed, <Who key="confirmed" by={x.confirmed_by} at={x.confirmed_at} />] as [string, ReactNode]] : []),
        ...(isSet(x.withdrawn_at) ? [[f.withdrawn, <Who key="withdrawn" by={x.withdrawn_by} at={x.withdrawn_at} />] as [string, ReactNode], [f.reason, x.withdraw_reason] as [string, ReactNode]] : []),
        [f.digest, <span key="digest" className="font-mono text-[13px]">{x.plan_sha256}</span>],
      ]} />
      {strictWithFew(x.profile, x.finance_staff) && <p className="mt-2 text-amber-900">{o.propose.strictStaff}</p>}
    </div>
  );
}

export interface PlanRow extends Entry { standard?: string; own: boolean }

/** A module's plan, each entry with the standard's value and whether it was changed apart from the profile. */
export function planRows(x: Onboarding, module: string, profiles: readonly Profile[]): PlanRow[] {
  const standard = profiles.find((p) => p.id === 'STANDARD')?.items ?? [];
  const overrides = (x.overrides as Record<string, Entry[]> | undefined)?.[module] ?? [];
  const plan = (x.plan as Record<string, { entries?: Entry[] }> | undefined)?.[module]?.entries ?? [];
  return plan.map((e) => ({ ...e, standard: standard.find((i) => i.module === module && i.key === e.key)?.value, own: overrides.some((v) => v.key === e.key && v.scope_kind === e.scope_kind && (v.scope_id ?? '') === (e.scope_id ?? '')) }));
}

function Plan({ x, profiles, names }: { x: Onboarding; profiles: readonly Profile[]; names: Names }) {
  const t = o.plan;
  if (!names.ready) return <>{names.wait}</>;
  return (
    <>
      {Object.keys(sets).map((module) => {
        const of = names.items(module);
        const columns: Column<PlanRow>[] = [
          { id: 'item', header: t.item, accessorFn: (r) => itemTitle(of, r.key), cell: (c) => <span className="flex flex-col"><span>{itemTitle(of, c.row.original.key)}</span>{c.row.original.scope_kind !== 'TENANT' && <span className="text-[13px] text-idpxyz-textMuted">{scopeName(c.row.original.scope_kind, c.row.original.scope_id)}</span>}</span> },
          { id: 'value', header: t.value, accessorFn: (r) => valueTitle(of, r.key, r.value), cell: (c) => {
            const r = c.row.original;
            return <span className="flex flex-wrap gap-1">{valueTitle(of, r.key, r.value)}{typeof r.threshold_minor === 'number' && <MinorMoney m={{ minor: r.threshold_minor, currency: r.threshold_currency }} />}{r.standard !== undefined && r.standard !== r.value && <Tag tone="info">{t.looser}</Tag>}</span>;
          } },
          { id: 'standard', header: t.standard, accessorFn: (r) => valueTitle(of, r.key, r.standard) },
          { id: 'from', header: t.from, accessorFn: (r) => (r.own ? t.byOverride : t.byProfile) },
        ];
        return <Section key={module} title={t.title(moduleName(module))}><DataTable caption={t.title(moduleName(module))} columns={columns} rows={planRows(x, module, profiles)} rowKey={(r) => `${r.scope_kind}/${r.scope_id}/${r.key}`} widthsKey="onboarding-plan" /></Section>;
      })}
    </>
  );
}

function Progress({ x, changeOf }: { x: Onboarding; changeOf: (m: Module) => Change | undefined }) {
  const enums = useEnums();
  const t = o.progress;
  return (
    <DataTable<Module> caption={o.tabs.progress} rows={x.modules ?? []} rowKey={(m) => m.module ?? ''} widthsKey="onboarding-progress"
      columns={[
        { id: 'module', header: t.module, accessorFn: (m) => moduleName(m.module) },
        { id: 'state', header: t.state, accessorFn: (m) => moduleStateOf(x, m, enums.name) },
        { id: 'change', header: t.change, accessorFn: (m) => m.change_id || (changeOf(m)?.change_id ?? '') },
        { id: 'status', header: t.changeStatus, accessorFn: (m) => enums.name('fin.settings.status', changeOf(m)?.status) },
        { id: 'version', header: t.version, accessorFn: (m) => m.version || '' },
      ]} />
  );
}

interface DialogProps { x: Onboarding; onClose: () => void; onDone: (text: string) => void; onRefused: () => void }

const stepPath = (x: Onboarding, what: 'confirm' | 'withdraw') => `/v1/onboardings/${enc(x.onboarding_id ?? '')}/${what}`;

function ConfirmDialog({ x, profiles, names, onClose, onDone, onRefused }: DialogProps & { profiles: readonly Profile[]; names: Names }) {
  const [seen] = useState(x); // the plan as it was read when the dialog opened: the one confirmed
  const [form, setForm] = useState<ConfirmForm>({ copy: '', admin: nobodyTyped });
  const c = o.confirm;
  const enums = useEnums();
  const already = x.state === 'PROPOSED' ? undefined : enums.name('org.onboarding.state', x.state);
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={c.title(seen.onboarding_id ?? '')} description={c.note} path={stepPath(seen, 'confirm')} submitLabel={c.button}
      body={() => already ?? confirmBody(seen, x, form)} onDone={() => onDone(c.done)} onRefused={onRefused}>
      <Already text={already ?? (planChanged(seen, x) ? c.changed : undefined)} />
      <Plan x={seen} profiles={profiles} names={names} />
      <Facts rows={[[c.risk, <span key="risk" className="whitespace-pre-wrap">{seen.risk_statement}</span>], [o.facts.digest, <span key="digest" className="font-mono text-[13px]">{seen.plan_sha256}</span>]]} />
      <ReasonField label={c.copy} hint={c.copyHint} value={form.copy} onChange={(v) => setForm((f) => ({ ...f, copy: v }))} />
      {seen.single_administrator && <PersonInput label={c.admin} note={c.adminHint} value={form.admin} onChange={(v) => setForm((f) => ({ ...f, admin: v }))} />}
    </CommandDialog>
  );
}

/** A confirmation or a withdrawal that did not reach both modules, sent again as it was recorded. */
function AgainDialog({ x, what, title, note, submit, done, body, onClose, onDone, onRefused }: DialogProps & { what: 'confirm' | 'withdraw'; title: string; note: string; submit: string; done: string; body: Record<string, unknown> }) {
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={title} description={note} path={stepPath(x, what)} submitLabel={submit} body={() => body} onDone={() => onDone(done)} onRefused={onRefused}>
      <></>
    </CommandDialog>
  );
}

function WithdrawDialog({ x, onClose, onDone, onRefused }: DialogProps) {
  const [reason, setReason] = useState('');
  const w = o.withdraw;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={w.title(x.onboarding_id ?? '')} description={w.note} path={stepPath(x, 'withdraw')} submitLabel={w.button}
      body={() => reasonProblem(reason) ?? { reason: reason.trim() }} onDone={() => onDone(w.done)} onRefused={onRefused}>
      <ReasonField value={reason} onChange={setReason} maxLength={2000} />
    </CommandDialog>
  );
}
