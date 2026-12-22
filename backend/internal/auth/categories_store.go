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
	maxTaskCategoryNameLength = 40
	maxProjectCategories      = 100
)

var defaultProjectCategoryNames = []string{"功能需求", "缺陷问题", "优化改进", "其他"}

type TaskCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ProjectCategory struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	TaskCount int       `json:"task_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ProjectCategoryPage struct {
	Items []ProjectCategory `json:"items"`
}

type ProjectCategoryInput struct {
	Name string `json:"name"`
}

type ProjectCategoryDeleteImpact struct {
	CategoryID string `json:"category_id"`
	Name       string `json:"name"`
	TaskCount  int    `json:"task_count"`
}

type ProjectCategoryStore interface {
	ListProjectCategories(context.Context, string, string) (ProjectCategoryPage, error)
	CreateProjectCategory(context.Context, string, string, ProjectCategoryInput) (ProjectCategory, error)
	UpdateProjectCategory(context.Context, string, string, string, ProjectCategoryInput) (ProjectCategory, error)
	GetProjectCategoryDeleteImpact(context.Context, string, string, string) (ProjectCategoryDeleteImpact, error)
	DeleteProjectCategory(context.Context, string, string, string) error
}

func normalizeTaskCategoryName(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "分类名称不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxTaskCategoryNameLength || len(value) > maxTaskCategoryNameLength*4 {
		return "", fmt.Sprintf("分类名称不能超过 %d 个字符。", maxTaskCategoryNameLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", "分类名称不能包含控制字符。"
		}
	}
	return value, ""
}

const projectCategorySelect = `SELECT c.id::text,c.project_id::text,c.name,
	(SELECT count(*) FROM tasks t WHERE t.category_id=c.id),c.created_at,c.updated_at
	FROM project_categories c`

func scanProjectCategory(row rowScanner) (ProjectCategory, error) {
	var category ProjectCategory
	err := row.Scan(&category.ID, &category.ProjectID, &category.Name, &category.TaskCount, &category.CreatedAt, &category.UpdatedAt)
	if err != nil {
		return ProjectCategory{}, err
	}
	category.CreatedAt = category.CreatedAt.UTC()
	category.UpdatedAt = category.UpdatedAt.UTC()
	return category, nil
}

func getProjectCategoryTx(ctx context.Context, tx *sql.Tx, projectID, categoryID string) (ProjectCategory, error) {
	category, err := scanProjectCategory(tx.QueryRowContext(ctx, projectCategorySelect+` WHERE c.project_id=$1::bigint AND c.id=$2::bigint`, projectID, categoryID))
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectCategory{}, ErrNotFound
	}
	return category, err
}

func resolveTaskCategoryTx(ctx context.Context, tx *sql.Tx, projectID string, raw *string) (*TaskCategory, error) {
	if raw == nil {
		return nil, nil
	}
	categoryID := strings.TrimSpace(*raw)
	if !validUserID(categoryID) {
		return nil, projectValidation("category_id", "分类不存在或不属于当前项目。")
	}
	var category TaskCategory
	err := tx.QueryRowContext(ctx, `SELECT id::text,name FROM project_categories WHERE project_id=$1::bigint AND id=$2::bigint`, projectID, categoryID).Scan(&category.ID, &category.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, projectValidation("category_id", "分类不存在或不属于当前项目。")
	}
	if err != nil {
		return nil, err
	}
	return &category, nil
}

func categoryHistoryValue(category *TaskCategory) any {
	if category == nil {
		return nil
	}
	return category.Name
}

func (s *Postgres) ListProjectCategories(ctx context.Context, actorID, projectID string) (ProjectCategoryPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectCategoryPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectCategoryPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectCategoryPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectCategoryPage{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, false, false); err != nil {
		return ProjectCategoryPage{}, err
	}
	rows, err := tx.QueryContext(ctx, projectCategorySelect+` WHERE c.project_id=$1::bigint ORDER BY c.created_at,c.id`, projectID)
	if err != nil {
		return ProjectCategoryPage{}, err
	}
	defer rows.Close()
	items := make([]ProjectCategory, 0)
	for rows.Next() {
		category, scanErr := scanProjectCategory(rows)
		if scanErr != nil {
			return ProjectCategoryPage{}, scanErr
		}
		items = append(items, category)
	}
	if err = rows.Err(); err != nil {
		return ProjectCategoryPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectCategoryPage{}, err
	}
	return ProjectCategoryPage{Items: items}, nil
}

func (s *Postgres) CreateProjectCategory(ctx context.Context, actorID, projectID string, input ProjectCategoryInput) (ProjectCategory, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectCategory{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectCategory{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectCategory{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectCategory{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return ProjectCategory{}, err
	}
	if project.Archived {
		return ProjectCategory{}, ErrProjectArchived
	}
	name, message := normalizeTaskCategoryName(input.Name)
	if message != "" {
		return ProjectCategory{}, projectValidation("name", message)
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM project_categories WHERE project_id=$1::bigint`, projectID).Scan(&count); err != nil {
		return ProjectCategory{}, err
	}
	if count >= maxProjectCategories {
		return ProjectCategory{}, projectValidation("name", fmt.Sprintf("单个项目最多创建 %d 个分类。", maxProjectCategories))
	}
	var duplicate bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_categories WHERE project_id=$1::bigint AND lower(name)=lower($2))`, projectID, name).Scan(&duplicate); err != nil {
		return ProjectCategory{}, err
	}
	if duplicate {
		return ProjectCategory{}, &ConflictError{Message: "同一项目中已存在同名分类。"}
	}
	category, err := scanProjectCategory(tx.QueryRowContext(ctx, `INSERT INTO project_categories(project_id,name) VALUES($1::bigint,$2)
		RETURNING id::text,project_id::text,name,0,created_at,updated_at`, projectID, name))
	if err != nil {
		return ProjectCategory{}, err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectCategory{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.category_added", map[string]any{"category_id": category.ID, "name": category.Name}); err != nil {
		return ProjectCategory{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectCategory{}, err
	}
	return category, nil
}

func (s *Postgres) UpdateProjectCategory(ctx context.Context, actorID, projectID, categoryID string, input ProjectCategoryInput) (ProjectCategory, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectCategory{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectCategory{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectCategory{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectCategory{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return ProjectCategory{}, err
	}
	if project.Archived {
		return ProjectCategory{}, ErrProjectArchived
	}
	category, err := getProjectCategoryTx(ctx, tx, projectID, categoryID)
	if err != nil {
		return ProjectCategory{}, err
	}
	name, message := normalizeTaskCategoryName(input.Name)
	if message != "" {
		return ProjectCategory{}, projectValidation("name", message)
	}
	if name == category.Name {
		if err = tx.Commit(); err != nil {
			return ProjectCategory{}, err
		}
		return category, nil
	}
	var duplicate bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_categories WHERE project_id=$1::bigint AND lower(name)=lower($2) AND id<>$3::bigint)`, projectID, name, category.ID).Scan(&duplicate); err != nil {
		return ProjectCategory{}, err
	}
	if duplicate {
		return ProjectCategory{}, &ConflictError{Message: "同一项目中已存在同名分类。"}
	}
	oldName := category.Name
	if err = tx.QueryRowContext(ctx, `UPDATE project_categories SET name=$1,updated_at=now() WHERE project_id=$2::bigint AND id=$3::bigint RETURNING updated_at`, name, projectID, category.ID).Scan(&category.UpdatedAt); err != nil {
		return ProjectCategory{}, err
	}
	category.Name = name
	category.UpdatedAt = category.UpdatedAt.UTC()
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectCategory{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.category_updated", map[string]any{
		"category_id": category.ID, "changes": map[string]any{"name": map[string]string{"from": oldName, "to": name}},
	}); err != nil {
		return ProjectCategory{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectCategory{}, err
	}
	return category, nil
}

