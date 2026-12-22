package domain

import "testing"

// V2.158's review, M2: two contents are the same apart from the facts' version when only that version and its digest
// differ; another movement, contract or field is a change.
func TestSameApartFromSourceVersion(t *testing.T) {
	a := Content{Kind: "HBL", DocumentID: "D-1", Number: "HBL-1", Vessel: "V", Source: SourceRef{Contract: "OceanDocFacts v1", MovementID: "OM-1", Version: 1, SHA256: "aa"}}
	b := a
	b.Source.Version, b.Source.SHA256 = 2, "bb"
	if !SameApartFromSourceVersion(a, b) {
		t.Fatal("only the version differs")
	}
	for name, change := range map[string]func(*Content){
		"the movement": func(c *Content) { c.Source.MovementID = "OM-2" },
		"the contract": func(c *Content) { c.Source.Contract = "AirDocFacts v1" },
		"the vessel":   func(c *Content) { c.Vessel = "W" },
		"a container":  func(c *Content) { c.Containers = []ShippedContainer{{}} },
	} {
		c := b
		change(&c)
		if SameApartFromSourceVersion(a, c) {
			t.Errorf("%s differs", name)
		}
	}
}
