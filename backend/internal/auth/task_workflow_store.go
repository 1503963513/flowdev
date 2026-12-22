package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type TaskVersionInput struct {
	Version *int64 `json:"version,omitempty"`
}

type TransferTaskInput struct {
	AssigneeID string `json:"assignee_id"`
	Note       string `json:"note,omitempty"`
	Version    *int64 `json:"version,omitempty"`
}

type TaskAcceptInput struct {
	Note    string `json:"note,omitempty"`
	Version *int64 `json:"version,omitempty"`
}

type TaskRejectInput struct {
	Reason  string `json:"reason"`
	Version *int64 `json:"version,omitempty"`
}

type TaskCancelInput struct {
	Note    string `json:"note,omitempty"`
	Version *int64 `json:"version,omitempty"`
}

type TaskReopenInput struct {
	DueAt   OptionalTaskTime `json:"due_at"`
	Note    string           `json:"note,omitempty"`
	Version *int64           `json:"version,omitempty"`
}

type TaskHistoryEntry struct {
	ID            string          `json:"id"`
	TaskID        string          `json:"task_id"`
	ActorID       string          `json:"actor_id"`
	ActorUsername string          `json:"actor_username"`
	ActorName     string          `json:"actor_name"`
	Action        string          `json:"action"`
	Details       json.RawMessage `json:"details"`
	CreatedAt     time.Time       `json:"created_at"`
}

type TaskHistoryPage struct {
	Items    []TaskHistoryEntry `json:"items"`
	Total    int                `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
}

func normalizeTaskTextNote(value string, required bool, name string) (string, string) {
	value = strings.TrimSpace(value)
	if required && value == "" {
		return "", name + "不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxTaskNoteLength || len(value) > maxTaskNoteLength*4 {
		return "", fmt.Sprintf("%s不能超过 %d 个字符。", name, maxTaskNoteLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return "", name + "不能包含不可见的控制字符。"
		}
	}
	return value, ""
}

func validateTaskActionVersion(taskVersion int64, inputVersion *int64) error {
	if inputVersion == nil {
		return nil
	}
	if *inputVersion <= 0 {
		return projectValidation("version", "必须提供有效的任务版本号。")
	}
	if *inputVersion != taskVersion {
		return ErrTaskConflict
	}
	return nil
}

func taskIsManager(actor projectActor, membership projectMembership) bool {
	return actor.SystemAdmin || (membership.role == projectRoleAdmin && membership.active)
}

func taskIsEffectiveAssignee(task Task, actor projectActor, membership projectMembership) bool {
	return task.Assignee != nil && task.Assignee.ID == actor.ID && membership.role != "" && membership.active
}

func taskCanReview(task Task, actor projectActor, membership projectMembership) bool {
	return task.Creator.ID == actor.ID || taskIsManager(actor, membership)
}

func taskUserDetails(user *TaskUser) map[string]any {
	if user == nil {
		return nil
	}
	return map[string]any{"id": user.ID, "username": user.Username, "display_name": user.DisplayName}
}

func (s *Postgres) finishTaskActionTx(ctx context.Context, tx *sql.Tx, actor projectActor, taskID, action string, details any) (Task, error) {
	updated, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return Task{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, taskID, actor.ID, action, details); err != nil {
		return Task{}, err
	}
	recipients, err := s.prepareTaskActionNotificationsTx(ctx, tx, actor, updated, action, details, time.Now().UTC())
	if err != nil {
		return Task{}, err
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	s.publishInbox(recipients)
	return updated, nil
}

func (s *Postgres) StartTask(ctx context.Context, actorID, taskID string, input TaskVersionInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if !taskIsEffectiveAssignee(task, actor, membership) {
		return Task{}, ErrForbidden
	}
	if err = validateTaskActionVersion(task.Version, input.Version); err != nil {
		return Task{}, err
	}
	if task.Status != taskStatusPending {
		return Task{}, ErrInvalidTaskTransition
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET status='in_progress',version=version+1,updated_at=now() WHERE id=$1::bigint AND version=$2`, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return Task{}, err
	} else if affected != 1 {
		return Task{}, ErrTaskConflict
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.started", map[string]any{"from": taskStatusPending, "to": taskStatusInProgress})
}

