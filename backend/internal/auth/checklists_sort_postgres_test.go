package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func checklistPageIDs(page TaskChecklistPage) []string {
	ids := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

func requireChecklistOrder(t *testing.T, page TaskChecklistPage, want ...string) {
	t.Helper()
	got := checklistPageIDs(page)
	if len(got) != len(want) {
		t.Fatalf("checklist order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("checklist order = %v, want %v", got, want)
		}
		if page.Items[i].Position != i {
			t.Fatalf("checklist %s position = %d, want %d", got[i], page.Items[i].Position, i)
		}
	}
}

func checklistVersionByID(page TaskChecklistPage, id string) int64 {
	for _, item := range page.Items {
		if item.ID == id {
			return item.Version
		}
	}
	return 0
}

func TestMoveTaskChecklistPersistsOrderVersionsAndHistory(t *testing.T) {
	ctx := context.Background()
	f := setupChecklistFixture(t)
	bob, dora := f.users["bob"], f.users["dora"]
	create := func(title string) TaskChecklist {
		t.Helper()
		item, err := f.store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: title})
		if err != nil {
			t.Fatalf("create checklist %s: %v", title, err)
		}
		return item
	}
	a, b, c := create("?"), create("?"), create("?")
	moved, err := f.store.MoveTaskChecklist(ctx, bob.ID, f.task.ID, c.ID, MoveChecklistInput{Direction: "up", Version: c.Version})
	if err != nil {
		t.Fatalf("move C up: %v", err)
	}
	requireChecklistOrder(t, moved, a.ID, c.ID, b.ID)
	if checklistVersionByID(moved, c.ID) != 2 || checklistVersionByID(moved, b.ID) != 2 || checklistVersionByID(moved, a.ID) != 1 {
		t.Fatalf("moved versions = %+v", moved.Items)
	}
	listed, err := f.store.ListTaskChecklists(ctx, dora.ID, f.task.ID)
	if err != nil {
		t.Fatalf("list after move: %v", err)
	}
	requireChecklistOrder(t, listed, a.ID, c.ID, b.ID)

	// A boundary move is a successful no-op and must not invalidate versions.
	noOp, err := f.store.MoveTaskChecklist(ctx, bob.ID, f.task.ID, a.ID, MoveChecklistInput{Direction: "up", Version: moved.Items[0].Version})
	if err != nil || checklistVersionByID(noOp, a.ID) != 1 || checklistVersionByID(noOp, c.ID) != 2 || checklistVersionByID(noOp, b.ID) != 2 {
		t.Fatalf("boundary no-op: %+v %v", noOp, err)
	}
	if _, err = f.store.MoveTaskChecklist(ctx, bob.ID, f.task.ID, b.ID, MoveChecklistInput{Direction: "up", Version: b.Version}); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("stale move error = %v", err)
	}
	if _, err = f.store.MoveTaskChecklist(ctx, dora.ID, f.task.ID, a.ID, MoveChecklistInput{Direction: "down", Version: 1}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-editor move error = %v", err)
	}
	if _, err = f.store.MoveTaskChecklist(ctx, bob.ID, f.task.ID, c.ID, MoveChecklistInput{Direction: "sideways", Version: 2}); err == nil {
		t.Fatal("accepted invalid move direction")
	}
	if _, err = f.store.MoveTaskChecklist(ctx, bob.ID, f.task.ID, "999999", MoveChecklistInput{Direction: "up", Version: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown checklist move error = %v", err)
	}
	history, err := f.store.ListTaskHistory(ctx, bob.ID, f.task.ID, 1, 100)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	entry := findTaskHistoryAction(t, history, "checklist.reordered")
	details := checklistHistoryDetails(t, entry)
	movedDetails, ok := details["moved"].(map[string]any)
	if !ok || movedDetails["checklist_id"] != c.ID || movedDetails["title"] != "?" || movedDetails["from_position"] != float64(2) || movedDetails["to_position"] != float64(1) {
		t.Fatalf("reorder history moved details = %#v", details["moved"])
	}
	titles, ok := details["titles"].([]any)
	if !ok || len(titles) != 3 || titles[0] != "?" || titles[1] != "?" || titles[2] != "?" {
		t.Fatalf("reorder history titles = %#v", details["titles"])
	}
}

