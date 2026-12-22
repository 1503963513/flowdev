package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestLegacyTaskPatchPreservesCollaborationFields exercises the request shape
// emitted by an older client: it sends only version and a classic task field.
// New collaboration fields must remain attached to the task after that edit.
func TestLegacyTaskPatchPreservesCollaborationFields(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	project := taskTestProject(t, store, admin, users)
	configureImageTestStore(t, store, 1<<20, 50)

	categories, err := store.ListProjectCategories(ctx, users["alice"].ID, project.ID)
	if err != nil || len(categories.Items) == 0 {
		t.Fatalf("list categories: %+v %v", categories, err)
	}
	label, err := store.CreateProjectLabel(ctx, users["alice"].ID, project.ID, ProjectLabelInput{Name: "legacy-preserved"})
	if err != nil {
		t.Fatalf("create label: %v", err)
	}
	due := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Microsecond)
	image, err := store.UploadImage(ctx, users["bob"].ID, project.ID, bytes.NewReader(testPNG(t)), "legacy.png")
	if err != nil {
		t.Fatalf("upload image: %v", err)
	}
	parent, err := store.CreateTask(ctx, users["bob"].ID, project.ID, CreateTaskInput{
		Title: "Legacy compatibility parent", Description: "before", Priority: taskPriorityHigh,
		DueAt: &due, CategoryID: &categories.Items[0].ID, LabelIDs: []string{label.ID}, ImageIDs: []string{image.ID},
	})
	if err != nil {
		t.Fatalf("create parent task: %v", err)
	}
	if _, err = store.CreateTaskChecklist(ctx, users["bob"].ID, parent.ID, CreateChecklistInput{Title: "Release checklist"}); err != nil {
		t.Fatalf("create checklist: %v", err)
	}
	child, err := store.CreateSubtask(ctx, users["bob"].ID, parent.ID, CreateSubtaskInput{Title: "Child work"})
	if err != nil {
		t.Fatalf("create subtask: %v", err)
	}
	target, err := store.CreateTask(ctx, users["bob"].ID, project.ID, CreateTaskInput{Title: "Related task"})
	if err != nil {
		t.Fatalf("create related task: %v", err)
	}
	if _, err = store.CreateTaskRelation(ctx, users["bob"].ID, parent.ID, CreateTaskRelationInput{Kind: taskRelationRelated, TaskID: target.ID}); err != nil {
		t.Fatalf("create relation: %v", err)
	}

	h := NewHandler(store)
	body := `{"version":` + jsonNumber(parent.Version) + `,"title":"Edited by legacy client"}`
	w := call(h, http.MethodPatch, "/api/v1/tasks/"+parent.ID, body, sessions["bob"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("legacy patch: %d %s", w.Code, w.Body)
	}
	var edited Task
	if err = json.Unmarshal(w.Body.Bytes(), &edited); err != nil {
		t.Fatalf("decode edited task: %v", err)
	}
	if edited.Title != "Edited by legacy client" || edited.Category == nil || edited.Category.ID != categories.Items[0].ID {
		t.Fatalf("legacy patch changed title/category unexpectedly: %+v", edited)
	}
	if len(edited.Labels) != 1 || edited.Labels[0].ID != label.ID {
		t.Fatalf("legacy patch cleared labels: %+v", edited.Labels)
	}
	if len(edited.Images) != 1 || edited.Images[0].ID != image.ID {
		t.Fatalf("legacy patch cleared images: %+v", edited.Images)
	}
	if edited.DueAt == nil || !edited.DueAt.Equal(due) {
		t.Fatalf("legacy patch changed due date: %v", edited.DueAt)
	}

	stored, err := store.GetTask(ctx, users["bob"].ID, parent.ID)
	if err != nil {
		t.Fatalf("reload edited task: %v", err)
	}
	if stored.SubtaskProgress.Total != 1 || stored.ParentTask != nil {
		t.Fatalf("parent relationship changed after legacy patch: %+v", stored.SubtaskProgress)
	}
	children, err := store.ListSubtasks(ctx, users["bob"].ID, parent.ID)
	if err != nil || len(children.Items) != 1 || children.Items[0].ID != child.ID {
		t.Fatalf("subtask disappeared after legacy patch: %+v %v", children, err)
	}
	checklists, err := store.ListTaskChecklists(ctx, users["bob"].ID, parent.ID)
	if err != nil || len(checklists.Items) != 1 || checklists.Items[0].Title != "Release checklist" {
		t.Fatalf("checklist disappeared after legacy patch: %+v %v", checklists, err)
	}
	relations, err := store.ListTaskRelations(ctx, users["bob"].ID, parent.ID)
	if err != nil || len(relations.Items) != 1 || relations.Items[0].Task.ID != target.ID {
		t.Fatalf("relation disappeared after legacy patch: %+v %v", relations, err)
	}

	legacyBody := `{"title":"Created by legacy client"}`
	w = call(h, http.MethodPost, "/api/v1/projects/"+project.ID+"/tasks", legacyBody, sessions["bob"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("legacy create: %d %s", w.Code, w.Body)
	}
	var created Task
	if err = json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode legacy-created task: %v", err)
	}
	if created.Category != nil || len(created.Labels) != 0 || len(created.Images) != 0 || created.ParentTask != nil {
		t.Fatalf("legacy create unexpectedly populated new fields: %+v", created)
	}
}
