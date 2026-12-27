//go:build e2e

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestSearchStudents(t *testing.T) {
	ctx, pool, baseURL := startStudentMetadataTest(t)
	url := baseURL + "/students/search"

	// None of these students has an entry: search covers every stored student.
	_, err := pool.Exec(ctx, `
INSERT INTO schools (id, name) VALUES (60, 'School Sixty'), (70, NULL);
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (61, 60, 'Janeqa', '', 'Smithq', 2027),
    (62, 60, 'Smithqa', 'Lee', 'Abbott', 2028),
    (63, 70, 'Janeqa', 'Marie', 'Smithq', 2029),
    (64, 70, 'Cy', '', 'Zed_q%\x', 2030),
    (65, 70, 'Cy', '', 'Zedaqbcx', 2030);
INSERT INTO student_metadata (id, metadata) VALUES (61, '{"districtId": "6001"}'), (62, '{"shirt": "M"}');`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	status, body := request(t, http.MethodPost, url, `{"query": "smithq"}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}
	var full []StudentSearchResult
	if err := json.Unmarshal([]byte(body), &full); err != nil {
		t.Fatalf("decode: %v", err)
	}
	districtId := "6001"
	// Abbott sorts last: only their first name matches.
	assertDeepEqual(t, "search smithq", []StudentSearchResult{
		{TabroomId: 61, DistrictId: &districtId, FirstName: "Janeqa", LastName: "Smithq", GradYear: 2027, SchoolId: 60, SchoolName: "School Sixty"},
		{TabroomId: 63, FirstName: "Janeqa", MiddleName: "Marie", LastName: "Smithq", GradYear: 2029, SchoolId: 70},
		{TabroomId: 62, FirstName: "Smithqa", MiddleName: "Lee", LastName: "Abbott", GradYear: 2028, SchoolId: 60, SchoolName: "School Sixty"},
	}, full)

	for _, c := range []struct {
		body string
		want []int32
	}{
		{`{"query": "janeqa smithq"}`, []int32{61, 63}},
		{`{"query": "  SMITHQ\tjaneqa "}`, []int32{61, 63}},
		{`{"query": "smithq marie"}`, []int32{63}},  // middle name
		{`{"query": "mithq"}`, []int32{62, 61, 63}}, // no last name starts with it
		{`{"query": "smithq nobody"}`, []int32{}},
		{`{"query": "smithq", "schoolId": 60}`, []int32{61, 62}},
		{`{"query": "smithq", "schoolId": 404}`, []int32{}},
		{`{"query": "smithq", "limit": 1}`, []int32{61}},
		{`{"query": "smithq", "schoolId": null, "limit": null}`, []int32{61, 63, 62}},
		// Wildcards are literal.
		{`{"query": "zed_q"}`, []int32{64}},
		{`{"query": "q%"}`, []int32{64}},
		{`{"query": "\\x"}`, []int32{64}},
	} {
		status, body := request(t, http.MethodPost, url, c.body)
		if status != http.StatusOK {
			t.Errorf("%s: status = %d: %s", c.body, status, body)
			continue
		}
		var results []StudentSearchResult
		if err := json.Unmarshal([]byte(body), &results); err != nil {
			t.Fatalf("%s: decode: %v", c.body, err)
		}
		if results == nil {
			t.Errorf("%s: got null, want an array", c.body)
		}
		got := make([]int32, len(results))
		for i, result := range results {
			got[i] = result.TabroomId
		}
		assertDeepEqual(t, c.body, c.want, got)
	}

	const invalid = "body must be a JSON object with a string query and optional integer schoolId and limit\n"
	for _, c := range []struct {
		body       string
		wantStatus int
		wantBody   string
	}{
		{``, http.StatusBadRequest, invalid},
		{`null`, http.StatusBadRequest, invalid},
		{`{}`, http.StatusBadRequest, invalid},
		{`{"query": 1}`, http.StatusBadRequest, invalid},
		{`{"query": "a", "schoolId": 4294967356}`, http.StatusBadRequest, invalid}, // 60 if wrapped to 32 bits
		{`{"query": " \t"}`, http.StatusBadRequest, "query must not be empty\n"},
		{`{"query": "a\u0000"}`, http.StatusBadRequest, "query must not contain a null character\n"},
		{`{"query": "a", "limit": 0}`, http.StatusBadRequest, "limit must be between 1 and 100\n"},
		{`{"query": "a", "limit": 101}`, http.StatusBadRequest, "limit must be between 1 and 100\n"},
		{`{"query": "` + strings.Repeat("a", maxStudentSearchBytes) + `"}`, http.StatusRequestEntityTooLarge, "body too large\n"},
	} {
		status, body := request(t, http.MethodPost, url, c.body)
		if status != c.wantStatus || body != c.wantBody {
			t.Errorf("%.60s: got %d %q, want %d %q", c.body, status, body, c.wantStatus, c.wantBody)
		}
	}
}
