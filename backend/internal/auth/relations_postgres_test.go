package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func mustCreateRelation(t *testing.T, store *Postgres, actorID, taskID string, input CreateTaskRelationInput) TaskRelation {
	t.Helper()
	relation, err := store.CreateTaskRelation(context.Background(), actorID, taskID, input)
	if err != nil {
		t.Fatalf("create relation %+v on %s: %v", input, taskID, err)
	}
	return relation
}

func relationOnTask(t *testing.T, store *Postgres, actorID, taskID, relationID string) TaskRelation {
	t.Helper()
	page, err := store.ListTaskRelations(context.Background(), actorID, taskID)
	if err != nil {
		t.Fatalf("list relations on %s: %v", taskID, err)
	}
	for _, item := range page.Items {
		if item.ID == relationID {
			return item
		}
	}
	t.Fatalf("relation %s missing on task %s: %+v", relationID, taskID, page.Items)
	return TaskRelation{}
}

func relationHistoryEntry(t *testing.T, store *Postgres, actorID, taskID, action string) TaskHistoryEntry {
	t.Helper()
	page, err := store.ListTaskHistory(context.Background(), actorID, taskID, 1, 100)
	if err != nil {
		t.Fatalf("history of %s: %v", taskID, err)
	}
	for _, item := range page.Items {
		if item.Action == action {
			return item
		}
	}
	t.Fatalf("history action %s missing on %s: %+v", action, taskID, page.Items)
	return TaskHistoryEntry{}
}

func relationHistoryEntryFor(t *testing.T, store *Postgres, actorID, taskID, action, relationID string) TaskHistoryEntry {
	t.Helper()
	page, err := store.ListTaskHistory(context.Background(), actorID, taskID, 1, 100)
	if err != nil {
		t.Fatalf("history of %s: %v", taskID, err)
	}
	for _, item := range page.Items {
		if item.Action != action {
			continue
		}
		var details map[string]any
		if json.Unmarshal(item.Details, &details) == nil && details["relation_id"] == relationID {
			return item
		}
	}
	t.Fatalf("history %s for relation %s missing on %s: %+v", action, relationID, taskID, page.Items)
	return TaskHistoryEntry{}
}

