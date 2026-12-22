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

type checklistFixture struct {
	store    *Postgres
	admin    Session
	users    map[string]User
	sessions map[string]Session
	project  Project
	task     Task
}

func setupChecklistFixture(t *testing.T) checklistFixture {
	t.Helper()
	store, admin, users, sessions := setupProjectFixture(t)
	ctx := context.Background()
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Checklist Delivery", Description: "Blank checklists",
		AdminIDs: []string{users["alice"].ID}, MemberIDs: []string{users["bob"].ID, users["charlie"].ID, users["dora"].ID},
	})
	if err != nil {
		t.Fatalf("create checklist project: %v", err)
	}
	assignee := users["charlie"].ID
	task, err := store.CreateTask(ctx, users["bob"].ID, project.ID, CreateTaskInput{Title: "Release checklist", AssigneeID: &assignee})
	if err != nil {
		t.Fatalf("create checklist task: %v", err)
	}
	return checklistFixture{store: store, admin: admin, users: users, sessions: sessions, project: project, task: task}
}

func checklistItemByTitle(t *testing.T, checklist TaskChecklist, title string) TaskChecklistItem {
	t.Helper()
	for _, item := range checklist.Items {
		if item.Title == title {
			return item
		}
	}
	t.Fatalf("checklist item %q not found in %+v", title, checklist.Items)
	return TaskChecklistItem{}
}

func checklistHistoryDetails(t *testing.T, entry TaskHistoryEntry) map[string]any {
	t.Helper()
	var details map[string]any
	if err := json.Unmarshal(entry.Details, &details); err != nil {
		t.Fatalf("decode history details %s: %v", entry.Details, err)
	}
	return details
}

