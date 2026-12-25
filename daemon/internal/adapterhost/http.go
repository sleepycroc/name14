package adapterhost

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

func (h *Host) Mount(s *server.Server) {
	s.Mount("GET /v1/apps", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, h.list)
	}))
	s.Mount("POST /v1/apps/{app}/call", http.HandlerFunc(h.handle))
}

type request struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

var errInvalid = errors.New("invalid chat request")

func (h *Host) handle(w http.ResponseWriter, r *http.Request) {
	a := h.apps[r.PathValue("app")]
	if a == nil {
		failure(w, http.StatusNotFound, "not_found")
		return
	}
	var req request
	if err := jsonv2.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<20), &req, jsonv2.RejectUnknownMembers(true)); err != nil || len(req.Params) == 0 || req.Params[0] != '{' {
		failure(w, http.StatusBadRequest, "bad_request")
		return
	}
	result, err := a.route(r.Context(), req)
	if err == nil {
		respond(w, http.StatusOK, result)
		return
	}
	var remote *rpcError
	if !errors.Is(err, errInvalid) {
		slog.WarnContext(r.Context(), "adapter.call", "app", a.ID, "method", req.Method, "error", err)
	}
	var code string
	if errors.As(err, &remote) {
		code = remote.Code
	}
	switch {
	case errors.Is(err, errInvalid) || code == "bad_request":
		failure(w, http.StatusBadRequest, "bad_request")
	case errors.Is(err, blobs.ErrNotFound) || code == "not_found":
		failure(w, http.StatusNotFound, "not_found")
	default:
		failure(w, http.StatusBadGateway, "app_error")
	}
}

type threadRef struct {
	Space  string `json:"space"`
	Thread string `json:"thread"`
}
type getParams struct {
	threadRef
	Limit *int `json:"limit,omitempty"`
	// Before asks for the messages just before this one instead of the latest ones.
	Before *string `json:"before,omitempty"`
}
type listParams struct {
	Space  string `json:"space"`
	Query  string `json:"query,omitempty"`
	Status string `json:"status,omitempty"`
}

func (a *adapter) route(ctx context.Context, req request) (json.RawMessage, error) {
	parse := func(dst any) bool { return jsonv2.Unmarshal(req.Params, dst, jsonv2.RejectUnknownMembers(true)) == nil }
	switch req.Method {
	case "spaces.list":
		if parse(&struct{}{}) {
			return a.call(ctx, req.Method, struct{}{})
		}
	case "threads.list":
		var p listParams
		if parse(&p) && p.Space != "" {
			switch p.Status {
			case "", "working", "waiting", "done":
				return a.call(ctx, req.Method, p)
			}
		}
	case "threads.markSeen":
		var p threadRef
		if parse(&p) && p.Space != "" && p.Thread != "" {
			return a.call(ctx, req.Method, p)
		}
	case "threads.get":
		var p getParams
		if parse(&p) && p.Space != "" && p.Thread != "" && (p.Limit == nil || *p.Limit > 0) && (p.Before == nil || *p.Before != "") {
			return a.get(ctx, p)
		}
	case "threads.send":
		var p phoneSend
		if parse(&p) && p.valid() {
			p.Key = blobs.CanonicalID(p.Key)
			return a.send(ctx, p)
		}
	}
	return nil, errInvalid
}

func failure(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]string{"error": code})
}
func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := jsonv2.MarshalWrite(w, body); err != nil {
		slog.Warn("adapter.response", "error", err)
	}
}
