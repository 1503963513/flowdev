package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

type dashboardHTTPStore struct {
	fakeStore
	ProjectStore
	dashboard Dashboard
	err       error
	actorID   string
}

func (f *dashboardHTTPStore) GetDashboard(_ context.Context, actorID string) (Dashboard, error) {
	f.actorID = actorID
	return f.dashboard, f.err
}

func TestDashboardHTTPContractAndAuthentication(t *testing.T) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	fake := &dashboardHTTPStore{
		fakeStore: fakeStore{password: "initial password", token: "session-token"},
		dashboard: Dashboard{
			GeneratedAt:  now,
			DueSoonUntil: now.Add(24 * time.Hour),
			Overview: DashboardOverview{
				ProjectCount: 1, Unfinished: 1, MyTodo: 1, DueSoon: 1,
				ByStatus: DashboardStatusCounts{Pending: 1},
			},
			DueSoon: []DashboardTask{
				{ID: "7", Number: "FD-000007", Title: "Ship fix", ProjectID: "3", ProjectName: "Client", Status: "pending", Priority: "high", DueAt: now.Add(2 * time.Hour)},
			},
			Overdue:  []DashboardTask{},
			Activity: []DashboardActivity{},
		},
	}
	h := NewHandler(fake)

	w := call(h, http.MethodGet, "/api/v1/dashboard", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous dashboard status = %d", w.Code)
	}
	w = call(h, http.MethodGet, "/api/v1/dashboard", "", "session-token")
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard status = %d body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("dashboard cache control = %q", got)
	}
	if fake.actorID != "1" {
		t.Fatalf("dashboard actor = %q", fake.actorID)
	}
	var result Dashboard
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Overview.Unfinished != 1 || len(result.DueSoon) != 1 || result.DueSoon[0].ID != "7" || result.DueSoon[0].Assignee != nil {
		t.Fatalf("unexpected dashboard payload: %+v", result)
	}
	if result.Overdue == nil || result.Activity == nil {
		t.Fatalf("dashboard lists must be JSON arrays, got overdue=%v activity=%v", result.Overdue, result.Activity)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"generated_at", "due_soon_until", "overview", "due_soon", "overdue", "activity"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("dashboard response missing %q", key)
		}
	}

	fake.must = true
	if got := call(h, http.MethodGet, "/api/v1/dashboard", "", "session-token").Code; got != http.StatusForbidden {
		t.Fatalf("must-change dashboard status = %d", got)
	}
	fake.must = false
	fake.err = ErrUnauthorized
	if got := call(h, http.MethodGet, "/api/v1/dashboard", "", "session-token").Code; got != http.StatusUnauthorized {
		t.Fatalf("expired dashboard status = %d", got)
	}
}

var _ DashboardStore = (*dashboardHTTPStore)(nil)