func TestTaskChecklistLifecycleProgressHistoryAndSubmission(t *testing.T) {
	ctx := context.Background()
	f := setupChecklistFixture(t)
	store := f.store
	bob, charlie, dora := f.users["bob"], f.users["charlie"], f.users["dora"]
	wrongVersion := int64(99)

	first, err := store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "  发布前检查  "})
	if err != nil || first.Title != "发布前检查" || first.Version != 1 || len(first.Items) != 0 || first.Progress != (TaskChecklistProgress{}) {
		t.Fatalf("create blank checklist: %+v %v", first, err)
	}
	second, err := store.CreateTaskChecklist(ctx, f.admin.User.ID, f.task.ID, CreateChecklistInput{Title: "回归检查"})
	if err != nil || second.Title != "回归检查" || second.Version != 1 || second.ID == first.ID {
		t.Fatalf("second blank checklist: %+v %v", second, err)
	}
	list, err := store.ListTaskChecklists(ctx, dora.ID, f.task.ID)
	if err != nil || len(list.Items) != 2 || list.Items[0].ID != first.ID || list.Items[1].ID != second.ID {
		t.Fatalf("list multiple checklists: %+v %v", list, err)
	}
	if _, err = store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "   "}); err == nil {
		t.Fatal("accepted empty checklist title")
	}
	if _, err = store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "line\nbreak"}); err == nil {
		t.Fatal("accepted control characters in checklist title")
	}
	if _, err = store.UpdateTaskChecklist(ctx, bob.ID, f.task.ID, first.ID, UpdateChecklistInput{Title: "stale", Version: wrongVersion}); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("stale checklist rename: %v", err)
	}

	// Three items retain insertion positions even after an item is renamed.
	added, err := store.CreateTaskChecklistItem(ctx, bob.ID, f.task.ID, first.ID, CreateChecklistItemInput{Title: "  自测  ", Version: first.Version})
	if err != nil || added.Version != 2 || len(added.Items) != 1 || added.Items[0].Title != "自测" || added.Items[0].Position != 0 || added.Items[0].Completed || added.Items[0].OperatedBy.ID != bob.ID {
		t.Fatalf("add first item: %+v %v", added, err)
	}
	added, err = store.CreateTaskChecklistItem(ctx, bob.ID, f.task.ID, first.ID, CreateChecklistItemInput{Title: "代码审查", Version: added.Version})
	if err != nil || added.Version != 3 || len(added.Items) != 2 || added.Items[1].Position != 1 {
		t.Fatalf("add second item: %+v %v", added, err)
	}
	added, err = store.CreateTaskChecklistItem(ctx, bob.ID, f.task.ID, first.ID, CreateChecklistItemInput{Title: "更新文档", Version: added.Version})
	if err != nil || added.Version != 4 || len(added.Items) != 3 || added.Items[2].Position != 2 || added.Progress != (TaskChecklistProgress{Total: 3}) {
		t.Fatalf("add third item: %+v %v", added, err)
	}
	firstItem := added.Items[0]
	time.Sleep(2 * time.Millisecond)
	renamed, err := store.UpdateTaskChecklistItem(ctx, bob.ID, f.task.ID, first.ID, firstItem.ID, UpdateChecklistItemInput{Title: taskStringPtr("完成自测"), Version: added.Version})
	if err != nil || renamed.Version != 5 || renamed.Items[0].Version != firstItem.Version+1 || renamed.Items[0].OperatedBy.ID != bob.ID {
		t.Fatalf("rename checklist item: %+v %v", renamed, err)
	}
	if old := checklistItemByTitle(t, renamed, "完成自测"); old.OperatedAt.Before(firstItem.OperatedAt) {
		t.Fatalf("item operation time moved backwards: %s < %s", old.OperatedAt, firstItem.OperatedAt)
	}

	// A non-editor project member may check and uncheck items. The last operator
	// and operation time belong to the person toggling, not the task creator.
	cleared := false
	checked, err := store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, first.ID, firstItem.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(true), Version: renamed.Version})
	if err != nil || checked.Version != 6 || checked.Progress != (TaskChecklistProgress{Completed: 1, Total: 3, Percent: 33}) {
		t.Fatalf("member checks item: %+v %v", checked, err)
	}
	if changed := checklistItemByTitle(t, checked, "完成自测"); !changed.Completed || changed.OperatedBy.ID != dora.ID || changed.OperatedAt.Before(firstItem.OperatedAt) {
		t.Fatalf("checked item operator/time: %+v", changed)
	}
	if _, err = store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, first.ID, firstItem.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(false), Version: renamed.Version}); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("stale member toggle: %v", err)
	}
	unchecked, err := store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, first.ID, firstItem.ID, UpdateChecklistItemInput{Completed: &cleared, Version: checked.Version})
	if err != nil || unchecked.Version != 7 || unchecked.Progress != (TaskChecklistProgress{Total: 3}) || checklistItemByTitle(t, unchecked, "完成自测").Completed {
		t.Fatalf("member unchecks item: %+v %v", unchecked, err)
	}
	current := unchecked
	for _, title := range []string{"完成自测", "代码审查", "更新文档"} {
		item := checklistItemByTitle(t, current, title)
		current, err = store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, first.ID, item.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(true), Version: current.Version})
		if err != nil {
			t.Fatalf("complete %s: %v", title, err)
		}
	}
	if current.Progress != (TaskChecklistProgress{Completed: 3, Total: 3, Percent: 100}) {
		t.Fatalf("full progress: %+v", current.Progress)
	}
	thirdItem := checklistItemByTitle(t, current, "更新文档")
	current, err = store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, first.ID, thirdItem.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(false), Version: current.Version})
	if err != nil || current.Progress != (TaskChecklistProgress{Completed: 2, Total: 3, Percent: 66}) {
		t.Fatalf("progress after uncheck: %+v %v", current.Progress, err)
	}

	// Reordering requires an exact permutation, changes persisted positions and
	// preserves the operator who last changed each item.
	byTitle := map[string]string{}
	for _, item := range current.Items {
		byTitle[item.Title] = item.ID
	}
	order := []string{byTitle["更新文档"], byTitle["完成自测"], byTitle["代码审查"]}
	if _, err = store.ReorderTaskChecklistItems(ctx, bob.ID, f.task.ID, first.ID, ReorderChecklistItemsInput{ItemIDs: order[:2], Version: current.Version}); err == nil {
		t.Fatal("accepted reorder with missing items")
	}
	if _, err = store.ReorderTaskChecklistItems(ctx, bob.ID, f.task.ID, first.ID, ReorderChecklistItemsInput{ItemIDs: []string{order[0], order[0], order[1]}, Version: current.Version}); err == nil {
		t.Fatal("accepted reorder with duplicate items")
	}
	reordered, err := store.ReorderTaskChecklistItems(ctx, bob.ID, f.task.ID, first.ID, ReorderChecklistItemsInput{ItemIDs: order, Version: current.Version})
	if err != nil {
		t.Fatalf("reorder items: %v", err)
	}
	for position, title := range []string{"更新文档", "完成自测", "代码审查"} {
		if item := checklistItemByTitle(t, reordered, title); item.Position != position {
			t.Fatalf("item %s position %d, want %d", title, item.Position, position)
		}
	}
	noOp, err := store.ReorderTaskChecklistItems(ctx, bob.ID, f.task.ID, first.ID, ReorderChecklistItemsInput{ItemIDs: order, Version: reordered.Version})
	if err != nil || noOp.Version != reordered.Version {
		t.Fatalf("same order should be a no-op: %+v %v", noOp, err)
	}

	renamedChecklist, err := store.UpdateTaskChecklist(ctx, bob.ID, f.task.ID, first.ID, UpdateChecklistInput{Title: "发布检查", Version: reordered.Version})
	if err != nil || renamedChecklist.Title != "发布检查" || renamedChecklist.Version != reordered.Version+1 {
		t.Fatalf("rename checklist: %+v %v", renamedChecklist, err)
	}
	deletedItem := checklistItemByTitle(t, renamedChecklist, "代码审查")
	afterDelete, err := store.DeleteTaskChecklistItem(ctx, bob.ID, f.task.ID, first.ID, deletedItem.ID, renamedChecklist.Version)
	if err != nil || afterDelete.Version != renamedChecklist.Version+1 || len(afterDelete.Items) != 2 || afterDelete.Progress != (TaskChecklistProgress{Completed: 1, Total: 2, Percent: 50}) {
		t.Fatalf("delete checked item: %+v %v", afterDelete, err)
	}
	if err = store.DeleteTaskChecklist(ctx, bob.ID, f.task.ID, second.ID, wrongVersion); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("stale checklist delete: %v", err)
	}
	if err = store.DeleteTaskChecklist(ctx, bob.ID, f.task.ID, second.ID, second.Version); err != nil {
		t.Fatalf("delete empty checklist: %v", err)
	}
	remaining, err := store.ListTaskChecklists(ctx, bob.ID, f.task.ID)
	if err != nil || len(remaining.Items) != 1 || remaining.Items[0].Title != "发布检查" {
		t.Fatalf("list after delete: %+v %v", remaining, err)
	}

	// Submission is allowed with unfinished items, and history snapshots the
	// unfinished count at the moment of submission.
	started, err := store.StartTask(ctx, charlie.ID, f.task.ID, TaskVersionInput{})
	if err != nil {
		t.Fatalf("start checklist task: %v", err)
	}
	submitted, err := store.SubmitTask(ctx, charlie.ID, f.task.ID, TaskVersionInput{Version: taskInt64Ptr(started.Version)})
	if err != nil || submitted.Status != taskStatusPendingAcceptance {
		t.Fatalf("submit with unfinished checklist items: %+v %v", submitted, err)
	}

	history, err := store.ListTaskHistory(ctx, bob.ID, f.task.ID, 1, 100)
	if err != nil {
		t.Fatalf("list checklist history: %v", err)
	}
	for _, action := range []string{"checklist.created", "checklist.updated", "checklist.deleted", "checklist.item_added", "checklist.item_updated", "checklist.item_deleted", "checklist.items_reordered", "task.submitted"} {
		entry := findTaskHistoryAction(t, history, action)
		if entry.Action != action {
			t.Fatalf("missing history action %s in %+v", action, history.Items)
		}
	}
	createdEvent := findTaskHistoryAction(t, history, "checklist.created")
	if details := checklistHistoryDetails(t, createdEvent); details["title"] != "回归检查" {
		t.Fatalf("latest checklist creation snapshot: %+v", details)
	}
	updatedChecklistEvent := findTaskHistoryAction(t, history, "checklist.updated")
	updatedDetails := checklistHistoryDetails(t, updatedChecklistEvent)
	changes, _ := updatedDetails["changes"].(map[string]any)
	titleChange, _ := changes["title"].(map[string]any)
	if titleChange["from"] != "发布前检查" || titleChange["to"] != "发布检查" {
		t.Fatalf("checklist rename snapshot did not preserve old title: %+v", updatedDetails)
	}
	deletedChecklistEvent := findTaskHistoryAction(t, history, "checklist.deleted")
	if details := checklistHistoryDetails(t, deletedChecklistEvent); details["title"] != "回归检查" || details["item_count"] != float64(0) {
		t.Fatalf("checklist deletion snapshot: %+v", details)
	}
	deletedItemEvent := findTaskHistoryAction(t, history, "checklist.item_deleted")
	if details := checklistHistoryDetails(t, deletedItemEvent); details["title"] != "代码审查" {
		t.Fatalf("item deletion snapshot: %+v", details)
	}
	submittedEvent := findTaskHistoryAction(t, history, "task.submitted")
	if details := checklistHistoryDetails(t, submittedEvent); details["unfinished_checklist_items"] != float64(1) {
		t.Fatalf("submission unfinished count: %+v", details)
	}
}

