# Carriers' inbound messages (V2.170, V2.174, V2.200)

Scope: `验收标准_阶段9_试点前.md` 五 and 五之二; `验收标准_阶段10_收尾余项.md` 四 1 for the booking replies; `验收标准_阶段12_试点准备.md` 八 for both as DCSA's published definitions have them. A carrier, or the integration layer in front of it, sends its track-and-trace events and its booking replies to Cargo; Cargo turns each into the command a person would otherwise enter by hand.

## Connections

A connection is one carrier and one format. The tenant's administrator opens it; the permission `org:ManageInboundConnections` is granted by name only.
- **Open:** `POST /v1/inbound-connections` with `name`, `format` (`DCSA_TNT`, `AIR_STATUS` or `DCSA_BOOKING`), `carrier_party_id` (the carrier's ORG party: the issuer of its master bills) and `occurred_at`; an `Idempotency-Key` is required.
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

**`DCSA_TNT`** is one DCSA Track and Trace 2.2 event, or an array of them (at most 200). It was read against 2.2.0's definition; 3.0 wraps its events differently and is not read. Only actual events (`eventClassifierCode` `ACT`) are converted; planned and estimated ones (`PLN`, `EST`) are recorded only. An event of another `eventType` or classifier, or one that is not an object, waits as a to-do.

Every event reaches only an object of the connection's carrier: a movement whose carrier, or a master bill whose issuer, is the connection's `carrier_party_id`. Anything else waits as a to-do.

| Event | Cargo finds | and records |
|---|---|---|
| `EQUIPMENT` `GTIN`, `GTOT` with `emptyIndicatorCode` `LADEN` at the movement's port of loading | the container's live visit in SEA (`equipmentReference`) | the container event (gate in, gate out) at `eventLocation.UNLocationCode`, or the transport call's |
| `EQUIPMENT` `PICK` with `emptyIndicatorCode` `EMPTY` | the same | the empty pick-up |
| `EQUIPMENT` `LOAD` at the movement's port of loading, `DISC` at its port of discharge | the container's movement | the carrier's fact (loaded on board, discharged), with the vessel and the export voyage (for `DISC` the import voyage when given) of `transportCall` |
| `TRANSPORT` `DEPA` from the movement's port of loading | the movement of each transport document (`documentReferences` of type `TRD`, or `TRD (Transport Document)` as 2.2.0's enumeration writes it) the carrier issued | the carrier's fact (departed) |

