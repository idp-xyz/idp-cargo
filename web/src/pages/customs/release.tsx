import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { customsSays } from '../../i18n/customs';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, ReasonField, SelectField, TextField, reasonProblem } from '../../components/Fields';
import { DetailPage, Facts, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime, timeText, workerActor } from '../../components/Values';
import { localInstant, newId, useParties } from '../../components/Lists';
import { withValue } from '../finance/shared';
import { conditionTone, stopping, type Condition } from './releases';
import {
  ConfirmDialog, DocumentLink, EvidenceInput, EvidenceView, Notice, ReasonDialog, ShipmentLink, enc, evidenceBody, handOverTone, isSet, noEvidence, phaseTone, refreshCustoms, reread, usePdf,
  type Common, type EvidenceForm, type Tone,
} from './shared';

// 放货案页 (验收标准_阶段11_界面.md 二十三 15): one house document's release: the four conditions of the latest check with who to ask,
// the authorizations to the destination agent, the instructions and notices to send, and what the agent reported. An
// authorization is no delivery; DOC works out the phase and decides every step.

const g = zhCN.customs.releases;
type Release = components['schemas']['doc.CargoRelease'];
type Authorization = components['schemas']['doc.ReleaseAuthorizationView'];
type Check = components['schemas']['doc.ReleaseCheckView'];
type Sending = components['schemas']['doc.ReleaseSendingView'];
type Report = components['schemas']['doc.ReleaseReportView'];
type Dialog = null | 'check' | 'override' | 'authorize' | 'revoke' | 'report' | 'close' | { outcome: Sending };

export const releaseQuery = (id: string) => ({ queryKey: ['doc-release', id], queryFn: ({ signal }: { signal: AbortSignal }) => getJSON<Release>(`/v1/cargo-releases/${enc(id)}`, signal) });

/** The latest authorization, when it was not revoked: in force until its end, if it has one. */
export function inForce(x: Release, now: Date): Authorization | null {
  const a = (x.authorizations ?? []).at(-1);
  return a && !isSet(a.revoked_at) && (!isSet(a.valid_until) || now.getTime() < new Date(a.valid_until).getTime()) ? a : null;
}

/** The authorizations the agent reported no release of yet: each is reported once. */
export function unreported(x: Release): Authorization[] {
  const used = new Set((x.reports ?? []).filter((r) => r.kind === 'RELEASED').map((r) => r.authorization_no));
  return (x.authorizations ?? []).filter((a) => !used.has(a.no));
}

/** The originals the agent reported no surrender of yet, by serial. */
export function originalsOut(x: Release): number[] {
  if (x.release_type !== 'ORIGINALS') return [];
  const back = new Set((x.reports ?? []).filter((r) => r.kind === 'ORIGINAL_SURRENDERED').map((r) => r.original_serial));
  return Array.from({ length: x.original_count ?? 0 }, (_, i) => i + 1).filter((n) => !back.has(n));
}

/** What a case takes by its phase and its records (DOC decides). */
export function releaseSteps(x: Release, now: Date): { check: boolean; override: boolean; authorize: boolean; revoke: boolean; report: boolean; close: boolean } {
  const open = x.status !== 'CLOSED' && x.phase !== 'CLOSED';
  const live = inForce(x, now);
  const used = !!live && !unreported(x).includes(live);
  const credit = (x.checks ?? []).at(-1)?.conditions?.find((c) => c.condition === 'CREDIT');
  return { check: open, override: open && credit?.result === 'UNKNOWN', authorize: open && !live && x.phase === 'READY', revoke: open && !!live, report: open && (unreported(x).length > 0 || originalsOut(x).length > 0), close: open && (!live || used) };
}

/** What a sending may be recorded as next: nothing follows a sent or a failed one. */
export function sendingOutcomes(status?: string): string[] {
  return status === 'PREPARED' ? ['SENT', 'FAILED', 'UNKNOWN'] : status === 'UNKNOWN' ? ['SENT', 'FAILED'] : [];
}
export function sendingTone(status?: string): Tone {
  return status === 'PREPARED' ? 'warning' : status === 'SENT' ? 'info' : handOverTone(status);
}

