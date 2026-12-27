import { useState, type ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import { zhCN } from '../i18n/zh-CN';

// A record's page (验收标准_阶段11_界面.md 五 对象详情, 十一 10): a header with the way back, the title, the status
// and the operations; tabs below, the first open; the history and evidence in their own tab.

export interface DetailTab {
  id: string;
  label: string;
  content: () => ReactNode;
}

export function DetailPage(props: { /** none: a page of the menu itself, with tabs (V2.196) */ back?: { to: string; label: string }; title: ReactNode; subtitle?: ReactNode; status?: ReactNode; actions?: ReactNode; tabs: DetailTab[]; initialTab?: string;
  /** The tab held by the page (its address), and how a click changes it: a link to a tab then opens it (V2.182's recheck, N4). */
  tab?: string; onTab?: (id: string) => void }) {
  const [own, setOwn] = useState(props.initialTab && props.tabs.some((t) => t.id === props.initialTab) ? props.initialTab : props.tabs[0]?.id);
  const tab = props.onTab ? props.tab : own;
  const setTab = props.onTab ?? setOwn;
  const current = props.tabs.find((t) => t.id === tab) ?? props.tabs[0];
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 pt-3 pb-2 border-b border-idpxyz-border flex flex-col gap-1">
        {props.back && (
          <nav aria-label={zhCN.detail.back} className="text-[13px]">
            <Link to={props.back.to} className="text-idpxyz-accent underline">{props.back.label}</Link>
          </nav>
        )}
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-[18px] font-medium text-idpxyz-textBright">{props.title}</h1>
          {props.status}
          <div className="ml-auto flex flex-wrap gap-2">{props.actions}</div>
        </div>
        {props.subtitle && <p className="text-[14px] text-idpxyz-textMuted">{props.subtitle}</p>}
        <div role="tablist" aria-label={typeof props.title === 'string' ? props.title : undefined} className="flex gap-1 mt-2">
          {props.tabs.map((t) => (
            <button key={t.id} type="button" role="tab" id={`tab-${t.id}`} aria-selected={t.id === current?.id} aria-controls={`panel-${t.id}`}
              onClick={() => setTab(t.id)}
              className={`h-9 px-3 text-[14px] border-b-2 ${t.id === current?.id ? 'border-idpxyz-accent text-idpxyz-textBright' : 'border-transparent text-idpxyz-textMuted hover:text-idpxyz-text'}`}>
              {t.label}
            </button>
          ))}
        </div>
      </header>
      {current && (
        <section role="tabpanel" id={`panel-${current.id}`} aria-labelledby={`tab-${current.id}`} className="flex-1 min-h-0 overflow-auto p-4 text-[14px]">
          {current.content()}
        </section>
      )}
    </div>
  );
}

/** A two-column list of labelled values. */
export function Facts({ rows }: { rows: Array<[label: string, value: ReactNode]> }) {
  return (
    <dl className="grid grid-cols-[140px_1fr] gap-x-4 gap-y-2 text-[14px] max-w-3xl">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-idpxyz-textMuted">{k}</dt>
          <dd className="text-idpxyz-text break-all">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

/** A section of a page with its heading and its operations. */
export function Section({ title, actions, children }: { title: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2 mb-6" aria-label={title}>
      <div className="flex items-center gap-3">
        <h2 className="text-[16px] font-medium text-idpxyz-textBright">{title}</h2>
        <div className="flex gap-2">{actions}</div>
      </div>
      {children}
    </section>
  );
}

/** What a page says once something is done. */
export function Notice({ children }: { children?: ReactNode }) {
  return children ? <p role="status" className="mb-4 rounded border border-idpxyz-border px-3 py-2">{children}</p> : null;
}

/** What a dialog says of a record somebody else decided meanwhile. */
export function Already({ text }: { text?: string }) {
  return text ? <p role="status" className="text-amber-900">{text}</p> : null;
}