- **Port:** `eventLocation.UNLocationCode`, else the transport call's own or its `location`'s. The code is resolved in the location data as for a booking, so a line's `CNSHA`, `CNNGB`, `CNTAO` or `CNXMN` is the port of Shanghai, Ningbo, Qingdao or Xiamen. An event that needs its port waits when it names none, or one the location data does not know; it waits to be replayed when the location data does not answer.
- **Other ports:** an event elsewhere is recorded only: a transhipment's loading, discharge or departure, a gate at an inland depot. So is a loading, discharge or departure whose `modeOfTransport` is `BARGE`, `RAIL` or `TRUCK`: a barge's loading would otherwise date the cargo on board.
- **Perhaps the same port:** these wait, as a line may write a port under a code the location data has no alias for (Shanghai as `CNSGH`, Tianjin as `CNTSN`):
  - an event at another port of the same country, unless the movement's own voyage calls there;
  - a loading, a discharge or a departure at a code that serves no port, and a gate at one that is no inland place either (an airport's).
  - If it is the same port, record it by hand on the movement, a gate on the container; then dismiss the message. A code a line always uses becomes an alias in a later version's location data (`cargo_ref.location_alias`, by a migration); its events are converted from then on.
- **A roll in a transhipment port:** EVT closes a rolled-cargo case on a later loading or departure on another vessel. At a transhipment port those are recorded only, so a person enters the fact.
- **Vessel:** by `vesselName`. The standard asks for `vesselIMONumber` alone; then the vessel is the leg's of the movement with that IMO number, and the event waits when no leg has it.
- **Voyage:** `carrierExportVoyageNumber`, `exportVoyageNumber`, or 2.2's deprecated `carrierVoyageNumber`. Without one the event waits.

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

**`DCSA_BOOKING`** (V2.174) is a DCSA Booking 2.0 notification: a CloudEvent with the notification in `data`, or the notification alone; one or an array (at most 200).

It was read against the published definition of 2.0.4 (V2.200); 2.0.5 is for DCSA's members. Check it against the carrier's real messages before the pilot (external confirmations list). Cargo reads:
- the notification: `bookingStatus`, `amendedBookingStatus`, `bookingCancellationStatus`, `carrierBookingRequestReference`, `carrierBookingReference` and `feedbacks` (`code`, `message`); also `reason`, which an earlier draft had;
- the booking: `references` (`type`, `value`) and `confirmedEquipments` (`ISOEquipmentCode`, `units`);
- `transportPlan`: `transportPlanStage`, `transportPlanStageSequenceNumber`, `modeOfTransport`, `loadLocation.UNLocationCode`, `dischargeLocation.UNLocationCode`, `plannedDepartureDate`, `plannedArrivalDate`, `vesselName`, `vesselIMONumber` and `carrierExportVoyageNumber`;
- `shipmentCutOffTimes` (`cutOffDateTimeCode`, `cutOffDateTime`).

**Which booking.** Only a booking of the connection's carrier is answered. Cargo looks for it:
1. by the carrier's booking number, which the booking holds since its confirmation;
2. by the carrier's request reference, which it holds since the acknowledgement. It has up to 100 characters; a longer one is left out and logged. BOOK keeps references in capitals and finds them so;
3. by Cargo's booking id given as the customer's reference (`references` of type `CR`; `FF`, which 2.0.4 does not have, is read too). Give the booking id as the customer's reference when you send the request.

**What it does**, with the message kept as BOOK's evidence of the answer (channel `CARRIER_PORTAL`):
- **`RECEIVED`:** the acknowledgement, with the request reference.
- **`REJECTED`:** the rejection, with the carrier's reason and feedbacks.
- **`DECLINED`:** the carrier's decline of a confirmed booking, with its reason.
- **`CONFIRMED`** is recorded only when it lines up with the request:
  - a container booking (`SEA_LCL_CONSOL_EQUIPMENT`) not confirmed yet;
  - a booking number;
  - the equipment confirmed exactly as asked;
  - the vessel legs (stages by `VESSEL`; without a mode the main carriage `MNC`, and any stage that names a vessel), each with its departure, and its arrival if given, as a date and time with its offset;
    - 2.0.4 states dates alone (`1970-01-01` for none). BOOK keeps a time, and Cargo makes none up: such a confirmation waits, and says the dates, for a person to enter with the times, and with the vessel's IMO number when the carrier gave one;
  - every cut-off one BOOK knows (`DCO` documents, `VCO` VGM, `FCO` full container, `EFC` receiving commences), at a whole-hour offset. The offset is kept as the zone `Etc/GMT∓N`.
  - BOOK then checks the legs against the request's ports, as for a confirmation entered by hand.
  - Anything else waits as a to-do that says what the carrier confirmed, to be recorded by hand (`POST /v1/bookings/{booking_id}/confirmation`).
- **The request's vessel, voyage and date:** a first `CONFIRMED` waits when a leg's vessel, voyage or departure date is not what the request named for that leg. Legs are matched by their order.
  - The date is taken at the offset the carrier states; it is the port's date when the carrier states the port's local time.
  - A carrier that states its times in UTC (`Z`) is compared on the UTC date.
- **Already done:** a reply the booking has had already (for example a second `RECEIVED`) is recorded only.
- **A confirmation of a booking that holds capacity** is recorded only when it matches the capacity in force: the booking number, the equipment, and each leg's ports, vessel, voyage, departure, arrival and cut-offs. Ports are compared by what the carrier's codes are in the location data; one given by its facility or address alone is not compared. Another code of the same country may be the same port: then the message is dismissed.
  - A departure or an arrival stated as a date is compared by its day: the port's day where its time zone is known (a port in China; for a departure also the zone of the leg's cut-offs, unless that is UTC), else any day the time in force falls on somewhere.
  - Otherwise it waits, to be recorded by hand as the carrier's change (`POST /v1/bookings/{booking_id}/carrier-change`). On a booking whose change was asked for, it waits as most likely that change's confirmation (`/change-confirmed`).
