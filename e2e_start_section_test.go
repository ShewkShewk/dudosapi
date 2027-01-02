//go:build e2e

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// fakeTabroomReply is the answer to an attempt to start a judge.
type fakeTabroomReply struct {
	status int
	body   string
}

// newFakeTabroomApiServer fakes Tabroom's JSON API, which is a separate host
// from the one newFakeTabroomServer fakes. It records each start request in
// *calls and accepts it, unless replies has an answer for that judge id.
func newFakeTabroomApiServer(t *testing.T, calls *[]string, replies map[string]fakeTabroomReply) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/tab/{tourn}/round/{round}/attendance", func(w http.ResponseWriter, r *http.Request) {
		judge := r.FormValue("judge")
		*calls = append(*calls, fmt.Sprintf("tourn=%s round=%s section=%s judge=%s person=%s %s=%s",
			r.PathValue("tourn"), r.PathValue("round"), r.FormValue("panel"), judge,
			r.FormValue("target_id"), r.FormValue("setting_name"), r.FormValue("property_name")))
		reply, ok := replies[judge]
		if !ok {
			reply = fakeTabroomReply{http.StatusCreated, `{"error":false,"message":"started"}`}
		}
		w.WriteHeader(reply.status)
		fmt.Fprint(w, reply.body)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func startCall(section, judge int) string {
	return fmt.Sprintf("tourn=1 round=500 section=%d judge=%d person=%d judge_started=0", section, judge, judge+1000)
}

func TestStartSection(t *testing.T) {
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	seedSchoolCleanupData(t, ctx, pool)
	// Judge 9 has no Tabroom account. Every judge has a ballot per entry.
	_, err = pool.Exec(ctx, `
INSERT INTO rounds (id, event_id, number, start_time, published) VALUES (500, 100, 1, '2027-01-01 09:00', true);
INSERT INTO sections (id, round_id, flight) VALUES (1, 500, 1), (2, 500, 1), (3, 500, 1), (4, 500, 1), (5, 500, 1);
INSERT INTO judges (id, tournament_id, person_id, first_name, last_name) VALUES
    (6, 1, 1006, 'f', 'l'), (7, 1, 1007, 'f', 'l'), (8, 1, 1008, 'f', 'l'), (9, 1, 0, 'f', 'l');
INSERT INTO ballots (id, section_id, judge_id, side, entry_id, started) VALUES
    (1, 1, 6, 'AFF', 1001, false), (2, 1, 6, 'NEG', 1002, false),
    (3, 1, 7, 'AFF', 1001, false), (4, 1, 7, 'NEG', 1002, false),
    (5, 2, 8, 'AFF', 1001, false),
    (6, 3, NULL, 'AFF', 1001, false),
    (7, 4, 9, 'AFF', 1001, false), (8, 4, 6, 'AFF', 1001, false);`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	tabroomServer := newFakeTabroomServer()
	t.Cleanup(tabroomServer.Close)

	both := []string{startCall(1, 6), startCall(1, 7)}
	for _, c := range []struct {
		name       string
		id         string
		replies    map[string]fakeTabroomReply
		noApi      bool
		wantStatus int
		wantBody   string
		wantCalls  []string
	}{
		{name: "every judge, once each", id: "1", wantStatus: 204, wantCalls: both},
		{name: "only the section's judges", id: "2", wantStatus: 204, wantCalls: []string{startCall(2, 8)}},
		{name: "one judge fails, the other is started", id: "1",
			replies:    map[string]fakeTabroomReply{"6": {500, "oops"}},
			wantStatus: 502, wantCalls: both,
			wantBody: "handleStartSection: started 1 of 2 judges: unable to mark a judge as started in Tabroom\n"},
		{name: "access denied stops", id: "1",
			replies:    map[string]fakeTabroomReply{"6": {403, `{"detail":"You do not have permission to write on tourn: 1"}`}},
			wantStatus: 502, wantCalls: both[:1],
			wantBody: "handleStartSection: started 0 of 2 judges: Tabroom denied access to the tournament\n"},
		{name: "session rejected twice stops", id: "1",
			replies:    map[string]fakeTabroomReply{"6": {401, `{}`}},
			wantStatus: 502, wantCalls: []string{both[0], both[0]},
			wantBody: "handleStartSection: started 0 of 2 judges: Tabroom rejected the session\n"},
		{name: "judge without an account", id: "4", wantStatus: 409, wantCalls: []string{startCall(4, 6)},
			wantBody: "handleStartSection: started 1 of 2 judges: a judge has no Tabroom account\n"},
		{name: "ballot without a judge", id: "3", wantStatus: 409, wantBody: "section has no judges\n"},
		{name: "no ballots", id: "5", wantStatus: 409, wantBody: "section has no judges\n"},
		{name: "API hostname not set", id: "1", noApi: true, wantStatus: 500,
			wantBody: "handleStartSection: started 0 of 2 judges: TABROOM_API_HOSTNAME is not set\n"},
		{name: "unknown section", id: "404", wantStatus: 404, wantBody: "section not found\n"},
		{name: "not a number", id: "abc", wantStatus: 400, wantBody: "invalid section id\n"},
		{name: "over 32 bits", id: "4294967297", wantStatus: 400, wantBody: "invalid section id\n"}, // 1 if wrapped
	} {
		t.Run(c.name, func(t *testing.T) {
			var calls []string
			apiURL := ""
			if !c.noApi {
				apiURL = newFakeTabroomApiServer(t, &calls, c.replies).URL
			}
			handler, err := NewServer(&Config{
				tabroomConfig:      &TabroomConfig{hostname: tabroomServer.URL, apiHostname: apiURL, username: "test-user", password: "test-password"},
				dbConnectionString: pgDSN(ctx),
			})
			if err != nil {
				t.Fatalf("NewServer: %v", err)
			}
			appServer := httptest.NewServer(handler)
			defer appServer.Close()

			status, body := request(t, http.MethodPost, appServer.URL+"/sections/"+c.id+"/start", "")
			if status != c.wantStatus || body != c.wantBody {
				t.Errorf("got %d %q, want %d %q", status, body, c.wantStatus, c.wantBody)
			}
			if !slices.Equal(calls, c.wantCalls) {
				t.Errorf("Tabroom calls = %q, want %q", calls, c.wantCalls)
			}
		})
	}
}
