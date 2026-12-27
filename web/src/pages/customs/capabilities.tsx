import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { Button } from '@idpxyz/ui-primitives';
import { getJSON } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, reasonProblem } from '../../components/Fields';
import { Facts, Section } from '../../components/DetailPage';
import { Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityFilter, FilterSelect, ListLayout, localInstant, localValue, newId, useEntityFilter, useParties } from '../../components/Lists';
import { withValue } from '../finance/shared';
import { capabilityQuery, type Capability } from './cases';
import { EvidenceInput, EvidenceView, ReasonDialog, enc, evidenceBody, isSet, noEvidence, refreshCustoms, type EvidenceForm } from './shared';

// 申报能力 (验收标准_阶段11_界面.md 二十三 11): by legal entity and kind of filing, the level in force and who may be handed the
// data, with every version. An administrator records the next version, which replaces the one before at once, or suspends
// it; everybody else reads.

const p = zhCN.customs.capabilities;
type Kind = 'EXPORT_DECLARATION' | 'HOUSE_MANIFEST';
type Listed = NonNullable<Capability['brokers']>[number];
const roleOf: Record<Kind, string> = { EXPORT_DECLARATION: 'CUSTOMS_BROKER', HOUSE_MANIFEST: 'MANIFEST_TRANSMITTER' };

/** One party of the list as typed; one kept from the version before keeps its evidence as it was recorded. */
export interface ListedForm {
  /** the row, whatever its place: a file uploaded for it answers after another was taken out (V2.192's review, L8) */
  key: string;
  party: string;
  from: string;
  until: string;
  evidence: EvidenceForm;
  /** as recorded: its evidence, and its validity to the second (the fields show minutes) */
  kept?: { ref: string; sha?: string; from?: string; until?: string };
}
const nobody = (): ListedForm => ({ key: newId('L'), party: '', from: localValue(serverNow()), until: '', evidence: noEvidence });

/** An instant as recorded while its field still shows it, else as typed. */
const instantOf = (typed: string, was?: string): string | null => (isSet(was) && typed === localValue(was) ? was : localInstant(typed));

/** A version's body: L0 lists nobody, L1 at least one party, each once, with its validity and registration's evidence. */
export function capabilityBody(entity: string, kind: Kind, level: string, listed: readonly ListedForm[], reason: string): Record<string, unknown> | string {
  const brokers: Record<string, unknown>[] = [];
  if (level === 'L1') {
    if (listed.length === 0) return p.needBroker;
    for (const [i, b] of listed.entries()) {
      const at = (problem: string) => zhCN.finance.titled(p.broker(i + 1), problem);
      if (!b.party) return at(zhCN.command.required(p.brokers[kind]!));
      if (listed.findIndex((o) => o.party === b.party) !== i) return at(p.twice(b.party));
      const from = instantOf(b.from, b.kept?.from);
      if (!from) return at(zhCN.command.required(p.from));
      const until = instantOf(b.until, b.kept?.until);
      if (until === null) return at(zhCN.command.required(p.until));
      if (until && Date.parse(until) <= Date.parse(from)) return at(zhCN.customs.cases.untilBefore);
      const evidence = b.kept && !b.evidence.file && !b.evidence.ref.trim() ? { evidence_ref: b.kept.ref, ...(b.kept.sha ? { evidence_sha256: b.kept.sha } : {}) } : evidenceBody(b.evidence, 'worded');
      if (typeof evidence === 'string') return at(evidence);
      brokers.push({ party_id: b.party, valid_from: from, ...(until ? { valid_until: until } : {}), ...evidence });
    }
  }
  return reasonProblem(reason) ?? { legal_entity_id: entity, filing_kind: kind, level, brokers, reason: reason.trim() };
}

