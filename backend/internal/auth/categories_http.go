package auth

import (
	"errors"
	"net/http"
)

func (h *handler) requireProjectCategorySession(w http.ResponseWriter, r *http.Request) (Session, ProjectCategoryStore, bool) {
	session, _, ok := h.requireProjectSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	categories, ok := h.store.(ProjectCategoryStore)
	if !ok {
		h.fail(w, errors.New("project categories are not configured"))
		return Session{}, nil, false
	}
	return session, categories, true
}

func (h *handler) listProjectCategories(w http.ResponseWriter, r *http.Request) {
	session, categories, ok := h.requireProjectCategorySession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := categories.ListProjectCategories(r.Context(), session.User.ID, projectID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createProjectCategory(w http.ResponseWriter, r *http.Request) {
	session, categories, ok := h.requireProjectCategorySession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input ProjectCategoryInput
	if !decode(w, r, &input) {
		return
	}
	category, err := categories.CreateProjectCategory(r.Context(), session.User.ID, projectID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, category)
}

func (h *handler) updateProjectCategory(w http.ResponseWriter, r *http.Request) {
	session, categories, ok := h.requireProjectCategorySession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	categoryID, ok := projectIDFromRequest(w, r, "categoryId")
	if !ok {
		return
	}
	var input ProjectCategoryInput
	if !decode(w, r, &input) {
		return
	}
	category, err := categories.UpdateProjectCategory(r.Context(), session.User.ID, projectID, categoryID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, category)
}

func (h *handler) getProjectCategoryDeleteImpact(w http.ResponseWriter, r *http.Request) {
	session, categories, ok := h.requireProjectCategorySession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	categoryID, ok := projectIDFromRequest(w, r, "categoryId")
	if !ok {
		return
	}
	impact, err := categories.GetProjectCategoryDeleteImpact(r.Context(), session.User.ID, projectID, categoryID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

func (h *handler) deleteProjectCategory(w http.ResponseWriter, r *http.Request) {
	session, categories, ok := h.requireProjectCategorySession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	categoryID, ok := projectIDFromRequest(w, r, "categoryId")
	if !ok {
		return
	}
	if r.URL.Query().Get("confirmed") != "true" {
		h.fail(w, projectValidation("confirmed", "请先确认删除分类及受影响任务。"))
		return
	}
	if err := categories.DeleteProjectCategory(r.Context(), session.User.ID, projectID, categoryID); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
