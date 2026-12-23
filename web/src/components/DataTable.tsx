import { useMemo } from 'react';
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

// The UI's lists (验收标准_阶段11_界面.md 四 7, 19; 十一 4): TanStack Table, headless, with the UI's own markup at the
// body size (14px); sortable columns, a CSV of what is shown, the count shown, and "加载更多" when the API has a next page.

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
}

export function DataTable<Row extends RowData>({ caption, columns, rows, csv, more, rowKey }: DataTableProps<Row>) {
  // columns and rows must be stable between renders (useMemo in the caller), as TanStack Table v9 asks
  // the rows' density: the status bar's toggle, kept on this machine (idp-ui's DensityProvider)
  const pad = useDensity().density === 'comfortable' ? 'py-2.5' : 'py-1.5';
  const table = useTable({ features: tableFeaturesSorted, columns, data: rows });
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
          {shown.length === 0 ? (
            <tr>
              <td colSpan={columns.length} className="px-2 py-6 text-center text-idpxyz-textMuted">{t.empty}</td>
            </tr>
          ) : (
            shown.map((row, i) => (
              <tr key={rowKey ? rowKey(row.original, i) : row.id} className="border-b border-idpxyz-border hover:bg-idpxyz-hover/50 align-top">
                {row.getAllCells().map((cell) => (
                  <td key={cell.id} className={`px-2 ${pad} text-idpxyz-text`}>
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
