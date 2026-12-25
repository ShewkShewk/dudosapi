package main

import (
	"errors"
	"slices"
	"testing"
)

func TestParseStudentMetadataPatch(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantChanges string
		wantRemoved []string
		wantErr     error
	}{
		{"set and remove", `{"b": {"x": null}, "a": null, "c": [1, 2]}`, `{"b":{"x":null},"c":[1,2]}`, []string{"a"}, nil},
		{"only removals", `{"b": null, "a": null}`, `{}`, []string{"a", "b"}, nil},
		{"empty object", `{}`, `{}`, []string{}, nil},
		{"number precision", `{"n": 12345678901234567890.123}`, `{"n":12345678901234567890.123}`, []string{}, nil},
		{"last duplicate wins", `{"a": 1, "a": null}`, `{}`, []string{"a"}, nil},
		{"district id", `{"districtId": "5001"}`, `{"districtId":"5001"}`, []string{}, nil},
		{"district id removed", `{"districtId": null}`, `{}`, []string{"districtId"}, nil},
		{"district id empty", `{"districtId": ""}`, "", nil, errInvalidDistrictId},
		{"district id number", `{"districtId": 5001}`, "", nil, errInvalidDistrictId},
		{"district id object", `{"districtId": {}}`, "", nil, errInvalidDistrictId},
		{"empty body", ``, "", nil, errMetadataNotObject},
		{"invalid json", `{"a": }`, "", nil, errMetadataNotObject},
		{"trailing data", `{"a": 1} {"b": 2}`, "", nil, errMetadataNotObject},
		{"null", `null`, "", nil, errMetadataNotObject},
		{"array", `[{"a": 1}]`, "", nil, errMetadataNotObject},
		{"string", `"a"`, "", nil, errMetadataNotObject},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseStudentMetadataPatch(7, []byte(c.body))
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if c.wantErr != nil {
				return
			}
			if got.ID != 7 {
				t.Errorf("id = %d, want 7", got.ID)
			}
			if string(got.Changes) != c.wantChanges {
				t.Errorf("changes = %s, want %s", got.Changes, c.wantChanges)
			}
			if got.RemovedKeys == nil || !slices.Equal(got.RemovedKeys, c.wantRemoved) {
				t.Errorf("removed = %#v, want %#v", got.RemovedKeys, c.wantRemoved)
			}
		})
	}
}
