package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	bentorepo "go.idp.xyz/idp-bento-go/repository"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

type ReceiveCargoCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ShipmentID       phy.ShipmentID
	Facility         phy.Facility
	ExpectedRevision int64 // 0 opens the lot
	Line             phy.ReceiptLine
	OccurredAt       time.Time
}

// ReceiveCargo opens a cargo lot with its first receipt line, after FUL reported the shipment PLANNED (read
// before PHY's transaction, T3), or adds a receipt line to a receiving lot. The lot is locked FOR UPDATE and nothing
// else, as before V2.83; more packs received change the lot's allotted figures, so the stuffings loading or on hold
// with live packs of it are then locked, after the lot, without waiting, and checked (see limits.go): a busy one makes
// the command a conflict, with nothing written.
type ReceiveCargo struct {
	Deps
	Intents LoadIntents
}

func (h ReceiveCargo) Handle(ctx context.Context, c ReceiveCargoCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionReceiveCargo, c.LotID); err != nil {
		return Receipt{}, err
	}
	if c.ExpectedRevision > 0 {
		return h.changeLotAlso(ctx, c.Scope, c.CommandID, hash, entered, c.LotID, c.ExpectedRevision, nil,
			func(txCtx context.Context, l *phy.CargoLot) (int, []ExecutionRead, error) {
				st := l.State()
				if st.ShipmentID != c.ShipmentID || st.Facility != c.Facility {
					return 0, nil, fmt.Errorf("%w: lot %s holds %s at %s %s", phy.ErrInvalidLot, c.LotID, st.ShipmentID, st.Facility.Location.Code, st.Facility.Code)
				}
				// more packs received move nothing a container carries of the lot (V2.141): its lines take their share
				// again when the lot is measured, so no stuffing is locked or checked here
				if err = l.Receive(c.Line, c.Scope.ActorID, c.OccurredAt); err != nil {
					return 0, nil, err
				}
				return len(l.State().Lines), nil, nil
			})
	}
	intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, c.ShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	return h.write(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		l, err := phy.ReceiveCargo(c.Scope.TenantID, c.LotID, c.Facility, intent, c.Line, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		l.Stamp(entered)
		revision, err := h.Lots.Insert(txCtx, l)
		return Receipt{LotID: c.LotID, NewRevision: revision, ItemNo: 1}, l, err
	})
}

type RecordCargoMeasurementCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	Measurement      phy.Measurement
	OccurredAt       time.Time
}

// RecordCargoMeasurement adds a measurement version of a lot. A stuffing loading or on hold with live packs of the
// lot is checked again against its container's limits with the new measure, by the allotted figure (see limits.go):
// their consolidations are locked FOR SHARE and the stuffings FOR UPDATE, in id order, before the lot, as
// RecordScreeningResult does; tenders are not locked. If the stuffings with live packs of the lot changed meanwhile,
// the command's attempt is a retryable conflict: the command path runs it again (Deps.retrying), reading the stuffings
// again, and only a conflict that outlasts every attempt reaches the caller, who tries again.
// A lot measured again after its container was sealed changes the measures PHY publishes; the container's verified
// gross mass is SEA's (VGM).
type RecordCargoMeasurement struct{ Deps }

