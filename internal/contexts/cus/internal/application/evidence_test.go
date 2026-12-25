package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
)

type storedEvidence map[string][3]string // storage id -> sha256, media type, module

func (s storedEvidence) EvidenceFile(_ context.Context, _, id string) (string, string, string, bool, error) {
	if s == nil {
		return "", "", "", false, errors.New("the store is down")
	}
	f, ok := s[id]
	return f[0], f[1], f[2], ok, nil
}

// V2.192 (验收标准_阶段11_界面.md 二十三 5): every CUS command that names evidence is refused when the reference is a storage
// id of a file the store does not hold for CUS with that SHA-256; a reference of another form is recorded as given, and
// so is every one without a store.
func TestCUSChecksItsEvidence(t *testing.T) {
	ctx, sha := context.Background(), strings.Repeat("a", 64)
	ours, bookings, never := "EV-"+strings.Repeat("1", 32), "EV-"+strings.Repeat("2", 32), "EV-"+strings.Repeat("3", 32)
	d := Deps{Evidence: storedEvidence{ours: {sha, "application/pdf", "CUS"}, bookings: {sha, "application/pdf", "BOOK"}}}
	commands := map[string]func(ref, sha string) any{
		"a capability's broker": func(ref, sha string) any {
			return api.RecordFilingCapability{Brokers: []api.CapabilityBroker{{EvidenceRef: "备案回执"}, {EvidenceRef: ref, EvidenceSHA256: sha}}}
		},
		"a supporting document": func(ref, sha string) any { return api.AddSupportingDocument{EvidenceRef: ref, EvidenceSHA256: sha} },
		"a hand-over's outcome": func(ref, sha string) any { return api.RecordHandOverOutcome{EvidenceRef: ref, EvidenceSHA256: sha} },
		"a customs receipt":     func(ref, sha string) any { return api.RecordCustomsReceipt{EvidenceRef: ref, EvidenceSHA256: sha} },
		"a change application": func(ref, sha string) any {
			return api.HandOverHouseManifest{Change: &api.ChangeApplication{EvidenceRef: ref, EvidenceSHA256: sha}}
		},
		"a manifest's outcome": func(ref, sha string) any { return api.RecordManifestOutcome{EvidenceRef: ref, EvidenceSHA256: sha} },
		"a manifest's receipt": func(ref, sha string) any { return api.RecordManifestReceipt{EvidenceRef: ref, EvidenceSHA256: sha} },
	}
	for name, cmd := range commands {
		for ref, digest := range map[string]string{ours: sha, " " + ours + " ": sha, "the broker's mail": "", "EV-1": sha, "": ""} {
			if err := d.evidenceStored(ctx, "T", cmd(ref, digest)); err != nil {
				t.Errorf("%s, %q: %v", name, ref, err)
			}
		}
		for ref, digest := range map[string]string{never: sha, bookings: sha, ours: "b" + sha[1:], ours + " ": ""} {
			if err := d.evidenceStored(ctx, "T", cmd(ref, digest)); !errors.Is(err, api.ErrEvidenceUnknown) {
				t.Errorf("%s, %q with %q: %v", name, ref, digest, err)
			}
		}
		if err := (Deps{}).evidenceStored(ctx, "T", cmd(never, sha)); err != nil {
			t.Errorf("%s, without a store: %v", name, err)
		}
		if err := (Deps{Evidence: storedEvidence(nil)}).evidenceStored(ctx, "T", cmd(ours, sha)); err == nil || errors.Is(err, api.ErrEvidenceUnknown) {
			t.Errorf("%s, the store down: %v", name, err)
		}
	}
	for name, cmd := range map[string]any{"a hand-over without a change application": api.HandOverHouseManifest{}, "a command that names none": api.OpenCustomsCase{},
		"an entrustment, whose digest alone is recorded": api.RecordEntrustment{Reference: never, EvidenceSHA256: sha}} {
		if err := d.evidenceStored(ctx, "T", cmd); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
