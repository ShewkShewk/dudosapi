//go:build e2e

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// seedDistrictIdSyncData stores two tournaments sharing a student, so the
// tournament-scoped district id sync can be checked for which students it
// picks. Tournament 1:
//   - student 1 (school 10, no district id) has two entries, one inactive;
//   - student 2 (school 20, no district id) has only an inactive entry;
//   - student 3 (school 10) already has a district id;
//   - student 5 (school 20, no district id) is also in tournament 2.
//
// Tournament 2 also has student 4 (school 10, no district id), who is not in
// tournament 1. Tournament 3 has only student 6, who already has a district id.
func seedDistrictIdSyncData(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(ctx, `
INSERT INTO tournaments (id, raw) VALUES (1, '{}'), (2, '{}'), (3, '{}');
INSERT INTO schools (id, name) VALUES (10, 'School Ten'), (20, 'School Twenty');
INSERT INTO events (id, tournament_id, name) VALUES (100, 1, 'E1'), (200, 2, 'E2'), (300, 3, 'E3');
INSERT INTO entries (id, tournament_id, event_id, code, active) VALUES
    (1001, 1, 100, 'A', true),
    (1002, 1, 100, 'B', false),
    (2001, 2, 200, 'C', true),
    (3001, 3, 300, 'D', true);
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (1, 10, 'f', '', 'l', 2027),
    (2, 20, 'f', '', 'l', 2027),
    (3, 10, 'f', '', 'l', 2027),
    (4, 10, 'f', '', 'l', 2027),
    (5, 20, 'f', '', 'l', 2027),
    (6, 20, 'f', '', 'l', 2027);
INSERT INTO student_metadata (id, metadata) VALUES
    (2, '{"other": 1}'), -- metadata, but no district id in it
    (3, '{"districtId": "999", "other": 1}'),
    (5, '{"districtId": null}'),
    (6, '{"districtId": "998"}');
INSERT INTO student_entries (student_id, entry_id) VALUES
    (1, 1001), (1, 1002),
    (2, 1002),
    (3, 1001),
    (4, 2001),
    (5, 1001), (5, 2001),
    (6, 3001);`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func TestStudentsForDistrictIdSync(t *testing.T) {
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	seedDistrictIdSyncData(t, ctx, pool)
	queries := sqlc.New(pool)

	// 0 means every tournament, or every school.
	cases := []struct {
		tournId, schoolId int32
		force             bool
		want              map[int32][]int32
	}{
		{0, 0, false, map[int32][]int32{10: {1, 4}, 20: {2, 5}}},
		{0, 0, true, map[int32][]int32{10: {1, 3, 4}, 20: {2, 5, 6}}},
		{1, 0, false, map[int32][]int32{10: {1}, 20: {2, 5}}},
		{1, 0, true, map[int32][]int32{10: {1, 3}, 20: {2, 5}}},
		{2, 0, false, map[int32][]int32{10: {4}, 20: {5}}},
		{3, 0, false, map[int32][]int32{}},
		{3, 0, true, map[int32][]int32{20: {6}}},
		{0, 10, false, map[int32][]int32{10: {1, 4}}},
		{0, 10, true, map[int32][]int32{10: {1, 3, 4}}},
		{0, 404, true, map[int32][]int32{}},
		{1, 10, true, map[int32][]int32{10: {1, 3}}},
	}
	for _, c := range cases {
		label := fmt.Sprintf("tournament %d school %d force=%v", c.tournId, c.schoolId, c.force)
		got, err := getStudentsForDistrictIdSync(ctx, queries, sqlc.GetStudentsForDistrictIdSyncParams{
			TournamentID: pgtype.Int4{Int32: c.tournId, Valid: c.tournId != 0},
			SchoolID:     pgtype.Int4{Int32: c.schoolId, Valid: c.schoolId != 0},
			Force:        c.force,
		})
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		assertDeepEqual(t, label, c.want, got)
	}
}

// TestSyncTournamentStudentDistrictIdsRequests checks the requests the handler
// answers without reaching Tabroom: the fake Tabroom server serves no student
// data, so only syncs with no students to look up get a 200 here.
func TestSyncTournamentStudentDistrictIdsRequests(t *testing.T) {
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	seedDistrictIdSyncData(t, ctx, pool)

	tabroomServer := newFakeTabroomServer()
	defer tabroomServer.Close()
	handler, err := NewServer(&Config{
		tabroomConfig:      &TabroomConfig{hostname: tabroomServer.URL, username: "test-user", password: "test-password"},
		dbConnectionString: pgDSN(ctx),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	appServer := httptest.NewServer(handler)
	defer appServer.Close()

	cases := []struct {
		path string
		want int
	}{
		{"/tournaments/abc/students/district-ids/sync", http.StatusBadRequest},
		{"/tournaments/3/students/district-ids/sync?force=maybe", http.StatusBadRequest},
		{"/tournaments/404/students/district-ids/sync", http.StatusNotFound},
		{"/tournaments/404/students/district-ids/sync?force=true", http.StatusNotFound},
		// Tournament 3's only student already has a district id.
		{"/tournaments/3/students/district-ids/sync", http.StatusOK},
		{"/tournaments/3/students/district-ids/sync?force=false", http.StatusOK},
	}
	for _, c := range cases {
		resp, err := http.Post(appServer.URL+c.path, "", nil)
		if err != nil {
			t.Fatalf("POST %s: %v", c.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("POST %s: status = %d, want %d", c.path, resp.StatusCode, c.want)
		}
	}
}

// queryStrings returns the single text column sql selects, in row order.
func queryStrings(t *testing.T, ctx context.Context, pool *pgxpool.Pool, sql string) []string {
	t.Helper()
	rows, err := pool.Query(ctx, sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	values, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return values
}

// TestInsertDistrictIdsForStudents checks that storing district ids creates or
// updates only the districtId key, and that the participation report and the
// unforced syncs see the result.
func TestInsertDistrictIdsForStudents(t *testing.T) {
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	seedDistrictIdSyncData(t, ctx, pool)
	queries := sqlc.New(pool)

	assertReport := func(label string, want map[int32]*string) {
		t.Helper()
		report, err := getStudentParticipationReport(ctx, queries)
		if err != nil {
			t.Fatalf("%s: getStudentParticipationReport: %v", label, err)
		}
		got := make(map[int32]*string)
		for _, row := range report {
			got[row.StudentId] = row.DistrictId
		}
		assertDeepEqual(t, label, want, got)
	}
	assertMissing := func(label string, want map[int32][]int32) {
		t.Helper()
		got, err := getStudentsForDistrictIdSync(ctx, queries, sqlc.GetStudentsForDistrictIdSyncParams{})
		if err != nil {
			t.Fatalf("%s: getStudentsForDistrictIdSync: %v", label, err)
		}
		assertDeepEqual(t, label, want, got)
	}

	assertReport("report before", map[int32]*string{1: nil, 2: nil, 3: ptr("999"), 4: nil, 5: nil, 6: ptr("998")})
	assertMissing("missing before", map[int32][]int32{10: {1, 4}, 20: {2, 5}})

	// 1 has no metadata yet, 2 has another key only, 3 has both, 5 has a null.
	err = InsertDistrictIdsForStudents(ctx, queries, map[int32]int32{1: 1001, 2: 1002, 3: 1003, 5: 1005})
	if err != nil {
		t.Fatalf("InsertDistrictIdsForStudents: %v", err)
	}
	assertDeepEqual(t, "metadata", []string{
		`1 {"districtId": "1001"}`,
		`2 {"other": 1, "districtId": "1002"}`,
		`3 {"other": 1, "districtId": "1003"}`,
		`5 {"districtId": "1005"}`,
		`6 {"districtId": "998"}`,
	}, queryStrings(t, ctx, pool, "SELECT id || ' ' || metadata::text FROM student_metadata ORDER BY id"))
	assertReport("report after", map[int32]*string{1: ptr("1001"), 2: ptr("1002"), 3: ptr("1003"), 4: nil, 5: ptr("1005"), 6: ptr("998")})
	assertMissing("missing after", map[int32][]int32{10: {4}})

	// A deleted student who is inserted again still has their district id.
	_, err = pool.Exec(ctx, `
DELETE FROM students WHERE id = 1;
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES (1, 10, 'f', '', 'l', 2027);
INSERT INTO student_entries (student_id, entry_id) VALUES (1, 1001);`)
	if err != nil {
		t.Fatalf("re-insert student: %v", err)
	}
	assertReport("report after re-insert", map[int32]*string{1: ptr("1001"), 2: ptr("1002"), 3: ptr("1003"), 4: nil, 5: ptr("1005"), 6: ptr("998")})
	assertMissing("missing after re-insert", map[int32][]int32{10: {4}})
}

// TestDistrictIdMigrations runs migrations 23 (copy) and 24 (drop the column) up
// and down over existing rows, in a database of its own: the shared one is
// migrated while still empty.
func TestDistrictIdMigrations(t *testing.T) {
	const dbName = "district_id_migration"
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+dbName); err != nil {
		t.Fatalf("create database: %v", err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+dbName+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
	}()

	dsn, err := url.Parse(pgDSN(ctx))
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	dsn.Path = "/" + dbName
	m, err := newMigrate(dsn.String())
	if err != nil {
		t.Fatalf("newMigrate: %v", err)
	}
	defer m.Close()
	migrateTo := func(version uint) {
		t.Helper()
		if err := m.Migrate(version); err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	migrateTo(22)

	pool, err := pgxpool.New(ctx, dsn.String())
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	const selectMetadata = "SELECT id || ' ' || metadata::text FROM student_metadata ORDER BY id"

	// Student 3's metadata already has a district id, which must win; 9 is a
	// deleted student.
	exec(`
INSERT INTO schools (id, name) VALUES (10, 'School Ten');
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year, district_id) VALUES
    (1, 10, 'f', '', 'l', 2027, '101'),
    (2, 10, 'f', '', 'l', 2027, '102'),
    (3, 10, 'f', '', 'l', 2027, '103'),
    (4, 10, 'f', '', 'l', 2027, NULL);
INSERT INTO student_metadata (id, metadata) VALUES
    (2, '{"other": 1}'),
    (3, '{"districtId": "903"}'),
    (9, '{"other": 9}');`)
	migrateTo(23)
	assertDeepEqual(t, "metadata after 23 up", []string{
		`1 {"districtId": "101"}`,
		`2 {"other": 1, "districtId": "102"}`,
		`3 {"districtId": "903"}`,
		`9 {"other": 9}`,
	}, queryStrings(t, ctx, pool, selectMetadata))
	if _, err := pool.Exec(ctx, `INSERT INTO student_metadata (id, metadata) VALUES (5, '[]')`); err == nil {
		t.Error("inserting non-object metadata succeeded, want a constraint violation")
	}

	// Before the new version was deployed, the old one synced student 4 into the
	// column; after, student 2's id was changed in metadata only.
	exec(`UPDATE students SET district_id = '104' WHERE id = 4`)
	exec(`UPDATE student_metadata SET metadata = metadata || '{"districtId": "902"}' WHERE id = 2`)
	migrateTo(24)
	assertDeepEqual(t, "metadata after 24 up", []string{
		`1 {"districtId": "101"}`,
		`2 {"other": 1, "districtId": "902"}`,
		`3 {"districtId": "903"}`,
		`4 {"districtId": "104"}`,
		`9 {"other": 9}`,
	}, queryStrings(t, ctx, pool, selectMetadata))
	const selectColumn = "SELECT column_name::text FROM information_schema.columns WHERE table_name = 'students' AND column_name = 'district_id'"
	assertDeepEqual(t, "district_id column after 24 up", []string{}, queryStrings(t, ctx, pool, selectColumn))

	// Synced since the column was dropped, so only in metadata until rolled back.
	exec(`
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (5, 10, 'f', '', 'l', 2027),
    (6, 10, 'f', '', 'l', 2027);
INSERT INTO student_metadata (id, metadata) VALUES (5, '{"districtId": "105"}');`)
	before := queryStrings(t, ctx, pool, selectMetadata)
	const selectStudents = "SELECT id || ' ' || COALESCE(district_id, 'NULL') FROM students ORDER BY id"
	wantStudents := []string{"1 101", "2 902", "3 903", "4 104", "5 105", "6 NULL"}
	migrateTo(23)
	assertDeepEqual(t, "students after 24 down", wantStudents, queryStrings(t, ctx, pool, selectStudents))
	migrateTo(22)
	assertDeepEqual(t, "students after 23 down", wantStudents, queryStrings(t, ctx, pool, selectStudents))
	assertDeepEqual(t, "metadata after both down", before, queryStrings(t, ctx, pool, selectMetadata))
}

// TestBulkDistrictIdSyncResponses checks what the syncs that span schools answer
// when Tabroom lookups fail: a school that is denied, or that fails in another
// way, is skipped without an error, but a rejected session is a 502.
func TestBulkDistrictIdSyncResponses(t *testing.T) {
	// Students 1, 2 and 3 are in schools 10, 20 and 30, and all in tournament 1.
	const selectMetadata = "SELECT id || ' ' || metadata::text FROM student_metadata ORDER BY id"
	for _, c := range []struct{ path, logPrefix string }{
		{"/students/district-ids/sync", "handleSyncStudentDistrictIds"},
		{"/tournaments/1/students/district-ids/sync", "handleSyncTournamentStudentDistrictIds"},
	} {
		t.Run(c.logPrefix+"/schools skipped", func(t *testing.T) {
			ctx, pool, baseURL := startStudentTest(t, map[int]fakeTabroomStudent{
				1: {errMessage: "You do not have access to that chapter"},
				2: {districtId: "5002"},
				// 3 has no page in Tabroom, which is a generic failure.
			})
			status, body := request(t, http.MethodPost, baseURL+c.path, "")
			if status != http.StatusOK || body != "" {
				t.Errorf("got %d %q, want 200 with an empty body", status, body)
			}
			assertDeepEqual(t, "stored metadata", []string{`2 {"districtId": "5002"}`}, queryStrings(t, ctx, pool, selectMetadata))
		})
		t.Run(c.logPrefix+"/session rejected", func(t *testing.T) {
			rejected := fakeTabroomStudent{errMessage: "You are not logged in"}
			_, _, baseURL := startStudentTest(t, map[int]fakeTabroomStudent{1: rejected, 2: rejected, 3: rejected})
			status, body := request(t, http.MethodPost, baseURL+c.path, "")
			if want := c.logPrefix + ": Tabroom rejected the session, sync stopped early\n"; status != http.StatusBadGateway || body != want {
				t.Errorf("got %d %q, want 502 %q", status, body, want)
			}
		})
	}
}
