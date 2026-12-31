import { describe, expect, it } from 'vitest';
import { commandSpec } from '../api/http';
import { disagreement } from '../i18n/zh-CN';
import { correctable, correctionForm, evidenceBody, isCarrierReport, milestonesPath, supersessionBody, whereOf } from '../pages/tracking/milestones';
import { airCSVCells, airCSVHeader, airParams, seaCSVCells, seaCSVHeader, seaParams } from '../pages/tracking/carrier-reports';

// 验收标准_阶段11_界面.md 十八 11: the carrier report lists' parameters and export, what the evidence forms send, which
// evidence a person may change, the carrier's reports and where an operation's fact is kept, conflicts in Chinese, and
// that the evidence commands carry no If-Match.

const f = { id: 'EV-1', classifier: 'ACTUAL', at: '2026-12-24T09:30', source: '目的港代理邮件', reference: 'FRA-REL-001', transport: '', location: 'DEFRA', pieces: '', total: '', note: '' };

describe('an evidence recorded (十八 6)', () => {
  it('names its milestone, subject, time and document; pieces with their total or neither', () => {
    expect(evidenceBody('SHIPMENT', 'SH-1', 'DESTINATION_RELEASED', f)).toEqual({ evidence_id: 'EV-1', subject_kind: 'SHIPMENT', subject_id: 'SH-1', code: 'DESTINATION_RELEASED',
      classifier: 'ACTUAL', event_at: '2026-12-24T01:30:00.000Z', document: { source: '目的港代理邮件', reference: 'FRA-REL-001' }, location: 'DEFRA' });
    expect(evidenceBody('SHIPMENT', 'SH-1', 'DELIVERED', { ...f, pieces: '4', total: '10' })).toMatchObject({ pieces: 4, total_pieces: 10 });
    expect(evidenceBody('SHIPMENT', 'SH-1', 'DELIVERED', { ...f, pieces: '4', total: '' })).toMatch(/总件数/);
    expect(evidenceBody('SHIPMENT', 'SH-1', 'DELIVERED', { ...f, pieces: '11', total: '10' })).toMatch(/总件数/);
    expect(evidenceBody('SHIPMENT', 'SH-1', 'DELIVERED', { ...f, reference: '' })).toMatch(/文件编号/);
    expect(milestonesPath('CONSOLIDATION', 'C 1')).toBe('/v1/consolidations/C%201/milestones');
  });
});

describe('a correction or a retraction (十八 7)', () => {
  const recorded = { evidence_id: 'EV-1', origin: 'OPERATOR', classifier: 'ACTUAL', event_at: '2026-12-24T01:30:00Z', source: 'mail', reference: 'R-1', pieces: 4, total_pieces: 10 };
  it('a correction is a new evidence with a reason; a retraction only the reason', () => {
    const g = { ...correctionForm(recorded as never), id: 'EV-2' };
    expect(g).toMatchObject({ at: '2026-12-24T09:30', source: 'mail', reference: 'R-1', pieces: '4', total: '10' });
    expect(supersessionBody('', g)).toMatch(/原因/);
    expect(supersessionBody('到货时间写错了一小时', g)).toEqual({ new_id: 'EV-2', correction: { event_at: '2026-12-24T01:30:00.000Z', document: { source: 'mail', reference: 'R-1' },
      pieces: 4, total_pieces: 10 }, reason: '到货时间写错了一小时' });
    expect(supersessionBody('录错了货票', null)).toEqual({ correction: null, reason: '录错了货票' });
  });
  it('only an operator’s evidence standing may be changed; an operation’s fact is changed where it is kept', () => {
    expect(correctable(recorded as never)).toBe(true);
    expect(correctable({ ...recorded, superseded_by: 'EV-2' } as never)).toBe(false);
    expect(correctable({ ...recorded, origin: 'CONTEXT' } as never)).toBe(false);
    const phy = { origin: 'CONTEXT', source: 'PHY', reference: 'execution X-B1 carrier evidence 1' };
    const sea = { origin: 'CONTEXT', source: 'SEA', reference: 'movement OM-1 carrier fact 2 DEPARTED' };
    const derived = { origin: 'CONTEXT', source: 'PHY', reference: 'execution X-B1 on MU5101/02DEC' };
    expect([isCarrierReport(phy), isCarrierReport(sea), isCarrierReport(derived), isCarrierReport({ origin: 'CONTEXT', source: 'PHY', reference: 'lot L-1 line 1' })]).toEqual([true, true, true, false]);
    // every reference EVT's sources give links to its page (V2.187's review, M2)
    const w = (source: string, reference: string, shipment = '') => whereOf({ origin: 'CONTEXT', source, reference }, shipment);
    expect(w('PHY', 'execution X-B1 carrier evidence 1')).toEqual({ to: '/load-executions/X-B1', search: { tab: 'carrier' } });
    expect(w('PHY', 'execution X-B1 BUILT_UP')).toEqual({ to: '/load-executions/X-B1' });
    expect(w('PHY', 'lot L-1 line 1')).toEqual({ to: '/cargo-lots/L-1' });
    expect(w('PHY', 'lot L-1 screening 1 PASSED')).toEqual({ to: '/cargo-lots/L-1' });
    expect(w('PHY', 'membership entry 2 in C-1')).toEqual({ to: '/consolidations/C-1' });
    expect(w('SEA', 'movement OM-1 carrier fact 2 DEPARTED')).toEqual({ to: '/ocean-movements/OM-1', search: { tab: 'facts' } });
    expect(w('SEA', 'movement OM-1 master bill COSU1')).toEqual({ to: '/ocean-movements/OM-1', search: { tab: 'bills' } });
    expect(w('SEA', 'container TEMU1234565 event 2 GATE_IN_TERMINAL')).toEqual({ to: '/container-visits', search: { container: 'TEMU1234565' } });
    expect(w('BOOK', 'booking BK-1 capacity 2')).toEqual({ to: '/bookings/BK-1' });
    expect(w('FUL', 'plan 2 confirmed', 'SH-1')).toEqual({ to: '/shipments/SH-1' });
    expect(w('DOC', 'HAWB SHA0000001 version 1')).toEqual({ to: '/documents', search: { number: 'SHA0000001' } });
    expect(w('PHY', 'lot L/1 line 1')).toEqual({ to: '/cargo-lots/L%2F1' });
    expect([w('FUL', 'plan 2 confirmed'), w('CUS', 'receipt R-1 (ACCEPTED), declaration D-1'), whereOf({ origin: 'OPERATOR', source: 'PHY', reference: 'execution X-1' })]).toEqual([null, null, null]);
  });
  it('says in Chinese what the sources disagree on', () => {
    // the parts EVT names (V2.187's review, L1): a lot's receipt line, a lot, an operator's evidence; an instant in China time
    expect(['the milestone', 'part lot L-1 line 2 on MU587/02DEC', 'part lot L-1 line 2', 'part lot L-1', 'part evidence EV-7', 'on MU587/02DEC', 'whole before parts',
      'at 2026-12-24T01:00:00.5Z', 'part unit 3 on MU587/02DEC', 'part execution X-1', 'part execution container TEMU1234565'].map(disagreement))
      .toEqual(['整个里程碑', '批次 L-1 第 2 行（MU587/02DEC）', '批次 L-1 第 2 行', '批次 L-1', '证据 EV-7', 'MU587/02DEC 上', '整体先于分批报告', '2026-12-24 09:00:00（北京时间）那次',
        '第 3 个装载单元（MU587/02DEC）', '装载执行 X-1', '箱 TEMU1234565']);
  });
});

