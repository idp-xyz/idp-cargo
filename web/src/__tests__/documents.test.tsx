import { describe, expect, it } from 'vitest';
import { commandSpec } from '../api/http';
import { changeBody, docSteps, documentsCSVCells, documentsCSVHeader, documentsParams, draftBody, originalsNow, releaseBody } from '../pages/documents/documents';
import { dispatchSteps, outcomeBody, reservedOf } from '../pages/documents/dispatch';
import { authoritiesParams, authorityBody } from '../pages/documents/authorities';
import { carrierBody } from '../pages/documents/movement';

// 验收标准_阶段11_界面.md 十七 16: the document list's parameters and export, what the document, dispatch, authority and
// carrier document forms send, the steps offered in each state, the originals now, and the revisions the commands carry.

describe('the documents desk (十七 6)', () => {
  it('asks DOC for the documents and exports them in the header’s order', () => {
    expect(documentsParams({ kind: 'HAWB', state: 'DRAFT', consolidation: ' C-1 ', shipment: 'SH-1', number: 'sha0' }))
      .toEqual({ kind: 'HAWB', state: 'DRAFT', consolidation_id: 'C-1', shipment_id: 'SH-1', number_starts_with: 'SHA0', legal_entity_id: '' });
    const cells = documentsCSVCells({ document_id: 'D-1', kind: 'HAWB', state: 'AMENDING', latest_status: 'APPROVED', number: 'SHA0000001', shipment_id: 'SH-1',
      consolidation_id: 'C-1', movement_id: 'AM-1', legal_entity_id: 'LE', current_version: 1, latest_version: 2, created_at: 'C' } as never);
    expect(Object.fromEntries(documentsCSVHeader.map((h, i) => [h, cells[i]]))).toMatchObject({ 单号: 'SHA0000001', 状态: 'AMENDING', 最新版本: 'APPROVED', '版本（现行 / 最新）': '1/2', 单证号: 'D-1' });
  });
});

describe('a draft, a refresh, an amendment (十七 7, 9)', () => {
  const base = { id: 'D-1', movement: 'AM-1', shipment: 'SH-1', payment: 'PREPAID', handling: '', agent: '', release: 'EXPRESS', originals: '3' };
  it('a HAWB names its shipment, a MAWB its agent; an HBL its release and originals; a house sea waybill none', () => {
    expect(draftBody({ ...base, kind: 'HAWB' })).toEqual({ document_id: 'D-1', kind: 'HAWB', movement_id: 'AM-1', shipment_id: 'SH-1', payment_indicator: 'PREPAID' });
    expect(draftBody({ ...base, kind: 'MAWB' })).toMatch(/目的港代理/);
    expect(draftBody({ ...base, kind: 'MAWB', agent: 'P-AGENT' })).toEqual({ document_id: 'D-1', kind: 'MAWB', movement_id: 'AM-1', agent_party_id: 'P-AGENT', payment_indicator: 'PREPAID' });
    expect(draftBody({ ...base, kind: 'HBL', release: 'ORIGINALS', originals: '3' })).toMatchObject({ kind: 'HBL', release: 'ORIGINALS', originals: 3 });
    expect(draftBody({ ...base, kind: 'HBL' })).toMatchObject({ release: 'EXPRESS', originals: 0 });
    expect(draftBody({ ...base, kind: 'HOUSE_SEA_WAYBILL' })).toMatchObject({ release: 'SEA_WAYBILL', originals: 0 });
    expect(releaseBody('HBL', { release: 'ORIGINALS', originals: '0' })).toMatch(/1 到 9/);
    expect(releaseBody('HAWB', { release: 'ORIGINALS', originals: '3' })).toEqual({});
  });
  it('a refresh and an amendment give a reason; empty fields keep the latest version’s', () => {
    expect(changeBody('HAWB', { reason: '', payment: '', handling: '', agent: '', release: '', originals: '' })).toMatch(/原因/);
    expect(changeBody('HAWB', { reason: '客户改了收货人', payment: '', handling: '', agent: 'X', release: '', originals: '' })).toEqual({ reason: '客户改了收货人' });
    expect(changeBody('MAWB', { reason: '换目的港代理', payment: 'COLLECT', handling: 'KEEP DRY', agent: 'P-2', release: '', originals: '' }))
      .toEqual({ reason: '换目的港代理', payment_indicator: 'COLLECT', handling_information: 'KEEP DRY', agent_party_id: 'P-2' });
    // V2.202: a sea house bill whose house was transferred to another consolidation names the movement it sails in
    const sea = { reason: '分单换了集拼', payment: '', handling: '', agent: '', movement: ' OM-9 ', release: 'EXPRESS', originals: '' };
    expect(changeBody('HBL', sea)).toMatchObject({ reason: '分单换了集拼', movement_id: 'OM-9' });
    expect(changeBody('HOUSE_SEA_WAYBILL', sea)).toMatchObject({ movement_id: 'OM-9' });
    expect(changeBody('HBL', { ...sea, movement: ' ' })).not.toHaveProperty('movement_id');
    expect(changeBody('HAWB', sea)).not.toHaveProperty('movement_id');
  });
});

