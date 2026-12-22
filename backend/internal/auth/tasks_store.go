package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrTaskConflict          = errors.New("task was changed concurrently")
	ErrTaskAlreadyAssigned   = errors.New("task already has an assignee")
	ErrTaskNotAssignable     = errors.New("task cannot be assigned in its current state")
	ErrInvalidTaskFilter     = errors.New("invalid task filter")
	ErrInvalidTaskTransition = errors.New("invalid task status transition")
)

const (
	taskStatusPending           = "pending"
	taskStatusInProgress        = "in_progress"
	taskStatusPendingAcceptance = "pending_acceptance"
	taskStatusCompleted         = "completed"
	taskStatusCancelled         = "cancelled"

	taskPriorityLow    = "low"
	taskPriorityNormal = "normal"
	taskPriorityHigh   = "high"
	taskPriorityUrgent = "urgent"

	maxTaskTitleLength       = 200
	maxTaskDescriptionLength = 10000
	maxTaskNoteLength        = 2000
)

type TaskUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Active      bool   `json:"active"`
}

// TaskParentRef is the compact parent reference shown with a subtask. It is
// intentionally limited to navigation context; the parent remains a full task.
type TaskParentRef struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// SubtaskProgress is derived from current child states. Effective excludes
// cancelled children; Percent is nil when no effective children exist.
type SubtaskProgress struct {
	Total             int  `json:"total"`
	Pending           int  `json:"pending"`
	InProgress        int  `json:"in_progress"`
	PendingAcceptance int  `json:"pending_acceptance"`
	Completed         int  `json:"completed"`
	Cancelled         int  `json:"cancelled"`
	Effective         int  `json:"effective"`
	Remaining         int  `json:"remaining"`
	Percent           *int `json:"percent"`
}

type Task struct {
	ID               string          `json:"id"`
	Number           string          `json:"number"`
	ProjectID        string          `json:"project_id"`
	ProjectName      string          `json:"project_name"`
	ProjectArchived  bool            `json:"project_archived"`
	Title            string          `json:"title"`
	Description      string          `json:"description"`
	Priority         string          `json:"priority"`
	Status           string          `json:"status"`
	Category         *TaskCategory   `json:"category"`
	Labels           []TaskLabel     `json:"labels"`
	ParentTask       *TaskParentRef  `json:"parent_task,omitempty"`
	SubtaskProgress  SubtaskProgress `json:"subtask_progress"`
	DueAt            *time.Time      `json:"due_at"`
	Creator          TaskUser        `json:"creator"`
	Assignee         *TaskUser       `json:"assignee"`
	Version          int64           `json:"version"`
	Overdue          bool            `json:"overdue"`
	CanEdit          bool            `json:"can_edit"`
	CanAssign        bool            `json:"can_assign"`
	CanClaim         bool            `json:"can_claim"`
	CanStart         bool            `json:"can_start"`
	CanSubmit        bool            `json:"can_submit"`
	CanTransfer      bool            `json:"can_transfer"`
	CanAccept        bool            `json:"can_accept"`
	CanReject        bool            `json:"can_reject"`
	CanCancel        bool            `json:"can_cancel"`
	CanReopen        bool            `json:"can_reopen"`
	CanCreateSubtask bool            `json:"can_create_subtask"`
	Images           []TaskImage     `json:"images"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

type TaskPage struct {
	Items    []Task `json:"items"`
	Total    int    `json:"total"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

type CreateTaskInput struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Priority    string     `json:"priority,omitempty"`
	AssigneeID  *string    `json:"assignee_id,omitempty"`
	DueAt       *time.Time `json:"due_at,omitempty"`
	CategoryID  *string    `json:"category_id,omitempty"`
	LabelIDs    []string   `json:"label_ids,omitempty"`
	ImageIDs    []string   `json:"image_ids,omitempty"`
}

// OptionalTaskTime distinguishes an omitted due date from an explicit null.
// PATCH with due_at omitted keeps the current value; due_at: null clears it.
type OptionalTaskTime struct {
	Set   bool
	Value *time.Time
}

func (o *OptionalTaskTime) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.Value = nil
		return nil
	}
	var parsed time.Time
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return err
	}
	parsed = parsed.UTC()
	o.Value = &parsed
	return nil
}

// OptionalTaskCategory distinguishes an omitted category from an explicit null.
// Older clients omit category_id and must not clear an existing category.
type OptionalTaskCategory struct {
	Set   bool
	Value *string
}

func (o *OptionalTaskCategory) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.Value = nil
		return nil
	}
	var parsed string
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return err
	}
	o.Value = &parsed
	return nil
}

type UpdateTaskInput struct {
	Version     int64                `json:"version"`
	Title       *string              `json:"title"`
	Description *string              `json:"description"`
	Priority    *string              `json:"priority"`
	DueAt       OptionalTaskTime     `json:"due_at"`
	CategoryID  OptionalTaskCategory `json:"category_id"`
	LabelIDs    OptionalTaskLabels   `json:"label_ids"`
	ImageIDs    *[]string            `json:"image_ids,omitempty"`
}

type AssignTaskInput struct {
	AssigneeID string `json:"assignee_id"`
	Version    *int64 `json:"version,omitempty"`
}

type ClaimTaskInput struct {
	Version *int64 `json:"version,omitempty"`
}

type TaskFilter struct {
	Query         string
	Status        string
	AssigneeID    string
	Unassigned    bool
	Priority      string
	CategoryID    string
	LabelIDs      []string
	Uncategorized bool
	Unlabeled     bool
	Sort          string
	Page          int
	PageSize      int
}

type MyTaskFilter struct {
	Scope         string
	ProjectID     string
	Query         string
	Status        string
	Priority      string
	CategoryID    string
	LabelIDs      []string
	Uncategorized bool
	Unlabeled     bool
	Sort          string
	Page          int
	PageSize      int
}

