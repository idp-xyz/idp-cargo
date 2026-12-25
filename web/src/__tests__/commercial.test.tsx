import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { CommandDialog } from '../components/CommandDialog';
import { DataTable, readWidths } from '../components/DataTable';
import { dayAfter, dayStart, lastDay, localInstant, majorText, minorOf, qtyText, today, volumeOf, weightOf } from '../components/Lists';
import { syncServerClock } from '../api/clock';
import { currentLegalEntity, setLegalEntity } from '../api/entity';
import { commandSpec, configureApi } from '../api/http';
import { clearSession, setSession } from '../auth/session';
import { ordersParams, lineBody } from '../pages/commercial/orders';
import { shipmentsParams } from '../pages/commercial/shipments';
import { quotesParams } from '../pages/commercial/quotes';
import { entriesInput, entryBody, rateOf } from '../pages/commercial/rate-cards';

// 验收标准_阶段11_界面.md 十二 9: the lists' filter parameters, the legal entity's default and its change closing a draft,
// what the forms send (quantities in the record's units, amounts and rates by the currency's digits, a version's
// entries as RATE takes them back) and which commands carry the revision.

const far = Date.now() + 3_600_000;

beforeEach(() => {
  localStorage.clear();
  setSession({ token: 't', expiresAt: far, kind: 'oidc', principal: 'oidc:i#a', login: 'L1' });
  configureApi({ session: () => ({ token: 't', login: 'L1' }), onUnauthorized: () => {} });
});
afterEach(() => {
  cleanup();
  clearSession();
  vi.unstubAllGlobals();
});

describe('the lists’ filters (十二 1)', () => {
  it('turn an order search into the query: days in China time, the end day included, the id trimmed', () => {
    expect(ordersParams({ status: 'RECORDED', customer: 'C-1', id: ' O-1 ', from: '2026-12-01', until: '2026-12-31' }, 'LE')).toEqual({
      status: 'RECORDED', customer_party_id: 'C-1', legal_entity_id: 'LE', id_starts_with: 'O-1',
      recorded_from: '2026-11-30T16:00:00.000Z', recorded_until: '2026-12-31T16:00:00.000Z',
    });
    // a day that is not one narrows by nothing rather than by a wrong instant
    expect(ordersParams({ from: '12/01/2026' }, '').recorded_from).toBe('');
  });

  it('turn a shipment search into the query: locations upper-cased, the departure window by days', () => {
    expect(shipmentsParams({ order: 'O-2', origin: ' cnpvg', destination: 'defra', from: '2026-12-24', until: '2026-12-24' }, '')).toMatchObject({
      order_id: 'O-2', origin: 'CNPVG', destination: 'DEFRA', departs_from: '2026-12-23T16:00:00.000Z', departs_until: '2026-12-24T16:00:00.000Z', legal_entity_id: '',
    });
    expect(quotesParams({ status: 'PRICED', id: 'Q' }, 'LE')).toEqual({ status: 'PRICED', customer_party_id: '', legal_entity_id: 'LE', id_starts_with: 'Q' });
  });

  it('read days and local times as China time', () => {
    expect(dayStart('2026-12-23')).toBe('2026-12-22T16:00:00.000Z');
    expect(dayAfter('2026-12-23')).toBe('2026-12-23T16:00:00.000Z');
    expect(dayStart('')).toBe('');
    expect(dayStart('2026-13-01')).toBeNull();
    expect(localInstant('2026-12-24T08:30')).toBe('2026-12-24T00:30:00.000Z');
    expect(localInstant('2026-12-24T08:30:07')).toBe('2026-12-24T00:30:07.000Z');
    expect(localInstant('tomorrow')).toBeNull();
  });
});

