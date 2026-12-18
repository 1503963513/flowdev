package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrForbidden   = errors.New("forbidden")
	ErrNotFound    = errors.New("not found")
	ErrConflict    = errors.New("conflict")
	ErrLastAdmin   = errors.New("at least one active system administrator is required")
	ErrInvalidName = errors.New("invalid account field")
)

type FieldError struct {
	Line    int    `json:"line,omitempty"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

type ValidationErrors struct {
	Errors []FieldError `json:"errors"`
}

func (e *ValidationErrors) Error() string { return "validation failed" }

type AdminUser struct {
	ID                         string     `json:"id"`
	Username                   string     `json:"username"`
	DisplayName                string     `json:"display_name"`
	Active                     bool       `json:"active"`
	SystemAdmin                bool       `json:"is_system_admin"`
	MustChangePassword         bool       `json:"must_change_password"`
	TemporaryPasswordExpiresAt *time.Time `json:"temporary_password_expires_at,omitempty"`
	LockedUntil                *time.Time `json:"locked_until,omitempty"`
	CreatedAt                  time.Time  `json:"created_at"`
}

type CreateAccountInput struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	SystemAdmin bool   `json:"is_system_admin,omitempty"`
}

type Credential struct {
	User              AdminUser `json:"user"`
	TemporaryPassword string    `json:"temporary_password"`
}

type UserFilter struct {
	Query    string
	Active   *bool
	Page     int
	PageSize int
}

type UserPage struct {
	Items    []AdminUser `json:"items"`
	Total    int         `json:"total"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
}

type AuditEntry struct {
	ID                string          `json:"id"`
	ActorID           string          `json:"actor_id"`
	ActorUsername     string          `json:"actor_username"`
	ActorDisplayName  string          `json:"actor_display_name"`
	TargetUserID      *string         `json:"target_user_id,omitempty"`
	TargetUsername    *string         `json:"target_username,omitempty"`
	TargetDisplayName *string         `json:"target_display_name,omitempty"`
	TargetActive      *bool           `json:"target_active,omitempty"`
	TargetSystemAdmin *bool           `json:"target_system_admin,omitempty"`
	Action            string          `json:"action"`
	Details           json.RawMessage `json:"details"`
	CreatedAt         time.Time       `json:"created_at"`
}

type AuditFilter struct {
	Action   string
	Page     int
	PageSize int
}

type AuditPage struct {
	Items    []AuditEntry `json:"items"`
	Total    int          `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"page_size"`
}

// AccountStore is implemented by the durable store and contains account management operations.
type AccountStore interface {
	ListUsers(context.Context, string, UserFilter) (UserPage, error)
	CreateUsers(context.Context, string, []CreateAccountInput) ([]Credential, error)
	ResetPassword(context.Context, string, string) (Credential, error)
	SetUserActive(context.Context, string, string, bool) (AdminUser, error)
	SetSystemAdmin(context.Context, string, string, bool) (AdminUser, error)
	UnlockUser(context.Context, string, string) (AdminUser, error)
	ListAudit(context.Context, string, AuditFilter) (AuditPage, error)
	UpdateProfile(context.Context, string, string) (Session, error)
	GetDisableImpact(context.Context, string, string) (DisableImpact, error)
}

const (
	temporaryPasswordLifetime = 7 * 24 * time.Hour
	passwordAlphabet          = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%^&*-_+="
	passwordFirstAlphabet     = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!#$%^&*_"
	passwordLength            = 20
)

func normalizeUsername(value string) string { return strings.TrimSpace(value) }

func usernameError(value string) string {
	value = normalizeUsername(value)
	if value == "" {
		return "登录名不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 64 || len(value) > 256 {
		return "登录名不能超过 64 个字符。"
	}
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "登录名不能包含空白或控制字符。"
		}
	}
	return ""
}

func normalizeDisplayName(value string) string { return strings.TrimSpace(value) }

func displayNameError(value string) string {
	value = normalizeDisplayName(value)
	if value == "" {
		return "显示名称不能为空。"
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 100 || len(value) > 400 {
		return "显示名称不能超过 100 个字符。"
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "显示名称不能包含控制字符。"
		}
	}
	return ""
}

