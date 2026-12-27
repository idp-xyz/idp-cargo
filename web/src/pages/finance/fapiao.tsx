import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON, type Answer } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { EntityField, EntityFilter, FilterSelect, ListLayout, MinorMoney, newId, today, useCurrencyDigits, useEntityFilter, usePaged } from '../../components/Lists';
import { refreshFinance } from './jobs';
import { ChooseLines, NoteLink, csvAmount, debtorFapiaoQuery, enc, maskedAccount, moneyColumn, referenceProblem, taxText, useDebtors, withValue, type FapiaoRecord, type FinReceipt } from './shared';

// 发票 (验收标准_阶段11_界面.md 二十一 9): the records of the fapiao asked of the national platform on debit notes: asked
// for, issued with the platform's number, failed with the reason, or reversed by a red-letter fapiao. FIN states the
// amounts and the tax; the platform's answer is recorded by a person (or the worker) with its evidence.

const f = zhCN.finance;
const p = zhCN.finance.fapiao;
type Row = components['schemas']['fin.FapiaoSummary'];
type NoteList = components['schemas']['fin.DebtorInvoiceList'];
type NoteRow = components['schemas']['fin.DebtorInvoiceSummary'];

export function fapiaoTone(state?: string): 'neutral' | 'info' | 'danger' | 'warning' {
  return state === 'ISSUED' ? 'info' : state === 'FAILED' ? 'danger' : state === 'REQUESTED' ? 'warning' : 'neutral';
}

export interface FapiaoSearch {
  entity?: string;
  debtor?: string;
  state?: string;
}

export function fapiaoParams(s: FapiaoSearch, entity: string): Record<string, string> {
  return { legal_entity_id: entity, debtor_party_id: s.debtor ?? '', state: s.state ?? '' };
}

export const fapiaoCSVHeader = [p.cols.id, p.cols.number, p.cols.type, p.cols.debtor, p.cols.buyer, f.jobs.cols.legalEntity, f.fields.currency, p.cols.gross, p.cols.vat, p.cols.state, p.cols.requested, p.cols.failed];
export function fapiaoCSVCells(x: Row, name: (field: string, value?: string | null) => string, digits: (c: string) => number | undefined): unknown[] {
  return [x.fapiao_id, x.number, name('fin.fapiao.type', x.type), x.debtor_party_id, x.buyer_title, x.legal_entity_id, x.gross?.currency, csvAmount(x.gross, digits), csvAmount(x.vat, digits), name('fin.fapiao.state', x.state), x.requested_at, x.fail_reason];
}

