import { describe, expect, it } from 'vitest';
import { serverNow, syncServerClock } from '../api/clock';
import { areaOf, destinationOf, isReadable, ownReads } from '../api/where';
import { csvCell, toCSV } from '../lib/csv';
import { safeReturn } from '../auth/session';
import { HOME, builtItemOf, closeTab, movedTab, tabIdOf, tabTitle } from '../shell/tabs';
import { menu, visibleMenu } from '../shell/menu';
import { getPaths, getPermissions } from '../api/get-paths';
import { router } from '../router';
import { zhCN } from '../i18n/zh-CN';

describe('the server clock (十 15)', () => {
  it('stamps business times with the server time, not the browser clock', () => {
    const local = Date.parse('2026-12-23T08:10:00Z'); // the browser is 10 minutes ahead
    syncServerClock('2026-12-23T08:00:00Z', local);
    expect(serverNow(local)).toBe('2026-12-23T08:00:00.000Z');
    expect(serverNow(local + 5_000)).toBe('2026-12-23T08:00:05.000Z');
    syncServerClock('not a time', local);
    expect(serverNow(local)).toBe('2026-12-23T08:00:00.000Z');
  });
});

describe('where a to-do is handled (十 21)', () => {
  const templates = ['/v1/load-executions/{execution_id}', '/v1/load-executions/{execution_id}/lines', '/v1/consolidations/{consolidation_id}/workbench'];
  it('opens a GET as it is', () => {
    expect(destinationOf('GET /v1/load-executions/L-9/lines', templates)).toMatchObject({ kind: 'screen', href: '/load-executions/L-9' });
  });
  it('opens the nearest GET of a POST', () => {
    expect(destinationOf('POST /v1/load-executions/L-9/discrepancies/2/resolve', templates)).toMatchObject({ kind: 'screen', href: '/load-executions/L-9' });
  });
  it('opens the screen of a page built (V2.182: consolidations and bookings)', () => {
    expect(destinationOf('GET /v1/consolidations/C-1/workbench', templates)).toMatchObject({ kind: 'screen', href: '/consolidations/C-1?tab=audit' });
    expect(destinationOf('POST /v1/consolidations/C-1/reconcile')).toMatchObject({ kind: 'screen', href: '/consolidations/C-1', action: 'POST /v1/consolidations/C-1/reconcile' });
    expect(destinationOf('POST /v1/bookings/BK-1/confirmation')).toMatchObject({ kind: 'screen', href: '/bookings/BK-1' });
  });
  it('keeps as text what names no resource, a placeholder or no path', () => {
    expect(destinationOf('POST /v1/orders/{order_id}/export-customs', templates)).toMatchObject({ kind: 'text', area: zhCN.areas.orders });
    expect(destinationOf('BOOK: the booking capacity', templates)).toEqual({ kind: 'text', text: 'BOOK: the booking capacity' });
    expect(isReadable('/v1/load-executions/{x}', templates)).toBe(false);
    expect(isReadable('/v1/load-executions//lines', templates)).toBe(false);
  });
  it('knows the real contract', () => {
    // V2.186's screens: a document (its pending items on their tab), a dispatch
    expect(destinationOf('GET /v1/dispatches/D-1')).toMatchObject({ kind: 'screen', href: '/dispatches/D-1' });
    expect(destinationOf('GET /v1/documents/DOC-1/pending')).toMatchObject({ kind: 'screen', href: '/documents/DOC-1?tab=pending' });
    expect(destinationOf('GET /v1/movements/OM-1/pending-documents')).toMatchObject({ kind: 'screen', href: '/ocean-movements/OM-1?tab=bills' });
    // V2.187: an evidence conflict opens the subject's timeline
    expect(destinationOf('GET /v1/shipments/SH-1/milestones')).toMatchObject({ kind: 'screen', href: '/milestones/shipment/SH-1' });
    expect(destinationOf('GET /v1/consolidations/C-1/milestones')).toMatchObject({ kind: 'screen', href: '/milestones/consolidation/C-1' });
    // V2.183's screens: a movement, a container visit, the series
    expect(destinationOf('GET /v1/air-movements/AM-1')).toMatchObject({ kind: 'screen', href: '/air-movements/AM-1' });
    expect(destinationOf('GET /v1/ocean-movements/OM-1/pending')).toMatchObject({ kind: 'screen', href: '/ocean-movements/OM-1' });
    expect(destinationOf('GET /v1/container-visits/CV-1')).toMatchObject({ kind: 'screen', href: '/container-visits/CV-1' });
    // the warehouse's receiving discrepancy (十之三 M5): its screen and version are named
    // V2.184's receiving desk: a lot's discrepancy opens the lot
    expect(destinationOf('POST /v1/cargo-lots/L-H04/discrepancies/1/resolve')).toMatchObject({ kind: 'screen', href: '/cargo-lots/L-H04' });
    // V2.188: an exception case
    expect(destinationOf('GET /v1/exception-cases/K-1')).toMatchObject({ kind: 'screen', href: '/exception-cases/K-1' });
    // V2.190's finance screens
    for (const [where, href] of [
      ['GET /v1/fin/jobs/J-1', '/jobs/J-1'], ['GET /v1/fin/shipments/SH-1/jobs', '/shipments/SH-1?tab=jobs'], ['GET /v1/fin/debtor-invoices/DN-1', '/debtor-invoices/DN-1'],
      ['GET /v1/fin/fapiao/FP-1', '/fapiao/FP-1'], ['GET /v1/fin/billing-profiles/P-1', '/parties/P-1?tab=billing'], ['GET /v1/fin/legal-entities/LE/debtors/P-1/statement', '/receivables/P-1?entity=LE'],
    ]) expect(destinationOf(where!), where).toMatchObject({ kind: 'screen', href });
    // V2.191: the payables, the pools and the profit
    for (const [where, href] of [
      ['GET /v1/fin/pools/PL-1', '/pools/PL-1'], ['GET /v1/fin/pools/PL-1/pending', '/pools/PL-1'], ['GET /v1/fin/pools/PL-1/previews/2/effect', '/pools/PL-1?tab=shares&preview=2'], ['GET /v1/fin/creditor-invoices/CI-1', '/creditor-invoices/CI-1'],
      ['GET /v1/fin/legal-entities/LE/creditors/C-1/accruals', '/payables?entity=LE&creditor=C-1'], ['GET /v1/fin/consolidations/C-1/profit', '/consolidations/C-1?tab=money'], ['GET /v1/fin/cost-review-requests/R-1', '/profit'],
    ]) expect(destinationOf(where!), where).toMatchObject({ kind: 'screen', href });
    // V2.193: credit, receipts and payments
    for (const [where, href] of [
      ['GET /v1/fin/receipts/R-1', '/receipts/R-1'], ['GET /v1/fin/debtor-receipt-summaries', '/receipts'], ['GET /v1/fin/legal-entities/LE/debtors/P-1/receipts', '/receipts?entity=LE&debtor=P-1'],
      ['GET /v1/fin/creditor-payments/PY-1', '/payments/PY-1'], ['GET /v1/fin/legal-entities/LE/creditors/C-1/payments', '/payments?entity=LE&creditor=C-1'],
      ['GET /v1/fin/legal-entities/LE/debtors/P-1/credit', '/credit/P-1?entity=LE'], ['POST /v1/fin/legal-entities/LE/debtors/P-1/credit-holds/release', '/credit/P-1?entity=LE'], ['GET /v1/fin/legal-entities/LE/credit-exposure', '/credit?entity=LE'],
    ]) expect(destinationOf(where!), where).toMatchObject({ kind: 'screen', href });
    // V2.194: the month end and the finance settings
    for (const [where, href] of [
      ['GET /v1/fin/posting-instructions/PI-1', '/posting-instructions/PI-1'], ['POST /v1/fin/posting-instructions/PI-1/reissue', '/posting-instructions/PI-1'], ['GET /v1/fin/posting-instruction-summaries', '/posting-instructions'],
      ['POST /v1/fin/legal-entities/LE/accounting-periods', '/periods?entity=LE'], ['POST /v1/fin/legal-entities/{legal_entity_id}/posting-keys', '/periods?tab=keys'], ['GET /v1/fin/legal-entities/LE/posting-subjects', '/periods?entity=LE&tab=keys'],
      ['GET /v1/fin/legal-entities/LE/closable-jobs', '/periods?entity=LE&tab=jobs'], ['GET /v1/fin/legal-entities/LE/after-the-fact/2026-W52', '/fin-settings?entity=LE&tab=after&week=2026-W52'],
      ['GET /v1/fin/legal-entities/LE/policy', '/fin-settings?entity=LE'], ['GET /v1/fin/settings-changes', '/fin-settings?tab=rules'], ['GET /v1/fin/settings-self-approvals', '/fin-settings?tab=exceptions'],
    ]) expect(destinationOf(where!), where).toMatchObject({ kind: 'screen', href });
    // V2.195: the other settings, the onboarding, the carriers' interface
    for (const [where, href] of [
      ['GET /v1/sea-settings-changes/SS-1/impact', '/sea-settings'], ['GET /v1/sea-settings-self-approvals', '/sea-settings?tab=exceptions'], ['GET /v1/phy-settings-catalogue', '/phy-settings'], ['GET /v1/evt-settings', '/evt-settings'],
      ['GET /v1/onboardings/OB-1', '/onboardings/OB-1'], ['GET /v1/onboarding-profiles', '/onboardings'], ['GET /v1/inbound-connections', '/inbound-connections'], ['GET /v1/inbound-messages/IC-1/M-1', '/inbound-messages?connection=IC-1&message=M-1'],
    ]) expect(destinationOf(where!), where).toMatchObject({ kind: 'screen', href });
    // V2.196: screening and personal data; the contacts of a party archived long ago on their tab
    for (const [where, href] of [
      ['GET /v1/screening-cases/SC-1', '/screening-cases/SC-1'], ['GET /v1/screening-cases/held', '/screening'], ['GET /v1/screening-gate', '/screening?tab=gate'], ['POST /v1/screening-lists/L-1/versions/2/confirm', '/screening-lists/L-1'],
      ['GET /v1/personal-data-requests/PR-1', '/personal-data-requests/PR-1'], ['GET /v1/order-contact-erasures', '/personal-data-requests?tab=due'], ['GET /v1/contact-provisions', '/personal-data-requests?tab=transfers'], ['GET /v1/parties/P-1/contacts', '/parties/P-1?tab=contacts'], ['GET /v1/parties/P-1', '/parties/P-1'],
    ]) expect(destinationOf(where!), where).toMatchObject({ kind: 'screen', href });
    // V2.192: customs, house manifests and cargo release
    for (const [where, href] of [
      ['GET /v1/customs-cases/CC-1', '/customs-cases/CC-1'], ['GET /v1/customs-cases/CC-1/receipts', '/customs-cases/CC-1?tab=receipts'], ['GET /v1/export-declarations/ED-1', '/export-declarations/ED-1'],
      ['GET /v1/house-manifests/HM-1', '/house-manifests/HM-1'], ['POST /v1/house-manifests/HM-1/receipts/R-1/verification', '/house-manifests/HM-1?tab=receipts'], ['GET /v1/house-manifests/to-update', '/house-manifests?show=UPDATE'], ['POST /v1/cargo-releases/RL-1/revoke', '/cargo-releases/RL-1'],
      ['GET /v1/cargo-releases/to-revoke', '/cargo-releases?phase=CONDITIONS_CHANGED'], ['GET /v1/shipments/SH-1/customs-case', '/shipments/SH-1?tab=customs'], ['GET /v1/documents/D-1/house-manifests', '/documents/D-1?tab=release'],
    ]) expect(destinationOf(where!), where).toMatchObject({ kind: 'screen', href });
  });
  it('has a name for every GET of the contract but the UI’s own reads (十之三 M5)', () => {
    const missing = getPaths.filter((p) => !ownReads.some((o) => p === o || p.startsWith(`${o}/`)) && !areaOf(p.replace(/\{[^}]+\}/g, 'x')));
    expect(missing).toEqual([]);
  });
  it('refuses dot segments, plain or encoded (十之三 L1)', () => {
    expect(isReadable('/v1/consolidations/%2e%2e/workbench')).toBe(false);
    expect(isReadable('/v1/consolidations/../workbench')).toBe(false);
    expect(isReadable('/v1/consolidations/./workbench')).toBe(false);
    expect(isReadable('/v1/consolidations/x%5C..%5C..')).toBe(false);
    expect(isReadable('/v1/consolidations/.%09./workbench')).toBe(false);
    expect(isReadable('/v1/consolidations/a\\b/workbench')).toBe(false);
    expect(destinationOf('POST /v1/fin/posting-instructions/PI-1/reissue, then tell the customer')).toMatchObject({ kind: 'screen', action: 'POST /v1/fin/posting-instructions/PI-1/reissue' });
    expect(isReadable('/v1/consolidations/C-1/workbench')).toBe(true);
    // an id that needs encoding is fine, as encodeURIComponent writes it (十一之三 M5)
    expect(isReadable(`/v1/parties/${encodeURIComponent('艾克美')}`)).toBe(true);
    expect(isReadable(`/v1/parties/${encodeURIComponent('a:b@c')}`)).toBe(true);
    expect(isReadable(`/v1/parties/${encodeURIComponent('a/b')}`)).toBe(false);
  });
});

