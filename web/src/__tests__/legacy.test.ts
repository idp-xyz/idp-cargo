import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { commandSpecs } from '../api/commands';
import { legacyCommands } from '../api/legacy-commands';

// 十之三 N1: the commands the contract does not describe are in legacy-commands.ts, each as its handler takes it: read
// from the Go source here (occurred_at in the handler; ExpectedRevision or ExpectedVersion in the command it makes).

const adapters = [
  '../internal/contexts/rate/internal/adapters/http/cards.go',
  '../internal/contexts/rate/internal/adapters/http/quotes.go',
  '../internal/contexts/rate/internal/adapters/http/chargecodes.go',
  '../internal/contexts/rate/internal/adapters/http/http.go',
  '../internal/contexts/sea/internal/adapters/http/http.go',
  '../internal/contexts/sea/internal/adapters/http/visits.go',
  '../internal/contexts/sea/internal/adapters/http/movements.go',
  '../internal/contexts/fin/internal/adapters/http/http.go',
  '../internal/bootstrap/evidence.go',
];
const go = adapters.map((f) => readFileSync(f, 'utf8')).join('\n');

function handler(name: string): string {
  const start = go.search(new RegExp(`\\nfunc \\([a-z]+ \\*?[A-Za-z]+\\) ${name}\\(`));
  if (start < 0) return '';
  const end = go.indexOf('\nfunc ', start + 1);
  return go.slice(start, end < 0 ? undefined : end);
}

describe('the commands the contract does not describe', () => {
  it('are all in the table, and only they', () => {
    const undescribed = commandSpecs.filter((c) => c.occurredAt === null).map((c) => `${c.method} ${c.path}`).sort();
    expect(legacyCommands.map((c) => `${c.method} ${c.path}`).sort()).toEqual(undescribed);
  });

  it('are in the table as their handlers take them', () => {
    const routes = new Map([...go.matchAll(/HandleFunc\("([A-Z]+) (\/v1\/[^"]+)", [a-z]+\.([A-Za-z]+)\)/g)].map((m) => [`${m[1]} ${m[2]}`, m[3]!]));
    const wrong = legacyCommands.flatMap((c) => {
      const name = routes.get(`${c.method} ${c.path}`);
      if (!name) return [`${c.method} ${c.path}: no handler found`];
      const body = handler(name);
      const occurredAt = /occurred/i.test(body);
      const ifMatch = /Expected(Revision|Version):/.test(body);
      return occurredAt === c.occurredAt && ifMatch === c.ifMatch ? [] : [`${c.method} ${c.path} (${name}): occurred_at ${occurredAt}, If-Match ${ifMatch}`];
    });
    expect(wrong).toEqual([]);
  });
});
