import { useMemo, useState, type ReactNode } from 'react';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { EvidenceField, SelectField, TextField, missing } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { LocationInput } from '../../components/LocationInput';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import {
  EntityField, EntityFilter, FilterForm, FilterSelect, FilterText, ListLayout, MinorMoney, PartyField, dayAfter, dayStart, lastDay, minorOf, today,
  useCurrencyDigits, useEntityFilter, useParties, usePaged, volumeOf, weightOf,
} from '../../components/Lists';
import { rateOf } from './rate-cards';
import { NewOrderDialog } from './orders';

// 报价 (验收标准_阶段11_界面.md 十二 5, F2 的前半; 四 13): the list, a new quote priced by the rate cards (first the lane
// and cargo are rated, then the quote is made of the rated SELL lines), and the page of one quote: its lines, the rate
// card versions that priced them, its approval and acceptance; the price approved, the quote accepted on evidence,
// expired, and an order recorded on it once accepted.

const q = zhCN.quotes;
const enc = encodeURIComponent;
type QuoteSummary = components['schemas']['rate.QuoteSummary'];

interface Money {
  currency: string;
  minor: number;
}
interface QuoteLine {
  charge_code: string;
  sell: Money;
  in_quote_currency: Money;
  discount: boolean;
  cost?: Money;
  source: string;
  snapshot_id?: string;
  basis: string;
  unit?: string;
  quantity?: number;
}
export interface QuoteView {
  quote_id: string;
  revision: number;
  kind: string;
  status: string;
  legal_entity_id: string;
  customer: { party_id: string; party_revision: number };
  recipient_role: string;
  currency: string;
  lines: QuoteLine[];
  terms: { incoterms_rule?: string; incoterms_version?: string; named_place?: string; service_level?: string };
  valid_from: string;
  valid_until: string;
  approval_reasons: string[];
  author: string;
  scope?: { mode: string; container_mode: string; origin: string; destination: string; cargo: { pieces: number; gross_grams: number; volume_cm3: number } };
  agreement?: { rate_card_id: string; version: number };
  sell_total?: Money;
  cost_total?: Money;
  margin?: Money;
  margin_bp?: number;
  margin_floor_bp?: number;
  approval?: { approved_by: string; approved_at: string; reason_ref: string; self_approved: boolean };
  acceptance?: { accepted_by: string; accepted_at: string; recorded_at: string; evidence_kind: string; evidence_ref: string };
  expired_at?: string;
}
interface SnapshotLine {
  line_no: number;
  side: string;
  charge_code: string;
  rate_card_id?: string;
  version?: number;
  entry_no?: number;
  amount?: Money;
  gap?: string;
}
interface Snapshot {
  snapshot_id: string;
  mode: string;
  container_mode: string;
  origin: string;
  destination: string;
  service_level: string;
  candidates: { side: string; rate_card_id: string; version: number; entry_no: number; taken: boolean; reason?: string }[];
  lines: SnapshotLine[];
}

/** An instant's date in China time (YYYY-MM-DD), for the CSV. */
function chinaDate(at?: string): string {
  return at ? new Date(Date.parse(at) + 8 * 3_600_000).toISOString().slice(0, 10) : '';
}

export function quoteTone(status?: string): 'neutral' | 'danger' | 'warning' | 'info' {
  return status === 'ACCEPTED' ? 'info' : status === 'AWAITING_APPROVAL' ? 'warning' : status === 'EXPIRED' ? 'danger' : 'neutral';
}

export interface QuotesSearch {
  status?: string;
  customer?: string;
  entity?: string;
  id?: string;
}

export function quotesParams(s: QuotesSearch, entity: string): Record<string, string> {
  return { status: s.status ?? '', customer_party_id: s.customer ?? '', legal_entity_id: entity, id_starts_with: (s.id ?? '').trim() };
}

