package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const secret = "header.claims.signature"

func TestRecordsPushesWithoutTheirCredentials(t *testing.T) {
	fake := startFakePush(t)
	fake.post(t, "/3/device/abc123", "application/json", `{"aps":{"sound":"default"}}`, http.StatusOK)
	fake.post(t, "/token", "application/x-www-form-urlencoded", "grant_type=jwt&assertion="+secret, http.StatusOK)
	fake.post(t, "/v1/projects/p1/messages:send", "application/json", `{"message":{"token":"t1"}}`, http.StatusOK)

	raw, err := os.ReadFile(fake.recordPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(secret)) {
		t.Errorf("record contains a credential: %s", raw)
	}
	want := []struct{ provider, path, body string }{
		{"apns", "/3/device/abc123", `{"aps":{"sound":"default"}}`},
		{"fcm", "/token", `{"assertion":"<redacted>","grant_type":"jwt"}`},
		{"fcm", "/v1/projects/p1/messages:send", `{"message":{"token":"t1"}}`},
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != len(want) {
		t.Fatalf("recorded %d lines, want %d", len(lines), len(want))
	}
	for i, line := range lines {
		var got struct {
			Provider, Protocol, Path string
			Headers                  map[string]string
			Body                     json.RawMessage
		}
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatal(err)
		}
		if got.Provider != want[i].provider || got.Path != want[i].path || string(got.Body) != want[i].body {
			t.Errorf("line %d = %s, want %v", i, line, want[i])
		}
		if got.Protocol != "HTTP/2.0" || got.Headers["apns-topic"] != "topic" {
			t.Errorf("line %d has protocol %q and headers %v", i, got.Protocol, got.Headers)
		}
	}
}

func TestForcedStatusAnswersAsTheRealServiceDoes(t *testing.T) {
	for name, test := range map[string]struct {
		flag, path string
		status     int
		code       string
	}{
		"APNs unregistered": {"--apns-status", "/3/device/abc123", http.StatusGone, `"reason":"Unregistered"`},
		"APNs bad token":    {"--apns-status", "/3/device/abc123", http.StatusBadRequest, `"reason":"BadDeviceToken"`},
		"FCM unregistered":  {"--fcm-status", "/v1/projects/p1/messages:send", http.StatusNotFound, `"errorCode":"UNREGISTERED"`},
	} {
		t.Run(name, func(t *testing.T) {
			fake := startFakePush(t, test.flag, strconv.Itoa(test.status))
			if body := fake.post(t, test.path, "application/json", `{}`, test.status); !strings.Contains(body, test.code) {
				t.Errorf("body = %s, want %s", body, test.code)
			}
		})
	}
}

type runningFake struct {
	url        string
	recordPath string
	client     *http.Client
}

func startFakePush(t *testing.T, extraArgs ...string) runningFake {
	t.Helper()
	dir := t.TempDir()
	certPath, recordPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "record.jsonl")
	args := append([]string{"--addr", "127.0.0.1:0", "--record", recordPath, "--cert-out", certPath}, extraArgs...)

	ctx, cancel := context.WithCancel(t.Context())
	stdout, stdoutWriter := io.Pipe()
	exited := make(chan error, 1)
	go func() {
		err := run(ctx, args, stdoutWriter)
		stdoutWriter.CloseWithError(io.EOF)
		exited <- err
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("fakepush did not start: %v", <-exited)
	}

	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("--cert-out is not a PEM certificate")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		cancel()
		if err := <-exited; err != nil {
			t.Errorf("fakepush exited with %v", err)
		}
	})
	address := strings.TrimPrefix(strings.TrimSpace(line), "listening on ")
	return runningFake{url: address, recordPath: recordPath, client: &http.Client{Transport: transport}}
}

func (f runningFake) post(t *testing.T, path, contentType, body string, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "bearer "+secret)
	req.Header.Set("apns-topic", "topic")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantStatus {
		t.Errorf("%s status = %d, want %d", path, resp.StatusCode, wantStatus)
	}
	return string(answer)
}
