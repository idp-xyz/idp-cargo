-- IDP-Cargo BOOK (V2.200) / PostgreSQL 16. Run only as the migrator role, never at service start.
-- 验收标准_阶段12_试点准备.md 八 4: the reference a carrier gives a booking request has up to 100 characters in DCSA Booking
-- 2.0.4 (carrierBookingRequestReference; its example is a UUID of 36). BOOK took 35 and left a longer one out, so that the
-- carrier's next answer, which names the booking by it alone, found none. The other references keep their 35. The check
-- 000001 wrote on the column is replaced by one of the table; no row changes: every value kept so far fits it.

ALTER TABLE cargo_book.carrier_reference DROP CONSTRAINT carrier_reference_value_check;
ALTER TABLE cargo_book.carrier_reference ADD CONSTRAINT carrier_reference_length
  CHECK (length(btrim(value)) BETWEEN 1 AND CASE WHEN ref_type = 'CARRIER_REQUEST_ACK' THEN 100 ELSE 35 END AND value = upper(value));
