package auth

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Task relation kinds are returned from the perspective of the task whose
// detail is being viewed. "blocked_by" points at a prerequisite; "blocks"
// points at a dependent. Only "related" and "blocked_by" may be requested.
const (
	taskRelationRelated   = "related"
	taskRelationBlockedBy = "blocked_by"
	taskRelationBlocks    = "blocks"
)

var (
	ErrTaskRelationSelf         = errors.New("task cannot relate to itself")
	ErrTaskRelationCrossProject = errors.New("task relation crosses projects")
	ErrTaskRelationDuplicate    = errors.New("task relation already exists")
	ErrTaskRelationParentChild  = errors.New("parent and child tasks cannot block each other")
	ErrTaskRelationCycle        = errors.New("task relation would create a dependency cycle")
)

type CreateTaskRelationInput struct {
	Kind   string `json:"kind"`
	TaskID string `json:"task_id"`
}

// TaskRelationTask is the task at the other end of a relation. Its Title is
// captured in task history when the relation changes, so later renames do not
// rewrite what happened.
type TaskRelationTask struct {
	ID        string `json:"id"`
	Number    string `json:"number"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	ProjectID string `json:"project_id"`
}

// TaskRelation is one relation from the current task's point of view.
// State is dynamically derived from the prerequisite task: "waiting" while
// it is unfinished, "released" when completed and "cancelled" when the
// prerequisite was cancelled. Related-only pairs have state "related".
type TaskRelation struct {
	ID        string           `json:"id"`
	Kind      string           `json:"kind"`
	Role      string           `json:"role"`
	State     string           `json:"state"`
	Task      TaskRelationTask `json:"task"`
	CreatedBy TaskUser         `json:"created_by"`
	CreatedAt time.Time        `json:"created_at"`
	CanRemove bool             `json:"can_remove"`
}

type TaskRelationPage struct {
	Items []TaskRelation `json:"items"`
	Total int            `json:"total"`
}

func taskRelationPerspective(dbKind, currentTaskID, sourceTaskID string) string {
	if dbKind == taskRelationRelated {
		return taskRelationRelated
	}
	if currentTaskID == sourceTaskID {
		return taskRelationBlockedBy
	}
	return taskRelationBlocks
}

func taskRelationRole(kind string) string {
	switch kind {
	case taskRelationBlockedBy:
		return "blocked"
	case taskRelationBlocks:
		return "blocking"
	default:
		return "related"
	}
}

func taskRelationState(kind, prerequisiteStatus string) string {
	if kind == taskRelationRelated {
		return taskRelationRelated
	}
	switch prerequisiteStatus {
	case taskStatusCompleted:
		return "released"
	case taskStatusCancelled:
		return "cancelled"
	default:
		return "waiting"
	}
}

func taskRelationHistoryDetails(relationID, kind string, other Task) map[string]any {
	return map[string]any{
		"relation_id": relationID,
		"kind":        kind,
		"role":        taskRelationRole(kind),
		"related_task": map[string]any{
			"id": other.ID, "number": other.Number, "title": other.Title,
		},
	}
}

func taskRelationTarget(task Task) TaskRelationTask {
	return TaskRelationTask{ID: task.ID, Number: task.Number, Title: task.Title, Status: task.Status, ProjectID: task.ProjectID}
}

// ListTaskRelations returns both directions of every relation involving the
// task. Ordinary relations are shown once; directed dependencies are shown as
// blocked_by on the dependent task and blocks on the prerequisite task.
func (s *Postgres) ListTaskRelations(ctx context.Context, actorID, taskID string) (TaskRelationPage, error) {
	if !validUserID(actorID) || !validUserID(taskID) {
		return TaskRelationPage{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return TaskRelationPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskRelationPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return TaskRelationPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskRelationPage{}, err
	}
	task, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return TaskRelationPage{}, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT r.id::text,r.kind,r.source_task_id::text,
			other.id::text,other.task_number,other.title,other.status,other.project_id::text,
			prerequisite.status,cu.id::text,cu.username,cu.display_name,cu.active,r.created_at
		FROM task_relations r
		JOIN tasks other ON other.id=CASE WHEN r.source_task_id=$2::bigint THEN r.target_task_id ELSE r.source_task_id END
		JOIN tasks prerequisite ON prerequisite.id=r.target_task_id
		JOIN users cu ON cu.id=r.created_by
		WHERE r.project_id=$1::bigint AND (r.source_task_id=$2::bigint OR r.target_task_id=$2::bigint)
		ORDER BY CASE r.kind WHEN 'blocked_by' THEN 0 ELSE 1 END,r.created_at ASC,r.id ASC`, task.ProjectID, task.ID)
	if err != nil {
		return TaskRelationPage{}, err
	}
	defer rows.Close()
	items := make([]TaskRelation, 0)
	for rows.Next() {
		var item TaskRelation
		var dbKind, sourceID, prerequisiteStatus string
		if err = rows.Scan(&item.ID, &dbKind, &sourceID,
			&item.Task.ID, &item.Task.Number, &item.Task.Title, &item.Task.Status, &item.Task.ProjectID,
			&prerequisiteStatus, &item.CreatedBy.ID, &item.CreatedBy.Username, &item.CreatedBy.DisplayName, &item.CreatedBy.Active, &item.CreatedAt,
		); err != nil {
			return TaskRelationPage{}, err
		}
		item.Kind = taskRelationPerspective(dbKind, task.ID, sourceID)
		item.Role = taskRelationRole(item.Kind)
		item.State = taskRelationState(item.Kind, prerequisiteStatus)
		item.CanRemove = task.CanEdit
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return TaskRelationPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskRelationPage{}, err
	}
	return TaskRelationPage{Items: items, Total: len(items)}, nil
}

