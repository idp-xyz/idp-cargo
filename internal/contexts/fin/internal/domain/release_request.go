package domain

import (
	"fmt"
	"slices"
	"time"
)

// The owner's nineteenth decision, M2 (V2.137; 验收标准_阶段5收尾_低项.md 五): since the seventeenth decision no carrier's
// document is asked before the carrier's invoice, so rule 八.8 (a ULD's cost is not changed to the whole consolidation to
// close the pool) is kept by a second person. Releasing an air consolidation's line of a ULD or of the loose cargo that
// was apportioned and whose scope holds no cargo now is asked for by one finance user (RequestRelease) and written by
// another (ConfirmRelease); any other release needs its reason alone.

var (
	// ErrReleaseToConfirm is a release that a second finance user confirms (since V2.137).
	ErrReleaseToConfirm = fmt.Errorf("fin: FIN_RELEASE_TO_CONFIRM: an apportioned ULD or loose line whose scope holds no cargo is released by two finance users: one asks, another confirms")
	// ErrReleaseConfirmer is the person who asked for a release confirming it (since V2.137).
	ErrReleaseConfirmer = fmt.Errorf("fin: FIN_RELEASE_CONFIRMER: the person who asked for a release does not confirm it; another finance user confirms")
)

// ReleaseRequest is a release of a line asked for by one finance user and waiting for another's confirmation: the line
// and its version it releases, the reason and the carrier's credit note if one was given, who asked and when, and once
// confirmed who confirmed and when (the release version names the request).
type ReleaseRequest struct {
	No               int
	LineNo           int
	LineVersion      int
	Reason           string
	CreditVoucher    string
	RequestedBy      string
	RequestedAt      time.Time
	EnteredAt        time.Time
	ConfirmedBy      string
	ConfirmedAt      time.Time
	ConfirmEnteredAt time.Time
}

// Open reports whether the request waits for its confirmation.
func (r ReleaseRequest) Open() bool { return r.ConfirmedAt.IsZero() }

// ReleaseNeedsConfirmation reports whether releasing line lineNo needs a second finance user: an air consolidation's
// line of a ULD or of the loose cargo, apportioned once, whose scope holds no cargo in PHY's basis now.
func (p *ConsolCostPool) ReleaseNeedsConfirmation(lineNo int, basis CostBasis) bool {
	if p.state.Mode != PoolModeAir || lineNo < 1 || lineNo > len(p.state.Lines) {
		return false
	}
	scope := p.state.Lines[lineNo-1].Scope()
	if !scope.part() || !p.apportionedOnce(lineNo) {
		return false
	}
	return !slices.ContainsFunc(basis.Houses, func(h HouseFacts) bool { return cargoIn(h, scope) })
}

// Release is ReleaseCostCredited as the command takes it: a line whose release needs a second finance user is refused,
// naming the way (RequestRelease, then ConfirmRelease by another).
func (p *ConsolCostPool) Release(lineNo, expected int, reason, voucher string, basis CostBasis, by string, at time.Time) error {
	if p.ReleaseNeedsConfirmation(lineNo, basis) {
		return fmt.Errorf("%w: cost line %d of %s was apportioned and its scope holds no cargo now (验收标准 八.8): ask for its release "+
			"(RequestPoolAccrualRelease) for another finance user to confirm (ConfirmPoolAccrualRelease)", ErrReleaseToConfirm, lineNo, p.state.Lines[lineNo-1].Scope())
	}
	return p.releaseCredited(lineNo, expected, reason, voucher, by, at)
}

