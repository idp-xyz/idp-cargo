'use client';

import * as React from 'react';

/**
 * The words the components show or announce of their own: labels, tooltips, aria-labels, placeholders and empty or
 * error states. An app sets them once with {@link UIMessagesProvider}; without one, every component speaks English as
 * before. A component's own props (a placeholder, a label, a `messages` prop) still win over the provider.
 * `zhCN` ships with the package; another language is another `UIMessages` object.
 */
export interface UIMessages {
  close: string;
  closeDialog: string;
  dismiss: string;
  confirm: string;
  cancel: string;
  retry: string;
  go: string;
  removeTag: string;
  breadcrumb: string;
  progress: string;
  select: { placeholder: string; searchPlaceholder: string; empty: string };
  pagination: {
    label: string;
    pages: string;
    first: string;
    previous: string;
    next: string;
    last: string;
    rows: string;
    rowsPerPage: string;
    of: string;
    page: (page: number) => string;
    pageOf: (page: number, total: number) => string;
    jumpLabel: (total: number) => string;
  };
  pageStates: {
    loadingTitle: string;
    loadingDescription: string;
    filteredTitle: string;
    filteredDescription: string;
    clearFilters: string;
    emptyTitle: string;
    emptyDescription: string;
    createFirst: string;
    forbiddenTitle: string;
    forbiddenDescription: string;
    unavailableTitle: string;
    unavailableDescription: string;
    sectionFailed: string;
  };
  dataGrid: { search: string; previous: string; next: string; total: (n: number) => string };
  iconPicker: { searchIcons: string; searchCountry: string };
  workspace: {
    commandPalette: string;
    searchHint: string;
    recentObjects: string;
    noRecentObjects: string;
    alertCenter: string;
    toggleBottomPanel: string;
    toggleRightSidebar: string;
    userMenu: string;
    scrollTabsLeft: string;
    scrollTabsRight: string;
    openTabsList: string;
    pinned: string;
    splitRight: string;
    splitDown: string;
    splitRightShortcut: string;
    moreActions: string;
    commandPlaceholder: string;
    noCommands: string;
    pinTab: string;
    unpinTab: string;
    paletteNavigation: string;
    paletteObjects: string;
    paletteActions: string;
    closeTab: string;
    closeOtherTabs: string;
    closeTabsToRight: string;
    closeAllTabs: string;
    reopenClosedTab: string;
    copyTabId: string;
    listDensity: string;
    densityCompact: string;
    densityComfortable: string;
  };
  patterns: { unit: string; parcelDimensions: string; searchCountry: string; selectCountry: string };
}

/** The components' English, as they spoke before the messages existed. */
export const enUS: UIMessages = {
  close: 'Close',
  closeDialog: 'Close dialog',
  dismiss: 'Dismiss',
  confirm: 'Confirm',
  cancel: 'Cancel',
  retry: 'Retry',
  go: 'Go',
  removeTag: 'Remove tag',
  breadcrumb: 'Breadcrumb',
  progress: 'Progress',
  select: { placeholder: 'Select…', searchPlaceholder: 'Search…', empty: 'No results.' },
  pagination: {
    label: 'Pagination',
    pages: 'Pages',
    first: 'First page',
    previous: 'Previous page',
    next: 'Next page',
    last: 'Last page',
    rows: 'Rows',
    rowsPerPage: 'Rows per page',
    of: 'of',
    page: (page) => `Page ${page}`,
    pageOf: (page, total) => `Page (${page} of ${total})`,
    jumpLabel: (total) => `Page (1–${total})`,
  },
  pageStates: {
    loadingTitle: 'Loading workspace...',
    loadingDescription: 'Preparing data and layout.',
    filteredTitle: 'No matching results',
    filteredDescription: 'No records match current filters. Adjust filters or clear them to continue.',
    clearFilters: 'Clear Filters',
    emptyTitle: 'No records yet',
    emptyDescription: 'There is no data available in this workspace yet.',
    createFirst: 'Create First Record',
    forbiddenTitle: 'Permission required',
    forbiddenDescription: 'You do not have permission to view this data scope. Contact an administrator if needed.',
    unavailableTitle: 'Data temporarily unavailable',
    unavailableDescription: 'The data source is currently unavailable. Retry in a moment.',
    sectionFailed: 'Section failed to load',
  },
  dataGrid: { search: 'Search...', previous: 'Prev', next: 'Next', total: (n) => `${n} total` },
  iconPicker: { searchIcons: 'Search icons...', searchCountry: 'Search country...' },
  workspace: {
    commandPalette: 'Open Command Palette',
    searchHint: 'Search shipments, orders, cases...',
    recentObjects: 'Recent Objects',
    noRecentObjects: 'No recent objects',
    alertCenter: 'Alert Center',
    toggleBottomPanel: 'Toggle Bottom Panel',
    toggleRightSidebar: 'Toggle Right Sidebar',
    userMenu: 'User Menu',
    scrollTabsLeft: 'Scroll tabs left',
    scrollTabsRight: 'Scroll tabs right',
    openTabsList: 'Open tabs list',
    pinned: 'Pinned',
    splitRight: 'Split Editor Right',
    splitDown: 'Split Editor Down',
    splitRightShortcut: 'Split Editor Right (Ctrl+\\)',
    moreActions: 'More Actions...',
    commandPlaceholder: 'Type a command or search object ID...',
    noCommands: 'No commands found',
    pinTab: 'Pin Tab',
    unpinTab: 'Unpin Tab',
    paletteNavigation: 'Navigation',
    paletteObjects: 'Objects',
    paletteActions: 'Actions',
    closeTab: 'Close',
    closeOtherTabs: 'Close Others',
    closeTabsToRight: 'Close to the Right',
    closeAllTabs: 'Close All',
    reopenClosedTab: 'Reopen Closed Tab',
    copyTabId: 'Copy Tab ID',
    listDensity: 'List density',
    densityCompact: 'Compact',
    densityComfortable: 'Comfortable',
  },
  patterns: {
    unit: 'Unit',
    parcelDimensions: 'Parcel dimensions in centimetres',
    searchCountry: 'Search country…',
    selectCountry: 'Select country…',
  },
};

