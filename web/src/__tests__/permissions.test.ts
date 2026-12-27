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
    // and the actions the authorizer itself names for a context: Authorize(ctx, "org", tenant, actor, "ApproveRole")
    // or by the platform's own constant: allowedInbound(ctx, …, "evt", ActionResolveInboundMessages, false)
    const platform = files('../internal/bootstrap', /\.go$/).map((f) => readFileSync(f, 'utf8')).join('\n');
    const named = new Map([...platform.matchAll(/\b(Action[A-Za-z]+)\s*=\s*"([A-Z][A-Za-z]+)"/g)].map((m) => [m[1]!, m[2]!]));
    const authorized = [
      ...[...platform.matchAll(/Authorize(?:Named)?\(ctx, "([a-z]+)", [^"\n]*"([A-Z][A-Za-z]+)"\)/g)].map((m) => `${m[1]!}:${m[2]!}`),
      ...[...platform.matchAll(/"([a-z]+)", (Action[A-Za-z]+), (?:true|false)\)/g)].map((m) => `${m[1]!}:${named.get(m[2]!) ?? ''}`),
    ];
    const checked = new Set([...server, ...actions, ...authorized]);
    // V2.196: a command's permission in the contract is one the server checks, not the command's own name (it was, for the
    // settings of FIN and SEA, a week's review and a split house)
    expect(commandSpecs.filter((c) => /^[a-z]+:/.test(c.permission) && !checked.has(c.permission)).map((c) => `${c.path} ${c.permission}`)).toEqual([]);
    const known = new Set([...checked, ...Object.values(getPermissions)]);
    const asked = files('src/pages', /\.tsx?$/).flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/'([a-z]+:[A-Z][A-Za-z]+)'/g)].map((m) => m[1]!));
    expect(asked.length).toBeGreaterThan(40);
    expect(known.has('rate:MaintainChargeCodes') && known.has('org:ReadPartyContacts') && known.has('com:ReadOrderContacts')).toBe(true);
    expect(asked.filter((p) => !known.has(p))).toEqual([]);
  });
});

// V2.196 (二十七 15; V2.180's review, L6): a page that sends a command asks for that command's own permission, the one the
// contract names. Read from the sources: every CommandDialog's path, its template's values left open, is matched with the
// contract's commands; the command's permission must be asked for in the file that sends it, in one it imports from
// or in one that imports it. A path this cannot read is listed here by hand, so that a new one is looked at.
const byHand: Record<string, string[]> = {
  'shipments.tsx: open.path': ['/v1/shipments/x/consol-attachments', '/v1/shipments/x/consol-detachments'],
  'documents.tsx: `/v1/orders/${enc(orderId)}/party-locks${open === \'unlock\' ? \'/release\' : \'\'}`': ['/v1/orders/x/party-locks', '/v1/orders/x/party-locks/release'],
  'connections.tsx: path(x, what)': ['/v1/inbound-connections/x/stop', '/v1/inbound-connections/x/start', '/v1/inbound-connections/x/rotate-key'],
  'split.tsx: paths[kind]': ['/v1/operations/short-ship', '/v1/operations/replan-offloaded'],
  'onboardings.tsx: stepPath(x, what)': ['/v1/onboardings/x/confirm', '/v1/onboardings/x/withdraw'],
  // the four sets of settings share their dialogs, their permissions by the set's module
  ...Object.fromEntries([['`${set.base}-changes`', ''], ["changePath(set, change, 'approve')", '/x/approve'], ['changePath(set, change, what)', '/x/refuse', '/x/cancel']].map(([e, ...rest]) => [`rules.tsx: ${e}`, ['fin/settings', 'sea-settings', 'phy-settings', 'evt-settings'].flatMap((s) => rest.map((r) => `/v1/${s}-changes${r}`))])),
  'rules.tsx: `${set.base}-changes/${enc(open)}/review-self-approval`': ['/v1/fin/settings-changes/x/review-self-approval', '/v1/sea-settings-changes/x/review-self-approval'],
};

