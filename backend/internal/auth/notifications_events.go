package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"
)

const taskDueReminderLockKey int64 = 781032157

type taskReminderState struct {
	dueAt    time.Time
	leadSent bool
	dueSent  bool
	exists   bool
}

type dueTaskCandidate struct {
	id         string
	projectID  string
	number     string
	title      string
	dueAt      time.Time
	assigneeID string
	hasRow     bool
	rowDueAt   time.Time
	leadSent   bool
	dueSent    bool
}

func (c dueTaskCandidate) task() Task {
	task := Task{ID: c.id, ProjectID: c.projectID, Number: c.number, Title: c.title}
	due := c.dueAt.UTC()
	task.DueAt = &due
	if c.assigneeID != "" {
		task.Assignee = &TaskUser{ID: c.assigneeID}
	}
	return task
}

func taskReminderStateTx(ctx context.Context, tx *sql.Tx, taskID string) (taskReminderState, error) {
	var state taskReminderState
	var due time.Time
	err := tx.QueryRowContext(ctx, `SELECT due_at,lead_sent,due_sent FROM task_due_reminders WHERE task_id=$1::bigint`, taskID).Scan(&due, &state.leadSent, &state.dueSent)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.exists = true
	state.dueAt = due.UTC()
	return state, nil
}

func resetTaskReminderTx(ctx context.Context, tx *sql.Tx, taskID string, dueAt *time.Time) error {
	if dueAt == nil {
		_, err := tx.ExecContext(ctx, `DELETE FROM task_due_reminders WHERE task_id=$1::bigint`, taskID)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO task_due_reminders(task_id,due_at,lead_sent,due_sent)
		VALUES($1::bigint,$2,FALSE,FALSE)
		ON CONFLICT(task_id) DO UPDATE SET due_at=EXCLUDED.due_at,lead_sent=FALSE,due_sent=FALSE,updated_at=now()`, taskID, dueAt.UTC())
	return err
}

func markTaskReminderTx(ctx context.Context, tx *sql.Tx, taskID string, lead, due bool) error {
	_, err := tx.ExecContext(ctx, `UPDATE task_due_reminders
		SET lead_sent=(lead_sent OR $2),due_sent=(due_sent OR $3),updated_at=now()
		WHERE task_id=$1::bigint`, taskID, lead, due)
	return err
}

func taskDraft(task Task, userID, actorID, kind, title, body string) notificationDraft {
	return notificationDraft{
		UserID: userID, Kind: kind, ProjectID: task.ProjectID, TaskID: task.ID,
		ActorID: actorID, Title: title, Body: body,
	}
}

func appendTaskDrafts(drafts []notificationDraft, task Task, recipientIDs []string, actorID, kind, title, body string) []notificationDraft {
	for _, userID := range recipientIDs {
		if userID == "" || userID == actorID {
			continue
		}
		drafts = append(drafts, taskDraft(task, userID, actorID, kind, title, body))
	}
	return drafts
}

func activeProjectAdminIDsTx(ctx context.Context, tx *sql.Tx, projectID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT u.id::text FROM project_members pm
		JOIN users u ON u.id=pm.user_id AND u.active
		WHERE pm.project_id=$1::bigint AND pm.project_role='project_admin'
		ORDER BY u.id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// deadlineRecipientsTx sends reminders to the current effective assignee. For
// an unassigned task every active project administrator receives the reminder.
func deadlineRecipientsTx(ctx context.Context, tx *sql.Tx, task Task) ([]string, error) {
	if task.Assignee != nil && task.Assignee.ID != "" {
		var effective bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_members pm
			JOIN users u ON u.id=pm.user_id AND u.active
			WHERE pm.project_id=$1::bigint AND pm.user_id=$2::bigint)`, task.ProjectID, task.Assignee.ID).Scan(&effective); err != nil {
			return nil, err
		}
		if effective {
			return []string{task.Assignee.ID}, nil
		}
	}
	return activeProjectAdminIDsTx(ctx, tx, task.ProjectID)
}

func assignmentDueSuffix(due *time.Time, now time.Time, leadAlreadySent bool) (suffix string, markLead, markDue bool) {
	if due == nil {
		return "", false, false
	}
	dueTime := due.UTC()
	if !dueTime.After(now) {
		return " 该任务已超期，请尽快处理。", true, true
	}
	if !dueTime.After(now.Add(24 * time.Hour)) {
		if !leadAlreadySent {
			return " 距离截止不足 24 小时，请及时处理。", true, false
		}
	}
	return "", false, false
}

