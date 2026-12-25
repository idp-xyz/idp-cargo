package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	doc "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
)

// DOC V2.154: the cargo release case's use cases (验收标准_阶段7_报关与舱单.md 二十). The four conditions are read outside
// DOC's transaction (T3), from the house document, the case (its credit overrides and the originals surrendered at
// destination), the platform's customs answer, FIN's credit decision for the document's ordering parties and the
// screening (not enabled until V2.156); the command then writes at the case's revision.

var ErrReleaseCaseExists = errors.New("doc: DOC_RELEASE_CASE_EXISTS: the house document has an open release case")

// ReleaseStore loads and writes release cases; Load locks the case row. Insert answers ErrReleaseCaseExists while the
// document has an open case.
type ReleaseStore interface {
	Load(ctx context.Context, tenant doc.TenantID, id string) (*doc.ReleaseCase, int64, error)
	Read(ctx context.Context, tenant doc.TenantID, id string) (*doc.ReleaseCase, int64, error)
	Insert(ctx context.Context, r *doc.ReleaseCase) (int64, error)
	Save(ctx context.Context, r *doc.ReleaseCase, expected int64) (int64, error)
	OfDocument(ctx context.Context, tenant doc.TenantID, document string) ([]string, error)
	OfShipments(ctx context.Context, tenant doc.TenantID, shipments []string) ([]string, error)
	// Authorized lists the open cases with a live authorization (in force, not used by the agent), the latest updated
	// first, at most limit.
	Authorized(ctx context.Context, tenant doc.TenantID, limit int) ([]string, error)
}

// ReleaseCustoms answers the customs condition of a shipment: PASSED, FAILED or UNKNOWN, with its basis.
type ReleaseCustoms interface {
	CustomsRelease(ctx context.Context, tenant, shipment string, at time.Time) (result, basis string, err error)
}

// ScreeningGate is CUS's screening gate (V2.156; 验收标准_阶段7_报关与舱单.md 二十三): whether the orders' trading
// parties and the addresses entered on them, and the parties given, let the work go on. Not enabled lets everything go;
// enabled, Blocked describes each party or address that blocks and its case.
type ScreeningGate interface {
	Clearance(ctx context.Context, tenant doc.TenantID, orders, parties []string, at time.Time) (ScreeningClearance, error)
}

// ScreeningClearance is the gate's answer.
type ScreeningClearance struct {
	Enabled bool
	Blocked []string
}

// screened refuses what the gate blocks (ErrScreeningHeld, naming what blocks); no gate wired lets everything go.
func (d Deps) screened(ctx context.Context, tenant doc.TenantID, orders, parties []string, at time.Time, what string) error {
	if d.Screening == nil {
		return nil
	}
	c, err := d.Screening.Clearance(ctx, tenant, orders, parties, at)
	if err != nil {
		return err
	}
	if c.Enabled && len(c.Blocked) > 0 {
		return fmt.Errorf("%w: %s: %s", doc.ErrScreeningHeld, what, strings.Join(c.Blocked, "; "))
	}
	return nil
}

// orderIDs are the orders a document's version names.
func orderIDs(v doc.Version) []string { o, _ := Gated(v.Doc); return o }

// Gated answers what the screening gate judges of a house version: the orders it names, and the parties it prints
// (shipper, consignee, notify party), which may differ from the orders' parties now (the review of V2.156, M4).
func Gated(c doc.Content) (orders, parties []string) {
	for _, o := range c.Orders {
		if !slices.Contains(orders, o.OrderID) {
			orders = append(orders, o.OrderID)
		}
	}
	for _, p := range []*doc.Party{&c.Shipper, &c.Consignee, c.Notify} {
		if p != nil && p.PartyID != "" && !slices.Contains(parties, p.PartyID) {
			parties = append(parties, p.PartyID)
		}
	}
	return orders, parties
}

// screenedVersion refuses what the gate blocks of a house version (ErrScreeningHeld).
func (d Deps) screenedVersion(ctx context.Context, tenant doc.TenantID, v doc.Version, at time.Time, what string) error {
	orders, parties := Gated(v.Doc)
	return d.screened(ctx, tenant, orders, parties, at, what)
}

