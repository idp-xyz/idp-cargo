// Package application runs PHY's use cases for consolidations and their houses. Business rules stay in
// domain; this package orders the steps: replay check, authorization, questions to FUL and the location
// reference data outside any PHY transaction (rule T3), and one transaction for the changed aggregate, its
// Outbox events and the command receipt (rule T2).
//
// Locks, always in this order: consolidations, load executions, membership ledgers, cargo lots. A command that
// changes a consolidation locks its row FOR UPDATE; a house command locks the consolidations it touches FOR
// SHARE, in id order, and then the house's membership ledger FOR UPDATE. Attach and close therefore run one
// after another, while houses of one consolidation attach concurrently. A load execution command locks the
// execution's consolidation FOR SHARE and the execution FOR UPDATE; loading and unloading then lock the house's
// ledger FOR NO KEY UPDATE and the cargo lot FOR UPDATE, so loads of one house or one lot run one after another
// and a house never leaves while it is being loaded. A cargo lot command locks the lot FOR UPDATE, closing it the
// house's ledger first; a FAILED screening result first locks the consolidation and the executions it holds.
package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	ErrUnauthenticated     = errors.New("phy application: unauthenticated")
	ErrUnauthorized        = errors.New("phy application: unauthorized")
	ErrIdempotencyConflict = errors.New("phy application: command id reused with a different payload")
	ErrMissingDependency   = errors.New("phy application: required dependency missing")
	ErrInvalidQuery        = errors.New("phy application: invalid query")
	ErrUnknownShipment     = errors.New("phy application: PHY_UNKNOWN_SHIPMENT: FUL does not know the shipment")
	ErrUnknownOperation    = errors.New("phy application: PHY_UNKNOWN_OPERATION: FUL records no such re-plan operation with this transfer as its step") // V2.141
	ErrLocationRefused     = errors.New("phy application: PHY_LOCATION_REFUSED: the location reference data does not resolve the location for the transport mode")
	ErrEquipmentRefused    = errors.New("phy application: PHY_EQUIPMENT_UNKNOWN: the equipment reference data does not know the type")
	// ErrULDRefused is a ULD's limits refused (V2.121): a type the reference data does not know, or a booking's entries the
	// deck and contour asked for do not tell apart.
	ErrULDRefused = errors.New("phy: PHY_ULD_LIMITS: the ULD's limits cannot be told")
)

// Scope is the verified caller of a command.
type Scope struct {
	TenantID phy.TenantID
	ActorID  string
}

type Action string

const (
	ActionCreateConsolidation               Action = "CreateConsolidation"
	ActionAmendConsolidation                Action = "AmendConsolidation"
	ActionCloseConsolidation                Action = "CloseConsolidation"
	ActionReopenConsolidation               Action = "ReopenConsolidation"
	ActionReopenReconciliation              Action = "ReopenReconciliation" // (V2.133)
	ActionCancelConsolidation               Action = "CancelConsolidation"
	ActionAttachHouse                       Action = "AttachHouse"
	ActionDetachHouse                       Action = "DetachHouse"
	ActionTransferHouse                     Action = "TransferHouse"
	ActionRefreshHouseIntent                Action = "RefreshHouseIntent"
	ActionEndMembershipForCancelledShipment Action = "EndMembershipForCancelledShipment"
	ActionReconcileConsolidation            Action = "ReconcileConsolidation"
	ActionPlanLoadUnit                      Action = "PlanLoadUnit"
	ActionRemovePlannedLoadUnit             Action = "RemovePlannedLoadUnit"
	ActionReceiveCargo                      Action = "ReceiveCargo"
	ActionRecordCargoMeasurement            Action = "RecordCargoMeasurement"
	ActionRecordScreeningResult             Action = "RecordScreeningResult"
	ActionRecordDangerousGoods              Action = "RecordDangerousGoods" // V2.175, by name
	ActionCompleteReceipt                   Action = "CompleteReceipt"
	ActionResolveCargoDiscrepancy           Action = "ResolveCargoDiscrepancy"
	ActionRecordConditionChange             Action = "RecordConditionChange" // since V2.138
	ActionReviewConditionChange             Action = "ReviewConditionChange" // since V2.138
	ActionRecordConditionClaim              Action = "RecordConditionClaim"  // since V2.138
	ActionCloseCargoLot                     Action = "CloseCargoLot"
	ActionTransferLotPacks                  Action = "TransferLotPacks" // V2.128; subject: the source lot
	ActionOpenLoadExecution                 Action = "OpenLoadExecution"
	ActionStartLoading                      Action = "StartLoading"
	ActionRecordCargoLoaded                 Action = "RecordCargoLoaded"
	ActionRecordCargoUnloaded               Action = "RecordCargoUnloaded"
	ActionStateLoadLineCondition            Action = "StateLoadLineCondition"   // since V2.139
	ActionCorrectLoadLineCondition          Action = "CorrectLoadLineCondition" // since V2.140
	ActionReviewLoadLineCorrection          Action = "ReviewLoadLineCorrection" // since V2.140
	ActionPlaceLoadExecutionOnHold          Action = "PlaceLoadExecutionOnHold"
	ActionReleaseLoadExecutionHold          Action = "ReleaseLoadExecutionHold"
	ActionCloseLoadExecution                Action = "CloseLoadExecution"
	ActionCancelLoadExecution               Action = "CancelLoadExecution"
	ActionOpenStuffingForRework             Action = "OpenStuffingForRework"
	ActionUnloadHouseForRework              Action = "UnloadHouseForRework"
	ActionRecordCarrierLoadEvidence         Action = "RecordCarrierLoadEvidence"
	ActionResolveLoadingDiscrepancy         Action = "ResolveLoadingDiscrepancy"
)

