import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { LocationInput } from '../../components/LocationInput';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { EntityField, EntityFilter, FilterSelect, ListLayout, PartyField, dayStart, majorText, today, useCurrencyDigits, useCurrencyOptions, useEntityFilter } from '../../components/Lists';
import type { ChargeCode } from '../master/charge-codes';

// 价卡 (验收标准_阶段11_界面.md 十二 5, F2 的前半): RATE's rate cards: the list, a new card, and the page of one card with
// its versions; a version's entries (lanes and their charge lines); a draft version, its entries filled, published
// (a tariff by another person who approves tariffs) and withdrawn. RATE's routes are hand-written: their bodies are
// the handlers' (legacy-commands.ts), their answers read here.

const r = zhCN.rateCards;
const enc = encodeURIComponent;

export interface VersionHeader {
  version: number;
  status: string;
  valid_from: string;
  valid_until?: string;
  currency?: string;
  source_ref?: string;
  filing_ref?: string;
  preparers: string[];
  published_by?: string;
  published_at?: string;
  approved_by?: string;
  self_approved: boolean;
  withdrawn_by?: string;
  withdrawn_at?: string;
  withdraw_reason?: string;
}
export interface RateCard {
  rate_card_id: string;
  side: string;
  scope: string;
  legal_entity_id: string;
  party_id?: string;
  name: string;
  created_by: string;
  created_at: string;
  revision: number;
  versions: VersionHeader[];
}
interface RateLine {
  charge_code: string;
  currency: string;
  calculator: string;
  unit?: string;
  rate: number;
  rate_scale: number;
  minimum: number;
  maximum: number;
  step: number;
  min_quantity: number;
  volume_factor: number;
  percent_bp: number;
  base_code?: string;
  call_for_pricing: boolean;
  breaks: { from: number; rate: number }[];
}
interface RateEntry {
  mode: string;
  container_mode: string;
  origin: string;
  destination: string;
  via?: string;
  carrier?: string;
  service_level: string;
  commodity: string;
  transit_days: number;
  frequency?: string;
  valid_from?: string;
  valid_until?: string;
  lines: RateLine[];
}
type EntryView = RateEntry & { no: number; edition?: string; lines: (RateLine & { no: number })[] };
interface VersionView extends VersionHeader {
  rate_card_id: string;
  entries: EntryView[];
}

/** The entries as PUT .../entries takes them: what GET answered, without the numbers RATE gives (no, edition). */
export function entriesInput(entries: EntryView[]): RateEntry[] {
  const without = <T extends object>(o: T, keys: string[]): T => Object.fromEntries(Object.entries(o).filter(([k]) => !keys.includes(k))) as T;
  return entries.map((e) => ({ ...without(e, ['no', 'edition', 'lines']), lines: e.lines.map((l) => without(l, ['no'])) }));
}

/** The latest version of a card. */
function latest(card: RateCard): VersionHeader | undefined {
  return [...card.versions].sort((a, b) => b.version - a.version)[0];
}

export function versionTone(status?: string): 'neutral' | 'danger' | 'warning' | 'info' {
  return status === 'PUBLISHED' ? 'info' : status === 'WITHDRAWN' ? 'danger' : 'neutral';
}

