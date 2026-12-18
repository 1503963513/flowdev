package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func expectDisableValidation(t *testing.T, err error, field string) {
	t.Helper()
	var validation *ValidationErrors
	if !errors.As(err, &validation) || len(validation.Errors) == 0 {
		t.Fatalf("expected validation error for %s, got %v", field, err)
	}
	if field != "" && validation.Errors[0].Field != field {
		t.Fatalf("validation field = %q, want %q (%+v)", validation.Errors[0].Field, field, validation.Errors)
	}
}

func disableImpactByID(t *testing.T, impact DisableImpact, taskID string) DisableImpactTask {
	t.Helper()
	for _, task := range impact.Tasks {
		if task.ID == taskID {
			return task
		}
	}
	t.Fatalf("task %s missing from disable impact: %+v", taskID, impact.Tasks)
	return DisableImpactTask{}
}

func taskUserIDSet(users []TaskUser) map[string]bool {
	ids := make(map[string]bool, len(users))
	for _, user := range users {
		ids[user.ID] = true
	}
	return ids
}

func withAssignmentVersions(t *testing.T, store *Postgres, options DisableUserOptions) DisableUserOptions {
	t.Helper()
	for i := range options.Assignments {
		var version int64
		if err := store.db.QueryRow(`SELECT version FROM tasks WHERE id=$1::bigint`, options.Assignments[i].TaskID).Scan(&version); err != nil {
			version = 1
		}
		options.Assignments[i].Version = version
	}
	return options
}

