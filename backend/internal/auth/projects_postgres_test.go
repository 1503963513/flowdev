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

func setupProjectFixture(t *testing.T) (*Postgres, Session, map[string]User, map[string]Session) {
	t.Helper()
	store := openAccountTestStore(t)
	ctx := context.Background()
	bootstrap, err := store.Login(ctx, "admin", "initial admin password", false)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := store.ChangePassword(ctx, bootstrap.Token, "initial admin password", "admin secure password")
	if err != nil {
		t.Fatal(err)
	}
	inputs := []CreateAccountInput{
		{Username: "alice", DisplayName: "Alice Chen"},
		{Username: "bob", DisplayName: "Bob Li"},
		{Username: "charlie", DisplayName: "Charlie Wang"},
		{Username: "dora", DisplayName: "Dora Zhao"},
	}
	created, err := store.CreateUsers(ctx, admin.User.ID, inputs)
	if err != nil {
		t.Fatal(err)
	}
	users := make(map[string]User, len(created))
	sessions := make(map[string]Session, len(created))
	for _, credential := range created {
		username := credential.User.Username
		first, loginErr := store.Login(ctx, username, credential.TemporaryPassword, false)
		if loginErr != nil {
			t.Fatal(loginErr)
		}
		session, changeErr := store.ChangePassword(ctx, first.Token, credential.TemporaryPassword, username+" secure password")
		if changeErr != nil {
			t.Fatal(changeErr)
		}
		users[username] = session.User
		sessions[username] = session
	}
	return store, admin, users, sessions
}

