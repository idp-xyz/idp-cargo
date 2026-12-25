import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { ApiError } from '../../api/problem';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { MinorMoney } from '../../components/Lists';
import { OpenPoolDialog, PoolLink, poolTone } from './pools';
import { JobLink, ShipmentLink, enc, moneyColumn } from './shared';

// 集拼利润 (验收标准_阶段11_界面.md 二十二 17): what a consolidation's pool costs, where every part of it is now, and what
// each house earns, as FIN tells it. The parts must come to the whole: the page says so when they do not.

const f = zhCN.finance;
const o = zhCN.finance.pools;
const c = zhCN.finance.consolProfit;
export type ConsolProfit = components['schemas']['fin.ConsolProfit'];
type House = components['schemas']['fin.HouseProfit'];

export const consolProfitQuery = (id: string) => ({
  queryKey: ['fin-consol-profit', id],
  queryFn: async ({ signal }: { signal: AbortSignal }) => {
    try {
      return (await getJSON<ConsolProfit>(`/v1/fin/consolidations/${enc(id)}/profit`, signal)).data;
    } catch (e) {
      if (e instanceof ApiError && e.problem.status === 404) return null; // no pool yet
      throw e;
    }
  },
  enabled: !!id,
});

/** What the parts of a pool's cost leave unexplained, in minor units: 0 when they come to all of it (FIN conserves:
 * apportioned, retained, losses, exceptions, to be allocated, former shares pending and not apportioned). */
export function unexplained(p: ConsolProfit): number {
  const m = (x?: { minor?: number }) => x?.minor ?? 0;
  return m(p.pooled) - m(p.apportioned) - m(p.retained) - m(p.losses) - m(p.exceptions) - m(p.to_allocated) - m(p.former_shares_pending) - m(p.unapportioned);
}

export function ConsolProfitPanel({ consolidation, live = false }: { consolidation: string; live?: boolean }) {
  const enums = useEnums();
  const allowed = useCan();
  const q = useQuery(consolProfitQuery(consolidation));
  const [opening, setOpening] = useState(false);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.isError) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const p = q.data;
  if (!p)
    return (
      <Section title={o.title} actions={live && allowed('fin:OpenConsolCostPool') && <Button variant="outline" className="text-[14px]" onClick={() => setOpening(true)}>{o.open}</Button>}>
        <p role="status" className="text-idpxyz-textMuted">{o.none}</p>
        {opening && <OpenPoolDialog consolidation={consolidation} onClose={() => setOpening(false)} onReload={() => q.refetch({ throwOnError: true }).then(() => undefined)} />}
      </Section>
    );
  const off = unexplained(p);
  const included = p.profit_basis === 'INCLUDED_MARKED';
  return (
    <>
      <Section title={o.title}>
        <Facts rows={[
          [o.cols.id, <PoolLink key="p" id={p.pool_id} />],
          [o.cols.state, <Tag key="s" tone={poolTone(p.state)}>{enums.name('fin.pool.state', p.state)}</Tag>],
          [o.cols.legalEntity, p.legal_entity_id],
        ]} />
        {p.in_work && <p role="status" className="text-amber-900">{c.inWork}</p>}
      </Section>
      <Section title={c.cost}>
        {off !== 0 && <p role="alert" className="text-red-800">{c.notWhole} <MinorMoney m={{ currency: p.pooled?.currency, minor: off }} /></p>}
        <Facts rows={[
          [c.pooled, <strong key="t"><MinorMoney m={p.pooled} /></strong>],
          [c.matched, <MinorMoney key="m" m={p.matched} />],
          [c.apportioned, <MinorMoney key="a" m={p.apportioned} />],
          [o.retained, <MinorMoney key="r" m={p.retained} />],
          [c.losses, <MinorMoney key="l" m={p.losses} />],
          [o.exception, <span key="e"><MinorMoney m={p.exceptions} />{p.exceptions_pending?.minor ? <> {c.ofWhich} <MinorMoney m={p.exceptions_pending} /> {c.causePending}</> : null}</span>],
          [o.toAllocate, <MinorMoney key="d" m={p.to_allocated} />],
          [c.formerPending, <MinorMoney key="f" m={p.former_shares_pending} />],
          [c.unapportioned, <MinorMoney key="u" m={p.unapportioned} />],
        ]} />
        <p className="text-[13px] text-idpxyz-textMuted">{off === 0 ? c.whole : ''}</p>
      </Section>
      <Section title={c.houses}>
        {(p.houses ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{o.neverDivided}</p> : (
          <DataTable<House> caption={c.houses} rows={p.houses ?? []} rowKey={(h) => `${h.shipment_id}-${h.job_id}`}
            columns={[
              { id: 'shipment', header: f.jobs.cols.shipment, accessorFn: (h) => h.shipment_id ?? '', cell: (x) => <ShipmentLink id={x.row.original.shipment_id} /> },
              { id: 'job', header: f.jobs.cols.id, accessorFn: (h) => h.job_id ?? '', cell: (x) => <JobLink id={x.row.original.job_id} /> },
              moneyColumn('revenue', f.jobs.profit.revenue, (h) => h.revenue),
              moneyColumn('cost', f.jobs.profit.cost, (h) => h.cost),
              moneyColumn('pool', f.jobs.profit.pool, (h) => h.pool_cost),
              { id: 'profit', header: f.jobs.profit.profit, enableSorting: false, accessorFn: () => '', cell: (x) => <span className={(x.row.original.profit?.minor ?? 0) < 0 ? 'text-red-800' : ''}><MinorMoney m={x.row.original.profit} /></span> },
              { id: 'pending', header: c.pendingIn, enableSorting: false, accessorFn: () => '', cell: (x) => (x.row.original.pending_in_profit?.minor ? <MinorMoney m={x.row.original.pending_in_profit} /> : null) },
            ]} />
        )}
        <p className="text-[13px] text-idpxyz-textMuted">{included ? c.included : c.separate}</p>
      </Section>
    </>
  );
}