func (s *Postgres) SubmitTask(ctx context.Context, actorID, taskID string, input TaskVersionInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if !taskIsEffectiveAssignee(task, actor, membership) {
		return Task{}, ErrForbidden
	}
	if err = validateTaskActionVersion(task.Version, input.Version); err != nil {
		return Task{}, err
	}
	if task.Status != taskStatusInProgress {
		return Task{}, ErrInvalidTaskTransition
	}
	unfinishedSubtasks, err := unfinishedSubtaskCountTx(ctx, tx, task.ID)
	if err != nil {
		return Task{}, err
	}
	if unfinishedSubtasks > 0 {
		return Task{}, ErrParentHasUnfinishedSubtasks
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET status='pending_acceptance',version=version+1,updated_at=now() WHERE id=$1::bigint AND version=$2`, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return Task{}, err
	} else if affected != 1 {
		return Task{}, ErrTaskConflict
	}
	unfinishedChecklistItems := 0
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM task_checklist_items i JOIN task_checklists c ON c.id=i.checklist_id WHERE c.task_id=$1::bigint AND NOT i.completed`, taskID).Scan(&unfinishedChecklistItems); err != nil {
		return Task{}, err
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.submitted", map[string]any{
		"from": taskStatusInProgress, "to": taskStatusPendingAcceptance, "unfinished_checklist_items": unfinishedChecklistItems,
	})
}