func TestPostgresProjectArchiveReadOnlyAndRestore(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Archive test", AdminIDs: []string{users["alice"].ID}, MemberIDs: []string{users["bob"].ID}, Repositories: []ProjectRepositoryInput{{Name: "repo", URL: "https://example.com/repo"}}})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := store.GetProject(ctx, admin.User.ID, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	repoID := detail.Repositories[0].ID
	if _, err = store.ArchiveProject(ctx, users["bob"].ID, project.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member archived: %v", err)
	}
	archived, err := store.ArchiveProject(ctx, users["alice"].ID, project.ID)
	if err != nil || !archived.Archived {
		t.Fatalf("archive: %+v %v", archived, err)
	}
	name := "Changed"
	if _, err = store.UpdateProject(ctx, admin.User.ID, project.ID, UpdateProjectInput{Name: &name}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("update archived project: %v", err)
	}
	if _, err = store.CreateProjectRepository(ctx, admin.User.ID, project.ID, ProjectRepositoryInput{Name: "new", URL: "https://example.com/new"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("create archived repository: %v", err)
	}
	if _, err = store.UpdateProjectRepository(ctx, admin.User.ID, project.ID, repoID, UpdateRepositoryInput{Name: &name}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("update archived repository: %v", err)
	}
	if err = store.DeleteProjectRepository(ctx, admin.User.ID, project.ID, repoID); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("delete archived repository: %v", err)
	}
	if err = store.RemoveProjectMember(ctx, admin.User.ID, project.ID, users["bob"].ID); err != nil {
		t.Fatalf("remove member on archived project: %v", err)
	}
	if _, err = store.RestoreProject(ctx, admin.User.ID, project.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err = store.UpdateProject(ctx, admin.User.ID, project.ID, UpdateProjectInput{Name: &name}); err != nil {
		t.Fatalf("update restored project: %v", err)
	}
}

func TestPostgresRemovingMemberReassignsUnfinishedTasks(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Member removal tasks", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bobID := bob.ID
	pending, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Pending owner", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	inProgress, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "In progress owner", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.StartTask(ctx, bob.ID, inProgress.ID, TaskVersionInput{Version: taskInt64Ptr(inProgress.Version)}); err != nil {
		t.Fatal(err)
	}
	pendingAcceptance, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Review owner", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	started, err := store.StartTask(ctx, bob.ID, pendingAcceptance.ID, TaskVersionInput{Version: taskInt64Ptr(pendingAcceptance.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitTask(ctx, bob.ID, pendingAcceptance.ID, TaskVersionInput{Version: taskInt64Ptr(started.Version)}); err != nil {
		t.Fatal(err)
	}
	completed, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Completed owner", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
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
	cancelled, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Cancelled owner", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.CancelTask(ctx, alice.ID, cancelled.ID, TaskCancelInput{Version: taskInt64Ptr(cancelled.Version)}); err != nil {
		t.Fatal(err)
	}

	otherProject, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Other project", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	otherTask, err := store.CreateTask(ctx, alice.ID, otherProject.ID, CreateTaskInput{Title: "Other project owner", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}

	if err = store.RemoveProjectMember(ctx, alice.ID, project.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	check, err := store.GetTask(ctx, alice.ID, pending.ID)
	if err != nil || check.Status != taskStatusPending || check.Assignee != nil {
		t.Fatalf("pending task was not unassigned: %+v %v", check, err)
	}
	check, err = store.GetTask(ctx, alice.ID, inProgress.ID)
	if err != nil || check.Status != taskStatusPending || check.Assignee != nil {
		t.Fatalf("in-progress task was not reset: %+v %v", check, err)
	}
	check, err = store.GetTask(ctx, alice.ID, pendingAcceptance.ID)
	if err != nil || check.Status != taskStatusPendingAcceptance || check.Assignee == nil || check.Assignee.ID != alice.ID {
		t.Fatalf("pending-acceptance task was not transferred: %+v %v", check, err)
	}
	check, err = store.GetTask(ctx, alice.ID, completed.ID)
	if err != nil || check.Status != taskStatusCompleted || check.Assignee == nil || check.Assignee.ID != bob.ID {
		t.Fatalf("completed task changed unexpectedly: %+v %v", check, err)
	}
	check, err = store.GetTask(ctx, alice.ID, cancelled.ID)
	if err != nil || check.Status != taskStatusCancelled || check.Assignee == nil || check.Assignee.ID != bob.ID {
		t.Fatalf("cancelled task changed unexpectedly: %+v %v", check, err)
	}
	check, err = store.GetTask(ctx, alice.ID, otherTask.ID)
	if err != nil || check.Assignee == nil || check.Assignee.ID != bob.ID {
		t.Fatalf("task in another project changed unexpectedly: %+v %v", check, err)
	}

	history, err := store.ListTaskHistory(ctx, alice.ID, pendingAcceptance.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	removed := findTaskHistoryAction(t, history, "task.member_removed")
	var details map[string]any
	if err = json.Unmarshal(removed.Details, &details); err != nil {
		t.Fatal(err)
	}
	if details["removed_user_id"] != bob.ID || details["from_status"] != taskStatusPendingAcceptance || details["to_status"] != taskStatusPendingAcceptance || details["new_assignee_id"] != alice.ID || details["reason"] != "project_member_removed" {
		t.Fatalf("member removal history details: %s", removed.Details)
	}
}

func TestPostgresProjectLifecycleAndAccess(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]

	if _, err := store.CreateProject(ctx, alice.ID, CreateProjectInput{Name: "Forbidden", AdminIDs: []string{alice.ID}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member created a project: %v", err)
	}
	if _, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Missing admin"}); err == nil {
		t.Fatal("project without a project administrator was accepted")
	} else {
		var validation *ValidationErrors
		if !errors.As(err, &validation) || len(validation.Errors) == 0 {
			t.Fatalf("expected validation error, got %v", err)
		}
	}

	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "  Apollo  ", Description: "  Internal delivery platform  ",
		AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, alice.ID},
		Repositories: []ProjectRepositoryInput{{Name: "web", URL: "https://git.example.com/team/web.git"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if project.Name != "Apollo" || project.Description != "Internal delivery platform" || project.MemberCount != 2 || project.RepositoryCount != 1 || project.IsProjectAdmin || !project.CanManage {
		t.Fatalf("unexpected created project: %+v", project)
	}
	if _, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "apollo", AdminIDs: []string{bob.ID}}); err == nil {
		t.Fatal("case-insensitive duplicate project name accepted")
	} else {
		var conflict *ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("expected conflict, got %v", err)
		}
	}

	all, err := store.ListProjects(ctx, admin.User.ID, ProjectFilter{})
	if err != nil || all.Total != 1 || len(all.Items) != 1 || !all.Items[0].CanManage || all.Items[0].IsProjectAdmin {
		t.Fatalf("system administrator project list: %+v %v", all, err)
	}
	aliceList, err := store.ListProjects(ctx, alice.ID, ProjectFilter{Query: "delivery"})
	if err != nil || aliceList.Total != 1 || !aliceList.Items[0].IsProjectAdmin || !aliceList.Items[0].CanManage {
		t.Fatalf("project administrator list: %+v %v", aliceList, err)
	}
	bobList, err := store.ListProjects(ctx, bob.ID, ProjectFilter{})
	if err != nil || bobList.Total != 1 || bobList.Items[0].IsProjectAdmin || bobList.Items[0].CanManage {
		t.Fatalf("member project list: %+v %v", bobList, err)
	}
	outsiderList, err := store.ListProjects(ctx, charlie.ID, ProjectFilter{})
	if err != nil || outsiderList.Total != 0 || len(outsiderList.Items) != 0 {
		t.Fatalf("non-member project list leaked project: %+v %v", outsiderList, err)
	}

	detail, err := store.GetProject(ctx, bob.ID, project.ID)
	if err != nil || len(detail.Members) != 2 || len(detail.Repositories) != 1 || detail.Repositories[0].Name != "web" || detail.Project.IsProjectAdmin {
		t.Fatalf("member project detail: %+v %v", detail, err)
	}
	if _, err = store.GetProject(ctx, charlie.ID, project.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member could inspect project: %v", err)
	}
	if _, err = store.GetProject(ctx, admin.User.ID, project.ID); err != nil {
		t.Fatalf("system administrator cannot inspect project: %v", err)
	}

	if _, err = store.UpdateProject(ctx, bob.ID, project.ID, UpdateProjectInput{Description: stringPointer("not allowed")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member edited project: %v", err)
	}
	if _, err = store.UpdateProject(ctx, charlie.ID, project.ID, UpdateProjectInput{Description: stringPointer("not allowed")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member edit leaked project: %v", err)
	}
	updated, err := store.UpdateProject(ctx, alice.ID, project.ID, UpdateProjectInput{Name: stringPointer("Apollo Web"), Description: stringPointer("Updated delivery platform")})
	if err != nil || updated.Name != "Apollo Web" || updated.Description != "Updated delivery platform" {
		t.Fatalf("project update: %+v %v", updated, err)
	}

	if _, err = store.CreateProjectRepository(ctx, bob.ID, project.ID, ProjectRepositoryInput{Name: "api", URL: "https://git.example.com/team/api.git"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member created repository: %v", err)
	}
	if _, err = store.CreateProjectRepository(ctx, alice.ID, project.ID, ProjectRepositoryInput{Name: "bad", URL: "javascript:alert(1)"}); err == nil {
		t.Fatal("unsafe repository URL accepted")
	}
	repo, err := store.CreateProjectRepository(ctx, alice.ID, project.ID, ProjectRepositoryInput{Name: "API", URL: "https://git.example.com/team/api.git"})
	if err != nil || repo.Name != "API" {
		t.Fatalf("create repository: %+v %v", repo, err)
	}
	if _, err = store.CreateProjectRepository(ctx, alice.ID, project.ID, ProjectRepositoryInput{Name: "api", URL: "https://git.example.com/other.git"}); err == nil {
		t.Fatal("duplicate repository name accepted")
	} else {
		var conflict *ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("expected repository conflict, got %v", err)
		}
	}
	repo, err = store.UpdateProjectRepository(ctx, alice.ID, project.ID, repo.ID, UpdateRepositoryInput{Name: stringPointer("api-v2"), URL: stringPointer("https://git.example.com/team/api-v2.git")})
	if err != nil || repo.Name != "api-v2" || repo.URL != "https://git.example.com/team/api-v2.git" {
		t.Fatalf("update repository: %+v %v", repo, err)
	}
	if _, err = store.UpdateProjectRepository(ctx, bob.ID, project.ID, repo.ID, UpdateRepositoryInput{Name: stringPointer("hack")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member edited repository: %v", err)
	}
	if err = store.DeleteProjectRepository(ctx, bob.ID, project.ID, repo.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member deleted repository: %v", err)
	}
	if err = store.DeleteProjectRepository(ctx, alice.ID, project.ID, repo.ID); err != nil {
		t.Fatalf("delete repository: %v", err)
	}
	if _, err = store.AddProjectMember(ctx, bob.ID, project.ID, AddProjectMemberInput{UserID: charlie.ID, ProjectRole: projectRoleMember}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member added member: %v", err)
	}
	added, err := store.AddProjectMember(ctx, alice.ID, project.ID, AddProjectMemberInput{UserID: charlie.ID, ProjectRole: projectRoleMember})
	if err != nil || added.UserID != charlie.ID || added.ProjectRole != projectRoleMember || !added.Active {
		t.Fatalf("add member: %+v %v", added, err)
	}
	if _, err = store.AddProjectMember(ctx, alice.ID, project.ID, AddProjectMemberInput{UserID: charlie.ID}); err == nil {
		t.Fatal("duplicate membership accepted")
	} else {
		var conflict *ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("expected membership conflict, got %v", err)
		}
	}
	if detail, err = store.GetProject(ctx, charlie.ID, project.ID); err != nil || detail.Project.MemberCount != 3 {
		t.Fatalf("new member cannot view project: %+v %v", detail, err)
	}

	if _, err = store.UpdateProjectMember(ctx, alice.ID, project.ID, alice.ID, UpdateProjectMemberInput{ProjectRole: projectRoleMember}); !errors.Is(err, ErrLastProjectAdmin) {
		t.Fatalf("last project administrator demoted self: %v", err)
	}
	if err = store.RemoveProjectMember(ctx, alice.ID, project.ID, alice.ID); !errors.Is(err, ErrLastProjectAdmin) {
		t.Fatalf("last project administrator removed self: %v", err)
	}
	if _, err = store.SetUserActive(ctx, admin.User.ID, alice.ID, false); !errors.Is(err, ErrLastProjectAdmin) {
		t.Fatalf("last project administrator account was disabled: %v", err)
	}
	if _, err = store.UpdateProjectMember(ctx, alice.ID, project.ID, bob.ID, UpdateProjectMemberInput{ProjectRole: projectRoleAdmin}); err != nil {
		t.Fatalf("promote bob: %v", err)
	}
	if _, err = store.UpdateProjectMember(ctx, bob.ID, project.ID, alice.ID, UpdateProjectMemberInput{ProjectRole: projectRoleMember}); err != nil {
		t.Fatalf("demote alice with replacement: %v", err)
	}
	if _, err = store.SetUserActive(ctx, admin.User.ID, bob.ID, false); !errors.Is(err, ErrLastProjectAdmin) {
		t.Fatalf("sole project administrator bob was disabled: %v", err)
	}
	if _, err = store.UpdateProjectMember(ctx, bob.ID, project.ID, alice.ID, UpdateProjectMemberInput{ProjectRole: projectRoleAdmin}); err != nil {
		t.Fatalf("restore alice as project administrator: %v", err)
	}
	if _, err = store.SetUserActive(ctx, admin.User.ID, bob.ID, false); err != nil {
		t.Fatalf("disable bob with another active administrator: %v", err)
	}
	if _, err = store.Me(ctx, sessions["bob"].Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled project administrator session remained valid: %v", err)
	}
	detail, err = store.GetProject(ctx, alice.ID, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundBob := false
	for _, member := range detail.Members {
		if member.UserID == bob.ID {
			foundBob = true
			if member.AccountActive || member.Active || member.ProjectRole != projectRoleAdmin {
				t.Fatalf("disabled membership was not preserved: %+v", member)
			}
		}
	}
	if !foundBob {
		t.Fatal("disabled project administrator disappeared from member list")
	}
	if _, err = store.GetProject(ctx, bob.ID, project.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("disabled project administrator retained project access: %v", err)
	}
	if _, err = store.AddProjectMember(ctx, alice.ID, project.ID, AddProjectMemberInput{UserID: bob.ID}); err == nil {
		t.Fatal("disabled existing member was re-added")
	}
	if _, err = store.SetUserActive(ctx, admin.User.ID, bob.ID, true); err != nil {
		t.Fatalf("re-enable bob: %v", err)
	}
	restored, err := store.Login(ctx, "bob", "bob secure password", false)
	if err != nil {
		t.Fatalf("re-enabled bob cannot log in: %v", err)
	}

	detail, err = store.GetProject(ctx, restored.User.ID, project.ID)
	if err != nil || !detail.Project.IsProjectAdmin || !detail.Project.CanManage {
		t.Fatalf("re-enabled project administrator lost role: %+v %v", detail, err)
	}
	for _, member := range detail.Members {
		if member.UserID == bob.ID && (!member.Active || member.ProjectRole != projectRoleAdmin) {
			t.Fatalf("re-enabled membership was not restored: %+v", member)
		}
	}
	if _, err = store.UpdateProject(ctx, restored.User.ID, project.ID, UpdateProjectInput{Description: stringPointer("Restored administrator edit")}); err != nil {
		t.Fatalf("restored project administrator cannot manage project: %v", err)
	}
	if err = store.RemoveProjectMember(ctx, bob.ID, project.ID, alice.ID); err != nil {
		t.Fatalf("remove member alice: %v", err)
	}
	if _, err = store.GetProject(ctx, alice.ID, project.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member retained project access: %v", err)
	}
	aliceAfter, err := store.ListProjects(ctx, alice.ID, ProjectFilter{})
	if err != nil || aliceAfter.Total != 0 {
		t.Fatalf("removed member retained project list entry: %+v %v", aliceAfter, err)
	}
	if _, err = store.Me(ctx, sessions["alice"].Token); err != nil {
		t.Fatalf("removing project membership should not log user out globally: %v", err)
	}
	if _, err = store.SetUserActive(ctx, admin.User.ID, charlie.ID, false); err != nil {
		t.Fatalf("disable ordinary member: %v", err)
	}
	activity, err := store.ListProjectActivity(ctx, bob.ID, project.ID, 1, 200)
	if err != nil || activity.Total < 10 || len(activity.Items) == 0 {
		t.Fatalf("project activity: %+v %v", activity, err)
	}
	actions := make(map[string]bool)
	for _, entry := range activity.Items {
		actions[entry.Action] = true
		if entry.ActorName == "" || entry.ActorUsername == "" || len(entry.Details) == 0 {
			t.Fatalf("incomplete activity entry: %+v", entry)
		}
	}
	for _, expected := range []string{"project.created", "project.updated", "project.repository_added", "project.repository_updated", "project.repository_removed", "project.member_added", "project.member_role_changed", "project.member_removed"} {
		if !actions[expected] {
			t.Fatalf("missing activity %s: %+v", expected, actions)
		}
	}
	if _, err = store.ListProjectActivity(ctx, charlie.ID, project.ID, 1, 50); !errors.Is(err, ErrForbidden) {
		t.Fatalf("disabled member read project activity: %v", err)
	}
}

func stringPointer(value string) *string { return &value }
func TestProjectHTTPRoutesAndErrors(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	h := NewHandler(store)
	alice, bob, charlie := users["alice"], users["bob"], users["charlie"]
	if w := call(h, "GET", "/api/v1/projects", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous list: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/v1/projects", `{"name":"Denied","admin_ids":["`+alice.ID+`"]}`, sessions["alice"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("member create: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/v1/projects", `{"name":"Missing admins"}`, admin.Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing admin validation: %d %s", w.Code, w.Body)
	}
	body := `{"name":"Portal","description":"Team portal","admin_ids":["` + alice.ID + `"],"member_ids":["` + bob.ID + `"]}`
	w := call(h, "POST", "/api/v1/projects", body, admin.Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", w.Code, w.Body)
	}
	var project Project
	if err := json.Unmarshal(w.Body.Bytes(), &project); err != nil || project.ID == "" || project.Name != "Portal" || project.MemberCount != 2 {
		t.Fatalf("create response: %+v %v", project, err)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID, "", sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"members"`) || !strings.Contains(w.Body.String(), `"repositories":[]`) {
		t.Fatalf("member detail: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID, "", sessions["charlie"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("non-member detail: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/not-a-number", "", admin.Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid project id: %d %s", w.Code, w.Body)
	}
	if w = call(h, "PATCH", "/api/v1/projects/"+project.ID, `{"name":"Portal 2"}`, sessions["bob"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("member update: %d %s", w.Code, w.Body)
	}
	if w = call(h, "PATCH", "/api/v1/projects/"+project.ID, `{"description":"Updated"}`, sessions["alice"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"description":"Updated"`) {
		t.Fatalf("manager update: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/repositories", `{"name":"bad","url":"javascript:alert(1)"}`, sessions["alice"].Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid repository URL: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/repositories", `{"name":"repo","url":"https://git.example.com/repo.git"}`, sessions["bob"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("member add repository: %d %s", w.Code, w.Body)
	}
	w = call(h, "POST", "/api/v1/projects/"+project.ID+"/repositories", `{"name":"repo","url":"https://git.example.com/repo.git"}`, sessions["alice"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("manager add repository: %d %s", w.Code, w.Body)
	}
	var repository ProjectRepository
	if err := json.Unmarshal(w.Body.Bytes(), &repository); err != nil || repository.ID == "" {
		t.Fatalf("repository response: %+v %v", repository, err)
	}
	if w = call(h, "PUT", "/api/v1/projects/"+project.ID+"/repositories/"+repository.ID, `{"name":"repo2","url":"https://git.example.com/repo2.git"}`, sessions["alice"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"repo2"`) {
		t.Fatalf("manager update repository: %d %s", w.Code, w.Body)
	}
	if w = call(h, "DELETE", "/api/v1/projects/"+project.ID+"/repositories/"+repository.ID, "", sessions["alice"].Token); w.Code != http.StatusNoContent {
		t.Fatalf("manager delete repository: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/member-candidates?q=char", "", sessions["bob"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("ordinary member searched candidates: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/member-candidates?q=char", "", sessions["dora"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("non-member searched candidates: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/member-candidates?q=char", "", sessions["alice"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"charlie"`) || strings.Contains(w.Body.String(), `"bob"`) || strings.Contains(w.Body.String(), `"alice"`) {
		t.Fatalf("project admin candidate search: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/members", `{"user_id":"`+charlie.ID+`","project_role":"member"}`, sessions["alice"].Token); w.Code != http.StatusCreated {
		t.Fatalf("manager add member: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/members", "", sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"charlie"`) {
		t.Fatalf("list members: %d %s", w.Code, w.Body)
	}
	if w = call(h, "PATCH", "/api/v1/projects/"+project.ID+"/members/"+alice.ID, `{"project_role":"member"}`, sessions["alice"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"error":"last_project_admin"`) {
		t.Fatalf("last project admin demotion: %d %s", w.Code, w.Body)
	}
	if w = call(h, "DELETE", "/api/v1/projects/"+project.ID+"/members/"+alice.ID, "", sessions["alice"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"error":"last_project_admin"`) {
		t.Fatalf("last project admin removal: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/admin/users/"+alice.ID+"/disable", `{}`, admin.Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"error":"last_project_admin"`) {
		t.Fatalf("disable last project admin: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects/"+project.ID+"/activity", "", sessions["bob"].Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"project.member_added"`) {
		t.Fatalf("project activity: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/projects", "", sessions["dora"].Token); w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"Portal"`) {
		t.Fatalf("non-member project list leaked data: %d %s", w.Code, w.Body)
	}

	pending, err := store.CreateUsers(ctx, admin.User.ID, []CreateAccountInput{{Username: "pending", DisplayName: "Pending User"}})
	if err != nil {
		t.Fatal(err)
	}
	pendingLogin, err := store.Login(ctx, "pending", pending[0].TemporaryPassword, false)
	if err != nil || !pendingLogin.MustChangePassword {
		t.Fatalf("pending login: %+v %v", pendingLogin, err)
	}
	if w = call(h, "GET", "/api/v1/projects", "", pendingLogin.Token); w.Code != http.StatusForbidden {
		t.Fatalf("pending password session accessed projects: %d %s", w.Code, w.Body)
	}
}

func TestPostgresProjectAdministratorProtectionUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{Name: "Concurrent", AdminIDs: []string{alice.ID, bob.ID}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	run := func(action func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- action()
		}()
	}
	run(func() error { return store.RemoveProjectMember(ctx, alice.ID, project.ID, bob.ID) })
	run(func() error { return store.RemoveProjectMember(ctx, bob.ID, project.ID, alice.ID) })
	run(func() error {
		_, err := store.SetUserActive(ctx, admin.User.ID, alice.ID, false)
		return err
	})
	run(func() error {
		_, err := store.UpdateProjectMember(ctx, sessions["bob"].User.ID, project.ID, alice.ID, UpdateProjectMemberInput{ProjectRole: projectRoleMember})
		return err
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, ErrLastProjectAdmin) && !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("unexpected concurrent error: %v", err)
		}
	}
	detail, err := store.GetProject(ctx, admin.User.ID, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	activeAdmins := 0
	for _, member := range detail.Members {
		if member.Active && member.ProjectRole == projectRoleAdmin {
			activeAdmins++
		}
	}
	if activeAdmins < 1 {
		t.Fatalf("concurrent demotion/removal/disable removed every active project administrator: %+v", detail.Members)
	}
}
