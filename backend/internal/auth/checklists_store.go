package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxChecklistTitleLength     = 200
	maxChecklistItemTitleLength = 500
	maxChecklistsPerTask        = 50
	maxChecklistItems           = 200
)

var ErrChecklistConflict = errors.New("checklist was changed concurrently")

type TaskChecklistProgress struct {
	Completed int `json:"completed"`
	Total     int `json:"total"`
	Percent   int `json:"percent"`
}

type TaskChecklistItem struct {
	ID          string    `json:"id"`
	ChecklistID string    `json:"checklist_id"`
	Title       string    `json:"title"`
	Completed   bool      `json:"completed"`
	OperatedBy  TaskUser  `json:"operated_by"`
	OperatedAt  time.Time `json:"operated_at"`
	Position    int       `json:"position"`
	Version     int64     `json:"version"`
	CreatedAt   time.Time `json:"created_at"`
}

type TaskChecklist struct {
	ID        string                `json:"id"`
	TaskID    string                `json:"task_id"`
	Title     string                `json:"title"`
	Position  int                   `json:"position"`
	Version   int64                 `json:"version"`
	Items     []TaskChecklistItem   `json:"items"`
	Progress  TaskChecklistProgress `json:"progress"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
}

type TaskChecklistPage struct {
	Items []TaskChecklist `json:"items"`
}

type CreateChecklistInput struct {
	Title string `json:"title"`
}

type UpdateChecklistInput struct {
	Title   string `json:"title"`
	Version int64  `json:"version"`
}

type CreateChecklistItemInput struct {
	Title string `json:"title"`
	// Version is the checklist version observed by the client.
	Version int64 `json:"version"`
}

// UpdateChecklistItemInput carries only fields being changed. A project member
// may toggle completed, while title changes require the task editing permission.
type UpdateChecklistItemInput struct {
	Title     *string `json:"title"`
	Completed *bool   `json:"completed"`
	Version   int64   `json:"version"`
}

type ReorderChecklistItemsInput struct {
	ItemIDs []string `json:"item_ids"`
	Version int64    `json:"version"`
}

// MoveChecklistInput moves one checklist by one adjacent position. Version is
// the moved checklist's current version; it guards against stale checklists.
type MoveChecklistInput struct {
	Direction string `json:"direction"`
	Version   int64  `json:"version"`
}

type ChecklistStore interface {
	ListTaskChecklists(context.Context, string, string) (TaskChecklistPage, error)
	CreateTaskChecklist(context.Context, string, string, CreateChecklistInput) (TaskChecklist, error)
	UpdateTaskChecklist(context.Context, string, string, string, UpdateChecklistInput) (TaskChecklist, error)
	DeleteTaskChecklist(context.Context, string, string, string, int64) error
	CreateTaskChecklistItem(context.Context, string, string, string, CreateChecklistItemInput) (TaskChecklist, error)
	UpdateTaskChecklistItem(context.Context, string, string, string, string, UpdateChecklistItemInput) (TaskChecklist, error)
	DeleteTaskChecklistItem(context.Context, string, string, string, string, int64) (TaskChecklist, error)
	ReorderTaskChecklistItems(context.Context, string, string, string, ReorderChecklistItemsInput) (TaskChecklist, error)
	MoveTaskChecklist(context.Context, string, string, string, MoveChecklistInput) (TaskChecklistPage, error)
}

func normalizeChecklistTitle(value, label string, maxLength int) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", label + "不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxLength || len(value) > maxLength*4 {
		return "", fmt.Sprintf("%s不能超过 %d 个字符。", label, maxLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", label + "不能包含控制字符。"
		}
	}
	return value, ""
}

func validChecklistVersion(version int64) error {
	if version <= 0 {
		return projectValidation("version", "必须提供有效的清单版本号。")
	}
	return nil
}

func taskChecklistReadOnly(task Task) bool {
	return task.Status == taskStatusCompleted || task.Status == taskStatusCancelled
}

func (s *Postgres) loadTaskChecklistTx(ctx context.Context, tx *sql.Tx, taskID, checklistID string) (TaskChecklist, error) {
	item := TaskChecklist{}
	err := tx.QueryRowContext(ctx, `SELECT id::text,task_id::text,title,position,version,created_at,updated_at
		FROM task_checklists WHERE id=$1::bigint AND task_id=$2::bigint`, checklistID, taskID).Scan(
		&item.ID, &item.TaskID, &item.Title, &item.Position, &item.Version, &item.CreatedAt, &item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskChecklist{}, ErrNotFound
	}
	if err != nil {
		return TaskChecklist{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.Items = make([]TaskChecklistItem, 0)
	rows, err := tx.QueryContext(ctx, `SELECT i.id::text,i.checklist_id::text,i.title,i.completed,i.position,i.version,i.created_at,i.operated_at,
		u.id::text,u.username,u.display_name,u.active
		FROM task_checklist_items i JOIN users u ON u.id=i.last_operator_id
		WHERE i.checklist_id=$1::bigint ORDER BY i.position,i.id`, checklistID)
	if err != nil {
		return TaskChecklist{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var row TaskChecklistItem
		if err = rows.Scan(&row.ID, &row.ChecklistID, &row.Title, &row.Completed, &row.Position, &row.Version, &row.CreatedAt, &row.OperatedAt,
			&row.OperatedBy.ID, &row.OperatedBy.Username, &row.OperatedBy.DisplayName, &row.OperatedBy.Active); err != nil {
			return TaskChecklist{}, err
		}
		row.CreatedAt = row.CreatedAt.UTC()
		row.OperatedAt = row.OperatedAt.UTC()
		item.Items = append(item.Items, row)
		if row.Completed {
			item.Progress.Completed++
		}
	}
	if err = rows.Err(); err != nil {
		return TaskChecklist{}, err
	}
	item.Progress.Total = len(item.Items)
	if item.Progress.Total > 0 {
		item.Progress.Percent = item.Progress.Completed * 100 / item.Progress.Total
	}
	return item, nil
}

func (s *Postgres) loadTaskChecklistPageTx(ctx context.Context, tx *sql.Tx, taskID string) (TaskChecklistPage, error) {
	result := TaskChecklistPage{Items: make([]TaskChecklist, 0)}
	rows, err := tx.QueryContext(ctx, `SELECT id::text FROM task_checklists WHERE task_id=$1::bigint ORDER BY position,created_at,id`, taskID)
	if err != nil {
		return result, err
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}
	for _, id := range ids {
		item, loadErr := s.loadTaskChecklistTx(ctx, tx, taskID, id)
		if loadErr != nil {
			return result, loadErr
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

func (s *Postgres) ListTaskChecklists(ctx context.Context, actorID, taskID string) (TaskChecklistPage, error) {
	result := TaskChecklistPage{Items: make([]TaskChecklist, 0)}
	if !validUserID(actorID) || !validUserID(taskID) {
		return result, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return result, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return result, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return result, err
	}
	if _, err = getTaskViewTx(ctx, tx, actor, taskID); err != nil {
		return result, err
	}
	result, err = s.loadTaskChecklistPageTx(ctx, tx, taskID)
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

func (s *Postgres) lockChecklistForMutationTx(ctx context.Context, tx *sql.Tx, actor projectActor, taskID, checklistID string) (Task, projectMembership, Project, TaskChecklist, error) {
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, membership, project, TaskChecklist{}, err
	}
	if project.Archived {
		return Task{}, membership, project, TaskChecklist{}, ErrProjectArchived
	}
	if taskChecklistReadOnly(task) {
		return Task{}, membership, project, TaskChecklist{}, ErrInvalidTaskTransition
	}
	var lockedID string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM task_checklists WHERE id=$1::bigint AND task_id=$2::bigint FOR UPDATE`, checklistID, task.ID).Scan(&lockedID)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, membership, project, TaskChecklist{}, ErrNotFound
	}
	if err != nil {
		return Task{}, membership, project, TaskChecklist{}, err
	}
	checklist, err := s.loadTaskChecklistTx(ctx, tx, task.ID, checklistID)
	if err != nil {
		return Task{}, membership, project, TaskChecklist{}, err
	}
	return task, membership, project, checklist, nil
}