func (h RecordCargoMeasurement) Handle(ctx context.Context, c RecordCargoMeasurementCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionRecordCargoMeasurement, c.LotID); err != nil {
		return Receipt{}, err
	}
	// The stuffings are read again with every attempt: a retry is for the stuffings having changed, so the set of the
	// attempt before would conflict again.
	return h.retrying(ctx, func() (Receipt, error) {
		var live []phy.LoadExecutionID
		consolidations := map[phy.LoadExecutionID]phy.ConsolidationID{}
		if err := h.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
			if live, err = h.Executions.StuffingsWithLiveLot(txCtx, c.Scope.TenantID, c.LotID); err != nil {
				return err
			}
			for _, id := range live {
				if consolidations[id], err = h.Executions.Consolidation(txCtx, c.Scope.TenantID, id); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return Receipt{}, err
		}
		return h.writeOnce(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
			tenant := c.Scope.TenantID
			var ids []phy.ConsolidationID
			for _, id := range live {
				ids = append(ids, consolidations[id])
			}
			slices.Sort(ids)
			consols := map[phy.ConsolidationID]*phy.Consolidation{}
			for _, id := range slices.Compact(ids) {
				consol, _, err := h.Consolidations.LoadShared(txCtx, tenant, id)
				if err != nil {
					return Receipt{}, nil, err
				}
				consols[id] = consol
			}
			var executions []ExecutionRead
			for _, id := range live {
				x, revision, err := h.Executions.Load(txCtx, tenant, id)
				if err != nil {
					return Receipt{}, nil, err
				}
				executions = append(executions, ExecutionRead{Execution: x, Revision: revision})
			}
			l, revision, err := h.Lots.Load(txCtx, tenant, c.LotID)
			if err != nil {
				return Receipt{}, nil, err
			}
			if revision != c.ExpectedRevision {
				return Receipt{}, nil, phy.ErrConflict
			}
			if err = l.Measure(c.Measurement, c.Scope.ActorID, c.OccurredAt); err != nil {
				return Receipt{}, nil, err
			}
			changed := group{l}
			if len(live) > 0 {
				now, err := h.Executions.StuffingsWithLiveLot(txCtx, tenant, c.LotID)
				if err != nil {
					return Receipt{}, nil, err
				}
				if !slices.Equal(now, live) {
					return Receipt{}, nil, fmt.Errorf("%w: the stuffings loading lot %s changed; try again", phy.ErrRetryable, c.LotID)
				}
			}
			// the lot's lines on board take their share of the new measure (V2.141), before the limits are checked on it
			allotted, err := h.reapportionLot(txCtx, tenant, l, executions, phy.AllotmentOfMeasurement, c.OccurredAt)
			if err != nil {
				return Receipt{}, nil, err
			}
			var held []ExecutionRead
			if len(executions) > 0 {
				all := make([]*phy.LoadExecution, len(executions))
				for i, r := range executions {
					all[i] = r.Execution
				}
				if held, err = h.holdOverLimits(txCtx, tenant, consols, executions, all, l, c.Measurement.Evidence, c.Scope.ActorID, c.OccurredAt); err != nil {
					return Receipt{}, nil, err
				}
			}
			// the lot first: an allotment is written with the measurement it is of
			l.Stamp(entered)
			if revision, err = h.Lots.Save(txCtx, l, revision); err != nil {
				return Receipt{}, nil, err
			}
			saved, err := h.saveOnce(txCtx, entered, allotted, held)
			return Receipt{LotID: c.LotID, NewRevision: revision, ItemNo: len(l.State().Measurements)}, append(changed, saved...), err
		})
	})
}

// RecordDangerousGoodsCommand records the dangerous goods the warehouse finds on a lot (V2.175).
type RecordDangerousGoodsCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	Items            []phy.DangerousGoodsItem
	Evidence         phy.Evidence
	OccurredAt       time.Time
}

// RecordDangerousGoods records a lot's dangerous goods, replacing the record in force; a ULD's completion then checks
// them (验收标准_阶段10 四之二).
type RecordDangerousGoods struct{ Deps }

func (h RecordDangerousGoods) Handle(ctx context.Context, c RecordDangerousGoodsCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionRecordDangerousGoods, c.LotID); err != nil {
		return Receipt{}, err
	}
	// a record with items is not taken while the lot is on a ULD completed and not reopened (the review's M2): the
	// completion checked what the ULD carried then. The executions holding the lot, in any state, are read before any
	// lock and without one (the recheck's N1: a completed build-up is CLOSED, and an execution locked after the lot would
	// invert the build-up's order); the database refuses the race this read leaves (dangerous_goods_record_completed_uld).
	if len(c.Items) > 0 {
		if err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
			holding, err := h.Executions.HoldingLot(txCtx, c.Scope.TenantID, c.LotID)
			if err != nil {
				return err
			}
			for _, id := range holding {
				x, _, err := h.Executions.Read(txCtx, c.Scope.TenantID, id)
				if err != nil {
					return err
				}
				if _, done := x.CompletedULD(); done {
					return fmt.Errorf("%w: lot %s is on ULD %s, completed: reopen it before recording its dangerous goods",
						phy.ErrDangerousGoodsOnCompletedULD, c.LotID, id)
				}
			}
			return nil
		}); err != nil {
			return Receipt{}, err
		}
	}
	return h.writeOnce(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		l, revision, err := h.Lots.Load(txCtx, c.Scope.TenantID, c.LotID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, phy.ErrConflict
		}
		if err = l.RecordDangerousGoods(c.Items, c.Evidence, c.Scope.ActorID, c.OccurredAt); err != nil {
			return Receipt{}, nil, err
		}
		l.Stamp(entered)
		revision, err = h.Lots.Save(txCtx, l, revision)
		return Receipt{LotID: c.LotID, NewRevision: revision, ItemNo: len(l.State().DangerousGoods)}, l, err
	})
}

type RecordScreeningResultCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	Screening        phy.Screening
	OccurredAt       time.Time
}

// RecordScreeningResult records a screening result of an AIR lot. A FAILED result holds every loading execution with
// live packs of the lot: their consolidation is locked FOR SHARE and the executions FOR UPDATE, in id order, before the
// lot; if the executions with live packs of the lot changed meanwhile, the attempt is a retryable conflict and the
// command path runs the command again (Deps.retrying); only a conflict that outlasts every attempt reaches the caller,
// who tries again.
type RecordScreeningResult struct{ Deps }

func (h RecordScreeningResult) Handle(ctx context.Context, c RecordScreeningResultCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionRecordScreeningResult, c.LotID); err != nil {
		return Receipt{}, err
	}
	// The executions are read again with every attempt, as RecordCargoMeasurement reads its stuffings.
	return h.retrying(ctx, func() (Receipt, error) {
		var held []phy.LoadExecutionID
		consolidations := map[phy.LoadExecutionID]phy.ConsolidationID{}
		if c.Screening.Outcome == phy.ScreeningFailed {
			if err := h.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
				if held, err = h.Executions.WithLiveLot(txCtx, c.Scope.TenantID, c.LotID); err != nil {
					return err
				}
				for _, id := range held {
					if consolidations[id], err = h.Executions.Consolidation(txCtx, c.Scope.TenantID, id); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return Receipt{}, err
			}
		}
		return h.writeOnce(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
			var locked []phy.ConsolidationID
			for _, id := range held {
				locked = append(locked, consolidations[id])
			}
			slices.Sort(locked)
			for _, id := range slices.Compact(locked) {
				if _, _, err := h.Consolidations.LoadShared(txCtx, c.Scope.TenantID, id); err != nil {
					return Receipt{}, nil, err
				}
			}
			var executions []ExecutionRead
			for _, id := range held {
				x, revision, err := h.Executions.Load(txCtx, c.Scope.TenantID, id)
				if err != nil {
					return Receipt{}, nil, err
				}
				executions = append(executions, ExecutionRead{Execution: x, Revision: revision})
			}
			l, revision, err := h.Lots.Load(txCtx, c.Scope.TenantID, c.LotID)
			if err != nil {
				return Receipt{}, nil, err
			}
			if revision != c.ExpectedRevision {
				return Receipt{}, nil, phy.ErrConflict
			}
			if err = l.Screen(c.Screening, c.Scope.ActorID, c.OccurredAt); err != nil {
				return Receipt{}, nil, err
			}
			changed := group{l}
			if c.Screening.Outcome == phy.ScreeningFailed {
				now, err := h.Executions.WithLiveLot(txCtx, c.Scope.TenantID, c.LotID)
				if err != nil {
					return Receipt{}, nil, err
				}
				if !slices.Equal(now, held) {
					return Receipt{}, nil, fmt.Errorf("%w: the executions loading lot %s changed; try again", phy.ErrRetryable, c.LotID)
				}
				s := l.State().Screenings
				for _, x := range executions {
					if x.Execution.HoldForScreening(c.LotID, s[len(s)-1].Evidence, c.Scope.ActorID, c.OccurredAt) {
						x.Execution.Stamp(entered)
						if _, err = h.Executions.Save(txCtx, x.Execution, x.Revision); err != nil {
							return Receipt{}, nil, err
						}
						changed = append(changed, x.Execution)
					}
				}
			}
			l.Stamp(entered)
			revision, err = h.Lots.Save(txCtx, l, revision)
			return Receipt{LotID: c.LotID, NewRevision: revision, ItemNo: len(l.State().Screenings)}, changed, err
		})
	})
}

type CompleteReceiptCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	OccurredAt       time.Time
}

// CompleteReceipt ends receiving against FUL's current LoadIntent v1, read before PHY's transaction (T3).
type CompleteReceipt struct {
	Deps
	Intents LoadIntents
}

func (h CompleteReceipt) Handle(ctx context.Context, c CompleteReceiptCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionCompleteReceipt, c.LotID); err != nil {
		return Receipt{}, err
	}
	intent, err := h.intentOfLot(ctx, h.Intents, c.Scope.TenantID, c.LotID)
	if err != nil {
		return Receipt{}, err
	}
	// the tolerances in force when PHY records the completion (V2.120): read under the settings lock in shared mode,
	// taken before the lot's lock (a settings command takes no lock of a lot), and the completion recorded at the time
	// read under that lock, so that the version applied is the version in force at the time recorded
	return h.write(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		tol, at, err := h.TolerancesNow(txCtx, c.Scope.TenantID, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		l, revision, err := h.Lots.Load(txCtx, c.Scope.TenantID, c.LotID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, phy.ErrConflict
		}
		if err = l.CompleteUnder(intent, phy.ReceivingTolerances{WeightBP: tol.ReceivingWeight, VolumeBP: tol.ReceivingVolume}, c.Scope.ActorID,
			c.OccurredAt); err != nil {
			return Receipt{}, nil, err
		}
		l.Stamp(at)
		if revision, err = h.Lots.Save(txCtx, l, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{LotID: c.LotID, NewRevision: revision}, l, nil
	})
}

// intentOfLot reads FUL's LoadIntent v1 of a lot's shipment, outside PHY's transactions.
func (d Deps) intentOfLot(ctx context.Context, intents LoadIntents, tenant phy.TenantID, id phy.CargoLotID) (phy.LoadIntent, error) {
	var shipment phy.ShipmentID
	if err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		l, _, err := d.Lots.Read(txCtx, tenant, id)
		if err == nil {
			shipment = l.Shipment()
		}
		return err
	}); err != nil {
		return phy.LoadIntent{}, err
	}
	return intents.LoadIntent(ctx, tenant, shipment)
}

type ResolveCargoDiscrepancyCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	DiscrepancyNo    int
	Resolution       phy.Resolution
	Reference        string
	Reason           string
	OccurredAt       time.Time
}

// ResolveCargoDiscrepancy resolves an open discrepancy of a lot; FUL_REPLANNED reads FUL's LoadIntent v1 first.
type ResolveCargoDiscrepancy struct {
	Deps
	Intents LoadIntents
}

func (h ResolveCargoDiscrepancy) Handle(ctx context.Context, c ResolveCargoDiscrepancyCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionResolveCargoDiscrepancy, c.LotID); err != nil {
		return Receipt{}, err
	}
	var intent phy.LoadIntent
	if c.Resolution == phy.ResolvedByReplan {
		if intent, err = h.intentOfLot(ctx, h.Intents, c.Scope.TenantID, c.LotID); err != nil {
			return Receipt{}, err
		}
	}
	return h.changeLot(ctx, c.Scope, c.CommandID, hash, entered, c.LotID, c.ExpectedRevision, func(_ context.Context, l *phy.CargoLot) (int, error) {
		return c.DiscrepancyNo, l.Resolve(c.DiscrepancyNo, c.Resolution, c.Reference, c.Reason, intent, c.Scope.ActorID, c.OccurredAt)
	})
}

// RecordConditionChangeCommand records a change of condition of a lot's packs (V2.138).
type RecordConditionChangeCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	Packs            int64
	From, To         phy.Condition
	FoundAt          string
	Evidence         phy.Evidence
	OccurredAt       time.Time
	// ExecutionID and LineNo (V2.140) name the load line whose packs on board changed; left out of the hash when none.
	ExecutionID phy.LoadExecutionID `json:",omitempty"`
	LineNo      int                 `json:",omitempty"`
}

