import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { saveBase64 } from '../../components/Pdf';

// 发送 (验收标准_阶段11_界面.md 十七 11): one copy of one version to one party. Each contact's decision is shown by keys and
// ids only; a recipient abroad needs its contacts' transfer reserved with ORG before the copy (which carries the
// contacts, read with the person's own rights) is downloaded, here and nowhere else; then the outcome. ORG releases a
// failed dispatch's reservation itself when FAILED is recorded.

/** A dialog's key, so that each opens fresh (as movements/air's dialogKey; imported from there it would make a cycle). */
const dialogKey = (x: unknown): string => (x === null ? '' : typeof x === 'string' ? x : JSON.stringify(x));
const p = zhCN.dispatches;
const enc = encodeURIComponent;
type Dispatch = components['schemas']['doc.DocumentDispatch'];

/** What may be done to a dispatch in its state and its reservation (V2.186's review, L1): reserve a cross-border one's
 * contacts while it can still go and they are not reserved; the copy, and SENT or UNKNOWN, once they are (DOC refuses
 * them before); FAILED any time it is open. ORG releases the reservation itself when FAILED is recorded; a release is
 * offered only should ORG still hold the keys of a failed dispatch. */
export function dispatchSteps(x: { state?: string; cross_border_keys?: string[] | null; contacts_purged_at?: string | null }, reserved = false) {
  const st = x.state ?? '';
  const abroad = (x.cross_border_keys ?? []).length > 0;
  const open = st === 'PREPARED' || st === 'UNKNOWN';
  const cleared = !abroad || reserved;
  return {
    reserve: abroad && open && !reserved,
    copy: open && cleared && !(x.contacts_purged_at && !x.contacts_purged_at.startsWith('0001')),
    outcome: open,
    outcomes: !cleared ? ['FAILED'] : st === 'PREPARED' ? ['SENT', 'FAILED', 'UNKNOWN'] : ['SENT', 'FAILED'],
    release: abroad && reserved && st === 'FAILED',
  };
}

/** Whether ORG's register holds every cross-border contact of the dispatch reserved for it. */
export function reservedOf(keys: string[] | null | undefined, held: string[] | null | undefined): boolean {
  const k = keys ?? [];
  return k.length > 0 && k.every((x) => (held ?? []).includes(x));
}

/** An outcome's body: SENT and FAILED name their reference. */
export function outcomeBody(f: { outcome: string; reference: string }): Record<string, unknown> | string {
  if (f.outcome !== 'UNKNOWN') {
    const m = missing([[p.fields.reference, f.reference]]);
    if (m) return m;
  }
  return { outcome: f.outcome, ...(f.reference.trim() ? { reference: f.reference.trim() } : {}) };
}

type DispatchDialog = null | 'reserve' | 'outcome' | 'release';

