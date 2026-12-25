package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/adapterhost"
	"github.com/sleepycroc/name14/daemon/internal/blobs"
	"github.com/sleepycroc/name14/daemon/internal/push"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

type bridge struct {
	home, dir string
	dev       bool
}

func (b bridge) mount(ctx context.Context, s *server.Server) (*adapterhost.Host, error) {
	store, err := blobs.Open(s.Registry.DB(), filepath.Join(b.home, "blobs"))
	if err != nil {
		return nil, err
	}
	cfg, err := push.LoadConfig(filepath.Join(b.home, "push.json"))
	if err != nil {
		return nil, err
	}
	client, err := pushClient(b.dev)
	if err != nil {
		return nil, err
	}
	dispatcher := push.NewDispatcher(cfg, tokens{s}, client, slog.Default())
	h, err := adapterhost.Start(ctx, adapterhost.Config{Home: b.home, Dir: b.dir, Store: store, Registry: s.Registry, Notify: dispatcher.Notify})
	if err != nil {
		return nil, err
	}
	h.Mount(s)
	handler := store.Handler(func(r *http.Request) (string, bool) {
		id := server.DeviceID(r.Context())
		return string(id), id != ""
	})
	s.Mount("PUT /v1/blobs", handler)
	s.Mount("GET /v1/blobs/{sha256}", handler)
	s.Mount("GET /v1/push-config", push.ConfigHandler(cfg))
	return h, nil
}

func pushClient(dev bool) (*http.Client, error) {
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if path := os.Getenv("NAME14_DEV_PUSH_CA"); dev && path != "" {
		pem, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, err
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid NAME14_DEV_PUSH_CA certificate")
		}
		client.Transport = &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: roots}, IdleConnTimeout: 90 * time.Second}
	}
	return client, nil
}

type tokens struct{ s *server.Server }

func (t tokens) Tokens(ctx context.Context) ([]push.DeviceToken, error) {
	// Apply the same idle-retention clock and revocation policy as HTTP requests.
	devices, err := t.s.Auth.Devices(ctx, "")
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool, len(devices))
	for _, d := range devices {
		active[string(d.ID)] = true
	}
	rows, err := t.s.Registry.DB().QueryContext(ctx, "SELECT t.device_id,t.provider,t.token,d.pairing,d.push_key FROM push_tokens t JOIN devices d ON d.id=t.device_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []push.DeviceToken
	for rows.Next() {
		var token push.DeviceToken
		if err := rows.Scan(&token.DeviceID, &token.Provider, &token.Token, &token.Pairing, &token.Key); err != nil {
			return nil, err
		}
		if active[token.DeviceID] {
			out = append(out, token)
		}
	}
	return out, rows.Err()
}

func (t tokens) Remove(ctx context.Context, id string, provider push.Provider, token string) error {
	_, err := t.s.Registry.DB().ExecContext(ctx, "DELETE FROM push_tokens WHERE device_id=? AND provider=? AND token=?", id, provider, token)
	return err
}
