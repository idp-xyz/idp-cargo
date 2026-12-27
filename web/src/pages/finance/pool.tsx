import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { MinorMoney, moneyText, useCurrencyDigits } from '../../components/Lists';
import { refreshFinance } from './jobs';
import { InvoiceLink, NoRight } from './payables';
import { ConsolidationLink, poolTone } from './pools';
import { ConsolProfitPanel } from './consol-profit';
import { PoolCommands, brokenLines, effectQuery, effectSays, inForce, scopeOf, scopeText, settingsQuery, type ApportionedLine, type Apportionment, type Attribution, type Effect, type Pool, type PoolDialog, type PoolLine, type Settings } from './pool-commands';
import { JobLink, ShipmentLink, enc, latest, moneyColumn, reread, type FinReceipt } from './shared';

// 成本池页 (验收标准_阶段11_界面.md 二十二 13 to 16): what FIN says is left to do on a consolidation's pool, its cost lines
// with their versions, who bears each line now, the previews with what submitting them would change, the apportionments,
// and the closings. Every amount is FIN's.

const f = zhCN.finance;
const o = zhCN.finance.pools;
type Pending = components['schemas']['fin.PoolPendingItem'];
type Preview = components['schemas']['fin.PoolPreview'];
type Version = components['schemas']['fin.PoolCostVersion'];

export const poolQuery = (id: string) => ({
  queryKey: ['fin-pool', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Pool>(`/v1/fin/pools/${enc(id)}`, signal),
});

/** What may be done with a line of an open pool: not once it is matched final or released (FIN's rules, which decide). An
 * air consolidation's line of a load unit or of the loose cargo, apportioned once, may need two people to release. */
export function poolLineSteps(pool: Pool, l: PoolLine): { revise: boolean; release: boolean; ask: boolean } {
  const live = pool.state === 'OPEN' && l.status !== 'MATCHED' && l.status !== 'RELEASED';
  return { revise: live, release: live, ask: live && pool.mode === 'AIR' && scopeOf(l) !== '' && !!inForce(pool, l.line_no ?? 0) };
}

/** Whether FIN lets a person divide a pool in one step, by its legal entity's setting F4. */
export function oneStepAllowed(s?: Settings): boolean {
  return (s?.items ?? []).some((x) => x.key === 'fin.F4' && x.value === 'ONE_STEP_WITHOUT_OPENED_OR_LEFT');
}

/** The lines a new preview starts with: those that cost something. */
export function linesToDivide(pool: Pool): number[] {
  return (pool.lines ?? []).filter((l) => (l.cost?.minor ?? 0) !== 0).map((l) => l.line_no ?? 0);
}

export function PoolPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const allowed = useCan();
  if (!allowed('fin:ReadProfit')) return <NoRight title={id} />;
  return <PoolDetail id={id} />;
}

/** What was just done, told on the tab it leads to: the shell mounts a page anew at every address. */
let carried: { id: string; text: string } | null = null;

