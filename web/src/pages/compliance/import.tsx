import { useId, useRef, useState } from 'react';
import { Button } from '@idpxyz/ui-primitives';
import { serverNow } from '../../api/clock';
import { useEnums } from '../../api/enums';
import { zhCN } from '../../i18n/zh-CN';
import { download, toCSV } from '../../lib/csv';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { DateTimeField, Field, SelectField, TextField, missing } from '../../components/Fields';
import { localInstant, localValue } from '../../components/Lists';
import { readList, tooLarge, type ListEntry, type ListFile } from './list-file';
import { enc, type ScreeningList } from './shared';

// A list imported from a file (验收标准_阶段11_界面.md 二十七 3): the browser reads it, shows how many entries it holds and the
// first of them, and names every wrong row by its line; it is sent only when every row is right. Another compliance
// person makes the version active.

const t = zhCN.screening.import;
const SHOWN = 5;
const SHOWN_PROBLEMS = 20;

const isWeb = (v: string) => /^https?:\/\/\S+$/.test(v) && [...v].length <= 500;

export function ImportDialog({ list, taken = [], onClose, onDone }: { list?: ScreeningList; taken?: readonly string[]; onClose: () => void; onDone: (version: number) => void }) {
  const enums = useEnums();
  const [x, setX] = useState({ id: '', kind: '', title: '', source: (list?.versions ?? []).at(-1)?.source_url ?? '', retrieved: localValue(serverNow()) });
  const set = (patch: Partial<typeof x>) => setX((was) => ({ ...was, ...patch }));
  const [file, setFile] = useState<ListFile | null>(null);
  const [reading, setReading] = useState(false);
  const choice = useRef(0);
  const fileId = useId();
  const choose = async (chosen: File | undefined) => {
    const mine = ++choice.current;
    setFile(null);
    setReading(!!chosen);
    if (!chosen) return;
    const read = await readList(chosen).catch((): ListFile => ({ sha256: '', entries: [], problems: [], error: t.unreadable }));
    if (mine !== choice.current) return;
    setFile(read);
    setReading(false);
  };
  const id = list?.list_id ?? x.id.trim();
  const body = (): Record<string, unknown> | string => {
    if (!list) {
      const m = missing([[t.id, x.id], [t.kind, x.kind], [t.name, x.title]]);
      if (m) return m;
      if (!/^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$/.test(id)) return t.idWrong;
      if (taken.includes(id)) return t.idTaken;
    }
    if (!isWeb(x.source.trim())) return t.sourceWrong;
    const at = localInstant(x.retrieved);
    if (!at) return zhCN.command.required(t.retrieved);
    if (Date.parse(at) > Date.parse(serverNow())) return t.retrievedLater;
    if (reading) return t.reading;
    if (!file) return zhCN.command.required(t.file);
    if (file.error) return file.error;
    if (file.problems.length > 0) return t.wrong(file.problems.length);
    const out = { kind: list?.kind ?? x.kind, title: list?.title ?? x.title.trim(), source_url: x.source.trim(), retrieved_at: at, sha256: file.sha256, entries: file.entries };
    return tooLarge(out) ? t.tooLarge : out;
  };
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) onClose(); }} title={list ? t.titleOf(list.title ?? '') : t.title} description={t.note} submitLabel={t.submit}
      path={`/v1/screening-lists/${enc(id)}/versions`} body={body} keptAs={(b) => t.kept(String(b.title ?? ''), (b.entries as unknown[] | undefined)?.length ?? 0)} keptFor={list ? undefined : 'a new screening list'}
      onDone={(a) => onDone((a.data as { version?: number } | undefined)?.version ?? 1)}>
      {!list && (
        <>
          <TextField label={t.id} hint={t.idHint} value={x.id} onChange={(v) => set({ id: v })} required maxLength={64} />
          <SelectField label={t.kind} value={x.kind} onChange={(v) => set({ kind: v })} empty="" options={enums.options('cus.screening.list_kind')} />
          <TextField label={t.name} value={x.title} onChange={(v) => set({ title: v })} required maxLength={200} />
        </>
      )}
      <TextField label={t.source} hint={t.sourceHint} value={x.source} onChange={(v) => set({ source: v })} required maxLength={500} />
      <DateTimeField label={t.retrieved} value={x.retrieved} onChange={(v) => set({ retrieved: v })} />
      <Field label={t.file} hint={t.fileHint} id={fileId}>
        <input id={fileId} type="file" accept=".csv,text/csv" className="text-[14px]" aria-describedby={`${fileId}-hint`} onChange={(e) => void choose(e.target.files?.[0])} />
        <div><Button type="button" variant="outline" className="text-[13px]" onClick={() => download(t.templateName, toCSV(t.columns, [t.sample]))}>{t.template}</Button></div>
      </Field>
      {reading && <p role="status">{t.reading}</p>}
      {file && <Read file={file} />}
    </CommandDialog>
  );
}

function Read({ file }: { file: ListFile }) {
  if (file.error) return <p role="alert" className="text-red-800">{file.error}</p>;
  if (file.problems.length > 0)
    return (
      <div role="alert" className="text-red-800">
        <p>{t.wrong(file.problems.length)}</p>
        <ul className="list-disc pl-5 text-[13px]">
          {file.problems.slice(0, SHOWN_PROBLEMS).map((p) => <li key={p.line}>{t.line(p.line, p.what)}</li>)}
        </ul>
        {file.problems.length > SHOWN_PROBLEMS && <p className="text-[13px]">{t.moreProblems(file.problems.length - SHOWN_PROBLEMS)}</p>}
      </div>
    );
  return (
    <div className="flex flex-col gap-2">
      <p role="status" className="break-all">{t.read(file.entries.length, file.sha256)}</p>
      <DataTable<ListEntry> caption={t.preview} rows={file.entries.slice(0, SHOWN)} rowKey={(_, i) => String(i)}
        columns={[
          { id: 'name', header: t.previewCols.name, enableSorting: false, accessorFn: (e) => e.name },
          { id: 'aliases', header: t.previewCols.aliases, enableSorting: false, accessorFn: (e) => (e.aliases ?? []).join(zhCN.sep) },
          { id: 'identifiers', header: t.previewCols.identifiers, enableSorting: false, accessorFn: (e) => (e.identifiers ?? []).join(zhCN.sep) },
          { id: 'country', header: t.previewCols.country, enableSorting: false, accessorFn: (e) => e.country ?? '' },
        ]} />
    </div>
  );
}
