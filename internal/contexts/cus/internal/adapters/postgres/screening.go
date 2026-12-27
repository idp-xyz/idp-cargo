package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	app "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// ScreeningStore reads and writes CUS's screening lists and cases (V2.155, cus/000005).
type ScreeningStore struct{ DB *bentopg.DB }

var _ app.ScreeningStore = ScreeningStore{}

type screeningQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s ScreeningStore) readList(ctx context.Context, q screeningQuerier, tenant, id, lock string, entries bool) (*cus.ScreeningList, int64, error) {
	st := cus.ScreeningListState{TenantID: tenant, ListID: id}
	var kind string
	var revision int64
	err := q.QueryRow(ctx, `SELECT kind, title, created_by, created_at, revision FROM cargo_cus.screening_list WHERE tenant_id=$1 AND list_id=$2`+lock, tenant, id).
		Scan(&kind, &st.Title, &st.CreatedBy, &st.CreatedAt, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: screening list %s", app.ErrUnknownScreening, id)
	}
	if err != nil {
		return nil, 0, err
	}
	st.Kind, st.CreatedAt = cus.ListKind(kind), st.CreatedAt.UTC()
	rows, err := q.Query(ctx, `SELECT version, source_url, retrieved_at, sha256, status, imported_by, imported_at, entered_at, verified_by, verified_at,
        (SELECT count(*) FROM cargo_cus.screening_list_entry e WHERE e.tenant_id = v.tenant_id AND e.list_id = v.list_id AND e.version = v.version)
        FROM cargo_cus.screening_list_version v WHERE tenant_id=$1 AND list_id=$2 ORDER BY version`, tenant, id)
	if err != nil {
		return nil, 0, err
	}
	counts := map[int]int{}
	for rows.Next() {
		var v cus.ListVersion
		var by *string
		var at *time.Time
		var n int
		if err = rows.Scan(&v.No, &v.SourceURL, &v.RetrievedAt, &v.SHA256, &v.Status, &v.ImportedBy, &v.ImportedAt, &v.EnteredAt, &by, &at, &n); err != nil {
			rows.Close()
			return nil, 0, err
		}
		v.RetrievedAt, v.ImportedAt, v.EnteredAt = v.RetrievedAt.UTC(), v.ImportedAt.UTC(), v.EnteredAt.UTC()
		if by != nil {
			v.VerifiedBy, v.VerifiedAt = *by, at.UTC()
		}
		counts[v.No] = n
		st.Versions = append(st.Versions, v)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	if entries {
		for i, v := range st.Versions {
			if v.Status != cus.ListActive {
				st.Versions[i].Entries = make([]cus.ListEntry, counts[v.No])
				continue
			}
			es, err := s.entries(ctx, q, tenant, id, v.No)
			if err != nil {
				return nil, 0, err
			}
			st.Versions[i].Entries = es
		}
	} else {
		for i, v := range st.Versions {
			st.Versions[i].Entries = make([]cus.ListEntry, counts[v.No])
		}
	}
	return cus.RestoreScreeningList(st), revision, nil
}

func (s ScreeningStore) entries(ctx context.Context, q screeningQuerier, tenant, id string, version int) ([]cus.ListEntry, error) {
	return entriesOf(q.Query(ctx, `SELECT entry_no, name, aliases, identifiers, country, raw FROM cargo_cus.screening_list_entry
        WHERE tenant_id=$1 AND list_id=$2 AND version=$3 ORDER BY entry_no`, tenant, id, version))
}

func entriesOf(rows pgx.Rows, err error) ([]cus.ListEntry, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cus.ListEntry
	for rows.Next() {
		var e cus.ListEntry
		if err := rows.Scan(&e.No, &e.Name, &e.Aliases, &e.Identifiers, &e.Country, &e.Raw); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EntryNames reads the names of the entries the cases' runs matched.
func (s ScreeningStore) EntryNames(ctx context.Context, tenant string, cases []string) (map[app.EntryRef]string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT DISTINCT e.list_id, e.version, e.entry_no, e.name FROM cargo_cus.screening_match m
        JOIN cargo_cus.screening_list_entry e ON e.tenant_id = m.tenant_id AND e.list_id = m.list_id AND e.version = m.list_version AND e.entry_no = m.entry_no
        WHERE m.tenant_id=$1 AND m.case_id = ANY($2)`, tenant, cases)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[app.EntryRef]string{}
	for rows.Next() {
		var ref app.EntryRef
		var name string
		if err := rows.Scan(&ref.ListID, &ref.Version, &ref.No, &name); err != nil {
			return nil, err
		}
		out[ref] = name
	}
	return out, rows.Err()
}

func (s ScreeningStore) GetList(ctx context.Context, tenant, id string) (*cus.ScreeningList, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.readList(ctx, q, tenant, id, "", false)
}

func (s ScreeningStore) LockList(ctx context.Context, tenant, id string) (*cus.ScreeningList, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.readList(ctx, q, tenant, id, " FOR UPDATE", false)
}

func (s ScreeningStore) ids(ctx context.Context, sql string, args ...any) ([]string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s ScreeningStore) Lists(ctx context.Context, tenant string) ([]string, error) {
	return s.ids(ctx, `SELECT list_id FROM cargo_cus.screening_list WHERE tenant_id=$1 ORDER BY list_id`, tenant)
}

// LockActiveRefs holds the tenant's lists FOR SHARE (a verification, which holds a list's row, then waits for the screen
// to commit, and a screen begun after it reads what it made active: the recheck of V2.155, L-b) and answers which
// version of each list is active.
func (s ScreeningStore) LockActiveRefs(ctx context.Context, tenant string) ([]cus.ListRef, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = q.Exec(ctx, `SELECT 1 FROM cargo_cus.screening_list WHERE tenant_id=$1 ORDER BY list_id FOR SHARE`, tenant); err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT l.list_id, l.kind, v.version FROM cargo_cus.screening_list l JOIN cargo_cus.screening_list_version v
        ON v.tenant_id = l.tenant_id AND v.list_id = l.list_id AND v.status = 'ACTIVE' WHERE l.tenant_id=$1 ORDER BY l.list_id`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cus.ListRef
	for rows.Next() {
		var r cus.ListRef
		var kind string
		if err = rows.Scan(&r.ListID, &kind, &r.Version); err != nil {
			return nil, err
		}
		r.Kind = cus.ListKind(kind)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ActiveLists reads every list's active version with its entries.
func (s ScreeningStore) ActiveLists(ctx context.Context, tenant string) ([]cus.ActiveList, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT l.list_id, l.kind, v.version, v.source_url, v.retrieved_at, v.sha256, v.imported_by, v.imported_at, v.verified_by, v.verified_at
        FROM cargo_cus.screening_list l JOIN cargo_cus.screening_list_version v ON v.tenant_id = l.tenant_id AND v.list_id = l.list_id AND v.status = 'ACTIVE'
        WHERE l.tenant_id=$1 ORDER BY l.list_id`, tenant)
	if err != nil {
		return nil, err
	}
	var out []cus.ActiveList
	for rows.Next() {
		var a cus.ActiveList
		var kind string
		if err = rows.Scan(&a.ListID, &kind, &a.Version.No, &a.Version.SourceURL, &a.Version.RetrievedAt, &a.Version.SHA256, &a.Version.ImportedBy,
			&a.Version.ImportedAt, &a.Version.VerifiedBy, &a.Version.VerifiedAt); err != nil {
			rows.Close()
			return nil, err
		}
		a.Kind, a.Version.Status = cus.ListKind(kind), cus.ListActive
		out = append(out, a)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Version.Entries, err = s.entries(ctx, q, tenant, out[i].ListID, out[i].Version.No); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// InsertList writes a new list with what it holds.
func (s ScreeningStore) InsertList(ctx context.Context, l *cus.ScreeningList) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	st := l.State()
	if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.screening_list (tenant_id,list_id,kind,title,created_by,created_at) VALUES ($1,$2,$3,$4,$5,$6)`,
		st.TenantID, st.ListID, string(st.Kind), st.Title, st.CreatedBy, st.CreatedAt); err != nil {
		return Classify(err)
	}
	return s.writeList(ctx, q, l)
}

// SaveList writes what the list changed at the expected revision.
func (s ScreeningStore) SaveList(ctx context.Context, l *cus.ScreeningList, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	if err = s.writeList(ctx, q, l); err != nil {
		return 0, err
	}
	st := l.State()
	tag, err := q.Exec(ctx, `UPDATE cargo_cus.screening_list SET revision=revision+1 WHERE tenant_id=$1 AND list_id=$2 AND revision=$3`, st.TenantID, st.ListID, expected)
	if err != nil {
		return 0, Classify(err)
	}
	if tag.RowsAffected() != 1 {
		return 0, app.ErrRevision
	}
	return expected + 1, nil
}

func (s ScreeningStore) writeList(ctx context.Context, q bentopg.Executor, l *cus.ScreeningList) error {
	st, ch := l.State(), l.Changed()
	for _, v := range ch.Changed { // the superseded first: one ACTIVE at a time
		if v.Status != cus.ListSuperseded {
			continue
		}
		if _, err := q.Exec(ctx, `UPDATE cargo_cus.screening_list_version SET status='SUPERSEDED' WHERE tenant_id=$1 AND list_id=$2 AND version=$3`, st.TenantID,
			st.ListID, v.No); err != nil {
			return Classify(err)
		}
	}
	for _, v := range ch.Changed {
		if v.Status != cus.ListActive {
			continue
		}
		if _, err := q.Exec(ctx, `UPDATE cargo_cus.screening_list_version SET status='ACTIVE', verified_by=$4, verified_at=$5 WHERE tenant_id=$1 AND list_id=$2
            AND version=$3`, st.TenantID, st.ListID, v.No, v.VerifiedBy, v.VerifiedAt); err != nil {
			return Classify(err)
		}
	}
	for _, v := range ch.Added {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.screening_list_version (tenant_id,list_id,version,source_url,retrieved_at,sha256,status,imported_by,
            imported_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,'IMPORTED',$7,$8,$9)`, st.TenantID, st.ListID, v.No, v.SourceURL, v.RetrievedAt, v.SHA256,
			v.ImportedBy, v.ImportedAt, v.EnteredAt); err != nil {
			return Classify(err)
		}
		type entryRow struct {
			No          int      `json:"entry_no"`
			Name        string   `json:"name"`
			Aliases     []string `json:"aliases"`
			Identifiers []string `json:"identifiers"`
			Country     string   `json:"country"`
			Raw         string   `json:"raw"`
		}
		rows := make([]entryRow, 0, len(v.Entries))
		for _, e := range v.Entries {
			aliases, ids := e.Aliases, e.Identifiers
			if aliases == nil {
				aliases = []string{}
			}
			if ids == nil {
				ids = []string{}
			}
			rows = append(rows, entryRow{No: e.No, Name: e.Name, Aliases: aliases, Identifiers: ids, Country: e.Country, Raw: e.Raw})
		}
		blob, err := json.Marshal(rows)
		if err != nil {
			return err
		}
		if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.screening_list_entry (tenant_id,list_id,version,entry_no,name,aliases,identifiers,country,raw)
            SELECT $1, $2, $3, e.entry_no, e.name, ARRAY(SELECT jsonb_array_elements_text(e.aliases)), ARRAY(SELECT jsonb_array_elements_text(e.identifiers)),
              e.country, e.raw
            FROM jsonb_to_recordset($4::jsonb) AS e(entry_no integer, name text, aliases jsonb, identifiers jsonb, country text, raw text)`,
			st.TenantID, st.ListID, v.No, string(blob)); err != nil {
			return Classify(err)
		}
		if v.Status == cus.ListActive { // imported and verified at once never happens; kept for completeness
			if _, err := q.Exec(ctx, `UPDATE cargo_cus.screening_list_version SET status='ACTIVE', verified_by=$4, verified_at=$5 WHERE tenant_id=$1 AND list_id=$2
                AND version=$3`, st.TenantID, st.ListID, v.No, v.VerifiedBy, v.VerifiedAt); err != nil {
				return Classify(err)
			}
		}
	}
	return nil
}

func (s ScreeningStore) readCase(ctx context.Context, q screeningQuerier, tenant, id, lock string) (*cus.ScreeningCase, int64, error) {
	st := cus.ScreeningCaseState{TenantID: tenant, CaseID: id}
	var order *string
	var revision int64
	err := q.QueryRow(ctx, `SELECT subject_kind, subject_id, order_id, created_at, revision FROM cargo_cus.screening_case WHERE tenant_id=$1 AND case_id=$2`+lock,
		tenant, id).Scan(&st.Subject.Kind, &st.Subject.ID, &order, &st.CreatedAt, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: screening case %s", app.ErrUnknownScreening, id)
	}
	if err != nil {
		return nil, 0, err
	}
	st.Subject.OrderID, st.CreatedAt = deref(order), st.CreatedAt.UTC()
	type matchRow struct {
		No      int    `json:"match_no"`
		ListID  string `json:"list_id"`
		Kind    string `json:"kind"`
		Version int    `json:"list_version"`
		EntryNo int    `json:"entry_no"`
		Entity  string `json:"entity"`
		Level   string `json:"level"`
		Holds   bool   `json:"holds"`
		On      string `json:"matched_on"`
	}
	rows, err := q.Query(ctx, `SELECT r.run_no, r.reason, r.subject_name, r.subject_aliases, r.subject_identifiers, r.subject_country, r.operator, r.lists, r.outcome,
          r.screened_by, r.screened_at, r.entered_at,
          coalesce((SELECT json_agg(json_build_object('match_no', m.match_no, 'list_id', m.list_id, 'kind', l.kind, 'list_version', m.list_version,
            'entry_no', m.entry_no, 'entity', m.entity, 'level', m.level, 'holds', m.holds, 'matched_on', m.matched_on) ORDER BY m.match_no)
            FROM cargo_cus.screening_match m JOIN cargo_cus.screening_list l ON l.tenant_id = m.tenant_id AND l.list_id = m.list_id
            WHERE m.tenant_id = r.tenant_id AND m.case_id = r.case_id AND m.run_no = r.run_no), '[]'::json)
        FROM cargo_cus.screening_run r WHERE r.tenant_id=$1 AND r.case_id=$2 ORDER BY r.run_no`, tenant, id)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var r cus.ScreeningRun
		var operator *string
		var lists, matches []byte
		if err = rows.Scan(&r.No, &r.Reason, &r.Name, &r.Aliases, &r.Identifiers, &r.Country, &operator, &lists, &r.Outcome, &r.By, &r.At, &r.EnteredAt,
			&matches); err != nil {
			rows.Close()
			return nil, 0, err
		}
		if err = json.Unmarshal(lists, &r.Lists); err != nil {
			rows.Close()
			return nil, 0, err
		}
		var ms []matchRow
		if err = json.Unmarshal(matches, &ms); err != nil {
			rows.Close()
			return nil, 0, err
		}
		for _, m := range ms {
			r.Matches = append(r.Matches, cus.ScreenedMatch{No: m.No, ListID: m.ListID, Kind: cus.ListKind(m.Kind), Version: m.Version, EntryNo: m.EntryNo,
				Entity: m.Entity, Level: m.Level, Holds: m.Holds, On: m.On})
		}
		r.At, r.EnteredAt = r.At.UTC(), r.EnteredAt.UTC()
		st.Subject.Name, st.Subject.Aliases, st.Subject.Identifiers, st.Subject.Country, st.Subject.Operator = r.Name, r.Aliases, r.Identifiers, r.Country,
			deref(operator)
		r.Operator = deref(operator)
		st.Runs = append(st.Runs, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	rows, err = q.Query(ctx, `SELECT decision_no, run_no, kind, reason, basis, report, report_detail, decided_by, decided_at, entered_at
        FROM cargo_cus.screening_decision WHERE tenant_id=$1 AND case_id=$2 ORDER BY decision_no`, tenant, id)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var d cus.ScreeningDecision
		var basis, report, detail *string
		if err = rows.Scan(&d.No, &d.RunNo, &d.Kind, &d.Reason, &basis, &report, &detail, &d.By, &d.At, &d.EnteredAt); err != nil {
			rows.Close()
			return nil, 0, err
		}
		d.Basis, d.Report, d.ReportDetail, d.At, d.EnteredAt = deref(basis), deref(report), deref(detail), d.At.UTC(), d.EnteredAt.UTC()
		st.Decisions = append(st.Decisions, d)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	return cus.RestoreScreeningCase(st), revision, nil
}

func (s ScreeningStore) GetCase(ctx context.Context, tenant, id string) (*cus.ScreeningCase, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.readCase(ctx, q, tenant, id, "")
}

func (s ScreeningStore) LockCase(ctx context.Context, tenant, id string) (*cus.ScreeningCase, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.readCase(ctx, q, tenant, id, " FOR UPDATE")
}

func (s ScreeningStore) CaseOf(ctx context.Context, tenant, kind, subject string) (string, bool, error) {
	ids, err := s.ids(ctx, `SELECT case_id FROM cargo_cus.screening_case WHERE tenant_id=$1 AND subject_kind=$2 AND subject_id=$3`, tenant, kind, subject)
	if err != nil || len(ids) == 0 {
		return "", false, err
	}
	return ids[0], true, nil
}

func (s ScreeningStore) CasesOf(ctx context.Context, tenant string, parties, orders []string) ([]string, error) {
	return s.ids(ctx, `SELECT case_id FROM cargo_cus.screening_case WHERE tenant_id=$1 AND ((subject_kind='PARTY' AND subject_id = ANY($2))
        OR (subject_kind='ORDER_ADDRESS' AND order_id = ANY($3))) ORDER BY case_id`, tenant, parties, orders)
}

// HeldCases reads the cases whose latest run is HELD, or a hit of which was confirmed, with what tells whether they are held
// and since when (the domain says: a release may carry over from an earlier run). All of them in one query: the longest
// held is known only when all are (the review of V2.196, M2).
func (s ScreeningStore) HeldCases(ctx context.Context, tenant string) ([]*cus.ScreeningCase, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT c.case_id,
          (SELECT json_agg(json_build_object('no', r.run_no, 'at', r.screened_at, 'outcome', r.outcome, 'matches',
             (SELECT coalesce(json_agg(json_build_object('entity', m.entity, 'level', m.level, 'holds', m.holds)), '[]'::json) FROM cargo_cus.screening_match m
              WHERE m.tenant_id = r.tenant_id AND m.case_id = r.case_id AND m.run_no = r.run_no)) ORDER BY r.run_no)
           FROM cargo_cus.screening_run r WHERE r.tenant_id = c.tenant_id AND r.case_id = c.case_id),
          (SELECT coalesce(json_agg(json_build_object('no', d.decision_no, 'run', d.run_no, 'kind', d.kind, 'by', d.decided_by) ORDER BY d.decision_no), '[]'::json)
           FROM cargo_cus.screening_decision d WHERE d.tenant_id = c.tenant_id AND d.case_id = c.case_id)
        FROM cargo_cus.screening_case c WHERE c.tenant_id=$1 AND ((SELECT r.outcome FROM cargo_cus.screening_run r
             WHERE r.tenant_id = c.tenant_id AND r.case_id = c.case_id ORDER BY r.run_no DESC LIMIT 1) = 'HELD'
          OR EXISTS (SELECT 1 FROM cargo_cus.screening_decision d WHERE d.tenant_id = c.tenant_id AND d.case_id = c.case_id AND d.kind = 'CONFIRM'))`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*cus.ScreeningCase
	for rows.Next() {
		st := cus.ScreeningCaseState{TenantID: tenant}
		var runs, decisions []byte
		if err := rows.Scan(&st.CaseID, &runs, &decisions); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(runs, &st.Runs); err != nil {
			return nil, err
		}
		var ds []struct {
			No   int    `json:"no"`
			Run  int    `json:"run"`
			Kind string `json:"kind"`
			By   string `json:"by"`
		}
		if err := json.Unmarshal(decisions, &ds); err != nil {
			return nil, err
		}
		for _, d := range ds {
			st.Decisions = append(st.Decisions, cus.ScreeningDecision{No: d.No, RunNo: d.Run, Kind: d.Kind, By: d.By})
		}
		out = append(out, cus.RestoreScreeningCase(st))
	}
	return out, rows.Err()
}

// Entries reads the entries of a version numbered after one, those a name, an alias or an identifier of which holds text.
func (s ScreeningStore) Entries(ctx context.Context, tenant, list string, version, after int, text string, limit int) ([]cus.ListEntry, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	var known bool
	if err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cargo_cus.screening_list_version WHERE tenant_id=$1 AND list_id=$2 AND version=$3)`, tenant, list, version).
		Scan(&known); err != nil {
		return nil, err
	}
	if !known {
		return nil, fmt.Errorf("%w: version %d of screening list %s", app.ErrUnknownScreening, version, list)
	}
	return entriesOf(q.Query(ctx, `SELECT entry_no, name, aliases, identifiers, country, raw FROM cargo_cus.screening_list_entry e
        WHERE tenant_id=$1 AND list_id=$2 AND version=$3 AND entry_no > $4 AND ($5 = '' OR EXISTS (SELECT 1 FROM unnest(ARRAY[e.name] || e.aliases || e.identifiers) x
          WHERE strpos(lower(x), lower($5)) > 0)) ORDER BY entry_no LIMIT $6`, tenant, list, version, after, text, limit))
}

// StaleCases lists, from after (a case id), the cases whose latest run read other versions than the lists' active
// ones: a party's, or an order address's first screened since a time (the review of V2.155, H1 and M4), at most limit.
func (s ScreeningStore) StaleCases(ctx context.Context, tenant, after string, since time.Time, limit int) ([]string, error) {
	return s.ids(ctx, `WITH active AS (SELECT coalesce(jsonb_agg(jsonb_build_object('list_id', v.list_id, 'version', v.version)), '[]'::jsonb) AS refs
          FROM cargo_cus.screening_list_version v WHERE v.tenant_id=$1 AND v.status='ACTIVE')
        SELECT c.case_id FROM cargo_cus.screening_case c CROSS JOIN active a
          CROSS JOIN LATERAL (SELECT r.lists FROM cargo_cus.screening_run r WHERE r.tenant_id = c.tenant_id AND r.case_id = c.case_id
            ORDER BY r.run_no DESC LIMIT 1) l
        WHERE c.tenant_id=$1 AND c.case_id > $2 AND (c.subject_kind = 'PARTY' OR c.created_at >= $3)
          AND NOT (l.lists @> a.refs AND jsonb_array_length(l.lists) = jsonb_array_length(a.refs))
        ORDER BY c.case_id LIMIT $4`, tenant, after, since, limit)
}

// ScreenedParties answers which of the parties have a case.
func (s ScreeningStore) ScreenedParties(ctx context.Context, tenant string, parties []string) ([]string, error) {
	return s.ids(ctx, `SELECT subject_id FROM cargo_cus.screening_case WHERE tenant_id=$1 AND subject_kind='PARTY' AND subject_id = ANY($2) ORDER BY 1`,
		tenant, parties)
}

// InsertCase writes a new case with its runs.
func (s ScreeningStore) InsertCase(ctx context.Context, c *cus.ScreeningCase) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	st := c.State()
	if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.screening_case (tenant_id,case_id,subject_kind,subject_id,order_id,created_at) VALUES ($1,$2,$3,$4,$5,$6)`,
		st.TenantID, st.CaseID, st.Subject.Kind, st.Subject.ID, null(st.Subject.OrderID), st.CreatedAt); err != nil {
		return Classify(err)
	}
	return s.writeCase(ctx, q, c)
}

// SaveCase writes what the case changed at the expected revision.
func (s ScreeningStore) SaveCase(ctx context.Context, c *cus.ScreeningCase, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	if err = s.writeCase(ctx, q, c); err != nil {
		return 0, err
	}
	st := c.State()
	tag, err := q.Exec(ctx, `UPDATE cargo_cus.screening_case SET revision=revision+1, updated_at=now() WHERE tenant_id=$1 AND case_id=$2 AND revision=$3`,
		st.TenantID, st.CaseID, expected)
	if err != nil {
		return 0, Classify(err)
	}
	if tag.RowsAffected() != 1 {
		return 0, app.ErrRevision
	}
	return expected + 1, nil
}

func (s ScreeningStore) writeCase(ctx context.Context, q bentopg.Executor, c *cus.ScreeningCase) error {
	st, ch := c.State(), c.Changed()
	for _, r := range ch.Runs {
		lists, err := json.Marshal(r.Lists)
		if err != nil {
			return err
		}
		if r.Lists == nil {
			lists = []byte("[]")
		}
		aliases, ids := r.Aliases, r.Identifiers
		if aliases == nil {
			aliases = []string{}
		}
		if ids == nil {
			ids = []string{}
		}
		if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.screening_run (tenant_id,case_id,run_no,reason,subject_name,subject_aliases,subject_identifiers,
            subject_country,operator,lists,outcome,screened_by,screened_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, st.TenantID, st.CaseID,
			r.No, r.Reason, r.Name, aliases, ids, r.Country, null(r.Operator), lists, r.Outcome, r.By, r.At, r.EnteredAt); err != nil {
			return Classify(err)
		}
		for _, m := range r.Matches {
			if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,
                matched_on) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, st.TenantID, st.CaseID, r.No, m.No, m.ListID, m.Version, m.EntryNo, m.Entity, m.Level,
				m.Holds, m.On); err != nil {
				return Classify(err)
			}
		}
	}
	for _, d := range ch.Decisions {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.screening_decision (tenant_id,case_id,decision_no,run_no,kind,reason,basis,report,report_detail,decided_by,
            decided_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, st.TenantID, st.CaseID, d.No, d.RunNo, d.Kind, d.Reason, null(d.Basis),
			null(d.Report), null(d.ReportDetail), d.By, d.At, d.EnteredAt); err != nil {
			return Classify(err)
		}
	}
	return nil
}

// The screening gate (V2.156).
var _ app.ScreeningGateStore = ScreeningStore{}

func (s ScreeningStore) Gate(ctx context.Context, tenant string) ([]cus.GateVersion, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT version, enabled, coalesce(reason,''), set_by, set_at, entered_at FROM cargo_cus.screening_gate WHERE tenant_id=$1
        ORDER BY version`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cus.GateVersion
	for rows.Next() {
		v := cus.GateVersion{TenantID: tenant}
		if err = rows.Scan(&v.Version, &v.Enabled, &v.Reason, &v.By, &v.At, &v.EnteredAt); err != nil {
			return nil, err
		}
		v.At, v.EnteredAt = v.At.UTC(), v.EnteredAt.UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s ScreeningStore) InsertGate(ctx context.Context, v cus.GateVersion) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_cus.screening_gate (tenant_id,version,enabled,reason,set_by,set_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		v.TenantID, v.Version, v.Enabled, null(v.Reason), v.By, v.At, v.EnteredAt)
	if err != nil {
		return Classify(err)
	}
	return nil
}
