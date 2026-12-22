package auth

import "net/http"

func (h *handler) listSubtasks(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	parentID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := tasks.ListSubtasks(r.Context(), session.User.ID, parentID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createSubtask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	parentID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input CreateSubtaskInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	created, err := tasks.CreateSubtask(r.Context(), session.User.ID, parentID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}
