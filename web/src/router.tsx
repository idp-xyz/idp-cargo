import { createRootRoute, createRoute, createRouter, lazyRouteComponent, Outlet, redirect } from '@tanstack/react-router';
import { getSession } from './auth/session';
import { Shell } from './shell/Shell';
import { ToDosPage } from './pages/todos/ToDosPage';
import { RawPage } from './pages/raw/RawPage';
import { NotFoundPage } from './pages/NotFoundPage';
import { CallbackPage, LoginPage } from './pages/LoginPage';

// The UI's routes (验收标准_阶段11_界面.md 十): /login and /auth/callback are open; everything else is inside the shell
// and needs a session, else /login?return=<where the person was going>.

const root = createRootRoute({ component: () => <Outlet />, notFoundComponent: NotFoundPage });

const login = createRoute({ getParentRoute: () => root, path: '/login', component: LoginPage });
const callback = createRoute({ getParentRoute: () => root, path: '/auth/callback', component: CallbackPage });

const shell = createRoute({
  getParentRoute: () => root,
  id: 'shell',
  component: Shell,
  beforeLoad: ({ location }) => {
    if (!getSession()) throw redirect({ to: '/login', search: { return: location.href }, replace: true });
  },
});

const todos = createRoute({ getParentRoute: () => shell, path: '/', component: ToDosPage });
const raw = createRoute({ getParentRoute: () => shell, path: '/raw', component: RawPage });
// each module's pages load when first opened (V2.180: the master data), so the first screen stays small
const master = {
  parties: () => import('./pages/master/parties'),
  legalEntities: () => import('./pages/master/legal-entities'),
  chargeCodes: () => import('./pages/master/charge-codes'),
  uld: () => import('./pages/master/uld'),
};
const parties = createRoute({ getParentRoute: () => shell, path: '/parties', component: lazyRouteComponent(master.parties, 'PartiesPage') });
const party = createRoute({ getParentRoute: () => shell, path: '/parties/$id', component: lazyRouteComponent(master.parties, 'PartyPage') });
const legalEntities = createRoute({ getParentRoute: () => shell, path: '/legal-entities', component: lazyRouteComponent(master.legalEntities, 'LegalEntitiesPage') });
const legalEntity = createRoute({ getParentRoute: () => shell, path: '/legal-entities/$id', component: lazyRouteComponent(master.legalEntities, 'LegalEntityPage') });
const chargeCodes = createRoute({ getParentRoute: () => shell, path: '/charge-codes', component: lazyRouteComponent(master.chargeCodes, 'ChargeCodesPage') });
const uldSpecs = createRoute({ getParentRoute: () => shell, path: '/uld-specs', component: lazyRouteComponent(master.uld, 'UldCarriersPage') });
// V2.181: quotes, rate cards, orders and shipments
const commercial = {
  quotes: () => import('./pages/commercial/quotes'),
  rateCards: () => import('./pages/commercial/rate-cards'),
  orders: () => import('./pages/commercial/orders'),
  shipments: () => import('./pages/commercial/shipments'),
};
const quotes = createRoute({ getParentRoute: () => shell, path: '/quotes', component: lazyRouteComponent(commercial.quotes, 'QuotesPage') });
const quote = createRoute({ getParentRoute: () => shell, path: '/quotes/$id', component: lazyRouteComponent(commercial.quotes, 'QuotePage') });
const rateCards = createRoute({ getParentRoute: () => shell, path: '/rate-cards', component: lazyRouteComponent(commercial.rateCards, 'RateCardsPage') });
const rateCard = createRoute({ getParentRoute: () => shell, path: '/rate-cards/$id', component: lazyRouteComponent(commercial.rateCards, 'RateCardPage') });
const orders = createRoute({ getParentRoute: () => shell, path: '/orders', component: lazyRouteComponent(commercial.orders, 'OrdersPage') });
const order = createRoute({ getParentRoute: () => shell, path: '/orders/$id', component: lazyRouteComponent(commercial.orders, 'OrderPage') });
const shipments = createRoute({ getParentRoute: () => shell, path: '/shipments', component: lazyRouteComponent(commercial.shipments, 'ShipmentsPage') });
const shipment = createRoute({ getParentRoute: () => shell, path: '/shipments/$id', component: lazyRouteComponent(commercial.shipments, 'ShipmentPage') });
// V2.182: consolidations and bookings
const consol = {
  consolidations: () => import('./pages/consolidations/consolidations'),
  bookings: () => import('./pages/consolidations/bookings'),
};
const consolidations = createRoute({ getParentRoute: () => shell, path: '/consolidations', component: lazyRouteComponent(consol.consolidations, 'ConsolidationsPage') });
const consolidation = createRoute({ getParentRoute: () => shell, path: '/consolidations/$id', component: lazyRouteComponent(consol.consolidations, 'ConsolidationPage') });
const bookings = createRoute({ getParentRoute: () => shell, path: '/bookings', component: lazyRouteComponent(consol.bookings, 'BookingsPage') });
const booking = createRoute({ getParentRoute: () => shell, path: '/bookings/$id', component: lazyRouteComponent(consol.bookings, 'BookingPage') });
const cutOffs = createRoute({ getParentRoute: () => shell, path: '/cut-offs', component: lazyRouteComponent(consol.bookings, 'CutOffsPage') });
// V2.183: air and ocean movements, their series, container visits
const mv = {
  air: () => import('./pages/movements/air'),
  sea: () => import('./pages/movements/sea'),
  containers: () => import('./pages/movements/containers'),
};
const airMovements = createRoute({ getParentRoute: () => shell, path: '/air-movements', component: lazyRouteComponent(mv.air, 'AirMovementsPage') });
const airMovement = createRoute({ getParentRoute: () => shell, path: '/air-movements/$id', component: lazyRouteComponent(mv.air, 'AirMovementPage') });
const hawbSeries = createRoute({ getParentRoute: () => shell, path: '/hawb-series', component: lazyRouteComponent(mv.air, 'HawbSeriesPage') });
const oceanMovements = createRoute({ getParentRoute: () => shell, path: '/ocean-movements', component: lazyRouteComponent(mv.sea, 'OceanMovementsPage') });
const oceanMovement = createRoute({ getParentRoute: () => shell, path: '/ocean-movements/$id', component: lazyRouteComponent(mv.sea, 'OceanMovementPage') });
const hblSeries = createRoute({ getParentRoute: () => shell, path: '/hbl-series', component: lazyRouteComponent(mv.sea, 'HblSeriesPage') });
const containerVisits = createRoute({ getParentRoute: () => shell, path: '/container-visits', component: lazyRouteComponent(mv.containers, 'ContainerVisitsPage') });
const containerVisit = createRoute({ getParentRoute: () => shell, path: '/container-visits/$id', component: lazyRouteComponent(mv.containers, 'ContainerVisitPage') });
// V2.184: receiving
const wh = { receiving: () => import('./pages/warehouse/receiving'), loading: () => import('./pages/warehouse/loading') };
const receiving = createRoute({ getParentRoute: () => shell, path: '/receiving', component: lazyRouteComponent(wh.receiving, 'ReceivingPage') });
const cargoLot = createRoute({ getParentRoute: () => shell, path: '/cargo-lots/$id', component: lazyRouteComponent(wh.receiving, 'CargoLotPage') });
// V2.185: loading
const loading = createRoute({ getParentRoute: () => shell, path: '/loading', component: lazyRouteComponent(wh.loading, 'LoadingPage') });
const loadExecution = createRoute({ getParentRoute: () => shell, path: '/load-executions/$id', component: lazyRouteComponent(wh.loading, 'LoadExecutionPage') });
// V2.186: documents
const dc = { documents: () => import('./pages/documents/documents'), dispatch: () => import('./pages/documents/dispatch'), authorities: () => import('./pages/documents/authorities') };
const documents = createRoute({ getParentRoute: () => shell, path: '/documents', component: lazyRouteComponent(dc.documents, 'DocumentsPage') });
const documentPage = createRoute({ getParentRoute: () => shell, path: '/documents/$id', component: lazyRouteComponent(dc.documents, 'DocumentPage') });
const dispatch = createRoute({ getParentRoute: () => shell, path: '/dispatches/$id', component: lazyRouteComponent(dc.dispatch, 'DispatchPage') });
const authorities = createRoute({ getParentRoute: () => shell, path: '/issuance-authorities', component: lazyRouteComponent(dc.authorities, 'AuthoritiesPage') });
// V2.187: tracking
const tr = { milestones: () => import('./pages/tracking/milestones'), reports: () => import('./pages/tracking/carrier-reports') };
const milestones = createRoute({ getParentRoute: () => shell, path: '/milestones', component: lazyRouteComponent(tr.milestones, 'MilestonesPage') });
const timeline = createRoute({ getParentRoute: () => shell, path: '/milestones/$kind/$id', component: lazyRouteComponent(tr.milestones, 'TimelinePage') });
const carrierReports = createRoute({ getParentRoute: () => shell, path: '/carrier-reports', component: lazyRouteComponent(tr.reports, 'CarrierReportsPage') });
// V2.188: exception cases
const ex = { exceptions: () => import('./pages/exceptions/exceptions') };
const exceptions = createRoute({ getParentRoute: () => shell, path: '/exceptions', component: lazyRouteComponent(ex.exceptions, 'ExceptionsPage') });
const exceptionCase = createRoute({ getParentRoute: () => shell, path: '/exception-cases/$id', component: lazyRouteComponent(ex.exceptions, 'CasePage') });
// V2.189: one-step operations
const op = { operations: () => import('./pages/operations/operations') };
const operations = createRoute({ getParentRoute: () => shell, path: '/operations', component: lazyRouteComponent(op.operations, 'OperationsPage') });
const operation = createRoute({ getParentRoute: () => shell, path: '/operations/$id', component: lazyRouteComponent(op.operations, 'OperationPage') });

