package auth

import "net/http"

func decodeOptionalTaskBody(w http.ResponseWriter, r *http.Request, value any) bool {
	if r.ContentLength == 0 {
		return true
	}
	return decodeLimit(w, r, value, 1<<20)
}

func (h *handler) startTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input TaskVersionInput
	if !decodeOptionalTaskBody(w, r, &input) {
		return
	}
	task, err := tasks.StartTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) submitTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input TaskVersionInput
	if !decodeOptionalTaskBody(w, r, &input) {
		return
	}
	task, err := tasks.SubmitTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) transferTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input TransferTaskInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	task, err := tasks.TransferTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) acceptTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input TaskAcceptInput
	if !decodeOptionalTaskBody(w, r, &input) {
		return
	}
	task, err := tasks.AcceptTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) rejectTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input TaskRejectInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	task, err := tasks.RejectTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) cancelTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input TaskCancelInput
	if !decodeOptionalTaskBody(w, r, &input) {
		return
	}
	task, err := tasks.CancelTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) reopenTask(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input TaskReopenInput
	if !decodeOptionalTaskBody(w, r, &input) {
		return
	}
	task, err := tasks.ReopenTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) listTaskHistory(w http.ResponseWriter, r *http.Request) {
	session, tasks, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	result, err := tasks.ListTaskHistory(r.Context(), session.User.ID, taskID, page, size)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
