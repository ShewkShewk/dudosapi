//go:build e2e

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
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
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year, district_id) VALUES
    (1, 10, 'f', '', 'l', 2027, NULL),
    (2, 20, 'f', '', 'l', 2027, NULL),
    (3, 10, 'f', '', 'l', 2027, '999'),
    (4, 10, 'f', '', 'l', 2027, NULL),
    (5, 20, 'f', '', 'l', 2027, NULL),
    (6, 20, 'f', '', 'l', 2027, '998');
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

func TestTournamentStudentsForDistrictIdSync(t *testing.T) {
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	seedDistrictIdSyncData(t, ctx, pool)
	queries := sqlc.New(pool)

	cases := []struct {
		tournId int32
		force   bool
		want    map[int32][]int32
	}{
		{1, false, map[int32][]int32{10: {1}, 20: {2, 5}}},
		{1, true, map[int32][]int32{10: {1, 3}, 20: {2, 5}}},
		{2, false, map[int32][]int32{10: {4}, 20: {5}}},
		{3, false, map[int32][]int32{}},
		{3, true, map[int32][]int32{20: {6}}},
	}
	for _, c := range cases {
		got, err := GetTournamentStudentsForDistrictIdSyncBySchool(ctx, queries, c.tournId, c.force)
		if err != nil {
			t.Fatalf("tournament %d force=%v: %v", c.tournId, c.force, err)
		}
		assertDeepEqual(t, fmt.Sprintf("tournament %d force=%v", c.tournId, c.force), c.want, got)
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