describe('CSV (十 18)', () => {
  it('starts with a BOM, quotes, uses CRLF, and defuses formulas', () => {
    const csv = toCSV(['a', 'b'], [['x,y', 'say "hi"'], ['=1+1', null]]);
    expect(csv.startsWith('\uFEFFa,b\r\n')).toBe(true);
    expect(csv).toContain('"x,y","say ""hi"""\r\n');
    expect(csv).toContain("'=1+1,\r\n");
    expect(csvCell('-3')).toBe("'-3");
    expect(csvCell('多行\n文本')).toBe('"多行\n文本"');
  });
});

describe('the return address after login (十 12)', () => {
  it('is a path of this origin only', () => {
    expect(safeReturn('/raw?get=/v1/x')).toBe('/raw?get=/v1/x');
    for (const bad of ['//evil.example', 'https://evil.example', '/\\evil', '/login?return=/', '/auth/callback', 3, undefined]) {
      expect(safeReturn(bad)).toBe('/');
    }
  });
});

describe('work tabs (十 6)', () => {
  const tabs = [{ id: HOME, name: 'h', pinned: true }, { id: '/raw?get=a', name: 'a' }, { id: '/orders/x', name: 'x' }];
  it('never close the home tab, and show the left neighbour of a closed active tab', () => {
    expect(closeTab(tabs, HOME, HOME).tabs).toHaveLength(3);
    expect(closeTab(tabs, '/orders/x', '/orders/x')).toMatchObject({ show: '/raw?get=a' });
    expect(closeTab(tabs, '/raw?get=a', HOME)).toMatchObject({ show: HOME });
    expect(tabIdOf('/', '/?blocking=1')).toBe(HOME);
  });
  it('follow the page they show to another part of it, never beside it (V2.199)', () => {
    const open = [{ id: HOME, name: 'h', pinned: true }, { id: '/orders/x', name: 'x', pinned: true }, { id: '/orders/x?tab=parties', name: 'x' }, { id: '/orders/y', name: 'y' }];
    // its place and what the person set on it stay; its address and name are the new ones
    expect(movedTab(open, '/orders/x', '/orders/x?tab=lines').map((t) => [t.id, !!t.pinned])).toEqual([[HOME, true], ['/orders/x?tab=lines', true], ['/orders/x?tab=parties', false], ['/orders/y', false]]);
    // a tab of the new address is there already: one is enough
    expect(movedTab(open, '/orders/x', '/orders/x?tab=parties').map((t) => [t.id, !!t.pinned])).toEqual([[HOME, true], ['/orders/x?tab=parties', true], ['/orders/y', false]]); // its pin with it
    // another record, another page and the home page keep their own tabs
    for (const [was, now] of [['/orders/x', '/orders/y'], ['/orders/x', '/shipments/x'], [HOME, '/?blocking=1'], ['/orders/x', '/orders/x']]) expect(movedTab(open, was!, now!)).toEqual(open);
  });
});

