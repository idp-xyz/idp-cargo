import { useMemo, useState } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { EvidenceField, ReasonField, TextField, missing, reasonProblem } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';

// 航司板型 (验收标准_阶段11_界面.md 十一 13): an airline's ULD data, each type with its versions. A new version is
// proposed by one person and verified or rejected by another (两人复核, 四 5): whoever proposed it sees that it waits
// for someone else and no button of their own.

const u = zhCN.uld;
type CarrierULDSpec = components['schemas']['org.CarrierULDSpec'];
type ULDSpecVersion = components['schemas']['org.ULDSpecVersion'];
type ULDFigure = components['schemas']['org.ULDFigure'];
type PartyList = components['schemas']['org.PartyList'];
const enc = encodeURIComponent;

/** The carriers, to open one's ULD data: the parties with the carrier role. */
export function UldCarriersPage() {
  const list = useInfiniteQuery({
    queryKey: ['parties', '', 'CARRIER', ''],
    initialPageParam: '',
    queryFn: async ({ pageParam, signal }) =>
      (await getJSON<PartyList>(`/v1/parties?role_code=CARRIER&limit=50${pageParam ? `&after=${enc(pageParam)}` : ''}`, signal)).data,
    getNextPageParam: (last) => last.next || undefined,
  });
  const rows = useMemo(() => list.data?.pages.flatMap((pg) => pg.parties ?? []) ?? [], [list.data]);
  const columns = useMemo<Column<(typeof rows)[number]>[]>(
    () => [
      { id: 'id', header: zhCN.parties.cols.id, accessorFn: (r) => r.party_id ?? '' },
      { id: 'name', header: zhCN.parties.cols.legalName, accessorFn: (r) => r.legal_name ?? '' },
      { id: 'open', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => <Link to="/parties/$id" params={{ id: c.row.original.party_id ?? '' }} search={{ tab: 'uld' }} className="text-idpxyz-accent underline">{u.open}</Link> },
    ],
    [],
  );
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 py-3 border-b border-idpxyz-border">
        <h1 className="text-[18px] font-medium text-idpxyz-textBright">{u.title}</h1>
        <p className="text-[14px] text-idpxyz-textMuted">{u.carriers}</p>
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-4">
        {list.isPending ? <LoadingState title={zhCN.states.loading} /> : list.isError ? <ProblemView error={list.error} onRetry={() => void list.refetch()} /> : (
          <DataTable caption={u.carriers} columns={columns} rows={rows} rowKey={(r) => r.party_id ?? ''}
            more={list.hasNextPage ? { loading: list.isFetchingNextPage, load: () => void list.fetchNextPage() } : undefined} />
        )}
      </div>
    </div>
  );
}

type UldDialog = null | 'propose' | { verify: { spec: CarrierULDSpec; version: ULDSpecVersion } } | { reject: { spec: CarrierULDSpec; version: ULDSpecVersion } };

export function UldPanel({ partyId }: { partyId: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const me = useActor();
  const qc = useQueryClient();
  const specs = useQuery({ queryKey: ['party', partyId, 'uld'], queryFn: async ({ signal }) => (await getJSON<{ items?: CarrierULDSpec[] }>(`/v1/parties/${enc(partyId)}/uld-specs`, signal)).data });
  const [dialog, setDialog] = useState<UldDialog>(null);
  const figures = (fs?: ULDFigure[]) => (fs ?? []).map((f) => `${enums.name('org.uld_spec.figure', f.figure)} ${enums.name('org.uld_spec.scope', f.scope)} ${f.value}`).join(zhCN.sep);
  if (specs.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (specs.isError) return <ProblemView error={specs.error} onRetry={() => void specs.refetch()} />;
  const items = specs.data.items ?? [];
  const refresh = () => void qc.invalidateQueries({ queryKey: ['party', partyId] });
  return (
    <Section title={u.title} actions={allowed('org:ProposeCarrierULDSpec') ? <Button variant="outline" className="text-[14px]" onClick={() => setDialog('propose')}>{u.propose}</Button> : null}>
      {items.length === 0 && <p className="text-idpxyz-textMuted">{u.noSpecs}</p>}
      {items.map((spec) => (
        <Section key={spec.uld_type} title={`${spec.uld_type}`}>
          <p className="text-[14px]">{u.summary(spec.in_force ? String(spec.in_force) : zhCN.values.unset, figures(spec.effective) || zhCN.values.unset)}</p>
          <VersionsTable versions={spec.versions ?? []} figures={figures}
            action={(v) => {
              if (v.decision) return null;
              if (v.proposed_by === me) return <Tag tone="warning">{zhCN.twoPerson.yours}</Tag>;
              if (!allowed('org:VerifyCarrierULDSpec')) return <Tag tone="warning">{zhCN.twoPerson.waiting}</Tag>;
              return (
                <div className="flex gap-1">
                  <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ verify: { spec, version: v } })}>{u.verify}</Button>
                  <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ reject: { spec, version: v } })}>{u.reject}</Button>
                </div>
              );
            }} />
        </Section>
      ))}
      {dialog && <UldCommand partyId={partyId} specs={items} dialog={dialog} close={() => setDialog(null)} done={refresh} />}
    </Section>
  );
}