export interface AuthorizeForm {
  agent: string;
  channel: string;
  releaseTo: string;
  until: string;
}
export function authorizeBody(f: AuthorizeForm, originals: boolean, now: Date): Record<string, unknown> | string {
  if (!f.agent) return zhCN.command.required(g.agent);
  const until = localInstant(f.until);
  if (until === null) return zhCN.command.required(g.until);
  if (until && new Date(until).getTime() <= now.getTime()) return g.untilPast;
  return { agent_party_id: f.agent, channel: f.channel, ...(originals && f.releaseTo.trim() ? { release_to: f.releaseTo.trim() } : {}), ...(until ? { valid_until: until } : {}) };
}

export interface ReportForm {
  kind: string;
  authorization: string;
  deliveredTo: string;
  serial: string;
  at: string;
  evidence: EvidenceForm;
}
/** authorizations: a release is reported under one of them, not before it; nothing is reported before it happened. */
export function reportBody(f: ReportForm, authorizations: readonly Authorization[], now: Date): Record<string, unknown> | string {
  const at = localInstant(f.at);
  if (!at) return zhCN.command.required(g.reportedAt);
  if (new Date(at).getTime() > now.getTime()) return g.reportedLater;
  const released = f.kind === 'RELEASED';
  if (released && !f.deliveredTo.trim()) return zhCN.command.required(g.deliveredTo);
  const given = authorizations.find((a) => String(a.no) === f.authorization)?.at;
  if (released && given && new Date(at).getTime() < new Date(given).getTime()) return g.reportedBefore;
  if (!released && !f.serial) return zhCN.command.required(g.serial);
  const evidence = evidenceBody(f.evidence, 'file');
  if (typeof evidence === 'string') return evidence;
  return { kind: f.kind, reported_at: at, ...(released ? { authorization_no: Number(f.authorization), delivered_to: f.deliveredTo.trim() } : { original_serial: Number(f.serial) }), ...evidence };
}