describe('the menu (十 7)', () => {
  it('shows a warehouse person no finance, a finance person no screening, everyone the to-dos', () => {
    const wh = visibleMenu({ permissions: ['org:Read', 'phy:*', 'ful:Read', 'evt:Read'], namedActions: [] });
    expect(wh.map((g) => g.id)).not.toContain('finance');
    expect(wh[0]?.items[0]?.id).toBe('todos');
    const fin = visibleMenu({ permissions: ['fin:*', 'cus:Read'], namedActions: ['cus:ReadScreening'] });
    expect(fin.flatMap((g) => g.items.map((i) => i.id))).not.toContain('screening');
    expect(visibleMenu({ permissions: [], namedActions: [] }).flatMap((g) => g.items.map((i) => i.id))).toEqual(['todos']);
  });
  it('names permissions the contract has, and a page of the router for every item (V2.196: none is still to come)', () => {
    const known = new Set(Object.values(getPermissions));
    for (const g of menu) {
      for (const i of g.items) {
        for (const p of i.perm === null ? [] : [i.perm].flat()) expect(known.has(p) || ['rate:Read', 'org:HandlePersonalDataRequests', 'fin:ConfigureSettings', 'fin:ApproveSettings', 'sea:ConfigureSettings', 'sea:ApproveSettings', 'sea:ReviewSettingsExceptions', 'com:EraseOrderContacts', 'org:RecordTransferSafeguard', 'doc:ReadProvisionRecords'].includes(p), p).toBe(true);
        expect(Object.keys(router.routesByPath), i.id).toContain(i.to.split('?')[0]);
      }
    }
  });
});

