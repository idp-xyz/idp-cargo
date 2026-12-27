import { useMemo, useState, type ReactNode } from 'react';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { serverNow } from '../../api/clock';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset, isSet, timeText } from '../../components/Values';
import {
  EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, PartyField, QtyView, dayAfter, dayStart, qtyText, useEntityFilter, useParties,
  usePaged, volumeOf, weightOf, type Qty,
} from '../../components/Lists';
import { ScreenNow } from '../compliance/now';
import { EraseOrderContacts } from '../privacy/due';
import { AccessLog, refreshPrivacy } from '../privacy/shared';

// 订单 (验收标准_阶段11_界面.md 十二 6, F2 的后半): the list, a new order on an accepted quote, and the page of one order:
// its lines, transport, parties and their locks, export customs, and its fulfilment allocations with the shipments
// that hold them. Every change is its own command at the order's revision (If-Match from GET /v1/orders/{order_id}).

const o = zhCN.orders;
type OrderSummary = components['schemas']['com.OrderSummary'];
type CustomerOrder = components['schemas']['com.CustomerOrder'];
type OrderLineView = components['schemas']['com.OrderLineView'];
type ObligationView = components['schemas']['com.ObligationView'];
type ReservationView = components['schemas']['com.ReservationView'];
type OrderParties = components['schemas']['com.OrderParties'];
type OrderPartyView = components['schemas']['com.OrderPartyView'];
type QuoteSummary = components['schemas']['rate.QuoteSummary'];
type PartyAddresses = components['schemas']['org.PartyAddresses'];
const enc = encodeURIComponent;

export function orderTone(status?: string): 'neutral' | 'danger' | 'warning' | 'info' {
  return status === 'ALLOCATED' ? 'info' : status === 'PARTIALLY_ALLOCATED' ? 'warning' : status === 'CANCELLED' ? 'danger' : 'neutral';
}

/** The search of the orders list as the address keeps it. */
export interface OrdersSearch {
  status?: string;
  customer?: string;
  entity?: string;
  id?: string;
  from?: string;
  until?: string;
}

/** The query of the orders list for a search and the legal entity it narrows by (十二 1, 9). */
export function ordersParams(s: OrdersSearch, entity: string): Record<string, string> {
  return {
    status: s.status ?? '',
    customer_party_id: s.customer ?? '',
    legal_entity_id: entity,
    id_starts_with: (s.id ?? '').trim(),
    recorded_from: dayStart(s.from ?? '') ?? '',
    recorded_until: dayAfter(s.until ?? '') ?? '',
  };
}