func TestPostgresDisableImpactAndExplicitAssignments(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Apollo handoff", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID, dora.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	otherProject, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Beacon handoff", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bobID := bob.ID
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	pending := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "Pending handoff", AssigneeID: &bobID, DueAt: &past, Priority: taskPriorityHigh})
	inProgress := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "In progress handoff", AssigneeID: &bobID})
	if _, err = store.StartTask(ctx, bob.ID, inProgress.ID, TaskVersionInput{Version: taskInt64Ptr(inProgress.Version)}); err != nil {
		t.Fatal(err)
	}
	transferredProgress := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "In progress transfer", AssigneeID: &bobID})
	if _, err = store.StartTask(ctx, bob.ID, transferredProgress.ID, TaskVersionInput{Version: taskInt64Ptr(transferredProgress.Version)}); err != nil {
		t.Fatal(err)
	}
	review := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "Review handoff", AssigneeID: &bobID})
	startedReview, err := store.StartTask(ctx, bob.ID, review.ID, TaskVersionInput{Version: taskInt64Ptr(review.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitTask(ctx, bob.ID, review.ID, TaskVersionInput{Version: taskInt64Ptr(startedReview.Version)}); err != nil {
		t.Fatal(err)
	}
	completed := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "Completed handoff", AssigneeID: &bobID})
	completedStarted, err := store.StartTask(ctx, bob.ID, completed.ID, TaskVersionInput{Version: taskInt64Ptr(completed.Version)})
	if err != nil {
		t.Fatal(err)
	}
	completedSubmitted, err := store.SubmitTask(ctx, bob.ID, completed.ID, TaskVersionInput{Version: taskInt64Ptr(completedStarted.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcceptTask(ctx, alice.ID, completed.ID, TaskAcceptInput{Version: taskInt64Ptr(completedSubmitted.Version)}); err != nil {
		t.Fatal(err)
	}
	cancelled := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "Cancelled handoff", AssigneeID: &bobID})
	if _, err = store.CancelTask(ctx, alice.ID, cancelled.ID, TaskCancelInput{Version: taskInt64Ptr(cancelled.Version)}); err != nil {
		t.Fatal(err)
	}
	otherPending := mustCreateTask(t, store, alice.ID, otherProject.ID, CreateTaskInput{Title: "Other project handoff", AssigneeID: &bobID})
	if _, err = store.ArchiveProject(ctx, alice.ID, otherProject.ID); err != nil {
		t.Fatal(err)
	}

	impact, err := store.GetDisableImpact(ctx, admin.User.ID, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(impact.Tasks) != 5 {
		t.Fatalf("disable impact task count = %d, want 5: %+v", len(impact.Tasks), impact.Tasks)
	}
	impactPending := disableImpactByID(t, impact, pending.ID)
	if impactPending.Number != pending.Number || impactPending.ProjectName != project.Name || impactPending.Status != taskStatusPending || impactPending.Priority != taskPriorityHigh || !impactPending.Overdue || impactPending.DueAt == nil || !impactPending.DueAt.Equal(past) || impactPending.RequiresAssignee {
		t.Fatalf("pending impact mismatch: %+v", impactPending)
	}
	eligible := taskUserIDSet(impactPending.Candidates)
	if len(eligible) != 3 || !eligible[alice.ID] || !eligible[charlie.ID] || !eligible[dora.ID] || eligible[bob.ID] {
		t.Fatalf("pending eligible assignees mismatch: %+v", impactPending.Candidates)
	}
	impactReview := disableImpactByID(t, impact, review.ID)
	if impactReview.Status != taskStatusPendingAcceptance || !impactReview.RequiresAssignee || len(impactReview.Candidates) != 3 {
		t.Fatalf("pending-acceptance impact mismatch: %+v", impactReview)
	}
	impactOther := disableImpactByID(t, impact, otherPending.ID)
	if !impactOther.ProjectArchived || impactOther.ProjectID != otherProject.ID || len(impactOther.Candidates) != 2 || !taskUserIDSet(impactOther.Candidates)[charlie.ID] {
		t.Fatalf("other project impact mismatch: %+v", impactOther)
	}
	for _, task := range impact.Tasks {
		if task.ID == completed.ID || task.ID == cancelled.ID {
			t.Fatalf("finished task appeared in disable impact: %+v", task)
		}
	}

	charlieID, doraID, empty := charlie.ID, dora.ID, ""
	options := DisableUserOptions{Assignments: []DisableTaskAssignment{
		{TaskID: pending.ID, AssigneeID: charlieID},
		{TaskID: inProgress.ID, AssigneeID: empty},
		{TaskID: transferredProgress.ID, AssigneeID: charlieID},
		{TaskID: review.ID, AssigneeID: doraID},
		{TaskID: otherPending.ID, AssigneeID: charlieID},
	}}
	if _, err = store.SetUserActiveWithOptions(ctx, admin.User.ID, bob.ID, false, withAssignmentVersions(t, store, options)); err != nil {
		t.Fatalf("manual disable: %v", err)
	}
	if _, err = store.Me(ctx, sessions["bob"].Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled member session remained valid: %v", err)
	}
	updated, err := store.GetTask(ctx, alice.ID, pending.ID)
	if err != nil || updated.Status != taskStatusPending || updated.Assignee == nil || updated.Assignee.ID != charlie.ID {
		t.Fatalf("pending handoff result: %+v %v", updated, err)
	}
	updated, err = store.GetTask(ctx, alice.ID, inProgress.ID)
	if err != nil || updated.Status != taskStatusPending || updated.Assignee != nil {
		t.Fatalf("in-progress unassignment result: %+v %v", updated, err)
	}
	updated, err = store.GetTask(ctx, alice.ID, transferredProgress.ID)
	if err != nil || updated.Status != taskStatusInProgress || updated.Assignee == nil || updated.Assignee.ID != charlie.ID {
		t.Fatalf("in-progress transfer result: %+v %v", updated, err)
	}
	updated, err = store.GetTask(ctx, alice.ID, review.ID)
	if err != nil || updated.Status != taskStatusPendingAcceptance || updated.Assignee == nil || updated.Assignee.ID != dora.ID {
		t.Fatalf("review handoff result: %+v %v", updated, err)
	}
	updated, err = store.GetTask(ctx, alice.ID, otherPending.ID)
	if err != nil || updated.Status != taskStatusPending || updated.Assignee == nil || updated.Assignee.ID != charlie.ID {
		t.Fatalf("archived-project handoff result: %+v %v", updated, err)
	}
	updated, err = store.GetTask(ctx, alice.ID, completed.ID)
	if err != nil || updated.Status != taskStatusCompleted || updated.Assignee == nil || updated.Assignee.ID != bob.ID {
		t.Fatalf("completed task changed during manual disable: %+v %v", updated, err)
	}
	updated, err = store.GetTask(ctx, alice.ID, cancelled.ID)
	if err != nil || updated.Status != taskStatusCancelled || updated.Assignee == nil || updated.Assignee.ID != bob.ID {
		t.Fatalf("cancelled task changed during manual disable: %+v %v", updated, err)
	}

	history, err := store.ListTaskHistory(ctx, alice.ID, review.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	event := findTaskHistoryAction(t, history, "task.member_removed")
	var details map[string]any
	if err = json.Unmarshal(event.Details, &details); err != nil {
		t.Fatal(err)
	}
	if details["assignment_mode"] != "manual" || details["removed_display_name"] != bob.DisplayName || details["new_assignee_display_name"] != dora.DisplayName || details["from_status"] != taskStatusPendingAcceptance || details["to_status"] != taskStatusPendingAcceptance || details["reason"] != "account_disabled" {
		t.Fatalf("manual handoff history details: %s", event.Details)
	}
	if items := notificationsForTaskOfKind(allNotifications(t, store, dora.ID).Items, review.ID, "task.transferred"); len(items) != 1 {
		t.Fatalf("review successor transfer notifications = %d, want 1: %+v", len(items), items)
	}
	if items := notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, pending.ID, "task.transferred"); len(items) != 1 || !strings.Contains(items[0].Body, "\u5df2\u8d85\u671f") {
		t.Fatalf("pending successor transfer notifications = %d, want 1: %+v", len(items), items)
	}
	if items := notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, review.ID, "task.transferred"); len(items) != 1 {
		t.Fatalf("creator transfer-record notifications = %d, want 1: %+v", len(items), items)
	}
	if items := notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, inProgress.ID, "task.member_removed"); len(items) != 1 {
		t.Fatalf("administrator unassigned reminders = %d, want 1: %+v", len(items), items)
	}
}

