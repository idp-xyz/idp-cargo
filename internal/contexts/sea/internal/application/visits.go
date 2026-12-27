package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bentorepo "go.idp.xyz/idp-bento-go/repository"
	sea "go.idp.xyz/idp-cargo/internal/contexts/sea/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// SignatoryAccess is one logged read of a VGM signatory's name. It holds no name.
type SignatoryAccess struct {
	AccessID   string
	ActorID    string
	Purpose    string
	RecordedAt time.Time
}

var (
	ErrContainerInUse     = errors.New("sea application: SEA_CONTAINER_IN_USE: the container has a live visit in the tenant")
	ErrUnitHasContainer   = errors.New("sea application: SEA_UNIT_HAS_CONTAINER: the movement's load unit has a container assigned")
	ErrContainersAssigned = errors.New("sea application: SEA_CONTAINERS_ASSIGNED: the movement has containers assigned; release them first")
)

// VisitStore loads and writes container visits; Load locks the visit row.
type VisitStore interface {
	Load(context.Context, sea.TenantID, sea.VisitID) (*sea.Visit, int64, error)
	Read(context.Context, sea.TenantID, sea.VisitID) (*sea.Visit, int64, error)
	Insert(context.Context, *sea.Visit) (int64, error)
	Save(context.Context, *sea.Visit, int64) (int64, error)
	// OfMovement lists a movement's visits in the order they were assigned.
	OfMovement(context.Context, sea.TenantID, sea.MovementID) ([]sea.VisitID, error)
	// LiveByNumber finds the live visit of a container number.
	LiveByNumber(ctx context.Context, tenant sea.TenantID, number string) (sea.VisitID, bool, error)
	// LiveByUnit finds the live visit assigned to a load unit of a movement.
	LiveByUnit(ctx context.Context, tenant sea.TenantID, movement sea.MovementID, unit int) (sea.VisitID, bool, error)
	// LogSignatoryRead logs a read of an assertion's signatory and answers the log entry's id. ok is false when the
	// assertion is unknown, and then nothing is logged.
	LogSignatoryRead(ctx context.Context, id sea.VisitID, version int, actor, purpose string) (access string, ok bool, err error)
	// Signatory reads the name against a log entry that an earlier transaction committed. ok is false when the entry
	// is not one: unknown, written by this transaction, or older than the database allows.
	Signatory(ctx context.Context, access string) (name string, ok bool, err error)
	// SignatoryAccess lists the logged reads of one assertion, newest first.
	SignatoryAccess(ctx context.Context, tenant sea.TenantID, id sea.VisitID, version int) ([]SignatoryAccess, error)
}

