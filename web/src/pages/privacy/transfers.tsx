import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateField, EvidenceField, SelectField, TextField, missing } from '../../components/Fields';
import { Facts, Notice, Section } from '../../components/DetailPage';
import { FilterSelect, FilterText, dayAfter, dayStart, lastDay, newId, today } from '../../components/Lists';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, isSet } from '../../components/Values';
import { link } from './shared';

// The contacts given abroad (验收标准_阶段11_界面.md 二十七 11): ORG's register of a year, how many persons and what allows more,
// and DOC's records of each dispatch that gave them. A safeguard is recorded once and never changed.

const t = zhCN.privacy.transfers;
type Register = components['schemas']['org.ContactTransferRegister'];
type Provision = components['schemas']['doc.DocumentDispatch'];

const FIRST_YEAR = 2025;

export function Transfers() {
  const allowed = useCan();
  return (
    <>
      <RegisterOfYear />
      {allowed('doc:ReadProvisionRecords') && <Provisions />}
    </>
  );
}

function RegisterOfYear() {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const now = Number(today().slice(0, 4));
  const [year, setYear] = useState(String(now));
  const [open, setOpen] = useState(false);
  const [notice, setNotice] = useState('');
  const q = useQuery({ queryKey: ['personal-data', 'register', year], queryFn: async ({ signal }) => (await getJSON<Register>(`/v1/contact-transfers/${year}`, signal)).data });
  const years = Array.from({ length: Math.max(1, now - FIRST_YEAR + 1) }, (_, i) => String(now - i));
  const x = q.data;
  const s = x?.safeguard;
  return (
    <Section title={zhCN.privacy.tabs.transfers} actions={allowed('org:RecordTransferSafeguard') && <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(''); setOpen(true); }}>{t.record}</Button>}>
      <Notice>{notice}</Notice>
      <p className="text-[13px] text-idpxyz-textMuted">{t.note}</p>
      <div className="flex"><FilterSelect label={t.year} value={year} onChange={(v) => setYear(v || String(now))} any={String(now)} options={years.slice(1).map((y) => ({ value: y, label: y }))} /></div>
      {q.isPending ? <LoadingState title={zhCN.states.loading} /> : x === undefined ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : (
        <Facts rows={[
          [t.facts.persons, x.persons ?? 0],
          [t.facts.state, <Tag key="state" tone={x.state === 'BLOCKED' ? 'danger' : x.state === 'WARNING' ? 'warning' : 'neutral'}>{enums.name('org.transfer_register.state', x.state)}</Tag>],
          [t.facts.safeguard, s ? <span key="s">{enums.name('org.transfer.safeguard', s.kind)} {s.reference}{zhCN.sep}<DateTime at={s.validity?.from} dateOnly /> – {isSet(s.validity?.until) ? <DateTime at={lastDay(s.validity?.until)} dateOnly /> : t.open}</span> : t.facts.none],
          ...(x.purged_keys ? [[t.facts.purged, x.purged_keys] as [string, number]] : []),
        ]} />
      )}
      {open && <SafeguardDialog onClose={() => setOpen(false)} onDone={() => { setOpen(false); setNotice(t.done); void qc.invalidateQueries({ queryKey: ['personal-data', 'register'] }); }} />}
    </Section>
  );
}

export interface SafeguardForm { kind: string; reference: string; from: string; until: string; evidence: string }

/** A safeguard's body: from the beginning of its first day to the end of its last, in China time. */
export function safeguardBody(id: string, x: SafeguardForm): Record<string, unknown> | string {
  const m = missing([[t.kind, x.kind], [t.reference, x.reference], [t.from, x.from], [zhCN.evidence.number, x.evidence]]);
  if (m) return m;
  if (x.until && x.until < x.from) return t.untilBefore;
  const until = x.until ? dayAfter(x.until) : null;
  return { safeguard_id: id, kind: x.kind, reference: x.reference.trim(), validity: { from: dayStart(x.from), ...(until ? { until } : {}) }, evidence_ref: x.evidence };
}

