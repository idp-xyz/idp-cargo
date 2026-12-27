import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { LocationInput } from '../../components/LocationInput';
import { MinorMoney, majorText, useCurrencyDigits } from '../../components/Lists';
import { useChargeCodes } from './job-commands';
import { AmountFields, ChooseLines, amountOf, enc, latest, useCreditors, withValue } from './shared';

// What a person does to a consolidation's cost pool (验收标准_阶段11_界面.md 二十二 13 to 16): a cost recorded, revised or
// rated, an accrual released (by two people for a load unit left without cargo), the lines divided over the houses as a
// preview with who bears the part of a house that left, the preview submitted, the pool closed and reopened. FIN reads the
// loading, says which houses each line would take up and divides; the dialogs add up only what the person typed.

const f = zhCN.finance;
const o = zhCN.finance.pools;
export type Pool = components['schemas']['fin.ConsolCostPool'];
export type PoolLine = components['schemas']['fin.PoolCostLine'];
export type Apportionment = components['schemas']['fin.PoolApportionment'];
export type ApportionedLine = components['schemas']['fin.ApportionedLine'];
export type Attribution = components['schemas']['fin.PoolAttribution'];
export type FormerShare = components['schemas']['fin.FormerShare'];
export type Effect = components['schemas']['fin.PreviewEffect'];
export type Settings = components['schemas']['fin.FinSettings'];
type Consolidation = components['schemas']['phy.Consolidation'];
type Digits = (c: string) => number | undefined;

export type PoolDialog = null | 'cost' | 'rate' | 'close' | 'reopen' | { preview: number[]; oneStep?: boolean } | { revise: number } | { release: number; ask?: boolean } | { confirm: number } | { submit: number };

interface Props {
  pool: Pool;
  revision: string | null;
  dialog: PoolDialog;
  close: () => void;
  reload: () => Promise<string | null>;
  done: (what: string, answer: Answer<unknown>) => void;
}

export function PoolCommands(p: Props) {
  const { dialog } = p;
  if (dialog === null) return null;
  if (dialog === 'cost') return <CostDialog {...p} />;
  if (dialog === 'rate') return <RateDialog {...p} />;
  if (dialog === 'close') return <CommandDialog {...common(p, 'close')} title={o.actions.close} description={o.closeNote} path={path(p.pool, 'close')} body={() => ({})}><span /></CommandDialog>;
  if (dialog === 'reopen') return <ReopenDialog {...p} />;
  if ('preview' in dialog) return <PreviewDialog {...p} first={dialog.preview} oneStep={!!dialog.oneStep} />;
  if ('revise' in dialog) return <ReviseDialog {...p} no={dialog.revise} />;
  if ('release' in dialog) return <ReleaseDialog {...p} no={dialog.release} ask={!!dialog.ask} />;
  if ('confirm' in dialog) return <ConfirmReleaseDialog {...p} no={dialog.confirm} />;
  return <SubmitDialog {...p} no={dialog.submit} />;
}

const path = (pool: Pool, rest: string) => `/v1/fin/pools/${enc(pool.pool_id ?? '')}/${rest}`;
const common = (p: Props, what: string) => ({
  open: true, revision: p.revision, onReload: p.reload, onOpenChange: (v: boolean) => { if (!v) p.close(); }, onDone: (a: Answer<unknown>) => p.done(what, a),
});

/** What submitting a preview would change, as FIN says now. */
export const effectQuery = (pool: Pool, no: number) => ({
  queryKey: ['fin-pool', pool.pool_id, 'effect', no, pool.revision],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Effect>(`/v1/fin/pools/${enc(pool.pool_id ?? '')}/previews/${no}/effect`, signal),
});

/** The lines of an effect that do not come to their cost; FIN never divides one so. */
export const brokenLines = (e: Effect) => (e.lines ?? []).filter((l) => !l.conserved).map((l) => l.line_no);

/** Whether a preview may still be submitted, and what is in the way. */
export function effectSays(e: Effect): { may: boolean; text: string } {
  const broken = brokenLines(e);
  const no = e.submitted_as ? o.wasSubmitted(e.submitted_as) : e.pool_closed ? o.poolClosed : e.in_work ? o.effectInWork : !e.current ? o.stale : broken.length > 0 ? o.notConserved(broken.join(zhCN.sep)) : '';
  return { may: !no, text: no || o.stillGood };
}

function SubmitDialog(p: Props & { no: number }) {
  const q = useQuery(effectQuery(p.pool, p.no));
  const says = q.data && effectSays(q.data.data); // read again after a refusal: a preview gone stale is not sent again
  return (
    <CommandDialog {...common(p, 'submit')} title={o.submitOf(p.no)} description={o.submitNote} path={path(p.pool, `previews/${p.no}/submit`)} submitLabel={o.actions.submit}
      body={() => (q.isPending ? zhCN.states.loading : says && !says.may ? says.text : {})}>
      <p>{o.submitWho}</p>
      {says && !says.may && <p role="status" className="text-amber-900">{says.text}</p>}
    </CommandDialog>
  );
}

