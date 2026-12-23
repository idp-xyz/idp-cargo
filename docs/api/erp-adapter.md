# Cargo's ERP contract (V2.173)

Scope: `验收标准_阶段10_收尾余项.md` 三 and 五之二. Cargo's worker sends FIN's posting instructions to the tenant's ERP through this contract (`cargo-worker -erp http`). The chosen ERP, or the tenant's integration layer in front of it, implements one endpoint.

## Configuration (the worker)

- `-tenants` names exactly one tenant. A provider is one tenant's, and the worker refuses `-erp http` otherwise.
- `IDP_CARGO_ERP_URL`: the base URL. It must be https and have a host, and it may have a path. It must not carry a query, a fragment or a user.
- `IDP_CARGO_ERP_KEY`: the shared key, 32 bytes or more, with no blanks at either end.
  - It is used as the literal bytes of the variable, not decoded from hex or base64.
  - It is agreed with the provider through a channel outside Cargo.

## The request

`POST {IDP_CARGO_ERP_URL}/postings`, JSON, with the body `{"tenant_id": "...", "instruction": {...}}`.

The instruction is FIN's posting instruction, as `GET /v1/fin/posting-instructions/{instruction_id}` answers it (`fin.PostingInstruction` in `contracts/openapi/cargo.json`). Its fields:
- `instruction_id`, `legal_entity_id`, `kind`, `source_ref` (the document or job it comes from) and `business_date`;
- `period` (the accounting month it is sent in) and `functional_currency`;
- `lines`, each with:
  - `subject`, such as `RECEIVABLE` or `REVENUE:<charge code>`;
  - `posting_key`, the ERP account the tenant set for the subject;
  - `side`, `DEBIT` or `CREDIT`;
  - `amount` and `functional`, each `{"currency": "CNY", "minor": 12345}`: an ISO 4217 code and an integer amount in minor units (fen for CNY);
  - `reference`.
- The lines balance in the functional currency.
- A rejected instruction that the finance team issues again is a new instruction with a new `instruction_id`.

| Header | Value |
|---|---|
| `X-Cargo-Tenant` | the tenant |
| `X-Cargo-Timestamp` | the Unix time in seconds |
| `X-Cargo-Signature` | `sha256=` and the lower-case hexadecimal HMAC-SHA256 of the string below, with the key |

The signed string is these five parts, joined with a line feed:
1. the timestamp;
2. the method (`POST`);
3. the full path of the request as sent, escaped, with the base URL's own path: for the base `https://erp.example/cargo`, it is `/cargo/postings`;
4. the tenant;
5. the body's exact bytes. For a request without a body (the e-invoice status query), the string ends with the line feed after the tenant.

The provider should refuse a request whose signature does not hold, or whose timestamp is more than five minutes off.

## The answer

`200`, JSON: `{"status": "POSTED" | "REJECTED" | "PENDING", "reference": "...", "reason": "..."}`. Blanks at either end of a field are dropped.
- **`POSTED`:** the ERP booked it. `reference` is the ERP's voucher number, 256 characters at most.
  - A longer one is not the contract's answer: the instruction stays sent and becomes a finance to-do.
- **`REJECTED`:** the ERP refuses it. `reason` says why, 1000 characters at most; a longer reason is cut.
  - The instruction becomes a finance to-do, and FIN's finance manager may issue it again once.
- **`PENDING`:** the ERP has taken it but not decided. The worker sends it again at its next check.
- **The same answer for the same instruction:** the provider recognises an instruction by `tenant_id` and `instruction_id` together. The same instruction may be sent more than once: after a timeout, a 5xx, a `PENDING`, or the worker's restart. The ERP must answer it the same way and book it once.
- **Not reached:** a timeout (10 seconds), a connection that fails or stalls, a redirect, a 5xx, a 401, a 403, a 408 or a 429. The worker stops that tenant's round and goes on at the next check.
- **Out of the contract:** any other status, a body that is not this JSON, an unknown status, or a reference that is too long. That one instruction stays sent and goes again at the next check; the round goes on with the others.
- In both cases:
  - The worker logs the status code only, never the body.
  - An instruction still sent and unanswered after four hours becomes a finance to-do (`POSTING_UNANSWERED`).
  - Cargo has no way to answer or abandon a sent instruction by hand: the provider corrects its answer.
