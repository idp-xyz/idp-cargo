package bootstrap

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// The three-year purge of personal data (V2.160; 验收标准_阶段8_费用余下与后台作业.md 八; the owner's thirty-ninth decision
// 8): once a day for each tenant, the worker has each context purge a batch of what it recorded three years ago or more,
// on the database's clock: the reads of contacts and VGM signatories logged (COM, ORG, SEA), the contacts of DOC's
// dispatches, and the contact keys of ORG's transfer register. Each batch purged is logged in the platform's purge log,
// without personal data. A round that came across a failure is logged and tried again an hour later; one that left a
// backlog (a kind's batches all full) goes on at the next check.

const (
	purgeEvery   = 24 * time.Hour
	purgeBatch   = 500
	purgeBatches = 10 // of each kind a round; a kind with more is finished in the next rounds, every few minutes
)

// purgeSources are the contexts' purges.
type purgeSources struct {
	com   comapi.ContactAccessPurge
	org   orgapi.PersonalDataPurge
	sea   seaapi.SignatoryAccessPurge
	doc   docapi.DispatchPurge
	log   purgeLog
	reads readPurge // V2.168: the read log
	// requests are the personal data requests closed three years ago (V2.172)
	requests readPurge
	people   readPurge // the people not seen for three years (V2.199)
}

// readPurge is the platform's read log, as the worker purges it.
type readPurge interface {
	Purge(ctx context.Context, tenant string, limit int) (int, error)
}

// purgeLog is the platform's purge log, as the worker writes it.
type purgeLog interface {
	Record(ctx context.Context, tenant, module, kind string, rows int) error
}

// PurgeLog writes the platform's purge log (cargo_platform.purge_run), each batch in a transaction of its own.
type PurgeLog struct{ DB *bentopg.DB }

// Record logs a batch purged; the database stamps the time.
func (l PurgeLog) Record(ctx context.Context, tenant, module, kind string, rows int) error {
	return bento.TenantTransactor{DB: l.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := l.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		_, err = e.Exec(txCtx, `INSERT INTO cargo_platform.purge_run (tenant_id,context,kind,rows,at) VALUES ($1,$2,$3,$4,now())`, tenant, module, kind, rows)
		return err
	})
}

// purgePersonalData runs the tenant's purge once a day: of each kind, batches until one comes short, at most
// purgeBatches a round; the day is done when every kind came short.
func (w *CaseWorker) purgePersonalData(ctx context.Context, tenant string) {
	p := w.purge
	if p == nil || p.log == nil {
		return
	}
	now := w.now()
	if last, ok := w.purged[tenant]; ok && now.Sub(last) < purgeEvery {
		return
	}
	actor := w.as(ctx, tenant)
	unfinished, failed := false, false
	// run purges batches of a kind; purge answers the rows and whether the batch was full
	run := func(module, kind string, purge func() (int, bool, error)) {
		for range purgeBatches {
			if ctx.Err() != nil {
				unfinished = true
				return
			}
			rows, full, err := purge()
			if err == nil && rows > 0 {
				err = p.log.Record(ctx, tenant, module, kind, rows)
			}
			if err != nil {
				failed = true
				w.logger.Error("purge: a batch failed; the round is tried again in an hour", "tenant", tenant, "context", module, "kind", kind, "error", err)
				return
			}
			if !full {
				return
			}
		}
		unfinished = true
	}
	full := func(n, limit int, err error) (int, bool, error) { return n, err == nil && n >= limit, err }
	if p.com != nil {
		run("COM", "order_contact_access", func() (int, bool, error) {
			n, err := p.com.PurgeContactAccessLog(actor, comapi.PurgeAccessLog{TenantID: tenant, Limit: purgeBatch})
			return full(n, purgeBatch, err)
		})
	}
	if p.org != nil {
		run("ORG", "party_contact_access", func() (int, bool, error) {
			n, err := p.org.PurgeContactAccessLog(actor, orgapi.PurgePersonalData{TenantID: tenant, Limit: purgeBatch})
			return full(n, purgeBatch, err)
		})
		run("ORG", "contact_transfer_reservation", func() (int, bool, error) {
			r, err := p.org.PurgeTransferRegister(actor, orgapi.PurgePersonalData{TenantID: tenant, Limit: purgeBatch})
			return r.Keys, err == nil && r.Year != 0, err // a year purged: the next may be due too
		})
	}
	if p.sea != nil {
		run("SEA", "vgm_signatory_access", func() (int, bool, error) {
			n, err := p.sea.PurgeSignatoryAccessLog(actor, seaapi.PurgeAccessLog{TenantID: tenant, Limit: purgeBatch})
			return full(n, purgeBatch, err)
		})
	}
	if p.doc != nil {
		run("DOC", "dispatch_contact", func() (int, bool, error) {
			r, err := p.doc.PurgeDispatchContacts(actor, docapi.PurgeDispatchContacts{TenantID: tenant, Limit: 100})
			return r.Rows, err == nil && r.Subjects >= 100, err
		})
	}
	if p.reads != nil { // V2.168: the reads logged three years ago
		run("PLATFORM", "read_log", func() (int, bool, error) {
			n, err := p.reads.Purge(ctx, tenant, purgeBatch)
			return full(n, purgeBatch, err)
		})
	}
	if p.requests != nil { // V2.172: the personal data requests closed three years ago
		run("PLATFORM", "personal_data_request", func() (int, bool, error) {
			n, err := p.requests.Purge(ctx, tenant, purgeBatch)
			return full(n, purgeBatch, err)
		})
	}
	if p.people != nil {
		run("PLATFORM", "person", func() (int, bool, error) {
			n, err := p.people.Purge(ctx, tenant, purgeBatch)
			return full(n, purgeBatch, err)
		})
	}
	if w.purged == nil {
		w.purged = map[string]time.Time{}
	}
	switch {
	case failed: // in an hour, not at every check (the review's L2)
		w.purged[tenant] = now.Add(time.Hour - purgeEvery)
	case !unfinished:
		w.purged[tenant] = now
	}
}