func taskCreatedNotificationDraftsTx(ctx context.Context, tx *sql.Tx, actor projectActor, task Task, now time.Time) ([]notificationDraft, error) {
	now = now.UTC()
	drafts := make([]notificationDraft, 0)
	overdue := false
	near := false
	if task.DueAt != nil {
		due := task.DueAt.UTC()
		overdue = !due.After(now)
		near = !overdue && !due.After(now.Add(24*time.Hour))
	}
	if task.Assignee != nil {
		if task.Assignee.ID != actor.ID {
			suffix, _, _ := assignmentDueSuffix(task.DueAt, now, false)
			body := fmt.Sprintf("%s 将任务 %s《%s》分派给你。%s", actor.DisplayName, task.Number, task.Title, suffix)
			drafts = append(drafts, taskDraft(task, task.Assignee.ID, actor.ID, "task.assigned", "新任务分派", body))
		}
		if overdue {
			if task.Assignee.ID != actor.ID {
				body := fmt.Sprintf("任务 %s《%s》已超期，请尽快处理。", task.Number, task.Title)
				drafts = append(drafts, taskDraft(task, task.Assignee.ID, actor.ID, "task.overdue", "任务已超期", body))
			}
			if err := markTaskReminderTx(ctx, tx, task.ID, true, true); err != nil {
				return nil, err
			}
		} else if near {
			if err := markTaskReminderTx(ctx, tx, task.ID, true, false); err != nil {
				return nil, err
			}
		}
		if task.DueAt == nil {
			return drafts, nil
		}
		return drafts, nil
	}
	if task.DueAt == nil {
		return drafts, nil
	}
	recipients, err := activeProjectAdminIDsTx(ctx, tx, task.ProjectID)
	if err != nil {
		return nil, err
	}
	if overdue {
		body := fmt.Sprintf("任务 %s《%s》已超期，请尽快处理。", task.Number, task.Title)
		drafts = appendTaskDrafts(drafts, task, recipients, actor.ID, "task.overdue", "任务已超期", body)
		if err = markTaskReminderTx(ctx, tx, task.ID, true, true); err != nil {
			return nil, err
		}
	} else if near {
		body := fmt.Sprintf("任务 %s《%s》将在 24 小时内到期，请及时处理。", task.Number, task.Title)
		drafts = appendTaskDrafts(drafts, task, recipients, actor.ID, "task.due_soon", "任务临近截止", body)
		if err = markTaskReminderTx(ctx, tx, task.ID, true, false); err != nil {
			return nil, err
		}
	}
	return drafts, nil
}

func dueChangedRecipient(task Task, actorID string) string {
	if task.Assignee == nil {
		return ""
	}
	if task.Assignee.ID == actorID {
		return task.Creator.ID
	}
	return task.Assignee.ID
}

// taskAfterDueResetDraftsTx is called after task_due_reminders has been reset
// to the final due time. It emits the due-change message (when requested) and
// the immediate near/overdue reminder for the new deadline. Those messages are
// intentionally separate; only a newly assigned task merges a near reminder
// into its assignment message.
func taskAfterDueResetDraftsTx(ctx context.Context, tx *sql.Tx, actor projectActor, task Task, includeDueChanged bool, now time.Time) ([]notificationDraft, error) {
	now = now.UTC()
	drafts := make([]notificationDraft, 0)
	if includeDueChanged {
		recipient := dueChangedRecipient(task, actor.ID)
		if recipient != "" && recipient != actor.ID {
			body := fmt.Sprintf("%s 修改了任务 %s《%s》的截止时间。", actor.DisplayName, task.Number, task.Title)
			if task.DueAt == nil {
				body = fmt.Sprintf("%s 清除了任务 %s《%s》的截止时间。", actor.DisplayName, task.Number, task.Title)
			}
			drafts = append(drafts, taskDraft(task, recipient, actor.ID, "task.due_changed", "任务截止时间已变更", body))
		}
	}
	if task.DueAt == nil {
		return drafts, nil
	}
	due := task.DueAt.UTC()
	if !due.After(now) {
		recipients, err := deadlineRecipientsTx(ctx, tx, task)
		if err != nil {
			return nil, err
		}
		body := fmt.Sprintf("任务 %s《%s》已超期，请尽快处理。", task.Number, task.Title)
		drafts = appendTaskDrafts(drafts, task, recipients, actor.ID, "task.overdue", "任务已超期", body)
		if err = markTaskReminderTx(ctx, tx, task.ID, true, true); err != nil {
			return nil, err
		}
	} else if !due.After(now.Add(24 * time.Hour)) {
		recipients, err := deadlineRecipientsTx(ctx, tx, task)
		if err != nil {
			return nil, err
		}
		body := fmt.Sprintf("任务 %s《%s》将在 24 小时内到期，请及时处理。", task.Number, task.Title)
		drafts = appendTaskDrafts(drafts, task, recipients, actor.ID, "task.due_soon", "任务临近截止", body)
		if err = markTaskReminderTx(ctx, tx, task.ID, true, false); err != nil {
			return nil, err
		}
	}
	return drafts, nil
}