function SafeguardDialog({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const enums = useEnums();
  const [id] = useState(() => newId('TS'));
  const [x, setX] = useState<SafeguardForm>({ kind: '', reference: '', from: '', until: '', evidence: '' });
  const set = (patch: Partial<SafeguardForm>) => setX((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={t.record} description={t.recordNote} path="/v1/contact-transfers/safeguards" submitLabel={t.record} body={() => safeguardBody(id, x)} onDone={onDone}>
      <SelectField label={t.kind} value={x.kind} onChange={(v) => set({ kind: v })} empty="" options={enums.options('org.transfer.safeguard')} />
      <TextField label={t.reference} value={x.reference} onChange={(v) => set({ reference: v })} required maxLength={160} />
      <DateField label={t.from} value={x.from} onChange={(v) => set({ from: v })} />
      <DateField label={t.until} hint={t.untilHint} value={x.until} onChange={(v) => set({ until: v })} />
      <EvidenceField value={x.evidence} onChange={(v) => set({ evidence: v })} first="DOCUMENT" />
    </CommandDialog>
  );
}

/** The contacts a dispatch gave abroad; DOC lists every dispatch of the time, with those it gave in China or left out. */
export const abroad = (d: Provision) => (d.contacts ?? []).filter((c) => c.classification === 'CROSS_BORDER' && c.status === 'INCLUDED');

function Provisions() {
  const enums = useEnums();
  const allowed = useCan();
  const [from, setFrom] = useState(() => today(-30));
  const [to, setTo] = useState(() => today());
  const wrong = !from || !to || to < from;
  const q = useQuery({
    queryKey: ['personal-data', 'provisions', from, to],
    enabled: !wrong,
    queryFn: async ({ signal }) => (await getJSON<{ items?: Provision[] }>(`/v1/contact-provisions?${new URLSearchParams({ from: dayStart(from) ?? '', until: dayAfter(to) ?? '' })}`, signal)).data.items ?? [],
  });
  const rows = (q.data ?? []).filter((d) => abroad(d).length > 0);
  const paths = (d: Provision) => [...new Set(abroad(d).map((c) => enums.name('doc.contact.legal_path', c.legal_path)))].join(zhCN.sep);
  return (
    <Section title={t.provisions}>
      <div className="flex flex-wrap items-end gap-2">
        <FilterText label={t.since} type="date" value={from} onChange={setFrom} />
        <FilterText label={t.through} type="date" value={to} onChange={setTo} />
      </div>
      {wrong ? <p role="alert" className="text-red-800">{t.wrong}</p> : q.isPending ? <LoadingState title={zhCN.states.loading} /> : q.data === undefined ? <ProblemView error={q.error} onRetry={() => void q.refetch()} /> : rows.length === 0 ? <p>{t.noProvisions}</p> : (
        <DataTable<Provision> caption={t.provisions} rows={rows} rowKey={(d) => d.dispatch_id ?? ''}
          columns={[
            { id: 'dispatch', header: t.cols.dispatch, accessorFn: (d) => d.dispatch_id ?? '', cell: (c) => (allowed('doc:Read') ? <Link to="/dispatches/$id" params={{ id: c.row.original.dispatch_id ?? '' }} className={link}>{c.row.original.dispatch_id}</Link> : c.row.original.dispatch_id) },
            { id: 'document', header: t.cols.document, accessorFn: (d) => d.document_id ?? '' },
            { id: 'recipient', header: t.cols.recipient, accessorFn: (d) => zhCN.withNote(enums.name('doc.dispatch.role', d.recipient?.role), d.recipient?.party_id ?? '') },
            { id: 'country', header: t.cols.country, accessorFn: (d) => d.recipient?.country ?? '' },
            { id: 'contacts', header: t.cols.contacts, accessorFn: (d) => abroad(d).length, sortFn: 'basic' },
            { id: 'path', header: t.cols.path, accessorFn: paths },
            { id: 'state', header: t.cols.state, accessorFn: (d) => enums.name('doc.dispatch.state', d.state) },
            { id: 'prepared', header: t.cols.prepared, accessorFn: (d) => d.prepared_at ?? '', cell: (c) => <span>{who(c.row.original.prepared_by)} · <DateTime at={c.row.original.prepared_at} /></span> },
          ]} />
      )}
    </Section>
  );
}
