import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Button, Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle, DialogDescription } from '@idpxyz/ui-primitives';
import { prepareCommand, sendCommand, type Answer, type PreparedCommand } from '../api/http';
import type { CommandSpec } from '../api/commands';
import { ApiError, detailOf, messageOf, type Problem } from '../api/problem';
import { getSession } from '../auth/session';
import { onLegalEntityChange } from '../api/entity';
import { zhCN } from '../i18n/zh-CN';
import { ProblemDetails } from './ProblemView';

// Every command of the UI goes through this dialog (验收标准_阶段11_界面.md 十一 7, 四 3, 15, 18):
// - the form is turned into a command as the contract describes it, with a new Idempotency-Key per submission;
// - success: the receipt; the dialog says 已提交 and cannot send the same form again;
// - refused: the reason in Chinese by its code, the form as the person filled it;
// - 409: the record changed meanwhile, re-read it (the form stays);
// - refused because something the form rests on changed while the record's own revision stayed (a house left, another
//   invoice closed an accrual): the reason, and the same re-read (V2.191's review, M1);
// - result unknown: the very same command is kept, to resend after looking (same key: never done twice), and kept for
//   that command's address even when the dialog closes, so that opening it again resends the same command (十一之三 M1);
// - the revision is the one the person saw when opening; only "重新读取" after a conflict moves it on (M3);
// - a long form scrolls inside the dialog, its 提交 and 取消 always in sight (V2.182: a booking's legs and lines);
// - while sending, the dialog does not close;
// - the current legal entity changing (the title bar, or another tab) closes it unless it is sending (十二 4): a draft
//   filled for one legal entity is not sent for another; an unknown result stays kept for its address.

const c = zhCN.command;

/** The codes of a stale revision: re-read and send again. COM's order policy names its own (V2.181's review, L4). */
const changedMeanwhile = new Set(['VERSION_CONFLICT', 'COM_POLICY_CHANGED']);

/** The refusals a re-read helps with although the record itself did not change: what the form rests on did (V2.191's
 * review, M1). */
const restsOnMore = new Set(['CUS_ANSWERED_BY_CUSTOMS', 'CUS_CHANGE_APPLICATION_REQUIRED', 'CUS_DECLARATION_INCOMPLETE', 'CUS_FILER_MISMATCH', 'CUS_FILING_BLOCKED', 'CUS_MANIFEST_PENDING', 'CUS_NO_DECLARATION', 'CUS_ORDERS_DISAGREE', 'CUS_OUTCOME', 'CUS_SOURCES_CHANGED', 'DOC_RELEASE_BLOCKED', 'FIN_ACCRUAL_CLOSED', 'FIN_ATTRIBUTION_MISSING', 'FIN_ATTRIBUTION_RECONFIRM', 'FIN_COST_VERSION', 'FIN_HOUSE_NOT_LEFT', 'FIN_MANUAL_SHARES', 'FIN_MATCH_EXCEEDS', 'FIN_NOT_ALLOCATABLE', 'FIN_NOT_PAYABLE', 'FIN_NOT_USED_HOUSES', 'FIN_OVER_ALLOCATED', 'FIN_POOL_OPENED', 'FIN_PREVIEW_STALE', 'FIN_REVIEW_STALE']);

/** The 409s that ask for the same request again (a one-step operation's id is its key; an onboarding's step that did not
 * reach every module is completed by the very same command, V2.195). */
const resendCodes = new Set(['ONE_STEP_RUNNING', 'ONE_STEP_BUSY', 'ONE_STEP_OUTCOME_UNKNOWN', 'ONBOARDING_INCOMPLETE']);

type State =
  | { kind: 'editing' }
  | { kind: 'sending' }
  | { kind: 'done'; answer: Answer<unknown>; resent: boolean }
  | { kind: 'refused'; problem: Problem }
  | { kind: 'conflict'; problem: Problem }
  | { kind: 'unknown'; prepared: PreparedCommand; problem: Problem };

type Revision = string | number | null | undefined | (() => string | number | null | undefined);

export interface CommandDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  method?: CommandSpec['method'];
  path: string;
  /** the revision the command expects (from the GET the contract names), when it takes If-Match */
  revision?: Revision;
  /** what the command is about when its path does not say (a one-step operation's consolidation, house or booking): a
   * command kept to resend comes back only on the same subject (V2.182's recheck, N5) */
  subject?: string;
  /** what a command kept to resend is found by, when the form chooses its address: the dialog opens without one (V2.196's
   * review, L5: a new screening list's import) */
  keptFor?: string;
  /** the body from the form, or a message saying what is missing */
  body: () => Record<string, unknown> | string;
  children: ReactNode;
  submitLabel?: string;
  /** what the kept command says instead of its body, when that is too long to show (V2.196: a list of 20,000 entries) or
   * holds a person's data the next one at this dialog need not see */
  keptAs?: (body: Record<string, unknown>) => string;
  /** after success: refresh what shows the result. sent is the body as it was sent: one kept from an earlier opening names
   * its own ids, not the form's (V2.192's review, L5) */
  onDone?: (answer: Answer<unknown>, sent: Record<string, unknown>) => void;
  /** after a refusal: one CUS recorded (a hand-over blocked) changes what the page shows, and what is sent next */
  onRefused?: (problem: Problem) => void;
  /** after a 409, or a refusal because something else changed: read what the form shows again. One that answers a promise
   * is waited for: its value, when it has one, is the revision the next submit sends; one that fails says so. */
  onReload?: () => void | Promise<string | null | void>;
}

