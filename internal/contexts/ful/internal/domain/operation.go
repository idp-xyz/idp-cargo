package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// One-step operations (stage 4, V2.114; the owner's acceptance criteria in 验收标准_阶段4_执行中的异常.md, "做法"). An
// operation such as attaching a house or moving it to another consolidation spans modules: the platform runs its steps
// in a fixed order, each committed in its own module under the person's own identity. FUL keeps the record of the
// operation, as ORG keeps an onboarding's: what was asked, the steps planned, and for each step the command the
// platform issued (its id and payload, resent unchanged to finish it, so that a module answers a step it committed with
// its stored receipt and never does it twice), whether the module did it or refused it and why. Nothing is rolled back:
// an operation a module refused stops there, is listed until it is finished by sending the same request again or
// abandoned with a reason, and every module keeps what it did. Only the platform writes the record.

type OperationID string

// OperationKind is what an operation does.
type OperationKind string

const (
	// OperationAttach attaches a house to a consolidation: PHY attaches it, FUL records it, and AIR or SEA associates its
	// house bill with the consolidation's movement when there is one.
	OperationAttach OperationKind = "ATTACH"
	// OperationChangeConsolidation moves a house to another consolidation: PHY transfers it, FUL records it, AIR or SEA
	// ends its house bill's association with the old movement and associates it with the new one, under the same number.
	OperationChangeConsolidation OperationKind = "CHANGE_CONSOLIDATION"
	// OperationBookingChange follows the carrier's change of a booking: BOOK records it, AIR or SEA links the movement
	// to it again, and FUL links each house's main carriage to it again.
	OperationBookingChange OperationKind = "BOOKING_CHANGE"
	// OperationShortShip splits a house before the tender (V2.115): FUL cuts it to the pieces that stay and plans the rest
	// as a shipment of its own (COM reserves the obligation for it), PHY refreshes the house, AIR or SEA its house bill,
	// and the rest is attached to the consolidation named.
	OperationShortShip OperationKind = "SHORT_SHIP"
	// OperationReplanOffloaded does the same after the airline offloaded pieces and the forwarder took them back
	// (V2.115): PHY refreshes the house in its closed consolidation and the offload is accepted.
	OperationReplanOffloaded OperationKind = "REPLAN_OFFLOADED"
	// OperationReleaseBooking releases a booking from its consolidation's master (V2.129; 验收标准 八.6d 1): AIR takes it off
	// the movement, then BOOK withdraws its MAWB number, which other bookings of the consolidation still hold.
	OperationReleaseBooking OperationKind = "RELEASE_BOOKING"
)

func (k OperationKind) valid() bool {
	return k == OperationAttach || k == OperationChangeConsolidation || k == OperationBookingChange || k == OperationShortShip ||
		k == OperationReplanOffloaded || k == OperationReleaseBooking
}

// namesBooking reports whether the kind acts on a booking, which it names.
func (k OperationKind) namesBooking() bool {
	return k == OperationBookingChange || k == OperationReleaseBooking
}

// split is whether the operation splits a house.
func (k OperationKind) split() bool { return k == OperationShortShip || k == OperationReplanOffloaded }

// OperationState is how far an operation went.
type OperationState string

const (
	OperationRunning   OperationState = "RUNNING"   // a step is to be issued or its outcome is not recorded yet
	OperationStopped   OperationState = "STOPPED"   // a module refused a step
	OperationDone      OperationState = "DONE"      // every step done
	OperationAbandoned OperationState = "ABANDONED" // given up with a reason; what the modules did stays
)

// StepState is how far a step went.
type StepState string

const (
	StepPlanned StepState = "PLANNED"
	StepIssued  StepState = "ISSUED" // the command was sent; its outcome is not recorded yet
	StepDone    StepState = "DONE"
	StepRefused StepState = "REFUSED"
)

// Modules a step may go to.
const (
	ModulePHY  = "PHY"
	ModuleFUL  = "FUL"
	ModuleAIR  = "AIR"
	ModuleSEA  = "SEA"
	ModuleBOOK = "BOOK"
	ModuleCOM  = "COM" // since V2.115: the reservation of an obligation for the shipment a split makes
)

var (
	ErrInvalidOperation = errors.New("ful: FUL_INVALID_OPERATION: invalid one-step operation")
	ErrOperationClosed  = errors.New("ful: FUL_OPERATION_CLOSED: the one-step operation is done or abandoned")
	ErrStepOutOfOrder   = errors.New("ful: FUL_STEP_OUT_OF_ORDER: a step of a one-step operation is issued only after every step before it is done")
	ErrOtherRequest     = errors.New("ful: FUL_OPERATION_ID_TAKEN: the operation id was used for another request")
	// ErrOperationRunning: a runner holds the operation (the database's check of its run lock).
	ErrOperationRunning = errors.New("ful: FUL_OPERATION_RUNNING: the one-step operation is being run")
)