// AssignContainer assigns a container to a load unit of a movement. It locks the movement, as a cancellation does:
// a container is never assigned to a movement that is being cancelled, and a movement with containers is not
// cancelled (VisitsHeld). The movement itself does not change.
func (d Deps) AssignContainer(ctx context.Context, c Command, movement sea.MovementID, unit int, number, sizeType string, plate sea.Plate) (Receipt, error) {
	if d.Visits == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.write(ctx, c, hash, "ContainerVisit", func(txCtx context.Context) (Receipt, []aggregate, error) {
		m, _, err := d.Movements.Load(txCtx, c.Scope.TenantID, movement)
		if err != nil {
			return Receipt{}, nil, err
		}
		// Looked up rather than inserted and caught: a unique violation aborts the transaction, and with it any
		// receipt. The indexes remain the backstop when two commands pass this look at once.
		if id, found, err := d.Visits.LiveByNumber(txCtx, c.Scope.TenantID, number); err != nil {
			return Receipt{}, nil, err
		} else if found {
			return Receipt{}, nil, fmt.Errorf("%w: %s on %s", ErrContainerInUse, number, id)
		}
		if id, found, err := d.Visits.LiveByUnit(txCtx, c.Scope.TenantID, movement, unit); err != nil {
			return Receipt{}, nil, err
		} else if found {
			return Receipt{}, nil, fmt.Errorf("%w: unit %d on %s", ErrUnitHasContainer, unit, id)
		}
		v, err := sea.AssignContainer(sea.VisitID(c.Subject), m, unit, number, sizeType, plate, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		v.Stamp(entered)
		revision, err := d.Visits.Insert(txCtx, v)
		return Receipt{SubjectID: c.Subject, NewRevision: revision}, []aggregate{v}, err
	})
}

// ChangeVisit runs a command on a stored visit locked at the expected revision. apply may read the visit's
// movement in the transaction (Movement). A gate-in, another container fact or the carrier's acceptance of a VGM
// is recorded while the movement is FINAL and leaves it FINAL, as is a correction of the container's plate its VGM fits.
// A new seal, a new VGM assertion, the carrier's rejection, a corrected plate the submitted VGM of a container not on
// board does not fit (V2.198),
// or a loading that changes the on-board date the published facts state returns a FINAL movement to
// OPEN in the same transaction: each changes what the published facts say, or that they may be published. Stuffing, a release and anything else
// are still refused while the movement is FINAL.
func (d Deps) ChangeVisit(ctx context.Context, c Command, apply func(context.Context, *sea.Visit) (seal int, err error)) (Receipt, error) {
	return d.ChangeVisitReading(ctx, c, nil, apply)
}

// ChangeVisitReading is ChangeVisit with a read that asks FUL first, outside SEA's transaction, with the visit and its
// movement as they stood (as Change does for a movement): a command that finds the visit's revision moved meanwhile
// is a conflict.
func (d Deps) ChangeVisitReading(ctx context.Context, c Command, read func(context.Context, *sea.Visit, *sea.Movement) error,
	apply func(context.Context, *sea.Visit) (seal int, err error)) (Receipt, error) {
	if d.Visits == nil || d.Movements == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	if read != nil {
		var current *sea.Visit
		var movement *sea.Movement
		if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
			v, revision, err := d.Visits.Read(txCtx, c.Scope.TenantID, sea.VisitID(c.Subject))
			if err != nil {
				return err
			}
			if revision != c.ExpectedRevision {
				return sea.ErrConflict
			}
			current = v
			movement, _, err = d.Movements.Read(txCtx, v.State().TenantID, v.State().MovementID)
			return err
		}); err != nil {
			return d.committedMeanwhile(ctx, c, hash, err)
		}
		if err = read(ctx, current, movement); err != nil {
			return d.committedMeanwhile(ctx, c, hash, err)
		}
	}
	return d.write(ctx, c, hash, "ContainerVisit", func(txCtx context.Context) (Receipt, []aggregate, error) {
		v, revision, err := d.Visits.Load(txCtx, c.Scope.TenantID, sea.VisitID(c.Subject))
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, sea.ErrConflict
		}
		mv, mvRevision, err := d.Movements.Load(txCtx, v.State().TenantID, v.State().MovementID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if mv.State().State == sea.StateCancelled {
			return Receipt{}, nil, sea.ErrInvalidTransition
		}
		seal, err := apply(txCtx, v)
		if err != nil {
			return Receipt{}, nil, err
		}
		eventNo := v.RepeatedEvent()
		if added := v.AddedEvents(); len(added) > 0 {
			eventNo = added[len(added)-1].No
		}
		// The same source reference again changes nothing: no new revision and no event.
		if len(v.Pending()) == 0 {
			return Receipt{SubjectID: c.Subject, NewRevision: revision, EventNo: eventNo}, nil, nil
		}
		plateRefuses, err := d.plateRefusesVGM(txCtx, v, mv)
		if err != nil {
			return Receipt{}, nil, err
		}
		switch {
		case len(v.AddedSeals()) > 0 || len(v.AddedAssertions()) > 0 || v.RejectedResponse() || plateRefuses:
			err = mv.Supersede(c.Scope.ActorID, c.OccurredAt)
		case mv.State().State == sea.StateFinal && len(v.AddedEvents()) == 0 && v.RespondedAssertion() == 0 && len(v.AddedPlateCorrections()) == 0:
			err = sea.ErrInvalidTransition
		default:
			for _, e := range v.AddedEvents() {
				if e.Kind == sea.EventLoaded && err == nil {
					err = mv.ContainerLoadedOnBoard(v.State().Number, e.OccurredAt, c.Scope.ActorID, c.OccurredAt)
				}
			}
		}
		if err != nil {
			return Receipt{}, nil, err
		}
		aggs := make([]aggregate, 0, 2)
		if len(mv.Pending()) > 0 {
			mv.Stamp(entered)
			if _, err = d.Movements.Save(txCtx, mv, mvRevision); err != nil {
				return Receipt{}, nil, err
			}
			aggs = append(aggs, mv)
		}
		v.Stamp(entered)
		if revision, err = d.Visits.Save(txCtx, v, revision); err != nil {
			return Receipt{}, nil, err
		}
		assertion := v.RespondedAssertion()
		if added := v.AddedAssertions(); len(added) > 0 {
			assertion = added[len(added)-1].Version
		}
		release := 0
		if added := v.AddedReleases(); len(added) > 0 {
			release = added[len(added)-1].No
		}
		return Receipt{SubjectID: c.Subject, NewRevision: revision, SealNo: seal, AssertionNo: assertion, EventNo: eventNo, ReleaseNo: release}, append(aggs, v), nil
	})
}