/** The commands whose result is unknown, by the sign-in that sent them and their method and address: opening their
 * dialog again offers the same one (十一之三 M1). They belong to that sign-in only: another person never sees them, and
 * they are dropped when the person changes (forgetUnresolved, from App's forgetPerson; 十一之三 复查 N1). */
const unresolved = new Map<string, PreparedCommand>();

export function forgetUnresolved(): void {
  unresolved.clear();
}

/** Drops a command kept for a path once what it asked for is there (its body says which): opening the dialog for another
 * one must not offer the old again (V2.195's review, L4). */
export function dropKept(path: string, there: (body: Record<string, unknown>) => boolean): void {
  for (const [key, kept] of unresolved) if (kept.path === path && there(JSON.parse(kept.body) as Record<string, unknown>)) unresolved.delete(key);
}

export function CommandDialog(props: CommandDialogProps) {
  const key = `${getSession()?.login ?? ''}|${props.keptFor ?? `${props.method ?? 'POST'} ${props.path}`}${props.subject ? `#${props.subject}` : ''}`;
  // the answer shows below a long form: brought into view when it comes (V2.183's walk, a refusal unseen)
  const answerRef = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<State>(() => {
    const kept = unresolved.get(key);
    return kept ? { kind: 'unknown', prepared: kept, problem: { status: 0, code: 'RESULT_UNKNOWN' } } : { kind: 'editing' };
  });
  const [invalid, setInvalid] = useState<string | null>(null);
  // as the person saw it when opening (a function: read when sending, for a command whose record the form chooses)
  // (wrapped: useState and its setter would call a function value)
  const [revision, setRevision] = useState<Revision>(() => props.revision);
  const [reloading, setReloading] = useState(false);
  const [reading, setReading] = useState(false); // a re-read that answers a promise is under way
  const sends = useRef(0);
  const [note, setNote] = useState<string | null>(null);
  useEffect(() => {
    if (invalid || state.kind === 'done' || state.kind === 'refused' || state.kind === 'conflict' || state.kind === 'unknown') answerRef.current?.scrollIntoView?.({ block: 'nearest' });
  }, [invalid, state.kind]);

  // after "重新读取": the page reads the record again; its new revision becomes the dialog's (a function revision is
  // read afresh at every send, so it needs no moving on)
  useEffect(() => {
    if (reloading && typeof props.revision !== 'function' && props.revision !== revision) {
      setRevision(() => props.revision);
      setReloading(false);
      setState({ kind: 'editing' });
      setNote(c.reloaded);
    }
  }, [props.revision, reloading, revision]);

  const send = async (prepared: PreparedCommand, resent: boolean) => {
    setState({ kind: 'sending' });
    setNote(null);
    sends.current++;
    setReading(false);
    setReloading(false); // a re-read that failed or found nothing new may be asked again after this send (V2.188's review, M1)
    try {
      const answer = await sendCommand<unknown>(prepared);
      unresolved.delete(key);
      setState({ kind: 'done', answer, resent });
      props.onDone?.(answer, JSON.parse(prepared.body) as Record<string, unknown>);
    } catch (err) {
      const problem: Problem = err instanceof ApiError ? err.problem : { status: 0, code: 'RESULT_UNKNOWN' };
      // a one-step operation running, busy or with a step's outcome unknown: the server asks for the same request again,
      // its key the operation's id, so the very command is kept to resend (V2.182's review, M9)
      if (problem.code === 'RESULT_UNKNOWN' || problem.code === 'COMMIT_UNCERTAIN' || resendCodes.has(problem.code)) {
        unresolved.set(key, prepared);
        setState({ kind: 'unknown', prepared, problem });
        if (problem.code === 'ONBOARDING_INCOMPLETE') props.onRefused?.(problem); // recorded: what the page shows has changed
        return;
      }
      unresolved.delete(key);
      // only a stale revision is "changed meanwhile"; any other 409 (an id taken, a version pending) says its own reason
      if (changedMeanwhile.has(problem.code)) setState({ kind: 'conflict', problem });
      else {
        setState({ kind: 'refused', problem });
        props.onRefused?.(problem);
      }
    }
  };

  const submit = () => {
    if (state.kind === 'unknown') return void send(state.prepared, true);
    const body = props.body();
    if (typeof body === 'string') return setInvalid(body);
    setInvalid(null);
    let prepared: PreparedCommand;
    try {
      // a fixed revision: as pinned at opening; a function (the record the form chooses): the page's latest, called now
      // (十一之三 复查二 N4)
      const rev = typeof props.revision === 'function' ? props.revision() : typeof revision === 'function' ? revision() : revision;
      prepared = prepareCommand(props.method ?? 'POST', props.path, body, rev);
    } catch (err) {
      return setInvalid(String(err instanceof Error ? err.message : err));
    }
    void send(prepared, false);
  };

  const reload = async () => {
    const answered = props.onReload?.();
    if (answered) {
      const at = sends.current;
      setReading(true);
      setNote(null);
      const read = await answered.then((rev) => ({ rev }), () => null);
      if (at !== sends.current) return; // sent again meanwhile: that answer counts
      setReading(false);
      if (!read) return setNote(c.reloadFailed);
      if (read.rev !== undefined) setRevision(read.rev);
      setState({ kind: 'editing' });
      return setNote(c.reloaded);
    }
    // a function revision is read afresh at the next send; a command without one (a house command whose membership
    // revision the body reads from the page) has nothing to wait for (V2.182's review, M5)
    if (typeof props.revision === 'function' || props.revision === undefined) {
      setState({ kind: 'editing' });
      setNote(c.reloaded);
    } else setReloading(true);
  };

  const close = (open: boolean) => {
    if (!open && state.kind === 'sending') return; // never while a command is on its way
    if (!open && state.kind !== 'unknown') setState({ kind: 'editing' });
    props.onOpenChange(open);
  };
  const latest = useRef({ open: props.open, state, onOpenChange: props.onOpenChange });
  latest.current = { open: props.open, state, onOpenChange: props.onOpenChange };
  useEffect(
    () =>
      onLegalEntityChange(() => {
        const { open, state: now, onOpenChange } = latest.current;
        if (!open || now.kind === 'sending') return;
        if (now.kind !== 'unknown') setState({ kind: 'editing' });
        onOpenChange(false);
      }),
    [],
  );

  const done = state.kind === 'done';
  const newRevision = done ? String((state.answer.data as { new_revision?: number } | undefined)?.new_revision ?? state.answer.etag?.replace(/"/g, '') ?? '') : '';
  return (
    <Dialog open={props.open} onOpenChange={close}>
      <DialogContent size="lg" aria-describedby={props.description ? undefined : undefined}>
        <DialogHeader>
          <DialogTitle className="text-[16px]">{props.title}</DialogTitle>
        </DialogHeader>
        <DialogBody className="flex flex-col gap-3 px-5 py-4 text-[14px] max-h-[70vh] overflow-y-auto">
          {props.description && <DialogDescription className="text-[13px]">{props.description}</DialogDescription>}
          <fieldset disabled={done || state.kind === 'sending' || state.kind === 'unknown'} className="flex flex-col gap-3">
            {props.children}
          </fieldset>
          <div ref={answerRef} aria-live="polite" className="flex flex-col gap-2">
            {invalid && <p role="alert" className="text-red-800">{invalid}</p>}
            {note && <p role="status" className="text-idpxyz-text">{note}</p>}
            {done && (
              <p role="status" className="text-green-800 bg-green-50 border border-green-300 rounded px-3 py-2">
                {c.doneLine(state.resent ? c.confirmedOnResend : c.done, c.doneDetail(newRevision))}
              </p>
            )}
            {state.kind === 'refused' && <Refusal problem={state.problem} />}
            {state.kind === 'conflict' && (
              <div role="alert" className="text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2">{c.conflict}</div>
            )}
            {state.kind === 'unknown' && (
              <div role="alert" className="text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2 flex flex-col gap-1">
                <span>{resendCodes.has(state.problem.code) ? messageOf(state.problem).text : c.unknown}</span>
                <details className="text-[13px]" open>
                  <summary className="cursor-pointer select-none">{c.keptBody}</summary>
                  <pre className="whitespace-pre-wrap break-all font-mono text-[13px]">{props.keptAs ? props.keptAs(JSON.parse(state.prepared.body) as Record<string, unknown>) : JSON.stringify(JSON.parse(state.prepared.body), null, 2)}</pre>
                </details>
              </div>
            )}
          </div>
        </DialogBody>
        <DialogFooter className="flex justify-end gap-2 px-5 py-3 border-t border-idpxyz-border">
          {state.kind === 'unknown' && (
            <Button variant="outline" className="text-[14px]" onClick={() => { unresolved.delete(key); setState({ kind: 'editing' }); }}>{c.discard}</Button>
          )}
          {(state.kind === 'conflict' || (state.kind === 'refused' && restsOnMore.has(state.problem.code))) && props.onReload && (
            <Button variant="outline" className="text-[14px]" disabled={reloading || reading} onClick={() => void reload()}>{c.reload}</Button>
          )}
          <Button variant="outline" className="text-[14px]" disabled={state.kind === 'sending'} onClick={() => close(false)}>{done ? c.close : c.cancel}</Button>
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
  const detail = detailOf(problem);
  return (
    <div role="alert" className="text-red-800 bg-red-50 border border-red-300 rounded px-3 py-2 flex flex-col gap-1">
      <span>{text}</span>
      {detail && known && <span className="text-[13px] text-red-900">{detail}</span>}
      <ProblemDetails code={problem.code} detail={detail} correlationId={problem.correlationId} open={!known} />
    </div>
  );
}
