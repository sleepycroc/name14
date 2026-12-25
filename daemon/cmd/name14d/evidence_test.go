package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/blobs"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

type pairedHistory struct {
	ctx   context.Context
	s     *server.Server
	token string
}

func mountHistory(t *testing.T, ctx context.Context, home string) pairedHistory {
	t.Helper()
	c := clock.Real{}
	db, err := registry.Open(ctx, home, c)
	check(t, err)
	t.Cleanup(func() { check(t, db.DB().Close()) })
	s := server.New(pairing.Service{Registry: db, Clock: c}, auth.New(db, auth.Config{Clock: c}), false)
	token := phone(t, s)
	host, err := (bridge{home: home}).mount(ctx, s)
	check(t, err)
	t.Cleanup(host.Close)
	return pairedHistory{ctx, s, token}
}

func (p pairedHistory) request(method, route, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(p.ctx, method, "/v1/"+route, strings.NewReader(body))
	req.Header.Set("Authorization", p.token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.s.ServeHTTP(w, req)
	return w
}

func startHistory(t *testing.T, ctx context.Context, home string) func(string, string, string) string {
	t.Helper()
	p := mountHistory(t, ctx, home)
	return func(method, route, body string) string {
		t.Helper()
		w := p.request(method, route, body)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", route, w.Code, w.Body)
		}
		return w.Body.String()
	}
}

func TestRealDoriDockEvidenceAfterMoveAndRestart(t *testing.T) {
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	home := t.TempDir()
	dock := dockSettings(t, home)
	lanes := filepath.Join(dock, "state", "lanes")
	check(t, os.MkdirAll(lanes, 0700))
	path := filepath.Join(dock, "proof file.pdf")
	check(t, os.WriteFile(path, []byte("local evidence"), 0600))
	writeJSON(t, filepath.Join(lanes, "live.json"), fields{
		"key": "live", "title": "Proof", "thread": "dock:qa-evidence",
		"openedAt": "2026-12-25T00:00:00Z", "claim": fields{"evidence": path},
	})
	if out, err := exec.CommandContext(ctx, bin, "api", "threads", "--dori", "t").CombinedOutput(); err != nil {
		t.Fatalf("sync: %v %s", err, out)
	}
	var original struct {
		ID   string
		Blob blobs.Blob
	}
	for _, stage := range []string{"initial", "restart"} {
		t.Run(stage, func(t *testing.T) {
			request := startHistory(t, ctx, home)
			get := func() {
				raw := request("POST", "apps/dori-dock/call", `{"method":"threads.get","params":{"space":"t","thread":"qa-evidence"}}`)
				var result struct {
					Messages []struct {
						ID       string
						Evidence []struct {
							Type string
							Blob blobs.Blob
						}
					}
				}
				check(t, json.Unmarshal([]byte(raw), &result))
				if len(result.Messages) != 1 || len(result.Messages[0].Evidence) != 1 || strings.Contains(raw, dock) {
					t.Fatal(raw)
				}
				msg := result.Messages[0]
				part := msg.Evidence[0]
				if part.Type != "file" || part.Blob.Name != "proof file.pdf" {
					t.Fatalf("lost file: %s", raw)
				}
				if original.ID == "" {
					original.ID, original.Blob = msg.ID, part.Blob
				}
				if msg.ID != original.ID || part.Blob != original.Blob {
					t.Fatalf("changed identity: %s", raw)
				}
				if data := request("GET", "blobs/"+part.Blob.SHA256, ""); data != "local evidence" {
					t.Fatal("wrong download")
				}
			}
			get()
			if stage == "initial" {
				check(t, os.Rename(path, path+".moved"))
				get()
			}
		})
	}
}