type TaskStore interface {
	ListProjectTasks(context.Context, string, string, TaskFilter) (TaskPage, error)
	CreateTask(context.Context, string, string, CreateTaskInput) (Task, error)
	GetTask(context.Context, string, string) (Task, error)
	UpdateTask(context.Context, string, string, UpdateTaskInput) (Task, error)
	AssignTask(context.Context, string, string, AssignTaskInput) (Task, error)
	ClaimTask(context.Context, string, string, ClaimTaskInput) (Task, error)
	ListMyTasks(context.Context, string, MyTaskFilter) (TaskPage, error)
	StartTask(context.Context, string, string, TaskVersionInput) (Task, error)
	SubmitTask(context.Context, string, string, TaskVersionInput) (Task, error)
	TransferTask(context.Context, string, string, TransferTaskInput) (Task, error)
	AcceptTask(context.Context, string, string, TaskAcceptInput) (Task, error)
	RejectTask(context.Context, string, string, TaskRejectInput) (Task, error)
	CancelTask(context.Context, string, string, TaskCancelInput) (Task, error)
	ReopenTask(context.Context, string, string, TaskReopenInput) (Task, error)
	ListTaskHistory(context.Context, string, string, int, int) (TaskHistoryPage, error)
	ListSubtasks(context.Context, string, string) (SubtaskPage, error)
	CreateSubtask(context.Context, string, string, CreateSubtaskInput) (Task, error)
	ListTaskRelations(context.Context, string, string) (TaskRelationPage, error)
	CreateTaskRelation(context.Context, string, string, CreateTaskRelationInput) (TaskRelation, error)
	DeleteTaskRelation(context.Context, string, string, string) error
}

const taskSelectColumns = `t.id::text,t.project_id::text,p.name,p.archived,t.task_number,t.title,t.description,t.priority,t.status,COALESCE(tc.id::text,''),COALESCE(tc.name,''),t.due_at,
	cu.id::text,cu.username,cu.display_name,cu.active,
	au.id::text,au.username,au.display_name,au.active,
	t.version,t.created_at,t.updated_at,
	(t.due_at IS NOT NULL AND t.due_at < now() AND t.status NOT IN ('completed','cancelled')),
	EXISTS(SELECT 1 FROM project_members apm JOIN users au2 ON au2.id=apm.user_id AND au2.active WHERE apm.project_id=t.project_id AND apm.user_id=$1::bigint AND apm.project_role='project_admin'),
	EXISTS(SELECT 1 FROM project_members amp JOIN users amu ON amu.id=amp.user_id AND amu.active WHERE amp.project_id=t.project_id AND amp.user_id=$1::bigint),
	COALESCE((SELECT jsonb_agg(jsonb_build_object(
		'id',i.id::text,'project_id',i.project_id::text,'task_id',i.task_id::text,
		'original_name',i.original_name,'mime_type',i.mime_type,'size',i.byte_size,'created_at',i.created_at)
		ORDER BY i.created_at,i.id) FROM images i WHERE i.task_id=t.id),'[]'::jsonb),
	COALESCE((SELECT jsonb_agg(jsonb_build_object('id',l.id::text,'name',l.name) ORDER BY l.created_at,l.id)
		FROM task_labels tl JOIN project_labels l ON l.id=tl.label_id AND l.project_id=t.project_id
		WHERE tl.task_id=t.id),'[]'::jsonb),
	COALESCE(parent_task.id::text,''),COALESCE(parent_task.task_number,''),COALESCE(parent_task.title,''),COALESCE(parent_task.status,''),
	COALESCE(child_stats.total,0),COALESCE(child_stats.pending,0),COALESCE(child_stats.in_progress,0),COALESCE(child_stats.pending_acceptance,0),COALESCE(child_stats.completed,0),COALESCE(child_stats.cancelled,0)`

const taskFromJoin = ` FROM tasks t
	JOIN projects p ON p.id=t.project_id
	LEFT JOIN project_categories tc ON tc.id=t.category_id AND tc.project_id=t.project_id
	JOIN users cu ON cu.id=t.created_by
	LEFT JOIN users au ON au.id=t.assignee_id
	LEFT JOIN tasks parent_task ON parent_task.id=t.parent_task_id
	LEFT JOIN LATERAL (
		SELECT count(*) AS total,
			count(*) FILTER (WHERE child.status='pending') AS pending,
			count(*) FILTER (WHERE child.status='in_progress') AS in_progress,
			count(*) FILTER (WHERE child.status='pending_acceptance') AS pending_acceptance,
			count(*) FILTER (WHERE child.status='completed') AS completed,
			count(*) FILTER (WHERE child.status='cancelled') AS cancelled
		FROM tasks child WHERE child.parent_task_id=t.id
	) child_stats ON TRUE`

const taskActiveMembershipJoin = ` EXISTS(SELECT 1 FROM project_members access_pm JOIN users access_u ON access_u.id=access_pm.user_id AND access_u.active WHERE access_pm.project_id=t.project_id AND access_pm.user_id=$1::bigint)`

func normalizeTaskTitle(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "任务标题不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxTaskTitleLength || len(value) > maxTaskTitleLength*4 {
		return "", fmt.Sprintf("任务标题不能超过 %d 个字符。", maxTaskTitleLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", "任务标题不能包含控制字符。"
		}
	}
	return value, ""
}

func normalizeTaskDescription(value string) (string, string) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxTaskDescriptionLength || len(value) > maxTaskDescriptionLength*4 {
		return "", fmt.Sprintf("任务描述不能超过 %d 个字符。", maxTaskDescriptionLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return "", "任务描述不能包含不可见的控制字符。"
		}
	}
	return value, ""
}

func normalizeTaskPriority(value string, allowDefault bool) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		if allowDefault {
			return taskPriorityNormal, ""
		}
		return "", "任务优先级不能为空。"
	}
	switch value {
	case taskPriorityLow, taskPriorityNormal, taskPriorityHigh, taskPriorityUrgent:
		return value, ""
	default:
		return "", "任务优先级必须为 low、normal、high 或 urgent。"
	}
}

func normalizeTaskDueAt(value *time.Time) (*time.Time, string) {
	if value == nil {
		return nil, ""
	}
	normalized := value.UTC()
	if normalized.Year() < 1 || normalized.Year() > 9999 {
		return nil, "截止时间超出支持范围。"
	}
	return &normalized, ""
}