// Receipt is a committed command's result. Consolidation commands set ConsolidationID and the
// consolidation's revision; house commands also ShipmentID, the membership revision and the entry; cargo lot
// commands LotID and the lot's revision; load execution commands ExecutionID, its consolidation and the
// execution's revision. ItemNo is the line, measurement, screening result, hold, evidence or discrepancy written.
type Receipt struct {
	CommandID       string
	ConsolidationID phy.ConsolidationID
	ShipmentID      phy.ShipmentID
	LotID           phy.CargoLotID
	ExecutionID     phy.LoadExecutionID
	NewRevision     int64
	EntryNo         int
	ItemNo          int
	RequestHash     string
	// SettingsChangeID is a settings command's change set (V2.120), and SettingsVersion the version its approval made.
	SettingsChangeID string
	SettingsVersion  int
}

type TxRunner interface {
	WithinTransaction(context.Context, func(context.Context) error) error
}

// House is a live house of a consolidation: its membership ledger's revision and live entry.
type House struct {
	ShipmentID         phy.ShipmentID
	MembershipRevision int64
	Entry              phy.Entry
	// Reversal is, when Unloaded, the latest rework that unloaded the house according to the reversal lines PHY entered
	// since the house's entry began. Only the cost basis reads it (V2.95).
	Reversal phy.ReworkRef
	Unloaded bool
}

// FormerHouse is a house whose latest entry in a consolidation ended by a detach, a transfer or the shipment's
// cancellation: that entry, for a transfer the consolidation of the entry that continues it, and, when the entry names
// no rework, the latest rework that unloaded the house according to the reversal lines (Reversal, when Unloaded).
type FormerHouse struct {
	ShipmentID phy.ShipmentID
	Entry      phy.Entry
	To         phy.ConsolidationID
	Reversal   phy.ReworkRef
	Unloaded   bool
}

// Summary is an OPEN consolidation for the attach screen.
type Summary struct {
	State      phy.ConsolidationState // with the current version only
	Revision   int64
	LiveHouses int
}

// ListFilter selects OPEN consolidations; zero fields match everything.
type ListFilter struct {
	Mode           phy.Mode
	Origin         kernel.LocationCode
	Destination    kernel.LocationCode
	Operator       string
	DepartureFrom  time.Time
	DepartureUntil time.Time
	Limit          int
	AndClosed      bool   // CLOSED ones too: the consolidations neither reconciled nor cancelled (V2.176)
	After          string // with DepartureFrom: page on (planned departure, id) (V2.176)
}

// ReopenedFilter selects the consolidations whose reconciliation was reopened and that are not reconciled again
// (V2.133): of one consolidation, of those a shipment is a live house of, or of the tenant.
type ReopenedFilter struct {
	ConsolidationID phy.ConsolidationID
	ShipmentID      phy.ShipmentID
	Limit           int
}

// ReopenedReconciliation is a consolidation not reconciled again since its reconciliation was reopened, with that reopen:
// the latest version RECONCILIATION_REOPENED.
type ReopenedReconciliation struct {
	ConsolidationID phy.ConsolidationID
	State           phy.State
	Version         phy.Version
}

// ConsolidationStore loads and writes consolidations. Load locks the row FOR UPDATE, for commands that change
// the consolidation; LoadShared locks it FOR SHARE, for house commands; Read takes no lock.
type ConsolidationStore interface {
	Insert(context.Context, *phy.Consolidation) (int64, error)
	Load(context.Context, phy.TenantID, phy.ConsolidationID) (*phy.Consolidation, int64, error)
	LoadShared(context.Context, phy.TenantID, phy.ConsolidationID) (*phy.Consolidation, int64, error)
	Read(context.Context, phy.TenantID, phy.ConsolidationID) (*phy.Consolidation, int64, error)
	Save(context.Context, *phy.Consolidation, int64) (int64, error)
	LiveHouses(context.Context, phy.TenantID, phy.ConsolidationID) ([]House, error)
	// FormerHouses returns the houses whose latest entry in the consolidation ended by a detach, a transfer or the
	// shipment's cancellation, by shipment. It takes no lock.
	FormerHouses(context.Context, phy.TenantID, phy.ConsolidationID) ([]FormerHouse, error)
	ListOpen(context.Context, phy.TenantID, ListFilter) ([]Summary, error)
	ListReopenedReconciliations(context.Context, phy.TenantID, ReopenedFilter) ([]ReopenedReconciliation, error) // (V2.133)
}

