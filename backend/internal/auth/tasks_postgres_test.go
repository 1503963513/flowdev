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

func taskStringPtr(value string) *string { return &value }
func taskInt64Ptr(value int64) *int64    { return &value }

func taskTestProject(t *testing.T, store *Postgres, admin Session, users map[string]User) Project {
	t.Helper()
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project, err := store.CreateProject(context.Background(), admin.User.ID, CreateProjectInput{
		Name: "Task Delivery", Description: "Task module verification",
		AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatalf("create task test project: %v", err)
	}
	return project
}

func TestPostgresTaskLifecycleAndPermissions(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)

	future := time.Now().Add(36 * time.Hour).UTC().Truncate(time.Microsecond)
	aliceID := alice.ID
	first, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{
		Title: "  Fix login  ", Description: "  Banner disappears  ", AssigneeID: &aliceID, DueAt: &future,
	})
	if err != nil {
		t.Fatalf("create assigned task: %v", err)
	}
	if !strings.HasPrefix(first.Number, "FD-") || len(first.Number) != 9 || first.Title != "Fix login" || first.Description != "Banner disappears" || first.Priority != taskPriorityNormal || first.Status != taskStatusPending || first.Version != 1 {
		t.Fatalf("unexpected created task defaults: %+v", first)
	}
	if first.Creator.ID != bob.ID || first.Creator.DisplayName != bob.DisplayName || first.Assignee == nil || first.Assignee.ID != alice.ID {
		t.Fatalf("unexpected task people: %+v", first)
	}
	if !first.CanEdit || first.CanAssign || first.CanClaim || first.ProjectName != project.Name || first.ProjectArchived {
		t.Fatalf("unexpected creator capabilities: %+v", first)
	}
	if first.DueAt == nil || !first.DueAt.Equal(future) {
		t.Fatalf("due date not preserved: %v vs %v", first.DueAt, future)
	}

	memberView, err := store.GetTask(ctx, charlie.ID, first.ID)
	if err != nil {
		t.Fatalf("ordinary member view: %v", err)
	}
	if memberView.CanEdit || memberView.CanAssign || memberView.CanClaim {
		t.Fatalf("ordinary member received mutation capabilities: %+v", memberView)
	}
	if _, err = store.GetTask(ctx, dora.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member inspected task: %v", err)
	}

	past := time.Now().Add(-2 * time.Hour).UTC()
	second, err := store.CreateTask(ctx, charlie.ID, project.ID, CreateTaskInput{
		Title: "Investigate crash", Description: "Stack trace attached later", Priority: taskPriorityUrgent, DueAt: &past,
	})
	if err != nil {
		t.Fatalf("create unassigned task: %v", err)
	}
	if second.Assignee != nil || !second.Overdue || second.Priority != taskPriorityUrgent || second.CanAssign || !second.CanClaim {
		t.Fatalf("unexpected unassigned task view: %+v", second)
	}
	aliceView, err := store.GetTask(ctx, alice.ID, second.ID)
	if err != nil || !aliceView.CanAssign || !aliceView.CanClaim || !aliceView.CanEdit {
		t.Fatalf("project administrator task capabilities: %+v %v", aliceView, err)
	}
	bobView, err := store.GetTask(ctx, bob.ID, second.ID)
	if err != nil || bobView.CanEdit || bobView.CanAssign || !bobView.CanClaim {
		t.Fatalf("member task capabilities: %+v %v", bobView, err)
	}
	adminView, err := store.GetTask(ctx, admin.User.ID, second.ID)
	if err != nil || !adminView.CanEdit || !adminView.CanAssign || adminView.CanClaim {
		t.Fatalf("system administrator task capabilities: %+v %v", adminView, err)
	}

	bobID := bob.ID
	third, err := store.CreateTask(ctx, admin.User.ID, project.ID, CreateTaskInput{Title: "Admin created", AssigneeID: &bobID})
	if err != nil {
		t.Fatalf("system administrator create task: %v", err)
	}
	if third.Creator.ID != admin.User.ID || third.Assignee == nil || third.Assignee.ID != bob.ID || third.Number == first.Number || third.Number == second.Number {
		t.Fatalf("unexpected admin-created task: %+v", third)
	}

	invalidDora := dora.ID
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Bad owner", AssigneeID: &invalidDora}); err == nil {
		t.Fatal("non-member assignee accepted")
	} else {
		var validation *ValidationErrors
		if !errors.As(err, &validation) || len(validation.Errors) == 0 || validation.Errors[0].Field != "assignee_id" {
			t.Fatalf("expected assignee validation, got %v", err)
		}
	}
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "   "}); err == nil {
		t.Fatal("empty task title accepted")
	}
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Bad priority", Priority: "critical"}); err == nil {
		t.Fatal("unknown priority accepted")
	}
	if _, err = store.CreateTask(ctx, dora.ID, project.ID, CreateTaskInput{Title: "Outsider"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member created task: %v", err)
	}

	projectDetail, err := store.GetProject(ctx, alice.ID, project.ID)
	if err != nil || projectDetail.Project.UnfinishedTaskCount != 3 {
		t.Fatalf("project unfinished task count: %+v %v", projectDetail.Project, err)
	}

	listed, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{})
	if err != nil || listed.Total != 3 || len(listed.Items) != 3 || listed.Page != 1 || listed.PageSize != 50 {
		t.Fatalf("default project task list: %+v %v", listed, err)
	}
	unassigned, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{Unassigned: true})
	if err != nil || unassigned.Total != 1 || len(unassigned.Items) != 1 || unassigned.Items[0].ID != second.ID {
		t.Fatalf("unassigned filter: %+v %v", unassigned, err)
	}
	byNumber, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{Query: strings.ToLower(second.Number)})
	if err != nil || byNumber.Total != 1 || byNumber.Items[0].ID != second.ID {
		t.Fatalf("task number search: %+v %v", byNumber, err)
	}
	byPriority, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{Priority: taskPriorityUrgent})
	if err != nil || byPriority.Total != 1 || byPriority.Items[0].ID != second.ID {
		t.Fatalf("priority filter: %+v %v", byPriority, err)
	}
	byAssignee, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{AssigneeID: bob.ID})
	if err != nil || byAssignee.Total != 1 || byAssignee.Items[0].ID != third.ID {
		t.Fatalf("assignee filter: %+v %v", byAssignee, err)
	}
	dueSorted, err := store.ListProjectTasks(ctx, alice.ID, project.ID, TaskFilter{Sort: "due_asc"})
	if err != nil || len(dueSorted.Items) != 3 || dueSorted.Items[0].ID != second.ID || dueSorted.Items[1].ID != first.ID || dueSorted.Items[2].ID != third.ID {
		t.Fatalf("due date sorting: %+v %v", dueSorted, err)
	}
	if _, err = store.ListProjectTasks(ctx, alice.ID, project.ID, TaskFilter{Status: "broken"}); !errors.Is(err, ErrInvalidTaskFilter) {
		t.Fatalf("invalid status filter: %v", err)
	}
	if _, err = store.ListProjectTasks(ctx, alice.ID, project.ID, TaskFilter{Priority: "broken"}); !errors.Is(err, ErrInvalidTaskFilter) {
		t.Fatalf("invalid priority filter: %v", err)
	}
	if _, err = store.ListProjectTasks(ctx, alice.ID, project.ID, TaskFilter{AssigneeID: bob.ID, Unassigned: true}); !errors.Is(err, ErrInvalidTaskFilter) {
		t.Fatalf("conflicting assignee filters: %v", err)
	}
	if _, err = store.ListProjectTasks(ctx, dora.ID, project.ID, TaskFilter{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider project task list: %v", err)
	}

	bobTodo, err := store.ListMyTasks(ctx, bob.ID, MyTaskFilter{})
	if err != nil || bobTodo.Total != 1 || bobTodo.Items[0].ID != third.ID {
		t.Fatalf("bob todo: %+v %v", bobTodo, err)
	}
	aliceTodo, err := store.ListMyTasks(ctx, alice.ID, MyTaskFilter{Scope: "todo"})
	if err != nil || aliceTodo.Total != 1 || aliceTodo.Items[0].ID != first.ID {
		t.Fatalf("alice todo: %+v %v", aliceTodo, err)
	}
	bobCreated, err := store.ListMyTasks(ctx, bob.ID, MyTaskFilter{Scope: "created"})
	if err != nil || bobCreated.Total != 1 || bobCreated.Items[0].ID != first.ID {
		t.Fatalf("bob created tasks: %+v %v", bobCreated, err)
	}
	charlieCreated, err := store.ListMyTasks(ctx, charlie.ID, MyTaskFilter{Scope: "created"})
	if err != nil || charlieCreated.Total != 1 || charlieCreated.Items[0].ID != second.ID {
		t.Fatalf("charlie created tasks: %+v %v", charlieCreated, err)
	}
	review, err := store.ListMyTasks(ctx, alice.ID, MyTaskFilter{Scope: "review"})
	if err != nil || review.Total != 0 {
		t.Fatalf("empty review list: %+v %v", review, err)
	}
	if _, err = store.ListMyTasks(ctx, bob.ID, MyTaskFilter{Scope: "unknown"}); !errors.Is(err, ErrInvalidTaskFilter) {
		t.Fatalf("invalid personal scope: %v", err)
	}
	if _, err = store.ListMyTasks(ctx, bob.ID, MyTaskFilter{Scope: "todo", ProjectID: "invalid"}); !errors.Is(err, ErrInvalidTaskFilter) {
		t.Fatalf("invalid project filter: %v", err)
	}

	// Ordinary members cannot edit someone else's task or assign unassigned work.
	if _, err = store.UpdateTask(ctx, charlie.ID, first.ID, UpdateTaskInput{Version: first.Version, Title: taskStringPtr("Hijack")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member edited task: %v", err)
	}
	if _, err = store.UpdateTask(ctx, dora.ID, first.ID, UpdateTaskInput{Version: first.Version, Title: taskStringPtr("Hijack")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member edited task: %v", err)
	}
	if _, err = store.AssignTask(ctx, bob.ID, second.ID, AssignTaskInput{AssigneeID: bob.ID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member assigned unassigned task: %v", err)
	}
	if _, err = store.AssignTask(ctx, dora.ID, second.ID, AssignTaskInput{AssigneeID: bob.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member assigned task: %v", err)
	}

	updated, err := store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{
		Version: first.Version, Title: taskStringPtr("  Fix login flow  "), Description: taskStringPtr("Updated description"),
		Priority: taskStringPtr(taskPriorityHigh), DueAt: OptionalTaskTime{Set: true, Value: nil},
	})
	if err != nil {
		t.Fatalf("creator update task: %v", err)
	}
	if updated.Version != 2 || updated.Title != "Fix login flow" || updated.Description != "Updated description" || updated.Priority != taskPriorityHigh || updated.DueAt != nil {
		t.Fatalf("unexpected updated task: %+v", updated)
	}
	if _, err = store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: first.Version, Description: taskStringPtr("Stale write")}); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("stale edit did not conflict: %v", err)
	}
	afterConflict, err := store.GetTask(ctx, bob.ID, first.ID)
	if err != nil || afterConflict.Description != "Updated description" || afterConflict.Version != 2 {
		t.Fatalf("conflicting update changed task: %+v %v", afterConflict, err)
	}
	updated, err = store.UpdateTask(ctx, alice.ID, first.ID, UpdateTaskInput{Version: updated.Version, Description: taskStringPtr("Assignee update")})
	if err != nil || updated.Version != 3 || updated.Description != "Assignee update" {
		t.Fatalf("assignee update task: %+v %v", updated, err)
	}
	updated, err = store.UpdateTask(ctx, admin.User.ID, first.ID, UpdateTaskInput{Version: updated.Version, Priority: taskStringPtr(taskPriorityLow)})
	if err != nil || updated.Version != 4 || updated.Priority != taskPriorityLow {
		t.Fatalf("system administrator update task: %+v %v", updated, err)
	}
	if _, err = store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: updated.Version}); err == nil {
		t.Fatal("empty update accepted")
	}
	if _, err = store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: 0, Title: taskStringPtr("No version")}); err == nil {
		t.Fatal("missing version accepted")
	}
	oldDue := time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err = store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: updated.Version, DueAt: OptionalTaskTime{Set: true, Value: &oldDue}}); err == nil {
		t.Fatal("out-of-range due date accepted")
	}

	// Project administrators assign unassigned tasks; claims are first-writer-wins.
	badAssignee := dora.ID
	if _, err = store.AssignTask(ctx, alice.ID, second.ID, AssignTaskInput{AssigneeID: badAssignee}); err == nil {
		t.Fatal("project administrator assigned non-member")
	}
	assigned, err := store.AssignTask(ctx, alice.ID, second.ID, AssignTaskInput{AssigneeID: charlie.ID, Version: taskInt64Ptr(second.Version)})
	if err != nil || assigned.Assignee == nil || assigned.Assignee.ID != charlie.ID || assigned.Version != second.Version+1 {
		t.Fatalf("assign unassigned task: %+v %v", assigned, err)
	}
	if _, err = store.AssignTask(ctx, alice.ID, second.ID, AssignTaskInput{AssigneeID: bob.ID}); !errors.Is(err, ErrTaskAlreadyAssigned) {
		t.Fatalf("reassign through assign endpoint: %v", err)
	}

	fourth, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Claim me"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimTask(ctx, bob.ID, fourth.ID, ClaimTaskInput{})
	if err != nil || claimed.Assignee == nil || claimed.Assignee.ID != bob.ID || claimed.Version != fourth.Version+1 {
		t.Fatalf("claim task: %+v %v", claimed, err)
	}
	if _, err = store.ClaimTask(ctx, charlie.ID, fourth.ID, ClaimTaskInput{}); !errors.Is(err, ErrTaskAlreadyAssigned) {
		t.Fatalf("second claim succeeded: %v", err)
	}
	fifth, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Admin cannot claim"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ClaimTask(ctx, admin.User.ID, fifth.ID, ClaimTaskInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member system administrator claimed task: %v", err)
	}
	sixth, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Archive target"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatalf("archive project: %v", err)
	}
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Blocked"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("task created in archived project: %v", err)
	}
	if _, err = store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: updated.Version, Title: taskStringPtr("Blocked")}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived task edited: %v", err)
	}
	if _, err = store.AssignTask(ctx, alice.ID, sixth.ID, AssignTaskInput{AssigneeID: bob.ID}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("task assigned in archived project: %v", err)
	}
	if _, err = store.ClaimTask(ctx, bob.ID, sixth.ID, ClaimTaskInput{}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("task claimed in archived project: %v", err)
	}
	archivedView, err := store.GetTask(ctx, bob.ID, first.ID)
	if err != nil || !archivedView.ProjectArchived || archivedView.CanEdit || archivedView.CanAssign || archivedView.CanClaim {
		t.Fatalf("archived task remained editable: %+v %v", archivedView, err)
	}
	if list, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{Status: "all"}); err != nil || list.Total != 6 {
		t.Fatalf("archived project task list: %+v %v", list, err)
	}
	if _, err = store.RestoreProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatalf("restore project: %v", err)
	}
	restoredAssign, err := store.AssignTask(ctx, alice.ID, sixth.ID, AssignTaskInput{AssigneeID: bob.ID})
	if err != nil || restoredAssign.Assignee == nil || restoredAssign.Assignee.ID != bob.ID {
		t.Fatalf("assign after restore: %+v %v", restoredAssign, err)
	}

	// Removing a member cuts off every task view and personal entry immediately.
	if err = store.RemoveProjectMember(ctx, alice.ID, project.ID, bob.ID); err != nil {
		t.Fatalf("remove bob from project: %v", err)
	}
	if _, err = store.GetTask(ctx, bob.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member still viewed task: %v", err)
	}
	if _, err = store.UpdateTask(ctx, bob.ID, third.ID, UpdateTaskInput{Version: third.Version, Title: taskStringPtr("Still here")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member edited task: %v", err)
	}
	if todo, err := store.ListMyTasks(ctx, bob.ID, MyTaskFilter{Scope: "todo"}); err != nil || todo.Total != 0 {
		t.Fatalf("removed member todo still exposed tasks: %+v %v", todo, err)
	}
	historical, err := store.GetTask(ctx, alice.ID, third.ID)
	if err != nil || historical.Status != taskStatusPending || historical.Assignee != nil {
		t.Fatalf("pending task was not returned to the unassigned queue after member removal: %+v %v", historical, err)
	}
}

