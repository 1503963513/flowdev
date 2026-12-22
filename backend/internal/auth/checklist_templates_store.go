package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxChecklistTemplatesPerScope = 100
	checklistTemplateScopeSystem  = "system"
	checklistTemplateScopeProject = "project"
)

var ErrChecklistTemplateConflict = errors.New("checklist template was changed concurrently")

type ChecklistTemplateItem struct {
	ID         string `json:"id"`
	TemplateID string `json:"template_id"`
	Title      string `json:"title"`
	Position   int    `json:"position"`
}

type ChecklistTemplate struct {
	ID        string                  `json:"id"`
	Scope     string                  `json:"scope"`
	ProjectID *string                 `json:"project_id"`
	Title     string                  `json:"title"`
	Version   int64                   `json:"version"`
	Items     []ChecklistTemplateItem `json:"items"`
	CreatedAt time.Time               `json:"created_at"`
	UpdatedAt time.Time               `json:"updated_at"`
}

type ChecklistTemplatePage struct {
	Items []ChecklistTemplate `json:"items"`
}

type CreateChecklistTemplateInput struct {
	Title string   `json:"title"`
	Items []string `json:"items"`
}

type UpdateChecklistTemplateInput struct {
	Title   string   `json:"title"`
	Items   []string `json:"items"`
	Version int64    `json:"version"`
}

type CreateChecklistTemplateItemInput struct {
	Title   string `json:"title"`
	Version int64  `json:"version"`
}

type UpdateChecklistTemplateItemInput struct {
	Title   string `json:"title"`
	Version int64  `json:"version"`
}

type ReorderChecklistTemplateItemsInput struct {
	ItemIDs []string `json:"item_ids"`
	Version int64    `json:"version"`
}

type CopyChecklistTemplateInput struct {
	TemplateID       string `json:"template_id"`
	SourceTemplateID string `json:"source_template_id"`
	Title            string `json:"title"`
	Version          int64  `json:"version"`
}

type ApplyChecklistTemplateInput struct {
	TemplateID    string `json:"template_id"`
	TemplateScope string `json:"template_scope"`
	Scope         string `json:"scope"`
	Source        string `json:"source"`
	Version       int64  `json:"version"`
}

type ChecklistTemplateStore interface {
	ListSystemChecklistTemplates(context.Context, string) (ChecklistTemplatePage, error)
	GetSystemChecklistTemplate(context.Context, string, string) (ChecklistTemplate, error)
	CreateSystemChecklistTemplate(context.Context, string, CreateChecklistTemplateInput) (ChecklistTemplate, error)
	UpdateSystemChecklistTemplate(context.Context, string, string, UpdateChecklistTemplateInput) (ChecklistTemplate, error)
	DeleteSystemChecklistTemplate(context.Context, string, string, int64) error
	CreateSystemChecklistTemplateItem(context.Context, string, string, CreateChecklistTemplateItemInput) (ChecklistTemplate, error)
	UpdateSystemChecklistTemplateItem(context.Context, string, string, string, UpdateChecklistTemplateItemInput) (ChecklistTemplate, error)
	DeleteSystemChecklistTemplateItem(context.Context, string, string, string, int64) (ChecklistTemplate, error)
	ReorderSystemChecklistTemplateItems(context.Context, string, string, ReorderChecklistTemplateItemsInput) (ChecklistTemplate, error)

	ListProjectChecklistTemplates(context.Context, string, string) (ChecklistTemplatePage, error)
	ListTaskChecklistTemplates(context.Context, string, string) (ChecklistTemplatePage, error)
	GetProjectChecklistTemplate(context.Context, string, string, string) (ChecklistTemplate, error)
	CreateProjectChecklistTemplate(context.Context, string, string, CreateChecklistTemplateInput) (ChecklistTemplate, error)
	UpdateProjectChecklistTemplate(context.Context, string, string, string, UpdateChecklistTemplateInput) (ChecklistTemplate, error)
	DeleteProjectChecklistTemplate(context.Context, string, string, string, int64) error
	CreateProjectChecklistTemplateItem(context.Context, string, string, string, CreateChecklistTemplateItemInput) (ChecklistTemplate, error)
	UpdateProjectChecklistTemplateItem(context.Context, string, string, string, string, UpdateChecklistTemplateItemInput) (ChecklistTemplate, error)
	DeleteProjectChecklistTemplateItem(context.Context, string, string, string, string, int64) (ChecklistTemplate, error)
	ReorderProjectChecklistTemplateItems(context.Context, string, string, string, ReorderChecklistTemplateItemsInput) (ChecklistTemplate, error)
	CopySystemChecklistTemplateToProject(context.Context, string, string, string, CopyChecklistTemplateInput) (ChecklistTemplate, error)
	ApplyChecklistTemplateToTask(context.Context, string, string, ApplyChecklistTemplateInput) (TaskChecklist, error)
}