// plateRefusesVGM asks the visit whether its corrected plate reopens the movement (Visit.PlateRefusesVGM), with the
// movement's live containers counted as they stand in the transaction.
func (d Deps) plateRefusesVGM(ctx context.Context, v *sea.Visit, mv *sea.Movement) (bool, error) {
	if len(v.AddedPlateCorrections()) == 0 {
		return false, nil
	}
	live, _, err := d.VisitsHeld(ctx, mv.State().TenantID, mv.ID())
	return err == nil && v.PlateRefusesVGM(mv, live == 1), err
}

// Movement reads a visit's movement in the command's transaction, without locking it: the houses' entries it reads
// are immutable.
func (d Deps) Movement(ctx context.Context, tenant sea.TenantID, id sea.MovementID) (*sea.Movement, error) {
	m, _, err := d.Movements.Read(ctx, tenant, id)
	return m, err
}

// VisitsHeld counts a movement's live container visits and states the latest business time recorded on any of its
// visits, in the transaction that holds the movement's lock: a movement is cancelled without containers, and not
// before the last of them was released.
func (d Deps) VisitsHeld(ctx context.Context, tenant sea.TenantID, movement sea.MovementID) (live int, last time.Time, err error) {
	if d.Visits == nil {
		return 0, time.Time{}, ErrMissingDependency
	}
	ids, err := d.Visits.OfMovement(ctx, tenant, movement)
	if err != nil {
		return 0, time.Time{}, err
	}
	for _, id := range ids {
		v, _, err := d.Visits.Read(ctx, tenant, id)
		if err != nil {
			return 0, time.Time{}, err
		}
		if v.Live() {
			live++
		}
		if t := v.LastChange(); t.After(last) {
			last = t
		}
	}
	return live, last, nil
}

// Visit reads a visit with its revision.
func (r Reads) Visit(ctx context.Context, tenant sea.TenantID, id sea.VisitID) (*sea.Visit, int64, error) {
	if tenant == "" || id == "" || r.Visits == nil {
		return nil, 0, ErrInvalidQuery
	}
	var v *sea.Visit
	var revision int64
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		v, revision, err = r.Visits.Read(txCtx, tenant, id)
		return err
	})
	return v, revision, err
}

// VisitRead is a visit as read, with its revision.
type VisitRead struct {
	Visit    *sea.Visit
	Revision int64
}

// VisitsOf reads a movement's visits in the order they were assigned, in one transaction. A movement SEA does not
// know has none.
func (r Reads) VisitsOf(ctx context.Context, tenant sea.TenantID, movement sea.MovementID) ([]VisitRead, error) {
	if tenant == "" || movement == "" || r.Visits == nil {
		return nil, ErrInvalidQuery
	}
	var out []VisitRead
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		out, err = r.visitsOf(txCtx, tenant, movement)
		return err
	})
	return out, err
}

