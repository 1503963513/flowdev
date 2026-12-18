package auth

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
)

func (h *handler) requireImageSession(w http.ResponseWriter, r *http.Request) (Session, ImageStore, bool) {
	session, _, ok := h.requireProjectSession(w, r)
	if !ok {
		return Session{}, nil, false
	}
	images, ok := h.store.(ImageStore)
	if !ok {
		h.fail(w, errors.New("image management is not configured"))
		return Session{}, nil, false
	}
	return session, images, true
}

func (h *handler) getImagePolicy(w http.ResponseWriter, r *http.Request) {
	_, images, ok := h.requireImageSession(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, images.ImagePolicy())
}

func (h *handler) uploadImage(w http.ResponseWriter, r *http.Request) {
	session, images, ok := h.requireImageSession(w, r)
	if !ok {
		return
	}
	projectID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	policy := images.ImagePolicy()
	if r.Header.Get("Content-Type") != "" && strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		// Multipart framing adds a small amount of overhead around the file part.
		r.Body = http.MaxBytesReader(w, r.Body, policy.MaxBytes+(64<<10))
		reader, err := r.MultipartReader()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		for parts := 0; parts < 8; parts++ {
			part, nextErr := reader.NextPart()
			if errors.Is(nextErr, io.EOF) {
				break
			}
			if nextErr != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(nextErr, &tooLarge) {
					h.fail(w, ErrImageTooLarge)
				} else {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
				}
				return
			}
			if part.FormName() != "file" {
				_ = part.Close()
				continue
			}
			uploaded, uploadErr := images.UploadImage(r.Context(), session.User.ID, projectID, part, part.FileName())
			_ = part.Close()
			if uploadErr != nil {
				h.fail(w, uploadErr)
				return
			}
			writeJSON(w, http.StatusCreated, uploaded)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file"})
		return
	}
	// Raw binary uploads are accepted as well, with optional ?filename= metadata.
	r.Body = http.MaxBytesReader(w, r.Body, policy.MaxBytes+1)
	uploaded, err := images.UploadImage(r.Context(), session.User.ID, projectID, r.Body, r.URL.Query().Get("filename"))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			err = ErrImageTooLarge
		}
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, uploaded)
}

func (h *handler) downloadImage(w http.ResponseWriter, r *http.Request) {
	session, images, ok := h.requireImageSession(w, r)
	if !ok {
		return
	}
	imageID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	download, err := images.OpenImage(r.Context(), session.User.ID, imageID)
	if err != nil {
		h.fail(w, err)
		return
	}
	defer download.File.Close()
	disposition := "inline"
	marker := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("download")))
	if marker == "1" || marker == "true" {
		disposition = "attachment"
	}
	header := mime.FormatMediaType(disposition, map[string]string{"filename": download.Image.OriginalName})
	if header == "" {
		header = disposition
	}
	w.Header().Set("Content-Type", download.Image.MimeType)
	w.Header().Set("Content-Disposition", header)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, download.Image.OriginalName, download.Image.CreatedAt, download.File)
}

func (h *handler) deleteImage(w http.ResponseWriter, r *http.Request) {
	session, images, ok := h.requireImageSession(w, r)
	if !ok {
		return
	}
	imageID, ok := projectIDFromRequest(w, r, "id")
	if !ok {
		return
	}
	if err := images.DeleteImage(r.Context(), session.User.ID, imageID); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
