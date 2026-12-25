package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// stub serves handler over TLS and stores a paired device that pins it.
func stub(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	sum := sha256.Sum256(server.Certificate().Raw)
	c := client{Base: server.URL + "/v1/", FP: hex.EncodeToString(sum[:])}
	c.Session.Token = "tok"
	state, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err = os.WriteFile(filepath.Join(home, "devclient.json"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NAME14_HOME", home)
	t.Setenv("NAME14_DEV", "1")
}

func devclient(args ...string) (string, error) {
	var out bytes.Buffer
	err := run(args, strings.NewReader(""), &out)
	return out.String(), err
}

func respond(t *testing.T, w http.ResponseWriter, status int, body string) {
	w.WriteHeader(status)
	if _, err := io.WriteString(w, body); err != nil {
		t.Error(err)
	}
}

func TestThreadCommandsCallTheChatMethods(t *testing.T) {
	const list = `{"threads":[{"id":"a","status":"done"},{"id":"b","status":"waiting"}]}`
	for name, test := range map[string]struct {
		args          []string
		request, want string
	}{
		"list": {[]string{"threads-list", "--space", "qa", "--query", "hi"},
			`{"method":"threads.list","params":{"query":"hi","space":"qa"}}`, list},
		"list by status": {[]string{"threads-list", "--space", "qa", "--status", "waiting"},
			`{"method":"threads.list","params":{"space":"qa"}}`, `{"threads":[{"id":"b","status":"waiting"}]}`},
		"get": {[]string{"threads-get", "--space", "qa", "--thread", "a"},
			`{"method":"threads.get","params":{"space":"qa","thread":"a"}}`, list},
	} {
		t.Run(name, func(t *testing.T) {
			stub(t, func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != "POST" || r.URL.Path != "/v1/apps/dori-dock/call" || string(body) != test.request {
					t.Errorf("%s %s %s %v", r.Method, r.URL.Path, body, err)
				}
				respond(t, w, http.StatusOK, list+"\n")
			})
			if out, err := devclient(test.args...); err != nil || out != test.want+"\n" {
				t.Errorf("output = %q, %v; want %s", out, err, test.want)
			}
		})
	}
}

func TestSendUploadsAttachmentsThenSends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a b%.txt")
	if err := os.WriteFile(path, []byte("file body"), 0o600); err != nil {
		t.Fatal(err)
	}
	const sent = `{"threadId":"t","messageId":"m","status":"working"}`
	var requests []string
	stub(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.Method == "PUT" {
			if string(body) != "file body" || r.Header.Get("X-Name14-Filename") != "a%20b%25.txt" ||
				!strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
				t.Errorf("upload = %q %v", body, r.Header)
			}
			respond(t, w, http.StatusOK, `{"sha256":"abc","size":9,"name":"a b%.txt","mime":"text/plain"}`)
			return
		}
		want := regexp.MustCompile(`^\{"method":"threads\.send","params":\{"attachments":\["abc"\],` +
			`"idempotencyKey":"[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}",` +
			`"source":"voice","space":"qa","text":"hello","thread":"t"\}\}$`)
		if !want.Match(body) {
			t.Errorf("send = %s", body)
		}
		respond(t, w, http.StatusOK, sent)
	})
	out, err := devclient("send", "--space", "qa", "--thread", "t", "--text", "hello", "--source", "voice", "--attach", path)
	if err != nil || out != sent+"\n" {
		t.Errorf("output = %q, %v", out, err)
	}
	if got := strings.Join(requests, ", "); got != "PUT /v1/blobs, POST /v1/apps/dori-dock/call" {
		t.Errorf("requests = %s", got)
	}
}

func TestBlobGetKeepsOnlyMatchingBytes(t *testing.T) {
	sum := sha256.Sum256([]byte("blob"))
	sha := hex.EncodeToString(sum[:])
	for name, test := range map[string]struct {
		served string
		ok     bool
	}{"match": {"blob", true}, "mismatch": {"other", false}} {
		t.Run(name, func(t *testing.T) {
			stub(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1/blobs/"+sha {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				respond(t, w, http.StatusOK, test.served)
			})
			dir := t.TempDir()
			path := filepath.Join(dir, "got")
			out, err := devclient("blob-get", "--sha", sha, "--out", path)
			files, readErr := os.ReadDir(dir)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !test.ok {
				if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") || out != "" || len(files) != 0 {
					t.Errorf("output %q, error %v, files %v", out, err, files)
				}
				return
			}
			got, readErr := os.ReadFile(path)
			want := `{"path":"` + path + `","sha256":"` + sha + `","size":4}` + "\n"
			if err != nil || readErr != nil || string(got) != "blob" || out != want || len(files) != 1 {
				t.Errorf("output %q, error %v %v, file %q", out, err, readErr, got)
			}
		})
	}
}

func TestEventsPrintsCountFramesOrFails(t *testing.T) {
	stub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" || r.URL.RawQuery != "since=7" {
			t.Errorf("url = %s", r.URL)
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		for _, frame := range []string{`{"seq":8}`, `{"seq":9}`} {
			if err = conn.Write(r.Context(), websocket.MessageText, []byte(frame+"\n")); err != nil {
				return // The client leaves as soon as it has its count.
			}
		}
		<-conn.CloseRead(r.Context()).Done()
	})
	if out, err := devclient("events", "--since", "7", "--count", "2"); err != nil || out != "{\"seq\":8}\n{\"seq\":9}\n" {
		t.Errorf("output = %q, %v", out, err)
	}
	out, err := devclient("events", "--since", "7", "--count", "3", "--timeout", "2s")
	if err == nil || !strings.Contains(err.Error(), "received 2 of 3") || strings.Count(out, "\n") != 2 {
		t.Errorf("output = %q, %v", out, err)
	}
}

func TestFailuresReportStatusAndCode(t *testing.T) {
	stub(t, func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, http.StatusUnauthorized, `{"error":"expired"}`)
	})
	for route, args := range map[string][]string{
		"apps/dori-dock/call": {"threads-list", "--space", "qa"},
		"blobs/abc":           {"blob-get", "--sha", "abc", "--out", filepath.Join(t.TempDir(), "x")},
		"events":              {"events"},
	} {
		if out, err := devclient(args...); err == nil || err.Error() != route+": 401 expired" || out != "" {
			t.Errorf("%v: output %q, error %v", args, out, err)
		}
	}
}
