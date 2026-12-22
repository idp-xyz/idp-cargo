package application

import (
	"errors"
	"strings"
	"testing"
)

// Review finding 9 (V2.148): what a case takes from its shipment's orders. An order that records no arrangement makes
// the filer the command's to state (七.4); orders that record different ones are refused; what the command gives must
// agree with what the orders record.
func TestAgreedWithTheOrders(t *testing.T) {
	for name, tc := range map[string]struct {
		given     string
		recorded  []string
		undecided bool
		want      string
		code      string
	}{
		"taken from the orders":                 {recorded: []string{"BROKER"}, want: "BROKER"},
		"given, as the orders record":           {given: "BROKER", recorded: []string{"BROKER"}, want: "BROKER"},
		"given against the orders":              {given: "EXPORTER", recorded: []string{"BROKER"}, code: "CUS_FILER_MISMATCH"},
		"orders that disagree":                  {recorded: []string{"BROKER", "EXPORTER"}, code: "CUS_ORDERS_DISAGREE"},
		"orders that record none":               {code: "CUS_NO_FILER"},
		"one order recording none, not given":   {recorded: []string{"BROKER"}, undecided: true, code: "CUS_NO_FILER"},
		"one order recording none, given":       {given: "BROKER", recorded: []string{"BROKER"}, undecided: true, want: "BROKER"},
		"given while no order records anything": {given: "EXPORTER", undecided: true, want: "EXPORTER"},
	} {
		got, err := agreed("filer", tc.given, tc.recorded, tc.undecided, "name the filer")
		if tc.code != "" {
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), tc.code) {
				t.Errorf("%s: %q %v, want %s", name, got, err, tc.code)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: %q %v, want %s", name, got, err, tc.want)
		}
	}
}
