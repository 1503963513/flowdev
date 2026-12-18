package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	defaultNotificationRetentionDays = 180
	notificationStreamBatchSize      = 200
)

var ErrInvalidNotificationFilter = errors.New("invalid notification filter")

type notificationRuntime struct {
	retentionDays int
	hub           *notificationHub
}

type Notification struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	ProjectID  string     `json:"project_id,omitempty"`
	TaskID     string     `json:"task_id,omitempty"`
	ReadAt     *time.Time `json:"read_at"`
	CreatedAt  time.Time  `json:"created_at"`
	Accessible bool       `json:"accessible"`
}

type NotificationPage struct {
	Items       []Notification `json:"items"`
	Total       int            `json:"total"`
	UnreadCount int            `json:"unread_count"`
	Page        int            `json:"page"`
	PageSize    int            `json:"page_size"`
}

type NotificationReadResult struct {
	Notification Notification `json:"notification"`
	UnreadCount  int          `json:"unread_count"`
}

type NotificationReadAllResult struct {
	Updated     int64 `json:"updated"`
	UnreadCount int   `json:"unread_count"`
}

type NotificationDevice struct {
	DeviceID       string    `json:"device_id"`
	Platform       string    `json:"platform"`
	DesktopEnabled bool      `json:"desktop_enabled"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type NotificationStore interface {
	ListNotifications(context.Context, string, string, int, int) (NotificationPage, error)
	GetNotification(context.Context, string, string) (Notification, error)
	MarkNotificationRead(context.Context, string, string) (NotificationReadResult, error)
	MarkAllNotificationsRead(context.Context, string) (NotificationReadAllResult, error)
	LatestNotificationID(context.Context, string) (int64, error)
	ListNotificationsAfter(context.Context, string, int64, int) ([]Notification, error)
	SubscribeNotifications(string) (<-chan notificationHubEvent, func())
	ListNotificationDevices(context.Context, string) ([]NotificationDevice, error)
	UpsertNotificationDevice(context.Context, string, string, string, bool) (NotificationDevice, error)
}

// notificationHubEvent is internal transport for live SSE connections. New
// notifications are persisted first; the wake-up only tells subscribers to
// read the database again so access rules and redaction are applied on every
// delivery attempt.
type notificationHubEvent struct {
	action         string
	notificationID string
	readAt         *time.Time
	unreadCount    int
}

type notificationSubscriber struct {
	userID string
	events chan notificationHubEvent
}

type notificationHub struct {
	mu          sync.Mutex
	subscribers map[string]map[*notificationSubscriber]struct{}
}

func newNotificationHub() *notificationHub {
	return &notificationHub{subscribers: make(map[string]map[*notificationSubscriber]struct{})}
}

func (h *notificationHub) subscribe(userID string) (<-chan notificationHubEvent, func()) {
	subscriber := &notificationSubscriber{userID: userID, events: make(chan notificationHubEvent, 128)}
	h.mu.Lock()
	if h.subscribers[userID] == nil {
		h.subscribers[userID] = make(map[*notificationSubscriber]struct{})
	}
	h.subscribers[userID][subscriber] = struct{}{}
	h.mu.Unlock()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subscribers[userID], subscriber)
			if len(h.subscribers[userID]) == 0 {
				delete(h.subscribers, userID)
			}
			h.mu.Unlock()
		})
	}
	return subscriber.events, cancel
}

func (h *notificationHub) publish(recipients []string, event notificationHubEvent) {
	if h == nil || len(recipients) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(recipients))
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, userID := range recipients {
		if _, exists := seen[userID]; exists {
			continue
		}
		seen[userID] = struct{}{}
		for subscriber := range h.subscribers[userID] {
			select {
			case subscriber.events <- event:
			default:
				// A slow consumer will catch up from its persisted cursor on the
				// next heartbeat or reconnect.
			}
		}
	}
}

func (s *Postgres) publishInbox(recipients []string) {
	if s.notifications.hub != nil {
		s.notifications.hub.publish(recipients, notificationHubEvent{action: "inbox"})
	}
}

func loadNotificationRetentionDays() (int, error) {
	value, err := envPositiveInt("NOTIFICATION_RETENTION_DAYS", defaultNotificationRetentionDays, 36500)
	if err != nil {
		return 0, err
	}
	return int(value), nil
}

func validNotificationStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case "", "all", "unread", "read":
		return true
	default:
		return false
	}
}

const notificationSelectColumns = `n.id::text,n.kind,n.title,n.body,n.project_id::text,n.task_id::text,n.read_at,n.created_at,
	COALESCE(n.project_id IS NULL OR u.is_system_admin OR EXISTS(
		SELECT 1 FROM project_members npm JOIN users nu ON nu.id=npm.user_id AND nu.active
		WHERE npm.project_id=n.project_id AND npm.user_id=n.user_id),FALSE)`

const notificationFromJoin = ` FROM notifications n JOIN users u ON u.id=n.user_id`

func scanNotification(row rowScanner) (Notification, error) {
	var item Notification
	var projectID, taskID sql.NullString
	var readAt sql.NullTime
	if err := row.Scan(&item.ID, &item.Kind, &item.Title, &item.Body, &projectID, &taskID, &readAt, &item.CreatedAt, &item.Accessible); err != nil {
		return Notification{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if readAt.Valid {
		value := readAt.Time.UTC()
		item.ReadAt = &value
	}
	if item.Accessible {
		item.ProjectID = projectID.String
		item.TaskID = taskID.String
	} else {
		// Revoked access must not leak historical task titles, actors, project
		// identifiers or notification types. Restoring access makes the stored
		// original content visible again because the row itself is retained.
		item.Kind = "restricted"
		item.Title = "通知内容不可访问"
		item.Body = "你当前无权查看该消息关联的任务或项目内容。"
	}
	return item, nil
}

func (s *Postgres) ListNotifications(ctx context.Context, userID, status string, page, pageSize int) (NotificationPage, error) {
	if !validUserID(userID) {
		return NotificationPage{}, ErrNotFound
	}
	if !validNotificationStatus(status) || page < 1 || pageSize < 1 || pageSize > 200 {
		return NotificationPage{}, ErrInvalidNotificationFilter
	}
	status = strings.TrimSpace(status)
	filter := `n.user_id=$1::bigint`
	switch status {
	case "unread":
		filter += ` AND n.read_at IS NULL`
	case "read":
		filter += ` AND n.read_at IS NOT NULL`
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return NotificationPage{}, err
	}
	defer tx.Rollback()
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM notifications n WHERE `+filter, userID).Scan(&total); err != nil {
		return NotificationPage{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+notificationSelectColumns+notificationFromJoin+` WHERE `+filter+`
		ORDER BY n.created_at DESC,n.id DESC LIMIT $2 OFFSET $3`, userID, pageSize, (page-1)*pageSize)
	if err != nil {
		return NotificationPage{}, err
	}
	items := make([]Notification, 0)
	for rows.Next() {
		item, scanErr := scanNotification(rows)
		if scanErr != nil {
			rows.Close()
			return NotificationPage{}, scanErr
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return NotificationPage{}, err
	}
	if err = rows.Close(); err != nil {
		return NotificationPage{}, err
	}
	var unread int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE user_id=$1::bigint AND read_at IS NULL`, userID).Scan(&unread); err != nil {
		return NotificationPage{}, err
	}
	if err = tx.Commit(); err != nil {
		return NotificationPage{}, err
	}
	return NotificationPage{Items: items, Total: total, UnreadCount: unread, Page: page, PageSize: pageSize}, nil
}

func (s *Postgres) GetNotification(ctx context.Context, userID, notificationID string) (Notification, error) {
	if !validUserID(userID) || !validUserID(notificationID) {
		return Notification{}, ErrNotFound
	}
	item, err := scanNotification(s.db.QueryRowContext(ctx, `SELECT `+notificationSelectColumns+notificationFromJoin+`
		WHERE n.user_id=$1::bigint AND n.id=$2::bigint`, userID, notificationID))
	if errors.Is(err, sql.ErrNoRows) {
		return Notification{}, ErrNotFound
	}
	return item, err
}

func (s *Postgres) LatestNotificationID(ctx context.Context, userID string) (int64, error) {
	var latest int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM notifications WHERE user_id=$1::bigint`, userID).Scan(&latest)
	return latest, err
}

