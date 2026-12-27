import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { Notice } from '../../components/DetailPage';
import { ProblemView } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { enc, link, refreshPrivacy } from './shared';

// The orders whose contacts were kept as long as they had to be (验收标准_阶段11_界面.md 二十七 9): COM lists them by its clock;
// a person erases one after another, and nothing brings the contacts back.

const d = zhCN.privacy.due;
type Due = components['schemas']['com.DueOrders'];
type DueOrder = NonNullable<Due['orders']>[number];
const LISTED = 200;

export function DueContacts() {
  const qc = useQueryClient();
  const allowed = useCan();
  const q = useQuery({ queryKey: ['personal-data', 'due'], queryFn: async ({ signal }) => (await getJSON<Due>(`/v1/order-contact-erasures?limit=${LISTED}`, signal)).data });
  const [erasing, setErasing] = useState('');
  const [notice, setNotice] = useState('');
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.data === undefined) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const rows = q.data.orders ?? [];
  return (
    <>
      <Notice>{notice}</Notice>
      <p className="mb-3 text-[13px] text-idpxyz-textMuted">{d.note}</p>
      {rows.length >= LISTED && <p role="status" className="mb-2">{d.cut(LISTED)}</p>}
      {rows.length === 0 ? <p>{d.none}</p> : (
        <DataTable<DueOrder> caption={zhCN.privacy.tabs.due} rows={rows} rowKey={(o) => o.order_id ?? ''}
          columns={[
            { id: 'order', header: d.cols.order, accessorFn: (o) => o.order_id ?? '', cell: (c) => (allowed('com:Read') ? <Link to="/orders/$id" params={{ id: c.row.original.order_id ?? '' }} className={link}>{c.row.original.order_id}</Link> : c.row.original.order_id) },
            { id: 'until', header: d.cols.until, accessorFn: (o) => o.retained_until ?? '', cell: (c) => <DateTime at={c.row.original.retained_until} /> },
            { id: 'ops', header: d.cols.ops, enableSorting: false, accessorFn: () => '', cell: (c) => <Button variant="outline" className="text-[13px]" aria-label={d.eraseOf(c.row.original.order_id ?? '')} onClick={() => { setNotice(''); setErasing(c.row.original.order_id ?? ''); }}>{d.erase}</Button> },
          ]} />
      )}
      {erasing && <EraseOrderContacts orderId={erasing} onClose={() => setErasing('')} onDone={() => { setNotice(d.done(erasing)); setErasing(''); refreshPrivacy(qc); void qc.invalidateQueries({ queryKey: ['order', erasing] }); qc.removeQueries({ queryKey: ['order-contacts', erasing] }); }} />}
    </>
  );
}

export function EraseOrderContacts({ orderId, onClose, onDone }: { orderId: string; onClose: () => void; onDone: () => void }) {
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={d.eraseOf(orderId)} description={d.eraseNote} path={`/v1/orders/${enc(orderId)}/erase-contacts`} submitLabel={d.erase} body={() => ({})} onDone={onDone}>
      {null}
    </CommandDialog>
  );
}
