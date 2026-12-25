//go:build e2e

package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestGetSchoolStudents(t *testing.T) {
	ctx, pool, baseURL := startStudentMetadataTest(t)

	// School 40 has no school entry, and most of its students no entries: only
	// their school matters. Student 41 has two active entries at tournament 401,
	// one at 403, and only an inactive one at 402; student 42 has an active one at
	// 401; student 43 only has an inactive one and one with no active flag. School
	// 50 has no students.
	_, err := pool.Exec(ctx, `
INSERT INTO schools (id, name) VALUES (40, 'School Forty'), (50, 'School Fifty');
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (41, 40, 'Ana', '', 'Zamora', 2027),
    (42, 40, 'Dee', 'Q', 'Moss', 2028),
    (43, 40, 'Abe', '', 'Moss', 2029),
    (45, 40, 'Eve', '', 'Park', 2027),
    (44, 40, 'Eve', '', 'Park', 2030);
INSERT INTO tournaments (id, raw) VALUES (401, '{}'), (402, '{}'), (403, '{}');
INSERT INTO events (id, tournament_id, name) VALUES (4010, 401, 'A'), (4011, 401, 'B'), (4020, 402, 'A'), (4030, 403, 'A');
INSERT INTO entries (id, tournament_id, event_id, code, active) VALUES
    (40101, 401, 4010, 'E1', true),
    (40111, 401, 4011, 'E2', true),
    (40201, 402, 4020, 'E3', false),
    (40202, 402, 4020, 'E4', NULL),
    (40301, 403, 4030, 'E5', true);
INSERT INTO student_entries (student_id, entry_id) VALUES
    (41, 40101), (41, 40111), (41, 40201), (41, 40301), (42, 40101), (43, 40201), (43, 40202);
INSERT INTO student_metadata (id, metadata) VALUES
    (41, '{"districtId": "5001", "phone": {"home": null}}'),
    (42, '{"shirt": "M"}'),
    (43, '{}'),
    (1, '{"shirt": "other school"}');`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	var got []SchoolStudent
	getJSON(t, baseURL+"/schools/40/students", &got)
	assertDeepEqual(t, "school 40 students", []SchoolStudent{
		{TabroomId: 43, FirstName: "Abe", LastName: "Moss", GradYear: 2029, Metadata: json.RawMessage(`{}`)},
		{TabroomId: 42, FirstName: "Dee", MiddleName: "Q", LastName: "Moss", GradYear: 2028, TournamentCount: 1, Metadata: json.RawMessage(`{"shirt":"M"}`)},
		{TabroomId: 44, FirstName: "Eve", LastName: "Park", GradYear: 2030, Metadata: json.RawMessage(`null`)},
		{TabroomId: 45, FirstName: "Eve", LastName: "Park", GradYear: 2027, Metadata: json.RawMessage(`null`)},
		{TabroomId: 41, FirstName: "Ana", LastName: "Zamora", GradYear: 2027, TournamentCount: 2,
			Metadata: json.RawMessage(`{"phone":{"home":null},"districtId":"5001"}`)},
	}, got)

	for _, c := range []struct {
		id         string
		wantStatus int
		wantBody   string
	}{
		{"50", http.StatusOK, "[]\n"},
		{"404", http.StatusNotFound, "school not found\n"},
		{"abc", http.StatusBadRequest, "invalid school id\n"},
		{"4294967336", http.StatusBadRequest, "invalid school id\n"}, // 40 if wrapped to 32 bits
	} {
		status, body := request(t, http.MethodGet, baseURL+"/schools/"+c.id+"/students", "")
		if status != c.wantStatus || body != c.wantBody {
			t.Errorf("school %s: got %d %q, want %d %q", c.id, status, body, c.wantStatus, c.wantBody)
		}
	}
}