/** Simplified Chinese. */
export const zhCN: UIMessages = {
  close: '关闭',
  closeDialog: '关闭对话框',
  dismiss: '关闭提示',
  confirm: '确认',
  cancel: '取消',
  retry: '重试',
  go: '跳转',
  removeTag: '移除标签',
  breadcrumb: '路径',
  progress: '进度',
  select: { placeholder: '请选择…', searchPlaceholder: '搜索…', empty: '没有结果' },
  pagination: {
    label: '分页',
    pages: '页码',
    first: '第一页',
    previous: '上一页',
    next: '下一页',
    last: '最后一页',
    rows: '每页',
    rowsPerPage: '每页行数',
    of: '共',
    page: (page) => `第 ${page} 页`,
    pageOf: (page, total) => `第 ${page} 页，共 ${total} 页`,
    jumpLabel: (total) => `跳到第几页（1–${total}）`,
  },
  pageStates: {
    loadingTitle: '正在加载…',
    loadingDescription: '正在准备数据和页面。',
    filteredTitle: '没有符合条件的结果',
    filteredDescription: '没有记录符合当前的筛选条件。调整或清除筛选后再看。',
    clearFilters: '清除筛选',
    emptyTitle: '还没有记录',
    emptyDescription: '这里还没有数据。',
    createFirst: '新建第一条',
    forbiddenTitle: '没有权限',
    forbiddenDescription: '你没有查看这些数据的权限，需要时请联系管理员。',
    unavailableTitle: '数据暂时取不到',
    unavailableDescription: '数据来源暂时不可用，请稍后重试。',
    sectionFailed: '这部分没有加载出来',
  },
  dataGrid: { search: '搜索…', previous: '上一页', next: '下一页', total: (n) => `共 ${n} 条` },
  iconPicker: { searchIcons: '搜索图标…', searchCountry: '搜索国家…' },
  workspace: {
    commandPalette: '打开命令面板',
    searchHint: '查找货票、订单、异常…',
    recentObjects: '最近打开',
    noRecentObjects: '没有最近打开的对象',
    alertCenter: '提醒中心',
    toggleBottomPanel: '显示或隐藏底部面板',
    toggleRightSidebar: '显示或隐藏右侧栏',
    userMenu: '用户菜单',
    scrollTabsLeft: '标签向左滚动',
    scrollTabsRight: '标签向右滚动',
    openTabsList: '打开的标签',
    pinned: '已固定',
    splitRight: '向右分屏',
    splitDown: '向下分屏',
    splitRightShortcut: '向右分屏（Ctrl+\\）',
    moreActions: '更多操作…',
    commandPlaceholder: '输入命令或对象编号…',
    noCommands: '没有找到命令',
    pinTab: '固定标签',
    unpinTab: '取消固定',
    paletteNavigation: '导航',
    paletteObjects: '对象',
    paletteActions: '操作',
    closeTab: '关闭',
    closeOtherTabs: '关闭其他标签',
    closeTabsToRight: '关闭右侧标签',
    closeAllTabs: '关闭全部标签',
    reopenClosedTab: '重新打开关闭的标签',
    copyTabId: '复制标签编号',
    listDensity: '列表密度',
    densityCompact: '紧凑',
    densityComfortable: '舒适',
  },
  patterns: {
    unit: '单位',
    parcelDimensions: '包裹尺寸（厘米）',
    searchCountry: '搜索国家…',
    selectCountry: '请选择国家…',
  },
};

const UIMessagesContext = React.createContext<UIMessages>(enUS);

/** Sets the components' words for everything inside it. */
export function UIMessagesProvider({ messages, children }: { messages: UIMessages; children: React.ReactNode }) {
  return <UIMessagesContext.Provider value={messages}>{children}</UIMessagesContext.Provider>;
}

/** The components' words in force: the nearest provider's, else English. */
export function useUIMessages(): UIMessages {
  return React.useContext(UIMessagesContext);
}