func reopenedDueChanged(details any, finalDue *time.Time) bool {
	values, ok := details.(map[string]any)
	if !ok {
		return false
	}
	dueChange, ok := values["due_at"].(map[string]any)
	if !ok {
		return false
	}
	var previous *time.Time
	if value, ok := dueChange["from"].(time.Time); ok {
		copy := value.UTC()
		previous = &copy
	}
	if previous == nil || finalDue == nil {
		return previous != nil || finalDue != nil
	}
	return !previous.Equal(*finalDue)
}

func taskActionNotificationDraftsTx(ctx context.Context, tx *sql.Tx, actor projectActor, task Task, action string, details any, now time.Time) ([]notificationDraft, error) {
	now = now.UTC()
	drafts := make([]notificationDraft, 0)
	switch action {
	case "task.assigned":
		if task.Assignee == nil || task.Assignee.ID == actor.ID {
			return drafts, nil
		}
		state, err := taskReminderStateTx(ctx, tx, task.ID)
		if err != nil {
			return nil, err
		}
		if task.DueAt != nil && (!state.exists || !state.dueAt.Equal(derefTime(task.DueAt))) {
			if err = resetTaskReminderTx(ctx, tx, task.ID, task.DueAt); err != nil {
				return nil, err
			}
			state = taskReminderState{exists: true, dueAt: task.DueAt.UTC()}
		}
		leadSent := state.exists && state.dueAt.Equal(derefTime(task.DueAt)) && state.leadSent
		suffix, markLead, markDue := assignmentDueSuffix(task.DueAt, now, leadSent)
		body := fmt.Sprintf("%s 将任务 %s《%s》分派给你。%s", actor.DisplayName, task.Number, task.Title, suffix)
		drafts = append(drafts, taskDraft(task, task.Assignee.ID, actor.ID, "task.assigned", "新任务分派", body))
		if task.DueAt != nil && (markLead || markDue) {
			if err = markTaskReminderTx(ctx, tx, task.ID, markLead, markDue); err != nil {
				return nil, err
			}
		}
	case "task.unassigned":
		if task.Creator.ID != actor.ID {
			body := fmt.Sprintf("%s 清除了任务 %s《%s》的负责人。", actor.DisplayName, task.Number, task.Title)
			drafts = append(drafts, taskDraft(task, task.Creator.ID, actor.ID, "task.unassigned", "任务负责人已清除", body))
		}
	case "task.transferred":
		if task.Assignee == nil {
			return drafts, nil
		}
		target := task.Assignee
		if target.ID != actor.ID {
			state, err := taskReminderStateTx(ctx, tx, task.ID)
			if err != nil {
				return nil, err
			}
			if task.DueAt != nil && (!state.exists || !state.dueAt.Equal(derefTime(task.DueAt))) {
				if err = resetTaskReminderTx(ctx, tx, task.ID, task.DueAt); err != nil {
					return nil, err
				}
				state = taskReminderState{exists: true, dueAt: task.DueAt.UTC()}
			}
			leadSent := state.exists && state.dueAt.Equal(derefTime(task.DueAt)) && state.leadSent
			suffix, markLead, markDue := assignmentDueSuffix(task.DueAt, now, leadSent)
			body := fmt.Sprintf("%s 将任务 %s《%s》转派给你。%s", actor.DisplayName, task.Number, task.Title, suffix)
			drafts = append(drafts, taskDraft(task, target.ID, actor.ID, "task.transferred", "任务已转派给你", body))
			if task.DueAt != nil && (markLead || markDue) {
				if err = markTaskReminderTx(ctx, tx, task.ID, markLead, markDue); err != nil {
					return nil, err
				}
			}
		}
		if task.Creator.ID != actor.ID && task.Creator.ID != target.ID {
			body := fmt.Sprintf("%s 将任务 %s《%s》转派给 %s。", actor.DisplayName, task.Number, task.Title, target.DisplayName)
			drafts = append(drafts, taskDraft(task, task.Creator.ID, actor.ID, "task.transferred", "任务已转派", body))
		}
	case "task.claimed":
		if task.Creator.ID != actor.ID {
			body := fmt.Sprintf("%s 认领了任务 %s《%s》。", actor.DisplayName, task.Number, task.Title)
			drafts = append(drafts, taskDraft(task, task.Creator.ID, actor.ID, "task.claimed", "任务已被认领", body))
		}
	case "task.submitted":
		if task.Creator.ID != actor.ID {
			body := fmt.Sprintf("%s 提交了任务 %s《%s》的验收。", actor.DisplayName, task.Number, task.Title)
			drafts = append(drafts, taskDraft(task, task.Creator.ID, actor.ID, "task.submitted", "任务待验收", body))
		}
	case "task.accepted":
		if task.Assignee != nil && task.Assignee.ID != actor.ID {
			body := fmt.Sprintf("%s 验收通过了任务 %s《%s》。", actor.DisplayName, task.Number, task.Title)
			drafts = append(drafts, taskDraft(task, task.Assignee.ID, actor.ID, "task.accepted", "任务已验收通过", body))
		}
	case "task.rejected":
		if task.Assignee != nil && task.Assignee.ID != actor.ID {
			body := fmt.Sprintf("%s 退回了任务 %s《%s》，请继续处理。", actor.DisplayName, task.Number, task.Title)
			drafts = append(drafts, taskDraft(task, task.Assignee.ID, actor.ID, "task.rejected", "任务被退回", body))
		}
	case "task.cancelled":
		recipients := []string{task.Creator.ID}
		if task.Assignee != nil {
			recipients = append(recipients, task.Assignee.ID)
		}
		body := fmt.Sprintf("%s 取消了任务 %s《%s》。", actor.DisplayName, task.Number, task.Title)
		drafts = appendTaskDrafts(drafts, task, recipients, actor.ID, "task.cancelled", "任务已取消", body)
	case "task.reopened":
		if err := resetTaskReminderTx(ctx, tx, task.ID, task.DueAt); err != nil {
			return nil, err
		}
		recipients := []string{task.Creator.ID}
		if task.Assignee != nil {
			recipients = append(recipients, task.Assignee.ID)
		}
		body := fmt.Sprintf("%s 重新打开了任务 %s《%s》。", actor.DisplayName, task.Number, task.Title)
		drafts = appendTaskDrafts(drafts, task, recipients, actor.ID, "task.reopened", "任务已重新打开", body)
		dueDrafts, err := taskAfterDueResetDraftsTx(ctx, tx, actor, task, reopenedDueChanged(details, task.DueAt), now)
		if err != nil {
			return nil, err
		}
		drafts = append(drafts, dueDrafts...)
	}
	return drafts, nil
}

