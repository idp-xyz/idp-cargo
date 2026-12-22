# Carriers' inbound messages (V2.170)

Scope: `验收标准_阶段9_试点前.md` 五 and 五之二. A carrier, or the integration layer in front of it, sends its track-and-trace events to Cargo; Cargo turns each into the command a person would otherwise enter by hand.

## Connections

A connection is one carrier and one format. The tenant's administrator opens it; the permission `org:ManageInboundConnections` is granted by name only.
- **Open:** `POST /v1/inbound-connections` with `name`, `format` (`DCSA_TNT` or `AIR_STATUS`), `carrier_party_id` (the carrier's ORG party: the issuer of its master bills) and `occurred_at`; an `Idempotency-Key` is required.
  - The answer carries `connection_id` and `key`: 32 bytes in base64. The key is shown this once; sent again with the same key, the command answers it again until the key is replaced.
- **Stop and start:** `POST /v1/inbound-connections/{connection_id}/stop` and `/start`, with `If-Match` the connection's revision. A stopped connection's messages are refused.
- **Replace the key:** `POST /v1/inbound-connections/{connection_id}/rotate-key`. The old key is refused at once; the new one is shown this once.
- **List:** `GET /v1/inbound-connections` (`org:Read`). Keys are never listed.

## Sending a message

`POST /v1/inbound/{connection_id}/messages`, without a bearer token. The body is the message, JSON, 1 MiB at most.

| Header | Value |
|---|---|
| `X-Cargo-Message-Id` | the message's id, 1 to 100 printable ASCII characters, unique per connection |
| `X-Cargo-Timestamp` | the Unix time in seconds; Cargo refuses a message more than five minutes off its clock |
| `X-Cargo-Signature` | `sha256=` and the hexadecimal HMAC-SHA256, with the connection's key, of `<timestamp>.<message id>.<body>` |

Answers:
- `200`: the message is taken. The body is `{connection_id, message_id, status, duplicate, events: [{event_no, summary, outcome, target, reason}]}`; `status` is `DONE` or `TO_DO`.
  - The same message id with the same body again answers `200` with `duplicate: true` and changes nothing.
- `401 UNAUTHENTICATED`: no such connection, a stopped one, a wrong signature or a timestamp out of range. Cargo does not say which. Each refusal is logged with its cause (category `INBOUND_SIGNATURE`).
- `409 IDEMPOTENCY_CONFLICT`: the message id was taken with another body.
- `400`: a missing or malformed header. `413`: a body over 1 MiB. `503`: Cargo's evidence store is not configured.
- `500`: the message was not taken; send it again with the same id.

## Formats

**`DCSA_TNT`** is one DCSA Track and Trace 2.2 event, or an array of them (at most 200). Only actual events (`eventClassifierCode` `ACT`) are converted; planned and estimated events are recorded only.

| Event | Cargo finds | and records |
|---|---|---|
| `EQUIPMENT` `GTIN`, `GTOT` | the container's live visit in SEA (`equipmentReference`) | the container event (gate in, gate out) at `eventLocation.UNLocationCode`, or the transport call's |
| `EQUIPMENT` `PICK` with `emptyIndicatorCode` `EMPTY` | the same | the empty pick-up |
| `EQUIPMENT` `LOAD`, `DISC` | the container's movement | the carrier's fact (loaded on board, discharged), with the vessel and voyage of `transportCall` |
| `TRANSPORT` `DEPA` | the movement of each transport document (`documentReferences` of type `TRD`) the carrier issued | the carrier's fact (departed) |

Other events are recorded only: `ARRI`, other equipment events, shipment events.

**`AIR_STATUS`** is Cargo's own status of a master air waybill, one or an array:

```json
{"awb": "781-12345675", "status": "DEP", "at": "2026-12-20T08:00:00Z", "airport": "PVG", "flight": "MU587/20DEC", "pieces": 10, "weight_kg": 120.4}
```

- `status` is an FSU status code. `RCS`, `MAN`, `DEP` and `ARR` become PHY's carrier evidence (accepted, manifested, departed, arrived) on the master's closed load execution. `flight` is the flight with its date as IATA writes it (the booked flight for `RCS`). `weight_kg` is rounded to the kilogram.
- `RCF`, `NFD`, `DLV` and the other FSU codes are recorded only.
- Cargo reads neither Cargo-XML (XFSU) nor Cargo-IMP. The airline's channel, or the integration layer, turns them into this JSON.

## What waits

An event whose object Cargo does not find, which a context refuses, or which cannot be read waits as an inbound to-do: on the to-do list (module `PLATFORM`) of whoever reads EVT, with why.
- **Read:** `GET /v1/inbound-messages?status=TO_DO` and `GET /v1/inbound-messages/{connection_id}/{message_id}` (`evt:Read`). Each event is shown with its outcome (`APPLIED` with its target, `RECORDED` or `TO_DO` with the reason). The raw message is an evidence file (`storage_id`) of SEA or AIR.
- **Replay:** `POST .../replay` converts again the events still waiting, once their cause is put right; for example, SEA has the container's visit now.
- **Dismiss:** `POST .../dismiss` with a `reason` closes the message (`evt:ResolveInboundMessages`).
- Manual entry stays as it was.
