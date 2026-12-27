import { useMemo, useState } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { EvidenceField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { Coded, DateTime, Unset } from '../../components/Values';
import { AddressesPanel, ContactsPanel } from './address-book';
import { ScreenNow } from '../compliance/now';
import { AccessLog } from '../privacy/shared';
import { BillingProfilePanel } from '../finance/billing-profile';
import { UldPanel } from './uld';
import { legalEntitiesQuery } from './legal-entities';

// 交易方 (验收标准_阶段11_界面.md 十一 11, F1): the list, the page of one party, and the steps of a new one (register,
// identifiers, activate, roles), each its own command that may be refused and tried again on its own.

const p = zhCN.parties;
export type PartySummary = components['schemas']['org.PartySummary'];
export type PartyIdentity = components['schemas']['org.PartyIdentity'];
type PartyList = components['schemas']['org.PartyList'];
type ApprovedRole = components['schemas']['org.ApprovedRole'];
type PartyIdentifier = components['schemas']['org.PartyIdentifier'];

const enc = encodeURIComponent;

export const partyQuery = (id: string) => ({
  queryKey: ['party', id],
  queryFn: async ({ signal }: { signal: AbortSignal }) => getJSON<PartyIdentity>(`/v1/parties/${enc(id)}`, signal),
});

export function statusTone(status?: string): 'neutral' | 'danger' | 'warning' | 'info' {
  return status === 'ACTIVE' || status === 'VERIFIED' ? 'info' : status === 'SUSPENDED' ? 'warning' : status === 'ARCHIVED' ? 'danger' : 'neutral';
}

export function PartiesPage() {
  const search = useSearch({ strict: false }) as { status?: string; role?: string; q?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const [q, setQ] = useState(search.q ?? '');
  const [registering, setRegistering] = useState(false);
  const status = search.status ?? '';
  const role = search.role ?? '';
  const name = search.q ?? '';
  const list = useInfiniteQuery({
    queryKey: ['parties', status, role, name],
    initialPageParam: '',
    queryFn: async ({ pageParam, signal }) => {
      const qs = new URLSearchParams({ limit: '50' });
      if (status) qs.set('status', status);
      if (role) qs.set('role_code', role);
      if (name) qs.set('name_contains', name);
      if (pageParam) qs.set('after', pageParam);
      return (await getJSON<PartyList>(`/v1/parties?${qs}`, signal)).data;
    },
    getNextPageParam: (last) => last.next || undefined,
  });
  const rows = useMemo(() => list.data?.pages.flatMap((pg) => pg.parties ?? []) ?? [], [list.data]);
  const set = (patch: Record<string, string>) => void navigate({ to: '/parties', search: { status, role, q: name, ...patch } as Record<string, unknown>, replace: true });

  const columns = useMemo<Column<PartySummary>[]>(
    () => [
      { id: 'id', header: p.cols.id, accessorFn: (r) => r.party_id ?? '', cell: (c) => <Link to="/parties/$id" params={{ id: c.row.original.party_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.party_id}</Link> },
      { id: 'legalName', header: p.cols.legalName, accessorFn: (r) => r.legal_name ?? '' },
      { id: 'englishName', header: p.cols.englishName, accessorFn: (r) => r.english_name ?? '' },
      { id: 'country', header: p.cols.country, accessorFn: (r) => r.country_code ?? '' },
      { id: 'status', header: p.cols.status, accessorFn: (r) => enums.name('org.party.status', r.status), cell: (c) => <Tag tone={statusTone(c.row.original.status)}>{enums.name('org.party.status', c.row.original.status)}</Tag> },
      { id: 'roles', header: p.cols.roles, enableSorting: false, accessorFn: (r) => rolesText(r.roles, enums.name) },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );

  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 py-3 border-b border-idpxyz-border flex flex-wrap items-end gap-3">
        <h1 className="text-[18px] font-medium text-idpxyz-textBright mr-4">{p.title}</h1>
        <form className="flex flex-wrap items-end gap-2 text-[14px]" onSubmit={(e) => { e.preventDefault(); set({ q }); }}>
          <label className="flex flex-col gap-1">
            <span className="text-[13px] text-idpxyz-textMuted">{p.search}</span>
            <input className="h-9 rounded border border-idpxyz-border bg-idpxyz-inputBg px-2 text-[14px]" value={q} onChange={(e) => setQ(e.target.value)} />
          </label>
          <label className="flex flex-col gap-1">
            <span className="text-[13px] text-idpxyz-textMuted">{p.status}</span>
            <select className="h-9 rounded border border-idpxyz-border bg-idpxyz-inputBg px-2 text-[14px]" value={status} onChange={(e) => set({ status: e.target.value })}>
              <option value="">{p.any}</option>
              {enums.options('org.party.status').map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
            </select>
          </label>
          <label className="flex flex-col gap-1">
            <span className="text-[13px] text-idpxyz-textMuted">{p.role}</span>
            <select className="h-9 rounded border border-idpxyz-border bg-idpxyz-inputBg px-2 text-[14px]" value={role} onChange={(e) => set({ role: e.target.value })}>
              <option value="">{p.any}</option>
              {enums.options('org.party.role').map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
            </select>
          </label>
          <Button type="submit" variant="outline" className="h-9 text-[14px]">{p.filter}</Button>
        </form>
        {allowed('org:RegisterParty') && (
          <Button variant="default" className="ml-auto h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRegistering(true)}>{p.newParty}</Button>
        )}
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-4">
        {list.isPending ? (
          <LoadingState title={zhCN.states.loading} />
        ) : list.isError ? (
          <ProblemView error={list.error} onRetry={() => void list.refetch()} />
        ) : (
          <DataTable
            caption={p.title}
            columns={columns}
            rows={rows}
            rowKey={(r) => r.party_id ?? ''}
            more={list.hasNextPage ? { loading: list.isFetchingNextPage, load: () => void list.fetchNextPage() } : undefined}
            csv={{ name: `${p.title}.csv`, header: Object.values(p.cols), cells: (r) => [r.party_id, r.legal_name, r.english_name, r.country_code, enums.name('org.party.status', r.status), rolesText(r.roles, enums.name)] }}
          />
        )}
      </div>
      <RegisterPartyDialog open={registering} onOpenChange={setRegistering} />
    </div>
  );
}

function rolesText(roles: ApprovedRole[] | undefined, name: (f: string, v?: string | null) => string): string {
  return Array.from(new Set((roles ?? []).map((r) => name('org.party.role', r.role_code)))).join(zhCN.sep);
}

function RegisterPartyDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [id, setId] = useState('');
  const [legalName, setLegalName] = useState('');
  const [country, setCountry] = useState('CN');
  return (
    <CommandDialog open={open} onOpenChange={onOpenChange} title={p.register.title} path="/v1/parties"
      body={() => missing([[p.register.id, id], [p.register.legalName, legalName], [p.register.country, country]]) ?? { party_id: id.trim(), legal_name: legalName.trim(), country_code: country.trim().toUpperCase() }}
      onDone={() => { void qc.invalidateQueries({ queryKey: ['parties'] }); void navigate({ to: '/parties/$id', params: { id: id.trim() } }); }}>
      <TextField label={p.register.id} hint={p.register.idHint} value={id} onChange={setId} required maxLength={64} autoFocus />
      <TextField label={p.register.legalName} value={legalName} onChange={setLegalName} required maxLength={200} />
      <TextField label={p.register.country} hint={p.register.countryHint} value={country} onChange={setCountry} required maxLength={2} />
    </CommandDialog>
  );
}

type PartyDialog = null | 'activate' | 'suspend' | 'archive' | 'englishName' | 'legalName' | 'identifier' | 'role' | { retire: PartyIdentifier };

export function PartyPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const party = useQuery(partyQuery(id));
  const [dialog, setDialog] = useState<PartyDialog>(null);
  const refresh = () => void qc.invalidateQueries({ queryKey: ['party', id] });
  if (party.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (party.isError) return <div className="p-4"><ProblemView error={party.error} onRetry={() => void party.refetch()} /></div>;
  const x = party.data.data;
  const revision = party.data.etag;
  const roles = x.roles ?? [];
  const ids = x.identifiers ?? [];
  const isCarrier = roles.some((r) => r.role_code === 'CARRIER');
  const action = (label: string, perm: string, d: PartyDialog, show = true) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => setDialog(d)}>{label}</Button> : null;

  const next = [
    { label: p.next.identifiers, done: ids.length > 0 },
    { label: p.next.activate, done: x.status !== 'DRAFT' },
    { label: p.next.roles, done: roles.length > 0 },
  ];
  const overview = () => (
    <>
      {next.some((n) => !n.done) && (
        <Section title={p.next.title}>
          <ol className="list-decimal pl-6 flex flex-col gap-1">
            {next.map((n) => <li key={n.label} className={n.done ? 'text-idpxyz-textMuted' : 'text-idpxyz-text'}>{n.done ? zhCN.withNote(n.label, p.next.done) : n.label}</li>)}
          </ol>
        </Section>
      )}
      <Section title={p.tabs.overview}>
        <Facts rows={[
          [p.cols.id, x.party_id],
          [p.cols.legalName, x.legal_name],
          [p.cols.englishName, x.english_name || <Unset />],
          [p.cols.country, x.country_code],
          [p.cols.status, <Coded key="s" code={x.status} name={enums.name('org.party.status', x.status)} />],
        ]} />
      </Section>
      <Section title={p.identifiers} actions={action(p.actions.recordIdentifier, 'org:RecordPartyIdentifier', 'identifier')}>
        <IdentifiersTable ids={ids} onRetire={allowed('org:RetirePartyIdentifier') ? (i) => setDialog({ retire: i }) : undefined} />
      </Section>
      <Section title={p.roles} actions={action(p.actions.approveRole, 'org:ApproveRole', 'role')}>
        <RolesTable roles={roles} />
      </Section>
    </>
  );
  const tabs = [
    { id: 'overview', label: p.tabs.overview, content: overview },
    { id: 'addresses', label: p.tabs.addresses, content: () => <AddressesPanel partyId={id} /> },
    // contacts: only for whoever may read them (org:ReadPartyContacts is granted by name), and who read them (V2.196)
    ...(allowed('org:ReadPartyContacts') || allowed('org:ReadContactAccessLog') ? [{ id: 'contacts', label: p.tabs.contacts, content: () => <>{allowed('org:ReadPartyContacts') && <ContactsPanel partyId={id} />}<AccessLog kind="party" id={id} /></> }] : []),
    ...(isCarrier ? [{ id: 'uld', label: p.tabs.uld, content: () => <UldPanel partyId={id} /> }] : []),
    ...(allowed('fin:Read') && roles.some((r) => r.role_code === 'CUSTOMER' || r.role_code === 'OVERSEAS_AGENT') ? [{ id: 'billing', label: zhCN.finance.billing.title, content: () => <BillingProfilePanel partyId={id} country={x.country_code ?? ''} /> }] : []), // V2.190
  ];
  return (
    <>
      <DetailPage
        back={{ to: '/parties', label: p.title }}
        title={x.legal_name ?? id}
        subtitle={x.english_name ? `${x.party_id} · ${x.english_name}` : x.party_id}
        status={<Tag tone={statusTone(x.status)}>{enums.name('org.party.status', x.status)}</Tag>}
        actions={[
          action(p.actions.activate, 'org:ActivateParty', 'activate', x.status === 'DRAFT' || x.status === 'SUSPENDED'),
          action(p.actions.suspend, 'org:SuspendParty', 'suspend', x.status === 'ACTIVE'),
          action(p.actions.archive, 'org:ArchiveParty', 'archive', x.status !== 'ARCHIVED'),
          action(p.actions.englishName, 'org:SetPartyEnglishName', 'englishName'),
          action(p.actions.legalName, 'org:CorrectPartyLegalName', 'legalName'),
          x.status !== 'ARCHIVED' ? <ScreenNow key="screen" kind="party" id={id} /> : null, // V2.196
        ]}
        tabs={tabs}
        initialTab={search.tab}
      />
      <PartyCommands party={x} revision={revision} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

function IdentifiersTable({ ids, onRetire }: { ids: PartyIdentifier[]; onRetire?: (i: PartyIdentifier) => void }) {
  const enums = useEnums();
  const columns = useMemo<Column<PartyIdentifier>[]>(
    () => [
      { id: 'type', header: p.idCols.type, accessorFn: (r) => enums.name('org.identifier.type', r.type) },
      { id: 'country', header: p.idCols.country, accessorFn: (r) => r.country ?? '' },
      { id: 'value', header: p.idCols.value, accessorFn: (r) => (r.none ? p.none : (r.value ?? '')) },
      { id: 'recordedBy', header: p.idCols.recordedBy, accessorFn: (r) => who(r.recorded_by) },
      { id: 'recordedAt', header: p.idCols.recordedAt, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
      ...(onRetire ? [{ id: 'retire', header: '', enableSorting: false, accessorFn: () => '', cell: (c: { row: { original: PartyIdentifier } }) => <Button variant="outline" className="text-[13px]" onClick={() => onRetire(c.row.original)}>{p.actions.retire}</Button> } as Column<PartyIdentifier>] : []),
    ],
    [enums.ready, onRetire], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return <DataTable caption={p.identifiers} columns={columns} rows={ids} />;
}

function RolesTable({ roles }: { roles: ApprovedRole[] }) {
  const enums = useEnums();
  const columns = useMemo<Column<ApprovedRole>[]>(
    () => [
      { id: 'legalEntity', header: p.roleCols.legalEntity, accessorFn: (r) => r.legal_entity_id ?? '' },
      { id: 'role', header: p.roleCols.role, accessorFn: (r) => enums.name('org.party.role', r.role_code) },
      { id: 'validFrom', header: p.roleCols.validFrom, accessorFn: (r) => r.valid_from ?? '', cell: (c) => <DateTime at={c.row.original.valid_from} dateOnly /> },
      { id: 'validUntil', header: p.roleCols.validUntil, accessorFn: (r) => r.valid_until ?? '', cell: (c) => (c.row.original.valid_until && !c.row.original.valid_until.startsWith('0001') ? <DateTime at={c.row.original.valid_until} dateOnly /> : <span>{zhCN.values.openEnded}</span>) },
      { id: 'evidence', header: p.roleCols.evidence, accessorFn: (r) => r.evidence_ref ?? '' },
      { id: 'approvedBy', header: p.roleCols.approvedBy, accessorFn: (r) => who(r.approved_by) },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return <DataTable caption={p.roles} columns={columns} rows={roles} />;
}

function PartyCommands({ party, revision, dialog, close, done }: { party: PartyIdentity; revision: string | null; dialog: PartyDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const les = useQuery(legalEntitiesQuery);
  const [evidence, setEvidence] = useState('');
  const [reason, setReason] = useState('');
  const [text, setText] = useState('');
  const [idType, setIdType] = useState('CN_USCC');
  const [idCountry, setIdCountry] = useState(party.country_code ?? 'CN');
  const [idNone, setIdNone] = useState(false);
  const [le, setLe] = useState('');
  const [roleCode, setRoleCode] = useState('CUSTOMER');
  const [validFrom, setValidFrom] = useState(new Date().toISOString().slice(0, 10));
  const [validUntil, setValidUntil] = useState('');
  const base = `/v1/parties/${enc(party.party_id ?? '')}`;
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) { close(); setEvidence(''); setReason(''); setText(''); } }, revision, onDone: done, onReload: done };
  // a date as YYYY-MM-DD, the day starting in China time; undefined when empty, null when not a date (十一之三 L1)
  const day = (d: string): string | undefined | null => {
    if (!d.trim()) return undefined;
    if (!/^\d{4}-\d{2}-\d{2}$/.test(d.trim())) return null;
    const t = new Date(`${d.trim()}T00:00:00+08:00`);
    return Number.isNaN(t.getTime()) ? null : t.toISOString();
  };
  if (dialog === null) return null;
  if (dialog === 'activate')
    return (
      <CommandDialog {...common} title={p.actions.activate} path={`${base}/activate`} body={() => missing([[zhCN.evidence.label, evidence]]) ?? { evidence_ref: evidence.trim() }}>
        <EvidenceField value={evidence} onChange={setEvidence} />
      </CommandDialog>
    );
  if (dialog === 'suspend' || dialog === 'archive')
    return (
      <CommandDialog {...common} title={dialog === 'suspend' ? p.actions.suspend : p.actions.archive} path={`${base}/${dialog}`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (dialog === 'englishName')
    return (
      <CommandDialog {...common} title={p.actions.englishName} path={`${base}/english-name`} body={() => missing([[p.fields.englishName, text], [zhCN.evidence.label, evidence]]) ?? { english_name: text.trim(), evidence_ref: evidence.trim() }}>
        <TextField label={p.fields.englishName} value={text} onChange={setText} required maxLength={200} autoFocus />
        <EvidenceField value={evidence} onChange={setEvidence} />
      </CommandDialog>
    );
  if (dialog === 'legalName')
    return (
      <CommandDialog {...common} title={p.actions.legalName} path={`${base}/legal-name`} body={() => missing([[p.fields.legalName, text], [zhCN.evidence.label, evidence]]) ?? { legal_name: text.trim(), evidence_ref: evidence.trim() }}>
        <TextField label={p.fields.legalName} value={text} onChange={setText} required maxLength={200} autoFocus />
        <EvidenceField value={evidence} onChange={setEvidence} />
      </CommandDialog>
    );
  if (dialog === 'identifier')
    return (
      <CommandDialog {...common} title={p.actions.recordIdentifier} path={`${base}/identifiers`}
        body={() => (idNone ? missing([[zhCN.evidence.label, evidence]]) : missing([[p.fields.idValue, text], [zhCN.evidence.label, evidence]])) ?? { type: idType, country: idCountry.trim().toUpperCase(), value: idNone ? '' : text.trim(), none: idNone, evidence_ref: evidence.trim() }}>
        <SelectField label={p.fields.idType} value={idType} onChange={setIdType} options={enums.options('org.identifier.type')} />
        <TextField label={p.fields.idCountry} value={idCountry} onChange={setIdCountry} required maxLength={2} />
        <TextField label={p.fields.idValue} value={text} onChange={setText} maxLength={64} />
        <label className="flex items-center gap-2 text-[14px]"><input type="checkbox" checked={idNone} onChange={(e) => setIdNone(e.target.checked)} />{p.fields.idNone}</label>
        <EvidenceField value={evidence} onChange={setEvidence} />
      </CommandDialog>
    );
  if (typeof dialog === 'object' && 'retire' in dialog)
    return (
      <CommandDialog {...common} title={`${p.actions.retire} ${enums.name('org.identifier.type', dialog.retire.type)}`} path={`${base}/identifiers/retire`}
        body={() => reasonProblem(reason) ?? { type: dialog.retire.type, country: dialog.retire.country, reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if (dialog === 'role')
    return (
      <CommandDialog {...common} title={p.actions.approveRole} path={`${base}/roles`}
        body={() => {
          const from = day(validFrom);
          const until = day(validUntil);
          if (from === null) return zhCN.command.notADate(p.fields.validFrom);
          if (until === null) return zhCN.command.notADate(p.fields.validUntil);
          return missing([[p.fields.legalEntity, le], [p.fields.validFrom, validFrom], [zhCN.evidence.label, evidence]]) ?? { legal_entity_id: le, role_code: roleCode, valid_from: from, valid_until: until, evidence_ref: evidence.trim() };
        }}>
        <SelectField label={p.fields.legalEntity} value={le} onChange={setLe} empty="" options={(les.data?.data.items ?? []).map((e) => ({ value: e.legal_entity_id ?? '', label: zhCN.withNote(e.registered_name ?? '', e.legal_entity_id ?? '') }))} />
        <SelectField label={p.fields.roleCode} value={roleCode} onChange={setRoleCode} options={enums.options('org.party.role')} />
        <TextField label={p.fields.validFrom} hint="YYYY-MM-DD" value={validFrom} onChange={setValidFrom} required maxLength={10} />
        <TextField label={p.fields.validUntil} hint="YYYY-MM-DD" value={validUntil} onChange={setValidUntil} maxLength={10} />
        <EvidenceField value={evidence} onChange={setEvidence} />
      </CommandDialog>
    );
  return null;
}
