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
