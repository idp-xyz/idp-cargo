package locations

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Importing a UN/LOCODE release (V2.169; 验收标准_阶段9_试点前.md 四 1): the code list as the UNECE publishes it, either its
// own archive (unlocode-latest.zip, since V2.197: CSV files in parts, without a header, Function before Status) or the
// CSV layout of its machine-readable mirror (columns Change, Country, Location, Name, NameWoDiacritics, Subdivision,
// Status, Function, Date, IATA, Coordinates, Remarks; github.com/datasets/un-locode data/code-list.csv), becomes a new
// edition of the location directory in one transaction: every location with a code, a status and its function
// classifiers; the aliases of a previous edition whose codes the release still has; and the IATA airport codes of the
// locations with the airport function, from three sources only, never derived from a code's last three letters (a
// location with the airport function need not have an IATA code; ref/000002's rule): the release's IATA column where it
// is filled, the previous edition's codes whose airport the release keeps, and a mapping file of IATA code and
// UN/LOCODE pairs its user takes from IATA's own data. The file is what its user answers for: a pair of the other two that
// gives its code to another airport, or its airport another code, gives way and is reported. Otherwise a code two airports
// would take, or an airport two codes would name, is left out and reported; so is a pair whose location the release lacks
// or gives no airport function. The
// files are given by their user: the tool reads nothing from the network. The edition becomes current only when asked.

// ImportSpec names the edition a release becomes.
type ImportSpec struct {
	Edition     string
	Source      string
	Published   time.Time
	Note        string
	Current     bool
	AliasesFrom string    // the edition whose aliases and IATA codes are carried over; "" the current one
	IATA        io.Reader // optional: lines "<IATA code>,<UN/LOCODE>" from IATA's data
	IATASource  string    // where the IATA file came from (needed with it)
	// Airports are IATA codes the edition is to have, such as the pilot's; one it lacks is reported, and keeps the edition
	// from becoming current (V2.197).
	Airports []string
	// FewerCountries takes a release that lacks countries the current edition has; without it such a release is refused as
	// cut short (V2.197).
	FewerCountries bool
}

// ImportReport is what an import did.
type ImportReport struct {
	Edition        string
	Digest         string
	Locations      int
	Airports       int // IATA codes loaded: from the column, carried over and from the file together
	FromColumn     int // of them, those the release's IATA column gives
	Carried        int // of them, those of the previous edition
	FromFile       int // of them, those of the IATA file
	Aliases        int
	Skipped        int      // rows without a code, a status or the classifiers, or removed (Change X)
	AmbiguousIATA  []string // IATA codes left out: two airports would take one, or an airport two codes would name
	Overruled      []string // pairs "<IATA>=<UN/LOCODE>" of the column or the previous edition the IATA file says otherwise of
	NotAnAirport   []string // pairs "<IATA>=<UN/LOCODE>" of the column or the file whose location is missing or no airport
	CarriedDropped int      // a previous edition's IATA codes whose airport the release lacks
	AliasesDropped int      // a previous edition's aliases whose codes the release lacks
	AirportsLacked []string // of the airports asked for, those without an IATA code in the edition
}