func (s *Postgres) ListNotificationsAfter(ctx context.Context, userID string, afterID int64, limit int) ([]Notification, error) {
	if limit <= 0 || limit > notificationStreamBatchSize {
		limit = notificationStreamBatchSize
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+notificationSelectColumns+notificationFromJoin+`
		WHERE n.user_id=$1::bigint AND u.active AND n.id>$2::bigint ORDER BY n.id ASC LIMIT $3`, userID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Notification, 0)
	for rows.Next() {
		item, scanErr := scanNotification(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Postgres) SubscribeNotifications(userID string) (<-chan notificationHubEvent, func()) {
	return s.notifications.hub.subscribe(userID)
}

func (s *Postgres) MarkNotificationRead(ctx context.Context, userID, notificationID string) (NotificationReadResult, error) {
	if !validUserID(userID) || !validUserID(notificationID) {
		return NotificationReadResult{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return NotificationReadResult{}, err
	}
	defer tx.Rollback()
	var readAt time.Time
	err = tx.QueryRowContext(ctx, `UPDATE notifications SET read_at=COALESCE(read_at,now())
		WHERE id=$2::bigint AND user_id=$1::bigint RETURNING read_at`, userID, notificationID).Scan(&readAt)
	if errors.Is(err, sql.ErrNoRows) {
		return NotificationReadResult{}, ErrNotFound
	}
	if err != nil {
		return NotificationReadResult{}, err
	}
	item, err := scanNotification(tx.QueryRowContext(ctx, `SELECT `+notificationSelectColumns+notificationFromJoin+`
		WHERE n.user_id=$1::bigint AND n.id=$2::bigint`, userID, notificationID))
	if err != nil {
		return NotificationReadResult{}, err
	}
	var unread int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE user_id=$1::bigint AND read_at IS NULL`, userID).Scan(&unread); err != nil {
		return NotificationReadResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return NotificationReadResult{}, err
	}
	readUTC := readAt.UTC()
	s.notifications.hub.publish([]string{userID}, notificationHubEvent{
		action: "read", notificationID: item.ID, readAt: &readUTC, unreadCount: unread,
	})
	return NotificationReadResult{Notification: item, UnreadCount: unread}, nil
}

func (s *Postgres) MarkAllNotificationsRead(ctx context.Context, userID string) (NotificationReadAllResult, error) {
	if !validUserID(userID) {
		return NotificationReadAllResult{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return NotificationReadAllResult{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE notifications SET read_at=now() WHERE user_id=$1::bigint AND read_at IS NULL`, userID)
	if err != nil {
		return NotificationReadAllResult{}, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return NotificationReadAllResult{}, err
	}
	var unread int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE user_id=$1::bigint AND read_at IS NULL`, userID).Scan(&unread); err != nil {
		return NotificationReadAllResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return NotificationReadAllResult{}, err
	}
	s.notifications.hub.publish([]string{userID}, notificationHubEvent{action: "read_all", unreadCount: unread})
	return NotificationReadAllResult{Updated: updated, UnreadCount: unread}, nil
}

func normalizeNotificationDeviceID(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return "", "设备标识不能为空且不能超过 128 个字符。"
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':' {
			continue
		}
		return "", "设备标识只能包含字母、数字、连字符、下划线、点或冒号。"
	}
	return value, ""
}

func normalizeNotificationPlatform(value string) (string, string) {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "", "windows", "macos", "web":
		return value, ""
	default:
		return "", "通知设备平台必须为 windows、macos 或 web。"
	}
}

func (s *Postgres) ListNotificationDevices(ctx context.Context, userID string) ([]NotificationDevice, error) {
	if !validUserID(userID) {
		return nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, `SELECT device_id,platform,desktop_enabled,updated_at
		FROM notification_devices WHERE user_id=$1::bigint ORDER BY updated_at DESC,device_id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]NotificationDevice, 0)
	for rows.Next() {
		var item NotificationDevice
		if err = rows.Scan(&item.DeviceID, &item.Platform, &item.DesktopEnabled, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.UpdatedAt = item.UpdatedAt.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Postgres) UpsertNotificationDevice(ctx context.Context, userID, deviceID, platform string, desktopEnabled bool) (NotificationDevice, error) {
	if !validUserID(userID) {
		return NotificationDevice{}, ErrNotFound
	}
	deviceID, message := normalizeNotificationDeviceID(deviceID)
	if message != "" {
		return NotificationDevice{}, projectValidation("device_id", message)
	}
	platform, message = normalizeNotificationPlatform(platform)
	if message != "" {
		return NotificationDevice{}, projectValidation("platform", message)
	}
	var item NotificationDevice
	err := s.db.QueryRowContext(ctx, `INSERT INTO notification_devices(user_id,device_id,platform,desktop_enabled)
		VALUES($1::bigint,$2,$3,$4)
		ON CONFLICT(user_id,device_id) DO UPDATE SET
			platform=CASE WHEN $3='' THEN notification_devices.platform ELSE $3 END,
			desktop_enabled=$4,updated_at=now()
		RETURNING device_id,platform,desktop_enabled,updated_at`, userID, deviceID, platform, desktopEnabled).
		Scan(&item.DeviceID, &item.Platform, &item.DesktopEnabled, &item.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return NotificationDevice{}, ErrNotFound
	}
	if err != nil {
		return NotificationDevice{}, err
	}
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

type notificationDraft struct {
	UserID    string
	Kind      string
	ProjectID string
	TaskID    string
	ActorID   string
	Title     string
	Body      string
}

func nullableParam(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// insertNotificationsTx both persists a notification and enforces delivery-time
// access: the recipient must be active and either be a system administrator or
// currently belong to the target project. A missing row is intentional rather
// than an error when a former member is no longer eligible.
func insertNotificationsTx(ctx context.Context, tx *sql.Tx, drafts []notificationDraft) ([]string, error) {
	seen := make(map[string]struct{}, len(drafts))
	recipients := make([]string, 0, len(drafts))
	for _, draft := range drafts {
		if !validUserID(draft.UserID) || strings.TrimSpace(draft.Kind) == "" || strings.TrimSpace(draft.Title) == "" {
			continue
		}
		key := draft.UserID + "\x00" + draft.Kind + "\x00" + draft.TaskID
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		var notificationID string
		err := tx.QueryRowContext(ctx, `INSERT INTO notifications(user_id,kind,project_id,task_id,actor_id,title,body)
			SELECT recipient.id::bigint,$2,$3::bigint,$4::bigint,$5::bigint,$6,$7
			FROM users recipient
			WHERE recipient.id=$1::bigint AND recipient.active
			AND ($3::bigint IS NULL OR recipient.is_system_admin OR EXISTS(
				SELECT 1 FROM project_members pm WHERE pm.project_id=$3::bigint AND pm.user_id=recipient.id))
			RETURNING id::text`,
			draft.UserID, draft.Kind, nullableParam(draft.ProjectID), nullableParam(draft.TaskID), nullableParam(draft.ActorID), draft.Title, draft.Body).Scan(&notificationID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		recipients = append(recipients, draft.UserID)
	}
	return recipients, nil
}

// NotifySystemAdmins persists a durable message for every active system
// administrator. Disk-space and backup jobs use this entry point; the project
// and task are intentionally absent because the alert is operational.
func (s *Postgres) NotifySystemAdmins(ctx context.Context, kind, title, body string) ([]string, error) {
	kind = strings.TrimSpace(kind)
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if kind == "" || len(kind) > 100 || title == "" || len([]rune(title)) > 200 || len([]rune(body)) > 4000 {
		return nil, fmt.Errorf("invalid system notification")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text FROM users WHERE active AND is_system_admin ORDER BY id`)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	drafts := make([]notificationDraft, 0, len(ids))
	for _, id := range ids {
		drafts = append(drafts, notificationDraft{UserID: id, Kind: kind, Title: title, Body: body})
	}
	recipients, err := insertNotificationsTx(ctx, tx, drafts)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.publishInbox(recipients)
	return recipients, nil
}
