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
	File        string // the code list (code-list.csv layout), downloaded by its user
	Edition     string
	Source      string
	Published   time.Time
	Note        string
	Current     bool
	AliasesFrom string
	IATAFile    string // optional: "<IATA code>,<UN/LOCODE>" lines from IATA's data
	IATASource  string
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
		AliasesFrom: in.AliasesFrom, IATASource: in.IATASource}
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
