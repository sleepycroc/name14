package adapterhost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

func TestVanishedFilesKeepTheirPositions(t *testing.T) {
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
			files: []string{"20.png", "문서.pdf"}, role: "owner",
			report: func([]filePart) []any { return []any{text("see 20.png\n0-20.png\n1-문서.pdf")} },
			want:   []string{"see 20.png\n", "[0 20.png]", "\n", "[1 문서.pdf]"},
		},
		"outbox path": {
			files: []string{"a b.txt"}, role: "owner",
			report: func([]filePart) []any {
				return []any{text("OUTBOX/7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34/0-a b.txt, OUTBOX/other/0-a b.txt")}
			},
			want: []string{"[0 a b.txt]", ", OUTBOX/other/0-a b.txt"},
		},
		"every outbox name, also of a file that is there": {
			files: []string{"a.txt", "b.txt"}, role: "owner",
			report: func(files []filePart) []any { return []any{text("0-a.txt, 1-b.txt, 0-a.txt."), files[1]} },
			want:   []string{", ", ", ", "[0 a.txt]", ".", "[1 b.txt]"},
		},
		"parts of longer names": {
			files: []string{"a.txt"}, role: "owner",
			report: func([]filePart) []any {
				return []any{text("10-a.txt x/0-a.txt 0-a.txt.bak 0-a.txt를 1-a.txt")}
			},
			want: []string{"10-a.txt x/0-a.txt 0-a.txt.bak 0-a.txt를 1-a.txt", "[0 a.txt]"},
		},
		"decomposed text": {
			files: []string{"가.txt"}, role: "owner",
			report: func([]filePart) []any { return []any{text(norm.NFD.String("나 0-가.txt 다"))} },
			want:   []string{norm.NFD.String("나 "), "[0 가.txt]", norm.NFD.String(" 다")},
		},
		"plain names of the owner": {
			files: []string{"a.txt", "b.txt"}, role: "owner",
			report: func(files []filePart) []any { return []any{text("a.txt\nsee a.txt: "), files[1]} },
			want:   []string{"a.txt\nsee a.txt: ", "[0 a.txt]", "[1 b.txt]"},
		},
		"names in a reply": {
			files: []string{"a.txt", "b.txt"}, role: "dori",
			report: func(files []filePart) []any { return []any{text("a.txt\n0-a.txt\n"), files[1]} },
			want:   []string{"a.txt\n0-a.txt\n", "[0 a.txt]", "[1 b.txt]"},
		},
		"first of two files with one name": {
			files: []string{"report.pdf", "report.pdf"}, role: "owner",
			report: func(files []filePart) []any { return []any{text("files\n0-report.pdf\n"), files[1]} },
			want:   []string{"files\n", "[0 report.pdf]", "\n", "[1 report.pdf]"},
		},
		"second of two files with one name": {
			files: []string{"report.pdf", "report.pdf"}, role: "owner",
			report: func(files []filePart) []any { return []any{text("report.pdf: "), files[0], text("\n1-report.pdf")} },
			want:   []string{"report.pdf: ", "[0 report.pdf]", "\n", "[1 report.pdf]"},
		},
		"first of two equal files": {
			files: []string{"a.txt", "a.txt"}, same: true, role: "owner",
			report: func(files []filePart) []any { return []any{text("0-a.txt\n"), files[1]} },
			want:   []string{"[0 a.txt]", "\n", "[0 a.txt]"},
		},
		"beside a missing file": {
			files: []string{"a.txt", "b.txt"}, role: "owner",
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
			data = bytes.ReplaceAll(data, []byte("OUTBOX/7"), []byte(filepath.Join(f.cfg.Home, "outbox")+"/7"))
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

// Whatever dori-dock reports, in any order, no file is lost or doubled and only outbox names leave the text.
func TestAlignGivesEveryPositionOneSegment(t *testing.T) {
	const words = "report.pdf\n0-report.pdf 1-report.pdf 2-report.pdf"
	raw := func(value any) json.RawMessage {
		data, err := json.Marshal(value)
		check(t, err)
		return data
	}
	for _, contents := range []string{"abc", "aab", "aaa"} {
		files := make([]blobs.MessageFile, len(contents))
		choices := []json.RawMessage{
			raw(map[string]string{"type": "text", "text": words}),
			raw(map[string]string{"type": "missing_file", "name": "report.pdf"}),
			raw(map[string]string{"type": "missing_file", "name": "1-report.pdf"}),
		}
		for i := range files {
			files[i] = blobs.MessageFile{Position: i, Blob: blobs.Blob{SHA256: contents[i : i+1], Name: "report.pdf"}}
			choices = append(choices, raw(filePart{"file", files[i].Blob}))
		}
		var visit func(parts []json.RawMessage)
		visit = func(parts []json.RawMessage) {
			for subset := range 1 << len(files) {
				var saved []blobs.MessageFile
				for i, file := range files {
					if subset&(1<<i) != 0 {
						saved = append(saved, file)
					}
				}
				checkAligned(t, parts, saved, outboxNames{})
				checkAligned(t, parts, saved, newOutboxNames("/outbox", saved))
			}
			if len(parts) < 4 {
				for _, choice := range choices {
					visit(append(slices.Clone(parts), choice))
				}
			}
		}
		visit(nil)
	}
}

func checkAligned(t *testing.T, parts []json.RawMessage, saved []blobs.MessageFile, outbox outboxNames) {
	t.Helper()
	segments, err := align(parts, saved, outbox)
	check(t, err)
	var text, wantText string
	reported := 0
	for _, part := range parts {
		var s segment
		check(t, json.Unmarshal(part, &s))
		wantText += s.Text
		if s.isFile() {
			reported++
		}
	}
	for name := range outbox.positions {
		wantText = strings.ReplaceAll(wantText, name, "")
	}
	seen := map[int]bool{}
	for _, s := range segments {
		text += s.Text
		if !s.isFile() {
			continue
		}
		if seen[s.position] {
			t.Fatalf("%s with %v: position %d twice", parts, saved, s.position)
		}
		seen[s.position] = true
		if s.raw != nil {
			reported--
		}
	}
	for _, file := range saved {
		if !seen[file.Position] {
			t.Fatalf("%s with %v: position %d lost", parts, saved, file.Position)
		}
	}
	if reported != 0 || text != wantText {
		t.Fatalf("%s with %v: %d reported files lost, text %q, want %q", parts, saved, reported, text, wantText)
	}
}