// ReleaseRendering is what the instruction and the notice print: the case, the authorization, the house document's
// valid version. Only what stays as stored, so that the same sending renders the same bytes.
type ReleaseRendering struct {
	Kind          string
	Case          doc.ReleaseCaseState
	Authorization doc.ReleaseAuthorization
	Number        string
	Version       int
	Content       doc.Content
}

// ReleaseRenderer renders a sending's PDF and names its template.
type ReleaseRenderer interface {
	RenderRelease(r ReleaseRendering) ([]byte, string, error)
}

func (d Deps) releasesReady() error {
	if d.Releases == nil || d.ReleaseRenderer == nil || d.Credit == nil || d.Parties == nil || d.Directory == nil {
		return ErrMissingDependency
	}
	return nil
}

// releaseDocument reads the house document a case is of: issued, its valid version.
func (d Deps) releaseDocument(ctx context.Context, tenant doc.TenantID, id doc.DocumentID) (*doc.Document, doc.Version, error) {
	var m *doc.Document
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		m, _, err = d.Documents.Read(txCtx, tenant, id)
		return err
	})
	if err != nil {
		return nil, doc.Version{}, err
	}
	v, ok := m.Current()
	if !m.State().Kind.House() || !ok {
		return nil, doc.Version{}, fmt.Errorf("%w: a release case is of an issued house document", doc.ErrInvalidRelease)
	}
	return m, v, nil
}