// MembershipStore loads and writes membership ledgers. Load locks the ledger FOR UPDATE and returns a new,
// empty ledger at revision 0 for a shipment never attached; LoadForCargo locks it FOR NO KEY UPDATE, for loading,
// unloading and closing the house's cargo, and returns phy.ErrNotAttached for a shipment never attached; Read
// returns ErrNotFound for it. Save with revision 0 inserts the ledger.
type MembershipStore interface {
	Load(context.Context, phy.TenantID, phy.ShipmentID) (*phy.Membership, int64, error)
	LoadForCargo(context.Context, phy.TenantID, phy.ShipmentID) (*phy.Membership, int64, error)
	Read(context.Context, phy.TenantID, phy.ShipmentID) (*phy.Membership, int64, error)
	Save(context.Context, *phy.Membership, int64) (int64, error)
}

// LotStore loads and writes cargo lots. Load locks the lot FOR UPDATE; Read takes no lock. Loaded returns a
// lot's live load across every load execution, its volume in the unit given. LockShipments locks the shipments'
// lots FOR SHARE and OpenDiscrepancies counts their unresolved discrepancies.
type LotStore interface {
	Insert(context.Context, *phy.CargoLot) (int64, error)
	Load(context.Context, phy.TenantID, phy.CargoLotID) (*phy.CargoLot, int64, error)
	Read(context.Context, phy.TenantID, phy.CargoLotID) (*phy.CargoLot, int64, error)
	Save(context.Context, *phy.CargoLot, int64) (int64, error)
	Loaded(context.Context, phy.TenantID, phy.CargoLotID, kernel.UnitCode) (phy.LotLoad, error)
	ByShipment(context.Context, phy.TenantID, phy.ShipmentID) ([]LotRead, error)
	LockShipments(context.Context, phy.TenantID, []phy.ShipmentID) error
	OpenDiscrepancies(context.Context, phy.TenantID, []phy.ShipmentID) (int, error)
	// ConditionChangesToSettle lists the changes of condition waiting for a review or a claim decision (V2.138).
	ConditionChangesToSettle(context.Context, phy.TenantID, ReopenedFilter) ([]ConditionToSettle, error)
	// UnstatedLoadLines lists the live load lines that state no combination on lots holding packs in two or more (V2.139).
	UnstatedLoadLines(context.Context, phy.TenantID, ReopenedFilter) ([]UnstatedLoadLine, error)
	// LineCorrectionsToReview lists the corrections of load lines waiting for another person's review (V2.140).
	LineCorrectionsToReview(context.Context, phy.TenantID, ReopenedFilter) ([]LineCorrectionToReview, error)
}

// LineCorrectionToReview is a correction of what a load line holds, waiting for another person's review (V2.140; the
// owner's twenty-first decision, 2).
type LineCorrectionToReview struct {
	ExecutionID     phy.LoadExecutionID
	CorrectionNo    int
	LineNo          int
	ConsolidationID phy.ConsolidationID
	LotID           phy.CargoLotID
	ShipmentID      phy.ShipmentID
	Packs           int64
	From, To        phy.Condition
	Reason          string
	RecordedBy      string
	RecordedAt      time.Time
}

// UnstatedLoadLine is a live load line loaded before V2.139 that states no combination, on a lot holding packs in two
// or more: its lot takes no transfer until it is stated (the owner's twentieth decision, 3).
type UnstatedLoadLine struct {
	ExecutionID     phy.LoadExecutionID
	LineNo          int
	ConsolidationID phy.ConsolidationID
	LotID           phy.CargoLotID
	ShipmentID      phy.ShipmentID
	LivePacks       int64
	Conditions      []phy.Condition
}

// ConditionToSettle is a change of condition waiting for another person's review (Review) or, in effect and adding an
// anomaly, for a claim decision (V2.138), with its lot's shipment.
type ConditionToSettle struct {
	LotID      phy.CargoLotID
	ShipmentID phy.ShipmentID
	Change     phy.ConditionChange
	Review     bool
}

// LotRead is a stored lot with its revision and live loaded packs.
type LotRead struct {
	Lot      *phy.CargoLot
	Revision int64
	Loaded   int64
}

// DiscrepancyFilter selects open discrepancies: of a consolidation (its executions and the lots of its live
// houses), of a shipment, or of the tenant.
type DiscrepancyFilter struct {
	ConsolidationID phy.ConsolidationID
	ShipmentID      phy.ShipmentID
	Limit           int
}

// OpenDiscrepancy is an open discrepancy of a cargo lot (LotID) or of a load execution (ExecutionID).
type OpenDiscrepancy struct {
	LotID           phy.CargoLotID
	ExecutionID     phy.LoadExecutionID
	ConsolidationID phy.ConsolidationID
	ShipmentID      phy.ShipmentID
	No              int
	Kind            string
	Expected        int64
	Observed        int64
	Unit            string
	RaisedAt        time.Time
}

// DiscrepancyList lists open discrepancies by the time they were raised.
type DiscrepancyList interface {
	ListOpen(context.Context, phy.TenantID, DiscrepancyFilter) ([]OpenDiscrepancy, error)
}

// ExecutionRead is a stored load execution with its revision.
type ExecutionRead struct {
	Execution *phy.LoadExecution
	Revision  int64
}

