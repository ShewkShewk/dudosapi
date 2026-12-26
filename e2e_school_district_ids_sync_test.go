//go:build e2e

package main

import (
	"fmt"
	"net/http"
	"testing"
)

func TestSyncSchoolStudentDistrictIds(t *testing.T) {
	// School 40 has every kind of student; 50, 60 and 70 each fail in one way; 80
	// has no students. 70's student has no page in Tabroom, a generic failure.
	tabroomStudents := map[int]fakeTabroomStudent{
		1:  {districtId: "5001"}, // in another school
		41: {districtId: "5041"},
		42: {districtId: "5042"},
		43: {districtId: ""},
		44: {districtId: ""},
		51: {errMessage: "You do not have access to that chapter"},
		61: {errMessage: "You are not logged in"},
	}
	// School 90 is denied only at its 16th student. That lookup has to wait for
	// one of the first 15 to finish, so at least one district id is fetched.
	for id := 901; id <= 900+districtIdSyncConcurrency; id++ {
		tabroomStudents[id] = fakeTabroomStudent{districtId: "5900"}
	}
	tabroomStudents[901+districtIdSyncConcurrency] = fakeTabroomStudent{errMessage: "You do not have access to that chapter"}

	ctx, pool, baseURL := startStudentTest(t, tabroomStudents)
	_, err := pool.Exec(ctx, `
INSERT INTO schools (id, name) VALUES (40, 'S'), (50, 'S'), (60, 'S'), (70, 'S'), (80, 'S'), (90, 'S');
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES
    (41, 40, 'f', '', 'l', 2027),
    (42, 40, 'f', '', 'l', 2027),
    (43, 40, 'f', '', 'l', 2027),
    (44, 40, 'f', '', 'l', 2027),
    (51, 50, 'f', '', 'l', 2027),
    (61, 60, 'f', '', 'l', 2027),
    (71, 70, 'f', '', 'l', 2027);
INSERT INTO student_metadata (id, metadata) VALUES
    (41, '{"shirt": "M"}'),
    (42, '{"districtId": "942"}'),
    (43, '{"districtId": "943"}'),
    (51, '{"districtId": "951"}');`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	_, err = pool.Exec(ctx, `
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year)
SELECT id, 90, 'f', '', 'l', 2027 FROM generate_series(901, $1::int) AS id`, 901+districtIdSyncConcurrency)
	if err != nil {
		t.Fatalf("seed school 90: %v", err)
	}

	assertSync := func(school string, wantStatus int, wantBody string) {
		t.Helper()
		status, body := request(t, http.MethodPost, baseURL+"/schools/"+school, "")
		if status != wantStatus || body != wantBody {
			t.Errorf("school %s: got %d %q, want %d %q", school, status, body, wantStatus, wantBody)
		}
	}
	assertStored := func(label string, want ...string) {
		t.Helper()
		assertDeepEqual(t, label, want, queryStrings(t, ctx, pool,
			"SELECT id || ' ' || metadata::text FROM student_metadata WHERE id < 900 ORDER BY id"))
	}
	const path = "/students/district-ids/sync"
	const prefix = "handleSyncSchoolStudentDistrictIds: "

	assertSync("40"+path, http.StatusOK, "")
	assertStored("metadata after sync",
		`41 {"shirt": "M", "districtId": "5041"}`,
		`42 {"districtId": "942"}`,
		`43 {"districtId": "943"}`,
		`51 {"districtId": "951"}`)

	// Failures and requests that sync nothing. 51 is only looked up with force.
	assertSync("50"+path, http.StatusOK, "")
	assertSync("50"+path+"?force=true", http.StatusBadGateway, prefix+"Tabroom denied access to the student's school, sync stopped early\n")
	assertSync("60"+path, http.StatusBadGateway, prefix+"Tabroom rejected the session, sync stopped early\n")
	assertSync("70"+path, http.StatusBadGateway, prefix+"unable to look up student in Tabroom, sync stopped early\n")
	assertSync("80"+path+"?force=true", http.StatusOK, "")
	assertSync("404"+path, http.StatusNotFound, "school not found\n")
	assertSync("abc"+path, http.StatusBadRequest, "invalid school id\n")
	assertSync("4294967336"+path, http.StatusBadRequest, "invalid school id\n") // 40 if wrapped to 32 bits
	assertSync("40"+path+"?force=maybe", http.StatusBadRequest, "invalid force value\n")

	assertSync("40"+path+"?force=true", http.StatusOK, "")
	assertStored("metadata after forced sync",
		`41 {"shirt": "M", "districtId": "5041"}`,
		`42 {"districtId": "5042"}`,
		`43 {"districtId": "943"}`,
		`51 {"districtId": "951"}`)

	assertSync("90"+path, http.StatusBadGateway, prefix+"Tabroom denied access to the student's school, sync stopped early\n")
	stored := queryStrings(t, ctx, pool, fmt.Sprintf("SELECT id::text FROM student_metadata WHERE id BETWEEN 901 AND %d", 901+districtIdSyncConcurrency))
	if len(stored) == 0 {
		t.Error("school 90: no district ids were stored, want those fetched before access was denied")
	}
}