func derefTime(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return value.UTC()
}

func (s *Postgres) prepareTaskActionNotificationsTx(ctx context.Context, tx *sql.Tx, actor projectActor, task Task, action string, details any, now time.Time) ([]string, error) {
	drafts, err := taskActionNotificationDraftsTx(ctx, tx, actor, task, action, details, now)
	if err != nil {
		return nil, err
	}
	return insertNotificationsTx(ctx, tx, drafts)
}

func commentNotificationDrafts(actor projectActor, task Task) []notificationDraft {
	recipients := []string{task.Creator.ID}
	if task.Assignee != nil {
		recipients = append(recipients, task.Assignee.ID)
	}
	body := fmt.Sprintf("%s 在任务 %s《%s》中发表了评论。", actor.DisplayName, task.Number, task.Title)
	return appendTaskDrafts(nil, task, recipients, actor.ID, "comment.created", "任务有新讨论", body)
}

func projectNoticeDrafts(actor projectActor, project Project, archived bool, memberIDs []string) []notificationDraft {
	kind := "project.restored"
	title := "项目已恢复"
	body := fmt.Sprintf("%s 恢复了项目《%s》，可以继续处理任务和讨论。", actor.DisplayName, project.Name)
	if archived {
		kind = "project.archived"
		title = "项目已归档"
		body = fmt.Sprintf("%s 归档了项目《%s》，相关任务和讨论现已只读。", actor.DisplayName, project.Name)
	}
	drafts := make([]notificationDraft, 0, len(memberIDs))
	for _, userID := range memberIDs {
		if userID == "" || userID == actor.ID {
			continue
		}
		drafts = append(drafts, notificationDraft{UserID: userID, Kind: kind, ProjectID: project.ID, ActorID: actor.ID, Title: title, Body: body})
	}
	return drafts
}

