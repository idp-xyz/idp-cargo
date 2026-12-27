import { getPaths } from './get-paths';
import { zhCN } from '../i18n/zh-CN';
import { matchesTemplate } from './paths';

// Where a to-do is handled (验收标准_阶段11_界面.md 十 21): the API gives it as text, "GET /v1/consolidations/C-1/workbench"
// or "POST /v1/load-executions/L-1/discrepancies/2/resolve". The UI opens the screen that handles it; for a path without a
// screen of its own, a read-only tab with the answer of the nearest GET.

export type Destination =
  | { kind: 'screen'; href: string; action: string }
  | { kind: 'raw'; get: string; method: 'GET' | 'POST'; action: string; area: string }
  | { kind: 'text'; text: string; area?: string };

/** What a path is about, by its start (the area's name is in the dictionary). Every GET of the
 * contract but the UI's own reads (/v1/me, /v1/enumerations, /v1/reference, /v1/to-dos) has one: a test holds it. */
const areas: ReadonlyArray<readonly [prefix: string, area: keyof typeof zhCN.areas]> = [
  ['/v1/parties', 'parties'],
  ['/v1/legal-entities', 'legalEntities'],
  ['/v1/quotes', 'rates'],
  ['/v1/rate-cards', 'rates'],
  ['/v1/rate-snapshots', 'rates'],
  ['/v1/charge-codes', 'chargeCodes'],
  ['/v1/service-levels', 'rates'],
  ['/v1/orders', 'orders'],
  ['/v1/order-policies', 'orders'],
  ['/v1/shipments', 'shipments'],
  ['/v1/consolidations', 'consolidations'],
  ['/v1/bookings', 'bookings'],
  ['/v1/carrier-bookings', 'bookings'],
  ['/v1/booking-references', 'bookings'],
  ['/v1/cut-offs', 'bookings'],
  ['/v1/air-movements', 'air'],
  ['/v1/air-movement-summaries', 'air'],
  ['/v1/ocean-movement-summaries', 'sea'],
  ['/v1/container-visit-summaries', 'sea'],
  ['/v1/hawb-series', 'air'],
  ['/v1/ocean-movements', 'sea'],
  ['/v1/hbl-series', 'sea'],
  ['/v1/container-visits', 'sea'],
  ['/v1/cargo-lots', 'receipt'],
  ['/v1/cargo-lot-summaries', 'receipt'],
  ['/v1/discrepancies', 'conditions'],
  ['/v1/load-executions', 'loading'],
  ['/v1/load-execution-summaries', 'loading'],
  ['/v1/documents', 'documents'],
  ['/v1/document-summaries', 'documents'],
  ['/v1/dispatches', 'documents'],
  ['/v1/issuance-authorities', 'documents'],
  ['/v1/carrier-documents', 'documents'],
  ['/v1/movements', 'documents'],
  ['/v1/house-waybills', 'documents'],
  ['/v1/house-bills', 'documents'],
  ['/v1/contact-transfers', 'documents'],
  ['/v1/contact-provisions', 'documents'],
  ['/v1/evidence', 'tracking'],
  ['/v1/carrier-evidence-summaries', 'tracking'],
  ['/v1/carrier-fact-summaries', 'tracking'],
  ['/v1/exception-cases', 'exceptions'],
  ['/v1/exception-case-summaries', 'exceptions'],
  ['/v1/operations', 'exceptions'],
  ['/v1/operation-summaries', 'exceptions'],
  ['/v1/date-changes-awaiting-customer', 'exceptions'],
  ['/v1/pieces-awaiting-flight', 'exceptions'],
  ['/v1/fin/posting-instructions', 'periods'],
  ['/v1/fin/posting-instruction-summaries', 'periods'],
  ['/v1/fin/legal-entities', 'finSettings'],
  ['/v1/fin/settings', 'finSettings'],
  ['/v1/fin/debtor-invoices', 'receivables'],
  ['/v1/fin/receipts', 'receipts'],
  ['/v1/fin/debtor-receipt-summaries', 'receipts'],
  ['/v1/fin/billing-profiles', 'receivables'],
  ['/v1/fin/creditor-invoices', 'payables'],
  ['/v1/fin/creditor-payments', 'payments'],
  ['/v1/fin/creditor-payment-summaries', 'payments'],
  ['/v1/fin/fapiao', 'fapiao'],
  ['/v1/fin/pools', 'pools'],
  ['/v1/fin/cost-review-requests', 'profit'],
  ['/v1/fin', 'jobs'],
  ['/v1/export-declarations', 'customs'],
  ['/v1/customs-cases', 'customs'],
  ['/v1/customs-receipts', 'customs'],
  ['/v1/filing-capabilities', 'customs'],
  ['/v1/house-manifests', 'manifests'],
  ['/v1/cargo-releases', 'releases'],
  ['/v1/customs-case-summaries', 'customs'],
  ['/v1/house-manifest-summaries', 'manifests'],
  ['/v1/cargo-release-summaries', 'releases'],
  ['/v1/evidence-files', 'customs'],
  ['/v1/screening', 'screening'],
  ['/v1/personal-data-requests', 'privacy'],
  ['/v1/order-contact-erasures', 'privacy'],
  ['/v1/inbound', 'inbound'],
  ['/v1/onboardings', 'onboarding'],
  ['/v1/onboarding-profiles', 'onboarding'],
  ['/v1/evt-settings', 'settings'],
  ['/v1/phy-settings', 'settings'],
  ['/v1/sea-settings', 'settings'],
];

