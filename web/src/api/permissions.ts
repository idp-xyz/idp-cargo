// What the person may do, as the server decides it (internal/foundation/identity): "<context>:<Action>", "<context>:*"
// or "*" grants an action, except an action granted by name only, which only "<context>:<Action>" itself grants. The
// UI hides what the person may not do; the server still checks every call (验收标准_阶段11_界面.md 十 7).

export interface Grants {
  permissions: readonly string[];
  namedActions: readonly string[];
}

/** Reports whether grants allow action in context ("fin", "PlaceCreditHold"), or a permission "fin:PlaceCreditHold". */
export function can(grants: Grants, contextOrPermission: string, action?: string): boolean {
  const [ctx, act] = action === undefined ? splitPermission(contextOrPermission) : [contextOrPermission, action];
  const own = `${ctx}:${act}`;
  if (grants.permissions.includes(own)) return true;
  if (grants.namedActions.includes(own)) return false;
  return grants.permissions.includes(`${ctx}:*`) || grants.permissions.includes('*');
}

function splitPermission(p: string): [string, string] {
  const i = p.indexOf(':');
  return i < 0 ? [p, ''] : [p.slice(0, i), p.slice(i + 1)];
}
