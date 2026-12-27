import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate, useSearch } from '@tanstack/react-router';
import {
  createColumnHelper,
  createSortedRowModel,
  rowSortingFeature,
  sortFn_alphanumeric,
  sortFn_basic,
  tableFeatures,
  useTable,
} from '@tanstack/react-table';
import { Button, FilteredEmptyState, LoadingState, TrulyEmptyState } from '@idpxyz/ui-primitives';
import { PageHeader, PageHeaderActions, PageHeaderContent, PageHeaderDescription, PageHeaderTitle } from '@idpxyz/ui-patterns';
import { Download, RefreshCw } from 'lucide-react';
import { enumerationsQuery, meQuery, nameOf, toDosQuery, type ToDo } from '../../api/queries';
import { destinationOf } from '../../api/where';
import { serverNow } from '../../api/clock';
import { who } from '../../api/people';
import { download } from '../../lib/csv';
import { zhCN } from '../../i18n/zh-CN';
import { ProblemView, Tag } from '../../components/ProblemView';
import { figures, filterToDos, handledAt, isPartial, moduleName, notices, originalText, rolesFor, subjects, toDosCSV, whyText, type ToDoFilters } from './model';

// 我的待办, the home page (验收标准_阶段11_界面.md 十 18–22).

const t = zhCN.todos;
const EMPTY: ToDo[] = [];
const severityRank: Record<string, number> = { HIGH: 0, MEDIUM: 1, LOW: 2 };

const features = tableFeatures({
  rowSortingFeature,
  sortedRowModel: createSortedRowModel(),
  sortFns: { alphanumeric: sortFn_alphanumeric, basic: sortFn_basic },
});
const col = createColumnHelper<typeof features, ToDo>();

export interface ToDoSearch extends ToDoFilters {
  /** A to-do role of the person, or "all": all they may read; absent: their first role. */
  role?: string;
}

/** The page's state in the address: ?role=ops|all&module=&kind=&severity=&blocking=1&due=1. */
export function parseToDoSearch(s: Record<string, unknown>): ToDoSearch {
  const str = (v: unknown) => (typeof v === 'string' && v.length <= 64 ? v : undefined);
  return {
    role: str(s.role),
    module: str(s.module),
    kind: str(s.kind),
    severity: str(s.severity),
    blocking: s.blocking === '1' || s.blocking === 1 || s.blocking === true || undefined,
    due: s.due === '1' || s.due === 1 || s.due === true || undefined,
  };
}

function when(iso: string | null | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString('zh-CN', { hour12: false });
}

