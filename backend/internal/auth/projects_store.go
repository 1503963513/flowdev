package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrLastProjectAdmin = errors.New("at least one active project administrator is required")
var ErrProjectArchived = errors.New("project is archived")

const (
	projectRoleMember                 = "member"
	projectRoleAdmin                  = "project_admin"
	projectMutationLockKey      int64 = 781032146
	maxProjectNameLength              = 120
	maxProjectDescriptionLength       = 5000
	maxRepositoryNameLength           = 100
	maxRepositoryURLLength            = 2048
	maxProjectMembers                 = 5000
	maxProjectRepositories            = 100
)

type Project struct {
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	Description         string    `json:"description"`
	Archived            bool      `json:"archived"`
	IsProjectAdmin      bool      `json:"is_project_admin"`
	CanManage           bool      `json:"can_manage"`
	MemberCount         int       `json:"member_count"`
	RepositoryCount     int       `json:"repository_count"`
	UnfinishedTaskCount int       `json:"unfinished_task_count"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type ProjectRepository struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ProjectRepositoryInput struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type UpdateRepositoryInput struct {
	Name *string `json:"name"`
	URL  *string `json:"url"`
}

type ProjectMember struct {
	UserID        string    `json:"user_id"`
	Username      string    `json:"username"`
	DisplayName   string    `json:"display_name"`
	AccountActive bool      `json:"account_active"`
	SystemAdmin   bool      `json:"is_system_admin"`
	ProjectRole   string    `json:"project_role"`
	Active        bool      `json:"active"`
	JoinedAt      time.Time `json:"joined_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type ProjectDetail struct {
	Project      Project             `json:"project"`
	Members      []ProjectMember     `json:"members"`
	Repositories []ProjectRepository `json:"repositories"`
}

type CreateProjectInput struct {
	Name         string                   `json:"name"`
	Description  string                   `json:"description"`
	AdminIDs     []string                 `json:"admin_ids"`
	MemberIDs    []string                 `json:"member_ids"`
	Repositories []ProjectRepositoryInput `json:"repositories,omitempty"`
}

type UpdateProjectInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

type AddProjectMemberInput struct {
	UserID      string `json:"user_id"`
	ProjectRole string `json:"project_role"`
}

type UpdateProjectMemberInput struct {
	ProjectRole string `json:"project_role"`
}

type ProjectFilter struct {
	Query    string
	Page     int
	PageSize int
}

type ProjectPage struct {
	Items    []Project `json:"items"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}

type ProjectMemberCandidate struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	SystemAdmin bool   `json:"is_system_admin"`
	Active      bool   `json:"active"`
}

type ProjectMemberCandidatePage struct {
	Items    []ProjectMemberCandidate `json:"items"`
	Total    int                      `json:"total"`
	Page     int                      `json:"page"`
	PageSize int                      `json:"page_size"`
}

type ProjectActivity struct {
	ID            string          `json:"id"`
	ActorID       string          `json:"actor_id"`
	ActorUsername string          `json:"actor_username"`
	ActorName     string          `json:"actor_name"`
	Action        string          `json:"action"`
	Details       json.RawMessage `json:"details"`
	CreatedAt     time.Time       `json:"created_at"`
}

type ProjectActivityPage struct {
	Items    []ProjectActivity `json:"items"`
	Total    int               `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
}

type ProjectStore interface {
	ListProjects(context.Context, string, ProjectFilter) (ProjectPage, error)
	CreateProject(context.Context, string, CreateProjectInput) (Project, error)
	GetProject(context.Context, string, string) (ProjectDetail, error)
	UpdateProject(context.Context, string, string, UpdateProjectInput) (Project, error)
	ArchiveProject(context.Context, string, string) (Project, error)
	RestoreProject(context.Context, string, string) (Project, error)
	AddProjectMember(context.Context, string, string, AddProjectMemberInput) (ProjectMember, error)
	UpdateProjectMember(context.Context, string, string, string, UpdateProjectMemberInput) (ProjectMember, error)
	RemoveProjectMember(context.Context, string, string, string) error
	SearchProjectMemberCandidates(context.Context, string, string, string, int, int) (ProjectMemberCandidatePage, error)
	CreateProjectRepository(context.Context, string, string, ProjectRepositoryInput) (ProjectRepository, error)
	UpdateProjectRepository(context.Context, string, string, string, UpdateRepositoryInput) (ProjectRepository, error)
	DeleteProjectRepository(context.Context, string, string, string) error
	ListProjectActivity(context.Context, string, string, int, int) (ProjectActivityPage, error)
}

type projectActor struct {
	ID          string
	Username    string
	DisplayName string
	SystemAdmin bool
}

func lockProjectRead(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, projectMutationLockKey)
	return err
}

func lockProjectMutations(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, projectMutationLockKey)
	return err
}

func projectValidation(field, message string) error {
	return &ValidationErrors{Errors: []FieldError{{Field: field, Message: message}}}
}

func projectValidationList(problems []FieldError) error {
	if len(problems) == 0 {
		return nil
	}
	return &ValidationErrors{Errors: problems}
}