export function CargoReleasePage() {
  const { id = '' } = useParams({ strict: false }) as { id?: string };
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(releaseQuery(id));
  const pdf = usePdf();
  const [dialog, setDialog] = useState<Dialog>(null);
  const [notice, setNotice] = useState<keyof typeof g.done | null>(null);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const etag = q.data.etag;
  const now = new Date(serverNow());
  const may = releaseSteps(x, now);
  const live = inForce(x, now);
  const latest = (x.checks ?? []).at(-1);
  const released = (x.reports ?? []).filter((r) => r.kind === 'RELEASED');
  const unsent = (x.sendings ?? []).some((s) => sendingOutcomes(s.status).length > 0);
  const setTab = (t: string) => { setNotice(null); void navigate({ to: '/cargo-releases/$id', params: { id }, search: { tab: t } as Record<string, unknown>, replace: true }); };
  const act = (label: string, perm: string, dlg: Dialog, when: boolean) =>
    when && allowed(perm) ? <Button key={label} variant="outline" className="text-[14px]" onClick={() => { setNotice(null); setDialog(dlg); }}>{label}</Button> : null;
  const common = (path: string, what: keyof typeof g.done): Common => ({
    open: true, onOpenChange: (v) => { if (!v) setDialog(null); }, path: `/v1/cargo-releases/${enc(id)}/${path}`, revision: etag, onReload: () => reread(q.refetch),
    onDone: () => { setNotice(what); setDialog(null); refreshCustoms(qc); },
  });
  const says = notice && <Notice>{g.done[notice]}</Notice>;
  const revoke = act(g.revoke, 'doc:RevokeCargoRelease', 'revoke', may.revoke);

  const overview = () => (
    <>
      {says}
      <Notice tone={x.phase === 'CONDITIONS_CHANGED' ? 'danger' : ['BLOCKED', 'REVOKED', 'EXPIRED'].includes(x.phase ?? '') ? 'warning' : 'plain'}>{g.phaseNote[x.phase ?? ''] ?? ''}</Notice>
      {released.map((r) => <Notice key={r.no}>{g.delivered(r.delivered_to ?? '', timeText(r.reported_at))}</Notice>)}
      {(x.authorizations ?? []).some((a) => a.late) && <Notice tone="danger">{g.revokedLate}</Notice>}
      {unsent && <Notice tone="warning">{g.unsent}</Notice>}
      <Section title={g.conditions} actions={<>{/* what DOC asks for, granted by name only: not the documents staff's doc:* */}{act(g.override, 'doc:OverrideCreditCheck', 'override', may.override)}{act(g.check, 'doc:CheckCargoRelease', 'check', may.check)}</>}>
        {latest && <p className="text-[13px] text-idpxyz-textMuted">{g.checkedAt(latest.no ?? 0)} · <DateTime at={latest.at} /></p>}
        <Conditions list={latest?.conditions ?? []} caption={g.conditions} />
      </Section>
      <Section title={g.tabs.overview}>
        <Facts rows={[
          [g.facts.document, <DocumentLink key="d" id={x.document_id} />],
          [g.facts.shipment, <ShipmentLink key="s" id={x.shipment_id} tab="customs" />],
          [g.facts.legalEntity, x.legal_entity_id ?? ''],
          [g.facts.type, enums.name('doc.release', x.release_type)],
          ...(x.release_type === 'ORIGINALS' ? [[g.facts.originals, String(x.original_count ?? 0)] as [string, string]] : []),
          [g.facts.opened, <span key="o">{who(x.opened_by)} · <DateTime at={x.opened_at} /></span>],
          ...(x.close_reason ? [[g.facts.closed, x.close_reason] as [string, string]] : []),
        ]} />
      </Section>
    </>
  );

  const authorizations = () => (
    <Section title={g.tabs.authorizations}>
      {says}
      {(x.authorizations ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{g.noAuthorizations}</p> : (
        <DataTable<Authorization> caption={g.tabs.authorizations} rows={x.authorizations ?? []} rowKey={(a) => String(a.no)}
          columns={[
            { id: 'no', header: g.authCols.no, accessorFn: (a) => a.no ?? 0, sortFn: 'basic' },
            { id: 'agent', header: g.authCols.agent, accessorFn: (a) => a.agent_party_id ?? '' },
            { id: 'to', header: g.authCols.to, accessorFn: (a) => releaseToText(a.release_to) },
            { id: 'until', header: g.authCols.until, accessorFn: (a) => (isSet(a.valid_until) ? a.valid_until : ''), cell: (v) => {
              const a = v.row.original;
              return isSet(a.valid_until) ? <span className="flex flex-wrap gap-1"><DateTime at={a.valid_until} />{!isSet(a.revoked_at) && new Date(a.valid_until) <= now && <Tag tone="warning">{g.expired}</Tag>}</span> : zhCN.customs.cases.openEnded;
            } },
            { id: 'by', header: g.authCols.by, accessorFn: (a) => who(a.by) },
            { id: 'at', header: g.authCols.at, accessorFn: (a) => a.at ?? '', cell: (v) => <DateTime at={v.row.original.at} /> },
            { id: 'revoked', header: g.authCols.revoked, accessorFn: (a) => (isSet(a.revoked_at) ? a.revoked_at : ''), cell: (v) => (isSet(v.row.original.revoked_at) ? <span className="flex flex-wrap gap-1">{who(v.row.original.revoked_by)} · <DateTime at={v.row.original.revoked_at} />{v.row.original.late && <Tag tone="danger">{g.late}</Tag>}</span> : null) },
            { id: 'reason', header: g.authCols.reason, accessorFn: (a) => a.revoke_reason ?? '' },
          ]} />
      )}
    </Section>
  );

  const sendings = () => (
    <Section title={g.tabs.sendings}>
      {says}
      {pdf.problem}
      {(x.sendings ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{g.noSendings}</p> : (
        <DataTable<Sending> caption={g.tabs.sendings} rows={x.sendings ?? []} rowKey={(s) => String(s.no)}
          columns={[
            { id: 'no', header: g.sendingCols.no, accessorFn: (s) => s.no ?? 0, sortFn: 'basic' },
            { id: 'kind', header: g.sendingCols.kind, accessorFn: (s) => enums.name('doc.cargo_release.sending', s.kind) },
            { id: 'to', header: g.sendingCols.to, accessorFn: (s) => s.recipient_party_id ?? '' },
            { id: 'channel', header: g.sendingCols.channel, accessorFn: (s) => enums.name('doc.dispatch.channel', s.channel) },
            { id: 'status', header: g.sendingCols.status, accessorFn: (s) => enums.name('doc.dispatch.state', s.status), cell: (v) => <Tag tone={sendingTone(v.row.original.status)}>{enums.name('doc.dispatch.state', v.row.original.status)}</Tag> },
            { id: 'reference', header: g.sendingCols.reference, enableSorting: false, accessorFn: (s) => (s.outcomes ?? []).map((o) => o.reference).filter(Boolean).join(zhCN.sep) },
            { id: 'at', header: g.sendingCols.at, accessorFn: (s) => s.at ?? '', cell: (v) => <DateTime at={v.row.original.at} /> },
            { id: 'ops', header: '', enableSorting: false, accessorFn: () => '', cell: (v) => {
              const s = v.row.original;
              return (
                <span className="flex flex-wrap gap-1">
                  <Button variant="outline" className="text-[14px]" aria-label={`${g.pdf} ${s.no}`} onClick={() => void pdf.save(`/v1/cargo-releases/${enc(id)}/sendings/${s.no}/pdf`, g.pdfOf(id, s.no ?? 0))}>{g.pdf}</Button>
                  {act(g.outcome, 'doc:RecordCargoReleaseSending', { outcome: s }, sendingOutcomes(s.status).length > 0)}
                </span>
              );
            } },
          ]} />
      )}
    </Section>
  );

  const reports = () => (
    <Section title={g.tabs.reports} actions={act(g.report, 'doc:RecordCargoReleaseReport', 'report', may.report)}>
      {says}
      {(x.authorizations ?? []).length === 0 && x.phase !== 'CLOSED' && <p className="text-idpxyz-textMuted">{g.noAuthorization}</p>}
      {(x.reports ?? []).length === 0 ? <p className="text-idpxyz-textMuted">{g.noReports}</p> : (
        <DataTable<Report> caption={g.tabs.reports} rows={x.reports ?? []} rowKey={(r) => String(r.no)}
          columns={[
            { id: 'no', header: g.reportCols.no, accessorFn: (r) => r.no ?? 0, sortFn: 'basic' },
            { id: 'kind', header: g.reportCols.kind, accessorFn: (r) => enums.name('doc.cargo_release.report', r.kind) },
            { id: 'authorization', header: g.authorizationNo, accessorFn: (r) => r.authorization_no ?? 0, sortFn: 'basic', cell: (v) => (v.row.original.authorization_no ? String(v.row.original.authorization_no) : null) },
            { id: 'to', header: g.reportCols.to, accessorFn: (r) => r.delivered_to ?? '' },
            { id: 'serial', header: g.reportCols.serial, accessorFn: (r) => (r.original_serial ? g.serialOf(r.original_serial) : '') },
            { id: 'at', header: g.reportCols.reportedAt, accessorFn: (r) => r.reported_at ?? '', cell: (v) => <DateTime at={v.row.original.reported_at} /> },
            { id: 'evidence', header: zhCN.customs.evidence.column, enableSorting: false, accessorFn: () => '', cell: (v) => <EvidenceView module="DOC" reference={v.row.original.evidence_ref} sha={v.row.original.evidence_sha256} /> },
            { id: 'by', header: g.reportCols.by, accessorFn: (r) => who(r.by) },
          ]} />
      )}
    </Section>
  );

  const checks = () => (
    <>
      <Section title={g.tabs.checks}>
        {(x.checks ?? []).slice().reverse().map((k: Check) => (
          <details key={k.no} className="rounded border border-idpxyz-border px-3 py-2">
            <summary className="cursor-pointer select-none">{g.checkedAt(k.no ?? 0)} · <DateTime at={k.at} /> · {k.by === workerActor ? g.system : who(k.by)} · {g.checkCols.version} {k.version}{stopping(k.conditions).length > 0 && ` · ${stopping(k.conditions).map((c) => enums.name('doc.cargo_release.condition', c.condition)).join(zhCN.sep)}`}</summary>
            <div className="mt-2"><Conditions list={k.conditions ?? []} caption={g.checkedAt(k.no ?? 0)} /></div>
          </details>
        ))}
      </Section>
      {(x.overrides ?? []).length > 0 && (
        <Section title={g.overrides}>
          <DataTable caption={g.overrides} rows={x.overrides ?? []} rowKey={(o) => String(o.no)}
            columns={[
              { id: 'no', header: g.overrideCols.no, accessorFn: (o) => o.no ?? 0, sortFn: 'basic' },
              { id: 'reason', header: g.overrideCols.reason, accessorFn: (o) => o.reason ?? '' },
              { id: 'by', header: g.overrideCols.by, accessorFn: (o) => who(o.by) },
              { id: 'at', header: g.overrideCols.at, accessorFn: (o) => o.at ?? '', cell: (v) => <DateTime at={v.row.original.at} /> },
            ]} />
        </Section>
      )}
    </>
  );

  const tabs = [
    { id: 'overview', label: g.tabs.overview, content: overview },
    { id: 'authorizations', label: g.tabs.authorizations, content: authorizations },
    { id: 'sendings', label: g.tabs.sendings, content: sendings },
    { id: 'reports', label: g.tabs.reports, content: reports },
    { id: 'checks', label: g.tabs.checks, content: checks },
  ];
  const tab = search.tab;
  return (
    <>
      <DetailPage back={{ to: '/cargo-releases', label: g.title }} title={x.case_id ?? id}
        subtitle={<span className="flex flex-wrap gap-x-3"><DocumentLink id={x.document_id} /><ShipmentLink id={x.shipment_id} tab="customs" /><span>{enums.name('doc.release', x.release_type)}</span></span>}
        status={<Tag tone={phaseTone(x.phase)}>{enums.name('doc.cargo_release.phase', x.phase)}</Tag>}
        actions={[...(x.phase === 'CONDITIONS_CHANGED' ? [revoke] : []), act(g.authorize, 'doc:AuthorizeCargoRelease', 'authorize', may.authorize), act(g.report, 'doc:RecordCargoReleaseReport', 'report', may.report), ...(x.phase === 'CONDITIONS_CHANGED' ? [] : [revoke]), act(g.close, 'doc:CloseCargoRelease', 'close', may.close)]}
        tabs={tabs} tab={tabs.some((t) => t.id === tab) ? tab : 'overview'} onTab={setTab} />
      {dialog === 'check' && <ConfirmDialog common={common('check', 'check')} title={g.check} description={g.checkNote} />}
      {dialog === 'override' && <ReasonDialog common={common('credit-override', 'override')} title={g.override} description={g.overrideNote} />}
      {dialog === 'authorize' && <AuthorizeDialog x={x} common={common('authorize', 'authorize')} />}
      {dialog === 'revoke' && <RevokeDialog late={!!live && released.some((r) => r.authorization_no === live.no)} common={common('revoke', 'revoke')} />}
      {dialog === 'report' && <ReportDialog x={x} common={common('reports', 'report')} />}
      {dialog === 'close' && <ReasonDialog common={common('close', 'close')} title={g.close} description={g.closeNote} />}
      {dialog && typeof dialog === 'object' && <SendingDialog sending={dialog.outcome} common={common(`sendings/${dialog.outcome.no}/outcome`, 'outcome')} />}
    </>
  );
}

/** To whom an authorization releases: what DOC writes for the originals' holder in Chinese, else the name given. */
export function releaseToText(to?: string): string {
  const holder = /^the holder of an original bill of version (\d+)$/.exec(to ?? '');
  return holder ? g.holderOf(Number(holder[1])) : (to ?? '');
}

/** A condition's basis in Chinese, whoever overrode FIN by their name (DOC keeps the id; V2.199's review, M3). */
export function basisShown(basis?: string): string {
  return customsSays((basis ?? '').replace(/^(FIN has no decision; overridden by )(\S+)( at )/, (_, before: string, id: string, after: string) => `${before}${who(id)}${after}`));
}

function Conditions({ list, caption }: { list: Condition[]; caption: string }) {
  const enums = useEnums();
  return (
    <DataTable<Condition> caption={caption} rows={list} rowKey={(c) => c.condition ?? ''}
      columns={[
        { id: 'condition', header: g.conditionCols.condition, enableSorting: false, accessorFn: (c) => enums.name('doc.cargo_release.condition', c.condition) },
        { id: 'result', header: g.conditionCols.result, enableSorting: false, accessorFn: (c) => enums.name('doc.cargo_release.result', c.result), cell: (v) => <Tag tone={conditionTone(v.row.original.result)}>{enums.name('doc.cargo_release.result', v.row.original.result)}</Tag> },
        { id: 'basis', header: g.conditionCols.basis, enableSorting: false, accessorFn: (c) => basisShown(c.basis) },
        { id: 'who', header: g.conditionCols.who, enableSorting: false, accessorFn: (c) => (stopping([c]).length > 0 ? (g.who[c.condition ?? ''] ?? '') : '') },
      ]} />
  );
}

function AuthorizeDialog({ x, common }: { x: Release; common: Common }) {
  const enums = useEnums();
  const agents = useParties('OVERSEAS_AGENT');
  const originals = x.release_type === 'ORIGINALS';
  const [f, setF] = useState<AuthorizeForm>({ agent: (x.authorizations ?? []).at(-1)?.agent_party_id ?? '', channel: 'EMAIL_PDF', releaseTo: '', until: '' });
  const set = (patch: Partial<AuthorizeForm>) => setF((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog {...common} title={g.authorize} submitLabel={g.authorize} description={g.authorizeNote} body={() => authorizeBody(f, originals, new Date(serverNow()))}>
      <SelectField label={g.agent} value={f.agent} onChange={(v) => set({ agent: v })} empty="" hint={agents.length === 0 ? g.noAgents : g.agentHint} options={withValue(agents, f.agent)} />
      {originals ? <TextField label={g.releaseTo} hint={g.holderHint} value={f.releaseTo} onChange={(v) => set({ releaseTo: v })} maxLength={200} /> : <p>{g.toConsignee}</p>}
      <SelectField label={g.channel} value={f.channel} onChange={(v) => set({ channel: v })} options={enums.options('doc.dispatch.channel')} />
      <DateTimeField label={g.until} hint={g.untilHint} value={f.until} onChange={(v) => set({ until: v })} />
    </CommandDialog>
  );
}

function RevokeDialog({ late, common }: { late: boolean; common: Common }) {
  const enums = useEnums();
  const [channel, setChannel] = useState('EMAIL_PDF');
  const [reason, setReason] = useState('');
  return (
    <CommandDialog {...common} title={g.revoke} submitLabel={g.revoke} description={g.revokeNote} body={() => reasonProblem(reason) ?? { reason: reason.trim(), channel }}>
      {late && <p className="text-red-800">{g.revokeLate}</p>}
      <SelectField label={g.channel} value={channel} onChange={setChannel} options={enums.options('doc.dispatch.channel')} />
      <ReasonField value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

function ReportDialog({ x, common }: { x: Release; common: Common }) {
  const enums = useEnums();
  const open = unreported(x);
  const out = originalsOut(x);
  const kinds = [...(open.length > 0 ? ['RELEASED'] : []), ...(out.length > 0 ? ['ORIGINAL_SURRENDERED'] : [])];
  // an original comes back before the cargo goes out: it is offered first while no authorization stands
  const [f, setF] = useState<ReportForm>({ kind: kinds[0] ?? '', authorization: String(open.at(-1)?.no ?? ''), deliveredTo: '', serial: out.length === 1 ? String(out[0]) : '', at: '', evidence: noEvidence });
  const set = (patch: Partial<ReportForm>) => setF((was) => ({ ...was, ...patch }));
  return (
    <CommandDialog {...common} title={g.report} description={g.reportNote} body={() => reportBody(f, x.authorizations ?? [], new Date(serverNow()))}>
      <SelectField label={g.reportKind} value={f.kind} onChange={(v) => set({ kind: v })} options={kinds.map((k) => ({ value: k, label: enums.name('doc.cargo_release.report', k) }))} />
      {f.kind === 'RELEASED' && <SelectField label={g.authorizationNo} value={f.authorization} onChange={(v) => set({ authorization: v })} options={open.map((a) => ({ value: String(a.no), label: g.authorizationOf(a.no ?? 0, a.agent_party_id ?? '') }))} />}
      {f.kind === 'RELEASED' && <TextField label={g.deliveredTo} value={f.deliveredTo} onChange={(v) => set({ deliveredTo: v })} required maxLength={200} />}
      {f.kind === 'ORIGINAL_SURRENDERED' && <SelectField label={g.serial} value={f.serial} onChange={(v) => set({ serial: v })} empty="" options={out.map((n) => ({ value: String(n), label: g.serialOf(n) }))} />}
      <DateTimeField label={g.reportedAt} hint={g.reportedAtHint} value={f.at} onChange={(v) => set({ at: v })} seconds />
      <EvidenceInput module="DOC" label={g.reportFile} value={f.evidence} onChange={(v) => set({ evidence: v })} />
    </CommandDialog>
  );
}

function SendingDialog({ sending, common }: { sending: Sending; common: Common }) {
  const enums = useEnums();
  const options = sendingOutcomes(sending.status);
  const [outcome, setOutcome] = useState(options[0] ?? '');
  const [reference, setReference] = useState('');
  return (
    <CommandDialog {...common} title={g.outcome} description={g.outcomeNote} subject={String(sending.no)}
      body={() => (outcome === 'SENT' && !reference.trim() ? zhCN.command.required(g.reference) : { outcome, ...(reference.trim() ? { reference: reference.trim() } : {}) })}>
      <SelectField label={g.outcomeField} value={outcome} onChange={setOutcome} options={options.map((o) => ({ value: o, label: enums.name('doc.dispatch.state', o) }))} />
      <TextField label={g.reference} hint={g.referenceHint} value={reference} onChange={setReference} required={outcome === 'SENT'} maxLength={200} />
    </CommandDialog>
  );
}

/** Opens the release case of a house document: DOC checks the four conditions as it opens. */
export function OpenReleaseDialog({ document, onClose, onDone }: { document: string; onClose: () => void; onDone: (id: string) => void }) {
  const [id] = useState(() => newId('RL'));
  return (
    <CommandDialog open onOpenChange={(o) => { if (!o) onClose(); }} title={g.open} submitLabel={g.open} description={g.openNote} path="/v1/cargo-releases" subject={document} body={() => ({ case_id: id, document_id: document })} onDone={(_, sent) => onDone(String(sent.case_id))}>
      {null}
    </CommandDialog>
  );
}