// ExecutionStore loads and writes load executions. Consolidation returns the consolidation an execution tenders,
// which never changes, so that a command locks it first; Load locks the execution FOR UPDATE; Read takes no lock.
// ByConsolidation reads a consolidation's executions; WithLiveLot the ids of the LOADING or ON_HOLD executions with
// live packs of a lot; HouseLoaded a house's live loaded packs in a consolidation. UnitUse is the stuffing opened on
// a load unit that is not cancelled (a unit has at most one, and none after the stuffing was given up): the unit is
// IN_USE while it is not CLOSED, and CLOSED with it. Revision is the revision of the stuffing's own record, which
// moves when the stuffing is written; it does not see a lot measured again, more packs received of a lot, or the
// consolidation reopened.
type UnitUse struct {
	ExecutionID phy.LoadExecutionID
	State       phy.ExecutionState
	Revision    int64
}

type ExecutionStore interface {
	Insert(context.Context, *phy.LoadExecution) (int64, error)
	Consolidation(context.Context, phy.TenantID, phy.LoadExecutionID) (phy.ConsolidationID, error)
	Load(context.Context, phy.TenantID, phy.LoadExecutionID) (*phy.LoadExecution, int64, error)
	Read(context.Context, phy.TenantID, phy.LoadExecutionID) (*phy.LoadExecution, int64, error)
	Save(context.Context, *phy.LoadExecution, int64) (int64, error)
	ByConsolidation(context.Context, phy.TenantID, phy.ConsolidationID) ([]ExecutionRead, error)
	ByShipment(context.Context, phy.TenantID, phy.ShipmentID) ([]ExecutionRead, error)
	WithLiveLot(context.Context, phy.TenantID, phy.CargoLotID) ([]phy.LoadExecutionID, error)
	StuffingsWithLiveLot(context.Context, phy.TenantID, phy.CargoLotID) ([]phy.LoadExecutionID, error)
	// HoldingLot returns every execution with live packs of the lot, whatever its kind and state (V2.141).
	HoldingLot(context.Context, phy.TenantID, phy.CargoLotID) ([]phy.LoadExecutionID, error)
	// WithLiveLots returns the executions in any state with live packs of any of the lots, by execution id.
	WithLiveLots(context.Context, phy.TenantID, []phy.CargoLotID) ([]phy.LoadExecutionID, error)
	// LockWithoutWaiting locks the executions FOR UPDATE and never waits for a lock another transaction holds: if any
	// of them is busy it answers phy.ErrConflict naming the busy ones.
	LockWithoutWaiting(context.Context, phy.TenantID, []phy.LoadExecutionID) error
	HouseLoaded(context.Context, phy.TenantID, phy.ConsolidationID, phy.ShipmentID) (int64, error)
	// HouseTakenBack returns the house's packs taken back from the carrier (OFFLOADED_BY_FORWARDER) in the
	// consolidation's closed load executions (V2.112).
	HouseTakenBack(context.Context, phy.TenantID, phy.ConsolidationID, phy.ShipmentID) (int64, error)
	// HouseRework returns the latest rework of a sealed container of the consolidation in which the house was unloaded,
	// by the time PHY entered its reversals (V2.86); false when it was unloaded in none.
	HouseRework(context.Context, phy.TenantID, phy.ConsolidationID, phy.ShipmentID) (phy.ReworkRef, bool, error)
	// HouseOffULDWeighingOpen is whether a weighing of the house's packs unloaded from the consolidation's ULDs is a
	// discrepancy not accepted (V2.126)
	HouseOffULDWeighingOpen(context.Context, phy.TenantID, phy.ConsolidationID, phy.ShipmentID) (bool, error)
	// HouseReworkSince is HouseRework over the reversals PHY entered at or after the time given.
	HouseReworkSince(context.Context, phy.TenantID, phy.ConsolidationID, phy.ShipmentID, time.Time) (phy.ReworkRef, bool, error)
	// HouseLastReversal returns the business time of the house's latest reversal, of any kind, in any execution of the
	// consolidation (V2.87); false when it has none, that is when it was never loaded.
	HouseLastReversal(context.Context, phy.TenantID, phy.ConsolidationID, phy.ShipmentID) (time.Time, bool, error)
	UnitUses(context.Context, phy.TenantID, phy.ConsolidationID) (map[int]UnitUse, error)
	// LastCancellations returns, by load unit, the business time of the latest cancellation of a stuffing of the unit.
	LastCancellations(context.Context, phy.TenantID, phy.ConsolidationID) (map[int]time.Time, error)
}

type Receipts interface {
	Find(context.Context, phy.TenantID, string) (Receipt, bool, error)
	Save(context.Context, phy.TenantID, Receipt) error
}

type IntegrationOutbox interface {
	EnqueuePHYEvent(context.Context, phy.Event) error
}

// Authorization decides on consolidation, house and load execution commands by the consolidation, and on cargo
// lot commands by the lot.
type Authorization interface {
	RequireConsolidationAction(context.Context, Scope, Action, phy.ConsolidationID) error
	RequireLotAction(context.Context, Scope, Action, phy.CargoLotID) error
}

