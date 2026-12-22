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

func requireChecklistTemplateValidation(t *testing.T, err error, field string) {
	t.Helper()
	var validation *ValidationErrors
	if !errors.As(err, &validation) {
		t.Fatalf("expected validation for %s, got %v", field, err)
	}
	for _, item := range validation.Errors {
		if item.Field == field {
			return
		}
	}
	t.Fatalf("validation did not mention %s: %+v", field, validation.Errors)
}

func checklistTemplateByTitle(t *testing.T, page ChecklistTemplatePage, title string) ChecklistTemplate {
	t.Helper()
	for _, template := range page.Items {
		if template.Title == title {
			return template
		}
	}
	t.Fatalf("template %q not found in %+v", title, page.Items)
	return ChecklistTemplate{}
}

func checklistTemplateItemTitles(template ChecklistTemplate) []string {
	names := make([]string, 0, len(template.Items))
	for _, item := range template.Items {
		names = append(names, item.Title)
	}
	return names
}

func TestChecklistTemplateSeedingIsIdempotentAndPreservesAdministratorChanges(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	adminID := admin.User.ID

	initial, err := store.ListSystemChecklistTemplates(ctx, users["bob"].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(initial.Items) != 4 {
		t.Fatalf("expected four seeded system templates: %+v", initial.Items)
	}
	wantTitles := []string{"开发团队", "设计团队", "人事团队", "行政团队"}
	wantItems := [][]string{
		{"明确需求", "完成开发", "自测通过", "代码审查", "更新相关文档"},
		{"明确需求", "完成设计", "内部评审", "交付设计资源"},
		{"确认需求", "准备材料", "完成办理", "归档记录"},
		{"确认事项", "准备资源", "执行事项", "验收并归档"},
	}
	byTitle := map[string]ChecklistTemplate{}
	for i, template := range initial.Items {
		if template.Title != wantTitles[i] || template.Scope != checklistTemplateScopeSystem || template.ProjectID != nil || template.Version != 1 {
			t.Fatalf("seeded template %d shape: %+v", i, template)
		}
		if got := strings.Join(checklistTemplateItemTitles(template), "|"); got != strings.Join(wantItems[i], "|") {
			t.Fatalf("seeded items for %s = %s", template.Title, got)
		}
		for position, item := range template.Items {
			if item.Position != position || item.TemplateID != template.ID {
				t.Fatalf("seed item order/ownership: %+v", item)
			}
		}
		byTitle[template.Title] = template
	}

	dev := byTitle["开发团队"]
	design := byTitle["设计团队"]
	updated, err := store.UpdateSystemChecklistTemplate(ctx, adminID, dev.ID, UpdateChecklistTemplateInput{Title: "研发交付", Version: dev.Version})
	if err != nil || updated.Title != "研发交付" || updated.Version != 2 {
		t.Fatalf("rename system template: %+v %v", updated, err)
	}
	firstItem := updated.Items[0]
	updated, err = store.UpdateSystemChecklistTemplateItem(ctx, adminID, updated.ID, firstItem.ID, UpdateChecklistTemplateItemInput{Title: "明确验收标准", Version: updated.Version})
	if err != nil || updated.Version != 3 || updated.Items[0].Title != "明确验收标准" {
		t.Fatalf("rename system template item: %+v %v", updated, err)
	}
	secondItem := updated.Items[1]
	updated, err = store.DeleteSystemChecklistTemplateItem(ctx, adminID, updated.ID, secondItem.ID, updated.Version)
	if err != nil || updated.Version != 4 || len(updated.Items) != 4 {
		t.Fatalf("delete system template item: %+v %v", updated, err)
	}
	updated, err = store.CreateSystemChecklistTemplateItem(ctx, adminID, updated.ID, CreateChecklistTemplateItemInput{Title: "发布复盘", Version: updated.Version})
	if err != nil || updated.Version != 5 || len(updated.Items) != 5 || updated.Items[len(updated.Items)-1].Title != "发布复盘" {
		t.Fatalf("append system template item: %+v %v", updated, err)
	}
	custom, err := store.CreateSystemChecklistTemplate(ctx, adminID, CreateChecklistTemplateInput{Title: "通用交付"})
	if err != nil || custom.Title != "通用交付" {
		t.Fatalf("create custom system template: %+v %v", custom, err)
	}
	if err = store.DeleteSystemChecklistTemplate(ctx, adminID, design.ID, design.Version); err != nil {
		t.Fatalf("delete system preset: %v", err)
	}

	if err = store.Initialize(ctx, "ignored user", "ignored password"); err != nil {
		t.Fatalf("repeat initialize: %v", err)
	}
	after, err := store.ListSystemChecklistTemplates(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Items) != 4 {
		t.Fatalf("reseeding revived deleted preset or duplicated templates: %+v", after.Items)
	}
	persisted := checklistTemplateByTitle(t, after, "研发交付")
	if persisted.ID != dev.ID || persisted.Version != updated.Version {
		t.Fatalf("reseeding replaced or versioned existing template: %+v", persisted)
	}
	if got := strings.Join(checklistTemplateItemTitles(persisted), "|"); got != "明确验收标准|自测通过|代码审查|更新相关文档|发布复盘" {
		t.Fatalf("administrator item edits were overwritten: %s", got)
	}
	checklistTemplateByTitle(t, after, "通用交付")
	for _, template := range after.Items {
		if template.ID == design.ID || template.Title == "设计团队" {
			t.Fatalf("deleted preset was revived: %+v", template)
		}
	}

	// A missing legacy preset is filled in while existing edits remain intact.
	if _, err = store.db.ExecContext(ctx, `UPDATE checklist_templates SET deleted_at=NULL WHERE system_key='design' AND deleted_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	_, _ = store.GetSystemChecklistTemplate(ctx, adminID, design.ID)
	if err = store.Initialize(ctx, "ignored user", "ignored password"); err != nil {
		t.Fatal(err)
	}
	final, err := store.ListSystemChecklistTemplates(ctx, adminID)
	if err != nil || len(final.Items) != 5 {
		t.Fatalf("idempotent restore list: %+v %v", final, err)
	}
	if got := checklistTemplateByTitle(t, final, "研发交付"); len(got.Items) != 5 {
		t.Fatalf("second initialize overwrote modified items: %+v", got.Items)
	}
}

func TestProjectChecklistTemplatePermissionsMaintenanceAndIsolation(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, dora := users["alice"], users["bob"], users["dora"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Template Project", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Other Template Project", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ListProjectChecklistTemplates(ctx, dora.ID, project.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider listed project templates: %v", err)
	}
	if _, err = store.ListSystemChecklistTemplates(ctx, users["charlie"].ID); err != nil {
		t.Fatalf("authenticated user cannot read company system templates: %v", err)
	}

	systems, err := store.ListSystemChecklistTemplates(ctx, admin.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	dev := checklistTemplateByTitle(t, systems, "开发团队")
	for _, actor := range []string{bob.ID, alice.ID} {
		if _, err = store.CreateSystemChecklistTemplate(ctx, actor, CreateChecklistTemplateInput{Title: "No"}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("non-system-admin created system template: %v", err)
		}
		if _, err = store.UpdateSystemChecklistTemplate(ctx, actor, dev.ID, UpdateChecklistTemplateInput{Title: "No", Version: dev.Version}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("non-system-admin changed system template: %v", err)
		}
		if err = store.DeleteSystemChecklistTemplate(ctx, actor, dev.ID, dev.Version); !errors.Is(err, ErrForbidden) {
			t.Fatalf("non-system-admin deleted system template: %v", err)
		}
	}
	if _, err = store.UpdateSystemChecklistTemplate(ctx, admin.User.ID, dev.ID, UpdateChecklistTemplateInput{Title: "No", Version: dev.Version + 10}); !errors.Is(err, ErrChecklistTemplateConflict) {
		t.Fatalf("stale system template edit: %v", err)
	}

	if _, err = store.CreateProjectChecklistTemplate(ctx, bob.ID, project.ID, CreateChecklistTemplateInput{Title: "No"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member created project template: %v", err)
	}
	if _, err = store.CreateProjectChecklistTemplate(ctx, dora.ID, project.ID, CreateChecklistTemplateInput{Title: "No"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider created project template: %v", err)
	}
	template, err := store.CreateProjectChecklistTemplate(ctx, alice.ID, project.ID, CreateChecklistTemplateInput{Title: "  发布复核  "})
	if err != nil || template.Title != "发布复核" || template.Scope != checklistTemplateScopeProject || template.ProjectID == nil || *template.ProjectID != project.ID || template.Version != 1 {
		t.Fatalf("create project template: %+v %v", template, err)
	}
	if _, err = store.CreateProjectChecklistTemplate(ctx, alice.ID, project.ID, CreateChecklistTemplateInput{Title: " \n "}); err == nil {
		t.Fatal("accepted blank template title")
	} else {
		requireChecklistTemplateValidation(t, err, "title")
	}
	if _, err = store.GetProjectChecklistTemplate(ctx, bob.ID, other.ID, template.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("project template leaked into another project: %v", err)
	}
	visible, err := store.ListProjectChecklistTemplates(ctx, bob.ID, project.ID)
	if err != nil || len(visible.Items) != 1 || visible.Items[0].ID != template.ID {
		t.Fatalf("member list project templates: %+v %v", visible, err)
	}
	if _, err = store.UpdateProjectChecklistTemplate(ctx, bob.ID, project.ID, template.ID, UpdateChecklistTemplateInput{Title: "No", Version: template.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member renamed project template: %v", err)
	}

	// Item creation, rename, ordering, and deletion advance the template version.
	if _, err = store.CreateProjectChecklistTemplateItem(ctx, alice.ID, project.ID, template.ID, CreateChecklistTemplateItemInput{Title: "检查构建", Version: 0}); err == nil {
		t.Fatal("accepted invalid template version")
	} else {
		requireChecklistTemplateValidation(t, err, "version")
	}
	template, err = store.CreateProjectChecklistTemplateItem(ctx, alice.ID, project.ID, template.ID, CreateChecklistTemplateItemInput{Title: "检查构建", Version: 1})
	if err != nil || template.Version != 2 || len(template.Items) != 1 {
		t.Fatalf("add first item: %+v %v", template, err)
	}
	first := template.Items[0]
	template, err = store.CreateProjectChecklistTemplateItem(ctx, alice.ID, project.ID, template.ID, CreateChecklistTemplateItemInput{Title: "确认发布", Version: template.Version})
	if err != nil || template.Version != 3 || len(template.Items) != 2 {
		t.Fatalf("add second item: %+v %v", template, err)
	}
	second := template.Items[1]
	if _, err = store.UpdateProjectChecklistTemplateItem(ctx, alice.ID, project.ID, template.ID, first.ID, UpdateChecklistTemplateItemInput{Title: "No", Version: 2}); !errors.Is(err, ErrChecklistTemplateConflict) {
		t.Fatalf("stale item update: %v", err)
	}
	template, err = store.UpdateProjectChecklistTemplateItem(ctx, alice.ID, project.ID, template.ID, first.ID, UpdateChecklistTemplateItemInput{Title: "检查构建产物", Version: template.Version})
	if err != nil || template.Version != 4 || template.Items[0].Title != "检查构建产物" {
		t.Fatalf("rename item: %+v %v", template, err)
	}
	if _, err = store.ReorderProjectChecklistTemplateItems(ctx, alice.ID, project.ID, template.ID, ReorderChecklistTemplateItemsInput{ItemIDs: []string{first.ID}, Version: template.Version}); err == nil {
		t.Fatal("accepted incomplete item order")
	} else {
		requireChecklistTemplateValidation(t, err, "item_ids")
	}
	if _, err = store.ReorderProjectChecklistTemplateItems(ctx, bob.ID, project.ID, template.ID, ReorderChecklistTemplateItemsInput{ItemIDs: []string{second.ID, first.ID}, Version: template.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member reordered template: %v", err)
	}
	template, err = store.ReorderProjectChecklistTemplateItems(ctx, alice.ID, project.ID, template.ID, ReorderChecklistTemplateItemsInput{ItemIDs: []string{second.ID, first.ID}, Version: template.Version})
	if err != nil || template.Version != 5 || template.Items[0].ID != second.ID || template.Items[0].Position != 0 || template.Items[1].ID != first.ID || template.Items[1].Position != 1 {
		t.Fatalf("reorder items: %+v %v", template, err)
	}
	template, err = store.DeleteProjectChecklistTemplateItem(ctx, alice.ID, project.ID, template.ID, second.ID, template.Version)
	if err != nil || template.Version != 6 || len(template.Items) != 1 || template.Items[0].ID != first.ID || template.Items[0].Position != 0 {
		t.Fatalf("delete item and compact positions: %+v %v", template, err)
	}
	template, err = store.UpdateProjectChecklistTemplate(ctx, alice.ID, project.ID, template.ID, UpdateChecklistTemplateInput{Title: "上线复核", Version: template.Version})
	if err != nil || template.Version != 7 || template.Title != "上线复核" {
		t.Fatalf("rename project template: %+v %v", template, err)
	}
	if err = store.DeleteProjectChecklistTemplate(ctx, alice.ID, project.ID, template.ID, 6); !errors.Is(err, ErrChecklistTemplateConflict) {
		t.Fatalf("stale template deletion: %v", err)
	}
	if err = store.DeleteProjectChecklistTemplate(ctx, alice.ID, project.ID, template.ID, template.Version); err != nil {
		t.Fatalf("delete project template: %v", err)
	}
	if _, err = store.GetProjectChecklistTemplate(ctx, alice.ID, project.ID, template.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted template still readable: %v", err)
	}
	if list, listErr := store.ListProjectChecklistTemplates(ctx, alice.ID, project.ID); listErr != nil || len(list.Items) != 0 {
		t.Fatalf("deleted template still listed: %+v %v", list, listErr)
	}
}

func TestChecklistTemplateCopyApplyIndependenceAndConcurrentUse(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Delivery", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID, charlie.ID, dora.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "Other Delivery", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	systems, err := store.ListSystemChecklistTemplates(ctx, admin.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	dev := checklistTemplateByTitle(t, systems, "开发团队")
	if _, err = store.CopySystemChecklistTemplateToProject(ctx, bob.ID, project.ID, dev.ID, CopyChecklistTemplateInput{Version: dev.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member copied system template: %v", err)
	}
	if _, err = store.CopySystemChecklistTemplateToProject(ctx, dora.ID, project.ID, dev.ID, CopyChecklistTemplateInput{Version: dev.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member copied system template: %v", err)
	}
	copied, err := store.CopySystemChecklistTemplateToProject(ctx, alice.ID, project.ID, dev.ID, CopyChecklistTemplateInput{Version: dev.Version, Title: " 研发发布检查 "})
	if err != nil || copied.Title != "研发发布检查" || copied.Scope != checklistTemplateScopeProject || copied.Version != 1 || len(copied.Items) != len(dev.Items) || copied.ProjectID == nil || *copied.ProjectID != project.ID {
		t.Fatalf("copy system template: %+v %v", copied, err)
	}
	if got, want := strings.Join(checklistTemplateItemTitles(copied), "|"), strings.Join(checklistTemplateItemTitles(dev), "|"); got != want {
		t.Fatalf("copied items = %s, want %s", got, want)
	}
	if copied.ID == dev.ID || copied.Items[0].TemplateID != copied.ID || copied.Items[0].ID == dev.Items[0].ID {
		t.Fatalf("copy shares identity with source: %+v", copied)
	}

	// Mutating or deleting the source must not affect the copied project template.
	devRenamed, err := store.UpdateSystemChecklistTemplate(ctx, admin.User.ID, dev.ID, UpdateChecklistTemplateInput{Title: "开发团队新版", Version: dev.Version})
	if err != nil {
		t.Fatal(err)
	}
	devRenamed, err = store.UpdateSystemChecklistTemplateItem(ctx, admin.User.ID, dev.ID, devRenamed.Items[0].ID, UpdateChecklistTemplateItemInput{Title: "系统改了条目", Version: devRenamed.Version})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.DeleteSystemChecklistTemplate(ctx, admin.User.ID, dev.ID, devRenamed.Version); err != nil {
		t.Fatal(err)
	}
	retained, err := store.GetProjectChecklistTemplate(ctx, bob.ID, project.ID, copied.ID)
	if err != nil || retained.Title != "研发发布检查" || retained.Items[0].Title != dev.Items[0].Title || len(retained.Items) != 5 {
		t.Fatalf("source mutation/deletion leaked into project copy: %+v %v", retained, err)
	}

	task, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "发布任务", Description: "验证模板副本"})
	if err != nil {
		t.Fatal(err)
	}
	otherTemplate, err := store.CreateProjectChecklistTemplate(ctx, alice.ID, other.ID, CreateChecklistTemplateInput{Title: "其他项目模板"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ApplyChecklistTemplateToTask(ctx, bob.ID, task.ID, ApplyChecklistTemplateInput{TemplateID: otherTemplate.ID, Scope: "project", Version: otherTemplate.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("applied another project's template: %v", err)
	}
	if _, err = store.ApplyChecklistTemplateToTask(ctx, charlie.ID, task.ID, ApplyChecklistTemplateInput{TemplateID: copied.ID, Scope: "project", Version: copied.Version}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-editor applied project template: %v", err)
	}
	if _, err = store.ApplyChecklistTemplateToTask(ctx, bob.ID, task.ID, ApplyChecklistTemplateInput{TemplateID: copied.ID, Scope: "unknown", Version: copied.Version}); err == nil {
		t.Fatal("accepted invalid template scope")
	} else {
		requireChecklistTemplateValidation(t, err, "template_scope")
	}

	// Concurrent applications on one task are serialized by the task lock.
	var wg sync.WaitGroup
	results := make([]TaskChecklist, 2)
	errs := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = store.ApplyChecklistTemplateToTask(ctx, bob.ID, task.ID, ApplyChecklistTemplateInput{TemplateID: copied.ID, Scope: "project", Version: copied.Version})
		}(i)
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil || results[i].Title != copied.Title || len(results[i].Items) != len(copied.Items) || results[i].Progress.Completed != 0 || results[i].Progress.Total != len(copied.Items) {
			t.Fatalf("concurrent apply %d: %+v %v", i, results[i], errs[i])
		}
		for _, item := range results[i].Items {
			if item.Completed || item.OperatedBy.ID != bob.ID || item.Position < 0 {
				t.Fatalf("applied item snapshot/operator: %+v", item)
			}
		}
	}
	if results[0].ID == results[1].ID || results[0].Position == results[1].Position {
		t.Fatalf("repeated apply did not create independent positions: %+v / %+v", results[0], results[1])
	}
	firstChecklist, secondChecklist := results[0], results[1]
	completed := true
	firstChecklist, err = store.UpdateTaskChecklistItem(ctx, bob.ID, task.ID, firstChecklist.ID, firstChecklist.Items[0].ID, UpdateChecklistItemInput{Completed: &completed, Version: firstChecklist.Version})
	if err != nil || firstChecklist.Progress.Completed != 1 {
		t.Fatalf("toggle applied checklist item: %+v %v", firstChecklist, err)
	}
	secondAfter, err := store.GetTask(ctx, bob.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.ListTaskChecklists(ctx, bob.ID, task.ID)
	if err != nil || len(stored.Items) != 2 {
		t.Fatalf("task checklists after apply: %+v %v", stored, err)
	}
	for _, list := range stored.Items {
		if list.ID == secondChecklist.ID && list.Progress.Completed != 0 {
			t.Fatalf("editing one applied copy changed another: %+v", stored.Items)
		}
	}
	_ = secondAfter

	// Editing or deleting the project template must not alter existing task copies.
	retained, err = store.UpdateProjectChecklistTemplateItem(ctx, alice.ID, project.ID, copied.ID, copied.Items[0].ID, UpdateChecklistTemplateItemInput{Title: "模板后续修改", Version: retained.Version})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.DeleteProjectChecklistTemplate(ctx, alice.ID, project.ID, copied.ID, retained.Version); err != nil {
		t.Fatal(err)
	}
	afterTemplateDeleted, err := store.ListTaskChecklists(ctx, bob.ID, task.ID)
	if err != nil || len(afterTemplateDeleted.Items) != 2 {
		t.Fatalf("template deletion changed task lists: %+v %v", afterTemplateDeleted, err)
	}
	byID := map[string]TaskChecklist{}
	for _, list := range afterTemplateDeleted.Items {
		byID[list.ID] = list
	}
	if got := byID[firstChecklist.ID]; got.Progress.Completed != 1 || got.Items[0].Title != copied.Items[0].Title {
		t.Fatalf("template edit leaked into applied checklist: %+v", got)
	}
	if got := byID[secondChecklist.ID]; got.Progress.Completed != 0 || got.Items[0].Title != copied.Items[0].Title || len(got.Items) != len(copied.Items) {
		t.Fatalf("second applied copy changed: %+v", got)
	}

	// A task with its own template and a system template can keep applying independently.
	if err := store.DeleteProjectChecklistTemplate(ctx, alice.ID, other.ID, otherTemplate.ID, otherTemplate.Version); err != nil {
		t.Fatal(err)
	}
	design := checklistTemplateByTitle(t, systems, "设计团队")
	appliedSystem, err := store.ApplyChecklistTemplateToTask(ctx, bob.ID, task.ID, ApplyChecklistTemplateInput{TemplateID: design.ID, Scope: "system", Version: design.Version})
	if err != nil || appliedSystem.Title != "设计团队" || len(appliedSystem.Items) != 4 {
		t.Fatalf("apply system template: %+v %v", appliedSystem, err)
	}
}

func TestChecklistTemplateClosedArchivedAndHTTPContracts(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	alice, bob := users["alice"], users["bob"]
	project, err := store.CreateProject(ctx, admin.User.ID, CreateProjectInput{
		Name: "HTTP Templates", AdminIDs: []string{alice.ID}, MemberIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store)
	if w := call(h, "GET", "/api/v1/checklist-templates", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated system templates status: %d", w.Code)
	}
	w := call(h, "GET", "/api/v1/checklist-templates", "", sessions["bob"].Token)
	var systemPage ChecklistTemplatePage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &systemPage) != nil || len(systemPage.Items) != 4 {
		t.Fatalf("HTTP system templates: %d %s", w.Code, w.Body.String())
	}
	if w = call(h, "POST", "/api/v1/checklist-templates", `{"title":"Forbidden"}`, sessions["alice"].Token); w.Code != http.StatusForbidden {
		t.Fatalf("project admin created system template over HTTP: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/checklist-templates", `{"title":"安全复核"}`, admin.Token)
	var custom ChecklistTemplate
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &custom) != nil || custom.Title != "安全复核" || custom.Version != 1 {
		t.Fatalf("HTTP create system template: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/checklist-templates/"+custom.ID+"/items", `{"title":"核对权限","version":1}`, admin.Token)
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &custom) != nil || custom.Version != 2 || len(custom.Items) != 1 {
		t.Fatalf("HTTP add system template item: %d %s", w.Code, w.Body.String())
	}
	item := custom.Items[0]
	w = call(h, "PATCH", "/api/v1/checklist-templates/"+custom.ID+"/items/"+item.ID, `{"title":"核对访问权限","version":2}`, admin.Token)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &custom) != nil || custom.Version != 3 || custom.Items[0].Title != "核对访问权限" {
		t.Fatalf("HTTP rename system template item: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "PATCH", "/api/v1/checklist-templates/"+custom.ID+"/items/"+item.ID, `{"title":"No","version":2}`, admin.Token)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "checklist_template_conflict") {
		t.Fatalf("HTTP stale template item update: %d %s", w.Code, w.Body.String())
	}
	if w = call(h, "DELETE", "/api/v1/checklist-templates/"+custom.ID+"/items/"+item.ID+"?version=3", "", admin.Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP template item delete without confirmation: %d %s", w.Code, w.Body.String())
	}
	if w = call(h, "DELETE", "/api/v1/checklist-templates/"+custom.ID+"/items/"+item.ID+"?version=2&confirmed=true", "", admin.Token); w.Code != http.StatusConflict {
		t.Fatalf("HTTP template item delete with stale version: %d %s", w.Code, w.Body.String())
	}

	// Bulk create/update is the contract used by the template editor.
	w = call(h, "POST", "/api/v1/checklist-templates", `{"title":"批量模板","items":["步骤甲","步骤乙"]}`, admin.Token)
	var bulk ChecklistTemplate
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &bulk) != nil || bulk.Version != 1 || len(bulk.Items) != 2 || bulk.Items[0].Title != "步骤甲" || bulk.Items[1].Title != "步骤乙" || bulk.Items[1].Position != 1 {
		t.Fatalf("HTTP bulk create template: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "PATCH", "/api/v1/checklist-templates/"+bulk.ID, `{"title":"批量模板新版","items":["步骤乙","步骤丙","步骤丁"],"version":1}`, admin.Token)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &bulk) != nil || bulk.Title != "批量模板新版" || bulk.Version != 2 || len(bulk.Items) != 3 || bulk.Items[0].Title != "步骤乙" || bulk.Items[1].Title != "步骤丙" || bulk.Items[2].Title != "步骤丁" {
		t.Fatalf("HTTP bulk update template: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "PATCH", "/api/v1/checklist-templates/"+bulk.ID, `{"title":"过期写入","items":[],"version":1}`, admin.Token)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "checklist_template_conflict") {
		t.Fatalf("HTTP stale bulk update: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "PATCH", "/api/v1/checklist-templates/"+bulk.ID, `{"title":"无效条目","items":["有效"," "],"version":2}`, admin.Token)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP invalid template items: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "PATCH", "/api/v1/checklist-templates/"+bulk.ID, `{"title":"清空条目","items":[],"version":2}`, admin.Token)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &bulk) != nil || bulk.Version != 3 || len(bulk.Items) != 0 {
		t.Fatalf("HTTP clear template items: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/projects/"+project.ID+"/checklist-templates", `{"title":"项目发布"}`, sessions["bob"].Token)
	if w.Code != http.StatusForbidden {
		t.Fatalf("HTTP member created project template: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/projects/"+project.ID+"/checklist-templates/copy", `{"template_id":"`+systemPage.Items[0].ID+`","version":2}`, sessions["alice"].Token)
	if w.Code != http.StatusConflict {
		t.Fatalf("HTTP stale system template copy: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/projects/"+project.ID+"/checklist-templates/copy", `{"template_id":"`+systemPage.Items[0].ID+`","version":`+jsonNumber(systemPage.Items[0].Version)+`}`, sessions["alice"].Token)
	var copied ChecklistTemplate
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &copied) != nil || copied.Scope != "project" || len(copied.Items) != 5 {
		t.Fatalf("HTTP copy system template: %d %s", w.Code, w.Body.String())
	}
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/checklist-templates/copy", `{"template_id":"`+systemPage.Items[0].ID+`","version":`+jsonNumber(systemPage.Items[0].Version)+`,"title":"复制副本"}`, admin.Token); w.Code != http.StatusCreated {
		t.Fatalf("HTTP system admin copy alias: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "GET", "/api/v1/projects/"+project.ID+"/checklist-templates", "", sessions["bob"].Token)
	var projectPage ChecklistTemplatePage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &projectPage) != nil || len(projectPage.Items) != 2 {
		t.Fatalf("HTTP project templates list: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "PATCH", "/api/v1/projects/"+project.ID+"/checklist-templates/"+copied.ID, `{"title":"项目发布新版","version":1}`, sessions["alice"].Token)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &copied) != nil || copied.Version != 2 {
		t.Fatalf("HTTP rename project template: %d %s", w.Code, w.Body.String())
	}
	if w = call(h, "DELETE", "/api/v1/projects/"+project.ID+"/checklist-templates/"+copied.ID+"?version=2", "", sessions["alice"].Token); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("HTTP delete project template without confirmation: %d %s", w.Code, w.Body.String())
	}
	task, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "HTTP应用"})
	if err != nil {
		t.Fatal(err)
	}
	w = call(h, "GET", "/api/v1/tasks/"+task.ID+"/checklist-templates", "", sessions["bob"].Token)
	var available ChecklistTemplatePage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &available) != nil || len(available.Items) != 8 {
		t.Fatalf("HTTP available templates for task: %d %s", w.Code, w.Body.String())
	}
	projectCount, systemCount := 0, 0
	for _, candidate := range available.Items {
		if candidate.Scope == "project" {
			projectCount++
			if candidate.ProjectID == nil || *candidate.ProjectID != project.ID {
				t.Fatalf("task templates included another project: %+v", candidate)
			}
		} else if candidate.Scope == "system" {
			systemCount++
		}
	}
	if projectCount != 2 || systemCount != 6 {
		t.Fatalf("task available template scopes: project=%d system=%d", projectCount, systemCount)
	}
	if w = call(h, "GET", "/api/v1/tasks/"+task.ID+"/checklist-templates", "", sessions["dora"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("non-member listed task templates: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/checklists/apply-template", `{"template_id":"`+copied.ID+`","template_scope":"project","version":1}`, sessions["bob"].Token)
	if w.Code != http.StatusConflict {
		t.Fatalf("HTTP stale template apply: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/checklists/apply-template", `{"template_id":"`+copied.ID+`","template_scope":"project","version":`+jsonNumber(copied.Version)+`}`, sessions["bob"].Token)
	var applied TaskChecklist
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &applied) != nil || applied.Title != "项目发布新版" || len(applied.Items) != 5 {
		t.Fatalf("HTTP apply template: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "POST", "/api/v1/tasks/"+task.ID+"/checklists/from-template", `{"template_id":"`+systemPage.Items[0].ID+`","template_scope":"system","version":`+jsonNumber(systemPage.Items[0].Version)+`}`, sessions["bob"].Token)
	if w.Code != http.StatusCreated {
		t.Fatalf("HTTP apply system template alias: %d %s", w.Code, w.Body.String())
	}
	if w = call(h, "DELETE", "/api/v1/projects/"+project.ID+"/checklist-templates/"+copied.ID+"?version=2&confirmed=true", "", sessions["alice"].Token); w.Code != http.StatusNoContent {
		t.Fatalf("HTTP confirmed template deletion: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "GET", "/api/v1/tasks/"+task.ID+"/checklists", "", sessions["bob"].Token)
	var taskPage TaskChecklistPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &taskPage) != nil || len(taskPage.Items) != 2 || taskPage.Items[0].Title != "项目发布新版" {
		t.Fatalf("HTTP applied copies survived template deletion: %d %s", w.Code, w.Body.String())
	}

	// Completed tasks keep their lists but cannot apply further templates.
	if _, err = store.db.ExecContext(ctx, `UPDATE tasks SET status='completed' WHERE id=$1::bigint`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ApplyChecklistTemplateToTask(ctx, alice.ID, task.ID, ApplyChecklistTemplateInput{TemplateID: systemPage.Items[0].ID, Scope: "system", Version: systemPage.Items[0].Version}); !errors.Is(err, ErrInvalidTaskTransition) {
		t.Fatalf("applied to closed task: %v", err)
	}
	// Archived projects remain readable but templates and tasks are read-only.
	archivedTemplate, err := store.CreateProjectChecklistTemplate(ctx, alice.ID, project.ID, CreateChecklistTemplateInput{Title: "归档前模板"})
	if err != nil {
		t.Fatal(err)
	}
	archivedTask, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "归档前任务"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.GetProjectChecklistTemplate(ctx, bob.ID, project.ID, archivedTemplate.ID); err != nil {
		t.Fatalf("archived project template not readable: %v", err)
	}
	if _, err = store.UpdateProjectChecklistTemplate(ctx, alice.ID, project.ID, archivedTemplate.ID, UpdateChecklistTemplateInput{Title: "No", Version: archivedTemplate.Version}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("archived project template editable: %v", err)
	}
	if _, err = store.CreateProjectChecklistTemplate(ctx, alice.ID, project.ID, CreateChecklistTemplateInput{Title: "No"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("template created in archived project: %v", err)
	}
	if _, err = store.CopySystemChecklistTemplateToProject(ctx, alice.ID, project.ID, systemPage.Items[0].ID, CopyChecklistTemplateInput{Version: systemPage.Items[0].Version}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("template copied into archived project: %v", err)
	}
	if _, err = store.ApplyChecklistTemplateToTask(ctx, alice.ID, archivedTask.ID, ApplyChecklistTemplateInput{TemplateID: archivedTemplate.ID, Scope: "project", Version: archivedTemplate.Version}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("template applied in archived project: %v", err)
	}
}
