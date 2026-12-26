//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// startStudentMetadataTest serves the real handler over a database holding
// seedSchoolCleanupData, whose students are 1, 2 and 3.
func startStudentMetadataTest(t *testing.T) (context.Context, *pgxpool.Pool, string) {
	t.Helper()
	return startStudentTest(t, nil)
}

// startStudentTest is startStudentMetadataTest with a fake Tabroom that serves
// the given students' edit pages.
func startStudentTest(t *testing.T, tabroomStudents map[int]fakeTabroomStudent) (context.Context, *pgxpool.Pool, string) {
	t.Helper()
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	seedSchoolCleanupData(t, ctx, pool)

	tabroomServer := newFakeTabroomServerWithStudents(tabroomStudents)
	t.Cleanup(tabroomServer.Close)
	handler, err := NewServer(&Config{
		tabroomConfig:      &TabroomConfig{hostname: tabroomServer.URL, username: "test-user", password: "test-password"},
		dbConnectionString: pgDSN(ctx),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	appServer := httptest.NewServer(handler)
	t.Cleanup(appServer.Close)
	return ctx, pool, appServer.URL
}

// request sends body to url and returns the response's status and body.
func request(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build %s %s: %v", method, url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: read body: %v", method, url, err)
	}
	return resp.StatusCode, string(got)
}

// assertMetadata checks that a request answers 200 with want as its document.
func assertMetadata(t *testing.T, method, url, body, want string) {
	t.Helper()
	status, got := request(t, method, url, body)
	if status != http.StatusOK {
		t.Fatalf("%s %s %s: status = %d: %s", method, url, body, status, got)
	}
	var wantDoc, gotDoc map[string]any
	if err := json.Unmarshal([]byte(want), &wantDoc); err != nil {
		t.Fatalf("unmarshal want: %v", err)
	}
	if err := json.Unmarshal([]byte(got), &gotDoc); err != nil {
		t.Fatalf("%s %s: unmarshal %s: %v", method, url, got, err)
	}
	assertDeepEqual(t, fmt.Sprintf("%s %s %s", method, url, body), wantDoc, gotDoc)
}

func TestPatchStudentMetadata(t *testing.T) {
	_, _, baseURL := startStudentMetadataTest(t)
	url := baseURL + "/students/1/metadata"

	steps := []struct{ patch, want string }{
		{`{"shirt": "M", "diet": "vegan", "phone": {"home": "1", "cell": "2"}}`,
			`{"shirt": "M", "diet": "vegan", "phone": {"home": "1", "cell": "2"}}`},
		{`{"districtId": "5001"}`,
			`{"shirt": "M", "diet": "vegan", "phone": {"home": "1", "cell": "2"}, "districtId": "5001"}`},
		// Sets, removes, and replaces a nested object whole, nulls included.
		{`{"shirt": "L", "diet": null, "phone": {"home": null}, "absent": null}`,
			`{"shirt": "L", "phone": {"home": null}, "districtId": "5001"}`},
		{`{}`, `{"shirt": "L", "phone": {"home": null}, "districtId": "5001"}`},
	}
	for _, s := range steps {
		assertMetadata(t, http.MethodPatch, url, s.patch, s.want)
		assertMetadata(t, http.MethodGet, url, "", s.want)
	}

	districtIds := func() map[int32]*string {
		t.Helper()
		var active []TournamentActiveStudent
		getJSON(t, baseURL+"/tournaments/1/reports/students/active", &active)
		got := make(map[int32]*string)
		for _, student := range active {
			got[student.TabroomId] = student.DistrictId
		}
		return got
	}
	assertDeepEqual(t, "reported district ids", map[int32]*string{1: ptr("5001"), 2: nil, 3: nil}, districtIds())

	assertMetadata(t, http.MethodPatch, url, `{"districtId": null, "shirt": null, "phone": null}`, `{}`)
	assertMetadata(t, http.MethodGet, url, "", `{}`)
	assertDeepEqual(t, "reported district ids after removal", map[int32]*string{1: nil, 2: nil, 3: nil}, districtIds())

	// Removing keys from a student with no metadata yet starts an empty document.
	assertMetadata(t, http.MethodPatch, baseURL+"/students/2/metadata", `{"shirt": null}`, `{}`)
}

