package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestTaskFilterOptionsPermissionsAndHTTP(t *testing.T) {
	f := setupTaskFilterFixture(t)
	ctx := context.Background()
	options, err := f.store.ListTaskFilterOptions(ctx, f.bob.ID)
	if err != nil || len(options.Categories) != 8 || len(options.Labels) != 4 {
		t.Fatalf("member options: %+v, %v", options, err)
	}
	seen := map[string]string{}
	for _, label := range options.Labels {
		seen[label.ID] = label.ProjectName
	}
	if seen[f.alpha.ID] != f.projectOne.Name || seen[f.sharedTwo.ID] != f.projectTwo.Name {
		t.Fatalf("same-name labels lost project identity: %+v", options.Labels)
	}
	outsider, err := f.store.ListTaskFilterOptions(ctx, f.dora.ID)
	if err != nil || len(outsider.Categories) != 0 || len(outsider.Labels) != 0 {
		t.Fatalf("outsider options leaked: %+v, %v", outsider, err)
	}
	admin, err := f.store.ListTaskFilterOptions(ctx, f.admin.User.ID)
	if err != nil || len(admin.Labels) != 4 {
		t.Fatalf("admin options: %+v, %v", admin, err)
	}
	w := call(NewHandler(f.store), "GET", "/api/v1/tasks/filter-options", "", f.sessions["bob"].Token)
	var response taskFilterOptions
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Labels) != 4 {
		t.Fatalf("options HTTP response %d: %s", w.Code, w.Body.String())
	}
	w = call(NewHandler(f.store), "GET", "/api/v1/tasks/filter-options", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status: %d", w.Code)
	}
}
