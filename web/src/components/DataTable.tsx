import { useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react';
import {
  createSortedRowModel,
  rowSortingFeature,
  sortFn_alphanumeric,
  sortFn_basic,
  tableFeatures,
  useTable,
  type ColumnDef,
  type RowData,
} from '@tanstack/react-table';
import { Button } from '@idpxyz/ui-primitives';
import { useDensity } from '@idpxyz/ui-theme-runtime';
import { Download } from 'lucide-react';
import { download, toCSV } from '../lib/csv';
import { zhCN } from '../i18n/zh-CN';

// The UI's lists (验收标准_阶段11_界面.md 四 7, 19; 十一 4; 十二 8): TanStack Table, headless, with the UI's own markup at
// the body size (14px); sortable columns, a CSV of what is shown, the count shown, "加载更多" when the API has a next
// page, and, for a list with widthsKey, columns whose widths the person drags or keys (arrows) and this machine keeps.

const t = zhCN.table;

export const tableFeaturesSorted = tableFeatures({
  rowSortingFeature,
  sortedRowModel: createSortedRowModel(),
  sortFns: { alphanumeric: sortFn_alphanumeric, basic: sortFn_basic },
});

export type Column<Row extends RowData> = ColumnDef<typeof tableFeaturesSorted, Row, unknown>;

export interface DataTableProps<Row extends RowData> {
  caption: string;
  columns: Column<Row>[];
  rows: Row[];
  /** the CSV: a file name, a header, and a row's cells; none: no export */
  csv?: { name: string; header: readonly string[]; cells: (r: Row) => readonly unknown[] };
  /** a next page exists: show "加载更多" */
  more?: { loading: boolean; load: () => void };
  rowKey?: (r: Row, i: number) => string;
  /** the list's name for the column widths kept on this machine; none: the columns are not resized */
  widthsKey?: string;
}

const widthsPrefix = 'cargopai.columns:';
const MIN_WIDTH = 48;
const MAX_WIDTH = 800;

export function readWidths(key: string | undefined): Record<string, number> {
  if (!key) return {};
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(widthsPrefix + key) ?? '{}');
    if (!raw || typeof raw !== 'object') return {};
    return Object.fromEntries(Object.entries(raw).filter(([, w]) => typeof w === 'number' && w >= MIN_WIDTH && w <= MAX_WIDTH)) as Record<string, number>;
  } catch {
    return {};
  }
}

function saveWidths(key: string, widths: Record<string, number>): void {
  try {
    localStorage.setItem(widthsPrefix + key, JSON.stringify(widths));
  } catch {
    /* storage refused: the widths last this page only */
  }
}

/** The handle at a header's right edge: drag it, or focus it and press ← →, to narrow or widen the column. */
function ColumnResizer({ label, width, onWidth }: { label: string; width: () => number; onWidth: (w: number) => void }) {
  const from = useRef<{ x: number; w: number } | null>(null);
  const down = (e: PointerEvent<HTMLDivElement>) => {
    from.current = { x: e.clientX, w: width() };
    e.currentTarget.setPointerCapture(e.pointerId);
    e.preventDefault();
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    if (from.current) onWidth(from.current.w + e.clientX - from.current.x);
  };
  const up = () => {
    from.current = null;
  };
  const key = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      onWidth(width() + (e.key === 'ArrowLeft' ? -16 : 16));
    }
  };
  const now = Math.round(width());
  return (
    <div role="separator" aria-orientation="vertical" aria-label={t.resize(label)} aria-valuenow={now} aria-valuemin={MIN_WIDTH} aria-valuemax={MAX_WIDTH}
      tabIndex={0} onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={up} onKeyDown={key}
      className="absolute right-0 top-0 h-full w-2 cursor-col-resize select-none touch-none hover:bg-idpxyz-accent/40 focus:bg-idpxyz-accent/60 focus:outline-none" />
  );
}