// LoadIntents reads FUL's LoadIntent v1 of a shipment (relationship 7). It is called outside PHY's
// transactions; an unknown shipment is ErrUnknownShipment.
type LoadIntents interface {
	LoadIntent(ctx context.Context, tenant phy.TenantID, shipment phy.ShipmentID) (phy.LoadIntent, error)
}

// TransferOperations reads what FUL records of the re-plan operation a transfer names (V2.141; LT-5), outside PHY's
// transactions: the operation whose transfer step, of the lot, is issued for the command. An operation that does not
// exist, is not a re-plan with such a step issued for this command, or whose cut of the house or new shipment are not
// done, is ErrUnknownOperation.
type TransferOperations interface {
	TransferOperation(ctx context.Context, tenant phy.TenantID, operationID, commandID string, lot phy.CargoLotID) (phy.TransferOperation, error)
}

// ResolvedLocation is a location resolved against the location reference data (F2): its UN/LOCODE, for AIR
// its IATA airport code, and the edition used.
type ResolvedLocation struct {
	Code    kernel.LocationCode
	IATA    string
	Edition string
}

// Locations resolves a UN/LOCODE, an alias carriers use, or for AIR an IATA airport code, for a mode. It is
// called outside PHY's transactions.
type Locations interface {
	Resolve(ctx context.Context, mode phy.Mode, l kernel.LocationCode) (ResolvedLocation, error)
}

// Clock tells the time PHY records a command (T1).
type Clock interface{ Now() time.Time }

// Deps are the ports every PHY command uses. Window bounds the business time a command states against the
// time Clock records it (T1).
type Deps struct {
	Tx             TxRunner
	Consolidations ConsolidationStore
	Memberships    MembershipStore
	Lots           LotStore
	Executions     ExecutionStore
	Receipts       Receipts
	Outbox         IntegrationOutbox
	Auth           Authorization
	Clock          Clock
	Window         kernel.RecordWindow
	// Settings keeps PHY's settings (V2.120); nil answers the defaults to a check and refuses a settings command.
	Settings SettingsStore
	// LoadPlans keeps the bookings' load plan confirmations (V2.123); a delivery's gate reads them (V2.124).
	LoadPlans LoadPlanStore
	// Attempts is how many times a command that fails with phy.ErrRetryable is run in all; 0 is the default of 6, 1
	// runs it once, with no retry, and a negative number is read as 1. Backoff is the first wait between attempts,
	// doubled for each next one (no wait is longer than a second) with up to its own length added at random; 0 or less
	// is the default of 5 ms.
	Attempts int
	Backoff  time.Duration

	// sleep and jitter are read by the tests: the wait, and the random part of it in [0, n). Nil: the context-aware
	// timer and math/rand.
	sleep  func(context.Context, time.Duration) error
	jitter func(time.Duration) time.Duration
}

func (d Deps) check(ctx context.Context, s Scope, commandID string, occurredAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.Tx == nil || d.Consolidations == nil || d.Memberships == nil || d.Lots == nil || d.Executions == nil || d.Receipts == nil ||
		d.Outbox == nil || d.Auth == nil || d.Clock == nil {
		return ErrMissingDependency
	}
	if s.TenantID == "" || strings.TrimSpace(s.ActorID) == "" || commandID == "" || occurredAt.IsZero() {
		return ErrUnauthenticated
	}
	if scoped, ok := d.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != string(s.TenantID) {
		return ErrUnauthorized
	}
	return nil
}

// begin checks a command and returns its stored receipt if the command was already committed. Otherwise it
// returns the time PHY records the command, if the command's business time lies within the record window
// before it (T1); the window is checked after the replay, so a command retried later still gets its receipt.
func (d Deps) begin(ctx context.Context, s Scope, commandID string, occurredAt time.Time, command any) (hash string, entered time.Time, stored Receipt, replayed bool, err error) {
	if err = d.check(ctx, s, commandID, occurredAt); err != nil {
		return "", time.Time{}, Receipt{}, false, err
	}
	if hash, err = requestHash(command); err != nil {
		return "", time.Time{}, Receipt{}, false, err
	}
	if stored, replayed, err = d.replay(ctx, s.TenantID, commandID, hash); err != nil || replayed {
		return hash, time.Time{}, stored, replayed, err
	}
	entered = d.Clock.Now().UTC().Truncate(time.Microsecond)
	if err = d.Window.Check(occurredAt, entered); err != nil {
		return "", time.Time{}, Receipt{}, false, fmt.Errorf("%w: business time %s, recorded %s", err, occurredAt.Format(time.RFC3339), entered.Format(time.RFC3339))
	}
	return hash, entered, Receipt{}, false, nil
}

func (d Deps) authorize(ctx context.Context, s Scope, action Action, ids ...phy.ConsolidationID) error {
	for _, id := range ids {
		if err := d.Auth.RequireConsolidationAction(ctx, s, action, id); err != nil {
			return fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
	}
	return nil
}

func (d Deps) authorizeLot(ctx context.Context, s Scope, action Action, id phy.CargoLotID) error {
	if err := d.Auth.RequireLotAction(ctx, s, action, id); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	return nil
}

// replay returns the stored receipt of a command whose payload is unchanged.
func (d Deps) replay(ctx context.Context, tenant phy.TenantID, commandID, hash string) (Receipt, bool, error) {
	var stored Receipt
	var found bool
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, tenant, commandID)
		if err != nil || !ok {
			return err
		}
		if r.RequestHash != hash {
			return ErrIdempotencyConflict
		}
		stored, found = r, true
		return nil
	})
	return stored, found, err
}

