package auth

import (
	"errors"
	"net/http"
)

func (h *handler) requireProjectSession(w http.ResponseWriter, r *http.Request) (Session, ProjectStore, bool) {
	token := bearer(r)
	if token == "" {
		h.fail(w, ErrUnauthorized)
		return Session{}, nil, false
	}
	session, err := h.store.Me(r.Context(), token)
	if err != nil {
		h.fail(w, err)
		return Session{}, nil, false
	}
	if session.MustChangePassword {
		h.fail(w, ErrForbidden)
		return Session{}, nil, false
	}
	projects, ok := h.store.(ProjectStore)
	if !ok {
		h.fail(w, errors.New("project management is not configured"))
		return Session{}, nil, false
	}
	return session, projects, true
}

func projectIDFromRequest(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	value := r.PathValue(name)
	if !validUserID(value) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return "", false
	}
	return value, true
}

func (h *handler) listProjects(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	result, err := projects.ListProjects(r.Context(), session.User.ID, ProjectFilter{Query: r.URL.Query().Get("q"), Page: page, PageSize: size})
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createProject(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	if !session.User.SystemAdmin {
		h.fail(w, ErrForbidden)
		return
	}
	var input CreateProjectInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	project, err := projects.CreateProject(r.Context(), session.User.ID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, project)
}

func (h *handler) getProject(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := projects.GetProject(r.Context(), session.User.ID, projectID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) updateProject(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input UpdateProjectInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	result, err := projects.UpdateProject(r.Context(), session.User.ID, projectID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) archiveProject(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	project, err := projects.ArchiveProject(r.Context(), session.User.ID, projectID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}

func (h *handler) restoreProject(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	project, err := projects.RestoreProject(r.Context(), session.User.ID, projectID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}

func (h *handler) addProjectMember(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input AddProjectMemberInput
	if !decode(w, r, &input) {
		return
	}
	member, err := projects.AddProjectMember(r.Context(), session.User.ID, projectID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, member)
}

func (h *handler) updateProjectMember(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	userID, ok := projectIDFromRequest(w, r, "userId")
	if !ok {
		return
	}
	var input UpdateProjectMemberInput
	if !decode(w, r, &input) {
		return
	}
	member, err := projects.UpdateProjectMember(r.Context(), session.User.ID, projectID, userID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, member)
}

func (h *handler) removeProjectMember(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	userID, ok := projectIDFromRequest(w, r, "userId")
	if !ok {
		return
	}
	if err := projects.RemoveProjectMember(r.Context(), session.User.ID, projectID, userID); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) createProjectRepository(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input ProjectRepositoryInput
	if !decode(w, r, &input) {
		return
	}
	repository, err := projects.CreateProjectRepository(r.Context(), session.User.ID, projectID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, repository)
}

func (h *handler) updateProjectRepository(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	repositoryID, ok := projectIDFromRequest(w, r, "repoId")
	if !ok {
		return
	}
	var input UpdateRepositoryInput
	if !decode(w, r, &input) {
		return
	}
	repository, err := projects.UpdateProjectRepository(r.Context(), session.User.ID, projectID, repositoryID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, repository)
}

func (h *handler) deleteProjectRepository(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	repositoryID, ok := projectIDFromRequest(w, r, "repoId")
	if !ok {
		return
	}
	if err := projects.DeleteProjectRepository(r.Context(), session.User.ID, projectID, repositoryID); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) listProjectActivity(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	result, err := projects.ListProjectActivity(r.Context(), session.User.ID, projectID, page, size)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (h *handler) listProjectMembers(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	detail, err := projects.GetProject(r.Context(), session.User.ID, projectID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": detail.Members})
}

func (h *handler) searchProjectMemberCandidates(w http.ResponseWriter, r *http.Request) {
	session, projects, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	result, err := projects.SearchProjectMemberCandidates(r.Context(), session.User.ID, projectID, r.URL.Query().Get("q"), page, size)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
