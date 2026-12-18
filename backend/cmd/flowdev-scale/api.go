package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const maxAPIResponseBytes = 32 << 20

type apiClient struct {
	baseURL string
	client  *http.Client
}

func newHTTPClient(timeout time.Duration, maxIdle int) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConns:          maxIdle,
			MaxIdleConnsPerHost:   maxIdle,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: timeout,
			DisableCompression:    true,
		},
	}
}

func newRunID() string {
	var random [4]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fmt.Sprintf("scale%d", time.Now().UTC().UnixNano())
	}
	return "scale" + time.Now().UTC().Format("20060102t150405") + hex.EncodeToString(random[:])
}

func (c *apiClient) do(ctx context.Context, method, path, token string, requestBody any) (int, []byte, error) {
	var bodyReader io.Reader
	if requestBody != nil {
		raw, err := json.Marshal(requestBody)
		if err != nil {
			return 0, nil, fmt.Errorf("encode request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, fmt.Errorf("build request: %w", err)
	}
	if requestBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if len(raw) > maxAPIResponseBytes {
		return resp.StatusCode, nil, errors.New("response exceeds limit")
	}
	return resp.StatusCode, raw, nil
}

func apiErrorSummary(status int, raw []byte) string {
	var payload struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &payload)
	detail := strings.TrimSpace(payload.Error)
	if payload.Message != "" {
		if detail != "" {
			detail += ": "
		}
		detail += strings.TrimSpace(payload.Message)
	}
	detail = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return ' '
		}
		return r
	}, detail)
	detail = truncateRunes(detail, 160)
	if detail != "" {
		return fmt.Sprintf("HTTP %d (%s)", status, detail)
	}
	return fmt.Sprintf("HTTP %d", status)
}

func truncateRunes(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}

