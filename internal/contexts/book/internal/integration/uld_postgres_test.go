//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The owner's example of 2026-12-02: two PMC on the main deck, 6,000 kg of cargo across them; and loose AKE without limits.
var (
	pmc = api.CapacityULD{Type: "PMC", Count: 2, Deck: "MAIN_DECK", MaxGrossKg: 6800, MaxCargoKg: 6680, Contour: "Q7", Basis: "主舱板位 B77F"}
	ake = api.CapacityULD{Type: "AKE", Count: 3}
)

// uldBooking drafts, sends and confirms B-U through BOOK: two PMC and three AKE with no pieces, confirmed on two lines.
func uldBooking(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	weight := kernel.Quantity{Unit: "KGM", Amount: 6000}
	if _, err := f.module.DraftCarrierBooking(ctx, api.DraftCarrierBooking{CommandID: "draft-U", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-U",
		Kind: api.KindAirConsol, LegalEntityID: "LE", CarrierPartyID: "MU", ConsolidationID: "C-U", Request: api.Request{Legs: []api.RequestedLeg{{
			Loading: unlocode("CNPVG"), Discharge: unlocode("USJFK"), Flight: "MU587", DepartureDate: f.etd.Format(time.DateOnly)}},
			Capacity: api.Capacity{GrossWeight: weight, ULDs: []api.CapacityULD{pmc, ake}}}, OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.RecordBookingRequestSent(ctx, api.RecordBookingRequestSent{CommandID: "sent-U", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-U", ExpectedRevision: 1, Channel: api.ChannelEmail, Evidence: f.evidence(1), OccurredAt: f.at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	lines := f.lines(0, f.etd)
	lines = append(lines, f.lines(0, f.etd)...)
	lines[0].Capacity, lines[1].Capacity = api.Capacity{GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 5000}, ULDs: []api.CapacityULD{pmc}},
		api.Capacity{Pieces: 30, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 1000}, ULDs: []api.CapacityULD{ake}}
	if _, err := f.module.RecordCarrierConfirmation(ctx, api.RecordCarrierConfirmation{CommandID: "confirm-U", TenantID: f.tenant, ActorID: "ops-2",
		BookingID: "B-U", ExpectedRevision: 2, Answer: f.answer(2, api.CarrierReference{Type: api.ReferenceMAWBNumber, Value: "781-12345675"}),
		Lines: lines, OccurredAt: f.at.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

// TestULDsOnPostgres books two PMC and three AKE with no pieces, confirms them on two lines and reads them back as written.
func TestULDsOnPostgres(t *testing.T) {
	f := newFixture(t)
	uldBooking(t, f)
	b := f.get(t, "B-U")
	if got := b.Request.Capacity.ULDs; !slices.Equal(got, []api.CapacityULD{ake, pmc}) && !slices.Equal(got, []api.CapacityULD{pmc, ake}) {
		t.Fatalf("the request's ULDs: %+v", got)
	}
	if b.Request.Capacity.Pieces != 0 || b.Capacity.Reason != "INITIAL" || len(b.Capacity.Lines) != 2 ||
		!slices.Equal(b.Capacity.Lines[0].Capacity.ULDs, []api.CapacityULD{pmc}) || !slices.Equal(b.Capacity.Lines[1].Capacity.ULDs, []api.CapacityULD{ake}) {
		t.Fatalf("the capacity: %s %+v", b.Capacity.Reason, b.Capacity.Lines)
	}
}

// refusal is the SQLSTATE and constraint of a refused write ("" when it was not refused by the database).
func refusal(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code + " " + pgErr.ConstraintName
	}
	return ""
}

// TestULDDatabaseRules writes ULD rows past BOOK on the application role. Rows written by BOOK come first; a value the
// database refuses is refused at once by its check, and a row of good values written into a version BOOK wrote before is
// refused at commit (uld_with_parent).
func TestULDDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	uldBooking(t, f)
	if _, err := f.module.DraftCarrierBooking(ctx, api.DraftCarrierBooking{CommandID: "draft-S", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-S",
		Kind: api.KindSeaLCLConsolEquipment, LegalEntityID: "LE", CarrierPartyID: "COSCO", ConsolidationID: "C-S", Request: api.Request{Legs: []api.RequestedLeg{{
			Loading: unlocode("CNSHG"), Discharge: unlocode("DEHAM"), Vessel: "COSCO SHIPPING ARIES", Voyage: "045W", DepartureDate: f.etd.Format(time.DateOnly)}},
			Capacity: api.Capacity{Equipment: []api.Equipment{{SizeType: "45G1", Count: 1}}}}, OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	insert := func(booking, values string) string {
		return `INSERT INTO cargo_book.booking_request_uld (tenant_id,booking_id,version_no,uld_type,count,deck,max_gross_kg,max_cargo_kg,contour,basis)
          VALUES ($1,'` + booking + `',1,` + values + `)`
	}
	capacity := func(values string) string {
		return `INSERT INTO cargo_book.capacity_uld (tenant_id,booking_id,version_no,line_no,uld_type,count,deck,max_gross_kg,max_cargo_kg,contour,basis)
          VALUES ($1,'B-U',1,1,` + values + `)`
	}
	run := func(sql string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			_, err := e.Exec(ctx, sql, f.tenant)
			return err
		})
	}
	const figures = "23514 booking_request_uld_figures"
	for name, tc := range map[string]struct {
		sql  string
		want string // SQLSTATE and constraint; alternatives separated by |
	}{
		"not a ULD type":                  {insert("B-U", `'XMC',1,'',NULL,NULL,'',NULL`), figures},
		"no count":                        {insert("B-U", `'PAG',0,'',NULL,NULL,'',NULL`), figures},
		"a hundred":                       {insert("B-U", `'PAG',100,'',NULL,NULL,'',NULL`), figures},
		"another deck":                    {insert("B-U", `'PAG',1,'UPPER',NULL,NULL,'',NULL`), figures},
		"a limit of 0":                    {insert("B-U", `'PAG',1,'',0,NULL,'','x'`), figures},
		"cargo above gross":               {insert("B-U", `'PAG',1,'',5000,5001,'','x'`), figures},
		"a gross limit, no basis":         {insert("B-U", `'PAG',1,'',5000,NULL,'',NULL`), figures},
		"a basis, no gross limit":         {insert("B-U", `'PAG',1,'',NULL,4000,'','x'`), figures},
		"a basis padded":                  {insert("B-U", `'PAG',1,'',5000,NULL,'',' x'`), figures},
		"a contour in lower case":         {insert("B-U", `'PAG',1,'',NULL,NULL,'q7',NULL`), figures},
		"a capacity row too":              {capacity(`'PAG',1,'',5000,5001,'','x'`), "23514 capacity_uld_figures"},
		"a ULD on a sea booking":          {insert("B-S", `'PAG',1,'',NULL,NULL,'',NULL`), "23514 uld_air_booking"},
		"the same entry twice":            {insert("B-U", `'AKE',1,'',NULL,NULL,'',NULL`), "23505 booking_request_uld_pkey"},
		"a line that is not there":        {`INSERT INTO cargo_book.capacity_uld (tenant_id,booking_id,version_no,line_no,uld_type,count) VALUES ($1,'B-U',1,9,'PAG',1)`, "23503 capacity_uld_tenant_id_booking_id_version_no_line_no_fkey"},
		"a ULD added to a request later":  {insert("B-U", `'PAG',1,'',NULL,NULL,'',NULL`), "23514 uld_with_parent"},
		"a ULD added to a capacity later": {capacity(`'PMC',3,'',NULL,NULL,'',NULL`), "23514 uld_with_parent"},
		// the kind trigger runs before the row's tenant is checked, and sees no booking of another tenant
		"another tenant's row": {`INSERT INTO cargo_book.booking_request_uld (tenant_id,booking_id,version_no,uld_type,count)
          VALUES ($1 || '-other','B-U',1,'PAG',1)`, "42501 |23514 uld_air_booking"},
		"a request row changed":  {`UPDATE cargo_book.booking_request_uld SET count=1 WHERE tenant_id=$1`, "42501 |23001 "},
		"a capacity row deleted": {`DELETE FROM cargo_book.capacity_uld WHERE tenant_id=$1`, "42501 |23001 "},
	} {
		got := refusal(run(tc.sql))
		if got == "" || !slices.Contains(strings.Split(tc.want, "|"), got) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
}
