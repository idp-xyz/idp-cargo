package api

import "context"

// DOC V2.90: what stands between a sea house bill and a bill that says what SEA now says. DOC reads it on demand from
// the document and SEA's latest OceanDocFacts of the document's movement, as the commands do, and stores nothing.

// Kinds of pending items.
const (
	// PendingHouseNotAllLoaded: a container carrying the house has no loading in SEA's facts, or they state no loading
	// at all. Blocks issue. For a bill already issued it is not raised: see PendingIssuedContentChanged.
	PendingHouseNotAllLoaded = "HOUSE_NOT_ALL_LOADED"
	// PendingSourceSuperseded: a draft, approved bill or amendment's draft was built on facts that are no longer SEA's
	// latest FINAL version. Refresh it. An issued bill does not have it.
	PendingSourceSuperseded = "SOURCE_SUPERSEDED"
	// PendingIssuedContentChanged: what SEA's latest FINAL facts now say of the house (the on-board date, the
	// containers or seal, the packs or weights, the voyage) differs from what the issued bill states; the message names
	// what. Open an amendment. An issued bill whose facts were finalized again with nothing changed for its house has
	// no item.
	PendingIssuedContentChanged = "ISSUED_CONTENT_CHANGED"
	// PendingHouseLeft: SEA has the document's house in another movement now (its container was rolled there, or it was
	// transferred), also while the facts of the document's own movement are not FINAL and still hold it (since V2.202),
	// or it is in none and not in those facts. A draft is refreshed onto the other movement, or cancelled; an issued bill
	// needs an amendment onto the other movement, or, its house in none, is cancelled. A container rolled within its
	// consolidation is followed without a name; a house transferred to another consolidation is not.
	PendingHouseLeft = "HOUSE_LEFT_MOVEMENT"
	// PendingSourceNotFinal: SEA's movement is open, its latest facts hold the house and SEA has it in no other movement. Wait for SEA's finalization.
	PendingSourceNotFinal = "SOURCE_NOT_FINAL"
)

// GetPendingItemsOfMovement lists the pending items of the sea house bills (HBL and house sea waybill, neither
// cancelled nor surrendered: a surrendered one has none) whose document names the SEA movement, in the order of their
// ids. A movement SEA has published no facts of (unknown, or never finalized) has no bill to list and answers an empty
// list.
type GetPendingItemsOfMovement struct{ TenantID, MovementID string }

// GetPendingItemsOfDocument lists the pending items of one document: none for a document that is not a sea house bill
// or is cancelled or surrendered. An unknown document yields ErrNotFound.
type GetPendingItemsOfDocument struct{ TenantID, DocumentID string }

// PendingItem is one pending item. Message says who does what; Blocking says whether the bill cannot be issued while it
// stands (always false for a bill already issued, which has no issue waiting).
type PendingItem struct {
	Kind       string
	DocumentID string
	ShipmentID string
	Number     string
	Message    string
	Blocking   bool
}

// PendingQueries is DOC's read side for pending items. It is read-only and writes nothing.
type PendingQueries interface {
	GetPendingItemsOfMovement(ctx context.Context, q GetPendingItemsOfMovement) ([]PendingItem, error)
	GetPendingItemsOfDocument(ctx context.Context, q GetPendingItemsOfDocument) ([]PendingItem, error)
}
