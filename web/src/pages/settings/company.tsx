import type { ReactNode } from 'react';
import type { QueryClient } from '@tanstack/react-query';
import { useCan } from '../../api/grants';
import { zhCN } from '../../i18n/zh-CN';
import { ParamField, useParams } from './figures';
import { PlainValue, Rules, type Item, type SettingsSet } from './rules';

// PHY's and EVT's settings (验收标准_阶段11_界面.md 二十六 7, 8), set for the company only: the tolerances of the weighing
// checks, and the times of the time checks and the handling limits, which nobody presets.

const s = zhCN.settings;
const refreshOf = (id: string) => (qc: QueryClient) => { for (const key of [id, 'to-dos']) void qc.invalidateQueries({ queryKey: [key] }); };

export const phyRules: SettingsSet = {
  id: 'phy-settings', widths: 'phy-rule', base: '/v1/phy-settings', module: 'phy', prefix: 'PS', scoped: false, selfApproval: false, about: s.phy.about,
  Value: PlainValue, Figure: ParamField, useFigures: useParams, refresh: refreshOf('phy-settings'),
};

/** EVT's items by what they time; an item no group names is told with the others, never left out. */
export function evtGroups(items: readonly Item[]): { title: string; note?: string; items: Item[] }[] {
  const g = s.evt.groups;
  const of = (i: Item) => (/^evt\.Lead/.test(i.key ?? '') ? 'lead' : /^evt\.Overdue/.test(i.key ?? '') ? 'overdue' : /^evt\.Limit/.test(i.key ?? '') ? 'limit' : 'other');
  return (['lead', 'overdue', 'limit', 'other'] as const).map((id) => ({ ...g[id], items: items.filter((i) => of(i) === id) })).filter((x) => x.items.length > 0);
}

export const evtRules: SettingsSet = {
  id: 'evt-settings', widths: 'evt-rule', base: '/v1/evt-settings', module: 'evt', prefix: 'ES', scoped: false, selfApproval: false, about: s.evt.about,
  texts: { note: s.evt.note, fromDefault: s.evt.fromDefault, noChanges: s.evt.noChanges },
  Value: PlainValue, Figure: ParamField, useFigures: useParams, groups: evtGroups, refresh: refreshOf('evt-settings'),
};

function Page({ title, perm, children }: { title: string; perm: string; children: ReactNode }) {
  const allowed = useCan();
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 py-3 border-b border-idpxyz-border"><h1 className="text-[18px] font-medium text-idpxyz-textBright">{title}</h1></header>
      <div className="flex-1 min-h-0 overflow-auto p-4 text-[14px]">{allowed(perm) ? children : <p role="status">{zhCN.errors.FORBIDDEN}</p>}</div>
    </div>
  );
}

export const PhySettingsPage = () => <Page title={s.phy.title} perm="phy:Read"><Rules set={phyRules} /></Page>;
export const EvtSettingsPage = () => <Page title={s.evt.title} perm="evt:Read"><Rules set={evtRules} /></Page>;