// releaseCheck checks the four conditions now (二十 2).
func (d Deps) releaseCheck(ctx context.Context, s Scope, m *doc.Document, v doc.Version, r *doc.ReleaseCase, at time.Time) (doc.ReleaseCheck, error) {
	st := m.State()
	check := doc.ReleaseCheck{Version: v.No}
	add := func(condition, result, basis string) {
		check.Conditions = append(check.Conditions, doc.ConditionCheck{Condition: condition, Result: result, Basis: clipText(basis)})
	}
	// customs: the platform's answer from CUS's release evidence and the orders
	if d.Customs == nil {
		add(doc.ConditionCustoms, doc.ResultUnknown, "no customs source answers DOC")
	} else {
		result, basis, err := d.Customs.CustomsRelease(ctx, string(s.TenantID), st.ShipmentID, at)
		if err != nil {
			return doc.ReleaseCheck{}, err
		}
		add(doc.ConditionCustoms, result, basis)
	}
	// document control: the valid version as issued, and its originals; a live authorization holds for the version it
	// was checked on only (二十二 2)
	c := v.Doc
	var checkedOn int
	if r != nil {
		if a, ok := r.Live(at); ok {
			checkedOn = r.State().Checks[a.CheckNo-1].Version
		}
	}
	switch {
	case checkedOn != 0 && checkedOn != v.No:
		add(doc.ConditionDocumentControl, doc.ResultFailed, fmt.Sprintf("the house document was issued again (version %d) after the authorization on version %d: "+
			"revoke it and authorize again", v.No, checkedOn))
	case st.State == doc.StateCancelled:
		add(doc.ConditionDocumentControl, doc.ResultFailed, "the house document is cancelled")
	case st.State == doc.StateAmending:
		add(doc.ConditionDocumentControl, doc.ResultFailed, "an amendment of the house document is open")
	case c.ReleaseType == doc.ReleaseOriginals && st.State == doc.StateSurrendered:
		add(doc.ConditionDocumentControl, doc.ResultPassed, fmt.Sprintf("the %d originals of version %d surrendered at origin (telex release)", c.OriginalCount, v.No))
	case c.ReleaseType == doc.ReleaseOriginals:
		var at []int
		if r != nil {
			at = r.SurrenderedAtDestination()
		}
		if len(at) == 0 {
			add(doc.ConditionDocumentControl, doc.ResultFailed, fmt.Sprintf("none of the %d originals of version %d is surrendered (DDD-028)", c.OriginalCount, v.No))
		} else {
			add(doc.ConditionDocumentControl, doc.ResultPassed, fmt.Sprintf("original %d of version %d surrendered at destination, as the agent reported", at[0], v.No))
		}
	case c.Consignee.ToOrder != "" || blankText(c.Consignee.LegalName):
		add(doc.ConditionDocumentControl, doc.ResultFailed, "the consignee is not named: a document to order is released against originals")
	default:
		add(doc.ConditionDocumentControl, doc.ResultPassed, fmt.Sprintf("%s of version %d: released to the named consignee %s (DDD-029)", c.ReleaseType, v.No,
			c.Consignee.LegalName))
	}
	// credit: FIN's decision for the ordering parties; while it has none, an override counts (OD-3)
	orders, err := d.orders(ctx, s, v)
	if err != nil {
		return doc.ReleaseCheck{}, err
	}
	var debtors []string
	for _, o := range orders {
		if o.Customer != "" && !slices.Contains(debtors, o.Customer) {
			debtors = append(debtors, o.Customer)
		}
	}
	decision, err := d.Credit.Decision(ctx, s.TenantID, st.LegalEntityID, debtors)
	if err != nil {
		return doc.ReleaseCheck{}, err
	}
	switch decision.Status {
	case "OK":
		add(doc.ConditionCredit, doc.ResultPassed, "FIN: the credit is in order ("+decision.DecisionID+")")
	case "HOLD":
		add(doc.ConditionCredit, doc.ResultFailed, "FIN holds the credit ("+decision.DecisionID+")")
	default:
		if o, ok := releaseOverride(r); ok {
			add(doc.ConditionCredit, doc.ResultPassed, fmt.Sprintf("FIN has no decision; overridden by %s at %s: %s", o.By, o.At.Format(time.RFC3339), o.Reason))
		} else {
			add(doc.ConditionCredit, doc.ResultUnknown, "FIN has no credit decision for "+strings.Join(debtors, ", ")+"; an override with its reason is needed")
		}
	}
	// screening: CUS's gate for the orders' trading parties and the addresses entered on them (V2.156, 二十三 3)
	// with the parties the version prints and the agent of a live authorization (the review of V2.156, M2 and M4)
	var clearance ScreeningClearance
	if d.Screening != nil {
		orders, parties := Gated(v.Doc)
		if r != nil {
			if a, ok := r.Live(at); ok && !slices.Contains(parties, a.AgentPartyID) {
				parties = append(parties, a.AgentPartyID)
			}
		}
		if clearance, err = d.Screening.Clearance(ctx, s.TenantID, orders, parties, at); err != nil {
			return doc.ReleaseCheck{}, err
		}
	}
	switch {
	case !clearance.Enabled:
		add(doc.ConditionScreening, doc.ResultNotEnabled, "the tenant's screening gate is not enabled")
	case len(clearance.Blocked) > 0:
		add(doc.ConditionScreening, doc.ResultFailed, "held by screening: "+strings.Join(clearance.Blocked, "; "))
	default:
		add(doc.ConditionScreening, doc.ResultPassed, "screening: the orders' parties and addresses are clear")
	}
	return check, nil
}

func releaseOverride(r *doc.ReleaseCase) (doc.ReleaseCreditOverride, bool) {
	if r == nil {
		return doc.ReleaseCreditOverride{}, false
	}
	return r.CreditOverridden()
}

func blankText(s string) bool { return strings.TrimSpace(s) == "" }

func clipText(s string) string {
	if r := []rune(s); len(r) > 500 {
		return string(r[:499]) + "…"
	}
	return s
}

