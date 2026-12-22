# Carriers' inbound messages (V2.170)

Scope: `验收标准_阶段9_试点前.md` 五 and 五之二. A carrier, or the integration layer in front of it, sends its track-and-trace events to Cargo; Cargo turns each into the command a person would otherwise enter by hand.

## Connections

A connection is one carrier and one format. The tenant's administrator opens it; the permission `org:ManageInboundConnections` is granted by name only.
- **Open:** `POST /v1/inbound-connections` with `name`, `format` (`DCSA_TNT` or `AIR_STATUS`), `carrier_party_id` (the carrier's ORG party: the issuer of its master bills) and `occurred_at`; an `Idempotency-Key` is required.
  - The answer carries `connection_id` and `key`: 32 bytes in base64. The key is shown this once. The same command sent again answers the connection without its key; a key lost is replaced.
- **Stop and start:** `POST /v1/inbound-connections/{connection_id}/stop` and `/start`, with `If-Match` the connection's revision. A stopped connection's messages are refused.
- **Replace the key:** `POST /v1/inbound-connections/{connection_id}/rotate-key`. The old key is refused at once; the new one is shown this once, in this answer only.
- **List:** `GET /v1/inbound-connections` (`org:Read`). Keys are never listed.

## Sending a message

`POST /v1/inbound/{connection_id}/messages`, without a bearer token. The body is the message, JSON, 1 MiB at most.

| Header | Value |
|---|---|
| `X-Cargo-Message-Id` | the message's id, 1 to 100 printable ASCII characters, unique per connection |
| `X-Cargo-Timestamp` | the Unix time in seconds; Cargo refuses a message more than five minutes off its clock |
| `X-Cargo-Signature` | `sha256=` and the hexadecimal HMAC-SHA256, with the connection's key, of the timestamp, a line feed, the message id, a line feed and the body |

Answers:
- `200`: the message is taken. The body is `{connection_id, message_id, status, duplicate, events: [{event_no, outcome}]}`; `status` is `DONE` or `TO_DO`.
  - The carrier is told each event's outcome only (`APPLIED`, `RECORDED`, `TO_DO`), never what it reached or why: the tenant's operators read that.
  - The same message id with the same body again answers `200` with `duplicate: true` and changes nothing.
- `401 UNAUTHENTICATED`: no such connection, a stopped one, a wrong signature or a timestamp out of range. Cargo does not say which. Each refusal is logged with its cause (category `INBOUND_SIGNATURE`).
- `409 IDEMPOTENCY_CONFLICT`: the message id was taken with another body.
- `400`: a missing or malformed header. `413`: a body over 1 MiB. `503`: Cargo's evidence store is not configured.
- `429 RATE_LIMITED`: more than 20 signed messages a second (bursts of 100) on the connection; wait `Retry-After` seconds. Only messages whose signature holds count against it. Floods of unsigned requests are for the load balancer or gateway in front of Cargo to limit (`docs/ops/pilot-runbook.md`).
- `500`: the message was not taken; send it again with the same id.

## Formats

**`DCSA_TNT`** is one DCSA Track and Trace 2.2 event, or an array of them (at most 200). Only actual events (`eventClassifierCode` `ACT`) are converted; planned and estimated ones (`PLN`, `EST`) are recorded only. An event of another `eventType` or classifier, or one that is not an object, waits as a to-do.

Every event reaches only an object of the connection's carrier: a movement whose carrier, or a master bill whose issuer, is the connection's `carrier_party_id`. Anything else waits as a to-do.

| Event | Cargo finds | and records |
|---|---|---|
| `EQUIPMENT` `GTIN`, `GTOT` with `emptyIndicatorCode` `LADEN` at the movement's port of loading | the container's live visit in SEA (`equipmentReference`) | the container event (gate in, gate out) at `eventLocation.UNLocationCode`, or the transport call's |
| `EQUIPMENT` `PICK` with `emptyIndicatorCode` `EMPTY` | the same | the empty pick-up |
| `EQUIPMENT` `LOAD`, `DISC` | the container's movement | the carrier's fact (loaded on board, discharged), with the vessel and the export voyage (for `DISC` the import voyage when given) of `transportCall` |
| `TRANSPORT` `DEPA` | the movement of each transport document (`documentReferences` of type `TRD`) the carrier issued | the carrier's fact (departed) |

A gate or pick-up event (`GTIN`, `GTOT`, `PICK`) states `emptyIndicatorCode` `EMPTY` or `LADEN`; without it the event waits as a to-do.

Other events are recorded only: empty containers' gate events, gate events elsewhere, `ARRI`, `STUF` (PHY records the stuffing), other equipment events, shipment events.

**`AIR_STATUS`** is Cargo's own status of a master air waybill, one or an array:

```json
{"awb": "781-12345675", "status": "DEP", "at": "2026-12-20T08:00:00Z", "airport": "PVG", "flight": "MU587/20DEC", "pieces": 10, "weight_kg": 120.4}
```

- `status` is an FSU status code. `RCS`, `MAN`, `DEP` and `ARR` become PHY's carrier evidence (accepted, manifested, departed, arrived) on the master's closed load execution. `flight` is the flight with its date as IATA writes it (the booked flight for `RCS`). `weight_kg` is rounded to the kilogram.
- `RCF` becomes EVT's milestone "received from flight" of the master's consolidation, at `airport` (three capital letters).
- `NFD`, `DLV` and the other FSU codes are recorded only: they are of a shipment, not of the master.
- The master's air movement must be the connection's airline (`carrier_party_id`).
- Cargo reads neither Cargo-XML (XFSU) nor Cargo-IMP. The airline's channel, or the integration layer, turns them into this JSON.

## What waits

An event whose object Cargo does not find, which a context refuses, or which cannot be read waits as an inbound to-do: on the to-do list (module `PLATFORM`) of whoever reads EVT, with why.
- **Read:** `GET /v1/inbound-messages?status=TO_DO` and `GET /v1/inbound-messages/{connection_id}/{message_id}` (`evt:Read`). Each event is shown with its outcome (`APPLIED` with its target, `RECORDED` or `TO_DO` with the reason). The raw message is an evidence file (`storage_id`) of SEA or AIR.
- **Replay:** `POST .../replay` converts again the events still waiting, once their cause is put right; for example, SEA has the container's visit now. The message names who replayed it last.
- **Dismiss:** `POST .../dismiss` with a `reason` closes the message (`evt:ResolveInboundMessages`).
- Manual entry stays as it was.
