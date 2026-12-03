package domain

import (
	"fmt"
	"time"
)

// StartKind says how a membership entry started.
type StartKind string

const (
	StartAttached    StartKind = "ATTACHED"
	StartTransferred StartKind = "TRANSFERRED" // from another consolidation
	StartRefreshed   StartKind = "REFRESHED"   // a changed FUL plan, in the same consolidation
)

// EndKind says how a membership entry ended.
type EndKind string

const (
	EndDetached          EndKind = "DETACHED"
	EndTransferred       EndKind = "TRANSFERRED"
	EndRefreshed         EndKind = "REFRESHED"
	EndShipmentCancelled EndKind = "SHIPMENT_CANCELLED"
)

// Reason is why a house was detached or transferred (MembershipReason).
type Reason string

const (
	ReasonRollover             Reason = "ROLLOVER"
	ReasonFlightOrVesselChange Reason = "FLIGHT_OR_VESSEL_CHANGE"
	ReasonCarrierChange        Reason = "CARRIER_CHANGE"
	ReasonShutOut              Reason = "SHUT_OUT"
	ReasonSpaceShortage        Reason = "SPACE_SHORTAGE"
	ReasonCustomerRequest      Reason = "CUSTOMER_REQUEST"
	ReasonWrongConsol          Reason = "WRONG_CONSOL"
	ReasonShipmentCancelled    Reason = "SHIPMENT_CANCELLED"
	ReasonOther                Reason = "OTHER"
)

// check validates a reason an operator gives; SHIPMENT_CANCELLED is PHY's own, and OTHER needs a text.
func (r Reason) check(text string) error {
	switch r {
	case ReasonRollover, ReasonFlightOrVesselChange, ReasonCarrierChange, ReasonShutOut, ReasonSpaceShortage, ReasonCustomerRequest,
		ReasonWrongConsol, ReasonOther:
	default:
		return fmt.Errorf("%w: %q", ErrInvalidReason, r)
	}
	if (r == ReasonOther && blank(text)) || !optionalText(text) {
		return fmt.Errorf("%w: OTHER needs a text of at most %d characters", ErrInvalidReason, maxText)
	}
	return nil
}

func optionalText(s string) bool { return s == "" || text(s) }

// Entry is one entry of a house's membership ledger: the consolidation, the FUL revision and plan version
// PHY verified and the scope and parts it froze from them, who attached it and when. Only its end is written
// later, once. A transfer or refresh ends one entry and starts another linked to it, so the original
// consolidation stays visible (I-06).
type Entry struct {
	No              int
	ConsolidationID ConsolidationID
	Start           StartKind
	Predecessor     int // the entry a transfer or refresh continues; 0 for ATTACHED
	FULRevision     int64
	PlanVersion     int
	Scope           CargoScope
	Parts           []Part
	By              string
	At              time.Time
	EnteredAt       time.Time
	End             EndKind // empty while live
	Reason          Reason  // DETACHED, TRANSFERRED and SHIPMENT_CANCELLED
	ReasonText      string
	EndedBy         string
	EndedAt         time.Time
	EndEnteredAt    time.Time
	Successor       int // TRANSFERRED and REFRESHED
	// ReworkExecutionID and ReworkNo name the rework of a sealed container in which the house was unloaded, when the
	// entry ended in a CLOSED consolidation as DETACHED or TRANSFERRED (V2.86); empty and 0 otherwise.
	ReworkExecutionID LoadExecutionID
	ReworkNo          int
}

// ReworkRef is the rework of a sealed container in which a house was unloaded whole: the execution, the rework's number
// and the business time of the house's latest reversal in it. A house that was unloaded in a rework of the
// consolidation may leave it though it is CLOSED; a house that was never loaded has no such rework, and leaves a CLOSED
// sea consolidation with no link since V2.87.
type ReworkRef struct {
	ExecutionID LoadExecutionID
	No          int
	UnloadedAt  time.Time
}

// Live reports whether the entry has not ended.
func (e Entry) Live() bool { return e.End == "" }

