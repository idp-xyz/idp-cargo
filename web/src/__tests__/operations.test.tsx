import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { commandSpec } from '../api/http';
import { destinationOf } from '../api/where';
import { zhCN } from '../i18n/zh-CN';
import { operationSteps, operationsCSVCells, operationsCSVHeader, operationsParams, resumed, shortID, stepText } from '../pages/operations/operations';
import { blank, quantityText, requestRows } from '../pages/operations/request';
import { freeIn, maySplit, restOf, splitBody, splitKindOf, type Part, type SplitForm } from '../pages/operations/split';
import { commandName } from '../pages/consolidations/operations';
import { newEvidence } from '../pages/warehouse/receiving';
import { can } from '../api/permissions';

// 验收标准_阶段11_界面.md 二十 9: the one-step operations' list and page, who may go on with one or give it up, the request
// read in Chinese, and a split whose two parts always add up.

const name = (field: string, value?: string | null) => (value ? `${field}:${value}` : '');

describe('the one-step operation list (二十 5)', () => {
  it('asks for the operations not finished unless a state or all of them is chosen; mine or another’s, never both', () => {
    expect(operationsParams({})).toEqual({ kind: '', state: '', open: 'true', mine: '', requested_by: '', consolidation_id: '', booking_id: '', shipment_id: '' });
    expect(operationsParams({ state: 'DONE' })).toMatchObject({ state: 'DONE', open: '' });
    expect(operationsParams({ state: 'ALL' })).toMatchObject({ state: '', open: '' });
    expect(operationsParams({ mine: '1', by: 'mia' })).toMatchObject({ mine: 'true', requested_by: '' });
    expect(operationsParams({ by: ' mia ', consolidation: ' C-1 ', booking: 'BK-1', shipment: 'SH-1' })).toMatchObject({ mine: '', requested_by: 'mia', consolidation_id: 'C-1', booking_id: 'BK-1', shipment_id: 'SH-1' });
  });
  it('says the step an operation waits at, or how many are done, and exports in the header’s order', () => {
    const row = { operation_id: 'OP-1', kind: 'CHANGE_CONSOLIDATION', state: 'STOPPED', steps: 4, steps_done: 1, step_no: 2, step_command: 'RecordConsolAttachment', step_subject: 'SH-1', refusal: 'ful: X', consolidation_id: 'C-1',
      to_consolidation_id: 'C-2', shipments: ['SH-1', 'SH-2'], requested_by: 'ops-1', requested_at: 'A', changed_at: 'B' };
    expect(stepText(row)).toBe('第 2/4 步：货票记下集拼（SH-1）');
    expect(stepText({ steps: 4, steps_done: 4 })).toBe('4/4 步已做');
    const cells = operationsCSVCells(row);
    expect(Object.fromEntries(operationsCSVHeader.map((h, i) => [h, cells[i]]))).toMatchObject({ 操作号: 'OP-1', 状态: 'STOPPED', '集拼 · 订舱': 'C-1 → C-2', 货票: 'SH-1 SH-2', 发起人: 'ops-1', 最后变化: 'B' });
    expect(cells).toHaveLength(operationsCSVHeader.length);
    expect([shortID('ui-65de665d-64d8-471f-a230-e414c85e87a0'), shortID('OP-ATTACH-HA1'), shortID()]).toEqual(['ui-65de665d…', 'OP-ATTACH-HA1', '']);
  });
  it('names every step the platform plans in Chinese', () => {
    const src = readFileSync('../internal/bootstrap/operations.go', 'utf8');
    const planned = new Set([...src.matchAll(/Command: "([A-Za-z]+)"/g)].map((m) => m[1]!).concat([...src.matchAll(/case "([A-Z][A-Za-z]+)"/g)].map((m) => m[1]!).filter((c) => /[a-z]/.test(c))));
    expect(planned.size).toBeGreaterThan(20);
    expect([...planned].filter((c) => commandName(c) === c)).toEqual([]);
  });
});