export function OrdersPage() {
  const search = useSearch({ strict: false }) as OrdersSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const customers = useParties('CUSTOMER');
  const [id, setId] = useState(search.id ?? '');
  const [from, setFrom] = useState(search.from ?? '');
  const [until, setUntil] = useState(search.until ?? '');
  const [creating, setCreating] = useState(false);
  const list = usePaged<OrderSummary>('orders', '/v1/orders', ordersParams(search, entity.value));
  const set = (patch: Partial<OrdersSearch>) => void navigate({ to: '/orders', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<OrderSummary>[]>(
    () => [
      { id: 'id', header: o.cols.id, accessorFn: (r) => r.order_id ?? '', cell: (c) => <Link to="/orders/$id" params={{ id: c.row.original.order_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.order_id}</Link> },
      { id: 'customer', header: o.cols.customer, accessorFn: (r) => r.customer_legal_name ?? '', cell: (c) => <span title={c.row.original.customer_party_id}>{c.row.original.customer_legal_name}</span> },
      { id: 'legalEntity', header: o.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'quote', header: o.cols.quote, accessorFn: (r) => r.quote_id ?? '', cell: (c) => <Link to="/quotes/$id" params={{ id: c.row.original.quote_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.quote_id}</Link> },
      { id: 'status', header: o.cols.status, accessorFn: (r) => enums.name('com.order.status', r.status), cell: (c) => <Tag tone={orderTone(c.row.original.status)}>{enums.name('com.order.status', c.row.original.status)}</Tag> },
      { id: 'recordedAt', header: o.cols.recordedAt, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
      { id: 'recordedBy', header: o.cols.recordedBy, accessorFn: (r) => who(r.recorded_by) },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={o.title} state={list.q}
      filters={
        <FilterForm onApply={() => set({ id, from, until })}>
          <FilterText label={o.search} value={id} onChange={setId} />
          <FilterSelect label={o.cols.status} value={search.status ?? ''} onChange={(v) => set({ status: v })} options={enums.options('com.order.status')} />
          <FilterSelect label={o.cols.customer} value={search.customer ?? ''} onChange={(v) => set({ customer: v })} options={customers} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterText label={o.recordedFrom} value={from} onChange={setFrom} type="date" />
          <FilterText label={o.recordedUntil} value={until} onChange={setUntil} type="date" />
        </FilterForm>
      }
      actions={allowed('com:RecordCustomerOrder') && (
        <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setCreating(true)}>{o.newOrder}</Button>
      )}>
      <DataTable caption={o.title} columns={columns} rows={list.rows} rowKey={(r) => r.order_id ?? ''} more={list.more} widthsKey="orders"
        csv={{ name: `${o.title}.csv`, header: Object.values(o.cols), cells: (r) => [r.order_id, r.customer_legal_name, r.legal_entity_id, r.quote_id, enums.name('com.order.status', r.status), r.recorded_at, r.recorded_by] }} />
      {creating && <NewOrderDialog onClose={() => setCreating(false)} />}
    </ListLayout>
  );
}

/** A new order (十二 6): on a quote the customer accepted, from the quote's page or chosen here among the legal entity's. */
export function NewOrderDialog({ onClose, quote }: { onClose: () => void; quote?: { id: string; customer: string } }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const entity = useLegalEntity();
  const accepted = useQuery({
    queryKey: ['quotes', 'ACCEPTED', entity, 'options'],
    queryFn: async ({ signal }) => (await getJSON<{ items?: QuoteSummary[] }>(`/v1/quotes?status=ACCEPTED&limit=200${entity ? `&legal_entity_id=${enc(entity)}` : ''}`, signal)).data.items ?? [],
    enabled: !quote,
  });
  const [orderId, setOrderId] = useState('');
  const [quoteId, setQuoteId] = useState(quote?.id ?? '');
  const [line, setLine] = useState<LineForm>(emptyLine);
  const [mode, setMode] = useState('');
  const [container, setContainer] = useState('');
  const [movement, setMovement] = useState('');
  const [edition, setEdition] = useState('2020');
  const [rule, setRule] = useState('');
  const [place, setPlace] = useState('');
  const customer = quote?.customer ?? accepted.data?.find((q) => q.quote_id === quoteId)?.customer_party_id ?? '';
  return (
    <CommandDialog open onOpenChange={(v) => !v && onClose()} title={o.newOrder} description={o.quoteNote} path="/v1/orders"
      body={() => {
        const m = missing([[o.fields.orderId, orderId], [o.fields.quote, quoteId]]);
        if (m) return m;
        const l = lineBody(line, 'KGM', 'DMQ');
        if (typeof l === 'string') return l;
        const transport = Object.fromEntries(Object.entries({ mode, container_mode: container, movement }).filter(([, v]) => v));
        return {
          order_id: orderId.trim(),
          quote_id: quoteId,
          customer_party_id: customer,
          lines: [l],
          ...(Object.keys(transport).length ? { transport } : {}),
          ...(rule ? { terms: { incoterms_version: edition, incoterms_rule: rule, named_place: place.trim() } } : {}),
        };
      }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['orders'] }); void navigate({ to: '/orders/$id', params: { id: orderId.trim() } }); }}>
      <TextField label={o.fields.orderId} value={orderId} onChange={setOrderId} required maxLength={64} autoFocus />
      {quote ? (
        <p>{o.fromQuote(quote.id, quote.customer)}</p>
      ) : (
        <SelectField label={o.fields.quote} value={quoteId} onChange={setQuoteId} empty="" hint={accepted.isSuccess && accepted.data.length === 0 ? o.noQuotes : undefined}
          options={(accepted.data ?? []).map((q) => ({ value: q.quote_id ?? '', label: zhCN.withNote(q.quote_id ?? '', q.customer_party_id ?? '') }))} />
      )}
      <LineFields value={line} onChange={setLine} />
      <SelectField label={o.fields.mode} value={mode} onChange={setMode} empty="" options={enums.options('transport.mode')} />
      <SelectField label={o.fields.containerMode} value={container} onChange={setContainer} empty="" options={enums.options('transport.container_mode')} />
      <SelectField label={o.fields.movement} value={movement} onChange={setMovement} empty="" options={enums.options('com.movement')} />
      <SelectField label={o.fields.incotermsRule} value={rule} onChange={setRule} empty="" hint={o.termsHint} options={enums.options('com.incoterms.rule')} />
      {rule && <SelectField label={o.fields.incotermsVersion} value={edition} onChange={setEdition} options={enums.options('com.incoterms.edition')} />}
      {rule && <TextField label={o.fields.namedPlace} value={place} onChange={setPlace} required maxLength={200} />}
    </CommandDialog>
  );
}

// --- a line's form: description, packs, package, weight in kg and volume in m³ in the units the order keeps ---

export interface LineForm {
  description: string;
  packs: string;
  packageType: string;
  weight: string;
  volume: string;
}
const emptyLine: LineForm = { description: '', packs: '', packageType: 'PK', weight: '', volume: '' };

function LineFields({ value, onChange }: { value: LineForm; onChange: (v: LineForm) => void }) {
  const set = (k: keyof LineForm) => (v: string) => onChange({ ...value, [k]: v });
  return (
    <>
      <TextField label={o.fields.description} value={value.description} onChange={set('description')} required maxLength={500} />
      <TextField label={o.fields.packs} value={value.packs} onChange={set('packs')} required maxLength={9} />
      <TextField label={o.fields.packageType} hint={o.fields.packageHint} value={value.packageType} onChange={set('packageType')} required maxLength={3} />
      <TextField label={o.fields.weight} value={value.weight} onChange={set('weight')} required maxLength={16} />
      <TextField label={o.fields.volume} value={value.volume} onChange={set('volume')} maxLength={16} />
    </>
  );
}

/** A whole number of packs, at least 1; null when it is not one. */
function packsOf(text: string): number | null {
  return /^\d{1,9}$/.test(text.trim()) && Number(text) > 0 ? Number(text) : null;
}

/** The line as COM takes it, its weight and volume in the given units; a message when a field is wrong. */
export function lineBody(line: LineForm, weightUnit: string, volumeUnit: string): Record<string, unknown> | string {
  const m = missing([[o.fields.description, line.description], [o.fields.packs, line.packs], [o.fields.packageType, line.packageType], [o.fields.weight, line.weight]]);
  if (m) return m;
  const packs = packsOf(line.packs);
  if (packs === null) return o.packsWhole;
  const weight = weightOf(line.weight, weightUnit);
  if (typeof weight === 'string') return weight;
  const volume = volumeOf(line.volume, volumeUnit);
  if (typeof volume === 'string') return volume;
  return { description: line.description.trim(), packs, package_type: line.packageType.trim().toUpperCase(), gross_weight: weight, ...(volume ? { volume } : {}) };
}

/** The units an order keeps: its first line's (KGM and DMQ for a new order). */
function unitsOf(order: CustomerOrder): { weight: string; volume: string } {
  const first = order.lines?.[0];
  return { weight: first?.gross_weight?.unit || 'KGM', volume: (order.lines ?? []).find((l) => l.volume?.unit)?.volume?.unit || 'DMQ' };
}

// --- the page of one order ---

export const orderQuery = (id: string) => ({
  queryKey: ['order', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<CustomerOrder>(`/v1/orders/${enc(id)}`, signal),
});

type OrderDialog =
  | null
  | 'addLine'
  | 'transport'
  | 'customs'
  | 'cancel'
  | 'close'
  | 'allocate'
  | 'setParty'
  | 'lock'
  | { amendLine: OrderLineView }
  | { amendObligation: ObligationView }
  | { revoke: ObligationView }
  | { reserve: ObligationView }
  | { release: string }
  | { createShipment: ReservationView }
  | { releaseReservation: ReservationView };

export function OrderPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const order = useQuery(orderQuery(id));
  const [dialog, setDialog] = useState<OrderDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['order', id] });
    void qc.invalidateQueries({ queryKey: ['orders'] });
  };
  if (order.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (order.isError) return <div className="p-4"><ProblemView error={order.error} onRetry={() => void order.refetch()} /></div>;
  const x = order.data.data;
  const open = x.status !== 'CANCELLED' && x.status !== 'CLOSED';
  const action = (label: string, perm: string, d: OrderDialog, show = true) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  const t = x.transport;
  const terms = x.terms;
  const overview = () => (
    <Section title={o.tabs.overview}>
      <Facts rows={[
        [o.facts.customer, <span key="c" title={x.customer_party_id}>{zhCN.withNote(x.customer_legal_name ?? '', x.customer_party_id ?? '')}</span>],
        [o.facts.legalEntity, x.legal_entity_id],
        [o.facts.quote, <Link key="q" to="/quotes/$id" params={{ id: x.quote_id ?? '' }} className="text-idpxyz-accent underline">{o.quoteAt(x.quote_id ?? '', x.quote_revision ?? 0)}</Link>],
        [o.facts.status, <Coded key="s" code={x.status} name={enums.name('com.order.status', x.status)} />],
        [o.facts.recorded, <span key="r">{who(x.recorded_by)} · <DateTime at={x.recorded_at} /></span>],
        [o.facts.terms, terms?.incoterms_rule ? `${enums.name('com.incoterms.rule', terms.incoterms_rule)} ${terms.incoterms_version ?? ''} · ${terms.named_place ?? ''}` : <Unset />],
        [o.facts.serviceLevel, terms?.service_level || <Unset />],
        [o.facts.transport, t?.mode ? [enums.name('transport.mode', t.mode), t.container_mode ? enums.name('transport.container_mode', t.container_mode) : '', t.movement ? enums.name('com.movement', t.movement) : ''].filter(Boolean).join(zhCN.sep) : <Unset />],
        [o.facts.customs, x.export_customs?.arrangement ? `${enums.name('com.customs', x.export_customs.arrangement)}${x.export_customs.broker_party_id ? ` · ${x.export_customs.broker_party_id}` : ''}` : <Unset />],
        ...(x.cancelled_at && !x.cancelled_at.startsWith('0001') ? [[o.facts.cancelled, <span key="x">{who(x.cancelled_by)} · <DateTime at={x.cancelled_at} /></span>] as [string, ReactNode]] : []),
        ...(x.closed_at && !x.closed_at.startsWith('0001') ? [[o.facts.closed, <span key="y">{who(x.closed_by)} · <DateTime at={x.closed_at} /></span>] as [string, ReactNode]] : []),
      ]} />
    </Section>
  );
  const tabs = [
    { id: 'overview', label: o.tabs.overview, content: overview },
    {
      id: 'lines', label: o.tabs.lines,
      content: () => (
        <Section title={o.tabs.lines} actions={action(o.actions.addLine, 'com:AddOrderLine', 'addLine', open)}>
          <LinesTable lines={x.lines ?? []} onAmend={open && allowed('com:AmendOrderLine') ? (l) => setDialog({ amendLine: l }) : undefined} />
        </Section>
      ),
    },
    { id: 'parties', label: o.tabs.parties, content: () => <PartiesPanel orderId={id} open={open} onDialog={setDialog} /> },
    {
      id: 'fulfilment', label: o.tabs.fulfilment,
      content: () => (
        <>
          <Section title={o.obligations} actions={action(o.actions.allocate, 'com:AllocateOrderToObligation', 'allocate', open)}>
            <ObligationsTable order={x} onDialog={setDialog} open={open} />
          </Section>
          <Section title={o.reservations}>
            <ReservationsTable reservations={x.reservations ?? []} onDialog={setDialog} />
          </Section>
        </>
      ),
    },
  ];
  return (
    <>
      <DetailPage back={{ to: '/orders', label: o.title }} title={x.order_id ?? id} subtitle={zhCN.withNote(x.customer_legal_name ?? '', x.legal_entity_id ?? '')}
        status={<Tag tone={orderTone(x.status)}>{enums.name('com.order.status', x.status)}</Tag>}
        actions={[
          action(o.actions.transport, 'com:ChangeOrderTransport', 'transport', open),
          action(o.actions.customs, 'com:SetOrderExportCustoms', 'customs', open),
          action(o.actions.close, 'com:CloseCustomerOrder', 'close', open),
          action(o.actions.cancel, 'com:CancelCustomerOrder', 'cancel', open),
          open ? <ScreenNow key="screen" kind="order" id={id} /> : null, // V2.196
        ]}
        tabs={tabs} initialTab={search.tab} />
      <OrderCommands key={JSON.stringify(dialog)} order={x} revision={order.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

function LinesTable({ lines, onAmend }: { lines: OrderLineView[]; onAmend?: (l: OrderLineView) => void }) {
  const columns = useMemo<Column<OrderLineView>[]>(
    () => [
      { id: 'no', header: o.lineCols.no, accessorFn: (r) => r.line_no ?? 0, sortFn: 'basic' },
      { id: 'description', header: o.lineCols.description, accessorFn: (r) => r.description ?? '' },
      { id: 'packs', header: o.lineCols.packs, accessorFn: (r) => r.packs ?? 0, sortFn: 'basic', cell: (c) => `${c.row.original.packs ?? ''} ${c.row.original.package_type ?? ''}` },
      { id: 'weight', header: o.lineCols.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.gross_weight} /> },
      { id: 'volume', header: o.lineCols.volume, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.volume} /> },
      { id: 'version', header: o.lineCols.version, accessorFn: (r) => r.version ?? 0, sortFn: 'basic' },
      ...(onAmend ? [{ id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c: { row: { original: OrderLineView } }) => <Button variant="outline" className="text-[13px]" onClick={() => onAmend(c.row.original)}>{o.actions.amendLine}</Button> } as Column<OrderLineView>] : []),
    ],
    [onAmend],
  );
  return <DataTable caption={o.tabs.lines} columns={columns} rows={lines} rowKey={(r) => String(r.line_no)} />;
}