type sessionResponse struct {
	Token              string `json:"token"`
	MustChangePassword bool   `json:"must_change_password"`
	User               struct {
		ID          string `json:"id"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
	} `json:"user"`
}

func (c *apiClient) login(ctx context.Context, username, password string) (sessionResponse, error) {
	status, raw, err := c.do(ctx, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"username": username, "password": password, "remember": false,
	})
	if err != nil {
		return sessionResponse{}, fmt.Errorf("login %q: %w", username, err)
	}
	if status != http.StatusOK {
		return sessionResponse{}, fmt.Errorf("login %q: %s", username, apiErrorSummary(status, raw))
	}
	var session sessionResponse
	if err := json.Unmarshal(raw, &session); err != nil || session.Token == "" || session.User.ID == "" {
		return sessionResponse{}, fmt.Errorf("login %q: invalid session response", username)
	}
	return session, nil
}

func (c *apiClient) changePassword(ctx context.Context, token, oldPassword, newPassword string) (sessionResponse, error) {
	status, raw, err := c.do(ctx, http.MethodPost, "/api/v1/auth/change-password", token, map[string]string{
		"old_password": oldPassword, "new_password": newPassword,
	})
	if err != nil {
		return sessionResponse{}, err
	}
	if status != http.StatusOK {
		return sessionResponse{}, fmt.Errorf("change password: %s", apiErrorSummary(status, raw))
	}
	var session sessionResponse
	if err := json.Unmarshal(raw, &session); err != nil || session.Token == "" || session.MustChangePassword {
		return sessionResponse{}, errors.New("change password: invalid session response")
	}
	return session, nil
}

func authenticateAdmin(ctx context.Context, cfg config, api *apiClient) (sessionResponse, error) {
	session, err := api.login(ctx, cfg.AdminUsername, cfg.AdminPassword)
	if err != nil {
		return session, err
	}
	if session.MustChangePassword {
		if cfg.AdminNewPassword == "" {
			return session, errors.New("the administrator must change the initial password; set FLOWDEV_SCALE_ADMIN_NEW_PASSWORD or -admin-new-password")
		}
		session, err = api.changePassword(ctx, session.Token, cfg.AdminPassword, cfg.AdminNewPassword)
		if err != nil {
			return session, fmt.Errorf("change administrator initial password: %w", err)
		}
	}
	return session, nil
}

type account struct {
	Index        int
	Username     string
	DisplayName  string
	ID           string
	TempPassword string
	NewPassword  string
	Token        string
}

type importCredential struct {
	User struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
	TemporaryPassword string `json:"temporary_password"`
}

func importAccounts(ctx context.Context, cfg config, api *apiClient, adminToken string, accounts []account) error {
	var csvBody strings.Builder
	csvBody.WriteString("username,display_name\n")
	for _, account := range accounts {
		fmt.Fprintf(&csvBody, "%s,%s\n", account.Username, account.DisplayName)
	}
	status, raw, err := api.do(ctx, http.MethodPost, "/api/v1/admin/users/import", adminToken, map[string]string{"csv": csvBody.String()})
	if err != nil {
		return err
	}
	if status != http.StatusCreated {
		return errors.New(apiErrorSummary(status, raw))
	}
	var response struct {
		Credentials []importCredential `json:"credentials"`
	}
	if err := json.Unmarshal(raw, &response); err != nil || len(response.Credentials) != len(accounts) {
		return errors.New("bulk import returned an unexpected credential count")
	}
	byUsername := make(map[string]importCredential, len(response.Credentials))
	for _, credential := range response.Credentials {
		key := strings.ToLower(credential.User.Username)
		if credential.User.ID == "" || credential.TemporaryPassword == "" || byUsername[key].User.ID != "" {
			return errors.New("bulk import returned invalid credentials")
		}
		byUsername[key] = credential
	}
	for i := range accounts {
		credential, ok := byUsername[strings.ToLower(accounts[i].Username)]
		if !ok {
			return fmt.Errorf("bulk import omitted account %d", i)
		}
		accounts[i].ID = credential.User.ID
		accounts[i].TempPassword = credential.TemporaryPassword
	}
	return nil
}

// provisionAccounts performs the mandatory first-login password change through
// the public API. Results are written to distinct indices so no lock is needed.
func provisionAccounts(ctx context.Context, cfg config, api *apiClient, accounts []account) error {
	jobs := make(chan int)
	errorsFound := make(chan error, len(accounts))
	workers := cfg.Concurrency
	if workers > len(accounts) {
		workers = len(accounts)
	}
	done := make(chan struct{}, workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := range jobs {
				item := &accounts[i]
				tempSession, err := api.login(ctx, item.Username, item.TempPassword)
				if err != nil {
					errorsFound <- fmt.Errorf("account %d: %w", i, err)
					continue
				}
				if !tempSession.MustChangePassword {
					errorsFound <- fmt.Errorf("account %d: new account did not require the mandatory password change", i)
					continue
				}
				session, err := api.changePassword(ctx, tempSession.Token, item.TempPassword, item.NewPassword)
				if err != nil {
					errorsFound <- fmt.Errorf("account %d: %w", i, err)
					continue
				}
				item.Token = session.Token
				if session.User.ID != "" && session.User.ID != item.ID {
					errorsFound <- fmt.Errorf("account %d: server returned a different user identity", i)
				}
			}
		}()
	}
	for i := range accounts {
		select {
		case jobs <- i:
		case <-ctx.Done():
			close(jobs)
			for w := 0; w < workers; w++ {
				<-done
			}
			return ctx.Err()
		}
	}
	close(jobs)
	for w := 0; w < workers; w++ {
		<-done
	}
	close(errorsFound)
	var failures []string
	for err := range errorsFound {
		if len(failures) < 5 {
			failures = append(failures, err.Error())
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("provisioning failed: %s", strings.Join(failures, "; "))
	}
	return nil
}

type projectRecord struct {
	ID          string
	Name        string
	MemberStart int
	MemberCount int
}

func createProjects(ctx context.Context, cfg config, api *apiClient, adminToken string, accounts []account) ([]projectRecord, error) {
	membersPerProject := cfg.Accounts / cfg.Projects
	projects := make([]projectRecord, 0, cfg.Projects)
	for p := 0; p < cfg.Projects; p++ {
		start := p * membersPerProject
		adminIDs := []string{accounts[start].ID}
		memberIDs := make([]string, 0, membersPerProject-1)
		for i := start + 1; i < start+membersPerProject; i++ {
			memberIDs = append(memberIDs, accounts[i].ID)
		}
		name := fmt.Sprintf("规模验收 %s P%02d", cfg.RunID, p+1)
		status, raw, err := api.do(ctx, http.MethodPost, "/api/v1/projects", adminToken, map[string]any{
			"name": name, "description": "由 flowdev-scale 创建的隔离规模验收项目",
			"admin_ids": adminIDs, "member_ids": memberIDs,
		})
		if err != nil {
			return projects, fmt.Errorf("create project %d: %w", p+1, err)
		}
		if status != http.StatusCreated {
			return projects, fmt.Errorf("create project %d: %s", p+1, apiErrorSummary(status, raw))
		}
		var created struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
			return projects, fmt.Errorf("create project %d: invalid response", p+1)
		}
		projects = append(projects, projectRecord{ID: created.ID, Name: name, MemberStart: start, MemberCount: membersPerProject})
	}
	return projects, nil
}

func seedTasks(ctx context.Context, cfg config, api *apiClient, accounts []account, projects []projectRecord) ([][]string, int, error) {
	ids := make([][]string, len(projects))
	jobs := make(chan struct{ project, task int })
	errorsFound := make(chan error, cfg.Projects*cfg.SeedTasksPerProject)
	for p := range projects {
		ids[p] = make([]string, cfg.SeedTasksPerProject)
	}
	workers := cfg.Concurrency
	if workers > cfg.Projects*cfg.SeedTasksPerProject {
		workers = cfg.Projects * cfg.SeedTasksPerProject
	}
	done := make(chan struct{}, workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for job := range jobs {
				project := projects[job.project]
				actor := &accounts[project.MemberStart]
				assignee := &accounts[project.MemberStart+(job.task+1)%project.MemberCount]
				path := fmt.Sprintf("/api/v1/projects/%s/tasks", project.ID)
				status, raw, err := api.do(ctx, http.MethodPost, path, actor.Token, map[string]any{
					"title":       fmt.Sprintf("基线任务 %s P%02d T%03d", cfg.RunID, job.project+1, job.task+1),
					"description": "规模验收基线记录", "priority": "normal", "assignee_id": assignee.ID,
				})
				if err != nil {
					errorsFound <- fmt.Errorf("seed project %d task %d: %w", job.project+1, job.task+1, err)
					continue
				}
				if status != http.StatusCreated {
					errorsFound <- fmt.Errorf("seed project %d task %d: %s", job.project+1, job.task+1, apiErrorSummary(status, raw))
					continue
				}
				var created struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
					errorsFound <- fmt.Errorf("seed project %d task %d: invalid response", job.project+1, job.task+1)
					continue
				}
				ids[job.project][job.task] = created.ID
			}
		}()
	}
	var sendErr error
sendJobs:
	for p := range projects {
		for t := 0; t < cfg.SeedTasksPerProject; t++ {
			select {
			case jobs <- struct{ project, task int }{p, t}:
			case <-ctx.Done():
				sendErr = ctx.Err()
				break sendJobs
			}
		}
	}
	close(jobs)
	for w := 0; w < workers; w++ {
		<-done
	}
	close(errorsFound)
	if sendErr != nil {
		return ids, 0, sendErr
	}
	var failures []string
	for err := range errorsFound {
		if len(failures) < 3 {
			failures = append(failures, err.Error())
		}
	}
	if len(failures) > 0 {
		return ids, 0, errors.New(strings.Join(failures, "; "))
	}
	return ids, cfg.Projects * cfg.SeedTasksPerProject, nil
}

func initAccounts(cfg config) []account {
	accounts := make([]account, cfg.Accounts)
	for i := range accounts {
		accounts[i] = account{
			Index: i, Username: fmt.Sprintf("scale_%s_%04d", cfg.RunID, i+1),
			DisplayName: fmt.Sprintf("规模验收成员 %04d", i+1),
			NewPassword: fmt.Sprintf("FlowScale-%s-%04d-New!", cfg.RunID, i+1),
		}
	}
	return accounts
}
