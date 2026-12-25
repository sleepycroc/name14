package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

type Server struct {
	pairing.Service
	Auth *auth.Manager
	mux  *http.ServeMux
}
type subject struct{}

func DeviceID(ctx context.Context) registry.DeviceID {
	id, _ := ctx.Value(subject{}).(registry.DeviceID)
	return id
}

const devPushRoute = "POST /v1/dev/push-token"

func New(service pairing.Service, m *auth.Manager, dev bool) *Server {
	s := &Server{service, m, http.NewServeMux()}
	s.mux.HandleFunc("GET /v1/devices", s.list)
	s.mux.HandleFunc("DELETE /v1/devices/{id}", s.revoke)
	s.mux.HandleFunc("POST /v1/push-token", s.push)
	if dev {
		s.mux.HandleFunc(devPushRoute, s.push)
	}
	s.mux.HandleFunc("GET /v1/events", s.events)
	return s
}

// Mount before serving. Authentication runs outside the mux, including for unknown paths.
func (s *Server) Mount(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	return json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 16384), out, json.RejectUnknownMembers(true)) == nil
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.MarshalWrite(w, v); err != nil {
		slog.Warn("response.write", "error", err)
	}
}

func failure(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	reply(w, map[string]string{"error": code})
}

func deny(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, registry.ErrRevoked):
		failure(w, 401, "revoked")
	case errors.Is(err, registry.ErrExpired):
		failure(w, 401, "expired")
	default:
		failure(w, 401, "unauthorized")
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method + " " + r.URL.Path {
	case devPushRoute:
		if _, pattern := s.mux.Handler(r); pattern != devPushRoute {
			failure(w, 404, "not_found")
			return
		}
	case "POST /v1/pair":
		var p pairing.Request
		if !decode(w, r, &p) {
			deny(w, nil)
			return
		}
		d, err := s.Pair(ctx, p)
		if err != nil {
			deny(w, nil)
			return
		}
		reply(w, d)
		return
	case "POST /v1/session":
		var p auth.Request
		if !decode(w, r, &p) {
			deny(w, nil)
			return
		}
		session, err := s.Auth.Issue(ctx, p)
		if err != nil {
			deny(w, err)
			return
		}
		reply(w, session)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		deny(w, nil)
		return
	}
	id, err := s.Auth.Authenticate(ctx, token)
	if err != nil {
		deny(w, err)
		return
	}
	r = r.WithContext(context.WithValue(ctx, subject{}, id))
	if _, pattern := s.mux.Handler(r); pattern != "" {
		s.mux.ServeHTTP(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/apps":
		reply(w, []string{})
	case "GET /v1/push-config":
		reply(w, struct{}{})
	default:
		failure(w, 404, "not_found")
	}
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ds, err := s.Auth.Devices(ctx, DeviceID(ctx))
	if err != nil {
		slog.Error("devices.list", "error", err)
		failure(w, 502, "app_error")
		return
	}
	reply(w, ds)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller := DeviceID(ctx)
	id := registry.DeviceID(r.PathValue("id"))
	if id == "self" {
		id = caller
	}
	if err := s.Auth.Revoke(ctx, id, "device:"+string(caller)); err != nil {
		failure(w, 404, "not_found")
		return
	}
	w.WriteHeader(204)
}

func (s *Server) push(w http.ResponseWriter, r *http.Request) {
	var p registry.PushToken
	if !decode(w, r, &p) || p.Token == "" || (p.Provider != "apns" && p.Provider != "fcm") {
		failure(w, 400, "bad_request")
		return
	}
	ctx := r.Context()
	if err := s.Registry.SavePush(ctx, DeviceID(ctx), p); err != nil {
		deny(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) RunSweep(ctx context.Context) error {
	tick := s.Clock.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if err := s.Auth.Sweep(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