// lineHolds is the line a change of condition on board names, as its execution holds it now (V2.140): the execution is
// locked after the lot without waiting (ErrRetryable when another command holds it), as the lot's other handlers lock
// executions, and read under that lock.
func (d Deps) lineHolds(ctx context.Context, tenant phy.TenantID, id phy.LoadExecutionID, lineNo int, from phy.Condition, found time.Time) (phy.LineHolds, error) {
	// an execution that does not exist is no busy one (the V2.140 review's L3)
	if _, err := d.Executions.Consolidation(ctx, tenant, id); errors.Is(err, bentorepo.ErrNotFound) {
		return phy.LineHolds{}, fmt.Errorf("%w: no load execution %s", phy.ErrInvalidLoad, id)
	} else if err != nil {
		return phy.LineHolds{}, err
	}
	if err := d.Executions.LockWithoutWaiting(ctx, tenant, []phy.LoadExecutionID{id}); err != nil {
		return phy.LineHolds{}, err
	}
	x, _, err := d.Executions.Read(ctx, tenant, id)
	if err != nil {
		return phy.LineHolds{}, err
	}
	lines := x.Lines()
	if lineNo < 1 || lineNo > len(lines) {
		return phy.LineHolds{}, fmt.Errorf("%w: load execution %s has no line %d", phy.ErrInvalidLoad, id, lineNo)
	}
	return phy.LineHolds{ExecutionID: id, LineNo: lineNo, LotID: lines[lineNo-1].LotID, Packs: x.LineHolds(lineNo, from),
		AfterHandOver: x.LeftOurHandsBy(found)}, nil
}

// RecordConditionChange records a change of condition; the receipt's version is its number.
type RecordConditionChange struct{ Deps }

func (h RecordConditionChange) Handle(ctx context.Context, c RecordConditionChangeCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionRecordConditionChange, c.LotID); err != nil {
		return Receipt{}, err
	}
	return h.changeLot(ctx, c.Scope, c.CommandID, hash, entered, c.LotID, c.ExpectedRevision, func(txCtx context.Context, l *phy.CargoLot) (int, error) {
		if c.ExecutionID != "" || c.LineNo != 0 { // of packs on board (V2.140)
			board, err := h.lineHolds(txCtx, c.Scope.TenantID, c.ExecutionID, c.LineNo, c.From, c.OccurredAt)
			if err != nil {
				return 0, err
			}
			return l.RecordConditionChangeOnBoard(c.Packs, c.From, c.To, c.FoundAt, c.Evidence, board, c.Scope.ActorID, c.OccurredAt)
		}
		load, err := h.Lots.Loaded(txCtx, c.Scope.TenantID, c.LotID, "")
		if err != nil {
			return 0, err
		}
		return l.RecordConditionChange(c.Packs, c.From, c.To, c.FoundAt, c.Evidence, load, c.Scope.ActorID, c.OccurredAt)
	})
}

// ReviewConditionChangeCommand reviews a change of condition that takes an anomaly away (V2.138).
type ReviewConditionChangeCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	ChangeNo         int
	Confirm          bool
	Note             string
	OccurredAt       time.Time
}

// ReviewConditionChange confirms or rejects a change of condition, by another person than the one who recorded it.
type ReviewConditionChange struct{ Deps }

func (h ReviewConditionChange) Handle(ctx context.Context, c ReviewConditionChangeCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionReviewConditionChange, c.LotID); err != nil {
		return Receipt{}, err
	}
	return h.changeLot(ctx, c.Scope, c.CommandID, hash, entered, c.LotID, c.ExpectedRevision, func(txCtx context.Context, l *phy.CargoLot) (int, error) {
		if changes := l.ConditionChanges(); c.ChangeNo >= 1 && c.ChangeNo <= len(changes) && changes[c.ChangeNo-1].OnBoard() {
			change := changes[c.ChangeNo-1]
			board, err := h.lineHolds(txCtx, c.Scope.TenantID, change.ExecutionID, change.LineNo, change.From, change.At)
			if err != nil {
				return 0, err
			}
			return c.ChangeNo, l.ReviewConditionChangeOnBoard(c.ChangeNo, c.Confirm, c.Note, board, c.Scope.ActorID, c.OccurredAt)
		}
		load, err := h.Lots.Loaded(txCtx, c.Scope.TenantID, c.LotID, "")
		if err != nil {
			return 0, err
		}
		return c.ChangeNo, l.ReviewConditionChange(c.ChangeNo, c.Confirm, c.Note, load, c.Scope.ActorID, c.OccurredAt)
	})
}