// Confirm checks, before a consolidation closes, that FUL still reports the house as PHY verified it (rule
// T3): PLANNED at the frozen plan version, and allocated to this consolidation in FUL. FUL's revision moves
// when FUL records the attachment itself, so the plan version is compared, not the revision.
func (e Entry) Confirm(i LoadIntent) error {
	if i.Status != IntentPlanned || i.PlanVersion != e.PlanVersion {
		return fmt.Errorf("%w: %s is %s at plan version %d, verified at %d", ErrMemberStale, i.ShipmentID, i.Status, i.PlanVersion, e.PlanVersion)
	}
	if i.ConsolidationID != e.ConsolidationID {
		return fmt.Errorf("%w: %s", ErrMemberNotAllocated, i.ShipmentID)
	}
	return nil
}

// MembershipState is a stored membership ledger, for persistence.
type MembershipState struct {
	TenantID   TenantID
	ShipmentID ShipmentID
	Stage      string
	Entries    []Entry
}

// Membership is the aggregate root of one shipment's membership on one carriage stage (UL
// PHY-ConsolMembership): at most one live entry, so a shipment is never in two consolidations for its main
// carriage at once (I-02).
type Membership struct {
	state   MembershipState
	entries int   // entries already persisted
	ended   []int // persisted entries ended since, by index
	pending []Event
}

// NewMembership starts the empty ledger of a shipment that was never attached.
func NewMembership(tenant TenantID, shipment ShipmentID) (*Membership, error) {
	if !identifier(string(tenant)) || !identifier(string(shipment)) {
		return nil, ErrInvalidMembership
	}
	return &Membership{state: MembershipState{TenantID: tenant, ShipmentID: shipment, Stage: StageMain}}, nil
}

// Attach attaches the shipment, whole, to a consolidation that admits it. Cargo need not be received yet.
func (m *Membership) Attach(c *Consolidation, i LoadIntent, by string, at time.Time) error {
	if err := m.belongs(c, i.ShipmentID); err != nil {
		return err
	}
	if live, ok := m.Live(); ok {
		return fmt.Errorf("%w: %s", ErrAlreadyAttached, live.ConsolidationID)
	}
	if err := c.Admit(i); err != nil {
		return err
	}
	if err := m.changeable(c, by, at); err != nil {
		return err
	}
	no := m.add(c, i, StartAttached, 0, by, at)
	m.record(eventHouseAttached, at, c.ID(), no, "", "")
	return nil
}

// Detach takes the house out of a consolidation with a reason: an OPEN one, or a CLOSED sea one when the caller found
// no rework that unloaded the house (it is then a house with no live packs, shut out before stuffing or taken out by
// ordinary reversals; the caller has checked that nothing of the house is loaded). The entry records no rework.
func (m *Membership) Detach(c *Consolidation, reason Reason, text, by string, at time.Time) error {
	return m.detach(c, nil, time.Time{}, false, reason, text, by, at)
}

// DetachAfterReversals is Detach for a house of a CLOSED sea consolidation that no rework unloaded, when the caller has
// found the business time of the house's latest reversal in the consolidation (the zero time when it was never loaded):
// the leaving is not dated before it. The caller has checked that nothing of the house is loaded.
func (m *Membership) DetachAfterReversals(c *Consolidation, lastReversed time.Time, reason Reason, text, by string, at time.Time) error {
	return m.detach(c, nil, lastReversed, false, reason, text, by, at)
}

// DetachOffULDs is DetachAfterReversals for a house of a CLOSED air consolidation whose packs came off its ULDs,
// unloaded before a hand-over or taken back after it (V2.126; 验收标准 八.7): nothing of it is loaded any more, and the
// leaving is not dated before its latest reversal in the consolidation.
func (m *Membership) DetachOffULDs(c *Consolidation, lastReversed time.Time, reason Reason, text, by string, at time.Time) error {
	return m.detach(c, nil, lastReversed, true, reason, text, by, at)
}

// DetachAfterRework takes the house out of a CLOSED consolidation (or an OPEN one) with a reason, when it was unloaded
// whole in the rework of a sealed container of it; the entry that ends records the rework. Whether the container is
// still in rework or sealed again does not matter. The caller has checked that nothing of the house is loaded.
func (m *Membership) DetachAfterRework(c *Consolidation, rework ReworkRef, reason Reason, text, by string, at time.Time) error {
	return m.detach(c, &rework, time.Time{}, false, reason, text, by, at)
}

