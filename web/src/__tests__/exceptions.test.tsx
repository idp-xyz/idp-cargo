import { describe, expect, it } from 'vitest';
import { commandSpec } from '../api/http';
import { destinationOf } from '../api/where';
import { keepPeople } from '../api/people';
import { can } from '../api/permissions';
import { answerNow, assignBody, caseSteps, caseWhy, consolidationCases, dateAnswerBody, dueRank, exceptionsCSVCells, exceptionsCSVHeader, exceptionsParams, flightsText, mayDo, offloadedColumns, pastDue, readAnswer, severityRank, subjectHref, takeBody } from '../pages/exceptions/exceptions';
import { handledAt } from '../pages/todos/model';
import { zhCN } from '../i18n/zh-CN';

const id = (text: string) => ({ text, asID: true });

// 验收标准_阶段11_界面.md 十九 10: the case list's parameters and export, what each command sends, which buttons a case's
// status, kind, role and holder give, the customer's date answer, the pieces offloaded, and where a case opens.

describe('the case list (十九 3)', () => {
  it('asks for the open cases unless a status or all of them is chosen', () => {
    expect(exceptionsParams({})).toEqual({ kind: '', status: '', open: 'true', severity: '', role: '', mine: '', assignee: '', overdue: '', consolidation_id: '', shipment_id: '' });
    expect(exceptionsParams({ status: 'RESOLVED' })).toMatchObject({ status: 'RESOLVED', open: '' });
    expect(exceptionsParams({ status: 'ALL' })).toMatchObject({ status: '', open: '' });
    expect(exceptionsParams({ kind: 'OFFLOAD', severity: 'HIGH', role: 'docs', mine: '1', overdue: '1', consolidation: ' C-1 ', shipment: 'SH-1' }))
      .toEqual({ kind: 'OFFLOAD', status: '', open: 'true', severity: 'HIGH', role: 'docs', mine: 'true', assignee: '', overdue: 'true', consolidation_id: 'C-1', shipment_id: 'SH-1' });
  });
  it('asks for another person’s cases or one’s own, never both; sorts the worst first and the cases without a limit last', () => {
    expect(exceptionsParams({ assignee: ' mia ' })).toMatchObject({ assignee: 'mia', mine: '' });
    expect(exceptionsParams({ assignee: 'mia', mine: '1' })).toMatchObject({ assignee: '', mine: 'true' });
    expect(['LOW', 'HIGH', '', 'MEDIUM'].sort((a, b) => severityRank(a) - severityRank(b))).toEqual(['HIGH', 'MEDIUM', 'LOW', '']);
    expect([undefined, '2026-12-25T00:00:00Z', null, '2026-12-24T00:00:00Z'].map(dueRank).sort()).toEqual(['2026-12-24T00:00:00Z', '2026-12-25T00:00:00Z', '9999', '9999']);
  });
  it('exports in the header’s order, its why in Chinese beside EVT’s words', () => {
    const cells = exceptionsCSVCells({ case_id: 'K-1', kind: 'OFFLOAD', severity: 'HIGH', status: 'PENDING', subject_kind: 'CONSOLIDATION', subject_id: 'C-1', consolidation_id: 'C-1', role: 'ops', assignee: '',
      opened_at: 'O', due_at: null, overdue: true, why: '2 pieces offloaded' });
    expect(cells).toHaveLength(exceptionsCSVHeader.length);
    expect(Object.fromEntries(exceptionsCSVHeader.map((h, i) => [h, cells[i]]))).toMatchObject({ 案号: 'K-1', 主体: 'CONSOLIDATION C-1', 岗位: 'ops', 期限: '', 逾期: '是', 原因: 'C-1：甩货：改配或通知客户', 原文: '2 pieces offloaded' });
  });
  it('links a case’s subject to its page', () => {
    expect(subjectHref('SHIPMENT', 'SH-1')).toEqual({ to: '/shipments/$id', params: { id: 'SH-1' } });
    expect(subjectHref('CONSOLIDATION', 'C-1')).toEqual({ to: '/consolidations/$id', params: { id: 'C-1' } });
    expect(subjectHref('SHIPMENT', '')).toBeNull();
  });
  it('says a case in Chinese with its shipment, and takes an open one past its limit as overdue', () => {
    expect(caseWhy({ kind: 'EVIDENCE_CONFLICT', subject_kind: 'SHIPMENT', subject_id: 'SH-1' })).toBe('SH-1：证据相互矛盾：核实后更正');
    const now = '2026-12-24T10:00:00Z';
    expect(pastDue({ status: 'PENDING', due_at: '2026-12-24T09:59:59Z' }, now)).toBe(true);
    expect(pastDue({ status: 'IN_PROGRESS', due_passed: true }, now)).toBe(true);
    expect(pastDue({ status: 'PENDING', due_at: '2026-12-24T10:00:01Z' }, now)).toBe(false);
    expect(pastDue({ status: 'PENDING', due_at: null }, now)).toBe(false);
    expect(pastDue({ status: 'RESOLVED', due_at: '2026-12-24T09:00:00Z', due_passed: true }, now)).toBe(false);
  });
});

