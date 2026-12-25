package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	chatRoute = "apps/dori-dock/call"
	sharingID = "27908ff6-dfc9-4cff-aa0c-8bbf2139c937"
)

type sharingFixture struct {
	pairedHistory
	bin, home, dock, path, digest string
}

func newSharingFixture(t *testing.T, name string) sharingFixture {
	t.Helper()
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	home := t.TempDir()
	dock := dockSettings(t, home)
	path := filepath.Join(t.TempDir(), name)
	check(t, os.MkdirAll(filepath.Dir(path), 0700))
	data := []byte("synthetic private fixture: " + name)
	check(t, os.WriteFile(path, data, 0600))
	return sharingFixture{mountHistory(t, ctx, home), bin, home, dock, path, fmt.Sprintf("%x", sha256.Sum256(data))}
}

func (f sharingFixture) send(t *testing.T, text string) {
	t.Helper()
	data, err := json.Marshal(fields{"method": "threads.send", "params": fields{
		"space": "t", "source": "text", "text": text, "attachments": []string{}, "idempotencyKey": sharingID,
	}})
	check(t, err)
	w := f.request("POST", chatRoute, string(data))
	var receipt struct{ ThreadID string }
	check(t, json.Unmarshal(w.Body.Bytes(), &receipt))
	if w.Code != http.StatusOK || receipt.ThreadID != sharingID {
		t.Fatalf("send: %d %s", w.Code, w.Body)
	}
}

func (f sharingFixture) get(limit int) *httptest.ResponseRecorder {
	return f.request("POST", chatRoute, fmt.Sprintf(`{"method":"threads.get","params":{"space":"t","thread":"%s","limit":%d}}`, sharingID, limit))
}

func (f sharingFixture) checkHistory(t *testing.T, w *httptest.ResponseRecorder, role string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	var result struct {
		Messages []struct {
			Role     string
			Segments []struct {
				Type, Text, Name string
				Blob             json.RawMessage
			}
			Evidence []json.RawMessage
		}
	}
	check(t, json.Unmarshal(w.Body.Bytes(), &result))
	found := false
	for _, msg := range result.Messages {
		if len(msg.Evidence) != 0 {
			t.Errorf("unexpected evidence in %s message", msg.Role)
		}
		for _, s := range msg.Segments {
			if (s.Type != "text" && s.Type != "missing_file") || s.Blob != nil {
				t.Errorf("unexpected %s segment in %s message", s.Type, msg.Role)
			}
			if msg.Role == role && strings.Contains(s.Text+s.Name, filepath.Base(f.path)) {
				found = true
			}
		}
	}
	if !found || strings.Contains(w.Body.String(), f.path) {
		t.Errorf("expected a redacted %s mention: %s", role, w.Body)
	}
}

func (f sharingFixture) checkPrivate(t *testing.T) {
	t.Helper()
	w := f.request("GET", "blobs/"+f.digest, "")
	if w.Code != http.StatusNotFound || strings.TrimSpace(w.Body.String()) != `{"error":"not_found"}` {
		t.Errorf("target GET returned %d, want 404 not_found", w.Code)
	}
	count := 0
	check(t, filepath.WalkDir(filepath.Join(f.home, "blobs"), func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	}))
	if count != 0 {
		t.Errorf("fresh blob store contains %d files", count)
	}
	t.Logf("target %s: GET %d, blob files=%d", filepath.Base(f.path), w.Code, count)
}

func TestRealDoriDockOwnerTextStaysPrivate(t *testing.T) {
	for _, name := range []string{"etc/hosts", ".ssh/id_ed25519"} {
		t.Run(name, func(t *testing.T) {
			f := newSharingFixture(t, name)
			f.send(t, f.path)
			f.checkHistory(t, f.get(10), "owner")
			f.checkPrivate(t)
		})
	}
}

func TestRealDoriDockQuotedOwnerPathStaysPrivate(t *testing.T) {
	f := newSharingFixture(t, "owner-only.txt")
	f.send(t, f.path)
	out, err := exec.CommandContext(f.ctx, f.bin, "reply", "--dori", "t", "--thread", sharingID, "--text", `You mentioned "`+f.path+`"`).CombinedOutput()
	if err != nil {
		t.Fatalf("reply: %v %s", err, out)
	}
	f.checkHistory(t, f.get(1), "dori")
	f.checkHistory(t, f.get(10), "dori")
	f.checkPrivate(t)
}

func TestRealDoriDockOwnerTextDuringWatchRefresh(t *testing.T) {
	f := newSharingFixture(t, "private notes.txt")
	db := f.s.Registry
	awaitProfile(t, f.ctx, db)
	_, cursor, err := db.Bounds(f.ctx)
	check(t, err)
	wake := db.Changes()
	f.send(t, f.path)
	var reads [8]*httptest.ResponseRecorder
	var group sync.WaitGroup
	for i := range reads {
		group.Go(func() { reads[i] = f.get(10) })
	}
	group.Wait()
	for _, w := range reads {
		f.checkHistory(t, w, "owner")
	}
	select {
	case <-wake:
	case <-f.ctx.Done():
		t.Fatal("watch never published a change")
	}
	events, err := db.Since(f.ctx, cursor)
	check(t, err)
	if len(events) == 0 || events[0].Type != "thread.changed" || !strings.Contains(string(events[0].Payload), sharingID) {
		t.Fatalf("unexpected watch events: %v", events)
	}
	f.checkHistory(t, f.get(10), "owner")
	f.checkPrivate(t)
	t.Logf("%d concurrent reads and one after thread.changed seq=%d", len(reads), events[0].Seq)
}