func (m *Membership) detach(c *Consolidation, rework *ReworkRef, lastReversed time.Time, offULDs bool, reason Reason, text, by string, at time.Time) error {
	i, err := m.liveIn(c)
	if err != nil {
		return err
	}
	link, err := leaving(c, rework, lastReversed, offULDs, at)
	if err != nil {
		return err
	}
	if err = reason.check(text); err != nil {
		return err
	}
	if err = m.changeable(c, by, at); err != nil {
		return err
	}
	m.end(i, EndDetached, reason, text, 0, by, at)
	m.linkRework(i, link)
	m.record(eventHouseDetached, at, c.ID(), m.state.Entries[i].No, "", reason)
	return nil
}

// leaving says whether a house may leave the consolidation and which rework the ended entry records. An OPEN
// consolidation lets it go and records none (a rework is only ever opened on a CLOSED consolidation). A CLOSED one lets
// it go with the rework that unloaded it, and the leaving is not dated before that rework's own unloading (its latest
// reversal in it; a later ordinary reversal of the house, in another container, is not looked at). With no rework a
// CLOSED consolidation of a sea kind lets it go too and records none (V2.87: the house was shut out before stuffing,
// or taken out by ordinary reversals only), and a CLOSED air consolidation does not (AIR's documents were not
// analysed for it, so a house of one stays frozen), but for a house whose packs came off its ULDs (offULDs; V2.126, 验收标准
// 八.7: unloaded before a hand-over or taken back after it). A leaving with no rework is not dated before the house's
// latest reversal in the consolidation, which the caller hands over (the zero time when the house was never loaded;
// V2.87). Every other state refuses.
func leaving(c *Consolidation, rework *ReworkRef, lastReversed time.Time, offULDs bool, at time.Time) (ReworkRef, error) {
	switch c.Current().State {
	case StateOpen:
		return ReworkRef{}, nil
	case StateClosed:
		if rework == nil {
			if k := c.state.Kind; k != KindSeaLCLOwn && k != KindSeaLCLCoload && !(k == KindAirConsol && offULDs) {
				return ReworkRef{}, ErrNotOpen
			}
			if at.IsZero() || at.Before(lastReversed) {
				return ReworkRef{}, ErrInvalidChange
			}
			return ReworkRef{}, nil
		}
		if !identifier(string(rework.ExecutionID)) || rework.No < 1 || at.IsZero() || at.Before(rework.UnloadedAt) {
			return ReworkRef{}, ErrInvalidChange
		}
		return *rework, nil
	}
	return ReworkRef{}, ErrNotOpen
}

