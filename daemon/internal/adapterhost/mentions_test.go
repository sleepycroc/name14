package adapterhost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestVanishedFilesReplaceTheirNamesInText(t *testing.T) {
	text := func(s string) any { return map[string]string{"type": "text", "text": s} }
	for name, c := range map[string]struct {
		files  []string // saved with the message, in order
		report func(files []filePart) []any
		want   []string // text, or the name of a file in brackets
	}{
		"sent files": {
			[]string{"20.png", "문서.pdf"},
			func([]filePart) []any { return []any{text("see 20.png\n0-20.png\n1-문서.pdf")} },
			[]string{"see 20.png\n", "[20.png]", "\n", "[문서.pdf]"},
		},
		"name within a sentence": {
			[]string{"report.pdf"},
			func([]filePart) []any { return []any{text("old-report.pdf is replaced by report.pdf.")} },
			[]string{"old-report.pdf is replaced by ", "[report.pdf]", "."},
		},
		"decomposed name": {
			[]string{"가.txt"},
			func([]filePart) []any { return []any{text(norm.NFD.String("가.txt") + "를 봐줘")} },
			[]string{"[가.txt]", "를 봐줘"},
		},
		"one of two files": {
			[]string{"a.txt", "b.txt"},
			func(files []filePart) []any { return []any{text("a.txt and "), files[1], text(" (b.txt is new)")} },
			[]string{"[a.txt]", " and ", "[b.txt]", " (b.txt is new)"},
		},
		"name not in the text": {
			[]string{"a.txt"},
			func([]filePart) []any { return []any{text("data.txt, a.txt.bak")} },
			[]string{"data.txt, a.txt.bak", "[a.txt]"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			files := make([]filePart, len(c.files))
			for i, name := range c.files {
				blob, err := f.cfg.Store.Put(strings.NewReader(name), name, "text/plain")
				check(t, err)
				check(t, f.cfg.Store.MapMessageFile("dori-dock", "t", "history", "m", i, blob.SHA256, blob.Name))
				files[i] = filePart{"file", blob}
			}
			data, err := json.Marshal(map[string]any{"messages": []any{map[string]any{"id": "m", "segments": c.report(files)}}})
			check(t, err)
			path := filepath.Join(f.cfg.Home, "incoming")
			check(t, os.WriteFile(path+".tmp", data, 0600))
			check(t, os.Rename(path+".tmp", path))
			raw := f.call(t.Context(), `{"method":"threads.get","params":{"space":"t","thread":"history"}}`, 200)
			var history struct {
				Messages []struct {
					Segments []struct {
						filePart
						Text string
					}
				}
			}
			check(t, json.Unmarshal([]byte(raw), &history))
			var got []string
			for _, s := range history.Messages[0].Segments {
				if s.Type == "file" {
					got = append(got, "["+s.Blob.Name+"]")
				} else {
					got = append(got, s.Text)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