describe('an operation (二十 2, 6)', () => {
  const ops = (p: string) => can({ permissions: ['ful:*'], namedActions: ['ful:AbandonOthersExecutionOperation'] }, p);
  const lead = (p: string) => can({ permissions: ['ful:*', 'ful:AbandonOthersExecutionOperation'], namedActions: ['ful:AbandonOthersExecutionOperation'] }, p);
  const stopped = { state: 'STOPPED', requested_by: 'ops-1', request: '{}' };
  it('is gone on with only by whoever asked for it, given up by them or by name for another', () => {
    expect(operationSteps(stopped, 'ops-1', ops)).toEqual({ resume: true, abandon: true, onBehalf: false, why: null });
    expect(operationSteps(stopped, 'ops-2', ops)).toMatchObject({ resume: false, abandon: false, why: '只有发起人 ops-1 能续做。' });
    expect(operationSteps(stopped, 'lead-1', lead)).toMatchObject({ resume: false, abandon: true, onBehalf: true });
    expect(operationSteps({ ...stopped, request: undefined }, 'ops-1', ops)).toMatchObject({ resume: false, abandon: true, why: zhCN.operations.noRequest });
    for (const state of ['DONE', 'ABANDONED']) expect(operationSteps({ ...stopped, state }, 'ops-1', ops)).toMatchObject({ resume: false, abandon: false, why: null });
  });
  it('says what a resume came to', () => {
    expect(resumed({ state: 'DONE' })).toBe(zhCN.operations.resumedDone);
    expect(resumed({ state: 'STOPPED', steps: [{ no: 1, state: 'DONE' }, { no: 2, state: 'REFUSED', refusal: 'words' }] })).toBe('续做后停在第 2 步：words。前面做了的保留。');
  });
  it('sends no revision with a resume, the record’s with an abandonment; its to-do opens its page', () => {
    expect(commandSpec('POST', '/v1/operations/OP-1/resume')).toMatchObject({ ifMatch: false, occurredAt: true });
    expect(commandSpec('POST', '/v1/operations/OP-1/abandon')).toMatchObject({ ifMatch: true });
    expect(destinationOf('POST /v1/operations/OP-1/resume by ops-1, or /abandon')).toMatchObject({ kind: 'screen', href: '/operations/OP-1' });
    expect(destinationOf('GET /v1/operations')).toMatchObject({ kind: 'screen', href: '/operations' });
  });
});

describe('the request in Chinese (二十 6)', () => {
  it('lists what was asked in the dictionary’s order, a code by its name, nothing that says nothing', () => {
    const asked = JSON.stringify({ Reason: 'SPACE_SHORTAGE', ActorID: 'ops-1', TenantID: 'T', CommandID: 'OP', OccurredAt: '2026-12-24T08:00:00Z', ReasonText: '', ShipmentID: 'SH-1', ConsolidationID: 'C-1', ToConsolidationID: 'C-2' });
    expect(requestRows('CHANGE_CONSOLIDATION', asked, name)).toEqual([['货票', 'SH-1'], ['集拼', 'C-1'], ['去的集拼', 'C-2'], ['原因', 'phy.membership.reason:SPACE_SHORTAGE']]);
  });
  it('reads quantities, a split’s received cartons and a carrier’s new capacity', () => {
    const split = JSON.stringify({ Packs: 4, GrossWeight: { Unit: 'KGM', Amount: 200 }, Volume: { Unit: '', Amount: 0 }, ReceivedDamaged: null, ReceivedConditions: [{ Condition: 'DAMAGED+WET', Packs: 2 }], Reason: '少到两件',
      LabelEvidence: { Source: 'SCAN', Reference: 'R-1', SHA256: '', OccurredAt: '2026-12-24T08:00:00Z' }, Weighing: { GrossWeight: { Unit: 'KGM', Amount: 100 }, Method: 'SCALE', PackageGroups: null } });
    expect(Object.fromEntries(requestRows('SHORT_SHIP', split, name))).toEqual({ 留下的件数: '4', 留下的毛重: '200 公斤', 走的件的货况: 'phy.condition:DAMAGED+phy.condition:WET 2 件', 换标签的证据: `扫描${zhCN.sep}R-1`,
      走的件称重: `100 公斤${zhCN.sep}phy.measure.method:SCALE`, 原因: '少到两件' });
    const change = JSON.stringify({ BookingID: 'BK-1', Reason: 'ROLLOVER', Answer: { Channel: 'EMAIL', Evidence: { SHA256: 'x' } }, Lines: [{ Capacity: { Pieces: 20, GrossWeight: { Unit: 'KGM', Amount: 1000 } }, Legs: [{ Flight: 'MU587', Loading: { Scheme: 'IATA', Code: 'PVG' }, Discharge: { Scheme: 'IATA', Code: 'JFK' } }] }] });
    expect(Object.fromEntries(requestRows('BOOKING_CHANGE', change, name))).toEqual({ 订舱: 'BK-1', 原因: 'book.capacity_reason:ROLLOVER', 承运人的答复: 'book.channel:EMAIL', 新的舱位: `第 1 行：20 件${zhCN.sep}1000 公斤${zhCN.sep}MU587${zhCN.sep}PVG→JFK` });
  });
  it('shows a field it does not know as it is, and nothing for what is no request', () => {
    expect(requestRows('ATTACH', '{"Later":{"A":1},"HouseBill":"H-1"}', name)).toEqual([['分单号', 'H-1'], ['Later', '{"A":1}']]);
    expect(requestRows('ATTACH', 'not json', name)).toEqual([]);
    expect(requestRows('ATTACH', undefined, name)).toEqual([]);
    expect(blank({ Unit: '', Amount: 0 })).toBe(true);
    expect(blank('0001-01-01T00:00:00Z')).toBe(true);
    expect(quantityText({ Unit: 'DMQ', Amount: 1500 })).toBe('1.5 立方米');
    expect(quantityText({ Unit: '', Amount: 0 })).toBe(''); // a volume not given
  });
  it('knows every field of the six requests', () => {
    const src = readFileSync('../internal/bootstrap/operations.go', 'utf8');
    const fields = new Set<string>();
    for (const kind of ['AttachHouse', 'ChangeConsolidation', 'FollowBookingChange', 'SplitHouse', 'ReleaseBooking']) {
      const body = new RegExp(`type ${kind}InOneStep struct \\{([\\s\\S]*?)\\n\\}`).exec(src)![1]!;
      for (const m of body.matchAll(/^\t([A-Z][A-Za-z0-9]*)\s+\S/gm)) fields.add(m[1]!);
    }
    expect(fields.size).toBeGreaterThan(30);
    expect([...fields].filter((f) => !(f in zhCN.operations.request.fields) && !['CommandID', 'TenantID', 'ActorID', 'OccurredAt'].includes(f))).toEqual([]);
  });
});