func TestPostgresTaskConcurrentClaimAndUpdate(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project := taskTestProject(t, store, admin, users)
	task, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Claim race"})
	if err != nil {
		t.Fatal(err)
	}
	type claimResult struct {
		user string
		task Task
		err  error
	}
	results := make(chan claimResult, 2)
	var wg sync.WaitGroup
	for _, user := range []User{bob, charlie} {
		wg.Add(1)
		go func(actor User) {
			defer wg.Done()
			claimed, claimErr := store.ClaimTask(ctx, actor.ID, task.ID, ClaimTaskInput{})
			results <- claimResult{user: actor.ID, task: claimed, err: claimErr}
		}(user)
	}
	wg.Wait()
	close(results)
	successes := 0
	var claimed Task
	var winner string
	for result := range results {
		if result.err == nil {
			successes++
			claimed = result.task
			winner = result.user
		} else if !errors.Is(result.err, ErrTaskAlreadyAssigned) {
			t.Fatalf("unexpected concurrent claim error: %v", result.err)
		}
	}
	if successes != 1 || claimed.Assignee == nil || claimed.Assignee.ID != winner {
		t.Fatalf("concurrent claim outcomes: successes=%d claimed=%+v winner=%s", successes, claimed, winner)
	}

	editResults := make(chan error, 2)
	var editWG sync.WaitGroup
	winnerUser := bob
	if winner == charlie.ID {
		winnerUser = charlie
	}
	for _, actor := range []User{alice, winnerUser} {
		editWG.Add(1)
		go func(editor User) {
			defer editWG.Done()
			_, updateErr := store.UpdateTask(ctx, editor.ID, task.ID, UpdateTaskInput{Version: claimed.Version, Description: taskStringPtr("Concurrent update")})
			editResults <- updateErr
		}(actor)
	}
	editWG.Wait()
	close(editResults)
	updatedCount := 0
	for editErr := range editResults {
		if editErr == nil {
			updatedCount++
		} else if !errors.Is(editErr, ErrTaskConflict) {
			t.Fatalf("unexpected concurrent edit error: %v", editErr)
		}
	}
	final, err := store.GetTask(ctx, alice.ID, task.ID)
	if err != nil || updatedCount != 1 || final.Version != claimed.Version+1 || final.Description != "Concurrent update" {
		t.Fatalf("concurrent edit final state: updated=%d task=%+v err=%v", updatedCount, final, err)
	}
}

