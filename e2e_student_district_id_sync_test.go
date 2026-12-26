//go:build e2e

package main

import (
	"net/http"
	"testing"
)

func TestSyncStudentDistrictId(t *testing.T) {
	ctx, pool, baseURL := startStudentTest(t, map[int]fakeTabroomStudent{
		1:  {districtId: "5001"},
		2:  {districtId: "5002"},
		3:  {districtId: ""},
		51: {errMessage: "You do not have access to that chapter"},
		52: {errMessage: "You are not logged in"},
		// 53 is stored but has no page in Tabroom, which is a generic failure.
		54: {districtId: "5054"}, // metadata only: no longer stored
	})
	_, err := pool.Exec(ctx, `
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (51, 10, 'f', '', 'l', 2027),
    (52, 10, 'f', '', 'l', 2027),
    (53, 10, 'f', '', 'l', 2027);
INSERT INTO student_metadata (id, metadata) VALUES
    (2, '{"districtId": "999", "shirt": "M"}'),
    (3, '{"districtId": "903"}'),
    (51, '{"districtId": "951"}'),
    (52, '{"districtId": "952"}'),
    (53, '{"districtId": "953"}'),
    (54, '{"shirt": "L"}');`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	syncURL := func(id string) string { return baseURL + "/students/" + id + "/district-id/sync" }

	// 1 has no metadata yet; 2 has another district id and another key.
	assertMetadata(t, http.MethodPost, syncURL("1"), "", `{"districtId": "5001"}`)
	assertMetadata(t, http.MethodPost, syncURL("2"), "", `{"districtId": "5002", "shirt": "M"}`)

	for _, c := range []struct {
		name       string
		id         string
		wantStatus int
		wantBody   string
	}{
		{"no district id in Tabroom", "3", http.StatusNotFound, "Tabroom has no district id for this student\n"},
		{"access denied", "51", http.StatusBadGateway, "handleSyncStudentDistrictId: Tabroom denied access to the student's school\n"},
		{"session rejected", "52", http.StatusBadGateway, "handleSyncStudentDistrictId: Tabroom rejected the session\n"},
		{"other Tabroom failure", "53", http.StatusBadGateway, "handleSyncStudentDistrictId: unable to look up student in Tabroom\n"},
		{"metadata but no student", "54", http.StatusNotFound, "student not found\n"},
		{"unknown student", "404", http.StatusNotFound, "student not found\n"},
		{"not a number", "abc", http.StatusBadRequest, "invalid student id\n"},
		{"over 32 bits", "4294967297", http.StatusBadRequest, "invalid student id\n"}, // 1 if wrapped
	} {
		status, body := request(t, http.MethodPost, syncURL(c.id), "")
		if status != c.wantStatus || body != c.wantBody {
			t.Errorf("%s: got %d %q, want %d %q", c.name, status, body, c.wantStatus, c.wantBody)
		}
	}

	assertDeepEqual(t, "stored metadata", []string{
		`1 {"districtId": "5001"}`,
		`2 {"shirt": "M", "districtId": "5002"}`,
		`3 {"districtId": "903"}`,
		`51 {"districtId": "951"}`,
		`52 {"districtId": "952"}`,
		`53 {"districtId": "953"}`,
		`54 {"shirt": "L"}`,
	}, queryStrings(t, ctx, pool, "SELECT id || ' ' || metadata::text FROM student_metadata ORDER BY id"))
}
