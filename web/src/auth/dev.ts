import { ApiError, problemOf } from '../api/problem';
import { setSession } from './session';

// The development login (验收标准_阶段11_界面.md 十 10): POST /dev/sessions on this machine's cargo-api started with
// -dev-tokens; the server refuses it from anywhere but loopback. The presets are the trial's people (tools/demo/trial.sh).

export interface DevLogin {
  tenant_id: string;
  actor_id: string;
  name: string;
  roles: string[];
}

export const devPresets: readonly DevLogin[] = [
  { tenant_id: 'trial', actor_id: 'ops-1', name: '操作 一号', roles: ['ops'] },
  { tenant_id: 'trial', actor_id: 'docs-1', name: '单证 一号', roles: ['docs'] },
  { tenant_id: 'trial', actor_id: 'warehouse-1', name: '仓库 一号', roles: ['warehouse'] },
  { tenant_id: 'trial', actor_id: 'finance-1', name: '财务 一号', roles: ['finance'] },
  { tenant_id: 'trial', actor_id: 'admin-1', name: '管理员 一号', roles: ['admin'] },
];

export async function devSignIn(login: DevLogin): Promise<void> {
  const res = await fetch('/dev/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify(login),
  });
  if (!res.ok) throw new ApiError(await problemOf(res));
  const body = (await res.json()) as { token: string; expires_at: string };
  setSession({ token: body.token, expiresAt: Date.parse(body.expires_at), kind: 'dev' });
}