func (r Reads) visitsOf(txCtx context.Context, tenant sea.TenantID, movement sea.MovementID) ([]VisitRead, error) {
	ids, err := r.Visits.OfMovement(txCtx, tenant, movement)
	if err != nil {
		return nil, err
	}
	var out []VisitRead
	for _, id := range ids {
		v, revision, err := r.Visits.Read(txCtx, tenant, id)
		if err != nil {
			return nil, err
		}
		out = append(out, VisitRead{Visit: v, Revision: revision})
	}
	return out, nil
}

// LiveVisitByNumber reads the live visit of a container number.
func (r Reads) LiveVisitByNumber(ctx context.Context, tenant sea.TenantID, number string) (*sea.Visit, int64, error) {
	if tenant == "" || !sea.ValidContainerNumber(number) || r.Visits == nil {
		return nil, 0, ErrInvalidQuery
	}
	var v *sea.Visit
	var revision int64
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		id, found, err := r.Visits.LiveByNumber(txCtx, tenant, number)
		if err != nil {
			return err
		}
		if !found {
			return bentorepo.ErrNotFound
		}
		v, revision, err = r.Visits.Read(txCtx, tenant, id)
		return err
	})
	return v, revision, err
}

// AssertVGM records a verified gross mass of a stuffed container. The signatory's name is stored apart from the
// assertion; the receipt names the assertion's version.
func (d Deps) AssertVGM(ctx context.Context, c Command, mass kernel.Quantity, method, party string, partyRevision int64, determined time.Time, lateReason, signatory string) (Receipt, error) {
	return d.ChangeVisit(ctx, c, func(txCtx context.Context, v *sea.Visit) (int, error) {
		m, err := d.Movement(txCtx, c.Scope.TenantID, v.State().MovementID)
		if err != nil {
			return 0, err
		}
		return 0, v.AssertVGM(m, mass, method, party, partyRevision, determined, lateReason, signatory, c.Scope.ActorID, c.OccurredAt)
	})
}

// CorrectContainerPlate puts right the container's tare and maximum gross mass, or records them, with a reason (V2.198).
func (d Deps) CorrectContainerPlate(ctx context.Context, c Command, plate sea.Plate, reason string) (Receipt, error) {
	return d.ChangeVisit(ctx, c, func(_ context.Context, v *sea.Visit) (int, error) {
		return 0, v.CorrectPlate(plate, reason, c.Scope.ActorID, c.OccurredAt)
	})
}

// RecordContainerEvent records a carrier or terminal fact. The receipt names the event. The same source reference
// with the same content returns the event already recorded and leaves the revision where it is.
func (d Deps) RecordContainerEvent(ctx context.Context, c Command, kind string, where kernel.LocationCode, occurred time.Time, source, reference string) (Receipt, error) {
	return d.ChangeVisit(ctx, c, func(_ context.Context, v *sea.Visit) (int, error) {
		_, _, err := v.RecordContainerEvent(kind, where, occurred, source, reference, c.Scope.ActorID, c.OccurredAt)
		return 0, err
	})
}

// RecordVgmResponse records the carrier's answer to the latest assertion. The receipt names that assertion.
func (d Deps) RecordVgmResponse(ctx context.Context, c Command, response, source string) (Receipt, error) {
	return d.ChangeVisit(ctx, c, func(_ context.Context, v *sea.Visit) (int, error) {
		return 0, v.RecordVgmResponse(response, source, c.Scope.ActorID, c.OccurredAt)
	})
}

