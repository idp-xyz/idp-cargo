# Cargo's e-invoice (fapiao) contract (V2.173)

Scope: `验收标准_阶段10_收尾余项.md` 三 and 五之二. Cargo's worker asks the tenant's e-invoice provider for each debit note's fapiao through this contract (`cargo-worker -einvoice http`). The chosen provider (a 数电票 service platform), or the tenant's integration layer, implements two endpoints.

## Configuration (the worker)

- `-tenants` names exactly one tenant. A provider is one tenant's.
- `IDP_CARGO_EINVOICE_URL`: the base URL. It must be https and have a host, and it may have a path. It must not carry a query, a fragment or a user.
- `IDP_CARGO_EINVOICE_KEY`: the shared key, 32 bytes or more, with no blanks at either end, used as its literal bytes.

Requests are signed as in the ERP contract (`docs/api/erp-adapter.md`):
- The headers are `X-Cargo-Tenant`, `X-Cargo-Timestamp` and `X-Cargo-Signature`.
- The signature covers the timestamp, the method, the full escaped path, the tenant and the body, joined with line feeds.

## Issue

`POST {IDP_CARGO_EINVOICE_URL}/fapiao`, JSON, with the body `{"tenant_id": "...", "fapiao": {...}}`. The fapiao carries what it is issued from:
- `fapiao_id`, the request's id. The provider recognises a request by `tenant_id` and `fapiao_id` together; the id is unique within a tenant only.
- `legal_entity_id`, the seller: the provider maps it to the seller's tax registration, configured with the provider.
- `type`: `SPECIAL` or `ORDINARY`. FIN asks for `ORDINARY` when exempt lines forbid a special one (to be confirmed by a tax adviser).
- The buyer:
  - `debtor_party_id`, `buyer_title`, `taxpayer_number`;
  - `buyer_address`, `buyer_phone`;
  - `bank_name`, `bank_account`.
- `gross` and `vat`, each `{"currency": "CNY", "minor": ...}`.
- `lines`, the amounts by tax treatment and rate, each:
  - `treatment`, FIN's tax treatment of the line: `TAXABLE`, or `EXEMPT_INTL_FREIGHT_FORWARDING` (international freight forwarding, exempt);
  - `rate_bp`, the VAT rate in basis points (600 is 6%);
  - `gross`, `net` and `vat`, as money.
- `notes`, the debit notes covered, each:
  - `invoice_id`, `number` and `invoice_date`;
  - `amounts`, what the note puts on the fapiao, by treatment and rate;
  - `released`, whether this record no longer covers the note, because it failed or was red-lettered; false on a record being issued.

The answer is `200`, JSON: `{"status": "ISSUED" | "REJECTED" | "PENDING", "number": "...", "date": "YYYY-MM-DD", "evidence_ref": "...", "reason": "..."}`. Blanks at either end of a field are dropped.

**`ISSUED`** carries what FIN records:
- `number`: exactly 20 digits.
- `date`: the date in China time, not before the debit notes' dates.
- `evidence_ref`: the provider's reference to the fapiao's file, at most 200 characters.
  - The characters allowed are letters, digits, space and `._:/#-`; it starts with a letter or digit and does not end with a space. So a URL with `?` or `&` is refused.
- An answer FIN refuses is not recorded: the delivery fails and becomes a finance to-do.

**`REJECTED`:** `reason` says why. The fapiao record is recorded as failed and becomes a finance to-do. The worker sends only each debit note's own record (`FP-` and the note's id). A fapiao the finance team then asks for by hand is a record of its own, which the worker does not send: the finance team has it issued and records it by hand.

**`PENDING`:** the worker asks again later with the same `fapiao_id`.

**The same answer for the same request:** the provider must answer the same `tenant_id` and `fapiao_id` the same way, and issue once.

**Time:**
- When the worker asks for a fapiao while it delivers the debit note's event, it waits at most the delivery's time (about 2 seconds).
- A slower answer is asked again by the retry, which waits 10 seconds. Under the rule above, nothing is issued twice.

## Status

`GET {IDP_CARGO_EINVOICE_URL}/fapiao/{fapiao_id}`, without a body (the signed string ends after the tenant). It answers:
- `200` with the same answer as above;
- or `404` with `{"status": "UNKNOWN"}` when the provider holds no request of that id for the tenant. A `404` without that body (a router's, say) counts as no answer.

The worker asks for it on a record FIN holds as failed, to learn whether the provider issued it after all. A `PENDING` there is asked again later.

## Still to be filled when the provider is chosen

These are on the external confirmations list:
- the goods and services tax classification codes;
- the seller's tax number registration;
- the exemption marks.