export function FapiaoListPage() {
  const search = useSearch({ strict: false }) as FapiaoSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const digits = useCurrencyDigits();
  const allowed = useCan();
  const current = useLegalEntity();
  const entity = useEntityFilter(search.entity);
  const debtors = useDebtors();
  const [asking, setAsking] = useState(false);
  const list = usePaged<Row>('fin-fapiao-list', '/v1/fin/fapiao-summaries', fapiaoParams(search, entity.value));
  const set = (patch: Partial<FapiaoSearch>) => void navigate({ to: '/fapiao', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const columns: Column<Row>[] = [
    { id: 'id', header: p.cols.id, accessorFn: (x) => x.fapiao_id ?? '', cell: (c) => <Link to="/fapiao/$id" params={{ id: c.row.original.fapiao_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.fapiao_id}</Link> },
    { id: 'number', header: p.cols.number, accessorFn: (x) => x.number ?? '' },
    { id: 'type', header: p.cols.type, accessorFn: (x) => enums.name('fin.fapiao.type', x.type) },
    { id: 'debtor', header: p.cols.debtor, accessorFn: (x) => x.debtor_party_id ?? '' },
    { id: 'buyer', header: p.cols.buyer, accessorFn: (x) => x.buyer_title ?? '' },
    moneyColumn('gross', p.cols.gross, (x) => x.gross),
    moneyColumn('vat', p.cols.vat, (x) => x.vat),
    { id: 'state', header: p.cols.state, accessorFn: (x) => enums.name('fin.fapiao.state', x.state), cell: (c) => <Tag tone={fapiaoTone(c.row.original.state)}>{enums.name('fin.fapiao.state', c.row.original.state)}</Tag> },
    { id: 'requested', header: p.cols.requested, accessorFn: (x) => x.requested_at ?? '', cell: (c) => <DateTime at={c.row.original.requested_at} /> },
    { id: 'failed', header: p.cols.failed, accessorFn: (x) => x.fail_reason ?? '' },
  ];
  return (
    <ListLayout title={p.title} state={list.q}
      filters={
        <div className="flex flex-wrap items-end gap-2">
          <FilterSelect label={p.cols.state} value={search.state ?? ''} onChange={(v) => set({ state: v })} options={enums.options('fin.fapiao.state')} />
          <FilterSelect label={p.cols.debtor} value={search.debtor ?? ''} onChange={(v) => set({ debtor: v })} options={debtors} />
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
        </div>
      }
      actions={allowed('fin:RequestFapiao') && <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setAsking(true)}>{p.request}</Button>}>
      <DataTable caption={p.title} columns={columns} rows={list.rows} rowKey={(x) => x.fapiao_id ?? ''} more={list.more} widthsKey="fin-fapiao"
        csv={{ name: `${p.title}.csv`, header: fapiaoCSVHeader, cells: (x) => fapiaoCSVCells(x, enums.name, digits) }} />
      {asking && <RequestFapiaoDialog entity={entity.value || current} debtor={search.debtor ?? ''} onClose={() => setAsking(false)} />}
    </ListLayout>
  );
}

/** The debit notes a live fapiao record covers, requested or issued: another record waits for its failure or its
 * red-letter fapiao. */
export function covered(records: FapiaoRecord[]): Set<string> {
  return new Set(records.flatMap((r) => (r.notes ?? []).filter((c) => !c.released).map((c) => c.invoice_id ?? '')));
}

/** The notes to choose from: the list's latest, and before them the one the dialog was opened on when it is older (the
 * review, M1). */
export function notesToAsk(listed: NoteRow[], note?: NoteRow): NoteRow[] {
  return !note || listed.some((r) => r.invoice_id === note.invoice_id) ? listed : [note, ...listed];
}

/** Asks for a fapiao on a debtor's debit notes: from the list, or on one note from its page. */
export function RequestFapiaoDialog({ entity: firstEntity, debtor: firstDebtor, note, onClose }: { entity: string; debtor: string; note?: NoteRow; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const enums = useEnums();
  const debtors = useDebtors();
  const [id] = useState(() => newId('FP'));
  const [entity, setEntity] = useState(firstEntity);
  const [debtor, setDebtor] = useState(firstDebtor);
  const [type, setType] = useState('ORDINARY');
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set(note?.invoice_id ? [note.invoice_id] : []));
  const notes = useQuery({
    queryKey: ['fin-notes', 'issued', entity, debtor],
    queryFn: async ({ signal }) => (await getJSON<NoteList>(`/v1/fin/debtor-invoice-summaries?legal_entity_id=${enc(entity)}&debtor_party_id=${enc(debtor)}&kind=DEBIT_NOTE&state=ISSUED&limit=200`, signal)).data,
    enabled: !!entity && !!debtor,
  });
  const records = useQuery(debtorFapiaoQuery(entity, debtor));
  const live = covered(records.data ?? []);
  const rows = notesToAsk(notes.data?.items ?? [], entity === firstEntity && debtor === firstDebtor ? note : undefined);
  const read = !entity || !debtor || (notes.isSuccess && records.isSuccess);
  const picked = rows.map((r) => r.invoice_id ?? '').filter((i) => chosen.has(i) && !live.has(i));
  const failed = notes.isError ? notes : records.isError ? records : null;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={p.request} description={p.requestNote} path="/v1/fin/fapiao" subject={note?.invoice_id}
      body={() => {
        const m = missing([[zhCN.lists.legalEntity, entity], [p.cols.debtor, debtor]]);
        if (m) return m;
        if (!read) return zhCN.states.loading;
        if (picked.length === 0) return p.chooseNotes;
        return { fapiao_id: id, legal_entity_id: entity, debtor_party_id: debtor, type, invoice_ids: picked };
      }}
      onDone={(a: Answer<unknown>) => { refreshFinance(qc); onClose(); void navigate({ to: '/fapiao/$id', params: { id: (a.data as FinReceipt).subject_id || id } }); }}>
      <EntityField value={entity} onChange={(v) => { setEntity(v); setChosen(new Set()); }} />
      <SelectField label={p.cols.debtor} value={debtor} onChange={(v) => { setDebtor(v); setChosen(new Set()); }} empty="" options={withValue(debtors, debtor)} />
      <SelectField label={p.cols.type} hint={type === 'SPECIAL' ? p.specialHint : p.ordinaryHint} value={type} onChange={setType} options={enums.options('fin.fapiao.type')} />
      {failed && <ProblemView error={failed.error} onRetry={() => void failed.refetch()} />}
      {entity && debtor && !failed && (read ? (
        rows.length === 0 ? <p role="status">{p.noNotes}</p> : (
          <>
            <ChooseLines<NoteRow> label={p.notes} lines={rows} keyOf={(r) => r.invoice_id ?? ''} chosen={chosen} onChange={setChosen}
              text={(r) => <><span>{r.number}</span><span>{r.invoice_date}</span><MinorMoney m={r.total} /></>} why={(r) => (live.has(r.invoice_id ?? '') ? p.coveredAlready : null)} />
            {notes.data?.next && <p className="text-[13px] text-idpxyz-textMuted">{p.latestOnly(notes.data.items?.length ?? 0)}</p>}
          </>
        )) : <LoadingState title={zhCN.states.loading} />)}
    </CommandDialog>
  );
}

// --- one record ---

export function FapiaoPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['fin-fapiao', id], queryFn: ({ signal }) => getJSON<FapiaoRecord>(`/v1/fin/fapiao/${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<null | 'issued' | 'failed' | 'red'>(null);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const action = (label: string, perm: string, d: typeof dialog, when: boolean) =>
    when && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;
  // the whole account only to whoever asks for fapiao or keeps the billing profiles (二十一 9)
  const account = allowed('fin:RequestFapiao') || allowed('fin:SetBillingProfile') ? x.bank_account : maskedAccount(x.bank_account);
  const evidence = (e: FapiaoRecord['issued']): Array<[string, ReactNode]> => (e ? [
    [p.cols.number, e.number], [p.date, e.date], [p.evidence, e.evidence_ref], ...(e.confirmation_ref ? [[p.confirmation, e.confirmation_ref] as [string, ReactNode]] : []),
    [p.recorded, <span key="r">{who(e.recorded_by)} · <DateTime at={e.recorded_at} /></span>],
  ] : []);
  const content = () => (
    <>
      <Section title={zhCN.docs.tabs.overview}>
        <Facts rows={[
          [p.cols.type, enums.name('fin.fapiao.type', x.type)],
          [p.cols.debtor, x.debtor_party_id],
          [f.jobs.cols.legalEntity, x.legal_entity_id],
          [p.cols.gross, <MinorMoney key="g" m={x.gross} />],
          [p.cols.vat, <MinorMoney key="v" m={x.vat} />],
          [p.cols.requested, <span key="r">{who(x.requested_by)} · <DateTime at={x.requested_at} /></span>],
          ...(x.fail_reason ? [[p.cols.failed, <span key="f">{x.fail_reason} · {who(x.failed_by)} · <DateTime at={x.failed_at} /></span>] as [string, ReactNode]] : []),
        ]} />
      </Section>
      {x.issued && <Section title={p.issued}><Facts rows={evidence(x.issued)} /></Section>}
      {x.red_letter && <Section title={p.red}><Facts rows={[...evidence(x.red_letter), [zhCN.reason.label, x.red_reason ?? '']]} /></Section>}
      <Section title={p.buyer}>
        <Facts rows={[
          [f.notes.title, x.buyer_title],
          [f.billing.taxpayer, x.taxpayer_number || <Unset />],
          [f.billing.address, x.buyer_address || <Unset />],
          [f.billing.phone, x.buyer_phone || <Unset />],
          [f.billing.bank, x.bank_name || <Unset />],
          [f.billing.account, account || <Unset />],
          [f.billing.version, String(x.profile_version ?? '')],
        ]} />
      </Section>
      <Section title={p.lines}>
        <DataTable<components['schemas']['fin.FapiaoLine']> caption={p.lines} rows={x.lines ?? []} rowKey={(l) => `${l.treatment}-${l.rate_bp}`}
          columns={[
            { id: 'tax', header: f.notes.lineCols.tax, accessorFn: (l) => taxText(l, enums.name) },
            moneyColumn('gross', p.cols.gross, (l) => l.gross), moneyColumn('net', p.net, (l) => l.net), moneyColumn('vat', p.cols.vat, (l) => l.vat),
          ]} />
      </Section>
      <Section title={p.notes}>
        <DataTable caption={p.notes} rows={x.notes ?? []} rowKey={(c) => c.invoice_id ?? ''}
          columns={[
            { id: 'number', header: f.notes.cols.number, accessorFn: (c) => c.number ?? '', cell: (c) => <NoteLink id={c.row.original.invoice_id} number={c.row.original.number} /> },
            { id: 'date', header: f.notes.cols.date, accessorFn: (c) => c.invoice_date ?? '' },
            { id: 'amounts', header: p.cols.gross, enableSorting: false, accessorFn: () => '', cell: (c) => <span className="flex flex-col">{(c.row.original.amounts ?? []).map((a) => <span key={`${a.treatment}-${a.rate_bp}`}><MinorMoney m={a.amount} /> <span className="text-[13px] text-idpxyz-textMuted">{taxText(a, enums.name)}</span></span>)}</span> },
            { id: 'released', header: p.releasedCol, accessorFn: (c) => (c.released ? p.released : '') },
          ]} />
      </Section>
    </>
  );
  return (
    <>
      <DetailPage back={{ to: '/fapiao', label: p.title }} title={x.issued?.number || (x.fapiao_id ?? id)} subtitle={zhCN.withNote(x.buyer_title ?? '', x.fapiao_id ?? '')}
        status={<Tag tone={fapiaoTone(x.state)}>{enums.name('fin.fapiao.state', x.state)}</Tag>}
        actions={[
          action(p.recordIssued, 'fin:RecordFapiaoIssued', 'issued', x.state === 'REQUESTED'),
          action(p.recordFailed, 'fin:RecordFapiaoFailed', 'failed', x.state === 'REQUESTED'),
          action(p.recordRed, 'fin:RecordRedLetter', 'red', x.state === 'ISSUED'),
        ]}
        tabs={[{ id: 'overview', label: zhCN.docs.tabs.overview, content }]} />
      {dialog && <FapiaoCommand key={dialog} kind={dialog} id={id} revision={q.data.etag} close={() => setDialog(null)} reload={() => void q.refetch()} done={() => { setDialog(null); refreshFinance(qc); }} />}
    </>
  );
}

/** What the platform answered, as typed: its 20-digit number, its date and the reference of the file kept. */
export function platformEvidence(form: { number: string; date: string; evidence: string }): { number: string; date: string; evidence_ref: string } | string {
  if (!/^[0-9]{20}$/.test(form.number.trim())) return p.numberWrong;
  const date = form.date.trim();
  if (!/^\d{4}-\d{2}-\d{2}$/.test(date) || Number.isNaN(Date.parse(`${date}T00:00:00Z`))) return zhCN.command.notADate(p.date);
  return referenceProblem(p.evidence, form.evidence) ?? { number: form.number.trim(), date, evidence_ref: form.evidence.trim() };
}

function FapiaoCommand({ kind, id, revision, close, reload, done }: { kind: 'issued' | 'failed' | 'red'; id: string; revision: string | null; close: () => void; reload: () => void; done: () => void }) {
  const [form, setForm] = useState({ number: '', date: today(), evidence: '' });
  const [confirmation, setConfirmation] = useState('');
  const [reason, setReason] = useState('');
  const common = { open: true, onOpenChange: (v: boolean) => { if (!v) close(); }, revision, onDone: done, onReload: reload };
  const base = `/v1/fin/fapiao/${enc(id)}`;
  if (kind === 'failed')
    return (
      <CommandDialog {...common} title={p.recordFailed} description={p.failedNote} path={`${base}/failed`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} maxLength={500} />
      </CommandDialog>
    );
  const fields = (
    <>
      <TextField label={p.cols.number} hint={p.numberHint} value={form.number} onChange={(number) => setForm({ ...form, number })} required maxLength={20} autoFocus />
      <TextField label={p.date} hint="YYYY-MM-DD" value={form.date} onChange={(date) => setForm({ ...form, date })} required maxLength={10} />
      <TextField label={p.evidence} hint={f.referenceHint} value={form.evidence} onChange={(evidence) => setForm({ ...form, evidence })} required maxLength={200} />
    </>
  );
  if (kind === 'issued')
    return (
      <CommandDialog {...common} title={p.recordIssued} description={p.issuedNote} path={`${base}/issued`}
        body={() => { const e = platformEvidence(form); return typeof e === 'string' ? e : { fapiao: e }; }}>{fields}</CommandDialog>
    );
  return (
    <CommandDialog {...common} title={p.recordRed} description={p.redNote} path={`${base}/red-letter`}
      body={() => {
        const e = platformEvidence(form);
        if (typeof e === 'string') return e;
        return referenceProblem(p.confirmation, confirmation) ?? reasonProblem(reason) ?? { red_letter: e, confirmation_ref: confirmation.trim(), reason: reason.trim() };
      }}>
      {fields}
      <TextField label={p.confirmation} hint={p.confirmationHint} value={confirmation} onChange={setConfirmation} required maxLength={200} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}
