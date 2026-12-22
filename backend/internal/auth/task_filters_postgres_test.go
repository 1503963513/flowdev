package auth

import (
	"context"
	"errors"
	"strconv"
	"testing"
)

func TestProjectTaskClassificationFilters(t *testing.T) {
	ctx := context.Background()
	f := setupTaskFilterFixture(t)
	create := func(projectID, title, priority string, category *string, labels []string) Task {
		t.Helper()
		assignee := f.bob.ID
		task, err := f.store.CreateTask(ctx, f.bob.ID, projectID, CreateTaskInput{
			Title: title, Priority: priority, AssigneeID: &assignee, CategoryID: category, LabelIDs: labels,
		})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return task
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

	// Existing status behavior remains: incomplete by default, all when requested.
	result, err := f.store.db.ExecContext(ctx, `UPDATE tasks SET status='completed' WHERE title='Alpha second' AND project_id=$1::bigint`, f.projectOne.ID)
	if err != nil {
		t.Fatal(err)
	}
	if affected, rowsErr := result.RowsAffected(); rowsErr != nil || affected != 1 {
		t.Fatalf("complete fixture task: rows=%d err=%v", affected, rowsErr)
	}

	cases := []struct {
		name   string
		filter TaskFilter
		want   []string
	}{
		{"category excludes completed by default", TaskFilter{CategoryID: f.featureOne.ID}, []string{"Alpha shared", "Feature inert"}},
		{"category with status all", TaskFilter{CategoryID: f.featureOne.ID, Status: "all"}, []string{"Alpha shared", "Alpha second", "Feature inert"}},
		{"single label with status all", TaskFilter{LabelIDs: []string{f.alpha.ID}, Status: "all"}, []string{"Alpha shared", "Alpha second", "Delta all"}},
		{"single label default status", TaskFilter{LabelIDs: []string{f.alpha.ID}}, []string{"Alpha shared", "Delta all"}},
		{"labels require all", TaskFilter{LabelIDs: []string{f.alpha.ID, f.beta.ID}}, []string{"Alpha shared", "Delta all"}},
		{"three labels require all", TaskFilter{LabelIDs: []string{f.alpha.ID, f.beta.ID, f.gamma.ID}}, []string{"Delta all"}},
		{"duplicate labels are normalized", TaskFilter{LabelIDs: []string{f.alpha.ID, " " + f.alpha.ID + " ", f.beta.ID}}, []string{"Alpha shared", "Delta all"}},
		{"uncategorized", TaskFilter{Uncategorized: true}, []string{"Gamma loose", "Loose gamma"}},
		{"category none", TaskFilter{CategoryID: "none"}, []string{"Gamma loose", "Loose gamma"}},
		{"none and boolean agree", TaskFilter{CategoryID: "NONE", Uncategorized: true}, []string{"Gamma loose", "Loose gamma"}},
		{"unlabeled", TaskFilter{Unlabeled: true}, []string{"Gamma loose", "Feature inert"}},
		{"uncategorized and unlabeled", TaskFilter{CategoryID: "none", Unlabeled: true}, []string{"Gamma loose"}},
		{"category with labels", TaskFilter{CategoryID: f.featureOne.ID, LabelIDs: []string{f.alpha.ID}, Status: "all"}, []string{"Alpha shared", "Alpha second"}},
		{"search and category", TaskFilter{Query: "alpha", CategoryID: f.featureOne.ID, Status: "all"}, []string{"Alpha shared", "Alpha second"}},
		{"search excludes taxonomy mismatch", TaskFilter{Query: "gamma", CategoryID: f.featureOne.ID, Status: "all"}, nil},
		{"priority and label", TaskFilter{Priority: taskPriorityUrgent, LabelIDs: []string{f.alpha.ID}}, []string{"Alpha shared", "Delta all"}},
		{"unlabeled and category", TaskFilter{Unlabeled: true, CategoryID: f.featureOne.ID}, []string{"Feature inert"}},
		{"another project's category does not match", TaskFilter{CategoryID: f.featureTwo.ID, Status: "all"}, nil},
		{"another project's label does not match", TaskFilter{LabelIDs: []string{f.sharedTwo.ID}, Status: "all"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, queryErr := f.store.ListProjectTasks(ctx, f.bob.ID, f.projectOne.ID, tc.filter)
			requireTaskFilterTitles(t, page, queryErr, tc.want...)
		})
	}

	firstPage, err := f.store.ListProjectTasks(ctx, f.bob.ID, f.projectOne.ID, TaskFilter{
		Query: "alpha", CategoryID: f.featureOne.ID, Status: "all", Sort: "priority_desc", Page: 1, PageSize: 1,
	})
	if err != nil || firstPage.Total != 2 || len(firstPage.Items) != 1 || firstPage.Items[0].Title != "Alpha shared" || firstPage.PageSize != 1 {
		t.Fatalf("sorted first page: %+v %v", firstPage, err)
	}
	secondPage, err := f.store.ListProjectTasks(ctx, f.bob.ID, f.projectOne.ID, TaskFilter{
		Query: "alpha", CategoryID: f.featureOne.ID, Status: "all", Sort: "priority_desc", Page: 2, PageSize: 1,
	})
	if err != nil || secondPage.Total != 2 || len(secondPage.Items) != 1 || secondPage.Items[0].Title != "Alpha second" {
		t.Fatalf("sorted second page: %+v %v", secondPage, err)
	}

	invalid := []TaskFilter{
		{CategoryID: "not-an-id"},
		{CategoryID: "0"},
		{CategoryID: f.featureOne.ID, Uncategorized: true},
		{LabelIDs: []string{"not-an-id"}},
		{LabelIDs: []string{"0"}},
		{LabelIDs: []string{""}},
		{LabelIDs: []string{f.alpha.ID}, Unlabeled: true},
		{CategoryID: "none", LabelIDs: []string{f.alpha.ID}, Unlabeled: true},
	}
	tooManyLabels := make([]string, maxTaskFilterLabels+1)
	for i := range tooManyLabels {
		tooManyLabels[i] = strconv.Itoa(i + 1)
	}
	invalid = append(invalid, TaskFilter{LabelIDs: tooManyLabels})
	for index, filter := range invalid {
		if _, queryErr := f.store.ListProjectTasks(ctx, f.bob.ID, f.projectOne.ID, filter); !errors.Is(queryErr, ErrInvalidTaskFilter) {
			t.Fatalf("invalid project filter %d: got %v, want ErrInvalidTaskFilter", index, queryErr)
		}
	}
	if _, err = f.store.ListProjectTasks(ctx, f.dora.ID, f.projectOne.ID, TaskFilter{LabelIDs: []string{f.alpha.ID}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider filtered project tasks: %v", err)
	}
	memberPage, err := f.store.ListProjectTasks(ctx, f.charlie.ID, f.projectOne.ID, TaskFilter{LabelIDs: []string{f.alpha.ID, f.beta.ID}})
	requireTaskFilterTitles(t, memberPage, err, "Alpha shared", "Delta all")
}