var (
	editionName = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._-]{0,63}$`)
	codePart    = regexp.MustCompile(`^[A-Z2-9]{3}$`)
	statusCode  = regexp.MustCompile(`^[A-Z]{2}$`)
	functions   = regexp.MustCompile(`^[-0-9B]{8}$`)
	iataCode    = regexp.MustCompile(`^[A-Z]{3}$`)
)

type location struct {
	code, name, country, functions, status string
}

// Beginner begins the import's transaction: the migrator's connection, or a transaction (a savepoint then).
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Import reads the release and writes the edition through the migrator's connection.
func Import(ctx context.Context, conn Beginner, release io.Reader, spec ImportSpec) (ImportReport, error) {
	switch {
	case !editionName.MatchString(spec.Edition):
		return ImportReport{}, fmt.Errorf("locations: %q names no edition: capital letters, digits, . _ - and at most 64", spec.Edition)
	case strings.TrimSpace(spec.Source) == "" || spec.Published.IsZero():
		return ImportReport{}, errors.New("locations: an edition names its source and its publication date")
	}
	body, err := readWhole(release, maxRelease)
	if err != nil {
		return ImportReport{}, fmt.Errorf("locations: the release: %w", err)
	}
	sum := sha256.Sum256(body)
	report := ImportReport{Edition: spec.Edition, Digest: "sha256:" + hex.EncodeToString(sum[:])}
	locs, column, err := parseRelease(body, &report)
	if err != nil {
		return ImportReport{}, err
	}
	var file [][2]string
	if spec.IATA != nil {
		if strings.TrimSpace(spec.IATASource) == "" {
			return ImportReport{}, errors.New("locations: an IATA file names its source")
		}
		if file, err = parseIATA(spec.IATA); err != nil {
			return ImportReport{}, err
		}
	}
	if len(locs) == 0 {
		return ImportReport{}, errors.New("locations: the release has no location")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return ImportReport{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = checkCountries(ctx, tx, locs, spec.FewerCountries); err != nil {
		return ImportReport{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cargo_ref.location_edition (edition, source, source_digest, published, note, is_current) VALUES ($1,$2,$3,$4,$5,false)`,
		spec.Edition, spec.Source, report.Digest, spec.Published, nullable(spec.Note)); err != nil {
		return ImportReport{}, fmt.Errorf("locations: the edition: %w", err)
	}
	rows := make([][]any, 0, len(locs))
	for _, l := range locs {
		rows = append(rows, []any{spec.Edition, l.code, l.name, l.country, l.functions, l.status})
	}
	if _, err = tx.CopyFrom(ctx, pgx.Identifier{"cargo_ref", "location"}, []string{"edition", "unlocode", "name", "country_code", "functions", "status"},
		pgx.CopyFromRows(rows)); err != nil {
		return ImportReport{}, fmt.Errorf("locations: the locations: %w", err)
	}
	report.Locations = len(rows)
	from := spec.AliasesFrom
	if from == "" {
		_ = tx.QueryRow(ctx, `SELECT edition FROM cargo_ref.location_edition WHERE is_current AND edition<>$1`, spec.Edition).Scan(&from)
	}
	var carried [][2]string
	if from != "" {
		rows, err := tx.Query(ctx, `SELECT iata, unlocode FROM cargo_ref.airport_code WHERE edition=$1 ORDER BY iata`, from)
		if err != nil {
			return ImportReport{}, err
		}
		for rows.Next() {
			var p [2]string
			if err = rows.Scan(&p[0], &p[1]); err != nil {
				rows.Close()
				return ImportReport{}, err
			}
			carried = append(carried, p)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return ImportReport{}, err
		}
	}
	airports := airportCodes(locs, column, carried, file, &report)
	for _, a := range airports {
		src := strings.Join(a.sources, "; ")
		src = strings.NewReplacer("COLUMN", "UN/LOCODE "+spec.Edition+": its IATA column", "CARRIED", "carried from "+from, "FILE", "IATA file: "+spec.IATASource).Replace(src)
		if _, err = tx.Exec(ctx, `INSERT INTO cargo_ref.airport_code (edition, iata, unlocode, source) VALUES ($1,$2,$3,$4)`, spec.Edition, a.iata, a.code, src); err != nil {
			return ImportReport{}, fmt.Errorf("locations: IATA %s: %w", a.iata, err)
		}
	}
	report.Airports = len(airports)
	if from != "" {
		tag, err := tx.Exec(ctx, `INSERT INTO cargo_ref.location_alias (edition, mode, alias, unlocode, source)
          SELECT $1, a.mode, a.alias, a.unlocode, a.source FROM cargo_ref.location_alias a
          WHERE a.edition=$2 AND EXISTS (SELECT 1 FROM cargo_ref.location l WHERE l.edition=$1 AND l.unlocode=a.unlocode)
            AND EXISTS (SELECT 1 FROM cargo_ref.location l WHERE l.edition=$1 AND l.unlocode=a.alias)`, spec.Edition, from)
		if err != nil {
			return ImportReport{}, fmt.Errorf("locations: the aliases of %s: %w", from, err)
		}
		report.Aliases = int(tag.RowsAffected())
		var all int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM cargo_ref.location_alias WHERE edition=$1`, from).Scan(&all); err != nil {
			return ImportReport{}, err
		}
		report.AliasesDropped = all - report.Aliases
	}
	if report.AirportsLacked, err = airportsLacked(ctx, tx, spec.Edition, spec.Airports); err != nil {
		return ImportReport{}, err
	}
	if spec.Current {
		if _, err = setCurrent(ctx, tx, spec.Edition, report.AirportsLacked, "nothing is written; give their codes in the IATA file and import it again"); err != nil {
			return ImportReport{}, err
		}
	}
	return report, tx.Commit(ctx)
}

// maxRelease is the most a release holds, unpacked: the UNECE's is some 10 MiB.
const maxRelease = 256 << 20

// readWhole reads to the end, or refuses what is longer than the limit: a list cut short is never taken for the whole.
func readWhole(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errTooLong
	}
	return b, err
}

var errTooLong = errors.New("longer than this tool reads (a release 256 MiB unpacked, all its parts together; an IATA file 16 MiB)")

// checkCountries refuses a release that lacks countries the current edition has: the UNECE's list comes in parts in the
// countries' order, and one whose last part is missing reads as a whole one (V2.197).
func checkCountries(ctx context.Context, tx pgx.Tx, locs []location, fewer bool) error {
	has := map[string]bool{}
	for _, l := range locs {
		has[l.country] = true
	}
	var current []string
	if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(DISTINCT l.country_code ORDER BY l.country_code), '{}') FROM cargo_ref.location l
      JOIN cargo_ref.location_edition e ON e.edition=l.edition WHERE e.is_current`).Scan(&current); err != nil {
		return err
	}
	lacks := slices.DeleteFunc(current, func(c string) bool { return has[c] })
	if len(lacks) > 0 && !fewer {
		return fmt.Errorf("locations: the release has no location in %s, which the current edition has: is it whole? (-fewer-countries takes it as it is)",
			strings.Join(lacks, " "))
	}
	return nil
}