func TestTaskChecklistPermissionsArchiveTerminalStatesAndHTTP(t *testing.T) {
	ctx := context.Background()
	f := setupChecklistFixture(t)
	store := f.store
	alice, bob, charlie, dora := f.users["alice"], f.users["bob"], f.users["charlie"], f.users["dora"]
	created, err := store.CreateUsers(ctx, f.admin.User.ID, []CreateAccountInput{{Username: "erin", DisplayName: "Erin Outside"}})
	if err != nil || len(created) != 1 {
		t.Fatalf("create outsider: %+v %v", created, err)
	}
	erin := created[0].User.ID
	checklist, err := store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "权限检查"})
	if err != nil {
		t.Fatal(err)
	}
	withItem, err := store.CreateTaskChecklistItem(ctx, bob.ID, f.task.ID, checklist.ID, CreateChecklistItemInput{Title: "确认权限", Version: checklist.Version})
	if err != nil {
		t.Fatal(err)
	}
	item := withItem.Items[0]
	if _, err = store.ListTaskChecklists(ctx, erin, f.task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider listed checklists: %v", err)
	}
	if _, err = store.UpdateTaskChecklistItem(ctx, erin, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(true), Version: withItem.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider toggled item: %v", err)
	}
	if _, err = store.CreateTaskChecklist(ctx, dora.ID, f.task.ID, CreateChecklistInput{Title: "Denied"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member created checklist: %v", err)
	}
	if _, err = store.CreateTaskChecklistItem(ctx, dora.ID, f.task.ID, checklist.ID, CreateChecklistItemInput{Title: "Denied", Version: withItem.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member added item: %v", err)
	}
	if _, err = store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Title: taskStringPtr("Hijack"), Version: withItem.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member renamed item: %v", err)
	}
	if _, err = store.UpdateTaskChecklist(ctx, dora.ID, f.task.ID, checklist.ID, UpdateChecklistInput{Title: "Hijack", Version: withItem.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member renamed checklist: %v", err)
	}
	if _, err = store.ReorderTaskChecklistItems(ctx, dora.ID, f.task.ID, checklist.ID, ReorderChecklistItemsInput{ItemIDs: []string{item.ID}, Version: withItem.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member reordered items: %v", err)
	}
	if _, err = store.DeleteTaskChecklistItem(ctx, dora.ID, f.task.ID, checklist.ID, item.ID, withItem.Version); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member deleted item: %v", err)
	}
	if err = store.DeleteTaskChecklist(ctx, dora.ID, f.task.ID, checklist.ID, withItem.Version); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member deleted checklist: %v", err)
	}
	// A member may submit a complete payload when only completed actually changes.
	toggled, err := store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Title: taskStringPtr("确认权限"), Completed: taskBoolPtr(true), Version: withItem.Version})
	if err != nil || !toggled.Items[0].Completed || toggled.Items[0].OperatedBy.ID != dora.ID {
		t.Fatalf("member toggle with unchanged title: %+v %v", toggled, err)
	}
	toggledByAdmin, err := store.UpdateTaskChecklistItem(ctx, alice.ID, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Title: taskStringPtr("管理员改名"), Version: toggled.Version})
	if err != nil || toggledByAdmin.Items[0].Title != "管理员改名" || !toggledByAdmin.Items[0].Completed {
		t.Fatalf("project admin edits item: %+v %v", toggledByAdmin, err)
	}

	// Archive keeps reads available and rejects every checklist mutation.
	if _, err = store.ArchiveProject(ctx, alice.ID, f.project.ID); err != nil {
		t.Fatal(err)
	}
	if page, listErr := store.ListTaskChecklists(ctx, dora.ID, f.task.ID); listErr != nil || len(page.Items) != 1 || page.Items[0].Title != "权限检查" {
		t.Fatalf("archived read: %+v %v", page, listErr)
	}
	if _, err = store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "Archived"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived create: %v", err)
	}
	if _, err = store.UpdateTaskChecklist(ctx, bob.ID, f.task.ID, checklist.ID, UpdateChecklistInput{Title: "Archived", Version: toggledByAdmin.Version}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived rename checklist: %v", err)
	}
	if _, err = store.CreateTaskChecklistItem(ctx, bob.ID, f.task.ID, checklist.ID, CreateChecklistItemInput{Title: "Archived", Version: toggledByAdmin.Version}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived create item: %v", err)
	}
	if _, err = store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(false), Version: toggledByAdmin.Version}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived toggle: %v", err)
	}
	if _, err = store.ReorderTaskChecklistItems(ctx, bob.ID, f.task.ID, checklist.ID, ReorderChecklistItemsInput{ItemIDs: []string{item.ID}, Version: toggledByAdmin.Version}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived reorder: %v", err)
	}
	if _, err = store.DeleteTaskChecklistItem(ctx, bob.ID, f.task.ID, checklist.ID, item.ID, toggledByAdmin.Version); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived item delete: %v", err)
	}
	if err = store.DeleteTaskChecklist(ctx, bob.ID, f.task.ID, checklist.ID, toggledByAdmin.Version); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived checklist delete: %v", err)
	}
	if _, err = store.RestoreProject(ctx, alice.ID, f.project.ID); err != nil {
		t.Fatal(err)
	}

	// Completed and cancelled tasks stay readable, reject mutations, and become
	// editable again after the task is reopened.
	started, err := store.StartTask(ctx, charlie.ID, f.task.ID, TaskVersionInput{})
	if err != nil {
		t.Fatal(err)
	}
	submitted, err := store.SubmitTask(ctx, charlie.ID, f.task.ID, TaskVersionInput{Version: taskInt64Ptr(started.Version)})
	if err != nil {
		t.Fatal(err)
	}
	completed, err := store.AcceptTask(ctx, bob.ID, f.task.ID, TaskAcceptInput{Version: taskInt64Ptr(submitted.Version)})
	if err != nil || completed.Status != taskStatusCompleted {
		t.Fatalf("accept task: %+v %v", completed, err)
	}
	if page, listErr := store.ListTaskChecklists(ctx, dora.ID, f.task.ID); listErr != nil || len(page.Items) != 1 {
		t.Fatalf("completed read: %+v %v", page, listErr)
	}
	if _, err = store.UpdateTaskChecklistItem(ctx, dora.ID, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(false), Version: toggledByAdmin.Version}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("completed toggle: %v", err)
	}
	if _, err = store.CreateTaskChecklist(ctx, bob.ID, f.task.ID, CreateChecklistInput{Title: "Completed"}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("completed checklist create: %v", err)
	}
	if _, err = store.ReorderTaskChecklistItems(ctx, bob.ID, f.task.ID, checklist.ID, ReorderChecklistItemsInput{ItemIDs: []string{item.ID}, Version: toggledByAdmin.Version}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("completed reorder: %v", err)
	}
	if _, err = store.UpdateTaskChecklist(ctx, bob.ID, f.task.ID, checklist.ID, UpdateChecklistInput{Title: "Completed rename", Version: toggledByAdmin.Version}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("completed checklist rename: %v", err)
	}
	if err = store.DeleteTaskChecklist(ctx, bob.ID, f.task.ID, checklist.ID, toggledByAdmin.Version); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("completed checklist delete: %v", err)
	}
	reopened, err := store.ReopenTask(ctx, bob.ID, f.task.ID, TaskReopenInput{Version: taskInt64Ptr(completed.Version)})
	if err != nil || reopened.Status != taskStatusPending {
		t.Fatalf("reopen task: %+v %v", reopened, err)
	}
	editableAgain, err := store.UpdateTaskChecklistItem(ctx, charlie.ID, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(false), Version: toggledByAdmin.Version})
	if err != nil || editableAgain.Version != toggledByAdmin.Version+1 || editableAgain.Items[0].Completed {
		t.Fatalf("toggle after reopen: %+v %v", editableAgain, err)
	}
	cancelled, err := store.CancelTask(ctx, bob.ID, f.task.ID, TaskCancelInput{Version: taskInt64Ptr(reopened.Version)})
	if err != nil || cancelled.Status != taskStatusCancelled {
		t.Fatalf("cancel task: %+v %v", cancelled, err)
	}
	if page, listErr := store.ListTaskChecklists(ctx, dora.ID, f.task.ID); listErr != nil || len(page.Items) != 1 {
		t.Fatalf("cancelled read: %+v %v", page, listErr)
	}
	if _, err = store.UpdateTaskChecklistItem(ctx, charlie.ID, f.task.ID, checklist.ID, item.ID, UpdateChecklistItemInput{Completed: taskBoolPtr(true), Version: editableAgain.Version}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("cancelled toggle: %v", err)
	}
	if _, err = store.DeleteTaskChecklistItem(ctx, bob.ID, f.task.ID, checklist.ID, item.ID, editableAgain.Version); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("cancelled item delete: %v", err)
	}

	// HTTP layer maps the contract, requires confirmation for deletion and exposes
	// machine-readable conflict codes. A second task remains active after archive.
	httpTask, err := store.CreateTask(ctx, bob.ID, f.project.ID, CreateTaskInput{Title: "HTTP checklist task"})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store)
	base := "/api/v1/tasks/" + httpTask.ID + "/checklists"
	if w := call(h, "GET", base, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", base, `{"title":"HTTP"}`, f.sessions["dora"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("member HTTP create: %d %s", w.Code, w.Body)
	}
	w := call(h, "POST", base, `{"title":"  HTTP 清单  "}`, f.sessions["bob"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("HTTP create checklist: %d %s", w.Code, w.Body)
	}
	var checklistView TaskChecklist
	if err = json.Unmarshal(w.Body.Bytes(), &checklistView); err != nil || checklistView.Title != "HTTP 清单" || checklistView.Version != 1 {
		t.Fatalf("HTTP create response: %+v %v %s", checklistView, err, w.Body)
	}
	itemBase := base + "/" + checklistView.ID + "/items"
	if w = call(h, "POST", itemBase, `{"title":"HTTP 项"}`, f.sessions["bob"].Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP item without checklist version: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", itemBase, `{"title":"`+strings.Repeat("长", 501)+`","version":1}`, f.sessions["bob"].Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP overly long item title: %d %s", w.Code, w.Body)
	}
	w = call(h, "POST", itemBase, `{"title":"HTTP 项","version":1}`, f.sessions["bob"].Token)
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &checklistView) != nil || checklistView.Version != 2 || len(checklistView.Items) != 1 {
		t.Fatalf("HTTP add item: %d %s", w.Code, w.Body)
	}
	itemID := checklistView.Items[0].ID
	w = call(h, "PATCH", itemBase+"/"+itemID, `{"completed":true,"version":2}`, f.sessions["dora"].Token)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &checklistView) != nil || checklistView.Version != 3 || checklistView.Items[0].Version != 2 || !checklistView.Items[0].Completed {
		t.Fatalf("HTTP member toggle: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"operated_by"`) || !strings.Contains(w.Body.String(), `"position":0`) {
		t.Fatalf("HTTP checklist item missing operator or position: %s", w.Body)
	}
	if checklistView.Items[0].OperatedBy.ID != f.users["dora"].ID || checklistView.Items[0].OperatedAt.IsZero() {
		t.Fatalf("HTTP item operator/time not populated: %+v", checklistView.Items[0])
	}
	w = call(h, "PATCH", itemBase+"/"+itemID, `{"completed":false,"version":2}`, f.sessions["dora"].Token)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"error":"checklist_conflict"`) {
		t.Fatalf("HTTP stale toggle: %d %s", w.Code, w.Body)
	}
	w = call(h, "PATCH", itemBase+"/"+itemID, `{"title":"Denied","version":3}`, f.sessions["dora"].Token)
	if w.Code != http.StatusForbidden {
		t.Fatalf("HTTP member rename: %d %s", w.Code, w.Body)
	}
	w = call(h, "PATCH", itemBase+"/reorder", `{"item_ids":["`+itemID+`"],"version":99}`, f.sessions["bob"].Token)
	if w.Code != http.StatusConflict {
		t.Fatalf("HTTP stale reorder: %d %s", w.Code, w.Body)
	}
	w = call(h, "PATCH", base+"/"+checklistView.ID, `{"title":"HTTP 改名","version":3}`, f.sessions["bob"].Token)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &checklistView) != nil || checklistView.Title != "HTTP 改名" || checklistView.Version != 4 {
		t.Fatalf("HTTP checklist rename: %d %s", w.Code, w.Body)
	}
	w = call(h, "DELETE", itemBase+"/"+itemID+"?version=4", "", f.sessions["bob"].Token)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP unconfirmed item delete: %d %s", w.Code, w.Body)
	}
	w = call(h, "DELETE", itemBase+"/"+itemID+"?confirmed=true&version=4", "", f.sessions["bob"].Token)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &checklistView) != nil || len(checklistView.Items) != 0 || checklistView.Version != 5 {
		t.Fatalf("HTTP confirmed item delete: %d %s", w.Code, w.Body)
	}
	w = call(h, "DELETE", base+"/"+checklistView.ID+"?confirmed=true", "", f.sessions["bob"].Token)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP delete without version: %d %s", w.Code, w.Body)
	}
	w = call(h, "DELETE", base+"/"+checklistView.ID+"?confirmed=true&version=5", "", f.sessions["bob"].Token)
	if w.Code != http.StatusNoContent {
		t.Fatalf("HTTP confirmed checklist delete: %d %s", w.Code, w.Body)
	}
	w = call(h, "GET", base, "", f.sessions["dora"].Token)
	var page TaskChecklistPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 0 {
		t.Fatalf("HTTP list after delete: %d %s", w.Code, w.Body)
	}
}

func taskBoolPtr(value bool) *bool { return &value }

func TestTaskChecklistConcurrentMutationUsesOneWinningVersion(t *testing.T) {
	ctx := context.Background()
	f := setupChecklistFixture(t)
	checklist, err := f.store.CreateTaskChecklist(ctx, f.users["bob"].ID, f.task.ID, CreateChecklistInput{Title: "并发"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"甲", "乙"} {
		checklist, err = f.store.CreateTaskChecklistItem(ctx, f.users["bob"].ID, f.task.ID, checklist.ID, CreateChecklistItemInput{Title: title, Version: checklist.Version})
		if err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for index, item := range checklist.Items {
		actor := f.users["charlie"].ID
		if index == 1 {
			actor = f.users["dora"].ID
		}
		wait.Add(1)
		go func(actorID, itemID string) {
			defer wait.Done()
			<-start
			_, updateErr := f.store.UpdateTaskChecklistItem(ctx, actorID, f.task.ID, checklist.ID, itemID, UpdateChecklistItemInput{Completed: taskBoolPtr(true), Version: checklist.Version})
			results <- updateErr
		}(actor, item.ID)
	}
	close(start)
	wait.Wait()
	close(results)
	successes, conflicts := 0, 0
	for result := range results {
		switch {
		case result == nil:
			successes++
		case errors.Is(result, ErrChecklistConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent checklist mutation error: %v", result)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent toggles: %d successes, %d conflicts", successes, conflicts)
	}
	page, err := f.store.ListTaskChecklists(ctx, f.users["bob"].ID, f.task.ID)
	if err != nil || len(page.Items) != 1 || page.Items[0].Version != checklist.Version+1 || page.Items[0].Progress.Completed != 1 || page.Items[0].Progress.Total != 2 {
		t.Fatalf("state after concurrent toggles: %+v %v", page, err)
	}
}
