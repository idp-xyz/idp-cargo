import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { MinorMoney, newId, today } from '../../components/Lists';
import { IssuedNote, jobQuery, refreshFinance } from './jobs';
import { RequestFapiaoDialog } from './fapiao';
import { RecordReceiptDialog } from './receipts';
import { ChooseLines, JobLink, NoteLink, ShipmentLink, debtorFapiaoQuery, enc, fxText, latest, moneyColumn, taxText, type DebtorInvoice, type FinReceipt, type FreightJob } from './shared';

// 账单 (验收标准_阶段11_界面.md 二十一 7, 8): the page of a debit or credit note as FIN issued it, never changed after: its
// lines with their tax, what is settled and open, the credit notes that reversed it, the house document it bills on,
// marked when that document changed since; a credit note reverses its lines, a fapiao is asked for on it.

const f = zhCN.finance;
const n = zhCN.finance.notes;
type Line = components['schemas']['fin.DebtorInvoiceLine'];
type DocumentChange = components['schemas']['fin.DocumentChange'];

export function noteTone(state?: string): 'neutral' | 'info' | 'danger' {
  return state === 'ISSUED' ? 'info' : state === 'CANCELLED_BY_CREDIT_NOTE' ? 'danger' : 'neutral';
}

/** The legal entity's open debit notes whose house document changed after they were billed. */
export const changedDocumentsQuery = (entity: string) => ({
  queryKey: ['fin-notes', 'changed-documents', entity],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: DocumentChange[] }>(`/v1/fin/legal-entities/${enc(entity)}/debit-notes-on-changed-documents`, signal)).data.items ?? [],
  enabled: !!entity,
});

/** Where a due date comes from: the payment terms the note froze, or the invoice date without them. */
export function dueText(x: DebtorInvoice, name: (field: string, value?: string | null) => string): string {
  if (!x.terms_version) return n.dueNoTerms;
  return n.dueFrom(name('fin.terms.basis', x.payment_basis), x.payment_days ?? 0, x.terms_version);
}

/** The debit note's lines a credit note may still reverse: those whose charge line it bills now. */
export function reversible(note: DebtorInvoice, job: FreightJob): Set<number> {
  const billed = new Set<number>();
  for (const l of job.lines ?? []) {
    const v = latest(l.sell);
    if (v?.status === 'INVOICED' && v.invoice_id === note.invoice_id && v.invoice_line_no) billed.add(v.invoice_line_no);
  }
  return new Set((note.lines ?? []).map((l) => l.line_no ?? 0).filter((no) => billed.has(no)));
}

