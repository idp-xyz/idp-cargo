import type { Tab } from '@idpxyz/ui-workspace';
import { findItem } from './menu';
import { zhCN } from '../i18n/zh-CN';
import { areaOf } from '../api/where';

// The work tabs (验收标准_阶段11_界面.md 十 6): each open page is a tab whose id is its address; 我的待办 ("/", with
// whatever filters) is the home tab, first and never closed.

export const HOME = '/';

/** The built pages by their path, with their menu item. */
export const builtPages: ReadonlyArray<readonly [prefix: string, item: string]> = [
  ['/parties', 'parties'],
  ['/legal-entities', 'legal-entities'],
  ['/charge-codes', 'charge-codes'],
  ['/uld-specs', 'uld-types'],
  ['/rate-cards', 'rates'],
  ['/quotes', 'quotes'],
  ['/orders', 'orders'],
  ['/shipments', 'shipments'],
  ['/consolidations', 'consolidation-workbench'],
  ['/bookings', 'air-bookings'],
  ['/cut-offs', 'air-bookings'],
  ['/air-movements', 'hawb-series'],
  ['/hawb-series', 'hawb-series'],
  ['/ocean-movements', 'hbl-series'],
  ['/hbl-series', 'hbl-series'],
  ['/container-visits', 'containers'],
  ['/receiving', 'receipt'],
  ['/cargo-lots', 'receipt'],
  ['/loading', 'loading'],
  ['/load-executions', 'loading'],
  ['/documents', 'documents'],
  ['/dispatches', 'documents'],
  ['/issuance-authorities', 'issuance-authorities'],
  ['/milestones', 'milestones'],
  ['/carrier-reports', 'carrier-reports'],
  ['/exceptions', 'exception-cases'],
  ['/exception-cases', 'exception-cases'],
  ['/operations', 'operations'],
  ['/jobs', 'jobs'],
  ['/receivables', 'receivables'],
  ['/debtor-invoices', 'receivables'],
  ['/fapiao', 'fapiao'],
  ['/payables', 'payables'],
  ['/creditor-invoices', 'payables'],
  ['/credit', 'credit'],
  ['/receipts', 'receipts'],
  ['/payments', 'payments'],
  ['/periods', 'periods'],
  ['/posting-instructions', 'postings'],
  ['/fin-settings', 'fin-settings'],
  ['/sea-settings', 'sea-settings'],
  ['/phy-settings', 'phy-settings'],
  ['/evt-settings', 'evt-settings'],
  ['/onboardings', 'onboardings'],
  ['/inbound-connections', 'inbound-connections'],
  ['/inbound-messages', 'inbound-messages'],
  ['/pools', 'pools'],
  ['/profit', 'profit'],
  ['/customs-cases', 'customs-cases'],
  ['/export-declarations', 'customs-cases'],
  ['/filing-capabilities', 'filing-capabilities'],
  ['/house-manifests', 'house-manifests'],
  ['/cargo-releases', 'cargo-releases'],
  ['/screening', 'screening'],
  ['/screening-cases', 'screening'],
  ['/screening-lists', 'screening'],
  ['/personal-data-requests', 'personal-data'],
];

/** The menu item of a built page: the consolidation and booking lists by their mode, air's or sea's (V2.182's recheck, L6). */
export function builtItemOf(pathname: string, search: string): string {
  const page = builtPages.find(([prefix]) => pathname === prefix || pathname.startsWith(`${prefix}/`));
  if (!page) return '';
  const mode = new URLSearchParams(search).get('mode');
  if (pathname === '/bookings' && mode === 'SEA') return 'sea-bookings';
  if (pathname === '/consolidations' && (mode === 'AIR' || mode === 'SEA')) return mode === 'AIR' ? 'air-consolidations' : 'sea-consolidations';
  return page[1];
}

