import { describe, expect, it } from 'vitest';
import { commandSpec } from '../api/http';
import { airCSVCells, airCSVHeader, airMovementsParams, seriesBody } from '../pages/movements/air';
import { factBody, oceanCSVCells, oceanCSVHeader, oceanMovementsParams } from '../pages/movements/sea';
import { assignBody, containerCheckDigit, plateBody, validContainer, vgmOutsidePlate, visitsCSVCells, visitsCSVHeader, visitsParams } from '../pages/movements/containers';

// 验收标准_阶段11_界面.md 十四 11: the lists' parameters and exports, what the movement and container forms send, and which
// commands carry the movement's or the visit's revision (If-Match): AIR's from the contract, SEA's hand-written ones
// from the table read from its handlers.

describe('the lists (十四 1)', () => {
  it('ask AIR by movement id, or by MAWB number when the box starts with three digits', () => {
    expect(airMovementsParams({ id: ' AM-1 ', state: 'OPEN', origin: 'pvg' }, 'LE')).toEqual({
      state: 'OPEN', legal_entity_id: 'LE', consolidation_id: '', id_starts_with: 'AM-1', mawb_starts_with: '', origin: 'PVG', destination: '',
    });
    expect(airMovementsParams({ id: '781-1234' }, '')).toMatchObject({ id_starts_with: '', mawb_starts_with: '781-1234' });
    // an id that merely starts with three digits stays an id (V2.183's review, L6)
    expect(airMovementsParams({ id: '123ABC' }, '')).toMatchObject({ id_starts_with: '123ABC', mawb_starts_with: '' });
    expect(airMovementsParams({ id: '78112345675' }, '')).toMatchObject({ mawb_starts_with: '781-12345675' }); // AIR keeps the dash (N1)
    expect(airMovementsParams({ id: '7811234' }, '')).toMatchObject({ mawb_starts_with: '781-1234' });
  });
  it('ask SEA for movements and container visits by their filters', () => {
    expect(oceanMovementsParams({ master: ' maeu12 ', kind: 'SEA_LCL_OWN', consolidation: 'C-1', destination: 'deham' }, 'LE')).toEqual({
      state: '', kind: 'SEA_LCL_OWN', legal_entity_id: 'LE', consolidation_id: 'C-1', id_starts_with: '', master_starts_with: 'MAEU12', origin: '', destination: 'DEHAM',
    });
    expect(visitsParams({ container: 'csqu', status: 'STUFFED', movement: ' OM-1 ' }, '')).toEqual({ status: 'STUFFED', legal_entity_id: '', movement_id: 'OM-1', container_starts_with: 'CSQU' });
  });
  it('export each list with its header in the order of its cells', () => {
    const air = airCSVCells({ movement_id: 'AM-1', state: 'OPEN', mawb: '781-12345675', consolidation_id: 'C-1', origin: { iata: 'PVG' }, destination: { iata: 'FRA' },
      flight: 'MU219', flight_etd: 'T', live_houses: 2, doc_facts_version: 1, legal_entity_id: 'LE', created_at: 'C' } as never);
    expect(Object.fromEntries(airCSVHeader.map((h, i) => [h, air[i]]))).toEqual({
      作业编号: 'AM-1', 状态: 'OPEN', 主单号: '781-12345675', 集拼: 'C-1', 航线: 'PVG → FRA', 航班: 'MU219 T', 分单数: 2, 单证事实: 1, 运营法人: 'LE', 建立时间: 'C',
    });
    const sea = oceanCSVCells({ movement_id: 'OM-1', state: 'OPEN', kind: 'SEA_LCL_OWN', master_bill_number: 'MAEU1', consolidation_id: 'C-2', origin: { code: 'CNSHA' },
      destination: { code: 'DEHAM' }, vessel: 'EVER GIVEN', voyage: '0123W', etd: 'E', live_houses: 1, live_containers: 1, legal_entity_id: 'LE', created_at: 'C' } as never);
    expect(Object.fromEntries(oceanCSVHeader.map((h, i) => [h, sea[i]]))).toMatchObject({ 主提单号: 'MAEU1', 航线: 'CNSHA → DEHAM', 船名航次: 'EVER GIVEN 0123W', 开航: 'E', 箱数: 1 });
    const visit = visitsCSVCells({ container_number: 'CSQU3054383', size_type: '22G1', status: 'STUFFED', movement_id: 'OM-1', load_unit_no: 1, consolidation_id: 'C-2',
      stuffed_at: 'S', visit_id: 'CV-1', created_at: 'C' } as never);
    expect(Object.fromEntries(visitsCSVHeader.map((h, i) => [h, visit[i]]))).toEqual({
      箱号: 'CSQU3054383', 箱型: '22G1', 状态: 'STUFFED', 海运作业: 'OM-1', 装箱单元: 1, 集拼: 'C-2', 装箱完成: 'S', 到场记录: 'CV-1', 建立时间: 'C',
    });
  });
});

