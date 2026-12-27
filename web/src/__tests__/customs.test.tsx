import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { configureApi } from '../api/http';
import { onStayed } from '../shell/tabs';
import { zhCN } from '../i18n/zh-CN';
import { changedField, customsSays, declarationFields, lineFields, stoppingSays } from '../i18n/customs';
import { detailOf } from '../api/problem';
import { forgetUnresolved } from '../components/CommandDialog';
import { CustomsCasesPage, casesCSVCells, casesCSVHeader, casesParams, listedNow, openBody, openingOf, waiting, type OrderSays } from '../pages/customs/cases';
import { CasePage, caseSteps } from '../pages/customs/case';
import { needsSecond, receiptBody, receiptSteps, sourcesFor, type ReceiptForm } from '../pages/customs/receipts';
import { DeclarationPage, changeText, dataOf, declarationSteps, formOf, headerOrder, lineKeys, scaledDecimal, sumsOf, type DeclarationForm, type LineForm } from '../pages/customs/declaration';
import { CapabilitiesPage, capabilityBody, type ListedForm } from '../pages/customs/capabilities';
import { deadlineCell, deadlineState, draftSays, manifestsCSVCells, manifestsCSVHeader, manifestsParams } from '../pages/customs/manifests';
import { HouseManifestPage, filedBefore, handOverBody, manifestSteps, needsChange, partyText, versionDiffers } from '../pages/customs/manifest';
import { releasesCSVCells, releasesCSVHeader, releasesParams, stopping } from '../pages/customs/releases';
import { CargoReleasePage, OpenReleaseDialog, authorizeBody, inForce, originalsOut, releaseSteps, releaseToText, reportBody, sendingOutcomes, unreported } from '../pages/customs/release';
import { liveCase, portions, releasesShown } from '../pages/customs/shipment';
import { evidenceBody, isSet, noEvidence, outcomeBody, outcomesFor, type EvidenceForm } from '../pages/customs/shared';

// 验收标准_阶段11_界面.md 二十三 18: the lists' parameters and exports, what a case takes from its orders, a declaration's rows,
// sources and sums, a manifest's versions and time limit, a release's steps, the bodies of the commands, whose button the
// second person's check is, and the revision a dialog sends.

let params: Record<string, string> = { id: 'X' };
let search: Record<string, unknown> = {};
const went = vi.fn();
type Leaving = { shouldBlockFn: (x: { current: { pathname: string }; next: { pathname: string }; action: string }) => boolean; enableBeforeUnload: () => boolean };
let leaving: Leaving;
let held: { status: string; proceed?: () => void; reset?: () => void };
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => went, useParams: () => params, useSearch: () => search,
  useBlocker: (o: Leaving) => { leaving = o; return held; },
  Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

const c = zhCN.customs;
const name = (field: string, value?: string | null) => (value ? `${field}=${value}` : '');
const sha = 'a'.repeat(64);
const file: EvidenceForm = { file: { storage_id: `EV-${'0'.repeat(32)}`, sha256: sha } as EvidenceForm['file'], ref: '' };

describe('the lists (6, 12, 14)', () => {
  it('ask CUS and DOC as the filters say', () => {
    expect(casesParams({ show: 'CHECK', filer: 'BROKER' }, 'LE')).toEqual({ status: '', filer: 'BROKER', broker_party_id: '', legal_entity_id: 'LE', awaiting_check: 'true', held: '', not_released: '' });
    expect(casesParams({ show: 'HELD' }, '')).toMatchObject({ awaiting_check: '', held: 'true', not_released: '' });
    expect(casesParams({ show: 'NOT_RELEASED' }, '')).toMatchObject({ held: '', not_released: 'true' });
    expect(manifestsParams({ show: 'UPDATE', filing: 'FILED', master: ' 781-1 ' }, 'LE')).toEqual({ filing_status: 'FILED', needs_update: 'true', master_number: '781-1', legal_entity_id: 'LE' });
    expect(manifestsParams({ show: 'RETURNED', filing: 'FILED' }, '')).toMatchObject({ filing_status: 'RETURNED', needs_update: '' });
    expect(releasesParams({ phase: 'BLOCKED', agent: 'A' }, 'LE')).toEqual({ phase: 'BLOCKED', agent_party_id: 'A', legal_entity_id: 'LE' });
  });
  it('export with the header in the cells’ order, an unset time empty', () => {
    const at = '2026-12-25T00:00:00Z';
    const unset = '0001-01-01T00:00:00Z';
    const cases = casesCSVCells({ case_id: 'CC', shipment_id: 'SH', status: 'OPEN', held: true, release_status: 'NONE', filer: 'BROKER', level: 'L1', broker_party_id: 'B', exporter_party_id: 'E', receipts_to_check: 2, legal_entity_id: 'LE', opened_at: at }, name);
    expect(cases).toHaveLength(casesCSVHeader.length);
    expect(cases[casesCSVHeader.indexOf(c.cases.cols.broker)]).toBe('B');
    expect(cases[casesCSVHeader.indexOf(c.cases.cols.receipts)]).toBe(2);
    const manifests = manifestsCSVCells({ manifest_id: 'M', house_number: 'H', master_number: 'MA', shipment_id: 'SH', filing_status: 'FILED', deadline_at: unset, version: 3, level: 'L1', legal_entity_id: 'LE', created_at: at }, name);
    expect(manifests).toHaveLength(manifestsCSVHeader.length);
    expect(manifests[manifestsCSVHeader.indexOf(c.manifests.cols.deadline)]).toBe('');
    expect(manifests[manifestsCSVHeader.indexOf(c.manifests.cols.version)]).toBe(3);
    const releases = releasesCSVCells({ case_id: 'RL', document_id: 'D', document_number: 'H', phase: 'BLOCKED', conditions: [{ condition: 'CUSTOMS', result: 'FAILED' }, { condition: 'SCREENING', result: 'NOT_ENABLED' }], agent_party_id: 'A', valid_until: unset, reported_at: unset, opened_at: at }, name);
    expect(releases).toHaveLength(releasesCSVHeader.length);
    expect(releases[releasesCSVHeader.indexOf(c.releases.cols.until)]).toBe('');
    expect(releases[releasesCSVHeader.indexOf(c.releases.cols.conditions)]).toBe('doc.cargo_release.condition=CUSTOMS：doc.cargo_release.result=FAILED');
  });
  it('say what waits: receipts to check apart from numbers that differ, a draft that lacks or is ready, a time limit near or past', () => {
    // CUS counts them apart: nothing is taken off (the review of V2.192, M2)
    expect(waiting({ receipts_to_check: 3, receipts_not_matched: 1 })).toEqual([c.cases.toCheck(3), c.cases.notMatched(1)]);
    expect(waiting({ receipts_to_check: 1, receipts_not_matched: 1 })).toEqual([c.cases.toCheck(1), c.cases.notMatched(1)]);
    expect(waiting({})).toEqual([]);
    expect(draftSays({ needs_update: true, problems: 2, purpose: 'FILE' })).toEqual([c.manifests.lacks(2)]);
    expect(draftSays({ needs_update: true, problems: 0, purpose: 'FILE' })).toEqual([c.manifests.ready]);
    expect(draftSays({ needs_update: true, problems: 0, purpose: 'DELETE' })).toEqual([c.manifests.deleting]);
    expect(draftSays({ needs_update: false, problems: 2 })).toEqual([]);
    expect(draftSays({ level: 'L0', status: 'OPEN', needs_update: true, problems: 2 })).toEqual([c.manifests.othersFile]);
    expect(draftSays({ level: 'L0', status: 'ENDED', needs_update: false })).toEqual([]);
    const now = new Date('2026-12-25T00:00:00Z');
    const row = { deadline_at: '2026-12-25T10:00:00Z', to_hand_over: true, status: 'OPEN' };
    expect(deadlineState(row, now)).toBe('soon');
    expect(deadlineState({ ...row, deadline_at: '2026-12-24T10:00:00Z' }, now)).toBe('past');
    expect(deadlineState({ ...row, deadline_at: '2026-12-27T10:00:00Z' }, now)).toBe('');
    // by CUS's word alone: a filed one with a change prepared is still to be handed over (N5)
    expect(deadlineState({ ...row, filing_status: 'FILED', needs_update: false, deadline_at: '2026-12-24T10:00:00Z' } as typeof row, now)).toBe('past');
    expect(deadlineState({ ...row, to_hand_over: false, deadline_at: '2026-12-24T10:00:00Z' }, now)).toBe('');
    expect(deadlineState({ ...row, status: 'ENDED', deadline_at: '2026-12-24T10:00:00Z' }, now)).toBe('');
    expect(isSet('0001-01-01T00:00:00Z')).toBe(false);
    // V2.201: no limit says why, in the list and its file; one not known passes with the latest it can be
    const at = new Date('2026-12-26T00:00:00Z');
    const none = { status: 'OPEN', to_hand_over: true, no_deadline: 'NO_CY_CUT_OFF', no_deadline_bookings: ['BK-1', 'BK-2'], deadline_no_later_than: '2026-12-25T00:00:00Z' };
    expect(deadlineState(none, at)).toBe('past');
    expect(deadlineState({ ...none, deadline_no_later_than: '2026-12-26T10:00:00Z' }, at)).toBe('');
    expect(deadlineCell(none)).toBe('时限未知：订舱 BK-1、BK-2 没有截重箱时间');
    expect(deadlineCell({ no_deadline: 'AIR_LIMIT_NOT_SET' })).toBe('没有设时限');
    expect(deadlineCell({ no_deadline: 'SOMETHING_NEW' })).toBe(c.manifests.noDeadline);
    expect([deadlineCell({}), deadlineCell({ deadline_at: '2026-12-25T00:00:00Z' })]).toEqual(['', '2026-12-25T00:00:00Z']);
  });
  it('take the shipments a hundred at a time, and the case that counts', () => {
    expect(portions(Array.from({ length: 201 }, (_, i) => String(i))).map((x) => x.length)).toEqual([100, 100, 1]);
    expect(portions([])).toEqual([]);
    expect(liveCase([{ case_id: 'A', status: 'CANCELLED' }, { case_id: 'B', status: 'OPEN' }])?.case_id).toBe('B');
    expect(liveCase([{ case_id: 'A', status: 'CANCELLED' }])).toBeUndefined();
    // a shipment of two house documents has two release cases: each still open is shown
    const shown = (...phases: string[]) => releasesShown(phases.map((phase, i) => ({ case_id: `R${i}`, phase }))).map((x) => x.case_id);
    expect(shown('CLOSED', 'READY', 'BLOCKED')).toEqual(['R1', 'R2']);
    expect(shown('CLOSED')).toEqual(['R0']);
    expect(shown()).toEqual([]);
  });
});

