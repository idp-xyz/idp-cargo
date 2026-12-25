import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import type { Answer } from '../../api/http';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { CommandDialog } from '../../components/CommandDialog';
import { TextField, missing } from '../../components/Fields';
import { Section } from '../../components/DetailPage';
import { ProblemView } from '../../components/ProblemView';
import { newId, usePaged } from '../../components/Lists';
import { JobsTable, refreshFinance } from './jobs';
import { NotesTable } from './receivables';
import type { FinReceipt } from './shared';

// A shipment's jobs and notes on its page (验收标准_阶段11_界面.md 二十一 5): its job is opened here when it has none that is
// not cancelled.

const j = zhCN.finance.jobs;
type Job = components['schemas']['fin.FreightJobSummary'];
type Note = components['schemas']['fin.DebtorInvoiceSummary'];

export function ShipmentJobs({ id, entity, live }: { id: string; entity: string; live: boolean }) {
  const allowed = useCan();
  const jobs = usePaged<Job>('fin-jobs', '/v1/fin/job-summaries', { shipment_id: id });
  const notes = usePaged<Note>('fin-notes', '/v1/fin/debtor-invoice-summaries', { shipment_id: id });
  const [opening, setOpening] = useState(false);
  if (jobs.q.isPending || notes.q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (jobs.q.isError) return <ProblemView error={jobs.q.error} onRetry={() => void jobs.q.refetch()} />;
  const none = !jobs.rows.some((r) => r.legal_entity_id === entity && r.state !== 'CANCELLED');
  return (
    <>
      <Section title={j.title} actions={live && none && allowed('fin:OpenFreightJob') && <Button variant="outline" className="text-[14px]" onClick={() => setOpening(true)}>{j.actions.open}</Button>}>
        {none && <p role="status" className="text-idpxyz-textMuted">{j.noneYet}</p>}
        <JobsTable caption={j.title} rows={jobs.rows} more={jobs.more} />
      </Section>
      <Section title={j.tabs.notes}>
        {notes.q.isError ? <ProblemView error={notes.q.error} onRetry={() => void notes.q.refetch()} /> : <NotesTable caption={j.tabs.notes} rows={notes.rows} more={notes.more} entity={entity} />}
      </Section>
      {opening && <OpenJobDialog shipment={id} onClose={() => setOpening(false)} />}
    </>
  );
}

function OpenJobDialog({ shipment, onClose }: { shipment: string; onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const allowed = useCan();
  const [job, setJob] = useState(() => newId('JOB'));
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={j.actions.open} description={j.openNote} path="/v1/fin/jobs" subject={shipment}
      body={() => missing([[j.cols.id, job]]) ?? { job_id: job.trim(), shipment_id: shipment }}
      onDone={(a: Answer<unknown>) => { refreshFinance(qc); onClose(); if (allowed('fin:ReadProfit')) void navigate({ to: '/jobs/$id', params: { id: (a.data as FinReceipt).subject_id || job.trim() } }); }}>
      <TextField label={j.cols.id} hint={j.idHint} value={job} onChange={setJob} required maxLength={64} />
    </CommandDialog>
  );
}
