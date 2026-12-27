import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { Button, Input, LoadingState } from '@idpxyz/ui-primitives';
import { uiConfigQuery, type OIDCConfig } from '../auth/config';
import { devPresets, devSignIn, type DevLogin } from '../auth/dev';
import { oidcFailure, oidcFinish, oidcSignIn } from '../auth/oidc';
import { safeReturn } from '../auth/session';
import { ApiError, messageOf } from '../api/problem';
import { zhCN } from '../i18n/zh-CN';

// The login page (验收标准_阶段11_界面.md 十 10–12): the identity platform's login when /ui-config has one, the
// development login when this machine's cargo-api allows it; back to where the person was going.

const l = zhCN.login;

/** What a failed login with the identity platform says (V2.197). */
function failureText(err: unknown): string {
  const f = oidcFailure(err);
  return f.kind === 'refused' ? l.oidcFailed.refused(f.code) : l.oidcFailed[f.kind];
}

const roleChoices = ['ops', 'ops-supervisor', 'docs', 'warehouse', 'finance', 'finance-manager', 'privacy', 'compliance', 'admin', 'consultant'];

export function LoginPage() {
  const search = useSearch({ strict: false }) as { return?: unknown; expired?: unknown; refused?: unknown };
  const returnTo = safeReturn(search.return);
  const cfg = useQuery(uiConfigQuery);
  return (
    <main className="min-h-screen w-full flex items-center justify-center bg-idpxyz-sidebar p-6 overflow-auto">
      <div className="w-full max-w-[420px] bg-idpxyz-editor border border-idpxyz-border rounded-lg p-8 flex flex-col gap-6">
        <div className="flex flex-col items-center gap-3">
          <img src="/logo-horizontal.svg" alt="CargoPai" width={200} height={34} className="w-[200px] h-auto my-2" />
          <h1 className="text-[18px] font-medium text-idpxyz-textBright">{l.title}</h1>
          <p className="text-[14px] text-idpxyz-textMuted">{zhCN.app.tagline}</p>
        </div>
        {search.expired || search.refused ? <p role="status" className="text-[14px] text-amber-900 bg-amber-50 border border-amber-300 rounded px-3 py-2">{search.refused ? l.refused : l.expired}</p> : null}
        {cfg.isPending ? (
          <LoadingState title={zhCN.states.loading} />
        ) : cfg.isError ? (
          <p role="alert" className="text-[14px] text-red-800">{zhCN.errors.UNAVAILABLE}</p>
        ) : (
          <>
            {cfg.data.oidc && <OidcLogin oidc={cfg.data.oidc} returnTo={returnTo} askAgain={!!search.refused} />}
            {cfg.data.dev_login && <DevLoginForm returnTo={returnTo} />}
            {!cfg.data.oidc && !cfg.data.dev_login && <p role="alert" className="text-[14px] text-idpxyz-text">{l.noLogin}</p>}
            <p className="text-[12px] text-idpxyz-textMuted text-center">{zhCN.shell.apiVersion(cfg.data.api_version)}</p>
          </>
        )}
      </div>
    </main>
  );
}

/** After this long on the way, the login may be pressed again: the browser's Stop leaves no other sign. */
export const goingAtMostMs = 15_000;

/** The way to the identity platform: says that it is going there, and why it did not get there (V2.197). */
function OidcLogin({ oidc, returnTo, askAgain }: { oidc: OIDCConfig; returnTo: string; askAgain: boolean }) {
  const [error, setError] = useState<string | null>(null);
  const [going, setGoing] = useState(false);
  const go = async () => {
    if (going) return;
    setGoing(true);
    setError(null);
    const again = setTimeout(() => setGoing(false), goingAtMostMs);
    try {
      await oidcSignIn(oidc, returnTo, askAgain); // ends when the person comes back to this page without having signed in
    } catch (err) {
      setError(failureText(err));
    } finally {
      clearTimeout(again);
      setGoing(false);
    }
  };
  return (
    <div className="flex flex-col gap-3">
      <Button variant="default" size="lg" aria-busy={going} className="w-full bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90" onClick={() => void go()}>
        {going ? l.toOidc : l.oidc}
      </Button>
      {error && <p role="alert" className="text-[14px] text-red-800">{error}</p>}
    </div>
  );
}