export function DispatchPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['dispatch', id], queryFn: ({ signal }) => getJSON<Dispatch>(`/v1/dispatches/${enc(id)}`, signal) });
  // the contacts ORG holds reserved for this dispatch, in its year's register (keys only)
  const year = q.data?.data.register_year ?? 0;
  const abroadKeys = q.data?.data.cross_border_keys ?? [];
  const register = useQuery({ queryKey: ['transfer-register', year, id], enabled: year > 0 && abroadKeys.length > 0,
    queryFn: ({ signal }) => getJSON<{ dispatch_keys?: string[] | null }>(`/v1/contact-transfers/${year}?dispatch_id=${enc(id)}`, signal) });
  const [dialog, setDialog] = useState<DispatchDialog>(null);
  const [copyError, setCopyError] = useState<unknown>(null);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['dispatch', id] });
    void qc.invalidateQueries({ queryKey: ['transfer-register', year, id] });
    void qc.invalidateQueries({ queryKey: ['document-dispatches'] });
  };
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.isError) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const reserved = reservedOf(x.cross_border_keys, register.data?.data.dispatch_keys);
  // while ORG's register is read, or when the read failed, nothing that turns on the reservation is offered (V2.186's
  // recheck, N2): not a reservation that may be held, not a FAILED for a dispatch that may have gone abroad
  const known = (x.cross_border_keys ?? []).length === 0 || register.isSuccess;
  const steps = known ? dispatchSteps(x, reserved) : { reserve: false, copy: false, outcome: false, outcomes: [] as string[], release: false };
  const abroad = (x.cross_border_keys ?? []).length;
  const big = 'min-h-11 px-4 text-[15px]';
  const action = (label: string, perm: string, dlg: DispatchDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className={big} onClick={() => setDialog(dlg)}>{label}</Button> : null;
  const copy = async () => {
    setCopyError(null);
    try {
      const r = await getJSON<{ pdf?: string }>(`/v1/dispatches/${enc(id)}/copy`);
      saveBase64(`${x.document_id ?? ''}-${id}.pdf`, r.data.pdf ?? '');
    } catch (err) {
      setCopyError(err);
    }
  };
  const tabs = [{
    id: 'overview', label: zhCN.docs.tabs.overview,
    content: () => (
      <>
        <Section title={zhCN.docs.tabs.overview}>
          <Facts rows={[
            [p.facts.document, <Link key="d" to="/documents/$id" params={{ id: x.document_id ?? '' }} className="text-idpxyz-accent underline">{x.document_id}</Link>],
            [p.facts.version, `${x.version} · ${enums.name('doc.version.status', x.version_status)}`],
            [p.facts.recipient, `${x.recipient?.party_id ?? ''} · ${enums.name('doc.dispatch.role', x.recipient?.role)}`],
            [p.facts.country, x.recipient?.country ?? ''],
            [p.facts.channel, enums.name('doc.dispatch.channel', x.channel)],
            [p.facts.register, `${x.register_year ?? ''} · ${enums.name('org.transfer_register.state', x.register_state)}`],
            [p.facts.prepared, <span key="pr">{who(x.prepared_by)} · <DateTime at={x.prepared_at} /></span>],
            [p.facts.template, x.template ?? ''],
            ...(x.contacts_purged_at && !x.contacts_purged_at.startsWith('0001') ? [[p.facts.purged, <DateTime key="pu" at={x.contacts_purged_at} />] as [string, React.ReactNode]] : []),
          ]} />
          {abroad > 0 && register.isError && <ProblemView error={register.error} onRetry={() => void register.refetch()} />}
          {abroad > 0 && known && <p role="status" className="text-[14px]">{reserved ? p.reserved(abroad) : x.state === 'FAILED' ? p.releasedOnFailure : p.crossBorder(abroad)}</p>}
          {steps.copy && <p className="text-[13px] text-idpxyz-textMuted">{p.notes.copy}</p>}
          {copyError ? <ProblemView error={copyError} /> : null}
        </Section>
        <Section title={zhCN.dispatches.contactCols.party}>
          <DataTable caption={p.contactCols.party} rows={x.contacts ?? []} rowKey={(c) => String(c.no)}
            columns={[
              { id: 'no', header: p.contactCols.no, accessorFn: (c) => c.no ?? 0, sortFn: 'basic' },
              { id: 'role', header: p.contactCols.role, accessorFn: (c) => enums.name('com.party.role', c.party_role) },
              { id: 'party', header: p.contactCols.party, accessorFn: (c) => c.party_id ?? '' },
              { id: 'order', header: p.contactCols.order, accessorFn: (c) => c.order_id ?? '' },
              { id: 'source', header: p.contactCols.source, accessorFn: (c) => p.sources[c.source ?? ''] ?? c.source ?? '' },
              { id: 'classification', header: p.contactCols.classification, accessorFn: (c) => enums.name('doc.contact.classification', c.classification) },
              { id: 'path', header: p.contactCols.path, accessorFn: (c) => enums.name('doc.contact.legal_path', c.legal_path) },
              { id: 'status', header: p.contactCols.status, accessorFn: (c) => enums.name('doc.contact.status', c.status) },
              { id: 'omit', header: p.contactCols.omit, accessorFn: (c) => (c.omit_reason ? enums.name('doc.contact.omit_reason', c.omit_reason) : '') },
            ]} />
        </Section>
        <Section title={p.facts.state}>
          <DataTable caption={p.facts.state} rows={x.outcomes ?? []} rowKey={(o) => String(o.no)}
            columns={[
              { id: 'no', header: p.outcomeCols.no, accessorFn: (o) => o.no ?? 0, sortFn: 'basic' },
              { id: 'outcome', header: p.outcomeCols.outcome, accessorFn: (o) => enums.name('doc.dispatch.state', o.outcome) },
              { id: 'reference', header: p.outcomeCols.reference, accessorFn: (o) => o.reference ?? '' },
              { id: 'by', header: p.outcomeCols.by, accessorFn: (o) => who(o.recorded_by) },
              { id: 'at', header: p.outcomeCols.at, accessorFn: (o) => o.recorded_at ?? '', cell: (c) => (c.row.original.recorded_at ? <DateTime at={c.row.original.recorded_at} /> : <Unset />) },
            ]} />
        </Section>
      </>
    ),
  }];
  return (
    <>
      <DetailPage back={{ to: `/documents/${x.document_id ?? ''}`, label: x.document_id ?? zhCN.docs.title }} title={id}
        subtitle={`${x.recipient?.party_id ?? ''} · ${enums.name('doc.dispatch.channel', x.channel)}`}
        status={<Tag tone={x.state === 'SENT' ? 'info' : x.state === 'FAILED' ? 'danger' : 'warning'}>{enums.name('doc.dispatch.state', x.state)}</Tag>}
        actions={[
          action(p.actions.reserve, 'org:ReserveContactTransfers', 'reserve', steps.reserve),
          steps.copy && allowed('org:ReadPartyContacts') ? <Button key="copy" variant="outline" className={big} onClick={() => void copy()}>{p.actions.copy}</Button> : null,
          action(p.actions.outcome, 'doc:RecordDispatchOutcome', 'outcome', steps.outcome),
          action(p.actions.release, 'org:ReleaseContactTransfers', 'release', steps.release),
        ]}
        tabs={tabs} />
      <DispatchCommands key={dialogKey(dialog)} dispatch={x} reserved={reserved} revision={q.data.etag} dialog={dialog} close={() => setDialog(null)} done={refresh} />
    </>
  );
}