func (s *Postgres) GetProjectCategoryDeleteImpact(ctx context.Context, actorID, projectID, categoryID string) (ProjectCategoryDeleteImpact, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectCategoryDeleteImpact{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectCategoryDeleteImpact{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectCategoryDeleteImpact{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectCategoryDeleteImpact{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, true, false); err != nil {
		return ProjectCategoryDeleteImpact{}, err
	}
	category, err := getProjectCategoryTx(ctx, tx, projectID, categoryID)
	if err != nil {
		return ProjectCategoryDeleteImpact{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectCategoryDeleteImpact{}, err
	}
	return ProjectCategoryDeleteImpact{CategoryID: category.ID, Name: category.Name, TaskCount: category.TaskCount}, nil
}

func (s *Postgres) DeleteProjectCategory(ctx context.Context, actorID, projectID, categoryID string) error {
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
	category, err := getProjectCategoryTx(ctx, tx, projectID, categoryID)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO task_history(task_id,actor_id,action,details)
		SELECT t.id,$2::bigint,'task.updated',jsonb_build_object('changes',jsonb_build_object('category',jsonb_build_object('from',$3::text,'to',NULL)),'reason','category_deleted')
		FROM tasks t WHERE t.project_id=$1::bigint AND t.category_id=$4::bigint`, projectID, actor.ID, category.Name, category.ID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET category_id=NULL,version=version+1,updated_at=now() WHERE project_id=$1::bigint AND category_id=$2::bigint`, projectID, category.ID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM project_categories WHERE project_id=$1::bigint AND id=$2::bigint`, projectID, category.ID); err != nil {
		return err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.category_removed", map[string]any{"category_id": category.ID, "name": category.Name, "task_count": affected}); err != nil {
		return err
	}
	return tx.Commit()
}