describe('opening a case (7)', () => {
  const order = (o: Partial<OrderSays>): OrderSays => ({ order: 'O-1', arrangement: 'BROKER', broker: 'B', shipper: 'S', ...o });
  const form = { id: 'CC', shipment: 'SH', filer: '', broker: '', exporter: '' };
  it('takes what the orders agree on, and stops where they disagree or need none', () => {
    expect(openingOf([order({}), order({ order: 'O-2' })])).toEqual({ arrangement: 'BROKER', broker: 'B', exporter: 'S', exporters: ['S'] });
    expect(openingOf([order({}), order({ order: 'O-2', arrangement: 'EXPORTER', broker: '' })]).stop).toContain('O-2 EXPORTER');
    expect(openingOf([order({}), order({ order: 'O-2', broker: 'B2' })]).stop).toContain('O-2 B2');
    expect(openingOf([order({ arrangement: 'NONE', broker: '' })]).stop).toBe(c.cases.noNeed('O-1'));
    // shippers may differ: the exporter is chosen
    expect(openingOf([order({}), order({ shipper: 'S2' })])).toMatchObject({ exporter: '', exporters: ['S', 'S2'] });
  });
  it('asks for what the orders do not say, and sends no broker for a case the exporter files', () => {
    const silent = openingOf([order({ arrangement: '', broker: '' })]);
    expect(openBody(form, silent)).toBe(zhCN.command.required(c.cases.cols.filer));
    expect(openBody({ ...form, filer: 'BROKER' }, silent)).toBe(zhCN.command.required(c.cases.chooseBroker));
    expect(openBody({ ...form, filer: 'EXPORTER', broker: 'B' }, silent)).toEqual({ case_id: 'CC', shipment_id: 'SH', filer: 'EXPORTER', exporter_party_id: 'S' });
    expect(openBody(form, openingOf([order({})]))).toEqual({ case_id: 'CC', shipment_id: 'SH', filer: 'BROKER', broker_party_id: 'B', exporter_party_id: 'S' });
  });
  it('offers the brokers listed and in force of an L1 capability only', () => {
    expect(listedNow({ level_in_force: 'L1', brokers: [{ party_id: 'A', in_force: true }, { party_id: 'B', in_force: false }] })).toEqual(['A']);
    expect(listedNow({ level_in_force: 'L0', brokers: [{ party_id: 'A', in_force: true }] })).toEqual([]);
  });
  it('offers a case’s steps by its state', () => {
    expect(caseSteps({ status: 'OPEN', filer: 'BROKER' }, false, 0)).toEqual({ entrust: true, document: true, draft: false, cancel: true });
    expect(caseSteps({ status: 'IN_PROGRESS', filer: 'BROKER' }, true, 0)).toMatchObject({ draft: true, cancel: false });
    expect(caseSteps({ status: 'IN_PROGRESS', filer: 'EXPORTER' }, false, 1)).toMatchObject({ entrust: false, draft: false, cancel: false });
    expect(caseSteps({ status: 'CANCELLED', filer: 'BROKER' }, false, 0)).toEqual({ entrust: false, document: false, draft: false, cancel: false });
  });
});

describe('a declaration (9)', () => {
  const blank = Object.fromEntries(lineKeys.map((k) => [k, ''])) as LineForm;
  const version = {
    header: { net_kg: { value: '9.5', source: 'OPERATOR' }, currency: { value: 'USD', source: 'OPERATOR' }, total_amount: { value: '100.10', source: 'OPERATOR' }, package_type: { value: 'CT', source: 'DOC' }, transaction_mode: { value: 'FOB', source: 'OPERATOR' }, packs: { value: '3', source: 'DOC' }, gross_kg: { value: '10.005', source: 'DOC' } },
    lines: [{ line_no: 1, hs_code: '8471300000', packs: 1, gross_kg: '5.002', net_kg: '4.5', total: '50.05', currency: 'USD', unit_price: '1.2345' }, { line_no: 2, packs: 2, gross_kg: '5.003', net_kg: '5', total: '50.05', currency: 'USD' }],
  };
  it('edits only what the operator wrote: a value read elsewhere stays the source’s', () => {
    const f = formOf(version);
    expect(f.header).toMatchObject({ net_kg: '9.5', transaction_mode: 'FOB', package_type: '' });
    expect(f.lines[0]).toMatchObject({ hs_code: '8471300000', packs: '1', unit_price: '1.2345' });
  });
  it('sends the header’s currency on every line, codes in capitals, numbered anew, and nothing left empty', () => {
    const f = formOf(version);
    const data = dataOf({ header: { ...f.header, trade_country: ' us ' }, lines: [f.lines[1]!, { ...f.lines[0]!, origin: 'cn' }] }) as { lines: Record<string, unknown>[]; trade_country: string };
    expect(data.trade_country).toBe('US');
    expect('package_type' in data).toBe(false);
    expect(data.lines.map((l) => [l.line_no, l.packs, l.currency])).toEqual([[1, 2, 'USD'], [2, 1, 'USD']]);
    expect(data.lines[1]).toMatchObject({ origin: 'CN', unit_price: '1.2345' });
    expect(dataOf({ ...f, lines: [{ ...blank, packs: '1.5' }] })).toBe('第 1 行：件数写整数');
    // a draft may be kept unfinished
    expect(dataOf({ ...f, lines: [blank] })).toMatchObject({ lines: [{ line_no: 1, packs: 0 }] });
  });
  it('sums exactly: three decimals of weight, two of money, no floating point', () => {
    expect(scaledDecimal('10.005', 3)).toBe(10005n);
    expect(scaledDecimal('0.1', 2)).toBe(10n);
    for (const bad of ['', '1.0001', '-1', 'x', '1,000']) expect(scaledDecimal(bad, 3), bad).toBeNull();
    const f = formOf(version);
    expect(sumsOf(f, version.header).map((s) => [s.sum, s.header, s.even])).toEqual([['3', '3', true], ['10.005', '10.005', true], ['9.5', '9.5', true], ['100.1', '100.10', true]]);
    const off: DeclarationForm = { ...f, lines: [{ ...f.lines[0]!, total: '' }, { ...f.lines[1]!, packs: '3' }] };
    expect(sumsOf(off, version.header).map((s) => [s.sum, s.even])).toEqual([['4', false], ['10.005', true], ['9.5', true], [null, false]]);
  });
  it('offers its steps by the latest version and the hand-overs', () => {
    const v = (version: number, status: string) => ({ version, status });
    expect(declarationSteps({ versions: [v(1, 'DRAFT')], hand_overs: [] })).toMatchObject({ draft: true, edit: true, prepare: true, handOver: false });
    expect(declarationSteps({ versions: [v(1, 'PREPARED')], hand_overs: [] })).toMatchObject({ edit: true, prepare: false, handOver: true });
    for (const status of ['SENT', 'ACKNOWLEDGED', 'UNKNOWN']) expect(declarationSteps({ versions: [v(1, 'PREPARED')], hand_overs: [{ version: 1, status }] }), status).toMatchObject({ edit: false, handOver: false, live: true });
    expect(declarationSteps({ versions: [v(1, 'PREPARED')], hand_overs: [{ version: 1, status: 'RETURNED' }] })).toMatchObject({ edit: true, handOver: false, returned: true });
    expect(declarationSteps({ versions: [v(1, 'PREPARED')], hand_overs: [{ version: 1, status: 'BLOCKED' }] })).toMatchObject({ handOver: true });
  });
  it('names every value of the header and the lines, and a change by its field', () => {
    for (const k of headerOrder) expect(declarationFields[k], k).toBeTruthy();
    for (const k of lineKeys) expect(lineFields[k], k).toBeTruthy();
    expect(changedField('header.net_kg.value')).toBe(declarationFields.net_kg);
    expect(changedField('line.2.hs_code')).toBe(`第 2 行 ${lineFields.hs_code}`);
  });
  it('names a changed code in Chinese, and leaves what customs reads as it is', () => {
    const name = (f: string, v?: string | null) => `${f}:${v}`;
    expect(changeText('header.transport_mode.value', 'AIR', name)).toBe('transport.mode:AIR');
    expect(changeText('header.marks.source', 'DEFAULT', name)).toBe('cus.value.source:DEFAULT');
    expect(changeText('header.marks.value', 'N/M', name)).toBe('N/M');
    expect(changeText('header.marks.value', undefined, name)).toBe('');
  });
});