// RefreshAfterOffload takes FUL's changed plan of a house of a CLOSED consolidation into its membership once the
// forwarder took pieces of it back from the carrier after the tender (stage 4, V2.112): the airline offloaded them and
// the forwarder re-plans them on another master, as a shipment of their own (F1), while the house keeps what flew. The
// plan keeps the house as it was (planned, the consolidation's mode, route and legal entity) at a newer version, for
// exactly the packs still loaded in the consolidation, fewer than the entry planned; takenBack is the house's packs taken
// back from the carrier (OFFLOADED_BY_FORWARDER) after the tender of one of the consolidation's load executions was
// closed, and, since V2.126 (验收标准 八.7), its packs that came off the consolidation's ULDs (unloaded before a hand-over
// or taken back after it). The window is not checked: the house was tendered already, or the consolidation closed
// for its ULDs to be built. An air consolidation only. The live entry ends as REFRESHED and a new one freezes the plan.
//
// Since V2.126 takenBack is the packs taken back from the consolidation's tenders (stage 4's rule), and offULDs the
// house's packs off its ULDs and not loaded again (unloaded or taken back; the review of V2.126, H1): with none taken
// back from a tender, they cover every pack the house no longer keeps since its stay in the consolidation began (the
// verification of that review, R1: StayPacks, so that a refresh does not use them twice).
func (m *Membership) RefreshAfterOffload(c *Consolidation, intent LoadIntent, loaded, takenBack, offULDs int64, by string, at time.Time) error {
	if c.Current().State != StateClosed {
		return fmt.Errorf("%w: a house of an open consolidation is refreshed as FUL plans it", ErrInvalidTransition)
	}
	if c.state.Kind != KindAirConsol { // the owner's decision is for air; a sea co-load's documents were not analysed for it
		return fmt.Errorf("%w: a house of a closed %s consolidation is not refreshed after a take-back", ErrInvalidTransition, c.state.Kind)
	}
	i, err := m.liveIn(c)
	if err != nil {
		return err
	}
	current, entry := c.Current(), m.state.Entries[i]
	switch {
	case intent.ShipmentID != m.state.ShipmentID || !intent.complete():
		return ErrInvalidIntent
	case intent.Status != IntentPlanned:
		return fmt.Errorf("%w: %s is %s", ErrIntentNotPlanned, intent.ShipmentID, intent.Status)
	case intent.Mode != c.state.Mode:
		return fmt.Errorf("%w: %s is %s, the consolidation %s", ErrModeMismatch, intent.ShipmentID, intent.Mode, c.state.Mode)
	case !intent.Route.sameLocations(current.Route):
		return fmt.Errorf("%w: %s", ErrRouteMismatch, intent.ShipmentID)
	case intent.LegalEntityID != c.state.OperatingLegalEntityID:
		return ErrOtherLegalEntity
	case intent.PlanVersion <= entry.PlanVersion:
		return ErrNothingToRefresh
	case takenBack < 1 && (offULDs < 1 || offULDs < m.StayPacks(c)-loaded):
		return fmt.Errorf("%w: %s: %d packs left since it joined the consolidation, %d came off its ULDs and were not loaded again", ErrNotTakenBack,
			intent.ShipmentID, m.StayPacks(c)-loaded, offULDs)
	case loaded < 1 || intent.Scope.Packs != loaded || loaded >= entry.Scope.Packs:
		return fmt.Errorf("%w: FUL plans %d packs of %s, %d are still loaded and the entry planned %d; the plan keeps exactly what is loaded",
			ErrConservation, intent.Scope.Packs, intent.ShipmentID, loaded, entry.Scope.Packs)
	}
	if err = m.changeable(c, by, at); err != nil {
		return err
	}
	previous := entry.No
	m.end(i, EndRefreshed, "", "", previous+1, by, at)
	no := m.add(c, intent, StartRefreshed, previous, by, at)
	m.record(eventHouseIntentRefreshed, at, c.ID(), no, "", "")
	return nil
}

// StayPacks is the packs the house's stay in consolidation c began with: of its live entry there, or the entry that
// entry refreshes, back to the one that did not start as a refresh (V2.126's verification, R1). 0 when it is not in c.
func (m *Membership) StayPacks(c *Consolidation) int64 {
	i, err := m.liveIn(c)
	if err != nil {
		return 0
	}
	e := m.state.Entries[i]
	for e.Start == StartRefreshed && e.Predecessor >= 1 && e.Predecessor <= len(m.state.Entries) {
		p := m.state.Entries[e.Predecessor-1]
		if p.ConsolidationID != e.ConsolidationID {
			break
		}
		e = p
	}
	return e.Scope.Packs
}

// Transfer moves the house from one OPEN consolidation to another of the same mode that admits it, in one
// step: the live entry ends as TRANSFERRED and the new entry continues it.
func (m *Membership) Transfer(from, to *Consolidation, intent LoadIntent, reason Reason, text, by string, at time.Time) error {
	return m.transfer(from, to, intent, nil, time.Time{}, false, reason, text, by, at)
}

// TransferAfterRework is Transfer for a house that was unloaded whole in the rework of a sealed container of a CLOSED
// consolidation (see DetachAfterRework); the target must be OPEN and admit the house, as for any transfer.
func (m *Membership) TransferAfterRework(from, to *Consolidation, intent LoadIntent, rework ReworkRef, reason Reason, text, by string, at time.Time) error {
	return m.transfer(from, to, intent, &rework, time.Time{}, false, reason, text, by, at)
}

