package bootstrap

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-cargo/internal/reference/locations"
)

// UNLOCODEImport is a UN/LOCODE release to import as an edition of the location directory (V2.169; 验收标准_阶段9 四 1).
type UNLOCODEImport struct {
	File        string // the UNECE's archive, or the code list in the code-list.csv layout, downloaded by its user
	Edition     string
	Source      string
	Published   time.Time
	Note        string
	Current     bool
	AliasesFrom string
	IATAFile    string // optional: "<IATA code>,<UN/LOCODE>" lines from IATA's data
	IATASource  string
	Airports    []string // IATA codes the edition is to have (V2.197)
	Fewer       bool     // take a release that lacks countries the current edition has (V2.197)
}

// MakeUNLOCODECurrent makes an edition imported before the current one, unless it lacks one of the airports (V2.197). It
// answers the edition that was current.
func MakeUNLOCODECurrent(ctx context.Context, dsn, edition string, airports []string) (string, error) {
	if dsn == "" {
		return "", errors.New("bootstrap: making an edition current needs the migrator's DSN (IDP_CARGO_MIGRATOR_DSN)")
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", err
	}
	defer conn.Close(context.Background())
	return locations.MakeCurrent(ctx, conn, edition, airports)
}

// ImportUNLOCODE imports a release through the migrator's connection (dsn): the reference tables are the migrator's to
// write, the application's to read.
func ImportUNLOCODE(ctx context.Context, dsn string, in UNLOCODEImport) (locations.ImportReport, error) {
	if dsn == "" {
		return locations.ImportReport{}, errors.New("bootstrap: the import needs the migrator's DSN (IDP_CARGO_MIGRATOR_DSN)")
	}
	f, err := os.Open(in.File)
	if err != nil {
		return locations.ImportReport{}, err
	}
	defer f.Close()
	spec := locations.ImportSpec{Edition: in.Edition, Source: in.Source, Published: in.Published, Note: in.Note, Current: in.Current,
		AliasesFrom: in.AliasesFrom, IATASource: in.IATASource, Airports: in.Airports, FewerCountries: in.Fewer}
	if in.IATAFile != "" {
		iata, err := os.Open(in.IATAFile)
		if err != nil {
			return locations.ImportReport{}, err
		}
		defer iata.Close()
		spec.IATA = iata
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return locations.ImportReport{}, err
	}
	defer conn.Close(context.Background())
	return locations.Import(ctx, conn, f, spec)
}