func activeProjectMemberIDsTx(ctx context.Context, tx *sql.Tx, projectID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT u.id::text FROM project_members pm JOIN users u ON u.id=pm.user_id AND u.active
		WHERE pm.project_id=$1::bigint ORDER BY u.id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func projectOverdueTasksTx(ctx context.Context, tx *sql.Tx, projectID string) ([]dueTaskCandidate, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.id::text,t.project_id::text,t.task_number,t.title,t.due_at,COALESCE(t.assignee_id::text,''),
		r.due_at IS NOT NULL,r.due_at,COALESCE(r.lead_sent,FALSE),COALESCE(r.due_sent,FALSE)
		FROM tasks t LEFT JOIN task_due_reminders r ON r.task_id=t.id
		WHERE t.project_id=$1::bigint AND t.status NOT IN ('completed','cancelled') AND t.due_at IS NOT NULL
		ORDER BY t.due_at,t.id FOR UPDATE OF t`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]dueTaskCandidate, 0)
	for rows.Next() {
		var item dueTaskCandidate
		var rowDue sql.NullTime
		if err = rows.Scan(&item.id, &item.projectID, &item.number, &item.title, &item.dueAt, &item.assigneeID, &item.hasRow, &rowDue, &item.leadSent, &item.dueSent); err != nil {
			return nil, err
		}
		if rowDue.Valid {
			item.rowDueAt = rowDue.Time.UTC()
		}
		item.dueAt = item.dueAt.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

// prepareProjectArchiveNotificationsTx sends archive/restore notices and, on
// restore, one overdue summary for each task whose due reminder was missed.
func (s *Postgres) prepareProjectArchiveNotificationsTx(ctx context.Context, tx *sql.Tx, actor projectActor, project Project, archived bool, now time.Time) ([]string, error) {
	memberIDs, err := activeProjectMemberIDsTx(ctx, tx, project.ID)
	if err != nil {
		return nil, err
	}
	recipients, err := insertNotificationsTx(ctx, tx, projectNoticeDrafts(actor, project, archived, memberIDs))
	if err != nil || archived {
		return recipients, err
	}
	candidates, err := projectOverdueTasksTx(ctx, tx, project.ID)
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	for _, candidate := range candidates {
		if !candidate.dueAt.Before(now) {
			continue
		}
		rowCurrent := candidate.hasRow && candidate.rowDueAt.Equal(candidate.dueAt)
		if !rowCurrent {
			if err = resetTaskReminderTx(ctx, tx, candidate.id, &candidate.dueAt); err != nil {
				return nil, err
			}
			candidate.leadSent = false
			candidate.dueSent = false
		}
		task := candidate.task()
		deadlineRecipients, recipientErr := deadlineRecipientsTx(ctx, tx, task)
		if recipientErr != nil {
			return nil, recipientErr
		}
		body := fmt.Sprintf("项目已恢复，任务 %s《%s》已超期，请尽快处理。", task.Number, task.Title)
		drafts := appendTaskDrafts(nil, task, deadlineRecipients, actor.ID, "task.overdue_summary", "项目恢复后的超期提醒", body)
		inserted, insertErr := insertNotificationsTx(ctx, tx, drafts)
		if insertErr != nil {
			return nil, insertErr
		}
		if err = markTaskReminderTx(ctx, tx, task.ID, true, true); err != nil {
			return nil, err
		}
		recipients = append(recipients, inserted...)
	}
	return recipients, nil
}

// ProcessDueReminders scans open, unarchived tasks and emits persisted deadline
// notifications. It is safe to call repeatedly: every task/deadline pair is
// deduplicated through task_due_reminders. Missed lead and due reminders are
// collapsed into a single due notification; archived projects are skipped.
func (s *Postgres) ProcessDueReminders(ctx context.Context, now time.Time) (int, error) {
	now = now.UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return 0, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return 0, err
	}
	var locked bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1)`, taskDueReminderLockKey).Scan(&locked); err != nil {
		return 0, err
	}
	if !locked {
		return 0, tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id::text,t.project_id::text,t.task_number,t.title,t.due_at,COALESCE(t.assignee_id::text,''),
		r.due_at IS NOT NULL,r.due_at,COALESCE(r.lead_sent,FALSE),COALESCE(r.due_sent,FALSE)
		FROM tasks t JOIN projects p ON p.id=t.project_id
		LEFT JOIN task_due_reminders r ON r.task_id=t.id
		WHERE t.due_at IS NOT NULL AND t.due_at <= $1 AND t.status NOT IN ('completed','cancelled') AND NOT p.archived
		ORDER BY t.due_at,t.id FOR UPDATE OF t`, now.Add(24*time.Hour))
	if err != nil {
		return 0, err
	}
	candidates := make([]dueTaskCandidate, 0)
	for rows.Next() {
		var item dueTaskCandidate
		var rowDue sql.NullTime
		if err = rows.Scan(&item.id, &item.projectID, &item.number, &item.title, &item.dueAt, &item.assigneeID, &item.hasRow, &rowDue, &item.leadSent, &item.dueSent); err != nil {
			rows.Close()
			return 0, err
		}
		if rowDue.Valid {
			item.rowDueAt = rowDue.Time.UTC()
		}
		item.dueAt = item.dueAt.UTC()
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err = rows.Close(); err != nil {
		return 0, err
	}
	total := 0
	recipients := make([]string, 0)
	for _, candidate := range candidates {
		rowCurrent := candidate.hasRow && candidate.rowDueAt.Equal(candidate.dueAt)
		if !rowCurrent {
			if err = resetTaskReminderTx(ctx, tx, candidate.id, &candidate.dueAt); err != nil {
				return 0, err
			}
			candidate.leadSent = false
			candidate.dueSent = false
		}
		task := candidate.task()
		if !candidate.dueAt.After(now) {
			if candidate.dueSent {
				continue
			}
			targets, recipientErr := deadlineRecipientsTx(ctx, tx, task)
			if recipientErr != nil {
				return 0, recipientErr
			}
			body := fmt.Sprintf("任务 %s《%s》已到截止时间。", task.Number, task.Title)
			drafts := appendTaskDrafts(nil, task, targets, "", "task.due", "任务到期提醒", body)
			inserted, insertErr := insertNotificationsTx(ctx, tx, drafts)
			if insertErr != nil {
				return 0, insertErr
			}
			if err = markTaskReminderTx(ctx, tx, task.ID, true, true); err != nil {
				return 0, err
			}
			total += len(inserted)
			recipients = append(recipients, inserted...)
			continue
		}
		if !candidate.dueAt.After(now.Add(24*time.Hour)) && !candidate.leadSent {
			targets, recipientErr := deadlineRecipientsTx(ctx, tx, task)
			if recipientErr != nil {
				return 0, recipientErr
			}
			body := fmt.Sprintf("任务 %s《%s》将在 24 小时内到期，请及时处理。", task.Number, task.Title)
			drafts := appendTaskDrafts(nil, task, targets, "", "task.due_soon", "任务临近截止", body)
			inserted, insertErr := insertNotificationsTx(ctx, tx, drafts)
			if insertErr != nil {
				return 0, insertErr
			}
			if err = markTaskReminderTx(ctx, tx, task.ID, true, false); err != nil {
				return 0, err
			}
			total += len(inserted)
			recipients = append(recipients, inserted...)
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	s.publishInbox(recipients)
	return total, nil
}

func notificationRetentionCutoff(now time.Time, days int) time.Time {
	if days <= 0 {
		days = defaultNotificationRetentionDays
	}
	return now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
}

// CleanupExpiredNotifications removes messages past the configured retention
// window regardless of read state. Tasks, comments and history are untouched.
func (s *Postgres) CleanupExpiredNotifications(ctx context.Context, now time.Time) (int64, error) {
	days := s.notifications.retentionDays
	if days <= 0 {
		days = defaultNotificationRetentionDays
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE created_at < $1`, notificationRetentionCutoff(now, days))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// RunNotificationWorker runs deadline scanning and retention cleanup until the
// process context is cancelled. Stored messages make downtime safe: the first
// successful scan after restart catches up missed reminders.
func (s *Postgres) RunNotificationWorker(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	run := func() {
		if _, err := s.ProcessDueReminders(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
			log.Printf("notification reminder scan failed: %v", err)
		}
		if _, err := s.CleanupExpiredNotifications(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
			log.Printf("notification retention cleanup failed: %v", err)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
