import type { Grants } from '../api/permissions';
import { can } from '../api/permissions';
import { zhCN } from '../i18n/zh-CN';

// The menu (验收标准_阶段11_界面.md 五 菜单 N1, 十 6–7): business groups in the activity bar, their items in the side
// bar. An item shows only to whom its read permission allows (the server's rule, see can); an item not built yet opens
// a tab saying which version brings it.

export interface MenuItem {
  id: string;
  label: string;
  /** The permission its page reads with, or several, any of which lets a person in; null: everyone signed in (the server
   * filters what they see). */
  perm: string | readonly string[] | null;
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
const built = (id: ItemId, perm: string | readonly string[], to: string): MenuItem => ({ id, label: zhCN.menu.items[id], perm, to });
const group = (id: GroupId, items: MenuItem[]): MenuGroup => ({ id, label: zhCN.menu.groups[id], icon: id, items });

export const menu: readonly MenuGroup[] = [
  group('work', [
    { id: 'todos', label: zhCN.menu.items.todos, perm: null, to: '/' },
    built('consolidation-workbench', 'phy:Read', '/consolidations'),
    built('exception-cases', 'evt:Read', '/exceptions'),
    built('operations', 'ful:Read', '/operations'),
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
    built('build-up', 'phy:Read', '/loading?kind=BUILD_UP'),
    built('air-dispatch', 'phy:Read', '/loading?kind=TENDER'),
  ]),
  group('sea', [
    built('sea-consolidations', 'phy:Read', '/consolidations?mode=SEA'),
    built('sea-bookings', 'book:Read', '/bookings?mode=SEA'),
    built('hbl-series', 'sea:Read', '/ocean-movements'),
    built('containers', 'sea:Read', '/container-visits'),
    built('stuffing', 'phy:Read', '/loading?kind=STUFFING'),
  ]),
  group('warehouse', [
    built('receipt', 'phy:Read', '/receiving'),
    built('conditions', 'phy:Read', '/receiving'),
    built('dangerous-goods', 'phy:Read', '/receiving'),
    built('loading', 'phy:Read', '/loading'),
  ]),
  group('documents', [
    built('documents', 'doc:Read', '/documents'),
    built('issuance-authorities', 'doc:Read', '/issuance-authorities'),
    built('cargo-releases', 'doc:Read', '/cargo-releases'),
    built('customs-cases', 'cus:Read', '/customs-cases'),
    built('house-manifests', 'cus:Read', '/house-manifests'),
    built('filing-capabilities', 'cus:Read', '/filing-capabilities'),
  ]),
  group('tracking', [
    built('milestones', 'evt:Read', '/milestones'),
    built('carrier-reports', 'phy:Read', '/carrier-reports'),
    built('inbound-messages', 'evt:Read', '/inbound-messages'),
  ]),
  group('finance', [
    built('jobs', 'fin:Read', '/jobs'),
    built('pools', 'fin:ReadProfit', '/pools'),
    built('profit', 'fin:ReadProfit', '/profit'),
    built('receivables', 'fin:Read', '/receivables'),
    built('receipts', 'fin:Read', '/receipts'),
    built('payables', 'fin:ReadProfit', '/payables'),
    built('payments', 'fin:ReadProfit', '/payments'),
    built('credit', 'fin:Read', '/credit'),
    built('fapiao', 'fin:Read', '/fapiao'),
    built('periods', 'fin:ReadProfit', '/periods'),
    built('postings', 'fin:ReadProfit', '/posting-instructions'),
  ]),
  group('compliance', [
    later('screening', 'cus:ReadScreening', 'V2.196'),
    later('personal-data', 'org:HandlePersonalDataRequests', 'V2.196'),
  ]),
  group('settings', [
    built('fin-settings', ['fin:Read', 'fin:ConfigureSettings', 'fin:ApproveSettings'], '/fin-settings'),
    built('sea-settings', ['sea:Read', 'sea:ConfigureSettings', 'sea:ApproveSettings', 'sea:ReviewSettingsExceptions'], '/sea-settings'),
    built('phy-settings', 'phy:Read', '/phy-settings'),
    built('evt-settings', 'evt:Read', '/evt-settings'),
    built('onboardings', 'org:ReadOnboarding', '/onboardings'),
    built('inbound-connections', 'org:Read', '/inbound-connections'),
  ]),
];

/** The menu as grants allow: items the person may not read are gone, and so are groups left empty. */
export function visibleMenu(grants: Grants): MenuGroup[] {
  return menu
    .map((g) => ({ ...g, items: g.items.filter((i) => i.perm === null || [i.perm].flat().some((p) => can(grants, p))) }))
    .filter((g) => g.items.length > 0);
}

export function findItem(id: string): MenuItem | undefined {
  for (const g of menu) for (const i of g.items) if (i.id === id) return i;
  return undefined;
}
