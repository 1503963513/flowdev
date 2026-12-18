package auth

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (h *handler) clearLoginFailure(username string) {
	h.mu.Lock()
	delete(h.failures, strings.ToLower(strings.TrimSpace(username)))
	h.mu.Unlock()
}

func (h *handler) loginLockedUntil(username string) *time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(username))
	failure, ok := h.failures[key]
	if !ok || !time.Now().Before(failure.until) {
		return nil
	}
	until := failure.until
	return &until
}

func (h *handler) requireSystemAdmin(w http.ResponseWriter, r *http.Request) (Session, AccountStore, bool) {
	token := bearer(r)
	if token == "" {
		h.fail(w, ErrUnauthorized)
		return Session{}, nil, false
	}
	session, err := h.store.Me(r.Context(), token)
	if err != nil {
		h.fail(w, err)
		return Session{}, nil, false
	}
	if session.MustChangePassword {
		h.fail(w, ErrForbidden)
		return Session{}, nil, false
	}
	if !session.User.SystemAdmin {
		h.fail(w, ErrForbidden)
		return Session{}, nil, false
	}
	accounts, ok := h.store.(AccountStore)
	if !ok {
		h.fail(w, errors.New("account management is not configured"))
		return Session{}, nil, false
	}
	return session, accounts, true
}

func validUserID(value string) bool {
	n, err := strconv.ParseInt(value, 10, 64)
	return err == nil && n > 0
}

func decodePage(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	page, size := 1, 50
	var err error
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, err = strconv.Atoi(raw)
		if err != nil || page < 1 || page > 100000000 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return 0, 0, false
		}
	}
	if raw := r.URL.Query().Get("page_size"); raw != "" {
		size, err = strconv.Atoi(raw)
		if err != nil || size < 1 || size > 200 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return 0, 0, false
		}
	}
	return page, size, true
}

func (h *handler) listUsers(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	filter := UserFilter{Query: r.URL.Query().Get("q"), Page: page, PageSize: size}
	if raw := r.URL.Query().Get("active"); raw != "" {
		active, err := strconv.ParseBool(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		filter.Active = &active
	}
	result, err := accounts.ListUsers(r.Context(), actor.User.ID, filter)
	if err != nil {
		h.fail(w, err)
		return
	}
	for i := range result.Items {
		result.Items[i].LockedUntil = h.loginLockedUntil(result.Items[i].Username)
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createUser(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	var input CreateAccountInput
	if !decode(w, r, &input) {
		return
	}
	credentials, err := accounts.CreateUsers(r.Context(), actor.User.ID, []CreateAccountInput{input})
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, credentials[0])
}

func (h *handler) importUsers(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	var input struct {
		CSV string `json:"csv"`
	}
	if !decodeLimit(w, r, &input, 2<<20) {
		return
	}
	accountsInput, err := parseAccountCSV(input.CSV)
	if err != nil {
		h.fail(w, err)
		return
	}
	credentials, err := accounts.CreateUsers(r.Context(), actor.User.ID, accountsInput)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"credentials": credentials})
}

func parseAccountCSV(text string) ([]CreateAccountInput, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	if strings.TrimSpace(text) == "" {
		return nil, &ValidationErrors{Errors: []FieldError{{Line: 1, Field: "csv", Message: "CSV 文件为空。"}}}
	}
	reader := csv.NewReader(strings.NewReader(text))
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return nil, &ValidationErrors{Errors: []FieldError{{Line: 1, Field: "csv", Message: "无法解析 CSV 表头。"}}}
	}
	if len(header) != 2 || !validCSVHeader(header[0], header[1]) {
		return nil, &ValidationErrors{Errors: []FieldError{{Line: 1, Field: "csv", Message: "表头必须为 username,display_name。"}}}
	}
	inputs := make([]CreateAccountInput, 0)
	problems := make([]FieldError, 0)
	seen := make(map[string]int)
	for {
		record, readErr := reader.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			var parseErr *csv.ParseError
			line := 0
			if errors.As(readErr, &parseErr) {
				line = parseErr.Line
			}
			problems = append(problems, FieldError{Line: line, Field: "csv", Message: "CSV 格式错误，请检查引号及换行。"})
			break
		}
		line, _ := reader.FieldPos(0)
		if len(record) != 2 {
			problems = append(problems, FieldError{Line: line, Field: "csv", Message: "每行必须恰好包含登录名和显示名称两列。"})
			continue
		}
		input := CreateAccountInput{Username: normalizeUsername(record[0]), DisplayName: normalizeDisplayName(record[1])}
		rowProblems := make([]FieldError, 0, 2)
		if msg := usernameError(input.Username); msg != "" {
			rowProblems = append(rowProblems, FieldError{Line: line, Field: "username", Message: msg})
		} else if strings.ContainsAny(input.Username[:1], "=+-@") {
			rowProblems = append(rowProblems, FieldError{Line: line, Field: "username", Message: "批量导入的登录名不能以 =、+、- 或 @ 开头。"})
		} else if first, exists := seen[strings.ToLower(input.Username)]; exists {
			rowProblems = append(rowProblems, FieldError{Line: line, Field: "username", Message: "登录名与第 " + strconv.Itoa(first) + " 行重复。"})
		} else {
			seen[strings.ToLower(input.Username)] = line
		}
		if msg := displayNameError(input.DisplayName); msg != "" {
			rowProblems = append(rowProblems, FieldError{Line: line, Field: "display_name", Message: msg})
		}
		if len(rowProblems) > 0 {
			problems = append(problems, rowProblems...)
			continue
		}
		inputs = append(inputs, input)
		if len(inputs) > 5000 {
			problems = append(problems, FieldError{Line: line, Field: "csv", Message: "单次最多导入 5000 个账号。"})
			break
		}
	}
	if len(problems) > 0 {
		return nil, &ValidationErrors{Errors: problems}
	}
	if len(inputs) == 0 {
		return nil, &ValidationErrors{Errors: []FieldError{{Line: 1, Field: "csv", Message: "CSV 文件没有账号数据。"}}}
	}
	return inputs, nil
}