func validTaskStatus(value string) bool {
	switch value {
	case taskStatusPending, taskStatusInProgress, taskStatusPendingAcceptance, taskStatusCompleted, taskStatusCancelled:
		return true
	default:
		return false
	}
}

func validTaskPriority(value string) bool {
	switch value {
	case taskPriorityLow, taskPriorityNormal, taskPriorityHigh, taskPriorityUrgent:
		return true
	default:
		return false
	}
}

func taskPriorityOrder(column string) string {
	return `CASE ` + column + ` WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'normal' THEN 2 ELSE 3 END`
}

func scanTaskView(row rowScanner, actorID string, actorSystemAdmin bool) (Task, error) {
	var task Task
	var dueAt sql.NullTime
	var assigneeID, assigneeUsername, assigneeDisplay sql.NullString
	var assigneeActive sql.NullBool
	var overdue, isProjectAdmin, isMember bool
	var categoryID, categoryName string
	var imagesRaw, labelsRaw []byte
	var parentID, parentNumber, parentTitle, parentStatus string
	var childTotal, childPending, childInProgress, childPendingAcceptance, childCompleted, childCancelled int
	err := row.Scan(
		&task.ID, &task.ProjectID, &task.ProjectName, &task.ProjectArchived,
		&task.Number, &task.Title, &task.Description, &task.Priority, &task.Status, &categoryID, &categoryName, &dueAt,
		&task.Creator.ID, &task.Creator.Username, &task.Creator.DisplayName, &task.Creator.Active,
		&assigneeID, &assigneeUsername, &assigneeDisplay, &assigneeActive,
		&task.Version, &task.CreatedAt, &task.UpdatedAt, &overdue, &isProjectAdmin, &isMember, &imagesRaw, &labelsRaw,
		&parentID, &parentNumber, &parentTitle, &parentStatus,
		&childTotal, &childPending, &childInProgress, &childPendingAcceptance, &childCompleted, &childCancelled,
	)
	if err != nil {
		return Task{}, err
	}
	if categoryID != "" {
		task.Category = &TaskCategory{ID: categoryID, Name: categoryName}
	}
	if dueAt.Valid {
		due := dueAt.Time.UTC()
		task.DueAt = &due
	}
	if assigneeID.Valid {
		task.Assignee = &TaskUser{
			ID:          assigneeID.String,
			Username:    assigneeUsername.String,
			DisplayName: assigneeDisplay.String,
			Active:      assigneeActive.Valid && assigneeActive.Bool,
		}
	}
	task.Creator = TaskUser{ID: task.Creator.ID, Username: task.Creator.Username, DisplayName: task.Creator.DisplayName, Active: task.Creator.Active}
	task.CreatedAt = task.CreatedAt.UTC()
	task.UpdatedAt = task.UpdatedAt.UTC()
	task.Overdue = overdue
	if len(imagesRaw) > 0 {
		if err = json.Unmarshal(imagesRaw, &task.Images); err != nil {
			return Task{}, fmt.Errorf("decode task images: %w", err)
		}
	}
	if task.Images == nil {
		task.Images = make([]TaskImage, 0)
	}
	if len(labelsRaw) > 0 {
		if err = json.Unmarshal(labelsRaw, &task.Labels); err != nil {
			return Task{}, fmt.Errorf("decode task labels: %w", err)
		}
	}
	if task.Labels == nil {
		task.Labels = make([]TaskLabel, 0)
	}
	for i := range task.Images {
		task.Images[i].CreatedAt = task.Images[i].CreatedAt.UTC()
		task.Images[i].populateURLs()
	}
	if parentID != "" {
		task.ParentTask = &TaskParentRef{ID: parentID, Number: parentNumber, Title: parentTitle, Status: parentStatus}
	}
	task.SubtaskProgress = deriveSubtaskProgress(childTotal, childPending, childInProgress, childPendingAcceptance, childCompleted, childCancelled)
	manager := actorSystemAdmin || isProjectAdmin
	assignee := task.Assignee != nil && task.Assignee.ID == actorID
	creator := task.Creator.ID == actorID
	editor := manager || creator || assignee
	active := !task.ProjectArchived
	task.CanEdit = active && editor
	unassignedPending := task.Status == taskStatusPending && task.Assignee == nil
	task.CanAssign = active && unassignedPending && manager
	task.CanClaim = active && unassignedPending && isMember
	task.CanStart = active && assignee && isMember && task.Status == taskStatusPending
	task.CanSubmit = active && assignee && isMember && task.Status == taskStatusInProgress && task.SubtaskProgress.Remaining == 0
	task.CanTransfer = active && task.Assignee != nil && (task.Status == taskStatusPending || task.Status == taskStatusInProgress) && (assignee || manager)
	task.CanAccept = active && task.Status == taskStatusPendingAcceptance && (creator || manager)
	task.CanReject = task.CanAccept
	task.CanCancel = active && (task.Status == taskStatusPending || task.Status == taskStatusInProgress || task.Status == taskStatusPendingAcceptance) && (creator || manager) && task.SubtaskProgress.Remaining == 0
	task.CanReopen = active && (task.Status == taskStatusCompleted || task.Status == taskStatusCancelled) && (creator || manager) && !parentLocksSubtaskReopen(task)
	task.CanCreateSubtask = active && task.ParentTask == nil && (task.Status == taskStatusPending || task.Status == taskStatusInProgress) && (actorSystemAdmin || isMember)
	return task, nil
}

func deriveSubtaskProgress(total, pending, inProgress, pendingAcceptance, completed, cancelled int) SubtaskProgress {
	progress := SubtaskProgress{
		Total: total, Pending: pending, InProgress: inProgress, PendingAcceptance: pendingAcceptance,
		Completed: completed, Cancelled: cancelled, Effective: total - cancelled,
		Remaining: pending + inProgress + pendingAcceptance,
	}
	if progress.Effective > 0 {
		percent := int(math.Round(float64(completed) * 100 / float64(progress.Effective)))
		progress.Percent = &percent
	}
	return progress
}