// OpenRelease opens the case of an issued house document with its first check.
func (d Deps) OpenRelease(ctx context.Context, c Command, document doc.DocumentID) (Receipt, error) {
	if err := d.releasesReady(); err != nil {
		return Receipt{}, err
	}
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	m, v, err := d.releaseDocument(ctx, c.Scope.TenantID, document)
	if err != nil {
		return Receipt{}, err
	}
	if st := m.State().State; st != doc.StateIssued && st != doc.StateSurrendered {
		return Receipt{}, fmt.Errorf("%w: a release case is opened on an issued house document, not one %s", doc.ErrInvalidRelease, strings.ToLower(string(st)))
	}
	check, err := d.releaseCheck(ctx, c.Scope, m, v, nil, c.OccurredAt)
	if err != nil {
		return Receipt{}, err
	}
	st := m.State()
	return d.write(ctx, c, hash, "ReleaseCase", func(txCtx context.Context) (Receipt, aggregate, error) {
		r, err := doc.OpenReleaseCase(c.Scope.TenantID, c.Subject, doc.ReleaseFacts{DocumentID: st.DocumentID, Kind: st.Kind, ShipmentID: st.ShipmentID,
			LegalEntityID: st.LegalEntityID, ReleaseType: v.Doc.ReleaseType, OriginalCount: v.Doc.OriginalCount}, check, c.Scope.ActorID, c.OccurredAt, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		revision, err := d.Releases.Insert(txCtx, r)
		if err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{SubjectID: c.Subject, NewRevision: revision}, r, nil
	})
}

// changeRelease runs a command on a case at its expected revision; prepare reads outside the transaction what it needs.
func (d Deps) changeRelease(ctx context.Context, c Command, prepare func(ctx context.Context, r *doc.ReleaseCase) error,
	apply func(r *doc.ReleaseCase, entered time.Time) error) (Receipt, error) {
	if err := d.releasesReady(); err != nil {
		return Receipt{}, err
	}
	hash, entered, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	if prepare != nil {
		var read *doc.ReleaseCase
		err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
			read, _, err = d.Releases.Read(txCtx, c.Scope.TenantID, c.Subject)
			return err
		})
		if err != nil {
			return Receipt{}, err
		}
		if err = prepare(ctx, read); err != nil {
			return Receipt{}, err
		}
	}
	return d.write(ctx, c, hash, "ReleaseCase", func(txCtx context.Context) (Receipt, aggregate, error) {
		r, revision, err := d.Releases.Load(txCtx, c.Scope.TenantID, c.Subject)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, doc.ErrConflict
		}
		if err = apply(r, entered); err != nil {
			return Receipt{}, nil, err
		}
		if revision, err = d.Releases.Save(txCtx, r, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{SubjectID: c.Subject, NewRevision: revision}, r, nil
	})
}

// checkOf reads the case's document and checks the conditions now.
func (d Deps) checkOf(ctx context.Context, s Scope, r *doc.ReleaseCase, at time.Time) (*doc.Document, doc.Version, doc.ReleaseCheck, error) {
	m, v, err := d.releaseDocument(ctx, s.TenantID, r.State().DocumentID)
	if err != nil {
		return nil, doc.Version{}, doc.ReleaseCheck{}, err
	}
	check, err := d.releaseCheck(ctx, s, m, v, r, at)
	return m, v, check, err
}

// CheckRelease checks the four conditions again.
func (d Deps) CheckRelease(ctx context.Context, c Command) (Receipt, error) {
	var check doc.ReleaseCheck
	return d.changeRelease(ctx, c, func(ctx context.Context, r *doc.ReleaseCase) (err error) {
		_, _, check, err = d.checkOf(ctx, c.Scope, r, c.OccurredAt)
		return err
	}, func(r *doc.ReleaseCase, entered time.Time) error {
		return r.Check(check, c.Scope.ActorID, c.OccurredAt, entered)
	})
}

// OverrideReleaseCredit records the credit condition released while FIN has no decision (OverrideCreditCheck, OD-3).
func (d Deps) OverrideReleaseCredit(ctx context.Context, c Command, reason string) (Receipt, error) {
	return d.changeRelease(ctx, c, func(ctx context.Context, r *doc.ReleaseCase) error { // the command's action is OverrideCreditCheck
		// only while FIN has no decision: a hold is never overridden, an OK needs none (the review of V2.154, L3)
		m, v, err := d.releaseDocument(ctx, c.Scope.TenantID, r.State().DocumentID)
		if err != nil {
			return err
		}
		check, err := d.releaseCheck(ctx, c.Scope, m, v, nil, c.OccurredAt)
		if err != nil {
			return err
		}
		if credit := check.Conditions[2]; credit.Result != doc.ResultUnknown {
			return fmt.Errorf("%w: the credit condition is %s (%s): an override is for FIN's missing decision", doc.ErrInvalidRelease, credit.Result, credit.Basis)
		}
		return nil
	}, func(r *doc.ReleaseCase, entered time.Time) error {
		return r.OverrideCredit(reason, c.Scope.ActorID, c.OccurredAt, entered)
	})
}

