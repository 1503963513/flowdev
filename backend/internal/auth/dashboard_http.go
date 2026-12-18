package auth

import (
	"errors"
	"net/http"
)

func (h *handler) getDashboard(w http.ResponseWriter, r *http.Request) {
	session, _, ok := h.requireProjectSession(w, r)
	if !ok {
		return
	}
	dashboard, ok := h.store.(DashboardStore)
	if !ok {
		h.fail(w, errors.New("dashboard is not configured"))
		return
	}
	result, err := dashboard.GetDashboard(r.Context(), session.User.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