// aggregate is a consolidation, a membership ledger, a cargo lot or a load execution whose events a command
// commits.
type aggregate interface {
	Pending() []phy.Event
	Acknowledge()
}

// group is several aggregates one command commits together.
type group []aggregate

func (g group) Pending() []phy.Event {
	var events []phy.Event
	for _, a := range g {
		events = append(events, a.Pending()...)
	}
	return events
}

func (g group) Acknowledge() {
	for _, a := range g {
		a.Acknowledge()
	}
}

// write commits mutate's aggregate, its Outbox events and the command receipt in one transaction, and runs the
// transaction again when it fails with phy.ErrRetryable (see retrying). A receipt stored meanwhile by a concurrent
// replay wins.
func (d Deps) write(ctx context.Context, s Scope, commandID, hash string, mutate func(context.Context) (Receipt, aggregate, error)) (Receipt, error) {
	return d.retrying(ctx, func() (Receipt, error) { return d.writeOnce(ctx, s, commandID, hash, mutate) })
}

// Defaults of Deps.Attempts and Deps.Backoff: six attempts in all, the first wait 5 ms and every next one twice as
// long, each with up to its own length added at random. The five waits then add up to between 155 ms (5 + 10 + 20 + 40
// + 80) and just under 310 ms (twice that); this is arithmetic, not a measurement. No wait is longer than maxBackoff
// before the random part is added, whatever Backoff and Attempts say, so the doubling cannot overflow.
const (
	defaultAttempts = 6
	defaultBackoff  = 5 * time.Millisecond
	maxBackoff      = time.Second
)

// retrying runs attempt, which runs one whole command in a transaction of its own, again when it fails with
// phy.ErrRetryable: another command was busy with a stuffing, or the stuffings loading a lot changed. The failed
// transaction has rolled back before attempt returns, and Tx.WithinTransaction has returned its connection, so nothing
// is held while it waits, and nothing it wrote is left behind, for it wrote nothing that a rollback keeps. It makes at
// most Deps.Attempts attempts, waits between them as Deps.Backoff says, ends the wait when ctx ends (with ctx's error)
// and answers the conflict of the last attempt as before. An attempt that fails after ctx has ended answers ctx's error
// whatever the attempt's own error is: a cancellation that reaches the driver while it writes makes it close the
// connection and answer a network error that does not carry context.Canceled or context.DeadlineExceeded.
// Any other error, a stale revision (a plain phy.ErrConflict) included, ends it at once: the caller's data is stale and
// a retry would apply the command to a state it did not see.
func (d Deps) retrying(ctx context.Context, attempt func() (Receipt, error)) (Receipt, error) {
	attempts, wait := d.Attempts, d.Backoff
	if attempts == 0 {
		attempts = defaultAttempts
	}
	if wait <= 0 {
		wait = defaultBackoff
	}
	sleep, jitter := d.sleep, d.jitter
	if sleep == nil {
		sleep = pause
	}
	if jitter == nil {
		jitter = func(n time.Duration) time.Duration { return rand.N(n) }
	}
	for n := 1; ; n++ {
		receipt, err := attempt()
		if err != nil && ctx.Err() != nil {
			return Receipt{}, ctx.Err()
		}
		if err == nil || !errors.Is(err, phy.ErrRetryable) || n >= attempts {
			return receipt, err
		}
		wait = min(wait, maxBackoff)
		if err := sleep(ctx, wait+jitter(wait)); err != nil {
			return Receipt{}, err
		}
		wait *= 2
	}
}

// pause waits for d or until ctx ends, in which case it answers ctx's error.
func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// writeOnce is one attempt of write. What it commits and reads back it keeps in variables of its own, so nothing a
// failed attempt did reaches the next one.
func (d Deps) writeOnce(ctx context.Context, s Scope, commandID, hash string, mutate func(context.Context) (Receipt, aggregate, error)) (Receipt, error) {
	var result Receipt
	var changed aggregate
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, s.TenantID, commandID)
		if err != nil {
			return err
		}
		if ok {
			if r.RequestHash != hash {
				return ErrIdempotencyConflict
			}
			result = r
			return nil
		}
		receipt, agg, err := mutate(txCtx)
		if err != nil {
			return err
		}
		for _, e := range agg.Pending() {
			if err = d.Outbox.EnqueuePHYEvent(txCtx, e); err != nil {
				return err
			}
		}
		receipt.CommandID, receipt.RequestHash = commandID, hash
		if err = d.Receipts.Save(txCtx, s.TenantID, receipt); err != nil {
			return err
		}
		result, changed = receipt, agg
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	if changed != nil {
		changed.Acknowledge()
	}
	return result, nil
}

