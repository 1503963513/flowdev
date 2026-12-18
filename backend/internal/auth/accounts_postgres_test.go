package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func openAccountTestStore(t *testing.T) *Postgres {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not configured")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	random := make([]byte, 8)
	if _, err = rand.Read(random); err != nil {
		t.Fatal(err)
	}
	schema := "accounts_test_" + hex.EncodeToString(random)
	if _, err = db.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
		_ = db.Close()
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	store, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err = store.Initialize(ctx, "admin", "initial admin password"); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestPostgresAccountAdministrationLifecycle(t *testing.T) {
	ctx := context.Background()
	store := openAccountTestStore(t)
	bootstrap, err := store.Login(ctx, "admin", "initial admin password", false)
	if err != nil || !bootstrap.User.SystemAdmin || !bootstrap.MustChangePassword {
		t.Fatalf("bootstrap admin: %+v %v", bootstrap, err)
	}
	admin, err := store.ChangePassword(ctx, bootstrap.Token, "initial admin password", "admin secure password")
	if err != nil || !admin.User.SystemAdmin || admin.MustChangePassword {
		t.Fatalf("finish admin bootstrap: %+v %v", admin, err)
	}

	created, err := store.CreateUsers(ctx, admin.User.ID, []CreateAccountInput{
		{Username: "alice", DisplayName: "Alice Chen"},
		{Username: "bob", DisplayName: "Bob Li"},
	})
	if err != nil || len(created) != 2 {
		t.Fatalf("create accounts: %+v %v", created, err)
	}
	if created[0].TemporaryPassword == created[1].TemporaryPassword || len(created[0].TemporaryPassword) < 12 {
		t.Fatalf("temporary passwords must be strong and distinct: %+v", created)
	}
	alice := created[0].User
	if !alice.Active || alice.SystemAdmin || !alice.MustChangePassword || alice.TemporaryPasswordExpiresAt == nil {
		t.Fatalf("created user shape: %+v", alice)
	}
	if lifetime := time.Until(*alice.TemporaryPasswordExpiresAt); lifetime < 6*24*time.Hour || lifetime > 8*24*time.Hour {
		t.Fatalf("temporary password lifetime: %v", lifetime)
	}

	_, err = store.CreateUsers(ctx, admin.User.ID, []CreateAccountInput{{Username: "charlie", DisplayName: "Charlie"}, {Username: "ALICE", DisplayName: "Duplicate Alice"}})
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected case-insensitive duplicate conflict, got %v", err)
	}
	charliePage, err := store.ListUsers(ctx, admin.User.ID, UserFilter{Query: "charlie"})
	if err != nil || charliePage.Total != 0 {
		t.Fatalf("failed batch created an account: %+v %v", charliePage, err)
	}

	if _, err = store.Login(ctx, "alice", "wrong password", false); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong password accepted: %v", err)
	}
	aliceFirst, err := store.Login(ctx, "alice", created[0].TemporaryPassword, true)
	if err != nil || !aliceFirst.MustChangePassword {
		t.Fatalf("alice temporary login: %+v %v", aliceFirst, err)
	}
	aliceSession, err := store.ChangePassword(ctx, aliceFirst.Token, created[0].TemporaryPassword, "alice secure password")
	if err != nil || aliceSession.MustChangePassword || aliceSession.User.SystemAdmin {
		t.Fatalf("alice change password: %+v %v", aliceSession, err)
	}
	aliceSecond, err := store.Login(ctx, "Alice", "alice secure password", true)
	if err != nil {
		t.Fatalf("case-insensitive login: %v", err)
	}

	disabled, err := store.SetUserActive(ctx, admin.User.ID, alice.ID, false)
	if err != nil || disabled.Active {
		t.Fatalf("disable alice: %+v %v", disabled, err)
	}
	for _, token := range []string{aliceSession.Token, aliceSecond.Token} {
		if _, err = store.Me(ctx, token); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("disabled account retained a session: %v", err)
		}
	}
	if _, err = store.Login(ctx, "alice", "alice secure password", false); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled account logged in: %v", err)
	}
	enabled, err := store.SetUserActive(ctx, admin.User.ID, alice.ID, true)
	if err != nil || !enabled.Active {
		t.Fatalf("enable alice: %+v %v", enabled, err)
	}
	if _, err = store.Login(ctx, "alice", "alice secure password", false); err != nil {
		t.Fatalf("enabled account cannot log in: %v", err)
	}

	reset, err := store.ResetPassword(ctx, admin.User.ID, alice.ID)
	if err != nil || !reset.User.MustChangePassword || reset.TemporaryPassword == created[0].TemporaryPassword {
		t.Fatalf("reset alice password: %+v %v", reset, err)
	}
	if _, err = store.Login(ctx, "alice", "alice secure password", false); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old password survived admin reset: %v", err)
	}
	resetLogin, err := store.Login(ctx, "alice", reset.TemporaryPassword, false)
	if err != nil || !resetLogin.MustChangePassword {
		t.Fatalf("new temporary password rejected: %+v %v", resetLogin, err)
	}

	bobFirst, err := store.Login(ctx, "bob", created[1].TemporaryPassword, false)
	if err != nil {
		t.Fatal(err)
	}
	bobSession, err := store.ChangePassword(ctx, bobFirst.Token, created[1].TemporaryPassword, "bob secure password")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := store.UpdateProfile(ctx, bobSession.Token, "  Bob Li Updated  ")
	if err != nil || updated.User.DisplayName != "Bob Li Updated" || updated.User.SystemAdmin {
		t.Fatalf("update own display name: %+v %v", updated, err)
	}
	if _, err = store.UpdateProfile(ctx, bobSession.Token, "   "); err == nil {
		t.Fatal("blank display name accepted")
	}

	if _, err = store.SetUserActive(ctx, admin.User.ID, admin.User.ID, false); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last active admin was disabled: %v", err)
	}
	if _, err = store.SetSystemAdmin(ctx, admin.User.ID, admin.User.ID, false); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last active admin was demoted: %v", err)
	}
	secondAdminCreds, err := store.CreateUsers(ctx, admin.User.ID, []CreateAccountInput{{Username: "root2", DisplayName: "Second Admin", SystemAdmin: true}})
	if err != nil || !secondAdminCreds[0].User.SystemAdmin {
		t.Fatalf("create second admin: %+v %v", secondAdminCreds, err)
	}
	secondAdminFirst, err := store.Login(ctx, "root2", secondAdminCreds[0].TemporaryPassword, false)
	if err != nil {
		t.Fatal(err)
	}
	secondAdmin, err := store.ChangePassword(ctx, secondAdminFirst.Token, secondAdminCreds[0].TemporaryPassword, "second admin secure password")
	if err != nil {
		t.Fatal(err)
	}
	demoted, err := store.SetSystemAdmin(ctx, secondAdmin.User.ID, admin.User.ID, false)
	if err != nil || demoted.SystemAdmin {
		t.Fatalf("demote with replacement admin: %+v %v", demoted, err)
	}
	adminAfterDemotion, err := store.Me(ctx, admin.Token)
	if err != nil || adminAfterDemotion.User.SystemAdmin {
		t.Fatalf("demoted privilege still active: %+v %v", adminAfterDemotion, err)
	}
	if _, err = store.SetUserActive(ctx, secondAdmin.User.ID, secondAdmin.User.ID, false); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("new last admin was disabled: %v", err)
	}
	if _, err = store.SetSystemAdmin(ctx, secondAdmin.User.ID, admin.User.ID, true); err != nil {
		t.Fatal(err)
	}
	disabledAdmin, err := store.SetUserActive(ctx, secondAdmin.User.ID, admin.User.ID, false)
	if err != nil || disabledAdmin.Active {
		t.Fatalf("disable admin when another active admin exists: %+v %v", disabledAdmin, err)
	}
	if _, err = store.Me(ctx, admin.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled admin session survived: %v", err)
	}
	if _, err = store.SetUserActive(ctx, secondAdmin.User.ID, admin.User.ID, true); err != nil {
		t.Fatal(err)
	}

	page, err := store.ListUsers(ctx, secondAdmin.User.ID, UserFilter{Query: "Updated", Page: 1, PageSize: 10})
	if err != nil || page.Total != 1 || page.Items[0].Username != "bob" {
		t.Fatalf("search users: %+v %v", page, err)
	}
	activeOnly := true
	activePage, err := store.ListUsers(ctx, secondAdmin.User.ID, UserFilter{Active: &activeOnly, Page: 1, PageSize: 2})
	if err != nil || activePage.Total != 4 || len(activePage.Items) != 2 {
		t.Fatalf("active pagination: %+v %v", activePage, err)
	}
	if _, err = store.UnlockUser(ctx, secondAdmin.User.ID, alice.ID); err != nil {
		t.Fatal(err)
	}

	audit, err := store.ListAudit(ctx, secondAdmin.User.ID, AuditFilter{Page: 1, PageSize: 200})
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, entry := range audit.Items {
		seen[entry.Action] = true
		if entry.ActorUsername == "" || entry.ActorID == "" {
			t.Fatalf("audit entry missing actor: %+v", entry)
		}
		var details map[string]any
		if err := json.Unmarshal(entry.Details, &details); err != nil {
			t.Fatalf("audit details invalid: %s %v", entry.Details, err)
		}
		raw := string(entry.Details)
		for _, secret := range []string{created[0].TemporaryPassword, created[1].TemporaryPassword, reset.TemporaryPassword, "admin secure password"} {
			if strings.Contains(raw, secret) {
				t.Fatalf("audit log leaked a password: %s", raw)
			}
		}
	}
	for _, action := range []string{"user.create", "user.disable", "user.enable", "user.reset_password", "user.set_role", "user.unlock"} {
		if !seen[action] {
			t.Errorf("audit log missing action %s", action)
		}
	}
	filtered, err := store.ListAudit(ctx, secondAdmin.User.ID, AuditFilter{Action: "user.disable", Page: 1, PageSize: 10})
	if err != nil || filtered.Total < 2 {
		t.Fatalf("filter audit: %+v %v", filtered, err)
	}
}

