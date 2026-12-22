package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestBulkTasksHTTPPartialSuccessAndRules(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	project := taskTestProject(t, store, admin, users)
	bob, charlie, alice := users["bob"], users["charlie"], users["alice"]
	first, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Bob task", Description: "keep me"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateTask(ctx, charlie.ID, project.ID, CreateTaskInput{Title: "Charlie task"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Other bulk", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID}})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := store.CreateTask(ctx, bob.ID, other.ID, CreateTaskInput{Title: "Other task"})
	if err != nil {
		t.Fatal(err)
	}
	label, err := store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "Bulk label"})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store)
	path := "/api/v1/projects/" + project.ID + "/tasks/bulk"
	request := func(token, op string, ids []string, value any) []bulkTaskResult {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"task_ids": ids, "operation": op, "value": value})
		w := call(h, http.MethodPost, path, string(body), token)
		if w.Code != http.StatusOK {
			t.Fatalf("bulk %s: %d %s", op, w.Code, w.Body)
		}
		var result struct {
			Results []bulkTaskResult `json:"results"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Results
	}
	r := request(sessions["bob"].Token, "priority", []string{first.ID, second.ID, foreign.ID}, "high")
	if len(r) != 3 || !r[0].Success || r[1].Success || r[2].Success || r[1].Error.Code != "forbidden" || r[2].Error.Code != "not_found" {
		t.Fatalf("partial result: %+v", r)
	}
	got, _ := store.GetTask(ctx, bob.ID, first.ID)
	if got.Priority != "high" || got.Description != "keep me" {
		t.Fatalf("unexpected update: %+v", got)
	}
	unchanged, _ := store.GetTask(ctx, bob.ID, second.ID)
	if unchanged.Priority != "normal" {
		t.Fatalf("failed item changed: %+v", unchanged)
	}
	if r = request(sessions["bob"].Token, "add_label", []string{first.ID}, label.ID); !r[0].Success {
		t.Fatalf("add label: %+v", r)
	}
	if r = request(sessions["bob"].Token, "remove_label", []string{first.ID}, label.ID); !r[0].Success {
		t.Fatalf("remove label: %+v", r)
	}
	categories, err := store.ListProjectCategories(ctx, alice.ID, project.ID)
	if err != nil || len(categories.Items) == 0 {
		t.Fatalf("categories: %+v %v", categories, err)
	}
	if r = request(sessions["bob"].Token, "category", []string{first.ID}, categories.Items[0].ID); !r[0].Success {
		t.Fatalf("category: %+v", r)
	}
	if r = request(sessions["bob"].Token, "category", []string{first.ID}, nil); !r[0].Success {
		t.Fatalf("clear category: %+v", r)
	}
	due := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
	if r = request(sessions["bob"].Token, "due_at", []string{first.ID}, due); !r[0].Success {
		t.Fatalf("due: %+v", r)
	}
	if r = request(sessions["bob"].Token, "due_at", []string{first.ID}, nil); !r[0].Success {
		t.Fatalf("clear due: %+v", r)
	}
	if r = request(sessions["alice"].Token, "assignee", []string{first.ID}, bob.ID); !r[0].Success {
		t.Fatalf("assign: %+v", r)
	}
	if r = request(sessions["alice"].Token, "assignee", []string{first.ID}, charlie.ID); !r[0].Success {
		t.Fatalf("transfer: %+v", r)
	}
	stale := got.Version
	if err = store.ClearBulkAssignee(ctx, alice.ID, project.ID, first.ID, stale); err != ErrTaskConflict {
		t.Fatalf("stale clear should fail: %v", err)
	}
	if r = request(sessions["alice"].Token, "assignee", []string{first.ID}, nil); !r[0].Success {
		t.Fatalf("clear assignee: %+v", r)
	}
	got, _ = store.GetTask(ctx, bob.ID, first.ID)
	if got.Assignee != nil || got.Priority != "high" || got.Category != nil || got.DueAt != nil || len(got.Labels) != 0 {
		t.Fatalf("clear lost fields: %+v", got)
	}
	history, err := store.ListTaskHistory(ctx, bob.ID, first.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	findTaskHistoryAction(t, history, "task.unassigned")
	if len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, first.ID, "task.unassigned")) != 1 {
		t.Fatal("creator did not receive clearing notification")
	}
	if len(notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, first.ID, "task.transferred")) != 1 {
		t.Fatal("new assignee did not receive transfer notification")
	}
	inProgress, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "In progress", AssigneeID: &bob.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.StartTask(ctx, bob.ID, inProgress.ID, TaskVersionInput{}); err != nil {
		t.Fatal(err)
	}
	if r = request(sessions["alice"].Token, "assignee", []string{inProgress.ID}, nil); r[0].Success || r[0].Error.Code != "invalid_task_transition" {
		t.Fatalf("clear in-progress assignee: %+v", r)
	}
	gotProgress, err := store.GetTask(ctx, bob.ID, inProgress.ID)
	if err != nil || gotProgress.Assignee == nil || gotProgress.Assignee.ID != bob.ID || gotProgress.Status != "in_progress" {
		t.Fatalf("failed clear changed task: %+v %v", gotProgress, err)
	}
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	r = request(sessions["alice"].Token, "priority", []string{first.ID}, "low")
	if r[0].Success || r[0].Error.Code != "project_archived" {
		t.Fatalf("archived result: %+v", r)
	}
	if w := call(h, http.MethodPost, path, `{"task_ids":["1"],"operation":"priority"}`, sessions["alice"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid input: %d", w.Code)
	}
}
