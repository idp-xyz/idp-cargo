import type { ReactNode } from 'react';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { zhCN } from '../../i18n/zh-CN';
import { FilterSelect, useEntityFilter } from '../../components/Lists';

// A page of one legal entity in tabs (验收标准_阶段11_界面.md 二十五): the month end and the finance settings are a legal
// entity's, so that it is chosen once for every tab. The legal entity and the tab are in the address.

export interface EntityTab { id: string; label: string; content: (entity: string) => ReactNode; /** what it shows is not one legal entity's */ whole?: boolean }

export function EntityPage({ title, to, tabs }: { title: string; to: string; tabs: EntityTab[] }) {
  const search = useSearch({ strict: false }) as { entity?: string; tab?: string };
  const navigate = useNavigate();
  const picked = useEntityFilter(search.entity);
  // one legal entity needs no choosing
  const entity = picked.value || (picked.options.length === 1 ? picked.options[0]!.value : '');
  const current = tabs.find((t) => t.id === search.tab) ?? tabs[0];
  const go = (patch: { entity?: string; tab?: string }) => void navigate({ to, search: { ...search, ...patch } as Record<string, unknown>, replace: true });
  if (!current) return null;
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 pt-3 pb-2 border-b border-idpxyz-border flex flex-col gap-1">
        <div className="flex flex-wrap items-end gap-3">
          <h1 className="text-[18px] font-medium text-idpxyz-textBright mr-4">{title}</h1>
          <FilterSelect label={zhCN.lists.legalEntity} value={entity} options={picked.options} any="" onChange={(v) => go({ entity: v || 'ALL' })} />
        </div>
        <div role="tablist" aria-label={title} className="flex flex-wrap gap-1 mt-2">
          {tabs.map((t) => (
            <button key={t.id} type="button" role="tab" id={`tab-${t.id}`} aria-selected={t.id === current.id} aria-controls={`panel-${t.id}`} onClick={() => go({ tab: t.id })}
              className={`h-9 px-3 text-[14px] border-b-2 ${t.id === current.id ? 'border-idpxyz-accent text-idpxyz-textBright' : 'border-transparent text-idpxyz-textMuted hover:text-idpxyz-text'}`}>{t.label}</button>
          ))}
        </div>
      </header>
      <section role="tabpanel" id={`panel-${current.id}`} aria-labelledby={`tab-${current.id}`} className="flex-1 min-h-0 overflow-auto p-4 text-[14px]">
        {/* another legal entity is another content: nothing typed or opened for one is sent for the next */}
        {current.whole ? current.content(entity) : entity ? <div key={entity}>{current.content(entity)}</div> : <p role="status">{zhCN.monthEnd.chooseEntity}</p>}
      </section>
    </div>
  );
}
