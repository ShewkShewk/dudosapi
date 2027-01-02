package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"cloud.google.com/go/storage"
	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/ShewkShewk/tbapi"
	"github.com/a-h/templ"
	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func NewServer(config *Config) (http.Handler, error) {
	mux := http.NewServeMux()
	ctx := context.Background()
	tb, err := getTabroomApi(config)
	if err != nil {
		return nil, err
	}
	dbConn, err := getDbExecutor(ctx, config)
	if err != nil {
		log.Printf("unable to get db connection %v", err)
		return nil, err
	}
	storageClient, err := getStorageClient(ctx)
	if err != nil {
		log.Printf("unable to get storage client %v", err)
		return nil, err
	}
	queries := sqlc.New(dbConn)
	mux.Handle("GET /reports/students/participation", handleGetStudentParticipationAwards(queries))
	mux.Handle("GET /tournaments", handleGetTournaments(tb, queries))
	mux.Handle("GET /tournaments/{id}/events", handleGetEvents(queries))
	mux.Handle("GET /tournaments/{tournId}/events/{eventId}/awards/speakers", handleGetSpeakerAwards(queries))
	mux.Handle("GET /tournaments/{tournId}/events/{eventId}/awards/entries", handleGetEntryAwards(queries))
	mux.Handle("GET /tournaments/{id}/schools/status", handleGetTournamentSchoolsStatus(queries))
	mux.Handle("GET /tournaments/{id}/schools/results", handleGetTournamentSchoolResults(queries))
	mux.Handle("GET /tournaments/{id}/events/schools", handleGetTournamentEventSchoolCounts(queries))
	mux.Handle("POST /tournaments/{id}/import", handleImportTournament(tb, dbConn, queries, storageClient))
	mux.Handle("DELETE /tournaments/{id}", handleDeleteTournament(queries))
	mux.Handle("GET /tournaments/{id}/pairings/latest", handleGetLatestPairings(dbConn, queries))
	mux.Handle("POST /sections/{id}/start", handleStartSection(tb, queries))
	mux.Handle("GET /summary", handleGetSummary(queries))
	mux.Handle("GET /schools", handleGetSchools(queries))
	mux.Handle("GET /schools/{id}/students", handleGetSchoolStudents(queries))
	mux.Handle("POST /schools/{id}/students/district-ids/sync", handleSyncSchoolStudentDistrictIds(tb, queries))
	mux.Handle("POST /students/district-ids/sync", handleSyncStudentDistrictIds(tb, queries))
	mux.Handle("POST /tournaments/{id}/students/district-ids/sync", handleSyncTournamentStudentDistrictIds(tb, queries))
	mux.Handle("GET /tournaments/{id}/reports/students/active", handleGetTournamentActiveStudents(queries))
	// A POST so that the names searched for travel in the body: otelhttp exports
	// query strings, and Cloud Run logs them.
	mux.Handle("POST /students/search", handleSearchStudents(queries))
	mux.Handle("GET /students/{id}", handleGetStudent(queries))
	mux.Handle("POST /students/{id}/district-id/sync", handleSyncStudentDistrictId(tb, queries))
	mux.Handle("GET /students/{id}/metadata", handleGetStudentMetadata(queries))
	mux.Handle("PATCH /students/{id}/metadata", handlePatchStudentMetadata(queries))
	return instrumentHandler(mux), nil
}

