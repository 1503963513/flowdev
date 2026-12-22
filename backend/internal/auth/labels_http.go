package auth

import (
	"errors"
	"net/http"
)

func (h *handler) requireProjectLabelSession(w http.ResponseWriter, r *http.Request) (Session, ProjectLabelStore, bool) {
	session, _, ok := h.requireProjectSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	labels, ok := h.store.(ProjectLabelStore)
	if !ok {
		h.fail(w, errors.New("project labels are not configured"))
		return Session{}, nil, false
	}
	return session, labels, true
}

func (h *handler) listProjectLabels(w http.ResponseWriter, r *http.Request) {
	session, labels, ok := h.requireProjectLabelSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := labels.ListProjectLabels(r.Context(), session.User.ID, projectID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createProjectLabel(w http.ResponseWriter, r *http.Request) {
	session, labels, ok := h.requireProjectLabelSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input ProjectLabelInput
	if !decode(w, r, &input) {
		return
	}
	label, err := labels.CreateProjectLabel(r.Context(), session.User.ID, projectID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, label)
}

func (h *handler) updateProjectLabel(w http.ResponseWriter, r *http.Request) {
	session, labels, ok := h.requireProjectLabelSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	labelID, ok := projectIDFromRequest(w, r, "labelId")
	if !ok {
		return
	}
	var input ProjectLabelInput
	if !decode(w, r, &input) {
		return
	}
	label, err := labels.UpdateProjectLabel(r.Context(), session.User.ID, projectID, labelID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, label)
}

func (h *handler) getProjectLabelDeleteImpact(w http.ResponseWriter, r *http.Request) {
	session, labels, ok := h.requireProjectLabelSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	labelID, ok := projectIDFromRequest(w, r, "labelId")
	if !ok {
		return
	}
	impact, err := labels.GetProjectLabelDeleteImpact(r.Context(), session.User.ID, projectID, labelID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

func (h *handler) deleteProjectLabel(w http.ResponseWriter, r *http.Request) {
	session, labels, ok := h.requireProjectLabelSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	labelID, ok := projectIDFromRequest(w, r, "labelId")
	if !ok {
		return
	}
	if r.URL.Query().Get("confirmed") != "true" {
		h.fail(w, projectValidation("confirmed", "请先确认删除标签及受影响任务。"))
		return
	}
	if err := labels.DeleteProjectLabel(r.Context(), session.User.ID, projectID, labelID); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
