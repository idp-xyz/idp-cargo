import { useMemo, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { Button } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { useLegalEntity } from '../../api/entity';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DateTime, Unset } from '../../components/Values';
import { FilterForm, FilterSelect, FilterText, ListLayout, newId, usePaged } from '../../components/Lists';

// 签发授权 (验收标准_阶段11_界面.md 十七 13): a legal entity's authority to issue a kind of document at a place (the
// consolidator standing for a HAWB, the airline agency for a MAWB naming the airline, the NVOCC filing for a sea house
// bill); DOC issues nothing without one in force. Recorded, listed, withdrawn with a reason.

const a = zhCN.authorities;
type Authority = components['schemas']['doc.IssuanceAuthority'];

export interface AuthoritiesSearch {
  entity?: string;
  kind?: string;
  place?: string;
  inForce?: string;
}

export function authoritiesParams(s: AuthoritiesSearch): Record<string, string> {
  return { legal_entity_id: (s.entity ?? '').trim(), kind: s.kind ?? '', issue_place: (s.place ?? '').trim().toUpperCase(), in_force: s.inForce === 'true' ? 'true' : '' };
}

const dayStart = (day: string) => (day ? new Date(`${day}T00:00:00+08:00`).toISOString() : '');

/** A new authority: a MAWB's names its airline, no other kind does; the validity runs from a day, to a later one or on. */
export function authorityBody(f: { id: string; entity: string; kind: string; place: string; airline: string; qualification: string; from: string; until: string; evidence: string }): Record<string, unknown> | string {
  const m = missing([[a.fields.id, f.id], [a.fields.legalEntity, f.entity], [a.fields.kind, f.kind], [a.fields.place, f.place], [a.fields.qualification, f.qualification],
    [a.fields.from, f.from], [a.fields.evidence, f.evidence]]);
  if (m) return m;
  const place = f.place.trim().toUpperCase();
  if (!/^[A-Z]{2}[A-Z2-9]{3}$/.test(place)) return a.fields.placeWrong;
  if ((f.kind === 'MAWB') !== (f.airline.trim() !== '')) return a.fields.airlineWrong;
  if (f.until && f.until <= f.from) return a.fields.untilWrong;
  return {
    authority_id: f.id.trim(), legal_entity_id: f.entity.trim(), kind: f.kind, issue_place: place, ...(f.kind === 'MAWB' ? { airline_party_id: f.airline.trim() } : {}),
    qualification: f.qualification.trim(), validity: { from: dayStart(f.from), ...(f.until ? { until: dayStart(f.until) } : {}) }, evidence_ref: f.evidence.trim(),
  };
}

export function AuthoritiesPage() {
  const search = useSearch({ strict: false }) as AuthoritiesSearch;
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const [typed, setTyped] = useState({ entity: search.entity ?? '', place: search.place ?? '' });
  const [recording, setRecording] = useState(false);
  const [withdrawing, setWithdrawing] = useState<Authority | null>(null);
  const list = usePaged<Authority>('issuance-authorities', '/v1/issuance-authorities', authoritiesParams(search));
  const set = (patch: Partial<AuthoritiesSearch>) => void navigate({ to: '/issuance-authorities', search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  const done = () => void qc.invalidateQueries({ queryKey: ['issuance-authorities'] });
  const columns = useMemo<Column<Authority>[]>(
    () => [
      { id: 'id', header: a.cols.id, accessorFn: (r) => r.authority_id ?? '' },
      { id: 'entity', header: a.cols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'kind', header: a.cols.kind, accessorFn: (r) => enums.name('doc.kind', r.kind) },
      { id: 'place', header: a.cols.place, accessorFn: (r) => r.issue_place ?? '' },
      { id: 'airline', header: a.cols.airline, accessorFn: (r) => r.airline_party_id ?? '' },
      { id: 'qualification', header: a.cols.qualification, accessorFn: (r) => r.qualification ?? '' },
      { id: 'from', header: a.cols.from, accessorFn: (r) => r.validity?.from ?? '', cell: (c) => <DateTime at={c.row.original.validity?.from} dateOnly /> },
      { id: 'until', header: a.cols.until, accessorFn: (r) => r.validity?.until ?? '',
        cell: (c) => (c.row.original.validity?.until && !c.row.original.validity.until.startsWith('0001') ? <DateTime at={c.row.original.validity.until} dateOnly /> : <Unset />) },
      { id: 'evidence', header: a.cols.evidence, accessorFn: (r) => r.evidence_ref ?? '' },
      { id: 'recorded', header: a.cols.recorded, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => <span>{who(c.row.original.recorded_by)} · <DateTime at={c.row.original.recorded_at} /></span> },
      { id: 'withdrawn', header: a.cols.withdrawn, accessorFn: (r) => r.withdrawn_at ?? '',
        cell: (c) => (c.row.original.withdrawn_by ? <span>{c.row.original.withdraw_reason} · <DateTime at={c.row.original.withdrawn_at} /></span> : <Unset />) },
      {
        id: 'actions', header: a.cols.actions, enableSorting: false, accessorFn: () => '',
        cell: (c) => (!c.row.original.withdrawn_by && allowed('doc:WithdrawIssuanceAuthority')
          ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => setWithdrawing(c.row.original)}>{a.actions.withdraw}</Button> : null),
      },
    ],
    [enums.ready, allowed], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <ListLayout title={a.title} state={list.q}
      filters={
        <FilterForm onApply={() => set(typed)}>
          <FilterText label={a.cols.legalEntity} value={typed.entity} onChange={(v) => setTyped((t) => ({ ...t, entity: v }))} />
          <FilterSelect label={a.cols.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v })} options={enums.options('doc.kind')} />
          <FilterText label={a.cols.place} value={typed.place} onChange={(v) => setTyped((t) => ({ ...t, place: v }))} />
          <FilterSelect label={a.inForce} value={search.inForce ?? ''} onChange={(v) => set({ inForce: v })} options={[{ value: 'true', label: a.inForce }]} />
        </FilterForm>
      }
      actions={allowed('doc:RecordIssuanceAuthority') ? (
        <Button variant="default" className="min-h-11 px-4 text-[15px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRecording(true)}>{a.actions.record}</Button>
      ) : undefined}>
      <DataTable caption={a.title} columns={columns} rows={list.rows} rowKey={(r) => r.authority_id ?? ''} more={list.more} widthsKey="issuance-authorities" />
      {recording && <RecordAuthorityDialog onClose={() => setRecording(false)} onDone={done} />}
      {withdrawing && <WithdrawAuthorityDialog authority={withdrawing} onClose={() => setWithdrawing(null)} onDone={done} />}
    </ListLayout>
  );
}