describe('a split (二十 7)', () => {
  const part: Part = { obligation_id: 'OB-1', obligation_version: 1, packs: 6, obligation_packs: 6, gross_weight: { unit: 'KGM', amount: 300 }, volume: { unit: 'DMQ', amount: 1500 } };
  const form: SplitForm = { packs: '4', weight: '200', volume: '1', shipment: 'SH-1B', target: 'C-2', booking: '', received: '', lot: '', newLot: '', label: '', conditions: {}, packageType: '', weigh: { weight: '', volume: '', method: 'SCALE', groups: '' }, reason: '少到两件，明天补' };
  const evidence = { ...newEvidence(), reference: 'R-1' };
  const body = (f: Partial<SplitForm>, p: Part | undefined = part, lots: Parameters<typeof splitBody>[3] = []) => splitBody('SH-1', p, { ...form, ...f }, lots, 'C-1', evidence, evidence);

  it('fits a house where it is: short-shipped while open, re-planned once an air consolidation is closed', () => {
    const at = (state: string, kind = 'AIR_CONSOL', live = true) => splitKindOf({ live, consolidation: { state, kind } });
    expect(at('OPEN')).toBe('SHORT_SHIP');
    expect(at('OPEN', 'SEA_LCL_OWN')).toBe('SHORT_SHIP');
    expect(at('CLOSED')).toBe('REPLAN_OFFLOADED');
    expect(at('CLOSED', 'SEA_LCL_OWN')).toBeNull();
    expect(at('CANCELLED')).toBeNull();
    expect(at('OPEN', 'AIR_CONSOL', false)).toBeNull();
    expect(splitKindOf(undefined)).toBeNull();
    const all = (p: string) => can({ permissions: ['ful:*', 'com:*', 'phy:*'], namedActions: [] }, p);
    expect(maySplit(all, 'REPLAN_OFFLOADED')).toBe(true);
    expect(maySplit((p) => p !== 'com:ReserveObligationForFulfillment' && all(p), 'SHORT_SHIP')).toBe(false);
  });
  it('moves the part less what stays, so the two add up; refuses all, none, or more', () => {
    expect(restOf(part, form)).toEqual({ keeps: { packs: 4, gross_weight: { unit: 'KGM', amount: 200 }, volume: { unit: 'DMQ', amount: 1000 } }, moves: { packs: 2, gross_weight: { unit: 'KGM', amount: 100 }, volume: { unit: 'DMQ', amount: 500 } } });
    for (const packs of ['0', '6', '7', '', '2.5']) expect(restOf(part, { ...form, packs })).toBe('留下的件数写 1 到 5 的整数：这部分共 6 件，要留一些、走一些');
    expect(restOf(part, { ...form, weight: '300' })).toBe('留下的毛重要大于 0、小于 300 公斤');
    expect(restOf(part, { ...form, volume: '1.5' })).toBe('留下的体积要大于 0、小于 1.5 立方米');
    expect(restOf(part, { ...form, volume: '' })).toBe('留下的体积要大于 0、小于 1.5 立方米');
    expect(restOf({ ...part, volume: undefined }, { ...form, volume: '' })).toMatchObject({ moves: { packs: 2 } });
    expect(restOf({ ...part, volume: undefined }, form)).toBe(zhCN.split.noVolume);
  });
  it('states what moves only when the house plans part of a larger obligation', () => {
    expect(body({})).toEqual({ shipment_id: 'SH-1', obligation_id: 'OB-1', obligation_version: 1, packs: 4, gross_weight: { unit: 'KGM', amount: 200 }, volume: { unit: 'DMQ', amount: 1000 }, new_shipment_id: 'SH-1B', to_consolidation_id: 'C-2', reason: '少到两件，明天补' });
    expect(body({}, { ...part, obligation_packs: 10 })).toMatchObject({ rest_packs: 2, rest_gross_weight: { unit: 'KGM', amount: 100 }, rest_volume: { unit: 'DMQ', amount: 500 } });
    expect(body({ target: '' })).not.toHaveProperty('to_consolidation_id');
    expect(body({ booking: 'BK-2|3' })).toMatchObject({ to_booking_id: 'BK-2', to_capacity_line: 3 });
  });
  it('says what is missing: the part, another id, a booking for a rest that stays, a reason', () => {
    expect(splitBody('SH-1', undefined, form, [], 'C-1', evidence, evidence)).toBe('请填写分配');
    expect(body({ shipment: 'SH-1' })).toBe(zhCN.split.anotherId);
    expect(body({ target: 'C-1' })).toBe(zhCN.split.staysOnAnotherBooking);
    expect(body({ target: 'C-1', booking: 'BK-2|1' })).toMatchObject({ to_consolidation_id: 'C-1', to_booking_id: 'BK-2' });
    expect(body({ reason: '少' })).toBe('原因至少 4 个字');
  });
  it('moves received cartons from what a lot holds free, labelled, weighed unless all of it moves, by condition', () => {
    const lot = { lot_id: 'L-1', held_packs: 6, loaded_packs: 3, conditions: [{ condition: 'GOOD', packs: 6 }] };
    const received = { received: '2', lot: 'L-1', newLot: 'L-2', label: 'LBL-2', weigh: { weight: '100', volume: '', method: 'SCALE', groups: '' } };
    expect(freeIn(lot)).toBe(3);
    expect(body(received, part, [lot])).toMatchObject({ received_packs_moving: 2, from_lot_id: 'L-1', new_lot_id: 'L-2', label_reference: 'LBL-2', label_evidence: { source: 'SCAN', reference: 'R-1' }, weighing: { gross_weight: { unit: 'KGM', amount: 100 }, method: 'SCALE' } });
    expect(body(received, part, [lot])).not.toHaveProperty('received_conditions');
    expect(body({ ...received, received: '3' }, part, [lot])).toBe('走的件里已收的件数写 0 到 2 的整数');
    expect(body(received, part, [{ ...lot, loaded_packs: 5 }])).toBe('批次 L-1 里没装的只有 1 件');
    expect(body({ ...received, label: '' }, part, [lot])).toBe('请填写新标签编号');
    expect(body({ ...received, weigh: { ...received.weigh, weight: '' } }, part, [lot])).toBe(zhCN.lists.qty.notKg);
    expect(body({ ...received, weigh: { ...received.weigh, weight: '' } }, part, [{ ...lot, held_packs: 2, loaded_packs: 0 }])).not.toHaveProperty('weighing');
    const mixed = { ...lot, conditions: [{ condition: 'GOOD', packs: 5 }, { condition: 'WET', packs: 1 }] };
    expect(body(received, part, [mixed])).toBe('按货况写的件数加起来要等于 2 件');
    expect(body({ ...received, conditions: { GOOD: '1', WET: '1' } }, part, [mixed])).toMatchObject({ received_conditions: [{ condition: 'GOOD', packs: 1 }, { condition: 'WET', packs: 1 }] });
    expect(body({ ...received, conditions: { GOOD: '2', WET: '' } }, part, [mixed])).toMatchObject({ received_conditions: [{ condition: 'GOOD', packs: 2 }] });
    expect(body(received, part, [{ ...lot, conditions: [{ condition: 'WET', packs: 6 }] }])).toMatchObject({ received_conditions: [{ condition: 'WET', packs: 2 }] });
  });
});