type builtinChecklistTemplate struct {
	key   string
	title string
	items []string
}

var builtinChecklistTemplates = []builtinChecklistTemplate{
	{key: "development", title: "开发团队", items: []string{"明确需求", "完成开发", "自测通过", "代码审查", "更新相关文档"}},
	{key: "design", title: "设计团队", items: []string{"明确需求", "完成设计", "内部评审", "交付设计资源"}},
	{key: "hr", title: "人事团队", items: []string{"确认需求", "准备材料", "完成办理", "归档记录"}},
	{key: "administration", title: "行政团队", items: []string{"确认事项", "准备资源", "执行事项", "验收并归档"}},
}

func seedChecklistTemplates(ctx context.Context, tx *sql.Tx) error {
	var authorID string
	if err := tx.QueryRowContext(ctx, `SELECT id::text FROM users ORDER BY id LIMIT 1`).Scan(&authorID); err != nil {
		return err
	}
	for _, definition := range builtinChecklistTemplates {
		var templateID string
		err := tx.QueryRowContext(ctx, `INSERT INTO checklist_templates(scope,title,system_key,created_by)
			VALUES('system',$1,$2,$3::bigint)
			ON CONFLICT(system_key) DO NOTHING RETURNING id::text`, definition.title, definition.key, authorID).Scan(&templateID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		for position, title := range definition.items {
			if _, err = tx.ExecContext(ctx, `INSERT INTO checklist_template_items(template_id,title,position) VALUES($1::bigint,$2,$3)`, templateID, title, position); err != nil {
				return err
			}
		}
	}
	return nil
}

func normalizeChecklistTemplateTitle(value, label string) (string, string) {
	return normalizeChecklistTitle(value, label, maxChecklistTitleLength)
}

func normalizeChecklistTemplateItems(raw []string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw) > maxChecklistItems {
		return nil, projectValidation("items", fmt.Sprintf("每个模板最多包含 %d 个检查项。", maxChecklistItems))
	}
	items := make([]string, len(raw))
	for index, value := range raw {
		title, message := normalizeChecklistTitle(value, "检查项标题", maxChecklistItemTitleLength)
		if message != "" {
			return nil, projectValidation("items", fmt.Sprintf("第 %d 个检查项无效：%s", index+1, message))
		}
		items[index] = title
	}
	return items, nil
}

func insertChecklistTemplateItemsTx(ctx context.Context, tx *sql.Tx, templateID string, items []string) error {
	for position, title := range items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO checklist_template_items(template_id,title,position) VALUES($1::bigint,$2,$3)`, templateID, title, position); err != nil {
			return err
		}
	}
	return nil
}

func scanChecklistTemplate(row rowScanner) (ChecklistTemplate, error) {
	var template ChecklistTemplate
	var projectID sql.NullString
	err := row.Scan(&template.ID, &template.Scope, &projectID, &template.Title, &template.Version, &template.CreatedAt, &template.UpdatedAt)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if projectID.Valid {
		value := projectID.String
		template.ProjectID = &value
	}
	template.CreatedAt = template.CreatedAt.UTC()
	template.UpdatedAt = template.UpdatedAt.UTC()
	template.Items = make([]ChecklistTemplateItem, 0)
	return template, nil
}

const checklistTemplateColumns = `t.id::text,t.scope,t.project_id::text,t.title,t.version,t.created_at,t.updated_at`

func (s *Postgres) loadChecklistTemplateTx(ctx context.Context, tx *sql.Tx, templateID string) (ChecklistTemplate, error) {
	template, err := scanChecklistTemplate(tx.QueryRowContext(ctx, `SELECT `+checklistTemplateColumns+` FROM checklist_templates t WHERE t.id=$1::bigint AND t.deleted_at IS NULL`, templateID))
	if errors.Is(err, sql.ErrNoRows) {
		return ChecklistTemplate{}, ErrNotFound
	}
	if err != nil {
		return ChecklistTemplate{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,template_id::text,title,position FROM checklist_template_items WHERE template_id=$1::bigint ORDER BY position,id`, template.ID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ChecklistTemplateItem
		if err = rows.Scan(&item.ID, &item.TemplateID, &item.Title, &item.Position); err != nil {
			return ChecklistTemplate{}, err
		}
		template.Items = append(template.Items, item)
	}
	if err = rows.Err(); err != nil {
		return ChecklistTemplate{}, err
	}
	return template, nil
}

