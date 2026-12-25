import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { zhCN } from '../../i18n/zh-CN';
import { holdSays } from '../../i18n/settlement';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet, workerActor } from '../../components/Values';
import { EntityFilter, FilterSelect, ListLayout, MinorMoney, majorText, useCurrencyDigits, useEntityFilter } from '../../components/Lists';
import { refreshFinance } from './jobs';
import { amountOf, creditAccountQuery, csvAmount, enc, latest, moneyColumn, orNull, reread, useDebtors, withValue, type FinMoney } from './shared';
import { Already, type Common, type Digits } from './settling';

// 信用 (验收标准_阶段11_界面.md 二十四 3, 4): every debtor of a legal entity with its limit and what of it is used, the held
// and the exceeded first; one debtor with its terms, its holds and who placed and released them. FIN adds the exposure
// up; the worker holds by itself (internal/bootstrap/credit_holds.go), and what a person's release means to it is said.

const f = zhCN.finance;
const c = zhCN.settlement.credit;
type Account = components['schemas']['fin.CreditAccount'];
type Terms = components['schemas']['fin.CreditTerms'];
type Hold = components['schemas']['fin.CreditHold'];
type Name = (field: string, value?: string | null) => string;

export interface CreditSearch { entity?: string; debtor?: string; show?: string }

export const exposureQuery = (entity: string) => ({
  queryKey: ['fin-credit-exposure', entity],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Account[] }>(`/v1/fin/legal-entities/${enc(entity)}/credit-exposure`, signal)).data.items ?? [],
  enabled: !!entity,
});

/** The accounts the filters keep: the held first, then those over their limit, then by what they use, the most first. */
export function creditRows(all: readonly Account[], x: CreditSearch): Account[] {
  const rank = (a: Account) => (a.status === 'ON_HOLD' ? 0 : a.over_limit ? 1 : 2);
  return all.filter((a) => (!x.debtor || a.debtor_party_id === x.debtor)
    && (x.show === 'HELD' ? a.status === 'ON_HOLD' : x.show === 'OVER' ? !!a.over_limit : x.show === 'NO_ACCOUNT' ? a.status === 'NO_ACCOUNT' : true))
    .sort((a, b) => rank(a) - rank(b) || (b.exposure?.minor ?? 0) - (a.exposure?.minor ?? 0) || (a.debtor_party_id ?? '').localeCompare(b.debtor_party_id ?? ''));
}

/** Why a hold was placed: the worker's reasons in Chinese, a person's as written. */
const holdWhy = (h: Hold | undefined): string => holdSays(h?.reason, h?.placed_by === workerActor);

/** Who did it, the worker by what it is. */
const whoDid = (actor?: string): string => (actor === workerActor ? c.byWorker : actor ?? '');

/** The hold in force, if any. */
export const holdNow = (a: Account): Hold | undefined => (a.status === 'ON_HOLD' ? latest(a.holds ?? undefined) : undefined);

const termsText = (t: Terms | undefined, name: Name): string => (t ? c.termsText(name('fin.terms.basis', t.payment_basis), t.payment_days ?? 0) : '');

export const creditCSVHeader = [c.cols.debtor, f.jobs.cols.legalEntity, c.cols.state, c.over, f.fields.currency, c.cols.limit, c.cols.exposure, c.cols.unbilled, c.cols.billed, c.cols.onAccount, c.cols.terms, c.cols.hold];
export function creditCSVCells(a: Account, name: Name, digits: Digits): unknown[] {
  const t = latest(a.terms ?? undefined);
  return [a.debtor_party_id, a.legal_entity_id, name('fin.credit.status', a.status), a.over_limit ? c.over : '', a.exposure?.currency, csvAmount(t?.limit, digits), csvAmount(a.exposure, digits), csvAmount(a.unbilled, digits), csvAmount(a.billed, digits),
    (a.on_account ?? []).map((m) => `${m.currency} ${csvAmount(m, digits)}`).join(zhCN.sep), termsText(t, name), holdWhy(holdNow(a))];
}