// TransferAfterReversals is Transfer for a house leaving a CLOSED sea consolidation that no rework unloaded (see
// DetachAfterReversals).
func (m *Membership) TransferAfterReversals(from, to *Consolidation, intent LoadIntent, lastReversed time.Time, reason Reason, text, by string, at time.Time) error {
	return m.transfer(from, to, intent, nil, lastReversed, false, reason, text, by, at)
}

// TransferOffULDs is TransferAfterReversals for a house of a CLOSED air consolidation whose packs came off its ULDs (see
// DetachOffULDs; V2.126).
func (m *Membership) TransferOffULDs(from, to *Consolidation, intent LoadIntent, lastReversed time.Time, reason Reason, text, by string, at time.Time) error {
	return m.transfer(from, to, intent, nil, lastReversed, true, reason, text, by, at)
}

func (m *Membership) transfer(from, to *Consolidation, intent LoadIntent, rework *ReworkRef, lastReversed time.Time, offULDs bool, reason Reason, text, by string,
	at time.Time) error {
	i, err := m.liveIn(from)
	if err != nil {
		return err
	}
	if err = m.belongs(to, intent.ShipmentID); err != nil {
		return err
	}
	if from.ID() == to.ID() {
		return ErrSameConsolidation
	}
	link, err := leaving(from, rework, lastReversed, offULDs, at)
	if err != nil {
		return err
	}
	if from.Mode() != to.Mode() {
		return fmt.Errorf("%w: %s is %s, %s is %s", ErrModeMismatch, from.ID(), from.Mode(), to.ID(), to.Mode())
	}
	if err = reason.check(text); err != nil {
		return err
	}
	if err = to.Admit(intent); err != nil {
		return err
	}
	if err = m.changeable(to, by, at); err != nil {
		return err
	}
	previous := m.state.Entries[i].No
	m.end(i, EndTransferred, reason, text, previous+1, by, at)
	m.linkRework(i, link)
	no := m.add(to, intent, StartTransferred, previous, by, at)
	m.record(eventHouseTransferred, at, to.ID(), no, from.ID(), reason)
	return nil
}

// Refresh takes a changed FUL plan into the membership: the consolidation must still admit the shipment at
// its new plan version, and a new entry freezes it. Conservation against received and loaded cargo is
// checked once cargo lots exist.
func (m *Membership) Refresh(c *Consolidation, intent LoadIntent, by string, at time.Time) error {
	i, err := m.liveIn(c)
	if err != nil {
		return err
	}
	if intent.ShipmentID != m.state.ShipmentID {
		return ErrInvalidIntent
	}
	if intent.PlanVersion == m.state.Entries[i].PlanVersion {
		return ErrNothingToRefresh
	}
	if err = c.Admit(intent); err != nil {
		return err
	}
	if err = m.changeable(c, by, at); err != nil {
		return err
	}
	previous := m.state.Entries[i].No
	m.end(i, EndRefreshed, "", "", previous+1, by, at)
	no := m.add(c, intent, StartRefreshed, previous, by, at)
	m.record(eventHouseIntentRefreshed, at, c.ID(), no, "", "")
	return nil
}

// EndForCancelledShipment ends the membership of a shipment FUL reports CANCELLED, in an OPEN or CLOSED
// consolidation.
func (m *Membership) EndForCancelledShipment(c *Consolidation, intent LoadIntent, by string, at time.Time) error {
	i, err := m.liveIn(c)
	if err != nil {
		return err
	}
	if intent.ShipmentID != m.state.ShipmentID || intent.Status != IntentCancelled {
		return ErrShipmentNotCancelled
	}
	if s := c.Current().State; s != StateOpen && s != StateClosed {
		return ErrInvalidTransition
	}
	if err = m.changeable(c, by, at); err != nil {
		return err
	}
	m.end(i, EndShipmentCancelled, ReasonShipmentCancelled, "", 0, by, at)
	m.record(eventHouseDetached, at, c.ID(), m.state.Entries[i].No, "", ReasonShipmentCancelled)
	return nil
}

// belongs checks that a consolidation and a shipment belong to this ledger's tenant and shipment.
func (m *Membership) belongs(c *Consolidation, shipment ShipmentID) error {
	if c == nil || c.Tenant() != m.state.TenantID || shipment != m.state.ShipmentID {
		return ErrInvalidMembership
	}
	return nil
}