describe('what may be done to a case (十九 5, 9)', () => {
  it('follows its status, its holder and its kind', () => {
    expect(caseSteps({ status: 'PENDING', kind: 'OFFLOAD', assignee: '' }, 'ops-1')).toEqual({ take: true, assign: true, note: true, cancel: true, fromAnother: false });
    expect(caseSteps({ status: 'IN_PROGRESS', kind: 'OFFLOAD', assignee: 'ops-1' }, 'ops-1')).toMatchObject({ take: false, assign: true, fromAnother: false });
    expect(caseSteps({ status: 'IN_PROGRESS', kind: 'OFFLOAD', assignee: 'ops-2' }, 'ops-1')).toMatchObject({ take: true, fromAnother: true });
    expect(caseSteps({ status: 'PENDING', kind: 'COST_DISPUTE' }, 'fin-1')).toMatchObject({ take: true, note: true, cancel: false }); // only FIN ends it
    for (const status of ['RESOLVED', 'CANCELLED']) expect(caseSteps({ status, kind: 'OFFLOAD' }, 'ops-1')).toMatchObject({ take: false, assign: false, note: false, cancel: false });
  });
  it('and the person’s permission: on every case, or on the cases of their role alone', () => {
    const by = (...permissions: string[]) => (p: string) => can({ permissions, namedActions: [] }, p);
    const ops = by('evt:*');
    const docs = by('evt:Read', 'evt:TakeCaseOfDocs', 'evt:CancelCaseOfDocs');
    const finance = by('evt:Read', 'evt:TakeCaseOfFinance');
    expect([mayDo(ops, 'TakeCase', 'ops'), mayDo(ops, 'CancelCase', 'docs')]).toEqual([true, true]);
    expect([mayDo(docs, 'TakeCase', 'docs'), mayDo(docs, 'TakeCase', 'ops'), mayDo(docs, 'TakeCase', undefined)]).toEqual([true, false, false]);
    expect([mayDo(finance, 'TakeCase', 'finance'), mayDo(finance, 'CancelCase', 'finance')]).toEqual([true, false]);
    expect(mayDo(by('evt:Read'), 'NoteCase', 'ops')).toBe(false);
  });
  it('a take from another holder and an assignment say why; an assignment goes to another than the holder', () => {
    expect(takeBody(false, '')).toEqual({});
    expect(takeBody(false, ' 我来跟 ')).toEqual({ reason: '我来跟' });
    expect(takeBody(true, '')).toMatch(/原因/);
    expect(takeBody(true, '他今天休息了')).toEqual({ reason: '他今天休息了' });
    expect(assignBody('ops-1', id(''), '换班交接')).toMatch(/转交给/);
    expect(assignBody('ops-1', id('ops-1 '), '换班交接')).toBe('这个案现在就由这个人处理');
    expect(assignBody('ops-1', id('ops-2'), '')).toMatch(/原因/);
    expect(assignBody('', id(' ops-2 '), ' 换班交接 ')).toEqual({ assignee: 'ops-2', reason: '换班交接' });
    // a name that two have, or nobody has, is not sent as an id (V2.199's review, M2)
    keepPeople([{ actor_id: 'u-1', name: '王伟' }, { actor_id: 'u-2', name: '王伟' }, { actor_id: 'u-3', name: '李朵' }]);
    expect([assignBody('', { text: '王伟', asID: false }, '换班交接'), assignBody('', { text: '李', asID: true }, '换班交接'), assignBody('', { text: 'ops-2', asID: false }, '换班交接'), assignBody('u-3', { text: '李朵', asID: false }, '换班交接'), assignBody('', { text: '李朵', asID: false }, '换班交接')])
      .toEqual([zhCN.people.shared('王伟', 2), zhCN.people.nobody('李'), zhCN.people.sayID('ops-2'), '这个案现在就由这个人处理', { assignee: 'u-3', reason: '换班交接' }]);
    keepPeople([]);
  });
  it('every change is made at the revision read', () => {
    for (const c of ['take', 'assign', 'notes', 'cancel']) expect(commandSpec('POST', `/v1/exception-cases/K-1/${c}`)?.ifMatch, c).toBe(true);
    expect(commandSpec('POST', '/v1/shipments/SH-1/date-answers')?.ifMatch).toBe(true);
  });
});

