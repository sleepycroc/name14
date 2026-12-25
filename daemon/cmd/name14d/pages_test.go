package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

type historyPage struct {
	Messages []struct {
		ID, Role string
		Segments []struct {
			Type, Text string
			Blob       blobs.Blob
		}
		Evidence []json.RawMessage
	}
	HasMore bool
	Before  *string
}

func (p historyPage) ids() []string {
	var ids []string
	for _, m := range p.Messages {
		ids = append(ids, m.ID)
	}
	return ids
}

// files returns the names of the files in the page's segments by digest.
func (p historyPage) files() map[string]string {
	files := map[string]string{}
	for _, m := range p.Messages {
		for _, s := range m.Segments {
			if s.Type == "file" {
				files[s.Blob.SHA256] = s.Blob.Name
			}
		}
	}
	return files
}

// pages reads a thread as the phone does, from the latest page to the first message.
func (p pairedHistory) pages(t *testing.T, thread string, params fields) []historyPage {
	t.Helper()
	request := fields{"space": "t", "thread": thread}
	maps.Copy(request, params)
	var pages []historyPage
	for {
		body, err := json.Marshal(fields{"method": "threads.get", "params": request})
		check(t, err)
		w := p.request("POST", chatRoute, string(body))
		if w.Code != http.StatusOK {
			t.Fatalf("page %d: %d %s", len(pages)+1, w.Code, w.Body)
		}
		var page historyPage
		check(t, json.Unmarshal(w.Body.Bytes(), &page))
		if len(page.Messages) == 0 || page.HasMore != (page.Before != nil) {
			t.Fatalf("page %d: %s", len(pages)+1, w.Body)
		}
		pages = append(pages, page)
		if !page.HasMore {
			return pages
		}
		request["before"] = *page.Before
	}
}

func doriDock(t *testing.T, ctx context.Context) func(args ...string) []byte {
	t.Helper()
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	return func(args ...string) []byte {
		t.Helper()
		out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("dori-dock %s: %v %s", args[0], err, out)
		}
		return out
	}
}

func digestOf(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }

// The Mac wrote the whole thread before name14 ran, with one attachment from before dori-dock indexed them.
// So only an older page ever shows the phone its files.
func TestRealDoriDockLongThreadIsReadablePageByPage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cli := doriDock(t, ctx)
	home := t.TempDir()
	dock := dockSettings(t, home)
	attachments := filepath.Join(dock, "t", "attachments")
	folder := t.TempDir()
	write := func(name string) string {
		path := filepath.Join(folder, name)
		check(t, os.WriteFile(path, []byte(name), 0600))
		return path
	}
	message := func(args ...string) {
		cli(append([]string{"api", "send", "--dori", "t", "--thread", sharingID}, args...)...)
	}
	cli("api", "send", "--dori", "t", "--text", "Start", "--message-id", sharingID)
	message("--text", "Attached", "--attach", write("before the index.txt"))
	check(t, os.Remove(filepath.Join(attachments, ".index.jsonl")))
	message("--text", "Attached", "--attach", write("indexed.txt"))
	private := write("private.txt")
	message("--text", private)
	for i := range 200 {
		cli("reply", "--dori", "t", "--thread", sharingID, "--text", fmt.Sprintf("reply %d", i))
	}
	cli("reply", "--dori", "t", "--thread", sharingID, "--text", `You mentioned "`+private+`"`)

	var reported struct{ Messages []struct{ ID string } }
	check(t, json.Unmarshal(cli("api", "messages", "--dori", "t", "--thread", sharingID, "--limit", "1000"), &reported))
	var want []string
	for _, m := range reported.Messages {
		want = append(want, m.ID)
	}
	shared := map[string]string{digestOf("before the index.txt"): "before the index.txt", digestOf("indexed.txt"): "indexed.txt"}
	p := mountHistory(t, ctx, home)
	for _, stage := range []string{"first read", "after the copies moved"} {
		pages := p.pages(t, sharingID, nil)
		if len(pages) != 2 || len(pages[0].Messages) != 200 || len(pages[0].files()) != 0 {
			t.Fatalf("%s: %d pages, %d messages and files %v in the latest", stage, len(pages), len(pages[0].Messages), pages[0].files())
		}
		if ids := append(pages[1].ids(), pages[0].ids()...); !slices.Equal(ids, want) {
			t.Fatalf("%s: the pages have %d messages, dori-dock %d", stage, len(ids), len(want))
		}
		if files := pages[1].files(); !maps.Equal(files, shared) {
			t.Fatalf("%s: the older page has files %v, want %v", stage, files, shared)
		}
		for digest, contents := range shared {
			if w := p.request("GET", "blobs/"+digest, ""); w.Code != http.StatusOK || w.Body.String() != contents {
				t.Errorf("%s: download of %s: %d", stage, contents, w.Code)
			}
		}
		if stage == "first read" {
			check(t, os.Rename(attachments, attachments+".moved"))
		}
	}
	if w := p.request("GET", "blobs/"+digestOf("private.txt"), ""); w.Code != http.StatusNotFound {
		t.Errorf("a file that only the owner mentioned: %d", w.Code)
	}
}

// The ID of a lane claim contains the path of its evidence, so the phone gets a replacement and pages with it.
func TestRealDoriDockPagesAcrossALaneClaim(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cli := doriDock(t, ctx)
	home := t.TempDir()
	dock := dockSettings(t, home)
	cli("reply", "--dori", "t", "--thread", "qa-pages", "--text", "started")
	proof := filepath.Join(dock, "proof.pdf")
	check(t, os.WriteFile(proof, []byte("proof"), 0600))
	lanes := filepath.Join(dock, "state", "lanes")
	check(t, os.MkdirAll(lanes, 0700))
	writeJSON(t, filepath.Join(lanes, "live.json"), fields{
		"key": "live", "title": "Proof", "thread": "dock:qa-pages",
		"openedAt": time.Now().UTC().Format(time.RFC3339Nano), "claim": fields{"evidence": proof},
	})
	cli("api", "threads", "--dori", "t")
	cli("reply", "--dori", "t", "--thread", "qa-pages", "--text", "finished")

	pages := mountHistory(t, ctx, home).pages(t, "qa-pages", fields{"limit": 1})
	if len(pages) != 3 {
		t.Fatalf("%d pages", len(pages))
	}
	claim := pages[1].Messages[0]
	if !strings.HasPrefix(claim.ID, "opaque-") || len(claim.Evidence) != 1 || !strings.Contains(string(claim.Evidence[0]), digestOf("proof")) {
		t.Fatalf("lane claim: %+v", claim)
	}
	if first := pages[2].Messages[0].Segments; len(first) != 1 || first[0].Text != "started" {
		t.Fatalf("the page before the claim: %+v", first)
	}
}
