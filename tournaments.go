package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/ShewkShewk/tbapi"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
)

func getLatestPairings(ctx context.Context, conn *pgxpool.Pool, queries *sqlc.Queries, tournId int32) (*TournamentPairings, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		log.Printf("getLatestPairings: unable to open trasnaction for tournament %v %v", tournId, err)
		return nil, err
	}
	defer tx.Rollback(ctx)
	qtx := queries.WithTx(tx)

	tournamentName, updateTime, err := getTournamentMetadata(ctx, qtx, tournId)
	if err != nil {
		return nil, err
	}
	rows, err := qtx.GetLatestPublishedRoundsPerEvent(ctx, pgtype.Int4{
		Int32: tournId,
		Valid: true,
	})
	if err != nil {
		log.Printf("getLatestPairings: unable to get latest published rounds for %v %v", tournId, err)
		return nil, err
	}
	roundIds := make([]int32, len(rows))
	for i, row := range rows {
		roundIds[i] = row.RoundID
	}
	dbPairings, err := qtx.GetPairingsWithBallots(ctx, roundIds)
	if err != nil {
		log.Printf("getLatestPairings: unable to get pairings with ballots for tournament %v with sections %v %v", tournId, roundIds, err)
		return nil, err
	}
	pairingByEntry := make(map[int32][]Pairing)
	flightedByEntry := make(map[int32]struct{})
	for _, dbPairing := range dbPairings {
		pairing, err := toPairing(dbPairing)
		if err != nil {
			log.Printf("getLatestPairing: unable to convert db pairing for section %v to domain object %v", dbPairing.SectionID, err)
			return nil, err
		}
		eventId := dbPairing.EventID
		pairingByEntry[eventId] = append(pairingByEntry[eventId], *pairing)
		if pairing.Flight > 1 {
			flightedByEntry[eventId] = struct{}{}
		}
	}
	eventPairings := make([]EventPairing, len(rows))
	for i, row := range rows {
		eventId := row.EventID.Int32
		_, flighted := flightedByEntry[eventId]
		eventPairings[i] = EventPairing{
			Name:      row.EventName.String,
			Number:    int(row.RoundNumber),
			Flighted:  flighted,
			StartTime: row.StartTime.Time.In(getTimezone()).Format(time.Kitchen),
			Pairings:  pairingByEntry[eventId],
		}
	}

	return &TournamentPairings{
		Name:          tournamentName,
		UpdateTime:    updateTime,
		EventPairings: eventPairings,
	}, nil
}

func getTournamentSchoolsStatus(ctx context.Context, queries *sqlc.Queries, tournId int32) (*TournamentSchoolsStatus, error) {
	name, updateTime, err := getTournamentMetadata(ctx, queries, tournId)
	if err != nil {
		return nil, err
	}

	schools, err := getSchoolsStatus(ctx, queries, tournId)
	if err != nil {
		return nil, err
	}

	return &TournamentSchoolsStatus{
		Name:          name,
		UpdateTime:    updateTime,
		SchoolsStatus: schools,
	}, nil
}

func getTournamentEventSchoolCounts(ctx context.Context, queries *sqlc.Queries, tournId int32) (*TournamentEventSchoolCounts, error) {
	name, _, err := getTournamentMetadata(ctx, queries, tournId)
	if err != nil {
		return nil, err
	}
	rows, err := queries.GetEventSchoolCounts(ctx, pgtype.Int4{Int32: tournId, Valid: true})
	if err != nil {
		log.Printf("getTournamentEventSchoolCounts: unable to get event school counts for %v %v", tournId, err)
		return nil, err
	}
	// Rows arrive ordered by event, so each event's schools are contiguous.
	events := make([]EventSchoolCounts, 0)
	for _, row := range rows {
		if len(events) == 0 || events[len(events)-1].Id != row.EventID {
			events = append(events, EventSchoolCounts{
				Id:           row.EventID,
				Name:         row.EventName.String,
				EntryCount:   row.EventEntryCount,
				StudentCount: row.EventStudentCount,
			})
		}
		event := &events[len(events)-1]
		event.Schools = append(event.Schools, SchoolEntryCount{
			Id:           row.SchoolID,
			Name:         row.SchoolName.String,
			EntryCount:   row.SchoolEntryCount,
			StudentCount: row.SchoolStudentCount,
		})
	}
	return &TournamentEventSchoolCounts{
		Name:   name,
		Events: events,
	}, nil
}

