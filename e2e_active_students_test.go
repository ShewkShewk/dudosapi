//go:build e2e

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestGetTournamentActiveStudents(t *testing.T) {
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	// Tournament 1:
	//   - student 1 (Beta, district id set) has two active entries;
	//   - student 2 (Beta, middle name) has one active and one inactive entry;
	//   - student 3 (Beta) has only an inactive entry, so is not active;
	//   - student 4 (Alpha, no district id) has one active entry;
	//   - student 5 (Alpha) shares student 4's last name, sorting by first name.
	// Tournament 2 has student 6, who must not appear in tournament 1.
	// Tournament 3 has only an inactive entry.
	_, err = pool.Exec(ctx, `
INSERT INTO tournaments (id, raw) VALUES (1, '{}'), (2, '{}'), (3, '{}');
INSERT INTO schools (id, name) VALUES (10, 'Beta High'), (20, 'Alpha High');
INSERT INTO events (id, tournament_id, name) VALUES (100, 1, 'E1'), (101, 1, 'E1b'), (200, 2, 'E2'), (300, 3, 'E3');
INSERT INTO entries (id, tournament_id, event_id, code, active) VALUES
    (1001, 1, 100, 'A', true),
    (1002, 1, 101, 'B', true),
    (1003, 1, 100, 'C', false),
    (1004, 1, 100, 'D', true),
    (2001, 2, 200, 'E', true),
    (3001, 3, 300, 'F', false);
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (1, 10, 'Ana', '', 'Zamora', 2027),
    (2, 10, 'Ben', 'Q', 'Young', 2027),
    (3, 10, 'Cal', '', 'Adams', 2027),
    (4, 20, 'Dee', '', 'Moss', 2027),
    (5, 20, 'Abe', '', 'Moss', 2027),
    (6, 20, 'Eve', '', 'Park', 2027);
INSERT INTO student_metadata (id, metadata) VALUES
    (1, '{"districtId": "5001"}'),
    (2, '{"other": 1}'), -- metadata, but no district id in it
    (5, '{"districtId": "5005"}');
INSERT INTO student_entries (student_id, entry_id) VALUES
    (1, 1001), (1, 1002),
    (2, 1002), (2, 1003),
    (3, 1003),
    (4, 1004),
    (5, 1004),
    (6, 2001), (6, 3001);`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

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

	var got []TournamentActiveStudent
	getJSON(t, appServer.URL+"/tournaments/1/reports/students/active", &got)
	want := []TournamentActiveStudent{
		{TabroomId: 5, DistrictId: ptr("5005"), FirstName: "Abe", MiddleName: "", LastName: "Moss", SchoolName: "Alpha High"},
		{TabroomId: 4, DistrictId: nil, FirstName: "Dee", MiddleName: "", LastName: "Moss", SchoolName: "Alpha High"},
		{TabroomId: 2, DistrictId: nil, FirstName: "Ben", MiddleName: "Q", LastName: "Young", SchoolName: "Beta High"},
		{TabroomId: 1, DistrictId: ptr("5001"), FirstName: "Ana", MiddleName: "", LastName: "Zamora", SchoolName: "Beta High"},
	}
	assertDeepEqual(t, "tournament 1 active students", want, got)

	var none []TournamentActiveStudent
	getJSON(t, appServer.URL+"/tournaments/3/reports/students/active", &none)
	if none == nil || len(none) != 0 {
		t.Errorf("tournament 3: got %#v, want []", none)
	}

	for path, wantStatus := range map[string]int{
		"/tournaments/abc/reports/students/active": http.StatusBadRequest,
		"/tournaments/404/reports/students/active": http.StatusNotFound,
	} {
		resp, err := http.Get(appServer.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != wantStatus {
			t.Errorf("GET %s: status = %d, want %d", path, resp.StatusCode, wantStatus)
		}
	}
}
