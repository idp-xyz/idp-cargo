//go:build integration

package bootstrap

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
)

// 验收标准_阶段10_收尾余项.md 四 3 (V2.174): the walks of stage 10 through the API, with the evidence store the inbound
// messages are kept in, each walk in a tenant of its own.
func TestStage10Walks(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, Evidence: evidence.Dir{Root: t.TempDir()}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	for _, s := range Stage10 {
		t.Run(s.Name, func(t *testing.T) {
			var out strings.Builder
			err := s.Run(srv.URL, uniqueTenant("stage10-"+s.Name+"-"), cfg, &out)
			t.Log("\n" + out.String())
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
