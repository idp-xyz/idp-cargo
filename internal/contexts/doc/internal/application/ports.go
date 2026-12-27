// Package application runs DOC's use cases. Business rules stay in domain; this package orders the steps: replay
// check, authorization, questions to AIR, COM, ORG and FIN outside any DOC transaction (rule T3), and one
// transaction for the document or authority, its Outbox events and the command receipt (rule T2).
package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	doc "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	ErrUnauthenticated     = errors.New("doc application: unauthenticated")
	ErrUnauthorized        = errors.New("doc application: unauthorized")
	ErrIdempotencyConflict = errors.New("doc application: command id reused with a different payload")
	ErrMissingDependency   = errors.New("doc application: required dependency missing")
	ErrInvalidQuery        = errors.New("doc application: DOC_INVALID_QUERY: invalid query")
	ErrInvalidCommand      = errors.New("doc application: DOC_INVALID_COMMAND: invalid command")
	ErrUnknownSource       = errors.New("doc application: DOC_UNKNOWN_SOURCE: AIR, COM or ORG does not know what the document refers to")
)

// Scope is the verified caller of a command.
type Scope struct {
	TenantID doc.TenantID
	ActorID  string
}

// Action is an action an Authorizer decides on.
type Action string

const (
	ActionApproveOwn     Action = "ApproveOwnTransportDocument"
	ActionOverrideCredit Action = "OverrideCreditCheck"
)

// Receipt is a committed command's result.
type Receipt struct {
	CommandID   string
	SubjectID   string
	NewRevision int64
	Version     int
	RequestHash string
}

type TxRunner interface {
	WithinTransaction(context.Context, func(context.Context) error) error
}

// DocumentStore loads and writes documents; Load locks the document row.
type DocumentStore interface {
	Load(context.Context, doc.TenantID, doc.DocumentID) (*doc.Document, int64, error)
	Read(context.Context, doc.TenantID, doc.DocumentID) (*doc.Document, int64, error)
	Insert(context.Context, *doc.Document) (int64, error)
	Save(context.Context, *doc.Document, int64) (int64, error)
	List(ctx context.Context, tenant doc.TenantID, shipment, consolidation string) ([]Summary, error)
	// ListOfMovement returns the ids of the house bills (HBL, house sea waybill) whose document names the movement and
	// is not cancelled (a surrendered one is listed; the domain gives it no items). The consolidation of the movement
	// is given so that the store can use its index.
	ListOfMovement(ctx context.Context, tenant doc.TenantID, movement, consolidation string) ([]doc.DocumentID, error)
	// IssuedFor returns the shipment or movement a number of a legal entity and kind was issued for, if it was.
	IssuedFor(ctx context.Context, tenant doc.TenantID, legalEntity string, kind doc.Kind, number string) (subject string, found bool, err error)
}

// Summary is a document in a list.
type Summary struct {
	DocumentID     doc.DocumentID
	Kind           doc.Kind
	State          doc.State
	Number         string
	Revision       int64
	CurrentVersion int
	LatestVersion  int
}

// AuthorityStore loads and writes issuance authorities and finds the one in force.
type AuthorityStore interface {
	Load(context.Context, doc.TenantID, string) (*doc.IssuanceAuthority, int64, error)
	Read(context.Context, doc.TenantID, string) (*doc.IssuanceAuthority, int64, error)
	Insert(context.Context, *doc.IssuanceAuthority) (int64, error)
	Save(context.Context, *doc.IssuanceAuthority, int64) (int64, error)
	// InForce returns an authority covering the legal entity, kind, place and airline at an instant.
	InForce(ctx context.Context, tenant doc.TenantID, legalEntity string, kind doc.Kind, place, airline string, at time.Time) (*doc.IssuanceAuthority, bool, error)
}

type Receipts interface {
	Find(context.Context, doc.TenantID, string) (Receipt, bool, error)
	Save(context.Context, doc.TenantID, Receipt, string) error
}

type IntegrationOutbox interface {
	EnqueueDOCEvent(context.Context, doc.Event) error
}

type Authorization interface {
	RequireDocAction(ctx context.Context, s Scope, action Action, subject string) error
}

// Facts reads AIR's latest AirDocFacts v1 version of a movement (relationship 11), outside DOC's transactions.
type Facts interface {
	Latest(ctx context.Context, tenant doc.TenantID, movement string) (doc.Facts, error)
}

