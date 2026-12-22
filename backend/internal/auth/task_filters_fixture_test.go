package auth

import (
	"context"
	"sort"
	"testing"
)

func taskFilterTitles(items []Task) []string {
	titles := make([]string, 0, len(items))
	for _, item := range items {
		titles = append(titles, item.Title)
	}
	sort.Strings(titles)
	return titles
}

func requireTaskFilterTitles(t *testing.T, page TaskPage, err error, want ...string) {
	t.Helper()
	if err != nil {
		t.Fatalf("filter tasks: %v", err)
	}
	got := taskFilterTitles(page.Items)
	sort.Strings(want)
	if len(got) != len(want) || page.Total != len(want) {
		t.Fatalf("filter titles = %v (total %d), want %v", got, page.Total, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("filter titles = %v, want %v", got, want)
		}
	}
}

type taskFilterFixture struct {
	store      *Postgres
	admin      Session
	alice      User
	bob        User
	charlie    User
	dora       User
	sessions   map[string]Session
	projectOne Project
	projectTwo Project
	featureOne ProjectCategory
	defectOne  ProjectCategory
	featureTwo ProjectCategory
	alpha      ProjectLabel
	beta       ProjectLabel
	gamma      ProjectLabel
	sharedTwo  ProjectLabel
}

func setupTaskFilterFixture(t *testing.T) taskFilterFixture {
	t.Helper()
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	first := taskTestProject(t, store, admin, users)
	second, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Second Project", Description: "Same names in another project", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	listDefaults := func(projectID string) map[string]ProjectCategory {
		page, listErr := store.ListProjectCategories(ctx, bob.ID, projectID)
		if listErr != nil {
			t.Fatal(listErr)
		}
		return categoryNames(page.Items)
	}
	categoriesOne, categoriesTwo := listDefaults(first.ID), listDefaults(second.ID)
	featureOne, defectOne := categoriesOne[defaultProjectCategoryNames[0]], categoriesOne[defaultProjectCategoryNames[1]]
	featureTwo := categoriesTwo[defaultProjectCategoryNames[0]]
	if featureOne.ID == "" || defectOne.ID == "" || featureTwo.ID == "" || featureOne.ID == featureTwo.ID {
		t.Fatalf("default categories are not distinct per project: %+v / %+v", categoriesOne, categoriesTwo)
	}
	labels := make(map[string]ProjectLabel)
	for _, name := range []string{"Shared", "Beta", "Gamma"} {
		label, createErr := store.CreateProjectLabel(ctx, alice.ID, first.ID, ProjectLabelInput{Name: name})
		if createErr != nil {
			t.Fatal(createErr)
		}
		labels[name] = label
	}
	sharedTwo, err := store.CreateProjectLabel(ctx, alice.ID, second.ID, ProjectLabelInput{Name: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	if sharedTwo.ID == labels["Shared"].ID || sharedTwo.Name != labels["Shared"].Name {
		t.Fatalf("same-name labels were not scoped by project: %+v / %+v", sharedTwo, labels["Shared"])
	}
	return taskFilterFixture{
		store: store, admin: admin, alice: alice, bob: bob, charlie: charlie, dora: dora, sessions: sessions,
		projectOne: first, projectTwo: second, featureOne: featureOne, defectOne: defectOne, featureTwo: featureTwo,
		alpha: labels["Shared"], beta: labels["Beta"], gamma: labels["Gamma"], sharedTwo: sharedTwo,
	}
}