// liveIn returns the index of the live entry, which must be in c.
func (m *Membership) liveIn(c *Consolidation) (int, error) {
	if err := m.belongs(c, m.state.ShipmentID); err != nil {
		return -1, err
	}
	for i, e := range m.state.Entries {
		if e.Live() {
			if e.ConsolidationID != c.ID() {
				break
			}
			return i, nil
		}
	}
	return -1, fmt.Errorf("%w: %s in %s", ErrNotAttached, m.state.ShipmentID, c.ID())
}

// changeable checks who changes the ledger and that the business time is not before anything recorded in it,
// nor before the consolidation was created.
func (m *Membership) changeable(c *Consolidation, by string, at time.Time) error {
	if blank(by) || at.IsZero() || at.Before(m.lastChange()) || at.Before(c.state.Versions[0].At) {
		return ErrInvalidChange
	}
	return nil
}

func (m *Membership) lastChange() time.Time {
	var last time.Time
	for _, e := range m.state.Entries {
		last = later(later(last, e.At), e.EndedAt)
	}
	return last
}

func (m *Membership) add(c *Consolidation, i LoadIntent, start StartKind, predecessor int, by string, at time.Time) int {
	no := len(m.state.Entries) + 1
	m.state.Entries = append(m.state.Entries, Entry{No: no, ConsolidationID: c.ID(), Start: start, Predecessor: predecessor,
		FULRevision: i.Revision, PlanVersion: i.PlanVersion, Scope: i.Scope, Parts: append([]Part(nil), i.Parts...), By: by, At: at.UTC()})
	return no
}

func (m *Membership) end(i int, kind EndKind, reason Reason, text string, successor int, by string, at time.Time) {
	e := &m.state.Entries[i]
	e.End, e.Reason, e.ReasonText, e.Successor, e.EndedBy, e.EndedAt = kind, reason, text, successor, by, at.UTC()
	if i < m.entries {
		m.ended = append(m.ended, i)
	}
}

// linkRework records on the entry just ended the rework that unloaded its house; no rework records nothing.
func (m *Membership) linkRework(i int, rework ReworkRef) {
	e := &m.state.Entries[i]
	e.ReworkExecutionID, e.ReworkNo = rework.ExecutionID, rework.No
}

func (m *Membership) record(kind string, at time.Time, consolidation ConsolidationID, entry int, from ConsolidationID, reason Reason) {
	m.pending = append(m.pending, Event{Type: kind, At: at.UTC(), TenantID: m.state.TenantID, SubjectID: string(m.state.ShipmentID),
		ConsolidationID: consolidation, ShipmentID: m.state.ShipmentID, EntryNo: entry, FromConsolidationID: from, Reason: string(reason)})
}

// Live returns the live entry.
func (m *Membership) Live() (Entry, bool) {
	for _, e := range m.state.Entries {
		if e.Live() {
			return e, true
		}
	}
	return Entry{}, false
}

// Stamp records when PHY entered the entries and ends written since the ledger was loaded (T1).
func (m *Membership) Stamp(entered time.Time) {
	for i := range m.state.Entries {
		e := &m.state.Entries[i]
		if e.EnteredAt.IsZero() {
			e.EnteredAt = entered.UTC()
		}
		if !e.Live() && e.EndEnteredAt.IsZero() {
			e.EndEnteredAt = entered.UTC()
		}
	}
}

// RestoreMembership rebuilds a stored ledger without emitting events.
func RestoreMembership(st MembershipState) (*Membership, error) {
	st.Entries = append([]Entry(nil), st.Entries...)
	m := &Membership{state: st, entries: len(st.Entries)}
	if !identifier(string(st.TenantID)) || !identifier(string(st.ShipmentID)) || st.Stage != StageMain || len(st.Entries) == 0 {
		return nil, ErrInvalidMembership
	}
	live := 0
	for i, e := range st.Entries {
		if !e.valid(i, st.Entries) {
			return nil, fmt.Errorf("%w: entry %d", ErrInvalidMembership, i+1)
		}
		if e.Live() {
			live++
		}
	}
	if live > 1 {
		return nil, fmt.Errorf("%w: %d live entries", ErrInvalidMembership, live)
	}
	return m, nil
}