/** FIN's settings in force for a legal entity. */
export const settingsQuery = (entity: string) => ({
  queryKey: ['fin-settings', entity], staleTime: 60_000,
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Settings>(`/v1/fin/settings?scope_kind=LEGAL_ENTITY&scope_id=${enc(entity)}`, signal),
});

/** What the settings ask of who states the part of a house that left: F3, whether every statement has a voucher; F8,
 * whether a part nobody states goes to the cargo that remains (only with F3's other value). FIN's defaults until read. */
export interface StatingRules { everyVoucher: boolean; byDefault: boolean }
export function statingRules(s?: Settings): StatingRules {
  const at = (key: string) => (s?.items ?? []).find((x) => x.key === key)?.value;
  const everyVoucher = at('fin.F3') !== 'ONLY_WHEN_AMOUNT_MOVES';
  return { everyVoucher, byDefault: !everyVoucher && at('fin.F8') === 'DEFAULT_TO_REMAINING' };
}

/** The consolidation behind a pool, for its houses and load units. */
export const poolConsolidationQuery = (id: string) => ({
  queryKey: ['consolidation', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Consolidation>(`/v1/consolidations/${enc(id)}`, signal),
  enabled: !!id,
});

// --- a line's scope ---

/** What part of the consolidation a line is for: all of it, one load unit, or an air consolidation's loose cargo. */
export function scopeOf(l: { load_unit_no?: number; loose?: boolean }): string {
  return l.loose ? 'LOOSE' : l.load_unit_no ? String(l.load_unit_no) : '';
}

export function scopeText(l: { load_unit_no?: number; loose?: boolean }, mode?: string): string {
  if (l.loose) return o.loose;
  if (l.load_unit_no) return mode === 'AIR' ? o.uld(l.load_unit_no) : o.container(l.load_unit_no);
  return o.whole;
}

/** The scope as the commands take it. */
export function scopeBody(scope: string): { load_unit_no?: number; loose?: boolean } {
  return scope === 'LOOSE' ? { loose: true } : scope ? { load_unit_no: Number(scope) } : {};
}

/** The scopes a line may be given: the whole, each load unit not removed (its status says it: removed_at always comes, as
 * the zero time) and an air consolidation's loose cargo. */
export function scopeOptions(units: Consolidation['load_units'], mode?: string) {
  return [
    { value: '', label: o.whole },
    ...(units ?? []).filter((u) => u.status !== 'REMOVED').map((u) => ({ value: String(u.unit_no), label: zhCN.withNote(scopeText({ load_unit_no: u.unit_no }, mode), u.type_code ?? '') })),
    ...(mode === 'AIR' ? [{ value: 'LOOSE', label: o.loose }] : []),
  ];
}

function useScopes(pool: Pool) {
  const q = useQuery(poolConsolidationQuery(pool.consolidation_id ?? ''));
  return scopeOptions(q.data?.data.load_units, pool.mode);
}

const byContainer = ['CONTAINER_COUNT', 'TEU'];

/** The methods a line may carry by default: never "kept on the consolidation"; the container's only at sea, for a line of
 * the whole consolidation. */
export function lineMethods(mode: string | undefined, scope: string, options: { value: string; label: string }[]) {
  const never = ['RETAINED', ...(mode === 'AIR' || scope ? byContainer : [])];
  return options.filter((x) => !never.includes(x.value));
}

/** The methods the lines may be divided by together: the container's only at sea, when all are of the whole consolidation. */
export function previewMethods(pool: Pool, lines: readonly number[], options: { value: string; label: string }[]) {
  const never = pool.mode === 'AIR' || (pool.lines ?? []).some((l) => lines.includes(l.line_no ?? 0) && scopeOf(l) !== '') ? byContainer : [];
  return options.filter((x) => !never.includes(x.value));
}

/** Why a line keeps its scope: an air line apportioned once does, and one divided by containers is the whole
 * consolidation's; nothing when it may be given another. */
export function scopeFixed(pool: Pool, l: PoolLine): string {
  if (pool.mode === 'AIR' && inForce(pool, l.line_no ?? 0)) return o.scopeKept;
  return byContainer.includes(l.method ?? '') ? o.scopeByContainer : '';
}

// --- costs ---

function CostDialog(p: Props) {
  const enums = useEnums();
  const codes = useChargeCodes();
  const digits = useCurrencyDigits();
  const creditors = useCreditors();
  const scopes = useScopes(p.pool);
  const [x, setX] = useState({ code: '', scope: '', method: 'CHARGEABLE', party: '', currency: p.pool.functional_currency ?? '', amount: '', ref: '', description: '', reason: '' });
  const set = (patch: Partial<typeof x>) => setX((was) => ({ ...was, ...patch }));
  const methods = lineMethods(p.pool.mode, x.scope, enums.options('fin.pool.method'));
  return (
    <CommandDialog {...common(p, 'cost')} title={o.actions.cost} description={o.costNote} path={path(p.pool, 'costs')}
      body={() => {
        const m = missing([[f.jobs.lineCols.code, x.code], [o.method, x.method]]);
        if (m) return m;
        const amount = amountOf(x.amount, x.currency, digits);
        if (typeof amount === 'string') return amount;
        return reasonProblem(x.reason) ?? { charge_code: x.code, method: x.method, cost: { ...(x.party ? { party_id: x.party } : {}), amount }, ...scopeBody(x.scope),
          ...(x.ref.trim() ? { supplier_ref: x.ref.trim() } : {}), ...(x.description.trim() ? { description: x.description.trim() } : {}), reason: x.reason.trim() };
      }}>
      <SelectField label={f.jobs.lineCols.code} value={x.code} onChange={(v) => set({ code: v })} empty="" options={codes} />
      <SelectField label={o.scope} hint={x.scope ? o.scopeHint : undefined} value={x.scope} onChange={(scope) => set({ scope, ...(scope && (x.method === 'TEU' || x.method === 'CONTAINER_COUNT') ? { method: 'CHARGEABLE' } : {}) })} options={scopes} />
      <SelectField label={o.method} hint={o.methodHint} value={x.method} onChange={(v) => set({ method: v })} options={methods} />
      <SelectField label={f.jobs.lineCols.creditor} value={x.party} onChange={(v) => set({ party: v })} empty={f.jobs.noCreditor} options={creditors} />
      <AmountFields label={o.amount} currency={x.currency} onCurrency={(v) => set({ currency: v })} amount={x.amount} onAmount={(v) => set({ amount: v })} />
      <TextField label={f.payables.lineRef} hint={o.refHint} value={x.ref} onChange={(v) => set({ ref: v })} maxLength={64} />
      <TextField label={f.jobs.fields.description} value={x.description} onChange={(v) => set({ description: v })} maxLength={200} />
      <ReasonField value={x.reason} onChange={(v) => set({ reason: v })} maxLength={500} />
    </CommandDialog>
  );
}

function ReviseDialog(p: Props & { no: number }) {
  const digits = useCurrencyDigits();
  const creditors = useCreditors();
  const scopes = useScopes(p.pool);
  const line = (p.pool.lines ?? []).find((l) => l.line_no === p.no);
  const now = latest(line?.versions);
  const d = now?.amount?.currency ? digits(now.amount.currency) : undefined;
  const [form, setForm] = useState<{ party: string; currency: string; amount: string } | null>(null);
  const x = form ?? { party: now?.creditor_party_id ?? '', currency: now?.amount?.currency ?? '', amount: now && d !== undefined ? majorText(now.amount?.minor ?? 0, d) : '' };
  // a creditor somebody else named since the opening shows as the one FIN keeps
  const party = x.party || now?.creditor_party_id || '';
  const was = scopeOf(line ?? {});
  const fixed = line ? scopeFixed(p.pool, line) : '';
  const [moved, setMoved] = useState<string | null>(null);
  const scope = fixed ? was : (moved ?? was);
  const [voucher, setVoucher] = useState('');
  const [correction, setCorrection] = useState(false);
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common(p, 'revise')} title={f.titled(o.actions.revise, f.jobs.lineOf(p.no, line?.charge_code ?? ''))} description={o.reviseNote} path={path(p.pool, `costs/${p.no}/revise`)}
      body={() => {
        const amount = amountOf(x.amount, x.currency, digits);
        if (typeof amount === 'string') return amount;
        return reasonProblem(reason) ?? { expected_version: (line?.versions ?? []).length, value: { ...(party ? { party_id: party } : {}), amount }, reason: reason.trim(), data_correction: correction,
          ...(scope !== was ? { move_to_load_unit: true, ...scopeBody(scope) } : {}), ...(voucher.trim() ? { credit_voucher: voucher.trim() } : {}) };
      }}>
      {now && <p>{f.jobs.nowIs(now.version ?? 0)} <MinorMoney m={now.amount} /></p>}
      <SelectField label={f.jobs.lineCols.creditor} value={party} onChange={(v) => setForm({ ...x, party: v })} empty={now?.creditor_party_id ? undefined : f.jobs.noCreditor} options={withValue(creditors, party)} />
      <AmountFields label={o.amount} currency={x.currency} onCurrency={(v) => setForm({ ...x, currency: v })} amount={x.amount} onAmount={(v) => setForm({ ...x, amount: v })} />
      {fixed ? <p>{o.scope}{zhCN.colon}{scopeText(line ?? {}, p.pool.mode)} <span className="text-[13px] text-idpxyz-textMuted">{fixed}</span></p>
        : <SelectField label={o.scope} hint={scope !== was ? o.moveHint : undefined} value={scope} onChange={setMoved} options={withValue(scopes, scope)} />}
      <TextField label={o.voucherOptional} value={voucher} onChange={setVoucher} maxLength={200} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
      <label className="flex items-start gap-2 text-[14px]">
        <input type="checkbox" className="mt-1" checked={correction} onChange={(e) => setCorrection(e.target.checked)} />{f.jobs.fields.correction}
      </label>
    </CommandDialog>
  );
}

