//go:build e2e

package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestGetSchoolStudents(t *testing.T) {
	ctx, pool, baseURL := startStudentMetadataTest(t)

	// School 40 has no school entry, and its students no entries: only their
	// school matters. School 50 has no students.
	_, err := pool.Exec(ctx, `
INSERT INTO schools (id, name) VALUES (40, 'School Forty'), (50, 'School Fifty');
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (41, 40, 'Ana', '', 'Zamora', 2027),
    (42, 40, 'Dee', 'Q', 'Moss', 2028),
    (43, 40, 'Abe', '', 'Moss', 2029),
    (45, 40, 'Eve', '', 'Park', 2027),
    (44, 40, 'Eve', '', 'Park', 2030);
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
		{TabroomId: 42, FirstName: "Dee", MiddleName: "Q", LastName: "Moss", GradYear: 2028, Metadata: json.RawMessage(`{"shirt":"M"}`)},
		{TabroomId: 44, FirstName: "Eve", LastName: "Park", GradYear: 2030, Metadata: json.RawMessage(`null`)},
		{TabroomId: 45, FirstName: "Eve", LastName: "Park", GradYear: 2027, Metadata: json.RawMessage(`null`)},
		{TabroomId: 41, FirstName: "Ana", LastName: "Zamora", GradYear: 2027,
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