function ObligationsTable({ order, onDialog, open }: { order: CustomerOrder; onDialog: (d: OrderDialog) => void; open: boolean }) {
  const enums = useEnums();
  const allowed = useCan();
  const held = new Set((order.reservations ?? []).filter((r) => !r.released_at || r.released_at.startsWith('0001')).map((r) => r.obligation_id));
  const columns = useMemo<Column<ObligationView>[]>(
    () => [
      { id: 'id', header: o.obCols.id, accessorFn: (r) => r.obligation_id ?? '' },
      { id: 'line', header: o.obCols.line, accessorFn: (r) => r.line_no ?? 0, sortFn: 'basic' },
      { id: 'packs', header: o.obCols.packs, accessorFn: (r) => r.packs ?? 0, sortFn: 'basic' },
      { id: 'weight', header: o.obCols.weight, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.gross_weight} /> },
      { id: 'volume', header: o.obCols.volume, enableSorting: false, accessorFn: () => '', cell: (c) => <QtyView q={c.row.original.volume} /> },
      { id: 'status', header: o.obCols.status, accessorFn: (r) => enums.name('com.obligation.status', r.status) },
      { id: 'version', header: o.obCols.version, accessorFn: (r) => r.version ?? 0, sortFn: 'basic' },
      { id: 'allocated', header: o.obCols.allocated, accessorFn: (r) => r.allocated_at ?? '', cell: (c) => <span title={who(c.row.original.allocated_by)}><DateTime at={c.row.original.allocated_at} /></span> },
      {
        id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
        cell: (c) => {
          const ob = c.row.original;
          if (ob.status !== 'ACTIVE') return null;
          const free = !held.has(ob.obligation_id);
          return (
            <div className="flex gap-1">
              {free && open && allowed('com:AmendObligation') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ amendObligation: ob })}>{o.actions.amendObligation}</Button>}
              {free && open && allowed('com:RevokeObligation') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ revoke: ob })}>{o.actions.revoke}</Button>}
              {free && allowed('com:ReserveObligationForFulfillment') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ reserve: ob })}>{o.actions.reserve}</Button>}
            </div>
          );
        },
      },
    ],
    [enums.ready, order, open], // eslint-disable-line react-hooks/exhaustive-deps
  );
  // each allocation's latest version: an earlier one is history (a revocation or an amendment wrote the next), and its
  // operations would be refused
  const latest = useMemo(() => {
    const last = new Map<string, ObligationView>();
    for (const ob of order.obligations ?? []) if ((last.get(ob.obligation_id ?? '')?.version ?? 0) < (ob.version ?? 0)) last.set(ob.obligation_id ?? '', ob);
    return (order.obligations ?? []).filter((ob) => last.get(ob.obligation_id ?? '') === ob);
  }, [order.obligations]);
  return <DataTable caption={o.obligations} columns={columns} rows={latest} rowKey={(r) => `${r.obligation_id}-${r.version}`} />;
}