// ReadVgmSignatory logs the read and then returns the authorised person's name. A purpose other than a customs
// audit, a legal claim or the person's own request is refused before anything is logged, as is an actor without the
// right. The log entry is committed in a transaction of its own before the name is read in a second one: the
// database returns the name only against a committed entry, so no read leaves the database without its log. When
// the second step fails the entry stays, a read logged that returned nothing.
func (d Deps) ReadVgmSignatory(ctx context.Context, c Command, version int, purpose string) (string, error) {
	if err := d.signatoryScope(ctx, c); err != nil {
		return "", err
	}
	if !kernel.AccessPurpose(purpose).ForRetainedData() {
		return "", fmt.Errorf("%w: a signatory is read for a customs audit, a legal claim or the person's own request", sea.ErrInvalidVGM)
	}
	var access, name string
	var found bool
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		access, found, err = d.Visits.LogSignatoryRead(txCtx, sea.VisitID(c.Subject), version, c.Scope.ActorID, purpose)
		return err
	})
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("%w: VGM assertion %d of %s", bentorepo.ErrNotFound, version, c.Subject)
	}
	err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		name, found, err = d.Visits.Signatory(txCtx, access)
		return err
	})
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("sea application: the logged read %s of VGM assertion %d of %s returned no name", access, version, c.Subject)
	}
	return name, nil
}

// VgmSignatoryAccess lists who read an assertion's signatory, and why. The list holds no name.
func (d Deps) VgmSignatoryAccess(ctx context.Context, c Command, version int) ([]SignatoryAccess, error) {
	if err := d.signatoryScope(ctx, c); err != nil {
		return nil, err
	}
	var out []SignatoryAccess
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		out, err = d.Visits.SignatoryAccess(txCtx, c.Scope.TenantID, sea.VisitID(c.Subject), version)
		return err
	})
	return out, err
}

func (d Deps) signatoryScope(ctx context.Context, c Command) error {
	if d.Tx == nil || d.Visits == nil || d.Auth == nil {
		return ErrMissingDependency
	}
	if c.Scope.TenantID == "" || strings.TrimSpace(c.Scope.ActorID) == "" || c.Subject == "" {
		return ErrUnauthenticated
	}
	if scoped, ok := d.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != string(c.Scope.TenantID) {
		return ErrUnauthorized
	}
	if err := d.Auth.RequireSeaAction(ctx, c.Scope, c.Action, c.Subject); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	return nil
}

// AcceptCarrierLoadingConflict releases the conflict between SEA's records and a carrier's loading report that the
// visit's pending item reports. It runs as any visit command: the command id, the visit, then the movement are locked
// (a finalize of the same movement waits for it or is waited for), and the movement's live containers are counted as
// they stand in the transaction. Nothing of the movement is written. It reads SEA's settings of the movement's legal
// entity (V2.100): under S1 SUPERVISOR_ONLY the actor needs the permission SuperviseCarrierConflicts as well, and the
// release records the settings version and the value of S1 it was decided under.
func (d Deps) AcceptCarrierLoadingConflict(ctx context.Context, c Command, reason string) (Receipt, error) {
	return d.ChangeVisit(ctx, c, func(txCtx context.Context, v *sea.Visit) (int, error) {
		st := v.State()
		mv, err := d.Movement(txCtx, st.TenantID, st.MovementID)
		if err != nil {
			return 0, err
		}
		ids, err := d.Visits.OfMovement(txCtx, st.TenantID, st.MovementID)
		if err != nil {
			return 0, err
		}
		live := 0
		for _, id := range ids {
			other, _, err := d.Visits.Read(txCtx, st.TenantID, id)
			if err != nil {
				return 0, err
			}
			if other.Live() {
				live++
			}
		}
		// the settings of the movement's legal entity are read last, so that the lock they take in shared mode is held
		// as briefly as the transaction allows; a settings command takes it first and no lock of a visit or a movement
		rules, err := d.DecisionSettings(txCtx, st.TenantID, mv.State().LegalEntityID)
		if err != nil {
			return 0, err
		}
		supervisor := false
		if rules.S1 == sea.S1SupervisorOnly {
			supervisor = d.Auth.RequireSeaAction(txCtx, c.Scope, ActionSuperviseCarrierConflicts, c.Subject) == nil
		}
		return 0, v.AcceptCarrierLoadingConflictUnder(mv, live, reason, c.Scope.ActorID, c.OccurredAt, rules, supervisor)
	})
}

