package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

func TestRealDoriDockDesktopAttachmentSurvivesMoveAndRestart(t *testing.T) {
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	home := t.TempDir()
	dock := dockSettings(t, home)
	const contents = "minutes from desktop"
	wantSHA := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
	const id = "4bdfdabc-30ea-4282-89cd-e2e144425dea"
	src := filepath.Join(t.TempDir(), "minutes.txt")
	check(t, os.WriteFile(src, []byte(contents), 0600))
	// No daemon, outbox or phone upload exists when the Mac creates this message.
	out, err := exec.CommandContext(ctx, bin, "api", "send", "--dori", "t", "--text", "Minutes", "--source", "text", "--attach", src, "--message-id", id).CombinedOutput()
	if err != nil {
		t.Fatalf("desktop send: %v %s", err, out)
	}
	var receipt struct{ ThreadID string }
	check(t, json.Unmarshal(out, &receipt))
	body, err := json.Marshal(fields{"method": "threads.get", "params": fields{"space": "t", "thread": receipt.ThreadID}})
	check(t, err)
	dir := filepath.Join(dock, "t", "attachments")
	copies, err := filepath.Glob(filepath.Join(dir, "*", "minutes.txt"))
	check(t, err)
	if len(copies) != 1 {
		t.Fatalf("desktop copies: %v", copies)
	}
	var original blobs.Blob
	for _, stage := range []string{"initial", "restart"} {
		if !t.Run(stage, func(t *testing.T) {
			request := startHistory(t, ctx, home)
			get := func() {
				t.Helper()
				raw := request("POST", "apps/dori-dock/call", string(body))
				var result struct {
					Messages []struct {
						ID, Role string
						Segments []struct {
							Type string
							Blob blobs.Blob
						}
					}
				}
				check(t, json.Unmarshal([]byte(raw), &result))
				if len(result.Messages) != 1 || result.Messages[0].ID != id || result.Messages[0].Role != "owner" {
					t.Fatal(raw)
				}
				var files []blobs.Blob
				for _, seg := range result.Messages[0].Segments {
					if seg.Type == "file" {
						files = append(files, seg.Blob)
					}
				}
				if len(files) != 1 || files[0].Name != "minutes.txt" {
					t.Fatalf("missing desktop attachment: %s", raw)
				}
				if original.SHA256 == "" {
					original = files[0]
				}
				download := request("GET", "blobs/"+wantSHA, "")
				if files[0] != original || files[0].SHA256 != wantSHA || download != contents || fmt.Sprintf("%x", sha256.Sum256([]byte(download))) != wantSHA {
					t.Fatal("desktop blob changed")
				}
				t.Logf("verified desktop download: sha256=%s bytes=%d", wantSHA, len(download))
			}
			get()
			if stage == "initial" {
				check(t, os.Rename(copies[0], copies[0]+".moved"))
				get()
				check(t, os.Rename(dir, dir+".moved"))
				get()
			}
		}) {
			return
		}
	}
}

// The daemon never wrote an outbox copy for these messages, so names that look like one are the owner's words.
func TestRealDoriDockDesktopCaptionStays(t *testing.T) {
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	// The adapter shortens a path to its last component before the daemon sees it.
	const caption = "Compare 0-minutes.txt with minutes.txt"
	for name, dir := range map[string]string{"name": "", "path without a send key": "outbox/777777777777777777777777777777777777"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			home := t.TempDir()
			dock := dockSettings(t, home)
			src := filepath.Join(t.TempDir(), "minutes.txt")
			check(t, os.WriteFile(src, []byte("minutes from desktop"), 0600))
			text := caption
			if dir != "" {
				text = strings.Replace(caption, "0-minutes.txt", filepath.Join(home, dir, "0-minutes.txt"), 1)
			}
			out, err := exec.CommandContext(ctx, bin, "api", "send", "--dori", "t", "--text", text, "--source", "text", "--attach", src, "--message-id", sharingID).CombinedOutput()
			if err != nil {
				t.Fatalf("desktop send: %v %s", err, out)
			}
			p := mountHistory(t, ctx, home)
			file := fmt.Sprintf("[minutes.txt %x]", sha256.Sum256([]byte("minutes from desktop")))
			checkRefreshes(t, p, sharingID, "owner", "before the move", []string{caption + "\n", file})

			attachments := filepath.Join(dock, "t", "attachments")
			check(t, os.Rename(attachments, attachments+".moved"))
			// dori-dock now has the path of the copy in the text, which stays too.
			checkRefreshes(t, p, sharingID, "owner", "after the move", []string{caption + "\nminutes.txt", file})
		})
	}
}
