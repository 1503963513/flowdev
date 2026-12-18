package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func configureImageTestStore(t *testing.T, store *Postgres, maxBytes int64, maxPerTask int) string {
	t.Helper()
	root := t.TempDir()
	store.images = imageConfig{
		storageDir: root,
		policy: ImagePolicy{
			MaxBytes: maxBytes, MaxPerUpload: 10, MaxPerTask: maxPerTask, MaxPerComment: maxPerTask,
			AllowedTypes: append([]string(nil), allowedImageMimeTypes...),
		},
	}
	return root
}

func imageFiles(t *testing.T, root string) []string {
	t.Helper()
	items := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		items = append(items, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func readImageDownload(t *testing.T, store *Postgres, actorID, imageID string) (ImageDownload, []byte) {
	t.Helper()
	download, err := store.OpenImage(context.Background(), actorID, imageID)
	if err != nil {
		t.Fatal(err)
	}
	defer download.File.Close()
	data, err := os.ReadFile(download.File.Name())
	if err != nil {
		t.Fatal(err)
	}
	return download, data
}

func TestPostgresImageUploadAttachmentAndPermissions(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	alice, bob, dora := users["alice"], users["bob"], users["dora"]
	project := taskTestProject(t, store, admin, users)
	root := configureImageTestStore(t, store, 1<<20, 2)
	pngData := testPNG(t)

	first, err := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "C:\\fakepath\\微信截图.png")
	if err != nil {
		t.Fatalf("upload first image: %v", err)
	}
	if first.OriginalName != "微信截图.png" || first.MimeType != "image/png" || first.Size != int64(len(pngData)) || first.TaskID != nil || first.URL == "" {
		t.Fatalf("unexpected first image metadata: %+v", first)
	}
	if strings.Contains(first.OriginalName, `\`) || strings.Contains(first.OriginalName, "/") {
		t.Fatalf("storage path leaked into original name: %q", first.OriginalName)
	}
	files := imageFiles(t, root)
	datePrefix := time.Now().UTC().Format("2006/01/02") + "/"
	if len(files) != 1 || !strings.HasPrefix(files[0], datePrefix) || filepath.Ext(files[0]) != ".png" {
		t.Fatalf("unexpected dated storage layout: %v", files)
	}
	if _, err = store.UploadImage(ctx, dora.ID, project.ID, bytes.NewReader(pngData), "outsider.png"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member uploaded image: %v", err)
	}
	if _, err = store.UploadImage(ctx, bob.ID, project.ID, strings.NewReader("<html>fake</html>"), "fake.png"); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("fake image accepted: %v", err)
	}
	truncated := append([]byte(nil), pngData[:12]...)
	if _, err = store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(truncated), "truncated.png"); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("truncated image accepted: %v", err)
	}

	// A staged image is visible only to its uploader before task submission.
	if _, err = store.OpenImage(ctx, alice.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another member read staged draft: %v", err)
	}
	download, got := readImageDownload(t, store, bob.ID, first.ID)
	if !bytes.Equal(got, pngData) || download.Image.MimeType != "image/png" {
		t.Fatalf("staged image bytes mismatch")
	}

	task, err := store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "With screenshot", ImageIDs: []string{first.ID}})
	if err != nil {
		t.Fatalf("create task with image: %v", err)
	}
	if len(task.Images) != 1 || task.Images[0].ID != first.ID || task.Images[0].TaskID == nil || *task.Images[0].TaskID != task.ID {
		t.Fatalf("created task images: %+v", task.Images)
	}
	if _, got = readImageDownload(t, store, alice.ID, first.ID); !bytes.Equal(got, pngData) {
		t.Fatal("project member could not read attached image")
	}
	if _, got = readImageDownload(t, store, admin.User.ID, first.ID); !bytes.Equal(got, pngData) {
		t.Fatal("system administrator could not read attached image")
	}
	if _, err = store.OpenImage(ctx, dora.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider read attached image: %v", err)
	}

	// One image cannot be attached to a second task.
	if _, err = store.CreateTask(ctx, alice.ID, project.ID, CreateTaskInput{Title: "Reuse image", ImageIDs: []string{first.ID}}); err == nil {
		t.Fatal("attached image was reused by another task")
	} else {
		var validation *ValidationErrors
		if !errors.As(err, &validation) {
			t.Fatalf("expected image validation error, got %v", err)
		}
	}

	// Another member cannot attach a draft uploaded by someone else.
	aliceDraft, err := store.UploadImage(ctx, alice.ID, project.ID, bytes.NewReader(pngData), "alice.png")
	if err != nil {
		t.Fatal(err)
	}
	denied := []string{first.ID, aliceDraft.ID}
	if _, err = store.UpdateTask(ctx, bob.ID, task.ID, UpdateTaskInput{Version: task.Version, ImageIDs: &denied}); err == nil {
		t.Fatal("editor attached another user's staged image")
	}

	second, err := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "second.png")
	if err != nil {
		t.Fatal(err)
	}
	replacement := []string{second.ID}
	updated, err := store.UpdateTask(ctx, bob.ID, task.ID, UpdateTaskInput{Version: task.Version, ImageIDs: &replacement})
	if err != nil {
		t.Fatalf("replace task image: %v", err)
	}
	if updated.Version != task.Version+1 || len(updated.Images) != 1 || updated.Images[0].ID != second.ID {
		t.Fatalf("updated images: %+v", updated)
	}

	// Detaching keeps the file for cleanup, but removes project access for non-uploaders.
	if _, err = store.OpenImage(ctx, alice.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("detached image remained readable by project member: %v", err)
	}
	if err = store.DeleteImage(ctx, bob.ID, second.ID); !errors.Is(err, ErrImageInUse) {
		t.Fatalf("attached image deleted: %v", err)
	}
	if err = store.DeleteImage(ctx, alice.ID, second.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-uploader deleted attached image: %v", err)
	}
	if err = store.DeleteImage(ctx, bob.ID, first.ID); err != nil {
		t.Fatalf("delete detached draft: %v", err)
	}
	if _, err = store.OpenImage(ctx, bob.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted draft still readable: %v", err)
	}

	// Maximum per-task image count is enforced when the task is submitted.
	third, err := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "third.png")
	if err != nil {
		t.Fatal(err)
	}
	fourth, err := store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "fourth.png")
	if err != nil {
		t.Fatal(err)
	}
	tooMany := []string{second.ID, third.ID, fourth.ID}
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Too many images", ImageIDs: tooMany}); err == nil {
		t.Fatal("task with over-limit images was created")
	} else {
		var validation *ValidationErrors
		if !errors.As(err, &validation) {
			t.Fatalf("expected max image validation, got %v", err)
		}
	}

	// A single submission can add at most the configured per-upload count.
	store.images.policy.MaxPerTask = 50
	store.images.policy.MaxPerUpload = 2
	if _, err = store.CreateTask(ctx, bob.ID, project.ID, CreateTaskInput{Title: "Batch too large", ImageIDs: tooMany}); err == nil {
		t.Fatal("task with over-limit per-upload images was created")
	} else {
		var validation *ValidationErrors
		if !errors.As(err, &validation) {
			t.Fatalf("expected per-upload validation, got %v", err)
		}
	}
	store.images.policy.MaxPerUpload = 10

	// Size limits apply to the actual bytes after content detection.
	store.images.policy.MaxBytes = 16
	if _, err = store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "large.png"); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("large image not rejected: %v", err)
	}
	store.images.policy.MaxBytes = 1 << 20

	// Archive makes uploads read-only, while attached images remain readable.
	if _, err = store.ArchiveProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UploadImage(ctx, bob.ID, project.ID, bytes.NewReader(pngData), "archived.png"); !errors.Is(err, ErrProjectArchived) {
		t.Fatalf("upload into archived project: %v", err)
	}
	if _, got = readImageDownload(t, store, alice.ID, second.ID); !bytes.Equal(got, pngData) {
		t.Fatal("attached image became unreadable after archive")
	}
	if _, err = store.RestoreProject(ctx, alice.ID, project.ID); err != nil {
		t.Fatal(err)
	}

	// Removing a member revokes access to both task images and their own drafts.
	if err = store.RemoveProjectMember(ctx, admin.User.ID, project.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.OpenImage(ctx, bob.ID, second.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member retained task image access: %v", err)
	}
	if _, err = store.OpenImage(ctx, bob.ID, third.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member retained draft image access: %v", err)
	}
	// Detaching an image cannot restore access to the former uploader.
	empty := []string{}
	if _, err = store.UpdateTask(ctx, admin.User.ID, task.ID, UpdateTaskInput{Version: updated.Version, ImageIDs: &empty}); err != nil {
		t.Fatalf("detach image after member removal: %v", err)
	}
	if _, err = store.OpenImage(ctx, bob.ID, second.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed uploader regained detached image access: %v", err)
	}
}

func imageMultipartBody(t *testing.T, filename string, data []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func TestImageHTTPRoutesAndErrors(t *testing.T) {
	ctx := context.Background()
	store, admin, users, sessions := setupProjectFixture(t)
	project := taskTestProject(t, store, admin, users)
	configureImageTestStore(t, store, 1<<20, 50)
	h := NewHandler(store)
	pngData := testPNG(t)

	if w := call(h, "GET", "/api/v1/images/policy", "", sessions["bob"].Token); w.Code != http.StatusOK {
		t.Fatalf("policy: %d %s", w.Code, w.Body)
	} else {
		var policy ImagePolicy
		if err := json.Unmarshal(w.Body.Bytes(), &policy); err != nil || policy.MaxBytes != 1<<20 || policy.MaxPerTask != 50 || len(policy.AllowedTypes) != 4 {
			t.Fatalf("policy response: %+v %v", policy, err)
		}
	}

	body, contentType := imageMultipartBody(t, "微信截图.png", pngData)
	req := httptest.NewRequest("POST", "/api/v1/projects/"+project.ID+"/images", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+sessions["bob"].Token)
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("multipart upload: %d %s", w.Code, w.Body)
	}
	var uploaded TaskImage
	if err := json.Unmarshal(w.Body.Bytes(), &uploaded); err != nil || uploaded.ID == "" || uploaded.MimeType != "image/png" || uploaded.TaskID != nil {
		t.Fatalf("upload response: %+v %v", uploaded, err)
	}

	// Raw binary upload is supported for clients that already have a Blob.
	rawReq := httptest.NewRequest("POST", "/api/v1/projects/"+project.ID+"/images?filename="+url.QueryEscape("paste.png"), bytes.NewReader(pngData))
	rawReq.Header.Set("Authorization", "Bearer "+sessions["bob"].Token)
	rawReq.Header.Set("Content-Type", "image/png")
	rawRecorder := httptest.NewRecorder()
	h.ServeHTTP(rawRecorder, rawReq)
	if rawRecorder.Code != http.StatusCreated {
		t.Fatalf("raw upload: %d %s", rawRecorder.Code, rawRecorder.Body)
	}
	var rawUpload TaskImage
	if err := json.Unmarshal(rawRecorder.Body.Bytes(), &rawUpload); err != nil || rawUpload.OriginalName != "paste.png" {
		t.Fatalf("raw upload response: %+v %v", rawUpload, err)
	}

	if w = call(h, "GET", "/api/v1/images/"+uploaded.ID, "", sessions["bob"].Token); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), pngData) || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("inline image download: %d headers=%v", w.Code, w.Header())
	}
	if w = call(h, "GET", "/api/v1/images/"+uploaded.ID+"?download=1", "", sessions["bob"].Token); w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("attachment download: %d %v", w.Code, w.Header())
	}
	if w = call(h, "GET", "/api/v1/images/"+uploaded.ID, "", sessions["dora"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("outsider image download: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/images/not-a-number", "", sessions["bob"].Token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid image ID: %d %s", w.Code, w.Body)
	}

	fakeBody, fakeContentType := imageMultipartBody(t, "fake.png", []byte("<html>not an image</html>"))
	fakeReq := httptest.NewRequest("POST", "/api/v1/projects/"+project.ID+"/images", bytes.NewReader(fakeBody))
	fakeReq.Header.Set("Authorization", "Bearer "+sessions["bob"].Token)
	fakeReq.Header.Set("Content-Type", fakeContentType)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, fakeReq)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "validation_failed") {
		t.Fatalf("fake upload: %d %s", w.Code, w.Body)
	}
	outsiderBody, outsiderType := imageMultipartBody(t, "outsider.png", pngData)
	outsiderReq := httptest.NewRequest("POST", "/api/v1/projects/"+project.ID+"/images", bytes.NewReader(outsiderBody))
	outsiderReq.Header.Set("Authorization", "Bearer "+sessions["dora"].Token)
	outsiderReq.Header.Set("Content-Type", outsiderType)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, outsiderReq)
	if w.Code != http.StatusNotFound {
		t.Fatalf("outsider upload: %d %s", w.Code, w.Body)
	}

	if w = call(h, "DELETE", "/api/v1/images/"+rawUpload.ID, "", sessions["bob"].Token); w.Code != http.StatusNoContent {
		t.Fatalf("delete staged image: %d %s", w.Code, w.Body)
	}
	if w = call(h, "GET", "/api/v1/images/"+rawUpload.ID, "", sessions["bob"].Token); w.Code != http.StatusNotFound {
		t.Fatalf("deleted image remained available: %d %s", w.Code, w.Body)
	}

	createBody, _ := json.Marshal(CreateTaskInput{Title: "HTTP image task", ImageIDs: []string{uploaded.ID}})
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/tasks", string(createBody), sessions["bob"].Token); w.Code != http.StatusCreated {
		t.Fatalf("create task with image: %d %s", w.Code, w.Body)
	}
	if w = call(h, "DELETE", "/api/v1/images/"+uploaded.ID, "", sessions["bob"].Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "image_in_use") {
		t.Fatalf("delete attached image over HTTP: %d %s", w.Code, w.Body)
	}

	credentials, err := store.CreateUsers(ctx, admin.User.ID, []CreateAccountInput{{Username: "temp-image-user", DisplayName: "Temp Image User"}})
	if err != nil {
		t.Fatal(err)
	}
	tempSession, err := store.Login(ctx, credentials[0].User.Username, credentials[0].TemporaryPassword, false)
	if err != nil {
		t.Fatal(err)
	}
	if w = call(h, "GET", "/api/v1/images/policy", "", tempSession.Token); w.Code != http.StatusForbidden {
		t.Fatalf("must-change-password policy access: %d %s", w.Code, w.Body)
	}
	if w = call(h, "POST", "/api/v1/projects/"+project.ID+"/images", string(body), tempSession.Token); w.Code != http.StatusBadRequest && w.Code != http.StatusForbidden {
		t.Fatalf("must-change-password upload: %d %s", w.Code, w.Body)
	}
}