// airportsLacked are the IATA codes that name no airport of the edition.
func airportsLacked(ctx context.Context, tx pgx.Tx, edition string, iata []string) ([]string, error) {
	var out []string
	err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(a.iata ORDER BY a.iata), '{}') FROM unnest($2::text[]) AS a(iata)
      WHERE NOT EXISTS (SELECT 1 FROM cargo_ref.airport_code c WHERE c.edition=$1 AND c.iata=a.iata)`, edition, iata).Scan(&out)
	return out, err
}

// setCurrent makes the edition the current one, and answers the one it was before; not while it lacks an airport asked for.
func setCurrent(ctx context.Context, tx pgx.Tx, edition string, lacked []string, then string) (string, error) {
	if len(lacked) > 0 {
		return "", fmt.Errorf("locations: edition %s has no airport %s: it is not made current; %s", edition, strings.Join(lacked, " "), then)
	}
	var before string
	if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT edition FROM cargo_ref.location_edition WHERE is_current), '')`).Scan(&before); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE cargo_ref.location_edition SET is_current=false WHERE is_current AND edition<>$1`, edition); err != nil {
		return "", err
	}
	tag, err := tx.Exec(ctx, `UPDATE cargo_ref.location_edition SET is_current=true WHERE edition=$1`, edition)
	if err == nil && tag.RowsAffected() != 1 {
		err = fmt.Errorf("locations: no edition %s", edition)
	}
	return before, err
}

// MakeCurrent makes an edition imported before the current one, or an earlier one current again (V2.197): an import is
// checked first and taken into use after. Not while it lacks one of the airports. It answers the edition current until now.
func MakeCurrent(ctx context.Context, conn Beginner, edition string, airports []string) (string, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	lacked, err := airportsLacked(ctx, tx, edition, airports)
	if err != nil {
		return "", err
	}
	var known bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cargo_ref.location_edition WHERE edition=$1)`, edition).Scan(&known); err != nil {
		return "", err
	}
	if !known {
		return "", fmt.Errorf("locations: no edition %s", edition)
	}
	before, err := setCurrent(ctx, tx, edition, lacked, "give their codes in the IATA file and import the release under another name")
	if err != nil {
		return "", err
	}
	return before, tx.Commit(ctx)
}