/** A segment of a path as a value of the query: Go's url.PathEscape leaves & and + as they are. */
function inQuery(segment: string): string {
  try {
    return encodeURIComponent(decodeURIComponent(segment));
  } catch {
    return encodeURIComponent(segment);
  }
}

/** The screens built so far, by the start of the API path they show: a to-do's where opens them (V2.180 to V2.182). */
const screens: ReadonlyArray<readonly [pattern: RegExp, href: (m: RegExpExecArray) => string]> = [
  // V2.187: a subject's milestones open its timeline (an evidence conflict's case points there); before the subjects' own pages
  [/^\/v1\/shipments\/([^/]+)\/milestones/, (m) => `/milestones/shipment/${m[1]}`],
  [/^\/v1\/consolidations\/([^/]+)\/milestones/, (m) => `/milestones/consolidation/${m[1]}`],
  // V2.192: what is missing of a shipment's customs is opened on its tab, a document's manifests and release on its own
  [/^\/v1\/shipments\/([^/]+)\/customs-(?:case|release)/, (m) => `/shipments/${m[1]}?tab=customs`],
  [/^\/v1\/documents\/([^/]+)\/(?:house-manifests|cargo-releases)/, (m) => `/documents/${m[1]}?tab=release`],
  // V2.188's review, M3: a date answer is recorded on the exceptions desk, a capacity change handled on the consolidation's 异常与审计
  [/^\/v1\/shipments\/([^/]+)\/date-answers/, (m) => `/exceptions?shipment=${m[1]}`],
  [/^\/v1\/consolidations\/([^/]+)\/workbench/, (m) => `/consolidations/${m[1]}?tab=audit`],
  [/^\/v1\/carrier-evidence-summaries(\/|$)/, () => '/carrier-reports'],
  [/^\/v1\/carrier-fact-summaries(\/|$)/, () => '/carrier-reports?tab=sea'],
  [/^\/v1\/parties\/([^/]+)\/contacts/, (m) => `/parties/${m[1]}?tab=contacts`], // V2.196: the contacts of a party archived long ago
  [/^\/v1\/parties\/([^/]+)/, (m) => `/parties/${m[1]}`],
  [/^\/v1\/legal-entities\/([^/]+)/, (m) => `/legal-entities/${m[1]}`],
  [/^\/v1\/charge-codes(\/|$)/, () => '/charge-codes'],
  // V2.181
  [/^\/v1\/quotes\/([^/]+)/, (m) => `/quotes/${m[1]}`],
  [/^\/v1\/rate-cards\/([^/]+)/, (m) => `/rate-cards/${m[1]}`],
  [/^\/v1\/orders\/([^/]+)/, (m) => `/orders/${m[1]}`],
  [/^\/v1\/shipments\/([^/]+)/, (m) => `/shipments/${m[1]}`],
  // V2.182
  [/^\/v1\/consolidations\/([^/]+)/, (m) => `/consolidations/${m[1]}`],
  [/^\/v1\/bookings\/([^/]+)/, (m) => `/bookings/${m[1]}`],
  [/^\/v1\/cut-offs(\/|$)/, () => '/cut-offs'],
  // V2.183
  [/^\/v1\/air-movements\/([^/]+)/, (m) => `/air-movements/${m[1]}`],
  [/^\/v1\/hawb-series(\/|$)/, () => '/hawb-series'],
  [/^\/v1\/ocean-movements\/([^/]+)/, (m) => `/ocean-movements/${m[1]}`],
  [/^\/v1\/hbl-series(\/|$)/, () => '/hbl-series'],
  [/^\/v1\/container-visits\/([^/]+)/, (m) => `/container-visits/${m[1]}`],
  // V2.184
  [/^\/v1\/cargo-lots\/([^/]+)/, (m) => `/cargo-lots/${m[1]}`],
  // V2.185
  [/^\/v1\/load-executions\/([^/]+)/, (m) => `/load-executions/${m[1]}`],
  // V2.186
  [/^\/v1\/documents\/([^/]+)\/pending/, (m) => `/documents/${m[1]}?tab=pending`],
  [/^\/v1\/documents\/([^/]+)/, (m) => `/documents/${m[1]}`],
  [/^\/v1\/document-summaries(\/|$)/, () => '/documents'],
  [/^\/v1\/dispatches\/([^/]+)/, (m) => `/dispatches/${m[1]}`],
  [/^\/v1\/issuance-authorities(\/|$)/, () => '/issuance-authorities'],
  [/^\/v1\/movements\/([^/]+)\/pending-documents/, (m) => `/ocean-movements/${m[1]}?tab=bills`],
  // V2.188
  [/^\/v1\/exception-cases\/([^/]+)/, (m) => `/exception-cases/${m[1]}`],
  [/^\/v1\/(exception-cases|exception-case-summaries|date-changes-awaiting-customer|pieces-awaiting-flight)$/, () => '/exceptions'],
  // V2.189: a stopped one-step operation's to-do opens its page
  [/^\/v1\/operations\/([^/]+)/, (m) => `/operations/${m[1]}`],
  [/^\/v1\/(operations|operation-summaries)$/, () => '/operations'],
  // V2.190
  [/^\/v1\/fin\/shipments\/([^/]+)\/jobs/, (m) => `/shipments/${m[1]}?tab=jobs`],
  [/^\/v1\/fin\/jobs\/([^/]+)/, (m) => `/jobs/${m[1]}`],
  [/^\/v1\/fin\/(jobs|job-summaries)$/, () => '/jobs'],
  [/^\/v1\/fin\/debtor-invoices\/([^/]+)/, (m) => `/debtor-invoices/${m[1]}`],
  [/^\/v1\/fin\/debtor-invoice-summaries$/, () => '/receivables'],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/debtors\/([^/]+)\/(?:open-items|statement)$/, (m) => `/receivables/${m[2]}?entity=${m[1]}`],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/debit-notes-on-changed-documents$/, (m) => `/receivables?entity=${m[1]}`],
  [/^\/v1\/fin\/fapiao\/([^/]+)/, (m) => `/fapiao/${m[1]}`],
  [/^\/v1\/fin\/(fapiao|fapiao-summaries)$/, () => '/fapiao'],
  [/^\/v1\/fin\/billing-profiles\/([^/]+)/, (m) => `/parties/${m[1]}?tab=billing`],
  // V2.191
  [/^\/v1\/fin\/creditor-invoices\/([^/]+)/, (m) => `/creditor-invoices/${m[1]}`],
  [/^\/v1\/fin\/(creditor-invoices|creditor-invoice-summaries)$/, () => '/payables'],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/creditors\/([^/]+)\/(?:accruals|account)$/, (m) => `/payables?entity=${m[1]}&creditor=${m[2]}`],
  [/^\/v1\/fin\/pools\/([^/]+)\/previews\/([^/]+)/, (m) => `/pools/${m[1]}?tab=shares&preview=${m[2]}`],
  [/^\/v1\/fin\/pools\/([^/]+)/, (m) => `/pools/${m[1]}`],
  [/^\/v1\/fin\/(pools|pool-summaries)$/, () => '/pools'],
  [/^\/v1\/fin\/consolidations\/([^/]+)\/profit$/, (m) => `/consolidations/${m[1]}?tab=money`],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/job-profits$/, (m) => `/profit?entity=${m[1]}`],
  [/^\/v1\/fin\/cost-review-requests(\/|$)/, () => '/profit'],
  // V2.193
  [/^\/v1\/fin\/receipts\/([^/]+)/, (m) => `/receipts/${m[1]}`],
  [/^\/v1\/fin\/(receipts|debtor-receipt-summaries)$/, () => '/receipts'],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/debtors\/([^/]+)\/receipts$/, (m) => `/receipts?entity=${m[1]}&debtor=${m[2]}`],
  [/^\/v1\/fin\/creditor-payments\/([^/]+)/, (m) => `/payments/${m[1]}`],
  [/^\/v1\/fin\/(creditor-payments|creditor-payment-summaries)$/, () => '/payments'],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/creditors\/([^/]+)\/payments$/, (m) => `/payments?entity=${m[1]}&creditor=${m[2]}`],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/debtors\/([^/]+)\/credit(?:-|$)/, (m) => `/credit/${m[2]}?entity=${m[1]}`],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/credit-exposure$/, (m) => `/credit?entity=${m[1]}`],
  // V2.194
  [/^\/v1\/fin\/posting-instructions\/([^/]+)/, (m) => `/posting-instructions/${m[1]}`],
  [/^\/v1\/fin\/(posting-instructions|posting-instruction-summaries)$/, () => '/posting-instructions'],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/accounting-periods(\/|$)/, (m) => `/periods?entity=${m[1]}`],
  // the subscription that waits for a key does not say for which legal entity
  [/^\/v1\/fin\/legal-entities\/\{legal_entity_id\}\/posting-keys$/, () => '/periods?tab=keys'],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/(?:posting-keys|posting-subjects)$/, (m) => `/periods?entity=${m[1]}&tab=keys`],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/closable-jobs$/, (m) => `/periods?entity=${m[1]}&tab=jobs`],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/after-the-fact(?:-pending$|\/([^/]+))/, (m) => `/fin-settings?entity=${m[1]}&tab=after${m[2] ? `&week=${m[2]}` : ''}`],
  [/^\/v1\/fin\/legal-entities\/([^/]+)\/policy$/, (m) => `/fin-settings?entity=${m[1]}`],
  [/^\/v1\/fin\/(settings|settings-catalogue|settings-changes)(\/|$)/, () => '/fin-settings?tab=rules'],
  [/^\/v1\/fin\/(settings-self-approvals|settings-exceptions)$/, () => '/fin-settings?tab=exceptions'],
  // V2.195: a message by its connection and the carrier's number, which the address carries in the query
  [/^\/v1\/inbound-messages\/([^/]+)\/([^/]+)$/, (m) => `/inbound-messages?connection=${m[1]}&message=${inQuery(m[2]!)}`],
  [/^\/v1\/inbound-messages$/, () => '/inbound-messages'],
  [/^\/v1\/inbound-connections(\/|$)/, () => '/inbound-connections'],
  [/^\/v1\/onboardings\/([^/]+)/, (m) => `/onboardings/${m[1]}`],
  [/^\/v1\/(onboardings|onboarding-profiles)$/, () => '/onboardings'],
  [/^\/v1\/sea-settings-(?:self-approvals|exceptions)$/, () => '/sea-settings?tab=exceptions'],
  [/^\/v1\/(sea|phy|evt)-settings(?:-|\/|$)/, (m) => `/${m[1]}-settings`],
  // V2.196
  [/^\/v1\/screening-cases\/held$/, () => '/screening'],
  [/^\/v1\/screening-cases\/([^/]+)/, (m) => `/screening-cases/${m[1]}`],
  [/^\/v1\/screening-lists\/([^/]+)/, (m) => `/screening-lists/${m[1]}`],
  [/^\/v1\/screening-lists$/, () => '/screening?tab=lists'],
  [/^\/v1\/screening-gate$/, () => '/screening?tab=gate'],
  [/^\/v1\/personal-data-requests\/([^/]+)/, (m) => `/personal-data-requests/${m[1]}`],
  [/^\/v1\/personal-data-requests$/, () => '/personal-data-requests'],
  [/^\/v1\/order-contact-erasures$/, () => '/personal-data-requests?tab=due'],
  [/^\/v1\/(?:contact-transfers|contact-provisions)(\/|$)/, () => '/personal-data-requests?tab=transfers'],
  // V2.192
  [/^\/v1\/customs-cases\/([^/]+)\/receipts/, (m) => `/customs-cases/${m[1]}?tab=receipts`],
  [/^\/v1\/customs-cases\/([^/]+)/, (m) => `/customs-cases/${m[1]}`],
  [/^\/v1\/(customs-cases|customs-case-summaries)$/, () => '/customs-cases'],
  [/^\/v1\/export-declarations\/([^/]+)/, (m) => `/export-declarations/${m[1]}`],
  [/^\/v1\/filing-capabilities(\/|$)/, () => '/filing-capabilities'],
  [/^\/v1\/(house-manifests\/to-update)$/, () => '/house-manifests?show=UPDATE'],
  [/^\/v1\/house-manifests\/([^/]+)\/receipts/, (m) => `/house-manifests/${m[1]}?tab=receipts`],
  [/^\/v1\/house-manifests\/([^/]+)/, (m) => `/house-manifests/${m[1]}`],
  [/^\/v1\/house-manifest-summaries$/, () => '/house-manifests'],
  [/^\/v1\/cargo-releases\/to-revoke$/, () => '/cargo-releases?phase=CONDITIONS_CHANGED'],
  [/^\/v1\/cargo-releases\/([^/]+)/, (m) => `/cargo-releases/${m[1]}`],
  [/^\/v1\/(cargo-releases|cargo-release-summaries)$/, () => '/cargo-releases'],
];

