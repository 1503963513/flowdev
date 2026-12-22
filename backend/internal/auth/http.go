package auth

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

type failure struct {
	attempts int
	until    time.Time
	last     time.Time
}

const maxTrackedLogins = 10000
const loginFailureTTL = 15 * time.Minute

type handler struct {
	store    Store
	mu       sync.Mutex
	failures map[string]failure
}

func NewHandler(store Store) http.Handler {
	return NewHandlerWithReleases(store, nil)
}

func NewHandlerWithReleases(store Store, releases ClientReleases) http.Handler {
	h := &handler{store: store, failures: map[string]failure{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/client-release", clientReleaseHandler(releases))
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("POST /api/v1/auth/change-password", h.changePassword)
	mux.HandleFunc("GET /api/v1/auth/me", h.me)
	mux.HandleFunc("POST /api/v1/auth/logout", h.logout)
	mux.HandleFunc("POST /api/v1/auth/profile", h.updateProfile)
	mux.HandleFunc("GET /api/v1/admin/users", h.listUsers)
	mux.HandleFunc("POST /api/v1/admin/users", h.createUser)
	mux.HandleFunc("POST /api/v1/admin/users/import", h.importUsers)
	mux.HandleFunc("POST /api/v1/admin/users/{id}/reset-password", h.resetUserPassword)
	mux.HandleFunc("GET /api/v1/admin/users/{id}/disable-impact", h.getUserDisableImpact)
	mux.HandleFunc("POST /api/v1/admin/users/{id}/disable", h.disableUser)
	mux.HandleFunc("POST /api/v1/admin/users/{id}/enable", h.enableUser)
	mux.HandleFunc("POST /api/v1/admin/users/{id}/role", h.setUserRole)
	mux.HandleFunc("POST /api/v1/admin/users/{id}/unlock", h.unlockUser)
	mux.HandleFunc("GET /api/v1/admin/audit-logs", h.listAudit)
	mux.HandleFunc("GET /api/v1/dashboard", h.getDashboard)
	mux.HandleFunc("GET /api/v1/projects", h.listProjects)
	mux.HandleFunc("POST /api/v1/projects", h.createProject)
	mux.HandleFunc("GET /api/v1/projects/{id}", h.getProject)
	mux.HandleFunc("PATCH /api/v1/projects/{id}", h.updateProject)
	mux.HandleFunc("POST /api/v1/projects/{id}/archive", h.archiveProject)
	mux.HandleFunc("POST /api/v1/projects/{id}/restore", h.restoreProject)
	mux.HandleFunc("GET /api/v1/projects/{id}/members", h.listProjectMembers)
	mux.HandleFunc("GET /api/v1/projects/{id}/member-candidates", h.searchProjectMemberCandidates)
	mux.HandleFunc("POST /api/v1/projects/{id}/members", h.addProjectMember)
	mux.HandleFunc("PATCH /api/v1/projects/{id}/members/{userId}", h.updateProjectMember)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/members/{userId}", h.removeProjectMember)
	mux.HandleFunc("POST /api/v1/projects/{id}/repositories", h.createProjectRepository)
	mux.HandleFunc("PUT /api/v1/projects/{id}/repositories/{repoId}", h.updateProjectRepository)
	mux.HandleFunc("PATCH /api/v1/projects/{id}/repositories/{repoId}", h.updateProjectRepository)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/repositories/{repoId}", h.deleteProjectRepository)
	mux.HandleFunc("GET /api/v1/projects/{id}/activity", h.listProjectActivity)
	mux.HandleFunc("GET /api/v1/projects/{id}/categories", h.listProjectCategories)
	mux.HandleFunc("POST /api/v1/projects/{id}/categories", h.createProjectCategory)
	mux.HandleFunc("PATCH /api/v1/projects/{id}/categories/{categoryId}", h.updateProjectCategory)
	mux.HandleFunc("GET /api/v1/projects/{id}/categories/{categoryId}/impact", h.getProjectCategoryDeleteImpact)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/categories/{categoryId}", h.deleteProjectCategory)
	mux.HandleFunc("GET /api/v1/projects/{id}/labels", h.listProjectLabels)
	mux.HandleFunc("POST /api/v1/projects/{id}/labels", h.createProjectLabel)
	mux.HandleFunc("PATCH /api/v1/projects/{id}/labels/{labelId}", h.updateProjectLabel)
	mux.HandleFunc("GET /api/v1/projects/{id}/labels/{labelId}/impact", h.getProjectLabelDeleteImpact)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/labels/{labelId}", h.deleteProjectLabel)
	mux.HandleFunc("GET /api/v1/projects/{id}/tasks", h.listProjectTasks)
	mux.HandleFunc("POST /api/v1/projects/{id}/tasks", h.createTask)
	mux.HandleFunc("POST /api/v1/projects/{id}/tasks/bulk", h.bulkTasks)
	mux.HandleFunc("GET /api/v1/tasks", h.listMyTasks)
	mux.HandleFunc("GET /api/v1/tasks/filter-options", h.listTaskFilterOptions)
	mux.HandleFunc("GET /api/v1/tasks/{id}", h.getTask)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}", h.updateTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/assign", h.assignTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/claim", h.claimTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/start", h.startTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/submit", h.submitTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/transfer", h.transferTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/accept", h.acceptTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/reject", h.rejectTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/cancel", h.cancelTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/reopen", h.reopenTask)
	mux.HandleFunc("GET /api/v1/tasks/{id}/history", h.listTaskHistory)
	mux.HandleFunc("GET /api/v1/tasks/{id}/subtasks", h.listSubtasks)
	mux.HandleFunc("POST /api/v1/tasks/{id}/subtasks", h.createSubtask)
	mux.HandleFunc("GET /api/v1/tasks/{id}/relations", h.listTaskRelations)
	mux.HandleFunc("POST /api/v1/tasks/{id}/relations", h.createTaskRelation)
	mux.HandleFunc("DELETE /api/v1/tasks/{id}/relations/{relationId}", h.deleteTaskRelation)
	mux.HandleFunc("GET /api/v1/checklist-templates", h.listSystemChecklistTemplates)
	mux.HandleFunc("POST /api/v1/checklist-templates", h.createSystemChecklistTemplate)
	mux.HandleFunc("GET /api/v1/checklist-templates/{templateId}", h.getSystemChecklistTemplate)
	mux.HandleFunc("PATCH /api/v1/checklist-templates/{templateId}", h.updateSystemChecklistTemplate)
	mux.HandleFunc("DELETE /api/v1/checklist-templates/{templateId}", h.deleteSystemChecklistTemplate)
	mux.HandleFunc("POST /api/v1/checklist-templates/{templateId}/items", h.createSystemChecklistTemplateItem)
	mux.HandleFunc("PATCH /api/v1/checklist-templates/{templateId}/items/reorder", h.reorderSystemChecklistTemplateItems)
	mux.HandleFunc("PATCH /api/v1/checklist-templates/{templateId}/items/{itemId}", h.updateSystemChecklistTemplateItem)
	mux.HandleFunc("DELETE /api/v1/checklist-templates/{templateId}/items/{itemId}", h.deleteSystemChecklistTemplateItem)
	mux.HandleFunc("GET /api/v1/projects/{id}/checklist-templates", h.listProjectChecklistTemplates)
	mux.HandleFunc("POST /api/v1/projects/{id}/checklist-templates", h.createProjectChecklistTemplate)
	mux.HandleFunc("POST /api/v1/projects/{id}/checklist-templates/copy", h.copySystemChecklistTemplateToProject)
	mux.HandleFunc("GET /api/v1/projects/{id}/checklist-templates/{templateId}", h.getProjectChecklistTemplate)
	mux.HandleFunc("PATCH /api/v1/projects/{id}/checklist-templates/{templateId}", h.updateProjectChecklistTemplate)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/checklist-templates/{templateId}", h.deleteProjectChecklistTemplate)
	mux.HandleFunc("POST /api/v1/projects/{id}/checklist-templates/{templateId}/items", h.createProjectChecklistTemplateItem)
	mux.HandleFunc("PATCH /api/v1/projects/{id}/checklist-templates/{templateId}/items/reorder", h.reorderProjectChecklistTemplateItems)
	mux.HandleFunc("PATCH /api/v1/projects/{id}/checklist-templates/{templateId}/items/{itemId}", h.updateProjectChecklistTemplateItem)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/checklist-templates/{templateId}/items/{itemId}", h.deleteProjectChecklistTemplateItem)
	mux.HandleFunc("GET /api/v1/tasks/{id}/checklist-templates", h.listTaskChecklistTemplates)
	mux.HandleFunc("POST /api/v1/tasks/{id}/checklists/apply-template", h.applyChecklistTemplateToTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/checklists/from-template", h.applyChecklistTemplateToTask)
	mux.HandleFunc("GET /api/v1/tasks/{id}/checklists", h.listTaskChecklists)
	mux.HandleFunc("POST /api/v1/tasks/{id}/checklists", h.createTaskChecklist)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}/checklists/{checklistId}", h.updateTaskChecklist)
	mux.HandleFunc("DELETE /api/v1/tasks/{id}/checklists/{checklistId}", h.deleteTaskChecklist)
	mux.HandleFunc("POST /api/v1/tasks/{id}/checklists/{checklistId}/items", h.createTaskChecklistItem)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}/checklists/{checklistId}/move", h.moveTaskChecklist)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}/checklists/{checklistId}/items/reorder", h.reorderTaskChecklistItems)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}/checklists/{checklistId}/items/{itemId}", h.updateTaskChecklistItem)
	mux.HandleFunc("DELETE /api/v1/tasks/{id}/checklists/{checklistId}/items/{itemId}", h.deleteTaskChecklistItem)
	mux.HandleFunc("GET /api/v1/tasks/{id}/comments", h.listComments)
	mux.HandleFunc("POST /api/v1/tasks/{id}/comments", h.createComment)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}/comments/{commentId}", h.updateComment)
	mux.HandleFunc("DELETE /api/v1/tasks/{id}/comments/{commentId}", h.deleteComment)
	mux.HandleFunc("GET /api/v1/images/policy", h.getImagePolicy)
	mux.HandleFunc("POST /api/v1/projects/{id}/images", h.uploadImage)
	mux.HandleFunc("GET /api/v1/images/{id}", h.downloadImage)
	mux.HandleFunc("DELETE /api/v1/images/{id}", h.deleteImage)
	mux.HandleFunc("GET /api/v1/notifications", h.listNotifications)
	mux.HandleFunc("GET /api/v1/notifications/stream", h.streamNotifications)
	mux.HandleFunc("POST /api/v1/notifications/read-all", h.readAllNotifications)
	mux.HandleFunc("GET /api/v1/notifications/{id}", h.getNotification)
	mux.HandleFunc("POST /api/v1/notifications/{id}/read", h.readNotification)
	mux.HandleFunc("GET /api/v1/notifications/devices", h.listNotificationDevices)
	mux.HandleFunc("PUT /api/v1/notifications/devices/{deviceId}", h.updateNotificationDevice)
	return cors(mux)
}
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "tauri://localhost" || origin == "http://tauri.localhost" || origin == "https://tauri.localhost" || origin == "http://localhost:1420" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimit(w, r, v, 4096)
}