func (s *Postgres) loadChecklistTemplatePageTx(ctx context.Context, tx *sql.Tx, scope, projectID string) (ChecklistTemplatePage, error) {
	result := ChecklistTemplatePage{Items: make([]ChecklistTemplate, 0)}
	query := `SELECT t.id::text FROM checklist_templates t WHERE t.scope=$1 AND t.deleted_at IS NULL`
	args := []any{scope}
	if scope == checklistTemplateScopeProject {
		query += ` AND t.project_id=$2::bigint`
		args = append(args, projectID)
	}
	query += ` ORDER BY t.created_at,t.id`
	rows, err := tx.QueryContext(ctx, query, args...)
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
		template, loadErr := s.loadChecklistTemplateTx(ctx, tx, id)
		if loadErr != nil {
			return result, loadErr
		}
		result.Items = append(result.Items, template)
	}
	return result, nil
}

func (s *Postgres) lockChecklistTemplateTx(ctx context.Context, tx *sql.Tx, scope, projectID, templateID, lockClause string) (ChecklistTemplate, error) {
	query := `SELECT ` + checklistTemplateColumns + ` FROM checklist_templates t WHERE t.id=$1::bigint AND t.scope=$2 AND t.deleted_at IS NULL`
	args := []any{templateID, scope}
	if scope == checklistTemplateScopeProject {
		query += ` AND t.project_id=$3::bigint`
		args = append(args, projectID)
	}
	query += " " + lockClause
	template, err := scanChecklistTemplate(tx.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return ChecklistTemplate{}, ErrNotFound
	}
	if err != nil {
		return ChecklistTemplate{}, err
	}
	template, err = s.loadChecklistTemplateTx(ctx, tx, template.ID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	return template, nil
}

func (s *Postgres) createChecklistTemplateTx(ctx context.Context, tx *sql.Tx, actor projectActor, scope, projectID, title string) (ChecklistTemplate, error) {
	var count int
	var err error
	if scope == checklistTemplateScopeProject {
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM checklist_templates WHERE scope='project' AND project_id=$1::bigint AND deleted_at IS NULL`, projectID).Scan(&count)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM checklist_templates WHERE scope='system' AND deleted_at IS NULL`).Scan(&count)
	}
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if count >= maxChecklistTemplatesPerScope {
		return ChecklistTemplate{}, projectValidation("title", fmt.Sprintf("最多保存 %d 个检查清单模板。", maxChecklistTemplatesPerScope))
	}
	var id string
	if scope == checklistTemplateScopeProject {
		err = tx.QueryRowContext(ctx, `INSERT INTO checklist_templates(scope,project_id,title,created_by) VALUES('project',$1::bigint,$2,$3::bigint) RETURNING id::text`, projectID, title, actor.ID).Scan(&id)
	} else {
		err = tx.QueryRowContext(ctx, `INSERT INTO checklist_templates(scope,title,created_by) VALUES('system',$1,$2::bigint) RETURNING id::text`, title, actor.ID).Scan(&id)
	}
	if err != nil {
		return ChecklistTemplate{}, err
	}
	return s.loadChecklistTemplateTx(ctx, tx, id)
}

func (s *Postgres) ListSystemChecklistTemplates(ctx context.Context, actorID string) (ChecklistTemplatePage, error) {
	result := ChecklistTemplatePage{Items: make([]ChecklistTemplate, 0)}
	if !validUserID(actorID) {
		return result, ErrForbidden
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return result, err
	}
	if _, err = requireProjectActorTx(ctx, tx, actorID); err != nil {
		return result, err
	}
	result, err = s.loadChecklistTemplatePageTx(ctx, tx, checklistTemplateScopeSystem, "")
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplatePage{Items: make([]ChecklistTemplate, 0)}, err
	}
	return result, nil
}

