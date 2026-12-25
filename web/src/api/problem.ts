import { zhCN } from '../i18n/zh-CN';
import { stoppingSays } from '../i18n/customs';
import { closableSays } from '../i18n/month-end';

// RFC 9457 problems as the API answers them (internal/foundation/httpapi): a business code, the status and a detail in
// English. The UI shows the code's Chinese; a code it does not know reads "操作被拒绝" with the original detail and the
// correlation id behind a disclosure (验收标准_阶段11_界面.md 十 16).

export interface Problem {
  status: number;
  code: string;
  title?: string;
  detail?: string;
  correlationId?: string;
}

export class ApiError extends Error {
  readonly problem: Problem;
  constructor(problem: Problem) {
    super(problem.detail || problem.title || problem.code);
    this.name = 'ApiError';
    this.problem = problem;
  }
}

/** Reads a problem from a failed answer; a body that is not a problem still gives the status. */
export async function problemOf(res: Response): Promise<Problem> {
  let body: Record<string, unknown> = {};
  try {
    body = (await res.json()) as Record<string, unknown>;
  } catch {
    // not JSON: the status is all there is
  }
  return {
    status: res.status,
    code: typeof body.code === 'string' ? body.code : `HTTP_${res.status}`,
    title: typeof body.title === 'string' ? body.title : undefined,
    detail: typeof body.detail === 'string' ? body.detail : undefined,
    correlationId: (typeof body.correlation_id === 'string' ? body.correlation_id : undefined) ?? res.headers.get('X-Correlation-ID') ?? undefined,
  };
}

/** The refusals whose original names whom screening holds and on which list: compliance reads that on the hold itself,
 * nobody else is told (V2.192's review, M5). */
const withheld = new Set(['CUS_SCREENING_HELD', 'DOC_SCREENING_HELD']);

/** A problem's original as it may be shown: withheld for a screening hold; a release's conditions in Chinese, the
 * screening one without whom it holds; what keeps a job from closing in Chinese too (V2.194). */
export function detailOf(p: Problem): string | undefined {
  if (!p.detail || withheld.has(p.code)) return undefined;
  if (p.code === 'FIN_JOB_NOT_CLOSABLE') return closableSays(p.detail) || p.detail;
  return p.code === 'DOC_RELEASE_BLOCKED' ? stoppingSays(p.detail) || undefined : p.detail;
}

/** The Chinese message for a problem, and whether it is a known one (the original then stays behind a disclosure). */
export function messageOf(p: Problem): { text: string; known: boolean } {
  // FIN names what exactly stands in a fapiao's way inside the detail of its FIN_NOT_FAPIAOABLE (V2.190)
  const exact = p.code === 'FIN_NOT_FAPIAOABLE' ? /\bFIN_FAPIAO_[A-Z_]+\b/.exec(p.detail ?? '')?.[0] : undefined;
  // and of a missing rate, its kind and currencies: "INVOICE USD to CNY at ..." (the review, L5)
  const rate = p.code === 'FIN_RATE_MISSING' ? /\b(ESTIMATE|INVOICE|ACCOUNTING) ([A-Z]{3}) to ([A-Z]{3})\b/.exec(p.detail ?? '') : null;
  if (rate) return { text: zhCN.rateMissing(zhCN.rateKinds[rate[1]!]!, rate[2]!, rate[3]!), known: true };
  const byCode = zhCN.errors[(exact && exact in zhCN.errors ? exact : p.code) as keyof typeof zhCN.errors];
  if (byCode) return { text: byCode, known: true };
  if (p.status === 403) return { text: zhCN.errors.FORBIDDEN, known: true };
  if (p.status === 401) return { text: zhCN.errors.UNAUTHENTICATED, known: true };
  return { text: zhCN.errors.fallback, known: false };
}