// V2.190: jobs, notes, receivables and fapiao
const fin = {
  jobs: () => import('./pages/finance/jobs'),
  notes: () => import('./pages/finance/notes'),
  receivables: () => import('./pages/finance/receivables'),
  fapiao: () => import('./pages/finance/fapiao'),
  // V2.191: the payables, the cost pools and the profit
  payables: () => import('./pages/finance/payables'),
  creditorInvoice: () => import('./pages/finance/creditor-invoice'),
  pools: () => import('./pages/finance/pools'),
  pool: () => import('./pages/finance/pool'),
  profit: () => import('./pages/finance/profit'),
  // V2.193: the credit, the receipts and the payments
  credit: () => import('./pages/finance/credit'),
  receipts: () => import('./pages/finance/receipts'),
  payments: () => import('./pages/finance/payments'),
  // V2.194: the month end and the finance settings
  periods: () => import('./pages/finance/periods'),
  postings: () => import('./pages/finance/postings'),
  settings: () => import('./pages/finance/fin-settings'),
};
const jobs = createRoute({ getParentRoute: () => shell, path: '/jobs', component: lazyRouteComponent(fin.jobs, 'JobsPage') });
const job = createRoute({ getParentRoute: () => shell, path: '/jobs/$id', component: lazyRouteComponent(fin.jobs, 'JobPage') });
const note = createRoute({ getParentRoute: () => shell, path: '/debtor-invoices/$id', component: lazyRouteComponent(fin.notes, 'NotePage') });
const receivables = createRoute({ getParentRoute: () => shell, path: '/receivables', component: lazyRouteComponent(fin.receivables, 'ReceivablesPage') });
const statement = createRoute({ getParentRoute: () => shell, path: '/receivables/$id', component: lazyRouteComponent(fin.receivables, 'StatementPage') });
const fapiaoList = createRoute({ getParentRoute: () => shell, path: '/fapiao', component: lazyRouteComponent(fin.fapiao, 'FapiaoListPage') });
const fapiaoPage = createRoute({ getParentRoute: () => shell, path: '/fapiao/$id', component: lazyRouteComponent(fin.fapiao, 'FapiaoPage') });
const payables = createRoute({ getParentRoute: () => shell, path: '/payables', component: lazyRouteComponent(fin.payables, 'PayablesPage') });
const creditorInvoice = createRoute({ getParentRoute: () => shell, path: '/creditor-invoices/$id', component: lazyRouteComponent(fin.creditorInvoice, 'CreditorInvoicePage') });
const pools = createRoute({ getParentRoute: () => shell, path: '/pools', component: lazyRouteComponent(fin.pools, 'PoolsPage') });
const pool = createRoute({ getParentRoute: () => shell, path: '/pools/$id', component: lazyRouteComponent(fin.pool, 'PoolPage') });
const profit = createRoute({ getParentRoute: () => shell, path: '/profit', component: lazyRouteComponent(fin.profit, 'ProfitPage') });
const credit = createRoute({ getParentRoute: () => shell, path: '/credit', component: lazyRouteComponent(fin.credit, 'CreditPage') });
const creditAccount = createRoute({ getParentRoute: () => shell, path: '/credit/$id', component: lazyRouteComponent(fin.credit, 'CreditAccountPage') });
const receipts = createRoute({ getParentRoute: () => shell, path: '/receipts', component: lazyRouteComponent(fin.receipts, 'ReceiptsPage') });
const receipt = createRoute({ getParentRoute: () => shell, path: '/receipts/$id', component: lazyRouteComponent(fin.receipts, 'ReceiptPage') });
const payments = createRoute({ getParentRoute: () => shell, path: '/payments', component: lazyRouteComponent(fin.payments, 'PaymentsPage') });
const payment = createRoute({ getParentRoute: () => shell, path: '/payments/$id', component: lazyRouteComponent(fin.payments, 'PaymentPage') });
const periods = createRoute({ getParentRoute: () => shell, path: '/periods', component: lazyRouteComponent(fin.periods, 'PeriodsPage') });
const postings = createRoute({ getParentRoute: () => shell, path: '/posting-instructions', component: lazyRouteComponent(fin.postings, 'PostingsPage') });
const posting = createRoute({ getParentRoute: () => shell, path: '/posting-instructions/$id', component: lazyRouteComponent(fin.postings, 'PostingPage') });
const finSettings = createRoute({ getParentRoute: () => shell, path: '/fin-settings', component: lazyRouteComponent(fin.settings, 'FinSettingsPage') });

