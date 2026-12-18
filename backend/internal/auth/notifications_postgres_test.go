package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func allNotifications(t *testing.T, store *Postgres, userID string) NotificationPage {
	t.Helper()
	page, err := store.ListNotifications(context.Background(), userID, "all", 1, 200)
	if err != nil {
		t.Fatalf("list notifications for %s: %v", userID, err)
	}
	return page
}

func notificationsOfKind(items []Notification, kind string) []Notification {
	result := make([]Notification, 0)
	for _, item := range items {
		if item.Kind == kind {
			result = append(result, item)
		}
	}
	return result
}

func notificationsForTaskOfKind(items []Notification, taskID, kind string) []Notification {
	result := make([]Notification, 0)
	for _, item := range items {
		if item.TaskID == taskID && item.Kind == kind {
			result = append(result, item)
		}
	}
	return result
}

func mustCreateTask(t *testing.T, store *Postgres, actorID, projectID string, input CreateTaskInput) Task {
	t.Helper()
	task, err := store.CreateTask(context.Background(), actorID, projectID, input)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	return task
}

func TestPostgresNotificationsTaskLifecycleReadSyncAndDevices(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	future := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Microsecond)
	bobID := bob.ID
	task := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "消息生命周期", AssigneeID: &bobID, DueAt: &future})
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, task.ID, "task.assigned")); got != 1 {
		t.Fatalf("new assignee received %d assignment notifications, want 1", got)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, task.ID, "task.assigned")); got != 0 {
		t.Fatalf("operator received own assignment notification: %d", got)
	}
	if got := len(allNotifications(t, store, dora.ID).Items); got != 0 {
		t.Fatalf("outsider received notifications: %d", got)
	}
	noDueTask := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "无截止时间的分派", AssigneeID: &bobID})
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, noDueTask.ID, "task.assigned")); got != 1 {
		t.Fatalf("assignee without due date received %d assignment notifications, want 1", got)
	}

	started, err := store.StartTask(ctx, bob.ID, task.ID, TaskVersionInput{Version: taskInt64Ptr(task.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, task.ID, "task.started")); got != 0 {
		t.Fatalf("start emitted %d notifications, want 0", got)
	}
	submitted, err := store.SubmitTask(ctx, bob.ID, task.ID, TaskVersionInput{Version: taskInt64Ptr(started.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, task.ID, "task.submitted")); got != 1 {
		t.Fatalf("creator submit notifications = %d, want 1", got)
	}
	accepted, err := store.AcceptTask(ctx, alice.ID, task.ID, TaskAcceptInput{Version: taskInt64Ptr(submitted.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, task.ID, "task.accepted")); got != 1 {
		t.Fatalf("assignee accept notifications = %d, want 1", got)
	}
	reopened, err := store.ReopenTask(ctx, alice.ID, task.ID, TaskReopenInput{Version: taskInt64Ptr(accepted.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, task.ID, "task.reopened")); got != 1 {
		t.Fatalf("reopened notifications = %d, want 1", got)
	}

	newDue := future.Add(2 * time.Hour)
	edited, err := store.UpdateTask(ctx, alice.ID, task.ID, UpdateTaskInput{Version: reopened.Version, DueAt: OptionalTaskTime{Set: true, Value: &newDue}})
	if err != nil {
		t.Fatal(err)
	}
	aliceItems := allNotifications(t, store, alice.ID).Items
	bobItems := allNotifications(t, store, bob.ID).Items
	if got := len(notificationsForTaskOfKind(bobItems, task.ID, "task.due_changed")); got != 1 {
		t.Fatalf("assignee due change notifications = %d, want 1", got)
	}
	if got := len(notificationsForTaskOfKind(aliceItems, task.ID, "task.due_changed")); got != 0 {
		t.Fatalf("operator received own due change notification: %d", got)
	}

	transferred, err := store.TransferTask(ctx, bob.ID, task.ID, TransferTaskInput{AssigneeID: charlie.ID, Note: "请继续", Version: taskInt64Ptr(edited.Version)})
	if err != nil {
		t.Fatal(err)
	}
	charlieItems := allNotifications(t, store, charlie.ID).Items
	if got := len(notificationsForTaskOfKind(charlieItems, task.ID, "task.transferred")); got != 1 {
		t.Fatalf("new assignee transfer notifications = %d, want 1", got)
	}
	if got := len(notificationsForTaskOfKind(charlieItems, task.ID, "task.transferred")); got == 1 && !strings.Contains(notificationsForTaskOfKind(charlieItems, task.ID, "task.transferred")[0].Body, "转派给你") {
		t.Fatalf("new assignee transfer body = %q", notificationsForTaskOfKind(charlieItems, task.ID, "task.transferred")[0].Body)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, task.ID, "task.transferred")); got != 1 {
		t.Fatalf("creator transfer-record notifications = %d, want 1", got)
	}

	if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: "补充说明"}); err != nil {
		t.Fatal(err)
	}
	for _, recipient := range []User{alice, charlie} {
		if got := len(notificationsForTaskOfKind(allNotifications(t, store, recipient.ID).Items, task.ID, "comment.created")); got != 1 {
			t.Fatalf("%s comment notifications = %d, want 1", recipient.Username, got)
		}
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, task.ID, "comment.created")); got != 0 {
		t.Fatalf("comment author received own notification: %d", got)
	}

	if _, err = store.CancelTask(ctx, alice.ID, task.ID, TaskCancelInput{Version: taskInt64Ptr(transferred.Version)}); err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, task.ID, "task.cancelled")); got != 1 {
		t.Fatalf("assignee cancellation notifications = %d, want 1", got)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, task.ID, "task.cancelled")); got != 0 {
		t.Fatalf("creator/operator cancellation notifications = %d, want 0", got)
	}

	// A second task covers claim and rejection notifications.
	claimTask := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "认领", DueAt: &future})
	if _, err = store.ClaimTask(ctx, charlie.ID, claimTask.ID, ClaimTaskInput{}); err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, claimTask.ID, "task.claimed")); got != 1 {
		t.Fatalf("creator claim notifications = %d, want 1", got)
	}
	rejectTask := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "退回", AssigneeID: &bobID, DueAt: &future})
	rejectStarted, err := store.StartTask(ctx, bob.ID, rejectTask.ID, TaskVersionInput{Version: taskInt64Ptr(rejectTask.Version)})
	if err != nil {
		t.Fatal(err)
	}
	rejectSubmitted, err := store.SubmitTask(ctx, bob.ID, rejectTask.ID, TaskVersionInput{Version: taskInt64Ptr(rejectStarted.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.RejectTask(ctx, alice.ID, rejectTask.ID, TaskRejectInput{Reason: "需要补充测试", Version: taskInt64Ptr(rejectSubmitted.Version)}); err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, rejectTask.ID, "task.rejected")); got != 1 {
		t.Fatalf("assignee reject notifications = %d, want 1", got)
	}

	// A single notification is read idempotently and shared across sessions/devices.
	bobPage := allNotifications(t, store, bob.ID)
	if bobPage.Total < 3 || bobPage.UnreadCount != bobPage.Total {
		t.Fatalf("initial bob inbox: %+v", bobPage)
	}
	target := bobPage.Items[1]
	firstRead, err := store.MarkNotificationRead(ctx, bob.ID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if firstRead.Notification.ReadAt == nil || firstRead.UnreadCount != bobPage.UnreadCount-1 {
		t.Fatalf("first read: %+v", firstRead)
	}
	secondRead, err := store.MarkNotificationRead(ctx, bob.ID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if secondRead.Notification.ReadAt == nil || !secondRead.Notification.ReadAt.Equal(*firstRead.Notification.ReadAt) || secondRead.UnreadCount != firstRead.UnreadCount {
		t.Fatalf("idempotent read: %+v vs %+v", secondRead, firstRead)
	}
	if _, err = store.MarkNotificationRead(ctx, alice.ID, target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user marked notification read: %v", err)
	}
	if _, err = store.GetNotification(ctx, alice.ID, target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user read notification: %v", err)
	}
	unread, err := store.ListNotifications(ctx, bob.ID, "unread", 1, 200)
	if err != nil || unread.Total != bobPage.Total-1 || unread.UnreadCount != unread.Total {
		t.Fatalf("unread filter: %+v %v", unread, err)
	}
	readPage, err := store.ListNotifications(ctx, bob.ID, "read", 1, 200)
	if err != nil || readPage.Total != 1 || readPage.Items[0].ID != target.ID {
		t.Fatalf("read filter: %+v %v", readPage, err)
	}
	readAll, err := store.MarkAllNotificationsRead(ctx, bob.ID)
	if err != nil || readAll.Updated != int64(bobPage.Total-1) || readAll.UnreadCount != 0 {
		t.Fatalf("read all: %+v %v", readAll, err)
	}
	if again, err := store.MarkAllNotificationsRead(ctx, bob.ID); err != nil || again.Updated != 0 || again.UnreadCount != 0 {
		t.Fatalf("read all idempotent: %+v %v", again, err)
	}
	if _, err = store.ListNotifications(ctx, bob.ID, "invalid", 1, 20); !errors.Is(err, ErrInvalidNotificationFilter) {
		t.Fatalf("invalid status: %v", err)
	}

	windows, err := store.UpsertNotificationDevice(ctx, bob.ID, "desktop-01", "windows", true)
	if err != nil || !windows.DesktopEnabled || windows.Platform != "windows" {
		t.Fatalf("device create: %+v %v", windows, err)
	}
	muted, err := store.UpsertNotificationDevice(ctx, bob.ID, "desktop-01", "", false)
	if err != nil || muted.DesktopEnabled || muted.Platform != "windows" {
		t.Fatalf("device update: %+v %v", muted, err)
	}
	if _, err = store.UpsertNotificationDevice(ctx, bob.ID, "macbook-01", "macos", true); err != nil {
		t.Fatal(err)
	}
	bobDevices, err := store.ListNotificationDevices(ctx, bob.ID)
	if err != nil || len(bobDevices) != 2 {
		t.Fatalf("bob devices: %+v %v", bobDevices, err)
	}
	aliceDevices, err := store.ListNotificationDevices(ctx, alice.ID)
	if err != nil || len(aliceDevices) != 0 {
		t.Fatalf("alice saw another user's devices: %+v %v", aliceDevices, err)
	}
	if _, err = store.UpsertNotificationDevice(ctx, bob.ID, "bad id!", "windows", true); err == nil {
		t.Fatal("invalid device id accepted")
	} else {
		requireValidationField(t, err, "device_id")
	}
	if _, err = store.UpsertNotificationDevice(ctx, bob.ID, "desktop-01", "linux", true); err == nil {
		t.Fatal("invalid platform accepted")
	} else {
		requireValidationField(t, err, "platform")
	}
}

func TestPostgresNotificationsSystemAlertsAndRetention(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	store.notifications.retentionDays = 30
	project := taskTestProject(t, store, admin, users)
	future := time.Now().Add(72 * time.Hour).UTC()
	task := mustCreateTask(t, store, admin.User.ID, project.ID, CreateTaskInput{Title: "保留任务", DueAt: &future})
	recipients, err := store.NotifySystemAdmins(ctx, "system.backup_failed", "备份失败", "最近一次备份失败，请检查备份日志。")
	if err != nil || len(recipients) != 1 || recipients[0] != admin.User.ID {
		t.Fatalf("system alert: %v %v", recipients, err)
	}
	oldNotification := notificationsOfKind(allNotifications(t, store, admin.User.ID).Items, "system.backup_failed")[0]
	if _, err = store.NotifySystemAdmins(ctx, "system.disk_low", "磁盘空间不足", "剩余空间低于 20%。"); err != nil {
		t.Fatal(err)
	}
	oldRead := notificationsOfKind(allNotifications(t, store, admin.User.ID).Items, "system.disk_low")[0]
	if _, err = store.NotifySystemAdmins(ctx, "system.recent", "近期系统消息", "该消息仍在保留期内。"); err != nil {
		t.Fatal(err)
	}
	recent := notificationsOfKind(allNotifications(t, store, admin.User.ID).Items, "system.recent")[0]
	if recent.Accessible != true || recent.ReadAt != nil {
		t.Fatalf("system notification: %+v", recent)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE notifications SET created_at=now()-interval '31 days' WHERE id=$1::bigint`, oldNotification.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE notifications SET created_at=now()-interval '32 days',read_at=now() WHERE id=$1::bigint`, oldRead.ID); err != nil {
		t.Fatal(err)
	}
	removed, err := store.CleanupExpiredNotifications(ctx, time.Now().UTC())
	if err != nil || removed != 2 {
		t.Fatalf("cleanup: removed=%d err=%v", removed, err)
	}
	remaining := allNotifications(t, store, admin.User.ID)
	if remaining.Total != 1 || remaining.Items[0].ID != recent.ID {
		t.Fatalf("remaining after cleanup: %+v", remaining)
	}
	if _, err = store.GetTask(ctx, admin.User.ID, task.ID); err != nil {
		t.Fatalf("task disappeared with expired notifications: %v", err)
	}
	var historyCount int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM task_history WHERE task_id=$1::bigint`, task.ID).Scan(&historyCount); err != nil || historyCount == 0 {
		t.Fatalf("history disappeared with expired notifications: count=%d err=%v", historyCount, err)
	}
}