function StatusTags({ a }: { a: Account }) {
  const enums = useEnums();
  return (
    <span className="flex flex-wrap gap-1">
      <Tag tone={a.status === 'ON_HOLD' ? 'danger' : a.status === 'OK' ? 'info' : 'warning'}>{enums.name('fin.credit.status', a.status)}</Tag>
      {a.over_limit && <Tag tone="danger">{c.over}</Tag>}
    </span>
  );
}

function OnAccount({ list }: { list?: FinMoney[] | null }) {
  return <>{(list ?? []).map((m, i) => <span key={m.currency}>{i > 0 && zhCN.sep}<MinorMoney m={m} /></span>)}</>;
}

export function CreditLink({ debtor, entity, text }: { debtor?: string; entity?: string; text?: string }) {
  return debtor ? <Link to="/credit/$id" params={{ id: debtor }} search={{ entity } as Record<string, unknown>} className="text-idpxyz-accent underline">{text ?? debtor}</Link> : null;
}

export function CreditPage() {
  const search = useSearch({ strict: false }) as CreditSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const debtors = useDebtors();
  const picked = useEntityFilter(search.entity);
  // one legal entity needs no choosing
  const entity = picked.value || (picked.options.length === 1 ? picked.options[0]!.value : '');
  const q = useQuery(exposureQuery(entity));
  const set = (patch: Partial<CreditSearch>) => void navigate({ to: '/credit', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<Account>[] = [
    { id: 'debtor', header: c.cols.debtor, accessorFn: (a) => a.debtor_party_id ?? '', cell: (x) => <CreditLink debtor={x.row.original.debtor_party_id} entity={entity} /> },
    { id: 'state', header: c.cols.state, accessorFn: (a) => enums.name('fin.credit.status', a.status), cell: (x) => <StatusTags a={x.row.original} /> },
    moneyColumn('limit', c.cols.limit, (a) => latest(a.terms ?? undefined)?.limit),
    moneyColumn('exposure', c.cols.exposure, (a) => a.exposure),
    moneyColumn('unbilled', c.cols.unbilled, (a) => a.unbilled),
    moneyColumn('billed', c.cols.billed, (a) => a.billed),
    { id: 'onAccount', header: c.cols.onAccount, enableSorting: false, accessorFn: () => '', cell: (x) => <OnAccount list={x.row.original.on_account} /> },
    { id: 'terms', header: c.cols.terms, accessorFn: (a) => termsText(latest(a.terms ?? undefined), enums.name) },
    { id: 'hold', header: c.cols.hold, accessorFn: (a) => holdWhy(holdNow(a)) },
  ];
  return (
    <ListLayout title={c.title} state={entity ? q : { isPending: false, isError: false, error: null, refetch: () => undefined }}
      filters={
        <div className="flex flex-wrap items-end gap-2">
          <FilterSelect label={c.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={c.all} options={[{ value: 'HELD', label: c.heldOnly }, { value: 'OVER', label: c.overOnly }, { value: 'NO_ACCOUNT', label: c.noAccountOnly }]} />
          <FilterSelect label={c.cols.debtor} value={search.debtor ?? ''} onChange={(v) => set({ debtor: v })} options={withValue(debtors, search.debtor)} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </div>
      }>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{c.note}</p>
      {!entity ? <p role="status">{c.chooseEntity}</p> : (
        <DataTable caption={c.title} columns={columns} rows={creditRows(q.data ?? [], search)} rowKey={(a) => a.debtor_party_id ?? ''} widthsKey="fin-credit"
          csv={{ name: `${c.title}.csv`, header: creditCSVHeader, cells: (a) => creditCSVCells(a, enums.name, digits) }} />
      )}
    </ListLayout>
  );
}

// --- one debtor's credit with one legal entity ---

export function CreditAccountPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { entity?: string };
  const navigate = useNavigate();
  const current = useLegalEntity();
  const entity = search.entity && search.entity !== 'ALL' ? search.entity : current;
  if (!entity) {
    return (
      <ListLayout title={c.of(id)} state={{ isPending: false, isError: false, error: null, refetch: () => undefined }}
        filters={<EntityFilter param="ALL" onChange={(v) => void navigate({ to: '/credit/$id', params: { id }, search: { entity: v === 'ALL' ? '' : v } as Record<string, unknown>, replace: true })} />}>
        <p role="status">{c.chooseEntity}</p>
      </ListLayout>
    );
  }
  // the legal entity is in the query, which the router keeps the page for: another one is another account
  return <CreditDetail key={`${entity}/${id}`} entity={entity} debtor={id} />;
}

/** What may be done with a debtor's credit: a hold needs an account, and is released once. */
export function creditSteps(a: Account | undefined): { terms: boolean; hold: boolean; release: boolean } {
  const on = a?.status === 'ON_HOLD';
  return { terms: true, hold: !!a && a.status !== 'NO_ACCOUNT' && !on, release: on };
}

function CreditDetail({ entity, debtor }: { entity: string; debtor: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(creditAccountQuery(entity, debtor));
  const none = q.data === null; // no account yet: what it uses is on the list of the legal entity
  const listed = useQuery({ ...exposureQuery(entity), enabled: none });
  const policy = useQuery({ queryKey: ['fin-policy', entity], enabled: none, queryFn: ({ signal }) => orNull(getJSON<components['schemas']['fin.FinancePolicy']>(`/v1/fin/legal-entities/${enc(entity)}/policy`, signal)) });
  const [dialog, setDialog] = useState<null | keyof typeof c.done>(null);
  const [opened, setOpened] = useState<Hold | undefined>(); // the hold a release was opened on
  const [notice, setNotice] = useState<keyof typeof c.done | null>(null);
  if (q.isPending || (none && (listed.isPending || policy.isPending))) return <LoadingState title={zhCN.states.loading} />;
  const failed = q.data === undefined ? q : none && listed.data === undefined ? listed : none && policy.data === undefined ? policy : null;
  if (failed) return <div className="p-4"><ProblemView error={failed.error} onRetry={() => void failed.refetch()} /></div>;
  const x: Account = q.data?.data ?? (listed.data ?? []).find((a) => a.debtor_party_id === debtor) ?? { debtor_party_id: debtor, legal_entity_id: entity, status: 'NO_ACCOUNT' };
  const currency = x.exposure?.currency ?? policy.data?.data.functional_currency ?? '';
  const may = creditSteps(x);
  const held = holdNow(x);
  // a release is of the hold it was opened on: another one placed since is not released with the reason typed for the first
  const openedNow = (x.holds ?? []).find((h) => h.hold_no === opened?.hold_no);
  const releasedMeanwhile = held && held.hold_no === opened?.hold_no ? undefined : (held ? c.heldAgain : c.alreadyReleased)(whoDid(openedNow?.released_by));
  const terms = latest(x.terms ?? undefined);
  const common = (path: string, what: keyof typeof c.done): Common => ({
    open: true, onOpenChange: (v) => { if (!v) setDialog(null); }, path: `/v1/fin/legal-entities/${enc(entity)}/debtors/${enc(debtor)}/${path}`,
    // the first terms open the account: they are of its revision 0
    revision: q.data ? q.data.etag : '"0"', onReload: async () => (await reread(q.refetch)) ?? '"0"',
    onDone: () => { setNotice(what); setDialog(null); refreshFinance(qc); },
  });
  const act = (label: string, perm: string, d: keyof typeof c.done, when: boolean) => when && allowed(perm) && <Button key={d} variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setOpened(held); setDialog(d); }}>{label}</Button>;
  const content = () => (
    <>
      {notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{c.done[notice]}</p>}
      {held && (
        <div role="status" className="mb-4 rounded border border-red-300 bg-red-50 text-red-900 px-3 py-2 flex flex-col gap-1">
          <strong>{c.held(enums.name('fin.credit.hold', held.code), holdWhy(held))}</strong>
          <span>{c.heldEffect}</span>
        </div>
      )}
      {x.status === 'NO_ACCOUNT' && <p role="status" className="mb-4 rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">{currency ? c.noAccount : c.noPolicy}</p>}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [c.cols.debtor, <Link key="d" to="/receivables/$id" params={{ id: debtor }} search={{ entity } as Record<string, unknown>} title={c.toStatement} className="text-idpxyz-accent underline">{debtor}</Link>],
          [f.jobs.cols.legalEntity, entity],
          [c.cols.limit, <MinorMoney key="l" m={terms?.limit} />],
          [c.cols.exposure, <span key="e"><strong><MinorMoney m={x.exposure ?? (currency ? { currency, minor: 0 } : undefined)} /></strong>{x.over_limit && <> <Tag tone="danger">{c.over}</Tag></>}</span>],
          [c.cols.unbilled, <MinorMoney key="u" m={x.unbilled ?? (currency ? { currency, minor: 0 } : undefined)} />],
          [c.cols.billed, <MinorMoney key="b" m={x.billed ?? (currency ? { currency, minor: 0 } : undefined)} />],
          ...((x.on_account ?? []).length > 0 ? [[c.cols.onAccount, <span key="o"><OnAccount list={x.on_account} /> <Link to="/receipts" search={{ debtor, entity, show: 'ON_ACCOUNT' } as Record<string, unknown>} className="text-idpxyz-accent underline">{c.toReceipts}</Link></span>] as [string, ReactNode]] : []),
          ...(terms ? [[c.cols.terms, termsText(terms, enums.name)] as [string, ReactNode]] : []),
        ]} />
        <p className="text-[13px] text-idpxyz-textMuted">{c.note}</p>
      </Section>
      {(x.terms ?? []).length > 0 && (
        <Section title={c.versions}>
          <DataTable<Terms> caption={c.versions} rows={[...(x.terms ?? [])].reverse()} rowKey={(t) => String(t.version)}
            columns={[
              { id: 'version', header: c.version, accessorFn: (t) => t.version ?? 0, sortFn: 'basic' },
              moneyColumn('limit', c.cols.limit, (t) => t.limit),
              { id: 'terms', header: c.cols.terms, accessorFn: (t) => termsText(t, enums.name) },
              { id: 'by', header: c.setBy, accessorFn: (t) => t.set_by ?? '' },
              { id: 'at', header: c.setAt, accessorFn: (t) => t.set_at ?? '', cell: (v) => <DateTime at={v.row.original.set_at} /> },
            ]} />
        </Section>
      )}
      {x.status !== 'NO_ACCOUNT' && (
        <Section title={c.holds}>
          {(x.holds ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{c.noHolds}</p> : (
            <DataTable<Hold> caption={c.holds} rows={[...(x.holds ?? [])].reverse()} rowKey={(h) => String(h.hold_no)}
              columns={[
                { id: 'no', header: c.holdCols.no, accessorFn: (h) => h.hold_no ?? 0, sortFn: 'basic' },
                { id: 'code', header: c.holdCols.code, accessorFn: (h) => enums.name('fin.credit.hold', h.code) },
                { id: 'reason', header: c.holdCols.reason, accessorFn: (h) => holdWhy(h) },
                { id: 'placed', header: c.holdCols.placed, accessorFn: (h) => h.placed_at ?? '', cell: (v) => <span>{whoDid(v.row.original.placed_by)} · <DateTime at={v.row.original.placed_at} /></span> },
                { id: 'released', header: c.holdCols.released, accessorFn: (h) => (isSet(h.released_at) ? h.released_at : ''), cell: (v) => (isSet(v.row.original.released_at) ? <span>{whoDid(v.row.original.released_by)} · <DateTime at={v.row.original.released_at} /></span> : <Tag tone="danger">{c.inForce}</Tag>) },
                { id: 'why', header: c.holdCols.releaseReason, accessorFn: (h) => h.release_reason ?? '' },
              ]} />
          )}
        </Section>
      )}
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/credit', label: c.title }} title={c.of(debtor)} subtitle={entity} status={<StatusTags a={x} />}
        actions={<>
          {act(terms ? c.change : c.set, 'fin:SetCreditTerms', 'terms', may.terms && !!currency)}
          {act(c.hold, 'fin:PlaceCreditHold', 'hold', may.hold)}
          {act(c.release, 'fin:ReleaseCreditHold', 'release', may.release)}
        </>}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {dialog === 'terms' && <TermsDialog common={common('credit-terms', 'terms')} terms={terms} currency={currency} title={f.titled(terms ? c.change : c.set, debtor)} over={!!x.over_limit} />}
      {dialog === 'hold' && <HoldDialog common={common('credit-holds', 'hold')} title={f.titled(c.hold, debtor)} description={c.holdNote} body={(reason) => ({ code: 'MANUAL', reason })} submit={c.hold} already={held && c.alreadyHeld(whoDid(held.placed_by))} />}
      {dialog === 'release' && opened && (
        <HoldDialog common={common('credit-holds/release', 'release')} title={f.titled(c.release, debtor)} description={c.releaseNote} body={(reason) => ({ reason })} submit={c.release} already={releasedMeanwhile}>
          <p>{c.held(enums.name('fin.credit.hold', opened.code), holdWhy(opened))}</p>
          <p className="text-amber-900">{c.after[opened.code ?? ''] ?? ''}</p>
        </HoldDialog>
      )}
    </>
  );
}

