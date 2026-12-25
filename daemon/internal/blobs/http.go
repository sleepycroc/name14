package blobs

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"time"
)

// Handler serves PUT /v1/blobs and GET /v1/blobs/{sha256}.
// authDevice returns the calling device's ID, or false to reject the request.
func (s *Store) Handler(authDevice func(*http.Request) (string, bool)) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /v1/blobs", s.upload)
	mux.HandleFunc("GET /v1/blobs/{sha256}", s.download)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := authDevice(r); !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Store) upload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > MaxSize {
		writeFailure(w, r, ErrTooLarge)
		return
	}
	name, err := url.PathUnescape(r.Header.Get("X-Name14-Filename"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	blob, err := s.Put(r.Body, name, r.Header.Get("Content-Type"))
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, blob)
}

func (s *Store) download(w http.ResponseWriter, r *http.Request) {
	blob, file, err := s.Get(r.PathValue("sha256"))
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	defer file.Close()

	header := w.Header()
	header.Set("Content-Type", blob.MIME)
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": blob.Name}))
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("ETag", `"`+blob.SHA256+`"`)
	http.ServeContent(&rangeErrorWriter{ResponseWriter: w}, r, "", time.Time{}, file)
}

// rangeErrorWriter replaces the plain-text body http.ServeContent sends for a bad Range
// with the contract's error body. It keeps the Content-Range that reports the size.
type rangeErrorWriter struct {
	http.ResponseWriter
	rejected bool
}

func (w *rangeErrorWriter) WriteHeader(status int) {
	if status != http.StatusRequestedRangeNotSatisfiable {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.rejected = true
	w.Header().Del("Content-Disposition")
	writeError(w.ResponseWriter, status, "bad_request")
}

func (w *rangeErrorWriter) Write(p []byte) (int, error) {
	if w.rejected {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

func writeFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "bad_request")
	case errors.Is(err, ErrInvalidName), errors.Is(err, io.ErrUnexpectedEOF):
		writeError(w, http.StatusBadRequest, "bad_request")
	default:
		slog.ErrorContext(r.Context(), "blob request failed", slog.String("method", r.Method), slog.Any("err", err))
		// The contract has no code for a daemon fault; app_error is its only server-side one.
		writeError(w, http.StatusInternalServerError, "app_error")
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Warn("write blob response", slog.Any("err", err))
	}
}