func TestPostgresTaskRelationsPerspectiveStatusHistoryAndPermissions(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	aliceID, charlieID := alice.ID, charlie.ID
	a := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "Dependent A", AssigneeID: &aliceID})
	b := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "Prerequisite B", AssigneeID: &charlieID})
	c := mustCreateTask(t, store, charlie.ID, project.ID, CreateTaskInput{Title: "Edited by C creator", AssigneeID: &aliceID})
	beforeNotifications := map[string]int{}
	for _, id := range []string{admin.User.ID, alice.ID, bob.ID, charlie.ID} {
		beforeNotifications[id] = len(allNotifications(t, store, id).Items)
	}

	if _, err := store.CreateTaskRelation(ctx, charlie.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: b.ID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member without edit permission created relation: %v", err)
	}
	if _, err := store.CreateTaskRelation(ctx, dora.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: b.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider created relation: %v", err)
	}
	if _, err := store.ListTaskRelations(ctx, dora.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider listed relations: %v", err)
	}

	related := mustCreateRelation(t, store, bob.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: b.ID})
	if related.Kind != "related" || related.Role != "related" || related.State != "related" || related.Task.ID != b.ID || related.Task.Title != b.Title || related.Task.Status != taskStatusPending || related.CreatedBy.ID != bob.ID || !related.CanRemove {
		t.Fatalf("unexpected ordinary relation response: %+v", related)
	}
	reverseView := relationOnTask(t, store, bob.ID, b.ID, related.ID)
	if reverseView.Kind != "related" || reverseView.Task.ID != a.ID || reverseView.Task.Title != a.Title {
		t.Fatalf("ordinary relation must be symmetric: %+v", reverseView)
	}
	if _, err := store.CreateTaskRelation(ctx, bob.ID, b.ID, CreateTaskRelationInput{Kind: "related", TaskID: a.ID}); !errors.Is(err, ErrTaskRelationDuplicate) {
		t.Fatalf("reverse ordinary duplicate accepted: %v", err)
	}
	for _, endpoint := range []struct{ id, otherTitle string }{{a.ID, b.Title}, {b.ID, a.Title}} {
		entry := relationHistoryEntry(t, store, bob.ID, endpoint.id, "task.relation_created")
		var details map[string]any
		if err := json.Unmarshal(entry.Details, &details); err != nil || details["relation_id"] != related.ID || details["kind"] != "related" || details["role"] != "related" {
			t.Fatalf("ordinary history on %s: %s %v", endpoint.id, entry.Details, err)
		}
		other, _ := details["related_task"].(map[string]any)
		if other["title"] != endpoint.otherTitle || other["number"] == "" || other["id"] == "" {
			t.Fatalf("ordinary snapshot on %s: %+v", endpoint.id, other)
		}
	}

	blocked := mustCreateRelation(t, store, bob.ID, a.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: b.ID})
	if blocked.Kind != "blocked_by" || blocked.Role != "blocked" || blocked.State != "waiting" || blocked.Task.ID != b.ID {
		t.Fatalf("unexpected blocked_by response: %+v", blocked)
	}
	blockerSide := relationOnTask(t, store, bob.ID, b.ID, blocked.ID)
	if blockerSide.Kind != "blocks" || blockerSide.Role != "blocking" || blockerSide.State != "waiting" || blockerSide.Task.ID != a.ID || blockerSide.Task.Title != a.Title {
		t.Fatalf("unexpected blocks perspective: %+v", blockerSide)
	}
	for _, endpoint := range []struct{ id, kind string }{{a.ID, "blocked_by"}, {b.ID, "blocks"}} {
		entry := relationHistoryEntry(t, store, bob.ID, endpoint.id, "task.relation_created")
		var details map[string]any
		if err := json.Unmarshal(entry.Details, &details); err != nil || details["relation_id"] != blocked.ID || details["kind"] != endpoint.kind {
			t.Fatalf("directed history on %s: %s %v", endpoint.id, entry.Details, err)
		}
	}
	page, err := store.ListTaskRelations(ctx, charlie.ID, a.ID)
	if err != nil || page.Total != 2 || len(page.Items) != 2 || page.Items[0].ID != blocked.ID || page.Items[1].ID != related.ID || page.Items[0].CanRemove {
		t.Fatalf("relation list ordering or read-only capabilities: %+v %v", page, err)
	}
	for _, id := range []string{admin.User.ID, alice.ID, bob.ID, charlie.ID} {
		if got := len(allNotifications(t, store, id).Items); got != beforeNotifications[id] {
			t.Fatalf("relation changes notified %s: before=%d after=%d", id, beforeNotifications[id], got)
		}
	}

	// The dependency only warns: A can start, submit and be accepted while B is pending.
	if _, err = store.StartTask(ctx, alice.ID, a.ID, TaskVersionInput{}); err != nil {
		t.Fatalf("blocked task could not start: %v", err)
	}
	aStarted, _ := store.GetTask(ctx, alice.ID, a.ID)
	if aStarted.Status != taskStatusInProgress {
		t.Fatalf("starting blocked task changed status unexpectedly: %+v", aStarted)
	}
	if _, err = store.SubmitTask(ctx, alice.ID, a.ID, TaskVersionInput{}); err != nil {
		t.Fatalf("blocked task could not submit: %v", err)
	}
	if _, err = store.AcceptTask(ctx, bob.ID, a.ID, TaskAcceptInput{}); err != nil {
		t.Fatalf("blocked task could not be accepted: %v", err)
	}
	aDone, _ := store.GetTask(ctx, bob.ID, a.ID)
	bStill, _ := store.GetTask(ctx, bob.ID, b.ID)
	if aDone.Status != taskStatusCompleted || bStill.Status != taskStatusPending || bStill.Version != b.Version {
		t.Fatalf("dependency must not force workflow: a=%s b=%s version=%d", aDone.Status, bStill.Status, bStill.Version)
	}
	if got := relationOnTask(t, store, bob.ID, a.ID, blocked.ID).State; got != "waiting" {
		t.Fatalf("completed dependent still waits for pending prerequisite: %s", got)
	}

	completeB := func() {
		t.Helper()
		if _, err := store.StartTask(ctx, charlie.ID, b.ID, TaskVersionInput{}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SubmitTask(ctx, charlie.ID, b.ID, TaskVersionInput{}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.AcceptTask(ctx, bob.ID, b.ID, TaskAcceptInput{}); err != nil {
			t.Fatal(err)
		}
	}
	assertState := func(want string) {
		t.Helper()
		for _, endpoint := range []struct{ id, view string }{{a.ID, "blocked_by"}, {b.ID, "blocks"}} {
			item := relationOnTask(t, store, bob.ID, endpoint.id, blocked.ID)
			if item.State != want || item.Kind != endpoint.view || item.Task.Status == "" {
				t.Fatalf("relation state on %s = %+v, want %s", endpoint.id, item, want)
			}
		}
	}
	completeB()
	assertState("released")
	if _, err = store.ReopenTask(ctx, bob.ID, b.ID, TaskReopenInput{}); err != nil {
		t.Fatal(err)
	}
	assertState("waiting")
	if _, err = store.CancelTask(ctx, bob.ID, b.ID, TaskCancelInput{}); err != nil {
		t.Fatal(err)
	}
	assertState("cancelled")
	if _, err = store.ReopenTask(ctx, bob.ID, b.ID, TaskReopenInput{}); err != nil {
		t.Fatal(err)
	}
	assertState("waiting")

	// Removing through either endpoint is authorized by that endpoint's editor permission.
	aToC := mustCreateRelation(t, store, bob.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: c.ID})
	if _, err := store.CreateTaskRelation(ctx, charlie.ID, c.ID, CreateTaskRelationInput{Kind: "related", TaskID: a.ID}); !errors.Is(err, ErrTaskRelationDuplicate) {
		t.Fatalf("duplicate from lower-id target: %v", err)
	}
	if err := store.DeleteTaskRelation(ctx, charlie.ID, c.ID, aToC.ID); err != nil {
		t.Fatalf("creator of other endpoint could not remove relation: %v", err)
	}
	if err := store.DeleteTaskRelation(ctx, charlie.ID, c.ID, aToC.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing relation deletion: %v", err)
	}
	if err := store.DeleteTaskRelation(ctx, charlie.ID, a.ID, blocked.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-editor removed relation: %v", err)
	}
	if err := store.DeleteTaskRelation(ctx, bob.ID, a.ID, blocked.ID); err != nil {
		t.Fatalf("remove directed relation: %v", err)
	}
	if _, err := store.ListTaskRelations(ctx, bob.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if page, _ := store.ListTaskRelations(ctx, bob.ID, b.ID); page.Total != 1 || page.Items[0].ID != related.ID {
		t.Fatalf("removed directed relation remained on blocker: %+v", page)
	}
	for _, endpoint := range []struct{ id, kind string }{{a.ID, "blocked_by"}, {b.ID, "blocks"}} {
		entry := relationHistoryEntry(t, store, bob.ID, endpoint.id, "task.relation_removed")
		var details map[string]any
		if err := json.Unmarshal(entry.Details, &details); err != nil || details["relation_id"] != blocked.ID || details["kind"] != endpoint.kind {
			t.Fatalf("removed history on %s: %s %v", endpoint.id, entry.Details, err)
		}
	}

	// Renaming updates the live relation, while history keeps the title at event time.
	newTitle := "Renamed prerequisite B"
	currentB, err := store.GetTask(ctx, bob.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	updatedB, err := store.UpdateTask(ctx, bob.ID, b.ID, UpdateTaskInput{Version: currentB.Version, Title: &newTitle})
	if err != nil {
		t.Fatal(err)
	}
	renamed := relationOnTask(t, store, bob.ID, a.ID, related.ID)
	if renamed.Task.Title != newTitle {
		t.Fatalf("live relation did not show renamed task: %+v", renamed)
	}
	createdHistory := relationHistoryEntryFor(t, store, bob.ID, a.ID, "task.relation_created", related.ID)
	var createdSnapshot map[string]any
	if err := json.Unmarshal(createdHistory.Details, &createdSnapshot); err != nil || createdSnapshot["related_task"].(map[string]any)["title"] != "Prerequisite B" {
		t.Fatalf("history snapshot changed after rename: %s %v", createdHistory.Details, err)
	}
	if err := store.DeleteTaskRelation(ctx, bob.ID, a.ID, related.ID); err != nil {
		t.Fatal(err)
	}
	removedHistory := relationHistoryEntryFor(t, store, bob.ID, a.ID, "task.relation_removed", related.ID)
	var removedSnapshot map[string]any
	if err := json.Unmarshal(removedHistory.Details, &removedSnapshot); err != nil || removedSnapshot["related_task"].(map[string]any)["title"] != newTitle {
		t.Fatalf("removal snapshot missing current title: %s %v", removedHistory.Details, err)
	}

	// Relation data remains readable in an archived project but is immutable there.
	archivedRelation := mustCreateRelation(t, store, bob.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: updatedB.ID})
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	archivedPage, err := store.ListTaskRelations(ctx, bob.ID, a.ID)
	if err != nil || archivedPage.Total != 1 || archivedPage.Items[0].CanRemove {
		t.Fatalf("archived relation read: %+v %v", archivedPage, err)
	}
	if _, err = store.CreateTaskRelation(ctx, bob.ID, a.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: c.ID}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived project accepted relation: %v", err)
	}
	if err = store.DeleteTaskRelation(ctx, bob.ID, a.ID, archivedRelation.ID); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived project deleted relation: %v", err)
	}
}