func normalizeCreateInputs(inputs []CreateAccountInput) ([]CreateAccountInput, error) {
	if len(inputs) == 0 {
		return nil, &ValidationErrors{Errors: []FieldError{{Field: "csv", Message: "没有可创建的账号。"}}}
	}
	if len(inputs) > 5000 {
		return nil, &ValidationErrors{Errors: []FieldError{{Field: "csv", Message: "单次最多创建 5000 个账号。"}}}
	}
	normalized := make([]CreateAccountInput, len(inputs))
	problems := make([]FieldError, 0)
	seen := make(map[string]int, len(inputs))
	for i, input := range inputs {
		input.Username = normalizeUsername(input.Username)
		input.DisplayName = normalizeDisplayName(input.DisplayName)
		normalized[i] = input
		if msg := usernameError(input.Username); msg != "" {
			problems = append(problems, FieldError{Field: "username", Message: msg})
		} else if first, exists := seen[strings.ToLower(input.Username)]; exists {
			problems = append(problems, FieldError{Field: "username", Message: fmt.Sprintf("与第 %d 行的登录名重复。", first+1)})
		} else {
			seen[strings.ToLower(input.Username)] = i
		}
		if msg := displayNameError(input.DisplayName); msg != "" {
			problems = append(problems, FieldError{Field: "display_name", Message: msg})
		}
	}
	if len(problems) > 0 {
		return nil, &ValidationErrors{Errors: problems}
	}
	return normalized, nil
}

func randomTemporaryPassword() (string, error) {
	out := make([]byte, passwordLength)
	for i := range out {
		alphabet := passwordAlphabet
		if i == 0 {
			alphabet = passwordFirstAlphabet
		}
		limit := big.NewInt(int64(len(alphabet)))
		index, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[index.Int64()]
	}
	return string(out), nil
}

func prepareCredentials(inputs []CreateAccountInput) ([]Credential, []string, error) {
	used := make(map[string]struct{}, len(inputs))
	credentials := make([]Credential, len(inputs))
	passwords := make([]string, len(inputs))
	for i, input := range inputs {
		for {
			password, err := randomTemporaryPassword()
			if err != nil {
				return nil, nil, err
			}
			if _, exists := used[password]; exists {
				continue
			}
			used[password] = struct{}{}
			passwords[i] = password
			credentials[i] = Credential{User: AdminUser{Username: input.Username, DisplayName: input.DisplayName, Active: true, SystemAdmin: input.SystemAdmin, MustChangePassword: true}, TemporaryPassword: password}
			break
		}
	}
	return credentials, passwords, nil
}

func hashPasswordsConcurrently(passwords []string) ([]string, error) {
	hashes := make([]string, len(passwords))
	failures := make([]error, len(passwords))
	jobs := make(chan int)
	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	if workers > len(passwords) {
		workers = len(passwords)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				hashes[index], failures[index] = hashPassword(passwords[index])
			}
		}()
	}
	for i := range passwords {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	for _, err := range failures {
		if err != nil {
			return nil, err
		}
	}
	return hashes, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAdminUser(row rowScanner) (AdminUser, error) {
	var user AdminUser
	var expires sql.NullTime
	err := row.Scan(&user.ID, &user.Username, &user.DisplayName, &user.Active, &user.SystemAdmin, &user.MustChangePassword, &expires, &user.CreatedAt)
	if expires.Valid {
		t := expires.Time
		user.TemporaryPasswordExpiresAt = &t
	}
	return user, err
}

const adminUserColumns = `u.id::text,u.username,u.display_name,u.active,u.is_system_admin,u.must_change_password,u.temporary_password_expires_at,u.created_at`
const returningUserColumns = `id::text,username,display_name,active,is_system_admin,must_change_password,temporary_password_expires_at,created_at`

// accountAdminLockKey serializes account-administration transactions so role
// changes and last-administrator checks cannot interleave.
const accountAdminLockKey int64 = 781032145

func lockAccountAdmin(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, accountAdminLockKey)
	return err
}

func lockAccountAdminShared(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, accountAdminLockKey)
	return err
}

// requireActiveAdminTx rechecks the actor inside the same transaction that
// performs the privileged operation. Authorization cannot be bypassed by a
// demotion or deactivation that lands after the HTTP middleware lookup.
func requireActiveAdminTx(ctx context.Context, tx *sql.Tx, actorID string) error {
	var active, admin bool
	err := tx.QueryRowContext(ctx, `SELECT active,is_system_admin FROM users WHERE id=$1::bigint`, actorID).Scan(&active, &admin)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if !active || !admin {
		return ErrForbidden
	}
	return nil
}

