package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func dashboardTaskByID(t *testing.T, items []DashboardTask, id string) DashboardTask {
	t.Helper()
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("task %s not found in %+v", id, items)
	return DashboardTask{}
}

func dashboardActivityByAction(t *testing.T, items []DashboardActivity, action, taskID string) DashboardActivity {
	t.Helper()
	for _, item := range items {
		if item.Action == action && item.TaskID == taskID {
			return item
		}
	}
	t.Fatalf("activity %s for task %s not found in %+v", action, taskID, items)
	return DashboardActivity{}
}

func TestPostgresDashboardOverviewPermissionsAndActivity(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	now := time.Now().UTC().Truncate(time.Microsecond)

	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Dashboard delivery", Description: "Dashboard verification",
		AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The system administrator is deliberately not a member of this project.
	otherProject, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Other dashboard project", AdminIDs: []string{charlie.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	archivedProject, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Archived dashboard project", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	charlieID := charlie.ID
	aliceID := alice.ID
	bobID := bob.ID
	mustCreateTask := func(actorID, projectID, title string, assigneeID *string, dueAt *time.Time) Task {
		t.Helper()
		task, createErr := store.CreateTask(ctx, actorID, projectID, CreateTaskInput{Title: title, AssigneeID: assigneeID, DueAt: dueAt})
		if createErr != nil {
			t.Fatalf("create task %q: %v", title, createErr)
		}
		return task
	}
	mustAction := func(name string, task Task, action func() (Task, error)) Task {
		t.Helper()
		updated, actionErr := action()
		if actionErr != nil {
			t.Fatalf("%s: %v", name, actionErr)
		}
		return updated
	}

	past := now.Add(-2 * time.Hour)
	soon := now.Add(5 * time.Minute)
	withinDay := now.Add(10 * time.Hour)
	overDay := now.Add(25 * time.Hour)
	otherSoon := now.Add(3 * time.Hour)

	mustCreateTask(bob.ID, project.ID, "Unassigned backlog", nil, nil)
	overduePending := mustCreateTask(alice.ID, project.ID, "Overdue follow-up", &bobID, &past)
	inProgress := mustCreateTask(alice.ID, project.ID, "Handoff in progress", &bobID, &withinDay)
	inProgress = mustAction("start handoff", inProgress, func() (Task, error) { return store.StartTask(ctx, bob.ID, inProgress.ID, TaskVersionInput{}) })
	inProgress = mustAction("transfer handoff", inProgress, func() (Task, error) {
		return store.TransferTask(ctx, bob.ID, inProgress.ID, TransferTaskInput{AssigneeID: charlie.ID})
	})
	pendingReview := mustCreateTask(bob.ID, project.ID, "Awaiting review", &aliceID, &overDay)
	pendingReview = mustAction("start review work", pendingReview, func() (Task, error) { return store.StartTask(ctx, alice.ID, pendingReview.ID, TaskVersionInput{}) })
	pendingReview = mustAction("submit review work", pendingReview, func() (Task, error) { return store.SubmitTask(ctx, alice.ID, pendingReview.ID, TaskVersionInput{}) })
	completed := mustCreateTask(bob.ID, project.ID, "Completed work", &aliceID, &past)
	completed = mustAction("start completed work", completed, func() (Task, error) { return store.StartTask(ctx, alice.ID, completed.ID, TaskVersionInput{}) })
	completed = mustAction("submit completed work", completed, func() (Task, error) { return store.SubmitTask(ctx, alice.ID, completed.ID, TaskVersionInput{}) })
	completed = mustAction("accept completed work", completed, func() (Task, error) { return store.AcceptTask(ctx, bob.ID, completed.ID, TaskAcceptInput{}) })
	cancelled := mustCreateTask(alice.ID, project.ID, "Cancelled urgent work", &bobID, &soon)
	cancelled = mustAction("cancel urgent work", cancelled, func() (Task, error) { return store.CancelTask(ctx, alice.ID, cancelled.ID, TaskCancelInput{}) })
	dueFirst := mustCreateTask(alice.ID, project.ID, "Due in five minutes", &charlieID, &soon)
	otherVisibleToAdmin := mustCreateTask(admin.User.ID, otherProject.ID, "Admin visible work", &charlieID, &otherSoon)
	otherVisibleToAdmin = mustAction("start other project work", otherVisibleToAdmin, func() (Task, error) {
		return store.StartTask(ctx, charlie.ID, otherVisibleToAdmin.ID, TaskVersionInput{})
	})
	archivedOverdue := mustCreateTask(alice.ID, archivedProject.ID, "Archived overdue work", &bobID, &past)
	if _, err = store.ArchiveProject(ctx, admin.User.ID, archivedProject.ID); err != nil {
		t.Fatal(err)
	}

	member, err := store.GetDashboard(ctx, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if member.GeneratedAt.IsZero() || !member.DueSoonUntil.Equal(member.GeneratedAt.Add(24*time.Hour)) {
		t.Fatalf("invalid dashboard time window: %+v", member)
	}
	wantOverview := DashboardOverview{
		ProjectCount: 1, Unfinished: 5, MyTodo: 1, MyReview: 1, Unassigned: 1, Overdue: 1, DueSoon: 2,
		ByStatus: DashboardStatusCounts{Pending: 3, InProgress: 1, PendingAcceptance: 1, Completed: 1, Cancelled: 1},
	}
	if member.Overview != wantOverview {
		t.Fatalf("member overview = %+v, want %+v", member.Overview, wantOverview)
	}
	if len(member.DueSoon) != 2 || member.DueSoon[0].ID != dueFirst.ID || member.DueSoon[1].ID != inProgress.ID {
		t.Fatalf("member due soon = %+v", member.DueSoon)
	}
	firstDue := member.DueSoon[0]
	if firstDue.Number != dueFirst.Number || firstDue.Title != dueFirst.Title || firstDue.ProjectID != project.ID || firstDue.ProjectName != project.Name || firstDue.Status != taskStatusPending || firstDue.Priority != taskPriorityNormal || firstDue.Overdue || !firstDue.DueAt.Equal(soon) || firstDue.Assignee == nil || firstDue.Assignee.ID != charlie.ID || firstDue.Assignee.DisplayName != charlie.DisplayName {
		t.Fatalf("unexpected due task: %+v", firstDue)
	}
	if member.DueSoon[1].Assignee == nil || member.DueSoon[1].Assignee.ID != charlie.ID || member.DueSoon[1].Status != taskStatusInProgress {
		t.Fatalf("transferred task has wrong assignee/status: %+v", member.DueSoon[1])
	}
	if len(member.Overdue) != 1 {
		t.Fatalf("member overdue = %+v", member.Overdue)
	}
	overdue := member.Overdue[0]
	if overdue.ID != overduePending.ID || !overdue.Overdue || overdue.Status != taskStatusPending || overdue.Assignee == nil || overdue.Assignee.ID != bob.ID || !overdue.DueAt.Equal(past) {
		t.Fatalf("unexpected overdue task: %+v", overdue)
	}

	if len(member.Activity) == 0 {
		t.Fatal("expected recent workflow activity")
	}
	allowed := map[string]bool{
		"task.assigned": true, "task.claimed": true, "task.transferred": true, "task.member_removed": true,
		"task.started": true, "task.submitted": true, "task.accepted": true, "task.rejected": true,
		"task.cancelled": true, "task.reopened": true,
	}
	for i, item := range member.Activity {
		if !allowed[item.Action] {
			t.Fatalf("unexpected activity action %q", item.Action)
		}
		if item.TaskID == otherVisibleToAdmin.ID || item.TaskID == archivedOverdue.ID {
			t.Fatalf("dashboard leaked inaccessible/archived activity: %+v", item)
		}
		if item.ID == "" || item.TaskID == "" || item.TaskNumber == "" || item.TaskTitle == "" || item.ProjectID == "" || item.ProjectName == "" || item.ActorID == "" || item.ActorUsername == "" || item.ActorName == "" || item.CreatedAt.IsZero() || len(item.Details) == 0 {
			t.Fatalf("incomplete activity item: %+v", item)
		}
		if i > 0 && item.CreatedAt.After(member.Activity[i-1].CreatedAt) {
			t.Fatalf("activity is not newest first: %+v", member.Activity)
		}
	}
	transfer := dashboardActivityByAction(t, member.Activity, "task.transferred", inProgress.ID)
	if transfer.ActorID != bob.ID || transfer.TaskTitle != inProgress.Title || transfer.ProjectName != project.Name {
		t.Fatalf("unexpected transfer activity: %+v", transfer)
	}
	var transferDetails struct {
		From struct {
			ID string `json:"id"`
		} `json:"from"`
		To struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"to"`
	}
	if err = json.Unmarshal(transfer.Details, &transferDetails); err != nil || transferDetails.From.ID != bob.ID || transferDetails.To.ID != charlie.ID || transferDetails.To.DisplayName != charlie.DisplayName {
		t.Fatalf("transfer details = %s err=%v", transfer.Details, err)
	}
	for _, pair := range []struct{ action, taskID string }{
		{"task.assigned", overduePending.ID}, {"task.started", inProgress.ID}, {"task.submitted", pendingReview.ID},
		{"task.accepted", completed.ID}, {"task.cancelled", cancelled.ID},
	} {
		dashboardActivityByAction(t, member.Activity, pair.action, pair.taskID)
	}

	manager, err := store.GetDashboard(ctx, admin.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantManagerOverview := DashboardOverview{
		ProjectCount: 2, Unfinished: 6, MyTodo: 0, MyReview: 1, Unassigned: 1, Overdue: 1, DueSoon: 3,
		ByStatus: DashboardStatusCounts{Pending: 3, InProgress: 2, PendingAcceptance: 1, Completed: 1, Cancelled: 1},
	}
	if manager.Overview != wantManagerOverview {
		t.Fatalf("system admin overview = %+v, want %+v", manager.Overview, wantManagerOverview)
	}
	if len(manager.DueSoon) != 3 || manager.DueSoon[0].ID != dueFirst.ID || manager.DueSoon[1].ID != otherVisibleToAdmin.ID || manager.DueSoon[2].ID != inProgress.ID {
		t.Fatalf("system admin due soon = %+v", manager.DueSoon)
	}
	for _, item := range append(append([]DashboardTask{}, manager.DueSoon...), manager.Overdue...) {
		if item.ID == archivedOverdue.ID || item.ProjectID == archivedProject.ID {
			t.Fatalf("archived project leaked into system admin deadlines: %+v", item)
		}
	}
	dashboardActivityByAction(t, manager.Activity, "task.started", otherVisibleToAdmin.ID)
	for _, item := range manager.Activity {
		if item.TaskID == archivedOverdue.ID || item.ProjectID == archivedProject.ID {
			t.Fatalf("archived project leaked into system admin activity: %+v", item)
		}
	}

	outsider, err := store.GetDashboard(ctx, dora.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outsider.Overview != (DashboardOverview{}) || outsider.DueSoon == nil || outsider.Overdue == nil || outsider.Activity == nil || len(outsider.DueSoon)+len(outsider.Overdue)+len(outsider.Activity) != 0 {
		t.Fatalf("non-member dashboard = %+v", outsider)
	}

	// Exercise authentication and JSON serialization through the real HTTP route.
	response := call(NewHandler(store), http.MethodGet, "/api/v1/dashboard", "", sessions["bob"].Token)
	if response.Code != http.StatusOK {
		t.Fatalf("HTTP dashboard status=%d body=%s", response.Code, response.Body.String())
	}
	var throughHTTP Dashboard
	if err = json.Unmarshal(response.Body.Bytes(), &throughHTTP); err != nil {
		t.Fatal(err)
	}
	if throughHTTP.Overview != wantOverview || len(throughHTTP.DueSoon) != 2 || len(throughHTTP.Overdue) != 1 || len(throughHTTP.Activity) != len(member.Activity) {
		t.Fatalf("HTTP dashboard differs from store result: %+v", throughHTTP)
	}
	if got := call(NewHandler(store), http.MethodGet, "/api/v1/dashboard", "", "").Code; got != http.StatusUnauthorized {
		t.Fatalf("anonymous HTTP dashboard status=%d", got)
	}
}