func getTournamentMetadata(ctx context.Context, queries *sqlc.Queries, tournId int32) (string, string, error) {
	tournamentData, err := queries.GetTournament(ctx, tournId)
	if err != nil {
		log.Printf("getTournamentMetadata: unable to get tournament data for %v %v", tournId, err)
		return "", "", err
	}
	if !tournamentData.Name.Valid || !tournamentData.Date.Valid || !tournamentData.UpdatedTime.Valid {
		log.Printf("getTournamentMetadata: invalid data returned for %v", tournId)
		return "", "", fmt.Errorf("invalid tournament data")
	}
	tournamentName := tournamentData.Name.String
	updateTime, err := utcToCentralTime(tournamentData.UpdatedTime.String)
	if err != nil {
		log.Printf("getTournamentMetadata: unable to convert time %v to timezone for tournament %v", tournamentData.UpdatedTime.String, tournId)
		return "", "", err
	}
	return tournamentName, updateTime, nil
}

func getSchoolsStatus(ctx context.Context, queries *sqlc.Queries, tournId int32) ([]SchoolStatus, error) {
	getSchoolStatusResult, err := queries.GetSchoolStatus(ctx, tournId)
	if err != nil {
		log.Printf("getSchoolStatus unable to get school status from DB %v", err)
		return nil, err
	}
	results := make([]SchoolStatus, len(getSchoolStatusResult))
	for i, result := range getSchoolStatusResult {
		results[i] = SchoolStatus{
			Id:        result.SchoolID,
			Name:      result.SchoolName.String,
			CheckedIn: result.CheckedIn.Bool,
		}
	}
	return results, nil
}

func getSchools(ctx context.Context, queries *sqlc.Queries) ([]School, error) {
	getSchoolsResult, err := queries.GetSchools(ctx)
	if err != nil {
		log.Printf("getSchools unable to get schools from DB %v", err)
		return nil, err
	}
	results := make([]School, len(getSchoolsResult))
	for i, result := range getSchoolsResult {
		results[i] = School{
			Id:              result.SchoolID,
			Name:            result.SchoolName.String,
			TournamentCount: int(result.TournamentCount),
			StudentCount:    int(result.StudentCount),
		}
	}
	return results, nil
}

func getEvents(ctx context.Context, queries *sqlc.Queries, tournId int32) ([]Event, error) {
	getEventResult, err := queries.GetEvents(ctx, pgtype.Int4{Int32: tournId, Valid: true})
	if err != nil {
		log.Printf("getEvents unable to get events from DB %v", err)
		return nil, err
	}
	results := make([]Event, len(getEventResult))
	for i, result := range getEventResult {
		results[i] = Event{
			Id:                 result.ID,
			Name:               result.EventName.String,
			SpeakerAwardsCount: int(result.SpeakerAwardsCount),
			EntryAwardsCount:   int(result.EntryAwardsCount),
		}
	}
	return results, nil
}

func getSpeakerAwards(ctx context.Context, queries *sqlc.Queries, tournId int32, eventId int32, limit int32) ([]SpeakerAward, error) {
	getSpeakerAwardsResult, err := queries.GetSpeakerAwards(ctx, sqlc.GetSpeakerAwardsParams{
		TournamentID: tournId,
		EventID:      eventId,
		Limit:        limit,
	})
	if err != nil {
		log.Printf("getSpeakerAwards unable to get speaker awards from DB %v", err)
		return nil, err
	}
	results := make([]SpeakerAward, len(getSpeakerAwardsResult))
	for i, result := range getSpeakerAwardsResult {
		results[i] = SpeakerAward{
			Rank:        result.Rank,
			StudentName: result.StudentName,
			SchoolName:  result.SchoolName.String,
		}
	}
	return results, nil
}

