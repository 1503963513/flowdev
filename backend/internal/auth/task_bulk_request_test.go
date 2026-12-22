package auth

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestBulkTaskRequestValidation(t *testing.T) {
	valid := []string{
		`{"task_ids":["1","2"],"operation":"assignee","value":null}`,
		`{"task_ids":["1"],"operation":"due_at","value":null}`,
		`{"task_ids":["1"],"operation":"category","value":null}`,
		`{"task_ids":["1"],"operation":"assignee","value":"2"}`,
		`{"task_ids":["1"],"operation":"category","value":"3"}`,
		`{"task_ids":["1"],"operation":"add_label","value":"3"}`,
		`{"task_ids":["1"],"operation":"remove_label","value":"3"}`,
		`{"task_ids":["1"],"operation":"priority","value":"high"}`,
		`{"task_ids":["1"],"operation":"due_at","value":"2026-12-21T12:00:00Z"}`,
	}
	invalid := []string{
		`{"task_ids":[],"operation":"priority","value":"high"}`,
		`{"task_ids":["1","1"],"operation":"priority","value":"high"}`,
		`{"task_ids":["1"],"operation":"priority"}`,
		`{"task_ids":["1"],"operation":"priority","value":null}`,
		`{"task_ids":["1"],"operation":"add_label","value":null}`,
		`{"task_ids":["1"],"operation":"unknown","value":null}`,
		`{"task_ids":["1"],"operation":"priority","value":123}`,
		`{"task_ids":["1"],"operation":"priority","value":" high "}`,
		`{"task_ids":["1"],"operation":"priority","value":"invalid"}`,
		`{"task_ids":["1"],"operation":"status","value":"completed"}`,
		`{"task_ids":["1"],"operation":"due_at","value":"tomorrow"}`,
		`{"task_ids":["1"],"operation":"add_label","value":"invalid"}`,
	}
	for _, tc := range []struct {
		cases []string
		want  bool
	}{{valid, true}, {invalid, false}} {
		for _, raw := range tc.cases {
			var request BulkTaskRequest
			if err := json.Unmarshal([]byte(raw), &request); err != nil {
				t.Fatal(err)
			}
			if got := request.validate() == nil; got != tc.want {
				t.Errorf("%s: valid=%v", raw, got)
			}
		}
	}
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = fmt.Sprint(i + 1)
	}
	request := BulkTaskRequest{TaskIDs: ids, Operation: "priority", Value: json.RawMessage(`"high"`)}
	if request.validate() == nil {
		t.Fatal("accepted more than 100 tasks")
	}
	request.TaskIDs = ids[:100]
	if err := request.validate(); err != nil {
		t.Fatalf("rejected exactly 100 tasks: %v", err)
	}
}
