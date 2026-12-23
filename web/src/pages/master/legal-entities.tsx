import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { EvidenceField, TextField, missing } from '../../components/Fields';
import { DetailPage, Facts } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { statusTone } from './parties';

// 法人 (验收标准_阶段11_界面.md 十一 12): the tenant's legal entities, registered, then verified (ORG asks no second person
// for it: whoever may verify does; a party's roles under it need it verified).

const l = zhCN.legalEntities;
type LegalEntityRef = components['schemas']['org.LegalEntityRef'];
const enc = encodeURIComponent;

export const legalEntitiesQuery = {
  queryKey: ['legal-entities'],
  queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<{ items?: LegalEntityRef[] }>('/v1/legal-entities', signal),
};

export function LegalEntitiesPage() {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const list = useQuery(legalEntitiesQuery);
  const [registering, setRegistering] = useState(false);
  const columns = useMemo<Column<LegalEntityRef>[]>(
    () => [
      { id: 'id', header: l.cols.id, accessorFn: (r) => r.legal_entity_id ?? '', cell: (c) => <Link to="/legal-entities/$id" params={{ id: c.row.original.legal_entity_id ?? '' }} className="text-idpxyz-accent underline">{c.row.original.legal_entity_id}</Link> },
      { id: 'name', header: l.cols.name, accessorFn: (r) => r.registered_name ?? '' },
      { id: 'jurisdiction', header: l.cols.jurisdiction, accessorFn: (r) => r.jurisdiction ?? '' },
      { id: 'status', header: l.cols.status, accessorFn: (r) => enums.name('org.legal_entity.status', r.status), cell: (c) => <Tag tone={statusTone(c.row.original.status)}>{enums.name('org.legal_entity.status', c.row.original.status)}</Tag> },
      { id: 'revision', header: l.cols.revision, accessorFn: (r) => r.revision ?? 0, sortFn: 'basic' },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 py-3 border-b border-idpxyz-border flex items-center gap-3">
        <h1 className="text-[18px] font-medium text-idpxyz-textBright">{l.title}</h1>
        {allowed('org:RegisterLegalEntity') && (
          <Button variant="default" className="ml-auto h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setRegistering(true)}>{l.register}</Button>
        )}
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-4">
        {list.isPending ? <LoadingState title={zhCN.states.loading} /> : list.isError ? <ProblemView error={list.error} onRetry={() => void list.refetch()} /> : (
          <DataTable caption={l.title} columns={columns} rows={list.data.data.items ?? []} rowKey={(r) => r.legal_entity_id ?? ''}
            csv={{ name: `${l.title}.csv`, header: Object.values(l.cols), cells: (r) => [r.legal_entity_id, r.registered_name, r.jurisdiction, enums.name('org.legal_entity.status', r.status), r.revision] }} />
        )}
      </div>
      {registering && <RegisterDialog close={() => setRegistering(false)} done={() => void qc.invalidateQueries({ queryKey: ['legal-entities'] })} />}
    </div>
  );
}

function RegisterDialog({ close, done }: { close: () => void; done: () => void }) {
  const [id, setId] = useState('');
  const [name, setName] = useState('');
  const [jurisdiction, setJurisdiction] = useState('CN');
  const [evidence, setEvidence] = useState('');
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) close(); }} title={l.register} path="/v1/legal-entities" onDone={done}
      body={() => missing([[l.fields.id, id], [l.fields.name, name], [l.fields.jurisdiction, jurisdiction], [zhCN.evidence.label, evidence]]) ??
        { legal_entity_id: id.trim(), registered_name: name.trim(), jurisdiction: jurisdiction.trim().toUpperCase(), evidence_ref: evidence.trim() }}>
      <TextField label={l.fields.id} value={id} onChange={setId} required maxLength={64} autoFocus />
      <TextField label={l.fields.name} value={name} onChange={setName} required maxLength={200} />
      <TextField label={l.fields.jurisdiction} value={jurisdiction} onChange={setJurisdiction} required maxLength={2} />
      <EvidenceField value={evidence} onChange={setEvidence} />
    </CommandDialog>
  );
}

export function LegalEntityPage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const le = useQuery({ queryKey: ['legal-entity', id], queryFn: ({ signal }) => getJSON<LegalEntityRef>(`/v1/legal-entities/${enc(id)}`, signal) });
  const [verifying, setVerifying] = useState(false);
  if (le.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (le.isError) return <div className="p-4"><ProblemView error={le.error} onRetry={() => void le.refetch()} /></div>;
  const x = le.data.data;
  const refresh = () => { void qc.invalidateQueries({ queryKey: ['legal-entity', id] }); void qc.invalidateQueries({ queryKey: ['legal-entities'] }); };
  return (
    <>
      <DetailPage
        back={{ to: '/legal-entities', label: l.title }}
        title={x.registered_name ?? id}
        subtitle={x.legal_entity_id}
        status={<Tag tone={statusTone(x.status)}>{enums.name('org.legal_entity.status', x.status)}</Tag>}
        actions={x.status === 'DRAFT' && allowed('org:VerifyLegalEntity') ? <Button variant="outline" className="text-[14px]" onClick={() => setVerifying(true)}>{l.verify}</Button> : null}
        tabs={[{ id: 'overview', label: zhCN.detail.overview, content: () => (
          <Facts rows={[[l.cols.id, x.legal_entity_id], [l.cols.name, x.registered_name], [l.cols.jurisdiction, x.jurisdiction], [l.cols.status, enums.name('org.legal_entity.status', x.status)], [l.cols.revision, String(x.revision ?? '')]]} />
        ) }]}
      />
      {verifying && (
        <CommandDialog open onOpenChange={(o) => { if (!o) setVerifying(false); }} title={`${l.verify} ${x.registered_name ?? ''}`}
          path={`/v1/legal-entities/${enc(id)}/verify`} revision={le.data.etag} body={() => ({})} onDone={refresh} onReload={refresh}>
          <p>{l.verifyHint}</p>
        </CommandDialog>
      )}
    </>
  );
}
