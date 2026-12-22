package auth

import "net/http"

func (h *handler) listTaskRelations(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := tasks.ListTaskRelations(r.Context(), session.User.ID, taskID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createTaskRelation(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input CreateTaskRelationInput
	if !decodeLimit(w, r, &input, 1<<16) {
		return
	}
	created, err := tasks.CreateTaskRelation(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *handler) deleteTaskRelation(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	relationID, ok := projectIDFromRequest(w, r, "relationId")
	if !ok {
		return
	}
	if err := tasks.DeleteTaskRelation(r.Context(), session.User.ID, taskID, relationID); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