function PoolDetail({ id }: { id: string }) {
  const search = useSearch({ strict: false }) as { tab?: string; preview?: string | number };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const me = useActor();
  const qc = useQueryClient();
  const q = useQuery(poolQuery(id));
  const [dialog, setDialog] = useState<PoolDialog>(null);
  const [notice, setNotice] = useState<string | null>(() => (carried?.id === id ? carried.text : null));
  useEffect(() => { carried = null; }, []);
  const entity = q.data?.data.legal_entity_id ?? '';
  const settings = useQuery({ ...settingsQuery(entity), enabled: !!entity && allowed('fin:ApportionConsolCostInOneStep') });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const open = x.state === 'OPEN';
  // what hangs on the pool (what is left to do, a preview's effect) moves with PHY and the invoices while the pool's own
  // revision stays: a dialog that asks to read again reads them too
  const reload = async () => {
    const [revision] = await Promise.all([reread(q.refetch), qc.refetchQueries({ type: 'active', predicate: ({ queryKey: k }) => k[0] === 'fin-pool' && (k[1] === id || k[1] === x.pool_id) && k.length > 2 }, { throwOnError: true })]);
    return revision;
  };
  const go = (tab: string, preview?: number) => void navigate({ to: '/pools/$id', params: { id }, search: { tab, ...(preview ? { preview } : {}) } as Record<string, unknown>, replace: true });
  const show = (d: PoolDialog) => () => { setNotice(null); setDialog(d); };
  const action = (label: string, perm: string, d: PoolDialog, when = true) =>
    when && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={show(d)}>{label}</Button> : null;
  const lines = x.lines ?? [];
  const requests = (x.release_requests ?? []).filter((r) => !r.confirmed_by);
  const apportion = [
    action(o.actions.preview, 'fin:PreviewConsolCostApportionment', { preview: linesToDivide(x) }, open && lines.length > 0),
    action(o.actions.oneStep, 'fin:ApportionConsolCostInOneStep', { preview: linesToDivide(x), oneStep: true }, open && lines.length > 0 && oneStepAllowed(settings.data?.data)),
  ];
  const told = notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{notice}</p>;
  const costs = () => (
    <>
      <PendingItems id={id} revision={x.revision ?? 0} mode={x.mode} open={open} />
      {requests.length > 0 && (
        <Section title={o.releaseRequests}>
          <ul className="flex flex-col gap-2">
            {requests.map((r) => (
              <li key={r.request_no} className="flex flex-wrap items-center gap-3">
                <span>{o.askedBy(r.line_no ?? 0, who(r.requested_by), r.reason ?? '')}</span>
                {open && r.requested_by !== me ? action(o.actions.confirmRelease, 'fin:ConfirmPoolAccrualRelease', { confirm: r.request_no ?? 0 }) : <span className="text-idpxyz-textMuted">{o.otherConfirms}</span>}
              </li>
            ))}
          </ul>
        </Section>
      )}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [o.cols.consolidation, <ConsolidationLink key="c" id={x.consolidation_id} />],
          [o.cols.legalEntity, x.legal_entity_id],
          [o.cols.mode, enums.name('fin.pool.mode', x.mode)],
          [f.jobs.functionalCurrency, x.functional_currency],
          [o.cols.opened, <span key="o">{who(x.opened_by)} · <DateTime at={x.opened_at} /></span>],
        ]} />
      </Section>
      <Section title={o.lines} actions={<>
        {action(o.actions.cost, 'fin:RecordConsolCost', 'cost', open)}
        {action(o.actions.rate, 'fin:RateConsolCostPool', 'rate', open && !lines.some((l) => l.source === 'RATED'))}
      </>}>
        {lines.length === 0 && <p role="status" className="text-idpxyz-textMuted">{o.noLines}</p>}
        <CostLines pool={x} onDialog={(d) => show(d)()} />
      </Section>
    </>
  );
  const shown = Number(search.preview) || 0;
  const divided = () => (
    <>
      <Section title={o.current}>
        <CurrentShares pool={x} />
      </Section>
      <Section title={o.previews}>
        <Previews pool={x} shown={shown} onShow={(no) => go('shares', no)} />
      </Section>
      {shown > 0 && (x.previews ?? []).some((v) => v.preview_no === shown) && (
        <EffectPanel pool={x} no={shown} submit={open && allowed('fin:SubmitConsolCostApportionment') ? show({ submit: shown }) : undefined} />
      )}
      <Section title={o.apportionments}>
        <Apportionments pool={x} />
      </Section>
    </>
  );
  const tabs = [
    { id: 'costs', label: o.tabs.costs, content: costs },
    { id: 'shares', label: o.tabs.shares, content: divided },
    { id: 'profit', label: o.tabs.profit, content: () => <ConsolProfitPanel consolidation={x.consolidation_id ?? ''} /> },
    { id: 'history', label: f.jobs.tabs.history, content: () => <History pool={x} /> },
  ].map((t) => ({ ...t, content: () => <>{told}{t.content()}</> }));
  return (
    <>
      <DetailPage back={{ to: '/pools', label: o.title }} title={x.pool_id ?? id} subtitle={zhCN.withNote(x.consolidation_id ?? '', enums.name('fin.pool.mode', x.mode))}
        status={<><Tag tone={poolTone(x.state)}>{enums.name('fin.pool.state', x.state)}</Tag>{x.in_work && <Tag tone="warning">{o.inWork((x.work_units ?? []).map((w) => w.unit_no).join(zhCN.sep))}</Tag>}</>}
        actions={[
          ...apportion,
          action(o.actions.close, 'fin:CloseConsolCostPool', 'close', open),
          action(o.actions.reopen, 'fin:ReopenConsolCostPool', 'reopen', x.state === 'CLOSED'),
        ]}
        tabs={tabs} tab={tabs.some((t) => t.id === search.tab) ? search.tab : 'costs'} onTab={(t) => go(t)} />
      <PoolCommands key={JSON.stringify(dialog)} pool={x} revision={q.data.etag} dialog={dialog} close={() => setDialog(null)} reload={reload}
        done={(what, answer: Answer<unknown>) => {
          const version = (answer.data as FinReceipt).version ?? 0;
          setDialog(null);
          refreshFinance(qc);
          const text = what === 'preview' ? o.previewed(version) : what === 'rate' ? f.jobs.linesAdded(version) : (o.done[what as keyof typeof o.done] ?? zhCN.command.done);
          setNotice(text);
          const preview = what === 'preview' ? version : 0;
          if ((preview || what === 'submit' || what === 'oneStep') && !(search.tab === 'shares' && (Number(search.preview) || 0) === preview)) {
            carried = { id, text };
            go('shares', preview);
          }
        }} />
    </>
  );
}

