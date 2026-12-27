import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import { getJSON } from '../../api/http';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable, type Column } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField, missing } from '../../components/Fields';
import { ProblemView, Tag } from '../../components/ProblemView';
import { DateTime } from '../../components/Values';

// 费用代码 (验收标准_阶段11_界面.md 十一 14): RATE's charge-code catalogue: define, revise at its version, deactivate and
// reactivate. RATE's routes are hand-written (legacy-commands.ts says what they take; their answers are read here).

const f = zhCN.chargeCodes;
export interface ChargeCode {
  code: string;
  name_zh: string;
  name_en: string;
  group: string;
  calculator: string;
  unit: string;
  modes: string[];
  active: boolean;
  version: number;
  set_by?: string;
  set_at?: string;
}
const enc = encodeURIComponent;

export function ChargeCodesPage() {
  const enums = useEnums();
  const allowed = useCan();
  const qc = useQueryClient();
  const [inactive, setInactive] = useState(false);
  const list = useQuery({
    queryKey: ['charge-codes', inactive],
    queryFn: async ({ signal }) => (await getJSON<{ charge_codes?: ChargeCode[] }>(`/v1/charge-codes${inactive ? '?include_inactive=true' : ''}`, signal)).data.charge_codes ?? [],
  });
  const [dialog, setDialog] = useState<null | 'define' | { revise: ChargeCode } | { toggle: ChargeCode }>(null);
  const columns = useMemo<Column<ChargeCode>[]>(
    () => [
      { id: 'code', header: f.cols.code, accessorFn: (r) => r.code },
      { id: 'nameZH', header: f.cols.nameZH, accessorFn: (r) => r.name_zh },
      { id: 'nameEN', header: f.cols.nameEN, accessorFn: (r) => r.name_en },
      { id: 'group', header: f.cols.group, accessorFn: (r) => enums.name('rate.charge_code.group', r.group) },
      { id: 'calculator', header: f.cols.calculator, accessorFn: (r) => enums.name('rate.charge_code.calculator', r.calculator) },
      { id: 'unit', header: f.cols.unit, accessorFn: (r) => (r.unit ? enums.name('rate.charge_code.unit', r.unit) : '') },
      { id: 'modes', header: f.cols.modes, accessorFn: (r) => r.modes.map((m) => enums.name('rate.mode', m)).join(zhCN.sep) },
      { id: 'active', header: f.cols.active, accessorFn: (r) => (r.active ? f.active : f.inactive), cell: (c) => <Tag tone={c.row.original.active ? 'info' : 'neutral'}>{c.row.original.active ? f.active : f.inactive}</Tag> },
      { id: 'version', header: f.cols.version, accessorFn: (r) => r.version, sortFn: 'basic', cell: (c) => <span title={who(c.row.original.set_by)}>{c.row.original.version} · <DateTime at={c.row.original.set_at} dateOnly /></span> },
      {
        id: 'ops', header: '', enableSorting: false, accessorFn: () => '',
        cell: (c) => (
          <div className="flex gap-1">
            {allowed('rate:MaintainChargeCodes') && c.row.original.active && <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ revise: c.row.original })}>{f.revise}</Button>}
            {allowed('rate:MaintainChargeCodes') && (
              <Button variant="outline" className="text-[13px]" onClick={() => setDialog({ toggle: c.row.original })}>{c.row.original.active ? f.deactivate : f.reactivate}</Button>
            )}
          </div>
        ),
      },
    ],
    [enums.ready], // eslint-disable-line react-hooks/exhaustive-deps
  );
  const refresh = () => void qc.invalidateQueries({ queryKey: ['charge-codes'] });
  return (
    <div className="flex flex-col h-full min-h-0 bg-idpxyz-editor">
      <header className="px-4 py-3 border-b border-idpxyz-border flex items-center gap-4">
        <h1 className="text-[18px] font-medium text-idpxyz-textBright">{f.title}</h1>
        <label className="flex items-center gap-2 text-[14px]"><input type="checkbox" checked={inactive} onChange={(e) => setInactive(e.target.checked)} />{f.includeInactive}</label>
        {allowed('rate:MaintainChargeCodes') && (
          <Button variant="default" className="ml-auto h-9 text-[14px] bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => setDialog('define')}>{f.define}</Button>
        )}
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-4">
        {list.isPending ? <LoadingState title={zhCN.states.loading} /> : list.isError ? <ProblemView error={list.error} onRetry={() => void list.refetch()} /> : (
          <DataTable caption={f.title} columns={columns} rows={list.data} rowKey={(r) => r.code}
            csv={{ name: `${f.title}.csv`, header: Object.values(f.cols), cells: (r) => [r.code, r.name_zh, r.name_en, r.group, r.calculator, r.unit, r.modes.join(' '), r.active ? f.active : f.inactive, r.version] }} />
        )}
      </div>
      {dialog && <ChargeCodeCommand dialog={dialog} latest={(code) => list.data?.find((c) => c.code === code)} close={() => setDialog(null)} done={refresh} />}
    </div>
  );
}

