import { Fragment, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { Outlet, useNavigate, useRouter, useRouterState } from '@tanstack/react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ActivityBar,
  CommandPalette,
  EditorGroup,
  Sidebar,
  StatusBar,
  TitleBar,
  useResize,
  type ActivityBarItem,
  type CommandPaletteAction,
  type NavigationSection,
  type Tab,
} from '@idpxyz/ui-workspace';
import {
  BadgeCheck,
  ClipboardList,
  Database,
  FileText,
  LayoutDashboard,
  Plane,
  Route,
  Settings,
  Ship,
  Wallet,
  Warehouse,
} from 'lucide-react';
import { LoadingState } from '@idpxyz/ui-primitives';
import { enumerationsQuery, meQuery, nameOf, toDosQuery } from '../api/queries';
import { peopleQuery } from '../api/people';
import { legalEntitiesQuery, setLegalEntity, useLegalEntity, verifiedOf } from '../api/entity';
import { can } from '../api/permissions';
import { serverOffsetMs } from '../api/clock';
import { recentCalls, subscribeCalls } from '../api/calls';
import { ProblemView } from '../components/ProblemView';
import { uiConfigQuery } from '../auth/config';
import { oidcSignOut } from '../auth/oidc';
import { getSession } from '../auth/session';
import { zhCN } from '../i18n/zh-CN';
import { isPartial, rolesFor } from '../pages/todos/model';
import { visibleMenu } from './menu';
import { HOME, builtItemOf, closeTab, initialTabs, movedTab, onStayed, tabIdOf, withTab } from './tabs';

// The shell (验收标准_阶段11_界面.md 十 6–9): idp-ui's workbench (title bar, activity bar, side bar, work tabs, status
// bar, command palette) with CargoPai's menu, as /v1/me allows.

type Icon = React.ComponentType<{ size?: number | string; strokeWidth?: number | string; className?: string }>;

const icons: Record<string, Icon> = {
  work: LayoutDashboard, master: Database, orders: ClipboardList, air: Plane, sea: Ship, warehouse: Warehouse,
  documents: FileText, tracking: Route, finance: Wallet, compliance: BadgeCheck, settings: Settings,
};

/** The page itself, where 跳到正文 leads. */
const MAIN = 'main-content';

