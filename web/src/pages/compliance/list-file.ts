import { zhCN } from '../../i18n/zh-CN';

// A screening list's file (验收标准_阶段11_界面.md 二十七 3): read by the browser, its SHA-256 taken from the bytes as they are,
// its rows turned into entries as CUS takes them. Every wrong row is named by its line; with one wrong nothing is sent.

const t = zhCN.screening.import;

export interface ListEntry { name: string; aliases?: string[]; identifiers?: string[]; country?: string; raw?: string }
export interface ListProblem { line: number; what: string }
export interface ListFile { sha256: string; entries: ListEntry[]; problems: ListProblem[]; error?: string }

export const MAX_ENTRIES = 20_000;
/** The body the API takes for an import (cus/internal/adapters/http/routes.go), with room for the rest of the command. */
export const MAX_BODY = (16 << 20) - 4096;

type Field = keyof ListEntry;
/** The sample's columns, the name last: it is never blank, so no cell of a row is left out, and a comma out of quotes always
 *  gives one cell too many (V2.196's second recheck, R1 and R2). A file may have them in any order. */
const order: readonly Field[] = ['aliases', 'identifiers', 'country', 'raw', 'name'];
/** The columns by their Chinese names (the sample's) and by CUS's own. */
const columns: Record<string, Field> = Object.fromEntries(order.flatMap((f, i) => [[t.columns[i]!, f], [f, f]]));

const long = (s: string, n: number) => [...s].length > n;

/** A CSV's rows with the line each starts on (RFC 4180: a quoted cell may hold commas, quotes and line breaks). */
export function rowsOf(text: string): { rows: Array<{ line: number; cells: string[] }>; unclosed?: number } {
  const rows: Array<{ line: number; cells: string[] }> = [];
  let cells: string[] = [];
  let cell = '';
  let quoted = false;
  let line = 1;
  let start = 1;
  let opened = 1;
  const endRow = () => {
    cells.push(cell);
    if (cells.some((c) => c.trim() !== '')) rows.push({ line: start, cells });
    cells = [];
    cell = '';
  };
  for (let i = 0; i < text.length; i++) {
    const c = text[i]!;
    if (quoted) {
      if (c === '"' && text[i + 1] === '"') { cell += '"'; i++; } else if (c === '"') quoted = false;
      else { cell += c; if (c === '\n') line++; }
    } else if (c === '"' && cell.trim() === '') { quoted = true; cell = ''; opened = line; } else if (c === ',') { cells.push(cell); cell = ''; } else if (c === '\n') { endRow(); line++; start = line; } else if (c !== '\r') cell += c;
  }
  if (quoted) return { rows, unclosed: opened };
  if (cell !== '' || cells.length > 0) endRow();
  return { rows };
}

/** One cell's several names, apart by a semicolon, the Chinese full-width one too. */
const parts = (s: string): string[] => [...new Set(s.split(/[;\uFF1B]/).map((x) => x.trim()).filter(Boolean))];

/** A number a spreadsheet rewrote (9.13101E+17): its last digits are gone (V2.196's review, L12). */
const rewritten = /^\d(\.\d+)?E\+\d+$/i;

const blankFirst = (c: string) => /^\s+\S/.test(c);

/** The entries of a list's text, or what is wrong with it. */
export function entriesOf(text: string): Omit<ListFile, 'sha256'> {
  const { rows, unclosed } = rowsOf(text.replace(/^\uFEFF/, ''));
  const failed = (error: string) => ({ entries: [], problems: [], error });
  if (unclosed) return failed(t.line(unclosed, t.problems.quote));
  const [head, ...body] = rows;
  if (!head) return failed(t.empty);
  const names = head.cells.map((c) => c.trim());
  const fields = names.map((n) => columns[n.toLowerCase()]);
  const unknown = names.filter((n, i) => n !== '' && !fields[i]);
  if (!fields.includes('name')) return failed(t.noName);
  if (unknown.length > 0) return failed(t.unknownColumn(unknown.join(zhCN.sep)));
  const twice = fields.findIndex((f, i) => f && fields.indexOf(f) !== i);
  if (twice >= 0) return failed(t.sameColumn(names[twice]!));
  if (body.length === 0) return failed(t.empty);
  if (body.length > MAX_ENTRIES) return failed(t.tooMany(body.length));
  // a file with a blank after every comma is written so: there a blank says nothing
  const spaced = head.cells.length > 1 && head.cells.slice(1).every(blankFirst);
  /** The cell after a name or its aliases that begins with a blank: "SMITH, JOHN" out of quotes, cut at its comma. */
  const cut = (c: string, i: number, cells: string[]) => (fields[i - 1] === 'name' || fields[i - 1] === 'aliases') && blankFirst(c) && cells[i - 1]!.trim() !== '';
  const entries: ListEntry[] = [];
  const problems: ListProblem[] = [];
  for (const { line, cells } of body) {
    const of = (f: Field) => cells[fields.indexOf(f)]?.trim() ?? '';
    const e = { name: of('name'), aliases: parts(of('aliases')), identifiers: parts(of('identifiers')), country: of('country').toUpperCase(), raw: of('raw') };
    const p = t.problems;
    // another number of cells than the head: a comma that should be in quotes has moved the rest, or blank ones left out hide
    // that one has (V2.196's review, M4, and its recheck, N2). One cell alone has no comma: spreadsheets leave the blank ones out.
    const wrong = (cells.length !== head.cells.length && cells.length > 1) || cells.some((c, i) => c.trim() !== '' && !fields[i]) ? p.cells
      // SMITH, JOHN,,,US has as many cells as the head when one blank cell is left out: the blank after the comma tells
      : !spaced && cells.some(cut) ? p.space
      : !e.name ? p.name : long(e.name, 500) ? p.nameLong
      : e.aliases.length > 50 ? p.aliases : e.aliases.some((a) => long(a, 500)) ? p.aliasLong
      : e.identifiers.length > 50 ? p.ids : e.identifiers.some((i) => long(i, 64)) ? p.idLong : e.identifiers.some((i) => rewritten.test(i)) ? p.idNumber
      : e.country && !/^[A-Z]{2}$/.test(e.country) ? p.country
      : long(e.raw, 4000) ? p.rawLong : '';
    if (wrong) problems.push({ line, what: wrong });
    else entries.push({ name: e.name, ...(e.aliases.length ? { aliases: e.aliases } : {}), ...(e.identifiers.length ? { identifiers: e.identifiers } : {}), ...(e.country ? { country: e.country } : {}), ...(e.raw ? { raw: e.raw } : {}) });
  }
  return { entries, problems };
}

/** The text of a file: UTF-8, else GB18030 (Excel's CSV in Chinese Windows); null when it is neither, or no text. */
export function textOf(bytes: Uint8Array): string | null {
  for (const encoding of ['utf-8', 'gb18030']) {
    try {
      const text = new TextDecoder(encoding, { fatal: true }).decode(bytes);
      return text.includes('\0') ? null : text;
    } catch {
      /* not in this encoding */
    }
  }
  return null;
}

export async function readList(file: Blob): Promise<ListFile> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
  const sha256 = Array.from(digest, (b) => b.toString(16).padStart(2, '0')).join('');
  const text = textOf(bytes);
  if (text === null) return { sha256, entries: [], problems: [], error: t.unreadable };
  return { sha256, ...entriesOf(text) };
}

/** Whether an import's body is too large for the API: counted in bytes, as sent. */
export const tooLarge = (body: unknown): boolean => new TextEncoder().encode(JSON.stringify(body)).length > MAX_BODY;
