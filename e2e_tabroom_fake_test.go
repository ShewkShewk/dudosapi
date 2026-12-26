//go:build e2e

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
)

// fakeTabroomTournament describes one tournament served by fakeTabroomServer.
// tabroomId/date drive the /user/tourn/all.mhtml listing; dataJSON is returned
// verbatim by /api/download_data.mhtml for that id.
type fakeTabroomTournament struct {
	id       int
	date     string // YYYY-MM-DD, matches the listing page's date column
	name     string
	dataJSON []byte
}

// fakeTabroomStudent is what fakeTabroomServer's student edit page answers for
// one student: a redirect carrying errMessage if that is set, as Tabroom does
// for denied access or a rejected session, and otherwise the edit form with
// districtId, which may be empty, as its school_sid.
type fakeTabroomStudent struct {
	districtId string
	errMessage string
}

// newFakeTabroomServer is newFakeTabroomServerWithStudents with no students.
func newFakeTabroomServer(tournaments ...fakeTabroomTournament) *httptest.Server {
	return newFakeTabroomServerWithStudents(nil, tournaments...)
}

// newFakeTabroomServerWithStudents stands up an httptest.Server implementing the five
// endpoints tbapi.TabroomApi actually calls (see tbapi's auth.go/api.go):
// the login page, the login POST, the tournament listing, tournament data
// download, and the student edit page (a 404 for ids not in students). Login
// always succeeds; there's no reason to exercise tbapi's own login logic here,
// only dudosapi's use of the client.
func newFakeTabroomServerWithStudents(students map[int]fakeTabroomStudent, tournaments ...fakeTabroomTournament) *httptest.Server {
	byID := make(map[int]fakeTabroomTournament, len(tournaments))
	for _, t := range tournaments {
		byID[t.id] = t
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /index/index.mhtml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<input type="hidden" name="salt" value="test-salt">`+
			`<input type="hidden" name="sha" value="test-sha">`)
	})

	mux.HandleFunc("POST /user/login/login_save.mhtml", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "TabroomToken", Value: "test-token", Path: "/"})
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("GET /user/tourn/all.mhtml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<table>")
		for _, t := range tournaments {
			fmt.Fprintf(w, `<tr><td>%s</td><td><a href="select.mhtml?tourn_id=%d">%s</a></td></tr>`,
				t.date, t.id, t.name)
		}
		fmt.Fprint(w, "</table>")
	})

	mux.HandleFunc("POST /api/download_data.mhtml", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		id, err := strconv.Atoi(r.FormValue("tourn_id"))
		if err != nil {
			http.Error(w, "invalid tourn_id", http.StatusBadRequest)
			return
		}
		t, ok := byID[id]
		if !ok {
			http.Error(w, "unknown tourn_id", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(t.dataJSON)
	})

	mux.HandleFunc("GET /user/chapter/student_edit.mhtml", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.URL.Query().Get("student_id"))
		if err != nil {
			http.Error(w, "invalid student_id", http.StatusBadRequest)
			return
		}
		student, ok := students[id]
		if !ok {
			http.Error(w, "unknown student_id", http.StatusNotFound)
			return
		}
		if student.errMessage != "" {
			http.Redirect(w, r, "/user/home.mhtml?err="+url.QueryEscape(student.errMessage), http.StatusFound)
			return
		}
		fmt.Fprintf(w, `<input type="text" name="first" value="f"><input type="text" name="middle" value="">`+
			`<input type="text" name="last" value="l"><input type="text" name="school_sid" value="%s">`, student.districtId)
	})

	return httptest.NewServer(mux)
}