func nullable(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// officialColumns are the columns of the UNECE's own CSV files, which name none: Function before Status, the other way
// round than its mirror's.
var officialColumns = []string{"Change", "Country", "Location", "Name", "NameWoDiacritics", "Subdivision", "Function", "Status", "Date", "IATA", "Coordinates", "Remarks"}

// officialPart is a part of the code list in the UNECE's archive, such as "release/csv/UNLOCODE CodeListPart1.csv";
// anyPart a file that looks like one.
var (
	officialPart = regexp.MustCompile(`CodeListPart([1-9])\.csv$`)
	anyPart      = regexp.MustCompile(`(?i)code[ _-]*list[ _-]*part[^/]*$`)
)

// officialList joins the parts of the UNECE's archive under a header: every part from the first on, each with all its
// columns, since a part missing is a third of the world missing. A part named in another way is refused, not passed over;
// that the last part is missing shows in the countries the list lacks (checkCountries).
func officialList(archive []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("locations: the release's archive: %w", err)
	}
	parts, left := map[string][]byte{}, int64(maxRelease)
	for _, f := range z.File {
		m := officialPart.FindStringSubmatch(f.Name)
		if m == nil {
			if anyPart.MatchString(f.Name) {
				return nil, fmt.Errorf("locations: %s looks like a part of the UNECE's list, and is not named as one (CodeListPart1.csv and on)", f.Name)
			}
			continue
		}
		if parts[m[1]] != nil {
			return nil, fmt.Errorf("locations: the release's archive holds part %s twice", m[1])
		}
		r, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("locations: %s: %w", f.Name, err)
		}
		body, err := readWhole(r, left)
		_ = r.Close()
		left -= int64(len(body))
		if err != nil {
			return nil, fmt.Errorf("locations: %s: %w", f.Name, err)
		}
		body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
		first, err := csv.NewReader(bytes.NewReader(body)).Read()
		if err != nil || len(first) != len(officialColumns) || len(first[1]) != 2 {
			return nil, fmt.Errorf("locations: %s is not the UNECE's layout of %d columns without a header: %q %v", f.Name, len(officialColumns), first, err)
		}
		parts[m[1]] = body
	}
	if len(parts) < 2 {
		return nil, fmt.Errorf("locations: the release's archive holds %d CodeListPart CSV files, not the UNECE's list in parts", len(parts))
	}
	list := []byte(strings.Join(officialColumns, ",") + "\n")
	for i := 1; i <= len(parts); i++ {
		part := parts[strconv.Itoa(i)]
		if part == nil {
			return nil, fmt.Errorf("locations: the release's archive lacks part %d", i)
		}
		list = append(append(list, part...), '\n')
	}
	return list, nil
}

// parseRelease reads the code list: the locations, and the pairs of the IATA column ("<IATA>", "<UN/LOCODE>").
func parseRelease(body []byte, report *ImportReport) ([]location, [][2]string, error) {
	if bytes.HasPrefix(body, []byte("PK\x03\x04")) {
		list, err := officialList(body)
		if err != nil {
			return nil, nil, err
		}
		body = list
	}
	if !utf8.Valid(body) {
		return nil, nil, errors.New("locations: the release is not UTF-8 text")
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("locations: the release's header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.TrimSpace(h)] = i
	}
	for _, need := range []string{"Change", "Country", "Location", "Name", "Status", "Function", "IATA"} {
		if _, ok := col[need]; !ok {
			return nil, nil, fmt.Errorf("locations: the release has no %s column: give the UNECE's archive (unlocode-latest.zip) as it is, or a list in the code-list.csv layout", need)
		}
	}
	field := func(rec []string, name string) string {
		if i := col[name]; i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	var out []location
	var column [][2]string
	seen := map[string]bool{}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("locations: the release: %w", err)
		}
		country, loc, status, fn, name := field(rec, "Country"), field(rec, "Location"), field(rec, "Status"), field(rec, "Function"), field(rec, "Name")
		code := country + loc
		if field(rec, "Change") == "X" || len(country) != 2 || !codePart.MatchString(loc) || !statusCode.MatchString(status) || !functions.MatchString(fn) ||
			name == "" || utf8.RuneCountInString(name) > 200 || seen[code] {
			report.Skipped++
			continue
		}
		seen[code] = true
		out = append(out, location{code: code, name: name, country: country, functions: fn, status: status})
		if iata := field(rec, "IATA"); iataCode.MatchString(iata) {
			column = append(column, [2]string{iata, code})
		}
	}
	return out, column, nil
}

