import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useParams } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { useEnums } from '../../api/enums';
import { useActor, useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { runReason } from '../../i18n/compliance';
import { ReasonField, SelectField, missing, reasonProblem } from '../../components/Fields';
import { Already, DetailPage, Facts, Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { reread } from '../finance/shared';
import { CaseStatus, Level, Subject, caseQuery, caseSteps, enc, highest, latestRun, listsQuery, refreshScreening, saysOf, subjectText, type ScreeningCase, type ScreeningMatch, type ScreeningRun } from './shared';
import { ScreenNow } from './now';

// One subject's screening case (验收标准_阶段11_界面.md 二十七 2): what its latest run matched and what stands of it, every run
// and decision, and the three decisions. CUS holds who may decide; a decision is never changed.

const s = zhCN.screening.case;
type Doing = 'release' | 'review' | 'confirm';
type Decision = NonNullable<ScreeningCase['decisions']>[number];

export function ScreeningCasePage() {
  const { id } = useParams({ strict: false }) as { id: string };
  const allowed = useCan();
  if (!allowed('cus:ReadScreening')) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <OneCase key={id} id={id} />;
}

function OneCase({ id }: { id: string }) {
  const allowed = useCan();
  const me = useActor();
  const enums = useEnums();
  const qc = useQueryClient();
  const q = useQuery(caseQuery(id));
  const lists = useQuery(listsQuery);
  const [doing, setDoing] = useState<Doing | null>(null);
  const [notice, setNotice] = useState('');
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (!q.data) return <div className="p-4"><ProblemView error={q.error} onRetry={() => void q.refetch()} /></div>;
  const x = q.data.data;
  const run = latestRun(x);
  const steps = caseSteps(x, me, allowed);
  const listName = (m: ScreeningMatch) => s.listAt(lists.data?.find((l) => l.list_id === m.list_id)?.title ?? m.list_id ?? '', m.version ?? 0);
  const start = (d: Doing) => { setNotice(''); setDoing(d); };
  const party = x.subject_kind === 'PARTY';
  const text = subjectText(x, (r) => enums.name('com.party.role', r));
  const top = (
    <>
      <Notice>{notice}</Notice>
      <p role="status" className="mb-2">{saysOf(x)}</p>
      {steps.why && <p role="status" className="mb-2 text-amber-900">{steps.why}</p>}
    </>
  );
  const common = { x, onClose: () => setDoing(null), onReload: () => reread(q.refetch), revision: q.data.etag,
    onDone: (what: Doing, status?: string) => { setDoing(null); setNotice(what === 'release' && status === 'PENDING_REVIEW' ? s.done.pending : s.done[what]); refreshScreening(qc); } };
  return (
    <>
      <DetailPage back={{ to: '/screening', label: zhCN.screening.title }} title={s.title(id)} subtitle={text} status={<CaseStatus status={x.status} />}
        actions={<>
          {steps.release && <Button variant="outline" className="text-[14px]" onClick={() => start('release')}>{s.release.button}</Button>}
          {steps.review && <Button variant="outline" className="text-[14px]" onClick={() => start('review')}>{s.review.button}</Button>}
          {steps.confirm && <Button variant="outline" className="text-[14px]" onClick={() => start('confirm')}>{s.confirm.button}</Button>}
          <ScreenNow kind={party ? 'party' : 'order'} id={(party ? x.subject_id : x.order_id) ?? ''} label={s.rescreen} />
        </>}
        tabs={[
          { id: 'now', label: s.tabs.now, content: () => <>{top}<Now x={x} run={run} listName={listName} /></> },
          { id: 'history', label: s.tabs.history, content: () => <Runs x={x} listName={listName} /> },
          { id: 'decisions', label: s.tabs.decisions, content: () => <Decisions x={x} /> },
        ]} />
      {doing === 'release' && <ReleaseDialog {...common} />}
      {doing === 'review' && <ReviewDialog {...common} />}
      {doing === 'confirm' && <ConfirmDialog {...common} />}
    </>
  );
}

function Now({ x, run, listName }: { x: ScreeningCase; run?: ScreeningRun; listName: (m: ScreeningMatch) => string }) {
  const f = s.facts;
  const release = (x.decisions ?? []).filter((d) => d.kind === 'RELEASE' && d.run_no === run?.no).at(-1);
  return (
    <>
      <div className="mb-6">
        <Facts rows={[
          [f.subject, <Subject key="s" c={x} />],
          [f.name, run?.name],
          [f.identifiers, (run?.identifiers ?? []).join(zhCN.sep)],
          [f.country, run?.country],
          ...(x.subject_kind === 'ORDER_ADDRESS' ? [[f.order, x.order_id], [f.operator, who(run?.operator)]] as Array<[string, string | undefined]> : []),
          [f.screened, <span key="at"><DateTime at={run?.at} /> {who(run?.by)}</span>],
          [f.reason, runReason(run?.reason)],
        ]} />
      </div>
      <Section title={s.matches}><Matches run={run} listName={listName} /></Section>
      {release && x.status === 'PENDING_REVIEW' && <Section title={s.release.title}><Facts rows={[[s.decisionCols.reason, release.reason], [s.decisionCols.basis, release.basis], [s.decisionCols.by, <span key="by">{who(release.by)} · <DateTime at={release.at} /></span>]]} /></Section>}
    </>
  );
}

function Matches({ run, listName }: { run?: ScreeningRun; listName: (m: ScreeningMatch) => string }) {
  const enums = useEnums();
  const rows = run?.matches ?? [];
  if (rows.length === 0) return <p>{s.noMatches}</p>;
  const on = (m: ScreeningMatch) => s.on[m.on ?? ''] ?? m.on ?? '';
  return (
    <DataTable<ScreeningMatch> caption={s.matches} rows={rows} rowKey={(m, i) => `${m.list_id}/${m.version}/${m.entry_no}/${i}`}
      columns={[
        { id: 'level', header: s.matchCols.level, accessorFn: (m) => enums.name('cus.screening.level', m.level), cell: (c) => <Level level={c.row.original.level} /> },
        { id: 'list', header: s.matchCols.list, accessorFn: listName, cell: (c) => <span className="flex flex-col"><span>{listName(c.row.original)}</span><span className="text-[13px] text-idpxyz-textMuted">{enums.name('cus.screening.list_kind', c.row.original.kind)}</span></span> },
        { id: 'entry', header: s.matchCols.entry, accessorFn: (m) => s.entry(m.entry_name ?? '', m.entry_no ?? 0) },
        { id: 'on', header: s.matchCols.on, accessorFn: on },
        { id: 'holds', header: s.matchCols.holds, accessorFn: (m) => (m.holds ? s.holds : s.hints), cell: (c) => (c.row.original.holds ? <Tag tone="danger">{s.holds}</Tag> : s.hints) },
      ]} />
  );
}

function Runs({ x, listName }: { x: ScreeningCase; listName: (m: ScreeningMatch) => string }) {
  const enums = useEnums();
  const [shown, setShown] = useState<number | null>(null);
  const rows = [...(x.runs ?? [])].reverse();
  const run = rows.find((r) => r.no === shown);
  return (
    <>
      <DataTable<ScreeningRun> caption={s.tabs.history} rows={rows} rowKey={(r) => String(r.no)}
        columns={[
          { id: 'no', header: s.runCols.no, accessorFn: (r) => r.no ?? 0, sortFn: 'basic' },
          { id: 'at', header: s.runCols.at, accessorFn: (r) => r.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
          { id: 'by', header: s.runCols.by, accessorFn: (r) => who(r.by) },
          { id: 'reason', header: s.runCols.reason, accessorFn: (r) => runReason(r.reason) },
          { id: 'outcome', header: s.runCols.outcome, accessorFn: (r) => enums.name('cus.screening.status', r.outcome) },
          { id: 'matches', header: s.runCols.matches, accessorFn: (r) => (r.matches ?? []).length, sortFn: 'basic', cell: (c) => {
            const n = (c.row.original.matches ?? []).length;
            return n > 0 ? <button type="button" className="text-idpxyz-accent underline" aria-label={s.matchesOf(c.row.original.no ?? 0, n)} aria-expanded={shown === c.row.original.no} onClick={() => setShown(shown === c.row.original.no ? null : (c.row.original.no ?? null))}>{n}</button> : 0;
          } },
        ]} />
      {run && <div className="mt-6"><Section title={s.matchesTitle(run.no ?? 0)}><Matches run={run} listName={listName} /></Section></div>}
    </>
  );
}

function Decisions({ x }: { x: ScreeningCase }) {
  const enums = useEnums();
  const rows = [...(x.decisions ?? [])].reverse();
  if (rows.length === 0) return <p>{s.noDecisions}</p>;
  const report = (d: Decision) => (d.report ? zhCN.finance.titled(enums.name('cus.screening.report', d.report), d.report_detail ?? '') : '');
  return (
    <DataTable<Decision> caption={s.tabs.decisions} rows={rows} rowKey={(d) => String(d.no)}
      columns={[
        { id: 'no', header: s.decisionCols.no, accessorFn: (d) => d.no ?? 0, sortFn: 'basic' },
        { id: 'run', header: s.decisionCols.run, accessorFn: (d) => d.run_no ?? 0, sortFn: 'basic' },
        { id: 'kind', header: s.decisionCols.kind, accessorFn: (d) => enums.name('cus.screening.decision', d.kind) },
        { id: 'reason', header: s.decisionCols.reason, accessorFn: (d) => d.reason ?? '' },
        { id: 'basis', header: s.decisionCols.basis, accessorFn: (d) => d.basis ?? '' },
        { id: 'report', header: s.decisionCols.report, accessorFn: report },
        { id: 'by', header: s.decisionCols.by, accessorFn: (d) => who(d.by) },
        { id: 'at', header: s.decisionCols.at, accessorFn: (d) => d.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
      ]} />
  );
}

interface DecisionProps { x: ScreeningCase; revision: string | null; onClose: () => void; onReload: () => Promise<string | null>; onDone: (what: Doing, status?: string) => void }

const statusOf = (data: unknown) => (data as { status?: string } | undefined)?.status;

/** What a decision rests on: the run and the holds it was opened for. Another run meanwhile is another question. */
function useSeen(x: ScreeningCase, status: string) {
  const [no] = useState(() => latestRun(x)?.no);
  return { decided: x.status !== status, moved: latestRun(x)?.no !== no };
}

function ReleaseDialog({ x, revision, onClose, onReload, onDone }: DecisionProps) {
  const [reason, setReason] = useState('');
  const [basis, setBasis] = useState('');
  const seen = useSeen(x, 'HELD');
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={s.release.title} description={s.release.note} path={`/v1/screening-cases/${enc(x.case_id ?? '')}/release`} revision={revision} submitLabel={s.release.button} onReload={onReload}
      body={() => (seen.decided || seen.moved ? s.changed : reasonProblem(reason) ?? missing([[s.release.basis, basis]]) ?? { reason: reason.trim(), basis: basis.trim() })}
      onDone={(a) => onDone('release', statusOf(a.data))}>
      <Already text={seen.decided || seen.moved ? s.changed : undefined} />
      {highest(latestRun(x)) === 'HIGH' && <p role="status" className="text-amber-900">{s.release.high}</p>}
      <ReasonField label={s.release.reason} value={reason} onChange={setReason} maxLength={500} />
      <ReasonField label={s.release.basis} hint={s.release.basisHint} value={basis} onChange={setBasis} maxLength={500} />
    </CommandDialog>
  );
}

function ReviewDialog({ x, revision, onClose, onReload, onDone }: DecisionProps) {
  const [reason, setReason] = useState('');
  const seen = useSeen(x, 'PENDING_REVIEW');
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={s.review.title} description={s.review.note} path={`/v1/screening-cases/${enc(x.case_id ?? '')}/review`} revision={revision} submitLabel={s.review.button} onReload={onReload}
      body={() => (seen.decided || seen.moved ? s.changed : reasonProblem(reason) ?? { reason: reason.trim() })} onDone={() => onDone('review')}>
      <Already text={seen.decided || seen.moved ? s.changed : undefined} />
      <ReasonField label={s.review.reason} value={reason} onChange={setReason} maxLength={500} />
    </CommandDialog>
  );
}

function ConfirmDialog({ x, revision, onClose, onReload, onDone }: DecisionProps) {
  const enums = useEnums();
  const [reason, setReason] = useState('');
  const [report, setReport] = useState('');
  const [detail, setDetail] = useState('');
  const seen = useSeen(x, x.status === 'PENDING_REVIEW' ? 'PENDING_REVIEW' : 'HELD');
  const c = s.confirm;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={c.title} description={c.note} path={`/v1/screening-cases/${enc(x.case_id ?? '')}/confirm`} revision={revision} submitLabel={c.button} onReload={onReload}
      body={() => (seen.decided || seen.moved ? s.changed : reasonProblem(reason) ?? missing([[c.report, report], [c.detail, detail]]) ?? { reason: reason.trim(), report, report_detail: detail.trim() })}
      onDone={() => onDone('confirm')}>
      <Already text={seen.decided || seen.moved ? s.changed : undefined} />
      <ReasonField label={c.reason} value={reason} onChange={setReason} maxLength={500} />
      <SelectField label={c.report} value={report} onChange={setReport} empty="" options={enums.options('cus.screening.report')} />
      <ReasonField label={c.detail} hint={c.detailHint} value={detail} onChange={setDetail} maxLength={500} />
    </CommandDialog>
  );
}
