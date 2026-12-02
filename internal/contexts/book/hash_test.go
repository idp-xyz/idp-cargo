package book

import (
	"encoding/json"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// A command is hashed as its JSON: a capacity without ULDs serialises as it did before V2.119, so that a command
// committed before the upgrade and replayed after it answers its receipt.
func TestACapacityWithoutULDsHashesAsBefore(t *testing.T) {
	raw, err := json.Marshal(api.Capacity{Pieces: 30, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 1500}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "ULD") {
		t.Fatalf("a capacity without ULDs names them: %s", raw)
	}
	if raw, _ = json.Marshal(api.Capacity{ULDs: []api.CapacityULD{{Type: "PMC", Count: 2}}}); !strings.Contains(string(raw), `"ULDs":[{"Type":"PMC"`) {
		t.Fatalf("a capacity with ULDs: %s", raw)
	}
}
