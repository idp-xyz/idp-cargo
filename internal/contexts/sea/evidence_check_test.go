package sea

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

type storedEvidence map[string][3]string // storage id -> sha256, media type, module

func (s storedEvidence) EvidenceFile(_ context.Context, _, id string) (string, string, string, bool, error) {
	f, ok := s[id]
	return f[0], f[1], f[2], ok, nil
}

// V2.183's review, M3: with the evidence store, SEA records a master bill's reference the store holds for SEA with that
// SHA-256 and media type, and refuses any other (a file never uploaded, BOOK's, another digest or type); without a store
// it records a reference as given.
func TestSeaChecksItsEvidence(t *testing.T) {
	sha := strings.Repeat("a", 64)
	m := &Module{evidence: storedEvidence{"EV-1": {sha, "application/pdf", "SEA"}, "EV-2": {sha, "application/pdf", "BOOK"}}}
	if err := m.evidenceStored(context.Background(), "T", api.Evidence{StorageID: "EV-1", SHA256: sha, MediaType: "application/pdf"}); err != nil {
		t.Fatalf("a file stored for SEA: %v", err)
	}
	for name, e := range map[string]api.Evidence{
		"not stored":       {StorageID: "mail/mbl.pdf", SHA256: sha, MediaType: "application/pdf"},
		"another module's": {StorageID: "EV-2", SHA256: sha, MediaType: "application/pdf"},
		"another digest":   {StorageID: "EV-1", SHA256: "b" + sha[1:], MediaType: "application/pdf"},
		"another type":     {StorageID: "EV-1", SHA256: sha, MediaType: "message/rfc822"},
	} {
		if err := m.evidenceStored(context.Background(), "T", e); !errors.Is(err, api.ErrEvidenceUnknown) || !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (&Module{}).evidenceStored(context.Background(), "T", api.Evidence{StorageID: "mail/mbl.pdf"}); err != nil {
		t.Fatalf("without a store: %v", err)
	}
}