describe('what the forms send (十四 5–9)', () => {
  it('a series: one {seq:N} and a first number; the HBL series names its legal entity in the body', () => {
    expect(seriesBody('SHA{seq:7}', '1', 'LE', true)).toEqual({ template: 'SHA{seq:7}', first_number: 1 });
    expect(seriesBody('SHAHBL{seq:6}', '100', 'LE', false)).toEqual({ legal_entity_id: 'LE', template: 'SHAHBL{seq:6}', first_number: 100 });
    expect(typeof seriesBody('SHA0001', '1', 'LE', true)).toBe('string');
    expect(typeof seriesBody('SHA{seq:7}', '0', 'LE', true)).toBe('string');
    // the server's 4 to 10 digits, one sequence (V2.183's review, L1)
    expect(seriesBody('SHA{seq:10}', '1', 'LE', true)).toEqual({ template: 'SHA{seq:10}', first_number: 1 });
    expect(typeof seriesBody('SHA{seq:3}', '1', 'LE', true)).toBe('string');
    expect(typeof seriesBody('{seq:4}{seq:4}', '1', 'LE', true)).toBe('string');
  });
  it('a carrier fact names a container or a bill, never both, with the file and the time', () => {
    const f = { kind: 'LOADED_ON_BOARD', container: 'csqu3054383', bill: '', vessel: 'EVER GIVEN', voyage: '0123w', source: 'EDI', reference: 'R-1', happened: '2026-12-26T09:30' };
    const file = { sha256: 'a'.repeat(64), storage_id: 'EV-1', media_type: 'message/rfc822', captured_at: '2026-12-26T01:00:00Z' };
    expect(factBody(f, file)).toEqual({ kind: 'LOADED_ON_BOARD', container_number: 'CSQU3054383', vessel: 'EVER GIVEN', voyage: '0123W', source: 'EDI', reference: 'R-1',
      sha256: 'a'.repeat(64), happened_at: '2026-12-26T01:30:00.000Z' });
    expect(factBody({ ...f, bill: 'MAEU1' }, file)).toBe('箱号和提单号只写一个');
    expect(factBody({ ...f, container: '', bill: 'maeu1' }, file)).toMatchObject({ bill_number: 'MAEU1' });
    expect(typeof factBody(f, null)).toBe('string');
  });
  it("a container's plate corrected: all three values, not those recorded already, with a reason", () => {
    const now = { tare_kg: 2200, max_gross_kg: 30480, plate_source: 'CSC_PLATE' };
    const f = { tare: '3700', maxGross: '32500', plate: 'CSC_PLATE', reason: ' 看错一位 ' };
    expect(plateBody(f, now)).toEqual({ tare_kg: 3700, max_gross_kg: 32500, plate_source: 'CSC_PLATE', reason: '看错一位' });
    expect(plateBody({ ...f, plate: '' }, now)).toMatch(/铭牌来源/);
    for (const wrong of [{ tare: '0' }, { tare: '32500' }, { tare: '2.2' }, { maxGross: '3千' }]) expect(plateBody({ ...f, ...wrong }, now)).toBe('箱皮重和最大总重是整千克，最大总重大于皮重');
    expect(plateBody({ ...f, tare: '2200', maxGross: '30480' }, now)).toBe('和现在记的一样，不用更正');
    expect(plateBody({ ...f, tare: '2200', maxGross: '30480', plate: 'CARRIER' }, now)).toMatchObject({ plate_source: 'CARRIER' });
    expect(plateBody({ ...f, tare: '2200', maxGross: '30480' }, {})).toMatchObject({ tare_kg: 2200 }); // none recorded yet
    expect(plateBody({ ...f, reason: ' ' }, now)).toMatch(/原因/);
  });
  it('the latest VGM against the plate: below the tare, over the maximum gross, a rejected one not', () => {
    const vgm = (kg: number, response?: string) => ({ version: 1, mass_grams: kg * 1000, method: 'METHOD_1', responsible_party_id: 'LE', submitted_at: '', response });
    const v = { tare_kg: 2200, max_gross_kg: 30480 };
    expect(vgmOutsidePlate({ ...v, vgm_assertions: [] })).toBe(false);
    for (const [kg, outside] of [[2199.999, true], [2200, false], [30480, false], [30480.001, true]] as const) expect(vgmOutsidePlate({ ...v, vgm_assertions: [vgm(kg), vgm(1)] }), String(kg)).toBe(outside);
    expect(vgmOutsidePlate({ ...v, vgm_assertions: [vgm(1, 'REJECTED')] })).toBe(false);
    expect(vgmOutsidePlate({ vgm_assertions: [vgm(1)] })).toBe(false); // no plate known
  });
  it('a container: its ISO 6346 check digit, its size type, the plate all or none', () => {
    expect([containerCheckDigit('CSQU305438'), validContainer('CSQU3054383'), validContainer('TEMU1234565'), validContainer('CSQU3054384'), validContainer('CSQA3054383')])
      .toEqual([3, true, true, false, false]);
    const f = { visit: 'CV-1', unit: '1', number: 'csqu3054383', sizeType: '22g1', tare: '', maxGross: '', plate: '' };
    expect(assignBody(f, 'OM-1')).toEqual({ visit_id: 'CV-1', movement_id: 'OM-1', load_unit_no: 1, container_number: 'CSQU3054383', size_type: '22G1' });
    expect(assignBody({ ...f, tare: '2200', maxGross: '30480', plate: 'CSC_PLATE' }, 'OM-1')).toMatchObject({ tare_kg: 2200, max_gross_kg: 30480, plate_source: 'CSC_PLATE' });
    expect(assignBody({ ...f, tare: '2200' }, 'OM-1')).toBe('箱皮重、最大总重和铭牌来源要么都写，要么都不写');
    expect(typeof assignBody({ ...f, number: 'CSQU3054384' }, 'OM-1')).toBe('string');
  });
});