export function Shell() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const location = useRouterState({ select: (s) => s.location });
  const active = tabIdOf(location.pathname, location.href);
  const lastHome = useRef<string>(HOME);
  if (active === HOME) lastHome.current = location.href;

  const me = useQuery(meQuery);
  const enums = useQuery(enumerationsQuery);
  const cfg = useQuery(uiConfigQuery);
  // after /v1/me, which records the person who signed in: they are among the people read here (V2.199)
  const people = useQuery({ ...peopleQuery, enabled: me.isSuccess });
  const firstRole = rolesFor(me.data)[0] ?? '';
  const todos = useQuery({ ...toDosQuery(firstRole), enabled: me.isSuccess });
  const blocking = (todos.data?.items ?? []).filter((t) => t.blocking).length;
  // a list that could not be read whole gives no exact count: no badge number, the alert bell a dot (十之三 M4)
  const partial = isPartial(todos.data);

  const groups = useMemo(
    () => visibleMenu({ permissions: me.data?.permissions ?? [], namedActions: me.data?.named_actions ?? [] }),
    [me.data],
  );
  // the current legal entity (十二 4): among the verified ones, for whoever reads ORG; a kept one no longer verified goes
  const readsEntities = can({ permissions: me.data?.permissions ?? [], namedActions: me.data?.named_actions ?? [] }, 'org:Read');
  const entities = useQuery({ ...legalEntitiesQuery, enabled: me.isSuccess && readsEntities });
  const entity = useLegalEntity();
  const verified = verifiedOf(entities.data?.data.items);
  useEffect(() => {
    if (entities.isSuccess && entity && !verified.some((e) => e.legal_entity_id === entity)) setLegalEntity('');
  }, [entities.isSuccess, entity, verified]);
  const [activity, setActivity] = useState('work');
  const [sidebarVisible, setSidebarVisible] = useState(true);
  const [rightVisible, setRightVisible] = useState(false);
  const [bottomVisible, setBottomVisible] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [tabs, setTabs] = useState<Tab[]>(initialTabs);
  const closed = useRef<string[]>([]);
  const sidebar = useResize({ direction: 'horizontal', initialSize: 232, minSize: 170, maxSize: 420 });
  const bottom = useResize({ direction: 'vertical', initialSize: 180, minSize: 80, maxSize: 420, reverse: true });

  // the shown tab being closed, and the page shown instead: it goes when its page is left, as the page may hold it back
  // (unsaved changes; V2.192's review, L2)
  const leaving = useRef<{ id: string; to: string } | null>(null);
  const router = useRouter();
  const shown = useRef(active);
  const replaced = useRef(false);
  useEffect(() => router.history.subscribe((e: { action: { type: string } }) => { replaced.current = e.action.type === 'REPLACE'; }), [router]);
  // before the screen is drawn, and the page's own tab among those shown meanwhile: for a rendering without it the
  // workbench would take the page down and build it anew, with what was typed in it lost (V2.199)
  useLayoutEffect(() => {
    const gone = leaving.current?.to === active ? leaving.current.id : '';
    const was = replaced.current ? shown.current : active;
    leaving.current = null;
    shown.current = active;
    setTabs((ts) => withTab(movedTab(ts.filter((t) => t.id !== gone), was, active), active));
  }, [active]);
  // A page opened anew starts anew, also when the same page was shown at another address: its filters and its tab are the new
  // address's (V2.199's review, M5). Another query in the same place of the history (a tab or a filter chosen on the page)
  // keeps the page. The address is that of the page shown, which follows the location's.
  const address = useRouterState({ select: (s) => { const leaf = s.matches.at(-1); return `${leaf?.pathname ?? ''}${JSON.stringify(leaf?.search ?? {})}`; } });
  const place = useRouterState({ select: (s) => s.location.state.__TSR_index });
  const [visit, setVisit] = useState({ address, place, no: 0 });
  // another place whose address is the one shown (gone back to, say) is where the page is now; a navigation under way is not
  // there yet (the recheck's N4)
  const here = useRouterState({ select: (s) => `${s.location.pathname}${JSON.stringify(s.location.search)}` });
  if (visit.address !== address) setVisit({ address, place, no: visit.place === place ? visit.no : visit.no + 1 });
  else if (visit.place !== place && here === address) setVisit({ ...visit, place });
  const shownTabs = tabs.some((t) => t.id === active) ? tabs : withTab(tabs, active);
  useEffect(() => onStayed(() => { leaving.current = null; }), []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setPaletteOpen(true);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const go = useCallback((href: string) => void navigate({ href: href === HOME ? lastHome.current : href }), [navigate]);
  const openItem = useCallback(
    (id: string) => {
      for (const g of groups) {
        const it = g.items.find((i) => i.id === id);
        if (it) return go(it.to);
      }
    },
    [groups, go],
  );
  const close = (id: string) => {
    const r = closeTab(tabs, id, active);
    if (id !== HOME) closed.current = [id, ...closed.current].slice(0, 20);
    if (r.show === active) return setTabs(r.tabs);
    leaving.current = { id, to: r.show };
    go(r.show);
  };
  const keep = (keepIds: (t: Tab, i: number) => boolean, show?: string) => {
    const kept = tabs.filter((t, i) => t.id === HOME || keepIds(t, i));
    const leaves = !!show && show !== active && !kept.some((t) => t.id === active);
    setTabs(leaves ? tabs.filter((t) => t.id === active || kept.includes(t)) : kept);
    if (leaves) leaving.current = { id: active, to: show };
    if (show) go(show);
  };
  const signOut = async () => {
    const away = await oidcSignOut(cfg.data?.oidc ?? null);
    if (!away) void navigate({ to: '/login', replace: true });
  };

  const roles = (me.data?.roles ?? []).map((r) => nameOf(enums.data, 'role', r)).join(zhCN.sep);
  const userLabel = me.data ? `${me.data.name || me.data.actor_id} · ${roles || '—'}` : '…';
  const activeGroup = groups.find((g) => g.id === activity) ?? groups[0];
  const sections: NavigationSection[] = activeGroup
    ? [{
        title: activeGroup.label,
        items: activeGroup.items.map((i) => ({
          id: i.id,
          label: i.label,
          icon: activeGroup.icon,
          badge: i.id === 'todos' && todos.data && !partial ? todos.data.items?.length ?? 0 : undefined,
        })),
      }]
    : [];
  const activeItem = location.pathname === '/' ? 'todos' : builtItemOf(location.pathname, location.searchStr);
  const topItems: ActivityBarItem[] = groups.map((g) => ({ id: g.id, icon: icons[g.icon] ?? LayoutDashboard, label: g.label }));
  const actions: CommandPaletteAction[] = [
    ...groups.flatMap((g) =>
      g.items.map((i) => ({
        id: `nav:${i.id}`,
        label: `${g.label} › ${i.label}`,
        group: 'navigation' as const,
        keywords: [i.label, g.label, i.id],
        run: () => openItem(i.id),
      })),
    ),
    { id: 'act:refresh', label: zhCN.shell.palette.refreshToDos, group: 'actions', keywords: ['refresh', zhCN.todos.refresh], run: () => void queryClient.invalidateQueries({ queryKey: ['to-dos'] }) },
    { id: 'act:signout', label: zhCN.shell.signOut, group: 'actions', keywords: ['logout', zhCN.shell.signOut], run: () => void signOut() },
  ];

  return (
    <div className="h-screen w-screen flex flex-col overflow-hidden bg-idpxyz-bg">
      {/* seen once it has the focus: past the menus and the tabs, to the page itself */}
      <a href={`#${MAIN}`} onClick={(e) => { e.preventDefault(); document.getElementById(MAIN)?.focus(); }}
        className="sr-only focus:not-sr-only focus:absolute focus:left-2 focus:top-2 focus:z-50 focus:rounded focus:border focus:border-idpxyz-accent focus:bg-idpxyz-editor focus:px-3 focus:py-2 focus:text-[14px] focus:text-idpxyz-textBright">
        {zhCN.shell.toMain}
      </a>
      <TitleBar
        brand={<img src="/logo-symbol.svg" alt="CargoPai" width={24} height={16} className="w-6 h-auto" />}
        mainMenuItems={[]}
        scopeFilters={readsEntities && verified.length > 0
          ? [{
              key: 'legal-entity',
              label: zhCN.entity.all,
              ariaLabel: zhCN.entity.current,
              options: verified.map((e) => ({ id: e.legal_entity_id ?? '', label: zhCN.withNote(e.registered_name ?? '', e.legal_entity_id ?? '') })),
              value: entity || null,
              onChange: (v) => setLegalEntity(v ?? ''),
            }]
          : []}
        rightSidebarVisible={rightVisible}
        onToggleRightSidebar={() => setRightVisible((v) => !v)}
        bottomPanelVisible={bottomVisible}
        onToggleBottomPanel={() => setBottomVisible((v) => !v)}
        onOpenCommandPalette={() => setPaletteOpen(true)}
        onAlertsClick={() => go('/?blocking=1')}
        alertsCount={partial ? undefined : blocking}
        userLabel={userLabel}
        userMenuItems={[{ id: 'signout', label: zhCN.shell.signOut, danger: true }]}
        onUserMenuSelect={(id) => id === 'signout' && void signOut()}
      />
      <div className="flex flex-1 overflow-hidden">
        <ActivityBar
          activeItem={activity}
          topItems={topItems}
          bottomItems={[]}
          showThemeToggle={false}
          onItemClick={(id) => {
            if (id === activity) setSidebarVisible((v) => !v);
            else {
              setActivity(id);
              setSidebarVisible(true);
            }
          }}
        />
        {sidebarVisible && (
          <>
            <Sidebar width={sidebar.size} onFileClick={openItem} activeFile={activeItem} navigationSections={sections} iconMap={icons} />
            <div className="resize-handle-h" onMouseDown={sidebar.handleMouseDown} />
          </>
        )}
        <div className="flex-1 flex flex-col overflow-hidden min-w-0 min-h-0">
          <div className="flex-1 flex flex-col overflow-hidden min-h-0">
            <EditorGroup
              group={{ id: 'main', tabs: shownTabs, activeTab: active }}
              isActive
              showSplitButtons={false}
              onActivate={() => {}}
              onTabClick={go}
              onTabClose={close}
              onTabPin={(id) => setTabs((ts) => ts.map((t) => (t.id === id && id !== HOME ? { ...t, pinned: !t.pinned } : t)))}
              onCloseOthers={(id) => keep((t) => t.id === id || !!t.pinned, id)}
              onCloseToRight={(id) => keep((t, i) => i <= tabs.findIndex((x) => x.id === id) || !!t.pinned, tabs.some((t, i) => t.id === active && i > tabs.findIndex((x) => x.id === id)) ? id : undefined)}
              onCloseAll={() => keep((t) => !!t.pinned, HOME)}
              onReopenClosed={() => {
                const id = closed.current.shift();
                if (id) go(id);
              }}
              onTabReorder={(from, to) =>
                setTabs((ts) => {
                  if (from === 0 || to === 0) return ts; // the home tab stays first
                  const next = [...ts];
                  const [moved] = next.splice(from, 1);
                  if (moved) next.splice(to, 0, moved);
                  return next;
                })
              }
              onSplitRight={() => {}}
              onSplitDown={() => {}}
              renderContent={() => (
                <main id={MAIN} tabIndex={-1} aria-label={zhCN.shell.main} className="flex-1 min-h-0 flex flex-col overflow-hidden outline-none">
                  {/* what a person may do is known first: a page would say that they may not (V2.196, and its recheck, N4);
                      then the people's names, or that they could not be read: a page would show ids (V2.199). The first answer
                      only: a read that failed is pending again at the next one, and the page stays (its review, M1) */}
                  {me.data && people.isFetched ? <Fragment key={visit.no}><Outlet /></Fragment>
                    : me.data || me.isPending ? <LoadingState title={zhCN.states.loading} />
                    : <div className="p-4"><ProblemView error={me.error} onRetry={() => void me.refetch()} /></div>}
                </main>
              )}
            />
          </div>
          {bottomVisible && (
            <>
              <div className="resize-handle-v shrink-0" onMouseDown={bottom.handleMouseDown} />
              <CallsPanel height={bottom.size} />
            </>
          )}
        </div>
        {rightVisible && <SessionPanel apiVersion={cfg.data?.api_version ?? ''} />}
      </div>
      <StatusBar
        leftSlot={
          <span className="text-[12px] px-2">{me.data ? zhCN.shell.tenant(me.data.tenant_id ?? '') : ''}</span>
        }
        rightSlot={<ConnectionState failing={todos.isError || me.isError} />}
      />
      <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} actions={actions} />
    </div>
  );
}

