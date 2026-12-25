package main

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

// upload stores a file as the phone does and returns its digest.
func (p pairedHistory) upload(t *testing.T, name, data string) string {
	t.Helper()
	r := httptest.NewRequestWithContext(p.ctx, "PUT", "/v1/blobs", strings.NewReader(data))
	r.Header.Set("Authorization", p.token)
	r.Header.Set("Content-Type", mime.TypeByExtension(filepath.Ext(name)))
	r.Header.Set("X-Name14-Filename", name)
	w := httptest.NewRecorder()
	p.s.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	var blob blobs.Blob
	check(t, json.Unmarshal(w.Body.Bytes(), &blob))
	return blob.SHA256
}

// segmentsOf returns the texts of the only message of a role, and its files as [name sha256].
func segmentsOf(t *testing.T, p pairedHistory, thread, role string) []string {
	t.Helper()
	w := p.request("POST", chatRoute, fmt.Sprintf(`{"method":"threads.get","params":{"space":"t","thread":%q}}`, thread))
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	var history struct {
		Messages []struct {
			Role     string
			Segments []struct {
				Type, Text, Name string
				Blob             blobs.Blob
			}
		}
	}
	check(t, json.Unmarshal(w.Body.Bytes(), &history))
	var got []string
	for _, m := range history.Messages {
		if m.Role != role {
			continue
		}
		for _, s := range m.Segments {
			switch s.Type {
			case "text":
				got = append(got, s.Text)
			case "file":
				got = append(got, fmt.Sprintf("[%s %s]", s.Blob.Name, s.Blob.SHA256))
			default:
				got = append(got, fmt.Sprintf("%s %s", s.Type, s.Name))
			}
		}
	}
	return got
}

// checkRefreshes reads the message three times, because a refresh stores what the next one starts from.
func checkRefreshes(t *testing.T, p pairedHistory, thread, role, when string, want []string) {
	t.Helper()
	for refresh := range 3 {
		if got := segmentsOf(t, p, thread, role); !slices.Equal(got, want) {
			t.Fatalf("%s, refresh %d: got %q, want %q", when, refresh+1, got, want)
		}
	}
}

// Both files have one name, which the caption has too, so only positions tell them apart.
func TestRealDoriDockSentFilesWithOneNameSurviveMoves(t *testing.T) {
	if os.Getenv("DORI_DOCK_BIN") == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	for content, second := range map[string]string{"identical": "pixels", "different": "other pixels"} {
		for payload, names := range map[string]string{"legacy": "", "named": `,"attachmentNames":["report.png","report.png"]`} {
			for moved, path := range map[string]string{"first": "*/0-report.png", "second": "*/1-report.png", "directory": ""} {
				t.Run(content+" "+payload+" "+moved, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
					defer cancel()
					home := t.TempDir()
					dock := dockSettings(t, home)
					p := mountHistory(t, ctx, home)
					a, b := p.upload(t, "report.png", "pixels"), p.upload(t, "report.png", second)
					w := p.request("POST", chatRoute, fmt.Sprintf(`{"method":"threads.send","params":{"space":"t","text":"report.png: ","source":"text","attachments":[%q,%q]%s,"idempotencyKey":%q}}`, a, b, names, sharingID))
					if w.Code != http.StatusOK {
						t.Fatalf("send: %d %s", w.Code, w.Body)
					}
					want := []string{"report.png:\n", "[report.png " + a + "]", "\n", "[report.png " + b + "]"}
					checkRefreshes(t, p, sharingID, "owner", "before the move", want)

					source := filepath.Join(dock, "t", "attachments")
					if path != "" {
						copies, err := filepath.Glob(filepath.Join(source, path))
						check(t, err)
						if len(copies) != 1 {
							t.Fatalf("copies: %v", copies)
						}
						source = copies[0]
					}
					check(t, os.Rename(source, filepath.Join(t.TempDir(), "moved")))
					checkRefreshes(t, p, sharingID, "owner", "after the move", want)
				})
			}
		}
	}
}

// dori-dock reports a file that is gone from a reply as text, which stays as Dori wrote it.
func TestRealDoriDockRepliedFilesWithOneNameSurviveMoves(t *testing.T) {
	for content, second := range map[string]string{"identical": "", "different": "other content"} {
		for moved, texts := range map[string][2]string{
			"a": {"Appendix: report.pdf\n", ""},
			"b": {"Appendix: ", "\nreport.pdf"},
			"":  {"Appendix: report.pdf\nreport.pdf", ""},
		} {
			t.Run(content+" /"+moved, func(t *testing.T) {
				f := newSharingFixture(t, "files/a/report.pdf")
				f.send(t, "please reply")
				folder := filepath.Dir(filepath.Dir(f.path))
				data, err := os.ReadFile(f.path)
				check(t, err)
				if second != "" {
					data = []byte(second)
				}
				other := filepath.Join(folder, "b", "report.pdf")
				check(t, os.Mkdir(filepath.Dir(other), 0700))
				check(t, os.WriteFile(other, data, 0600))
				out, err := exec.CommandContext(f.ctx, f.bin, "reply", "--dori", "t", "--thread", sharingID, "--text", "Appendix: "+f.path+"\n"+other).CombinedOutput()
				if err != nil {
					t.Fatalf("reply: %v %s", err, out)
				}
				before := segmentsOf(t, f.pairedHistory, sharingID, "dori")
				if len(before) != 4 || before[0] != "Appendix: " || before[2] != "\n" || (before[1] == before[3]) != (second == "") {
					t.Fatalf("before the move: %q", before)
				}
				checkRefreshes(t, f.pairedHistory, sharingID, "dori", "before the move", before)
				want := slices.DeleteFunc([]string{texts[0], before[1], texts[1], before[3]}, func(s string) bool { return s == "" })

				check(t, os.Rename(filepath.Join(folder, moved), filepath.Join(t.TempDir(), "moved")))
				checkRefreshes(t, f.pairedHistory, sharingID, "dori", "after the move", want)
			})
		}
	}
}
