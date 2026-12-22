package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxTaskLabelNameLength = 40
	maxProjectLabels       = 100
	maxTaskLabels          = 20
)

type TaskLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ProjectLabel struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	TaskCount int       `json:"task_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ProjectLabelPage struct {
	Items []ProjectLabel `json:"items"`
}

type ProjectLabelInput struct {
	Name string `json:"name"`
}

type ProjectLabelDeleteImpact struct {
	LabelID   string `json:"label_id"`
	Name      string `json:"name"`
	TaskCount int    `json:"task_count"`
}

type ProjectLabelStore interface {
	ListProjectLabels(context.Context, string, string) (ProjectLabelPage, error)
	CreateProjectLabel(context.Context, string, string, ProjectLabelInput) (ProjectLabel, error)
	UpdateProjectLabel(context.Context, string, string, string, ProjectLabelInput) (ProjectLabel, error)
	GetProjectLabelDeleteImpact(context.Context, string, string, string) (ProjectLabelDeleteImpact, error)
	DeleteProjectLabel(context.Context, string, string, string) error
}

func normalizeTaskLabelName(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "标签名称不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxTaskLabelNameLength || len(value) > maxTaskLabelNameLength*4 {
		return "", fmt.Sprintf("标签名称不能超过 %d 个字符。", maxTaskLabelNameLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", "标签名称不能包含控制字符。"
		}
	}
	return value, ""
}

const projectLabelSelect = `SELECT l.id::text,l.project_id::text,l.name,
	(SELECT count(*) FROM task_labels tl WHERE tl.label_id=l.id),l.created_at,l.updated_at
	FROM project_labels l`

func scanProjectLabel(row rowScanner) (ProjectLabel, error) {
	var label ProjectLabel
	err := row.Scan(&label.ID, &label.ProjectID, &label.Name, &label.TaskCount, &label.CreatedAt, &label.UpdatedAt)
	if err != nil {
		return ProjectLabel{}, err
	}
	label.CreatedAt = label.CreatedAt.UTC()
	label.UpdatedAt = label.UpdatedAt.UTC()
	return label, nil
}

func getProjectLabelTx(ctx context.Context, tx *sql.Tx, projectID, labelID string) (ProjectLabel, error) {
	label, err := scanProjectLabel(tx.QueryRowContext(ctx, projectLabelSelect+` WHERE l.project_id=$1::bigint AND l.id=$2::bigint`, projectID, labelID))
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectLabel{}, ErrNotFound
	}
	return label, err
}

func (s *Postgres) ListProjectLabels(ctx context.Context, actorID, projectID string) (ProjectLabelPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectLabelPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectLabelPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectLabelPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectLabelPage{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, false, false); err != nil {
		return ProjectLabelPage{}, err
	}
	rows, err := tx.QueryContext(ctx, projectLabelSelect+` WHERE l.project_id=$1::bigint ORDER BY l.created_at,l.id`, projectID)
	if err != nil {
		return ProjectLabelPage{}, err
	}
	defer rows.Close()
	items := make([]ProjectLabel, 0)
	for rows.Next() {
		label, scanErr := scanProjectLabel(rows)
		if scanErr != nil {
			return ProjectLabelPage{}, scanErr
		}
		items = append(items, label)
	}
	if err = rows.Err(); err != nil {
		return ProjectLabelPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectLabelPage{}, err
	}
	return ProjectLabelPage{Items: items}, nil
}

func (s *Postgres) CreateProjectLabel(ctx context.Context, actorID, projectID string, input ProjectLabelInput) (ProjectLabel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectLabel{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectLabel{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectLabel{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectLabel{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return ProjectLabel{}, err
	}
	if project.Archived {
		return ProjectLabel{}, ErrProjectArchived
	}
	name, message := normalizeTaskLabelName(input.Name)
	if message != "" {
		return ProjectLabel{}, projectValidation("name", message)
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM project_labels WHERE project_id=$1::bigint`, projectID).Scan(&count); err != nil {
		return ProjectLabel{}, err
	}
	if count >= maxProjectLabels {
		return ProjectLabel{}, projectValidation("name", fmt.Sprintf("单个项目最多创建 %d 个标签。", maxProjectLabels))
	}
	var duplicate bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_labels WHERE project_id=$1::bigint AND lower(name)=lower($2))`, projectID, name).Scan(&duplicate); err != nil {
		return ProjectLabel{}, err
	}
	if duplicate {
		return ProjectLabel{}, &ConflictError{Message: "同一项目中已存在同名标签。"}
	}
	label, err := scanProjectLabel(tx.QueryRowContext(ctx, `INSERT INTO project_labels(project_id,name) VALUES($1::bigint,$2)
		RETURNING id::text,project_id::text,name,0,created_at,updated_at`, projectID, name))
	if err != nil {
		return ProjectLabel{}, err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectLabel{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.label_added", map[string]any{"label_id": label.ID, "name": label.Name}); err != nil {
		return ProjectLabel{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectLabel{}, err
	}
	return label, nil
}

func (s *Postgres) UpdateProjectLabel(ctx context.Context, actorID, projectID, labelID string, input ProjectLabelInput) (ProjectLabel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectLabel{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectLabel{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectLabel{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectLabel{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return ProjectLabel{}, err
	}
	if project.Archived {
		return ProjectLabel{}, ErrProjectArchived
	}
	label, err := getProjectLabelTx(ctx, tx, projectID, labelID)
	if err != nil {
		return ProjectLabel{}, err
	}
	name, message := normalizeTaskLabelName(input.Name)
	if message != "" {
		return ProjectLabel{}, projectValidation("name", message)
	}
	if name == label.Name {
		if err = tx.Commit(); err != nil {
			return ProjectLabel{}, err
		}
		return label, nil
	}
	var duplicate bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_labels WHERE project_id=$1::bigint AND lower(name)=lower($2) AND id<>$3::bigint)`, projectID, name, label.ID).Scan(&duplicate); err != nil {
		return ProjectLabel{}, err
	}
	if duplicate {
		return ProjectLabel{}, &ConflictError{Message: "同一项目中已存在同名标签。"}
	}
	oldName := label.Name
	if err = tx.QueryRowContext(ctx, `UPDATE project_labels SET name=$1,updated_at=now() WHERE project_id=$2::bigint AND id=$3::bigint RETURNING updated_at`, name, projectID, label.ID).Scan(&label.UpdatedAt); err != nil {
		return ProjectLabel{}, err
	}
	label.Name = name
	label.UpdatedAt = label.UpdatedAt.UTC()
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectLabel{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.label_updated", map[string]any{
		"label_id": label.ID, "changes": map[string]any{"name": map[string]string{"from": oldName, "to": name}},
	}); err != nil {
		return ProjectLabel{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectLabel{}, err
	}
	return label, nil
}

