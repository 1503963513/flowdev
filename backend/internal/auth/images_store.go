package auth

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	defaultImageMaxBytes      int64 = 20 << 20
	defaultImageMaxPerUpload        = 10
	defaultImageMaxPerTask          = 50
	defaultImageMaxPerComment       = 10
	maxImageRiffBytes         int64 = 512 << 20
)

var (
	ErrImageTooLarge      = errors.New("image exceeds configured size limit")
	ErrUnsupportedImage   = errors.New("unsupported or invalid image")
	ErrImageInUse         = errors.New("image is attached to a task or comment")
	allowedImageMimeTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}
)

type ImagePolicy struct {
	MaxBytes      int64    `json:"max_bytes"`
	MaxPerUpload  int      `json:"max_per_upload"`
	MaxPerTask    int      `json:"max_per_task"`
	MaxPerComment int      `json:"max_per_comment"`
	AllowedTypes  []string `json:"allowed_types"`
}

type imageConfig struct {
	storageDir string
	policy     ImagePolicy
}

type TaskImage struct {
	ID           string    `json:"id"`
	ProjectID    string    `json:"project_id"`
	TaskID       *string   `json:"task_id"`
	CommentID    *string   `json:"comment_id,omitempty"`
	OriginalName string    `json:"original_name"`
	MimeType     string    `json:"mime_type"`
	Size         int64     `json:"size"`
	URL          string    `json:"url,omitempty"`
	DownloadURL  string    `json:"download_url,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type ImageDownload struct {
	Image TaskImage
	File  *os.File
}

type ImageStore interface {
	ImagePolicy() ImagePolicy
	UploadImage(context.Context, string, string, io.Reader, string) (TaskImage, error)
	OpenImage(context.Context, string, string) (ImageDownload, error)
	DeleteImage(context.Context, string, string) error
}

func envPositiveInt(name string, fallback int64, maximum int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 || value > maximum {
		return 0, fmt.Errorf("%s must be a positive integer not greater than %d", name, maximum)
	}
	return value, nil
}

func loadImageConfig() (imageConfig, error) {
	storageDir := strings.TrimSpace(os.Getenv("IMAGE_STORAGE_DIR"))
	if storageDir == "" {
		storageDir = "./data/images"
	}
	maxBytes, err := envPositiveInt("IMAGE_MAX_BYTES", defaultImageMaxBytes, maxImageRiffBytes)
	if err != nil {
		return imageConfig{}, err
	}
	maxPerUpload64, err := envPositiveInt("IMAGE_MAX_PER_UPLOAD", defaultImageMaxPerUpload, 1000)
	if err != nil {
		return imageConfig{}, err
	}
	maxPerTask64, err := envPositiveInt("IMAGE_MAX_PER_TASK", defaultImageMaxPerTask, 1000)
	if err != nil {
		return imageConfig{}, err
	}
	maxPerComment64, err := envPositiveInt("IMAGE_MAX_PER_COMMENT", defaultImageMaxPerComment, 1000)
	if err != nil {
		return imageConfig{}, err
	}
	if maxPerUpload64 > maxPerTask64 {
		return imageConfig{}, errors.New("IMAGE_MAX_PER_UPLOAD cannot exceed IMAGE_MAX_PER_TASK")
	}
	return imageConfig{
		storageDir: filepath.Clean(storageDir),
		policy: ImagePolicy{
			MaxBytes:      maxBytes,
			MaxPerUpload:  int(maxPerUpload64),
			MaxPerTask:    int(maxPerTask64),
			MaxPerComment: int(maxPerComment64),
			AllowedTypes:  append([]string(nil), allowedImageMimeTypes...),
		},
	}, nil
}

func (s *Postgres) ImagePolicy() ImagePolicy {
	policy := s.images.policy
	policy.AllowedTypes = append([]string(nil), allowedImageMimeTypes...)
	return policy
}

func (i *TaskImage) populateURLs() {
	if i.ID == "" {
		return
	}
	i.URL = "/api/v1/images/" + i.ID
	i.DownloadURL = i.URL + "?download=1"
}

func scanTaskImage(row rowScanner) (TaskImage, error) {
	var item TaskImage
	var taskID sql.NullString
	err := row.Scan(&item.ID, &item.ProjectID, &taskID, &item.OriginalName, &item.MimeType, &item.Size, &item.CreatedAt)
	if err != nil {
		return TaskImage{}, err
	}
	if taskID.Valid {
		value := taskID.String
		item.TaskID = &value
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.populateURLs()
	return item, nil
}

func normalizeImageFilename(raw, mimeType string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.ReplaceAll(raw, "\\", "/")
	if index := strings.LastIndexByte(raw, '/'); index >= 0 {
		raw = raw[index+1:]
	}
	raw = strings.ToValidUTF8(raw, "")
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "image" + imageExtension(mimeType)
	}
	runes := []rune(raw)
	if len(runes) > 200 {
		raw = string(runes[:200])
	}
	if len(raw) > 600 {
		raw = raw[:600]
		for !utf8.ValidString(raw) && len(raw) > 0 {
			raw = raw[:len(raw)-1]
		}
	}
	return raw
}

func imageExtension(mimeType string) string {
	switch mimeType {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}

func detectAllowedImage(header []byte) (string, string, bool) {
	switch {
	case len(header) >= 8 && bytes.Equal(header[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png", ".png", true
	case len(header) >= 3 && header[0] == 0xff && header[1] == 0xd8 && header[2] == 0xff:
		return "image/jpeg", ".jpg", true
	case len(header) >= 6 && (string(header[:6]) == "GIF87a" || string(header[:6]) == "GIF89a"):
		return "image/gif", ".gif", true
	case len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WEBP":
		return "image/webp", ".webp", true
	default:
		return "", "", false
	}
}

func validateStoredImage(file *os.File, mimeType string) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	switch mimeType {
	case "image/png", "image/jpeg", "image/gif":
		config, format, err := image.DecodeConfig(io.LimitReader(file, 8<<20))
		if err != nil || config.Width <= 0 || config.Height <= 0 || "image/"+format != mimeType {
			return ErrUnsupportedImage
		}
		return nil
	case "image/webp":
		return validateWebPFile(file)
	default:
		return ErrUnsupportedImage
	}
}

func validateWebPFile(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	header := make([]byte, 12)
	if _, err = io.ReadFull(file, header); err != nil {
		return ErrUnsupportedImage
	}
	if string(header[:4]) != "RIFF" || string(header[8:12]) != "WEBP" {
		return ErrUnsupportedImage
	}
	declared := int64(binary.LittleEndian.Uint32(header[4:8])) + 8
	if declared < 20 || declared > info.Size() || declared > maxImageRiffBytes {
		return ErrUnsupportedImage
	}
	offset := int64(12)
	foundImageChunk := false
	chunkHeader := make([]byte, 8)
	for chunks := 0; offset+8 <= declared; chunks++ {
		if chunks > 256 {
			return ErrUnsupportedImage
		}
		if _, err = file.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		if _, err = io.ReadFull(file, chunkHeader); err != nil {
			return ErrUnsupportedImage
		}
		size := int64(binary.LittleEndian.Uint32(chunkHeader[4:8]))
		next := offset + 8 + size + size%2
		if next > declared {
			return ErrUnsupportedImage
		}
		switch string(chunkHeader[:4]) {
		case "VP8 ":
			if size < 10 {
				return ErrUnsupportedImage
			}
			payload := make([]byte, 10)
			if _, err = io.ReadFull(file, payload); err != nil {
				return ErrUnsupportedImage
			}
			width := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3fff)
			height := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3fff)
			if payload[0]&1 != 0 || payload[3] != 0x9d || payload[4] != 0x01 || payload[5] != 0x2a || width == 0 || height == 0 {
				return ErrUnsupportedImage
			}
			foundImageChunk = true
		case "VP8L":
			if size < 5 {
				return ErrUnsupportedImage
			}
			payload := make([]byte, 5)
			if _, err = io.ReadFull(file, payload); err != nil {
				return ErrUnsupportedImage
			}
			bits := binary.LittleEndian.Uint32(payload[1:5])
			width := int(bits&0x3fff) + 1
			height := int((bits>>14)&0x3fff) + 1
			if payload[0] != 0x2f || bits>>29 != 0 || width == 0 || height == 0 {
				return ErrUnsupportedImage
			}
			foundImageChunk = true
		case "VP8X":
			if size != 10 {
				return ErrUnsupportedImage
			}
		case "ANMF":
			// Animated WebP stores its frame bitstreams inside ANMF chunks.
			if size < 24 {
				return ErrUnsupportedImage
			}
			foundImageChunk = true
		}
		offset = next
	}
	if !foundImageChunk || offset != declared {
		return ErrUnsupportedImage
	}
	_, _ = file.Seek(0, io.SeekStart)
	return nil
}

func randomImageFilename(mimeType string) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw) + imageExtension(mimeType), nil
}

func (s *Postgres) imageRoot() (string, error) {
	if strings.TrimSpace(s.images.storageDir) == "" {
		return "", errors.New("image storage is not configured")
	}
	root, err := filepath.Abs(s.images.storageDir)
	if err != nil {
		return "", err
	}
	return root, nil
}

func (s *Postgres) imageAbsolutePath(relative string) (string, error) {
	root, err := s.imageRoot()
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(root, filepath.FromSlash(relative))
	within, err := filepath.Rel(root, candidate)
	if err != nil || within == ".." || strings.HasPrefix(within, ".."+string(os.PathSeparator)) || filepath.IsAbs(within) {
		return "", ErrNotFound
	}
	return candidate, nil
}

func (s *Postgres) checkImageUploadAccess(ctx context.Context, actorID, projectID string) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, false, false)
	if err != nil {
		return err
	}
	if project.Archived {
		return ErrProjectArchived
	}
	return tx.Commit()
}

func (s *Postgres) UploadImage(ctx context.Context, actorID, projectID string, body io.Reader, originalName string) (TaskImage, error) {
	if !validUserID(projectID) || body == nil {
		return TaskImage{}, ErrNotFound
	}
	if err := s.checkImageUploadAccess(ctx, actorID, projectID); err != nil {
		return TaskImage{}, err
	}
	policy := s.images.policy
	maxBytes := policy.MaxBytes
	if maxBytes <= 0 {
		return TaskImage{}, errors.New("invalid image size policy")
	}
	buffered := bufio.NewReaderSize(io.LimitReader(body, maxBytes+1), 512)
	header, peekErr := buffered.Peek(512)
	if peekErr != nil && !errors.Is(peekErr, io.EOF) && !errors.Is(peekErr, bufio.ErrBufferFull) {
		return TaskImage{}, peekErr
	}
	mimeType, _, allowed := detectAllowedImage(header)
	if !allowed {
		return TaskImage{}, ErrUnsupportedImage
	}
	now := time.Now().UTC()
	datePath := path.Join(now.Format("2006"), now.Format("01"), now.Format("02"))
	root, err := s.imageRoot()
	if err != nil {
		return TaskImage{}, err
	}
	directory := filepath.Join(root, filepath.FromSlash(datePath))
	if err = os.MkdirAll(directory, 0o750); err != nil {
		return TaskImage{}, err
	}
	tempFile, err := os.CreateTemp(directory, ".upload-*")
	if err != nil {
		return TaskImage{}, err
	}
	tempPath := tempFile.Name()
	removeTemp := true
	defer func() {
		_ = tempFile.Close()
		if removeTemp {
			_ = os.Remove(tempPath)
		}
	}()
	written, copyErr := io.Copy(tempFile, buffered)
	if copyErr != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(copyErr, &tooLarge) || written > maxBytes {
			return TaskImage{}, ErrImageTooLarge
		}
		return TaskImage{}, copyErr
	}
	if written > maxBytes {
		return TaskImage{}, ErrImageTooLarge
	}
	if written == 0 {
		return TaskImage{}, ErrUnsupportedImage
	}
	if err = tempFile.Sync(); err != nil {
		return TaskImage{}, err
	}
	if err = validateStoredImage(tempFile, mimeType); err != nil {
		return TaskImage{}, err
	}
	if err = tempFile.Close(); err != nil {
		return TaskImage{}, err
	}
	filename, err := randomImageFilename(mimeType)
	if err != nil {
		return TaskImage{}, err
	}
	finalPath := filepath.Join(directory, filename)
	if err = os.Rename(tempPath, finalPath); err != nil {
		return TaskImage{}, err
	}
	removeTemp = false
	removeFinal := true
	defer func() {
		if removeFinal {
			_ = os.Remove(finalPath)
		}
	}()
	relativePath := path.Join(datePath, filename)
	displayName := normalizeImageFilename(originalName, mimeType)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskImage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return TaskImage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return TaskImage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return TaskImage{}, err
	}
	project, _, err := projectAccessTx(ctx, tx, actor, projectID, false, false)
	if err != nil {
		return TaskImage{}, err
	}
	if project.Archived {
		return TaskImage{}, ErrProjectArchived
	}
	var stored TaskImage
	var storedTaskID sql.NullString
	err = tx.QueryRowContext(ctx, `INSERT INTO images(project_id,uploader_id,original_name,mime_type,byte_size,storage_path)
		VALUES($1::bigint,$2::bigint,$3,$4,$5,$6)
		RETURNING id::text,project_id::text,task_id::text,original_name,mime_type,byte_size,created_at`,
		projectID, actor.ID, displayName, mimeType, written, relativePath).
		Scan(&stored.ID, &stored.ProjectID, &storedTaskID, &stored.OriginalName, &stored.MimeType, &stored.Size, &stored.CreatedAt)
	if err != nil {
		return TaskImage{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskImage{}, err
	}
	removeFinal = false
	if storedTaskID.Valid {
		value := storedTaskID.String
		stored.TaskID = &value
	}
	stored.CreatedAt = stored.CreatedAt.UTC()
	stored.populateURLs()
	return stored, nil
}

func (s *Postgres) OpenImage(ctx context.Context, actorID, imageID string) (ImageDownload, error) {
	if !validUserID(actorID) || !validUserID(imageID) {
		return ImageDownload{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ImageDownload{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return ImageDownload{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return ImageDownload{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return ImageDownload{}, err
	}
	var item TaskImage
	var taskID, commentID, storagePath sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT i.id::text,i.project_id::text,i.task_id::text,i.comment_id::text,i.original_name,i.mime_type,i.byte_size,i.created_at,i.storage_path
		FROM images i LEFT JOIN comments c ON c.id=i.comment_id
		WHERE i.id=$2::bigint AND i.deleted_at IS NULL AND i.detached_at IS NULL
		AND ($3::boolean OR EXISTS(
			SELECT 1 FROM project_members pm JOIN users u ON u.id=pm.user_id AND u.active
			WHERE pm.project_id=i.project_id AND pm.user_id=$1::bigint
		))
		AND (
			i.task_id IS NOT NULL
			OR (i.comment_id IS NOT NULL AND c.deleted_at IS NULL)
			OR (i.task_id IS NULL AND i.comment_id IS NULL AND i.uploader_id=$1::bigint)
		)`, actor.ID, imageID, actor.SystemAdmin).
		Scan(&item.ID, &item.ProjectID, &taskID, &commentID, &item.OriginalName, &item.MimeType, &item.Size, &item.CreatedAt, &storagePath)
	if errors.Is(err, sql.ErrNoRows) {
		return ImageDownload{}, ErrNotFound
	}
	if err != nil {
		return ImageDownload{}, err
	}
	if err = tx.Commit(); err != nil {
		return ImageDownload{}, err
	}
	if taskID.Valid {
		value := taskID.String
		item.TaskID = &value
	}
	if commentID.Valid {
		value := commentID.String
		item.CommentID = &value
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.populateURLs()
	absolute, err := s.imageAbsolutePath(storagePath.String)
	if err != nil {
		return ImageDownload{}, err
	}
	file, err := os.Open(absolute)
	if errors.Is(err, os.ErrNotExist) {
		return ImageDownload{}, ErrNotFound
	}
	if err != nil {
		return ImageDownload{}, err
	}
	return ImageDownload{Image: item, File: file}, nil
}

