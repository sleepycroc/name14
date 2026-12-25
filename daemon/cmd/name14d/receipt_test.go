package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// holdReceipt makes the adapter run dori-dock through a command that keeps back the result of a send. The
// first function waits until dori-dock has the message, the second lets the result through.
func holdReceipt(t *testing.T, ctx context.Context, bin string) (delivered, release func()) {
	t.Helper()
	dir := t.TempDir()
	open := func(name string) *os.File {
		path := filepath.Join(dir, name)
		check(t, syscall.Mkfifo(path, 0600))
		// Open for both directions, neither side waits for the other to open it.
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		check(t, err)
		t.Cleanup(func() { check(t, file.Close()) })
		return file
	}
	sent, receipt := open("sent"), open("receipt")
	command := filepath.Join(dir, "dori-dock")
	check(t, os.WriteFile(command, []byte(`#!/bin/sh
if [ "$1 $2" != "api send" ]; then exec "$REAL_DORI_DOCK" "$@"; fi
result=$("$REAL_DORI_DOCK" "$@") || exit
echo > "`+sent.Name()+`"
read -r _ < "`+receipt.Name()+`"
printf '%s\n' "$result"
`), 0700))
	t.Setenv("REAL_DORI_DOCK", bin)
	t.Setenv("DORI_DOCK_BIN", command)
	return func() {
			t.Helper()
			done := make(chan error, 1)
			go func() {
				_, err := sent.Read(make([]byte, 1))
				done <- err
			}()
			select {
			case err := <-done:
				check(t, err)
			case <-ctx.Done():
				t.Fatal("dori-dock never got the message")
			}
		}, func() {
			t.Helper()
			_, err := receipt.WriteString("\n")
			check(t, err)
		}
}

// The adapter gives dori-dock the key in lowercase, and the message is visible before the send returns.
func TestRealDoriDockUppercaseKeyRefreshesAgree(t *testing.T) {
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	for _, moved := range []string{"before the receipt", "after the receipt"} {
		t.Run("moved "+moved, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			home := t.TempDir()
			dock := dockSettings(t, home)
			delivered, release := holdReceipt(t, ctx, bin)
			p := mountHistory(t, ctx, home)
			sha := p.upload(t, "minutes.txt", "minutes from phone")
			want := []string{"Compare\n", "[minutes.txt " + sha + "]"}
			move := func() {
				attachments := filepath.Join(dock, "t", "attachments")
				check(t, os.Rename(attachments, attachments+".moved"))
			}

			answer := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				answer <- p.request("POST", chatRoute, fmt.Sprintf(`{"method":"threads.send","params":{"space":"t","text":"Compare","source":"text","attachments":[%q],"idempotencyKey":%q}}`, sha, strings.ToUpper(sharingID)))
			}()
			delivered()
			if moved == "before the receipt" {
				move()
			}
			checkRefreshes(t, p, sharingID, "owner", "before the receipt", want)

			release()
			if w := <-answer; w.Code != http.StatusOK {
				t.Fatalf("send: %d %s", w.Code, w.Body)
			}
			checkRefreshes(t, p, sharingID, "owner", "after the receipt", want)

			if moved == "after the receipt" {
				move()
				checkRefreshes(t, p, sharingID, "owner", "after the move", want)
			}
		})
	}
}
