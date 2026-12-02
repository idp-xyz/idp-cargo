package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// pmc is the owner's example of 2026-12-02: two PMC on the main deck, 6,000 kg of cargo across them.
var pmc = ULD{Type: "PMC", Count: 2, Deck: DeckMain, MaxGrossKg: 6800, MaxCargoKg: 6680, Contour: "Q7", Basis: "main-deck position, B77F"}

func uldRequest(us ...ULD) Request {
	r := airRequest()
	r.Capacity = Capacity{GrossWeight: kg(6000), ULDs: us}
	return r
}

func uldLine(pieces int64, etd time.Time, us ...ULD) Line {
	l := airLine(pieces, 6000, etd)
	l.Capacity.ULDs = us
	return l
}

func TestAirBookingNamesULDs(t *testing.T) {
	b, err := DraftBooking("T", "B-U", KindAirConsol, "LE", airline, "C-1", "", uldRequest(pmc), "ops-1", t0)
	if err != nil {
		t.Fatalf("two PMC and their cargo allowance, no pieces yet: %v", err)
	}
	etd := t0.Add(72 * time.Hour)
	if err = errors.Join(
		b.RecordSent(ChannelEmail, evidence, "ops-1", t0.Add(time.Hour)),
		b.RecordConfirmation(answer(Reference{Type: ReferenceMAWBNumber, Value: mawb}), Grant{Lines: []Line{uldLine(0, etd, pmc)}, Edition: "E1"}, "ops-1",
			t0.Add(2*time.Hour)),
	); err != nil {
		t.Fatal(err)
	}
	c, _ := b.Capacity()
	if c.Reason != CapacityInitial || len(c.Lines[0].Capacity.ULDs) != 1 || c.Lines[0].Capacity.ULDs[0] != pmc {
		t.Fatalf("the ULDs as granted, in full: %s %+v", c.Reason, c.Lines[0].Capacity)
	}
	if _, err = RestoreBooking(b.State()); err != nil {
		t.Fatalf("restore: %v", err)
	}

	one := pmc
	one.Count = 1
	three := pmc
	three.Count = 3
	other := ULD{Type: "AKE", Count: 1, Deck: DeckLower}
	for name, tc := range map[string]struct {
		grant  []ULD
		pieces int64
		want   error
		reason CapacityReason
	}{
		"one of two PMC is partial":                  {grant: []ULD{one}, reason: CapacityPartialConfirmation},
		"three PMC exceed two":                       {grant: []ULD{three}, want: ErrExceedsRequest},
		"a type not asked for exceeds the request":   {grant: []ULD{pmc, other}, want: ErrExceedsRequest},
		"pieces stated on the grant are not limited": {grant: []ULD{pmc}, pieces: 140, reason: CapacityInitial},
		"two PMC over two lines are in full":         {grant: nil, reason: CapacityInitial},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := DraftBooking("T", "B-U", KindAirConsol, "LE", airline, "C-1", "", uldRequest(pmc), "ops-1", t0)
			if err != nil {
				t.Fatal(err)
			}
			lines := []Line{uldLine(tc.pieces, etd, tc.grant...)}
			if tc.grant == nil {
				first, second := uldLine(0, etd, one), uldLine(0, etd, one)
				first.Capacity.GrossWeight, second.No, second.Capacity.GrossWeight = kg(5999), 2, kg(1)
				lines = []Line{first, second}
			}
			err = errors.Join(b.RecordSent(ChannelEmail, evidence, "ops-1", t0.Add(time.Hour)),
				b.RecordConfirmation(answer(Reference{Type: ReferenceMAWBNumber, Value: mawb}), Grant{Lines: lines, Edition: "E1"}, "ops-1", t0.Add(2*time.Hour)))
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("want %v, got %v", tc.want, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c, _ := b.Capacity(); c.Reason != tc.reason {
				t.Fatalf("reason %s, want %s", c.Reason, tc.reason)
			}
		})
	}
}

func TestULDRules(t *testing.T) {
	ok := func(mod func(*ULD)) ULD {
		u := pmc
		mod(&u)
		return u
	}
	for name, us := range map[string][]ULD{
		"no ULD and no pieces":                  {},
		"a type that is not a ULD type":         {ok(func(u *ULD) { u.Type = "XMC" })},
		"a type in lower case":                  {ok(func(u *ULD) { u.Type = "pmc" })},
		"no count":                              {ok(func(u *ULD) { u.Count = 0 })},
		"a hundred":                             {ok(func(u *ULD) { u.Count = 100 })},
		"another deck":                          {ok(func(u *ULD) { u.Deck = "UPPER_DECK" })},
		"a gross limit above 100,000 kg":        {ok(func(u *ULD) { u.MaxGrossKg = 100_001 })},
		"a cargo limit above 100,000 kg":        {ok(func(u *ULD) { u.MaxGrossKg, u.MaxCargoKg = 0, 3_000_000_000; u.Basis = "" })},
		"a negative limit":                      {ok(func(u *ULD) { u.MaxCargoKg = -1 })},
		"a cargo limit above the gross limit":   {ok(func(u *ULD) { u.MaxCargoKg = u.MaxGrossKg + 1 })},
		"a gross limit without its basis":       {ok(func(u *ULD) { u.Basis = "" })},
		"a basis without a gross limit":         {ok(func(u *ULD) { u.MaxGrossKg, u.MaxCargoKg = 0, 0 })},
		"a basis padded":                        {ok(func(u *ULD) { u.Basis = " B77F" })},
		"a basis too long":                      {ok(func(u *ULD) { u.Basis = strings.Repeat("位", 201) })},
		"a contour in lower case":               {ok(func(u *ULD) { u.Contour = "q7" })},
		"the same type, deck and contour twice": {pmc, ok(func(u *ULD) { u.MaxGrossKg, u.Basis = 5000, "another position" })},
	} {
		if _, err := DraftBooking("T", "B-U", KindAirConsol, "LE", airline, "C-1", "", uldRequest(us...), "ops-1", t0); !errors.Is(err, ErrInvalidCapacity) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, u := range map[string]ULD{
		"a ULD with no limit":                 {Type: "AKE", Count: 4},
		"a basis of 200 characters":           ok(func(u *ULD) { u.Basis = strings.Repeat("位", 200) }),
		"only a cargo limit":                  {Type: "PAG", Count: 1, MaxCargoKg: 4000},
		"the same type on the lower deck too": ok(func(u *ULD) { u.Deck = DeckLower }),
	} {
		us := []ULD{u}
		if name == "the same type on the lower deck too" {
			us = append(us, pmc)
		}
		if _, err := DraftBooking("T", "B-U", KindAirConsol, "LE", airline, "C-1", "", uldRequest(us...), "ops-1", t0); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	line := Carrier{PartyID: "COSCO", PartyRevision: 1, Role: RoleCarrier, ValidFrom: t0, RoleEvidence: "contract"}
	sea := Request{Legs: []RequestedLeg{{Loading: shg, Discharge: ham, Vessel: "COSCO SHIPPING ARIES", Voyage: "045W", DepartureDate: "2026-11-20"}},
		Capacity: Capacity{Equipment: []Equipment{{SizeType: "45G1", Count: 2}}, ULDs: []ULD{pmc}}, LocationEdition: "E1"}
	if _, err := DraftBooking("T", "B-S", KindSeaLCLConsolEquipment, "LE", line, "C-S", "", sea, "ops-1", t0); !errors.Is(err, ErrInvalidCapacity) {
		t.Errorf("a sea booking names no ULD: %v", err)
	}
}
