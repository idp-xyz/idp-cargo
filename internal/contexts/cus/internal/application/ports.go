// Package application runs CUS's use cases. Business rules stay in domain; this package orders the steps: replay check,
// authorization, what the other contexts hold, asked outside any CUS transaction (rule T3), and one transaction for
// the change, its Outbox events and the command receipt (rule T2).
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

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	ErrUnauthenticated     = errors.New("cus application: unauthenticated")
	ErrUnauthorized        = errors.New("cus application: unauthorized")
	ErrIdempotencyConflict = errors.New("cus application: command id reused with a different payload")
	ErrMissingDependency   = errors.New("cus application: required dependency missing")
	ErrInvalidQuery        = errors.New("cus application: invalid query")
	ErrUnknownCase         = errors.New("cus application: no such customs case")
	ErrUnknownSubject      = errors.New("cus application: no such shipment, order, party or legal entity")
	ErrCaseExists          = errors.New("cus application: CUS_CASE_EXISTS: the shipment has a customs case that is not cancelled")
	ErrCaseIDTaken         = errors.New("cus application: CUS_CASE_ID_TAKEN: another case has the id")
	ErrUnknownDeclaration  = errors.New("cus application: no such declaration, version or hand-over")
	ErrDeclarationIDTaken  = errors.New("cus application: CUS_DECLARATION_ID_TAKEN: another declaration or hand-over has the id")
	ErrFilingBlocked       = errors.New("cus application: CUS_FILING_BLOCKED: the export declaration capability does not allow the case's broker; the hand-over is recorded blocked")
	ErrUnknownReceipt      = errors.New("cus application: no such customs receipt")
	ErrUnknownManifest     = errors.New("cus application: no such house manifest or hand-over")
	ErrReceiptIDTaken      = errors.New("cus application: CUS_RECEIPT_ID_TAKEN: another receipt has the id")
	ErrRevision            = errors.New("cus application: the case changed since the revision read")
	ErrRefused             = errors.New("cus application: refused")
	ErrWrittenMeanwhile    = errors.New("cus application: another command wrote the same meanwhile; send the command again to be answered with it")
)

// Scope is the verified caller of a command.
type Scope struct {
	TenantID string
	ActorID  string
}

// Receipt is a committed command's result: a capability version, a case and its revision, or a declaration, its version,
// the hand-over written and its revision (Blocked: the hand-over was refused and recorded BLOCKED), or a customs receipt
// of a case and the receipt's revision (V2.150).
type Receipt struct {
	CommandID     string
	RequestHash   string
	LegalEntityID string
	Kind          string
	Version       int
	CaseID        string
	Revision      int64
	DeclarationID string
	SubmissionID  string
	Blocked       bool
	ReceiptID     string
	ManifestID    string // a house manifest's command (V2.152)
	ScreeningID   string // a screening list's, or the cases a screening touched (V2.155)
}

type TxRunner interface {
	WithinTransaction(context.Context, func(context.Context) error) error
}

// CapabilityStore reads and writes capability versions. Lock takes the capability's lock until the transaction ends
// (the one the database's checks take: exclusive for a version's writer, shared for a case, so that cases do not wait
// for one another) and answers the database's time once it holds it: the time a version written then is recorded at,
// the moment a case is checked at.
type CapabilityStore interface {
	Lock(ctx context.Context, tenant, entity string, kind cus.Kind, shared bool) (time.Time, error)
	Latest(ctx context.Context, tenant, entity string, kind cus.Kind) (cus.CapabilityVersion, bool, error)
	// At answers the version recorded last at or before at.
	At(ctx context.Context, tenant, entity string, kind cus.Kind, at time.Time) (cus.CapabilityVersion, bool, error)
	List(ctx context.Context, tenant, entity string, kind cus.Kind) ([]cus.CapabilityVersion, error)
	Insert(ctx context.Context, v cus.CapabilityVersion) error
}

// CaseOfShipment is a shipment's case that is not cancelled.
type CaseOfShipment struct {
	ShipmentID, CaseID string
	Status             cus.CaseStatus
}

