package doc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
)

type storedEvidence map[string][3]string // storage id -> sha256, media type, module

func (s storedEvidence) EvidenceFile(_ context.Context, _, id string) (string, string, string, bool, error) {
	f, ok := s[id]
	return f[0], f[1], f[2], ok, nil
}

// V2.186 (验收标准_阶段11_界面.md 十七 3): with the evidence store, DOC records a carrier document's evidence the store holds
// for DOC with that SHA-256 and media type, and refuses any other (a file never uploaded, SEA's, another digest or
// type); without a store it records a reference as given.
func TestDocChecksItsEvidence(t *testing.T) {
	sha := strings.Repeat("a", 64)
	m := &Module{evidence: storedEvidence{"EV-1": {sha, "application/pdf", "DOC"}, "EV-2": {sha, "application/pdf", "SEA"}}}
	if err := m.evidenceStored(context.Background(), "T", api.CarrierEvidence{StorageID: "EV-1", SHA256: sha, MediaType: "application/pdf"}); err != nil {
		t.Fatalf("a file stored for DOC: %v", err)
	}
	for name, e := range map[string]api.CarrierEvidence{
		"not stored":       {StorageID: "scan/mbl.pdf", SHA256: sha, MediaType: "application/pdf"},
		"another module's": {StorageID: "EV-2", SHA256: sha, MediaType: "application/pdf"},
		"another digest":   {StorageID: "EV-1", SHA256: "b" + sha[1:], MediaType: "application/pdf"},
		"another type":     {StorageID: "EV-1", SHA256: sha, MediaType: "image/png"},
	} {
		if err := m.evidenceStored(context.Background(), "T", e); !errors.Is(err, api.ErrEvidenceUnknown) || !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (&Module{}).evidenceStored(context.Background(), "T", api.CarrierEvidence{StorageID: "scan/mbl.pdf"}); err != nil {
		t.Fatalf("without a store: %v", err)
	}
}

// V2.192 (二十三 5): an agent's report whose evidence names a file of the store (EV-…) is refused unless the store holds it
// for DOC with that SHA-256; another reference, the agent's mail, is recorded as given.
func TestDocChecksAReportsEvidence(t *testing.T) {
	sha, ctx := strings.Repeat("a", 64), context.Background()
	ours, seas, never := "EV-"+strings.Repeat("1", 32), "EV-"+strings.Repeat("2", 32), "EV-"+strings.Repeat("3", 32)
	m := &Module{evidence: storedEvidence{ours: {sha, "application/pdf", "DOC"}, seas: {sha, "application/pdf", "SEA"}}}
	for _, ref := range []string{ours, " " + ours, "agent mail", "EV-1"} {
		if err := m.reportEvidenceStored(ctx, "T", ref, sha); err != nil {
			t.Errorf("%q: %v", ref, err)
		}
	}
	for ref, digest := range map[string]string{never: sha, seas: sha, ours: "b" + sha[1:]} {
		if err := m.reportEvidenceStored(ctx, "T", ref, digest); !errors.Is(err, api.ErrEvidenceUnknown) || !errors.Is(err, api.ErrRejected) {
			t.Errorf("%q with %q: %v", ref, digest, err)
		}
	}
	if err := (&Module{}).reportEvidenceStored(ctx, "T", never, sha); err != nil {
		t.Errorf("without a store: %v", err)
	}
}
