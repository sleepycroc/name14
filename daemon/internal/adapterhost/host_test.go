package adapterhost

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/push"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	t      *testing.T
	h      *Host
	cfg    Config
	alerts chan push.Notification
	seq    int64
}

func setup(t *testing.T) *fixture {
	home := t.TempDir()
	db, err := registry.Open(t.Context(), home, clock.Real{})
	check(t, err)
	t.Cleanup(func() { check(t, db.DB().Close()) })
	store, err := blobs.Open(db.DB(), filepath.Join(home, "blobs"))
	check(t, err)
	exe, err := os.Executable()
	check(t, err)
	dir := filepath.Join(home, "adapters")
	check(t, os.Mkdir(dir, 0700))
	data, err := json.Marshal(Manifest{App: App{"dori-dock", "chat@1"}, Command: []string{exe}, Env: map[string]string{"NAME14_TEST_ADAPTER_DIR": home, "DORI_DOCK_HOME": home, "DORI_DOCK_BIN": exe, "GORACE": "atexit_sleep_ms=0"}})
	check(t, err)
	check(t, os.WriteFile(filepath.Join(dir, "test.json"), data, 0600))
	alerts := make(chan push.Notification, 8)
	cfg := Config{Home: home, Store: store, Registry: db, Notify: func(_ context.Context, n push.Notification) error { alerts <- n; return nil }}
	f := &fixture{t: t, cfg: cfg, alerts: alerts}
	f.setFinish("2026-01-01T00:00:00Z")
	f.h, err = Start(t.Context(), cfg)
	check(t, err)
	t.Cleanup(f.h.Close)
	f.changed()
	return f
}

func (f *fixture) setFinish(value string) {
	check(f.t, os.WriteFile(filepath.Join(f.cfg.Home, "finish"), []byte(value), 0600))
}
func (f *fixture) changed() {
	ctx, cancel := context.WithTimeout(f.t.Context(), 8*time.Second)
	defer cancel()
	for {
		wake := f.cfg.Registry.Changes()
		events, err := f.cfg.Registry.Since(ctx, f.seq)
		check(f.t, err)
		for _, e := range events {
			f.seq = e.Seq
			if e.Type == "thread.changed" {
				return
			}
		}
		select {
		case <-wake:
		case <-ctx.Done():
			f.t.Fatal("no changed event after ready")
		}
	}
}
func (f *fixture) call(ctx context.Context, body string, status int) string {
	f.t.Helper()
	req := httptest.NewRequestWithContext(ctx, "POST", "/v1/apps/dori-dock/call", strings.NewReader(body))
	req.SetPathValue("app", "dori-dock")
	w := httptest.NewRecorder()
	f.h.handle(w, req)
	if w.Code != status {
		f.t.Fatalf("%s: got %d %s, want %d", body, w.Code, w.Body, status)
	}
	return w.Body.String()
}
func (f *fixture) mark(thread string, status int) string {
	ctx, cancel := context.WithTimeout(f.t.Context(), 3*time.Second)
	defer cancel()
	return f.call(ctx, `{"method":"threads.markSeen","params":{"space":"t","thread":"`+thread+`"}}`, status)
}