// changeLot commits one change to a stored cargo lot, locked FOR UPDATE, at the revision the caller expects;
// apply returns the item it wrote.
func (d Deps) changeLot(ctx context.Context, s Scope, commandID, hash string, entered time.Time, id phy.CargoLotID, expected int64,
	apply func(context.Context, *phy.CargoLot) (int, error)) (Receipt, error) {
	return d.changeLotAfter(ctx, s, commandID, hash, entered, id, expected, nil, apply)
}

// changeLotAfter is changeLot with first, if given, run in the transaction before the lot is locked: a lock
// that comes earlier in the lock order.
func (d Deps) changeLotAfter(ctx context.Context, s Scope, commandID, hash string, entered time.Time, id phy.CargoLotID, expected int64,
	first func(context.Context) error, apply func(context.Context, *phy.CargoLot) (int, error)) (Receipt, error) {
	return d.changeLotAlso(ctx, s, commandID, hash, entered, id, expected, first,
		func(txCtx context.Context, l *phy.CargoLot) (int, []ExecutionRead, error) {
			item, err := apply(txCtx, l)
			return item, nil, err
		})
}

// changeLotAlso is changeLotAfter whose apply may also change stuffings it has locked after the lot (a hold placed on
// a stuffing the lot's packs are in): they are saved at the revision they were read at, and their events are committed
// with the command's.
func (d Deps) changeLotAlso(ctx context.Context, s Scope, commandID, hash string, entered time.Time, id phy.CargoLotID, expected int64,
	first func(context.Context) error, apply func(context.Context, *phy.CargoLot) (int, []ExecutionRead, error)) (Receipt, error) {
	return d.write(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		if first != nil {
			if err := first(txCtx); err != nil {
				return Receipt{}, nil, err
			}
		}
		l, revision, err := d.Lots.Load(txCtx, s.TenantID, id)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != expected {
			return Receipt{}, nil, phy.ErrConflict
		}
		item, others, err := apply(txCtx, l)
		if err != nil {
			return Receipt{}, nil, err
		}
		l.Stamp(entered)
		revision, err = d.Lots.Save(txCtx, l, revision)
		if err != nil {
			return Receipt{}, nil, err
		}
		changed := group{l}
		for _, o := range others {
			o.Execution.Stamp(entered)
			if _, err = d.Executions.Save(txCtx, o.Execution, o.Revision); err != nil {
				return Receipt{}, nil, err
			}
			changed = append(changed, o.Execution)
		}
		return Receipt{LotID: id, NewRevision: revision, ItemNo: item}, changed, nil
	})
}

// executionCommand begins a load execution command: the replay check, then the execution's consolidation, which
// never changes and is what the command is authorized on.
func (d Deps) executionCommand(ctx context.Context, s Scope, commandID string, occurredAt time.Time, command any, action Action,
	id phy.LoadExecutionID) (hash string, entered time.Time, consolidation phy.ConsolidationID, stored Receipt, replayed bool, err error) {
	if hash, entered, stored, replayed, err = d.begin(ctx, s, commandID, occurredAt, command); err != nil || replayed {
		return hash, entered, "", stored, replayed, err
	}
	if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		consolidation, err = d.Executions.Consolidation(txCtx, s.TenantID, id)
		return err
	}); err != nil {
		return "", time.Time{}, "", Receipt{}, false, err
	}
	return hash, entered, consolidation, Receipt{}, false, d.authorize(ctx, s, action, consolidation)
}

// changeExecutionAlso commits one change to a stored load execution at the revision the caller expects, after locking
// its consolidation FOR SHARE and the execution FOR UPDATE; apply returns the item it wrote. A change that adds nothing
// (a carrier message recorded already) keeps the revision. apply may also change other executions it has locked (a
// hold placed on another stuffing of a lot): they are saved at the revision they were read at, and their events are
// committed with the command's.
func (d Deps) changeExecutionAlso(ctx context.Context, s Scope, commandID, hash string, entered time.Time, consolidation phy.ConsolidationID,
	id phy.LoadExecutionID, expected int64, apply func(context.Context, *phy.Consolidation, *phy.LoadExecution) (int, []ExecutionRead, error)) (Receipt, error) {
	return d.write(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		c, _, err := d.Consolidations.LoadShared(txCtx, s.TenantID, consolidation)
		if err != nil {
			return Receipt{}, nil, err
		}
		x, revision, err := d.Executions.Load(txCtx, s.TenantID, id)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != expected {
			return Receipt{}, nil, phy.ErrConflict
		}
		item, others, err := apply(txCtx, c, x)
		if err != nil {
			return Receipt{}, nil, err
		}
		// a statement of a line's combinations, a correction and its review record no event (V2.139, V2.140)
		if added := x.Added(); len(x.Pending()) > 0 || len(added.Stated) > 0 || len(added.Corrections) > 0 || len(added.ReviewedCorrections) > 0 ||
			len(added.Allotted) > 0 {
			x.Stamp(entered)
			if revision, err = d.Executions.Save(txCtx, x, revision); err != nil {
				return Receipt{}, nil, err
			}
		}
		changed := group{x}
		for _, o := range others {
			if len(o.Execution.Pending()) == 0 && len(o.Execution.Added().Allotted) == 0 { // held, or re-apportioned (V2.141)
				continue
			}
			o.Execution.Stamp(entered)
			if _, err = d.Executions.Save(txCtx, o.Execution, o.Revision); err != nil {
				return Receipt{}, nil, err
			}
			changed = append(changed, o.Execution)
		}
		return Receipt{ExecutionID: id, ConsolidationID: consolidation, NewRevision: revision, ItemNo: item}, changed, nil
	})
}

