package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

type bulkTaskError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type bulkTaskResult struct {
	TaskID  string         `json:"task_id"`
	Success bool           `json:"success"`
	Error   *bulkTaskError `json:"error,omitempty"`
}

func bulkFailure(err error) *bulkTaskError {
	switch {
	case errors.Is(err, ErrForbidden):
		return &bulkTaskError{"forbidden", "没有权限修改此任务。"}
	case errors.Is(err, ErrNotFound):
		return &bulkTaskError{"not_found", "任务不存在或不属于此项目。"}
	case errors.Is(err, ErrProjectArchived):
		return &bulkTaskError{"project_archived", "项目已归档。"}
	case errors.Is(err, ErrTaskConflict), errors.Is(err, ErrTaskAlreadyAssigned):
		return &bulkTaskError{"task_conflict", "任务已被修改，请重试。"}
	case errors.Is(err, ErrInvalidTaskTransition), errors.Is(err, ErrTaskNotAssignable):
		return &bulkTaskError{"invalid_task_transition", "当前任务状态不允许此操作。"}
	default:
		var validation *ValidationErrors
		if errors.As(err, &validation) && len(validation.Errors) > 0 {
			return &bulkTaskError{"validation_failed", validation.Errors[0].Message}
		}
		return &bulkTaskError{"internal_error", "操作失败，请稍后重试。"}
	}
}

type bulkAssigneeStore interface {
	ClearBulkAssignee(context.Context, string, string, string, int64) error
}

func (h *handler) bulkTasks(w http.ResponseWriter, r *http.Request) {
	session, store, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input BulkTaskRequest
	if !decodeLimit(w, r, &input, 32768) {
		return
	}
	if input.validate() != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	// Check project visibility even when every supplied task belongs elsewhere.
	if _, err := store.ListProjectTasks(r.Context(), session.User.ID, projectID, TaskFilter{Page: 1, PageSize: 1}); err != nil {
		h.fail(w, err)
		return
	}
	var value *string
	if !bytes.Equal(bytes.TrimSpace(input.Value), []byte("null")) {
		var v string
		_ = json.Unmarshal(input.Value, &v)
		value = &v
	}
	results := make([]bulkTaskResult, 0, len(input.TaskIDs))
	for _, id := range input.TaskIDs {
		err := executeBulkTask(r.Context(), store, session.User.ID, projectID, id, input.Operation, value)
		result := bulkTaskResult{TaskID: id, Success: err == nil}
		if err != nil {
			result.Error = bulkFailure(err)
		}
		results = append(results, result)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func executeBulkTask(ctx context.Context, store TaskStore, actorID, projectID, id, operation string, value *string) error {
	task, err := store.GetTask(ctx, actorID, id)
	if err != nil {
		return err
	}
	if task.ProjectID != projectID {
		return ErrNotFound
	}
	if operation == "assignee" {
		if value == nil {
			clearer, ok := store.(bulkAssigneeStore)
			if !ok {
				return errors.New("bulk assignee clearing unavailable")
			}
			return clearer.ClearBulkAssignee(ctx, actorID, projectID, id, task.Version)
		}
		if task.Assignee == nil {
			_, err = store.AssignTask(ctx, actorID, id, AssignTaskInput{AssigneeID: *value, Version: &task.Version})
			return err
		}
		if task.Assignee.ID == *value {
			// Revalidate under the same lock as clearing, without changing the value.
			checker, ok := store.(interface {
				CheckBulkAssignee(context.Context, string, string, string, int64) error
			})
			if !ok {
				return errors.New("bulk assignee check unavailable")
			}
			return checker.CheckBulkAssignee(ctx, actorID, projectID, id, task.Version)
		}
		_, err = store.TransferTask(ctx, actorID, id, TransferTaskInput{AssigneeID: *value, Version: &task.Version})
		return err
	}
	update := UpdateTaskInput{Version: task.Version}
	switch operation {
	case "priority":
		update.Priority = value
	case "due_at":
		update.DueAt.Set = true
		if value != nil {
			parsed, _ := time.Parse(time.RFC3339, *value)
			update.DueAt.Value = &parsed
		}
	case "category":
		update.CategoryID = OptionalTaskCategory{Set: true, Value: value}
	case "add_label", "remove_label":
		ids := make([]string, 0, len(task.Labels)+1)
		exists := false
		for _, label := range task.Labels {
			if label.ID == *value {
				exists = true
				if operation == "remove_label" {
					continue
				}
			}
			ids = append(ids, label.ID)
		}
		if operation == "add_label" && !exists {
			ids = append(ids, *value)
		}
		// Validate removal targets too, including labels not currently on the task.
		if operation == "remove_label" && !exists {
			return validateBulkLabel(ctx, store, actorID, projectID, id, task.Version, *value)
		}
		update.LabelIDs = OptionalTaskLabels{Set: true, Value: ids}
	}
	_, err = store.UpdateTask(ctx, actorID, id, update)
	return err
}

func validateBulkLabel(ctx context.Context, store TaskStore, actorID, projectID, id string, version int64, labelID string) error {
	validator, ok := store.(interface {
		ValidateBulkLabel(context.Context, string, string, string, int64, string) error
	})
	if !ok {
		return errors.New("bulk label validation unavailable")
	}
	return validator.ValidateBulkLabel(ctx, actorID, projectID, id, version, labelID)
}