func normalizeProjectName(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "项目名称不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxProjectNameLength || len(value) > maxProjectNameLength*4 {
		return "", fmt.Sprintf("项目名称不能超过 %d 个字符。", maxProjectNameLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", "项目名称不能包含控制字符。"
		}
	}
	return value, ""
}

func normalizeProjectDescription(value string) (string, string) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxProjectDescriptionLength || len(value) > maxProjectDescriptionLength*4 {
		return "", fmt.Sprintf("项目描述不能超过 %d 个字符。", maxProjectDescriptionLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return "", "项目描述不能包含不可见的控制字符。"
		}
	}
	return value, ""
}

func normalizeRepositoryName(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "仓库名称不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRepositoryNameLength || len(value) > maxRepositoryNameLength*4 {
		return "", fmt.Sprintf("仓库名称不能超过 %d 个字符。", maxRepositoryNameLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", "仓库名称不能包含控制字符。"
		}
	}
	return value, ""
}

func normalizeRepositoryURL(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "仓库链接不能为空。"
	}
	if !utf8.ValidString(value) || len(value) > maxRepositoryURLLength {
		return "", fmt.Sprintf("仓库链接不能超过 %d 个字符。", maxRepositoryURLLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", "仓库链接不能包含空白或控制字符。"
		}
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "仓库链接必须是有效的 HTTP 或 HTTPS 地址，且不能包含账号信息。"
	}
	return value, ""
}

func normalizeProjectRole(value string) (string, string) {
	switch strings.TrimSpace(value) {
	case projectRoleMember:
		return projectRoleMember, ""
	case projectRoleAdmin:
		return projectRoleAdmin, ""
	default:
		return "", "项目角色必须为普通成员或项目管理员。"
	}
}

func normalizeUniqueIDs(raw []string, field string, problems *[]FieldError) []string {
	result := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		value = strings.TrimSpace(value)
		if !validUserID(value) {
			*problems = append(*problems, FieldError{Field: field, Message: "包含无效的账号编号。"})
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func requireProjectActorTx(ctx context.Context, tx *sql.Tx, actorID string) (projectActor, error) {
	var actor projectActor
	err := tx.QueryRowContext(ctx, `SELECT id::text,username,display_name,is_system_admin FROM users WHERE id=$1::bigint AND active`, actorID).Scan(&actor.ID, &actor.Username, &actor.DisplayName, &actor.SystemAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return projectActor{}, ErrForbidden
	}
	return actor, err
}

func projectSelectColumns(actorPlaceholder string) string {
	return `p.id::text,p.name,p.description,p.archived,p.created_at,p.updated_at,
	(SELECT count(*) FROM project_members pm JOIN users mu ON mu.id=pm.user_id AND mu.active WHERE pm.project_id=p.id),
	(SELECT count(*) FROM project_repositories pr WHERE pr.project_id=p.id),
	(SELECT count(*) FROM tasks task_count WHERE task_count.project_id=p.id AND task_count.status NOT IN ('completed','cancelled')),
	EXISTS(SELECT 1 FROM project_members self_pm WHERE self_pm.project_id=p.id AND self_pm.user_id=` + actorPlaceholder + `::bigint AND self_pm.project_role='project_admin')`
}

func scanProject(row rowScanner, systemAdmin bool) (Project, error) {
	var project Project
	err := row.Scan(&project.ID, &project.Name, &project.Description, &project.Archived, &project.CreatedAt, &project.UpdatedAt, &project.MemberCount, &project.RepositoryCount, &project.UnfinishedTaskCount, &project.IsProjectAdmin)
	if err != nil {
		return Project{}, err
	}
	project.CanManage = systemAdmin || project.IsProjectAdmin
	return project, nil
}

type projectMembership struct {
	role   string
	active bool
}

func projectAccessTx(ctx context.Context, tx *sql.Tx, actor projectActor, projectID string, requireManager bool, selectForUpdate bool) (Project, projectMembership, error) {
	query := `SELECT ` + projectSelectColumns("$2") + ` FROM projects p WHERE p.id=$1::bigint`
	if selectForUpdate {
		query += ` FOR UPDATE OF p`
	}
	project, err := scanProject(tx.QueryRowContext(ctx, query, projectID, actor.ID), actor.SystemAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, projectMembership{}, ErrNotFound
	}
	if err != nil {
		return Project{}, projectMembership{}, err
	}
	var membership projectMembership
	err = tx.QueryRowContext(ctx, `SELECT pm.project_role, mu.active FROM project_members pm JOIN users mu ON mu.id=pm.user_id WHERE pm.project_id=$1::bigint AND pm.user_id=$2::bigint`, projectID, actor.ID).Scan(&membership.role, &membership.active)
	if errors.Is(err, sql.ErrNoRows) {
		membership = projectMembership{}
		err = nil
	}
	if err != nil {
		return Project{}, projectMembership{}, err
	}
	project.IsProjectAdmin = membership.role == projectRoleAdmin
	project.CanManage = actor.SystemAdmin || project.IsProjectAdmin
	if !actor.SystemAdmin {
		if membership.role == "" || !membership.active {
			return Project{}, projectMembership{}, ErrNotFound
		}
		if requireManager && membership.role != projectRoleAdmin {
			return Project{}, projectMembership{}, ErrForbidden
		}
	}
	return project, membership, nil
}

func (s *Postgres) ListProjects(ctx context.Context, actorID string, filter ProjectFilter) (ProjectPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectPage{}, err
	}
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	args := []any{actor.ID, actor.SystemAdmin}
	where := ` WHERE ($2::boolean OR EXISTS(SELECT 1 FROM project_members access_pm JOIN users access_u ON access_u.id=access_pm.user_id AND access_u.active WHERE access_pm.project_id=p.id AND access_pm.user_id=$1::bigint))`
	if query := strings.TrimSpace(filter.Query); query != "" {
		args = append(args, query)
		where += ` AND POSITION(lower($3) IN lower(p.name || ' ' || p.description)) > 0`
	}
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM projects p`+where, args...).Scan(&total); err != nil {
		return ProjectPage{}, err
	}
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := tx.QueryContext(ctx, `SELECT `+projectSelectColumns("$1")+` FROM projects p`+where+fmt.Sprintf(` ORDER BY p.updated_at DESC,p.id DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2), queryArgs...)
	if err != nil {
		return ProjectPage{}, err
	}
	defer rows.Close()
	items := make([]Project, 0)
	for rows.Next() {
		project, scanErr := scanProject(rows, actor.SystemAdmin)
		if scanErr != nil {
			return ProjectPage{}, scanErr
		}
		items = append(items, project)
	}
	if err = rows.Err(); err != nil {
		return ProjectPage{}, err
	}
	return ProjectPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

