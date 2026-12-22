package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/bcrypt"
)

var ErrUnauthorized = errors.New("unauthorized")
var ErrInvalidPassword = errors.New("invalid password")

type User struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	SystemAdmin bool   `json:"is_system_admin"`
}
type Session struct {
	Token              string `json:"token,omitempty"`
	MustChangePassword bool   `json:"must_change_password"`
	User               User   `json:"user"`
}
type Store interface {
	Login(context.Context, string, string, bool) (Session, error)
	Me(context.Context, string) (Session, error)
	ChangePassword(context.Context, string, string, string) (Session, error)
	Logout(context.Context, string) error
}
type Postgres struct {
	db            *sql.DB
	images        imageConfig
	notifications notificationRuntime
}

func Open(ctx context.Context, url string) (*Postgres, error) {
	if url == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	pool, err := loadDatabasePoolConfig()
	if err != nil {
		return nil, fmt.Errorf("database pool configuration: %w", err)
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(pool.MaxOpen)
	db.SetMaxIdleConns(pool.MaxIdle)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect database: %w", err)
	}
	images, err := loadImageConfig()
	if err != nil {
		db.Close()
		return nil, err
	}
	retentionDays, err := loadNotificationRetentionDays()
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Postgres{db: db, images: images, notifications: notificationRuntime{retentionDays: retentionDays, hub: newNotificationHub()}}, nil
}
func (s *Postgres) Close() { _ = s.db.Close() }
func validPassword(p string) bool {
	return utf8.ValidString(p) && utf8.RuneCountInString(p) >= 12 && len(p) <= 1024
}
func passwordInput(p string) []byte {
	sum := sha256.Sum256([]byte("flowdev-password-v1\x00" + p))
	return []byte(base64.RawStdEncoding.EncodeToString(sum[:]))
}
func hashPassword(p string) (string, error) {
	h, err := bcrypt.GenerateFromPassword(passwordInput(p), bcrypt.DefaultCost)
	return string(h), err
}
func matches(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), passwordInput(password)) == nil
}
func newToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, tokenHash(token), nil
}
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Postgres) Initialize(ctx context.Context, username, password string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(781032144)`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS users (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY, username TEXT NOT NULL UNIQUE,
		display_name TEXT NOT NULL, password_hash TEXT NOT NULL, must_change_password BOOLEAN NOT NULL DEFAULT TRUE,
		active BOOLEAN NOT NULL DEFAULT TRUE, is_system_admin BOOLEAN NOT NULL DEFAULT FALSE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		ALTER TABLE users ADD COLUMN IF NOT EXISTS temporary_password_expires_at TIMESTAMPTZ;
		ALTER TABLE users ADD COLUMN IF NOT EXISTS is_system_admin BOOLEAN NOT NULL DEFAULT FALSE;
		UPDATE users SET is_system_admin=TRUE WHERE id=(SELECT id FROM users ORDER BY id LIMIT 1)
		AND NOT EXISTS (SELECT 1 FROM users WHERE is_system_admin);
		CREATE UNIQUE INDEX IF NOT EXISTS users_username_ci_idx ON users(lower(username));
		CREATE TABLE IF NOT EXISTS sessions (
		token_hash TEXT PRIMARY KEY, user_id BIGINT NOT NULL REFERENCES users(id),
		expires_at TIMESTAMPTZ NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE INDEX IF NOT EXISTS sessions_user_idx ON sessions(user_id);
		CREATE TABLE IF NOT EXISTS audit_logs (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		actor_id BIGINT NOT NULL REFERENCES users(id), target_user_id BIGINT REFERENCES users(id),
		action TEXT NOT NULL, details JSONB NOT NULL DEFAULT '{}'::jsonb,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE INDEX IF NOT EXISTS audit_logs_created_idx ON audit_logs(created_at DESC, id DESC);
		CREATE TABLE IF NOT EXISTS projects (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '', archived BOOLEAN NOT NULL DEFAULT FALSE,
		created_by BIGINT NOT NULL REFERENCES users(id),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		ALTER TABLE projects ADD COLUMN IF NOT EXISTS categories_initialized BOOLEAN NOT NULL DEFAULT FALSE;
		CREATE UNIQUE INDEX IF NOT EXISTS projects_name_ci_idx ON projects(lower(name));
		CREATE TABLE IF NOT EXISTS project_categories (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		project_id BIGINT NOT NULL REFERENCES projects(id), name TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE UNIQUE INDEX IF NOT EXISTS project_categories_name_ci_idx ON project_categories(project_id,lower(name));
		CREATE INDEX IF NOT EXISTS project_categories_project_idx ON project_categories(project_id,id);
		INSERT INTO project_categories(project_id,name)
		SELECT p.id,v.name FROM projects p CROSS JOIN (VALUES ('功能需求'),('缺陷问题'),('优化改进'),('其他')) AS v(name)
		WHERE p.categories_initialized=FALSE
		AND NOT EXISTS (SELECT 1 FROM project_categories c WHERE c.project_id=p.id AND lower(c.name)=lower(v.name))
		ON CONFLICT DO NOTHING;
		UPDATE projects SET categories_initialized=TRUE WHERE categories_initialized=FALSE;
		CREATE TABLE IF NOT EXISTS project_labels (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		project_id BIGINT NOT NULL REFERENCES projects(id), name TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE UNIQUE INDEX IF NOT EXISTS project_labels_name_ci_idx ON project_labels(project_id,lower(name));
		CREATE INDEX IF NOT EXISTS project_labels_project_idx ON project_labels(project_id,id);
		CREATE TABLE IF NOT EXISTS project_members (
		project_id BIGINT NOT NULL REFERENCES projects(id),
		user_id BIGINT NOT NULL REFERENCES users(id),
		project_role TEXT NOT NULL CHECK(project_role IN ('member','project_admin')),
		added_by BIGINT NOT NULL REFERENCES users(id),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY(project_id,user_id));
		CREATE INDEX IF NOT EXISTS project_members_user_idx ON project_members(user_id);
		CREATE TABLE IF NOT EXISTS project_repositories (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		project_id BIGINT NOT NULL REFERENCES projects(id), name TEXT NOT NULL, url TEXT NOT NULL,
		created_by BIGINT NOT NULL REFERENCES users(id),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE UNIQUE INDEX IF NOT EXISTS project_repositories_name_ci_idx ON project_repositories(project_id,lower(name));
		CREATE TABLE IF NOT EXISTS project_activity (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		project_id BIGINT NOT NULL REFERENCES projects(id), actor_id BIGINT NOT NULL REFERENCES users(id),
		action TEXT NOT NULL, details JSONB NOT NULL DEFAULT '{}'::jsonb,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE INDEX IF NOT EXISTS project_activity_project_idx ON project_activity(project_id,created_at DESC,id DESC);
		CREATE SEQUENCE IF NOT EXISTS task_number_seq;
		CREATE TABLE IF NOT EXISTS tasks (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		task_number TEXT NOT NULL UNIQUE,
		project_id BIGINT NOT NULL REFERENCES projects(id),
		title TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		priority TEXT NOT NULL DEFAULT 'normal' CHECK(priority IN ('low','normal','high','urgent')),
		status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','in_progress','pending_acceptance','completed','cancelled')),
		due_at TIMESTAMPTZ,
		created_by BIGINT NOT NULL REFERENCES users(id),
		assignee_id BIGINT REFERENCES users(id),
		version BIGINT NOT NULL DEFAULT 1,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		category_id BIGINT REFERENCES project_categories(id),
		parent_task_id BIGINT REFERENCES tasks(id));
		ALTER TABLE tasks ADD COLUMN IF NOT EXISTS category_id BIGINT REFERENCES project_categories(id);
		ALTER TABLE tasks ADD COLUMN IF NOT EXISTS parent_task_id BIGINT REFERENCES tasks(id);
		CREATE INDEX IF NOT EXISTS tasks_category_idx ON tasks(category_id) WHERE category_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS tasks_parent_idx ON tasks(parent_task_id,created_at,id) WHERE parent_task_id IS NOT NULL;
		CREATE TABLE IF NOT EXISTS task_relations (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		project_id BIGINT NOT NULL REFERENCES projects(id),
		source_task_id BIGINT NOT NULL REFERENCES tasks(id),
		target_task_id BIGINT NOT NULL REFERENCES tasks(id),
		kind TEXT NOT NULL CHECK(kind IN ('related','blocked_by')),
		created_by BIGINT NOT NULL REFERENCES users(id),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		CONSTRAINT task_relations_distinct_tasks CHECK(source_task_id<>target_task_id),
		CONSTRAINT task_relations_related_order CHECK(kind<>'related' OR source_task_id<target_task_id),
		CONSTRAINT task_relations_unique UNIQUE(source_task_id,target_task_id,kind));
		CREATE INDEX IF NOT EXISTS task_relations_source_idx ON task_relations(source_task_id,id);
		CREATE INDEX IF NOT EXISTS task_relations_target_idx ON task_relations(target_task_id,id);
		CREATE OR REPLACE FUNCTION flowdev_validate_task_relation() RETURNS TRIGGER AS $flowdev_relation$
		DECLARE source_project BIGINT; target_project BIGINT; source_parent BIGINT; target_parent BIGINT; has_cycle BOOLEAN;
		BEGIN
			IF NEW.source_task_id=NEW.target_task_id THEN
				RAISE EXCEPTION 'task cannot relate to itself' USING ERRCODE='23514';
			END IF;
			SELECT project_id,parent_task_id INTO source_project,source_parent FROM tasks WHERE id=NEW.source_task_id;
			IF NOT FOUND THEN RAISE EXCEPTION 'source task does not exist' USING ERRCODE='23503'; END IF;
			SELECT project_id,parent_task_id INTO target_project,target_parent FROM tasks WHERE id=NEW.target_task_id;
			IF NOT FOUND THEN RAISE EXCEPTION 'target task does not exist' USING ERRCODE='23503'; END IF;
			IF source_project<>NEW.project_id OR target_project<>NEW.project_id THEN
				RAISE EXCEPTION 'task relations must belong to one project' USING ERRCODE='23514';
			END IF;
			IF NEW.kind='related' AND NEW.source_task_id>NEW.target_task_id THEN
				RAISE EXCEPTION 'ordinary relations use sorted task ids' USING ERRCODE='23514';
			END IF;
			IF NEW.kind='blocked_by' AND (source_parent=NEW.target_task_id OR target_parent=NEW.source_task_id) THEN
				RAISE EXCEPTION 'parent and child tasks cannot block each other' USING ERRCODE='23514';
			END IF;
			IF NEW.kind='blocked_by' THEN
				WITH RECURSIVE reachable(task_id) AS (
					SELECT r.target_task_id FROM task_relations r WHERE r.project_id=NEW.project_id AND r.kind='blocked_by' AND r.source_task_id=NEW.target_task_id
					UNION
					SELECT r.target_task_id FROM task_relations r JOIN reachable v ON r.source_task_id=v.task_id WHERE r.project_id=NEW.project_id AND r.kind='blocked_by'
				) SELECT EXISTS(SELECT 1 FROM reachable WHERE task_id=NEW.source_task_id) INTO has_cycle;
				IF has_cycle THEN RAISE EXCEPTION 'task relations cannot form a dependency cycle' USING ERRCODE='23514'; END IF;
			END IF;
			RETURN NEW;
		END;
		$flowdev_relation$ LANGUAGE plpgsql;
		DROP TRIGGER IF EXISTS flowdev_task_relation_guard ON task_relations;
		CREATE TRIGGER flowdev_task_relation_guard BEFORE INSERT OR UPDATE ON task_relations
		FOR EACH ROW EXECUTE FUNCTION flowdev_validate_task_relation();
		CREATE OR REPLACE FUNCTION flowdev_validate_task_parent() RETURNS TRIGGER AS $flowdev_parent$
		DECLARE parent_project BIGINT; parent_parent BIGINT;
		BEGIN
			IF TG_OP='UPDATE' AND NEW.project_id IS DISTINCT FROM OLD.project_id THEN
				RAISE EXCEPTION 'task project is immutable' USING ERRCODE='23514';
			END IF;
			IF TG_OP='UPDATE' AND NEW.parent_task_id IS DISTINCT FROM OLD.parent_task_id THEN
				RAISE EXCEPTION 'task parent is immutable' USING ERRCODE='23514';
			END IF;
			IF NEW.parent_task_id IS NULL THEN RETURN NEW; END IF;
			IF NEW.parent_task_id=NEW.id THEN
				RAISE EXCEPTION 'task cannot be its own parent' USING ERRCODE='23514';
			END IF;
			SELECT project_id,parent_task_id INTO parent_project,parent_parent FROM tasks WHERE id=NEW.parent_task_id;
			IF NOT FOUND THEN
				RAISE EXCEPTION 'parent task does not exist' USING ERRCODE='23503';
			END IF;
			IF parent_project<>NEW.project_id THEN
				RAISE EXCEPTION 'parent and child must belong to the same project' USING ERRCODE='23514';
			END IF;
			IF parent_parent IS NOT NULL THEN
				RAISE EXCEPTION 'only one subtask level is allowed' USING ERRCODE='23514';
			END IF;
			RETURN NEW;
		END;
		$flowdev_parent$ LANGUAGE plpgsql;
		DROP TRIGGER IF EXISTS flowdev_task_parent_guard ON tasks;
		CREATE TRIGGER flowdev_task_parent_guard BEFORE INSERT OR UPDATE OF parent_task_id,project_id ON tasks
		FOR EACH ROW EXECUTE FUNCTION flowdev_validate_task_parent();
		CREATE INDEX IF NOT EXISTS tasks_project_idx ON tasks(project_id,updated_at DESC,id DESC);
		CREATE INDEX IF NOT EXISTS tasks_assignee_idx ON tasks(assignee_id,status);
		CREATE INDEX IF NOT EXISTS tasks_creator_idx ON tasks(created_by,updated_at DESC,id DESC);
		CREATE INDEX IF NOT EXISTS tasks_due_idx ON tasks(due_at) WHERE status NOT IN ('completed','cancelled');
		CREATE TABLE IF NOT EXISTS task_labels (
		task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		label_id BIGINT NOT NULL REFERENCES project_labels(id) ON DELETE CASCADE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY(task_id,label_id));
		CREATE INDEX IF NOT EXISTS task_labels_label_idx ON task_labels(label_id,task_id);
		CREATE TABLE IF NOT EXISTS task_checklists (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		title TEXT NOT NULL,
		position INTEGER NOT NULL DEFAULT 0 CHECK(position >= 0),
		version BIGINT NOT NULL DEFAULT 1 CHECK(version > 0),
		created_by BIGINT NOT NULL REFERENCES users(id),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		ALTER TABLE task_checklists ADD COLUMN IF NOT EXISTS position INTEGER NOT NULL DEFAULT 0;
		CREATE INDEX IF NOT EXISTS task_checklists_task_idx ON task_checklists(task_id,position,created_at,id);
		CREATE TABLE IF NOT EXISTS task_checklist_items (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		checklist_id BIGINT NOT NULL REFERENCES task_checklists(id) ON DELETE CASCADE,
		title TEXT NOT NULL,
		completed BOOLEAN NOT NULL DEFAULT FALSE,
		version BIGINT NOT NULL DEFAULT 1 CHECK(version > 0),
		position INTEGER NOT NULL DEFAULT 0 CHECK(position >= 0),
		last_operator_id BIGINT NOT NULL REFERENCES users(id),
		operated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		ALTER TABLE task_checklist_items ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1;
		CREATE INDEX IF NOT EXISTS task_checklist_items_order_idx ON task_checklist_items(checklist_id,position,id);
		CREATE TABLE IF NOT EXISTS checklist_templates (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		scope TEXT NOT NULL CHECK(scope IN ('system','project')),
		project_id BIGINT REFERENCES projects(id) ON DELETE CASCADE,
		title TEXT NOT NULL,
		version BIGINT NOT NULL DEFAULT 1 CHECK(version > 0),
		system_key TEXT UNIQUE,
		created_by BIGINT NOT NULL REFERENCES users(id),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		deleted_at TIMESTAMPTZ,
		CHECK((scope='system' AND project_id IS NULL) OR (scope='project' AND project_id IS NOT NULL)));
		CREATE INDEX IF NOT EXISTS checklist_templates_system_idx ON checklist_templates(created_at,id) WHERE scope='system' AND deleted_at IS NULL;
		CREATE INDEX IF NOT EXISTS checklist_templates_project_idx ON checklist_templates(project_id,created_at,id) WHERE scope='project' AND deleted_at IS NULL;
		CREATE TABLE IF NOT EXISTS checklist_template_items (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		template_id BIGINT NOT NULL REFERENCES checklist_templates(id) ON DELETE CASCADE,
		title TEXT NOT NULL,
		position INTEGER NOT NULL DEFAULT 0 CHECK(position >= 0));
		CREATE INDEX IF NOT EXISTS checklist_template_items_order_idx ON checklist_template_items(template_id,position,id);
		CREATE TABLE IF NOT EXISTS task_history (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		task_id BIGINT NOT NULL REFERENCES tasks(id),
		actor_id BIGINT NOT NULL REFERENCES users(id),
		action TEXT NOT NULL,
		details JSONB NOT NULL DEFAULT '{}'::jsonb,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE INDEX IF NOT EXISTS task_history_task_idx ON task_history(task_id,created_at DESC,id DESC);
		CREATE INDEX IF NOT EXISTS task_history_created_idx ON task_history(created_at DESC,id DESC);
		CREATE TABLE IF NOT EXISTS comments (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		task_id BIGINT NOT NULL REFERENCES tasks(id),
		author_id BIGINT NOT NULL REFERENCES users(id),
		content TEXT NOT NULL DEFAULT '',
		version BIGINT NOT NULL DEFAULT 1,
		edited_at TIMESTAMPTZ,
		deleted_at TIMESTAMPTZ,
		deleted_by BIGINT REFERENCES users(id),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE INDEX IF NOT EXISTS comments_task_idx ON comments(task_id,created_at DESC,id DESC);
		CREATE TABLE IF NOT EXISTS images (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		project_id BIGINT NOT NULL REFERENCES projects(id),
		uploader_id BIGINT NOT NULL REFERENCES users(id),
		task_id BIGINT REFERENCES tasks(id),
		comment_id BIGINT REFERENCES comments(id),
		original_name TEXT NOT NULL,
		mime_type TEXT NOT NULL CHECK(mime_type IN ('image/png','image/jpeg','image/gif','image/webp')),
		byte_size BIGINT NOT NULL CHECK(byte_size > 0),
		storage_path TEXT NOT NULL UNIQUE,
		deleted_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		ALTER TABLE images ADD COLUMN IF NOT EXISTS comment_id BIGINT REFERENCES comments(id);
		ALTER TABLE images ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
		ALTER TABLE images ADD COLUMN IF NOT EXISTS detached_at TIMESTAMPTZ;
		CREATE INDEX IF NOT EXISTS images_cleanup_idx ON images(id) WHERE deleted_at IS NOT NULL OR detached_at IS NOT NULL;
		CREATE INDEX IF NOT EXISTS images_task_idx ON images(task_id,created_at,id);
		CREATE INDEX IF NOT EXISTS images_comment_idx ON images(comment_id,created_at,id) WHERE comment_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS images_staged_idx ON images(uploader_id,created_at) WHERE task_id IS NULL;
		CREATE TABLE IF NOT EXISTS notifications (
		id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		user_id BIGINT NOT NULL REFERENCES users(id),
		kind TEXT NOT NULL,
		project_id BIGINT REFERENCES projects(id),
		task_id BIGINT REFERENCES tasks(id),
		actor_id BIGINT REFERENCES users(id),
		title TEXT NOT NULL,
		body TEXT NOT NULL,
		read_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE INDEX IF NOT EXISTS notifications_user_created_idx ON notifications(user_id,created_at DESC,id DESC);
		CREATE INDEX IF NOT EXISTS notifications_user_unread_idx ON notifications(user_id,id) WHERE read_at IS NULL;
		CREATE INDEX IF NOT EXISTS notifications_created_idx ON notifications(created_at,id);
		CREATE TABLE IF NOT EXISTS notification_devices (
		user_id BIGINT NOT NULL REFERENCES users(id),
		device_id TEXT NOT NULL,
		platform TEXT NOT NULL DEFAULT '',
		desktop_enabled BOOLEAN NOT NULL DEFAULT TRUE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY(user_id,device_id));
		CREATE TABLE IF NOT EXISTS task_due_reminders (
		task_id BIGINT PRIMARY KEY REFERENCES tasks(id),
		due_at TIMESTAMPTZ NOT NULL,
		lead_sent BOOLEAN NOT NULL DEFAULT FALSE,
		due_sent BOOLEAN NOT NULL DEFAULT FALSE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		CREATE INDEX IF NOT EXISTS task_due_reminders_due_idx ON task_due_reminders(due_at) WHERE due_sent=FALSE;`)
	if err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM task_due_reminders r USING tasks t
		WHERE r.task_id=t.id AND t.due_at IS NOT NULL AND r.due_at IS DISTINCT FROM t.due_at;
		INSERT INTO task_due_reminders(task_id,due_at)
		SELECT id,due_at FROM tasks
		WHERE due_at IS NOT NULL AND status NOT IN ('completed','cancelled')
		ON CONFLICT(task_id) DO NOTHING;`); err != nil {
		return fmt.Errorf("initialize task reminders: %w", err)
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		username = strings.TrimSpace(username)
		if username == "" || !validPassword(password) {
			return errors.New("initial administrator username and password of at least 12 characters are required")
		}
		hash, err := hashPassword(password)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO users(username, display_name, password_hash, temporary_password_expires_at, is_system_admin) VALUES($1,$1,$2,now()+interval '7 days',TRUE)`, username, hash); err != nil {
			return err
		}
	}
	if err = seedChecklistTemplates(ctx, tx); err != nil {
		return fmt.Errorf("seed checklist templates: %w", err)
	}
	return tx.Commit()
}