function VersionsTable({ versions, figures, action }: { versions: ULDSpecVersion[]; figures: (f?: ULDFigure[]) => string; action: (v: ULDSpecVersion) => React.ReactNode }) {
  const enums = useEnums();
  const columns = useMemo<Column<ULDSpecVersion>[]>(
    () => [
      { id: 'version', header: u.versionCols.version, accessorFn: (r) => r.version ?? 0, sortFn: 'basic' },
      { id: 'figures', header: u.versionCols.figures, enableSorting: false, accessorFn: (r) => figures(r.figures) },
      { id: 'proposedBy', header: u.versionCols.proposedBy, accessorFn: (r) => who(r.proposed_by) },
      { id: 'proposedAt', header: u.versionCols.proposedAt, accessorFn: (r) => r.proposed_at ?? '', cell: (c) => <DateTime at={c.row.original.proposed_at} /> },
      { id: 'decision', header: u.versionCols.decision, accessorFn: (r) => (r.decision ? enums.name('org.uld_spec.decision', r.decision) : u.pending) },
      { id: 'decidedBy', header: u.versionCols.decidedBy, accessorFn: (r) => who(r.decided_by) },
      { id: 'reason', header: u.versionCols.reason, accessorFn: (r) => r.reason ?? '' },
      { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (c) => action(c.row.original) },
    ],
    [enums.ready, action], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return <DataTable caption={u.title} columns={columns} rows={versions} rowKey={(r) => String(r.version)} />;
}

function UldCommand({ partyId, specs, dialog, close, done }: { partyId: string; specs: CarrierULDSpec[]; dialog: Exclude<UldDialog, null>; close: () => void; done: () => void }) {
  const enums = useEnums();
  const [type, setType] = useState('PMC');
  const [lines, setLines] = useState('MAX_GROSS_KG ANY 6800');
  const [note, setNote] = useState('');
  const [evidence, setEvidence] = useState('');
  const [reason, setReason] = useState('');
  const base = `/v1/parties/${enc(partyId)}/uld-specs`;
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, onDone: done, onReload: done };
  if (dialog === 'propose') {
    const parse = (): ULDFigure[] | string => {
      const out: ULDFigure[] = [];
      for (const raw of lines.split('\n').map((l) => l.trim()).filter(Boolean)) {
        const [figure, scope, value] = raw.split(/\s+/);
        if (!figure || !scope || !value || !/^\d+$/.test(value)) return zhCN.command.required(u.fields.figures);
        out.push({ figure, scope, value: Number(value) });
      }
      return out.length ? out : zhCN.command.required(u.fields.figures);
    };
    return (
      // proposing names the revision of the type typed (x-revision-from GET .../uld-specs/{uld_type}), read when sending:
      // 0 for a type not there yet (十一之三 复查 N2)
      <CommandDialog {...common} title={u.propose} path={base} revision={() => specs.find((s) => s.uld_type === type.trim().toUpperCase())?.revision ?? 0}
        body={() => {
          const figs = parse();
          if (typeof figs === 'string') return figs;
          return missing([[u.fields.type, type], [zhCN.evidence.label, evidence]]) ?? { uld_type: type.trim().toUpperCase(), figures: figs, note: note.trim(), evidence_ref: evidence.trim() };
        }}>
        <TextField label={u.fields.type} value={type} onChange={setType} required maxLength={3} autoFocus />
        <label className="flex flex-col gap-1 text-[14px]">
          <span>{u.fields.figures}</span>
          <textarea className="min-h-[90px] rounded border border-idpxyz-border bg-idpxyz-inputBg px-2 py-1.5 font-mono text-[14px]" value={lines} onChange={(e) => setLines(e.target.value)} />
          <span className="text-[13px] text-idpxyz-textMuted">{enums.options('org.uld_spec.figure').map((o) => `${o.value} ${o.label}`).join(zhCN.sep)}</span>
        </label>
        <TextField label={u.fields.note} value={note} onChange={setNote} maxLength={200} />
        <EvidenceField value={evidence} onChange={setEvidence} />
      </CommandDialog>
    );
  }
  const target = 'verify' in dialog ? dialog.verify : dialog.reject;
  const path = `${base}/${enc(target.spec.uld_type ?? '')}/${'verify' in dialog ? 'verify' : 'reject'}`;
  // the type's revision as last read: after 重新读取 the dialog moves on to the new one
  const latestRevision = specs.find((s) => s.uld_type === target.spec.uld_type)?.revision ?? target.spec.revision;
  if ('verify' in dialog)
    return (
      <CommandDialog {...common} title={`${u.verify} ${target.spec.uld_type} v${target.version.version}`} path={path} revision={latestRevision} body={() => ({ version: target.version.version })}>
        <p>{u.verifyConfirm}</p>
      </CommandDialog>
    );
  return (
    <CommandDialog {...common} title={`${u.reject} ${target.spec.uld_type} v${target.version.version}`} path={path} revision={latestRevision}
      body={() => reasonProblem(reason) ?? { version: target.version.version, reason: reason.trim() }}>
      <ReasonField value={reason} onChange={setReason} />
    </CommandDialog>
  );
}

