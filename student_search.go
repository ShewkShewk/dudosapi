package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	// maxStudentSearchBytes is the largest search body accepted.
	maxStudentSearchBytes     = 4 << 10
	defaultStudentSearchLimit = 25
	maxStudentSearchLimit     = 100
)

// These are sent to the client.
var (
	errInvalidStudentSearch      = errors.New("body must be a JSON object with a string query and optional integer schoolId and limit")
	errEmptyStudentSearch        = errors.New("query must not be empty")
	errNullInStudentSearch       = errors.New("query must not contain a null character")
	errInvalidStudentSearchLimit = errors.New("limit must be between 1 and 100")
)

// likeEscaper makes LIKE's wildcards, and its escape character, literal.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// parseStudentSearch turns a search body into the query's parameters, with one
// escaped token per whitespace-separated word.
func parseStudentSearch(body []byte) (sqlc.SearchStudentsParams, error) {
	var none sqlc.SearchStudentsParams
	var search *struct {
		Query    *string `json:"query"`
		SchoolId *int32  `json:"schoolId"`
		Limit    *int32  `json:"limit"`
	}
	// A body of null is not an error to Unmarshal, but leaves the pointer nil.
	if err := json.Unmarshal(body, &search); err != nil || search == nil || search.Query == nil {
		return none, errInvalidStudentSearch
	}
	// Postgres text cannot hold one.
	if strings.ContainsRune(*search.Query, 0) {
		return none, errNullInStudentSearch
	}
	// With no tokens, every student would match.
	tokens := strings.Fields(*search.Query)
	if len(tokens) == 0 {
		return none, errEmptyStudentSearch
	}
	for i, token := range tokens {
		tokens[i] = likeEscaper.Replace(token)
	}
	params := sqlc.SearchStudentsParams{Tokens: tokens, MaxResults: defaultStudentSearchLimit}
	if search.SchoolId != nil {
		params.SchoolID = pgtype.Int4{Int32: *search.SchoolId, Valid: true}
	}
	if search.Limit != nil {
		if *search.Limit < 1 || *search.Limit > maxStudentSearchLimit {
			return none, errInvalidStudentSearchLimit
		}
		params.MaxResults = *search.Limit
	}
	return params, nil
}

// searchStudents returns the students the search matches, in the order of the
// SearchStudents query. Always non-nil.
func searchStudents(ctx context.Context, queries *sqlc.Queries, search sqlc.SearchStudentsParams) ([]StudentSearchResult, error) {
	results, err := queries.SearchStudents(ctx, search)
	if err != nil {
		return nil, err
	}
	toReturn := make([]StudentSearchResult, len(results))
	for i, row := range results {
		toReturn[i] = StudentSearchResult{
			TabroomId:  row.ID,
			DistrictId: districtIdOrNil(row.DistrictID),
			FirstName:  row.FirstName,
			MiddleName: row.MiddleName,
			LastName:   row.LastName,
			GradYear:   row.GradYear,
			SchoolId:   row.SchoolID,
			SchoolName: row.SchoolName.String,
		}
	}
	return toReturn, nil
}
