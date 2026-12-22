package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrParentHasUnfinishedSubtasks blocks both accepting and cancelling a parent.
	ErrParentHasUnfinishedSubtasks = errors.New("parent has unfinished subtasks")
	// ErrParentNotAcceptingSubtasks means the parent is not pending or in progress.
	ErrParentNotAcceptingSubtasks = errors.New("parent is not accepting subtasks")
	ErrNestedSubtasksUnsupported  = errors.New("nested subtasks are not supported")
	// ErrParentLocksSubtaskReopen blocks reopening a child while its parent is
	// waiting for acceptance or has already been completed.
	ErrParentLocksSubtaskReopen = errors.New("parent status does not allow reopening a subtask")
)

// CreateSubtaskInput controls both inheritance and independent child fields.
// Omitted priority/due_at/category_id/label_ids inherit the parent. Explicit
// JSON null (or an empty label list) clears an optional inherited value.
// AssigneeID is never inherited: omitted or null creates an unassigned child;
// an explicit valid project member assigns the child at creation, as with tasks.
type CreateSubtaskInput struct {
	Title       string               `json:"title"`
	Description string               `json:"description,omitempty"`
	Priority    *string              `json:"priority,omitempty"`
	AssigneeID  *string              `json:"assignee_id,omitempty"`
	DueAt       OptionalTaskTime     `json:"due_at"`
	CategoryID  OptionalTaskCategory `json:"category_id"`
	LabelIDs    OptionalTaskLabels   `json:"label_ids"`
	ImageIDs    []string             `json:"image_ids,omitempty"`
}

// SubtaskPage is returned for a parent task's detail view. Progress mirrors
// Task.SubtaskProgress from the same repeatable-read snapshot.
type SubtaskPage struct {
	Items    []Task          `json:"items"`
	Total    int             `json:"total"`
	Progress SubtaskProgress `json:"progress"`
}

