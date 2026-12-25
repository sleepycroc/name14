package adapterhost

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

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
				var sent []blobs.OutboxFile
				for i, file := range files {
					if subset&(1<<i) != 0 {
						saved = append(saved, file)
						sent = append(sent, blobs.OutboxFile{Key: sendKey, Position: i, Name: "report.pdf"})
					}
				}
				checkAligned(t, parts, saved, nil)
				checkAligned(t, parts, saved, sent)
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

func checkAligned(t *testing.T, parts []json.RawMessage, saved []blobs.MessageFile, sent []blobs.OutboxFile) {
	t.Helper()
	segments, err := align(parts, saved, newOutboxNames("/outbox", sent))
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
	for _, file := range sent {
		wantText = strings.ReplaceAll(wantText, strconv.Itoa(file.Position)+"-report.pdf", "")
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
