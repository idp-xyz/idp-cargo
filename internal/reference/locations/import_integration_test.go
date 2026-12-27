//go:build integration

package locations

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// 验收标准_阶段9 四 1 (V2.169): a UN/LOCODE release in the code-list.csv layout becomes an edition: its locations; the
// IATA codes of its airports from the IATA column, the current edition's codes (S1's) whose airport the release keeps
// and the IATA file, never from a code's last letters (DEHAM gets HAM from the file only); a code two airports would
// take left out, a pair whose location is no airport too; the current edition's aliases whose codes the release keeps;
// removed and malformed rows skipped; current only when asked.
func TestImportingAUNLOCODERelease(t *testing.T) {
	dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_MIGRATOR_DSN required in CI")
		}
		t.Skip("set IDP_CARGO_MIGRATOR_DSN")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	release := "\ufeff" + `Change,Country,Location,Name,NameWoDiacritics,Subdivision,Status,Function,Date,IATA,Coordinates,Remarks
,CN,SHG,Shanghai Pt,Shanghai Pt,SH,AI,1-------,0701,,,
,CN,SHA,Shanghai Hongqiao International Apt,Shanghai Hongqiao International Apt,SH,AI,---4----,0701,,,
,CN,PVG,Shanghai Pudong International Apt,Shanghai Pudong International Apt,SH,AI,---4----,0701,,,
,CN,NBG,Ningbo Pt,Ningbo Pt,ZJ,AI,1-------,0701,,,
,DE,HAM,Hamburg,Hamburg,HH,AI,12345---,0701,,5333N 00959E,
,DE,FRA,Frankfurt am Main,Frankfurt am Main,HE,AI,1-345---,0701,,,
,DE,ZZA,Alpha Field,Alpha Field,,RL,---4----,0701,ZZZ,,
,DE,ZZB,Beta Field,Beta Field,,RL,---4----,0701,ZZZ,,
,DE,XYZ,Xylo Field,Xylo Field,,RL,---4----,0701,XYA,,
X,DE,OLD,Gone,Gone,,AI,1-------,0701,,,
,DE,bad,Lower Case,Lower Case,,AI,1-------,0701,,,
,DE,NOF,No Function,No Function,,AI,,0701,,,
,DE,HAM,Hamburg Again,Hamburg Again,HH,AI,1-------,0701,,,
`
	edition := fmt.Sprintf("UNLOCODE-TEST-%d", time.Now().UnixNano())
	outer, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = outer.Rollback(ctx) }() // the shared test database keeps its current edition
	// V2.197: a list that lacks countries the current edition has may be cut short, and is taken only when asked
	if _, err = Import(ctx, outer, strings.NewReader(release), ImportSpec{Edition: edition, Source: "a test release", Published: time.Now()}); err == nil ||
		!strings.Contains(err.Error(), "US") || !strings.Contains(err.Error(), "is it whole?") {
		t.Fatalf("a release without the United States: %v", err)
	}
	r, err := Import(ctx, outer, strings.NewReader(release), ImportSpec{Edition: edition, Source: "a test release", Published: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Current: true, FewerCountries: true, Airports: []string{"PVG", "HAM"}, IATA: strings.NewReader("iata,unlocode\nHAM,DEHAM\nNBG,CNNBG\nPVG,CNPVG\n"), IATASource: "a test file"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Locations != 9 || r.Skipped != 4 || r.Airports != 5 || r.FromColumn != 1 || r.Carried != 3 || r.FromFile != 2 || r.CarriedDropped != 19 ||
		!slices.Equal(r.AmbiguousIATA, []string{"ZZZ"}) || !slices.Equal(r.NotAnAirport, []string{"NBG=CNNBG"}) || r.Aliases != 1 || r.AliasesDropped != 3 ||
		!strings.HasPrefix(r.Digest, "sha256:") {
		t.Fatalf("the report: %+v", r)
	}
	var current string
	if err = outer.QueryRow(ctx, `SELECT edition FROM cargo_ref.location_edition WHERE is_current`).Scan(&current); err != nil || current != edition {
		t.Fatalf("the current edition: %q %v", current, err)
	}
	var iata, alias string
	var pvg string
	if err = outer.QueryRow(ctx, `SELECT source FROM cargo_ref.airport_code WHERE edition=$1 AND iata='PVG'`, edition).Scan(&pvg); err != nil ||
		!strings.Contains(pvg, "carried from UNLOCODE-2026-11-01-S1") || !strings.Contains(pvg, "IATA file: a test file") {
		t.Fatalf("PVG's sources: %q %v", pvg, err)
	}
	if err = outer.QueryRow(ctx, `SELECT string_agg(iata||'='||unlocode, ' ' ORDER BY iata) FROM cargo_ref.airport_code WHERE edition=$1`, edition).Scan(&iata); err != nil ||
		iata != "FRA=DEFRA HAM=DEHAM PVG=CNPVG SHA=CNSHA XYA=DEXYZ" {
		t.Fatalf("the IATA codes: %q %v", iata, err)
	}
	if err = outer.QueryRow(ctx, `SELECT string_agg(mode||':'||alias||'>'||unlocode, ' ') FROM cargo_ref.location_alias WHERE edition=$1`, edition).Scan(&alias); err != nil ||
		alias != "SEA:CNSHA>CNSHG" {
		t.Fatalf("the aliases: %q %v", alias, err)
	}
	if len(r.AirportsLacked) != 0 {
		t.Fatalf("the airports asked for: lacked %v", r.AirportsLacked)
	}
	// V2.197: an edition is imported, checked, and made current after; not while it lacks an airport asked for; and back
	next := edition + "-NEXT"
	if r, err = Import(ctx, outer, strings.NewReader(release), ImportSpec{Edition: next, Source: "a test release", Published: time.Now(), Airports: []string{"PVG", "BKK"}}); err != nil ||
		!slices.Equal(r.AirportsLacked, []string{"BKK"}) {
		t.Fatalf("imported to be checked: %+v %v", r, err)
	}
	if _, err = Import(ctx, outer, strings.NewReader(release), ImportSpec{Edition: next + "2", Source: "a test release", Published: time.Now(), Current: true, Airports: []string{"BKK"}}); err == nil ||
		!strings.Contains(err.Error(), "no airport BKK") || !strings.Contains(err.Error(), "nothing is written") {
		t.Fatalf("made current without BKK: %v", err)
	}
	if _, err = MakeCurrent(ctx, outer, next, []string{"PVG", "BKK"}); err == nil || !strings.Contains(err.Error(), "no airport BKK") {
		t.Fatalf("made current without BKK: %v", err)
	}
	if _, err = MakeCurrent(ctx, outer, "NO-SUCH", nil); err == nil || !strings.Contains(err.Error(), "no edition NO-SUCH") {
		t.Fatalf("an edition never imported: %v", err)
	}
	if err = outer.QueryRow(ctx, `SELECT edition FROM cargo_ref.location_edition WHERE is_current`).Scan(&current); err != nil || current != edition {
		t.Fatalf("the current edition after the refusals: %q %v", current, err)
	}
	for _, step := range [][2]string{{next, edition}, {edition, next}} {
		if before, err := MakeCurrent(ctx, outer, step[0], []string{"PVG"}); err != nil || before != step[1] {
			t.Fatalf("made current: %s, before it %q: %v", step[0], before, err)
		}
	}
	// V2.197's recheck, R4: the IATA file settles what the other sources contradict: ZZZ is Beta Field's, and Pudong, PVG
	// in the edition before, is PDG now; the pairs that gave way are named. The file against itself is left out as before.
	settled := edition + "-SETTLED"
	if r, err = Import(ctx, outer, strings.NewReader(release), ImportSpec{Edition: settled, Source: "a test release", Published: time.Now(), FewerCountries: true,
		Airports: []string{"ZZZ", "PDG"}, IATA: strings.NewReader("\ufeffZZZ,DEZZB\nPDG,CNPVG\nHAM,DEHAM\nHAX,DEHAM\n"), IATASource: "a test file"}); err != nil {
		t.Fatal(err)
	}
	if err = outer.QueryRow(ctx, `SELECT string_agg(iata||'='||unlocode, ' ' ORDER BY iata) FROM cargo_ref.airport_code WHERE edition=$1`, settled).Scan(&iata); err != nil ||
		iata != "FRA=DEFRA PDG=CNPVG SHA=CNSHA XYA=DEXYZ ZZZ=DEZZB" || !slices.Equal(r.Overruled, []string{"PVG=CNPVG", "ZZZ=DEZZA"}) ||
		!slices.Equal(r.AmbiguousIATA, []string{"HAM", "HAX"}) || len(r.AirportsLacked) != 0 {
		t.Fatalf("settled by the file: %q %+v %v", iata, r, err)
	}
	// a second import of the same edition is refused whole
	if _, err = Import(ctx, outer, strings.NewReader(release), ImportSpec{Edition: edition, Source: "again", Published: time.Now(), FewerCountries: true}); err == nil {
		t.Fatal("an edition imported twice")
	}
	for name, body := range map[string]string{
		"no IATA column": "Change,Country,Location,Name,Status,Function\n,DE,HAM,Hamburg,AI,1-------\n",
		"no location":    "Change,Country,Location,Name,Status,Function,IATA\nX,DE,HAM,Hamburg,AI,1-------,\n",
	} {
		if _, err = Import(ctx, outer, strings.NewReader(body), ImportSpec{Edition: edition + "B", Source: "x", Published: time.Now(), FewerCountries: true}); err == nil {
			t.Errorf("%s: imported", name)
		}
	}
}
