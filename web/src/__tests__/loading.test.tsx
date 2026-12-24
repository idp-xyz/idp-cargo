import { describe, expect, it } from 'vitest';
import { commandSpec } from '../api/http';
import { carrierTakes, executionsCSVCells, executionsCSVHeader, loadedBody, loadingParams, openBody, unloadedBody } from '../pages/warehouse/loading';
import { capacityOf, uldFormsOf, uldsBody } from '../pages/consolidations/bookings';
import { buildUpStage, completeBody, uldBody } from '../pages/warehouse/buildup';
import { planBody } from '../pages/consolidations/loadunits';
import { eventBody, sealBody, vgmBody } from '../pages/movements/containers';

// 验收标准_阶段11_界面.md 十六 9: the execution list's parameters and export, what the loading, build-up, load unit and
// container forms send, and the revisions their commands carry.

const ev = { source: 'SCAN', reference: 'SCAN-0001', at: '2026-12-01T09:30' };

describe('the loading desk (十六 1, 6)', () => {
  it('asks PHY for the executions and exports them in the header’s order', () => {
    expect(loadingParams({ kind: 'BUILD_UP', state: 'LOADING', consolidation: ' C-1 ', id: 'X' })).toEqual({ kind: 'BUILD_UP', state: 'LOADING', consolidation_id: 'C-1', id_starts_with: 'X' });
    const cells = executionsCSVCells({ execution_id: 'X-1', kind: 'STUFFING', state: 'LOADING', consolidation_id: 'C-S', load_unit_no: 1, facility: { location: { code: 'CNSHA' }, code: 'CFS-1' },
      loaded_packs: 8, on_hold: true, open_discrepancies: 0, created_at: 'C' } as never);
    expect(Object.fromEntries(executionsCSVHeader.map((h, i) => [h, cells[i]]))).toEqual({
      执行号: 'X-1', 种类: 'STUFFING', 状态: 'LOADING', 集拼: 'C-S', 装箱单元: 1, 地点: 'CNSHA CFS-1', 在装件数: 8, 暂停: 'Y', 未结差异: 0, 建立时间: 'C',
    });
  });
  it('opens a stuffing or build-up on its unit, a tender on none', () => {
    const f = { id: 'X-1', consolidation: 'C-1', kind: 'BUILD_UP', unit: '2', location: 'cnpvg', facility: 'wh-1' };
    expect(openBody(f)).toEqual({ execution_id: 'X-1', consolidation_id: 'C-1', kind: 'BUILD_UP', facility: { location: { scheme: 'UNLOCODE', code: 'CNPVG' }, code: 'WH-1' }, load_unit_no: 2 });
    expect(openBody({ ...f, kind: 'TENDER', unit: '' })).not.toHaveProperty('load_unit_no');
    expect(typeof openBody({ ...f, unit: '' })).toBe('string');
  });
  it('loads whole packs from a lot, unloads with a reason', () => {
    expect(loadedBody({ lot: 'L-1', packs: '6', condition: [], weight: '', volume: '' }, { weight: 'KGM', volume: 'DMQ' }, ev)).toEqual({
      lot_id: 'L-1', packs: 6, condition: 'GOOD', evidence: { source: 'SCAN', reference: 'SCAN-0001', occurred_at: '2026-12-01T01:30:00.000Z' },
    });
    expect(loadedBody({ lot: 'L-1', packs: '2', condition: ['WET'], weight: '100', volume: '0.3' }, { weight: 'KGM', volume: 'DMQ' }, ev)).toMatchObject({
      condition: 'WET', gross_weight: { unit: 'KGM', amount: 100 }, volume: { unit: 'DMQ', amount: 300 },
    });
    expect(typeof loadedBody({ lot: '', packs: '6', condition: [], weight: '', volume: '' }, { weight: 'KGM', volume: 'DMQ' }, ev)).toBe('string');
    expect(unloadedBody(3, { packs: '2', reason: 'MISLOADED', weight: '' }, 'KGM', ev)).toMatchObject({ line_no: 3, packs: 2, reason: 'MISLOADED' });
    expect(typeof unloadedBody(3, { packs: '0', reason: 'MISLOADED', weight: '' }, 'KGM', ev)).toBe('string');
  });
});

