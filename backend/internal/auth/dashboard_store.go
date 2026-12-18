package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"
)

const (
	dashboardDeadlineLimit = 8
	dashboardActivityLimit = 20
)

// DashboardOverview contains counts for active projects the current account can access.
// Status counts include finished tasks; unfinished counts only pending, in-progress and
// pending-acceptance work. MyReview follows the same review eligibility as my tasks.
type DashboardOverview struct {
	ProjectCount int                   `json:"project_count"`
	Unfinished   int                   `json:"unfinished"`
	MyTodo       int                   `json:"my_todo"`
	MyReview     int                   `json:"my_review"`
	Unassigned   int                   `json:"unassigned"`
	Overdue      int                   `json:"overdue"`
	DueSoon      int                   `json:"due_soon"`
	ByStatus     DashboardStatusCounts `json:"by_status"`
}

type DashboardStatusCounts struct {
	Pending           int `json:"pending"`
	InProgress        int `json:"in_progress"`
	PendingAcceptance int `json:"pending_acceptance"`
	Completed         int `json:"completed"`
	Cancelled         int `json:"cancelled"`
}

// DashboardTask is a compact task reference for opening the task detail view.
// Overdue distinguishes the two deadline lists; all due entries have DueAt set.
type DashboardTask struct {
	ID          string    `json:"id"`
	Number      string    `json:"number"`
	Title       string    `json:"title"`
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	Status      string    `json:"status"`
	Priority    string    `json:"priority"`
	DueAt       time.Time `json:"due_at"`
	Assignee    *TaskUser `json:"assignee"`
	Overdue     bool      `json:"overdue"`
}

// DashboardActivity includes only assignment and status/ownership workflow history.
// Details keeps the workflow-specific actor, status and note data already stored
// for task history, so clients can describe each event without guessing.
type DashboardActivity struct {
	ID            string          `json:"id"`
	TaskID        string          `json:"task_id"`
	TaskNumber    string          `json:"task_number"`
	TaskTitle     string          `json:"task_title"`
	ProjectID     string          `json:"project_id"`
	ProjectName   string          `json:"project_name"`
	ActorID       string          `json:"actor_id"`
	ActorUsername string          `json:"actor_username"`
	ActorName     string          `json:"actor_name"`
	Action        string          `json:"action"`
	Details       json.RawMessage `json:"details"`
	CreatedAt     time.Time       `json:"created_at"`
}

type Dashboard struct {
	GeneratedAt  time.Time           `json:"generated_at"`
	DueSoonUntil time.Time           `json:"due_soon_until"`
	Overview     DashboardOverview   `json:"overview"`
	DueSoon      []DashboardTask     `json:"due_soon"`
	Overdue      []DashboardTask     `json:"overdue"`
	Activity     []DashboardActivity `json:"activity"`
}

type DashboardStore interface {
	GetDashboard(context.Context, string) (Dashboard, error)
}

const dashboardVisibleTask = `p.archived=FALSE AND ($2::boolean OR EXISTS(
	SELECT 1 FROM project_members access_pm
	JOIN users access_u ON access_u.id=access_pm.user_id AND access_u.active
	WHERE access_pm.project_id=t.project_id AND access_pm.user_id=$1::bigint
))`

const dashboardUnfinished = `t.status NOT IN ('completed','cancelled')`

func dashboardTaskQuery(condition string) string {
	const order = `t.due_at ASC,t.id ASC`
	return `SELECT t.id::text,t.task_number,t.title,t.project_id::text,p.name,t.status,t.priority,t.due_at,
		au.id::text,au.username,au.display_name,au.active,
		(` + dashboardUnfinished + ` AND t.due_at < $3)
		FROM tasks t
		JOIN projects p ON p.id=t.project_id
		LEFT JOIN users au ON au.id=t.assignee_id
		WHERE ` + dashboardVisibleTask + ` AND ` + condition + `
		ORDER BY ` + order + ` LIMIT ` + strconv.Itoa(dashboardDeadlineLimit)
}

