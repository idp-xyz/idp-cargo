package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The month end's reads for people (V2.194; 验收标准_阶段11_界面.md 二十五 1, 5): a page of the posting instructions, and what
// a legal entity posts to. An instruction tells costs: its list is "fin:ReadProfit", the subjects' "fin:Read".

// PostingUnansweredAfter is how long an instruction may wait SENT for the ERP's answer before somebody looks at it
// (V2.173 五之二 M3).
const PostingUnansweredAfter = 4 * time.Hour

// What an instruction waits for a person to do.
const (
	PostingToReissue        = "TO_REISSUE"         // rejected, and not issued again
	PostingWaitingForPeriod = "WAITING_FOR_PERIOD" // pending, without an open month to post in
	PostingUnanswered       = "UNANSWERED"         // sent longer ago than PostingUnansweredAfter
	PostingAnyAttention     = "ANY"                // any of these, asked for in a list
)

// ListPostingInstructionSummaries asks for posting instructions: of a legal entity, a kind, a status, sent in a period
// (YYYY-MM), of a source (its reference begins so), dated from From to To (civil dates, both included, either left out),
// or the ones that wait for a person (Attention).
type ListPostingInstructionSummaries struct {
	TenantID      string
	LegalEntityID string
	Kind          string
	Status        string
	Period        string
	Source        string
	Attention     string
	From          string
	To            string
	After         string
	Limit         int
}

// PostingInstructionSummary is an instruction's row: Total is what it posts to each side, in the functional currency;
// Attention what it waits for a person to do, empty when nothing.
type PostingInstructionSummary struct {
	InstructionID string
	LegalEntityID string
	Kind          string
	SourceRef     string
	BusinessDate  string
	Total         kernel.Money
	Status        string
	StatusAt      time.Time
	Period        string
	ERPReference  string
	Reason        string
	Attention     string
	CreatedAt     time.Time
}

// PostingInstructionList is a page of instructions; Next is the After of the next page, empty on the last.
type PostingInstructionList struct {
	Items []PostingInstructionSummary
	Next  string
}

// ListPostingSubjects asks for what a legal entity posts to.
type ListPostingSubjects struct{ TenantID, LegalEntityID string }

// PostingSubject is what a legal entity posts to: one of its own accounts ("@RECEIVABLE"…), or a charge code's revenue or
// cost. Lines counts the charge lines of its jobs not cancelled that have that side, so that a subject with lines and
// without a key is one whose instructions cannot be written. The key is the latest version's; Version is 0 without one.
type PostingSubject struct {
	Subject    string
	Lines      int
	Version    int
	PostingKey string
	SetBy      string
	SetAt      time.Time
}

// PostingListQueries are FIN's month end reads for people (V2.194).
type PostingListQueries interface {
	ListPostingInstructionSummaries(context.Context, ListPostingInstructionSummaries) (PostingInstructionList, error)
	ListPostingSubjects(context.Context, ListPostingSubjects) ([]PostingSubject, error)
}
