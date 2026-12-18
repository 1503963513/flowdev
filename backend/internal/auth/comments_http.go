package auth

import (
	"errors"
	"net/http"
)

func (h *handler) requireCommentSession(w http.ResponseWriter, r *http.Request) (Session, CommentStore, bool) {
	session, _, ok := h.requireProjectSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	comments, ok := h.store.(CommentStore)
	if !ok {
		h.fail(w, errors.New("comment management is not configured"))
		return Session{}, nil, false
	}
	return session, comments, true
}

func (h *handler) listComments(w http.ResponseWriter, r *http.Request) {
	session, comments, ok := h.requireCommentSession(w, r)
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
	result, err := comments.ListComments(r.Context(), session.User.ID, taskID, page, size)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) createComment(w http.ResponseWriter, r *http.Request) {
	session, comments, ok := h.requireCommentSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	var input CreateCommentInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	created, err := comments.CreateComment(r.Context(), session.User.ID, taskID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *handler) updateComment(w http.ResponseWriter, r *http.Request) {
	session, comments, ok := h.requireCommentSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	commentID, ok := projectIDFromRequest(w, r, "commentId")
	if !ok {
		return
	}
	var input UpdateCommentInput
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	updated, err := comments.UpdateComment(r.Context(), session.User.ID, taskID, commentID, input)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) deleteComment(w http.ResponseWriter, r *http.Request) {
	session, comments, ok := h.requireCommentSession(w, r)
	if !ok {
		return
	}
	taskID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	commentID, ok := projectIDFromRequest(w, r, "commentId")
	if !ok {
		return
	}
	deleted, err := comments.DeleteComment(r.Context(), session.User.ID, taskID, commentID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, deleted)
}