func (s *Postgres) ListUsers(ctx context.Context, actorID string, filter UserFilter) (UserPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return UserPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return UserPage{}, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return UserPage{}, err
	}
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	where := make([]string, 0, 2)
	args := make([]any, 0, 3)
	if query := strings.TrimSpace(filter.Query); query != "" {
		args = append(args, query)
		where = append(where, fmt.Sprintf(`(POSITION(lower($%d) IN lower(u.username)) > 0 OR POSITION(lower($%d) IN lower(u.display_name)) > 0)`, len(args), len(args)))
	}
	if filter.Active != nil {
		args = append(args, *filter.Active)
		where = append(where, fmt.Sprintf(`u.active = $%d`, len(args)))
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users u`+clause, args...).Scan(&total); err != nil {
		return UserPage{}, err
	}
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := tx.QueryContext(ctx, `SELECT `+adminUserColumns+` FROM users u`+clause+fmt.Sprintf(` ORDER BY u.id LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2), queryArgs...)
	if err != nil {
		return UserPage{}, err
	}
	defer rows.Close()
	items := make([]AdminUser, 0)
	for rows.Next() {
		user, err := scanAdminUser(rows)
		if err != nil {
			return UserPage{}, err
		}
		items = append(items, user)
	}
	if err := rows.Err(); err != nil {
		return UserPage{}, err
	}
	if err := tx.Commit(); err != nil {
		return UserPage{}, err
	}
	return UserPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func normalizePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	return page, size
}

func insertAudit(ctx context.Context, tx *sql.Tx, actorID, targetID, action string, details any) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	if raw == nil || string(raw) == "null" {
		raw = []byte("{}")
	}
	var target any
	if targetID != "" {
		target = targetID
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(actor_id,target_user_id,action,details) VALUES($1::bigint,NULLIF($2,'')::bigint,$3,$4::jsonb)`, actorID, target, action, string(raw))
	return err
}

func existingUsernames(ctx context.Context, tx *sql.Tx, names []string) ([]string, error) {
	raw, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT u.username FROM users u JOIN jsonb_array_elements_text($1::jsonb) AS requested(name) ON lower(u.username)=lower(requested.name) ORDER BY u.username`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		found = append(found, name)
	}
	return found, rows.Err()
}

