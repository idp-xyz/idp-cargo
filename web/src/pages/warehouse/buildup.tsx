import { useState } from 'react';
import { Button } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing, reasonProblem } from '../../components/Fields';
import { useEnums } from '../../api/enums';
import { Facts, Section } from '../../components/DetailPage';
import { DateTime, Unset } from '../../components/Values';
import { EvidenceFields, evidenceBody, newEvidence, type EvidenceForm } from './receiving';

// 打板 (验收标准_阶段11_界面.md 十六 7; F8): a build-up's steps on its execution's page: the ULD checked, recorded (its
// number, owner, tare, nets and straps, marked maximum), weighed and a variance accepted with a reason, completed (contour,
// position, seal, tag, cargo aircraft only), handed to the airline once its booking's load plan is confirmed, the airline's
// re-weighing and its variance, taken back, reopened.

const b = zhCN.buildUp;
const enc = encodeURIComponent;
type Execution = components['schemas']['phy.LoadExecution'];

export type BuildUpDialog =
  | { buildUp: 'check' | 'uld' | 'weigh' | 'complete' | 'handOver' | 'reweigh' | 'takeBack' | 'reopen' }
  | { buildUp: 'acceptWeighing' | 'acceptReweighing'; no: number };

/** Where a build-up stands: completed (its latest completion not reopened), handed over (its latest hand-over not taken
 * back). */
export function buildUpStage(x: Execution): { completed: boolean; handedOver: boolean } {
  const bu = x.build_up;
  const completion = bu?.completion ?? null;
  const lastHandOver = (bu?.hand_overs ?? []).at(-1);
  const lastTakeBack = (bu?.take_backs ?? []).at(-1);
  const handedOver = !!lastHandOver && (!lastTakeBack || lastTakeBack.completion_no !== lastHandOver.completion_no || (lastTakeBack.at ?? '') < (lastHandOver.at ?? ''));
  return { completed: !!completion, handedOver };
}

