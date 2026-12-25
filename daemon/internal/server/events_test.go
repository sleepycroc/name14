package server_test

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func cleanupSocket(t *testing.T, c *websocket.Conn) {
	if err := c.CloseNow(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Error(err)
	}
}

func dial(ctx context.Context, base, token string) (*websocket.Conn, error) {
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/events?since=0", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	return c, err
}

func frame(ctx context.Context, t *testing.T, c *websocket.Conn) registry.Event {
	t.Helper()
	var e registry.Event
	check(t, wsjson.Read(ctx, c, &e))
	return e
}

func closed(ctx context.Context, t *testing.T, c *websocket.Conn) {
	t.Helper()
	if e := frame(ctx, t, c); e.Type != "revoked" {
		t.Fatal(e)
	}
	_, _, err := c.Read(ctx)
	if websocket.CloseStatus(err) != 4401 {
		t.Fatalf("close %v", err)
	}
}

func TestDeviceRevocationClosesOnlyItsSocketsAndDeletesPush(t *testing.T) {
	f := setup(t, true)
	a, b := f.pair(7), f.pair(0)
	h := httptest.NewServer(f)
	defer h.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := dial(ctx, h.URL, a.token)
	check(t, err)
	defer cleanupSocket(t, c)
	if e := frame(ctx, t, c); e.Type != "resync" || e.Seq != 2 {
		t.Fatal(e)
	}
	other, err := dial(ctx, h.URL, b.token)
	check(t, err)
	defer cleanupSocket(t, other)
	frame(ctx, t, other)
	p := registry.PushToken{Provider: "fcm", Token: "synthetic"}
	status(t, f.request("POST dev/push-token", a.token, p), 204)
	count := func() int {
		var n int
		check(t, f.Registry.DB().QueryRow("SELECT count(*) FROM push_tokens WHERE device_id=? AND token=?", a.id, p.Token).Scan(&n))
		return n
	}
	if count() != 1 {
		t.Fatal("missing push registration")
	}
	status(t, f.request("GET devices", a.token, nil), 200)
	status(t, f.request("DELETE devices/"+string(a.id), b.token, nil), 204)
	closed(ctx, t, c)
	denied(t, f.request("GET devices", a.token, nil), "revoked")
	denied(t, f.request("POST session", "", a.sign(f.c.Now(), fp)), "revoked")
	if count() != 0 {
		t.Fatal("push registration survived")
	}
	if e := frame(ctx, t, other); e.Type != "devices.changed" || e.Seq != 3 {
		t.Fatal(e)
	}
	status(t, f.request("GET devices", b.token, nil), 200)
	status(t, f.request("DELETE devices/self", b.token, nil), 204)
	closed(ctx, t, other)
}

// Hold the upgrade after middleware authorization but before socket registration.
type gate struct {
	http.ResponseWriter
	ready, release chan struct{}
}

func (g gate) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	close(g.ready)
	<-g.release
	return http.NewResponseController(g.ResponseWriter).Hijack()
}

func TestRevocationDuringUpgrade(t *testing.T) {
	f := setup(t, false)
	a := f.pair(0)
	ready, release := make(chan struct{}), make(chan struct{})
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.ServeHTTP(gate{w, ready, release}, r) }))
	defer h.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		defer close(release)
		select {
		case <-ready:
			done <- f.Auth.Revoke(ctx, a.id, "mac")
		case <-ctx.Done():
			done <- ctx.Err()
		}
	}()
	c, err := dial(ctx, h.URL, a.token)
	check(t, err)
	defer cleanupSocket(t, c)
	check(t, <-done)
	closed(ctx, t, c)
}

func TestEventsRequiresUpgradeJSON(t *testing.T) {
	f := setup(t, false)
	a := f.pair(0)
	w := f.request("GET events", a.token, nil)
	status(t, w, http.StatusUpgradeRequired)
	if w.Body.String() != `{"error":"bad_request"}` || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Upgrade") != "" {
		t.Fatalf("headers=%v body=%q", w.Header(), w.Body)
	}
}

func TestDevPushTokenRequiresDevModeAndAuthentication(t *testing.T) {
	p := registry.PushToken{Provider: "fcm", Token: "dev"}
	production := setup(t, false)
	a := production.pair(7)
	status(t, production.request("POST dev/push-token", "", p), 404)
	status(t, production.request("POST dev/push-token", a.token, p), 404)
	dev := setup(t, true)
	denied(t, dev.request("POST dev/push-token", "", p), "unauthorized")
}

func TestConnectedSocketRefreshesSeenAndReplays(t *testing.T) {
	f := setup(t, false)
	a := f.pair(7)
	h := httptest.NewServer(f)
	defer h.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := dial(ctx, h.URL, a.token)
	check(t, err)
	defer cleanupSocket(t, c)
	frame(ctx, t, c)
	f.c.Advance(10 * time.Minute)
	// The client reader handles the ping. Two event batches force a pass through the ticker select.
	for _, n := range []int64{2, 3} {
		_, err := f.Registry.Publish(ctx, registry.Control("devices.changed", 0))
		check(t, err)
		if e := frame(ctx, t, c); e.Seq != n || e.Type != "devices.changed" {
			t.Fatal(e)
		}
	}
	ds, err := f.Auth.Devices(ctx, "")
	check(t, err)
	if len(ds) != 1 || !ds[0].Seen.Equal(f.c.Now()) {
		t.Fatal(ds)
	}
}

func TestGoldenSignatureAndReplayAcrossRestart(t *testing.T) {
	f := setup(t, false)
	raw, err := os.ReadFile("../../../proto/fixtures/session-signature.json")
	check(t, err)
	var vector struct {
		auth.Request
		PublicKey ed25519.PublicKey
	}
	check(t, json.Unmarshal(raw, &vector))
	_, err = f.Registry.DB().Exec(`INSERT INTO devices(id,name,platform,public_key,created_at,last_seen_at,retention_kind,retention_seconds) VALUES(?,'fixture','ios',?,0,0,'forever',0)`, vector.ID, []byte(vector.PublicKey))
	check(t, err)
	status(t, f.request("POST session", "", vector.Request), 200)
	f.Auth = auth.New(f.Registry, auth.Config{Clock: f.c, Fingerprint: fp})
	denied(t, f.request("POST session", "", vector.Request), "unauthorized")
}