func scanDashboardTasks(rows *sql.Rows) ([]DashboardTask, error) {
	items := make([]DashboardTask, 0)
	for rows.Next() {
		var item DashboardTask
		var assigneeID, assigneeUsername, assigneeDisplay sql.NullString
		var assigneeActive sql.NullBool
		if err := rows.Scan(
			&item.ID, &item.Number, &item.Title, &item.ProjectID, &item.ProjectName,
			&item.Status, &item.Priority, &item.DueAt,
			&assigneeID, &assigneeUsername, &assigneeDisplay, &assigneeActive, &item.Overdue,
		); err != nil {
			return nil, err
		}
		item.DueAt = item.DueAt.UTC()
		if assigneeID.Valid {
			item.Assignee = &TaskUser{
				ID: assigneeID.String, Username: assigneeUsername.String,
				DisplayName: assigneeDisplay.String, Active: assigneeActive.Valid && assigneeActive.Bool,
			}
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// GetDashboard builds all dashboard sections from one repeatable-read snapshot. It
// applies the same active membership and system-administrator rules as task lists.
// Archived projects are excluded from counts, deadline lists and activity.
func (s *Postgres) GetDashboard(ctx context.Context, actorID string) (Dashboard, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Dashboard{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Dashboard{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return Dashboard{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Dashboard{}, err
	}

	result := Dashboard{
		Overview: DashboardOverview{ByStatus: DashboardStatusCounts{}},
		DueSoon:  make([]DashboardTask, 0),
		Overdue:  make([]DashboardTask, 0),
		Activity: make([]DashboardActivity, 0),
	}
	if err = tx.QueryRowContext(ctx, `SELECT now(),now()+interval '24 hours'`).Scan(&result.GeneratedAt, &result.DueSoonUntil); err != nil {
		return Dashboard{}, err
	}
	result.GeneratedAt = result.GeneratedAt.UTC()
	result.DueSoonUntil = result.DueSoonUntil.UTC()

	// All counts come from the same visibility predicate as the task and history
	// lists. The actor's active membership is checked again inside the snapshot.
	if err = tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM projects p WHERE p.archived=FALSE AND ($2::boolean OR EXISTS(
			SELECT 1 FROM project_members pm JOIN users u ON u.id=pm.user_id AND u.active
			WHERE pm.project_id=p.id AND pm.user_id=$1::bigint))),
		count(*) FILTER (WHERE t.status='pending'),
		count(*) FILTER (WHERE t.status='in_progress'),
		count(*) FILTER (WHERE t.status='pending_acceptance'),
		count(*) FILTER (WHERE t.status='completed'),
		count(*) FILTER (WHERE t.status='cancelled'),
		count(*) FILTER (WHERE `+dashboardUnfinished+` AND t.assignee_id=$1::bigint),
		count(*) FILTER (WHERE t.status='pending_acceptance' AND (t.created_by=$1::bigint OR $2::boolean OR EXISTS(
			SELECT 1 FROM project_members review_pm JOIN users review_u ON review_u.id=review_pm.user_id AND review_u.active
			WHERE review_pm.project_id=t.project_id AND review_pm.user_id=$1::bigint AND review_pm.project_role='project_admin'))),
		count(*) FILTER (WHERE `+dashboardUnfinished+` AND t.assignee_id IS NULL),
		count(*) FILTER (WHERE `+dashboardUnfinished+` AND t.due_at < $3),
		count(*) FILTER (WHERE `+dashboardUnfinished+` AND t.due_at >= $3 AND t.due_at <= $4)
		FROM tasks t JOIN projects p ON p.id=t.project_id
		WHERE `+dashboardVisibleTask, actor.ID, actor.SystemAdmin, result.GeneratedAt, result.DueSoonUntil,
	).Scan(
		&result.Overview.ProjectCount,
		&result.Overview.ByStatus.Pending,
		&result.Overview.ByStatus.InProgress,
		&result.Overview.ByStatus.PendingAcceptance,
		&result.Overview.ByStatus.Completed,
		&result.Overview.ByStatus.Cancelled,
		&result.Overview.MyTodo,
		&result.Overview.MyReview,
		&result.Overview.Unassigned,
		&result.Overview.Overdue,
		&result.Overview.DueSoon,
	); err != nil {
		return Dashboard{}, err
	}
	statuses := &result.Overview.ByStatus
	result.Overview.Unfinished = statuses.Pending + statuses.InProgress + statuses.PendingAcceptance

	dueSoonRows, err := tx.QueryContext(ctx, dashboardTaskQuery(
		dashboardUnfinished+` AND t.due_at >= $3 AND t.due_at <= $4`,
	), actor.ID, actor.SystemAdmin, result.GeneratedAt, result.DueSoonUntil)
	if err != nil {
		return Dashboard{}, err
	}
	result.DueSoon, err = scanDashboardTasks(dueSoonRows)
	_ = dueSoonRows.Close()
	if err != nil {
		return Dashboard{}, err
	}

	overdueRows, err := tx.QueryContext(ctx, dashboardTaskQuery(
		dashboardUnfinished+` AND t.due_at < $3`,
	), actor.ID, actor.SystemAdmin, result.GeneratedAt)
	if err != nil {
		return Dashboard{}, err
	}
	result.Overdue, err = scanDashboardTasks(overdueRows)
	_ = overdueRows.Close()
	if err != nil {
		return Dashboard{}, err
	}

	activityRows, err := tx.QueryContext(ctx, `SELECT
		h.id::text,h.task_id::text,t.task_number,t.title,t.project_id::text,p.name,
		h.actor_id::text,u.username,u.display_name,h.action,h.details,h.created_at
		FROM task_history h
		JOIN tasks t ON t.id=h.task_id
		JOIN projects p ON p.id=t.project_id
		JOIN users u ON u.id=h.actor_id
		WHERE `+dashboardVisibleTask+`
		AND h.action IN ('task.assigned','task.claimed','task.transferred','task.member_removed',
			'task.started','task.submitted','task.accepted','task.rejected','task.cancelled','task.reopened')
		ORDER BY h.created_at DESC,h.id DESC LIMIT $3`, actor.ID, actor.SystemAdmin, dashboardActivityLimit)
	if err != nil {
		return Dashboard{}, err
	}
	for activityRows.Next() {
		var item DashboardActivity
		var details []byte
		if err = activityRows.Scan(
			&item.ID, &item.TaskID, &item.TaskNumber, &item.TaskTitle, &item.ProjectID, &item.ProjectName,
			&item.ActorID, &item.ActorUsername, &item.ActorName, &item.Action, &details, &item.CreatedAt,
		); err != nil {
			_ = activityRows.Close()
			return Dashboard{}, err
		}
		if len(details) == 0 {
			details = []byte("{}")
		}
		item.Details = append(json.RawMessage(nil), details...)
		item.CreatedAt = item.CreatedAt.UTC()
		result.Activity = append(result.Activity, item)
	}
	if err = activityRows.Err(); err != nil {
		_ = activityRows.Close()
		return Dashboard{}, err
	}
	if err = activityRows.Close(); err != nil {
		return Dashboard{}, err
	}
	if err = tx.Commit(); err != nil {
		return Dashboard{}, err
	}
	return result, nil
}

var _ DashboardStore = (*Postgres)(nil)