func TestPostgresExplicitAssignmentsAreValidatedAtomically(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Atomic handoff", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	otherProject, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Atomic handoff other", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, dora.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bobID := bob.ID
	pending := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "Atomic pending", AssigneeID: &bobID})
	review := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "Atomic review", AssigneeID: &bobID})
	reviewStarted, err := store.StartTask(ctx, bob.ID, review.ID, TaskVersionInput{Version: taskInt64Ptr(review.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitTask(ctx, bob.ID, review.ID, TaskVersionInput{Version: taskInt64Ptr(reviewStarted.Version)}); err != nil {
		t.Fatal(err)
	}

	charlieID, doraID, empty := charlie.ID, dora.ID, ""
	invalidCases := []struct {
		name    string
		field   string
		options DisableUserOptions
	}{
		{
			name:    "missing unfinished task",
			field:   "assignments",
			options: DisableUserOptions{Assignments: []DisableTaskAssignment{{TaskID: pending.ID, AssigneeID: charlieID}}},
		},
		{
			name:  "pending acceptance left unassigned",
			field: "assignee_id",
			options: DisableUserOptions{Assignments: []DisableTaskAssignment{
				{TaskID: pending.ID, AssigneeID: charlieID}, {TaskID: review.ID, AssigneeID: empty},
			}},
		},
		{
			name:  "assignee belongs to another project",
			field: "assignee_id",
			options: DisableUserOptions{Assignments: []DisableTaskAssignment{
				{TaskID: pending.ID, AssigneeID: charlieID}, {TaskID: review.ID, AssigneeID: doraID},
			}},
		},
		{
			name:  "duplicate task choice",
			field: "assignments",
			options: DisableUserOptions{Assignments: []DisableTaskAssignment{
				{TaskID: pending.ID, AssigneeID: charlieID}, {TaskID: pending.ID, AssigneeID: alice.ID}, {TaskID: review.ID, AssigneeID: charlieID},
			}},
		},
		{
			name:  "unknown task choice",
			field: "assignments",
			options: DisableUserOptions{Assignments: []DisableTaskAssignment{
				{TaskID: pending.ID, AssigneeID: charlieID}, {TaskID: review.ID, AssigneeID: charlieID}, {TaskID: "999999", AssigneeID: charlieID},
			}},
		},
		{
			name:    "manual policy without list",
			field:   "assignments",
			options: DisableUserOptions{TaskPolicy: "manual"},
		},
	}
	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := store.SetUserActiveWithOptions(ctx, admin.User.ID, bob.ID, false, withAssignmentVersions(t, store, testCase.options))
			if testCase.name == "missing unfinished task" || testCase.name == "unknown task choice" || testCase.name == "assignee belongs to another project" {
				if !errors.Is(err, ErrTaskConflict) {
					t.Fatalf("expected conflict, got %v", err)
				}
			} else {
				expectDisableValidation(t, err, testCase.field)
			}
		})
	}

	// An unchanged task set with a stale version must also roll back completely.
	stale := withAssignmentVersions(t, store, DisableUserOptions{TaskPolicy: "manual", Assignments: []DisableTaskAssignment{
		{TaskID: pending.ID, AssigneeID: charlieID}, {TaskID: review.ID, AssigneeID: charlieID},
	}})
	stale.Assignments[0].Version++
	if _, err = store.SetUserActiveWithOptions(ctx, admin.User.ID, bob.ID, false, stale); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("expected stale version conflict: %v", err)
	}
	if _, err = store.Me(ctx, sessions["bob"].Token); err != nil {
		t.Fatalf("stale request invalidated session: %v", err)
	}

	// A task added after the preview makes the submitted list incomplete. Earlier
	// valid updates in the same transaction must roll back as well.
	late := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "Late task", AssigneeID: &bobID})
	validForOldPreview := DisableUserOptions{Assignments: []DisableTaskAssignment{
		{TaskID: pending.ID, AssigneeID: charlieID}, {TaskID: review.ID, AssigneeID: charlieID},
	}}
	_, err = store.SetUserActiveWithOptions(ctx, admin.User.ID, bob.ID, false, withAssignmentVersions(t, store, validForOldPreview))
	if !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("expected changed task list conflict: %v", err)
	}

	// Even when the first task is valid, a later invalid successor rolls back
	// the whole transaction.
	charlieTask := mustCreateTask(t, store, alice.ID, otherProject.ID, CreateTaskInput{Title: "Valid first", AssigneeID: &bobID})
	_ = charlieTask
	// Put the invalid review after pending in task-id order so pending is updated first.
	atomicOptions := DisableUserOptions{Assignments: []DisableTaskAssignment{
		{TaskID: pending.ID, AssigneeID: charlieID},
		{TaskID: review.ID, AssigneeID: doraID},
		{TaskID: late.ID, AssigneeID: charlieID},
		{TaskID: charlieTask.ID, AssigneeID: charlieID},
	}}
	_, err = store.SetUserActiveWithOptions(ctx, admin.User.ID, bob.ID, false, withAssignmentVersions(t, store, atomicOptions))
	if !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("expected invalid successor conflict: %v", err)
	}
	if _, err = store.Me(ctx, sessions["bob"].Token); err != nil {
		t.Fatalf("failed manual disable invalidated session: %v", err)
	}
	unchanged, err := store.GetTask(ctx, alice.ID, pending.ID)
	if err != nil || unchanged.Status != taskStatusPending || unchanged.Assignee == nil || unchanged.Assignee.ID != bob.ID || unchanged.Version != pending.Version {
		t.Fatalf("failed manual disable left a partial task update: %+v %v", unchanged, err)
	}

	// All tasks, including the one created after the first preview, can then be
	// processed in one explicit request.
	finalOptions := DisableUserOptions{Assignments: []DisableTaskAssignment{
		{TaskID: pending.ID, AssigneeID: charlieID},
		{TaskID: review.ID, AssigneeID: alice.ID},
		{TaskID: late.ID, AssigneeID: charlieID},
		{TaskID: charlieTask.ID, AssigneeID: empty},
	}}
	if _, err = store.SetUserActiveWithOptions(ctx, admin.User.ID, bob.ID, false, withAssignmentVersions(t, store, finalOptions)); err != nil {
		t.Fatalf("valid all-or-nothing disable: %v", err)
	}
	if _, err = store.Me(ctx, sessions["bob"].Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled account session remained valid: %v", err)
	}
	if updated, err := store.GetTask(ctx, alice.ID, review.ID); err != nil || updated.Status != taskStatusPendingAcceptance || updated.Assignee == nil || updated.Assignee.ID != alice.ID {
		t.Fatalf("final review handoff: %+v %v", updated, err)
	}
	if updated, err := store.GetTask(ctx, alice.ID, charlieTask.ID); err != nil || updated.Status != taskStatusPending || updated.Assignee != nil {
		t.Fatalf("final ordinary unassignment: %+v %v", updated, err)
	}
}