func handleGetStudentParticipationAwards(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		result, err := getStudentParticipationReport(r.Context(), queries)
		if err != nil {
			log.Printf("handleGetStudentParticipationAwards error while retrieving report: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetStudentParticipationAwards error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleGetTournamentSchoolsStatus(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		result, err := getTournamentSchoolsStatus(r.Context(), queries, tournId)
		if err != nil {
			log.Printf("handleGetTournamentSchoolsStatus error when retrieving school status %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetTournamentSchoolsStatus error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleGetTournamentSchoolResults(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		result, err := getTournamentSchoolResults(r.Context(), queries, tournId)
		if err != nil {
			log.Printf("handleGetTournamentSchoolResults error when retrieving school status %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetTournamentSchoolResults error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleGetSchools(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		result, err := getSchools(r.Context(), queries)
		if err != nil {
			log.Printf("handleGetSChools error when retrieving school status %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetSchools error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleGetEvents(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		result, err := getEvents(r.Context(), queries, tournId)
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetEvents error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleGetSpeakerAwards(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("tournId"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		id, err = strconv.Atoi(r.PathValue("eventId"))
		if err != nil {
			http.Error(w, "invalid event id", http.StatusBadRequest)
			return
		}
		eventId := int32(id)
		limitParameter := r.URL.Query().Get("limit")
		if limitParameter == "" {
			limitParameter = "100"
		}
		limit, err := strconv.Atoi(limitParameter)
		if err != nil || limit < 0 {
			http.Error(w, "invalid limit parameter", http.StatusBadRequest)
			return
		}
		result, err := getSpeakerAwards(r.Context(), queries, tournId, eventId, int32(limit))
		if err != nil {
			log.Printf("error trying to get speaker awards from db %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetSpeakerAwards error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleGetEntryAwards(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("tournId"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		id, err = strconv.Atoi(r.PathValue("eventId"))
		if err != nil {
			http.Error(w, "invalid event id", http.StatusBadRequest)
			return
		}
		eventId := int32(id)
		limitParameter := r.URL.Query().Get("limit")
		if limitParameter == "" {
			limitParameter = "100"
		}
		limit, err := strconv.Atoi(limitParameter)
		if err != nil || limit < 0 {
			http.Error(w, "invalid limit parameter", http.StatusBadRequest)
			return
		}
		result, err := getEntryAwards(r.Context(), queries, tournId, eventId, int32(limit))
		if err != nil {
			log.Printf("error trying to get entry awards from db %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetEntryAwards error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleGetTournamentEventSchoolCounts(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		result, err := getTournamentEventSchoolCounts(r.Context(), queries, tournId)
		if err != nil {
			log.Printf("handleGetTournamentEventSchoolCounts error when retrieving event school counts %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetTournamentEventSchoolCounts error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func getTabroomApi(config *Config) (*tbapi.TabroomApi, error) {
	tabroomConfig := config.tabroomConfig
	built, err := tbapi.NewBuilder().
		WithHostname(tabroomConfig.hostname).
		WithApiHostname(tabroomConfig.apiHostname).
		WithUsername(tabroomConfig.username).
		WithPassword(tabroomConfig.password).
		Build()
	if err != nil {
		return nil, err
	}
	return built, nil
}

func getDbExecutor(ctx context.Context, config *Config) (*pgxpool.Pool, error) {
	poolConfig, err := pgxpool.ParseConfig(config.dbConnectionString)
	if err != nil {
		return nil, err
	}
	poolConfig.ConnConfig.Tracer = newPgxTracer()
	conn, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, err
	}
	if err := otelpgx.RecordStats(conn); err != nil {
		log.Printf("unable to record db pool stats %v", err)
	}
	return conn, nil
}

func getStorageClient(ctx context.Context) (*storage.Client, error) {
	client, err := storage.NewClient(ctx)
	return client, err
}

func handleGetTournaments(tb *tbapi.TabroomApi, queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dbtourns, err := queries.GetLoadedTournaments(r.Context())
		if err != nil {
			log.Printf("handleGetTournaments SQL error %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		loadedTourns := make(map[int32]string)
		for _, t := range dbtourns {
			loadedTourns[t.ID] = t.UpdatedTime.String
		}
		tbtourns, err := tb.GetTournaments(r.Context())
		if err != nil {
			log.Printf("handleGetTournaments error from tbapi GetTournaments: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		tournaments := make([]Tournament, len(tbtourns))
		for i, tourn := range tbtourns {
			updatedTime, loaded := loadedTourns[int32(tourn.Id)]
			tournaments[i] = Tournament{
				Id:          tourn.Id,
				Date:        tourn.Date.Format(time.DateOnly),
				Name:        tourn.Name,
				Loaded:      loaded,
				UpdatedTime: updatedTime,
			}
		}
		err = encode(w, r, http.StatusOK, tournaments)
		if err != nil {
			log.Printf("handleGetTournaments error from encoding: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleImportTournament(tb *tbapi.TabroomApi, conn *pgxpool.Pool, queries *sqlc.Queries, storageClient *storage.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		tournId := int32(id)
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournament, err := tb.GetTournamentData(r.Context(), id)
		if err != nil {
			log.Printf("handleImportTournaments: unable to download tournament %v %v", tournId, err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		raw, err := json.Marshal(tournament)
		if err != nil {
			log.Printf("handleImportTournaments: unable to marshal tournament: %v %v", tournId, err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = importTournament(r.Context(), conn, queries, tournId, tournament, raw)
		if err != nil {
			log.Printf("handleImportTournaments: unable to import tournament to db: %v %v", tournId, err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = publishPairings(r.Context(), storageClient, conn, queries, tournId)
		if err != nil {
			log.Printf("handleImportTournaments: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		err = publishSchoolsStatus(r.Context(), storageClient, queries, tournId)
		if err != nil {
			log.Printf("handleImportTournaments: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}
}

func publishPairings(ctx context.Context, storageClient *storage.Client, conn *pgxpool.Pool, queries *sqlc.Queries, tournId int32) error {
	pairings, err := getLatestPairings(ctx, conn, queries, tournId)
	if err != nil {
		return fmt.Errorf("unable to get latest pairings for tournament %v after import: %w", tournId, err)
	}
	htmlPairings := pairingsToHtml(*pairings)
	bucketName := "duda_pairings"
	objectName := "pairings.html"
	if err := uploadComponent(ctx, storageClient, htmlPairings, bucketName, objectName); err != nil {
		return fmt.Errorf("unable to upload pairings for tournament %v: %w", tournId, err)
	}
	return nil
}

func publishSchoolsStatus(ctx context.Context, storageClient *storage.Client, queries *sqlc.Queries, tournId int32) error {
	status, err := getTournamentSchoolsStatus(ctx, queries, tournId)
	if err != nil {
		return fmt.Errorf("unable to get school status for tournament %v after import: %w", tournId, err)
	}
	htmlStatus := schoolsToHtml(*status)
	bucketName := "duda_pairings"
	objectName := "status.html"
	if err := uploadComponent(ctx, storageClient, htmlStatus, bucketName, objectName); err != nil {
		return fmt.Errorf("unable to upload school status for tournament %v: %w", tournId, err)
	}
	return nil
}

func uploadComponent(ctx context.Context, storageClient *storage.Client, component templ.Component, bucketName, objectName string) error {
	wc := storageClient.Bucket(bucketName).Object(objectName).NewWriter(ctx)
	wc.CacheControl = "no-store"
	if err := component.Render(ctx, wc); err != nil {
		_ = wc.Close()
		return fmt.Errorf("unable to render component: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("unable to close storage writer: %w", err)
	}
	return nil
}

func handleDeleteTournament(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		err = queries.DeleteTournament(r.Context(), int32(id))
		if err != nil {
			log.Printf("handleDeleteTournament: unable to delete %v", id)
			var pgError *pgconn.PgError
			if errors.As(err, &pgError) {
				log.Printf("batchExecErr: %v %v", pgError, pgError.Detail)
			} else {
				log.Printf("batchExecErr: %v", err.Error())
			}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleGetLatestPairings(conn *pgxpool.Pool, queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		pairings, err := getLatestPairings(r.Context(), conn, queries, tournId)
		if err != nil {
			http.Error(w, fmt.Sprintf("unable to get latest pairings for tournament %v", tournId), http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, pairings)
		if err != nil {
			log.Printf("handleGetLatestPairings error from encoding %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

func handleSyncStudentDistrictIds(tb *tbapi.TabroomApi, queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		needsUpdate, err := getStudentsForDistrictIdSync(ctx, queries, sqlc.GetStudentsForDistrictIdSyncParams{})
		if err != nil {
			http.Error(w, "handleSyncStudentDistrictIds: unable to get students with no district ids", http.StatusInternalServerError)
			return
		}
		if _, ok := syncDistrictIds(w, r, tb, queries, needsUpdate, "handleSyncStudentDistrictIds"); ok {
			w.WriteHeader(http.StatusOK)
		}
	}
}

func handleSyncTournamentStudentDistrictIds(tb *tbapi.TabroomApi, queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		force, err := parseForce(r)
		if err != nil {
			http.Error(w, "invalid force value", http.StatusBadRequest)
			return
		}
		if !requireTournament(w, r, queries, tournId, "handleSyncTournamentStudentDistrictIds") {
			return
		}
		needsUpdate, err := getStudentsForDistrictIdSync(ctx, queries, sqlc.GetStudentsForDistrictIdSyncParams{
			TournamentID: pgtype.Int4{Int32: tournId, Valid: true},
			Force:        force,
		})
		if err != nil {
			http.Error(w, "handleSyncTournamentStudentDistrictIds: unable to get students of tournament", http.StatusInternalServerError)
			return
		}
		if _, ok := syncDistrictIds(w, r, tb, queries, needsUpdate, "handleSyncTournamentStudentDistrictIds"); ok {
			w.WriteHeader(http.StatusOK)
		}
	}
}

// handleSyncSchoolStudentDistrictIds answers 502 if the school was skipped, which
// the syncs that span schools do not: here that school is the whole request.
func handleSyncSchoolStudentDistrictIds(tb *tbapi.TabroomApi, queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		schoolId, err := parsePathId(r)
		if err != nil {
			http.Error(w, "invalid school id", http.StatusBadRequest)
			return
		}
		force, err := parseForce(r)
		if err != nil {
			http.Error(w, "invalid force value", http.StatusBadRequest)
			return
		}
		if !requireSchool(w, r, queries, schoolId, "handleSyncSchoolStudentDistrictIds") {
			return
		}
		needsUpdate, err := getStudentsForDistrictIdSync(r.Context(), queries, sqlc.GetStudentsForDistrictIdSyncParams{
			SchoolID: pgtype.Int4{Int32: schoolId, Valid: true},
			Force:    force,
		})
		if err != nil {
			http.Error(w, "handleSyncSchoolStudentDistrictIds: unable to get students of school", http.StatusInternalServerError)
			return
		}
		skippedSchools, ok := syncDistrictIds(w, r, tb, queries, needsUpdate, "handleSyncSchoolStudentDistrictIds")
		if !ok {
			return
		}
		if err := skippedSchools[schoolId]; err != nil {
			http.Error(w, "handleSyncSchoolStudentDistrictIds: "+tabroomFailure(err)+", sync stopped early", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

// requireTournament reports whether tournament tournId has been imported. If it
// has not, or the lookup fails, it writes a 404 or 500 response and returns
// false. logPrefix starts its log line and its 500 body.
func requireTournament(w http.ResponseWriter, r *http.Request, queries *sqlc.Queries, tournId int32, logPrefix string) bool {
	_, err := queries.GetTournament(r.Context(), tournId)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "tournament not found", http.StatusNotFound)
		return false
	}
	if err != nil {
		log.Printf("%s: unable to look up tournament %v: %v", logPrefix, tournId, err)
		http.Error(w, logPrefix+": unable to look up tournament", http.StatusInternalServerError)
		return false
	}
	return true
}

// requireSchool is requireTournament for school schoolId.
func requireSchool(w http.ResponseWriter, r *http.Request, queries *sqlc.Queries, schoolId int32, logPrefix string) bool {
	_, err := queries.GetSchool(r.Context(), schoolId)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "school not found", http.StatusNotFound)
		return false
	}
	if err != nil {
		log.Printf("%s: unable to look up school %v: %v", logPrefix, schoolId, err)
		http.Error(w, logPrefix+": unable to look up school", http.StatusInternalServerError)
		return false
	}
	return true
}

func handleGetTournamentActiveStudents(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid tournament id", http.StatusBadRequest)
			return
		}
		tournId := int32(id)
		if !requireTournament(w, r, queries, tournId, "handleGetTournamentActiveStudents") {
			return
		}
		result, err := getTournamentActiveStudents(r.Context(), queries, tournId)
		if err != nil {
			http.Error(w, "handleGetTournamentActiveStudents: unable to get active students", http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, result)
		if err != nil {
			log.Printf("handleGetTournamentActiveStudents error encoding result %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}

// parsePathId reads the {id} in the request's path. Ids that do not fit in 32
// bits are rejected rather than wrapped to the id of something else.
func parsePathId(r *http.Request) (int32, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	return int32(id), err
}

// parseForce reads the force query parameter, which is false when absent or
// empty.
func parseForce(r *http.Request) (bool, error) {
	raw := r.URL.Query().Get("force")
	if raw == "" {
		return false, nil
	}
	return strconv.ParseBool(raw)
}

func handleGetSchoolStudents(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		schoolId, err := parsePathId(r)
		if err != nil {
			http.Error(w, "invalid school id", http.StatusBadRequest)
			return
		}
		if !requireSchool(w, r, queries, schoolId, "handleGetSchoolStudents") {
			return
		}
		students, err := getSchoolStudents(r.Context(), queries, schoolId)
		if err != nil {
			http.Error(w, "handleGetSchoolStudents: unable to get students", http.StatusInternalServerError)
			return
		}
		if err := encode(w, r, http.StatusOK, students); err != nil {
			log.Printf("handleGetSchoolStudents error encoding result %v", err)
		}
	}
}

func handleGetStudent(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		studentId, err := parsePathId(r)
		if err != nil {
			http.Error(w, "invalid student id", http.StatusBadRequest)
			return
		}
		student, err := getStudent(r.Context(), queries, studentId)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "student not found", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Printf("handleGetStudent: unable to get student %v: %v", studentId, err)
			http.Error(w, "handleGetStudent: unable to get student", http.StatusInternalServerError)
			return
		}
		if err := encode(w, r, http.StatusOK, student); err != nil {
			log.Printf("handleGetStudent error encoding result %v", err)
		}
	}
}

func handleSearchStudents(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxStudentSearchBytes))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "unable to read body", http.StatusBadRequest)
			return
		}
		search, err := parseStudentSearch(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		students, err := searchStudents(r.Context(), queries, search)
		if err != nil {
			log.Printf("handleSearchStudents: unable to search students: %v", err)
			http.Error(w, "handleSearchStudents: unable to search students", http.StatusInternalServerError)
			return
		}
		if err := encode(w, r, http.StatusOK, students); err != nil {
			log.Printf("handleSearchStudents error encoding result %v", err)
		}
	}
}

// tabroomFailure says, for a 502 body, why a Tabroom student lookup failed.
func tabroomFailure(err error) string {
	switch {
	case errors.Is(err, tbapi.ErrNotAuthenticated):
		return "Tabroom rejected the session"
	case errors.Is(err, tbapi.ErrAccessDenied):
		return "Tabroom denied access to the student's school"
	default:
		return "unable to look up student in Tabroom"
	}
}

// handleSyncStudentDistrictId answers every Tabroom failure with a 502, access
// denied included: a 403 from the deployed service always means Cloud Run
// rejected the caller.
func handleSyncStudentDistrictId(tb studentDataGetter, queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		studentId, err := parsePathId(r)
		if err != nil {
			http.Error(w, "invalid student id", http.StatusBadRequest)
			return
		}
		_, err = queries.GetStudent(r.Context(), studentId)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "student not found", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Printf("handleSyncStudentDistrictId: unable to look up student %v: %v", studentId, err)
			http.Error(w, "handleSyncStudentDistrictId: unable to look up student", http.StatusInternalServerError)
			return
		}
		metadata, err := syncStudentDistrictId(r.Context(), tb, queries, studentId)
		if err != nil {
			log.Printf("handleSyncStudentDistrictId: unable to sync student %v: %v", studentId, err)
		}
		switch {
		case err == nil:
			if err := encode(w, r, http.StatusOK, json.RawMessage(metadata)); err != nil {
				log.Printf("handleSyncStudentDistrictId error encoding result %v", err)
			}
		case errors.Is(err, errNoTabroomDistrictId):
			http.Error(w, "Tabroom has no district id for this student", http.StatusNotFound)
		case errors.Is(err, pgx.ErrNoRows):
			// Deleted since the check above.
			http.Error(w, "student not found", http.StatusNotFound)
		case errors.Is(err, errTabroomLookup):
			http.Error(w, "handleSyncStudentDistrictId: "+tabroomFailure(err), http.StatusBadGateway)
		default:
			http.Error(w, "handleSyncStudentDistrictId: unable to write districtId for student", http.StatusInternalServerError)
		}
	}
}

func handleGetStudentMetadata(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		studentId, err := parsePathId(r)
		if err != nil {
			http.Error(w, "invalid student id", http.StatusBadRequest)
			return
		}
		metadata, err := queries.GetStudentMetadata(r.Context(), studentId)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "student metadata not found", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Printf("handleGetStudentMetadata: unable to get metadata of student %v: %v", studentId, err)
			http.Error(w, "handleGetStudentMetadata: unable to get student metadata", http.StatusInternalServerError)
			return
		}
		if err := encode(w, r, http.StatusOK, json.RawMessage(metadata)); err != nil {
			log.Printf("handleGetStudentMetadata error encoding result %v", err)
		}
	}
}

// handlePatchStudentMetadata never logs the body, or quotes it in an error: it
// can hold anything about a student.
func handlePatchStudentMetadata(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		studentId, err := parsePathId(r)
		if err != nil {
			http.Error(w, "invalid student id", http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxStudentMetadataPatchBytes))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "unable to read body", http.StatusBadRequest)
			return
		}
		patch, err := parseStudentMetadataPatch(studentId, body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		metadata, err := queries.PatchStudentMetadata(r.Context(), patch)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "student not found", http.StatusNotFound)
			return
		}
		if isUnstorableJSON(err) {
			http.Error(w, "body contains JSON that cannot be stored", http.StatusBadRequest)
			return
		}
		if err != nil {
			log.Printf("handlePatchStudentMetadata: unable to update metadata of student %v: %v", studentId, err)
			http.Error(w, "handlePatchStudentMetadata: unable to update student metadata", http.StatusInternalServerError)
			return
		}
		if err := encode(w, r, http.StatusOK, json.RawMessage(metadata)); err != nil {
			log.Printf("handlePatchStudentMetadata error encoding result %v", err)
		}
	}
}

// syncDistrictIds looks up the district ids of needsUpdate (school id ->
// student ids) in Tabroom and stores the ones fetched. If the sync got through
// every school it returns true, with the error of each school it skipped, and
// leaves the response to the caller. Otherwise it writes the error response, if
// the client is still there, and returns false. logPrefix starts its log lines
// and its error bodies.
func syncDistrictIds(w http.ResponseWriter, r *http.Request, tb *tbapi.TabroomApi, queries *sqlc.Queries, needsUpdate map[int32][]int32, logPrefix string) (skippedSchools map[int32]error, ok bool) {
	ctx := r.Context()
	log.Printf("%s: Retrieving studentIds for %v schools, %v lookups at a time", logPrefix, len(needsUpdate), districtIdSyncConcurrency)
	studentIdToDistrictId, skippedSchools, fetchErr := fetchDistrictIdsForSchools(ctx, tb, needsUpdate, districtIdSyncConcurrency)
	log.Printf("%s: Able to get district Ids for %v students", logPrefix, len(studentIdToDistrictId))
	// Keep whatever was fetched even if the sync was stopped early.
	err := InsertDistrictIdsForStudents(ctx, queries, studentIdToDistrictId)
	if err != nil {
		log.Printf("%s: unable to write districtIds for students: %v", logPrefix, err)
		http.Error(w, logPrefix+": unable to write districtIds for students", http.StatusInternalServerError)
		return nil, false
	}
	if errors.Is(fetchErr, tbapi.ErrNotAuthenticated) {
		http.Error(w, logPrefix+": "+tabroomFailure(fetchErr)+", sync stopped early", http.StatusBadGateway)
		return nil, false
	}
	if fetchErr != nil {
		// Only cancellation of the request itself gets here; the client is gone.
		log.Printf("%s: sync stopped early: %v", logPrefix, fetchErr)
		return nil, false
	}
	return skippedSchools, true
}

func handleGetSummary(queries *sqlc.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		summary, err := getSummary(r.Context(), queries)
		if err != nil {
			http.Error(w, "unable to get summary", http.StatusInternalServerError)
			return
		}
		err = encode(w, r, http.StatusOK, summary)
		if err != nil {
			log.Printf("handleGetSummary error from encoding %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
}