// PlannedStep is a step as the platform plans it: the module, its command, and what it acts on (a shipment, a
// movement, a booking).
type PlannedStep struct {
	Module  string
	Command string
	Subject string
}

// OperationStep is a step of an operation and how far it went: the attempt, the command the platform issued for it (its
// id and payload, as sent) and who it was issued for, and the module's refusal of the latest attempt.
type OperationStep struct {
	No        int
	Module    string
	Command   string
	Subject   string
	State     StepState
	Attempt   int
	CommandID string
	Payload   string
	IssuedBy  string
	IssuedAt  time.Time
	Refusal   string
	ChangedAt time.Time
	EnteredAt time.Time // when FUL entered the step's latest change
}

// OperationRecord is an operation's state.
type OperationRecord struct {
	TenantID        TenantID
	OperationID     OperationID
	Kind            OperationKind
	RequestSHA256   string // of the request as the platform received it: the same operation id is the same request
	Request         string // the request, a JSON object, from which the platform goes on with it (V2.189); empty on one recorded before
	RequestedBy     string
	RequestedAt     time.Time
	EnteredAt       time.Time
	ConsolidationID string // the consolidation acted on (for a change, the one the house leaves)
	ToConsolidation string // for a change of consolidation, the one the house goes to
	BookingID       string // for a booking change
	ToBooking       string // for a split, the booking the rest is linked to (V2.136, SP-L2); empty when none is named
	Shipments       []ShipmentID
	Steps           []OperationStep
	State           OperationState
	AbandonedBy     string
	OnBehalf        bool // abandoned by someone other than whoever asked for it (since V2.116)
	AbandonReason   string
	AbandonedAt     time.Time
	AbandonEntered  time.Time
}

// Operation is a one-step operation's record.
type Operation struct {
	state   OperationRecord
	pending []Event
	changed map[int]bool // steps changed since the record was loaded
}

// OperationRequest is what a new operation records of the request.
type OperationRequest struct {
	Kind            OperationKind
	RequestSHA256   string
	Request         string // a JSON object (V2.189)
	ConsolidationID string
	ToConsolidation string
	BookingID       string
	ToBooking       string // V2.136 (SP-L2)
	Shipments       []ShipmentID
	Steps           []PlannedStep
}

const (
	eventOperationStopped   = "ExecutionOperationStopped.v1"
	eventOperationDone      = "ExecutionOperationDone.v1"
	eventOperationAbandoned = "ExecutionOperationAbandoned.v1"
)

// StartOperation records a new operation, its steps planned, as RUNNING.
func StartOperation(tenant TenantID, id OperationID, r OperationRequest, by string, at time.Time) (*Operation, error) {
	switch {
	case tenant == "" || !identifier(string(id)) || !r.Kind.valid() || len(r.RequestSHA256) != 64 || blank(by) || at.IsZero():
		return nil, fmt.Errorf("%w: id, kind, request or who asked", ErrInvalidOperation)
	case !jsonObject(r.Request):
		return nil, fmt.Errorf("%w: the request, a JSON object", ErrInvalidOperation)
	case !identifier(r.ConsolidationID) && r.BookingID == "":
		return nil, fmt.Errorf("%w: the consolidation or the booking acted on", ErrInvalidOperation)
	case r.Kind == OperationChangeConsolidation && r.ToConsolidation == "",
		r.ToConsolidation != "" && (!(r.Kind == OperationChangeConsolidation || r.Kind.split()) || !identifier(r.ToConsolidation) ||
			r.ToConsolidation == r.ConsolidationID || r.ConsolidationID == ""):
		return nil, fmt.Errorf("%w: a change of consolidation names the other consolidation, a split may, no other kind does", ErrInvalidOperation)
	case r.Kind.namesBooking() != (r.BookingID != ""), r.BookingID != "" && !identifier(r.BookingID):
		return nil, fmt.Errorf("%w: a booking change or release, and only they, name the booking", ErrInvalidOperation)
	case r.ToBooking != "" && (!r.Kind.split() || !identifier(r.ToBooking)):
		return nil, fmt.Errorf("%w: a split, and only it, may name the booking the rest is linked to", ErrInvalidOperation)
	case len(r.Steps) == 0 || len(r.Steps) > 200:
		return nil, fmt.Errorf("%w: 1 to 200 steps", ErrInvalidOperation)
	}
	for _, s := range r.Shipments {
		if !identifier(string(s)) {
			return nil, fmt.Errorf("%w: shipment %q", ErrInvalidOperation, s)
		}
	}
	if len(r.Shipments) != len(slices.Compact(slices.Sorted(slices.Values(r.Shipments)))) {
		return nil, fmt.Errorf("%w: a shipment named twice", ErrInvalidOperation)
	}
	o := &Operation{state: OperationRecord{TenantID: tenant, OperationID: id, Kind: r.Kind, RequestSHA256: r.RequestSHA256, Request: r.Request, RequestedBy: by,
		RequestedAt: at.UTC(), ConsolidationID: r.ConsolidationID, ToConsolidation: r.ToConsolidation, BookingID: r.BookingID,
		ToBooking: r.ToBooking, Shipments: slices.Clone(r.Shipments), State: OperationRunning}, changed: map[int]bool{}}
	for i, p := range r.Steps {
		if !slices.Contains([]string{ModulePHY, ModuleFUL, ModuleAIR, ModuleSEA, ModuleBOOK, ModuleCOM}, p.Module) || !identifier(p.Command) || !identifier(p.Subject) {
			return nil, fmt.Errorf("%w: step %d", ErrInvalidOperation, i+1)
		}
		o.state.Steps = append(o.state.Steps, OperationStep{No: i + 1, Module: p.Module, Command: p.Command, Subject: p.Subject, State: StepPlanned,
			ChangedAt: at.UTC()})
		o.changed[i] = true
	}
	return o, nil
}