func (s *Postgres) CreateUsers(ctx context.Context, actorID string, rawInputs []CreateAccountInput) ([]Credential, error) {
	inputs, err := normalizeCreateInputs(rawInputs)
	if err != nil {
		return nil, err
	}
	credentials, passwords, err := prepareCredentials(inputs)
	if err != nil {
		return nil, err
	}
	hashes, err := hashPasswordsConcurrently(passwords)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(inputs))
	for i, input := range inputs {
		names[i] = input.Username
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockAccountAdmin(ctx, tx); err != nil {
		return nil, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return nil, err
	}
	duplicates, err := existingUsernames(ctx, tx, names)
	if err != nil {
		return nil, err
	}
	if len(duplicates) > 0 {
		return nil, &ConflictError{Message: "登录名已存在：" + strings.Join(duplicates, "、")}
	}
	for i, input := range inputs {
		row := tx.QueryRowContext(ctx, `INSERT INTO users(username,display_name,password_hash,must_change_password,temporary_password_expires_at,is_system_admin)
			VALUES($1,$2,$3,TRUE,now()+($4 * interval '1 second'),$5) RETURNING `+returningUserColumns, input.Username, input.DisplayName, hashes[i], int64(temporaryPasswordLifetime.Seconds()), input.SystemAdmin)
		user, err := scanAdminUser(row)
		if err != nil {
			return nil, err
		}
		credentials[i].User = user
		if err := insertAudit(ctx, tx, actorID, user.ID, "user.create", map[string]any{"is_system_admin": user.SystemAdmin}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return credentials, nil
}

type ConflictError struct{ Message string }

func (e *ConflictError) Error() string { return e.Message }

func (s *Postgres) ResetPassword(ctx context.Context, actorID, userID string) (Credential, error) {
	password, err := randomTemporaryPassword()
	if err != nil {
		return Credential{}, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return Credential{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Credential{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdmin(ctx, tx); err != nil {
		return Credential{}, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return Credential{}, err
	}
	row := tx.QueryRowContext(ctx, `UPDATE users SET password_hash=$1,must_change_password=TRUE,temporary_password_expires_at=now()+($2 * interval '1 second') WHERE id=$3::bigint RETURNING `+returningUserColumns, hash, int64(temporaryPasswordLifetime.Seconds()), userID)
	user, err := scanAdminUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Credential{}, ErrNotFound
	}
	if err != nil {
		return Credential{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1::bigint`, user.ID); err != nil {
		return Credential{}, err
	}
	if err = insertAudit(ctx, tx, actorID, user.ID, "user.reset_password", map[string]any{}); err != nil {
		return Credential{}, err
	}
	if err = tx.Commit(); err != nil {
		return Credential{}, err
	}
	return Credential{User: user, TemporaryPassword: password}, nil
}

func (s *Postgres) SetUserActive(ctx context.Context, actorID, userID string, active bool) (AdminUser, error) {
	return s.SetUserActiveWithPolicy(ctx, actorID, userID, active, "auto")
}

// SetUserActiveWithPolicy changes account access and applies the selected
// unfinished-task policy before disabling an account. The default policy is
// "auto", which unassigns ordinary work and transfers pending acceptance.
func (s *Postgres) SetUserActiveWithPolicy(ctx context.Context, actorID, userID string, active bool, taskPolicy string) (AdminUser, error) {
	return s.SetUserActiveWithOptions(ctx, actorID, userID, active, DisableUserOptions{TaskPolicy: taskPolicy})
}

// SetUserActiveWithOptions changes account access and applies automatic or
// explicit per-task successor choices before disabling an account.
func (s *Postgres) SetUserActiveWithOptions(ctx context.Context, actorID, userID string, active bool, options DisableUserOptions) (AdminUser, error) {
	handling, err := normalizeUnfinishedTaskHandling(options)
	if err != nil {
		return AdminUser{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AdminUser{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdmin(ctx, tx); err != nil {
		return AdminUser{}, err
	}
	if err = lockProjectMutations(ctx, tx); err != nil {
		return AdminUser{}, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return AdminUser{}, err
	}
	row := tx.QueryRowContext(ctx, `SELECT `+adminUserColumns+` FROM users u WHERE u.id=$1::bigint FOR UPDATE`, userID)
	user, err := scanAdminUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AdminUser{}, ErrNotFound
	}
	if err != nil {
		return AdminUser{}, err
	}
	if user.Active == active {
		if err = tx.Commit(); err != nil {
			return AdminUser{}, err
		}
		return user, nil
	}
	if !active && user.SystemAdmin {
		var activeAdmins int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE active AND is_system_admin`).Scan(&activeAdmins); err != nil {
			return AdminUser{}, err
		}
		if activeAdmins <= 1 {
			return AdminUser{}, ErrLastAdmin
		}
	}
	var notificationRecipients []string
	if !active {
		var soleProjectAdmin int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM project_members mine WHERE mine.user_id=$1::bigint AND mine.project_role='project_admin' AND NOT EXISTS (SELECT 1 FROM project_members other JOIN users ou ON ou.id=other.user_id AND ou.active WHERE other.project_id=mine.project_id AND other.project_role='project_admin' AND other.user_id<>$1::bigint)`, user.ID).Scan(&soleProjectAdmin); err != nil {
			return AdminUser{}, err
		}
		if soleProjectAdmin > 0 {
			return AdminUser{}, ErrLastProjectAdmin
		}
		notificationRecipients, err = reassignTasksForRemovedMemberTx(ctx, tx, actorID, user.ID, "", "account_disabled", handling)
		if err != nil {
			return AdminUser{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE users SET active=$1 WHERE id=$2::bigint`, active, user.ID); err != nil {
		return AdminUser{}, err
	}
	if !active {
		if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1::bigint`, user.ID); err != nil {
			return AdminUser{}, err
		}
	}
	action := "user.disable"
	if active {
		action = "user.enable"
	}
	if err = insertAudit(ctx, tx, actorID, user.ID, action, map[string]any{}); err != nil {
		return AdminUser{}, err
	}
	user.Active = active
	if err = tx.Commit(); err != nil {
		return AdminUser{}, err
	}
	if len(notificationRecipients) > 0 {
		s.publishInbox(notificationRecipients)
	}
	return user, nil
}

func (s *Postgres) SetSystemAdmin(ctx context.Context, actorID, userID string, admin bool) (AdminUser, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AdminUser{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdmin(ctx, tx); err != nil {
		return AdminUser{}, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return AdminUser{}, err
	}
	row := tx.QueryRowContext(ctx, `SELECT `+adminUserColumns+` FROM users u WHERE u.id=$1::bigint FOR UPDATE`, userID)
	user, err := scanAdminUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AdminUser{}, ErrNotFound
	}
	if err != nil {
		return AdminUser{}, err
	}
	if user.SystemAdmin == admin {
		if err = tx.Commit(); err != nil {
			return AdminUser{}, err
		}
		return user, nil
	}
	if !admin && user.Active && user.SystemAdmin {
		var activeAdmins int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE active AND is_system_admin`).Scan(&activeAdmins); err != nil {
			return AdminUser{}, err
		}
		if activeAdmins <= 1 {
			return AdminUser{}, ErrLastAdmin
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE users SET is_system_admin=$1 WHERE id=$2::bigint`, admin, user.ID); err != nil {
		return AdminUser{}, err
	}
	if err = insertAudit(ctx, tx, actorID, user.ID, "user.set_role", map[string]any{"is_system_admin": admin}); err != nil {
		return AdminUser{}, err
	}
	user.SystemAdmin = admin
	if err = tx.Commit(); err != nil {
		return AdminUser{}, err
	}
	return user, nil
}

func (s *Postgres) UnlockUser(ctx context.Context, actorID, userID string) (AdminUser, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AdminUser{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdmin(ctx, tx); err != nil {
		return AdminUser{}, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return AdminUser{}, err
	}
	row := tx.QueryRowContext(ctx, `SELECT `+adminUserColumns+` FROM users u WHERE u.id=$1::bigint`, userID)
	user, err := scanAdminUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AdminUser{}, ErrNotFound
	}
	if err != nil {
		return AdminUser{}, err
	}
	if err = insertAudit(ctx, tx, actorID, user.ID, "user.unlock", map[string]any{}); err != nil {
		return AdminUser{}, err
	}
	if err = tx.Commit(); err != nil {
		return AdminUser{}, err
	}
	return user, nil
}

func (s *Postgres) ListAudit(ctx context.Context, actorID string, filter AuditFilter) (AuditPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return AuditPage{}, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return AuditPage{}, err
	}
	if err = requireActiveAdminTx(ctx, tx, actorID); err != nil {
		return AuditPage{}, err
	}
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	action := strings.TrimSpace(filter.Action)
	clause := ""
	args := make([]any, 0, 3)
	if action != "" {
		args = append(args, action)
		clause = " WHERE a.action = $1"
	}
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs a`+clause, args...).Scan(&total); err != nil {
		return AuditPage{}, err
	}
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := tx.QueryContext(ctx, `SELECT a.id::text,a.actor_id::text,actor.username,actor.display_name,a.target_user_id::text,target.username,target.display_name,target.active,target.is_system_admin,a.action,a.details,a.created_at
		FROM audit_logs a JOIN users actor ON actor.id=a.actor_id LEFT JOIN users target ON target.id=a.target_user_id`+clause+fmt.Sprintf(` ORDER BY a.created_at DESC,a.id DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2), queryArgs...)
	if err != nil {
		return AuditPage{}, err
	}
	defer rows.Close()
	items := make([]AuditEntry, 0)
	for rows.Next() {
		var entry AuditEntry
		var targetID, targetUsername, targetDisplayName sql.NullString
		var targetActive, targetSystemAdmin sql.NullBool
		var details []byte
		if err := rows.Scan(&entry.ID, &entry.ActorID, &entry.ActorUsername, &entry.ActorDisplayName, &targetID, &targetUsername, &targetDisplayName, &targetActive, &targetSystemAdmin, &entry.Action, &details, &entry.CreatedAt); err != nil {
			return AuditPage{}, err
		}
		if targetID.Valid {
			value := targetID.String
			entry.TargetUserID = &value
		}
		if targetUsername.Valid {
			value := targetUsername.String
			entry.TargetUsername = &value
		}
		if targetDisplayName.Valid {
			value := targetDisplayName.String
			entry.TargetDisplayName = &value
		}
		if targetActive.Valid {
			value := targetActive.Bool
			entry.TargetActive = &value
		}
		if targetSystemAdmin.Valid {
			value := targetSystemAdmin.Bool
			entry.TargetSystemAdmin = &value
		}
		if len(details) > 0 {
			entry.Details = append(json.RawMessage(nil), details...)
		} else {
			entry.Details = json.RawMessage(`{}`)
		}
		items = append(items, entry)
	}
	if err := rows.Err(); err != nil {
		return AuditPage{}, err
	}
	if err := tx.Commit(); err != nil {
		return AuditPage{}, err
	}
	return AuditPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *Postgres) UpdateProfile(ctx context.Context, token, displayName string) (Session, error) {
	displayName = normalizeDisplayName(displayName)
	if message := displayNameError(displayName); message != "" {
		return Session{}, &ValidationErrors{Errors: []FieldError{{Field: "display_name", Message: message}}}
	}
	row := s.db.QueryRowContext(ctx, `UPDATE users SET display_name=$1 WHERE id=(SELECT user_id FROM sessions WHERE token_hash=$2 AND expires_at>now())
		AND active RETURNING id::text,username,display_name,is_system_admin,must_change_password`, displayName, tokenHash(token))
	var result Session
	err := row.Scan(&result.User.ID, &result.User.Username, &result.User.DisplayName, &result.User.SystemAdmin, &result.MustChangePassword)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrUnauthorized
	}
	return result, err
}