// ReleaseAuthorizing is what an authorization names.
type ReleaseAuthorizing struct {
	AgentPartyID string
	ReleaseTo    string
	ValidUntil   time.Time
	Channel      string
}

func (d Deps) sending(kind string, r *doc.ReleaseCase, a doc.ReleaseAuthorization, m *doc.Document, v doc.Version, channel string) (doc.ReleaseSending, error) {
	pdf, template, err := d.ReleaseRenderer.RenderRelease(ReleaseRendering{Kind: kind, Case: r.State(), Authorization: a, Number: m.State().Number,
		Version: v.No, Content: v.Doc})
	if err != nil {
		return doc.ReleaseSending{}, err
	}
	sum := sha256.Sum256(pdf)
	return doc.ReleaseSending{RecipientPartyID: a.AgentPartyID, Channel: channel, Template: template, PDFSHA256: hex.EncodeToString(sum[:])}, nil
}

// AuthorizeRelease checks the conditions and, when they pass, authorizes the release to the destination agent (ORG's
// overseas agent in force for the legal entity), released to the named consignee or, for originals, to the holder
// named; the instruction is rendered for the agent and its digest recorded (二十 3, 4).
func (d Deps) AuthorizeRelease(ctx context.Context, c Command, in ReleaseAuthorizing) (Receipt, error) {
	var check doc.ReleaseCheck
	var instruction doc.ReleaseSending
	var releaseTo string
	return d.changeRelease(ctx, c, func(ctx context.Context, r *doc.ReleaseCase) error {
		m, v, got, err := d.checkOf(ctx, c.Scope, r, c.OccurredAt)
		if err != nil {
			return err
		}
		check = got
		st := r.State()
		if _, err = d.Directory.Agent(ctx, c.Scope.TenantID, in.AgentPartyID, st.LegalEntityID, c.OccurredAt); err != nil {
			return err
		}
		// the agent screened too (the thirty-sixth decision 2)
		if err = d.screened(ctx, c.Scope.TenantID, nil, []string{in.AgentPartyID}, c.OccurredAt, "the release is not authorized to agent "+in.AgentPartyID); err != nil {
			return err
		}
		releaseTo = strings.TrimSpace(in.ReleaseTo)
		if st.ReleaseType != doc.ReleaseOriginals || releaseTo == "" {
			releaseTo = v.Doc.Consignee.LegalName // a named consignee's release goes to it, whatever is asked (DDD-029)
			if st.ReleaseType == doc.ReleaseOriginals {
				releaseTo = "the holder of an original bill of version " + fmt.Sprint(v.No)
			}
		}
		// the instruction as the authorization about to be written prints it
		next := doc.ReleaseAuthorization{No: len(st.Authorizations) + 1, CheckNo: len(st.Checks) + 1, AgentPartyID: in.AgentPartyID, ReleaseTo: releaseTo,
			ValidUntil: in.ValidUntil.UTC(), By: c.Scope.ActorID, At: c.OccurredAt.UTC()}
		instruction, err = d.sending(doc.SendingInstruction, r, next, m, v, in.Channel)
		return err
	}, func(r *doc.ReleaseCase, entered time.Time) error {
		return r.Authorize(check, in.AgentPartyID, releaseTo, in.ValidUntil, instruction, c.Scope.ActorID, c.OccurredAt, entered)
	})
}

// RevokeRelease revokes the authorization in force with its reason, the notice rendered for the agent (二十 6).
func (d Deps) RevokeRelease(ctx context.Context, c Command, reason, channel string) (Receipt, error) {
	var notice doc.ReleaseSending
	return d.changeRelease(ctx, c, func(ctx context.Context, r *doc.ReleaseCase) error {
		a, ok := r.InForce(c.OccurredAt)
		if !ok {
			return doc.ErrNoReleaseActive
		}
		m, v, err := d.releaseDocument(ctx, c.Scope.TenantID, r.State().DocumentID)
		if err != nil {
			return err
		}
		v = authorizedVersion(m, r, a, v) // the version the authorization was checked on (the review of V2.154, M6)
		a.Revocation = &doc.ReleaseRevocation{Reason: strings.TrimSpace(reason), By: c.Scope.ActorID, At: c.OccurredAt.UTC()}
		notice, err = d.sending(doc.SendingRevocation, r, a, m, v, channel)
		return err
	}, func(r *doc.ReleaseCase, entered time.Time) error {
		return r.Revoke(reason, notice, c.Scope.ActorID, c.OccurredAt, entered)
	})
}