type Shipment = components['schemas']['ful.ShipmentPlanSnapshotV2'];

/** Where a live reservation's shipment stands: not made yet, planning the allocation, or no longer planning it
 * (cancelled, the allocation released): then COM's reservation is the order's to release (V2.181's review, M1). */
type HeldBy = 'unknown' | 'none' | 'plans' | 'gone';

function heldBy(r: ReservationView, shipment: { isPending: boolean; isError: boolean; error: unknown; data?: { data: Shipment } }): HeldBy {
  if (shipment.isPending) return 'unknown';
  if (shipment.isError) return (shipment.error as { problem?: { status?: number } }).problem?.status === 404 ? 'none' : 'unknown';
  const sh = shipment.data?.data;
  if (!sh || sh.status === 'CANCELLED') return 'gone';
  return (sh.parts ?? []).some((p) => p.obligation_id === r.obligation_id && p.obligation_version === r.obligation_version) ? 'plans' : 'gone';
}

const live = (r: ReservationView) => !r.released_at || r.released_at.startsWith('0001');

function ReservationsTable({ reservations, onDialog }: { reservations: ReservationView[]; onDialog: (d: OrderDialog) => void }) {
  const allowed = useCan();
  const ids = Array.from(new Set(reservations.filter(live).map((r) => r.shipment_id ?? '')));
  const shipments = useQueries({
    queries: ids.map((id) => ({
      queryKey: ['shipment', id],
      queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Shipment>(`/v1/shipments/${enc(id)}`, signal),
      enabled: allowed('ful:Read'),
      retry: false,
    })),
  });
  const state = (r: ReservationView): HeldBy => (live(r) && allowed('ful:Read') ? heldBy(r, shipments[ids.indexOf(r.shipment_id ?? '')] ?? { isPending: true, isError: false, error: null }) : 'unknown');
  const columns: Column<ReservationView>[] = [
    { id: 'obligation', header: o.resCols.obligation, accessorFn: (r) => r.obligation_id ?? '' },
    { id: 'version', header: o.resCols.version, accessorFn: (r) => r.obligation_version ?? 0, sortFn: 'basic' },
    { id: 'shipment', header: o.resCols.shipment, accessorFn: (r) => r.shipment_id ?? '', cell: (c) => <Link to="/shipments/$id" params={{ id: c.row.original.shipment_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.shipment_id}</Link> },
    { id: 'reserved', header: o.resCols.reserved, accessorFn: (r) => r.reserved_at ?? '', cell: (c) => <span title={who(c.row.original.reserved_by)}><DateTime at={c.row.original.reserved_at} /></span> },
    { id: 'released', header: o.resCols.released, accessorFn: (r) => r.released_at ?? '', cell: (c) => <DateTime at={c.row.original.released_at} /> },
    // rendered from the cell: the shipment reads change after the table first takes its rows
    { id: 'held', header: o.resCols.held, enableSorting: false, accessorFn: () => '', cell: (c) => o.heldBy[state(c.row.original)] },
    {
      id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
      cell: (c) => {
        const r = c.row.original;
        const st = state(r);
        return (
          <div className="flex gap-1">
            {st === 'none' && allowed('ful:CreateShipmentFromObligation') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ createShipment: r })}>{o.actions.createShipment}</Button>}
            {(st === 'none' || st === 'gone') && allowed('com:ReleaseObligationReservation') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ releaseReservation: r })}>{o.actions.releaseReservation}</Button>}
          </div>
        );
      },
    },
  ];
  return <DataTable caption={o.reservations} columns={columns} rows={reservations} rowKey={(r) => String(r.no)} />;
}

