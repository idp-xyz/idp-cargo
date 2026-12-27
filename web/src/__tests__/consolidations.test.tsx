import { describe, expect, it } from 'vitest';
import { commandSpec } from '../api/http';
import { consolidationsCSVCells, consolidationsCSVHeader, consolidationsParams } from '../pages/consolidations/consolidations';
import { bookingsParams, capacityOf, equipmentOf, linesBody, requestBody, zoneOf, type LineForm, type RequestForm } from '../pages/consolidations/bookings';
import { mediaTypeOf } from '../components/EvidenceFile';
import { refusalText } from '../pages/consolidations/operations';

// 验收标准_阶段11_界面.md 十三 10: the lists' parameters, what the booking forms send, the evidence's media type, and which
// commands carry a revision (If-Match) and which a membership revision in their body.

describe('the lists (十三 1, 2)', () => {
  it('ask PHY for the open consolidations, the closed too when asked, by days in China time', () => {
    expect(consolidationsParams({ mode: 'AIR', origin: ' cnpvg', from: '2026-12-24', until: '2026-12-24', closed: '1' }, 'LE')).toEqual({
      mode: 'AIR', operating_legal_entity_id: 'LE', origin: 'CNPVG', destination: '', departure_from: '2026-12-23T16:00:00.000Z', departure_until: '2026-12-24T16:00:00.000Z', and_closed: 'true',
    });
    expect(consolidationsParams({}, '').and_closed).toBe('');
  });
  it('ask BOOK for the bookings by status, kind, carrier, legal entity, consolidation and id', () => {
    expect(bookingsParams({ status: 'CONFIRMED', mode: 'AIR', kind: 'AIR_CONSOL', carrier: 'airline-mu', consolidation: ' C-1 ', id: 'BK' }, 'LE')).toEqual({
      status: 'CONFIRMED', mode: 'AIR', kind: 'AIR_CONSOL', carrier_party_id: 'airline-mu', legal_entity_id: 'LE', consolidation_id: 'C-1', id_starts_with: 'BK',
    });
  });
  it('export the consolidations with the header in the cells’ order (M7)', () => {
    const cells = consolidationsCSVCells({ consolidation_id: 'C-1', kind: 'AIR_CONSOL', mode: 'AIR', origin: { scheme: 'UNLOCODE', code: 'CNPVG' }, origin_iata: 'PVG',
      destination: { scheme: 'UNLOCODE', code: 'DEFRA' }, destination_iata: 'FRA', planned_departure: 'D', house_cut_off: 'K', live_houses: 2, operating_legal_entity_id: 'LE' });
    expect(Object.fromEntries(consolidationsCSVHeader.map((h, i) => [h, cells[i]]))).toEqual({
      集拼号: 'C-1', 种类: 'AIR_CONSOL', 运输方式: 'AIR', 航线: 'PVG → FRA', 计划出发: 'D', 截单时间: 'K', 分单数: 2, 运营法人: 'LE',
    });
  });
});