/** The terms' body as FIN takes it: a limit of zero or more in the functional currency, 0 to 365 days from a basis. */
export function termsBody(x: { limit: string; days: string; basis: string }, currency: string, digits: Digits): Record<string, unknown> | string {
  if (!x.limit.trim()) return zhCN.command.required(c.limit);
  const limit = amountOf(x.limit, currency, digits);
  if (typeof limit === 'string') return f.titled(c.limit, limit);
  const days = x.days.trim();
  if (!/^\d{1,3}$/.test(days) || Number(days) > 365) return c.daysWrong;
  if (!x.basis) return zhCN.command.required(c.basis);
  return { limit, payment_days: Number(days), payment_basis: x.basis };
}

function TermsDialog({ common, terms, currency, title, over }: { common: Common; terms?: Terms; currency: string; title: string; over: boolean }) {
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const d = digits(currency);
  const was = terms?.limit && d !== undefined ? majorText(terms.limit.minor ?? 0, d) : '';
  const [limit, setLimit] = useState<string | null>(null); // as typed; none: as in force, once the currency's digits are read
  // as typed too: what was not typed follows what is in force, also when it is read again (V2.193's review, M2)
  const [typedDays, setDays] = useState<string | null>(null);
  const [typedBasis, setBasis] = useState<string | null>(null);
  const days = typedDays ?? (terms ? String(terms.payment_days ?? 0) : '');
  const basis = typedBasis ?? terms?.payment_basis ?? 'INVOICE_DATE';
  return (
    <CommandDialog {...common} title={title} description={c.setNote} body={() => termsBody({ limit: limit ?? was, days, basis }, currency, digits)}>
      {terms && <p>{zhCN.withNote(c.inForceNow, c.versionBy(terms.version ?? 0, terms.set_by ?? ''))}{zhCN.colon}<MinorMoney m={terms.limit} />{zhCN.sep}{termsText(terms, enums.name)}</p>}
      {over && <p className="text-amber-900">{c.resetNote}</p>}
      <TextField label={zhCN.withNote(c.limit, currency)} value={limit ?? was} onChange={setLimit} required maxLength={24} />
      <TextField label={c.days} hint={c.daysHint} value={days} onChange={setDays} required maxLength={3} />
      <SelectField label={c.basis} value={basis} onChange={setBasis} options={enums.options('fin.terms.basis')} />
    </CommandDialog>
  );
}

function HoldDialog({ common, title, description, body, submit, already, children }: { common: Common; title: string; description: string; body: (reason: string) => Record<string, unknown>; submit: string; already?: string; children?: ReactNode }) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={title} description={description} submitLabel={submit} body={() => already ?? reasonProblem(reason) ?? body(reason.trim())}>
      <Already text={already} />
      {children}
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}