describe('the current legal entity (十二 4)', () => {
  it('is kept on this machine for the sign-in: another sign-in starts without one', () => {
    expect(currentLegalEntity()).toBe('');
    setLegalEntity('LE-SH');
    expect(currentLegalEntity()).toBe('LE-SH');
    setSession({ token: 'u', expiresAt: far, kind: 'oidc', principal: 'oidc:i#b', login: 'L2' });
    expect(currentLegalEntity()).toBe('');
  });

  it('closes a dialog not yet sent when it changes', () => {
    const changed = vi.fn();
    render(
      <CommandDialog open onOpenChange={changed} title="T" path="/v1/orders/O-1/close" revision={2} body={() => ({})}>
        <p>x</p>
      </CommandDialog>,
    );
    setLegalEntity('LE-SH');
    expect(changed).toHaveBeenCalledWith(false);
  });

  it('leaves a dialog that is sending: the command is on its way', () => {
    vi.stubGlobal('fetch', () => new Promise<Response>(() => {}));
    const changed = vi.fn();
    render(
      <CommandDialog open onOpenChange={changed} title="T" path="/v1/orders/O-1/close" revision={2} body={() => ({})}>
        <p>x</p>
      </CommandDialog>,
    );
    fireEvent.click(screen.getByRole('button', { name: '提交' }));
    setLegalEntity('LE-SZ');
    expect(changed).not.toHaveBeenCalled();
  });
});

describe('what the forms send', () => {
  it('weights in kg and volumes in m³ in the unit the record keeps, refusing what the unit cannot hold', () => {
    expect(weightOf('500')).toEqual({ unit: 'KGM', amount: 500 });
    expect(weightOf('12.5', 'GRM')).toEqual({ unit: 'GRM', amount: 12_500 });
    expect(typeof weightOf('12.5')).toBe('string'); // half a kilogram in a record kept in whole kilograms
    expect(typeof weightOf('-1')).toBe('string');
    expect(volumeOf('1.5')).toEqual({ unit: 'DMQ', amount: 1500 });
    expect(volumeOf('')).toBeUndefined();
    expect(typeof volumeOf('1.5', 'MTQ')).toBe('string');
    expect(qtyText({ unit: 'DMQ', amount: 1500 })).toBe('1.5');
    expect(qtyText({ unit: 'KGM', amount: 300 })).toBe('300');
  });

  it('an order line as COM takes it, or what is wrong with it', () => {
    const line = { description: 'Machine parts', packs: '10', packageType: 'px', weight: '500', volume: '2.25' };
    expect(lineBody(line, 'KGM', 'DMQ')).toEqual({ description: 'Machine parts', packs: 10, package_type: 'PX', gross_weight: { unit: 'KGM', amount: 500 }, volume: { unit: 'DMQ', amount: 2250 } });
    expect(lineBody({ ...line, packs: '0' }, 'KGM', 'DMQ')).toBe('件数写不小于 1 的整数');
    expect(typeof lineBody({ ...line, weight: '' }, 'KGM', 'DMQ')).toBe('string');
  });

  it('amounts by the currency’s digits, and rates finer than them with a scale', () => {
    expect(minorOf('1,234.5', 2)).toBe(123_450);
    expect(minorOf('1.234', 2)).toBeNull();
    expect(minorOf('12,50', 2)).toBeNull(); // no decimal point: never 1,250 (V2.190)
    expect(minorOf('100', 0)).toBe(100);
    expect(majorText(123_450, 2)).toBe('1234.50');
    expect(majorText(-5, 2)).toBe('-0.05');
    expect(rateOf('50', 2)).toEqual({ rate: 5000, rate_scale: 0 });
    expect(rateOf('1.255', 2)).toEqual({ rate: 1255, rate_scale: 1 });
    expect(rateOf('7.1234', 6)).toEqual({ rate: 7_123_400, rate_scale: 0 });
    expect(rateOf('abc', 2)).toBeNull();
  });

  it('a version’s entries back as RATE takes them: without the numbers it gives', () => {
    const line = { charge_code: 'AIR_FREIGHT', currency: 'CNY', calculator: 'PER_UNIT', unit: 'KG_CHARGEABLE', rate: 3000, rate_scale: 0, minimum: 0, maximum: 0, step: 0, min_quantity: 0, volume_factor: 0, percent_bp: 0, call_for_pricing: false, breaks: [] };
    const entry = { mode: 'AIR', container_mode: 'LOOSE', origin: 'CNPVG', destination: 'DEFRA', service_level: 'STANDARD', commodity: 'GENERAL', transit_days: 2 };
    expect(entriesInput([{ ...entry, no: 1, edition: '2026-1', lines: [{ ...line, no: 1 }] }])).toEqual([{ ...entry, lines: [line] }]);
  });
});