func getEntryAwards(ctx context.Context, queries *sqlc.Queries, tournId int32, eventId int32, limit int32) ([]EntryAward, error) {
	getEntryAwardsResult, err := queries.GetEntryAwards(ctx, sqlc.GetEntryAwardsParams{
		TournamentID: tournId,
		EventID:      eventId,
		RowLimit:     limit,
	})
	if err != nil {
		log.Printf("getEntryAwards unable to get entry awards from DB %v", err)
		return nil, err
	}
	results := make([]EntryAward, len(getEntryAwardsResult))
	for i, result := range getEntryAwardsResult {
		results[i] = EntryAward{
			Rank:       result.Rank,
			EntryName:  result.EntryCode.String,
			SchoolName: string(result.SchoolNames),
		}
	}
	return results, nil
}

func getTournamentSchoolResults(ctx context.Context, queries *sqlc.Queries, tournId int32) ([]*TournamentSchoolResult, error) {
	results, err := queries.GetTournamentSchoolResults(ctx, pgtype.Int4{Int32: tournId, Valid: true})
	if err != nil {
		log.Printf("getTournamentSchoolResults unable to get tournament school results from DB %v", err)
		return nil, err
	}
	schoolToEventMap := make(map[int32]*TournamentSchoolResult)
	for _, result := range results {
		schoolId := result.SchoolID.Int32
		schoolResult, ok := schoolToEventMap[schoolId]
		if !ok {
			schoolResult = &TournamentSchoolResult{
				SchoolId:   schoolId,
				SchoolName: result.SchoolName.String,
				Events:     make([]TournamentSchoolEventResult, 0),
			}
		}
		schoolResult.Events = append(schoolResult.Events, TournamentSchoolEventResult{
			Id:           result.EventID.Int32,
			Name:         result.EventName.String,
			EntryCount:   int32(result.EntryCount),
			StudentCount: int32(result.StudentCount),
			EntryWins:    int32(result.Wins),
			EntryLosses:  int32(result.Losses),
		})
		schoolToEventMap[schoolId] = schoolResult
	}
	return slices.Collect(maps.Values(schoolToEventMap)), nil
}

func getStudentParticipationReport(ctx context.Context, queries *sqlc.Queries) ([]StudentParticipationReport, error) {
	results, err := queries.GetStudentParticipationReport(ctx)
	if err != nil {
		log.Printf("getStudentParticipationReport unable to get student participation report from DB %v", err)
		return nil, err
	}
	toReturn := make([]StudentParticipationReport, len(results))
	for i, row := range results {
		var tps []TournamentParticipationEntry
		if err := json.Unmarshal(row.TournamentParticipation, &tps); err != nil {
			return nil, fmt.Errorf("getStudentParticipationReport, unable to deserialize tournaments: %w", err)
		}
		toReturn[i] = StudentParticipationReport{
			StudentId:               row.StudentID,
			StudentFirstName:        row.StudentFirstName,
			StudentLastName:         row.StudentLastName,
			DistrictId:              districtIdOrNil(row.DistrictID),
			SchoolName:              row.SchoolName.String,
			TournamentCount:         int(row.TournamentCount),
			TournamentParticipation: tps,
		}
	}
	return toReturn, nil
}

// getTournamentActiveStudents returns every student on at least one active
// entry in the tournament, once each, ordered by school name, last name, first
// name and student id. Always non-nil.
func getTournamentActiveStudents(ctx context.Context, queries *sqlc.Queries, tournId int32) ([]TournamentActiveStudent, error) {
	results, err := queries.GetTournamentActiveStudents(ctx, pgtype.Int4{Int32: tournId, Valid: true})
	if err != nil {
		log.Printf("getTournamentActiveStudents: unable to get active students of tournament %v: %v", tournId, err)
		return nil, err
	}
	toReturn := make([]TournamentActiveStudent, len(results))
	for i, row := range results {
		toReturn[i] = TournamentActiveStudent{
			TabroomId:  row.ID,
			DistrictId: districtIdOrNil(row.DistrictID),
			FirstName:  row.FirstName,
			MiddleName: row.MiddleName,
			LastName:   row.LastName,
			SchoolName: row.SchoolName.String,
		}
	}
	return toReturn, nil
}