describe('the steps offered (十七 9)', () => {
  it('approval by another person, issue once approved, an amendment approved before it is issued', () => {
    const drafted = { status: 'DRAFT', drafted_by: 'doc-1' };
    expect(docSteps({ state: 'DRAFT' }, drafted, 'doc-1')).toMatchObject({ refresh: true, approve: false, issue: false, amend: false, cancel: true });
    expect(docSteps({ state: 'DRAFT' }, drafted, 'doc-1', true).approve).toBe(true); // granted by name
    expect(docSteps({ state: 'DRAFT' }, drafted, 'doc-2').approve).toBe(true);
    expect(docSteps({ state: 'APPROVED' }, { status: 'APPROVED' }, 'doc-2')).toMatchObject({ approve: false, issue: true, refresh: true });
    expect(docSteps({ state: 'ISSUED' }, { status: 'ISSUED' }, 'doc-2')).toMatchObject({ amend: true, refresh: false, issue: false, issueAmendment: false });
    expect(docSteps({ state: 'AMENDING' }, { status: 'DRAFT', drafted_by: 'doc-1' }, 'doc-2')).toMatchObject({ approve: true, issueAmendment: false, abandon: true });
    expect(docSteps({ state: 'AMENDING' }, { status: 'APPROVED' }, 'doc-2')).toMatchObject({ approve: false, issueAmendment: true });
    expect(docSteps({ state: 'CANCELLED' }, { status: 'CANCELLED' }, 'doc-2')).toMatchObject({ cancel: false, dispatch: false, refresh: false });
  });
  it('the originals now: each serial’s latest record', () => {
    const now = originalsNow([
      { version: 1, serial: 1, record: 1, status: 'ISSUED' }, { version: 1, serial: 2, record: 1, status: 'ISSUED' }, { version: 1, serial: 1, record: 2, status: 'RETURNED' },
    ]);
    expect(now.map((o) => `${o.serial}:${o.status}`)).toEqual(['1:RETURNED', '2:ISSUED']);
  });
});

describe('a dispatch (十七 11)', () => {
  it('reserves for a recipient abroad, then the copy and SENT; releases a failed one’s reservation only when there is one (V2.186’s review, L1)', () => {
    expect(dispatchSteps({ state: 'PREPARED', cross_border_keys: ['K1'] })).toMatchObject({ reserve: true, copy: false, outcome: true, outcomes: ['FAILED'], release: false });
    expect(dispatchSteps({ state: 'PREPARED', cross_border_keys: ['K1'] }, true)).toMatchObject({ reserve: false, copy: true, outcomes: ['SENT', 'FAILED', 'UNKNOWN'] });
    expect(dispatchSteps({ state: 'PREPARED', cross_border_keys: [] })).toMatchObject({ reserve: false, copy: true, outcomes: ['SENT', 'FAILED', 'UNKNOWN'] });
    expect(dispatchSteps({ state: 'UNKNOWN', cross_border_keys: [] })).toMatchObject({ reserve: false, outcomes: ['SENT', 'FAILED'] });
    expect(dispatchSteps({ state: 'FAILED', cross_border_keys: ['K1'] }, true)).toMatchObject({ outcome: false, release: true, copy: false });
    expect(dispatchSteps({ state: 'FAILED', cross_border_keys: ['K1'] }, false).release).toBe(false);
    expect(dispatchSteps({ state: 'SENT', cross_border_keys: ['K1'] }, true)).toMatchObject({ release: false, reserve: false });
    expect(dispatchSteps({ state: 'PREPARED', contacts_purged_at: '2029-12-01T00:00:00Z' }).copy).toBe(false);
    expect(reservedOf(['K1', 'K2'], ['K2', 'K1', 'K9'])).toBe(true);
    expect(reservedOf(['K1', 'K2'], ['K1'])).toBe(false);
    expect(reservedOf([], ['K1'])).toBe(false);
    expect(outcomeBody({ outcome: 'SENT', reference: '' })).toMatch(/编号/);
    expect(outcomeBody({ outcome: 'UNKNOWN', reference: '' })).toEqual({ outcome: 'UNKNOWN' });
    expect(outcomeBody({ outcome: 'SENT', reference: ' MSG-1 ' })).toEqual({ outcome: 'SENT', reference: 'MSG-1' });
  });
});

