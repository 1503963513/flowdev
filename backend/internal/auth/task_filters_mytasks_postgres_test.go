package auth

import (
	"context"
	"errors"
	"testing"
)

func TestMyTaskClassificationFiltersAcrossProjects(t *testing.T) {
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

	cases := []struct {
		name   string
		filter MyTaskFilter
		want   []string
	}{
		{"project category across todo", MyTaskFilter{Scope: "todo", CategoryID: f.featureOne.ID}, []string{"Alpha shared", "Feature inert"}},
		{"same-named category in second project", MyTaskFilter{Scope: "todo", CategoryID: f.featureTwo.ID}, []string{"Second shared"}},
		{"cross-project single label", MyTaskFilter{Scope: "todo", LabelIDs: []string{f.alpha.ID}}, []string{"Alpha shared", "Delta all"}},
		{"cross-project labels require all", MyTaskFilter{Scope: "todo", LabelIDs: []string{f.alpha.ID, f.beta.ID}}, []string{"Alpha shared", "Delta all"}},
		{"cross-project three labels require all", MyTaskFilter{Scope: "todo", LabelIDs: []string{f.alpha.ID, f.beta.ID, f.gamma.ID}}, []string{"Delta all"}},
		{"same-named label in second project", MyTaskFilter{Scope: "todo", LabelIDs: []string{f.sharedTwo.ID}}, []string{"Second shared"}},
		{"cross-project label ids cannot match different projects", MyTaskFilter{Scope: "todo", LabelIDs: []string{f.alpha.ID, f.sharedTwo.ID}}, nil},
		{"uncategorized spans projects", MyTaskFilter{Scope: "todo", Uncategorized: true}, []string{"Gamma loose", "Second loose", "Loose gamma"}},
		{"category none spans projects", MyTaskFilter{Scope: "todo", CategoryID: "none"}, []string{"Gamma loose", "Second loose", "Loose gamma"}},
		{"unlabeled spans projects", MyTaskFilter{Scope: "todo", Unlabeled: true}, []string{"Feature inert", "Gamma loose", "Second loose"}},
		{"unlabeled and category", MyTaskFilter{Scope: "todo", Unlabeled: true, CategoryID: f.defectOne.ID}, nil},
		{"search and classification", MyTaskFilter{Scope: "todo", Query: "second", ProjectID: f.projectTwo.ID, Unlabeled: true}, []string{"Second loose"}},
		{"priority and multi-label", MyTaskFilter{Scope: "todo", Priority: taskPriorityUrgent, LabelIDs: []string{f.alpha.ID, f.beta.ID}}, []string{"Alpha shared", "Delta all"}},
		{"project and taxonomy combine", MyTaskFilter{Scope: "todo", ProjectID: f.projectTwo.ID, LabelIDs: []string{f.alpha.ID}}, nil},
		{"created scope includes completed", MyTaskFilter{Scope: "created", Status: "all", CategoryID: f.featureOne.ID, LabelIDs: []string{f.alpha.ID}}, []string{"Alpha second", "Alpha shared"}},
		{"created scope search", MyTaskFilter{Scope: "created", Query: "second loose"}, []string{"Second loose"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, queryErr := f.store.ListMyTasks(ctx, f.bob.ID, tc.filter)
			requireTaskFilterTitles(t, page, queryErr, tc.want...)
		})
	}

	// Completed assignee work is excluded by the todo scope even when status=all;
	// the created scope still sees it. Other people and non-members receive no rows.
	completed, err := f.store.ListMyTasks(ctx, f.bob.ID, MyTaskFilter{Scope: "todo", Status: "all", LabelIDs: []string{f.alpha.ID}})
	requireTaskFilterTitles(t, completed, err, "Alpha shared", "Delta all")
	for _, actorID := range []string{f.dora.ID, f.charlie.ID, f.admin.User.ID} {
		other, otherErr := f.store.ListMyTasks(ctx, actorID, MyTaskFilter{Scope: "todo", LabelIDs: []string{f.alpha.ID}})
		requireTaskFilterTitles(t, other, otherErr)
		other, otherErr = f.store.ListMyTasks(ctx, actorID, MyTaskFilter{Scope: "todo", Unlabeled: true})
		requireTaskFilterTitles(t, other, otherErr)
	}

	firstPage, err := f.store.ListMyTasks(ctx, f.bob.ID, MyTaskFilter{
		Scope: "todo", CategoryID: f.featureOne.ID, Sort: "priority_desc", Page: 1, PageSize: 1,
	})
	if err != nil || firstPage.Total != 2 || len(firstPage.Items) != 1 || firstPage.Items[0].Title != "Alpha shared" {
		t.Fatalf("my tasks first sorted page: %+v %v", firstPage, err)
	}
	secondPage, err := f.store.ListMyTasks(ctx, f.bob.ID, MyTaskFilter{
		Scope: "todo", CategoryID: f.featureOne.ID, Sort: "priority_desc", Page: 2, PageSize: 1,
	})
	if err != nil || secondPage.Total != 2 || len(secondPage.Items) != 1 || secondPage.Items[0].Title != "Feature inert" {
		t.Fatalf("my tasks second sorted page: %+v %v", secondPage, err)
	}

	for _, filter := range []MyTaskFilter{
		{Scope: "todo", CategoryID: "bad"},
		{Scope: "todo", CategoryID: f.featureOne.ID, Uncategorized: true},
		{Scope: "todo", LabelIDs: []string{"bad"}},
		{Scope: "todo", LabelIDs: []string{f.alpha.ID}, Unlabeled: true},
	} {
		if _, queryErr := f.store.ListMyTasks(ctx, f.bob.ID, filter); !errors.Is(queryErr, ErrInvalidTaskFilter) {
			t.Fatalf("invalid my-task filter %+v: got %v", filter, queryErr)
		}
	}
}
