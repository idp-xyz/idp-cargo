package domain

import (
	"fmt"
	"slices"
	"strings"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.130 (验收标准 八.6, 八.6c 1, 八.6e; the owner's eleventh and thirteenth decisions): the master air waybill's weights
// from its ULDs, once completed. The master's gross weight is the cargo's only: a ULD's cargo weight (its weighed gross
// less its tare and nets) plus the loose cargo's gross; each ULD is listed apart with its tare and its weighed gross,
// never added to the master's gross. The master's chargeable weight is the ULDs' chargeable weights (on the weighing in
// force, by the completion's formula) plus the loose cargo's under the rule in force. The figures come from the cargo in force only: every house on a ULD carries the same ULD facts,
// the ULD's pieces are exactly its houses' on the master, and its weighing still covers its content; else the master
// is not finalized, never defaulting the cargo to loose.

// HouseULD is a completed ULD with packs of a house, as FUL relays PHY's evidence: the ULD's number, type and owner, its
// tare and nets, the gross weighed with them and its cargo weight in force, its chargeable weight, whether that weight
// still covers its content, its live pieces of every house, and the house's pieces, allotted weight and volume on it.
type HouseULD struct {
	ExecutionID  string
	Number       string
	Type         string
	Owner        string
	TareKg       int64
	NetsKg       int64
	GrossKg      int64
	CargoKg      int64
	ChargeableKg int64
	WeightCovers bool
	Pieces       int64
	HousePieces  int64
	HouseWeight  kernel.Quantity
	HouseVolume  kernel.Quantity
}

// uld returns the facts of the ULD itself, the house's share cleared, which every house on it must agree on.
func (u HouseULD) uld() HouseULD {
	u.HousePieces, u.HouseWeight, u.HouseVolume = 0, kernel.Quantity{}, kernel.Quantity{}
	return u
}

func (u HouseULD) valid() bool {
	kg := func(n int64) bool { return n >= 0 && n <= 100_000 }
	_, weighed := Grams(u.HouseWeight)
	_, measured := CubicCentimetres(u.HouseVolume)
	return (u.HouseWeight == kernel.Quantity{} || weighed == nil) && measured == nil && identifier(u.ExecutionID) && text(u.Number) && len([]rune(u.Number)) <= 35 && kg(u.TareKg) && kg(u.NetsKg) && u.GrossKg > 0 &&
		kg(u.GrossKg) && kg(u.CargoKg) && kg(u.ChargeableKg) && u.HousePieces > 0 && u.Pieces >= u.HousePieces && u.HouseWeight.Amount >= 0 &&
		u.HouseVolume.Amount >= 0
}

// MasterULD is a ULD of the master: its facts, its houses (HAWBs) and their pieces on it.
type MasterULD struct {
	HouseULD
	Houses  []string
	routing string // the flights its houses fly on, one routing a ULD
}

// Weights are a master's figures: pieces, gross (the cargo's), volume and chargeable weight, the ULDs listed apart.
type Weights struct {
	Pieces     int64
	Grams      int64
	CubicCm    int64
	Chargeable int64
	ULDs       []MasterULD
	loose      map[string]int64 // each house's loose gross in grams, by shipment
}

// Weights returns the master's figures from its live houses (八.6c 1) and, when they cannot be relied on, why (八.6).
func (m *Movement) Weights(rule Measure) (Weights, error) {
	w := Weights{loose: map[string]int64{}}
	byULD := map[string]int{}
	var looseGrams, looseCm3 int64
	var fault error
	for _, h := range m.Houses() {
		g, _ := Grams(h.Facts.GrossWeight)
		v, _ := CubicCentimetres(h.Facts.Volume)
		w.Pieces, w.CubicCm = w.Pieces+h.Facts.Pieces, w.CubicCm+v
		if h.Facts.OpenULDPieces > 0 && fault == nil { // never loose (八.6e 1)
			fault = fmt.Errorf("%w: %s has %d pieces on a ULD being built, reopened or reworked: complete its build-up first", ErrNotFinalizable, h.HAWB,
				h.Facts.OpenULDPieces)
		}
		var onPieces int64
		routing := routingKey(m.flightsOf(h))
		for _, u := range h.Facts.ULDs {
			i, ok := byULD[u.ExecutionID]
			if !ok {
				i, byULD[u.ExecutionID] = len(w.ULDs), len(w.ULDs)
				w.ULDs = append(w.ULDs, MasterULD{HouseULD: u.uld(), routing: routing})
			} else if w.ULDs[i].HouseULD.uld() != u.uld() && fault == nil {
				fault = fmt.Errorf("%w: EVIDENCE_NOT_IN_STEP: ULD %s is reported apart to %s; record PHY's evidence again and refresh the houses",
					ErrNotFinalizable, u.Number, h.HAWB)
			} else if w.ULDs[i].routing != routing && fault == nil { // a ULD flies on one flight
				fault = fmt.Errorf("%w: ULD %s carries %s on other flights than its other houses; link the houses to one line, or rebuild the ULD",
					ErrNotFinalizable, u.Number, h.HAWB)
			}
			w.ULDs[i].HousePieces += u.HousePieces
			w.ULDs[i].Houses = append(w.ULDs[i].Houses, h.HAWB)
			hg, _ := Grams(u.HouseWeight)
			hv, _ := CubicCentimetres(u.HouseVolume)
			g, v, onPieces = g-hg, v-hv, onPieces+u.HousePieces
		}
		if onPieces >= h.Facts.Pieces { // a house wholly on ULDs leaves no loose cargo, whatever share of its volume PHY told
			g, v = 0, 0
		}
		looseGrams, looseCm3, w.loose[h.ShipmentID] = looseGrams+max(g, 0), looseCm3+max(v, 0), max(g, 0)
	}
	if len(w.ULDs) == 0 { // no ULD: the houses' figures, as before V2.130
		w.Grams = looseGrams
		if w.Pieces > 0 {
			w.Chargeable, _ = rule.Chargeable(looseGrams, looseCm3)
		}
		return w, nil
	}
	slices.SortFunc(w.ULDs, func(a, b MasterULD) int { return strings.Compare(a.Number, b.Number) })
	w.Grams = looseGrams
	for i := range w.ULDs {
		u := &w.ULDs[i]
		slices.Sort(u.Houses)
		switch {
		case fault != nil:
		case u.HousePieces != u.Pieces:
			fault = fmt.Errorf("%w: EVIDENCE_NOT_IN_STEP: ULD %s holds %d pieces, the master's houses %d on it; refresh the houses on PHY's evidence, "+
				"associate a house on it that the master does not have, or take its cartons off the ULD", ErrNotFinalizable, u.Number, u.Pieces,
				u.HousePieces)
		case !u.WeightCovers:
			fault = fmt.Errorf("%w: ULD %s's weighing no longer covers its content (packs came off after it, or a re-weighing's variance is not accepted): "+
				"the airline re-weighs it, or its variance is accepted, first", ErrNotFinalizable, u.Number)
		}
		w.Grams += u.CargoKg * 1000
		w.Chargeable += u.ChargeableKg * 1000
	}
	if looseGrams > 0 {
		loose, _ := rule.Chargeable(looseGrams, looseCm3)
		w.Chargeable += loose
	}
	return w, fault
}