describe('an issuance authority and a carrier document (十七 12, 13)', () => {
  const f = { id: 'AUTH-1', entity: 'LE', kind: 'HAWB', place: 'cnpvg', airline: '', qualification: '集运人资格', from: '2026-12-01', until: '', evidence: 'CERT-1' };
  it('an authority’s place, its airline for a MAWB only, its validity from a day', () => {
    expect(authorityBody(f)).toEqual({ authority_id: 'AUTH-1', legal_entity_id: 'LE', kind: 'HAWB', issue_place: 'CNPVG', qualification: '集运人资格',
      validity: { from: '2026-11-30T16:00:00.000Z' }, evidence_ref: 'CERT-1' });
    expect(authorityBody({ ...f, kind: 'MAWB' })).toMatch(/航司/);
    expect(authorityBody({ ...f, kind: 'MAWB', airline: 'P-MU' })).toMatchObject({ airline_party_id: 'P-MU' });
    expect(authorityBody({ ...f, airline: 'P-MU' })).toMatch(/航司/);
    expect(authorityBody({ ...f, place: 'Shanghai' })).toMatch(/UN\/LOCODE/);
    expect(authorityBody({ ...f, until: '2026-11-01' })).toMatch(/之后/);
    expect(authoritiesParams({ entity: ' LE ', place: 'cnpvg', inForce: 'true' })).toEqual({ legal_entity_id: 'LE', kind: '', issue_place: 'CNPVG', in_force: 'true' });
  });
  it('a carrier document names its scan, place and date', () => {
    const file = { sha256: 'a'.repeat(64), storage_id: 'EV-1', media_type: 'application/pdf', captured_at: '2026-12-01T00:00:00Z' };
    const g = { id: 'CD-1', release: 'ORIGINALS', originals: '3', place: 'cnsha', on: '2026-12-02' };
    expect(carrierBody(g, 'OM-1', null)).toMatch(/文件|证据/);
    expect(carrierBody(g, 'OM-1', file)).toEqual({ document_id: 'CD-1', movement_id: 'OM-1', release: 'ORIGINALS', originals: 3, issue_place: 'CNSHA', issued_on: '2026-12-02', evidence: file });
    expect(carrierBody({ ...g, release: 'EXPRESS' }, 'OM-1', file)).toMatchObject({ release: 'EXPRESS', originals: 0 });
  });
});

describe('the revisions (十七 16)', () => {
  it('a document’s steps at its revision, its draft without; a lock at the order’s; an outcome at the dispatch’s', () => {
    for (const p of ['/v1/documents/{document_id}/approve', '/v1/documents/{document_id}/issue', '/v1/documents/{document_id}/refresh', '/v1/documents/{document_id}/amendments',
      '/v1/documents/{document_id}/originals/return', '/v1/orders/{order_id}/party-locks', '/v1/dispatches/{dispatch_id}/outcome', '/v1/carrier-documents/{document_id}/verify',
      '/v1/issuance-authorities/{authority_id}/withdraw']) {
      expect(commandSpec('POST', p.replace(/\{[^}]+\}/g, 'X'))?.ifMatch, p).toBe(true);
    }
    for (const p of ['/v1/documents', '/v1/dispatches', '/v1/carrier-documents', '/v1/issuance-authorities', '/v1/contact-transfers/reservations', '/v1/contact-transfers/releases']) {
      expect(commandSpec('POST', p)?.ifMatch, p).toBe(false);
    }
  });
});
