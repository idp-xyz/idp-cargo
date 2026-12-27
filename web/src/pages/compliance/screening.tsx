import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useSearch } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, reasonProblem } from '../../components/Fields';
import { DetailPage, Notice, Section } from '../../components/DetailPage';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { ImportDialog } from './import';
import { CaseStatus, HELD_LIMIT, Level, Subject, gateQuery, heldQuery, highest, latestRun, link, listsQuery, refreshScreening, subjectText, type ScreeningCase, type ScreeningGate, type ScreeningList } from './shared';

// 合规筛查 (验收标准_阶段11_界面.md 二十七 1, 3, 5, 6): whom a list holds, the lists with their versions, and the gate that
// blocks the papers of whoever is held. The compliance staff's alone, each action granted by name.

const s = zhCN.screening;

export function ScreeningPage() {
  const allowed = useCan();
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  // whether the gate is on is everybody's of CUS (an operator's to-do of a held party points there); the rest by name
  const tabs = [
    ...(allowed('cus:ReadScreening') ? [{ id: 'held', label: s.tabs.held, content: () => <Held /> }, { id: 'lists', label: s.tabs.lists, content: () => <Lists /> }] : []),
    ...(allowed('cus:Read') ? [{ id: 'gate', label: s.tabs.gate, content: () => <Gate /> }] : []),
  ];
  if (tabs.length === 0) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <DetailPage title={s.title} tab={search.tab ?? tabs[0]!.id} onTab={(tab) => void navigate({ to: '/screening', search: (tab === tabs[0]!.id ? {} : { tab }) as Record<string, unknown> })} tabs={tabs} />;
}

/** The longest without a new run first: what waited longest. */
export const byWaiting = (rows: readonly ScreeningCase[]): ScreeningCase[] => [...rows].sort((a, b) => (latestRun(a)?.at ?? '').localeCompare(latestRun(b)?.at ?? ''));

function Held() {
  const enums = useEnums();
  const q = useQuery(heldQuery);
  const lists = useQuery(listsQuery);
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.data === undefined) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const title = (id?: string) => lists.data?.find((l) => l.list_id === id)?.title ?? id ?? '';
  const listsOf = (c: ScreeningCase) => [...new Set((latestRun(c)?.matches ?? []).filter((m) => m.holds).map((m) => title(m.list_id)))].join(zhCN.sep);
  const text = (c: ScreeningCase) => subjectText(c, (r) => enums.name('com.party.role', r));
  const columns: Column<ScreeningCase>[] = [
    { id: 'subject', header: s.held.cols.subject, accessorFn: text, cell: (c) => <span className="flex flex-col"><Subject c={c.row.original} /><span className="text-[13px] text-idpxyz-textMuted">{latestRun(c.row.original)?.name}</span></span> },
    { id: 'kind', header: s.held.cols.kind, accessorFn: (c) => enums.name('cus.screening.subject', c.subject_kind) },
    { id: 'status', header: s.held.cols.status, accessorFn: (c) => enums.name('cus.screening.status', c.status), cell: (c) => <CaseStatus status={c.row.original.status} /> },
    { id: 'level', header: s.held.cols.level, accessorFn: (c) => highest(latestRun(c)), cell: (c) => <Level level={highest(latestRun(c.row.original))} /> },
    { id: 'list', header: s.held.cols.list, accessorFn: listsOf },
    { id: 'since', header: s.held.cols.since, accessorFn: (c) => latestRun(c)?.at ?? '', cell: (c) => <DateTime at={latestRun(c.row.original)?.at} /> },
    { id: 'ops', header: s.held.cols.ops, enableSorting: false, accessorFn: () => '', cell: (c) => <Link to="/screening-cases/$id" params={{ id: c.row.original.case_id ?? '' }} aria-label={s.held.open(text(c.row.original))} className={link}>{s.held.openIt}</Link> },
  ];
  return (
    <>
      <p className="mb-3 text-[13px] text-idpxyz-textMuted">{s.held.note}</p>
      {q.data.length >= HELD_LIMIT && <p role="status" className="mb-2">{s.held.cut(HELD_LIMIT)}</p>}
      {q.data.length === 0 ? <p>{s.held.none}</p> : <DataTable caption={s.tabs.held} columns={columns} rows={byWaiting(q.data)} rowKey={(c) => c.case_id ?? ''} widthsKey="screening-held" />}
    </>
  );
}