func (s *Postgres) Login(ctx context.Context, username, password string, remember bool) (Session, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	var u User
	var hash string
	var must bool
	err = tx.QueryRowContext(ctx, `SELECT id::text,username,display_name,is_system_admin,password_hash,must_change_password FROM users WHERE lower(username)=lower($1) AND active AND (NOT must_change_password OR temporary_password_expires_at IS NULL OR temporary_password_expires_at > now()) FOR UPDATE`, strings.TrimSpace(username)).Scan(&u.ID, &u.Username, &u.DisplayName, &u.SystemAdmin, &hash, &must)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrUnauthorized
	}
	if err != nil {
		return Session{}, err
	}
	if !matches(hash, password) {
		return Session{}, ErrUnauthorized
	}
	token, digest, err := newToken()
	if err != nil {
		return Session{}, err
	}
	lifetime := 12 * time.Hour
	if remember {
		lifetime = 30 * 24 * time.Hour
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+($3 * interval '1 second'))`, digest, u.ID, int64(lifetime.Seconds()))
	if err != nil {
		return Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, err
	}
	return Session{Token: token, MustChangePassword: must, User: u}, nil
}
func (s *Postgres) Me(ctx context.Context, token string) (Session, error) {
	var result Session
	err := s.db.QueryRowContext(ctx, `SELECT u.id::text,u.username,u.display_name,u.is_system_admin,u.must_change_password FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now() AND u.active`, tokenHash(token)).Scan(&result.User.ID, &result.User.Username, &result.User.DisplayName, &result.User.SystemAdmin, &result.MustChangePassword)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrUnauthorized
	}
	return result, err
}
func (s *Postgres) ChangePassword(ctx context.Context, token, old, next string) (Session, error) {
	if !validPassword(next) {
		return Session{}, ErrInvalidPassword
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	var result Session
	var hash string
	var expiry time.Time
	err = tx.QueryRowContext(ctx, `SELECT u.id::text,u.username,u.display_name,u.is_system_admin,u.password_hash,s.expires_at FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now() AND u.active FOR UPDATE OF u`, tokenHash(token)).Scan(&result.User.ID, &result.User.Username, &result.User.DisplayName, &result.User.SystemAdmin, &hash, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrUnauthorized
	}
	if err != nil {
		return Session{}, err
	}
	if !matches(hash, old) {
		return Session{}, ErrUnauthorized
	}
	newHash, err := hashPassword(next)
	if err != nil {
		return Session{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE users SET password_hash=$1,must_change_password=false,temporary_password_expires_at=NULL WHERE id=$2`, newHash, result.User.ID); err != nil {
		return Session{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, result.User.ID); err != nil {
		return Session{}, err
	}
	newRaw, digest, err := newToken()
	if err != nil {
		return Session{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,$3)`, digest, result.User.ID, expiry); err != nil {
		return Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, err
	}
	result.Token = newRaw
	return result, nil
}
func (s *Postgres) Logout(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=$1`, tokenHash(token))
	return err
}