describe('hand-overs, receipts and evidence (9, 10, 13)', () => {
  it('take the outcomes of their state, and only a receipt’s own once customs answered', () => {
    expect(outcomesFor('SENT')).toEqual(['ACKNOWLEDGED', 'FAILED', 'UNKNOWN']);
    expect(outcomesFor('UNKNOWN')).toEqual(['ACKNOWLEDGED', 'FAILED', 'NOT_RECEIVED']);
    for (const s of ['SENT', 'UNKNOWN']) expect(outcomesFor(s, true), s).toEqual(['ACKNOWLEDGED']);
    for (const s of ['ACKNOWLEDGED', 'FAILED', 'BLOCKED', 'RETURNED']) expect(outcomesFor(s)).toEqual([]);
    expect(outcomeBody('ACKNOWLEDGED', noEvidence, '')).toBe(c.evidence.neededOr);
    expect(outcomeBody('FAILED', { ...noEvidence, ref: 'mail 1' }, 'x')).toEqual(expect.any(String));
    expect(outcomeBody('FAILED', { ...noEvidence, ref: ' mail 1 ' }, '退信了，没有送到')).toEqual({ outcome: 'FAILED', evidence_ref: 'mail 1', reason: '退信了，没有送到' });
    expect(outcomeBody('UNKNOWN', noEvidence, '')).toEqual({ outcome: 'UNKNOWN' });
  });
  it('evidence is the file with its digest, or words where the command takes them', () => {
    expect(evidenceBody(file, 'file')).toEqual({ evidence_ref: file.file!.storage_id, evidence_sha256: sha });
    expect(evidenceBody({ file: null, ref: 'x' }, 'file')).toBe(c.evidence.needed);
    expect(evidenceBody(noEvidence, 'optional')).toEqual({});
  });
  const f: ReceiptForm = { id: 'CR', handOver: 'HO', kind: 'RELEASED', source: 'BROKER', message: 'M-1', customsAt: '2026-12-25T10:00', unified: '', declaration: '', bill: ' H-1 ', reason: '', evidence: file };
  it('record what customs answered, with what each kind and source needs', () => {
    expect(receiptBody(f, { about: 'case', l0: false })).toEqual({ receipt_id: 'CR', kind: 'RELEASED', source: 'BROKER', message_id: 'M-1', customs_at: '2026-12-25T02:00:00.000Z', submission_id: 'HO', bill_no: 'H-1', evidence_ref: file.file!.storage_id, evidence_sha256: sha });
    expect(receiptBody({ ...f, kind: 'ACCEPTED' }, { about: 'case', l0: false })).toBe(zhCN.command.required(c.receipts.fields.declaration));
    expect(receiptBody({ ...f, kind: 'ACCEPTED', declaration: '123' }, { about: 'case', l0: false })).toBe(c.receipts.declarationWrong);
    expect(receiptBody({ ...f, kind: 'REJECTED' }, { about: 'case', l0: false })).toBe(zhCN.command.required(c.receipts.fields.reason));
    expect(receiptBody({ ...f, bill: '' }, { about: 'case', l0: false })).toBe(zhCN.command.required(c.receipts.fields.bill));
    expect(receiptBody({ ...f, evidence: noEvidence }, { about: 'case', l0: false })).toBe(c.evidence.needed);
    // the exporter's own case has no hand-over; a customer's word needs no file
    expect(receiptBody({ ...f, source: 'CUSTOMER', bill: '', evidence: noEvidence }, { about: 'case', l0: true })).toEqual({ receipt_id: 'CR', kind: 'RELEASED', source: 'CUSTOMER', message_id: 'M-1', customs_at: '2026-12-25T02:00:00.000Z' });
    // customs' own document of it says of which declaration it is, whatever it says
    expect(receiptBody({ ...f, source: 'OFFICIAL_UPLOAD', bill: '' }, { about: 'case', l0: true })).toBe(zhCN.command.required(c.receipts.fields.declaration));
    expect(receiptBody({ ...f, source: 'OFFICIAL_UPLOAD', bill: '', declaration: '220120261000012345' }, { about: 'case', l0: true })).toMatchObject({ declaration_no: '220120261000012345' });
    expect(receiptBody({ ...f, kind: 'ACCEPTED', source: 'TRANSMITTER' }, { about: 'manifest', l0: false })).toMatchObject({ house_number: 'H-1', submission_id: 'HO' });
    expect(sourcesFor('case', true)).toEqual(['OFFICIAL_UPLOAD', 'CUSTOMER']);
    expect(sourcesFor('manifest', true)).not.toContain('CUSTOMER');
  });
  it('are checked by another person where CUS asks for one; a receipt that returned a hand-over is not disputed', () => {
    expect([needsSecond('case', 'RELEASED', 'BROKER'), needsSecond('case', 'ACCEPTED', 'BROKER'), needsSecond('case', 'ACCEPTED', 'OFFICIAL_UPLOAD'), needsSecond('manifest', 'ACCEPTED', 'TRANSMITTER')]).toEqual([true, false, true, false]);
    const of = { about: 'case' as const, returnedBy: ['CR-9'], closed: false };
    const x = { receipt_id: 'CR-1', kind: 'RELEASED', source: 'BROKER', status: 'PENDING', recorded_by: 'me' };
    expect(receiptSteps(x, of, 'me')).toMatchObject({ verify: false, mine: true, dispute: true });
    expect(receiptSteps(x, of, 'other')).toMatchObject({ verify: true, mine: false });
    expect(receiptSteps({ ...x, status: 'VERIFIED' }, of, 'other')).toMatchObject({ verify: false, dispute: true });
    expect(receiptSteps({ ...x, receipt_id: 'CR-9', status: 'VERIFIED' }, of, 'other')).toMatchObject({ dispute: false, returned: true });
    expect(receiptSteps(x, { ...of, closed: true }, 'other')).toMatchObject({ verify: false, dispute: false });
    expect(receiptSteps({ ...x, status: 'UNVERIFIABLE' }, of, 'other')).toMatchObject({ verify: false, dispute: false });
  });
});

describe('a filing capability (11)', () => {
  const one: ListedForm = { key: 'L-1', party: 'B', from: '2026-12-25T10:00', until: '', evidence: file };
  it('lists nobody at L0, and at L1 each party once with its validity and evidence', () => {
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L0', [one], '客户自己报关')).toEqual({ legal_entity_id: 'LE', filing_kind: 'EXPORT_DECLARATION', level: 'L0', brokers: [], reason: '客户自己报关' });
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [], '登记报关行')).toBe(c.capabilities.needBroker);
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [one, one], '登记报关行')).toContain('B');
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [{ ...one, until: '2026-12-25T09:00' }], '登记报关行')).toContain(c.cases.untilBefore);
    expect(capabilityBody('LE', 'HOUSE_MANIFEST', 'L1', [one], '登记传输人')).toMatchObject({ brokers: [{ party_id: 'B', valid_from: '2026-12-25T02:00:00.000Z', evidence_ref: file.file!.storage_id, evidence_sha256: sha }] });
  });
  it('keeps a party’s evidence as recorded until it is given anew', () => {
    const kept = { ...one, evidence: noEvidence, kept: { ref: '备案 001' } };
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [kept], '延长有效期')).toMatchObject({ brokers: [{ evidence_ref: '备案 001' }] });
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [{ ...kept, evidence: file }], '延长有效期')).toMatchObject({ brokers: [{ evidence_sha256: sha }] });
  });
  it('keeps a validity to the second it was recorded at until its field is changed', () => {
    const was: ListedForm = { ...one, until: '2027-12-25T10:00', kept: { ref: '备案 001', from: '2026-12-25T02:00:41Z', until: '2027-12-25T02:00:07.5Z' } };
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [was], '换备案凭证')).toMatchObject({ brokers: [{ valid_from: '2026-12-25T02:00:41Z', valid_until: '2027-12-25T02:00:07.5Z' }] });
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [{ ...was, until: '2028-12-25T10:00' }], '延长有效期')).toMatchObject({ brokers: [{ valid_from: '2026-12-25T02:00:41Z', valid_until: '2028-12-25T02:00:00.000Z' }] });
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [{ ...was, until: '' }], '改成长期')).toMatchObject({ brokers: [expect.not.objectContaining({ valid_until: expect.anything() as unknown }) as unknown] });
    // an end in the second it begins, in two forms of the same instant
    expect(capabilityBody('LE', 'EXPORT_DECLARATION', 'L1', [{ ...was, until: '2026-12-25T10:00', kept: { ref: 'x', from: '2026-12-25T02:00:00Z' } }], '登记报关行')).toContain(c.cases.untilBefore);
  });
});