func TestPostgresTaskRelationRejectionsAndDatabaseGuards(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project := taskTestProject(t, store, admin, users)
	aliceID := alice.ID
	a := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "Rejections A", AssigneeID: &aliceID})
	b := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "Rejections B"})
	c := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "Rejections C"})

	if _, err := store.CreateTaskRelation(ctx, bob.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: a.ID}); !errors.Is(err, ErrTaskRelationSelf) {
		t.Fatalf("self relation accepted: %v", err)
	}
	for _, input := range []CreateTaskRelationInput{{Kind: "blocks", TaskID: b.ID}, {Kind: "related", TaskID: "bad"}, {Kind: "related", TaskID: "9223372036854775808"}} {
		if _, err := store.CreateTaskRelation(ctx, bob.ID, a.ID, input); err != nil {
			var validation *ValidationErrors
			if !errors.As(err, &validation) {
				t.Fatalf("invalid relation input %+v: %v", input, err)
			}
		} else {
			t.Fatalf("invalid relation input %+v accepted", input)
		}
	}
	if _, err := store.CreateTaskRelation(ctx, bob.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: "999999999"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing target should be hidden: %v", err)
	}
	hiddenProject, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Hidden relation project", AdminIDs: []string{admin.User.ID}})
	if err != nil {
		t.Fatal(err)
	}
	hiddenTask := mustCreateTask(t, store, admin.User.ID, hiddenProject.ID, CreateTaskInput{Title: "Hidden task"})
	if _, err := store.CreateTaskRelation(ctx, bob.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: hiddenTask.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invisible target should match missing target: %v", err)
	}

	otherProject, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Other relation project", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID}})
	if err != nil {
		t.Fatal(err)
	}
	otherTask := mustCreateTask(t, store, bob.ID, otherProject.ID, CreateTaskInput{Title: "Other project task"})
	if _, err = store.CreateTaskRelation(ctx, bob.ID, a.ID, CreateTaskRelationInput{Kind: "related", TaskID: otherTask.ID}); !errors.Is(err, ErrTaskRelationCrossProject) {
		t.Fatalf("cross-project relation accepted: %v", err)
	}
	if _, err = store.CreateTaskRelation(ctx, bob.ID, a.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: otherTask.ID}); !errors.Is(err, ErrTaskRelationCrossProject) {
		t.Fatalf("cross-project dependency accepted: %v", err)
	}

	d := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "Parent for blocking guard"})
	e := mustCreateSubtask(t, store, bob.ID, d.ID, CreateSubtaskInput{Title: "Child for blocking guard"})
	for _, input := range []struct{ actor, taskID, target string }{{bob.ID, d.ID, e.ID}, {bob.ID, e.ID, d.ID}} {
		if _, err := store.CreateTaskRelation(ctx, input.actor, input.taskID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: input.target}); !errors.Is(err, ErrTaskRelationParentChild) {
			t.Fatalf("parent/child blocking accepted: %v", err)
		}
	}
	ordinaryParentChild := mustCreateRelation(t, store, bob.ID, d.ID, CreateTaskRelationInput{Kind: "related", TaskID: e.ID})
	if ordinaryParentChild.Kind != "related" || ordinaryParentChild.Task.ID != e.ID {
		t.Fatalf("ordinary parent/child association: %+v", ordinaryParentChild)
	}

	// A -> B -> C; adding C -> A and C -> B would close a cycle. A -> C is a valid shortcut.
	mustCreateRelation(t, store, bob.ID, a.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: b.ID})
	mustCreateRelation(t, store, bob.ID, b.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: c.ID})
	if _, err := store.CreateTaskRelation(ctx, bob.ID, c.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: a.ID}); !errors.Is(err, ErrTaskRelationCycle) {
		t.Fatalf("indirect cycle accepted: %v", err)
	}
	if _, err := store.CreateTaskRelation(ctx, bob.ID, c.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: b.ID}); !errors.Is(err, ErrTaskRelationCycle) {
		t.Fatalf("direct reverse cycle accepted: %v", err)
	}
	shortcut := mustCreateRelation(t, store, bob.ID, a.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: c.ID})
	if shortcut.State != "waiting" {
		t.Fatalf("shortcut relation: %+v", shortcut)
	}
	if _, err := store.CreateTaskRelation(ctx, bob.ID, a.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: b.ID}); !errors.Is(err, ErrTaskRelationDuplicate) {
		t.Fatalf("direct duplicate dependency accepted: %v", err)
	}
	if err := store.DeleteTaskRelation(ctx, bob.ID, a.ID, shortcut.ID); err != nil {
		t.Fatal(err)
	}

	// Direct SQL cannot bypass basic data invariants, including a sequential cycle.
	insert := func(projectID, source, target, kind string) error {
		_, err := store.db.ExecContext(ctx, `INSERT INTO task_relations(project_id,source_task_id,target_task_id,kind,created_by) VALUES($1::bigint,$2::bigint,$3::bigint,$4,$5::bigint)`, projectID, source, target, kind, bob.ID)
		return err
	}
	if err := insert(project.ID, a.ID, b.ID, "related"); err != nil {
		t.Fatalf("direct related insert: %v", err)
	}
	if err := insert(project.ID, b.ID, a.ID, "related"); err == nil {
		t.Fatal("database accepted reversed duplicate ordinary relation")
	}
	if err := insert(project.ID, project.ID, otherTask.ID, "related"); err == nil {
		t.Fatal("database accepted cross-project relation")
	}
	if err := insert(project.ID, d.ID, e.ID, "blocked_by"); err == nil {
		t.Fatal("database accepted parent/child blocking")
	}
	if err := insert(project.ID, c.ID, a.ID, "blocked_by"); err == nil {
		t.Fatal("database accepted dependency cycle")
	}
	if err := insert(project.ID, a.ID, c.ID, "blocked_by"); err != nil {
		t.Fatalf("direct shortcut insert: %v", err)
	}
	var edges int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM task_relations WHERE project_id=$1::bigint AND kind='blocked_by'`, project.ID).Scan(&edges); err != nil || edges != 3 {
		t.Fatalf("unexpected persisted edges=%d err=%v", edges, err)
	}
}

func TestPostgresTaskRelationConcurrentGraphSafety(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project := taskTestProject(t, store, admin, users)
	type outcome struct {
		relation TaskRelation
		err      error
	}
	race := func(ops []func() outcome) []outcome {
		start := make(chan struct{})
		results := make(chan outcome, len(ops))
		var ready sync.WaitGroup
		ready.Add(len(ops))
		for _, op := range ops {
			go func(fn func() outcome) { ready.Done(); <-start; results <- fn() }(op)
		}
		ready.Wait()
		close(start)
		out := make([]outcome, len(ops))
		for i := range ops {
			out[i] = <-results
		}
		return out
	}
	for i := 0; i < 12; i++ {
		x := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Opposite X %d", i)})
		y := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Opposite Y %d", i)})
		res := race([]func() outcome{
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, x.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: y.ID})
				return outcome{r, err}
			},
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, y.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: x.ID})
				return outcome{r, err}
			},
		})
		successes, cycles := 0, 0
		for _, item := range res {
			if item.err == nil {
				successes++
			}
			if errors.Is(item.err, ErrTaskRelationCycle) {
				cycles++
			}
		}
		if successes != 1 || cycles != 1 {
			t.Fatalf("opposite race %d: successes=%d cycles=%d results=%+v", i, successes, cycles, res)
		}

		u := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Ordinary U %d", i)})
		v := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Ordinary V %d", i)})
		res = race([]func() outcome{
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, u.ID, CreateTaskRelationInput{Kind: "related", TaskID: v.ID})
				return outcome{r, err}
			},
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, v.ID, CreateTaskRelationInput{Kind: "related", TaskID: u.ID})
				return outcome{r, err}
			},
		})
		successes, duplicate := 0, 0
		for _, item := range res {
			if item.err == nil {
				successes++
			}
			if errors.Is(item.err, ErrTaskRelationDuplicate) {
				duplicate++
			}
		}
		if successes != 1 || duplicate != 1 {
			t.Fatalf("ordinary race %d: successes=%d duplicates=%d results=%+v", i, successes, duplicate, res)
		}

		w := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Coexist W %d", i)})
		z := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Coexist Z %d", i)})
		res = race([]func() outcome{
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, w.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: z.ID})
				return outcome{r, err}
			},
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, w.ID, CreateTaskRelationInput{Kind: "related", TaskID: z.ID})
				return outcome{r, err}
			},
		})
		if res[0].err != nil || res[1].err != nil {
			t.Fatalf("ordinary + one-way blocking should coexist %d: %+v", i, res)
		}
	}
	for i := 0; i < 12; i++ {
		x := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Triangle X %d", i)})
		y := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Triangle Y %d", i)})
		z := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Triangle Z %d", i)})
		res := race([]func() outcome{
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, x.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: y.ID})
				return outcome{r, err}
			},
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, y.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: z.ID})
				return outcome{r, err}
			},
			func() outcome {
				r, err := store.CreateTaskRelation(ctx, bob.ID, z.ID, CreateTaskRelationInput{Kind: "blocked_by", TaskID: x.ID})
				return outcome{r, err}
			},
		})
		successes, cycles := 0, 0
		for _, item := range res {
			if item.err == nil {
				successes++
			}
			if errors.Is(item.err, ErrTaskRelationCycle) {
				cycles++
			}
		}
		if successes != 2 || cycles != 1 {
			t.Fatalf("triangle race %d: successes=%d cycles=%d results=%+v", i, successes, cycles, res)
		}
		var cyclic int
		if err := store.db.QueryRowContext(ctx, `WITH RECURSIVE walk(start_id,node_id) AS (
			SELECT source_task_id,target_task_id FROM task_relations WHERE project_id=$1::bigint AND kind='blocked_by'
			UNION SELECT w.start_id,r.target_task_id FROM walk w JOIN task_relations r ON r.source_task_id=w.node_id AND r.project_id=$1::bigint AND r.kind='blocked_by'
		) SELECT count(*) FROM walk WHERE start_id=node_id`, project.ID).Scan(&cyclic); err != nil || cyclic != 0 {
			t.Fatalf("persisted graph contains cycle after triangle %d: %d %v", i, cyclic, err)
		}
	}
	_ = alice
}

func TestTaskRelationHTTPContract(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project := taskTestProject(t, store, admin, users)
	aliceID := alice.ID
	a := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "HTTP relation A", AssigneeID: &aliceID})
	b := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "HTTP relation B"})
	c := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "HTTP relation C"})
	d := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "HTTP relation parent"})
	e := mustCreateSubtask(t, store, bob.ID, d.ID, CreateSubtaskInput{Title: "HTTP relation child"})
	other, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "HTTP other project", AdminIDs: []string{admin.User.ID}, MemberIDs: []string{bob.ID}})
	if err != nil {
		t.Fatal(err)
	}
	otherTask := mustCreateTask(t, store, bob.ID, other.ID, CreateTaskInput{Title: "HTTP other task"})
	h := NewHandler(store)
	path := func(id string) string { return "/api/v1/tasks/" + id + "/relations" }
	request := func(method, target, body, token string) *httptest.ResponseRecorder {
		return call(h, method, target, body, token)
	}

	w := request("POST", path(a.ID), `{"kind":"related","task_id":"`+b.ID+`"}`, sessions["bob"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("create HTTP related: %d %s", w.Code, w.Body)
	}
	var related TaskRelation
	if err := json.Unmarshal(w.Body.Bytes(), &related); err != nil || related.Kind != "related" || related.Task.ID != b.ID || related.ID == "" {
		t.Fatalf("HTTP related payload: %s %v", w.Body, err)
	}
	w = request("GET", path(b.ID), "", sessions["charlie"].Token)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"`+related.ID+`"`) || !strings.Contains(w.Body.String(), `"task":{"id":"`+a.ID+`"`) || !strings.Contains(w.Body.String(), `"can_remove":false`) {
		t.Fatalf("GET symmetric view: %d %s", w.Code, w.Body)
	}
	w = request("POST", path(a.ID), `{"kind":"blocked_by","task_id":"`+c.ID+`"}`, sessions["bob"].Token)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"kind":"blocked_by"`) || !strings.Contains(w.Body.String(), `"state":"waiting"`) {
		t.Fatalf("create HTTP blocked_by: %d %s", w.Code, w.Body)
	}
	var blocked TaskRelation
	if err := json.Unmarshal(w.Body.Bytes(), &blocked); err != nil {
		t.Fatal(err)
	}
	w = request("GET", path(c.ID), "", sessions["bob"].Token)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"kind":"blocks"`) || !strings.Contains(w.Body.String(), `"role":"blocking"`) || !strings.Contains(w.Body.String(), `"task":{"id":"`+a.ID+`"`) {
		t.Fatalf("GET blocker view: %d %s", w.Code, w.Body)
	}
	if w = request("GET", path(a.ID), "", sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":2`) {
		t.Fatalf("GET relation list: %d %s", w.Code, w.Body)
	}

	for _, tc := range []struct {
		method, target, body, token string
		status                      int
		code                        string
	}{
		{"POST", path(a.ID), `{"kind":"related","task_id":"` + a.ID + `"}`, sessions["bob"].Token, 409, "task_relation_self"},
		{"POST", path(b.ID), `{"kind":"related","task_id":"` + a.ID + `"}`, sessions["bob"].Token, 409, "task_relation_duplicate"},
		{"POST", path(a.ID), `{"kind":"blocked_by","task_id":"` + c.ID + `"}`, sessions["bob"].Token, 409, "task_relation_duplicate"},
		{"POST", path(c.ID), `{"kind":"blocked_by","task_id":"` + a.ID + `"}`, sessions["bob"].Token, 409, "task_relation_cycle"},
		{"POST", path(a.ID), `{"kind":"related","task_id":"` + otherTask.ID + `"}`, sessions["bob"].Token, 409, "task_relation_cross_project"},
		{"POST", path(d.ID), `{"kind":"blocked_by","task_id":"` + e.ID + `"}`, sessions["bob"].Token, 409, "task_relation_parent_child"},
		{"POST", path(a.ID), `{"kind":"blocks","task_id":"` + b.ID + `"}`, sessions["bob"].Token, 422, "validation_failed"},
		{"POST", path(a.ID), `{"kind":"related","task_id":"bad"}`, sessions["bob"].Token, 422, "validation_failed"},
		{"POST", path(a.ID), `{"kind":"related","task_id":"` + b.ID + `","unknown":true}`, sessions["bob"].Token, 400, "invalid request"},
		{"POST", "/api/v1/tasks/bad/relations", `{"kind":"related","task_id":"` + b.ID + `"}`, sessions["bob"].Token, 400, "invalid request"},
		{"DELETE", path(a.ID) + "/bad", "", sessions["bob"].Token, 400, "invalid request"},
		{"POST", path(a.ID), `{"kind":"related","task_id":"` + b.ID + `"}`, "", 401, "unauthorized"},
		{"GET", path(a.ID), "", sessions["dora"].Token, 404, "not found"},
		{"POST", path(a.ID), `{"kind":"related","task_id":"` + b.ID + `"}`, sessions["dora"].Token, 404, "not found"},
		{"POST", path(a.ID), `{"kind":"related","task_id":"` + b.ID + `"}`, sessions["charlie"].Token, 403, "forbidden"},
		{"DELETE", path(a.ID) + "/" + blocked.ID, "", sessions["charlie"].Token, 403, "forbidden"},
	} {
		w = request(tc.method, tc.target, tc.body, tc.token)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), `"`+tc.code+`"`) {
			t.Fatalf("%s %s %s => %d %s, want %d %s", tc.method, tc.target, tc.body, w.Code, w.Body, tc.status, tc.code)
		}
	}
	if w = request("DELETE", path(a.ID)+"/"+blocked.ID, "", sessions["bob"].Token); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("DELETE relation: %d %q", w.Code, w.Body.String())
	}
	if w = request("DELETE", path(a.ID)+"/"+blocked.ID, "", sessions["bob"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing relation: %d %s", w.Code, w.Body)
	}
	if w = request("GET", path(c.ID), "", sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("removed relation visible from blocker: %d %s", w.Code, w.Body)
	}
}
