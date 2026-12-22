package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// CustomsArrangement says who files the export declaration of an order's shipments (the owner's thirty-third decision
// 1, V2.148): the forwarder arranges a customs broker, the customer files it, or none is needed. An order that records
// none has not decided yet. CUS opens a customs case for a shipment of an order that needs one.
type CustomsArrangement string

const (
	CustomsByBroker   CustomsArrangement = "BROKER"
	CustomsByExporter CustomsArrangement = "EXPORTER"
	CustomsNone       CustomsArrangement = "NONE"
)

// ExportCustoms is an order's export customs arrangement; BrokerPartyID names the broker we arrange, an ORG party in
// the CUSTOMS_BROKER role for the order's legal entity, and may stay empty until it is known. Only BROKER names one.
type ExportCustoms struct {
	Arrangement   CustomsArrangement
	BrokerPartyID string
}

func (c ExportCustoms) valid() bool {
	switch c.Arrangement {
	case CustomsByBroker:
		return c.BrokerPartyID == strings.TrimSpace(c.BrokerPartyID) && len(c.BrokerPartyID) <= 64
	case CustomsByExporter, CustomsNone:
		return c.BrokerPartyID == ""
	}
	return false
}

// ExportCustomsVersion is one version of an order's export customs arrangement. Every version after the first states
// its reason.
type ExportCustomsVersion struct {
	ExportCustoms
	Version   int64
	Reason    string
	ChangedBy string
	ChangedAt time.Time
	EnteredAt time.Time
}

// SetExportCustoms records the next version of the order's export customs arrangement, with a reason when it replaces
// one, until the order is cancelled or closed. A transport document's lock on the parties does not hold it: the
// arrangement is no party of the document.
func (o *CustomerOrder) SetExportCustoms(c ExportCustoms, reason, by string, at, entered time.Time) error {
	if err := o.open(); err != nil {
		return err
	}
	n := len(o.state.ExportCustomsVersions)
	reason = strings.TrimSpace(reason)
	if blank(by) || at.IsZero() || entered.IsZero() || utf8.RuneCountInString(reason) > maxText || (n > 0 && reason == "") {
		return ErrInvalidChange
	}
	if !c.valid() {
		return fmt.Errorf("%w: export customs %+v: BROKER may name the broker, EXPORTER and NONE name none", ErrInvalidChange, c)
	}
	if n > 0 && o.state.ExportCustomsVersions[n-1].ExportCustoms == c {
		return fmt.Errorf("%w: the export customs arrangement is unchanged", ErrInvalidChange)
	}
	v := ExportCustomsVersion{ExportCustoms: c, Version: int64(n) + 1, Reason: reason, ChangedBy: by, ChangedAt: at.UTC(), EnteredAt: entered.UTC()}
	o.state.ExportCustomsVersions = append(o.state.ExportCustomsVersions, v)
	e := o.event(eventExportCustomsSet, at)
	e.CustomsVersion = v.Version
	o.pending = append(o.pending, e)
	return nil
}

// ExportCustoms returns the order's current export customs arrangement; found is false while it records none.
func (o *CustomerOrder) ExportCustoms() (ExportCustomsVersion, bool) {
	if n := len(o.state.ExportCustomsVersions); n > 0 {
		return o.state.ExportCustomsVersions[n-1], true
	}
	return ExportCustomsVersion{}, false
}

// AddedExportCustoms returns the versions written since the order was recorded or restored.
func (o *CustomerOrder) AddedExportCustoms() []ExportCustomsVersion {
	return append([]ExportCustomsVersion(nil), o.state.ExportCustomsVersions[o.storedCustoms:]...)
}

func (o *CustomerOrder) restoreExportCustoms() error {
	s := &o.state
	s.ExportCustomsVersions = append([]ExportCustomsVersion(nil), s.ExportCustomsVersions...)
	for i, v := range s.ExportCustomsVersions {
		if v.Version != int64(i+1) || !v.valid() || blank(v.ChangedBy) || v.ChangedAt.IsZero() || (i > 0 && blank(v.Reason)) {
			return fmt.Errorf("%w: export customs version %d", ErrInvalidOrder, i+1)
		}
	}
	o.storedCustoms = len(s.ExportCustomsVersions)
	return nil
}
