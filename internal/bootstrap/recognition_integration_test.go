//go:build integration

package bootstrap

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 验收标准_阶段8_费用余下与后台作业.md 十 1 (V2.162): after the first day of the air world (the houses' first flight off),
// the worker records each house's job's revenue recognition date, the day its timeline says it departed, in China time;
// once: a second round records nothing more.
func TestTheWorkerRecordsTheDepartureDateV2162(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("recognition-")
	var out strings.Builder
	if err = (Stage4Walk{Name: "recognition", run: func(w *Walk) {
		w.airWorld(false, airHouses[:2]...)
		w.dayOne()
	}}).Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	worker, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	worker.recognizeRevenue(context.Background(), tenant)
	m, err := p.contexts(margins{})
	if err != nil {
		t.Fatal(err)
	}
	reader := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "reader", Permissions: []string{"fin:*", "evt:Read"}})
	for _, house := range []string{airHouses[0].id, airHouses[1].id} {
		job, err := m.fin.GetFreightJob(reader, finapi.GetFreightJob{TenantID: tenant, JobID: "JOB-" + house})
		if err != nil {
			t.Fatal(err)
		}
		view, err := m.evt.GetShipmentMilestones(reader, evtapi.GetShipmentMilestones{TenantID: tenant, ShipmentID: house})
		if err != nil {
			t.Fatal(err)
		}
		want, departed := departedOn(view, evtapi.Departed)
		if !departed || len(job.Recognitions) != 1 || job.Recognitions[0].On != want || job.Recognitions[0].Source != "DEPARTURE" ||
			job.Recognitions[0].RecordedBy != WorkerActor {
			t.Fatalf("%s: %+v, the timeline's day %q (%v)", house, job.Recognitions, want, departed)
		}
	}
	worker.now = func() time.Time { return time.Now().Add(time.Hour) }
	worker.recognizeRevenue(context.Background(), tenant)
	if job, _ := m.fin.GetFreightJob(reader, finapi.GetFreightJob{TenantID: tenant, JobID: "JOB-" + airHouses[0].id}); len(job.Recognitions) != 1 {
		t.Fatalf("a second round: %+v", job.Recognitions)
	}
}
