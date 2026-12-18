package auth

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func waitForSSE(t *testing.T, lines <-chan string, eventName string) string {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	matched := false
	for {
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for SSE event %q", eventName)
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("SSE stream closed while waiting for %q", eventName)
			}
			line = strings.TrimSuffix(line, "\r")
			if line == "event: "+eventName {
				matched = true
				continue
			}
			if matched {
				if strings.HasPrefix(line, "data: ") {
					return strings.TrimPrefix(line, "data: ")
				}
				t.Fatalf("expected data line after SSE event %q, got %q", eventName, line)
			}
		}
	}
}

func TestPostgresNotificationsArchiveRestoreAndPermissionRedaction(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project := taskTestProject(t, store, admin, users)
	bobID := bob.ID
	past := time.Now().Add(-time.Hour).UTC()

	nearDue := time.Now().Add(10 * time.Hour).UTC()
	nearTask := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "归档期间暂停", AssigneeID: &bobID, DueAt: &nearDue})
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, nearTask.ID, "task.assigned")); got != 1 {
		t.Fatalf("initial assignment notifications=%d, want 1", got)
	}
	laterDue := time.Now().Add(48 * time.Hour).UTC()
	laterTask := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "恢复后继续提醒", AssigneeID: &bobID, DueAt: &laterDue})
	preOverdue := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "归档前已超期", AssigneeID: &bobID, DueAt: &past})
	if _, err := store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsOfKind(allNotifications(t, store, bob.ID).Items, "project.archived")); got != 1 {
		t.Fatalf("bob archive notices=%d, want 1", got)
	}
	if got := len(notificationsOfKind(allNotifications(t, store, charlie.ID).Items, "project.archived")); got != 1 {
		t.Fatalf("charlie archive notices=%d, want 1", got)
	}
	if got := len(notificationsOfKind(allNotifications(t, store, alice.ID).Items, "project.archived")); got != 0 {
		t.Fatalf("operator received archive notice=%d", got)
	}
	if count, err := store.ProcessDueReminders(ctx, nearDue.Add(time.Hour)); err != nil || count != 0 {
		t.Fatalf("archived project reminders count=%d err=%v, want 0", count, err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, nearTask.ID, "task.due")); got != 0 {
		t.Fatalf("overdue task reminded while archived: %d", got)
	}
	// Simulate the deadline passing while the project remains archived.
	elapsedDue := time.Now().Add(-time.Hour).UTC()
	if _, err := store.db.ExecContext(ctx, `UPDATE tasks SET due_at=$1 WHERE id=$2::bigint`, elapsedDue, nearTask.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE task_due_reminders SET due_at=$1 WHERE task_id=$2::bigint`, elapsedDue, nearTask.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := store.RestoreProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	bobItems := allNotifications(t, store, bob.ID).Items
	if got := len(notificationsOfKind(bobItems, "project.restored")); got != 1 {
		t.Fatalf("bob restore notices=%d, want 1", got)
	}
	summaries := notificationsForTaskOfKind(bobItems, nearTask.ID, "task.overdue_summary")
	if len(summaries) != 1 || !strings.Contains(summaries[0].Body, "项目已恢复") {
		t.Fatalf("restore overdue summary: %+v", summaries)
	}
	if got := len(notificationsForTaskOfKind(bobItems, nearTask.ID, "task.due")); got != 0 {
		t.Fatalf("restore sent old due milestone count=%d", got)
	}
	if got := len(notificationsForTaskOfKind(bobItems, preOverdue.ID, "task.overdue_summary")); got != 1 {
		t.Fatalf("already overdue task restore summaries=%d, want 1", got)
	}
	if count, err := store.ProcessDueReminders(ctx, nearDue.Add(2*time.Hour)); err != nil || count != 0 {
		t.Fatalf("restored overdue task was reminded again count=%d err=%v", count, err)
	}

	// The future deadline resumes its still-unsent lead reminder after restore.
	if count, err := store.ProcessDueReminders(ctx, laterDue.Add(-23*time.Hour)); err != nil || count != 1 {
		t.Fatalf("future task after restore count=%d err=%v, want 1", count, err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, laterTask.ID, "task.due_soon")); got != 1 {
		t.Fatalf("future task lead notifications=%d, want 1", got)
	}

	// Permission revocation redacts old content and suppresses new deliveries;
	// restoring membership makes the retained message readable again.
	ownedTask := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "敏感任务标题", AssigneeID: &alice.ID, DueAt: &laterDue})
	if _, err := store.CreateComment(ctx, charlie.ID, ownedTask.ID, CreateCommentInput{Content: "内部讨论"}); err != nil {
		t.Fatal(err)
	}
	beforeRemoval := notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, ownedTask.ID, "comment.created")
	if len(beforeRemoval) != 1 || !beforeRemoval[0].Accessible || beforeRemoval[0].TaskID != ownedTask.ID {
		t.Fatalf("creator notification before removal: %+v", beforeRemoval)
	}
	oldID := beforeRemoval[0].ID
	if err := store.RemoveProjectMember(ctx, alice.ID, project.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	redactedPage := allNotifications(t, store, bob.ID)
	redacted, err := store.GetNotification(ctx, bob.ID, oldID)
	if err != nil {
		t.Fatal(err)
	}
	if redacted.Accessible || redacted.Kind != "restricted" || redacted.TaskID != "" || redacted.ProjectID != "" || strings.Contains(redacted.Title+redacted.Body, "敏感任务标题") {
		t.Fatalf("revoked notification leaked content: %+v", redacted)
	}
	for _, item := range redactedPage.Items {
		if item.Accessible || item.TaskID != "" || item.ProjectID != "" {
			t.Fatalf("revoked inbox contains accessible content: %+v", item)
		}
	}
	bobCountBefore := allNotifications(t, store, bob.ID).Total
	if _, err := store.CreateComment(ctx, charlie.ID, ownedTask.ID, CreateCommentInput{Content: "移除后的新评论"}); err != nil {
		t.Fatal(err)
	}
	if got := allNotifications(t, store, bob.ID).Total; got != bobCountBefore {
		t.Fatalf("revoked creator received a new notification: count %d -> %d", bobCountBefore, got)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, ownedTask.ID, "comment.created")); got != 2 {
		t.Fatalf("remaining assignee comment notifications=%d, want 2", got)
	}
	if _, err := store.AddProjectMember(ctx, alice.ID, project.ID, AddProjectMemberInput{UserID: bob.ID, ProjectRole: projectRoleMember}); err != nil {
		t.Fatal(err)
	}
	restored, err := store.GetNotification(ctx, bob.ID, oldID)
	if err != nil {
		t.Fatal(err)
	}
	if !restored.Accessible || restored.Kind != "comment.created" || restored.TaskID != ownedTask.ID || !strings.Contains(restored.Body, "敏感任务标题") {
		t.Fatalf("restored notification=%+v", restored)
	}
}

func TestPostgresNotificationHTTPReadSyncDevicesAndSSE(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project := taskTestProject(t, store, admin, users)
	future := time.Now().Add(72 * time.Hour).UTC()
	bobID := bob.ID
	mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "HTTP 基础消息", AssigneeID: &bobID, DueAt: &future})
	initialPage := allNotifications(t, store, bob.ID)
	if initialPage.Total != 1 || initialPage.Items[0].ID == "" {
		t.Fatalf("initial inbox: %+v", initialPage)
	}
	handler := NewHandler(store)
	bobToken := sessions["bob"].Token
	listResp := call(handler, "GET", "/api/v1/notifications?status=unread&page=1&page_size=20", "", bobToken)
	if listResp.Code != http.StatusOK {
		t.Fatalf("HTTP list: %d %s", listResp.Code, listResp.Body.String())
	}
	var listed NotificationPage
	if err := json.Unmarshal(listResp.Body.Bytes(), &listed); err != nil || listed.UnreadCount != 1 || len(listed.Items) != 1 {
		t.Fatalf("HTTP list body: %+v %v", listed, err)
	}
	if got := call(handler, "GET", "/api/v1/notifications?status=bogus", "", bobToken).Code; got != http.StatusBadRequest {
		t.Fatalf("invalid status HTTP code=%d", got)
	}
	if got := call(handler, "GET", "/api/v1/notifications/devices", "", bobToken).Code; got != http.StatusOK {
		t.Fatalf("empty devices HTTP code=%d", got)
	}
	deviceResp := call(handler, "PUT", "/api/v1/notifications/devices/desktop-http", `{"platform":"windows","desktop_enabled":false}`, bobToken)
	if deviceResp.Code != http.StatusOK || !strings.Contains(deviceResp.Body.String(), `"desktop_enabled":false`) {
		t.Fatalf("device HTTP update: %d %s", deviceResp.Code, deviceResp.Body.String())
	}
	if got := call(handler, "PUT", "/api/v1/notifications/devices/desktop-http", `{}`, bobToken).Code; got != http.StatusUnprocessableEntity {
		t.Fatalf("missing desktop switch HTTP code=%d", got)
	}
	if otherDevices := call(handler, "GET", "/api/v1/notifications/devices", "", sessions["alice"].Token); otherDevices.Code != http.StatusOK || strings.Contains(otherDevices.Body.String(), "desktop-http") {
		t.Fatalf("other user read device preference: %d %s", otherDevices.Code, otherDevices.Body.String())
	}

	server := httptest.NewServer(handler)
	defer server.Close()
	streamCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	streamReq, err := http.NewRequestWithContext(streamCtx, http.MethodGet, server.URL+"/api/v1/notifications/stream?after_id="+initialPage.Items[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	streamReq.Header.Set("Authorization", "Bearer "+bobToken)
	streamResp, err := http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatalf("open SSE stream: %v", err)
	}
	defer streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK || !strings.HasPrefix(streamResp.Header.Get("Content-Type"), "text/event-stream") || streamResp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("SSE headers: status=%d headers=%v", streamResp.StatusCode, streamResp.Header)
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(streamResp.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()

	secondTask := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "实时推送", AssigneeID: &bobID, DueAt: &future})
	notificationData := waitForSSE(t, lines, "notification")
	var pushed Notification
	if err := json.Unmarshal([]byte(notificationData), &pushed); err != nil {
		t.Fatalf("decode SSE notification: %v (%s)", err, notificationData)
	}
	if pushed.TaskID != secondTask.ID || pushed.Kind != "task.assigned" || pushed.ID == initialPage.Items[0].ID {
		t.Fatalf("unexpected SSE notification: %+v", pushed)
	}

	readResp := call(handler, "POST", "/api/v1/notifications/"+pushed.ID+"/read", "", bobToken)
	if readResp.Code != http.StatusOK {
		t.Fatalf("HTTP read: %d %s", readResp.Code, readResp.Body.String())
	}
	var readResult NotificationReadResult
	if err := json.Unmarshal(readResp.Body.Bytes(), &readResult); err != nil || readResult.UnreadCount != 1 || readResult.Notification.ReadAt == nil {
		t.Fatalf("HTTP read body: %+v %v", readResult, err)
	}
	readData := waitForSSE(t, lines, "read")
	var syncEvent struct {
		ID          string    `json:"id"`
		ReadAt      time.Time `json:"read_at"`
		UnreadCount int       `json:"unread_count"`
	}
	if err := json.Unmarshal([]byte(readData), &syncEvent); err != nil || syncEvent.ID != pushed.ID || syncEvent.UnreadCount != 1 || syncEvent.ReadAt.IsZero() {
		t.Fatalf("SSE read sync: %+v %v (%s)", syncEvent, err, readData)
	}
	readAllResp := call(handler, "POST", "/api/v1/notifications/read-all", "", bobToken)
	if readAllResp.Code != http.StatusOK || !strings.Contains(readAllResp.Body.String(), `"unread_count":0`) {
		t.Fatalf("HTTP read all: %d %s", readAllResp.Code, readAllResp.Body.String())
	}
	readAllData := waitForSSE(t, lines, "read_all")
	if !strings.Contains(readAllData, `"unread_count":0`) {
		t.Fatalf("SSE read_all sync: %s", readAllData)
	}
	if got := call(handler, "POST", "/api/v1/notifications/"+initialPage.Items[0].ID+"/read", "", sessions["alice"].Token).Code; got != http.StatusNotFound {
		t.Fatalf("other user mark-read HTTP code=%d", got)
	}

	// Changing the password revokes other sessions. An already-open SSE stream
	// must close instead of leaking a later notification to the stale device.
	if _, err = store.ChangePassword(ctx, bobToken, "bob secure password", "bob replacement secure password"); err != nil {
		t.Fatal(err)
	}
	mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "旧会话不能接收", AssigneeID: &bobID, DueAt: &future})
	closed := time.NewTimer(5 * time.Second)
	defer closed.Stop()
	for streamOpen := true; streamOpen; {
		select {
		case _, ok := <-lines:
			if !ok {
				streamOpen = false
			}
		case <-closed.C:
			t.Fatal("SSE stream stayed open after session invalidation")
		}
	}
}
