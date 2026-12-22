//go:build integration

package bootstrap

import (
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

// The owner's stage 4 acceptance (验收标准_阶段4_执行中的异常.md, "验收标准"): scenarios 1 to 4, with the owner's figures,
// through the API alone, each person with the token of their job role; nothing written to the database and no module
// called in process. The walks are the ones the trial environment runs (cargo-api -walk-stage4); each scenario, and each
// way of scenario 2, in a tenant of its own.
func TestStage4ScenariosRunThroughTheAPIAlone(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	for _, s := range Stage4 {
		t.Run(s.Name, func(t *testing.T) {
			var out strings.Builder
			err := s.Run(srv.URL, uniqueTenant("stage4-"+s.Name+"-"), cfg, &out)
			t.Log("\n" + out.String())
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Stage 6, V2.143 (验收标准_阶段6_跟踪与里程碑.md 六, V2.143, 10): the milestones of both templates through the API
// alone, each person with the token of their job role; the walks the trial environment runs (cargo-api -walk-stage6).
func TestStage6WalksRunThroughTheAPIAlone(t *testing.T) {
	p := openPlatform(t)
	// with an evidence store: the walks upload the carriers' e-mails, which BOOK checks (V2.161)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, Evidence: evidence.Dir{Root: t.TempDir()}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	for _, s := range Stage6 {
		t.Run(s.Name, func(t *testing.T) {
			var out strings.Builder
			err := s.Run(srv.URL, uniqueTenant("stage6-"+s.Name+"-"), cfg, &out)
			t.Log("\n" + out.String())
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Stage 7, V2.148 onward (验收标准_阶段7_报关与舱单.md 六): customs through the API alone, each person with the token of
// their job role; the walks the trial environment runs (cargo-api -walk-stage7).
func TestStage7WalksRunThroughTheAPIAlone(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	for _, s := range Stage7 {
		t.Run(s.Name, func(t *testing.T) {
			var out strings.Builder
			err := s.Run(srv.URL, uniqueTenant("stage7-"+s.Name+"-"), cfg, &out)
			t.Log("\n" + out.String())
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The owner's stage 5 acceptance (验收标准_阶段5_打板与ULD.md 六 scenario 1, as 八 decided it): build-up, the load plan,
// the master's weights and the costs by ULD and loose, through the API alone, each person with the token of their job
// role; the walks the trial environment runs (cargo-api -walk-stage5).
func TestStage5ScenariosRunThroughTheAPIAlone(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	for _, s := range Stage5 {
		t.Run(s.Name, func(t *testing.T) {
			var out strings.Builder
			err := s.Run(srv.URL, uniqueTenant("stage5-"+s.Name+"-"), cfg, &out)
			t.Log("\n" + out.String())
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
