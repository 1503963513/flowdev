package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func mustCreateSubtask(t *testing.T, store *Postgres, actorID, parentID string, input CreateSubtaskInput) Task {
	t.Helper()
	child, err := store.CreateSubtask(context.Background(), actorID, parentID, input)
	if err != nil {
		t.Fatalf("create subtask under %s: %v", parentID, err)
	}
	return child
}

func findChild(items []Task, id string) *Task {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}

func countTaskHistoryAction(t *testing.T, page TaskHistoryPage, action string) int {
	t.Helper()
	count := 0
	for _, entry := range page.Items {
		if entry.Action == action {
			count++
		}
	}
	return count
}

func requirePercent(t *testing.T, progress SubtaskProgress, want int) {
	t.Helper()
	if progress.Percent == nil || *progress.Percent != want {
		t.Fatalf("completion percent = %v, want %d; progress=%+v", progress.Percent, want, progress)
	}
}

func TestPostgresSubtaskCreationInheritanceAndIndependentDetails(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	configureImageTestStore(t, store, 1<<20, 50)
	categories, err := store.ListProjectCategories(ctx, alice.ID, project.ID)
	if err != nil || len(categories.Items) < 2 {
		t.Fatalf("list categories: %+v %v", categories, err)
	}
	labelOne, err := store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "backend"})
	if err != nil {
		t.Fatal(err)
	}
	labelTwo, err := store.CreateProjectLabel(ctx, alice.ID, project.ID, ProjectLabelInput{Name: "release"})
	if err != nil {
		t.Fatal(err)
	}
	due := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Microsecond)
	aliceID := alice.ID
	categoryOne := categories.Items[0].ID
	parent, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{
		Title: "Deliver release", Description: "Parent stays independently editable", Priority: taskPriorityUrgent,
		AssigneeID: &aliceID, DueAt: &due, CategoryID: &categoryOne, LabelIDs: []string{labelOne.ID, labelTwo.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	image, err := store.UploadImage(ctx, charlie.ID, project.ID, strings.NewReader(string(testPNG(t))), "child-shot.png")
	if err != nil {
		t.Fatal(err)
	}
	first := mustCreateSubtask(t, store, charlie.ID, parent.ID, CreateSubtaskInput{
		Title: "  Implement child API  ", Description: "  Child-only description  ", ImageIDs: []string{image.ID},
	})
	if first.Title != "Implement child API" || first.Description != "Child-only description" || first.Status != taskStatusPending || first.ProjectID != project.ID {
		t.Fatalf("unexpected child fields: %+v", first)
	}
	if first.ParentTask == nil || first.ParentTask.ID != parent.ID || first.ParentTask.Number != parent.Number || first.ParentTask.Title != parent.Title || first.ParentTask.Status != taskStatusPending {
		t.Fatalf("child parent reference: %+v", first.ParentTask)
	}
	if first.Creator.ID != charlie.ID || first.Assignee != nil {
		t.Fatalf("child ownership: %+v", first)
	}
	if first.Priority != taskPriorityUrgent || first.DueAt == nil || !first.DueAt.Equal(due) || first.Category == nil || first.Category.ID != categoryOne || len(first.Labels) != 2 || first.Labels[0].ID != labelOne.ID || first.Labels[1].ID != labelTwo.ID {
		t.Fatalf("child did not inherit parent defaults: %+v", first)
	}
	if len(first.Images) != 1 || first.Images[0].ID != image.ID || first.Images[0].TaskID == nil || *first.Images[0].TaskID != first.ID {
		t.Fatalf("child image attachment: %+v", first.Images)
	}
	if first.SubtaskProgress.Effective != 0 || first.SubtaskProgress.Percent != nil || first.CanCreateSubtask {
		t.Fatalf("leaf subtask progress or capabilities: %+v", first)
	}
	if _, got := readImageDownload(t, store, alice.ID, image.ID); string(got) != string(testPNG(t)) {
		t.Fatal("project member could not read child attachment")
	}
	if _, err = store.OpenImage(ctx, dora.ID, image.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider read child attachment: %v", err)
	}
	comment, err := store.CreateComment(ctx, alice.ID, first.ID, CreateCommentInput{Content: "Child discussion"})
	if err != nil || comment.TaskID != first.ID || comment.Author.ID != alice.ID {
		t.Fatalf("independent child comment: %+v %v", comment, err)
	}

	parentView, err := store.GetTask(ctx, bob.ID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if parentView.SubtaskProgress.Total != 1 || parentView.SubtaskProgress.Pending != 1 || parentView.SubtaskProgress.Effective != 1 || parentView.SubtaskProgress.Remaining != 1 {
		t.Fatalf("parent progress after first child: %+v", parentView.SubtaskProgress)
	}
	requirePercent(t, parentView.SubtaskProgress, 0)
	if parentView.CanCancel || !parentView.CanCreateSubtask {
		t.Fatalf("parent capabilities with unfinished child: %+v", parentView)
	}
	list, err := store.ListSubtasks(ctx, alice.ID, parent.ID)
	if err != nil || list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != first.ID || list.Progress.Total != 1 || list.Progress.Pending != 1 || list.Progress.Effective != 1 || list.Progress.Remaining != 1 || list.Progress.Percent == nil || *list.Progress.Percent != 0 {
		t.Fatalf("list subtasks: %+v %v", list, err)
	}
	if _, err = store.ListSubtasks(ctx, dora.ID, parent.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider listed subtasks: %v", err)
	}
	parentHistory, err := store.ListTaskHistory(ctx, bob.ID, parent.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	linkEvent := findTaskHistoryAction(t, parentHistory, "subtask.created")
	var linkDetails map[string]any
	if json.Unmarshal(linkEvent.Details, &linkDetails) != nil || linkDetails["subtask_id"] != first.ID || linkDetails["number"] != first.Number {
		t.Fatalf("parent link history: %s", linkEvent.Details)
	}
	childHistory, err := store.ListTaskHistory(ctx, alice.ID, first.ID, 1, 50)
	if err != nil || countTaskHistoryAction(t, childHistory, "comment.created") != 1 {
		t.Fatalf("child history: %+v %v", childHistory, err)
	}
	created := findTaskHistoryAction(t, childHistory, "task.created")
	var createdDetails map[string]any
	if json.Unmarshal(created.Details, &createdDetails) != nil {
		t.Fatal("decode child creation history")
	}
	parentSnapshot, ok := createdDetails["parent_task"].(map[string]any)
	if !ok || parentSnapshot["id"] != parent.ID || parentSnapshot["number"] != parent.Number {
		t.Fatalf("child history parent snapshot: %s", created.Details)
	}

	low, normal := taskPriorityLow, taskPriorityNormal
	overridden := mustCreateSubtask(t, store, bob.ID, parent.ID, CreateSubtaskInput{
		Title: "Independent unconfigured child", Priority: &low, AssigneeID: &charlie.ID,
		DueAt: OptionalTaskTime{Set: true}, CategoryID: OptionalTaskCategory{Set: true},
		LabelIDs: OptionalTaskLabels{Set: true, Value: []string{}},
	})
	if overridden.Priority != taskPriorityLow || overridden.Assignee == nil || overridden.Assignee.ID != charlie.ID || overridden.DueAt != nil || overridden.Category != nil || len(overridden.Labels) != 0 {
		t.Fatalf("explicit child overrides/clears: %+v", overridden)
	}
	if overridden.Creator.ID != bob.ID || overridden.ParentTask == nil || overridden.ParentTask.ID != parent.ID {
		t.Fatalf("overridden child context: %+v", overridden)
	}
	if notifications := notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, overridden.ID, "task.assigned"); len(notifications) != 1 {
		t.Fatalf("assignment notification for explicitly assigned child: %+v", notifications)
	}
	var reminderRows int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM task_due_reminders WHERE task_id IN ($1::bigint,$2::bigint)`, parent.ID, first.ID).Scan(&reminderRows); err != nil || reminderRows != 2 {
		t.Fatalf("parent and inherited-due child need independent reminders: count=%d err=%v", reminderRows, err)
	}
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM task_due_reminders WHERE task_id=$1::bigint`, overridden.ID).Scan(&reminderRows); err != nil || reminderRows != 0 {
		t.Fatalf("cleared child due should not create a reminder: count=%d err=%v", reminderRows, err)
	}

	todos, err := store.ListMyTasks(ctx, charlie.ID, MyTaskFilter{Scope: "todo", Status: "all", ProjectID: project.ID})
	if err != nil {
		t.Fatal(err)
	}
	if todoChild := findChild(todos.Items, overridden.ID); todoChild == nil || todoChild.ParentTask == nil || todoChild.ParentTask.ID != parent.ID {
		t.Fatalf("assigned child missing parent context in my todo: %+v", todos.Items)
	}
	projectTasks, err := store.ListProjectTasks(ctx, bob.ID, project.ID, TaskFilter{Status: "all", PageSize: 100})
	if err != nil || len(projectTasks.Items) != 3 {
		t.Fatalf("project list independent counts: %+v %v", projectTasks, err)
	}
	listedFirst, listedSecond := findChild(projectTasks.Items, first.ID), findChild(projectTasks.Items, overridden.ID)
	if listedFirst == nil || listedSecond == nil || listedFirst.ParentTask == nil || listedSecond.ParentTask == nil || listedFirst.Assignee != nil || listedSecond.Assignee == nil {
		t.Fatalf("project list child parent/assignee context: %+v", projectTasks.Items)
	}

	newTitle, newDue, categoryTwo := "Parent edited later", due.Add(12*time.Hour), categories.Items[1].ID
	editedParent, err := store.UpdateTask(ctx, bob.ID, parent.ID, UpdateTaskInput{
		Version: parentView.Version, Title: &newTitle, Priority: &normal, DueAt: OptionalTaskTime{Set: true, Value: &newDue},
		CategoryID: OptionalTaskCategory{Set: true, Value: &categoryTwo}, LabelIDs: OptionalTaskLabels{Set: true, Value: []string{labelTwo.ID}},
	})
	if err != nil || editedParent.Priority != normal || editedParent.DueAt == nil || !editedParent.DueAt.Equal(newDue) || len(editedParent.Labels) != 1 {
		t.Fatalf("edit parent after children: %+v %v", editedParent, err)
	}
	stillFirst, err := store.GetTask(ctx, charlie.ID, first.ID)
	if err != nil || stillFirst.Priority != taskPriorityUrgent || stillFirst.DueAt == nil || !stillFirst.DueAt.Equal(due) || stillFirst.Category == nil || stillFirst.Category.ID != categoryOne || len(stillFirst.Labels) != 2 {
		t.Fatalf("existing child changed with parent edits: %+v %v", stillFirst, err)
	}

	started, err := store.StartTask(ctx, charlie.ID, overridden.ID, TaskVersionInput{})
	if err != nil {
		t.Fatal(err)
	}
	submitted, err := store.SubmitTask(ctx, charlie.ID, overridden.ID, TaskVersionInput{Version: taskInt64Ptr(started.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcceptTask(ctx, bob.ID, overridden.ID, TaskAcceptInput{Version: taskInt64Ptr(submitted.Version)}); err != nil {
		t.Fatal(err)
	}
	parentView, err = store.GetTask(ctx, bob.ID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if parentView.SubtaskProgress.Total != 2 || parentView.SubtaskProgress.Completed != 1 || parentView.SubtaskProgress.Pending != 1 || parentView.SubtaskProgress.Effective != 2 || parentView.SubtaskProgress.Remaining != 1 {
		t.Fatalf("mixed progress: %+v", parentView.SubtaskProgress)
	}
	requirePercent(t, parentView.SubtaskProgress, 50)
	child2History, _ := store.ListTaskHistory(ctx, bob.ID, overridden.ID, 1, 50)
	if countTaskHistoryAction(t, child2History, "task.accepted") != 1 {
		t.Fatalf("independent child acceptance history: %+v", child2History)
	}
	parentHistory, _ = store.ListTaskHistory(ctx, bob.ID, parent.ID, 1, 50)
	if countTaskHistoryAction(t, parentHistory, "task.accepted") != 0 || countTaskHistoryAction(t, parentHistory, "subtask.created") != 2 {
		t.Fatalf("parent history should only link relations, not copy child acceptance: %+v", parentHistory)
	}
}

func TestPostgresSubtaskWorkflowProgressAndHistoryIsolation(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	aliceID := alice.ID
	parent, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Parent workflow", AssigneeID: &aliceID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.StartTask(ctx, alice.ID, parent.ID, TaskVersionInput{}); err != nil {
		t.Fatal(err)
	}
	charlieID := charlie.ID
	done := mustCreateSubtask(t, store, charlie.ID, parent.ID, CreateSubtaskInput{Title: "Finished child", AssigneeID: &charlieID})
	cancelled := mustCreateSubtask(t, store, bob.ID, parent.ID, CreateSubtaskInput{Title: "Cancelled child", AssigneeID: &aliceID})
	pending := mustCreateSubtask(t, store, charlie.ID, parent.ID, CreateSubtaskInput{Title: "Pending child"})
	if _, err = store.CreateSubtask(ctx, charlie.ID, done.ID, CreateSubtaskInput{Title: "Nested child"}); !errors.Is(err, ErrNestedSubtasksUnsupported) {
		t.Fatalf("nested subtask accepted: %v", err)
	}
	if _, err = store.CreateSubtask(ctx, dora.ID, parent.ID, CreateSubtaskInput{Title: "Outsider child"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider created a child: %v", err)
	}
	blank := "   "
	badPriority := "impossible"
	invalidAssignee := dora.ID
	if _, err = store.CreateSubtask(ctx, bob.ID, parent.ID, CreateSubtaskInput{Title: blank}); err == nil {
		t.Fatal("blank subtask title accepted")
	}
	if _, err = store.CreateSubtask(ctx, bob.ID, parent.ID, CreateSubtaskInput{Title: "Bad priority", Priority: &badPriority}); err == nil {
		t.Fatal("invalid subtask priority accepted")
	}
	if _, err = store.CreateSubtask(ctx, bob.ID, parent.ID, CreateSubtaskInput{Title: "Bad assignee", AssigneeID: &invalidAssignee}); err == nil {
		t.Fatal("non-member subtask assignee accepted")
	}

	view, err := store.GetTask(ctx, bob.ID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.SubtaskProgress.Total != 3 || view.SubtaskProgress.Pending != 3 || view.SubtaskProgress.Effective != 3 || view.SubtaskProgress.Remaining != 3 {
		t.Fatalf("initial parent progress: %+v", view.SubtaskProgress)
	}
	requirePercent(t, view.SubtaskProgress, 0)
	if view.CanCancel {
		t.Fatalf("parent can cancel with pending children: %+v", view)
	}
	if _, err = store.SubmitTask(ctx, alice.ID, parent.ID, TaskVersionInput{}); !errors.Is(err, ErrParentHasUnfinishedSubtasks) {
		t.Fatalf("submitted parent with pending children: %v", err)
	}
	if _, err = store.CancelTask(ctx, bob.ID, parent.ID, TaskCancelInput{}); !errors.Is(err, ErrParentHasUnfinishedSubtasks) {
		t.Fatalf("cancelled parent with pending children: %v", err)
	}
	parentHistory, _ := store.ListTaskHistory(ctx, bob.ID, parent.ID, 1, 50)
	if countTaskHistoryAction(t, parentHistory, "task.submitted") != 0 || countTaskHistoryAction(t, parentHistory, "task.cancelled") != 0 {
		t.Fatalf("blocked actions wrote parent history: %+v", parentHistory)
	}

	started, err := store.StartTask(ctx, charlie.ID, done.ID, TaskVersionInput{})
	if err != nil {
		t.Fatal(err)
	}
	submitted, err := store.SubmitTask(ctx, charlie.ID, done.ID, TaskVersionInput{Version: taskInt64Ptr(started.Version)})
	if err != nil {
		t.Fatal(err)
	}
	completed, err := store.AcceptTask(ctx, charlie.ID, done.ID, TaskAcceptInput{Version: taskInt64Ptr(submitted.Version)})
	if err != nil || completed.Status != taskStatusCompleted {
		t.Fatalf("complete child: %+v %v", completed, err)
	}
	if _, err = store.CancelTask(ctx, bob.ID, cancelled.ID, TaskCancelInput{}); err != nil {
		t.Fatal(err)
	}
	view, _ = store.GetTask(ctx, bob.ID, parent.ID)
	if view.Status != taskStatusInProgress || view.SubtaskProgress.Total != 3 || view.SubtaskProgress.Completed != 1 || view.SubtaskProgress.Cancelled != 1 || view.SubtaskProgress.Pending != 1 || view.SubtaskProgress.Effective != 2 || view.SubtaskProgress.Remaining != 1 {
		t.Fatalf("mixed child progress: %+v", view)
	}
	requirePercent(t, view.SubtaskProgress, 50)
	if _, err = store.SubmitTask(ctx, alice.ID, parent.ID, TaskVersionInput{}); !errors.Is(err, ErrParentHasUnfinishedSubtasks) {
		t.Fatalf("submitted parent with one pending child: %v", err)
	}
	if _, err = store.CancelTask(ctx, bob.ID, parent.ID, TaskCancelInput{}); !errors.Is(err, ErrParentHasUnfinishedSubtasks) {
		t.Fatalf("cancelled parent with one pending child: %v", err)
	}
	if _, err = store.CancelTask(ctx, charlie.ID, pending.ID, TaskCancelInput{}); err != nil {
		t.Fatal(err)
	}
	view, _ = store.GetTask(ctx, bob.ID, parent.ID)
	if view.SubtaskProgress.Total != 3 || view.SubtaskProgress.Completed != 1 || view.SubtaskProgress.Cancelled != 2 || view.SubtaskProgress.Effective != 1 || view.SubtaskProgress.Remaining != 0 {
		t.Fatalf("terminal child progress: %+v", view.SubtaskProgress)
	}
	requirePercent(t, view.SubtaskProgress, 100)
	submittedParent, err := store.SubmitTask(ctx, alice.ID, parent.ID, TaskVersionInput{})
	if err != nil || submittedParent.Status != taskStatusPendingAcceptance {
		t.Fatalf("submit parent after all children terminal: %+v %v", submittedParent, err)
	}
	for _, item := range []struct{ actorID, taskID string }{{charlie.ID, done.ID}, {bob.ID, cancelled.ID}} {
		if _, err = store.ReopenTask(ctx, item.actorID, item.taskID, TaskReopenInput{}); !errors.Is(err, ErrParentLocksSubtaskReopen) {
			t.Fatalf("reopened child %s while parent pending acceptance: %v", item.taskID, err)
		}
	}
	if _, err = store.CreateSubtask(ctx, bob.ID, parent.ID, CreateSubtaskInput{Title: "Too late"}); !errors.Is(err, ErrParentNotAcceptingSubtasks) {
		t.Fatalf("created child on pending-acceptance parent: %v", err)
	}
	if _, err = store.AcceptTask(ctx, bob.ID, parent.ID, TaskAcceptInput{}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReopenTask(ctx, charlie.ID, done.ID, TaskReopenInput{}); !errors.Is(err, ErrParentLocksSubtaskReopen) {
		t.Fatalf("reopened child under completed parent: %v", err)
	}
	if _, err = store.CreateSubtask(ctx, bob.ID, parent.ID, CreateSubtaskInput{Title: "Still too late"}); !errors.Is(err, ErrParentNotAcceptingSubtasks) {
		t.Fatalf("created child on completed parent: %v", err)
	}
	if _, err = store.ReopenTask(ctx, bob.ID, parent.ID, TaskReopenInput{}); err != nil {
		t.Fatal(err)
	}
	children, err := store.ListSubtasks(ctx, bob.ID, parent.ID)
	if err != nil || children.Items[0].Status != taskStatusCompleted || children.Items[1].Status != taskStatusCancelled || children.Items[2].Status != taskStatusCancelled {
		t.Fatalf("reopening parent changed child states: %+v %v", children, err)
	}
	reopenedDone, err := store.ReopenTask(ctx, charlie.ID, done.ID, TaskReopenInput{})
	if err != nil || reopenedDone.Status != taskStatusPending || reopenedDone.Assignee == nil || reopenedDone.Assignee.ID != charlie.ID {
		t.Fatalf("reopen child after parent reopened: %+v %v", reopenedDone, err)
	}
	reopenedCancelled, err := store.ReopenTask(ctx, bob.ID, cancelled.ID, TaskReopenInput{})
	if err != nil || reopenedCancelled.Status != taskStatusPending || reopenedCancelled.Assignee == nil || reopenedCancelled.Assignee.ID != alice.ID {
		t.Fatalf("reopen cancelled child after parent reopened: %+v %v", reopenedCancelled, err)
	}
	view, _ = store.GetTask(ctx, bob.ID, parent.ID)
	if view.Status != taskStatusPending || view.SubtaskProgress.Total != 3 || view.SubtaskProgress.Pending != 2 || view.SubtaskProgress.Completed != 0 || view.SubtaskProgress.Cancelled != 1 || view.SubtaskProgress.Effective != 2 || view.SubtaskProgress.Remaining != 2 {
		t.Fatalf("parent state or progress changed unexpectedly: %+v", view)
	}
	requirePercent(t, view.SubtaskProgress, 0)
	if _, err = store.CancelTask(ctx, bob.ID, parent.ID, TaskCancelInput{}); !errors.Is(err, ErrParentHasUnfinishedSubtasks) {
		t.Fatalf("cancelled parent after children reopened: %v", err)
	}

	noEffective := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "No effective children"})
	firstCancelled := mustCreateSubtask(t, store, charlie.ID, noEffective.ID, CreateSubtaskInput{Title: "Cancelled one"})
	secondCancelled := mustCreateSubtask(t, store, bob.ID, noEffective.ID, CreateSubtaskInput{Title: "Cancelled two"})
	if _, err = store.CancelTask(ctx, charlie.ID, firstCancelled.ID, TaskCancelInput{}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CancelTask(ctx, bob.ID, secondCancelled.ID, TaskCancelInput{}); err != nil {
		t.Fatal(err)
	}
	noEffectiveView, err := store.GetTask(ctx, bob.ID, noEffective.ID)
	if err != nil {
		t.Fatal(err)
	}
	if noEffectiveView.SubtaskProgress.Total != 2 || noEffectiveView.SubtaskProgress.Cancelled != 2 || noEffectiveView.SubtaskProgress.Effective != 0 || noEffectiveView.SubtaskProgress.Remaining != 0 || noEffectiveView.SubtaskProgress.Percent != nil {
		t.Fatalf("all-cancelled progress must have no percentage: %+v", noEffectiveView.SubtaskProgress)
	}
	if !noEffectiveView.CanCancel {
		t.Fatalf("parent of only cancelled children should be cancellable: %+v", noEffectiveView)
	}
	if _, err = store.CancelTask(ctx, bob.ID, noEffective.ID, TaskCancelInput{}); err != nil {
		t.Fatalf("cancel parent of only cancelled children: %v", err)
	}
	if _, err = store.CreateSubtask(ctx, bob.ID, noEffective.ID, CreateSubtaskInput{Title: "Under cancelled parent"}); !errors.Is(err, ErrParentNotAcceptingSubtasks) {
		t.Fatalf("created child under cancelled parent: %v", err)
	}
	if _, err = store.ReopenTask(ctx, bob.ID, noEffective.ID, TaskReopenInput{}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateSubtask(ctx, bob.ID, noEffective.ID, CreateSubtaskInput{Title: "Archived child"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("created child in archived project: %v", err)
	}
}

func TestPostgresSubtaskDatabaseConstraints(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	bob := users["bob"]
	projectA := taskTestProject(t, store, admin, users)
	projectB, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Other subtask project", AdminIDs: []string{bob.ID}})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.CreateTask(ctx, bob.ID, projectA.ID, CreateTaskInput{Title: "Top-level parent"})
	if err != nil {
		t.Fatal(err)
	}
	child := mustCreateSubtask(t, store, bob.ID, parent.ID, CreateSubtaskInput{Title: "One-level child"})
	other, err := store.CreateTask(ctx, bob.ID, projectA.ID, CreateTaskInput{Title: "Existing top-level task"})
	if err != nil {
		t.Fatal(err)
	}
	rawNumber := func(suffix string) string { return "FD-RAW-" + suffix }
	exec := func(query string, args ...any) error {
		_, err := store.db.ExecContext(ctx, query, args...)
		return err
	}
	if err = exec(`UPDATE tasks SET parent_task_id=$1::bigint WHERE id=$2::bigint`, parent.ID, other.ID); err == nil {
		t.Fatal("database accepted attaching an existing top-level task")
	}
	if err = exec(`UPDATE tasks SET parent_task_id=NULL WHERE id=$1::bigint`, child.ID); err == nil {
		t.Fatal("database accepted detaching a child")
	}
	if err = exec(`UPDATE tasks SET parent_task_id=$1::bigint WHERE id=$2::bigint`, other.ID, child.ID); err == nil {
		t.Fatal("database accepted moving a child to another parent")
	}
	if err = exec(`UPDATE tasks SET parent_task_id=id WHERE id=$1::bigint`, other.ID); err == nil {
		t.Fatal("database accepted task self-parenting")
	}
	if err = exec(`UPDATE tasks SET project_id=$1::bigint WHERE id=$2::bigint`, projectB.ID, parent.ID); err == nil {
		t.Fatal("database accepted moving a parent with children to another project")
	}
	if err = exec(`UPDATE tasks SET project_id=$1::bigint WHERE id=$2::bigint`, projectB.ID, child.ID); err == nil {
		t.Fatal("database accepted moving a child to another project")
	}
	insert := `INSERT INTO tasks(project_id,task_number,title,created_by,parent_task_id) VALUES($1::bigint,$2,$3,$4::bigint,$5::bigint)`
	if err = exec(insert, projectA.ID, rawNumber("NESTED"), "raw nested", bob.ID, child.ID); err == nil {
		t.Fatal("database accepted a second subtask level")
	}
	if err = exec(insert, projectB.ID, rawNumber("CROSS"), "raw cross-project", bob.ID, parent.ID); err == nil {
		t.Fatal("database accepted a cross-project child")
	}
	if err = exec(insert, projectA.ID, rawNumber("SELF"), "raw self", bob.ID, "0"); err == nil {
		t.Fatal("database accepted nonexistent parent")
	}
	var invalid int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM tasks WHERE task_number LIKE 'FD-RAW-%'`).Scan(&invalid); err != nil || invalid != 0 {
		t.Fatalf("invalid raw inserts persisted: count=%d err=%v", invalid, err)
	}
}

func TestSubtaskHTTPRoutesErrorsAndVisibility(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	h := NewHandler(store)
	aliceID := alice.ID
	parent, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "HTTP subtask parent", AssigneeID: &aliceID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.StartTask(ctx, alice.ID, parent.ID, TaskVersionInput{}); err != nil {
		t.Fatal(err)
	}
	w := call(h, "POST", "/api/v1/tasks/"+parent.ID+"/subtasks", `{"title":"  HTTP child  "}`, sessions["charlie"].Token)
	if w.Code != 201 {
		t.Fatalf("create subtask over HTTP: %d %s", w.Code, w.Body)
	}
	var child Task
	if err = json.Unmarshal(w.Body.Bytes(), &child); err != nil {
		t.Fatal(err)
	}
	if child.Title != "HTTP child" || child.ParentTask == nil || child.ParentTask.ID != parent.ID || child.Assignee != nil || child.CanCreateSubtask || !child.CanEdit {
		t.Fatalf("HTTP child payload: %s", w.Body)
	}
	raw := w.Body.String()
	if !strings.Contains(raw, `"parent_task":{"id":"`+parent.ID+`"`) || !strings.Contains(raw, `"subtask_progress":{"total":0`) || !strings.Contains(raw, `"can_create_subtask":false`) {
		t.Fatalf("HTTP child response missing parent/progress/capability contract: %s", raw)
	}
	w = call(h, "GET", "/api/v1/tasks/"+parent.ID+"/subtasks", ``, sessions["alice"].Token)
	if w.Code != 200 {
		t.Fatalf("list subtasks over HTTP: %d %s", w.Code, w.Body)
	}
	var page SubtaskPage
	if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != child.ID || page.Progress.Total != 1 || page.Progress.Percent == nil || *page.Progress.Percent != 0 {
		t.Fatalf("HTTP subtasks page: %+v %v", page, err)
	}
	for _, tc := range []struct {
		method, path, body, token string
		status                    int
		code                      string
	}{
		{"POST", "/api/v1/tasks/" + child.ID + "/subtasks", `{"title":"nested"}`, sessions["charlie"].Token, 409, "subtask_depth_exceeded"},
		{"POST", "/api/v1/tasks/" + parent.ID + "/submit", ``, sessions["alice"].Token, 409, "parent_has_unfinished_subtasks"},
		{"POST", "/api/v1/tasks/" + parent.ID + "/cancel", `{}`, sessions["bob"].Token, 409, "parent_has_unfinished_subtasks"},
		{"POST", "/api/v1/tasks/" + parent.ID + "/subtasks", `{"title":"outsider"}`, sessions["dora"].Token, 404, "not found"},
		{"GET", "/api/v1/tasks/" + parent.ID + "/subtasks", ``, sessions["dora"].Token, 404, ""},
		{"POST", "/api/v1/tasks/" + parent.ID + "/subtasks", `{"title":"   "}`, sessions["charlie"].Token, 422, "validation_failed"},
		{"POST", "/api/v1/tasks/" + parent.ID + "/subtasks", `{"title":"x","priority":"invalid"}`, sessions["charlie"].Token, 422, "validation_failed"},
		{"POST", "/api/v1/tasks/" + parent.ID + "/subtasks", `{"title":"x","assignee_id":"` + dora.ID + `"}`, sessions["charlie"].Token, 422, "validation_failed"},
		{"POST", "/api/v1/tasks/" + parent.ID + "/subtasks", `{"title":"x","unknown":true}`, sessions["charlie"].Token, 400, "invalid request"},
		{"POST", "/api/v1/tasks/not-a-number/subtasks", `{"title":"x"}`, sessions["charlie"].Token, 400, "invalid request"},
	} {
		w = call(h, tc.method, tc.path, tc.body, tc.token)
		if w.Code != tc.status || (tc.code != "" && !strings.Contains(w.Body.String(), `"`+tc.code+`"`)) {
			t.Fatalf("%s %s body=%s: got %d %s, want %d %s", tc.method, tc.path, tc.body, w.Code, w.Body, tc.status, tc.code)
		}
	}
	if _, err = store.CancelTask(ctx, charlie.ID, child.ID, TaskCancelInput{}); err != nil {
		t.Fatal(err)
	}
	if w = call(h, "POST", "/api/v1/tasks/"+parent.ID+"/submit", ``, sessions["alice"].Token); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"pending_acceptance"`) {
		t.Fatalf("submit parent after cancelling only child: %d %s", w.Code, w.Body)
	}
	w = call(h, "POST", "/api/v1/tasks/"+parent.ID+"/subtasks", `{"title":"too late"}`, sessions["bob"].Token)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"parent_not_accepting_subtasks"`) {
		t.Fatalf("create under pending-acceptance parent: %d %s", w.Code, w.Body)
	}
	w = call(h, "POST", "/api/v1/tasks/"+child.ID+"/reopen", `{}`, sessions["charlie"].Token)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"parent_locked_for_subtask_reopen"`) {
		t.Fatalf("reopen cancelled child under locked parent: %d %s", w.Code, w.Body)
	}
}

func TestPostgresSubtaskConcurrentMutationConstraints(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project := taskTestProject(t, store, admin, users)
	aliceID := alice.ID
	type outcome struct {
		kind string
		err  error
		id   string
	}
	race := func(first, second func() outcome) (outcome, outcome) {
		start := make(chan struct{})
		firstResult := make(chan outcome, 1)
		secondResult := make(chan outcome, 1)
		go func() { <-start; firstResult <- first() }()
		go func() { <-start; secondResult <- second() }()
		close(start)
		return <-firstResult, <-secondResult
	}
	parentState := func(parentID string) (status string, children int) {
		if err := store.db.QueryRowContext(ctx, `SELECT p.status,(SELECT count(*) FROM tasks child WHERE child.parent_task_id=p.id) FROM tasks p WHERE p.id=$1::bigint`, parentID).Scan(&status, &children); err != nil {
			t.Errorf("read raced parent %s: %v", parentID, err)
		}
		return
	}

	for i := 0; i < 10; i++ {
		parent := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Race create vs submit %d", i), AssigneeID: &aliceID})
		if _, err := store.StartTask(ctx, alice.ID, parent.ID, TaskVersionInput{}); err != nil {
			t.Fatal(err)
		}
		created, submitted := race(
			func() outcome {
				task, err := store.CreateSubtask(ctx, charlie.ID, parent.ID, CreateSubtaskInput{Title: fmt.Sprintf("Racing child %d", i)})
				return outcome{"create", err, task.ID}
			},
			func() outcome {
				_, err := store.SubmitTask(ctx, alice.ID, parent.ID, TaskVersionInput{})
				return outcome{"submit", err, ""}
			},
		)
		if created.err == nil && submitted.err == nil {
			t.Fatalf("iteration %d: child creation and parent submission both succeeded", i)
		}
		if created.err != nil && submitted.err != nil {
			t.Fatalf("iteration %d: both serialized operations failed: create=%v submit=%v", i, created.err, submitted.err)
		}
		status, children := parentState(parent.ID)
		if submitted.err == nil {
			if !errors.Is(created.err, ErrParentNotAcceptingSubtasks) || status != taskStatusPendingAcceptance || children != 0 {
				t.Fatalf("iteration %d: submit won but create=%v status=%s children=%d", i, created.err, status, children)
			}
		} else {
			if !errors.Is(submitted.err, ErrParentHasUnfinishedSubtasks) || status != taskStatusInProgress || children != 1 || created.id == "" {
				t.Fatalf("iteration %d: create won but submit=%v status=%s children=%d child=%s", i, submitted.err, status, children, created.id)
			}
		}
	}

	for i := 0; i < 10; i++ {
		parent := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Race create vs cancel %d", i), AssigneeID: &aliceID})
		created, cancelled := race(
			func() outcome {
				task, err := store.CreateSubtask(ctx, charlie.ID, parent.ID, CreateSubtaskInput{Title: fmt.Sprintf("Racing cancel child %d", i)})
				return outcome{"create", err, task.ID}
			},
			func() outcome {
				_, err := store.CancelTask(ctx, bob.ID, parent.ID, TaskCancelInput{})
				return outcome{"cancel", err, ""}
			},
		)
		if created.err == nil && cancelled.err == nil {
			t.Fatalf("iteration %d: child creation and parent cancellation both succeeded", i)
		}
		if created.err != nil && cancelled.err != nil {
			t.Fatalf("iteration %d: both cancellation race operations failed: create=%v cancel=%v", i, created.err, cancelled.err)
		}
		status, children := parentState(parent.ID)
		if cancelled.err == nil {
			if !errors.Is(created.err, ErrParentNotAcceptingSubtasks) || status != taskStatusCancelled || children != 0 {
				t.Fatalf("iteration %d: cancel won but create=%v status=%s children=%d", i, created.err, status, children)
			}
		} else {
			if !errors.Is(cancelled.err, ErrParentHasUnfinishedSubtasks) || status != taskStatusPending || children != 1 || created.id == "" {
				t.Fatalf("iteration %d: create won but cancel=%v status=%s children=%d child=%s", i, cancelled.err, status, children, created.id)
			}
		}
	}

	charlieID := charlie.ID
	for i := 0; i < 10; i++ {
		parent := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: fmt.Sprintf("Race reopen vs submit %d", i), AssigneeID: &aliceID})
		if _, err := store.StartTask(ctx, alice.ID, parent.ID, TaskVersionInput{}); err != nil {
			t.Fatal(err)
		}
		child := mustCreateSubtask(t, store, charlie.ID, parent.ID, CreateSubtaskInput{Title: fmt.Sprintf("Completed racing child %d", i), AssigneeID: &charlieID})
		if _, err := store.StartTask(ctx, charlie.ID, child.ID, TaskVersionInput{}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SubmitTask(ctx, charlie.ID, child.ID, TaskVersionInput{}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.AcceptTask(ctx, charlie.ID, child.ID, TaskAcceptInput{}); err != nil {
			t.Fatal(err)
		}
		reopened, submitted := race(
			func() outcome {
				task, err := store.ReopenTask(ctx, charlie.ID, child.ID, TaskReopenInput{})
				return outcome{"reopen", err, task.Status}
			},
			func() outcome {
				_, err := store.SubmitTask(ctx, alice.ID, parent.ID, TaskVersionInput{})
				return outcome{"submit", err, ""}
			},
		)
		if reopened.err == nil && submitted.err == nil {
			t.Fatalf("iteration %d: child reopen and parent submission both succeeded", i)
		}
		if reopened.err != nil && submitted.err != nil {
			t.Fatalf("iteration %d: both reopen/submit operations failed: reopen=%v submit=%v", i, reopened.err, submitted.err)
		}
		parentStatus, children := parentState(parent.ID)
		childView, err := store.GetTask(ctx, charlie.ID, child.ID)
		if err != nil {
			t.Fatal(err)
		}
		if submitted.err == nil {
			if !errors.Is(reopened.err, ErrParentLocksSubtaskReopen) || parentStatus != taskStatusPendingAcceptance || childView.Status != taskStatusCompleted || children != 1 {
				t.Fatalf("iteration %d: submit won but reopen=%v parent=%s child=%s children=%d", i, reopened.err, parentStatus, childView.Status, children)
			}
		} else {
			if !errors.Is(submitted.err, ErrParentHasUnfinishedSubtasks) || parentStatus != taskStatusInProgress || childView.Status != taskStatusPending || reopened.id != taskStatusPending || children != 1 {
				t.Fatalf("iteration %d: reopen won but submit=%v parent=%s child=%s reopened=%s children=%d", i, submitted.err, parentStatus, childView.Status, reopened.id, children)
			}
		}
	}
}