export function NotePage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['fin-note', id], queryFn: ({ signal }) => getJSON<DebtorInvoice>(`/v1/fin/debtor-invoices/${enc(id)}`, signal) });
  const x = q.data?.data;
  const changed = useQuery(changedDocumentsQuery(x?.kind === 'DEBIT_NOTE' ? (x.legal_entity_id ?? '') : ''));
  // the job says which lines are billed by this note still, and its revision is the one a credit note expects
  const mayCredit = x?.kind === 'DEBIT_NOTE' && x.state === 'ISSUED' && allowed('fin:IssueCreditNote') && allowed('fin:ReadProfit');
  const job = useQuery({ ...jobQuery(x?.job_id ?? ''), enabled: mayCredit });
  const [dialog, setDialog] = useState<null | 'credit' | 'fapiao' | 'receipt'>(null);
  const [notice, setNotice] = useState<string | null>(null); // the credit note just issued, by its number
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!x) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const debit = x.kind === 'DEBIT_NOTE';
  const issued = debit && x.state === 'ISSUED';
  const change = (changed.data ?? []).find((c) => c.invoice_id === x.invoice_id);
  const doc = x.document;
  const columns: Column<Line>[] = [
    { id: 'no', header: f.jobs.lineCols.no, accessorFn: (l) => l.line_no ?? 0, sortFn: 'basic' },
    { id: 'code', header: f.jobs.lineCols.code, accessorFn: (l) => l.charge_code ?? '' },
    moneyColumn('amount', n.lineCols.amount, (l) => l.amount),
    moneyColumn('invoiced', n.lineCols.invoiced, (l) => l.invoiced),
    moneyColumn('local', f.jobs.local, (l) => l.local),
    { id: 'fx', header: f.jobs.verCols.fx, enableSorting: false, accessorFn: (l) => fxText(l.fx, l.amount?.currency, x.local_total?.currency, enums.name) },
    { id: 'tax', header: n.lineCols.tax, accessorFn: (l) => taxText(l, enums.name) },
    { id: 'jobLine', header: n.lineCols.jobLine, accessorFn: (l) => l.job_line_no ?? 0, sortFn: 'basic' },
    ...(debit ? [] : [{ id: 'credits', header: n.lineCols.credits, accessorFn: (l: Line) => l.credits_line_no ?? 0, sortFn: 'basic' } as Column<Line>]),
  ];
  const closed = mayCredit && !!job.data && job.data.data.state !== 'OPEN'; // FIN takes no credit note until the job is reopened
  const content = () => (
    <>
      {notice && <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2"><IssuedNote number={notice} job={job.data?.data} /></p>}
      {change && <p role="status" className="mb-4 rounded border border-amber-300 bg-amber-50 text-amber-900 px-3 py-2">{n.documentChanged(enums.name('fin.document.change', change.change), change.billed?.number ?? '', change.billed?.version ?? 0, change.current?.number ?? '', change.current?.version ?? 0)}</p>}
      {closed && <p role="status" className="mb-4 text-idpxyz-textMuted">{n.jobNotOpen}</p>}
      {mayCredit && job.isError && <ProblemView error={job.error} onRetry={() => void job.refetch()} />}
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [n.cols.kind, enums.name('fin.note.kind', x.kind)],
          [n.cols.debtor, <Link key="d" to="/receivables/$id" params={{ id: x.debtor_party_id ?? '' }} search={{ entity: x.legal_entity_id } as Record<string, unknown>} className="text-idpxyz-accent underline">{x.debtor_party_id}</Link>],
          [n.title, x.billing_profile?.title ? zhCN.withNote(x.billing_profile.title, x.billing_profile.taxpayer_number || enums.name('fin.buyer.kind', x.billing_profile.buyer_kind)) : <Unset />],
          [f.jobs.cols.legalEntity, x.legal_entity_id],
          [n.job, allowed('fin:ReadProfit') ? <JobLink key="j" id={x.job_id} /> : x.job_id],
          [n.cols.shipment, <ShipmentLink key="s" id={x.shipment_id} />],
          [n.cols.date, x.invoice_date],
          ...(debit ? [[n.cols.due, f.withWhy(x.due_date ?? '', dueText(x, enums.name))] as [string, ReactNode]] : []),
          [n.cols.total, <MinorMoney key="t" m={x.total} />],
          ...(x.local_total?.currency !== x.currency ? [[f.jobs.local, <MinorMoney key="l" m={x.local_total} />] as [string, ReactNode]] : []),
          ...(debit ? [[n.settled, <MinorMoney key="p" m={x.settled} />], [n.cols.open, <MinorMoney key="o" m={x.open} />]] as Array<[string, ReactNode]> : []),
          ...(x.credits_invoice_id ? [[n.credits, <NoteLink key="c" id={x.credits_invoice_id} />], [n.effect, x.write_off ? n.writeOff : n.rebill], [zhCN.reason.label, x.reason ?? '']] as Array<[string, ReactNode]> : []),
          ...(debit ? [[n.document, doc?.document_id
            ? <Link key="doc" to="/documents/$id" params={{ id: doc.document_id }} className="text-idpxyz-accent underline">{n.documentOf(doc.number ?? '', doc.version ?? 0, doc.master_number ?? '')}</Link> : <Unset key="doc" />] as [string, ReactNode]] : []),
          [n.issuedBy, <span key="b">{who(x.issued_by)} · <DateTime at={x.issued_at} /></span>],
        ]} />
      </Section>
      <Section title={n.lines}><DataTable caption={n.lines} columns={columns} rows={x.lines ?? []} rowKey={(l) => String(l.line_no)} /></Section>
      <Section title={n.taxes}>
        <DataTable<components['schemas']['fin.TaxTotal']> caption={n.taxes} rows={x.tax_totals ?? []} rowKey={(t) => `${t.treatment}-${t.rate_bp}`}
          columns={[
            { id: 'tax', header: n.lineCols.tax, accessorFn: (t) => taxText(t, enums.name) },
            moneyColumn('amount', n.lineCols.invoiced, (t) => t.amount),
            moneyColumn('local', f.jobs.local, (t) => t.local),
          ]} />
      </Section>
      {debit && (
        <Section title={n.creditNotes}>
          {(x.credit_notes ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{n.noCreditNotes}</p>
            : <ul className="flex flex-col gap-1">{(x.credit_notes ?? []).map((c) => <li key={c}><NoteLink id={c} /></li>)}</ul>}
        </Section>
      )}
      {debit && (
        <Section title={n.settlements}>
          <DataTable<components['schemas']['fin.InvoiceSettlement']> caption={n.settlements} rows={x.settlements ?? []} rowKey={(s) => `${s.receipt_id}-${s.allocation_no}`}
            columns={[
              { id: 'receipt', header: n.receipt, accessorFn: (s) => s.receipt_id ?? '', cell: (c) => <Link to="/receipts/$id" params={{ id: c.row.original.receipt_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.receipt_id}</Link> },
              { id: 'date', header: n.settledOn, accessorFn: (s) => s.date ?? '' },
              moneyColumn('amount', n.lineCols.invoiced, (s) => s.amount),
            ]} />
        </Section>
      )}
      {debit && <FapiaoOfNote note={x} />}
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/receivables', label: f.receivables.title }} title={x.number ?? id} subtitle={zhCN.withNote(x.debtor_party_id ?? '', x.legal_entity_id ?? '')}
        status={<Tag tone={noteTone(x.state)}>{enums.name('fin.note.state', x.state)}</Tag>}
        actions={[
          mayCredit && job.data && !closed && <Button key="credit" variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setDialog('credit'); }}>{n.credit}</Button>,
          x.kind === 'DEBIT_NOTE' && (x.open?.minor ?? 0) > 0 && allowed('fin:RecordDebtorReceipt') && <Button key="receipt" variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setDialog('receipt'); }}>{zhCN.settlement.receipts.record}</Button>,
          issued && allowed('fin:RequestFapiao') && <Button key="fapiao" variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setDialog('fapiao'); }}>{f.fapiao.request}</Button>,
        ]}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {dialog === 'credit' && job.data && <CreditNoteDialog note={x} job={job.data.data} revision={job.data.etag} onReload={() => void job.refetch()} onClose={() => setDialog(null)} onDone={(r) => { setNotice(r.number ?? ''); setDialog(null); refreshFinance(qc); }} />}
      {dialog === 'receipt' && <RecordReceiptDialog entity={x.legal_entity_id ?? ''} debtor={x.debtor_party_id ?? ''} currency={x.currency} onClose={() => setDialog(null)} />}
      {dialog === 'fapiao' && <RequestFapiaoDialog entity={x.legal_entity_id ?? ''} debtor={x.debtor_party_id ?? ''} note={x} onClose={() => setDialog(null)} />}
    </>
  );
}