describe('the revision the commands carry', () => {
  it('is the order’s or the shipment’s for their changes, none for a reservation or a new record, the card’s for RATE’s', () => {
    expect(commandSpec('POST', '/v1/orders/O-1/lines')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/orders/O-1/obligations/OB-1/amend')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/shipments/SH-1/plan')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/obligations/OB-1/reservations')?.ifMatch).toBe(false);
    expect(commandSpec('POST', '/v1/orders')?.ifMatch).toBe(false);
    expect(commandSpec('POST', '/v1/shipments')?.ifMatch).toBe(false);
    expect(commandSpec('PUT', '/v1/rate-cards/T-1/versions/1/entries')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/quotes/Q-1/accept')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/rate-evaluations')?.ifMatch).toBe(false);
  });
});

describe('a list’s table: its values and its column widths (十二 8)', () => {
  it('shows what its columns say now: a name that came after the rows, not the code first shown', () => {
    const rows = [{ code: 'OPEN' }];
    const by = (name: (c: string) => string) => <DataTable caption="c" rows={rows} columns={[{ id: 'code', header: '状态', accessorFn: (r: { code: string }) => name(r.code) }]} />;
    const { rerender } = render(by((c) => c));
    expect(screen.getByRole('cell').textContent).toBe('OPEN');
    rerender(by(() => '进行中'));
    expect(screen.getByRole('cell').textContent).toBe('进行中');
  });
  it('are changed by the keyboard and kept on this machine', () => {
    render(<DataTable caption="c" widthsKey="test" rows={[{ code: 'A' }]} columns={[{ id: 'code', header: '代码', accessorFn: (r: { code: string }) => r.code }]} />);
    const handle = screen.getByRole('separator');
    fireEvent.keyDown(handle, { key: 'ArrowRight' });
    const first = readWidths('test').code!;
    fireEvent.keyDown(handle, { key: 'ArrowRight' });
    expect(readWidths('test').code).toBe(first + 16);
    expect(JSON.parse(localStorage.getItem('cargopai.columns:test') ?? '{}')).toEqual({ code: first + 16 });
  });

  it('ignore what is not a width', () => {
    localStorage.setItem('cargopai.columns:bad', JSON.stringify({ a: 'wide', b: 5, c: 200 }));
    expect(readWidths('bad')).toEqual({ c: 200 });
    localStorage.setItem('cargopai.columns:worse', '{not json');
    expect(readWidths('worse')).toEqual({});
  });
});