describe('a house manifest (13)', () => {
  const v = (version: number, status: string, purpose = 'FILE') => ({ version, status, purpose });
  const x = { status: 'OPEN', level: 'L1', versions: [v(1, 'PREPARED')], hand_overs: [], receipts: [], deadline_at: '2026-12-25T00:00:00Z' };
  it('offers its steps by its level, version and hand-overs', () => {
    expect(manifestSteps({ ...x, versions: [v(1, 'DRAFT')] })).toEqual({ reconcile: true, prepare: true, handOver: false, pending: false, receipt: true });
    expect(manifestSteps(x)).toMatchObject({ prepare: false, handOver: true });
    expect(manifestSteps({ ...x, hand_overs: [{ submission_id: 'S', version: 1, status: 'SENT' }] })).toMatchObject({ handOver: false, pending: true });
    // an answer that is still to be checked does not count
    expect(manifestSteps({ ...x, hand_overs: [{ submission_id: 'S', version: 1, status: 'SENT' }], receipts: [{ submission_id: 'S', status: 'PENDING' }] })).toMatchObject({ pending: true });
    expect(manifestSteps({ ...x, hand_overs: [{ submission_id: 'S', version: 1, status: 'ACKNOWLEDGED' }], receipts: [{ submission_id: 'S', kind: 'CHANGE_REFUSED', status: 'VERIFIED' }] })).toMatchObject({ handOver: true, pending: false });
    // customs took this version: it is not handed over again, until its next version, or that receipt disputed
    for (const kind of ['ACCEPTED', 'CHANGE_APPROVED']) {
      const taken = { ...x, hand_overs: [{ submission_id: 'S', version: 1, status: 'ACKNOWLEDGED' }], receipts: [{ submission_id: 'S', kind, status: 'VERIFIED' }] };
      expect(manifestSteps(taken), kind).toMatchObject({ handOver: false, pending: false });
      expect(manifestSteps({ ...taken, versions: [v(1, 'PREPARED'), v(2, 'PREPARED')] }), kind).toMatchObject({ handOver: true });
    }
    expect(manifestSteps({ ...x, hand_overs: [{ submission_id: 'S', version: 1, status: 'RETURNED' }] })).toMatchObject({ handOver: false });
    expect(manifestSteps({ ...x, level: 'L0' })).toMatchObject({ prepare: false, handOver: false, receipt: true });
    expect(manifestSteps({ ...x, status: 'ENDED' })).toEqual({ reconcile: false, prepare: false, handOver: false, pending: false, receipt: false });
  });
  it('asks for a change application only for a filing handed over before, past its time limit', () => {
    const late = new Date('2026-12-26T00:00:00Z');
    const handed = { ...x, hand_overs: [{ submission_id: 'S', version: 1, status: 'ACKNOWLEDGED' }] };
    const early = new Date('2026-12-24T00:00:00Z');
    expect([filedBefore(x), filedBefore(handed)]).toEqual([false, true]);
    expect(needsChange(x, late)).toBe('');
    expect(needsChange(handed, late)).toBe('late');
    expect(needsChange(handed, early)).toBe('');
    expect(needsChange({ ...x, hand_overs: [{ submission_id: 'S', version: 1, status: 'FAILED' }] }, late)).toBe('');
    expect(needsChange({ ...handed, deadline_at: '0001-01-01T00:00:00Z' }, late)).toBe('');
    // V2.201: once the goods are declared, before the limit too; a limit not known, once the latest it can be passed
    expect(needsChange({ ...handed, export_declaration: 'DECLARED' }, early)).toBe('declared');
    expect(needsChange({ ...x, export_declaration: 'DECLARED' }, late)).toBe('');
    expect(needsChange({ ...handed, export_declaration: 'WITH_BROKER' }, early)).toBe('');
    const unknown = { ...handed, deadline_at: undefined, no_deadline: 'NO_CY_CUT_OFF', deadline_no_later_than: '2026-12-25T00:00:00Z' };
    expect([needsChange(unknown, early), needsChange(unknown, late)]).toEqual(['', 'latest']);
    const f = { id: 'MH', transmitter: 'T', situation: '', evidence: noEvidence };
    expect(handOverBody({ ...f, transmitter: '' }, false)).toBe(zhCN.command.required(c.manifests.transmitter));
    expect(handOverBody(f, false)).toEqual({ submission_id: 'MH', transmitter_party_id: 'T' });
    expect(handOverBody(f, true)).toBe(zhCN.command.required(c.manifests.situation));
    expect(handOverBody({ ...f, situation: '件数改了' }, true)).toContain(c.evidence.needed);
    expect(handOverBody({ ...f, situation: '件数改了', evidence: file }, true)).toMatchObject({ change: { situation: '件数改了', evidence_sha256: sha } });
  });
  it('shows a party in a line and what changed since the version before', () => {
    expect(partyText({ to_order: 'BANK' })).toBe('凭指示：BANK');
    expect(partyText({ name: 'ACME', country: 'US' })).toBe('ACME、US');
    expect(versionDiffers({ packs: 3, consignee: { name: 'B' } }, { packs: 2, consignee: { name: 'B' } })).toEqual([{ field: '件数', from: '2', to: '3' }]);
  });
});

describe('a cargo release (15)', () => {
  const now = new Date('2026-12-25T00:00:00Z');
  const auth = { no: 1, agent_party_id: 'A', valid_until: '0001-01-01T00:00:00Z', revoked_at: '0001-01-01T00:00:00Z' };
  const base = { case_id: 'RL', status: 'OPEN', phase: 'READY', release_type: 'EXPRESS', checks: [{ no: 1, conditions: [{ condition: 'CREDIT', result: 'PASSED' }] }] };
  it('offers its steps by the phase and what was reported', () => {
    expect(releaseSteps(base, now)).toEqual({ check: true, override: false, authorize: true, revoke: false, report: false, close: true });
    expect(releaseSteps({ ...base, phase: 'BLOCKED', checks: [{ conditions: [{ condition: 'CREDIT', result: 'UNKNOWN' }] }] }, now)).toMatchObject({ override: true, authorize: false });
    expect(releaseSteps({ ...base, phase: 'BLOCKED', checks: [{ conditions: [{ condition: 'CREDIT', result: 'FAILED' }] }] }, now)).toMatchObject({ override: false });
    expect(releaseSteps({ ...base, phase: 'AUTHORIZED', authorizations: [auth] }, now)).toMatchObject({ authorize: false, revoke: true, report: true, close: false });
    // the agent released under it: nothing more to report, and the case can end
    expect(releaseSteps({ ...base, phase: 'AUTHORIZED', authorizations: [auth], reports: [{ kind: 'RELEASED', authorization_no: 1 }] }, now)).toMatchObject({ revoke: true, report: false, close: true });
    expect(releaseSteps({ ...base, phase: 'CLOSED', status: 'CLOSED' }, now)).toEqual({ check: false, override: false, authorize: false, revoke: false, report: false, close: false });
  });
  it('knows an authorization in force, those not reported, and the originals still out', () => {
    expect(inForce({ authorizations: [auth] }, now)?.no).toBe(1);
    expect(inForce({ authorizations: [{ ...auth, valid_until: '2026-12-24T00:00:00Z' }] }, now)).toBeNull();
    expect(inForce({ authorizations: [{ ...auth, revoked_at: '2026-12-24T00:00:00Z' }] }, now)).toBeNull();
    expect(unreported({ authorizations: [auth, { ...auth, no: 2 }], reports: [{ kind: 'RELEASED', authorization_no: 1 }] }).map((a) => a.no)).toEqual([2]);
    expect(originalsOut({ release_type: 'ORIGINALS', original_count: 3, reports: [{ kind: 'ORIGINAL_SURRENDERED', original_serial: 2 }] })).toEqual([1, 3]);
    expect(originalsOut({ release_type: 'EXPRESS', original_count: 3 })).toEqual([]);
    expect(stopping([{ condition: 'CUSTOMS', result: 'PASSED' }, { condition: 'CREDIT', result: 'UNKNOWN' }, { condition: 'SCREENING', result: 'NOT_ENABLED' }]).map((x) => x.condition)).toEqual(['CREDIT']);
    expect([sendingOutcomes('PREPARED'), sendingOutcomes('UNKNOWN'), sendingOutcomes('SENT')]).toEqual([['SENT', 'FAILED', 'UNKNOWN'], ['SENT', 'FAILED'], []]);
  });
  it('authorizes to an agent until a later time, naming a holder only against originals', () => {
    const f = { agent: 'A', channel: 'EMAIL_PDF', releaseTo: '持有人', until: '' };
    expect(authorizeBody({ ...f, agent: '' }, false, now)).toBe(zhCN.command.required(c.releases.agent));
    expect(authorizeBody(f, false, now)).toEqual({ agent_party_id: 'A', channel: 'EMAIL_PDF' });
    expect(authorizeBody(f, true, now)).toEqual({ agent_party_id: 'A', channel: 'EMAIL_PDF', release_to: '持有人' });
    expect(authorizeBody({ ...f, until: '2026-12-25T07:59' }, false, now)).toBe(c.releases.untilPast);
    expect(authorizeBody({ ...f, until: '2026-12-26T08:00' }, false, now)).toMatchObject({ valid_until: '2026-12-26T00:00:00.000Z' });
    expect(releaseToText('the holder of an original bill of version 2')).toBe(c.releases.holderOf(2));
    expect(releaseToText('ACME')).toBe('ACME');
  });
  it('records the agent’s report with its evidence', () => {
    const f = { kind: 'RELEASED', authorization: '1', deliveredTo: 'ACME', serial: '', at: '2026-12-25T10:00', evidence: file };
    const later = new Date('2026-12-26T00:00:00Z');
    expect(reportBody(f, [], later)).toEqual({ kind: 'RELEASED', reported_at: '2026-12-25T02:00:00.000Z', authorization_no: 1, delivered_to: 'ACME', evidence_ref: file.file!.storage_id, evidence_sha256: sha });
    expect(reportBody({ ...f, deliveredTo: '' }, [], later)).toBe(zhCN.command.required(c.releases.deliveredTo));
    // DOC refuses a report dated before its authorization, to the second
    const given = [{ no: 1, at: '2026-12-25T02:00:30Z' }];
    expect(reportBody(f, given, later)).toBe(c.releases.reportedBefore);
    expect(reportBody({ ...f, at: '2026-12-25T10:00:30' }, given, later)).toMatchObject({ reported_at: '2026-12-25T02:00:30.000Z' });
    expect(reportBody({ ...f, at: '' }, given, later)).toBe(zhCN.command.required(c.releases.reportedAt));
    expect(reportBody({ ...f, kind: 'ORIGINAL_SURRENDERED' }, [], later)).toBe(zhCN.command.required(c.releases.serial));
    expect(reportBody({ ...f, kind: 'ORIGINAL_SURRENDERED', serial: '2' }, [], later)).toMatchObject({ original_serial: 2 });
    expect(reportBody({ ...f, evidence: { file: null, ref: 'mail' } }, [], later)).toBe(c.evidence.needed);
    expect(reportBody(f, [], new Date('2026-12-25T01:59:59Z'))).toBe(c.releases.reportedLater);
  });
});