export function DataTable<Row extends RowData>({ caption, columns, rows, csv, more, rowKey, widthsKey }: DataTableProps<Row>) {
  const [widths, setWidths] = useState<Record<string, number>>(() => readWidths(widthsKey));
  const heads = useRef<Record<string, HTMLTableCellElement | null>>({});
  const setWidth = (id: string, w: number) =>
    setWidths((prev) => {
      const next = { ...prev, [id]: Math.round(Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, w))) };
      if (widthsKey) saveWidths(widthsKey, next);
      return next;
    });
  // columns and rows must be stable between renders (useMemo in the caller), as TanStack Table v9 asks
  // the rows' density: the status bar's toggle, kept on this machine (idp-ui's DensityProvider)
  const pad = useDensity().density === 'comfortable' ? 'py-2.5' : 'py-1.5';
  // TanStack keeps each row's values until the data changes: columns that read something else too (an enumeration's names
  // come later, a record's state moved) are new columns, so their rows are read anew (V2.191's walk)
  const data = useMemo(() => [...rows], [rows, columns]); // eslint-disable-line react-hooks/exhaustive-deps
  const table = useTable({ features: tableFeaturesSorted, columns, data });
  const shown = table.getRowModel().rows;
  const exportCSV = useMemo(
    () => (csv ? () => download(csv.name, toCSV(csv.header, shown.map((r) => csv.cells(r.original)))) : undefined),
    [csv, shown],
  );
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-3 text-[13px] text-idpxyz-textMuted">
        <span aria-live="polite">{more ? t.shownOfMore(rows.length) : t.shown(rows.length)}</span>
        {exportCSV && (
          <Button variant="outline" className="text-[13px]" onClick={exportCSV} disabled={rows.length === 0}>
            <Download size={13} aria-hidden /> {t.csv}
          </Button>
        )}
      </div>
      <table className="w-full text-[14px] border-collapse">
        <caption className="sr-only">{caption}</caption>
        <thead>
          {table.getHeaderGroups().map((g) => (
            <tr key={g.id} className="border-b border-idpxyz-border">
              {g.headers.map((h) => {
                const sorted = h.column.getIsSorted();
                const id = h.column.id;
                const w = widths[id];
                const header = h.column.columnDef.header;
                return (
                  <th key={h.id} scope="col" aria-sort={sorted === 'asc' ? 'ascending' : sorted === 'desc' ? 'descending' : undefined}
                    ref={(el) => void (heads.current[id] = el)} style={w ? { width: w, minWidth: w, maxWidth: w } : undefined}
                    className={`text-left font-medium text-[13px] text-idpxyz-textMuted px-2 py-1.5 whitespace-nowrap ${widthsKey ? 'relative pr-3 overflow-hidden text-ellipsis' : ''}`}>
                    {h.column.getCanSort() ? (
                      <button type="button" onClick={h.column.getToggleSortingHandler()} className="hover:text-idpxyz-text">
                        <table.FlexRender header={h} />
                        {sorted === 'asc' ? ' ↑' : sorted === 'desc' ? ' ↓' : ''}
                      </button>
                    ) : (
                      <table.FlexRender header={h} />
                    )}
                    {widthsKey && typeof header === 'string' && header !== '' && (
                      <ColumnResizer label={header} width={() => widths[id] ?? heads.current[id]?.getBoundingClientRect().width ?? 120} onWidth={(nw) => setWidth(id, nw)} />
                    )}
                  </th>
                );
              })}
            </tr>
          ))}
        </thead>
        <tbody>
          {shown.length === 0 ? (
            <tr>
              <td colSpan={columns.length} className="px-2 py-6 text-center text-idpxyz-textMuted">{t.empty}</td>
            </tr>
          ) : (
            shown.map((row, i) => (
              <tr key={rowKey ? rowKey(row.original, i) : row.id} className="border-b border-idpxyz-border hover:bg-idpxyz-hover/50 align-top">
                {row.getAllCells().map((cell) => (
                  <td key={cell.id} className={`px-2 ${pad} text-idpxyz-text [&_button]:whitespace-nowrap ${widths[cell.column.id] ? 'break-words' : ''}`}
                    style={widths[cell.column.id] ? { maxWidth: widths[cell.column.id] } : undefined}>
                    <table.FlexRender cell={cell} />
                  </td>
                ))}
              </tr>
            ))
          )}
        </tbody>
      </table>
      {more && (
        <div>
          <Button variant="outline" className="text-[13px]" disabled={more.loading} onClick={more.load}>{t.loadMore}</Button>
        </div>
      )}
    </div>
  );
}
