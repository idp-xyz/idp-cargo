import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@idpxyz/ui-primitives';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { CommandDialog } from '../../components/CommandDialog';
import { ReasonField, reasonProblem } from '../../components/Fields';
import { enc, link, refreshScreening } from './shared';

// A party, or an order's parties and own addresses, screened now (验收标准_阶段11_界面.md 二十七 6): the worker does it on every change of
// ORG and COM; this is for whom it did not reach yet. Whoever is unchanged since the last run, against the same lists, gets no new
// run and is not among the cases answered. What it found is the compliance staff's alone.

const s = zhCN.screening.now;

export function ScreenNow({ kind, id, label = s.button }: { kind: 'party' | 'order'; id: string; label?: string }) {
  const allowed = useCan();
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState('');
  const [cases, setCases] = useState<string[] | null>(null);
  if (!allowed('cus:ScreenSubjects') || !id) return null;
  return (
    <>
      <Button variant="outline" className="text-[14px]" onClick={() => { setReason(''); setOpen(true); }}>{label}</Button>
      {open && (
        <CommandDialog open onOpenChange={setOpen} title={s.title(id)} description={kind === 'party' ? s.party : s.order} path={`/v1/${kind === 'party' ? 'parties' : 'orders'}/${enc(id)}/screening`} submitLabel={s.submit}
          body={() => reasonProblem(reason) ?? { reason: reason.trim() }}
          onDone={(a) => {
            const r = (a.data ?? {}) as { case_id?: string; cases?: string[] };
            setOpen(false);
            setCases(r.cases ?? (r.case_id ? [r.case_id] : []));
            refreshScreening(qc);
          }}>
          <ReasonField label={s.reason} value={reason} onChange={setReason} maxLength={500} />
        </CommandDialog>
      )}
      {cases && (
        <Dialog open onOpenChange={() => setCases(null)}>
          <DialogContent>
            <DialogHeader><DialogTitle>{s.title(id)}</DialogTitle><DialogDescription>{cases.length ? s.done : s.nothingNew}</DialogDescription></DialogHeader>
            <DialogBody>
              {cases.length > 0 && allowed('cus:ReadScreening') && (
                <p role="status">{s.cases}{cases.map((c, i) => <span key={c}>{i > 0 && zhCN.sep}<Link to="/screening-cases/$id" params={{ id: c }} className={link} onClick={() => setCases(null)}>{c}</Link></span>)}</p>
              )}
              {cases.length === 0 && allowed('cus:ReadScreening') && <Link to="/screening" className={link} onClick={() => setCases(null)}>{s.heldOnes}</Link>}
            </DialogBody>
            <DialogFooter><Button variant="outline" onClick={() => setCases(null)}>{zhCN.command.close}</Button></DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}
