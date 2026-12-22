package bootstrap

import (
	"testing"

	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
)

// 验收标准_阶段8 九 1 (V2.161): the evidence store from the environment: a local directory, an S3 store with all its
// settings, or none; both, a relative directory or an S3 store missing a setting are refused.
func TestTheEvidenceStoreFromTheEnvironment(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	s3 := []string{"IDP_CARGO_EVIDENCE_S3_ENDPOINT", "https://oss.example.com", "IDP_CARGO_EVIDENCE_S3_BUCKET", "evidence",
		"IDP_CARGO_EVIDENCE_S3_REGION", "cn-east-1", "IDP_CARGO_EVIDENCE_S3_ACCESS_KEY", "AK", "IDP_CARGO_EVIDENCE_S3_SECRET_KEY", "SK"}
	if s, err := EvidenceStoreFromEnv(env()); s != nil || err != nil {
		t.Fatalf("none: %v %v", s, err)
	}
	if s, err := EvidenceStoreFromEnv(env("IDP_CARGO_EVIDENCE_DIR", "/srv/evidence")); err != nil || s != (evidence.Dir{Root: "/srv/evidence"}) {
		t.Fatalf("a directory: %v %v", s, err)
	}
	if s, err := EvidenceStoreFromEnv(env(s3...)); err != nil || s.(evidence.S3).Bucket != "evidence" {
		t.Fatalf("S3: %v %v", s, err)
	}
	for name, e := range map[string]func(string) string{
		"both":                 env(append([]string{"IDP_CARGO_EVIDENCE_DIR", "/srv/evidence"}, s3...)...),
		"a relative directory": env("IDP_CARGO_EVIDENCE_DIR", "evidence"),
		"S3 without a key":     env(s3[:8]...),
	} {
		if _, err := EvidenceStoreFromEnv(e); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
