package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type accountFakeStore struct {
	*fakeStore
	users        []AdminUser
	createInputs []CreateAccountInput
	createErr    error
	resetErr     error
	activeErr    error
	audit        []AuditEntry
	unlocked     []string
}

func (f *accountFakeStore) Me(_ context.Context, token string) (Session, error) {
	switch token {
	case "admin-token":
		return Session{User: User{ID: "10", Username: "admin", DisplayName: "管理员", SystemAdmin: true}}, nil
	case "member-token":
		return Session{User: User{ID: "11", Username: "member", DisplayName: "成员"}}, nil
	case "session-token":
		return Session{User: User{ID: "10", Username: "admin", DisplayName: "管理员", SystemAdmin: true}}, nil
	default:
		return Session{}, ErrUnauthorized
	}
}

func (f *accountFakeStore) ListUsers(_ context.Context, _ string, filter UserFilter) (UserPage, error) {
	page, size := normalizePage(filter.Page, filter.PageSize)
	return UserPage{Items: f.users, Total: len(f.users), Page: page, PageSize: size}, nil
}

func (f *accountFakeStore) CreateUsers(_ context.Context, _ string, inputs []CreateAccountInput) ([]Credential, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.createInputs = append(f.createInputs, inputs...)
	credentials := make([]Credential, len(inputs))
	for i, input := range inputs {
		user := AdminUser{ID: "20", Username: input.Username, DisplayName: input.DisplayName, Active: true, SystemAdmin: input.SystemAdmin, MustChangePassword: true}
		credentials[i] = Credential{User: user, TemporaryPassword: "temporary-password-" + input.Username}
	}
	return credentials, nil
}

func (f *accountFakeStore) ResetPassword(_ context.Context, _, userID string) (Credential, error) {
	if f.resetErr != nil {
		return Credential{}, f.resetErr
	}
	return Credential{User: AdminUser{ID: userID, Username: "reset-user", Active: true, MustChangePassword: true}, TemporaryPassword: "new-temporary-password"}, nil
}

func (f *accountFakeStore) SetUserActive(_ context.Context, _, userID string, active bool) (AdminUser, error) {
	if f.activeErr != nil {
		return AdminUser{}, f.activeErr
	}
	return AdminUser{ID: userID, Username: "target", Active: active}, nil
}

func (f *accountFakeStore) GetDisableImpact(_ context.Context, _, _ string) (DisableImpact, error) {
	return DisableImpact{Tasks: make([]DisableImpactTask, 0)}, nil
}

func (f *accountFakeStore) SetSystemAdmin(_ context.Context, _, userID string, admin bool) (AdminUser, error) {
	return AdminUser{ID: userID, Username: "target", Active: true, SystemAdmin: admin}, nil
}

func (f *accountFakeStore) UnlockUser(_ context.Context, _, userID string) (AdminUser, error) {
	f.unlocked = append(f.unlocked, userID)
	return AdminUser{ID: userID, Username: "admin", Active: true}, nil
}

func (f *accountFakeStore) ListAudit(context.Context, string, AuditFilter) (AuditPage, error) {
	return AuditPage{Items: f.audit, Total: len(f.audit), Page: 1, PageSize: 50}, nil
}

func (f *accountFakeStore) UpdateProfile(_ context.Context, _ string, displayName string) (Session, error) {
	if strings.TrimSpace(displayName) == "" {
		return Session{}, &ValidationErrors{Errors: []FieldError{{Field: "display_name", Message: "显示名称不能为空。"}}}
	}
	return Session{User: User{ID: "10", Username: "admin", DisplayName: strings.TrimSpace(displayName), SystemAdmin: true}}, nil
}