export function RateCardsPage() {
  const search = useSearch({ strict: false }) as { side?: string; scope?: string; entity?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const entity = useEntityFilter(search.entity);
  const [creating, setCreating] = useState(false);
  const qs = new URLSearchParams();
  if (search.side) qs.set('side', search.side);
  if (search.scope) qs.set('scope', search.scope);
  if (entity.value) qs.set('legal_entity_id', entity.value);
  const list = useQuery({
    queryKey: ['rate-cards', qs.toString()],
    queryFn: async ({ signal }) => (await getJSON<{ rate_cards?: RateCard[] }>(`/v1/rate-cards${qs.size ? `?${qs}` : ''}`, signal)).data.rate_cards ?? [],
  });
  const set = (patch: Record<string, string>) => void navigate({ to: '/rate-cards', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns = useMemo<Column<RateCard>[]>(
    () => [
      { id: 'id', header: r.cols.id, accessorFn: (c) => c.rate_card_id, cell: (c) => <Link to="/rate-cards/$id" params={{ id: c.row.original.rate_card_id }} className="text-idpxyz-accent underline">{c.row.original.rate_card_id}</Link> },
      { id: 'name', header: r.cols.name, accessorFn: (c) => c.name },
      { id: 'side', header: r.cols.side, accessorFn: (c) => enums.name('rate.card.side', c.side) },
      { id: 'scope', header: r.cols.scope, accessorFn: (c) => enums.name('rate.card.scope', c.scope) },
      { id: 'legalEntity', header: r.cols.legalEntity, accessorFn: (c) => c.legal_entity_id },
      { id: 'party', header: r.cols.party, accessorFn: (c) => c.party_id ?? '' },
      {
        id: 'latest', header: r.cols.latest, accessorFn: (c) => latest(c)?.version ?? 0, sortFn: 'basic',
        cell: (c) => { const v = latest(c.row.original); return v ? <Tag tone={versionTone(v.status)}>{r.versionOf(v.version, enums.name('rate.card.version_status', v.status))}</Tag> : <Unset />; },
      },
      { id: 'created', header: r.cols.created, accessorFn: (c) => c.created_at, cell: (c) => <DateTime at={c.row.original.created_at} dateOnly /> },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  const maySell = allowed('rate:MaintainSellRates');
  const mayBuy = allowed('rate:MaintainBuyRates');
  return (
    <ListLayout title={r.title} state={list}
      filters={
        <div className="flex flex-wrap items-end gap-2 text-[14px]">
          <FilterSelect label={r.cols.side} value={search.side ?? ''} onChange={(v) => set({ side: v })} options={enums.options('rate.card.side')} />
          <FilterSelect label={r.cols.scope} value={search.scope ?? ''} onChange={(v) => set({ scope: v })} options={enums.options('rate.card.scope')} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </div>
      }
      actions={(maySell || mayBuy) && (
        <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setCreating(true)}>{r.newCard}</Button>
      )}>
      <DataTable caption={r.title} columns={columns} rows={list.data ?? []} rowKey={(c) => c.rate_card_id} widthsKey="rate-cards"
        csv={{ name: `${r.title}.csv`, header: Object.values(r.cols), cells: (c) => [c.rate_card_id, c.name, c.side, c.scope, c.legal_entity_id, c.party_id, latest(c)?.version, c.created_at] }} />
      {creating && <NewCardDialog onClose={() => setCreating(false)} sides={[...(maySell ? ['SELL'] : []), ...(mayBuy ? ['BUY'] : [])]} />}
    </ListLayout>
  );
}

function NewCardDialog({ onClose, sides }: { onClose: () => void; sides: string[] }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const current = useLegalEntity();
  const [id, setId] = useState('');
  const [name, setName] = useState('');
  const [side, setSide] = useState(sides[0] ?? 'SELL');
  const [scope, setScope] = useState(side === 'BUY' ? 'SUPPLIER' : 'TARIFF');
  const [entity, setEntity] = useState(current);
  const [party, setParty] = useState('');
  const scopes = side === 'BUY' ? ['SUPPLIER'] : ['TARIFF', 'CUSTOMER'];
  return (
    <CommandDialog open onOpenChange={(v) => !v && onClose()} title={r.newCard} path="/v1/rate-cards"
      body={() => missing([[r.fields.id, id], [r.fields.name, name], [zhCN.lists.legalEntity, entity], ...(scope !== 'TARIFF' ? [[r.fields.party, party] as [string, string]] : [])]) ??
        { rate_card_id: id.trim(), side, scope, legal_entity_id: entity, party_id: scope === 'TARIFF' ? '' : party, name: name.trim() }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['rate-cards'] }); void navigate({ to: '/rate-cards/$id', params: { id: id.trim() } }); }}>
      <TextField label={r.fields.id} value={id} onChange={setId} required maxLength={64} autoFocus />
      <TextField label={r.fields.name} value={name} onChange={setName} required maxLength={200} />
      <SelectField label={r.cols.side} value={side} onChange={(v) => { setSide(v); setScope(v === 'BUY' ? 'SUPPLIER' : 'TARIFF'); setParty(''); }} options={enums.options('rate.card.side').filter((o) => sides.includes(o.value))} />
      <SelectField label={r.cols.scope} value={scope} onChange={(v) => { setScope(v); setParty(''); }} options={enums.options('rate.card.scope').filter((o) => scopes.includes(o.value))} />
      <EntityField value={entity} onChange={setEntity} />
      {scope === 'CUSTOMER' && <PartyField label={r.fields.party} role="CUSTOMER" value={party} onChange={setParty} />}
      {scope === 'SUPPLIER' && <PartyField label={r.fields.party} role="" value={party} onChange={setParty} />}
    </CommandDialog>
  );
}

// --- the page of one card ---

// an entry's change carries the revision of the version read that gave its entries (V2.181's review, M2)
type CardDialog =
  | null
  | 'draft'
  | { entry: VersionView; edit?: number; revision: string | null }
  | { removeEntry: VersionView; no: number; revision: string | null }
  | { publish: VersionHeader }
  | { withdraw: VersionHeader };

export function RateCardPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const card = useQuery({ queryKey: ['rate-card', id], queryFn: ({ signal }) => getJSON<RateCard>(`/v1/rate-cards/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<CardDialog>(null);
  const [shown, setShown] = useState<number | null>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['rate-card', id] });
    void qc.invalidateQueries({ queryKey: ['rate-cards'] });
  };
  if (card.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (card.isError) return <div className="p-4"><ProblemView error={card.error} onRetry={() => void card.refetch()} /></div>;
  const c = card.data.data;
  const maintain = allowed(c.side === 'BUY' ? 'rate:MaintainBuyRates' : 'rate:MaintainSellRates');
  const versions = [...c.versions].sort((a, b) => b.version - a.version);
  const open = shown ?? versions[0]?.version ?? null;
  const overview = () => (
    <>
      <Section title={r.tabs.overview}>
        <Facts rows={[
          [r.cols.side, enums.name('rate.card.side', c.side)],
          [r.cols.scope, enums.name('rate.card.scope', c.scope)],
          [r.cols.legalEntity, c.legal_entity_id],
          [r.cols.party, c.party_id || <Unset />],
          [r.cols.created, <span key="c">{who(c.created_by)} · <DateTime at={c.created_at} /></span>],
        ]} />
      </Section>
      <Section title={r.versions} actions={maintain ? <Button variant="outline" className="text-[14px]" onClick={() => setDialog('draft')}>{r.actions.draft}</Button> : null}>
        <DataTable caption={r.versions} rows={versions} rowKey={(v) => String(v.version)}
          columns={[
            { id: 'version', header: r.verCols.version, accessorFn: (v) => v.version, sortFn: 'basic', cell: (x) => <button type="button" className="text-idpxyz-accent underline" onClick={() => setShown(x.row.original.version)}>{r.versionN(x.row.original.version)}</button> },
            { id: 'status', header: r.verCols.status, accessorFn: (v) => enums.name('rate.card.version_status', v.status), cell: (x) => <Tag tone={versionTone(x.row.original.status)}>{enums.name('rate.card.version_status', x.row.original.status)}</Tag> },
            { id: 'valid', header: r.verCols.valid, accessorFn: (v) => v.valid_from, cell: (x) => <span><DateTime at={x.row.original.valid_from} dateOnly /> – {x.row.original.valid_until ? <DateTime at={x.row.original.valid_until} dateOnly /> : zhCN.values.openEnded}</span> },
            { id: 'currency', header: r.verCols.currency, accessorFn: (v) => v.currency ?? '' },
            { id: 'source', header: r.verCols.source, accessorFn: (v) => v.source_ref ?? '' },
            { id: 'published', header: r.verCols.published, accessorFn: (v) => v.published_at ?? '', cell: (x) => (x.row.original.published_by ? <span>{who(x.row.original.published_by)} · <DateTime at={x.row.original.published_at} /></span> : <Unset />) },
          ]} />
      </Section>
      {open !== null && <VersionSection card={c} version={open} maintain={maintain} onDialog={setDialog} />}
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/rate-cards', label: r.title }} title={c.name} subtitle={c.rate_card_id}
        status={<Tag tone="neutral">{enums.name('rate.card.side', c.side)}</Tag>} tabs={[{ id: 'overview', label: r.tabs.overview, content: overview }]} />
      <CardCommands key={JSON.stringify(dialog)} card={c} revision={card.data.etag} dialog={dialog} close={() => setDialog(null)}
        done={() => { refresh(); void qc.invalidateQueries({ queryKey: ['rate-card', id, 'version'] }); }} />
    </>
  );
}

function VersionSection({ card, version, maintain, onDialog }: { card: RateCard; version: number; maintain: boolean; onDialog: (d: CardDialog) => void }) {
  const enums = useEnums();
  const allowed = useCan();
  const actor = useActor();
  const digits = useCurrencyDigits();
  const v = useQuery({ queryKey: ['rate-card', card.rate_card_id, 'version', version], queryFn: ({ signal }) => getJSON<VersionView>(`/v1/rate-cards/${enc(card.rate_card_id)}/versions/${version}`, signal) });
  if (v.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (v.isError) return <ProblemView error={v.error} onRetry={() => void v.refetch()} />;
  const x = v.data.data;
  const draft = x.status === 'DRAFT';
  // a tariff is published by whoever approves tariffs and did not prepare the version (its preparer only with
  // rate:ApproveOwnTariff, as RATE rules); other cards by their maintainers
  // (RATE asks the maintainer's permission first, for a tariff too: V2.181's review, L1)
  const preparedIt = x.preparers.includes(actor);
  const mayPublish = maintain && (card.scope !== 'TARIFF' || (allowed('rate:ApproveTariff') && (!preparedIt || allowed('rate:ApproveOwnTariff'))));
  const revision = v.data.etag;
  // an entry is edited in its currencies' digits: only once they are read
  const editable = (e: EntryView) => e.lines.every((l) => digits(l.currency) !== undefined);
  return (
    <Section title={r.versionTitle(version, enums.name('rate.card.version_status', x.status))}
      actions={[
        draft && maintain ? <Button key="e" variant="outline" className="text-[14px]" onClick={() => onDialog({ entry: x, revision })}>{r.actions.addEntry}</Button> : null,
        draft && mayPublish ? <Button key="p" variant="outline" className="text-[14px]" onClick={() => onDialog({ publish: x })}>{r.actions.publish}</Button> : null,
        x.status === 'PUBLISHED' && maintain ? <Button key="w" variant="outline" className="text-[14px]" onClick={() => onDialog({ withdraw: x })}>{r.actions.withdraw}</Button> : null,
      ]}>
      {x.withdraw_reason && <p>{r.withdrawn(who(x.withdrawn_by), x.withdraw_reason)}</p>}
      {x.entries.length === 0 ? <p className="text-idpxyz-textMuted">{r.noEntries}</p> : x.entries.map((e) => (
        <div key={e.no} className="border border-idpxyz-border rounded p-3 flex flex-col gap-2">
          <div className="flex items-center gap-3">
            <strong>{r.entryTitle(e.no, `${e.origin} → ${e.destination}`, enums.name('rate.mode', e.mode), enums.name('rate.container_mode', e.container_mode), e.service_level)}</strong>
            {draft && maintain && editable(e) && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ entry: x, edit: e.no, revision })}>{r.actions.editEntry}</Button>}
            {draft && maintain && <Button variant="outline" className="text-[13px]" onClick={() => onDialog({ removeEntry: x, no: e.no, revision })}>{r.actions.removeEntry}</Button>}
          </div>
          {entryExtras(e) && <p className="text-idpxyz-textMuted">{entryExtras(e)}</p>}
          <DataTable caption={r.entryCaption(e.no)} rows={e.lines} rowKey={(l) => String(l.no)}
            columns={[
              { id: 'code', header: r.lineCols.code, accessorFn: (l) => l.charge_code },
              { id: 'calculator', header: r.lineCols.calculator, accessorFn: (l) => `${enums.name('rate.charge_code.calculator', l.calculator)}${l.unit ? ` · ${enums.name('rate.charge_code.unit', l.unit)}` : ''}` },
              { id: 'rate', header: r.lineCols.rate, accessorFn: (l) => l.rate, sortFn: 'basic', cell: (c) => rateText(c.row.original, digits(c.row.original.currency)) },
              { id: 'minimum', header: r.lineCols.minimum, accessorFn: (l) => l.minimum, sortFn: 'basic', cell: (c) => amountText(c.row.original.minimum, c.row.original.currency, digits(c.row.original.currency)) },
              { id: 'other', header: r.lineCols.other, enableSorting: false, accessorFn: (l) => lineExtras(l, digits(l.currency)) },
            ]} />
        </div>
      ))}
    </Section>
  );
}

/** A line's rate as people read it: an amount in its currency (a rate finer than the currency's digits keeps them), or a
 * percentage; its minor units, so marked, while the currency's digits are unknown. */
function rateText(l: RateLine, digits: number | undefined): string {
  if (l.calculator === 'PERCENT_OF') return r.percentOf((l.percent_bp / 100).toString(), l.base_code ?? '');
  if (l.call_for_pricing) return r.callForPricing;
  if (digits === undefined) return zhCN.lists.minorUnits(l.rate, l.currency);
  return `${majorText(l.rate, digits + (l.rate_scale ?? 0))} ${l.currency}`;
}

function amountText(minor: number, currency: string, digits: number | undefined): string {
  if (!minor) return '';
  return digits === undefined ? zhCN.lists.minorUnits(minor, currency) : `${majorText(minor, digits)} ${currency}`;
}

/** What an entry holds beyond the lane the form edits (shown, and kept as it is by an edit: V2.181's review, M2). */
function entryExtras(e: RateEntry): string {
  const x = r.extras;
  return [
    e.via ? `${x.via} ${e.via}` : '',
    e.carrier ? `${x.carrier} ${e.carrier}` : '',
    e.frequency ? `${x.frequency} ${e.frequency}` : '',
    e.valid_from || e.valid_until ? `${x.valid} ${(e.valid_from ?? '').slice(0, 10)} – ${(e.valid_until ?? '').slice(0, 10)}` : '',
    e.commodity && e.commodity !== 'GENERAL' ? `${x.commodity} ${e.commodity}` : '',
  ].filter(Boolean).join(zhCN.sep);
}

/** What a line holds beyond what the form edits. */
function lineExtras(l: RateLine, digits: number | undefined): string {
  const x = r.extras;
  return [
    l.maximum ? `${x.maximum} ${amountText(l.maximum, l.currency, digits)}` : '',
    l.step ? `${x.step} ${l.step}` : '',
    l.min_quantity ? `${x.minQuantity} ${l.min_quantity}` : '',
    l.volume_factor ? `${x.volumeFactor} ${l.volume_factor}` : '',
    l.breaks?.length ? x.breaks(l.breaks.length) : '',
    l.call_for_pricing ? x.callForPricing : '',
  ].filter(Boolean).join(zhCN.sep);
}

/** A rate typed in the currency's major unit, finer than its digits when needed: {rate, rate_scale}; null when not one. */
export function rateOf(text: string, digits: number): { rate: number; rate_scale: number } | null {
  const m = /^(\d+)(?:\.(\d+))?$/.exec(text.trim());
  if (!m) return null;
  const decimals = (m[2] ?? '').length;
  const scale = Math.max(0, decimals - digits);
  if (scale > 6) return null;
  const n = Number(m[1]! + (m[2] ?? '').padEnd(digits + scale, '0'));
  return Number.isSafeInteger(n) ? { rate: n, rate_scale: scale } : null;
}

/** The entry an "add" or "edit" sends: the lane and lines from the form; an edited entry, and an edited line whose code
 * and calculator stay, keep what the form does not show (V2.181's review, M2). A message when a field is wrong. */
export function entryBody(
  editing: EntryView | undefined,
  lane: { mode: string; container_mode: string; origin: string; destination: string; service_level: string; transit: string },
  lines: LineForm[],
  digits: (currency: string) => number | undefined,
): RateEntry | string {
  const m = missing([[r.fields.origin, lane.origin], [r.fields.destination, lane.destination], [r.fields.serviceLevel, lane.service_level]]);
  if (m) return m;
  const out: RateLine[] = [];
  for (const l of lines) {
    if (!l.code) return zhCN.command.required(r.lineCols.code);
    const cur = l.currency.trim().toUpperCase();
    const d = digits(cur);
    if (d === undefined) return zhCN.lists.currencyUnknown(cur);
    // an edited line starts from the line as read (its maximum, step, breaks... kept) unless its code, calculator or
    // currency changed (amounts kept in another currency's minor units would be off: the recheck's R1); a new one from
    // nothing
    const fresh: RateLine = { charge_code: l.code, currency: cur, calculator: l.calculator, rate: 0, rate_scale: 0, minimum: 0, maximum: 0, step: 0, min_quantity: 0, volume_factor: 0, percent_bp: 0, call_for_pricing: false, breaks: [] };
    const kept = l.orig && l.orig.charge_code === l.code && l.orig.calculator === l.calculator && l.orig.currency === cur ? l.orig : undefined;
    const { unit: _unit, ...rest } = kept ?? fresh;
    void _unit;
    const blank: RateLine = { ...rest, charge_code: l.code, currency: cur, calculator: l.calculator };
    if (l.calculator === 'PERCENT_OF') {
      const p = rateOf(l.percent, 2); // a percentage with two decimals: whole basis points
      if (!p || p.rate_scale > 0 || !l.base) return r.percentWrong;
      out.push({ ...blank, percent_bp: p.rate, base_code: l.base });
      continue;
    }
    const rate = rateOf(l.rate, d);
    if (!rate) return r.rateWrong(l.code);
    const min = l.minimum.trim() ? rateOf(l.minimum, d) : { rate: 0, rate_scale: 0 };
    if (!min || min.rate_scale > 0) return r.minimumWrong(l.code);
    out.push({ ...blank, ...rate, minimum: min.rate, ...(l.calculator === 'PER_UNIT' ? { unit: l.unit } : {}) });
  }
  // an edited entry keeps what the form does not show (via, carrier, frequency, its own validity, commodity)
  const was = editing ? entriesInput([editing])[0]! : { commodity: 'GENERAL' };
  const entry: RateEntry = {
    ...was, mode: lane.mode, container_mode: lane.container_mode, origin: lane.origin.trim().toUpperCase(), destination: lane.destination.trim().toUpperCase(), service_level: lane.service_level,
    transit_days: /^\d{1,3}$/.test(lane.transit.trim()) ? Number(lane.transit) : 0, lines: out,
  };
  return entry;
}

export interface LineForm {
  /** the line as read, for an edit: what the form does not show is kept from it */
  orig?: RateLine;
  code: string;
  currency: string;
  calculator: string;
  unit: string;
  rate: string;
  minimum: string;
  percent: string;
  base: string;
}

function CardCommands({ card, revision, dialog, close, done }: { card: RateCard; revision: string | null; dialog: CardDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const base = `/v1/rate-cards/${enc(card.rate_card_id)}`;
  const editing = typeof dialog === 'object' && dialog && 'entry' in dialog ? dialog.entry.entries.find((e) => e.no === dialog.edit) : undefined;
  const codes = useQuery({
    queryKey: ['charge-codes', false],
    queryFn: async ({ signal }) => (await getJSON<{ charge_codes?: ChargeCode[] }>('/v1/charge-codes', signal)).data.charge_codes ?? [],
    enabled: typeof dialog === 'object' && dialog !== null && 'entry' in dialog,
  });
  const levels = useQuery({
    queryKey: ['service-levels'],
    queryFn: async ({ signal }) => (await getJSON<{ service_levels?: { code: string; name: string }[] }>('/v1/service-levels', signal)).data.service_levels ?? [],
    staleTime: Infinity,
  });
  const [reason, setReason] = useState('');
  const currencies = useCurrencyOptions();
  const [validFrom, setValidFrom] = useState(today());
  const [validUntil, setValidUntil] = useState('');
  const [currency, setCurrency] = useState('CNY');
  const [sourceRef, setSourceRef] = useState('');
  const [copyFrom, setCopyFrom] = useState('');
  const [mode, setMode] = useState(editing?.mode ?? 'AIR');
  const [container, setContainer] = useState(editing?.container_mode ?? 'LOOSE');
  const [origin, setOrigin] = useState(editing?.origin ?? '');
  const [destination, setDestination] = useState(editing?.destination ?? '');
  const [level, setLevel] = useState(editing?.service_level ?? 'STANDARD');
  const [transit, setTransit] = useState(String(editing?.transit_days ?? ''));
  const [lines, setLines] = useState<LineForm[]>(() =>
    editing
      ? editing.lines.map((l) => {
          const d = digits(l.currency) ?? 0; // the edit button shows only once every line's digits are read
          const { no: _no, ...orig } = l as RateLine & { no: number };
          void _no;
          return { orig, code: l.charge_code, currency: l.currency, calculator: l.calculator, unit: l.unit ?? '', rate: majorText(l.rate, d + (l.rate_scale ?? 0)), minimum: l.minimum ? majorText(l.minimum, d) : '', percent: l.percent_bp ? String(l.percent_bp / 100) : '', base: l.base_code ?? '' };
        })
      : [{ code: '', currency: 'CNY', calculator: 'PER_UNIT', unit: 'KG_CHARGEABLE', rate: '', minimum: '', percent: '', base: '' }],
  );
  const common = { open: true, onOpenChange: (v: boolean) => { if (!v) close(); }, revision, onDone: done, onReload: done };
  if (dialog === null) return null;
  if (dialog === 'draft') {
    const versions = card.versions.map((v) => ({ value: String(v.version), label: r.versionN(v.version) }));
    return (
      <CommandDialog {...common} title={r.actions.draft} path={`${base}/versions`}
        body={() => {
          const from = dayStart(validFrom);
          const until = dayStart(validUntil);
          if (from === null || until === null || !from) return zhCN.command.notADate(r.fields.validFrom);
          return missing([[r.fields.currency, currency], [r.fields.sourceRef, sourceRef]]) ?? {
            valid_from: from, ...(until ? { valid_until: until } : {}), currency: currency.trim().toUpperCase(), source_ref: sourceRef.trim(), ...(copyFrom ? { copy_from: Number(copyFrom) } : {}),
          };
        }}>
        <TextField label={r.fields.validFrom} hint="YYYY-MM-DD" value={validFrom} onChange={setValidFrom} required maxLength={10} />
        <TextField label={r.fields.validUntil} hint="YYYY-MM-DD" value={validUntil} onChange={setValidUntil} maxLength={10} />
        <SelectField label={r.fields.currency} value={currency} onChange={setCurrency} options={currencies} />
        <TextField label={r.fields.sourceRef} hint={r.fields.sourceHint} value={sourceRef} onChange={setSourceRef} required maxLength={200} />
        {versions.length > 0 && <SelectField label={r.fields.copyFrom} value={copyFrom} onChange={setCopyFrom} empty="" options={versions} />}
      </CommandDialog>
    );
  }
  if ('entry' in dialog) {
    const v = dialog.entry;
    const setLine = (i: number, patch: Partial<LineForm>) => setLines((ls) => ls.map((l, j) => (j === i ? { ...l, ...patch } : l)));
    return (
      <CommandDialog {...common} revision={dialog.revision} title={dialog.edit ? r.actions.editEntry : r.actions.addEntry} description={dialog.edit ? `${r.entryNote}${r.keptNote}` : r.entryNote}
        method="PUT" path={`${base}/versions/${v.version}/entries`}
        body={() => {
          const entry = entryBody(editing, { mode, container_mode: container, origin, destination, service_level: level, transit }, lines, digits);
          if (typeof entry === 'string') return entry;
          const kept = entriesInput(v.entries.filter((e) => e.no !== dialog.edit));
          return { entries: dialog.edit ? entriesInput(v.entries).map((e, i) => (v.entries[i]!.no === dialog.edit ? entry : e)) : [...kept, entry] };
        }}>
        <SelectField label={r.fields.mode} value={mode} onChange={(m) => { setMode(m); setContainer(m === 'SEA' ? 'LCL' : 'LOOSE'); }} options={enums.options('rate.mode')} />
        <SelectField label={r.fields.containerMode} value={container} onChange={setContainer} options={enums.options('rate.container_mode').filter((o) => (mode === 'SEA' ? o.value === 'LCL' : o.value === 'LOOSE'))} />
        <LocationInput label={r.fields.origin} value={origin} onChange={setOrigin} />
        <LocationInput label={r.fields.destination} value={destination} onChange={setDestination} />
        <SelectField label={r.fields.serviceLevel} value={level} onChange={setLevel} options={(levels.data ?? []).map((l) => ({ value: l.code, label: zhCN.withNote(l.name, l.code) }))} />
        <TextField label={r.fields.transitDays} value={transit} onChange={setTransit} maxLength={3} />
        {lines.map((l, i) => (
          <fieldset key={i} className="border border-idpxyz-border rounded p-2 flex flex-col gap-2">
            <legend className="px-1 text-[13px] text-idpxyz-textMuted">{r.lineN(i + 1)}</legend>
            <SelectField label={r.lineCols.code} value={l.code} empty="" onChange={(code) => { const cc = codes.data?.find((x) => x.code === code); setLine(i, { code, calculator: cc?.calculator ?? l.calculator, unit: cc?.unit || l.unit }); }}
              options={(codes.data ?? []).filter((x) => x.active && x.modes.includes(mode)).map((x) => ({ value: x.code, label: zhCN.withNote(x.name_zh, x.code) }))} />
            <SelectField label={r.fields.currency} value={l.currency} onChange={(cur) => setLine(i, { currency: cur })} options={currencies} />
            <SelectField label={r.lineCols.calculator} value={l.calculator} onChange={(calc) => setLine(i, { calculator: calc })} options={enums.options('rate.charge_code.calculator')} />
            {l.calculator === 'PER_UNIT' && <SelectField label={r.fields.unit} value={l.unit} onChange={(u) => setLine(i, { unit: u })} options={enums.options('rate.charge_code.unit')} />}
            {l.calculator === 'PERCENT_OF' ? (
              <>
                <TextField label={r.fields.percent} value={l.percent} onChange={(p) => setLine(i, { percent: p })} required maxLength={8} />
                <SelectField label={r.fields.baseCode} value={l.base} empty="" onChange={(b) => setLine(i, { base: b })} options={lines.filter((x, j) => j !== i && x.code).map((x) => ({ value: x.code, label: x.code }))} />
              </>
            ) : (
              <>
                <TextField label={l.calculator === 'FLAT' ? r.fields.amount : r.fields.rate} value={l.rate} onChange={(t) => setLine(i, { rate: t })} required maxLength={16} />
                {l.calculator === 'PER_UNIT' && <TextField label={r.fields.minimum} value={l.minimum} onChange={(t) => setLine(i, { minimum: t })} maxLength={16} />}
              </>
            )}
            {lines.length > 1 && <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => setLines((ls) => ls.filter((_, j) => j !== i))}>{r.actions.removeLine}</Button>}
          </fieldset>
        ))}
        <Button type="button" variant="outline" className="self-start text-[13px]" onClick={() => setLines((ls) => [...ls, { code: '', currency: ls[0]?.currency ?? 'CNY', calculator: 'FLAT', unit: '', rate: '', minimum: '', percent: '', base: '' }])}>{r.actions.addLine}</Button>
      </CommandDialog>
    );
  }
  if ('removeEntry' in dialog)
    return (
      <CommandDialog {...common} revision={dialog.revision} title={r.actions.removeEntry} method="PUT" path={`${base}/versions/${dialog.removeEntry.version}/entries`}
        body={() => ({ entries: entriesInput(dialog.removeEntry.entries.filter((e) => e.no !== dialog.no)) })}>
        <p>{r.removeNote(dialog.no)}</p>
      </CommandDialog>
    );
  if ('publish' in dialog)
    return (
      <CommandDialog {...common} title={r.actions.publish} path={`${base}/versions/${dialog.publish.version}/publish`} body={() => ({})}>
        <p>{card.scope === 'TARIFF' ? r.publishTariffNote : r.publishNote}</p>
      </CommandDialog>
    );
  if ('withdraw' in dialog)
    return (
      <CommandDialog {...common} title={r.actions.withdraw} path={`${base}/versions/${dialog.withdraw.version}/withdraw`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  return null;
}