// getSchoolStudents returns every stored student of the school, ordered by last
// name, first name and student id. Always non-nil.
func getSchoolStudents(ctx context.Context, queries *sqlc.Queries, schoolId int32) ([]SchoolStudent, error) {
	results, err := queries.GetSchoolStudents(ctx, pgtype.Int4{Int32: schoolId, Valid: true})
	if err != nil {
		log.Printf("getSchoolStudents: unable to get students of school %v: %v", schoolId, err)
		return nil, err
	}
	toReturn := make([]SchoolStudent, len(results))
	for i, row := range results {
		toReturn[i] = SchoolStudent{
			TabroomId:       row.ID,
			FirstName:       row.FirstName,
			MiddleName:      row.MiddleName,
			LastName:        row.LastName,
			GradYear:        row.GradYear,
			Metadata:        row.Metadata,
			TournamentCount: int(row.TournamentCount),
		}
	}
	return toReturn, nil
}

// getStudent returns the student with their metadata and the tournaments they
// were entered in, ordered by date and id. Tournaments is always non-nil. The
// error is pgx.ErrNoRows if the student is not stored.
func getStudent(ctx context.Context, queries *sqlc.Queries, studentId int32) (*Student, error) {
	row, err := queries.GetStudent(ctx, studentId)
	if err != nil {
		return nil, err
	}
	var tournaments []TournamentParticipationEntry
	if err := json.Unmarshal(row.Tournaments, &tournaments); err != nil {
		return nil, fmt.Errorf("getStudent: unable to deserialize tournaments: %w", err)
	}
	return &Student{
		TabroomId:   row.ID,
		FirstName:   row.FirstName,
		MiddleName:  row.MiddleName,
		LastName:    row.LastName,
		GradYear:    row.GradYear,
		SchoolId:    row.SchoolID,
		SchoolName:  row.SchoolName.String,
		Metadata:    row.Metadata,
		Tournaments: tournaments,
	}, nil
}

// districtIdOrNil turns a district id read from the database, where "" means
// unset, into the nil the API reports for that.
func districtIdOrNil(districtId string) *string {
	if districtId == "" {
		return nil
	}
	return &districtId
}

func GetStudentsWithNoDistrictIdBySchool(ctx context.Context, queries *sqlc.Queries) (map[int32][]int32, error) {
	results, err := queries.GetStudentsWithNoDistrictIds(ctx)
	if err != nil {
		log.Printf("getStudentsWithNoDistrictId unable to get students with no district ID %v", err)
		return nil, err
	}
	return groupStudentIdsBySchool(results, func(v sqlc.GetStudentsWithNoDistrictIdsRow) (int32, int32) {
		return v.SchoolID.Int32, v.ID
	}), nil
}

// GetTournamentStudentsForDistrictIdSyncBySchool returns school id -> student
// ids for every student with at least one entry, active or not, in the
// tournament. Unless force is true, only students whose district id is still
// unset are included.
func GetTournamentStudentsForDistrictIdSyncBySchool(ctx context.Context, queries *sqlc.Queries, tournId int32, force bool) (map[int32][]int32, error) {
	results, err := queries.GetTournamentStudentsForDistrictIdSync(ctx, sqlc.GetTournamentStudentsForDistrictIdSyncParams{
		TournamentID: pgtype.Int4{Int32: tournId, Valid: true},
		Force:        force,
	})
	if err != nil {
		log.Printf("GetTournamentStudentsForDistrictIdSyncBySchool: unable to get students of tournament %v (force=%v): %v", tournId, force, err)
		return nil, err
	}
	return groupStudentIdsBySchool(results, func(v sqlc.GetTournamentStudentsForDistrictIdSyncRow) (int32, int32) {
		return v.SchoolID.Int32, v.ID
	}), nil
}

