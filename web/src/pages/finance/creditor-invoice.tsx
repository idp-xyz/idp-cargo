import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { MinorMoney, majorText, useCurrencyDigits } from '../../components/Lists';
import { refreshFinance } from './jobs';
import { AccrualWhere, NoRight, accrualsQuery, creditorTone, type OpenAccrual } from './payables';
import { amountOf, enc, fxText, moneyColumn, reread } from './shared';

// 供应商发票 (验收标准_阶段11_界面.md 二十二 8 to 11): one supplier's invoice as recorded, its lines matched to the accruals of
// jobs and pools, the variance FIN computed and its approval by another person, its disputes and its cancellation. The
// page adds the matches of a line up only to say what is left of it; FIN converts, compares and decides.

const f = zhCN.finance;
const p = zhCN.finance.payables;
const i = zhCN.finance.creditorInvoice;
type Invoice = components['schemas']['fin.CreditorInvoice'];
type Line = components['schemas']['fin.CreditorInvoiceLine'] & { no: number };
type Match = components['schemas']['fin.CreditorInvoiceMatch'];
type Dispute = components['schemas']['fin.CreditorInvoiceDispute'];
type Payment = components['schemas']['fin.CreditorInvoicePayment'];
type Dialog = null | 'match' | 'approve' | 'dispute' | 'resolve' | 'cancel';

export const creditorInvoiceQuery = (id: string) => ({
  queryKey: ['fin-creditor-invoice', id],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Invoice>(`/v1/fin/creditor-invoices/${enc(id)}`, signal),
});

/** What may be done with an invoice by its state: FIN's rules, which decide. A matched one is disputed before it is
 * cancelled, one paid in part is not cancelled. */
export function invoiceSteps(x: Invoice): { match: boolean; approve: boolean; dispute: boolean; resolve: boolean; cancel: boolean } {
  const s = x.state;
  return { match: s === 'RECORDED', approve: s === 'MATCHED' && !!x.awaiting_approval, dispute: s === 'RECORDED' || s === 'MATCHED', resolve: s === 'DISPUTED',
    cancel: (s === 'RECORDED' || s === 'DISPUTED') && !x.paid?.minor };
}

export function CreditorInvoicePage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const allowed = useCan();
  if (!allowed('fin:ReadProfit')) return <NoRight title={id} />;
  return <InvoiceDetail id={id} />;
}

