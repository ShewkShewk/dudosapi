//go:build e2e

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Golden files hold a scenario's expected values as JSON, for fixtures too
// large to keep as Go literals (see dudaSeasonScenario).
//
// Regenerate them from the code's actual output with:
//
//	UPDATE_E2E_GOLDENS=1 go test -tags=e2e -run TestImportScenarios ./...
//
// In that mode runScenario writes each golden-backed scenario's responses to
// its file instead of asserting against it; scenarios without a golden file
// are still asserted as usual. The output is a snapshot of current behavior,
// so review the diff before committing it: an unexpected change there is a
// regression, not something to accept blindly.
const updateGoldensEnv = "UPDATE_E2E_GOLDENS"

func updatingGoldens() bool {
	return os.Getenv(updateGoldensEnv) != ""
}

// goldenFile is the on-disk shape of testdata/e2e/golden/*.want.json. Each
// field maps one-to-one onto an e2eScenario want field. Summary, Schools and
// Tournaments are global, so in a multi-tournament sequence they hold the
// cumulative values after that scenario's own import. Participation is global
// too, and only present for the last scenario of a sequence. The awards are
// keyed by event id.
type goldenFile struct {
	Pairings             TournamentPairings           `json:"pairings"`
	SchoolsStatus        TournamentSchoolsStatus      `json:"schoolsStatus"`
	EventSchoolCounts    TournamentEventSchoolCounts  `json:"eventSchoolCounts"`
	Schools              []School                     `json:"schools"`
	Events               []Event                      `json:"events"`
	Summary              Summary                      `json:"summary"`
	Tournaments          []Tournament                 `json:"tournaments"`
	SchoolResults        []TournamentSchoolResult     `json:"schoolResults"`
	SpeakerAwards        map[int32][]SpeakerAward     `json:"speakerAwards"`
	EntryAwards          map[int32][]EntryAward       `json:"entryAwards"`
	Participation        []StudentParticipationReport `json:"participation,omitempty"`
	PairingsHTMLContains []string                     `json:"pairingsHTMLContains"`
	StatusHTMLContains   []string                     `json:"statusHTMLContains"`
}

// goldenFileScenario builds an e2eScenario for testdata/e2e/<slug>.json whose
// expected values come from testdata/e2e/golden/<slug>.want.json. When
// regenerating, a missing golden file is fine: it gets created.
func goldenFileScenario(slug string, tournamentID int, date, name string) e2eScenario {
	sc := e2eScenario{
		name:           name,
		tournamentID:   tournamentID,
		tournamentDate: date,
		tournamentName: name,
		fixturePath:    "testdata/e2e/" + slug + ".json",
		goldenFile:     "testdata/e2e/golden/" + slug + ".want.json",
	}

	raw, err := os.ReadFile(sc.goldenFile)
	if errors.Is(err, fs.ErrNotExist) && updatingGoldens() {
		return sc
	}
	if err != nil {
		panic(fmt.Sprintf("read golden %s: %v (regenerate with %s=1)", sc.goldenFile, err, updateGoldensEnv))
	}
	var g goldenFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&g); err != nil {
		panic(fmt.Sprintf("decode golden %s: %v", sc.goldenFile, err))
	}

	sc.wantPairings = g.Pairings
	sc.wantSchoolsStatus = g.SchoolsStatus
	sc.wantEventSchoolCounts = g.EventSchoolCounts
	sc.wantSummary = g.Summary
	sc.wantSchools = g.Schools
	sc.wantEvents = g.Events
	sc.wantTournaments = g.Tournaments
	sc.wantSchoolResults = g.SchoolResults
	sc.wantSpeakerAwards = g.SpeakerAwards
	sc.wantEntryAwards = g.EntryAwards
	sc.wantParticipation = g.Participation
	sc.wantPairingsHTMLContains = g.PairingsHTMLContains
	sc.wantStatusHTMLContains = g.StatusHTMLContains
	return sc
}

// writeGolden records got as sc's golden file. The HTML substrings are
// derived from the JSON responses: every event's round header plus its first
// aff entry, and every school's colored check-in cell. They are checked
// against the HTML actually published, so a template change that breaks
// that derivation fails here rather than writing an unsatisfiable golden.
func writeGolden(t *testing.T, sc e2eScenario, got goldenFile, pairingsHTML, statusHTML string) {
	t.Helper()

	got.PairingsHTMLContains = []string{}
	for _, ep := range got.Pairings.EventPairings {
		got.PairingsHTMLContains = append(got.PairingsHTMLContains,
			html.EscapeString(fmt.Sprintf("%s Round #%d @ %s", ep.Name, ep.Number, ep.StartTime)))
		if len(ep.Pairings) > 0 && ep.Pairings[0].AffEntry != nil {
			got.PairingsHTMLContains = append(got.PairingsHTMLContains, html.EscapeString(ep.Pairings[0].AffEntry.Name))
		}
	}
	got.StatusHTMLContains = []string{}
	for _, s := range got.SchoolsStatus.SchoolsStatus {
		color := "red"
		if s.CheckedIn {
			color = "green"
		}
		got.StatusHTMLContains = append(got.StatusHTMLContains,
			fmt.Sprintf(`<td style="color: %s; font-weight: bold;">%s</td>`, color, html.EscapeString(s.Name)))
	}

	for _, want := range got.PairingsHTMLContains {
		if !strings.Contains(pairingsHTML, want) {
			t.Fatalf("%s: derived substring %q not in published pairings.html", sc.goldenFile, want)
		}
	}
	for _, want := range got.StatusHTMLContains {
		if !strings.Contains(statusHTML, want) {
			t.Fatalf("%s: derived substring %q not in published status.html", sc.goldenFile, want)
		}
	}

	out, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatalf("marshal golden %s: %v", sc.goldenFile, err)
	}
	if err := os.MkdirAll(filepath.Dir(sc.goldenFile), 0o755); err != nil {
		t.Fatalf("create golden dir: %v", err)
	}
	if err := os.WriteFile(sc.goldenFile, append(out, '\n'), 0o644); err != nil {
		t.Fatalf("write golden %s: %v", sc.goldenFile, err)
	}
	t.Logf("wrote %s", sc.goldenFile)
}