func TestMoveTaskChecklistHonorsArchiveClosedAndConcurrency(t *testing.T) {
	ctx := context.Background()
	f := setupChecklistFixture(t)
	bob, alice := f.users["bob"], f.users["alice"]
	first, err := f.store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "??"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "??"})
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, moveErr := f.store.MoveTaskChecklist(ctx, bob.ID, f.task.ID, second.ID, MoveChecklistInput{Direction: "up", Version: second.Version})
			results <- moveErr
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	succeeded, conflicts := 0, 0
	for result := range results {
		if result == nil {
			succeeded++
		} else if errors.Is(result, ErrChecklistConflict) {
			conflicts++
		} else {
			t.Fatalf("concurrent move: %v", result)
		}
	}
	if succeeded != 1 || conflicts != 1 {
		t.Fatalf("concurrent moves succeeded=%d conflicts=%d", succeeded, conflicts)
	}
	moved, err := f.store.ListTaskChecklists(ctx, bob.ID, f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	requireChecklistOrder(t, moved, second.ID, first.ID)

	if _, err = f.store.ArchiveProject(ctx, alice.ID, f.project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.MoveTaskChecklist(ctx, bob.ID, f.task.ID, second.ID, MoveChecklistInput{Direction: "down", Version: 2}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived move error = %v", err)
	}
	if _, err = f.store.RestoreProject(ctx, alice.ID, f.project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.db.ExecContext(ctx, `UPDATE tasks SET status='completed' WHERE id=$1::bigint`, f.task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.MoveTaskChecklist(ctx, f.admin.User.ID, f.task.ID, second.ID, MoveChecklistInput{Direction: "down", Version: 2}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("closed task move error = %v", err)
	}
}

func TestMoveTaskChecklistHTTPContract(t *testing.T) {
	f := setupChecklistFixture(t)
	h := NewHandler(f.store)
	base := fmt.Sprintf("/api/v1/tasks/%s/checklists", f.task.ID)
	create := func(title string) TaskChecklist {
		t.Helper()
		w := call(h, "POST", base, `{"title":"`+title+`"}`, f.sessions["bob"].Token)
		if w.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", w.Code, w.Body)
		}
		var item TaskChecklist
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
			t.Fatal(err)
		}
		return item
	}
	first, second := create("?"), create("?")
	path := base + "/" + second.ID + "/move"
	w := call(h, "PATCH", path, `{"direction":"up","version":1}`, f.sessions["bob"].Token)
	if w.Code != http.StatusOK {
		t.Fatalf("move: %d %s", w.Code, w.Body)
	}
	var page TaskChecklistPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	requireChecklistOrder(t, page, second.ID, first.ID)
	if page.Items[0].Version != 2 || page.Items[1].Version != 2 {
		t.Fatalf("HTTP moved versions: %+v", page.Items)
	}
	if w = call(h, "PATCH", path, `{"direction":"down","version":1}`, f.sessions["bob"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"error":"checklist_conflict"`) {
		t.Fatalf("stale HTTP move: %d %s", w.Code, w.Body)
	}
	if w = call(h, "PATCH", path, `{"direction":"up","version":2}`, f.sessions["dora"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("member HTTP move: %d %s", w.Code, w.Body)
	}
	if w = call(h, "PATCH", path, `{"direction":"sideways","version":2}`, f.sessions["bob"].Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid direction HTTP move: %d %s", w.Code, w.Body)
	}
	if w = call(h, "PATCH", path, `{"direction":"down","version":2}`, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous HTTP move: %d %s", w.Code, w.Body)
	}
}