// groupStudentIdsBySchool turns rows into school id -> student ids, in row
// order. ids returns a row's school id and student id.
func groupStudentIdsBySchool[R any](rows []R, ids func(R) (schoolId, studentId int32)) map[int32][]int32 {
	grouped := make(map[int32][]int32)
	for _, row := range rows {
		schoolId, studentId := ids(row)
		grouped[schoolId] = append(grouped[schoolId], studentId)
	}
	return grouped
}

// districtIdSyncConcurrency is how many Tabroom student lookups
// a district id sync runs at once, across all schools.
const districtIdSyncConcurrency = 15

// studentDataGetter is the part of *tbapi.TabroomApi the district id sync uses,
// so tests can substitute a fake.
type studentDataGetter interface {
	GetStudentData(ctx context.Context, studentId int) (*tbapi.StudentData, error)
}

type studentLookup struct {
	schoolId  int32
	studentId int32
}

// roundRobinStudentLookups lists every student in needsUpdate (school id ->
// student ids) as the first student of every school, then the second of every
// school, and so on, with schools in ascending id order. Spreading each school's
// students out this way means a school's first lookup has usually finished
// before its second is started, so a school that fails is skipped after about
// one request.
func roundRobinStudentLookups(needsUpdate map[int32][]int32) []studentLookup {
	schoolIds := slices.Sorted(maps.Keys(needsUpdate))
	total := 0
	for _, studentIds := range needsUpdate {
		total += len(studentIds)
	}
	lookups := make([]studentLookup, 0, total)
	for round := 0; len(lookups) < total; round++ {
		for _, schoolId := range schoolIds {
			if studentIds := needsUpdate[schoolId]; round < len(studentIds) {
				lookups = append(lookups, studentLookup{schoolId: schoolId, studentId: studentIds[round]})
			}
		}
	}
	return lookups
}

// fetchDistrictIdsForSchools looks up the district id of every student in
// needsUpdate (school id -> student ids), up to concurrency lookups at a time
// across all schools, in roundRobinStudentLookups order. It returns student
// id -> district id for every lookup that succeeded and found a district id.
//
// A student Tabroom has no district id for is left out of the result, and the
// school's other students are still looked up.
//
// A failed lookup skips the rest of that school's students for this sync. For
// tbapi.ErrAccessDenied that is because access is per chapter, so every other
// student of the school would fail the same way. Other errors are not typed and
// may come from a failed login rather than from the student, so they are not
// retried student by student either.
//
// tbapi.ErrNotAuthenticated means tbapi already logged in again and Tabroom
// still rejected the session, so every lookup would fail: it stops the whole
// sync and is returned. Cancelling ctx stops the sync too, and returns
// ctx.Err(). Either way the district ids fetched before the stop are returned.
func fetchDistrictIdsForSchools(ctx context.Context, tb studentDataGetter, needsUpdate map[int32][]int32, concurrency int) (map[int32]int32, error) {
	studentIdToDistrictId := make(map[int32]int32)
	skippedSchools := make(map[int32]bool)
	var accessDeniedSchools, failedSchools, missingDistrictIds int
	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)
	for _, lookup := range roundRobinStudentLookups(needsUpdate) {
		if gctx.Err() != nil {
			break
		}
		// Go blocks while concurrency lookups are already running.
		g.Go(func() error {
			mu.Lock()
			skip := skippedSchools[lookup.schoolId]
			mu.Unlock()
			// The school may have been skipped, or the sync stopped, while this
			// lookup waited for a slot.
			if skip || gctx.Err() != nil {
				return nil
			}
			studentData, err := tb.GetStudentData(gctx, int(lookup.studentId))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && studentData.StudentId == nil:
				// Tabroom has no district id for this student. That says nothing
				// about the school's other students, so they are still looked up,
				// and this one stays unset to be retried by the next sync.
				log.Printf("districtIdSync: Tabroom has no district id for student %v", lookup.studentId)
				missingDistrictIds++
			case err == nil:
				studentIdToDistrictId[lookup.studentId] = *studentData.StudentId
			case errors.Is(err, tbapi.ErrNotAuthenticated):
				log.Printf("districtIdSync: Tabroom rejected the session for student %v, stopping the sync: %v", lookup.studentId, err)
				return fmt.Errorf("student %v: %w", lookup.studentId, err)
			case skippedSchools[lookup.schoolId]:
				// Another lookup for this school already failed and was counted.
			case errors.Is(err, tbapi.ErrAccessDenied):
				log.Printf("districtIdSync: No access to school %v in Tabroom, skipping it: %v", lookup.schoolId, err)
				skippedSchools[lookup.schoolId] = true
				accessDeniedSchools++
			default:
				log.Printf("districtIdSync: Unable to get student metadata for student %v, skipping the rest of school %v: %v", lookup.studentId, lookup.schoolId, err)
				skippedSchools[lookup.schoolId] = true
				failedSchools++
			}
			return nil
		})
	}
	err := g.Wait()
	if err == nil {
		// Cancelling ctx stops the sync without any lookup returning an error.
		err = ctx.Err()
	}
	log.Printf("districtIdSync: %v schools denied access, %v schools stopped by another error, %v students with no district id in Tabroom", accessDeniedSchools, failedSchools, missingDistrictIds)
	return studentIdToDistrictId, err
}