function InvoiceDetail({ id }: { id: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const me = useActor();
  const qc = useQueryClient();
  const q = useQuery(creditorInvoiceQuery(id));
  const [dialog, setDialog] = useState<Dialog>(null);
  const [notice, setNotice] = useState<Exclude<Dialog, null> | null>(null);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const may = invoiceSteps(x);
  const mine = !!x.matched_by && x.matched_by === me;
  const ownAllowed = allowed('fin:ApproveOwnCostVariance');
  const action = (label: string, perm: string, d: Exclude<Dialog, null>, when: boolean) =>
    when && allowed(perm) ? <Button key={d} variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setDialog(d); }}>{label}</Button> : null;
  const lines: Line[] = (x.lines ?? []).map((l, k) => ({ ...l, no: k + 1 }));
  // a cancelled invoice keeps the dispute it was cancelled in without an end of its own: the cancellation ended it
  const open = x.state === 'DISPUTED' ? (x.disputes ?? []).find((d) => !d.resolved_by) : undefined;
  const byCancel = (d: Dispute) => x.state === 'CANCELLED' && !d.resolved_by;
  const content = () => (
    <>
      {notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{notice === 'match' && x.awaiting_approval ? i.matchedAwaiting : i.done[notice]}</p>}
      {x.awaiting_approval && <p role="status" className="mb-4 rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">{mine && !ownAllowed ? i.awaitingOther(who(x.matched_by)) : i.awaitingApproval(who(x.matched_by))}</p>}
      {open && <p role="status" className="mb-4 rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">{i.disputedFor(open.reason ?? '')}</p>}
      {x.state === 'MATCHED' && allowed('fin:CancelCreditorInvoice') && <p className="mb-4 text-idpxyz-textMuted">{i.disputeFirst}</p>}
      {x.state === 'DISPUTED' && !!x.paid?.minor && allowed('fin:CancelCreditorInvoice') && <p className="mb-4 text-idpxyz-textMuted">{i.paidFirst}</p>}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [p.cols.creditor, x.creditor_party_id],
          [f.jobs.cols.legalEntity, x.legal_entity_id],
          [p.cols.number, x.supplier_invoice_no],
          [p.cols.date, x.invoice_date],
          [p.taxKind, x.tax_document_kind ? zhCN.withNote(enums.name('fin.creditor.tax_document', x.tax_document_kind), x.tax_document_number ?? '') : <Unset key="t" />],
          [p.cols.total, <strong key="s"><MinorMoney m={x.total} /></strong>],
          [p.paid, <MinorMoney key="p" m={x.paid} />],
          [p.cols.open, <MinorMoney key="o" m={x.open} />],
          [p.cols.recorded, <span key="r">{who(x.recorded_by)} · <DateTime at={x.recorded_at} /></span>],
          ...(x.matched_by ? [[i.matchedBy, <span key="m">{who(x.matched_by)} · <DateTime at={x.matched_at} /></span>] as [string, ReactNode]] : []),
          ...(x.approval_required ? [[i.threshold, x.threshold_version ? i.thresholdVersion(x.threshold_version) : i.noThreshold] as [string, ReactNode]] : []),
          ...(x.approved_by ? [[i.approval, <span key="a">{who(x.approved_by)} · <DateTime at={x.approved_at} /> · {x.approval_reason}{x.self_approved && <> <Tag tone="warning">{i.selfApproved}</Tag></>}</span>] as [string, ReactNode]] : []),
          ...(x.state === 'CANCELLED' ? [[i.cancelled, <span key="c">{enums.name('fin.creditor.cancel', x.cancel_kind)} · {x.cancel_reason} · {who(x.cancelled_by)} · <DateTime at={x.cancelled_at} /></span>] as [string, ReactNode]] : []),
          ...(x.correction?.number ? [[i.correction, zhCN.withNote(enums.name('fin.creditor.correction', x.correction.kind), x.correction.number)] as [string, ReactNode]] : []),
        ]} />
      </Section>
      <Section title={i.lines}>
        <DataTable<Line> caption={i.lines} rows={lines} rowKey={(l) => String(l.no)}
          columns={[
            { id: 'no', header: f.jobs.lineCols.no, accessorFn: (l) => l.no, sortFn: 'basic' },
            { id: 'code', header: f.jobs.lineCols.code, accessorFn: (l) => l.charge_code ?? '' },
            { id: 'description', header: i.description, accessorFn: (l) => l.description ?? '' },
            { id: 'ref', header: p.lineRef, accessorFn: (l) => l.supplier_ref ?? '' },
            moneyColumn('amount', p.lineAmount, (l) => ({ currency: x.currency, minor: l.amount })),
          ]} />
      </Section>
      <Section title={i.matches}>
        {(x.matches ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{i.notMatched}</p> : <MatchesTable x={x} />}
      </Section>
      {(x.disputes ?? []).length > 0 && (
        <Section title={i.disputes}>
          <DataTable<Dispute> caption={i.disputes} rows={x.disputes ?? []} rowKey={(d) => String(d.dispute_no)}
            columns={[
              { id: 'no', header: f.jobs.history.no, accessorFn: (d) => d.dispute_no ?? 0, sortFn: 'basic' },
              { id: 'reason', header: zhCN.reason.label, accessorFn: (d) => d.reason ?? '' },
              { id: 'by', header: f.jobs.verCols.by, accessorFn: (d) => who(d.by) },
              { id: 'at', header: f.jobs.verCols.at, accessorFn: (d) => d.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
              { id: 'end', header: i.endedWith, accessorFn: (d) => (byCancel(d) ? i.endedByCancel : (d.resolve_reason ?? '')) },
              { id: 'endBy', header: i.endedBy, accessorFn: (d) => (byCancel(d) ? (who(x.cancelled_by)) : (who(d.resolved_by))) },
              { id: 'endAt', header: i.endedAt, accessorFn: (d) => d.resolved_at ?? '', cell: (c) => (byCancel(c.row.original) ? <DateTime at={x.cancelled_at} /> : c.row.original.resolved_by ? <DateTime at={c.row.original.resolved_at} /> : <Tag tone="warning">{i.stillOpen}</Tag>) },
            ]} />
        </Section>
      )}
      <Section title={i.payments}>
        <p className="text-[13px] text-idpxyz-textMuted">{i.payHint} <Link to="/payments" search={{ creditor: x.creditor_party_id, entity: x.legal_entity_id } as Record<string, unknown>} className="text-idpxyz-accent underline">{zhCN.settlement.payments.toList}</Link></p>
        <DataTable<Payment> caption={i.payments} rows={x.payments ?? []} rowKey={(y) => `${y.payment_id}-${y.allocation_no}`}
          columns={[
            { id: 'payment', header: i.payment, accessorFn: (y) => y.payment_id ?? '', cell: (c) => <Link to="/payments/$id" params={{ id: c.row.original.payment_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.payment_id}</Link> },
            { id: 'date', header: f.notes.settledOn, accessorFn: (y) => y.date ?? '' },
            moneyColumn('amount', p.lineAmount, (y) => y.amount),
          ]} />
      </Section>
    </>
  );
  const close = () => setDialog(null);
  const common = (path: string, what: Exclude<Dialog, null>) => ({
    open: true, onOpenChange: (v: boolean) => { if (!v) close(); }, path: `/v1/fin/creditor-invoices/${enc(id)}/${path}`, revision: q.data.etag, onReload: () => reread(q.refetch),
    onDone: () => { setNotice(what); close(); refreshFinance(qc); },
  });
  return (
    <>
      <DetailPage back={{ to: '/payables', label: p.title }} title={x.supplier_invoice_no ?? id} subtitle={zhCN.withNote(x.creditor_party_id ?? '', id)}
        status={<><Tag tone={creditorTone(x.state)}>{enums.name('fin.creditor.state', x.state)}</Tag>{x.awaiting_approval && <Tag tone="warning">{p.awaiting}</Tag>}</>}
        actions={[
          action(i.actions.match, 'fin:MatchCreditorInvoice', 'match', may.match),
          action(i.actions.approve, 'fin:ApproveCostVariance', 'approve', may.approve && (!mine || ownAllowed)),
          action(i.actions.dispute, 'fin:DisputeCreditorInvoice', 'dispute', may.dispute),
          action(i.actions.resolve, 'fin:ResolveCreditorInvoiceDispute', 'resolve', may.resolve),
          action(i.actions.cancel, 'fin:CancelCreditorInvoice', 'cancel', may.cancel),
        ]}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {dialog === 'match' && <MatchDialog x={x} common={common('match', 'match')} />}
      {dialog === 'approve' && <ReasonDialog common={common('approve-variance', 'approve')} title={i.actions.approve} description={mine ? i.approveOwnNote : i.approveNote}><MatchesTable x={x} brief /></ReasonDialog>}
      {dialog === 'dispute' && <ReasonDialog common={common('dispute', 'dispute')} title={i.actions.dispute} description={i.disputeNote} />}
      {dialog === 'resolve' && <ReasonDialog common={common('resolve-dispute', 'resolve')} title={i.actions.resolve} description={i.resolveNote} />}
      {dialog === 'cancel' && <CancelDialog x={x} common={common('cancel', 'cancel')} />}
    </>
  );
}

type Common = { open: boolean; onOpenChange: (v: boolean) => void; path: string; revision: string | null; onReload: () => Promise<string | null>; onDone: () => void };

function ReasonDialog({ common, title, description, children }: { common: Common; title: string; description: string; children?: ReactNode }) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={title} description={description} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
      {children}
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

/** An invoice's matches as FIN wrote them: the accrual with its figures then, the amount in both currencies, and for a
 * final match the variance. */
function MatchesTable({ x, brief = false }: { x: Invoice; brief?: boolean }) {
  const enums = useEnums();
  const functional = x.matches?.[0]?.local?.currency;
  const variance = (m: Match) => (!m.final ? <span className="text-idpxyz-textMuted">{i.moreToCome}</span> : (
    <span className="flex flex-col"><MinorMoney m={m.variance} />{m.variance?.currency !== m.variance_local?.currency && <span className="text-[13px] text-idpxyz-textMuted">{f.jobs.local} <MinorMoney m={m.variance_local} /></span>}</span>));
  const columns: Column<Match>[] = [
    { id: 'line', header: i.mCols.line, accessorFn: (m) => m.line_no ?? 0, sortFn: 'basic' },
    { id: 'target', header: i.mCols.target, accessorFn: (m) => m.target?.id ?? '', cell: (c) => <AccrualWhere a={c.row.original} /> },
    moneyColumn('amount', i.mCols.amount, (m) => m.amount),
    ...(brief ? [] : [
      moneyColumn<Match>('local', f.jobs.local, (m) => m.local),
      { id: 'fx', header: f.jobs.verCols.fx, enableSorting: false, accessorFn: (m: Match) => fxText(m.fx, x.currency, functional, enums.name) } as Column<Match>,
      moneyColumn<Match>('prior', i.mCols.prior, (m) => m.prior),
    ]),
    moneyColumn('accrual', i.mCols.accrual, (m) => m.accrual),
    { id: 'variance', header: i.mCols.variance, enableSorting: false, accessorFn: () => '', cell: (c) => variance(c.row.original) },
    ...(brief ? [] : [{ id: 'reason', header: zhCN.reason.label, accessorFn: (m: Match) => m.reason ?? '' } as Column<Match>]),
  ];
  return <DataTable caption={i.matches} columns={columns} rows={x.matches ?? []} rowKey={(m) => String(m.match_no)} />;
}

// --- matching ---

export const accrualKey = (a: OpenAccrual) => `${a.target?.kind}|${a.target?.id}|${a.target?.line_no}`;

/** One accrual chosen for one line: the amount typed and whether it closes the accrual. */
export interface MatchForm { line: number; amount: string; final: boolean; reason: string }

/** Whether an accrual may take a part of an invoice: in its currency; else it is revised into it first. */
export function matchable(a: OpenAccrual, currency?: string): boolean {
  return !!a.amount?.currency && a.amount.currency === currency;
}

/** What a line still has to be matched, below zero when too much is; nothing while an amount typed is none. */
export function leftOfLine(line: Line, chosen: Readonly<Record<string, MatchForm>>, currency: string, digits: (c: string) => number | undefined): number | null {
  let left = line.amount ?? 0;
  for (const m of Object.values(chosen)) {
    if (m.line !== line.no) continue;
    const a = amountOf(m.amount, currency, digits);
    if (typeof a === 'string') return null;
    left -= a.minor ?? 0;
  }
  return left;
}

/** The matches as FIN takes them: each line matched in full, each accrual once, one not closed taking no more than it has
 * open, and a reason where the charge codes differ. */
export function matchBody(lines: Line[], accruals: OpenAccrual[], chosen: Readonly<Record<string, MatchForm>>, currency: string, digits: (c: string) => number | undefined): Record<string, unknown> | string {
  const matches: Record<string, unknown>[] = [];
  for (const line of lines) {
    const mine = accruals.filter((a) => chosen[accrualKey(a)]?.line === line.no);
    if (mine.length === 0) return i.lineUnmatched(line.no);
    for (const a of mine) {
      const m = chosen[accrualKey(a)]!;
      const where = i.toOf(line.no, a.target?.id ?? '', a.target?.line_no ?? 0);
      const amount = amountOf(m.amount, currency, digits);
      if (typeof amount === 'string') return f.titled(where, amount);
      if ((amount.minor ?? 0) <= 0) return f.titled(where, p.aboveZero);
      if (!m.final && (amount.minor ?? 0) > (a.open?.minor ?? 0)) return f.titled(where, i.exceeds);
      if (a.charge_code !== line.charge_code && !m.reason.trim()) return f.titled(where, i.codeReason(line.charge_code ?? '', a.charge_code ?? ''));
      matches.push({ line_no: line.no, target: a.target, amount: amount.minor, final: m.final, ...(m.reason.trim() ? { reason: m.reason.trim() } : {}) });
    }
    const left = leftOfLine(line, chosen, currency, digits);
    if (left !== 0) return i.lineNotEven(line.no);
  }
  return { matches };
}

function MatchDialog({ x, common }: { x: Invoice; common: Common }) {
  const digits = useCurrencyDigits();
  const currency = x.currency ?? '';
  const q = useQuery(accrualsQuery(x.legal_entity_id ?? '', x.creditor_party_id ?? ''));
  const [picked, setPicked] = useState<Readonly<Record<string, MatchForm>>>({});
  const lines: Line[] = (x.lines ?? []).map((l, k) => ({ ...l, no: k + 1 }));
  const all = q.data ?? [];
  const fits = all.filter((a) => matchable(a, currency));
  const others = all.filter((a) => !matchable(a, currency));
  // an accrual matched by somebody else since the opening is no longer offered, and counts no more
  const chosen = Object.fromEntries(fits.map(accrualKey).filter((k) => picked[k]).map((k) => [k, picked[k]!]));
  const d = digits(currency);
  const set = (key: string, m: MatchForm | null) => setPicked((was) => { const next = { ...was }; if (m) next[key] = m; else delete next[key]; return next; });
  /** What a newly ticked accrual starts with: the rest of the line; it closes the accrual when that takes all of it. */
  const start = (line: Line, a: OpenAccrual): MatchForm => {
    const left = Math.max(0, leftOfLine(line, chosen, currency, digits) ?? 0);
    return { line: line.no, amount: d === undefined ? '' : majorText(left, d), final: left >= (a.open?.minor ?? 0), reason: '' };
  };
  return (
    <CommandDialog {...common} onReload={async () => (await Promise.all([common.onReload(), q.refetch({ throwOnError: true })]))[0]} title={f.titled(i.actions.match, x.supplier_invoice_no ?? '')} description={i.matchNote}
      body={() => (q.isPending ? zhCN.states.loading : matchBody(lines, fits, chosen, currency, digits))}>
      {q.isError && <ProblemView error={q.error} onRetry={() => void q.refetch()} />}
      {q.isSuccess && fits.length === 0 && <p role="status">{i.noAccruals(currency)}</p>}
      {lines.map((line) => {
        const left = leftOfLine(line, chosen, currency, digits);
        return (
          <fieldset key={line.no} className="border border-idpxyz-border rounded px-3 pb-3 flex flex-col gap-2" aria-label={i.lineOf(line.no, line.charge_code ?? '')}>
            <legend className="text-[14px] px-1">{i.lineOf(line.no, line.charge_code ?? '')} <MinorMoney m={{ currency, minor: line.amount }} />{line.supplier_ref && ` · ${line.supplier_ref}`}</legend>
            {fits.map((a) => {
              const key = accrualKey(a);
              const m = chosen[key];
              if (m && m.line !== line.no) return null; // an accrual takes one line of the invoice
              const of = i.toOf(line.no, a.target?.id ?? '', a.target?.line_no ?? 0);
              return (
                <div key={key} className="flex flex-col gap-2">
                  <label className="flex items-start gap-2 text-[14px]">
                    <input type="checkbox" className="mt-1" checked={!!m} onChange={(e) => set(key, e.target.checked ? start(line, a) : null)} />
                    <span className="flex flex-wrap gap-x-3">
                      <span>{a.reference} · {a.target?.id} {p.lineNo(a.target?.line_no ?? 0)}</span><span>{a.charge_code}</span>
                      <span>{p.accCols.open} <MinorMoney m={a.open} /></span>
                      {!a.creditor_party_id && <span className="text-idpxyz-textMuted">{f.jobs.noCreditor}</span>}
                    </span>
                  </label>
                  {m && (
                    <div className="ml-6 flex flex-col gap-2" role="group" aria-label={of}>
                      <TextField label={i.matchAmount} value={m.amount} onChange={(v) => set(key, { ...m, amount: v })} required maxLength={24} />
                      <SelectField label={i.after} hint={m.final ? i.finalHint : i.moreHint} value={m.final ? 'FINAL' : 'MORE'} onChange={(v) => set(key, { ...m, final: v === 'FINAL' })}
                        options={[{ value: 'FINAL', label: i.final }, { value: 'MORE', label: i.more }]} />
                      {a.charge_code !== line.charge_code && <TextField label={zhCN.reason.label} hint={i.codeReason(line.charge_code ?? '', a.charge_code ?? '')} value={m.reason} onChange={(v) => set(key, { ...m, reason: v })} required maxLength={500} />}
                    </div>
                  )}
                </div>
              );
            })}
            <p className={left === 0 ? '' : 'text-amber-900'}>{left === null ? p.sumLater : left === 0 ? i.even : left > 0 ? <>{i.left} <MinorMoney m={{ currency, minor: left }} /></> : <>{i.over} <MinorMoney m={{ currency, minor: -left }} /></>}</p>
          </fieldset>
        );
      })}
      {others.length > 0 && (
        <div>
          <p className="text-idpxyz-textMuted">{i.otherCurrencies(currency)}</p>
          <ul className="list-disc pl-6">{others.map((a) => <li key={accrualKey(a)}>{a.reference} · {a.charge_code} · <MinorMoney m={a.open} /> · <AccrualWhere a={a} /></li>)}</ul>
        </div>
      )}
      <p className="text-[13px] text-idpxyz-textMuted">{i.varianceBy}</p>
    </CommandDialog>
  );
}

// --- cancelling ---

/** The kinds of the supplier's document that correct an invoice with this tax document (FIN's rule). */
export function correctionKinds(taxKind?: string): string[] {
  if (taxKind === 'SPECIAL_FAPIAO') return ['RED_LETTER_SPECIAL_FAPIAO'];
  if (taxKind === 'ORDINARY_FAPIAO') return ['RED_LETTER_ORDINARY_FAPIAO'];
  return ['CREDIT_NOTE', 'CORRECTED_INVOICE', 'REPLACEMENT_INVOICE'];
}

/** A cancellation's body: our own entry's error names no document, the supplier's correction names it. */
export function cancelBody(kind: string, doc: { kind: string; number: string }, reason: string): Record<string, unknown> | string {
  if (!kind) return zhCN.command.required(i.cancelKind);
  if (kind === 'CARRIER_CORRECTION' && !doc.kind) return zhCN.command.required(i.correctionKind);
  if (kind === 'CARRIER_CORRECTION' && !doc.number.trim()) return zhCN.command.required(i.correctionNumber);
  return reasonProblem(reason) ?? { kind, reason: reason.trim(), ...(kind === 'CARRIER_CORRECTION' ? { correction: { kind: doc.kind, number: doc.number.trim() } } : {}) };
}

function CancelDialog({ x, common }: { x: Invoice; common: Common }) {
  const enums = useEnums();
  const kinds = correctionKinds(x.tax_document_kind);
  const [kind, setKind] = useState('');
  const [doc, setDoc] = useState({ kind: kinds.length === 1 ? kinds[0]! : '', number: '' });
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={i.actions.cancel} description={i.cancelNote} body={() => cancelBody(kind, doc, reason)}>
      <SelectField label={i.cancelKind} value={kind} onChange={setKind} empty="" options={enums.options('fin.creditor.cancel')} />
      {kind === 'CARRIER_CORRECTION' && (
        <>
          <SelectField label={i.correctionKind} hint={i.correctionHint} value={doc.kind} onChange={(v) => setDoc({ ...doc, kind: v })} empty={kinds.length === 1 ? undefined : ''} options={enums.options('fin.creditor.correction').filter((o) => kinds.includes(o.value))} />
          <TextField label={i.correctionNumber} value={doc.number} onChange={(v) => setDoc({ ...doc, number: v })} required maxLength={64} />
        </>
      )}
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}