function FapiaoOfNote({ note }: { note: DebtorInvoice }) {
  const enums = useEnums();
  const q = useQuery(debtorFapiaoQuery(note.legal_entity_id ?? '', note.debtor_party_id ?? ''));
  const rows = (q.data ?? []).filter((r) => (r.notes ?? []).some((c) => c.invoice_id === note.invoice_id));
  return (
    <Section title={f.fapiao.title}>
      {q.isError ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : (
        <DataTable caption={f.fapiao.title} rows={rows} rowKey={(r) => r.fapiao_id ?? ''}
          columns={[
            { id: 'id', header: f.fapiao.cols.id, accessorFn: (r) => r.fapiao_id ?? '', cell: (c) => <Link to="/fapiao/$id" params={{ id: c.row.original.fapiao_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.fapiao_id}</Link> },
            { id: 'number', header: f.fapiao.cols.number, accessorFn: (r) => r.issued?.number ?? '' },
            { id: 'state', header: f.fapiao.cols.state, accessorFn: (r) => enums.name('fin.fapiao.state', r.state) },
          ]} />
      )}
    </Section>
  );
}

// --- a credit note ---

function CreditNoteDialog({ note, job, revision, onReload, onClose, onDone }: {
  note: DebtorInvoice; job: FreightJob; revision: string | null; onReload: () => void; onClose: () => void; onDone: (r: FinReceipt) => void;
}) {
  const [invoice] = useState(() => newId('CN'));
  const may = reversible(note, job);
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [effect, setEffect] = useState('');
  const [reason, setReason] = useState('');
  const picked = (note.lines ?? []).map((l) => l.line_no ?? 0).filter((no) => may.has(no) && chosen.has(String(no)));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={f.titled(n.credit, note.number ?? '')} description={n.creditNote} path={`/v1/fin/jobs/${enc(note.job_id ?? '')}/credit-notes`} subject={note.invoice_id}
      revision={revision} onReload={onReload} onDone={(a: Answer<unknown>) => onDone(a.data as FinReceipt)}
      body={() => {
        if (picked.length === 0) return n.chooseLines;
        if (!effect) return zhCN.command.required(n.effect);
        return reasonProblem(reason) ?? { invoice_id: invoice, debit_note_id: note.invoice_id, line_nos: picked, reason: reason.trim(), write_off: effect === 'WRITE_OFF', invoice_date: today() };
      }}>
      <ChooseLines label={n.linesToReverse} lines={note.lines ?? []} keyOf={(l) => String(l.line_no)} chosen={chosen} onChange={setChosen}
        text={(l) => <><span>{f.jobs.lineOf(l.line_no ?? 0, l.charge_code ?? '')}</span><MinorMoney m={l.invoiced} /></>} why={(l) => (may.has(l.line_no ?? 0) ? null : n.reversedAlready)} />
      <SelectField label={n.effect} hint={effect === 'WRITE_OFF' ? n.writeOffHint : effect === 'REBILL' ? n.rebillHint : undefined} value={effect} onChange={setEffect} empty="" options={[{ value: 'REBILL', label: n.rebill }, { value: 'WRITE_OFF', label: n.writeOff }]} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}
