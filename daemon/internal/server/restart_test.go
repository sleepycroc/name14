package server_test

import (
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/auth"
)

func TestRestartSkewWindow(t *testing.T) {
	f := setup(t, false)
	a := f.pair(0)
	f.c.Advance(time.Minute + time.Millisecond)
	start := f.c.Now()
	f.Auth = auth.New(f.Registry, auth.Config{Clock: f.c, Fingerprint: fp})
	for _, seconds := range []int{-30, -1, -120, 120} {
		p := a.sign(start.Add(time.Duration(seconds)*time.Second), fp)
		status(t, f.request("POST session", "", p), 200)
	}
	stale := start.Add(-121 * time.Second)
	denied(t, f.request("POST session", "", a.sign(stale, fp)), "unauthorized")
	// A backwards clock step must not move the start cutoff with it.
	f.c.Advance(-30 * time.Second)
	denied(t, f.request("POST session", "", a.sign(stale, fp)), "unauthorized")
}