describe('the revisions the commands carry (十四 11)', () => {
  it('AIR’s changes at the movement’s revision, its opening and series without', () => {
    expect(commandSpec('POST', '/v1/air-movements')).toMatchObject({ ifMatch: false, occurredAt: true });
    for (const p of ['/v1/air-movements/AM-1/house-waybills', '/v1/air-movements/AM-1/house-waybills/SH-1/end', '/v1/air-movements/AM-1/finalize-doc-facts', '/v1/air-movements/AM-1/cancel']) {
      expect(commandSpec('POST', p), p).toMatchObject({ ifMatch: true, occurredAt: true });
    }
    expect(commandSpec('POST', '/v1/hawb-series/LE')).toMatchObject({ ifMatch: false });
  });
  it('SEA’s hand-written changes at the movement’s or the visit’s revision, as its handlers take them', () => {
    for (const p of ['/v1/ocean-movements/OM-1/master-bills', '/v1/ocean-movements/OM-1/house-bills', '/v1/ocean-movements/OM-1/carrier-facts',
      '/v1/ocean-movements/OM-1/link-carrier-booking', '/v1/container-visits/CV-1/release', '/v1/container-visits/CV-1/roll', '/v1/container-visits/CV-1/accept-carrier-conflict']) {
      expect(commandSpec('POST', p), p).toMatchObject({ ifMatch: true, occurredAt: true });
    }
    for (const p of ['/v1/ocean-movements', '/v1/container-visits', '/v1/hbl-series']) expect(commandSpec('POST', p), p).toMatchObject({ ifMatch: false, occurredAt: true });
  });
});
