import { Button } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { useEnums } from '../../api/enums';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { DateTime } from '../../components/Values';
import { Section } from '../../components/DetailPage';

// A one-step operation's record (验收标准_阶段11_界面.md 十三 9): what the platform did, step by step, and where it stopped
// and why. Going on with a stopped one, or giving it up, comes with the one-step operations' version (V2.189).

const o = zhCN.operations;
export type ExecutionOperation = components['schemas']['ful.ExecutionOperation'];

/** A refused step's reason in Chinese by the code its module named, the module's text after it; the text alone when
 * it names no code the dictionary knows. */
export function refusalText(refusal: string): string {
  const code = /\b([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)\b/.exec(refusal)?.[1];
  const zh = code ? (zhCN.errors as Record<string, string>)[code] : undefined;
  return zh ? zhCN.withNote(zh, refusal) : refusal;
}

export function OperationResult({ operation, onClose }: { operation: ExecutionOperation; onClose: () => void }) {
  const enums = useEnums();
  const steps = operation.steps ?? [];
  const stopped = steps.find((s) => s.state === 'REFUSED');
  return (
    <Section title={o.title(enums.name('ful.operation.kind', operation.kind), operation.operation_id ?? '')}
      actions={<Button variant="outline" className="text-[13px]" onClick={onClose}>{o.close}</Button>}>
      <p role="status" className={operation.state === 'DONE' ? '' : 'font-medium'}>
        {operation.state === 'DONE' ? o.done : operation.state === 'STOPPED' ? o.stopped(stopped?.no ?? operation.next_step ?? 0, refusalText(stopped?.refusal ?? '')) : enums.name('ful.operation.state', operation.state)}
      </p>
      <DataTable caption={o.steps} rows={steps} rowKey={(s) => String(s.no)}
        columns={[
          { id: 'no', header: o.cols.no, accessorFn: (s) => s.no ?? 0, sortFn: 'basic' },
          { id: 'module', header: o.cols.module, accessorFn: (s) => s.module ?? '' },
          { id: 'command', header: o.cols.command, accessorFn: (s) => s.command ?? '' },
          { id: 'subject', header: o.cols.subject, accessorFn: (s) => s.subject ?? '' },
          { id: 'state', header: o.cols.state, accessorFn: (s) => enums.name('ful.operation.step_state', s.state) },
          { id: 'changed', header: o.cols.changed, accessorFn: (s) => s.changed_at ?? '', cell: (c) => <DateTime at={c.row.original.changed_at} /> },
          { id: 'refusal', header: o.cols.refusal, accessorFn: (s) => s.refusal ?? '' },
        ]} />
      {operation.state === 'STOPPED' && <p className="text-[13px] text-idpxyz-textMuted">{o.later}</p>}
    </Section>
  );
}
