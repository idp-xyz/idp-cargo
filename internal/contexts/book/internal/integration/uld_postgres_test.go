//go:build integration

package integration

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The owner's example of 2026-12-02: two PMC on the main deck, 6,000 kg of cargo across them; and loose AKE without limits.
var (
	pmc = api.CapacityULD{Type: "PMC", Count: 2, Deck: "MAIN_DECK", MaxGrossKg: 6800, MaxCargoKg: 6680, Contour: "Q7", Basis: "主舱板位 B77F"}
	ake = api.CapacityULD{Type: "AKE", Count: 3}
)

// TestULDsOnPostgres books two PMC and three AKE with no pieces, confirms them on two lines and reads them back as written.
func TestULDsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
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
	b := f.get(t, "B-U")
	if got := b.Request.Capacity.ULDs; !slices.Equal(got, []api.CapacityULD{ake, pmc}) && !slices.Equal(got, []api.CapacityULD{pmc, ake}) {
		t.Fatalf("the request's ULDs: %+v", got)
	}
	if b.Request.Capacity.Pieces != 0 || b.Capacity.Reason != "INITIAL" || len(b.Capacity.Lines) != 2 ||
		!slices.Equal(b.Capacity.Lines[0].Capacity.ULDs, []api.CapacityULD{pmc}) || !slices.Equal(b.Capacity.Lines[1].Capacity.ULDs, []api.CapacityULD{ake}) {
		t.Fatalf("the capacity: %s %+v", b.Capacity.Reason, b.Capacity.Lines)
	}
}

// TestULDDatabaseRules writes ULD rows past BOOK on the application role.
func TestULDDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.draft(t, "B-1", "C-1")
	if _, err := f.module.RecordCarrierConfirmation(ctx, f.confirm("B-1", "781-12345675", 2)); err != nil {
		t.Fatal(err)
	}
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
          VALUES ($1,'B-1',1,1,` + values + `)`
	}
	run := func(sql string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			_, err := e.Exec(ctx, sql, f.tenant)
			return err
		})
	}
	// what the database accepts, so that each refusal below is the one value it changes
	for _, ok := range []string{insert("B-1", `'PMC',2,'MAIN_DECK',6800,6680,'Q7','B77F'`), insert("B-1", `'AKE',3,'',NULL,NULL,'',NULL`),
		capacity(`'PMC',2,'MAIN_DECK',6800,6680,'Q7','B77F'`)} {
		if err := run(ok); err != nil {
			t.Fatalf("a valid row: %v", err)
		}
	}
	for name, tc := range map[string]struct {
		sql   string
		state string
	}{
		"not a ULD type":           {insert("B-1", `'XMC',1,'',NULL,NULL,'',NULL`), "23514"},
		"no count":                 {insert("B-1", `'PAG',0,'',NULL,NULL,'',NULL`), "23514"},
		"a hundred":                {insert("B-1", `'PAG',100,'',NULL,NULL,'',NULL`), "23514"},
		"another deck":             {insert("B-1", `'PAG',1,'UPPER',NULL,NULL,'',NULL`), "23514"},
		"a limit of 0":             {insert("B-1", `'PAG',1,'',0,NULL,'','x'`), "23514"},
		"cargo above gross":        {insert("B-1", `'PAG',1,'',5000,5001,'','x'`), "23514"},
		"a gross limit, no basis":  {insert("B-1", `'PAG',1,'',5000,NULL,'',NULL`), "23514"},
		"a basis, no gross limit":  {insert("B-1", `'PAG',1,'',NULL,4000,'','x'`), "23514"},
		"a basis padded":           {insert("B-1", `'PAG',1,'',5000,NULL,'',' x'`), "23514"},
		"a contour in lower case":  {insert("B-1", `'PAG',1,'',NULL,NULL,'q7',NULL`), "23514"},
		"a ULD on a sea booking":   {insert("B-S", `'PAG',1,'',NULL,NULL,'',NULL`), "23514"},
		"the same entry twice":     {insert("B-1", `'AKE',1,'',NULL,NULL,'',NULL`), "23505"},
		"a line that is not there": {`INSERT INTO cargo_book.capacity_uld (tenant_id,booking_id,version_no,line_no,uld_type,count) VALUES ($1,'B-1',1,9,'PAG',1)`, "23503"},
		"a capacity row too":       {capacity(`'PAG',1,'',5000,5001,'','x'`), "23514"},
		// the kind trigger runs before the row's tenant is checked, and sees no booking of another tenant
		"another tenant's row": {`INSERT INTO cargo_book.booking_request_uld (tenant_id,booking_id,version_no,uld_type,count)
          VALUES ($1 || '-other','B-1',1,'PAG',1)`, "42501|23514"},
		"a request row changed":  {`UPDATE cargo_book.booking_request_uld SET count=1 WHERE tenant_id=$1`, "42501|23001"},
		"a capacity row deleted": {`DELETE FROM cargo_book.capacity_uld WHERE tenant_id=$1`, "42501|23001"},
	} {
		err := run(tc.sql)
		if state := sqlState(err); state == "" || !strings.Contains(tc.state, state) {
			t.Errorf("%s: %v (state %s), want %s", name, err, state, tc.state)
		}
	}
}