func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request too large"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return false
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return false
	}
	return true
}
func bearer(r *http.Request) string {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || len(parts[1]) > 128 {
		return ""
	}
	return parts[1]
}
func (h *handler) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnauthorized):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	case errors.Is(err, ErrInvalidPassword):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid password"})
	case errors.Is(err, ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	case errors.Is(err, ErrLastAdmin):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "last_system_admin", "message": "至少保留一名有效系统管理员。"})
	case errors.Is(err, ErrLastProjectAdmin):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "last_project_admin", "message": "每个项目至少保留一名有效项目管理员，请先指定替代者。"})
	case errors.Is(err, ErrImageTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "image_too_large", "message": "图片超过允许的大小上限。"})
	case errors.Is(err, ErrUnsupportedImage):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "validation_failed", "fields": []FieldError{{Field: "file", Message: "仅支持有效的 PNG、JPEG、GIF 或 WebP 图片。"}}})
	case errors.Is(err, ErrImageInUse):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "image_in_use", "message": "图片已关联任务或评论，请先移除后再重试。"})
	case errors.Is(err, ErrProjectArchived):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "project_archived", "message": "project archived"})
	case errors.Is(err, ErrInvalidTaskFilter):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
	case errors.Is(err, ErrInvalidNotificationFilter):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
	case errors.Is(err, ErrTaskConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_conflict", "message": "任务已被其他人更新，请刷新后重试。"})
	case errors.Is(err, ErrTaskAlreadyAssigned):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_already_assigned", "message": "任务已有负责人，请刷新后查看。"})
	case errors.Is(err, ErrTaskNotAssignable):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_not_assignable", "message": "当前任务状态不允许分派或认领。"})
	case errors.Is(err, ErrParentHasUnfinishedSubtasks):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "parent_has_unfinished_subtasks", "message": "父任务仍有未完成或待验收的子任务，请先完成或取消这些子任务。"})
	case errors.Is(err, ErrParentNotAcceptingSubtasks):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "parent_not_accepting_subtasks", "message": "仅待处理或进行中的顶层任务可以新建子任务，请先退回或重开父任务。"})
	case errors.Is(err, ErrNestedSubtasksUnsupported):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "subtask_depth_exceeded", "message": "子任务下不能继续创建子任务。"})
	case errors.Is(err, ErrParentLocksSubtaskReopen):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "parent_locked_for_subtask_reopen", "message": "父任务待验收或已完成，请先退回或重新打开父任务后再重开子任务。"})
	case errors.Is(err, ErrTaskRelationSelf):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_relation_self", "message": "不能将任务关联到自身。"})
	case errors.Is(err, ErrTaskRelationCrossProject):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_relation_cross_project", "message": "只能在同一个项目内建立任务关系。"})
	case errors.Is(err, ErrTaskRelationDuplicate):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_relation_duplicate", "message": "该任务关系已存在。"})
	case errors.Is(err, ErrTaskRelationParentChild):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_relation_parent_child", "message": "父子任务之间不能建立阻塞关系。"})
	case errors.Is(err, ErrTaskRelationCycle):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "task_relation_cycle", "message": "不能建立循环阻塞依赖。"})
	case errors.Is(err, ErrInvalidTaskTransition):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "invalid_task_transition", "message": "当前任务状态不允许执行此操作。"})
	case errors.Is(err, ErrChecklistTemplateConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "checklist_template_conflict", "message": "检查清单模板已被其他人更新，请刷新后重试。"})
	case errors.Is(err, ErrChecklistConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "checklist_conflict", "message": "检查清单已被其他人更新，请刷新后重试。"})
	case errors.Is(err, ErrCommentConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "comment_conflict", "message": "评论已被修改，请刷新后重试。"})
	case errors.Is(err, ErrCommentDeleted):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "comment_deleted", "message": "评论已删除，无法编辑。"})
	case errors.Is(err, ErrInvalidName):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid account field"})
	default:
		var conflicts *ConflictError
		if errors.As(err, &conflicts) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "conflict", "message": conflicts.Message})
			return
		}
		var validation *ValidationErrors
		if errors.As(err, &validation) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "validation_failed", "fields": validation.Errors})
			return
		}
		log.Printf("request failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
	}
}
func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if !decode(w, r, &input) {
		return
	}
	key := strings.ToLower(strings.TrimSpace(input.Username))
	if key == "" || len(key) > 256 || len(input.Password) > 1024 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	h.mu.Lock()
	now := time.Now()
	f, exists := h.failures[key]
	if exists && !now.Before(f.until) && now.Sub(f.last) >= loginFailureTTL {
		delete(h.failures, key)
		f, exists = failure{}, false
	}
	if !exists && len(h.failures) >= maxTrackedLogins {
		for name, entry := range h.failures {
			if !now.Before(entry.until) && now.Sub(entry.last) >= loginFailureTTL {
				delete(h.failures, name)
			}
		}
	}
	full := !exists && len(h.failures) >= maxTrackedLogins
	if !exists && !full {
		f.last = now
		h.failures[key] = f
	}
	locked := now.Before(f.until)
	h.mu.Unlock()
	if locked || full {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily limited"})
		return
	}
	session, err := h.store.Login(r.Context(), input.Username, input.Password, input.Remember)
	if err != nil {
		if errors.Is(err, ErrUnauthorized) {
			h.mu.Lock()
			var present bool
			f, present = h.failures[key]
			if !present && len(h.failures) >= maxTrackedLogins {
				h.mu.Unlock()
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily limited"})
				return
			}
			f.last = time.Now()
			f.attempts++
			if f.attempts >= 5 {
				f.until = time.Now().Add(15 * time.Minute)
				f.attempts = 0
			}
			h.failures[key] = f
			h.mu.Unlock()
		}
		h.fail(w, err)
		return
	}
	h.mu.Lock()
	delete(h.failures, key)
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, session)
}
func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	if token == "" {
		h.fail(w, ErrUnauthorized)
		return
	}
	session, err := h.store.Me(r.Context(), token)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session)
}
func (h *handler) changePassword(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	if token == "" {
		h.fail(w, ErrUnauthorized)
		return
	}
	var input struct {
		Old string `json:"old_password"`
		New string `json:"new_password"`
	}
	if !decode(w, r, &input) {
		return
	}
	session, err := h.store.ChangePassword(r.Context(), token, input.Old, input.New)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session)
}
func (h *handler) logout(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	if token == "" {
		h.fail(w, ErrUnauthorized)
		return
	}
	if err := h.store.Logout(r.Context(), token); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
