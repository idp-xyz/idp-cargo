// cargo-refdata imports reference data as a new edition (V2.169; 验收标准_阶段9_试点前.md 四): a UN/LOCODE release, the
// UNECE's own archive (unlocode-latest.zip, since V2.197) or its mirror's CSV layout (code-list.csv), downloaded by its
// user; it reads nothing from the network. It connects as the migrator (IDP_CARGO_MIGRATOR_DSN), writes the edition in
// one transaction and makes it current only with -current; an edition checked first is made current after, or an earlier
// one again, with -make-current (V2.197). It prints what it did.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/bootstrap"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "cargo-refdata:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	fs := flag.NewFlagSet("cargo-refdata", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	file := fs.String("unlocode", "", "the UN/LOCODE release to import: the UNECE's archive (unlocode-latest.zip) as downloaded, or a list in the code-list.csv layout")
	edition := fs.String("edition", "", "the edition's name, such as UNLOCODE-2026-1")
	source := fs.String("source", "", "where the file came from (release, download location)")
	published := fs.String("published", "", "the release's publication date, YYYY-MM-DD")
	note := fs.String("note", "", "a note kept with the edition")
	current := fs.Bool("current", false, "make the edition the current one")
	aliases := fs.String("aliases-from", "", "the edition whose aliases and IATA codes are carried over; empty: the current one")
	iata := fs.String("iata", "", "optional: a file of \"<IATA code>,<UN/LOCODE>\" lines taken from IATA's data")
	iataSource := fs.String("iata-source", "", "where the IATA file came from (needed with -iata)")
	makeCurrent := fs.String("make-current", "", "alone, or with -airports: make this edition, imported before, the current one")
	airports := fs.String("airports", "", "IATA codes the edition is to have, separated by commas; it does not become current while it lacks one")
	fewer := fs.Bool("fewer-countries", false, "take a release that lacks countries the current edition has (without it, it is refused as cut short)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %v", fs.Args())
	}
	var wanted []string
	for _, a := range strings.Split(*airports, ",") {
		if a = strings.ToUpper(strings.TrimSpace(a)); a != "" {
			wanted = append(wanted, a)
		}
	}
	if *makeCurrent != "" {
		other := ""
		fs.Visit(func(f *flag.Flag) {
			if f.Name != "make-current" && f.Name != "airports" {
				other = f.Name
			}
		})
		if other != "" {
			return fmt.Errorf("-make-current goes with -airports alone, not with -%s", other)
		}
		before, err := bootstrap.MakeUNLOCODECurrent(ctx, getenv("IDP_CARGO_MIGRATOR_DSN"), *makeCurrent, wanted)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "the current edition is %s; it was %s\n", *makeCurrent, before)
		return nil
	}
	if *file == "" || *edition == "" || *source == "" {
		return errors.New("-unlocode, -edition and -source are needed")
	}
	if (*iata == "") != (*iataSource == "") {
		return errors.New("-iata and -iata-source go together")
	}
	day, err := time.Parse(time.DateOnly, *published)
	if err != nil {
		return errors.New("-published is the release's date, YYYY-MM-DD")
	}
	r, err := bootstrap.ImportUNLOCODE(ctx, getenv("IDP_CARGO_MIGRATOR_DSN"), bootstrap.UNLOCODEImport{File: *file, Edition: *edition, Source: *source,
		Published: day, Note: *note, Current: *current, AliasesFrom: *aliases, IATAFile: *iata, IATASource: *iataSource,
		Airports: wanted, Fewer: *fewer})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "edition %s (%s): %d locations, %d rows skipped; %d aliases carried over (%d dropped)\n", r.Edition, r.Digest,
		r.Locations, r.Skipped, r.Aliases, r.AliasesDropped)
	fmt.Fprintf(out, "%d IATA codes: %d of the release's IATA column, %d carried over (%d dropped), %d of the IATA file\n", r.Airports, r.FromColumn,
		r.Carried, r.CarriedDropped, r.FromFile)
	if len(r.AmbiguousIATA) > 0 {
		fmt.Fprintf(out, "IATA codes left out, two airports or two codes: %s\n", strings.Join(r.AmbiguousIATA, " "))
	}
	if len(r.Overruled) > 0 {
		fmt.Fprintf(out, "IATA pairs of the release or the previous edition that gave way to the IATA file (counted in none of the numbers above): %s\n", strings.Join(r.Overruled, " "))
	}
	if len(r.NotAnAirport) > 0 {
		fmt.Fprintf(out, "IATA pairs left out, the location missing or no airport: %s\n", strings.Join(r.NotAnAirport, " "))
	}
	if len(wanted) > 0 {
		fmt.Fprintf(out, "airports asked for: %d; without a code in the edition: %s\n", len(wanted), cmp.Or(strings.Join(r.AirportsLacked, " "), "none"))
	}
	if *current {
		fmt.Fprintf(out, "the current edition is %s\n", r.Edition)
	} else {
		fmt.Fprintf(out, "not current yet: check the above, then cargo-refdata -make-current %s\n", r.Edition)
	}
	return nil
}
