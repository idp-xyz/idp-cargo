import type { Grants } from '../api/permissions';
import { can } from '../api/permissions';
import { zhCN } from '../i18n/zh-CN';

// The menu (验收标准_阶段11_界面.md 五 菜单 N1, 十 6–7): business groups in the activity bar, their items in the side
// bar. An item shows only to whom its read permission allows (the server's rule, see can); an item not built yet opens
// a tab saying which version brings it.

export interface MenuItem {
  id: string;
  label: string;
  /** The permission its page reads with; null: everyone signed in (the server filters what they see). */
  perm: string | null;
  /** The route of a built page; absent: not built yet. */
  to?: string;
  /** The version that brings a page not built yet. */
  version?: string;
}

export interface MenuGroup {
  id: string;
  label: string;
  icon: string;
  items: MenuItem[];
}

type ItemId = keyof typeof zhCN.menu.items;
type GroupId = keyof typeof zhCN.menu.groups;
const later = (id: ItemId, perm: string, version: string): MenuItem => ({ id, label: zhCN.menu.items[id], perm, version });
const built = (id: ItemId, perm: string, to: string): MenuItem => ({ id, label: zhCN.menu.items[id], perm, to });
const group = (id: GroupId, items: MenuItem[]): MenuGroup => ({ id, label: zhCN.menu.groups[id], icon: id, items });

export const menu: readonly MenuGroup[] = [
  group('work', [
    { id: 'todos', label: zhCN.menu.items.todos, perm: null, to: '/' },
    built('consolidation-workbench', 'phy:Read', '/consolidations'),
    later('exception-cases', 'evt:Read', 'V2.186'),
    later('operations', 'ful:Read', 'V2.186'),
  ]),
  group('master', [
    built('parties', 'org:Read', '/parties'),
    built('legal-entities', 'org:Read', '/legal-entities'),
    built('uld-types', 'org:Read', '/uld-specs'),
    built('rates', 'rate:Read', '/rate-cards'),
    built('charge-codes', 'rate:Read', '/charge-codes'),
  ]),
  group('orders', [built('quotes', 'rate:Read', '/quotes'), built('orders', 'com:Read', '/orders'), built('shipments', 'ful:Read', '/shipments')]),
  group('air', [
    built('air-consolidations', 'phy:Read', '/consolidations?mode=AIR'),
    built('air-bookings', 'book:Read', '/bookings?mode=AIR'),
    built('hawb-series', 'air:Read', '/air-movements'),
    later('build-up', 'phy:Read', 'V2.184'),
    later('air-dispatch', 'phy:Read', 'V2.184'),
  ]),
  group('sea', [
    built('sea-consolidations', 'phy:Read', '/consolidations?mode=SEA'),
    built('sea-bookings', 'book:Read', '/bookings?mode=SEA'),
    built('hbl-series', 'sea:Read', '/ocean-movements'),
    built('containers', 'sea:Read', '/container-visits'),
    later('stuffing', 'phy:Read', 'V2.184'),
  ]),
  group('warehouse', [
    later('receipt', 'phy:Read', 'V2.184'),
    later('conditions', 'phy:Read', 'V2.184'),
    later('dangerous-goods', 'phy:Read', 'V2.184'),
    later('loading', 'phy:Read', 'V2.184'),
  ]),
  group('documents', [
    later('documents', 'doc:Read', 'V2.185'),
    later('cargo-releases', 'doc:Read', 'V2.188'),
    later('customs-cases', 'cus:Read', 'V2.188'),
    later('house-manifests', 'cus:Read', 'V2.188'),
  ]),
  group('tracking', [
    later('milestones', 'evt:Read', 'V2.185'),
    later('carrier-reports', 'evt:Read', 'V2.185'),
    later('inbound-messages', 'evt:Read', 'V2.190'),
  ]),
  group('finance', [
    later('jobs', 'fin:Read', 'V2.187'),
    later('pools', 'fin:ReadProfit', 'V2.187'),
    later('profit', 'fin:ReadProfit', 'V2.187'),
    later('receivables', 'fin:Read', 'V2.187'),
    later('payables', 'fin:ReadProfit', 'V2.187'),
    later('credit', 'fin:Read', 'V2.189'),
    later('fapiao', 'fin:Read', 'V2.187'),
    later('periods', 'fin:ReadProfit', 'V2.189'),
  ]),
  group('compliance', [
    later('screening', 'cus:ReadScreening', 'V2.190'),
    later('personal-data', 'org:HandlePersonalDataRequests', 'V2.190'),
  ]),
  group('settings', [
    later('fin-settings', 'fin:Read', 'V2.189'),
    later('sea-settings', 'sea:Read', 'V2.190'),
    later('phy-settings', 'phy:Read', 'V2.190'),
    later('evt-settings', 'evt:Read', 'V2.190'),
    later('onboardings', 'org:Read', 'V2.190'),
  ]),
];

/** The menu as grants allow: items the person may not read are gone, and so are groups left empty. */
export function visibleMenu(grants: Grants): MenuGroup[] {
  return menu
    .map((g) => ({ ...g, items: g.items.filter((i) => i.perm === null || can(grants, i.perm)) }))
    .filter((g) => g.items.length > 0);
}

export function findItem(id: string): MenuItem | undefined {
  for (const g of menu) for (const i of g.items) if (i.id === id) return i;
  return undefined;
}