func TestAdminRoutesRequireSystemAdministrator(t *testing.T) {
	f := &accountFakeStore{fakeStore: &fakeStore{password: "initial password"}, users: []AdminUser{{ID: "1", Username: "admin", Active: true}}}
	h := NewHandler(f)
	if got := call(h, "GET", "/api/v1/admin/users", "", "").Code; got != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", got)
	}
	if got := call(h, "GET", "/api/v1/admin/users", "", "member-token").Code; got != http.StatusForbidden {
		t.Fatalf("ordinary member: %d", got)
	}
	w := call(h, "GET", "/api/v1/admin/users", "", "admin-token")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":"admin"`) {
		t.Fatalf("admin list: %d %s", w.Code, w.Body)
	}
	if got := call(h, "POST", "/api/v1/admin/users", `{"username":"new","display_name":"New User","extra":true}`, "admin-token").Code; got != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", got)
	}
	if got := call(h, "POST", "/api/v1/admin/users/1/role", `{}`, "admin-token").Code; got != http.StatusBadRequest {
		t.Fatalf("missing role: %d", got)
	}
	w = call(h, "POST", "/api/v1/auth/profile", `{"display_name":"  新名字  "}`, "member-token")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"display_name":"新名字"`) || !strings.Contains(w.Body.String(), `"token":"member-token"`) {
		t.Fatalf("update profile: %d %s", w.Code, w.Body)
	}
}

func TestAdminErrorMapping(t *testing.T) {
	f := &accountFakeStore{fakeStore: &fakeStore{}}
	h := NewHandler(f)
	f.activeErr = ErrLastAdmin
	w := call(h, "POST", "/api/v1/admin/users/1/disable", `{}`, "admin-token")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "last_system_admin") {
		t.Fatalf("last admin: %d %s", w.Code, w.Body)
	}
	f.activeErr = nil
	f.resetErr = ErrNotFound
	if got := call(h, "POST", "/api/v1/admin/users/999/reset-password", `{}`, "admin-token").Code; got != http.StatusNotFound {
		t.Fatalf("not found: %d", got)
	}
	if got := call(h, "POST", "/api/v1/admin/users/not-a-number/disable", `{}`, "admin-token").Code; got != http.StatusBadRequest {
		t.Fatalf("invalid user id: %d", got)
	}
	f.resetErr = &ValidationErrors{Errors: []FieldError{{Field: "test", Message: "invalid"}}}
	if got := call(h, "POST", "/api/v1/admin/users/1/reset-password", `{}`, "admin-token").Code; got != http.StatusUnprocessableEntity {
		t.Fatalf("validation: %d", got)
	}
	// The store rechecks the actor after the HTTP lookup; a role change or
	// deactivation in between must still be rejected as forbidden.
	f.resetErr = ErrForbidden
	if got := call(h, "POST", "/api/v1/admin/users/1/reset-password", `{}`, "admin-token").Code; got != http.StatusForbidden {
		t.Fatalf("revoked actor: %d", got)
	}
}

func TestCSVImportIsValidatedBeforeAnyAccountIsCreated(t *testing.T) {
	f := &accountFakeStore{fakeStore: &fakeStore{}}
	h := NewHandler(f)
	invalid := "username,display_name\nfirst,First User\nFIRST,Duplicate User\nbad name,Bad Login\n"
	body, _ := json.Marshal(map[string]string{"csv": invalid})
	w := call(h, "POST", "/api/v1/admin/users/import", string(body), "admin-token")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid csv: %d %s", w.Code, w.Body)
	}
	if len(f.createInputs) != 0 {
		t.Fatalf("invalid csv reached store: %+v", f.createInputs)
	}
	var problem struct {
		Error  string       `json:"error"`
		Fields []FieldError `json:"fields"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || problem.Error != "validation_failed" || len(problem.Fields) < 2 {
		t.Fatalf("validation details: %+v %v", problem, err)
	}
	if problem.Fields[0].Line == 0 {
		t.Fatalf("expected CSV line number: %+v", problem.Fields)
	}

	valid := "\ufeffusername,display_name\r\n alice , Alice Chen \r\nbob,Bob Li\r\n"
	body, _ = json.Marshal(map[string]string{"csv": valid})
	w = call(h, "POST", "/api/v1/admin/users/import", string(body), "admin-token")
	if w.Code != http.StatusCreated {
		t.Fatalf("valid csv: %d %s", w.Code, w.Body)
	}
	if len(f.createInputs) != 2 || f.createInputs[0].Username != "alice" || f.createInputs[1].DisplayName != "Bob Li" {
		t.Fatalf("imported inputs: %+v", f.createInputs)
	}
	if strings.Count(w.Body.String(), "temporary_password") != 2 {
		t.Fatalf("credentials response: %s", w.Body)
	}

	f.createErr = &ConflictError{Message: "登录名已存在"}
	w = call(h, "POST", "/api/v1/admin/users", `{"username":"alice","display_name":"Another Alice"}`, "admin-token")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"error":"conflict"`) {
		t.Fatalf("duplicate create: %d %s", w.Code, w.Body)
	}
}

func TestAdminCanUnlockRateLimitedLogin(t *testing.T) {
	f := &accountFakeStore{fakeStore: &fakeStore{password: "initial password"}}
	h := NewHandler(f)
	for i := 0; i < 5; i++ {
		if got := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"wrong"}`, "").Code; got != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, got)
		}
	}
	if got := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"initial password"}`, "").Code; got != http.StatusTooManyRequests {
		t.Fatalf("expected lock: %d", got)
	}
	f.users = []AdminUser{{ID: "1", Username: "admin", Active: true}}
	w := call(h, "GET", "/api/v1/admin/users", "", "admin-token")
	var listed UserPage
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Items) != 1 || listed.Items[0].LockedUntil == nil {
		t.Fatalf("locked state missing: %s %v", w.Body, err)
	}
	if got := call(h, "POST", "/api/v1/admin/users/1/unlock", `{}`, "admin-token").Code; got != http.StatusOK {
		t.Fatalf("unlock: %d", got)
	}
	if len(f.unlocked) != 1 || f.unlocked[0] != "1" {
		t.Fatalf("unlock calls: %+v", f.unlocked)
	}
	if got := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"initial password"}`, "").Code; got != http.StatusOK {
		t.Fatalf("login after unlock: %d", got)
	}
}

func TestAdminResetReturnsTemporaryPasswordOnce(t *testing.T) {
	f := &accountFakeStore{fakeStore: &fakeStore{}}
	h := NewHandler(f)
	w := call(h, "POST", "/api/v1/admin/users/1/reset-password", `{}`, "admin-token")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "new-temporary-password") {
		t.Fatalf("reset password response: %d %s", w.Code, w.Body)
	}
}

func TestUnusedAdminErrorStillInternal(t *testing.T) {
	f := &accountFakeStore{fakeStore: &fakeStore{}}
	h := NewHandler(f)
	f.activeErr = errors.New("database offline")
	if got := call(h, "POST", "/api/v1/admin/users/1/disable", `{}`, "admin-token").Code; got != http.StatusInternalServerError {
		t.Fatalf("internal error: %d", got)
	}
}
