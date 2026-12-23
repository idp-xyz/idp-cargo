import { useState, type ReactNode } from 'react';
import { Button, Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle, DialogDescription } from '@idpxyz/ui-primitives';
import { prepareCommand, sendCommand, type Answer, type PreparedCommand } from '../api/http';
import type { CommandSpec } from '../api/commands';
import { ApiError, messageOf, type Problem } from '../api/problem';
import { zhCN } from '../i18n/zh-CN';
import { ProblemDetails } from './ProblemView';

// Every command of the UI goes through this dialog (验收标准_阶段11_界面.md 十一 7, 四 3, 15, 18):
// - the form is turned into a command as the contract describes it, with a new Idempotency-Key per submission;
// - success: the receipt; the dialog says 已提交 and cannot send the same form again;
// - refused: the reason in Chinese by its code, the form as the person filled it;
// - 409: the record changed meanwhile, re-read it (the form stays);
// - result unknown: the very same command is kept, to resend after looking (same key: never done twice).

const c = zhCN.command;

type State =
  | { kind: 'editing' }
  | { kind: 'sending' }
  | { kind: 'done'; answer: Answer<unknown>; resent: boolean }
  | { kind: 'refused'; problem: Problem }
  | { kind: 'conflict'; problem: Problem }
  | { kind: 'unknown'; prepared: PreparedCommand; problem: Problem };

export interface CommandDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  method?: CommandSpec['method'];
  path: string;
  /** the revision the command expects (from the GET the contract names), when it takes If-Match */
  revision?: string | number | null;
  /** the body from the form, or a message saying what is missing */
  body: () => Record<string, unknown> | string;
  children: ReactNode;
  submitLabel?: string;
  /** after success: refresh what shows the result */
  onDone?: (answer: Answer<unknown>) => void;
  /** after a 409: read the record again */
  onReload?: () => void;
}

export function CommandDialog(props: CommandDialogProps) {
  const [state, setState] = useState<State>({ kind: 'editing' });
  const [invalid, setInvalid] = useState<string | null>(null);

  const send = async (prepared: PreparedCommand, resent: boolean) => {
    setState({ kind: 'sending' });
    try {
      const answer = await sendCommand<unknown>(prepared);
      setState({ kind: 'done', answer, resent });
      props.onDone?.(answer);
    } catch (err) {
      const problem: Problem = err instanceof ApiError ? err.problem : { status: 0, code: 'RESULT_UNKNOWN' };
      if (problem.code === 'RESULT_UNKNOWN' || problem.code === 'COMMIT_UNCERTAIN') setState({ kind: 'unknown', prepared, problem });
      else if (problem.status === 409 && problem.code !== 'IDEMPOTENCY_MISMATCH') setState({ kind: 'conflict', problem });
      else setState({ kind: 'refused', problem });
    }
  };

  const submit = () => {
    if (state.kind === 'unknown') return void send(state.prepared, true);
    const body = props.body();
    if (typeof body === 'string') return setInvalid(body);
    setInvalid(null);
    let prepared: PreparedCommand;
    try {
      prepared = prepareCommand(props.method ?? 'POST', props.path, body, props.revision);
    } catch (err) {
      return setInvalid(String(err instanceof Error ? err.message : err));
    }
    void send(prepared, false);
  };

  const close = (open: boolean) => {
    if (!open) setState({ kind: 'editing' });
    props.onOpenChange(open);
  };

  const done = state.kind === 'done';
  const revision = done ? String((state.answer.data as { new_revision?: number } | undefined)?.new_revision ?? state.answer.etag?.replace(/"/g, '') ?? '') : '';
  return (
    <Dialog open={props.open} onOpenChange={close}>
      <DialogContent size="lg" aria-describedby={props.description ? undefined : undefined}>
        <DialogHeader>
          <DialogTitle className="text-[16px]">{props.title}</DialogTitle>
        </DialogHeader>
        <DialogBody className="flex flex-col gap-3 px-5 py-4 text-[14px]">
          {props.description && <DialogDescription className="text-[13px]">{props.description}</DialogDescription>}
          <fieldset disabled={done || state.kind === 'sending' || state.kind === 'unknown'} className="flex flex-col gap-3">
            {props.children}
          </fieldset>
          <div aria-live="polite" className="flex flex-col gap-2">
            {invalid && <p role="alert" className="text-red-800">{invalid}</p>}
            {done && (
              <p role="status" className="text-green-800 bg-green-50 border border-green-300 rounded px-3 py-2">
                {c.doneLine(state.resent ? c.confirmedOnResend : c.done, c.doneDetail(revision))}
              </p>
            )}
            {state.kind === 'refused' && <Refusal problem={state.problem} />}
            {state.kind === 'conflict' && (
              <div role="alert" className="text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2">{c.conflict}</div>
            )}
            {state.kind === 'unknown' && (
              <div role="alert" className="text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2">{c.unknown}</div>
            )}
          </div>
        </DialogBody>
        <DialogFooter className="flex justify-end gap-2 px-5 py-3 border-t border-idpxyz-border">
          {state.kind === 'conflict' && props.onReload && (
            <Button variant="outline" className="text-[14px]" onClick={() => { props.onReload?.(); close(false); }}>{c.reload}</Button>
          )}
          <Button variant="outline" className="text-[14px]" onClick={() => close(false)}>{done ? c.close : c.cancel}</Button>
          {!done && (
            <Button variant="default" className="text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" disabled={state.kind === 'sending'} onClick={submit}>
              {state.kind === 'sending' ? c.sending : state.kind === 'unknown' ? c.resend : (props.submitLabel ?? c.submit)}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function Refusal({ problem }: { problem: Problem }) {
  const { text, known } = messageOf(problem);
  return (
    <div role="alert" className="text-red-800 bg-red-50 border border-red-300 rounded px-3 py-2 flex flex-col gap-1">
      <span>{text}</span>
      {problem.detail && known && <span className="text-[13px] text-red-900">{problem.detail}</span>}
      <ProblemDetails code={problem.code} detail={problem.detail} correlationId={problem.correlationId} open={!known} />
    </div>
  );
}