export function BuildUpPanel({ execution, onDialog }: { execution: Execution; onDialog: (d: BuildUpDialog) => void }) {
  const allowed = useCan();
  const bu = execution.build_up;
  const { completed, handedOver } = buildUpStage(execution);
  const live = execution.state === 'LOADING' || execution.state === 'OPEN';
  const big = 'min-h-11 px-4 text-[15px]';
  const act = (label: string, perm: string, d: BuildUpDialog, show: boolean) =>
    show && allowed(perm) ? <Button key={label} variant="outline" className={big} onClick={() => onDialog(d)}>{label}</Button> : null;
  const uld = (bu?.ulds ?? []).at(-1);
  const completion = bu?.completion;
  return (
    <>
      <Section title={b.title}>
        <div className="flex flex-wrap gap-2">
          {act(b.actions.check, 'phy:RecordBuildUp', { buildUp: 'check' }, live && !completed)}
          {act(b.actions.uld, 'phy:RecordBuildUp', { buildUp: 'uld' }, live && !completed)}
          {act(b.actions.weigh, 'phy:RecordBuildUp', { buildUp: 'weigh' }, live && !completed)}
          {act(b.actions.complete, 'phy:CompleteBuildUp', { buildUp: 'complete' }, live && !completed)}
          {act(b.actions.handOver, 'phy:HandOverULD', { buildUp: 'handOver' }, completed && !handedOver)}
          {act(b.actions.reopen, 'phy:ReopenBuildUp', { buildUp: 'reopen' }, completed && !handedOver)}
          {act(b.actions.reweigh, 'phy:RecordBuildUp', { buildUp: 'reweigh' }, handedOver)}
          {act(b.actions.takeBack, 'phy:TakeBackULD', { buildUp: 'takeBack' }, handedOver)}
        </div>
        <Facts rows={[
          [b.facts.uld, uld ? `${uld.uld_number} · ${uld.owner} · ${b.kg(uld.tare_kg ?? 0)}${uld.marked_max_gross_kg ? ` · ${b.max(uld.marked_max_gross_kg)}` : ''}` : <Unset />],
          [b.facts.completion, completion ? `${completion.contour} · ${b.kg(completion.gross_kg ?? 0)}${completion.security_seal ? ` · ${completion.security_seal}` : ''}${completion.cargo_aircraft_only ? ` · ${zhCN.receiving.dg.cao}` : ''}` : <Unset />],
          [b.facts.effective, bu?.effective ? b.kg(bu.effective.gross_kg ?? 0) : <Unset />],
          [b.facts.handedOver, handedOver ? <DateTime key="h" at={(bu?.hand_overs ?? []).at(-1)?.at} /> : <Unset />],
        ]} />
      </Section>
      <Section title={b.checks}>
        <DataTable caption={b.checks} rows={bu?.checks ?? []} rowKey={(c) => String(c.no)}
          columns={[
            { id: 'passed', header: b.cols.passed, accessorFn: (c) => (c.passed ? b.passed : b.failed) },
            { id: 'note', header: zhCN.receiving.fields.note, accessorFn: (c) => c.note ?? '' },
            { id: 'at', header: b.cols.at, accessorFn: (c) => c.at ?? '', cell: (r) => <DateTime at={r.row.original.at} /> },
          ]} />
      </Section>
      <Section title={b.weighings}>
        <DataTable caption={b.weighings} rows={bu?.weighings ?? []} rowKey={(w) => String(w.no)}
          columns={[
            { id: 'gross', header: b.cols.gross, accessorFn: (w) => w.gross_kg ?? 0, cell: (r) => b.kg(r.row.original.gross_kg ?? 0) },
            { id: 'expected', header: b.cols.expected, accessorFn: (w) => w.expected_kg ?? 0, cell: (r) => b.kg(r.row.original.expected_kg ?? 0) },
            { id: 'scale', header: b.cols.scale, accessorFn: (w) => w.scale ?? '' },
            { id: 'accepted', header: b.cols.accepted, accessorFn: (w) => w.accept_reason ?? '', cell: (r) => r.row.original.accept_reason || <Unset /> },
            {
              id: 'actions', header: b.cols.actions, enableSorting: false, accessorFn: () => '',
              // only the latest weighing's variance is accepted (V2.185's review, L1)
              cell: (r) => (r.row.original.variance && !r.row.original.accept_reason && r.row.original.no === (bu?.weighings ?? []).at(-1)?.no && !completed && allowed('phy:AcceptBuildUpWeighing')
                ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => onDialog({ buildUp: 'acceptWeighing', no: r.row.original.no ?? 0 })}>{b.actions.accept}</Button> : null),
            },
          ]} />
      </Section>
      {(bu?.reweighings ?? []).length > 0 && (
        <Section title={b.reweighings}>
          <DataTable caption={b.reweighings} rows={bu?.reweighings ?? []} rowKey={(w) => String(w.no)}
            columns={[
              { id: 'gross', header: b.cols.gross, accessorFn: (w) => w.gross_kg ?? 0, cell: (r) => b.kg(r.row.original.gross_kg ?? 0) },
              { id: 'by', header: b.cols.weighedBy, accessorFn: (w) => w.weighed_by ?? '' },
              { id: 'variance', header: b.cols.variance, accessorFn: (w) => (w.variance ? b.variance : '') },
              {
                id: 'actions', header: b.cols.actions, enableSorting: false, accessorFn: () => '',
                cell: (r) => (r.row.original.variance && !r.row.original.accept_reason && allowed('phy:AcceptBuildUpWeighing')
                  ? <Button variant="outline" className="min-h-11 text-[14px]" onClick={() => onDialog({ buildUp: 'acceptReweighing', no: r.row.original.no ?? 0 })}>{b.actions.accept}</Button> : null),
              },
            ]} />
        </Section>
      )}
    </>
  );
}

/** The ULD recorded: its number and owner, whole kilograms of tare, nets and straps, the marked maximum when known. */
export function uldBody(f: { number: string; owner: string; tare: string; nets: string; straps: string; max: string; tareIncludesNets: boolean }): Record<string, unknown> | string {
  const m = missing([[b.fields.number, f.number], [b.fields.owner, f.owner], [b.fields.tare, f.tare]]);
  if (m) return m;
  const kg = (v: string) => (v.trim() === '' ? 0 : /^\d{1,6}$/.test(v.trim()) ? Number(v) : NaN);
  const [tare, nets, straps, max] = [kg(f.tare), kg(f.nets), kg(f.straps), kg(f.max)];
  if ([tare, nets, straps, max].some((n) => Number.isNaN(n)) || tare < 1) return b.fields.kgWrong;
  return {
    uld_number: f.number.trim().toUpperCase(), owner: f.owner, tare_kg: tare, nets_kg: nets, straps_kg: straps, tare_includes_nets: f.tareIncludesNets,
    ...(max ? { marked_max_gross_kg: max } : {}),
  };
}

