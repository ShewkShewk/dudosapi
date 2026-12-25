//go:build e2e

package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestGetStudent(t *testing.T) {
	ctx, pool, baseURL := startStudentMetadataTest(t)

	// Student 41 has two entries at tournament 402, one of them active, only an
	// inactive one at 401, one with no active flag at the undated and unnamed
	// 400, and none at 403. Student 42 has neither entries nor metadata.
	_, err := pool.Exec(ctx, `
INSERT INTO schools (id, name) VALUES (40, 'School Forty');
INSERT INTO tournaments (id, raw) VALUES
    (400, '{}'),
    (401, '{"name": "Later", "start": "2026-02-01 09:00:00"}'),
    (402, '{"name": "Earlier", "start": "2026-01-01 09:00:00"}'),
    (403, '{"name": "Not Entered", "start": "2026-01-15 09:00:00"}');
INSERT INTO events (id, tournament_id, name) VALUES
    (4000, 400, 'A'), (4010, 401, 'A'), (4020, 402, 'A'), (4021, 402, 'B'), (4030, 403, 'A');
INSERT INTO entries (id, tournament_id, event_id, code, active) VALUES
    (40001, 400, 4000, 'E1', NULL),
    (40101, 401, 4010, 'E2', false),
    (40201, 402, 4020, 'E3', false),
    (40211, 402, 4021, 'E4', true),
    (40301, 403, 4030, 'E5', true);
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (41, 40, 'Ana', 'Q', 'Zamora', 2027),
    (42, 40, 'Dee', '', 'Moss', 2028),
    (43, 40, 'Abe', '', 'Moss', 2029);
INSERT INTO student_entries (student_id, entry_id) VALUES
    (41, 40001), (41, 40101), (41, 40201), (41, 40211), (43, 40301);
INSERT INTO student_metadata (id, metadata) VALUES
    (41, '{"districtId": "5001", "shirt": "M"}'),
    (44, '{"shirt": "no such student"}');`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	var got Student
	getJSON(t, baseURL+"/students/41", &got)
	assertDeepEqual(t, "student 41", Student{
		TabroomId: 41, FirstName: "Ana", MiddleName: "Q", LastName: "Zamora", GradYear: 2027,
		SchoolId: 40, SchoolName: "School Forty",
		Metadata: json.RawMessage(`{"shirt":"M","districtId":"5001"}`),
		Tournaments: []TournamentParticipationEntry{
			{TournamentId: 402, TournamentName: "Earlier", Active: true},
			{TournamentId: 401, TournamentName: "Later", Active: false},
			{TournamentId: 400, TournamentName: "", Active: false},
		},
	}, got)

	for _, c := range []struct {
		id         string
		wantStatus int
		wantBody   string
	}{
		{"42", http.StatusOK, `{"tabroomId":42,"firstName":"Dee","middleName":"","lastName":"Moss","gradYear":2028,` +
			`"schoolId":40,"schoolName":"School Forty","metadata":null,"tournaments":[]}` + "\n"},
		{"44", http.StatusNotFound, "student not found\n"},
		{"abc", http.StatusBadRequest, "invalid student id\n"},
		{"4294967337", http.StatusBadRequest, "invalid student id\n"}, // 41 if wrapped to 32 bits
	} {
		status, body := request(t, http.MethodGet, baseURL+"/students/"+c.id, "")
		if status != c.wantStatus || body != c.wantBody {
			t.Errorf("student %s: got %d %q, want %d %q", c.id, status, body, c.wantStatus, c.wantBody)
		}
	}
}
