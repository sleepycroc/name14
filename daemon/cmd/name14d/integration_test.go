package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/blobs"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	check(t, err)
	check(t, os.WriteFile(path, data, 0600))
}

type fields map[string]any

func dockSettings(t *testing.T, home string) string {
	return dockSettingsIn(t, home, t.TempDir())
}

func dockSettingsIn(t *testing.T, home, dock string) string {
	t.Setenv("DORI_DOCK_HOME", dock)
	t.Setenv("NAME14_HOME", home)
	config := filepath.Join(dock, "config.json")
	writeJSON(t, config, fields{"stateDir": filepath.Join(dock, "state")})
	writeJSON(t, filepath.Join(dock, "settings.json"), fields{
		"profiles":          []fields{{"id": "t", "name": "Test", "workingDirectory": dock, "configPath": config, "runtime": "hc", "delivery": fields{"type": "inboundFile"}}},
		"selectedProfileId": "t", "hotkey": fields{"keyCode": 49, "modifiers": 2048}, "speechLocale": "ko-KR",
	})
	adapter := filepath.Join(home, "adapter")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", adapter, "./cmd/name14-adapter-dori-dock")
	cmd.Dir = "../../../adapters/dori-dock"
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build adapter: %v %s", err, out)
	}
	dir := filepath.Join(home, "adapters")
	check(t, os.Mkdir(dir, 0700))
	writeJSON(t, filepath.Join(dir, "dori-dock.json"), fields{"id": "dori-dock", "contract": "chat@1", "command": []string{adapter}, "env": fields{"DORI_DOCK_HOME": dock}})
	return dock
}

type alert struct {
	Name14 struct{ Pairing, Sealed string }
	APS    struct{ Alert struct{ Title, Body string } }
}

type pushContent struct {
	Title, App, Space, Thread string
	Seq                       int64
}

// open decrypts the push with the key that phone() pairs with.
func (a alert) open(t *testing.T) (c pushContent) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(a.Name14.Sealed)
	check(t, err)
	block, err := aes.NewCipher(make([]byte, 32))
	check(t, err)
	aead, err := cipher.NewGCM(block)
	check(t, err)
	plaintext, err := aead.Open(nil, raw[:12], raw[12:], []byte(a.Name14.Pairing))
	check(t, err)
	check(t, json.Unmarshal(plaintext, &c))
	return c
}

func fakePush(t *testing.T, home string) (<-chan alert, *atomic.Int32) {
	alerts := make(chan alert, 4)
	count := new(atomic.Int32)
	fake := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		var a alert
		if r.URL.Path != "/3/device/synthetic" || json.NewDecoder(r.Body).Decode(&a) != nil {
			t.Error("invalid push")
			w.WriteHeader(400)
			return
		}
		select {
		case alerts <- a:
		default:
			t.Error("unexpected extra push")
		}
	}))
	t.Cleanup(fake.Close)
	cert := filepath.Join(home, "ca.pem")
	check(t, os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fake.Certificate().Raw}), 0600))
	t.Setenv("NAME14_DEV_PUSH_CA", cert)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(home, "key.p8"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600))
	writeJSON(t, filepath.Join(home, "push.json"), fields{"apns": fields{"keyPath": "key.p8", "keyId": "test", "teamId": "test", "topic": "test", "environment": "sandbox", "baseURL": fake.URL}})
	return alerts, count
}

func awaitProfile(t *testing.T, ctx context.Context, db *registry.Registry) {
	t.Helper()
	// Wait for the real watch's initial snapshot, not an arbitrary startup delay.
	for {
		// Before the read, so a snapshot committed in between still wakes this.
		changed := db.Changes()
		var ready bool
		check(t, db.DB().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM chat_baselines WHERE app='dori-dock' AND space='t')").Scan(&ready))
		if ready {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("no ready snapshot")
		}
	}
}

