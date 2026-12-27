import { useState, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { TextField } from '../../components/Fields';
import { Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { FilterForm, FilterText, moneyText, useCurrencyDigits } from '../../components/Lists';
import { ConcludeDialog, changeBody, itemTitle, valueTitle, type FigureOf, type Item, type Scope, type SettingsSet, type ValueProps } from '../settings/rules';
import { refreshFinance } from './jobs';
import { PoolLink } from './pools';
import type { Digits } from './settling';
import { JobLink, ShipmentLink, amountOf, enc, moneyColumn, policyQuery } from './shared';

// The rules a tenant chooses for its finance (验收标准_阶段11_界面.md 二十五 11 to 13): what is FIN's own of them, the amount
// a value asks for in the legal entity's functional currency and what a change would do to pools and profits; and the
// week's attributions made without a second person, a voucher or a statement, signed for. The rest is every context's
// alike (pages/settings/rules.tsx, since V2.195). FIN's catalogue names the items and their values in Chinese.

export { changeSteps, conclusionBody, looserEntities } from '../settings/rules';

const s = zhCN.finSettings;
const r = zhCN.finSettings.rules;
type Impact = components['schemas']['fin.FinSettingsChangeImpact'];

/** A value with its amount, which is in the functional currency of the legal entity it is set for. */
function Value({ items, itemKey, value, entity, threshold, minor }: ValueProps) {
  const digits = useCurrencyDigits();
  const policy = useQuery({ ...policyQuery(entity ?? ''), enabled: !!entity && !threshold && minor !== undefined && minor !== null });
  const m = threshold ?? (minor !== undefined && minor !== null && policy.data ? { currency: policy.data.data.functional_currency, minor } : undefined);
  const title = valueTitle(items, itemKey, value);
  return <>{m?.currency ? r.valueWith(title, moneyText(m.minor ?? 0, m.currency, digits(m.currency))) : title}</>;
}

/** Who is told what a change would do (fin's authorizeImpact): who proposes or approves one, and who sees profits. */
export const seesImpact = (allowed: (grant: string) => boolean): boolean => ['fin:ReadProfit', 'fin:ConfigureSettings', 'fin:ApproveSettings'].some(allowed);

/** What a proposal's form holds: a value for each item changed, and the amount one of them asks for. */
export interface ProposalForm { values: Readonly<Record<string, string>>; threshold: string; reason: string; effective: string }

/** The amount a value asks for, in the legal entity's functional currency. */
const amounts = (currency: string, digits: Digits): FigureOf => (_, __, text) => {
  if (!text.trim()) return zhCN.command.required(r.threshold);
  const amount = amountOf(text, currency, digits);
  return typeof amount === 'string' ? zhCN.finance.titled(r.threshold, amount) : { threshold: amount };
};

/** A proposal's body as FIN takes it: the items given another value in one scope, the amount a value asks for in the
 * legal entity's functional currency. */
export function proposalBody(id: string, x: ProposalForm, items: readonly Item[], scope: Scope, currency: string, digits: Digits, now = serverNow()): Record<string, unknown> | string {
  const figures = Object.fromEntries(items.map((i) => [i.key ?? '', x.threshold]));
  return changeBody(id, { values: x.values, figures, reason: x.reason, effective: x.effective }, items, scope, amounts(currency, digits), now);
}

function ThresholdField({ scope, text, onChange }: { scope: Scope; text: string; onChange: (text: string) => void }) {
  const policy = useQuery(policyQuery(scope.id));
  return <TextField label={zhCN.withNote(r.threshold, policy.data?.data.functional_currency ?? '')} value={text} onChange={onChange} required maxLength={24} />;
}

/** FIN's settings, as the shared pages take them. */
export const finRules: SettingsSet = {
  id: 'fin-settings', widths: 'fin-rule', base: '/v1/fin/settings', module: 'fin', prefix: 'FS', scoped: true, selfApproval: true, about: r.about,
  Value,
  offers: (v, scope) => !v.parameter || !!scope.id, // an amount is a legal entity's, in its own currency: the company has none to set
  Figure: ThresholdField,
  useFigures: (scope) => {
    const digits = useCurrencyDigits();
    const policy = useQuery(policyQuery(scope.id));
    return { figureOf: amounts(policy.data?.data.functional_currency ?? '', digits), blocked: scope.id && policy.data === null ? s.noPolicy : undefined };
  },
  impact: { sees: seesImpact, Of: ImpactOf },
  refresh: refreshFinance,
};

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
    { id: 'people', header: s.after.cols.people, accessorFn: (l) => `${who(l.submitted_by)} / ${who(l.previewed_by)}` },
    { id: 'at', header: s.after.cols.at, accessorFn: (l) => l.entered_at ?? '', cell: (c) => <DateTime at={c.row.original.entered_at} /> },
    { id: 'covered', header: s.after.cols.covered, accessorFn: (l) => (l.covered ? s.after.coveredBy(who(l.covered_by), conclusion(l.covered_conclusion)) : s.after.notCovered), cell: (c) => (c.row.original.covered ? s.after.coveredBy(who(c.row.original.covered_by), conclusion(c.row.original.covered_conclusion)) : <Tag tone="warning">{s.after.notCovered}</Tag>) },
  ];
  return (
    <Section title={s.after.list(week)} actions={toSign && !own && !q.hasNextPage && <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(''); setOpen(true); }}>{s.after.review}</Button>}>
      <Notice>{notice}</Notice>
      {mark?.reviewed && <p>{s.after.reviewed(who(mark.reviewed_by), conclusion(mark.conclusion), mark.list_size ?? 0)} · <DateTime at={mark.reviewed_at} />{mark.note && zhCN.colon}{mark.note}</p>}
      {mark?.reviewed && !mark.matches && <p role="status" className="text-amber-900">{s.after.changed}</p>}
      {!ended && <p role="status">{s.after.notEnded}</p>}
      {own ? <p role="status">{s.after.ownLines}</p> : toSign && q.hasNextPage && <p role="status">{s.after.more}</p>}
      {lines.length === 0 ? <p>{s.after.none}</p> : (
        <DataTable caption={s.after.list(week)} columns={columns} rows={lines} rowKey={(l) => `${l.pool_id}/${l.apportionment_no}/${l.line_no}/${l.shipment_id}`} widthsKey="fin-after"
          more={q.hasNextPage ? { loading: q.isFetchingNextPage, load: () => void q.fetchNextPage() } : undefined} />
      )}
      {open && <ConcludeDialog title={s.after.reviewOf(week)} description={s.after.reviewNote} path={`/v1/fin/legal-entities/${enc(entity)}/after-the-fact/${enc(week)}/reviewed`} submit={s.after.review} refresh={refreshFinance} onClose={() => setOpen(false)}
        onDone={() => { setNotice(s.after.done); setOpen(false); refreshFinance(qc); }}><p>{zhCN.withNote(s.after.list(week), s.after.weekLines(lines.length))}</p></ConcludeDialog>}
    </Section>
  );
}