describe('the customer’s date answer and the pieces offloaded (十九 6, 7)', () => {
  it('answers the link FUL names, with its evidence', () => {
    expect(dateAnswerBody({ link_no: 2 }, { answer: 'ACCEPTED', evidence: ' 邮件 12-24 ' })).toEqual({ answer: 'ACCEPTED', evidence_ref: '邮件 12-24', link_no: 2 });
    expect(dateAnswerBody({ link_no: 2 }, { answer: 'REFUSED', evidence: '' })).toMatch(/编号或说明/);
  });
  it('an answer read again: the same link at its new revision, another link to be asked about afresh, or nothing to answer (十九之三 M1)', () => {
    const held = { shipment_id: 'SH-3', link_no: 1, revision: 4, departure: '2027-01-01T02:00:00Z' };
    const others = { shipment_id: 'SH-1', link_no: 1, revision: 9 };
    expect(answerNow(held, [others, { ...held, revision: 5 }])).toEqual({ still: 'same', change: { ...held, revision: 5 } });
    const moved = { ...held, link_no: 2, revision: 6, departure: '2027-01-02T02:00:00Z' };
    expect(answerNow(held, [others, moved])).toEqual({ still: 'relinked', change: moved });
    expect(answerNow(held, [others])).toEqual({ still: 'gone' });
  });
  it('says nothing is left to answer only after looking beyond the consolidation’s list, and never on a failed or cut one (十九之三 N1)', async () => {
    const held = { shipment_id: 'SH-3', link_no: 1, revision: 4, consolidation_id: 'C-1' };
    const moved = { ...held, link_no: 2, revision: 7, consolidation_id: 'C-2' };
    const read = (own: object[], all: object[]) => (everywhere: boolean) => Promise.resolve(everywhere ? all : own);
    expect(await readAnswer(held, read([], [moved]), true)).toEqual({ still: 'relinked', change: moved });
    expect(await readAnswer(held, read([], []), true)).toEqual({ still: 'gone' });
    expect(await readAnswer(held, read([{ ...held, revision: 5 }], []), true)).toMatchObject({ still: 'same' });
    expect(await readAnswer(held, read([], Array.from({ length: 200 }, (_, i) => ({ shipment_id: `A-${i}` }))), true)).toBeNull();
    expect(await readAnswer(held, () => Promise.reject(new Error('down')), false)).toBeNull();
  });
  it('shows first the pieces still waiting, not every piece ever offloaded (十九之三 M2)', () => {
    const o = { shipment_id: 'SH-1', pieces: 1, planned_packs: 6, departed_packs: 5, offloaded_packs: 2 };
    const figures = offloadedColumns.map((c) => [c.header, (c as unknown as { accessorFn: (r: typeof o) => unknown }).accessorFn(o)]);
    expect(figures.slice(2, 6)).toEqual([['待走', 1], ['累计被拉下', 2], ['已走', 5], ['计划', 6]]);
  });
  it('names each flight with what left on it and what it offloaded', () => {
    expect(flightsText([{ transport: 'MU587/02DEC', departed: 8, offloaded: 2 }, { transport: 'MU589/03DEC' }])).toBe('MU587/02DEC 走 8 件、拉下 2 件、MU589/03DEC 走 0 件、拉下 0 件');
    expect(flightsText(undefined)).toBe('');
  });
});

describe('where a case opens (十九 8)', () => {
  it('its to-do opens the case’s page, not its matter’s; every other to-do its own where', () => {
    const where = 'GET /v1/shipments/SH-1/milestones';
    expect(destinationOf(handledAt({ module: 'EVT', subject: 'K-1', where } as never))).toMatchObject({ kind: 'screen', href: '/exception-cases/K-1' });
    expect(destinationOf(handledAt({ module: 'BOOK', subject: 'BK-1', where: 'GET /v1/bookings/BK-1' } as never))).toMatchObject({ kind: 'screen', href: '/bookings/BK-1' });
    expect(handledAt({ module: 'EVT', where } as never)).toBe(where);
  });
  it('the lists open the exceptions desk', () => {
    for (const p of ['exception-cases', 'exception-case-summaries', 'date-changes-awaiting-customer', 'pieces-awaiting-flight'])
      expect(destinationOf(`GET /v1/${p}?consolidation_id=C-1`), p).toMatchObject({ kind: 'screen', href: '/exceptions' });
  });
  it('a date answer is handled on the desk, a capacity change on its consolidation’s 异常与审计 (十九之三 M3)', () => {
    expect(destinationOf('POST /v1/shipments/SH-3/date-answers')).toMatchObject({ kind: 'screen', href: '/exceptions?shipment=SH-3' });
    expect(destinationOf('GET /v1/consolidations/C-2/workbench')).toMatchObject({ kind: 'screen', href: '/consolidations/C-2?tab=audit' });
    expect(destinationOf('GET /v1/consolidations/C-2')).toMatchObject({ kind: 'screen', href: '/consolidations/C-2' });
  });
  it('a consolidation shows its cases and its houses’ own, each once', () => {
    const toDos = [
      { module: 'EVT', subject: 'K-1', kind: 'OFFLOAD', consolidation_id: 'C-1' },
      { module: 'EVT', subject: 'K-2', kind: 'EVIDENCE_CONFLICT', shipment_id: 'SH-1', status: 'PENDING', due_passed: true },
      { module: 'PHY', subject: 'X-1', kind: 'SHORT', consolidation_id: 'C-1' },
    ];
    const rows = consolidationCases([{ case_id: 'K-1', kind: 'OFFLOAD', status: 'PENDING' }], toDos as never);
    expect(rows.map((r) => r.case_id)).toEqual(['K-1', 'K-2']);
    expect(rows[1]).toMatchObject({ subject_kind: 'SHIPMENT', subject_id: 'SH-1', overdue: true });
  });
});
