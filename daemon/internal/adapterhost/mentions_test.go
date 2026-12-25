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

const sendKey = "7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34"

func TestVanishedFilesKeepTheirPositions(t *testing.T) {
	text := func(s string) any { return map[string]string{"type": "text", "text": s} }
	missing := func(name string) any { return map[string]string{"type": "missing_file", "name": name} }
	for name, c := range map[string]struct {
		files []string // names saved with the message, in order; the content is the position
		same  bool     // all files have the content of the first
		role  string
		// desktop is an owner message that was not sent through the outbox
		desktop bool
		report  func(files []filePart) []any
		want    []string // text, or the content and name of a file in brackets
	}{
		"sent files": {
			files: []string{"20.png", "문서.pdf"}, role: "owner",
			report: func([]filePart) []any { return []any{text("see 20.png\n0-20.png\n1-문서.pdf")} },
			want:   []string{"see 20.png\n", "[0 20.png]", "\n", "[1 문서.pdf]"},
		},
		"outbox path": {
			files: []string{"a b.txt"}, role: "owner",
			report: func([]filePart) []any {
				return []any{text("OUTBOX/" + sendKey + "/0-a b.txt, OUTBOX/other/0-a b.txt")}
			},
			want: []string{"[0 a b.txt]", ", OUTBOX/other/0-a b.txt"},
		},
		"outbox paths of other sends": {
			files: []string{"a.txt"}, role: "owner",
			report: func([]filePart) []any {
				return []any{text("OUTBOX/777777777777777777777777777777777777/0-a.txt OUTBOX/7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d35/0-a.txt")}
			},
			want: []string{"OUTBOX/777777777777777777777777777777777777/0-a.txt OUTBOX/7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d35/0-a.txt", "[0 a.txt]"},
		},
		"outbox name in a desktop message": {
			files: []string{"a.txt"}, role: "owner", desktop: true,
			report: func(files []filePart) []any { return []any{text("Compare 0-a.txt with a.txt\n"), files[0]} },
			want:   []string{"Compare 0-a.txt with a.txt\n", "[0 a.txt]"},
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
			sent := make([]blobs.OutboxFile, len(c.files))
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
				sent[i] = blobs.OutboxFile{Key: sendKey, Position: i, SHA256: blob.SHA256, Name: name}
			}
			if c.role == "owner" && !c.desktop {
				check(t, f.cfg.Store.RecordOutbox("dori-dock", "t", sendKey, sent))
				check(t, f.cfg.Store.BindOutbox("dori-dock", "t", sendKey, "history", "m"))
			}
			data, err := json.Marshal(map[string]any{"messages": []any{map[string]any{"id": "m", "role": c.role, "segments": c.report(files)}}})
			check(t, err)
			outbox := filepath.Join(f.cfg.Home, "outbox")
			data = bytes.ReplaceAll(data, []byte("OUTBOX"), []byte(outbox))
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
					got = append(got, strings.ReplaceAll(s.Text, outbox, "OUTBOX"))
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// A refresh can see a message, and even its files moved, before the send returns. The tool may spell the key in
// its own case.
func TestRefreshesAroundTheReceiptAgree(t *testing.T) {
	f := setup(t)
	store := f.cfg.Store
	var sent []blobs.OutboxFile
	for i, content := range []string{"first", "second"} {
		blob, err := store.Put(strings.NewReader(content), "a.txt", "text/plain")
		check(t, err)
		sent = append(sent, blobs.OutboxFile{Key: sendKey, Position: i, SHA256: blob.SHA256, Name: "a.txt"})
	}
	// The attempt before had one more file.
	check(t, store.RecordOutbox("dori-dock", "t", sendKey, append(slices.Clone(sent), blobs.OutboxFile{Key: sendKey, Position: 2, SHA256: sent[0].SHA256, Name: "b.txt"})))
	check(t, store.RecordOutbox("dori-dock", "t", sendKey, sent))
	reported := filePart{"file", blobs.Blob{SHA256: sent[1].SHA256, Size: 6, Name: "1-a.txt", MIME: "text/plain"}}
	data, err := json.Marshal(map[string]any{"messages": []any{map[string]any{"id": strings.ToUpper(sendKey), "role": "owner", "segments": []any{
		map[string]string{"type": "text", "text": "a.txt\n0-a.txt"}, reported,
	}}}})
	check(t, err)
	check(t, os.WriteFile(filepath.Join(f.cfg.Home, "incoming"), data, 0600))
	file := func(i, size int) string {
		return fmt.Sprintf(`{"type":"file","blob":{"sha256":%q,"size":%d,"name":"a.txt","mime":"text/plain"}}`, sent[i].SHA256, size)
	}
	want := `"segments":[{"text":"a.txt\n","type":"text"},` + file(0, 5) + "," + file(1, 6) + "]"
	for refresh := range 3 {
		raw := f.call(t.Context(), `{"method":"threads.get","params":{"space":"t","thread":"history"}}`, 200)
		if !strings.Contains(raw, want) {
			t.Fatalf("refresh %d: got %s, want %s", refresh, raw, want)
		}
		check(t, store.BindOutbox("dori-dock", "t", sendKey, "history", sendKey))
	}
}

func TestReopeningKeepsTheOutboxOfAnOpaqueMessageID(t *testing.T) {
	const id = "ABC-1234-ABCD-ABCD-ABCD-ABCDEF123456" // As long as a UUID, but not one.
	f := setup(t)
	store := f.cfg.Store
	blob, err := store.Put(strings.NewReader("minutes from phone"), "minutes.txt", "text/plain")
	check(t, err)
	check(t, store.RecordOutbox("dori-dock", "t", sendKey, []blobs.OutboxFile{{Key: sendKey, SHA256: blob.SHA256, Name: blob.Name}}))
	check(t, store.BindOutbox("dori-dock", "t", sendKey, "history", id))
	check(t, store.MapSentFile("dori-dock", "t", "history", id, 0, blob.SHA256, blob.Name))
	data, err := json.Marshal(map[string]any{"messages": []any{map[string]any{"id": id, "role": "owner", "segments": []any{
		map[string]string{"type": "text", "text": "Compare\n0-minutes.txt"},
	}}}})
	check(t, err)
	check(t, os.WriteFile(filepath.Join(f.cfg.Home, "incoming"), data, 0600))
	file, err := json.Marshal(filePart{"file", blob})
	check(t, err)
	want := `"segments":[{"text":"Compare\n","type":"text"},` + string(file) + "]"
	for opened := range 3 {
		raw := f.call(t.Context(), `{"method":"threads.get","params":{"space":"t","thread":"history"}}`, 200)
		if !strings.Contains(raw, want) {
			t.Fatalf("after %d reopenings: got %s, want %s", opened, raw, want)
		}
		_, err := blobs.Open(f.cfg.Registry.DB(), filepath.Join(f.cfg.Home, "blobs"))
		check(t, err)
	}
}
