package domain

import (
	"fmt"
	"time"
)

// V2.129 (验收标准 八.6a, 八.6c 2): one air consolidation, one MAWB, several bookings, each with several confirmed lines,
// whose cargo may fly on different flights. The movement links every booking of its consolidation that holds its MAWB;
// a house flies on the line of the booking FUL links it to.

// BookingLine is a confirmed capacity line of a booking with its flights.
type BookingLine struct {
	No       int
	Segments []Segment
}

// LinkLine is a line of a linked capacity version, with its flights.
type LinkLine struct {
	No       int
	Segments []Segment
}

// Unlink takes a booking off the movement (八.6b 2: before the MAWB is withdrawn from it), once no live house is on it.
type Unlink struct {
	BookingID string
	LinkNo    int // the booking's latest link it ends
	Reason    string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// line returns the segments of a line of the link.
func (l Link) line(no int) ([]Segment, bool) {
	for _, x := range l.Lines {
		if x.No == no {
			return x.Segments, true
		}
	}
	return nil, false
}

// First returns the flights of the link's first line.
func (l Link) First() []Segment {
	if len(l.Lines) == 0 {
		return nil
	}
	return l.Lines[0].Segments
}

// Linked returns the latest link of a booking the movement links now; false when it never linked it, or unlinked it
// since.
func (m *Movement) Linked(booking string) (Link, bool) {
	for i := len(m.state.Links) - 1; i >= 0; i-- {
		l := m.state.Links[i]
		if l.BookingID != booking {
			continue
		}
		for _, u := range m.state.Unlinks {
			if u.BookingID == booking && u.LinkNo >= l.No {
				return Link{}, false
			}
		}
		return l, true
	}
	return Link{}, false
}

// Bookings returns the bookings the movement links now, the MAWB's first.
func (m *Movement) Bookings() []Link {
	var out []Link
	seen := map[string]bool{}
	for _, l := range m.state.Links {
		if seen[l.BookingID] {
			continue
		}
		seen[l.BookingID] = true
		if current, ok := m.Linked(l.BookingID); ok {
			out = append(out, current)
		}
	}
	return out
}

// flightsOf returns the flights of a house's line: the line of the booking FUL links it to, in the capacity version the
// movement links now and that the house is on (none while it is not: stale, refreshed before Finalize), else (a house
// FUL linked to no line) the MAWB booking's first line.
func (m *Movement) flightsOf(e Entry) []Segment {
	if e.BookingID == "" {
		return m.Current().First()
	}
	if l, ok := m.Linked(e.BookingID); ok && l.CapacityVersion == e.CapacityVersion {
		if s, ok := l.line(e.Line); ok {
			return s
		}
	}
	return nil
}

// UnlinkBooking takes a booking off the movement when no live house is on it; the MAWB's booking stays (another MAWB is
// another movement).
func (m *Movement) UnlinkBooking(booking, reason, by string, at time.Time) error {
	if !m.open() {
		return ErrInvalidTransition
	}
	l, ok := m.Linked(booking)
	switch {
	case !ok:
		return fmt.Errorf("%w: booking %s is not linked", ErrInvalidBooking, booking)
	case booking == m.state.MAWB.BookingID:
		return fmt.Errorf("%w: booking %s gave the movement its MAWB", ErrInvalidBooking, booking)
	case !text(reason):
		return fmt.Errorf("%w: a reason", ErrInvalidChange)
	}
	for _, e := range m.Houses() {
		if e.BookingID == booking {
			return fmt.Errorf("%w: house %s is on booking %s", ErrInvalidBooking, e.ShipmentID, booking)
		}
	}
	if err := m.changeable(by, at); err != nil {
		return err
	}
	m.reopen(at)
	m.state.Unlinks = append(m.state.Unlinks, Unlink{BookingID: booking, LinkNo: l.No, Reason: reason, By: by, At: at.UTC()})
	m.record(eventUnlinked, at, "", 0, reason)
	m.pending[len(m.pending)-1].BookingID, m.pending[len(m.pending)-1].CapacityVersion = booking, l.CapacityVersion
	return nil
}

// AddedUnlinks returns the unlinks written since the movement was loaded.
func (m *Movement) AddedUnlinks() []Unlink { return m.state.Unlinks[m.unlinks:] }

// sameLine reports whether FUL's plan links the house to the booking line, at the capacity version, its entry flies on,
// and the movement links that version now (八.6d 2). A house associated before V2.129, which records no line, flies on
// the MAWB booking's current first line: it matches a plan linked to no line or to that one.
func (m *Movement) sameLine(e Entry, p Plan) bool {
	if e.BookingID == "" {
		current := m.Current()
		return p.BookingID == "" || (p.BookingID == current.BookingID && p.Line == 1 && p.CapacityVersion == current.CapacityVersion)
	}
	l, ok := m.Linked(e.BookingID)
	return ok && p.BookingID == e.BookingID && p.Line == e.Line && p.CapacityVersion == e.CapacityVersion && l.CapacityVersion == e.CapacityVersion
}
