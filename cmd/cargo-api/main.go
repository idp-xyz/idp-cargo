// cargo-api serves Cargo's HTTP API (paths under /v1, RFC 9457 problems). Every /v1 request carries a bearer token.
// Since V2.167 (验收标准_阶段9_试点前.md 二) the identity platform's tokens are taken when IDP_CARGO_OIDC_ISSUER,
// IDP_CARGO_OIDC_AUDIENCE and IDP_CARGO_OIDC_JWKS_URL are set: RS256 or ES256 by its JWK set, the tenant and the roles
// from its claims (IDP_CARGO_OIDC_TENANT_CLAIM, IDP_CARGO_OIDC_ROLES_CLAIM), the roles' permissions from the role policy
// (IDP_CARGO_POLICY_FILE, else the platform's roles). Development tokens, HS256-signed with the key in
// IDP_CARGO_API_TOKEN_KEY (base64, 32 bytes or more), are taken only with -dev-tokens, for development, the trial and
// tests: whoever holds the key can sign any tenant, actor and permission. Without either the server does not start.
// -mint-token prints a development token and exits; -print-policy prints the default roles as a policy file (V2.197).
// -walk-stage4 walks
// the owner's scenarios of stage 4 through a running cargo-api (V2.117), each in a tenant named after -tenant, and exits;
// -walk-stage5 those of stage 5 (V2.132); -walk-stage6 the walks of stage 6 (V2.143); -walk-stage7 those of stage 7 (V2.148);
// -walk-stage8 those of stage 8 (V2.166), whose steps wait for the worker serving their tenants.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/bootstrap"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "cargo-api:", err)
		os.Exit(1)
	}
}

type options struct {
	addr, schema, issuer, audience string
	marginFloorBP, discountBP      int
	shutdown                       time.Duration
	mint, devTokens, docs          bool
	printPolicy                    bool
	uiDir                          string
	mintTenant, mintActor          string
	mintPermissions, mintRoles     string
	mintTTL                        time.Duration
	walkStage4                     string
	walkStage5                     string
	walkStage6                     string
	walkStage7                     string
	walkStage8                     string
	walkStage9                     string
	walkStage10                    string
}

func parse(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("cargo-api", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.addr, "addr", "127.0.0.1:8080", "listen address (port 0: any free port, logged as serving)")
	fs.StringVar(&o.schema, "schema", bentopg.DefaultSchema, "Bento schema")
	fs.StringVar(&o.issuer, "token-issuer", "idp-cargo-dev", "issuer (iss) a token must name")
	fs.StringVar(&o.audience, "token-audience", "idp-cargo-api", "audience (aud) a token must name")
	fs.IntVar(&o.marginFloorBP, "margin-floor-bp", 2000, "RATE: a quote's margin floor, basis points of its sell total, for every legal entity")
	fs.IntVar(&o.discountBP, "rate-card-discount-bp", 0, "RATE: how far below the rated sell an overridden line may sell without approval, basis points")
	fs.DurationVar(&o.shutdown, "shutdown-timeout", 15*time.Second, "time for requests in flight on SIGTERM")
	fs.BoolVar(&o.devTokens, "dev-tokens", false, "accept development tokens (HS256, shared key) and open POST /dev/sessions and the /docs page: never in production, never behind a proxy")
	fs.StringVar(&o.uiDir, "ui-dir", "", "serve the built web UI from this directory on the API's origin (V2.178)")
	fs.BoolVar(&o.docs, "docs", false, "serve the Swagger page at /docs (its assets come from unpkg): for development")
	fs.BoolVar(&o.printPolicy, "print-policy", false, "print the default roles as a role policy file (IDP_CARGO_POLICY_FILE), to start a deployment's own from, and exit")
	fs.BoolVar(&o.mint, "mint-token", false, "print a development token for -tenant, -actor and -permissions and exit")
	fs.StringVar(&o.mintTenant, "tenant", "", "-mint-token: the tenant")
	fs.StringVar(&o.mintActor, "actor", "", "-mint-token: the actor (subject)")
	fs.StringVar(&o.mintPermissions, "permissions", "", "-mint-token: comma-separated permissions, such as rate:Read,rate:MaintainChargeCodes")
	fs.StringVar(&o.mintRoles, "role", "", "-mint-token: comma-separated job roles whose default permissions the token carries (ops, warehouse, docs, finance, finance-manager, privacy, admin, consultant, compliance)")
	fs.DurationVar(&o.mintTTL, "ttl", time.Hour, "-mint-token: lifetime")
	fs.StringVar(&o.walkStage4, "walk-stage4", "", "walk the owner's stage 4 scenarios through the cargo-api at this URL, each in the tenant -tenant-<scenario>, and exit")
	fs.StringVar(&o.walkStage5, "walk-stage5", "", "walk the owner's stage 5 scenarios through the cargo-api at this URL, each in the tenant -tenant-<scenario>, and exit")
	fs.StringVar(&o.walkStage6, "walk-stage6", "", "walk stage 6 (the milestones) through the cargo-api at this URL, each walk in the tenant -tenant-<walk>, and exit")
	fs.StringVar(&o.walkStage7, "walk-stage7", "", "walk stage 7 (customs) through the cargo-api at this URL, each walk in the tenant -tenant-<walk>, and exit")
	fs.StringVar(&o.walkStage10, "walk-stage10", "", "walk stage 10 (a person's request from its opening to the copy, a carrier's booking replies through the inbound connection) through the cargo-api at this URL, each walk in the tenant -tenant-<walk>, and exit")
	fs.StringVar(&o.walkStage9, "walk-stage9", "", "walk stage 9 (a carrier's events through the inbound connection to the timeline, who may read what) through the cargo-api at this URL, each walk in the tenant -tenant-<walk>, which a worker serves, and exit")
	fs.StringVar(&o.walkStage8, "walk-stage8", "", "walk stage 8 (charges settled, postings, the ERP and e-invoices) through the cargo-api at this URL, each walk in the tenant -tenant-<walk>, which a worker serves, and exit")
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() != 0 {
		return options{}, fmt.Errorf("unexpected arguments %q", fs.Args())
	}
	return o, nil
}

