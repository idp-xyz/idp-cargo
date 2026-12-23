// Fails when src/api/schema.ts, get-paths.ts or commands.ts is not what the contract generates now (验收标准_阶段11_界面.md 十 3).
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const dir = mkdtempSync(join(process.env.TMPDIR || tmpdir(), 'api-types-'));
try {
  execFileSync('openapi-typescript', ['../contracts/openapi/cargo.json', '-o', join(dir, 'schema.ts')], { stdio: 'ignore' });
  execFileSync('node', ['scripts/contract-tables.mjs', dir]);
  let stale = 0;
  for (const f of ['schema.ts', 'get-paths.ts', 'commands.ts']) {
    if (readFileSync(join(dir, f), 'utf8') !== readFileSync(join('src/api', f), 'utf8')) {
      console.error(`src/api/${f} is stale: run pnpm api-types`);
      stale++;
    }
  }
  if (stale) process.exit(1);
  console.log('api types match contracts/openapi/cargo.json');
} finally {
  rmSync(dir, { recursive: true, force: true });
}