export function CapabilitiesPage() {
  const search = useSearch({ strict: false }) as { entity?: string; kind?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const entity = useEntityFilter(search.entity);
  // one legal entity needs no choosing
  const le = entity.value || (entity.options.length === 1 ? entity.options[0]!.value : '');
  const kind: Kind = search.kind === 'HOUSE_MANIFEST' ? 'HOUSE_MANIFEST' : 'EXPORT_DECLARATION';
  const now = useQuery(capabilityQuery(le, kind));
  const versions = useQuery({ queryKey: ['cus-capability', le, kind, 'versions'], enabled: !!le,
    queryFn: async ({ signal }) => (await getJSON<{ items?: Capability[] }>(`/v1/filing-capabilities/versions?legal_entity_id=${enc(le)}&filing_kind=${kind}`, signal)).data.items ?? [] });
  const [dialog, setDialog] = useState<null | 'record' | 'suspend'>(null);
  const [notice, setNotice] = useState<keyof typeof p.done | null>(null);
  const set = (patch: Record<string, string>) => { setNotice(null); void navigate({ to: '/filing-capabilities', search: { ...search, ...patch } as Record<string, unknown>, replace: true }); };
  const may = allowed('cus:ManageFilingCapability');
  const x = now.data?.data;
  const none = !x?.version;
  const done = (what: keyof typeof p.done) => () => { setNotice(what); setDialog(null); refreshCustoms(qc); };
  return (
    <ListLayout title={p.title} state={{ isPending: !!le && (now.isPending || versions.isPending), isError: now.isError || versions.isError, error: now.error ?? versions.error, refetch: () => Promise.all([now.refetch(), versions.refetch()]) }}
      filters={
        <div className="flex flex-wrap items-end gap-2">
          <EntityFilter param={search.entity} onChange={(v) => set({ entity: v })} />
          <FilterSelect label={p.kind} value={kind} onChange={(v) => set({ kind: v })} any={enums.name('cus.filing_kind', 'EXPORT_DECLARATION')} options={enums.options('cus.filing_kind').filter((o) => o.value !== 'EXPORT_DECLARATION')} />
        </div>
      }
      actions={may && le && x && (
        <>
          <Button variant="default" className="h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => { setNotice(null); setDialog('record'); }}>{p.record}</Button>
          {x.status === 'ACTIVE' && !none && <Button variant="outline" className="h-9 text-[14px]" onClick={() => { setNotice(null); setDialog('suspend'); }}>{p.suspend}</Button>}
        </>
      )}>
      <p className="mb-3 text-[13px] text-idpxyz-textMuted">{p.note}{p.byLaw}{!may && p.onlyAdmin}</p>
      {!le && <p role="status">{p.chooseEntity}</p>}
      {notice && <p role="status" className="mb-3 rounded border border-idpxyz-border px-3 py-2">{p.done[notice]}</p>}
      {le && x && (
        <Section title={p.now}>
          <Facts rows={[
            [p.kind, enums.name('cus.filing_kind', kind)],
            [p.levelNow, <span key="l">{none ? p.noneYet : x.status === 'SUSPENDED' ? p.suspendedNow : enums.name('cus.level', x.level_in_force)}</span>],
            ...(none ? [] : [[p.cols.version, zhCN.customs.noText(x.version ?? 0)] as [string, string], [p.cols.reason, x.reason ?? ''] as [string, string]]),
          ]} />
          {(x.brokers ?? []).length > 0 && (
            <DataTable<Listed> caption={p.brokers[kind]!} rows={x.brokers ?? []} rowKey={(b) => b.party_id ?? ''}
              columns={[
                { id: 'party', header: p.brokerCols.party, accessorFn: (b) => b.party_id ?? '' },
                { id: 'code', header: p.brokerCols.code, accessorFn: (b) => b.customs_code ?? '' },
                { id: 'validity', header: p.brokerCols.validity, accessorFn: (b) => b.valid_from ?? '', cell: (v) => <span><DateTime at={v.row.original.valid_from} /> – {isSet(v.row.original.valid_until) ? <DateTime at={v.row.original.valid_until} /> : zhCN.customs.cases.openEnded}</span> },
                { id: 'inForce', header: p.brokerCols.inForce, accessorFn: (b) => (b.in_force ? zhCN.customs.yes : ''), cell: (v) => (v.row.original.in_force ? <Tag tone="info">{zhCN.customs.yes}</Tag> : <Tag tone="danger">{zhCN.customs.no}</Tag>) },
                { id: 'evidence', header: p.brokerCols.evidence, enableSorting: false, accessorFn: () => '', cell: (v) => <EvidenceView reference={v.row.original.evidence_ref} sha={v.row.original.evidence_sha256} /> },
              ]} />
          )}
        </Section>
      )}
      {le && versions.isSuccess && versions.data.length > 0 && (
        <Section title={p.versions}>
          <DataTable<Capability> caption={p.versions} rows={versions.data} rowKey={(v) => String(v.version)}
            columns={[
              { id: 'version', header: p.cols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
              { id: 'status', header: p.cols.status, accessorFn: (v) => enums.name('cus.capability.status', v.status) },
              { id: 'level', header: p.cols.level, accessorFn: (v) => v.level ?? '' },
              { id: 'brokers', header: p.cols.brokers, accessorFn: (v) => (v.brokers ?? []).map((b) => b.party_id).join(zhCN.sep) },
              { id: 'reason', header: p.cols.reason, accessorFn: (v) => v.reason ?? '' },
              { id: 'by', header: p.cols.by, accessorFn: (v) => who(v.recorded_by) },
              { id: 'at', header: p.cols.at, accessorFn: (v) => v.recorded_at ?? '', cell: (v) => <DateTime at={v.row.original.recorded_at} /> },
            ]} />
        </Section>
      )}
      {dialog === 'record' && x && <RecordDialog entity={le} kind={kind} now={x} onClose={() => setDialog(null)} onDone={done('record')} />}
      {dialog === 'suspend' && (
        <SuspendDialog entity={le} kind={kind} onClose={() => setDialog(null)} onDone={done('suspend')} />
      )}
    </ListLayout>
  );
}

function SuspendDialog({ entity, kind, onClose, onDone }: { entity: string; kind: Kind; onClose: () => void; onDone: () => void }) {
  return <ReasonDialog common={{ open: true, onOpenChange: (o) => { if (!o) onClose(); }, path: '/v1/filing-capabilities/suspend', onDone }} title={p.suspend} description={p.suspendNote} with={{ legal_entity_id: entity, filing_kind: kind }} />;
}

function RecordDialog({ entity, kind, now, onClose, onDone }: { entity: string; kind: Kind; now: Capability; onClose: () => void; onDone: () => void }) {
  const enums = useEnums();
  const parties = useParties(roleOf[kind]);
  const [level, setLevel] = useState(now.version ? (now.level ?? 'L0') : 'L1');
  const [listed, setListed] = useState<ListedForm[]>(() => {
    const kept = (now.brokers ?? []).map((b): ListedForm => ({ key: newId('L'), party: b.party_id ?? '', from: localValue(b.valid_from), until: localValue(b.valid_until), evidence: noEvidence, kept: { ref: b.evidence_ref ?? '', sha: b.evidence_sha256 || undefined, from: b.valid_from, until: b.valid_until } }));
    return kept.length > 0 ? kept : [nobody()];
  });
  const [reason, setReason] = useState('');
  const set = (key: string, patch: Partial<ListedForm>) => setListed((was) => was.map((b) => (b.key === key ? { ...b, ...patch } : b)));
  const who = p.brokers[kind]!;
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={p.record} description={p.recordNote} path="/v1/filing-capabilities" subject={`${entity}|${kind}`} onDone={onDone}
      body={() => capabilityBody(entity, kind, level, listed, reason)}>
      <SelectField label={p.level} value={level} onChange={setLevel} options={['L0', 'L1'].map((l) => ({ value: l, label: enums.name('cus.level', l) }))} />
      {level === 'L1' && parties.length === 0 && <p role="alert" className="text-amber-900">{p.noParties(who)}</p>}
      {level === 'L1' && listed.map((b, i) => (
        <fieldset key={b.key} aria-label={p.broker(i + 1)} className="border border-idpxyz-border rounded px-3 pb-3 flex flex-col gap-3">
          <legend className="px-1 text-[14px]">{p.broker(i + 1)}</legend>
          <SelectField label={who} value={b.party} onChange={(v) => set(b.key, { party: v, kept: undefined })} empty="" options={withValue(parties, b.party)} />
          <DateTimeField label={p.from} value={b.from} onChange={(v) => set(b.key, { from: v })} />
          <DateTimeField label={p.until} value={b.until} onChange={(v) => set(b.key, { until: v })} />
          {b.kept && <div className="flex gap-2"><span>{p.keptEvidence}</span><EvidenceView reference={b.kept.ref} sha={b.kept.sha} /></div>}
          <EvidenceInput label={p.evidence} value={b.evidence} onChange={(v) => set(b.key, { evidence: v })} worded />
          {listed.length > 1 && <Button variant="outline" className="self-start text-[13px]" onClick={() => setListed((was) => was.filter((o) => o.key !== b.key))}>{p.removeBroker}</Button>}
        </fieldset>
      ))}
      {level === 'L1' && <Button variant="outline" className="self-start text-[14px]" onClick={() => setListed((was) => [...was, nobody()])}>{p.addBroker}</Button>}
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}
