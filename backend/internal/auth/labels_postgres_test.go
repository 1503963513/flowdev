package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func labelNames(labels []TaskLabel) []string {
	names := make([]string, 0, len(labels))
	for _, label := range labels {
		names = append(names, label.Name)
	}
	return names
}

func requireLabelValidation(t *testing.T, err error, field string) {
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

func TestProjectLabelsManageAssignAndCompatibility(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	other, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Label Other", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID}})
	if err != nil {
		t.Fatal(err)
	}

	empty, err := store.ListProjectLabels(ctx, charlie.ID, project.ID)
	if err != nil || len(empty.Items) != 0 {
		t.Fatalf("new project should start without labels: %+v %v", empty, err)
	}
	if _, err = store.ListProjectLabels(ctx, dora.ID, project.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider listed project labels: %v", err)
	}

	alpha, err := store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "  Alpha  "})
	if err != nil || alpha.Name != "Alpha" || alpha.ProjectID != project.ID || alpha.TaskCount != 0 {
		t.Fatalf("create label: %+v %v", alpha, err)
	}
	beta, err := store.CreateProjectLabel(ctx, admin.User.ID, project.ID, ProjectLabelInput{Name: "Beta"})
	if err != nil || beta.Name != "Beta" {
		t.Fatalf("system admin create label: %+v %v", beta, err)
	}
	if _, err = store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "alpha"}); err == nil {
		t.Fatal("accepted case-insensitive duplicate project label")
	} else {
		var conflict *ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("expected conflict for duplicate label, got %v", err)
		}
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", 41), "line\nbreak"} {
		if _, err = store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: bad}); err == nil {
			t.Fatalf("accepted invalid label name %q", bad)
		}
		requireLabelValidation(t, err, "name")
	}
	if _, err = store.CreateProjectLabel(ctx, bob.ID, project.ID, ProjectLabelInput{Name: "Denied"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member created label: %v", err)
	}
	if _, err = store.CreateProjectLabel(ctx, dora.ID, project.ID, ProjectLabelInput{Name: "Outsider"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider created label: %v", err)
	}
	otherAlpha, err := store.CreateProjectLabel(ctx, alice.ID, other.ID, ProjectLabelInput{Name: "Alpha"})
	if err != nil {
		t.Fatalf("same label name in another project: %v", err)
	}

	first, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Multi-label task", LabelIDs: []string{beta.ID, alpha.ID, alpha.ID}})
	if err != nil || len(first.Labels) != 2 || strings.Join(labelNames(first.Labels), ",") != "Alpha,Beta" {
		t.Fatalf("create task with labels: %+v %v", first.Labels, err)
	}
	unlabelled, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "No labels"})
	if err != nil || unlabelled.Labels == nil || len(unlabelled.Labels) != 0 {
		t.Fatalf("unlabelled task did not return empty labels: %+v %v", unlabelled, err)
	}
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Wrong project", LabelIDs: []string{otherAlpha.ID}}); err == nil {
		t.Fatal("task accepted label from another project")
	} else {
		requireLabelValidation(t, err, "label_ids")
	}
	invalidIDs := []string{"not-an-id"}
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Invalid label", LabelIDs: invalidIDs}); err == nil {
		t.Fatal("task accepted invalid label id")
	} else {
		requireLabelValidation(t, err, "label_ids")
	}

	edited, err := store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: first.Version, Title: taskStringPtr("Renamed without label fields")})
	if err != nil || len(edited.Labels) != 2 || edited.Version != first.Version+1 {
		t.Fatalf("old-client edit lost labels: %+v %v", edited.Labels, err)
	}
	if _, err = store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: edited.Version, LabelIDs: OptionalTaskLabels{Set: true, Value: []string{otherAlpha.ID}}}); err == nil {
		t.Fatal("update accepted label from another project")
	} else {
		requireLabelValidation(t, err, "label_ids")
	}
	betaOnly, err := store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: edited.Version, LabelIDs: OptionalTaskLabels{Set: true, Value: []string{beta.ID}}})
	if err != nil || strings.Join(labelNames(betaOnly.Labels), ",") != "Beta" {
		t.Fatalf("replace labels: %+v %v", betaOnly.Labels, err)
	}
	assertLabelHistory(t, store, bob.ID, first.ID, []string{"Alpha", "Beta"}, []string{"Beta"})

	cleared, err := store.UpdateTask(ctx, bob.ID, first.ID, UpdateTaskInput{Version: betaOnly.Version, LabelIDs: OptionalTaskLabels{Set: true}})
	if err != nil || len(cleared.Labels) != 0 {
		t.Fatalf("clear labels: %+v %v", cleared.Labels, err)
	}
	assertLabelHistory(t, store, bob.ID, first.ID, []string{"Beta"}, []string{})

	multi, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Delete one label", LabelIDs: []string{alpha.ID, beta.ID}})
	if err != nil || len(multi.Labels) != 2 {
		t.Fatalf("create two-label task: %+v %v", multi, err)
	}
	alphaOnly, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Only deleted label", LabelIDs: []string{alpha.ID}})
	if err != nil || len(alphaOnly.Labels) != 1 {
		t.Fatalf("create single-label task: %+v %v", alphaOnly, err)
	}

	renamed, err := store.UpdateProjectLabel(ctx, alice.ID, project.ID, alpha.ID, ProjectLabelInput{Name: "Gamma"})
	if err != nil || renamed.Name != "Gamma" || renamed.TaskCount != 2 {
		t.Fatalf("rename label: %+v %v", renamed, err)
	}
	if _, err = store.UpdateProjectLabel(ctx, alice.ID, project.ID, alpha.ID, ProjectLabelInput{Name: "beta"}); err == nil {
		t.Fatal("renamed label to duplicate name")
	}
	renamedTask, err := store.GetTask(ctx, charlie.ID, multi.ID)
	if err != nil || strings.Join(labelNames(renamedTask.Labels), ",") != "Gamma,Beta" {
		t.Fatalf("task did not show current renamed label: %+v %v", renamedTask.Labels, err)
	}
	createdHistory, err := store.ListTaskHistory(ctx, bob.ID, alphaOnly.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	foundCreationSnapshot := false
	for _, entry := range createdHistory.Items {
		if entry.Action != "task.created" {
			continue
		}
		var details struct {
			Labels []string `json:"labels"`
		}
		if json.Unmarshal(entry.Details, &details) == nil && strings.Join(details.Labels, ",") == "Alpha" {
			foundCreationSnapshot = true
		}
	}
	if !foundCreationSnapshot {
		t.Fatalf("creation history lost original label snapshot: %+v", createdHistory.Items)
	}

	impact, err := store.GetProjectLabelDeleteImpact(ctx, alice.ID, project.ID, alpha.ID)
	if err != nil || impact.LabelID != alpha.ID || impact.Name != "Gamma" || impact.TaskCount != 2 {
		t.Fatalf("delete impact: %+v %v", impact, err)
	}
	if _, err = store.GetProjectLabelDeleteImpact(ctx, bob.ID, project.ID, alpha.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member read delete impact: %v", err)
	}
	if err = store.DeleteProjectLabel(ctx, alice.ID, project.ID, alpha.ID); err != nil {
		t.Fatalf("delete label: %v", err)
	}
	afterDelete, err := store.GetTask(ctx, bob.ID, multi.ID)
	if err != nil || strings.Join(labelNames(afterDelete.Labels), ",") != "Beta" || afterDelete.Version != renamedTask.Version+1 {
		t.Fatalf("task after deleting one label: %+v %v", afterDelete, err)
	}
	assertDeleteLabelHistory(t, store, bob.ID, multi.ID, []string{"Gamma", "Beta"}, []string{"Beta"})
	emptyAfterDelete, err := store.GetTask(ctx, bob.ID, alphaOnly.ID)
	if err != nil || len(emptyAfterDelete.Labels) != 0 || emptyAfterDelete.Version != alphaOnly.Version+1 {
		t.Fatalf("single-label task after deleting label: %+v %v", emptyAfterDelete, err)
	}
	if _, err = store.GetProjectLabelDeleteImpact(ctx, alice.ID, project.ID, alpha.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted label still listed: %v", err)
	}
	remaining, err := store.ListProjectLabels(ctx, charlie.ID, project.ID)
	if err != nil || len(remaining.Items) != 1 || remaining.Items[0].Name != "Beta" || remaining.Items[0].TaskCount != 1 {
		t.Fatalf("labels after deletion: %+v %v", remaining, err)
	}
	activity, err := store.ListProjectActivity(ctx, alice.ID, project.ID, 1, 30)
	if err != nil {
		t.Fatal(err)
	}
	seenActivity := map[string]bool{}
	for _, item := range activity.Items {
		seenActivity[item.Action] = true
	}
	for _, action := range []string{"project.label_added", "project.label_updated", "project.label_removed"} {
		if !seenActivity[action] {
			t.Fatalf("missing project activity %s", action)
		}
	}

	// Exercise the actual HTTP decoding path for old/new clients.
	h := NewHandler(store)
	basePath := "/api/v1/projects/" + project.ID + "/labels"
	if w := call(h, "GET", basePath, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous labels: %d %s", w.Code, w.Body)
	}
	if w := call(h, "GET", basePath, "", sessions["charlie"].Token); w.Code != http.StatusOK {
		t.Fatalf("member list labels: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", basePath, `{"name":"HTTP Label"}`, sessions["bob"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("member create label: %d %s", w.Code, w.Body)
	}
	w := call(h, "POST", basePath, `{"name":" HTTP Label "}`, sessions["alice"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("admin create label: %d %s", w.Code, w.Body)
	}
	var httpLabel ProjectLabel
	if err = json.Unmarshal(w.Body.Bytes(), &httpLabel); err != nil || httpLabel.Name != "HTTP Label" || httpLabel.ProjectID != project.ID {
		t.Fatalf("create label response: %+v %v %s", httpLabel, err, w.Body)
	}
	w = call(h, "PATCH", basePath+"/"+httpLabel.ID, `{"name":"HTTP Renamed"}`, sessions["alice"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("rename label over HTTP: %d %s", w.Code, w.Body)
	}
	if err = json.Unmarshal(w.Body.Bytes(), &httpLabel); err != nil || httpLabel.Name != "HTTP Renamed" {
		t.Fatalf("rename label response: %+v %v %s", httpLabel, err, w.Body)
	}
	w = call(h, "POST", "/api/v1/projects/"+project.ID+"/tasks", `{"title":"HTTP labels","label_ids":["`+httpLabel.ID+`","`+beta.ID+`"]}`, sessions["bob"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("create task with labels HTTP: %d %s", w.Code, w.Body)
	}
	var task Task
	if err = json.Unmarshal(w.Body.Bytes(), &task); err != nil || strings.Join(labelNames(task.Labels), ",") != "Beta,HTTP Renamed" {
		t.Fatalf("task labels over HTTP: %+v %v %s", task.Labels, err, w.Body)
	}
	w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, `{"version":`+jsonNumber(task.Version)+`,"title":"Old client edit"}`, sessions["bob"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("old-client edit HTTP: %d %s", w.Code, w.Body)
	}
	var taskEdited Task
	if err = json.Unmarshal(w.Body.Bytes(), &taskEdited); err != nil || len(taskEdited.Labels) != 2 {
		t.Fatalf("old client cleared labels: %+v %v %s", taskEdited.Labels, err, w.Body)
	}
	w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, `{"version":`+jsonNumber(taskEdited.Version)+`,"label_ids":null}`, sessions["bob"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("null clear labels HTTP: %d %s", w.Code, w.Body)
	}
	var taskCleared Task
	if err = json.Unmarshal(w.Body.Bytes(), &taskCleared); err != nil || len(taskCleared.Labels) != 0 {
		t.Fatalf("explicit null did not clear labels: %+v %v %s", taskCleared.Labels, err, w.Body)
	}
	w = call(h, "PATCH", "/api/v1/tasks/"+task.ID, `{"version":`+jsonNumber(taskCleared.Version)+`,"label_ids":"not-a-list"}`, sessions["bob"].Token)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("malformed label list: %d %s", w.Code, w.Body)
	}
	w = call(h, "GET", basePath+"/"+httpLabel.ID+"/impact", "", sessions["alice"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("impact over HTTP: %d %s", w.Code, w.Body)
	}
	w = call(h, "DELETE", basePath+"/"+httpLabel.ID, "", sessions["alice"].Token)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unconfirmed delete: %d %s", w.Code, w.Body)
	}
	w = call(h, "DELETE", basePath+"/"+httpLabel.ID+"?confirmed=true", "", sessions["alice"].Token)
	if w.Code != http.StatusNoContent {
		t.Fatalf("confirmed delete: %d %s", w.Code, w.Body)
	}

	// Archive keeps reads and task label views available while rejecting label writes.
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	archivedLabels, err := store.ListProjectLabels(ctx, charlie.ID, project.ID)
	if err != nil || len(archivedLabels.Items) != 1 {
		t.Fatalf("read archived labels: %+v %v", archivedLabels, err)
	}
	if _, err = store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "Blocked"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("create label in archive: %v", err)
	}
	if _, err = store.UpdateProjectLabel(ctx, alice.ID, project.ID, beta.ID, ProjectLabelInput{Name: "Blocked"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("rename label in archive: %v", err)
	}
	if err = store.DeleteProjectLabel(ctx, alice.ID, project.ID, beta.ID); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("delete label in archive: %v", err)
	}
	archivedTask, err := store.GetTask(ctx, bob.ID, multi.ID)
	if err != nil || strings.Join(labelNames(archivedTask.Labels), ",") != "Beta" {
		t.Fatalf("read archived task labels: %+v %v", archivedTask.Labels, err)
	}
}

func TestProjectLabelsConcurrentMutations(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	project := taskTestProject(t, store, admin, users)
	alice, bob := users["alice"], users["bob"]
	alpha, err := store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "Race Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "Race Beta"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Concurrent label update", LabelIDs: []string{alpha.ID, beta.ID}})
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var updateErr, deleteErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, updateErr = store.UpdateTask(ctx, bob.ID, task.ID, UpdateTaskInput{Version: task.Version, LabelIDs: OptionalTaskLabels{Set: true, Value: []string{beta.ID}}})
	}()
	go func() {
		defer wg.Done()
		<-start
		deleteErr = store.DeleteProjectLabel(ctx, alice.ID, project.ID, alpha.ID)
	}()
	close(start)
	wg.Wait()
	if deleteErr != nil {
		t.Fatalf("concurrent delete failed: %v", deleteErr)
	}
	if updateErr != nil && !errors.Is(updateErr, ErrTaskConflict) {
		t.Fatalf("concurrent update returned unexpected error: %v", updateErr)
	}
	final, err := store.GetTask(ctx, bob.ID, task.ID)
	if err != nil || strings.Join(labelNames(final.Labels), ",") != "Race Beta" || final.Version != task.Version+1 {
		t.Fatalf("concurrent delete/update left inconsistent task: %+v %v", final, err)
	}

	errs := make(chan error, 2)
	dupStart := make(chan struct{})
	wg.Add(2)
	for _, name := range []string{"Race", "race"} {
		go func(name string) {
			defer wg.Done()
			<-dupStart
			_, createErr := store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: name})
			errs <- createErr
		}(name)
	}
	close(dupStart)
	wg.Wait()
	close(errs)
	successes, conflicts := 0, 0
	for createErr := range errs {
		if createErr == nil {
			successes++
			continue
		}
		var conflict *ConflictError
		if errors.As(createErr, &conflict) {
			conflicts++
			continue
		}
		t.Fatalf("concurrent duplicate create returned unexpected error: %v", createErr)
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent duplicate creates: %d successes, %d conflicts", successes, conflicts)
	}
}