// V2.195: the settings of the other contexts, the customer onboarding, the carriers' interface
const st = {
  sea: () => import('./pages/settings/sea'),
  company: () => import('./pages/settings/company'),
  onboardings: () => import('./pages/settings/onboardings'),
  connections: () => import('./pages/integration/connections'),
  messages: () => import('./pages/integration/messages'),
};
const seaSettings = createRoute({ getParentRoute: () => shell, path: '/sea-settings', component: lazyRouteComponent(st.sea, 'SeaSettingsPage') });
const phySettings = createRoute({ getParentRoute: () => shell, path: '/phy-settings', component: lazyRouteComponent(st.company, 'PhySettingsPage') });
const evtSettings = createRoute({ getParentRoute: () => shell, path: '/evt-settings', component: lazyRouteComponent(st.company, 'EvtSettingsPage') });
const onboardings = createRoute({ getParentRoute: () => shell, path: '/onboardings', component: lazyRouteComponent(st.onboardings, 'OnboardingsPage') });
const onboarding = createRoute({ getParentRoute: () => shell, path: '/onboardings/$id', component: lazyRouteComponent(st.onboardings, 'OnboardingPage') });
const inboundConnections = createRoute({ getParentRoute: () => shell, path: '/inbound-connections', component: lazyRouteComponent(st.connections, 'ConnectionsPage') });
const inboundMessages = createRoute({ getParentRoute: () => shell, path: '/inbound-messages', component: lazyRouteComponent(st.messages, 'MessagesPage') });