// the revision is the code's version as last read (latest): after 重新读取 the dialog moves on to the new one (十一之三 复查 N2)
function ChargeCodeCommand({ dialog, latest, close, done }: { dialog: 'define' | { revise: ChargeCode } | { toggle: ChargeCode }; latest: (code: string) => ChargeCode | undefined; close: () => void; done: () => void }) {
  const enums = useEnums();
  const current = typeof dialog === 'object' ? ('revise' in dialog ? dialog.revise : dialog.toggle) : undefined;
  const [code, setCode] = useState('');
  const [nameZH, setNameZH] = useState(current?.name_zh ?? '');
  const [nameEN, setNameEN] = useState(current?.name_en ?? '');
  const [group, setGroup] = useState(current?.group ?? 'FREIGHT');
  const [calculator, setCalculator] = useState(current?.calculator ?? 'PER_UNIT');
  const [unit, setUnit] = useState(current?.unit ?? 'KG_CHARGEABLE');
  const [mode, setMode] = useState(current?.modes?.[0] ?? 'AIR');
  const common = { open: true, onOpenChange: (o: boolean) => { if (!o) close(); }, onDone: done, onReload: done };
  const body = () => ({ name_zh: nameZH.trim(), name_en: nameEN.trim(), group, calculator, unit: calculator === 'PER_UNIT' ? unit : '', modes: [mode] });
  const fields = (
    <>
      <TextField label={f.fields.nameZH} value={nameZH} onChange={setNameZH} required maxLength={100} />
      <TextField label={f.fields.nameEN} value={nameEN} onChange={setNameEN} required maxLength={100} />
      <SelectField label={f.fields.group} value={group} onChange={setGroup} options={enums.options('rate.charge_code.group')} />
      <SelectField label={f.fields.calculator} value={calculator} onChange={setCalculator} options={enums.options('rate.charge_code.calculator')} />
      {calculator === 'PER_UNIT' && <SelectField label={f.fields.unit} value={unit} onChange={setUnit} options={enums.options('rate.charge_code.unit')} />}
      <SelectField label={f.fields.modes} value={mode} onChange={setMode} options={enums.options('rate.mode')} />
    </>
  );
  if (dialog === 'define')
    return (
      <CommandDialog {...common} title={f.define} path="/v1/charge-codes" body={() => missing([[f.fields.code, code], [f.fields.nameZH, nameZH], [f.fields.nameEN, nameEN]]) ?? { code: code.trim().toUpperCase(), ...body() }}>
        <TextField label={f.fields.code} value={code} onChange={setCode} required maxLength={20} autoFocus />
        {fields}
      </CommandDialog>
    );
  if ('revise' in dialog)
    return (
      <CommandDialog {...common} title={`${f.revise} ${dialog.revise.code}`} path={`/v1/charge-codes/${enc(dialog.revise.code)}/revise`} revision={latest(dialog.revise.code)?.version ?? dialog.revise.version}
        body={() => missing([[f.fields.nameZH, nameZH], [f.fields.nameEN, nameEN]]) ?? body()}>
        {fields}
      </CommandDialog>
    );
  const c = dialog.toggle;
  return (
    <CommandDialog {...common} title={`${c.active ? f.deactivate : f.reactivate} ${c.code}`} path={`/v1/charge-codes/${enc(c.code)}/${c.active ? 'deactivate' : 'reactivate'}`} revision={latest(c.code)?.version ?? c.version} body={() => ({})}>
      <p>{c.name_zh}</p>
    </CommandDialog>
  );
}