type projectUserRecord struct {
	ID          string
	Username    string
	DisplayName string
	Active      bool
}

func loadProjectUsersTx(ctx context.Context, tx *sql.Tx, ids []string) (map[string]projectUserRecord, error) {
	result := make(map[string]projectUserRecord, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT u.id::text,u.username,u.display_name,u.active FROM users u JOIN jsonb_array_elements_text($1::jsonb) requested(id) ON u.id=requested.id::bigint`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var user projectUserRecord
		if err = rows.Scan(&user.ID, &user.Username, &user.DisplayName, &user.Active); err != nil {
			return nil, err
		}
		result[user.ID] = user
	}
	return result, rows.Err()
}

func insertProjectActivity(ctx context.Context, tx *sql.Tx, projectID, actorID, action string, details any) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	if raw == nil || string(raw) == "null" {
		raw = []byte("{}")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO project_activity(project_id,actor_id,action,details) VALUES($1::bigint,$2::bigint,$3,$4::jsonb)`, projectID, actorID, action, string(raw))
	return err
}

func (s *Postgres) CreateProject(ctx context.Context, actorID string, input CreateProjectInput) (Project, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Project{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return Project{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Project{}, err
	}
	if !actor.SystemAdmin {
		return Project{}, ErrForbidden
	}
	problems := make([]FieldError, 0)
	name, message := normalizeProjectName(input.Name)
	if message != "" {
		problems = append(problems, FieldError{Field: "name", Message: message})
	}
	description, message := normalizeProjectDescription(input.Description)
	if message != "" {
		problems = append(problems, FieldError{Field: "description", Message: message})
	}
	adminIDs := normalizeUniqueIDs(input.AdminIDs, "admin_ids", &problems)
	memberIDs := normalizeUniqueIDs(input.MemberIDs, "member_ids", &problems)
	if len(adminIDs) == 0 {
		problems = append(problems, FieldError{Field: "admin_ids", Message: "至少指定一名项目管理员。"})
	}
	if len(adminIDs)+len(memberIDs) > maxProjectMembers {
		problems = append(problems, FieldError{Field: "member_ids", Message: fmt.Sprintf("单个项目最多添加 %d 名成员。", maxProjectMembers)})
	}
	if len(input.Repositories) > maxProjectRepositories {
		problems = append(problems, FieldError{Field: "repositories", Message: fmt.Sprintf("单个项目最多添加 %d 个仓库。", maxProjectRepositories)})
	}
	repositories := make([]ProjectRepositoryInput, len(input.Repositories))
	seenRepoNames := make(map[string]struct{}, len(input.Repositories))
	for i, repository := range input.Repositories {
		repoName, repoNameMessage := normalizeRepositoryName(repository.Name)
		repoURL, repoURLMessage := normalizeRepositoryURL(repository.URL)
		if repoNameMessage != "" {
			problems = append(problems, FieldError{Field: fmt.Sprintf("repositories[%d].name", i), Message: repoNameMessage})
		}
		if repoURLMessage != "" {
			problems = append(problems, FieldError{Field: fmt.Sprintf("repositories[%d].url", i), Message: repoURLMessage})
		}
		if repoNameMessage == "" {
			key := strings.ToLower(repoName)
			if _, exists := seenRepoNames[key]; exists {
				problems = append(problems, FieldError{Field: fmt.Sprintf("repositories[%d].name", i), Message: "同一项目中的仓库名称不能重复。"})
			}
			seenRepoNames[key] = struct{}{}
		}
		repositories[i] = ProjectRepositoryInput{Name: repoName, URL: repoURL}
	}
	if err = projectValidationList(problems); err != nil {
		return Project{}, err
	}
	allIDs := append(append([]string{}, adminIDs...), memberIDs...)
	users, err := loadProjectUsersTx(ctx, tx, allIDs)
	if err != nil {
		return Project{}, err
	}
	for _, id := range adminIDs {
		user, ok := users[id]
		if !ok {
			problems = append(problems, FieldError{Field: "admin_ids", Message: "指定的项目管理员账号不存在。"})
		} else if !user.Active {
			problems = append(problems, FieldError{Field: "admin_ids", Message: "指定的项目管理员账号已停用。"})
		}
	}
	for _, id := range memberIDs {
		user, ok := users[id]
		if !ok {
			problems = append(problems, FieldError{Field: "member_ids", Message: "指定的项目成员账号不存在。"})
		} else if !user.Active {
			problems = append(problems, FieldError{Field: "member_ids", Message: "指定的项目成员账号已停用。"})
		}
	}
	if err = projectValidationList(problems); err != nil {
		return Project{}, err
	}
	var duplicate bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE lower(name)=lower($1))`, name).Scan(&duplicate); err != nil {
		return Project{}, err
	}
	if duplicate {
		return Project{}, &ConflictError{Message: "项目名称已存在，请使用其他名称。"}
	}
	var project Project
	err = tx.QueryRowContext(ctx, `INSERT INTO projects(name,description,created_by) VALUES($1,$2,$3::bigint) RETURNING id::text,created_at,updated_at`, name, description, actor.ID).Scan(&project.ID, &project.CreatedAt, &project.UpdatedAt)
	if err != nil {
		return Project{}, err
	}
	for _, categoryName := range defaultProjectCategoryNames {
		if _, err = tx.ExecContext(ctx, `INSERT INTO project_categories(project_id,name) VALUES($1::bigint,$2)`, project.ID, categoryName); err != nil {
			return Project{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE projects SET categories_initialized=TRUE WHERE id=$1::bigint`, project.ID); err != nil {
		return Project{}, err
	}
	project.Name = name
	project.Description = description
	project.IsProjectAdmin = false
	project.CanManage = true
	memberMap := make(map[string]string, len(allIDs))
	for _, id := range adminIDs {
		memberMap[id] = projectRoleAdmin
		if id == actor.ID {
			project.IsProjectAdmin = true
		}
	}
	for _, id := range memberIDs {
		if _, exists := memberMap[id]; !exists {
			memberMap[id] = projectRoleMember
		}
	}
	memberMapBeforeInsert := make(map[string]struct{}, len(memberMap))
	for id := range memberMap {
		memberMapBeforeInsert[id] = struct{}{}
	}
	for _, id := range allIDs {
		role, exists := memberMap[id]
		if !exists {
			continue
		}
		delete(memberMap, id)
		if _, err = tx.ExecContext(ctx, `INSERT INTO project_members(project_id,user_id,project_role,added_by) VALUES($1::bigint,$2::bigint,$3,$4::bigint)`, project.ID, id, role, actor.ID); err != nil {
			return Project{}, err
		}
	}
	for _, repository := range repositories {
		var stored ProjectRepository
		err = tx.QueryRowContext(ctx, `INSERT INTO project_repositories(project_id,name,url,created_by) VALUES($1::bigint,$2,$3,$4::bigint) RETURNING id::text,project_id::text,name,url,created_at,updated_at`, project.ID, repository.Name, repository.URL, actor.ID).Scan(&stored.ID, &stored.ProjectID, &stored.Name, &stored.URL, &stored.CreatedAt, &stored.UpdatedAt)
		if err != nil {
			return Project{}, err
		}
	}
	project.MemberCount = len(memberMapBeforeInsert)
	project.RepositoryCount = len(repositories)
	if err = insertProjectActivity(ctx, tx, project.ID, actor.ID, "project.created", map[string]any{"name": project.Name, "admin_ids": adminIDs, "member_ids": memberIDs}); err != nil {
		return Project{}, err
	}
	if err = tx.Commit(); err != nil {
		return Project{}, err
	}
	return project, nil
}

