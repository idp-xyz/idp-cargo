-- IDP-Cargo EVT V2.151 / PostgreSQL 16. Run only as the migrator role, never at service start. Export customs joined to
-- tracking (验收标准_阶段7_报关与舱单.md 六 V2.150 7, 十三): EVT's settings gain three items, each with its loosest value,
-- "not set", as its default and no preset figure (as 000003's): evt.LeadCustomsRelease (AHEAD with minutes, WHEN_MISSED,
-- NOT_CHECKED), evt.LimitCustomsHold and evt.LimitDeclarationRejected (WITHIN with minutes, NONE); exception_case's kinds
-- gain CUSTOMS_HOLD and DECLARATION_REJECTED. The four settings functions of 000003 are redefined whole here with the
-- new items (000004 changed none of them); the rows written before keep their meaning.
-- Locks: exception_case's kind check is replaced (an ACCESS EXCLUSIVE lock on that table, briefly).

CREATE OR REPLACE FUNCTION cargo_evt.settings_rank(item text, value text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES
    ('evt.LeadCargoAcceptance', 'AHEAD', 0), ('evt.LeadCargoAcceptance', 'WHEN_MISSED', 1), ('evt.LeadCargoAcceptance', 'NOT_CHECKED', 2),
    ('evt.LeadSecurityScreening', 'AHEAD', 0), ('evt.LeadSecurityScreening', 'WHEN_MISSED', 1), ('evt.LeadSecurityScreening', 'NOT_CHECKED', 2),
    ('evt.LeadManifest', 'AHEAD', 0), ('evt.LeadManifest', 'WHEN_MISSED', 1), ('evt.LeadManifest', 'NOT_CHECKED', 2),
    ('evt.LeadCYFullContainer', 'AHEAD', 0), ('evt.LeadCYFullContainer', 'WHEN_MISSED', 1), ('evt.LeadCYFullContainer', 'NOT_CHECKED', 2),
    ('evt.LeadVGM', 'AHEAD', 0), ('evt.LeadVGM', 'WHEN_MISSED', 1), ('evt.LeadVGM', 'NOT_CHECKED', 2),
    ('evt.OverdueAirDeparted', 'AFTER', 0), ('evt.OverdueAirDeparted', 'NOT_CHECKED', 1), ('evt.OverdueAirArrived', 'AFTER', 0),
    ('evt.OverdueAirArrived', 'NOT_CHECKED', 1), ('evt.OverdueSeaDeparted', 'AFTER', 0), ('evt.OverdueSeaDeparted', 'NOT_CHECKED', 1),
    ('evt.OverdueSeaArrived', 'AFTER', 0), ('evt.OverdueSeaArrived', 'NOT_CHECKED', 1), ('evt.OverduePickedUp', 'AFTER', 0),
    ('evt.OverduePickedUp', 'NOT_CHECKED', 1), ('evt.OverdueReceivedFromFlight', 'AFTER', 0), ('evt.OverdueReceivedFromFlight', 'NOT_CHECKED', 1),
    ('evt.OverdueDevanned', 'AFTER', 0), ('evt.OverdueDevanned', 'NOT_CHECKED', 1), ('evt.OverdueDestinationReleased', 'AFTER', 0),
    ('evt.OverdueDestinationReleased', 'NOT_CHECKED', 1), ('evt.OverdueArrivalNotified', 'AFTER', 0), ('evt.OverdueArrivalNotified', 'NOT_CHECKED', 1),
    ('evt.OverdueCollected', 'AFTER', 0), ('evt.OverdueCollected', 'NOT_CHECKED', 1), ('evt.OverdueOutForDelivery', 'AFTER', 0),
    ('evt.OverdueOutForDelivery', 'NOT_CHECKED', 1), ('evt.OverdueDelivered', 'AFTER', 0), ('evt.OverdueDelivered', 'NOT_CHECKED', 1),
    ('evt.BookingUnanswered', 'AFTER', 0), ('evt.BookingUnanswered', 'NOT_CHECKED', 1), ('evt.LimitOffload', 'WITHIN', 0),
    ('evt.LimitOffload', 'NONE', 1), ('evt.LimitCapacityChange', 'WITHIN', 0), ('evt.LimitCapacityChange', 'NONE', 1),
    ('evt.LimitEvidenceConflict', 'WITHIN', 0), ('evt.LimitEvidenceConflict', 'NONE', 1), ('evt.LimitDeadline', 'WITHIN', 0),
    ('evt.LimitDeadline', 'NONE', 1), ('evt.LimitOverdue', 'WITHIN', 0), ('evt.LimitOverdue', 'NONE', 1),
    ('evt.LimitBookingUnanswered', 'WITHIN', 0), ('evt.LimitBookingUnanswered', 'NONE', 1),
    ('evt.LeadCustomsRelease', 'AHEAD', 0), ('evt.LeadCustomsRelease', 'WHEN_MISSED', 1), ('evt.LeadCustomsRelease', 'NOT_CHECKED', 2),
    ('evt.LimitCustomsHold', 'WITHIN', 0), ('evt.LimitCustomsHold', 'NONE', 1), ('evt.LimitDeclarationRejected', 'WITHIN', 0),
    ('evt.LimitDeclarationRejected', 'NONE', 1)) AS v(i, x, r)
  WHERE v.i = item AND v.x = value
$fn$;