func (s *Postgres) GetProjectLabelDeleteImpact(ctx context.Context, actorID, projectID, labelID string) (ProjectLabelDeleteImpact, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectLabelDeleteImpact{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectLabelDeleteImpact{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectLabelDeleteImpact{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectLabelDeleteImpact{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, true, false); err != nil {
		return ProjectLabelDeleteImpact{}, err
	}
	label, err := getProjectLabelTx(ctx, tx, projectID, labelID)
	if err != nil {
		return ProjectLabelDeleteImpact{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectLabelDeleteImpact{}, err
	}
	return ProjectLabelDeleteImpact{LabelID: label.ID, Name: label.Name, TaskCount: label.TaskCount}, nil
}

func (s *Postgres) DeleteProjectLabel(ctx context.Context, actorID, projectID, labelID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return err
	}
	if project.Archived {
		return ErrProjectArchived
	}
	label, err := getProjectLabelTx(ctx, tx, projectID, labelID)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO task_history(task_id,actor_id,action,details)
		SELECT affected.task_id,$1::bigint,'task.updated',jsonb_build_object(
			'changes',jsonb_build_object('labels',jsonb_build_object('from',affected.before_labels,'to',COALESCE(affected.after_labels,'[]'::jsonb))),
			'reason','label_deleted')
		FROM (
			SELECT tl.task_id,
				(SELECT jsonb_agg(l.name ORDER BY l.created_at,l.id)
				 FROM task_labels current_tl JOIN project_labels l ON l.id=current_tl.label_id
				 WHERE current_tl.task_id=tl.task_id) AS before_labels,
				(SELECT jsonb_agg(l.name ORDER BY l.created_at,l.id)
				 FROM task_labels remaining_tl JOIN project_labels l ON l.id=remaining_tl.label_id
				 WHERE remaining_tl.task_id=tl.task_id AND remaining_tl.label_id<>$2::bigint) AS after_labels
			FROM task_labels tl WHERE tl.label_id=$2::bigint
		) affected`, actor.ID, label.ID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET version=version+1,updated_at=now()
		WHERE id IN (SELECT task_id FROM task_labels WHERE label_id=$1::bigint)`, label.ID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM project_labels WHERE project_id=$1::bigint AND id=$2::bigint`, projectID, label.ID); err != nil {
		return err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.label_removed", map[string]any{"label_id": label.ID, "name": label.Name, "task_count": affected}); err != nil {
		return err
	}
	return tx.Commit()
}

// OptionalTaskLabels distinguishes an omitted label list from an explicit clear.
// Older clients omit label_ids and keep the task's existing labels.
type OptionalTaskLabels struct {
	Set   bool
	Value []string
}

func (o *OptionalTaskLabels) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		o.Value = nil
		return nil
	}
	return json.Unmarshal(data, &o.Value)
}

func normalizeTaskLabelIDs(raw []string) ([]string, error) {
	result := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		value = strings.TrimSpace(value)
		if !validUserID(value) {
			return nil, projectValidation("label_ids", "标签不存在或不属于当前项目。")
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	if len(result) > maxTaskLabels {
		return nil, projectValidation("label_ids", fmt.Sprintf("单个任务最多选择 %d 个标签。", maxTaskLabels))
	}
	return result, nil
}

func resolveTaskLabelsTx(ctx context.Context, tx *sql.Tx, projectID string, raw []string) ([]TaskLabel, error) {
	ids, err := normalizeTaskLabelIDs(raw)
	if err != nil {
		return nil, err
	}
	labels := make([]TaskLabel, 0, len(ids))
	if len(ids) == 0 {
		return labels, nil
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,name FROM project_labels WHERE project_id=$1::bigint ORDER BY created_at,id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var label TaskLabel
		if err = rows.Scan(&label.ID, &label.Name); err != nil {
			return nil, err
		}
		if _, ok := wanted[label.ID]; ok {
			labels = append(labels, label)
			delete(wanted, label.ID)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(wanted) != 0 {
		return nil, projectValidation("label_ids", "标签不存在或不属于当前项目。")
	}
	return labels, nil
}

func taskLabelHistoryValue(labels []TaskLabel) []string {
	result := make([]string, 0, len(labels))
	for _, label := range labels {
		result = append(result, label.Name)
	}
	return result
}

func sameTaskLabels(current, next []TaskLabel) bool {
	if len(current) != len(next) {
		return false
	}
	for i := range current {
		if current[i].ID != next[i].ID {
			return false
		}
	}
	return true
}

func replaceTaskLabelsTx(ctx context.Context, tx *sql.Tx, taskID string, labels []TaskLabel) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM task_labels WHERE task_id=$1::bigint`, taskID); err != nil {
		return err
	}
	for _, label := range labels {
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_labels(task_id,label_id) VALUES($1::bigint,$2::bigint)`, taskID, label.ID); err != nil {
			return err
		}
	}
	return nil
}
