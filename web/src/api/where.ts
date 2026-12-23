import { getPaths } from './get-paths';

// Where a to-do is handled (验收标准_阶段11_界面.md 十 21): the API gives it as text, "GET /v1/consolidations/C-1/workbench"
// or "POST /v1/load-executions/L-1/discrepancies/2/resolve". The UI opens the screen that handles it; until that screen
// is built, a read-only tab with the answer of the nearest GET, saying which version brings the screen.

export type Destination =
  | { kind: 'raw'; get: string; method: 'GET' | 'POST'; action: string; area: string; version: string }
  | { kind: 'text'; text: string; area?: string; version?: string };

/** The screens still to come, by the path's start (六 分版). */
const areas: ReadonlyArray<readonly [prefix: string, area: string, version: string]> = [
  ['/v1/parties', '交易方', 'V2.180'],
  ['/v1/orders', '订单', 'V2.180'],
  ['/v1/shipments', '货票', 'V2.180'],
  ['/v1/consolidations', '集拼', 'V2.181'],
  ['/v1/bookings', '订舱', 'V2.181'],
  ['/v1/ocean-movements', '海运', 'V2.181'],
  ['/v1/load-executions', '仓库作业', 'V2.182'],
  ['/v1/dispatches', '交货', 'V2.182'],
  ['/v1/documents', '单证', 'V2.183'],
  ['/v1/operations', '异常处理', 'V2.184'],
  ['/v1/fin/creditor-invoices', '应付发票', 'V2.185'],
  ['/v1/fin/fapiao', '发票', 'V2.185'],
  ['/v1/export-declarations', '报关', 'V2.186'],
  ['/v1/customs-cases', '报关', 'V2.186'],
  ['/v1/house-manifests', '分舱单', 'V2.186'],
  ['/v1/cargo-releases', '放货', 'V2.186'],
  ['/v1/fin/posting-instructions', '记账', 'V2.187'],
  ['/v1/fin/legal-entities', '财务设置', 'V2.187'],
  ['/v1/screening', '合规筛查', 'V2.188'],
  ['/v1/personal-data-requests', '个人信息请求', 'V2.188'],
  ['/v1/inbound-messages', '入站消息', 'V2.188'],
];

function areaOf(path: string): { area: string; version: string } | undefined {
  const hit = areas.find(([prefix]) => path === prefix || path.startsWith(`${prefix}/`) || path.startsWith(`${prefix}-`));
  return hit ? { area: hit[1], version: hit[2] } : undefined;
}

function matchesTemplate(path: string, template: string): boolean {
  const a = path.split('/');
  const b = template.split('/');
  return a.length === b.length && b.every((seg, i) => (seg.startsWith('{') && seg.endsWith('}') ? a[i] !== '' : seg === a[i]));
}

/** Reports whether path (concrete, no placeholder) is one of the API's GETs. */
export function isReadable(path: string, templates: readonly string[] = getPaths): boolean {
  return !path.includes('{') && templates.some((t) => matchesTemplate(path, t));
}

/** Maps a to-do's where to the place that handles it. */
export function destinationOf(where: string, templates: readonly string[] = getPaths): Destination {
  const text = where.trim();
  const m = /^(GET|POST)\s+(\/v1\/[^\s?]*)(\?\S*)?/.exec(text);
  if (!m) return { kind: 'text', text };
  const method = m[1] as 'GET' | 'POST';
  const path = m[2]!.replace(/\/+$/, '');
  const where_ = areaOf(path);
  if (method === 'GET' && isReadable(path, templates)) {
    return { kind: 'raw', get: path + (m[3] ?? ''), method, action: text, area: where_?.area ?? '', version: where_?.version ?? '' };
  }
  const segs = path.split('/');
  for (let n = segs.length - 1; n > 2; n--) {
    const up = segs.slice(0, n).join('/');
    if (isReadable(up, templates)) {
      return { kind: 'raw', get: up, method, action: text, area: where_?.area ?? '', version: where_?.version ?? '' };
    }
  }
  return { kind: 'text', text, ...where_ };
}
