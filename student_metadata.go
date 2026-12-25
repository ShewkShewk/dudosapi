package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/ShewkShewk/dudosapi/internal/db/sqlc"
	"github.com/jackc/pgx/v5/pgconn"
)

// maxStudentMetadataPatchBytes is the largest PATCH body accepted.
const maxStudentMetadataPatchBytes = 64 << 10

// districtIdKey is the metadata key the district id sync writes and the student
// reports read. The queries in query.sql spell it out too.
const districtIdKey = "districtId"

// These are sent to the client, so they must not quote the metadata.
var (
	errMetadataNotObject = errors.New("body must be a JSON object")
	errInvalidDistrictId = errors.New("districtId must be a non-empty string or null")
)

// parseStudentMetadataPatch turns a PATCH body into the change to make to
// student id's metadata: top-level keys that are null are removed, and the
// others are set. Values are kept as raw JSON, so numbers keep their precision.
func parseStudentMetadataPatch(id int32, body []byte) (sqlc.PatchStudentMetadataParams, error) {
	var none sqlc.PatchStudentMetadataParams
	var patch map[string]json.RawMessage
	// A body of null is not an error to Unmarshal, but leaves the map nil.
	if err := json.Unmarshal(body, &patch); err != nil || patch == nil {
		return none, errMetadataNotObject
	}
	// Not nil: that would be a NULL array, and removing NULL from metadata is NULL.
	removed := []string{}
	for key, value := range patch {
		if string(value) == "null" {
			removed = append(removed, key)
			delete(patch, key)
		}
	}
	slices.Sort(removed)
	if value, ok := patch[districtIdKey]; ok {
		var districtId string
		if err := json.Unmarshal(value, &districtId); err != nil || districtId == "" {
			return none, errInvalidDistrictId
		}
	}
	changes, err := json.Marshal(patch)
	if err != nil {
		return none, errMetadataNotObject
	}
	return sqlc.PatchStudentMetadataParams{ID: id, Changes: changes, RemovedKeys: removed}, nil
}

// isUnstorableJSON reports whether err is Postgres refusing a value that is
// valid JSON but that jsonb cannot hold, such as a string containing \u0000 or
// a number out of range (class 22, data exception), or one nested too deeply
// (class 54, program limit exceeded).
func isUnstorableJSON(err error) bool {
	var pgError *pgconn.PgError
	return errors.As(err, &pgError) &&
		(strings.HasPrefix(pgError.Code, "22") || strings.HasPrefix(pgError.Code, "54"))
}