function DispatchCommands({ dispatch, reserved, revision, dialog, close, done }: { dispatch: Dispatch; reserved: boolean; revision: string | null; dialog: DispatchDialog; close: () => void; done: () => void }) {
  const enums = useEnums();
  const steps = dispatchSteps(dispatch, reserved);
  const [f, setF] = useState({ outcome: steps.outcomes[0] ?? 'SENT', reference: '' });
  if (dialog === null) return null;
  const id = dispatch.dispatch_id ?? '';
  const plain = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, onDone: done, onReload: done };
  if (dialog === 'reserve')
    return (
      <CommandDialog {...plain} title={p.actions.reserve} description={p.notes.reserve} path="/v1/contact-transfers/reservations" subject={id}
        body={() => ({ contact_keys: dispatch.cross_border_keys ?? [], dispatch_id: id })}>
        <p className="text-[14px]">{p.crossBorder((dispatch.cross_border_keys ?? []).length)}</p>
      </CommandDialog>
    );
  if (dialog === 'release')
    return (
      <CommandDialog {...plain} title={p.actions.release} description={p.notes.release} path="/v1/contact-transfers/releases" subject={id} body={() => ({ dispatch_id: id })}>
        <p className="text-[14px]">{id}</p>
      </CommandDialog>
    );
  return (
    <CommandDialog {...plain} revision={revision} title={p.actions.outcome} description={p.notes.outcome} path={`/v1/dispatches/${enc(id)}/outcome`} body={() => outcomeBody(f)}>
      <SelectField label={p.fields.outcome} value={f.outcome} onChange={(v) => setF({ ...f, outcome: v })}
        options={enums.options('doc.dispatch.state').filter((o) => steps.outcomes.includes(o.value))} />
      <TextField label={p.fields.reference} hint={p.fields.referenceHint} value={f.reference} onChange={(v) => setF({ ...f, reference: v })} required={f.outcome !== 'UNKNOWN'} maxLength={500} />
    </CommandDialog>
  );
}
