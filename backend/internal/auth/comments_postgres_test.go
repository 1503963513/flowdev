package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func commentText(value string) *string { return &value }

func requireValidationField(t *testing.T, err error, field string) {
	t.Helper()
	var validation *ValidationErrors
	if !errors.As(err, &validation) {
		t.Fatalf("expected validation error for %s, got %v", field, err)
	}
	for _, item := range validation.Errors {
		if item.Field == field {
			return
		}
	}
	t.Fatalf("missing validation field %s in %+v", field, validation.Errors)
}

func TestPostgresCommentLifecycleImagesHistoryAndPermissions(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	configureImageTestStore(t, store, 1<<20, 50)
	store.images.policy.MaxPerComment = 10
	pngData := testPNG(t)
	task, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Investigate layout"})
	if err != nil {
		t.Fatal(err)
	}

	first, err := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "first-shot.png")
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: "  First screenshot  ", ImageIDs: []string{first.ID}})
	if err != nil {
		t.Fatalf("create comment: %v", err)
	}
	if created.Content != "First screenshot" || created.Version != 1 || created.EditedAt != nil || created.Deleted || created.DeletedAt != nil || created.DeletedBy != nil {
		t.Fatalf("unexpected created comment: %+v", created)
	}
	if created.Author.ID != bob.ID || created.Author.DisplayName != bob.DisplayName || !created.Author.Active || len(created.Images) != 1 || created.Images[0].ID != first.ID || created.Images[0].CommentID == nil || *created.Images[0].CommentID != created.ID || created.Images[0].TaskID != nil {
		t.Fatalf("comment author or images mismatch: %+v", created)
	}
	if !created.CanEdit || !created.CanDelete {
		t.Fatalf("author capabilities missing: %+v", created)
	}
	if _, got := readImageDownload(t, store, charlie.ID, first.ID); !bytes.Equal(got, pngData) {
		t.Fatal("project member could not read comment image")
	}
	if _, got := readImageDownload(t, store, admin.User.ID, first.ID); !bytes.Equal(got, pngData) {
		t.Fatal("system administrator could not read comment image")
	}
	if _, err = store.OpenImage(ctx, dora.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider read comment image: %v", err)
	}

	charliePage, err := store.ListComments(ctx, charlie.ID, task.ID, 1, 50)
	if err != nil || charliePage.Total != 1 || len(charliePage.Items) != 1 {
		t.Fatalf("member list comments: %+v %v", charliePage, err)
	}
	if charliePage.Items[0].CanEdit || charliePage.Items[0].CanDelete {
		t.Fatalf("ordinary member received comment mutation capabilities: %+v", charliePage.Items[0])
	}
	alicePage, err := store.ListComments(ctx, alice.ID, task.ID, 1, 50)
	if err != nil || len(alicePage.Items) != 1 || alicePage.Items[0].CanEdit || !alicePage.Items[0].CanDelete {
		t.Fatalf("project administrator capabilities: %+v %v", alicePage, err)
	}
	adminPage, err := store.ListComments(ctx, admin.User.ID, task.ID, 1, 50)
	if err != nil || len(adminPage.Items) != 1 || !adminPage.Items[0].CanDelete {
		t.Fatalf("system administrator capabilities: %+v %v", adminPage, err)
	}
	if _, err = store.ListComments(ctx, dora.ID, task.ID, 1, 50); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider listed comments: %v", err)
	}

	second, err := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "replacement.png")
	if err != nil {
		t.Fatal(err)
	}
	replacement := []string{second.ID}
	updated, err := store.UpdateComment(ctx, bob.ID, task.ID, created.ID, UpdateCommentInput{
		Content: commentText("  Updated explanation  "), ImageIDs: &replacement, Version: taskInt64Ptr(created.Version),
	})
	if err != nil {
		t.Fatalf("update comment: %v", err)
	}
	if updated.Content != "Updated explanation" || updated.Version != created.Version+1 || updated.EditedAt == nil || len(updated.Images) != 1 || updated.Images[0].ID != second.ID {
		t.Fatalf("unexpected updated comment: %+v", updated)
	}
	if _, err = store.OpenImage(ctx, bob.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed comment image remained readable by uploader: %v", err)
	}
	if _, got := readImageDownload(t, store, charlie.ID, second.ID); !bytes.Equal(got, pngData) {
		t.Fatal("replacement comment image unreadable")
	}
	if err = store.DeleteImage(ctx, bob.ID, second.ID); !errors.Is(err, ErrImageInUse) {
		t.Fatalf("attached comment image directly deleted: %v", err)
	}
	if _, err = store.UpdateComment(ctx, charlie.ID, task.ID, created.ID, UpdateCommentInput{Content: commentText("hijack")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member edited another author's comment: %v", err)
	}
	if _, err = store.UpdateComment(ctx, alice.ID, task.ID, created.ID, UpdateCommentInput{Content: commentText("moderator edit")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("project administrator edited another author's comment: %v", err)
	}
	if _, err = store.UpdateComment(ctx, bob.ID, task.ID, created.ID, UpdateCommentInput{Content: commentText("stale"), Version: taskInt64Ptr(created.Version)}); !errors.Is(err, ErrCommentConflict) {
		t.Fatalf("stale version overwrote comment: %v", err)
	}
	if _, err = store.UpdateComment(ctx, charlie.ID, task.ID, created.ID, UpdateCommentInput{}); err == nil {
		t.Fatal("empty update accepted for other user")
	}

	if _, err = store.DeleteComment(ctx, charlie.ID, task.ID, created.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member deleted another author's comment: %v", err)
	}

	// A project administrator may delete someone else's comment; the row becomes
	// a tombstone and the attached image becomes inaccessible everywhere.
	deleted, err := store.DeleteComment(ctx, alice.ID, task.ID, created.ID)
	if err != nil {
		t.Fatalf("moderator delete: %v", err)
	}
	if !deleted.Deleted || deleted.Content != "" || len(deleted.Images) != 0 || deleted.DeletedBy == nil || deleted.DeletedBy.ID != alice.ID || deleted.DeletedAt == nil || deleted.Author.ID != bob.ID || deleted.CanEdit || deleted.CanDelete {
		t.Fatalf("unexpected deleted tombstone: %+v", deleted)
	}
	if deleted.Version != updated.Version+1 {
		t.Fatalf("deleted version: %+v", deleted)
	}
	deletedAt := *deleted.DeletedAt
	for _, viewer := range []string{bob.ID, charlie.ID, alice.ID, admin.User.ID} {
		if _, err = store.OpenImage(ctx, viewer, second.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("viewer %s read image of deleted comment: %v", viewer, err)
		}
	}
	if _, err = store.UpdateComment(ctx, bob.ID, task.ID, created.ID, UpdateCommentInput{Content: commentText("after delete")}); !errors.Is(err, ErrCommentDeleted) {
		t.Fatalf("deleted comment edited: %v", err)
	}
	again, err := store.DeleteComment(ctx, bob.ID, task.ID, created.ID)
	if err != nil || again.DeletedBy == nil || again.DeletedBy.ID != alice.ID || !again.DeletedAt.Equal(deletedAt) || again.Version != deleted.Version {
		t.Fatalf("repeated delete changed tombstone: %+v %v", again, err)
	}
	page, err := store.ListComments(ctx, charlie.ID, task.ID, 1, 50)
	if err != nil || len(page.Items) != 1 || !page.Items[0].Deleted || page.Items[0].Content != "" || len(page.Items[0].Images) != 0 || page.Items[0].DeletedBy == nil || page.Items[0].DeletedBy.ID != alice.ID {
		t.Fatalf("deleted comment missing from discussion: %+v %v", page, err)
	}

	history, err := store.ListTaskHistory(ctx, bob.ID, task.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	actions := make([]string, 0, len(history.Items))
	for _, entry := range history.Items {
		actions = append(actions, entry.Action)
		raw := string(entry.Details)
		if strings.Contains(raw, "First screenshot") || strings.Contains(raw, "Updated explanation") || strings.Contains(raw, "replacement.png") || strings.Contains(raw, "first-shot.png") {
			t.Fatalf("history retained sensitive comment content or image metadata: %s", raw)
		}
	}
	if len(history.Items) != 4 || actions[0] != "comment.deleted" || actions[1] != "comment.updated" || actions[2] != "comment.created" || actions[3] != "task.created" {
		t.Fatalf("comment history actions: %v", actions)
	}
	if history.Items[0].ActorID != alice.ID || history.Items[1].ActorID != bob.ID || history.Items[2].ActorID != bob.ID {
		t.Fatalf("comment history actors: %+v", history.Items)
	}
	var updateDetails struct {
		Changes map[string]json.RawMessage `json:"changes"`
	}
	if err = json.Unmarshal(history.Items[1].Details, &updateDetails); err != nil {
		t.Fatalf("decode update details: %v", err)
	}
	var imageCounts map[string]int
	if err = json.Unmarshal(updateDetails.Changes["images"], &imageCounts); err != nil || imageCounts["added"] != 1 || imageCounts["removed"] != 1 {
		t.Fatalf("comment update image change counts: %s %v", history.Items[1].Details, err)
	}
	if string(updateDetails.Changes["content"]) != "true" {
		t.Fatalf("comment update content change missing: %s", history.Items[1].Details)
	}
}

func TestPostgresCommentValidationLimitsArchiveAndMembership(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, charlie, dora := users["alice"], users["bob"], users["charlie"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	configureImageTestStore(t, store, 1<<20, 50)
	store.images.policy.MaxPerComment = 2
	pngData := testPNG(t)
	task, err := store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Comment limits"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: " \n\t "}); err == nil {
		t.Fatal("empty comment accepted")
	} else {
		requireValidationField(t, err, "content")
	}
	if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: strings.Repeat("a", maxCommentContentLength+1)}); err == nil {
		t.Fatal("oversized comment accepted")
	} else {
		requireValidationField(t, err, "content")
	}
	for _, content := range []string{"bad\x00control", string([]byte{'b', 0xff})} {
		if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: content}); err == nil {
			t.Fatalf("invalid content accepted: %q", content)
		}
	}

	staged := make([]TaskImage, 0, 3)
	for i := 0; i < 3; i++ {
		item, uploadErr := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "draft.png")
		if uploadErr != nil {
			t.Fatal(uploadErr)
		}
		staged = append(staged, item)
	}
	tooMany := []string{staged[0].ID, staged[1].ID, staged[2].ID}
	if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{ImageIDs: tooMany}); err == nil {
		t.Fatal("over-limit comment accepted")
	} else {
		requireValidationField(t, err, "image_ids")
	}
	if _, err = store.CreateComment(ctx, charlie.ID, task.ID, CreateCommentInput{ImageIDs: []string{staged[0].ID}}); err == nil {
		t.Fatal("another member's staged image attached to comment")
	} else {
		requireValidationField(t, err, "image_ids")
	}
	onlyImage, err := store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{ImageIDs: []string{staged[0].ID}})
	if err != nil {
		t.Fatalf("image-only comment rejected: %v", err)
	}
	if onlyImage.Content != "" || len(onlyImage.Images) != 1 {
		t.Fatalf("image-only comment: %+v", onlyImage)
	}
	if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: "reuse", ImageIDs: []string{staged[0].ID}}); err == nil {
		t.Fatal("comment image reused in another comment")
	}
	if _, err = store.UpdateComment(ctx, bob.ID, task.ID, onlyImage.ID, UpdateCommentInput{Content: commentText("   "), ImageIDs: &([]string{})}); err == nil {
		t.Fatal("comment emptied completely by update")
	} else {
		requireValidationField(t, err, "content")
	}

	taskImage, err := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "task.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Owns image", ImageIDs: []string{taskImage.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: "steal task image", ImageIDs: []string{taskImage.ID}}); err == nil {
		t.Fatal("task image attached to comment")
	} else {
		requireValidationField(t, err, "image_ids")
	}

	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateComment(ctx, bob.ID, task.ID, CreateCommentInput{Content: "blocked"}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("comment created in archived project: %v", err)
	}
	if _, err = store.UpdateComment(ctx, bob.ID, task.ID, onlyImage.ID, UpdateCommentInput{Content: commentText("blocked")}); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("comment updated in archived project: %v", err)
	}
	if _, err = store.DeleteComment(ctx, alice.ID, task.ID, onlyImage.ID); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("comment deleted in archived project: %v", err)
	}
	archivedPage, err := store.ListComments(ctx, charlie.ID, task.ID, 1, 50)
	if err != nil || len(archivedPage.Items) != 1 || archivedPage.Items[0].CanEdit || archivedPage.Items[0].CanDelete {
		t.Fatalf("archived discussion read-only view: %+v %v", archivedPage, err)
	}
	if _, got := readImageDownload(t, store, charlie.ID, staged[0].ID); !bytes.Equal(got, pngData) {
		t.Fatal("archived comment image became unreadable")
	}
	if _, err = store.RestoreProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}

	if _, err = store.CreateComment(ctx, dora.ID, task.ID, CreateCommentInput{Content: "outsider"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider created comment: %v", err)
	}
	if err = store.RemoveProjectMember(ctx, admin.User.ID, project.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ListComments(ctx, bob.ID, task.ID, 1, 50); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member listed discussion: %v", err)
	}
	if _, err = store.UpdateComment(ctx, bob.ID, task.ID, onlyImage.ID, UpdateCommentInput{Content: commentText("after removal")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member edited comment: %v", err)
	}
	if _, err = store.OpenImage(ctx, bob.ID, staged[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member retained comment image access: %v", err)
	}
	if _, err = store.OpenImage(ctx, bob.ID, staged[1].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member retained staged image access: %v", err)
	}
	if _, got := readImageDownload(t, store, charlie.ID, staged[0].ID); !bytes.Equal(got, pngData) {
		t.Fatal("remaining member lost comment image access")
	}
}

func TestCommentHTTPRoutesAndErrors(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	project := taskTestProject(t, store, admin, users)
	configureImageTestStore(t, store, 1<<20, 50)
	store.images.policy.MaxPerComment = 10
	task, err := store.CreateTask(ctx, users["alice"].ID, project.ID, CreateTaskInput{Title: "HTTP comments"})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store)
	bobToken := sessions["bob"].Token
	charlieToken := sessions["charlie"].Token
	aliceToken := sessions["alice"].Token
	doraToken := sessions["dora"].Token

	createdResp := call(h, "POST", "/api/v1/tasks/"+task.ID+"/comments", `{"content":"  HTTP comment  "}`, bobToken)
	if createdResp.Code != http.StatusCreated {
		t.Fatalf("create comment: %d %s", createdResp.Code, createdResp.Body)
	}
	var created Comment
	if err = json.Unmarshal(createdResp.Body.Bytes(), &created); err != nil || created.Content != "HTTP comment" || !created.CanEdit || !created.CanDelete || created.Version != 1 {
		t.Fatalf("created comment response: %+v %v", created, err)
	}
	listResp := call(h, "GET", "/api/v1/tasks/"+task.ID+"/comments?page=1&page_size=20", "", charlieToken)
	if listResp.Code != http.StatusOK {
		t.Fatalf("list comments: %d %s", listResp.Code, listResp.Body)
	}
	var page CommentPage
	if err = json.Unmarshal(listResp.Body.Bytes(), &page); err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].CanEdit || page.Items[0].CanDelete {
		t.Fatalf("listed comments: %+v %v", page, err)
	}
	updateResp := call(h, "PATCH", "/api/v1/tasks/"+task.ID+"/comments/"+created.ID, `{"content":"HTTP updated","version":1}`, bobToken)
	if updateResp.Code != http.StatusOK {
		t.Fatalf("update comment: %d %s", updateResp.Code, updateResp.Body)
	}
	if staleResp := call(h, "PATCH", "/api/v1/tasks/"+task.ID+"/comments/"+created.ID, `{"content":"stale","version":1}`, bobToken); staleResp.Code != http.StatusConflict || !strings.Contains(staleResp.Body.String(), "comment_conflict") {
		t.Fatalf("stale comment update: %d %s", staleResp.Code, staleResp.Body)
	}
	if forbiddenResp := call(h, "DELETE", "/api/v1/tasks/"+task.ID+"/comments/"+created.ID, "", charlieToken); forbiddenResp.Code != http.StatusForbidden {
		t.Fatalf("ordinary member delete: %d %s", forbiddenResp.Code, forbiddenResp.Body)
	}
	if hiddenResp := call(h, "GET", "/api/v1/tasks/"+task.ID+"/comments", "", doraToken); hiddenResp.Code != http.StatusNotFound {
		t.Fatalf("outsider list: %d %s", hiddenResp.Code, hiddenResp.Body)
	}
	deleteResp := call(h, "DELETE", "/api/v1/tasks/"+task.ID+"/comments/"+created.ID, "", aliceToken)
	if deleteResp.Code != http.StatusOK {
		t.Fatalf("moderator delete: %d %s", deleteResp.Code, deleteResp.Body)
	}
	var removed Comment
	if err = json.Unmarshal(deleteResp.Body.Bytes(), &removed); err != nil || !removed.Deleted || removed.DeletedBy == nil || removed.DeletedBy.ID != users["alice"].ID || removed.Content != "" {
		t.Fatalf("deleted comment response: %+v %v", removed, err)
	}
	if editDeleted := call(h, "PATCH", "/api/v1/tasks/"+task.ID+"/comments/"+created.ID, `{"content":"after delete"}`, bobToken); editDeleted.Code != http.StatusConflict || !strings.Contains(editDeleted.Body.String(), "comment_deleted") {
		t.Fatalf("edit deleted comment: %d %s", editDeleted.Code, editDeleted.Body)
	}
	if invalidResp := call(h, "POST", "/api/v1/tasks/"+task.ID+"/comments", `{"content":"bad","unexpected":true}`, bobToken); invalidResp.Code != http.StatusBadRequest {
		t.Fatalf("unknown comment field accepted: %d %s", invalidResp.Code, invalidResp.Body)
	}
}

func TestCommentContentValidation(t *testing.T) {
	value, message := normalizeCommentContent("  line one\n\tline two  ")
	if message != "" || value != "line one\n\tline two" {
		t.Fatalf("normalize multiline comment: %q %q", value, message)
	}
	if _, message = normalizeCommentContent("bad\x07"); message == "" {
		t.Fatal("control character accepted")
	}
	if _, message = normalizeCommentContent(strings.Repeat("评", maxCommentContentLength+1)); message == "" {
		t.Fatal("oversized unicode comment accepted")
	}
}