describe('the raw view (十之三 复查二)', () => {
  it('takes from the address only a to-do’s method and path, never words after it', async () => {
    const { destinationOf: dest } = await import('../api/where');
    const own = getPaths.find((path) => !path.includes('{') && dest(`GET ${path}`).kind === 'raw')!; // one no screen shows
    expect(dest(`GET ${own} 请拨打 400-000-0000`)).toMatchObject({ kind: 'raw', get: own, action: `GET ${own}` });
  });
});

describe('a built page in the menu and its tab (V2.182’s recheck, L6)', () => {
  it('the lists by their mode, the cut-offs by their own name', () => {
    expect([builtItemOf('/bookings', '?mode=SEA'), builtItemOf('/bookings', '?mode=AIR'), builtItemOf('/consolidations', '?mode=SEA'), builtItemOf('/consolidations', ''), builtItemOf('/cut-offs', '')])
      .toEqual(['sea-bookings', 'air-bookings', 'sea-consolidations', 'consolidation-workbench', 'air-bookings']);
    expect([tabTitle('/bookings?mode=SEA'), tabTitle('/consolidations?mode=AIR'), tabTitle('/cut-offs'), tabTitle('/bookings/BK-1')])
      .toEqual(['订舱 · 海运出口拼箱', '集拼 · 空运出口', '截关提醒', '订舱 BK-1']);
    // V2.183
    expect([builtItemOf('/air-movements/AM-1', ''), builtItemOf('/ocean-movements', ''), builtItemOf('/container-visits/CV-1', ''), builtItemOf('/hbl-series', '')])
      .toEqual(['hawb-series', 'hbl-series', 'containers', 'hbl-series']);
    expect([tabTitle('/air-movements'), tabTitle('/air-movements/AM-1'), tabTitle('/ocean-movements/OM-1?tab=bills'), tabTitle('/container-visits/CV-1'), tabTitle('/hawb-series')])
      .toEqual(['空运作业', '空运作业 AM-1', '海运作业 OM-1', '箱 CV-1', '分单号段']);
    // V2.188
    expect([builtItemOf('/exceptions', ''), builtItemOf('/exception-cases/K-1', ''), tabTitle('/exceptions'), tabTitle('/exception-cases/K-1')]).toEqual(['exception-cases', 'exception-cases', '异常台', '异常案 K-1']);
    // V2.190
    expect([builtItemOf('/jobs/J-1', ''), builtItemOf('/debtor-invoices/DN-1', ''), builtItemOf('/receivables/P-1', ''), builtItemOf('/fapiao', '')]).toEqual(['jobs', 'receivables', 'receivables', 'fapiao']);
    expect([tabTitle('/jobs?state=OPEN'), tabTitle('/jobs/J-1'), tabTitle('/debtor-invoices/DN-1'), tabTitle('/receivables/P-1?entity=LE'), tabTitle('/fapiao/FP-1')]).toEqual(['作业单', '作业单 J-1', '账单 DN-1', '对账单：P-1', '发票 FP-1']);
    // V2.191
    expect([tabTitle('/pools/PL-1'), tabTitle('/creditor-invoices/CI-1'), tabTitle('/payables'), tabTitle('/profit')]).toEqual(['成本池与分摊 PL-1', '供应商发票 CI-1', '应付与核对', '利润']);
    expect([builtItemOf('/creditor-invoices/CI-1', ''), builtItemOf('/pools/PL-1', '')]).toEqual(['payables', 'pools']);
    // V2.194
    expect([tabTitle('/periods?entity=LE'), tabTitle('/posting-instructions'), tabTitle('/posting-instructions/PI-1'), tabTitle('/fin-settings')]).toEqual(['期间与记账', '记账指令', '记账指令 PI-1', '财务设置']);
    // V2.196
    expect([tabTitle('/screening?tab=gate'), tabTitle('/screening-cases/SC-1'), tabTitle('/personal-data-requests/PR-1')]).toEqual(['合规筛查', '筛查案 SC-1', '个人信息 PR-1']);
    expect([builtItemOf('/screening-lists/L-1', ''), builtItemOf('/personal-data-requests/PR-1', '')]).toEqual(['screening', 'personal-data']);
    // V2.195
    expect([tabTitle('/sea-settings'), tabTitle('/onboardings/OB-1'), tabTitle('/inbound-messages'), tabTitle('/inbound-messages?connection=IC-1&message=M%2F1'), tabTitle('/inbound-connections')]).toEqual(['海运设置', '客户开通 OB-1', '入站消息', '消息 M/1', '承运人接口']);
  });
  it('has a name for the tab and a menu item for every page of the router (V2.190: the finance pages had none)', () => {
    const own = ['/', '/login', '/auth/callback', '/raw']; // the home tab, outside the tabs, and the raw view, which names its own
    const pages = Object.keys(router.routesByPath).filter((path) => !own.some((o) => path === o));
    expect(pages.length).toBeGreaterThan(40);
    const at = (path: string) => path.replace(/\$[a-zA-Z]+/g, 'x');
    expect(pages.filter((path) => tabTitle(at(path)) === zhCN.shell.notFound || !builtItemOf(at(path), ''))).toEqual([]);
  });
});
