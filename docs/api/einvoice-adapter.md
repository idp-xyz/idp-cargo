# Cargo's e-invoice (fapiao) contract (V2.173)

Scope: `验收标准_阶段10_收尾余项.md` 三. Cargo's worker asks the tenant's e-invoice provider for each debit note's fapiao through this contract (`cargo-worker -einvoice http`). The chosen provider (a 数电票 service platform), or the tenant's integration layer, implements two endpoints.

## Configuration (the worker)

- `IDP_CARGO_EINVOICE_URL`: the base URL, https.
- `IDP_CARGO_EINVOICE_KEY`: the shared key, 32 bytes or more.

Requests are signed as in the ERP contract (`docs/api/erp-adapter.md`): `X-Cargo-Tenant`, `X-Cargo-Timestamp`, `X-Cargo-Signature` over the timestamp, the method, the path and the body.

## Issue

`POST {IDP_CARGO_EINVOICE_URL}/fapiao`, JSON. Body: `{"tenant_id": "...", "fapiao": {...}}`. The fapiao is FIN's fapiao record as Cargo's API answers it (`fin.FapiaoRecord`). It carries:
- the record's id (`fapiao_id`, the request id);
- the type: `SPECIAL` or `ORDINARY` (FIN asks `ORDINARY` when exempt lines forbid a special one; to be confirmed by a tax adviser);
- the seller (the legal entity's tax details) and the buyer;
- the amounts by tax rate, and the debit notes covered.

The answer is `200`, JSON: `{"status": "ISSUED" | "REJECTED" | "PENDING", "number": "...", "date": "YYYY-MM-DD", "evidence_ref": "...", "reason": "..."}`.
- `ISSUED`: the fapiao's 20-digit number, its date (China time) and the provider's reference to its file.
- `REJECTED`: why. The fapiao record is recorded as failed and becomes a finance to-do; it may be asked again.
- `PENDING`: the worker asks again later with the same `fapiao_id`.
- **Same answer for the same id:** the provider must answer the same `fapiao_id` the same way and issue once.

## Status

`GET {IDP_CARGO_EINVOICE_URL}/fapiao/{fapiao_id}`:
- `200` with the same answer as above, or `404` when the provider holds no request of that id.
- The worker asks it of a record FIN holds as failed, to learn whether the provider issued it after all.

**To be filled when the provider is chosen** (external confirmations): the goods and services tax classification codes, the seller's tax number registration, the exemption marks.