// V2.196: screening and personal data
const pd = {
  screening: () => import('./pages/compliance/screening'),
  case: () => import('./pages/compliance/case'),
  list: () => import('./pages/compliance/list'),
  requests: () => import('./pages/privacy/requests'),
  request: () => import('./pages/privacy/request'),
};
const screening = createRoute({ getParentRoute: () => shell, path: '/screening', component: lazyRouteComponent(pd.screening, 'ScreeningPage') });
const screeningCase = createRoute({ getParentRoute: () => shell, path: '/screening-cases/$id', component: lazyRouteComponent(pd.case, 'ScreeningCasePage') });
const screeningList = createRoute({ getParentRoute: () => shell, path: '/screening-lists/$id', component: lazyRouteComponent(pd.list, 'ScreeningListPage') });
const dataRequests = createRoute({ getParentRoute: () => shell, path: '/personal-data-requests', component: lazyRouteComponent(pd.requests, 'PrivacyPage') });
const dataRequest = createRoute({ getParentRoute: () => shell, path: '/personal-data-requests/$id', component: lazyRouteComponent(pd.request, 'PersonalDataRequestPage') });

// V2.192: customs, house manifests and cargo release
const cu = {
  cases: () => import('./pages/customs/cases'),
  case: () => import('./pages/customs/case'),
  declaration: () => import('./pages/customs/declaration'),
  capabilities: () => import('./pages/customs/capabilities'),
  manifests: () => import('./pages/customs/manifests'),
  manifest: () => import('./pages/customs/manifest'),
  releases: () => import('./pages/customs/releases'),
  release: () => import('./pages/customs/release'),
};
const customsCases = createRoute({ getParentRoute: () => shell, path: '/customs-cases', component: lazyRouteComponent(cu.cases, 'CustomsCasesPage') });
const customsCase = createRoute({ getParentRoute: () => shell, path: '/customs-cases/$id', component: lazyRouteComponent(cu.case, 'CasePage') });
const declaration = createRoute({ getParentRoute: () => shell, path: '/export-declarations/$id', component: lazyRouteComponent(cu.declaration, 'DeclarationPage') });
const capabilities = createRoute({ getParentRoute: () => shell, path: '/filing-capabilities', component: lazyRouteComponent(cu.capabilities, 'CapabilitiesPage') });
const houseManifests = createRoute({ getParentRoute: () => shell, path: '/house-manifests', component: lazyRouteComponent(cu.manifests, 'HouseManifestsPage') });
const houseManifest = createRoute({ getParentRoute: () => shell, path: '/house-manifests/$id', component: lazyRouteComponent(cu.manifest, 'HouseManifestPage') });
const cargoReleases = createRoute({ getParentRoute: () => shell, path: '/cargo-releases', component: lazyRouteComponent(cu.releases, 'CargoReleasesPage') });
const cargoRelease = createRoute({ getParentRoute: () => shell, path: '/cargo-releases/$id', component: lazyRouteComponent(cu.release, 'CargoReleasePage') });