/** The UI's own reads, which no screen stands for. */
export const ownReads = ['/v1/me', '/v1/people', '/v1/enumerations', '/v1/reference', '/v1/to-dos'];

/** What a path is about; the first, most specific prefix wins. */
export function areaOf(path: string): { area: string } | undefined {
  const hit = areas.find(([prefix]) => path === prefix || path.startsWith(`${prefix}/`) || path.startsWith(`${prefix}-`));
  return hit ? { area: zhCN.areas[hit[1]] } : undefined;
}

/** Reports whether path (concrete, no placeholder) is one of the API's GETs. */
export function isReadable(path: string, templates: readonly string[] = getPaths): boolean {
  return !path.includes('{') && templates.some((t) => matchesTemplate(path, t));
}

/** Maps a to-do's where to the place that handles it. */
export function destinationOf(where: string, templates: readonly string[] = getPaths): Destination {
  const text = where.trim();
  const m = /^(GET|POST)\s+(\/v1\/[^\s?,;()]*)(\?[^\s,;()]*)?/.exec(text);
  if (!m) return { kind: 'text', text };
  const method = m[1] as 'GET' | 'POST';
  const action = m[0]; // the method and the path; the words after it are not carried through the address
  for (const [pattern, href] of screens) {
    const s = pattern.exec(m[2]!);
    const to = s ? href(s) : '{';
    if (!to.includes('{')) return { kind: 'screen', href: to, action }; // a placeholder names no record
  }
  const path = m[2]!.replace(/\/+$/, '');
  const where_ = areaOf(path);
  if (method === 'GET' && isReadable(path, templates)) {
    return { kind: 'raw', get: path + (m[3] ?? ''), method, action, area: where_?.area ?? '' };
  }
  const segs = path.split('/');
  for (let n = segs.length - 1; n > 2; n--) {
    const up = segs.slice(0, n).join('/');
    if (isReadable(up, templates)) {
      return { kind: 'raw', get: up, method, action, area: where_?.area ?? '' };
    }
  }
  return { kind: 'text', text, ...where_ };
}
