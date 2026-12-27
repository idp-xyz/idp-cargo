import { expect, type APIRequestContext, type Browser, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// The ground the browser walks of a tenant of their own lay through the API, as the stage 4 walk lays it (V2.189's
// operations.spec.ts, shared since V2.190): a forwarder LE with a shipper, a consignee, the airline MU and customers;
// houses quoted, ordered, planned and confirmed PVG to JFK; consolidations, bookings and air movements; cartons received,
// tendered and flown. Then the walks' sign-in, dialog and axe helpers.

export type Body = Record<string, unknown>;
const at = Date.now() - 48 * 3_600_000;
export const hours = (h: number) => new Date(at + h * 3_600_000).toISOString().replace(/\.\d+Z$/, 'Z');
export const iata = (code: string) => ({ scheme: 'IATA', code });
export const kg = (amount: number) => ({ unit: 'KGM', amount });
export const cny = (minor: number) => ({ currency: 'CNY', minor });
export const proof = (source: string, reference: string, h: number) => ({ source, reference, occurred_at: hours(h) });
/** A flight as the airline's reports name it, on the day it departs: MU587/24DEC. */
export function flightOf(flight: string, h: number): string {
  const d = new Date(at + h * 3_600_000);
  return `${flight}/${String(d.getUTCDate()).padStart(2, '0')}${d.toLocaleString('en-US', { month: 'short', timeZone: 'UTC' }).toUpperCase()}`;
}
/** The first consolidation's departure, in the ground's hours. */
export const departs = 78;

const people: Record<string, string> = { admin: 'ada', ops: 'otto', warehouse: 'walt', finance: 'finn', docs: 'dora' };

export class Ground {
  private n = 0;
  private tokens = new Map<string, string>();
  constructor(private readonly http: APIRequestContext, private readonly tenant: string, private readonly keys = 'ground') {}
  /** as: a role, played by its usual person, or "person:role+role". */
  private async token(as: string): Promise<string> {
    const known = this.tokens.get(as);
    if (known) return known;
    const [actor, roles] = as.includes(':') ? as.split(':') : [people[as]!, as];
    const r = await this.http.post('/dev/sessions', { data: { tenant_id: this.tenant, actor_id: actor, name: actor, roles: roles!.split('+') } });
    expect(r.status(), 'a development session').toBe(201);
    const { token } = (await r.json()) as { token: string };
    this.tokens.set(as, token);
    return token;
  }
  async get(path: string, as = 'ops'): Promise<{ body: Record<string, any>; etag: string }> {
    const r = await this.http.get(path, { headers: { Authorization: `Bearer ${await this.token(as)}` } });
    expect(r.status(), `GET ${path}`).toBe(200);
    return { body: await r.json(), etag: r.headers()['etag'] ?? '' };
  }
  /** rev: the revision sent, or a path whose ETag is read now (read again when the worker wrote meanwhile). already: the
   * refusal that says the worker did the same first (V2.195: the evidence's worker refreshed a house's facts between two). */
  async post(as: string, path: string, rev: string, body: Body, already = ''): Promise<Record<string, any>> {
    for (let i = 0; ; i++) {
      const match = rev.startsWith('/') ? (await this.get(rev, as)).etag : rev;
      const r = await this.http.post(path, { data: body, headers: { Authorization: `Bearer ${await this.token(as)}`, 'Idempotency-Key': `${this.keys}-${++this.n}`, ...(match ? { 'If-Match': match } : {}) } });
      if (r.status() === 409 && rev.startsWith('/') && i < 3) continue;
      if (already && r.status() === 422 && (await r.text()).includes(already)) return {};
      expect([200, 201], `POST ${path}: ${r.status()} ${r.ok() ? '' : await r.text()}`).toContain(r.status());
      return (await r.json()) as Record<string, any>;
    }
  }
  async mail(name: string, h: number): Promise<Body> {
    const r = await this.http.post('/v1/evidence-files?module=BOOK', { data: Buffer.from(`From: bookings@carrier.example\r\nSubject: ${name}\r\n\r\n${name} for ${this.tenant}\r\n`), headers: { Authorization: `Bearer ${await this.token('ops')}`, 'Content-Type': 'message/rfc822' } });
    expect(r.status(), `the mail ${name}`).toBe(201);
    const f = (await r.json()) as Record<string, string>;
    return { sha256: f.sha256, storage_id: f.storage_id, media_type: f.media_type, captured_at: hours(h) };
  }
}

/** LE, its shipper, consignee and airline, and the customers party-a, party-b. */
export async function forwarder(g: Ground) {
  await g.post('admin', '/v1/legal-entities', '', { legal_entity_id: 'LE', registered_name: '上海货代有限公司', jurisdiction: 'CN', evidence_ref: 'licence', occurred_at: hours(0) });
  await g.post('admin', '/v1/legal-entities/LE/verify', '"1"', { occurred_at: hours(0) });
  for (const [id, name, country, role] of [['shipper-co', 'Shanghai Shipper Co', 'CN', 'SHIPPER'], ['consignee-us', 'New York Consignee Inc', 'US', 'CONSIGNEE'], ['airline-mu', 'China Eastern Airlines', 'CN', 'CARRIER'], ['party-a', 'Customer A', 'CN', 'CUSTOMER'], ['party-b', 'Customer B', 'CN', 'CUSTOMER']] as const) {
    await g.post('admin', '/v1/parties', '', { party_id: id, legal_name: name, country_code: country, occurred_at: hours(0) });
    await g.post('admin', `/v1/parties/${id}/activate`, '"1"', { evidence_ref: 'registry extract', occurred_at: hours(0) });
    if (role === 'CARRIER') {
      await g.post('admin', `/v1/parties/${id}/identifiers`, '"2"', { type: 'IATA_AIRLINE', country: 'ZZ', value: 'MU', evidence_ref: 'IATA directory' });
      await g.post('admin', `/v1/parties/${id}/identifiers`, '"3"', { type: 'IATA_AWB_PREFIX', country: 'ZZ', value: '781', evidence_ref: 'IATA directory' });
    }
    await g.post('admin', `/v1/parties/${id}/roles`, role === 'CARRIER' ? '"4"' : '"2"', { legal_entity_id: 'LE', role_code: role, valid_from: hours(-1), evidence_ref: 'contract', occurred_at: hours(0) });
    if (role === 'SHIPPER' || role === 'CONSIGNEE')
      await g.post('ops', `/v1/parties/${id}/addresses`, '"0"', { address_id: 'HQ', address: { short_code: 'HQ', purposes: ['OFFICE'], name, lines: ['1 Harbour Road'], city: country === 'CN' ? 'Shanghai' : 'New York', country_code: country }, default_for: ['OFFICE'] });
  }
}

/** A house: its quote accepted (air freight, sell in CNY, and what else it charges), its order, and its shipment planned and confirmed. */
export async function house(g: Ground, id: string, customer: string, packs: number, weight: number, until: number, sell = 900_000, also: ReadonlyArray<readonly [code: string, sell: number]> = []) {
  await g.post('ops', '/v1/quotes', '', { quote_id: `Q-${id}`, legal_entity_id: 'LE', customer_party_id: customer, currency: 'CNY', lines: [['AIR_FREIGHT', sell] as const, ...also].map(([charge_code, amount]) => ({ charge_code, sell: cny(amount), cost: cny(0) })), valid_from: hours(0), valid_until: hours(336), occurred_at: hours(1) });
  await g.post('ops', `/v1/quotes/Q-${id}/accept`, '"1"', { evidence_kind: 'EMAIL', evidence_ref: 'mail', occurred_at: hours(1) });
  await g.post('ops', '/v1/orders', '', { order_id: `O-${id}`, quote_id: `Q-${id}`, customer_party_id: customer, transport: { mode: 'AIR' }, lines: [{ description: 'Cartons of electronics', packs, package_type: 'CT', gross_weight: kg(weight) }], occurred_at: hours(1) });
  await g.post('ops', `/v1/orders/O-${id}/obligations`, '"1"', { line_no: 1, obligation_id: `OB-${id}`, packs, gross_weight: kg(weight), occurred_at: hours(1) });
  for (const [role, party] of [['SHIPPER', 'shipper-co'], ['CONSIGNEE', 'consignee-us']]) await g.post('ops', `/v1/orders/O-${id}/parties`, `/v1/orders/O-${id}`, { party: { role, party_id: party }, occurred_at: hours(1) });
  await g.post('ops', `/v1/obligations/OB-${id}/reservations`, '', { obligation_version: 1, shipment_id: id, occurred_at: hours(1) });
  await g.post('ops', '/v1/shipments', '', { shipment_id: id, obligation_id: `OB-${id}`, obligation_version: 1, occurred_at: hours(1) });
  await g.post('ops', `/v1/shipments/${id}/plan`, '"1"', { transport_mode: 'AIR', origin: iata('PVG'), destination: iata('JFK'), departure_window: { from: hours(departs - 6), until: hours(departs + until) }, reason: 'the customer’s dates', occurred_at: hours(1) });
  await g.post('ops', `/v1/shipments/${id}/confirm`, '"2"', { occurred_at: hours(1) });
}
export async function consolidation(g: Ground, id: string, h: number) {
  await g.post('ops', '/v1/consolidations', '', { consolidation_id: id, mode: 'AIR', kind: 'AIR_CONSOL', operating_legal_entity_id: 'LE', origin: iata('PVG'), destination: iata('JFK'), planned_departure: hours(h), house_cut_off: hours(h - 12), occurred_at: hours(8) });
}
/** The consolidation's booking, confirmed on a flight with its MAWB, and its air movement; ulds: the ULDs it books, if any. */
export async function booked(g: Ground, booking: string, consol: string, movement: string, flight: string, mawb: string, h: number, pieces: number, weight: number, ulds?: Body[]) {
  const evidence = await g.mail(booking, 9);
  const capacity = { pieces, gross_weight: kg(weight), ...(ulds ? { ulds } : {}) };
  await g.post('ops', '/v1/bookings', '', { booking_id: booking, kind: 'AIR_CONSOL', legal_entity_id: 'LE', carrier_party_id: 'airline-mu', consolidation_id: consol, request: { legs: [{ loading: iata('PVG'), discharge: iata('JFK'), flight, departure_date: hours(h).slice(0, 10) }], capacity }, occurred_at: hours(9) });
  await g.post('ops', `/v1/bookings/${booking}/sent`, '"1"', { channel: 'CARRIER_PORTAL', evidence, occurred_at: hours(9) });
  await g.post('ops', `/v1/bookings/${booking}/confirmation`, '"2"', { answer: { channel: 'EMAIL', evidence, references: [{ type: 'MAWB_NUMBER', value: mawb }] }, lines: [{ capacity, legs: [{ loading: iata('PVG'), discharge: iata('JFK'), flight, etd: hours(h), eta: hours(h + 14) }] }], occurred_at: hours(10) });
  await g.post('ops', '/v1/air-movements', '', { movement_id: movement, consolidation_id: consol, booking_id: booking, occurred_at: hours(10) });
}

/** cubicCm: the measured volume, which the chargeable weight needs. */
type Cartons = ReadonlyArray<readonly [id: string, packs: number, weight: number, cubicCm?: number]>;

/** Cartons received at the warehouse, weighed (and measured) and screened, each house in its lot L-<house>. */
export async function received(g: Ground, consol: string, houses: Cartons) {
  const origin = (await g.get(`/v1/consolidations/${consol}`)).body.current.origin;
  for (const [id, packs, weight, cubicCm] of houses) {
    const lot = `/v1/cargo-lots/L-${id}`;
    await g.post('warehouse', `${lot}/receipts`, '"0"', { shipment_id: id, facility: { location: origin, code: 'SHA-WH1' }, packs, package_type: 'CT', condition: 'GOOD', evidence: proof('WMS', `GRN-${id}`, 12), occurred_at: hours(12) });
    await g.post('warehouse', `${lot}/measurements`, '"1"', { gross_weight: kg(weight), ...(cubicCm ? { volume: { unit: 'CMQ', amount: cubicCm } } : {}), method: 'SCALE', evidence: proof('SCALE-3', `W-${id}`, 12), occurred_at: hours(12) });
    await g.post('warehouse', `${lot}/screenings`, '"2"', { outcome: 'PASSED', screener: 'PVG cargo security station', method: 'XRAY', reference: `AQ-${id}`, evidence: proof('PVG-SECURITY', `AQ-${id}`, 12), occurred_at: hours(12) });
    await g.post('warehouse', `${lot}/complete`, '"3"', { occurred_at: hours(12) });
  }
}

/** The consolidation closed and its cartons handed to the airline's terminal. */
export async function tendered(g: Ground, consol: string, execution: string, houses: Cartons) {
  const origin = (await g.get(`/v1/consolidations/${consol}`)).body.current.origin;
  const x = `/v1/load-executions/${execution}`;
  await g.post('ops', `/v1/consolidations/${consol}/close`, `/v1/consolidations/${consol}`, { occurred_at: hours(18) });
  await g.post('ops', '/v1/load-executions', '', { execution_id: execution, consolidation_id: consol, kind: 'TENDER', facility: { location: origin, code: 'PVG-EASTERN' }, occurred_at: hours(18) });
  await g.post('ops', `${x}/start`, '"1"', { occurred_at: hours(18) });
  for (const [id, packs] of houses) await g.post('ops', `${x}/loaded`, x, { lot_id: `L-${id}`, packs, evidence: proof('TRUCK-APP', `DLV-${id}`, 18), occurred_at: hours(18) });
  await g.post('ops', `${x}/close`, x, { evidence: proof('PVG-EASTERN', `JJD-${execution}`, 18), occurred_at: hours(18) });
}

/** A house's flight as finance's walks need it (V2.193, shared since: finance.spec.ts's ground of V2.190). */
export interface Flown { house: string; consol: string; booking: string; movement: string; execution: string; flight: string; mawb: string; bill: string; packs: number; weight: number; cubicCm: number }

/** A confirmed house flown alone on its consolidation: booked, attached, received, tendered, departed, its document facts
 * final; with the shipper's and consignee's codes and telephone a HAWB needs (stage 7's way), taken again by the order. */
export async function flown(g: Ground, x: Flown) {
  await consolidation(g, x.consol, departs);
  await booked(g, x.booking, x.consol, x.movement, x.flight, x.mawb, departs, x.packs, x.weight);
  const op = await g.post('ops', '/v1/operations/attach-house', '', { consolidation_id: x.consol, shipment_id: x.house, house_bill: x.bill, occurred_at: hours(11) });
  expect(op.state).toBe('DONE');
  await g.post('admin', '/v1/parties/shipper-co/identifiers', '/v1/parties/shipper-co', { type: 'CN_USCC', country: 'CN', value: '91350100M000100Y43', evidence_ref: 'national enterprise credit system' });
  await g.post('admin', '/v1/parties/consignee-us/identifiers', '/v1/parties/consignee-us', { type: 'REGISTRATION', country: 'US', value: 'NY-1234567', evidence_ref: 'New York registry' });
  const hq = (await g.get('/v1/parties/shipper-co/addresses/HQ')).body;
  const address: Record<string, unknown> = { phone: '+86 21 5555 0101' };
  for (const k of ['short_code', 'purposes', 'name', 'lines', 'city', 'region', 'postcode', 'country_code']) if (hq[k]) address[k] = hq[k];
  await g.post('ops', '/v1/parties/shipper-co/addresses/HQ/change', '/v1/parties/shipper-co/addresses', { address, reason: 'the office’s phone' });
  const order = `/v1/orders/O-${x.house}`;
  for (const [role, party] of [['SHIPPER', 'shipper-co'], ['CONSIGNEE', 'consignee-us']]) await g.post('ops', `${order}/parties`, order, { party: { role, party_id: party }, reason: 'the codes the HAWB needs', occurred_at: hours(12) });
  const cartons = [[x.house, x.packs, x.weight]] as const;
  await received(g, x.consol, cartons);
  await tendered(g, x.consol, x.execution, cartons);
  const lot = `/v1/cargo-lots/L-${x.house}`;
  await g.post('ops', `${lot}/measurements`, lot, { gross_weight: kg(x.weight), volume: { unit: 'CMQ', amount: x.cubicCm }, method: 'TERMINAL_WEIGHT', evidence: proof('PVG-EASTERN', `WGT-${x.house}`, 19), occurred_at: hours(19) });
  const load = `/v1/load-executions/${x.execution}`;
  await g.post('ops', `${load}/carrier-evidence`, load, { fact: 'DEPARTED', pieces: x.packs, transport: flightOf(x.flight, departs), evidence: proof('MU-CARGO', 'FSU-DEPARTED', 20), occurred_at: hours(20) });
  await g.post('ops', `/v1/shipments/${x.house}/load-evidence`, `/v1/shipments/${x.house}`, { occurred_at: hours(21) });
  const am = `/v1/air-movements/${x.movement}`;
  await g.post('ops', `${am}/house-waybills/${x.house}/refresh`, am, { occurred_at: hours(21) }, 'AIR_NOTHING_TO_REFRESH');
  await g.post('ops', `${am}/finalize-doc-facts`, am, { occurred_at: hours(22) });
  await g.post('docs', '/v1/issuance-authorities', '', { authority_id: 'AUTH-HAWB', legal_entity_id: 'LE', kind: 'HAWB', issue_place: 'CNPVG', qualification: 'HAWB authority', validity: { from: hours(0), until: null }, evidence_ref: 'contracts/AUTH-HAWB', occurred_at: hours(22) });
}

/** The flown house's HAWB: made, approved and its parties locked, issued by a lead over the credit check. */
export async function hawb(g: Ground, x: Flown) {
  const doc = `/v1/documents/DOC-${x.house}`;
  await g.post('docs', '/v1/documents', '', { document_id: `DOC-${x.house}`, kind: 'HAWB', movement_id: x.movement, shipment_id: x.house, payment_indicator: 'PREPAID', occurred_at: hours(23) });
  await g.post('dan:docs', `${doc}/approve`, doc, { occurred_at: hours(23) });
  await g.post('docs', `/v1/orders/O-${x.house}/party-locks`, `/v1/orders/O-${x.house}`, { holder_id: `DOC-${x.house}`, occurred_at: hours(23) });
  await g.post('lee:docs+finance-manager', `${doc}/issue`, doc, { credit_override_reason: 'the controller approved the credit', occurred_at: hours(24) });
}

/** A civil day in China, offset days from today; a note dated day(0) is issued within the last hours, such as hours(47):
 * FIN refuses one issued long before its date began, and a walk may run early in the day. */
export const day = (offset: number) => new Date(Date.now() + offset * 86_400_000 + 8 * 3_600_000).toISOString().slice(0, 10);

/** FIN's settings of LE, by a finance person: books in CNY, the USD rates, the tax treatments, the DN and CN series. */
export async function finSettings(g: Ground) {
  const le = '/v1/fin/legal-entities/LE';
  await g.post('finance', `${le}/policy`, '', { functional_currency: 'CNY', book_code: 'MAIN', occurred_at: hours(10) });
  for (const [rate_type, rate] of [['ESTIMATE', 71_234], ['INVOICE', 71_300], ['ACCOUNTING', 71_250]] as const)
    await g.post('finance', `${le}/exchange-rates`, `${le}/policy`, { rate_type, from: 'USD', rate, scale: 4, from_digits: 2, to_digits: 2, valid_from: hours(0), valid_until: hours(720), source: 'CFETS central parity', occurred_at: hours(10) });
  for (const [charge_code, treatment, rate_bp] of [['AIR_FREIGHT', 'EXEMPT_INTL_FREIGHT_FORWARDING', 0], ['FUEL_SURCHARGE', 'EXEMPT_INTL_FREIGHT_FORWARDING', 0], ['DOC_FEE', 'TAXABLE', 600]] as const)
    await g.post('finance', `${le}/tax-treatments`, `${le}/policy`, { charge_code, treatment, rate_bp, effective_from: day(-3), occurred_at: hours(24) });
  for (const [kind, template] of [['DEBIT_NOTE', 'DN{seq:6}'], ['CREDIT_NOTE', 'CN{seq:6}']]) await g.post('finance', `${le}/invoice-series`, `${le}/policy`, { kind, template, first_number: 1, occurred_at: hours(24) });
}

// --- the walks through the UI ---

/** Signs a person in to the tenant, in a browser context of their own. */
export async function signedIn(browser: Browser, tenant: string, actor: string, role: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage();
  await page.goto('/login');
  await page.getByLabel('租户').fill(tenant);
  await page.getByLabel('用户编号').fill(actor);
  await page.getByLabel('显示名').fill(actor);
  await page.getByLabel('角色').selectOption(role);
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await expect(page.getByRole('heading', { name: '我的待办' })).toBeVisible();
  return page;
}
export async function axe(page: Page, name: string) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  const bad = r.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious');
  console.log(`axe ${name}: ${r.passes.length} rules passed, ${r.violations.length} findings, ${bad.length} critical or serious`);
  expect(bad.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`), `axe ${name}`).toEqual([]);
}
export const dialog = (page: Page) => page.getByRole('dialog');
export const field = (page: Page, label: string) => dialog(page).getByLabel(label, { exact: true });
/** Somebody by the user id: said to be one when the page's list of people does not have it yet (V2.199). */
export async function person(page: Page, label: string, id: string): Promise<void> {
  await field(page, label).fill(id);
  const isID = dialog(page).getByRole('checkbox', { name: `“${id}”是用户编号`, exact: false });
  if (await isID.count()) await isID.check();
}
