import { useState } from 'react';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useSearch } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { ApiError } from '../../api/problem';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField } from '../../components/Fields';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityFilter, FilterSelect, ListLayout, newId, useEntityFilter, useParties, usePaged } from '../../components/Lists';
import { withValue } from '../finance/shared';
import { CaseLink, ShipmentLink, caseTone, enc, link, refreshCustoms } from './shared';

// 报关案台 (验收标准_阶段11_界面.md 二十三 6) and the opening of a case (7): the tenant's customs cases with their status as the
// receipts make it, the views of what waits for somebody, and a case opened on a shipment with what its orders say.

const c = zhCN.customs;
const k = zhCN.customs.cases;
export type CaseRow = components['schemas']['cus.CustomsCaseSummary'];
export type Capability = components['schemas']['cus.FilingCapability'];
type CustomerOrder = components['schemas']['com.CustomerOrder'];
type OrderParties = components['schemas']['com.OrderParties'];

export interface CasesSearch {
  entity?: string;
  broker?: string;
  filer?: string;
  status?: string;
  show?: string; // CHECK, HELD or NOT_RELEASED; none: all
}

export function casesParams(s: CasesSearch, entity: string): Record<string, string> {
  return { status: s.status ?? '', filer: s.filer ?? '', broker_party_id: s.broker ?? '', legal_entity_id: entity,
    awaiting_check: s.show === 'CHECK' ? 'true' : '', held: s.show === 'HELD' ? 'true' : '', not_released: s.show === 'NOT_RELEASED' ? 'true' : '' };
}

export const casesCSVHeader = [k.cols.id, k.cols.shipment, k.cols.state, k.cols.held, k.cols.release, k.cols.filer, k.cols.level, k.cols.broker, k.cols.exporter, k.cols.receipts, k.cols.legalEntity, k.cols.opened];
export function casesCSVCells(x: CaseRow, name: (field: string, value?: string | null) => string): unknown[] {
  return [x.case_id, x.shipment_id, name('cus.case.status', x.status), x.held ? c.yes : '', name('cus.release.status', x.release_status), name('cus.case.filer', x.filer), x.level, x.broker_party_id, x.exporter_party_id,
    x.receipts_to_check ?? 0, x.legal_entity_id, x.opened_at];
}

/** The receipts of a case that wait: to check, and those whose numbers differ (counted apart by CUS). */
export function waiting(x: Pick<CaseRow, 'receipts_to_check' | 'receipts_not_matched'>): string[] {
  const differ = x.receipts_not_matched ?? 0;
  const check = x.receipts_to_check ?? 0;
  return [...(check > 0 ? [k.toCheck(check)] : []), ...(differ > 0 ? [k.notMatched(differ)] : [])];
}