// V2.181's review (十二之三)
describe('after the review', () => {
  const line = { charge_code: 'AIR_FREIGHT', currency: 'CNY', calculator: 'PER_UNIT', unit: 'KG_CHARGEABLE', rate: 3000, rate_scale: 0, minimum: 50_000, maximum: 900_000, step: 5, min_quantity: 45, volume_factor: 6000, percent_bp: 0, call_for_pricing: false, breaks: [{ from: 100, rate: 2800 }] };
  const entry = { no: 1, edition: '2026-1', mode: 'AIR', container_mode: 'LOOSE', origin: 'CNPVG', destination: 'DEFRA', via: 'HKHKG', carrier: 'CA', frequency: 'D1357', valid_from: '2026-12-01T00:00:00Z', service_level: 'STANDARD', commodity: 'GENERAL', transit_days: 2, lines: [{ ...line, no: 1 }] };
  const lane = { mode: 'AIR', container_mode: 'LOOSE', origin: 'cnpvg', destination: 'DEFRA', service_level: 'STANDARD', transit: '3' };
  const cny = (c: string) => (c === 'CNY' || c === 'USD' ? 2 : c === 'JPY' ? 0 : undefined);
  const form = { orig: line, code: 'AIR_FREIGHT', currency: 'CNY', calculator: 'PER_UNIT', unit: 'KG_CHARGEABLE', rate: '31.5', minimum: '500', percent: '', base: '' };

  it('M2: an edited entry keeps what the form does not show; only the rate changes', () => {
    const sent = entryBody(entry, lane, [form], cny);
    expect(sent).toEqual({ ...entriesInput([entry])[0], origin: 'CNPVG', transit_days: 3, lines: [{ ...line, rate: 3150 }] });
  });

  it('M2: a line whose code or calculator changed, or a new one, starts from nothing', () => {
    const flat = entryBody(entry, lane, [{ ...form, calculator: 'FLAT', rate: '200' }], cny) as unknown as { lines: Record<string, unknown>[] };
    expect(flat.lines[0]).toMatchObject({ calculator: 'FLAT', rate: 20_000, maximum: 0, volume_factor: 0, breaks: [] });
    expect(flat.lines[0]).not.toHaveProperty('unit');
    const added = entryBody(undefined, lane, [{ ...form, orig: undefined }], cny) as unknown as { commodity: string; lines: Record<string, unknown>[] };
    expect(added.commodity).toBe('GENERAL');
    expect(added.lines[0]).toMatchObject({ maximum: 0, breaks: [] });
  });

  it('R1: a line whose currency changed keeps no amount in the old currency', () => {
    const jpy = entryBody(entry, lane, [{ ...form, currency: 'JPY', rate: '450' }], cny) as unknown as { lines: Record<string, unknown>[] };
    expect(jpy.lines[0]).toMatchObject({ currency: 'JPY', rate: 450, maximum: 0, breaks: [] });
  });

  it('M4: never guesses a currency’s digits', () => {
    expect(entryBody(entry, lane, [{ ...form, currency: 'XYZ' }], cny)).toBe('还没读到币种 XYZ 的小数位（或它不在参考数据里），请稍后再试');
    expect(entryBody(undefined, lane, [{ ...form, orig: undefined, currency: 'JPY', rate: '500' }], cny)).toMatchObject({ lines: [{ rate: 500, currency: 'JPY' }] });
  });

  it('L4: COM’s order policy changed meanwhile reads as a stale revision, re-read', async () => {
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify({ status: 409, code: 'COM_POLICY_CHANGED' }), { status: 409, headers: { 'Content-Type': 'application/json' } })));
    render(
      <CommandDialog open onOpenChange={() => {}} onReload={() => {}} title="T" path="/v1/order-policies/LE" body={() => ({ max_orders_per_quote: 2 })}>
        <p>x</p>
      </CommandDialog>,
    );
    fireEvent.click(screen.getByRole('button', { name: '提交' }));
    expect(await screen.findByRole('button', { name: '重新读取' })).toBeTruthy();
  });

  it('L2: another sign-in’s choice changing leaves this tab’s dialogs; choices older than 30 days are removed', () => {
    const changed = vi.fn();
    render(
      <CommandDialog open onOpenChange={changed} title="T" path="/v1/orders/O-1/close" revision={2} body={() => ({})}>
        <p>x</p>
      </CommandDialog>,
    );
    window.dispatchEvent(new StorageEvent('storage', { key: 'cargopai.legal-entity:L9', newValue: JSON.stringify({ id: 'LE-X', at: Date.now() }) }));
    expect(changed).not.toHaveBeenCalled();
    window.dispatchEvent(new StorageEvent('storage', { key: 'cargopai.legal-entity:L1', newValue: JSON.stringify({ id: 'LE-X', at: Date.now() }) }));
    expect(changed).toHaveBeenCalledWith(false);
    localStorage.setItem('cargopai.legal-entity:OLD', JSON.stringify({ id: 'LE-OLD', at: Date.now() - 31 * 86_400_000 }));
    localStorage.setItem('cargopai.legal-entity:RECENT', JSON.stringify({ id: 'LE-R', at: Date.now() - 86_400_000 }));
    setLegalEntity('LE-SH');
    expect(localStorage.getItem('cargopai.legal-entity:OLD')).toBeNull();
    expect(localStorage.getItem('cargopai.legal-entity:RECENT')).not.toBeNull();
    expect(currentLegalEntity()).toBe('LE-SH');
  });

  it('L3, L5: the last valid day before an exclusive end; today in China time on the server’s clock', () => {
    expect(lastDay('2027-01-01T16:00:00.000Z')).toBe('2027-01-01T15:59:59.999Z');
    expect(lastDay('0001-01-01T00:00:00Z')).toBeUndefined();
    syncServerClock('2026-12-23T23:30:00Z'); // 07:30 on the 24th in China
    expect(today()).toBe('2026-12-24');
    expect(today(30)).toBe('2027-01-23');
    syncServerClock(new Date().toISOString());
  });
});