/** The tab names a page whose menu item does not name it (V2.182's recheck, L6). */
function ownTitle(pathname: string, search: string): string | undefined {
  const mode = new URLSearchParams(search).get('mode');
  if (pathname === '/cut-offs') return zhCN.bookings.cutOffs;
  if (pathname === '/hawb-series') return zhCN.airMovements.series.title;
  if (pathname === '/hbl-series') return zhCN.oceanMovements.series.title;
  // V2.183: the movements and containers by their own names, a record's id after it
  if (pathname === '/receiving') return zhCN.receiving.title;
  if (pathname === '/loading') return zhCN.loading.title;
  if (pathname === '/documents') return zhCN.docs.title;
  if (pathname === '/milestones') return zhCN.tracking.title;
  if (pathname === '/exceptions') return zhCN.exceptions.title;
  if (pathname.startsWith('/receivables/')) return zhCN.finance.receivables.statementOf(decodeURIComponent(pathname.slice('/receivables/'.length))); // V2.190
  if (pathname === '/inbound-messages' && new URLSearchParams(search).get('message')) return zhCN.inbound.messages.one(new URLSearchParams(search).get('message') ?? ''); // V2.195
  if (pathname.startsWith('/milestones/')) return `${zhCN.menu.items.milestones} ${decodeURIComponent(pathname.split('/').pop() ?? '')}`;
  for (const [prefix, name] of [['/air-movements', zhCN.airMovements.title], ['/ocean-movements', zhCN.oceanMovements.title], ['/container-visits', zhCN.containers.title], ['/cargo-lots', zhCN.receiving.cols.lot], ['/load-executions', zhCN.loading.cols.id], ['/documents', zhCN.docs.cols.id], ['/dispatches', zhCN.dispatches.title], ['/exception-cases', zhCN.menu.items['exception-cases']], ['/debtor-invoices', zhCN.finance.jobs.tabs.notes], ['/creditor-invoices', zhCN.finance.creditorInvoice.title], ['/export-declarations', zhCN.customs.declaration.title], ['/screening-cases', zhCN.screening.caseTab], ['/screening-lists', zhCN.screening.tabs.lists]] as const) {
    if (pathname === prefix) return name;
    if (pathname.startsWith(`${prefix}/`)) return `${name} ${decodeURIComponent(pathname.slice(prefix.length + 1))}`;
  }
  if ((pathname === '/bookings' || pathname === '/consolidations') && (mode === 'AIR' || mode === 'SEA'))
    return `${pathname === '/bookings' ? zhCN.bookings.title : zhCN.consolidations.title} · ${mode === 'AIR' ? zhCN.menu.groups.air : zhCN.menu.groups.sea}`;
  if (pathname === '/bookings') return zhCN.bookings.title;
  return undefined;
}

/** The tab of an address: the home page whatever its query, any other page by its full address. */
export function tabIdOf(pathname: string, href: string): string {
  return pathname === '/' ? HOME : href;
}

export function tabTitle(id: string): string {
  if (id === HOME) return zhCN.shell.myToDos;
  const url = new URL(id, 'http://x');
  // a built page: its menu item's name, and the record's id after it
  const page = builtPages.find(([prefix]) => url.pathname === prefix || url.pathname.startsWith(`${prefix}/`));
  const own = ownTitle(url.pathname, url.search);
  if (own) return own;
  if (page) {
    const rest = decodeURIComponent(url.pathname.slice(page[0].length + 1));
    return rest ? `${findItem(page[1])?.label ?? ''} ${rest}` : (findItem(page[1])?.label ?? '');
  }
  if (url.pathname === '/raw') {
    const get = (url.searchParams.get('get') ?? '').split('?')[0] ?? '';
    const area = areaOf(get)?.area;
    return `${zhCN.shell.rawJson} · ${area ?? get.split('/').slice(2, 4).join('/')}`;
  }
  return zhCN.shell.notFound;
}

const heldBack = new Set<() => void>();

/** What a page says when the person stays on it (unsaved changes): a work tab being closed is then kept (V2.192's
 * recheck, N1). */
export function stayed(): void {
  for (const f of heldBack) f();
}

export function onStayed(f: () => void): () => void {
  heldBack.add(f);
  return () => void heldBack.delete(f);
}

export function withTab(tabs: readonly Tab[], id: string): Tab[] {
  return tabs.some((t) => t.id === id) ? [...tabs] : [...tabs, { id, name: tabTitle(id) }];
}

/** The page shown went to another address in the same place of the history: another part of the record, another filter
 * (V2.199). Its tab goes with it instead of a second one of the same name; a tab of that address already there stays,
 * pinned when either was. */
export function movedTab(tabs: readonly Tab[], was: string, now: string): Tab[] {
  if (was === HOME || was === now || was.split(/[?#]/)[0] !== now.split(/[?#]/)[0]) return [...tabs];
  const pinned = tabs.some((t) => t.id === was && t.pinned);
  if (tabs.some((t) => t.id === now)) return tabs.filter((t) => t.id !== was).map((t) => (t.id === now && pinned ? { ...t, pinned } : t));
  return tabs.map((t) => (t.id === was ? { ...t, id: now, name: tabTitle(now) } : t));
}

/** Closes a tab (never the home tab); returns the tabs left and the tab to show if the closed one was shown. */
export function closeTab(tabs: readonly Tab[], id: string, active: string): { tabs: Tab[]; show: string } {
  if (id === HOME) return { tabs: [...tabs], show: active };
  const i = tabs.findIndex((t) => t.id === id);
  if (i < 0) return { tabs: [...tabs], show: active };
  const left = tabs.filter((t) => t.id !== id);
  const show = active === id ? (left[Math.max(0, i - 1)]?.id ?? HOME) : active;
  return { tabs: left, show };
}

export function initialTabs(): Tab[] {
  return [{ id: HOME, name: zhCN.shell.myToDos, pinned: true, closable: false }];
}

/** Whether a navigation takes the page shown down, for a page that asks before what is typed in it is lost: another page,
 * or the same one opened at another address, which starts anew; its own tab or filter chosen in place keeps it (V2.199's
 * recheck, N1). The sign-in's own way out is not held back. */
export const leavesPage = ({ current, next, action }: { current: { pathname: string }; next: { pathname: string }; action: string }): boolean =>
  (action !== 'REPLACE' || next.pathname !== current.pathname) && next.pathname !== '/login';
