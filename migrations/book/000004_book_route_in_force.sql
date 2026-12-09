-- IDP-Cargo BOOK, stage 5's closing (V2.136) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- A booking's route, which the bookings sharing a MAWB must agree on (000003), is its latest request the carrier did not
-- refuse (the audit of V2.132, SP-C6): a change the carrier refused (CHANGE_REFUSED, or a first request REJECTED) leaves
-- the route of the request before it, so another booking of the same consolidation and route still shares the MAWB. A
-- request not answered yet still counts, so a booking under a shared MAWB is still refused a request to another route.
-- Redefines 000003's cargo_book.booking_route; 000001 through 000003 are otherwise unchanged.
CREATE OR REPLACE FUNCTION cargo_book.booking_route(p_tenant text, p_booking text, OUT origin text, OUT destination text) LANGUAGE sql STABLE AS $fn$
  WITH v AS (SELECT max(q.version_no) AS version_no FROM cargo_book.booking_request_version q WHERE q.tenant_id = p_tenant AND q.booking_id = p_booking
      AND NOT EXISTS (SELECT 1 FROM cargo_book.carrier_response r WHERE r.tenant_id = q.tenant_id AND r.booking_id = q.booking_id
        AND r.answers_request_version = q.version_no AND r.kind IN ('REJECTED','CHANGE_REFUSED')))
  SELECT (SELECT l.loading_code FROM cargo_book.booking_request_leg l, v WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no LIMIT 1),
    (SELECT l.discharge_code FROM cargo_book.booking_request_leg l, v WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no DESC LIMIT 1)
$fn$;