func (s *Postgres) GetProject(ctx context.Context, actorID, projectID string) (ProjectDetail, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectDetail{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectDetail{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectDetail{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectDetail{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, false, false)
	if err != nil {
		return ProjectDetail{}, err
	}
	members, err := listProjectMembersTx(ctx, tx, projectID)
	if err != nil {
		return ProjectDetail{}, err
	}
	repositories, err := listProjectRepositoriesTx(ctx, tx, projectID)
	if err != nil {
		return ProjectDetail{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectDetail{}, err
	}
	return ProjectDetail{Project: project, Members: members, Repositories: repositories}, nil
}

func (s *Postgres) UpdateProject(ctx context.Context, actorID, projectID string, input UpdateProjectInput) (Project, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Project{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return Project{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Project{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return Project{}, err
	}
	if project.Archived {
		return Project{}, ErrProjectArchived
	}
	if input.Name == nil && input.Description == nil {
		return Project{}, projectValidation("request", "至少需要修改一个项目字段。")
	}
	changes := make(map[string]any)
	newName := project.Name
	newDescription := project.Description
	if input.Name != nil {
		name, message := normalizeProjectName(*input.Name)
		if message != "" {
			return Project{}, projectValidation("name", message)
		}
		newName = name
		if newName != project.Name {
			var duplicate bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE lower(name)=lower($1) AND id<>$2::bigint)`, newName, project.ID).Scan(&duplicate); err != nil {
				return Project{}, err
			}
			if duplicate {
				return Project{}, &ConflictError{Message: "项目名称已存在，请使用其他名称。"}
			}
			changes["name"] = map[string]string{"from": project.Name, "to": newName}
		}
	}
	if input.Description != nil {
		description, message := normalizeProjectDescription(*input.Description)
		if message != "" {
			return Project{}, projectValidation("description", message)
		}
		newDescription = description
		if newDescription != project.Description {
			changes["description"] = map[string]string{"from": project.Description, "to": newDescription}
		}
	}
	if len(changes) == 0 {
		if err = tx.Commit(); err != nil {
			return Project{}, err
		}
		return project, nil
	}
	err = tx.QueryRowContext(ctx, `UPDATE projects SET name=$1,description=$2,updated_at=now() WHERE id=$3::bigint RETURNING updated_at`, newName, newDescription, project.ID).Scan(&project.UpdatedAt)
	if err != nil {
		return Project{}, err
	}
	project.Name = newName
	project.Description = newDescription
	if err = insertProjectActivity(ctx, tx, project.ID, actor.ID, "project.updated", map[string]any{"changes": changes}); err != nil {
		return Project{}, err
	}
	if err = tx.Commit(); err != nil {
		return Project{}, err
	}
	return project, nil
}

func (s *Postgres) ArchiveProject(ctx context.Context, actorID, projectID string) (Project, error) {
	return s.setProjectArchived(ctx, actorID, projectID, true)
}

func (s *Postgres) RestoreProject(ctx context.Context, actorID, projectID string) (Project, error) {
	return s.setProjectArchived(ctx, actorID, projectID, false)
}

func (s *Postgres) setProjectArchived(ctx context.Context, actorID, projectID string, archived bool) (Project, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Project{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return Project{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Project{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return Project{}, err
	}
	if project.Archived == archived {
		if err = tx.Commit(); err != nil {
			return Project{}, err
		}
		return project, nil
	}
	if err = tx.QueryRowContext(ctx, `UPDATE projects SET archived=$1,updated_at=now() WHERE id=$2::bigint RETURNING updated_at`, archived, projectID).Scan(&project.UpdatedAt); err != nil {
		return Project{}, err
	}
	project.Archived = archived
	action := "project.restored"
	if archived {
		action = "project.archived"
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, action, map[string]any{"archived": archived}); err != nil {
		return Project{}, err
	}
	recipients, err := s.prepareProjectArchiveNotificationsTx(ctx, tx, actor, project, archived, time.Now().UTC())
	if err != nil {
		return Project{}, err
	}
	if err = tx.Commit(); err != nil {
		return Project{}, err
	}
	s.publishInbox(recipients)
	return project, nil
}

func listProjectMembersTx(ctx context.Context, tx *sql.Tx, projectID string) ([]ProjectMember, error) {
	rows, err := tx.QueryContext(ctx, `SELECT u.id::text,u.username,u.display_name,u.active,u.is_system_admin,pm.project_role,pm.created_at,pm.updated_at
		FROM project_members pm JOIN users u ON u.id=pm.user_id WHERE pm.project_id=$1::bigint
		ORDER BY CASE pm.project_role WHEN 'project_admin' THEN 0 ELSE 1 END,u.display_name,u.id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ProjectMember, 0)
	for rows.Next() {
		var member ProjectMember
		if err = rows.Scan(&member.UserID, &member.Username, &member.DisplayName, &member.AccountActive, &member.SystemAdmin, &member.ProjectRole, &member.JoinedAt, &member.UpdatedAt); err != nil {
			return nil, err
		}
		member.Active = member.AccountActive
		items = append(items, member)
	}
	return items, rows.Err()
}

func getProjectMemberTx(ctx context.Context, tx *sql.Tx, projectID, userID string) (ProjectMember, error) {
	var member ProjectMember
	err := tx.QueryRowContext(ctx, `SELECT u.id::text,u.username,u.display_name,u.active,u.is_system_admin,pm.project_role,pm.created_at,pm.updated_at
		FROM project_members pm JOIN users u ON u.id=pm.user_id WHERE pm.project_id=$1::bigint AND pm.user_id=$2::bigint`, projectID, userID).Scan(&member.UserID, &member.Username, &member.DisplayName, &member.AccountActive, &member.SystemAdmin, &member.ProjectRole, &member.JoinedAt, &member.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectMember{}, ErrNotFound
	}
	member.Active = member.AccountActive
	return member, err
}

func activeProjectAdminCountTx(ctx context.Context, tx *sql.Tx, projectID, excludingUserID string) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM project_members pm JOIN users u ON u.id=pm.user_id AND u.active WHERE pm.project_id=$1::bigint AND pm.project_role='project_admin' AND pm.user_id<>$2::bigint`, projectID, excludingUserID).Scan(&count)
	return count, err
}

func touchProjectTx(ctx context.Context, tx *sql.Tx, projectID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE projects SET updated_at=now() WHERE id=$1::bigint`, projectID)
	return err
}

func getProjectUserTx(ctx context.Context, tx *sql.Tx, userID string) (projectUserRecord, error) {
	var user projectUserRecord
	err := tx.QueryRowContext(ctx, `SELECT id::text,username,display_name,active FROM users WHERE id=$1::bigint`, userID).Scan(&user.ID, &user.Username, &user.DisplayName, &user.Active)
	return user, err
}

func (s *Postgres) AddProjectMember(ctx context.Context, actorID, projectID string, input AddProjectMemberInput) (ProjectMember, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectMember{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectMember{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectMember{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectMember{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, true, true); err != nil {
		return ProjectMember{}, err
	}
	userID := strings.TrimSpace(input.UserID)
	if !validUserID(userID) {
		return ProjectMember{}, projectValidation("user_id", "请选择有效的账号。")
	}
	roleValue := strings.TrimSpace(input.ProjectRole)
	if roleValue == "" {
		roleValue = projectRoleMember
	}
	role, message := normalizeProjectRole(roleValue)
	if message != "" {
		return ProjectMember{}, projectValidation("project_role", message)
	}
	user, err := getProjectUserTx(ctx, tx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectMember{}, ErrNotFound
	}
	if err != nil {
		return ProjectMember{}, err
	}
	if !user.Active {
		return ProjectMember{}, projectValidation("user_id", "账号已停用，不能加入项目。")
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_members WHERE project_id=$1::bigint AND user_id=$2::bigint)`, projectID, userID).Scan(&exists); err != nil {
		return ProjectMember{}, err
	}
	if exists {
		return ProjectMember{}, &ConflictError{Message: "该账号已是项目成员，可调整其项目角色。"}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO project_members(project_id,user_id,project_role,added_by) VALUES($1::bigint,$2::bigint,$3,$4::bigint)`, projectID, userID, role, actor.ID); err != nil {
		return ProjectMember{}, err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectMember{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.member_added", map[string]any{"user_id": user.ID, "username": user.Username, "display_name": user.DisplayName, "project_role": role}); err != nil {
		return ProjectMember{}, err
	}
	member, err := getProjectMemberTx(ctx, tx, projectID, userID)
	if err != nil {
		return ProjectMember{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectMember{}, err
	}
	return member, nil
}

func (s *Postgres) UpdateProjectMember(ctx context.Context, actorID, projectID, userID string, input UpdateProjectMemberInput) (ProjectMember, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectMember{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectMember{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectMember{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectMember{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, true, true); err != nil {
		return ProjectMember{}, err
	}
	role, message := normalizeProjectRole(input.ProjectRole)
	if message != "" {
		return ProjectMember{}, projectValidation("project_role", message)
	}
	member, err := getProjectMemberTx(ctx, tx, projectID, userID)
	if err != nil {
		return ProjectMember{}, err
	}
	if member.ProjectRole == role {
		if err = tx.Commit(); err != nil {
			return ProjectMember{}, err
		}
		return member, nil
	}
	if member.ProjectRole == projectRoleAdmin && role == projectRoleMember && member.AccountActive {
		remaining, countErr := activeProjectAdminCountTx(ctx, tx, projectID, userID)
		if countErr != nil {
			return ProjectMember{}, countErr
		}
		if remaining == 0 {
			return ProjectMember{}, ErrLastProjectAdmin
		}
	}
	if role == projectRoleAdmin && !member.AccountActive {
		return ProjectMember{}, projectValidation("project_role", "已停用账号不能设为有效项目管理员。")
	}
	if _, err = tx.ExecContext(ctx, `UPDATE project_members SET project_role=$1,updated_at=now() WHERE project_id=$2::bigint AND user_id=$3::bigint`, role, projectID, userID); err != nil {
		return ProjectMember{}, err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectMember{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.member_role_changed", map[string]any{"user_id": member.UserID, "username": member.Username, "display_name": member.DisplayName, "from": member.ProjectRole, "to": role}); err != nil {
		return ProjectMember{}, err
	}
	member, err = getProjectMemberTx(ctx, tx, projectID, userID)
	if err != nil {
		return ProjectMember{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectMember{}, err
	}
	return member, nil
}

func (s *Postgres) RemoveProjectMember(ctx context.Context, actorID, projectID, userID string) error {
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
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, true, true); err != nil {
		return err
	}
	member, err := getProjectMemberTx(ctx, tx, projectID, userID)
	if err != nil {
		return err
	}
	if member.ProjectRole == projectRoleAdmin && member.AccountActive {
		remaining, countErr := activeProjectAdminCountTx(ctx, tx, projectID, userID)
		if countErr != nil {
			return countErr
		}
		if remaining == 0 {
			return ErrLastProjectAdmin
		}
	}
	notificationRecipients, err := reassignTasksForRemovedMemberTx(ctx, tx, actor.ID, userID, projectID, "project_member_removed", unfinishedTaskHandling{})
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM project_members WHERE project_id=$1::bigint AND user_id=$2::bigint`, projectID, userID); err != nil {
		return err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.member_removed", map[string]any{"user_id": member.UserID, "username": member.Username, "display_name": member.DisplayName, "project_role": member.ProjectRole}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.publishInbox(notificationRecipients)
	return nil
}

func (s *Postgres) SearchProjectMemberCandidates(ctx context.Context, actorID, projectID, query string, page, pageSize int) (ProjectMemberCandidatePage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, true, false); err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	page, pageSize = normalizePage(page, pageSize)
	query = strings.TrimSpace(query)
	args := []any{projectID, query}
	where := ` WHERE u.active AND NOT EXISTS(SELECT 1 FROM project_members pm WHERE pm.project_id=$1::bigint AND pm.user_id=u.id) AND ($2='' OR POSITION(lower($2) IN lower(u.username || ' ' || u.display_name)) > 0)`
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM users u`+where, args...).Scan(&total); err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := tx.QueryContext(ctx, `SELECT u.id::text,u.username,u.display_name,u.is_system_admin,u.active FROM users u`+where+fmt.Sprintf(` ORDER BY u.display_name,u.id LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2), queryArgs...)
	if err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	defer rows.Close()
	items := make([]ProjectMemberCandidate, 0)
	for rows.Next() {
		var candidate ProjectMemberCandidate
		if err = rows.Scan(&candidate.ID, &candidate.Username, &candidate.DisplayName, &candidate.SystemAdmin, &candidate.Active); err != nil {
			return ProjectMemberCandidatePage{}, err
		}
		items = append(items, candidate)
	}
	if err = rows.Err(); err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectMemberCandidatePage{}, err
	}
	return ProjectMemberCandidatePage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func listProjectRepositoriesTx(ctx context.Context, tx *sql.Tx, projectID string) ([]ProjectRepository, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id::text,project_id::text,name,url,created_at,updated_at FROM project_repositories WHERE project_id=$1::bigint ORDER BY name,id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ProjectRepository, 0)
	for rows.Next() {
		var repository ProjectRepository
		if err = rows.Scan(&repository.ID, &repository.ProjectID, &repository.Name, &repository.URL, &repository.CreatedAt, &repository.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, repository)
	}
	return items, rows.Err()
}

func getProjectRepositoryTx(ctx context.Context, tx *sql.Tx, projectID, repositoryID string) (ProjectRepository, error) {
	var repository ProjectRepository
	err := tx.QueryRowContext(ctx, `SELECT id::text,project_id::text,name,url,created_at,updated_at FROM project_repositories WHERE project_id=$1::bigint AND id=$2::bigint`, projectID, repositoryID).Scan(&repository.ID, &repository.ProjectID, &repository.Name, &repository.URL, &repository.CreatedAt, &repository.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectRepository{}, ErrNotFound
	}
	return repository, err
}

func (s *Postgres) CreateProjectRepository(ctx context.Context, actorID, projectID string, input ProjectRepositoryInput) (ProjectRepository, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectRepository{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectRepository{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectRepository{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectRepository{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return ProjectRepository{}, err
	}
	if project.Archived {
		return ProjectRepository{}, ErrProjectArchived
	}
	name, nameMessage := normalizeRepositoryName(input.Name)
	repoURL, urlMessage := normalizeRepositoryURL(input.URL)
	problems := make([]FieldError, 0, 2)
	if nameMessage != "" {
		problems = append(problems, FieldError{Field: "name", Message: nameMessage})
	}
	if urlMessage != "" {
		problems = append(problems, FieldError{Field: "url", Message: urlMessage})
	}
	if err = projectValidationList(problems); err != nil {
		return ProjectRepository{}, err
	}
	var duplicate bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_repositories WHERE project_id=$1::bigint AND lower(name)=lower($2))`, projectID, name).Scan(&duplicate); err != nil {
		return ProjectRepository{}, err
	}
	if duplicate {
		return ProjectRepository{}, &ConflictError{Message: "同一项目中已存在同名仓库。"}
	}
	var repository ProjectRepository
	err = tx.QueryRowContext(ctx, `INSERT INTO project_repositories(project_id,name,url,created_by) VALUES($1::bigint,$2,$3,$4::bigint) RETURNING id::text,project_id::text,name,url,created_at,updated_at`, projectID, name, repoURL, actor.ID).Scan(&repository.ID, &repository.ProjectID, &repository.Name, &repository.URL, &repository.CreatedAt, &repository.UpdatedAt)
	if err != nil {
		return ProjectRepository{}, err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectRepository{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.repository_added", map[string]any{"repository_id": repository.ID, "name": repository.Name, "url": repository.URL}); err != nil {
		return ProjectRepository{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectRepository{}, err
	}
	return repository, nil
}

func (s *Postgres) UpdateProjectRepository(ctx context.Context, actorID, projectID, repositoryID string, input UpdateRepositoryInput) (ProjectRepository, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectRepository{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectRepository{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return ProjectRepository{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectRepository{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, true, true)
	if err != nil {
		return ProjectRepository{}, err
	}
	if project.Archived {
		return ProjectRepository{}, ErrProjectArchived
	}
	repository, err := getProjectRepositoryTx(ctx, tx, projectID, repositoryID)
	if err != nil {
		return ProjectRepository{}, err
	}
	if input.Name == nil && input.URL == nil {
		return ProjectRepository{}, projectValidation("request", "至少需要修改一个仓库字段。")
	}
	changes := make(map[string]any)
	newName := repository.Name
	newURL := repository.URL
	if input.Name != nil {
		name, message := normalizeRepositoryName(*input.Name)
		if message != "" {
			return ProjectRepository{}, projectValidation("name", message)
		}
		newName = name
		if newName != repository.Name {
			var duplicate bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_repositories WHERE project_id=$1::bigint AND lower(name)=lower($2) AND id<>$3::bigint)`, projectID, newName, repository.ID).Scan(&duplicate); err != nil {
				return ProjectRepository{}, err
			}
			if duplicate {
				return ProjectRepository{}, &ConflictError{Message: "同一项目中已存在同名仓库。"}
			}
			changes["name"] = map[string]string{"from": repository.Name, "to": newName}
		}
	}
	if input.URL != nil {
		repoURL, message := normalizeRepositoryURL(*input.URL)
		if message != "" {
			return ProjectRepository{}, projectValidation("url", message)
		}
		newURL = repoURL
		if newURL != repository.URL {
			changes["url"] = map[string]string{"from": repository.URL, "to": newURL}
		}
	}
	if len(changes) == 0 {
		if err = tx.Commit(); err != nil {
			return ProjectRepository{}, err
		}
		return repository, nil
	}
	if err = tx.QueryRowContext(ctx, `UPDATE project_repositories SET name=$1,url=$2,updated_at=now() WHERE project_id=$3::bigint AND id=$4::bigint RETURNING updated_at`, newName, newURL, projectID, repository.ID).Scan(&repository.UpdatedAt); err != nil {
		return ProjectRepository{}, err
	}
	repository.Name = newName
	repository.URL = newURL
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return ProjectRepository{}, err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.repository_updated", map[string]any{"repository_id": repository.ID, "changes": changes}); err != nil {
		return ProjectRepository{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectRepository{}, err
	}
	return repository, nil
}

func (s *Postgres) DeleteProjectRepository(ctx context.Context, actorID, projectID, repositoryID string) error {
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
	repository, err := getProjectRepositoryTx(ctx, tx, projectID, repositoryID)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM project_repositories WHERE project_id=$1::bigint AND id=$2::bigint`, projectID, repository.ID); err != nil {
		return err
	}
	if err = touchProjectTx(ctx, tx, projectID); err != nil {
		return err
	}
	if err = insertProjectActivity(ctx, tx, projectID, actor.ID, "project.repository_removed", map[string]any{"repository_id": repository.ID, "name": repository.Name, "url": repository.URL}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Postgres) ListProjectActivity(ctx context.Context, actorID, projectID string, page, pageSize int) (ProjectActivityPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ProjectActivityPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ProjectActivityPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ProjectActivityPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ProjectActivityPage{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, false, false); err != nil {
		return ProjectActivityPage{}, err
	}
	page, pageSize = normalizePage(page, pageSize)
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM project_activity WHERE project_id=$1::bigint`, projectID).Scan(&total); err != nil {
		return ProjectActivityPage{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id::text,a.actor_id::text,u.username,u.display_name,a.action,a.details,a.created_at FROM project_activity a JOIN users u ON u.id=a.actor_id WHERE a.project_id=$1::bigint ORDER BY a.created_at DESC,a.id DESC LIMIT $2 OFFSET $3`, projectID, pageSize, (page-1)*pageSize)
	if err != nil {
		return ProjectActivityPage{}, err
	}
	defer rows.Close()
	items := make([]ProjectActivity, 0)
	for rows.Next() {
		var entry ProjectActivity
		var details []byte
		if err = rows.Scan(&entry.ID, &entry.ActorID, &entry.ActorUsername, &entry.ActorName, &entry.Action, &details, &entry.CreatedAt); err != nil {
			return ProjectActivityPage{}, err
		}
		if len(details) == 0 {
			details = []byte("{}")
		}
		entry.Details = append(json.RawMessage(nil), details...)
		items = append(items, entry)
	}
	if err = rows.Err(); err != nil {
		return ProjectActivityPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectActivityPage{}, err
	}
	return ProjectActivityPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}
