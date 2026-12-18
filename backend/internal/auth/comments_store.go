package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxCommentContentLength = 10000

var (
	ErrCommentConflict = errors.New("comment was changed concurrently")
	ErrCommentDeleted  = errors.New("comment has been deleted")
)

type Comment struct {
	ID        string      `json:"id"`
	TaskID    string      `json:"task_id"`
	Author    TaskUser    `json:"author"`
	Content   string      `json:"content"`
	Images    []TaskImage `json:"images"`
	Version   int64       `json:"version"`
	EditedAt  *time.Time  `json:"edited_at"`
	Deleted   bool        `json:"deleted"`
	DeletedAt *time.Time  `json:"deleted_at"`
	DeletedBy *TaskUser   `json:"deleted_by"`
	CanEdit   bool        `json:"can_edit"`
	CanDelete bool        `json:"can_delete"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
}

type CommentPage struct {
	Items    []Comment `json:"items"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}

type CreateCommentInput struct {
	Content  string   `json:"content"`
	ImageIDs []string `json:"image_ids,omitempty"`
}

type UpdateCommentInput struct {
	Content  *string   `json:"content,omitempty"`
	ImageIDs *[]string `json:"image_ids,omitempty"`
	Version  *int64    `json:"version,omitempty"`
}

type CommentStore interface {
	ListComments(context.Context, string, string, int, int) (CommentPage, error)
	CreateComment(context.Context, string, string, CreateCommentInput) (Comment, error)
	UpdateComment(context.Context, string, string, string, UpdateCommentInput) (Comment, error)
	DeleteComment(context.Context, string, string, string) (Comment, error)
}

func normalizeCommentContent(value string) (string, string) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxCommentContentLength || len(value) > maxCommentContentLength*4 {
		return "", fmt.Sprintf("评论内容不能超过 %d 个字符。", maxCommentContentLength)
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return "", "评论内容不能包含不可见的控制字符。"
		}
	}
	return value, ""
}

func (s *Postgres) commentImageLimit() int {
	if s.images.policy.MaxPerComment > 0 {
		return s.images.policy.MaxPerComment
	}
	return defaultImageMaxPerComment
}

const commentSelectColumns = `c.id::text,c.task_id::text,c.content,c.version,c.edited_at,c.deleted_at,c.created_at,c.updated_at,
	au.id::text,au.username,au.display_name,au.active,
	du.id::text,du.username,du.display_name,du.active,
	COALESCE((SELECT jsonb_agg(jsonb_build_object(
		'id',i.id::text,'project_id',i.project_id::text,'task_id',i.task_id::text,'comment_id',i.comment_id::text,
		'original_name',i.original_name,'mime_type',i.mime_type,'size',i.byte_size,'created_at',i.created_at)
		ORDER BY i.created_at,i.id) FROM images i WHERE i.comment_id=c.id AND i.deleted_at IS NULL),'[]'::jsonb)`

const commentFromJoin = ` FROM comments c
	JOIN users au ON au.id=c.author_id
	LEFT JOIN users du ON du.id=c.deleted_by`

func scanCommentView(row rowScanner, actor projectActor, membership projectMembership, archived bool) (Comment, error) {
	var item Comment
	var editedAt, deletedAt sql.NullTime
	var deleterID, deleterUsername, deleterName sql.NullString
	var deleterActive sql.NullBool
	var imagesRaw []byte
	err := row.Scan(
		&item.ID, &item.TaskID, &item.Content, &item.Version, &editedAt, &deletedAt, &item.CreatedAt, &item.UpdatedAt,
		&item.Author.ID, &item.Author.Username, &item.Author.DisplayName, &item.Author.Active,
		&deleterID, &deleterUsername, &deleterName, &deleterActive, &imagesRaw,
	)
	if err != nil {
		return Comment{}, err
	}
	if editedAt.Valid {
		value := editedAt.Time.UTC()
		item.EditedAt = &value
	}
	if deletedAt.Valid {
		value := deletedAt.Time.UTC()
		item.Deleted = true
		item.DeletedAt = &value
		item.Content = ""
		item.Images = make([]TaskImage, 0)
	}
	if deleterID.Valid {
		item.DeletedBy = &TaskUser{
			ID: deleterID.String, Username: deleterUsername.String, DisplayName: deleterName.String,
			Active: deleterActive.Valid && deleterActive.Bool,
		}
	}
	if !item.Deleted && len(imagesRaw) > 0 {
		if err = json.Unmarshal(imagesRaw, &item.Images); err != nil {
			return Comment{}, fmt.Errorf("decode comment images: %w", err)
		}
	}
	if item.Images == nil {
		item.Images = make([]TaskImage, 0)
	}
	for i := range item.Images {
		item.Images[i].CreatedAt = item.Images[i].CreatedAt.UTC()
		item.Images[i].populateURLs()
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.CanEdit = !item.Deleted && !archived && item.Author.ID == actor.ID
	item.CanDelete = !item.Deleted && !archived && (item.Author.ID == actor.ID || taskIsManager(actor, membership))
	return item, nil
}

func getCommentViewTx(ctx context.Context, tx *sql.Tx, actor projectActor, membership projectMembership, archived bool, taskID, commentID string) (Comment, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+commentSelectColumns+commentFromJoin+`
		WHERE c.id=$1::bigint AND c.task_id=$2::bigint`, commentID, taskID)
	item, err := scanCommentView(row, actor, membership, archived)
	if errors.Is(err, sql.ErrNoRows) {
		return Comment{}, ErrNotFound
	}
	return item, err
}