// authorizedVersion is the document's version an authorization was checked on (else v).
func authorizedVersion(m *doc.Document, r *doc.ReleaseCase, a doc.ReleaseAuthorization, v doc.Version) doc.Version {
	want := r.State().Checks[a.CheckNo-1].Version
	for _, x := range m.State().Versions {
		if x.No == want {
			return x
		}
	}
	return v
}

// RecordReleaseSending records what became of a sending.
func (d Deps) RecordReleaseSending(ctx context.Context, c Command, no int, outcome, reference string) (Receipt, error) {
	return d.changeRelease(ctx, c, nil, func(r *doc.ReleaseCase, entered time.Time) error {
		return r.RecordSendingOutcome(no, outcome, reference, c.Scope.ActorID, c.OccurredAt, entered)
	})
}

// RecordReleaseReport records the agent's report.
func (d Deps) RecordReleaseReport(ctx context.Context, c Command, p doc.AgentReport, evidenceStored func(context.Context) error) (Receipt, error) {
	return d.changeRelease(ctx, c, func(ctx context.Context, _ *doc.ReleaseCase) error { return evidenceStored(ctx) }, func(r *doc.ReleaseCase, entered time.Time) error {
		return r.RecordReport(p, c.Scope.ActorID, c.OccurredAt, entered)
	})
}

// CloseRelease closes the case.
func (d Deps) CloseRelease(ctx context.Context, c Command, reason string) (Receipt, error) {
	return d.changeRelease(ctx, c, nil, func(r *doc.ReleaseCase, entered time.Time) error {
		return r.Close(reason, c.Scope.ActorID, c.OccurredAt, entered)
	})
}

// ReviewReleases checks again the shipment's open cases under a live authorization (not used by the agent) and records
// a check when it no longer passes (二十 7); a case of a cancelled document with none live is closed. Subject is the
// shipment; none: the tenant's cases with a live authorization (FIN's credit changes name a debtor, not a shipment),
// at most 200. Each case is reviewed in a transaction of its own, under a command named by the review's and the case
// (the review of V2.154, H1 and M3): one case failing leaves the others reviewed; the first failure is answered.
func (d Deps) ReviewReleases(ctx context.Context, c Command) (Receipt, error) {
	if err := d.releasesReady(); err != nil {
		return Receipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	var ids []string
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		if c.Subject == "" {
			ids, err = d.Releases.Authorized(txCtx, c.Scope.TenantID, 200)
		} else {
			ids, err = d.Releases.OfShipments(txCtx, c.Scope.TenantID, []string{c.Subject})
		}
		return err
	})
	if err != nil {
		return Receipt{}, err
	}
	var touched []string
	var failed error
	for _, id := range ids {
		changed, err := d.reviewRelease(ctx, c, id)
		switch {
		case err != nil:
			failed = cmpError(failed, fmt.Errorf("release case %s: %w", id, err))
		case changed:
			touched = append(touched, id)
		}
	}
	return Receipt{CommandID: c.CommandID, SubjectID: strings.Join(touched, ","), NewRevision: 1}, failed
}