function RateDialog(p: Props) {
  const enums = useEnums();
  const consol = useQuery(poolConsolidationQuery(p.pool.consolidation_id ?? ''));
  const levels = useQuery({
    queryKey: ['service-levels'],
    queryFn: async ({ signal }) => (await getJSON<{ service_levels?: { code: string; name: string }[] }>('/v1/service-levels', signal)).data.service_levels ?? [],
    staleTime: Infinity,
  });
  const carriers = useCreditors();
  const v = consol.data?.data.current;
  const [x, setX] = useState<{ origin?: string; destination?: string; via: string; level: string; carrier: string; method: string }>({ via: '', level: 'STANDARD', carrier: '', method: 'CHARGEABLE' });
  const set = (patch: Partial<typeof x>) => setX((was) => ({ ...was, ...patch }));
  const origin = x.origin ?? (v?.origin?.code || '');
  const destination = x.destination ?? (v?.destination?.code || '');
  return (
    <CommandDialog {...common(p, 'rate')} title={o.actions.rate} description={o.rateNote} path={path(p.pool, 'rate')} submitLabel={o.actions.rate}
      body={() => missing([[o.origin, origin], [o.destination, destination], [f.jobs.fields.level, x.level]]) ?? { origin: origin.trim().toUpperCase(), destination: destination.trim().toUpperCase(), service_level: x.level, method: x.method,
        ...(x.via.trim() ? { via: x.via.trim().toUpperCase() } : {}), ...(x.carrier ? { carrier: x.carrier } : {}) }}>
      <LocationInput key={`from-${v ? 'read' : ''}`} label={o.origin} value={origin} onChange={(c) => set({ origin: c })} />
      <LocationInput key={`to-${v ? 'read' : ''}`} label={o.destination} value={destination} onChange={(c) => set({ destination: c })} />
      <LocationInput label={f.jobs.fields.via} value={x.via} onChange={(c) => set({ via: c })} />
      <SelectField label={f.jobs.fields.level} value={x.level} onChange={(c) => set({ level: c })} options={withValue((levels.data ?? []).map((l) => ({ value: l.code, label: zhCN.withNote(l.name, l.code) })), x.level)} />
      <SelectField label={f.jobs.fields.carrier} hint={f.jobs.carrierHint} value={x.carrier} onChange={(c) => set({ carrier: c })} empty={f.jobs.anyCarrier} options={carriers} />
      <SelectField label={o.method} hint={o.rateMethodHint} value={x.method} onChange={(c) => set({ method: c })} options={lineMethods(p.pool.mode, '', enums.options('fin.pool.method'))} />
    </CommandDialog>
  );
}

