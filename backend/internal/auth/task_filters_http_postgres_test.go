package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func decodeHTTPFilterPage(t *testing.T, recorder *httptest.ResponseRecorder) TaskPage {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var page TaskPage
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode response: %v (%s)", err, recorder.Body.String())
	}
	return page
}

func requireHTTPFilterTitles(t *testing.T, recorder *httptest.ResponseRecorder, want ...string) {
	t.Helper()
	requireTaskFilterTitles(t, decodeHTTPFilterPage(t, recorder), nil, want...)
}

func TestTaskClassificationFilterHTTP(t *testing.T) {
	ctx := context.Background()
	f := setupTaskFilterFixture(t)
	create := func(projectID, title, priority string, category *string, labels []string) {
		t.Helper()
		assignee := f.bob.ID
		if _, err := f.store.CreateTask(ctx, f.bob.ID, projectID, CreateTaskInput{
			Title: title, Priority: priority, AssigneeID: &assignee, CategoryID: category, LabelIDs: labels,
		}); err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
	}
	create(f.projectOne.ID, "Alpha shared", taskPriorityUrgent, &f.featureOne.ID, []string{f.alpha.ID, f.beta.ID})
	create(f.projectOne.ID, "Alpha second", taskPriorityNormal, &f.featureOne.ID, []string{f.alpha.ID})
	create(f.projectOne.ID, "Beta shared", taskPriorityHigh, &f.defectOne.ID, []string{f.beta.ID})
	create(f.projectOne.ID, "Gamma loose", taskPriorityNormal, nil, nil)
	create(f.projectOne.ID, "Delta all", taskPriorityUrgent, &f.defectOne.ID, []string{f.alpha.ID, f.beta.ID, f.gamma.ID})
	create(f.projectOne.ID, "Feature inert", taskPriorityLow, &f.featureOne.ID, nil)
	create(f.projectOne.ID, "Loose gamma", taskPriorityNormal, nil, []string{f.gamma.ID})
	create(f.projectTwo.ID, "Second shared", taskPriorityNormal, &f.featureTwo.ID, []string{f.sharedTwo.ID})
	create(f.projectTwo.ID, "Second loose", taskPriorityLow, nil, nil)
	if _, err := f.store.db.ExecContext(ctx, `UPDATE tasks SET status='completed' WHERE title='Alpha second' AND project_id=$1::bigint`, f.projectOne.ID); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(f.store)
	projectPath := "/api/v1/projects/" + f.projectOne.ID + "/tasks"
	myPath := "/api/v1/tasks"
	bobToken := f.sessions["bob"].Token
	charlieToken := f.sessions["charlie"].Token
	doraToken := f.sessions["dora"].Token

	get := func(base string, params url.Values, token string) *httptest.ResponseRecorder {
		t.Helper()
		path := base
		if len(params) > 0 {
			path += "?" + params.Encode()
		}
		return call(h, http.MethodGet, path, "", token)
	}

	if response := get(projectPath, url.Values{"label_ids": {f.alpha.ID}}, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous filter: %d %s", response.Code, response.Body.String())
	}
	if response := get(projectPath, url.Values{"label_ids": {f.alpha.ID}}, doraToken); response.Code != http.StatusNotFound {
		t.Fatalf("outsider project filter: %d %s", response.Code, response.Body.String())
	}
	if response := get(myPath, url.Values{"category_id": {f.featureOne.ID}}, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous my tasks filter: %d %s", response.Code, response.Body.String())
	}

	requireHTTPFilterTitles(t, get(projectPath, url.Values{
		"category_id": {f.featureOne.ID}, "label_ids": {f.alpha.ID, f.beta.ID}, "status": {"all"},
	}, charlieToken), "Alpha shared")
	requireHTTPFilterTitles(t, get(projectPath, url.Values{"label_ids": {f.alpha.ID + "," + f.beta.ID}}, bobToken), "Alpha shared", "Delta all")
	requireHTTPFilterTitles(t, get(projectPath, url.Values{"labels": {" " + f.alpha.ID + " , " + f.beta.ID + " "}}, bobToken), "Alpha shared", "Delta all")
	requireHTTPFilterTitles(t, get(projectPath, url.Values{"uncategorized": {"true"}, "unlabeled": {"true"}}, bobToken), "Gamma loose")
	requireHTTPFilterTitles(t, get(projectPath, url.Values{"category_id": {"none"}}, bobToken), "Gamma loose", "Loose gamma")
	requireHTTPFilterTitles(t, get(projectPath, url.Values{"unlabeled": {"true"}, "category_id": {f.featureOne.ID}}, bobToken), "Feature inert")

	first := get(projectPath, url.Values{
		"q": {"alpha"}, "category_id": {f.featureOne.ID}, "status": {"all"}, "sort": {"priority_desc"}, "page": {"1"}, "page_size": {"1"},
	}, bobToken)
	firstPage := decodeHTTPFilterPage(t, first)
	if firstPage.Total != 2 || len(firstPage.Items) != 1 || firstPage.Items[0].Title != "Alpha shared" || firstPage.PageSize != 1 {
		t.Fatalf("first filtered page: %+v", firstPage)
	}
	secondResponse := get(projectPath, url.Values{
		"q": {"alpha"}, "category_id": {f.featureOne.ID}, "status": {"all"}, "sort": {"priority_desc"}, "page": {"2"}, "page_size": {"1"},
	}, bobToken)
	secondPage := decodeHTTPFilterPage(t, secondResponse)
	if secondPage.Total != 2 || len(secondPage.Items) != 1 || secondPage.Items[0].Title != "Alpha second" || secondPage.PageSize != 1 {
		t.Fatalf("second filtered page: %+v", secondPage)
	}

	requireHTTPFilterTitles(t, get(myPath, url.Values{"scope": {"todo"}, "category_id": {f.featureOne.ID}}, bobToken), "Alpha shared", "Feature inert")
	requireHTTPFilterTitles(t, get(myPath, url.Values{"scope": {"todo"}, "label_ids": {f.alpha.ID, f.beta.ID}}, bobToken), "Alpha shared", "Delta all")
	requireHTTPFilterTitles(t, get(myPath, url.Values{"scope": {"todo"}, "uncategorized": {"true"}}, bobToken), "Gamma loose", "Loose gamma", "Second loose")
	requireHTTPFilterTitles(t, get(myPath, url.Values{"scope": {"todo"}, "unlabeled": {"true"}}, bobToken), "Feature inert", "Gamma loose", "Second loose")
	requireHTTPFilterTitles(t, get(myPath, url.Values{"scope": {"todo"}, "category_id": {f.featureTwo.ID}}, bobToken), "Second shared")
	requireHTTPFilterTitles(t, get(myPath, url.Values{"scope": {"todo"}, "project_id": {f.projectTwo.ID}, "label_ids": {f.alpha.ID}}, bobToken))
	requireHTTPFilterTitles(t, get(myPath, url.Values{"scope": {"created"}, "status": {"all"}, "category_id": {f.featureOne.ID}, "label_ids": {f.alpha.ID}}, bobToken), "Alpha second", "Alpha shared")

	tooManyLabels := make([]string, maxTaskFilterLabels+1)
	for i := range tooManyLabels {
		tooManyLabels[i] = strconv.Itoa(i + 1)
	}
	invalidProjectQueries := []url.Values{
		{"category_id": {"abc"}},
		{"category_id": {f.featureOne.ID}, "uncategorized": {"true"}},
		{"label_ids": {f.alpha.ID}, "unlabeled": {"true"}},
		{"label_ids": {f.alpha.ID + ",," + f.beta.ID}},
		{"label_ids": {"0"}},
		{"category_id": {f.featureOne.ID, f.defectOne.ID}},
		{"unlabeled": {"maybe"}},
		{"category_id": {"none"}, "label_ids": {f.alpha.ID}, "unlabeled": {"true"}},
		{"label_ids": {joinFilterIDs(tooManyLabels)}},
	}
	for index, params := range invalidProjectQueries {
		if response := get(projectPath, params, bobToken); response.Code != http.StatusBadRequest {
			t.Fatalf("invalid project query %d (%s): %d %s", index, params.Encode(), response.Code, response.Body.String())
		}
	}
	for index, params := range []url.Values{
		{"scope": {"todo"}, "category_id": {"abc"}},
		{"scope": {"todo"}, "label_ids": {f.alpha.ID}, "unlabeled": {"true"}},
		{"scope": {"todo"}, "uncategorized": {"maybe"}},
	} {
		if response := get(myPath, params, bobToken); response.Code != http.StatusBadRequest {
			t.Fatalf("invalid my-task query %d (%s): %d %s", index, params.Encode(), response.Code, response.Body.String())
		}
	}
}

func joinFilterIDs(ids []string) string {
	result := ""
	for i, id := range ids {
		if i > 0 {
			result += ","
		}
		result += id
	}
	return result
}