func parentLocksSubtaskReopen(task Task) bool {
	return task.ParentTask != nil && (task.ParentTask.Status == taskStatusPendingAcceptance || task.ParentTask.Status == taskStatusCompleted)
}

func getTaskViewTx(ctx context.Context, tx *sql.Tx, actor projectActor, taskID string) (Task, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+taskSelectColumns+taskFromJoin+`
		WHERE t.id=$2::bigint AND ($3::boolean OR `+taskActiveMembershipJoin+`)`, actor.ID, taskID, actor.SystemAdmin)
	task, err := scanTaskView(row, actor.ID, actor.SystemAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return task, err
}

func ensureTaskAssigneeTx(ctx context.Context, tx *sql.Tx, projectID, userID string) error {
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT u.active FROM project_members pm JOIN users u ON u.id=pm.user_id WHERE pm.project_id=$1::bigint AND pm.user_id=$2::bigint`, projectID, userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
		return projectValidation("assignee_id", "负责人必须是本项目的有效成员。")
	}
	return err
}

func insertTaskHistoryTx(ctx context.Context, tx *sql.Tx, taskID, actorID, action string, details any) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	if raw == nil || string(raw) == "null" {
		raw = []byte("{}")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO task_history(task_id,actor_id,action,details) VALUES($1::bigint,$2::bigint,$3,$4::jsonb)`, taskID, actorID, action, string(raw))
	return err
}

// reassignTasksForRemovedMemberTx keeps unfinished work actionable when a
// project member is removed or an account is disabled. Pending and in-progress
// tasks return to the unassigned pending queue. Pending-acceptance tasks keep
// that status and move to another active project member (prefer an administrator).
func reassignTasksForRemovedMemberTx(ctx context.Context, tx *sql.Tx, actorID, memberID, projectID, reason string, handling unfinishedTaskHandling) ([]string, error) {
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return nil, err
	}
	var removedUsername, removedDisplayName string
	if err := tx.QueryRowContext(ctx, `SELECT username,display_name FROM users WHERE id=$1::bigint`, memberID).Scan(&removedUsername, &removedDisplayName); err != nil {
		return nil, err
	}
	var projectFilter any
	if projectID != "" {
		projectFilter = projectID
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id::text,t.project_id::text,t.task_number,t.title,t.status,t.created_by::text,t.version
		FROM tasks t
		WHERE t.assignee_id=$1::bigint AND t.status NOT IN ('completed','cancelled')
		  AND ($2::bigint IS NULL OR t.project_id=$2::bigint)
		ORDER BY t.id FOR UPDATE`, memberID, projectFilter)
	if err != nil {
		return nil, err
	}
	type taskRow struct {
		id, projectID, number, title, status, creatorID string
		version                                         int64
	}
	tasks := make([]taskRow, 0)
	for rows.Next() {
		var task taskRow
		if err = rows.Scan(&task.id, &task.projectID, &task.number, &task.title, &task.status, &task.creatorID, &task.version); err != nil {
			rows.Close()
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if handling.manual {
		known := make(map[string]struct{}, len(tasks))
		for _, task := range tasks {
			known[task.id] = struct{}{}
		}
		if len(handling.handoffs) != len(tasks) {
			return nil, ErrTaskConflict
		}
		for taskID := range handling.handoffs {
			if _, ok := known[taskID]; !ok {
				return nil, ErrTaskConflict
			}
		}
		for _, task := range tasks {
			if handling.handoffs[task.id].Version != task.version {
				return nil, ErrTaskConflict
			}
		}
	}
	recipients := make([]string, 0)
	for _, task := range tasks {
		newStatus := task.status
		newAssignee := ""
		var newAssigneeUsername, newAssigneeDisplayName string
		choice, manualChoice := handling.handoffs[task.id]
		explicit := choice.AssigneeID
		if handling.manual && manualChoice {
			if explicit == "" {
				if task.status == taskStatusPendingAcceptance {
					return nil, projectValidation("assignee_id", "待验收任务必须指定接替人，并保持待验收状态。")
				}
				newStatus = taskStatusPending
			} else {
				err = tx.QueryRowContext(ctx, `SELECT u.id::text,u.username,u.display_name FROM project_members pm
					JOIN users u ON u.id=pm.user_id AND u.active
					WHERE pm.project_id=$1::bigint AND pm.user_id=$2::bigint AND pm.user_id<>$3::bigint`, task.projectID, explicit, memberID).Scan(&newAssignee, &newAssigneeUsername, &newAssigneeDisplayName)
				if errors.Is(err, sql.ErrNoRows) {
					return nil, ErrTaskConflict
				}
				if err != nil {
					return nil, err
				}
				newStatus = task.status
			}
		} else if task.status == taskStatusPendingAcceptance {
			err = tx.QueryRowContext(ctx, `SELECT pm.user_id::text,u.username,u.display_name FROM project_members pm
				JOIN users u ON u.id=pm.user_id AND u.active
				WHERE pm.project_id=$1::bigint AND pm.user_id<>$2::bigint
				ORDER BY CASE WHEN pm.project_role='project_admin' THEN 0 ELSE 1 END,pm.user_id LIMIT 1`, task.projectID, memberID).Scan(&newAssignee, &newAssigneeUsername, &newAssigneeDisplayName)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, projectValidation("member_id", "待验收任务没有可接替的有效项目成员。")
			}
			if err != nil {
				return nil, err
			}
			newStatus = taskStatusPendingAcceptance
		} else {
			newStatus = taskStatusPending
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tasks SET assignee_id=NULLIF($1,'')::bigint,status=$2,version=version+1,updated_at=now() WHERE id=$3::bigint`, newAssignee, newStatus, task.id); err != nil {
			return nil, err
		}
		details := map[string]any{
			"removed_user_id":      memberID,
			"removed_username":     removedUsername,
			"removed_display_name": removedDisplayName,
			"from_status":          task.status,
			"to_status":            newStatus,
			"reason":               reason,
		}
		if handling.manual {
			details["assignment_mode"] = "manual"
		} else {
			details["assignment_mode"] = "automatic"
		}
		if newAssignee != "" {
			details["new_assignee_id"] = newAssignee
			details["new_assignee_username"] = newAssigneeUsername
			details["new_assignee_display_name"] = newAssigneeDisplayName
		}
		if err = insertTaskHistoryTx(ctx, tx, task.id, actorID, "task.member_removed", details); err != nil {
			return nil, err
		}
		if newAssignee != "" {
			updated, viewErr := getTaskViewTx(ctx, tx, actor, task.id)
			if viewErr != nil {
				return nil, viewErr
			}
			// Reuse ordinary transfer delivery so reminder deduplication and overdue
			// wording stay consistent with manual transfers. The leaving member must
			// never receive a message about their own removal.
			drafts, draftErr := taskActionNotificationDraftsTx(ctx, tx, actor, updated, "task.transferred", details, time.Now().UTC())
			if draftErr != nil {
				return nil, draftErr
			}
			eligibleDrafts := drafts[:0]
			for _, draft := range drafts {
				if draft.UserID == memberID {
					continue
				}
				eligible, eligibilityErr := activeTaskAssigneeTx(ctx, tx, task.projectID, draft.UserID)
				if eligibilityErr != nil {
					return nil, eligibilityErr
				}
				if eligible {
					eligibleDrafts = append(eligibleDrafts, draft)
				}
			}
			inserted, notifyErr := insertNotificationsTx(ctx, tx, eligibleDrafts)
			if notifyErr != nil {
				return nil, notifyErr
			}
			recipients = append(recipients, inserted...)
		} else {
			admins, adminErr := activeProjectAdminIDsTx(ctx, tx, task.projectID)
			if adminErr != nil {
				return nil, adminErr
			}
			drafts := make([]notificationDraft, 0, len(admins))
			for _, recipient := range admins {
				if recipient == actorID || recipient == memberID {
					continue
				}
				drafts = append(drafts, notificationDraft{
					UserID: recipient, Kind: "task.member_removed", ProjectID: task.projectID, TaskID: task.id,
					ActorID: actorID, Title: "任务已回到待分派",
					Body: fmt.Sprintf("原负责人 %s 离开项目后，任务 %s《%s》已回到待分派待处理。", removedDisplayName, task.number, task.title),
				})
			}
			inserted, notifyErr := insertNotificationsTx(ctx, tx, drafts)
			if notifyErr != nil {
				return nil, notifyErr
			}
			recipients = append(recipients, inserted...)
		}
	}
	return recipients, nil
}
func taskDueValue(value *time.Time) any {
	if value == nil {
		return nil
	}
	return *value
}