func TestRealDoriDock(t *testing.T) {
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	home := t.TempDir()
	dock := dockSettings(t, home)
	pushes, count := fakePush(t, home)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	c := clock.Real{}
	db, err := registry.Open(ctx, home, c)
	check(t, err)
	defer db.DB().Close()
	s := server.New(pairing.Service{Registry: db, Clock: c}, auth.New(db, auth.Config{Clock: c}), true)
	token := phone(t, s)
	h, err := (bridge{home: home, dev: true}).mount(ctx, s)
	check(t, err)
	defer h.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	socket, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/events?since=1", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {token}}})
	check(t, err)
	defer socket.CloseNow()
	request := func(route, body string) []byte {
		t.Helper()
		method, path, _ := strings.Cut(route, " ")
		r, err := http.NewRequestWithContext(ctx, method, srv.URL+"/v1/"+path, strings.NewReader(body))
		check(t, err)
		r.Header.Set("Authorization", token)
		r.Header.Set("Content-Type", "application/json")
		if method == "PUT" {
			r.Header.Set("X-Name14-Filename", "note.txt")
			r.Header.Set("Content-Type", "text/plain")
		}
		resp, err := srv.Client().Do(r)
		check(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		check(t, err)
		if resp.StatusCode != 200 && resp.StatusCode != 204 {
			t.Fatalf("%s: %d %s", route, resp.StatusCode, data)
		}
		return data
	}
	request("POST push-token", `{"provider":"apns","token":"synthetic"}`)
	var b blobs.Blob
	check(t, json.Unmarshal(request("PUT blobs", "hello attachment"), &b))
	awaitProfile(t, ctx, db)
	const route = "POST apps/dori-dock/call"
	send := fmt.Sprintf(`{"method":"threads.send","params":{"space":"t","text":"check","source":"text","attachments":["%s"],"idempotencyKey":"7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34"}}`, b.SHA256)
	var sent struct{ ThreadID, MessageID string }
	check(t, json.Unmarshal(request(route, send), &sent))
	cli := func(args ...string) []byte {
		t.Helper()
		out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("CLI: %v %s", err, out)
		}
		return out
	}
	var history struct {
		Messages []struct {
			ID       string
			Segments []struct {
				Type, Path string
				Exists     bool
			}
		}
	}
	check(t, json.Unmarshal(cli("api", "messages", "--dori", "t", "--thread", sent.ThreadID), &history))
	if len(history.Messages) != 1 || history.Messages[0].ID != sent.MessageID {
		t.Fatal(history)
	}
	segments := history.Messages[0].Segments
	file := segments[len(segments)-1]
	if file.Type != "file" || !file.Exists {
		t.Fatal(file)
	}
	data, err := os.ReadFile(file.Path)
	check(t, err)
	if string(data) != "hello attachment" {
		t.Fatal("wrong CLI attachment")
	}
	attachments := filepath.Join(dock, "t", "attachments")
	for _, move := range []bool{false, true} {
		if move {
			check(t, os.Rename(attachments, attachments+".moved"))
		}
		raw := request(route, fmt.Sprintf(`{"method":"threads.get","params":{"space":"t","thread":%q}}`, sent.ThreadID))
		var got struct {
			Messages []struct {
				Segments []struct {
					Type string
					Blob blobs.Blob
				}
			}
		}
		check(t, json.Unmarshal(raw, &got))
		parts := got.Messages[0].Segments
		last := parts[len(parts)-1]
		if last.Type != "file" || last.Blob != b || strings.Contains(string(raw), dock) {
			t.Fatalf("moved=%v: %s", move, raw)
		}
	}
	cli("done", "--dori", "t", "--thread", sent.ThreadID, "--text", "finished")
	var done registry.Event
	for done.Type != "thread.done" {
		check(t, wsjson.Read(ctx, socket, &done))
	}
	var payload struct {
		Thread struct{ ID, DisplayTitle string }
	}
	check(t, json.Unmarshal(done.Payload, &payload))
	if *done.App != "dori-dock" || *done.Space != "t" || payload.Thread.ID != sent.ThreadID {
		t.Fatal(done)
	}
	select {
	case a := <-pushes:
		if want := (pushContent{payload.Thread.DisplayTitle, "dori-dock", "t", sent.ThreadID, done.Seq}); a.open(t) != want {
			t.Fatal(a.open(t))
		}
		if a.APS.Alert.Title != "Dori 작업 완료" || a.APS.Alert.Body != "" {
			t.Fatal(a)
		}
	case <-ctx.Done():
		t.Fatal("missing completion push")
	}
	h.Close()
	if count.Load() != 1 {
		t.Fatalf("got %d pushes", count.Load())
	}
}
