package auth

import (
	"context"
	"testing"
	"time"
)

func TestPostgresSubtaskDashboardCountsIndependently(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	project := taskTestProject(t, store, admin, users)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	due := time.Now().Add(2 * time.Hour).UTC()
	parent := mustCreateTask(t, store, bob.ID, project.ID, CreateTaskInput{Title: "Dashboard parent", AssigneeID: &alice.ID, DueAt: &due})
	child := mustCreateSubtask(t, store, bob.ID, parent.ID, CreateSubtaskInput{Title: "Dashboard child", AssigneeID: &charlie.ID})

	for _, actor := range []string{alice.ID, charlie.ID} {
		dashboard, err := store.GetDashboard(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		if dashboard.Overview.Unfinished != 2 || dashboard.Overview.ByStatus.Pending != 2 || dashboard.Overview.MyTodo != 1 || dashboard.Overview.DueSoon != 2 {
			t.Fatalf("parent and child should count separately for %s: %+v", actor, dashboard.Overview)
		}
		dashboardTaskByID(t, dashboard.DueSoon, parent.ID)
		dashboardTaskByID(t, dashboard.DueSoon, child.ID)
	}

	if _, err := store.CancelTask(ctx, bob.ID, child.ID, TaskCancelInput{}); err != nil {
		t.Fatal(err)
	}
	dashboard, err := store.GetDashboard(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Overview.Unfinished != 1 || dashboard.Overview.ByStatus.Pending != 1 || dashboard.Overview.ByStatus.Cancelled != 1 || dashboard.Overview.DueSoon != 1 || dashboard.Overview.MyTodo != 1 {
		t.Fatalf("cancelling child should not change parent counts: %+v", dashboard.Overview)
	}
	dashboardTaskByID(t, dashboard.DueSoon, parent.ID)
}
