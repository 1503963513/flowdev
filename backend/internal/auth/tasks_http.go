package auth

import (
	"errors"
	"net/http"
	"strconv"
)

func (h *handler) requireTaskSession(w http.ResponseWriter, r *http.Request) (Session, TaskStore, bool) {
	session, _, ok := h.requireProjectSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	tasks, ok := h.store.(TaskStore)
	if !ok {
		h.fail(w, errors.New("task management is not configured"))
		return Session{}, nil, false
	}
	return session, tasks, true
}

func parseTaskListQuery(w http.ResponseWriter, r *http.Request, filter *TaskFilter) bool {
	page, size, ok := decodePage(w, r)
	if !ok {
		return false
	}
	filter.Page = page
	filter.PageSize = size
	values := r.URL.Query()
	filter.Query = values.Get("q")
	filter.Status = values.Get("status")
	filter.Priority = values.Get("priority")
	filter.AssigneeID = values.Get("assignee_id")
	filter.Sort = values.Get("sort")
	if raw := values.Get("unassigned"); raw != "" {
		unassigned, err := strconv.ParseBool(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return false
		}
		filter.Unassigned = unassigned
	}
	return true
}

func (h *handler) listProjectTasks(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var filter TaskFilter
	if !parseTaskListQuery(w, r, &filter) {
		return
	}
	result, err := tasks.ListProjectTasks(r.Context(), session.User.ID, projectID, filter)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input CreateTaskInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	task, err := tasks.CreateTask(r.Context(), session.User.ID, projectID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, task)
}

func (h *handler) getTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	task, err := tasks.GetTask(r.Context(), session.User.ID, taskID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) updateTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input UpdateTaskInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	task, err := tasks.UpdateTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) assignTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input AssignTaskInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	task, err := tasks.AssignTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) claimTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input ClaimTaskInput
	if r.ContentLength != 0 {
		if !decodeLimit(w, r, &input, 1<<20) {
			return
		}
	}
	task, err := tasks.ClaimTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) listMyTasks(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	result, err := tasks.ListMyTasks(r.Context(), session.User.ID, MyTaskFilter{
		Scope: values.Get("scope"), ProjectID: values.Get("project_id"), Query: values.Get("q"),
		Status: values.Get("status"), Priority: values.Get("priority"), Sort: values.Get("sort"),
		Page: page, PageSize: size,
	})
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