function ReleaseDialog(p: Props & { no: number; ask: boolean }) {
  const line = (p.pool.lines ?? []).find((l) => l.line_no === p.no);
  const [reason, setReason] = useState('');
  const [voucher, setVoucher] = useState('');
  const title = p.ask ? o.actions.askRelease : f.jobs.actions.release;
  return (
    <CommandDialog {...common(p, p.ask ? 'askRelease' : 'release')} title={f.titled(title, f.jobs.lineOf(p.no, line?.charge_code ?? ''))} description={p.ask ? o.askReleaseNote : f.jobs.releaseNote}
      path={path(p.pool, `costs/${p.no}/${p.ask ? 'release-requests' : 'release-accrual'}`)}
      body={() => reasonProblem(reason) ?? { expected_version: (line?.versions ?? []).length, reason: reason.trim(), ...(voucher.trim() ? { credit_voucher: voucher.trim() } : {}) }}>
      <p>{f.jobs.lineCols.cost} <MinorMoney m={line?.cost} /> · {f.jobs.lineCols.matched} <MinorMoney m={line?.matched} /></p>
      <TextField label={o.voucherOptional} value={voucher} onChange={setVoucher} maxLength={200} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

function ConfirmReleaseDialog(p: Props & { no: number }) {
  const r = (p.pool.release_requests ?? []).find((x) => x.request_no === p.no);
  return (
    <CommandDialog {...common(p, 'confirmRelease')} title={o.confirmOf(p.no)} description={o.confirmNote} path={path(p.pool, `release-requests/${p.no}/confirm`)} submitLabel={o.actions.confirmRelease} body={() => ({})}>
      <p>{o.askedBy(r?.line_no ?? 0, who(r?.requested_by), r?.reason ?? '')}</p>
    </CommandDialog>
  );
}

function ReopenDialog(p: Props) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common(p, 'reopen')} title={o.actions.reopen} description={o.reopenNote} path={path(p.pool, 'reopen')} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

// --- a preview ---

/** The apportionment in force of a line: the latest that covers it. */
export function inForce(pool: Pool, no: number): { a: Apportionment; line: ApportionedLine } | undefined {
  for (const a of [...(pool.apportionments ?? [])].reverse()) {
    const line = (a.lines ?? []).find((l) => l.line_no === no);
    if (line) return { a, line };
  }
  return undefined;
}

/** The houses of the lines that a preview made now takes up, as FIN says (line_houses). */
const housesOf = (pool: Pool, no: number) => (pool.line_houses ?? []).find((h) => h.line_no === no);

/** The houses that may take part in the lines: those with cargo in the scope of one of them. */
export function housesInScope(pool: Pool, lines: readonly number[]): string[] {
  return Array.from(new Set(lines.flatMap((no) => housesOf(pool, no)?.in_scope ?? []))).sort();
}

/** The houses that take part in one line as the form says: those of its scope, less the ones left out by name, or the last
 * time when it is to be as then. FIN divides over exactly these. */
export function takingPart(pool: Pool, no: number, x: Pick<PreviewForm, 'houses' | 'notUsed'>): string[] {
  const h = housesOf(pool, no);
  const out = x.houses === 'SOME' ? x.notUsed : x.houses === 'SAME' ? (h?.left_out ?? []) : [];
  return (h?.in_scope ?? []).filter((s) => !out.includes(s));
}

/** A house whose part of a line somebody bears: one that left and is not stated yet (pending; before the line was ever
 * divided, its amount is a reference), one stated, which may be corrected, or one that only left the line's load unit
 * (moved), whose part follows the cargo that stayed there unless it is stated. */
export interface AttributionRow { key: string; line: number; shipment: string; pending?: FormerShare; reference?: boolean; moved?: FormerShare; now?: Attribution }

export function attributionRows(pool: Pool, lines: readonly number[]): AttributionRow[] {
  const rows: AttributionRow[] = [];
  for (const no of lines) {
    const stated = inForce(pool, no)?.line.attributions ?? [];
    const waiting = (pool.attributions ?? []).find((a) => a.line_no === no)?.former_shares ?? [];
    const back = housesOf(pool, no)?.taken_back ?? [];
    const moved = housesOf(pool, no)?.moved ?? [];
    const of = <T extends { shipment_id?: string }>(list: readonly T[], shipment: string) => list.find((x) => x.shipment_id === shipment);
    for (const shipment of Array.from(new Set([...waiting, ...back, ...moved, ...stated].map((x) => x.shipment_id ?? ''))).sort())
      rows.push({ key: `${no}|${shipment}`, line: no, shipment, pending: of(waiting, shipment) ?? of(back, shipment), reference: !of(waiting, shipment) && !!of(back, shipment), moved: of(moved, shipment), now: of(stated, shipment) });
  }
  return rows;
}

export interface AttributionForm { on: boolean; loss: string; exception: string; party: string; reference: string; voucher: string; reason: string }
export const emptyAttribution: AttributionForm = { on: false, loss: '', exception: '', party: '', reference: '', voucher: '', reason: '' };

/** The form of an attribution in force, to be corrected or confirmed again. */
export function formOf(now: Attribution | undefined, digits: Digits): Partial<AttributionForm> {
  const text = (m?: { currency?: string; minor?: number }) => { const d = digits(m?.currency ?? ''); return d === undefined ? '' : majorText(m?.minor ?? 0, d); };
  return now ? { loss: text(now.loss), exception: text(now.exception), party: now.party ?? '', reference: now.party_reference ?? '', voucher: now.voucher ?? '' } : {};
}

/** Whether what is pending is a further part of the house taken back from the carrier, added to what was stated before. */
const furtherBack = (r: AttributionRow) => r.pending?.end === 'TAKEN_BACK';

/** Whether a pending part may stay unstated: the setting gives it to the cargo that remains, unless amounts are in force
 * for the house, which only a person adds to. */
export function mayStayUnstated(r: AttributionRow, rules: StatingRules): boolean {
  return rules.byDefault && !r.now?.loss?.minor && !r.now?.exception?.minor;
}

/** The attributions as FIN takes them: every one pending, and those a person corrects or adds; the losses and exception
 * costs stated on a line no more than the line costs. What those in force and not stated again take, FIN counts: it
 * carries them by its rules when the cost changed (V2.191's review, L1). */
export function attributionsBody(pool: Pool, rows: readonly AttributionRow[], forms: Readonly<Record<string, AttributionForm>>, digits: Digits, rules: StatingRules): Record<string, unknown>[] | string {
  const out: Record<string, unknown>[] = [];
  const taken = new Map<number, number>();
  for (const r of rows) {
    const x = forms[r.key] ?? emptyAttribution;
    const line = (pool.lines ?? []).find((l) => l.line_no === r.line);
    const currency = line?.cost?.currency ?? '';
    const where = o.houseOnLine(r.shipment, r.line);
    const blank = [x.loss, x.exception, x.party, x.reference, x.voucher, x.reason].every((v) => !v.trim());
    if (r.pending ? blank && mayStayUnstated(r, rules) : !x.on) continue;
    const loss = amountOf(x.loss, currency, digits);
    if (typeof loss === 'string') return f.titled(`${where} ${o.loss}`, x.loss.trim() ? loss : o.zeroToo);
    const exception = amountOf(x.exception, currency, digits);
    if (typeof exception === 'string') return f.titled(`${where} ${o.exception}`, x.exception.trim() ? exception : o.zeroToo);
    if ((exception.minor ?? 0) > 0 && !x.party) return f.titled(where, zhCN.command.required(o.party));
    const [l, e] = [loss.minor ?? 0, exception.minor ?? 0];
    const party = e > 0 ? x.party : '';
    // one in force stated again as it is confirms it; over a further part taken back from the carrier, one that only adds
    // is no correction; over the rest of a house that left since, it is one (V2.191's recheck, N1)
    const was = r.now && { l: r.now.loss?.minor ?? 0, e: r.now.exception?.minor ?? 0 };
    const same = !!was && l === was.l && e === was.e && party === (r.now?.party ?? '') && x.reference.trim() === (r.now?.party_reference ?? '') && x.voucher.trim() === (r.now?.voucher ?? '');
    const adds = !!was && furtherBack(r) && l >= was.l && e >= was.e && (was.e === 0 || party === r.now?.party);
    const corrects = !!was && !same && !adds;
    if ((rules.everyVoucher || l > 0 || e > 0 || corrects) && !x.voucher.trim()) return f.titled(where, zhCN.command.required(o.voucher));
    if (corrects && !x.reason.trim()) return f.titled(where, o.correctionReason);
    taken.set(r.line, (taken.get(r.line) ?? 0) + (loss.minor ?? 0) + (exception.minor ?? 0));
    if ((taken.get(r.line) ?? 0) > (line?.cost?.minor ?? 0)) return f.titled(where, o.beyondCost(r.line));
    out.push({ line_no: r.line, shipment_id: r.shipment, loss: loss.minor, exception: exception.minor, ...((exception.minor ?? 0) > 0 ? { party: x.party } : {}),
      ...(x.reference.trim() ? { party_reference: x.reference.trim() } : {}), ...(x.voucher.trim() ? { voucher: x.voucher.trim() } : {}), ...(x.reason.trim() ? { reason: x.reason.trim() } : {}) });
  }
  return out;
}

/** The hand-given shares, one for every house that takes part. */
export function manualBody(houses: readonly string[], typed: Readonly<Record<string, string>>, currency: string, digits: Digits): { shipment_id: string; amount: number }[] | string {
  const out: { shipment_id: string; amount: number }[] = [];
  for (const h of houses) {
    const a = amountOf(typed[h] ?? '', currency, digits);
    if (typeof a === 'string') return f.titled(h, (typed[h] ?? '').trim() ? a : o.zeroToo);
    out.push({ shipment_id: h, amount: a.minor ?? 0 });
  }
  return out;
}

export interface PreviewForm { lines: number[]; method: string; houses: 'SAME' | 'ALL' | 'SOME'; notUsed: string[]; manual: Record<string, string>; reason: string }

/** A preview's body, or a one-step apportionment's (which states no attribution): the lines named, by their own methods or
 * one for all, by hand or kept on the consolidation for a reason. */
export function previewBody(pool: Pool, x: PreviewForm, rows: readonly AttributionRow[], forms: Readonly<Record<string, AttributionForm>>, digits: Digits, rules: StatingRules, oneStep = false): Record<string, unknown> | string {
  if (x.lines.length === 0) return o.chooseLine;
  const byHand = x.method === 'MANUAL';
  const kept = x.method === 'RETAINED';
  if (byHand && x.lines.length !== 1) return o.manualOneLine;
  const body: Record<string, unknown> = { line_nos: x.lines };
  if (x.method) body.method = x.method;
  if (x.houses === 'ALL' && !kept) body.all_houses = true;
  if (x.houses === 'SOME' && !kept) {
    const there = housesInScope(pool, x.lines);
    const out = x.notUsed.filter((h) => there.includes(h)); // a house that left since the opening is not left out: it is not there
    if (out.length === 0) return o.chooseHouse;
    body.not_used = out;
  }
  // a line with houses in its scope divides over one of them at least
  if (!kept && x.lines.some((no) => housesInScope(pool, [no]).length > 0 && takingPart(pool, no, x).length === 0)) return x.houses === 'SAME' ? o.sameHousesGone : o.oneHouseLeft;
  const taking = byHand ? takingPart(pool, x.lines[0] ?? 0, x) : [];
  if (taking.length > 0) {
    const currency = (pool.lines ?? []).find((l) => l.line_no === x.lines[0])?.cost?.currency ?? '';
    const manual = manualBody(taking, x.manual, currency, digits);
    if (typeof manual === 'string') return manual;
    body.manual = manual;
  }
  if (byHand || kept) {
    const r = reasonProblem(x.reason);
    if (r) return r;
    body.reason = x.reason.trim();
  }
  if (!oneStep) {
    const stated = attributionsBody(pool, rows, forms, digits, rules);
    if (typeof stated === 'string') return stated;
    if (stated.length > 0) body.attributions = stated;
  }
  return body;
}

function PreviewDialog(p: Props & { first: number[]; oneStep: boolean }) {
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const allowed = useCan();
  const entity = p.pool.legal_entity_id ?? '';
  const settings = useQuery({ ...settingsQuery(entity), enabled: !!entity && allowed('fin:Read') });
  const rules = statingRules(settings.data?.data);
  const lines = p.pool.lines ?? [];
  const [x, setX] = useState<PreviewForm>({ lines: p.first, method: '', houses: 'SAME', notUsed: [], manual: {}, reason: '' });
  const [forms, setForms] = useState<Readonly<Record<string, AttributionForm>>>({});
  const set = (patch: Partial<PreviewForm>) => setX((was) => ({ ...was, ...patch }));
  const rows = p.oneStep ? [] : attributionRows(p.pool, x.lines);
  const byHand = x.method === 'MANUAL';
  const kept = x.method === 'RETAINED';
  const live = housesInScope(p.pool, x.lines);
  const taking = takingPart(p.pool, x.lines[0] ?? 0, x);
  const methods = (of: readonly number[]) => previewMethods(p.pool, of, enums.options('fin.pool.method'));
  // a method the lines chosen now cannot be divided by together is given up
  const choose = (next: number[]) => set({ lines: next, ...(x.method && !methods(next).some((m) => m.value === x.method) ? { method: '' } : {}) });
  const one = lines.find((l) => l.line_no === x.lines[0]);
  const currency = one?.cost?.currency ?? '';
  const typed = taking.map((h) => amountOf(x.manual[h] ?? '', currency, digits));
  const sum = typed.every((a) => typeof a !== 'string') ? typed.reduce((t, a) => t + (typeof a === 'string' ? 0 : (a.minor ?? 0)), 0) : null;
  const attribution = (r: AttributionRow, patch: Partial<AttributionForm>) => setForms((was) => ({ ...was, [r.key]: { ...(was[r.key] ?? emptyAttribution), ...patch } }));
  return (
    <CommandDialog {...common(p, p.oneStep ? 'oneStep' : 'preview')} title={p.oneStep ? o.actions.oneStep : o.actions.preview} description={p.oneStep ? o.oneStepNote : o.previewNote}
      path={path(p.pool, p.oneStep ? 'apportion-in-one-step' : 'previews')} submitLabel={p.oneStep ? o.actions.oneStep : o.actions.preview}
      body={() => previewBody(p.pool, x, rows, forms, digits, rules, p.oneStep)}>
      <ChooseLines label={o.whichLines} lines={lines} keyOf={(l) => String(l.line_no)} chosen={new Set(x.lines.map(String))} onChange={(next) => choose(lines.map((l) => l.line_no ?? 0).filter((no) => next.has(String(no))))}
        text={(l) => <><span>{f.jobs.lineOf(l.line_no ?? 0, l.charge_code ?? '')}</span><span>{scopeText(l, p.pool.mode)}</span><MinorMoney m={l.cost} /><span className="text-idpxyz-textMuted">{enums.name('fin.pool.method', l.method)}</span></>} />
      <SelectField label={o.method} hint={byHand ? o.manualHint : kept ? o.retainedHint : undefined} value={x.method} onChange={(v) => set({ method: v })} empty={o.ownMethods} options={methods(x.lines)} />
      {!kept && (
        <SelectField label={o.houses} hint={x.houses === 'SAME' ? o.sameHint : undefined} value={x.houses} onChange={(v) => set({ houses: v as PreviewForm['houses'] })}
          options={[{ value: 'SAME', label: o.sameHouses }, { value: 'ALL', label: o.allHouses }, { value: 'SOME', label: o.someHouses }]} />
      )}
      {!kept && x.houses === 'SOME' && (
        <ChooseLines label={o.leaveOut} lines={live} keyOf={(h) => h} chosen={new Set(x.notUsed)} onChange={(next) => set({ notUsed: live.filter((h) => next.has(h)) })} text={(h) => <span>{h}</span>} />
      )}
      {byHand && x.lines.length === 1 && (
        <fieldset className="border border-idpxyz-border rounded px-3 pb-3 flex flex-col gap-2" aria-label={o.byHand}>
          <legend className="text-[14px] px-1">{o.byHandOf(currency)}</legend>
          {taking.map((h) => <TextField key={h} label={h} value={x.manual[h] ?? ''} onChange={(v) => set({ manual: { ...x.manual, [h]: v } })} required maxLength={24} />)}
          <p>{f.payables.sum}{zhCN.colon}{sum === null ? <span className="text-idpxyz-textMuted">{f.payables.sumLater}</span> : <MinorMoney m={{ currency, minor: sum }} />} · {o.lineCosts} <MinorMoney m={one?.cost} /></p>
          {rows.length > 0 && <p className="text-[13px] text-idpxyz-textMuted">{o.manualLess}</p>}
        </fieldset>
      )}
      {(byHand || kept) && <ReasonField value={x.reason} onChange={(v) => set({ reason: v })} maxLength={500} />}
      {rows.map((r) => <AttributionFields key={r.key} row={r} rules={rules} digits={digits} currency={lines.find((l) => l.line_no === r.line)?.cost?.currency ?? ''} form={forms[r.key] ?? emptyAttribution} set={(patch) => attribution(r, patch)} />)}
      {rows.length > 0 && <p className="text-[13px] text-idpxyz-textMuted">{o.restNote}</p>}
    </CommandDialog>
  );
}

function AttributionFields({ row, rules, digits, currency, form, set }: { row: AttributionRow; rules: StatingRules; digits: Digits; currency: string; form: AttributionForm; set: (patch: Partial<AttributionForm>) => void }) {
  const enums = useEnums();
  const title = o.houseOnLine(row.shipment, row.line);
  const open = !!row.pending || form.on;
  const needed = !row.pending || !mayStayUnstated(row, rules);
  return (
    <fieldset className="border border-idpxyz-border rounded px-3 pb-3 flex flex-col gap-2" aria-label={title}>
      <legend className="text-[14px] px-1">{title}</legend>
      {row.pending && <p>{(row.reference ? o.leftBefore : o.leftWith)(enums.name('fin.pool.end', row.pending.end))} <MinorMoney m={row.pending.amount} /></p>}
      {row.pending && !needed && <p className="text-[13px] text-idpxyz-textMuted">{o.mayStay}</p>}
      {row.moved && <p>{o.movedOut} <MinorMoney m={row.moved.amount} /></p>}
      {row.now && (
        <p>{o.statedNow}{zhCN.colon}{o.loss} <MinorMoney m={row.now.loss} />{zhCN.sep}{o.exception} <MinorMoney m={row.now.exception} />{row.now.party ? `${zhCN.sep}${enums.name('fin.pool.party', row.now.party)}` : ''}</p>
      )}
      {row.pending && row.now && <p className="text-amber-900">{furtherBack(row) ? o.stateAll : o.stateInstead}</p>}
      {!row.pending && (
        <label className="flex items-start gap-2 text-[14px]"><input type="checkbox" className="mt-1" checked={form.on} onChange={(e) => set({ on: e.target.checked, ...(e.target.checked ? formOf(row.now, digits) : {}) })} />{row.now ? o.correctIt : o.stateMoved}</label>
      )}
      {open && (
        <>
          <TextField label={o.loss} hint={o.lossHint(currency)} value={form.loss} onChange={(v) => set({ loss: v })} required={needed} maxLength={24} />
          <TextField label={o.exception} hint={o.exceptionHint(currency)} value={form.exception} onChange={(v) => set({ exception: v })} required={needed} maxLength={24} />
          <SelectField label={o.party} value={form.party} onChange={(v) => set({ party: v })} empty="" options={enums.options('fin.pool.party')} />
          <TextField label={o.partyReference} value={form.reference} onChange={(v) => set({ reference: v })} maxLength={200} />
          <TextField label={o.voucher} hint={rules.everyVoucher ? o.voucherAlways : o.voucherHint} value={form.voucher} onChange={(v) => set({ voucher: v })} required={rules.everyVoucher} maxLength={200} />
          <TextField label={zhCN.reason.label} hint={!row.now ? undefined : furtherBack(row) ? o.addingReason : o.correctionReason} value={form.reason} onChange={(v) => set({ reason: v })} maxLength={500} />
        </>
      )}
    </fieldset>
  );
}
