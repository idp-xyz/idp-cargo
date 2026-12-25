import { NoPermissionState, SectionErrorState, UnavailableState } from '@idpxyz/ui-primitives';
import { ApiError, detailOf, messageOf } from '../api/problem';
import { zhCN } from '../i18n/zh-CN';

// A read that failed, in idp-ui's page states (验收标准_阶段11_界面.md 十 16, 22): 403 is "no permission", no answer or
// 503 is "unavailable", anything else the code's Chinese with the original and the correlation id behind a disclosure.

export function ProblemView({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  if (error instanceof ApiError) {
    const p = error.problem;
    if (p.status === 403) return <NoPermissionState />;
    if (p.status === 503 || p.status === 502 || p.status === 504) return <UnavailableState onRetry={onRetry} />;
    const { text, known } = messageOf(p);
    return (
      <div className="flex flex-col gap-2">
        <SectionErrorState message={text} onRetry={onRetry} />
        <ProblemDetails code={p.code} detail={detailOf(p)} correlationId={p.correlationId} open={!known} />
      </div>
    );
  }
  return <UnavailableState onRetry={onRetry} />;
}

export function ProblemDetails(props: { code: string; detail?: string; correlationId?: string; open?: boolean }) {
  return (
    <details className="mx-4 text-[13px] text-idpxyz-textMuted" open={props.open}>
      <summary className="cursor-pointer select-none">{zhCN.states.details}</summary>
      <dl className="mt-1 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5">
        <dt>{zhCN.states.code}</dt>
        <dd className="font-mono">{props.code}</dd>
        {props.detail && (
          <>
            <dt>{zhCN.states.detail}</dt>
            <dd className="font-mono break-all">{props.detail}</dd>
          </>
        )}
        {props.correlationId && (
          <>
            <dt>{zhCN.states.correlation}</dt>
            <dd className="font-mono">{props.correlationId}</dd>
          </>
        )}
      </dl>
    </details>
  );
}

/** A small label with colours readable on the light theme (WCAG AA). */
export function Tag({ tone = 'neutral', children }: { tone?: 'neutral' | 'danger' | 'warning' | 'info'; children: React.ReactNode }) {
  const cls = {
    neutral: 'bg-gray-100 text-gray-800 border-gray-300',
    danger: 'bg-red-50 text-red-800 border-red-300',
    warning: 'bg-amber-50 text-amber-900 border-amber-300',
    info: 'bg-indigo-50 text-indigo-800 border-indigo-300',
  }[tone];
  return <span className={`inline-flex items-center rounded border px-1.5 py-px text-[12px] leading-5 whitespace-nowrap ${cls}`}>{children}</span>;
}
