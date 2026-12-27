// cargo-worker relays committed Outbox events to an HTTP sink and, since V2.146, refreshes the exception cases the
// events name (验收标准_阶段6_跟踪与里程碑.md 六 V2.145 2): each event once, at the worker's clock; and on a schedule,
// every consolidation or shipment an event named, until it is done. Delivery is at least once: consumers must
// deduplicate by event ID (the case refresh does, by EVT's record). Since V2.147 -tenants limits the refresh to some
// tenants (the trial environment's worker serves the tenant tried by hand; its walks refresh their own cases).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/bootstrap"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cargo-worker:", err)
		os.Exit(1)
	}
}

func run() error {
	schema := flag.String("schema", bentopg.DefaultSchema, "Bento schema that holds the outbox")
	sink := flag.String("sink", "", "HTTP endpoint that receives each event envelope as a JSON POST; empty: none")
	erp := flag.String("erp", "", "the ERP FIN's posting instructions are sent to: \"stub\" acknowledges each but one with the posting key STUB-REJECT (the trial's, V2.163, V2.194); \"http\" Cargo's ERP contract at IDP_CARGO_ERP_URL with IDP_CARGO_ERP_KEY (V2.173); empty: none, they stay pending")
	einvoice := flag.String("einvoice", "", "the e-invoice provider each debit note's fapiao is asked of: \"stub\" issues each (the trial's, V2.165); \"http\" Cargo's e-invoice contract at IDP_CARGO_EINVOICE_URL with IDP_CARGO_EINVOICE_KEY (V2.173); empty: none, fapiao are recorded by hand")
	refreshCases := flag.Bool("refresh-cases", true, "refresh the exception cases each event names, and on the schedule; run the subscriptions (V2.158) and try their failed events again")
	tenants := flag.String("tenants", "", "the tenants whose exception cases it refreshes and whose events its subscriptions handle, separated by commas, a name ending in * every tenant of its prefix (V2.166); empty: every tenant. The others' events are relayed without a refresh or a subscription")
	creditEvery := flag.Duration("credit-check-every", bootstrap.DefaultCreditCheckEvery, "how often a tenant's credit is checked for the automatic hold (V2.176); 0: at every check")
	enroll := flag.Bool("enroll-in-transit", false, "list the -tenants' consolidations neither reconciled nor cancelled in the scheduled checks, as their events would, and exit (V2.176: a database upgraded from before V2.146); -tenants names each tenant")
	checkEvery := flag.Duration("check-every", 5*time.Minute,
		"how often the exception cases of the subjects events named are checked at the worker's clock (the design's \"every few minutes\"), and the subscriptions' failed events tried again (V2.158); once a day, the reservations of dispatches left unsent 30 days expired (V2.159) and the personal data three years old purged (V2.160); 0: never, none of them")
	batch := flag.Int("batch", 10, "deliveries claimed per round")
	lease := flag.Duration("lease", time.Minute, "lease on a claimed batch; an unsettled delivery is re-claimed after it expires")
	poll := flag.Duration("poll", time.Second, "wait between claims while the outbox is idle")
	maxAttempts := flag.Uint("max-attempts", 50, "claims of one delivery before it is abandoned; keep well above -max-failures (Bento suggests 5x)")
	maxFailures := flag.Uint("max-failures", 10, "recorded publish failures before a delivery is abandoned")
	retryBase := flag.Duration("retry-base", time.Second, "delay after the first publish failure, doubled per failure")
	retryMax := flag.Duration("retry-max", 5*time.Minute, "upper bound for the retry delay")
	sinkTimeout := flag.Duration("sink-timeout", 5*time.Second, "timeout for one sink request")
	flag.Parse()
	dsn := os.Getenv("IDP_CARGO_POSTGRES_DSN")
	if *enroll && !*refreshCases { // the enrollment is the case worker's (the review's L3)
		return fmt.Errorf("cargo-worker: -enroll-in-transit needs -refresh-cases")
	}
	if dsn == "" || *sink == "" && !*refreshCases {
		return errors.New("IDP_CARGO_POSTGRES_DSN, and -sink or -refresh-cases, are required")
	}
	if *checkEvery < 0 {
		return errors.New("-check-every is not negative")
	}
	// A batch is sent one delivery at a time under one lease. If the lease can end before the last
	// delivery is sent, another worker re-claims deliveries that are still queued here.
	if time.Duration(*batch)*(*sinkTimeout) >= *lease {
		return errors.New("-lease must be longer than -batch × -sink-timeout")
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil)) // JSON, as cargo-api's (V2.197)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn, BentoSchema: *schema})
	if err != nil {
		return err
	}
	defer platform.Close()
	var worker *bootstrap.CaseWorker
	var publishers []eventing.Publisher
	if *refreshCases {
		var only []string
		for _, t := range strings.Split(*tenants, ",") {
			if t = strings.TrimSpace(t); t != "" {
				only = append(only, t)
			}
		}
		if worker, err = platform.CaseWorker(logger, only...); err != nil {
			return err
		}
		worker.WithCreditCheckEvery(*creditEvery)
		if *enroll { // V2.176: once, then exit
			if len(only) == 0 || strings.Contains(*tenants, "*") {
				return fmt.Errorf("cargo-worker: -enroll-in-transit: -tenants names each tenant, without *")
			}
			for _, t := range only {
				n, err := worker.EnrollInTransit(ctx, t) // the run's context: an interrupt stops it (the review's L3)
				if err != nil {
					return fmt.Errorf("cargo-worker: -enroll-in-transit %s: %w", t, err)
				}
				logger.Info("enrolled the consolidations in transit", "tenant", t, "enrolled", n)
			}
			return nil
		}
		switch *erp { // 验收标准_阶段8 十三之二 3: the stubs only where asked for
		case "":
		case "stub":
			worker.WithERP(bootstrap.StubERP{})
		case "http": // V2.173: Cargo's ERP contract (docs/api/erp-adapter.md), one tenant's
			p, err := bootstrap.HTTPProviderFromEnv(os.Getenv, "IDP_CARGO_ERP")
			if err == nil {
				err = bootstrap.ProviderTenant(only)
			}
			if err != nil {
				return fmt.Errorf("cargo-worker: -erp http: %w", err)
			}
			worker.WithERP(bootstrap.HTTPERP{HTTPProvider: p})
		default:
			return fmt.Errorf("cargo-worker: -erp %q: \"stub\" or \"http\"", *erp)
		}
		switch *einvoice {
		case "":
		case "stub":
			worker.WithEInvoice(bootstrap.StubEInvoice{})
		case "http": // V2.173: Cargo's e-invoice contract (docs/api/einvoice-adapter.md), one tenant's
			p, err := bootstrap.HTTPProviderFromEnv(os.Getenv, "IDP_CARGO_EINVOICE")
			if err == nil {
				err = bootstrap.ProviderTenant(only)
			}
			if err != nil {
				return fmt.Errorf("cargo-worker: -einvoice http: %w", err)
			}
			worker.WithEInvoice(bootstrap.HTTPEInvoice{HTTPProvider: p})
		default:
			return fmt.Errorf("cargo-worker: -einvoice %q: \"stub\" or \"http\"", *einvoice)
		}
		publishers = append(publishers, worker)
	}
	relay, err := platform.Relay(bootstrap.RelayConfig{
		SinkURL:        *sink,
		Publishers:     publishers,
		Batch:          *batch,
		LeaseFor:       *lease,
		PublishTimeout: *sinkTimeout,
		MaxAttempts:    uint32(*maxAttempts),
		MaxFailures:    uint32(*maxFailures),
		RetryBase:      *retryBase,
		RetryMax:       *retryMax,
		IdleWait:       *poll,
		Logger:         logger,
	})
	if err != nil {
		return err
	}
	logger.Info("relaying outbox", "schema", *schema, "sink", *sink, "refresh-cases", *refreshCases, "tenants", *tenants, "check-every", checkEvery.String(), "lease", lease.String())
	if worker != nil && *checkEvery > 0 {
		go schedule(ctx, worker, *checkEvery, logger)
	}
	if err = relay.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	logger.Info("stopped")
	return nil
}

// schedule checks the watched subjects' exception cases at once and then every interval until ctx ends; a round's
// failure is logged.
func schedule(ctx context.Context, worker *bootstrap.CaseWorker, every time.Duration, logger *slog.Logger) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := worker.Sweep(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("exception cases: the scheduled check failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