func (s *Postgres) ListComments(ctx context.Context, actorID, taskID string, page, pageSize int) (CommentPage, error) {
	if !validUserID(actorID) || !validUserID(taskID) {
		return CommentPage{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return CommentPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return CommentPage{}, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return CommentPage{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return CommentPage{}, err
	}
	task, err := getTaskViewTx(ctx, tx, actor, taskID)
	if err != nil {
		return CommentPage{}, err
	}
	_, membership, err := projectAccessTx(ctx, tx, actor, task.ProjectID, false, false)
	if err != nil {
		return CommentPage{}, err
	}
	page, pageSize = normalizePage(page, pageSize)
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM comments WHERE task_id=$1::bigint`, taskID).Scan(&total); err != nil {
		return CommentPage{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+commentSelectColumns+commentFromJoin+`
		WHERE c.task_id=$1::bigint ORDER BY c.created_at DESC,c.id DESC LIMIT $2 OFFSET $3`,
		taskID, pageSize, (page-1)*pageSize)
	if err != nil {
		return CommentPage{}, err
	}
	defer rows.Close()
	items := make([]Comment, 0)
	for rows.Next() {
		item, scanErr := scanCommentView(rows, actor, membership, task.ProjectArchived)
		if scanErr != nil {
			return CommentPage{}, scanErr
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return CommentPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return CommentPage{}, err
	}
	return CommentPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *Postgres) CreateComment(ctx context.Context, actorID, taskID string, input CreateCommentInput) (Comment, error) {
	if !validUserID(actorID) || !validUserID(taskID) {
		return Comment{}, ErrNotFound
	}
	content, message := normalizeCommentContent(input.Content)
	if message != "" {
		return Comment{}, projectValidation("content", message)
	}
	limit := s.commentImageLimit()
	desired, err := normalizeImageIDList(input.ImageIDs, limit, "单条评论")
	if err != nil {
		return Comment{}, err
	}
	if content == "" && len(desired) == 0 {
		return Comment{}, projectValidation("content", "评论内容和图片不能同时为空。")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Comment{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Comment{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Comment{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Comment{}, err
	}
	if project.Archived {
		return Comment{}, ErrProjectArchived
	}
	var commentID string
	err = tx.QueryRowContext(ctx, `INSERT INTO comments(task_id,author_id,content) VALUES($1::bigint,$2::bigint,$3) RETURNING id::text`,
		task.ID, actor.ID, content).Scan(&commentID)
	if err != nil {
		return Comment{}, err
	}
	if _, _, err = s.attachCommentImagesTx(ctx, tx, actor.ID, project.ID, commentID, desired); err != nil {
		return Comment{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "comment.created", map[string]any{"comment_id": commentID}); err != nil {
		return Comment{}, err
	}
	created, err := getCommentViewTx(ctx, tx, actor, membership, project.Archived, task.ID, commentID)
	if err != nil {
		return Comment{}, err
	}
	recipients, err := insertNotificationsTx(ctx, tx, commentNotificationDrafts(actor, task))
	if err != nil {
		return Comment{}, err
	}
	if err = tx.Commit(); err != nil {
		return Comment{}, err
	}
	s.publishInbox(recipients)
	return created, nil
}

func (s *Postgres) UpdateComment(ctx context.Context, actorID, taskID, commentID string, input UpdateCommentInput) (Comment, error) {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(commentID) {
		return Comment{}, ErrNotFound
	}
	var normalizedContent string
	if input.Content != nil {
		var message string
		normalizedContent, message = normalizeCommentContent(*input.Content)
		if message != "" {
			return Comment{}, projectValidation("content", message)
		}
	}
	var desired []string
	if input.ImageIDs != nil {
		var err error
		desired, err = normalizeImageIDList(*input.ImageIDs, s.commentImageLimit(), "单条评论")
		if err != nil {
			return Comment{}, err
		}
	}
	if input.Content == nil && input.ImageIDs == nil {
		return Comment{}, projectValidation("request", "至少需要修改评论内容或图片。")
	}
	if input.Version != nil && *input.Version <= 0 {
		return Comment{}, projectValidation("version", "必须提供有效的评论版本号。")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Comment{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Comment{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Comment{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Comment{}, err
	}
	if project.Archived {
		return Comment{}, ErrProjectArchived
	}
	var authorID string
	var deleted bool
	err = tx.QueryRowContext(ctx, `SELECT author_id::text,deleted_at IS NOT NULL FROM comments WHERE id=$1::bigint AND task_id=$2::bigint FOR UPDATE`,
		commentID, task.ID).Scan(&authorID, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return Comment{}, ErrNotFound
	}
	if err != nil {
		return Comment{}, err
	}
	if authorID != actor.ID {
		return Comment{}, ErrForbidden
	}
	if deleted {
		return Comment{}, ErrCommentDeleted
	}
	current, err := getCommentViewTx(ctx, tx, actor, membership, project.Archived, task.ID, commentID)
	if err != nil {
		return Comment{}, err
	}
	if input.Version != nil && *input.Version != current.Version {
		return Comment{}, ErrCommentConflict
	}
	newContent := current.Content
	contentChanged := false
	if input.Content != nil && normalizedContent != current.Content {
		newContent = normalizedContent
		contentChanged = true
	}
	desiredCount := len(current.Images)
	imagesChanged := false
	if input.ImageIDs != nil {
		desiredCount = len(desired)
		desiredSet := make(map[string]struct{}, len(desired))
		for _, id := range desired {
			desiredSet[id] = struct{}{}
		}
		currentSet := make(map[string]struct{}, len(current.Images))
		for _, image := range current.Images {
			currentSet[image.ID] = struct{}{}
		}
		imagesChanged = len(currentSet) != len(desiredSet)
		if !imagesChanged {
			for id := range desiredSet {
				if _, exists := currentSet[id]; !exists {
					imagesChanged = true
					break
				}
			}
		}
	}
	if newContent == "" && desiredCount == 0 {
		return Comment{}, projectValidation("content", "评论内容和图片不能同时为空。")
	}
	if !contentChanged && !imagesChanged {
		if err = tx.Commit(); err != nil {
			return Comment{}, err
		}
		return current, nil
	}
	var added, removed []TaskImage
	if imagesChanged {
		added, removed, err = s.attachCommentImagesTx(ctx, tx, actor.ID, project.ID, commentID, desired)
		if err != nil {
			return Comment{}, err
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE comments SET content=$1,version=version+1,edited_at=now(),updated_at=now()
		WHERE id=$2::bigint AND task_id=$3::bigint AND version=$4 AND deleted_at IS NULL`, newContent, commentID, task.ID, current.Version)
	if err != nil {
		return Comment{}, err
	}
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return Comment{}, affectedErr
	} else if affected != 1 {
		return Comment{}, ErrCommentConflict
	}
	changes := make(map[string]any)
	if contentChanged {
		changes["content"] = true
	}
	if imagesChanged {
		changes["images"] = map[string]int{"added": len(added), "removed": len(removed)}
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "comment.updated", map[string]any{"comment_id": commentID, "changes": changes}); err != nil {
		return Comment{}, err
	}
	updated, err := getCommentViewTx(ctx, tx, actor, membership, project.Archived, task.ID, commentID)
	if err != nil {
		return Comment{}, err
	}
	if err = tx.Commit(); err != nil {
		return Comment{}, err
	}
	return updated, nil
}

