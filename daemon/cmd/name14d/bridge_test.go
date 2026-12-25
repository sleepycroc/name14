package main

import (
	"testing"

	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

func TestPushTokensCarryThePairingEachPhoneReceived(t *testing.T) {
	c := clock.Real{}
	db, err := registry.Open(t.Context(), t.TempDir(), c)
	check(t, err)
	defer db.DB().Close()
	s := server.New(pairing.Service{Registry: db, Clock: c}, auth.New(db, auth.Config{Clock: c}), false)

	want := map[string]string{}
	for _, token := range []string{"first", "second"} {
		device, _ := enroll(t, s)
		check(t, db.SavePush(t.Context(), device.ID, registry.PushToken{Provider: "apns", Token: token}))
		want[token] = device.Pairing
	}
	if want["first"] == want["second"] {
		t.Fatal("two phones share a pairing")
	}

	got, err := tokens{s}.Tokens(t.Context())
	check(t, err)
	if len(got) != 2 {
		t.Fatalf("got %d tokens, want 2", len(got))
	}
	for _, token := range got {
		if token.Pairing != want[token.Token] {
			t.Errorf("%s token has pairing %q, want %q", token.Token, token.Pairing, want[token.Token])
		}
	}
}
