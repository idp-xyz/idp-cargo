import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { ApiError } from '../../api/problem';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { EvidenceField, ReasonField, SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { LocationInput } from '../../components/LocationInput';
import { ProblemView, Tag } from '../../components/ProblemView';

// A party's address book (验收标准_阶段11_界面.md 十一 11): its addresses and, for whoever may read them, its contacts.
// A change names the address book's revision (If-Match from GET .../addresses or .../contacts, as the contract says).

const a = zhCN.addresses;
const k = zhCN.contacts;
const pc = zhCN.privacy.party;
type PartyAddresses = components['schemas']['org.PartyAddresses'];
type PartyAddress = components['schemas']['org.PartyAddress'];
type PartyContacts = components['schemas']['org.PartyContacts'];
type PartyContact = components['schemas']['org.PartyContact'];
const enc = encodeURIComponent;

type AddressDialog = null | 'add' | { change: PartyAddress } | { deactivate: PartyAddress } | { makeDefault: PartyAddress };

export function AddressesPanel({ partyId }: { partyId: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const book = useQuery({ queryKey: ['party', partyId, 'addresses'], queryFn: ({ signal }) => getJSON<PartyAddresses>(`/v1/parties/${enc(partyId)}/addresses`, signal) });
  const [dialog, setDialog] = useState<AddressDialog>(null);
  const columns = useMemo<Column<PartyAddress>[]>(
    () => [
      { id: 'name', header: a.cols.name, accessorFn: (r) => r.name ?? '' },
      { id: 'lines', header: a.cols.lines, accessorFn: (r) => (r.lines ?? []).join(' ') },
      { id: 'city', header: a.cols.city, accessorFn: (r) => r.city ?? '' },
      { id: 'country', header: a.cols.country, accessorFn: (r) => r.country_code ?? '' },
      { id: 'purposes', header: a.cols.purposes, accessorFn: (r) => (r.purposes ?? []).map((x) => enums.name('org.address.purpose', x)).join(zhCN.sep) },
      { id: 'defaults', header: a.cols.defaults, accessorFn: (r) => (r.default_for ?? []).map((x) => enums.name('org.address.purpose', x)).join(zhCN.sep) },
      { id: 'status', header: a.cols.status, accessorFn: (r) => enums.name('org.entry.status', r.status), cell: (c) => <Tag tone={c.row.original.status === 'ACTIVE' ? 'info' : 'neutral'}>{enums.name('org.entry.status', c.row.original.status)}</Tag> },
      { id: 'version', header: a.cols.version, accessorFn: (r) => r.version ?? 0, sortFn: 'basic' },
      {
        id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
        cell: (c) => c.row.original.status === 'ACTIVE' ? (
          <div className="flex gap-1">
            {allowed('org:ChangePartyAddress') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ change: c.row.original })}>{a.change}</Button>}
            {allowed('org:SetDefaultPartyAddress') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ makeDefault: c.row.original })}>{a.makeDefault}</Button>}
            {allowed('org:DeactivatePartyAddress') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ deactivate: c.row.original })}>{a.deactivate}</Button>}
          </div>
        ) : null,
      },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  if (book.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (book.isError) return <ProblemView error={book.error} onRetry={() => void book.refetch()} />;
  const refresh = () => void qc.invalidateQueries({ queryKey: ['party', partyId] });
  return (
    <Section title={a.title} actions={allowed('org:AddPartyAddress') ? <Button variant="outline" className="text-[14px]" onClick={() => setDialog('add')}>{a.add}</Button> : null}>
      <DataTable caption={a.title} columns={columns} rows={book.data.data.addresses ?? []} rowKey={(r) => r.address_id ?? ''} />
      {dialog && <AddressCommand partyId={partyId} revision={book.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />}
    </Section>
  );
}

function AddressCommand({ partyId, revision, dialog, close, done }: { partyId: string; revision: string | null; dialog: Exclude<AddressDialog, null>; close: () => void; done: () => void }) {
  const enums = useEnums();
  const current = typeof dialog === 'object' ? ('change' in dialog ? dialog.change : 'deactivate' in dialog ? dialog.deactivate : dialog.makeDefault) : undefined;
  const [id, setId] = useState('');
  const [name, setName] = useState(current?.name ?? '');
  const [shortCode, setShortCode] = useState(current?.short_code ?? '');
  const [line1, setLine1] = useState(current?.lines?.[0] ?? '');
  const [line2, setLine2] = useState(current?.lines?.[1] ?? '');
  const [city, setCity] = useState(current?.city ?? '');
  const [region, setRegion] = useState(current?.region ?? '');
  const [postcode, setPostcode] = useState(current?.postcode ?? '');
  const [country, setCountry] = useState(current?.country_code ?? 'CN');
  const [locode, setLocode] = useState(current?.un_locode ?? '');
  const [purpose, setPurpose] = useState(current?.purposes?.[0] ?? 'OFFICE');
  const [phone, setPhone] = useState(current?.phone ?? '');
  const [email, setEmail] = useState(current?.email ?? '');
  const [reason, setReason] = useState('');
  const base = `/v1/parties/${enc(partyId)}/addresses`;
  const address = () => ({
    name: name.trim(), short_code: shortCode.trim().toUpperCase(), lines: [line1, line2].map((l) => l.trim()).filter(Boolean), city: city.trim(), region: region.trim(), postcode: postcode.trim(),
    country_code: country.trim().toUpperCase(), un_locode: locode.trim().toUpperCase(), purposes: [purpose], phone: phone.trim(), email: email.trim(),
  });
  const required = () => missing([[a.fields.shortCode, shortCode], [a.fields.name, name], [a.fields.line1, line1], [a.fields.city, city], [a.fields.country, country]]);
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, onDone: done, onReload: done };
  const fields = (
    <>
      <TextField label={a.fields.shortCode} hint={a.fields.shortCodeHint} value={shortCode} onChange={setShortCode} required maxLength={20} />
      <TextField label={a.fields.name} value={name} onChange={setName} required maxLength={200} />
      <TextField label={a.fields.line1} value={line1} onChange={setLine1} required maxLength={200} />
      <TextField label={a.fields.line2} value={line2} onChange={setLine2} maxLength={200} />
      <TextField label={a.fields.city} value={city} onChange={setCity} required maxLength={100} />
      <TextField label={a.fields.region} value={region} onChange={setRegion} maxLength={100} />
      <TextField label={a.fields.postcode} value={postcode} onChange={setPostcode} maxLength={20} />
      <TextField label={a.fields.country} value={country} onChange={setCountry} required maxLength={2} />
      <LocationInput label={a.fields.location} value={locode} onChange={setLocode} />
      <SelectField label={a.fields.purposes} value={purpose} onChange={setPurpose} options={enums.options('org.address.purpose')} />
      <TextField label={a.fields.phone} value={phone} onChange={setPhone} maxLength={40} />
      <TextField label={a.fields.email} value={email} onChange={setEmail} maxLength={200} />
    </>
  );
  if (dialog === 'add')
    // adding names the address book's revision (x-revision-from GET /v1/parties/{party_id}/addresses)
    return (
      <CommandDialog {...common} title={a.add} path={base} revision={revision}
        body={() => missing([[a.fields.id, id]]) ?? required() ?? { address_id: id.trim(), address: address() }}>
        <TextField label={a.fields.id} value={id} onChange={setId} required maxLength={64} autoFocus />
        {fields}
      </CommandDialog>
    );
  if ('change' in dialog)
    return (
      <CommandDialog {...common} title={`${a.change} ${dialog.change.name ?? ''}`} path={`${base}/${enc(dialog.change.address_id ?? '')}/change`} revision={revision}
        body={() => required() ?? reasonProblem(reason) ?? { address: address(), reason: reason.trim() }}>
        {fields}
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if ('deactivate' in dialog)
    return (
      <CommandDialog {...common} title={`${a.deactivate} ${dialog.deactivate.name ?? ''}`} path={`${base}/${enc(dialog.deactivate.address_id ?? '')}/deactivate`} revision={revision}
        body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={`${a.makeDefault} ${dialog.makeDefault.name ?? ''}`} path={`${base}/${enc(dialog.makeDefault.address_id ?? '')}/default`} revision={revision}
      body={() => ({ purpose })}>
      <SelectField label={a.fields.defaultPurpose} value={purpose} onChange={setPurpose} options={enums.options('org.address.purpose')} />
    </CommandDialog>
  );
}

// recording a contact's consent (its notice, cross-border transfer, evidence) comes with the privacy screens, V2.196
type ContactDialog = null | 'add' | { change: PartyContact } | { deactivate: PartyContact } | { makeDefault: PartyContact } | { consent: PartyContact } | { erase: PartyContact };

export function ContactsPanel({ partyId }: { partyId: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  // contacts are read for a stated purpose (each read is logged with it: privacy): nothing is read until the person
  // picks one, and the read is not repeated on its own (十一之三 M4)
  const [purpose, setPurpose] = useState('');
  const book = useQuery({
    queryKey: ['party', partyId, 'contacts', purpose],
    queryFn: ({ signal }) => getJSON<PartyContacts>(`/v1/parties/${enc(partyId)}/contacts?purpose=${enc(purpose)}`, signal),
    enabled: purpose !== '',
    retry: false,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
  });
  const [dialog, setDialog] = useState<ContactDialog>(null);
  const columns = useMemo<Column<PartyContact>[]>(
    () => [
      { id: 'name', header: k.cols.name, accessorFn: (r) => r.name ?? '' },
      { id: 'phone', header: k.cols.phone, accessorFn: (r) => r.phone ?? '' },
      { id: 'mobile', header: k.cols.mobile, accessorFn: (r) => r.mobile ?? '' },
      { id: 'email', header: k.cols.email, accessorFn: (r) => r.email ?? '' },
      { id: 'purposes', header: k.cols.purposes, accessorFn: (r) => (r.purposes ?? []).map((x) => enums.name('org.contact.purpose', x)).join(zhCN.sep) },
      { id: 'defaults', header: k.cols.defaults, accessorFn: (r) => (r.default_for ?? []).map((x) => enums.name('org.contact.purpose', x)).join(zhCN.sep) },
      { id: 'consent', header: k.cols.consent, accessorFn: (r) => (r.consent?.basis ? pc.consentSays(enums.name('org.contact.consent', r.consent.basis), !!r.consent.provide_to_others, !!r.consent.cross_border) : k.notConsented) },
      { id: 'status', header: k.cols.status, accessorFn: (r) => enums.name('org.entry.status', r.status) },
      {
        id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
        // a contact no longer used still has its consent and may be erased; an erased one has nothing left (V2.196)
        cell: (c) => c.row.original.status !== 'ERASED' ? (
          <div className="flex gap-1 flex-wrap">
            {c.row.original.status === 'ACTIVE' && allowed('org:ChangePartyContact') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ change: c.row.original })}>{k.change}</Button>}
            {c.row.original.status === 'ACTIVE' && allowed('org:SetDefaultPartyContact') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ makeDefault: c.row.original })}>{k.makeDefault}</Button>}
            {c.row.original.status === 'ACTIVE' && allowed('org:DeactivatePartyContact') && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ deactivate: c.row.original })}>{k.deactivate}</Button>}
            {allowed('org:RecordContactConsent') && <Button variant="outline" className="text-[13px]" aria-label={pc.consentOf(c.row.original.name ?? '')} onClick={() => setDialog({ consent: c.row.original })}>{pc.consent}</Button>}
            {allowed('org:ErasePartyContact') && <Button variant="outline" className="text-[13px]" aria-label={pc.eraseOf(c.row.original.name ?? '')} onClick={() => setDialog({ erase: c.row.original })}>{pc.erase}</Button>}
          </div>
        ) : null,
      },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['party', partyId, 'contacts'] });
    for (const key of ['contact-access', 'to-dos']) void qc.invalidateQueries({ queryKey: [key] });
  };
  const picker = (
    <label className="flex items-center gap-2 text-[14px]">
      {k.readFor}
      <select className="h-9 rounded border border-idpxyz-border bg-idpxyz-inputBg px-2 text-[14px]" value={purpose} onChange={(e) => setPurpose(e.target.value)}>
        <option value="">{k.pickPurpose}</option>
        {enums.options('org.contact.purpose').map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
      </select>
    </label>
  );
  if (!purpose) return <Section title={k.title}>{picker}</Section>;
  if (book.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (book.isError) {
    if (book.error instanceof ApiError && book.error.problem.status === 403) return <p className="text-[14px] text-idpxyz-text">{zhCN.parties.noContactsRight}</p>;
    return <ProblemView error={book.error} onRetry={() => void book.refetch()} />;
  }
  return (
    <Section title={k.title} actions={allowed('org:AddPartyContact') ? <Button variant="outline" className="text-[14px]" onClick={() => setDialog('add')}>{k.add}</Button> : null}>
      {picker}
      <DataTable caption={k.title} columns={columns} rows={book.data.data.contacts ?? []} rowKey={(r) => r.contact_id ?? ''} />
      {dialog && <ContactCommand partyId={partyId} revision={book.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />}
    </Section>
  );
}

function ContactCommand(props: { partyId: string; revision: string | null; dialog: Exclude<ContactDialog, null>; close: () => void; done: () => void }) {
  const { dialog } = props;
  const enums = useEnums();
  const current = typeof dialog === 'object' ? Object.values(dialog)[0] as PartyContact : undefined;
  const [id, setId] = useState('');
  const [name, setName] = useState(current?.name ?? '');
  const [phone, setPhone] = useState(current?.phone ?? '');
  const [mobile, setMobile] = useState(current?.mobile ?? '');
  const [email, setEmail] = useState(current?.email ?? '');
  const [purpose, setPurpose] = useState(current?.purposes?.[0] ?? 'BOOKING');
  const [reason, setReason] = useState('');
  const base = `/v1/parties/${enc(props.partyId)}/contacts`;
  const contact = () => ({ name: name.trim(), phone: phone.trim(), mobile: mobile.trim(), email: email.trim(), purposes: [purpose] });
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) props.close(); }, onDone: props.done, onReload: props.done };
  const fields = (
    <>
      <TextField label={k.fields.name} value={name} onChange={setName} required maxLength={100} />
      <TextField label={k.fields.phone} value={phone} onChange={setPhone} maxLength={40} />
      <TextField label={k.fields.mobile} value={mobile} onChange={setMobile} maxLength={40} />
      <TextField label={k.fields.email} value={email} onChange={setEmail} maxLength={200} />
      <SelectField label={k.fields.purposes} value={purpose} onChange={setPurpose} options={enums.options('org.contact.purpose')} />
    </>
  );
  if (dialog === 'add')
    return (
      <CommandDialog {...common} title={k.add} path={base} revision={props.revision}
        body={() => missing([[k.fields.id, id], [k.fields.name, name]]) ?? { contact_id: id.trim(), contact: contact() }}>
        <TextField label={k.fields.id} value={id} onChange={setId} required maxLength={64} autoFocus />
        {fields}
      </CommandDialog>
    );
  const target = `${base}/${enc(current?.contact_id ?? '')}`;
  if ('change' in dialog)
    return (
      <CommandDialog {...common} title={`${k.change} ${current?.name ?? ''}`} path={`${target}/change`} revision={props.revision}
        body={() => missing([[k.fields.name, name]]) ?? reasonProblem(reason) ?? { contact: contact(), reason: reason.trim() }}>
        {fields}
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if ('deactivate' in dialog)
    return (
      <CommandDialog {...common} title={`${k.deactivate} ${current?.name ?? ''}`} path={`${target}/deactivate`} revision={props.revision}
        body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <ReasonField value={reason} onChange={setReason} />
      </CommandDialog>
    );
  if ('consent' in dialog) return <ConsentDialog common={common} path={`${target}/consents`} revision={props.revision} contact={dialog.consent} />;
  if ('erase' in dialog)
    return (
      <CommandDialog {...common} title={pc.eraseOf(current?.name ?? '')} description={pc.eraseNote} path={`${target}/erase`} revision={props.revision} submitLabel={pc.erase}
        body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
        <p className="text-[13px] text-idpxyz-textMuted">{pc.order}</p>
        <ReasonField value={reason} onChange={setReason} maxLength={500} />
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={`${k.makeDefault} ${current?.name ?? ''}`} path={`${target}/default`} revision={props.revision} body={() => ({ purpose })}>
      <SelectField label={k.fields.defaultPurpose} value={purpose} onChange={setPurpose} options={enums.options('org.contact.purpose')} />
    </CommandDialog>
  );
}