func TestStudentMetadataErrors(t *testing.T) {
	ctx, pool, baseURL := startStudentMetadataTest(t)
	const overInt32 = "4294967297" // 1 if wrapped to 32 bits, a student who exists

	cases := []struct {
		name, method, id, body string
		wantStatus             int
		wantBody               string
	}{
		{"get invalid id", http.MethodGet, "abc", "", http.StatusBadRequest, "invalid student id"},
		{"get id over int32", http.MethodGet, overInt32, "", http.StatusBadRequest, "invalid student id"},
		{"get no metadata", http.MethodGet, "1", "", http.StatusNotFound, "student metadata not found"},
		{"get unknown student", http.MethodGet, "404", "", http.StatusNotFound, "student metadata not found"},
		{"patch invalid id", http.MethodPatch, "abc", `{}`, http.StatusBadRequest, "invalid student id"},
		{"patch id over int32", http.MethodPatch, overInt32, `{}`, http.StatusBadRequest, "invalid student id"},
		{"patch unknown student", http.MethodPatch, "404", `{"a": 1}`, http.StatusNotFound, "student not found"},
		{"patch not an object", http.MethodPatch, "1", `[]`, http.StatusBadRequest, errMetadataNotObject.Error()},
		{"patch bad district id", http.MethodPatch, "1", `{"districtId": 5}`, http.StatusBadRequest, errInvalidDistrictId.Error()},
		{"patch NUL in value", http.MethodPatch, "1", `{"a": "\u0000"}`, http.StatusBadRequest, "body contains JSON that cannot be stored"},
		{"patch NUL in removed key", http.MethodPatch, "1", `{"\u0000": null}`, http.StatusBadRequest, "body contains JSON that cannot be stored"},
		{"patch number out of range", http.MethodPatch, "1", `{"a": 1e999999}`, http.StatusBadRequest, "body contains JSON that cannot be stored"},
		{"patch too large", http.MethodPatch, "1", `{"a": "` + strings.Repeat("x", maxStudentMetadataPatchBytes) + `"}`, http.StatusRequestEntityTooLarge, "body too large"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, body := request(t, c.method, baseURL+"/students/"+c.id+"/metadata", c.body)
			if status != c.wantStatus || body != c.wantBody+"\n" {
				t.Errorf("got %d %q, want %d %q", status, body, c.wantStatus, c.wantBody+"\n")
			}
		})
	}
	assertDeepEqual(t, "students with metadata", []int32{}, queryIds(t, ctx, pool, "SELECT id FROM student_metadata ORDER BY id"))
}

// TestConcurrentStudentMetadataPatches checks that simultaneous patches of
// different keys, starting from no metadata at all, are all kept.
func TestConcurrentStudentMetadataPatches(t *testing.T) {
	_, _, baseURL := startStudentMetadataTest(t)
	url := baseURL + "/students/1/metadata"
	want := make(map[string]int)
	var wg sync.WaitGroup
	for i := range 20 {
		key := fmt.Sprintf("key%d", i)
		want[key] = i
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodPatch, url, strings.NewReader(fmt.Sprintf(`{%q: %d}`, key, i)))
			if err != nil {
				t.Errorf("build PATCH %s: %v", key, err)
				return
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Errorf("PATCH %s: %v", key, err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("PATCH %s: status = %d", key, resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	var got map[string]int
	getJSON(t, url, &got)
	assertDeepEqual(t, "metadata after concurrent patches", want, got)
}

// TestStudentMetadataOutlivesStudent checks that metadata survives its student
// being deleted along with their last tournament, can still be changed then,
// and still belongs to them once they are inserted again - which is what every
// re-import does.
func TestStudentMetadataOutlivesStudent(t *testing.T) {
	ctx, pool, baseURL := startStudentMetadataTest(t)
	url := baseURL + "/students/1/metadata"
	assertMetadata(t, http.MethodPatch, url, `{"shirt": "M"}`, `{"shirt": "M"}`)

	// Student 1 is entered in tournament 1 only, so goes with it.
	deleteTournament(t, baseURL+"/tournaments/1")
	assertDeepEqual(t, "students after delete", []int32{2, 3}, queryIds(t, ctx, pool, "SELECT id FROM students ORDER BY id"))
	assertMetadata(t, http.MethodGet, url, "", `{"shirt": "M"}`)
	assertMetadata(t, http.MethodPatch, url, `{"diet": "vegan"}`, `{"shirt": "M", "diet": "vegan"}`)

	_, err := pool.Exec(ctx, `
INSERT INTO schools (id, name) VALUES (10, 'School Ten');
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES (1, 10, 'f', '', 'l', 2027);`)
	if err != nil {
		t.Fatalf("re-insert student: %v", err)
	}
	assertDeepEqual(t, "students joined to metadata", []int32{1},
		queryIds(t, ctx, pool, "SELECT students.id FROM students JOIN student_metadata USING (id)"))
	assertMetadata(t, http.MethodGet, url, "", `{"shirt": "M", "diet": "vegan"}`)
}