export function ToDosPage() {
  const search = parseToDoSearch(useSearch({ strict: false }) as Record<string, unknown>);
  const navigate = useNavigate();
  const me = useQuery(meQuery);
  const enums = useQuery(enumerationsQuery);
  const roles = rolesFor(me.data);
  const role = search.role === 'all' ? '' : search.role && roles.includes(search.role) ? search.role : (roles[0] ?? '');
  const list = useQuery({ ...toDosQuery(role), enabled: me.isSuccess });
  const items = list.data?.items ?? EMPTY;
  const filters: ToDoFilters = { module: search.module, kind: search.kind, severity: search.severity, blocking: search.blocking, due: search.due };
  const shown = useMemo(() => filterToDos(items, filters), [items, filters.module, filters.kind, filters.severity, filters.blocking, filters.due]); // eslint-disable-line react-hooks/exhaustive-deps
  const fig = figures(items);
  const said = notices(list.data, enums.data);
  const partial = isPartial(list.data);
  const sep = zhCN.sep;
  const e = enums.data;

  const set = (patch: Partial<ToDoSearch>) => {
    const next: ToDoSearch = { ...search, role: role || 'all', ...patch };
    void navigate({ to: '/', search: next as Record<string, unknown>, replace: true });
  };

  const columns = useMemo(
    () =>
      col.columns([
        col.accessor((r) => (r.blocking ? 0 : 1), {
          id: 'blocking',
          header: t.columns.blocking,
          sortFn: 'basic',
          cell: (c) => (c.row.original.blocking ? <Tag tone="danger">{t.blocking}</Tag> : null),
        }),
        col.accessor((r) => severityRank[r.severity ?? ''] ?? 9, {
          id: 'severity',
          header: t.columns.severity,
          sortFn: 'basic',
          cell: (c) => {
            const s = c.row.original.severity;
            return s ? <Tag tone={s === 'HIGH' ? 'danger' : s === 'MEDIUM' ? 'warning' : 'neutral'}>{nameOf(e, 'to_do.severity', s)}</Tag> : null;
          },
        }),
        col.accessor((r) => nameOf(e, 'to_do.kind', r.kind), { id: 'kind', header: t.columns.kind, sortFn: 'alphanumeric' }),
        col.accessor((r) => moduleName(e, r.module ?? ''), { id: 'module', header: t.columns.module, sortFn: 'alphanumeric' }),
        col.accessor((r) => nameOf(e, 'to_do.status', r.status), { id: 'status', header: t.columns.status, sortFn: 'alphanumeric' }),
        col.accessor((r) => who(r.assignee), { id: 'assignee', header: t.columns.assignee, sortFn: 'alphanumeric' }),
        col.accessor((r) => subjects(r), { id: 'subjects', header: t.columns.subjects, sortFn: 'alphanumeric' }),
        col.accessor((r) => whyText(r), {
          id: 'why',
          header: t.columns.why,
          enableSorting: false,
          cell: (c) => (
            <div className="max-w-[460px] flex flex-col gap-0.5">
              <span>{whyText(c.row.original)}</span>
              {originalText(c.row.original) && (
                <details className="text-[13px] text-idpxyz-textMuted">
                  <summary className="cursor-pointer select-none">{t.original}</summary>
                  <span className="break-all">{originalText(c.row.original)}</span>
                </details>
              )}
            </div>
          ),
        }),
        col.accessor((r) => r.due_at ?? '9999', {
          id: 'due',
          header: t.columns.due,
          sortFn: 'alphanumeric',
          cell: (c) => (
            <span className="flex items-center gap-1 whitespace-nowrap">
              {when(c.row.original.due_at)}
              {c.row.original.due_passed && <Tag tone="danger">{t.duePassed}</Tag>}
            </span>
          ),
        }),
        col.display({
          id: 'where',
          header: t.columns.where,
          cell: (c) => <GoTo where={handledAt(c.row.original)} />,
        }),
      ]),
    [e],
  );

  const table = useTable({
    features,
    columns,
    data: shown,
    initialState: { sorting: [{ id: 'blocking', desc: false }, { id: 'severity', desc: false }, { id: 'due', desc: false }] },
  });

  // the file is named by the server's date in China time (the business day), not the browser's UTC date
  const day = new Date(Date.parse(serverNow())).toLocaleDateString('sv-SE', { timeZone: 'Asia/Shanghai' });
  const exportCSV = () => download(t.csvName(day), toDosCSV(table.getRowModel().rows.map((r) => r.original), e));
  const enumValues = (field: string) => e?.items?.find((x) => x.field === field)?.values ?? [];
  const kindsPresent = Array.from(new Set(items.map((i) => i.kind ?? ''))).filter(Boolean);
  const modulesPresent = Array.from(new Set(items.map((i) => i.module ?? ''))).filter(Boolean);

  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <PageHeader>
        <PageHeaderContent>
          <PageHeaderTitle>{t.title}</PageHeaderTitle>
          <PageHeaderDescription>
            {list.data ? (partial ? t.countPartial(items.length) : t.count(items.length)) : zhCN.states.loading}
            {list.data?.scope ? ` · ${role ? t.scopeRole(nameOf(e, 'role', role)) : t.all}` : ''}
          </PageHeaderDescription>
        </PageHeaderContent>
        <PageHeaderActions>
          <Button variant="outline" onClick={() => void list.refetch()} aria-label={t.refresh}>
            <RefreshCw size={13} aria-hidden /> {t.refresh}
          </Button>
          <Button variant="outline" onClick={exportCSV} disabled={shown.length === 0}>
            <Download size={13} aria-hidden /> CSV
          </Button>
        </PageHeaderActions>
      </PageHeader>

      <div className="px-4 py-2 flex flex-wrap items-center gap-2 border-b border-idpxyz-border">
        <div role="group" aria-label={t.filterRole} className="flex items-center gap-1">
          {[...roles, ''].map((r) => (
            <button
              key={r || 'all'}
              type="button"
              aria-pressed={role === r}
              onClick={() => set({ role: r || 'all' })}
              className={`h-8 px-3 rounded border text-[14px] ${role === r ? 'border-idpxyz-accent bg-idpxyz-accent text-white' : 'border-idpxyz-border text-idpxyz-text hover:bg-idpxyz-hover'}`}
            >
              {r ? nameOf(e, 'role', r) : t.all}
            </button>
          ))}
        </div>
        <span className="w-px h-5 bg-idpxyz-border mx-1" aria-hidden />
<div role="group" aria-label={t.figures} className="flex items-center gap-2">
                  <Figure label={t.blocking} n={fig.blocking} partial={partial} active={!!search.blocking} onClick={() => set({ blocking: !search.blocking || undefined })} tone="danger" />
          <Figure label={t.duePassed} n={fig.due} partial={partial} active={!!search.due} onClick={() => set({ due: !search.due || undefined })} tone="danger" />
          <Figure label={t.high} n={fig.high} partial={partial} active={search.severity === 'HIGH'} onClick={() => set({ severity: search.severity === 'HIGH' ? undefined : 'HIGH' })} tone="warning" />
        </div>
        <span className="w-px h-5 bg-idpxyz-border mx-1" aria-hidden />
        <Select label={t.filterModule} value={search.module ?? ''} onChange={(v) => set({ module: v || undefined })}
          options={modulesPresent.map((m) => ({ value: m, label: moduleName(e, m) }))} />
        <Select label={t.columns.kind} value={search.kind ?? ''} onChange={(v) => set({ kind: v || undefined })}
          options={kindsPresent.map((k) => ({ value: k, label: nameOf(e, 'to_do.kind', k) }))} />
        <Select label={t.columns.severity} value={search.severity ?? ''} onChange={(v) => set({ severity: v || undefined })}
          options={enumValues('to_do.severity').map((v) => ({ value: v.value ?? '', label: v.zh ?? v.value ?? '' }))} />
      </div>

      <div className="px-4 pt-2 flex flex-col gap-1 text-[14px]" aria-live="polite">
        {said.omitted.length > 0 && <p className="text-idpxyz-text">{t.omitted(said.omitted.join(sep))}</p>}
        {said.unavailable.length > 0 && <p className="text-amber-900">{t.unavailable(said.unavailable.join(sep))}</p>}
        {said.truncated.length > 0 && <p className="text-amber-900">{t.truncated(said.truncated.join(sep))}</p>}
      </div>

      <div className="flex-1 min-h-0 overflow-auto px-4 py-2">
        {me.isError ? (
          <ProblemView error={me.error} onRetry={() => void me.refetch()} />
        ) : list.isPending ? (
          <LoadingState title={zhCN.states.loading} />
        ) : list.isError ? (
          <ProblemView error={list.error} onRetry={() => void list.refetch()} />
        ) : items.length === 0 ? (
          <TrulyEmptyState title={partial ? t.emptyPartial : t.empty} description={said.omitted.length ? t.omitted(said.omitted.join(sep)) : ''} />
        ) : shown.length === 0 ? (
          <FilteredEmptyState onReset={() => set({ module: undefined, kind: undefined, severity: undefined, blocking: undefined, due: undefined })} />
        ) : (
          <table className="w-full text-[14px] border-collapse">
            <caption className="sr-only">{t.title}</caption>
            <thead className="sticky top-0 bg-idpxyz-editor">
              {table.getHeaderGroups().map((g) => (
                <tr key={g.id} className="border-b border-idpxyz-border">
                  {g.headers.map((h) => {
                    const sorted = h.column.getIsSorted();
                    return (
                      <th key={h.id} scope="col" aria-sort={sorted === 'asc' ? 'ascending' : sorted === 'desc' ? 'descending' : undefined}
                        className="text-left font-medium text-[13px] text-idpxyz-textMuted px-2 py-1.5 whitespace-nowrap">
                        {h.column.getCanSort() ? (
                          <button type="button" onClick={h.column.getToggleSortingHandler()} className="hover:text-idpxyz-text">
                            <table.FlexRender header={h} />
                            {sorted === 'asc' ? ' ↑' : sorted === 'desc' ? ' ↓' : ''}
                          </button>
                        ) : (
                          <table.FlexRender header={h} />
                        )}
                      </th>
                    );
                  })}
                </tr>
              ))}
            </thead>
            <tbody>
              {table.getRowModel().rows.map((row) => (
                <tr key={row.id} className="border-b border-idpxyz-border hover:bg-idpxyz-hover/50 align-top">
                  {row.getAllCells().map((cell) => (
                    <td key={cell.id} className={`px-2 py-1.5 text-idpxyz-text ${cell.column.id === 'why' || cell.column.id === 'subjects' ? '' : 'whitespace-nowrap'}`}>
                      <table.FlexRender cell={cell} />
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}

function Figure(props: { label: string; n: number; partial: boolean; active: boolean; onClick: () => void; tone: 'danger' | 'warning' }) {
  const on = props.tone === 'danger' ? 'border-red-700 bg-red-700 text-white' : 'border-amber-700 bg-amber-700 text-white';
  return (
    <button type="button" aria-pressed={props.active} onClick={props.onClick}
      className={`h-8 px-3 rounded border text-[14px] flex items-center gap-1.5 ${props.active ? on : 'border-idpxyz-border text-idpxyz-text hover:bg-idpxyz-hover'}`}>
      <span>{props.label}</span>
      <span className="font-semibold tabular-nums">{props.partial ? t.figurePartial(props.n) : props.n}</span>
    </button>
  );
}

function Select(props: { label: string; value: string; onChange: (v: string) => void; options: { value: string; label: string }[] }) {
  return (
    <label className="flex items-center gap-1 text-[13px] text-idpxyz-textMuted">
      {props.label}
      <select value={props.value} onChange={(ev) => props.onChange(ev.target.value)}
        className="h-8 rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-1.5 text-[14px]">
        <option value="">{t.any}</option>
        {props.options.map((o) => (
          <option key={o.value} value={o.value}>{o.label}</option>
        ))}
      </select>
    </label>
  );
}

export function GoTo({ where }: { where: string }) {
  const navigate = useNavigate();
  if (!where) return null;
  const d = destinationOf(where);
  if (d.kind === 'screen')
    return (
      <Button variant="default" title={where} aria-label={t.goLabel(where)} className="text-[13px]" onClick={() => void navigate({ href: d.href })}>
        {t.go}
      </Button>
    );
  if (d.kind === 'text') return <span className="text-idpxyz-textMuted break-all text-[13px]" title={where}>{where}</span>;
  return (
    <Button variant="default" title={where} aria-label={t.goLabel(where)} className="text-[13px]"
      onClick={() => void navigate({ to: '/raw', search: { get: d.get, action: d.action } })}>
      {t.go}
    </Button>
  );
}
