import { useQuery, type QueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { Section } from '../../components/DetailPage';
import { ProblemView } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';
import { EntityPage } from '../finance/entity-page';
import { Exceptions, PlainValue, Rules, valueTitle, type Item, type SettingsSet } from './rules';

// SEA's settings (验收标准_阶段11_界面.md 二十六 6): who may release a container whose carrier report contradicts SEA's
// records, for the company or a legal entity; a change's effect on the containers held now; and the exceptions, with what a
// single administrator approved for themselves, reviewed one by one.

const s = zhCN.settings.sea;
type Impact = components['schemas']['sea.SeaSettingsChangeImpact'];
type Conflict = components['schemas']['sea.SeaImpactConflict'];
const link = 'text-idpxyz-accent underline';

const reads = ['sea:Read', 'sea:ConfigureSettings', 'sea:ApproveSettings'];

/** What a change would do if it took effect now: the legal entities whose rule differs, and who could release each
 * container held now. A record is a link for whom its page is. */
function ImpactOf({ id, items }: { id: string; items: readonly Item[] }) {
  const allowed = useCan();
  const q = useQuery({ queryKey: ['sea-settings', 'impact', id], queryFn: async ({ signal }) => (await getJSON<Impact>(`/v1/sea-settings-changes/${encodeURIComponent(id)}/impact`, signal)).data });
  if (q.isPending) return <p role="status">{zhCN.states.loading}</p>;
  if (!q.data) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const t = s.impact;
  const entities = q.data.entities ?? [];
  const who = (v?: string) => t.who[v ?? ''] ?? v ?? '';
  return (
    <div className="flex flex-col gap-2">
      <p>{t.takes}<DateTime at={q.data.takes_effect} /></p>
      {entities.length === 0 && <p>{t.none}</p>}
      {entities.map((e) => (
        <Section key={e.legal_entity_id} title={t.conflicts(e.legal_entity_id ?? '')}>
          <p>{valueTitle(items, 'sea.S1', e.from)} → {valueTitle(items, 'sea.S1', e.to)}</p>
          {(e.conflicts ?? []).length === 0 ? <p>{t.noConflicts}</p> : (
            <DataTable<Conflict> caption={t.conflicts(e.legal_entity_id ?? '')} rows={e.conflicts ?? []} rowKey={(c) => `${c.visit_id}/${c.fact_no}`}
              columns={[
                { id: 'movement', header: t.cols.movement, accessorFn: (c) => c.movement_id ?? '', cell: (c) => (allowed('sea:Read') ? <Link to="/ocean-movements/$id" params={{ id: c.row.original.movement_id ?? '' }} className={link}>{c.row.original.movement_id}</Link> : c.row.original.movement_id) },
                { id: 'container', header: t.cols.container, accessorFn: (c) => c.container_number ?? '', cell: (c) => (allowed('sea:Read') ? <Link to="/container-visits/$id" params={{ id: c.row.original.visit_id ?? '' }} className={link}>{c.row.original.container_number}</Link> : c.row.original.container_number) },
                { id: 'fact', header: t.cols.fact, accessorFn: (c) => t.fact(c.fact_no ?? 0) },
                { id: 'now', header: t.cols.now, accessorFn: (c) => who(c.release_before) },
                { id: 'after', header: t.cols.after, accessorFn: (c) => who(c.release_after) },
              ]} />
          )}
        </Section>
      ))}
    </div>
  );
}

export const seaRules: SettingsSet = {
  id: 'sea-settings', widths: 'sea-rule', base: '/v1/sea-settings', module: 'sea', prefix: 'SS', scoped: true, selfApproval: true, about: s.about,
  Value: PlainValue,
  useFigures: () => ({ figureOf: () => ({}) }),
  impact: { sees: (allowed) => reads.some(allowed), Of: ImpactOf },
  refresh: (qc: QueryClient) => { for (const key of ['sea-settings', 'to-dos']) void qc.invalidateQueries({ queryKey: [key] }); },
};

export function SeaSettingsPage() {
  const allowed = useCan();
  const tabs = [
    ...(reads.some(allowed) ? [{ id: 'rules', label: s.tabs.rules, whole: true, content: (e: string) => <Rules key={e} set={seaRules} entity={e} /> }] : []),
    ...(allowed('sea:ApproveSettings') || allowed('sea:ReviewSettingsExceptions') ? [{ id: 'exceptions', label: s.tabs.exceptions, whole: true, content: () => <Exceptions set={seaRules} /> }] : []),
  ];
  if (tabs.length === 0) return <p role="status" className="p-4">{zhCN.errors.FORBIDDEN}</p>;
  return <EntityPage title={s.title} to="/sea-settings" tabs={tabs} />;
}