func (s *Postgres) TransferTask(ctx context.Context, actorID, taskID string, input TransferTaskInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	currentAssignee := task.Assignee != nil && task.Assignee.ID == actor.ID
	if !currentAssignee && !taskIsManager(actor, membership) {
		return Task{}, ErrForbidden
	}
	if err = validateTaskActionVersion(task.Version, input.Version); err != nil {
		return Task{}, err
	}
	if task.Assignee == nil || (task.Status != taskStatusPending && task.Status != taskStatusInProgress) {
		return Task{}, ErrInvalidTaskTransition
	}
	note, message := normalizeTaskTextNote(input.Note, false, "转派说明")
	if message != "" {
		return Task{}, projectValidation("note", message)
	}
	assigneeID := strings.TrimSpace(input.AssigneeID)
	if !validUserID(assigneeID) {
		return Task{}, projectValidation("assignee_id", "负责人必须是本项目的有效成员。")
	}
	if assigneeID == task.Assignee.ID {
		return Task{}, projectValidation("assignee_id", "新负责人不能与当前负责人相同。")
	}
	if err = ensureTaskAssigneeTx(ctx, tx, task.ProjectID, assigneeID); err != nil {
		return Task{}, err
	}
	target, err := getProjectUserTx(ctx, tx, assigneeID)
	if err != nil {
		return Task{}, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET assignee_id=$1::bigint,version=version+1,updated_at=now() WHERE id=$2::bigint AND version=$3`, assigneeID, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return Task{}, err
	} else if affected != 1 {
		return Task{}, ErrTaskConflict
	}
	details := map[string]any{
		"from": taskUserDetails(task.Assignee),
		"to": map[string]any{
			"id": target.ID, "username": target.Username, "display_name": target.DisplayName,
		},
		"note": note,
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.transferred", details)
}

func (s *Postgres) AcceptTask(ctx context.Context, actorID, taskID string, input TaskAcceptInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if !taskCanReview(task, actor, membership) {
		return Task{}, ErrForbidden
	}
	if err = validateTaskActionVersion(task.Version, input.Version); err != nil {
		return Task{}, err
	}
	if task.Status != taskStatusPendingAcceptance {
		return Task{}, ErrInvalidTaskTransition
	}
	note, message := normalizeTaskTextNote(input.Note, false, "验收说明")
	if message != "" {
		return Task{}, projectValidation("note", message)
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET status='completed',version=version+1,updated_at=now() WHERE id=$1::bigint AND version=$2`, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return Task{}, err
	} else if affected != 1 {
		return Task{}, ErrTaskConflict
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.accepted", map[string]any{"from": taskStatusPendingAcceptance, "to": taskStatusCompleted, "note": note})
}

func (s *Postgres) RejectTask(ctx context.Context, actorID, taskID string, input TaskRejectInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if !taskCanReview(task, actor, membership) {
		return Task{}, ErrForbidden
	}
	if err = validateTaskActionVersion(task.Version, input.Version); err != nil {
		return Task{}, err
	}
	if task.Status != taskStatusPendingAcceptance {
		return Task{}, ErrInvalidTaskTransition
	}
	reason, message := normalizeTaskTextNote(input.Reason, true, "退回原因")
	if message != "" {
		return Task{}, projectValidation("reason", message)
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET status='in_progress',version=version+1,updated_at=now() WHERE id=$1::bigint AND version=$2`, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return Task{}, err
	} else if affected != 1 {
		return Task{}, ErrTaskConflict
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.rejected", map[string]any{"from": taskStatusPendingAcceptance, "to": taskStatusInProgress, "reason": reason})
}

func (s *Postgres) CancelTask(ctx context.Context, actorID, taskID string, input TaskCancelInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if task.Creator.ID != actor.ID && !taskIsManager(actor, membership) {
		return Task{}, ErrForbidden
	}
	if err = validateTaskActionVersion(task.Version, input.Version); err != nil {
		return Task{}, err
	}
	if task.Status != taskStatusPending && task.Status != taskStatusInProgress && task.Status != taskStatusPendingAcceptance {
		return Task{}, ErrInvalidTaskTransition
	}
	unfinishedSubtasks, err := unfinishedSubtaskCountTx(ctx, tx, task.ID)
	if err != nil {
		return Task{}, err
	}
	if unfinishedSubtasks > 0 {
		return Task{}, ErrParentHasUnfinishedSubtasks
	}
	note, message := normalizeTaskTextNote(input.Note, false, "取消说明")
	if message != "" {
		return Task{}, projectValidation("note", message)
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET status='cancelled',version=version+1,updated_at=now() WHERE id=$1::bigint AND version=$2`, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return Task{}, err
	} else if affected != 1 {
		return Task{}, ErrTaskConflict
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.cancelled", map[string]any{"from": task.Status, "to": taskStatusCancelled, "note": note})
}

func (s *Postgres) ReopenTask(ctx context.Context, actorID, taskID string, input TaskReopenInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if task.Creator.ID != actor.ID && !taskIsManager(actor, membership) {
		return Task{}, ErrForbidden
	}
	if err = validateTaskActionVersion(task.Version, input.Version); err != nil {
		return Task{}, err
	}
	if task.Status != taskStatusCompleted && task.Status != taskStatusCancelled {
		return Task{}, ErrInvalidTaskTransition
	}
	if parentLocksSubtaskReopen(task) {
		return Task{}, ErrParentLocksSubtaskReopen
	}
	note, message := normalizeTaskTextNote(input.Note, false, "重开说明")
	if message != "" {
		return Task{}, projectValidation("note", message)
	}
	newDueAt := task.DueAt
	if input.DueAt.Set {
		var dueMessage string
		newDueAt, dueMessage = normalizeTaskDueAt(input.DueAt.Value)
		if dueMessage != "" {
			return Task{}, projectValidation("due_at", dueMessage)
		}
	}
	retainedAssignee := task.Assignee
	assigneeCleared := false
	if retainedAssignee != nil {
		active, activeErr := activeTaskAssigneeTx(ctx, tx, task.ProjectID, retainedAssignee.ID)
		if activeErr != nil {
			return Task{}, activeErr
		}
		if !active {
			retainedAssignee = nil
			assigneeCleared = true
		}
	}
	var dueParam any
	if newDueAt != nil {
		dueParam = *newDueAt
	}
	assigneeID := ""
	if retainedAssignee != nil {
		assigneeID = retainedAssignee.ID
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET status='pending',due_at=$1,assignee_id=NULLIF($2,'')::bigint,version=version+1,updated_at=now() WHERE id=$3::bigint AND version=$4`, dueParam, assigneeID, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return Task{}, err
	} else if affected != 1 {
		return Task{}, ErrTaskConflict
	}
	details := map[string]any{
		"from": task.Status, "to": taskStatusPending,
		"due_at":           map[string]any{"from": taskDueValue(task.DueAt), "to": taskDueValue(newDueAt)},
		"assignee_cleared": assigneeCleared, "note": note,
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.reopened", details)
}

func (s *Postgres) ListTaskHistory(ctx context.Context, actorID, taskID string, page, pageSize int) (TaskHistoryPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return TaskHistoryPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskHistoryPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return TaskHistoryPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskHistoryPage{}, err
	}
	if _, err = getTaskViewTx(ctx, tx, actor, taskID); err != nil {
		return TaskHistoryPage{}, err
	}
	page, pageSize = normalizePage(page, pageSize)
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM task_history WHERE task_id=$1::bigint`, taskID).Scan(&total); err != nil {
		return TaskHistoryPage{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT h.id::text,h.task_id::text,h.actor_id::text,u.username,u.display_name,h.action,h.details,h.created_at
		FROM task_history h JOIN users u ON u.id=h.actor_id WHERE h.task_id=$1::bigint
		ORDER BY h.created_at DESC,h.id DESC LIMIT $2 OFFSET $3`, taskID, pageSize, (page-1)*pageSize)
	if err != nil {
		return TaskHistoryPage{}, err
	}
	defer rows.Close()
	items := make([]TaskHistoryEntry, 0)
	for rows.Next() {
		var entry TaskHistoryEntry
		var details []byte
		if err = rows.Scan(&entry.ID, &entry.TaskID, &entry.ActorID, &entry.ActorUsername, &entry.ActorName, &entry.Action, &details, &entry.CreatedAt); err != nil {
			return TaskHistoryPage{}, err
		}
		if len(details) == 0 {
			details = []byte("{}")
		}
		entry.Details = append(json.RawMessage(nil), details...)
		entry.CreatedAt = entry.CreatedAt.UTC()
		items = append(items, entry)
	}
	if err = rows.Err(); err != nil {
		return TaskHistoryPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskHistoryPage{}, err
	}
	return TaskHistoryPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}
