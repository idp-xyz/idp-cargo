-- IDP-Cargo BOOK V2.119 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- ULDs on an AIR booking (stage 5; the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md): a request version
-- and a confirmed capacity line may name a number of ULDs of an IATA type, each with what the airline said of it: its
-- deck, its total-gross limit and what that limit is (a position, an aircraft), its cargo-weight limit and its contour.
-- The line's gross weight is then the whole booking's cargo-weight allowance across its ULDs and its loose cargo.
--   booking_request_uld: the ULDs a request version asks for, one row per type, deck and contour.
--   capacity_uld: the ULDs a confirmed capacity line grants, likewise.
-- What the database refuses: a type that is not an IATA ULD type code of a container (A, D, R) or a pallet (P, F); a
-- count outside 1 to 99; a deck other than MAIN_DECK or LOWER_DECK; a limit below 1 kg; a cargo limit above the gross
-- limit; a gross limit without what it is, or what it is without the limit; a contour other than 1 to 8 capitals and
-- digits; ULDs on a booking that is not an AIR_CONSOL booking; a change of any row; another tenant's rows. Only the
-- domain keeps that an AIR line asks for pieces or ULDs (its pieces may be left to the build-up).
-- Two new tables; no row of 000001 changes.

CREATE TABLE cargo_book.booking_request_uld (
 tenant_id text NOT NULL,
 booking_id text NOT NULL,
 version_no integer NOT NULL,
 uld_type text NOT NULL,
 count integer NOT NULL,
 deck text NOT NULL DEFAULT '',
 max_gross_kg integer,
 max_cargo_kg integer,
 contour text NOT NULL DEFAULT '',
 basis text,
 PRIMARY KEY (tenant_id, booking_id, version_no, uld_type, deck, contour),
 FOREIGN KEY (tenant_id, booking_id, version_no) REFERENCES cargo_book.booking_request_version (tenant_id, booking_id, version_no),
 CONSTRAINT booking_request_uld_figures CHECK (uld_type ~ '^[ADRPF][A-Z]{2}$' AND count BETWEEN 1 AND 99 AND deck IN ('', 'MAIN_DECK', 'LOWER_DECK')
   AND (max_gross_kg IS NULL OR max_gross_kg >= 1) AND (max_cargo_kg IS NULL OR max_cargo_kg >= 1)
   AND (max_gross_kg IS NULL OR max_cargo_kg IS NULL OR max_cargo_kg <= max_gross_kg) AND (contour = '' OR contour ~ '^[A-Z0-9]{1,8}$')
   AND (max_gross_kg IS NULL) = (basis IS NULL) AND (basis IS NULL OR (length(basis) BETWEEN 1 AND 200 AND basis = btrim(basis))))
);

CREATE TABLE cargo_book.capacity_uld (
 tenant_id text NOT NULL,
 booking_id text NOT NULL,
 version_no integer NOT NULL,
 line_no integer NOT NULL,
 uld_type text NOT NULL,
 count integer NOT NULL,
 deck text NOT NULL DEFAULT '',
 max_gross_kg integer,
 max_cargo_kg integer,
 contour text NOT NULL DEFAULT '',
 basis text,
 PRIMARY KEY (tenant_id, booking_id, version_no, line_no, uld_type, deck, contour),
 FOREIGN KEY (tenant_id, booking_id, version_no, line_no) REFERENCES cargo_book.capacity_line (tenant_id, booking_id, version_no, line_no),
 CONSTRAINT capacity_uld_figures CHECK (uld_type ~ '^[ADRPF][A-Z]{2}$' AND count BETWEEN 1 AND 99 AND deck IN ('', 'MAIN_DECK', 'LOWER_DECK')
   AND (max_gross_kg IS NULL OR max_gross_kg >= 1) AND (max_cargo_kg IS NULL OR max_cargo_kg >= 1)
   AND (max_gross_kg IS NULL OR max_cargo_kg IS NULL OR max_cargo_kg <= max_gross_kg) AND (contour = '' OR contour ~ '^[A-Z0-9]{1,8}$')
   AND (max_gross_kg IS NULL) = (basis IS NULL) AND (basis IS NULL OR (length(basis) BETWEEN 1 AND 200 AND basis = btrim(basis))))
);

-- Only an AIR_CONSOL booking names ULDs.
CREATE FUNCTION cargo_book.check_uld_booking_kind() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM cargo_book.carrier_booking b WHERE b.tenant_id = NEW.tenant_id AND b.booking_id = NEW.booking_id AND b.kind = 'AIR_CONSOL') THEN
    RAISE EXCEPTION 'cargo_book: booking %/% is not an AIR_CONSOL booking and names no ULD', NEW.tenant_id, NEW.booking_id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'uld_air_booking';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER booking_request_uld_air BEFORE INSERT ON cargo_book.booking_request_uld FOR EACH ROW EXECUTE FUNCTION cargo_book.check_uld_booking_kind();
CREATE TRIGGER capacity_uld_air BEFORE INSERT ON cargo_book.capacity_uld FOR EACH ROW EXECUTE FUNCTION cargo_book.check_uld_booking_kind();

CREATE TRIGGER booking_request_uld_immutable BEFORE UPDATE OR DELETE ON cargo_book.booking_request_uld
  FOR EACH ROW EXECUTE FUNCTION cargo_book.reject_row_change();
CREATE TRIGGER capacity_uld_immutable BEFORE UPDATE OR DELETE ON cargo_book.capacity_uld
  FOR EACH ROW EXECUTE FUNCTION cargo_book.reject_row_change();

ALTER TABLE cargo_book.booking_request_uld ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_book.booking_request_uld FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_book.booking_request_uld USING (tenant_id = current_setting('app.tenant_id', true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id', true));
ALTER TABLE cargo_book.capacity_uld ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_book.capacity_uld FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_book.capacity_uld USING (tenant_id = current_setting('app.tenant_id', true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id', true));
