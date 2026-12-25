package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	apnsDevice = "a1b2c3d4"
	fcmDevice  = "fcm-registration-token"
	// The pairing values of push-apns-payload.json and push-fcm-data.json.
	apnsPairing = "7d1f4c9ab2e84f0693c5d8a17be2604f"
	fcmPairing  = "c02b6e85d91a47f3ae7f30b4165dc98e"
)

type request struct {
	path   string
	proto  int
	header http.Header
	body   []byte
}

// The key of push-sealed.json, and another one.
var (
	apnsKey = []byte("\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f")
	fcmKey  = []byte("another-push-key-of-32-bytes-abc")
)

// fakeServer plays APNs, FCM and the OAuth2 token endpoint, and answers every push with the same reply.
type fakeServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []request
}

type reply struct {
	status    int
	body      string
	expiresIn int
}

func newFakeServer(t *testing.T, r reply) *fakeServer {
	t.Helper()
	fake := &fakeServer{}
	fake.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		fake.mu.Lock()
		fake.requests = append(fake.requests, request{req.URL.EscapedPath(), req.ProtoMajor, req.Header, body})
		fake.mu.Unlock()
		if req.URL.Path == "/token" {
			fmt.Fprintf(w, `{"access_token":"access-1","expires_in":%d}`, r.expiresIn)
			return
		}
		w.WriteHeader(r.status)
		io.WriteString(w, r.body)
	}))
	fake.EnableHTTP2 = true
	fake.StartTLS()
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeServer) requestsTo(prefix string) []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var matching []request
	for _, r := range f.requests {
		if strings.HasPrefix(r.path, prefix) {
			matching = append(matching, r)
		}
	}
	return matching
}

type memoryStore struct {
	mu     sync.Mutex
	tokens []DeviceToken
}

func (s *memoryStore) Tokens(context.Context) ([]DeviceToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.tokens), nil
}

func (s *memoryStore) Remove(_ context.Context, deviceID string, provider Provider, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens = slices.DeleteFunc(s.tokens, func(t DeviceToken) bool {
		return t.DeviceID == deviceID && t.Provider == provider && t.Token == token
	})
	return nil
}

var (
	testAPNsKey = sync.OnceValues(func() (*ecdsa.PrivateKey, error) {
		return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	})
	testFCMKey = sync.OnceValues(func() (*rsa.PrivateKey, error) {
		return rsa.GenerateKey(rand.Reader, 2048)
	})
)

func pkcs8PEM(t *testing.T, key any, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

type object = map[string]any

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func toJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// writeConfig writes a complete push.json and its key files, after edit has changed the sections it wants to.
func writeConfig(t *testing.T, serverURL string, edit func(config object)) string {
	t.Helper()
	dir := t.TempDir()
	apnsKey, err := testAPNsKey()
	writeFile(t, filepath.Join(dir, "apns.p8"), pkcs8PEM(t, apnsKey, err))
	fcmKey, err := testFCMKey()
	fcmPEM := pkcs8PEM(t, fcmKey, err)
	writeFile(t, filepath.Join(dir, "rsa.p8"), fcmPEM)
	writeFile(t, filepath.Join(dir, "account.json"), toJSON(t, object{
		"client_email":   "push@name14-fixture.iam.gserviceaccount.com",
		"private_key_id": "fcm-key-id",
		"private_key":    fcmPEM,
		"token_uri":      "https://oauth2.googleapis.com/token",
	}))
	config := object{
		"apns": object{
			"keyPath": "apns.p8", "keyId": "APNSKEYID1", "teamId": "TEAMID1234",
			"topic": "com.sleepycroc.name14", "environment": "sandbox", "baseURL": serverURL,
		},
		"fcm": object{
			"serviceAccountPath": "account.json", "projectId": "name14-fixture",
			"android": object{
				"apiKey": "fixture-api-key", "appId": "1:123456789012:android:abcdef0123456789", "senderId": "123456789012",
			},
			"baseURL": serverURL, "tokenURL": serverURL + "/token",
		},
	}
	edit(config)
	path := filepath.Join(dir, "push.json")
	writeFile(t, path, toJSON(t, config))
	return path
}

func loadConfig(t *testing.T, serverURL string, edit func(config object)) Config {
	t.Helper()
	cfg, err := LoadConfig(writeConfig(t, serverURL, edit))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func unchanged(object) {}

func newTestDispatcher(t *testing.T, fake *fakeServer, store TokenStore, edit func(config object)) *Dispatcher {
	t.Helper()
	return NewDispatcher(loadConfig(t, fake.URL, edit), store, fake.Client(), slog.New(slog.DiscardHandler))
}

func bothDevices() *memoryStore {
	return &memoryStore{tokens: []DeviceToken{
		{"dev_iphone", ProviderAPNs, apnsDevice, apnsPairing, apnsKey},
		{"dev_android", ProviderFCM, fcmDevice, fcmPairing, fcmKey},
	}}
}
