-- IDP-Cargo BOOK (V2.201) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- 验收标准_阶段12_试点准备.md 九 5: the carrier's refusal to cancel a booking (CANCELLATION_REFUSED), with its reason. The booking is
-- again in the status it had before the cancellation was asked for, with its capacity and allocation; the domain replays its
-- steps for it. Two rules of the database know the new answer:
--   * a refused cancellation answers the cancellation, not the request or the change sent before it: a change still waiting
--     for the carrier on another route keeps the booking out of a shared MAWB (000004's booking_pending_route, redefined);
--   * it states the carrier's reason, as a rejection and a decline do.
-- No row changes: none has the new kind.
-- Locks: ACCESS EXCLUSIVE on carrier_response while its two checks are replaced (its rows are read once for each).

ALTER TABLE cargo_book.carrier_response DROP CONSTRAINT carrier_response_kind_check,
  ADD CONSTRAINT carrier_response_kind_check CHECK (kind IN ('ACKNOWLEDGED','CONFIRMED','REJECTED','CARRIER_CHANGED','CARRIER_DECLINED','CHANGE_CONFIRMED',
    'CHANGE_REFUSED','CANCELLATION_CONFIRMED','CANCELLATION_REFUSED'));
ALTER TABLE cargo_book.carrier_response DROP CONSTRAINT carrier_response_reason,
  ADD CONSTRAINT carrier_response_reason CHECK (kind NOT IN ('REJECTED','CARRIER_DECLINED','CANCELLATION_REFUSED') OR reason_code IS NOT NULL
    OR reason_text IS NOT NULL);

-- A booking's route the carrier has yet to answer: its latest request's when no answer but an acknowledgement, or a refusal to
-- cancel, answers it; no row otherwise.
CREATE OR REPLACE FUNCTION cargo_book.booking_pending_route(p_tenant text, p_booking text) RETURNS TABLE (origin text, destination text) LANGUAGE sql STABLE AS $fn$
  WITH v AS (SELECT q.version_no FROM cargo_book.booking_request_version q WHERE q.tenant_id = p_tenant AND q.booking_id = p_booking
      AND q.version_no = (SELECT max(x.version_no) FROM cargo_book.booking_request_version x WHERE x.tenant_id = p_tenant AND x.booking_id = p_booking)
      AND NOT EXISTS (SELECT 1 FROM cargo_book.carrier_response r WHERE r.tenant_id = q.tenant_id AND r.booking_id = q.booking_id
        AND r.answers_request_version = q.version_no AND r.kind NOT IN ('ACKNOWLEDGED','CANCELLATION_REFUSED')))
  SELECT (SELECT l.loading_code FROM cargo_book.booking_request_leg l WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no LIMIT 1),
    (SELECT l.discharge_code FROM cargo_book.booking_request_leg l WHERE l.tenant_id = p_tenant AND l.booking_id = p_booking
      AND l.version_no = v.version_no ORDER BY l.leg_no DESC LIMIT 1)
  FROM v
$fn$;
