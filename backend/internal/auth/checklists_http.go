package auth

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (h *handler) requireChecklistSession(w http.ResponseWriter, r *http.Request) (Session, ChecklistStore, bool) {
	session, _, ok := h.requireTaskSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	checklists, ok := h.store.(ChecklistStore)
	if !ok {
		h.fail(w, errors.New("task checklists are not configured"))
		return Session{}, nil, false
	}
	return session, checklists, true
}

func (h *handler) checklistVersionFromQuery(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("version"))
	if raw == "" {
		h.fail(w, validChecklistVersion(0))
		return 0, false
	}
	version, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		h.fail(w, validChecklistVersion(0))
		return 0, false
	}
	if err = validChecklistVersion(version); err != nil {
		h.fail(w, err)
		return 0, false
	}
	return version, true
}

func (h *handler) requireConfirmedChecklistDelete(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Query().Get("confirmed") != "true" {
		h.fail(w, projectValidation("confirmed", "请先确认删除清单或检查项；删除后不可恢复。"))
		return false
	}
	return true
}

func (h *handler) listTaskChecklists(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := checklists.ListTaskChecklists(r.Context(), session.User.ID, taskID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createTaskChecklist(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input CreateChecklistInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	created, err := checklists.CreateTaskChecklist(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *handler) updateTaskChecklist(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	checklistID, ok := projectIDFromRequest(w, r, "checklistId")
	if !ok {
		return
	}
	var input UpdateChecklistInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := checklists.UpdateTaskChecklist(r.Context(), session.User.ID, taskID, checklistID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) deleteTaskChecklist(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	checklistID, ok := projectIDFromRequest(w, r, "checklistId")
	if !ok {
		return
	}
	if !h.requireConfirmedChecklistDelete(w, r) {
		return
	}
	version, ok := h.checklistVersionFromQuery(w, r)
	if !ok {
		return
	}
	if err := checklists.DeleteTaskChecklist(r.Context(), session.User.ID, taskID, checklistID, version); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) createTaskChecklistItem(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	checklistID, ok := projectIDFromRequest(w, r, "checklistId")
	if !ok {
		return
	}
	var input CreateChecklistItemInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := checklists.CreateTaskChecklistItem(r.Context(), session.User.ID, taskID, checklistID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, updated)
}

func (h *handler) updateTaskChecklistItem(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	checklistID, ok := projectIDFromRequest(w, r, "checklistId")
	if !ok {
		return
	}
	itemID, ok := projectIDFromRequest(w, r, "itemId")
	if !ok {
		return
	}
	var input UpdateChecklistItemInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := checklists.UpdateTaskChecklistItem(r.Context(), session.User.ID, taskID, checklistID, itemID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) deleteTaskChecklistItem(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	checklistID, ok := projectIDFromRequest(w, r, "checklistId")
	if !ok {
		return
	}
	itemID, ok := projectIDFromRequest(w, r, "itemId")
	if !ok {
		return
	}
	if !h.requireConfirmedChecklistDelete(w, r) {
		return
	}
	version, ok := h.checklistVersionFromQuery(w, r)
	if !ok {
		return
	}
	updated, err := checklists.DeleteTaskChecklistItem(r.Context(), session.User.ID, taskID, checklistID, itemID, version)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) reorderTaskChecklistItems(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	checklistID, ok := projectIDFromRequest(w, r, "checklistId")
	if !ok {
		return
	}
	var input ReorderChecklistItemsInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := checklists.ReorderTaskChecklistItems(r.Context(), session.User.ID, taskID, checklistID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) moveTaskChecklist(w http.ResponseWriter, r *http.Request) {
	session, checklists, ok := h.requireChecklistSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	checklistID, ok := projectIDFromRequest(w, r, "checklistId")
	if !ok {
		return
	}
	var input MoveChecklistInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := checklists.MoveTaskChecklist(r.Context(), session.User.ID, taskID, checklistID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}