function RecordAuthorityDialog({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const enums = useEnums();
  const entity = useLegalEntity();
  const [f, setF] = useState({ id: newId('AUTH'), entity, kind: 'HAWB', place: '', airline: '', qualification: '', from: '', until: '', evidence: '' });
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={a.actions.record} description={a.notes.record} path="/v1/issuance-authorities" subject={f.id.trim()}
      body={() => authorityBody(f)} onDone={onDone}>
      <TextField label={a.fields.id} value={f.id} onChange={(v) => setF({ ...f, id: v })} required maxLength={128} />
      <TextField label={a.fields.legalEntity} value={f.entity} onChange={(v) => setF({ ...f, entity: v })} required maxLength={128} />
      <SelectField label={a.fields.kind} value={f.kind} onChange={(v) => setF({ ...f, kind: v, airline: v === 'MAWB' ? f.airline : '' })} options={enums.options('doc.kind')} />
      <TextField label={a.fields.place} value={f.place} onChange={(v) => setF({ ...f, place: v.toUpperCase() })} required maxLength={5} />
      {f.kind === 'MAWB' && <TextField label={a.fields.airline} value={f.airline} onChange={(v) => setF({ ...f, airline: v })} required maxLength={128} />}
      <TextField label={a.fields.qualification} value={f.qualification} onChange={(v) => setF({ ...f, qualification: v })} required maxLength={500} />
      <DayField label={a.fields.from} value={f.from} onChange={(v) => setF({ ...f, from: v })} />
      <DayField label={a.fields.until} value={f.until} onChange={(v) => setF({ ...f, until: v })} />
      <TextField label={a.fields.evidence} value={f.evidence} onChange={(v) => setF({ ...f, evidence: v })} required maxLength={500} />
    </CommandDialog>
  );
}

function DayField({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) {
  const id = `day-${label}`;
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-[14px]">{label}</label>
      <input id={id} type="date" value={value} onChange={(e) => onChange(e.target.value)} className="min-h-11 border border-idpxyz-border rounded px-2 text-[15px] bg-idpxyz-editor" />
    </div>
  );
}

function WithdrawAuthorityDialog({ authority, onClose, onDone }: { authority: Authority; onClose: () => void; onDone: () => void }) {
  const [reason, setReason] = useState('');
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={`${a.actions.withdraw} ${authority.authority_id}`} description={a.notes.withdraw}
      path={`/v1/issuance-authorities/${encodeURIComponent(authority.authority_id ?? '')}/withdraw`} revision={authority.revision} onDone={onDone} onReload={onDone}
      body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
      <TextField label={a.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
    </CommandDialog>
  );
}