// Ocean reads SEA's latest OceanDocFacts v1 version of a movement, outside DOC's transactions.
type Ocean interface {
	Latest(ctx context.Context, tenant doc.TenantID, movement string) (doc.OceanFacts, error)
	// Carrying names the movement SEA associates a house bill number with now, and its shipment (since V2.105: a house
	// whose container was rolled to another movement of its consolidation); found is false when SEA does not say.
	Carrying(ctx context.Context, tenant doc.TenantID, legalEntity, hbl string) (movement, shipment string, found bool, err error)
}

// Parties reads COM's OrderParties v1 of an order (COM -> DOC), outside DOC's transactions: without contacts for a
// version, and with them, for the purpose DOCUMENTS and the actor's authorization (COM logs the read), for a copy.
type Parties interface {
	Order(ctx context.Context, tenant doc.TenantID, actor, order string) (doc.OrderParties, error)
	Contacts(ctx context.Context, tenant doc.TenantID, actor, order string) (OrderContacts, error)
}

// OrderContacts are the contacts frozen on an order's parties, with the ordering party.
type OrderContacts struct {
	OrderingParty string
	Contacts      []doc.ContactSource
}

// Directory reads ORG (ORG -> DOC): the issuing legal entity (LegalEntityRef v1) and a destination agent in the
// OVERSEAS_AGENT role for the legal entity with its office address (PartyRef v1).
type Directory interface {
	Issuer(ctx context.Context, tenant doc.TenantID, legalEntity string) (doc.Issuer, error)
	Agent(ctx context.Context, tenant doc.TenantID, party, legalEntity string, at time.Time) (doc.Party, error)
	// Country is a party's registration country (PartyRef v1).
	Country(ctx context.Context, tenant doc.TenantID, party string) (string, error)
	// Register reads the current year of ContactTransferRegister v1, with the keys a dispatch holds.
	Register(ctx context.Context, tenant doc.TenantID, dispatch string) (doc.RegisterView, error)
	// TransferOutcome reads ORG's latest outcome of a dispatch and its number (0: none); RecordTransferOutcome records
	// one in ORG's register before DOC writes it (V2.159, 七之二 2), decided on that number (the recheck's N1):
	// doc.ErrTransferNotReserved when ORG no longer holds the dispatch's reservation for SENT or UNKNOWN, doc.ErrConflict
	// when another outcome was recorded meanwhile.
	TransferOutcome(ctx context.Context, tenant doc.TenantID, dispatch string) (string, int, error)
	RecordTransferOutcome(ctx context.Context, tenant doc.TenantID, actor, dispatch, outcome, command string, expected int, at time.Time) error
	// Consents reads the current consent of a party's contacts in ORG's address book, by contact id, for the purpose
	// DOCUMENTS with the actor's own authorization (ORG logs the read).
	Consents(ctx context.Context, tenant doc.TenantID, actor, party string) (map[string]ORGConsent, error)
}

// ORGConsent is the current consent of a contact of ORG's address book; Erased when ORG erased the contact.
type ORGConsent struct {
	Consent *doc.Consent
	Erased  bool
}

// Renderer renders a version to PDF under its template.
type Renderer interface {
	// Template names the template that renders a document of the kind; ok is false when none does.
	Template(kind doc.Kind) (name string, ok bool)
	Render(r Rendering) ([]byte, error)
}

// Rendering is what a rendering shows: a version with its status and issue time and, on a dispatch copy, the
// contacts provided with consent.
type Rendering struct {
	Doc      doc.Content
	Version  int
	SHA256   string
	Status   string
	IssuedAt time.Time
	Contacts []CopyContact
}

// CopyContact is a contact printed on a copy; DOC never stores it.
type CopyContact struct {
	Role   string
	Name   string
	Phone  string
	Mobile string
	Email  string
}

// DispatchStore loads and writes dispatches; Load locks the dispatch row.
type DispatchStore interface {
	Load(context.Context, doc.TenantID, string) (*doc.Dispatch, int64, error)
	Read(context.Context, doc.TenantID, string) (*doc.Dispatch, int64, error)
	Insert(context.Context, *doc.Dispatch) (int64, error)
	Save(context.Context, *doc.Dispatch, int64) (int64, error)
	List(ctx context.Context, tenant doc.TenantID, document doc.DocumentID) ([]*doc.Dispatch, error)
	Provisions(ctx context.Context, tenant doc.TenantID, from, until time.Time) ([]*doc.Dispatch, error)
	// Unknown lists the dispatches whose outcome is UNKNOWN, the last recorded before a time, oldest first (V2.159)
	Unknown(ctx context.Context, tenant doc.TenantID, before time.Time, limit int) ([]*doc.Dispatch, error)
	// PurgeContacts purges the contacts of at most limit dispatches entered three years ago or more (V2.160)
	PurgeContacts(ctx context.Context, tenant doc.TenantID, limit int) (dispatches, contacts int, err error)
}

