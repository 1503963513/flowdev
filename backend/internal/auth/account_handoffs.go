package auth

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

const maxDisableTaskHandoffs = 5000

// DisableTaskAssignment is one explicit successor choice in a disable request.
// An empty AssigneeID returns ordinary pending/in-progress work to the
// unassigned queue. Pending-acceptance tasks require a successor.
type DisableTaskAssignment struct {
	TaskID     string `json:"task_id"`
	Version    int64  `json:"version"`
	AssigneeID string `json:"assignee_id"`
}

// DisableUserOptions controls how unfinished tasks are handled when an
// administrator disables an account. An omitted policy uses automatic
// handling; providing assignments selects manual all-or-nothing handling.
type DisableUserOptions struct {
	TaskPolicy  string                  `json:"task_policy,omitempty"`
	Assignments []DisableTaskAssignment `json:"assignments,omitempty"`
}

// DisableImpactTask describes one unfinished task that must be resolved before
// the target account can be disabled.
type DisableImpactTask struct {
	ID               string     `json:"id"`
	Number           string     `json:"number"`
	ProjectID        string     `json:"project_id"`
	ProjectName      string     `json:"project_name"`
	ProjectArchived  bool       `json:"project_archived"`
	Title            string     `json:"title"`
	Status           string     `json:"status"`
	Version          int64      `json:"version"`
	Priority         string     `json:"priority"`
	DueAt            *time.Time `json:"due_at"`
	Overdue          bool       `json:"overdue"`
	RequiresAssignee bool       `json:"requires_assignee"`
	Candidates       []TaskUser `json:"candidates"`
}

// DisableImpact is the preview shown before disabling an account.
type DisableImpact struct {
	Tasks []DisableImpactTask `json:"tasks"`
}

type unfinishedTaskHandling struct {
	manual   bool
	handoffs map[string]DisableTaskAssignment
}

func normalizeUnfinishedTaskHandling(options DisableUserOptions) (unfinishedTaskHandling, error) {
	policy := strings.TrimSpace(options.TaskPolicy)
	hasAssignments := options.Assignments != nil
	handling := unfinishedTaskHandling{}
	switch policy {
	case "":
		handling.manual = hasAssignments
	case "auto":
		if hasAssignments {
			return handling, projectValidation("task_policy", "自动处理模式不能同时提供逐项任务交接。")
		}
	case "manual":
		if !hasAssignments {
			return handling, projectValidation("assignments", "逐项处理模式必须提供任务交接清单。")
		}
		handling.manual = true
	default:
		return handling, projectValidation("task_policy", "停用任务处理策略无效。")
	}
	if !handling.manual {
		return handling, nil
	}
	if len(options.Assignments) > maxDisableTaskHandoffs {
		return handling, projectValidation("assignments", "任务交接清单超过允许数量。")
	}
	handling.handoffs = make(map[string]DisableTaskAssignment, len(options.Assignments))
	for _, assignment := range options.Assignments {
		taskID := strings.TrimSpace(assignment.TaskID)
		if !validUserID(taskID) {
			return handling, projectValidation("assignments", "任务交接清单包含无效的任务标识。")
		}
		if _, exists := handling.handoffs[taskID]; exists {
			return handling, projectValidation("assignments", "任务交接清单不能重复包含同一任务。")
		}
		if assignment.Version < 1 {
			return handling, projectValidation("version", "必须提供有效的任务版本号。")
		}
		assigneeID := strings.TrimSpace(assignment.AssigneeID)
		if assigneeID != "" && !validUserID(assigneeID) {
			return handling, projectValidation("assignee_id", "接替人必须是任务所属项目的有效成员。")
		}
		assignment.AssigneeID = assigneeID
		handling.handoffs[taskID] = assignment
	}
	return handling, nil
}

// GetDisableImpact lists the unfinished work owned by the target account and
// the valid replacements available in each task's project.
func (s *Postgres) GetDisableImpact(ctx context.Context, actorID, userID string) (DisableImpact, error) {
	if !validUserID(actorID) || !validUserID(userID) {
		return DisableImpact{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return DisableImpact{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return DisableImpact{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return DisableImpact{}, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return DisableImpact{}, err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1::bigint)`, userID).Scan(&exists); err != nil {
		return DisableImpact{}, err
	}
	if !exists {
		return DisableImpact{}, ErrNotFound
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id::text,t.task_number,t.project_id::text,p.name,p.archived,t.title,t.status,t.version,t.priority,t.due_at,
			(t.due_at IS NOT NULL AND t.due_at < now())
		FROM tasks t JOIN projects p ON p.id=t.project_id
		WHERE t.assignee_id=$1::bigint AND t.status NOT IN ('completed','cancelled')
		ORDER BY p.name,p.id,t.due_at NULLS LAST,t.id`, userID)
	if err != nil {
		return DisableImpact{}, err
	}
	tasks := make([]DisableImpactTask, 0)
	for rows.Next() {
		var task DisableImpactTask
		var due sql.NullTime
		if err = rows.Scan(&task.ID, &task.Number, &task.ProjectID, &task.ProjectName, &task.ProjectArchived, &task.Title, &task.Status, &task.Version, &task.Priority, &due, &task.Overdue); err != nil {
			rows.Close()
			return DisableImpact{}, err
		}
		if due.Valid {
			value := due.Time.UTC()
			task.DueAt = &value
		}
		task.RequiresAssignee = task.Status == taskStatusPendingAcceptance
		task.Candidates = make([]TaskUser, 0)
		tasks = append(tasks, task)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return DisableImpact{}, err
	}
	rows.Close()
	if len(tasks) == 0 {
		if err = tx.Commit(); err != nil {
			return DisableImpact{}, err
		}
		return DisableImpact{Tasks: tasks}, nil
	}
	memberRows, err := tx.QueryContext(ctx, `SELECT pm.project_id::text,u.id::text,u.username,u.display_name,u.active
		FROM project_members pm JOIN users u ON u.id=pm.user_id AND u.active
		WHERE pm.user_id<>$1::bigint
		  AND EXISTS(SELECT 1 FROM tasks t WHERE t.project_id=pm.project_id AND t.assignee_id=$1::bigint AND t.status NOT IN ('completed','cancelled'))
		ORDER BY pm.project_id,CASE pm.project_role WHEN 'project_admin' THEN 0 ELSE 1 END,u.display_name,u.id`, userID)
	if err != nil {
		return DisableImpact{}, err
	}
	eligible := make(map[string][]TaskUser)
	for memberRows.Next() {
		var projectID string
		var member TaskUser
		if err = memberRows.Scan(&projectID, &member.ID, &member.Username, &member.DisplayName, &member.Active); err != nil {
			memberRows.Close()
			return DisableImpact{}, err
		}
		eligible[projectID] = append(eligible[projectID], member)
	}
	if err = memberRows.Err(); err != nil {
		memberRows.Close()
		return DisableImpact{}, err
	}
	memberRows.Close()
	for index := range tasks {
		if members, ok := eligible[tasks[index].ProjectID]; ok {
			tasks[index].Candidates = members
		}
	}
	if err = tx.Commit(); err != nil {
		return DisableImpact{}, err
	}
	return DisableImpact{Tasks: tasks}, nil
}
