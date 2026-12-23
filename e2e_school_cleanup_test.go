//go:build e2e

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// seedSchoolCleanupData stores two tournaments:
//   - school 10 is at tournament 1 only, with student 1;
//   - school 20 is at both, with student 2 entered in both;
//   - school 30 is at tournament 2 only, but its student 3 is also entered in
//     tournament 1 (they changed schools between the two).
func seedSchoolCleanupData(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(ctx, `
INSERT INTO tournaments (id, raw) VALUES (1, '{}'), (2, '{}');
INSERT INTO schools (id, name) VALUES (10, 'School Ten'), (20, 'School Twenty'), (30, 'School Thirty');
INSERT INTO school_entries (tournament_id, school_id, on_site) VALUES
    (1, 10, true), (1, 20, true), (2, 20, true), (2, 30, true);
INSERT INTO events (id, tournament_id, name) VALUES (100, 1, 'E1'), (200, 2, 'E2');
INSERT INTO entries (id, tournament_id, event_id, code, active) VALUES
    (1001, 1, 100, 'A', true),
    (1002, 1, 100, 'B', true),
    (1003, 1, 100, 'C', true),
    (2002, 2, 200, 'D', true),
    (2003, 2, 200, 'E', true);
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (1, 10, 'f', '', 'l', 2027),
    (2, 20, 'f', '', 'l', 2027),
    (3, 30, 'f', '', 'l', 2027);
INSERT INTO student_entries (student_id, entry_id) VALUES
    (1, 1001),
    (2, 1002), (2, 2002),
    (3, 1003), (3, 2003);`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// TestDeleteTournamentRemovesUnreferencedSchools checks, through the real
// DELETE route, that a school goes with the last tournament that references it
// and never sooner - in particular not while it still has students, since
// deleting it would cascade to them.
func TestDeleteTournamentRemovesUnreferencedSchools(t *testing.T) {
	type step struct {
		deleteId     int
		wantSchools  []int32
		wantStudents []int32
	}
	cases := []struct {
		name  string
		steps []step
	}{
		{"tournament 1 first", []step{
			{1, []int32{20, 30}, []int32{2, 3}},
			{2, []int32{}, []int32{}},
		}},
		{"tournament 2 first", []step{
			// School 30 has no tournament left, but student 3 is still in tournament 1.
			{2, []int32{10, 20, 30}, []int32{1, 2, 3}},
			{1, []int32{}, []int32{}},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resetDB(t)
			ctx := context.Background()
			pool, err := pgxpool.New(ctx, pgDSN(ctx))
			if err != nil {
				t.Fatalf("pgxpool.New: %v", err)
			}
			defer pool.Close()
			seedSchoolCleanupData(t, ctx, pool)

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

			for _, s := range c.steps {
				deleteTournament(t, fmt.Sprintf("%s/tournaments/%d", appServer.URL, s.deleteId))
				label := fmt.Sprintf("after deleting tournament %d: ", s.deleteId)
				assertDeepEqual(t, label+"schools", s.wantSchools, queryIds(t, ctx, pool, "SELECT id FROM schools ORDER BY id"))
				assertDeepEqual(t, label+"students", s.wantStudents, queryIds(t, ctx, pool, "SELECT id FROM students ORDER BY id"))
			}
		})
	}
}

// TestReimportKeepsSchools imports the same tournament twice. An import deletes
// the tournament first, which now removes its schools too, so this proves they
// are put back: runScenario checks every endpoint, /schools included, each time.
func TestReimportKeepsSchools(t *testing.T) {
	runScenario(t, goldenPathScenario(), goldenPathScenario())
}

func deleteTournament(t *testing.T, url string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, url, nil)
	if err != nil {
		t.Fatalf("build delete request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE %s: status = %d, want %d", url, resp.StatusCode, http.StatusNoContent)
	}
}

func queryIds(t *testing.T, ctx context.Context, pool *pgxpool.Pool, sql string) []int32 {
	t.Helper()
	rows, err := pool.Query(ctx, sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return ids
}