describe('the build-up (十六 7)', () => {
  it('records the ULD in whole kilograms, completes with its contour, tag and destination', () => {
    expect(uldBody({ number: 'pmc12345mu', owner: 'AIRLINE', tare: '110', nets: '15', straps: '', max: '6804', tareIncludesNets: false })).toEqual({
      uld_number: 'PMC12345MU', owner: 'AIRLINE', tare_kg: 110, nets_kg: 15, straps_kg: 0, tare_includes_nets: false, marked_max_gross_kg: 6804,
    });
    expect(typeof uldBody({ number: 'PMC12345MU', owner: 'MU', tare: '110.5', nets: '', straps: '', max: '', tareIncludesNets: false })).toBe('string');
    expect(completeBody({ contour: 'q7', contourPassed: true, positionPending: false, seal: 'S-1', destination: 'fra', cao: false }, ev)).toMatchObject({
      contour: 'Q7', contour_passed: true, position_pending: false, security_seal: 'S-1', tag_destination: 'FRA', cargo_aircraft_only: false, tag: { reference: 'SCAN-0001' },
    });
    expect(typeof completeBody({ contour: 'Q7', contourPassed: true, positionPending: false, seal: '', destination: 'FRANKFURT', cao: false }, ev)).toBe('string');
  });
  it('knows a build-up completed and handed over, taken back after', () => {
    const completion = { no: 1 };
    expect(buildUpStage({ build_up: { completion, hand_overs: [] } } as never)).toEqual({ completed: true, handedOver: false });
    expect(buildUpStage({ build_up: { completion, hand_overs: [{ completion_no: 1, at: '2026-12-01T10:00:00Z' }] } } as never)).toEqual({ completed: true, handedOver: true });
    expect(buildUpStage({ build_up: { completion, hand_overs: [{ completion_no: 1, at: '2026-12-01T10:00:00Z' }], take_backs: [{ completion_no: 1, at: '2026-12-01T11:00:00Z' }] } } as never).handedOver).toBe(false);
  });
});

describe('the load units and the container’s steps (十六 5, 8)', () => {
  it('plans a container by its size type, a ULD on a booking’s line', () => {
    expect(planBody('CONTAINER', { typeCode: '45g1', booking: '', line: '', contour: '', deck: '' })).toEqual({ kind: 'CONTAINER', type_code: '45G1' });
    expect(planBody('ULD', { typeCode: 'pmc', booking: 'BK-1', line: '1', contour: 'q7', deck: 'MAIN_DECK' })).toEqual({ kind: 'ULD', type_code: 'PMC', booking_id: 'BK-1', capacity_line: 1, contour: 'Q7', deck: 'MAIN_DECK' });
    expect(typeof planBody('ULD', { typeCode: 'XYZ', booking: 'BK-1', line: '1', contour: '', deck: '' })).toBe('string');
    expect(planBody('ULD', { typeCode: 'PMC', booking: '', line: '', contour: '', deck: 'MAIN_DECK' })).toEqual({ kind: 'ULD', type_code: 'PMC', deck: 'MAIN_DECK' }); // a line later
  });
  it('a seal, a VGM at its party’s revision, an event at a place', () => {
    expect(sealBody({ number: 'cn123', party: 'SHIPPER', at: '2026-12-01T09:30', source: 'CFS scan' })).toEqual({ number: 'CN123', party: 'SHIPPER', applied_at: '2026-12-01T01:30:00.000Z', source: 'CFS scan' });
    const vgm = { kg: '12000', method: 'METHOD_1', party: 'P-ACME', at: '2026-12-01T09:30', signatory: '张三', late: '' };
    expect(vgmBody(vgm, () => 3)).toEqual({ mass: { unit: 'KGM', amount: 12000 }, method: 'METHOD_1', responsible_party_id: 'P-ACME', responsible_party_revision: 3,
      determined_at: '2026-12-01T01:30:00.000Z', signatory: '张三' });
    expect(vgmBody(vgm, () => undefined)).toBe('找不到这个责任方的当事人记录');
    expect(eventBody({ kind: 'GATE_IN_TERMINAL', location: 'cnsha', at: '2026-12-01T09:30', source: 'EDI', reference: 'R-1' })).toMatchObject({ location: 'CNSHA', happened_at: '2026-12-01T01:30:00.000Z' });
  });
});

