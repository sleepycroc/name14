package server_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

const fp = "c0ffee00112233445566778899aabbccddeeff00112233445566778899aabbcc"

type fixture struct {
	*server.Server
	t *testing.T
	c *clock.Fake
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T, dev bool) fixture {
	t.Helper()
	c := clock.NewFake(time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC))
	r, err := registry.Open(t.Context(), t.TempDir(), c)
	check(t, err)
	t.Cleanup(func() { check(t, r.DB().Close()) })
	s := server.New(pairing.Service{Host: pairing.Host{Name: "Mac", Port: 7414, Fingerprint: fp}, Clock: c, Registry: r}, auth.New(r, auth.Config{Clock: c, Fingerprint: fp}), dev)
	return fixture{s, t, c}
}

func (f fixture) request(route, token string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	b, err := json.Marshal(body)
	check(f.t, err)
	method, path, _ := strings.Cut(route, " ")
	req := httptest.NewRequestWithContext(f.t.Context(), method, "/v1/"+path, bytes.NewReader(b))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.ServeHTTP(w, req)
	return w
}

func status(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("got %d %s, want %d", w.Code, w.Body, code)
	}
}

func denied(t *testing.T, w *httptest.ResponseRecorder, reason string) {
	t.Helper()
	status(t, w, 401)
	if w.Body.String() != `{"error":"`+reason+`"}` {
		t.Fatalf("unexpected denial %q", w.Body)
	}
}

type phone struct {
	key   ed25519.PrivateKey
	id    registry.DeviceID
	token string
}

func (f fixture) enroll(days int) (pairing.Request, ed25519.PrivateKey) {
	link, err := f.Link(f.t.Context(), true)
	check(f.t, err)
	u, err := url.Parse(link)
	check(f.t, err)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(f.t, err)
	p := pairing.Request{Code: u.Query().Get("c"), PublicKey: base64.StdEncoding.EncodeToString(pub), Platform: "ios", Name: "내 iPhone"}
	p.Retention.Kind = "forever"
	if days != 0 {
		p.Retention.Kind = "idle"
		p.Retention.Days, err = json.Marshal(days)
		check(f.t, err)
	}
	return p, key
}

func (f fixture) pair(days int) phone {
	f.t.Helper()
	p, k := f.enroll(days)
	w := f.request("POST pair", "", p)
	status(f.t, w, 200)
	var d pairing.Response
	check(f.t, json.Unmarshal(w.Body.Bytes(), &d))
	raw, err := hex.DecodeString(d.Pairing)
	check(f.t, err)
	if d.ID == "" || d.MacName != "Mac" || len(raw) != 16 {
		f.t.Fatal(d)
	}
	a := phone{key: k, id: d.ID}
	a.token = f.login(a)
	return a
}

func (a phone) sign(ts time.Time, pin string) auth.Request {
	var raw [16]byte
	rand.Read(raw[:])
	p := auth.Request{ID: a.id, Timestamp: ts.Format(time.RFC3339Nano), Nonce: base64.StdEncoding.EncodeToString(raw[:])}
	p.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(a.key, p.Message(pin)))
	return p
}

func (f fixture) login(a phone) string {
	f.t.Helper()
	w := f.request("POST session", "", a.sign(f.c.Now(), fp))
	status(f.t, w, 200)
	var s auth.Session
	check(f.t, json.Unmarshal(w.Body.Bytes(), &s))
	raw, err := base64.RawURLEncoding.DecodeString(s.Token)
	check(f.t, err)
	if len(raw) != 32 || !s.Expires.Equal(f.c.Now().Add(15*time.Minute)) {
		f.t.Fatal("session format")
	}
	return s.Token
}

func TestNoDataBeforeAuth(t *testing.T) {
	f := setup(t, true)
	for _, path := range []string{"pair", "session", "devices", "devices/self", "push-token", "dev/push-token", "push-config", "apps", "apps/x/call", "blobs", "blobs/abc", "events", "unknown"} {
		t.Run(path, func(t *testing.T) { denied(t, f.request("GET "+path, "", nil), "unauthorized") })
	}
}

func TestPairRejectsInvalidExpiredAndDifferentKey(t *testing.T) {
	f := setup(t, false)
	p, _ := f.enroll(30)
	bad := p
	bad.Code = strings.Repeat("A", 32)
	denied(t, f.request("POST pair", "", bad), "unauthorized")
	bad = p
	bad.Retention.Kind = "forever"
	denied(t, f.request("POST pair", "", bad), "unauthorized")
	w := f.request("POST pair", "", p)
	status(t, w, 200)
	bad, _ = f.enroll(7)
	bad.Code = p.Code
	denied(t, f.request("POST pair", "", bad), "unauthorized")
	unused, _ := f.enroll(90)
	f.c.Advance(5 * time.Minute)
	for _, q := range []pairing.Request{p, unused} {
		denied(t, f.request("POST pair", "", q), "unauthorized")
	}
}

