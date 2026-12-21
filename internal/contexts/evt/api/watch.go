package api

import (
	"context"
	"time"
)

// EVT V2.146: the worker's record of what it refreshed the exception cases for (验收标准_阶段6_跟踪与里程碑.md 六 V2.145
// 2): a module's event is refreshed once, and the subjects events named are checked on the worker's schedule until they
// are done. The platform's worker writes and reads it; it has no route.

// WatchedSubject is a consolidation or a shipment the worker checks.
type WatchedSubject struct {
	Kind string // SubjectConsolidation or SubjectShipment
	ID   string
}

// NoteEventRefreshed records that a module's event was refreshed for its subjects, at the worker's time: an event
// recorded already is not refreshed again; its subjects are watched until done.
type NoteEventRefreshed struct {
	TenantID  string
	EventID   string
	Source    string
	EventType string
	Subjects  []WatchedSubject
	At        time.Time
}

// EventRefreshed asks whether a module's event was refreshed already.
type EventRefreshed struct {
	TenantID string
	EventID  string
}

// NoteSubjectDone records that a watched subject is done at a time: every step of its view achieved or not applicable,
// and no case open. An event of it refreshed later watches it again.
type NoteSubjectDone struct {
	TenantID string
	Subject  WatchedSubject
	At       time.Time
}

// ListWatchedSubjects asks for a tenant's subjects the worker checks: named by an event refreshed since they were
// last done.
type ListWatchedSubjects struct {
	TenantID string
}

// CaseWatch is the worker's record.
type CaseWatch interface {
	NoteEventRefreshed(ctx context.Context, n NoteEventRefreshed) error
	EventRefreshed(ctx context.Context, q EventRefreshed) (bool, error)
	NoteSubjectDone(ctx context.Context, n NoteSubjectDone) error
	ListCheckTenants(ctx context.Context) ([]string, error)
	ListWatchedSubjects(ctx context.Context, q ListWatchedSubjects) ([]WatchedSubject, error)
}
