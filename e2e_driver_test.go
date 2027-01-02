//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// runScenario drives the real, unmodified NewServer handler through the
// whole workflow - import one or more tournaments from a fake Tabroom server
// seeded with every scenario's fixture, then read each one back via every
// read endpoint - and checks both the JSON API responses and what actually
// landed in the published GCS bucket against each scenario's expected
// values.
//
// Scenarios are imported in the order given, and pairings/schools-status/HTML
// are asserted immediately after each import - so passing more than one
// scenario also exercises (and proves) that a later import overwrites the
// previously published pairings.html/status.html. Summary counts and the
// student participation report are global across all tournaments in the DB, so
// only the last scenario's wantSummary and wantParticipation are checked, once,
// after every import has run; earlier scenarios' are ignored when composing a
// multi-tournament run.
//
// The fake Tabroom lists every scenario's tournament from the start, so
// wantTournaments covers the ones still to be imported too. A scenario given
// twice, to test a re-import, is listed once.
//
// With UPDATE_E2E_GOLDENS=1, a scenario that has a goldenFile has its
// responses written to that file instead of asserted (see e2e_golden_test.go).
func runScenario(t *testing.T, scenarios ...e2eScenario) {
	t.Helper()
	if len(scenarios) == 0 {
		t.Fatal("runScenario: no scenarios given")
	}
	resetDB(t)
	ctx := context.Background()

	var tabroomTournaments []fakeTabroomTournament
	for _, sc := range scenarios {
		if slices.ContainsFunc(tabroomTournaments, func(t fakeTabroomTournament) bool { return t.id == sc.tournamentID }) {
			continue
		}
		fixture, err := os.ReadFile(sc.fixturePath)
		if err != nil {
			t.Fatalf("read fixture %s: %v", sc.fixturePath, err)
		}
		tabroomTournaments = append(tabroomTournaments, fakeTabroomTournament{
			id:       sc.tournamentID,
			date:     sc.tournamentDate,
			name:     sc.tournamentName,
			dataJSON: fixture,
		})
	}
	tabroomServer := newFakeTabroomServer(tabroomTournaments...)
	defer tabroomServer.Close()

	cfg := &Config{
		tabroomConfig: &TabroomConfig{
			hostname: tabroomServer.URL,
			username: "test-user",
			password: "test-password",
		},
		dbConnectionString: pgDSN(ctx),
	}

	handler, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	appServer := httptest.NewServer(handler)
	defer appServer.Close()

	storageClient, err := getStorageClient(ctx)
	if err != nil {
		t.Fatalf("getStorageClient: %v", err)
	}
	defer storageClient.Close()

	updating := updatingGoldens()
	for i, sc := range scenarios {
		postImport(t, fmt.Sprintf("%s/tournaments/%d/import", appServer.URL, sc.tournamentID))

		var pairings TournamentPairings
		getJSON(t, fmt.Sprintf("%s/tournaments/%d/pairings/latest", appServer.URL, sc.tournamentID), &pairings)

		var status TournamentSchoolsStatus
		getJSON(t, fmt.Sprintf("%s/tournaments/%d/schools/status", appServer.URL, sc.tournamentID), &status)

		var eventSchoolCounts TournamentEventSchoolCounts
		getJSON(t, fmt.Sprintf("%s/tournaments/%d/events/schools", appServer.URL, sc.tournamentID), &eventSchoolCounts)

		var schools = make([]School, len(sc.wantSchools))
		getJSON(t, fmt.Sprintf("%s/schools", appServer.URL), &schools)

		var events = make([]Event, len(sc.wantEvents))
		getJSON(t, fmt.Sprintf("%s/tournaments/%d/events", appServer.URL, sc.tournamentID), &events)

		var tournaments []Tournament
		getJSON(t, appServer.URL+"/tournaments", &tournaments)

		var schoolResults []TournamentSchoolResult
		getJSON(t, fmt.Sprintf("%s/tournaments/%d/schools/results", appServer.URL, sc.tournamentID), &schoolResults)
		sortSchoolResults(schoolResults)

		// No limit is given, so an event with more than 100 awards also pins
		// down the default one.
		speakerAwards := make(map[int32][]SpeakerAward)
		entryAwards := make(map[int32][]EntryAward)
		for _, event := range events {
			awardsURL := fmt.Sprintf("%s/tournaments/%d/events/%d/awards", appServer.URL, sc.tournamentID, event.Id)
			var speakers []SpeakerAward
			getJSON(t, awardsURL+"/speakers", &speakers)
			speakerAwards[event.Id] = speakers
			var entries []EntryAward
			getJSON(t, awardsURL+"/entries", &entries)
			entryAwards[event.Id] = entries
		}

		if updating && sc.goldenFile != "" {
			// Summary is global, so record its cumulative value after this
			// import; only the last scenario's is ever asserted.
			var summary Summary
			getJSON(t, appServer.URL+"/summary", &summary)
			// The participation report is global too, but large, so it is only
			// recorded where it is asserted.
			var participation []StudentParticipationReport
			if i == len(scenarios)-1 {
				getJSON(t, appServer.URL+"/reports/students/participation", &participation)
			}
			writeGolden(t, sc, goldenFile{
				Pairings:          pairings,
				SchoolsStatus:     status,
				EventSchoolCounts: eventSchoolCounts,
				Schools:           schools,
				Events:            events,
				Summary:           summary,
				Tournaments:       tournaments,
				SchoolResults:     schoolResults,
				SpeakerAwards:     speakerAwards,
				EntryAwards:       entryAwards,
				Participation:     participation,
			}, readGcsBlob(t, ctx, storageClient, "pairings.html"), readGcsBlob(t, ctx, storageClient, "status.html"))
			continue
		}

		assertDeepEqual(t, "pairings", sc.wantPairings, pairings)
		assertDeepEqual(t, "schools status", sc.wantSchoolsStatus, status)
		assertDeepEqual(t, "event school counts", sc.wantEventSchoolCounts, eventSchoolCounts)
		assertDeepEqual(t, "schools", sc.wantSchools, schools)
		assertDeepEqual(t, "events", sc.wantEvents, events)
		assertDeepEqual(t, "tournaments", sc.wantTournaments, tournaments)
		assertDeepEqual(t, "school results", sc.wantSchoolResults, schoolResults)
		assertDeepEqual(t, "speaker awards", sc.wantSpeakerAwards, speakerAwards)
		assertDeepEqual(t, "entry awards", sc.wantEntryAwards, entryAwards)

		pairingsHTML := readGcsBlob(t, ctx, storageClient, "pairings.html")
		for _, want := range sc.wantPairingsHTMLContains {
			if !strings.Contains(pairingsHTML, want) {
				t.Errorf("pairings.html missing %q", want)
			}
		}

		statusHTML := readGcsBlob(t, ctx, storageClient, "status.html")
		for _, want := range sc.wantStatusHTMLContains {
			if !strings.Contains(statusHTML, want) {
				t.Errorf("status.html missing %q", want)
			}
		}
	}

	last := scenarios[len(scenarios)-1]
	if updating && last.goldenFile != "" {
		return // its summary and participation were just written to its golden file
	}
	var summary Summary
	getJSON(t, appServer.URL+"/summary", &summary)
	assertDeepEqual(t, "summary", last.wantSummary, summary)
	var participation []StudentParticipationReport
	getJSON(t, appServer.URL+"/reports/students/participation", &participation)
	assertDeepEqual(t, "student participation", last.wantParticipation, participation)
}

// sortSchoolResults orders results by school id, and each school's events by
// event id: the API documents both as being in no particular order.
func sortSchoolResults(results []TournamentSchoolResult) {
	slices.SortFunc(results, func(a, b TournamentSchoolResult) int { return int(a.SchoolId - b.SchoolId) })
	for _, result := range results {
		slices.SortFunc(result.Events, func(a, b TournamentSchoolEventResult) int { return int(a.Id - b.Id) })
	}
}

// assertDeepEqual compares got against want and, on mismatch, prints both
// as indented JSON so it's clear which field(s) differ - one comparison
// function shared by every scenario instead of a bespoke assert function
// per test.
func assertDeepEqual(t *testing.T, label string, want, got any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("%s mismatch:\n--- want ---\n%s\n--- got ---\n%s", label, wantJSON, gotJSON)
	}
}

func ptr[T any](v T) *T {
	return &v
}