func normalizeTaskRelationInput(input CreateTaskRelationInput) (string, string, []FieldError) {
	kind := strings.TrimSpace(input.Kind)
	targetID := strings.TrimSpace(input.TaskID)
	problems := make([]FieldError, 0)
	if kind != taskRelationRelated && kind != taskRelationBlockedBy {
		problems = append(problems, FieldError{Field: "kind", Message: "关系类型必须为 related 或 blocked_by。"})
	}
	if !validUserID(targetID) {
		problems = append(problems, FieldError{Field: "task_id", Message: "请选择有效的目标任务。"})
	}
	return kind, targetID, problems
}

func blockedByPathTx(ctx context.Context, tx *sql.Tx, projectID, fromTaskID, toTaskID string) (bool, error) {
	var reachable bool
	err := tx.QueryRowContext(ctx, `
		WITH RECURSIVE reachable(task_id) AS (
			SELECT r.target_task_id FROM task_relations r
			WHERE r.project_id=$1::bigint AND r.kind='blocked_by' AND r.source_task_id=$2::bigint
			UNION
			SELECT r.target_task_id FROM task_relations r JOIN reachable v ON r.source_task_id=v.task_id
			WHERE r.project_id=$1::bigint AND r.kind='blocked_by'
		)
		SELECT EXISTS(SELECT 1 FROM reachable WHERE task_id=$3::bigint)`, projectID, fromTaskID, toTaskID).Scan(&reachable)
	return reachable, err
}