func TestRoutingAndFailures(t *testing.T) {
	f := setup(t)
	if got := f.mark("private", 404); got != `{"error":"not_found"}` {
		t.Fatal(got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if got := f.call(ctx, `{"method":"threads.markSeen","params":{"space":"t","thread":"timeout"}}`, 502); got != `{"error":"app_error"}` || ctx.Err() == nil {
		t.Fatal(got)
	}
	if got := f.mark("crash", 502); got != `{"error":"app_error"}` {
		t.Fatal(got)
	}
	f.call(t.Context(), `{"method":"spaces.list","params":{}}`, 502)
	f.changed()
	if got := f.call(t.Context(), `{"method":"spaces.list","params":{}}`, 200); got != `{"spaces":[]}` {
		t.Fatal(got)
	}
}

func TestConcurrentImportWhileGetPending(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(f.cfg.Home, "t", "attachments", "copy")
	check(t, os.MkdirAll(dir, 0700))
	path := filepath.Join(dir, "가.txt")
	check(t, os.WriteFile(path, []byte("content"), 0600))
	raw := f.call(t.Context(), `{"method":"threads.get","params":{"space":"t","thread":"imports"}}`, 200)
	var got struct{ Imports []blobsResult }
	check(t, json.Unmarshal([]byte(raw), &got))
	want := blobsResult{"가.txt", fmt.Sprintf("%x", sha256.Sum256([]byte("content")))}
	if len(got.Imports) != 2 || got.Imports[0] != want || got.Imports[1] != want {
		t.Fatal(raw)
	}
}

func TestGetPassesTheCursorBothWays(t *testing.T) {
	f := setup(t)
	const get = `{"method":"threads.get","params":{"space":"t","thread":"paged","before":"m7"}}`
	if got := f.call(t.Context(), get, 200); got != `{"before":"m7","hasMore":true,"messages":[]}` {
		t.Fatal(got)
	}
	f.call(t.Context(), strings.Replace(get, "m7", "", 1), 400)
}

func TestSendUsesReceiptAndRestoresMissingFileAfterText(t *testing.T) {
	f := setup(t)
	b, err := f.cfg.Store.Put(strings.NewReader("uploaded"), "file.txt", "text/plain")
	check(t, err)
	send := `{"method":"threads.send","params":{"space":"t","text":"hi","source":"text","idempotencyKey":"7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34","attachments":["` + b.SHA256 + `"]}}`
	f.call(t.Context(), strings.Replace(send, `"attachments"`, `"attachmentPaths":["/tmp/private"],"attachments"`, 1), 400)
	f.call(t.Context(), send, 200)
	raw := f.call(t.Context(), `{"method":"threads.get","params":{"space":"t","thread":"T"}}`, 200)
	var history struct {
		Messages []struct {
			Segments []struct {
				Type string
				Blob blobs.Blob
			}
		}
	}
	check(t, json.Unmarshal([]byte(raw), &history))
	parts := history.Messages[0].Segments
	if len(parts) != 2 || parts[0].Type != "text" || parts[1].Type != "file" || parts[1].Blob != b {
		t.Fatal(raw)
	}
}

func TestSentNamesBelongToTheMessage(t *testing.T) {
	f := setup(t)
	store := f.cfg.Store
	b, err := store.Put(strings.NewReader("uploaded"), "20.png", "image/png")
	check(t, err)
	check(t, store.MapMessageFile("dori-dock", "t", "T", "older", 0, b.SHA256, "20.png"))
	// A refresh can see the message, under its outbox name, before the send returns.
	check(t, store.MapMessageFile("dori-dock", "t", "T", "receipt", 0, b.SHA256, "0-file.txt"))
	send := func(names string, status int) {
		t.Helper()
		f.call(t.Context(), `{"method":"threads.send","params":{"space":"t","text":"hi","source":"text","idempotencyKey":"7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34","attachments":["`+b.SHA256+`"],"attachmentNames":`+names+`}}`, status)
	}
	for _, invalid := range []string{`[]`, `["a","b"]`, `[""]`, `["a/b"]`, `["a\\b"]`, `["a\u0000"]`} {
		send(invalid, 400)
	}

	send(`["file.txt"]`, 200) // The fake adapter requires this name in the outbox.

	for message, want := range map[string]string{"older": "20.png", "receipt": "file.txt"} {
		files, err := store.MessageFiles("dori-dock", "t", "T", message)
		check(t, err)
		if len(files) != 1 || files[0].Blob.Name != want {
			t.Errorf("%s: %+v, want %s", message, files, want)
		}
	}
}

func TestReadyAndLiveFinishShareDurableWatermark(t *testing.T) {
	f := setup(t)
	if len(f.alerts) != 0 {
		t.Fatal("baseline notified")
	}
	f.setFinish("2026-01-01T00:00:00.120Z")
	f.mark("finish", 200)
	f.changed()
	f.mark("crash", 502)
	f.changed()
	if len(f.alerts) != 1 {
		t.Fatalf("got %d alerts", len(f.alerts))
	}
	n := <-f.alerts
	if n.Title != strings.Repeat("끝", 120) || n.Thread != "T" || n.Seq != 2 {
		t.Fatal(n)
	}
	f.mark("crash", 502)
	f.setFinish("2026-01-02T00:00:00Z")
	f.changed()
	if len(f.alerts) != 1 || (<-f.alerts).Seq != 5 {
		t.Fatal("offline finish not reconciled exactly once")
	}
}

func TestChangedMapsUnopenedIncomingFile(t *testing.T) {
	f := setup(t)
	b, err := f.cfg.Store.Put(strings.NewReader("from Dori"), "report.txt", "text/plain")
	check(t, err)
	data, err := json.Marshal(b)
	check(t, err)
	path := filepath.Join(f.cfg.Home, "incoming")
	check(t, os.WriteFile(path+".tmp", []byte(`{"messages":[{"id":"reply","segments":[{"type":"file","blob":`+string(data)+`}]}]}`), 0600))
	check(t, os.Rename(path+".tmp", path))
	// The next change cannot be published until the preceding refresh finishes.
	for range 2 {
		f.mark("finish", 200)
		f.changed()
	}
	check(t, os.Remove(path))
	files, err := f.cfg.Store.MessageFiles("dori-dock", "t", "T", "reply")
	check(t, err)
	if len(files) != 1 || files[0].Blob != b {
		t.Fatal(files)
	}
}

func TestEventWindowIncludesDeviceChanges(t *testing.T) {
	f := setup(t)
	db := f.cfg.Registry
	_, err := db.DB().Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<9999)
	INSERT INTO events(created_at,type,payload) SELECT 0,'devices.changed','{}' FROM n`)
	check(t, err)
	_, err = db.Publish(t.Context(), registry.Control("devices.changed", 0))
	check(t, err)
	first, last, err := db.Bounds(t.Context())
	check(t, err)
	if first != 2 || last != 10001 {
		t.Fatalf("window %d..%d", first, last)
	}
}
