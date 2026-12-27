import { useState } from 'react';
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { Section } from '../../components/DetailPage';
import { ProblemView } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';

// What the pages of personal data share (验收标准_阶段11_界面.md 二十七 7 to 11): who read the contacts of a party or an order.

const a = zhCN.privacy.access;
export type DataRequest = components['schemas']['bootstrap.PersonalDataRequest'];
export type Hit = NonNullable<DataRequest['hits']>[number];
type PartyRead = components['schemas']['org.ContactAccess'];
type OrderRead = components['schemas']['com.ContactAccess'];
type Read = PartyRead & OrderRead;
export const enc = encodeURIComponent;
export const link = 'text-idpxyz-accent underline';
const READS = 200;

/** After a command on personal data: the requests, what is due, the reads of the contacts, and the to-dos. */
export function refreshPrivacy(qc: QueryClient): void {
  for (const key of ['personal-data', 'contact-access', 'to-dos']) void qc.invalidateQueries({ queryKey: [key] });
}

/** Who read a party's or an order's contacts, latest first: read when asked, for whoever may (by name). */
export function AccessLog({ kind, id }: { kind: 'party' | 'order'; id: string }) {
  const allowed = useCan();
  const [open, setOpen] = useState(false);
  if (!allowed(kind === 'party' ? 'org:ReadContactAccessLog' : 'com:ReadContactAccessLog')) return null;
  return (
    <Section title={a.title} actions={<Button variant="outline" className="text-[14px]" aria-expanded={open} onClick={() => setOpen((v) => !v)}>{open ? a.hide : a.show}</Button>}>
      {open && <Reads kind={kind} id={id} />}
    </Section>
  );
}

function Reads({ kind, id }: { kind: 'party' | 'order'; id: string }) {
  const enums = useEnums();
  const q = useQuery({ queryKey: ['contact-access', kind, id], queryFn: async ({ signal }) => (await getJSON<{ items?: Read[] }>(`/v1/${kind === 'party' ? 'parties' : 'orders'}/${enc(id)}/contact-access?limit=${READS}`, signal)).data.items ?? [] });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.data === undefined) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  if (q.data.length === 0) return <p>{a.none}</p>;
  // ORG reads for the use of a contact, COM for why an order's are read; a person's own request is in COM's list
  const purpose = (r: Read) => {
    const field = kind === 'party' && enums.options('org.contact.purpose').some((o) => o.value === r.purpose) ? 'org.contact.purpose' : 'access.purpose';
    return enums.name(field, r.purpose);
  };
  const columns: Column<Read>[] = [
    { id: 'at', header: a.cols.at, accessorFn: (r) => r.recorded_at ?? '', cell: (c) => <DateTime at={c.row.original.recorded_at} /> },
    { id: 'who', header: a.cols.who, accessorFn: (r) => who(r.actor_id) },
    { id: 'purpose', header: a.cols.purpose, accessorFn: purpose },
    ...(kind === 'party'
      ? [{ id: 'which', header: a.cols.which, accessorFn: (r: Read) => (r.contact_ids ?? []).join(zhCN.sep) }]
      : [{ id: 'count', header: a.cols.count, accessorFn: (r: Read) => r.contacts ?? 0, sortFn: 'basic' as const }, { id: 'restricted', header: a.cols.restricted, accessorFn: (r: Read) => (r.restricted ? a.restricted : '') }]),
  ];
  return (
    <>
      <p className="text-[13px] text-idpxyz-textMuted">{a.note}</p>
      <DataTable caption={a.title} columns={columns} rows={q.data} rowKey={(r) => r.access_id ?? ''} />
    </>
  );
}