func (s *Postgres) DeleteComment(ctx context.Context, actorID, taskID, commentID string) (Comment, error) {
	if !validUserID(actorID) || !validUserID(taskID) || !validUserID(commentID) {
		return Comment{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Comment{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return Comment{}, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return Comment{}, err
	}
	task, membership, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return Comment{}, err
	}
	if project.Archived {
		return Comment{}, ErrProjectArchived
	}
	var authorID string
	var deleted bool
	err = tx.QueryRowContext(ctx, `SELECT author_id::text,deleted_at IS NOT NULL FROM comments WHERE id=$1::bigint AND task_id=$2::bigint FOR UPDATE`,
		commentID, task.ID).Scan(&authorID, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return Comment{}, ErrNotFound
	}
	if err != nil {
		return Comment{}, err
	}
	if authorID != actor.ID && !taskIsManager(actor, membership) {
		return Comment{}, ErrForbidden
	}
	current, err := getCommentViewTx(ctx, tx, actor, membership, project.Archived, task.ID, commentID)
	if err != nil {
		return Comment{}, err
	}
	if deleted {
		return current, nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE comments SET content='',deleted_at=now(),deleted_by=$2::bigint,version=version+1,updated_at=now()
		WHERE id=$1::bigint AND task_id=$3::bigint AND deleted_at IS NULL`, commentID, actor.ID, task.ID)
	if err != nil {
		return Comment{}, err
	}
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return Comment{}, affectedErr
	} else if affected != 1 {
		return Comment{}, ErrCommentConflict
	}
	if _, err = tx.ExecContext(ctx, `UPDATE images SET comment_id=NULL,deleted_at=now() WHERE comment_id=$1::bigint AND deleted_at IS NULL`, commentID); err != nil {
		return Comment{}, err
	}
	if err = insertTaskHistoryTx(ctx, tx, task.ID, actor.ID, "comment.deleted", map[string]any{"comment_id": commentID}); err != nil {
		return Comment{}, err
	}
	removed, err := getCommentViewTx(ctx, tx, actor, membership, project.Archived, task.ID, commentID)
	if err != nil {
		return Comment{}, err
	}
	if err = tx.Commit(); err != nil {
		return Comment{}, err
	}
	return removed, nil
}

// attachCommentImagesTx replaces the images attached to a comment atomically.
// Images removed from a comment are tombstoned so they cannot be downloaded or
// reused by their uploader; the physical cleanup job can remove them later.
func (s *Postgres) attachCommentImagesTx(ctx context.Context, tx *sql.Tx, actorID, projectID, commentID string, desired []string) ([]TaskImage, []TaskImage, error) {
	normalized, err := normalizeImageIDList(desired, s.commentImageLimit(), "单条评论")
	if err != nil {
		return nil, nil, err
	}
	desiredSet := make(map[string]struct{}, len(normalized))
	for _, id := range normalized {
		desiredSet[id] = struct{}{}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,project_id::text,task_id::text,original_name,mime_type,byte_size,created_at
		FROM images WHERE comment_id=$1::bigint AND deleted_at IS NULL ORDER BY created_at,id FOR UPDATE`, commentID)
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
		value := commentID
		item.CommentID = &value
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
	added := make([]TaskImage, 0)
	for _, id := range normalized {
		if _, exists := current[id]; exists {
			continue
		}
		item, scanErr := scanTaskImage(tx.QueryRowContext(ctx, `SELECT id::text,project_id::text,task_id::text,original_name,mime_type,byte_size,created_at
			FROM images WHERE id=$1::bigint AND project_id=$2::bigint AND task_id IS NULL AND comment_id IS NULL AND deleted_at IS NULL AND detached_at IS NULL AND uploader_id=$3::bigint FOR UPDATE`,
			id, projectID, actorID))
		if errors.Is(scanErr, sql.ErrNoRows) {
			return nil, nil, projectValidation("image_ids", "图片不存在、尚未上传成功或已被使用，请重新上传。")
		}
		if scanErr != nil {
			return nil, nil, scanErr
		}
		value := commentID
		item.CommentID = &value
		added = append(added, item)
	}
	for _, item := range removed {
		if _, err = tx.ExecContext(ctx, `UPDATE images SET comment_id=NULL,deleted_at=now() WHERE id=$1::bigint AND comment_id=$2::bigint AND deleted_at IS NULL`, item.ID, commentID); err != nil {
			return nil, nil, err
		}
	}
	for i := range added {
		result, execErr := tx.ExecContext(ctx, `UPDATE images SET comment_id=$1::bigint
			WHERE id=$2::bigint AND task_id IS NULL AND comment_id IS NULL AND deleted_at IS NULL AND detached_at IS NULL`, commentID, added[i].ID)
		if execErr != nil {
			return nil, nil, execErr
		}
		affected, affectedErr := result.RowsAffected()
		if affectedErr != nil {
			return nil, nil, affectedErr
		}
		if affected != 1 {
			return nil, nil, projectValidation("image_ids", "图片已被其他内容使用，请重新上传。")
		}
	}
	return added, removed, nil
}
