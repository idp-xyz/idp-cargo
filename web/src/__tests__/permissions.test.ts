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

// V2.180, V2.181: every permission the UI asks about (in its pages: useCan()('ctx:Action'), or a 'ctx:Action' an
// operation's button names) is one the API names: a command's or a read's x-permission in the contract, or one the
// server checks by name in its own code (RATE's hand-written routes, the contexts' own checks such as
// org:ReadPartyContacts and com:ReadOrderContacts). A guessed name would hide a button from everyone.
describe('the permissions the pages ask about', () => {
  it('are the API’s own', async () => {
    const { readdirSync, readFileSync } = await import('node:fs');
    const { join } = await import('node:path');
    const { commandSpecs } = await import('../api/commands');
    const { getPermissions } = await import('../api/get-paths');
    const files = (dir: string, ext: RegExp): string[] =>
      readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
        e.isDirectory() ? (e.name === '__tests__' || e.name === 'node_modules' ? [] : files(join(dir, e.name), ext)) : ext.test(e.name) && !e.name.endsWith('_test.go') ? [join(dir, e.name)] : [],
      );
    // the names the server's own code checks: "ctx:Action" literals of the Go sources (tests left out)
    const server = files('../internal', /\.go$/).flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/"([a-z]+:[A-Z][A-Za-z]+)"/g)].map((m) => m[1]!));
    // and "<ctx>:" with an action constant of the context (ActionMaintainChargeCodes = "MaintainChargeCodes", an adapter's
    // actionReadBuyRates), as the authorizer and the routes name them
    const actions = readdirSync('../internal/contexts').flatMap((ctx) =>
      files(join('../internal/contexts', ctx), /\.go$/).flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/\b[aA]ction[A-Za-z]+\s*(?:[A-Za-z]+\s*)?=\s*"([A-Z][A-Za-z]+)"/g)].map((m) => `${ctx}:${m[1]!}`)),
    );
    const known = new Set([...commandSpecs.map((c) => c.permission), ...Object.values(getPermissions), ...server, ...actions]);
    const asked = files('src/pages', /\.tsx?$/).flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/'([a-z]+:[A-Z][A-Za-z]+)'/g)].map((m) => m[1]!));
    expect(asked.length).toBeGreaterThan(40);
    expect(known.has('rate:MaintainChargeCodes') && known.has('org:ReadPartyContacts') && known.has('com:ReadOrderContacts')).toBe(true);
    expect(asked.filter((p) => !known.has(p))).toEqual([]);
  });
});