describe('the carrier reports (十八 8)', () => {
  it('asks PHY and SEA for their lists and exports them in the header’s order', () => {
    expect(airParams({ fact: 'DEPARTED', consolidation: ' C-1 ', shipment: '', transport: 'MU5', since: '2026-12-01' }))
      .toEqual({ fact: 'DEPARTED', consolidation_id: 'C-1', shipment_id: '', transport_starts_with: 'MU5', recorded_since: '2026-12-01' });
    expect(seaParams({ fact: 'ROLLED', movement: 'OM-1', vessel: 'COSCO' })).toEqual({ kind: 'ROLLED', movement_id: 'OM-1', consolidation_id: '', vessel_starts_with: 'COSCO', recorded_since: '' });
    const air = airCSVCells({ recorded_at: 'R', fact: 'ACCEPTED', execution_id: 'X-1', consolidation_id: 'C-1', shipment_id: '', pieces: 10, transport: 'MU5101/02DEC',
      evidence: { source: 'FSU', reference: 'RCS-1' }, recorded_by: 'wh-1' } as never);
    expect(Object.fromEntries(airCSVHeader.map((h, i) => [h, air[i]]))).toMatchObject({ 事实: 'ACCEPTED', 货票: '整个主单', 重量: '', 航班: 'MU5101/02DEC', 编号: 'RCS-1' });
    const sea = seaCSVCells({ recorded_at: 'R', kind: 'DEPARTED', movement_id: 'OM-1', consolidation_id: 'C-S', vessel: 'COSCO SHIPPING ARIES', voyage: '041W', source: 'IFTSTA', reference: 'IFT-1' } as never);
    expect(Object.fromEntries(seaCSVHeader.map((h, i) => [h, sea[i]]))).toMatchObject({ 事实: 'DEPARTED', 船名航次: 'COSCO SHIPPING ARIES 041W', 来源: 'IFTSTA', 说明: '' });
    // V2.202: a report of a loading somebody found wrong says so
    const wrong = seaCSVCells({ recorded_at: 'R', kind: 'LOADED_ON_BOARD', movement_id: 'OM-1', vessel: 'V', voyage: '1', released: true } as never);
    expect(Object.fromEntries(seaCSVHeader.map((h, i) => [h, wrong[i]]))).toMatchObject({ 事实: 'LOADED_ON_BOARD', 说明: '不算装船：已核实没有装' });
    expect(wrong).toHaveLength(seaCSVHeader.length);
  });
  it('the evidence commands take no If-Match', () => {
    expect(commandSpec('POST', '/v1/evidence')?.ifMatch).toBe(false);
    expect(commandSpec('POST', '/v1/evidence/EV-1/supersession')?.ifMatch).toBe(false);
  });
});
