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

func phone(t *testing.T, s *server.Server) string {
	link, err := s.Link(t.Context(), true)
	check(t, err)
	u, err := url.Parse(link)
	check(t, err)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	req := pairing.Request{Code: u.Query().Get("c"), Name: "Test", Platform: "ios", PublicKey: base64.StdEncoding.EncodeToString(pub)}
	req.Retention.Kind = "forever"
	device, err := s.Pair(t.Context(), req)
	check(t, err)
	var nonce [16]byte
	rand.Read(nonce[:])
	p := auth.Request{ID: device.ID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Nonce: base64.StdEncoding.EncodeToString(nonce[:])}
	p.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, p.Message(s.Host.Fingerprint)))
	session, err := s.Auth.Issue(t.Context(), p)
	check(t, err)
	return "Bearer " + session.Token
}
