package auth

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPostgresDeadlineReminderMergingRecoveryAndRescheduling(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project := taskTestProject(t, store, admin, users)

	// A newly assigned task inside 24 hours merges the near reminder into the
	// assignment message. The due milestone later is sent once.
	nearAssignedDue := time.Now().Add(90 * time.Minute).UTC()
	bobID := bob.ID
	nearAssigned := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "临近且已分派", AssigneeID: &bobID, DueAt: &nearAssignedDue})
	bobItems := allNotifications(t, store, bob.ID).Items
	assigned := notificationsForTaskOfKind(bobItems, nearAssigned.ID, "task.assigned")
	if len(assigned) != 1 || !strings.Contains(assigned[0].Body, "不足 24 小时") {
		t.Fatalf("merged assignment notification: %+v", assigned)
	}
	if got := len(notificationsForTaskOfKind(bobItems, nearAssigned.ID, "task.due_soon")); got != 0 {
		t.Fatalf("near assignment emitted %d separate lead reminders, want 0", got)
	}
	if count, err := store.ProcessDueReminders(ctx, time.Now().Add(time.Minute)); err != nil || count != 0 {
		t.Fatalf("lead already merged but scanner emitted count=%d err=%v", count, err)
	}
	if count, err := store.ProcessDueReminders(ctx, nearAssignedDue.Add(time.Minute)); err != nil || count != 1 {
		t.Fatalf("due milestone count=%d err=%v, want 1", count, err)
	}
	if count, err := store.ProcessDueReminders(ctx, nearAssignedDue.Add(2*time.Minute)); err != nil || count != 0 {
		t.Fatalf("duplicate due milestone count=%d err=%v", count, err)
	}
	bobItems = allNotifications(t, store, bob.ID).Items
	if got := len(notificationsForTaskOfKind(bobItems, nearAssigned.ID, "task.due")); got != 1 {
		t.Fatalf("due notifications=%d, want 1", got)
	}
	if got := len(notificationsForTaskOfKind(bobItems, nearAssigned.ID, "task.overdue")); got != 0 {
		t.Fatalf("due milestone emitted overdue kind=%d", got)
	}

	// Unassigned tasks notify active project administrators immediately when
	// the deadline is inside 24 hours, and assigning later does not resend the
	// already-triggered lead reminder.
	nearUnassignedDue := time.Now().Add(10 * time.Hour).UTC()
	unassigned := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "未分派临近", DueAt: &nearUnassignedDue})
	aliceItems := allNotifications(t, store, alice.ID).Items
	if got := len(notificationsForTaskOfKind(aliceItems, unassigned.ID, "task.due_soon")); got != 1 {
		t.Fatalf("unassigned immediate lead notifications=%d, want 1", got)
	}
	assignedLater, err := store.AssignTask(ctx, alice.ID, unassigned.ID, AssignTaskInput{AssigneeID: bob.ID, Version: taskInt64Ptr(unassigned.Version)})
	if err != nil {
		t.Fatal(err)
	}
	bobAssigned := notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, unassigned.ID, "task.assigned")
	if len(bobAssigned) != 1 || strings.Contains(bobAssigned[0].Body, "不足 24 小时") {
		t.Fatalf("assignment after earlier lead reminder: %+v", bobAssigned)
	}
	if count, err := store.ProcessDueReminders(ctx, nearUnassignedDue.Add(time.Second)); err != nil || count != 1 {
		t.Fatalf("due after reassignment count=%d err=%v", count, err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, unassigned.ID, "task.due")); got != 1 {
		t.Fatalf("new assignee due notifications=%d, want 1", got)
	}
	_ = assignedLater

	// If the service was down across both milestones, only the due reminder is
	// emitted when it recovers.
	recoveryDue := time.Now().Add(36 * time.Hour).UTC()
	recoveryTask := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "服务恢复补发", AssigneeID: &bobID, DueAt: &recoveryDue})
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, recoveryTask.ID, "task.due_soon")); got != 0 {
		t.Fatalf("future task emitted immediate lead notifications=%d", got)
	}
	if count, err := store.ProcessDueReminders(ctx, recoveryDue.Add(2*time.Hour)); err != nil || count != 1 {
		t.Fatalf("recovery count=%d err=%v, want 1", count, err)
	}
	recoveryItems := allNotifications(t, store, bob.ID).Items
	if got := len(notificationsForTaskOfKind(recoveryItems, recoveryTask.ID, "task.due")); got != 1 {
		t.Fatalf("recovery due notifications=%d, want 1", got)
	}
	if got := len(notificationsForTaskOfKind(recoveryItems, recoveryTask.ID, "task.due_soon")); got != 0 {
		t.Fatalf("recovery emitted lead reminder=%d", got)
	}
	if count, err := store.ProcessDueReminders(ctx, recoveryDue.Add(3*time.Hour)); err != nil || count != 0 {
		t.Fatalf("recovery duplicate count=%d err=%v", count, err)
	}

	// Changing the deadline resets reminder deduplication for the new value.
	firstDue := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Microsecond)
	reschedule := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "调整截止时间", AssigneeID: &bobID, DueAt: &firstDue})
	secondDue := time.Now().Add(30 * time.Hour).UTC().Truncate(time.Microsecond)
	edited, err := store.UpdateTask(ctx, alice.ID, reschedule.ID, UpdateTaskInput{Version: reschedule.Version, DueAt: OptionalTaskTime{Set: true, Value: &secondDue}})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, reschedule.ID, "task.due_changed")); got != 1 {
		t.Fatalf("due changed notifications=%d, want 1", got)
	}
	if count, err := store.ProcessDueReminders(ctx, secondDue.Add(-23*time.Hour)); err != nil || count != 1 {
		t.Fatalf("lead at new deadline count=%d err=%v, want 1", count, err)
	}
	if count, err := store.ProcessDueReminders(ctx, secondDue.Add(-22*time.Hour)); err != nil || count != 0 {
		t.Fatalf("duplicate lead at new deadline count=%d err=%v", count, err)
	}
	thirdDue := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Microsecond)
	editedByAssignee, err := store.UpdateTask(ctx, bob.ID, reschedule.ID, UpdateTaskInput{Version: edited.Version, DueAt: OptionalTaskTime{Set: true, Value: &thirdDue}})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, alice.ID).Items, reschedule.ID, "task.due_changed")); got != 1 {
		t.Fatalf("creator due changed notifications after assignee edit=%d, want 1", got)
	}
	if count, err := store.ProcessDueReminders(ctx, thirdDue.Add(-23*time.Hour)); err != nil || count != 1 {
		t.Fatalf("lead after second reschedule count=%d err=%v, want 1", count, err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, reschedule.ID, "task.due_soon")); got != 2 {
		t.Fatalf("lead notifications after two deadlines=%d, want 2", got)
	}

	pastDue := time.Now().Add(-2 * time.Hour).UTC()
	if _, err = store.UpdateTask(ctx, alice.ID, reschedule.ID, UpdateTaskInput{Version: editedByAssignee.Version, DueAt: OptionalTaskTime{Set: true, Value: &pastDue}}); err != nil {
		t.Fatal(err)
	}
	afterPast := allNotifications(t, store, bob.ID).Items
	if got := len(notificationsForTaskOfKind(afterPast, reschedule.ID, "task.due_changed")); got != 2 {
		t.Fatalf("due_changed after setting past=%d, want 2 total", got)
	}
	if got := len(notificationsForTaskOfKind(afterPast, reschedule.ID, "task.overdue")); got != 1 {
		t.Fatalf("immediate overdue notifications=%d, want 1", got)
	}
	if count, err := store.ProcessDueReminders(ctx, pastDue.Add(time.Hour)); err != nil || count != 0 {
		t.Fatalf("scanner repeated immediate overdue count=%d err=%v", count, err)
	}

	// Creating an assigned task with a past deadline marks the assignment body
	// as overdue and sends the immediate overdue reminder once.
	overdue := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "创建即超期", AssigneeID: &bobID, DueAt: &pastDue})
	overdueItems := allNotifications(t, store, bob.ID).Items
	overdueAssigned := notificationsForTaskOfKind(overdueItems, overdue.ID, "task.assigned")
	if len(overdueAssigned) != 1 || !strings.Contains(overdueAssigned[0].Body, "已超期") {
		t.Fatalf("overdue assignment message: %+v", overdueAssigned)
	}
	if got := len(notificationsForTaskOfKind(overdueItems, overdue.ID, "task.overdue")); got != 1 {
		t.Fatalf("overdue immediate notifications=%d, want 1", got)
	}
	if count, err := store.ProcessDueReminders(ctx, pastDue.Add(3*time.Hour)); err != nil || count != 0 {
		t.Fatalf("overdue task was reminded again count=%d err=%v", count, err)
	}

	// Transfer preserves already-triggered reminder phases and routes the later
	// due reminder to the new assignee.
	transferNearDue := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Microsecond)
	transferNear := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "转派保留提醒阶段", AssigneeID: &bobID, DueAt: &transferNearDue})
	if _, err = store.TransferTask(ctx, bob.ID, transferNear.ID, TransferTaskInput{AssigneeID: charlie.ID, Version: taskInt64Ptr(transferNear.Version)}); err != nil {
		t.Fatal(err)
	}
	charlieTransfer := notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, transferNear.ID, "task.transferred")
	if len(charlieTransfer) != 1 || strings.Contains(charlieTransfer[0].Body, "不足 24 小时") {
		t.Fatalf("transfer after lead milestone: %+v", charlieTransfer)
	}
	if count, err := store.ProcessDueReminders(ctx, transferNearDue.Add(time.Minute)); err != nil || count != 1 {
		t.Fatalf("transferred task due count=%d err=%v, want 1", count, err)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, transferNear.ID, "task.due")); got != 1 {
		t.Fatalf("new assignee due notifications=%d, want 1", got)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, bob.ID).Items, transferNear.ID, "task.due")); got != 0 {
		t.Fatalf("previous assignee still received due notifications=%d", got)
	}

	overdueTransfer := mustCreateTask(t, store, alice.ID, project.ID, CreateTaskInput{Title: "转派已超期", AssigneeID: &bobID, DueAt: &pastDue})
	if _, err = store.TransferTask(ctx, bob.ID, overdueTransfer.ID, TransferTaskInput{AssigneeID: charlie.ID, Version: taskInt64Ptr(overdueTransfer.Version)}); err != nil {
		t.Fatal(err)
	}
	charlieOverdueTransfer := notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, overdueTransfer.ID, "task.transferred")
	if len(charlieOverdueTransfer) != 1 || !strings.Contains(charlieOverdueTransfer[0].Body, "已超期") {
		t.Fatalf("overdue transfer message: %+v", charlieOverdueTransfer)
	}
	if got := len(notificationsForTaskOfKind(allNotifications(t, store, charlie.ID).Items, overdueTransfer.ID, "task.overdue")); got != 0 {
		t.Fatalf("overdue transfer sent a duplicate overdue reminder=%d", got)
	}
	if count, err := store.ProcessDueReminders(ctx, pastDue.Add(4*time.Hour)); err != nil || count != 0 {
		t.Fatalf("overdue transfer reminder count=%d err=%v", count, err)
	}
}