func activeTaskAssigneeTx(ctx context.Context, tx *sql.Tx, projectID, userID string) (bool, error) {
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_members pm JOIN users u ON u.id=pm.user_id AND u.active WHERE pm.project_id=$1::bigint AND pm.user_id=$2::bigint)`, projectID, userID).Scan(&active)
	return active, err
}

func taskProjectIDTx(ctx context.Context, tx *sql.Tx, taskID string) (string, error) {
	var projectID string
	err := tx.QueryRowContext(ctx, `SELECT project_id::text FROM tasks WHERE id=$1::bigint`, taskID).Scan(&projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return projectID, err
}

func lockTaskForMutationTx(ctx context.Context, tx *sql.Tx, actor projectActor, taskID string, requireManager bool) (Task, projectMembership, Project, error) {
	projectID, err := taskProjectIDTx(ctx, tx, taskID)
	if err != nil {
		return Task{}, projectMembership{}, Project{}, err
	}
	project, membership, err := projectAccessTx(ctx, tx, actor, projectID, requireManager, true)
	if err != nil {
		return Task{}, projectMembership{}, Project{}, err
	}
	var lockedID string
	if err = tx.QueryRowContext(ctx, `SELECT id::text FROM tasks WHERE id=$1::bigint FOR UPDATE`, taskID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, projectMembership{}, Project{}, ErrNotFound
		}
		return Task{}, projectMembership{}, Project{}, err
	}
	task, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return Task{}, projectMembership{}, Project{}, err
	}
	return task, membership, project, nil
}

func (s *Postgres) CreateTask(ctx context.Context, actorID, projectID string, input CreateTaskInput) (Task, error) {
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
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, false, true)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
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
	priority, message := normalizeTaskPriority(input.Priority, true)
	if message != "" {
		problems = append(problems, FieldError{Field: "priority", Message: message})
	}
	dueAt, message := normalizeTaskDueAt(input.DueAt)
	if message != "" {
		problems = append(problems, FieldError{Field: "due_at", Message: message})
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
	category, err := resolveTaskCategoryTx(ctx, tx, projectID, input.CategoryID)
	if err != nil {
		return Task{}, err
	}
	labels, err := resolveTaskLabelsTx(ctx, tx, projectID, input.LabelIDs)
	if err != nil {
		return Task{}, err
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
	err = tx.QueryRowContext(ctx, `INSERT INTO tasks(project_id,task_number,title,description,priority,status,due_at,created_by,assignee_id,category_id)
		VALUES($1::bigint,$2,$3,$4,$5,'pending',$6,$7::bigint,NULLIF($8,'')::bigint,NULLIF($9,'')::bigint)
		RETURNING id::text`, projectID, number, title, description, priority, dueParam, actor.ID, assigneeID, categoryParam).Scan(&taskID)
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
	createdDetails := map[string]any{"number": created.Number, "title": created.Title, "priority": created.Priority, "status": created.Status, "image_count": len(created.Images)}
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
	if created.Assignee != nil {
		if err = insertTaskHistoryTx(ctx, tx, taskID, actor.ID, "task.assigned", map[string]any{
			"assignee_id": created.Assignee.ID, "assignee_username": created.Assignee.Username,
			"assignee_display_name": created.Assignee.DisplayName, "mode": "initial",
		}); err != nil {
			return Task{}, err
		}
	}
	var notificationRecipients []string
	{
		if err = resetTaskReminderTx(ctx, tx, created.ID, created.DueAt); err != nil {
			return Task{}, err
		}
		drafts, notificationErr := taskCreatedNotificationDraftsTx(ctx, tx, actor, created, time.Now().UTC())
		if notificationErr != nil {
			return Task{}, notificationErr
		}
		notificationRecipients, err = insertNotificationsTx(ctx, tx, drafts)
		if err != nil {
			return Task{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	s.publishInbox(notificationRecipients)
	return created, nil
}

func (s *Postgres) GetTask(ctx context.Context, actorID, taskID string) (Task, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Task{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return Task{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Task{}, err
	}
	task, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return Task{}, err
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	return task, nil
}

func (s *Postgres) UpdateTask(ctx context.Context, actorID, taskID string, input UpdateTaskInput) (Task, error) {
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
	task, _, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if !task.CanEdit {
		return Task{}, ErrForbidden
	}
	if input.Version <= 0 {
		return Task{}, projectValidation("version", "必须提供有效的任务版本号。")
	}
	if input.Version != task.Version {
		return Task{}, ErrTaskConflict
	}
	if input.Title == nil && input.Description == nil && input.Priority == nil && !input.DueAt.Set && !input.CategoryID.Set && !input.LabelIDs.Set && input.ImageIDs == nil {
		return Task{}, projectValidation("request", "至少需要修改一个任务字段。")
	}

	problems := make([]FieldError, 0)
	newTitle := task.Title
	newDescription := task.Description
	newPriority := task.Priority
	newDueAt := task.DueAt
	newCategory := task.Category
	newLabels := task.Labels
	if input.Title != nil {
		var message string
		newTitle, message = normalizeTaskTitle(*input.Title)
		if message != "" {
			problems = append(problems, FieldError{Field: "title", Message: message})
		}
	}
	if input.Description != nil {
		var message string
		newDescription, message = normalizeTaskDescription(*input.Description)
		if message != "" {
			problems = append(problems, FieldError{Field: "description", Message: message})
		}
	}
	if input.Priority != nil {
		var message string
		newPriority, message = normalizeTaskPriority(*input.Priority, false)
		if message != "" {
			problems = append(problems, FieldError{Field: "priority", Message: message})
		}
	}
	if input.DueAt.Set {
		var message string
		newDueAt, message = normalizeTaskDueAt(input.DueAt.Value)
		if message != "" {
			problems = append(problems, FieldError{Field: "due_at", Message: message})
		}
	}
	if input.CategoryID.Set {
		newCategory, err = resolveTaskCategoryTx(ctx, tx, task.ProjectID, input.CategoryID.Value)
		if err != nil {
			return Task{}, err
		}
	}
	if input.LabelIDs.Set {
		newLabels, err = resolveTaskLabelsTx(ctx, tx, task.ProjectID, input.LabelIDs.Value)
		if err != nil {
			return Task{}, err
		}
	}
	if err = projectValidationList(problems); err != nil {
		return Task{}, err
	}

	dueChanged := false
	if input.DueAt.Set {
		if newDueAt == nil && task.DueAt != nil {
			dueChanged = true
		} else if newDueAt != nil && task.DueAt == nil {
			dueChanged = true
		} else if newDueAt != nil && task.DueAt != nil && !newDueAt.Equal(*task.DueAt) {
			dueChanged = true
		}
	}
	categoryChanged := false
	if input.CategoryID.Set {
		if (task.Category == nil) != (newCategory == nil) || (task.Category != nil && newCategory != nil && task.Category.ID != newCategory.ID) {
			categoryChanged = true
		}
	}
	labelsChanged := input.LabelIDs.Set && !sameTaskLabels(task.Labels, newLabels)
	changes := make(map[string]any)
	if newTitle != task.Title {
		changes["title"] = map[string]string{"from": task.Title, "to": newTitle}
	}
	if newDescription != task.Description {
		changes["description"] = map[string]string{"from": task.Description, "to": newDescription}
	}
	if newPriority != task.Priority {
		changes["priority"] = map[string]string{"from": task.Priority, "to": newPriority}
	}
	if dueChanged {
		changes["due_at"] = map[string]any{"from": taskDueValue(task.DueAt), "to": taskDueValue(newDueAt)}
	}
	if categoryChanged {
		changes["category"] = map[string]any{"from": categoryHistoryValue(task.Category), "to": categoryHistoryValue(newCategory)}
	}
	if labelsChanged {
		changes["labels"] = map[string]any{"from": taskLabelHistoryValue(task.Labels), "to": taskLabelHistoryValue(newLabels)}
	}
	imagesChanged := false
	if input.ImageIDs != nil {
		desired, normalizeErr := normalizeImageIDList(*input.ImageIDs, s.images.policy.MaxPerTask, "单个任务")
		if normalizeErr != nil {
			return Task{}, normalizeErr
		}
		desiredSet := make(map[string]struct{}, len(desired))
		for _, id := range desired {
			desiredSet[id] = struct{}{}
		}
		currentSet := make(map[string]struct{}, len(task.Images))
		for _, image := range task.Images {
			currentSet[image.ID] = struct{}{}
		}
		imagesChanged = len(currentSet) != len(desiredSet)
		if !imagesChanged {
			for id := range desiredSet {
				if _, exists := currentSet[id]; !exists {
					imagesChanged = true
					break
				}
			}
		}
		if imagesChanged {
			added, removed, attachErr := s.attachTaskImagesTx(ctx, tx, actor.ID, task.ProjectID, taskID, desired)
			if attachErr != nil {
				return Task{}, attachErr
			}
			changes["images"] = taskImageHistoryChange(added, removed)
		}
	}
	if newTitle == task.Title && newDescription == task.Description && newPriority == task.Priority && !dueChanged && !categoryChanged && !labelsChanged && !imagesChanged {
		if err = tx.Commit(); err != nil {
			return Task{}, err
		}
		return task, nil
	}
	var dueParam any
	if newDueAt != nil {
		dueParam = *newDueAt
	}
	var categoryParam any
	if newCategory != nil {
		categoryParam = newCategory.ID
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET title=$1,description=$2,priority=$3,due_at=$4,category_id=$5,version=version+1,updated_at=now()
		WHERE id=$6::bigint AND version=$7`, newTitle, newDescription, newPriority, dueParam, categoryParam, taskID, input.Version)
	if err != nil {
		return Task{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Task{}, err
	}
	if affected == 0 {
		return Task{}, ErrTaskConflict
	}
	if labelsChanged {
		if err = replaceTaskLabelsTx(ctx, tx, taskID, newLabels); err != nil {
			return Task{}, err
		}
	}
	if err = insertTaskHistoryTx(ctx, tx, taskID, actor.ID, "task.updated", map[string]any{"changes": changes}); err != nil {
		return Task{}, err
	}
	updated, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return Task{}, err
	}
	var notificationRecipients []string
	if dueChanged {
		if err = resetTaskReminderTx(ctx, tx, taskID, updated.DueAt); err != nil {
			return Task{}, err
		}
		drafts, notificationErr := taskAfterDueResetDraftsTx(ctx, tx, actor, updated, true, time.Now().UTC())
		if notificationErr != nil {
			return Task{}, notificationErr
		}
		notificationRecipients, err = insertNotificationsTx(ctx, tx, drafts)
		if err != nil {
			return Task{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	s.publishInbox(notificationRecipients)
	return updated, nil
}

func (s *Postgres) AssignTask(ctx context.Context, actorID, taskID string, input AssignTaskInput) (Task, error) {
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
	task, _, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, true)
	if err != nil {
		return Task{}, err
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if input.Version != nil {
		if *input.Version <= 0 {
			return Task{}, projectValidation("version", "必须提供有效的任务版本号。")
		}
		if *input.Version != task.Version {
			return Task{}, ErrTaskConflict
		}
	}
	assigneeID := strings.TrimSpace(input.AssigneeID)
	if !validUserID(assigneeID) {
		return Task{}, projectValidation("assignee_id", "负责人必须是本项目的有效成员。")
	}
	if task.Assignee != nil {
		return Task{}, ErrTaskAlreadyAssigned
	}
	if task.Status != taskStatusPending {
		return Task{}, ErrTaskNotAssignable
	}
	if err = ensureTaskAssigneeTx(ctx, tx, task.ProjectID, assigneeID); err != nil {
		return Task{}, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET assignee_id=$1::bigint,version=version+1,updated_at=now()
		WHERE id=$2::bigint AND version=$3 AND assignee_id IS NULL AND status='pending'`, assigneeID, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Task{}, err
	}
	if affected == 0 {
		return Task{}, ErrTaskAlreadyAssigned
	}
	updated, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return Task{}, err
	}
	if updated.Assignee == nil {
		return Task{}, errors.New("assigned task is missing assignee")
	}
	details := map[string]any{
		"assignee_id": updated.Assignee.ID, "assignee_username": updated.Assignee.Username,
		"assignee_display_name": updated.Assignee.DisplayName, "mode": "initial",
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.assigned", details)
}

func (s *Postgres) ClaimTask(ctx context.Context, actorID, taskID string, input ClaimTaskInput) (Task, error) {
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
	if membership.role == "" || !membership.active {
		return Task{}, ErrForbidden
	}
	if project.Archived {
		return Task{}, ErrProjectArchived
	}
	if input.Version != nil {
		if *input.Version <= 0 {
			return Task{}, projectValidation("version", "必须提供有效的任务版本号。")
		}
		if *input.Version != task.Version {
			return Task{}, ErrTaskConflict
		}
	}
	if task.Assignee != nil {
		return Task{}, ErrTaskAlreadyAssigned
	}
	if task.Status != taskStatusPending {
		return Task{}, ErrTaskNotAssignable
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET assignee_id=$1::bigint,version=version+1,updated_at=now()
		WHERE id=$2::bigint AND version=$3 AND assignee_id IS NULL AND status='pending'`, actor.ID, taskID, task.Version)
	if err != nil {
		return Task{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Task{}, err
	}
	if affected == 0 {
		return Task{}, ErrTaskAlreadyAssigned
	}
	updated, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return Task{}, err
	}
	if updated.Assignee == nil {
		return Task{}, errors.New("claimed task is missing assignee")
	}
	details := map[string]any{
		"assignee_id": updated.Assignee.ID, "assignee_username": updated.Assignee.Username,
		"assignee_display_name": updated.Assignee.DisplayName,
	}
	return s.finishTaskActionTx(ctx, tx, actor, taskID, "task.claimed", details)
}

func (s *Postgres) ListProjectTasks(ctx context.Context, actorID, projectID string, filter TaskFilter) (TaskPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return TaskPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return TaskPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskPage{}, err
	}
	if _, _, err = projectAccessTx(ctx, tx, actor, projectID, false, false); err != nil {
		return TaskPage{}, err
	}
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	args := []any{actor.ID, projectID}
	where := []string{"t.project_id=$2::bigint"}

	if filter.Status == "" {
		where = append(where, "t.status NOT IN ('completed','cancelled')")
	} else if filter.Status != "all" {
		if !validTaskStatus(filter.Status) {
			return TaskPage{}, ErrInvalidTaskFilter
		}
		args = append(args, filter.Status)
		where = append(where, fmt.Sprintf("t.status=$%d", len(args)))
	}
	if filter.Priority != "" {
		if !validTaskPriority(filter.Priority) {
			return TaskPage{}, ErrInvalidTaskFilter
		}
		args = append(args, filter.Priority)
		where = append(where, fmt.Sprintf("t.priority=$%d", len(args)))
	}
	if filter.Unassigned && strings.TrimSpace(filter.AssigneeID) != "" {
		return TaskPage{}, ErrInvalidTaskFilter
	}
	if filter.Unassigned {
		where = append(where, "t.assignee_id IS NULL")
	} else if value := strings.TrimSpace(filter.AssigneeID); value != "" {
		if !validUserID(value) {
			return TaskPage{}, ErrInvalidTaskFilter
		}
		args = append(args, value)
		where = append(where, fmt.Sprintf("t.assignee_id=$%d::bigint", len(args)))
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		args = append(args, query)
		where = append(where, fmt.Sprintf("POSITION(lower($%d) IN lower(t.title || ' ' || t.task_number)) > 0", len(args)))
	}
	where, args, err = appendTaskTaxonomyFilter(where, args, filter.CategoryID, filter.LabelIDs, filter.Uncategorized, filter.Unlabeled)
	if err != nil {
		return TaskPage{}, err
	}
	orderBy := "t.updated_at DESC,t.id DESC"
	switch filter.Sort {
	case "", "updated_desc":
	case "created_desc":
		orderBy = "t.created_at DESC,t.id DESC"
	case "due_asc":
		orderBy = "t.due_at ASC NULLS LAST,t.updated_at DESC,t.id DESC"
	case "priority_desc":
		orderBy = taskPriorityOrder("t.priority") + ",t.updated_at DESC,t.id DESC"
	default:
		return TaskPage{}, ErrInvalidTaskFilter
	}
	whereClause := strings.Join(where, " AND ")
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM tasks t WHERE $1::bigint IS NOT NULL AND `+whereClause, args...).Scan(&total); err != nil {
		return TaskPage{}, err
	}
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := tx.QueryContext(ctx, `SELECT `+taskSelectColumns+taskFromJoin+` WHERE `+whereClause+
		fmt.Sprintf(` ORDER BY %s LIMIT $%d OFFSET $%d`, orderBy, len(args)+1, len(args)+2), queryArgs...)
	if err != nil {
		return TaskPage{}, err
	}
	defer rows.Close()
	items := make([]Task, 0)
	for rows.Next() {
		item, scanErr := scanTaskView(rows, actor.ID, actor.SystemAdmin)
		if scanErr != nil {
			return TaskPage{}, scanErr
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return TaskPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskPage{}, err
	}
	return TaskPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *Postgres) ListMyTasks(ctx context.Context, actorID string, filter MyTaskFilter) (TaskPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return TaskPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return TaskPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskPage{}, err
	}
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	scope := filter.Scope
	if scope == "" {
		scope = "todo"
	}
	args := []any{actor.ID, actor.SystemAdmin}
	where := []string{"($2::boolean OR " + taskActiveMembershipJoin + ")"}
	scopeDefaultSort := "updated_desc"
	switch scope {
	case "todo":
		where = append(where, "t.assignee_id=$1::bigint AND t.status NOT IN ('completed','cancelled')")
		scopeDefaultSort = "todo_due"
	case "created":
		where = append(where, "t.created_by=$1::bigint")
	case "review":
		where = append(where, "t.status='pending_acceptance' AND (t.created_by=$1::bigint OR $2::boolean OR EXISTS(SELECT 1 FROM project_members rvpm JOIN users rvu ON rvu.id=rvpm.user_id AND rvu.active WHERE rvpm.project_id=t.project_id AND rvpm.user_id=$1::bigint AND rvpm.project_role='project_admin'))")
	default:
		return TaskPage{}, ErrInvalidTaskFilter
	}
	if filter.Status != "" {
		if filter.Status != "all" {
			if !validTaskStatus(filter.Status) {
				return TaskPage{}, ErrInvalidTaskFilter
			}
			args = append(args, filter.Status)
			where = append(where, fmt.Sprintf("t.status=$%d", len(args)))
		}
	}
	if filter.Priority != "" {
		if !validTaskPriority(filter.Priority) {
			return TaskPage{}, ErrInvalidTaskFilter
		}
		args = append(args, filter.Priority)
		where = append(where, fmt.Sprintf("t.priority=$%d", len(args)))
	}
	if value := strings.TrimSpace(filter.ProjectID); value != "" {
		if !validUserID(value) {
			return TaskPage{}, ErrInvalidTaskFilter
		}
		args = append(args, value)
		where = append(where, fmt.Sprintf("t.project_id=$%d::bigint", len(args)))
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		args = append(args, query)
		where = append(where, fmt.Sprintf("POSITION(lower($%d) IN lower(t.title || ' ' || t.task_number)) > 0", len(args)))
	}
	where, args, err = appendTaskTaxonomyFilter(where, args, filter.CategoryID, filter.LabelIDs, filter.Uncategorized, filter.Unlabeled)
	if err != nil {
		return TaskPage{}, err
	}
	sortMode := filter.Sort
	if sortMode == "" || sortMode == "default" {
		sortMode = scopeDefaultSort
	}
	orderBy := "t.updated_at DESC,t.id DESC"
	switch sortMode {
	case "updated_desc":
	case "created_desc":
		orderBy = "t.created_at DESC,t.id DESC"
	case "due_asc", "todo_due":
		orderBy = "CASE WHEN t.due_at IS NULL THEN 1 ELSE 0 END,t.due_at ASC," + taskPriorityOrder("t.priority") + ",t.updated_at DESC,t.id DESC"
	case "priority_desc":
		orderBy = taskPriorityOrder("t.priority") + ",t.updated_at DESC,t.id DESC"
	default:
		return TaskPage{}, ErrInvalidTaskFilter
	}
	whereClause := strings.Join(where, " AND ")
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM tasks t WHERE `+whereClause, args...).Scan(&total); err != nil {
		return TaskPage{}, err
	}
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := tx.QueryContext(ctx, `SELECT `+taskSelectColumns+taskFromJoin+` WHERE `+whereClause+
		fmt.Sprintf(` ORDER BY %s LIMIT $%d OFFSET $%d`, orderBy, len(args)+1, len(args)+2), queryArgs...)
	if err != nil {
		return TaskPage{}, err
	}
	defer rows.Close()
	items := make([]Task, 0)
	for rows.Next() {
		item, scanErr := scanTaskView(rows, actor.ID, actor.SystemAdmin)
		if scanErr != nil {
			return TaskPage{}, scanErr
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return TaskPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskPage{}, err
	}
	return TaskPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}
