package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Dangerous goods (V2.175; 验收标准_阶段10_收尾余项.md 四之二): what the warehouse finds marked on a lot's packages at
// receipt, with the shipper's declaration (DGD) as evidence, and the checks a ULD's completion makes of what is built on
// it. A later record replaces the one in force; one without items says the lot holds none (a record corrected). The
// classes, the classes a forwarder does not build up and the classes that may not share a ULD are IATA DGR's as Cargo
// reads them (Table 9.3.A). Since V2.197 what may not share a ULD is checked against ICAO's Technical Instructions
// 2025-2026, part 7, 2.2.1 and Table 7-1, which the DGR's table repeats, and 49 CFR 175.78; the DGR's current edition
// itself is still to be compared by whoever holds it (the external confirmations list).

// DangerousGoodsItem is one dangerous article on a lot: its UN number, class or division (1.4S for explosives of
// division 1.4, compatibility group S), subsidiary hazards, packing group (I, II, III or none) and whether it may fly on
// cargo aircraft only (CAO).
type DangerousGoodsItem struct {
	UNNumber          string
	Class             string
	Subsidiary        []string
	PackingGroup      string
	CargoAircraftOnly bool
}

// DangerousGoodsRecord is a record of a lot's dangerous goods: its number, the items (none: the lot holds none), the
// shipper's declaration as evidence, who recorded it and when.
type DangerousGoodsRecord struct {
	No        int
	Items     []DangerousGoodsItem
	Evidence  Evidence
	By        string
	At        time.Time
	EnteredAt time.Time
	// InheritedFromLot and InheritedFromNo name the source lot's record a lot opened by a transfer carries (the review's M1)
	InheritedFromLot CargoLotID
	InheritedFromNo  int
}

// ErrInvalidDangerousGoods refuses a record that is not well formed.
var ErrInvalidDangerousGoods = errors.New("phy: PHY_DANGEROUS_GOODS_INVALID: dangerous goods are each a UN number (UN and four digits), a class or " +
	"division of IATA's, up to three other subsidiary hazards, a packing group (I, II, III or none); UN3090, UN3480 and UN3551 are class 9 without a " +
	"subsidiary hazard; at most 20 a record; with the shipper's declaration")

// unNumber is UN and four digits but UN0000, or IATA's ID8000 (consumer commodity) (the review's L5).
// ErrDangerousGoodsOnCompletedULD refuses a record with items while the lot is on a completed ULD not reopened (the
// recheck's R1: a refusal of its own).
var ErrDangerousGoodsOnCompletedULD = errors.New("phy: PHY_DANGEROUS_GOODS_ON_COMPLETED_ULD: the lot is on a completed ULD")

var unNumber = regexp.MustCompile(`^(UN(000[1-9]|00[1-9][0-9]|0[1-9][0-9]{2}|[1-9][0-9]{3})|ID8000)$`)

// DangerousGoodsClasses are the classes and divisions a record takes.
var DangerousGoodsClasses = []string{"1.1", "1.2", "1.3", "1.4", "1.4S", "1.5", "1.6", "2.1", "2.2", "2.3", "3", "4.1", "4.2", "4.3", "5.1", "5.2",
	"6.1", "6.2", "7", "8", "9"}

// subsidiaryHazards are the subsidiary hazards a record takes: the classes and divisions, and 1, the explosive subsidiary
// hazard of some self-reactive substances and organic peroxides (4.1 (1), 5.2 (1); the review's L5).
var subsidiaryHazards = append([]string{"1"}, DangerousGoodsClasses...)

// maxDangerousGoodsItems is the most items a record holds.
const maxDangerousGoodsItems = 20

func (i DangerousGoodsItem) valid() bool {
	if !unNumber.MatchString(i.UNNumber) || !slices.Contains(DangerousGoodsClasses, i.Class) || len(i.Subsidiary) > 3 ||
		!slices.Contains([]string{"", "I", "II", "III"}, i.PackingGroup) || i.batteryAlone() && (i.Class != "9" || len(i.Subsidiary) > 0) {
		return false
	}
	for n, s := range i.Subsidiary {
		if !slices.Contains(subsidiaryHazards, s) || s == i.Class || slices.Contains(i.Subsidiary[:n], s) {
			return false
		}
	}
	return true
}

// RecordDangerousGoods records the lot's dangerous goods as the warehouse finds them, replacing the record in force.
func (l *CargoLot) RecordDangerousGoods(items []DangerousGoodsItem, e Evidence, by string, at time.Time) error {
	if l.state.State == LotClosed {
		return ErrInvalidTransition
	}
	if len(items) > maxDangerousGoodsItems {
		return ErrInvalidDangerousGoods
	}
	for _, i := range items {
		if !i.valid() {
			return ErrInvalidDangerousGoods
		}
	}
	if !e.valid(at) {
		return ErrInvalidEvidence
	}
	if err := l.changeable(by, at); err != nil {
		return err
	}
	kept := make([]DangerousGoodsItem, len(items))
	for n, i := range items {
		i.Subsidiary = slices.Clone(i.Subsidiary)
		i.CargoAircraftOnly = i.CargoAircraftOnly || i.batteryAlone() // whatever the caller says (V2.197)
		kept[n] = i
	}
	r := DangerousGoodsRecord{No: len(l.state.DangerousGoods) + 1, Items: kept, Evidence: e, By: by, At: at.UTC()}
	r.Evidence.OccurredAt = r.Evidence.OccurredAt.UTC()
	l.state.DangerousGoods = append(l.state.DangerousGoods, r)
	l.record(eventDangerousGoodsRecorded, at, r.No)
	return nil
}

