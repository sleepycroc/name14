package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

// A lane's claim names one file each: in the working directory, outside it, behind a link, missing, or none at all.
func TestRealDoriDockRelativeEvidence(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cli := doriDock(t, ctx)
	home := t.TempDir()
	dock := dockSettings(t, home) // Also the profile's working directory.
	outside := filepath.Join(t.TempDir(), "outside.txt")
	report := filepath.Join(dock, "out", "my report.txt")
	check(t, os.Mkdir(filepath.Dir(report), 0700))
	for _, path := range []string{outside, report} {
		check(t, os.WriteFile(path, []byte(filepath.Base(path)), 0600))
	}
	check(t, os.Symlink(outside, filepath.Join(dock, "link.txt")))
	escape, err := filepath.Rel(dock, outside)
	check(t, err)
	want := map[string]string{
		"out/my report.txt": "file my report.txt " + digestOf("my report.txt"),
		escape:              "text " + escape,
		"link.txt":          "text link.txt",
		"gone.txt":          "text gone.txt",
		"all tests passed":  "text all tests passed",
	}
	lanes := filepath.Join(dock, "state", "lanes")
	check(t, os.MkdirAll(lanes, 0700))
	i := 0
	for evidence := range want {
		key := fmt.Sprintf("lane-%d", i)
		writeJSON(t, filepath.Join(lanes, key+".json"), fields{
			"key": key, "title": "Proof", "thread": "dock:qa-relative", "openedAt": "2026-12-25T00:00:00Z", "claim": fields{"evidence": evidence},
		})
		i++
	}
	var reported struct {
		Messages []struct {
			Evidence      []string
			EvidenceFiles []struct{ Path string }
		}
	}
	cli("api", "threads", "--dori", "t")
	check(t, json.Unmarshal(cli("api", "messages", "--dori", "t", "--thread", "qa-relative"), &reported))
	offered := map[string]bool{}
	for _, m := range reported.Messages {
		offered[m.Evidence[0]] = len(m.EvidenceFiles) == 1
	}
	if !offered[escape] {
		t.Fatal("dori-dock did not offer the file outside, so refusing it proves nothing")
	}

	p := mountHistory(t, ctx, home)
	for _, stage := range []string{"first read", "after the file moved"} {
		got := map[string]string{}
		for i, m := range p.pages(t, "qa-relative", nil)[0].Messages {
			var part struct {
				Type, Text string
				Blob       blobs.Blob
			}
			check(t, json.Unmarshal(m.Evidence[0], &part))
			got[reported.Messages[i].Evidence[0]] = part.Type + " " + part.Text
			if part.Type == "file" {
				got[reported.Messages[i].Evidence[0]] = fmt.Sprintf("file %s %s", part.Blob.Name, part.Blob.SHA256)
			}
		}
		if !maps.Equal(got, want) {
			t.Fatalf("%s: got %q, want %q", stage, got, want)
		}
		if stage == "first read" {
			check(t, os.Rename(report, report+".moved"))
		}
	}
	if w := p.request("GET", "blobs/"+digestOf("my report.txt"), ""); w.Code != http.StatusOK || w.Body.String() != "my report.txt" {
		t.Errorf("download: %d", w.Code)
	}
	if w := p.request("GET", "blobs/"+digestOf("outside.txt"), ""); w.Code != http.StatusNotFound {
		t.Errorf("a file outside the working directory: %d", w.Code)
	}
}

func TestRealDoriDockDictatedAttachmentFromBeforeTheIndex(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cli := doriDock(t, ctx)
	home := t.TempDir()
	dock := dockSettings(t, home)
	source := filepath.Join(t.TempDir(), "report.txt")
	check(t, os.WriteFile(source, []byte("report"), 0600))
	cli("api", "send", "--dori", "t", "--source", "voice", "--text", "Please read {attach:1} today", "--attach", source, "--message-id", sharingID)
	attachments := filepath.Join(dock, "t", "attachments")
	check(t, os.Remove(filepath.Join(attachments, ".index.jsonl")))
	copies, err := filepath.Glob(filepath.Join(attachments, "*", "report.txt"))
	check(t, err)
	if len(copies) != 1 {
		t.Fatalf("copies: %q", copies)
	}
	sibling := filepath.Join(filepath.Dir(copies[0]), "unrelated.txt")
	check(t, os.WriteFile(sibling, []byte("unrelated"), 0600))
	cli("api", "send", "--dori", "t", "--thread", sharingID, "--source", "voice", "--text", "Please read "+sibling+" today")

	p := mountHistory(t, ctx, home)
	messages := p.pages(t, sharingID, nil)[0]
	if files := messages.files(); !maps.Equal(files, map[string]string{digestOf("report"): "report.txt"}) {
		t.Fatalf("files %v in %+v", files, messages)
	}
	if w := p.request("GET", "blobs/"+digestOf("unrelated"), ""); w.Code != http.StatusNotFound {
		t.Errorf("a file beside the copy: %d", w.Code)
	}
}