- **A confirmation of a rejected, declined or cancelled booking** waits: a booking the carrier takes back is booked again.
- **An amendment or a cancellation asked for:** the booking stays `CONFIRMED` or `PENDING_AMENDMENT`, and the answer is in `amendedBookingStatus` or `bookingCancellationStatus`, its reason in the feedbacks of the notification or of `amendedBooking`.
  - **While the booking's change is open in BOOK**, the answer waits, to be recorded by hand: `AMENDMENT_CONFIRMED` (`/change-confirmed`), `AMENDMENT_DECLINED` and `AMENDMENT_CANCELLED` (`/change-refused`).
  - **While its cancellation is open**, `CANCELLATION_DECLINED` waits, to be recorded by hand as the cancellation's refusal (`/cancellation-refused`, V2.201): the booking is again what it was before the cancellation was asked for, with its capacity. Until the cancellation's answer is recorded, BOOK takes neither a confirmation nor a carrier's change; a notification that brings one waits, to be replayed once it is.
  - The to-do also says what else in the content differs from the capacity in force, and when the notification is older than the request: it may answer an earlier one.
  - Once BOOK has the answer to a change, later notifications that repeat it are read by their content.
  - A confirmation of the same content sent after the request, which mentions neither, waits as well: a carrier that confirms again may have dropped the request.
  - `AMENDMENT_RECEIVED` and `CANCELLATION_RECEIVED` change nothing.
- **A light notification** (without `booking`) waits for a person to look at what the carrier shows, unless it only says the carrier has received what was asked for.
- **`PENDING_UPDATE`, `PENDING_AMENDMENT`:** the carrier asks for more; they wait as a to-do with its feedbacks. A `PENDING_AMENDMENT` that only says the change or the cancellation was received is recorded only.
- **`CANCELLED`, `CANCELLATION_CONFIRMED`:** wait, to be recorded by hand as the cancellation's confirmation, the carrier's decline or its rejection. For a booking that has ended in BOOK they are recorded only.
- **`RECEIVED` or `UPDATE_RECEIVED` while the booking waits for its cancellation:** waits, with the feedbacks: a carrier that does not cancel an unconfirmed booking says so by stating it as it was. If it did, the refusal is recorded by hand (`/cancellation-refused`).
- **Any other `UPDATE_RECEIVED`, and `COMPLETED`:** recorded only.

## What waits

An event whose object Cargo does not find, which a context refuses, or which cannot be read waits as an inbound to-do: on the to-do list (module `PLATFORM`) of whoever reads EVT, with why.
- **Read:** `GET /v1/inbound-messages?status=TO_DO` and `GET /v1/inbound-messages/{connection_id}/{message_id}` (`evt:Read`). Each event is shown with its outcome (`APPLIED` with its target, `RECORDED` or `TO_DO` with the reason). The raw message is an evidence file (`storage_id`) of SEA, AIR or BOOK.
- **Replay:** `POST .../replay` converts again the events still waiting, once their cause is put right; for example, SEA has the container's visit now. The message names who replayed it last.
- **Dismiss:** `POST .../dismiss` with a `reason` closes the message (`evt:ResolveInboundMessages`).
- Manual entry stays as it was.