// parseIATA reads an IATA file: lines "<IATA code>,<UN/LOCODE>", a header line allowed.
func parseIATA(f io.Reader) ([][2]string, error) {
	body, err := readWhole(f, 16<<20)
	if err != nil {
		return nil, fmt.Errorf("locations: the IATA file: %w", err)
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))) // Excel's CSV begins with a byte order mark
	r.FieldsPerRecord = -1
	var out [][2]string
	for line := 1; ; line++ {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("locations: the IATA file: %w", err)
		}
		if len(rec) < 2 {
			return nil, fmt.Errorf("locations: the IATA file's line %d is not <IATA code>,<UN/LOCODE>", line)
		}
		iata, code := strings.TrimSpace(rec[0]), strings.TrimSpace(rec[1])
		if line == 1 && !iataCode.MatchString(iata) {
			continue // a header
		}
		if !iataCode.MatchString(iata) || len(code) != 5 || !codePart.MatchString(code[2:]) {
			return nil, fmt.Errorf("locations: the IATA file's line %d is not <IATA code>,<UN/LOCODE>", line)
		}
		out = append(out, [2]string{iata, code})
	}
}

type airport struct {
	iata, code string
	sources    []string
}

// airportCodes joins the pairs of the three sources: a pair whose location is an airport of the release, kept when its
// code names no other airport and its airport no other code. The file's pairs come first: another source's pair that
// contradicts one gives way (V2.197's recheck, R4: a conflict of the release's own could be settled nowhere).
func airportCodes(locs []location, column, carried, file [][2]string, report *ImportReport) []airport {
	isAirport := map[string]bool{}
	for _, l := range locs {
		isAirport[l.code] = l.functions[3] == '4'
	}
	type key = [2]string
	sources := map[key][]string{}
	add := func(pairs [][2]string, source string) {
		for _, p := range pairs {
			if !isAirport[p[1]] {
				if source == "CARRIED" {
					report.CarriedDropped++
				} else {
					report.NotAnAirport = append(report.NotAnAirport, p[0]+"="+p[1])
				}
				continue
			}
			if !slices.Contains(sources[p], source) {
				sources[p] = append(sources[p], source)
			}
		}
	}
	add(file, "FILE")
	fileIATA, fileCode := map[string]bool{}, map[string]bool{}
	for p := range sources {
		fileIATA[p[0]], fileCode[p[1]] = true, true
	}
	add(column, "COLUMN")
	add(carried, "CARRIED")
	for p, src := range sources {
		if !slices.Contains(src, "FILE") && (fileIATA[p[0]] || fileCode[p[1]]) {
			report.Overruled = append(report.Overruled, p[0]+"="+p[1])
			delete(sources, p)
		}
	}
	sort.Strings(report.Overruled)
	byIATA, byCode := map[string]int{}, map[string]int{}
	for p := range sources {
		byIATA[p[0]]++
		byCode[p[1]]++
	}
	var out []airport
	ambiguous := map[string]bool{}
	for p, src := range sources {
		if byIATA[p[0]] > 1 || byCode[p[1]] > 1 {
			ambiguous[p[0]] = true
			continue
		}
		out = append(out, airport{iata: p[0], code: p[1], sources: src})
		for _, s := range src {
			switch s {
			case "COLUMN":
				report.FromColumn++
			case "CARRIED":
				report.Carried++
			case "FILE":
				report.FromFile++
			}
		}
	}
	for iata := range ambiguous {
		report.AmbiguousIATA = append(report.AmbiguousIATA, iata)
	}
	sort.Strings(report.AmbiguousIATA)
	sort.Strings(report.NotAnAirport)
	sort.Slice(out, func(i, j int) bool { return out[i].iata < out[j].iata })
	return out
}