describe('what the booking forms send', () => {
  const air: RequestForm = { legs: [{ loading: 'pvg', discharge: 'FRA', flight: 'ca931', vessel: '', voyage: '', date: '2026-12-26' }], pieces: '10', weight: '500', volume: '2', equipment: '', handling: 'gen per', reference: 'F-1' };
  it('an air request: airports by IATA code, a flight, the capacity in kg and m³', () => {
    expect(requestBody(air, 'AIR_CONSOL')).toEqual({
      legs: [{ loading: { scheme: 'IATA', code: 'PVG' }, discharge: { scheme: 'IATA', code: 'FRA' }, departure_date: '2026-12-26', flight: 'CA931' }],
      capacity: { pieces: 10, gross_weight: { unit: 'KGM', amount: 500 }, volume: { unit: 'DMQ', amount: 2000 } }, handling_codes: ['GEN', 'PER'], forwarder_reference: 'F-1',
    });
    expect(requestBody({ ...air, legs: [{ ...air.legs[0]!, flight: '' }] }, 'AIR_CONSOL')).toBe('请填写航班');
  });
  it('a sea request: ports by UN/LOCODE, a vessel and voyage, the equipment written as types and counts', () => {
    const sea: RequestForm = { ...air, legs: [{ loading: 'cnsha', discharge: 'DEHAM', flight: '', vessel: 'EVER GLORY', voyage: '012W', date: '2026-12-28' }], equipment: '22G1 x2, 45g1 x1', volume: '' };
    // equipment only: no pieces, weight or volume (BOOK's rule, V2.182's review M2)
    expect(requestBody(sea, 'SEA_LCL_CONSOL_EQUIPMENT')).toEqual({
      legs: [{ loading: { scheme: 'UNLOCODE', code: 'CNSHA' }, discharge: { scheme: 'UNLOCODE', code: 'DEHAM' }, departure_date: '2026-12-28', vessel: 'EVER GLORY', voyage: '012W' }],
      capacity: { pieces: 0, equipment: [{ size_type: '22G1', count: 2 }, { size_type: '45G1', count: 1 }] }, handling_codes: ['GEN', 'PER'], forwarder_reference: 'F-1',
    });
    expect(typeof requestBody({ ...sea, equipment: '' }, 'SEA_LCL_CONSOL_EQUIPMENT')).toBe('string');
    expect(equipmentOf('22G1 ×3\uFF0C 45G1 x1')).toEqual([{ size_type: '22G1', count: 3 }, { size_type: '45G1', count: 1 }]);
    expect(equipmentOf('two boxes')).toBeNull();
  });
  it('a capacity by kind and in the booking’s own units (M2, M3)', () => {
    // a co-load: weight and volume, no pieces; its volume required
    expect(capacityOf({ pieces: '', weight: '1200', volume: '3.5' }, 'SEA_LCL_CO_LOAD')).toEqual({ pieces: 0, gross_weight: { unit: 'KGM', amount: 1200 }, volume: { unit: 'DMQ', amount: 3500 } });
    expect(typeof capacityOf({ pieces: '', weight: '1200', volume: '' }, 'SEA_LCL_CO_LOAD')).toBe('string');
    // a request kept in GRM and MTQ: amended in those, and refused when finer than its unit
    expect(capacityOf({ pieces: '3', weight: '12.5', volume: '4' }, 'AIR_CONSOL', { weight: 'GRM', volume: 'MTQ' })).toEqual({ pieces: 3, gross_weight: { unit: 'GRM', amount: 12_500 }, volume: { unit: 'MTQ', amount: 4 } });
    expect(typeof capacityOf({ pieces: '3', weight: '12', volume: '0.8' }, 'AIR_CONSOL', { weight: 'KGM', volume: 'MTQ' })).toBe('string');
  });
  it('the capacity the carrier confirmed: each leg departing at a time, its cut-offs with their kind and zone', () => {
    const line: LineForm = { pieces: '10', weight: '500', volume: '', equipment: '', reference: 'L1', legs: [{ loading: 'PVG', discharge: 'FRA', flight: 'CA931', vessel: '', voyage: '', etd: '2026-12-26T09:30', eta: '', cutOffs: [{ kind: 'CARGO_ACCEPTANCE', at: '2026-12-25T18:00', zone: 'Asia/Shanghai' }] }] };
    expect(linesBody([line], 'AIR_CONSOL')).toEqual([{
      capacity: { pieces: 10, gross_weight: { unit: 'KGM', amount: 500 } }, carrier_reference: 'L1',
      legs: [{ loading: { scheme: 'IATA', code: 'PVG' }, discharge: { scheme: 'IATA', code: 'FRA' }, etd: '2026-12-26T01:30:00.000Z', flight: 'CA931',
        cut_offs: [{ kind: 'CARGO_ACCEPTANCE', at: '2026-12-25T10:00:00.000Z', time_zone: 'Asia/Shanghai' }] }],
    }]);
    expect(linesBody([{ ...line, legs: [{ ...line.legs[0]!, etd: '' }] }], 'AIR_CONSOL')).toBe('每个航段要有开航时间（到达时间可以不写）');
    // the vessel's IMO number, kept with the leg (V2.200)
    const box: LineForm = { ...line, pieces: '', weight: '', equipment: '22G1 x2', legs: [{ ...line.legs[0]!, loading: 'CNSHG', discharge: 'DEHAM', flight: '', vessel: 'EVER GIVEN', imo: ' 9811000 ', voyage: '0123W', cutOffs: [] }] };
    expect(linesBody([box], 'SEA_LCL_CONSOL_EQUIPMENT')).toMatchObject([{ legs: [{ vessel: 'EVER GIVEN', vessel_imo: '9811000', voyage: '0123W' }] }]);
    expect(linesBody([{ ...box, legs: [{ ...box.legs[0]!, imo: '98110' }] }], 'SEA_LCL_CONSOL_EQUIPMENT')).toBe('船的 IMO 编号是七位数字，没有就不写');
    // a cut-off's zone is the place's, stated: none is refused rather than guessed (M6)
    expect(typeof linesBody([{ ...line, legs: [{ ...line.legs[0]!, cutOffs: [{ kind: 'DOCUMENTS', at: '2026-12-25T18:00', zone: '' }] }] }], 'AIR_CONSOL')).toBe('string');
    expect([zoneOf('PVG'), zoneOf('cnsha'), zoneOf('FRA'), zoneOf('DEHAM'), zoneOf('CNX')]).toEqual(['Asia/Shanghai', 'Asia/Shanghai', '', '', '']);
  });
  it('an evidence file’s media type: its own, else by its name; others refused', () => {
    expect(mediaTypeOf({ name: 'answer.eml', type: '' })).toBe('message/rfc822');
    expect(mediaTypeOf({ name: 'page.PDF', type: 'application/octet-stream' })).toBe('application/pdf');
    expect(mediaTypeOf({ name: 'shot.png', type: 'image/png' })).toBe('image/png');
    expect(mediaTypeOf({ name: 'notes.docx', type: 'application/msword' })).toBeNull();
  });
});

describe('a stopped one-step operation', () => {
  it('says why in Chinese by the code the module named, keeping its text', () => {
    expect(refusalText('PHY AttachHouse: phy: rejected by business rules: phy: PHY_ALREADY_ATTACHED: the shipment is attached to a consolidation already: C-2'))
      .toBe('这张货票已经挂在一个集拼上了（PHY AttachHouse: phy: rejected by business rules: phy: PHY_ALREADY_ATTACHED: the shipment is attached to a consolidation already: C-2）');
    expect(refusalText('AIR: down')).toBe('AIR: down');
  });
});

describe('the revision the commands carry', () => {
  it('a booking’s and a consolidation’s changes their record’s; a house command its membership revision in the body; the one-step operations none', () => {
    expect(commandSpec('POST', '/v1/bookings/BK-1/confirmation')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/consolidations/C-1/amend')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/consolidations/C-1/houses/SH-1/detach')?.ifMatch).toBe(false);
    expect(commandSpec('POST', '/v1/shipments/SH-1/consol-detachments')?.ifMatch).toBe(true);
    expect(commandSpec('POST', '/v1/operations/attach-house')?.ifMatch).toBe(false);
    expect(commandSpec('POST', '/v1/operations/follow-booking-change')?.ifMatch).toBe(false);
    expect(commandSpec('POST', '/v1/bookings')?.ifMatch).toBe(false);
  });
});