var (
	errTabroomLookup       = errors.New("tabroom student lookup failed")
	errNoTabroomDistrictId = errors.New("tabroom has no district id for the student")
)

// syncStudentDistrictId looks up one student's district id in Tabroom, stores
// it over any existing one, and returns the student's whole metadata document.
//
// Nothing is stored on error. The error matches errTabroomLookup, as well as
// tbapi's own error, if the lookup failed; errNoTabroomDistrictId if Tabroom has
// no district id for the student; and pgx.ErrNoRows if the student neither
// exists nor has metadata.
func syncStudentDistrictId(ctx context.Context, tb studentDataGetter, queries *sqlc.Queries, studentId int32) ([]byte, error) {
	studentData, err := tb.GetStudentData(ctx, int(studentId))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errTabroomLookup, err)
	}
	if studentData.StudentId == nil {
		return nil, errNoTabroomDistrictId
	}
	changes, err := json.Marshal(map[string]string{districtIdKey: strconv.Itoa(int(*studentData.StudentId))})
	if err != nil {
		return nil, err
	}
	return queries.PatchStudentMetadata(ctx, sqlc.PatchStudentMetadataParams{
		ID:          studentId,
		Changes:     changes,
		RemovedKeys: []string{}, // not nil, which would be a NULL array
	})
}

func InsertDistrictIdsForStudents(ctx context.Context, queries *sqlc.Queries, toInsert map[int32]int32) error {
	bulkInsert := make([]sqlc.InsertDistrictIdForStudentParams, len(toInsert))
	i := 0
	for key, value := range toInsert {
		bulkInsert[i] = sqlc.InsertDistrictIdForStudentParams{
			ID:         key,
			DistrictID: strconv.Itoa(int(value)),
		}
		i++
	}
	rez := queries.InsertDistrictIdForStudent(ctx, bulkInsert)
	return batchExecErr(rez.Exec, rez.Close)
}