/** The completion: the contour reached and whether it passed, the position pending or not, the seal, the tag (its
 * evidence and destination), cargo aircraft only. */
export function completeBody(f: { contour: string; contourPassed: boolean; positionPending: boolean; seal: string; destination: string; cao: boolean }, tag: EvidenceForm): Record<string, unknown> | string {
  const m = missing([[b.fields.contour, f.contour], [b.fields.destination, f.destination]]);
  if (m) return m;
  if (!/^[A-Z]{3}$/.test(f.destination.trim().toUpperCase())) return b.fields.destinationWrong;
  const e = evidenceBody(tag);
  if (typeof e === 'string') return e;
  return { contour: f.contour.trim().toUpperCase(), contour_passed: f.contourPassed, position_pending: f.positionPending, security_seal: f.seal.trim(),
    tag: e, tag_destination: f.destination.trim().toUpperCase(), cargo_aircraft_only: f.cao };
}

function Check({ label, value, onChange }: { label: string; value: boolean; onChange: (v: boolean) => void }) {
  return <label className="inline-flex items-center gap-2 min-h-11 text-[15px]"><input type="checkbox" className="h-5 w-5" checked={value} onChange={(e) => onChange(e.target.checked)} />{label}</label>;
}

export function BuildUpCommands({ execution, revision, dialog, close, done }: { execution: Execution; revision: string | null; dialog: BuildUpDialog; close: () => void; done: () => void }) {
  const base = `/v1/load-executions/${enc(execution.execution_id ?? '')}/build-up`;
  const [ev, setEv] = useState(newEvidence());
  const [passed, setPassed] = useState(true);
  const [note, setNote] = useState('');
  const enums = useEnums();
  const [u, setU] = useState({ number: '', owner: 'AIRLINE', tare: '', nets: '', straps: '', max: '', tareIncludesNets: false });
  const [w, setW] = useState({ gross: '', scale: '', by: 'AIRLINE' });
  const [c, setC] = useState({ contour: '', contourPassed: true, positionPending: false, seal: '', destination: '', cao: false });
  const [reason, setReason] = useState('');
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, revision, onDone: done, onReload: done };
  const gross = () => (/^\d{1,6}$/.test(w.gross.trim()) && Number(w.gross) > 0 ? Number(w.gross) : null);
  const withEvidence = (body: Record<string, unknown>, key = 'evidence') => { const e = evidenceBody(ev); return typeof e === 'string' ? e : { ...body, [key]: e }; };
  switch (dialog.buildUp) {
    case 'check':
      return (
        <CommandDialog {...common} title={b.actions.check} description={b.notes.check} path={`${base}/checks`} body={() => withEvidence({ passed, note: note.trim() })}>
          <Check label={b.fields.passed} value={passed} onChange={setPassed} />
          <TextField label={zhCN.receiving.fields.note} value={note} onChange={setNote} maxLength={500} />
          <EvidenceFields value={ev} onChange={setEv} />
        </CommandDialog>
      );
    case 'uld':
      return (
        <CommandDialog {...common} title={b.actions.uld} description={b.notes.uld} path={`${base}/uld`} body={() => uldBody(u)}>
          <TextField label={b.fields.number} hint={b.fields.numberHint} value={u.number} onChange={(v) => setU({ ...u, number: v })} required maxLength={11} />
          <SelectField label={b.fields.owner} value={u.owner} onChange={(v) => setU({ ...u, owner: v })} options={enums.options('phy.uld.owner')} />
          <TextField label={b.fields.tare} value={u.tare} onChange={(v) => setU({ ...u, tare: v })} required maxLength={6} />
          <TextField label={b.fields.nets} value={u.nets} onChange={(v) => setU({ ...u, nets: v })} maxLength={6} />
          <TextField label={b.fields.straps} value={u.straps} onChange={(v) => setU({ ...u, straps: v })} maxLength={6} />
          <Check label={b.fields.tareIncludesNets} value={u.tareIncludesNets} onChange={(v) => setU({ ...u, tareIncludesNets: v })} />
          <TextField label={b.fields.max} value={u.max} onChange={(v) => setU({ ...u, max: v })} maxLength={6} />
        </CommandDialog>
      );
    case 'weigh':
      return (
        <CommandDialog {...common} title={b.actions.weigh} description={b.notes.weigh} path={`${base}/weighings`}
          body={() => (gross() === null ? b.fields.kgWrong : missing([[b.cols.scale, w.scale]]) ?? withEvidence({ gross_kg: gross(), scale: w.scale.trim() }, 'ticket'))}>
          <TextField label={b.cols.gross} value={w.gross} onChange={(v) => setW({ ...w, gross: v })} required maxLength={6} />
          <TextField label={b.cols.scale} hint={b.fields.scaleHint} value={w.scale} onChange={(v) => setW({ ...w, scale: v })} required maxLength={64} />
          <EvidenceFields value={ev} onChange={setEv} />
        </CommandDialog>
      );
    case 'complete':
      return (
        <CommandDialog {...common} title={b.actions.complete} description={b.notes.complete} path={`${base}/complete`} body={() => completeBody(c, ev)}>
          <TextField label={b.fields.contour} hint={b.fields.contourHint} value={c.contour} onChange={(v) => setC({ ...c, contour: v })} required maxLength={8} />
          <Check label={b.fields.contourPassed} value={c.contourPassed} onChange={(v) => setC({ ...c, contourPassed: v })} />
          <Check label={b.fields.positionPending} value={c.positionPending} onChange={(v) => setC({ ...c, positionPending: v })} />
          <TextField label={b.fields.seal} value={c.seal} onChange={(v) => setC({ ...c, seal: v })} maxLength={64} />
          <TextField label={b.fields.destination} hint={b.fields.destinationHint} value={c.destination} onChange={(v) => setC({ ...c, destination: v })} required maxLength={3} />
          <Check label={zhCN.receiving.dg.cao} value={c.cao} onChange={(v) => setC({ ...c, cao: v })} />
          <EvidenceFields value={ev} onChange={setEv} />
        </CommandDialog>
      );
    case 'handOver':
      return (
        <CommandDialog {...common} title={b.actions.handOver} description={b.notes.handOver} path={`${base}/hand-over`} body={() => withEvidence({})}>
          <EvidenceFields value={ev} onChange={setEv} />
        </CommandDialog>
      );
    case 'reweigh':
      return (
        <CommandDialog {...common} title={b.actions.reweigh} description={b.notes.reweigh} path={`${base}/reweighings`}
          body={() => (gross() === null ? b.fields.kgWrong : missing([[b.cols.weighedBy, w.by]]) ?? withEvidence({ gross_kg: gross(), weighed_by: w.by.trim() }))}>
          <TextField label={b.cols.gross} value={w.gross} onChange={(v) => setW({ ...w, gross: v })} required maxLength={6} />
          <SelectField label={b.cols.weighedBy} value={w.by} onChange={(v) => setW({ ...w, by: v })} options={enums.options('phy.reweighed_by')} />
          <EvidenceFields value={ev} onChange={setEv} />
        </CommandDialog>
      );
    case 'takeBack':
      return (
        <CommandDialog {...common} title={b.actions.takeBack} description={b.notes.takeBack} path={`${base}/take-back`} body={() => reasonProblem(reason) ?? withEvidence({ reason: reason.trim() })}>
          <TextField label={zhCN.receiving.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
          <EvidenceFields value={ev} onChange={setEv} />
        </CommandDialog>
      );
    case 'reopen':
      return (
        <CommandDialog {...common} title={b.actions.reopen} description={b.notes.reopen} path={`${base}/reopen`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
          <TextField label={zhCN.receiving.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
        </CommandDialog>
      );
    case 'acceptWeighing':
    case 'acceptReweighing':
      return (
        <CommandDialog {...common} title={b.actions.accept} description={b.notes.accept}
          path={`${base}/${dialog.buildUp === 'acceptWeighing' ? 'weighings' : 'reweighings'}/${dialog.no}/accept`} body={() => reasonProblem(reason) ?? { reason: reason.trim() }}>
          <TextField label={zhCN.receiving.fields.reason} value={reason} onChange={setReason} required maxLength={500} />
        </CommandDialog>
      );
  }
}
