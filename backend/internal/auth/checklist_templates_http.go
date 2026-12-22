package auth

import (
	"errors"
	"net/http"
	"strings"
)

func (h *handler) requireChecklistTemplateSession(w http.ResponseWriter, r *http.Request) (Session, ChecklistTemplateStore, bool) {
	session, _, ok := h.requireTaskSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	templates, ok := h.store.(ChecklistTemplateStore)
	if !ok {
		h.fail(w, errors.New("checklist templates are not configured"))
		return Session{}, nil, false
	}
	return session, templates, true
}

func (h *handler) requireConfirmedChecklistTemplateDelete(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Query().Get("confirmed") != "true" {
		h.fail(w, projectValidation("confirmed", "请先确认删除模板或模板检查项；删除后不可恢复。"))
		return false
	}
	return true
}

func (h *handler) listSystemChecklistTemplates(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	result, err := templates.ListSystemChecklistTemplates(r.Context(), session.User.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) getSystemChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	result, err := templates.GetSystemChecklistTemplate(r.Context(), session.User.ID, templateID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createSystemChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	var input CreateChecklistTemplateInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	created, err := templates.CreateSystemChecklistTemplate(r.Context(), session.User.ID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *handler) updateSystemChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	var input UpdateChecklistTemplateInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.UpdateSystemChecklistTemplate(r.Context(), session.User.ID, templateID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) deleteSystemChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	if !h.requireConfirmedChecklistTemplateDelete(w, r) {
		return
	}
	version, ok := h.checklistVersionFromQuery(w, r)
	if !ok {
		return
	}
	if err := templates.DeleteSystemChecklistTemplate(r.Context(), session.User.ID, templateID, version); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) createSystemChecklistTemplateItem(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	var input CreateChecklistTemplateItemInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.CreateSystemChecklistTemplateItem(r.Context(), session.User.ID, templateID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, updated)
}

func (h *handler) updateSystemChecklistTemplateItem(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	itemID, ok := projectIDFromRequest(w, r, "itemId")
	if !ok {
		return
	}
	var input UpdateChecklistTemplateItemInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.UpdateSystemChecklistTemplateItem(r.Context(), session.User.ID, templateID, itemID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) deleteSystemChecklistTemplateItem(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	itemID, ok := projectIDFromRequest(w, r, "itemId")
	if !ok {
		return
	}
	if !h.requireConfirmedChecklistTemplateDelete(w, r) {
		return
	}
	version, ok := h.checklistVersionFromQuery(w, r)
	if !ok {
		return
	}
	updated, err := templates.DeleteSystemChecklistTemplateItem(r.Context(), session.User.ID, templateID, itemID, version)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) reorderSystemChecklistTemplateItems(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	var input ReorderChecklistTemplateItemsInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.ReorderSystemChecklistTemplateItems(r.Context(), session.User.ID, templateID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) listProjectChecklistTemplates(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := templates.ListProjectChecklistTemplates(r.Context(), session.User.ID, projectID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) getProjectChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	result, err := templates.GetProjectChecklistTemplate(r.Context(), session.User.ID, projectID, templateID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createProjectChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input CreateChecklistTemplateInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	created, err := templates.CreateProjectChecklistTemplate(r.Context(), session.User.ID, projectID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *handler) copySystemChecklistTemplateToProject(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input CopyChecklistTemplateInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	sourceID := strings.TrimSpace(input.TemplateID)
	if sourceID == "" {
		sourceID = strings.TrimSpace(input.SourceTemplateID)
	}
	if !validUserID(sourceID) {
		h.fail(w, projectValidation("template_id", "请选择有效的检查清单模板。"))
		return
	}
	created, err := templates.CopySystemChecklistTemplateToProject(r.Context(), session.User.ID, projectID, sourceID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *handler) updateProjectChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	var input UpdateChecklistTemplateInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.UpdateProjectChecklistTemplate(r.Context(), session.User.ID, projectID, templateID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) deleteProjectChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	if !h.requireConfirmedChecklistTemplateDelete(w, r) {
		return
	}
	version, ok := h.checklistVersionFromQuery(w, r)
	if !ok {
		return
	}
	if err := templates.DeleteProjectChecklistTemplate(r.Context(), session.User.ID, projectID, templateID, version); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) createProjectChecklistTemplateItem(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	var input CreateChecklistTemplateItemInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.CreateProjectChecklistTemplateItem(r.Context(), session.User.ID, projectID, templateID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, updated)
}

func (h *handler) updateProjectChecklistTemplateItem(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	itemID, ok := projectIDFromRequest(w, r, "itemId")
	if !ok {
		return
	}
	var input UpdateChecklistTemplateItemInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.UpdateProjectChecklistTemplateItem(r.Context(), session.User.ID, projectID, templateID, itemID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) deleteProjectChecklistTemplateItem(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	itemID, ok := projectIDFromRequest(w, r, "itemId")
	if !ok {
		return
	}
	if !h.requireConfirmedChecklistTemplateDelete(w, r) {
		return
	}
	version, ok := h.checklistVersionFromQuery(w, r)
	if !ok {
		return
	}
	updated, err := templates.DeleteProjectChecklistTemplateItem(r.Context(), session.User.ID, projectID, templateID, itemID, version)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) reorderProjectChecklistTemplateItems(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	templateID, ok := projectIDFromRequest(w, r, "templateId")
	if !ok {
		return
	}
	var input ReorderChecklistTemplateItemsInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := templates.ReorderProjectChecklistTemplateItems(r.Context(), session.User.ID, projectID, templateID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) listTaskChecklistTemplates(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := templates.ListTaskChecklistTemplates(r.Context(), session.User.ID, taskID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (h *handler) applyChecklistTemplateToTask(w http.ResponseWriter, r *http.Request) {
	session, templates, ok := h.requireChecklistTemplateSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input ApplyChecklistTemplateInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	created, err := templates.ApplyChecklistTemplateToTask(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}
