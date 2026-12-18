package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func findTaskHistoryAction(t *testing.T, page TaskHistoryPage, action string) TaskHistoryEntry {
	t.Helper()
	for _, entry := range page.Items {
		if entry.Action == action {
			return entry
		}
	}
	t.Fatalf("history action %q not found in %+v", action, page.Items)
	return TaskHistoryEntry{}
}

func TestPostgresTaskWorkflowAndHistory(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)

	aliceID := alice.ID
	due := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Microsecond)
	task, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{
		Title: "Workflow lifecycle", Description: "Exercise task state machine", Priority: taskPriorityHigh,
		AssigneeID: &aliceID, DueAt: &due,
	})
	if err != nil {
		t.Fatalf("create workflow task: %v", err)
	}
	if task.Version != 1 || task.Status != taskStatusPending || task.CanTransfer || !task.CanCancel {
		t.Fatalf("initial workflow capabilities: %+v", task)
	}

	history, err := store.ListTaskHistory(ctx, bob.ID, task.ID, 1, 20)
	if err != nil || history.Total != 2 || len(history.Items) != 2 {
		t.Fatalf("initial task history: %+v %v", history, err)
	}
	if history.Items[0].Action != "task.assigned" || history.Items[1].Action != "task.created" {
		t.Fatalf("unexpected initial history order: %+v", history.Items)
	}
	createdEvent := findTaskHistoryAction(t, history, "task.created")
	assignedEvent := findTaskHistoryAction(t, history, "task.assigned")
	if createdEvent.ActorID != bob.ID || createdEvent.ActorName != bob.DisplayName || createdEvent.CreatedAt.IsZero() || len(createdEvent.Details) == 0 {
		t.Fatalf("incomplete creation history: %+v", createdEvent)
	}
	var assignedDetails map[string]any
	if err := json.Unmarshal(assignedEvent.Details, &assignedDetails); err != nil || assignedDetails["assignee_id"] != alice.ID || assignedDetails["mode"] != "initial" {
		t.Fatalf("assignment history details: %s %v", assignedEvent.Details, err)
	}
	if _, err = store.ListTaskHistory(ctx, dora.ID, task.ID, 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member read task history: %v", err)
	}
	if _, err = store.ListTaskHistory(ctx, charlie.ID, "999999", 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("history for missing task: %v", err)
	}

	if _, err = store.StartTask(ctx, charlie.ID, task.ID, TaskVersionInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member started someone else's task: %v", err)
	}
	if _, err = store.StartTask(ctx, admin.User.ID, task.ID, TaskVersionInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-assignee system administrator started task: %v", err)
	}
	if _, err = store.StartTask(ctx, alice.ID, task.ID, TaskVersionInput{Version: taskInt64Ptr(task.Version + 1)}); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("stale action version accepted: %v", err)
	}
	if _, err = store.StartTask(ctx, alice.ID, task.ID, TaskVersionInput{Version: taskInt64Ptr(0)}); err == nil {
		t.Fatal("zero action version accepted")
	}
	started, err := store.StartTask(ctx, alice.ID, task.ID, TaskVersionInput{Version: taskInt64Ptr(task.Version)})
	if err != nil || started.Status != taskStatusInProgress || started.Version != task.Version+1 {
		t.Fatalf("start task: %+v %v", started, err)
	}
	if started.CanSubmit != true || started.CanStart || started.CanTransfer != true {
		t.Fatalf("started task capabilities: %+v", started)
	}
	if _, err = store.StartTask(ctx, alice.ID, task.ID, TaskVersionInput{}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("started task started twice: %v", err)
	}

	if _, err = store.TransferTask(ctx, bob.ID, task.ID, TransferTaskInput{AssigneeID: charlie.ID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary creator transferred task: %v", err)
	}
	if _, err = store.TransferTask(ctx, alice.ID, task.ID, TransferTaskInput{AssigneeID: alice.ID}); err == nil {
		t.Fatal("transfer to same assignee accepted")
	}
	if _, err = store.TransferTask(ctx, alice.ID, task.ID, TransferTaskInput{AssigneeID: dora.ID}); err == nil {
		t.Fatal("transfer to non-member accepted")
	}
	transferred, err := store.TransferTask(ctx, alice.ID, task.ID, TransferTaskInput{AssigneeID: charlie.ID, Note: "  Handoff context  ", Version: taskInt64Ptr(started.Version)})
	if err != nil || transferred.Assignee == nil || transferred.Assignee.ID != charlie.ID || transferred.Status != taskStatusInProgress || transferred.Version != started.Version+1 {
		t.Fatalf("transfer task: %+v %v", transferred, err)
	}
	if !transferred.CanTransfer || transferred.CanSubmit {
		t.Fatalf("manager transfer capabilities wrong: %+v", transferred)
	}
	charlieView, err := store.GetTask(ctx, charlie.ID, task.ID)
	if err != nil || !charlieView.CanSubmit || charlieView.CanStart || !charlieView.CanTransfer {
		t.Fatalf("new assignee transfer capabilities wrong: %+v %v", charlieView, err)
	}

	submitted, err := store.SubmitTask(ctx, charlie.ID, task.ID, TaskVersionInput{Version: taskInt64Ptr(transferred.Version)})
	if err != nil || submitted.Status != taskStatusPendingAcceptance || submitted.Version != transferred.Version+1 {
		t.Fatalf("submit task: %+v %v", submitted, err)
	}
	if submitted.CanAccept || submitted.CanReject || submitted.CanTransfer || submitted.CanCancel {
		t.Fatalf("assignee received review capabilities: %+v", submitted)
	}
	if _, err = store.TransferTask(ctx, charlie.ID, task.ID, TransferTaskInput{AssigneeID: alice.ID}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("pending acceptance task transferred directly: %v", err)
	}
	if _, err = store.AcceptTask(ctx, charlie.ID, task.ID, TaskAcceptInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary assignee accepted own task: %v", err)
	}
	if _, err = store.RejectTask(ctx, bob.ID, task.ID, TaskRejectInput{Reason: "   "}); err == nil {
		t.Fatal("reject without reason accepted")
	}
	rejected, err := store.RejectTask(ctx, bob.ID, task.ID, TaskRejectInput{Reason: "  Add regression coverage  ", Version: taskInt64Ptr(submitted.Version)})
	if err != nil || rejected.Status != taskStatusInProgress || rejected.Version != submitted.Version+1 || rejected.Assignee == nil || rejected.Assignee.ID != charlie.ID {
		t.Fatalf("reject task: %+v %v", rejected, err)
	}
	resubmitted, err := store.SubmitTask(ctx, charlie.ID, task.ID, TaskVersionInput{})
	if err != nil || resubmitted.Status != taskStatusPendingAcceptance || resubmitted.Version != rejected.Version+1 {
		t.Fatalf("resubmit task: %+v %v", resubmitted, err)
	}
	accepted, err := store.AcceptTask(ctx, bob.ID, task.ID, TaskAcceptInput{Note: "  Looks good  ", Version: taskInt64Ptr(resubmitted.Version)})
	if err != nil || accepted.Status != taskStatusCompleted || accepted.Version != resubmitted.Version+1 || !accepted.CanReopen || accepted.CanCancel || accepted.CanEdit == false {
		t.Fatalf("accept task: %+v %v", accepted, err)
	}
	if _, err = store.CancelTask(ctx, bob.ID, task.ID, TaskCancelInput{}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("completed task cancelled: %v", err)
	}
	if _, err = store.AcceptTask(ctx, bob.ID, task.ID, TaskAcceptInput{}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("completed task accepted twice: %v", err)
	}

	reopened, err := store.ReopenTask(ctx, bob.ID, task.ID, TaskReopenInput{Note: "Follow-up issue"})
	if err != nil || reopened.Status != taskStatusPending || reopened.Assignee == nil || reopened.Assignee.ID != charlie.ID || reopened.DueAt == nil || !reopened.DueAt.Equal(due) || reopened.Version != accepted.Version+1 {
		t.Fatalf("reopen completed task: %+v %v", reopened, err)
	}
	if _, err = store.ReopenTask(ctx, bob.ID, task.ID, TaskReopenInput{}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("active task reopened: %v", err)
	}
	restarted, err := store.StartTask(ctx, charlie.ID, task.ID, TaskVersionInput{})
	if err != nil || restarted.Status != taskStatusInProgress {
		t.Fatalf("restart reopened task: %+v %v", restarted, err)
	}
	secondSubmit, err := store.SubmitTask(ctx, charlie.ID, task.ID, TaskVersionInput{})
	if err != nil || secondSubmit.Status != taskStatusPendingAcceptance {
		t.Fatalf("resubmit reopened task: %+v %v", secondSubmit, err)
	}
	finalAccepted, err := store.AcceptTask(ctx, alice.ID, task.ID, TaskAcceptInput{Note: "Administrator accepted"})
	if err != nil || finalAccepted.Status != taskStatusCompleted {
		t.Fatalf("project administrator acceptance: %+v %v", finalAccepted, err)
	}

	history, err = store.ListTaskHistory(ctx, charlie.ID, task.ID, 1, 50)
	if err != nil || history.Total < 12 {
		t.Fatalf("workflow history: %+v %v", history, err)
	}
	for _, action := range []string{"task.created", "task.assigned", "task.started", "task.transferred", "task.submitted", "task.rejected", "task.accepted", "task.reopened"} {
		entry := findTaskHistoryAction(t, history, action)
		var details map[string]any
		if len(entry.Details) == 0 || json.Unmarshal(entry.Details, &details) != nil || entry.ActorID == "" || entry.CreatedAt.IsZero() {
			t.Fatalf("invalid history entry for %s: %+v", action, entry)
		}
	}
	transferEvent := findTaskHistoryAction(t, history, "task.transferred")
	var transferDetails map[string]any
	if err := json.Unmarshal(transferEvent.Details, &transferDetails); err != nil || transferDetails["note"] != "Handoff context" {
		t.Fatalf("transfer history details: %s %v", transferEvent.Details, err)
	}
	rejectEvent := findTaskHistoryAction(t, history, "task.rejected")
	var rejectDetails map[string]any
	if err := json.Unmarshal(rejectEvent.Details, &rejectDetails); err != nil || rejectDetails["reason"] != "Add regression coverage" {
		t.Fatalf("reject history details: %s %v", rejectEvent.Details, err)
	}
	paged, err := store.ListTaskHistory(ctx, alice.ID, task.ID, 2, 3)
	if err != nil || paged.Total != history.Total || paged.Page != 2 || paged.PageSize != 3 || len(paged.Items) != 3 || paged.Items[0].ID == history.Items[0].ID {
		t.Fatalf("paged task history: %+v %v", paged, err)
	}

	// Cancellation and reopening by an administrator; a removed assignee is cleared.
	aliceTask, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Cancel and clear", AssigneeID: &aliceID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.CancelTask(ctx, charlie.ID, aliceTask.ID, TaskCancelInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unrelated member cancelled task: %v", err)
	}
	cancelled, err := store.CancelTask(ctx, alice.ID, aliceTask.ID, TaskCancelInput{Note: "No longer needed"})
	if err != nil || cancelled.Status != taskStatusCancelled || cancelled.Version != aliceTask.Version+1 {
		t.Fatalf("cancel task: %+v %v", cancelled, err)
	}
	if _, err = store.StartTask(ctx, alice.ID, aliceTask.ID, TaskVersionInput{}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("cancelled task started: %v", err)
	}
	if err = store.RemoveProjectMember(ctx, alice.ID, project.ID, charlie.ID); err != nil {
		t.Fatalf("remove charlie: %v", err)
	}
	newDue := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	reopenedClear, err := store.ReopenTask(ctx, bob.ID, task.ID, TaskReopenInput{DueAt: OptionalTaskTime{Set: true, Value: &newDue}})
	if err != nil || reopenedClear.Assignee != nil || reopenedClear.Status != taskStatusPending || reopenedClear.DueAt == nil || !reopenedClear.DueAt.Equal(newDue) || !reopenedClear.Overdue {
		t.Fatalf("reopen cleared removed assignee or due: %+v %v", reopenedClear, err)
	}
	history, err = store.ListTaskHistory(ctx, bob.ID, task.ID, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	reopenEvents := 0
	clearedSeen := false
	for _, entry := range history.Items {
		if entry.Action != "task.reopened" {
			continue
		}
		reopenEvents++
		var details map[string]any
		if err := json.Unmarshal(entry.Details, &details); err == nil && details["assignee_cleared"] == true {
			clearedSeen = true
		}
	}
	if reopenEvents != 2 || !clearedSeen {
		t.Fatalf("reopen history did not record assignee clearing: events=%d entries=%+v", reopenEvents, history.Items)
	}

	adminCancelled, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "System admin fallback"})
	if err != nil {
		t.Fatal(err)
	}
	cancelledByAdmin, err := store.CancelTask(ctx, admin.User.ID, adminCancelled.ID, TaskCancelInput{})
	if err != nil || cancelledByAdmin.Status != taskStatusCancelled {
		t.Fatalf("system administrator cancellation: %+v %v", cancelledByAdmin, err)
	}
	reopenedByAdmin, err := store.ReopenTask(ctx, admin.User.ID, adminCancelled.ID, TaskReopenInput{})
	if err != nil || reopenedByAdmin.Status != taskStatusPending {
		t.Fatalf("system administrator reopen: %+v %v", reopenedByAdmin, err)
	}

	// Archived projects block every workflow action while preserving history reads.
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.StartTask(ctx, alice.ID, adminCancelled.ID, TaskVersionInput{}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived task started: %v", err)
	}
	if _, err = store.CancelTask(ctx, alice.ID, adminCancelled.ID, TaskCancelInput{}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived task cancelled: %v", err)
	}
	if _, err = store.TransferTask(ctx, alice.ID, adminCancelled.ID, TransferTaskInput{AssigneeID: bob.ID}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived task transferred: %v", err)
	}
	if _, err = store.ListTaskHistory(ctx, alice.ID, adminCancelled.ID, 1, 20); err != nil {
		t.Fatalf("archived project history was not readable: %v", err)
	}
}