// the parties: the order's own read, with the frozen contacts only for whoever may read them and says why (十一 9)
function PartiesPanel({ orderId, open, onDialog }: { orderId: string; open: boolean; onDialog: (d: OrderDialog) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const [purpose, setPurpose] = useState('');
  const [shown, setShown] = useState('');
  const [asked, setAsked] = useState(0); // each 显示联系人 reads once, under a key of its own
  const [erasing, setErasing] = useState(false);
  // the parties as the order stands (refreshed with it); with their contacts only when the person asks, under a key of
  // its own, read once per asking: COM logs every read of contacts with its purpose (V2.181's review, M3; as V2.180's)
  const plain = useQuery({
    queryKey: ['order', orderId, 'parties'],
    queryFn: ({ signal }) => getJSON<OrderParties>(`/v1/orders/${enc(orderId)}/parties`, signal),
  });
  const withContacts = useQuery({
    queryKey: ['order-contacts', orderId, shown, asked],
    queryFn: ({ signal }) => getJSON<OrderParties>(`/v1/orders/${enc(orderId)}/parties?with_contacts=true&purpose=${enc(shown)}`, signal),
    enabled: shown !== '',
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  // the parties changed since the contacts were read (设当事人, a lock): the current parties, and the contacts asked again
  // (never re-read without the person: the recheck's R2)
  const stale = shown !== '' && withContacts.isSuccess && plain.isSuccess && withContacts.data.data.revision !== plain.data.data.revision;
  const parties = shown && !stale ? withContacts : plain;
  const columns = useMemo<Column<OrderPartyView>[]>(
    () => [
      { id: 'role', header: o.partyCols.role, accessorFn: (r) => enums.name('com.party.role', r.role) },
      { id: 'party', header: o.partyCols.party, accessorFn: (r) => r.legal_name ?? r.to_order ?? '', cell: (c) => (c.row.original.kind === 'TO_ORDER' ? <span>{c.row.original.to_order}</span> : <span title={c.row.original.party_id}>{zhCN.withNote(c.row.original.legal_name ?? '', c.row.original.party_id ?? '')}</span>) },
      { id: 'address', header: o.partyCols.address, enableSorting: false, accessorFn: () => '', cell: (c) => { const a = c.row.original.address?.address; return a ? [a.name, ...(a.lines ?? []), a.city, a.country_code].filter(Boolean).join(zhCN.sep) : <Unset />; } },
      { id: 'contact', header: o.partyCols.contact, enableSorting: false, accessorFn: () => '', cell: (c) => { const k = c.row.original.contact?.contact; return k ? [k.name, k.phone, k.email].filter(Boolean).join(zhCN.sep) : c.row.original.has_contact ? o.contactHidden : <Unset />; } },
      { id: 'setBy', header: o.partyCols.setBy, accessorFn: (r) => who(r.set_by), cell: (c) => <span title={c.row.original.reason}>{who(c.row.original.set_by)} · <DateTime at={c.row.original.set_at} dateOnly /></span> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  if (parties.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (parties.isError) return <ProblemView error={parties.error} onRetry={() => void parties.refetch()} />;
  const p = parties.data.data;
  const locks = p.locks ?? [];
  // the contacts of a closed order are kept for the customs, then erased by the privacy staff (V2.196)
  const mayErase = allowed('com:EraseOrderContacts');
  const due = p.contacts?.state === 'RESTRICTED' && isSet(p.contacts.retained_until) && Date.parse(p.contacts.retained_until) <= Date.parse(serverNow());
  return (
    <>
      <Section title={o.tabs.parties}
        actions={[
          open && allowed('com:SetOrderParty') ? <Button key="set" variant="outline" className="text-[14px]" onClick={() => onDialog('setParty')}>{o.actions.setParty}</Button> : null,
          open && allowed('com:LockOrderParties') ? <Button key="lock" variant="outline" className="text-[14px]" onClick={() => onDialog('lock')}>{o.actions.lock}</Button> : null,
        ]}>
        {locks.length > 0 && <p role="status" className="text-idpxyz-textMuted">{o.lockedBy(locks.map((k) => k.holder_id ?? '').join(zhCN.sep))}</p>}
        <DataTable caption={o.tabs.parties} columns={columns} rows={p.parties ?? []} rowKey={(r) => r.role ?? ''} />
        {allowed('com:ReadOrderContacts') && (
          <form className="flex items-end gap-2" onSubmit={(e) => { e.preventDefault(); qc.removeQueries({ queryKey: ['order-contacts', orderId] }); setShown(purpose); setAsked((n) => n + 1); }}>
            <FilterSelect label={o.fields.purpose} value={purpose} onChange={setPurpose} options={enums.options('access.purpose')} any="" />
            <Button type="submit" variant="outline" className="h-9 text-[14px]" disabled={!purpose}>{o.actions.showContacts}</Button>
            {shown && <Button type="button" variant="outline" className="h-9 text-[14px]" onClick={() => { setShown(''); qc.removeQueries({ queryKey: ['order-contacts', orderId] }); }}>{o.actions.hideContacts}</Button>}
            {stale && <span role="status" className="text-idpxyz-textMuted">{o.contactsStale}</span>}
          </form>
        )}
        {p.contacts?.state && (allowed('com:ReadOrderContacts') || mayErase) && (
          <div className="flex items-center gap-3">
            <span className="text-idpxyz-textMuted">{enums.name('com.contacts.state', p.contacts.state)}{p.contacts.state === 'RESTRICTED' && isSet(p.contacts.retained_until) && !due && <>{zhCN.colon}{zhCN.privacy.order.until(timeText(p.contacts.retained_until, true))}</>}</span>
            {mayErase && due && <Button variant="outline" className="text-[14px]" onClick={() => setErasing(true)}>{zhCN.privacy.order.erase}</Button>}
          </div>
        )}
        {erasing && <EraseOrderContacts orderId={orderId} onClose={() => setErasing(false)} onDone={() => { setErasing(false); qc.removeQueries({ queryKey: ['order-contacts', orderId] }); setShown(''); void qc.invalidateQueries({ queryKey: ['order', orderId] }); refreshPrivacy(qc); }} />}
      </Section>
      {locks.length > 0 && (
        <Section title={o.locks}>
          <ul className="flex flex-col gap-1">
            {locks.map((k) => (
              <li key={k.holder_id} className="flex items-center gap-3">
                <span>{k.holder_id}</span>
                <span className="text-idpxyz-textMuted">{who(k.locked_by)} · <DateTime at={k.locked_at} /></span>
                {allowed('com:ReleaseOrderPartyLock') && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ release: k.holder_id ?? '' })}>{o.actions.release}</Button>}
              </li>
            ))}
          </ul>
        </Section>
      )}
      <AccessLog kind="order" id={orderId} />
    </>
  );
}

interface Common {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  revision: string | null;
  onDone: () => void;
  onReload: () => void;
}

function OrderCommands({ order, revision, dialog, close, done }: { order: CustomerOrder; revision: string | null; dialog: OrderDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const qc = useQueryClient();
  const units = unitsOf(order);
  const base = `/v1/orders/${enc(order.order_id ?? '')}`;
  const [reason, setReason] = useState('');
  const [line, setLine] = useState<LineForm>(() => (typeof dialog === 'object' && dialog && 'amendLine' in dialog ? lineForm(dialog.amendLine) : emptyLine));
  const [mode, setMode] = useState(order.transport?.mode ?? '');
  const [container, setContainer] = useState(order.transport?.container_mode ?? '');
  const [movement, setMovement] = useState(order.transport?.movement ?? '');
  const [arrangement, setArrangement] = useState(order.export_customs?.arrangement || 'BROKER');
  const [broker, setBroker] = useState(order.export_customs?.broker_party_id ?? '');
  const [lineNo, setLineNo] = useState(String(order.lines?.[0]?.line_no ?? 1));
  const [obligationId, setObligationId] = useState('');
  const [packs, setPacks] = useState('');
  const [weight, setWeight] = useState('');
  const [volume, setVolume] = useState('');
  const [shipmentId, setShipmentId] = useState('');
  const [holder, setHolder] = useState('');
  const common: Common = { open: true, onOpenChange: (v: boolean) => { if (!v) { close(); setReason(''); } }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  const part = (lineUnits = units): Record<string, unknown> | string => {
    const p = packsOf(packs);
    if (p === null) return o.packsWhole;
    const w = weightOf(weight, lineUnits.weight);
    if (typeof w === 'string') return w;
    const v = volumeOf(volume, lineUnits.volume);
    if (typeof v === 'string') return v;
    return { packs: p, gross_weight: w, ...(v ? { volume: v } : {}) };
  };
  const partFields = (
    <>
      <TextField label={o.fields.packs} value={packs} onChange={setPacks} required maxLength={9} />
      <TextField label={o.fields.weight} value={weight} onChange={setWeight} required maxLength={16} />
      <TextField label={o.fields.volume} value={volume} onChange={setVolume} maxLength={16} />
    </>
  );
  if (dialog === 'addLine')
    return (
      <CommandDialog {...common} title={o.actions.addLine} path={`${base}/lines`}
        body={() => { const l = lineBody(line, units.weight, units.volume); return typeof l === 'string' ? l : (reasonProblem(reason) ?? { line: l, reason: reason.trim() }); }}>
        <LineFields value={line} onChange={setLine} />
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (typeof dialog === 'object' && 'amendLine' in dialog) {
    const d = dialog;
    const lu = { weight: d.amendLine.gross_weight?.unit || units.weight, volume: d.amendLine.volume?.unit || units.volume };
    return (
      <CommandDialog {...common} title={o.amendLineTitle(d.amendLine.line_no ?? 0)} path={`${base}/lines/${d.amendLine.line_no}/amend`}
        body={() => { const l = lineBody(line, lu.weight, lu.volume); return typeof l === 'string' ? l : (reasonProblem(reason) ?? { ...l, reason: reason.trim() }); }}>
        <LineFields value={line} onChange={setLine} />
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  }
  if (dialog === 'transport')
    return (
      <CommandDialog {...common} title={o.actions.transport} path={`${base}/transport`}
        body={() => missing([[o.fields.mode, mode]]) ?? reasonProblem(reason) ?? { transport: Object.fromEntries(Object.entries({ mode, container_mode: container, movement }).filter(([, v]) => v)), reason: reason.trim() }}>
        <SelectField label={o.fields.mode} value={mode} onChange={setMode} empty="" options={enums.options('transport.mode')} />
        <SelectField label={o.fields.containerMode} value={container} onChange={setContainer} empty="" options={enums.options('transport.container_mode')} />
        <SelectField label={o.fields.movement} value={movement} onChange={setMovement} empty="" options={enums.options('com.movement')} />
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (dialog === 'customs')
    return (
      <CommandDialog {...common} title={o.actions.customs} path={`${base}/export-customs`}
        body={() => (arrangement === 'BROKER' ? missing([[o.fields.broker, broker]]) : null) ?? reasonProblem(reason) ?? { arrangement, broker_party_id: arrangement === 'BROKER' ? broker : '', reason: reason.trim() }}>
        <SelectField label={o.fields.arrangement} value={arrangement} onChange={setArrangement} options={enums.options('com.customs')} />
        {arrangement === 'BROKER' && <PartyField label={o.fields.broker} role="CUSTOMS_BROKER" value={broker} onChange={setBroker} />}
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (dialog === 'cancel' || dialog === 'close')
    return (
      <CommandDialog {...common} title={dialog === 'cancel' ? o.actions.cancel : o.actions.close} path={`${base}/${dialog}`} body={() => ({})}
        submitLabel={dialog === 'cancel' ? o.actions.cancel : o.actions.close}>
        <p>{dialog === 'cancel' ? o.cancelNote : o.closeNote}</p>
      </CommandDialog>
    );
  if (dialog === 'allocate') {
    const chosen = order.lines?.find((l) => String(l.line_no) === lineNo);
    const lu = { weight: chosen?.gross_weight?.unit || units.weight, volume: chosen?.volume?.unit || units.volume };
    return (
      <CommandDialog {...common} title={o.actions.allocate} path={`${base}/obligations`}
        body={() => { const m = missing([[o.fields.obligationId, obligationId]]); if (m) return m; const p = part(lu); return typeof p === 'string' ? p : { line_no: Number(lineNo), obligation_id: obligationId.trim(), ...p }; }}>
        <SelectField label={o.fields.line} value={lineNo} onChange={setLineNo} options={(order.lines ?? []).map((l) => ({ value: String(l.line_no), label: o.lineLabel(l.line_no ?? 0, l.description ?? '', l.packs ?? 0) }))} />
        <TextField label={o.fields.obligationId} hint={o.fields.obligationHint} value={obligationId} onChange={setObligationId} required maxLength={64} />
        {partFields}
      </CommandDialog>
    );
  }
  if (typeof dialog === 'object' && 'amendObligation' in dialog) {
    const ob = dialog.amendObligation;
    const lu = { weight: ob.gross_weight?.unit || units.weight, volume: ob.volume?.unit || units.volume };
    return (
      <CommandDialog {...common} title={`${o.actions.amendObligation} ${ob.obligation_id}`} description={o.amendObligationNote} path={`${base}/obligations/${enc(ob.obligation_id ?? '')}/amend`}
        body={() => { const m = missing([[o.fields.newObligationId, obligationId]]); if (m) return m; const p = part(lu); return typeof p === 'string' ? p : { new_obligation_id: obligationId.trim(), ...p }; }}>
        <TextField label={o.fields.newObligationId} value={obligationId} onChange={setObligationId} required maxLength={64} />
        {partFields}
      </CommandDialog>
    );
  }
  if (typeof dialog === 'object' && 'revoke' in dialog)
    return (
      <CommandDialog {...common} title={`${o.actions.revoke} ${dialog.revoke.obligation_id}`} path={`${base}/obligations/${enc(dialog.revoke.obligation_id ?? '')}/revoke`} body={() => ({})}>
        <p>{o.revokeNote}</p>
      </CommandDialog>
    );
  if (typeof dialog === 'object' && 'reserve' in dialog) {
    const ob = dialog.reserve;
    return (
      <CommandDialog {...common} revision={undefined} title={`${o.actions.reserve} ${ob.obligation_id}`} description={o.reserveNote} path={`/v1/obligations/${enc(ob.obligation_id ?? '')}/reservations`}
        body={() => missing([[o.fields.shipmentId, shipmentId]]) ?? { obligation_version: ob.version, shipment_id: shipmentId.trim() }}>
        <TextField label={o.fields.shipmentId} value={shipmentId} onChange={setShipmentId} required maxLength={64} autoFocus />
      </CommandDialog>
    );
  }
  if (typeof dialog === 'object' && 'createShipment' in dialog) {
    const r = dialog.createShipment;
    const ob = order.obligations?.find((b) => b.obligation_id === r.obligation_id && b.version === r.obligation_version);
    return (
      <CommandDialog {...common} revision={undefined} title={`${o.actions.createShipment} ${r.shipment_id}`} description={o.createShipmentNote} path="/v1/shipments"
        body={() => ({ shipment_id: r.shipment_id, obligation_id: r.obligation_id, obligation_version: r.obligation_version, packs: ob?.packs, gross_weight: ob?.gross_weight, ...(ob?.volume?.unit ? { volume: ob.volume } : {}) })}
        onDone={() => { done(); void qc.invalidateQueries({ queryKey: ['shipments'] }); void qc.invalidateQueries({ queryKey: ['shipment', r.shipment_id] }); }}>
        <p>{o.createShipmentWhat(r.obligation_id ?? '', ob?.packs ?? 0, qtyText(ob?.gross_weight as Qty | undefined))}</p>
      </CommandDialog>
    );
  }
  if (typeof dialog === 'object' && 'releaseReservation' in dialog) {
    const r = dialog.releaseReservation;
    return (
      <CommandDialog {...common} revision={undefined} title={`${o.actions.releaseReservation} ${r.obligation_id}`} path={`/v1/obligations/${enc(r.obligation_id ?? '')}/reservations/release`}
        body={() => ({ obligation_version: r.obligation_version, shipment_id: r.shipment_id })}
        onDone={() => { done(); void qc.invalidateQueries({ queryKey: ['shipment', r.shipment_id] }); }}>
        <p>{o.releaseReservationNote(r.obligation_id ?? '', r.shipment_id ?? '')}</p>
      </CommandDialog>
    );
  }
  if (typeof dialog === 'object' && 'release' in dialog)
    return (
      <CommandDialog {...common} title={`${o.actions.release} ${dialog.release}`} path={`${base}/party-locks/release`} body={() => ({ holder_id: dialog.release })}>
        <p>{o.releaseNote}</p>
      </CommandDialog>
    );
  if (dialog === 'lock')
    return (
      <CommandDialog {...common} title={o.actions.lock} description={o.lockNote} path={`${base}/party-locks`} body={() => missing([[o.fields.holder, holder]]) ?? { holder_id: holder.trim() }}>
        <TextField label={o.fields.holder} value={holder} onChange={setHolder} required maxLength={64} autoFocus />
      </CommandDialog>
    );
  if (dialog === 'setParty') return <SetPartyDialog order={order} common={common} reason={reason} setReason={setReason} />;
  return null;
}

function lineForm(l: OrderLineView): LineForm {
  return { description: l.description ?? '', packs: String(l.packs ?? ''), packageType: l.package_type ?? 'PK', weight: qtyText(l.gross_weight as Qty | undefined), volume: qtyText(l.volume as Qty | undefined) };
}

// a party of the order: an ORG party with the role (its address from its address book, else ORG's default), or, for the
// consignee, "to order"; the pickup and delivery addresses when the movement starts or ends at a door
function SetPartyDialog({ order, common, reason, setReason }: { order: CustomerOrder; common: Common; reason: string; setReason: (v: string) => void }) {
  const enums = useEnums();
  const [role, setRole] = useState('SHIPPER');
  const [kind, setKind] = useState('PARTY');
  const [party, setParty] = useState('');
  const [address, setAddress] = useState('');
  const [pickup, setPickup] = useState('');
  const [delivery, setDelivery] = useState('');
  const [toOrder, setToOrder] = useState('TO ORDER');
  const book = useQuery({
    queryKey: ['party', party, 'addresses'],
    queryFn: ({ signal }) => getJSON<PartyAddresses>(`/v1/parties/${enc(party)}/addresses`, signal),
    enabled: !!party && kind === 'PARTY',
  });
  const addresses = (book.data?.data.addresses ?? []).filter((a) => a.status === 'ACTIVE').map((a) => ({ value: a.address_id ?? '', label: zhCN.withNote(a.short_code ?? a.address_id ?? '', [a.city, a.country_code].filter(Boolean).join(' ')) }));
  const movement = order.transport?.movement ?? '';
  const atPickup = role === 'SHIPPER' && movement.startsWith('DOOR_');
  const atDelivery = role === 'CONSIGNEE' && movement.endsWith('_TO_DOOR');
  const choice = (id: string) => (id ? { address_id: id } : undefined);
  return (
    <CommandDialog {...common} title={o.actions.setParty} path={`/v1/orders/${enc(order.order_id ?? '')}/parties`}
      body={() => {
        if (kind === 'TO_ORDER') return missing([[o.fields.toOrder, toOrder]]) ?? reasonProblem(reason) ?? { party: { role, to_order: toOrder.trim() }, reason: reason.trim() };
        return missing([[o.fields.party, party]]) ?? reasonProblem(reason) ?? {
          party: { role, party_id: party, ...(address ? { address: { address_id: address } } : {}), ...(atPickup && pickup ? { pickup: choice(pickup) } : {}), ...(atDelivery && delivery ? { delivery: choice(delivery) } : {}) },
          reason: reason.trim(),
        };
      }}>
      <SelectField label={o.fields.role} value={role} onChange={(v) => { setRole(v); setParty(''); if (v !== 'CONSIGNEE') setKind('PARTY'); }} options={enums.options('com.party.role')} />
      {role === 'CONSIGNEE' && <SelectField label={o.fields.kind} value={kind} onChange={setKind} options={enums.options('com.party.kind')} />}
      {kind === 'TO_ORDER' ? (
        <TextField label={o.fields.toOrder} value={toOrder} onChange={setToOrder} required maxLength={200} />
      ) : (
        <>
          <PartyField label={o.fields.party} role={role === 'NOTIFY_PARTY' ? '' : role} value={party} onChange={(v) => { setParty(v); setAddress(''); setPickup(''); setDelivery(''); }} />
          <SelectField label={o.fields.address} value={address} onChange={setAddress} empty={o.fields.defaultAddress} options={addresses} />
          {atPickup && <SelectField label={o.fields.pickup} value={pickup} onChange={setPickup} empty="" options={addresses} />}
          {atDelivery && <SelectField label={o.fields.delivery} value={delivery} onChange={setDelivery} empty="" options={addresses} />}
        </>
      )}
      <ReasonField value={reason} onChange={setReason} />
    </CommandDialog>
  );
}