export const versionIn = (l: ScreeningList, status: string) => (l.versions ?? []).find((v) => v.status === status);

function Lists() {
  const allowed = useCan();
  const enums = useEnums();
  const qc = useQueryClient();
  const q = useQuery(listsQuery);
  const [dialog, setDialog] = useState<null | 'import' | 'rescreen'>(null);
  const [notice, setNotice] = useState('');
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.data === undefined) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const say = (l: ScreeningList, status: string, none: string) => {
    const v = versionIn(l, status);
    return v ? s.lists.version(v.version ?? 0, v.entries ?? 0) : none;
  };
  const columns: Column<ScreeningList>[] = [
    { id: 'title', header: s.lists.cols.title, accessorFn: (l) => l.title ?? '', cell: (c) => <Link to="/screening-lists/$id" params={{ id: c.row.original.list_id ?? '' }} className={link}>{c.row.original.title}</Link> },
    { id: 'kind', header: s.lists.cols.kind, accessorFn: (l) => enums.name('cus.screening.list_kind', l.kind) },
    { id: 'holds', header: s.lists.cols.holds, accessorFn: (l) => (l.holds ? s.lists.holds : s.lists.hints) },
    { id: 'active', header: s.lists.cols.active, accessorFn: (l) => say(l, 'ACTIVE', s.lists.noActive) },
    { id: 'waiting', header: s.lists.cols.waiting, accessorFn: (l) => say(l, 'IMPORTED', s.lists.noWaiting), cell: (c) => (versionIn(c.row.original, 'IMPORTED') ? <Tag tone="warning">{say(c.row.original, 'IMPORTED', '')}</Tag> : s.lists.noWaiting) },
  ];
  const show = (d: 'import' | 'rescreen') => { setNotice(''); setDialog(d); };
  return (
    <Section title={s.tabs.lists} actions={(
      <>
        {allowed('cus:ImportScreeningList') && <Button variant="outline" className="text-[14px]" onClick={() => show('import')}>{s.lists.import}</Button>}
        {allowed('cus:ScreenSubjects') && q.data.some((l) => versionIn(l, 'ACTIVE')) && <Button variant="outline" className="text-[14px]" onClick={() => show('rescreen')}>{s.lists.rescreen}</Button>}
      </>
    )}>
      <Notice>{notice}</Notice>
      <p className="text-[13px] text-idpxyz-textMuted">{s.lists.note}</p>
      {q.data.length === 0 ? <p>{s.lists.none}</p> : <DataTable caption={s.tabs.lists} columns={columns} rows={q.data} rowKey={(l) => l.list_id ?? ''} />}
      {dialog === 'import' && <ImportDialog taken={q.data.map((l) => l.list_id ?? '')} onClose={() => setDialog(null)} onDone={(version) => { setNotice(s.import.done(version)); setDialog(null); refreshScreening(qc); }} />}
      {dialog === 'rescreen' && <RescreenDialog onClose={() => setDialog(null)} />}
    </Section>
  );
}

