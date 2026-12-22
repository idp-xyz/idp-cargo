package bootstrap

import (
	"context"
	"errors"
	"time"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// The revenue recognition date (V2.162; 验收标准_阶段8_费用余下与后台作业.md 十 1; the owner's thirty-ninth decision 1): at
// each check, the worker reads the timeline of the shipments of jobs still without a recognition date, a page of them a
// round in turn, and records the departure's date once it is achieved: an air house's first flight off (DEPARTED), a
// sea house loaded on board (LOADED_ON_BOARD), partly achieved counting. The date is the day in China time (UTC+8),
// the legal entities' for now (待会计确认). A later shut-out does not change it; the finance manager does, with a reason.

const recognitionsPerRound = 100

// recognitionTime is China time, in which the departure's day is taken.
var recognitionTime = time.FixedZone("CST", 8*3600)

// recognitionFIN is FIN as the worker records the departure's date.
type recognitionFIN = finapi.RevenueRecognitions

// departureStep is the timeline step of a job's departure, by the job's kind.
func departureStep(kind string) string {
	if kind == "SEA_EXPORT_LCL_HOUSE" {
		return evtapi.LoadedOnBoard
	}
	return evtapi.Departed
}

// departedOn answers the day a shipment's timeline says it departed, if it did.
func departedOn(view evtapi.MilestoneView, step string) (string, bool) {
	for _, m := range view.Milestones {
		if m.Code == step && (m.Status == evtapi.StatusAchieved || m.Status == evtapi.StatusPartiallyAchieved) && m.Actual != nil {
			return m.Actual.In(recognitionTime).Format(time.DateOnly), true
		}
	}
	return "", false
}

// recognizeRevenue records the departure's date of a page of the tenant's jobs awaiting it, from where the last round
// stopped; at the end it starts again.
func (w *CaseWorker) recognizeRevenue(ctx context.Context, tenant string) {
	if w.recognitions == nil || w.evt == nil {
		return
	}
	actor := w.as(ctx, tenant)
	after := w.recognitionAfter[tenant]
	jobs, err := w.recognitions.ListJobsAwaitingRecognition(actor, finapi.ListJobsAwaitingRecognition{TenantID: tenant, After: after,
		Limit: recognitionsPerRound})
	if err != nil {
		w.logger.Error("recognition: the jobs awaiting a date were not read", "tenant", tenant, "error", err)
		return
	}
	if w.recognitionAfter == nil {
		w.recognitionAfter = map[string]string{}
	}
	if len(jobs) < recognitionsPerRound {
		delete(w.recognitionAfter, tenant) // the end: the next round starts again
	} else {
		w.recognitionAfter[tenant] = jobs[len(jobs)-1].JobID
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		view, err := w.evt.GetShipmentMilestones(actor, evtapi.GetShipmentMilestones{TenantID: tenant, ShipmentID: j.ShipmentID})
		if errors.Is(err, evtapi.ErrNotFound) || errors.Is(err, evtapi.ErrRejected) {
			continue // no timeline for it (yet)
		}
		if err != nil {
			w.logger.Error("recognition: a timeline was not read", "tenant", tenant, "job", j.JobID, "error", err)
			continue
		}
		on, departed := departedOn(view, departureStep(j.Kind))
		if !departed {
			continue
		}
		_, err = w.recognitions.RecordRevenueRecognition(actor, finapi.RecordRevenueRecognition{CommandID: "job:recognition:" + j.JobID, TenantID: tenant,
			ActorID: WorkerActor, JobID: j.JobID, ExpectedRevision: j.Revision, RecognizedOn: on, OccurredAt: w.now().UTC().Truncate(time.Microsecond)})
		if err = ignore(err, finapi.ErrConflict, finapi.ErrIdempotencyConflict); err != nil {
			w.logger.Error("recognition: a date was not recorded; the next round tries again", "tenant", tenant, "job", j.JobID, "error", err)
		}
	}
}