func TestPostgresTaskWorkflowConcurrentActions(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project := taskTestProject(t, store, admin, users)
	aliceID := alice.ID
	task, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Concurrent review", AssigneeID: &aliceID})
	if err != nil {
		t.Fatal(err)
	}
	started, err := store.StartTask(ctx, alice.ID, task.ID, TaskVersionInput{})
	if err != nil {
		t.Fatal(err)
	}
	submitted, err := store.SubmitTask(ctx, alice.ID, task.ID, TaskVersionInput{})
	if err != nil || started.Version >= submitted.Version {
		t.Fatalf("prepare review task: %+v %+v %v", started, submitted, err)
	}

	type outcome struct {
		kind string
		err  error
	}
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, acceptErr := store.AcceptTask(ctx, bob.ID, task.ID, TaskAcceptInput{Version: taskInt64Ptr(submitted.Version)})
		results <- outcome{kind: "accept", err: acceptErr}
	}()
	go func() {
		defer wg.Done()
		_, cancelErr := store.CancelTask(ctx, alice.ID, task.ID, TaskCancelInput{Version: taskInt64Ptr(submitted.Version)})
		results <- outcome{kind: "cancel", err: cancelErr}
	}()
	wg.Wait()
	close(results)
	successes := 0
	winner := ""
	for result := range results {
		if result.err == nil {
			successes++
			winner = result.kind
		} else if !errors.Is(result.err, ErrTaskConflict) {
			t.Fatalf("unexpected concurrent workflow error: %s %v", result.kind, result.err)
		}
	}
	final, err := store.GetTask(ctx, bob.ID, task.ID)
	if err != nil || successes != 1 || final.Version != submitted.Version+1 {
		t.Fatalf("concurrent workflow final state: winner=%s task=%+v err=%v", winner, final, err)
	}
	if winner == "accept" && final.Status != taskStatusCompleted {
		t.Fatalf("accept winner status: %+v", final)
	}
	if winner == "cancel" && final.Status != taskStatusCancelled {
		t.Fatalf("cancel winner status: %+v", final)
	}
	history, err := store.ListTaskHistory(ctx, bob.ID, task.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	terminal := 0
	for _, entry := range history.Items {
		if entry.Action == "task.accepted" || entry.Action == "task.cancelled" {
			terminal++
		}
	}
	if terminal != 1 {
		t.Fatalf("concurrent actions recorded %d terminal history events: %+v", terminal, history.Items)
	}
}