/** A batch screened against the lists in force, again from where the last stopped while there is more. */
function RescreenDialog({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const [reason, setReason] = useState('');
  const [batch, setBatch] = useState({ n: 0, after: '', more: true });
  return (
    <CommandDialog key={batch.n} open onOpenChange={(v) => { if (!v) onClose(); }} title={s.lists.rescreenTitle} description={s.lists.rescreenNote} path="/v1/screening/rescreen"
      submitLabel={batch.n > 0 ? s.lists.rescreenNext : s.lists.rescreen}
      body={() => (batch.more ? reasonProblem(reason) ?? { reason: reason.trim(), limit: 100, ...(batch.after ? { after: batch.after } : {}) } : s.lists.rescreenDone)}
      onDone={(a) => {
        const { next = '', more = false } = (a.data ?? {}) as { next?: string; more?: boolean };
        refreshScreening(qc);
        setBatch((b) => ({ n: b.n + 1, after: next, more }));
      }}>
      <ReasonField value={reason} onChange={setReason} label={s.now.reason} maxLength={500} />
      {batch.n > 0 && <p role="status">{batch.more ? s.lists.rescreenMore : s.lists.rescreenDone}</p>}
    </CommandDialog>
  );
}

function Gate() {
  const allowed = useCan();
  const qc = useQueryClient();
  const q = useQuery(gateQuery);
  const lists = useQuery({ ...listsQuery, enabled: allowed('cus:ReadScreening') });
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState('');
  const [notice, setNotice] = useState('');
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.data === undefined) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const on = !!q.data.enabled;
  const versions = [...(q.data.versions ?? [])].reverse();
  type Version = NonNullable<ScreeningGate['versions']>[number];
  const noList = lists.data !== undefined && !lists.data.some((l) => versionIn(l, 'ACTIVE'));
  return (
    <Section title={on ? s.gate.on : s.gate.off} actions={allowed('cus:ManageScreeningGate') && <Button variant="outline" className="text-[14px]" onClick={() => { setNotice(''); setReason(''); setOpen(true); }}>{on ? s.gate.disable : s.gate.enable}</Button>}>
      <Notice>{notice}</Notice>
      <p className="text-[13px] text-idpxyz-textMuted">{s.gate.note}</p>
      {versions.length === 0 ? <p>{s.gate.never}</p> : (
        <DataTable<Version> caption={s.gate.versions} rows={versions} rowKey={(v) => String(v.version)}
          columns={[
            { id: 'version', header: s.gate.cols.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
            { id: 'enabled', header: s.gate.cols.enabled, accessorFn: (v) => (v.enabled ? s.gate.onText : s.gate.offText) },
            { id: 'reason', header: s.gate.cols.reason, accessorFn: (v) => v.reason ?? '' },
            { id: 'by', header: s.gate.cols.by, accessorFn: (v) => v.by ?? '' },
            { id: 'at', header: s.gate.cols.at, accessorFn: (v) => v.at ?? '', cell: (c) => <DateTime at={c.row.original.at} /> },
          ]} />
      )}
      {open && (
        <GateDialog on={on} warn={!on && noList ? s.gate.noList : ''} reason={reason} setReason={setReason} onClose={() => { setOpen(false); refreshScreening(qc); }}
          onDone={(enabled) => { setOpen(false); setNotice(enabled ? s.gate.done.on : s.gate.done.off); refreshScreening(qc); }} />
      )}
    </Section>
  );
}

/** The gate turned the other way than it stood when the dialog opened. */
function GateDialog({ on, warn, reason, setReason, onClose, onDone }: { on: boolean; warn: string; reason: string; setReason: (v: string) => void; onClose: () => void; onDone: (enabled: boolean) => void }) {
  const [was] = useState(on);
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={was ? s.gate.disable : s.gate.enable} description={was ? s.gate.disableNote : s.gate.enableNote} path="/v1/screening-gate" submitLabel={was ? s.gate.disable : s.gate.enable}
      body={() => (was ? reasonProblem(reason) : null) ?? { enabled: !was, ...(reason.trim() ? { reason: reason.trim() } : {}) }}
      onDone={(_, sent) => onDone(sent.enabled === true)}>
      {warn && <p role="alert" className="rounded border border-amber-300 bg-amber-50 px-3 py-2 text-amber-900">{warn}</p>}
      <ReasonField value={reason} onChange={setReason} optional={!was} maxLength={500} />
    </CommandDialog>
  );
}