func (s *Postgres) CreateTaskChecklist(ctx context.Context, actorID, taskID string, input CreateChecklistInput) (TaskChecklist, error) {
	if !validUserID(actorID) || !validUserID(taskID) {
		return TaskChecklist{}, ErrNotFound
	}
	title, message := normalizeChecklistTitle(input.Title, "清单标题", maxChecklistTitleLength)
	if message != "" {
		return TaskChecklist{}, projectValidation("title", message)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskChecklist{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskChecklist{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskChecklist{}, err
	}
	task, _, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return TaskChecklist{}, err
	}
	if project.Archived {
		return TaskChecklist{}, ErrProjectArchived
	}
	if taskChecklistReadOnly(task) {
		return TaskChecklist{}, ErrInvalidTaskTransition
	}
	if !task.CanEdit {
		return TaskChecklist{}, ErrForbidden
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM task_checklists WHERE task_id=$1::bigint`, task.ID).Scan(&count); err != nil {
		return TaskChecklist{}, err
	}
	if count >= maxChecklistsPerTask {
		return TaskChecklist{}, projectValidation("title", fmt.Sprintf("单个任务最多创建 %d 份检查清单。", maxChecklistsPerTask))
	}
	position := 0
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position),-1)+1 FROM task_checklists WHERE task_id=$1::bigint`, task.ID).Scan(&position); err != nil {
		return TaskChecklist{}, err
	}
	var checklistID string
	if err = tx.QueryRowContext(ctx, `INSERT INTO task_checklists(task_id,title,position,created_by) VALUES($1::bigint,$2,$3,$4::bigint) RETURNING id::text`,
		task.ID, title, position, actor.ID).Scan(&checklistID); err != nil {
		return TaskChecklist{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.created", map[string]any{"checklist_id": checklistID, "title": title, "position": position}); err != nil {
		return TaskChecklist{}, err
	}
	created, err := s.loadTaskChecklistTx(ctx, tx, task.ID, checklistID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskChecklist{}, err
	}
	return created, nil
}

func (s *Postgres) UpdateTaskChecklist(ctx context.Context, actorID, taskID, checklistID string, input UpdateChecklistInput) (TaskChecklist, error) {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(checklistID) {
		return TaskChecklist{}, ErrNotFound
	}
	title, message := normalizeChecklistTitle(input.Title, "清单标题", maxChecklistTitleLength)
	if message != "" {
		return TaskChecklist{}, projectValidation("title", message)
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return TaskChecklist{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskChecklist{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskChecklist{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskChecklist{}, err
	}
	task, _, _, checklist, err := s.lockChecklistForMutationTx(ctx, tx, actor, taskID, checklistID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if !task.CanEdit {
		return TaskChecklist{}, ErrForbidden
	}
	if checklist.Version != input.Version {
		return TaskChecklist{}, ErrChecklistConflict
	}
	if title == checklist.Title {
		if err = tx.Commit(); err != nil {
			return TaskChecklist{}, err
		}
		return checklist, nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE task_checklists SET title=$1,version=version+1,updated_at=now() WHERE id=$2::bigint AND task_id=$3::bigint AND version=$4`,
		title, checklist.ID, task.ID, checklist.Version)
	if err != nil {
		return TaskChecklist{}, err
	}
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return TaskChecklist{}, affectedErr
	} else if affected != 1 {
		return TaskChecklist{}, ErrChecklistConflict
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.updated", map[string]any{
		"checklist_id": checklist.ID, "changes": map[string]any{"title": map[string]string{"from": checklist.Title, "to": title}},
	}); err != nil {
		return TaskChecklist{}, err
	}
	updated, err := s.loadTaskChecklistTx(ctx, tx, task.ID, checklist.ID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskChecklist{}, err
	}
	return updated, nil
}

func (s *Postgres) DeleteTaskChecklist(ctx context.Context, actorID, taskID, checklistID string, version int64) error {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(checklistID) {
		return ErrNotFound
	}
	if err := validChecklistVersion(version); err != nil {
		return err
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
	task, _, _, checklist, err := s.lockChecklistForMutationTx(ctx, tx, actor, taskID, checklistID)
	if err != nil {
		return err
	}
	if !task.CanEdit {
		return ErrForbidden
	}
	if checklist.Version != version {
		return ErrChecklistConflict
	}
	deletedItems := make([]map[string]string, 0, len(checklist.Items))
	for _, item := range checklist.Items {
		deletedItems = append(deletedItems, map[string]string{"id": item.ID, "title": item.Title})
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM task_checklists WHERE id=$1::bigint AND task_id=$2::bigint AND version=$3`, checklist.ID, task.ID, version)
	if err != nil {
		return err
	}
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return affectedErr
	} else if affected != 1 {
		return ErrChecklistConflict
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.deleted", map[string]any{
		"checklist_id": checklist.ID, "title": checklist.Title, "item_count": len(checklist.Items), "items": deletedItems,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Postgres) CreateTaskChecklistItem(ctx context.Context, actorID, taskID, checklistID string, input CreateChecklistItemInput) (TaskChecklist, error) {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(checklistID) {
		return TaskChecklist{}, ErrNotFound
	}
	title, message := normalizeChecklistTitle(input.Title, "检查项标题", maxChecklistItemTitleLength)
	if message != "" {
		return TaskChecklist{}, projectValidation("title", message)
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return TaskChecklist{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskChecklist{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskChecklist{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskChecklist{}, err
	}
	task, _, _, checklist, err := s.lockChecklistForMutationTx(ctx, tx, actor, taskID, checklistID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if !task.CanEdit {
		return TaskChecklist{}, ErrForbidden
	}
	if checklist.Version != input.Version {
		return TaskChecklist{}, ErrChecklistConflict
	}
	if len(checklist.Items) >= maxChecklistItems {
		return TaskChecklist{}, projectValidation("title", fmt.Sprintf("每份检查清单最多包含 %d 个检查项。", maxChecklistItems))
	}
	position := 0
	for _, item := range checklist.Items {
		if item.Position >= position {
			position = item.Position + 1
		}
	}
	var itemID string
	if err = tx.QueryRowContext(ctx, `INSERT INTO task_checklist_items(checklist_id,title,position,last_operator_id)
		VALUES($1::bigint,$2,$3,$4::bigint) RETURNING id::text`, checklist.ID, title, position, actor.ID).Scan(&itemID); err != nil {
		return TaskChecklist{}, err
	}
	if err = bumpTaskChecklistTx(ctx, tx, checklist.ID, checklist.Version); err != nil {
		return TaskChecklist{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.item_added", map[string]any{
		"checklist_id": checklist.ID, "checklist_title": checklist.Title, "item_id": itemID, "title": title, "position": position,
	}); err != nil {
		return TaskChecklist{}, err
	}
	updated, err := s.loadTaskChecklistTx(ctx, tx, task.ID, checklist.ID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskChecklist{}, err
	}
	return updated, nil
}

func bumpTaskChecklistTx(ctx context.Context, tx *sql.Tx, checklistID string, currentVersion int64) error {
	result, err := tx.ExecContext(ctx, `UPDATE task_checklists SET version=version+1,updated_at=now() WHERE id=$1::bigint AND version=$2`, checklistID, currentVersion)
	if err != nil {
		return err
	}
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return affectedErr
	} else if affected != 1 {
		return ErrChecklistConflict
	}
	return nil
}

func (s *Postgres) UpdateTaskChecklistItem(ctx context.Context, actorID, taskID, checklistID, itemID string, input UpdateChecklistItemInput) (TaskChecklist, error) {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(checklistID) || !validUserID(itemID) {
		return TaskChecklist{}, ErrNotFound
	}
	if input.Title == nil && input.Completed == nil {
		return TaskChecklist{}, projectValidation("request", "至少需要修改检查项标题或完成状态。")
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return TaskChecklist{}, err
	}
	normalizedTitle := ""
	if input.Title != nil {
		var message string
		normalizedTitle, message = normalizeChecklistTitle(*input.Title, "检查项标题", maxChecklistItemTitleLength)
		if message != "" {
			return TaskChecklist{}, projectValidation("title", message)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskChecklist{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskChecklist{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskChecklist{}, err
	}
	task, _, _, checklist, err := s.lockChecklistForMutationTx(ctx, tx, actor, taskID, checklistID)
	if err != nil {
		return TaskChecklist{}, err
	}
	var current *TaskChecklistItem
	for i := range checklist.Items {
		if checklist.Items[i].ID == itemID {
			current = &checklist.Items[i]
			break
		}
	}
	if current == nil {
		return TaskChecklist{}, ErrNotFound
	}
	titleChanged := input.Title != nil && normalizedTitle != current.Title
	completedChanged := input.Completed != nil && *input.Completed != current.Completed
	if titleChanged && !task.CanEdit {
		return TaskChecklist{}, ErrForbidden
	}
	if checklist.Version != input.Version {
		return TaskChecklist{}, ErrChecklistConflict
	}
	if !titleChanged && !completedChanged {
		if err = tx.Commit(); err != nil {
			return TaskChecklist{}, err
		}
		return checklist, nil
	}
	newTitle := current.Title
	changes := make(map[string]any)
	if titleChanged {
		newTitle = normalizedTitle
		changes["title"] = map[string]string{"from": current.Title, "to": normalizedTitle}
	}
	newCompleted := current.Completed
	if completedChanged {
		newCompleted = *input.Completed
		changes["completed"] = map[string]bool{"from": current.Completed, "to": newCompleted}
	}
	result, err := tx.ExecContext(ctx, `UPDATE task_checklist_items SET title=$1,completed=$2,last_operator_id=$3::bigint,operated_at=now(),version=version+1
		WHERE id=$4::bigint AND checklist_id=$5::bigint`, newTitle, newCompleted, actor.ID, itemID, checklist.ID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return TaskChecklist{}, affectedErr
	} else if affected != 1 {
		return TaskChecklist{}, ErrNotFound
	}
	if err = bumpTaskChecklistTx(ctx, tx, checklist.ID, checklist.Version); err != nil {
		return TaskChecklist{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.item_updated", map[string]any{
		"checklist_id": checklist.ID, "checklist_title": checklist.Title, "item_id": itemID, "title": current.Title, "changes": changes,
	}); err != nil {
		return TaskChecklist{}, err
	}
	updated, err := s.loadTaskChecklistTx(ctx, tx, task.ID, checklist.ID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskChecklist{}, err
	}
	return updated, nil
}

func (s *Postgres) DeleteTaskChecklistItem(ctx context.Context, actorID, taskID, checklistID, itemID string, version int64) (TaskChecklist, error) {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(checklistID) || !validUserID(itemID) {
		return TaskChecklist{}, ErrNotFound
	}
	if err := validChecklistVersion(version); err != nil {
		return TaskChecklist{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskChecklist{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskChecklist{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskChecklist{}, err
	}
	task, _, _, checklist, err := s.lockChecklistForMutationTx(ctx, tx, actor, taskID, checklistID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if !task.CanEdit {
		return TaskChecklist{}, ErrForbidden
	}
	var deletedTitle string
	found := false
	for _, item := range checklist.Items {
		if item.ID == itemID {
			deletedTitle = item.Title
			found = true
			break
		}
	}
	if !found {
		return TaskChecklist{}, ErrNotFound
	}
	if checklist.Version != version {
		return TaskChecklist{}, ErrChecklistConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM task_checklist_items WHERE id=$1::bigint AND checklist_id=$2::bigint`, itemID, checklist.ID); err != nil {
		return TaskChecklist{}, err
	}
	if err = bumpTaskChecklistTx(ctx, tx, checklist.ID, checklist.Version); err != nil {
		return TaskChecklist{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.item_deleted", map[string]any{
		"checklist_id": checklist.ID, "checklist_title": checklist.Title, "item_id": itemID, "title": deletedTitle,
	}); err != nil {
		return TaskChecklist{}, err
	}
	updated, err := s.loadTaskChecklistTx(ctx, tx, task.ID, checklist.ID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskChecklist{}, err
	}
	return updated, nil
}

func (s *Postgres) ReorderTaskChecklistItems(ctx context.Context, actorID, taskID, checklistID string, input ReorderChecklistItemsInput) (TaskChecklist, error) {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(checklistID) {
		return TaskChecklist{}, ErrNotFound
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return TaskChecklist{}, err
	}
	orderedIDs := make([]string, 0, len(input.ItemIDs))
	seen := make(map[string]struct{}, len(input.ItemIDs))
	for _, raw := range input.ItemIDs {
		id := strings.TrimSpace(raw)
		if !validUserID(id) {
			return TaskChecklist{}, projectValidation("item_ids", "检查项排序列表包含无效标识。")
		}
		if _, duplicate := seen[id]; duplicate {
			return TaskChecklist{}, projectValidation("item_ids", "检查项排序列表不能重复包含同一检查项。")
		}
		seen[id] = struct{}{}
		orderedIDs = append(orderedIDs, id)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskChecklist{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskChecklist{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskChecklist{}, err
	}
	task, _, _, checklist, err := s.lockChecklistForMutationTx(ctx, tx, actor, taskID, checklistID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if !task.CanEdit {
		return TaskChecklist{}, ErrForbidden
	}
	if checklist.Version != input.Version {
		return TaskChecklist{}, ErrChecklistConflict
	}
	if len(orderedIDs) != len(checklist.Items) {
		return TaskChecklist{}, projectValidation("item_ids", "排序列表必须恰好包含当前清单的全部检查项。")
	}
	titlesByID := make(map[string]string, len(checklist.Items))
	for _, item := range checklist.Items {
		titlesByID[item.ID] = item.Title
	}
	sameOrder := true
	titles := make([]string, 0, len(orderedIDs))
	for i, id := range orderedIDs {
		title, exists := titlesByID[id]
		if !exists {
			return TaskChecklist{}, projectValidation("item_ids", "排序列表必须恰好包含当前清单的全部检查项。")
		}
		titles = append(titles, title)
		if checklist.Items[i].ID != id {
			sameOrder = false
		}
	}
	if sameOrder {
		if err = tx.Commit(); err != nil {
			return TaskChecklist{}, err
		}
		return checklist, nil
	}
	for position, id := range orderedIDs {
		if _, err = tx.ExecContext(ctx, `UPDATE task_checklist_items SET position=$1 WHERE id=$2::bigint AND checklist_id=$3::bigint`, position, id, checklist.ID); err != nil {
			return TaskChecklist{}, err
		}
	}
	if err = bumpTaskChecklistTx(ctx, tx, checklist.ID, checklist.Version); err != nil {
		return TaskChecklist{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.items_reordered", map[string]any{
		"checklist_id": checklist.ID, "checklist_title": checklist.Title, "item_ids": orderedIDs, "titles": titles,
	}); err != nil {
		return TaskChecklist{}, err
	}
	updated, err := s.loadTaskChecklistTx(ctx, tx, task.ID, checklist.ID)
	if err != nil {
		return TaskChecklist{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskChecklist{}, err
	}
	return updated, nil
}

// MoveTaskChecklist moves a checklist one position up or down. The task row is
// locked for the whole operation, and only persisted positions that actually
// change are written. Every changed checklist receives a new version so stale
// editors cannot overwrite the new order. The returned page is already sorted.
func (s *Postgres) MoveTaskChecklist(ctx context.Context, actorID, taskID, checklistID string, input MoveChecklistInput) (TaskChecklistPage, error) {
	result := TaskChecklistPage{Items: make([]TaskChecklist, 0)}
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(checklistID) {
		return result, ErrNotFound
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return result, err
	}
	direction := strings.ToLower(strings.TrimSpace(input.Direction))
	if direction != "up" && direction != "down" {
		return result, projectValidation("direction", "清单移动方向无效，仅支持 up 或 down。")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return result, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return result, err
	}
	task, _, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return result, err
	}
	if project.Archived {
		return result, ErrProjectArchived
	}
	if taskChecklistReadOnly(task) {
		return result, ErrInvalidTaskTransition
	}
	if !task.CanEdit {
		return result, ErrForbidden
	}
	type orderedChecklist struct {
		id, title string
		position  int
		version   int64
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,title,position,version FROM task_checklists WHERE task_id=$1::bigint ORDER BY position,created_at,id FOR UPDATE`, task.ID)
	if err != nil {
		return result, err
	}
	ordered := make([]orderedChecklist, 0)
	for rows.Next() {
		var row orderedChecklist
		if err = rows.Scan(&row.id, &row.title, &row.position, &row.version); err != nil {
			rows.Close()
			return result, err
		}
		ordered = append(ordered, row)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}
	index := -1
	for i := range ordered {
		if ordered[i].id == checklistID {
			index = i
			break
		}
	}
	if index < 0 {
		return result, ErrNotFound
	}
	if ordered[index].version != input.Version {
		return result, ErrChecklistConflict
	}
	target := index - 1
	if direction == "down" {
		target = index + 1
	}
	if target < 0 || target >= len(ordered) {
		// At either boundary the move is a successful no-op without a version
		// change or a misleading history entry.
		result, err = s.loadTaskChecklistPageTx(ctx, tx, task.ID)
		if err != nil {
			return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, err
		}
		if err = tx.Commit(); err != nil {
			return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, err
		}
		return result, nil
	}
	ordered[index], ordered[target] = ordered[target], ordered[index]
	ids := make([]string, 0, len(ordered))
	titles := make([]string, 0, len(ordered))
	for position := range ordered {
		row := &ordered[position]
		ids = append(ids, row.id)
		titles = append(titles, row.title)
		if row.position == position && row.id != checklistID {
			continue
		}
		update, updateErr := tx.ExecContext(ctx, `UPDATE task_checklists SET position=$1,version=version+1,updated_at=now()
			WHERE id=$2::bigint AND task_id=$3::bigint AND version=$4`, position, row.id, task.ID, row.version)
		if updateErr != nil {
			return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, updateErr
		}
		if affected, affectedErr := update.RowsAffected(); affectedErr != nil {
			return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, affectedErr
		} else if affected != 1 {
			return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, ErrChecklistConflict
		}
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.reordered", map[string]any{
		"checklist_ids": ids, "titles": titles,
		"moved": map[string]any{"checklist_id": checklistID, "title": ordered[target].title, "from_position": index, "to_position": target},
	}); err != nil {
		return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, err
	}
	result, err = s.loadTaskChecklistPageTx(ctx, tx, task.ID)
	if err != nil {
		return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskChecklistPage{Items: make([]TaskChecklist, 0)}, err
	}
	return result, nil
}
