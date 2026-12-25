package main

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

func TestPushTokensCarryThePairingAndKeyOfEachPhone(t *testing.T) {
	c := clock.Real{}
	db, err := registry.Open(t.Context(), t.TempDir(), c)
	check(t, err)
	defer db.DB().Close()
	s := server.New(pairing.Service{Registry: db, Clock: c}, auth.New(db, auth.Config{Clock: c}), false)

	want := map[string]string{}
	keys := map[string][]byte{"first": bytes.Repeat([]byte{1}, 32), "second": bytes.Repeat([]byte{2}, 32), "without a key": nil}
	for token, key := range keys {
		device, _ := enroll(t, s, base64.StdEncoding.EncodeToString(key))
		check(t, db.SavePush(t.Context(), device.ID, registry.PushToken{Provider: "apns", Token: token}))
		want[token] = device.Pairing
	}
	if want["first"] == want["second"] {
		t.Fatal("two phones share a pairing")
	}

	got, err := tokens{s}.Tokens(t.Context())
	check(t, err)
	if len(got) != len(keys) {
		t.Fatalf("got %d tokens, want %d", len(got), len(keys))
	}
	for _, token := range got {
		if token.Pairing != want[token.Token] {
			t.Errorf("%s token has pairing %q, want %q", token.Token, token.Pairing, want[token.Token])
		}
		if !bytes.Equal(token.Key, keys[token.Token]) {
			t.Errorf("%s token has another phone's key", token.Token)
		}
	}
}
