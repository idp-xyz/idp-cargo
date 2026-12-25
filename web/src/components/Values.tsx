import { useQuery } from '@tanstack/react-query';
import { getJSON } from '../api/http';
import { zhCN } from '../i18n/zh-CN';

// How values read (验收标准_阶段11_界面.md 四 1, 6, 11): an unset value says so (never 0 or blank), amounts by their
// currency's digits, quantities with their unit, times with their zone and what they are (planned, estimated, actual).

const v = zhCN.values;

/** Who the worker's own checks and holds are recorded by (bootstrap.WorkerActor). */
export const workerActor = 'cargo-worker';

/** Whether a time is set: Go answers an unset one as the year 1. */
export const isSet = (at?: string | null): at is string => !!at && !at.startsWith('0001');

export function Unset() {
  return <span className="text-idpxyz-textMuted">{v.unset}</span>;
}

/** A time in China time, with its zone, as words; what is no time as it is, and nothing for an unset or zero one. */
export function timeText(at?: string | null, dateOnly?: boolean): string {
  if (!at || at.startsWith('0001-01-01')) return '';
  const d = new Date(at);
  if (Number.isNaN(d.getTime())) return at;
  return dateOnly
    ? d.toLocaleDateString('zh-CN', { timeZone: 'Asia/Shanghai' })
    : `${d.toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })} ${v.chinaTime}`;
}

/** A time in China time, with its zone; an unset or zero time (0001-01-01) is "未登记". */
export function DateTime({ at, kind, dateOnly }: { at?: string | null; kind?: 'planned' | 'estimated' | 'actual'; dateOnly?: boolean }) {
  const text = timeText(at, dateOnly);
  if (!at || !text) return <Unset />;
  if (Number.isNaN(new Date(at).getTime())) return <span>{text}</span>;
  return (
    <time dateTime={at} className="whitespace-nowrap">
      {kind ? `${v.timeKind[kind]} ` : ''}
      {text}
    </time>
  );
}

type Currency = { code?: string; minor_digits?: number };
export const currenciesQuery = {
  queryKey: ['reference', 'currencies'],
  queryFn: async ({ signal }: { signal: AbortSignal }) => (await getJSON<{ items?: Currency[] }>('/v1/reference/currencies', signal)).data,
  staleTime: Infinity,
};

/** An amount (a decimal string as the API gives it) in its currency's digits, with the currency code. */
export function Money({ amount, currency }: { amount?: string | null; currency?: string | null }) {
  const q = useQuery(currenciesQuery);
  if (amount === undefined || amount === null || amount === '' || !currency) return <Unset />;
  const digits = q.data?.items?.find((c) => c.code === currency)?.minor_digits ?? 2;
  return <span className="tabular-nums whitespace-nowrap">{formatAmount(amount, digits)} {currency}</span>;
}

/** Formats a decimal string with thousands separators and the given digits, without going through a float. */
export function formatAmount(amount: string, digits: number): string {
  const m = /^(-?)(\d+)(?:\.(\d+))?$/.exec(amount.trim());
  if (!m) return amount;
  const int = m[2]!.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  const frac = (m[3] ?? '').padEnd(digits, '0').slice(0, Math.max(digits, (m[3] ?? '').replace(/0+$/, '').length));
  return `${m[1]}${int}${digits > 0 || frac ? `.${frac}` : ''}`;
}

/** A quantity with its unit (kg, CBM, pieces...), the unit's Chinese name from the dictionary when known. */
export function Quantity({ value, unit }: { value?: string | number | null; unit: string }) {
  if (value === undefined || value === null || value === '') return <Unset />;
  return (
    <span className="tabular-nums whitespace-nowrap">
      {value} {v.units[unit as keyof typeof v.units] ?? unit}
    </span>
  );
}

/** A code with its Chinese name: 有效（ACTIVE）. */
export function Coded({ name, code }: { name: string; code?: string | null }) {
  if (!code) return <Unset />;
  return <span title={code}>{name === code ? code : name}</span>;
}
