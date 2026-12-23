import type { Grants } from '../api/permissions';
import { can } from '../api/permissions';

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

const later = (id: string, label: string, perm: string, version: string): MenuItem => ({ id, label, perm, version });

export const menu: readonly MenuGroup[] = [
  {
    id: 'work',
    label: '工作台',
    icon: 'work',
    items: [
      { id: 'todos', label: '我的待办', perm: null, to: '/' },
      later('consolidation-workbench', '集拼工作台', 'phy:Read', 'V2.181'),
      later('exception-cases', '异常案', 'evt:Read', 'V2.184'),
      later('operations', '一步操作', 'ful:Read', 'V2.184'),
    ],
  },
  {
    id: 'master',
    label: '主数据',
    icon: 'master',
    items: [
      later('parties', '交易方', 'org:Read', 'V2.180'),
      later('legal-entities', '法人', 'org:Read', 'V2.180'),
      later('uld-types', '航司板型', 'rate:Read', 'V2.180'),
      later('rates', '价卡与报价', 'rate:Read', 'V2.180'),
      later('charge-codes', '费用代码', 'rate:Read', 'V2.180'),
    ],
  },
  {
    id: 'orders',
    label: '订单',
    icon: 'orders',
    items: [later('orders', '订单', 'com:Read', 'V2.180'), later('shipments', '货票', 'ful:Read', 'V2.180')],
  },
  {
    id: 'air',
    label: '空运出口',
    icon: 'air',
    items: [
      later('air-consolidations', '集拼', 'phy:Read', 'V2.181'),
      later('air-bookings', '订舱', 'book:Read', 'V2.181'),
      later('hawb-series', '主单与分单号段', 'air:Read', 'V2.181'),
      later('build-up', '打板与装载计划', 'phy:Read', 'V2.182'),
      later('air-dispatch', '交货与交板', 'phy:Read', 'V2.182'),
    ],
  },
  {
    id: 'sea',
    label: '海运出口拼箱',
    icon: 'sea',
    items: [
      later('sea-consolidations', '集拼', 'phy:Read', 'V2.181'),
      later('sea-bookings', '订舱', 'book:Read', 'V2.181'),
      later('hbl-series', '提单与号段', 'sea:Read', 'V2.181'),
      later('containers', '箱', 'sea:Read', 'V2.181'),
      later('stuffing', '装箱、铅封与 VGM', 'phy:Read', 'V2.182'),
    ],
  },
  {
    id: 'warehouse',
    label: '仓库',
    icon: 'warehouse',
    items: [
      later('receipt', '收货', 'phy:Read', 'V2.182'),
      later('conditions', '货况', 'phy:Read', 'V2.182'),
      later('dangerous-goods', '危险品', 'phy:Read', 'V2.182'),
      later('loading', '装载', 'phy:Read', 'V2.182'),
    ],
  },
  {
    id: 'documents',
    label: '单证与报关',
    icon: 'documents',
    items: [
      later('documents', '单证', 'doc:Read', 'V2.183'),
      later('cargo-releases', '放货', 'doc:Read', 'V2.186'),
      later('customs-cases', '报关案', 'cus:Read', 'V2.186'),
      later('house-manifests', '分舱单', 'cus:Read', 'V2.186'),
    ],
  },
  {
    id: 'tracking',
    label: '跟踪',
    icon: 'tracking',
    items: [
      later('milestones', '里程碑', 'evt:Read', 'V2.183'),
      later('carrier-reports', '承运人报告', 'evt:Read', 'V2.183'),
      later('inbound-messages', '入站消息', 'evt:Read', 'V2.188'),
    ],
  },
  {
    id: 'finance',
    label: '财务',
    icon: 'finance',
    items: [
      later('jobs', '作业单与费用', 'fin:Read', 'V2.185'),
      later('pools', '成本池与分摊', 'fin:ReadProfit', 'V2.185'),
      later('profit', '利润', 'fin:ReadProfit', 'V2.185'),
      later('receivables', '应收', 'fin:Read', 'V2.185'),
      later('payables', '应付与核对', 'fin:ReadProfit', 'V2.185'),
      later('credit', '信用', 'fin:Read', 'V2.187'),
      later('fapiao', '发票', 'fin:Read', 'V2.185'),
      later('periods', '期间与记账', 'fin:ReadProfit', 'V2.187'),
    ],
  },
  {
    id: 'compliance',
    label: '合规与隐私',
    icon: 'compliance',
    items: [
      later('screening', '筛查', 'cus:ReadScreening', 'V2.188'),
      later('personal-data', '个人信息请求', 'org:HandlePersonalDataRequests', 'V2.188'),
    ],
  },
  {
    id: 'settings',
    label: '设置',
    icon: 'settings',
    items: [
      later('fin-settings', '财务设置', 'fin:Read', 'V2.187'),
      later('sea-settings', '海运设置', 'sea:Read', 'V2.188'),
      later('phy-settings', '仓库设置', 'phy:Read', 'V2.188'),
      later('evt-settings', '跟踪设置', 'evt:Read', 'V2.188'),
      later('onboardings', '客户开通', 'org:Read', 'V2.188'),
    ],
  },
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