// jsonObject is whether s is a JSON object.
func jsonObject(s string) bool {
	var x map[string]json.RawMessage
	return json.Unmarshal([]byte(s), &x) == nil && x != nil
}

// Same is whether a request is the one the operation records: a resend with the same operation id.
func (o *Operation) Same(kind OperationKind, requestSHA256 string) error {
	if kind != o.state.Kind || requestSHA256 != o.state.RequestSHA256 {
		return fmt.Errorf("%w: %s", ErrOtherRequest, o.state.OperationID)
	}
	return nil
}

// Next is the first step not done; false when every step is.
func (o *Operation) Next() (OperationStep, bool) {
	for _, s := range o.state.Steps {
		if s.State != StepDone {
			return s, true
		}
	}
	return OperationStep{}, false
}

// Issue records the command the platform sends for the next step, for whom: a planned step's first attempt, or a
// refused step's next one (a new command id). The operation runs again.
func (o *Operation) Issue(no int, commandID, payload, by string, at time.Time) error {
	i, err := o.next(no, at)
	if err != nil {
		return err
	}
	s := &o.state.Steps[i]
	switch {
	case s.State != StepPlanned && s.State != StepRefused:
		return fmt.Errorf("%w: step %d is %s", ErrInvalidOperation, no, s.State)
	case !identifier(commandID) || payload == "" || blank(by):
		return fmt.Errorf("%w: the command of step %d", ErrInvalidOperation, no)
	case slices.ContainsFunc(o.state.Steps, func(x OperationStep) bool { return x.CommandID == commandID }):
		return fmt.Errorf("%w: command %s was issued for a step already", ErrInvalidOperation, commandID)
	}
	s.State, s.Attempt, s.CommandID, s.Payload, s.IssuedBy, s.IssuedAt, s.Refusal, s.ChangedAt, s.EnteredAt =
		StepIssued, s.Attempt+1, commandID, payload, by, at.UTC(), "", at.UTC(), time.Time{}
	o.state.State, o.changed[i] = OperationRunning, true
	return nil
}

// Complete records that the module did an issued step; the operation is done after its last step.
func (o *Operation) Complete(no int, at time.Time) error {
	i, err := o.issued(no, at)
	if err != nil {
		return err
	}
	o.state.Steps[i].State, o.state.Steps[i].ChangedAt, o.state.Steps[i].EnteredAt, o.changed[i] = StepDone, at.UTC(), time.Time{}, true
	if _, more := o.Next(); !more {
		o.state.State = OperationDone
		o.record(eventOperationDone, at)
	}
	return nil
}

// Refuse records that the module refused an issued step, and why; the operation stops there. With again the runner issues
// the step's next attempt at once (V2.189: the record it reads had changed meanwhile), so nobody is told that the
// operation stopped.
func (o *Operation) Refuse(no int, refusal string, again bool, at time.Time) error {
	i, err := o.issued(no, at)
	if err != nil {
		return err
	}
	if !text(refusal) {
		return fmt.Errorf("%w: the refusal of step %d", ErrInvalidOperation, no)
	}
	o.state.Steps[i].State, o.state.Steps[i].Refusal, o.state.Steps[i].ChangedAt, o.state.Steps[i].EnteredAt, o.changed[i] = StepRefused, refusal, at.UTC(), time.Time{}, true
	o.state.State = OperationStopped
	if !again {
		o.record(eventOperationStopped, at)
	}
	return nil
}