// --- what is left to do ---

function PendingItems({ id, revision, mode, open }: { id: string; revision: number; mode?: string; open: boolean }) {
  const enums = useEnums();
  const q = useQuery({
    queryKey: ['fin-pool', id, 'pending', revision],
    queryFn: async ({ signal }) => (await getJSON<{ items?: Pending[] }>(`/v1/fin/pools/${enc(id)}/pending`, signal)).data.items ?? [],
  });
  return (
    <Section title={o.pending}>
      {q.isPending ? <LoadingState title={zhCN.states.loading} /> : q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : q.data.length === 0 ? <p role="status">{open ? o.nothingPending : o.nothingPendingClosed}</p> : (
        <DataTable<Pending> caption={o.pending} rows={q.data} rowKey={(p, i) => `${p.kind}-${p.line_no}-${p.shipment_id}-${p.unit_no}-${i}`}
          columns={[
            { id: 'kind', header: o.pendCols.kind, accessorFn: (p) => enums.name('fin.pool.pending', p.kind) },
            { id: 'where', header: o.pendCols.where, accessorFn: (p) => p.line_no ?? 0, sortFn: 'basic', cell: (c) => <PendingWhere p={c.row.original} mode={mode} /> },
            { id: 'amount', header: o.amount, enableSorting: false, accessorFn: () => '', cell: (c) => (c.row.original.amount?.currency ? <MinorMoney m={c.row.original.amount} /> : null) },
            { id: 'next', header: o.pendCols.next, enableSorting: false, accessorFn: () => '', cell: (c) => (
              <span className="flex flex-col"><span>{o.next[c.row.original.kind as keyof typeof o.next] ?? ''}</span>
                <details className="text-[13px] text-idpxyz-textMuted"><summary>{o.original}</summary>{c.row.original.message}</details></span>) },
            { id: 'actor', header: o.pendCols.actor, accessorFn: (p) => enums.name('fin.pool.actor', p.actor) },
          ]} />
      )}
    </Section>
  );
}

function PendingWhere({ p, mode }: { p: Pending; mode?: string }) {
  return (
    <span className="flex flex-wrap gap-x-2">
      {p.line_no ? <span>{f.payables.lineNo(p.line_no)}</span> : null}
      {p.shipment_id ? <ShipmentLink id={p.shipment_id} /> : null}
      {p.unit_no ? <span>{scopeText({ load_unit_no: p.unit_no }, mode)}</span> : null}
    </span>
  );
}

// --- the cost lines ---