export interface ConsentForm { basis: string; notice: string; provide: boolean; abroad: boolean; evidence: string }

/** The notice given to a contact and what they agreed to (ORG replaces the one before). */
export function consentBody(x: ConsentForm): Record<string, unknown> | string {
  const m = missing([[pc.basis, x.basis], [pc.notice, x.notice], [zhCN.evidence.number, x.evidence]]);
  if (m) return m;
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(x.notice.trim())) return pc.noticeWrong;
  return { consent: { basis: x.basis, notice_version: x.notice.trim(), provide_to_others: x.provide, cross_border: x.abroad, evidence_ref: x.evidence } };
}

function ConsentDialog({ common, path, revision, contact }: { common: { open: boolean; onOpenChange: (o: boolean) => void; onDone: () => void; onReload: () => void }; path: string; revision: string | null; contact: PartyContact }) {
  const enums = useEnums();
  const was = contact.consent;
  const [x, setX] = useState<ConsentForm>({ basis: was?.basis ?? '', notice: was?.notice_version ?? '', provide: !!was?.provide_to_others, abroad: !!was?.cross_border, evidence: '' });
  const set = (patch: Partial<ConsentForm>) => setX((v) => ({ ...v, ...patch }));
  return (
    <CommandDialog {...common} title={pc.consentOf(contact.name ?? '')} description={pc.consentNote} path={path} revision={revision} submitLabel={pc.consent} body={() => consentBody(x)}>
      <SelectField label={pc.basis} value={x.basis} onChange={(v) => set({ basis: v })} empty="" options={enums.options('org.contact.consent')} />
      <TextField label={pc.notice} hint={pc.noticeHint} value={x.notice} onChange={(v) => set({ notice: v })} required maxLength={64} />
      <label className="flex items-start gap-2"><input type="checkbox" className="mt-1" checked={x.provide} onChange={(e) => set({ provide: e.target.checked })} />{pc.provide}</label>
      <label className="flex items-start gap-2"><input type="checkbox" className="mt-1" checked={x.abroad} onChange={(e) => set({ abroad: e.target.checked })} />{pc.abroad}</label>
      <EvidenceField value={x.evidence} onChange={(v) => set({ evidence: v })} first="DOCUMENT" />
    </CommandDialog>
  );
}