// CaseStore reads and writes customs cases. Insert fails with ErrCaseExists when the shipment has a case that is not
// cancelled; Save with ErrRevision when the case is no longer at expected.
type CaseStore interface {
	Get(ctx context.Context, tenant, id string) (*cus.Case, int64, error)
	Lock(ctx context.Context, tenant, id string) (*cus.Case, int64, error)
	OfShipment(ctx context.Context, tenant, shipment string) (*cus.Case, int64, error)
	OfShipments(ctx context.Context, tenant string, shipments []string) ([]CaseOfShipment, error)
	Insert(ctx context.Context, c *cus.Case) error
	Save(ctx context.Context, c *cus.Case, expected int64) (int64, error)
}

// DeclarationStore reads and writes declarations with their versions and hand-overs. Insert fails with
// ErrDeclarationIDTaken when the id is taken; Save with ErrRevision when the declaration is no longer at expected.
type DeclarationStore interface {
	Get(ctx context.Context, tenant, id string) (*cus.Declaration, int64, error)
	Lock(ctx context.Context, tenant, id string) (*cus.Declaration, int64, error)
	OfSubmission(ctx context.Context, tenant, submissionID string) (string, error)
	OfCase(ctx context.Context, tenant, caseID string) ([]string, error)
	Insert(ctx context.Context, d *cus.Declaration) error
	Save(ctx context.Context, d *cus.Declaration, expected int64) (int64, error)
}

// ClearanceStore reads and writes a case's customs receipts with their checks, and a shipment's release evidence
// (V2.150). SaveReceipts fails with ErrReceiptIDTaken when a receipt's id is taken, and with ErrWrittenMeanwhile when
// another command recorded the same message, or the same check or version, meanwhile.
type ClearanceStore interface {
	Receipts(ctx context.Context, tenant, caseID string) ([]cus.CustomsReceipt, error)
	// Of answers a receipt's case and hand-over; ErrUnknownReceipt when there is none.
	Of(ctx context.Context, tenant, receiptID string) (caseID, submissionID string, err error)
	Releases(ctx context.Context, tenant, shipmentID string) ([]cus.ReleaseEvidence, error)
	SaveReceipts(ctx context.Context, tenant string, receipts []cus.CustomsReceipt, checks map[string][]cus.ReceiptCheck) error
	SaveReleases(ctx context.Context, tenant, shipmentID string, releases []cus.ReleaseEvidence) error
}

// ManifestStore reads and writes house manifests (V2.152). Insert fails with ErrWrittenMeanwhile when the document
// has an open manifest under the master already; Save with ErrRevision when the manifest is no longer at expected.
type ManifestStore interface {
	Get(ctx context.Context, tenant, id string) (*cus.Manifest, int64, error)
	Lock(ctx context.Context, tenant, id string) (*cus.Manifest, int64, error)
	OfDocument(ctx context.Context, tenant, documentID string) ([]string, error)
	OfSubmission(ctx context.Context, tenant, submissionID string) (string, error)
	ToUpdate(ctx context.Context, tenant string, limit int) ([]string, error)
	OfShipments(ctx context.Context, tenant string, shipments []string) ([]string, error)
	Insert(ctx context.Context, m *cus.Manifest) error
	Save(ctx context.Context, m *cus.Manifest, expected int64) (int64, error)
}

// ManifestRenderer renders a house manifest version as the house manifest data PDF handed to the transmitter.
type ManifestRenderer interface {
	RenderManifest(m cus.ManifestState, version int) (pdf []byte, template string, err error)
}

// Renderer renders a declaration version as the declaration data PDF handed to the broker: the same bytes each time.
type Renderer interface {
	Render(d cus.DeclarationState, version int) (pdf []byte, template string, err error)
}

type Receipts interface {
	Find(ctx context.Context, tenant, id string) (Receipt, bool, error)
	Save(ctx context.Context, tenant string, r Receipt) error
}

type IntegrationOutbox interface {
	EnqueueCUSEvent(context.Context, cus.Event) error
}

type Authorization interface {
	RequireCustomsAction(ctx context.Context, s Scope, action, subject string) error
}

// Clock tells the time CUS records a command (T1).
type Clock interface{ Now() time.Time }

