package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// BulkTaskRequest represents exactly one operation over a bounded set of tasks.
// Value remains raw so an explicit null is distinguishable from an omitted field.
type BulkTaskRequest struct {
	TaskIDs   []string        `json:"task_ids"`
	Operation string          `json:"operation"`
	Value     json.RawMessage `json:"value"`
}

func (in BulkTaskRequest) validate() error {
	if len(in.TaskIDs) == 0 || len(in.TaskIDs) > 100 {
		return errors.New("task_ids must contain between 1 and 100 tasks")
	}
	seen := make(map[string]bool, len(in.TaskIDs))
	for _, id := range in.TaskIDs {
		if !validUserID(id) || seen[id] {
			return errors.New("task_ids must contain unique valid identifiers")
		}
		seen[id] = true
	}
	value := bytes.TrimSpace(in.Value)
	if len(value) == 0 {
		return errors.New("value is required")
	}
	if bytes.Equal(value, []byte("null")) {
		switch in.Operation {
		case "assignee", "due_at", "category":
			return nil
		}
		return errors.New("this operation cannot be cleared")
	}
	var v string
	if json.Unmarshal(value, &v) != nil || strings.TrimSpace(v) != v || v == "" {
		return errors.New("value must be a nonempty string")
	}
	switch in.Operation {
	case "assignee", "category", "add_label", "remove_label":
		if !validUserID(v) {
			return errors.New("value must be a valid identifier")
		}
	case "priority":
		if _, message := normalizeTaskPriority(v, false); message != "" {
			return errors.New("invalid priority")
		}
	case "due_at":
		if _, err := time.Parse(time.RFC3339, v); err != nil {
			return errors.New("invalid deadline")
		}
	default:
		return errors.New("invalid operation")
	}
	return nil
}
