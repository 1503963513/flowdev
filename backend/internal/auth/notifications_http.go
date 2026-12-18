package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"
)

func (h *handler) requireNotificationSession(w http.ResponseWriter, r *http.Request) (Session, NotificationStore, bool) {
	session, _, ok := h.requireProjectSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	notifications, ok := h.store.(NotificationStore)
	if !ok {
		h.fail(w, errors.New("notification management is not configured"))
		return Session{}, nil, false
	}
	return session, notifications, true
}

func (h *handler) listNotifications(w http.ResponseWriter, r *http.Request) {
	session, notifications, ok := h.requireNotificationSession(w, r)
	if !ok {
		return
	}
	page, size, ok := decodePage(w, r)
	if !ok {
		return
	}
	result, err := notifications.ListNotifications(r.Context(), session.User.ID, r.URL.Query().Get("status"), page, size)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) getNotification(w http.ResponseWriter, r *http.Request) {
	session, notifications, ok := h.requireNotificationSession(w, r)
	if !ok {
		return
	}
	notificationID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	item, err := notifications.GetNotification(r.Context(), session.User.ID, notificationID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *handler) readNotification(w http.ResponseWriter, r *http.Request) {
	session, notifications, ok := h.requireNotificationSession(w, r)
	if !ok {
		return
	}
	notificationID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	result, err := notifications.MarkNotificationRead(r.Context(), session.User.ID, notificationID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) readAllNotifications(w http.ResponseWriter, r *http.Request) {
	session, notifications, ok := h.requireNotificationSession(w, r)
	if !ok {
		return
	}
	result, err := notifications.MarkAllNotificationsRead(r.Context(), session.User.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) listNotificationDevices(w http.ResponseWriter, r *http.Request) {
	session, notifications, ok := h.requireNotificationSession(w, r)
	if !ok {
		return
	}
	items, err := notifications.ListNotificationDevices(r.Context(), session.User.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *handler) updateNotificationDevice(w http.ResponseWriter, r *http.Request) {
	session, notifications, ok := h.requireNotificationSession(w, r)
	if !ok {
		return
	}
	var input struct {
		Platform       *string `json:"platform,omitempty"`
		DesktopEnabled *bool   `json:"desktop_enabled"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.DesktopEnabled == nil {
		h.fail(w, projectValidation("desktop_enabled", "必须指定桌面通知开关。"))
		return
	}
	platform := ""
	if input.Platform != nil {
		platform = *input.Platform
	}
	device, err := notifications.UpsertNotificationDevice(r.Context(), session.User.ID, r.PathValue("deviceId"), platform, *input.DesktopEnabled)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, device)
}

func parseNotificationCursor(w http.ResponseWriter, r *http.Request) (int64, bool, bool) {
	values, exists := r.URL.Query()["after_id"]
	if !exists {
		return 0, false, true
	}
	if len(values) != 1 || values[0] == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return 0, false, false
	}
	value, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil || value < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return 0, false, false
	}
	return value, true, true
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func (h *handler) streamNotifications(w http.ResponseWriter, r *http.Request) {
	session, notifications, ok := h.requireNotificationSession(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		h.fail(w, errors.New("streaming is not supported by this response writer"))
		return
	}
	afterID, hasAfter, ok := parseNotificationCursor(w, r)
	if !ok {
		return
	}
	events, unsubscribe := notifications.SubscribeNotifications(session.User.ID)
	defer unsubscribe()
	cursor := afterID
	if !hasAfter {
		latest, err := notifications.LatestNotificationID(r.Context(), session.User.ID)
		if err != nil {
			h.fail(w, err)
			return
		}
		cursor = latest
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	validSession := func() bool {
		token := bearer(r)
		if token == "" {
			return false
		}
		current, err := h.store.Me(r.Context(), token)
		return err == nil && !current.MustChangePassword && current.User.ID == session.User.ID
	}
	catchUp := func() error {
		for {
			items, err := notifications.ListNotificationsAfter(r.Context(), session.User.ID, cursor, notificationStreamBatchSize)
			if err != nil {
				return err
			}
			for _, item := range items {
				if err = writeSSE(w, flusher, "notification", item); err != nil {
					return err
				}
				id, parseErr := strconv.ParseInt(item.ID, 10, 64)
				if parseErr != nil {
					return parseErr
				}
				if id > cursor {
					cursor = id
				}
			}
			if len(items) < notificationStreamBatchSize {
				return nil
			}
		}
	}
	if err := catchUp(); err != nil {
		log.Printf("notification stream catch-up failed: %v", err)
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-events:
			if !validSession() {
				return
			}
			switch event.action {
			case "inbox":
				if err := catchUp(); err != nil {
					log.Printf("notification stream delivery failed: %v", err)
					return
				}
			case "read":
				if err := writeSSE(w, flusher, "read", map[string]any{"id": event.notificationID, "read_at": event.readAt, "unread_count": event.unreadCount}); err != nil {
					return
				}
			case "read_all":
				if err := writeSSE(w, flusher, "read_all", map[string]any{"unread_count": event.unreadCount}); err != nil {
					return
				}
			}
		case <-heartbeat.C:
			if !validSession() {
				return
			}
			if err := catchUp(); err != nil {
				log.Printf("notification stream heartbeat sync failed: %v", err)
				return
			}
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
