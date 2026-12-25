package adapterhost

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestVanishedFilesReplaceTheirNamesInText(t *testing.T) {
	text := func(s string) any { return map[string]string{"type": "text", "text": s} }
	missing := func(name string) any { return map[string]string{"type": "missing_file", "name": name} }
	for name, c := range map[string]struct {
		files  []string // names saved with the message, in order; the content is the position
		same   bool     // all files have the content of the first
		role   string
		report func(files []filePart) []any
		want   []string // text, or the content and name of a file in brackets
	}{
		"sent files": {
			files:  []string{"20.png", "문서.pdf"},
			report: func([]filePart) []any { return []any{text("see 20.png\n0-20.png\n1-문서.pdf")} },
			want:   []string{"see 20.png\n", "[0 20.png]", "\n", "[1 문서.pdf]"},
		},
		"name within a sentence": {
			files:  []string{"report.pdf"},
			report: func([]filePart) []any { return []any{text("old-report.pdf is replaced by report.pdf.")} },
			want:   []string{"old-report.pdf is replaced by ", "[0 report.pdf]", "."},
		},
		"decomposed name": {
			files:  []string{"가.txt"},
			report: func([]filePart) []any { return []any{text(norm.NFD.String("가.txt") + "를 봐줘")} },
			want:   []string{"[0 가.txt]", "를 봐줘"},
		},
		"one of two files": {
			files:  []string{"a.txt", "b.txt"},
			report: func(files []filePart) []any { return []any{text("a.txt and "), files[1], text(" (b.txt is new)")} },
			want:   []string{"[0 a.txt]", " and ", "[1 b.txt]", " (b.txt is new)"},
		},
		"name not in the text": {
			files:  []string{"a.txt"},
			report: func([]filePart) []any { return []any{text("data.txt, a.txt.bak")} },
			want:   []string{"data.txt, a.txt.bak", "[0 a.txt]"},
		},
		"first of two files with one name": {
			files:  []string{"report.pdf", "report.pdf"},
			report: func(files []filePart) []any { return []any{text("files\n0-report.pdf\n"), files[1]} },
			want:   []string{"files\n", "[0 report.pdf]", "\n", "[1 report.pdf]"},
		},
		"second of two files with one name": {
			files:  []string{"report.pdf", "report.pdf"},
			report: func(files []filePart) []any { return []any{text("report.pdf: "), files[0], text("\n1-report.pdf")} },
			want:   []string{"report.pdf: ", "[0 report.pdf]", "\n", "[1 report.pdf]"},
		},
		"both files with one name": {
			files:  []string{"report.pdf", "report.pdf"},
			report: func([]filePart) []any { return []any{text("0-report.pdf\n1-report.pdf")} },
			want:   []string{"[0 report.pdf]", "\n", "[1 report.pdf]"},
		},
		"first of two equal files": {
			files:  []string{"a.txt", "b.txt"},
			same:   true,
			report: func(files []filePart) []any { return []any{text("0-a.txt\n"), files[1]} },
			want:   []string{"[0 a.txt]", "\n", "[0 b.txt]"},
		},
		"beside a missing file": {
			files: []string{"a.txt", "b.txt"},
			report: func([]filePart) []any {
				return []any{text("0-a.txt\n"), missing("1-b.txt")}
			},
			want: []string{"[0 a.txt]", "\n", "[1 b.txt]"},
		},
		"caption beside equal files, one missing": {
			files: []string{"report.png", "report.png"}, same: true, role: "owner",
			report: func(files []filePart) []any {
				return []any{text("report.png:\n"), files[0], text("\n"), missing("1-report.png")}
			},
			want: []string{"report.png:\n", "[0 report.png]", "\n", "[0 report.png]"},
		},
		"caption line with the name of a vanished file": {
			files: []string{"report.png", "report.png"}, same: true, role: "owner",
			report: func([]filePart) []any { return []any{text("report.png\nreport.png\nreport.png")} },
			want:   []string{"report.png\n", "[0 report.png]", "\n", "[0 report.png]"},
		},
		"caption line before files that share its name": {
			files: []string{"a.txt", "b.txt", "a.txt"}, role: "owner",
			report: func(files []filePart) []any { return []any{text("a.txt\na.txt\n"), files[1], text("\na.txt")} },
			want:   []string{"a.txt\n", "[0 a.txt]", "\n", "[1 b.txt]", "\n", "[2 a.txt]"},
		},
		"owner's words are not a vanished file": {
			files: []string{"a.txt", "b.txt"}, role: "owner",
			report: func(files []filePart) []any { return []any{text("a.txt: old\n"), files[1]} },
			want:   []string{"a.txt: old\n", "[0 a.txt]", "[1 b.txt]"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			files := make([]filePart, len(c.files))
			for i, name := range c.files {
				content := strconv.Itoa(i)
				if c.same {
					content = "0"
				}
				blob, err := f.cfg.Store.Put(strings.NewReader(content), name, "text/plain")
				check(t, err)
				blob.Name = name
				check(t, f.cfg.Store.MapMessageFile("dori-dock", "t", "history", "m", i, blob.SHA256, blob.Name))
				files[i] = filePart{"file", blob}
			}
			data, err := json.Marshal(map[string]any{"messages": []any{map[string]any{"id": "m", "role": c.role, "segments": c.report(files)}}})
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
					content := slices.IndexFunc(files, func(f filePart) bool { return f.Blob.SHA256 == s.Blob.SHA256 })
					got = append(got, fmt.Sprintf("[%d %s]", content, s.Blob.Name))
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