func (e Entry) noRework() bool { return e.ReworkExecutionID == "" && e.ReworkNo == 0 }

func (e Entry) valid(i int, all []Entry) bool {
	if e.No != i+1 || !identifier(string(e.ConsolidationID)) || e.FULRevision < 1 || e.PlanVersion < 1 || !e.Scope.valid() ||
		len(e.Parts) == 0 || blank(e.By) || e.At.IsZero() || (i > 0 && e.At.Before(all[i-1].At)) {
		return false
	}
	for _, p := range e.Parts {
		if !p.valid(e.Scope) {
			return false
		}
	}
	switch e.Start {
	case StartAttached:
		if e.Predecessor != 0 {
			return false
		}
	case StartTransferred, StartRefreshed:
		if e.Predecessor < 1 || e.Predecessor > i {
			return false
		}
		p := all[e.Predecessor-1]
		if p.Successor != e.No || string(p.End) != string(e.Start) || (p.ConsolidationID == e.ConsolidationID) != (e.Start == StartRefreshed) {
			return false
		}
	default:
		return false
	}
	if e.Live() {
		return e.Reason == "" && e.ReasonText == "" && e.EndedBy == "" && e.EndedAt.IsZero() && e.Successor == 0 && e.noRework()
	}
	if blank(e.EndedBy) || e.EndedAt.Before(e.At) {
		return false
	}
	// Only a detach or a transfer names a rework, and a name is an execution and a number together.
	if (e.End != EndDetached && e.End != EndTransferred && !e.noRework()) || (e.ReworkExecutionID == "") != (e.ReworkNo == 0) || e.ReworkNo < 0 ||
		(e.ReworkExecutionID != "" && !identifier(string(e.ReworkExecutionID))) {
		return false
	}
	switch e.End {
	case EndDetached:
		return e.Reason.check(e.ReasonText) == nil && e.Successor == 0
	case EndTransferred:
		return e.Reason.check(e.ReasonText) == nil && e.Successor == e.No+1
	case EndRefreshed:
		return e.Reason == "" && e.ReasonText == "" && e.Successor == e.No+1
	case EndShipmentCancelled:
		return e.Reason == ReasonShipmentCancelled && e.ReasonText == "" && e.Successor == 0
	}
	return false
}

// State returns a copy of the ledger for persistence and read models.
func (m *Membership) State() MembershipState {
	st := m.state
	st.Entries = append([]Entry(nil), st.Entries...)
	return st
}

func (m *Membership) ShipmentID() ShipmentID { return m.state.ShipmentID }
func (m *Membership) Pending() []Event       { return append([]Event(nil), m.pending...) }

// AddedEntries returns the entries written since the ledger was created or restored; EndedEntries the stored
// entries ended since, by number. Both for persistence.
func (m *Membership) AddedEntries() []Entry {
	return append([]Entry(nil), m.state.Entries[m.entries:]...)
}

func (m *Membership) EndedEntries() map[int]Entry {
	ended := map[int]Entry{}
	for _, i := range m.ended {
		ended[i+1] = m.state.Entries[i]
	}
	return ended
}

// Acknowledge is permitted only after the transaction holding the ledger and its Outbox events commits.
func (m *Membership) Acknowledge() {
	m.pending, m.ended = nil, nil
	m.entries = len(m.state.Entries)
}

// Leavable checks that a house leaving its consolidation (detached, transferred, its shipment cancelled) has
// nothing loaded there: loaded is its live loaded packs in the consolidation.
func Leavable(loaded int64) error {
	if loaded > 0 {
		return fmt.Errorf("%w: %d packs", ErrLiveLoadLines, loaded)
	}
	return nil
}

// Replannable checks that FUL's new plan of a house keeps at least the packs loaded of it in its consolidation.
func Replannable(i LoadIntent, loaded int64) error {
	if loaded > i.Scope.Packs {
		return fmt.Errorf("%w: FUL plans %d packs of %s, %d are loaded; unload first", ErrConservation, i.Scope.Packs, i.ShipmentID, loaded)
	}
	return nil
}
