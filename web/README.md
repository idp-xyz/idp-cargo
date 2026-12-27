# IDP-Cargo web UI (CargoPai)

The staff UI of IDP-Cargo, built on [idp-ui](https://github.com/idpxyz/idp-ui)'s workbench shell and served by
`cargo-api -ui-dir web/dist` on the API's own origin. Its design and acceptance criteria are in
`验收标准_阶段11_界面.md` (stage 11); this version (V2.179) is the shell, the logins, the API client and 我的待办.

## Layout

- `vendor/idp-ui/packages/`: idp-ui's packages as they are at the commit in `vendor/idp-ui/VENDOR.md`. Never edit them
  here: change idp-ui upstream, then `tools/web/sync-idp-ui.sh <commit>` and `pnpm install`.
- `src/api/`: the API client (bearer token, commands as the contract describes them, Idempotency-Key fixed per user
  action, If-Match from the ETag, RFC 9457 problems in Chinese, the server's clock); `schema.ts`, `get-paths.ts` and
  `commands.ts` are generated from `contracts/openapi/cargo.json` by `pnpm api-types`.
- `src/auth/`: the development login (`POST /dev/sessions`, this machine only) and the identity platform's (OIDC,
  authorization code with PKCE); the token lives in this tab's sessionStorage.
- `src/shell/`: the menu (by the permissions of `/v1/me`) and the work tabs.
- `src/pages/`: 我的待办 (`/`), the raw view of a GET (`/raw`), the pages still to come (`/later/<item>`).
- `src/i18n/zh-CN.ts`: every string of the UI.

## Develop

Node 24 and pnpm 10 (`packageManager` in `package.json`).

```bash
pnpm install --frozen-lockfile
pnpm dev              # Vite on 127.0.0.1:5173, proxying the API to CARGO_API (default the trial, http://127.0.0.1:8097)
pnpm typecheck && pnpm lint && pnpm test && pnpm build && pnpm check-api-types   # what CI runs
```

Never expose the dev server (`--host`): its proxy reaches cargo-api from this machine, so a `-dev-tokens` server would
take the development login from anyone who reaches Vite. Vite listens on 127.0.0.1 and refuses `/dev/*` from any other
address, but the proxy is still not a gateway.

After the contract changes (`go run ./cmd/cargo-openapi > contracts/openapi/cargo.json`), run `pnpm api-types`.

## Browser walks

The specs in `e2e/` walk the UI in Chromium against a running cargo-api that serves `web/dist`, with axe on every page;
each names the version whose pages it walks at its top. Some need a tenant the API walks made, some make their own:

| Variable | Spec | The tenant |
| --- | --- | --- |
| `TENANT_OPS`, `TENANT_WH`, `TENANT_FIN` | `walk` | `<a>-time-checks`, `<a>-sea-line`, `<b>-posting-to-dos` |
| `TENANT_SEA`, `TENANT_AIR` | `movements` | `<a>-sea-milestones`, `<a>-air-line` |
| `TENANT_DOCS` | `exceptions` | `<d>-house-manifest-tracking` |
| `TENANT_MASTER`, `TENANT_COMMERCIAL`, `TENANT_CONSOL` | `master`, `commercial`, `consolidation` | a new one of its own; one is named when not given |
| `TENANT_OPERATIONS` | `operations` | a new one of its own; skipped when not given |
| `TENANT_PAYABLES` | `payables` | a new one of its own that the worker serves (it opens and closes the dispute's exception case); skipped when not given |
| `TENANT_CUSTOMS` | `customs` | a new one of its own that the worker serves (it drafts the house manifests and checks the releases again on customs' events); skipped when not given |
| `TENANT_FINANCE` | `finance` | a new one of its own that no worker serves (its e-invoice stub would answer the fapiao); skipped when not given |
| `TENANT_SETTLEMENT`, `TENANT_MONTH` | `settlement`, `month-end` | a new one each that the worker serves (credit checks and holds; the postings of the month); skipped when not given |
| `TENANT_SETTINGS` | `settings` | a new one of its own that the worker serves (it replays the carrier's messages); skipped when not given |
| `TENANT_COMPLIANCE` | `compliance` | a new one of its own that the worker serves (it screens the parties again when a list or the gate changes); skipped when not given |

```bash
cargo-api -walk-stage6 http://127.0.0.1:8191 -tenant ui-a                    # <a>, and <d>: before the worker, which would
cargo-api -walk-stage7 http://127.0.0.1:8191 -tenant ui-d                    # refresh and screen before their own checks
cargo-worker -tenants 'ui-*' -erp stub -einvoice stub -check-every 30s &   # follows the plans, bills and cases
cargo-api -walk-stage8 http://127.0.0.1:8191 -tenant ui-b                    # <b>
CARGO_UI=http://127.0.0.1:8191 TENANT_OPS=ui-a-time-checks TENANT_WH=ui-a-sea-line TENANT_FIN=ui-b-posting-to-dos \
  TENANT_SEA=ui-a-sea-milestones TENANT_AIR=ui-a-air-line TENANT_DOCS=ui-d-house-manifest-tracking TENANT_OPERATIONS=ui-o TENANT_PAYABLES=ui-p \
  TENANT_CUSTOMS=ui-c TENANT_FINANCE=fin-ui TENANT_SETTLEMENT=ui-n TENANT_MONTH=ui-r TENANT_SETTINGS=ui-s TENANT_COMPLIANCE=ui-t \
  pnpm e2e
```

The first run needs the browser: `pnpm exec playwright install --only-shell chromium`.
