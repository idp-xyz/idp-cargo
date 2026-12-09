package phy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	app "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/application"
	ful "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/domain"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Evidence reads a shipment's PhysicalLoadEvidence v1 from PHY (relationship 8) and sums it as FUL keeps it. Call
// it outside FUL's transactions.
type Evidence struct {
	PHY phyapi.PhysicalLoadEvidenceQueries
}

var _ app.PhysicalEvidence = Evidence{}

// total adds quantities of one unit; a quantity in another unit makes the total unknown (zero).
type total struct {
	q       kernel.Quantity
	unknown bool
}

func (t *total) add(q kernel.Quantity) {
	switch {
	case t.unknown || q == (kernel.Quantity{}):
	case t.q.Unit == "" || t.q.Unit == q.Unit:
		t.q = kernel.Quantity{Unit: q.Unit, Amount: t.q.Amount + q.Amount}
	default:
		t.unknown, t.q = true, kernel.Quantity{}
	}
}

func (e Evidence) Evidence(ctx context.Context, tenant ful.TenantID, shipment ful.ShipmentID, consolidation string, air bool) (ful.LoadEvidence, error) {
	got, err := e.PHY.GetPhysicalLoadEvidence(ctx, phyapi.GetPhysicalLoadEvidence{TenantID: string(tenant), ShipmentID: string(shipment)})
	if err != nil {
		for _, kind := range []error{phyapi.ErrNotFound, phyapi.ErrRejected, phyapi.ErrUnauthenticated, phyapi.ErrUnauthorized, phyapi.ErrConflict} {
			if errors.Is(err, kind) {
				return ful.LoadEvidence{}, fmt.Errorf("%w: %s: %v", app.ErrEvidenceUnavailable, shipment, err.Error())
			}
		}
		return ful.LoadEvidence{}, err
	}
	if got.TenantID != string(tenant) || got.ShipmentID != string(shipment) {
		return ful.LoadEvidence{}, fmt.Errorf("%w: PHY answered for another shipment", app.ErrEvidenceUnavailable)
	}
	out := ful.LoadEvidence{ConsolidationID: consolidation, ReceiptComplete: true}
	var receivedWeight, receivedVolume, tenderedWeight, tenderedVolume total
	cleared, failed := 0, false
	for _, lot := range got.Lots {
		if lot.ReceivedPacks == 0 {
			// a lot holding nothing: transfers emptied it (V2.128; a lot opens with a receipt), its cartons are another
			// shipment's now; only its open discrepancies count (the check of the corrections, N3)
			out.OpenDiscrepancies += len(lot.OpenDiscrepancies)
			continue
		}
		out.Lots++
		out.Received.Packs += lot.ReceivedPacks
		out.ReceiptComplete = out.ReceiptComplete && lot.Completed
		out.OpenDiscrepancies += len(lot.OpenDiscrepancies)
		if lot.Measurement.Version > 0 {
			receivedWeight.add(lot.Measurement.GrossWeight)
			receivedVolume.add(lot.Measurement.Volume)
			receivedVolume.unknown = receivedVolume.unknown || lot.Measurement.Volume.Unit == ""
		} else {
			// a lot not yet measured: the received weight and volume are not known
			receivedWeight.unknown, receivedVolume.unknown = true, true
		}
		if s := lot.Screening; s.ResultNo > 0 {
			screened := s.Evidence.OccurredAt // when the screening party screened, which PHY records no later than the result
			if screened.IsZero() {
				screened = s.RecordedAt
			}
			out.Screenings = append(out.Screenings, ful.Screening{LotID: lot.LotID, Outcome: s.Outcome, Screener: s.Screener, Method: s.Method,
				Reference: s.Reference, ScreenedAt: screened.UTC()})
		}
		switch lot.Screening.Outcome {
		case phyapi.ScreeningFailed:
			failed = true
		case phyapi.ScreeningPassed, phyapi.ScreeningNotRequired:
			cleared++
		}
	}
	out.ReceiptComplete = out.ReceiptComplete && out.Lots > 0
	for _, t := range got.Tenders {
		out.OpenDiscrepancies += len(t.OpenDiscrepancies)
		if consolidation != "" && t.ConsolidationID == consolidation && t.Kind == phyapi.ExecutionBuildUp && t.LoadedPacks > 0 {
			if u := t.ULD; u != nil { // a completed ULD for AIR's master, handed over or not (V2.130; 八.6e 2)
				out.ULDs = append(out.ULDs, ful.ULDLoad{ExecutionID: t.ExecutionID, Number: u.Number, Type: u.Type, Owner: u.Owner, TareKg: u.TareKg,
					NetsKg: u.NetsKg, GrossKg: u.GrossKg, CargoKg: u.CargoKg, ChargeableKg: u.ChargeableKg, WeightCovers: u.WeightCovers, Pieces: u.Pieces,
					HousePieces: t.LoadedPacks, HouseWeight: share(t.GrossWeight), HouseVolume: share(t.Volume), HandedOver: !t.HandedOverAt.IsZero()})
			} else {
				out.OpenULDPacks += t.LoadedPacks // on a ULD being built, reopened or reworked (八.6e 1)
			}
		}
		if consolidation == "" || t.ConsolidationID != consolidation || t.State != phyapi.ExecutionClosed ||
			t.Kind == phyapi.ExecutionBuildUp && t.HandedOverAt.IsZero() {
			continue // tendered means handed over: the tender receipt is recorded (a built ULD is handed over whole, V2.124)
		}
		out.Tendered.Packs += t.LoadedPacks
		if t.Kind == phyapi.ExecutionStuffing && t.LoadedPacks > 0 {
			sealed := t.CloseEvidence.OccurredAt // when the seal was applied, which PHY records no later than the close
			if sealed.IsZero() {
				sealed = t.ClosedAt
			}
			s := ful.Stuffing{ExecutionID: t.ExecutionID, LoadUnitNo: t.LoadUnitNo, TypeCode: t.LoadUnitType,
				Scope: ful.CargoScope{Packs: t.LoadedPacks, GrossWeight: t.GrossWeight, Volume: t.Volume}, Seal: t.CloseEvidence.Reference,
				SealSHA256: t.CloseEvidence.SHA256, SealedAt: sealed.UTC().Truncate(time.Microsecond)} // as stored, so the digest holds
			for _, l := range t.Lines {
				if l.LivePacks > 0 {
					s.Lines = append(s.Lines, l.LineNo)
				}
			}
			out.Stuffings = append(out.Stuffings, s)
		}
		tenderedWeight.add(t.GrossWeight)
		tenderedVolume.add(t.Volume)
		tenderedVolume.unknown = tenderedVolume.unknown || (t.LoadedPacks > 0 && t.Volume.Unit == "")
		out.Departed, out.Arrived, out.Offloaded = out.Departed+t.Departed, out.Arrived+t.Arrived, out.Offloaded+t.Offloaded
		for _, f := range t.Flights { // one flight over the consolidation's tenders, in the order first reported
			i := slices.IndexFunc(out.Flights, func(o ful.Flight) bool { return o.Transport == f.Transport })
			if i < 0 {
				out.Flights = append(out.Flights, ful.Flight{Transport: f.Transport})
				i = len(out.Flights) - 1
			}
			out.Flights[i].Departed += f.Departed
			out.Flights[i].Arrived += f.Arrived
			out.Flights[i].Offloaded += f.Offloaded
		}
	}
	if len(out.Flights) == 1 && out.Offloaded == 0 {
		// one flight with nothing offloaded says nothing the totals do not: FUL keeps flights only when the carriage was
		// split or offloaded (V2.111), so that the evidence of every other shipment keeps its digest
		out.Flights = nil
	}
	if !receivedWeight.unknown {
		out.Received.GrossWeight = receivedWeight.q
	}
	if !receivedVolume.unknown {
		out.Received.Volume = receivedVolume.q
	}
	out.Tendered.GrossWeight = tenderedWeight.q
	if !tenderedVolume.unknown {
		out.Tendered.Volume = tenderedVolume.q
	}
	if !air {
		out.Screenings = nil
	}
	if air && out.Lots > 0 {
		switch {
		case failed:
			out.Security = ful.SecurityFailed
		case cleared == out.Lots:
			out.Security = ful.SecurityCleared
		default:
			out.Security = ful.SecurityPending
		}
	}
	return out, nil
}

// share is a house's share on a ULD as FUL keeps it: a share that rounds to zero has no unit (V2.130; the review's M1).
func share(q kernel.Quantity) kernel.Quantity {
	if q.Amount == 0 {
		return kernel.Quantity{}
	}
	return q
}