func TestDisableTaskAssignmentHTTPContract(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "HTTP handoff", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bobID := bob.ID
	task := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "HTTP handoff task", AssigneeID: &bobID})
	handler := NewHandler(store)

	if got := call(handler, "GET", "/api/v1/admin/users/"+bob.ID+"/disable-impact", "", sessions["alice"].Token); got.Code != http.StatusForbidden {
		t.Fatalf("non-admin disable impact: %d %s", got.Code, got.Body)
	}
	if got := call(handler, "GET", "/api/v1/admin/users/not-a-number/disable-impact", "", admin.Token); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid impact user id: %d %s", got.Code, got.Body)
	}
	response := call(handler, "GET", "/api/v1/admin/users/"+bob.ID+"/disable-impact", "", admin.Token)
	if response.Code != http.StatusOK {
		t.Fatalf("disable impact: %d %s", response.Code, response.Body)
	}
	var impact DisableImpact
	if err = json.Unmarshal(response.Body.Bytes(), &impact); err != nil || len(impact.Tasks) != 1 || impact.Tasks[0].ID != task.ID || len(impact.Tasks[0].Candidates) != 2 {
		t.Fatalf("disable impact response: %+v %v %s", impact, err, response.Body)
	}

	if got := call(handler, "POST", "/api/v1/admin/users/"+bob.ID+"/disable", `{"assignments":[],"unknown":true}`, admin.Token); got.Code != http.StatusBadRequest {
		t.Fatalf("unknown disable option accepted: %d %s", got.Code, got.Body)
	}
	if got := call(handler, "POST", "/api/v1/admin/users/"+bob.ID+"/disable", `{"assignments":[]}`, admin.Token); got.Code != http.StatusConflict {
		t.Fatalf("incomplete manual handoff list: %d %s", got.Code, got.Body)
	}
	body, err := json.Marshal(DisableUserOptions{Assignments: []DisableTaskAssignment{{TaskID: task.ID, Version: task.Version, AssigneeID: charlie.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	response = call(handler, "POST", "/api/v1/admin/users/"+bob.ID+"/disable", string(body), admin.Token)
	if response.Code != http.StatusOK {
		t.Fatalf("manual disable request: %d %s", response.Code, response.Body)
	}
	updated, err := store.GetTask(ctx, alice.ID, task.ID)
	if err != nil || updated.Status != taskStatusPending || updated.Assignee == nil || updated.Assignee.ID != charlie.ID {
		t.Fatalf("HTTP manual handoff result: %+v %v", updated, err)
	}
}