// RecordConditionClaimCommand records the claim decision on a change of condition that adds an anomaly (V2.138).
type RecordConditionClaimCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	ChangeNo         int
	Decision         string
	Reference, Note  string
	OccurredAt       time.Time
}

// RecordConditionClaim records a claim decision; its to-do is gone.
type RecordConditionClaim struct{ Deps }

func (h RecordConditionClaim) Handle(ctx context.Context, c RecordConditionClaimCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionRecordConditionClaim, c.LotID); err != nil {
		return Receipt{}, err
	}
	return h.changeLot(ctx, c.Scope, c.CommandID, hash, entered, c.LotID, c.ExpectedRevision, func(_ context.Context, l *phy.CargoLot) (int, error) {
		return c.ChangeNo, l.RecordConditionClaim(c.ChangeNo, c.Decision, c.Reference, c.Note, c.Scope.ActorID, c.OccurredAt)
	})
}

type CloseCargoLotCommand struct {
	CommandID        string
	Scope            Scope
	LotID            phy.CargoLotID
	ExpectedRevision int64
	OccurredAt       time.Time
}

// CloseCargoLot closes a received lot once its packs are loaded or accounted for by FUL's LoadIntent v1, read
// first; the lot's and the house's live loaded packs are read under the house's ledger lock (FOR NO KEY UPDATE)
// and the lot's, which loads and reversals of the house take too.
type CloseCargoLot struct {
	Deps
	Intents LoadIntents
}

func (h CloseCargoLot) Handle(ctx context.Context, c CloseCargoLotCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionCloseCargoLot, c.LotID); err != nil {
		return Receipt{}, err
	}
	intent, err := h.intentOfLot(ctx, h.Intents, c.Scope.TenantID, c.LotID)
	if err != nil {
		return Receipt{}, err
	}
	var m *phy.Membership
	lockHouse := func(txCtx context.Context) error {
		var err error
		if m, _, err = h.Memberships.LoadForCargo(txCtx, c.Scope.TenantID, intent.ShipmentID); errors.Is(err, phy.ErrNotAttached) {
			m, err = nil, nil
		}
		return err
	}
	return h.changeLotAfter(ctx, c.Scope, c.CommandID, hash, entered, c.LotID, c.ExpectedRevision, lockHouse, func(txCtx context.Context, l *phy.CargoLot) (int, error) {
		loaded, err := h.Lots.Loaded(txCtx, c.Scope.TenantID, c.LotID, "")
		if err != nil {
			return 0, err
		}
		var house int64
		if m != nil {
			if live, ok := m.Live(); ok {
				if house, err = h.Executions.HouseLoaded(txCtx, c.Scope.TenantID, live.ConsolidationID, l.Shipment()); err != nil {
					return 0, err
				}
				consol, _, err := h.Consolidations.Read(txCtx, c.Scope.TenantID, live.ConsolidationID)
				if err != nil {
					return 0, err
				}
				if err = phy.TenderPending(consol, loaded.Packs); err != nil {
					return 0, err
				}
			}
		}
		return 0, l.Close(loaded.Packs, house, intent, c.Scope.ActorID, c.OccurredAt)
	})
}

type TransferLotPacksCommand struct {
	CommandID        string
	Scope            Scope
	FromLotID        phy.CargoLotID
	ExpectedRevision int64
	ToLotID          phy.CargoLotID
	ToShipmentID     phy.ShipmentID
	Packs            int64
	Damaged          int64
	DamagedCondition phy.Condition
	DamagedStated    bool
	Conditions       []phy.ConditionCount // since V2.139: the packs that move by combination, replacing Damaged
	PackageType      string
	Weighing         *phy.Measurement
	LabelReference   string
	Evidence         phy.Evidence
	OperationID      string // since V2.141 (LT-5): the re-plan operation the transfer is a step of
	OccurredAt       time.Time
}

