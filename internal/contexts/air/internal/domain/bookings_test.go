package domain

import (
	"errors"
	"testing"
	"time"
)

// V2.129 (验收标准 八.6a, 八.6b 2, 八.6c 2): BK-2 of C-1 joins the movement under its MAWB with two lines, the second on
// the next day's flight; houses fly on their own lines; the master names the earliest first leg and lists each routing's
// cargo; BK-2 is taken off once no house is on it.
func TestOneMasterLinksSeveralBookingsAndFlights(t *testing.T) {
	m := opened(t)
	etd := t0.Add(72 * time.Hour)
	bk2 := booking(1, etd)
	bk2.BookingID = "BK-2"
	bk2.Lines = append(bk2.Lines, BookingLine{No: 2, Segments: []Segment{{Flight: "MU5041", From: pvg, To: jfk, ETD: etd.Add(24 * time.Hour)}}})
	other := bk2
	other.MAWB = "781-23456786"
	if err := m.LinkBooking(other, "ops-1", t0.Add(time.Hour)); !errors.Is(err, ErrInvalidBooking) {
		t.Fatalf("a booking under another MAWB: %v", err)
	}
	if err := m.LinkBooking(bk2, "ops-1", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := m.Bookings(); len(got) != 2 || got[0].BookingID != "BK-1" || got[1].BookingID != "BK-2" || m.Current().BookingID != "BK-1" {
		t.Fatalf("the bookings linked: %+v", got)
	}
	at := t0.Add(2 * time.Hour)
	h1, h2, h3 := plan("SH-1", 1), plan("SH-2", 1), plan("SH-3", 1)
	h2.BookingID, h2.CapacityVersion, h2.Line = "BK-2", 1, 2 // the next day's flight
	h3.BookingID, h3.CapacityVersion, h3.Line = "BK-2", 1, 1 // the same flight as BK-1's
	bad := plan("SH-4", 1)
	bad.BookingID, bad.CapacityVersion, bad.Line = "BK-2", 1, 3
	if err := m.Associate(bad, "SHA0000004", "ops-1", at); !errors.Is(err, ErrInvalidBooking) {
		t.Fatalf("a line the booking has not: %v", err)
	}
	for i, p := range []Plan{h1, h2, h3} {
		if err := m.Associate(p, []string{"SHA0000001", "SHA0000002", "SHA0000003"}[i], "ops-1", at); err != nil {
			t.Fatal(err)
		}
	}
	f := m.docFacts(1, RuleS1)
	if len(f.Flights) != 1 || f.Flights[0].Flight != "MU587" || len(f.FlightParts) != 2 || f.FlightParts[0].Pieces != 12 ||
		f.FlightParts[1].Flights[0].Flight != "MU5041" || f.FlightParts[1].Pieces != 6 || f.FlightParts[1].Houses[0] != "SHA0000002" {
		t.Fatalf("the first leg MU587 and the cargo of each routing: %+v / %+v", f.Flights, f.FlightParts)
	}
	if err := m.UnlinkBooking("BK-1", "the MAWB's", "ops-1", at); !errors.Is(err, ErrInvalidBooking) {
		t.Fatalf("the MAWB's booking taken off: %v", err)
	}
	if err := m.UnlinkBooking("BK-2", "space released", "ops-1", at); !errors.Is(err, ErrInvalidBooking) {
		t.Fatalf("a booking with houses on it taken off: %v", err)
	}
	for _, p := range []Plan{h2, h3} {
		p.ConsolidationID = ""
		if err := m.EndAssociation(p, "ops-1", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.UnlinkBooking("BK-2", "space released", "ops-1", at); err != nil {
		t.Fatal(err)
	}
	if got := m.Bookings(); len(got) != 1 {
		t.Fatalf("BK-2 taken off: %+v", got)
	}
	if err := m.Associate(h3, "SHA0000005", "ops-1", at); !errors.Is(err, ErrInvalidBooking) {
		t.Fatalf("a house on a booking taken off: %v", err)
	}
	if f = m.docFacts(1, RuleS1); len(f.FlightParts) != 0 || f.Flights[0].Flight != "MU587" {
		t.Fatalf("one routing again: %+v", f)
	}
	if _, err := RestoreMovement(m.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	st := m.State()
	st.Unlinks[0].BookingID = "BK-1"
	if _, err := RestoreMovement(st); !errors.Is(err, ErrInvalidMovement) {
		t.Fatalf("an unlink of the MAWB's booking restored: %v", err)
	}
}

// 八.6d 2 (the review of V2.129, H3, M1, M2, M4): a house is its booking, capacity version and line, as FUL links it; a
// newer version keeps every house's line; the same version links again after the booking was taken off; a house
// associated before V2.129 matches the MAWB booking's current first line.
func TestAHouseIsItsBookingVersionAndLine(t *testing.T) {
	m := opened(t)
	etd := t0.Add(72 * time.Hour)
	at := t0.Add(time.Hour)
	bk2 := booking(1, etd)
	bk2.BookingID = "BK-2"
	bk2.Lines = append(bk2.Lines, BookingLine{No: 2, Segments: []Segment{{Flight: "MU5041", From: pvg, To: jfk, ETD: etd.Add(24 * time.Hour)}}})
	if err := m.LinkBooking(bk2, "ops-1", at); err != nil {
		t.Fatal(err)
	}
	old := plan("SH-1", 1) // associated as before V2.129: no line
	if err := m.Associate(old, "SHA0000001", "ops-1", at); err != nil {
		t.Fatal(err)
	}
	h2 := plan("SH-2", 1)
	h2.BookingID, h2.CapacityVersion, h2.Line = "BK-2", 1, 2
	if err := m.Associate(h2, "SHA0000002", "ops-1", at); err != nil {
		t.Fatal(err)
	}
	linked := old
	linked.BookingID, linked.CapacityVersion, linked.Line = "BK-1", 1, 1
	if e := m.Houses()[0]; !m.sameLine(e, linked) || !m.sameLine(e, old) {
		t.Fatal("a house of before V2.129 flies on the MAWB booking's first line")
	}
	// version 2 drops line 2, SH-2's: AIR takes it (the carrier's fact); SH-2 then flies on no line, stale until FUL links it on
	// version 2 and AIR refreshes it (the check of the corrections, N1)
	v2 := bk2
	v2.CapacityVersion, v2.Revision = 2, 5
	v2.Lines = v2.Lines[:1]
	if err := m.LinkBooking(v2, "ops-1", at); err != nil {
		t.Fatalf("version 2 dropping SH-2's line: %v", err)
	}
	if e := m.Houses()[1]; m.sameLine(e, h2) || len(m.flightsOf(e)) != 0 {
		t.Fatal("SH-2 on version 1's line 2 is on no line now, and stale")
	}
	h3 := plan("SH-3", 1)
	h3.BookingID, h3.CapacityVersion, h3.Line = "BK-2", 1, 1
	if err := m.Associate(h3, "SHA0000003", "ops-1", at); !errors.Is(err, ErrInvalidBooking) {
		t.Fatalf("a house on version 1 while version 2 is linked: %v", err)
	}
	h2.CapacityVersion, h2.Line = 2, 1
	if err := m.Refresh(h2, "ops-1", at); err != nil {
		t.Fatalf("SH-2 refreshed to version 2's line 1: %v", err)
	}
	if e := m.Houses()[1]; !m.sameLine(e, h2) {
		t.Fatalf("SH-2 on version 2: %+v", e)
	}
	h2.ConsolidationID = ""
	if err := m.EndAssociation(h2, "ops-1", at); err != nil {
		t.Fatal(err)
	}
	if err := m.UnlinkBooking("BK-2", "released", "ops-1", at); err != nil {
		t.Fatal(err)
	}
	if err := m.LinkBooking(v2, "ops-1", at); err != nil {
		t.Fatalf("version 2 linked again after BK-2 was taken off: %v", err)
	}
	if _, err := RestoreMovement(m.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
}
