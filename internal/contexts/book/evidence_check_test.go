package book

import (
	"context"
	"errors"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/book/api"
)

type storedEvidence map[string][3]string // storage id -> sha256, media type, module

func (s storedEvidence) EvidenceFile(_ context.Context, _, id string) (string, string, string, bool, error) {
	f, ok := s[id]
	return f[0], f[1], f[2], ok, nil
}

// 验收标准_阶段8 九 4 (V2.161): with the evidence store, BOOK records a reference the store holds for BOOK with that
// SHA-256 and media type, and refuses any other; without a store it records a reference as given.
func TestBookChecksItsEvidence(t *testing.T) {
	sha := "aa" + string(make([]byte, 0))
	for len(sha) < 64 {
		sha += "a"
	}
	m := &Module{evidence: storedEvidence{"EV-1": {sha, "message/rfc822", "BOOK"}, "EV-2": {sha, "message/rfc822", "DOC"}}}
	ok := api.Evidence{StorageID: "EV-1", SHA256: sha, MediaType: "message/rfc822"}
	if err := m.evidenceStored(context.Background(), "T", ok); err != nil {
		t.Fatalf("a file stored for BOOK: %v", err)
	}
	for name, e := range map[string]api.Evidence{
		"not stored":       {StorageID: "mail/x.eml", SHA256: sha, MediaType: "message/rfc822"},
		"another module's": {StorageID: "EV-2", SHA256: sha, MediaType: "message/rfc822"},
		"another digest":   {StorageID: "EV-1", SHA256: "b" + sha[1:], MediaType: "message/rfc822"},
		"another type":     {StorageID: "EV-1", SHA256: sha, MediaType: "application/pdf"},
	} {
		if err := m.evidenceStored(context.Background(), "T", e); !errors.Is(err, api.ErrEvidenceUnknown) || !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (&Module{}).evidenceStored(context.Background(), "T", api.Evidence{StorageID: "mail/x.eml"}); err != nil {
		t.Fatalf("without a store: %v", err)
	}
}
