package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/ShewkShewk/tbapi"
	"github.com/jackc/pgx/v5/pgtype"
)

// fakeStudentDataGetter answers GetStudentData from errs (student id -> error),
// with no district id for students in noDistrictId, or otherwise with district
// id = student id + 1000. It records every student id asked for, in order.
type fakeStudentDataGetter struct {
	errs         map[int32]error
	noDistrictId map[int32]bool
	onCall       func(studentId int32)

	mu    sync.Mutex
	calls []int32
}

func (f *fakeStudentDataGetter) GetStudentData(_ context.Context, studentId int) (*tbapi.StudentData, error) {
	f.mu.Lock()
	f.calls = append(f.calls, int32(studentId))
	f.mu.Unlock()
	if f.onCall != nil {
		f.onCall(int32(studentId))
	}
	if err, ok := f.errs[int32(studentId)]; ok {
		return nil, err
	}
	if f.noDistrictId[int32(studentId)] {
		return &tbapi.StudentData{}, nil
	}
	districtId := int32(studentId) + 1000
	return &tbapi.StudentData{StudentId: &districtId}, nil
}

func districtIdsFor(studentIds ...int32) map[int32]int32 {
	want := make(map[int32]int32, len(studentIds))
	for _, id := range studentIds {
		want[id] = id + 1000
	}
	return want
}

// accessDeniedErr is what tbapi returns for a chapter the login cannot see: the
// redirect error, wrapped by net/http.
func accessDeniedErr() error {
	return fmt.Errorf("Get: %w", &tbapi.RedirectError{Message: "You do not have access to that chapter"})
}

func TestRoundRobinStudentLookups(t *testing.T) {
	got := roundRobinStudentLookups(map[int32][]int32{
		30: {301},
		10: {101, 102, 103},
		20: {201, 202},
	})
	want := []studentLookup{
		{10, 101}, {20, 201}, {30, 301},
		{10, 102}, {20, 202},
		{10, 103},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestFetchDistrictIdsSkipsFailedSchools(t *testing.T) {
	needsUpdate := map[int32][]int32{
		1: {11, 12, 13}, // all fetched
		2: {21, 22, 23}, // access denied: only the first student is asked for
		3: {31, 32, 33}, // untyped error on the second student: the third is skipped
	}
	fake := &fakeStudentDataGetter{errs: map[int32]error{
		21: accessDeniedErr(),
		32: errors.New("unable to find student data in response"),
	}}

	got, skipped, err := fetchDistrictIdsForSchools(context.Background(), fake, needsUpdate, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(skipped) != 2 || !errors.Is(skipped[2], tbapi.ErrAccessDenied) || skipped[3] != fake.errs[32] {
		t.Errorf("skipped schools: got %v, want 2 denied access and 3 with its own error", skipped)
	}
	if want := districtIdsFor(11, 12, 13, 31); !maps.Equal(got, want) {
		t.Errorf("district ids: got %v, want %v", got, want)
	}
	if want := []int32{11, 21, 31, 12, 32, 13}; !slices.Equal(fake.calls, want) {
		t.Errorf("lookups: got %v, want %v", fake.calls, want)
	}
}

func TestFetchDistrictIdsLeavesOutMissingDistrictIds(t *testing.T) {
	needsUpdate := map[int32][]int32{
		1: {11, 12, 13}, // the first has no district id: the rest are still asked for
		2: {21},
	}
	fake := &fakeStudentDataGetter{noDistrictId: map[int32]bool{11: true}}

	got, skipped, err := fetchDistrictIdsForSchools(context.Background(), fake, needsUpdate, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped schools: got %v, want none", skipped)
	}
	if want := districtIdsFor(12, 13, 21); !maps.Equal(got, want) {
		t.Errorf("district ids: got %v, want %v", got, want)
	}
	if want := []int32{11, 21, 12, 13}; !slices.Equal(fake.calls, want) {
		t.Errorf("lookups: got %v, want %v", fake.calls, want)
	}
}

func TestFetchDistrictIdsStopsWhenNotAuthenticated(t *testing.T) {
	needsUpdate := map[int32][]int32{
		1: {11, 12},
		2: {21, 22},
	}
	fake := &fakeStudentDataGetter{errs: map[int32]error{
		12: fmt.Errorf("%w: session rejected after logging in again", tbapi.ErrNotAuthenticated),
	}}

	got, skipped, err := fetchDistrictIdsForSchools(context.Background(), fake, needsUpdate, 1)
	if !errors.Is(err, tbapi.ErrNotAuthenticated) {
		t.Fatalf("error: got %v, want one matching tbapi.ErrNotAuthenticated", err)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped schools: got %v, want none", skipped)
	}
	if want := districtIdsFor(11, 21); !maps.Equal(got, want) {
		t.Errorf("district ids fetched before the stop: got %v, want %v", got, want)
	}
	if want := []int32{11, 21, 12}; !slices.Equal(fake.calls, want) {
		t.Errorf("lookups: got %v, want %v", fake.calls, want)
	}
}

func TestFetchDistrictIdsStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	needsUpdate := map[int32][]int32{
		1: {11, 12},
		2: {21, 22},
	}
	fake := &fakeStudentDataGetter{onCall: func(studentId int32) {
		if studentId == 21 {
			cancel()
		}
	}}

	got, skipped, err := fetchDistrictIdsForSchools(ctx, fake, needsUpdate, 1)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error: got %v, want context.Canceled", err)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped schools: got %v, want none", skipped)
	}
	if want := districtIdsFor(11, 21); !maps.Equal(got, want) {
		t.Errorf("district ids fetched before the stop: got %v, want %v", got, want)
	}
	if want := []int32{11, 21}; !slices.Equal(fake.calls, want) {
		t.Errorf("lookups: got %v, want %v", fake.calls, want)
	}
}

func TestFetchDistrictIdsConcurrently(t *testing.T) {
	needsUpdate := make(map[int32][]int32)
	var all []int32
	for school := int32(1); school <= 20; school++ {
		for n := int32(1); n <= 10; n++ {
			id := school*100 + n
			needsUpdate[school] = append(needsUpdate[school], id)
			all = append(all, id)
		}
	}
	fake := &fakeStudentDataGetter{}

	got, skipped, err := fetchDistrictIdsForSchools(context.Background(), fake, needsUpdate, 15)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped schools: got %v, want none", skipped)
	}
	if want := districtIdsFor(all...); !maps.Equal(got, want) {
		t.Errorf("got %v district ids, want %v", len(got), len(want))
	}
	if len(fake.calls) != len(all) {
		t.Errorf("lookups: got %v, want %v", len(fake.calls), len(all))
	}
}

func TestGroupStudentIdsBySchool(t *testing.T) {
	row := func(schoolId, studentId int32) sqlc.GetStudentsForDistrictIdSyncRow {
		return sqlc.GetStudentsForDistrictIdSyncRow{ID: studentId, SchoolID: pgtype.Int4{Int32: schoolId, Valid: true}}
	}
	got := groupStudentIdsBySchool([]sqlc.GetStudentsForDistrictIdSyncRow{row(10, 1), row(20, 2), row(10, 3)})
	want := map[int32][]int32{10: {1, 3}, 20: {2}}
	if !maps.EqualFunc(got, want, slices.Equal[[]int32]) {
		t.Errorf("got %v, want %v", got, want)
	}
}