func TestTaskWorkflowHTTPRoutesAndErrors(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project := taskTestProject(t, store, admin, users)
	h := NewHandler(store)
	aliceID := alice.ID
	task, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "HTTP workflow", AssigneeID: &aliceID})
	if err != nil {
		t.Fatal(err)
	}

	if w := call(h, "POST", "/api/v1/tasks/"+task.ID+"/start", `{"version":1}`, sessions["alice"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"in_progress"`) {
		t.Fatalf("start over HTTP: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/v1/tasks/"+task.ID+"/start", ``, sessions["bob"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized start over HTTP: %d %s", w.Code, w.Body)
	}
	transferBody := `{"assignee_id":"` + charlie.ID + `","note":"HTTP handoff","version":2}`
	w := call(h, "POST", "/api/v1/tasks/"+task.ID+"/transfer", transferBody, sessions["alice"].Token)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"display_name":"`+charlie.DisplayName+`"`) || !strings.Contains(w.Body.String(), `"version":3`) {
		t.Fatalf("transfer over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/submit", ``, sessions["charlie"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"pending_acceptance"`) {
		t.Fatalf("submit over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/submit", `{"version":3}`, sessions["charlie"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "task_conflict") {
		t.Fatalf("stale submit over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/transfer", `{"assignee_id":"`+bob.ID+`"}`, sessions["alice"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "invalid_task_transition") {
		t.Fatalf("transfer pending acceptance over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/reject", `{}`, sessions["bob"].Token); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"field":"reason"`) {
		t.Fatalf("reject without reason over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/reject", `{"reason":"Needs tests","version":4}`, sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"in_progress"`) {
		t.Fatalf("reject over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/submit", ``, sessions["charlie"].Token); w.Code != http.StatusOK {
		t.Fatalf("resubmit over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/accept", `{}`, sessions["charlie"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("assignee accept over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/accept", `{"note":"Accepted in HTTP","version":6}`, sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"completed"`) {
		t.Fatalf("accept over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/reopen", `{"version":7,"due_at":null,"note":"Reopened"}`, sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"pending"`) || !strings.Contains(w.Body.String(), `"due_at":null`) {
		t.Fatalf("reopen over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/cancel", `{"note":"Stop"}`, sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("cancel over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/reopen", `{"due_at":"not-a-time"}`, sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid reopen due date over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/cancel", `{"extra":true}`, sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown workflow body field over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/start", `{}`, sessions["dora"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("outsider workflow action over HTTP: %d %s", w.Code, w.Body)
	}

	w = call(h, "GET", "/api/v1/tasks/"+task.ID+"/history?page=1&page_size=50", ``, sessions["charlie"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("history over HTTP: %d %s", w.Code, w.Body)
	}
	var history TaskHistoryPage
	if err := json.Unmarshal(w.Body.Bytes(), &history); err != nil || history.Total < 10 {
		t.Fatalf("history response: %+v %v", history, err)
	}
	if w = call(h, "GET", "/api/v1/tasks/"+task.ID+"/history", ``, sessions["dora"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("outsider history over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/tasks/not-a-number/history", ``, sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid history task ID: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/start", `{}`, sessions["charlie"].Token); w.Code != http.StatusConflict {
		t.Fatalf("start on cancelled task over HTTP: %d %s", w.Code, w.Body)
	}
}
func TestPostgresTaskHistoryCoversAssignClaimEditAndCreatorReview(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project := taskTestProject(t, store, admin, users)
	aliceID := alice.ID
	pendingTask, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Pending transfer", AssigneeID: &aliceID})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := store.TransferTask(ctx, alice.ID, pendingTask.ID, TransferTaskInput{AssigneeID: charlie.ID})
	if err != nil || moved.Status != taskStatusPending || moved.Assignee == nil || moved.Assignee.ID != charlie.ID || moved.Version != pendingTask.Version+1 {
		t.Fatalf("pending task transfer: %+v %v", moved, err)
	}

	bobID := bob.ID
	own, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Creator self work", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.StartTask(ctx, bob.ID, own.ID, TaskVersionInput{}); err != nil {
		t.Fatalf("creator starts own task: %v", err)
	}
	submitted, err := store.SubmitTask(ctx, bob.ID, own.ID, TaskVersionInput{})
	if err != nil {
		t.Fatal(err)
	}
	bobReview, err := store.ListMyTasks(ctx, bob.ID, MyTaskFilter{Scope: "review"})
	if err != nil || bobReview.Total != 1 || bobReview.Items[0].ID != own.ID {
		t.Fatalf("creator review list: %+v %v", bobReview, err)
	}
	aliceReview, err := store.ListMyTasks(ctx, alice.ID, MyTaskFilter{Scope: "review"})
	if err != nil || aliceReview.Total != 1 || aliceReview.Items[0].ID != own.ID {
		t.Fatalf("project administrator review list: %+v %v", aliceReview, err)
	}
	charlieReview, err := store.ListMyTasks(ctx, charlie.ID, MyTaskFilter{Scope: "review"})
	if err != nil || charlieReview.Total != 0 {
		t.Fatalf("ordinary assignee review list: %+v %v", charlieReview, err)
	}
	accepted, err := store.AcceptTask(ctx, bob.ID, own.ID, TaskAcceptInput{Note: "Self checked"})
	if err != nil || accepted.Status != taskStatusCompleted {
		t.Fatalf("creator accepts own task: %+v %v", accepted, err)
	}
	if review, err := store.ListMyTasks(ctx, bob.ID, MyTaskFilter{Scope: "review"}); err != nil || review.Total != 0 {
		t.Fatalf("completed task remained in review list: %+v %v", review, err)
	}
	if defaultList, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{}); err != nil || defaultList.Total != 1 {
		t.Fatalf("default unfinished list included completed task: %+v %v", defaultList, err)
	}
	if allList, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{Status: "all"}); err != nil || allList.Total != 2 {
		t.Fatalf("all task list: %+v %v", allList, err)
	}

	due := time.Now().Add(12 * time.Hour).UTC().Truncate(time.Microsecond)
	updated, err := store.UpdateTask(ctx, bob.ID, own.ID, UpdateTaskInput{
		Version: submitted.Version + 1, Title: taskStringPtr("Creator self work updated"),
		Priority: taskStringPtr(taskPriorityUrgent), DueAt: OptionalTaskTime{Set: true, Value: &due},
	})
	if err != nil || updated.Version != submitted.Version+2 || updated.Title != "Creator self work updated" || updated.Priority != taskPriorityUrgent || updated.DueAt == nil {
		t.Fatalf("edit task after completion: %+v %v", updated, err)
	}
	ownHistory, err := store.ListTaskHistory(ctx, bob.ID, own.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	updatedEvent := findTaskHistoryAction(t, ownHistory, "task.updated")
	var updateDetails struct {
		Changes map[string]json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal(updatedEvent.Details, &updateDetails); err != nil || len(updateDetails.Changes) != 3 {
		t.Fatalf("task update history details: %s %v", updatedEvent.Details, err)
	}
	for _, field := range []string{"title", "priority", "due_at"} {
		if _, ok := updateDetails.Changes[field]; !ok {
			t.Fatalf("missing %s change in history: %s", field, updatedEvent.Details)
		}
	}
	if updatedEvent.ActorID != bob.ID {
		t.Fatalf("update history actor: %+v", updatedEvent)
	}

	assignedTask, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Assign then inspect"})
	if err != nil {
		t.Fatal(err)
	}
	assigned, err := store.AssignTask(ctx, alice.ID, assignedTask.ID, AssignTaskInput{AssigneeID: charlie.ID})
	if err != nil || assigned.Assignee == nil || assigned.Assignee.ID != charlie.ID {
		t.Fatalf("assign unassigned task: %+v %v", assigned, err)
	}
	assignedHistory, err := store.ListTaskHistory(ctx, bob.ID, assignedTask.ID, 1, 20)
	if err != nil || assignedHistory.Total != 2 {
		t.Fatalf("assigned task history: %+v %v", assignedHistory, err)
	}
	assignEvent := findTaskHistoryAction(t, assignedHistory, "task.assigned")
	if assignEvent.ActorID != alice.ID || !strings.Contains(string(assignEvent.Details), charlie.ID) {
		t.Fatalf("assign history event: %+v", assignEvent)
	}

	claimedTask, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Claim then inspect"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ClaimTask(ctx, charlie.ID, claimedTask.ID, ClaimTaskInput{}); err != nil {
		t.Fatalf("claim task: %v", err)
	}
	claimedHistory, err := store.ListTaskHistory(ctx, bob.ID, claimedTask.ID, 1, 20)
	if err != nil || claimedHistory.Total != 2 {
		t.Fatalf("claimed task history: %+v %v", claimedHistory, err)
	}
	claimEvent := findTaskHistoryAction(t, claimedHistory, "task.claimed")
	if claimEvent.ActorID != charlie.ID {
		t.Fatalf("claim history actor: %+v", claimEvent)
	}
}
