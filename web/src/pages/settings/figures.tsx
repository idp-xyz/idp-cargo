import { useId } from 'react';
import { zhCN } from '../../i18n/zh-CN';
import { TextField } from '../../components/Fields';
import { majorText, minorOf } from '../../components/Lists';
import type { FigureOf, Item, ItemValue, Scope } from './rules';

// The figures of PHY's and EVT's settings as people say them (验收标准_阶段11_界面.md 二十六 7, 8): a tolerance in per cent,
// not basis points; a floor in kilograms; a time in days, hours and minutes, not minutes alone. The catalogue says each
// value's unit and most; the least is one of the unit, so a zero never stands for "not set".

const f = zhCN.settings.figure;

export type Unit = 'percent' | 'kilograms' | 'minutes' | 'other';

/** The unit of a figure, by the catalogue's words ("basis points of the planned weight"). */
export function unitOf(unit = ''): Unit {
  return unit.startsWith('basis points') ? 'percent' : unit === 'kilograms' ? 'kilograms' : unit === 'minutes' ? 'minutes' : 'other';
}

/** Minutes as days, hours and minutes: 1530 is 1 day 1 hour 30 minutes. */
export function durationText(minutes: number): string {
  const [d, h, m] = [Math.floor(minutes / 1440), Math.floor((minutes % 1440) / 60), minutes % 60];
  return [d > 0 ? f.days_(d) : '', h > 0 ? f.hours_(h) : '', m > 0 || minutes === 0 ? f.minutes_(m) : ''].filter(Boolean).join(' ');
}

/** A figure in its unit, as people read it. */
export function figureText(n: number, unit?: string): string {
  switch (unitOf(unit)) {
    case 'percent': return `${majorText(n, 2).replace(/\.?0+$/, '')}%`;
    case 'kilograms': return f.kg(n);
    case 'minutes': return durationText(n);
    default: return f.raw(n, unit ?? '');
  }
}

/** The parts of a time as typed, "days:hours:minutes"; an empty one counts as none. */
export const durationParts = (text: string): [string, string, string] => {
  const [d = '', h = '', m = ''] = text.split(':');
  return [d, h, m];
};

const whole = (text: string): number | null => (/^\d{1,9}$/.test(text.trim()) ? Number(text.trim()) : null);

const what = (unit?: string) => ({ percent: f.percent, kilograms: f.kilograms, minutes: f.minutes, other: f.other(unit ?? '') })[unitOf(unit)];

/** The figure typed for a value, in its unit; what is wrong with it otherwise. */
export function figureOf(text: string, v: ItemValue, item: Item): number | string {
  const unit = unitOf(v.param_unit);
  const label = f.of(item.title_zh ?? item.key ?? '', what(v.param_unit));
  let n: number | null;
  if (unit === 'minutes') {
    const parts = durationParts(text);
    if (parts.every((p) => !p.trim())) return zhCN.command.required(label);
    const [d, h, m] = parts.map((p) => (p.trim() ? whole(p) : 0));
    n = d === null || h === null || m === null ? null : d! * 1440 + h! * 60 + m!;
    if (n === null) return f.whole(label);
  } else {
    const t = text.trim().replace(/[%\uff05]$/, '').trim();
    if (!t) return zhCN.command.required(label);
    n = unit === 'percent' ? minorOf(t, 2) : whole(t);
    if (n === null) return unit === 'percent' ? f.wrong(label) : f.whole(label);
  }
  if (n < 1) return f.least(label, figureText(1, v.param_unit));
  return v.param_max && n > v.param_max ? f.most(label, figureText(v.param_max, v.param_unit)) : n;
}

/** How PHY and EVT take a figure: an integer of the unit, as param. */
export function useParams(): { figureOf: FigureOf } {
  return { figureOf: (item, v, text) => { const n = figureOf(text, v, item); return typeof n === 'string' ? n : { param: n }; } };
}

/** The field of a figure, in the unit people use. */
export function ParamField({ item, value, text, onChange }: { item: Item; value: ItemValue; scope: Scope; text: string; onChange: (text: string) => void }) {
  const unit = unitOf(value.param_unit);
  const label = f.of(item.title_zh ?? item.key ?? '', what(value.param_unit));
  const max = figureText(value.param_max ?? 0, value.param_unit);
  if (unit === 'minutes') return <DurationField label={label} hint={value.param_max ? f.durationHint(max) : undefined} text={text} onChange={onChange} />;
  return <TextField label={label} hint={!value.param_max ? undefined : unit === 'percent' ? f.percentHint(max) : f.wholeHint(max)} value={text} onChange={onChange} required maxLength={12} />;
}

function DurationField({ label, hint, text, onChange }: { label: string; hint?: string; text: string; onChange: (text: string) => void }) {
  const id = useId();
  const parts = durationParts(text);
  return (
    <div role="group" aria-labelledby={id} className="grid grid-cols-[120px_1fr] items-start gap-x-3 gap-y-1">
      <span id={id} className="text-[14px] text-idpxyz-text pt-1.5">{label}</span>
      <div className="flex flex-col gap-1">
        <div className="flex flex-wrap gap-3">
          {[f.days, f.hours, f.minute].map((unit, i) => (
            <label key={unit} className="flex items-center gap-1 text-[14px]">
              <input inputMode="numeric" maxLength={6} value={parts[i]} onChange={(e) => onChange(parts.map((p, j) => (j === i ? e.target.value.replace(/:/g, '') : p)).join(':'))}
                className="h-9 w-20 rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-2 text-[14px]" />
              {unit}
            </label>
          ))}
        </div>
        {hint && <span className="text-[13px] text-idpxyz-textMuted">{hint}</span>}
      </div>
    </div>
  );
}