// CreateTaskRelation adds an ordinary link or a directed "current is blocked
// by target" dependency. The project row lock serializes graph mutations for
// the whole project, so cycle and uniqueness checks cannot race with another
// relation writer. Task state transitions take the same project lock; they do
// not call this method and relations never change either task's status.
func (s *Postgres) CreateTaskRelation(ctx context.Context, actorID, taskID string, input CreateTaskRelationInput) (TaskRelation, error) {
	if !validUserID(actorID) || !validUserID(taskID) {
		return TaskRelation{}, ErrNotFound
	}
	kind, targetID, problems := normalizeTaskRelationInput(input)
	if err := projectValidationList(problems); err != nil {
		return TaskRelation{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskRelation{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskRelation{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskRelation{}, err
	}
	projectID, err := taskProjectIDTx(ctx, tx, taskID)
	if err != nil {
		return TaskRelation{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, false, true)
	if err != nil {
		return TaskRelation{}, err
	}
	if project.Archived {
		return TaskRelation{}, ErrProjectArchived
	}
	current, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return TaskRelation{}, err
	}
	if !current.CanEdit {
		return TaskRelation{}, ErrForbidden
	}
	if current.ID == targetID {
		return TaskRelation{}, ErrTaskRelationSelf
	}
	target, err := getTaskViewTx(ctx, tx, actor, targetID)
	if err != nil {
		return TaskRelation{}, err
	}
	if target.ProjectID != project.ID {
		return TaskRelation{}, ErrTaskRelationCrossProject
	}
	sourceID, dependencyID := current.ID, target.ID
	if kind == taskRelationRelated {
		currentNumber, _ := strconv.ParseInt(current.ID, 10, 64)
		targetNumber, _ := strconv.ParseInt(target.ID, 10, 64)
		if targetNumber < currentNumber {
			sourceID, dependencyID = target.ID, current.ID
		}
	} else {
		if (current.ParentTask != nil && current.ParentTask.ID == target.ID) || (target.ParentTask != nil && target.ParentTask.ID == current.ID) {
			return TaskRelation{}, ErrTaskRelationParentChild
		}
		var duplicate bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_relations WHERE source_task_id=$1::bigint AND target_task_id=$2::bigint AND kind='blocked_by')`, current.ID, target.ID).Scan(&duplicate); err != nil {
			return TaskRelation{}, err
		}
		if duplicate {
			return TaskRelation{}, ErrTaskRelationDuplicate
		}
		cycle, err := blockedByPathTx(ctx, tx, project.ID, target.ID, current.ID)
		if err != nil {
			return TaskRelation{}, err
		}
		if cycle {
			return TaskRelation{}, ErrTaskRelationCycle
		}
	}
	if kind == taskRelationRelated {
		var duplicate bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_relations WHERE source_task_id=$1::bigint AND target_task_id=$2::bigint AND kind='related')`, sourceID, dependencyID).Scan(&duplicate); err != nil {
			return TaskRelation{}, err
		}
		if duplicate {
			return TaskRelation{}, ErrTaskRelationDuplicate
		}
	}
	var relationID string
	var createdAt time.Time
	if err = tx.QueryRowContext(ctx, `INSERT INTO task_relations(project_id,source_task_id,target_task_id,kind,created_by)
		VALUES($1::bigint,$2::bigint,$3::bigint,$4,$5::bigint) RETURNING id::text,created_at`, project.ID, sourceID, dependencyID, kind, actor.ID).Scan(&relationID, &createdAt); err != nil {
		return TaskRelation{}, err
	}
	currentKind := taskRelationPerspective(kind, current.ID, sourceID)
	otherKind := taskRelationPerspective(kind, target.ID, sourceID)
	if err = insertTaskHistoryTx(ctx, tx, current.ID, actor.ID, "task.relation_created", taskRelationHistoryDetails(relationID, currentKind, target)); err != nil {
		return TaskRelation{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, target.ID, actor.ID, "task.relation_created", taskRelationHistoryDetails(relationID, otherKind, current)); err != nil {
		return TaskRelation{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskRelation{}, err
	}
	creator := TaskUser{ID: actor.ID, Username: actor.Username, DisplayName: actor.DisplayName, Active: true}
	// The prerequisite status is target.Status regardless of which side was
	// supplied in the request: for blocked_by the request target is the
	// prerequisite; related relations have no state hint.
	prerequisiteStatus := target.Status
	if kind == taskRelationRelated {
		prerequisiteStatus = ""
	}
	return TaskRelation{
		ID: relationID, Kind: currentKind, Role: taskRelationRole(currentKind), State: taskRelationState(currentKind, prerequisiteStatus),
		Task: taskRelationTarget(target), CreatedBy: creator, CreatedAt: createdAt.UTC(), CanRemove: current.CanEdit,
	}, nil
}

// DeleteTaskRelation removes a relation visible from the current task. A user
// who can edit either endpoint may remove it from that endpoint's view. No
// task fields, statuses or notifications are changed by removal.
func (s *Postgres) DeleteTaskRelation(ctx context.Context, actorID, taskID, relationID string) error {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(relationID) {
		return ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	projectID, err := taskProjectIDTx(ctx, tx, taskID)
	if err != nil {
		return err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, false, true)
	if err != nil {
		return err
	}
	if project.Archived {
		return ErrProjectArchived
	}
	current, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return err
	}
	if !current.CanEdit {
		return ErrForbidden
	}
	var dbKind, sourceID, targetID string
	err = tx.QueryRowContext(ctx, `SELECT kind,source_task_id::text,target_task_id::text FROM task_relations
		WHERE id=$1::bigint AND project_id=$2::bigint AND (source_task_id=$3::bigint OR target_task_id=$3::bigint) FOR UPDATE`, relationID, project.ID, current.ID).Scan(&dbKind, &sourceID, &targetID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	otherID := targetID
	if otherID == current.ID {
		otherID = sourceID
	}
	other, err := getTaskViewTx(ctx, tx, actor, otherID)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM task_relations WHERE id=$1::bigint AND project_id=$2::bigint`, relationID, project.ID)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return err
	} else if affected != 1 {
		return ErrNotFound
	}
	currentKind := taskRelationPerspective(dbKind, current.ID, sourceID)
	otherKind := taskRelationPerspective(dbKind, other.ID, sourceID)
	if err = insertTaskHistoryTx(ctx, tx, current.ID, actor.ID, "task.relation_removed", taskRelationHistoryDetails(relationID, currentKind, other)); err != nil {
		return err
	}
	if err = insertTaskHistoryTx(ctx, tx, other.ID, actor.ID, "task.relation_removed", taskRelationHistoryDetails(relationID, otherKind, current)); err != nil {
		return err
	}
	return tx.Commit()
}