// changeConsolidation commits one change to a stored consolidation, locked FOR UPDATE, at the revision the
// caller expects; apply may read the consolidation's live houses in the transaction.
func (d Deps) changeConsolidation(ctx context.Context, s Scope, commandID, hash string, entered time.Time, id phy.ConsolidationID, expected int64,
	apply func(context.Context, *phy.Consolidation) error) (Receipt, error) {
	return d.changeConsolidationItem(ctx, s, commandID, hash, entered, id, expected, func(txCtx context.Context, c *phy.Consolidation) (int, error) {
		return 0, apply(txCtx, c)
	})
}

// changeConsolidationItem is changeConsolidation whose apply returns the item it wrote, such as a load unit.
func (d Deps) changeConsolidationItem(ctx context.Context, s Scope, commandID, hash string, entered time.Time, id phy.ConsolidationID,
	expected int64, apply func(context.Context, *phy.Consolidation) (int, error)) (Receipt, error) {
	return d.write(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		c, revision, err := d.Consolidations.Load(txCtx, s.TenantID, id)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != expected {
			return Receipt{}, nil, phy.ErrConflict
		}
		item, err := apply(txCtx, c)
		if err != nil {
			return Receipt{}, nil, err
		}
		c.Stamp(entered)
		revision, err = d.Consolidations.Save(txCtx, c, revision)
		return Receipt{ConsolidationID: id, NewRevision: revision, ItemNo: item}, c, err
	})
}

// changeHouse commits one change to a shipment's membership ledger at the revision the caller expects, after
// locking the consolidations it touches FOR SHARE in id order. apply gets them in the order given.
func (d Deps) changeHouse(ctx context.Context, s Scope, commandID, hash string, entered time.Time, shipment phy.ShipmentID, expected int64,
	ids []phy.ConsolidationID, apply func(context.Context, *phy.Membership, []*phy.Consolidation) error) (Receipt, error) {
	return d.write(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		consols := make([]*phy.Consolidation, len(ids))
		order := []int{0}
		if len(ids) == 2 {
			order = []int{0, 1}
			if ids[1] < ids[0] {
				order = []int{1, 0}
			}
		}
		for _, i := range order {
			c, _, err := d.Consolidations.LoadShared(txCtx, s.TenantID, ids[i])
			if err != nil {
				return Receipt{}, nil, err
			}
			consols[i] = c
		}
		m, revision, err := d.Memberships.Load(txCtx, s.TenantID, shipment)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != expected {
			return Receipt{}, nil, phy.ErrConflict
		}
		if err = apply(txCtx, m, consols); err != nil {
			return Receipt{}, nil, err
		}
		m.Stamp(entered)
		if revision, err = d.Memberships.Save(txCtx, m, revision); err != nil {
			return Receipt{}, nil, err
		}
		// The receipt names the live entry, or the one a detach ended.
		receipt := Receipt{ShipmentID: shipment, NewRevision: revision}
		if live, ok := m.Live(); ok {
			receipt.ConsolidationID, receipt.EntryNo = live.ConsolidationID, live.No
		}
		for no, e := range m.EndedEntries() {
			if receipt.EntryNo == 0 {
				receipt.ConsolidationID, receipt.EntryNo = e.ConsolidationID, no
			}
		}
		return receipt, m, nil
	})
}

func requestHash(command any) (string, error) {
	blob, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:]), nil
}

// resolveRoute resolves a route's locations for a mode, so that a consolidation version freezes the
// UN/LOCODEs, for AIR the IATA airport codes, and the edition used (F2).
func resolveRoute(ctx context.Context, locations Locations, mode phy.Mode, origin, destination kernel.LocationCode) (phy.Route, error) {
	if origin.IsZero() && destination.IsZero() {
		return phy.Route{}, nil
	}
	if locations == nil {
		return phy.Route{}, fmt.Errorf("%w: PHY has no location reference data", ErrMissingDependency)
	}
	if !mode.Valid() || origin.IsZero() || destination.IsZero() {
		return phy.Route{}, phy.ErrInvalidRoute
	}
	from, err := locations.Resolve(ctx, mode, origin)
	if err != nil {
		return phy.Route{}, err
	}
	to, err := locations.Resolve(ctx, mode, destination)
	if err != nil {
		return phy.Route{}, err
	}
	if from.Edition != to.Edition {
		return phy.Route{}, fmt.Errorf("%w: the reference data edition changed while the route was resolved; try again", phy.ErrConflict)
	}
	r := phy.Route{Origin: from.Code, Destination: to.Code, LocationEdition: from.Edition}
	if mode == phy.ModeAir {
		r.OriginIATA, r.DestinationIATA = from.IATA, to.IATA
	}
	return r, nil
}
