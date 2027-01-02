package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/ShewkShewk/tbapi"
)

// errJudgeWithoutAccount means a judge has no Tabroom account linked, which
// Tabroom needs in order to mark them as started.
var errJudgeWithoutAccount = errors.New("judge has no Tabroom account")

// errStartJudge wraps every failed attempt to start a judge in Tabroom.
var errStartJudge = errors.New("unable to start judge in Tabroom")

// startSectionJudges marks each judge as started in Tabroom and returns how
// many were. A failure for one judge doesn't stop the others from being tried,
// unless it would repeat for all of them. Starting a judge twice is harmless,
// so the caller can retry the whole section.
func startSectionJudges(ctx context.Context, tb *tbapi.TabroomApi, sectionId int32, judges []sqlc.GetSectionJudgesRow) (int, error) {
	started := 0
	var errs []error
	for _, judge := range judges {
		var err error
		if judge.PersonID.Int32 == 0 {
			err = errJudgeWithoutAccount
		} else {
			err = tb.MarkJudgeStarted(ctx, tbapi.JudgeAssignment{
				TournamentId: int(judge.TournamentID.Int32),
				RoundId:      int(judge.RoundID),
				SectionId:    int(sectionId),
				JudgeId:      int(judge.JudgeID.Int32),
				PersonId:     int(judge.PersonID.Int32),
			})
		}
		if err == nil {
			started++
			continue
		}
		if !errors.Is(err, errJudgeWithoutAccount) {
			err = fmt.Errorf("%w: %w", errStartJudge, err)
		}
		errs = append(errs, fmt.Errorf("judge %d: %w", judge.JudgeID.Int32, err))
		if errors.Is(err, tbapi.ErrApiHostnameMissing) ||
			errors.Is(err, tbapi.ErrNotAuthenticated) ||
			errors.Is(err, tbapi.ErrAccessDenied) ||
			ctx.Err() != nil {
			break
		}
	}
	return started, errors.Join(errs...)
}

// startSectionFailure picks the status and reason to answer a failed start
// with. Tabroom denying access is a 502, not a 403: a 403 from the deployed
// service always means Cloud Run rejected the caller.
func startSectionFailure(err error) (int, string) {
	switch {
	case errors.Is(err, tbapi.ErrApiHostnameMissing):
		return http.StatusInternalServerError, "TABROOM_API_HOSTNAME is not set"
	case errors.Is(err, tbapi.ErrNotAuthenticated):
		return http.StatusBadGateway, "Tabroom rejected the session"
	case errors.Is(err, tbapi.ErrAccessDenied):
		return http.StatusBadGateway, "Tabroom denied access to the tournament"
	case errors.Is(err, errStartJudge):
		return http.StatusBadGateway, "unable to mark a judge as started in Tabroom"
	default: // only errJudgeWithoutAccount is left
		return http.StatusConflict, "a judge has no Tabroom account"
	}
}

// handleStartSection only changes Tabroom. The stored started flags, and so the
// published pairings, follow at the next import.
func handleStartSection(tb *tbapi.TabroomApi, queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sectionId, err := parsePathId(r)
		if err != nil {
			http.Error(w, "invalid section id", http.StatusBadRequest)
			return
		}
		judges, err := queries.GetSectionJudges(r.Context(), sectionId)
		if err != nil {
			log.Printf("handleStartSection: unable to look up section %v: %v", sectionId, err)
			http.Error(w, "handleStartSection: unable to look up section", http.StatusInternalServerError)
			return
		}
		if len(judges) == 0 {
			http.Error(w, "section not found", http.StatusNotFound)
			return
		}
		// Ballots without a judge give a row without one.
		assigned := judges[:0]
		for _, judge := range judges {
			if judge.JudgeID.Valid {
				assigned = append(assigned, judge)
			}
		}
		if len(assigned) == 0 {
			http.Error(w, "section has no judges", http.StatusConflict)
			return
		}
		started, err := startSectionJudges(r.Context(), tb, sectionId, assigned)
		if err != nil {
			log.Printf("handleStartSection: started %d of %d judges in section %v: %v", started, len(assigned), sectionId, err)
			status, reason := startSectionFailure(err)
			http.Error(w, fmt.Sprintf("handleStartSection: started %d of %d judges: %s", started, len(assigned), reason), status)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
