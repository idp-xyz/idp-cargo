import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

// The design rules a reader cannot see in one file (验收标准_阶段11_界面.md 十 8, 四 9, 十之三 M6, M7): every visible
// string of the UI's own code is in the dictionary, so no Chinese text is written elsewhere in src (comments aside); and
// no text of the UI's own code is under 12px.

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name);
    if (e.isDirectory()) return e.name === '__tests__' || e.name === 'i18n' ? [] : sources(p);
    return /\.(ts|tsx)$/.test(e.name) && !/schema\.ts$|get-paths\.ts$|commands\.ts$/.test(e.name) ? [p] : [];
  });
}

/** The code without its comments (a line comment ends at the line's end; "//" inside a string is rare here). */
function code(text: string): string {
  return text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/(^|[^:'"`])\/\/.*$/gm, '$1');
}

const files = sources('src');

describe('the design rules', () => {
  it('reads the UI’s sources', () => expect(files.length).toBeGreaterThan(15));

  it('keeps every Chinese string in the dictionary', () => {
    const found = files.flatMap((f) =>
      code(readFileSync(f, 'utf8'))
        .split('\n')
        .map((line, i) => [line, i] as const)
        .filter(([line]) => /[\u3000-\u303f\u4e00-\u9fff\uff00-\uffef]/.test(line))
        .map(([line, i]) => `${f}:${i + 1}: ${line.trim()}`),
    );
    expect(found).toEqual([]);
  });

  // a page's own tab goes to its address in the same place of the history, and its work tab with it (V2.199, 阶段12 六 8)
  it('changes a page’s own tab in place', () => {
    const own = files.flatMap((f) => readFileSync(f, 'utf8').split('\n').filter((l) => /(onTab=\{|const setTab = ).*navigate\(/.test(l)).map((l) => `${f}: ${/replace: true/.test(l)}`));
    expect(own.length).toBeGreaterThan(5);
    expect(own.filter((l) => l.endsWith('false'))).toEqual([]);
  });

  it('writes no text under 12px', () => {
    const small = files.flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/text-\[(\d+)px\]/g)].filter((m) => Number(m[1]) < 12).map((m) => `${f}: ${m[0]}`));
    expect(small).toEqual([]);
  });
});