const snapshotQuery = (id: string) => ({
  queryKey: ['rate-snapshot', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Snapshot>(`/v1/rate-snapshots/${enc(id)}`, signal),
  staleTime: Infinity, // a snapshot never changes
});

export function QuotesPage() {
  const search = useSearch({ strict: false }) as QuotesSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const customers = useParties('CUSTOMER');
  const [id, setId] = useState(search.id ?? '');
  const [step, setStep] = useState<null | 'rate' | { snapshot: string; customer: string; entity: string }>(null);
  const list = usePaged<QuoteSummary>('quotes', '/v1/quotes', quotesParams(search, entity.value));
  const set = (patch: Partial<QuotesSearch>) => void navigate({ to: '/quotes', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<QuoteSummary>[]>(
    () => [
      { id: 'id', header: q.cols.id, accessorFn: (r) => r.quote_id ?? '', cell: (c) => <Link to="/quotes/$id" params={{ id: c.row.original.quote_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.quote_id}</Link> },
      { id: 'customer', header: q.cols.customer, accessorFn: (r) => r.customer_party_id ?? '' },
      { id: 'legalEntity', header: q.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'currency', header: q.cols.currency, accessorFn: (r) => r.currency ?? '' },
      { id: 'status', header: q.cols.status, accessorFn: (r) => enums.name('rate.quote.status', r.status), cell: (c) => <Tag tone={quoteTone(c.row.original.status)}>{enums.name('rate.quote.status', c.row.original.status)}</Tag> },
      { id: 'validity', header: q.cols.validity, accessorFn: (r) => r.valid_until ?? '', cell: (c) => <span><DateTime at={c.row.original.valid_from} dateOnly /> – <DateTime at={lastDay(c.row.original.valid_until)} dateOnly /></span> },
      { id: 'author', header: q.cols.author, accessorFn: (r) => who(r.author) },
      { id: 'created', header: q.cols.created, accessorFn: (r) => r.created_at ?? '', cell: (c) => <DateTime at={c.row.original.created_at} /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={q.title} state={list.q}
      filters={
        <FilterForm onApply={() => set({ id })}>
          <FilterText label={q.search} value={id} onChange={setId} />
          <FilterSelect label={q.cols.status} value={search.status ?? ''} onChange={(v) => set({ status: v })} options={enums.options('rate.quote.status')} />
          <FilterSelect label={q.cols.customer} value={search.customer ?? ''} onChange={(v) => set({ customer: v })} options={customers} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </FilterForm>
      }
      actions={allowed('rate:CreateQuote') && allowed('rate:EvaluateRates') && (
        <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setStep('rate')}>{q.newQuote}</Button>
      )}>
      <DataTable caption={q.title} columns={columns} rows={list.rows} rowKey={(r) => r.quote_id ?? ''} more={list.more} widthsKey="quotes"
        csv={{ name: `${q.title}.csv`, header: Object.values(q.cols), cells: (r) => [r.quote_id, r.customer_party_id, r.legal_entity_id, r.currency, enums.name('rate.quote.status', r.status), chinaDate(lastDay(r.valid_until)), r.author, r.created_at] }} />
      {step === 'rate' && <RateDialog onClose={() => setStep(null)} onRated={(snapshot, customer, entity) => setStep({ snapshot, customer, entity })} />}
      {step !== null && step !== 'rate' && <CreateQuoteDialog rated={step} onClose={() => setStep(null)} />}
    </ListLayout>
  );
}

/** A new snapshot's id: the client names it, so that sending it again records it once. */
function newSnapshotId(): string {
  return `RS-${Date.now().toString(36).toUpperCase()}-${Math.random().toString(36).slice(2, 6).toUpperCase()}`;
}

// step 1: rate the lane and cargo on the cards (POST /v1/rate-evaluations, a QUOTE_LINE snapshot)
function RateDialog({ onClose, onRated }: { onClose: () => void; onRated: (snapshot: string, customer: string, entity: string) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const current = useLegalEntity();
  const levels = useQuery({
    queryKey: ['service-levels'],
    queryFn: async ({ signal }) => (await getJSON<{ service_levels?: { code: string; name: string }[] }>('/v1/service-levels', signal)).data.service_levels ?? [],
    staleTime: Infinity,
  });
  const [snapshot] = useState(newSnapshotId);
  const [entity, setEntity] = useState(current);
  const [customer, setCustomer] = useState('');
  const [mode, setMode] = useState('AIR');
  const [container, setContainer] = useState('LOOSE');
  const [origin, setOrigin] = useState('');
  const [destination, setDestination] = useState('');
  const [level, setLevel] = useState('STANDARD');
  const [pieces, setPieces] = useState('');
  const [kg, setKg] = useState('');
  const [m3, setM3] = useState('');
  return (
    <CommandDialog open onOpenChange={(v) => !v && onClose()} title={q.rateTitle} description={q.rateNote} path="/v1/rate-evaluations" submitLabel={q.rate}
      body={() => {
        const m = missing([[zhCN.lists.legalEntity, entity], [q.fields.customer, customer], [q.fields.origin, origin], [q.fields.destination, destination], [q.fields.pieces, pieces], [q.fields.weight, kg]]);
        if (m) return m;
        if (!/^\d{1,9}$/.test(pieces.trim()) || Number(pieces) < 1) return zhCN.orders.packsWhole;
        const grams = weightOf(kg, 'GRM');
        if (typeof grams === 'string') return grams;
        const cm3 = volumeOf(m3, 'CMQ');
        if (typeof cm3 === 'string') return cm3;
        return {
          snapshot_id: snapshot, purpose: 'QUOTE_LINE', legal_entity_id: entity, sides: allowed('rate:ReadBuyRates') ? ['SELL', 'BUY'] : ['SELL'], customer_party_id: customer,
          mode, container_mode: container, origin: origin.trim().toUpperCase(), destination: destination.trim().toUpperCase(), service_level: level, commodity: 'GENERAL',
          cargo: { pieces: Number(pieces), gross_grams: grams.amount, volume_cm3: cm3?.amount ?? 0, documents: 1 },
        };
      }}
      onDone={() => onRated(snapshot, customer, entity)}>
      <EntityField value={entity} onChange={setEntity} />
      <PartyField label={q.fields.customer} role="CUSTOMER" value={customer} onChange={setCustomer} />
      <SelectField label={q.fields.mode} value={mode} onChange={(v) => { setMode(v); setContainer(v === 'SEA' ? 'LCL' : 'LOOSE'); }} options={enums.options('rate.mode')} />
      <SelectField label={q.fields.containerMode} value={container} onChange={setContainer} options={enums.options('rate.container_mode').filter((o) => (mode === 'SEA' ? o.value === 'LCL' : o.value === 'LOOSE'))} />
      <LocationInput label={q.fields.origin} value={origin} onChange={setOrigin} />
      <LocationInput label={q.fields.destination} value={destination} onChange={setDestination} />
      <SelectField label={q.fields.serviceLevel} value={level} onChange={setLevel} options={(levels.data ?? []).map((l) => ({ value: l.code, label: zhCN.withNote(l.name, l.code) }))} />
      <TextField label={q.fields.pieces} value={pieces} onChange={setPieces} required maxLength={9} />
      <TextField label={q.fields.weight} value={kg} onChange={setKg} required maxLength={16} />
      <TextField label={q.fields.volume} value={m3} onChange={setM3} maxLength={16} />
    </CommandDialog>
  );
}

// step 2: the quote made of the rated SELL lines (each RATED, at the rated sell; its cost the BUY line's when rated)
function CreateQuoteDialog({ rated, onClose }: { rated: { snapshot: string; customer: string; entity: string }; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const snap = useQuery(snapshotQuery(rated.snapshot));
  const sell = (snap.data?.data.lines ?? []).filter((l) => l.side === 'SELL');
  const priced = sell.filter((l) => !l.gap && l.amount);
  // a line whose cost the BUY side rated takes it; any other states its cost (RATE checks the margin on it)
  const bought = new Set((snap.data?.data.lines ?? []).filter((l) => l.side === 'BUY' && !l.gap).map((l) => l.charge_code));
  const [costs, setCosts] = useState<Record<string, string>>({});
  const currencies = Array.from(new Set(priced.map((l) => l.amount!.currency)));
  const [quoteId, setQuoteId] = useState('');
  const [currency, setCurrency] = useState('');
  const quoteCurrency = currency || currencies[0] || '';
  const [from, setFrom] = useState(today());
  const [until, setUntil] = useState('');
  const [rule, setRule] = useState('');
  const [edition, setEdition] = useState('2020');
  const [place, setPlace] = useState('');
  const [fx, setFx] = useState<Record<string, string>>({});
  const [fxSource, setFxSource] = useState('');
  const foreign = currencies.filter((c) => c !== quoteCurrency);
  return (
    <CommandDialog open onOpenChange={(v) => !v && onClose()} title={q.createTitle} description={q.createNote} path="/v1/quotes"
      body={() => {
        const m = missing([[q.fields.quoteId, quoteId], [q.fields.validFrom, from], [q.fields.validUntil, until]]);
        if (m) return m;
        if (priced.length === 0) return q.nothingRated;
        const vf = dayStart(from);
        const vu = dayAfter(until);
        if (!vf || !vu) return zhCN.command.notADate(q.fields.validUntil);
        const lines = [];
        for (const l of priced) {
          const cur = l.amount!.currency;
          if (bought.has(l.charge_code)) {
            lines.push({ charge_code: l.charge_code, source: 'RATED', snapshot_id: rated.snapshot, cost: { currency: cur, minor: 0 } });
            continue;
          }
          const d = digits(cur);
          if (d === undefined) return zhCN.lists.currencyUnknown(cur);
          const minor = minorOf(costs[l.charge_code] ?? '', d);
          if (minor === null) return q.costMissing(l.charge_code, cur);
          lines.push({ charge_code: l.charge_code, source: 'RATED', snapshot_id: rated.snapshot, cost: { currency: cur, minor } });
        }
        const rates = [];
        for (const c of foreign) {
          const r = rateOf(fx[c] ?? '', 6);
          if (!r || !fxSource.trim()) return q.fxMissing(c, quoteCurrency);
          // one unit of c is rate × 10^−scale units of the quote currency (RATE's ExchangeRate); the digits are ISO's,
          // never guessed (RATE refuses others), the rate's time the server's
          const fromDigits = digits(c);
          const quoteDigits = digits(quoteCurrency);
          if (fromDigits === undefined || quoteDigits === undefined) return zhCN.lists.currencyUnknown(fromDigits === undefined ? c : quoteCurrency);
          rates.push({ from: c, rate: r.rate, scale: 6 + r.rate_scale, from_digits: fromDigits, quote_digits: quoteDigits, source: fxSource.trim(), as_of: serverNow() });
        }
        return {
          quote_id: quoteId.trim(), kind: 'ONE_OFF', legal_entity_id: rated.entity, customer_party_id: rated.customer, currency: quoteCurrency,
          lines,
          ...(rates.length ? { exchange_rates: rates } : {}),
          terms: { service_level: snap.data?.data.service_level ?? '', ...(rule ? { incoterms_rule: rule, incoterms_version: edition, named_place: place.trim() } : {}) },
          valid_from: vf, valid_until: vu,
        };
      }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['quotes'] }); void navigate({ to: '/quotes/$id', params: { id: quoteId.trim() } }); }}>
      {snap.isPending ? <LoadingState title={zhCN.states.loading} /> : snap.isError ? <ProblemView error={snap.error} onRetry={() => void snap.refetch()} /> : (
        <>
          <p>{q.lane(snap.data.data.origin, snap.data.data.destination, enums.name('rate.mode', snap.data.data.mode), snap.data.data.service_level)}</p>
          <ul className="flex flex-col gap-1">
            {sell.map((l) => (
              <li key={l.line_no} className="flex gap-3">
                <span className="w-40">{l.charge_code}</span>
                {l.gap ? <span className="text-idpxyz-textMuted">{q.gap(l.gap)}</span> : <MinorMoney m={l.amount} />}
                {!l.gap && bought.has(l.charge_code) && <span className="text-idpxyz-textMuted">{q.costBought}</span>}
              </li>
            ))}
          </ul>
          {sell.some((l) => l.gap) && <p role="status">{q.gapsNote}</p>}
        </>
      )}
      {priced.filter((l) => !bought.has(l.charge_code)).map((l) => (
        <TextField key={l.charge_code} label={q.costLabel(l.charge_code, l.amount!.currency)} value={costs[l.charge_code] ?? ''} onChange={(v) => setCosts((c) => ({ ...c, [l.charge_code]: v }))} required maxLength={20} />
      ))}
      <TextField label={q.fields.quoteId} value={quoteId} onChange={setQuoteId} required maxLength={64} autoFocus />
      <SelectField label={q.fields.currency} value={quoteCurrency} onChange={setCurrency} options={currencies.map((c) => ({ value: c, label: c }))} />
      {foreign.map((c) => (
        <TextField key={c} label={q.fxLabel(c, quoteCurrency)} value={fx[c] ?? ''} onChange={(v) => setFx((x) => ({ ...x, [c]: v }))} required maxLength={20} />
      ))}
      {foreign.length > 0 && <TextField label={q.fields.fxSource} hint={q.fields.fxHint} value={fxSource} onChange={setFxSource} required maxLength={200} />}
      <TextField label={q.fields.validFrom} hint="YYYY-MM-DD" value={from} onChange={setFrom} required maxLength={10} />
      <TextField label={q.fields.validUntil} hint="YYYY-MM-DD" value={until} onChange={setUntil} required maxLength={10} />
      <SelectField label={zhCN.orders.fields.incotermsRule} value={rule} onChange={setRule} empty="" options={enums.options('com.incoterms.rule')} />
      {rule && <SelectField label={zhCN.orders.fields.incotermsVersion} value={edition} onChange={setEdition} options={enums.options('com.incoterms.edition')} />}
      {rule && <TextField label={zhCN.orders.fields.namedPlace} value={place} onChange={setPlace} required maxLength={200} />}
    </CommandDialog>
  );
}

// --- the page of one quote ---

type QuoteDialog = null | 'approve' | 'accept' | 'expire' | 'order';

export function QuotePage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const qc = useQueryClient();
  const quote = useQuery({ queryKey: ['quote', id], queryFn: ({ signal }) => getJSON<QuoteView>(`/v1/quotes/${enc(id)}`, signal) });
  const snapshots = Array.from(new Set((quote.data?.data.lines ?? []).map((l) => l.snapshot_id).filter((s): s is string => !!s)));
  const sources = useQueries({ queries: snapshots.map((s) => snapshotQuery(s)) });
  const [dialog, setDialog] = useState<QuoteDialog>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['quote', id] });
    void qc.invalidateQueries({ queryKey: ['quotes'] });
  };
  if (quote.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (quote.isError) return <div className="p-4"><ProblemView error={quote.error} onRetry={() => void quote.refetch()} /></div>;
  const x = quote.data.data;
  const action = (label: string, perm: string, d: QuoteDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  // the rate card version each rated line came from (四 13): its snapshot's SELL line of the same charge code
  const origin = (l: QuoteLine): string => {
    const s = sources[snapshots.indexOf(l.snapshot_id ?? '')]?.data?.data;
    const line = s?.lines.find((sl) => sl.side === 'SELL' && sl.charge_code === l.charge_code);
    return line?.rate_card_id ? q.cardVersion(line.rate_card_id, line.version ?? 0, line.entry_no ?? 0) : '';
  };
  const columns: Column<QuoteLine>[] = [
    { id: 'code', header: q.lineCols.code, accessorFn: (l) => l.charge_code },
    { id: 'sell', header: q.lineCols.sell, enableSorting: false, accessorFn: () => '', cell: (c) => <MinorMoney m={c.row.original.sell} /> },
    { id: 'inQuote', header: q.lineCols.inQuote, enableSorting: false, accessorFn: () => '', cell: (c) => <MinorMoney m={c.row.original.in_quote_currency} /> },
    ...(x.lines.some((l) => l.cost) ? [{ id: 'cost', header: q.lineCols.cost, enableSorting: false, accessorFn: () => '', cell: (c: { row: { original: QuoteLine } }) => <MinorMoney m={c.row.original.cost} /> } as Column<QuoteLine>] : []),
    { id: 'source', header: q.lineCols.source, accessorFn: (l) => q.sources[l.source as keyof typeof q.sources] ?? l.source },
    { id: 'card', header: q.lineCols.card, enableSorting: false, accessorFn: (l) => origin(l) },
  ];
  const overview = () => (
    <>
      {x.status === 'AWAITING_APPROVAL' && <p role="status" className="mb-3">{q.awaiting(x.approval_reasons.map((r) => q.reasons[r as keyof typeof q.reasons] ?? r).join(zhCN.sep))}</p>}
      <Section title={q.tabs.overview}>
        <Facts rows={[
          [q.facts.status, <Coded key="s" code={x.status} name={enums.name('rate.quote.status', x.status)} />],
          [q.facts.kind, enums.name('rate.quote.kind', x.kind || 'ONE_OFF')],
          [q.facts.customer, x.customer.party_id],
          [q.facts.legalEntity, x.legal_entity_id],
          [q.facts.validity, <span key="v"><DateTime at={x.valid_from} dateOnly /> – <DateTime at={lastDay(x.valid_until)} dateOnly /></span>],
          [q.facts.lane, x.scope ? q.lane(x.scope.origin, x.scope.destination, enums.name('rate.mode', x.scope.mode), x.terms.service_level ?? '') : <Unset />],
          [q.facts.terms, x.terms.incoterms_rule ? `${enums.name('com.incoterms.rule', x.terms.incoterms_rule)} ${x.terms.incoterms_version ?? ''} · ${x.terms.named_place ?? ''}` : <Unset />],
          [q.facts.sellTotal, <MinorMoney key="t" m={x.sell_total} />],
          ...(x.margin ? [[q.facts.margin, <span key="m"><MinorMoney m={x.margin} />{x.margin_bp !== undefined ? ` · ${(x.margin_bp / 100).toFixed(2)}%` : ''}</span>] as [string, ReactNode]] : []),
          [q.facts.author, who(x.author)],
          ...(x.approval ? [[q.facts.approval, `${who(x.approval.approved_by)} · ${x.approval.reason_ref}`] as [string, ReactNode]] : []),
          ...(x.acceptance ? [[q.facts.acceptance, <span key="a">{who(x.acceptance.accepted_by)} · {enums.name('rate.quote.evidence', x.acceptance.evidence_kind)} · {x.acceptance.evidence_ref} · <DateTime at={x.acceptance.accepted_at} /></span>] as [string, ReactNode]] : []),
          ...(x.expired_at ? [[q.facts.expired, <DateTime key="e" at={x.expired_at} />] as [string, ReactNode]] : []),
        ]} />
      </Section>
      <Section title={q.lines}>
        <DataTable caption={q.lines} columns={columns} rows={x.lines} rowKey={(l) => l.charge_code} />
      </Section>
      {x.agreement && <p>{q.agreement(x.agreement.rate_card_id, x.agreement.version)}</p>}
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/quotes', label: q.title }} title={x.quote_id} subtitle={zhCN.withNote(x.customer.party_id, x.legal_entity_id)}
        status={<Tag tone={quoteTone(x.status)}>{enums.name('rate.quote.status', x.status)}</Tag>}
        actions={[
          action(q.actions.approve, 'rate:ApproveQuotePrice', 'approve', x.status === 'AWAITING_APPROVAL' && x.author !== actor),
          action(q.actions.accept, 'rate:AcceptQuote', 'accept', x.status === 'PRICED'),
          action(q.actions.expire, 'rate:ExpireQuote', 'expire', x.status === 'PRICED' || x.status === 'AWAITING_APPROVAL'),
          action(q.actions.order, 'com:RecordCustomerOrder', 'order', x.status === 'ACCEPTED'),
        ]}
        tabs={[{ id: 'overview', label: q.tabs.overview, content: overview }]} />
      <QuoteCommands key={dialog ?? 'none'} quote={x} revision={quote.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

function QuoteCommands({ quote, revision, dialog, close, done }: { quote: QuoteView; revision: string | null; dialog: QuoteDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const [reasonRef, setReasonRef] = useState('');
  const [kind, setKind] = useState('SIGNED_DOCUMENT');
  const [evidence, setEvidence] = useState('');
  const common = { open: true, onOpenChange: (v: boolean) => { if (!v) close(); }, revision, onDone: done, onReload: done };
  const base = `/v1/quotes/${enc(quote.quote_id)}`;
  if (dialog === null) return null;
  if (dialog === 'order') return <NewOrderDialog onClose={close} quote={{ id: quote.quote_id, customer: quote.customer.party_id }} />;
  if (dialog === 'approve')
    return (
      <CommandDialog {...common} title={q.actions.approve} path={`${base}/approve-price`} body={() => missing([[q.fields.reasonRef, reasonRef]]) ?? { reason_ref: reasonRef.trim() }}>
        <p>{q.approveNote}</p>
        <TextField label={q.fields.reasonRef} hint={q.fields.reasonHint} value={reasonRef} onChange={setReasonRef} required maxLength={200} autoFocus />
      </CommandDialog>
    );
  if (dialog === 'accept')
    return (
      <CommandDialog {...common} title={q.actions.accept} path={`${base}/accept`} body={() => missing([[zhCN.evidence.label, evidence]]) ?? { evidence_kind: kind, evidence_ref: evidence.trim() }}>
        <SelectField label={q.fields.evidenceKind} value={kind} onChange={setKind} options={enums.options('rate.quote.evidence').filter((o) => o.value !== 'UNRECORDED')} />
        <EvidenceField value={evidence} onChange={setEvidence} />
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={q.actions.expire} path={`${base}/expire`} body={() => ({})}>
      <p>{q.expireNote}</p>
    </CommandDialog>
  );
}