function DevLoginForm({ returnTo }: { returnTo: string }) {
  const navigate = useNavigate();
  const [form, setForm] = useState<DevLogin>({ ...devPresets[0]! });
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const submit = async (login: DevLogin) => {
    setBusy(true);
    setError(null);
    try {
      await devSignIn(login);
      await navigate({ href: returnTo, replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? zhCN.withNote(messageOf(err.problem).text, err.problem.code) : l.failed);
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-labelledby="dev-login" className="flex flex-col gap-3 border-t border-idpxyz-border pt-4">
      <h2 id="dev-login" className="text-[14px] font-medium text-idpxyz-textBright">{l.devTitle}</h2>
      <p className="text-[13px] text-idpxyz-textMuted">{l.devHint}</p>
      <div className="flex flex-wrap gap-1.5" role="group" aria-label={l.presets}>
        {devPresets.map((p) => (
          <Button key={p.actor_id} variant="outline" size="sm" disabled={busy} onClick={() => void submit(p)}>
            {p.name}
          </Button>
        ))}
      </div>
      <form className="flex flex-col gap-2" onSubmit={(ev) => { ev.preventDefault(); void submit(form); }}>
        <Field label={l.tenant} id="dev-tenant">
          <Input id="dev-tenant" value={form.tenant_id} onChange={(ev) => setForm({ ...form, tenant_id: ev.target.value.trim() })} required maxLength={64} />
        </Field>
        <Field label={l.actor} id="dev-actor">
          <Input id="dev-actor" value={form.actor_id} onChange={(ev) => setForm({ ...form, actor_id: ev.target.value.trim() })} required maxLength={64} />
        </Field>
        <Field label={l.name} id="dev-name">
          <Input id="dev-name" value={form.name} onChange={(ev) => setForm({ ...form, name: ev.target.value })} maxLength={100} />
        </Field>
        <Field label={l.roles} id="dev-role">
          <select id="dev-role" value={form.roles[0] ?? ''} onChange={(ev) => setForm({ ...form, roles: [ev.target.value] })}
            className="h-7 w-full rounded border border-idpxyz-border bg-idpxyz-inputBg text-idpxyz-text px-1.5 text-[12px]">
            {roleChoices.map((r) => (
              <option key={r} value={r}>{r}</option>
            ))}
          </select>
        </Field>
        {error && <p role="alert" className="text-[13px] text-red-800">{error}</p>}
        <Button type="submit" variant="default" size="lg" disabled={busy} className="bg-idpxyz-accent text-white hover:bg-idpxyz-accent/90">
          {l.submit}
        </Button>
      </form>
    </section>
  );
}

function Field({ label, id, children }: { label: string; id: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[72px_1fr] items-center gap-2">
      <label htmlFor={id} className="text-[13px] text-idpxyz-textMuted">{label}</label>
      {children}
    </div>
  );
}

/** /auth/callback: the identity platform sends the person back here with the code; on to where they were going. */
export function CallbackPage() {
  const navigate = useNavigate();
  const cfg = useQuery(uiConfigQuery);
  const [error, setError] = useState<string | null>(null);
  const oidc = cfg.data?.oidc ?? null;
  useEffect(() => {
    if (!oidc) return;
    let done = false;
    oidcFinish(oidc)
      .then((to) => { if (!done) void navigate({ href: to, replace: true }); })
      .catch((err: unknown) => { if (!done) setError(failureText(err)); });
    return () => { done = true; };
  }, [oidc, navigate]);
  if (error || (cfg.isSuccess && !oidc)) {
    return (
      <main className="min-h-screen flex flex-col items-center justify-center gap-3 bg-idpxyz-sidebar p-6">
        <p role="alert" className="max-w-[420px] text-[14px] text-red-800">{error ?? l.failed}</p>
        <a href="/login" className="text-[14px] text-idpxyz-accent underline">{l.title}</a>
      </main>
    );
  }
  return <LoadingState title={l.returning} />;
}