func assertLabelHistory(t *testing.T, store *Postgres, actorID, taskID string, from, to []string) {
	t.Helper()
	history, err := store.ListTaskHistory(context.Background(), actorID, taskID, 1, 50)
	if err != nil {
		t.Fatalf("list history: %v", err)
	}
	for _, entry := range history.Items {
		var details struct {
			Changes map[string]struct {
				From []string `json:"from"`
				To   []string `json:"to"`
			} `json:"changes"`
		}
		if json.Unmarshal(entry.Details, &details) != nil {
			continue
		}
		if change, ok := details.Changes["labels"]; ok && slicesEqual(change.From, from) && slicesEqual(change.To, to) {
			return
		}
	}
	t.Fatalf("label history %v -> %v not found: %+v", from, to, history.Items)
}

func assertDeleteLabelHistory(t *testing.T, store *Postgres, actorID, taskID string, from, to []string) {
	t.Helper()
	history, err := store.ListTaskHistory(context.Background(), actorID, taskID, 1, 50)
	if err != nil {
		t.Fatalf("list delete history: %v", err)
	}
	for _, entry := range history.Items {
		var details struct {
			Reason  string `json:"reason"`
			Changes map[string]struct {
				From []string `json:"from"`
				To   []string `json:"to"`
			} `json:"changes"`
		}
		if json.Unmarshal(entry.Details, &details) != nil || details.Reason != "label_deleted" {
			continue
		}
		if change, ok := details.Changes["labels"]; ok && slicesEqual(change.From, from) && slicesEqual(change.To, to) {
			return
		}
	}
	t.Fatalf("label deletion history %v -> %v not found: %+v", from, to, history.Items)
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