function CostLines({ pool, onDialog }: { pool: Pool; onDialog: (d: PoolDialog) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const [shown, setShown] = useState<number | null>(null);
  const line = (pool.lines ?? []).find((l) => l.line_no === shown);
  const columns: Column<PoolLine>[] = [
    { id: 'no', header: f.jobs.lineCols.no, accessorFn: (l) => l.line_no ?? 0, sortFn: 'basic' },
    { id: 'code', header: f.jobs.lineCols.code, accessorFn: (l) => l.charge_code ?? '', cell: (c) => <span className="flex flex-col"><span>{c.row.original.charge_code}</span>{c.row.original.description && <span className="text-[13px] text-idpxyz-textMuted">{c.row.original.description}</span>}</span> },
    { id: 'scope', header: o.scope, accessorFn: (l) => scopeText(l, pool.mode) },
    { id: 'creditor', header: f.jobs.lineCols.creditor, accessorFn: (l) => latest(l.versions)?.creditor_party_id ?? '', cell: (c) => latest(c.row.original.versions)?.creditor_party_id || <span className="text-idpxyz-textMuted">{f.jobs.noCreditor}</span> },
    { id: 'ref', header: f.payables.lineRef, accessorFn: (l) => l.supplier_ref ?? '' },
    { id: 'cost', header: f.jobs.lineCols.cost, enableSorting: false, accessorFn: () => '', cell: (c) => (
      <span className="flex flex-col"><MinorMoney m={c.row.original.cost} />
        {c.row.original.cost?.currency !== pool.functional_currency && <span className="text-[13px] text-idpxyz-textMuted">{f.jobs.local} <MinorMoney m={c.row.original.cost_local} /></span>}</span>) },
    { id: 'matched', header: f.jobs.lineCols.matched, enableSorting: false, accessorFn: () => '', cell: (c) => (c.row.original.matched?.minor ? <MinorMoney m={c.row.original.matched} /> : null) },
    { id: 'status', header: o.cols.state, accessorFn: (l) => enums.name('fin.cost.status', l.status), cell: (c) => {
      const a = c.row.original.adjustment;
      return <span className="flex flex-col"><span>{enums.name('fin.cost.status', c.row.original.status)}</span>
        {a?.invoice_id && <span className="text-[13px] text-idpxyz-textMuted">{o.adjusted} <MinorMoney m={a.variance} /> · <InvoiceLink id={a.invoice_id} /></span>}</span>;
    } },
    { id: 'method', header: o.method, accessorFn: (l) => enums.name('fin.pool.method', l.method) },
    {
      id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
      cell: (c) => {
        const l = c.row.original;
        const no = l.line_no ?? 0;
        const may = poolLineSteps(pool, l);
        const button = (label: string, perm: string, d: PoolDialog) => (allowed(perm) ? <Button key={label} variant="outline" className="text-[13px]" onClick={() => onDialog(d)}>{label}</Button> : null);
        return (
          <div className="flex flex-wrap gap-1">
            <Button variant="outline" className="text-[13px]" aria-expanded={shown === no} onClick={() => setShown(shown === no ? null : no)}>{shown === no ? f.jobs.hideVersions : f.jobs.showVersions(no)}</Button>
            {may.revise && button(o.actions.revise, 'fin:ReviseConsolCost', { revise: no })}
            {may.release && button(f.jobs.actions.release, 'fin:ReleasePoolAccrual', { release: no })}
            {may.ask && button(o.actions.askRelease, 'fin:RequestPoolAccrualRelease', { release: no, ask: true })}
          </div>
        );
      },
    },
  ];
  return (
    <>
      <DataTable caption={o.lines} columns={columns} rows={pool.lines ?? []} rowKey={(l) => String(l.line_no)} />
      {line && <CostVersions line={line} mode={pool.mode} />}
    </>
  );
}

function CostVersions({ line, mode }: { line: PoolLine; mode?: string }) {
  const enums = useEnums();
  const title = f.jobs.versionsOf(line.line_no ?? 0, line.charge_code ?? '');
  return (
    <Section title={title}>
      <DataTable<Version> caption={title} rows={line.versions ?? []} rowKey={(v) => String(v.version)}
        columns={[
          { id: 'version', header: f.jobs.verCols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
          { id: 'party', header: f.jobs.lineCols.creditor, accessorFn: (v) => v.creditor_party_id ?? '' },
          { id: 'scope', header: o.scope, accessorFn: (v) => scopeText(v, mode) },
          moneyColumn('amount', f.jobs.verCols.amount, (v) => v.amount),
          moneyColumn('local', f.jobs.local, (v) => v.local),
          { id: 'status', header: f.jobs.verCols.status, accessorFn: (v) => enums.name('fin.cost.status', v.status) },
          { id: 'change', header: f.jobs.verCols.change, accessorFn: (v) => (v.change_type ? enums.name('fin.cost.change', v.change_type) : '') },
          { id: 'reason', header: zhCN.reason.label, accessorFn: (v) => v.reason ?? '' },
          { id: 'voucher', header: o.voucher, accessorFn: (v) => v.credit_voucher ?? '' },
          { id: 'at', header: f.jobs.verCols.at, accessorFn: (v) => v.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
        ]} />
    </Section>
  );
}

// --- who bears what ---

type Digits = (currency: string) => number | undefined;
const noDigits: Digits = () => undefined;
const quantityUnits = o.quantity as Record<string, string>;
/** The decimals between FIN's whole units (grams, cubic centimetres, thousandths of a freight tonne, tenths of a TEU) and the unit people read. */
const unitDecimals: Record<string, number> = { GRM: 3, CMQ: 6, MWM: 3, DTE: 1 };

/** What a house was weighed by, as it was measured: "300 kg", never a bare number. */
export function quantityText(q: number | undefined, unit: string | undefined, functional = '', digits: Digits = noDigits): string {
  if (q === undefined || !unit) return '';
  if (unit === 'REV') return o.revenueQuantity(moneyText(q, functional, digits(functional)));
  const d = unitDecimals[unit] ?? 0;
  return `${(q / 10 ** d).toLocaleString('en-US', { maximumFractionDigits: d })} ${quantityUnits[unit] ?? unit}`;
}

interface Share { key: string; line: number; shipment: string; job?: string; what: string; quantity: string; amount?: { currency?: string; minor?: number }; local?: { currency?: string; minor?: number }; note: string }

/** One line's division as rows: the shares, what houses that left bear or cost the consolidation, and what is left. */
export function shareRows(no: number, l: ApportionedLine, name: (field: string, value?: string | null) => string, functional = '', digits: Digits = noDigits): Share[] {
  const rows: Share[] = (l.shares ?? []).map((s) => ({
    key: `${no}-s-${s.shipment_id}-${s.share_no}`, line: no, shipment: s.shipment_id ?? '', job: s.job_id, what: !s.not_used ? o.share : s.in_unit === false ? o.notInUnit : o.leftOut, quantity: quantityText(s.quantity, s.unit, functional, digits), amount: s.amount, local: s.local,
    note: s.left_to ? o.leftTo((s.left_to.to_units ?? []).join(zhCN.sep)) : '',
  }));
  const how = (a: Attribution) => [a.by_default ? o.byDefault : a.by_ratio ? o.byRatio : a.carried ? o.carried : '', a.voucher ? `${o.voucher} ${a.voucher}` : '', a.reason ?? ''].filter(Boolean).join(zhCN.sep);
  for (const a of l.attributions ?? []) {
    if (a.loss?.minor || !a.exception?.minor) rows.push({ key: `${no}-l-${a.shipment_id}`, line: no, shipment: a.shipment_id ?? '', job: a.job_id, what: o.loss, quantity: '', amount: a.loss, local: a.loss_local, note: how(a) });
    if (a.exception?.minor) rows.push({ key: `${no}-e-${a.shipment_id}`, line: no, shipment: a.shipment_id ?? '', what: `${o.exception} · ${name('fin.pool.party', a.party)}`, quantity: '', amount: a.exception, local: a.exception_local, note: [a.party_reference ?? '', how(a)].filter(Boolean).join(zhCN.sep) });
  }
  // kept on the consolidation: the cost less what the houses that left bear or cost it (V2.191's review, M4)
  const less = (m: Share['amount'], part: (a: Attribution) => number) => m && { currency: m.currency, minor: (l.attributions ?? []).reduce((t, a) => t - part(a), m.minor ?? 0) };
  if (l.method === 'RETAINED') rows.push({ key: `${no}-r`, line: no, shipment: '', what: o.retained, quantity: '', amount: less(l.amount, (a) => (a.loss?.minor ?? 0) + (a.exception?.minor ?? 0)),
    local: less(l.local, (a) => (a.loss_local?.minor ?? 0) + (a.exception_local?.minor ?? 0)), note: l.reason ?? '' });
  if (l.to_allocate?.minor) rows.push({ key: `${no}-t`, line: no, shipment: '', what: o.toAllocate, quantity: '', amount: l.to_allocate, local: l.to_allocate_local, note: '' });
  return rows;
}

function SharesTable({ caption, rows, functional }: { caption: string; rows: Share[]; functional?: string }) {
  const columns: Column<Share>[] = [
    { id: 'line', header: f.jobs.lineCols.no, accessorFn: (s) => s.line, sortFn: 'basic' },
    { id: 'shipment', header: f.jobs.cols.shipment, accessorFn: (s) => s.shipment, cell: (c) => <ShipmentLink id={c.row.original.shipment} /> },
    { id: 'job', header: f.jobs.cols.id, accessorFn: (s) => s.job ?? '', cell: (c) => <JobLink id={c.row.original.job} /> },
    { id: 'what', header: o.whoBears, accessorFn: (s) => s.what },
    { id: 'quantity', header: o.basis, enableSorting: false, accessorFn: (s) => s.quantity },
    moneyColumn('amount', o.amount, (s) => s.amount),
    { id: 'local', header: f.jobs.local, enableSorting: false, accessorFn: () => '', cell: (c) => (c.row.original.amount?.currency === functional ? null : <MinorMoney m={c.row.original.local} />) },
    { id: 'note', header: o.note2, accessorFn: (s) => s.note },
  ];
  return <DataTable caption={caption} columns={columns} rows={rows} rowKey={(s) => s.key} />;
}

function CurrentShares({ pool }: { pool: Pool }) {
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const lines = pool.lines ?? [];
  const rows = lines.flatMap((l) => { const now = inForce(pool, l.line_no ?? 0); return now ? shareRows(l.line_no ?? 0, now.line, enums.name, pool.functional_currency, digits) : []; });
  const not = lines.filter((l) => !inForce(pool, l.line_no ?? 0) && (l.cost?.minor ?? 0) !== 0);
  const former = [
    ...(pool.attributions ?? []).flatMap((a) => (a.former_shares ?? []).map((s) => ({ ...s, line: a.line_no ?? 0, how: o.leftWith }))),
    ...(pool.line_houses ?? []).flatMap((h) => (h.taken_back ?? []).map((s) => ({ ...s, line: h.line_no ?? 0, how: o.leftBefore }))),
  ];
  return (
    <>
      {not.length > 0 && <p role="status" className="text-amber-900">{o.notYet(not.map((l) => f.jobs.lineOf(l.line_no ?? 0, l.charge_code ?? '')).join(zhCN.sep))}</p>}
      {former.length > 0 && (
        <ul className="rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">
          {former.map((s) => <li key={`${s.line}-${s.shipment_id}`}>{o.houseOnLine(s.shipment_id ?? '', s.line)}{zhCN.colon}{s.how(enums.name('fin.pool.end', s.end))} <MinorMoney m={s.amount} />{o.toState}</li>)}
        </ul>
      )}
      {rows.length === 0 ? <p className="text-idpxyz-textMuted">{o.neverDivided}</p> : <SharesTable caption={o.current} rows={rows} functional={pool.functional_currency} />}
    </>
  );
}

function Previews({ pool, shown, onShow }: { pool: Pool; shown: number; onShow: (no: number) => void }) {
  const enums = useEnums();
  return (
    <DataTable<Preview> caption={o.previews} rows={[...(pool.previews ?? [])].reverse()} rowKey={(v) => String(v.preview_no)}
      columns={[
        { id: 'no', header: f.jobs.history.no, accessorFn: (v) => v.preview_no ?? 0, sortFn: 'basic' },
        { id: 'lines', header: o.lines, accessorFn: (v) => (v.lines ?? []).map((l) => l.line_no).join(zhCN.sep) },
        { id: 'stage', header: o.stage, accessorFn: (v) => enums.name('fin.pool.stage', v.stage) },
        { id: 'by', header: f.jobs.verCols.by, accessorFn: (v) => who(v.by) },
        { id: 'at', header: f.jobs.verCols.at, accessorFn: (v) => v.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
        { id: 'submitted', header: o.submittedAs, accessorFn: (v) => v.submitted_as ?? 0, sortFn: 'basic', cell: (c) => (c.row.original.submitted_as ? o.apportionmentNo(c.row.original.submitted_as) : <span className="text-idpxyz-textMuted">{o.notSubmitted}</span>) },
        { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => <Button variant="outline" className="text-[13px]" aria-pressed={shown === c.row.original.preview_no} onClick={() => onShow(c.row.original.preview_no ?? 0)}>{o.seeEffect(c.row.original.preview_no ?? 0)}</Button> },
      ]} />
  );
}

/** What submitting a preview would change, as FIN tells it, and whether it still may be submitted. */
function EffectPanel({ pool, no, submit }: { pool: Pool; no: number; submit?: () => void }) {
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const preview = (pool.previews ?? []).find((v) => v.preview_no === no);
  const q = useQuery(effectQuery(pool, no));
  const title = o.effectOf(no);
  if (q.isPending) return <Section title={title}><LoadingState title={zhCN.states.loading} /></Section>;
  if (q.isError) return <Section title={title}><ProblemView error={q.error} onRetry={() => void q.refetch()} /></Section>;
  const e = q.data.data;
  const says = effectSays(e);
  const broken = brokenLines(e);
  const uneven = o.notConserved(broken.join(zhCN.sep));
  type L = NonNullable<Effect['lines']>[number];
  type H = NonNullable<Effect['houses']>[number];
  type T = NonNullable<Effect['house_totals']>[number];
  type X = NonNullable<Effect['exceptions']>[number];
  type R = NonNullable<Effect['reasons']>[number];
  return (
    <Section title={title} actions={says.may && submit && <Button variant="default" className="text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={submit}>{o.actions.submit}</Button>}>
      {says.text !== uneven && <p role="status" className={says.may || e.submitted_as ? '' : 'text-amber-900'}>{says.text}</p>}
      {(e.changes ?? []).length > 0 && <details className="text-[13px] text-idpxyz-textMuted"><summary>{o.whatChanged}</summary><ul className="list-disc pl-6">{(e.changes ?? []).map((c) => <li key={c}>{c}</li>)}</ul></details>}
      {broken.length > 0 && <p role="alert" className="text-red-800">{uneven}</p>}
      <DataTable<L> caption={o.effectLines} rows={e.lines ?? []} rowKey={(l) => String(l.line_no)}
        columns={[
          { id: 'no', header: f.jobs.lineCols.no, accessorFn: (l) => l.line_no ?? 0, sortFn: 'basic' },
          { id: 'method', header: o.method, accessorFn: (l) => enums.name('fin.pool.method', l.method) },
          moneyColumn('cost', o.dividedCost, (l) => l.cost),
          { id: 'now', header: o.costNow, enableSorting: false, accessorFn: () => '', cell: (c) => <span><MinorMoney m={c.row.original.cost_now} />{c.row.original.cost_changed && <Tag tone="warning">{o.costChanged}</Tag>}</span> },
          moneyColumn('shares', o.share, (l) => l.shares), moneyColumn('losses', o.loss, (l) => l.losses), moneyColumn('exceptions', o.exception, (l) => l.exceptions),
          moneyColumn('retained', o.retained, (l) => l.retained), moneyColumn('left', o.toAllocate, (l) => l.to_allocate),
          { id: 'even', header: o.even, accessorFn: (l) => (l.conserved ? f.payables.yes : o.no) },
        ]} />
      <h3 className="text-[15px] font-medium mt-2">{o.houseTotals}</h3>
      <DataTable<T> caption={o.houseTotals} rows={e.house_totals ?? []} rowKey={(t) => `${t.shipment_id}-${t.job_id}`}
        columns={[
          { id: 'shipment', header: f.jobs.cols.shipment, accessorFn: (t) => t.shipment_id ?? '', cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
          { id: 'job', header: f.jobs.cols.id, accessorFn: (t) => t.job_id ?? '', cell: (c) => <JobLink id={c.row.original.job_id} /> },
          moneyColumn('profit', o.profitChange, (t) => t.profit_change),
        ]} />
      <h3 className="text-[15px] font-medium mt-2">{o.byHouse}</h3>
      <DataTable<H> caption={o.byHouse} rows={e.houses ?? []} rowKey={(h) => `${h.line_no}-${h.shipment_id}`}
        columns={[
          { id: 'line', header: f.jobs.lineCols.no, accessorFn: (h) => h.line_no ?? 0, sortFn: 'basic' },
          { id: 'shipment', header: f.jobs.cols.shipment, accessorFn: (h) => h.shipment_id ?? '', cell: (c) => <span><ShipmentLink id={c.row.original.shipment_id} />{c.row.original.former && <> <Tag tone="warning">{o.left}</Tag></>}</span> },
          { id: 'now', header: o.nowBears, enableSorting: false, accessorFn: () => '', cell: (c) => <Bears kind={c.row.original.now_kind} m={c.row.original.now} /> },
          { id: 'after', header: o.thenBears, enableSorting: false, accessorFn: () => '', cell: (c) => <Bears kind={c.row.original.preview_kind} m={c.row.original.preview} /> },
          moneyColumn('difference', o.difference, (h) => h.difference),
          moneyColumn('profit', o.profitChange, (h) => h.profit_change),
        ]} />
      {(e.exceptions ?? []).length > 0 && (
        <>
          <h3 className="text-[15px] font-medium mt-2">{o.exceptions}</h3>
          <DataTable<X> caption={o.exceptions} rows={e.exceptions ?? []} rowKey={(y) => `${y.line_no}-${y.party}`}
            columns={[
              { id: 'line', header: f.jobs.lineCols.no, accessorFn: (y) => y.line_no ?? 0, sortFn: 'basic' },
              { id: 'party', header: o.party, accessorFn: (y) => enums.name('fin.pool.party', y.party) },
              moneyColumn('before', o.nowBears, (y) => y.before), moneyColumn('after', o.thenBears, (y) => y.after),
            ]} />
        </>
      )}
      {(e.reasons ?? []).length > 0 && (
        <>
          <h3 className="text-[15px] font-medium mt-2">{o.whyChanged}</h3>
          <DataTable<R> caption={o.whyChanged} rows={e.reasons ?? []} rowKey={(r, i) => `${r.line_no}-${r.shipment_id}-${i}`}
            columns={[
              { id: 'line', header: f.jobs.lineCols.no, accessorFn: (r) => r.line_no ?? 0, sortFn: 'basic' },
              { id: 'shipment', header: f.jobs.cols.shipment, accessorFn: (r) => r.shipment_id ?? '', cell: (c) => <ShipmentLink id={c.row.original.shipment_id} /> },
              { id: 'end', header: o.howLeft, accessorFn: (r) => (r.end ? [enums.name('fin.pool.end', r.end), r.end_reason ?? '', r.transferred_to ? o.movedTo(r.transferred_to) : ''].filter(Boolean).join(zhCN.sep) : '') },
              { id: 'by', header: f.jobs.verCols.by, accessorFn: (r) => who(r.ended_by) },
              { id: 'stated', header: o.stated, accessorFn: (r) => (r.attributed ? [r.party ? enums.name('fin.pool.party', r.party) : '', r.party_reference ?? '', r.voucher ?? '', r.attribution_note ?? '', r.by_default ? o.byDefault : r.by_ratio ? o.byRatio : r.carried ? o.carried : ''].filter(Boolean).join(zhCN.sep) : '') },
            ]} />
        </>
      )}
      {preview && <details><summary className="text-[14px]">{o.previewShares}</summary><SharesTable caption={o.previewShares} rows={(preview.lines ?? []).flatMap((l) => shareRows(l.line_no ?? 0, l, enums.name, pool.functional_currency, digits))} functional={pool.functional_currency} /></details>}
    </Section>
  );
}

function Bears({ kind, m }: { kind?: string; m?: { currency?: string; minor?: number } }) {
  const enums = useEnums();
  if (!kind || kind === 'NONE') return <span className="text-idpxyz-textMuted">{enums.name('fin.pool.bearing', 'NONE')}</span>;
  return <span className="flex flex-col"><MinorMoney m={m} />{kind !== 'SHARE' && <span className="text-[13px] text-idpxyz-textMuted">{enums.name('fin.pool.bearing', kind)}</span>}</span>;
}

function Apportionments({ pool }: { pool: Pool }) {
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const [shown, setShown] = useState<number | null>(null);
  const one = (pool.apportionments ?? []).find((a) => a.apportionment_no === shown);
  return (
    <>
      <DataTable<Apportionment> caption={o.apportionments} rows={[...(pool.apportionments ?? [])].reverse()} rowKey={(a) => String(a.apportionment_no)}
        columns={[
          { id: 'no', header: f.jobs.history.no, accessorFn: (a) => a.apportionment_no ?? 0, sortFn: 'basic' },
          { id: 'preview', header: o.fromPreview, accessorFn: (a) => a.preview_no ?? 0, sortFn: 'basic', cell: (c) => (c.row.original.preview_no ? String(c.row.original.preview_no) : o.actions.oneStep) },
          { id: 'lines', header: o.lines, accessorFn: (a) => (a.lines ?? []).map((l) => l.line_no).join(zhCN.sep) },
          { id: 'stage', header: o.stage, accessorFn: (a) => enums.name('fin.pool.stage', a.stage) },
          { id: 'by', header: o.submitter, accessorFn: (a) => who(a.by) },
          { id: 'at', header: f.jobs.verCols.at, accessorFn: (a) => a.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
          { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => { const no = c.row.original.apportionment_no ?? 0; return <Button variant="outline" className="text-[13px]" aria-expanded={shown === no} onClick={() => setShown(shown === no ? null : no)}>{shown === no ? f.jobs.hideVersions : o.seeShares(no)}</Button>; } },
        ]} />
      {one && <SharesTable caption={o.sharesOf(one.apportionment_no ?? 0)} rows={(one.lines ?? []).flatMap((l) => shareRows(l.line_no ?? 0, l, enums.name, pool.functional_currency, digits))} functional={pool.functional_currency} />}
    </>
  );
}

// --- the record ---

function History({ pool }: { pool: Pool }) {
  return (
    <>
      <Section title={o.closures}>
        <DataTable caption={o.closures} rows={pool.closures ?? []} rowKey={(c) => String(c.closure_no)}
          columns={[
            { id: 'no', header: f.jobs.history.no, accessorFn: (c) => c.closure_no ?? 0, sortFn: 'basic' },
            { id: 'by', header: o.closedBy, accessorFn: (c) => who(c.closed_by) },
            { id: 'at', header: o.closedAt, accessorFn: (c) => c.closed_at ?? '', cell: (c) => <DateTime at={c.row.original.closed_at} /> },
            { id: 'reopenedBy', header: o.reopenedBy, accessorFn: (c) => who(c.reopened_by) },
            { id: 'reopenedAt', header: o.reopenedAt, accessorFn: (c) => c.reopened_at ?? '', cell: (c) => (c.row.original.reopened_by ? <DateTime at={c.row.original.reopened_at} /> : null) },
            { id: 'reason', header: o.reopenReason, accessorFn: (c) => c.reopen_reason ?? '' },
          ]} />
      </Section>
      <Section title={o.releaseRequests}>
        <DataTable caption={o.releaseRequests} rows={pool.release_requests ?? []} rowKey={(r) => String(r.request_no)}
          columns={[
            { id: 'no', header: f.jobs.history.no, accessorFn: (r) => r.request_no ?? 0, sortFn: 'basic' },
            { id: 'line', header: o.lines, accessorFn: (r) => r.line_no ?? 0, sortFn: 'basic' },
            { id: 'reason', header: zhCN.reason.label, accessorFn: (r) => r.reason ?? '' },
            { id: 'by', header: o.askedByCol, accessorFn: (r) => who(r.requested_by) },
            { id: 'at', header: f.jobs.verCols.at, accessorFn: (r) => r.requested_at ?? '', cell: (c) => <DateTime at={c.row.original.requested_at} /> },
            { id: 'confirmed', header: o.confirmedBy, accessorFn: (r) => who(r.confirmed_by) },
          ]} />
      </Section>
    </>
  );
}
