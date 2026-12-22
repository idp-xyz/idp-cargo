package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func releaseCheck(results ...string) ReleaseCheck {
	c := ReleaseCheck{Version: 1}
	for i, cond := range ReleaseConditions {
		r := ResultPassed
		if i < len(results) && results[i] != "" {
			r = results[i]
		}
		c.Conditions = append(c.Conditions, ConditionCheck{Condition: cond, Result: r, Basis: "basis of " + cond})
	}
	return c
}

func at(h int) time.Time {
	return time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Add(time.Duration(h) * time.Hour)
}

func sending(agent string) ReleaseSending {
	return ReleaseSending{RecipientPartyID: agent, Channel: ChannelEmailPDF, Template: "IDP-REL-V1", PDFSHA256: strings.Repeat("ab", 32)}
}

func openRelease(t *testing.T, releaseType string, check ReleaseCheck) *ReleaseCase {
	t.Helper()
	count := 0
	if releaseType == ReleaseOriginals {
		count = 3
	}
	r, err := OpenReleaseCase("T", "REL-1", ReleaseFacts{DocumentID: "HBL-1", Kind: KindHBL, ShipmentID: "SH-1", LegalEntityID: "LE",
		ReleaseType: releaseType, OriginalCount: count}, check, "docs-1", at(1), at(1))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// 验收标准_阶段7 二十, DDD-028 to 032: a case blocked while a condition fails or is not known; authorized on a check that
// passes, not twice; the instruction's outcomes; the agent's release reported; a late revocation; checks again.
func TestTheReleaseCaseLifecycle(t *testing.T) {
	r := openRelease(t, ReleaseExpress, releaseCheck(ResultUnknown, "", "", ResultNotEnabled))
	if r.Phase(at(1)) != PhaseBlocked || !strings.Contains(strings.Join(r.Latest().Problems(), ";"), "CUSTOMS UNKNOWN") {
		t.Fatalf("customs not known: %s %v", r.Phase(at(1)), r.Latest().Problems())
	}
	// DDD-030: authorized while customs is not known: refused, its check recorded
	err := r.Authorize(releaseCheck(ResultUnknown), "agent-1", "Hamburg Import GmbH", time.Time{}, sending("agent-1"), "docs-1", at(2), at(2))
	if !errors.Is(err, ErrReleaseBlocked) {
		t.Fatalf("authorized while blocked: %v", err)
	}
	r = openRelease(t, ReleaseExpress, releaseCheck())
	if err = r.Authorize(releaseCheck("", "", "", ResultNotEnabled), "agent-1", "Hamburg Import GmbH", at(100), sending("other"), "docs-1", at(2), at(2)); !errors.Is(err, ErrInvalidRelease) {
		t.Fatalf("the instruction to another party: %v", err)
	}
	if err = r.Authorize(releaseCheck("", "", "", ResultNotEnabled), "agent-1", "Hamburg Import GmbH", at(100), sending("agent-1"), "docs-1", at(2), at(2)); err != nil {
		t.Fatal(err)
	}
	if r.Phase(at(3)) != PhaseAuthorized || len(r.State().Sendings) != 1 || r.State().Sendings[0].Status != DispatchPrepared {
		t.Fatalf("authorized: %s %+v", r.Phase(at(3)), r.State().Sendings)
	}
	if err = r.Authorize(releaseCheck(), "agent-1", "x", time.Time{}, sending("agent-1"), "docs-1", at(3), at(3)); !errors.Is(err, ErrReleaseInForce) {
		t.Fatalf("a second authorization in force: %v", err)
	}
	if err = r.Close("done", "docs-1", at(3), at(3)); !errors.Is(err, ErrReleaseInForce) {
		t.Fatalf("closed in force: %v", err)
	}
	// the instruction: SENT needs its reference; UNKNOWN then SENT; nothing after SENT
	if err = r.RecordSendingOutcome(1, DispatchSent, "", "docs-1", at(3), at(3)); !errors.Is(err, ErrInvalidRelease) {
		t.Fatalf("SENT without a reference: %v", err)
	}
	if err = r.RecordSendingOutcome(1, DispatchUnknown, "", "docs-1", at(3), at(3)); err != nil {
		t.Fatal(err)
	}
	if err = r.RecordSendingOutcome(1, DispatchSent, "mail 4711", "docs-1", at(4), at(4)); err != nil {
		t.Fatal(err)
	}
	if err = r.RecordSendingOutcome(1, DispatchFailed, "", "docs-1", at(4), at(4)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("after SENT: %v", err)
	}
	// DDD-031: the authorization is not the delivery; the agent's report is recorded as its fact
	// conditions changed: a later check that does not pass; the agent's release reported since spends the authorization
	// (二十二 1); then a late revocation (DDD-032), its notice prepared
	if err = r.Check(releaseCheck("", "", ResultFailed), "worker", at(5), at(5)); err != nil || r.Phase(at(5)) != PhaseConditionsChanged {
		t.Fatalf("conditions changed: %s %v", r.Phase(at(5)), err)
	}
	report := AgentReport{Kind: ReportReleased, DeliveredTo: "Hamburg Import GmbH", ReportedAt: at(5), EvidenceRef: "agent mail", EvidenceSHA256: strings.Repeat("cd", 32)}
	if err = r.RecordReport(report, "docs-1", at(6), at(6)); err != nil {
		t.Fatal(err)
	}
	if r.Phase(at(6)) != PhaseAuthorized || !r.Used(1) {
		t.Fatalf("spent: %s", r.Phase(at(6)))
	}
	if err = r.RecordReport(report, "docs-1", at(7), at(7)); !errors.Is(err, ErrInvalidRelease) {
		t.Fatalf("the same release reported twice: %v", err)
	}
	if err = r.Revoke("credit frozen", sending("agent-1"), "docs-1", at(8), at(8)); err != nil {
		t.Fatal(err)
	}
	a := r.State().Authorizations[0]
	if a.Revocation == nil || !a.Revocation.Late || r.Phase(at(8)) != PhaseRevoked || r.State().Sendings[1].Kind != SendingRevocation {
		t.Fatalf("a late revocation: %+v %s", a.Revocation, r.Phase(at(8)))
	}
	if err = r.Revoke("again", sending("agent-1"), "docs-1", at(9), at(9)); !errors.Is(err, ErrNoReleaseActive) {
		t.Fatalf("revoked twice: %v", err)
	}
	// checked again after the revocation: ready again
	if err = r.Check(releaseCheck("", "", "", ResultNotEnabled), "docs-1", at(9), at(9)); err != nil || r.Phase(at(9)) != PhaseReady {
		t.Fatalf("checked again: %s %v", r.Phase(at(9)), err)
	}
	if err = r.Check(releaseCheck(), "docs-1", at(8), at(8)); !errors.Is(err, ErrInvalidRelease) {
		t.Fatalf("dated before the last record: %v", err)
	}
	if err = r.Close("the consignee collected", "docs-1", at(10), at(10)); err != nil || r.Phase(at(10)) != PhaseClosed {
		t.Fatalf("closed: %v", err)
	}
	if err = r.Check(releaseCheck(), "docs-1", at(11), at(11)); !errors.Is(err, ErrReleaseClosed) {
		t.Fatalf("checked when closed: %v", err)
	}
	ch := r.Changed()
	if len(ch.Checks) != 4 || len(ch.Authorizations) != 1 || len(ch.Sendings) != 2 || len(ch.Reports) != 1 || !ch.Closed {
		t.Fatalf("changed: %+v", ch)
	}
}

// An authorization with a cut-off date expires; a check after it lets the case be authorized again. Originals
// surrendered at destination are reported once each.
func TestTheReleaseExpiresAndOriginalsAtDestination(t *testing.T) {
	r := openRelease(t, ReleaseOriginals, releaseCheck("", ResultFailed))
	original := AgentReport{Kind: ReportOriginalSurrendered, OriginalSerial: 2, ReportedAt: at(1), EvidenceRef: "agent scan", EvidenceSHA256: strings.Repeat("cd", 32)}
	if err := r.RecordReport(original, "docs-1", at(2), at(2)); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordReport(original, "docs-1", at(2), at(2)); !errors.Is(err, ErrInvalidRelease) {
		t.Fatalf("the same original twice: %v", err)
	}
	original.OriginalSerial = 4
	if err := r.RecordReport(original, "docs-1", at(2), at(2)); !errors.Is(err, ErrInvalidRelease) {
		t.Fatalf("an original the document does not have: %v", err)
	}
	if got := r.SurrenderedAtDestination(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("surrendered: %v", got)
	}
	if err := r.Authorize(releaseCheck(), "agent-1", "the holder of original 2", at(10), sending("agent-1"), "docs-1", at(3), at(3)); err != nil {
		t.Fatal(err)
	}
	if r.Phase(at(9)) != PhaseAuthorized || r.Phase(at(10)) != PhaseExpired {
		t.Fatalf("expiry: %s %s", r.Phase(at(9)), r.Phase(at(10)))
	}
	if err := r.Revoke("x", sending("agent-1"), "docs-1", at(11), at(11)); !errors.Is(err, ErrNoReleaseActive) {
		t.Fatalf("an expired one revoked: %v", err)
	}
	if err := r.Authorize(releaseCheck(), "agent-1", "the holder of original 2", time.Time{}, sending("agent-1"), "docs-1", at(11), at(11)); err != nil {
		t.Fatalf("authorized again after the expiry: %v", err)
	}
	released := AgentReport{Kind: ReportReleased, DeliveredTo: "x", ReportedAt: at(5), EvidenceRef: "mail", EvidenceSHA256: strings.Repeat("cd", 32)}
	if err := r.RecordReport(released, "docs-1", at(12), at(12)); !errors.Is(err, ErrInvalidRelease) {
		t.Fatalf("a release reported before its authorization: %v", err)
	}
}

// 二十二 1 and the review of V2.154 (H2, M4): an authorization is not in force before its time; a case whose release
// the agent reported closes without a revocation; a release the agent made under an earlier authorization, reported
// after its revocation, is recorded under it and makes that revocation late.
func TestASpentReleaseAndALateReport(t *testing.T) {
	r := openRelease(t, ReleaseExpress, releaseCheck())
	if err := r.Authorize(releaseCheck(), "agent-1", "x", time.Time{}, sending("agent-1"), "docs-1", at(2), at(2)); err != nil {
		t.Fatal(err)
	}
	if a := r.State().Authorizations[0]; a.InForce(at(1)) || !a.InForce(at(2)) {
		t.Fatal("in force before its time")
	}
	if err := r.Revoke("the bank recalled", sending("agent-1"), "docs-1", at(3), at(3)); err != nil {
		t.Fatal(err)
	}
	if err := r.Authorize(releaseCheck(), "agent-1", "x", time.Time{}, sending("agent-1"), "docs-1", at(4), at(4)); err != nil {
		t.Fatal(err)
	}
	late := AgentReport{Kind: ReportReleased, AuthorizationNo: 1, DeliveredTo: "x", ReportedAt: at(2), EvidenceRef: "agent mail", EvidenceSHA256: strings.Repeat("cd", 32)}
	if err := r.RecordReport(late, "docs-1", at(5), at(5)); err != nil {
		t.Fatal(err)
	}
	st := r.State()
	if !r.LateRevocation(st.Authorizations[0]) || st.Authorizations[0].Revocation.Late || r.Used(2) {
		t.Fatalf("the release under authorization 1 makes its revocation late: %+v", st.Reports)
	}
	if err := r.Close("x", "docs-1", at(6), at(6)); !errors.Is(err, ErrReleaseInForce) {
		t.Fatalf("closed while authorization 2 is live: %v", err)
	}
	released := AgentReport{Kind: ReportReleased, DeliveredTo: "x", ReportedAt: at(6), EvidenceRef: "agent mail", EvidenceSHA256: strings.Repeat("cd", 32)}
	if err := r.RecordReport(released, "docs-1", at(7), at(7)); err != nil {
		t.Fatal(err)
	}
	if err := r.Close("the consignee collected", "docs-1", at(8), at(8)); err != nil || r.Phase(at(8)) != PhaseClosed {
		t.Fatalf("a spent authorization closes without a revocation: %v", err)
	}
}

// The recheck of V2.154 (N1): an authorization is refused while the one before is in force at its time or at its entry:
// dated a few minutes ahead (within the record window's skew), past the earlier one's cut-off, it is refused while that
// one still holds at its entry; a close so dated likewise.
func TestAnAuthorizationAheadOfItsEntryDoesNotOverlap(t *testing.T) {
	r := openRelease(t, ReleaseExpress, releaseCheck())
	if err := r.Authorize(releaseCheck(), "agent-1", "x", at(5), sending("agent-1"), "docs-1", at(2), at(2)); err != nil {
		t.Fatal(err)
	}
	ahead, entry := at(5).Add(3*time.Minute), at(5).Add(-time.Minute)
	if err := r.Check(releaseCheck(), "docs-1", ahead, entry); err != nil {
		t.Fatal(err)
	}
	if err := r.Authorize(releaseCheck(), "agent-1", "x", time.Time{}, sending("agent-1"), "docs-1", ahead, entry); !errors.Is(err, ErrReleaseInForce) {
		t.Fatalf("authorization 1 holds at the entry: %v", err)
	}
	if err := r.Close("x", "docs-1", ahead, entry); !errors.Is(err, ErrReleaseInForce) {
		t.Fatalf("a close while authorization 1 holds at the entry: %v", err)
	}
}