func validCSVHeader(first, second string) bool {
	first = strings.TrimSpace(strings.TrimPrefix(first, "\ufeff"))
	second = strings.TrimSpace(second)
	return (first == "username" && second == "display_name") || (first == "登录名" && second == "显示名称")
}

func (h *handler) resetUserPassword(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("id")
	if !validUserID(userID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	credential, err := accounts.ResetPassword(r.Context(), actor.User.ID, userID)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.clearLoginFailure(credential.User.Username)
	writeJSON(w, http.StatusOK, credential)
}

func (h *handler) getUserDisableImpact(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("id")
	if !validUserID(userID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	impact, err := accounts.GetDisableImpact(r.Context(), actor.User.ID, userID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

func (h *handler) setUserActive(w http.ResponseWriter, r *http.Request, active bool) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("id")
	if !validUserID(userID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	options := DisableUserOptions{}
	if !active && r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		err := decoder.Decode(&options)
		if err != nil && !errors.Is(err, io.EOF) {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request too large"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if err == nil {
			var extra any
			if decoder.Decode(&extra) != io.EOF {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
				return
			}
		}
	}
	var user AdminUser
	var err error
	if optionStore, ok := accounts.(interface {
		SetUserActiveWithOptions(context.Context, string, string, bool, DisableUserOptions) (AdminUser, error)
	}); ok {
		user, err = optionStore.SetUserActiveWithOptions(r.Context(), actor.User.ID, userID, active, options)
	} else {
		if options.TaskPolicy == "manual" || options.Assignments != nil {
			writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "manual task handoff unavailable"})
			return
		}
		user, err = accounts.SetUserActive(r.Context(), actor.User.ID, userID, active)
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}
func (h *handler) disableUser(w http.ResponseWriter, r *http.Request) {
	h.setUserActive(w, r, false)
}

func (h *handler) enableUser(w http.ResponseWriter, r *http.Request) {
	h.setUserActive(w, r, true)
}

func (h *handler) setUserRole(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("id")
	if !validUserID(userID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	var input struct {
		SystemAdmin *bool `json:"is_system_admin"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.SystemAdmin == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	user, err := accounts.SetSystemAdmin(r.Context(), actor.User.ID, userID, *input.SystemAdmin)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (h *handler) unlockUser(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("id")
	if !validUserID(userID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	user, err := accounts.UnlockUser(r.Context(), actor.User.ID, userID)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.clearLoginFailure(user.Username)
	writeJSON(w, http.StatusOK, user)
}

func (h *handler) listAudit(w http.ResponseWriter, r *http.Request) {
	actor, accounts, ok := h.requireSystemAdmin(w, r)
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	result, err := accounts.ListAudit(r.Context(), actor.User.ID, AuditFilter{Action: r.URL.Query().Get("action"), Page: page, PageSize: size})
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	if token == "" {
		h.fail(w, ErrUnauthorized)
		return
	}
	accounts, ok := h.store.(AccountStore)
	if !ok {
		h.fail(w, errors.New("account management is not configured"))
		return
	}
	var input struct {
		DisplayName string `json:"display_name"`
	}
	if !decode(w, r, &input) {
		return
	}
	session, err := accounts.UpdateProfile(r.Context(), token, input.DisplayName)
	if err != nil {
		h.fail(w, err)
		return
	}
	session.Token = token
	writeJSON(w, http.StatusOK, session)
}