func toPairing(row sqlc.GetPairingsWithBallotsRow) (*Pairing, error) {
	var sectionId int
	if row.SectionID.Valid {
		sectionId = int(row.SectionID.Int32)
	}
	flight := int(row.Flight)
	var room *string
	if row.RoomName.Valid {
		room = &row.RoomName.String
	}
	var affEntry *Entry
	if row.AffTeamEntryCode.Valid && row.AffTeamEntryID.Valid {
		affEntry = &Entry{
			Id:   int(row.AffTeamEntryID.Int32),
			Name: row.AffTeamEntryCode.String,
		}
	}
	var negEntry *Entry
	if row.NegTeamEntryCode.Valid && row.NegTeamEntryID.Valid {
		negEntry = &Entry{
			Id:   int(row.NegTeamEntryID.Int32),
			Name: row.NegTeamEntryCode.String,
		}
	}
	var judges []Judge
	if row.AssociatedJudges != nil {
		var associatedJudges []sqlc.AssociatedJudge
		err := json.Unmarshal(row.AssociatedJudges, &associatedJudges)
		if err != nil {
			log.Printf("toPairing: unable to convert %v to judge array for section %v %v", row.AssociatedJudges, row.SectionID, err)
			return nil, err
		}
		for _, associatedJudge := range associatedJudges {
			judges = append(judges, Judge{
				Id:       associatedJudge.Id,
				PersonId: associatedJudge.PersonId,
				Name:     fmt.Sprintf("%s %s", associatedJudge.FirstName, associatedJudge.LastName),
				Started:  associatedJudge.Started,
			})
		}
	}

	affResult := UNKNOWN
	negResult := UNKNOWN
	affWinBallotCount := 0
	negWinBallotCount := 0
	if row.AffTeamBallots != nil {
		ballotResults, err := getBallotResults(row.AffTeamBallots)
		if err != nil {
			log.Printf("toPairing: unable to convert %v to ballotResults from aff %v", row.AffTeamBallots, err)
			return nil, err
		}
		for _, result := range ballotResults {
			switch result {
			case WIN:
				affWinBallotCount += 1
			case BYE, FFT:
				affResult = result
			}
		}
	}

	if row.NegTeamBallots != nil {
		ballotResults, err := getBallotResults(row.NegTeamBallots)
		if err != nil {
			log.Printf("toPairing: unable to convert %v to ballotResults from neg %v", row.NegTeamBallots, err)
			return nil, err
		}
		for _, result := range ballotResults {
			switch result {
			case WIN:
				negWinBallotCount += 1
			case BYE, FFT:
				negResult = result
			}
		}
	}
	if affWinBallotCount != negWinBallotCount {
		if affWinBallotCount > negWinBallotCount {
			affResult = WIN
			negResult = LOSS
		} else {
			affResult = LOSS
			negResult = WIN
		}
	}
	var affResultPtr *BallotResult
	var negResultPtr *BallotResult
	if affResult != UNKNOWN {
		affResultPtr = &affResult
	}
	if negResult != UNKNOWN {
		negResultPtr = &negResult
	}
	pairing := Pairing{
		SectionId: sectionId,
		Flight:    flight,
		Room:      room,
		AffEntry:  affEntry,
		AffResult: affResultPtr,
		NegEntry:  negEntry,
		NegResult: negResultPtr,
		Judges:    judges,
	}
	return &pairing, nil
}

func getBallotResults(content []byte) ([]BallotResult, error) {
	var ballots []sqlc.TeamBallot
	err := json.Unmarshal(content, &ballots)
	if err != nil {
		log.Printf("getBallotResult: unable to unmarshall %v to TeamBallot %v", content, err)
		return nil, err
	}
	toReturn := make([]BallotResult, len(ballots))
	for i, ballot := range ballots {
		toReturn[i] = BallotResult(ballot.Result)
	}
	return toReturn, nil
}

func utcToCentralTime(utcTimeStr string) (string, error) {
	layout := "2006-01-02T15:04:05"
	utcTime, err := time.Parse(layout, utcTimeStr)
	if err != nil {
		return "", fmt.Errorf("error parsing time: %w", err)
	}
	centralTime := utcTime.In(getTimezone())
	return fmt.Sprintf("%v %v", centralTime.Format(time.DateOnly), centralTime.Format(time.Kitchen)), nil
}

func getTimezone() *time.Location {
	timeZone, _ := time.LoadLocation("America/Chicago")
	return timeZone
}

func getSideNamesFor(event string) (string, string) {
	eventToAffNegName := map[string][]string{
		"world":     {"Prop", "Opp"},
		"ws":        {"Prop", "Opp"},
		"pol":       {"Aff", "Neg"},
		"lincoln":   {"Aff", "Neg"},
		"community": {"Aff", "Neg"},
	}
	lowercasedEventName := strings.ToLower(event)
	for key, value := range eventToAffNegName {
		if strings.Contains(lowercasedEventName, key) {
			return value[0], value[1]
		}
	}
	return "Aff", "Neg"
}
