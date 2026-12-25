//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestStudentMetadataOutlivesStudent checks that metadata survives its student
// being deleted along with their last tournament, and still belongs to them
// once they are inserted again - which is what every re-import does.
func TestStudentMetadataOutlivesStudent(t *testing.T) {
	resetDB(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgDSN(ctx))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	seedSchoolCleanupData(t, ctx, pool)
	queries := sqlc.New(pool)

	upsert := func(metadata string) {
		t.Helper()
		err := queries.UpsertStudentMetadata(ctx, sqlc.UpsertStudentMetadataParams{ID: 1, Metadata: []byte(metadata)})
		if err != nil {
			t.Fatalf("UpsertStudentMetadata: %v", err)
		}
	}
	assertMetadata := func(label string, want map[string]any) {
		t.Helper()
		raw, err := queries.GetStudentMetadata(ctx, 1)
		if err != nil {
			t.Fatalf("%s: GetStudentMetadata: %v", label, err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s: unmarshal metadata: %v", label, err)
		}
		assertDeepEqual(t, label, want, got)
	}

	original := map[string]any{"shirt": "M", "tags": []any{"novice"}}
	upsert(`{"shirt": "M", "tags": ["novice"]}`)
	assertMetadata("after insert", original)

	tabroomServer := newFakeTabroomServer()
	defer tabroomServer.Close()
	handler, err := NewServer(&Config{
		tabroomConfig:      &TabroomConfig{hostname: tabroomServer.URL, username: "test-user", password: "test-password"},
		dbConnectionString: pgDSN(ctx),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	appServer := httptest.NewServer(handler)
	defer appServer.Close()

	// Student 1 is entered in tournament 1 only, so goes with it.
	deleteTournament(t, appServer.URL+"/tournaments/1")
	assertDeepEqual(t, "students after delete", []int32{2, 3}, queryIds(t, ctx, pool, "SELECT id FROM students ORDER BY id"))
	assertMetadata("after student deleted", original)

	_, err = pool.Exec(ctx, `
INSERT INTO schools (id, name) VALUES (10, 'School Ten');
INSERT INTO students (id, school_id, first_name, middle_name, last_name, grad_year) VALUES (1, 10, 'f', '', 'l', 2027);`)
	if err != nil {
		t.Fatalf("re-insert student: %v", err)
	}
	assertDeepEqual(t, "students joined to metadata", []int32{1},
		queryIds(t, ctx, pool, "SELECT students.id FROM students JOIN student_metadata USING (id)"))
	assertMetadata("after student re-inserted", original)

	// A second upsert replaces the document rather than merging into it.
	upsert(`{"diet": "vegan"}`)
	assertMetadata("after second upsert", map[string]any{"diet": "vegan"})
}