// The address's query as plain text (?due=1&role=ops), not TanStack's JSON values (?due=%221%22): links stay readable and
// what the pages read is a string they check themselves.
export function parseSearch(q: string): Record<string, string> {
  return Object.fromEntries(new URLSearchParams(q.startsWith('?') ? q.slice(1) : q));
}

export function stringifySearch(o: Record<string, unknown>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(o)) if (v !== undefined && v !== null && v !== '' && v !== false) p.set(k, v === true ? '1' : String(v));
  const q = p.toString();
  return q ? `?${q}` : '';
}

export const router = createRouter({
  routeTree: root.addChildren([login, callback, shell.addChildren([todos, raw, parties, party, legalEntities, legalEntity, chargeCodes, uldSpecs, quotes, quote, rateCards, rateCard, orders, order, shipments, shipment, consolidations, consolidation, bookings, booking, cutOffs,
    airMovements, airMovement, hawbSeries, oceanMovements, oceanMovement, hblSeries, containerVisits, containerVisit,
    receiving, cargoLot, loading, loadExecution, documents, documentPage, dispatch, authorities, milestones, timeline, carrierReports, exceptions, exceptionCase, operations, operation,
    jobs, job, note, receivables, statement, fapiaoList, fapiaoPage, payables, creditorInvoice, pools, pool, profit, credit, creditAccount, receipts, receipt, payments, payment, periods, postings, posting, finSettings,
    customsCases, customsCase, declaration, capabilities, houseManifests, houseManifest, cargoReleases, cargoRelease,
    seaSettings, phySettings, evtSettings, onboardings, onboarding, inboundConnections, inboundMessages, screening, screeningCase, screeningList, dataRequests, dataRequest])]),
  defaultNotFoundComponent: NotFoundPage,
  // another record is another page: what was typed, chosen or opened for one is never shown, or sent, for the next
  // (V2.192's review, H1). A tab or a filter, in the query, keeps the page.
  defaultRemountDeps: ({ params }) => params,
  parseSearch,
  stringifySearch,
});
