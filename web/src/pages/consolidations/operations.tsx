import { Link } from '@tanstack/react-router';
import { Button } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { useEnums } from '../../api/enums';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { DateTime } from '../../components/Values';
import { Section } from '../../components/DetailPage';

// A one-step operation's record (验收标准_阶段11_界面.md 十三 9): what the platform did, step by step, and where it stopped
// and why; its own page (V2.189) goes on with a stopped one or gives it up.

const o = zhCN.operations;
export type ExecutionOperation = components['schemas']['ful.ExecutionOperation'];

/** A refused step's reason in Chinese by the code its module named, the module's text after it; the text alone when
 * it names no code the dictionary knows. */
export function refusalText(refusal: string): string {
  const code = /\b([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)\b/.exec(refusal)?.[1];
  const zh = code ? (zhCN.errors as Record<string, string>)[code] : undefined;
  return zh ? zhCN.withNote(zh, refusal) : refusal;
}

/** A step's command in Chinese, its own name when the dictionary has none. */
export function commandName(command?: string): string {
  return o.commands[command ?? ''] ?? command ?? '';
}

type Step = components['schemas']['ful.ExecutionOperationStep'];

export function StepsTable({ steps }: { steps: Step[] }) {
  const enums = useEnums();
  return (
    <DataTable caption={o.steps} rows={steps} rowKey={(s) => String(s.no)}
      columns={[
        { id: 'no', header: o.cols.no, accessorFn: (s) => s.no ?? 0, sortFn: 'basic' },
        { id: 'module', header: o.cols.module, accessorFn: (s) => s.module ?? '' },
        { id: 'command', header: o.cols.command, accessorFn: (s) => commandName(s.command), cell: (c) => <span title={c.row.original.command}>{commandName(c.row.original.command)}</span> },
        { id: 'subject', header: o.cols.subject, accessorFn: (s) => s.subject ?? '' },
        { id: 'state', header: o.cols.state, accessorFn: (s) => enums.name('ful.operation.step_state', s.state) },
        { id: 'changed', header: o.cols.changed, accessorFn: (s) => s.changed_at ?? '', cell: (c) => <DateTime at={c.row.original.changed_at} /> },
        { id: 'refusal', header: o.cols.refusal, accessorFn: (s) => refusalText(s.refusal ?? '') },
      ]} />
  );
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
      <StepsTable steps={steps} />
      <Link to="/operations/$id" params={{ id: operation.operation_id ?? '' }} className="self-start text-idpxyz-accent underline">{operation.state === 'DONE' ? o.openPage : o.toResume}</Link>
    </Section>
  );
}
