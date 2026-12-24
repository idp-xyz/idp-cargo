import { describe, expect, it } from 'vitest';
import { commandSpec, prepareCommand } from '../api/http';
import { conditionOf, dangerousBody, evidenceBody, lotsCSVCells, lotsCSVHeader, measureBody, receiptBody, receivingParams } from '../pages/warehouse/receiving';

// 验收标准_阶段11_界面.md 十五 9: the lot list's parameters and export, what the receiving forms send, and the revisions the
// lot's commands carry (a new lot's receipt at If-Match "0").

const ev = { source: 'SCAN', reference: 'SCAN-0001', at: '2026-12-01T09:30' };

describe('the receiving desk (十五 1, 5)', () => {
  it('asks PHY for the lots by state, shipment, consolidation and id', () => {
    expect(receivingParams({ state: 'RECEIVING', shipment: ' SH-1 ', consolidation: 'C-1', id: 'L' })).toEqual({
      state: 'RECEIVING', shipment_id: 'SH-1', consolidation_id: 'C-1', id_starts_with: 'L',
    });
  });
  it('exports the lots with the header in the order of the cells', () => {
    const cells = lotsCSVCells({ lot_id: 'L-1', shipment_id: 'SH-1', consolidation_id: 'C-1', facility: { location: { code: 'CNPVG' }, code: 'WH-1' }, state: 'RECEIVING',
      received_packs: 4, expected_packs: 6, screening: 'PASSED', open_discrepancies: 1, created_at: 'C' } as never);
    expect(Object.fromEntries(lotsCSVHeader.map((h, i) => [h, cells[i]]))).toEqual({
      批次: 'L-1', 货票: 'SH-1', 集拼: 'C-1', 收货地点: 'CNPVG WH-1', 状态: 'RECEIVING', '已收 / 应收': '4/6', 安检: 'PASSED', 未结差异: 1, 建立时间: 'C',
    });
  });
});

describe('what the forms send (十五 5, 6)', () => {
  it('a condition: GOOD, or its anomalies in PHY’s order joined by +', () => {
    expect([conditionOf([]), conditionOf(['WET', 'DAMAGED']), conditionOf(['OPENED']), conditionOf(['WET', 'OPENED', 'DAMAGED'])]).toEqual(['GOOD', 'DAMAGED+WET', 'OPENED', 'DAMAGED+OPENED+WET']);
  });
  it('the evidence: its source, reference and time, never ahead of now', () => {
    expect(evidenceBody(ev)).toEqual({ source: 'SCAN', reference: 'SCAN-0001', occurred_at: '2026-12-01T01:30:00.000Z' });
    expect(typeof evidenceBody({ ...ev, reference: ' ' })).toBe('string');
    expect(evidenceBody({ ...ev, at: '2099-01-01T00:00' })).toBe('证据的发生时间不能晚于现在');
  });
  it('a receipt: the shipment, whole packs, the package, the condition, the facility', () => {
    const f = { shipment: 'SH-1', packs: '6', packageType: 'ct', condition: ['DAMAGED'], location: 'cnpvg', facility: 'wh-1' };
    expect(receiptBody(f, ev)).toEqual({
      shipment_id: 'SH-1', packs: 6, package_type: 'CT', condition: 'DAMAGED', facility: { location: { scheme: 'UNLOCODE', code: 'CNPVG' }, code: 'WH-1' },
      evidence: { source: 'SCAN', reference: 'SCAN-0001', occurred_at: '2026-12-01T01:30:00.000Z' },
    });
    expect(typeof receiptBody({ ...f, packs: '1.5' }, ev)).toBe('string');
    expect(typeof receiptBody({ ...f, location: 'PVG' }, ev)).toBe('string');
  });
  it('a measurement in the plan’s units, with its package groups', () => {
    expect(measureBody({ weight: '300.5', volume: '2.4', method: 'SCALE', groups: '6 ct 600x400x400, 2 PL 1200x800x1000' }, { weight: 'GRM', volume: 'DMQ' }, ev)).toMatchObject({
      gross_weight: { unit: 'GRM', amount: 300_500 }, volume: { unit: 'DMQ', amount: 2400 }, method: 'SCALE',
      package_groups: [{ count: 6, package_type: 'CT', length_mm: 600, width_mm: 400, height_mm: 400 }, { count: 2, package_type: 'PL', length_mm: 1200, width_mm: 800, height_mm: 1000 }],
    });
    expect(measureBody({ weight: '300', volume: '', method: 'SCALE', groups: '6 boxes' }, { weight: 'KGM', volume: 'DMQ' }, ev)).toBe('包装分组写成 6 CT 600x400x400');
  });
  it('dangerous goods one a line; none says the lot holds none', () => {
    expect(dangerousBody('UN1203 3 II\nun3480 9 cao', ev)).toMatchObject({ items: [
      { un_number: 'UN1203', class: '3', packing_group: 'II', cargo_aircraft_only: false }, { un_number: 'UN3480', class: '9', cargo_aircraft_only: true },
    ] });
    expect(dangerousBody('', ev)).toMatchObject({ items: [] });
    expect(typeof dangerousBody('lithium batteries', ev)).toBe('string');
  });
});

describe('the revisions (十五 9)', () => {
  it('every lot command at the lot’s revision; a new lot’s receipt at "0"', () => {
    for (const p of ['/v1/cargo-lots/L-1/receipts', '/v1/cargo-lots/L-1/measurements', '/v1/cargo-lots/L-1/screenings', '/v1/cargo-lots/L-1/dangerous-goods',
      '/v1/cargo-lots/L-1/condition-changes', '/v1/cargo-lots/L-1/condition-changes/1/review', '/v1/cargo-lots/L-1/condition-changes/1/claim',
      '/v1/cargo-lots/L-1/discrepancies/1/resolve', '/v1/cargo-lots/L-1/complete', '/v1/cargo-lots/L-1/close']) {
      expect(commandSpec('POST', p), p).toMatchObject({ ifMatch: true, occurredAt: true });
    }
    expect(prepareCommand('POST', '/v1/cargo-lots/L-9/receipts', { packs: 1 }, 0).ifMatch).toBe('"0"');
  });
});