// ActionSuperviseCarrierConflicts is the permission that the release of a carrier's contradiction needs besides
// AcceptCarrierLoadingConflict under S1 SUPERVISOR_ONLY (api.ActionSuperviseCarrierConflicts, which a test of the
// module holds equal to this). The subject is the visit.
const ActionSuperviseCarrierConflicts Action = "SuperviseCarrierConflicts"

// RollContainer moves a sealed container that is not loaded to another movement of its consolidation, with the houses
// loaded in it (since V2.105), in one transaction: the visit, the movement it leaves and the movement it joins are each
// locked at their stored revision (the visit at the command's expected one), the movements in the order of their ids.
// A house loaded in this container and another is refused, naming it: it would sail in two movements.
func (d Deps) RollContainer(ctx context.Context, c Command, to sea.MovementID, reason string) (Receipt, error) {
	if d.Visits == nil || d.Movements == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.write(ctx, c, hash, "ContainerVisit", func(txCtx context.Context) (Receipt, []aggregate, error) {
		v, revision, err := d.Visits.Load(txCtx, c.Scope.TenantID, sea.VisitID(c.Subject))
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, sea.ErrConflict
		}
		fromID := v.State().MovementID
		if fromID == to {
			return Receipt{}, nil, fmt.Errorf("%w: container %s is in movement %s already", sea.ErrInvalidChange, v.State().Number, to)
		}
		ids := []sea.MovementID{fromID, to}
		slices.Sort(ids)
		movements, revisions := map[sea.MovementID]*sea.Movement{}, map[sea.MovementID]int64{}
		for _, id := range ids {
			m, r, err := d.Movements.Load(txCtx, c.Scope.TenantID, id)
			if err != nil {
				return Receipt{}, nil, err
			}
			movements[id], revisions[id] = m, r
		}
		from, target := movements[fromID], movements[to]
		if id, found, err := d.Visits.LiveByUnit(txCtx, c.Scope.TenantID, to, v.State().LoadUnitNo); err != nil {
			return Receipt{}, nil, err
		} else if found {
			return Receipt{}, nil, fmt.Errorf("%w: unit %d on %s", ErrUnitHasContainer, v.State().LoadUnitNo, id)
		}
		houses, whole := from.HousesInStuffing(v.State().ExecutionID)
		if !whole {
			var split []string
			for _, e := range houses {
				if len(e.Facts.Stuffings) > 1 {
					split = append(split, e.ShipmentID)
				}
			}
			return Receipt{}, nil, fmt.Errorf("%w: %v are loaded in container %s and another, and cannot sail in two movements; unload them from one of the containers first (a rework), or roll the whole consolidation (LinkCarrierBooking)",
				sea.ErrInvalidChange, split, v.State().Number)
		}
		live, err := d.liveNumbers(txCtx, c.Scope.TenantID, fromID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if err := v.RollTo(from, target, len(live) == 1, reason, c.Scope.ActorID, c.OccurredAt); err != nil {
			return Receipt{}, nil, err
		}
		for _, e := range houses {
			if err := from.RollOut(e.ShipmentID, to, c.Scope.ActorID, c.OccurredAt); err != nil {
				return Receipt{}, nil, err
			}
			if err := target.RollIn(from, e, c.Scope.ActorID, c.OccurredAt); err != nil {
				return Receipt{}, nil, err
			}
		}
		for _, a := range []interface{ Stamp(time.Time) }{v, from, target} {
			a.Stamp(entered)
		}
		// the movement left first, so that a house's entry ends there before it starts in the other (one live entry per
		// shipment), then the movement joined, then the visit with its roll
		if _, err := d.Movements.Save(txCtx, from, revisions[fromID]); err != nil {
			return Receipt{}, nil, err
		}
		if _, err := d.Movements.Save(txCtx, target, revisions[to]); err != nil {
			return Receipt{}, nil, err
		}
		newRevision, err := d.Visits.Save(txCtx, v, revision)
		return Receipt{SubjectID: c.Subject, NewRevision: newRevision}, []aggregate{v, from, target}, err
	})
}