describe('what CUS and DOC write, in Chinese', () => {
  it('reads line by line, and keeps a text it does not know', () => {
    expect(customsSays('customs_of_exit is missing')).toBe('没有填出境关别');
    expect(customsSays('consignee.code is not given')).toBe('没有填收货人企业代码');
    // a time limit's source: as it is written since V2.201, and as recorded before it
    expect(customsSays('booking BK-1 line 1 leg 1 CY_FULL_CONTAINER 2026-12-20T08:00:00Z, less 24 hours (Order 172 article 21)')).toMatch(/^订舱 BK-1 第 1 行的截重箱时间 .*减 24 小时（海关总署令第 172 号第二十一条）$/);
    expect(customsSays('booking BK-1 line 1 leg 1 ETD (no CY cut-off) 2026-12-20T08:00:00Z, less 24 hours (Order 172 article 21, a third party\'s copy, to be checked)')).toMatch(/^订舱 BK-1 第 1 行的预计开航时间（没有截重箱时间） /);
    expect(customsSays('CUS: release evidence version 2 of case CC-1 in force')).toBe('报关案 CC-1 的放行证据第 2 版有效');
    expect(customsSays('held by screening: party X on list Y')).toBe('筛查扣留：找合规');
    expect(customsSays('something new')).toBe('something new');
    expect(customsSays('')).toBe('');
  });
  it('names what stops a release by its condition, and never whom screening holds', () => {
    const detail = 'doc: rejected: doc: DOC_RELEASE_BLOCKED: a release condition is not met, or not known: CUSTOMS FAILED: CUS: customs holds a filing of case CC-1; '
      + 'CREDIT UNKNOWN: FIN has no credit decision for C-1; an override with its reason is needed; SCREENING FAILED: held by screening: party ACME on list SDN; address X on list SDN';
    expect(stoppingSays(detail)).toBe('海关放行不通过：海关正在查验或扣留报关案 CC-1 的货：等报关行转来结果；信用不知道：财务对 C-1 还没有信用结论：找财务，或由有权限的人写明原因放行；制裁筛查不通过：找合规处理');
    expect(detailOf({ status: 422, code: 'DOC_RELEASE_BLOCKED', detail })).not.toMatch(/ACME|SDN/);
    expect(detailOf({ status: 422, code: 'DOC_RELEASE_BLOCKED', detail: 'held by screening: party ACME' })).toBeUndefined();
    for (const code of ['CUS_SCREENING_HELD', 'DOC_SCREENING_HELD']) expect(detailOf({ status: 422, code, detail: 'party ACME on list SDN' }), code).toBeUndefined();
    expect(detailOf({ status: 422, code: 'CUS_CASE_FILED', detail: 'x' })).toBe('x');
  });
});