// Deps are the ports CUS's commands and queries use.
type Deps struct {
	Tx           TxRunner
	Capabilities CapabilityStore
	Cases        CaseStore
	Receipts     Receipts
	Outbox       IntegrationOutbox
	Auth         Authorization
	Clock        Clock
	Window       kernel.RecordWindow
	Sources      api.Sources
	// declarations (V2.149)
	Declarations DeclarationStore
	DeclSources  api.DeclarationSources
	Renderer     Renderer
	// receipts and release evidence (V2.150)
	Clearances ClearanceStore
	// house manifests (V2.152)
	Manifests        ManifestStore
	ManifestSources  api.ManifestSources
	ManifestRenderer ManifestRenderer
	// screening (V2.155)
	Screening        ScreeningStore
	ScreeningSources api.ScreeningSources
	// the platform's evidence store (V2.192); nil records references as given
	Evidence api.EvidenceStore
}

func (d Deps) check(ctx context.Context, s Scope, commandID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.Tx == nil || d.Capabilities == nil || d.Cases == nil || d.Receipts == nil || d.Outbox == nil || d.Auth == nil || d.Clock == nil || d.Sources == nil {
		return ErrMissingDependency
	}
	if s.TenantID == "" || strings.TrimSpace(s.ActorID) == "" || commandID == "" {
		return ErrUnauthenticated
	}
	if scoped, ok := d.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != s.TenantID {
		return ErrUnauthorized
	}
	return nil
}

// begin checks a command and returns its stored receipt if it was committed already; otherwise the hash of the request.
func (d Deps) begin(ctx context.Context, s Scope, commandID string, payload any) (hash string, stored Receipt, replayed bool, err error) {
	if err = d.check(ctx, s, commandID); err != nil {
		return "", Receipt{}, false, err
	}
	blob, err := json.Marshal(payload)
	if err != nil {
		return "", Receipt{}, false, err
	}
	sum := sha256.Sum256(blob)
	hash = hex.EncodeToString(sum[:])
	err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, s.TenantID, commandID)
		if err != nil || !ok {
			return err
		}
		if r.RequestHash != hash {
			return ErrIdempotencyConflict
		}
		stored, replayed = r, true
		return nil
	})
	return hash, stored, replayed, err
}

func (d Deps) authorize(ctx context.Context, s Scope, action, subject string) error {
	if err := d.Auth.RequireCustomsAction(ctx, s, action, subject); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	return nil
}

func (d Deps) now() time.Time { return d.Clock.Now().UTC().Truncate(time.Microsecond) }

// entered authorizes a command with a business time and returns the time CUS records it, if the business time lies
// within the record window before (T1).
func (d Deps) entered(ctx context.Context, s Scope, action, subject string, at time.Time) (time.Time, error) {
	if at.IsZero() {
		return time.Time{}, fmt.Errorf("%w: the command states its business time (occurred_at)", ErrRefused)
	}
	if err := d.authorize(ctx, s, action, subject); err != nil {
		return time.Time{}, err
	}
	now := d.now()
	if err := d.Window.Check(at, now); err != nil {
		return time.Time{}, fmt.Errorf("%w: business time %s, recorded %s", err, at.Format(time.RFC3339), now.Format(time.RFC3339))
	}
	return now, nil
}

// commit writes within one transaction, unless a concurrent replay stored the receipt meanwhile.
func (d Deps) commit(ctx context.Context, s Scope, commandID, hash string, write func(context.Context) (Receipt, []cus.Event, error)) (Receipt, error) {
	var result Receipt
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
		r, events, err := write(txCtx)
		if err != nil {
			return err
		}
		for _, e := range events {
			if err = d.Outbox.EnqueueCUSEvent(txCtx, e); err != nil {
				return err
			}
		}
		r.CommandID, r.RequestHash = commandID, hash
		result = r
		return d.Receipts.Save(txCtx, s.TenantID, r)
	})
	return result, err
}

func unknown(err error, what, id string) error {
	if errors.Is(err, api.ErrNotFound) {
		return fmt.Errorf("%w: %s %s", ErrUnknownSubject, what, id)
	}
	return err
}