func TestPostgresDisablingMemberReassignsUnfinishedTasks(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Disable member tasks", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bobID := bob.ID
	pending, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Disable pending", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	review, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Disable review", AssigneeID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	started, err := store.StartTask(ctx, bob.ID, review.ID, TaskVersionInput{Version: taskInt64Ptr(review.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitTask(ctx, bob.ID, review.ID, TaskVersionInput{Version: taskInt64Ptr(started.Version)}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetUserActive(ctx, admin.User.ID, bob.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Me(ctx, sessions["bob"].Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled member session remained valid: %v", err)
	}
	updated, err := store.GetTask(ctx, alice.ID, pending.ID)
	if err != nil || updated.Status != taskStatusPending || updated.Assignee != nil {
		t.Fatalf("pending task was not unassigned on account disable: %+v %v", updated, err)
	}
	updated, err = store.GetTask(ctx, alice.ID, review.ID)
	if err != nil || updated.Status != taskStatusPendingAcceptance || updated.Assignee == nil || updated.Assignee.ID != alice.ID {
		t.Fatalf("review task was not transferred on account disable: %+v %v", updated, err)
	}
	detail, err := store.GetProject(ctx, alice.ID, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, member := range detail.Members {
		if member.UserID == bob.ID {
			found = true
			if member.AccountActive || member.Active {
				t.Fatalf("disabled member relationship was not retained: %+v", member)
			}
		}
	}
	if !found {
		t.Fatal("disabled member relationship disappeared")
	}
	if _, err = store.SetUserActive(ctx, admin.User.ID, bob.ID, true); err != nil {
		t.Fatal(err)
	}
	reenabled, err := store.Login(ctx, "bob", "bob secure password", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.GetProject(ctx, reenabled.User.ID, project.ID); err != nil {
		t.Fatalf("re-enabled member did not regain project access: %v", err)
	}
	updated, err = store.GetTask(ctx, alice.ID, review.ID)
	if err != nil || updated.Assignee == nil || updated.Assignee.ID != alice.ID {
		t.Fatalf("re-enabled account unexpectedly reclaimed transferred task: %+v %v", updated, err)
	}

}

func TestPostgresAdminOperationsRejectRevokedActorPrivileges(t *testing.T) {
	ctx := context.Background()
	store := openAccountTestStore(t)
	bootstrap, err := store.Login(ctx, "admin", "initial admin password", false)
	if err != nil {
		t.Fatal(err)
	}
	firstAdmin, err := store.ChangePassword(ctx, bootstrap.Token, "initial admin password", "first admin secure password")
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateUsers(ctx, firstAdmin.User.ID, []CreateAccountInput{
		{Username: "alice", DisplayName: "Alice"},
		{Username: "replacement", DisplayName: "Replacement Admin", SystemAdmin: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	activate := func(index int, password string) Session {
		t.Helper()
		first, loginErr := store.Login(ctx, created[index].User.Username, created[index].TemporaryPassword, false)
		if loginErr != nil {
			t.Fatal(loginErr)
		}
		activeSession, changeErr := store.ChangePassword(ctx, first.Token, created[index].TemporaryPassword, password)
		if changeErr != nil {
			t.Fatal(changeErr)
		}
		return activeSession
	}
	alice := activate(0, "alice secure password")
	replacement := activate(1, "replacement secure password")
	if !replacement.User.SystemAdmin {
		t.Fatalf("replacement is not an administrator: %+v", replacement.User)
	}

	// Demote the first administrator. Its existing session remains a valid
	// ordinary session, but every privileged operation must now be forbidden.
	if _, err = store.SetSystemAdmin(ctx, replacement.User.ID, firstAdmin.User.ID, false); err != nil {
		t.Fatal(err)
	}
	assertDenied := func(actorID string) {
		t.Helper()
		if _, err := store.CreateUsers(ctx, actorID, []CreateAccountInput{{Username: "should-not-exist", DisplayName: "Blocked"}}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("CreateUsers by revoked actor %s: %v", actorID, err)
		}
		if _, err := store.ListUsers(ctx, actorID, UserFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("ListUsers by revoked actor %s: %v", actorID, err)
		}
		if _, err := store.ListAudit(ctx, actorID, AuditFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("ListAudit by revoked actor %s: %v", actorID, err)
		}
		if _, err := store.ResetPassword(ctx, actorID, alice.User.ID); !errors.Is(err, ErrForbidden) {
			t.Fatalf("ResetPassword by revoked actor %s: %v", actorID, err)
		}
		if _, err := store.SetUserActive(ctx, actorID, alice.User.ID, false); !errors.Is(err, ErrForbidden) {
			t.Fatalf("SetUserActive by revoked actor %s: %v", actorID, err)
		}
		if _, err := store.SetSystemAdmin(ctx, actorID, alice.User.ID, true); !errors.Is(err, ErrForbidden) {
			t.Fatalf("SetSystemAdmin by revoked actor %s: %v", actorID, err)
		}
		if _, err := store.UnlockUser(ctx, actorID, alice.User.ID); !errors.Is(err, ErrForbidden) {
			t.Fatalf("UnlockUser by revoked actor %s: %v", actorID, err)
		}
	}
	assertDenied(firstAdmin.User.ID)
	assertDenied("999999999")

	blocked, err := store.ListUsers(ctx, replacement.User.ID, UserFilter{Query: "should-not-exist"})
	if err != nil || blocked.Total != 0 {
		t.Fatalf("revoked actor created an account: %+v %v", blocked, err)
	}
	aliceAfter, err := store.ListUsers(ctx, replacement.User.ID, UserFilter{Query: "alice"})
	if err != nil || len(aliceAfter.Items) != 1 || !aliceAfter.Items[0].Active || aliceAfter.Items[0].SystemAdmin {
		t.Fatalf("revoked actor modified alice: %+v %v", aliceAfter, err)
	}
	if _, err = store.Me(ctx, alice.Token); err != nil {
		t.Fatalf("revoked actor revoked alice's session: %v", err)
	}

	// Re-promote and then disable the same actor. A disabled administrator
	// must fail the same in-transaction authorization check.
	if _, err = store.SetSystemAdmin(ctx, replacement.User.ID, firstAdmin.User.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetUserActive(ctx, replacement.User.ID, firstAdmin.User.ID, false); err != nil {
		t.Fatal(err)
	}
	assertDenied(firstAdmin.User.ID)
}