export function CustomsCasesPage() {
  const search = useSearch({ strict: false }) as CasesSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const entity = useEntityFilter(search.entity);
  const brokers = useParties('CUSTOMS_BROKER');
  const list = usePaged<CaseRow>('cus-cases', '/v1/customs-case-summaries', casesParams(search, entity.value));
  const set = (patch: Partial<CasesSearch>) => void navigate({ to: '/customs-cases', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<CaseRow>[] = [
    { id: 'id', header: k.cols.id, accessorFn: (x) => x.case_id ?? '', cell: (x) => <CaseLink id={x.row.original.case_id} /> },
    { id: 'shipment', header: k.cols.shipment, accessorFn: (x) => x.shipment_id ?? '', cell: (x) => <ShipmentLink id={x.row.original.shipment_id} /> },
    { id: 'state', header: k.cols.state, accessorFn: (x) => enums.name('cus.case.status', x.status), cell: (x) => (
      <span className="flex flex-wrap gap-1">
        <Tag tone={caseTone(x.row.original.status)}>{enums.name('cus.case.status', x.row.original.status)}</Tag>
        {x.row.original.held && <Tag tone="danger">{k.heldTag}</Tag>}
      </span>) },
    { id: 'receipts', header: k.cols.receipts, accessorFn: (x) => x.receipts_to_check ?? 0, sortFn: 'basic', cell: (x) => <span className="flex flex-wrap gap-1">{waiting(x.row.original).map((w) => <Tag key={w} tone="warning">{w}</Tag>)}</span> },
    { id: 'release', header: k.cols.release, accessorFn: (x) => enums.name('cus.release.status', x.release_status) },
    { id: 'filer', header: k.cols.filer, accessorFn: (x) => enums.name('cus.case.filer', x.filer) },
    { id: 'broker', header: k.cols.broker, accessorFn: (x) => x.broker_party_id ?? '' },
    { id: 'exporter', header: k.cols.exporter, accessorFn: (x) => x.exporter_party_id ?? '' },
    { id: 'opened', header: k.cols.opened, accessorFn: (x) => x.opened_at ?? '', cell: (x) => <DateTime at={x.row.original.opened_at} /> },
  ];
  return (
    <ListLayout title={k.title} state={list.q}
      filters={
        <div className="flex flex-wrap items-end gap-2">
          <FilterSelect label={k.show} value={search.show ?? ''} onChange={(v) => set({ show: v })} any={k.all}
            options={[{ value: 'CHECK', label: k.awaitingCheck }, { value: 'HELD', label: k.held }, { value: 'NOT_RELEASED', label: k.notReleased }]} />
          <FilterSelect label={k.cols.state} value={search.status ?? ''} onChange={(v) => set({ status: v })} options={enums.options('cus.case.status')} />
          <FilterSelect label={k.cols.filer} value={search.filer ?? ''} onChange={(v) => set({ filer: v })} options={enums.options('cus.case.filer')} />
          <FilterSelect label={k.cols.broker} value={search.broker ?? ''} onChange={(v) => set({ broker: v })} options={withValue(brokers, search.broker)} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </div>
      }
      actions={<Link to="/filing-capabilities" className="min-h-11 px-4 inline-flex items-center text-[15px] text-idpxyz-accent underline">{c.capabilities.title}</Link>}>
      <p className="mb-2 text-[13px] text-idpxyz-textMuted">{k.note}</p>
      <DataTable caption={k.title} columns={columns} rows={list.rows} rowKey={(x) => x.case_id ?? ''} more={list.more} widthsKey="cus-cases"
        csv={{ name: `${k.title}.csv`, header: casesCSVHeader, cells: (x) => casesCSVCells(x, enums.name) }} />
    </ListLayout>
  );
}

// --- opening a case (7) ---

export const capabilityQuery = (entity: string, kind: 'EXPORT_DECLARATION' | 'HOUSE_MANIFEST') => ({
  queryKey: ['cus-capability', entity, kind],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Capability>(`/v1/filing-capabilities?legal_entity_id=${enc(entity)}&filing_kind=${kind}`, signal),
  enabled: !!entity,
});

/** A shipment's customs case that is not cancelled; none is null. */
export const caseOfQuery = (shipment: string) => ({
  queryKey: ['cus-case-of', shipment],
  queryFn: async ({ signal }: { signal: AbortSignal }) => {
    try {
      return (await getJSON<components['schemas']['cus.CustomsCase']>(`/v1/shipments/${enc(shipment)}/customs-case`, signal)).data;
    } catch (err) {
      if (err instanceof ApiError && err.problem.status === 404) return null;
      throw err;
    }
  },
});

/** What the shipment's orders say of the export: each order's arrangement and broker, and its shipper. */
export interface OrderSays {
  order: string;
  arrangement: string;
  broker: string;
  shipper: string;
}

export interface Opening {
  /** why no case is opened as it is; none: it may be */
  stop?: string;
  arrangement: string; // '' when the orders do not say
  broker: string;
  exporter: string; // '' when the orders do not agree: chosen
  exporters: string[];
}

/** What a case takes from the orders: who files, the broker, the exporter; the orders disagreeing on who files or on
 * the broker stop it, on the shipper only leave the exporter to choose (CUS's rules, which decide). */
export function openingOf(orders: readonly OrderSays[]): Opening {
  const distinct = (of: (o: OrderSays) => string) => [...new Set(orders.map(of).filter(Boolean))];
  const none = orders.find((o) => o.arrangement === 'NONE');
  const arrangements = distinct((o) => o.arrangement);
  const brokers = distinct((o) => (o.arrangement === 'BROKER' ? o.broker : ''));
  const exporters = distinct((o) => o.shipper);
  const out: Opening = { arrangement: arrangements.length === 1 ? arrangements[0]! : '', broker: brokers.length === 1 ? brokers[0]! : '', exporter: exporters.length === 1 ? exporters[0]! : '', exporters };
  if (arrangements.length > 1) out.stop = k.disagree(k.cols.filer, orders.map((o) => `${o.order} ${o.arrangement || '-'}`).join(zhCN.sep));
  else if (none) out.stop = k.noNeed(none.order);
  else if (brokers.length > 1) out.stop = k.disagree(k.cols.broker, orders.map((o) => `${o.order} ${o.broker || '-'}`).join(zhCN.sep));
  return out;
}

/** The brokers of a capability in force now. */
export function listedNow(cap?: Capability): string[] {
  return cap?.level_in_force === 'L1' ? (cap.brokers ?? []).filter((b) => b.in_force).map((b) => b.party_id ?? '') : [];
}

/** A case's body: only what the person chose; the orders give the rest. */
export function openBody(f: { id: string; shipment: string; filer: string; broker: string; exporter: string }, says: Opening): Record<string, unknown> | string {
  const filer = says.arrangement || f.filer;
  if (!filer) return zhCN.command.required(k.cols.filer);
  const broker = says.broker || f.broker;
  if (filer === 'BROKER' && !broker) return zhCN.command.required(k.chooseBroker);
  const exporter = f.exporter || says.exporter;
  if (!exporter) return zhCN.command.required(k.exporter);
  return { case_id: f.id, shipment_id: f.shipment, filer, ...(filer === 'BROKER' ? { broker_party_id: broker } : {}), exporter_party_id: exporter };
}

export function OpenCaseDialog({ shipment, entity, orders, onClose }: { shipment: string; entity: string; orders: string[]; onClose: () => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [f, setF] = useState({ id: newId('CC'), shipment, filer: '', broker: '', exporter: '' });
  const customers = useParties('CUSTOMER');
  const cap = useQuery(capabilityQuery(entity, 'EXPORT_DECLARATION'));
  const read = useQueries({ queries: orders.map((id) => ({
    queryKey: ['order', id, 'export'],
    queryFn: async ({ signal }: { signal: AbortSignal }): Promise<OrderSays> => {
      const [order, parties] = await Promise.all([getJSON<CustomerOrder>(`/v1/orders/${enc(id)}`, signal), getJSON<OrderParties>(`/v1/orders/${enc(id)}/parties`, signal)]);
      return { order: id, arrangement: order.data.export_customs?.arrangement ?? '', broker: order.data.export_customs?.broker_party_id ?? '',
        shipper: (parties.data.parties ?? []).find((p) => p.role === 'SHIPPER')?.party_id ?? '' };
    },
  })) });
  const failed = read.find((q) => q.isError);
  const pending = read.some((q) => q.isPending) || cap.isPending;
  const says = openingOf(read.flatMap((q) => (q.data ? [q.data] : [])));
  const filer = says.arrangement || f.filer;
  const listed = listedNow(cap.data?.data);
  const broker = says.broker || f.broker;
  const names = useParties('CUSTOMS_BROKER');
  const nameOf = (id: string) => names.find((p) => p.value === id)?.label ?? id;
  const ready = !pending && !failed && !says.stop;
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={k.open} description={k.openNote} path="/v1/customs-cases" subject={shipment}
      onReload={async () => { await Promise.all([...read.map((q) => q.refetch({ throwOnError: true })), cap.refetch({ throwOnError: true })]); return null; }}
      body={() => (pending ? k.readingOrders : failed ? k.ordersUnread : (says.stop ?? openBody(f, says)))}
      onDone={(_, sent) => { refreshCustoms(qc); void navigate({ to: '/customs-cases/$id', params: { id: String(sent.case_id) } }); }}>
      {pending && <p role="status">{k.readingOrders}</p>}
      {failed && <ProblemView error={failed.error} onRetry={() => void failed.refetch()} />}
      {!pending && says.stop && (
        <div role="alert" className="text-amber-900 flex flex-col gap-1">
          <span>{says.stop}</span>
          {allowed('com:Read') && <span>{orders.map((o) => <Link key={o} to="/orders/$id" params={{ id: o }} className={`${link} mr-3`}>{o}</Link>)}</span>}
        </div>
      )}
      {ready && (
        <>
          {says.arrangement
            ? <p>{k.fromOrder}{zhCN.colon}<strong>{enums.name('cus.case.filer', says.arrangement)}</strong></p>
            : <SelectField label={k.cols.filer} hint={k.undecided} value={f.filer} onChange={(v) => setF({ ...f, filer: v })} empty="" options={enums.options('cus.case.filer')} />}
          {filer === 'BROKER' && (says.broker
            ? <p>{k.brokerOnOrder}{zhCN.colon}<strong>{nameOf(says.broker)}</strong></p>
            : <SelectField label={k.chooseBroker} hint={k.brokerHint} value={f.broker} onChange={(v) => setF({ ...f, broker: v })} empty="" options={listed.map((id) => ({ value: id, label: nameOf(id) }))} />)}
          {filer === 'BROKER' && listed.length === 0 && <p role="alert" className="text-amber-900">{k.noBrokers}</p>}
          {filer === 'BROKER' && listed.length > 0 && !!broker && !listed.includes(broker) && <p role="alert" className="text-amber-900">{k.notListed(nameOf(broker))}</p>}
          <SelectField label={k.exporter} hint={k.exporterHint} value={f.exporter || says.exporter} onChange={(v) => setF({ ...f, exporter: v })} empty=""
            options={says.exporters.reduce((o, e) => withValue(o, e), customers)} />
        </>
      )}
    </CommandDialog>
  );
}
