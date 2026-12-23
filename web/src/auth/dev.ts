import { ApiError, problemOf } from '../api/problem';
import { newLogin, setSession } from './session';
import { syncServerClock } from '../api/clock';
import { zhCN } from '../i18n/zh-CN';

// The development login (验收标准_阶段11_界面.md 十 10): POST /dev/sessions on this machine's cargo-api started with
// -dev-tokens; the server refuses it from anywhere but loopback. The presets are the trial's people (tools/demo/trial.sh).

export interface DevLogin {
  tenant_id: string;
  actor_id: string;
  name: string;
  roles: string[];
}

const preset = (role: keyof typeof zhCN.login.devPreset): DevLogin => ({ tenant_id: 'trial', actor_id: `${role}-1`, name: zhCN.login.devPreset[role], roles: [role] });

export const devPresets: readonly DevLogin[] = [preset('ops'), preset('docs'), preset('warehouse'), preset('finance'), preset('admin')];

export async function devSignIn(login: DevLogin): Promise<void> {
  const res = await fetch('/dev/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify(login),
  });
  if (!res.ok) throw new ApiError(await problemOf(res));
  const body = (await res.json()) as { token: string; expires_at: string };
  // the token's end is on the server's clock: take the clock from the answer's Date until /v1/me gives it exactly
  const date = res.headers.get('Date');
  if (date) syncServerClock(new Date(date).toISOString());
  setSession({ token: body.token, expiresAt: Date.parse(body.expires_at), kind: 'dev', principal: `dev:${login.tenant_id}/${login.actor_id}`, login: newLogin() });
}
