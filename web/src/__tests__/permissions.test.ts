import { describe, expect, it } from 'vitest';
import { can } from '../api/permissions';

// 十 23: the permission rule is the server's: "*" and "<ctx>:*" grant every action except those granted by name only.
describe('can', () => {
  const named = ['fin:ApproveSettingsChange', 'org:FindPersonalData'];
  it('grants an action by its own permission, by the context wildcard and by "*"', () => {
    expect(can({ permissions: ['phy:Read'], namedActions: named }, 'phy:Read')).toBe(true);
    expect(can({ permissions: ['phy:*'], namedActions: named }, 'phy', 'Read')).toBe(true);
    expect(can({ permissions: ['*'], namedActions: named }, 'fin:Read')).toBe(true);
    expect(can({ permissions: ['phy:*'], namedActions: named }, 'fin:Read')).toBe(false);
    expect(can({ permissions: [], namedActions: named }, 'phy:Read')).toBe(false);
  });
  it('grants an action by name only to its own permission', () => {
    expect(can({ permissions: ['fin:*'], namedActions: named }, 'fin:ApproveSettingsChange')).toBe(false);
    expect(can({ permissions: ['*'], namedActions: named }, 'org:FindPersonalData')).toBe(false);
    expect(can({ permissions: ['fin:*', 'fin:ApproveSettingsChange'], namedActions: named }, 'fin:ApproveSettingsChange')).toBe(true);
  });
});

// V2.180: every permission the UI asks about (useCan()('ctx:Action') in its pages) is one the API names: a command's or
// a read's x-permission in the contract, or one of the hand-written routes' own (RATE's charge codes, the contract
// leaves them undescribed). A guessed name would hide a button from everyone.
describe('the permissions the pages ask about', () => {
  it('are the API’s own', async () => {
    const { readdirSync, readFileSync } = await import('node:fs');
    const { join } = await import('node:path');
    const { commandSpecs } = await import('../api/commands');
    const { getPermissions } = await import('../api/get-paths');
    // RATE's hand-written charge-code routes; ORG's contacts, which ORG checks itself (by name: org:ReadPartyContacts)
    const handWritten = ['rate:MaintainChargeCodes', 'org:ReadPartyContacts'];
    const known = new Set([...commandSpecs.map((c) => c.permission), ...Object.values(getPermissions), ...handWritten]);
    const files = (dir: string): string[] =>
      readdirSync(dir, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? (e.name === '__tests__' ? [] : files(join(dir, e.name))) : /\.tsx?$/.test(e.name) ? [join(dir, e.name)] : []));
    const asked = files('src/pages').flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/allowed\('([a-z]+:[A-Za-z]+)'\)/g)].map((m) => m[1]!));
    expect(asked.length).toBeGreaterThan(10);
    expect(asked.filter((p) => !known.has(p))).toEqual([]);
  });
});