describe('the command each dialog sends', () => {
  const OPEN = '\u0001'; // a value the template fills in
  /** The template literals of a source, `${…}` nested as written. */
  const templates = (t: string): string[] => {
    const out: string[] = [];
    for (let i = 0; i < t.length; i++) {
      if (t[i] !== '`') continue;
      let j = i + 1;
      for (let depth = 0; j < t.length && (depth > 0 || t[j] !== '`'); j++) {
        if (t[j] === '$' && t[j + 1] === '{' && depth === 0) { depth = 1; j++; } else if (depth > 0 && t[j] === '{') depth++;
        else if (depth > 0 && t[j] === '}') depth--;
      }
      out.push(t.slice(i + 1, j));
      i = j;
    }
    return out;
  };
  const until = (t: string, from: number): number => {
    let j = from;
    for (let depth = 1; depth > 0 && j < t.length; j++) if (t[j] === '{') depth++; else if (t[j] === '}') depth--;
    return j;
  };
  const filled = (t: string, known: Record<string, string>): string => {
    let out = '';
    for (let i = 0; i < t.length; i++) {
      if (t[i] === '$' && t[i + 1] === '{') { const j = until(t, i + 2); out += known[t.slice(i + 2, j - 1).trim()] ?? OPEN; i = j - 1; } else out += t[i];
    }
    return out;
  };
  /** An action asked for with its context apart: `${set.module}:ApproveSettings`, or of a case, by its role too. */
  const asksOtherwise = (t: string, permission: string) => {
    const [context, name] = permission.split(':');
    return t.includes(`.module}:${name}\``) || (context === 'evt' && /\bmayDo\(/.test(t) && t.includes(`, '${name}', `));
  };
  const escaped = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

  // What it proves, and what it does not (V2.196's review, L11): the permission is asked for in the file of the button, or in
  // one it imports or that imports it; not that this very button asks for it. And (above) a contract's permission is one some
  // code of the server checks; not that this very command does. The walks press the buttons with the roles' own rights.
  it('asks for the permission the contract names', async () => {
    const { readdirSync, readFileSync } = await import('node:fs');
    const { join, basename } = await import('node:path');
    const { commandSpecs } = await import('../api/commands');
    const files = (dir: string): string[] => readdirSync(dir, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? files(join(dir, e.name)) : /\.tsx?$/.test(e.name) ? [join(dir, e.name)] : []));
    const all = files('src/pages');
    const text = new Map(all.map((f) => [f, readFileSync(f, 'utf8')]));
    const imports = (f: string, g: string) => new RegExp(`from '[^']*/${escaped(basename(g).replace(/\.tsx?$/, ''))}'`).test(text.get(f)!);
    const near = new Map(all.map((f) => [f, all.filter((g) => g === f || imports(f, g) || imports(g, f))]));
    const matches = (path: string) => commandSpecs.filter((s) => {
      const a = s.path.split('/');
      const b = path.split('?')[0]!.split('/');
      return a.length === b.length && a.every((x, i) => (x.startsWith('{') ? b[i] !== '' : b[i]!.includes(OPEN) ? new RegExp(`^${b[i]!.split(OPEN).map(escaped).join('.+')}$`).test(x) : x === b[i]));
    });
    const unread: string[] = [];
    const wrong: string[] = [];
    const seen = new Set<string>();
    for (const f of all) {
      const t = text.get(f)!;
      const known: Record<string, string> = {};
      const helpers: Record<string, string> = {}; // const path = (job, rest) => `/v1/fin/jobs/${enc(job)}/${rest}`
      for (const m of t.matchAll(/(?:const|let) (\w+) = (?=`)/g)) known[m[1]!] = filled(templates(t.slice(m.index + m[0].length))[0]!, known);
      for (const m of t.matchAll(/const (\w+) = \([^()]*?(\w+): [^():,]+\)(?:: string)? => (?=`)/g)) helpers[m[1]!] = filled(templates(t.slice(m.index + m[0].length))[0]!, { ...known, [m[2]!]: `${OPEN}last` });
      // FIN's policy page hands its dialogs the legal entity's path: {...command('exchange-rates')}
      if (/command: \(rest\) => \(\{ path: `/.test(t)) helpers.command = `/v1/fin/legal-entities/${OPEN}/${OPEN}last`;
      for (const m of t.matchAll(/\bpath=(?:"([^"]*)"|\{)|\{\.\.\.(?=command\()/g)) {
        const e = m[1] ? '' : t.slice(m.index + m[0].length, until(t, m.index + m[0].length) - 1).trim();
        const words = [...e.matchAll(/'([^'\s]+)'/g)].map((x) => x[1]!);
        if (e === 'path') continue; // a dialog handed its path: read where it is handed
        const called = /^(\w+)\((?:.*,\s*)?(.*)\)$/s.exec(e);
        const helper = called ? helpers[called[1]!] : undefined;
        const tails = called ? [...templates(called[2]!).map((x) => filled(x, {})), ...[...called[2]!.replace(/`[^`]*`/g, '').matchAll(/'([^']+)'/g)].map((x) => x[1]!)] : [];
        const paths = m[1] ? [m[1]] : byHand[`${basename(f)}: ${e}`] ?? (helper?.endsWith(`${OPEN}last`) ? tails.map((x) => helper.slice(0, -5) + x) : [known[e] ?? '', ...templates(e).map((x) => filled(x, known)), ...words]).filter((x) => x.startsWith('/v1/'));
        if (paths.length === 0 || paths.some((x) => matches(x).length === 0)) { unread.push(`${basename(f)}: ${e || m[1]}`); continue; }
        for (const x of paths) {
          const specs = matches(x).filter((s) => s.permission !== ''); // the hand-written routes name none in the contract
          const asked = specs.filter((s) => near.get(f)!.some((g) => text.get(g)!.includes(`'${s.permission}'`) || asksOtherwise(text.get(g)!, s.permission)));
          for (const s of matches(x).length === 1 ? specs : asked) seen.add(s.path);
          if (specs.length > 0 && asked.length === 0) wrong.push(`${f}: ${specs.map((s) => `${s.path} ${s.permission}`).join(' or ')}`);
        }
      }
    }
    expect(wrong).toEqual([]);
    expect(seen.size).toBeGreaterThan(200);
    expect(unread).toEqual([]);
  });
});