function ConnectionState({ failing }: { failing: boolean }) {
  const online = useSyncExternalStore(
    (fn) => {
      window.addEventListener('online', fn);
      window.addEventListener('offline', fn);
      return () => {
        window.removeEventListener('online', fn);
        window.removeEventListener('offline', fn);
      };
    },
    () => navigator.onLine,
  );
  const skew = Math.round(serverOffsetMs() / 1000);
  return (
    <span className="text-[12px] px-2 flex items-center gap-3">
      {Math.abs(skew) > 60 && <span title={zhCN.shell.clockSkew(skew)}>{zhCN.shell.clockSkew(skew)}</span>}
      <span>{!online ? zhCN.shell.offline : failing ? zhCN.shell.failing : zhCN.shell.online}</span>
    </span>
  );
}

function CallsPanel({ height }: { height: number }) {
  const calls = useSyncExternalStore(subscribeCalls, recentCalls);
  return (
    <section aria-label={zhCN.shell.callsTitle} className="shrink-0 flex flex-col border-t border-idpxyz-border bg-idpxyz-editor overflow-hidden" style={{ height }}>
      <h2 className="h-8 px-3 flex items-center border-b border-idpxyz-border text-[12px] text-idpxyz-textMuted shrink-0">{zhCN.shell.callsTitle}</h2>
      <div className="flex-1 min-h-0 overflow-auto">
        <table className="w-full text-[12px] font-mono">
          <thead className="sr-only">
            <tr><th>{zhCN.shell.calls.time}</th><th>{zhCN.shell.calls.method}</th><th>{zhCN.shell.calls.path}</th><th>{zhCN.shell.calls.status}</th><th>{zhCN.shell.calls.ms}</th><th>{zhCN.states.correlation}</th></tr>
          </thead>
          <tbody>
            {calls.map((c, i) => (
              <tr key={`${c.at}-${i}`} className="border-b border-idpxyz-border/50">
                <td className="px-2 py-0.5 text-idpxyz-textMuted whitespace-nowrap">{new Date(c.at).toLocaleTimeString('zh-CN', { hour12: false })}</td>
                <td className="px-2 py-0.5">{c.method}</td>
                <td className="px-2 py-0.5 break-all">{c.path}</td>
                <td className={`px-2 py-0.5 ${c.status >= 400 || c.status === 0 ? 'text-red-800' : 'text-idpxyz-text'}`}>{c.status || '—'}</td>
                <td className="px-2 py-0.5 text-idpxyz-textMuted">{c.ms} ms</td>
                <td className="px-2 py-0.5 text-idpxyz-textMuted">{c.correlationId ?? ''}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

function SessionPanel({ apiVersion }: { apiVersion: string }) {
  const me = useQuery(meQuery);
  const s = getSession();
  const k = zhCN.shell.session;
  const rows: Array<[string, string]> = me.data
    ? [
        [k.tenant, me.data.tenant_id ?? ''],
        [k.actor, me.data.actor_id ?? ''],
        [k.name, me.data.name ?? ''],
        [k.roles, (me.data.roles ?? []).join(zhCN.sep)],
        [k.permissions, k.permissionCount(me.data.permissions?.length ?? 0)],
        [k.expires, s ? new Date(s.expiresAt).toLocaleString('zh-CN', { hour12: false }) : ''],
        [k.kind, s?.kind === 'dev' ? zhCN.shell.devSession : zhCN.shell.oidcSession],
        [k.apiVersion, apiVersion],
      ]
    : [];
  return (
    <aside aria-label={zhCN.shell.signedInAs} className="w-[280px] shrink-0 flex flex-col border-l border-idpxyz-border bg-idpxyz-sidebar overflow-auto">
      <h2 className="h-8 px-3 flex items-center border-b border-idpxyz-border text-[12px] text-idpxyz-textMuted shrink-0">{zhCN.shell.signedInAs}</h2>
      <dl className="p-3 grid grid-cols-[80px_1fr] gap-x-2 gap-y-1.5 text-[13px]">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-idpxyz-textMuted">{k}</dt>
            <dd className="text-idpxyz-text break-all">{v}</dd>
          </div>
        ))}
      </dl>
    </aside>
  );
}
