# Cargo's ERP contract (V2.173)

Scope: `验收标准_阶段10_收尾余项.md` 三. Cargo's worker sends FIN's posting instructions to the tenant's ERP through this contract (`cargo-worker -erp http`). The chosen ERP, or the tenant's integration layer in front of it, implements one endpoint.

## Configuration (the worker)

- `IDP_CARGO_ERP_URL`: the base URL, https.
- `IDP_CARGO_ERP_KEY`: the shared key, 32 bytes or more, agreed with the provider through a channel outside Cargo.

## The request

`POST {IDP_CARGO_ERP_URL}/postings`, JSON. Body: `{"tenant_id": "...", "instruction": {...}}`. The instruction is FIN's posting instruction exactly as `GET /v1/fin/posting-instructions/{instruction_id}` answers it in Cargo's API (`fin.PostingInstruction` in `contracts/openapi/cargo.json`). Its main fields:
- `instruction_id`, `legal_entity_id`, `kind`, `source_ref` (the document or job it comes of) and `business_date`;
- `period` (the accounting month it is sent in) and `functional_currency`;
- `lines`, each with:
  - `subject` (such as `RECEIVABLE` or `REVENUE:<charge code>`);
  - `posting_key` (the ERP's account the tenant set for the subject);
  - `side` (`DEBIT` or `CREDIT`);
  - `amount`, and `functional` (the amount in the functional currency, in minor units);
  - `reference`.
- The lines balance in the functional currency.

| Header | Value |
|---|---|
| `X-Cargo-Tenant` | the tenant |
| `X-Cargo-Timestamp` | the Unix time in seconds |
| `X-Cargo-Signature` | `sha256=` and the hexadecimal HMAC-SHA256, with the key, of the timestamp, the method (`POST`), the path (`/postings` after the base URL's own path), the body, each followed by a line feed but the last |

The provider should refuse a request whose signature does not hold, or whose timestamp is more than five minutes off.

## The answer

`200`, JSON: `{"status": "POSTED" | "REJECTED" | "PENDING", "reference": "...", "reason": "..."}`.
- `POSTED`: the ERP booked it. `reference` is the ERP's voucher number (required).
- `REJECTED`: the ERP refuses it. `reason` says why. The instruction becomes a finance to-do; FIN's finance manager may reissue it once.
- `PENDING`: the ERP has taken it but not decided. The worker sends it again at its next check.
- **Same answer for the same id:** the same instruction id may be sent more than once (after a timeout, a 5xx, a `PENDING`, or the worker's restart). The ERP must answer it the same way and book it once.
- **No answer:** a timeout (10 seconds), a 5xx, a redirect or any other status counts as no answer; the worker sends again.