// TransferLotPacks moves received packs that are not loaded from a house's lot to a new lot of another shipment FUL plans
// (V2.128, 验收标准 八.7c: a re-plan's received cartons are not received again), read before PHY's transaction (T3). The
// transfer names the re-plan operation it is a step of (V2.141; LT-5), which FUL is asked for, before the transaction
// too: the cut of the house's plan it follows is that operation's, and an operation has one transfer. The
// source lot is locked FOR UPDATE; a partial transfer changes its measure (DERIVED), so the stuffings loading or on hold
// with live packs of it are then locked and checked, as a receipt does (see limits.go). The source is saved first (its
// transfer row, which the new lot's first line and its DERIVED measurement name), then the new lot inserted.
type TransferLotPacks struct {
	Deps
	Intents    LoadIntents
	Operations TransferOperations
}

func (h TransferLotPacks) Handle(ctx context.Context, c TransferLotPacksCommand) (Receipt, error) {
	if h.Intents == nil || h.Operations == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorizeLot(ctx, c.Scope, ActionTransferLotPacks, c.FromLotID); err != nil {
		return Receipt{}, err
	}
	if c.OperationID == "" {
		return Receipt{}, fmt.Errorf("%w: a transfer names the re-plan operation it is a step of", phy.ErrInvalidTransfer)
	}
	operation, err := h.Operations.TransferOperation(ctx, c.Scope.TenantID, c.OperationID, c.CommandID, c.FromLotID)
	if err != nil {
		return Receipt{}, err
	}
	intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, c.ToShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	var source phy.LoadIntent // the source shipment's plan, read before PHY's transaction (T3)
	var shipment phy.ShipmentID
	if err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		l, _, err := h.Lots.Read(txCtx, c.Scope.TenantID, c.FromLotID)
		if err == nil {
			shipment = l.Shipment()
			source, err = h.Intents.LoadIntent(ctx, c.Scope.TenantID, shipment)
		}
		return err
	}); err != nil {
		return Receipt{}, err
	}
	return h.write(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		tenant := c.Scope.TenantID
		src, revision, err := h.Lots.Load(txCtx, tenant, c.FromLotID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, phy.ErrConflict
		}
		watch, err := h.watchLimits(txCtx, tenant, nil, src, nil, false, true)
		if err != nil {
			return Receipt{}, nil, err
		}
		loaded, err := h.Lots.Loaded(txCtx, tenant, c.FromLotID, "")
		if err != nil {
			return Receipt{}, nil, err
		}
		entry, err := entryPacks(txCtx, h.Memberships, tenant, shipment, operation.CutFrom)
		if err != nil {
			return Receipt{}, nil, err
		}
		dst, err := phy.TransferPacks(src, phy.LotTransferRequest{ToLotID: c.ToLotID, Intent: intent, Packs: c.Packs, Damaged: c.Damaged,
			DamagedCondition: c.DamagedCondition, DamagedStated: c.DamagedStated, Conditions: c.Conditions, PackageType: c.PackageType,
			Weighing: c.Weighing, LabelReference: c.LabelReference, Evidence: c.Evidence, Operation: operation, SourceIntent: source,
			SourceEntryPacks: entry}, loaded,
			c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		// the source's lines on board take their share of the measure the transfer derived (V2.141; LT-1), before the
		// limits are checked on it
		allotted, err := h.reapportionLot(txCtx, tenant, src, watch.others, phy.AllotmentOfMeasurement, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		held, err := watch.hold(txCtx, c.Evidence, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		src.Stamp(entered)
		dst.Stamp(entered)
		if revision, err = h.Lots.Save(txCtx, src, revision); err != nil {
			return Receipt{}, nil, err
		}
		if _, err = h.Lots.Insert(txCtx, dst); err != nil {
			return Receipt{}, nil, err
		}
		saved, err := h.saveOnce(txCtx, entered, allotted, held)
		if err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{LotID: c.FromLotID, NewRevision: revision, ItemNo: len(src.Transfers())}, append(group{src, dst}, saved...), nil
	})
}

// CheckLotTransfer is a transfer the one-step is about to make, checked by the same rule without writing it (八.7d 3):
// the new shipment's plan and the source's after the cut are the ones the one-step will make.
type CheckLotTransfer struct {
	Scope            Scope
	FromLotID        phy.CargoLotID
	ToLotID          phy.CargoLotID
	ToShipmentID     phy.ShipmentID
	ToPlanPacks      int64
	SourcePlanPacks  int64
	ObligationID     string
	Packs            int64
	Damaged          int64
	DamagedCondition phy.Condition
	DamagedStated    bool
	Conditions       []phy.ConditionCount // since V2.139: the packs that move by combination, replacing Damaged
	PackageType      string
	Weighing         *phy.Measurement
	LabelReference   string
	Evidence         phy.Evidence
	OccurredAt       time.Time
}

// CheckTransfer runs CheckLotTransfer on a read copy of the lot: the source's FUL plan now, cut as asked, and the new
// shipment's planned as asked, on the source's route, window and units; the new lot's id unknown.
func (r Reads) CheckTransfer(ctx context.Context, intents LoadIntents, c CheckLotTransfer) error {
	if intents == nil {
		return ErrMissingDependency
	}
	var src *phy.CargoLot
	var loaded phy.LotLoad
	var entry int64
	if err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		l, _, err := r.Lots.Read(txCtx, c.Scope.TenantID, c.FromLotID)
		if err != nil {
			return err
		}
		if _, _, err = r.Lots.Read(txCtx, c.Scope.TenantID, c.ToLotID); err == nil {
			return fmt.Errorf("%w: lot %s exists already", phy.ErrInvalidTransfer, c.ToLotID)
		} else if !errors.Is(err, bentorepo.ErrNotFound) {
			return err
		}
		load, err := r.Lots.Loaded(txCtx, c.Scope.TenantID, c.FromLotID, "")
		if err != nil {
			return err
		}
		src, loaded = l, load
		entry, err = entryPacks(txCtx, r.Memberships, c.Scope.TenantID, l.Shipment(), 0) // the cut is still to be made
		return err
	}); err != nil {
		return err
	}
	source, err := intents.LoadIntent(ctx, c.Scope.TenantID, src.Shipment())
	if err != nil {
		return err
	}
	target := source
	target.ShipmentID, target.Scope.Packs, target.Parts = c.ToShipmentID, c.ToPlanPacks, nil
	for _, p := range source.Parts {
		if p.ObligationID == c.ObligationID {
			target.Parts = append(target.Parts, p)
		}
	}
	source.Scope.Packs = c.SourcePlanPacks
	// the operation is the one the one-step is about to record (V2.141): it will cut this house for the new shipment
	operation := phy.TransferOperation{ID: "TO-BE-RECORDED", Shipment: src.Shipment(), NewShipment: c.ToShipmentID, Lot: src.ID()}
	_, err = phy.TransferPacks(src, phy.LotTransferRequest{ToLotID: c.ToLotID, Intent: target, Packs: c.Packs, Damaged: c.Damaged,
		DamagedCondition: c.DamagedCondition, DamagedStated: c.DamagedStated, Conditions: c.Conditions, PackageType: c.PackageType, Weighing: c.Weighing,
		LabelReference: c.LabelReference, Evidence: c.Evidence, Operation: operation, SourceIntent: source, SourceEntryPacks: entry}, loaded,
		c.Scope.ActorID, c.OccurredAt)
	return err
}

// entryPacks is the packs the shipment's membership entry planned before FUL's change of its plan from revision cutFrom
// (0: the live entry's); 0 when it has none (N1: a transfer belongs to the re-plan of a house of a consolidation).
func entryPacks(ctx context.Context, memberships MembershipStore, tenant phy.TenantID, shipment phy.ShipmentID, cutFrom int64) (int64, error) {
	m, _, err := memberships.Read(ctx, tenant, shipment)
	if errors.Is(err, bentorepo.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if e, ok := m.BeforeCut(cutFrom); ok {
		return e.Scope.Packs, nil
	}
	return 0, nil
}