func (s *Postgres) DeleteImage(ctx context.Context, actorID, imageID string) error {
	if !validUserID(actorID) || !validUserID(imageID) {
		return ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	var uploaderID string
	var taskID, commentID sql.NullString
	var deleted bool
	err = tx.QueryRowContext(ctx, `SELECT uploader_id::text,task_id::text,comment_id::text,deleted_at IS NOT NULL FROM images WHERE id=$1::bigint FOR UPDATE`, imageID).
		Scan(&uploaderID, &taskID, &commentID, &deleted)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (uploaderID != actor.ID || deleted)) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if taskID.Valid || commentID.Valid {
		return ErrImageInUse
	}
	// Keep a tombstone for the administrator cleanup job. The API process does
	// not remove the physical file directly: cleanup holds the maintenance lock,
	// so a draft cannot disappear after a backup exported a snapshot containing it.
	if _, err = tx.ExecContext(ctx, `UPDATE images SET deleted_at=now(),task_id=NULL,comment_id=NULL
		WHERE id=$1::bigint AND uploader_id=$2::bigint AND task_id IS NULL AND comment_id IS NULL AND deleted_at IS NULL`, imageID, actor.ID); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return nil
}

func normalizeImageIDList(ids []string, max int, subject string) ([]string, error) {
	normalized := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if !validUserID(id) {
			return nil, projectValidation("image_ids", "图片标识无效，请重新上传。")
		}
		if _, exists := seen[id]; exists {
			return nil, projectValidation("image_ids", "图片列表中存在重复项。")
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	if len(normalized) > max {
		return nil, projectValidation("image_ids", fmt.Sprintf("%s最多保存 %d 张图片。", subject, max))
	}
	return normalized, nil
}

// attachTaskImagesTx replaces a task's image references atomically. New images must
// be staged by the actor in the same project; detached images remain on disk for
// the administrator cleanup job.
func (s *Postgres) attachTaskImagesTx(ctx context.Context, tx *sql.Tx, actorID, projectID, taskID string, desired []string) ([]TaskImage, []TaskImage, error) {
	normalized, err := normalizeImageIDList(desired, s.images.policy.MaxPerTask, "单个任务")
	if err != nil {
		return nil, nil, err
	}
	desiredSet := make(map[string]struct{}, len(normalized))
	for _, id := range normalized {
		desiredSet[id] = struct{}{}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,project_id::text,task_id::text,original_name,mime_type,byte_size,created_at
		FROM images WHERE task_id=$1::bigint ORDER BY created_at,id FOR UPDATE`, taskID)
	if err != nil {
		return nil, nil, err
	}
	current := make(map[string]TaskImage)
	for rows.Next() {
		item, scanErr := scanTaskImage(rows)
		if scanErr != nil {
			rows.Close()
			return nil, nil, scanErr
		}
		current[item.ID] = item
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, nil, err
	}
	removed := make([]TaskImage, 0)
	for id, item := range current {
		if _, keep := desiredSet[id]; !keep {
			removed = append(removed, item)
		}
	}
	pendingAdds := 0
	for _, id := range normalized {
		if _, exists := current[id]; !exists {
			pendingAdds++
		}
	}
	if pendingAdds > s.images.policy.MaxPerUpload {
		return nil, nil, projectValidation("image_ids", fmt.Sprintf("单次最多添加 %d 张图片。", s.images.policy.MaxPerUpload))
	}
	added := make([]TaskImage, 0)
	for _, id := range normalized {
		if _, exists := current[id]; exists {
			continue
		}
		item, scanErr := scanTaskImage(tx.QueryRowContext(ctx, `SELECT id::text,project_id::text,task_id::text,original_name,mime_type,byte_size,created_at
			FROM images WHERE id=$1::bigint AND project_id=$2::bigint AND task_id IS NULL AND comment_id IS NULL AND deleted_at IS NULL AND detached_at IS NULL AND uploader_id=$3::bigint FOR UPDATE`, id, projectID, actorID))
		if errors.Is(scanErr, sql.ErrNoRows) {
			return nil, nil, projectValidation("image_ids", "图片不存在、尚未上传成功或已被使用，请重新上传。")
		}
		if scanErr != nil {
			return nil, nil, scanErr
		}
		added = append(added, item)
	}
	for _, item := range removed {
		if _, err = tx.ExecContext(ctx, `UPDATE images SET task_id=NULL,detached_at=now() WHERE id=$1::bigint AND task_id=$2::bigint`, item.ID, taskID); err != nil {
			return nil, nil, err
		}
	}
	for i := range added {
		result, execErr := tx.ExecContext(ctx, `UPDATE images SET task_id=$1::bigint WHERE id=$2::bigint AND task_id IS NULL`, taskID, added[i].ID)
		if execErr != nil {
			return nil, nil, execErr
		}
		affected, affectedErr := result.RowsAffected()
		if affectedErr != nil {
			return nil, nil, affectedErr
		}
		if affected != 1 {
			return nil, nil, projectValidation("image_ids", "图片已被其他任务使用，请重新上传。")
		}
		value := taskID
		added[i].TaskID = &value
	}
	return added, removed, nil
}

func taskImageHistoryChange(added, removed []TaskImage) map[string]any {
	sort.Slice(added, func(i, j int) bool { return added[i].ID < added[j].ID })
	sort.Slice(removed, func(i, j int) bool { return removed[i].ID < removed[j].ID })
	entries := func(items []TaskImage) []map[string]string {
		result := make([]map[string]string, 0, len(items))
		for _, item := range items {
			result = append(result, map[string]string{"id": item.ID, "original_name": item.OriginalName})
		}
		return result
	}
	return map[string]any{"added": entries(added), "removed": entries(removed)}
}