func cmpError(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// reviewRelease reviews one case: answers whether it recorded anything.
func (d Deps) reviewRelease(ctx context.Context, review Command, id string) (bool, error) {
	var r *doc.ReleaseCase
	if err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		r, _, err = d.Releases.Read(txCtx, review.Scope.TenantID, id)
		return err
	}); err != nil {
		return false, err
	}
	if r.State().Status != doc.ReleaseCaseOpen {
		return false, nil
	}
	var m *doc.Document
	if err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		m, _, err = d.Documents.Read(txCtx, review.Scope.TenantID, r.State().DocumentID)
		return err
	}); err != nil {
		return false, err
	}
	_, live := r.Live(review.OccurredAt)
	var check *doc.ReleaseCheck
	closing := false
	switch {
	case m.State().State == doc.StateCancelled && !live:
		closing = true
	case live:
		v, ok := m.Current()
		if !ok {
			return false, nil
		}
		got, err := d.releaseCheck(ctx, review.Scope, m, v, r, review.OccurredAt)
		if err != nil {
			return false, err
		}
		if got.Clear() || !r.Latest().Clear() { // only the change is recorded
			return false, nil
		}
		check = &got
	default:
		return false, nil
	}
	c := review
	c.CommandID, c.Subject = review.CommandID+":"+id, id
	c.Payload = struct {
		Review string
		Case   string
	}{review.CommandID, id}
	hash, entered, _, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return false, err
	}
	_, err = d.write(ctx, c, hash, "ReleaseCase", func(txCtx context.Context) (Receipt, aggregate, error) {
		x, revision, err := d.Releases.Load(txCtx, c.Scope.TenantID, id)
		if err != nil {
			return Receipt{}, nil, err
		}
		if closing {
			err = x.Close("the house document is cancelled", c.Scope.ActorID, c.OccurredAt, entered)
		} else {
			err = x.Check(*check, c.Scope.ActorID, c.OccurredAt, entered)
		}
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision, err = d.Releases.Save(txCtx, x, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{SubjectID: id, NewRevision: revision}, x, nil
	})
	return err == nil, err
}

// ReleaseCase reads a case.
func (r Reads) ReleaseCase(ctx context.Context, store ReleaseStore, tenant doc.TenantID, id string) (*doc.ReleaseCase, int64, error) {
	if tenant == "" || id == "" || store == nil {
		return nil, 0, ErrInvalidQuery
	}
	var x *doc.ReleaseCase
	var revision int64
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		x, revision, err = store.Read(txCtx, tenant, id)
		return err
	})
	return x, revision, err
}

// ReleaseCases reads the cases a list names.
func (r Reads) ReleaseCases(ctx context.Context, store ReleaseStore, tenant doc.TenantID, list func(context.Context) ([]string, error)) ([]*doc.ReleaseCase, []int64, error) {
	if tenant == "" || store == nil {
		return nil, nil, ErrInvalidQuery
	}
	var out []*doc.ReleaseCase
	var revisions []int64
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		ids, err := list(txCtx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			x, revision, err := store.Read(txCtx, tenant, id)
			if err != nil {
				return err
			}
			out, revisions = append(out, x), append(revisions, revision)
		}
		return nil
	})
	return out, revisions, err
}

// RenderReleaseSending renders a sending again, as it was recorded: the bytes its digest covers.
func (d Deps) RenderReleaseSending(ctx context.Context, tenant doc.TenantID, id string, no int) ([]byte, string, error) {
	if d.Releases == nil || d.ReleaseRenderer == nil {
		return nil, "", ErrMissingDependency
	}
	var r *doc.ReleaseCase
	if err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		r, _, err = d.Releases.Read(txCtx, tenant, id)
		return err
	}); err != nil {
		return nil, "", err
	}
	st := r.State()
	i := slices.IndexFunc(st.Sendings, func(s doc.ReleaseSending) bool { return s.No == no })
	if i < 0 {
		return nil, "", fmt.Errorf("%w: no sending %d", doc.ErrInvalidRelease, no)
	}
	s := st.Sendings[i]
	m, v, err := d.releaseDocument(ctx, tenant, st.DocumentID)
	if err != nil {
		return nil, "", err
	}
	a := st.Authorizations[s.AuthorizationNo-1]
	v = authorizedVersion(m, r, a, v)
	if s.Kind == doc.SendingInstruction {
		a.Revocation = nil
	} else if a.Revocation != nil {
		a.Revocation = &doc.ReleaseRevocation{Reason: a.Revocation.Reason, By: a.Revocation.By, At: a.Revocation.At}
	}
	a.EnteredAt = time.Time{}
	// the case as it stood when the sending was prepared: what the renderer prints of it does not change after
	pdf, template, err := d.ReleaseRenderer.RenderRelease(ReleaseRendering{Kind: s.Kind, Case: st, Authorization: a, Number: m.State().Number,
		Version: v.No, Content: v.Doc})
	return pdf, template, err
}
