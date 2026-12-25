package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/url"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

func enroll(t *testing.T, s *server.Server, pushKey string) (pairing.Response, ed25519.PrivateKey) {
	t.Helper()
	link, err := s.Link(t.Context(), true)
	check(t, err)
	u, err := url.Parse(link)
	check(t, err)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	req := pairing.Request{Code: u.Query().Get("c"), Name: "Test", Platform: "ios", PublicKey: base64.StdEncoding.EncodeToString(pub), PushKey: pushKey}
	req.Retention.Kind = "forever"
	device, err := s.Pair(t.Context(), req)
	check(t, err)
	return device, key
}

func phone(t *testing.T, s *server.Server) string {
	t.Helper()
	device, key := enroll(t, s, base64.StdEncoding.EncodeToString(make([]byte, 32)))
	var nonce [16]byte
	rand.Read(nonce[:])
	p := auth.Request{ID: device.ID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Nonce: base64.StdEncoding.EncodeToString(nonce[:])}
	p.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, p.Message(s.Host.Fingerprint)))
	session, err := s.Auth.Issue(t.Context(), p)
	check(t, err)
	return "Bearer " + session.Token
}