// Abandon gives the operation up, with a reason, by whoever asked for it, or on behalf by someone the caller found
// allowed to abandon others' operations (the owner's decision of 2026-12-02), while no runner runs it (the database
// checks the run lock): what the modules did stays as it is, and a step whose outcome was not recorded stays as issued.
func (o *Operation) Abandon(reason, by string, onBehalf bool, at time.Time) error {
	switch {
	case o.closed():
		return ErrOperationClosed
	case by != o.state.RequestedBy && !onBehalf:
		return fmt.Errorf("%w: only %s, who asked for it, or someone allowed to abandon others' operations, abandons operation %s", ErrInvalidOperation,
			o.state.RequestedBy, o.state.OperationID)
	case !text(reason) || at.Before(o.lastChange()):
		return fmt.Errorf("%w: the reason and the time of the abandonment", ErrInvalidOperation)
	}
	o.state.State, o.state.AbandonedBy, o.state.AbandonReason, o.state.AbandonedAt = OperationAbandoned, by, reason, at.UTC()
	o.state.OnBehalf = by != o.state.RequestedBy
	o.record(eventOperationAbandoned, at)
	return nil
}

func (o *Operation) next(no int, at time.Time) (int, error) {
	if o.closed() {
		return 0, ErrOperationClosed
	}
	next, more := o.Next()
	switch {
	case !more || next.No != no:
		return 0, fmt.Errorf("%w: step %d", ErrStepOutOfOrder, no)
	case at.IsZero() || at.Before(o.lastChange()):
		return 0, fmt.Errorf("%w: the time of step %d", ErrInvalidOperation, no)
	}
	return no - 1, nil
}

func (o *Operation) issued(no int, at time.Time) (int, error) {
	i, err := o.next(no, at)
	if err != nil {
		return 0, err
	}
	if o.state.Steps[i].State != StepIssued {
		return 0, fmt.Errorf("%w: step %d is %s, not issued", ErrInvalidOperation, no, o.state.Steps[i].State)
	}
	return i, nil
}

func (o *Operation) closed() bool {
	return o.state.State == OperationDone || o.state.State == OperationAbandoned
}

func (o *Operation) lastChange() time.Time {
	last := o.state.RequestedAt
	for _, s := range o.state.Steps {
		last = later(last, s.ChangedAt)
	}
	return last
}

func (o *Operation) record(kind string, at time.Time) {
	o.pending = append(o.pending, Event{Type: kind, At: at.UTC(), TenantID: o.state.TenantID, SubjectID: string(o.state.OperationID),
		ConsolidationID: o.state.ConsolidationID})
}

// Stamp records when FUL entered the record and the steps changed since it was loaded (T1).
func (o *Operation) Stamp(entered time.Time) {
	entered = entered.UTC()
	if o.state.EnteredAt.IsZero() {
		o.state.EnteredAt = entered
	}
	for i := range o.changed {
		if o.state.Steps[i].EnteredAt.IsZero() {
			o.state.Steps[i].EnteredAt = entered
		}
	}
	if o.state.State == OperationAbandoned && o.state.AbandonEntered.IsZero() {
		o.state.AbandonEntered = entered
	}
}

// RestoreOperation rebuilds a stored operation.
func RestoreOperation(st OperationRecord) (*Operation, error) {
	if st.TenantID == "" || !identifier(string(st.OperationID)) || !st.Kind.valid() || len(st.Steps) == 0 {
		return nil, fmt.Errorf("%w: stored operation %s", ErrInvalidOperation, st.OperationID)
	}
	st.Shipments, st.Steps = slices.Clone(st.Shipments), slices.Clone(st.Steps)
	return &Operation{state: st, changed: map[int]bool{}}, nil
}

func (o *Operation) State() OperationRecord {
	st := o.state
	st.Shipments, st.Steps = slices.Clone(st.Shipments), slices.Clone(st.Steps)
	return st
}

func (o *Operation) ID() OperationID { return o.state.OperationID }

// Acknowledge forgets the events and the changed steps once they are written.
func (o *Operation) Acknowledge()     { o.pending, o.changed = nil, map[int]bool{} }
func (o *Operation) Pending() []Event { return append([]Event(nil), o.pending...) }

// ChangedSteps are the steps changed since the record was loaded, in step order.
func (o *Operation) ChangedSteps() []OperationStep {
	var out []OperationStep
	for _, i := range slices.Sorted(maps.Keys(o.changed)) {
		out = append(out, o.state.Steps[i])
	}
	return out
}
