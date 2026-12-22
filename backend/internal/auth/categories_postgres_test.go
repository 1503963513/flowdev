package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func categoryNames(items []ProjectCategory) map[string]ProjectCategory {
	result := make(map[string]ProjectCategory, len(items))
	for _, item := range items {
		result[item.Name] = item
	}
	return result
}

func requireCategoryValidation(t *testing.T, err error, field string) {
	t.Helper()
	var validation *ValidationErrors
	if !errors.As(err, &validation) {
		t.Fatalf("expected validation for %s, got %v", field, err)
	}
	for _, item := range validation.Errors {
		if item.Field == field {
			return
		}
	}
	t.Fatalf("validation did not mention %s: %+v", field, validation.Errors)
}

func TestProjectCategoriesDefaultsAndTaskCompatibility(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)

	listed, err := store.ListProjectCategories(ctx, charlie.ID, project.ID)
	if err != nil {
		t.Fatalf("list default categories: %v", err)
	}
	byName := categoryNames(listed.Items)
	if len(listed.Items) != 4 {
		t.Fatalf("default category count = %d, want 4: %+v", len(listed.Items), listed.Items)
	}
	for _, name := range defaultProjectCategoryNames {
		category, ok := byName[name]
		if !ok || category.ProjectID != project.ID || category.TaskCount != 0 || category.ID == "" {
			t.Fatalf("missing default category %q: %+v", name, category)
		}
	}
	if _, err = store.ListProjectCategories(ctx, dora.ID, project.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider listed categories: %v", err)
	}

	uncategorized, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Unclassified old style"})
	if err != nil || uncategorized.Category != nil {
		t.Fatalf("create unclassified task: %+v %v", uncategorized, err)
	}
	categoryID := byName["功能需求"].ID
	categorized, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Categorized", CategoryID: &categoryID})
	if err != nil || categorized.Category == nil || categorized.Category.ID != categoryID || categorized.Category.Name != "功能需求" {
		t.Fatalf("create categorized task: %+v %v", categorized, err)
	}

	// An older editor omits category_id; editing an unrelated field must not clear it.
	edited, err := store.UpdateTask(ctx, bob.ID, categorized.ID, UpdateTaskInput{Version: categorized.Version, Title: taskStringPtr("Categorized edited")})
	if err != nil || edited.Category == nil || edited.Category.ID != categoryID || edited.Version != categorized.Version+1 {
		t.Fatalf("unrelated edit lost category: %+v %v", edited, err)
	}
	cleared, err := store.UpdateTask(ctx, bob.ID, categorized.ID, UpdateTaskInput{Version: edited.Version, CategoryID: OptionalTaskCategory{Set: true}})
	if err != nil || cleared.Category != nil || cleared.Version != edited.Version+1 {
		t.Fatalf("explicit null did not clear category: %+v %v", cleared, err)
	}
	history, err := store.ListTaskHistory(ctx, bob.ID, categorized.ID, 1, 20)
	if err != nil {
		t.Fatalf("list category history: %v", err)
	}
	foundClear := false
	for _, entry := range history.Items {
		if entry.Action != "task.updated" {
			continue
		}
		var details struct {
			Changes map[string]struct {
				From *string `json:"from"`
				To   *string `json:"to"`
			} `json:"changes"`
		}
		if json.Unmarshal(entry.Details, &details) != nil {
			continue
		}
		if change, ok := details.Changes["category"]; ok && change.From != nil && *change.From == "功能需求" && change.To == nil {
			foundClear = true
		}
	}
	if !foundClear {
		t.Fatalf("category clear history missing source snapshot: %s", history.Items)
	}

	// A task can only use a category from its own project.
	other, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Second Category Project", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID}})
	if err != nil {
		t.Fatalf("create second category project: %v", err)
	}
	listedOther, err := store.ListProjectCategories(ctx, admin.User.ID, other.ID)
	if err != nil || len(listedOther.Items) != 4 {
		t.Fatalf("second project defaults: %+v %v", listedOther, err)
	}
	_, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Wrong category", CategoryID: &listedOther.Items[0].ID})
	requireCategoryValidation(t, err, "category_id")
	invalid := "not-an-id"
	_, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Invalid category", CategoryID: &invalid})
	requireCategoryValidation(t, err, "category_id")
	_, err = store.UpdateTask(ctx, alice.ID, uncategorized.ID, UpdateTaskInput{Version: uncategorized.Version, CategoryID: OptionalTaskCategory{Set: true, Value: &listedOther.Items[0].ID}})
	requireCategoryValidation(t, err, "category_id")

	createdName, err := store.CreateProjectCategory(ctx, alice.ID, project.ID, ProjectCategoryInput{Name: "  Documentation  "})
	if err != nil || createdName.Name != "Documentation" || createdName.TaskCount != 0 {
		t.Fatalf("create category: %+v %v", createdName, err)
	}
	if _, err = store.CreateProjectCategory(ctx, alice.ID, project.ID, ProjectCategoryInput{Name: "documentation"}); err == nil {
		t.Fatal("duplicate category name accepted")
	} else {
		var conflict *ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("expected category conflict, got %v", err)
		}
	}
	if _, err = store.CreateProjectCategory(ctx, alice.ID, project.ID, ProjectCategoryInput{Name: "   "}); err == nil {
		t.Fatal("empty category name accepted")
	}
	if _, err = store.CreateProjectCategory(ctx, bob.ID, project.ID, ProjectCategoryInput{Name: "Denied"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member created category: %v", err)
	}
	if _, err = store.CreateProjectCategory(ctx, dora.ID, project.ID, ProjectCategoryInput{Name: "Outsider"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider created category: %v", err)
	}
	createdOther, err := store.CreateProjectCategory(ctx, admin.User.ID, other.ID, ProjectCategoryInput{Name: "Documentation"})
	if err != nil {
		t.Fatalf("same category name in another project: %v", err)
	}
	movedTask, err := store.UpdateTask(ctx, alice.ID, uncategorized.ID, UpdateTaskInput{Version: uncategorized.Version, CategoryID: OptionalTaskCategory{Set: true, Value: &createdName.ID}})
	if err != nil || movedTask.Category == nil || movedTask.Category.Name != "Documentation" {
		t.Fatalf("assign custom category: %+v %v", movedTask, err)
	}
	impact, err := store.GetProjectCategoryDeleteImpact(ctx, alice.ID, project.ID, createdName.ID)
	if err != nil || impact.TaskCount != 1 || impact.CategoryID != createdName.ID || impact.Name != "Documentation" {
		t.Fatalf("delete impact: %+v %v", impact, err)
	}
	if _, err = store.GetProjectCategoryDeleteImpact(ctx, bob.ID, project.ID, createdName.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member read delete impact: %v", err)
	}
	if _, err = store.UpdateProjectCategory(ctx, alice.ID, project.ID, createdName.ID, ProjectCategoryInput{Name: "功能需求"}); err == nil {
		t.Fatal("rename to duplicate category accepted")
	}
	renamed, err := store.UpdateProjectCategory(ctx, alice.ID, project.ID, createdName.ID, ProjectCategoryInput{Name: "Release Notes"})
	if err != nil || renamed.Name != "Release Notes" || renamed.TaskCount != 1 {
		t.Fatalf("rename category: %+v %v", renamed, err)
	}
	taskWithRenamed, err := store.GetTask(ctx, bob.ID, uncategorized.ID)
	if err != nil || taskWithRenamed.Category == nil || taskWithRenamed.Category.Name != "Release Notes" {
		t.Fatalf("task did not reflect renamed category: %+v %v", taskWithRenamed, err)
	}

	if err = store.DeleteProjectCategory(ctx, alice.ID, project.ID, createdName.ID); err != nil {
		t.Fatalf("delete category: %v", err)
	}
	deletedTask, err := store.GetTask(ctx, bob.ID, uncategorized.ID)
	if err != nil || deletedTask.Category != nil || deletedTask.Version != taskWithRenamed.Version+1 {
		t.Fatalf("deleted category task state: %+v %v", deletedTask, err)
	}
	history, err = store.ListTaskHistory(ctx, bob.ID, uncategorized.ID, 1, 20)
	if err != nil {
		t.Fatalf("history after category deletion: %v", err)
	}
	foundDeletion := false
	for _, entry := range history.Items {
		var details struct {
			Reason  string `json:"reason"`
			Changes map[string]struct {
				From *string `json:"from"`
				To   *string `json:"to"`
			} `json:"changes"`
		}
		if json.Unmarshal(entry.Details, &details) != nil || details.Reason != "category_deleted" {
			continue
		}
		if change, ok := details.Changes["category"]; ok && change.From != nil && *change.From == "Release Notes" && change.To == nil {
			foundDeletion = true
		}
	}
	if !foundDeletion {
		t.Fatalf("category deletion history not recorded: %s", history.Items)
	}
	if _, err = store.GetProjectCategoryDeleteImpact(ctx, alice.ID, project.ID, createdName.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted category still listed: %v", err)
	}
	if err = store.DeleteProjectCategory(ctx, admin.User.ID, other.ID, createdOther.ID); err != nil {
		t.Fatalf("system administrator deletes category: %v", err)
	}
}

func TestProjectCategoriesMigrationArchiveAndHTTP(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project := taskTestProject(t, store, admin, users)

	// Simulate a project that predates categories: its task has no category and the
	// project has not been seeded yet. Re-running initialization fills only defaults.
	var legacyID string
	if err := store.db.QueryRowContext(ctx, `INSERT INTO projects(name,description,created_by,categories_initialized) VALUES('Legacy project','', $1::bigint,FALSE) RETURNING id::text`, admin.User.ID).Scan(&legacyID); err != nil {
		t.Fatalf("insert legacy project: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO project_members(project_id,user_id,project_role,added_by) VALUES($1::bigint,$2::bigint,'project_admin',$2::bigint)`, legacyID, alice.ID); err != nil {
		t.Fatalf("insert legacy membership: %v", err)
	}
	legacyTask, err := store.CreateTask(ctx, alice.ID, legacyID, CreateTaskInput{Title: "Legacy task"})
	if err != nil || legacyTask.Category != nil {
		t.Fatalf("create legacy task: %+v %v", legacyTask, err)
	}
	if err = store.Initialize(ctx, "ignored", "ignored password"); err != nil {
		t.Fatalf("repeat initialization: %v", err)
	}
	legacyCategories, err := store.ListProjectCategories(ctx, alice.ID, legacyID)
	if err != nil || len(legacyCategories.Items) != 4 {
		t.Fatalf("legacy project categories: %+v %v", legacyCategories, err)
	}
	legacyAfter, err := store.GetTask(ctx, alice.ID, legacyTask.ID)
	if err != nil || legacyAfter.Category != nil || legacyAfter.Version != legacyTask.Version {
		t.Fatalf("migration changed legacy task: %+v %v", legacyAfter, err)
	}
	// Deleting a supplied default is an administrator decision and must not be undone by a restart.
	otherDefault := categoryNames(legacyCategories.Items)["其他"]
	if err = store.DeleteProjectCategory(ctx, alice.ID, legacyID, otherDefault.ID); err != nil {
		t.Fatalf("delete provided default: %v", err)
	}
	if err = store.Initialize(ctx, "ignored", "ignored password"); err != nil {
		t.Fatalf("second repeat initialization: %v", err)
	}
	afterRestart, err := store.ListProjectCategories(ctx, alice.ID, legacyID)
	if err != nil || len(afterRestart.Items) != 3 {
		t.Fatalf("deleted default reappeared after initialization: %+v %v", afterRestart, err)
	}

	h := NewHandler(store)
	if w := call(h, "GET", "/api/v1/projects/"+project.ID+"/categories", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous categories: %d %s", w.Code, w.Body)
	}
	if w := call(h, "GET", "/api/v1/projects/"+project.ID+"/categories", "", sessions["charlie"].Token); w.Code != http.StatusOK {
		t.Fatalf("member list categories: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/v1/projects/"+project.ID+"/categories", `{"name":"HTTP Category"}`, sessions["bob"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("member create category: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/v1/projects/"+project.ID+"/categories", `{"name":" HTTP Category "}`, sessions["alice"].Token); w.Code != http.StatusCreated {
		t.Fatalf("admin create category: %d %s", w.Code, w.Body)
	} else {
		var category ProjectCategory
		if err := json.Unmarshal(w.Body.Bytes(), &category); err != nil || category.Name != "HTTP Category" || category.ProjectID != project.ID {
			t.Fatalf("create category response: %+v %v %s", category, err, w.Body)
		}
		if w = call(h, "PATCH", "/api/v1/projects/"+project.ID+"/categories/"+category.ID, `{"name":"HTTP Renamed"}`, sessions["alice"].Token); w.Code != http.StatusOK || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("rename category: %d %s", w.Code, w.Body)
		}
		var renamed ProjectCategory
		if err = json.Unmarshal(w.Body.Bytes(), &renamed); err != nil || renamed.Name != "HTTP Renamed" {
			t.Fatalf("rename response: %+v %v", renamed, err)
		}
		// Exercise the actual JSON decoding path: omitted category_id keeps it, null clears it.
		createBody := `{"title":"JSON compatibility","category_id":"` + category.ID + `"}`
		w = call(h, "POST", "/api/v1/projects/"+project.ID+"/tasks", createBody, sessions["bob"].Token)
		if w.Code != http.StatusCreated {
			t.Fatalf("create task with category over HTTP: %d %s", w.Code, w.Body)
		}
		var task Task
		if err = json.Unmarshal(w.Body.Bytes(), &task); err != nil || task.Category == nil || task.Category.Name != "HTTP Renamed" {
			t.Fatalf("created JSON task category: %+v %v %s", task, err, w.Body)
		}
		editBody := `{"version":` + jsonNumber(task.Version) + `,"title":"JSON compatibility edited"}`
		w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, editBody, sessions["bob"].Token)
		if w.Code != http.StatusOK {
			t.Fatalf("old-client edit over HTTP: %d %s", w.Code, w.Body)
		}
		var edited Task
		if err = json.Unmarshal(w.Body.Bytes(), &edited); err != nil || edited.Category == nil || edited.Category.ID != category.ID {
			t.Fatalf("old-client edit cleared category: %+v %v %s", edited, err, w.Body)
		}
		clearBody := `{"version":` + jsonNumber(edited.Version) + `,"category_id":null}`
		w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, clearBody, sessions["bob"].Token)
		if w.Code != http.StatusOK {
			t.Fatalf("clear category over HTTP: %d %s", w.Code, w.Body)
		}
		var cleared Task
		if err = json.Unmarshal(w.Body.Bytes(), &cleared); err != nil || cleared.Category != nil {
			t.Fatalf("null category was not cleared: %+v %v %s", cleared, err, w.Body)
		}
		if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/categories/"+category.ID+"/impact", "", sessions["alice"].Token); w.Code != http.StatusOK {
			t.Fatalf("delete impact over HTTP: %d %s", w.Code, w.Body)
		}
		if w = call(h, "DELETE", "/api/v1/projects/"+project.ID+"/categories/"+category.ID, "", sessions["alice"].Token); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("unconfirmed delete: %d %s", w.Code, w.Body)
		}
		if w = call(h, "DELETE", "/api/v1/projects/"+project.ID+"/categories/"+category.ID+"?confirmed=true", "", sessions["alice"].Token); w.Code != http.StatusNoContent {
			t.Fatalf("confirmed delete: %d %s", w.Code, w.Body)
		}
	}

	// Archive: all category and task mutations stop, while reads remain available.
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatalf("archive project: %v", err)
	}
	if _, err = store.CreateProjectCategory(ctx, alice.ID, project.ID, ProjectCategoryInput{Name: "Blocked"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("create category in archive: %v", err)
	}
	archivedCats, err := store.ListProjectCategories(ctx, bob.ID, project.ID)
	if err != nil || len(archivedCats.Items) != 4 {
		t.Fatalf("read archived categories: %+v %v", archivedCats, err)
	}
	if _, err = store.UpdateProjectCategory(ctx, alice.ID, project.ID, archivedCats.Items[0].ID, ProjectCategoryInput{Name: "Blocked"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("rename category in archive: %v", err)
	}
	if err = store.DeleteProjectCategory(ctx, alice.ID, project.ID, archivedCats.Items[0].ID); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("delete category in archive: %v", err)
	}
	archivedTask, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Blocked archive", CategoryID: &archivedCats.Items[0].ID})
	if !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("create categorized task in archive: %+v %v", archivedTask, err)
	}
}

func jsonNumber(value int64) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