// RequestRelease asks for the release of a line whose release needs a second finance user, at its latest version, with a
// reason (and the carrier's credit note when there is one); it answers the request's number. A line whose release
// needs no confirmation is released directly; a line with a request open at its version is not asked for again.
func (p *ConsolCostPool) RequestRelease(lineNo, expected int, reason, voucher string, basis CostBasis, by string, at time.Time) (int, error) {
	if err := p.open(by, at); err != nil {
		return 0, err
	}
	switch {
	case lineNo < 1 || lineNo > len(p.state.Lines) || !text(reason) || (voucher != "" && !text(voucher)):
		return 0, fmt.Errorf("%w: a release names a cost line of the pool and a reason (a credit note of at most 500 characters when given)", ErrInvalid)
	case !p.ReleaseNeedsConfirmation(lineNo, basis):
		return 0, fmt.Errorf("%w: cost line %d needs no confirmation to be released (it is not an apportioned ULD or loose line, or its scope holds "+
			"cargo): release it directly (ReleasePoolAccrual)", ErrInvalid, lineNo)
	}
	line := p.state.Lines[lineNo-1]
	if expected != len(line.Versions) {
		return 0, fmt.Errorf("%w: cost line %d is at version %d", ErrCostVersion, lineNo, len(line.Versions))
	}
	if status := p.LineStatus(lineNo); status == StatusMatched || status == StatusReleased {
		return 0, fmt.Errorf("%w: cost line %d is %s", ErrAccrualClosed, lineNo, status)
	}
	for _, r := range p.state.ReleaseRequests {
		if r.Open() && r.LineNo == lineNo && r.LineVersion == expected {
			return 0, fmt.Errorf("%w: release request %d asks for the release of cost line %d already (by %s); another finance user confirms it", ErrInvalid,
				r.No, lineNo, r.RequestedBy)
		}
	}
	r := ReleaseRequest{No: len(p.state.ReleaseRequests) + 1, LineNo: lineNo, LineVersion: expected, Reason: reason, CreditVoucher: voucher, RequestedBy: by,
		RequestedAt: at.UTC()}
	p.state.ReleaseRequests = append(p.state.ReleaseRequests, r)
	return r.No, nil
}

// ConfirmRelease writes the release a request asked for, by another finance user than the one who asked, while its line
// is still at the version asked for (else it is asked for again); the release version names the request, the reason
// and the credit note are the request's, and it is the confirmer's. It answers the line's new version.
func (p *ConsolCostPool) ConfirmRelease(no int, by string, at time.Time) (int, error) {
	if err := p.open(by, at); err != nil {
		return 0, err
	}
	if no < 1 || no > len(p.state.ReleaseRequests) {
		return 0, fmt.Errorf("%w: the pool has no release request %d", ErrInvalid, no)
	}
	r := &p.state.ReleaseRequests[no-1]
	switch {
	case !r.Open():
		return 0, fmt.Errorf("%w: release request %d was confirmed by %s", ErrInvalidTransition, no, r.ConfirmedBy)
	case by == r.RequestedBy:
		return 0, fmt.Errorf("%w: %s asked for release request %d", ErrReleaseConfirmer, by, no)
	case len(p.state.Lines[r.LineNo-1].Versions) != r.LineVersion:
		return 0, fmt.Errorf("%w: cost line %d is at version %d, not version %d that release request %d asked to release: ask for its release again",
			ErrCostVersion, r.LineNo, len(p.state.Lines[r.LineNo-1].Versions), r.LineVersion, no)
	}
	if err := p.releaseCredited(r.LineNo, r.LineVersion, r.Reason, r.CreditVoucher, by, at); err != nil {
		return 0, err
	}
	line := &p.state.Lines[r.LineNo-1]
	line.Versions[len(line.Versions)-1].ReleaseRequestNo = no
	r.ConfirmedBy, r.ConfirmedAt = by, at.UTC()
	p.storedPool.confirmed = append(p.storedPool.confirmed, no)
	return len(line.Versions), nil
}

// openReleaseRequests are the requests waiting for their confirmation whose line is still at the version asked for and
// not closed since (a final match closes it: the confirmation would be refused).
func (p *ConsolCostPool) openReleaseRequests() []ReleaseRequest {
	var out []ReleaseRequest
	for _, r := range p.state.ReleaseRequests {
		status := p.LineStatus(r.LineNo)
		if r.Open() && len(p.state.Lines[r.LineNo-1].Versions) == r.LineVersion && status != StatusMatched && status != StatusReleased {
			out = append(out, r)
		}
	}
	return out
}

// AddedReleaseRequests returns the requests written since the pool was loaded and the stored ones confirmed since.
func (p *ConsolCostPool) AddedReleaseRequests() (requests, confirmed []ReleaseRequest) {
	st := p.State()
	for _, no := range p.storedPool.confirmed {
		if no <= p.storedPool.requests {
			confirmed = append(confirmed, st.ReleaseRequests[no-1])
		}
	}
	return st.ReleaseRequests[p.storedPool.requests:], confirmed
}