func (s *Postgres) GetSystemChecklistTemplate(ctx context.Context, actorID, templateID string) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ChecklistTemplate{}, err
	}
	if _, err = requireProjectActorTx(ctx, tx, actorID); err != nil {
		return ChecklistTemplate{}, err
	}
	template, err := s.loadChecklistTemplateTx(ctx, tx, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if template.Scope != checklistTemplateScopeSystem {
		return ChecklistTemplate{}, ErrNotFound
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return template, nil
}

func (s *Postgres) CreateSystemChecklistTemplate(ctx context.Context, actorID string, input CreateChecklistTemplateInput) (ChecklistTemplate, error) {
	title, message := normalizeChecklistTemplateTitle(input.Title, "模板名称")
	if message != "" {
		return ChecklistTemplate{}, projectValidation("title", message)
	}
	items, err := normalizeChecklistTemplateItems(input.Items)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if !validUserID(actorID) {
		return ChecklistTemplate{}, ErrForbidden
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ChecklistTemplate{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if !actor.SystemAdmin {
		return ChecklistTemplate{}, ErrForbidden
	}
	created, err := s.createChecklistTemplateTx(ctx, tx, actor, checklistTemplateScopeSystem, "", title)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if items != nil {
		if err = insertChecklistTemplateItemsTx(ctx, tx, created.ID, items); err != nil {
			return ChecklistTemplate{}, err
		}
		created, err = s.loadChecklistTemplateTx(ctx, tx, created.ID)
		if err != nil {
			return ChecklistTemplate{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return created, nil
}

func (s *Postgres) updateChecklistTemplateTx(ctx context.Context, tx *sql.Tx, template ChecklistTemplate, title string, items []string, replaceItems bool) (ChecklistTemplate, error) {
	titleChanged := title != template.Title
	itemsChanged := false
	if replaceItems {
		itemsChanged = len(items) != len(template.Items)
		if !itemsChanged {
			for index, item := range template.Items {
				if item.Title != items[index] {
					itemsChanged = true
					break
				}
			}
		}
	}
	if !titleChanged && !itemsChanged {
		return template, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_templates SET title=$1,version=version+1,updated_at=now() WHERE id=$2::bigint`, title, template.ID); err != nil {
		return ChecklistTemplate{}, err
	}
	if itemsChanged {
		if _, err := tx.ExecContext(ctx, `DELETE FROM checklist_template_items WHERE template_id=$1::bigint`, template.ID); err != nil {
			return ChecklistTemplate{}, err
		}
		if err := insertChecklistTemplateItemsTx(ctx, tx, template.ID, items); err != nil {
			return ChecklistTemplate{}, err
		}
	}
	return s.loadChecklistTemplateTx(ctx, tx, template.ID)
}

func (s *Postgres) UpdateSystemChecklistTemplate(ctx context.Context, actorID, templateID string, input UpdateChecklistTemplateInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	title, message := normalizeChecklistTemplateTitle(input.Title, "模板名称")
	if message != "" {
		return ChecklistTemplate{}, projectValidation("title", message)
	}
	items, err := normalizeChecklistTemplateItems(input.Items)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return ChecklistTemplate{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ChecklistTemplate{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if !actor.SystemAdmin {
		return ChecklistTemplate{}, ErrForbidden
	}
	template, err := s.lockChecklistTemplateTx(ctx, tx, checklistTemplateScopeSystem, "", templateID, "FOR UPDATE")
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if template.Version != input.Version {
		return ChecklistTemplate{}, ErrChecklistTemplateConflict
	}
	updated, err := s.updateChecklistTemplateTx(ctx, tx, template, title, items, input.Items != nil)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) deleteChecklistTemplateTx(ctx context.Context, tx *sql.Tx, template ChecklistTemplate, version int64) error {
	if template.Version != version {
		return ErrChecklistTemplateConflict
	}
	result, err := tx.ExecContext(ctx, `UPDATE checklist_templates SET deleted_at=now(),updated_at=now(),version=version+1 WHERE id=$1::bigint AND version=$2 AND deleted_at IS NULL`, template.ID, version)
	if err != nil {
		return err
	}
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return affectedErr
	} else if affected != 1 {
		return ErrChecklistTemplateConflict
	}
	return nil
}

func (s *Postgres) DeleteSystemChecklistTemplate(ctx context.Context, actorID, templateID string, version int64) error {
	if !validUserID(actorID) || !validUserID(templateID) {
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
	if !actor.SystemAdmin {
		return ErrForbidden
	}
	template, err := s.lockChecklistTemplateTx(ctx, tx, checklistTemplateScopeSystem, "", templateID, "FOR UPDATE")
	if err != nil {
		return err
	}
	if err = s.deleteChecklistTemplateTx(ctx, tx, template, version); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Postgres) addChecklistTemplateItemTx(ctx context.Context, tx *sql.Tx, template ChecklistTemplate, input CreateChecklistTemplateItemInput) (ChecklistTemplate, error) {
	if err := validChecklistVersion(input.Version); err != nil {
		return ChecklistTemplate{}, err
	}
	if template.Version != input.Version {
		return ChecklistTemplate{}, ErrChecklistTemplateConflict
	}
	title, message := normalizeChecklistTitle(input.Title, "检查项标题", maxChecklistItemTitleLength)
	if message != "" {
		return ChecklistTemplate{}, projectValidation("title", message)
	}
	if len(template.Items) >= maxChecklistItems {
		return ChecklistTemplate{}, projectValidation("title", fmt.Sprintf("每个模板最多包含 %d 个检查项。", maxChecklistItems))
	}
	position := 0
	for _, item := range template.Items {
		if item.Position >= position {
			position = item.Position + 1
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO checklist_template_items(template_id,title,position) VALUES($1::bigint,$2,$3)`, template.ID, title, position); err != nil {
		return ChecklistTemplate{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_templates SET version=version+1,updated_at=now() WHERE id=$1::bigint`, template.ID); err != nil {
		return ChecklistTemplate{}, err
	}
	return s.loadChecklistTemplateTx(ctx, tx, template.ID)
}

func (s *Postgres) updateChecklistTemplateItemTx(ctx context.Context, tx *sql.Tx, template ChecklistTemplate, itemID string, input UpdateChecklistTemplateItemInput) (ChecklistTemplate, error) {
	if err := validChecklistVersion(input.Version); err != nil {
		return ChecklistTemplate{}, err
	}
	if template.Version != input.Version {
		return ChecklistTemplate{}, ErrChecklistTemplateConflict
	}
	title, message := normalizeChecklistTitle(input.Title, "检查项标题", maxChecklistItemTitleLength)
	if message != "" {
		return ChecklistTemplate{}, projectValidation("title", message)
	}
	var currentTitle string
	if err := tx.QueryRowContext(ctx, `SELECT title FROM checklist_template_items WHERE id=$1::bigint AND template_id=$2::bigint`, itemID, template.ID).Scan(&currentTitle); errors.Is(err, sql.ErrNoRows) {
		return ChecklistTemplate{}, ErrNotFound
	} else if err != nil {
		return ChecklistTemplate{}, err
	}
	if currentTitle == title {
		return template, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_template_items SET title=$1 WHERE id=$2::bigint AND template_id=$3::bigint`, title, itemID, template.ID); err != nil {
		return ChecklistTemplate{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_templates SET version=version+1,updated_at=now() WHERE id=$1::bigint`, template.ID); err != nil {
		return ChecklistTemplate{}, err
	}
	return s.loadChecklistTemplateTx(ctx, tx, template.ID)
}

func (s *Postgres) deleteChecklistTemplateItemTx(ctx context.Context, tx *sql.Tx, template ChecklistTemplate, itemID string, version int64) (ChecklistTemplate, error) {
	if err := validChecklistVersion(version); err != nil {
		return ChecklistTemplate{}, err
	}
	if template.Version != version {
		return ChecklistTemplate{}, ErrChecklistTemplateConflict
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM checklist_template_items WHERE id=$1::bigint AND template_id=$2::bigint`, itemID, template.ID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if affected != 1 {
		return ChecklistTemplate{}, ErrNotFound
	}
	if _, err = tx.ExecContext(ctx, `WITH ordered AS (
		SELECT id,row_number() OVER (ORDER BY position,id)-1 AS position FROM checklist_template_items WHERE template_id=$1::bigint
	) UPDATE checklist_template_items i SET position=o.position FROM ordered o WHERE i.id=o.id AND i.position<>o.position`, template.ID); err != nil {
		return ChecklistTemplate{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE checklist_templates SET version=version+1,updated_at=now() WHERE id=$1::bigint`, template.ID); err != nil {
		return ChecklistTemplate{}, err
	}
	return s.loadChecklistTemplateTx(ctx, tx, template.ID)
}

func (s *Postgres) reorderChecklistTemplateItemsTx(ctx context.Context, tx *sql.Tx, template ChecklistTemplate, input ReorderChecklistTemplateItemsInput) (ChecklistTemplate, error) {
	if err := validChecklistVersion(input.Version); err != nil {
		return ChecklistTemplate{}, err
	}
	if template.Version != input.Version {
		return ChecklistTemplate{}, ErrChecklistTemplateConflict
	}
	if len(input.ItemIDs) != len(template.Items) {
		return ChecklistTemplate{}, projectValidation("item_ids", "检查项顺序与当前模板不一致，请刷新后重试。")
	}
	current := make(map[string]struct{}, len(template.Items))
	same := true
	for index, item := range template.Items {
		current[item.ID] = struct{}{}
		if input.ItemIDs[index] != item.ID {
			same = false
		}
	}
	seen := make(map[string]struct{}, len(input.ItemIDs))
	for _, raw := range input.ItemIDs {
		id := strings.TrimSpace(raw)
		if _, ok := current[id]; !ok {
			return ChecklistTemplate{}, projectValidation("item_ids", "检查项顺序与当前模板不一致，请刷新后重试。")
		}
		if _, duplicate := seen[id]; duplicate {
			return ChecklistTemplate{}, projectValidation("item_ids", "检查项顺序中包含重复项，请刷新后重试。")
		}
		seen[id] = struct{}{}
	}
	if same {
		return template, nil
	}
	for position, raw := range input.ItemIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE checklist_template_items SET position=$1 WHERE id=$2::bigint AND template_id=$3::bigint`, position, strings.TrimSpace(raw), template.ID); err != nil {
			return ChecklistTemplate{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE checklist_templates SET version=version+1,updated_at=now() WHERE id=$1::bigint`, template.ID); err != nil {
		return ChecklistTemplate{}, err
	}
	return s.loadChecklistTemplateTx(ctx, tx, template.ID)
}

func (s *Postgres) ListProjectChecklistTemplates(ctx context.Context, actorID, projectID string) (ChecklistTemplatePage, error) {
	result := ChecklistTemplatePage{Items: make([]ChecklistTemplate, 0)}
	if !validUserID(actorID) || !validUserID(projectID) {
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
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, false, false); err != nil {
		return result, err
	}
	result, err = s.loadChecklistTemplatePageTx(ctx, tx, checklistTemplateScopeProject, projectID)
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplatePage{Items: make([]ChecklistTemplate, 0)}, err
	}
	return result, nil
}

func (s *Postgres) GetProjectChecklistTemplate(ctx context.Context, actorID, projectID, templateID string) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ChecklistTemplate{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ChecklistTemplate{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, false, false); err != nil {
		return ChecklistTemplate{}, err
	}
	template, err := s.loadChecklistTemplateTx(ctx, tx, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if template.Scope != checklistTemplateScopeProject || template.ProjectID == nil || *template.ProjectID != projectID {
		return ChecklistTemplate{}, ErrNotFound
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return template, nil
}

func (s *Postgres) ListTaskChecklistTemplates(ctx context.Context, actorID, taskID string) (ChecklistTemplatePage, error) {
	result := ChecklistTemplatePage{Items: make([]ChecklistTemplate, 0)}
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
	task, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return result, err
	}
	projectTemplates, err := s.loadChecklistTemplatePageTx(ctx, tx, checklistTemplateScopeProject, task.ProjectID)
	if err != nil {
		return result, err
	}
	systemTemplates, err := s.loadChecklistTemplatePageTx(ctx, tx, checklistTemplateScopeSystem, "")
	if err != nil {
		return result, err
	}
	result.Items = append(result.Items, projectTemplates.Items...)
	result.Items = append(result.Items, systemTemplates.Items...)
	if err = tx.Commit(); err != nil {
		return ChecklistTemplatePage{Items: make([]ChecklistTemplate, 0)}, err
	}
	return result, nil
}
func (s *Postgres) openSystemTemplateMutation(ctx context.Context, actorID, templateID string) (projectActor, ChecklistTemplate, *sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return projectActor{}, ChecklistTemplate{}, nil, err
	}
	fail := func(err error) (projectActor, ChecklistTemplate, *sql.Tx, error) {
		_ = tx.Rollback()
		return projectActor{}, ChecklistTemplate{}, nil, err
	}
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return fail(err)
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return fail(err)
	}
	if !actor.SystemAdmin {
		return fail(ErrForbidden)
	}
	template, err := s.lockChecklistTemplateTx(ctx, tx, checklistTemplateScopeSystem, "", templateID, "FOR UPDATE")
	if err != nil {
		return fail(err)
	}
	return actor, template, tx, nil
}

func (s *Postgres) CreateSystemChecklistTemplateItem(ctx context.Context, actorID, templateID string, input CreateChecklistTemplateItemInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	_, template, tx, err := s.openSystemTemplateMutation(ctx, actorID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.addChecklistTemplateItemTx(ctx, tx, template, input)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) UpdateSystemChecklistTemplateItem(ctx context.Context, actorID, templateID, itemID string, input UpdateChecklistTemplateItemInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(templateID) || !validUserID(itemID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	_, template, tx, err := s.openSystemTemplateMutation(ctx, actorID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.updateChecklistTemplateItemTx(ctx, tx, template, itemID, input)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) DeleteSystemChecklistTemplateItem(ctx context.Context, actorID, templateID, itemID string, version int64) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(templateID) || !validUserID(itemID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	if err := validChecklistVersion(version); err != nil {
		return ChecklistTemplate{}, err
	}
	_, template, tx, err := s.openSystemTemplateMutation(ctx, actorID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.deleteChecklistTemplateItemTx(ctx, tx, template, itemID, version)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) ReorderSystemChecklistTemplateItems(ctx context.Context, actorID, templateID string, input ReorderChecklistTemplateItemsInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	_, template, tx, err := s.openSystemTemplateMutation(ctx, actorID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.reorderChecklistTemplateItemsTx(ctx, tx, template, input)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) openProjectTemplateScope(ctx context.Context, actorID, projectID string) (projectActor, Project, *sql.Tx, error) {
	if !validUserID(actorID) || !validUserID(projectID) {
		return projectActor{}, Project{}, nil, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return projectActor{}, Project{}, nil, err
	}
	fail := func(err error) (projectActor, Project, *sql.Tx, error) {
		_ = tx.Rollback()
		return projectActor{}, Project{}, nil, err
	}
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return fail(err)
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return fail(err)
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return fail(err)
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return fail(err)
	}
	if project.Archived {
		return fail(ErrProjectArchived)
	}
	return actor, project, tx, nil
}

func (s *Postgres) openProjectTemplateMutation(ctx context.Context, actorID, projectID, templateID string) (projectActor, ChecklistTemplate, *sql.Tx, error) {
	actor, _, tx, err := s.openProjectTemplateScope(ctx, actorID, projectID)
	if err != nil {
		return projectActor{}, ChecklistTemplate{}, nil, err
	}
	template, err := s.lockChecklistTemplateTx(ctx, tx, checklistTemplateScopeProject, projectID, templateID, "FOR UPDATE")
	if err != nil {
		_ = tx.Rollback()
		return projectActor{}, ChecklistTemplate{}, nil, err
	}
	return actor, template, tx, nil
}

func (s *Postgres) CreateProjectChecklistTemplate(ctx context.Context, actorID, projectID string, input CreateChecklistTemplateInput) (ChecklistTemplate, error) {
	title, message := normalizeChecklistTemplateTitle(input.Title, "模板名称")
	if message != "" {
		return ChecklistTemplate{}, projectValidation("title", message)
	}
	items, err := normalizeChecklistTemplateItems(input.Items)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	actor, _, tx, err := s.openProjectTemplateScope(ctx, actorID, projectID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	created, err := s.createChecklistTemplateTx(ctx, tx, actor, checklistTemplateScopeProject, projectID, title)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if items != nil {
		if err = insertChecklistTemplateItemsTx(ctx, tx, created.ID, items); err != nil {
			return ChecklistTemplate{}, err
		}
		created, err = s.loadChecklistTemplateTx(ctx, tx, created.ID)
		if err != nil {
			return ChecklistTemplate{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return created, nil
}

func (s *Postgres) UpdateProjectChecklistTemplate(ctx context.Context, actorID, projectID, templateID string, input UpdateChecklistTemplateInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	title, message := normalizeChecklistTemplateTitle(input.Title, "模板名称")
	if message != "" {
		return ChecklistTemplate{}, projectValidation("title", message)
	}
	items, err := normalizeChecklistTemplateItems(input.Items)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return ChecklistTemplate{}, err
	}
	_, template, tx, err := s.openProjectTemplateMutation(ctx, actorID, projectID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	if template.Version != input.Version {
		return ChecklistTemplate{}, ErrChecklistTemplateConflict
	}
	updated, err := s.updateChecklistTemplateTx(ctx, tx, template, title, items, input.Items != nil)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) DeleteProjectChecklistTemplate(ctx context.Context, actorID, projectID, templateID string, version int64) error {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(templateID) {
		return ErrNotFound
	}
	if err := validChecklistVersion(version); err != nil {
		return err
	}
	_, template, tx, err := s.openProjectTemplateMutation(ctx, actorID, projectID, templateID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.deleteChecklistTemplateTx(ctx, tx, template, version); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Postgres) CreateProjectChecklistTemplateItem(ctx context.Context, actorID, projectID, templateID string, input CreateChecklistTemplateItemInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	_, template, tx, err := s.openProjectTemplateMutation(ctx, actorID, projectID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.addChecklistTemplateItemTx(ctx, tx, template, input)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) UpdateProjectChecklistTemplateItem(ctx context.Context, actorID, projectID, templateID, itemID string, input UpdateChecklistTemplateItemInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(templateID) || !validUserID(itemID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	_, template, tx, err := s.openProjectTemplateMutation(ctx, actorID, projectID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.updateChecklistTemplateItemTx(ctx, tx, template, itemID, input)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) DeleteProjectChecklistTemplateItem(ctx context.Context, actorID, projectID, templateID, itemID string, version int64) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(templateID) || !validUserID(itemID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	if err := validChecklistVersion(version); err != nil {
		return ChecklistTemplate{}, err
	}
	_, template, tx, err := s.openProjectTemplateMutation(ctx, actorID, projectID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.deleteChecklistTemplateItemTx(ctx, tx, template, itemID, version)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) ReorderProjectChecklistTemplateItems(ctx context.Context, actorID, projectID, templateID string, input ReorderChecklistTemplateItemsInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(templateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	_, template, tx, err := s.openProjectTemplateMutation(ctx, actorID, projectID, templateID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	updated, err := s.reorderChecklistTemplateItemsTx(ctx, tx, template, input)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return updated, nil
}

func (s *Postgres) CopySystemChecklistTemplateToProject(ctx context.Context, actorID, projectID, sourceTemplateID string, input CopyChecklistTemplateInput) (ChecklistTemplate, error) {
	if !validUserID(actorID) || !validUserID(projectID) || !validUserID(sourceTemplateID) {
		return ChecklistTemplate{}, ErrNotFound
	}
	titleOverride := strings.TrimSpace(input.Title)
	if titleOverride != "" {
		var message string
		titleOverride, message = normalizeChecklistTemplateTitle(titleOverride, "模板名称")
		if message != "" {
			return ChecklistTemplate{}, projectValidation("title", message)
		}
	}
	if err := validChecklistVersion(input.Version); err != nil {
		return ChecklistTemplate{}, err
	}
	actor, _, tx, err := s.openProjectTemplateScope(ctx, actorID, projectID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	defer tx.Rollback()
	source, err := s.lockChecklistTemplateTx(ctx, tx, checklistTemplateScopeSystem, "", sourceTemplateID, "FOR SHARE")
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if source.Version != input.Version {
		return ChecklistTemplate{}, ErrChecklistTemplateConflict
	}
	title := source.Title
	if titleOverride != "" {
		title = titleOverride
	}
	created, err := s.createChecklistTemplateTx(ctx, tx, actor, checklistTemplateScopeProject, projectID, title)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	for _, item := range source.Items {
		if _, err = tx.ExecContext(ctx, `INSERT INTO checklist_template_items(template_id,title,position) VALUES($1::bigint,$2,$3)`, created.ID, item.Title, item.Position); err != nil {
			return ChecklistTemplate{}, err
		}
	}
	created, err = s.loadChecklistTemplateTx(ctx, tx, created.ID)
	if err != nil {
		return ChecklistTemplate{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChecklistTemplate{}, err
	}
	return created, nil
}

func (s *Postgres) ApplyChecklistTemplateToTask(ctx context.Context, actorID, taskID string, input ApplyChecklistTemplateInput) (TaskChecklist, error) {
	if !validUserID(actorID) || !validUserID(taskID) {
		return TaskChecklist{}, ErrNotFound
	}
	scope := strings.ToLower(strings.TrimSpace(input.TemplateScope))
	if scope == "" {
		scope = strings.ToLower(strings.TrimSpace(input.Scope))
	}
	if scope == "" {
		scope = strings.ToLower(strings.TrimSpace(input.Source))
	}
	if scope != checklistTemplateScopeSystem && scope != checklistTemplateScopeProject {
		return TaskChecklist{}, projectValidation("template_scope", "模板来源无效，仅支持 system 或 project。")
	}
	templateID := strings.TrimSpace(input.TemplateID)
	if !validUserID(templateID) {
		return TaskChecklist{}, projectValidation("template_id", "请选择有效的检查清单模板。")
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
	projectScopeID := ""
	if scope == checklistTemplateScopeProject {
		projectScopeID = task.ProjectID
	}
	template, err := s.lockChecklistTemplateTx(ctx, tx, scope, projectScopeID, templateID, "FOR SHARE")
	if err != nil {
		return TaskChecklist{}, err
	}
	if template.Version != input.Version {
		return TaskChecklist{}, ErrChecklistTemplateConflict
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM task_checklists WHERE task_id=$1::bigint`, task.ID).Scan(&count); err != nil {
		return TaskChecklist{}, err
	}
	if count >= maxChecklistsPerTask {
		return TaskChecklist{}, projectValidation("template_id", fmt.Sprintf("单个任务最多创建 %d 份检查清单。", maxChecklistsPerTask))
	}
	if len(template.Items) > maxChecklistItems {
		return TaskChecklist{}, projectValidation("template_id", fmt.Sprintf("每份检查清单最多包含 %d 个检查项。", maxChecklistItems))
	}
	position := 0
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position),-1)+1 FROM task_checklists WHERE task_id=$1::bigint`, task.ID).Scan(&position); err != nil {
		return TaskChecklist{}, err
	}
	var checklistID string
	if err = tx.QueryRowContext(ctx, `INSERT INTO task_checklists(task_id,title,position,created_by) VALUES($1::bigint,$2,$3,$4::bigint) RETURNING id::text`, task.ID, template.Title, position, actor.ID).Scan(&checklistID); err != nil {
		return TaskChecklist{}, err
	}
	for _, item := range template.Items {
		if _, err = tx.ExecContext(ctx, `INSERT INTO task_checklist_items(checklist_id,title,position,last_operator_id) VALUES($1::bigint,$2,$3,$4::bigint)`, checklistID, item.Title, item.Position, actor.ID); err != nil {
			return TaskChecklist{}, err
		}
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "checklist.created", map[string]any{
		"checklist_id": checklistID, "title": template.Title, "position": position,
		"template_id": template.ID, "template_scope": template.Scope, "template_title": template.Title, "item_count": len(template.Items),
	}); err != nil {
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