describe('the pages', () => {
  let client: QueryClient;
  let permissions: string[];
  let answers: Record<string, unknown>;
  let sent: { url: string; body: Record<string, unknown>; ifMatch: string | null }[];
  let revision: number;
  let refused: string;
  let detail: string;
  let lost: boolean;
  let answer: Record<string, unknown>;
  beforeEach(() => {
    permissions = ['cus:*', 'doc:*'];
    answers = {};
    sent = [];
    revision = 1;
    refused = '';
    detail = '';
    lost = false;
    answer = { version: 1 };
    held = { status: 'idle' };
    forgetUnresolved();
    params = { id: 'X' };
    search = {};
    went.mockClear();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (init?.method === 'POST') {
        sent.push({ url, body: JSON.parse(String(init.body)) as Record<string, unknown>, ifMatch: new Headers(init.headers).get('If-Match') });
        if (lost) return Promise.resolve(new Response(JSON.stringify({ status: 500, code: 'COMMIT_UNCERTAIN' }), { status: 500, headers: { 'Content-Type': 'application/problem+json' } }));
        if (refused) return Promise.resolve(new Response(JSON.stringify({ status: refused === 'VERSION_CONFLICT' ? 409 : 422, code: refused, detail }), { status: refused === 'VERSION_CONFLICT' ? 409 : 422, headers: { 'Content-Type': 'application/problem+json' } }));
        return Promise.resolve(new Response(JSON.stringify(answer), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      const path = url.split('?')[0]!;
      const body = path.endsWith('/v1/me') ? { actor_id: 'me', permissions, named_actions: [] } : (Object.entries(answers).find(([k]) => path.endsWith(k))?.[1] ?? { items: [] });
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json', ETag: `"${revision}"` } }));
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = (ui: ReactNode) => render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);

  const draft = () => {
    answers['/export-declarations/X'] = { declaration_id: 'X', case_id: 'CC', status: 'DRAFT', versions: [{ version: 1, status: 'DRAFT' }], hand_overs: [] };
    answers['/versions/1'] = { version: 1, status: 'DRAFT', header: { net_kg: { value: '5', source: 'OPERATOR' } }, lines: [], problems: ['customs_of_exit is missing'] };
    answers['/customs-cases/CC'] = { case_id: 'CC', status: 'IN_PROGRESS', filer: 'BROKER', broker_party_id: 'B' };
    answers['/customs-cases/CC/receipts'] = { receipts: [] };
  };

  it('a draft saved is of the revision it was read at; one changed elsewhere says so and is refused, not overwritten', async () => {
    draft();
    search = { tab: 'edit' };
    show(<DeclarationPage />);
    const net = await screen.findByLabelText(new RegExp(`^${declarationFields.net_kg!.replace(/[（）]/g, '.')}`));
    fireEvent.change(net, { target: { value: '6' } });
    expect(screen.getAllByText(c.declaration.unsaved).length).toBeGreaterThan(0);
    // while it is not saved the version is not offered to be prepared
    expect(screen.queryByRole('button', { name: c.declaration.prepare })).toBeNull();
    revision = 2;
    await client.invalidateQueries({ queryKey: ['cus-declaration', 'X'] });
    await screen.findByText(c.declaration.changedElsewhere);
    fireEvent.click(screen.getByRole('button', { name: c.declaration.save }));
    refused = 'VERSION_CONFLICT';
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: c.declaration.save }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ ifMatch: '"1"', body: { data: { net_kg: '6', lines: [] } } });
  });

  const netKg = () => screen.findByLabelText<HTMLInputElement>(new RegExp(`^${declarationFields.net_kg!.replace(/[（）]/g, '.')}`));

  it('what is typed for one declaration is never another’s (the review of V2.192, H1)', async () => {
    draft();
    answers['/export-declarations/Y'] = { ...(answers['/export-declarations/X'] as object), declaration_id: 'Y' };
    search = { tab: 'edit' };
    const page = show(<DeclarationPage />);
    fireEvent.change(await netKg(), { target: { value: '6' } });
    params = { id: 'Y' };
    page.rerender(<QueryClientProvider client={client}><DeclarationPage /></QueryClientProvider>);
    await waitFor(async () => expect((await netKg()).value).toBe('5'));
    expect(screen.queryByText(c.declaration.unsaved)).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: c.declaration.save }));
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: c.declaration.save }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.url).toContain('/export-declarations/Y/draft');
    expect(sent[0]!.body).toMatchObject({ data: { net_kg: '5' } });
  });

  it('leaving with what is typed asks first: a tab chosen on the page and the sign-in do not', async () => {
    draft();
    search = { tab: 'edit' };
    const proceed = vi.fn();
    const reset = vi.fn();
    const page = show(<DeclarationPage />);
    const at = { pathname: '/export-declarations/X' };
    const net = await netKg();
    expect([leaving.shouldBlockFn({ current: at, next: { pathname: '/orders' }, action: 'PUSH' }), leaving.enableBeforeUnload()]).toEqual([false, false]);
    fireEvent.change(net, { target: { value: '6' } });
    const asks = (action: string) => ['/orders', '/export-declarations/Y', '/export-declarations/X', '/login'].map((pathname) => leaving.shouldBlockFn({ current: at, next: { pathname }, action }));
    expect(asks('REPLACE')).toEqual([true, true, false, false]);
    expect([asks('PUSH'), asks('BACK')]).toEqual([[true, true, true, false], [true, true, true, false]]); // opened at another address it starts anew (V2.199)
    expect(leaving.enableBeforeUnload()).toBe(true);
    held = { status: 'blocked', proceed, reset };
    page.rerender(<QueryClientProvider client={client}><DeclarationPage /></QueryClientProvider>);
    const dialog = within(await screen.findByRole('dialog'));
    const kept = vi.fn();
    const off = onStayed(kept);
    fireEvent.click(dialog.getByRole('button', { name: c.declaration.stay }));
    expect([reset.mock.calls.length, kept.mock.calls.length]).toEqual([1, 1]); // the shell is told (N1)
    fireEvent.click(dialog.getByRole('button', { name: c.declaration.leave }));
    off();
    expect([reset.mock.calls.length, proceed.mock.calls.length, kept.mock.calls.length]).toEqual([1, 1, 1]);
  });

  const prepared = () => {
    draft();
    answers['/export-declarations/X'] = { declaration_id: 'X', case_id: 'CC', status: 'PREPARED', versions: [{ version: 1, status: 'PREPARED' }], hand_overs: [] };
  };
  const handOver = async () => {
    fireEvent.click((await screen.findAllByRole('button', { name: c.declaration.handOver }))[0]!);
    return within(await screen.findByRole('dialog'));
  };

  it('a hand-over whose result is unknown is the one offered when its dialog is opened again (M4)', async () => {
    prepared();
    show(<DeclarationPage />);
    lost = true;
    let dialog = await handOver();
    fireEvent.click(dialog.getByRole('button', { name: c.declaration.handOver }));
    await dialog.findByText(zhCN.command.unknown);
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.cancel }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    lost = false;
    dialog = await handOver();
    await dialog.findByText(zhCN.command.unknown);
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.resend }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.body).toEqual(sent[0]!.body);
  });

  it('a hand-over CUS blocked is recorded: the next one takes another id (L14)', async () => {
    prepared();
    show(<DeclarationPage />);
    refused = 'CUS_FILING_BLOCKED';
    const dialog = await handOver();
    fireEvent.click(dialog.getByRole('button', { name: c.declaration.handOver }));
    await dialog.findByText(zhCN.errors.CUS_FILING_BLOCKED);
    refused = '';
    fireEvent.click(await dialog.findByRole('button', { name: zhCN.command.reload }));
    await dialog.findByText(zhCN.command.reloaded);
    fireEvent.click(dialog.getByRole('button', { name: c.declaration.handOver }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.body.submission_id).not.toBe(sent[0]!.body.submission_id);
  });

  it('every refusal that rests on more than the revision offers to read again (L6)', async () => {
    prepared();
    show(<DeclarationPage />);
    for (const code of ['CUS_ANSWERED_BY_CUSTOMS', 'CUS_DECLARATION_INCOMPLETE', 'CUS_FILER_MISMATCH', 'CUS_FILING_BLOCKED', 'CUS_MANIFEST_PENDING', 'CUS_NO_DECLARATION', 'CUS_ORDERS_DISAGREE', 'CUS_OUTCOME', 'CUS_SOURCES_CHANGED', 'DOC_RELEASE_BLOCKED']) {
      refused = code;
      const dialog = await handOver();
      fireEvent.click(dialog.getByRole('button', { name: c.declaration.handOver }));
      await dialog.findByText((zhCN.errors as Record<string, string>)[code]!);
      expect(dialog.queryByRole('button', { name: zhCN.command.reload }), code).toBeTruthy();
      fireEvent.click(dialog.getByRole('button', { name: zhCN.command.cancel }));
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    }
  });

  it('an outcome refused as customs answered meanwhile is told so once read again (N2)', async () => {
    prepared();
    answers['/export-declarations/X'] = { ...(answers['/export-declarations/X'] as object), hand_overs: [{ submission_id: 'S-1', version: 1, status: 'SENT' }] };
    answers['/v1/enumerations'] = { items: [{ field: 'cus.hand_over.outcome', values: [{ value: 'ACKNOWLEDGED', zh: '收到了' }, { value: 'FAILED', zh: '没交成' }, { value: 'UNKNOWN', zh: '不知道' }, { value: 'NOT_RECEIVED', zh: '查明没收到' }] }] };
    search = { tab: 'handOvers' };
    show(<DeclarationPage />);
    const button = await screen.findByRole('button', { name: c.declaration.outcome });
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(button);
    const dialog = within(await screen.findByRole('dialog'));
    const offered = () => [...dialog.getByLabelText<HTMLSelectElement>(new RegExp(`^${c.declaration.outcomeField}`)).options].map((o) => o.value).filter(Boolean);
    expect(offered()).toEqual(['ACKNOWLEDGED', 'FAILED', 'UNKNOWN']);
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${c.declaration.outcomeField}`)), { target: { value: 'FAILED' } });
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${c.evidence.or}`)), { target: { value: 'mail 1' } });
    fireEvent.change(dialog.getByLabelText(new RegExp(zhCN.reason.label)), { target: { value: '退信了，没有送到' } });
    refused = 'CUS_ANSWERED_BY_CUSTOMS';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await dialog.findByText(zhCN.errors.CUS_ANSWERED_BY_CUSTOMS);
    // meanwhile the outcome was recorded as not known, and customs' answer came
    answers['/export-declarations/X'] = { ...(answers['/export-declarations/X'] as object), hand_overs: [{ submission_id: 'S-1', version: 1, status: 'UNKNOWN' }] };
    answers['/customs-cases/CC/receipts'] = { receipts: [{ receipt_id: 'CR-1', submission_id: 'S-1' }] };
    fireEvent.click(await dialog.findByRole('button', { name: zhCN.command.reload }));
    await dialog.findByText(c.declaration.answered);
    expect(offered()).toEqual(['ACKNOWLEDGED']);
    refused = '';
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.body).toEqual({ outcome: 'ACKNOWLEDGED', evidence_ref: 'mail 1', occurred_at: expect.any(String) }); // no reason of the outcome given up
  });

  it('a supporting document whose result is unknown is the one offered again (M4)', async () => {
    answers['/customs-cases/X'] = { case_id: 'X', status: 'IN_PROGRESS', filer: 'BROKER', shipment_id: 'SH' };
    search = { tab: 'documents' };
    show(<CasePage />);
    const open = async () => {
      fireEvent.click(await screen.findByRole('button', { name: c.cases.addDocument }));
      return within(await screen.findByRole('dialog'));
    };
    lost = true;
    let dialog = await open();
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${c.cases.documentFields.reference}`)), { target: { value: 'CI-1' } });
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${c.evidence.or}`)), { target: { value: 'mail 1' } });
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await dialog.findByText(zhCN.command.unknown);
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.cancel }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    lost = false;
    dialog = await open();
    fireEvent.click(await dialog.findByRole('button', { name: zhCN.command.resend }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.body).toEqual(sent[0]!.body);
  });

  it('a release case whose opening is unknown is offered again, and the one opened is the one sent (M4, L5)', async () => {
    const done = vi.fn();
    const page = show(<OpenReleaseDialog document="HBL-1" onClose={() => {}} onDone={done} />);
    lost = true;
    fireEvent.click(await screen.findByRole('button', { name: c.releases.open }));
    await screen.findByText(zhCN.command.unknown);
    page.unmount();
    lost = false;
    show(<OpenReleaseDialog document="HBL-1" onClose={() => {}} onDone={done} />);
    fireEvent.click(await screen.findByRole('button', { name: zhCN.command.resend }));
    await waitFor(() => expect(done).toHaveBeenCalled());
    expect(sent[1]!.body).toEqual(sent[0]!.body);
    expect(done.mock.calls[0]![0]).toBe(sent[0]!.body.case_id);
  });

  it('the agent authorized before shows though it is no longer among the agents (L7)', async () => {
    answers['/cargo-releases/X'] = { case_id: 'X', status: 'OPEN', phase: 'READY', release_type: 'EXPRESS', authorizations: [{ no: 1, agent_party_id: 'OLD', revoked_at: '2026-12-24T00:00:00Z' }], checks: [{ no: 1, conditions: [{ condition: 'CREDIT', result: 'PASSED' }] }] };
    show(<CargoReleasePage />);
    fireEvent.click(await screen.findByRole('button', { name: c.releases.authorize }));
    const agent = within(await screen.findByRole('dialog')).getByLabelText<HTMLSelectElement>(new RegExp(`^${c.releases.agent}`));
    expect([agent.value, agent.selectedOptions[0]?.textContent]).toEqual(['OLD', 'OLD']);
  });

  it('a file uploaded for one party stays its own when the party before it is taken out (L8)', async () => {
    const listed = (party_id: string) => ({ party_id, valid_from: '2026-01-01T00:00:00Z', evidence_ref: `reg ${party_id}`, in_force: true });
    answers['/filing-capabilities'] = { version: 1, level: 'L1', level_in_force: 'L1', status: 'ACTIVE', brokers: [listed('B-1'), listed('B-2')] };
    search = { entity: 'LE' };
    show(<CapabilitiesPage />);
    fireEvent.click(await screen.findByRole('button', { name: c.capabilities.record }));
    const dialog = within(await screen.findByRole('dialog'));
    const row = (n: number) => within(dialog.getByRole('group', { name: c.capabilities.broker(n) }));
    // the file field of the second party, chosen while the first is still listed; the store answers after
    const mocked = globalThis.fetch;
    let answered = () => {};
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => (url.includes('/v1/evidence-files') && init?.method === 'POST'
      ? new Promise<Response>((ok) => { answered = () => ok(new Response(JSON.stringify({ storage_id: `EV-${'1'.repeat(32)}`, sha256: sha, media_type: 'application/pdf', size_bytes: 10 }), { status: 201, headers: { 'Content-Type': 'application/json' } })); })
      : mocked(url, init)));
    fireEvent.change(row(2).getByLabelText(new RegExp(`^${c.capabilities.evidence}`)), { target: { files: [new File(['%PDF-1.7'], 'b2.pdf', { type: 'application/pdf' })] } });
    await row(2).findByText(zhCN.evidenceFile.uploading);
    fireEvent.click(row(1).getByRole('button', { name: c.capabilities.removeBroker }));
    expect(dialog.queryByRole('group', { name: c.capabilities.broker(2) })).toBeNull();
    answered();
    await row(1).findByText(/b2\.pdf/);
    fireEvent.change(dialog.getByLabelText(new RegExp(zhCN.reason.label)), { target: { value: '去掉一家报关行' } });
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.body.brokers).toEqual([{ party_id: 'B-2', valid_from: '2026-01-01T00:00:00Z', evidence_ref: `EV-${'1'.repeat(32)}`, evidence_sha256: sha }]);
  });

  it('a manifest’s hand-over asks for the change application once CUS did, whatever the clock here says (M1)', async () => {
    answers['/house-manifests/X'] = { manifest_id: 'X', status: 'OPEN', level: 'L1', legal_entity_id: 'LE', filing_status: 'NOT_FILED', versions: [{ version: 1, status: 'PREPARED', purpose: 'FILE', content: {} }] };
    answers['/filing-capabilities'] = { version: 1, level_in_force: 'L1', brokers: [{ party_id: 'T', in_force: true }] };
    show(<HouseManifestPage />);
    refused = 'CUS_CHANGE_APPLICATION_REQUIRED';
    fireEvent.click((await screen.findAllByRole('button', { name: c.manifests.handOver }))[0]!);
    const dialog = within(await screen.findByRole('dialog'));
    await dialog.findByText(/^T/);
    expect(dialog.queryByLabelText(new RegExp(c.manifests.situation))).toBeNull();
    fireEvent.click(dialog.getByRole('button', { name: c.manifests.handOver }));
    expect(await dialog.findByLabelText(new RegExp(`^${c.manifests.situation}`))).toBeTruthy();
    fireEvent.click(dialog.getByRole('button', { name: c.manifests.handOver }));
    await dialog.findByText(zhCN.command.required(c.manifests.situation));
    expect(sent).toHaveLength(1);
  });

  const filedManifest = (rest: Record<string, unknown>) => {
    answers['/house-manifests/X'] = { manifest_id: 'X', status: 'OPEN', level: 'L1', legal_entity_id: 'LE', filing_status: 'FILED', to_hand_over: true,
      versions: [{ version: 1, status: 'SUPERSEDED', purpose: 'FILE', content: {} }, { version: 2, status: 'PREPARED', purpose: 'FILE', content: {} }],
      hand_overs: [{ submission_id: 'S', version: 1, status: 'ACKNOWLEDGED' }], receipts: [{ receipt_id: 'R', submission_id: 'S', kind: 'ACCEPTED', status: 'VERIFIED' }], ...rest };
    answers['/filing-capabilities'] = { version: 1, level_in_force: 'L1', brokers: [{ party_id: 'T', in_force: true }] };
  };
  const manifestDialog = async () => {
    fireEvent.click((await screen.findAllByRole('button', { name: c.manifests.handOver }))[0]!);
    const dialog = within(await screen.findByRole('dialog'));
    await dialog.findByText(/^T/);
    return dialog;
  };

  it('a change of declared goods asks for its application before the limit, and says why (V2.201)', async () => {
    filedManifest({ deadline_at: '2099-01-01T00:00:00Z', export_declaration: 'DECLARED' });
    show(<HouseManifestPage />);
    await screen.findByText(c.manifests.export.DECLARED!);
    const dialog = await manifestDialog();
    expect(dialog.getByText(c.manifests.changeWhy.declared)).toBeTruthy();
    expect(dialog.getByLabelText(new RegExp(`^${c.manifests.situation}`))).toBeTruthy();
    expect(dialog.queryByRole('checkbox', { name: c.manifests.stateChange })).toBeNull();
  });

  it('with the declaration at the broker, it says to ask first, and takes an application if there is one (V2.201)', async () => {
    filedManifest({ deadline_at: '2099-01-01T00:00:00Z', export_declaration: 'WITH_BROKER' });
    show(<HouseManifestPage />);
    const dialog = await manifestDialog();
    expect(dialog.getByText(c.manifests.withBroker)).toBeTruthy();
    expect(dialog.queryByLabelText(new RegExp(`^${c.manifests.situation}`))).toBeNull();
    fireEvent.click(dialog.getByRole('checkbox', { name: c.manifests.stateChange }));
    expect(dialog.getByLabelText(new RegExp(`^${c.manifests.situation}`))).toBeTruthy();
    fireEvent.click(dialog.getByRole('button', { name: c.manifests.handOver }));
    await dialog.findByText(zhCN.command.required(c.manifests.situation));
    fireEvent.click(dialog.getByRole('checkbox', { name: c.manifests.stateChange }));
    fireEvent.click(dialog.getByRole('button', { name: c.manifests.handOver }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.body.change).toBeUndefined();
  });

  it('a time limit not known names its booking and leads to it; the codes not given are reminders (V2.201)', async () => {
    answers['/house-manifests/X'] = { manifest_id: 'X', status: 'OPEN', level: 'L1', legal_entity_id: 'LE', filing_status: 'NOT_FILED', needs_update: true, to_hand_over: true,
      no_deadline: 'NO_CY_CUT_OFF', no_deadline_bookings: ['BK-1'], deadline_no_later_than: '2099-01-01T00:00:00Z',
      versions: [{ version: 1, status: 'DRAFT', purpose: 'FILE', content: {}, reminders: ['shipper.code is not given'] }] };
    show(<HouseManifestPage />);
    await screen.findByText(c.manifests.noLimit.NO_CY_CUT_OFF!('BK-1'));
    expect(screen.getByRole('link', { name: `${c.manifests.toBooking} BK-1` })).toBeTruthy();
    expect(screen.getByText(c.manifests.noLimitDo.NO_CY_CUT_OFF!)).toBeTruthy();
    expect(screen.getByText(c.manifests.noProblems)).toBeTruthy();
    expect(screen.getByText(c.manifests.remindersNote)).toBeTruthy();
    expect(screen.getByText('没有填发货人企业代码')).toBeTruthy();
  });

  it('a limit not known when it was handed over keeps the latest it could be, and its hand-over shows it (the review of V2.201, M1, M2)', async () => {
    filedManifest({ no_deadline: 'UNKNOWN_AT_HAND_OVER', deadline_no_later_than: '2026-01-01T00:00:00Z' });
    const x = answers['/house-manifests/X'] as { hand_overs: Record<string, unknown>[] };
    x.hand_overs[0]!.deadline_no_later_than = '2026-01-01T00:00:00Z';
    show(<HouseManifestPage />);
    await screen.findByText(c.manifests.noLimit.UNKNOWN_AT_HAND_OVER!(''));
    expect(screen.getByText(c.manifests.noLimitDo.UNKNOWN_AT_HAND_OVER!)).toBeTruthy();
    const dialog = await manifestDialog();
    expect(dialog.getByText(c.manifests.changeWhy.latest)).toBeTruthy();
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.cancel }));
    fireEvent.click(screen.getByRole('tab', { name: c.manifests.tabs.handOvers }));
    expect((await screen.findAllByText(new RegExp(`^${c.manifests.latest}`))).length).toBeGreaterThan(0);
  });

  it('a screening hold is told without whom it holds (M5)', async () => {
    prepared();
    show(<DeclarationPage />);
    refused = 'CUS_SCREENING_HELD';
    detail = 'cus: CUS_SCREENING_HELD: party ACME matches list SDN';
    const dialog = await handOver();
    fireEvent.click(dialog.getByRole('button', { name: c.declaration.handOver }));
    await dialog.findByText(zhCN.errors.CUS_SCREENING_HELD);
    expect(document.body.textContent).not.toMatch(/ACME|SDN/);
  });

  const recordReceipt = async () => {
    fireEvent.click(await screen.findByRole('button', { name: c.receipts.record }));
    const dialog = within(await screen.findByRole('dialog'));
    await dialog.findByRole('option', { name: '放行' });
    const type = (label: string, value: string) => fireEvent.change(dialog.getByLabelText(new RegExp(`^${label}(?!编号)`)), { target: { value } });
    type(c.receipts.fields.source, 'CUSTOMER');
    type(c.receipts.fields.kind, 'RELEASED');
    type(c.receipts.fields.message, 'MAIL-7');
    type(c.receipts.fields.customsAt, '2026-12-25T10:00:00');
    return dialog;
  };
  const exporterCase = () => {
    answers['/customs-cases/X'] = { case_id: 'X', status: 'IN_PROGRESS', filer: 'EXPORTER', shipment_id: 'SH' };
    answers['/customs-cases/X/receipts'] = { receipts: [] };
    answers['/v1/enumerations'] = { items: [{ field: 'cus.receipt.kind', values: [{ value: 'RELEASED', zh: '放行' }] }] };
    search = { tab: 'receipts' };
  };

  it('a message recorded before is said to be its first receipt, not taken for a new one (H2)', async () => {
    exporterCase();
    show(<CasePage />);
    answer = { receipt_id: 'CR-OLD' };
    fireEvent.click((await recordReceipt()).getByRole('button', { name: zhCN.command.submit }));
    await screen.findByText(c.receipts.recordedBefore('CR-OLD'));
    expect(screen.queryByText(c.cases.done.receipt)).toBeNull();
  });

  it('a receipt kept to resend is recorded under its own id, and said to be recorded', async () => {
    exporterCase();
    show(<CasePage />);
    lost = true;
    const first = await recordReceipt();
    fireEvent.click(first.getByRole('button', { name: zhCN.command.submit }));
    await first.findByText(zhCN.command.unknown);
    fireEvent.click(first.getByRole('button', { name: zhCN.command.cancel }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    lost = false;
    answer = { receipt_id: sent[0]!.body.receipt_id };
    fireEvent.click(await screen.findByRole('button', { name: c.receipts.record }));
    fireEvent.click(await screen.findByRole('button', { name: zhCN.command.resend }));
    await screen.findByText(c.cases.done.receipt);
    expect(sent[1]!.body).toEqual(sent[0]!.body);
  });

  it('a receipt names its hand-over where there are several; one that returned a hand-over says why it is not disputed', async () => {
    answers['/house-manifests/X'] = { manifest_id: 'X', status: 'OPEN', level: 'L1', filing_status: 'RETURNED', versions: [{ version: 1, status: 'PREPARED', purpose: 'FILE', content: {} }, { version: 2, status: 'PREPARED', purpose: 'FILE', content: {} }],
      hand_overs: [{ submission_id: 'S-1', version: 1, status: 'RETURNED', outcomes: [{ no: 1, outcome: 'RETURNED', evidence_ref: 'CR-1' }] }, { submission_id: 'S-2', version: 2, status: 'SENT' }],
      receipts: [{ receipt_id: 'CR-1', submission_id: 'S-1', kind: 'RETURNED', source: 'TRANSMITTER', status: 'VERIFIED', bill_no: 'HB-1' }, { receipt_id: 'CR-2', submission_id: 'S-2', kind: 'ACCEPTED', source: 'OFFICIAL_UPLOAD', status: 'PENDING', recorded_by: 'other', bill_no: 'HB-1' }] };
    search = { tab: 'receipts' };
    show(<HouseManifestPage />);
    await screen.findByText(c.receipts.returned);
    expect(screen.queryByRole('button', { name: `${c.receipts.dispute} CR-1` })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: `${c.receipts.verify} CR-2` }));
    expect((await screen.findByRole('dialog')).textContent).toContain(`${c.receipts.fields.house} HB-1`);
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: zhCN.command.cancel }));
    fireEvent.click(await screen.findByRole('button', { name: c.receipts.record }));
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.getByLabelText<HTMLSelectElement>(new RegExp(`^${c.receipts.fields.handOver}`)).value).toBe('');
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await dialog.findByText(zhCN.command.required(c.receipts.fields.handOver));
  });

  it('a reader sees the declaration and no button that changes it', async () => {
    draft();
    permissions = ['cus:Read'];
    show(<DeclarationPage />);
    await screen.findByText('没有填出境关别');
    for (const label of [c.declaration.prepare, c.declaration.handOver, c.declaration.save]) expect(screen.queryByRole('button', { name: label })).toBeNull();
    expect(screen.queryByRole('tab', { name: c.declaration.tabs.edit })).toBeNull();
  });

  it('the person who recorded a release is told that another person checks it', async () => {
    answers['/customs-cases/X'] = { case_id: 'X', status: 'IN_PROGRESS', filer: 'BROKER', shipment_id: 'SH' };
    answers['/customs-cases/X/declarations'] = { items: [] };
    const receipt = { kind: 'RELEASED', source: 'BROKER', status: 'PENDING', revision: 4, customs_at: '2026-12-25T00:00:00Z' };
    answers['/customs-cases/X/receipts'] = { receipts: [{ ...receipt, receipt_id: 'CR-1', recorded_by: 'me' }, { ...receipt, receipt_id: 'CR-2', recorded_by: 'other' }] };
    search = { tab: 'receipts' };
    show(<CasePage />);
    await screen.findByText(c.receipts.verifyMine);
    expect(screen.queryByRole('button', { name: `${c.receipts.verify} CR-1` })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: `${c.receipts.verify} CR-2` }));
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: c.receipts.verify }));
    await waitFor(() => expect(sent).toHaveLength(1));
    // a case's receipt is checked at its own revision
    expect(sent[0]).toMatchObject({ ifMatch: '"4"' });
    expect(sent[0]!.url).toContain('/customs-receipts/CR-2/verification');
  });

  it('a manifest of a legal entity at L0 has no hand-overs and only records receipts', async () => {
    answers['/house-manifests/X'] = { manifest_id: 'X', status: 'OPEN', level: 'L0', filing_status: 'NOT_FILED', versions: [{ version: 1, status: 'DRAFT', purpose: 'FILE', content: { house_number: 'H-1' } }] };
    show(<HouseManifestPage />);
    await screen.findByText(c.manifests.l0);
    expect(screen.queryByRole('tab', { name: c.manifests.tabs.handOvers })).toBeNull();
    expect(screen.queryByRole('button', { name: c.manifests.prepare })).toBeNull();
    expect(screen.getByRole('tab', { name: c.manifests.tabs.receipts })).toBeTruthy();
  });

  it('a release whose conditions changed says to revoke, and sends the reason at the case’s revision', async () => {
    revision = 7;
    answers['/cargo-releases/X'] = { case_id: 'X', status: 'OPEN', phase: 'CONDITIONS_CHANGED', release_type: 'EXPRESS', authorizations: [{ no: 1, agent_party_id: 'A' }], checks: [{ no: 2, conditions: [{ condition: 'CUSTOMS', result: 'FAILED', basis: 'the shipment has no customs case and its orders do not say who files the export declaration' }] }] };
    show(<CargoReleasePage />);
    await screen.findByText(c.releases.phaseNote.CONDITIONS_CHANGED!);
    expect(screen.getByText('货票没有报关案，订单也没写谁来报关：先在订单上写明')).toBeTruthy();
    expect(screen.queryByRole('button', { name: c.releases.authorize })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: c.releases.revoke }));
    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.change(dialog.getByLabelText(new RegExp(zhCN.reason.label)), { target: { value: '海关收回了放行' } });
    fireEvent.click(dialog.getByRole('button', { name: c.releases.revoke }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ ifMatch: '"7"', body: { reason: '海关收回了放行', channel: 'EMAIL_PDF' } });
  });

  it('the desk names an empty list and keeps the filters in the address', async () => {
    show(<CustomsCasesPage />);
    fireEvent.change(await screen.findByLabelText(c.cases.show), { target: { value: 'CHECK' } });
    expect(went).toHaveBeenCalledWith(expect.objectContaining({ to: '/customs-cases', search: expect.objectContaining({ show: 'CHECK' }) as unknown }));
  });
});