func TestPairKeepsThePushKeyOfTheLastTryUntilRevoked(t *testing.T) {
	f := setup(t, false)
	p, _ := f.enroll(30)
	for _, key := range []string{"short", base64.StdEncoding.EncodeToString(make([]byte, 31))} {
		p.PushKey = key
		denied(t, f.request("POST pair", "", p), "unauthorized")
	}
	var d pairing.Response
	stored := func() (key []byte) {
		check(t, f.Registry.DB().QueryRow("SELECT push_key FROM devices WHERE id=?", d.ID).Scan(&key))
		return key
	}
	// The phone makes a new key when it retries after a lost response.
	for _, fill := range []byte{1, 2} {
		key := bytes.Repeat([]byte{fill}, 32)
		p.PushKey = base64.StdEncoding.EncodeToString(key)
		w := f.request("POST pair", "", p)
		status(t, w, 200)
		check(t, json.Unmarshal(w.Body.Bytes(), &d))
		if strings.Contains(w.Body.String(), p.PushKey) {
			t.Error("the response repeats the push key")
		}
		if !bytes.Equal(stored(), key) {
			t.Errorf("try %d: another key is stored", fill)
		}
	}
	check(t, f.Auth.Revoke(t.Context(), d.ID, "test"))
	if stored() != nil {
		t.Error("the push key survived the revocation")
	}
}

func TestParallelPairHasOneWinnerAndStableRetry(t *testing.T) {
	f := setup(t, false)
	a, _ := f.enroll(7)
	b, _ := f.enroll(30)
	b.Code = a.Code
	var group sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 12)
	for range 6 {
		for _, q := range []pairing.Request{a, b} {
			group.Go(func() { results <- f.request("POST pair", "", q) })
		}
	}
	group.Wait()
	close(results)
	var first string
	success := 0
	for w := range results {
		if w.Code == 401 {
			continue
		}
		status(t, w, 200)
		if first != "" && first != w.Body.String() {
			t.Fatal("inconsistent retry")
		}
		first = w.Body.String()
		success++
	}
	_, last, err := f.Registry.Bounds(t.Context())
	check(t, err)
	if success != 6 || last != 1 {
		t.Fatalf("success=%d events=%d", success, last)
	}
}

func TestSessionsRejectReplaySkewBadPinAndBadSignature(t *testing.T) {
	f := setup(t, false)
	a := f.pair(30)
	now := f.c.Now()
	good := a.sign(now, fp)
	status(t, f.request("POST session", "", good), 200)
	bad := a.sign(now, fp)
	bad.Nonce = good.Nonce
	for _, p := range []auth.Request{good, bad, a.sign(now, "wrong"), a.sign(now.Add(121*time.Second), fp)} {
		denied(t, f.request("POST session", "", p), "unauthorized")
	}
	f.c.Advance(15 * time.Minute)
	denied(t, f.request("GET devices", a.token, nil), "unauthorized")
	denied(t, f.request("POST session", "", a.sign(now, fp)), "unauthorized")
}

func TestIdleExpiryAndForever(t *testing.T) {
	f := setup(t, false)
	a := f.pair(30)
	b := f.pair(0)
	f.c.Advance(29 * 24 * time.Hour)
	ds, err := f.Auth.Devices(t.Context(), "")
	check(t, err)
	if len(ds) != 2 {
		t.Fatal(ds)
	}
	f.c.Advance(24*time.Hour + time.Second)
	denied(t, f.request("POST session", "", a.sign(f.c.Now(), fp)), "expired")
	denied(t, f.request("POST session", "", a.sign(f.c.Now(), "wrong")), "unauthorized")
	f.c.Advance(365 * 24 * time.Hour)
	token := f.login(b)
	w := f.request("GET devices", token, nil)
	status(t, w, 200)
	if bytes.Contains(w.Body.Bytes(), []byte(`"days"`)) {
		t.Fatal("forever must omit days")
	}
	check(t, json.Unmarshal(w.Body.Bytes(), &ds))
	if len(ds) != 1 || ds[0].ID != b.id || !ds[0].Current || ds[0].Retention.Kind != "forever" {
		t.Fatal(ds)
	}
}

func TestOffsetAffectsOnlyRetention(t *testing.T) {
	f := setup(t, false)
	a := f.pair(7)
	b := f.pair(0)
	offset := 8 * 24 * time.Hour
	f.Auth = auth.New(f.Registry, auth.Config{Clock: f.c, Fingerprint: fp, RetentionOffset: offset})
	check(t, f.Auth.Sweep(t.Context()))
	denied(t, f.request("POST session", "", a.sign(f.c.Now(), fp)), "expired")
	denied(t, f.request("POST session", "", b.sign(f.c.Now().Add(offset), fp)), "unauthorized")
	f.login(b)
	f.pair(0)
}

func TestMountedHandlerGetsVerifiedID(t *testing.T) {
	f := setup(t, false)
	a := f.pair(0)
	f.Mount("GET /v1/test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if server.DeviceID(r.Context()) == a.id {
			w.WriteHeader(204)
		}
	}))
	denied(t, f.request("GET test", "", nil), "unauthorized")
	status(t, f.request("GET test", a.token, nil), 204)
}
