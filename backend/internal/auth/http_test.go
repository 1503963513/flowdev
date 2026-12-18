package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeStore struct {
	password string
	token    string
	must     bool
}

func (f *fakeStore) Login(_ context.Context, u, p string, _ bool) (Session, error) {
	if u != "admin" || p != f.password {
		return Session{}, ErrUnauthorized
	}
	f.token = "session-token"
	return Session{Token: f.token, MustChangePassword: f.must, User: User{ID: "1", Username: u, DisplayName: u}}, nil
}
func (f *fakeStore) Me(_ context.Context, t string) (Session, error) {
	if t == "" || t != f.token {
		return Session{}, ErrUnauthorized
	}
	return Session{User: User{ID: "1", Username: "admin", DisplayName: "admin"}, MustChangePassword: f.must}, nil
}
func (f *fakeStore) ChangePassword(_ context.Context, t, old, next string) (Session, error) {
	if t == "" || t != f.token || old != f.password {
		return Session{}, ErrUnauthorized
	}
	if !validPassword(next) {
		return Session{}, ErrInvalidPassword
	}
	f.password = next
	f.must = false
	f.token = "new-session"
	return Session{Token: f.token, User: User{ID: "1", Username: "admin", DisplayName: "admin"}}, nil
}
func (f *fakeStore) Logout(_ context.Context, t string) error {
	if t == f.token {
		f.token = ""
	}
	return nil
}

func call(h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestFirstLoginPasswordChangeAndLogout(t *testing.T) {
	f := &fakeStore{password: "initial password", must: true}
	h := NewHandler(f)
	w := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"initial password","remember":false}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	var s Session
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || !s.MustChangePassword || s.Token == "" {
		t.Fatalf("unexpected session: %+v %v", s, err)
	}
	w = call(h, "POST", "/api/v1/auth/change-password", `{"old_password":"initial password","new_password":"short"}`, s.Token)
	if w.Code != 400 {
		t.Fatalf("short password: %d", w.Code)
	}
	w = call(h, "POST", "/api/v1/auth/change-password", `{"old_password":"initial password","new_password":"a longer password"}`, s.Token)
	if w.Code != 200 {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	var changed Session
	if err := json.Unmarshal(w.Body.Bytes(), &changed); err != nil || changed.MustChangePassword || changed.Token == s.Token {
		t.Fatalf("changed: %+v %v", changed, err)
	}
	if got := call(h, "GET", "/api/v1/auth/me", "", s.Token).Code; got != 401 {
		t.Fatalf("old token: %d", got)
	}
	if got := call(h, "POST", "/api/v1/auth/logout", "{}", changed.Token).Code; got != 204 {
		t.Fatalf("logout: %d", got)
	}
	if got := call(h, "GET", "/api/v1/auth/me", "", changed.Token).Code; got != 401 {
		t.Fatalf("logged out token: %d", got)
	}
}
func TestLoginRateLimitAndInput(t *testing.T) {
	h := NewHandler(&fakeStore{password: "initial password"})
	for i := 0; i < 5; i++ {
		if got := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"bad"}`, "").Code; got != 401 {
			t.Fatalf("attempt %d: %d", i, got)
		}
	}
	if got := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"initial password"}`, "").Code; got != 429 {
		t.Fatalf("expected 429, got %d", got)
	}
	if got := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"bad","extra":1}`, "").Code; got != 400 {
		t.Fatalf("unknown field: %d", got)
	}
}
