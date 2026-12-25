package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	redacted     = "<redacted>"
	maxBodyBytes = 1 << 20
)

// entry is one line of the record file.
type entry struct {
	Provider string            `json:"provider"`
	Protocol string            `json:"protocol"`
	Path     string            `json:"path"`
	Headers  map[string]string `json:"headers"`
	Body     any               `json:"body"`
	Status   int               `json:"status"`
}

type fakePush struct {
	mu     sync.Mutex
	record io.Writer
}

func newHandler(record io.Writer, apnsStatus, fcmStatus int) http.Handler {
	fake := &fakePush{record: record}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /3/device/{token}", fake.answer("apns", apnsStatus, jsonBody, apnsResponse(apnsStatus)))
	mux.HandleFunc("POST /token", fake.answer("fcm", http.StatusOK, tokenRequestBody, map[string]any{
		"access_token": "fakepush-access-token", "expires_in": 3599, "token_type": "Bearer",
	}))
	mux.HandleFunc("POST /v1/projects/{project}/messages:send",
		fake.answer("fcm", fcmStatus, jsonBody, fcmResponse(fcmStatus)))
	return mux
}

func (f *fakePush) answer(
	provider string, status int, parse func([]byte) (any, error), response any,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body, err := parse(raw)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := f.append(entry{
			Provider: provider, Protocol: r.Proto, Path: r.URL.Path,
			Headers: safeHeaders(r.Header), Body: body, Status: status,
		}); err != nil {
			fmt.Fprintln(os.Stderr, "name14-fakepush: record request:", err)
			http.Error(w, "record request failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		// A write error means the client went away; the request is already recorded.
		_ = json.NewEncoder(w).Encode(response)
	}
}

func (f *fakePush) append(e entry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	encoder := json.NewEncoder(f.record)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(e)
}

func jsonBody(raw []byte) (any, error) {
	var body json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("body is not JSON: %w", err)
	}
	return body, nil
}

// tokenRequestBody records the form fields but not the assertion, which is a credential.
func tokenRequestBody(raw []byte) (any, error) {
	form, err := url.ParseQuery(string(raw))
	if err != nil {
		return nil, fmt.Errorf("body is not a form: %w", err)
	}
	fields := map[string]string{}
	for name := range form {
		fields[name] = form.Get(name)
	}
	if _, ok := fields["assertion"]; ok {
		fields["assertion"] = redacted
	}
	return fields, nil
}

func safeHeaders(header http.Header) map[string]string {
	headers := map[string]string{}
	for name, values := range header {
		headers[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	if _, ok := headers["authorization"]; ok {
		headers["authorization"] = redacted
	}
	return headers
}

func apnsResponse(status int) any {
	switch status {
	case http.StatusOK:
		return struct{}{}
	case http.StatusGone:
		return map[string]any{"reason": "Unregistered", "timestamp": time.Now().UnixMilli()}
	case http.StatusBadRequest:
		return map[string]any{"reason": "BadDeviceToken"}
	default:
		return map[string]any{"reason": "FakepushForcedStatus"}
	}
}

func fcmResponse(status int) any {
	switch status {
	case http.StatusOK:
		return map[string]any{"name": "projects/fakepush/messages/1"}
	case http.StatusNotFound:
		return map[string]any{"error": map[string]any{
			"code": status, "status": "NOT_FOUND",
			"details": []any{map[string]any{
				"@type":     "type.googleapis.com/google.firebase.fcm.v1.FcmError",
				"errorCode": "UNREGISTERED",
			}},
		}}
	default:
		return map[string]any{"error": map[string]any{"code": status, "status": "FAKEPUSH_FORCED_STATUS"}}
	}
}