// DangerousGoods are the lot's dangerous goods in force: the latest record's items; none without a record.
func (l *CargoLot) DangerousGoods() []DangerousGoodsItem {
	if n := len(l.state.DangerousGoods); n > 0 {
		return l.state.DangerousGoods[n-1].Items
	}
	return nil
}

// hazards are an item's primary and subsidiary hazards.
func (i DangerousGoodsItem) hazards() []string { return append([]string{i.Class}, i.Subsidiary...) }

// notBuiltUp says why a class is not built up on a ULD by the forwarder: explosives but 1.4S, infectious substances
// and radioactive material are tendered loose to the airline, which builds them up itself.
func notBuiltUp(class string) bool {
	return (class == "1" || strings.HasPrefix(class, "1.")) && class != "1.4S" || class == "6.2" || class == "7"
}

// segregated are the pairs of hazards that may not share a ULD (IATA DGR Table 9.3.A as Cargo reads it; explosives but
// 1.4S never reach the check).
var segregated = [][2]string{{"3", "5.1"}, {"4.2", "5.1"}, {"4.3", "8"}}

// batteriesAlone are the lithium ion, lithium metal and sodium ion batteries shipped by themselves, not in or with their
// equipment (V2.197): forbidden on passenger aircraft, whatever the record says, and kept from the hazards
// notBesideBatteries, primary or subsidiary (ICAO TI 7;2.2.1.2; IATA's battery guidance names UN3551 with them). Their
// class, 9, does not tell them from what may share a ULD.
var (
	batteriesAlone     = []string{"UN3090", "UN3480", "UN3551"}
	notBesideBatteries = []string{"2.1", "3", "4.1", "5.1"}
)

func (i DangerousGoodsItem) batteryAlone() bool { return slices.Contains(batteriesAlone, i.UNNumber) }

// dangerousGoodsOnULD answers why the dangerous goods of the lots on a ULD keep it from completing: a class not built up
// by the forwarder, an article for cargo aircraft only on a ULD not stated so, two hazards that may not share a ULD.
func dangerousGoodsOnULD(lots []CargoLotID, facts map[CargoLotID]BuildUpLot, cargoAircraftOnly bool) []string {
	type onULD struct {
		lot  CargoLotID
		item DangerousGoodsItem
	}
	var all []onULD
	var why []string
	for _, lot := range lots {
		for _, i := range facts[lot].DangerousGoods {
			all = append(all, onULD{lot, i})
			for _, h := range i.hazards() {
				if notBuiltUp(h) {
					why = append(why, fmt.Sprintf("lot %s holds %s (class %s), which the forwarder does not build up: tender it loose to the airline",
						lot, i.UNNumber, h))
					break
				}
			}
			if (i.CargoAircraftOnly || i.batteryAlone()) && !cargoAircraftOnly {
				why = append(why, fmt.Sprintf("lot %s holds %s for cargo aircraft only: the completion states the ULD flies on a cargo aircraft, as the airline "+
					"confirmed, or the lot comes off", lot, i.UNNumber))
			}
		}
	}
	for a := range all {
		for b := a + 1; b < len(all); b++ {
			for _, pair := range segregated {
				x, y := all[a], all[b]
				if slices.Contains(x.item.hazards(), pair[1]) && slices.Contains(y.item.hazards(), pair[0]) {
					x, y = y, x
				}
				if slices.Contains(x.item.hazards(), pair[0]) && slices.Contains(y.item.hazards(), pair[1]) {
					why = append(why, fmt.Sprintf("%s (class %s, lot %s) and %s (class %s, lot %s) may not share a ULD (IATA DGR Table 9.3.A)",
						x.item.UNNumber, pair[0], x.lot, y.item.UNNumber, pair[1], y.lot))
				}
			}
			for _, pair := range [][2]onULD{{all[a], all[b]}, {all[b], all[a]}} { // both ways: either may be the battery, or both
				x, y := pair[0], pair[1]
				if h := slices.IndexFunc(y.item.hazards(), func(h string) bool { return slices.Contains(notBesideBatteries, h) }); x.item.batteryAlone() && h >= 0 {
					why = append(why, fmt.Sprintf("%s (batteries shipped alone, lot %s) and %s (class %s, lot %s) may not share a ULD (IATA DGR Table 9.3.A)",
						x.item.UNNumber, x.lot, y.item.UNNumber, y.item.hazards()[h], y.lot))
					break
				}
			}
		}
	}
	return why
}