func (s *Postgres) CreateSubtask(ctx context.Context, actorID, parentID string, input CreateSubtaskInput) (Task, error) {
	if !validUserID(actorID) || !validUserID(parentID) {
		return Task{}, ErrNotFound
	}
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
	projectID, err := taskProjectIDTx(ctx, tx, parentID)
	if err != nil {
		return Task{}, err
	}
	// Project row locking is the shared mutation gate for parent creation,
	// submission, cancellation and child reopening. No check below may rely on
	// an unlocked read or on client-side validation.
	project, membership, err := projectAccessTx(ctx, tx, actor, projectID, false, true)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if !taskIsManager(actor, membership) && membership.role == "" {
		return Task{}, ErrForbidden
	}
	var lockedParentID string
	if err = tx.QueryRowContext(ctx, `SELECT id::text FROM tasks WHERE id=$1::bigint FOR UPDATE`, parentID).Scan(&lockedParentID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, ErrNotFound
		}
		return Task{}, err
	}
	parent, err := getTaskViewTx(ctx, tx, actor, parentID)
	if err != nil {
		return Task{}, err
	}
	if parent.ParentTask != nil {
		return Task{}, ErrNestedSubtasksUnsupported
	}
	if parent.Status != taskStatusPending && parent.Status != taskStatusInProgress {
		return Task{}, ErrParentNotAcceptingSubtasks
	}

	problems := make([]FieldError, 0)
	title, message := normalizeTaskTitle(input.Title)
	if message != "" {
		problems = append(problems, FieldError{Field: "title", Message: message})
	}
	description, message := normalizeTaskDescription(input.Description)
	if message != "" {
		problems = append(problems, FieldError{Field: "description", Message: message})
	}
	priority := parent.Priority
	if input.Priority != nil {
		priority, message = normalizeTaskPriority(*input.Priority, true)
		if message != "" {
			problems = append(problems, FieldError{Field: "priority", Message: message})
		}
	}
	dueAt := parent.DueAt
	if input.DueAt.Set {
		dueAt, message = normalizeTaskDueAt(input.DueAt.Value)
		if message != "" {
			problems = append(problems, FieldError{Field: "due_at", Message: message})
		}
	}
	assigneeID := ""
	assigneeValid := true
	if input.AssigneeID != nil {
		assigneeID = strings.TrimSpace(*input.AssigneeID)
		if assigneeID != "" && !validUserID(assigneeID) {
			assigneeValid = false
			problems = append(problems, FieldError{Field: "assignee_id", Message: "负责人必须是本项目的有效成员。"})
		}
	}
	if err = projectValidationList(problems); err != nil {
		return Task{}, err
	}

	// Omitted values inherit the parent. Explicit null clears an optional field;
	// priority has no null state and explicitly normal is sent as "normal".
	category := parent.Category
	if input.CategoryID.Set {
		category, err = resolveTaskCategoryTx(ctx, tx, projectID, input.CategoryID.Value)
		if err != nil {
			return Task{}, err
		}
	}
	labels := parent.Labels
	if input.LabelIDs.Set {
		labels, err = resolveTaskLabelsTx(ctx, tx, projectID, input.LabelIDs.Value)
		if err != nil {
			return Task{}, err
		}
	}
	if assigneeValid && assigneeID != "" {
		if err = ensureTaskAssigneeTx(ctx, tx, projectID, assigneeID); err != nil {
			return Task{}, err
		}
	}

	var sequence int64
	if err = tx.QueryRowContext(ctx, `SELECT nextval('task_number_seq')`).Scan(&sequence); err != nil {
		return Task{}, err
	}
	number := fmt.Sprintf("FD-%06d", sequence)
	var taskID string
	var dueParam any
	if dueAt != nil {
		dueParam = *dueAt
	}
	categoryParam := ""
	if category != nil {
		categoryParam = category.ID
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO tasks(project_id,task_number,title,description,priority,status,due_at,created_by,assignee_id,category_id,parent_task_id)
		VALUES($1::bigint,$2,$3,$4,$5,'pending',$6,$7::bigint,NULLIF($8,'')::bigint,NULLIF($9,'')::bigint,$10::bigint)
		RETURNING id::text`, projectID, number, title, description, priority, dueParam, actor.ID, assigneeID, categoryParam, parent.ID).Scan(&taskID)
	if err != nil {
		return Task{}, err
	}
	if _, _, err = s.attachTaskImagesTx(ctx, tx, actor.ID, projectID, taskID, input.ImageIDs); err != nil {
		return Task{}, err
	}
	if err = replaceTaskLabelsTx(ctx, tx, taskID, labels); err != nil {
		return Task{}, err
	}
	created, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return Task{}, err
	}
	createdDetails := map[string]any{
		"number": created.Number, "title": created.Title, "priority": created.Priority, "status": created.Status,
		"image_count": len(created.Images),
		"parent_task": map[string]any{"id": parent.ID, "number": parent.Number, "title": parent.Title, "status": parent.Status},
	}
	if created.Assignee != nil {
		createdDetails["assignee_id"] = created.Assignee.ID
	}
	if created.Category != nil {
		createdDetails["category"] = created.Category.Name
	}
	if len(created.Labels) > 0 {
		createdDetails["labels"] = taskLabelHistoryValue(created.Labels)
	}
	if err = insertTaskHistoryTx(ctx, tx, taskID, actor.ID, "task.created", createdDetails); err != nil {
		return Task{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, parent.ID, actor.ID, "subtask.created", map[string]any{
		"subtask_id": created.ID, "number": created.Number, "title": created.Title, "status": created.Status,
	}); err != nil {
		return Task{}, err
	}
	if created.Assignee != nil {
		if err = insertTaskHistoryTx(ctx, tx, taskID, actor.ID, "task.assigned", map[string]any{
			"assignee_id": created.Assignee.ID, "assignee_username": created.Assignee.Username,
			"assignee_display_name": created.Assignee.DisplayName, "mode": "initial",
		}); err != nil {
			return Task{}, err
		}
	}
	if err = resetTaskReminderTx(ctx, tx, created.ID, created.DueAt); err != nil {
		return Task{}, err
	}
	drafts, err := taskCreatedNotificationDraftsTx(ctx, tx, actor, created, time.Now().UTC())
	if err != nil {
		return Task{}, err
	}
	recipients, err := insertNotificationsTx(ctx, tx, drafts)
	if err != nil {
		return Task{}, err
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	s.publishInbox(recipients)
	return created, nil
}

func unfinishedSubtaskCountTx(ctx context.Context, tx *sql.Tx, parentID string) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tasks WHERE parent_task_id=$1::bigint AND status IN ('pending','in_progress','pending_acceptance')`, parentID).Scan(&count)
	return count, err
}

func (s *Postgres) ListSubtasks(ctx context.Context, actorID, parentID string) (SubtaskPage, error) {
	if !validUserID(actorID) || !validUserID(parentID) {
		return SubtaskPage{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return SubtaskPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return SubtaskPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return SubtaskPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return SubtaskPage{}, err
	}
	parent, err := getTaskViewTx(ctx, tx, actor, parentID)
	if err != nil {
		return SubtaskPage{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+taskSelectColumns+taskFromJoin+`
		WHERE t.parent_task_id=$2::bigint AND ($3::boolean OR `+taskActiveMembershipJoin+`)
		ORDER BY t.created_at ASC,t.id ASC`, actor.ID, parent.ID, actor.SystemAdmin)
	if err != nil {
		return SubtaskPage{}, err
	}
	defer rows.Close()
	items := make([]Task, 0, parent.SubtaskProgress.Total)
	for rows.Next() {
		item, scanErr := scanTaskView(rows, actor.ID, actor.SystemAdmin)
		if scanErr != nil {
			return SubtaskPage{}, scanErr
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return SubtaskPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return SubtaskPage{}, err
	}
	return SubtaskPage{Items: items, Total: parent.SubtaskProgress.Total, Progress: parent.SubtaskProgress}, nil
}