// Credit reads FIN's credit decision for the ordering parties of a house document's orders with the issuing legal
// entity (CreditStatus v1, FIN -> DOC), outside DOC's transactions.
type Credit interface {
	Decision(ctx context.Context, tenant doc.TenantID, legalEntity string, debtors []string) (doc.CreditDecision, error)
}

// Clock tells the time DOC records a command (T1).
type Clock interface{ Now() time.Time }

// Deps are the ports every DOC command uses.
type Deps struct {
	Tx          TxRunner
	Documents   DocumentStore
	Authorities AuthorityStore
	Receipts    Receipts
	Outbox      IntegrationOutbox
	Auth        Authorization
	Clock       Clock
	Window      kernel.RecordWindow
	Facts       Facts
	Ocean       Ocean
	Parties     Parties
	Directory   Directory
	Credit      Credit
	Dispatches  DispatchStore
	Carriers    CarrierStore
	Renderer    Renderer
	// release cases (V2.154): the store, the platform's customs answer, the screening (V2.156; nil: not enabled) and
	// the instruction's renderer
	Releases        ReleaseStore
	Customs         ReleaseCustoms
	Screening       ScreeningGate // V2.156
	ReleaseRenderer ReleaseRenderer
}

// Command is what every DOC command states; Payload is the command as the caller sent it.
type Command struct {
	CommandID        string
	Scope            Scope
	Action           Action
	Subject          string
	ExpectedRevision int64
	OccurredAt       time.Time
	Payload          any
}

func (d Deps) begin(ctx context.Context, c Command) (hash string, entered time.Time, stored Receipt, replayed bool, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	if d.Tx == nil || d.Documents == nil || d.Authorities == nil || d.Receipts == nil || d.Outbox == nil || d.Auth == nil || d.Clock == nil {
		return "", time.Time{}, Receipt{}, false, ErrMissingDependency
	}
	if c.Scope.TenantID == "" || strings.TrimSpace(c.Scope.ActorID) == "" || c.CommandID == "" || c.OccurredAt.IsZero() {
		return "", time.Time{}, Receipt{}, false, ErrUnauthenticated
	}
	if scoped, ok := d.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != string(c.Scope.TenantID) {
		return "", time.Time{}, Receipt{}, false, ErrUnauthorized
	}
	blob, err := json.Marshal(c.Payload)
	if err != nil {
		return "", time.Time{}, Receipt{}, false, err
	}
	sum := sha256.Sum256(blob)
	hash = hex.EncodeToString(sum[:])
	if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, c.Scope.TenantID, c.CommandID)
		if err != nil || !ok {
			return err
		}
		if r.RequestHash != hash {
			return ErrIdempotencyConflict
		}
		stored, replayed = r, true
		return nil
	}); err != nil || replayed {
		return hash, time.Time{}, stored, replayed, err
	}
	if err = d.authorize(ctx, c.Scope, c.Action, c.Subject); err != nil {
		return "", time.Time{}, Receipt{}, false, err
	}
	entered = d.Clock.Now().UTC().Truncate(time.Microsecond)
	if err = d.Window.Check(c.OccurredAt, entered); err != nil {
		return "", time.Time{}, Receipt{}, false, fmt.Errorf("%w: business time %s, recorded %s", err, c.OccurredAt.Format(time.RFC3339), entered.Format(time.RFC3339))
	}
	return hash, entered, Receipt{}, false, nil
}

func (d Deps) authorize(ctx context.Context, s Scope, action Action, subject string) error {
	if err := d.Auth.RequireDocAction(ctx, s, action, subject); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	return nil
}

type aggregate interface {
	Pending() []doc.Event
	Acknowledge()
}

// write commits mutate's aggregate, its Outbox events and the receipt in one transaction.
func (d Deps) write(ctx context.Context, c Command, hash, kind string, mutate func(context.Context) (Receipt, aggregate, error)) (Receipt, error) {
	var result Receipt
	var changed aggregate
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, c.Scope.TenantID, c.CommandID)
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
			if err = d.Outbox.EnqueueDOCEvent(txCtx, e); err != nil {
				return err
			}
		}
		receipt.CommandID, receipt.RequestHash = c.CommandID, hash
		if err = d.Receipts.Save(txCtx, c.Scope.TenantID, receipt, kind); err != nil {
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