func TestTaskHTTPRoutesAndErrors(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project := taskTestProject(t, store, admin, users)
	h := NewHandler(store)

	if w := call(h, "GET", "/api/v1/tasks", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous task list: %d %s", w.Code, w.Body)
	}
	longDescription := strings.Repeat("a", maxTaskDescriptionLength)
	future := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	createBody, _ := json.Marshal(CreateTaskInput{Title: "HTTP task", Description: longDescription, DueAt: func() *time.Time {
		parsed, _ := time.Parse(time.RFC3339, future)
		return &parsed
	}()})
	if len(createBody) < 4096 {
		t.Fatalf("test body did not exceed legacy 4KB limit: %d", len(createBody))
	}
	w := call(h, "POST", "/api/v1/projects/"+project.ID+"/tasks", string(createBody), sessions["bob"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("create task over HTTP: %d %s", w.Code, w.Body)
	}
	var task Task
	if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil || task.ID == "" || len(task.Description) != maxTaskDescriptionLength || task.Title != "HTTP task" || task.DueAt == nil {
		t.Fatalf("create task response: %+v %v", task, err)
	}

	if w = call(h, "GET", "/api/v1/tasks/"+task.ID, "", sessions["charlie"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"can_edit":false`) {
		t.Fatalf("member task detail: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/tasks/"+task.ID, "", sessions["dora"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("outsider task detail: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/tasks?status=bogus", "", sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid task status query: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/tasks?unassigned=not-bool", "", sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid unassigned query: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/tasks", `{"title":"Unknown","extra":true}`, sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown create field: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/tasks", `{"title":"`+strings.Repeat("x", maxTaskTitleLength+1)+`"}`, sessions["bob"].Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("overlong task title: %d %s", w.Code, w.Body)
	}

	patchBody := `{"version":1,"title":"Updated over HTTP","due_at":null}`
	w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, patchBody, sessions["bob"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("update task over HTTP: %d %s", w.Code, w.Body)
	}
	var updated Task
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil || updated.Version != 2 || updated.Title != "Updated over HTTP" || updated.DueAt != nil {
		t.Fatalf("update task response: %+v %v", updated, err)
	}
	if w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, `{"version":1,"title":"Stale"}`, sessions["bob"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "task_conflict") {
		t.Fatalf("stale task update: %d %s", w.Code, w.Body)
	}
	if w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, `{"version":2,"status":"completed"}`, sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("update accepted workflow field: %d %s", w.Code, w.Body)
	}

	assignBody := `{"assignee_id":"` + bob.ID + `"}`
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/assign", assignBody, sessions["alice"].Token); w.Code != http.StatusOK {
		t.Fatalf("assign task over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/assign", assignBody, sessions["bob"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("ordinary member assign over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/claim", `{}`, sessions["charlie"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "task_already_assigned") {
		t.Fatalf("claim assigned task over HTTP: %d %s", w.Code, w.Body)
	}
	claimTask, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "HTTP claim"})
	if err != nil {
		t.Fatal(err)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+claimTask.ID+"/claim", "", sessions["charlie"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"display_name":"`+escapeJSON(charlie.DisplayName)+`"`) {
		t.Fatalf("claim task over HTTP: %d %s", w.Code, w.Body)
	}

	w = call(h, "GET", "/api/v1/tasks?scope=todo", "", sessions["bob"].Token)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"`+task.ID+`"`) {
		t.Fatalf("personal todo over HTTP: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/tasks?scope=bad", "", sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid personal scope over HTTP: %d %s", w.Code, w.Body)
	}

	credentials, err := store.CreateUsers(ctx, admin.User.ID, []CreateAccountInput{{Username: "temp-task-user", DisplayName: "Temp Task User"}})
	if err != nil {
		t.Fatal(err)
	}
	tempSession, err := store.Login(ctx, credentials[0].User.Username, credentials[0].TemporaryPassword, false)
	if err != nil || !tempSession.MustChangePassword {
		t.Fatalf("temporary user login: %+v %v", tempSession, err)
	}
	if w = call(h, "GET", "/api/v1/tasks", "", tempSession.Token); w.Code != http.StatusForbidden {
		t.Fatalf("must-change-password session accessed tasks: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/tasks", "", tempSession.Token); w.Code != http.StatusForbidden {
		t.Fatalf("must-change-password session accessed project tasks: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/tasks/not-a-number", "", sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid task path ID: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/tasks/"+task.ID, "", sessions["dora"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("outsider task detail: %d %s", w.Code, w.Body)
	}
}

func escapeJSON(value string) string {
	raw, _ := json.Marshal(value)
	return strings.Trim(string(raw), `"`)
}