CREATE OR REPLACE FUNCTION cargo_evt.settings_default_rank(item text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES
    ('evt.LeadCargoAcceptance', 2), ('evt.LeadSecurityScreening', 2), ('evt.LeadManifest', 2), ('evt.LeadCYFullContainer', 2),
    ('evt.LeadVGM', 2), ('evt.OverdueAirDeparted', 1), ('evt.OverdueAirArrived', 1), ('evt.OverdueSeaDeparted', 1),
    ('evt.OverdueSeaArrived', 1), ('evt.OverduePickedUp', 1), ('evt.OverdueReceivedFromFlight', 1), ('evt.OverdueDevanned', 1),
    ('evt.OverdueDestinationReleased', 1), ('evt.OverdueArrivalNotified', 1), ('evt.OverdueCollected', 1), ('evt.OverdueOutForDelivery', 1),
    ('evt.OverdueDelivered', 1), ('evt.BookingUnanswered', 1), ('evt.LimitOffload', 1), ('evt.LimitCapacityChange', 1),
    ('evt.LimitEvidenceConflict', 1), ('evt.LimitDeadline', 1), ('evt.LimitOverdue', 1), ('evt.LimitBookingUnanswered', 1),
    ('evt.LeadCustomsRelease', 2), ('evt.LimitCustomsHold', 1), ('evt.LimitDeclarationRejected', 1)) AS v(i, r) WHERE v.i = item
$fn$;

CREATE OR REPLACE FUNCTION cargo_evt.settings_param_max(item text, value text) RETURNS bigint LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.m FROM (VALUES
    ('evt.LeadCargoAcceptance', 'AHEAD', 43200::bigint), ('evt.LeadSecurityScreening', 'AHEAD', 43200::bigint), ('evt.LeadManifest', 'AHEAD', 43200::bigint),
    ('evt.LeadCYFullContainer', 'AHEAD', 43200::bigint), ('evt.LeadVGM', 'AHEAD', 43200::bigint), ('evt.OverdueAirDeparted', 'AFTER', 43200::bigint),
    ('evt.OverdueAirArrived', 'AFTER', 43200::bigint), ('evt.OverdueSeaDeparted', 'AFTER', 43200::bigint), ('evt.OverdueSeaArrived', 'AFTER', 43200::bigint),
    ('evt.OverduePickedUp', 'AFTER', 43200::bigint), ('evt.OverdueReceivedFromFlight', 'AFTER', 43200::bigint), ('evt.OverdueDevanned', 'AFTER', 43200::bigint),
    ('evt.OverdueDestinationReleased', 'AFTER', 43200::bigint), ('evt.OverdueArrivalNotified', 'AFTER', 43200::bigint), ('evt.OverdueCollected', 'AFTER', 43200::bigint),
    ('evt.OverdueOutForDelivery', 'AFTER', 43200::bigint), ('evt.OverdueDelivered', 'AFTER', 43200::bigint), ('evt.BookingUnanswered', 'AFTER', 43200::bigint),
    ('evt.LimitOffload', 'WITHIN', 43200::bigint), ('evt.LimitCapacityChange', 'WITHIN', 43200::bigint), ('evt.LimitEvidenceConflict', 'WITHIN', 43200::bigint),
    ('evt.LimitDeadline', 'WITHIN', 43200::bigint), ('evt.LimitOverdue', 'WITHIN', 43200::bigint), ('evt.LimitBookingUnanswered', 'WITHIN', 43200::bigint),
    ('evt.LeadCustomsRelease', 'AHEAD', 43200::bigint), ('evt.LimitCustomsHold', 'WITHIN', 43200::bigint),
    ('evt.LimitDeclarationRejected', 'WITHIN', 43200::bigint)) AS v(i, x, m)
  WHERE v.i = item AND v.x = value
$fn$;

CREATE OR REPLACE FUNCTION cargo_evt.settings_param_direction(item text, value text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.d FROM (VALUES
    ('evt.LeadCargoAcceptance', 'AHEAD', -1), ('evt.LeadSecurityScreening', 'AHEAD', -1), ('evt.LeadManifest', 'AHEAD', -1),
    ('evt.LeadCYFullContainer', 'AHEAD', -1), ('evt.LeadVGM', 'AHEAD', -1), ('evt.OverdueAirDeparted', 'AFTER', 1),
    ('evt.OverdueAirArrived', 'AFTER', 1), ('evt.OverdueSeaDeparted', 'AFTER', 1), ('evt.OverdueSeaArrived', 'AFTER', 1),
    ('evt.OverduePickedUp', 'AFTER', 1), ('evt.OverdueReceivedFromFlight', 'AFTER', 1), ('evt.OverdueDevanned', 'AFTER', 1),
    ('evt.OverdueDestinationReleased', 'AFTER', 1), ('evt.OverdueArrivalNotified', 'AFTER', 1), ('evt.OverdueCollected', 'AFTER', 1),
    ('evt.OverdueOutForDelivery', 'AFTER', 1), ('evt.OverdueDelivered', 'AFTER', 1), ('evt.BookingUnanswered', 'AFTER', 1),
    ('evt.LimitOffload', 'WITHIN', 1), ('evt.LimitCapacityChange', 'WITHIN', 1), ('evt.LimitEvidenceConflict', 'WITHIN', 1),
    ('evt.LimitDeadline', 'WITHIN', 1), ('evt.LimitOverdue', 'WITHIN', 1), ('evt.LimitBookingUnanswered', 'WITHIN', 1),
    ('evt.LeadCustomsRelease', 'AHEAD', -1), ('evt.LimitCustomsHold', 'WITHIN', 1), ('evt.LimitDeclarationRejected', 'WITHIN', 1)) AS v(i, x, d)
  WHERE v.i = item AND v.x = value
$fn$;

ALTER TABLE cargo_evt.exception_case DROP CONSTRAINT exception_case_kind_check,
  ADD CONSTRAINT exception_case_kind_check
    CHECK (kind IN ('OFFLOAD','CAPACITY_CHANGE','EVIDENCE_CONFLICT','DEADLINE','OVERDUE','BOOKING_UNANSWERED','CUSTOMS_HOLD','DECLARATION_REJECTED'));
