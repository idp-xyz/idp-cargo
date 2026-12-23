import type { Tab } from '@idpxyz/ui-workspace';
import { findItem } from './menu';
import { zhCN } from '../i18n/zh-CN';
import { areaOf } from '../api/where';

// The work tabs (验收标准_阶段11_界面.md 十 6): each open page is a tab whose id is its address; 我的待办 ("/", with
// whatever filters) is the home tab, first and never closed.

export const HOME = '/';

/** The tab of an address: the home page whatever its query, any other page by its full address. */
export function tabIdOf(pathname: string, href: string): string {
  return pathname === '/' ? HOME : href;
}

export function tabTitle(id: string): string {
  if (id === HOME) return zhCN.shell.myToDos;
  const url = new URL(id, 'http://x');
  if (url.pathname.startsWith('/later/')) return findItem(url.pathname.slice(7))?.label ?? zhCN.shell.notFound;
  if (url.pathname === '/raw') {
    const get = (url.searchParams.get('get') ?? '').split('?')[0] ?? '';
    const area = areaOf(get)?.area;
    return `${zhCN.shell.rawJson} · ${area ?? get.split('/').slice(2, 4).join('/')}`;
  }
  return zhCN.shell.notFound;
}

export function withTab(tabs: readonly Tab[], id: string): Tab[] {
  return tabs.some((t) => t.id === id) ? [...tabs] : [...tabs, { id, name: tabTitle(id) }];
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