func tokenKey(getenv func(string) string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(getenv("IDP_CARGO_API_TOKEN_KEY"))
	if err != nil || len(key) < 32 {
		return nil, errors.New("IDP_CARGO_API_TOKEN_KEY must be base64 of 32 bytes or more")
	}
	return key, nil
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	o, err := parse(args)
	if err != nil {
		return err
	}
	if o.printPolicy { // V2.197
		return bootstrap.WriteDefaultRolePolicy(stdout)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	idp, readKeys, err := bootstrap.IdentityPlatformFromEnv(getenv, logger)
	if err != nil {
		return err
	}
	walking := o.walkStage4 != "" || o.walkStage5 != "" || o.walkStage6 != "" || o.walkStage7 != "" || o.walkStage8 != "" || o.walkStage9 != "" || o.walkStage10 != ""
	var key []byte
	if o.devTokens || o.mint || walking { // development tokens: never in production (验收标准_阶段9 二 4)
		if key, err = tokenKey(getenv); err != nil {
			return err
		}
	}
	cfg := bootstrap.APIConfig{Platform: idp, TokenKey: key, TokenIssuer: o.issuer, TokenAudience: o.audience, MarginFloorBP: o.marginFloorBP,
		RateCardDiscountBP: o.discountBP, UIDir: o.uiDir, Docs: o.docs || o.devTokens}
	if cfg.UI, err = bootstrap.UISettingsFromEnv(getenv); err != nil {
		return err
	}
	if cfg.Evidence, err = bootstrap.EvidenceStoreFromEnv(getenv); err != nil {
		return err
	}
	if cfg.RateLimit, err = bootstrap.RateLimitFromEnv(getenv); err != nil { // V2.168
		return err
	}
	if o.mint {
		var perms, roles []string
		if o.mintPermissions != "" {
			perms = strings.Split(o.mintPermissions, ",")
		}
		if o.mintRoles != "" {
			roles = strings.Split(o.mintRoles, ",")
		}
		if len(roles) > 0 && len(perms) == 0 { // the token names its roles for the UI (V2.178)
			token, _, err := bootstrap.MintDevSession(cfg, o.mintTenant, o.mintActor, "", roles, o.mintTTL)
			if err != nil {
				return fmt.Errorf("the token would not verify: %w", err)
			}
			_, err = fmt.Fprintln(stdout, token)
			return err
		}
		if perms, err = bootstrap.RolePermissions(roles, perms); err != nil {
			return err
		}
		token, err := bootstrap.MintDevToken(cfg, o.mintTenant, o.mintActor, perms, o.mintTTL)
		if err != nil {
			return fmt.Errorf("the token would not verify: %w", err)
		}
		_, err = fmt.Fprintln(stdout, token)
		return err
	}
	walked := false
	for _, stage := range []struct {
		flag, base string
		walks      []bootstrap.Stage4Walk
	}{{"stage 4", o.walkStage4, bootstrap.Stage4}, {"stage 5", o.walkStage5, bootstrap.Stage5}, {"stage 6", o.walkStage6, bootstrap.Stage6}, {"stage 7", o.walkStage7, bootstrap.Stage7}, {"stage 8", o.walkStage8, bootstrap.Stage8}, {"stage 9", o.walkStage9, bootstrap.Stage9}, {"stage 10", o.walkStage10, bootstrap.Stage10}} {
		if stage.base == "" {
			continue
		}
		if o.mintTenant == "" {
			return fmt.Errorf("-walk-%s needs -tenant, the prefix of the scenarios' tenants", strings.ReplaceAll(stage.flag, " ", ""))
		}
		var failed []string
		for _, s := range stage.walks {
			tenant := o.mintTenant + "-" + s.Name
			fmt.Fprintf(stdout, "== %s (tenant %s)\n", s.Name, tenant)
			if err := s.Run(stage.base, tenant, cfg, stdout); err != nil {
				fmt.Fprintf(stdout, "  !! %v\n", err)
				failed = append(failed, s.Name)
			}
		}
		if len(failed) > 0 {
			return fmt.Errorf("%s scenarios that did not hold: %v", stage.flag, failed)
		}
		walked = true
	}
	if walked { // both stages when both are asked (the review of V2.132, L4)
		return nil
	}
	if !o.devTokens && idp == nil {
		return errors.New("cargo-api needs the identity platform (IDP_CARGO_OIDC_ISSUER, IDP_CARGO_OIDC_AUDIENCE, IDP_CARGO_OIDC_JWKS_URL), or -dev-tokens " +
			"for development and the trial, never in production")
	}
	dsn := getenv("IDP_CARGO_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_CARGO_POSTGRES_DSN is required")
	}
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn, BentoSchema: o.schema})
	if err != nil {
		return err
	}
	defer platform.Close()
	cfg.Logger = logger
	handler, err := platform.API(cfg)
	if err != nil {
		return err
	}
	base, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	srv := bootstrap.APIServer(o.addr, handler, logger, base)
	ln, err := net.Listen("tcp", o.addr)
	if err != nil {
		return err
	}
	if readKeys != nil { // the identity platform's JWK set, read now and then in the background while serving
		go readKeys(ctx)
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	// what the server takes (the review's L7): the identity platform's tokens and, only with -dev-tokens, development ones
	logger.Info("serving", "addr", ln.Addr().String(), "identity_platform", getenv("IDP_CARGO_OIDC_ISSUER"), "platform_audience", getenv("IDP_CARGO_OIDC_AUDIENCE"),
		"platform_jwks", getenv("IDP_CARGO_OIDC_JWKS_URL"), "dev_tokens", o.devTokens, "ui_dir", o.uiDir, "ui_client", getenv("IDP_CARGO_UI_OIDC_CLIENT_ID"), "docs", cfg.Docs)
	if o.devTokens {
		logger.Warn("development tokens are taken (-dev-tokens): never in production", "dev_issuer", o.issuer, "dev_audience", o.audience)
	}
	select {
	case err = <-failed:
		return err
	case <-ctx.Done():
	}
	stop() // a second signal ends the process at once
	logger.Info("shutting down", "timeout", o.shutdown)
	shutdown, cancel := context.WithTimeout(context.Background(), o.shutdown)
	defer cancel()
	if err = srv.Shutdown(shutdown); err != nil {
		// out of time: cancel the requests still running, so their database work ends and the pool can close
		cancelRequests()
		_ = srv.Close()
		logger.Warn("requests cancelled at shutdown", "error", err)
	}
	if err = <-failed; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if c, ok := handler.(interface{ Close(context.Context) }); ok { // the large reads still queued (V2.168), before the pool closes
		closing, done := context.WithTimeout(context.Background(), 10*time.Second)
		c.Close(closing)
		done()
	}
	logger.Info("stopped")
	return nil
}