describe('the revisions (十六 9)', () => {
  it('the execution’s steps at its revision, its opening without; the units at the consolidation’s; the container’s at the visit’s', () => {
    expect(commandSpec('POST', '/v1/load-executions')).toMatchObject({ ifMatch: false });
    for (const p of ['start', 'loaded', 'unloaded', 'holds', 'close', 'cancel', 'carrier-evidence', 'build-up/checks', 'build-up/uld', 'build-up/weighings', 'build-up/complete',
      'build-up/hand-over', 'build-up/reweighings', 'build-up/take-back', 'build-up/reopen']) {
      expect(commandSpec('POST', `/v1/load-executions/X-1/${p}`), p).toMatchObject({ ifMatch: true });
    }
    expect(commandSpec('POST', '/v1/consolidations/C-1/load-units')).toMatchObject({ ifMatch: true });
    expect(commandSpec('POST', '/v1/consolidations/C-1/load-plans/BK-1/confirm')).toMatchObject({ ifMatch: false });
    for (const p of ['seals', 'stuffing-done', 'vgm-assertions', 'vgm-response', 'events']) expect(commandSpec('POST', `/v1/container-visits/CV-1/${p}`), p).toMatchObject({ ifMatch: true, occurredAt: true });
  });
});

describe('the review of V2.185', () => {
  it('M1: an air line’s ULDs come back as BOOK keeps them, limits and contours included; a duplicate refused', () => {
    const recorded = [{ type: 'PMC', count: 2, deck: 'MAIN_DECK', contour: 'Q7', max_gross_kg: 6800, basis: 'B77F', max_cargo_kg: 6500 }, { type: 'PMC', count: 1, deck: 'MAIN_DECK', contour: 'Q6' }, { type: 'AKE', count: 4 }];
    expect(uldsBody(uldFormsOf(recorded))).toEqual(recorded);
    const forms = uldFormsOf(recorded);
    expect(uldsBody([...forms, { ...forms[1] }])).toMatch(/只写一行/);
    expect(uldsBody([{ ...forms[0], basis: '' }])).toMatch(/依据/);
    expect(uldsBody([{ ...forms[0], maxCargo: '7000' }])).toMatch(/不超过/);
    expect(uldsBody([{ ...forms[2], count: '100' }])).toMatch(/99/);
    expect(uldsBody([{ ...forms[2], type: 'XYZ' }])).toMatch(/三位代码/);
  });
  it('M2: the carrier’s evidence once PHY takes it: closed, or a build-up handed over; never in rework', () => {
    expect(carrierTakes({ kind: 'TENDER', state: 'LOADING' })).toBe(false);
    expect(carrierTakes({ kind: 'TENDER', state: 'CLOSED' })).toBe(true);
    expect(carrierTakes({ kind: 'STUFFING', state: 'CLOSED' })).toBe(true);
    expect(carrierTakes({ kind: 'STUFFING', state: 'REWORK' })).toBe(false);
    expect(carrierTakes({ kind: 'BUILD_UP', state: 'CLOSED', build_up: { completion: { no: 1 }, hand_overs: [{ completion_no: 1, at: '2026-12-01T10:00:00Z' }] } })).toBe(true);
    expect(carrierTakes({ kind: 'BUILD_UP', state: 'CLOSED', build_up: { completion: { no: 1 } } })).toBe(false); // completed, not handed over
    expect(carrierTakes({ kind: 'BUILD_UP', state: 'CLOSED', build_up: { completion: { no: 1 }, hand_overs: [{ completion_no: 1, at: '2026-12-01T10:00:00Z' }],
      take_backs: [{ completion_no: 1, at: '2026-12-01T11:00:00Z' }] } })).toBe(false); // taken back
  });
  it('N1: a ULD-only line recorded with 0 pieces goes back unchanged', () => {
    expect(capacityOf({ pieces: '0', weight: '600', volume: '' }, 'AIR_CONSOL', undefined, true)).toMatchObject({ pieces: 0 });
    expect(capacityOf({ pieces: '0', weight: '600', volume: '' }, 'AIR_CONSOL')).toMatch(/整数/);
  });
  it('L3: a volume loaded with its weight, in the lot’s units', () => {
    expect(loadedBody({ lot: 'L-1', packs: '1', condition: ['GOOD'], weight: '', volume: '0.1' }, { weight: 'KGM', volume: 'MTQ' }, ev)).toMatch(/重量/);
    expect(loadedBody({ lot: 'L-1', packs: '1', condition: ['GOOD'], weight: '10', volume: '2' }, { weight: 'KGM', volume: 'MTQ' }, ev)).toMatchObject({ gross_weight: { unit: 'KGM' }, volume: { unit: 'MTQ' } });
  });
});
