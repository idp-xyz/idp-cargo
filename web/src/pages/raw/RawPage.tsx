import { useQuery } from '@tanstack/react-query';
import { useSearch } from '@tanstack/react-router';
import { LoadingState } from '@idpxyz/ui-primitives';
import { rawQuery } from '../../api/queries';
import { areaOf, destinationOf, isReadable } from '../../api/where';
import { zhCN } from '../../i18n/zh-CN';
import { ProblemView } from '../../components/ProblemView';

// The raw view (验收标准_阶段11_界面.md 十 21, 十之三): where a to-do is handled, before its screen is built, as the
// answer of the nearest GET, read-only. Only the API's own GET paths are read (no dot segments); what the page says
// about it comes from the path itself (its screen and the version that brings it), and the to-do's where is shown only
// when it leads to this very GET, never as text the address chose.

export function rawSearch(s: Record<string, unknown>): { get: string; action: string } {
  const str = (v: unknown, n: number) => (typeof v === 'string' && v.length <= n ? v : '');
  return { get: str(s.get, 512), action: str(s.action, 512) };
}

export function RawPage() {
  const s = rawSearch(useSearch({ strict: false }) as Record<string, unknown>);
  const path = s.get.split('?')[0] ?? '';
  const readable = path.startsWith('/v1/') && isReadable(path);
  const area = readable ? areaOf(path) : undefined;
  const d = s.action ? destinationOf(s.action) : undefined;
  const action = d?.kind === 'raw' && d.get === s.get ? d.action : ''; // the method and path only, never the address's words
  const q = useQuery({ ...rawQuery(s.get), enabled: readable });
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <div className="px-4 py-3 border-b border-idpxyz-border">
        <h1 className="text-[16px] font-medium text-idpxyz-textBright">
          {zhCN.shell.rawJson}
          {area ? ` · ${area.area}` : ''}
        </h1>
        <p className="text-[14px] text-idpxyz-textMuted mt-1">
          {zhCN.shell.rawJsonHint}
          {area ? zhCN.shell.rawWhenLater(area.version) : zhCN.stop}
        </p>
        {action && <p className="text-[13px] text-idpxyz-text mt-1 font-mono break-all">{zhCN.shell.rawWhere(action)}</p>}
        {readable && <p className="text-[13px] text-idpxyz-text mt-1 font-mono break-all">GET {s.get}</p>}
      </div>
      <div className="flex-1 min-h-0 overflow-auto p-4">
        {!readable ? (
          <p className="text-[14px] text-idpxyz-text">{zhCN.shell.notFound}</p>
        ) : q.isPending ? (
          <LoadingState title={zhCN.states.loading} />
        ) : q.isError ? (
          <ProblemView error={q.error} onRetry={() => void q.refetch()} />
        ) : (
          <pre tabIndex={0} aria-label={zhCN.shell.rawJson} className="text-[14px] leading-6 font-mono text-idpxyz-text whitespace-pre-wrap break-all">
            {JSON.stringify(q.data, null, 2)}
          </pre>
        )}
      </div>
    </div>
  );
}
